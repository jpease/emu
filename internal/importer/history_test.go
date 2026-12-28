package importer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// agentBranchReport fetches the agent's HEAD into host as refs/agent/s/feat and reads it as emu review does.
func agentBranchReport(t *testing.T, host, agent string) (head, branchReport) {
	t.Helper()
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	r, err := readBranch(host, heads[0], "main", noScan)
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
	t.Parallel()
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
	acc, err := readBranch(host, h, "main", Acceptance{Paths: []string{".husky"}, scanner: noScanner})
	if err != nil || acc.blocks() {
		t.Errorf("accepted .husky: blocks = %v, err = %v", acc.blocks(), err)
	}
}

// hostAndBranch is an agent clone with work of its own on branch feat, after which the host changed AGENTS.md, fetched
// but not yet merged.
func hostAndBranch(t *testing.T) (host, agent string) {
	t.Helper()
	host, agent = agentClone(t)
	gitT(t, agent, "checkout", "-qb", "feat")
	commitFile(t, agent, "a.go", "package a\n")
	commitFile(t, host, "AGENTS.md", "the owner's change\n")
	gitT(t, agent, "fetch", "-q", "origin")
	return host, agent
}

// What the merge of the host's branch takes from it unchanged is the owner's, not the session's.
func TestMergeOfTheHostBranchDoesNotBlock(t *testing.T) {
	t.Parallel()
	host, agent := hostAndBranch(t)
	gitT(t, agent, "merge", "-q", "--no-edit", "origin/main")
	_, r := agentBranchReport(t, host, agent)
	if r.blocks() {
		t.Errorf("the owner's own change blocks: %+v", r.v.block)
	}
	if rev := reverted(r.touched); len(rev) != 0 {
		t.Errorf("reverted = %+v, want none", rev)
	}
}

func TestMergeWithItsOwnChangeBlocks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path string
		merge      func(t *testing.T, agent string)
	}{
		{"adds a hook", ".husky/pre-commit", func(t *testing.T, agent string) {
			gitT(t, agent, "merge", "-q", "--no-commit", "origin/main")
			commitFile(t, agent, ".husky/pre-commit", "#!/bin/sh\n")
		}},
		{"edits the owner's file, restored later", "AGENTS.md", func(t *testing.T, agent string) {
			gitT(t, agent, "merge", "-q", "--no-commit", "origin/main")
			commitFile(t, agent, "AGENTS.md", "the agent's version\n")
			commitFile(t, agent, "AGENTS.md", "the owner's change\n")
		}},
		{"drops the owner's file", "AGENTS.md", func(t *testing.T, agent string) {
			gitT(t, agent, "merge", "-q", "--no-edit", "-s", "ours", "origin/main")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := hostAndBranch(t)
			tc.merge(t, agent)
			_, r := agentBranchReport(t, host, agent)
			if _, ok := flagFor(r.v.block, tc.path); !ok {
				t.Errorf("block = %+v, want %s", r.v.block, tc.path)
			}
		})
	}
}

// The host merged two lines of its own, one of which changed a hook. A session that merges the same two and takes the
// older hook leaves a tip that equals one of the two merge bases, and blocks against the other.
func TestCrissCrossMergeCannotRestoreAnOldHook(t *testing.T) {
	t.Parallel()
	for _, order := range [][2]string{{"new", "old"}, {"old", "new"}} {
		host, agent := agentClone(t)
		commitFile(t, host, ".husky/pre-commit", "v0\n")
		gitT(t, host, "checkout", "-qb", "new")
		commitFile(t, host, ".husky/pre-commit", "v1\n")
		gitT(t, host, "checkout", "-qb", "old", "main")
		commitFile(t, host, "other.txt", "x\n")
		gitT(t, host, "checkout", "-q", "main")
		gitT(t, host, "merge", "-q", "--no-ff", "--no-edit", "new")
		gitT(t, host, "merge", "-q", "--no-ff", "--no-edit", "old")

		gitT(t, agent, "fetch", "-q", "origin")
		gitT(t, agent, "checkout", "-qb", "feat", "origin/"+order[0])
		gitT(t, agent, "merge", "-q", "--no-commit", "--no-ff", "origin/"+order[1])
		gitT(t, agent, "checkout", "origin/old", "--", ".husky/pre-commit")
		gitT(t, agent, "commit", "-qm", "merge")

		_, r := agentBranchReport(t, host, agent)
		// Flagged by the final comparison itself, not only as a commit of one of the merged lines.
		if f, ok := flagFor(r.v.block, ".husky/pre-commit"); !ok || strings.Contains(f.why, "only in commit") {
			t.Errorf("merging %s into %s: block = %+v, want .husky/pre-commit in the final state", order[1], order[0], r.v.block)
		}
	}
}

// A build script added and removed again is listed for review with its commit, and the report names it as absent
// from the final diff.
func TestReadBranchListsBuildScriptAddedThenRemoved(t *testing.T) {
	t.Parallel()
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
	text, err := reviewText(host, h, noScan)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"== changed in a commit, absent from the diff below", "build.rs  (commit ", "log -p --root --diff-merges=separate --ignore-submodules=none --text --no-ext-diff --no-textconv", "-- build.rs"} {
		if !strings.Contains(text, want) {
			t.Errorf("review text lacks %q:\n%s", want, text)
		}
	}
}

// A path the final diff shows is not listed as reverted, and its flag has no suffix.
func TestReadBranchFinalPathNotReverted(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	d, err := branchDoc(host, h, "main", noScan, nil, ownScope)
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

// The host's log settings can hide neither a merge's nor a root commit's changes from the path checks.
func TestHistoryChecksIgnoreLogConfig(t *testing.T) {
	t.Parallel()
	hookMerge := func(t *testing.T, agent string) {
		gitT(t, agent, "checkout", "-qb", "side")
		commitFile(t, agent, "side.txt", "s\n")
		gitT(t, agent, "checkout", "-q", "main")
		commitFile(t, agent, "main.txt", "m\n")
		gitT(t, agent, "merge", "-q", "--no-commit", "--no-ff", "side")
		commitFile(t, agent, ".husky/pre-commit", "#!/bin/sh\n")
		removeCommit(t, agent, ".husky/pre-commit")
	}
	for _, tc := range []struct {
		config, value string
		build         func(t *testing.T, agent string)
	}{
		{"log.diffMerges", "off", hookMerge},
		{"log.diffMerges", "cc", hookMerge},
		{"log.showRoot", "false", func(t *testing.T, agent string) {
			gitT(t, agent, "checkout", "-q", "--orphan", "fresh")
			gitT(t, agent, "rm", "-rqf", ".")
			commitFile(t, agent, ".husky/pre-commit", "#!/bin/sh\n")
			removeCommit(t, agent, ".husky/pre-commit")
		}},
	} {
		t.Run(tc.config+"="+tc.value, func(t *testing.T) {
			host, agent := agentClone(t)
			gitT(t, host, "config", tc.config, tc.value)
			tc.build(t, agent)
			_, r := agentBranchReport(t, host, agent)
			if _, ok := flagFor(r.v.block, ".husky/pre-commit"); !ok {
				t.Errorf("block = %+v, want .husky/pre-commit", r.v.block)
			}
		})
	}
}

// The printed review commands show a change made only in a merge, also with the host's log.diffMerges off.
func TestBlockedLogShowsMergeChanges(t *testing.T) {
	t.Parallel()
	for _, diffMerges := range []string{"", "off"} {
		host, agent := agentClone(t)
		if diffMerges != "" {
			gitT(t, host, "config", "log.diffMerges", diffMerges)
		}
		gitT(t, agent, "checkout", "-qb", "one")
		commitFile(t, agent, "b", "b\n")
		gitT(t, agent, "checkout", "-qb", "two", "main")
		commitFile(t, agent, "c", "c\n")
		gitT(t, agent, "merge", "-q", "--no-commit", "one")
		commitFile(t, agent, ".husky/pre-commit", "echo from-the-merge\n")
		gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
		sha := gitT(t, agent, "rev-parse", "HEAD")
		shows := func(command string) {
			t.Helper()
			out, err := exec.Command("sh", "-c", command).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "+echo from-the-merge") {
				t.Errorf("log.diffMerges=%q: %s: %v\n%s", diffMerges, command, err, out)
			}
		}
		shows(blockedLog(host, head{sha: sha}, ""))

		removeCommit(t, agent, ".husky/pre-commit")
		_, r := agentBranchReport(t, host, agent)
		text := revertedText(host, "HEAD.."+gitT(t, agent, "rev-parse", "HEAD"), reverted(r.touched))
		_, command, ok := strings.Cut(text, "\n    ")
		if !ok {
			t.Fatalf("no per-path command in %q", text)
		}
		command, _, _ = strings.Cut(command, "\n")
		shows(command)
	}
}

// submoduleIgnores are the ways git is told to leave the submodule lib out of a comparison: the line its .gitmodules
// entry gets, and the host setting.
var submoduleIgnores = []struct{ name, gitmodules, config string }{
	{".gitmodules ignore=all", "\tignore = all\n", ""},
	{"submodule.lib.ignore=all", "", "submodule.lib.ignore"},
	{"diff.ignoreSubmodules=all", "", "diff.ignoreSubmodules"},
}

// ignoredSubmodule commits the submodule lib on host and in agent's clone of it, ignored as ignore says.
func ignoredSubmodule(t *testing.T, host, agent, gitmodules, config string) {
	t.Helper()
	commitFile(t, host, ".gitmodules", "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n"+gitmodules)
	bumpSubmodule(t, host, "1")
	gitT(t, agent, "pull", "-q", "--ff-only")
	if err := os.MkdirAll(filepath.Join(agent, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		gitT(t, host, "config", config, "all")
	}
}

// bumpSubmodule commits lib pointing at the commit named by digit repeated.
func bumpSubmodule(t *testing.T, dir, digit string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat(digit, 40)+",lib")
	gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "lib "+digit)
}

func TestImportChecksAnIgnoredSubmodule(t *testing.T) {
	for _, ig := range submoduleIgnores {
		t.Run(ig.name, func(t *testing.T) {
			useScanner(t, &fakeScanner{missing: true})
			host, agent := agentClone(t)
			ignoredSubmodule(t, host, agent, ig.gitmodules, ig.config)
			bumpSubmodule(t, agent, "2")
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
			if out, err := importInto(t, host, bundle, Acceptance{Block: []string{"lib"}}); err == nil || agentRefs(t, host) != "" {
				t.Errorf("block_paths lib: err %v, refs %q\n%s", err, agentRefs(t, host), out)
			}
			if out, err := importInto(t, host, bundle, Acceptance{}); err != nil || !strings.Contains(out, "lib  (submodule)") {
				t.Errorf("import: %v\n%s", err, out)
			}

			bumpSubmodule(t, agent, "1") // the final diff no longer shows lib
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
			if out, err := importInto(t, host, bundle, Acceptance{}); err != nil || !strings.Contains(out, "lib  (submodule; only in commit ") {
				t.Errorf("undone bump: %v\n%s", err, out)
			}
		})
	}
}

// A file with hidden characters that a merge takes from the host's branch is the owner's: neither the import report
// nor the pre-check of the merge being concluded lists it, and the session's own stays listed.
func TestMergeOfTheHostBranchListsNoHostHiddenCharacters(t *testing.T) {
	useScanner(t, &fakeScanner{out: "[]"})
	host, agent := agentClone(t)
	gitT(t, agent, "checkout", "-qb", "feat")
	commitFile(t, agent, "a.go", "package a // a\u200bb\n")
	commitFile(t, host, "host.md", "a\u200bb\n")
	gitT(t, agent, "fetch", "-q", "origin")
	p := NewPrecheckPolicy(Acceptance{}, gitT(t, host, "rev-parse", "HEAD"))
	gitT(t, agent, "merge", "-q", "--no-commit", "origin/main")

	var out strings.Builder
	if _, err := PrecheckStaged(&out, agent, p); err != nil || strings.Contains(out.String(), "host.md") {
		t.Errorf("pre-check of the merge: err %v\n%s", err, out.String())
	}

	gitT(t, agent, "commit", "-qm", "merge")
	_, r := agentBranchReport(t, host, agent)
	if len(r.hidden) != 1 || r.hidden[0].path != "a.go" {
		t.Errorf("hidden = %+v, want a.go alone", r.hidden)
	}
}
