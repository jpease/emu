package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// sessionStarted reports whether the subprocess runner's fake session began.
func (f fixture) sessionStarted() bool {
	_, err := os.Stat(filepath.Join(f.c.StateDir, "session-started"))
	return err == nil
}

// runnerSleeps is the file envHost's Sleep appends a byte to on each call.
const runnerSleeps = "runner-sleeps"

// fullLooks is how many looks the subprocess queued runner has made that found the cap full: it sleeps once after
// each (envHost), and nothing else in the subprocess roles sleeps.
func (f fixture) fullLooks() int64 {
	fi, err := os.Stat(filepath.Join(f.c.StateDir, runnerSleeps))
	if err != nil {
		return 0
	}
	return fi.Size()
}

// With the cap full, start --wait returns at once with the task queued; its detached runner outlives the caller
// holding no slot, the session starts only once a slot frees, and the runner then holds that slot until it is done.
func TestStartWaitQueuesAtAFullCapAndStartsWhenASlotFrees(t *testing.T) {
	// Serial: the 2s limit on a subprocess start is too short beside parallel tests.
	f := newFixture(t, 1)
	held, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other schedule nightly")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	out, took := f.startCallerWait(t, "fix-login", "fix the login", "go", true)
	if took >= 2*time.Second || !strings.Contains(out, "task fix-login: queued\n") ||
		!strings.Contains(out, "machine cap of 1 is reached") || !strings.Contains(out, "emu task cancel fix-login") {
		t.Fatalf("start --wait took %s and printed %q; want under 2s, the task queued and how to take it off the queue", took, out)
	}
	tk := f.task(t, "fix-login")
	if tk.Status.State != workspace.TaskQueued || !tk.Status.Live() || !strings.Contains(tk.Status.Detail, "machine cap of 1") {
		t.Fatalf("after the caller exited the task is %+v; want queued with its runner alive", tk.Status)
	}
	waitFor(t, "three looks of the runner at the full cap", func() bool { return f.fullLooks() >= 3 })
	if f.sessionStarted() {
		t.Fatal("the queued task's session started while the cap was full")
	}
	held.Release()
	waitFor(t, "the queued session to start", f.sessionStarted)
	if s := f.task(t, "fix-login").Status; s.State != workspace.TaskRunning || !s.Live() {
		t.Errorf("once started the task is %+v; want running", s)
	}
	if _, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x"); !errors.As(err, &machinecap.Full{}) {
		t.Fatalf("the runner does not hold the slot it took: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.c.StateDir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task to import", func() bool { return f.task(t, "fix-login").Status.State == workspace.TaskImported })
	waitFor(t, "the runner to free its slot", func() bool {
		s, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x")
		s.Release()
		return err == nil
	})
}

// With the session's slot taken and the machine cap free, a queued runner holds no machine slot while it waits. Once
// there is room it holds both, and the session's slot is free again when the session is over. A killed runner leaks
// neither.
func TestQueuedRunnerWaitsForTheSessionSlotHoldingNothing(t *testing.T) {
	// Serial: the 2s limit on a subprocess start is too short beside parallel tests.
	f := newFixture(t, 1)
	taken, ok, err := slotfile.TryLock(sessionSlot(f.c))
	if err != nil || !ok {
		t.Fatal(err)
	}
	out, _ := f.startCallerWait(t, "fix-login", "fix the login", "go", true)
	if !strings.Contains(out, "task fix-login: queued\n") || !strings.Contains(out, "the session slot is in use") {
		t.Fatalf("start --wait printed %q; want the task queued on the session slot", out)
	}
	waitFor(t, "three looks of the runner", func() bool { return f.fullLooks() >= 3 })
	waitFor(t, "the machine cap to be free while the task waits", func() bool {
		held, err := machinecap.Holders(f.c.HostStateDir)
		return err == nil && len(held) == 0
	})
	if f.sessionStarted() {
		t.Fatal("the session started without its slot")
	}
	_ = taken.Close()
	waitFor(t, "the session to start", f.sessionStarted)
	if held, err := machinecap.Holders(f.c.HostStateDir); err != nil || len(held) != 1 || f.sessionSlotFree(t) {
		t.Errorf("running, the machine cap is held by %q, %v and the session slot is free: %v; want both held", held, err, f.sessionSlotFree(t))
	}
	run := f.task(t, "fix-login").Status
	if err := syscall.Kill(run.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the killed runner's slots to be free", func() bool {
		held, err := machinecap.Holders(f.c.HostStateDir)
		return err == nil && len(held) == 0 && f.sessionSlotFree(t)
	})
}

// sessionSlotFree reports whether nothing holds the session slot (lockRoom).
func (f fixture) sessionSlotFree(t *testing.T) bool {
	t.Helper()
	file, free, err := slotfile.TryLock(sessionSlot(f.c))
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	return free
}

// cancel of a queued task ends it before its session starts: its runner is gone at once, the cap is as full as before
// (the task never held a slot), and a slot that frees later starts nothing.
func TestCancelOfAQueuedTaskLeavesNoRunnerAndFreesNothing(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	held, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other schedule nightly")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	f.startCallerWait(t, "fix-login", "fix the login", "go", true)
	run := f.task(t, "fix-login").Status
	if run.State != workspace.TaskQueued || !run.Live() {
		t.Fatalf("task %+v; want queued with a live runner", run)
	}
	waitFor(t, "two looks of the runner at the full cap", func() bool { return f.fullLooks() >= 2 })
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	if err := Cancel(h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "taken off the queue") {
		t.Errorf("cancel printed %q", out.String())
	}
	if run.Live() {
		t.Error("the queued task's runner is still alive after cancel returned")
	}
	tk := f.task(t, "fix-login")
	if tk.Status.State != workspace.TaskEnded || !strings.Contains(tk.Status.Detail, "while queued") || tk.Status.Exit != nil {
		t.Fatalf("after cancel: %+v; want ended while queued, no exit status", tk.Status)
	}
	var full machinecap.Full
	if _, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x"); !errors.As(err, &full) ||
		!slices.ContainsFunc(full.Holders, func(h string) bool { return strings.HasPrefix(h, "emu-other schedule nightly") }) {
		t.Fatalf("after cancel the cap is %v; want still full, held only by the schedule as before", err)
	}
	looks := f.fullLooks()
	held.Release()
	// The runner is gone (checked above), so nothing is left to take the freed slot. A backstop spanning several of the
	// 50 ms poll intervals a live runner would use: no look, no session, the task still ended.
	time.Sleep(300 * time.Millisecond)
	if f.sessionStarted() || f.fullLooks() != looks || f.task(t, "fix-login").Status.State != workspace.TaskEnded {
		t.Error("a cancelled queued task kept looking for a slot or started when the slot freed")
	}
	parent, _ := repo.SlugOf(repo.Path{Root: f.root})
	evs, err := workspace.ReadRepoSessions(f.c, parent)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for _, e := range evs {
		if e.Event == workspace.EventTask {
			acts = append(acts, e.Action)
		}
	}
	if strings.Join(acts, " ") != "start cancel" {
		t.Errorf("task actions %v; want start and cancel", acts)
	}
}

// start --wait on a full cap opens the task queued and spawns a runner told to wait, with no slot handed down; with a
// free slot it starts as a plain start does. Without --wait a full cap still refuses.
func TestStartWaitSpawnsAWaitingRunnerOnlyWhenTheCapIsFull(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	var spawned []sys.Detached
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	h.Spawn = func(d sys.Detached) (int, error) { spawned = append(spawned, d); return os.Getpid(), nil }
	if err := Start(h, StartOptions{Name: taskName(t, "first"), RepoArg: f.root, Prompt: "p", Wait: true}); err != nil {
		t.Fatal(err)
	}
	if len(spawned) != 1 || !slices.Contains(spawned[0].Args, "--slot-fd") || len(spawned[0].Extra) != 1 ||
		f.task(t, "first").Status.State != workspace.TaskRunning {
		t.Fatalf("start --wait on a free cap spawned %+v, task %+v; want a plain start", spawned, f.task(t, "first").Status)
	}
	held, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other schedule nightly")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if err := Start(h, StartOptions{Name: taskName(t, "refused"), RepoArg: f.root, Prompt: "p"}); err == nil ||
		!strings.Contains(err.Error(), "--wait queues it") || f.hasTask(t, "refused") {
		t.Fatalf("start without --wait on a full cap: %v; want refused, naming --wait", err)
	}
	out.Reset()
	if err := Start(h, StartOptions{Name: taskName(t, "second"), RepoArg: f.root, Prompt: "p", Wait: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{"--no-input", "task", "runner", "--wait", "second", f.root, "p"}
	if len(spawned) != 2 || !slices.Equal(spawned[1].Args, want) || len(spawned[1].Extra) != 0 {
		t.Fatalf("queued runner spawned as %+v; want %q and no slot", spawned[1], want)
	}
	s := f.task(t, "second").Status
	if start, _, _ := sys.StartOf(os.Getpid()); s.State != workspace.TaskQueued || s.PID != os.Getpid() || s.PIDStart != start {
		t.Errorf("queued task %+v; want queued with its runner recorded", s)
	}
	if !strings.Contains(out.String(), "task second: queued\n") {
		t.Errorf("start printed %q", out.String())
	}
	out.Reset()
	if err := Start(h, StartOptions{Name: taskName(t, "second"), RepoArg: f.root, Prompt: "again", Wait: true}); err != nil ||
		!strings.Contains(out.String(), "(queued): no new session was started") || !strings.Contains(out.String(), "it is queued; wait for it") || len(spawned) != 2 {
		t.Errorf("a start of the queued name: %v, %q", err, out.String())
	}
}

// Queued runners racing each other and work that takes slots without waiting (a tick, a plain start) never hold more
// than the cap at once, and every queued task runs and imports in the end.
func TestQueuedRunnersNeverPassTheCap(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	const limit, queued = 2, 8
	f := newFixture(t, limit)
	h := testHost(f.c)
	h.Sleep = func(time.Duration) { time.Sleep(time.Millisecond) }
	var cur, peak atomic.Int32
	enter := func() {
		v := cur.Add(1)
		for p := peak.Load(); v > p && !peak.CompareAndSwap(p, v); p = peak.Load() {
		}
	}
	h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
		enter()
		time.Sleep(15 * time.Millisecond)
		cur.Add(-1)
		return 0, "", nil
	}
	h.Import = func(workspace.Task) error { return nil }
	for i := range queued {
		tk, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, fmt.Sprintf("q-%d", i)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.State = workspace.TaskQueued }); err != nil {
			t.Fatal(err)
		}
	}
	stop := make(chan struct{})
	var outside sync.WaitGroup
	for i := range 2 {
		outside.Add(1)
		go func() {
			defer outside.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if s, err := machinecap.Take(f.c.HostStateDir, limit, fmt.Sprintf("emu-other schedule tick-%d", i)); err == nil {
					enter()
					time.Sleep(3 * time.Millisecond)
					cur.Add(-1)
					s.Release()
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}
	var runners sync.WaitGroup
	errs := make([]error, queued)
	for i := range queued {
		runners.Add(1)
		go func() {
			defer runners.Done()
			errs[i] = Runner(h, RunnerOptions{Wait: true, Name: taskName(t, fmt.Sprintf("q-%d", i)), RepoArg: f.root, Prompt: "p"})
		}()
	}
	runners.Wait()
	close(stop)
	outside.Wait()
	if p := peak.Load(); p > limit || p == 0 {
		t.Errorf("at most %d held at once; want 1 to %d", p, limit)
	}
	for i := range queued {
		if s := f.task(t, fmt.Sprintf("q-%d", i)).Status; errs[i] != nil || s.State != workspace.TaskImported {
			t.Errorf("q-%d: %v, %+v; want imported", i, errs[i], s)
		}
	}
}

// A queued runner whose task is no longer queued (cancelled before it looked) or that another live runner already
// waits for leaves without taking a slot or starting anything.
func TestAQueuedRunnerLeavesATaskThatIsNotItsToWaitFor(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	h := testHost(f.c)
	h.Out = io.Discard
	sessions := 0
	h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
		sessions++
		return 0, "", nil
	}
	tk, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "fix-login"), nil)
	if err != nil {
		t.Fatal(err)
	}
	other := sleeperPID(t)
	start, ok, err := sys.StartOf(other)
	if err != nil || !ok {
		t.Fatal(err)
	}
	for _, s := range []workspace.TaskStatus{
		{State: workspace.TaskEnded, Detail: "cancelled (emu task cancel) while queued"},
		{State: workspace.TaskQueued, PID: other, PIDStart: start},
	} {
		if _, err := workspace.UpdateTaskStatus(f.c, tk, func(cur *workspace.TaskStatus) { *cur = s }); err != nil {
			t.Fatal(err)
		}
		if err := Runner(h, RunnerOptions{Wait: true, Name: tk.Name, RepoArg: f.root, Prompt: "p"}); err != nil || sessions != 0 {
			t.Errorf("runner on %+v: %v, %d sessions; want it to leave", s, err, sessions)
		}
		if got := f.task(t, "fix-login").Status; got.State != s.State || got.PID != s.PID {
			t.Errorf("runner on %+v changed it to %+v", s, got)
		}
		slot, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x")
		if err != nil {
			t.Errorf("the runner left a slot held: %v", err)
		}
		slot.Release()
	}
}

// sleeperPID starts a process that runs until the test ends and returns its pid.
func sleeperPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd.Process.Pid
}
