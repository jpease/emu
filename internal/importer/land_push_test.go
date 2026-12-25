package importer

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// --push takes a single --branch and nothing that changes the host tree; --abort takes nothing else; a session-chosen
// branch name that git would read as an option or a refspec never gets past the parser.
func TestParseLandPush(t *testing.T) {
	t.Parallel()
	o, err := ParseLand([]string{"--push", "--task", "fix", "--branch", "feat", "/r"})
	if err != nil || !o.Push || o.RepoArg != "/r" || len(o.Branches) != 1 || o.Branches[0].Task == nil || o.Branches[0].Task.String() != "fix" {
		t.Fatalf("ParseLand = %+v, %v", o, err)
	}
	for _, args := range [][]string{
		{"--push", "--apply", "--branch", "feat"},
		{"--push", "--branch", "a", "--branch", "b"},
		{"--push", "--abort"},
		{"--push", "--branch", "-f"},
		{"--push", "--branch", "x:refs/heads/main"},
	} {
		var u sys.UsageError
		if _, err := ParseLand(args); !errors.As(err, &u) {
			t.Errorf("ParseLand(%q) = %v; want a usage error", args, err)
		}
	}
}

// The compare URL is built from checked values, each path segment percent-encoded, and the branch emu pushes to names
// the task, or land for the repo's own workspace, and the commit's first 12 hex digits.
func TestCompareURLAndPushHead(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("ab", 20)
	if got := PushHead("fix-login", sha); got != "emu/fix-login/abababababab" {
		t.Errorf("PushHead = %q", got)
	}
	if got := PushHead("", sha); got != "emu/land/abababababab" {
		t.Errorf("PushHead of the repo's own = %q", got)
	}
	got := CompareURL("github.example.com", ghctx.Repo{Owner: "o", Name: "n.js"}, "release/1 x#y", "emu/land/abababababab")
	if want := "https://github.example.com/o/n.js/compare/release/1%20x%23y...emu/land/abababababab?expand=1"; got != want {
		t.Errorf("CompareURL = %q; want %q", got, want)
	}
}

// pushTarget is the feat branch of f's own workspace, whose remote base is refs/remotes/origin/main.
func pushTarget(f *stateFixture) LandTarget {
	return LandTarget{Root: f.host, Parent: f.slug, Slug: f.slug, Branch: "feat", RepoArg: f.host}
}

// R is what the push adds to the base, and it must be S: a commit any host ref outside refs/agent/ reaches (a branch,
// a tag) refuses, naming it; a tip the base already holds refuses as nothing to push. The tracking ref an earlier push
// left for an emu/ branch of the push's remote is not the owner's.
func TestPushRangeOnlyTheSessionsCommits(t *testing.T) {
	t.Parallel()
	const track = "refs/remotes/origin/main"
	t.Run("session only", func(t *testing.T) {
		f := newStateFixture(t)
		first := f.commit(t, "a.txt")
		tip := f.commit(t, "b.txt")
		r, err := pushRange(pushTarget(f), "origin", tip, track)
		if err != nil || !slices.Equal(r, []string{tip, first}) {
			t.Errorf("R = %v, %v; want %s %s", r, err, tip, first)
		}
	})
	t.Run("an earlier push's tracking ref", func(t *testing.T) {
		f := newStateFixture(t)
		first := f.commit(t, "a.txt")
		gitT(t, f.host, "update-ref", "refs/remotes/origin/emu/land/"+short12(first), first)
		tip := f.commit(t, "b.txt")
		r, err := pushRange(pushTarget(f), "origin", tip, track)
		if err != nil || !slices.Equal(r, []string{tip, first}) {
			t.Errorf("R = %v, %v; want %s %s", r, err, tip, first)
		}
	})
	for _, holder := range []string{"branch", "tag", "another remote-tracking ref", "another remote's emu branch"} {
		t.Run("owner commit on a "+holder, func(t *testing.T) {
			f := newStateFixture(t)
			owner := f.commit(t, "a.txt")
			switch holder {
			case "branch":
				gitT(t, f.host, "branch", "keep", owner)
			case "tag":
				gitT(t, f.host, "tag", "keep", owner)
			case "another remote-tracking ref":
				gitT(t, f.host, "update-ref", "refs/remotes/fork/keep", owner)
			default:
				gitT(t, f.host, "update-ref", "refs/remotes/fork/emu/land/"+short12(owner), owner)
			}
			tip := f.commit(t, "b.txt")
			_, err := pushRange(pushTarget(f), "origin", tip, track)
			var r sys.Refusal
			if !errors.As(err, &r) || !strings.Contains(r.What, "lacks commit "+short12(owner)+"\n") || !strings.Contains(r.Try, "emu land --branch feat") {
				t.Errorf("err = %v; want a refusal naming %s alone and the local landing", err, short12(owner))
			}
		})
	}
	t.Run("already in the base", func(t *testing.T) {
		f := newStateFixture(t)
		tip := f.commit(t, "a.txt")
		gitT(t, f.host, "update-ref", track, tip)
		if _, err := pushRange(pushTarget(f), "origin", tip, track); err == nil || !strings.Contains(err.Error(), "nothing to push") {
			t.Errorf("err = %v", err)
		}
	})
}

// A root commit's files count under a host's log.showRoot=false: here a workflow an unrelated history added and its merge removed.
func TestPushCIChangesReadsRootCommits(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	gitT(t, f.host, "config", "log.showRoot", "false")
	gitT(t, f.host, "update-ref", "refs/remotes/origin/main", "HEAD")
	work := gitT(t, f.agent, "branch", "--show-current")
	gitT(t, f.agent, "checkout", "-q", "--orphan", "side")
	gitT(t, f.agent, "rm", "-rqf", ".")
	commitFile(t, f.agent, ".github/workflows/x.yml", "on: push\n")
	gitT(t, f.agent, "checkout", "-q", work)
	gitT(t, f.agent, "merge", "-q", "--no-commit", "--allow-unrelated-histories", "side")
	gitT(t, f.agent, "rm", "-qf", ".github/workflows/x.yml") // in the merge, so only the root commit's own diff names it
	gitT(t, f.agent, "commit", "-qm", "merge")
	gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+f.slug.String()+"/feat")
	ci, err := pushCIChanges(pushTarget(f), gitT(t, f.agent, "rev-parse", "HEAD"), "refs/remotes/origin/main", "refs/remotes/origin/main", nil, true)
	if want := []string{".github/workflows/x.yml  (CI configuration)"}; err != nil || !slices.Equal(ci, want) {
		t.Errorf("pushCIChanges = %q, %v; want %q", ci, err, want)
	}
}

// A path is CI configuration under .github/workflows, .github/actions or a ci_paths entry, not beside them.
func TestIsCIConfig(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		".github/workflows/ci.yml": true, ".github/actions/setup/action.yml": true, ".github/workflows": true, ".gitlab-ci.yml": true,
		"ci/jobs/a.yml": true, ".github/CODEOWNERS": false, ".github/workflows-old/x": false, "src/.github/workflows/x": false, "ci2/x": false,
		// Spellings macOS opens as the same file.
		".GitHub/Workflows/ci.yml": true, ".github/work\ufb02ows/ci.yml": true, "CI/a.yml": true,
	} {
		if got := isCIConfig(p, []string{".gitlab-ci.yml", "ci"}); got != want {
			t.Errorf("isCIConfig(%q) = %v; want %v", p, got, want)
		}
	}
	if got := ciEntries([]string{"a.go", ".github/workflows/ci.yml", ".github/workflows/ci.yml"}, nil); !slices.Equal(got, []string{".github/workflows/ci.yml  (CI configuration)"}) {
		t.Errorf("ciEntries = %q", got)
	}
}

// Closing keywords are found as GitHub reads them, with the reference, the keyword and the commit, once each; a
// reference after another word is not one.
func TestClosingRefs(t *testing.T) {
	t.Parallel()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	log := a + "\x00fix login\n\nFixes #12, closes: owner/app#3\nresolved https://github.com/o/n/issues/9\n\x00\n" +
		b + "\x00see #4; fixes #12\nfixes #12\nprefix#5 Close #6\x00\n"
	want := []string{
		"#12  (Fixes, commit aaaaaaaaaaaa)", "owner/app#3  (closes, commit aaaaaaaaaaaa)", "https://github.com/o/n/issues/9  (resolved, commit aaaaaaaaaaaa)",
		"#12  (fixes, commit bbbbbbbbbbbb)", "#6  (Close, commit bbbbbbbbbbbb)",
	}
	if got := closingRefs(log); !slices.Equal(got, want) {
		t.Errorf("closingRefs =\n%q\nwant\n%q", got, want)
	}
}

// A push's journal is read back only when every field a push writes holds: the publish block's remote, repository,
// host, URL, base and branch, which must name the commit; a local landing's journal carries no publish block.
func TestPushJournalValidation(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("c", 40)
	good := func() LandJournal {
		return LandJournal{ID: "x", Root: "/r", Ref: "refs/heads/main", Head: sha, Commit: sha, Tree: sha, Mode: workspace.LandPush, Task: "fix",
			Step: landStarted, Started: time.Now(), Publish: &ConfirmPublish{Remote: "origin", PushURL: "git@github.com:owner/app.git", Repo: "owner/app",
				Host: "github.com", Base: "main", Head: "emu/fix/cccccccccccc"}}
	}
	if err := good().validate(); err != nil {
		t.Fatalf("a push's journal: %v", err)
	}
	for name, edit := range map[string]func(*LandJournal){
		"no publish block":       func(j *LandJournal) { j.Publish = nil },
		"paths":                  func(j *LandJournal) { j.Paths = []string{"a"} },
		"remote as an option":    func(j *LandJournal) { j.Publish.Remote = "--upload-pack=x" },
		"head of another commit": func(j *LandJournal) { j.Publish.Head = "emu/fix/dddddddddddd" },
		"head of another task":   func(j *LandJournal) { j.Publish.Head = "emu/land/cccccccccccc" },
		"head as a refspec":      func(j *LandJournal) { j.Publish.Head = "+main" },
		"base as an option":      func(j *LandJournal) { j.Publish.Base = "-d" },
		"url of another repo":    func(j *LandJournal) { j.Publish.PushURL = "git@github.com:evil/app.git" },
		"url of a local path":    func(j *LandJournal) { j.Publish.PushURL = "/tmp/x" },
		"repo not owner/name":    func(j *LandJournal) { j.Publish.Repo = "owner" },
		"local with publish":     func(j *LandJournal) { j.Mode = workspace.LandMerge },
	} {
		j := good()
		edit(&j)
		if err := j.validate(); err == nil {
			t.Errorf("%s: validated", name)
		}
	}
}

// The published state comes from emu's record of the push of that exact tip: between reviewed and landed, it still
// offers a local landing; a tip that moved since is not published.
func TestPublishedState(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "a.txt")
	f.v.Published = f.v.Reviewed + ".published"
	saveReviewed(f.v.Reviewed, "feat", tip, time.Now())
	j := LandJournal{ID: "x", Branch: "feat", Commit: tip, Publish: &ConfirmPublish{Remote: "origin", Repo: "o/n", Host: "github.com", Base: "main", Head: PushHead("", tip)}}
	RecordPublished(f.v.Published, j)
	if s := f.state(t); s.State != StatePublished || !strings.Contains(actionNames(s), "land") {
		t.Errorf("state %s, actions %s; want published with land", s.State, actionNames(s))
	}
	f.commit(t, "b.txt")
	if s := f.state(t); s.State != StateImported {
		t.Errorf("state after the tip moved = %s; want imported", s.State)
	}
	if _, err := repopkg.ParseBranchName(PushHead("", tip)); err != nil {
		t.Errorf("the pushed branch is not a branch name: %v", err)
	}
}
