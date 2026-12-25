package driver

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// IdleWatch is a session's --idle-timeout watchdog: it notes when the tool last wrote to stdout or stderr as emu
// relays them (the docker client's on the container route, ssh's on the macOS VM route), and tells once the limit has
// passed without a write. A nil *IdleWatch watches nothing.
type IdleWatch struct {
	limit sys.Timeout
	now   func() time.Time
	start time.Time
	last  atomic.Int64 // the last write (or the start), as time since start, so the monotonic clock is kept
}

// NewIdleWatch is the watchdog of a session with an idle limit (--idle-timeout), nil when limit is 0 (off) or the
// session has a terminal: an interactive session never gets one.
func NewIdleWatch(limit sys.Timeout, tty bool, now func() time.Time) *IdleWatch {
	if limit == 0 || tty {
		return nil
	}
	return &IdleWatch{limit: limit, now: now, start: now()}
}

// IdleBanner is the session banner's note of the idle limit; "" when the session gets no watchdog.
func IdleBanner(limit sys.Timeout, tty bool) string {
	if limit == 0 || tty {
		return ""
	}
	return "\n  ends after " + limit.String() + " without output (--idle-timeout)"
}

// ParseIdleTimeout parses --idle-timeout and the policy's idle_timeout: "off" (0), or what --timeout takes. Its error
// names "off", which --timeout's does not accept.
func ParseIdleTimeout(s string) (sys.Timeout, error) {
	if s == "off" {
		return 0, nil
	}
	t, err := sys.ParseTimeout(s)
	if err != nil {
		return 0, sys.Errorf("bad duration: %s (use e.g. 20m, 1h, or off)", s)
	}
	return t, nil
}

// IdleTimeoutString formats an idle limit as ParseIdleTimeout reads it: "off" for 0.
func IdleTimeoutString(t sys.Timeout) string {
	if t == 0 {
		return "off"
	}
	return t.String()
}

// Writer is dst with every non-empty write marking the tool live; dst itself when w is nil, so a session without a
// watchdog relays the tool's output as before.
func (w *IdleWatch) Writer(dst io.Writer) io.Writer {
	if w == nil {
		return dst
	}
	return idleWriter{w: w, dst: dst}
}

type idleWriter struct {
	w   *IdleWatch
	dst io.Writer
}

func (iw idleWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		iw.w.last.Store(int64(iw.w.now().Sub(iw.w.start)))
	}
	return iw.dst.Write(p)
}

// Expired is closed once the limit has passed since the tool's last write (or the start), waiting through after; nil,
// which never closes, for a nil w. Closing stop ends the wait without closing it.
func (w *IdleWatch) Expired(after func(time.Duration) <-chan time.Time, stop <-chan struct{}) <-chan struct{} {
	if w == nil {
		return nil
	}
	ch := make(chan struct{})
	go func() {
		for {
			left := w.limit.Duration() - (w.now().Sub(w.start) - time.Duration(w.last.Load()))
			if left <= 0 {
				close(ch)
				return
			}
			select {
			case <-stop:
				return
			case <-after(left):
			}
		}
	}()
	return ch
}

// Message says the watchdog fired, naming the limit in seconds, for emu run's stderr (and so a schedule's log).
func (w *IdleWatch) Message() string {
	return fmt.Sprintf("produced no output for %ds (--idle-timeout %s)", w.limit.Seconds(), w.limit)
}
