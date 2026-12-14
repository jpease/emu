package importer

import (
	"bytes"
	"errors"
	"os/exec"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The patch-id checks (#71, DECISIONS D-301) tell that a branch's work reached another line of history as other
// commits: rebased (each commit copied, with the same change) or squashed (one commit with the branch's whole change).
// A patch id is git patch-id --stable of a diff with no context lines, renames and the host's diff drivers off and
// binary changes in full: a change keeps its id when it is rebased past nearby edits, and the id depends on the
// commits alone.
var patchDiffArgs = []string{"-p", "-U0", "--no-renames", "--no-ext-diff", "--no-textconv", "--binary", "--no-color"}

// maxPatchPaths is how many paths a patch id check limits the other side's commits to (PatchesHeld); a branch that
// changes more is checked against every commit of the other side, whole.
const maxPatchPaths = 256

// Patches is what the patch-id checks know of a branch tip against another commit: the patch id of each non-merge
// commit the tip reaches and the other does not (a commit that changes nothing has none), the id of the tip's whole
// change since their merge base ("" for none), and whether those commits include a merge with a change of its own
// (one that differs from each of its parents in the paths checked): its change has no patch id of its own.
type Patches struct {
	Commits  []string `json:"commits,omitempty"`
	Combined string   `json:"combined,omitempty"`
	Merges   bool     `json:"merges,omitempty"`
}

// HeldBy reports whether commits, the patch ids of another line of history's own commits, hold p's work: every one of
// p's commits has a commit of the same id there (a rebase or cherry-pick), or one commit there has the id of p's whole
// change (a squash). With a merge among p's commits only the squash counts: copies of the other commits would not hold
// the merge's own change (a conflict resolved in it). Patches of no commit are held by nothing.
func (p Patches) HeldBy(commits []string) bool {
	if len(commits) == 0 || (len(p.Commits) == 0 && p.Combined == "") {
		return false
	}
	if p.Combined != "" && slices.Contains(commits, p.Combined) {
		return true
	}
	if p.Merges {
		return false
	}
	for _, id := range p.Commits {
		if !slices.Contains(commits, id) {
			return false
		}
	}
	return len(p.Commits) > 0
}

// BranchPatches is the patches of branch tip tip against other, a commit of the host repo: those of tip's commits that
// other does not reach, and tip's whole change since their merge base. Commits with no common history have none.
func BranchPatches(repo, other, tip string) (Patches, error) {
	base, err := commonBase(repo, other, tip)
	if err != nil || base == "" {
		return Patches{}, err
	}
	return patchesOf(repo, base, tip, other, nil)
}

// patchesVersion is the version of the rule BranchPatches answers by and of its cache's layout.
const patchesVersion = 1

// PatchCache keeps BranchPatches' answers by the pair (other, tip) in a file, as the landed check's are (D-158): an
// answer is a function of the two commits under a fixed rule. A failure is not kept. The zero value keeps nothing.
type PatchCache struct{ c *pairCache[Patches] }

// LoadPatchCache reads the cache at path; "" keeps none.
func LoadPatchCache(path string) PatchCache {
	return PatchCache{loadPairs[Patches](path, patchesVersion, "the patch ids of task branches")}
}

// BranchPatches is BranchPatches answered from the cache when it holds the pair.
func (pc PatchCache) BranchPatches(repo, other, tip string) (Patches, error) {
	if p, ok := pc.c.get(other, tip); ok {
		return p, nil
	}
	p, err := BranchPatches(repo, other, tip)
	if err == nil {
		pc.c.put(other, tip, p)
	}
	return p, err
}

// Save writes the pairs asked about since LoadPatchCache, dropping the others.
func (pc PatchCache) Save() { pc.c.save() }

// IsAncestor reports whether commit sha is reachable from commit tip (or is tip).
func IsAncestor(repo, sha, tip string) bool { return isAncestor(repo, sha, tip) }

// patchesOf is the patches of tip: its commits that other does not reach and its change since base, limited to paths
// (nil: every path).
func patchesOf(repo, base, tip, other string, paths []string) (Patches, error) {
	commits, err := patchIDs(repo, paths, tip, "^"+other)
	if err != nil {
		return Patches{}, err
	}
	// rev-list's history simplification leaves out a merge that matches one of its parents in paths: it adds nothing.
	merges, err := gitOutput(repo, nil, pathArgs([]string{"rev-list", "--merges", "-n", "1", tip, "^" + other}, paths), "rev-list")
	if err != nil {
		return Patches{}, err
	}
	diff, err := gitOutput(repo, nil, pathArgs(append(append([]string{"diff"}, patchDiffArgs...), base, tip), paths), "diff")
	if err != nil {
		return Patches{}, err
	}
	combined, err := patchIDsOfDiff(repo, diff)
	if err != nil {
		return Patches{}, err
	}
	p := Patches{Commits: commits, Merges: len(bytes.TrimSpace(merges)) > 0}
	if len(combined) > 0 {
		p.Combined = combined[0]
	}
	return p, nil
}

// PatchesHeld reports whether tip holds sha's work as other commits: sha's own commits (those tip does not reach),
// limited to the paths sha changes since its merge base with tip, are each a commit of tip's own with the same patch
// id, or one commit of tip's own has the id of sha's whole change (Patches.HeldBy). It is the landed check's third
// rule (inBranchNow), after ancestry and the merge: it finds a rebased or squashed landing that later host commits
// changed again, which the merge sees as a conflict. False when git cannot tell.
func PatchesHeld(repo, sha, tip string) bool {
	base, err := commonBase(repo, sha, tip)
	if err != nil || base == "" {
		return false
	}
	out, err := gitOutput(repo, nil, []string{"diff", "--name-only", "-z", "--no-renames", base, sha}, "diff")
	if err != nil {
		return false
	}
	paths := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	switch {
	case len(out) == 0:
		return false
	case len(paths) > maxPatchPaths:
		paths = nil
	}
	own, err := patchesOf(repo, base, sha, tip, paths)
	if err != nil {
		return false
	}
	held, err := patchIDs(repo, paths, tip, "^"+sha)
	return err == nil && own.HeldBy(held)
}

// patchIDs is the patch id of each non-merge commit revs name (git log's revisions), limited to paths (nil: every
// path), newest first; a commit with no change in them has none.
func patchIDs(repo string, paths []string, revs ...string) ([]string, error) {
	args := append(append([]string{"log", "--no-merges", "--format=commit %H"}, patchDiffArgs...), revs...)
	log, err := gitOutput(repo, nil, pathArgs(args, paths), "log")
	if err != nil {
		return nil, err
	}
	return patchIDsOfDiff(repo, log)
}

// pathArgs is args with paths as literal pathspecs after "--"; args alone for nil. --literal-pathspecs, a global
// option, goes first: a path git printed can hold a glob character.
func pathArgs(args, paths []string) []string {
	if paths == nil {
		return args
	}
	return append(append(append([]string{"--literal-pathspecs"}, args...), "--"), paths...)
}

// patchIDsOfDiff runs git patch-id --stable over diff (a git log -p or git diff output) and returns the ids in order.
func patchIDsOfDiff(repo string, diff []byte) ([]string, error) {
	if len(bytes.TrimSpace(diff)) == 0 {
		return nil, nil
	}
	out, err := gitOutput(repo, strings.NewReader(string(diff)), []string{"patch-id", "--stable"}, "patch-id")
	if err != nil {
		return nil, err
	}
	var ids []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if id, _, _ := strings.Cut(line, " "); repopkg.ObjectID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// commonBase is a merge base of commits a and b; "" when they have no common history.
func commonBase(repo, a, b string) (string, error) {
	out, err := reviewOutput(repo, "merge-base", a, b)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	base := strings.TrimSpace(string(out))
	if err == nil && !repopkg.ObjectID.MatchString(base) {
		err = sys.Errorf("git merge-base %s %s: unexpected output %q", short12(a), short12(b), sys.SanitizeLine(base))
	}
	return base, err
}
