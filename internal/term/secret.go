package term

import (
	"bufio"
	"errors"
	"io"
	"os"

	"github.com/jpease/emu/internal/sys"
)

// ErrInterrupted is ReadSecret's answer to Ctrl-C.
var ErrInterrupted = errors.New("interrupted")

// The control bytes readSecret takes as editing keys.
const (
	keyInterrupt = 0x03 // Ctrl-C
	keyEnd       = 0x04 // Ctrl-D
	keyBackspace = 0x08
	keyClear     = 0x15 // Ctrl-U
	keyDelete    = 0x7f
)

// ReadSecret reads one line typed or pasted at the terminal f and shows none of it. What a paste holds after its first
// line is thrown away, so it reaches neither the next question nor the shell.
func ReadSecret(f *os.File) (string, error) {
	restore, err := sys.MakeRawKeys(f)
	if err != nil {
		return "", err
	}
	defer restore()
	defer discardInput(f)
	return readSecret(f)
}

// readSecret reads r to the end of a line, as a terminal in raw mode sends it. The end of input ends the line too.
func readSecret(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	var line []rune
	for {
		c, _, err := br.ReadRune()
		if errors.Is(err, io.EOF) {
			return string(line), nil
		}
		if err != nil {
			return "", err
		}
		switch c {
		case '\r', '\n', keyEnd:
			return string(line), nil
		case keyInterrupt:
			return "", ErrInterrupted
		case keyBackspace, keyDelete:
			line = line[:max(0, len(line)-1)]
		case keyClear:
			line = nil
		default:
			line = append(line, c)
		}
	}
}
