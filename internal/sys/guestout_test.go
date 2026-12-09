package sys

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLineSanitizerNeutralisesEscapes(t *testing.T) {
	var buf bytes.Buffer
	l := &LineSanitizer{W: &buf}
	// The escape arrives split across writes, and the last line has no newline.
	for _, p := range []string{"a\x1b[2", "J\x1b]0;emu\x07 fake\nemu: import refused", "\x1b[H"} {
		_, _ = l.Write([]byte(p))
	}
	l.Flush()
	got := buf.String()
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("control byte reached the writer: %q", got)
	}
	if got != "a[2J]0;emu fake\nemu: import refused[H\n" {
		t.Errorf("got %q", got)
	}
}

func TestLineSanitizerCutsLongLine(t *testing.T) {
	var buf bytes.Buffer
	l := &LineSanitizer{W: &buf}
	_, _ = l.Write([]byte(strings.Repeat("x", MaxShownLine*3) + "\nnext\n"))
	want := strings.Repeat("x", MaxShownLine) + " " + CutMarker + "\nnext\n"
	if buf.String() != want {
		t.Errorf("got %d bytes, want the line cut at %d with %q then next", buf.Len(), MaxShownLine, CutMarker)
	}
}

func TestCapBufferStopsAtLimit(t *testing.T) {
	var stops atomic.Int32
	c := &CapBuffer{Left: 10, OnOver: func() { stops.Add(1) }}
	for range 5 {
		if n, err := c.Write([]byte("abcd")); n != 4 || err != nil {
			t.Fatalf("Write = %d, %v; a writer that errors would block the docker client", n, err)
		}
	}
	if !c.Over || stops.Load() != 1 || len(c.Bytes()) != 0 {
		t.Errorf("over=%v stops=%d held=%d; want over, one stop, nothing held", c.Over, stops.Load(), len(c.Bytes()))
	}
	ok := &CapBuffer{Left: 8, OnOver: func() { t.Error("stopped within the limit") }}
	_, _ = ok.Write([]byte("abcd"))
	_, _ = ok.Write([]byte("efgh"))
	if ok.Over || string(ok.Bytes()) != "abcdefgh" {
		t.Errorf("held %q over=%v", string(ok.Bytes()), ok.Over)
	}
}
