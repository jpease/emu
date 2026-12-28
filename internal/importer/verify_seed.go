package importer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// VerifySeedBaseFile is the file in a VerifySeed's directory that holds the commit of the policy base branch, when
// the policy names one.
const VerifySeedBaseFile = "base"

// VerifySeedTagsFile is the file in a VerifySeed's directory that lists the tags on the history of its Tips, as
// "<object> <refname>" lines; absent when there are none. A run gets them as a session's clone does (#470).
const VerifySeedTagsFile = "tags"

// VerifySeedSubmodulesFile is the file in a VerifySeed's directory that says it holds the submodules that the trees of its
// Tips record (repo.BorrowSubmodules), as a session's clone does (#471). It lists the commits whose parents the host
// lacks, one a line; absent when there are no submodules.
const VerifySeedSubmodulesFile = "submodules"

// VerifySeedCutsFile is the file in a VerifySeed's directory that lists the commits of its history whose parents the host
// repo, a shallow clone, lacks, one a line; absent when it lacks none. A run's checkout is cut there too (D-760).
const VerifySeedCutsFile = "cuts"

// VerifySeed is the object store the verify runs of one import (or one emu verify) start from, so a run is sent only
// the commits of its own branch rather than the repo's history. Dir is a host directory with objects/pack, one pack of
// the history of Tips, their tags and submodules, and the VerifySeed*File files; a backend mounts it read-only in the
// run, which names its objects/ as an alternate object store of the checkout. Tips are the commits whose history Dir
// holds: the host repo's HEAD and the policy base branch. A run sees exactly those histories, and its own branch's
// commits that are not in them.
type VerifySeed struct {
	Dir  string
	Tips []string
}

// verifySeed makes a VerifySeed once, when the first job that runs needs it, and removes it at the end of the import or
// emu verify that made it. A nil *verifySeed makes none (a job sent the whole history of its ref).
type verifySeed struct {
	mkdir func() (string, error)
	once  sync.Once
	seed  VerifySeed
	err   error
}

func newVerifySeed(mkdir func() (string, error)) *verifySeed {
	if mkdir == nil {
		mkdir = func() (string, error) { return os.MkdirTemp("", "emu-verify-seed-") }
	}
	return &verifySeed{mkdir: mkdir}
}

func (s *verifySeed) get(repo, base string) (VerifySeed, error) {
	if s == nil {
		return VerifySeed{}, nil
	}
	s.once.Do(func() { s.seed, s.err = BuildVerifySeed(repo, base, s.mkdir) })
	return s.seed, s.err
}

func (s *verifySeed) remove() {
	if s != nil && s.seed.Dir != "" {
		_ = os.RemoveAll(s.seed.Dir)
	}
}

// BuildVerifySeed packs the history of the host repo's HEAD (an unborn HEAD has none) and of the policy base branch
// base ("" for none; a base branch the repo lacks has none, and the backend refuses the run for it), with the tags on
// that history, into a new directory from mkdir. It runs git pack-objects on the host, which executes nothing
// from the repo, bounded like the other host-side git commands. On an error nothing is left behind.
func BuildVerifySeed(repo, base string, mkdir func() (string, error)) (seed VerifySeed, err error) {
	ctx := context.Background()
	var baseSHA string
	for _, ref := range []string{"HEAD", "refs/heads/" + base} {
		if ref == "refs/heads/" && base == "" {
			continue
		}
		out, gerr := repopkg.Git(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
		sha := strings.TrimSpace(out)
		if gerr != nil {
			continue
		}
		if ref != "HEAD" {
			baseSHA = sha
		}
		if !slices.Contains(seed.Tips, sha) {
			seed.Tips = append(seed.Tips, sha)
		}
	}
	if seed.Dir, err = mkdir(); err != nil {
		return VerifySeed{}, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(seed.Dir)
			seed = VerifySeed{}
		}
	}()
	pack := filepath.Join(seed.Dir, "objects", "pack")
	if err = os.MkdirAll(pack, 0o755); err != nil {
		return seed, err
	}
	if baseSHA != "" {
		if err = os.WriteFile(filepath.Join(seed.Dir, VerifySeedBaseFile), []byte(baseSHA+"\n"), 0o644); err != nil {
			return seed, err
		}
	}
	if len(seed.Tips) == 0 {
		return seed, nil
	}
	tags, err := writeSeedTags(ctx, repo, seed)
	if err != nil {
		return seed, err
	}
	if err = writeSeedCuts(ctx, repo, seed); err != nil {
		return seed, err
	}
	return seed, packHistory(ctx, repo, seed, tags)
}

// writeSeedCuts writes seed's VerifySeedCutsFile when repo's history is cut.
func writeSeedCuts(ctx context.Context, repo string, seed VerifySeed) error {
	cuts, err := repopkg.CutsOf(ctx, repo, seed.Tips)
	if err != nil || len(cuts) == 0 {
		return err
	}
	return os.WriteFile(filepath.Join(seed.Dir, VerifySeedCutsFile), []byte(strings.Join(append(cuts, ""), "\n")), 0o644)
}

// packHistory packs the history of seed's Tips, of tags and of the submodules the Tips record into seed, and writes its
// VerifySeedSubmodulesFile when there are submodules.
func packHistory(ctx context.Context, repo string, seed VerifySeed, tags []string) error {
	subs, err := repopkg.BorrowSubmodules(ctx, repo, repo, seed.Tips)
	if err != nil {
		return err
	}
	defer subs.Remove()
	if subs.Dir != "" {
		repo = subs.Dir
		cut := strings.Join(append(subs.Shallow, ""), "\n")
		if err := os.WriteFile(filepath.Join(seed.Dir, VerifySeedSubmodulesFile), []byte(cut), 0o644); err != nil {
			return err
		}
	}
	return packSeed(repo, filepath.Join(seed.Dir, "objects"), slices.Concat(seed.Tips, tags, subs.Commits))
}

// writeSeedTags writes seed's VerifySeedTagsFile, when repo has tags on the history of its Tips, and returns the objects
// they name.
func writeSeedTags(ctx context.Context, repo string, seed VerifySeed) ([]string, error) {
	tags, err := repopkg.TagsMergedInto(ctx, repo, seed.Tips)
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	objects := make([]string, len(tags))
	var list strings.Builder
	for i, t := range tags {
		objects[i] = t.Object
		list.WriteString(t.Object + " " + t.Ref + "\n")
	}
	return objects, os.WriteFile(filepath.Join(seed.Dir, VerifySeedTagsFile), []byte(list.String()), 0o644)
}

// packSeed writes one pack of the history of tips (commits, or tag objects), and its index, into the object directory
// objects. pack-objects given a destination writes a temporary pack in the repo's object directory and links it into
// place, which fails when the seed is on another volume than the repo (an external repo volume, with EMU_TMP in the
// home directory) and leaves the temporary files in the repo. Streaming the pack through index-pack, with the seed as its object directory, keeps
// every temporary file in the seed.
func packSeed(repo, objects string, tips []string) error {
	packer, pctx, pcancel := repopkg.GitBounded(repo, "pack-objects", "--revs", "--quiet", "--stdout")
	defer pcancel()
	packer.Stdin = strings.NewReader(strings.Join(tips, "\n") + "\n")
	indexer, ictx, icancel := repopkg.GitBounded(repo, "index-pack", "--stdin")
	defer icancel()
	indexer.Env = append(os.Environ(), "GIT_OBJECT_DIRECTORY="+objects)
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = pr.Close(); _ = pw.Close() }()
	packer.Stdout, indexer.Stdin = pw, pr
	if err := indexer.Start(); err != nil {
		return sys.Errorf("git index-pack of the history to seed verify runs with: %v", repopkg.Bounded(ictx, err, "git index-pack"))
	}
	if err := packer.Start(); err != nil {
		icancel()
		_ = indexer.Wait()
		return sys.Errorf("git pack-objects of the history to seed verify runs with: %v", repopkg.Bounded(pctx, err, "git pack-objects"))
	}
	// Each child holds its end now; closing the parent's copies lets index-pack see the end of the pack.
	_ = pw.Close()
	_ = pr.Close()
	packErr := repopkg.Bounded(pctx, packer.Wait(), "git pack-objects")
	if packErr != nil {
		icancel()
	}
	indexErr := repopkg.Bounded(ictx, indexer.Wait(), "git index-pack")
	if packErr != nil {
		return sys.Errorf("git pack-objects of the history to seed verify runs with: %v", packErr)
	}
	if indexErr != nil {
		return sys.Errorf("git index-pack of the history to seed verify runs with: %v", indexErr)
	}
	return nil
}
