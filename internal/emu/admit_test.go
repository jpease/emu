package emu

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/slotfile"
)

// The emu run a tick starts takes over the slot at the descriptor its environment names, once, and no process it starts
// inherits the descriptor or the variable.
func TestTickSlotIsTakenOverOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "0")
	f, _, err := slotfile.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(f.Fd())) // as a child has it: without close-on-exec
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	t.Setenv(tickSlotEnv, strconv.Itoa(fd))
	held := tickSlot()
	if held.File() == nil || os.Getenv(tickSlotEnv) != "" || tickSlot() != nil {
		t.Fatalf("held %v, then the variable is %q", held, os.Getenv(tickSlotEnv))
	}
	if flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0); errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
		t.Errorf("descriptor flags %d, %v; want close-on-exec", flags, errno)
	}
	if _, free, _ := slotfile.TryLock(path); free {
		t.Error("the slot was given up on the way")
	}
	held.Release()
	if g, free, err := slotfile.TryLock(path); err != nil || !free {
		t.Errorf("released, the slot is still held: %v", err)
	} else {
		_ = g.Close()
	}
}
