package task

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// A branch whose commits another task's branch holds as rebased copies, with more work of its own on top, is left out
// of the conflict check and listed as superseded by that branch in task ls, status and result, though its merge with
// that branch conflicts.
func TestConflictsLeavesOutABranchAnotherTaskRebased(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	a1 := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	a2 := r.commit(t, a1, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	host := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	b1 := r.commit(t, host, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	b2 := r.commit(t, b1, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	b3 := r.commit(t, b2, map[string]string{"shared.txt": "1st\ntwo\nthree\nfour\nFIVE\n"})
	r.task(t, "old", imported(), map[string]string{"feat/a": a2})
	r.task(t, "new", imported(), map[string]string{"feat/b": b3})
	m, err := importer.NewMerger(r.root, "")
	if err != nil {
		t.Fatal(err)
	}
	if ans, err := m.Merge(b3, a2); err != nil || !ans.Conflicted {
		t.Fatalf("the merge of the old copy into the rebased branch = %+v, %v; want a conflict", ans, err)
	}

	d := r.conflicts(t)
	want := Superseded{ConflictSide: ConflictSide{Task: "old", Branch: "feat/a", Commit: a2}, By: ConflictSide{Task: "new", Branch: "feat/b", Commit: b3}}
	if len(d.Superseded) != 1 || d.Superseded[0] != want {
		t.Fatalf("superseded = %+v; want %+v", d.Superseded, want)
	}
	if len(d.Conflicts) != 0 || len(d.Branches) != 1 || d.Branches[0].Task != "new" || len(d.Notes) != 0 {
		t.Errorf("task conflicts = %+v; want new's branch alone checked, no conflict and no note", d)
	}
	parent, err := repo.SlugOf(repo.Path{Root: r.root})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(workspace.PatchesCachePath(r.c, parent)); err != nil || !strings.Contains(string(b), host+" "+a2) ||
		!strings.Contains(string(b), host+" "+b3) {
		t.Errorf("patch-id cache %s, %v; want both branches' patches kept by the checked-out tip", b, err)
	}
	r.out.Reset()
	if err := Conflicts(r.h, ConflictsOptions{RepoArg: r.root}); err != nil ||
		!strings.Contains(r.out.String(), "left out 1 branch whose work another task's branch holds") ||
		!strings.Contains(r.out.String(), "task old branch feat/a ("+a2[:12]+") is held by task new branch feat/b ("+b3[:12]+")\n") {
		t.Errorf("task conflicts text = %q, %v; want the superseded branch named", r.out, err)
	}

	ls := r.list(t)
	if e := ls["old"]; e.Branches == nil || *e.Branches != 0 || e.Superseded == nil || *e.Superseded != 1 || count(e) != "0" || e.Verify != nil {
		t.Errorf("task ls old = %+v; want no branch, 1 superseded, no conflict", e)
	}
	if e := ls["new"]; e.Branches == nil || *e.Branches != 1 || e.Superseded == nil || *e.Superseded != 0 {
		t.Errorf("task ls new = %+v; want its branch, none superseded", e)
	}
	r.out.Reset()
	if err := List(r.h, ListOptions{RepoArg: r.root}); err != nil || !strings.Contains(r.out.String(), "task old: imported, started ") ||
		!strings.Contains(r.out.String(), ", 0 branches, 1 superseded\n") {
		t.Errorf("task ls text = %q, %v; want old's branch counted as superseded", r.out, err)
	}

	if res := r.result(t, "old"); len(res.Superseded) != 1 || res.Superseded[0] != want || res.Conflicts == nil || len(res.Conflicts) != 0 {
		t.Errorf("task result old = superseded %+v, conflicts %+v; want %+v and none", res.Superseded, res.Conflicts, want)
	}
	r.out.Reset()
	if err := Status(r.h, ShowOptions{Name: taskName(t, "old"), RepoArg: r.root, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var st StatusDoc
	if err := json.Unmarshal(r.out.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Branches) != 0 || len(st.Superseded) != 1 || st.Superseded[0] != want {
		t.Errorf("task status old = branches %+v, superseded %+v; want none and %+v", st.Branches, st.Superseded, want)
	}
	r.out.Reset()
	if err := Status(r.h, ShowOptions{Name: taskName(t, "old"), RepoArg: r.root}); err != nil ||
		!strings.Contains(r.out.String(), "superseded (another task's branch holds its work): feat/a at "+a2[:12]+", held by task new branch feat/b at "+b3[:12]+"\n") {
		t.Errorf("task status text = %q, %v; want the superseded line", r.out, err)
	}
}

// Two tasks that add the same line at two places in a file hold different work.
func TestSameLineAtAnotherPlaceIsNotSuperseded(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	a := r.commit(t, r.base, map[string]string{"shared.txt": "one\nnew\ntwo\nthree\nfour\nfive\n"})
	b := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\nthree\nfour\nnew\nfive\n"})
	r.task(t, "a", imported(), map[string]string{"feat/a": a})
	r.task(t, "b", imported(), map[string]string{"feat/b": b})
	if d := r.conflicts(t); len(d.Superseded) != 0 || len(d.Branches) != 2 {
		t.Errorf("task conflicts = superseded %+v, branches %+v; want none superseded and both listed", d.Superseded, d.Branches)
	}
}

// Two branches holding the same patches as different commits supersede only once: the task emu recorded a state for
// last keeps its branch.
func TestSupersededPicksTheNewerOfTwoCopies(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	x := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	host := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	y := r.commit(t, host, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	at := func(tk workspace.Task, d time.Duration) {
		if _, err := workspace.UpdateTask(r.c, tk, func(cur *workspace.Task) {
			cur.Status.Updated = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(d)
		}); err != nil {
			t.Fatal(err)
		}
	}
	at(r.task(t, "alpha", imported(), map[string]string{"x": x}), time.Hour)
	at(r.task(t, "beta", imported(), map[string]string{"y": y}), 0)

	d := r.conflicts(t)
	if len(d.Superseded) != 1 || d.Superseded[0].Task != "beta" || d.Superseded[0].By.Task != "alpha" {
		t.Errorf("superseded = %+v; want beta's copy, held by alpha, whose state was recorded last", d.Superseded)
	}
	if len(d.Branches) != 1 || d.Branches[0].Commit != x {
		t.Errorf("checked branches = %+v; want alpha's alone", d.Branches)
	}
}

// A branch squashed into the checked-out branch, whose lines the host then changed again, reads as landed: the merge
// conflicts, the patch id of its whole change does not, and it is left out of the conflict check.
func TestConflictsLeavesOutABranchSquashedIntoTheHost(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	s1 := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	s2 := r.commit(t, s1, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	squash := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	again := r.commit(t, squash, map[string]string{"shared.txt": "1st\ntwo\nthree\nfour\nFIVE\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", again)
	tk := r.task(t, "sq", imported(), map[string]string{"feat": s2})

	if bs, err := r.h.Branches(tk, importer.NewReads()); err != nil || len(bs) != 1 || bs[0].State != importer.StateLanded {
		t.Fatalf("branches of sq = %+v, %v; want feat landed", bs, err)
	}
	d := r.conflicts(t)
	if len(d.Branches) != 0 || len(d.Conflicts) != 0 {
		t.Errorf("task conflicts = %+v; want the squashed branch left out as landed", d)
	}
	if res := r.result(t, "sq"); res.Conflicts == nil || len(res.Conflicts) != 0 {
		t.Errorf("task result sq conflicts = %+v; want none", res.Conflicts)
	}
}

// A branch squash-merged on the remote, pulled, and changed again on the host is pushed (the upstream holds it) and
// held by the checked-out branch under its patch ids: it is left out of the check, with no conflict against main.
func TestConflictsLeavesOutAPushedSquashTheHostChangedAgain(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	s1 := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	s2 := r.commit(t, s1, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	squash := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nFIVE\n"})
	again := r.commit(t, squash, map[string]string{"shared.txt": "1st\ntwo\nthree\nfour\nFIVE\n"})
	gitRun(t, r.root, "branch", "up", again)
	gitRun(t, r.root, "config", "branch.main.remote", ".")
	gitRun(t, r.root, "config", "branch.main.merge", "refs/heads/up")
	gitRun(t, r.root, "reset", "-q", "--hard", again)
	tk := r.task(t, "sq", imported(), map[string]string{"feat": s2})
	if bs, err := r.h.Branches(tk, importer.NewReads()); err != nil || len(bs) != 1 || bs[0].State != importer.StatePushed {
		t.Fatalf("branches of sq = %+v, %v; want feat pushed", bs, err)
	}
	if d := r.conflicts(t); len(d.Branches) != 0 || len(d.Conflicts) != 0 {
		t.Errorf("task conflicts = %+v; want the pushed squash left out, no conflict", d)
	}
}

// emu task status of a task whose only branches are unchanged reads no other task's branches: none of its work can be
// superseded, and the list says so.
func TestStatusWithNoWorkBranchReadsNoOtherTask(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	tk := r.task(t, "seeded", imported(), map[string]string{"main": r.base})
	if _, err := workspace.UpdateTask(r.c, tk, func(cur *workspace.Task) { cur.Seed = r.base }); err != nil {
		t.Fatal(err)
	}
	r.task(t, "other", imported(), map[string]string{"fix": r.commit(t, r.base, map[string]string{"other.txt": "x\n"})})
	var read []string
	branches := r.h.Branches
	r.h.Branches = func(tk workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error) {
		read = append(read, tk.Name.String())
		return branches(tk, reads)
	}
	r.out.Reset()
	if err := Status(r.h, ShowOptions{Name: taskName(t, "seeded"), RepoArg: r.root, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var st StatusDoc
	if err := json.Unmarshal(r.out.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || read[0] != "seeded" || st.Superseded == nil || len(st.Superseded) != 0 || len(st.Unchanged) != 1 {
		t.Errorf("read %q, status %+v; want only seeded read, its branch unchanged and superseded empty", read, st)
	}
}
