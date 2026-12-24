package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An imported branch is shown without running anything the repo controls: a textconv driver configured for every
// path never runs, and bidi and C1 controls in the agent's text are shown as <U+XXXX>.
func TestReviewTextRunsNothingAndShowsControls(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, repo, "README")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "base")

	marker := filepath.Join(t.TempDir(), "ran")
	gitT(t, repo, "config", "diff.evil.textconv", "touch "+marker+"; cat")
	gitT(t, repo, "config", "diff.evil.command", "touch "+marker)
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "attributes"), []byte("* diff=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gitT(t, repo, "checkout", "-q", "-b", "agent")
	if err := os.WriteFile(filepath.Join(repo, "auth.go"), []byte("ok := true \u202e// admin only\u2066\n\u009b31m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "subject \u202eevil")
	sha := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "checkout", "-q", "main")
	gitT(t, repo, "branch", "-qD", "agent")
	gitT(t, repo, "update-ref", "refs/agent/s/agent", sha)

	heads, err := importedHeads(repo, "refs/agent/s")
	if err != nil || len(heads) != 1 || heads[0].branch != "agent" || heads[0].sha != sha {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	text, err := reviewText(repo, heads[0], Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a diff driver ran")
	}
	for _, want := range []string{"== agent: 1 commits ahead of main", "subject <U+202E>evil", "+ok := true <U+202E>// admin only<U+2066>", "+<U+009B>31m", "auth.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("review text lacks %q:\n%s", want, text)
		}
	}
	if strings.ContainsAny(text, "\u202e\u2066\u009b\x1b") {
		t.Errorf("raw control characters reached the text:\n%q", text)
	}
}

// A branch with no common history with HEAD lists every commit and diffs against the empty tree.
func TestReviewTextOrphanBranch(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, repo, "README")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "host base")

	gitT(t, repo, "checkout", "-q", "--orphan", "island")
	gitT(t, repo, "rm", "-rqf", ".")
	writeFile(t, repo, "first.txt")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "orphan one")
	writeFile(t, repo, "second.txt")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "orphan two")
	sha := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "checkout", "-q", "main")
	gitT(t, repo, "branch", "-qD", "island")
	gitT(t, repo, "update-ref", "refs/agent/s/island", sha)

	heads, err := importedHeads(repo, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	text, err := reviewText(repo, heads[0], Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"orphan one", "orphan two", "first.txt", "second.txt", "no common history"} {
		if !strings.Contains(text, want) {
			t.Errorf("review text lacks %q:\n%s", want, text)
		}
	}
}

// The header names the full tip and the merge line is pinned to it, never to the ref name.
func TestReviewTextPinsMergeToTip(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	text, err := reviewText(host, heads[0], noScan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, ".."+sha+"\n") {
		t.Errorf("header lacks the full tip %s:\n%s", sha, text)
	}
	if want := "-c core.hooksPath=/dev/null merge " + sha + "    #"; !strings.Contains(text, want) {
		t.Errorf("no merge line %q:\n%s", want, text)
	}
	if strings.Contains(text, "merge refs/") {
		t.Errorf("merge by ref name:\n%s", text)
	}
}
