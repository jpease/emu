package sys

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// MakeRaw turns off echo and line buffering and keeps ISIG, and the func it returns puts every mode back.
func TestMakeRawKeepsSignalsAndRestores(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer func() { _ = master.Close() }()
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
	defer func() { _ = slave.Close() }()
	attrs := func() syscall.Termios {
		var tm syscall.Termios
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, slave.Fd(), ioctlReadTermios, uintptr(unsafe.Pointer(&tm))); e != 0 {
			t.Fatalf("read modes: %v", e)
		}
		return tm
	}
	before := attrs()
	if before.Lflag&syscall.ECHO == 0 || before.Lflag&syscall.ICANON == 0 {
		t.Fatalf("a new terminal is not in cooked mode: %#x", before.Lflag)
	}
	restore, err := MakeRaw(slave)
	if err != nil {
		t.Fatal(err)
	}
	raw := attrs()
	if raw.Lflag&(syscall.ECHO|syscall.ICANON|syscall.IEXTEN) != 0 || raw.Iflag&(syscall.ICRNL|syscall.IXON) != 0 || raw.Oflag&syscall.OPOST != 0 {
		t.Errorf("not raw: iflag %#x oflag %#x lflag %#x", raw.Iflag, raw.Oflag, raw.Lflag)
	}
	if raw.Lflag&syscall.ISIG == 0 {
		t.Error("ISIG was cleared: Ctrl-C would no longer end a tool that ignores it as a key")
	}
	restore()
	if after := attrs(); after != before {
		t.Errorf("modes not restored: before %+v after %+v", before, after)
	}
}
