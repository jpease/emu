package workspace

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// SlugOf is the slug of the workspace name of the repo at root (DECISIONS D-725). It refuses a slug whose record names a
// repo at another path: that directory's own name and hash gave the same slug, and a linked worktree there passes
// Admit's check, since it shares the root commits.
func SlugOf(c *config.Config, root repo.Path, name repo.WorkspaceName) (repo.Slug, error) {
	parent, err := repo.SlugOf(root)
	if err != nil {
		return repo.Slug{}, err
	}
	slug := repo.NamedSlug(parent, name)
	if r, have := loadRecord(c, slug); have && repo.SlugAt(r.Repo) != parent {
		return repo.Slug{}, sys.Refuse(fmt.Sprintf("workspace %s already belongs to the repo at %s\n  give another --workspace NAME, or delete that workspace",
			slug, sys.SanitizeLine(r.Repo)), "emu rm "+slug.String())
	}
	return slug, nil
}

// NameOf is the name of the workspace slug, by its record; the zero name for a repo's own and a task's.
func NameOf(c *config.Config, slug repo.Slug) repo.WorkspaceName {
	r, _ := loadRecord(c, slug)
	return repo.NameIn(r.Repo, slug)
}

// Names are the named workspaces of the repo at root, by name: those with a record, and those removed since whose
// imported refs are still there.
func Names(ctx context.Context, c *config.Config, root repo.Path) ([]repo.WorkspaceName, error) {
	parent, err := repo.SlugOf(root)
	if err != nil {
		return nil, err
	}
	refs, err := repo.Git(ctx, root.String(), "for-each-ref", "--format=%(refname:lstrip=2)", "refs/agent/")
	if err != nil {
		return nil, sys.Errorf("cannot list the refs of %s", root)
	}
	var out []repo.WorkspaceName
	add := func(s repo.Slug) {
		if n, ok := repo.NameOfSlug(s, parent); ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, s := range NamedSlugs(c, parent) {
		add(s)
	}
	for ref := range strings.SplitSeq(refs, "\n") {
		s, _, _ := strings.Cut(ref, "/")
		add(repo.Slug{S: s})
	}
	slices.SortFunc(out, func(a, b repo.WorkspaceName) int { return strings.Compare(a.String(), b.String()) })
	return out, nil
}

// NamedSlugs are the slugs of the named workspaces with a record of the repo whose own slug is parent, in order.
func NamedSlugs(c *config.Config, parent repo.Slug) []repo.Slug {
	var out []repo.Slug
	for s, r := range LoadRecords(c) {
		if _, ok := repo.NameOfSlug(s, parent); ok && repo.SlugAt(r.Repo) == parent {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b repo.Slug) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// NoteOwn says that a command given no --workspace acts on the repo's own workspace when the repo at root has others.
func NoteOwn(ctx context.Context, c *config.Config, root repo.Path) {
	names, err := Names(ctx, c, root)
	if err != nil || len(names) == 0 {
		return // the command itself reports a repo it cannot read
	}
	own, err := repo.SlugOf(root)
	if err != nil {
		return
	}
	NoteNamed(own, names)
}

// NoteNamed is NoteOwn for the repo whose own slug is own and that has the workspaces names, at least one.
func NoteNamed(own repo.Slug, names []repo.WorkspaceName) {
	others := make([]string, len(names))
	for i, n := range names {
		others[i] = n.String()
	}
	sys.Note("using the repo's own workspace, %s\n  others, for --workspace: %s", own, strings.Join(others, ", "))
}
