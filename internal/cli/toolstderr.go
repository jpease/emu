package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// nsLogLine matches a line macOS's NSLog writes to stderr: "2026-12-18 16:18:18.751 omp[34552:1637324] message".
var nsLogLine = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} \S+\[\d+:\d+\] `)

// toolStderr is the tool's standard error when that is the terminal. A macOS program under srt that asks a system
// service the sandbox forbids (omp's spell and data-detector calls on each key typed: "Connection init failed at lookup
// with error 159 - Sandbox restriction") makes the system libraries NSLog a line to stderr each time, which lands in the
// middle of the tool's screen. Those lines go to log instead; any other line goes to dst unchanged. It buffers to a
// line end, and Close writes what is left.
type toolStderr struct {
	dst, log io.Writer
	buf      []byte
}

func (w *toolStderr) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := w.buf[:i+1]
		out := w.dst
		if nsLogLine.Match(line) {
			out = w.log
		}
		if _, err := out.Write(line); err != nil {
			return len(p), err
		}
		w.buf = w.buf[i+1:]
	}
}

// Close writes an unfinished last line to dst.
func (w *toolStderr) Close() error {
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.dst.Write(w.buf)
	w.buf = nil
	return err
}

// openToolLog opens the file the tool's filtered stderr lines go to, beside the control surface's log; a failure gives
// a writer that discards, so the filter still keeps the screen clean.
func openToolLog(path string) (io.Writer, func()) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
			return f, func() { _ = f.Close() }
		}
	}
	return io.Discard, func() {}
}
