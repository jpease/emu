package importer

import (
	"context"
	"strings"
	"sync"

	repopkg "github.com/jpease/emu/internal/repo"
)

// everyImported holds the imported refs of every workspace, refs/agent/<slug>/<branch>.
const everyImported = "refs/agent"

// Reads makes once the git reads that the tasks of one answer have in common (#248): each task repo's path, its
// imported refs and its checked-out tips. A ref that changes afterwards is not seen, so a Reads serves one answer and
// is never kept for the next. Not safe for concurrent use.
type Reads struct {
	roots map[string]func() (repopkg.Path, error)
	repos map[string]func() (repoRefs, error)
}

// repoRefs is one repo's refs as Reads took them: the imported heads by slug, and the checked-out tips.
type repoRefs struct {
	heads map[string][]head
	tips  hostTips
}

// NewReads is a Reads that has read nothing yet.
func NewReads() *Reads {
	return &Reads{roots: map[string]func() (repopkg.Path, error){}, repos: map[string]func() (repoRefs, error){}}
}

// Root is repopkg.ResolveRepo of arg.
func (r *Reads) Root(arg string) (repopkg.Path, error) {
	read, ok := r.roots[arg]
	if !ok {
		read = sync.OnceValues(func() (repopkg.Path, error) { return repopkg.ResolveRepo(context.Background(), arg) })
		r.roots[arg] = read
	}
	return read()
}

// BranchStates is BranchStates from the shared reads of repo.
func (r *Reads) BranchStates(repo string, slug repopkg.Slug, task *repopkg.TaskName, v Verification) ([]BranchStatus, error) {
	read, ok := r.repos[repo]
	if !ok {
		read = sync.OnceValues(func() (repoRefs, error) { return readRefs(repo) })
		r.repos[repo] = read
	}
	refs, err := read()
	if err != nil {
		return nil, err
	}
	return branchStates(repo, slug, task, v, refs.heads[slug.String()], refs.tips), nil
}

func readRefs(repo string) (repoRefs, error) {
	all, err := importedHeads(repo, everyImported)
	if err != nil {
		return repoRefs{}, err
	}
	refs := repoRefs{heads: map[string][]head{}}
	for _, h := range all {
		slug, branch, ok := strings.Cut(h.branch, "/")
		if ok {
			h.branch = branch
			refs.heads[slug] = append(refs.heads[slug], h)
		}
	}
	if len(refs.heads) > 0 {
		refs.tips = readTips(repo)
	}
	return refs, nil
}
