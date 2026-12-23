package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// fakeBackends stands in for the backends: each workspace's HOME as a list of files, the work a status probe would
// find, and the sessions running. Destroy with leakHome removes the clone and leaves the HOME, as a volume removal
// that failed half way would.
type fakeBackends struct {
	homes     map[repo.Slug][]string
	work      map[repo.Slug]WorkState
	live      map[repo.Slug][]string
	destroyed []repo.Slug
	leakHome  bool
}

func newFakeBackends() *fakeBackends {
	return &fakeBackends{homes: map[repo.Slug][]string{}, work: map[repo.Slug]WorkState{}, live: map[repo.Slug][]string{}}
}

func (f *fakeBackends) Live(slug repo.Slug) ([]string, error) { return f.live[slug], nil }
func (f *fakeBackends) Work(t Task) WorkState                 { return f.work[t.Slug] }
func (f *fakeBackends) Destroy(idle Idle) error {
	f.destroyed = append(f.destroyed, idle.Slug)
	if !f.leakHome {
		delete(f.homes, idle.Slug)
	}
	return nil
}

func taskConfig(t *testing.T) *config.Config {
	return &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
}

func mustTaskName(t *testing.T, s string) repo.TaskName {
	t.Helper()
	n, err := repo.ParseTaskName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func mustOpen(t *testing.T, c *config.Config, root repo.Path, name string) (Task, bool) {
	t.Helper()
	tk, made, err := OpenTask(c, root, mustTaskName(t, name), nil)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	return tk, made
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Two tasks on one repo get workspaces of their own, so their own HOMEs, locks and import refs: both can hold their
// workspace at once, beside the repo's own, and no task's refs/agent/<slug>/ namespace holds or overlaps another's.
// A used name returns its task and starts nothing.
func TestTwoTasksOfARepoAreSeparate(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	a, madeA := mustOpen(t, c, root, "fix-login")
	b, madeB := mustOpen(t, c, root, "add-docs")
	if !madeA || !madeB || a.Slug == b.Slug || a.Slug == parent || b.Slug == parent || a.Parent != parent || a.Base != "main" {
		t.Fatalf("tasks %+v and %+v of %s", a, b, parent)
	}
	prefixes := []string{a.RefPrefix(), b.RefPrefix(), "refs/agent/" + parent.String() + "/"}
	for i, p := range prefixes {
		git(t, root.String(), "check-ref-format", p+"feat")
		for j, q := range prefixes {
			if i != j && strings.HasPrefix(p, q) {
				t.Errorf("%s lies inside %s", p, q)
			}
		}
	}
	for _, s := range []repo.Slug{parent, a.Slug, b.Slug} {
		l, err := LockWorkspace(c, s)
		if err != nil {
			t.Fatalf("lock %s while the others are held: %v", s, err)
		}
		defer l.Release()
	}
	again, made, err := OpenTask(c, root, a.Name, &repo.BranchName{Name: "no-such-branch"})
	if err != nil || made || again.Slug != a.Slug || again.Base != a.Base {
		t.Errorf("a used name: %+v, made %v, %v; want the task as it was", again, made, err)
	}
	if got := TasksOf(c, parent); len(got) != 2 || got[0].Name != b.Name || got[1].Name != a.Name {
		t.Errorf("TasksOf = %+v", got)
	}
	if got, ok := TaskOf(c, b.Slug); !ok || got.Slug != b.Slug {
		t.Errorf("TaskOf(%s) = %+v, %v", b.Slug, got, ok)
	}
	if _, ok := TaskOf(c, parent); ok {
		t.Error("the repo's own workspace is a task")
	}
	ws := WithTasks([]Info{{Slug: a.Slug}, {Slug: parent}}, LoadTasks(c))
	if ws[0].Task != "fix-login" || ws[0].Parent != parent || ws[1].Task != "" {
		t.Errorf("WithTasks = %+v", ws)
	}
}

// A base that is no branch of the host repo, a detached HEAD without a base, and a repo whose record names another
// repository are refused, and nothing is recorded.
func TestOpenTaskRefusals(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	name := mustTaskName(t, "x")
	if _, _, err := OpenTask(c, root, name, &repo.BranchName{Name: "nope"}); err == nil {
		t.Error("a missing base branch accepted")
	}
	git(t, root.String(), "checkout", "-q", "--detach")
	if _, _, err := OpenTask(c, root, name, nil); err == nil {
		t.Error("a detached HEAD without a base accepted")
	}
	if tk, _, err := OpenTask(c, root, name, &repo.BranchName{Name: "main"}); err != nil || tk.Base != "main" {
		t.Errorf("a named base on a detached HEAD: %+v, %v", tk, err)
	}
	other := initRepo(t, t.TempDir()+"/other", "another repo")
	c2 := taskConfig(t)
	if err := writeRecord(c2, parent, wsRecord{Repo: other.String(), Roots: "0000", LastUsed: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenTask(c2, root, name, nil); err == nil {
		t.Error("a repo whose record names another repository opened a task")
	}
	if len(LoadTasks(c2)) != 0 {
		t.Error("a refused open recorded a task")
	}
}

// A repo whose history was rewritten after its own workspace was seeded has other root commits, so that workspace's
// record names another repository. It blocks a new task, though the task would have a workspace of its own: the
// refusal says the old record blocks every task and names emu rm of that workspace, not emu run --fresh. A task of
// a used name is still returned as it stands. Once emu rm has removed the old workspace and its tasks, the start
// goes ahead and the new task's workspace belongs to the rewritten repo.
func TestOpenTaskAfterRewrittenHistoryNamesTheStepThatUnblocksIt(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	if err := Admit(context.Background(), c, parent, root, false, true); err != nil {
		t.Fatal(err)
	}
	old, _ := mustOpen(t, c, root, "old")
	before := git(t, root.String(), "rev-list", "--max-parents=0", "HEAD")
	git(t, root.String(), "-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--amend", "--allow-empty", "-m", "init, rewritten")
	if after := git(t, root.String(), "rev-list", "--max-parents=0", "HEAD"); after == before {
		t.Fatal("the rewrite kept the root commit")
	}

	_, _, err := OpenTask(c, root, mustTaskName(t, "new"), nil)
	var r sys.Refusal
	if !errors.As(err, &r) {
		t.Fatalf("a task of the rewritten repo: %v; want a refusal", err)
	}
	for _, want := range []string{"task new was not started", "workspace " + parent.String() + " was seeded from " + root.String(),
		"blocks every task of the repo", "emu rm " + parent.String() + " deletes that workspace and its tasks"} {
		if !strings.Contains(r.What, want) {
			t.Errorf("refusal %q lacks %q", r.What, want)
		}
	}
	if strings.Contains(r.What, "--fresh") || r.Try != "emu rm "+parent.String() {
		t.Errorf("refusal %q, try %q; want the try emu rm %s and no --fresh", r.What, r.Try, parent)
	}
	if _, ok := FindTask(c, parent, mustTaskName(t, "new")); ok {
		t.Error("a refused open recorded a task")
	}
	if tk, made := mustOpen(t, c, root, "old"); made || tk.Slug != old.Slug {
		t.Errorf("a used name after the rewrite: %+v, made %v; want the task as it stands", tk, made)
	}

	// The old task holds work its own record ties to the repository before the rewrite: emu rm refuses it, naming
	// emu rm --archive, since emu import --task cannot bring it back; with archive, the plan takes it.
	f := newFakeBackends()
	f.work[old.Slug] = WorkState{Commits: 3}
	if _, err := PlanTaskRemoval(c, parent, f, false); !errors.As(err, &r) || !strings.Contains(r.What, "task old") ||
		!strings.Contains(r.What, "seeded from "+root.String()+", a different repository") ||
		r.Try != "emu rm --archive '<dir>' "+parent.String() {
		t.Fatalf("plan of a rewritten repo's task with work = %v", err)
	}
	plan, err := PlanTaskRemoval(c, parent, f, true)
	if err != nil {
		t.Fatalf("archive plan: %v", err)
	}
	if got := plan.Tasks(); len(got) != 1 || got[0].Slug != old.Slug || len(plan.Idles()) != 1 || plan.Idles()[0].Slug != old.Slug {
		t.Fatalf("archive plan tasks %+v, idles %+v", got, plan.Idles())
	}
	// emu rm of the old workspace: its tasks go, then its records.
	for _, rm := range plan.Remove() {
		if rm.Err != nil {
			t.Fatal(rm.Err)
		}
	}
	DropRecords(c, parent)
	tk, made := mustOpen(t, c, root, "new")
	if !made {
		t.Fatal("the start after emu rm returned an old task")
	}
	if err := Admit(context.Background(), c, tk.Slug, root, false, false); err != nil {
		t.Errorf("the new task's workspace is refused for the rewritten repo: %v", err)
	}
}

// snapshot is every path under dir, .git included, with its size, mode and modification time.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out[p] = fmt.Sprint(fi.Mode(), " ", fi.ModTime(), " ", fi.Size())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Opening, quarantining, lifting and cleaning up tasks creates, changes and deletes nothing in the host repo: no
// file, no directory, no worktree and no ref.
func TestTasksLeaveTheHostRepoAlone(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	before := snapshot(t, root.String())
	refs := git(t, root.String(), "for-each-ref")
	a, _ := mustOpen(t, c, root, "one")
	mustOpen(t, c, root, "two")
	mustOpen(t, c, root, "one")
	if _, _, err := QuarantineRepo(c, parent, root); err != nil {
		t.Fatal(err)
	}
	if err := LiftRepoQuarantine(c, parent); err != nil {
		t.Fatal(err)
	}
	f := newFakeBackends()
	f.work[a.Slug] = WorkState{Commits: 1}
	CleanTasks(c, parent, f, false)
	after := snapshot(t, root.String())
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s appeared in the host repo", p)
		}
	}
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s changed or went: %q -> %q", p, v, after[p])
		}
	}
	if now := git(t, root.String(), "for-each-ref"); now != refs {
		t.Errorf("refs changed:\n%s\nwas\n%s", now, refs)
	}
	if wt := git(t, root.String(), "worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Errorf("worktrees:\n%s", wt)
	}
}

// A task removed by cleanup frees its name; the next task of that name gets a new workspace, so an empty HOME even when
// the old HOME was left behind, a HOME record with no earlier use, and a ref namespace of its own.
func TestReusedNameStartsWithAnEmptyHome(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	first, _ := mustOpen(t, c, root, "fix")
	f := newFakeBackends()
	f.leakHome = true
	f.homes[first.Slug] = []string{".bashrc", ".cargo/registry/src/evil/build.rs"} // what the first task's session left
	if _, err := NoteHomeUse(c, first.Slug, proxy.NetLLM, true, false); err != nil {
		t.Fatal(err)
	}
	res := CleanTasks(c, parent, f, false)
	if len(res) != 1 || !res[0].Removed() || len(f.destroyed) != 1 || f.destroyed[0] != first.Slug {
		t.Fatalf("cleanup = %+v, destroyed %v", res, f.destroyed)
	}
	if _, ok := TaskOf(c, first.Slug); ok {
		t.Fatal("the removed task is still recorded")
	}
	second, made := mustOpen(t, c, root, "fix")
	if !made || second.Slug == first.Slug || second.RefPrefix() == first.RefPrefix() {
		t.Fatalf("reused name: %+v (made %v), first was %+v", second, made, first)
	}
	if home := f.homes[second.Slug]; len(home) != 0 {
		t.Errorf("the new task's HOME holds %v", home)
	}
	if rec := LoadRecords(c)[second.Slug]; rec.Home != (HomeUse{}) || rec.Repo != root.String() {
		t.Errorf("the new task's record = %+v; want no HOME use", rec)
	}
}

// Quarantine marks the repo and every task workspace of it: each refuses Admit (run, import, sync), the repo opens no
// task, a used name included, and cleanup keeps them. The lift removes every mark.
func TestQuarantineCoversTasks(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	a, _ := mustOpen(t, c, root, "a")
	b, _ := mustOpen(t, c, root, "b")
	q, tasks, err := QuarantineRepo(c, parent, root)
	if err != nil || q.Since.IsZero() || len(tasks) != 2 {
		t.Fatalf("QuarantineRepo = %+v, %+v, %v", q, tasks, err)
	}
	for _, s := range []repo.Slug{parent, a.Slug, b.Slug} {
		if _, ok := Quarantined(c, s); !ok {
			t.Errorf("%s not marked", s)
		}
		var r sys.Refusal
		if err := Admit(context.Background(), c, s, root, false, true); !errors.As(err, &r) {
			t.Errorf("Admit(%s) = %v, want a refusal", s, err)
		}
	}
	for _, name := range []string{"c", "a"} {
		var r sys.Refusal
		if _, _, err := OpenTask(c, root, mustTaskName(t, name), nil); !errors.As(err, &r) {
			t.Errorf("OpenTask(%s) on a quarantined repo = %v, want a refusal", name, err)
		}
	}
	f := newFakeBackends()
	for _, r := range CleanTasks(c, parent, f, true) {
		if r.Kept != "quarantined" {
			t.Errorf("cleanup of %s: %+v, want it kept", r.Task.Name, r)
		}
	}
	if len(f.destroyed) != 0 {
		t.Errorf("destroyed %v", f.destroyed)
	}
	if err := LiftRepoQuarantine(c, parent); err != nil {
		t.Fatal(err)
	}
	for _, s := range []repo.Slug{parent, a.Slug, b.Slug} {
		if _, ok := Quarantined(c, s); ok {
			t.Errorf("%s still marked after the lift", s)
		}
	}
	if _, made := mustOpen(t, c, root, "c"); !made {
		t.Error("no task opened after the lift")
	}
}

// A task's status lives in its record, written by emu under the tasks lock. A running task whose runner still runs is
// kept by cleanup even before its session takes the workspace lock; one whose runner is gone reads as ended.
func TestTaskStatus(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	tk, _ := mustOpen(t, c, root, "fix")
	start, ok, err := sys.StartOf(os.Getpid())
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err := UpdateTaskStatus(c, tk, func(s *TaskStatus) { *s = TaskStatus{State: TaskRunning, PID: os.Getpid(), PIDStart: start} }); err != nil {
		t.Fatal(err)
	}
	got, _ := FindTask(c, parent, tk.Name)
	if !got.Status.Live() || got.Status.Updated.IsZero() || got.Status.Current() != got.Status {
		t.Fatalf("status %+v; want this process as its live runner", got.Status)
	}
	f := newFakeBackends()
	if r := CleanTasks(c, parent, f, true); len(r) != 1 || r[0].Kept != "running" || len(f.destroyed) != 0 {
		t.Fatalf("cleanup of a running task: %+v, destroyed %v", r, f.destroyed)
	}
	if _, err := UpdateTaskStatus(c, tk, func(s *TaskStatus) { s.PIDStart++ }); err != nil {
		t.Fatal(err)
	}
	got, _ = FindTask(c, parent, tk.Name)
	if cur := got.Status.Current(); got.Status.Live() || cur.State != TaskEnded || cur.Detail == "" {
		t.Errorf("a runner that is gone: %+v reads as %+v; want ended", got.Status, cur)
	}
	other := tk
	other.Slug = repo.Slug{}
	if _, err := UpdateTaskStatus(c, other, func(*TaskStatus) {}); err == nil {
		t.Error("updated the status of a task the record no longer names")
	}
}

// A waiting task reads as ended once it has waited past WaitingCap, and a task a send moved to running, or a start
// queued, gets a minute to record its runner; a queued task waits as long as its runner lives. All are readings, so
// the record itself is never rewritten by looking at it.
func TestTaskStatusCurrentAt(t *testing.T) {
	now := time.Now()
	self, ok, err := sys.StartOf(os.Getpid())
	if err != nil || !ok {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		s    TaskStatus
		want string
	}{
		{"waiting inside the cap", TaskStatus{State: TaskWaiting, Updated: now.Add(-WaitingCap + time.Minute)}, TaskWaiting},
		{"waiting past the cap", TaskStatus{State: TaskWaiting, Updated: now.Add(-WaitingCap - time.Minute)}, TaskEnded},
		{"waiting with no time recorded", TaskStatus{State: TaskWaiting}, TaskEnded},
		{"resumed, runner not yet recorded", TaskStatus{State: TaskRunning, Updated: now.Add(-resumeGrace + time.Second)}, TaskRunning},
		{"resumed, runner never recorded", TaskStatus{State: TaskRunning, Updated: now.Add(-resumeGrace - time.Second)}, TaskEnded},
		{"queued, runner not yet recorded", TaskStatus{State: TaskQueued, Updated: now.Add(-resumeGrace + time.Second)}, TaskQueued},
		{"queued, runner never recorded", TaskStatus{State: TaskQueued, Updated: now.Add(-resumeGrace - time.Second)}, TaskEnded},
		{"queued for a day, runner alive", TaskStatus{State: TaskQueued, PID: os.Getpid(), PIDStart: self, Updated: now.Add(-24 * time.Hour)}, TaskQueued},
		{"queued, runner gone", TaskStatus{State: TaskQueued, PID: os.Getpid(), PIDStart: self + 1, Updated: now}, TaskEnded},
		{"imported long ago", TaskStatus{State: TaskImported, Updated: now.Add(-100 * WaitingCap)}, TaskImported},
	} {
		if got := tc.s.CurrentAt(now); got.State != tc.want || (got.State == TaskEnded && got.Detail == "") {
			t.Errorf("%s: reads %+v; want %s", tc.name, got, tc.want)
		}
	}
	unrecorded := TaskStatus{State: TaskRunning, Updated: now.Add(-resumeGrace - time.Second)}
	if got := unrecorded.CurrentAt(now); !got.StartFailed {
		t.Errorf("resumed, runner never recorded: %+v; want start_failed", got)
	}
	unrecorded.Cancel = true
	if got := unrecorded.CurrentAt(now); got.StartFailed || !got.Cancel || got.State != TaskEnded {
		t.Errorf("cancelled, runner never recorded: %+v; want ended, cancelled, not start_failed", got)
	}
}

// The conversation a task's tool printed and the digest of the note versioned at a resume live in the task's record,
// beside the status, and a status update does not drop them.
func TestTaskRecordKeepsItsConversation(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	tk, _ := mustOpen(t, c, root, "fix")
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	if _, err := UpdateTask(c, tk, func(cur *Task) { cur.Tool, cur.Session, cur.StaleNote = "claude", id, "ab12" }); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateTaskStatus(c, tk, func(s *TaskStatus) { *s = TaskStatus{State: TaskWaiting} }); err != nil {
		t.Fatal(err)
	}
	got, _ := FindTask(c, parent, tk.Name)
	if got.Tool != "claude" || got.Session != id || got.StaleNote != "ab12" || got.Status.State != TaskWaiting {
		t.Errorf("record %+v; want tool, conversation and stale digest kept beside a waiting status", got)
	}
	if _, err := UpdateTask(c, Task{Name: tk.Name, Parent: parent}, func(*Task) {}); err == nil {
		t.Error("updated a task under a slug the record does not hold")
	}
}

// What a send replaced survives the record, until the send is known to have run a session.
func TestTaskRecordKeepsWhatASendReplaced(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	tk, _ := mustOpen(t, c, root, "fix")
	if _, err := UpdateTask(c, tk, func(cur *Task) {
		cur.StaleNote, cur.CancelBy = "ab12", SurfaceTerminal
		cur.BeginSend("cd34", time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := FindTask(c, parent, tk.Name)
	if got.StaleNote != "cd34" || got.CancelBy != "" || got.Before == nil || *got.Before != (BeforeSend{StaleNote: "ab12", CancelBy: SurfaceTerminal}) {
		t.Fatalf("record %+v, before %+v", got, got.Before)
	}
	got.CancelBy = SurfaceControl // a cancel that arrived meanwhile; the owner's earlier hold wins over it
	got.SendUndelivered()
	if got.StaleNote != "ab12" || got.CancelBy != SurfaceTerminal || got.Before != nil {
		t.Errorf("after the undelivered send %+v", got)
	}
}

// The issue numbers a task names survive its record, for every later session to stage; a record with a number that is
// not positive, a duplicate, or more than the cap reads as no task.
func TestTaskRecordKeepsItsIssueNumbers(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	tk, _ := mustOpen(t, c, root, "fix")
	if tk.Issues != nil {
		t.Errorf("a new task names issues %v", tk.Issues)
	}
	if _, err := UpdateTask(c, tk, func(cur *Task) { cur.Issues = []int{187, 197} }); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateTaskStatus(c, tk, func(s *TaskStatus) { *s = TaskStatus{State: TaskWaiting} }); err != nil {
		t.Fatal(err)
	}
	got, _ := FindTask(c, parent, tk.Name)
	if !slices.Equal(got.Issues, []int{187, 197}) || got.Status.State != TaskWaiting {
		t.Errorf("record %+v; want the issue numbers kept beside the status", got)
	}
	var many []string
	for i := 1; i <= 21; i++ {
		many = append(many, strconv.Itoa(i))
	}
	for _, issues := range []string{"[0]", "[-2]", "[4,4]", "[" + strings.Join(many, ",") + "]", `["x"]`} {
		rec := `{"name":"fix","repo":"` + root.String() + `","parent":"` + parent.String() + `","slug":"` + got.Slug.String() + `","base":"main","issues":` + issues + `}`
		if err := os.WriteFile(taskPath(c, parent, tk.Name), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := FindTask(c, parent, tk.Name); ok {
			t.Errorf("a record with issues %s was read as a task", issues)
		}
	}
}

// Both seed commits survive the record, and a branch is at the seed when its tip is either; with no seed recorded no
// tip is, the empty one included.
func TestTaskRecordKeepsItsSeeds(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	tk, _ := mustOpen(t, c, root, "fix")
	if tk.AtSeed("") {
		t.Error("a task with no seed recorded has the empty commit at its seed")
	}
	const seed, trunk = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	if _, err := UpdateTask(c, tk, func(cur *Task) { cur.Seed, cur.TrunkSeed = seed, trunk }); err != nil {
		t.Fatal(err)
	}
	got, _ := FindTask(c, parent, tk.Name)
	if got.Seed != seed || got.TrunkSeed != trunk || !got.AtSeed(seed) || !got.AtSeed(trunk) ||
		got.AtSeed("3333333333333333333333333333333333333333") || got.AtSeed("") {
		t.Errorf("record %+v; want both seeds kept, and only they at the seed", got)
	}
	const reset = "4444444444444444444444444444444444444444"
	if _, err := UpdateTask(c, got, func(cur *Task) { cur.ResetBase, cur.ResetSeed = "rebased/39", reset }); err != nil {
		t.Fatal(err)
	}
	got, _ = FindTask(c, parent, tk.Name)
	if got.ResetBase != "rebased/39" || got.ResetSeed != reset || !got.AtSeed(reset) || !got.AtSeed(seed) {
		t.Errorf("record %+v; want the reset kept beside the seeds, and its commit at a seed", got)
	}
}

// Cleanup removes a task workspace only when it is idle and its work is in the host repo: one with unimported work,
// with work that cannot be measured, or in use survives with its records, and so does the review of a branch that is
// not landed. --force removes one with work.
func TestCleanupKeepsUnimportedWork(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	work, _ := mustOpen(t, c, root, "work")
	unknown, _ := mustOpen(t, c, root, "unknown")
	busy, _ := mustOpen(t, c, root, "busy")
	unlanded, _ := mustOpen(t, c, root, "unlanded")
	landed, _ := mustOpen(t, c, root, "landed")
	f := newFakeBackends()
	f.work[work.Slug] = WorkState{Commits: 2, Dirty: true}
	f.work[unknown.Slug] = WorkState{Unknown: "status failed"}
	f.live[busy.Slug] = []string{"emu-claude-busy-1"}
	head := git(t, root.String(), "rev-parse", "HEAD")
	side := git(t, root.String(), "commit-tree", "-m", "side", head+"^{tree}")
	writeReviewed(t, c, unlanded.Slug, side)
	writeReviewed(t, c, landed.Slug, head)
	held, err := LockWorkspace(c, busy.Slug) // a session's emu run holds it
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TaskCleanup{}
	for _, r := range CleanTasks(c, parent, f, false) {
		got[r.Task.Name.String()] = r
	}
	held.Release()
	if r := got["work"]; r.Removed() || !strings.Contains(r.Kept, "unimported work: 2 commits, uncommitted changes") {
		t.Errorf("work: %+v", r)
	}
	if r := got["unknown"]; r.Removed() || !strings.Contains(r.Kept, "unknown (status failed)") {
		t.Errorf("unknown: %+v", r)
	}
	if r := got["busy"]; r.Kept != "in use" {
		t.Errorf("busy: %+v", r)
	}
	if !got["unlanded"].Removed() || !got["landed"].Removed() {
		t.Errorf("clean tasks kept: %+v, %+v", got["unlanded"], got["landed"])
	}
	for _, kept := range []Task{work, unknown, busy} {
		if _, ok := TaskOf(c, kept.Slug); !ok {
			t.Errorf("%s lost its task record", kept.Name)
		}
		if _, ok := LoadRecords(c)[kept.Slug]; !ok {
			t.Errorf("%s lost its workspace record", kept.Name)
		}
	}
	if _, err := os.Stat(ReviewedRecordPath(c, unlanded.Slug)); err != nil {
		t.Errorf("the review of an unlanded branch went: %v", err)
	}
	if _, err := os.Stat(ReviewedRecordPath(c, landed.Slug)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the review of a landed branch stayed: %v", err)
	}
	if again, made := mustOpen(t, c, root, "unlanded"); !made || again.Slug == unlanded.Slug {
		t.Errorf("a new task of a removed name reuses the slug whose review was kept: %+v", again)
	}
	f.live = nil
	for _, r := range CleanTasks(c, parent, f, true) {
		if r.Task.Name.String() == "work" && !r.Removed() {
			t.Errorf("--force kept %+v", r)
		}
	}
}

func writeReviewed(t *testing.T, c *config.Config, s repo.Slug, sha string) {
	t.Helper()
	p := ReviewedRecordPath(c, s)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"branches":{"feat":{"sha":"`+sha+`","time":"2026-12-02T00:00:00Z"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Imports into one git directory take turns: a linked worktree shares its repo's lock, another repo does not.
func TestGitDirLockSerializesImports(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, root.String(), "worktree", "add", "-q", "-b", "side", wt)
	other := initRepo(t, t.TempDir()+"/other", "other")
	held, err := LockGitDir(c, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockGitDir(c, repo.Path{Root: wt}, false); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Errorf("an import from the worktree went ahead while the repo's import held the git directory: %v", err)
	}
	o, err := lockGitDir(c, other, false)
	if err != nil {
		t.Errorf("another repo waited: %v", err)
	} else {
		o.Release()
	}
	held.Release()
	l, err := lockGitDir(c, repo.Path{Root: wt}, false)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	l.Release()
}

// A record of a task that names another place, a slug not made for it, or a base that is no branch name counts as
// absent.
func TestMalformedTaskRecordsAreIgnored(t *testing.T) {
	c := taskConfig(t)
	parent := repo.SlugFor("/r/app")
	name := mustTaskName(t, "fix")
	good, _ := repo.TaskSlug(parent, name, "0a1b2c")
	dir := filepath.Join(c.StateDir, "tasks", parent.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []string{
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + parent.String() + `","base":"main"}`,
		`{"name":"fix","repo":"/r/app","parent":"other-000000","slug":"` + good.String() + `","base":"main"}`,
		`{"name":"fix","repo":"r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"main"}`,
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"-x"}`,
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"main","seed":"main"}`,
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"main","trunk_seed":"HEAD~1"}`,
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"main","reset_seed":"main"}`,
		`{"name":"fix","repo":"/r/app","parent":"` + parent.String() + `","slug":"` + good.String() + `","base":"main","reset_base":"-x"}`,
		`not json`,
	} {
		if err := os.WriteFile(filepath.Join(dir, "fix.json"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := TasksOf(c, parent); len(got) != 0 {
			t.Errorf("record %s read as %+v", rec, got)
		}
	}
}

// emu rm of a repo removes its idle clean task workspaces and every quarantine mark; one holding unimported work or
// a running one refuses it with nothing removed, with and without a mark, and the refusal names what to run.
func TestTaskRemovalIsAllOrNothing(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	parent, _ := repo.SlugOf(root)
	a, _ := mustOpen(t, c, root, "a")
	b, _ := mustOpen(t, c, root, "b")
	if _, _, err := QuarantineRepo(c, parent, root); err != nil {
		t.Fatal(err)
	}

	f := newFakeBackends()
	f.work[b.Slug] = WorkState{Commits: 2}
	var r sys.Refusal
	if _, err := PlanTaskRemoval(c, parent, f, false); !errors.As(err, &r) || !strings.Contains(r.What, "task b") || strings.Contains(r.What, "task a") ||
		!strings.Contains(r.Try, "emu import --task b") {
		t.Fatalf("plan with unimported work = %v", err)
	}
	if len(f.destroyed) != 0 || len(TasksOf(c, parent)) != 2 {
		t.Fatalf("a refused plan removed something: destroyed %v", f.destroyed)
	}

	f.work[b.Slug] = WorkState{}
	start, _, _ := sys.StartOf(os.Getpid())
	if _, err := UpdateTaskStatus(c, a, func(s *TaskStatus) { *s = TaskStatus{State: TaskRunning, PID: os.Getpid(), PIDStart: start} }); err != nil {
		t.Fatal(err)
	}
	// An archive (emu rm --archive) does not get past a running task either.
	for _, archive := range []bool{false, true} {
		if _, err := PlanTaskRemoval(c, parent, f, archive); !errors.As(err, &r) || !strings.Contains(r.What, "task a") || !strings.Contains(r.Try, "emu task cancel a") {
			t.Fatalf("plan with a running task (archive %v) = %v", archive, err)
		}
	}
	if len(f.destroyed) != 0 || len(TasksOf(c, parent)) != 2 {
		t.Fatalf("a refused plan removed something: destroyed %v", f.destroyed)
	}

	if _, err := UpdateTaskStatus(c, a, func(s *TaskStatus) { s.PIDStart++ }); err != nil {
		t.Fatal(err)
	}
	p, err := PlanTaskRemoval(c, parent, f, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range p.Remove() {
		if !res.Removed() {
			t.Errorf("task %s: %+v", res.Task.Name, res)
		}
	}
	if len(f.destroyed) != 2 || len(TasksOf(c, parent)) != 0 {
		t.Errorf("destroyed %v, tasks left %v", f.destroyed, TasksOf(c, parent))
	}
	for _, s := range []repo.Slug{a.Slug, b.Slug} {
		if _, ok := Quarantined(c, s); ok {
			t.Errorf("%s still marked", s)
		}
	}
}

// OpenTaskWithIssues writes the record once, with the issues (#235): the record found right after holds them, so no
// second write can fail and leave a task with none. A task that exists keeps its own.
func TestOpenTaskWithIssuesWritesThemWithTheRecord(t *testing.T) {
	c := taskConfig(t)
	root := initRepo(t, t.TempDir()+"/app", "init")
	name := mustTaskName(t, "fix-login")
	made, ok, err := OpenTaskWithIssues(c, root, name, nil, []int{5, 6})
	if err != nil || !ok || len(made.Issues) != 2 {
		t.Fatalf("made %+v, %v, %v", made, ok, err)
	}
	if got, found := FindTask(c, made.Parent, name); !found || len(got.Issues) != 2 || got.Issues[0] != 5 || got.Issues[1] != 6 {
		t.Errorf("record on disk = %+v", got)
	}
	again, ok, err := OpenTaskWithIssues(c, root, name, nil, []int{9})
	if err != nil || ok || len(again.Issues) != 2 {
		t.Errorf("a second open = %+v, %v, %v", again, ok, err)
	}
}
