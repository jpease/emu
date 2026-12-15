package importer

import (
	"os"
	"path/filepath"
	"testing"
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
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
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
	r, feat := closesRepo(t)
	gitT(t, r, "update-ref", "refs/agent/s/feat/98-forget", feat)
	gitT(t, r, "update-ref", "refs/agent/s/main", feat)
	commitMsg(t, r, map[string]string{"a.txt": "a2\n", "b.txt": "b2\n", "DECISIONS.md": lines(map[int]string{2: "host entry", 8: "resolved"})},
		"Squash of feat/98-forget into main")
	heads, err := importedHeads(r, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range statuses(r, heads, nil, scope{}) {
		got[s.Branch] = s.State
	}
	if got["feat/98-forget"] != StateLanded {
		t.Errorf("feat/98-forget is %s, want landed: the squash names it", got["feat/98-forget"])
	}
	// main is the checked-out branch's name: the message names it, but not as the task's work. The branch still closes
	// #98, which the message does not close.
	if got["main"] != StateImported {
		t.Errorf("main is %s, want imported: the name form never matches the checked-out branch's name", got["main"])
	}
}

func TestNamesBranch(t *testing.T) {
	cases := []struct {
		msg, name string
		want      bool
	}{
		{"Merge branch 'feat/x'", "feat/x", true},
		{"Merge pull request #3 from owner/feat/x", "feat/x", true},
		{"landed feat/x.", "feat/x", true},
		{"feat/x\n\nbody", "feat/x", true},
		{"Merge branch 'feat/x-2'", "feat/x", false},
		{"Merge branch 'feat/x.2'", "feat/x", false},
		{"Merge branch 'prefeat/x'", "feat/x", false},
		{"anything", "", false},
	}
	for _, c := range cases {
		if got := namesBranch(c.msg, c.name); got != c.want {
			t.Errorf("namesBranch(%q, %q) = %v, want %v", c.msg, c.name, got, c.want)
		}
	}
}
