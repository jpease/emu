package emu

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// runSync runs the workspace's sync script on clone with the bundle of src from host and env added.
func runSync(t *testing.T, host, clone string, src repo.SeedSource, env ...string) ([]byte, error) {
	t.Helper()
	sb := filepath.Join(t.TempDir(), "sync.bundle")
	if err := repo.MakeBundle(context.Background(), host, src, sb); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", strings.NewReplacer("/work/repo", clone, "/in/sync.bundle", sb).Replace(wsscript.SyncScript))
	cmd.Env = append(append(os.Environ(), "REFSPEC="+src.Refspec(), "BASE_REFSPEC="+src.BaseRefspec()), env...)
	return cmd.CombinedOutput()
}

// A sync with RESET (emu task send --base) moves the clone's checked-out branch, work tree and index to the host
// branch's commit, keeping uncommitted changes and untracked files as a stash entry, an untracked file at a path the
// commit tracks included, and ignored files where they are; a commit the bundle does not hold, or a RESET that is not
// a full object name, resets nothing.
func TestSyncResetMovesTheCheckedOutBranch(t *testing.T) {
	host, _ := agentClone(t)
	feature := repo.BranchName{Name: "feature"}
	gitT(t, host, "checkout", "-qb", "feature")
	writeFile(t, host, "a.txt")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "feature work")
	src, err := repo.ResolveSeedSource(context.Background(), host, &feature)
	if err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	writeFile(t, clone, "b.txt")
	gitT(t, clone, "add", "b.txt")
	gitT(t, clone, "commit", "-qm", "the agent's work")
	if err := os.WriteFile(filepath.Join(clone, "a.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The agent's untracked file at a path the host's commit tracks, and an ignored one.
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("the agent's draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, ".git", "info", "exclude"), []byte("build.out\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, clone, "build.out")

	// The host squashes the work into a branch of its own.
	gitT(t, host, "checkout", "-q", "-b", "landed", "main")
	writeFile(t, host, "a.txt")
	writeFile(t, host, "b.txt")
	writeFile(t, host, "new.txt")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "squash")
	landed := repo.BranchName{Name: "landed"}
	lsrc, err := repo.ResolveSeedSource(context.Background(), host, &landed)
	if err != nil {
		t.Fatal(err)
	}
	commit := gitT(t, host, "rev-parse", "landed")

	if out, err := runSync(t, host, clone, lsrc, "RESET="+strings.Repeat("1", 40)); err == nil {
		t.Errorf("a reset to a commit the bundle lacks succeeded:\n%s", out)
	}
	for _, bad := range []string{commit[:12], "HEAD~1", strings.ToUpper(commit), commit + " --hard"} {
		if out, err := runSync(t, host, clone, lsrc, "RESET="+bad); err == nil || !strings.Contains(string(out), "not a commit's full object name") {
			t.Errorf("RESET=%q: %v\n%s; want it refused", bad, err, out)
		}
	}
	if gitT(t, clone, "log", "-1", "--format=%s") != "the agent's work" || gitT(t, clone, "stash", "list") != "" {
		t.Fatal("a failed reset moved the branch or stashed")
	}
	out, err := runSync(t, host, clone, lsrc, "RESET="+commit)
	if err != nil {
		t.Fatalf("sync with a reset: %v\n%s", err, out)
	}
	if got := gitT(t, clone, "symbolic-ref", "--short", "HEAD"); got != "feature" {
		t.Errorf("checked-out branch %q; want feature, moved", got)
	}
	if got := gitT(t, clone, "rev-parse", "HEAD"); got != commit || gitT(t, clone, "rev-parse", "refs/host/landed") != commit {
		t.Errorf("HEAD %s; want the host's landed commit %s, fetched as refs/host/landed", got, commit)
	}
	if got := gitT(t, clone, "status", "--porcelain", "--untracked-files=no"); got != "" {
		t.Errorf("tracked changes after the reset: %q", got)
	}
	if got := gitT(t, clone, "stash", "list"); !strings.Contains(got, "emu: uncommitted changes and untracked files before the reset to "+commit) {
		t.Errorf("stash list %q; want the uncommitted edit kept", got)
	}
	if got := gitT(t, clone, "show", "stash@{0}^3:new.txt"); got != "the agent's draft" {
		t.Errorf("the stash's untracked new.txt = %q; want the agent's draft kept", got)
	}
	if got := gitT(t, clone, "show", "stash@{0}:a.txt"); got != "edited" {
		t.Errorf("the stash's a.txt = %q; want the uncommitted edit", got)
	}
	if b, err := os.ReadFile(filepath.Join(clone, "new.txt")); err != nil || string(b) != "new.txt\n" {
		t.Errorf("new.txt after the reset = %q, %v; want the host's", b, err)
	}
	if _, err := os.Stat(filepath.Join(clone, "build.out")); err != nil {
		t.Errorf("ignored file gone: %v", err)
	}
	if !strings.Contains(string(out), "emu: reset feature to "+commit) {
		t.Errorf("sync output %q; want the reset named", out)
	}
}
