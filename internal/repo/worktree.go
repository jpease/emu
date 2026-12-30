package repo

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// worktreeGitTimeout bounds each git command a worktree check runs: small metadata reads.
const worktreeGitTimeout = 10 * time.Second

// LinkedCommonDir is the common git directory of the linked worktree at root, symlinks resolved. ok is false when
// root is not a linked worktree: only a linked worktree (or a submodule) has a .git file, a main worktree's .git is a
// directory, so most repos stop here without running git. The .git file is the worktree's own claim: ListsWorktree
// checks it against the repo it names (DECISIONS D-115).
func LinkedCommonDir(ctx context.Context, root string) (string, bool) {
	if fi, err := os.Lstat(filepath.Join(root, ".git")); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	out, err := worktreeGit(ctx, root, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", false
	}
	common := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	if common, err = filepath.EvalSymlinks(common); err != nil {
		return "", false
	}
	return common, true
}

// IsRoot reports whether dir, its symlinks resolved, is the root of a repo: a main checkout, a linked worktree, a
// submodule, or a directory whose .git is a bare repo with linked worktrees. Only a .git file needs git to answer. A
// .git that cannot be read counts as one.
func IsRoot(ctx context.Context, dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git", "HEAD"))
	if !errors.Is(err, syscall.ENOTDIR) {
		return !errors.Is(err, fs.ErrNotExist)
	}
	top, err := worktreeGit(ctx, dir, "rev-parse", "--show-toplevel")
	return err == nil && strings.TrimSuffix(top, "\n") == dir
}

// ListsWorktree reports whether `git worktree list` in main names the worktree at realRoot (symlinks resolved).
func ListsWorktree(ctx context.Context, main, realRoot string) bool {
	out, err := worktreeGit(ctx, main, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		path, ok := strings.CutPrefix(sc.Text(), "worktree ")
		if !ok {
			continue
		}
		if r, err := filepath.EvalSymlinks(path); err == nil && r == realRoot {
			return true
		}
	}
	return false
}

// MainCheckout is the main checkout of the linked worktree at root, symlinks resolved, by D-115's checks: root's .git
// is a file, its common git directory is exactly <main>/.git, and git worktree list in main names root. ok is false
// for anything else: a main checkout, a submodule, a worktree of a bare repo, and a directory whose .git file names a
// repo that does not list it.
func MainCheckout(ctx context.Context, root Path) (Path, bool) {
	common, ok := LinkedCommonDir(ctx, root.String())
	if !ok || filepath.Base(common) != ".git" {
		return Path{}, false
	}
	main := filepath.Dir(common)
	realRoot, err := filepath.EvalSymlinks(root.String())
	if err != nil || realRoot == main || !ListsWorktree(ctx, main, realRoot) {
		return Path{}, false
	}
	return Path{Root: main}, true
}

// worktreeGit runs a read-only git command in dir, bounded, with hooks and fsmonitor off; stderr is dropped, as a
// failure only means no match.
func worktreeGit(ctx context.Context, dir string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), worktreeGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	out, err := sys.OutputCmd(ctx, cmd)
	return string(out), err
}
