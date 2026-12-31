package docker

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

var testSession = SessionID{s: "emu-claude-repo-0a1b2c-4242"}

func TestWatchArgsRoundTrip(t *testing.T) {
	o := WatchOptions{PID: 4242, PIDStart: 1795895508261869, Session: testSession, Deadline: Deadline{Unix: 1795028801}, MinFree: 10 * sys.GiB}
	a := watchArgs(o)
	if a[0] != "watch" {
		t.Fatalf("watchArgs = %q; want the watch command first", a)
	}
	got, err := ParseWatch(a[1:])
	if err != nil || got != o {
		t.Errorf("ParseWatch(watchArgs(o)) = %+v, %v; want %+v", got, err, o)
	}
	o.MinFree = 0
	if got, err := ParseWatch(watchArgs(o)[1:]); err != nil || got != o {
		t.Errorf("no floor: %+v, %v", got, err)
	}
}

func TestParseWatchRefuses(t *testing.T) {
	good := watchArgs(WatchOptions{PID: 7, PIDStart: 9, Session: testSession, Deadline: Deadline{Unix: 5}, MinFree: 1})[1:]
	with := func(flag, value string) []string {
		a := slices.Clone(good)
		a[slices.Index(a, flag)+1] = value
		return a
	}
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{good[:len(good)-2], "missing --min-free"},
		{good[:len(good)-1], "--min-free needs a value"},
		{append(slices.Clone(good), "--pid", "8"), "--pid given twice"},
		{append(slices.Clone(good), "--bogus"), "unknown option: --bogus"},
		{append(slices.Clone(good), "x"), "unexpected argument: x"},
		{with("--pid", "0"), `bad --pid: "0"`},
		{with("--pid", "-3"), `bad --pid: "-3"`},
		{with("--pid", "99999999999"), `bad --pid: "99999999999"`},
		{with("--pid-start", "now"), `bad --pid-start: "now"`},
		{with("--session", "other"), `bad --session: "other"`},
		{with("--session", "emu-a/b"), `bad --session: "emu-a/b"`},
		{with("--deadline", "0"), `bad --deadline: "0"`},
		{with("--min-free", "10g"), `bad --min-free: "10g"`},
	} {
		_, err := ParseWatch(tc.args)
		var ue sys.UsageError
		if !errors.As(err, &ue) || ue.Msg != tc.msg {
			t.Errorf("ParseWatch(%q) = %v; want usage error %q", tc.args, err, tc.msg)
		}
	}
	if _, err := ParseWatch(append(slices.Clone(good), "-h")); !errors.As(err, new(sys.UsageError)) || !err.(sys.UsageError).Help {
		t.Errorf("-h: %v; want help", err)
	}
}

func TestParseSessionView(t *testing.T) {
	out := testSession.String() + "\trunning\nemu-keyproxy-4242\texited\n\n"
	v, err := parseSessionView(out, testSession)
	if err != nil || v.state != "running" || !slices.Equal(v.sidecars, []string{"emu-keyproxy-4242"}) || !v.present() {
		t.Errorf("parseSessionView = %+v, %v", v, err)
	}
	v, err = parseSessionView("emu-keyproxy-4242\trunning\n", testSession)
	if err != nil || v.state != "" || v.present() || len(v.sidecars) != 1 {
		t.Errorf("container gone: %+v, %v", v, err)
	}
	for _, s := range []string{"created", "running", "paused", "restarting", "removing"} {
		if !(sessionView{state: s}).present() {
			t.Errorf("%s: not present", s)
		}
	}
	for _, s := range []string{"", "exited", "dead"} {
		if (sessionView{state: s}).present() {
			t.Errorf("%q: present", s)
		}
	}
	if _, err := parseSessionView("no tab here\n", testSession); err == nil {
		t.Error("a line without a state parsed")
	}
}

// fakeDocker is the Docker and disk the watcher sees. Its stop and kill end the container; rm removes it.
type fakeDocker struct {
	mu       sync.Mutex
	state    string // the session container's; "" when there is none
	sidecars []string
	free     sys.Size
	freeErr  error    // the disk probe fails with it
	killErrs int      // kills that fail before one lands
	calls    []string // every call but ps
	psCalls  int
	psErrs   int // docker ps calls that fail before one answers
	tickers  int // tickers the watcher has made
}

func (f *fakeDocker) record(c string) {
	f.calls = append(f.calls, c)
}

// spawned counts what the watcher has run on the host so far: every docker command and disk reading.
func (f *fakeDocker) spawned() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.psCalls + len(f.calls)
}

func (f *fakeDocker) host(c *fakeClock) watchHost {
	return watchHost{
		now: c.now,
		newTicks: func() (<-chan time.Time, func()) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.tickers++
			return c.ticks, func() {}
		},
		ps: func(id SessionID) (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.psCalls++
			if f.psErrs > 0 {
				f.psErrs--
				return "", errors.New("Cannot connect to the Docker daemon")
			}
			var b strings.Builder
			if f.state != "" {
				b.WriteString(id.String() + "\t" + f.state + "\n")
			}
			for _, s := range f.sidecars {
				b.WriteString(s + "\trunning\n")
			}
			return b.String(), nil
		},
		disk: sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.record("df")
			return f.free, f.freeErr
		}},
		stop: func(name string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.record("stop " + name)
			f.state = "exited"
			return nil
		},
		kill: func(name string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.record("kill " + name)
			if f.killErrs > 0 {
				f.killErrs--
				return errors.New("daemon busy")
			}
			f.state = "exited"
			return nil
		},
		remove: func(name string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.record("rm " + name)
			if name == testSession.String() {
				f.state = ""
			}
			f.sidecars = slices.DeleteFunc(f.sidecars, func(s string) bool { return s == name })
			return nil
		},
		removeNet: func(name string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.record("netrm " + name)
			return nil
		},
	}
}

func (f *fakeDocker) set(state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
}

func (f *fakeDocker) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// fakeClock moves only when the test ticks it; each tick is the watcher's next second.
type fakeClock struct {
	mu    sync.Mutex
	t     time.Time
	ticks chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Unix(1795000000, 0), ticks: make(chan time.Time)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// advance moves the clock by d and delivers a tick, returning once the watcher has taken it.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	t := c.t
	c.mu.Unlock()
	c.ticks <- t
}

// skip moves the clock by d without a tick: time passing while the watcher is not listening.
func (c *fakeClock) skip(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeParent is emu run as the watcher sees it. ready, when set, is closed once the watcher waits on its exit.
type fakeParent struct {
	start    sys.ProcStart
	alive    bool
	exited   chan error
	notified bool
	ready    chan struct{}
}

func (p *fakeParent) procs() procHost {
	return procHost{
		start: func(int) (sys.ProcStart, bool, error) { return p.start, p.alive, nil },
		notifyExit: func(int, <-chan struct{}) (<-chan error, error) {
			p.notified = true
			if p.ready != nil {
				close(p.ready)
			}
			return p.exited, nil
		},
	}
}

const testStart = sys.ProcStart(1795895508261869)

func watchOpts(c *fakeClock, deadlineIn time.Duration) WatchOptions {
	return WatchOptions{PID: 4242, PIDStart: testStart, Session: testSession,
		Deadline: Deadline{Unix: c.now().Add(deadlineIn).Unix()}, MinFree: 2 * sys.GiB}
}

// startWatch runs the watcher in the background; its result arrives on the channel.
func startWatch(o WatchOptions, p *fakeParent, f *fakeDocker, c *fakeClock) <-chan error {
	errc := make(chan error, 1)
	go func() { errc <- watch(o, p.procs(), f.host(c)) }()
	return errc
}

// tickUntilDone ticks the clock a second at a time until the watcher returns, at most limit times.
func tickUntilDone(t *testing.T, c *fakeClock, errc <-chan error, limit int) error {
	t.Helper()
	for range limit {
		select {
		case err := <-errc:
			return err
		case c.ticks <- c.next():
		}
	}
	select {
	case err := <-errc:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("watcher still running after %d ticks", limit)
		return nil
	}
}

// next advances the clock a second and returns the new time, for a tick about to be sent.
func (c *fakeClock) next() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

// waitFor waits, in real time, for what a goroutine beside the watcher's loop does.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("condition not met within 5 s")
		}
	}
}

// While emu run lives the watcher starts no docker command, takes no disk reading and makes no timer, however long
// the session runs and whatever happens to its container: it ended, or it was removed underneath. Once emu run
// exits it takes over and reads Docker.
func TestWatchSpawnsNothingWhileParentLives(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "running", sidecars: []string{"emu-keyproxy-4242"}, free: sys.GiB}
	p := &fakeParent{start: testStart, alive: true, exited: make(chan error), ready: make(chan struct{})}
	errc := startWatch(watchOpts(c, -time.Hour), p, f, c)
	<-p.ready
	for _, state := range []string{"running", "exited", ""} {
		f.set(state)
		c.skip(8 * time.Hour)
		select {
		case err := <-errc:
			t.Fatalf("watcher returned while emu run lives (container %q): %v", state, err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	f.mu.Lock()
	psCalls, tickers := f.psCalls, f.tickers
	f.mu.Unlock()
	if got := f.spawned(); got != 0 || psCalls != 0 || tickers != 0 || len(f.recorded()) != 0 {
		t.Fatalf("while emu run lives: %d host commands (%q), %d ps, %d tickers; want none", got, f.recorded(), psCalls, tickers)
	}
	p.exited <- nil
	waitFor(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.tickers > 0 }) // taken over, grace running
	c.skip(startGrace + time.Minute)
	if err := tickUntilDone(t, c, errc, 5); err != nil {
		t.Fatal(err)
	}
	if f.tickers != 1 {
		t.Errorf("%d tickers after emu run exited; want the one takeOver makes", f.tickers)
	}
}

// A container that ended while emu run lived and emu run then died unnoticed: the watcher finds it gone at takeover,
// removes it, its sidecars and the networks, and does not stop, kill or read the disk.
func TestWatchCleansUpAfterContainerEndedFirst(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "exited", sidecars: []string{"emu-keyproxy-4242"}, free: sys.GiB}
	p := &fakeParent{start: testStart, alive: true, exited: make(chan error, 1)}
	errc := startWatch(watchOpts(c, -time.Hour), p, f, c)
	p.exited <- nil
	if err := tickUntilDone(t, c, errc, 5); err != nil {
		t.Fatal(err)
	}
	name := testSession.String()
	want := []string{"rm " + name, "rm emu-keyproxy-4242", "netrm " + testSession.KeysNetwork(),
		"netrm " + testSession.MCPNetwork(), "netrm " + testSession.Network()}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

// A docker ps that fails, as while the daemon restarts, is not taken for a gone container: the watcher acts on
// nothing until a read succeeds.
func TestWatchRetriesFailedDockerRead(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "exited", psErrs: 3, free: sys.GiB}
	p := &fakeParent{alive: false}
	errc := startWatch(watchOpts(c, -time.Hour), p, f, c)
	for range 3 {
		c.advance(time.Second)
	}
	waitFor(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.psCalls >= 3 })
	if got := f.recorded(); len(got) != 0 {
		t.Fatalf("acted on a failed read: %q", got)
	}
	if err := tickUntilDone(t, c, errc, 5); err != nil {
		t.Fatal(err)
	}
	if got := f.recorded(); len(got) == 0 || got[0] != "rm "+testSession.String() {
		t.Errorf("calls %q; want the container removed once a read succeeds", got)
	}
}

// Once emu run exits, the watcher stops the container at the deadline, then removes it, its sidecars and network.
func TestWatchTakesOverAfterParentExits(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "running", sidecars: []string{"emu-keyproxy-4242"}, free: 10 * sys.GiB}
	p := &fakeParent{start: testStart, alive: true, exited: make(chan error, 1)}
	o := watchOpts(c, 10*time.Second)
	errc := startWatch(o, p, f, c)
	c.skip(2 * time.Second)
	if got := f.recorded(); len(got) != 0 || f.spawned() != 0 {
		t.Fatalf("acted while emu run lives: %q", got)
	}
	p.exited <- nil
	stop := "stop " + testSession.String()
	for range 5 { // to 3 s before the deadline
		c.advance(time.Second)
	}
	if got := f.recorded(); slices.Contains(got, stop) || !slices.Contains(got, "df") {
		t.Fatalf("after the exit, before the deadline: %q; want floor readings and no stop", got)
	}
	for range 3 {
		c.advance(time.Second)
	}
	// The stop runs beside the loop, as `docker stop -t 10` takes up to 10 s; ticks must not outrun it here.
	waitFor(t, func() bool { return slices.Contains(f.recorded(), stop) })
	if err := tickUntilDone(t, c, errc, 5); err != nil {
		t.Fatal(err)
	}
	got := slices.DeleteFunc(f.recorded(), func(s string) bool { return s == "df" })
	want := []string{"stop " + testSession.String(), "rm " + testSession.String(), "rm emu-keyproxy-4242",
		"netrm " + testSession.KeysNetwork(), "netrm " + testSession.MCPNetwork(), "netrm " + testSession.Network()}
	if !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

// A pid whose start time is not the one emu run recorded belongs to another process: the watcher refuses at once,
// without waiting on it or touching Docker.
func TestWatchRefusesReusedPid(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "running"}
	p := &fakeParent{start: testStart + 1, alive: true, exited: make(chan error)}
	err := watch(watchOpts(c, time.Hour), p.procs(), f.host(c))
	if err == nil || !strings.Contains(err.Error(), "not the emu run") {
		t.Errorf("watch = %v; want a refusal", err)
	}
	if p.notified || f.psCalls != 0 || len(f.recorded()) != 0 {
		t.Errorf("notified %v, ps calls %d, calls %q; want nothing", p.notified, f.psCalls, f.recorded())
	}
}

// Below the floor the watcher kills the container, retrying each second until a kill lands, with one reading.
func TestWatchRetriesFloorKill(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "running", free: sys.GiB, killErrs: 2}
	p := &fakeParent{alive: false} // emu run already gone: take over at once
	errc := startWatch(watchOpts(c, time.Hour), p, f, c)
	if err := tickUntilDone(t, c, errc, 10); err != nil {
		t.Fatal(err)
	}
	name := testSession.String()
	want := []string{"df", "kill " + name, "kill " + name, "kill " + name, "rm " + name, "netrm " + testSession.KeysNetwork(),
		"netrm " + testSession.MCPNetwork(), "netrm " + testSession.Network()}
	if got := f.recorded(); !slices.Equal(got, want) || p.notified {
		t.Errorf("calls %q, notified %v; want %q and no kqueue wait", got, p.notified, want)
	}
}

// A disk probe that keeps failing breaches the floor after the bound, and the watcher kills the container.
func TestWatchKillsWhenFloorUnmeasured(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{state: "running", free: 50 * sys.GiB, freeErr: errors.New("proxy down")}
	p := &fakeParent{alive: false}
	errc := startWatch(watchOpts(c, time.Hour), p, f, c)
	if err := tickUntilDone(t, c, errc, 60); err != nil {
		t.Fatal(err)
	}
	name := testSession.String()
	if got := f.recorded(); !slices.Contains(got, "kill "+name) {
		t.Errorf("calls %q; want a kill after the failed readings", got)
	}
}

// A container emu run's docker client has not created yet is waited for, but not forever.
func TestWatchWaitsForAContainerNotYetCreated(t *testing.T) {
	c := newFakeClock()
	f := &fakeDocker{free: 10 * sys.GiB}
	p := &fakeParent{alive: false}
	errc := startWatch(watchOpts(c, time.Hour), p, f, c)
	c.advance(0) // taken only once the watcher has taken over, so the grace runs from now
	c.advance(30 * time.Second)
	select {
	case err := <-errc:
		t.Fatalf("gave up within the grace: %v", err)
	default:
	}
	// The watcher may still be on the last tick: once past the grace it can return at any tick, so only tick while it runs.
	c.mu.Lock()
	c.t = c.t.Add(30 * time.Second)
	c.mu.Unlock()
	if err := tickUntilDone(t, c, errc, 3); err != nil {
		t.Fatal(err)
	}
	if got, want := f.recorded(), []string{"netrm " + testSession.KeysNetwork(), "netrm " + testSession.MCPNetwork(), "netrm " + testSession.Network()}; !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

func TestLockWatch(t *testing.T) {
	dir := t.TempDir()
	release, err := lockWatch(dir, testSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockWatch(dir, testSession); err == nil || !strings.Contains(err.Error(), "another emu watch") {
		t.Errorf("second lock: %v; want a refusal", err)
	}
	other, err := lockWatch(dir, SessionID{s: "emu-shell-repo-0a1b2c-7"})
	if err != nil {
		t.Errorf("another session's lock: %v", err)
	} else {
		other()
	}
	release()
	if _, err := os.Stat(filepath.Join(dir, testSession.String()+".watch")); !os.IsNotExist(err) {
		t.Errorf("lock file left behind: %v", err)
	}
	again, err := lockWatch(dir, testSession)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again()
}
