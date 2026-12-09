package driver

import (
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestParsePort(t *testing.T) {
	for v, want := range map[string]int{"1": 1, "3000": 3000, "65535": 65535} {
		if got, err := ParsePort("--publish", v); err != nil || got != want {
			t.Errorf("ParsePort(%q) = %d, %v; want %d", v, got, err, want)
		}
	}
	for _, bad := range []string{"0", "65536", "-1", "3000/tcp", "127.0.0.2:3000", "", "x"} {
		if _, err := ParsePort("--publish", bad); err == nil || !strings.Contains(err.Error(), "--publish needs a TCP port") {
			t.Errorf("ParsePort(%q): %v", bad, err)
		}
	}
}

// The repo's policy ports come first; --publish adds the ones it lacks and never removes any.
func TestPublishPortsMergesPolicyAndFlag(t *testing.T) {
	o := &RunOptions{RepoPublish: []int{3000, 5173}, Publish: []int{8080, 3000}}
	if got := o.PublishPorts(); !slices.Equal(got, []int{3000, 5173, 8080}) {
		t.Errorf("PublishPorts = %v", got)
	}
	if got := (&RunOptions{}).PublishPorts(); len(got) != 0 {
		t.Errorf("no ports: %v", got)
	}
	if !slices.Equal(o.RepoPublish, []int{3000, 5173}) {
		t.Errorf("PublishPorts changed the policy list: %v", o.RepoPublish)
	}
}

func TestPublishedBanner(t *testing.T) {
	p := Published{Addr: "127.0.0.3", Ports: []int{3000, 8080}}
	if got := p.URLs(); !slices.Equal(got, []string{"http://127.0.0.3:3000", "http://127.0.0.3:8080"}) {
		t.Errorf("URLs = %q", got)
	}
	if b := p.Banner(); !strings.Contains(b, "http://127.0.0.3:3000 http://127.0.0.3:8080") || !strings.Contains(b, "separate browser profile") {
		t.Errorf("Banner = %q", b)
	}
	if b := (Published{}).Banner(); b != "" {
		t.Errorf("nothing published: %q", b)
	}
}

// listenErr is what net.Listen returns for errno.
func listenErr(errno syscall.Errno) error {
	return &net.OpError{Op: "listen", Net: "tcp4", Err: os.NewSyscallError("bind", errno)}
}

// Concurrent sessions never share an address, none ever gets 127.0.0.1, and a released address is the next one leased.
func TestLeasePublishGivesEachLiveSessionItsOwnAddress(t *testing.T) {
	dir := t.TempDir()
	var probed []string
	probe := func(addr string, port int) error {
		probed = append(probed, addr+":"+strconv.Itoa(port))
		return nil
	}
	a, err := LeasePublish(dir, []int{3000}, probe)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LeasePublish(dir, []int{3000, 8080}, probe)
	if err != nil {
		t.Fatal(err)
	}
	if a.Addr != "127.0.0.2" || b.Addr != "127.0.0.3" || !slices.Equal(b.Ports, []int{3000, 8080}) {
		t.Errorf("leases %+v and %+v; want 127.0.0.2 and 127.0.0.3", a.Published, b.Published)
	}
	if want := []string{"127.0.0.2:3000", "127.0.0.3:3000", "127.0.0.3:8080"}; !slices.Equal(probed, want) {
		t.Errorf("probed %q, want %q", probed, want)
	}
	a.Release()
	c, err := LeasePublish(dir, []int{3000}, probe)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != "127.0.0.2" {
		t.Errorf("after the first session ended the next got %s, want 127.0.0.2 back", c.Addr)
	}
	b.Release()
	c.Release()
}

// An address whose port is taken (another program, or a dead session's binding reap has not removed yet) is skipped.
func TestLeasePublishSkipsAnAddressWithAPortInUse(t *testing.T) {
	dir := t.TempDir()
	l, err := LeasePublish(dir, []int{3000, 8080}, func(addr string, port int) error {
		if addr == "127.0.0.2" && port == 8080 {
			return listenErr(syscall.EADDRINUSE)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if l.Addr != "127.0.0.3" {
		t.Errorf("got %s, want 127.0.0.3", l.Addr)
	}
	free, err := LeasePublish(dir, []int{3000}, func(string, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer free.Release()
	if free.Addr != "127.0.0.2" {
		t.Errorf("the skipped address stayed leased: next lease got %s", free.Addr)
	}
}

// An address the host has not configured (macOS has only 127.0.0.1 on lo0) fails with the command that adds it,
// and emu does not move on to another address.
func TestLeasePublishNamesTheAliasToAdd(t *testing.T) {
	dir := t.TempDir()
	var probed []string
	_, err := LeasePublish(dir, []int{3000}, func(addr string, _ int) error {
		probed = append(probed, addr)
		return listenErr(syscall.EADDRNOTAVAIL)
	})
	if err == nil || !strings.Contains(err.Error(), "\n  try: sudo ifconfig lo0 alias 127.0.0.2 up") {
		t.Errorf("err %v; want the lo0 alias command for 127.0.0.2", err)
	}
	if !slices.Equal(probed, []string{"127.0.0.2"}) {
		t.Errorf("probed %q; want only 127.0.0.2", probed)
	}
	l, err := LeasePublish(dir, []int{3000}, func(string, int) error { return nil })
	if err != nil || l.Addr != "127.0.0.2" {
		t.Fatalf("the failed lease kept its address: %v %v", l, err)
	}
	l.Release()
	other := errors.New("permission denied")
	if _, err := LeasePublish(dir, []int{80}, func(string, int) error { return other }); err == nil || !strings.Contains(err.Error(), "127.0.0.2:80") {
		t.Errorf("another bind error: %v", err)
	}
}

// The real probe reports a port in use as EADDRINUSE, which LeasePublish skips.
func TestProbeLoopbackSeesAPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ProbeLoopback("127.0.0.1", port); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("ProbeLoopback on a bound port: %v, want EADDRINUSE", err)
	}
}
