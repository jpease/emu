package docker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
)

var reapStepNames = [...]string{"sessions", "sidecars", "networks", "stages"}

// reapProbe is the host a reap run sees: Docker's answer and its four listings. Each call is recorded, in order, so a
// test counts what a run asked of Docker.
type reapProbe struct {
	up       bool
	readyErr error
	listed   [len(reapStepNames)]int
	errs     [len(reapStepNames)]error
	calls    []string
	onStep   func(name string)
}

func newReapProbe() *reapProbe { return &reapProbe{up: true} }

func (p *reapProbe) host() reapHost {
	h := reapHost{ready: func() (bool, error) {
		p.calls = append(p.calls, "docker version")
		return p.up, p.readyErr
	}}
	for i, name := range reapStepNames {
		h.steps = append(h.steps, func() (int, []error) {
			p.calls = append(p.calls, name)
			if p.onStep != nil {
				p.onStep(name)
			}
			if p.errs[i] != nil {
				return p.listed[i], []error{p.errs[i]}
			}
			return p.listed[i], nil
		})
	}
	return h
}

// allCalls is a run that asks Docker whether it answers and then lists every kind of object once.
var allCalls = []string{"docker version", "sessions", "sidecars", "networks", "stages"}

var reapNow = time.Unix(1_800_000_000, 0)

// openReapGate is a gate with the lock taken, as a run that looks holds it.
func openReapGate(stateDir string, now time.Time) *reapGate {
	g := newReapGate(stateDir, now)
	g.acquire()
	return g
}

func present(path string) bool { _, err := os.Lstat(path); return err == nil }

// stateWithMarker is a state directory whose marker was last touched at mtime.
func stateWithMarker(t *testing.T, mtime time.Time) string {
	t.Helper()
	state := t.TempDir()
	if err := driver.Stamp(reapPath(state, reapMarker), mtime); err != nil {
		t.Fatal(err)
	}
	return state
}

// A process that has marked itself, as one does before it creates an object reap acts on. The lock is dropped at the
// end of the test, as the kernel drops it when the process dies.
func markedBy(t *testing.T, state string) {
	t.Helper()
	if err := holdMarker(state, reapNow); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropMarks(state) })
}

// dropMarks closes the markers this process holds under state, which is what the death of a process does to them.
func dropMarks(state string) {
	reapMarks.Lock()
	defer reapMarks.Unlock()
	path := reapPath(state, reapMarker)
	if f := reapMarks.held[path]; f != nil {
		_ = f.Close()
		delete(reapMarks.held, path)
	}
}

// With no marker, no object of emu's can exist, and reap starts no process at all: not docker version, not a listing.
func TestReapWithoutAMarkerSpawnsNothing(t *testing.T) {
	state := t.TempDir()
	if err := driver.Stamp(reapPath(state, reapSwept), reapNow); err != nil {
		t.Fatal(err)
	}
	p := newReapProbe()
	for i := range 100 { // 100 ticks of 10 s
		if err := reapRun(p.host(), state, reapNow.Add(time.Duration(i)*10*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.calls) != 0 {
		t.Errorf("an idle host: %q; want no call", p.calls)
	}
	if present(reapPath(state, reapMarker)) {
		t.Error("reap made a marker where nothing was listed")
	}
}

// With a marker and nothing to list, reap asks Docker no more than the probe and the listings, and then the marker is
// gone and the next ticks ask nothing.
func TestReapWithAMarkerAndNothingListedClearsIt(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	p := newReapProbe()
	if err := reapRun(p.host(), state, reapNow); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.calls, allCalls) {
		t.Errorf("calls %q; want %q", p.calls, allCalls)
	}
	if !present(reapPath(state, reapMarker)) {
		t.Error("the first quiet observation removed the marker")
	}
	if err := reapRun(p.host(), state, reapNow.Add(reapSettle)); err != nil {
		t.Fatal(err)
	}
	if present(reapPath(state, reapMarker)) {
		t.Error("the marker stayed although every listing was empty for the settle")
	}
	reapNow := reapNow.Add(reapSettle)
	p.calls = nil
	if err := reapRun(p.host(), state, reapNow.Add(10*time.Second)); err != nil || len(p.calls) != 0 {
		t.Errorf("the next tick: %q, %v; want no call", p.calls, err)
	}
}

// The marker outlives the last sign of life by reapSettle, so that a docker client a killed emu run left behind can
// finish creating its container before the marker is gone.
func TestReapClearsTheMarkerOnlyOnceItIsQuiet(t *testing.T) {
	state := stateWithMarker(t, reapNow)
	p := newReapProbe()
	for _, tc := range []struct {
		after time.Duration
		gone  bool
	}{{10 * time.Second, false}, {reapSettle + 9*time.Second, false}, {reapSettle + 10*time.Second, true}} {
		if err := reapRun(p.host(), state, reapNow.Add(tc.after)); err != nil {
			t.Fatal(err)
		}
		if gone := !present(reapPath(state, reapMarker)); gone != tc.gone {
			t.Fatalf("%s after the last sign of life: marker gone = %v, want %v", tc.after, gone, tc.gone)
		}
	}
}

// Anything listed, any failure, and a Docker that does not answer keep the marker, and each is a sign of life that
// starts the settle over.
func TestReapKeepsTheMarkerWhileAnythingIsLeft(t *testing.T) {
	old := reapNow.Add(-time.Hour)
	for name, set := range map[string]func(*reapProbe){
		"a session container": func(p *reapProbe) { p.listed[0] = 1 },
		"a sidecar":           func(p *reapProbe) { p.listed[1] = 1 },
		"a network":           func(p *reapProbe) { p.listed[2] = 1 },
		"a verify stage":      func(p *reapProbe) { p.listed[3] = 1 },
		"a failed listing":    func(p *reapProbe) { p.errs[1] = errors.New("docker ps failed") },
		"no daemon":           func(p *reapProbe) { p.up = false },
	} {
		state := stateWithMarker(t, old)
		p := newReapProbe()
		set(p)
		err := reapRun(p.host(), state, reapNow)
		if name == "a failed listing" && err == nil {
			t.Errorf("%s: the failure was not returned", name)
		}
		if !present(reapPath(state, reapMarker)) {
			t.Errorf("%s: the marker was removed", name)
		}
		if fi, err := os.Stat(reapPath(state, reapMarker)); err != nil || !fi.ModTime().Equal(reapNow) {
			t.Errorf("%s: marker time %v, %v; want the settle restarted at %v", name, fi, err, reapNow)
		}
		if name != "no daemon" && !slices.Equal(p.calls, allCalls) {
			t.Errorf("%s: calls %q; want every listing", name, p.calls)
		}
	}
}

// A SIGKILLed emu run leaves its container behind and takes its lock with it. Reap then still looks, for as long as
// the container is listed, and clears the marker only once it is gone.
func TestReapOfAKilledSessionStillLooksAtItsContainer(t *testing.T) {
	state := t.TempDir()
	if err := holdMarker(state, reapNow); err != nil { // emu run marks itself before it creates anything
		t.Fatal(err)
	}
	p := newReapProbe()
	p.listed[0] = 0 // its container does not exist yet: planning a session lists nothing
	if err := reapRun(p.host(), state, reapNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.calls, allCalls) || !present(reapPath(state, reapMarker)) {
		t.Fatalf("with emu run alive: calls %q, marker kept %v; want a full run and the marker kept however long it has been quiet",
			p.calls, present(reapPath(state, reapMarker)))
	}

	dropMarks(state) // kill -9
	p = newReapProbe()
	p.listed[0] = 1 // the container it started
	later := reapNow.Add(2 * time.Hour)
	for i := range 3 {
		p.calls = nil
		if err := reapRun(p.host(), state, later.Add(time.Duration(i)*10*time.Second)); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.calls, allCalls) || !present(reapPath(state, reapMarker)) {
			t.Fatalf("tick %d with the container listed: calls %q, marker kept %v", i, p.calls, present(reapPath(state, reapMarker)))
		}
	}

	p.listed[0] = 0 // reaped, or its deadline passed and it was stopped and removed
	end := later.Add(time.Minute)
	if err := reapRun(p.host(), state, end); err != nil || !present(reapPath(state, reapMarker)) {
		t.Fatalf("the first tick without it: %v, marker kept %v; want the settle first", err, present(reapPath(state, reapMarker)))
	}
	if err := reapRun(p.host(), state, end.Add(reapSettle)); err != nil || present(reapPath(state, reapMarker)) {
		t.Errorf("after the settle: %v, marker kept %v; want it removed", err, present(reapPath(state, reapMarker)))
	}
}

// The marker exists, and is locked, before the process that took it has created anything: a reap sees a lock it cannot
// take, so it cannot clear the marker whatever it lists.
func TestAMarkedProcessKeepsItsMarkerFromReap(t *testing.T) {
	state := t.TempDir()
	markedBy(t, state)
	g := openReapGate(state, reapNow)
	defer g.release()
	if !g.marked || g.lock != nil {
		t.Fatalf("marked %v, lock %v; want a marker reap cannot lock", g.marked, g.lock)
	}
	if g.idle() {
		t.Error("reap would return without looking while a process holds the marker")
	}
	dropMarks(state)
	g2 := openReapGate(state, reapNow)
	defer g2.release()
	if g2.lock == nil {
		t.Error("the marker stayed locked after its process was gone")
	}
}

// A process that starts while reap is deciding waits for the lock. If reap removed the marker meanwhile, the process
// marks again before it goes on, so what it then creates is covered.
func TestAStartingProcessMarksAgainAfterAReapRemovedTheMarker(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	if err := driver.Stamp(reapPath(state, reapQuiet), reapNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := openReapGate(state, reapNow)
	if g.lock == nil {
		t.Fatal("the reap run could not lock an unheld marker")
	}
	done := make(chan error, 1)
	go func() { done <- holdMarker(state, reapNow) }()
	if err := g.finish(false); err != nil { // listings empty, quiet for an hour: the marker goes, and the lock with it
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the starting process never got the marker")
	}
	t.Cleanup(func() { dropMarks(state) })
	path := reapPath(state, reapMarker)
	reapMarks.Lock()
	f := reapMarks.held[path]
	reapMarks.Unlock()
	if f == nil || !sameFile(f, path) {
		t.Fatal("the process holds a marker nothing names")
	}
	g2 := openReapGate(state, reapNow)
	defer g2.release()
	if !g2.marked || g2.lock != nil {
		t.Errorf("after the race: marked %v, lock %v; want a held marker", g2.marked, g2.lock)
	}
}

// Reap may remove the marker between a process's open and its lock; the lock would then be on a file nothing names.
func TestLockMarkerOpensAgainWhenTheMarkerIsRemovedUnderIt(t *testing.T) {
	path := reapPath(t.TempDir(), reapMarker)
	removed := false
	f, err := lockMarker(path, time.Minute, func() {
		if !removed {
			removed = true
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if !removed || !sameFile(f, path) {
		t.Errorf("removed %v, path names the locked file %v", removed, sameFile(f, path))
	}
}

// A reap run that never lets go does not hold a starting process for ever: it gives up after its wait and the
// process refuses to create anything unmarked.
func TestLockMarkerGivesUpOnAReapRunThatNeverEnds(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	g := openReapGate(state, reapNow)
	if g.lock == nil {
		t.Fatal("the reap run could not lock an unheld marker")
	}
	defer g.release()
	if f, err := lockMarker(reapPath(state, reapMarker), 50*time.Millisecond, nil); err == nil {
		_ = f.Close()
		t.Fatal("a process took the marker from a reap run that holds it")
	}
}

// A marker that is deleted while its process lives is made again at the process's next object.
func TestHoldMarkerMakesAnotherWhenItWasDeleted(t *testing.T) {
	state := t.TempDir()
	markedBy(t, state)
	path := reapPath(state, reapMarker)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := holdMarker(state, reapNow); err != nil {
		t.Fatal(err)
	}
	if !present(path) {
		t.Fatal("the marker was not made again")
	}
	if g := openReapGate(state, reapNow); g.lock != nil {
		t.Error("the new marker is not held")
	}
}

// A marker reap cannot interpret is a marker: it looks. Only a marker known to be absent lets it return.
func TestReapLooksWhenTheMarkerCannotBeRead(t *testing.T) {
	for name, setup := range map[string]func(state string) error{
		"a directory": func(state string) error { return os.MkdirAll(reapPath(state, reapMarker), 0o700) },
		"under a file": func(state string) error {
			return os.WriteFile(filepath.Join(state, "reap"), []byte("not a directory"), 0o600)
		},
		"garbage": func(state string) error {
			if err := os.MkdirAll(filepath.Dir(reapPath(state, reapMarker)), 0o700); err != nil {
				return err
			}
			return os.WriteFile(reapPath(state, reapMarker), []byte("\x00\xff garbage"), 0o600)
		},
	} {
		state := t.TempDir()
		if err := setup(state); err != nil {
			t.Fatal(err)
		}
		p := newReapProbe()
		_ = reapRun(p.host(), state, reapNow) // a marker nothing can write to may report that
		if !slices.Equal(p.calls, allCalls) {
			t.Errorf("%s: calls %q; want a full run", name, p.calls)
		}
	}
}

// A run with no marker still looks once a day, which finds an object made by an emu that wrote no marker; what it
// finds it keeps a marker for, so the following ticks keep looking until it is gone.
func TestReapBackstopAdoptsWhatItFinds(t *testing.T) {
	state := t.TempDir()
	p := newReapProbe()
	if err := reapRun(p.host(), state, reapNow); err != nil || !slices.Equal(p.calls, allCalls) {
		t.Fatalf("the first run: %q, %v; want one full run", p.calls, err)
	}
	if present(reapPath(state, reapMarker)) {
		t.Fatal("a marker made where nothing was found")
	}
	p.calls = nil
	for _, after := range []time.Duration{10 * time.Second, time.Hour, 24*time.Hour - time.Second} {
		if err := reapRun(p.host(), state, reapNow.Add(after)); err != nil || len(p.calls) != 0 {
			t.Fatalf("%s later: %q, %v; want no call within the day", after, p.calls, err)
		}
	}

	day := reapNow.Add(24 * time.Hour)
	p.listed[0] = 1 // a container made by an emu that wrote no marker
	if err := reapRun(p.host(), state, day); err != nil || !slices.Equal(p.calls, allCalls) {
		t.Fatalf("the daily run: %q, %v", p.calls, err)
	}
	if !present(reapPath(state, reapMarker)) {
		t.Fatal("the backstop found a container and made no marker")
	}
	p.calls = nil
	if err := reapRun(p.host(), state, day.Add(10*time.Second)); err != nil || !slices.Equal(p.calls, allCalls) {
		t.Errorf("the next tick: %q, %v; want it to look again", p.calls, err)
	}
}

// A Docker that does not answer spends nothing: the daily look is made again on the next tick, so an unmarked leak
// is not left for a day by a daemon that was down at the sweep.
func TestReapBackstopWithNoDaemonIsNotSpent(t *testing.T) {
	state := t.TempDir()
	p := newReapProbe()
	p.up = false
	if err := reapRun(p.host(), state, reapNow); err != nil || !slices.Equal(p.calls, []string{"docker version"}) {
		t.Fatalf("calls %q, %v; want one probe", p.calls, err)
	}
	if present(reapPath(state, reapSwept)) || present(reapPath(state, reapMarker)) {
		t.Error("a run that listed nothing stamped the day or made a marker")
	}
	p.up = true
	p.calls = nil
	if err := reapRun(p.host(), state, reapNow.Add(10*time.Second)); err != nil || !slices.Equal(p.calls, allCalls) {
		t.Fatalf("next tick: %q, %v; want the sweep", p.calls, err)
	}
	if !present(reapPath(state, reapSwept)) {
		t.Error("a sweep that listed everything did not spend the day")
	}
}

// A sweep with a failed listing does not spend the day either.
func TestReapSweepWithAFailedListingIsNotSpent(t *testing.T) {
	state := t.TempDir()
	p := newReapProbe()
	p.errs[2] = errors.New("docker network ls failed")
	if err := reapRun(p.host(), state, reapNow); err == nil {
		t.Fatal("the failure was not returned")
	}
	if present(reapPath(state, reapSwept)) {
		t.Error("the day was spent on a sweep that failed")
	}
}

// The marker's time is refreshed only by runs that see a live holder, so a gap in runs after a holder died must not
// count as quiet: the settle runs from the first run that sees the marker unheld, and a new holder restarts it.
func TestReapSettleCountsFromTheFirstQuietObservation(t *testing.T) {
	state := stateWithMarker(t, reapNow)
	p := newReapProbe()
	later := reapNow.Add(time.Hour) // no tick for an hour, the holder was killed meanwhile
	if err := reapRun(p.host(), state, later); err != nil || !present(reapPath(state, reapMarker)) {
		t.Fatalf("the first tick after the gap: %v, marker kept %v; want it kept", err, present(reapPath(state, reapMarker)))
	}
	markedBy(t, state) // a new holder, who dies at once
	dropMarks(state)
	_ = os.Chtimes(reapPath(state, reapMarker), later.Add(5*time.Second), later.Add(5*time.Second))
	if err := reapRun(p.host(), state, later.Add(reapSettle)); err != nil || !present(reapPath(state, reapMarker)) {
		t.Fatalf("a holder came and went after the first observation: %v, marker kept %v; want the count restarted", err, present(reapPath(state, reapMarker)))
	}
	if err := reapRun(p.host(), state, later.Add(2*reapSettle)); err != nil || present(reapPath(state, reapMarker)) {
		t.Errorf("a settle after the restart: %v, marker kept %v; want it removed", err, present(reapPath(state, reapMarker)))
	}
}

// The probe runs before the exclusive lock, and a run cut by its limit keeps the marker and says so.
func TestReapProbesBeforeLockingAndIsBoundedWhileLocked(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	p := newReapProbe()
	h := p.host()
	ready := h.ready
	h.ready = func() (bool, error) {
		f, err := lockMarker(reapPath(state, reapMarker), 0, nil)
		if err != nil {
			t.Errorf("the probe ran under the exclusive lock: %v", err)
		} else {
			_ = f.Close()
		}
		return ready()
	}
	unblock := make(chan struct{})
	aborted := make(chan struct{})
	h.steps[0] = func() (int, []error) { <-unblock; return 0, nil }
	h.limit = 50 * time.Millisecond
	h.abort = func() {
		if f, err := lockMarker(reapPath(state, reapMarker), 0, nil); err == nil {
			_ = f.Close()
			t.Error("the run did not hold the lock when it was cut")
		}
		close(aborted)
		close(unblock)
	}
	if err := reapRun(h, state, reapNow); err == nil {
		t.Error("a cut run reported success")
	}
	select {
	case <-aborted:
	default:
		t.Error("the limit never fired")
	}
	if !present(reapPath(state, reapMarker)) || present(reapPath(state, reapSwept)) {
		t.Error("a cut run removed the marker or spent the day")
	}
	if g := openReapGate(state, reapNow); g.lock == nil {
		t.Error("the lock was not released")
	} else {
		g.release()
	}
}

// A docker CLI that is not there is the run's error; the marker stays for when it is.
func TestReapReportsAMissingDockerCLI(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	p := newReapProbe()
	p.readyErr = errors.New("docker CLI not found")
	if err := reapRun(p.host(), state, reapNow); err == nil {
		t.Error("a missing docker CLI was not reported")
	}
	if !present(reapPath(state, reapMarker)) {
		t.Error("the marker went although nothing was listed")
	}
}

// The reaper holds the marker exclusively, so a process of it that asked for the marker would wait for itself.
func TestMarkingInsideAReapRunDoesNotWait(t *testing.T) {
	state := stateWithMarker(t, reapNow.Add(-time.Hour))
	// Other tests of this process may hold markers of their own state directories.
	reapMarks.Lock()
	before := len(reapMarks.held)
	reapMarks.Unlock()
	p := newReapProbe()
	p.onStep = func(name string) {
		if name != "sessions" {
			return
		}
		done := make(chan error, 1)
		go func() { done <- holdMarker(state, reapNow) }()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("marking inside a reap run waited for the run's own lock")
		}
	}
	if err := reapRun(p.host(), state, reapNow); err != nil {
		t.Fatal(err)
	}
	reapMarks.Lock()
	n := len(reapMarks.held)
	reapMarks.Unlock()
	if n != before {
		t.Errorf("the reaper holds %d markers of its own", n-before)
	}
}

// markReapable marks the state directory the environment names, and a docker command that creates an object is built
// only after it did; when the marker cannot be made the command fails instead of running unwatched.
func TestReapableMarksBeforeTheCommandCanRun(t *testing.T) {
	state := t.TempDir()
	t.Setenv("EMU_STATE", state)
	t.Cleanup(func() { dropMarks(state) })
	_ = newHelper(context.Background(), &config.Config{}, helperArgs()) // builds the docker client; starts nothing
	if !present(reapPath(state, reapMarker)) {
		t.Fatal("a helper container was prepared without a marker")
	}
	if g := openReapGate(state, reapNow); g.lock != nil {
		t.Error("the helper's process does not hold the marker")
	}

	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "reap"), nil, 0o600); err != nil { // the marker's directory cannot be made
		t.Fatal(err)
	}
	t.Setenv("EMU_STATE", broken)
	if err := markReapable(); err == nil {
		t.Fatal("a marker was made under a file")
	}
	if cmd := reapable(exec.Command("true")); cmd.Err == nil {
		t.Error("a command whose marker cannot be made was left runnable")
	}
}

func TestLiveMembers(t *testing.T) {
	ms := []sessionMember{
		{Name: "emu-a", Session: "emu-a", State: "exited"},      // an ended session container without a deadline stays listed: no work
		{Name: "emu-b", Session: "emu-b", State: "running"},     // a live session
		{Name: "emu-b-keys", Session: "emu-b", State: "exited"}, // a sidecar is work however it stands
		{Name: "emu-c", Session: "emu-c", State: "created"},
		{Name: "emu-d", Session: "emu-d", State: "dead"},
		{Name: "emu-e", Session: "emu-e", State: "exited", Deadline: Deadline{Unix: 1}}, // the reaper removes it once its deadline has passed
	}
	if got := liveMembers(ms); got != 4 {
		t.Errorf("liveMembers = %d, want 3", got)
	}
	if got := liveMembers(nil); got != 0 {
		t.Errorf("liveMembers(nil) = %d", got)
	}
}

// A step may hand back a nil error for work that went well, which is no failure: the look is spent.
func TestReapStepWithANilErrorSpendsTheDay(t *testing.T) {
	state := t.TempDir()
	p := newReapProbe()
	h := p.host()
	networks := h.steps[2]
	h.steps[2] = func() (int, []error) { n, _ := networks(); return n, []error{nil} } // as newReapHost's network step
	for i := range 2 {
		if err := reapRun(h, state, reapNow.Add(time.Duration(i)*10*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.calls) != len(allCalls) || !present(reapPath(state, reapSwept)) {
		t.Errorf("two idle ticks made the calls %q; want one look, then none for a day", p.calls)
	}
}
