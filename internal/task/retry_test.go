package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// proxyDown is a session that never starts for a reason of emu's, as a session start whose proxy did not come up.
func proxyDown(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
	return 0, "", sys.Errorf("proxy failed to start")
}

// startAgain runs emu task start of fix-login on prompt with o's base and wait.
func (f *flow) startAgain(t *testing.T, prompt string, o StartOptions) error {
	t.Helper()
	o.Name, o.RepoArg, o.Prompt = taskName(t, "fix-login"), f.root, prompt
	return Start(f.h, o)
}

// runSpawned runs the runner the last start or send spawned, as the detached process would.
func (f *flow) runSpawned(t *testing.T) error {
	t.Helper()
	o, err := ParseRunner(f.spawned[len(f.spawned)-1].Args[3:])
	if err != nil {
		t.Fatal(err)
	}
	o.SlotFD = 0 // the test has no descriptor 3
	return Runner(f.h, o)
}

// The runner marks a task whose session never started (an error of emu's before the session, or docker's 125 or 127)
// so it can be tried again; a session that ran and failed, and a cancel, are not marked.
func TestRunnerMarksOnlyAStartThatFailed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		rc      int
		err     error
		cancel  bool
		failed  bool
		detail  string
		exitNil bool
	}{
		{"proxy did not start", 0, sys.Errorf("proxy failed to start"), false, true, "the session did not start: proxy failed to start", true},
		{"docker refused the container", 125, nil, false, true, "the session did not start (exit status 125)", false},
		{"the tool failed", 2, nil, false, false, "the session exited 2", false},
		{"cancelled before it started", 0, sys.Errorf("interrupted"), true, false, "cancelled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlow(t, tool.ToolClaude)
			f.h.Session = func(_ context.Context, tk workspace.Task, _ *driver.RunOptions) (int, string, error) {
				if tc.cancel {
					if _, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.Cancel = true }); err != nil {
						t.Fatal(err)
					}
				}
				return tc.rc, "", tc.err
			}
			_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
			s := f.status(t)
			if s.State != workspace.TaskEnded || s.StartFailed != tc.failed || !strings.HasPrefix(s.Detail, tc.detail) || (s.Exit == nil) != tc.exitNil {
				t.Errorf("status %+v; want ended, start_failed %v, detail %q, no exit status %v", s, tc.failed, tc.detail, tc.exitNil)
			}
			if want := map[bool]retry{true: retryStart, false: retryNone}[tc.failed]; retryOf(f.task(t, "fix-login"), time.Now()) != want {
				t.Errorf("retryOf = %v, want %v", retryOf(f.task(t, "fix-login"), time.Now()), want)
			}
		})
	}
}

// A task whose first session never started (#78: two starts raced on the proxy) is started again under its name: on
// its own workspace, with the new start's prompt, and runs to its import like any task. Its status offers that start,
// a send points at it, and a second start while it runs starts nothing.
func TestATaskWhoseSessionNeverStartedStartsAgainUnderItsName(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.h.Session = proxyDown
	if err := Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"}); err == nil {
		t.Fatal("the runner of a session that never started returned no error")
	}
	first := f.task(t, "fix-login")

	f.out.Reset()
	if err := Status(f.h, ShowOptions{Name: first.Name, RepoArg: f.root}); err != nil {
		t.Fatal(err)
	}
	if want := "next (start): emu task start fix-login --prompt '<prompt>' " + f.root; !strings.Contains(f.out.String(), want) {
		t.Errorf("status of a task whose session never started:\n%s\nwant %q", f.out.String(), want)
	}
	var r sys.Refusal
	if err := f.send(t, "go on"); !errors.As(err, &r) || !strings.Contains(r.What, "never started") || !strings.HasPrefix(r.Try, "emu task start fix-login") {
		t.Errorf("send to a task whose session never started: %v; want a refusal naming emu task start", err)
	}

	f.out.Reset()
	if err := f.startAgain(t, "add the index", StartOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.spawned) != 1 || slices.Contains(f.spawned[0].Args, "--resume") || f.spawned[0].Args[len(f.spawned[0].Args)-1] != "add the index" {
		t.Fatalf("start again spawned %v; want one first-session runner on the new prompt", f.spawned)
	}
	again := f.task(t, "fix-login")
	if again.Slug != first.Slug || !again.Status.Live() || again.Status.StartFailed {
		t.Errorf("after the start the task is %+v (slug %s); want the same workspace %s, running", again.Status, again.Slug, first.Slug)
	}
	if out := f.out.String(); !strings.Contains(out, "starting it again under its name") || !strings.Contains(out, "task fix-login: running") {
		t.Errorf("start again printed %q", out)
	}

	f.out.Reset()
	if err := f.startAgain(t, "add the index", StartOptions{}); err != nil || len(f.spawned) != 1 || !strings.Contains(f.out.String(), "still running") {
		t.Errorf("a second start while it runs: %v, %d runners, %q; want the running task reported and nothing started", err, len(f.spawned), f.out.String())
	}

	f.h.Session = f.cv.session
	if err := f.runSpawned(t); err != nil {
		t.Fatal(err)
	}
	if s := f.status(t); s.State != workspace.TaskImported || f.imports != 1 || !slices.Equal(f.cv.turns, []string{"add the index"}) {
		t.Errorf("after the started-again session: %+v, %d imports, turns %q; want imported once on the new prompt", s, f.imports, f.cv.turns)
	}
	parent, _ := repo.SlugOf(repo.Path{Root: f.root})
	evs, err := workspace.ReadRepoSessions(f.c, parent)
	if err != nil {
		t.Fatal(err)
	}
	starts := 0
	for _, e := range evs {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionStart {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("%d task start actions recorded; want the start again recorded", starts)
	}
}

// A start again keeps the task's base, goes through the machine cap as a new start does (refused when full, queued with
// --wait), and is not offered for a task whose session ran or that was cancelled.
func TestStartAgainRefusals(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	failed := func(t *testing.T) *flow {
		t.Helper()
		f := newFlow(t, tool.ToolClaude)
		f.h.Session = proxyDown
		_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
		return f
	}

	t.Run("another base", func(t *testing.T) {
		f := failed(t)
		gitRun(t, f.root, "branch", "other")
		other, err := repo.ParseBranchName("other")
		if err != nil {
			t.Fatal(err)
		}
		var r sys.Refusal
		if err := f.startAgain(t, "x", StartOptions{Base: &other}); !errors.As(err, &r) || !strings.Contains(r.What, "opened on branch main") || len(f.spawned) != 0 {
			t.Errorf("start again on another base: %v, %d runners; want a refusal naming the task's base", err, len(f.spawned))
		}
		if !f.status(t).StartFailed {
			t.Error("a refused start again changed the task")
		}
	})

	t.Run("full machine", func(t *testing.T) {
		f := failed(t)
		f.policy(t, fmt.Sprintf("machine_cap = 1\n[repo.%q]\ntool = \"claude\"\n", f.root))
		held, err := machinecap.Take(f.c.HostStateDir, 1, "other", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		var r sys.Refusal
		if err := f.startAgain(t, "x", StartOptions{}); !errors.As(err, &r) || !strings.Contains(r.What, "machine cap") || len(f.spawned) != 0 {
			t.Errorf("start again on a full machine: %v, %d runners; want the cap's refusal", err, len(f.spawned))
		}
		if s := f.status(t); s.State != workspace.TaskEnded || !s.StartFailed {
			t.Errorf("a refused start again left %+v; want the task still to start again", s)
		}
		if err := f.startAgain(t, "x", StartOptions{Wait: true}); err != nil {
			t.Fatal(err)
		}
		if s := f.status(t); s.State != workspace.TaskQueued || len(f.spawned) != 1 || !slices.Contains(f.spawned[0].Args, "--wait") {
			t.Errorf("start again --wait on a full machine: %+v, runners %v; want queued with a waiting runner", s, f.spawned)
		}
	})

	t.Run("the session ran and failed", func(t *testing.T) {
		f := newFlow(t, tool.ToolClaude)
		f.h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) { return 2, "", nil }
		_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
		f.out.Reset()
		if err := f.startAgain(t, "x", StartOptions{}); err != nil || len(f.spawned) != 0 || !strings.Contains(f.out.String(), "start a task of another name") {
			t.Errorf("start of an ended task: %v, %d runners, %q; want it reported and nothing started", err, len(f.spawned), f.out.String())
		}
	})
}

// A queued task whose runner died never started its session, so it starts again; a running task whose runner died may
// have run its session, so it does not.
func TestADeadRunnerStartsAgainOnlyWhileQueued(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	tk := f.task(t, "fix-login")
	dead := workspace.TaskStatus{PID: 1 << 22, Updated: time.Now().Add(-time.Hour)} // no such process
	for state, want := range map[string]retry{workspace.TaskQueued: retryStart, workspace.TaskRunning: retryNone} {
		tk.Status = dead
		tk.Status.State = state
		if got := retryOf(tk, time.Now()); got != want {
			t.Errorf("a %s task whose runner died: retryOf = %v, want %v", state, got, want)
		}
	}
	tk.Status = workspace.TaskStatus{}
	tk.Created = time.Now().Add(-2 * startingGrace)
	if retryOf(tk, time.Now()) != retryStart {
		t.Error("a task start opened and never left a runner for is not started again")
	}
	tk.Created = time.Now()
	if retryOf(tk, time.Now()) != retryNone {
		t.Error("a task start has just opened is started again under it")
	}
}

// A task whose resumed session never started keeps its conversation: send tries it again, and start says so.
func TestAResumeThatNeverStartedIsSentAgain(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.start(t)
	f.note = askNote // imported: the note asks nothing until here, and no earlier send made it stale
	if err := f.send(t, "and the index"); err != nil {
		t.Fatal(err)
	}
	f.h.Session = proxyDown
	for range 2 {
		if err := f.runSpawned(t); err == nil {
			t.Fatal("the runner of a resume that never started returned no error")
		}
		if out := f.result(t); !strings.Contains(out, "Which database?") {
			t.Errorf("result while start_failed hides the note:\n%s", out)
		}
		if len(f.spawned) == 1 {
			if err := f.send(t, "and the index"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if s := f.status(t); s.State != workspace.TaskEnded || !s.StartFailed {
		t.Fatalf("after the resume that never started: %+v", s)
	}
	f.out.Reset()
	if err := f.startAgain(t, "x", StartOptions{}); err != nil || len(f.spawned) != 2 || !strings.Contains(f.out.String(), "send it the text again") {
		t.Errorf("start of a task whose resume never started: %v, %d runners, %q; want send named and nothing started", err, len(f.spawned), f.out.String())
	}
	f.out.Reset()
	if err := Status(f.h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: f.root}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "next (send): emu task send fix-login --text '<text>'") {
		t.Errorf("status of a task whose resume never started:\n%s", f.out.String())
	}
	if err := f.send(t, "and the index"); err != nil {
		t.Fatal(err)
	}
	f.h.Session, f.note = f.cv.session, "done\n"
	if err := f.runSpawned(t); err != nil {
		t.Fatal(err)
	}
	if s := f.status(t); s.State != workspace.TaskImported || !slices.Equal(f.cv.turns, []string{"add the table", "and the index"}) {
		t.Errorf("after the send again: %+v, turns %q; want the conversation continued and imported", s, f.cv.turns)
	}
}

func TestARestartWhoseRunnerNeverStartedStartsAgain(t *testing.T) {
	t.Parallel()
	tk := workspace.Task{Status: workspace.TaskStatus{State: workspace.TaskRunning, Updated: time.Now().Add(-2 * time.Minute)}}
	if got := retryOf(tk, time.Now()); got != retryStart {
		t.Errorf("retryOf = %v, want retryStart", got)
	}
	tk.Session = convoID
	if got := retryOf(tk, time.Now()); got != retrySend {
		t.Errorf("retryOf with a conversation = %v, want retrySend", got)
	}
}

// Starting a task again stores the issues of that start, so the suggested start names the recorded ones.
func TestASuggestedRestartCarriesTheTasksIssues(t *testing.T) {
	t.Parallel()
	root := repo.Path{Root: "/r/app"}
	for _, tc := range []struct {
		issues []int
		args   string
	}{
		{nil, "fix-login --prompt '<prompt>' /r/app"},
		{[]int{187}, "fix-login --issue 187 --prompt '<prompt>' /r/app"},
	} {
		tk := workspace.Task{Name: taskName(t, "fix-login"), Issues: tc.issues,
			Status: workspace.TaskStatus{State: workspace.TaskEnded, StartFailed: true}}
		want := "emu task start " + tc.args
		acts := actions(tk, tk.Status, root.String(), workspace.Surface(""), time.Now())
		if len(acts) == 0 || acts[0].Action != "start" || acts[0].Command != want {
			t.Errorf("issues %v: actions %+v, want start: %s", tc.issues, acts, want)
		}
		var r sys.Refusal
		if err := checkSendable(tk, root, workspace.Surface(""), time.Now()); !errors.As(err, &r) || r.Try != want {
			t.Errorf("issues %v: send refused with %v, want try: %s", tc.issues, err, want)
		}
	}
}
