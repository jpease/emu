package task

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// stackedRepo is a conflictRepo whose host reads the real import report too, with task i41's work on host branch
// feat/41 and task i42 seeded from it (Seed) with main as the trunk (TrunkSeed). i42 brings back feat/41 and main as
// they came in, beside the one branch it committed on, feat/42; old is the same task recorded before emu kept seeds.
func stackedRepo(t *testing.T) (r conflictRepo, base41, own string) {
	t.Helper()
	r = newConflictRepo(t)
	r.h.Report = func(tk workspace.Task) (importer.ReviewDoc, error) {
		return importer.TaskReport(r.root, tk.Slug, tk.Name, importer.Acceptance{}, importer.Verification{})
	}
	base41 = r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	gitRun(t, r.root, "branch", "feat/41", base41)
	seed := func(tk workspace.Task, seed, trunk string) {
		if _, err := workspace.UpdateTask(r.c, tk, func(cur *workspace.Task) { cur.Seed, cur.TrunkSeed = seed, trunk }); err != nil {
			t.Fatal(err)
		}
	}
	seed(r.task(t, "i41", imported(), map[string]string{"feat/41": base41}), r.base, "")
	own = r.commit(t, base41, map[string]string{"other.txt": "a\nb\nC\n"})
	stacked := map[string]string{"feat/41": base41, "feat/42": own, "main": r.base}
	seed(r.task(t, "i42", imported(), stacked), base41, r.base)
	r.task(t, "old", imported(), stacked)
	return r, base41, own
}

// A task seeded from another task's branch that commits only on a new branch shows exactly that branch in task ls,
// status and result and in its land steps; the base branch and the trunk it brought back as they came in are named
// once, as unchanged.
func TestStackedTaskShowsOnlyTheBranchItChanged(t *testing.T) {
	t.Parallel()
	r, base41, own := stackedRepo(t)
	wantUnchanged := []UnchangedBranch{{Branch: "feat/41", Commit: base41}, {Branch: "main", Commit: r.base}}

	ls := r.list(t)
	for name, want := range map[string][2]int{"i41": {1, 0}, "i42": {1, 2}, "old": {3, 0}} {
		e := ls[name]
		if e.Branches == nil || e.Unchanged == nil || *e.Branches != want[0] || *e.Unchanged != want[1] {
			t.Errorf("task ls %s: branches %v, unchanged %v; want %d and %d", name, e.Branches, e.Unchanged, want[0], want[1])
		}
	}
	r.out.Reset()
	if err := List(r.h, ListOptions{RepoArg: r.root}); err != nil || !strings.Contains(r.out.String(), ", 1 branch, verify not run, 2 unchanged") {
		t.Errorf("task ls text = %q, %v; want i42's one branch and its 2 unchanged ones", r.out, err)
	}

	r.out.Reset()
	if err := Status(r.h, ShowOptions{Name: taskName(t, "i42"), RepoArg: r.root, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var st StatusDoc
	if err := json.Unmarshal(r.out.Bytes(), &st); err != nil {
		t.Fatalf("task status --json is not JSON: %v\n%s", err, r.out)
	}
	if len(st.Branches) != 1 || st.Branches[0].Branch != "feat/42" || !slices.Equal(st.Unchanged, wantUnchanged) {
		t.Errorf("task status i42: branches %+v, unchanged %+v; want feat/42 and %+v", st.Branches, st.Unchanged, wantUnchanged)
	}

	res := r.result(t, "i42")
	var lands []string
	for _, b := range res.Branches {
		for _, a := range b.AllowedActions {
			if a.Action == "land" {
				lands = append(lands, a.Command)
			}
		}
	}
	if len(res.Branches) != 1 || res.Branches[0].Commit != own || !slices.Equal(res.Unchanged, wantUnchanged) ||
		len(lands) != 1 || !strings.Contains(lands[0], "--branch feat/42 ") {
		t.Errorf("task result i42: branches %+v, unchanged %+v, land steps %q; want feat/42 alone", res.Branches, res.Unchanged, lands)
	}
	r.out.Reset()
	if err := Result(r.h, ShowOptions{Name: taskName(t, "i42"), RepoArg: r.root}); err != nil {
		t.Fatal(err)
	}
	text := r.out.String()
	if line := "unchanged since the task's seed (none of its work): feat/41 at " + base41[:12] + ", main at " + r.base[:12] + "\n"; !strings.Contains(text, line) ||
		strings.Count(text, "next (land") != 1 || !strings.Contains(text, "--branch feat/42 ") {
		t.Errorf("task result i42 text = %q; want feat/42's land step alone and %q", text, line)
	}
}

// A task recorded before emu kept seeds has none: every branch it brought back is listed as its work.
func TestTaskWithoutSeedsListsEveryBranch(t *testing.T) {
	t.Parallel()
	r, _, _ := stackedRepo(t)
	res := r.result(t, "old")
	var got []string
	for _, b := range res.Branches {
		got = append(got, b.Branch)
	}
	if want := []string{"feat/41", "feat/42", "main"}; !slices.Equal(got, want) || res.Unchanged == nil || len(res.Unchanged) != 0 {
		t.Errorf("task result old: branches %q, unchanged %#v; want %q and [], never null", got, res.Unchanged, want)
	}
}

// The first session records the commits its workspace is seeded from: the task's base branch and its trunk. The trunk
// is the policy base when the repo's policy names one, which the session's seed bundles as it does for any session;
// else the branch origin/HEAD names, which the session's options carry as Trunk. With neither there is none: the
// branch the repo has checked out never stands in.
func TestRunnerRecordsTheTrunkSeed(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	for _, tc := range []struct {
		name       string
		policyBase bool
		originHead string // the branch refs/remotes/origin/HEAD names; "" for none
		want       string // the trunk branch recorded; "" for none
		wantOpt    string // the session's Trunk; "" for nil
	}{
		{name: "policy base", policyBase: true, originHead: "main", want: "release"},
		{name: "no policy base: origin/HEAD", originHead: "release", want: "release", wantOpt: "release"},
		{name: "no policy base, no origin/HEAD: not the checked-out branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 1)
			gitRun(t, f.root, "branch", "feat/41")
			gitRun(t, f.root, "commit", "-q", "--allow-empty", "-m", "main moves on")
			gitRun(t, f.root, "branch", "release")
			gitRun(t, f.root, "commit", "-q", "--allow-empty", "-m", "main moves again")
			if tc.policyBase {
				f.policy(t, fmt.Sprintf("machine_cap = 1\n[repo.%q]\ntool = \"claude\"\nbase = \"release\"\n", f.root))
			}
			if tc.originHead != "" {
				gitRun(t, f.root, "update-ref", "refs/remotes/origin/"+tc.originHead, tc.originHead)
				gitRun(t, f.root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+tc.originHead)
			}
			base, err := repo.ParseBranchName("feat/41")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "i42"), &base); err != nil {
				t.Fatal(err)
			}
			h := testHost(f.c)
			h.Out = &bytes.Buffer{}
			var seeded *repo.BranchName
			h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
				seeded = o.Trunk
				return 0, "", nil
			}
			h.Import = func(workspace.Task) error { return nil }
			if err := Runner(h, RunnerOptions{Name: taskName(t, "i42"), RepoArg: f.root, Prompt: "go"}); err != nil {
				t.Fatal(err)
			}
			tk := f.task(t, "i42")
			wantTrunk := ""
			if tc.want != "" {
				wantTrunk = branchCommit(repo.Path{Root: f.root}, tc.want)
			}
			if seed := branchCommit(repo.Path{Root: f.root}, "feat/41"); tk.Seed != seed || tk.TrunkSeed != wantTrunk || seed == wantTrunk {
				t.Errorf("recorded seed %q and trunk seed %q; want %q and %q", tk.Seed, tk.TrunkSeed, seed, wantTrunk)
			}
			if (seeded == nil) != (tc.wantOpt == "") || seeded != nil && seeded.String() != tc.wantOpt {
				t.Errorf("the session's Trunk is %v, want %q", seeded, tc.wantOpt)
			}
		})
	}
}

// With push_remote and push_repo set (Verification.Push) the land step task result offers is emu land --push; the
// steps of a repo without them are the plain emu land ones (TestStackedTaskShowsOnlyTheBranchItChanged).
func TestTaskResultOffersPushWhenPolicyEnablesIt(t *testing.T) {
	t.Parallel()
	r, _, _ := stackedRepo(t)
	r.h.Report = func(tk workspace.Task) (importer.ReviewDoc, error) {
		return importer.TaskReport(r.root, tk.Slug, tk.Name, importer.Acceptance{}, importer.Verification{Push: true})
	}
	r.out.Reset()
	if err := Result(r.h, ShowOptions{Name: taskName(t, "i42"), RepoArg: r.root}); err != nil {
		t.Fatal(err)
	}
	if text := r.out.String(); !strings.Contains(text, "next (land, the owner's step at a terminal): emu land --push --task i42 --branch feat/42 ") {
		t.Errorf("task result text = %q; want the --push land step", text)
	}
}
