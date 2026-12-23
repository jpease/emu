package policy

import (
	"context"
	"maps"
	"path/filepath"
	"slices"

	"github.com/jpease/emu/internal/repo"
)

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

// TaskRepo is the repo whose tasks a command run in the work tree at root, the repo's resolved root, names (D-240):
// root's main checkout (repo.MainCheckout) when root is a linked worktree with no [repo] table of its own, else root.
// So the table that applies to a task is the same seen from the main checkout or from any worktree that reaches its
// tasks, and a worktree the owner gave a table of its own keeps its own tasks under that table.
func (p *Policy) TaskRepo(ctx context.Context, root repo.Path) repo.Path {
	if _, own := p.repos[filepath.Clean(root.String())]; own {
		return root
	}
	if main, ok := repo.MainCheckout(ctx, root); ok {
		return main
	}
	return root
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

// matchWorktree does worktreeTable's work, uncached. Its git runs are traced children; with no context to take a
// parent from (the table lookups are called from everywhere), their spans hang under the run's root.
func (p *Policy) matchWorktree(root string) string {
	ctx := context.Background()
	common, ok := repo.LinkedCommonDir(ctx, root)
	if !ok {
		return ""
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	for _, k := range slices.Sorted(maps.Keys(p.repos)) {
		if hasWorktree(ctx, k, common, realRoot) {
			return k
		}
	}
	return ""
}

// hasWorktree reports whether the repo at table is the main repo of the linked worktree at realRoot, whose common git
// directory is common: table/.git resolves to common, and the repo's own `git worktree list` names realRoot.
func hasWorktree(ctx context.Context, table, common, realRoot string) bool {
	g, err := filepath.EvalSymlinks(filepath.Join(table, ".git"))
	return err == nil && g == common && repo.ListsWorktree(ctx, table, realRoot)
}
