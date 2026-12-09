package sys

import (
	"bytes"
	"io"
	"sync"
	"unicode/utf8"
)

// MaxShownLine is the longest line of guest or helper output a LineSanitizer shows; the rest of a longer line is cut.
const MaxShownLine = 8 << 10

// CutMarker ends a line cut at MaxShownLine.
const CutMarker = "[cut by emu]"

// LineSanitizer writes what a session-controlled program prints (a helper container's stderr, a guest's stdout and
// stderr) to W a line at a time, through Sanitize, each line after Prefix: that text must not carry a terminal escape
// or a line that reads like emu's own report. At most MaxShownLine bytes of a line are held.
type LineSanitizer struct {
	W       io.Writer
	Prefix  string
	mu      sync.Mutex
	pending []byte
	cutting bool // skipping the rest of a line already cut
}

func (l *LineSanitizer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rest := p
	for len(rest) > 0 {
		nl := bytes.IndexByte(rest, '\n')
		chunk := rest
		if nl >= 0 {
			chunk = rest[:nl]
		}
		if !l.cutting {
			room := MaxShownLine - len(l.pending)
			if len(chunk) > room {
				chunk = chunk[:room]
				for len(chunk) > 0 && !utf8.Valid(chunk) && !utf8.FullRune(chunk[len(chunk)-1:]) {
					chunk = chunk[:len(chunk)-1]
				}
				l.cutting = true
			}
			l.pending = append(l.pending, chunk...)
		}
		if nl < 0 {
			break
		}
		l.emit()
		rest = rest[nl+1:]
	}
	return len(p), nil
}

// emit writes the held line, with its marker if it was cut.
func (l *LineSanitizer) emit() {
	line := l.Prefix + Sanitize(string(l.pending))
	if l.cutting {
		line += " " + CutMarker
	}
	_, _ = io.WriteString(l.W, line+"\n")
	l.pending, l.cutting = l.pending[:0], false
}

// Flush writes a last line that had no newline.
func (l *LineSanitizer) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pending) > 0 || l.cutting {
		l.emit()
	}
}

// CapBuffer keeps the first Left bytes written and drops the rest. Writes never fail, so the program writing to it is
// not blocked by a broken pipe. The first write past the cap empties the buffer, sets Over and calls OnOver, once.
type CapBuffer struct {
	buf    bytes.Buffer
	Left   int
	Over   bool
	OnOver func()
}

func (c *CapBuffer) Write(p []byte) (int, error) {
	if c.Over {
		return len(p), nil
	}
	if len(p) > c.Left {
		c.Over = true
		c.buf.Reset()
		c.OnOver()
		return len(p), nil
	}
	c.Left -= len(p)
	return c.buf.Write(p)
}

// Bytes is what was kept; nothing once Over.
func (c *CapBuffer) Bytes() []byte { return c.buf.Bytes() }
