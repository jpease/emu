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
// line end, but at most maxToolStderrLine bytes: more than that without a newline (a progress bar, a binary dump) is
// written to dst as it is, so nothing is held back or grows without bound. Close writes what is left.
type toolStderr struct {
	dst, log io.Writer
	buf      []byte
}

// maxToolStderrLine is the most toolStderr holds while it waits for a line end.
const maxToolStderrLine = 64 << 10

// maxToolLog is the most the NSLog file keeps: a larger one is emptied when a launch opens it, and a launch stops
// writing to it at this size.
const maxToolLog = 1 << 20

func (w *toolStderr) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			if len(w.buf) >= maxToolStderrLine {
				_, err := w.dst.Write(w.buf)
				w.buf = nil
				return len(p), err
			}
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
// a writer that discards, so the filter still keeps the screen clean. The file is emptied first when it has reached
// maxToolLog, and the writer drops what would take it past that.
func openToolLog(path string) (io.Writer, func()) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
		if fi, err := os.Stat(path); err == nil && fi.Size() >= maxToolLog {
			flags |= os.O_TRUNC
		}
		if f, err := os.OpenFile(path, flags, 0o600); err == nil {
			var size int64
			if fi, err := f.Stat(); err == nil {
				size = fi.Size()
			}
			return &cappedWriter{w: f, left: maxToolLog - size}, func() { _ = f.Close() }
		}
	}
	return io.Discard, func() {}
}

// cappedWriter passes on at most left more bytes and drops the rest, reporting them written.
type cappedWriter struct {
	w    io.Writer
	left int64
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if c.left <= 0 {
		return len(p), nil
	}
	n := int64(len(p))
	if n > c.left {
		n = c.left
	}
	c.left -= n
	if _, err := c.w.Write(p[:n]); err != nil {
		return 0, err
	}
	return len(p), nil
}
