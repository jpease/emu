package task

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// fakeBackend is workspace.TaskBackend with no session running anywhere: work says what each workspace holds that the
// host lacks, and Destroy records the workspaces it removed. onWork, when set, runs as the plan measures a task's work
// (its locks held); onDestroy, when set, runs first in Destroy, and its error fails it.
type fakeBackend struct {
	work      map[repo.Slug]workspace.WorkState
	destroyed []repo.Slug
	onWork    func(workspace.Task)
	onDestroy func(repo.Slug) error
}

func (f *fakeBackend) Live(repo.Slug) ([]string, error) { return nil, nil }
func (f *fakeBackend) Work(t workspace.Task) workspace.WorkState {
	if f.onWork != nil {
		f.onWork(t)
	}
	return f.work[t.Slug]
}
func (f *fakeBackend) Destroy(idle workspace.Idle) error {
	if f.onDestroy != nil {
		if err := f.onDestroy(idle.Slug); err != nil {
			return err
		}
	}
	f.destroyed = append(f.destroyed, idle.Slug)
	return nil
}

// forgetRepo is conflictRepo with DECISIONS.md (nine lines) at the base and a fake backend for the task workspaces.
type forgetRepo struct {
	conflictRepo
	b *fakeBackend
}

func newForgetRepo(t *testing.T) forgetRepo {
	t.Helper()
	r := forgetRepo{conflictRepo: newConflictRepo(t), b: &fakeBackend{work: map[repo.Slug]workspace.WorkState{}}}
	r.base = r.commit(t, r.base, map[string]string{"DECISIONS.md": "1\n2\n3\n4\n5\n6\n7\n8\n9\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", r.base)
	r.h.Backend = func(repo.Path) workspace.TaskBackend { return r.b }
	return r
}

func (r forgetRepo) forget(o ForgetOptions) (string, error) {
	r.out.Reset()
	o.RepoArg = r.root
	err := Forget(r.h, o)
	return r.out.String(), err
}

func (r forgetRepo) refs(t *testing.T, tk workspace.Task) string {
	t.Helper()
	out, err := repo.Git(t.Context(), r.root, "for-each-ref", "--format=%(refname)", tk.RefPrefix())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

// rev is the commit rev names in the repo.
func (r forgetRepo) rev(t *testing.T, rev string) string {
	t.Helper()
	out, err := repo.Git(t.Context(), r.root, "rev-parse", rev)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

// landedSquash is the issue's case: task i72's branch closes #72 and adds a DECISIONS.md entry; the host lands
// another entry on the same line, then squash-merges a version of the branch it rebased, its DECISIONS.md resolved,
// so no patch id matches and a merge of the branch conflicts. It returns the task.
func (r forgetRepo) landedSquash(t *testing.T) workspace.Task {
	t.Helper()
	feat := r.commitMsg(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n", "DECISIONS.md": "1\n2\n3\n4\n5\n6\n7\ni72\n9\n"},
		"feat: one\n\nCloses #72")
	tk := r.task(t, "i72", imported(), map[string]string{"feat/72": feat})
	other := r.commit(t, r.base, map[string]string{"DECISIONS.md": "1\n2\n3\n4\n5\n6\n7\ni71\n9\n"})
	squash := r.commitMsg(t, other, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n", "DECISIONS.md": "1\n2\n3\n4\n5\n6\n7\ni71\ni72\n9\n"},
		"feat: one (#130)\n\nCloses #72")
	gitRun(t, r.root, "reset", "-q", "--hard", squash)
	return tk
}

// After the host squash-merges its rebased version of a task's branch, the task reads as landed: no conflict in
// emu task ls or emu task conflicts. forget --landed then retires it, its workspace, record and refs, and keeps a task
// whose work has not landed, saying why.
func TestForgetLandedRetiresATaskTheHostSquashedAfterARebase(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	open := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	i73 := r.task(t, "i73", imported(), map[string]string{"feat/73": open})

	if d := r.conflicts(t); len(d.Conflicts) != 0 || len(d.Branches) != 1 || d.Branches[0].Task != "i73" {
		t.Fatalf("task conflicts = %+v; want i72's branch landed and left out, i73's checked with no conflict", d)
	}
	if e := r.list(t)["i72"]; count(e) != "0" {
		t.Errorf("task ls i72 conflicts = %s; want 0", count(e))
	}

	out, err := r.forget(ForgetOptions{Landed: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "forgot task i72 (workspace "+i72.Slug.String()+"): its workspace, record and imported refs (1 branch)\n") ||
		!strings.Contains(out, "kept task i73: has 1 branch of work not landed\n") {
		t.Errorf("forget --landed printed %q", out)
	}
	if r.hasTask(t, "i72") || !r.hasTask(t, "i73") || r.refs(t, i72) != "" || r.refs(t, i73) == "" {
		t.Errorf("after forget --landed: i72 kept %v (refs %q), i73 kept %v (refs %q); want i72 gone with its refs, i73 kept",
			r.hasTask(t, "i72"), r.refs(t, i72), r.hasTask(t, "i73"), r.refs(t, i73))
	}
	if !slices.Equal(r.b.destroyed, []repo.Slug{i72.Slug}) {
		t.Errorf("workspaces destroyed = %v; want i72's", r.b.destroyed)
	}
	if ls := r.list(t); len(ls) != 1 {
		t.Errorf("task ls after forget = %v; want i73 alone", ls)
	}
}

// forget refuses a task that is still running, and a named forget goes together or not at all: the landed task named
// beside it stays too.
func TestForgetRefusesARunningTask(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	running := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	r.task(t, "i74", workspace.TaskStatus{State: workspace.TaskRunning, PID: os.Getpid(), PIDStart: mustStart(t), Deadline: time.Now().Add(time.Hour)},
		map[string]string{"feat/74": running})

	_, err := r.forget(ForgetOptions{Names: []repo.TaskName{taskName(t, "i72"), taskName(t, "i74")}})
	if err == nil || !strings.Contains(err.Error(), "kept task i74: is running\n  try: emu task cancel i74 ") ||
		!strings.Contains(err.Error(), "nothing was forgotten") {
		t.Fatalf("forget of a running task = %v; want a refusal naming it", err)
	}
	if !r.hasTask(t, "i72") || !r.hasTask(t, "i74") || r.refs(t, i72) == "" || len(r.b.destroyed) != 0 {
		t.Errorf("a refused forget removed something: i72 %v (refs %q), i74 %v, destroyed %v", r.hasTask(t, "i72"), r.refs(t, i72),
			r.hasTask(t, "i74"), r.b.destroyed)
	}
	out, err := r.forget(ForgetOptions{Landed: true})
	if err != nil || !strings.Contains(out, "kept task i74: is running") || r.hasTask(t, "i72") || !r.hasTask(t, "i74") {
		t.Errorf("forget --landed = %q, %v; want i72 forgotten and running i74 kept", out, err)
	}
}

// A named task whose work has not landed is forgotten with its imported refs kept, as emu rm keeps them; one whose
// workspace holds work emu import has not brought back is refused, as emu rm refuses it, and kept by --landed.
func TestForgetKeepsRefsOfWorkNotLandedAndRefusesUnimportedWork(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	open := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	i73 := r.task(t, "i73", imported(), map[string]string{"feat/73": open})
	r.b.work[i72.Slug] = workspace.WorkState{Commits: 1}

	if _, err := r.forget(ForgetOptions{Names: []repo.TaskName{taskName(t, "i72")}}); err == nil ||
		!strings.Contains(err.Error(), "kept task i72: holds unimported work: 1 commit\n  try: emu import --task i72 ") {
		t.Errorf("forget of a task holding unimported work = %v; want emu rm's refusal", err)
	}
	if out, err := r.forget(ForgetOptions{Landed: true}); err != nil || !strings.Contains(out, "kept task i72: holds unimported work") || !r.hasTask(t, "i72") {
		t.Errorf("forget --landed = %q, %v; want i72 kept for its unimported work", out, err)
	}

	out, err := r.forget(ForgetOptions{Names: []repo.TaskName{taskName(t, "i73")}})
	if err != nil || !strings.Contains(out, "forgot task i73 (workspace "+i73.Slug.String()+"): its workspace and record\n  kept: its imported refs under "+
		i73.RefPrefix()+" (1 branch not landed)\n") {
		t.Errorf("forget i73 = %q, %v", out, err)
	}
	if r.hasTask(t, "i73") || r.refs(t, i73) != i73.RefPrefix()+"feat/73" {
		t.Errorf("after forget i73: task kept %v, refs %q; want the record gone and the ref kept", r.hasTask(t, "i73"), r.refs(t, i73))
	}
	if _, err := r.forget(ForgetOptions{Names: []repo.TaskName{taskName(t, "i73")}}); err == nil || !strings.Contains(err.Error(), "has no task i73") {
		t.Errorf("forget of a forgotten task = %v; want the name refused", err)
	}
}

// The check runs again once the plan holds the repo's tasks lock and the task's workspace lock: a ref that moved to
// work not landed after the first check keeps the task, its workspace and the ref.
func TestForgetLandedChecksAgainUnderTheLock(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	open := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	r.b.onWork = func(tk workspace.Task) { gitRun(t, r.root, "update-ref", tk.RefPrefix()+"feat/72", open) }

	out, err := r.forget(ForgetOptions{Landed: true})
	if err != nil || !strings.Contains(out, "kept task i72: has 1 branch of work not landed\n") || !strings.Contains(out, "no task to forget\n") {
		t.Errorf("forget --landed with a ref moved during the plan = %q, %v; want i72 kept", out, err)
	}
	if !r.hasTask(t, "i72") || r.refs(t, i72) != i72.RefPrefix()+"feat/72" || len(r.b.destroyed) != 0 {
		t.Errorf("after forget --landed: i72 kept %v, refs %q, destroyed %v; want the task, its ref and workspace kept",
			r.hasTask(t, "i72"), r.refs(t, i72), r.b.destroyed)
	}
	if got := r.rev(t, i72.RefPrefix()+"feat/72"); got != open {
		t.Errorf("i72's ref is at %s; want it left at %s, where it moved", got, open)
	}
}

// A task whose refs cannot be deleted keeps its workspace and record too, and the other tasks still go: its refs are
// deleted before its workspace, so a failure never leaves refs without a task.
func TestForgetKeepsTheWholeTaskWhenItsRefsCannotBeDeleted(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	i75 := r.task(t, "i75", imported(), map[string]string{"feat/75": r.rev(t, "HEAD")})
	open := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	// i72 goes first (by name); as its workspace goes, i75's ref moves, after the check under the lock read it.
	r.b.onDestroy = func(s repo.Slug) error {
		if s == i72.Slug {
			gitRun(t, r.root, "update-ref", i75.RefPrefix()+"feat/75", open)
		}
		return nil
	}

	out, err := r.forget(ForgetOptions{Landed: true})
	if err == nil || !strings.Contains(err.Error(), "cannot forget task i75 (workspace "+i75.Slug.String()+"): its imported refs under "+i75.RefPrefix()+
		" could not be deleted") || !strings.Contains(err.Error(), "moved") || !strings.Contains(err.Error(), "nothing of it was removed") {
		t.Errorf("forget --landed = %v; want i75's refs refused as moved", err)
	}
	if !strings.Contains(out, "forgot task i72 ") || r.hasTask(t, "i72") || r.refs(t, i72) != "" {
		t.Errorf("forget --landed printed %q; i72 kept %v (refs %q); want i72 forgotten with its refs", out, r.hasTask(t, "i72"), r.refs(t, i72))
	}
	if !r.hasTask(t, "i75") || r.refs(t, i75) != i75.RefPrefix()+"feat/75" || !slices.Equal(r.b.destroyed, []repo.Slug{i72.Slug}) {
		t.Errorf("after forget --landed: i75 kept %v, refs %q, destroyed %v; want i75's task, ref and workspace kept",
			r.hasTask(t, "i75"), r.refs(t, i75), r.b.destroyed)
	}
}

// A workspace the backend fails to remove after the plan keeps the task's workspace and record; its refs, of landed
// work, are already gone, and a named forget finishes the task.
func TestForgetAfterABackendFailure(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	i72 := r.landedSquash(t)
	r.b.onDestroy = func(repo.Slug) error { return errors.New("the volume is busy") }

	_, err := r.forget(ForgetOptions{Landed: true})
	if err == nil || !strings.Contains(err.Error(), "cannot remove task i72 (workspace "+i72.Slug.String()+"): the volume is busy\n  deleted: its imported refs (the work is landed)\n  kept: its workspace and record") ||
		!strings.Contains(err.Error(), "\n  try: emu task forget i72 ") {
		t.Errorf("forget --landed with a failing backend = %v; want the failure named with the retry", err)
	}
	if !r.hasTask(t, "i72") || r.refs(t, i72) != "" {
		t.Errorf("after the failure: i72 kept %v, refs %q; want the task kept and its refs gone", r.hasTask(t, "i72"), r.refs(t, i72))
	}

	r.b.onDestroy = nil
	out, err := r.forget(ForgetOptions{Names: []repo.TaskName{taskName(t, "i72")}})
	if err != nil || out != "forgot task i72 (workspace "+i72.Slug.String()+"): its workspace and record\n" || r.hasTask(t, "i72") {
		t.Errorf("forget i72 again = %q, %v; want it forgotten", out, err)
	}
}

// emu task ls leaves out a task that finished more than 14 days ago with work the conflict check cannot place on the
// checked-out branch, naming it in hidden; --all and --names list it. An old task whose work merges cleanly, and a
// recent one that conflicts, stay listed.
func TestListHidesOldTasksTheCheckCannotPlace(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	host := r.commit(t, r.base, map[string]string{"shared.txt": "1\ntwo\nthree\nfour\nfive\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	conflicting := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	clean := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	old := time.Now().Add(-HideAfter - time.Hour).UTC().Truncate(time.Second)
	for name, commit := range map[string]string{"stale": conflicting, "quiet": clean, "fresh": conflicting} {
		tk := r.task(t, name, imported(), map[string]string{"fix": commit})
		if name == "fresh" {
			continue
		}
		if _, err := workspace.UpdateTask(r.c, tk, func(cur *workspace.Task) { cur.Status.Updated = old }); err != nil {
			t.Fatal(err)
		}
	}
	names := func(d ListDoc) []string {
		var out []string
		for _, e := range d.Tasks {
			out = append(out, e.Name)
		}
		return out
	}
	d := listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root})
	if got := names(d); !slices.Equal(got, []string{"fresh", "quiet"}) || !slices.Equal(d.Hidden, []string{"stale"}) {
		t.Errorf("task ls = %q, hidden %q; want fresh and quiet listed, stale hidden", got, d.Hidden)
	}
	d = listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root, All: true})
	if got := names(d); !slices.Equal(got, []string{"fresh", "quiet", "stale"}) || d.Hidden == nil || len(d.Hidden) != 0 {
		t.Errorf("task ls --all = %q, hidden %q; want every task and none hidden", got, d.Hidden)
	}
	d = listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root, Names: []repo.TaskName{taskName(t, "stale")}})
	if got := names(d); !slices.Equal(got, []string{"stale"}) {
		t.Errorf("task ls --names stale = %q; want it listed", got)
	}
	r.out.Reset()
	if err := List(r.h, ListOptions{RepoArg: r.root}); err != nil ||
		!strings.Contains(r.out.String(), "hidden: 1 task (stale), over 14 days old with work that conflicts or could not be checked") {
		t.Errorf("task ls text = %q, %v; want the hidden task named", r.out, err)
	}
}
