package repo

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// CutRefs name, in a seed's bundle, the commits its history is cut at: their parents are left out, because of a depth
// (#448, DECISIONS D-733) or since the host's repo lacks them (D-760). git clone does not take such a bundle. wsscript's seed and sync list the commits in the clone's .git/shallow
// before they fetch.
const CutRefs = "refs/emu/cut/" // <commit>

// WithDepth is s with its history cut to depth commits (policy seed_depth), 0 for all of it. since is the host commit
// the clone was last seeded or synced at, "" for a new clone or an unknown one: a sync then sends every commit made since,
// so that the clone's history joins it.
func (s SeedSource) WithDepth(depth int, since string) SeedSource {
	s.depth, s.since = depth, since
	return s
}

// CutsOf is the commits of revs' history at which the repository git finds in gitDir is itself cut; none for a full one.
func CutsOf(ctx context.Context, gitDir string, revs []string) ([]string, error) {
	cuts, err := shallowCommits(ctx, gitDir)
	if err != nil || len(cuts) == 0 {
		return nil, err
	}
	held, err := historyOf(ctx, gitDir, revs)
	return slices.DeleteFunc(cuts, func(c string) bool { return !held[c] }), err
}

// historyOf is the commits that revs reach in gitDir.
func historyOf(ctx context.Context, gitDir string, revs []string) (map[string]bool, error) {
	out, err := Git(ctx, gitDir, append([]string{"rev-list"}, revs...)...)
	if err != nil {
		return nil, sys.Errorf("cannot list the history of the seed")
	}
	held := map[string]bool{}
	for _, c := range strings.Fields(out) {
		held[c] = true
	}
	return held, nil
}

// cutHistory cuts the history of the bare repository store, which borrows the objects of from, at what a bundle of tips
// holds, and returns the cuts as CutRefs: s's depth and, always, own, the commits from is cut at itself. A cut at the
// depth that lies behind another one is left out, since its ref would bring a commit the clone has no use for. One of
// cutsSince stays: the clone joins it to the commits it has.
func (s SeedSource) cutHistory(ctx context.Context, from, store string, tips []Tag, own []string) ([]Tag, error) {
	cuts, atDepth := own, false
	var joins []string // bundled commits that a cut hides in store
	if s.depth > 0 {
		var ok bool
		var err error
		cuts, joins, ok, err = s.cutsSince(ctx, from, tips, own)
		if err == nil && !ok {
			atDepth = true
			cuts, err = s.cutsAtDepth(ctx, from, tips)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := appendFile(filepath.Join(store, "shallow"), strings.Join(append(cuts, ""), "\n")); err != nil {
		return nil, err
	}
	if atDepth {
		held, err := historyOf(ctx, store, objectsOf(tips))
		if err != nil {
			return nil, err
		}
		cuts = slices.DeleteFunc(cuts, func(c string) bool { return !held[c] })
	}
	// joins are named like cuts but are not in store's shallow file: the clone has their parents, so it joins them.
	var refs []Tag
	for _, c := range slices.Concat(cuts, joins) {
		refs = append(refs, Tag{c, CutRefs + c})
	}
	slices.SortFunc(refs, func(a, b Tag) int { return strings.Compare(a.Ref, b.Ref) })
	return slices.Compact(refs), nil
}

// cutsAtDepth is the cuts that leave the first of tips, the seeded branch, s.depth commits of history. The base gets as
// many of its own. Where it meets the branch's history it goes on with that, and it never lengthens it.
func (s SeedSource) cutsAtDepth(ctx context.Context, from string, tips []Tag) ([]string, error) {
	cuts, held, err := s.shallowHistory(ctx, from, tips[0])
	if err != nil || len(tips) == 1 || held[tips[1].Object] {
		return cuts, err
	}
	more, _, err := s.shallowHistory(ctx, from, tips[1])
	for _, c := range more {
		if !held[c] {
			cuts = append(cuts, c)
		}
	}
	return cuts, err
}

// shallowHistory is the s.depth commits of tip's history as git fetch --depth counts them, and those of them it is cut
// at.
func (s SeedSource) shallowHistory(ctx context.Context, from string, tip Tag) (cuts []string, held map[string]bool, err error) {
	dir, err := borrowingStore(ctx, from)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := gitWith(ctx, dir, nil, nil, "fetch", "-q", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head",
		"--depth", strconv.Itoa(s.depth), from, "+"+tip.Ref+":refs/emu/tip"); err != nil {
		return nil, nil, sys.Errorf("cannot cut the history of the seed: %v", err)
	}
	if held, err = historyOf(ctx, dir, []string{"refs/emu/tip"}); err != nil {
		return nil, nil, err
	}
	cuts, err = shallowCommits(ctx, dir)
	return slices.DeleteFunc(cuts, func(c string) bool { return !held[c] }), held, err
}

// cutsSince is the cuts of a bundle that holds tips and every commit of theirs that s.since does not reach: those of
// them with a parent outside it, one of own among them, whose parents git does not show. joins is the parents a cut has
// among the bundled commits: git hides all parents of a cut, so the bundle names these too. ok is false when s.since
// says nothing about the clone.
func (s SeedSource) cutsSince(ctx context.Context, from string, tips []Tag, own []string) (cuts, joins []string, ok bool, err error) {
	if !ObjectID.MatchString(s.since) {
		return nil, nil, false, nil
	}
	if _, err := Git(ctx, from, "cat-file", "-e", s.since+"^{commit}"); err != nil {
		return nil, nil, false, nil // the host dropped it
	}
	args := []string{"rev-list", "--parents"}
	for _, t := range tips {
		args = append(args, t.Object)
	}
	out, err := Git(ctx, from, append(args, "^"+s.since)...)
	if err != nil {
		return nil, nil, false, sys.Errorf("cannot list the commits since %s", s.since)
	}
	parents := map[string][]string{}
	for l := range strings.Lines(out) {
		f := strings.Fields(l)
		parents[f[0]] = f[1:]
	}
	for _, t := range tips {
		if _, in := parents[t.Object]; !in {
			p, err := Git(ctx, from, "rev-list", "--parents", "--no-walk", t.Object)
			if err != nil {
				return nil, nil, false, sys.Errorf("cannot read commit %s", t.Object)
			}
			parents[t.Object] = strings.Fields(p)[1:]
		}
	}
	for _, c := range own {
		if _, in := parents[c]; in {
			cuts = append(cuts, c)
		}
	}
	for c, ps := range parents {
		var held []string
		for _, p := range ps {
			if _, in := parents[p]; in {
				held = append(held, p)
			}
		}
		if len(held) < len(ps) {
			cuts = append(cuts, c)
			joins = append(joins, held...)
		}
	}
	return cuts, joins, true, nil
}
