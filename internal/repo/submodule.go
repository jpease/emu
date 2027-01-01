package repo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// A session has no route to fetch a submodule, so a seed also carries the commit each submodule is recorded at, from
// the host's own copy of it (#471, DECISIONS D-732). These refs name them in the seed's bundle, and wsscript's
// emu_submodules sets them up in the clone.
const (
	SubmoduleRefs = "refs/emu/submodule/" // <commit>: a commit a submodule is recorded at
	ShallowRefs   = "refs/emu/shallow/"   // <commit>: a commit whose parents the host's copy lacks
)

// gitlink is a submodule as a tree records it.
type gitlink struct{ path, commit string }

// submodule is a gitlink whose commit the host has, in the repository gitDir.
type submodule struct {
	gitlink
	gitDir string
}

// submoduleSet is the submodules some trees record. The lists of paths name each once.
type submoduleSet struct {
	held    []submodule
	missing []string // the host lacks the recorded commit
}

// readSubmodules is the submodules the trees of revs record, which git reads in gitDir, with the copies the work tree
// at repo has of them.
func readSubmodules(ctx context.Context, repo, gitDir string, revs []string) (submoduleSet, error) {
	var set submoduleSet
	seen := map[gitlink]bool{}
	for _, rev := range revs {
		links, err := gitlinks(ctx, gitDir, rev)
		if err != nil {
			return set, err
		}
		if len(links) == 0 {
			continue
		}
		names := submoduleNames(ctx, gitDir, rev)
		for _, l := range links {
			if seen[l] {
				continue
			}
			seen[l] = true
			if dir := submoduleCopy(ctx, repo, l, names[l.path]); dir != "" {
				set.held = append(set.held, submodule{l, dir})
			} else if !slices.Contains(set.missing, l.path) {
				set.missing = append(set.missing, l.path)
			}
		}
	}
	return set, nil
}

// paths is the path of each held submodule, once each.
func (s submoduleSet) paths() []string {
	var out []string
	for _, m := range s.held {
		if !slices.Contains(out, m.path) {
			out = append(out, m.path)
		}
	}
	return out
}

// nested is the paths of the submodules that the held ones record.
func (s submoduleSet) nested(ctx context.Context) []string {
	var out []string
	for _, m := range s.held {
		inner, err := gitlinks(ctx, m.gitDir, m.commit)
		if err != nil {
			continue // said by the bundle, which reads the same commit
		}
		for _, n := range inner {
			if p := m.path + "/" + n.path; !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// gitlinks is the submodules rev's tree records.
func gitlinks(ctx context.Context, gitDir, rev string) ([]gitlink, error) {
	tree, err := Git(ctx, gitDir, "ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return nil, sys.Errorf("cannot list the tree of %s in %s", rev, gitDir)
	}
	var links []gitlink
	for e := range strings.SplitSeq(tree, "\x00") {
		if meta, p, ok := strings.Cut(e, "\t"); ok && strings.HasPrefix(meta, "160000 commit ") {
			links = append(links, gitlink{p, strings.TrimPrefix(meta, "160000 commit ")})
		}
	}
	return links, nil
}

// submoduleNames is the name rev's .gitmodules gives the submodule at each path.
func submoduleNames(ctx context.Context, gitDir, rev string) map[string]string {
	// It fails when rev has no .gitmodules: none is named then.
	out, _ := Git(ctx, gitDir, "config", "-z", "--blob", rev+":.gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	names := map[string]string{}
	for e := range strings.SplitSeq(out, "\x00") {
		if key, p, ok := strings.Cut(e, "\n"); ok {
			names[p] = strings.TrimSuffix(strings.TrimPrefix(key, "submodule."), ".path")
		}
	}
	return names
}

// submoduleCopy is the git directory of the host's copy of submodule l, called name, that holds l's commit; "" for
// none. It is the one of the checked-out submodule, or the one git keeps under modules/ in the git directory. A
// .gitmodules can come from a session, so a name that leaves modules/ names nothing.
func submoduleCopy(ctx context.Context, repo string, l gitlink, name string) string {
	var dirs []string
	if _, err := os.Lstat(filepath.Join(repo, l.path, ".git")); err == nil {
		dirs = append(dirs, filepath.Join(repo, l.path))
	}
	if name != "" && filepath.IsLocal(name) {
		for _, d := range []string{"--git-dir", "--git-common-dir"} {
			if out, err := Git(ctx, repo, "rev-parse", "--path-format=absolute", d); err == nil {
				dirs = append(dirs, filepath.Join(strings.TrimSuffix(out, "\n"), "modules", name))
			}
		}
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); err != nil {
			continue
		}
		dir, err := Git(ctx, d, "rev-parse", "--path-format=absolute", "--git-dir")
		if dir = strings.TrimSuffix(dir, "\n"); err != nil {
			continue
		}
		// A directory that is no repository of its own would answer for the one around it.
		if own, err := Git(ctx, repo, "rev-parse", "--path-format=absolute", "--git-dir"); err != nil || strings.TrimSuffix(own, "\n") == dir {
			continue
		}
		if _, err := Git(ctx, dir, "cat-file", "-e", l.commit+"^{commit}"); err == nil {
			return dir
		}
	}
	return ""
}

// SubmoduleStore is a bare repository that borrows the objects of a repo and of its submodules.
type SubmoduleStore struct {
	Dir     string
	Commits []string // the commits the submodules are recorded at
	Shallow []string // the commits of their history whose parents the host's copies lack
}

// Remove deletes the store.
func (s SubmoduleStore) Remove() {
	if s.Dir != "" {
		_ = os.RemoveAll(s.Dir)
	}
}

// BorrowSubmodules makes a SubmoduleStore for the submodules that the trees of revs in gitDir record and the work tree
// at repo has a copy of. Dir is "" when there are none.
func BorrowSubmodules(ctx context.Context, repo, gitDir string, revs []string) (SubmoduleStore, error) {
	set, err := readSubmodules(ctx, repo, gitDir, revs)
	if err != nil || len(set.held) == 0 {
		return SubmoduleStore{}, err
	}
	dir, err := borrowingStore(ctx, gitDir)
	if err != nil {
		return SubmoduleStore{}, err
	}
	s := SubmoduleStore{Dir: dir}
	if s.Commits, s.Shallow, err = set.lend(ctx, dir); err != nil {
		s.Remove()
	}
	return s, err
}

// borrowingStore is a new bare repository that borrows the objects of the one git finds in gitDir. The caller removes
// it.
func borrowingStore(ctx context.Context, gitDir string) (string, error) {
	dir, err := os.MkdirTemp("", "emu-seed-")
	if err != nil {
		return "", err
	}
	if err := InitBorrowing(ctx, gitDir, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// lend lets the bare repository dir borrow the objects of the held submodules too. commits are those they are recorded
// at, and shallow those of their history whose parents the host's copies lack. A copy can be cut on a branch of its own
// too, which is no part of the seed.
func (s submoduleSet) lend(ctx context.Context, dir string) (commits, shallow []string, err error) {
	if len(s.held) == 0 {
		return nil, nil, nil
	}
	borrowed, lent := "", map[string]bool{}
	for _, m := range s.held {
		if !slices.Contains(commits, m.commit) {
			commits = append(commits, m.commit)
		}
		if lent[m.gitDir] {
			continue
		}
		lent[m.gitDir] = true
		objects, err := Git(ctx, m.gitDir, "rev-parse", "--path-format=absolute", "--git-path", "objects")
		if err != nil {
			return nil, nil, sys.Errorf("cannot find the objects of submodule %s", sys.SanitizeLine(m.path))
		}
		borrowed += strings.TrimSuffix(objects, "\n") + "\n"
		cut, err := shallowCommits(ctx, m.gitDir)
		if err != nil {
			return nil, nil, err
		}
		shallow = append(shallow, cut...)
	}
	if err := appendFile(filepath.Join(dir, "objects", "info", "alternates"), borrowed); err != nil {
		return nil, nil, err
	}
	// Without the cuts git would look for the parents the host's copies lack.
	if err := appendFile(filepath.Join(dir, "shallow"), strings.Join(append(shallow, ""), "\n")); err != nil {
		return nil, nil, err
	}
	// Read in dir, where a cut of one copy also cuts the history of another copy of the same submodule.
	if shallow, err = CutsOf(ctx, dir, commits); err != nil {
		return nil, nil, err
	}
	slices.Sort(shallow)
	return commits, slices.Compact(shallow), nil
}

// shallowCommits is the commits at which the history in gitDir is cut; none for a full one.
func shallowCommits(ctx context.Context, gitDir string) ([]string, error) {
	file, err := Git(ctx, gitDir, "rev-parse", "--path-format=absolute", "--git-path", "shallow")
	if err != nil {
		return nil, sys.Errorf("cannot find the git directory %s", gitDir)
	}
	b, err := os.ReadFile(strings.TrimSuffix(file, "\n"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return strings.Fields(string(b)), err
}

func appendFile(file, text string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}
