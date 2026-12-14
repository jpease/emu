package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// conflictRepo is a fixture whose main branch holds shared.txt (five lines) and other.txt, and whose host reads each
// task's branches from the real refs under refs/agent/<task slug>/, as emu task status does.
type conflictRepo struct {
	fixture
	h    Host
	out  *bytes.Buffer
	base string
}

func newConflictRepo(t *testing.T) conflictRepo {
	t.Helper()
	f := newFixture(t, 2)
	r := conflictRepo{fixture: f, out: &bytes.Buffer{}}
	r.base = r.commit(t, "main", map[string]string{"shared.txt": "one\ntwo\nthree\nfour\nfive\n", "other.txt": "a\nb\nc\n"})
	gitRun(t, f.root, "reset", "-q", "--hard", r.base)
	r.h = testHost(f.c)
	r.h.Out = r.out
	r.h.Branches = func(tk workspace.Task) ([]importer.BranchStatus, error) {
		return importer.BranchStates(f.root, tk.Slug, &tk.Name, importer.Verification{})
	}
	r.h.Report = func(workspace.Task) (importer.ReviewDoc, error) { return importer.ReviewDoc{}, nil }
	r.h.Drafts = func(workspace.Task) (int, error) { return 0, nil }
	return r
}

// commit is a new commit on parent ("" for none) with files written over parent's tree, made in a scratch index so
// the work tree and the checked-out branch stay as they are.
func (r conflictRepo) commit(t *testing.T, parent string, files map[string]string) string {
	t.Helper()
	env := append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(t.TempDir(), "index"))
	git := func(stdin string, args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", r.root}, args...)...)
		cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	if parent != "" {
		git("", "read-tree", parent)
	}
	for name, text := range files {
		blob := git(text, "hash-object", "-w", "--stdin")
		git("", "update-index", "--add", "--cacheinfo", "100644,"+blob+","+name)
	}
	args := []string{"commit-tree", git("", "write-tree"), "-m", "change"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	return git("", args...)
}

// task opens task name in state with branch at each commit of branches, as emu import leaves it.
func (r conflictRepo) task(t *testing.T, name string, st workspace.TaskStatus, branches map[string]string) workspace.Task {
	t.Helper()
	tk, _, err := workspace.OpenTask(r.c, repo.Path{Root: r.root}, taskName(t, name), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.UpdateTaskStatus(r.c, tk, func(s *workspace.TaskStatus) { *s = st }); err != nil {
		t.Fatal(err)
	}
	for b, sha := range branches {
		gitRun(t, r.root, "update-ref", tk.RefPrefix()+b, sha)
	}
	return tk
}

func imported() workspace.TaskStatus {
	rc := 0
	return workspace.TaskStatus{State: workspace.TaskImported, Exit: &rc}
}

func (r conflictRepo) conflicts(t *testing.T) ConflictsDoc {
	t.Helper()
	r.out.Reset()
	if err := Conflicts(r.h, ConflictsOptions{RepoArg: r.root, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var d ConflictsDoc
	if err := json.Unmarshal(r.out.Bytes(), &d); err != nil {
		t.Fatalf("task conflicts --json is not JSON: %v\n%s", err, r.out)
	}
	return d
}

func (r conflictRepo) list(t *testing.T) map[string]ListEntry {
	t.Helper()
	d := listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root})
	m := map[string]ListEntry{}
	for _, e := range d.Tasks {
		m[e.Name] = e
	}
	return m
}

func (r conflictRepo) result(t *testing.T, name string) ResultDoc {
	t.Helper()
	r.out.Reset()
	if err := Result(r.h, ShowOptions{Name: taskName(t, name), RepoArg: r.root, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var d ResultDoc
	if err := json.Unmarshal(r.out.Bytes(), &d); err != nil {
		t.Fatalf("task result --json is not JSON: %v\n%s", err, r.out)
	}
	return d
}

func count(e ListEntry) string {
	if e.Conflicts == nil {
		return "null"
	}
	return fmt.Sprint(*e.Conflicts)
}

// Two tasks whose branches change the same line conflict, and the pair is reported with the path; a third task that
// changed another file conflicts with neither. ls counts each task's conflicts and result lists them.
func TestConflictsReportsBranchesThatEditTheSameLines(t *testing.T) {
	r := newConflictRepo(t)
	alpha := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\nTHREE\nfour\nfive\n"})
	beta := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\n3\nfour\nfive\n"})
	gamma := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	r.task(t, "alpha", imported(), map[string]string{"fix": alpha})
	r.task(t, "beta", imported(), map[string]string{"fix": beta})
	r.task(t, "gamma", imported(), map[string]string{"docs": gamma})

	d := r.conflicts(t)
	if !d.Untrusted || d.Host == nil || !d.Host.Host || d.Host.Branch != "main" || d.Host.Commit != r.base || len(d.Branches) != 3 || len(d.Notes) != 0 {
		t.Fatalf("task conflicts = %+v; want main at the base and three branches checked, no note", d)
	}
	want := Conflict{A: ConflictSide{Task: "alpha", Branch: "fix", Commit: alpha}, B: ConflictSide{Task: "beta", Branch: "fix", Commit: beta},
		Paths: []string{"shared.txt"}, PathCount: 1}
	if len(d.Conflicts) != 1 || fmt.Sprint(d.Conflicts[0]) != fmt.Sprint(want) {
		t.Fatalf("conflicts = %+v; want only %+v", d.Conflicts, want)
	}

	ls := r.list(t)
	for name, n := range map[string]string{"alpha": "1", "beta": "1", "gamma": "0"} {
		if got := count(ls[name]); got != n {
			t.Errorf("task ls conflicts of %s = %s; want %s", name, got, n)
		}
	}
	if res := r.result(t, "beta"); len(res.Conflicts) != 1 || res.Conflicts[0].A.Task != "alpha" || res.Conflicts[0].B.Task != "beta" {
		t.Errorf("task result beta conflicts = %+v; want the pair with alpha", res.Conflicts)
	}
	if res := r.result(t, "gamma"); res.Conflicts == nil || len(res.Conflicts) != 0 {
		t.Errorf("task result gamma conflicts = %#v; want an empty list", res.Conflicts)
	}

	r.out.Reset()
	if err := Conflicts(r.h, ConflictsOptions{RepoArg: r.root}); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("task alpha branch fix (%s) conflicts with task beta branch fix (%s) in shared.txt\n", alpha[:12], beta[:12])
	if !strings.Contains(r.out.String(), line) || !strings.Contains(r.out.String(), "checked 3 branches of finished tasks against the checked-out branch main") {
		t.Errorf("task conflicts text lacks %q:\n%s", line, r.out)
	}
	r.out.Reset()
	if err := List(r.h, ListOptions{RepoArg: r.root}); err != nil || !strings.Contains(r.out.String(), ", 1 branch, verify not run, 1 conflict\n") {
		t.Errorf("task ls text = %q, %v; want the conflict counted", r.out, err)
	}
}

// A branch that conflicts with a commit the host branch got after the task started is reported against the
// checked-out branch; once that branch lands, it is no longer checked.
func TestConflictsReportsABranchAgainstNewHostCommits(t *testing.T) {
	r := newConflictRepo(t)
	delta := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	r.task(t, "delta", imported(), map[string]string{"fix": delta})
	if d := r.conflicts(t); len(d.Conflicts) != 0 {
		t.Fatalf("conflicts before the host commit = %+v; want none", d.Conflicts)
	}
	host := r.commit(t, r.base, map[string]string{"shared.txt": "1\ntwo\nthree\nfour\nfive\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", host)

	d := r.conflicts(t)
	if len(d.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v; want delta against main", d.Conflicts)
	}
	c := d.Conflicts[0]
	if c.A.Task != "delta" || c.A.Commit != delta || !c.B.Host || c.B.Branch != "main" || c.B.Commit != host || !slices.Equal(c.Paths, []string{"shared.txt"}) {
		t.Errorf("conflict = %+v; want delta's fix against main at the new commit, in shared.txt", c)
	}
	if n := count(r.list(t)["delta"]); n != "1" {
		t.Errorf("task ls conflicts of delta = %s; want 1", n)
	}

	// The owner resolves it and lands the branch: it is in main, so nothing is left to check.
	gitRun(t, r.root, "merge", "-q", "-s", "ours", "-m", "land", delta)
	if d := r.conflicts(t); len(d.Branches) != 0 || len(d.Conflicts) != 0 {
		t.Errorf("after landing: %+v; want no branch checked", d)
	}
}

// Only finished tasks are checked: a running task's branches are left out and its count is null, while queued or
// running. A detached HEAD leaves out the host merges, says so, and still checks the pairs.
func TestConflictsLeavesOutRunningTasksAndADetachedHead(t *testing.T) {
	r := newConflictRepo(t)
	alpha := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\nTHREE\nfour\nfive\n"})
	beta := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\n3\nfour\nfive\n"})
	r.task(t, "alpha", imported(), map[string]string{"fix": alpha})
	r.task(t, "beta", workspace.TaskStatus{State: workspace.TaskRunning, PID: os.Getpid(), PIDStart: mustStart(t), Deadline: time.Now().Add(time.Hour)},
		map[string]string{"fix": beta})
	if d := r.conflicts(t); len(d.Branches) != 1 || len(d.Conflicts) != 0 {
		t.Errorf("with beta running: %+v; want alpha alone checked", d)
	}
	ls := r.list(t)
	if count(ls["beta"]) != "null" || count(ls["alpha"]) != "0" {
		t.Errorf("task ls conflicts: alpha %s, beta %s; want 0 and null", count(ls["alpha"]), count(ls["beta"]))
	}
	if res := r.result(t, "beta"); res.Conflicts != nil {
		t.Errorf("task result of running beta conflicts = %+v; want null", res.Conflicts)
	}

	gamma := r.commit(t, r.base, map[string]string{"shared.txt": "one\ntwo\nthree!\nfour\nfive\n"})
	r.task(t, "gamma", imported(), map[string]string{"fix": gamma})
	gitRun(t, r.root, "checkout", "-q", "--detach")
	d := r.conflicts(t)
	if d.Host != nil || len(d.Conflicts) != 1 || d.Conflicts[0].B.Task != "gamma" || len(d.Notes) != 1 || !strings.Contains(d.Notes[0], "not on a branch") {
		t.Errorf("with HEAD detached: %+v; want no host, alpha against gamma, and a note", d)
	}
	l := listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root})
	if len(l.Notes) != 1 || !strings.Contains(l.Notes[0], "not on a branch") {
		t.Errorf("task ls notes = %q; want the detached HEAD noted once", l.Notes)
	}
}

// A conflict lists at most importer.MaxConflictPaths paths and counts them all; a branch with no history in common
// with the others is noted, not reported as a conflict, and the rest are still checked.
func TestConflictsCapsThePathsAndNotesAMergeThatCannotRun(t *testing.T) {
	r := newConflictRepo(t)
	files := func(text string) map[string]string {
		m := map[string]string{}
		for i := range importer.MaxConflictPaths + 5 {
			m[fmt.Sprintf("f%02d.txt", i)] = text
		}
		return m
	}
	start := r.commit(t, r.base, files("x\n"))
	gitRun(t, r.root, "reset", "-q", "--hard", start)
	r.task(t, "alpha", imported(), map[string]string{"fix": r.commit(t, start, files("alpha\n"))})
	r.task(t, "beta", imported(), map[string]string{"fix": r.commit(t, start, files("beta\n"))})
	r.task(t, "orphan", imported(), map[string]string{"fix": r.commit(t, "", map[string]string{"new.txt": "x\n"})})

	d := r.conflicts(t)
	if len(d.Conflicts) != 1 || len(d.Conflicts[0].Paths) != importer.MaxConflictPaths || d.Conflicts[0].PathCount != importer.MaxConflictPaths+5 {
		t.Fatalf("conflicts = %+v; want alpha against beta, %d paths listed of %d", d.Conflicts, importer.MaxConflictPaths, importer.MaxConflictPaths+5)
	}
	if len(d.Notes) != 3 || !strings.Contains(d.Notes[0], "a branch of task orphan (") || strings.Contains(strings.Join(d.Notes, ""), "fix") {
		t.Errorf("notes = %q; want the orphan's three merges noted by commit, not by the session's branch name", d.Notes)
	}
	r.out.Reset()
	if err := Conflicts(r.h, ConflictsOptions{RepoArg: r.root}); err != nil || !strings.Contains(r.out.String(), " and 5 more\n") {
		t.Errorf("task conflicts text = %q, %v; want the paths left out counted", r.out, err)
	}
	if e := r.list(t)["orphan"]; count(e) != "0" || len(e.Notes) != 3 {
		t.Errorf("task ls orphan = %+v; want 0 conflicts and its three merges noted", e)
	}
}
