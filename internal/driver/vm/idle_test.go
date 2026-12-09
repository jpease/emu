package vm

import (
	"context"
	"io"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
)

// runNoted runs a session of o and returns why the driver ended it, as the session record gets it.
func (r *rig) runNoted(o *driver.RunOptions) (int, string, error) {
	n := &driver.SessionNotes{}
	rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug, Notes: n})
	return rc, n.Reason(), err
}

// toolClock drives the tool through the rig's clock: at every wait that lets time pass, the tool writes to its
// stdout when chatty, and exits 0 once fake time is past the tool's start plus runFor.
func (r *rig) toolClock(t *testing.T, chatty bool, runFor time.Duration) {
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = devnull // the relayed output
	t.Cleanup(func() { os.Stdout = stdout; _ = devnull.Close() })
	var mu sync.Mutex
	var tp *fakeProc
	var out io.Writer
	var start time.Time
	r.toolHangs = true
	r.onTool = func(p *fakeProc) {
		r.mu.Lock()
		spec := r.starts[len(r.starts)-1]
		r.mu.Unlock()
		mu.Lock()
		tp, out, start = p, spec.io.stdout, r.clk.now()
		mu.Unlock()
	}
	r.clk.onAdvance = func() {
		mu.Lock()
		p, w, s := tp, out, start
		mu.Unlock()
		if p == nil {
			return
		}
		if chatty {
			_, _ = io.WriteString(w, "working\n")
		}
		if r.clk.now().Sub(s) >= runFor {
			p.exit(0)
		}
	}
}

// A tool that writes nothing for --idle-timeout is ended like one at the deadline, with its own reason, and its
// workspace is exported.
func TestIdleTimeoutEndsASilentTool(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	o := r.opts()
	o.IdleTimeout = sys.Timeout(30 * time.Second)
	rc, reason, err := r.runNoted(o)
	if err != nil || rc != 143 || reason != driver.EndIdle {
		t.Fatalf("rc %d, reason %q, err %v; want 143 and %q", rc, reason, err, driver.EndIdle)
	}
	got := r.log()
	if i := slices.Index(got, "signal tool TERM"); i < 0 || slices.Index(got, "ssh status") < i {
		t.Errorf("want the tool ended, then the export: %q", got)
	}
}

// A tool that keeps writing runs far past --idle-timeout and ends on its own.
func TestIdleTimeoutSparesAChattyTool(t *testing.T) {
	r := newRig(t)
	r.seed()
	limit := 2 * time.Minute
	r.toolClock(t, true, 10*limit)
	o := r.opts()
	o.IdleTimeout = sys.Timeout(limit)
	rc, reason, err := r.runNoted(o)
	if err != nil || rc != 0 || reason != "" {
		t.Fatalf("rc %d, reason %q, err %v; want the tool's own exit 0", rc, reason, err)
	}
	if slices.Contains(r.log(), "signal tool TERM") {
		t.Errorf("the chatty tool was ended: %q", r.log())
	}
}

// A session at a terminal never gets the watchdog: a silent tool runs past --idle-timeout.
func TestIdleTimeoutIgnoredAtATerminal(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.d.fx.tty = func() bool { return true }
	limit := 30 * time.Second
	r.toolClock(t, false, 10*limit)
	o := r.opts()
	o.IdleTimeout = sys.Timeout(limit)
	rc, reason, err := r.runNoted(o)
	if err != nil || rc != 0 || reason != "" {
		t.Fatalf("rc %d, reason %q, err %v; want the tool's own exit 0", rc, reason, err)
	}
}
