package task

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/emu"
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

// landedRepo is n tasks each with one branch whose work is in the checked-out branch in the way kind names: "merged"
// (merged into it), "squash-landed" (held as a squash that a later commit changed again, so neither ancestry nor a
// merge shows it held: only the patch-id rule does) or "pushed" (the same, held by its upstream too).
func landedRepo(t *testing.T, n int, kind string) (conflictRepo, []string) {
	t.Helper()
	r := newConflictRepo(t)
	host := r.base
	var names, tips []string
	for i := 0; i < n; i++ {
		f := fmt.Sprintf("f%d.txt", i)
		b1 := r.commit(t, r.base, map[string]string{f: "one\ntwo\n"})
		tips = append(tips, r.commit(t, b1, map[string]string{f: "one\nTWO\n"}))
		if kind != "merged" {
			host = r.commit(t, host, map[string]string{f: "one\nTWO\n"})
			host = r.commit(t, host, map[string]string{f: "one\nTWO\nthree\n"})
		}
		names = append(names, fmt.Sprintf("t%02d", i))
	}
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	if kind == "merged" {
		for _, tip := range tips {
			gitRun(t, r.root, "merge", "-q", "--no-ff", "-m", "merge", tip)
		}
	}
	if kind == "pushed" {
		gitRun(t, r.root, "update-ref", "refs/heads/up", host)
		gitRun(t, r.root, "config", "branch.main.remote", ".")
		gitRun(t, r.root, "config", "branch.main.merge", "refs/heads/up")
	}
	for i, name := range names {
		r.task(t, name, imported(), map[string]string{"feat/" + name: tips[i]})
	}
	// As emu reads them, so that the git it runs per task is counted too.
	r.h.Branches = func(tk workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error) {
		return emu.TaskBranches(r.c, tk, reads)
	}
	return r, names
}

// A second listing with no ref change runs as many git processes for 8 tasks with a landed branch each as for 2: the
// refs are read once for the listing and the landed checks are kept by commit pair (#248).
func TestListKeepsTheLandedCheckOfPushedBranches(t *testing.T) {
	for _, kind := range []string{"pushed", "merged", "squash-landed"} {
		t.Run(kind, func(t *testing.T) {
			calls, reset := gitLog(t)
			var second [][]string
			for _, n := range []int{2, 8} {
				r, names := landedRepo(t, n, kind)
				r.list(t)
				reset()
				ls := r.list(t)
				second = append(second, calls())
				for _, name := range names {
					if e := ls[name]; e.Landed == nil || *e.Landed != 1 {
						t.Errorf("task ls %s = %+v; want 1 landed", name, e)
					}
				}
			}
			if len(second[0]) != len(second[1]) {
				t.Errorf("second listing ran %d git processes for 2 tasks and %d for 8; want the same:\n%s",
					len(second[0]), len(second[1]), strings.Join(second[1], "\n"))
			}
		})
	}
}

// A listing reads the refs anew: a branch that lands, and one that is imported, between two listings show in the second.
func TestListReadsTheRefsOfEachListing(t *testing.T) {
	t.Parallel()
	r, _ := landedRepo(t, 2, "merged")
	open := r.commit(t, r.base, map[string]string{"open.txt": "x\n"})
	tk := r.task(t, "pending", imported(), map[string]string{"feat/pending": open})
	if e := r.list(t)["pending"]; e.Landed == nil || *e.Landed != 0 {
		t.Fatalf("task ls pending = %+v; want 0 landed", e)
	}
	gitRun(t, r.root, "merge", "-q", "--no-ff", "-m", "merge", open)
	gitRun(t, r.root, "update-ref", tk.RefPrefix()+"feat/more", r.commit(t, r.base, map[string]string{"more.txt": "x\n"}))
	if e := r.list(t)["pending"]; e.Branches == nil || *e.Branches != 2 || e.Landed == nil || *e.Landed != 1 {
		t.Errorf("task ls pending = branches %v landed %v; want 2 branches, 1 landed", e.Branches, e.Landed)
	}
}

// task ls counts each task's landed branches (landed or pushed) and notes, once, the tasks that are fully landed with
// the owner's step to retire them.
func TestListCountsLandedBranchesAndNamesForgetLanded(t *testing.T) {
	t.Parallel()
	r, names := landedRepo(t, 2, "pushed")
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
