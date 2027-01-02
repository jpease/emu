package vm

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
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

// longWaits is the rig's clock with every wait above seven hours, the deadline's and its warning's, left to the test.
type longWaits struct {
	*autoClock
	mu    sync.Mutex
	waits map[time.Duration]chan time.Time
}

func (c *longWaits) after(d time.Duration) <-chan time.Time {
	if d < 7*time.Hour {
		return c.autoClock.after(d)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waits[d] = ch
	return ch
}

// end ends the waits, the shortest first, and returns their lengths.
func (c *longWaits) end() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	ds := slices.Sorted(maps.Keys(c.waits))
	for _, d := range ds {
		c.waits[d] <- time.Time{}
		time.Sleep(100 * time.Millisecond) // the session acts on it
	}
	return ds
}

// A session at a terminal runs behind the relay, which warns ten minutes before the deadline. One without a terminal
// has the same deadline, no relay and no warning. The warning names the time of day the session ends at as it is when
// it shows: a sleep of the host since the start has moved it on.
func TestDeadlineWarning(t *testing.T) {
	for _, tc := range []struct {
		tty, raw bool
		slept    time.Duration
	}{{tty: true}, {tty: true, raw: true}, {}, {tty: true, slept: 2 * time.Hour}} {
		r := newRig(t)
		r.seed()
		r.toolHangs = true
		r.d.fx.tty = func() bool { return tc.tty }
		clk := &longWaits{autoClock: r.clk, waits: map[time.Duration]chan time.Time{}}
		r.d.fx.clk = clk
		ended := make(chan []time.Duration, 1)
		r.onTool = func(*fakeProc) {
			time.AfterFunc(200*time.Millisecond, func() {
				r.hostSleeps(tc.slept)
				ended <- clk.end()
			})
		}
		o := r.opts()
		o.RawTerminal = tc.raw
		rc, reason, err := r.runNoted(o)
		if err != nil || rc != 143 || reason != driver.EndDeadline {
			t.Fatalf("%+v: rc %d, reason %q, err %v; want the deadline", tc, rc, reason, err)
		}
		ends := <-ended
		if !tc.tty {
			if len(r.relays)+len(r.warnings) != 0 || len(ends) != 1 {
				t.Errorf("without a terminal: relays %v, warnings %q, waits %v", r.relays, r.warnings, ends)
			}
			continue
		}
		// Another wait can move the clock between the two waits' readings of it.
		if len(ends) != 2 || (ends[1]-ends[0]-10*time.Minute).Abs() > 10*time.Second {
			t.Errorf("%+v: waits %v, want the warning ten minutes before the end", tc, ends)
		}
		at := newAutoClock().t.Add(8*time.Hour + tc.slept).Local().Format("15:04")
		if !slices.Equal(r.relays, []bool{tc.raw}) || len(r.warnings) != 1 || !strings.Contains(r.warnings[0], "ends at "+at+" (--timeout 8h)") {
			t.Errorf("%+v: relays %v, warnings %q; want the end at %s", tc, r.relays, r.warnings, at)
		}
		if got := r.log(); slices.Index(got, "terminal restored") > slices.Index(got, "ssh status") {
			t.Errorf("the export started on a terminal in raw mode: %q", got)
		}
	}
}

// A session with a terminal on stdout or stderr and not on stdin has no relay. On both VM routes the tool's ssh writes
// to a terminal through the filter and to a file as it is, and raw_terminal passes everything.
func TestToolOutputIsFilteredWithoutTheRelay(t *testing.T) {
	const seqs = "\x1b]52;c;aGk=\a\x1b[6n|"
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	for _, plat := range []*platform{&macOS, &linux} {
		for _, tc := range []struct {
			name                string
			file, raw           bool
			terminal, elsewhere string
		}{
			{name: "both on the terminal", terminal: "out|err|"},
			{name: "stdout in a file", file: true, terminal: "err|", elsewhere: "out" + seqs},
			{name: "raw_terminal", raw: true, terminal: "out" + seqs + "err" + seqs},
		} {
			for _, limit := range []sys.Timeout{0, sys.Timeout(time.Hour)} {
				r := newRig(t)
				r.d.plat = plat
				master, slave, err := term.Open()
				if err != nil {
					t.Skipf("no pseudo-terminal: %v", err)
				}
				shown := make(chan string, 1)
				go func() {
					var b strings.Builder
					for buf := make([]byte, 1024); !strings.HasSuffix(b.String(), "END"); {
						n, err := master.Read(buf)
						if b.Write(buf[:n]); err != nil {
							break
						}
					}
					shown <- strings.TrimSuffix(b.String(), "END")
				}()
				file, err := os.Create(filepath.Join(t.TempDir(), "out"))
				if err != nil {
					t.Fatal(err)
				}
				s := r.d.newSession(context.Background(), sessionPlan{slug: r.slug, vmDir: r.vmDir, rawTerminal: tc.raw, command: []string{"claude"}})
				r.onTool = func(*fakeProc) {
					spec := r.starts[len(r.starts)-1]
					_, _ = io.WriteString(spec.io.stdout, "out"+seqs)
					_, _ = io.WriteString(spec.io.stderr, "err"+seqs)
				}
				stdin, stdout, stderr := os.Stdin, os.Stdout, os.Stderr
				os.Stdin, os.Stdout, os.Stderr = null, slave, slave
				if tc.file {
					os.Stdout = file
				}
				tio, err := s.toolStdio(driver.NewIdleWatch(limit, false, r.clk.now))
				if err == nil {
					_, err = s.spawnTool(context.Background(), tio)
					tio.close()
				}
				os.Stdin, os.Stdout, os.Stderr = stdin, stdout, stderr
				s.close()
				_, _ = io.WriteString(slave, "END") // closing the slave now could lose what the master has not read
				got := <-shown
				_, _, _ = slave.Close(), master.Close(), file.Close()
				kept, rerr := os.ReadFile(file.Name())
				if err != nil || rerr != nil || got != tc.terminal || string(kept) != tc.elsewhere {
					t.Errorf("%s, %s, idle %v: %v, %v, the terminal got %q, the file %q", plat.name, tc.name, limit, err, rerr, got, kept)
				}
			}
		}
	}
}
