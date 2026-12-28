//go:build integration && linux

package docker

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Ctrl-P reaches the session's shell at the first press: Docker's default detach sequence would hold it back until the
// next key.
func TestContainerCtrlPReachesTheShellAtOnce(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	master, slave := openPTY(t)

	cmd := exec.Command(filepath.Join(binDir(t), "emu"), "run", "--timeout", "3m", "shell")
	cmd.Dir = repo
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Signal(syscall.SIGTERM) })

	var mu sync.Mutex
	var out bytes.Buffer
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			mu.Lock()
			out.Write(b[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	// await returns the length of the output once want has appeared in it past from.
	await := func(want string, from int) int {
		t.Helper()
		for end := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			s := out.String()
			mu.Unlock()
			if bytes.Contains([]byte(s[from:]), []byte(want)) {
				return len(s)
			}
			if time.Now().After(end) {
				t.Fatalf("no %q in the session's output:\n%q", want, s)
			}
		}
	}
	press := func(keys string) {
		t.Helper()
		if _, err := master.WriteString(keys); err != nil {
			t.Fatal(err)
		}
	}

	const line = "echo emu-$((40+2))"
	press(line + "\r")
	n := await("emu-42", 0)
	press("\x10") // Ctrl-P alone: nothing follows until the shell has redrawn the line
	n = await(line, n)
	press("\r")
	await("emu-42", n)
	press("exit\r")
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("session: %v", err)
		}
	case <-time.After(time.Minute):
		t.Error("the session did not end on exit")
	}
}

// openPTY is a pseudo-terminal of 200 columns, wide enough that the shell does not wrap the recalled line.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	ioctl := func(req uintptr, arg unsafe.Pointer) {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); e != 0 {
			t.Fatalf("ioctl %#x: %v", req, e)
		}
	}
	var unlock int32
	ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	var n uint32
	ioctl(syscall.TIOCGPTN, unsafe.Pointer(&n))
	size := [4]uint16{50, 200} // rows, columns, pixels
	ioctl(syscall.TIOCSWINSZ, unsafe.Pointer(&size))
	slave, err = os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(n), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}
