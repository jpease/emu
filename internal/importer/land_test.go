package importer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// landFixture is a stateFixture whose feat branch changes f.txt, adds dir/sub/new.txt and is reviewed at its tip,
// while the host made a commit of its own since the agent cloned, so a merge makes a merge commit.
type landFixture struct {
	*stateFixture
	tip, head string
	journal   string
	recorded  []LandJournal
	interrupt func(point string) error // what a landing of a plan from this fixture is interrupted by
}

// interruptible is p asking f.interrupt at each of its points, as it is set when the landing runs.
func (f *landFixture) interruptible(p LandPlan) LandPlan {
	p.interrupt = func(at string) error {
		if f.interrupt == nil {
			return nil
		}
		return f.interrupt(at)
	}
	return p
}

func newLandFixture(t *testing.T) *landFixture {
	t.Helper()
	f := &landFixture{stateFixture: newStateFixture(t)}
	if err := os.WriteFile(filepath.Join(f.agent, "f.txt"), []byte("changed by the agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.tip = f.commit(t, "dir/sub/new.txt")
	saveReviewed(f.v.Reviewed, "feat", f.tip, time.Now())
	writeFile(t, f.host, "host.txt")
	gitT(t, f.host, "add", "-A")
	gitT(t, f.host, "commit", "-qm", "host work")
	f.head = gitT(t, f.host, "rev-parse", "HEAD")
	f.journal = filepath.Join(t.TempDir(), "land", "j.json")
	return f
}

func (f *landFixture) target(apply bool) LandTarget {
	return LandTarget{Root: f.host, Parent: f.slug, Slug: f.slug, Branch: "feat", RepoArg: f.host, Apply: apply}
}

func (f *landFixture) plan(t *testing.T, apply bool) LandPlan {
	t.Helper()
	p, err := PrepareLand([]LandTarget{f.target(apply)}, noScan, f.verification)
	if err != nil {
		t.Fatal(err)
	}
	return f.interruptible(p)
}

func (f *landFixture) verification(repopkg.Slug) Verification { return f.v }

func noCheck(LandTarget) error { return nil }

func (f *landFixture) land(p LandPlan) error {
	return Land(p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, f.journal, noCheck, func(j LandJournal) {
		f.recorded = append(f.recorded, j)
	})
}

// untouched fails unless the host is exactly as before any landing: HEAD where it was, a clean index and work tree,
// none of the landing's files, and no journal.
func (f *landFixture) untouched(t *testing.T) {
	t.Helper()
	if h := gitT(t, f.host, "rev-parse", "HEAD"); h != f.head {
		t.Errorf("HEAD = %s, want %s", h, f.head)
	}
	if st := gitT(t, f.host, "status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("host tree not clean:\n%s", st)
	}
	if b, _ := os.ReadFile(filepath.Join(f.host, "f.txt")); string(b) != "f.txt\n" {
		t.Errorf("f.txt = %q", b)
	}
	if _, err := os.Lstat(filepath.Join(f.host, "dir")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the landing's directory is left: %v", err)
	}
	if exists(f.journal) {
		t.Error("the journal is left")
	}
}

func TestLandMerge(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	p := f.plan(t, false)
	if s := p.Steps[0]; len(p.Steps) != 1 || s.Commit != f.tip || p.Head != f.head || p.Ref != "refs/heads/main" || !slices.Equal(s.Paths, []string{"dir/sub/new.txt", "f.txt"}) {
		t.Fatalf("plan = %+v", p)
	}
	if err := f.land(p); err != nil {
		t.Fatal(err)
	}
	parents := strings.Fields(gitT(t, f.host, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(parents) != 3 || parents[1] != f.head || parents[2] != f.tip {
		t.Fatalf("HEAD is not a merge of the host's commit and the tip: %q", parents)
	}
	if st := gitT(t, f.host, "status", "--porcelain"); st != "" || gitT(t, f.host, "rev-parse", "HEAD^{tree}") != p.Steps[0].Tree {
		t.Errorf("after the merge: status %q", st)
	}
	if len(f.recorded) != 1 || f.recorded[0].Mode != workspace.LandMerge || f.recorded[0].Commit != f.tip ||
		f.recorded[0].Method != workspace.ConfirmedTouchID || exists(f.journal) {
		t.Errorf("record = %+v, journal left %v", f.recorded, exists(f.journal))
	}
	if s := f.state(t); s.State != StateLanded {
		t.Errorf("state after landing = %s", s.State)
	}
}

func TestLandApplyStagesTheChanges(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	p := f.plan(t, true)
	if p.Confirmation.Mode != workspace.LandApply {
		t.Fatalf("mode = %q", p.Confirmation.Mode)
	}
	if err := f.land(p); err != nil {
		t.Fatal(err)
	}
	if h := gitT(t, f.host, "rev-parse", "HEAD"); h != f.head {
		t.Errorf("apply moved HEAD to %s", h)
	}
	if got := gitT(t, f.host, "write-tree"); got != p.Steps[0].Tree {
		t.Errorf("index tree = %s, want %s", got, p.Steps[0].Tree)
	}
	if st := gitT(t, f.host, "status", "--porcelain"); st != "A  dir/sub/new.txt\nM  f.txt" {
		t.Errorf("status = %q, want both paths staged and nothing unstaged", st)
	}
	if len(f.recorded) != 1 || f.recorded[0].Mode != workspace.LandApply {
		t.Errorf("record = %+v", f.recorded)
	}
}

// A refusal before the landing changes nothing and leaves no journal.
func TestLandRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		setup      func(t *testing.T, f *landFixture)
	}{
		{"already landed", "already in the checked-out branch", func(t *testing.T, f *landFixture) {
			gitT(t, f.host, "merge", "-q", "--no-edit", f.tip)
		}},
		{"uncommitted change", "uncommitted changes", func(t *testing.T, f *landFixture) {
			if err := os.WriteFile(filepath.Join(f.host, "host.txt"), []byte("edit"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"staged change", "uncommitted changes", func(t *testing.T, f *landFixture) {
			writeFile(t, f.host, "staged.txt")
			gitT(t, f.host, "add", "staged.txt")
		}},
		{"detached HEAD", "not on a branch", func(t *testing.T, f *landFixture) {
			gitT(t, f.host, "checkout", "-q", "--detach")
		}},
		{"a file where the landing adds one", "already holds dir/sub/new.txt", func(t *testing.T, f *landFixture) {
			writeFile(t, f.host, "dir/sub/new.txt")
		}},
		{"a file where the landing needs a directory", "already holds dir/sub/new.txt", func(t *testing.T, f *landFixture) {
			writeFile(t, f.host, "dir")
		}},
		{"a conflict", "conflicts with the checked-out branch", func(t *testing.T, f *landFixture) {
			if err := os.WriteFile(filepath.Join(f.host, "f.txt"), []byte("changed by the owner\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitT(t, f.host, "commit", "-qam", "owner change")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLandFixture(t)
			tc.setup(t, f)
			head := gitT(t, f.host, "rev-parse", "HEAD")
			_, err := PrepareLand([]LandTarget{f.target(false)}, noScan, f.verification)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if h := gitT(t, f.host, "rev-parse", "HEAD"); h != head || exists(f.journal) {
				t.Errorf("a refused landing changed HEAD (%s) or left a journal", h)
			}
		})
	}
}

// What lands is what the confirmation showed: a tip that moved after it, a checked-out branch that moved, and an
// answer for another commit are refused with nothing changed.
func TestLandChecksAgainAfterTheConfirmation(t *testing.T) {
	t.Parallel()
	t.Run("the tip moved", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		f.commit(t, "later.txt")
		err := f.land(p)
		var r sys.Refusal
		if !errors.As(err, &r) || !strings.Contains(r.What, "moved to") || !strings.Contains(r.Try, "emu review --branch feat") {
			t.Fatalf("err = %v", err)
		}
		f.untouched(t)
	})
	t.Run("the checked-out branch moved", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		writeFile(t, f.host, "more.txt")
		gitT(t, f.host, "add", "-A")
		gitT(t, f.host, "commit", "-qm", "more")
		f.head = gitT(t, f.host, "rev-parse", "HEAD")
		if err := f.land(p); err == nil || !strings.Contains(err.Error(), "changed after the confirmation") {
			t.Fatalf("err = %v", err)
		}
		f.untouched(t)
	})
	t.Run("another commit confirmed", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		err := Land(p, Confirmed{Commits: []string{f.head}, Method: workspace.ConfirmedPassword, Target: TargetLocal}, f.journal, noCheck, func(LandJournal) { t.Error("recorded") })
		if err == nil || !strings.Contains(err.Error(), "the confirmation covered commit") {
			t.Fatalf("err = %v", err)
		}
		f.untouched(t)
	})
	t.Run("an unknown method", func(t *testing.T) {
		f := newLandFixture(t)
		p := f.plan(t, false)
		if err := Land(p, Confirmed{Commits: p.commits(), Method: "terminal", Target: TargetLocal}, f.journal, noCheck, func(LandJournal) { t.Error("recorded") }); err == nil {
			t.Fatal("a confirmation by an unknown method landed")
		}
		f.untouched(t)
	})
}

// The confirmation carries every list of the import report, empty or not, and a branch whose only change is an
// AGENTS.md that host policy accepts shows it there.
func TestConfirmationShowsEveryList(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "AGENTS.md")
	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	p, err := PrepareLand([]LandTarget{{Root: f.host, Parent: f.slug, Slug: f.slug, Branch: "feat", RepoArg: "."}},
		Acceptance{Paths: []string{"AGENTS.md"}, scanner: noScanner}, func(repopkg.Slug) Verification { return f.v })
	if err != nil {
		t.Fatal(err)
	}
	c := p.Confirmation.Landings[0]
	var ids []string
	for _, l := range c.Untrusted.Lists {
		ids = append(ids, l.ID)
		if l.Entries == nil {
			t.Errorf("list %s is null, not empty", l.ID)
		}
	}
	want := []string{ListHooksAndAgentConfig, ListAcceptedByPolicy, ListReviewBeforeBuild, ListHiddenCharacters, ListLargeFiles, ListCIConfig, ListClosesIssues}
	if !slices.Equal(ids, want) {
		t.Fatalf("lists %q, want %q", ids, want)
	}
	if acc := c.Untrusted.Lists[1].Entries; len(acc) != 1 || !strings.HasPrefix(acc[0], "AGENTS.md  (agent config; accept_risky_paths AGENTS.md") {
		t.Errorf("accepted by host policy = %q", acc)
	}
	if c.Untrusted.Verify.State != "not_run" || c.Untrusted.Secrets.State != "skipped" {
		t.Errorf("verify %+v, secrets %+v", c.Untrusted.Verify, c.Untrusted.Secrets)
	}
	if d := p.Confirmation; d.Format != ConfirmationFormat || d.Target != TargetLocal || d.Publish != nil || len(d.Landings) != 1 || c.Commit != tip || d.Into != "main" ||
		d.Mode != workspace.LandMerge || d.Tree != c.Tree || d.Untrusted.DiffStat != c.Untrusted.DiffStat ||
		!strings.Contains(c.Untrusted.Commit, tip) || !strings.Contains(c.Untrusted.DiffStat, "AGENTS.md") ||
		len(c.Untrusted.Commits) != 1 || !strings.HasPrefix(c.Untrusted.Commits[0], tip+" agent AGENTS.md") {
		t.Errorf("confirmation = %+v", c)
	}
}

var errKilled = errors.New("killed")

// A landing killed after any journal write, including one stopped inside git with the work tree half written, is put
// back whole by emu land --abort: HEAD, the index and every path as before, and the journal gone.
func TestLandKilledThenAborted(t *testing.T) {
	t.Parallel()
	for _, apply := range []bool{false, true} {
		for _, point := range []string{landStarted, "half-written", "mid-merge", "applied", landLanded} {
			if apply && point == "mid-merge" {
				continue
			}
			name := point
			if apply {
				name += " apply"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newLandFixture(t)
				p := f.plan(t, apply)
				killAt(t, f, point)
				if err := f.land(p); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v, want the kill", err)
				}
				if !exists(f.journal) {
					t.Fatal("no journal after the kill")
				}
				done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) { t.Error("an abort recorded a landing") })
				if err != nil || !done {
					t.Fatalf("abort = %v, %v", done, err)
				}
				f.untouched(t)
				if len(f.recorded) != 0 {
					t.Errorf("recorded %+v", f.recorded)
				}
				// A landing after the abort goes through.
				f.interrupt = nil
				if err := f.land(f.plan(t, apply)); err != nil {
					t.Fatalf("landing again: %v", err)
				}
			})
		}
	}
}

// killAt makes the landing stop at point as a kill would. half-written and mid-merge stop after the first journal
// write with the work tree as a git killed while writing it would leave it.
func killAt(t *testing.T, f *landFixture, point string) {
	t.Helper()
	f.interrupt = func(at string) error {
		switch {
		case point == "half-written" && at == landStarted:
			writeFile(t, f.host, "dir/sub/new.txt")
			if err := os.WriteFile(filepath.Join(f.host, "f.txt"), []byte("changed by the agent\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		case point == "mid-merge" && at == landStarted:
			gitT(t, f.host, "merge", "-q", "--no-commit", "--no-ff", f.tip)
		case point != at:
			return nil
		}
		return errKilled
	}
}

// A rerun after a kill finishes a landing that had completed, recording it, and undoes one that had not.
func TestLandRerunAfterKill(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	killAt(t, f, landLanded)
	if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
		t.Fatalf("err = %v", err)
	}
	var rec []LandJournal
	done, err := ResumeLand(f.journal, f.host, false, func(j LandJournal) { rec = append(rec, j) })
	if err != nil || !done || len(rec) != 1 || rec[0].Commit != f.tip || exists(f.journal) {
		t.Fatalf("rerun after a completed landing: done %v, err %v, record %+v", done, err, rec)
	}
	if s := f.state(t); s.State != StateLanded {
		t.Errorf("state = %s", s.State)
	}

	g := newLandFixture(t)
	killAt(t, g, "half-written")
	if err := g.land(g.plan(t, true)); !errors.Is(err, errKilled) {
		t.Fatalf("err = %v", err)
	}
	done, err = ResumeLand(g.journal, g.host, false, func(LandJournal) { t.Error("recorded an incomplete landing") })
	if err != nil || done {
		t.Fatalf("rerun after an incomplete landing: done %v, err %v (want undone, and the new landing to go ahead)", done, err)
	}
	g.untouched(t)
}

// A landing killed after its record was written and before its journal went is recorded once by the rerun: the
// record line carries the journal's id and the rerun finds it.
func TestLandRerunAfterRecordRecordsOnce(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	c := &config.Config{StateDir: t.TempDir()}
	note := func(j LandJournal) {
		workspace.NoteTaskLand(c, workspace.TaskAction{Root: repopkg.Path{Root: j.Root}}, j.ID, j.Branch, j.Commit, j.Mode, j.Method, j.Series)
	}
	killAt(t, f, "recorded")
	p := f.plan(t, false)
	err := Land(p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, f.journal, noCheck, note)
	if !errors.Is(err, errKilled) || !exists(f.journal) {
		t.Fatalf("err = %v, journal kept %v", err, exists(f.journal))
	}
	if done, err := ResumeLand(f.journal, f.host, false, note); err != nil || !done || exists(f.journal) {
		t.Fatalf("rerun: %v, %v", done, err)
	}
	es, err := workspace.ReadSessions(c, repopkg.Slug{})
	if err != nil || len(es) != 1 || es[0].Action != workspace.ActionLand || es[0].Commit != f.tip || es[0].LandID == "" {
		t.Fatalf("record = %+v, %v; want one land line", es, err)
	}
}

// An abort never throws away a commit made after the landing: the branch moved on, so nothing is undone.
func TestLandAbortRefusesAMovedBranch(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	killAt(t, f, landLanded)
	if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
		t.Fatalf("err = %v", err)
	}
	writeFile(t, f.host, "after.txt")
	gitT(t, f.host, "add", "-A")
	gitT(t, f.host, "commit", "-qm", "after the landing")
	after := gitT(t, f.host, "rev-parse", "HEAD")
	if _, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err == nil || !strings.Contains(err.Error(), "nothing undone") {
		t.Fatalf("err = %v", err)
	}
	if h := gitT(t, f.host, "rev-parse", "HEAD"); h != after || !exists(f.journal) {
		t.Errorf("HEAD %s, journal kept %v", h, exists(f.journal))
	}
}

// An abort removes only what the landing added: a symlink a half-written tree left where a directory belongs is not
// followed.
func TestRemoveLandedDoesNotFollowLinks(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, outside, "x.txt")
	if err := os.Symlink(outside, filepath.Join(root, "d")); err != nil {
		t.Fatal(err)
	}
	if err := removeLanded(root, "d/x.txt", map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); err != nil {
		t.Errorf("a file outside the repo was removed through a link: %v", err)
	}
}

func TestParseLand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"--branch", "feat"}, true},
		{[]string{"--branch", "feat", "--task", "fix-login", "--apply", "r"}, true},
		{[]string{"--abort"}, true},
		{[]string{"--abort", "r"}, true},
		// No --branch: emu land plans the series itself, which lands locally and merges.
		{[]string{}, true},
		{[]string{"--json", "--new-branch", "r"}, true},
		{[]string{"--import", "r"}, true},
		{[]string{"--import", "--new-branch"}, true},
		{[]string{"--import", "--branch", "feat"}, false},
		{[]string{"--import", "--push", "--branch", "feat"}, false},
		{[]string{"--import", "--apply", "--branch", "feat"}, false},
		{[]string{"--import", "--abort"}, false},
		{[]string{"--import", "--json"}, false},
		{[]string{"--push"}, false},
		{[]string{"--apply"}, false},
		{[]string{"--abort", "--new-branch"}, false},
		{[]string{"--new-branch", "--task", "a", "--branch", "x", "--branch", "y"}, true},
		{[]string{"--new-branch", "--push", "--branch", "x"}, false},
		{[]string{"--abort", "--branch", "feat"}, false},
		{[]string{"--branch", "-x"}, false},
		{[]string{"--branch", "feat", "a", "b"}, false},
		// No flag answers or skips the confirmation.
		{[]string{"--branch", "feat", "--yes"}, false},
		{[]string{"--branch", "feat", "--force"}, false},
		{[]string{"--branch", "feat", "--accept-risky"}, false},
		{[]string{"--branch", "feat", "--accept-secrets"}, false},
		{[]string{"--branch", "feat", "--no-confirm"}, false},
		// A series: each --task names the --branch after it.
		{[]string{"--task", "a", "--branch", "x", "--task", "b", "--branch", "y", "r"}, true},
		{[]string{"--branch", "x", "--branch", "y"}, true},
		{[]string{"--task", "a", "--branch", "x", "--branch", "x"}, true},
		{[]string{"--branch", "x", "--branch", "y", "--task", "a"}, false},
		{[]string{"--task", "a", "--task", "b", "--branch", "x"}, false},
		{[]string{"--task", "a", "--branch", "x", "--task", "a", "--branch", "x"}, false},
		{[]string{"--branch", "x", "--branch", "y", "--apply"}, false},
		{[]string{"--abort", "--branch", "x", "--branch", "y"}, false},
		// A --workspace names the --branch after it as a --task does, or with --import what to import.
		{[]string{"--import", "--workspace", "two"}, true},
		{[]string{"--import", "--task", "a"}, false},
		{[]string{"--workspace", "two"}, false},
		{[]string{"--workspace", "two", "--push", "--branch", "x"}, true},
		{[]string{"--workspace", "two", "--task", "a", "--branch", "x"}, false},
		{[]string{"--workspace", "two", "--branch", "x", "--branch", "x"}, true},
		{[]string{"--workspace", "two", "--branch", "x", "--workspace", "two", "--branch", "x"}, false},
		{[]string{"--workspace", "../x", "--branch", "x"}, false},
	} {
		o, err := ParseLand(tc.args)
		if (err == nil) != tc.ok {
			t.Errorf("ParseLand(%q) = %+v, %v", tc.args, o, err)
		}
	}
	for args, want := range map[string]string{
		"--branch feat --task fix-login":                     "fix-login/feat",
		"--task fix-login --branch feat":                     "fix-login/feat",
		"--task a --branch x --branch y --task b --branch z": "a/x -/y b/z",
		"--branch x --workspace two":                         "two/x",
		"--workspace two --branch x --branch y":              "two/x -/y",
	} {
		o, err := ParseLand(strings.Fields(args))
		var got []string
		for _, b := range o.Branches {
			task := "-"
			if b.Task != nil {
				task = b.Task.String()
			} else if n := b.Workspace.String(); n != "" {
				task = n
			}
			got = append(got, task+"/"+b.Branch.String())
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("ParseLand(%s) = %q, %v; want %s", args, got, err, want)
		}
	}
}

// The confirmation is the review a landing needs: a tip emu review --branch never showed still lands once confirmed,
// and the confirmation says whether the diff was shown at a terminal.
func TestLandWithoutATerminalReview(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	if !f.plan(t, false).Confirmation.Landings[0].Reviewed {
		t.Error("a tip emu review --branch showed is not marked reviewed")
	}
	saveReviewed(f.v.Reviewed, "feat", f.head, time.Now())
	p := f.plan(t, false)
	if p.Confirmation.Landings[0].Reviewed {
		t.Error("a tip emu review --branch did not show is marked reviewed")
	}
	if err := f.land(p); err != nil || len(f.recorded) != 1 {
		t.Fatalf("land = %v, record %+v", err, f.recorded)
	}
}

// A landing by --apply that the owner committed is landed, though the tip is not in the branch's history: land is not
// offered again, and a second landing is refused.
func TestLandApplyCommittedIsLanded(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	if err := f.land(f.plan(t, true)); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t); s.State == StateLanded {
		t.Fatalf("staged but not committed already counts as landed: %+v", s)
	}
	gitT(t, f.host, "commit", "-qm", "the agent's change, applied")
	if s := f.state(t); s.State != StateLanded || len(s.AllowedActions) != 0 {
		t.Errorf("after the owner's commit: %+v", s)
	}
	if _, err := PrepareLand([]LandTarget{f.target(true)}, noScan, f.verification); err == nil || !strings.Contains(err.Error(), "already in the checked-out branch") {
		t.Errorf("a second landing: %v", err)
	}
}

// seriesFixture is a landFixture whose agent has three more imported branches: a adds a.txt, b adds b.txt and an
// AGENTS.md host policy accepts, both from the agent's base, and c, built on a, adds c.txt.
type seriesFixture struct {
	*landFixture
	tips []string // a, b and c
}

// newSeriesFixture makes the series; with hostWork the host makes a commit of its own first, so the first landing is a
// merge commit rather than a fast-forward.
func newSeriesFixture(t *testing.T, hostWork bool) *seriesFixture {
	t.Helper()
	f := &landFixture{stateFixture: newStateFixture(t)}
	s := &seriesFixture{landFixture: f}
	base := gitT(t, f.agent, "rev-parse", "HEAD")
	for _, b := range []struct {
		name, from string
		files      []string
	}{{"a", base, []string{"a.txt"}}, {"b", base, []string{"b.txt", "AGENTS.md"}}, {"c", "a", []string{"c.txt"}}} {
		gitT(t, f.agent, "checkout", "-q", "-b", b.name, b.from)
		for _, file := range b.files {
			writeFile(t, f.agent, file)
		}
		s.tips = append(s.tips, s.agentCommit(t, b.name))
	}
	if hostWork {
		writeFile(t, f.host, "host.txt")
		gitT(t, f.host, "add", "-A")
		gitT(t, f.host, "commit", "-qm", "host work")
	}
	f.head = gitT(t, f.host, "rev-parse", "HEAD")
	f.journal = filepath.Join(t.TempDir(), "land", "j.json")
	return s
}

// agentCommit commits the agent's work tree on its branch name and imports it as that branch.
func (s *seriesFixture) agentCommit(t *testing.T, name string) string {
	t.Helper()
	gitT(t, s.agent, "add", "-A")
	gitT(t, s.agent, "commit", "-qm", "agent "+name)
	gitT(t, s.host, "fetch", "-q", s.agent, "+HEAD:refs/agent/"+s.slug.String()+"/"+name)
	return gitT(t, s.agent, "rev-parse", "HEAD")
}

func (s *seriesFixture) plan(t *testing.T, names ...string) LandPlan {
	t.Helper()
	var ts []LandTarget
	for _, n := range names {
		ts = append(ts, LandTarget{Root: s.host, Parent: s.slug, Slug: s.slug, Branch: n, RepoArg: s.host})
	}
	p, err := PrepareLand(ts, Acceptance{Paths: []string{"AGENTS.md"}, scanner: noScanner}, s.verification)
	if err != nil {
		t.Fatal(err)
	}
	return s.interruptible(p)
}

// has reports which of files the host's work tree holds.
func (s *seriesFixture) has(files ...string) string {
	var out []string
	for _, f := range files {
		if exists(filepath.Join(s.host, f)) {
			out = append(out, f)
		}
	}
	return strings.Join(out, " ")
}

// Three commits land in order after one confirmation that shows each one's commit, diff stat and flag lists (the
// AGENTS.md at b's, and only there), and the combined diff stat; each is recorded with the list the confirmation
// covered. The merge each later commit makes is the one worked out before the window opened, on a fast-forward too.
func TestLandSeries(t *testing.T) {
	t.Parallel()
	for _, hostWork := range []bool{true, false} {
		t.Run(fmt.Sprintf("host work %v", hostWork), func(t *testing.T) {
			s := newSeriesFixture(t, hostWork)
			p := s.plan(t, "a", "b", "c")
			c := p.Confirmation
			if len(c.Landings) != 3 || c.Format != ConfirmationFormat || c.Head != s.head {
				t.Fatalf("confirmation = %+v", c)
			}
			for i, l := range c.Landings {
				if l.Commit != s.tips[i] || !strings.Contains(l.Untrusted.Commit, s.tips[i]) || len(l.Untrusted.Commits) != 1 {
					t.Errorf("landing %d = %+v", i, l)
				}
				accepted := l.Untrusted.Lists[1].Entries
				if (i == 1) != (len(accepted) == 1 && strings.HasPrefix(accepted[0], "AGENTS.md")) {
					t.Errorf("landing %d: accepted by host policy = %q", i, accepted)
				}
			}
			if st := c.Landings[2].Untrusted.DiffStat; !strings.Contains(st, "c.txt") || strings.Contains(st, "a.txt") {
				t.Errorf("c's diff stat is not from the tree a and b leave:\n%s", st)
			}
			for _, f := range []string{"a.txt", "b.txt", "AGENTS.md", "c.txt"} {
				if !strings.Contains(c.Untrusted.DiffStat, f) {
					t.Errorf("the combined diff stat lacks %s:\n%s", f, c.Untrusted.DiffStat)
				}
			}
			if err := s.land(p); err != nil {
				t.Fatal(err)
			}
			if got := gitT(t, s.host, "rev-parse", "HEAD^{tree}"); got != c.Tree || s.has("a.txt", "b.txt", "c.txt") != "a.txt b.txt c.txt" {
				t.Errorf("tree %s, want %s; files %q", got, c.Tree, s.has("a.txt", "b.txt", "c.txt"))
			}
			if st := gitT(t, s.host, "status", "--porcelain"); st != "" || exists(s.journal) {
				t.Errorf("status %q, journal left %v", st, exists(s.journal))
			}
			if len(s.recorded) != 3 {
				t.Fatalf("recorded %+v", s.recorded)
			}
			for i, j := range s.recorded {
				if j.Commit != s.tips[i] || !slices.Equal(j.Series, s.tips) || (i > 0 && (j.Head != s.recorded[i-1].Result || j.ID == s.recorded[i-1].ID)) {
					t.Errorf("record %d = %+v", i, j)
				}
			}
		})
	}
}

// A tip that moved after the confirmation stops the series at that commit: the one before it stays landed and
// recorded with the list the confirmation covered, and the one after it is not attempted.
func TestLandSeriesStopsWhereATipMoved(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	p := s.plan(t, "a", "b", "c")
	gitT(t, s.agent, "checkout", "-q", "b")
	writeFile(t, s.agent, "later.txt")
	s.agentCommit(t, "b")
	err := s.land(p)
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "b moved to") {
		t.Fatalf("err = %v", err)
	}
	if len(s.recorded) != 1 || s.recorded[0].Commit != s.tips[0] || !slices.Equal(s.recorded[0].Series, s.tips) {
		t.Fatalf("recorded %+v, want a's landing alone", s.recorded)
	}
	if h := gitT(t, s.host, "rev-parse", "HEAD"); h != s.recorded[0].Result || s.has("a.txt", "b.txt", "later.txt", "c.txt") != "a.txt" {
		t.Errorf("HEAD %s, files %q", h, s.has("a.txt", "b.txt", "later.txt", "c.txt"))
	}
	if st := gitT(t, s.host, "status", "--porcelain"); st != "" || exists(s.journal) {
		t.Errorf("status %q, journal left %v", st, exists(s.journal))
	}
}

// A confirmation covers exactly the list it showed, in order: an answer that leaves one out, adds one, reorders them
// or names another commit lands nothing.
func TestLandSeriesCoversExactlyTheConfirmedList(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	p := s.plan(t, "a", "b", "c")
	a, b, c := s.tips[0], s.tips[1], s.tips[2]
	for _, commits := range [][]string{{a, b}, {a, b, c, s.head}, {b, a, c}, {a, s.head, c}, nil} {
		err := Land(p, Confirmed{Commits: commits, Method: workspace.ConfirmedTouchID, Target: TargetLocal}, s.journal, noCheck, func(LandJournal) { t.Error("recorded") })
		if err == nil || !strings.Contains(err.Error(), "the confirmation covered") {
			t.Errorf("confirmed %q: err = %v", commits, err)
		}
	}
	if h := gitT(t, s.host, "rev-parse", "HEAD"); h != s.head || s.has("a.txt", "b.txt", "c.txt") != "" || exists(s.journal) {
		t.Errorf("a refused confirmation changed the host: HEAD %s, files %q", h, s.has("a.txt", "b.txt", "c.txt"))
	}
}

// A commit that conflicts only with one before it in the series is refused before the window opens.
func TestLandSeriesConflict(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	gitT(t, s.agent, "checkout", "-q", "-b", "d", gitT(t, s.agent, "rev-parse", "a^"))
	if err := os.WriteFile(filepath.Join(s.agent, "a.txt"), []byte("not a's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.agentCommit(t, "d")
	ts := []LandTarget{{Root: s.host, Parent: s.slug, Slug: s.slug, Branch: "a", RepoArg: "."}, {Root: s.host, Parent: s.slug, Slug: s.slug, Branch: "d", RepoArg: "."}}
	_, err := PrepareLand(ts, noScan, s.verification)
	if err == nil || !strings.Contains(err.Error(), "conflicts with the checked-out branch") || !strings.Contains(err.Error(), "before it in the series") {
		t.Fatalf("err = %v", err)
	}
}

// A series killed while it lands its second commit leaves that one in the journal with the list: an abort undoes
// it alone, and a rerun records it once it had completed; the first stays landed, and the third needs a new emu land.
func TestLandSeriesKilledMidway(t *testing.T) {
	t.Parallel()
	killSecond := func(s *seriesFixture, point string) {
		n := 0
		s.interrupt = func(at string) error {
			if at == landStarted {
				n++
			}
			if n == 2 && at == point {
				return errKilled
			}
			return nil
		}
	}
	t.Run("aborted", func(t *testing.T) {
		s := newSeriesFixture(t, true)
		killSecond(s, "applied")
		if err := s.land(s.plan(t, "a", "b", "c")); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v", err)
		}
		j, err := readJournal(s.journal)
		if err != nil || j == nil || j.Commit != s.tips[1] || !slices.Equal(j.Series, s.tips) {
			t.Fatalf("journal = %+v, %v", j, err)
		}
		if done, err := ResumeLand(s.journal, s.host, true, func(LandJournal) { t.Error("an abort recorded a landing") }); err != nil || !done {
			t.Fatalf("abort = %v, %v", done, err)
		}
		if h := gitT(t, s.host, "rev-parse", "HEAD"); h != s.recorded[0].Result || s.has("a.txt", "b.txt", "c.txt") != "a.txt" || exists(s.journal) {
			t.Errorf("after the abort: HEAD %s, files %q", h, s.has("a.txt", "b.txt", "c.txt"))
		}
	})
	t.Run("rerun", func(t *testing.T) {
		s := newSeriesFixture(t, true)
		killSecond(s, landLanded)
		if err := s.land(s.plan(t, "a", "b", "c")); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v", err)
		}
		done, err := ResumeLand(s.journal, s.host, false, func(j LandJournal) { s.recorded = append(s.recorded, j) })
		if err != nil || !done || len(s.recorded) != 2 || s.recorded[1].Commit != s.tips[1] || !slices.Equal(s.recorded[1].Series, s.tips) {
			t.Fatalf("rerun: %v, %v, recorded %+v", done, err, s.recorded)
		}
		if s.has("a.txt", "b.txt", "c.txt") != "a.txt b.txt" {
			t.Errorf("files %q", s.has("a.txt", "b.txt", "c.txt"))
		}
	})
}

// A rerun after a kill between the merge and the check of the landed files records the landing, and says what the
// branch is now: the journal had no result yet, so it is the merge HEAD is at.
func TestLandRerunAfterMergeNamesResult(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	killAt(t, f, "applied")
	if err := f.land(f.plan(t, false)); !errors.Is(err, errKilled) {
		t.Fatalf("err = %v", err)
	}
	var rec []LandJournal
	var out bytes.Buffer
	done, _, err := ResumeLandTo(&out, f.journal, f.host, false, func(j LandJournal) { rec = append(rec, j) })
	head := gitT(t, f.host, "rev-parse", "HEAD")
	if err != nil || !done || len(rec) != 1 || rec[0].Result != head {
		t.Fatalf("done %v, err %v, record %+v, want result %s", done, err, rec, head)
	}
	if !strings.Contains(out.String(), "is now "+short12(head)+".") {
		t.Errorf("message = %q", out.String())
	}
}

// The rerun makes the byte check too: a landing whose file differs from its blob, with the same size and time so
// that git's own checks see no change, is not recorded but put back.
func TestLandRerunChecksLandedBytes(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"merge", "apply"} {
		t.Run(mode, func(t *testing.T) {
			f := newLandFixture(t)
			gitT(t, f.host, "config", "core.checkStat", "minimal")
			killAt(t, f, landLanded)
			if err := f.land(f.plan(t, mode == "apply")); !errors.Is(err, errKilled) {
				t.Fatalf("err = %v", err)
			}
			p := filepath.Join(f.host, "dir", "sub", "new.txt")
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(p)
			b[0] ^= 0x20 // same length
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, st.ModTime(), st.ModTime()); err != nil {
				t.Fatal(err)
			}
			done, err := ResumeLand(f.journal, f.host, false, func(LandJournal) { t.Error("recorded a landing whose file is not its blob") })
			if err != nil || done {
				t.Fatalf("done %v, err %v; want the landing put back", done, err)
			}
			f.untouched(t)
		})
	}
}

// landModes runs test for a landing by merge and by --apply, side by side: only a test that may run in parallel uses it.
func landModes(t *testing.T, test func(t *testing.T, apply bool)) {
	t.Helper()
	for name, apply := range map[string]bool{"merge": false, "apply": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, apply)
		})
	}
}

// atStart runs do once the landing's journal is written, after emu's checks and before git's.
func atStart(t *testing.T, f *landFixture, do func()) {
	t.Helper()
	f.interrupt = func(at string) error {
		if at == landStarted {
			do()
		}
		return nil
	}
}

func writeContent(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// kept fails unless the landing that returned err was refused with name still holding "mine" and no journal left.
func (f *landFixture) kept(t *testing.T, err error, want, name string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
	if got := readFile(t, f.host, name); got != "mine\n" {
		t.Errorf("%s = %q, want the owner's content", name, got)
	}
	if h := gitT(t, f.host, "rev-parse", "HEAD"); h != f.head || exists(f.journal) {
		t.Errorf("HEAD %s, journal left %v", h, exists(f.journal))
	}
}

// A file that appears at a path the landing adds, after the plan, refuses the landing and is kept, ignored or not.
func TestLandRefusesALateFile(t *testing.T) {
	t.Parallel()
	for name, ignored := range map[string]bool{"untracked": false, "ignored": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newLandFixture(t)
				if ignored {
					writeContent(t, f.host, ".git/info/exclude", "new.txt\n")
				}
				p := f.plan(t, apply)
				writeContent(t, f.host, "dir/sub/new.txt", "mine\n")
				f.kept(t, f.land(p), "already holds dir/sub/new.txt", "dir/sub/new.txt")
			})
		})
	}
}

// What appears between emu's check and git's is refused by git, which writes nothing: emu touches no file.
func TestLandGitRefusalTouchesNothing(t *testing.T) {
	t.Parallel()
	t.Run("a late file", func(t *testing.T) {
		landModes(t, func(t *testing.T, apply bool) {
			f := newLandFixture(t)
			p := f.plan(t, apply)
			atStart(t, f, func() { writeContent(t, f.host, "dir/sub/new.txt", "mine\n") })
			f.kept(t, f.land(p), "nothing landed", "dir/sub/new.txt")
		})
	})
	t.Run("a late file beside an unrelated edit", func(t *testing.T) {
		landModes(t, func(t *testing.T, apply bool) {
			f := newLandFixture(t)
			p := f.plan(t, apply)
			atStart(t, f, func() {
				writeContent(t, f.host, "dir/sub/new.txt", "mine\n")
				writeContent(t, f.host, "host.txt", "edited\n")
			})
			if err := f.land(p); err == nil || !strings.Contains(err.Error(), "nothing landed") {
				t.Fatalf("err = %v", err)
			}
			for name, want := range map[string]string{"dir/sub/new.txt": "mine\n", "host.txt": "edited\n"} {
				if b, err := os.ReadFile(filepath.Join(f.host, name)); err != nil || string(b) != want {
					t.Errorf("%s = %q, %v", name, b, err)
				}
			}
			if exists(f.journal) {
				t.Error("the journal is left")
			}
		})
	})
	// Only for --apply: git merge itself resets the files it changes when it gives up on a true merge.
	t.Run("a late hidden edit", func(t *testing.T) {
		f := newLandFixture(t)
		gitT(t, f.host, "update-index", "--assume-unchanged", "f.txt")
		p := f.plan(t, true)
		atStart(t, f, func() { writeContent(t, f.host, "f.txt", "mine\n") })
		f.kept(t, f.land(p), "nothing landed", "f.txt")
	})
}

var indexMarks = []string{"--assume-unchanged", "--skip-worktree"}

// A marked file that holds local edits, which git status does not report, refuses the landing before the window and
// after it; unmodified it lands.
func TestLandMarkedFile(t *testing.T) {
	t.Parallel()
	for _, mark := range indexMarks {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newLandFixture(t)
				gitT(t, f.host, "update-index", mark, "f.txt")
				p := f.plan(t, apply)
				writeContent(t, f.host, "f.txt", "mine\n")
				f.kept(t, f.land(p), "f.txt in "+f.host, "f.txt")
				_, err := PrepareLand([]LandTarget{f.target(apply)}, noScan, f.verification)
				var r sys.Refusal
				if !errors.As(err, &r) || !strings.Contains(r.What, "f.txt in ") || !strings.Contains(r.Try, "update-index --no-"+mark[2:]) {
					t.Errorf("planned over the edit: %v", err)
				}
			})
			t.Run("unmodified", func(t *testing.T) {
				t.Parallel()
				landModes(t, func(t *testing.T, apply bool) {
					f := newLandFixture(t)
					gitT(t, f.host, "update-index", mark, "f.txt")
					if err := f.land(f.plan(t, apply)); err != nil {
						t.Fatal(err)
					}
					if got := readFile(t, f.host, "f.txt"); got != "changed by the agent\n" {
						t.Errorf("f.txt = %q", got)
					}
				})
			})
		})
	}
}

// An abort after git wrote a marked file puts it back and keeps the skip-worktree mark.
func TestLandAbortRestoresAMarkedFile(t *testing.T) {
	t.Parallel()
	for _, mark := range indexMarks {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newLandFixture(t)
				gitT(t, f.host, "update-index", mark, "f.txt")
				p := f.plan(t, apply)
				killAt(t, f, "applied")
				if err := f.land(p); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v", err)
				}
				if done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err != nil || !done {
					t.Fatalf("abort = %v, %v", done, err)
				}
				f.untouched(t)
				if mark == "--skip-worktree" {
					if got := gitT(t, f.host, "ls-files", "-v", "f.txt"); got != "S f.txt" {
						t.Errorf("ls-files -v = %q", got)
					}
				}
			})
		})
	}
}

// The check of a marked file runs the host's own clean filter, so a file a filter rewrote at checkout, as git-lfs
// does, is not an edit; content the filter does not take back is.
func TestLandMarkedFileThroughHostFilter(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	writeContent(t, f.host, ".git/info/attributes", "f.txt filter=demo\n")
	gitT(t, f.host, "config", "filter.demo.clean", "sed s/^smudged$/f.txt/")
	writeContent(t, f.host, "f.txt", "smudged\n")
	gitT(t, f.host, "update-index", "--assume-unchanged", "f.txt")
	f.plan(t, false)
	writeContent(t, f.host, "f.txt", "mine\n")
	if _, err := PrepareLand([]LandTarget{f.target(false)}, noScan, f.verification); err == nil || !strings.Contains(err.Error(), "f.txt in ") {
		t.Errorf("err = %v", err)
	}
}

// Each step of a series is checked against the work tree the steps before it left.
func TestLandSeriesRefusesALateFile(t *testing.T) {
	t.Parallel()
	s := newSeriesFixture(t, true)
	p := s.plan(t, "a", "b")
	err := Land(p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, s.journal, noCheck, func(j LandJournal) {
		s.recorded = append(s.recorded, j)
		writeContent(t, s.host, "b.txt", "mine\n")
	})
	if err == nil || !strings.Contains(err.Error(), "already holds b.txt") {
		t.Fatalf("err = %v", err)
	}
	if len(s.recorded) != 1 || s.has("a.txt", "b.txt") != "a.txt b.txt" || readFile(t, s.host, "b.txt") != "mine\n" || exists(s.journal) {
		t.Errorf("recorded %+v, journal left %v", s.recorded, exists(s.journal))
	}
}

// newSparseFixture is a landFixture whose host checks out only dir/, and whose next commit edits, adds and deletes
// files under big/, outside it, and adds one under dir/.
func newSparseFixture(t *testing.T) *landFixture {
	t.Helper()
	f := newLandFixture(t)
	writeFile(t, f.agent, "big/gone.txt")
	f.tip = f.commit(t, "big/keep.txt")
	gitT(t, f.host, "merge", "-q", "--no-edit", f.tip)
	gitT(t, f.host, "sparse-checkout", "set", "--cone", "dir")
	f.head = gitT(t, f.host, "rev-parse", "HEAD")
	writeContent(t, f.agent, "big/keep.txt", "changed\n")
	writeFile(t, f.agent, "big/added.txt")
	if err := os.Remove(filepath.Join(f.agent, "big", "gone.txt")); err != nil {
		t.Fatal(err)
	}
	f.tip = f.commit(t, "dir/in.txt")
	return f
}

// A commit that changes files outside the sparse checkout lands without bringing them into the work tree.
func TestLandSparseCheckout(t *testing.T) {
	t.Parallel()
	landModes(t, func(t *testing.T, apply bool) {
		f := newSparseFixture(t)
		if err := f.land(f.plan(t, apply)); err != nil {
			t.Fatal(err)
		}
		if exists(filepath.Join(f.host, "big")) || readFile(t, f.host, "dir/in.txt") != "dir/in.txt\n" || exists(f.journal) {
			t.Errorf("big %v, journal %v", exists(filepath.Join(f.host, "big")), exists(f.journal))
		}
		if st := gitT(t, f.host, "status", "--porcelain"); !apply && st != "" {
			t.Errorf("status:\n%s", st)
		}
	})
}

// A landing killed in a sparse checkout is put back with the checkout as it was.
func TestLandSparseCheckoutAborted(t *testing.T) {
	t.Parallel()
	for _, point := range []string{landStarted, "applied"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newSparseFixture(t)
				marks := gitT(t, f.host, "ls-files", "-v")
				p := f.plan(t, apply)
				killAt(t, f, point)
				if err := f.land(p); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v", err)
				}
				if done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err != nil || !done {
					t.Fatalf("abort = %v, %v", done, err)
				}
				if st := gitT(t, f.host, "status", "--porcelain"); st != "" || exists(f.journal) {
					t.Errorf("status %q, journal left %v", st, exists(f.journal))
				}
				if exists(filepath.Join(f.host, "big")) || exists(filepath.Join(f.host, "dir", "in.txt")) {
					t.Error("files the landing brings are left")
				}
				if got := gitT(t, f.host, "ls-files", "-v"); got != marks {
					t.Errorf("ls-files -v = %q, want %q", got, marks)
				}
			})
		})
	}
}

// shape is a commit that changes what kind of thing is at a path: change makes it in the agent's tree, and gone and
// added are what it does to the files listed in the work tree.
type shape struct {
	name        string
	caseOnly    bool // needs a case-insensitive volume to prove anything
	change      func(t *testing.T, agent string)
	gone, added string
}

func gitRename(t *testing.T, dir, from, to string) {
	t.Helper()
	gitT(t, dir, "mv", from, "renaming")
	gitT(t, dir, "mv", "renaming", to)
}

var shapes = []shape{
	{name: "file to directory", gone: "f.txt", added: "f.txt/inner.txt", change: func(t *testing.T, agent string) {
		gitT(t, agent, "rm", "-q", "f.txt")
		writeFile(t, agent, "f.txt/inner.txt")
	}},
	{name: "symlink to directory", gone: "link", added: "link/a.txt", change: func(t *testing.T, agent string) {
		gitT(t, agent, "rm", "-q", "link")
		writeFile(t, agent, "link/a.txt")
	}},
	{name: "directory to file", gone: "d/x.txt", added: "d", change: func(t *testing.T, agent string) {
		gitT(t, agent, "rm", "-qr", "d")
		writeFile(t, agent, "d")
	}},
	{name: "case of a file", caseOnly: true, gone: "f.txt", added: "F.txt", change: func(t *testing.T, agent string) {
		gitRename(t, agent, "f.txt", "F.txt")
	}},
	{name: "case of a directory", caseOnly: true, gone: "d/x.txt", added: "D/x.txt", change: func(t *testing.T, agent string) {
		gitRename(t, agent, "d", "D")
	}},
}

// foldsCase reports whether the volume the tests run on ignores letter case.
func foldsCase(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "a")
	return exists(filepath.Join(dir, "A"))
}

// newShapeFixture is a landFixture whose host also tracks d/x.txt and the symlink link to d, with s as the next commit.
func newShapeFixture(t *testing.T, s shape) *landFixture {
	t.Helper()
	if s.caseOnly && !foldsCase(t) {
		t.Skip("case-sensitive volume")
	}
	f := newLandFixture(t)
	writeFile(t, f.agent, "d/x.txt")
	if err := os.Symlink("d", filepath.Join(f.agent, "link")); err != nil {
		t.Fatal(err)
	}
	f.tip = f.commit(t, "base.txt")
	gitT(t, f.host, "merge", "-q", "--no-edit", f.tip)
	f.head = gitT(t, f.host, "rev-parse", "HEAD")
	s.change(t, f.agent)
	f.tip = f.commit(t, "more.txt")
	return f
}

// listing is every file and symlink of the work tree at root, by its name on disk.
func listing(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Name() == ".git":
			return filepath.SkipDir
		case !d.IsDir():
			rel, err := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestLandChangesAPathsShape(t *testing.T) {
	t.Parallel()
	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newShapeFixture(t, s)
				want := slices.DeleteFunc(listing(t, f.host), func(p string) bool { return p == s.gone })
				want = append(want, s.added, "more.txt")
				slices.Sort(want)
				if err := f.land(f.plan(t, apply)); err != nil {
					t.Fatal(err)
				}
				if got := listing(t, f.host); !slices.Equal(got, want) {
					t.Errorf("work tree = %q, want %q", got, want)
				}
			})
		})
	}
}

func TestLandChangedShapeAborted(t *testing.T) {
	t.Parallel()
	for _, s := range shapes {
		for _, point := range []string{landStarted, "applied"} {
			t.Run(s.name+" "+point, func(t *testing.T) {
				t.Parallel()
				landModes(t, func(t *testing.T, apply bool) {
					f := newShapeFixture(t, s)
					before := listing(t, f.host)
					p := f.plan(t, apply)
					killAt(t, f, point)
					if err := f.land(p); !errors.Is(err, errKilled) {
						t.Fatalf("err = %v", err)
					}
					if done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {}); err != nil || !done {
						t.Fatalf("abort = %v, %v", done, err)
					}
					if got := listing(t, f.host); !slices.Equal(got, before) {
						t.Errorf("work tree = %q, want %q", got, before)
					}
					if st := gitT(t, f.host, "status", "--porcelain"); st != "" || exists(f.journal) {
						t.Errorf("status %q, journal left %v", st, exists(f.journal))
					}
				})
			})
		}
	}
}

// A directory the landing replaces with a file still refuses while it holds a file git does not track.
func TestLandRefusesAReplacedDirectoryWithUntrackedFiles(t *testing.T) {
	t.Parallel()
	for name, ignored := range map[string]bool{"untracked": false, "ignored": true} {
		t.Run(name, func(t *testing.T) {
			landModes(t, func(t *testing.T, apply bool) {
				f := newShapeFixture(t, shapes[2])
				if ignored {
					writeContent(t, f.host, ".git/info/exclude", "mine.txt\n")
				}
				writeContent(t, f.host, "d/mine.txt", "mine\n")
				_, err := PrepareLand([]LandTarget{f.target(apply)}, noScan, f.verification)
				f.kept(t, err, "already holds d,", "d/mine.txt")
			})
		})
	}
}

// submoduleSeries is a series fixture whose host has the submodule lib checked out at its first commit, and whose
// imported branch bump moves lib's pointer to its second. one is that first commit, two the second.
func submoduleSeries(t *testing.T) (s *seriesFixture, one, two string) {
	t.Helper()
	s = newSeriesFixture(t, true)
	lib := t.TempDir()
	gitT(t, lib, "init", "-q", "-b", "main")
	gitT(t, lib, "commit", "-q", "--allow-empty", "-m", "one")
	one = gitT(t, lib, "rev-parse", "HEAD")
	gitT(t, lib, "commit", "-q", "--allow-empty", "-m", "two")
	two = gitT(t, lib, "rev-parse", "HEAD")
	gitT(t, s.host, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	gitT(t, filepath.Join(s.host, "lib"), "checkout", "-q", one)
	gitT(t, s.host, "add", "-A")
	gitT(t, s.host, "commit", "-qm", "submodule at one")
	s.head = gitT(t, s.host, "rev-parse", "HEAD")
	gitT(t, s.agent, "fetch", "-q", s.host, "main")
	gitT(t, s.agent, "checkout", "-q", "-b", "bump", "FETCH_HEAD")
	gitT(t, s.agent, "update-index", "--cacheinfo", "160000,"+two+",lib")
	gitT(t, s.agent, "commit", "-qm", "submodule to two")
	gitT(t, s.host, "fetch", "-q", s.agent, "+HEAD:refs/agent/"+s.slug.String()+"/bump")
	return s, one, two
}

// killAtApplied makes the landing stop, as a kill would, once git applied its nth commit.
func killAtApplied(t *testing.T, f *landFixture, n int) {
	t.Helper()
	seen := 0
	f.interrupt = func(at string) error {
		if at != "applied" {
			return nil
		}
		if seen++; seen == n {
			return errKilled
		}
		return nil
	}
}

// A commit that moves a checked-out submodule leaves its checkout behind, and emu neither takes that for the owner's
// change between commits, at an undo or at a rerun, nor moves the checkout.
func TestLandMovesASubmodulePointer(t *testing.T) {
	t.Parallel()
	checkout := func(t *testing.T, s *seriesFixture, one string) {
		t.Helper()
		if got := gitT(t, filepath.Join(s.host, "lib"), "rev-parse", "HEAD"); got != one {
			t.Errorf("lib is at %s, want %s: emu moved a submodule's checkout", got, one)
		}
	}
	t.Run("series", func(t *testing.T) {
		t.Parallel()
		s, one, _ := submoduleSeries(t)
		if err := s.land(s.plan(t, "bump", "a")); err != nil || len(s.recorded) != 2 {
			t.Fatalf("err %v, recorded %d", err, len(s.recorded))
		}
		checkout(t, s, one)
	})
	t.Run("modified before planning", func(t *testing.T) {
		t.Parallel()
		s, _, two := submoduleSeries(t)
		gitT(t, filepath.Join(s.host, "lib"), "checkout", "-q", two)
		ts := []LandTarget{{Root: s.host, Parent: s.slug, Slug: s.slug, Branch: "a", RepoArg: s.host}}
		if _, err := PrepareLand(ts, noScan, s.verification); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
			t.Errorf("err = %v, want the uncommitted change refused", err)
		}
	})
	t.Run("another file changed between commits", func(t *testing.T) {
		t.Parallel()
		s, _, _ := submoduleSeries(t)
		p := s.plan(t, "bump", "a")
		recorded := 0
		err := Land(p, Confirmed{Commits: p.commits(), Method: workspace.ConfirmedTouchID, Target: TargetLocal}, s.journal, noCheck, func(LandJournal) {
			recorded++
			writeContent(t, s.host, "f.txt", "the owner's\n")
		})
		if err == nil || !strings.Contains(err.Error(), "uncommitted changes") || recorded != 1 {
			t.Errorf("err = %v, recorded %d; want the series stopped at a", err, recorded)
		}
	})
	t.Run("killed and recorded", func(t *testing.T) {
		t.Parallel()
		s, one, _ := submoduleSeries(t)
		killAtApplied(t, s.landFixture, 2)
		if err := s.land(s.plan(t, "bump", "a")); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		done, err := ResumeLand(s.journal, s.host, false, func(j LandJournal) { s.recorded = append(s.recorded, j) })
		if err != nil || !done || len(s.recorded) != 2 || exists(s.journal) || !exists(filepath.Join(s.host, "a.txt")) {
			t.Fatalf("rerun: done %v, err %v, recorded %d", done, err, len(s.recorded))
		}
		checkout(t, s, one)
	})
	t.Run("killed and aborted", func(t *testing.T) {
		t.Parallel()
		s, one, _ := submoduleSeries(t)
		killAtApplied(t, s.landFixture, 2)
		if err := s.land(s.plan(t, "bump", "a")); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		if done, err := ResumeLand(s.journal, s.host, true, func(LandJournal) { t.Error("an abort recorded a landing") }); err != nil || !done {
			t.Fatalf("abort = %v, %v", done, err)
		}
		if h := gitT(t, s.host, "rev-parse", "HEAD"); h != s.recorded[0].Result || exists(s.journal) || exists(filepath.Join(s.host, "a.txt")) {
			t.Errorf("after the abort: HEAD %s, journal left %v", h, exists(s.journal))
		}
		checkout(t, s, one)
	})
	t.Run("single landing killed", func(t *testing.T) {
		t.Parallel()
		s, one, _ := submoduleSeries(t)
		killAtApplied(t, s.landFixture, 1)
		if err := s.land(s.plan(t, "bump")); !errors.Is(err, errKilled) {
			t.Fatalf("err = %v, want the kill", err)
		}
		done, err := ResumeLand(s.journal, s.host, false, func(j LandJournal) { s.recorded = append(s.recorded, j) })
		if err != nil || !done || len(s.recorded) != 1 || exists(s.journal) {
			t.Fatalf("rerun: done %v, err %v, recorded %d", done, err, len(s.recorded))
		}
		checkout(t, s, one)
	})
}

func TestLandShowsAnIgnoredSubmodule(t *testing.T) {
	t.Parallel()
	for _, ig := range submoduleIgnores {
		t.Run(ig.name, func(t *testing.T) {
			t.Parallel()
			f := newLandFixture(t)
			// bump commits lib, with file when it is named, in the agent's clone and imports the branch.
			bump := func(digit, file string) {
				if file != "" {
					writeFile(t, f.agent, file)
					gitT(t, f.agent, "add", file)
				}
				bumpSubmodule(t, f.agent, digit)
				gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+f.slug.String()+"/feat")
			}
			writeFile(t, f.agent, ".gitmodules")
			if err := os.WriteFile(filepath.Join(f.agent, ".gitmodules"),
				[]byte("[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n"+ig.gitmodules), 0o644); err != nil {
				t.Fatal(err)
			}
			gitT(t, f.agent, "add", ".gitmodules")
			bump("1", "")
			gitT(t, f.host, "merge", "-q", "--no-edit", "refs/agent/"+f.slug.String()+"/feat")
			if ig.config != "" {
				gitT(t, f.host, "config", ig.config, "all")
			}

			bump("2", "other.txt")
			p := f.plan(t, false)
			if !slices.Contains(p.Steps[0].Paths, "lib") || !strings.Contains(p.Confirmation.Untrusted.DiffStat, "lib") {
				t.Errorf("paths %q, stat %q: the submodule change is hidden", p.Steps[0].Paths, p.Confirmation.Untrusted.DiffStat)
			}
			i := slices.IndexFunc(p.Confirmation.Landings[0].Untrusted.Lists, func(l ConfirmList) bool { return l.ID == ListReviewBeforeBuild })
			if i < 0 || !slices.Contains(p.Confirmation.Landings[0].Untrusted.Lists[i].Entries, "lib  (submodule)") {
				t.Errorf("lists = %+v, want lib  (submodule)", p.Confirmation.Landings[0].Untrusted.Lists)
			}
			if err := f.land(p); err != nil {
				t.Fatal(err)
			}

			bump("3", "") // only the pointer changes
			if err := f.land(f.plan(t, false)); err != nil {
				t.Fatal(err)
			}
			if got := gitT(t, f.host, "ls-tree", "HEAD", "lib"); !strings.Contains(got, strings.Repeat("3", 40)) {
				t.Errorf("lib = %q, want the pointer landed", got)
			}
		})
	}
}

// otherChanges makes changes outside the landing: an edit of a tracked file, and a staged new file.
func otherChanges(t *testing.T, f *landFixture) {
	t.Helper()
	writeContent(t, f.host, "host.txt", "mine\n")
	writeContent(t, f.host, "staged.txt", "mine\n")
	gitT(t, f.host, "add", "staged.txt")
}

// otherKept fails unless otherChanges is all the host still holds, the edit unstaged and the new file staged.
func otherKept(t *testing.T, f *landFixture) {
	t.Helper()
	if st := gitT(t, f.host, "status", "--porcelain", "--untracked-files=all"); st != "M host.txt\nA  staged.txt" {
		t.Errorf("status = %q, want the owner's edit and staged file", st)
	}
	if got := readFile(t, f.host, "host.txt"); got != "mine\n" {
		t.Errorf("host.txt = %q", got)
	}
}

// A rerun records a completed landing whatever the owner changed outside its paths since.
func TestLandRerunIgnoresOtherChanges(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"applied", landLanded} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newLandFixture(t)
				killAt(t, f, point)
				if err := f.land(f.plan(t, apply)); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v, want the kill", err)
				}
				writeContent(t, f.host, "host.txt", "mine\n")
				writeContent(t, f.host, "other.txt", "mine\n")
				gitT(t, f.host, "add", "other.txt")
				var rec []LandJournal
				done, err := ResumeLand(f.journal, f.host, false, func(j LandJournal) { rec = append(rec, j) })
				if err != nil || !done || len(rec) != 1 || exists(f.journal) {
					t.Fatalf("rerun: done %v, err %v, record %+v, journal left %v", done, err, rec, exists(f.journal))
				}
				if got := readFile(t, f.host, "host.txt") + readFile(t, f.host, "other.txt"); got != "mine\nmine\n" {
					t.Errorf("the owner's changes = %q", got)
				}
				if st := gitT(t, f.host, "diff", "--cached", "--name-only"); !strings.Contains(st, "other.txt") {
					t.Errorf("staged = %q, want other.txt still staged", st)
				}
			})
		})
	}
}

// An undo restores the landing's paths alone: other edits and staged changes stay.
func TestLandUndoKeepsOtherChanges(t *testing.T) {
	t.Parallel()
	for _, point := range []string{landStarted, "half-written", "mid-merge", "applied", landLanded} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				if apply && point == "mid-merge" {
					return
				}
				f := newLandFixture(t)
				killAt(t, f, point)
				if err := f.land(f.plan(t, apply)); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v, want the kill", err)
				}
				otherChanges(t, f)
				done, err := ResumeLand(f.journal, f.host, true, func(LandJournal) { t.Error("an abort recorded a landing") })
				if err != nil || !done || exists(f.journal) {
					t.Fatalf("abort = %v, %v, journal left %v", done, err, exists(f.journal))
				}
				if h := gitT(t, f.host, "rev-parse", "HEAD"); h != f.head {
					t.Errorf("HEAD = %s, want %s", h, f.head)
				}
				otherKept(t, f)
			})
		})
	}
}

// An undo that would have to delete the owner's file to write a landed path back refuses and changes nothing.
func TestLandUndoKeepsAFileInTheWay(t *testing.T) {
	t.Parallel()
	for name, staged := range map[string]bool{"untracked": false, "staged": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			landModes(t, func(t *testing.T, apply bool) {
				f := newLandFixture(t)
				killAt(t, f, "applied")
				if err := f.land(f.plan(t, apply)); !errors.Is(err, errKilled) {
					t.Fatalf("err = %v, want the kill", err)
				}
				head := gitT(t, f.host, "rev-parse", "HEAD")
				if err := os.Remove(filepath.Join(f.host, "f.txt")); err != nil {
					t.Fatal(err)
				}
				writeContent(t, f.host, "f.txt/mine", "mine\n")
				if staged {
					gitT(t, f.host, "add", "-A", "f.txt")
				}
				_, err := ResumeLand(f.journal, f.host, true, func(LandJournal) {})
				if err == nil || !strings.Contains(err.Error(), "f.txt/mine") {
					t.Fatalf("err = %v, want a refusal naming f.txt/mine", err)
				}
				if got := readFile(t, f.host, "f.txt/mine"); got != "mine\n" {
					t.Errorf("f.txt/mine = %q", got)
				}
				if h := gitT(t, f.host, "rev-parse", "HEAD"); h != head || !exists(f.journal) {
					t.Errorf("HEAD %s, want %s; journal kept %v", h, head, exists(f.journal))
				}
			})
		})
	}
}

// The retry after a refused --apply landing stages again rather than merging.
func TestLandApplyRetryKeepsApply(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	p := f.plan(t, true)
	writeFile(t, f.host, "meanwhile.txt")
	gitT(t, f.host, "add", "-A")
	gitT(t, f.host, "commit", "-qm", "while the window was open")
	want := "emu land --apply --branch feat " + sys.ShellQuote(f.host)
	if err := f.land(p); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want the try line %q", err, want)
	}
}
