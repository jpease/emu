package importer

import (
	"strings"
	"testing"
)

// patchRepo is a repo on main whose file f has nine lines, with branch feat changing line 2, then line 8, in two
// commits; main then changes line 5. It returns the repo and feat's tip.
func patchRepo(t *testing.T) (string, string) {
	t.Helper()
	r := initRepo(t)
	gitT(t, r, "checkout", "-q", "-b", "main")
	commitFile(t, r, "f", lines(nil))
	gitT(t, r, "checkout", "-q", "-b", "feat")
	commitFile(t, r, "f", lines(map[int]string{2: "two"}))
	commitFile(t, r, "f", lines(map[int]string{2: "two", 8: "eight"}))
	feat := gitT(t, r, "rev-parse", "HEAD")
	gitT(t, r, "checkout", "-q", "main")
	commitFile(t, r, "f", lines(map[int]string{5: "five"}))
	return r, feat
}

func heldBy(p Patches, commits []PatchCommit) bool {
	_, held := p.HeldBy(commits)
	return held
}

// The same line added at another place in the file has the same patch id and is not the branch's change.
func TestPatchesHeldOnlyInPlace(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "checkout", "-q", "-b", "main")
	commitFile(t, r, "f", lines(nil))
	gitT(t, r, "checkout", "-q", "-b", "feat")
	commitFile(t, r, "f", "1\n2\n3\n4\n5\n6\n7\nnew\n8\n9\n")
	feat := gitT(t, r, "rev-parse", "HEAD")
	gitT(t, r, "checkout", "-q", "main")
	commitFile(t, r, "f", "1\n2\nnew\n3\n4\n5\n6\n7\n8\n9\n")
	tip := gitT(t, r, "rev-parse", "HEAD")
	if PatchesHeld(r, feat, tip) {
		t.Error("PatchesHeld: main lacks feat's line after 7")
	}
	if inBranchNow(r, feat, tip, "") {
		t.Error("feat reads as landed; main lacks its line after 7")
	}
}

// A copy rebased past an edit to the line above is held: the merge at the copy conflicts, and the patch id decides.
func TestPatchesHeldPastANeighbouringEdit(t *testing.T) {
	t.Parallel()
	r := initRepo(t)
	gitT(t, r, "checkout", "-q", "-b", "main")
	commitFile(t, r, "f", lines(nil))
	gitT(t, r, "checkout", "-q", "-b", "feat")
	commitFile(t, r, "f", lines(map[int]string{5: "five"}))
	feat := gitT(t, r, "rev-parse", "HEAD")
	gitT(t, r, "checkout", "-q", "main")
	commitFile(t, r, "f", lines(map[int]string{4: "four"}))
	commitFile(t, r, "f", lines(map[int]string{4: "four", 5: "five"}))
	commitFile(t, r, "f", lines(map[int]string{4: "four", 5: "FIVE"}))
	if !PatchesHeld(r, feat, gitT(t, r, "rev-parse", "HEAD")) {
		t.Error("PatchesHeld = false; main took feat's change next to its own")
	}
}

// lines is f's nine lines, "1" to "9", with the lines in set replaced.
func lines(set map[int]string) string {
	var b strings.Builder
	for i := 1; i <= 9; i++ {
		l, ok := set[i]
		if !ok {
			l = string(rune('0' + i))
		}
		b.WriteString(l + "\n")
	}
	return b.String()
}

// A branch rebased or squashed onto the checked-out branch, and changed again there, conflicts in a merge but is
// held under its patch ids; a branch only part of whose work is there, or none of it, is not.
func TestPatchesHeld(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		land func(t *testing.T, r, feat string)
		want bool
	}{
		{"rebased", func(t *testing.T, r, feat string) { gitT(t, r, "cherry-pick", "feat~1", "feat") }, true},
		{"squashed", func(t *testing.T, r, feat string) {
			gitT(t, r, "merge", "-q", "--squash", "feat")
			gitT(t, r, "commit", "-qm", "squash")
		}, true},
		{"part of it", func(t *testing.T, r, feat string) { gitT(t, r, "cherry-pick", "feat~1") }, false},
		{"none of it", func(t *testing.T, r, feat string) { commitFile(t, r, "g", "g\n") }, false},
		{"squashed with more", func(t *testing.T, r, feat string) {
			gitT(t, r, "merge", "-q", "--squash", "feat")
			commitFile(t, r, "f", lines(map[int]string{2: "two", 5: "five", 8: "eight", 9: "nine"}))
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, feat := patchRepo(t)
			c.land(t, r, feat)
			// The host changes line 2 again, so the merge of feat conflicts.
			ls := strings.Split(gitT(t, r, "show", "HEAD:f"), "\n")
			ls[1] = "TWO"
			commitFile(t, r, "f", strings.Join(ls, "\n")+"\n")
			tip := gitT(t, r, "rev-parse", "HEAD")
			if m, err := mergeTree(r, nil, "", tip, feat); c.want && (err != nil || !m.conflicted) {
				t.Fatalf("the merge of feat does not conflict (%v), so the case does not reach the patch ids", err)
			}
			if got := PatchesHeld(r, feat, tip); got != c.want {
				t.Errorf("PatchesHeld = %v, want %v", got, c.want)
			}
			if got := inBranchNow(r, feat, tip, ""); got != c.want {
				t.Errorf("inBranchNow = %v, want %v", got, c.want)
			}
		})
	}
}

// A branch's patches against the checked-out branch are held by another branch that rebased them and added its own
// work, and not the other way round.
func TestBranchPatchesHeldBy(t *testing.T) {
	t.Parallel()
	r, feat := patchRepo(t)
	main := gitT(t, r, "rev-parse", "main")
	gitT(t, r, "checkout", "-q", "-b", "next")
	gitT(t, r, "cherry-pick", "feat~1", "feat")
	commitFile(t, r, "g", "g\n")
	next := gitT(t, r, "rev-parse", "HEAD")
	a, err := BranchPatches(r, main, feat)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BranchPatches(r, main, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Commits) != 2 || len(b.Commits) != 3 || a.Combined == "" {
		t.Fatalf("patches: %+v and %+v", a, b)
	}
	if !heldBy(a, b.Commits) {
		t.Error("feat's patches are not held by next, which rebased them")
	}
	if heldBy(b, a.Commits) {
		t.Error("next's patches are held by feat, which lacks g")
	}
	if heldBy(Patches{}, b.Commits) || heldBy(a, nil) {
		t.Error("empty patches held, or patches held by nothing")
	}
	if _, err := BranchPatches(r, main, strings.Repeat("0", 40)); err == nil {
		t.Error("no error for a missing commit")
	}
	gitT(t, r, "checkout", "-q", "--orphan", "lone")
	commitFile(t, r, "h", "h\n")
	if p, err := BranchPatches(r, main, gitT(t, r, "rev-parse", "HEAD")); err != nil || len(p.Commits) != 0 || p.Combined != "" {
		t.Errorf("patches of a commit with no common history = %+v, %v; want none", p, err)
	}
}

// mergedFeat is patchRepo with feat merging main and changing line 9 in the merge itself, as a conflict resolution
// would: the merge's own change has no patch id. It returns the repo and feat's tip.
func mergedFeat(t *testing.T) (string, string) {
	t.Helper()
	r, _ := patchRepo(t)
	gitT(t, r, "checkout", "-q", "feat")
	gitT(t, r, "merge", "-q", "--no-commit", "main")
	commitFile(t, r, "f", lines(map[int]string{2: "two", 5: "five", 8: "eight", 9: "nine"}))
	feat := gitT(t, r, "rev-parse", "HEAD")
	if gitT(t, r, "rev-list", "--count", "--merges", "feat^..feat") != "1" {
		t.Fatal("feat's tip is not a merge")
	}
	gitT(t, r, "checkout", "-q", "main")
	return r, feat
}

// A branch with a merge of its own change is not held by copies of its other commits, which leave that change out:
// neither landed nor superseded; a squash of its whole change still holds it.
func TestPatchesWithAMergeNeedTheSquash(t *testing.T) {
	t.Parallel()
	r, feat := mergedFeat(t)
	main := gitT(t, r, "rev-parse", "main")
	gitT(t, r, "checkout", "-q", "-b", "copies")
	gitT(t, r, "cherry-pick", "feat^1~1", "feat^1")
	commitFile(t, r, "g", "g\n")
	copies := gitT(t, r, "rev-parse", "HEAD")
	a, err := BranchPatches(r, main, feat)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BranchPatches(r, main, copies)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Merges || len(a.Commits) != 2 || heldBy(a, b.Commits) {
		t.Errorf("patches %+v held by the copies %+v; want a merge noted and not held", a, b)
	}
	if plain := (Patches{Commits: a.Commits}); !heldBy(plain, b.Commits) {
		t.Fatal("the copies do not hold feat's other commits, so the case does not reach the merge rule")
	}
	// The host takes the copies and changes line 2 again, so the merge of feat conflicts.
	commitFile(t, r, "f", lines(map[int]string{2: "TWO", 5: "five", 8: "eight"}))
	if PatchesHeld(r, feat, gitT(t, r, "rev-parse", "HEAD")) {
		t.Error("the copies of feat's commits hold it, its merge's line 9 left out")
	}

	gitT(t, r, "checkout", "-q", "-b", "squashed", "main")
	gitT(t, r, "merge", "-q", "--squash", "feat")
	gitT(t, r, "commit", "-qm", "squash")
	commitFile(t, r, "f", lines(map[int]string{2: "TWO", 5: "five", 8: "eight", 9: "nine"}))
	if !PatchesHeld(r, feat, gitT(t, r, "rev-parse", "HEAD")) {
		t.Error("a squash of feat's whole change does not hold it")
	}
}

// A branch whose file main took, but not its submodule pointer, is not held.
func TestPatchesHeldCountsAnIgnoredSubmodule(t *testing.T) {
	t.Parallel()
	for _, ig := range append(submoduleIgnores, struct{ name, gitmodules, config string }{name: "diff.submodule=log"}) {
		t.Run(ig.name, func(t *testing.T) {
			r := initRepo(t)
			gitT(t, r, "checkout", "-q", "-b", "main")
			commitFile(t, r, ".gitmodules", "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n"+ig.gitmodules)
			bumpSubmodule(t, r, "1")
			gitT(t, r, "checkout", "-q", "-b", "feat")
			commitFile(t, r, "f", "change\n")
			bumpSubmodule(t, r, "2")
			feat := gitT(t, r, "rev-parse", "HEAD")
			gitT(t, r, "checkout", "-q", "main")
			commitFile(t, r, "g", "own\n") // main takes f as a commit of its own
			commitFile(t, r, "f", "change\n")
			switch {
			case ig.config != "":
				gitT(t, r, "config", ig.config, "all")
			case ig.name == "diff.submodule=log":
				gitT(t, r, "config", "diff.submodule", "log")
			}
			if PatchesHeld(r, feat, gitT(t, r, "rev-parse", "HEAD")) {
				t.Error("held, though main lacks the pointer change")
			}
		})
	}
}
