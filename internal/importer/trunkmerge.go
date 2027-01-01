package importer

import (
	"context"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
)

// A session that merges the host's branch brings in the owner's own changes: a path a merge takes unchanged from a
// parent HEAD's history holds is no change of the session's (D-077). The branch's final state is compared with every
// merge base, so a merge cannot bring back an older version of a file that way.

// maxTrunkMerges is how many diffs of a merge against a parent outside the range are read; the merges past it are
// assessed whole, so a branch of many merges cannot start unbounded processes.
const maxTrunkMerges = 100

// trunkMerges holds, for each merge of a range, one set per parent outside the range: the paths in which the
// merge differs from that parent.
type trunkMerges map[string][]map[string]bool

// commitPath is one path of one commit.
type commitPath struct{ commit, path string }

// readTrunkMerges reads the merges of revs. A parent of a listed merge that is not itself listed is reachable from
// the range's merge base, so HEAD's history holds it.
func readTrunkMerges(repo, revs string) (trunkMerges, error) {
	out, err := repopkg.GitCapped(context.Background(), repo, maxRawLen, "the commits' parents", "rev-list", "--parents", revs)
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	var merges [][]string
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) > 0 {
			listed[f[0]] = true
			if len(f) > 2 {
				merges = append(merges, f)
			}
		}
	}
	t := trunkMerges{}
	diffs := 0
	for _, m := range merges {
		for _, parent := range m[1:] {
			if listed[parent] {
				continue
			}
			if diffs++; diffs > maxTrunkMerges {
				return t, nil
			}
			cs, err := diffChanges(repo, parent, m[0])
			if err != nil {
				return nil, err
			}
			t[m[0]] = append(t[m[0]], changedSet(cs))
		}
	}
	return t, nil
}

// withoutTaken is log without the changes a merge took unchanged from a parent outside the range, and those commit and
// path pairs. It reuses log's array.
func (t trunkMerges) withoutTaken(log []commitChange) ([]commitChange, map[commitPath]bool) {
	taken := map[commitPath]bool{}
	kept := log[:0]
	for _, c := range log {
		if slices.ContainsFunc(t[c.commit], func(differs map[string]bool) bool { return !differs[c.path] }) {
			taken[commitPath{c.commit, c.path}] = true
			continue
		}
		kept = append(kept, c)
	}
	return kept, taken
}

// without is s without the findings in a commit and file of taken.
func (s secretScan) without(taken map[commitPath]bool) secretScan {
	s.findings = slices.DeleteFunc(s.findings, func(f SecretFinding) bool { return taken[commitPath{f.Commit, f.File}] })
	return s
}

// diffChanges is the changed paths from base to sha.
func diffChanges(repo, base, sha string) ([]change, error) {
	raw, err := rawDiff(repo, base, sha)
	if err != nil {
		return nil, err
	}
	return parseRawDiff(raw)
}

func changedSet(cs []change) map[string]bool {
	set := make(map[string]bool, len(cs))
	for _, c := range cs {
		set[c.path] = true
	}
	return set
}

// mergeBases is base, the merge base of from and sha the range starts at, and then every other one.
func mergeBases(repo, from, sha, base string) ([]string, error) {
	out, err := repopkg.Git(context.Background(), repo, "merge-base", "--all", from, sha)
	if err != nil {
		return nil, err
	}
	bases := []string{base}
	for _, b := range strings.Fields(out) {
		if b != base {
			bases = append(bases, b)
		}
	}
	return bases, nil
}

// finalChanges is the paths in which sha differs from any of bases, each with its change from the first base that
// shows it, and their set.
func finalChanges(repo string, bases []string, sha string) ([]change, map[string]bool, error) {
	var cs []change
	final := map[string]bool{}
	for _, base := range bases {
		diff, err := diffChanges(repo, base, sha)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range diff {
			if !final[c.path] {
				final[c.path] = true
				cs = append(cs, c)
			}
		}
	}
	return cs, final, nil
}

// withoutMergeHead drops from r, the report on the pending commit, what the merge being concluded takes unchanged from
// the host's history: the flags, findings and hidden-character entries on paths in which pending equals MERGE_HEAD,
// when hostHead holds that.
func withoutMergeHead(repo, hostHead, pending string, r *branchReport) {
	out, err := repopkg.Git(context.Background(), repo, "rev-parse", "-q", "--verify", "MERGE_HEAD^{commit}")
	if err != nil {
		return
	}
	mergeHead := strings.TrimSpace(out)
	if !isAncestor(repo, mergeHead, hostHead) {
		return
	}
	cs, err := diffChanges(repo, mergeHead, pending)
	if err != nil {
		return
	}
	r.v = r.v.within(cs)
	differs := changedSet(cs)
	r.secrets.findings = slices.DeleteFunc(r.secrets.findings, func(f SecretFinding) bool { return !differs[f.File] })
	r.hidden = slices.DeleteFunc(r.hidden, func(f hiddenFile) bool { return !differs[f.path] })
}
