package docker

import (
	"context"
	"io"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
)

// freePort is a loopback port nothing listens on now.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// shellRelay is a relayCmd whose "session" is `sh -c script`. Cancelling kills its whole process group, as killing
// `docker exec` ends the real relay: Debian's sh forks `cat` instead of exec'ing it, and an orphaned cat would hold
// the stdout pipe open.
func shellRelay(script string) relayCmd {
	return func(ctx context.Context, _ int) *exec.Cmd {
		c := exec.CommandContext(ctx, "sh", "-c", script)
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
		return c
	}
}

func dial(t *testing.T, port int) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func start(t *testing.T, ports []int, cmd relayCmd) *publisher {
	t.Helper()
	p, err := startPublish(context.Background(), driver.Published{Addr: "127.0.0.1", Ports: ports}, cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// The relay runs socat in the session against the session's own 127.0.0.1 and nothing else.
func TestExecRelayCommand(t *testing.T) {
	got := execRelay("emu-shell-a-1")(context.Background(), 8000).Args[1:]
	want := []string{"exec", "-i", "emu-shell-a-1", "/usr/bin/socat", "-t", "30", "-", "TCP:127.0.0.1:8000"}
	if !slices.Equal(got, want) {
		t.Errorf("args %v, want %v", got, want)
	}
}

// Each published port gets a listener that relays both ways, and Close takes every listener down.
func TestPublishListenerLifecycle(t *testing.T) {
	a, b := freePort(t), freePort(t)
	p := start(t, []int{a, b}, shellRelay("cat"))
	for _, port := range []int{a, b} {
		c := dial(t, port)
		if _, err := c.Write([]byte("ping\n")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 5)
		if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping\n" {
			t.Fatalf("port %d: read %q, %v", port, buf, err)
		}
	}
	p.Close()
	for _, port := range []int{a, b} {
		if c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
			_ = c.Close()
			t.Errorf("port %d still accepts after Close", port)
		}
	}
	p.Close() // twice is harmless
}

// A port that cannot be bound fails the start and leaves no listener behind.
func TestPublishStartFailureClosesListeners(t *testing.T) {
	free := freePort(t)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	busyPort := busy.Addr().(*net.TCPAddr).Port
	if p, err := startPublish(context.Background(), driver.Published{Addr: "127.0.0.1", Ports: []int{free, busyPort}}, shellRelay("cat")); err == nil {
		p.Close()
		t.Fatal("start succeeded with a busy port")
	}
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(free)))
	if err != nil {
		t.Fatalf("the first port's listener leaked: %v", err)
	}
	_ = l.Close()
}

// No ports, no listeners, and Close on a nil publisher is safe.
func TestPublishNothing(t *testing.T) {
	p, err := startPublish(context.Background(), driver.Published{}, shellRelay("cat"))
	if err != nil || len(p.listeners) != 0 {
		t.Fatalf("listeners %v, err %v", p, err)
	}
	p.Close()
	(*publisher)(nil).Close()
}

// The port's side ending closes the connection after the reply, and the client's EOF reaches the port.
func TestRelayClosesOnEitherEnd(t *testing.T) {
	port := freePort(t)
	start(t, []int{port}, shellRelay("echo hello"))
	c := dial(t, port)
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "hello\n" {
		t.Errorf("reply %q, %v; want the reply then EOF", got, err)
	}

	port = freePort(t)
	start(t, []int{port}, shellRelay("cat; echo done"))
	c = dial(t, port)
	_, _ = c.Write([]byte("x\n"))
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(c)
	if err != nil || string(got) != "x\ndone\n" {
		t.Errorf("after the client's EOF: %q, %v", got, err)
	}
}

// At most maxRelays connections of a port are served at once; one more is closed unserved, and a freed slot serves
// the next.
func TestRelayCapPerPort(t *testing.T) {
	port, other := freePort(t), freePort(t)
	start(t, []int{port, other}, shellRelay("cat"))
	echo := func(c net.Conn) bool {
		_, _ = c.Write([]byte("a"))
		buf := make([]byte, 1)
		_, err := io.ReadFull(c, buf)
		return err == nil
	}
	held := make([]net.Conn, maxRelays)
	for i := range held {
		held[i] = dial(t, port)
		if !echo(held[i]) {
			t.Fatalf("connection %d not served", i)
		}
	}
	if echo(dial(t, port)) {
		t.Errorf("connection %d was served", maxRelays+1)
	}
	if !echo(dial(t, other)) {
		t.Errorf("the cap of one port starved another")
	}
	_ = held[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for !echo(dial(t, port)) {
		if time.Now().After(deadline) {
			t.Fatal("a freed slot never served a new connection")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Close ends relays still open: the client sees EOF and the relay's command is gone.
func TestCloseEndsOpenRelays(t *testing.T) {
	port := freePort(t)
	p := start(t, []int{port}, shellRelay("cat"))
	c := dial(t, port)
	_, _ = c.Write([]byte("a"))
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return with a relay open")
	}
	if _, err := io.ReadAll(c); err != nil {
		t.Errorf("client read after Close: %v", err)
	}
}

// A client that leaves in the middle of a large reply gives its slot back. head stands in for `docker exec`: both
// block while nobody reads their output.
func TestAbortedDownloadsFreeTheirSlots(t *testing.T) {
	port := freePort(t)
	start(t, []int{port}, func(ctx context.Context, _ int) *exec.Cmd {
		return sys.CmdContext(ctx, "head", "-c", "8388608", "/dev/zero")
	})
	for range maxRelays {
		c := dial(t, port)
		if _, err := io.ReadFull(c, make([]byte, 1000)); err != nil {
			t.Fatal(err)
		}
		_ = c.(*net.TCPConn).SetLinger(0)
		_ = c.Close()
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := io.ReadFull(dial(t, port), make([]byte, 1000)); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("aborted downloads never gave their slots back")
		}
	}
}
