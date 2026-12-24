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
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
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

// nestedRepo makes a git repository of its own at dir, holding a file only it has, committed there or not.
func nestedRepo(t *testing.T, dir string, commit bool) {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init %q: %v\n%s", dir, err, out)
	}
	writeFile(t, dir, "only-copy.txt")
	if commit {
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-qm", "x")
	}
}

// A repository nested in the workspace is never brought back, so ls, rm and gc keep reporting it, before and after an
// import; one in an ignored directory, a linked worktree and a submodule that was not checked out are none.
func TestStatusCountsNestedRepos(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	ignore := func(t *testing.T, agent, rules string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(agent, ".gitignore"), []byte(rules), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	at := func(name string, commit bool) func(*testing.T, string) {
		return func(t *testing.T, agent string) { nestedRepo(t, filepath.Join(agent, name), commit) }
	}
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, agent string)
		nested int
	}{
		{"no commit", at("scratch", false), 1},
		{"with commits", at("scratch", true), 1},
		{"spaces and brackets", at("a dir/scr[1]", false), 1},
		{"quotes, newline and leading dash", at("-d 'q\"\nx", true), 1},
		{"un-ignored by the repo", func(t *testing.T, agent string) {
			ignore(t, agent, "!scratch/\n")
			nestedRepo(t, filepath.Join(agent, "scratch"), false)
		}, 1},
		{"in a linked worktree", func(t *testing.T, agent string) {
			wt := filepath.Join(agent, ".worktrees", "a")
			gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", wt)
			nestedRepo(t, filepath.Join(wt, "scratch"), false)
		}, 1},
		{"committed gitlink", func(t *testing.T, agent string) {
			nestedRepo(t, filepath.Join(agent, "scratch"), true)
			gitT(t, agent, "add", "scratch")
			gitT(t, agent, "commit", "-qm", "link")
		}, 1},
		{"in an ignored directory", func(t *testing.T, agent string) {
			ignore(t, agent, "ignored/\n")
			nestedRepo(t, filepath.Join(agent, "ignored", "scratch"), true)
		}, 0},
		{"linked worktree un-ignored by the repo", func(t *testing.T, agent string) {
			ignore(t, agent, "!.worktrees/*\n")
			gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", filepath.Join(agent, ".worktrees", "a"))
		}, 0},
		{"gitlink without a checkout", func(t *testing.T, agent string) {
			gitT(t, agent, "update-index", "--add", "--cacheinfo", "160000,"+gitT(t, agent, "rev-parse", "HEAD")+",sub")
			gitT(t, agent, "commit", "-qm", "link")
			if err := os.Mkdir(filepath.Join(agent, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			slug := repo.Slug{S: "s"}
			writeFile(t, agent, "work.txt")
			tc.setup(t, agent)

			before := statusOfClone(t, host, agent, slug)
			if before.Unknown != "" || !before.Dirty || before.Nested != tc.nested {
				t.Fatalf("before import: %+v, want uncommitted changes and %d nested", before, tc.nested)
			}
			bundle, err := runExport(t, agent)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			after := statusOfClone(t, host, agent, slug)
			if after != (workspace.WorkState{Nested: tc.nested}) {
				t.Fatalf("after import: %+v, want only %d nested", after, tc.nested)
			}
			ws := workspace.Info{Kind: "container", Slug: slug}
			if err := workspace.Removable(ws, after, false, "emu rm --force r"); (err != nil) != (tc.nested > 0) {
				t.Errorf("removable after import: %v", err)
			}
		})
	}
}

// The probe mounts the workspace elsewhere than the session did (/ws/<n> instead of /work), so a worktree git
// recorded under the session's path is read under the probe's.
func TestStatusFindsWorktreeUnderProbeMount(t *testing.T) {
	t.Parallel()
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
