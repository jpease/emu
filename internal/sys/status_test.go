package sys

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// screen replays the terminal bytes a status line writes (\r, erase-line, text) and returns what is left visible.
func screen(raw string) string {
	var lines []string
	cur := ""
	for i := 0; i < len(raw); i++ {
		switch {
		case strings.HasPrefix(raw[i:], "\r\033[K"):
			cur = ""
			i += len("\r\033[K") - 1
		case raw[i] == '\n':
			lines = append(lines, cur)
			cur = ""
		default:
			cur += raw[i : i+1]
		}
	}
	return strings.Join(append(lines, cur), "\n")
}

// The status line is rewritten in place: Info and child output stay above it, older status texts leave nothing in
// the scrollback, and stopping clears it.
func TestStatusLineRewritesInPlace(t *testing.T) {
	var out lockedBuf
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	stop := startStatus(&out, func() int { return 80 }, now, time.Hour)

	Status("step one")
	mu.Lock()
	clock = clock.Add(65 * time.Second)
	mu.Unlock()
	Info("a note")
	Status("step two")
	_, _ = Stderr().Write([]byte("child line\n"))
	stop()

	got := screen(out.String())
	want := "==> a note\nchild line\n"
	if got != want {
		t.Errorf("visible after stop = %q, want %q (raw %q)", got, want, out.String())
	}
	if !strings.Contains(out.String(), "==> step two (0s, 1m5s in all)") {
		t.Errorf("status line lacks the step and total times: %q", out.String())
	}
}

// A line wider than the terminal is cut, since a wrapped line can no longer be rewritten with \r.
func TestStatusLineFitsTheTerminal(t *testing.T) {
	var out lockedBuf
	stop := startStatus(&out, func() int { return 20 }, time.Now, time.Hour)
	defer stop()
	Status("%s", strings.Repeat("x", 100))
	line := screen(out.String())
	if n := len([]rune(line)); n > 19 {
		t.Errorf("status line is %d runes on a 20-column terminal: %q", n, line)
	}
}

// Child output that ends mid-line (a progress bar) is not overwritten by the next redraw.
func TestStatusLineWaitsForAPartialLine(t *testing.T) {
	var out lockedBuf
	stop := startStatus(&out, func() int { return 80 }, time.Now, time.Hour)
	Status("copying")
	_, _ = Stderr().Write([]byte("50%"))
	Status("still copying")
	stop()
	if got := screen(out.String()); got != "50%" {
		t.Errorf("visible = %q, want the partial line kept", got)
	}
}
