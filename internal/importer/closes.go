package importer

import (
	"slices"
	"strings"
)

// The closing-reference rule (#98, DECISIONS D-440) is the landed check's fourth rule, after ancestry, the merge and
// the patch ids (D-301). A host that rebases a task's branch before squash-merging it, and resolves a conflict there
// (an entry of a shared decisions file, a doc line), lands a commit whose change differs from the branch's in those
// hunks, so no patch id matches. The rule takes such a landing as one commit of the other side that says which work it
// lands, by the issue the branch's own commits close or by the branch's name, and that changes every path the branch
// changes.

// closedNumbers is the issue numbers msg closes in this repo: each "#N" a closing keyword names (closingKeyword, as
// emu land lists them), once each, in order. A reference to another repository's issue is left out.
func closedNumbers(msg string) []string {
	var out []string
	for _, m := range closingKeyword.FindAllStringSubmatch(msg, -1) {
		if n, ok := strings.CutPrefix(m[2], "#"); ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// nameByte reports whether b can be part of a branch name as the name form matches one.
func nameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("._-/", b) >= 0
}

// namesBranch reports whether msg carries name whole: not inside a longer name. A '/' may come before it (a merge
// of "owner/name"), and a '.' after it ends a sentence; git refuses a name that ends in '.'.
func namesBranch(msg, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(msg[i:], name)
		if j < 0 {
			return false
		}
		j += i
		end := j + len(name)
		before := j == 0 || !nameByte(msg[j-1]) || msg[j-1] == '/'
		after := end == len(msg) || !nameByte(msg[end]) || msg[end] == '.' && (end+1 == len(msg) || !nameByte(msg[end+1]))
		if before && after {
			return true
		}
		i = j + 1
	}
}

// hostNames is the branch names the name form never matches in repo: the checked-out branch's and its upstream's (its
// name on the remote). A message names them for other reasons ("Merge branch 'main' of ..."), so a task branch of
// the same name, a session committing on the base it was seeded from, says nothing by its name.
func hostNames(repo string) []string {
	var out []string
	if b, err := reviewOutput(repo, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			out = append(out, s)
		}
	}
	if b, err := reviewOutput(repo, "rev-parse", "--symbolic-full-name", "@{upstream}"); err == nil {
		up := strings.TrimSpace(string(b))
		if rest, ok := strings.CutPrefix(up, "refs/remotes/"); ok {
			if _, name, ok := strings.Cut(rest, "/"); ok && name != "" {
				out = append(out, name)
			}
		} else if name, ok := strings.CutPrefix(up, "refs/heads/"); ok {
			out = append(out, name)
		}
	}
	return out
}

// nameForm is the branch name the name form matches for an imported branch named name: "" (none) for one of host.
func nameForm(name string, host []string) string {
	if slices.Contains(host, name) {
		return ""
	}
	return name
}

// closedIn reports whether tip holds the work of sha as one commit of its own (one tip reaches and sha does not) whose
// message carries a closing reference to an issue one of sha's own commits closes, or names the branch (name; "" for
// none), and which changes every path sha changes since their merge base, whatever else it changes (D-440). False when
// git cannot tell, sha changes nothing, or neither a closed issue nor a name is there to look for.
func closedIn(repo, name, sha, tip string) bool {
	base, err := commonBase(repo, sha, tip)
	if err != nil || base == "" {
		return false
	}
	paths, err := changedPaths(repo, base, sha)
	if err != nil || len(paths) == 0 {
		return false
	}
	own, err := gitOutput(repo, nil, []string{"log", "--format=%B", sha, "^" + tip}, "log")
	if err != nil {
		return false
	}
	issues := closedNumbers(string(own))
	args := []string{"log", "-z", "--fixed-strings", "--format=%H%n%B"}
	for _, n := range issues {
		args = append(args, "--grep=#"+n)
	}
	if name != "" {
		args = append(args, "--grep="+name)
	}
	if len(args) == 4 {
		return false
	}
	out, err := gitOutput(repo, nil, append(args, tip, "^"+sha), "log")
	if err != nil {
		return false
	}
	for rec := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		commit, msg, _ := strings.Cut(rec, "\n")
		if !slices.ContainsFunc(closedNumbers(msg), func(n string) bool { return slices.Contains(issues, n) }) && !namesBranch(msg, name) {
			continue
		}
		if touched, err := changedPaths(repo, commit+"^1", commit); err == nil && touchesAll(touched, paths) {
			return true
		}
	}
	return false
}

// changedPaths is the paths the diff from a to b changes, renames off.
func changedPaths(repo, a, b string) ([]string, error) {
	out, err := gitOutput(repo, nil, []string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", a, b}, "diff")
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// touchesAll reports whether touched holds every path of paths.
func touchesAll(touched, paths []string) bool {
	for _, p := range paths {
		if !slices.Contains(touched, p) {
			return false
		}
	}
	return true
}

// Landed reports whether tip, the checked-out branch's commit, holds the work of the branch imported as branch at sha
// under the landed check's two content rules after the merge: the patch ids (PatchesHeld, D-301) and the closing
// reference (D-440), the name form left out for the checked-out branch's and its upstream's names. The conflict
// check asks it of a pushed branch, whose state says only that the upstream holds it.
func Landed(repo, branch, sha, tip string) bool {
	return PatchesHeld(repo, sha, tip) || closedIn(repo, nameForm(branch, hostNames(repo)), sha, tip)
}
