package repo

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// SeedCheck decides whether the history h may leave the host: its error stops the seed or sync that would carry it.
type SeedCheck func(ctx context.Context, h SeedHistory) error

// SeedHistory is every commit a seed or sync carries, whichever ref of the bundle brings it.
type SeedHistory struct {
	GitDir string // where git reads the commits; their history is cut there as the seed's is
	Host   string // where git reads the seeded branches' history before those cuts too
	// WorkCommit is the temporary commit of the host's uncommitted changes among the commits; "" for none.
	WorkCommit string
	Cut        map[string]bool // the commits cut from their parents: the seed holds all of their trees
	Parts      []HistoryPart
}

// HistoryPart is commits of the repo itself, newest first, or those of one submodule. Each commit is in one part.
type HistoryPart struct {
	Submodule string // the submodule's path; "" for the repo itself
	Commits   []string
}

// WithCheck is s with a check that MakeBundle runs on exactly the history it is about to write; nil checks nothing.
func (s SeedSource) WithCheck(check SeedCheck) SeedSource {
	s.check = nil
	if check != nil {
		s.check = &check
	}
	return s
}

// CheckSeed runs src's check on the history a bundle of src would hold now, and makes no bundle.
func CheckSeed(ctx context.Context, repo string, src SeedSource) error {
	if src.check == nil {
		return nil
	}
	p, err := src.pack(ctx, repo)
	if err != nil {
		return err
	}
	defer p.remove()
	return src.runCheck(ctx, p)
}

func (s SeedSource) runCheck(ctx context.Context, p seedPack) error {
	if s.check == nil {
		return nil
	}
	h, err := p.history(ctx)
	if err != nil {
		return err
	}
	return (*s.check)(ctx, h)
}

// seedPack is what a bundle is made of: refs, with their history in the repository dir.
type seedPack struct {
	dir     string
	scratch bool // dir is a borrowing store of the pack's own, whose refs nothing else moves
	host    string
	work    string
	refs    []Tag
	subs    []submodule
}

func (p seedPack) remove() {
	if p.scratch {
		_ = os.RemoveAll(p.dir)
	}
}

// pack resolves what a bundle of s holds: its Tips, the tags merged into them, and the submodules the host has at the
// commit those tips record (SubmoduleRefs). With a depth, or when repo is a shallow clone, the history is cut
// (cutHistory). The caller removes the pack; an error leaves none.
func (s SeedSource) pack(ctx context.Context, repo string) (seedPack, error) {
	from := s.gitDir(repo)
	p := seedPack{dir: from, host: from}
	if s.work != nil {
		p.work = s.work.commit
	}
	subs, err := readSubmodules(ctx, repo, from, s.Tips())
	if err != nil {
		return p, err
	}
	p.subs = subs.held
	heads, err := s.heads(ctx, from)
	if err != nil {
		return p, err
	}
	own, err := CutsOf(ctx, from, objectsOf(heads))
	if err != nil {
		return p, err
	}
	if s.depth == 0 && len(own) == 0 && len(subs.held) == 0 {
		tags, err := TagsMergedInto(ctx, from, objectsOf(heads))
		p.refs = append(tags, heads...)
		return p, err
	}
	if p.dir, err = borrowingStore(ctx, from); err != nil {
		return p, err
	}
	p.scratch = true
	if p.refs, err = s.fillStore(ctx, from, p.dir, heads, own, subs); err != nil {
		p.remove()
	}
	return p, err
}

// fillStore gives the bare repository store the refs of a bundle of heads, s's Tips in from, and of the submodules subs.
func (s SeedSource) fillStore(ctx context.Context, from, store string, heads []Tag, own []string, subs submoduleSet) ([]Tag, error) {
	refs, err := s.storeRefs(ctx, from, store, heads, own)
	if err != nil {
		return nil, err
	}
	commits, shallow, err := subs.lend(ctx, store)
	if err != nil {
		return nil, err
	}
	var more []Tag
	for _, c := range commits {
		more = append(more, Tag{c, SubmoduleRefs + c})
	}
	for _, c := range shallow {
		more = append(more, Tag{c, ShallowRefs + c})
	}
	return append(refs, more...), writeRefs(ctx, store, more)
}

// heads is s's Tips and the commits they name in from.
func (s SeedSource) heads(ctx context.Context, from string) ([]Tag, error) {
	var heads []Tag
	for _, t := range s.Tips() {
		c, err := commitOf(ctx, from, t)
		if err != nil {
			return nil, err
		}
		heads = append(heads, Tag{c, t})
	}
	return heads, nil
}

func objectsOf(refs []Tag) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Object
	}
	return out
}

// history lists the commits of p from all of its refs, since a cut (CutRefs, ShallowRefs) can bring commits that no
// branch reaches: git shows no parents of the cut before it.
func (p seedPack) history(ctx context.Context) (SeedHistory, error) {
	h := SeedHistory{GitDir: p.dir, Host: p.host, WorkCommit: p.work, Cut: map[string]bool{}}
	cuts, err := shallowCommits(ctx, p.dir)
	if err != nil {
		return h, err
	}
	for _, c := range cuts {
		h.Cut[c] = true
	}
	listed := map[string]bool{}
	add := func(submodule string, revs ...string) error {
		// A bundle holds the commits themselves, whatever refs/replace shows in their place.
		out, err := gitWith(ctx, p.dir, nil, strings.NewReader(strings.Join(revs, "\n")+"\n"), "--no-replace-objects", "rev-list", "--stdin")
		if err != nil {
			return sys.Errorf("cannot list the history of the seed")
		}
		commits := slices.DeleteFunc(strings.Fields(string(out)), func(c string) bool { return listed[c] })
		for _, c := range commits {
			listed[c] = true
		}
		if len(commits) > 0 {
			h.Parts = append(h.Parts, HistoryPart{submodule, commits})
		}
		return nil
	}
	own := slices.DeleteFunc(slices.Clone(p.refs), func(r Tag) bool {
		return strings.HasPrefix(r.Ref, SubmoduleRefs) || strings.HasPrefix(r.Ref, ShallowRefs)
	})
	if err := add("", objectsOf(own)...); err != nil || len(p.subs) == 0 {
		return h, err
	}
	for _, m := range p.subs {
		if err := add(m.path, m.commit); err != nil {
			return h, err
		}
	}
	return h, add("", objectsOf(p.refs)...) // whatever else the bundle would hold
}

// unmoved refuses the bundle at path when a ref moved since p read it: it could hold commits no check saw.
func (p seedPack) unmoved(ctx context.Context, path string) error {
	out, err := Git(ctx, p.dir, "bundle", "list-heads", path)
	if err != nil {
		return sys.Errorf("cannot read the bundle of the seed")
	}
	got, want := map[string]string{}, map[string]string{}
	for l := range strings.Lines(out) {
		object, ref, _ := strings.Cut(strings.TrimSuffix(l, "\n"), " ")
		got[ref] = object
	}
	for _, r := range p.refs {
		want[r.Ref] = r.Object
	}
	if !maps.Equal(got, want) {
		return sys.Errorf("a branch or tag of %s moved while emu read it; nothing was sent\n  fix: run the command again", p.host)
	}
	return nil
}
