package term

import (
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

// Open opens a pseudo-terminal: what is written to one end is read at the other. A program runs on the slave.
func Open() (master, slave *os.File, err error) {
	return openPTY(func(m *os.File) (string, error) {
		var locked int32
		if err := ioctl(m, syscall.TIOCSPTLCK, unsafe.Pointer(&locked)); err != nil {
			return "", err
		}
		var n uint32
		err := ioctl(m, syscall.TIOCGPTN, unsafe.Pointer(&n))
		return "/dev/pts/" + strconv.FormatUint(uint64(n), 10), err
	})
}

// discardInput throws away what the terminal f has received and nobody has read.
func discardInput(f *os.File) {
	const tcflsh = 0x540b              // TCFLSH, whose argument is the queue itself; 0 is TCIFLUSH, the input
	_ = ioctl(f, uintptr(tcflsh), nil) // nil is that 0
}
