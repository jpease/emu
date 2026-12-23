package importer

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
)

// The closing-reference rule (#98, DECISIONS D-440) is the landed check's fourth rule, after ancestry, the merge and
// the patch ids (D-301). A host that rebases a task's branch before squash-merging it, and resolves a conflict there
// (an entry of a shared decisions file, a doc line), lands a commit whose change differs from the branch's in those
// hunks, so no patch id matches. The rule takes such a landing as one commit of the other side that says which work it
// lands, by the issue the branch's own commits close or by the branch's name, and that changes every path the branch
// changes.

// closingLine finds a closing reference the landed check trusts: a line of a commit message (its subject, a body line
// or a trailer) that starts with one of GitHub's closing keywords (closingWords, shared with emu land's closingKeyword),
// after an optional "* " or "- " as a GitHub squash body lists the branch's commits, then ':' or spaces and "#N" or
// OWNER/NAME#N. A keyword inside a sentence ("This does not close #98") or on a quoted line ("> Closes #98") is not
// one (D-440).
var closingLine = regexp.MustCompile(`(?im)^(?:[*-] )?` + closingWords + `[: ]+(` + issueRepo + `)?#([0-9]+)\b`)

// closedNumbers is the issue numbers msg closes in this repo by closingLine, once each, in order. A reference to
// another repository's issue is left out.
func closedNumbers(msg string) []string {
	var out []string
	for _, m := range closingLine.FindAllStringSubmatch(msg, -1) {
		if n := m[3]; m[2] == "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// namesBranch reports whether msg's subject is a merge of the branch name in one of the forms git and GitHub write:
// "Merge branch 'NAME'", optionally followed by " into X", or "Merge pull request #N from OWNER/NAME". A name anywhere
// else ("docs: update README" for a branch docs) is not one.
func namesBranch(msg, name string) bool {
	if name == "" {
		return false
	}
	subject, _, _ := strings.Cut(msg, "\n")
	subject = strings.TrimRight(subject, " \t\r")
	if rest, ok := strings.CutPrefix(subject, "Merge branch '"+name+"'"); ok {
		into, ok := strings.CutPrefix(rest, " into ")
		return rest == "" || ok && into != "" && !strings.ContainsAny(into, " \t")
	}
	rest, ok := strings.CutPrefix(subject, "Merge pull request #")
	if !ok {
		return false
	}
	num, from, ok := strings.Cut(rest, " from ")
	if !ok || num == "" || strings.Trim(num, "0123456789") != "" {
		return false
	}
	owner, branch, ok := strings.Cut(from, "/")
	return ok && branch == name && githubOwner.MatchString(owner)
}

// githubOwner is a GitHub user or organisation name.
var githubOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// hostNames is the branch names the name form never matches in repo: the checked-out branch's and its upstream's (its
// name on the remote). A merge names them for other reasons ("Merge branch 'main' into feat/x", landed later), so a
// task branch of the same name, a session committing on the base it was seeded from, says nothing by its name.
func hostNames(repo string) []string {
	var out []string
	if s := repopkg.CurrentBranch(context.Background(), repo); s != "" {
		out = append(out, s)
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
// message has a closing line (closingLine) for an issue one of sha's own commits closes by such a line, or whose
// subject is a merge of the branch (namesBranch; name "" for none), which changes every path sha changes since their
// merge base, whatever else it changes, and which no later commit of tip reverts, wholly or for one of those paths
// (undoneLater) (D-440). False when git cannot tell, sha changes nothing, or neither a closed issue nor a name is there
// to look for.
func closedIn(repo, name, sha, tip string) bool {
	own, err := gitOutput(repo, nil, []string{"log", "--format=%B", sha, "^" + tip}, "log")
	if err != nil {
		return false
	}
	issues := closedNumbers(string(own))
	if len(issues) == 0 && name == "" {
		return false
	}
	base, err := commonBase(repo, sha, tip)
	if err != nil || base == "" {
		return false
	}
	paths, err := changedPaths(repo, base, sha)
	if err != nil || len(paths) == 0 {
		return false
	}
	out, err := mentioning(repo, name, issues, tip, sha)
	if err != nil {
		return false
	}
	for rec := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		commit, msg, _ := strings.Cut(rec, "\n")
		if !saysLanded(msg, name, issues) {
			continue
		}
		if touched, err := changedPaths(repo, commit+"^1", commit); err == nil && touchesAll(touched, paths) && !undoneLater(repo, commit, tip, paths) {
			return true
		}
	}
	return false
}

// saysLanded reports whether msg says it lands a branch named name whose commits close issues: by a closing line for
// one of them, or a merge subject of the name.
func saysLanded(msg, name string, issues []string) bool {
	return slices.ContainsFunc(closedNumbers(msg), func(n string) bool { return slices.Contains(issues, n) }) || namesBranch(msg, name)
}

// mentioning is `git log -z --format=%H%n%B` of the commits tip reaches and sha does not whose message holds "#N" for
// one of issues or name. The grep only narrows the commits read; each message is then held to closingLine or
// namesBranch (saysLanded).
func mentioning(repo, name string, issues []string, tip, sha string) ([]byte, error) {
	args := []string{"log", "-z", "--fixed-strings", "--format=%H%n%B"}
	for _, n := range issues {
		args = append(args, "--grep=#"+n)
	}
	if name != "" {
		args = append(args, "--grep="+name)
	}
	return gitOutput(repo, nil, append(args, tip, "^"+sha), "log")
}

// revertLine is the line git revert writes into a revert's message, with the reverted commit's id.
var revertLine = regexp.MustCompile(`(?m)^This reverts commit ([0-9a-f]{7,64})\b`)

// undoneLater reports whether a commit tip reaches and commit does not undoes commit, wholly or in part: its message
// says "This reverts commit <commit>" (an abbreviated id too), as git revert writes, or its change to one of paths (the
// paths the task's branch changes) has the patch id of commit's change to that path reversed (filePatches). A whole
// revert reverses each path's change, so it is one of those. True when git cannot tell, so that an unknown answer never
// lands a branch. A revert that was itself reverted still counts: the branch reads as not landed, the safe side.
func undoneLater(repo, commit, tip string, paths []string) bool {
	log, err := gitOutput(repo, nil, []string{"log", "--format=%B", tip, "^" + commit}, "log")
	if err != nil {
		return true
	}
	for _, m := range revertLine.FindAllStringSubmatch(string(log), -1) {
		if strings.HasPrefix(commit, m[1]) {
			return true
		}
	}
	// Past maxPatchPaths, every path of commit and of the later commits: a superset of paths, the safe side.
	if len(paths) > maxPatchPaths {
		paths = nil
	}
	back, err := gitOutput(repo, nil, pathArgs(append(append([]string{"diff"}, patchDiffArgs...), commit, commit+"^1"), paths), "diff")
	if err != nil {
		return true
	}
	undo, err := patchIDsOfDiff(repo, filePatches(back, commit))
	if err != nil || len(undo) == 0 {
		return err != nil
	}
	args := append(append([]string{"log", "--root", "--no-merges", "--format=commit %H"}, patchDiffArgs...), tip, "^"+commit)
	later, err := gitOutput(repo, nil, pathArgs(args, paths), "log")
	if err != nil {
		return true
	}
	ids, err := patchIDsOfDiff(repo, filePatches(later, commit))
	return err != nil || slices.ContainsFunc(ids, func(l PatchCommit) bool {
		return slices.ContainsFunc(undo, func(u PatchCommit) bool { return u.ID == l.ID })
	})
}

// filePatches is diff (git diff, or git log -p with --format="commit %H") with each file's section made a patch of
// its own for git patch-id, which hashes a section's file names with its lines: each section follows a "commit <id>"
// line, the last one diff has before it or, before any, one of commit. Lines outside a section are left out.
func filePatches(diff []byte, commit string) []byte {
	var out bytes.Buffer
	head := []byte("commit " + commit + "\n")
	in := false
	for line := range bytes.Lines(diff) {
		switch {
		case bytes.HasPrefix(line, []byte("commit ")):
			head, in = line, false
			continue
		case bytes.HasPrefix(line, []byte("diff --git ")):
			out.Write(head)
			in = true
		}
		if in {
			out.Write(line)
		}
	}
	return out.Bytes()
}

// changedPaths is the paths the diff from a to b changes, renames off.
func changedPaths(repo, a, b string) ([]string, error) {
	out, err := gitOutput(repo, nil, []string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", allSubmodules, a, b}, "diff")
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
	return landedNamed(repo, nameForm(branch, hostNames(repo)), sha, tip)
}

// landedNamed is Landed with the branch's name for the closing-reference rule already worked out (nameForm).
func landedNamed(repo, name, sha, tip string) bool {
	return PatchesHeld(repo, sha, tip) || closedIn(repo, name, sha, tip)
}

// heldVersion is the version of the rule Landed answers by and of its cache's layout.
const heldVersion = 3

// LandedCache keeps Landed's answers by the pair (branch tip, checked tip) and the name the closing-reference rule
// matched by in a file, as the landed check's are (D-158): the answer is a function of those under a fixed rule, so a
// hit is never stale. Without it every listing runs the patch-id and closing-reference rules again for each pushed
// branch the checked-out branch does not hold by merge, a dozen git processes each (#248). The checked-out branch's
// and its upstream's names are read once per cache. The zero value keeps nothing and reads them for each answer.
type LandedCache struct {
	c    *pairCache[bool]
	host *[]string
}

// LoadLandedCache reads the cache at path; "" keeps none.
func LoadLandedCache(path string) LandedCache {
	return LandedCache{c: loadPairs[bool](path, heldVersion, "the landed check of pushed task branches"), host: new([]string)}
}

// Landed is Landed answered from the cache when it holds the pair.
func (lc LandedCache) Landed(repo, branch, sha, tip string) bool {
	if lc.host == nil {
		return Landed(repo, branch, sha, tip)
	}
	if *lc.host == nil {
		*lc.host = append([]string{}, hostNames(repo)...)
	}
	name := nameForm(branch, *lc.host)
	key := landedKey(tip, name)
	if held, ok := lc.c.get(sha, key); ok {
		return held
	}
	held := landedNamed(repo, name, sha, tip)
	lc.c.put(sha, key, held)
	return held
}

// Save writes the pairs asked about since LoadLandedCache. With prune the others are dropped, which bounds the file by
// the pairs in use; a run that asked about only some of them keeps the rest.
func (lc LandedCache) Save(prune bool) {
	if prune {
		lc.c.save()
	} else {
		lc.c.keep()
	}
}
