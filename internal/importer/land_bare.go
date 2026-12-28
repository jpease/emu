package importer

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// Why emu land with no --branch leaves a branch out of the series it plans (LeftOutDoc.Reason, #215, D-535).
const (
	LeftLanded      = StateLanded            // the checked-out branch holds it
	LeftPushed      = StatePushed            // the checked-out branch's upstream holds it
	LeftPublished   = StatePublished         // emu land --push pushed this tip; it lands through its pull request
	LeftUnchanged   = "unchanged"            // still at a commit its task was seeded with: none of the task's work
	LeftSuperseded  = "superseded"           // another task's branch holds its work (emu task conflicts)
	LeftQueued      = "task_queued"          // its task waits for a slot of the machine cap
	LeftRunning     = "task_running"         // its task's session still runs
	LeftBasePassed  = "flagged_base_passed"  // verify flagged it and its base passed: the failure is its own
	LeftQuarantined = "quarantined"          // its task's workspace is quarantined
	LeftConflict    = "conflict"             // it conflicts with the checked-out branch or a branch planned before it
	LeftNothing     = "changes_nothing"      // it changes nothing once the branches planned before it land
	LeftUnread      = "unreadable"           // its task's branches could not be read
	LeftSnapshot    = "uncommitted_snapshot" // the export made it from uncommitted or stashed changes (IsSnapshot)
)

// leftWords is each reason as the nothing-to-land count names it, in the order the count lists them.
var leftWords = []struct{ reason, words string }{
	{LeftLanded, "landed"}, {LeftPushed, "pushed"}, {LeftPublished, "published"}, {LeftUnchanged, "unchanged"},
	{LeftSuperseded, "superseded"}, {LeftQueued, "of a queued task"}, {LeftRunning, "of a running task"},
	{LeftBasePassed, "flagged (base passed)"}, {LeftQuarantined, "quarantined"}, {LeftConflict, "conflicting"},
	{LeftNothing, "changing nothing"}, {LeftSnapshot, "uncommitted snapshots"}, {LeftUnread, "unreadable"},
}

// LeftOutDoc is a branch emu land with no --branch left out of its series, and why: Reason a Left* constant, Detail
// emu's words for it. Paths are a conflict's paths (at most MaxConflictPaths), and Fix, for a task's branch that
// conflicts, the emu task send that asks the task to rebase (ConflictFixes). Branch, Detail and Paths carry the
// session's names, sanitized: the entry is marked untrusted.
type LeftOutDoc struct {
	Task string `json:"task"` // "" for the repo's own workspace and a named one
	// WorkspaceName is the named workspace of the branch; "" for the repo's own and a task's.
	WorkspaceName string      `json:"workspace_name"`
	Branch        string      `json:"branch"` // "" when its task's branches could not be read
	Commit        string      `json:"commit"`
	Reason        string      `json:"reason"`
	Detail        string      `json:"detail"`
	Paths         []string    `json:"paths"`
	Fix           *sys.Action `json:"fix"`
	Untrusted     bool        `json:"untrusted"`
}

// LandCandidate is a branch emu land with no --branch may land: Branch (the raw name, BranchStatus.Ref) at Commit,
// imported from the workspace Slug: the repo's own, the named one Workspace, or task Task's. Issues are the issues the task's record
// holds, for a --new-branch name; Finished is when emu recorded the task's latest state, which orders the series
// (OrderLand). Every field comes from refs and emu's records.
type LandCandidate struct {
	Task      string
	Workspace repopkg.WorkspaceName
	Slug      repopkg.Slug
	Branch    string
	Commit    string
	Issues    []int
	Finished  time.Time
}

// Landables is what emu land with no --branch reads from one source, the repo's own workspace or its tasks: each
// branch it may land, and each it leaves out.
type Landables struct {
	Candidates []LandCandidate
	LeftOut    []LeftOutDoc
}

// Leave adds branch s of task to l's left out, with reason and detail.
func (l *Landables) Leave(task string, s BranchStatus, reason, detail string) {
	l.leave(LandCandidate{Task: task}, s, reason, detail)
}

// leave adds branch s of c's workspace to l's left out, with reason and detail.
func (l *Landables) leave(c LandCandidate, s BranchStatus, reason, detail string) {
	l.LeftOut = append(l.LeftOut, LeftOutDoc{Task: c.Task, WorkspaceName: c.Workspace.String(), Branch: s.Branch, Commit: s.Commit, Reason: reason, Detail: detail, Paths: []string{}, Untrusted: true})
}

// IsSnapshot reports whether branch (its raw name) is one the export makes from uncommitted or stashed changes rather
// than from commits of the session, on any route.
func IsSnapshot(branch string) bool {
	_, branch = SplitRoute(branch)
	return branch == workspace.WipBranch || strings.HasPrefix(branch, wsscript.WorktreeBranchPrefix) ||
		strings.HasPrefix(branch, wsscript.StashBranchPrefix)
}

// Take adds c, whose status is s, to l: left out unless its state is imported or reviewed, when it is a snapshot of
// uncommitted or stashed changes (IsSnapshot), and when verify flagged it while its base passed (the failure is its
// own); otherwise a candidate. A flagged branch whose base failed too, or
// has no base result, is a candidate: the window shows the flag beside its base, and the flag stays (D-148).
func (l *Landables) Take(c LandCandidate, s BranchStatus) {
	switch {
	case s.State == StateLanded:
		l.Leave(c.Task, s, LeftLanded, "the checked-out branch holds it")
	case s.State == StatePushed:
		l.Leave(c.Task, s, LeftPushed, "the checked-out branch's upstream holds it")
	case s.State == StatePublished:
		l.Leave(c.Task, s, LeftPublished, "emu land --push pushed this tip; it lands through its pull request")
	case s.State != StateImported && s.State != StateReviewed:
		l.Leave(c.Task, s, s.State, "its state is "+s.State)
	case IsSnapshot(c.Branch):
		l.Leave(c.Task, s, LeftSnapshot, "it is emu's snapshot of uncommitted or stashed changes; review it, and land it with --branch if you want it")
	case s.Verify == VerifyFlagged && s.VerifyBase == "passed":
		l.Leave(c.Task, s, LeftBasePassed, "verify flagged it and its base passed: the failure is its own")
	default:
		l.Candidates = append(l.Candidates, c)
	}
}

// RefuseFlagged refuses emu land --import when verify flagged a branch of states, those of the workspace it imported,
// that could land, whatever its base did. A snapshot of uncommitted changes never lands there, so its flag is passed
// over. t is that workspace and the repo as given, for the command the refusal names.
func RefuseFlagged(states []BranchStatus, t LandTarget) error {
	for _, s := range states {
		if (s.State == StateImported || s.State == StateReviewed) && s.Verify == VerifyFlagged && !IsSnapshot(s.Ref) {
			t.Branch = s.Ref
			return sys.Refuse(fmt.Sprintf("verify flagged %s (%s); nothing landed", s.Branch, short12(s.Commit)), t.reviewTry())
		}
	}
	return nil
}

// OrderLand is cs in the order emu land with no --branch lands them (D-536): the repo's own workspace's first, then
// its named ones' by name, then each task's in the order the tasks finished (Finished, then the task's name), each workspace's in the order given;
// and a branch built on another of them (whose tip its own tip reaches) after that one. Which tip reaches which is read
// once per candidate, as the commits it has that the checked-out branch lacks; one git cannot list is built on none.
func OrderLand(repo string, cs []LandCandidate) []LandCandidate {
	head := resolve(repo, "HEAD")
	reach := make(map[string]map[string]bool, len(cs))
	for _, c := range cs {
		args := []string{c.Commit}
		if head != "" {
			args = append(args, "^"+head)
		}
		ids, _ := revList(repo, args...)
		set := make(map[string]bool, len(ids))
		for _, id := range ids {
			set[id] = true
		}
		reach[c.Commit] = set
	}
	return orderLand(cs, func(a, b string) bool { return a != b && reach[b][a] })
}

// orderLand is OrderLand with under(a, b) saying whether tip b is built on tip a: a strict partial order.
func orderLand(cs []LandCandidate, under func(a, b string) bool) []LandCandidate {
	rest := slices.Clone(cs)
	slices.SortStableFunc(rest, func(a, b LandCandidate) int {
		if (a.Task == "") != (b.Task == "") {
			if a.Task == "" {
				return -1
			}
			return 1
		}
		if c := a.Finished.Compare(b.Finished); c != 0 {
			return c
		}
		return strings.Compare(a.Task, b.Task)
	})
	out := make([]LandCandidate, 0, len(rest))
	for len(rest) > 0 {
		i := slices.IndexFunc(rest, func(c LandCandidate) bool {
			return !slices.ContainsFunc(rest, func(d LandCandidate) bool { return under(d.Commit, c.Commit) })
		})
		out = append(out, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	return out
}

// stepLeftOut is a refusal of one step that emu land with no --branch turns into leaving its branch out
// (PrepareLandable): reason a Left* constant (landed, pushed, conflict or changes_nothing), commit the branch's tip,
// and for a conflict every conflicting path, as git names it. Its text is the refusal PrepareLand gives.
type stepLeftOut struct {
	err    error
	reason string
	commit string
	paths  []string
}

func (e *stepLeftOut) Error() string { return e.err.Error() }
func (e *stepLeftOut) Unwrap() error { return e.err }

// doc is the step of t left out after the kept steps, measured against cur, the checked-out branch into.
func (e *stepLeftOut) doc(t LandTarget, kept []LandStep, cur, into string) LeftOutDoc {
	d := LeftOutDoc{Task: t.Task, WorkspaceName: t.name().String(), Branch: sys.SanitizeLine(t.Branch), Commit: e.commit, Reason: e.reason, Paths: []string{}, Untrusted: true}
	switch e.reason {
	case LeftLanded:
		d.Detail = "the checked-out branch holds it"
	case LeftPushed:
		d.Detail = "the checked-out branch's upstream holds it"
	case LeftNothing:
		d.Detail = "it changes nothing in the checked-out branch " + into
		if len(kept) > 0 {
			d.Detail = "it changes nothing once the branches planned before it land"
		}
	case LeftConflict:
		for _, p := range e.paths[:min(MaxConflictPaths, len(e.paths))] {
			d.Paths = append(d.Paths, sys.SanitizeLine(p))
		}
		in := strings.Join(d.Paths, ", ")
		if more := len(e.paths) - len(d.Paths); more > 0 {
			in += fmt.Sprintf(" and %d more", more)
		}
		d.Detail = "it conflicts with " + conflictWith(t.Root, e.commit, kept, cur, into) + " in " + in
	}
	return d
}

// conflictWith names what commit's merge conflicts with, once it conflicted on the checked-out branch into (at cur)
// after the kept steps: that branch when it conflicts there alone, else the first kept step it conflicts with, else
// the kept steps together.
func conflictWith(repo, commit string, kept []LandStep, cur, into string) string {
	host := "the checked-out branch " + into
	drivers, err := repopkg.DriversOff(repo)
	if len(kept) == 0 || err != nil {
		return host
	}
	if m, err := mergeTree(repo, drivers, "", cur, commit); err == nil && m.conflicted {
		return host
	}
	for _, s := range kept {
		if m, err := mergeTree(repo, drivers, "", s.Commit, commit); err == nil && m.conflicted {
			return sideText(s.Target, s.Commit) + ", planned before it"
		}
	}
	return "the branches planned before it"
}

// workspaceText names in a line the workspace of a branch: a task's, a named one, or the repo's own.
func workspaceText(task, name string) string {
	switch {
	case task != "":
		return "task " + task
	case name != "":
		return "workspace " + name
	}
	return "the repo's own workspace"
}

// NamedText lists the steps of p that come from a named workspace, one line each; "" for none. The confirmation has no
// field for the workspace.
func NamedText(p LandPlan) string {
	var b strings.Builder
	for _, s := range p.Steps {
		if s.Target.name() != (repopkg.WorkspaceName{}) {
			b.WriteString("From " + sideText(s.Target, s.Commit) + "\n")
		}
	}
	return b.String()
}

// sideText names t's branch at commit in a line, with its workspace.
func sideText(t LandTarget, commit string) string {
	return fmt.Sprintf("%s branch %s (%s)", workspaceText(t.Task, t.name().String()), sys.SanitizeLine(t.Branch), short12(commit))
}

// ConflictFixes gives each conflict of a task's branch in left its fix: emu task send NAME --base into, which resumes
// the task on into, where the series lands, with text asking it to rebase (D-537). A branch of the repo's own
// workspace has no task to ask, and gets none.
func ConflictFixes(left []LeftOutDoc, into, repoArg string) {
	for i, l := range left {
		if l.Reason != LeftConflict || l.Task == "" {
			continue
		}
		fix := sys.NewOwnerAction("send", "emu", "task", "send", l.Task, "--base", into, "--text",
			"rebase onto "+into+" and resolve the conflicts with it", repoArg)
		left[i].Fix = &fix
	}
}

// routineLeftOut reports whether a branch left out for reason needs nothing from the owner: its work is already in, or
// none of it is its own, or another branch of the series holds it. The text counts these; it lists the others.
func routineLeftOut(reason string) bool {
	switch reason {
	case LeftLanded, LeftPushed, LeftPublished, LeftUnchanged, LeftSuperseded, LeftNothing:
		return true
	}
	return false
}

// LeftOutText is what emu land prints before the window about the branches it left out of the series: one line each,
// in words, for those that need the owner (a conflict with its fix under it, a flag whose base passed, an unfinished,
// quarantined or unreadable task), then one line counting the rest by reason. --json keeps every entry.
func LeftOutText(left []LeftOutDoc) string {
	var b strings.Builder
	attention := attentionText(left)
	routine := countsText(left, routineLeftOut)
	switch {
	case attention != "":
		b.WriteString("Left out of the series:\n" + attention)
		if routine != "" {
			b.WriteString("Also left out: " + routine + ".\n")
		}
	case routine != "":
		b.WriteString("Left out of the series: " + routine + ".\n")
	}
	return b.String()
}

// attentionText is a line for each of left that needs the owner, with a conflict's fix under it; "" for none.
func attentionText(left []LeftOutDoc) string {
	var b strings.Builder
	for _, l := range left {
		if routineLeftOut(l.Reason) {
			continue
		}
		who := workspaceText(l.Task, l.WorkspaceName)
		if l.Branch != "" || l.Commit != "" {
			who += fmt.Sprintf(" branch %s (%s)", l.Branch, short12(l.Commit))
		}
		fmt.Fprintf(&b, "  %s: %s\n", who, l.Detail)
		if l.Fix != nil {
			fmt.Fprintf(&b, "    fix: %s\n", l.Fix.Command)
		}
	}
	return b.String()
}

// countsText counts the entries of left whose reason keep takes, by reason in words ("6 pushed, 7 unchanged"); ""
// for none.
func countsText(left []LeftOutDoc, keep func(reason string) bool) string {
	n := map[string]int{}
	for _, l := range left {
		if keep(l.Reason) {
			n[l.Reason]++
		}
	}
	var parts []string
	for _, w := range leftWords {
		if n[w.reason] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[w.reason], w.words))
			delete(n, w.reason)
		}
	}
	for _, r := range slices.Sorted(maps.Keys(n)) {
		parts = append(parts, fmt.Sprintf("%d %s", n[r], strings.ReplaceAll(r, "_", " ")))
	}
	return strings.Join(parts, ", ")
}

// NothingToLandText says that emu land with no --branch found nothing to land in repo: a line for each branch left out
// that needs the owner (as LeftOutText lists them), then how many it left out for each reason.
func NothingToLandText(repo string, left []LeftOutDoc) string {
	if len(left) == 0 {
		return "Nothing to land in " + repo + ": no imported branch.\n"
	}
	all := countsText(left, func(string) bool { return true })
	if attention := attentionText(left); attention != "" {
		return "Left out of the series:\n" + attention + "Nothing to land in " + repo + ": " + all + ".\n"
	}
	return "Nothing to land in " + repo + ": " + all + ".\n"
}

// maxNewBranch is the longest name NewBranchName gives, in bytes: well under the 255 bytes a file name, and so a loose
// ref's last component, may have, and short enough to read in git branch, a prompt or a pull request's head.
const maxNewBranch = 100

// NewBranchName is the branch emu land --new-branch lands p into (D-539): land/ and the issue numbers the records of
// p's tasks hold, ascending, then the name of each of its tasks that holds none, in name order, all joined by "-"
// (land/205-210-fix-login). Each part is emu's own: a number given at the task's start, a validated task name. The
// repo's own workspace adds no part; a plan of its branches alone is land/<its first commit's 12 hex digits>. A name
// longer than maxNewBranch keeps the first parts that fit and ends in -and-N-more for the N it drops.
func NewBranchName(p LandPlan) string {
	var nums []int
	var names []string
	for _, s := range p.Steps {
		switch t := s.Target; {
		case t.Task == "":
		case len(t.Issues) == 0:
			names = append(names, t.Task)
		default:
			nums = append(nums, t.Issues...)
		}
	}
	slices.Sort(nums)
	slices.Sort(names)
	var parts []string
	for _, n := range slices.Compact(nums) {
		parts = append(parts, strconv.Itoa(n))
	}
	parts = append(parts, slices.Compact(names)...)
	if len(parts) == 0 {
		return "land/" + short12(p.Steps[0].Commit)
	}
	// One part always fits: a task name has at most repopkg.MaxTaskName bytes, an issue number at most 19 digits.
	name := "land/" + strings.Join(parts, "-")
	for k := len(parts) - 1; len(name) > maxNewBranch && k > 0; k-- {
		name = fmt.Sprintf("land/%s-and-%d-more", strings.Join(parts[:k], "-"), len(parts)-k)
	}
	return name
}

// CheckNewBranch refuses name, the branch emu land --new-branch would create in repo, when repo already has it, or
// has a branch above or below it (land or land/x/y for land/x), which git cannot hold beside it.
func CheckNewBranch(repo, name string) error {
	if resolve(repo, "refs/heads/"+name) != "" {
		return sys.Refuse(fmt.Sprintf("%s already has a branch %s, which emu land --new-branch creates; nothing landed", repo, name),
			"git -C "+sys.ShellQuote(repo)+" switch "+name)
	}
	for i := range len(name) {
		if name[i] == '/' && resolve(repo, "refs/heads/"+name[:i]) != "" {
			return branchInTheWay(repo, name[:i], name)
		}
	}
	out, err := reviewOutput(repo, "for-each-ref", "--count=1", "--format=%(refname)", "refs/heads/"+name+"/")
	if err != nil {
		return sys.Errorf("git for-each-ref %s: %v; nothing landed", repo, err)
	}
	if below, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/"); ok {
		return branchInTheWay(repo, below, name)
	}
	return nil
}

// branchInTheWay is CheckNewBranch's refusal of name for repo's branch other.
func branchInTheWay(repo, other, name string) error {
	other = sys.SanitizeLine(other)
	return sys.Refuse(fmt.Sprintf("%s has a branch %s, so git cannot create %s for emu land --new-branch; nothing landed", repo, other,
		sys.SanitizeLine(name)), "git -C "+sys.ShellQuote(repo)+" branch -m "+sys.ShellQuote(other)+" NEW-NAME")
}

// SwitchNewBranch creates branch name at p's head and checks it out, for emu land --new-branch once the owner
// confirmed p and under the import lock (D-539). HEAD must still be on p.Ref at p.Head with a tree p can land into, so the
// index and the work tree stay as they are: git update-ref creates the branch (refusing one that exists) and git
// symbolic-ref moves HEAD, and no hook runs. p then lands into the new branch. undo puts HEAD back on the branch it was
// on and deletes the new one, for a landing that landed nothing; it does nothing while journal holds a landing, or
// once the new branch is no longer checked out at p's head.
func SwitchNewBranch(p *LandPlan, name, journal string) (undo func() error, err error) {
	repo := p.Steps[0].Target.Root
	ref, cur, err := checkHostTree(repo, false, p.overEdits)
	if err != nil {
		return nil, err
	}
	if ref != p.Ref || cur != p.Head {
		args := make([]string, len(p.Steps))
		for i, s := range p.Steps {
			args[i] = s.Target.landArgs()
		}
		return nil, sys.Refuse(fmt.Sprintf("the checked-out branch of %s changed after the confirmation; nothing landed\n  confirmed %s at %s, now %s at %s",
			repo, strings.TrimPrefix(p.Ref, "refs/heads/"), short12(p.Head), strings.TrimPrefix(ref, "refs/heads/"), short12(cur)),
			"emu land --new-branch "+strings.Join(args, " ")+repoSuffix(p.Steps[0].Target.RepoArg))
	}
	nref, old := "refs/heads/"+name, p.Ref
	if err := gitRun(repo, nil, "update-ref", "-m", "emu land --new-branch", nref, cur, ""); err != nil {
		return nil, sys.Refuse(fmt.Sprintf("cannot create branch %s in %s: %v; nothing landed", name, repo, err), "git -C "+sys.ShellQuote(repo)+" switch "+name)
	}
	if err := gitRun(repo, nil, "symbolic-ref", "-m", "emu land --new-branch", "HEAD", nref); err != nil {
		if derr := gitRun(repo, nil, "update-ref", "-d", nref, cur); derr != nil {
			return nil, sys.Errorf("cannot switch %s to %s: %v; nothing landed, and %s is left at %s: %v", repo, name, err, name, short12(cur), derr)
		}
		return nil, sys.Errorf("cannot switch %s to %s: %v; nothing landed", repo, name, err)
	}
	p.Ref, p.NewBranch = nref, true
	return func() error {
		if exists(journal) {
			return nil
		}
		out, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
		if err != nil || strings.TrimSpace(string(out)) != nref || resolve(repo, nref) != cur {
			return nil
		}
		if err := gitRun(repo, nil, "symbolic-ref", "-m", "emu land --new-branch: nothing landed", "HEAD", old); err != nil {
			return sys.Errorf("nothing landed, and %s is still checked out: %v", name, err)
		}
		if err := gitRun(repo, nil, "update-ref", "-d", nref, cur); err != nil {
			return sys.Errorf("nothing landed, and branch %s is left at %s: %v", name, short12(cur), err)
		}
		return nil
	}, nil
}

// CheckUpstream fetches the upstream of repo's checked-out branch, as emu land --push fetches its base (fetchBase:
// that branch alone, hooks off, no tags), and refuses when the checked-out branch is behind it, naming git pull
// --ff-only (D-538): on a stale base, work a merged pull request already holds reads as landable or conflicting. A
// branch with no upstream, or HEAD off a branch (which PrepareLand refuses), checks nothing; an upstream on the local
// repo (remote ".") is read without a fetch, and one given as a URL or a path without a tracking ref.
func CheckUpstream(repo string) error {
	out, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if err != nil || !ok {
		return nil
	}
	r, _ := reviewOutput(repo, "config", "--get", "branch."+name+".remote")
	m, _ := reviewOutput(repo, "config", "--get", "branch."+name+".merge")
	remote, merge := strings.TrimSpace(string(r)), strings.TrimSpace(string(m))
	base, ok := strings.CutPrefix(merge, "refs/heads/")
	if remote == "" || !ok {
		return nil
	}
	if _, err := repopkg.ParseBranchName(base); err != nil || strings.HasPrefix(remote, "-") {
		return sys.RefuseNoTry(fmt.Sprintf("the upstream of %s in %s is %s on %s, not a branch emu can fetch; nothing planned",
			sys.SanitizeLine(name), repo, sys.SanitizeLine(merge), ghctx.ShowURL(remote)))
	}
	up, shown := resolve(repo, merge), base
	if remote != "." {
		if up, shown, err = fetchUpstream(repo, remote, base); err != nil {
			return err
		}
	}
	cur := resolve(repo, "HEAD")
	if up == "" || cur == "" || isAncestor(repo, up, cur) {
		return nil
	}
	behind, err := revList(repo, up, "^"+cur)
	if err != nil {
		return err
	}
	return sys.Refuse(fmt.Sprintf("%s in %s is %d commit(s) behind its upstream %s; nothing planned",
		sys.SanitizeLine(name), repo, len(behind), sys.SanitizeLine(shown)), "git -C "+sys.ShellQuote(repo)+" pull --ff-only")
}

// fetchUpstream fetches base from remote, the upstream's remote as git config names it, and returns the commit and
// the upstream's name as a message shows it. A configured remote is fetched into its tracking ref (fetchBase);
// anything else is a URL or a path (fetchUnnamedBase).
func fetchUpstream(repo, remote, base string) (commit, shown string, err error) {
	names, err := reviewOutput(repo, "remote")
	if err != nil {
		return "", "", sys.Errorf("git remote %s: %v; nothing planned", repo, err)
	}
	if slices.Contains(strings.Split(string(names), "\n"), remote) {
		commit, err = fetchBase(repo, remote, base, "nothing planned")
		return commit, remote + "/" + base, err
	}
	commit, err = fetchUnnamedBase(repo, remote, base)
	return commit, ghctx.ShowURL(remote) + " " + base, err
}

// fetchUnnamedBase is fetchBase for a remote given as a URL or a path, which has no tracking ref to fetch into: it
// asks for base's commit and then fetches the branch, writing no ref and not the owner's FETCH_HEAD. The URL can hold
// credentials, so every message, git's own text included, goes through hideCredentials.
func fetchUnnamedBase(repo, remote, base string) (string, error) {
	fail := func(what string) (string, error) {
		return "", sys.Errorf("%s; nothing planned", hideCredentials(what, remote))
	}
	commit, err := remoteHead(repo, remote, base)
	if err != nil {
		return fail(err.Error())
	}
	if commit == "" {
		return fail(fmt.Sprintf("%s has no branch %s", remote, base))
	}
	cmd, ctx, cancel := repopkg.GitBounded(repo, "fetch", "-q", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head",
		remote, "refs/heads/"+base)
	defer cancel()
	var said bytes.Buffer
	cmd.Stderr = &said
	if err := repopkg.Bounded(ctx, cmd.Run(), "git fetch"); err != nil {
		return fail(fmt.Sprintf("cannot fetch %s from %s: %v (%s)", base, remote, err, strings.TrimSpace(said.String())))
	}
	if resolve(repo, commit) != commit {
		return fail(fmt.Sprintf("%s on %s moved during the fetch", base, remote))
	}
	return commit, nil
}

// urlText is a URL with a scheme inside a message.
var urlText = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s'"]+`)

// hideCredentials is msg as one safe line, with remote and every other URL in it (git may name one insteadOf made of
// remote) shown without its credentials (ghctx.ShowURL).
func hideCredentials(msg, remote string) string {
	msg = strings.ReplaceAll(msg, remote, ghctx.ShowURL(remote))
	return sys.SanitizeLine(urlText.ReplaceAllStringFunc(msg, ghctx.ShowURL))
}
