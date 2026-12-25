package sys

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// A status line is one line at the bottom of a terminal that a long command rewrites in place: what it is doing now,
// for how long, and since when it started, redrawn every second so a slow step is visibly still running. Info lines
// and child output print above it and stay in the scrollback; the status line itself never does. Without a terminal
// on standard error there is no status line, and Status prints an Info line instead.
type statusLine struct {
	mu      sync.Mutex
	w       io.Writer
	cols    func() int
	now     func() time.Time
	began   time.Time // when StartStatus was called
	since   time.Time // when the current text was set
	text    string
	drawn   bool // the status line is on screen
	midLine bool // the last output ended without a newline, so a redraw would overwrite it
}

var (
	statusMu sync.Mutex
	active   *statusLine
)

// statusTick is how often the elapsed times are redrawn.
const statusTick = time.Second

// statusSpans traces the steps of a status run: each Status call opens a span under the context StartStatus was
// given and ends the one before it. The span's name is the call's constant format string; the arguments, which carry
// paths and tool specs, are never recorded. It is separate from the status line so a run without a terminal, which
// prints Info lines, is traced too.
var statusSpans struct {
	ctx  context.Context
	span *Span
}

// StartStatus shows a status line on standard error when it is a terminal, until the returned stop is called; stop
// clears it. Without a terminal, or with one already showing, it shows nothing. While tracing, each Status call is a
// span under ctx until the next call or stop.
func StartStatus(ctx context.Context) (stop func()) {
	endSpans := startStatusSpans(ctx)
	if !IsTTY(os.Stderr) {
		return endSpans
	}
	endLine := startStatus(os.Stderr, func() int { return TermCols(os.Stderr) }, time.Now, statusTick)
	return func() {
		endLine()
		endSpans()
	}
}

func startStatusSpans(ctx context.Context) (stop func()) {
	if !Tracing() {
		return func() {}
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if statusSpans.ctx != nil {
		return func() {}
	}
	statusSpans.ctx = ctx
	var once sync.Once
	return func() {
		once.Do(func() {
			statusMu.Lock()
			defer statusMu.Unlock()
			statusSpans.span.End(nil)
			statusSpans.ctx, statusSpans.span = nil, nil
		})
	}
}

// statusSpan ends the previous step's span and starts one named by the constant format string.
func statusSpan(format string) {
	if !Tracing() {
		return
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if statusSpans.ctx == nil {
		return
	}
	statusSpans.span.End(nil)
	_, statusSpans.span = StartSpan(statusSpans.ctx, SpanName(format))
}

func startStatus(w io.Writer, cols func() int, now func() time.Time, tick time.Duration) (stop func()) {
	statusMu.Lock()
	if active != nil {
		statusMu.Unlock()
		return func() {}
	}
	s := &statusLine{w: w, cols: cols, now: now, began: now()}
	active = s
	statusMu.Unlock()
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				s.mu.Lock()
				if s.text != "" && !s.midLine {
					s.draw()
				}
				s.mu.Unlock()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-finished
			s.mu.Lock()
			s.clear()
			s.mu.Unlock()
			statusMu.Lock()
			active = nil
			statusMu.Unlock()
		})
	}
}

// Status sets what the status line shows and restarts its step timer; without a status line it is an Info line.
func Status(format string, a ...any) {
	statusSpan(format)
	s := current()
	if s == nil {
		Info(format, a...)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text, s.since = SanitizeLine(fmt.Sprintf(format, a...)), s.now()
	if !s.midLine {
		s.draw()
	}
}

// Stderr is where a child's output goes so it lands above the status line rather than through it.
func Stderr() io.Writer {
	if current() == nil {
		return os.Stderr
	}
	return statusWriter{}
}

type statusWriter struct{}

func (statusWriter) Write(p []byte) (int, error) {
	statusPrint(string(p))
	return len(p), nil
}

func current() *statusLine {
	statusMu.Lock()
	defer statusMu.Unlock()
	return active
}

// statusPrint writes text to standard error above the status line, and redraws the line once text ends a line.
func statusPrint(text string) {
	s := current()
	if s == nil {
		_, _ = io.WriteString(os.Stderr, text)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
	_, _ = io.WriteString(s.w, text)
	if text == "" {
		return
	}
	s.midLine = !strings.HasSuffix(text, "\n")
	if !s.midLine && s.text != "" {
		s.draw()
	}
}

// draw rewrites the status line, cut to the terminal's width so it never wraps (a wrapped line cannot be rewritten).
func (s *statusLine) draw() {
	now := s.now()
	line := fmt.Sprintf("==> %s (%s, %s in all)", s.text, round(now.Sub(s.since)), round(now.Sub(s.began)))
	if c := s.cols(); c > 1 && utf8.RuneCountInString(line) > c-1 {
		line = string([]rune(line)[:c-2]) + "…"
	}
	if rest, ok := strings.CutPrefix(line, kinds[StepLine].prefix); ok {
		line = Mark(s.w, StepLine, kinds[StepLine].prefix) + rest
	}
	_, _ = io.WriteString(s.w, "\r\033[K"+line)
	s.drawn = true
}

func (s *statusLine) clear() {
	if s.drawn {
		_, _ = io.WriteString(s.w, "\r\033[K")
		s.drawn = false
	}
}

func round(d time.Duration) time.Duration { return d.Round(time.Second) }
