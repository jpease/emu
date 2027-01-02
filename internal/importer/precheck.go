package importer

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// PrecheckPolicy is what the in-session import pre-check (#281, cmd/emu-precheck) applies: the host policy an import
// of the session's repo applies, and the host's HEAD at session start, which stands in for the HEAD emu import
// compares each branch with. emu stages it as JSON beside the helper, read-only in the session; the agent can read
// all of it (DECISIONS D-144).
type PrecheckPolicy struct {
	HostHead         string   `json:"host_head"` // "" when the host repo's HEAD is unborn
	AcceptRiskyPaths []string `json:"accept_risky_paths"`
	BlockPaths       []string `json:"block_paths"`
	Context          []string `json:"context"`
	// AcknowledgedSecrets names findings by commit, path, rule and line, never their values.
	AcknowledgedSecrets []string `json:"acknowledged_secrets"`
}

// NewPrecheckPolicy is a's paths and acknowledged_secrets with hostHead. a.Accept, which only the owner's flags set, is
// not carried. The acknowledged findings go along so that the pre-check does not advise rewriting a commit the owner
// passed over, which would end the entry (D-828).
func NewPrecheckPolicy(a Acceptance, hostHead string) PrecheckPolicy {
	return PrecheckPolicy{HostHead: hostHead, AcceptRiskyPaths: a.Paths, BlockPaths: a.Block, Context: a.Context,
		AcknowledgedSecrets: a.Acknowledged}
}

func (p PrecheckPolicy) acceptance() Acceptance {
	return Acceptance{Paths: p.AcceptRiskyPaths, Block: p.BlockPaths, Context: p.Context, Acknowledged: p.AcknowledgedSecrets}
}

// acceptedText lists the host policy's accept_risky_paths for the agent (D-144).
func (p PrecheckPolicy) acceptedText() string {
	if len(p.AcceptRiskyPaths) == 0 {
		return "accept_risky_paths (host policy): none; every hook or agent config change blocks emu import\n"
	}
	quoted := make([]string, len(p.AcceptRiskyPaths))
	for i, e := range p.AcceptRiskyPaths {
		quoted[i] = sys.SanitizeLine(e)
	}
	return "accept_risky_paths (host policy; changes below these pass emu import and are listed for the owner's review): " +
		strings.Join(quoted, ", ") + "\n"
}

// Precheck writes to w the report emu import prints for each local branch of the workspace at repo, and for HEAD when
// it is detached, with every commit since the branch left from assessed as the import assesses it: from is base when
// set, else the host's HEAD at session start. Branches with no commit since are skipped. It ends with the host
// policy's accept_risky_paths and the verdict, and returns whether emu import would refuse the workspace.
// Uncommitted changes are not read (emu import checks them as the export's WIP commit).
func Precheck(w io.Writer, repo string, p PrecheckPolicy, base string) (bool, error) {
	from, err := precheckFrom(repo, p.HostHead, base)
	if err != nil {
		return false, err
	}
	rs, err := precheckReports(repo, from, p.acceptance())
	if err != nil {
		return false, err
	}
	var blocked []string
	var b strings.Builder
	for _, r := range rs {
		b.WriteString(r.String())
		if r.precheckBlocks() {
			blocked = append(blocked, sys.SanitizeLine(r.branch))
		}
	}
	if len(rs) == 0 {
		b.WriteString("No commits since " + fromLabel(from) + ".\n")
	}
	b.WriteString(p.acceptedText())
	if len(blocked) > 0 {
		b.WriteString("emu import would refuse this workspace: " + strings.Join(blocked, ", ") + " blocks (above). It reads every " +
			"commit, so a later commit that undoes a change does not clear it: drop or rewrite the commit (git reset --soft BASE, " +
			"then commit again without the change; no editor needed) before the session ends, or leave it for the owner to decide.\n")
	} else {
		b.WriteString("Nothing above would stop emu import; the owner still reviews what it lists.\n")
	}
	_, err = io.WriteString(w, b.String())
	return len(blocked) > 0, err
}

// precheckFrom is the commit the pre-check compares with: base when set, else hostHead ("" when the host's HEAD was
// unborn), which must be in the workspace.
func precheckFrom(repo, hostHead, base string) (string, error) {
	if base != "" {
		out, err := repopkg.Git(context.Background(), repo, "rev-parse", "-q", "--verify", base+"^{commit}")
		if err != nil {
			return "", sys.Errorf("--base %s is not a commit", sys.SanitizeLine(base))
		}
		return strings.TrimSpace(out), nil
	}
	if hostHead == "" {
		return "", nil
	}
	if _, err := repopkg.Git(context.Background(), repo, "cat-file", "-e", hostHead+"^{commit}"); err != nil {
		return "", sys.Errorf("the host's HEAD at session start (%s) is not in this workspace (the host moved on since it was seeded), "+
			"so the range emu import will read is unknown; name the commit your work started from with --base REV", short(hostHead))
	}
	return hostHead, nil
}

// fromLabel names from in a report, as the branch a report's commits are counted against.
func fromLabel(from string) string {
	if from == "" {
		return "the host's unborn HEAD"
	}
	return "the host's HEAD " + short(from)
}

// precheckReports reads the report of each workspace branch with commits since from.
func precheckReports(repo, from string, a Acceptance) ([]branchReport, error) {
	heads, err := workspaceHeads(repo)
	if err != nil {
		return nil, err
	}
	var rs []branchReport
	for _, h := range heads {
		ahead := h.sha
		if from != "" {
			ahead = from + ".." + h.sha
		}
		n, err := repopkg.Git(context.Background(), repo, "rev-list", "--count", ahead)
		if err != nil {
			return nil, sys.Errorf("cannot count the commits of %s", sys.SanitizeLine(h.branch))
		}
		if strings.TrimSpace(n) == "0" {
			continue
		}
		r, err := readBranchFrom(repo, from, h, fromLabel(from), a)
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// workspaceHeads is what an export bundles of the main work tree's commits: every local branch, and HEAD as
// DetachedBranch when it is on none.
func workspaceHeads(repo string) ([]head, error) {
	out, err := repopkg.Git(context.Background(), repo, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/")
	if err != nil {
		return nil, sys.Errorf("cannot list the branches of %s", repo)
	}
	var hs []head
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		sha, ref, ok := strings.Cut(l, " ")
		if ok {
			hs = append(hs, head{sha: sha, branch: strings.TrimPrefix(ref, "refs/heads/")})
		}
	}
	if _, err := repopkg.Git(context.Background(), repo, "symbolic-ref", "-q", "HEAD"); err != nil {
		if sha, err := repopkg.Git(context.Background(), repo, "rev-parse", "-q", "--verify", "HEAD^{commit}"); err == nil {
			hs = append(hs, head{sha: strings.TrimSpace(sha), branch: DetachedBranch})
		}
	}
	return hs, nil
}

// stagedLabel names the pending commit in a staged report.
const stagedLabel = "the commit being made"

// PrecheckStaged checks the commit being made, git's index on top of HEAD as a pre-commit hook sees it, as emu import
// checks each commit, and returns whether it would block the import. A flagged path the branch, with this commit,
// leaves as the host's HEAD at session start has it is dropped: an amend that takes a change back out clears it. So is
// what a merge being concluded takes unchanged from that history (withoutMergeHead).
// It writes nothing when the commit is flagged for nothing.
func PrecheckStaged(w io.Writer, repo string, p PrecheckPolicy) (bool, error) {
	parent := ""
	if out, err := repopkg.Git(context.Background(), repo, "rev-parse", "-q", "--verify", "HEAD^{commit}"); err == nil {
		parent = strings.TrimSpace(out)
	}
	pending, err := pendingCommit(repo, parent)
	if err != nil {
		return false, sys.Errorf("cannot read the commit being made: %v", err)
	}
	r, err := readBranchFrom(repo, parent, head{branch: stagedLabel, sha: pending}, "HEAD", p.acceptance())
	if err != nil {
		return false, err
	}
	if p.HostHead != "" {
		if base, commit, err := mergeBase(repo, p.HostHead, pending); err == nil && commit {
			if cs, err := diffChanges(repo, base, pending); err == nil {
				r.v = r.v.within(cs)
			}
		}
		withoutMergeHead(repo, p.HostHead, pending, &r)
	}
	if !r.flagged() {
		return false, nil
	}
	text := "emu pre-check of " + stagedLabel + " (what emu import will report):\n" + r.flagsText()
	blocks := r.precheckBlocks()
	if blocks {
		text += "emu import would refuse a branch holding this commit. Leave the change out, or commit it with " +
			"git commit --no-verify and leave it for the owner to decide; a later commit that undoes it does not clear it.\n"
	}
	_, err = io.WriteString(w, text)
	return blocks, err
}

// pendingCommit writes the index's tree as a commit on parent ("" for none) and returns its name. The commit is
// unreferenced; git's gc removes it. Its author and date are fixed, so the same index gives the same commit.
func pendingCommit(repo, parent string) (string, error) {
	tree, err := repopkg.Git(context.Background(), repo, "write-tree")
	if err != nil {
		return "", err
	}
	args := []string{"-C", repo, "commit-tree", strings.TrimSpace(tree), "-m", "emu pre-check: " + stagedLabel}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	ctx, cancel := context.WithTimeout(context.Background(), repopkg.GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=emu", "GIT_AUTHOR_EMAIL=emu@localhost", "GIT_AUTHOR_DATE=@0 +0000",
		"GIT_COMMITTER_NAME=emu", "GIT_COMMITTER_EMAIL=emu@localhost", "GIT_COMMITTER_DATE=@0 +0000")
	out, err := cmd.Output()
	if err = repopkg.Bounded(ctx, err, "git commit-tree"); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// within is v without the flags on paths cs does not change.
func (v verdict) within(cs []change) verdict {
	keep := make(map[string]bool, len(cs))
	for _, c := range cs {
		keep[c.path] = true
	}
	only := func(fs []flag) []flag {
		var out []flag
		for _, f := range fs {
			if keep[f.path] {
				out = append(out, f)
			}
		}
		return out
	}
	return verdict{block: only(v.block), accepted: only(v.accepted), review: only(v.review)}
}

// flagged reports whether r lists anything beyond a clean or skipped secret scan.
func (r branchReport) flagged() bool {
	return len(r.v.block)+len(r.v.accepted)+len(r.v.review)+len(r.hidden)+len(r.large) > 0 || r.secrets.blocks()
}

// precheckBlocks is blocks for the pre-check: a secret scan that failed in the session is shown but says nothing of
// the import's own scan on the host, so only a finding counts.
func (r branchReport) precheckBlocks() bool { return len(r.v.block) > 0 || len(r.secrets.findings) > 0 }

// PrecheckPaths writes what emu import does with a change to each of paths (repo-relative, slash-separated) under p,
// then the host policy's accept_risky_paths, and returns whether any of them blocks. A path is taken as a regular
// file's: a symlink, a submodule or a file made executable is listed for review whatever its path.
func PrecheckPaths(w io.Writer, p PrecheckPolicy, paths []string) (bool, error) {
	a := p.acceptance()
	blocks := false
	var b strings.Builder
	for _, raw := range paths {
		pth := path.Clean(raw)
		v := assess([]change{{path: pth, oldMode: 0o100644, newMode: 0o100644}}, a)
		shown := sys.SanitizeLine(pth)
		switch {
		case len(v.block) > 0:
			blocks = true
			fmt.Fprintf(&b, "%s: blocks emu import (%s)\n", shown, v.block[0].why)
		case len(v.accepted) > 0:
			fmt.Fprintf(&b, "%s: passes emu import, accepted by the host policy (%s); listed for the owner's review\n", shown, v.accepted[0].why)
		case len(v.review) > 0:
			fmt.Fprintf(&b, "%s: passes emu import, listed for the owner's review before building (%s)\n", shown, v.review[0].why)
		default:
			fmt.Fprintf(&b, "%s: passes emu import\n", shown)
		}
	}
	b.WriteString(p.acceptedText())
	_, err := io.WriteString(w, b.String())
	return blocks, err
}
