package emu

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// ls, rm and gc see a linked worktree's uncommitted work as work emu import has not brought back, until it is
// imported; a clean worktree inside the clone counts nothing.
func TestStatusCountsLinkedWorktrees(t *testing.T) {
	host, agent := agentClone(t)
	slug := repo.Slug{S: "s"}
	a := filepath.Join(agent, ".worktrees", "a")
	gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", a)
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
		t.Fatalf("clean worktree: %+v, want nothing to lose", got)
	}
	writeFile(t, a, "new.txt")
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{Dirty: true}) {
		t.Fatalf("dirty worktree: %+v, want uncommitted changes", got)
	}
	ws := workspace.Info{Kind: "container", Slug: slug}
	if err := workspace.Removable(ws, statusOfClone(t, host, agent, slug), false, "emu rm --force r"); err == nil {
		t.Error("rm would delete a workspace whose worktree holds uncommitted work")
	}

	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{}) {
		t.Errorf("after import: %+v, want nothing to lose", got)
	}
	writeFile(t, a, "later.txt")
	if got := statusOfClone(t, host, agent, slug); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("edit after import: %+v, want uncommitted changes", got)
	}
}

// The probe mounts the workspace elsewhere than the session did (/ws/<n> instead of /work), so a worktree git
// recorded under the session's path is read under the probe's.
func TestStatusFindsWorktreeUnderProbeMount(t *testing.T) {
	host, _ := agentClone(t)
	session, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(session, "repo")
	gitT(t, host, "clone", "-q", host, clone)
	wt := filepath.Join(session, "wt-a") // beside the clone: inside the container's /work volume
	gitT(t, clone, "worktree", "add", "-q", "-b", "wt/a", wt)
	writeFile(t, wt, "new.txt")

	probe := filepath.Join(t.TempDir(), "ws")
	if out, err := exec.Command("cp", "-a", session, probe).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}
	if err := os.RemoveAll(session); err != nil {
		t.Fatal(err)
	}
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	view, hv, err := readHost(context.Background(), root, repo.Slug{S: "s"}, "")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(wsscript.StatusScript, "/work/", session+"/")
	cmd := exec.Command("bash", "-c", script, "emu")
	cmd.Env = append(os.Environ(), "EMU_REPO="+filepath.Join(probe, "repo"))
	cmd.Stdin = strings.NewReader(strings.Join(hv, "\n") + "\n")
	out, err := cmd.Output()
	if got := workspace.ProbeOutcome(string(out), sys.StatusOf(err), view); got != (workspace.WorkState{Dirty: true}) {
		t.Errorf("status = %+v (%q), want the moved worktree's uncommitted changes", got, out)
	}
}
