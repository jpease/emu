package importer

import (
	"errors"
	"os/exec"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// merged is what git merge-tree worked out for a merge: the tree it leaves (with conflict markers when it conflicts)
// and, when it conflicts, each conflicting path once, as git names it.
type merged struct {
	tree       string
	conflicted bool
	paths      []string
}

// mergeTree works out the merge of b into a in the object store alone (git merge-tree), with drivers (hostDrivers)
// off as a landing's merge has them. It writes objects and nothing else: no ref, index or work tree.
func mergeTree(repo string, drivers []string, a, b string) (merged, error) {
	out, err := landOutput(repo, drivers, "merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", a, b)
	fields := strings.Split(string(out), "\x00")
	var exit *exec.ExitError
	clean := err == nil
	if !clean && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return merged{}, err
	}
	if !repopkg.ObjectID.MatchString(fields[0]) {
		return merged{}, sys.Errorf("unexpected output %q", sys.SanitizeLine(fields[0]))
	}
	m := merged{tree: fields[0], conflicted: !clean}
	if m.conflicted {
		for _, p := range fields[1:] {
			if p != "" {
				m.paths = append(m.paths, p)
			}
		}
	}
	return m, nil
}

// MaxConflictPaths is how many conflicting paths Merger.Conflicts returns for a pair; it counts them all.
const MaxConflictPaths = 20

// conflictsVersion is the version of the rule Merger.Conflicts answers by (merge drivers off) and of its cache's
// layout.
const conflictsVersion = 1

// conflictAnswer is Merger.Conflicts's answer for a pair, as its cache keeps it.
type conflictAnswer struct {
	Conflicted bool     `json:"conflicted"`
	Paths      []string `json:"paths,omitempty"` // at most MaxConflictPaths, as git names them
	Count      int      `json:"count,omitempty"`
}

// Merger works out merges of commits of one repo as emu land works out a landing: in the object store alone, with
// the host's filters and merge drivers off (hostDrivers). It writes no ref, index or work tree. Its answers are kept
// in a pair cache (D-193), which Save writes.
type Merger struct {
	repo    string
	drivers []string
	cache   *pairCache[conflictAnswer]
}

// NewMerger is a Merger for repo whose answers are kept at cache ("" keeps none).
func NewMerger(repo, cache string) (*Merger, error) {
	drivers, err := hostDrivers(repo)
	if err != nil {
		return nil, err
	}
	return &Merger{repo: repo, drivers: drivers, cache: loadPairs[conflictAnswer](cache, conflictsVersion, "the conflict check")}, nil
}

// Conflicts is the paths, as git names them and at most MaxConflictPaths of them, on which merging commit b into
// commit a conflicts, and how many there are; nil paths when the merge is clean. Commits with no common history are
// an error, as emu land refuses them.
func (m *Merger) Conflicts(a, b string) (paths []string, count int, err error) {
	r, ok := m.cache.get(a, b)
	if !ok {
		mr, err := mergeTree(m.repo, m.drivers, a, b)
		if err != nil {
			return nil, 0, sys.Errorf("git merge-tree %s %s: %v", short12(a), short12(b), err)
		}
		r = conflictAnswer{Conflicted: mr.conflicted, Paths: mr.paths[:min(MaxConflictPaths, len(mr.paths))], Count: len(mr.paths)}
		m.cache.put(a, b, r)
	}
	if !r.Conflicted {
		return nil, 0, nil
	}
	if r.Paths == nil {
		return []string{}, r.Count, nil
	}
	return r.Paths, r.Count, nil
}

// Save writes the answers of the pairs asked about since NewMerger to the cache, dropping every other pair's.
func (m *Merger) Save() { m.cache.save() }

// HostBranch is the checked-out branch of repo (its short name) and its commit: what emu land lands into. ok is
// false when HEAD is not on a branch or the branch has no commit yet.
func HostBranch(repo string) (branch, commit string, ok bool) {
	out, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
	ref := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(ref, "refs/heads/") {
		return "", "", false
	}
	if commit = resolve(repo, "HEAD"); commit == "" {
		return "", "", false
	}
	return strings.TrimPrefix(ref, "refs/heads/"), commit, true
}
