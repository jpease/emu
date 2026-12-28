package emu

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// taskLandables takes every imported branch of each of the repo's tasks as task.Host.Landable does once its own
// rules (queued or running tasks, unchanged and superseded branches, tested in internal/task) left a branch in: through
// importer.Landables.Take, with the task's issues and finished[name] as when it finished.
func taskLandables(c *config.Config, finished map[string]time.Time) TaskLandables {
	return func(root repopkg.Path) (importer.Landables, error) {
		parent, err := repopkg.SlugOf(root)
		if err != nil {
			return importer.Landables{}, err
		}
		var l importer.Landables
		for _, t := range workspace.TasksOf(c, parent) {
			bs, err := TaskBranches(c, t, importer.NewReads())
			if err != nil {
				return importer.Landables{}, err
			}
			for _, b := range bs {
				l.Take(importer.LandCandidate{Task: t.Name.String(), Slug: t.Slug, Branch: b.Ref, Commit: b.Commit, Issues: t.Issues,
					Finished: finished[t.Name.String()]}, b)
			}
		}
		return l, nil
	}
}

// bare runs emu land with args and no --branch, its tasks read by taskLandables, and returns what it printed.
func (s *seriesRepo) bare(t *testing.T, finished map[string]time.Time, args ...string) (string, error) {
	t.Helper()
	o, err := importer.ParseLand(append(args, s.host))
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(s.c, o, taskLandables(s.c, finished)) })
	return out, lerr
}

// drop deletes an imported branch: the repo's own feat (task "") or a task's.
func (s *seriesRepo) drop(t *testing.T, task, branch string) {
	t.Helper()
	slug, ok := s.slugs[task]
	if !ok {
		own, err := repopkg.SlugOf(repopkg.Path{Root: s.host})
		if err != nil {
			t.Fatal(err)
		}
		slug = own
	}
	gitT(t, s.host, "update-ref", "-d", "refs/agent/"+slug.String()+"/"+branch)
}

// at is the finish time of each task, n hours apart in the order given.
func at(names ...string) map[string]time.Time {
	m := map[string]time.Time{}
	for i, n := range names {
		m[n] = time.Date(2026, 12, 18, i, 0, 0, 0, time.UTC)
	}
	return m
}

// emu land with no --branch opens one window for three branches of two tasks, in the documented order (the task that
// finished first first, a branch built on another after it), and lands them as one series.
func TestLandBareLandsWhatIsReady(t *testing.T) {
	s := newSeriesRepo(t)
	s.drop(t, "", "feat")
	s.drop(t, "c", "c")
	gitT(t, s.agent, "checkout", "-q", "a")
	writeFile(t, s.agent, "a2.txt")
	gitT(t, s.agent, "add", "-A")
	gitT(t, s.agent, "commit", "-qm", "on a")
	gitT(t, s.host, "fetch", "-q", s.agent, "+HEAD:refs/agent/"+s.slugs["a"].String()+"/a2")
	a2 := gitT(t, s.agent, "rev-parse", "HEAD")
	want := []string{s.tips[1], s.tips[0], a2} // b finished first; a2 is built on a
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: want, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	if _, err := s.bare(t, at("b", "a")); err != nil {
		t.Fatal(err)
	}
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 3 {
		t.Fatalf("shown %+v; want one window with three commits", f.shown)
	}
	for i, l := range f.shown[0].Landings {
		if l.Commit != want[i] || l.Task != []string{"b", "a", "a"}[i] {
			t.Errorf("landing %d = %s of %s; want %s", i, l.Commit, l.Task, want[i])
		}
	}
	lands, files := s.landed(t)
	if len(lands) != 3 || files != "a.txt b.txt" || gitT(t, s.host, "ls-files", "a2.txt") != "a2.txt" {
		t.Errorf("lands %+v, files %q; want the three landed", lands, files)
	}
}

// Behind its upstream, the checked-out branch is a stale base: emu land with no --branch fetches the upstream,
// refuses naming git pull --ff-only, and opens no window; with --json it prints nothing.
func TestLandBareRefusesBehindTheUpstream(t *testing.T) {
	s := newSeriesRepo(t)
	bare, other := filepath.Join(t.TempDir(), "up.git"), filepath.Join(t.TempDir(), "other")
	gitT(t, s.host, "init", "-q", "--bare", bare)
	gitT(t, s.host, "remote", "add", "origin", bare)
	gitT(t, s.host, "push", "-q", "-u", "origin", "main")
	gitT(t, s.host, "clone", "-q", "-b", "main", bare, other)
	writeFile(t, other, "merged.txt")
	gitT(t, other, "add", "-A")
	gitT(t, other, "commit", "-qm", "a merged pull request")
	gitT(t, other, "push", "-q", "origin", "main")
	f := &fakeConfirmer{}
	useConfirmer(t, f)
	out, err := s.bare(t, at("a", "b", "c"), "--json")
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "behind its upstream origin/main") || !strings.Contains(r.Try, "pull --ff-only") ||
		len(f.shown) != 0 || out != "" {
		t.Errorf("err %v, shown %d, stdout %q; want the refusal alone", err, len(f.shown), out)
	}
}

// storeFlagged stores a failed run of "make check" for each commit of bases, whose base run exited with its value.
func storeFlagged(t *testing.T, r *landRepo, slug repopkg.Slug, key string, bases map[string]int) {
	t.Helper()
	var rs []importer.VerifyResult
	for commit, exit := range bases {
		rs = append(rs, importer.VerifyResult{Commit: commit, Command: "make check", Key: key, Ran: true, Exit: 2, Output: "make: *** [check] Error 2\n",
			Base: &importer.VerifyResult{Commit: r.head, Command: "make check", Key: key, Ran: true, Exit: exit}})
	}
	b, err := json.Marshal(rs)
	if err != nil {
		t.Fatal(err)
	}
	store := importer.VerifyStore(r.c.StateDir, slug)
	if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A flagged branch whose base failed too lands, marked in the window and still flagged; one whose base passed is
// left out with that reason.
func TestLandBareFlaggedBranches(t *testing.T) {
	r := newLandRepo(t)
	root := repopkg.Path{Root: r.host}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(t.TempDir(), "mine")
	gitT(t, r.host, "clone", "-q", r.host, agent)
	writeFile(t, agent, "mine.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "mine")
	gitT(t, r.host, "fetch", "-q", agent, "+HEAD:refs/agent/"+slug.String()+"/mine")
	mine := gitT(t, agent, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(r.c.ConfigDir, policy.PolicyFile), []byte(fmt.Sprintf("[repo.%q]\nverify = \"make check\"\n", r.host)), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(r.c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	storeFlagged(t, r, slug, verificationOf(r.c, p, r.host, slug).Key(), map[string]int{r.tip: 1, mine: 0})
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	o, err := importer.ParseLand([]string{"--json", r.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(r.c, o, nil) })
	if lerr != nil {
		t.Fatal(lerr)
	}
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 1 {
		t.Fatalf("shown %+v; want feat alone", f.shown)
	}
	if v := f.shown[0].Landings[0].Untrusted.Verify; f.shown[0].Landings[0].Commit != r.tip || v.Result != importer.VerifyFlagged || v.Base != "failed" {
		t.Errorf("window verify = %+v; want feat flagged, base fails too", v)
	}
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	if len(doc.Landed) != 1 || len(doc.LeftOut) != 1 || doc.LeftOut[0].Branch != "mine" || doc.LeftOut[0].Reason != importer.LeftBasePassed {
		t.Errorf("doc = %+v; want feat landed and mine left out as flagged with its base passing", doc)
	}
	st, err := importer.BranchStateOf(r.host, slug, nil, "feat", verificationOf(r.c, p, r.host, slug))
	if err != nil || st.State != importer.StateLanded || st.Verify != importer.VerifyFlagged {
		t.Errorf("feat after landing = %+v, %v; want landed and still flagged", st, err)
	}
}

// A branch that conflicts with one planned before it is left out with its paths and the emu task send --base that
// asks its task to rebase, and the others land; --json carries it in left_out beside what landed.
func TestLandBareLeavesOutAConflict(t *testing.T) {
	s := newSeriesRepo(t)
	s.drop(t, "", "feat")
	gitT(t, s.agent, "checkout", "-q", "c")
	if err := os.WriteFile(filepath.Join(s.agent, "a.txt"), []byte("not a's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := s.commit(t, "c")
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedPassword, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	out, err := s.bare(t, at("a", "b", "c"), "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 2 || len(doc.Landed) != 2 || doc.Landed[1].Task != "b" || len(doc.LeftOut) != 1 {
		t.Fatalf("shown %d, doc %+v; want a and b landed and c left out", len(f.shown), doc)
	}
	l := doc.LeftOut[0]
	fix := "emu task send c --base main --text 'rebase onto main and resolve the conflicts with it' " + sys.ShellQuote(s.host)
	if l.Task != "c" || l.Commit != c || l.Reason != importer.LeftConflict || strings.Join(l.Paths, " ") != "a.txt" || !l.Untrusted ||
		!strings.Contains(l.Detail, "task a branch a") || l.Fix == nil || l.Fix.Command != fix {
		t.Errorf("left out = %+v (fix %+v); want c's conflict with a in a.txt and %s", l, l.Fix, fix)
	}
	if _, files := s.landed(t); files != "a.txt b.txt" {
		t.Errorf("files %q; want a's and b's", files)
	}
}

// --new-branch lands into land/<issues> made at the checked-out commit and leaves it checked out; a landing that
// lands nothing leaves no branch; a name that exists refuses before the window; an explicit series takes it too.
func TestLandBareNewBranch(t *testing.T) {
	s := newSeriesRepo(t)
	s.drop(t, "", "feat")
	s.drop(t, "c", "c")
	parent, err := repopkg.SlugOf(repopkg.Path{Root: s.host})
	if err != nil {
		t.Fatal(err)
	}
	for n, issues := range map[string][]int{"a": {210}, "b": {205}} {
		tk, ok := workspace.FindTask(s.c, parent, mustTaskName(t, n))
		if !ok {
			t.Fatalf("no task %s", n)
		}
		if _, err := workspace.UpdateTask(s.c, tk, func(cur *workspace.Task) { cur.Issues = issues }); err != nil {
			t.Fatal(err)
		}
	}
	// Confirmed for another list, the landing lands nothing: HEAD goes back to main and the branch goes.
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:1], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	if _, err := s.bare(t, at("a", "b"), "--new-branch"); err == nil || !strings.Contains(err.Error(), "the confirmation covered") {
		t.Fatalf("err = %v; want the landing refused", err)
	}
	if h := gitT(t, s.host, "symbolic-ref", "HEAD"); h != "refs/heads/main" || gitT(t, s.host, "branch", "--list", "land/*") != "" {
		t.Fatalf("after a landing of nothing: HEAD %s, branches %q", h, gitT(t, s.host, "branch", "--list", "land/*"))
	}

	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	if _, err := s.bare(t, at("a", "b"), "--new-branch"); err != nil {
		t.Fatal(err)
	}
	if len(f.shown) != 1 || f.shown[0].Into != "land/205-210" || f.shown[0].Head != s.head {
		t.Errorf("window into %q at %s; want land/205-210 at %s", f.shown[0].Into, f.shown[0].Head, s.head)
	}
	if h := gitT(t, s.host, "symbolic-ref", "HEAD"); h != "refs/heads/land/205-210" || gitT(t, s.host, "rev-parse", "main") != s.head {
		t.Errorf("HEAD %s, main %s; want land/205-210 checked out and main where it was", h, gitT(t, s.host, "rev-parse", "main"))
	}
	if lands, files := s.landed(t); len(lands) != 2 || files != "a.txt b.txt" {
		t.Errorf("lands %+v, files %q", lands, files)
	}

	gitT(t, s.host, "switch", "-q", "main")
	f = &fakeConfirmer{ok: f.ok}
	useConfirmer(t, f)
	_, err = s.bare(t, at("a", "b"), "--new-branch")
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "already has a branch land/205-210") || len(f.shown) != 0 {
		t.Errorf("an existing branch: err %v, shown %d; want a refusal before the window", err, len(f.shown))
	}

	o, err := importer.ParseLand([]string{"--new-branch", "--task", "b", "--branch", "b", s.host})
	if err != nil {
		t.Fatal(err)
	}
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[1:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	if err := Land(s.c, o, nil); err != nil || gitT(t, s.host, "symbolic-ref", "HEAD") != "refs/heads/land/205" {
		t.Errorf("explicit series: %v, HEAD %s; want land/205", err, gitT(t, s.host, "symbolic-ref", "HEAD"))
	}
	if _, err := os.Lstat(importer.PRDraftPath(s.c.StateDir, "land/205")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a single commit landed, and a pull request draft was written: %v", err)
	}
}

// A series of two tasks recorded with issues 205 and 210 drafts the pull request body with a Closes line for each,
// and prints the git push and gh pr create of the branch it landed into, against the upstream of the branch it started
// from; a series landed into a branch with no upstream gets no --base, and --json carries the draft, marked untrusted.
// Nothing is pushed.
func TestLandSeriesDraftsThePullRequest(t *testing.T) {
	s := newSeriesRepo(t)
	bare := filepath.Join(t.TempDir(), "up.git")
	gitT(t, s.host, "init", "-q", "--bare", bare)
	gitT(t, s.host, "remote", "add", "origin", bare)
	gitT(t, s.host, "push", "-q", "-u", "origin", "main")
	parent, err := repopkg.SlugOf(repopkg.Path{Root: s.host})
	if err != nil {
		t.Fatal(err)
	}
	for n, issues := range map[string][]int{"a": {210}, "b": {205}} {
		tk, ok := workspace.FindTask(s.c, parent, mustTaskName(t, n))
		if !ok {
			t.Fatalf("no task %s", n)
		}
		if _, err := workspace.UpdateTask(s.c, tk, func(cur *workspace.Task) { cur.Issues = issues }); err != nil {
			t.Fatal(err)
		}
	}
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	o, err := importer.ParseLand([]string{"--new-branch", "--task", "a", "--branch", "a", "--task", "b", "--branch", "b", s.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(s.c, o, nil) })
	if lerr != nil {
		t.Fatal(lerr)
	}
	draft := importer.PRDraftPath(s.c.StateDir, "land/205-210")
	lines := "  git push -u origin land/205-210\n  gh pr create --base main --head land/205-210 --title 'Land #205, #210' --body-file " +
		sys.ShellQuote(draft) + "\n"
	if !strings.Contains(out, lines) {
		t.Errorf("printed:\n%s\nwant:\n%s", out, lines)
	}
	if b, err := os.ReadFile(draft); err != nil || !strings.Contains(string(b), "\nCloses #205\nCloses #210\n\n") {
		t.Errorf("draft: %v\n%s", err, b)
	}

	o, err = importer.ParseLand([]string{"--json", "--task", "c", "--branch", "c", "--branch", "feat", s.host})
	if err != nil {
		t.Fatal(err)
	}
	own := gitT(t, s.host, "rev-parse", "refs/agent/"+parent.String()+"/feat")
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{s.tips[2], own}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	out = stdoutOf(t, func() { lerr = Land(s.c, o, nil) })
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || lerr != nil {
		t.Fatalf("%v, %v\n%s", lerr, err, out)
	}
	d := doc.PRDraft
	create := "gh pr create --head land/205-210 --title 'Land c' --body-file " + sys.ShellQuote(draft)
	if d == nil || !d.Untrusted || d.Path != draft || d.Base != "" || d.PRCreate == nil || d.PRCreate.Command != create || len(d.Commits) != 2 ||
		d.Commits[1].Branch != "feat" || d.Push.Command != "git push -u origin land/205-210" || len(doc.AllowedActions) != 0 {
		t.Errorf("pr_draft = %+v; want %s", d, create)
	}
	if refs := gitT(t, bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Errorf("the remote holds %q; want main alone: nothing pushed", refs)
	}
}

// A draft that cannot be written (here a directory holds its path) does not fail a series that landed: emu warns on
// stderr with the path and the error, exits 0, and --json has pr_draft null and the warning in pr_draft_error.
func TestLandSeriesDraftFailureIsAWarning(t *testing.T) {
	s := newSeriesRepo(t)
	draft := importer.PRDraftPath(s.c.StateDir, "main")
	if err := os.MkdirAll(filepath.Join(draft, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	o, err := importer.ParseLand([]string{"--json", "--task", "a", "--branch", "a", "--task", "b", "--branch", "b", s.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	var out string
	stderr := captureStderr(t, func() { out = stdoutOf(t, func() { lerr = Land(s.c, o, nil) }) })
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || lerr != nil {
		t.Fatalf("err %v, %v; want the landing to succeed\n%s", lerr, err, out)
	}
	want := "the series landed, but its pull request draft " + draft + " was not written: "
	if len(doc.Landed) != 2 || doc.PRDraft != nil || !strings.HasPrefix(doc.PRDraftError, want) || !strings.Contains(stderr, "warning: "+want) {
		t.Errorf("landed %d, pr_draft %+v, pr_draft_error %q, stderr %q; want two landed and the warning", len(doc.Landed), doc.PRDraft,
			doc.PRDraftError, stderr)
	}
}

// An existing land/<issues> branch refuses as soon as the series is planned: the combined verify never looks up a
// backend, and no window opens.
func TestLandBareNewBranchRefusesAnExistingNameBeforeTheVerify(t *testing.T) {
	s := newSeriesRepo(t)
	s.drop(t, "", "feat")
	s.drop(t, "c", "c")
	parent, err := repopkg.SlugOf(repopkg.Path{Root: s.host})
	if err != nil {
		t.Fatal(err)
	}
	for n, issues := range map[string][]int{"a": {210}, "b": {205}} {
		tk, ok := workspace.FindTask(s.c, parent, mustTaskName(t, n))
		if !ok {
			t.Fatalf("no task %s", n)
		}
		if _, err := workspace.UpdateTask(s.c, tk, func(cur *workspace.Task) { cur.Issues = issues }); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.c.ConfigDir, policy.PolicyFile), []byte(fmt.Sprintf("[repo.%q]\nverify = \"make check\"\n", s.host)), 0o600); err != nil {
		t.Fatal(err)
	}
	gitT(t, s.host, "branch", "land/205-210")
	old := hostDrivers
	t.Cleanup(func() { hostDrivers = old })
	asked := false
	hostDrivers = func(*config.Config) driver.Registry {
		asked = true
		return driver.Registry{Pinned: func(repopkg.Path) (repopkg.Route, bool, error) {
			return repopkg.RouteLinux, false, errors.New("no backend in this test")
		}}
	}
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	_, err = s.bare(t, at("a", "b"), "--new-branch")
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "already has a branch land/205-210") || asked || len(f.shown) != 0 {
		t.Errorf("err %v, backend asked %v, shown %d; want the refusal before the combined verify and the window", err, asked, len(f.shown))
	}
	if h := gitT(t, s.host, "symbolic-ref", "HEAD"); h != "refs/heads/main" {
		t.Errorf("HEAD %s; want main", h)
	}

	// A branch land keeps git from creating any land/..., and is refused at the same point.
	gitT(t, s.host, "branch", "-D", "land/205-210")
	gitT(t, s.host, "branch", "land")
	_, err = s.bare(t, at("a", "b"), "--new-branch")
	if !errors.As(err, &r) || !strings.Contains(r.What, "has a branch land,") || asked || len(f.shown) != 0 {
		t.Errorf("err %v, backend asked %v, shown %d; want the refusal before the combined verify and the window", err, asked, len(f.shown))
	}
}

// With nothing ready, emu land with no --branch says so with a count per reason and exits 0; --json prints the
// document with nothing landed and what it left out.
func TestLandBareNothingToLand(t *testing.T) {
	r := newLandRepo(t)
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	if err := r.land(t); err != nil {
		t.Fatal(err)
	}
	f := &fakeConfirmer{}
	useConfirmer(t, f)
	for _, asJSON := range []bool{false, true} {
		args := []string{r.host}
		if asJSON {
			args = append([]string{"--json"}, args...)
		}
		o, err := importer.ParseLand(args)
		if err != nil {
			t.Fatal(err)
		}
		var lerr error
		out := stdoutOf(t, func() { lerr = Land(r.c, o, nil) })
		if lerr != nil || len(f.shown) != 0 {
			t.Fatalf("json %v: err %v, shown %d", asJSON, lerr, len(f.shown))
		}
		if !asJSON {
			if out != "Nothing to land in "+r.host+": 1 landed.\n" {
				t.Errorf("text = %q", out)
			}
			continue
		}
		var doc importer.LandDoc
		if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Landed) != 0 || len(doc.LeftOut) != 1 || doc.LeftOut[0].Reason != importer.LeftLanded {
			t.Errorf("doc = %+v, %v\n%s", doc, err, out)
		}
	}
}

// The export's snapshot of uncommitted work is imported like any branch, and emu land with no --branch leaves it out;
// naming it with --branch lands it.
func TestLandBareLeavesOutASnapshot(t *testing.T) {
	r := newLandRepo(t)
	slug, err := repopkg.SlugOf(repopkg.Path{Root: r.host})
	if err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(t.TempDir(), "wip")
	gitT(t, r.host, "clone", "-q", r.host, agent)
	writeFile(t, agent, "debug.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "WIP: uncommitted changes at export")
	gitT(t, r.host, "fetch", "-q", agent, "+HEAD:refs/agent/"+slug.String()+"/"+workspace.WipBranch)
	wip := gitT(t, agent, "rev-parse", "HEAD")
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	o, err := importer.ParseLand([]string{"--json", r.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(r.c, o, nil) })
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || lerr != nil {
		t.Fatalf("%v, %v\n%s", lerr, err, out)
	}
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 1 || f.shown[0].Landings[0].Commit != r.tip {
		t.Fatalf("shown %+v; want feat alone", f.shown)
	}
	if len(doc.LeftOut) != 1 || doc.LeftOut[0].Branch != workspace.WipBranch || doc.LeftOut[0].Reason != importer.LeftSnapshot {
		t.Errorf("left out = %+v; want the snapshot", doc.LeftOut)
	}

	o, err = importer.ParseLand([]string{"--branch", workspace.WipBranch, r.host})
	if err != nil {
		t.Fatal(err)
	}
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{wip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	if err := Land(r.c, o, nil); err != nil || gitT(t, r.host, "ls-files", "debug.txt") != "debug.txt" {
		t.Errorf("--branch %s: %v; want it landed", workspace.WipBranch, err)
	}
}

func mustTaskName(t *testing.T, s string) repopkg.TaskName {
	t.Helper()
	n, err := repopkg.ParseTaskName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// With --new-branch the conflict fix, which names the new branch as its base, is printed once that branch exists: a
// cancelled window prints no command that names it.
func TestLandBareNewBranchPrintsTheConflictFixOnceTheBranchExists(t *testing.T) {
	s := newSeriesRepo(t)
	s.drop(t, "", "feat")
	gitT(t, s.agent, "checkout", "-q", "c")
	if err := os.WriteFile(filepath.Join(s.agent, "a.txt"), []byte("not a's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.commit(t, "c")
	useConfirmer(t, &fakeConfirmer{err: sys.RefuseNoTry("the landing was not confirmed; nothing landed")})
	out, err := s.bare(t, at("a", "b", "c"), "--new-branch")
	if err == nil {
		t.Fatal("a cancelled window landed")
	}
	if !strings.Contains(out, "it conflicts with task a") || strings.Contains(out, "task send") {
		t.Errorf("a cancelled window printed:\n%s", out)
	}

	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	out, err = s.bare(t, at("a", "b", "c"), "--new-branch")
	if err != nil {
		t.Fatal(err)
	}
	fix := "fix: emu task send c --base land/a-b --text 'rebase onto land/a-b and resolve the conflicts with it' " + sys.ShellQuote(s.host)
	if before, after, found := strings.Cut(out, fix); !found || !strings.Contains(before, "Landed ") || strings.Contains(after, "task send") {
		t.Errorf("want the fix once, after the landing:\n%s", out)
	}
}

// With the repo's issues tracked elsewhere than the pull request's base, the draft names them in that tracker.
func TestLandSeriesDraftNamesTheTrackersIssues(t *testing.T) {
	s := newSeriesRepo(t)
	table := fmt.Sprintf("[repo.%q]\nissues_repo = \"owner/tracker\"\n", s.host)
	if err := os.WriteFile(filepath.Join(s.c.ConfigDir, policy.PolicyFile), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	parent, err := repopkg.SlugOf(repopkg.Path{Root: s.host})
	if err != nil {
		t.Fatal(err)
	}
	for n, issue := range map[string]int{"a": 5, "b": 7} {
		tk, ok := workspace.FindTask(s.c, parent, mustTaskName(t, n))
		if !ok {
			t.Fatalf("no task %s", n)
		}
		if _, err := workspace.UpdateTask(s.c, tk, func(cur *workspace.Task) { cur.Issues = []int{issue} }); err != nil {
			t.Fatal(err)
		}
	}
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips[:2], Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	o, err := importer.ParseLand([]string{"--new-branch", "--task", "a", "--branch", "a", "--task", "b", "--branch", "b", s.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(s.c, o, nil) })
	if lerr != nil {
		t.Fatal(lerr)
	}
	b, err := os.ReadFile(importer.PRDraftPath(s.c.StateDir, "land/5-7"))
	if err != nil || !strings.Contains(string(b), "\nCloses owner/tracker#5\nCloses owner/tracker#7\n\n") {
		t.Errorf("draft: %v\n%s", err, b)
	}
	if want := "--title 'Land owner/tracker#5, owner/tracker#7'"; !strings.Contains(out, want) {
		t.Errorf("printed:\n%s\nwant %s", out, want)
	}
}
