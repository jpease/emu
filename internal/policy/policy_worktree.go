package policy

import (
	"bufio"
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// worktreeGitTimeout bounds each git command the worktree match runs: two small metadata reads.
const worktreeGitTimeout = 10 * time.Second

// table is the [repo] table that applies to root, the repo's resolved root; the zero settings when none does.
func (p *Policy) table(root string) settings {
	t, _, _ := p.repoTable(root)
	return t
}

// repoTable is the [repo] table that applies to root and the resolved path that table names: root's own table, else,
// when root is a linked worktree, its main worktree's (#182). ok is false when no table applies.
func (p *Policy) repoTable(root string) (t settings, path string, ok bool) {
	root = filepath.Clean(root)
	if t, ok := p.repos[root]; ok {
		return t, root, true
	}
	if path = p.worktreeTable(root); path == "" {
		return settings{}, "", false
	}
	return p.repos[path], path, true
}

// RepoTable is the resolved path of the [repo] table that applies to root, the repo's resolved root: root's own, or
// its main worktree's when root is a linked worktree with no table of its own. ok is false when none applies.
func (p *Policy) RepoTable(root string) (path string, ok bool) {
	_, path, ok = p.repoTable(root)
	return path, ok
}

// worktreeTable is the key of the table whose repo has root as a linked worktree, or "" when there is none. A
// worktree's .git is a file naming <main>/.git/worktrees/<name>, so a directory could carry a crafted one naming
// another repo's git directory; the table therefore applies only when root's common git directory is exactly the
// table's <path>/.git after symlinks are resolved, and that repo's own `git worktree list` names root. The answer is
// cached per root: one emu command looks the table up many times.
func (p *Policy) worktreeTable(root string) string {
	if len(p.repos) == 0 || !filepath.IsAbs(root) {
		return ""
	}
	p.wtMu.Lock()
	defer p.wtMu.Unlock()
	if k, ok := p.wtMatch[root]; ok {
		return k
	}
	k := p.matchWorktree(root)
	if p.wtMatch == nil {
		p.wtMatch = map[string]string{}
	}
	p.wtMatch[root] = k
	return k
}

// matchWorktree does worktreeTable's work, uncached.
func (p *Policy) matchWorktree(root string) string {
	// Only a linked worktree has a .git file; a main worktree's .git is a directory, so most repos stop here
	// without running git.
	if fi, err := os.Lstat(filepath.Join(root, ".git")); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	out, err := worktreeGit(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return ""
	}
	common := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	if common, err = filepath.EvalSymlinks(common); err != nil {
		return ""
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	for _, k := range slices.Sorted(maps.Keys(p.repos)) {
		if g, err := filepath.EvalSymlinks(filepath.Join(k, ".git")); err != nil || g != common {
			continue
		}
		if listsWorktree(k, realRoot) {
			return k
		}
	}
	return ""
}

// listsWorktree reports whether `git worktree list` in main names the worktree at realRoot (symlinks resolved).
func listsWorktree(main, realRoot string) bool {
	out, err := worktreeGit(main, "worktree", "list", "--porcelain")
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

// worktreeGit runs a read-only git command in dir, bounded, with hooks and fsmonitor off; stderr is dropped, as a
// failure only means no match. The run is a traced child; with no context to take a parent from (the table lookups
// are called from everywhere), its span hangs under the run's root.
func worktreeGit(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), worktreeGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	out, err := sys.OutputCmd(context.Background(), cmd)
	return string(out), err
}
