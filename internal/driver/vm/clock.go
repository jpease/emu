package vm

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// A guest reaches no time server, so its clock is the host's to set. A macOS clone starts at the time its golden was
// provisioned; emu sets the clock at every boot, over the admin's login, before anything of the session's is in the
// guest (DECISIONS D-770). While the host sleeps a guest's clock stands still, and emu sets it again once the host is
// awake (clockWatch, D-771). Setting it needs root, which the agent does not have.
const (
	clockTolerance = 2 * time.Second // how far a guest's clock may be off after emu has set it
	clockSlip      = time.Second     // how far the host's clock may move from the guest's before emu sets it again
	clockPollEvery = 2 * time.Second // between two looks of a session for that
)

// readClock prints the guest's time in whole seconds.
const readClock = "/bin/date +%s"

// setClock is the admin's command that sets the guest's clock to t. macOS's date takes whole seconds. The command that
// follows it may read stdin, so this one gets none.
func (l *layout) setClock(t time.Time) string {
	set := remoteCommand("/usr/bin/sudo", "-n", "/bin/date", "-u", "-f", "%s", strconv.FormatInt(t.Round(time.Second).Unix(), 10))
	if l.linux {
		set = remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/date", "-u", "-s", fmt.Sprintf("@%d.%03d", t.Unix(), t.Nanosecond()/int(time.Millisecond)))
	}
	return set + " </dev/null >/dev/null"
}

// withClock is remote run once the guest's clock is set to t, followed by the guest's time on a line of its own.
func (l *layout) withClock(t time.Time, remote string) string {
	return l.setClock(t) + " && " + remote + " && " + readClock
}

// clockOffset is how far a guest that just printed the time printed is ahead of the host: below zero it is behind.
func clockOffset(printed string, clk clock) (time.Duration, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(printed), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("the guest printed no time: %.40q", printed)
	}
	now, _ := clk.clocks()
	return time.Unix(n, 0).Add(500 * time.Millisecond).Sub(now), nil // the middle of the second it printed
}

// clockOffText says that a guest's clock is off by off.
func clockOffText(off time.Duration) string {
	if off < 0 {
		return fmt.Sprintf("the guest's clock is %s behind the host's", off.Abs().Round(time.Second))
	}
	return fmt.Sprintf("the guest's clock is %s ahead of the host's", off.Round(time.Second))
}

// setGuestClock sets g's clock over l, the admin's login, to ahead after the host's, and returns its offset from the
// host's then. ahead makes up for the time the command takes to reach the guest.
func setGuestClock(ctx context.Context, clk clock, g guest, l login, lay *layout, ahead time.Duration) (time.Duration, error) {
	now, _ := clk.clocks()
	out, ok, why := sshProbe(ctx, g, l, lay.setClock(now.Add(ahead))+" && "+readClock)
	if !ok {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("cannot set the guest's clock: %s", strings.TrimSpace(sys.Sanitize(why)))
	}
	return clockOffset(out, clk)
}

// settleClock sets g's clock once more when off, its offset after it was set, is more than clockTolerance: on a busy
// host the command took that long to reach the guest. It returns the offset that is left.
func settleClock(ctx context.Context, clk clock, g guest, l login, lay *layout, off time.Duration) (time.Duration, error) {
	if off.Abs() <= clockTolerance {
		return off, nil
	}
	return setGuestClock(ctx, clk, g, l, lay, -off)
}

// startClock ends the setting of g's clock at a boot, which left it off by off. A clock that cannot be set is an error,
// and one that stays off a warning.
func startClock(ctx context.Context, clk clock, g guest, l login, lay *layout, off time.Duration) error {
	off, err := settleClock(ctx, clk, g, l, lay, off)
	if err != nil {
		return err
	}
	if off.Abs() > clockTolerance {
		sys.Warn("%s", clockOffText(off))
	}
	return nil
}

// bootClock sets the clock of g, a guest whose boot has no identity check to do it in.
func bootClock(ctx context.Context, clk clock, g guest, l login, lay *layout) error {
	off, err := setGuestClock(ctx, clk, g, l, lay, 0)
	if err != nil {
		return err
	}
	return startClock(ctx, clk, g, l, lay, off)
}

// clockWatch keeps the clock of a running guest on the host's. The guest counts the time the host is awake, as the
// host's monotonic clock does, so the host's two clocks alone show how far the guest's has fallen behind: by the time
// the host slept, and by what a time server corrected on the host since.
type clockWatch struct {
	clk clock
	g   guest
	l   login
	lay *layout

	wall   time.Time     // the host's time when the guest's clock was last right
	awake  time.Duration // the host's monotonic clock then
	failed bool          // the last try failed, and its error was returned
}

// watchClock is the watch of g, whose clock was right when the host's clocks showed wall and awake.
func watchClock(clk clock, g guest, l login, lay *layout) *clockWatch {
	w := &clockWatch{clk: clk, g: g, l: l, lay: lay}
	w.wall, w.awake = clk.clocks()
	return w
}

// check sets the guest's clock when it is clockSlip off. A failure is returned once, and each later check tries again.
func (w *clockWatch) check(ctx context.Context) error {
	wall, awake := w.clk.clocks()
	if behind := wall.Sub(w.wall) - (awake - w.awake); behind.Abs() < clockSlip {
		return nil
	}
	off, err := setGuestClock(ctx, w.clk, w.g, w.l, w.lay, 0)
	if err == nil {
		off, err = settleClock(ctx, w.clk, w.g, w.l, w.lay, off)
	}
	if err == nil && off.Abs() > clockTolerance {
		err = errors.New(clockOffText(off))
	}
	if err == nil {
		w.wall, w.awake, w.failed = wall, awake, false
		return nil
	}
	if w.failed || ctx.Err() != nil {
		return nil
	}
	w.failed = true
	return err
}

// followClock keeps the guest's clock on the host's until stopClockWatch.
func (s *session) followClock(w *clockWatch) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(s.ctx))
	done := make(chan struct{})
	s.stopClock = func() { cancel(); <-done }
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.vm.p.done():
				return
			case <-s.d.fx.clk.after(s.d.clockEvery()):
			}
			if err := w.check(ctx); err != nil && !s.vm.exited() {
				sys.Interject(sys.WarnLine, "%v", err)
			}
		}
	}()
}

func (s *session) stopClockWatch() {
	if s.stopClock != nil {
		s.stopClock()
		s.stopClock = nil
	}
}
