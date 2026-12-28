package term

import (
	"os"
	"syscall"
	"unsafe"
)

// openPTY opens the master and then the slave that nameOf unlocks and names.
func openPTY(nameOf func(master *os.File) (string, error)) (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	name, err := nameOf(master)
	if err == nil {
		slave, err = os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	}
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// Size is a terminal's size in characters and in pixels, as the kernel holds it.
type Size struct{ Rows, Cols, X, Y uint16 }

// SizeOf reads f's size.
func SizeOf(f *os.File) (Size, error) {
	var s Size
	err := ioctl(f, syscall.TIOCGWINSZ, unsafe.Pointer(&s))
	return s, err
}

// Resize sets f's size; the kernel tells the programs on it when it changes.
func Resize(f *os.File, s Size) error { return ioctl(f, syscall.TIOCSWINSZ, unsafe.Pointer(&s)) }

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}
