package importer

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// exportWithOutput is runExport keeping the script's output, which names the worktrees it could not export.
func exportWithOutput(t *testing.T, dir string, patterns ...string) (bundle, out string, err error) {
	t.Helper()
	bundle = filepath.Join(t.TempDir(), "export.bundle")
	script := strings.NewReplacer("/work/repo", dir).Replace(wsscript.ExportScript)
	f, err := os.Create(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var stderr bytes.Buffer
	cmd := exec.Command("bash", append([]string{"-c", script, "emu"}, patterns...)...)
	cmd.Stdout, cmd.Stderr = f, &stderr // the bundle is on stdout; out is the diagnostics
	err = cmd.Run()
	return bundle, stderr.String(), err
}

func headNames(hs []head) map[string]string {
	m := make(map[string]string, len(hs))
	for _, h := range hs {
		m[h.branch] = h.sha
	}
	return m
}

// A session's agents work in linked worktrees under the workspace: each one's uncommitted work reaches the host on
// its own branch, with build output left out, and its committed branch is imported like any other. A clean worktree
// adds nothing, and the main work tree does not commit the worktrees inside it.
func TestExportLinkedWorktrees(t *testing.T) {
	host, agent := agentClone(t)
	a, b := filepath.Join(agent, ".worktrees", "a"), filepath.Join(agent, ".worktrees", "b")
	gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", a)
	gitT(t, agent, "worktree", "add", "-q", "-b", "wt/b", b)
	commitFile(t, a, "done.txt", "committed\n")
	committed := gitT(t, a, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(a, "f.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeAll(t, a, "new.txt", "target/debug/out.bin")
	porcelain := gitT(t, a, "status", "--porcelain")

	bundle, out, err := exportWithOutput(t, agent, "target/")
	if err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	heads := headNames(exportedHeads(t, agent, bundle))
	wip, ok := heads[wsscript.WorktreeBranchPrefix+"a"]
	if !ok {
		t.Fatalf("no %sa among %v", wsscript.WorktreeBranchPrefix, heads)
	}
	for _, n := range []string{"emu-wip-export", wsscript.WorktreeBranchPrefix + "b"} {
		if _, ok := heads[n]; ok {
			t.Errorf("clean tree exported as %s", n)
		}
	}
	if heads["wt/a"] != committed {
		t.Errorf("wt/a = %s, want %s", heads["wt/a"], committed)
	}
	if got := gitT(t, agent, "rev-parse", wip+"^"); got != committed {
		t.Errorf("WIP parent = %s, want wt/a's tip %s", got, committed)
	}
	files := gitT(t, agent, "ls-tree", "-r", "--name-only", wip)
	if !strings.Contains(files, "new.txt") || strings.Contains(files, "target/") {
		t.Errorf("WIP tree = %q, want new.txt and no build output", files)
	}
	if got := gitT(t, agent, "show", wip+":f.txt"); got != "edited" {
		t.Errorf("WIP f.txt = %q, want the edit", got)
	}
	if got := gitT(t, a, "status", "--porcelain"); got != porcelain {
		t.Errorf("export changed the worktree: %q, was %q", got, porcelain)
	}

	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := gitT(t, host, "rev-parse", "refs/agent/s/wt/a"); got != committed {
		t.Errorf("imported wt/a = %s, want %s", got, committed)
	}
	if got := gitT(t, host, "show", "refs/agent/s/"+wsscript.WorktreeBranchPrefix+"a:new.txt"); got != "new.txt" {
		t.Errorf("imported worktree WIP new.txt = %q", got)
	}

	// Once the worktree is clean again, the next export drops its stale WIP branch.
	gitT(t, a, "add", "-A")
	gitT(t, a, "commit", "-qm", "finish")
	bundle, out, err = exportWithOutput(t, agent, "target/")
	if err != nil {
		t.Fatalf("second export: %v\n%s", err, out)
	}
	if _, ok := headNames(exportedHeads(t, agent, bundle))[wsscript.WorktreeBranchPrefix+"a"]; ok {
		t.Error("stale worktree WIP branch exported after the worktree was committed")
	}
}

// A worktree whose directory is gone (made outside the workspace) is named, its detached commits are still exported,
// and its metadata is pruned.
func TestExportMissingWorktree(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	gone := filepath.Join(t.TempDir(), "gone")
	gitT(t, agent, "worktree", "add", "-q", "--detach", gone)
	gitT(t, gone, "commit", "-q", "--allow-empty", "-m", "detached in a worktree")
	tip := gitT(t, gone, "rev-parse", "HEAD")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	bundle, out, err := exportWithOutput(t, agent)
	if err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	if !strings.Contains(out, "gone is not in the workspace") {
		t.Errorf("export output does not name the missing worktree: %q", out)
	}
	if got := headNames(exportedHeads(t, agent, bundle))[wsscript.WorktreeBranchPrefix+"gone"]; got != tip {
		t.Errorf("detached worktree HEAD exported as %q, want %s", got, tip)
	}
	if got := gitT(t, agent, "worktree", "list", "--porcelain"); strings.Contains(got, "gone") {
		t.Errorf("stale worktree metadata kept:\n%s", got)
	}
}

// A worktree that cannot be exported fails the export with its path named, never dropped silently.
func TestExportWorktreeFailureNamesPath(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	w := filepath.Join(agent, ".worktrees", "w")
	gitT(t, agent, "worktree", "add", "-q", "-b", "wt/w", w)
	writeFile(t, w, "new.txt")
	gitT(t, agent, "branch", strings.TrimSuffix(wsscript.WorktreeBranchPrefix, "/")) // its WIP branch cannot be written

	_, out, err := exportWithOutput(t, agent)
	if err == nil {
		t.Fatalf("export succeeded with an unexportable worktree:\n%s", out)
	}
	resolved, err := filepath.EvalSymlinks(w)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "cannot export worktree "+resolved) {
		t.Errorf("export output does not name %s: %q", resolved, out)
	}
}
