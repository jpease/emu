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

// mergeTree works out the merge of b into a in the object store alone (git merge-tree), with drivers (repo.DriversOff)
// off as a landing's merge has them. base, when not "", is the merge base to use instead of the one git finds (git 2.40
// or later). It writes objects and nothing else: no ref, index or work tree.
func mergeTree(repo string, drivers []string, base, a, b string) (merged, error) {
	args := []string{"merge-tree", "--write-tree", "-z", "--name-only", "--no-messages"}
	if base != "" {
		args = append(args, "--merge-base="+base)
	}
	out, err := landOutput(repo, drivers, append(args, a, b)...)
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

// MaxConflictPaths is how many conflicting paths a MergeAnswer lists; Count counts them all.
const MaxConflictPaths = 20

// conflictsVersion is the version of the rule Merger.Merge answers by (merge drivers off) and of its cache's layout.
const conflictsVersion = 1

// MergeAnswer is what Merger.Merge worked out for merging commit b into commit a, as its cache keeps it.
type MergeAnswer struct {
	Conflicted bool     `json:"conflicted"`
	Paths      []string `json:"paths,omitempty"` // the conflicting paths as git names them, at most MaxConflictPaths
	Count      int      `json:"count,omitempty"` // how many paths conflict
	// Held is a clean merge that leaves a's own tree: a holds every change b brings, as after a landing of b.
	Held bool `json:"held,omitempty"`
	// Failed says why git could not work the merge out (no common history, a missing commit); the rest is zero.
	Failed string `json:"failed,omitempty"`
}

// Merger works out merges of commits of one repo as emu land works out a landing: in the object store alone, with
// the host's filters and merge drivers off (repo.DriversOff). It writes no ref, index or work tree. Its answers, failures
// git reported included, are kept in a pair cache (D-193), which Save writes; a timeout is not kept.
type Merger struct {
	repo    string
	drivers []string
	cache   *pairCache[MergeAnswer]
	trees   map[string]string // the tree of each commit merged into, read once
}

// NewMerger is a Merger for repo whose answers are kept at cache ("" keeps none).
func NewMerger(repo, cache string) (*Merger, error) {
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return nil, err
	}
	return &Merger{repo: repo, drivers: drivers, cache: loadPairs[MergeAnswer](cache, conflictsVersion, "the conflict check"),
		trees: map[string]string{}}, nil
}

// Merge works out the merge of commit b into commit a. Commits with no common history fail, as emu land refuses
// them: the answer's Failed says why, and the error repeats it.
func (m *Merger) Merge(a, b string) (MergeAnswer, error) {
	r, ok := m.cache.get(a, b)
	if !ok {
		var keep bool
		if r, keep = m.merge(a, b); !keep {
			return r, sys.Errorf("git merge-tree %s %s: %s", short12(a), short12(b), r.Failed)
		}
		m.cache.put(a, b, r)
	}
	if r.Failed != "" {
		return r, sys.Errorf("git merge-tree %s %s: %s", short12(a), short12(b), r.Failed)
	}
	return r, nil
}

// merge is Merge computed; keep is false for an answer the cache must not keep (git did not report it: a timeout).
func (m *Merger) merge(a, b string) (r MergeAnswer, keep bool) {
	mr, err := mergeTree(m.repo, m.drivers, "", a, b)
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return MergeAnswer{Failed: sys.SanitizeLine(err.Error())}, false
		}
		why, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
		if why = sys.SanitizeLine(why); why == "" {
			why = exit.Error()
		}
		return MergeAnswer{Failed: why}, true
	}
	if mr.conflicted {
		return MergeAnswer{Conflicted: true, Paths: mr.paths[:min(MaxConflictPaths, len(mr.paths))], Count: len(mr.paths)}, true
	}
	tree, ok := m.trees[a]
	if !ok {
		tree = treeOf(m.repo, a)
		m.trees[a] = tree
	}
	return MergeAnswer{Held: tree != "" && mr.tree == tree}, true
}

// Save writes the answers of the pairs asked about since NewMerger to the cache. With prune, every other pair's answer
// is dropped, which bounds the file by the pairs in use; a run that asked about only some of them keeps the rest.
func (m *Merger) Save(prune bool) {
	if prune {
		m.cache.save()
	} else {
		m.cache.keep()
	}
}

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
