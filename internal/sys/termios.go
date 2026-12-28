package sys

import (
	"os"
	"syscall"
	"unsafe"
)

// MakeRaw puts the terminal f in raw mode as cfmakeraw does (no echo, no line buffering, no input or output
// translation, 8-bit characters) except that it keeps ISIG, so Ctrl-C and Ctrl-\ still end a program that does not read
// them as keys. It returns a func that restores the modes f had. For a program the terminal's owner starts in a
// sandbox that may not change terminal modes itself.
func MakeRaw(f *os.File) (restore func(), err error) { return makeRaw(f, true) }

// MakeRawKeys is MakeRaw with Ctrl-C and Ctrl-\ as keys too, for a terminal whose input goes to another terminal, which
// makes the signals.
func MakeRawKeys(f *os.File) (restore func(), err error) { return makeRaw(f, false) }

func makeRaw(f *os.File, keepSignals bool) (restore func(), err error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var old syscall.Termios
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlReadTermios, uintptr(unsafe.Pointer(&old)))
	}); err != nil {
		return nil, err
	}
	if errno != 0 {
		return nil, errno
	}
	raw := old
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.IEXTEN
	if !keepSignals {
		raw.Lflag &^= syscall.ISIG
	}
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	set := func(t *syscall.Termios) error {
		if err := rc.Control(func(fd uintptr) {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlWriteTermios, uintptr(unsafe.Pointer(t)))
		}); err != nil {
			return err
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
	if err := set(&raw); err != nil {
		return nil, err
	}
	return func() { _ = set(&old) }, nil
}
