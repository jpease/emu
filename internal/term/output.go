package term

import (
	"io"
	"os"

	"github.com/jpease/emu/internal/sys"
)

// Output is where a tool without a relay writes its standard output and standard error. Of the two, one that is a
// terminal gets what the filter passes when no tool reads the terminal, or everything when unfiltered is set. A file, a
// pipe or any other writer comes back as it is. Two that are one terminal come back as one writer: os/exec gives the
// tool one pipe for it, which keeps the order of its writes.
func Output(stdout io.Writer, stderr *os.File, unfiltered bool) (out, errOut io.Writer) {
	out, errOut = stdout, stderr
	f, _ := stdout.(*os.File)
	outTTY, errTTY := f != nil && sys.IsTTY(f), sys.IsTTY(stderr)
	if outTTY && !unfiltered {
		out = newTTYWriter(f)
	}
	switch {
	case outTTY && errTTY && sameFile(f, stderr):
		errOut = out
	case errTTY && !unfiltered:
		errOut = newTTYWriter(stderr)
	}
	return out, errOut
}

func sameFile(a, b *os.File) bool {
	x, err := a.Stat()
	if err != nil {
		return false
	}
	y, err := b.Stat()
	return err == nil && os.SameFile(x, y)
}

// ttyWriter filters what goes to a terminal. It writes whole sequences only, so emu's own lines fit between two writes
// and a sequence the tool never ends leaves nothing behind.
type ttyWriter struct {
	tty *os.File
	s   stream
}

func newTTYWriter(tty *os.File) *ttyWriter { return &ttyWriter{tty: tty, s: stream{oneWay: true}} }

// Write reports no error of the terminal's: one that is gone loses the output, as behind the relay, and the tool's exit
// status stays its own.
func (w *ttyWriter) Write(p []byte) (int, error) {
	if out := w.s.write(p); len(out) > 0 {
		_, _ = w.tty.Write(out)
	}
	return len(p), nil
}
