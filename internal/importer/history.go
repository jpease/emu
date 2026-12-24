package importer

import (
	"regexp"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// commitChange is one entry of one commit's diff: a path changed by commit (a full object name).
type commitChange struct {
	commit string
	change
}

// touched is a path some commit of the imported range changed and the commits that did, newest first.
type touched struct {
	path    string
	commits []string
	inFinal bool // the branch's final diff from its base shows the path
}

var commitNameRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// logRawFormat marks each commit's header in `git log --raw -z`: SOH, the object name, SOH.
const logRawFormat = "--format=%x01%H%x01"

// parseLogRaw parses `git log --format=%x01%H%x01 --raw -z --no-renames --diff-merges=separate`: per commit (once per parent for a
// merge), the header, then ":<old> <new> <oldsha> <newsha> <status>" NUL <path> NUL per changed path. It reads
// sequentially, not by splitting on SOH, because a path the agent chose may contain any byte but NUL.
func parseLogRaw(out string) ([]commitChange, error) {
	var cs []commitChange
	commit := ""
	for rest := strings.TrimLeft(out, "\x00\n"); rest != ""; rest = strings.TrimLeft(rest, "\x00\n") {
		if rest[0] == 1 {
			name, tail, ok := strings.Cut(rest[1:], "\x01")
			if !ok || !commitNameRE.MatchString(name) {
				return nil, sys.Errorf("unexpected git log --raw header")
			}
			commit, rest = name, tail
			continue
		}
		meta, tail, ok1 := strings.Cut(rest, "\x00")
		path, tail, ok2 := strings.Cut(tail, "\x00")
		if commit == "" || !ok1 || !ok2 {
			return nil, sys.Errorf("unexpected git log --raw output")
		}
		es, err := parseRawDiff(meta + "\x00" + path + "\x00")
		if err != nil {
			return nil, err
		}
		if len(cs)+len(es) > maxRawEntries {
			return nil, sys.Errorf("the commits change over %d paths in all; emu import refuses so large a history", maxRawEntries)
		}
		for _, c := range es {
			cs = append(cs, commitChange{commit, c})
		}
		rest = tail
	}
	return cs, nil
}

// short is the 12-character abbreviation of a commit name shown in reports.
func short(commit string) string { return commit[:min(12, len(commit))] }

// assessHistory extends final, the verdict on the branch's final diff, with the flags of every commit's own
// changes that the final verdict does not already carry: a hook added and removed again blocks all the same. Such a
// flag's reason ends with "; only in commit <sha12>", the oldest commit that carries it. It also returns every changed path with its commits.
func assessHistory(final verdict, finalPaths map[string]bool, log []commitChange, a Acceptance) (verdict, []touched) {
	type key struct{ path, why string }
	seen := map[key]bool{}
	for _, fs := range [][]flag{final.block, final.accepted, final.review} {
		for _, f := range fs {
			seen[key{f.path, f.why}] = true
		}
	}
	var order []string
	byPath := map[string]*touched{}
	v := final
	for _, c := range log {
		t := byPath[c.path]
		if t == nil {
			t = &touched{path: c.path, inFinal: finalPaths[c.path]}
			byPath[c.path] = t
			order = append(order, c.path)
		}
		if n := len(t.commits); n == 0 || t.commits[n-1] != c.commit {
			t.commits = append(t.commits, c.commit)
		}
	}
	// Flags name the oldest commit that carries them: the one where the path first appeared on the branch.
	for i := len(log) - 1; i >= 0; i-- {
		c := log[i]
		cv := assess([]change{c.change}, a)
		for _, fs := range []struct {
			from []flag
			to   *[]flag
		}{{cv.block, &v.block}, {cv.accepted, &v.accepted}, {cv.review, &v.review}} {
			for _, f := range fs.from {
				k := key{f.path, f.why}
				if seen[k] {
					continue
				}
				seen[k] = true
				f.why += "; only in commit " + short(c.commit)
				*fs.to = append(*fs.to, f)
			}
		}
	}
	ts := make([]touched, len(order))
	for i, p := range order {
		ts[i] = *byPath[p]
	}
	return v, ts
}

// reverted is the paths some commit changed that the final diff does not show.
func reverted(ts []touched) []touched {
	var out []touched
	for _, t := range ts {
		if !t.inFinal {
			out = append(out, t)
		}
	}
	return out
}
