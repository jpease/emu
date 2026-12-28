package emu

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/jpease/emu/internal/sys"
)

func openPseudoTerminal(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Fatalf("TIOCSPTLCK: %v", e)
	}
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Fatalf("TIOCGPTN: %v", e)
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(n), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}

// Inside a pseudo-terminal another process opened (this test's), with a variable a fallback might read set, emu land
// with the real confirmer refuses and lands nothing, and its try line is the merge command with hooks off.
func TestLandInAPseudoTerminalRefusesWithTheMergeCommand(t *testing.T) {
	r := newLandRepo(t)
	withPseudoTerminal(t)
	if !sys.IsTTY(os.Stdin) || !sys.IsTTY(os.Stdout) {
		t.Fatal("stdin and stdout are not a terminal")
	}
	t.Setenv("EMU_YES", "1")
	err := r.land(t)
	want := sys.TryLine("git -C " + sys.ShellQuote(r.host) + " -c core.hooksPath=/dev/null merge " + r.tip)
	if err == nil || !strings.Contains(err.Error(), "needs emu-confirm") || !strings.HasSuffix(err.Error(), "\n"+want) {
		t.Fatalf("err = %v, want the refusal ending in %q", err, want)
	}
	r.unlanded(t)
}
