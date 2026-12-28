package term

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// Open opens a pseudo-terminal: what is written to one end is read at the other. A program runs on the slave.
func Open() (master, slave *os.File, err error) {
	return openPTY(func(m *os.File) (string, error) {
		for _, req := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK} {
			if err := ioctl(m, req, nil); err != nil {
				return "", err
			}
		}
		var name [128]byte
		err := ioctl(m, syscall.TIOCPTYGNAME, unsafe.Pointer(&name[0]))
		n, _, _ := bytes.Cut(name[:], []byte{0})
		return string(n), err
	})
}

// discardInput throws away what the terminal f has received and nobody has read.
func discardInput(f *os.File) {
	const read = 1 // FREAD of <sys/fcntl.h>: the input queue
	queue := int32(read)
	_ = ioctl(f, syscall.TIOCFLUSH, unsafe.Pointer(&queue))
}
