package emu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// workScript runs one of the workspace scripts against a scratch clone and HOME instead of /work/repo and
// /home/agent, returning stdout and stderr apart.
func workScript(t *testing.T, script, agent, home string, args ...string) (stdout, stderr string) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", strings.ReplaceAll(script, "/work/repo", agent), "emu"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("script %q: %v\n%s", args, err, errb.String())
	}
	return out.String(), errb.String()
}

func writeMiB(t *testing.T, dir, name string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Clean removes build output in each linked worktree as in the main work tree, each pattern anchored at the
// worktree's root, never a tracked path or source file, and the size measure counts what it removes. A worktree
// nested in the clone is left to its own pass.
func TestCleanCoversLinkedWorktrees(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, where string }{
		{"nested", ".worktrees/a"},
		{"sibling", "../wt-a"},
		{"nested under build output", "target/wt-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, agent := agentClone(t)
			home := t.TempDir()
			wt := filepath.Join(agent, tc.where)
			gitT(t, agent, "worktree", "add", "-q", "-b", "wt/a", wt)
			commitFile(t, wt, "src/lib.rs", "fn main() {}\n")
			commitFile(t, wt, "target/keep.txt", "v1\n")
			writeAll(t, wt, "new.rs", "web/node_modules/a/index.js", "src/target/mod.rs")
			writeMiB(t, wt, "target/debug/app")
			if tc.where != "target/wt-a" {
				writeMiB(t, agent, "target/debug/app")
			}
			args := repo.NewBuild([]repo.Lang{repo.LangRust, repo.LangNode}, nil).CleanArgs(false)

			size := func() sys.Size {
				t.Helper()
				out, _ := workScript(t, wsscript.SizeScript, agent, home, args...)
				n, err := driver.ParseKiB(out)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
			want := 2 * sys.MiB
			if tc.where == "target/wt-a" {
				want = sys.MiB // the clone's target/ holds the worktree, so only the worktree's own output counts
			}
			if got := size(); got < want || got >= want+sys.MiB {
				t.Errorf("size before clean = %s, want about %s", got, want)
			}

			_, stderr := workScript(t, wsscript.CleanScript, agent, home, args...)
			for _, gone := range []string{"target/debug/app", "web/node_modules"} {
				if exists(wt, gone) {
					t.Errorf("worktree %s survived clean", gone)
				}
			}
			if tc.where != "target/wt-a" && exists(agent, "target") {
				t.Error("clone target/ survived clean")
			}
			for _, kept := range []string{"src/lib.rs", "target/keep.txt", "new.rs", "src/target/mod.rs", ".git"} {
				if !exists(wt, kept) {
					t.Errorf("clean removed worktree %s", kept)
				}
			}
			if !exists(agent, "f.txt") {
				t.Error("clean removed the clone's f.txt")
			}
			if tc.where == "target/wt-a" && !strings.Contains(stderr, "holds a worktree") {
				t.Errorf("clean did not name the directory it kept for the worktree: %q", stderr)
			}
			if got := size(); got != 0 {
				t.Errorf("size after clean = %s, want 0", got)
			}
			if got := gitT(t, wt, "ls-files", "--deleted"); got != "" {
				t.Errorf("clean deleted tracked files in the worktree: %q", got)
			}
			if got := gitT(t, agent, "ls-files", "--deleted"); got != "" {
				t.Errorf("clean deleted tracked files in the clone: %q", got)
			}
		})
	}
}

// A worktree whose directory is gone is named, not skipped in silence, and the rest is still cleaned.
func TestCleanNamesUnreachableWorktree(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	home := t.TempDir()
	wt := filepath.Join(filepath.Dir(agent), "wt-gone")
	gitT(t, agent, "worktree", "add", "-q", "-b", "wt/gone", wt)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	writeMiB(t, agent, "target/debug/app")
	_, stderr := workScript(t, wsscript.CleanScript, agent, home, repo.NewBuild([]repo.Lang{repo.LangRust}, nil).CleanArgs(false)...)
	if !strings.Contains(stderr, "wt-gone") {
		t.Errorf("clean did not name the unreachable worktree: %q", stderr)
	}
	if exists(agent, "target") {
		t.Error("clone target/ survived clean")
	}
}
