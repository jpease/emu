package importer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	repopkg "github.com/jpease/emu/internal/repo"
)

// commitMsg writes files in the work tree of r and commits them with msg, returning the commit.
func commitMsg(t *testing.T, r string, files map[string]string, msg string) string {
	t.Helper()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(r, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, r, "add", name)
	}
	gitT(t, r, "commit", "-qm", msg)
	return gitT(t, r, "rev-parse", "HEAD")
}

// closesRepo is a repo on main with a.txt, b.txt and a nine-line DECISIONS.md, and branch feat/98-forget changing
// all three (line 8 of DECISIONS.md) in a commit that closes #98; main then changes line 2 of DECISIONS.md. It
// returns the repo and the branch's tip, with main checked out.
func closesRepo(t *testing.T) (string, string) {
	t.Helper()
	r := initRepo(t)
	gitT(t, r, "checkout", "-q", "-b", "main")
	commitMsg(t, r, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "DECISIONS.md": lines(nil)}, "start")
	gitT(t, r, "checkout", "-q", "-b", "feat/98-forget")
	feat := commitMsg(t, r, map[string]string{"a.txt": "a2\n", "b.txt": "b2\n", "DECISIONS.md": lines(map[int]string{8: "task entry"})},
		"feat: forget\n\nCloses #98")
	gitT(t, r, "checkout", "-q", "main")
	commitMsg(t, r, map[string]string{"DECISIONS.md": lines(map[int]string{2: "host entry"})}, "docs: another entry")
	return r, feat
}

// A squash the host rebased and resolved DECISIONS.md in is landed when its message closes the branch's issue or
// names the branch and it changes every file the branch changes; an exact squash is still landed by its patch id.
func TestLandedByClosingReference(t *testing.T) {
	t.Parallel()
	resolved := map[string]string{"a.txt": "a2\n", "b.txt": "b2\n", "DECISIONS.md": lines(map[int]string{2: "host entry", 8: "task entry, resolved"})}
	cases := []struct {
		name    string
		land    func(t *testing.T, r string)
		form    string // the branch name the name form matches; "" for none
		want    bool
		patches bool // PatchesHeld holds it too
	}{
		{name: "exact squash", land: func(t *testing.T, r string) {
			gitT(t, r, "merge", "-q", "--squash", "feat/98-forget")
			gitT(t, r, "commit", "-qm", "feat: forget (#120)")
		}, want: true, patches: true},
		{name: "squash whose DECISIONS.md hunk differs", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
		}, want: true},
		{name: "squash closing the issue in another keyword's form", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget\n\nfixes: #98")
		}, want: true},
		{name: "squash missing one of the branch's files", land: func(t *testing.T, r string) {
			commitMsg(t, r, map[string]string{"a.txt": "a2\n", "DECISIONS.md": resolved["DECISIONS.md"]}, "feat: forget\n\nCloses #98")
		}},
		{name: "squash closing another issue", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: other (#121)\n\nCloses #99")
		}},
		{name: "squash only mentioning the issue", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget, see #98")
		}},
		{name: "squash closing the issue in another repository", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget\n\nCloses other/repo#98")
		}},
		{name: "files and trailer in different commits", land: func(t *testing.T, r string) {
			commitMsg(t, r, map[string]string{"a.txt": "a2\n", "b.txt": "b2\n"}, "feat: part one")
			commitMsg(t, r, map[string]string{"DECISIONS.md": resolved["DECISIONS.md"]}, "docs: part two\n\nCloses #98")
		}},
		{name: "merge commit naming the branch", form: "feat/98-forget", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "Merge pull request #120 from someone/feat/98-forget")
		}, want: true},
		{name: "branch name with the name form left out", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "Merge branch 'feat/98-forget'")
		}},
		{name: "a longer branch name", form: "feat/98-forget", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "Merge branch 'feat/98-forget-v2'")
		}},
		{name: "ordinary commit naming the branch", form: "feat/98-forget", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat/98-forget: rewrite it by hand")
		}},
		{name: "squash saying it does not close the issue", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget, a first part\n\nThis does not close #98")
		}},
		{name: "squash quoting the branch's trailer", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget, a first part\n\nThe branch said:\n> Closes #98")
		}},
		{name: "squash listing the branch's commits", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\n* feat: forget\n* Fixes #98")
		}, want: true},
		{name: "squash reverted by git revert", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			gitT(t, r, "revert", "--no-edit", "HEAD")
		}},
		{name: "squash undone by a later commit", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			commitMsg(t, r, map[string]string{"c.txt": "c\n"}, "chore: unrelated")
			commitMsg(t, r, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "DECISIONS.md": lines(map[int]string{2: "host entry"})}, "back out the forget work")
		}},
		{name: "squash with a later unrelated change to its files", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			commitMsg(t, r, map[string]string{"a.txt": "a3\n"}, "fix: a")
		}, want: true},
		{name: "squash with one file undone later", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			commitMsg(t, r, map[string]string{"c.txt": "c\n"}, "chore: unrelated")
			commitMsg(t, r, map[string]string{"a.txt": "a\n", "c.txt": "c2\n"}, "drop a")
		}},
		{name: "squash with its DECISIONS.md hunk undone later", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			commitMsg(t, r, map[string]string{"DECISIONS.md": lines(map[int]string{2: "host entry"})}, "docs: drop the forget entry")
		}},
		{name: "squash with a later edit to another line of its file", land: func(t *testing.T, r string) {
			commitMsg(t, r, resolved, "feat: forget (#120)\n\nCloses #98")
			commitMsg(t, r, map[string]string{"DECISIONS.md": lines(map[int]string{2: "host entry", 5: "later entry", 8: "task entry, resolved"})},
				"docs: a later entry")
		}, want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, feat := closesRepo(t)
			c.land(t, r)
			tip := gitT(t, r, "rev-parse", "HEAD")
			if got := PatchesHeld(r, feat, tip); got != c.patches {
				t.Errorf("PatchesHeld = %v, want %v", got, c.patches)
			}
			if got := inBranchNow(r, feat, tip, c.form); got != c.want {
				t.Errorf("inBranchNow = %v, want %v", got, c.want)
			}
		})
	}
}

// The landed state takes the closing-reference rule, and the name form never matches the checked-out branch's name.
func TestBranchStatesClosingReference(t *testing.T) {
	t.Parallel()
	r, feat := closesRepo(t)
	gitT(t, r, "update-ref", "refs/agent/s/feat/98-forget", feat)
	gitT(t, r, "update-ref", "refs/agent/s/main", feat)
	commitMsg(t, r, map[string]string{"a.txt": "a2\n", "b.txt": "b2\n", "DECISIONS.md": lines(map[int]string{2: "host entry", 8: "resolved"})},
		"Merge branch 'feat/98-forget' into main")
	commitMsg(t, r, map[string]string{"a.txt": "a3\n", "b.txt": "b3\n", "DECISIONS.md": lines(map[int]string{2: "host entry", 8: "resolved again"})},
		"Merge branch 'main'")
	heads, err := importedHeads(r, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range statuses(r, readTips(r), heads, nil, scope{}) {
		got[s.Branch] = s.State
	}
	if got["feat/98-forget"] != StateLanded {
		t.Errorf("feat/98-forget is %s, want landed: the squash names it", got["feat/98-forget"])
	}
	// main is the checked-out branch's name: the second commit's subject is a merge of it, but not of the task's work.
	// The branch still closes #98, which neither message closes.
	if got["main"] != StateImported {
		t.Errorf("main is %s, want imported: the name form never matches the checked-out branch's name", got["main"])
	}
}

func TestNamesBranch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		msg, name string
		want      bool
	}{
		{"Merge branch 'feat/x'", "feat/x", true},
		{"Merge branch 'feat/x' into main\n\nbody", "feat/x", true},
		{"Merge pull request #3 from owner/feat/x", "feat/x", true},
		{"Merge pull request #3 from owner/feat/x\n\nfeat: x", "feat/x", true},
		{"docs: update README", "docs", false},
		{"fix: wip on dev", "fix", false},
		{"wip", "wip", false},
		{"landed feat/x.", "feat/x", false},
		{"feat/x\n\nbody", "feat/x", false},
		{"chore: tidy\n\nMerge branch 'feat/x'", "feat/x", false},
		{"Merge branch 'feat/x' of a remote", "feat/x", false},
		{"Merge branch 'feat/x' into ", "feat/x", false},
		{"Merge branch 'feat/x-2'", "feat/x", false},
		{"Merge branch 'feat/x.2'", "feat/x", false},
		{"Merge branch 'prefeat/x'", "feat/x", false},
		{"Merge pull request #3 from owner/feat/x-2", "feat/x", false},
		{"Merge pull request #3 from feat/x", "feat/x", false},
		{"Merge pull request #x from owner/feat/x", "feat/x", false},
		{"Merge remote-tracking branch 'origin/feat/x'", "feat/x", false},
		{"anything", "", false},
	}
	for _, c := range cases {
		if got := namesBranch(c.msg, c.name); got != c.want {
			t.Errorf("namesBranch(%q, %q) = %v, want %v", c.msg, c.name, got, c.want)
		}
	}
}

func TestClosedNumbers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		msg  string
		want []string
	}{
		{"feat: x\n\nCloses #98", []string{"98"}},
		{"Fix #98: the crash", []string{"98"}},
		{"feat: x\n\nfixes: #98\nResolved #99\ncloses #98", []string{"98", "99"}},
		{"feat: x (#120)\n\n* feat: x\n* Closes #98\n- resolves #97", []string{"98", "97"}},
		{"feat: x\n\nThis does not close #98", nil},
		{"feat: x (closes #98)", nil},
		{"feat: x\n\n> Closes #98", nil},
		{"feat: x\n\n  Closes #98", nil},
		{"feat: x\n\nCloses other/repo#98", nil},
		{"feat: x\n\nCloses #98a", nil},
		{"feat: x\n\nClosest #98", nil},
		{"feat: x, see #98", nil},
	}
	for _, c := range cases {
		if got := closedNumbers(c.msg); !slices.Equal(got, c.want) {
			t.Errorf("closedNumbers(%q) = %q, want %q", c.msg, got, c.want)
		}
	}
}

// emu land's list of the issues a landing closes still takes a keyword anywhere in a message, as GitHub does: it warns,
// and the landed check's anchored rule must not narrow it.
func TestClosingRefsTakesAKeywordAnywhere(t *testing.T) {
	t.Parallel()
	got := closingRefs("aaaaaaaaaaaaaaaa\x00feat: x\n\nThis does not close #98\n> Fixes other/repo#3\x00")
	want := []string{"#98  (close, commit aaaaaaaaaaaa)", "other/repo#3  (Fixes, commit aaaaaaaaaaaa)"}
	if !slices.Equal(got, want) {
		t.Errorf("closingRefs = %q, want %q", got, want)
	}
}

// DropImported deletes the refs it was given that still name the commit read, takes one already deleted as done, and
// deletes none when one moved.
func TestDropImported(t *testing.T) {
	t.Parallel()
	r, feat := closesRepo(t)
	main := gitT(t, r, "rev-parse", "HEAD")
	bs := []BranchStatus{{Ref: "a", Commit: feat}, {Ref: "b", Commit: feat}}
	refs := func() string { return gitT(t, r, "for-each-ref", "--format=%(refname) %(objectname)", "refs/agent/s") }

	gitT(t, r, "update-ref", "refs/agent/s/a", feat)
	if err := DropImported(r, repopkg.Slug{S: "s"}, bs); err != nil || refs() != "" {
		t.Errorf("DropImported with b already gone = %v, refs left %q; want a deleted and no error", err, refs())
	}

	gitT(t, r, "update-ref", "refs/agent/s/a", feat)
	gitT(t, r, "update-ref", "refs/agent/s/b", main)
	want := refs()
	if err := DropImported(r, repopkg.Slug{S: "s"}, bs); err == nil || !strings.Contains(err.Error(), "refs/agent/s/b moved") || refs() != want {
		t.Errorf("DropImported with b moved = %v, refs left %q; want a refusal and both refs kept", err, refs())
	}
}

// A tag named like the checked-out branch does not turn the branch into "heads/NAME" for reports or the name rule.
func TestCheckedOutBranchNameBesideATagOfTheSameName(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "checkout", "-qb", "main")
	commitMsg(t, r, map[string]string{"f": "x\n"}, "one")
	gitT(t, r, "tag", "main")
	for _, tc := range []struct {
		name, current string
		names         []string
	}{{"on the branch", "main", []string{"main"}}, {"detached", "HEAD", nil}} {
		if tc.names == nil {
			gitT(t, r, "checkout", "-q", "--detach")
		}
		if got := currentBranch(r); got != tc.current {
			t.Errorf("%s: currentBranch = %q, want %q", tc.name, got, tc.current)
		}
		if got := hostNames(r); !slices.Equal(got, tc.names) {
			t.Errorf("%s: hostNames = %q, want %q", tc.name, got, tc.names)
		}
	}
}
