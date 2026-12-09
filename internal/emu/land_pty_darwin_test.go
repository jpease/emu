package emu

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/jpease/emu/internal/sys"
)

// withPseudoTerminal makes a new pseudo-terminal the process's stdin and stdout until the test ends, as an agent that
// runs emu inside one it opened does.
func withPseudoTerminal(t *testing.T) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	var name [128]byte
	for _, req := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK} {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, 0); e != 0 {
			t.Fatalf("ioctl %#x: %v", req, e)
		}
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		t.Fatalf("TIOCPTYGNAME: %v", e)
	}
	slave, err := os.OpenFile(strings.TrimRight(string(name[:]), "\x00"), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// What emu prints to the terminal is read off the master, so a full buffer never blocks it.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = slave, slave
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		_ = slave.Close()
	})
}

// Inside a pseudo-terminal another process opened (this test's), with a variable a fallback might read set, emu land
// with the real confirmer and no emu-confirm beside emu refuses and lands nothing: nothing falls back to asking at the
// terminal.
func TestLandInAPseudoTerminalNeedsTheHelper(t *testing.T) {
	r := newLandRepo(t)
	withPseudoTerminal(t)
	if !sys.IsTTY(os.Stdin) || !sys.IsTTY(os.Stdout) {
		t.Fatal("stdin and stdout are not a terminal")
	}
	t.Setenv("EMU_YES", "1")
	err := r.land(t)
	if err == nil || !strings.Contains(err.Error(), "emu-confirm beside emu") {
		t.Fatalf("err = %v, want the missing helper", err)
	}
	r.unlanded(t)
}
