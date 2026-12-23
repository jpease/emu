package schedule

import (
	"fmt"
	"io"
	"os"
	"sync"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

const (
	// sessionCap is how many bytes of session output one tick, or one task runner, copies into its log; the rest is
	// counted and dropped. The log sits on the host volume, which the disk floor does not watch, so a session must not
	// fill it.
	sessionCap = 4 << 20
	// logRotateSize is the log size above which the log is moved to <log>.1 before a tick or a task runner writes to
	// it.
	logRotateSize = 64 << 20
	// sessionPrefix starts every session line, so no session line can start with a timestamp and forge a result line.
	sessionPrefix = "  | "
	// maxPending bounds an unterminated session line held in memory before it is written as a line of its own.
	maxPending = 64 << 10
)

// SessionWriter copies a session's output to a log: sanitized, one prefixed line at a time, and only up to sessionCap
// written bytes. It never buffers more than one pending line. A session's standard output and standard error may write
// to one at once.
type SessionWriter struct {
	mu      sync.Mutex
	out     io.Writer
	pending []byte
	written int
	dropped int
}

// NewSessionWriter is the writer of one session's output to the log out; Flush it when the session ends.
func NewSessionWriter(out io.Writer) *SessionWriter { return &SessionWriter{out: out} }

func (w *SessionWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		if i := indexNewline(p); i >= 0 {
			w.pending = append(w.pending, p[:i]...)
			w.line()
			p = p[i+1:]
			continue
		}
		w.pending = append(w.pending, p...)
		p = nil
		if len(w.pending) >= maxPending {
			cut := len(w.pending)
			for cut > 0 && !utf8.FullRune(w.pending[cut-1:]) {
				cut--
			}
			if cut == 0 {
				cut = len(w.pending)
			}
			rest := append([]byte(nil), w.pending[cut:]...)
			w.pending = w.pending[:cut]
			w.line()
			w.pending = append(w.pending, rest...)
		}
	}
	return n, nil
}

func indexNewline(p []byte) int {
	for i, b := range p {
		if b == '\n' {
			return i
		}
	}
	return -1
}

// line writes the pending bytes as one prefixed, sanitized line, or counts them as dropped past the cap.
func (w *SessionWriter) line() {
	raw := w.pending
	w.pending = w.pending[:0]
	text := sessionPrefix + sys.Sanitize(string(raw)) + "\n"
	if w.written+len(text) > sessionCap {
		w.dropped += len(raw) + 1
		return
	}
	w.written += len(text)
	_, _ = io.WriteString(w.out, text)
}

// Flush writes an unterminated last line and, when output was dropped since the last flush, one line saying how much.
func (w *SessionWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		w.line()
	}
	if w.dropped > 0 {
		_, _ = fmt.Fprintf(w.out, "[... %d bytes of session output dropped ...]\n", w.dropped)
		w.dropped = 0
	}
}

// RotateLog moves log to log.1, replacing an earlier one, when it is above logRotateSize. It reports whether it did.
func RotateLog(log string) (bool, error) {
	st, err := os.Stat(log)
	if err != nil || st.Size() <= logRotateSize {
		return false, nil
	}
	return true, os.Rename(log, log+".1")
}
