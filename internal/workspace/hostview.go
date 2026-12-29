package workspace

import (
	"context"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// recentCommits is how many of the newest commits of HEAD and the workspace's refs the haves are sampled from. The read is bounded by it,
// not by the repo's history.
const recentCommits = 1 << 14

// SessionTips holds, by branch, the commits a session has where an import took the owner's uncommitted changes out of
// them (DECISIONS D-730): refs/agent/<slug>/ has the commits made from them. SessionSeeds holds the temporary commit
// each stands on. An import writes both, so the host still knows what the session has.
func SessionTips(slug repo.Slug) string  { return "refs/emu/session/" + slug.String() }
func SessionSeeds(slug repo.Slug) string { return "refs/emu/seed/" + slug.String() }

// HostGit runs git on the host repo with stdin as its input and returns its stdout.
type HostGit func(ctx context.Context, stdin string, args ...string) (string, error)

// GitOn is a HostGit running git in root, bounded by repo.GitTimeout like repo.Git.
func GitOn(root string) HostGit {
	return func(ctx context.Context, stdin string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), repo.GitTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		out, err := sys.OutputCmd(ctx, cmd)
		return string(out), repo.Bounded(ctx, err, "git "+args[0])
	}
}

// HostView is what the host repo already holds, to compare a workspace with. It holds no list of the host's
// commits: ProbeOutcome asks git about the few commits a probe returns.
type HostView struct {
	lacks    func(commits []string) (int, error) // how many of commits no ref or HEAD of the host reaches
	wipTrees map[string]bool                     // trees of the wipRefs ReadHostView was given
	seed     string                              // the temporary commit of the owner's uncommitted changes the workspace was seeded with; "" for none
}

// SeededWith is v for a workspace seeded with the temporary commit seed: it came from the host, so it is no work.
func (v HostView) SeededWith(seed string) HostView {
	v.seed = seed
	return v
}

// lacking is how many of commits the host does not hold. A view without a reader holds none, so every commit counts.
func (v HostView) lacking(commits []string) (int, error) {
	if v.seed != "" {
		commits = slices.DeleteFunc(slices.Clone(commits), func(c string) bool { return c == v.seed })
	}
	if len(commits) == 0 {
		return 0, nil
	}
	if v.lacks == nil {
		return len(commits), nil
	}
	return v.lacks(commits)
}

// haves are what the host sends a status probe and an export, which list only the workspace's commits none of them reach:
// the tips and, as git's fetch negotiation does, commits at exponentially growing depth of recent, the newest commits
// of the tips' history. A host that moved on since the seed has none of its tips in the workspace, but some sampled
// commit within about twice the distance is, so the list stays near the size of the work since seeding rather than of
// the history.
func haves(tips, recent []string) []string {
	out := append([]string{}, tips...)
	for i := 1; i <= len(recent); i *= 2 {
		out = append(out, recent[i-1])
	}
	seen := make(map[string]bool, len(out))
	return slices.DeleteFunc(out, func(c string) bool { // HEAD is a tip and usually the newest commit too
		dup := seen[c]
		seen[c] = true
		return dup
	})
}

// ReadHostView reads from the host repo what a status probe and an export need: the haves, and the view ProbeOutcome
// compares the probe's report with. The haves go to the workspace, whose scripts the session controls, so they name
// only what the workspace was seeded from or imported back: the host's HEAD and its history, and slug's refs under
// refs/agent/<slug>/ and SessionTips. The ids of the host's other branches stay on the host; a workspace whose work builds on one of
// them (a seed with --branch, or a HEAD that moved to another branch) exports those commits in full, unless hostHead
// names them. It runs git on the tips, on at most recentCommits commits and on the trees of wipRefs (the imported WIP
// branches of the workspace's slug; none for a caller that wants no trees). hostHead is the host commit the workspace
// was last seeded or synced at, "" when unknown: when the host still holds it, it is a have too, so a host that moved
// on by more than recentCommits still sends a have the workspace holds. A host that lost it (rewritten history)
// sends none, and the commits it lacks are listed as work.
func ReadHostView(ctx context.Context, git HostGit, slug repo.Slug, wipRefs []string, hostHead string) (HostView, []string, error) {
	ns, own := "refs/agent/"+slug.String()+"/", SessionTips(slug)+"/"
	head, _ := git(ctx, "", "rev-parse", "-q", "--verify", "HEAD^{commit}") // fails on an unborn HEAD
	tips, err := git(ctx, "", "for-each-ref", "--format=%(objectname)", ns, own)
	if err != nil {
		return HostView{}, nil, err
	}
	revs := []string{"rev-list", "--max-count=" + strconv.Itoa(recentCommits), "--glob=" + ns + "*", "--glob=" + own + "*"}
	if head = strings.TrimSpace(head); head != "" {
		revs = append(revs, head)
	}
	recent, err := git(ctx, "", revs...)
	if err != nil {
		return HostView{}, nil, err
	}
	v := HostView{wipTrees: map[string]bool{}, lacks: func(commits []string) (int, error) { return lackingOn(ctx, git, commits) }}
	if len(wipRefs) > 0 {
		wip, _ := git(ctx, "", append([]string{"for-each-ref", "--format=%(tree)"}, wipRefs...)...)
		for _, t := range strings.Fields(wip) {
			v.wipTrees[t] = true
		}
	}
	hv := haves(append(strings.Fields(head), strings.Fields(tips)...), strings.Fields(recent))
	if repo.ObjectID.MatchString(hostHead) {
		// `rev-list hostHead --not --all` prints nothing when a ref reaches it: only then is it listed. A head no ref
		// reaches (history rewritten away, maybe pruned) is left out, as is an error (the host no longer has the object).
		if out, err := git(ctx, "", "rev-list", "-n1", hostHead, "--not", "--all"); err == nil && strings.TrimSpace(out) == "" {
			hv = append(hv, hostHead)
		}
	}
	return v, hv, nil
}

// lackingOn counts the commits no ref or HEAD of the host reaches. A commit the host does not have, or that is no
// commit there, counts without a walk; the rest are walked once, from the commits down to what the refs reach, so the
// cost follows the work and not the history.
func lackingOn(ctx context.Context, git HostGit, commits []string) (int, error) {
	out, err := git(ctx, strings.Join(commits, "\n")+"\n", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return 0, err
	}
	held := map[string]bool{} // commits the host holds: first those it has as commits, then those a ref reaches
	var walk []string
	for _, l := range strings.Split(out, "\n") {
		if oid, typ, ok := strings.Cut(l, " "); ok && typ == "commit" && !held[oid] {
			held[oid], walk = true, append(walk, oid)
		}
	}
	if len(walk) > 0 {
		out, err = git(ctx, strings.Join(walk, "\n")+"\n", "rev-list", "--stdin", "--not", "--all")
		if err != nil {
			return 0, err
		}
		unreached := map[string]bool{}
		for _, l := range strings.Fields(out) {
			unreached[l] = true
		}
		for _, c := range walk {
			held[c] = !unreached[c]
		}
	}
	n := 0
	for _, c := range commits {
		if !held[c] {
			n++
		}
	}
	return n, nil
}
