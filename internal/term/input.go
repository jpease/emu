// Package term is emu's side of a terminal: input that can be stopped, a pseudo-terminal, and the relay between the
// owner's terminal and a session's tool.
package term

import (
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// input reads a file until stop is called. A plain read of a terminal cannot be ended, and one left behind would take
// what the owner types at emu's next question.
type input struct {
	f     *os.File
	wakeR *os.File // readable (at its end) once stop closed wakeW
	wakeW *os.File
	busy  sync.Mutex // held for the length of a Read
}

func newInput(f *os.File) (*input, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &input{f: f, wakeR: r, wakeW: w}, nil
}

// Read waits for input and reads what is there. After stop it returns io.EOF.
func (in *input) Read(p []byte) (int, error) {
	in.busy.Lock()
	defer in.busy.Unlock()
	fd, wake := int(in.f.Fd()), int(in.wakeR.Fd())
	if wake < 0 { // closed by stop
		return 0, io.EOF
	}
	for {
		var set syscall.FdSet
		bits := int(unsafe.Sizeof(set.Bits[0])) * 8
		if max(fd, wake) >= len(set.Bits)*bits {
			return 0, syscall.EMFILE
		}
		set.Bits[fd/bits] |= 1 << (fd % bits)
		set.Bits[wake/bits] |= 1 << (wake % bits)
		if err := waitReadable(max(fd, wake)+1, &set); errors.Is(err, syscall.EINTR) {
			continue
		} else if err != nil {
			return 0, err
		}
		if set.Bits[wake/bits]&(1<<(wake%bits)) != 0 {
			return 0, io.EOF
		}
		return in.f.Read(p)
	}
}

// stop ends a Read in progress and every later one. It does not close the file. Call it once.
func (in *input) stop() {
	_ = in.wakeW.Close()
	in.busy.Lock()
	defer in.busy.Unlock()
	_ = in.wakeR.Close()
}

// Feed returns a pipe that carries what f reads, for a child in a process group of its own: the kernel stops such a
// child when it reads the terminal itself. The caller closes the pipe once the child has it. stop ends the reading of
// f; call it once, when the child has exited.
func Feed(f *os.File) (pipe *os.File, stop func(), err error) {
	in, err := newInput(f)
	if err != nil {
		return nil, nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		in.stop()
		return nil, nil, err
	}
	go func() {
		_, _ = io.Copy(w, in) // ends at f's end, at stop, or once the child no longer reads
		_ = w.Close()
	}()
	return r, in.stop, nil
}
