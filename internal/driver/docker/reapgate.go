package docker

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
)

// `emu reap` runs every 10 s and nearly always has nothing to act on, so it starts with one stat. The marker
// $EMU_STATE/reap/active exists from before an emu process creates anything reap acts on (markReapable) until a reap
// run has seen that nothing is left, and a run that finds no marker returns before its first docker call. A run
// still looks once a day (reapSweepEvery), and keeps a marker of its own if it finds anything, which covers an
// object made by an emu that wrote no marker, or a marker that was deleted.
//
// The marker is also a lock. A process that may create such an object holds a shared flock on it until it exits,
// and the kernel drops that lock when the process is killed. A reap run takes the lock exclusively, without
// waiting, before its first listing, and holds it until it has removed the marker or decided to keep it. It
// removes the marker only when it got the lock (no process of this instance is alive), every listing came back
// empty and a run first saw it unheld at least reapSettle ago (the quiet file). It asks Docker whether it answers
// before it takes the lock, and a run that holds the lock longer than reapLimit ends the process. So an object is never created while the marker is going:
// a process that starts then waits for the lock, finds the path no longer names its file and makes a new marker
// before it creates anything. The one object the lock cannot cover is one that a killed process's docker client is
// still creating; reapSettle is how long the marker outlives the last sign of life, as startGrace is how long the
// watcher waits for a session container it has never seen.
const (
	reapMarker     = "active" // under $EMU_STATE/reap
	reapSwept      = "swept"  // the time of the last run whose listings all succeeded
	reapQuiet      = "quiet"  // the first run that saw the marker unheld and nothing listed since
	reapSettle     = startGrace
	reapSweepEvery = 24 * time.Hour
	// reapWait bounds how long a process waits for a reap run to let go of the marker, polling every reapPoll: a run
	// stuck on a hung Docker must not hold every later emu command in a wait that a signal does not end.
	reapWait = 2 * time.Minute
	reapPoll = 20 * time.Millisecond
	// reapLimit bounds a reap run that holds the marker exclusively, well under reapWait: a docker that hangs on a
	// stale DOCKER_HOST must not turn every session start into a refusal. The run's process exits, which releases
	// the lock and keeps the marker.
	reapLimit = reapWait / 2
)

func reapPath(stateDir, name string) string { return filepath.Join(stateDir, "reap", name) }

var (
	// reapMarks are the markers this process holds a shared lock on, by path.
	reapMarks struct {
		sync.Mutex
		held map[string]*os.File
	}
	// reapers counts the reap runs of this process. A run holds the marker exclusively, so waiting for it in the same
	// process would never end; it creates nothing that outlives it.
	reapers atomic.Int32
)

// markReapable makes this process hold the marker of its state directory, before it creates an object reap acts on
// (a container with emu's deadline label, a session network, a verify stage). The first call can wait while a reap
// run decides; the others cost a stat. It fails when the marker cannot be made: what the process then creates would
// be unwatched.
func markReapable() error { return holdMarker(currentStateDir(), time.Now()) }

// reapable is cmd, which creates an object reap acts on, once this process has marked itself; when it cannot, cmd
// fails at Start with the reason.
func reapable(cmd *exec.Cmd) *exec.Cmd {
	if err := markReapable(); err != nil && cmd.Err == nil {
		cmd.Err = err
	}
	return cmd
}

func holdMarker(stateDir string, now time.Time) error {
	if reapers.Load() > 0 {
		return nil
	}
	path := reapPath(stateDir, reapMarker)
	reapMarks.Lock()
	defer reapMarks.Unlock()
	if f := reapMarks.held[path]; f != nil {
		if sameFile(f, path) {
			return nil
		}
		_ = f.Close() // the marker was removed behind this process: make it again
		delete(reapMarks.held, path)
	}
	f, err := lockMarker(path, reapWait, nil)
	if err != nil {
		return sys.Errorf("cannot mark %s, so emu reap would not watch what this creates: %v", path, err)
	}
	_ = os.Chtimes(path, now, now) // best effort: a stale time only shortens the settle
	if reapMarks.held == nil {
		reapMarks.held = map[string]*os.File{}
	}
	reapMarks.held[path] = f
	return nil
}

// lockMarker opens the marker at path, creating it, and locks it shared, waiting up to wait for a reap run. Reap may
// remove the marker while this waits, and the lock would then be on a file nothing names, so it opens again until the
// path names the file it locked. afterOpen, when not nil, runs between the open and the lock.
func lockMarker(path string, wait time.Duration, afterOpen func()) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		if afterOpen != nil {
			afterOpen()
		}
		if err := lockSharedBy(f, deadline); err != nil {
			_ = f.Close()
			return nil, err
		}
		if sameFile(f, path) {
			return f, nil
		}
		_ = f.Close()
	}
}

// lockSharedBy locks f shared, polling until deadline while another process holds it exclusively.
func lockSharedBy(f *os.File, deadline time.Time) error {
	for {
		err := flock(f, syscall.LOCK_SH|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(deadline) {
			return sys.Errorf("an emu reap run still holds it")
		}
		time.Sleep(reapPoll)
	}
}

// flock locks f as how says, retrying when a signal interrupts it.
func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			return err
		}
	}
}

// sameFile reports whether path names the file f is open on.
func sameFile(f *os.File, path string) bool {
	a, err := f.Stat()
	if err != nil {
		return false
	}
	b, err := os.Stat(path)
	return err == nil && os.SameFile(a, b)
}

// reapGate is one reap run's view of the marker.
type reapGate struct {
	marker, swept, quiet string
	now                  time.Time
	// marked: the marker exists, or its absence could not be told. The run then looks.
	marked bool
	// lock is the marker locked exclusively: no process of this instance is alive. It is nil until acquire, while one
	// is alive, when another reap run holds it, and when the marker cannot be opened.
	lock *os.File
}

// newReapGate reads the marker without locking it: the run decides whether to look, and asks Docker whether it
// answers, before it takes the lock that every starting emu process waits on.
func newReapGate(stateDir string, now time.Time) *reapGate {
	g := &reapGate{marker: reapPath(stateDir, reapMarker), swept: reapPath(stateDir, reapSwept), quiet: reapPath(stateDir, reapQuiet), now: now}
	if _, err := os.Lstat(g.marker); !errors.Is(err, fs.ErrNotExist) {
		g.marked = true
	}
	return g
}

// acquire takes the marker exclusively, without waiting, when there is one.
func (g *reapGate) acquire() {
	if !g.marked {
		return
	}
	f, err := os.OpenFile(g.marker, os.O_RDWR, 0)
	if err != nil {
		return
	}
	// The lock counts only if the path still names the file: a run that removed the marker while this one waited
	// left it locked, and a new marker may stand where it was.
	if flock(f, syscall.LOCK_EX|syscall.LOCK_NB) != nil || !sameFile(f, g.marker) {
		_ = f.Close()
		return
	}
	g.lock = f
}

// idle reports whether the run has nothing to do: no marker, and a run looked within reapSweepEvery.
func (g *reapGate) idle() bool { return !g.marked && !driver.StampDue(g.swept, reapSweepEvery, g.now) }

func (g *reapGate) release() {
	if g.lock != nil {
		_ = g.lock.Close()
		g.lock = nil
	}
}

// unanswered ends a run whose Docker did not answer: nothing was listed, so a marker is kept and the daily look is
// not spent.
func (g *reapGate) unanswered() error {
	if !g.marked {
		return nil
	}
	return driver.Stamp(g.marker, g.now)
}

// finish ends a run whose listings ran, and returns what it could not write. busy says that a listing held an object
// of this instance or a step failed, which keeps the marker (and makes one if the run had none); otherwise the marker
// is removed when this run held the lock and the marker has been quiet for reapSettle. The day's look is spent only
// when every step succeeded.
func (g *reapGate) finish(busy bool) error {
	defer g.release()
	var err error
	switch {
	case busy || (g.marked && g.lock == nil):
		_ = os.Remove(g.quiet)
		err = driver.Stamp(g.marker, g.now) // a live process, or an object, is a sign of life: the settle starts over
	case g.marked:
		err = g.removeIfQuiet()
	}
	return err
}

// removeIfQuiet removes the marker, which this run holds the lock on, once a run has seen it unheld, with nothing
// listed, for reapSettle. The first such observation is the quiet file's time. A process that held the marker since
// has dated the marker after it, and the count starts over: the marker's own time is only refreshed by a run that
// sees a live holder, so it cannot say how long ago the last holder died.
func (g *reapGate) removeIfQuiet() error {
	fi, err := os.Stat(g.marker)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	qi, err := os.Stat(g.quiet)
	if err != nil || qi.ModTime().Before(fi.ModTime()) || qi.ModTime().After(g.now) {
		return driver.Stamp(g.quiet, g.now) // the first run to see it quiet, or a holder came and went since
	}
	if g.now.Sub(qi.ModTime()) < reapSettle {
		return nil
	}
	if err := os.Remove(g.marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_ = os.Remove(g.quiet)
	return nil
}
