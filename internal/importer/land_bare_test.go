package importer

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// The repo's own branches land first, then each task's in the order the tasks finished; a branch built on another
// waits for it, wherever the finish order put it.
func TestOrderLand(t *testing.T) {
	t.Parallel()
	at := func(h int) time.Time { return time.Date(2026, 12, 18, h, 0, 0, 0, time.UTC) }
	cs := []LandCandidate{
		{Task: "early", Branch: "top", Commit: "c2", Finished: at(0)}, // built on late's base
		{Task: "late", Branch: "on", Commit: "c3", Finished: at(1)},
		{Task: "late", Branch: "base", Commit: "c4", Finished: at(1)},
		{Branch: "own", Commit: "c5"},
		{Task: "early", Branch: "b", Commit: "c1", Finished: at(0)},
	}
	got := orderLand(cs, func(a, b string) bool { return a == "c4" && b == "c2" })
	var order []string
	for _, c := range got {
		order = append(order, c.Commit)
	}
	if strings.Join(order, " ") != "c5 c1 c3 c4 c2" {
		t.Errorf("order = %q; want own, early's b, late's two, then early's top after late's base", order)
	}

	// From the refs: c is built on a, so it comes after a, though it was given first.
	s := newSeriesFixture(t, true)
	got = OrderLand(s.host, []LandCandidate{{Branch: "c", Commit: s.tips[2]}, {Branch: "a", Commit: s.tips[0]}, {Branch: "b", Commit: s.tips[1]}})
	order = nil
	for _, c := range got {
		order = append(order, c.Branch)
	}
	if strings.Join(order, " ") != "a c b" {
		t.Errorf("order = %q; want a, then c built on it, then b", order)
	}
}

// Only an imported or reviewed branch is taken, and a flagged one only while its base did not pass: a base that
// failed too or has no result leaves the branch in, still flagged. The export's snapshots of uncommitted and stashed
// changes are never taken; its branches that hold the session's commits are.
func TestLandablesTake(t *testing.T) {
	t.Parallel()
	imported := BranchStatus{State: StateImported}
	for _, tc := range []struct {
		s      BranchStatus
		left   string
		branch string // "" is feat
	}{
		{BranchStatus{State: StateImported, Verify: VerifyPassed}, "", ""},
		{BranchStatus{State: StateReviewed, Verify: VerifyNotRun}, "", ""},
		{BranchStatus{State: StateImported, Verify: VerifyFlagged, VerifyBase: "failed"}, "", ""},
		{BranchStatus{State: StateImported, Verify: VerifyFlagged, VerifyBase: VerifyNotRun}, "", ""},
		{BranchStatus{State: StateImported, Verify: VerifyFlagged, VerifyBase: "timed_out"}, "", ""},
		{BranchStatus{State: StateReviewed, Verify: VerifyFlagged, VerifyBase: "passed"}, LeftBasePassed, ""},
		{BranchStatus{State: StateLanded, Verify: VerifyPassed}, LeftLanded, ""},
		{BranchStatus{State: StatePushed}, LeftPushed, ""},
		{BranchStatus{State: StatePublished}, LeftPublished, ""},
		{imported, LeftSnapshot, "emu-wip-export"},
		{imported, LeftSnapshot, "emu-wip-worktree/side"},
		{imported, LeftSnapshot, "emu-stash/0"},
		{BranchStatus{State: StateLanded}, LeftLanded, "emu-wip-export"},
		{imported, "", "emu-detached-head"},
		{imported, "", "emu-tag/v1"},
		{imported, "", "emu-wip-exports"},
	} {
		var l Landables
		branch := cmp.Or(tc.branch, "feat")
		tc.s.Branch, tc.s.Ref, tc.s.Commit = branch, branch, "abc"
		l.Take(LandCandidate{Task: "t", Branch: branch, Commit: "abc"}, tc.s)
		switch {
		case tc.left == "" && (len(l.Candidates) != 1 || len(l.LeftOut) != 0):
			t.Errorf("%+v: candidates %+v, left out %+v; want it taken", tc.s, l.Candidates, l.LeftOut)
		case tc.left != "" && (len(l.Candidates) != 0 || len(l.LeftOut) != 1 || l.LeftOut[0].Reason != tc.left || l.LeftOut[0].Task != "t"):
			t.Errorf("%+v: candidates %+v, left out %+v; want it left out as %s", tc.s, l.Candidates, l.LeftOut, tc.left)
		}
	}
}

// The series emu land plans itself leaves out a branch that conflicts with the checked-out branch, one that conflicts
// with a branch planned before it (named, with the paths), and one that changes nothing once those land, and works the
// rest out on each other; the plan lands them. Planned again, every one is left out as landed.
func TestPrepareLandableLeavesOutWhatCannotLand(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	base := gitT(t, s.agent, "rev-parse", "a^")
	gitT(t, s.agent, "checkout", "-q", "-b", "d", base)
	if err := os.WriteFile(filepath.Join(s.agent, "a.txt"), []byte("not a's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := s.agentCommit(t, "d")
	gitT(t, s.agent, "checkout", "-q", "-b", "e", base)
	if err := os.WriteFile(filepath.Join(s.agent, "host.txt"), []byte("not the host's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := s.agentCommit(t, "e")
	gitT(t, s.host, "update-ref", "refs/agent/"+s.slug.String()+"/a2", s.tips[0])
	var ts []LandTarget
	for _, n := range []string{"a", "d", "a2", "e", "b", "c"} {
		ts = append(ts, LandTarget{Root: s.host, Parent: s.slug, Slug: s.slug, Branch: n, RepoArg: s.host})
	}
	p, left, err := PrepareLandable(ts, noScan, s.verification)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.commits(); len(got) != 3 || got[0] != s.tips[0] || got[1] != s.tips[1] || got[2] != s.tips[2] || p.Combined == "" {
		t.Fatalf("planned %q, combined %q; want a, b and c", got, p.Combined)
	}
	if len(left) != 3 {
		t.Fatalf("left out %+v; want d, a2 and e", left)
	}
	if l := left[0]; l.Branch != "d" || l.Commit != d || l.Reason != LeftConflict || strings.Join(l.Paths, " ") != "a.txt" ||
		!strings.Contains(l.Detail, "the repo's own workspace branch a ("+short12(s.tips[0])+"), planned before it in a.txt") {
		t.Errorf("d left out as %+v; want a conflict with a, in a.txt", l)
	}
	if l := left[1]; l.Branch != "a2" || l.Reason != LeftNothing {
		t.Errorf("a2 left out as %+v; want changes_nothing", l)
	}
	if l := left[2]; l.Branch != "e" || l.Commit != e || l.Reason != LeftConflict || strings.Join(l.Paths, " ") != "host.txt" ||
		!strings.Contains(l.Detail, "the checked-out branch main in host.txt") {
		t.Errorf("e left out as %+v; want a conflict with the checked-out branch, in host.txt", l)
	}
	if err := s.land(p); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, s.host, "rev-parse", "HEAD^{tree}"); got != p.Confirmation.Tree || s.has("a.txt", "b.txt", "c.txt") != "a.txt b.txt c.txt" {
		t.Errorf("tree %s, want %s; files %q", got, p.Confirmation.Tree, s.has("a.txt", "b.txt", "c.txt"))
	}
	p, left, err = PrepareLandable(ts[:1], noScan, s.verification)
	if err != nil || len(p.Steps) != 0 || len(left) != 1 || left[0].Reason != LeftLanded {
		t.Errorf("planned again: steps %+v, left out %+v, %v; want a left out as landed", p.Steps, left, err)
	}
	// An explicit series still refuses the conflict, with the refusal it always gave.
	_, err = PrepareLand(ts[3:4], noScan, s.verification)
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "conflicts with the checked-out branch") {
		t.Errorf("explicit series: err = %v; want the conflict refusal", err)
	}
}

// A branch that turns a file into a directory does not refuse the series emu land plans: it is planned with the rest.
func TestPrepareLandablePlansAFileThatBecomesADirectory(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	gitT(t, s.agent, "checkout", "-q", "-b", "d", gitT(t, s.agent, "rev-parse", "a^"))
	gitT(t, s.agent, "rm", "-q", "f.txt")
	writeFile(t, s.agent, "f.txt/inner.txt")
	d := s.agentCommit(t, "d")
	var ts []LandTarget
	for _, n := range []string{"d", "a"} {
		ts = append(ts, LandTarget{Root: s.host, Parent: s.slug, Slug: s.slug, Branch: n, RepoArg: s.host})
	}
	p, left, err := PrepareLandable(ts, noScan, s.verification)
	if err != nil || len(left) != 0 || !slices.Equal(p.commits(), []string{d, s.tips[0]}) {
		t.Fatalf("planned %q, left out %+v, %v; want d and a", p.commits(), left, err)
	}
}

// A conflict of a task's branch gets the emu task send --base that asks the task to rebase onto the branch the series
// lands into; the repo's own branch has no task to ask.
func TestConflictFixes(t *testing.T) {
	t.Parallel()
	left := []LeftOutDoc{{Task: "fix", Reason: LeftConflict}, {Reason: LeftConflict}, {Task: "x", Reason: LeftLanded}}
	ConflictFixes(left, "land/205", "/r")
	want := "emu task send fix --base land/205 --text 'rebase onto land/205 and resolve the conflicts with it' /r"
	if left[0].Fix == nil || left[0].Fix.Command != want || !left[0].Fix.OwnerStep || left[1].Fix != nil || left[2].Fix != nil {
		t.Errorf("fixes = %+v, %+v, %+v; want %s on the task's conflict alone", left[0].Fix, left[1].Fix, left[2].Fix, want)
	}
}

// The text lists in words only the branches left out that need the owner, a conflict with its fix under it, and
// counts the rest by reason; with none to list it is the count alone. Nothing to land counts every reason.
func TestLeftOutText(t *testing.T) {
	t.Parallel()
	fix := sys.NewOwnerAction("send", "emu", "task", "send", "c")
	left := []LeftOutDoc{
		{Task: "a", Branch: "x", Commit: strings.Repeat("1", 40), Reason: LeftPushed, Detail: "the checked-out branch's upstream holds it"},
		{Task: "b", Branch: "y", Commit: strings.Repeat("2", 40), Reason: LeftBasePassed, Detail: "verify flagged it and its base passed: the failure is its own"},
		{Task: "c", Branch: "z", Commit: strings.Repeat("3", 40), Reason: LeftConflict, Detail: "it conflicts with task a branch x in f.txt", Fix: &fix},
		{Task: "d", Branch: "w", Commit: strings.Repeat("4", 40), Reason: LeftUnchanged, Detail: "it is still at a commit its task was seeded with"},
		{Task: "e", Branch: "v", Commit: strings.Repeat("5", 40), Reason: LeftUnchanged, Detail: "it is still at a commit its task was seeded with"},
	}
	want := "Left out of the series:\n" +
		"  task b branch y (222222222222): verify flagged it and its base passed: the failure is its own\n" +
		"  task c branch z (333333333333): it conflicts with task a branch x in f.txt\n" +
		"    fix: emu task send c\n" +
		"Also left out: 1 pushed, 2 unchanged.\n"
	if got := LeftOutText(left); got != want {
		t.Errorf("text = %q\nwant %q", got, want)
	}
	routine := []LeftOutDoc{left[0], left[3], left[4]}
	if got := LeftOutText(routine); got != "Left out of the series: 1 pushed, 2 unchanged.\n" {
		t.Errorf("routine only: text = %q", got)
	}
	if got := NothingToLandText("/r", routine); got != "Nothing to land in /r: 1 pushed, 2 unchanged.\n" {
		t.Errorf("nothing to land: text = %q", got)
	}
	snapshot := LeftOutDoc{Branch: "emu-wip-export", Commit: strings.Repeat("6", 40), Reason: LeftSnapshot, Detail: "it is emu's snapshot"}
	landed := LeftOutDoc{Branch: "x", Reason: LeftLanded}
	if got := LeftOutText([]LeftOutDoc{landed, snapshot, landed}); got != "Left out of the series:\n"+
		"  the repo's own workspace branch emu-wip-export (666666666666): it is emu's snapshot\n"+
		"Also left out: 2 landed.\n" {
		t.Errorf("a snapshot: text = %q", got)
	}
	if got := NothingToLandText("/r", left[:2]); got != "Left out of the series:\n"+
		"  task b branch y (222222222222): verify flagged it and its base passed: the failure is its own\n"+
		"Nothing to land in /r: 1 pushed, 1 flagged (base passed).\n" {
		t.Errorf("nothing to land with a flag: text = %q", got)
	}
}

// A --new-branch name is land/ and the planned tasks' issues, ascending and once each, then the names of the tasks
// that have none; the repo's own branches alone are named by their first commit.
func TestNewBranchName(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("ab", 20)
	p := LandPlan{Steps: []LandStep{
		{Target: LandTarget{Task: "zeta", Issues: []int{210, 205}}},
		{Target: LandTarget{}, Commit: sha},
		{Target: LandTarget{Task: "fix-login"}},
		{Target: LandTarget{Task: "alpha", Issues: []int{205}}},
	}}
	if got := NewBranchName(p); got != "land/205-210-fix-login" {
		t.Errorf("name = %q", got)
	}
	if got := NewBranchName(LandPlan{Steps: p.Steps[1:2]}); got != "land/abababababab" {
		t.Errorf("own workspace alone: name = %q", got)
	}
	// Past 100 bytes the name keeps the first parts that fit and counts the rest; one part always fits.
	var many []int
	for n := 1001; n <= 1030; n++ {
		many = append(many, n)
	}
	long := LandPlan{Steps: []LandStep{{Target: LandTarget{Task: "a", Issues: many}}}}
	want := "land/1001-1002-1003-1004-1005-1006-1007-1008-1009-1010-1011-1012-1013-1014-1015-1016-and-14-more"
	if got := NewBranchName(long); got != want || len(got) > maxNewBranch {
		t.Errorf("30 issues: name = %q (%d bytes); want %q", got, len(got), want)
	}
	names := LandPlan{Steps: []LandStep{{Target: LandTarget{Task: strings.Repeat("a", 32)}}, {Target: LandTarget{Task: strings.Repeat("b", 32)}},
		{Target: LandTarget{Task: strings.Repeat("c", 32)}}}}
	if got := NewBranchName(names); got != "land/"+strings.Repeat("a", 32)+"-"+strings.Repeat("b", 32)+"-and-1-more" {
		t.Errorf("three long task names: name = %q (%d bytes)", got, len(got))
	}
}

// A series that stopped with nothing landed had its new branch removed, so its retry command makes it again; one that
// stopped later left the branch checked out.
func TestSeriesStoppedKeepsNewBranch(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	p := s.plan(t, "a", "b")
	for i := range p.Steps {
		if got := seriesStopped(p, i); strings.Contains(got, "--new-branch") {
			t.Errorf("not switched, step %d: %q", i, got)
		}
	}
	if _, err := SwitchNewBranch(&p, "land/x", s.journal); err != nil {
		t.Fatal(err)
	}
	if got := seriesStopped(p, 0); !strings.Contains(got, "emu land --new-branch --branch a --branch b ") {
		t.Errorf("first step: %q", got)
	}
	if got := seriesStopped(p, 1); !strings.Contains(got, "emu land --branch b ") || strings.Contains(got, "--new-branch") {
		t.Errorf("second step: %q", got)
	}
}

// git cannot hold a branch beside one above or below it, so either refuses the name; a branch that only shares a
// prefix of its spelling does not.
func TestCheckNewBranchFindsAClash(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ branch, named string }{
		{"land", "land"},
		{"land/x/y", "land/x/y"},
		{"landing", ""},
		{"land/xy", ""},
	} {
		f := newStateFixture(t)
		gitT(t, f.host, "branch", tc.branch)
		err := CheckNewBranch(f.host, "land/x")
		var r sys.Refusal
		switch {
		case tc.named == "" && err != nil:
			t.Errorf("branch %s: %v", tc.branch, err)
		case tc.named != "" && (!errors.As(err, &r) || !strings.Contains(r.What, "has a branch "+tc.named+",") ||
			!strings.HasSuffix(r.Try, " branch -m "+tc.named+" NEW-NAME")):
			t.Errorf("branch %s: err = %v; want a refusal naming %s", tc.branch, err, tc.named)
		}
	}
}

// The checked-out branch's upstream is fetched: behind it, emu land with no --branch refuses and names git pull
// --ff-only; level with it, or with no upstream, it goes ahead.
func TestCheckUpstream(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, false)
	if err := CheckUpstream(s.host); err != nil {
		t.Fatalf("level with the upstream: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, s.host, "clone", "-q", "-b", "main", s.remote, other)
	writeFile(t, other, "merged.txt")
	gitT(t, other, "add", "-A")
	gitT(t, other, "commit", "-qm", "a merged pull request")
	gitT(t, other, "push", "-q", "origin", "HEAD:main")
	err := CheckUpstream(s.host)
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "1 commit(s) behind its upstream origin/main") || !strings.HasSuffix(r.Try, " pull --ff-only") {
		t.Errorf("behind: err = %v; want a refusal naming git pull --ff-only", err)
	}
	// The same remote given as a path has no tracking ref, and behaves as the named one.
	gitT(t, s.host, "config", "branch.main.remote", s.remote)
	err = CheckUpstream(s.host)
	if !errors.As(err, &r) || !strings.Contains(r.What, "1 commit(s) behind its upstream "+s.remote+" main") || !strings.HasSuffix(r.Try, " pull --ff-only") {
		t.Errorf("path, behind: err = %v; want a refusal naming git pull --ff-only", err)
	}
	gitT(t, s.host, "pull", "-q", "--ff-only")
	if err := CheckUpstream(s.host); err != nil {
		t.Errorf("path, level: %v", err)
	}
	gitT(t, s.host, "config", "branch.main.merge", "refs/heads/gone")
	if err := CheckUpstream(s.host); err == nil || !strings.Contains(err.Error(), "has no branch gone; nothing planned") {
		t.Errorf("a branch the remote lacks: %v", err)
	}
	gitT(t, s.host, "config", "branch.main.merge", "refs/heads/main")
	gitT(t, s.host, "config", "branch.main.remote", "https://user:secret@localhost:1/x.git")
	if err := CheckUpstream(s.host); err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "nothing planned") {
		t.Errorf("unreachable URL: err = %v; want it refused without the password", err)
	}

	gitT(t, s.host, "branch", "--unset-upstream")
	if err := CheckUpstream(s.host); err != nil {
		t.Errorf("no upstream: %v", err)
	}
}

// --new-branch's branch is made at the checked-out commit and checked out without touching the tree; a landing that
// landed nothing puts HEAD back and removes it, and one that landed keeps it.
func TestSwitchNewBranch(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	p := f.plan(t, false)
	undo, err := SwitchNewBranch(&p, "land/x", f.journal)
	if err != nil {
		t.Fatal(err)
	}
	if h := gitT(t, f.host, "symbolic-ref", "HEAD"); h != "refs/heads/land/x" || p.Ref != h || gitT(t, f.host, "rev-parse", "HEAD") != f.head {
		t.Fatalf("HEAD %s, plan ref %s", h, p.Ref)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if h := gitT(t, f.host, "symbolic-ref", "HEAD"); h != "refs/heads/main" || CheckNewBranch(f.host, "land/x") != nil {
		t.Errorf("after undo: HEAD %s, land/x still there: %v", h, CheckNewBranch(f.host, "land/x"))
	}
	f.untouched(t)

	p = f.plan(t, false)
	if undo, err = SwitchNewBranch(&p, "land/x", f.journal); err != nil {
		t.Fatal(err)
	}
	if err := f.land(p); err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil || gitT(t, f.host, "symbolic-ref", "HEAD") != "refs/heads/land/x" || gitT(t, f.host, "rev-parse", "main") != f.head {
		t.Errorf("after a landing: undo %v; want land/x checked out with the landing and main where it was", err)
	}
	gitT(t, f.host, "switch", "-q", "main")
	again := LandPlan{Ref: "refs/heads/main", Head: f.head, Steps: p.Steps}
	if _, err := SwitchNewBranch(&again, "land/x", f.journal); err == nil || !strings.Contains(err.Error(), "cannot create branch land/x") ||
		again.Ref != "refs/heads/main" || gitT(t, f.host, "symbolic-ref", "HEAD") != "refs/heads/main" {
		t.Errorf("an existing branch: err %v, ref %s; want a refusal that leaves HEAD on main", err, again.Ref)
	}
}
