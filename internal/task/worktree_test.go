package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// addWorktree adds a linked worktree of the fixture's repo beside it, on a new branch, or detached when branch is "".
func (f fixture) addWorktree(t *testing.T, name, branch string) string {
	t.Helper()
	wt := filepath.Join(filepath.Dir(f.root), name)
	if branch == "" {
		gitRun(t, f.root, "worktree", "add", "-q", "--detach", wt)
	} else {
		gitRun(t, f.root, "worktree", "add", "-q", "-b", branch, wt)
	}
	return wt
}

// ls, status and result run in a linked worktree, or a directory in it, show the tasks recorded under the main
// checkout, and name the main checkout as the repo, so the commands they offer reach the task from anywhere (D-240).
func TestTaskCommandsInALinkedWorktreeShowTheMainCheckoutsTasks(t *testing.T) {
	t.Parallel()
	s := newShown(t, importedClean())
	wt := s.addWorktree(t, "app-review", "review")
	sub := filepath.Join(wt, "docs")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{wt, sub} {
		s.out.Reset()
		if err := List(s.h, ListOptions{RepoArg: arg, JSON: true}); err != nil {
			t.Fatal(err)
		}
		var l ListDoc
		if err := json.Unmarshal(s.out.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if len(l.Tasks) != 1 || l.Tasks[0].Name != "fix-login" || l.Tasks[0].Repo != s.root {
			t.Errorf("task ls %s = %+v; want fix-login of %s", arg, l.Tasks, s.root)
		}

		s.out.Reset()
		if err := Status(s.h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: arg, JSON: true}); err != nil {
			t.Fatalf("task status in %s: %v", arg, err)
		}
		var st StatusDoc
		if err := json.Unmarshal(s.out.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		if st.Repo != s.root || st.State != workspace.TaskImported {
			t.Errorf("task status %s = %+v; want the imported task of %s", arg, st, s.root)
		}

		s.out.Reset()
		if err := Result(s.h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: arg, JSON: true}); err != nil {
			t.Fatalf("task result in %s: %v", arg, err)
		}
		var r ResultDoc
		if err := json.Unmarshal(s.out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if r.Repo != s.root || r.OutboxDrafts == nil || *r.OutboxDrafts != 2 {
			t.Errorf("task result %s = %+v; want the task of %s", arg, r, s.root)
		}
	}
	// The worktree records no task of its own.
	wtSlug, err := repo.SlugOf(repo.Path{Root: wt})
	if err != nil {
		t.Fatal(err)
	}
	if ts := workspace.TasksOf(s.c, wtSlug); len(ts) != 0 {
		t.Errorf("the worktree has tasks of its own: %+v", ts)
	}
}

// A task started in a linked worktree is recorded under the main checkout and starts from the worktree's branch,
// unless --base names another; a detached worktree must name one (D-240).
func TestStartInALinkedWorktreeRecordsTheTaskUnderTheMainCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 4)
	wt := f.addWorktree(t, "app-fix", "fix")
	var spawned []sys.Detached
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	h.Spawn = func(d sys.Detached) (int, error) { spawned = append(spawned, d); return os.Getpid(), nil }
	if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: wt, Prompt: "fix the login"}); err != nil {
		t.Fatal(err)
	}
	tk := f.task(t, "fix-login")
	if tk.Repo != f.root || tk.Base != "fix" {
		t.Errorf("task = %+v; want it recorded under %s, based on fix", tk, f.root)
	}
	if want := "is a linked worktree; task fix-login is recorded under its main checkout " + f.root + " and starts from branch fix"; !strings.Contains(out.String(), want) {
		t.Errorf("start printed %q; want %q", out.String(), want)
	}
	if len(spawned) != 1 || spawned[0].Args[len(spawned[0].Args)-2] != f.root {
		t.Errorf("runner args %+v; want the main checkout as its repo", spawned)
	}
	// The same name from the main checkout is that task.
	out.Reset()
	if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "again"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "task fix-login already exists") || len(spawned) != 1 {
		t.Errorf("a second start of the name from the main checkout printed %q", out.String())
	}

	main, err := repo.ParseBranchName("main")
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(h, StartOptions{Name: taskName(t, "on-main"), RepoArg: wt, Base: &main, Prompt: "fix it"}); err != nil {
		t.Fatal(err)
	}
	if tk := f.task(t, "on-main"); tk.Base != "main" {
		t.Errorf("--base main from the worktree: base %q", tk.Base)
	}

	detached := f.addWorktree(t, "app-detached", "")
	err = Start(h, StartOptions{Name: taskName(t, "loose"), RepoArg: detached, Prompt: "fix it"})
	if err == nil || !strings.Contains(err.Error(), detached+" has a detached HEAD") || f.hasTask(t, "loose") {
		t.Errorf("start in a detached worktree: %v; want a refusal naming it and no task", err)
	}
}

// A quarantined linked worktree starts no task and sends no text, though the tasks are its main checkout's, which is
// not marked; the main checkout still does both (D-240).
func TestAQuarantinedWorktreeStartsAndSendsNothing(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.start(t)
	wt := f.addWorktree(t, "app-fix", "fix")
	wtSlug, err := repo.SlugOf(repo.Path{Root: wt})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.SetQuarantine(f.c, wtSlug, repo.Path{Root: wt}); err != nil {
		t.Fatal(err)
	}
	err = Start(f.h, StartOptions{Name: taskName(t, "other"), RepoArg: wt, Prompt: "fix it"})
	if err == nil || !strings.Contains(err.Error(), "workspace "+wtSlug.String()+" is quarantined") || f.hasTask(t, "other") {
		t.Errorf("start in a quarantined worktree: %v; want a refusal naming its workspace and no task", err)
	}
	err = Send(f.h, SendOptions{Name: taskName(t, "fix-login"), RepoArg: wt, Text: "and the docs"})
	if err == nil || !strings.Contains(err.Error(), "is quarantined") || len(f.cv.turns) != 1 {
		t.Errorf("send in a quarantined worktree: %v (turns %q); want a refusal and no resume", err, f.cv.turns)
	}
	if err := f.send(t, "and the docs"); err != nil {
		t.Errorf("send from the main checkout: %v", err)
	}
}

// A linked worktree the owner gave a [repo] table of its own keeps its own tasks under that table: a pick its table's
// task_tools does not list is refused though the main checkout's lists it, and a task it starts is recorded under it,
// not under the main checkout, so the session runs on the table its start was checked against (D-240).
func TestAWorktreeWithItsOwnTableKeepsItsOwnTasks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 4)
	wt := f.addWorktree(t, "app-fix", "fix")
	f.policy(t, fmt.Sprintf("machine_cap = 4\n[repo.%q]\ntool = \"claude\"\n[repo.%[1]q.task_tools]\nclaude = [\"opus\"]\n[repo.%q]\ntool = \"claude\"\n", f.root, wt))
	h := testHost(f.c)
	h.Spawn = func(sys.Detached) (int, error) { return os.Getpid(), nil }
	err := Start(h, StartOptions{Name: taskName(t, "picked"), RepoArg: wt, Tool: tool.ToolClaude, Model: "opus", Prompt: "fix it"})
	if err == nil || !strings.Contains(err.Error(), "sets no task_tools for "+wt) || f.hasTask(t, "picked") {
		t.Errorf("a pick in a worktree whose table has no task_tools: %v; want a refusal naming it and no task", err)
	}
	if err := Start(h, StartOptions{Name: taskName(t, "picked"), RepoArg: f.root, Tool: tool.ToolClaude, Model: "opus", Prompt: "fix it"}); err != nil {
		t.Errorf("the same pick in the main checkout: %v", err)
	}
	if err := Start(h, StartOptions{Name: taskName(t, "own"), RepoArg: wt, Prompt: "fix it"}); err != nil {
		t.Fatal(err)
	}
	if f.hasTask(t, "own") {
		t.Error("the worktree's task is recorded under the main checkout")
	}
	wtSlug, err := repo.SlugOf(repo.Path{Root: wt})
	if err != nil {
		t.Fatal(err)
	}
	if tk, ok := workspace.FindTask(f.c, wtSlug, taskName(t, "own")); !ok || tk.Repo != wt || tk.Base != "fix" {
		t.Errorf("the worktree's task = %+v, %v; want it recorded under %s, based on fix", tk, ok, wt)
	}
}

// A task whose session never started is started again from a linked worktree as from the main checkout: on the main
// checkout's record and workspace, from the task's own base, with a runner that names the main checkout. A quarantined
// worktree starts it again no more than it starts a new task, and leaves it to be started again (D-231, D-240).
func TestStartAgainFromALinkedWorktree(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.h.Session = proxyDown
	_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
	first := f.task(t, "fix-login")

	held := f.addWorktree(t, "app-held", "held")
	heldSlug, err := repo.SlugOf(repo.Path{Root: held})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.SetQuarantine(f.c, heldSlug, repo.Path{Root: held}); err != nil {
		t.Fatal(err)
	}
	err = Start(f.h, StartOptions{Name: first.Name, RepoArg: held, Prompt: "add the index"})
	if err == nil || !strings.Contains(err.Error(), "is quarantined") || len(f.spawned) != 0 || !f.status(t).StartFailed {
		t.Errorf("start again in a quarantined worktree: %v, %d runners, %+v; want a refusal and the task left to start again", err, len(f.spawned), f.status(t))
	}

	wt := f.addWorktree(t, "app-fix", "fix")
	f.out.Reset()
	if err := Start(f.h, StartOptions{Name: first.Name, RepoArg: wt, Prompt: "add the index"}); err != nil {
		t.Fatal(err)
	}
	if len(f.spawned) != 1 || f.spawned[0].Args[len(f.spawned[0].Args)-2] != f.root || f.spawned[0].Args[len(f.spawned[0].Args)-1] != "add the index" {
		t.Fatalf("start again from the worktree spawned %v; want one runner on the main checkout and the new prompt", f.spawned)
	}
	again := f.task(t, "fix-login")
	if again.Slug != first.Slug || again.Base != "main" || !again.Status.Live() || again.Status.StartFailed {
		t.Errorf("after the start again the task is %+v (slug %s, base %s); want the same workspace %s on main, running", again.Status, again.Slug, again.Base, first.Slug)
	}
	out := f.out.String()
	for _, want := range []string{
		"starting it again under its name",
		"is a linked worktree; task fix-login is recorded under its main checkout " + f.root + " and starts from branch main",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("start again from the worktree printed %q; want %q", out, want)
		}
	}
	wtSlug, err := repo.SlugOf(repo.Path{Root: wt})
	if err != nil {
		t.Fatal(err)
	}
	if ts := workspace.TasksOf(f.c, wtSlug); len(ts) != 0 {
		t.Errorf("the worktree has tasks of its own: %+v", ts)
	}
}

// The refusal of a start on a full machine repeats every --issue and names the work tree the start ran in, whose
// branch the task would start from.
func TestAFullMachineRefusalRepeatsTheStart(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	f.policy(t, fmt.Sprintf("machine_cap = 1\n[repo.%q]\ntool = \"claude\"\nissues_repo = \"acme/tracker\"\n", f.root))
	held, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other schedule nightly", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	wt := f.addWorktree(t, "app-fix", "fix")
	err = Start(withTracker(testHost(f.c), "PRIVATE"),
		StartOptions{Name: taskName(t, "fix-login"), RepoArg: wt, Prompt: "fix it", Issues: []int{187, 197}})
	var r sys.Refusal
	want := "emu task start fix-login --issue 187 --issue 197 --prompt '<prompt>' " + sys.ShellQuote(wt)
	if !errors.As(err, &r) || r.Try != want {
		t.Errorf("start on a full machine: %v; want try: %s", err, want)
	}
}
