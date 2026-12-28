package docker

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// watchLogName is the watcher's stderr log, in ~/Library/Logs next to the schedule logs.
const watchLogName = "emu-watch.log"

// planWatchSpawn decides the watcher for emu run in pid (started at start) supervising p: the emu binary run with
// watch's arguments, detached, its stderr appended to the watch log. The watcher inherits mem's file and never reads
// it: the session's memory thus stays held while the watcher lives, after a SIGKILL of emu run too. It is pure.
func planWatchSpawn(exe, home string, pid int, start sys.ProcStart, p containerPlan, o *driver.RunOptions, mem *slotfile.Held) sys.Detached {
	return sys.Detached{
		Exe: exe,
		Args: watchArgs(WatchOptions{PID: pid, PIDStart: start, Session: p.id, Deadline: p.deadline,
			MinFree: o.MinFree}),
		Log:   filepath.Join(sys.LogDir(home), watchLogName),
		Extra: []*os.File{mem.File()},
	}
}

// watchWarning is the one line printed when the watcher cannot start: the session still runs, with its deadline
// and floor enforced by emu run alone.
func watchWarning(err error) string {
	return fmt.Sprintf("the timeout and --min-free hold only while emu run lives: no watcher (%v)", err)
}

// Span names of the watcher: its spawn, the time it backs the session, and its end at teardown.
const (
	spanWatcherSpawn sys.SpanName = "watcher.spawn"
	spanWatcher      sys.SpanName = "watcher"
	spanWatcherEnd   sys.SpanName = "watcher.end"
)

// startWatcher starts the watcher for the session about to run and never waits for it. A failure prints one
// warning to w and the session goes on. The returned func ends the watcher; emu run calls it only on a normal
// return, once the session container is gone. A SIGKILLed emu run never calls it, and one that cannot show the
// container gone does not either, so the watcher takes over. ctx is the trace parent of the spawn; the watcher's life is a span under the run's root, which
// the step that ends it waits on.
func startWatcher(ctx context.Context, p containerPlan, o *driver.RunOptions, mem *slotfile.Held, w io.Writer) (end func()) {
	_, span := sys.StartSpan(ctx, spanWatcherSpawn)
	child, err := spawnWatcher(p, o, mem)
	span.End(err)
	if err != nil {
		sys.Say(w, sys.WarnLine, "%s", watchWarning(err))
		return func() {}
	}
	_, life := sys.StartSpan(context.Background(), spanWatcher, sys.WithKind(sys.KindChild))
	return func() {
		_, span := sys.StartSpan(driver.ToolExited(ctx), spanWatcherEnd, sys.WaitsOn(life.ID()))
		endWatcher(child, sys.StartOf, syscall.Kill)
		life.End(nil)
		span.End(nil)
	}
}

// watcherProc identifies the watcher process emu run spawned: its pid and start time.
type watcherProc struct {
	pid   int
	start sys.ProcStart
}

// shouldEndWatcher reports whether the process now at the watcher's pid, if any, is still the watcher: a pid
// the watcher gave up and the kernel reused must not be signalled.
func shouldEndWatcher(w watcherProc, now sys.ProcStart, alive bool) bool {
	return alive && now == w.start
}

// endWatcher sends the watcher SIGTERM, which makes it exit at once without cleanup.
func endWatcher(w watcherProc, startOf func(int) (sys.ProcStart, bool, error), kill func(int, syscall.Signal) error) {
	if w.pid == 0 {
		return
	}
	now, alive, err := startOf(w.pid)
	if err == nil && shouldEndWatcher(w, now, alive) {
		_ = kill(w.pid, syscall.SIGTERM)
	}
}

func spawnWatcher(p containerPlan, o *driver.RunOptions, mem *slotfile.Held) (watcherProc, error) {
	exe, err := os.Executable()
	if err != nil {
		return watcherProc{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return watcherProc{}, err
	}
	pid := os.Getpid()
	start, ok, err := sys.StartOf(pid)
	if err != nil || !ok {
		return watcherProc{}, fmt.Errorf("cannot read own start time: %v", err)
	}
	child, err := planWatchSpawn(exe, home, pid, start, p, o, mem).Start()
	if err != nil {
		return watcherProc{}, err
	}
	// A watcher that has already exited leaves a zero start: nothing to end.
	cs, ok, err := sys.StartOf(child)
	if err != nil || !ok {
		return watcherProc{}, nil
	}
	return watcherProc{pid: child, start: cs}, nil
}
