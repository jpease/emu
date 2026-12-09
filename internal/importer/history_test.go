package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// agentBranchReport fetches the agent's HEAD into host as refs/agent/s/feat and reads it as emu review does.
func agentBranchReport(t *testing.T, host, agent string) (head, branchReport) {
	t.Helper()
	useScanner(t, &fakeScanner{missing: true})
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	r, err := readBranch(host, heads[0], "main", Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	return heads[0], r
}

func removeCommit(t *testing.T, dir, name string) {
	t.Helper()
	gitT(t, dir, "rm", "-q", name)
	gitT(t, dir, "commit", "-qm", "remove "+name)
}

func flagFor(fs []flag, path string) (flag, bool) {
	for _, f := range fs {
		if f.path == path {
			return f, true
		}
	}
	return flag{}, false
}

// A hook added in one commit and deleted in the next is in no two-tree diff, yet is live when the owner checks out
// the first commit: it blocks, naming the commit.
func TestReadBranchBlocksHookAddedThenRemoved(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, ".husky/pre-commit", "#!/bin/sh\nexit 0\n")
	added := gitT(t, agent, "rev-parse", "HEAD")
	removeCommit(t, agent, ".husky/pre-commit")

	_, r := agentBranchReport(t, host, agent)
	if !r.blocks() {
		t.Fatalf("branch does not block: %+v", r.v)
	}
	f, ok := flagFor(r.v.block, ".husky/pre-commit")
	if !ok || !strings.HasSuffix(f.why, "; only in commit "+added[:12]) || !strings.Contains(f.why, "git hooks") {
		t.Errorf("block = %+v, want .husky/pre-commit flagged only in commit %s", r.v.block, added[:12])
	}
	// Accepting the path lets it through, as for any other.
	h, _ := agentBranchReport(t, host, agent)
	acc, err := readBranch(host, h, "main", Acceptance{Paths: []string{".husky"}})
	if err != nil || acc.blocks() {
		t.Errorf("accepted .husky: blocks = %v, err = %v", acc.blocks(), err)
	}
}

// A build script added and removed again is listed for review with its commit, and the report names it as absent
// from the final diff.
func TestReadBranchListsBuildScriptAddedThenRemoved(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "build.rs", "fn main() {}\n")
	added := gitT(t, agent, "rev-parse", "HEAD")
	removeCommit(t, agent, "build.rs")

	h, r := agentBranchReport(t, host, agent)
	if r.blocks() {
		t.Errorf("a build script blocks: %+v", r.v)
	}
	f, ok := flagFor(r.v.review, "build.rs")
	if !ok || !strings.HasSuffix(f.why, "; only in commit "+added[:12]) {
		t.Fatalf("review = %+v, want build.rs only in commit %s", r.v.review, added[:12])
	}
	rev := reverted(r.touched)
	if len(rev) != 1 || rev[0].path != "build.rs" || len(rev[0].commits) != 2 {
		t.Fatalf("reverted = %+v", rev)
	}
	text, err := reviewText(host, h)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"== changed in a commit, absent from the diff below", "build.rs  (commit ", "log -p --text --no-ext-diff --no-textconv", "-- build.rs"} {
		if !strings.Contains(text, want) {
			t.Errorf("review text lacks %q:\n%s", want, text)
		}
	}
}

// A path the final diff shows is not listed as reverted, and its flag has no suffix.
func TestReadBranchFinalPathNotReverted(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "build.rs", "fn main() {}\n")
	commitFile(t, agent, "build.rs", "fn main() { }\n")

	_, r := agentBranchReport(t, host, agent)
	if got := reverted(r.touched); len(got) != 0 {
		t.Errorf("reverted = %+v", got)
	}
	if f, ok := flagFor(r.v.review, "build.rs"); !ok || strings.Contains(f.why, "only in") {
		t.Errorf("review = %+v", r.v.review)
	}
}

// A merge commit that adds a risky path no parent has is seen: git log needs -m to show a merge's diff.
func TestReadBranchSeesMergeCommitChange(t *testing.T) {
	host, agent := agentClone(t)
	gitT(t, agent, "checkout", "-q", "-b", "side")
	commitFile(t, agent, "side.txt", "side\n")
	gitT(t, agent, "checkout", "-q", "main")
	commitFile(t, agent, "main.txt", "main\n")
	gitT(t, agent, "merge", "-q", "--no-ff", "--no-commit", "side")
	writeFile(t, agent, ".husky/pre-push")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "merge side")
	merge := gitT(t, agent, "rev-parse", "HEAD")
	removeCommit(t, agent, ".husky/pre-push")

	_, r := agentBranchReport(t, host, agent)
	f, ok := flagFor(r.v.block, ".husky/pre-push")
	if !ok || !strings.HasSuffix(f.why, "; only in commit "+merge[:12]) {
		t.Errorf("block = %+v, want .husky/pre-push only in merge commit %s", r.v.block, merge[:12])
	}
}

// A branch with no common history is assessed from its root commits.
func TestReadBranchOrphanRoot(t *testing.T) {
	host, agent := agentClone(t)
	gitT(t, agent, "checkout", "-q", "--orphan", "island")
	gitT(t, agent, "rm", "-rqf", ".")
	commitFile(t, agent, ".claude/settings.json", "{}\n")
	root := gitT(t, agent, "rev-parse", "HEAD")
	removeCommit(t, agent, ".claude/settings.json")
	commitFile(t, agent, "notes.txt", "x\n")

	_, r := agentBranchReport(t, host, agent)
	f, ok := flagFor(r.v.block, ".claude/settings.json")
	if !ok || !strings.HasSuffix(f.why, "; only in commit "+root[:12]) {
		t.Errorf("block = %+v, want .claude/settings.json only in root commit %s", r.v.block, root[:12])
	}
}

// A path chosen by the agent cannot forge a commit header in the log output.
func TestParseLogRawPathWithHeaderBytes(t *testing.T) {
	sha := strings.Repeat("a", 40)
	forged := "\x01" + strings.Repeat("b", 40) + "\x01"
	out := "\x01" + sha + "\x01\x00\n:000000 100644 0000000 1111111 A\x00" + forged + "\x00"
	got, err := parseLogRaw(out)
	if err != nil || len(got) != 1 || got[0].commit != sha || got[0].path != forged {
		t.Errorf("parseLogRaw = %+v, %v", got, err)
	}
	for _, bad := range []string{"\x01zz\x01", ":000000 100644 0000000 1111111 A\x00x\x00", "\x01" + sha + "\x01\x00\n:000000 100644"} {
		if _, err := parseLogRaw(bad); err == nil {
			t.Errorf("parseLogRaw(%q) accepted", bad)
		}
	}
}

// emu review --json lists each file's commits and the reverted paths.
func TestReviewJSONReverted(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "build.rs", "fn main() {}\n")
	added := gitT(t, agent, "rev-parse", "HEAD")
	removeCommit(t, agent, "build.rs")
	if err := os.WriteFile(filepath.Join(agent, "keep.txt"), []byte("k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "keep")
	keep := gitT(t, agent, "rev-parse", "HEAD")

	h, _ := agentBranchReport(t, host, agent)
	d, err := branchDoc(host, h, "main", Acceptance{}, nil, ownScope)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Reverted) != 1 || d.Reverted[0].Path != "build.rs" || len(d.Reverted[0].Commits) != 2 || d.Reverted[0].Commits[1] != added {
		t.Errorf("reverted = %+v", d.Reverted)
	}
	if len(d.Files) != 1 || d.Files[0].Path != "keep.txt" || len(d.Files[0].Commits) != 1 || d.Files[0].Commits[0] != keep {
		t.Errorf("files = %+v", d.Files)
	}
}
