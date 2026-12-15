package vm

import (
	"os"
	"syscall"
	"unsafe"
)

// fPunchHole is F_PUNCHHOLE from <sys/fcntl.h>; package syscall does not export it.
const fPunchHole = 99

// fpunchhole is struct fpunchhole from <sys/fcntl.h>.
type fpunchhole struct {
	flags, reserved uint32
	offset, length  int64
}

// punchHole frees the blocks of f in [off, off+n). APFS allocates the zeros a write seeks over, short of very long
// gaps, so a sparse disk needs its zero runs punched out after it is written.
func punchHole(f *os.File, off, n int64) error {
	a := fpunchhole{offset: off, length: n}
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fPunchHole, uintptr(unsafe.Pointer(&a))); e != 0 {
		return &os.PathError{Op: "fcntl F_PUNCHHOLE", Path: f.Name(), Err: e}
	}
	return nil
}
