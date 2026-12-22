package task

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/workspace"
)

// gitLog puts a git on PATH that records each call's arguments, one line each, and returns the file; calls reports
// what was recorded since the last reset.
func gitLog(t *testing.T) (calls func() []string, reset func()) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir, logf := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + logf + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	calls = func() []string {
		b, _ := os.ReadFile(logf)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	return calls, func() { _ = os.Remove(logf) }
}

// gitSub is the subcommand of a recorded git call, after the global options -C and -c with their values.
func gitSub(call string) string {
	f := strings.Fields(call)
	for i := 0; i < len(f); i++ {
		switch {
		case f[i] == "-C" || f[i] == "-c":
			i++
		case !strings.HasPrefix(f[i], "-"):
			return f[i]
		}
	}
	return ""
}

// pushedRepo is n tasks each with one branch the checked-out branch's upstream holds as a squash that a later commit of
// the checked-out branch changed again, so neither ancestry nor a merge shows it held: only the patch-id rule does.
func pushedRepo(t *testing.T, n int) (conflictRepo, []string) {
	t.Helper()
	r := newConflictRepo(t)
	r.h.Branches = func(tk workspace.Task) ([]importer.BranchStatus, error) {
		return importer.BranchStates(r.root, tk.Slug, &tk.Name, importer.Verification{Landed: workspace.LandedCachePath(r.c, tk.Slug)})
	}
	host := r.base
	var names []string
	var tips []string
	for i := 0; i < n; i++ {
		f := fmt.Sprintf("f%d.txt", i)
		b1 := r.commit(t, r.base, map[string]string{f: "one\ntwo\n"})
		tips = append(tips, r.commit(t, b1, map[string]string{f: "one\nTWO\n"}))
		host = r.commit(t, host, map[string]string{f: "one\nTWO\n"})
		host = r.commit(t, host, map[string]string{f: "one\nTWO\nthree\n"})
		names = append(names, fmt.Sprintf("t%02d", i))
	}
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	gitRun(t, r.root, "update-ref", "refs/heads/up", host)
	gitRun(t, r.root, "config", "branch.main.remote", ".")
	gitRun(t, r.root, "config", "branch.main.merge", "refs/heads/up")
	for i, name := range names {
		r.task(t, name, imported(), map[string]string{"feat/" + name: tips[i]})
	}
	return r, names
}

// A second listing with no ref change runs no patch-id, diff or log for the pushed branches: the landed check of the
// conflict check is kept by commit pair (#248).
func TestListKeepsTheLandedCheckOfPushedBranches(t *testing.T) {
	r, names := pushedRepo(t, 4)
	calls, reset := gitLog(t)
	r.list(t)
	first := len(calls())
	reset()
	ls := r.list(t)
	var heavy []string
	for _, c := range calls() {
		if slices.Contains([]string{"patch-id", "diff", "log", "merge-tree", "merge-base"}, gitSub(c)) {
			heavy = append(heavy, c)
		}
	}
	if len(heavy) != 0 {
		t.Errorf("second listing ran %d git commands for the landed check, e.g. %q; want none (first ran %d in all)", len(heavy), heavy[0], first)
	}
	for _, n := range names {
		if e := ls[n]; e.Landed == nil || *e.Landed != 1 {
			t.Errorf("task ls %s = %+v; want 1 landed", n, e)
		}
	}
}

// task ls counts each task's landed branches (landed or pushed) and notes, once, the tasks that are fully landed with
// the owner's step to retire them.
func TestListCountsLandedBranchesAndNamesForgetLanded(t *testing.T) {
	r, names := pushedRepo(t, 2)
	open := r.commit(t, r.base, map[string]string{"open.txt": "x\n"})
	r.task(t, "pending", imported(), map[string]string{"feat/pending": open})
	d := listJSON(t, r.h, r.out, ListOptions{RepoArg: r.root})
	for _, e := range d.Tasks {
		want := 1
		if e.Name == "pending" {
			want = 0
		}
		if e.Landed == nil || *e.Landed != want || e.Branches == nil || *e.Branches != 1 {
			t.Errorf("task ls %s = branches %v landed %v; want 1 branch, %d landed", e.Name, e.Branches, e.Landed, want)
		}
	}
	var notes []string
	for _, n := range d.Notes {
		if strings.Contains(n, "fully landed") {
			notes = append(notes, n)
		}
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "2 tasks are fully landed") ||
		!strings.Contains(notes[0], "emu task forget --landed "+r.root) {
		t.Errorf("notes = %q; want one naming %d fully landed tasks and emu task forget --landed", d.Notes, len(names))
	}
	r.out.Reset()
	if err := List(r.h, ListOptions{RepoArg: r.root}); err != nil || !strings.Contains(r.out.String(), "task t00: imported, started ") ||
		!strings.Contains(r.out.String(), ", 1 branch, verify not run, 1 landed\n") {
		t.Errorf("task ls text = %q, %v; want the landed count", r.out, err)
	}
}
