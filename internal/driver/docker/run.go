package docker

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
	"github.com/jpease/emu/internal/wsscript"
)

const containerMem = sys.Mem(6 * sys.GiB)

// containerShm is /dev/shm: Docker's 64 MB default crashes Chromium tabs, and one headless Chromium with a few
// pages needs a few hundred MB. It counts against the --mem cap.
const containerShm = sys.Mem(1 * sys.GiB)

// The tar names the docker route writes into the dir it mounts at /in; wsscript.ContextScript extracts /in/ctx.tar.
const (
	includeTar = "inc.tar"
	contextTar = "ctx.tar"
)

// includeVolume copies the include paths (policy include, then --include) into the clone, over what is there.
func includeVolume(c *config.Config, ctx context.Context, root repo.Path, ws string, paths []repo.IncludePath) error {
	dir, err := driver.TarPaths(c, ctx, root, config.TempInclude, includeTar, paths)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sys.Info("copying into workspace: %s", strings.Join(repo.IncludeArgs(paths), " "))
	dargs := helperArgs()
	dargs = append(dargs, "-v", dir+":/in:ro", "-v", ws+":/work", c.Image, "tar", "-xf", "/in/"+includeTar, "-C", "/work/repo", "--no-same-owner")
	h := newHelper(ctx, c, dargs)
	if h.Run() != nil {
		return h.Fail("include copy")
	}
	return nil
}

// contextVolume replaces the clone's copies of the policy's context paths with the host's, removes the copies of
// paths the previous session had and this one does not (prev, from the host's record), and rewrites the clone's
// exclude block to name exactly paths (wsscript.ContextScript).
func contextVolume(c *config.Config, ctx context.Context, root repo.Path, ws string, paths []repo.IncludePath, prev []string) error {
	dir, err := driver.TarPaths(c, ctx, root, config.TempContext, contextTar, paths)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if len(paths) > 0 {
		sys.Info("refreshing context in workspace: %s", strings.Join(repo.IncludeArgs(paths), " "))
	}
	dargs := helperArgs()
	dargs = append(dargs, "-v", dir+":/in:ro", "-v", ws+":/work", "-e", "HOME=/tmp", c.Image, "bash", "-c", wsscript.ContextScript, "emu")
	dargs = append(append(append(dargs, repo.IncludeArgs(paths)...), "--"), prev...)
	return runHelper(ctx, c, "context copy", dargs)
}

// exitDiskFloor is the status of a session that ran Docker's disk below --min-free: docker's 137 for a SIGKILLed
// container, which is what a kill that lands in time reports.
const exitDiskFloor = 137

// superviseContainer runs the session's docker client, stopping the container at --timeout and when the tool
// writes nothing for --idle-timeout, killing it when Docker's disk drops below --min-free, and returns the client's
// exit status. A session that breached the floor never exits 0: the kill is a round trip through a daemon that
// stalls while the VM flushes a big write, so a fast writer can finish first. notes gets why the session was ended,
// when emu ended it. gone says the session container is known to be removed. ctx carries the session phases: the
// client's start ends session.start, its exit session.run.
func superviseContainer(ctx context.Context, p containerPlan, env []string, disk sys.DiskProbe, o *driver.RunOptions, notes *driver.SessionNotes) (rc int, gone bool) {
	cname := p.id.String()
	cmd := reapable(dockercli.Docker(p.args...))
	cmd.Env = append(os.Environ(), env...)
	idle := driver.NewIdleWatch(o.IdleTimeout, p.tty, time.Now)
	started, ended := func() {}, func() {}
	if p.tty {
		var err error
		if started, ended, err = onTerminal(cmd, o, p.deadline.time()); err != nil {
			sys.Say(os.Stderr, sys.ErrorLine, "%v", err)
			return 127, true
		}
		defer ended() // also when a panic ends the session
	} else {
		stdout, stderr := term.Output(o.StdoutOr(os.Stdout), os.Stderr, o.RawTerminal)
		cmd.Stdout, cmd.Stderr = idle.Writer(stdout), idle.Writer(stderr)
	}
	stop := make(chan struct{})
	var watchers sync.WaitGroup
	// The moment the deadline label names, which emu reap and emu watch read. The reason is recorded before anything
	// stops, so a reap tick at the same second finds it recorded.
	timer := time.AfterFunc(p.deadline.until(time.Now()), func() {
		notes.End(driver.EndDeadline)
		if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
			sys.InterjectTo(tty, sys.StepLine, "timeout reached (--timeout %s), stopping %s", o.Timeout, cname)
			_ = tty.Close()
		}
		// A short timeout can fire before docker has created the container, so keep trying until the session ends.
		stopAtDeadline(cname, stop, stopContainer)
	})
	guard := newFloorGuard(disk, o.MinFree, cname, func() error { return killContainer(cname) })
	watchers.Go(func() { enforceFloor(guard, time.Second, stop) })
	if idle != nil {
		is := idleStop{watch: idle, after: time.After, notes: notes, name: cname, stop: stopContainer, out: os.Stderr}
		watchers.Go(func() { is.run(stop) })
	}
	onStop := stopOnSignal(cname, stopContainer)
	runCtx := ctx
	rc = sys.Passthrough(cmd, func() { started(); runCtx = driver.ToolSpawned(ctx) }, func() { notes.End(driver.EndSignal); onStop() })
	ended()
	endCtx := driver.ToolExited(ctx)
	// Read the OOM flag before removal; a killed docker client also leaves its container running with nothing attached.
	// The same inspect gives the daemon's start time, which splits its create and start from the tool's run.
	out, _ := sys.OutputCmd(endCtx, dockercli.Docker("inspect", "--format", stateInspectFormat, cname))
	oom, up := parseStateInspect(string(out))
	sys.Event(runCtx, spanContainerUp, up)
	gone = removeSessionContainer(endCtx, p.id)
	if memKilled(rc, oom) {
		notes.EndOOM(driver.MemCap{Size: o.MemOr(containerMem), Default: o.Mem == nil})
		sys.Say(os.Stderr, sys.ErrorLine, "%s", memKilledMessage(o.MemOr(containerMem)))
	}
	timer.Stop()
	close(stop)
	watchers.Wait()
	if guard.breached {
		notes.End(driver.EndDiskFloor)
	}
	return floorStatus(rc, guard.breached, os.Stderr), gone
}

// onTerminal puts cmd, the docker client of a session at the owner's terminal, behind a terminal relay, which warns
// before deadline. The caller calls started once cmd runs and ended once it has exited.
func onTerminal(cmd *exec.Cmd, o *driver.RunOptions, deadline time.Time) (started, ended func(), err error) {
	relay, err := term.Start(os.Stdin, o.StdoutOr(os.Stdout), o.RawTerminal)
	if err != nil {
		return nil, nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = relay.Stdio()
	cmd.SysProcAttr = term.Leader()
	lead, text := driver.DeadlineWarning(o.Timeout)
	// The same moment on the monotonic clock, which emu run's own timer counts on.
	left := time.Until(deadline)
	end := time.Now().Add(left)
	timer := time.AfterFunc(left-lead, func() { relay.Warn(text(driver.WallAt(end))) })
	return relay.Started, func() { timer.Stop(); relay.Close() }, nil
}

// removeSessionContainer removes id's session container and reports whether it is gone. An rm that fails is checked
// against docker ps: some docker versions fail for a container that is not there.
func removeSessionContainer(ctx context.Context, id SessionID) (gone bool) {
	if dockercli.DockerQuiet(ctx, "rm", "-f", id.String()) == nil {
		return true
	}
	out, err := sys.OutputCmd(ctx, dockercli.Docker("ps", "-a", "--filter", "label="+id.label(), "--format", watchPsFormat))
	if err != nil {
		return false
	}
	v, err := parseSessionView(string(out), id)
	return err == nil && v.state == ""
}

// leftBehind is emu run's line for a session container it could not remove.
func leftBehind(id SessionID) string {
	return fmt.Sprintf("cannot remove the session container %s\n  emu watch keeps its limits and removes it once Docker answers", id)
}

// idleStop ends a container session whose tool wrote nothing for --idle-timeout the way the deadline does: stop,
// then remove, retried until the session ends.
type idleStop struct {
	watch *driver.IdleWatch
	after func(time.Duration) <-chan time.Time
	notes *driver.SessionNotes
	name  string
	stop  func(string) error
	out   io.Writer
}

// run waits for the watchdog and stops the container, after saying why on out; it returns once done is closed.
func (s idleStop) run(done <-chan struct{}) {
	select {
	case <-s.watch.Expired(s.after, done):
		s.notes.End(driver.EndIdle)
		sys.InterjectTo(s.out, sys.StepLine, "the tool %s; stopping %s", s.watch.Message(), s.name)
		stopAtDeadline(s.name, done, s.stop)
	case <-done:
	}
}

// stopOnSignal is Passthrough's onStop for the session's docker client: a SIGTERM or SIGHUP to emu run (a schedule
// removed, a logout) forwarded to the client does not end the container, so it is stopped here, as the VM route does.
func stopOnSignal(name string, stop func(string) error) func() {
	return func() {
		if err := stop(name); err != nil {
			sys.Interject(sys.ErrorLine, "%v", err)
		}
	}
}

// errSessionNotOver keeps stopAtDeadline going: a stop that "succeeded" may have come before the container existed.
var errSessionNotOver = sys.Errorf("the session is not over")

// stopAtDeadline stops name at the session's deadline with stopContainer's stop-then-remove fallback, again every
// second until the session has ended (done closed).
func stopAtDeadline(name string, done <-chan struct{}, stopFn func(string) error) {
	driver.RetryUntil(done, time.Second, func() error {
		_ = stopFn(name)
		return errSessionNotOver
	})
}

// enforceFloor ticks g every interval until it is done or stop is closed.
func enforceFloor(g *floorGuard, every time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	for !g.done() {
		select {
		case <-stop:
			return
		case <-t.C:
			g.tick()
		}
	}
}

// floorStatus is the session's exit status given the client's rc: a session that breached the floor and still exited
// 0 (it finished before the kill landed) exits exitDiskFloor, after saying so on w.
func floorStatus(rc int, breached bool, w io.Writer) int {
	if !breached || rc != 0 {
		return rc
	}
	sys.Say(w, sys.ErrorLine, "Docker's disk went below --min-free as the session ended; exiting %d", exitDiskFloor)
	return exitDiskFloor
}

// stateInspectFormat makes `docker inspect` print a container's OOMKilled flag and its start time.
const stateInspectFormat = "{{.State.OOMKilled}} {{.State.StartedAt}}"

// parseStateInspect reads stateInspectFormat's output: the OOMKilled flag as printed, and the start time, zero when
// the container never started or the output says nothing.
func parseStateInspect(out string) (oomKilled string, started time.Time) {
	oomKilled, at, _ := strings.Cut(strings.TrimSpace(out), " ")
	if t, err := time.Parse(time.RFC3339Nano, at); err == nil && t.Year() > 1 {
		started = t
	}
	return oomKilled, started
}

// memKilled reports whether a session that exited with rc was killed by the container's memory cap: docker's
// 137 (SIGKILL) with State.OOMKilled true. A plain 137 from a manual kill -9 leaves OOMKilled false.
func memKilled(rc int, oomKilled string) bool {
	return rc == 137 && strings.TrimSpace(oomKilled) == "true"
}

func memKilledMessage(mem sys.Mem) string {
	return driver.MemKilledMessage(mem, "e.g. --mem "+sys.Mem(2*sys.Size(mem)).String())
}
