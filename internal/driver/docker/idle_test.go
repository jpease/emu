package docker

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// stepClock lets each wait's time pass at once, then runs onAdvance before the waiter sees it.
type stepClock struct {
	mu        sync.Mutex
	t         time.Time
	onAdvance func(now time.Time)
}

func (c *stepClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) after(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.t = c.t.Add(d)
	now := c.t
	c.mu.Unlock()
	if c.onAdvance != nil {
		c.onAdvance(now)
	}
	ch := make(chan time.Time, 1)
	ch <- now
	return ch
}

// idleRig is an idleStop over a fake clock, recording the containers it stops.
type idleRig struct {
	clk     *stepClock
	notes   *driver.SessionNotes
	out     bytes.Buffer
	mu      sync.Mutex
	stopped []string
	ended   chan struct{} // closed by the first stop: the stopped session ends
}

func newIdleRig() *idleRig {
	return &idleRig{clk: &stepClock{t: time.Unix(1795000000, 0)}, notes: &driver.SessionNotes{}, ended: make(chan struct{})}
}

func (r *idleRig) stop(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped = append(r.stopped, name); len(r.stopped) == 1 {
		close(r.ended)
	}
	return nil
}

func (r *idleRig) idleStop(w *driver.IdleWatch) idleStop {
	return idleStop{watch: w, after: r.clk.after, notes: r.notes, name: "emu-claude-x-1", stop: r.stop, out: &r.out}
}

// A container whose tool writes nothing for --idle-timeout is stopped as at the deadline, with its own reason.
func TestIdleStopEndsASilentContainer(t *testing.T) {
	r := newIdleRig()
	w := driver.NewIdleWatch(sys.Timeout(30*time.Second), false, r.clk.now)
	r.idleStop(w).run(r.ended)
	if r.notes.Reason() != driver.EndIdle || len(r.stopped) != 1 || r.stopped[0] != "emu-claude-x-1" {
		t.Fatalf("reason %q, stopped %q; want %q and the container stopped", r.notes.Reason(), r.stopped, driver.EndIdle)
	}
	if got := r.out.String(); !strings.Contains(got, "produced no output for 30s (--idle-timeout 30s); stopping emu-claude-x-1") {
		t.Errorf("message %q", got)
	}
}

// A container whose tool keeps writing through the relayed stdout is never stopped, however long it runs.
func TestIdleStopSparesAChattyContainer(t *testing.T) {
	r := newIdleRig()
	limit := time.Minute
	w := driver.NewIdleWatch(sys.Timeout(limit), false, r.clk.now)
	stdout := w.Writer(&bytes.Buffer{})
	done, ended := make(chan struct{}), make(chan struct{})
	start := r.clk.now()
	r.clk.onAdvance = func(now time.Time) {
		_, _ = stdout.Write([]byte("working\n"))
		if now.Sub(start) >= 20*limit {
			select {
			case <-done:
			default:
				close(done) // the session ends on its own
			}
		}
	}
	go func() {
		defer close(ended)
		r.idleStop(w).run(done)
	}()
	<-ended
	if r.notes.Reason() != "" || len(r.stopped) != 0 {
		t.Fatalf("reason %q, stopped %q; want the chatty session left alone", r.notes.Reason(), r.stopped)
	}
}

// A session at a terminal gets no watchdog, and the banner names the limit only when one applies.
func TestIdleTimeoutIgnoredAtATerminal(t *testing.T) {
	if driver.NewIdleWatch(sys.Timeout(time.Minute), true, time.Now) != nil {
		t.Error("a terminal session got an idle watchdog")
	}
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev, Timeout: sys.Timeout(time.Hour), IdleTimeout: sys.Timeout(20 * time.Minute)}
	for _, tty := range []bool{true, false} {
		h := containerHost{term: "xterm", tty: tty, pid: 7, now: time.Unix(1795000000, 0)}
		p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
		if err != nil {
			t.Fatal(err)
		}
		named := strings.Contains(p.banner, "ends after 20m without output (--idle-timeout)")
		if p.tty != tty || named == tty {
			t.Errorf("tty %v: plan tty %v, banner %q", tty, p.tty, p.banner)
		}
	}
}

// A volume Docker cannot look for is not missing: nothing is removed.
func TestRemoveVolumesFailsWhenDockerCannotList(t *testing.T) {
	dir, child := inFakeDocker(t, "[ \"$1 $2\" = 'volume ls' ] && exit 1\nexit 0\n")
	if !child {
		return
	}
	if err := removeVolumes(stateVolumes(repo.SlugFor("/r/s"), driver.ScopeAll)); err == nil {
		t.Error("no error for a failed volume listing")
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calls), "volume rm") {
		t.Errorf("volumes removed:\n%s", calls)
	}
}
