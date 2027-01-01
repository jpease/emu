package importer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const LandUsage = `usage: emu land [--json] [--new-branch] [[--workspace NAME | --task NAME] --branch NAME ...] [--apply] [repo]
       emu land --import [--workspace NAME] [--new-branch] [repo]
       emu land [--json] --push [--workspace NAME | --task NAME] --branch NAME [repo]
       emu land --abort [repo]

Brings reviewed commits into the checked-out branch, or with --push pushes one to your remote for a pull request,
once you confirm them in emu's own window (Touch ID or the login password); nothing skips that confirmation.

  repo           the git repository (default: the one containing the current directory)
  --branch NAME  an imported branch to land (refs/agent/<slug>/NAME): its tip, as the window shows it. Given more
                 than once, the tips land in that order behind one confirmation: a series. With no --branch, emu
                 land plans the series itself from what is ready in every workspace of the repo
  --import       import the repo's own workspace first (as emu import), or the one --workspace names, print the diff of each branch that is ready, then
                 open the window. Stops at a blocked import and at a verify that flags a branch. Takes no --branch
  --workspace NAME  the --branch after it is one imported from the workspace emu run --workspace NAME made, not from
                 the repo's own; with a single --branch it may also come after it
  --task NAME    the --branch after it is a branch of the repo's task NAME (refs/agent/<task workspace>/NAME), not of
                 the repo's own workspace; with a single --branch it may also come after it
  --new-branch   once you confirm, create branch land/<issue numbers> at the checked-out commit, switch to it and
                 land there
  --apply        stage the commit's changes in the index and work tree for you to commit (and sign) instead of
                 merging it with hooks off. Takes a single --branch
  --push         push the commit to the policy's push_remote as branch emu/<task>/<sha12> instead of landing it;
                 the host tree is not touched. Takes a single --branch, not --apply or --new-branch
  --abort        undo a landing that was interrupted; for an interrupted push, forget it (the remote is left as it is)
  --json         print one JSON object on stdout instead of the text

Docs: {docs}/reference/landing.md#landing-a-commit
`

// LandOptions is the parsed emu land command line.
type LandOptions struct {
	RepoArg  string
	Branches []LandBranch // the branches to land, in order; none with --abort, or for emu land to plan them (land_bare.go)
	Apply    bool         // --apply: staged changes instead of a merge
	Push     bool         // --push: push the commit to the policy's remote instead of landing it (land_push.go)
	Abort    bool         // --abort: undo an interrupted landing
	Import   bool         // --import: import the workspace and show each ready branch's diff first (emu.ImportAndLand)
	// NewBranch is --new-branch: land into a new branch made at the checked-out commit once the owner confirmed
	// (NewBranchName, SwitchNewBranch).
	NewBranch bool
	JSON      bool // --json: write a LandDoc instead of text

	Workspace repopkg.WorkspaceName // --workspace with --import: the workspace to import
}

// LandBranch is one --branch of emu land, with the --task or --workspace that names its workspace (neither: the repo's
// own).
type LandBranch struct {
	landFrom
	Branch repopkg.BranchName
}

// landFrom is the workspace a --task or --workspace names for the --branch after it.
type landFrom struct {
	Task      *repopkg.TaskName
	Workspace repopkg.WorkspaceName
}

// Own says that f names the repo's own workspace.
func (f landFrom) Own() bool { return f == landFrom{} }

// ParseLand parses LandUsage's command lines, flags in any position. A --task or --workspace names the workspace of the
// --branch after it; with a single --branch it may come after it too. The branch is a flag, never an operand, so no name
// a session chose is read as a flag.
func ParseLand(args []string) (LandOptions, error) {
	args, asJSON := sys.TakeFlag(args, "--json")
	o := LandOptions{RepoArg: ".", JSON: asJSON}
	switches := map[string]*bool{"--apply": &o.Apply, "--push": &o.Push, "--new-branch": &o.NewBranch, "--abort": &o.Abort, "--import": &o.Import}
	var pos []string
	var from landFrom
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--branch" || a == "--task" || a == "--workspace":
			if i+1 >= len(args) {
				return LandOptions{}, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			if err := o.setValue(a, args[i], &from); err != nil {
				return LandOptions{}, err
			}
		case switches[a] != nil:
			*switches[a] = true
		case a == "-h" || a == "--help":
			return LandOptions{}, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return LandOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if err := o.trailingFrom(from); err != nil {
		return LandOptions{}, err
	}
	if len(pos) > 1 {
		return LandOptions{}, sys.UsageError{}
	}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return o, o.check()
}

// trailingFrom gives from, a --task or --workspace no --branch came after, to the single --branch before it, as emu land
// took it before a series, and a --workspace to --import; anywhere else it is refused.
func (o *LandOptions) trailingFrom(from landFrom) error {
	switch {
	case from.Own():
		return nil
	case o.Import && len(o.Branches) == 0 && from.Task == nil:
		o.Workspace = from.Workspace
		return nil
	case len(o.Branches) != 1 || !o.Branches[0].Own():
		return misplacedFrom()
	}
	o.Branches[0].landFrom = from
	return nil
}

func misplacedFrom() error {
	return sys.UsageError{Msg: "--task NAME or --workspace NAME goes before the --branch it names"}
}

// check refuses a combination of options emu land does not take.
func (o LandOptions) check() error {
	switch {
	case o.Abort && (len(o.Branches) > 0 || o.Apply || o.Push || o.NewBranch || o.Import):
		return sys.UsageError{Msg: "--abort takes no other option"}
	case o.Import && (len(o.Branches) > 0 || o.Apply || o.Push || o.JSON):
		return sys.UsageError{Msg: "--import takes no --branch, --apply, --push or --json"}
	case o.Push:
		return o.checkPush()
	case o.Apply && len(o.Branches) != 1:
		return sys.UsageError{Msg: "--apply takes a single --branch"}
	}
	return o.checkRepeats()
}

// checkRepeats refuses a --branch given twice for the same workspace.
func (o LandOptions) checkRepeats() error {
	for i, b := range o.Branches {
		if slices.ContainsFunc(o.Branches[:i], b.same) {
			return sys.UsageError{Msg: "--branch " + b.Branch.String() + " is given twice"}
		}
	}
	return nil
}

// same reports whether c names the same branch of the same workspace as b.
func (b LandBranch) same(c LandBranch) bool {
	return c.Branch == b.Branch && c.Workspace == b.Workspace && (c.Task == nil) == (b.Task == nil) && (c.Task == nil || *c.Task == *b.Task)
}

// checkPush refuses what --push does not take with it: --apply, --new-branch, or other than one --branch.
func (o LandOptions) checkPush() error {
	switch {
	case o.Apply || o.NewBranch:
		return sys.UsageError{Msg: "--push takes no --apply or --new-branch"}
	case len(o.Branches) != 1:
		return sys.UsageError{Msg: "--push takes a single --branch: a series lands locally"}
	}
	return nil
}

// setValue takes the value of --branch, --task or --workspace; the last two wait in *from for the --branch after them.
func (o *LandOptions) setValue(flag, v string, from *landFrom) error {
	if flag != "--branch" {
		if !from.Own() {
			return misplacedFrom()
		}
		var err error
		if flag == "--workspace" {
			from.Workspace, err = repopkg.ParseWorkspaceName(v)
		} else {
			var n repopkg.TaskName
			n, err = repopkg.ParseTaskName(v)
			from.Task = &n
		}
		if err != nil {
			return sys.UsageError{Msg: err.Error()}
		}
		return nil
	}
	b, err := repopkg.ParseBranchName(v)
	if err != nil {
		return sys.UsageError{Msg: err.Error()}
	}
	o.Branches = append(o.Branches, LandBranch{landFrom: *from, Branch: b})
	*from = landFrom{}
	return nil
}

// Confirmer shows the owner a landing and returns what the owner confirmed: emu-confirm in emu, a fake in tests.
// An error, including a cancel, means nothing is confirmed.
type Confirmer interface {
	ConfirmLanding(Confirmation) (Confirmed, error)
}

// Confirmed is the confirmer's answer: the commits the confirmation covered, in order, how the owner authenticated
// (workspace.ConfirmedTouchID or ConfirmedPassword), and the document's target (TargetLocal or TargetPush).
type Confirmed struct {
	Commits []string `json:"commits"`
	Method  string   `json:"method"`
	Target  string   `json:"target"`
}

// ConfirmationFormat names the document emu-confirm reads; it changes when the document's meaning does. /3 adds the
// target, the publish block of a push and the ci_config and closes_issues lists (#43, D-194); /4 adds each verify's
// result and base and a series' combined verify (D-530, D-531), so an emu-confirm that cannot show them refuses it.
const ConfirmationFormat = "emu-land-confirm/4"

// The targets of a Confirmation: a landing into the checked-out branch (what /2 meant), or a push to the remote the
// repo's policy names (land_push.go).
const (
	TargetLocal = "local"
	TargetPush  = "push"
)

// The ids of the import report's lists in a Confirmation. emu-confirm refuses a document without each of them,
// so no list can be left out of the window. ci_config is every changed path that is CI configuration (.github/workflows,
// .github/actions and the repo's ci_paths); closes_issues is every issue reference after a closing keyword in the
// messages of the commits the landing brings.
const (
	ListHooksAndAgentConfig = "hooks_and_agent_config"
	ListAcceptedByPolicy    = "accepted_by_host_policy"
	ListReviewBeforeBuild   = "review_before_building"
	ListHiddenCharacters    = "hidden_characters"
	ListLargeFiles          = "large_files"
	ListCIConfig            = "ci_config"
	ListClosesIssues        = "closes_issues"
)

// Confirmation is what the owner's confirmation shows, as emu-confirm reads it on stdin: one landing, or a series of
// them in the order they land, or one push. The fields outside an Untrusted are the host's and emu's own: the repo,
// the branch checked out there, commit and tree names emu resolved, the mode and the task names emu validated, and a
// push's remote, URL, repository, base and branch. Everything the session wrote is under an Untrusted, which
// emu-confirm shows only as marked, escaped display text and never uses in its own wording.
type Confirmation struct {
	Format string `json:"format"`
	Repo   string `json:"repo"`
	Target string `json:"target"` // TargetLocal or TargetPush
	// Into is the checked-out branch the commits land in, and Head its commit when the confirmation was made; for a
	// push, the remote base branch and the commit refs/remotes/<remote>/<base> held after the fetch.
	Into      string           `json:"into"`
	Head      string           `json:"head"`
	Tree      string           `json:"tree"`     // the tree the last landing leaves; a push's commit's tree
	Mode      string           `json:"mode"`     // workspace.LandMerge, or LandApply for a single landing; LandPush with TargetPush
	Publish   *ConfirmPublish  `json:"publish"`  // TargetPush only: where the commit goes
	Landings  []ConfirmLanding `json:"landings"` // in the order they land; a push has one
	Untrusted ConfirmSeries    `json:"untrusted"`
}

// ConfirmPublish is where a push sends its commit, every field the host's or emu's own: Remote is the policy's
// push_remote, PushURL its effective push URL (git remote get-url --push --all), Repo the policy's push_repo, Host the
// policy's gh_host (github.com when unset), Base the remote branch the push is measured against, and Head the branch
// emu names, emu/<task>/<sha12> or emu/land/<sha12>.
type ConfirmPublish struct {
	Remote  string `json:"remote"`
	PushURL string `json:"push_url"`
	Repo    string `json:"repo"`
	Host    string `json:"host"`
	Base    string `json:"base"`
	Head    string `json:"head"`
}

// ConfirmLanding is one commit of a Confirmation: the commit, the tree the checked-out branch has once it landed on
// the landings before it, its task, and the session's text about it.
type ConfirmLanding struct {
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
	Task   string `json:"task,omitempty"`
	// Reviewed says emu review --branch showed this exact commit at a terminal (its reviewed record). The window shows
	// the diff stat, not the diff; this tells the owner whether the diff itself was read.
	Reviewed  bool             `json:"reviewed"`
	Untrusted ConfirmationText `json:"untrusted"`
}

// ConfirmSeries is the session's text about the whole confirmation: the diff stat from HEAD to the tree the last
// landing leaves, which for a single landing is that landing's own, and for a series of two or more the verify result
// of that tree (VerifyCombined), not_run when it did not run; null for a single landing and a push.
type ConfirmSeries struct {
	DiffStat string         `json:"diff_stat"`
	Verify   *ConfirmVerify `json:"verify"`
}

// ConfirmationText is the session's text the confirmation shows for one landing, sanitized as emu review shows it.
type ConfirmationText struct {
	Branch   string         `json:"branch"`
	Commit   string         `json:"commit"`    // the commit as `git show -s --format=fuller` prints it: author, committer, dates, message
	Commits  []string       `json:"commits"`   // every commit the landing brings, newest first: full name and subject
	DiffStat string         `json:"diff_stat"` // from the tree the landings before it leave
	Lists    []ConfirmList  `json:"lists"`     // one per List* id, in that order, empty ones too
	Secrets  ConfirmSecrets `json:"secrets"`
	Verify   ConfirmVerify  `json:"verify"`
}

// ConfirmList is one list of the import report: every entry, a path and why it is listed.
type ConfirmList struct {
	ID      string   `json:"id"`
	Entries []string `json:"entries"`
}

// ConfirmSecrets is the gitleaks scan: State as SecretsDoc names it, each finding without the secret.
type ConfirmSecrets struct {
	State    string   `json:"state"`
	Failure  string   `json:"failure,omitempty"`
	Findings []string `json:"findings"`
}

// ConfirmVerify is the verify result of the commit: State as VerifyDoc names it (not_run is its own state), Result
// as BranchDoc's verify_result names it (passed, flagged or not_run), Base the base's state beside a flagged result
// (flagBase; absent otherwise), and Detail what emu review prints for it, with the last lines of its output.
type ConfirmVerify struct {
	State  string `json:"state"`
	Result string `json:"result"`
	Base   string `json:"base,omitempty"`
	Detail string `json:"detail"`
}

// LandTarget is the imported branch a landing takes its commit from: Branch under refs/agent/<Slug>/ in the repo at
// Root, from the repo's own workspace (Slug is Parent, Task ""), a named one (Task "") or task Task's.
type LandTarget struct {
	Root    string
	Parent  repopkg.Slug
	Slug    repopkg.Slug
	Task    string
	Branch  string
	RepoArg string // as given, for the commands a refusal names
	Apply   bool
	Issues  []int // the issues task Task's record holds (workspace.Task.Issues), which name a --new-branch
}

func (t LandTarget) ref() string { return "refs/agent/" + t.Slug.String() + "/" + t.Branch }

// name is the named workspace t's branch is from, the zero name for the repo's own and a task's.
func (t LandTarget) name() repopkg.WorkspaceName {
	n, _ := repopkg.NameOfSlug(t.Slug, t.Parent)
	return n
}

// from is the option that names t's workspace in a command line, with its leading space; "" for the repo's own.
func (t LandTarget) from() string {
	if t.Task != "" {
		return " --task " + t.Task
	}
	return t.name().Flag()
}

func (t LandTarget) mode() string {
	if t.Apply {
		return workspace.LandApply
	}
	return workspace.LandMerge
}

// reviewTry is the emu review command that shows the target branch and records its tip as reviewed.
func (t LandTarget) reviewTry() string {
	return "emu review" + t.from() + " --branch " + sys.ShellQuote(t.Branch) + repoSuffix(t.RepoArg)
}

// landArgs is t as emu land's arguments: --apply if it stages, the --task or --workspace that names its
// workspace, if any, and its --branch.
func (t LandTarget) landArgs() string {
	args := strings.TrimPrefix(t.from()+" --branch "+sys.ShellQuote(t.Branch), " ")
	if t.Apply {
		args = "--apply " + args
	}
	return args
}

// LandPlan is a landing, or a series of them, worked out and not yet done: what the confirmation shows, and what
// Land checks again for each step once the owner has confirmed.
type LandPlan struct {
	Ref          string     // the checked-out branch, refs/heads/<name>
	NewBranch    bool       // Ref was made for this plan (SwitchNewBranch)
	Head         string     // its commit before the first step
	Steps        []LandStep // in the order they land
	Confirmation Confirmation
	// Combined is, for a series of two or more, a stand-in for the checked-out branch once every step landed (standIn),
	// with the tree the last step leaves: what VerifyCombined runs on. "" for a single landing.
	Combined string
	// CombinedVerify is the verify result of that tree (VerifyCombined); nil for a single landing or before it ran.
	CombinedVerify *VerifyResult

	// overEdits says that the landing may go into a work tree with uncommitted changes (landsOverEdits).
	overEdits bool
	// interrupt, set only by tests, stops a landing at the point it returns an error for, with no cleanup, as a kill
	// would.
	interrupt func(point string) error
}

// LandStep is one commit of a LandPlan, worked out on the steps before it.
type LandStep struct {
	Target LandTarget
	Commit string   // the commit to land
	Tree   string   // the tree the checked-out branch has once it landed
	Paths  []string // every path whose content it changes from the tree the step before it leaves
}

// commits is the commit of each step, in order.
func (p LandPlan) commits() []string {
	out := make([]string, len(p.Steps))
	for i, s := range p.Steps {
		out[i] = s.Commit
	}
	return out
}

// ReadReviewed reads again which steps' commits emu review --branch showed at a terminal, for a plan made before the
// diffs were shown. record is the reviewed record of a workspace (Verification.Reviewed).
func (p *LandPlan) ReadReviewed(record func(repopkg.Slug) string) {
	for i, s := range p.Steps {
		p.Confirmation.Landings[i].Reviewed = loadReviewed(record(s.Target.Slug)).reviewedSHA(s.Target.Branch) == s.Commit
	}
}

// PrepareLand works out the landing of each of ts's tips in turn into the checked-out branch, each on the ones before
// it, and the confirmation that shows them; ts share one Root, and verification gives the verify settings of a
// workspace. It writes nothing but objects no ref holds: the merge results, and for a series the stand-in each next
// step is worked out on and the one for the whole series (Combined). It refuses a branch already landed, a host tree
// that is not clean (but see landsOverEdits), HEAD off a branch, a merge with a conflict, a commit that changes nothing once the ones before it
// landed, and a path a landing adds that the work tree already holds. A tip need not have been shown by emu review
// --branch: the confirmation is the review the landing needs, and it says whether that one happened.
func PrepareLand(ts []LandTarget, a Acceptance, verification func(repopkg.Slug) Verification) (LandPlan, error) {
	p, _, err := prepareSeries(ts, a, verification, false)
	return p, err
}

// PrepareLandable is PrepareLand for the series emu land plans itself (#215, D-537): a target already in the
// checked-out branch, conflicting with it or with a target kept before it, or changing nothing once those land, is
// left out with why instead of refusing the series, and each next one is worked out on the ones kept. Every other
// refusal still refuses the whole. With none kept the plan has no steps. A conflict's LeftOutDoc carries no Fix yet:
// ConflictFixes adds it once the branch the series lands into is known.
func PrepareLandable(ts []LandTarget, a Acceptance, verification func(repopkg.Slug) Verification) (LandPlan, []LeftOutDoc, error) {
	return prepareSeries(ts, a, verification, true)
}

// prepareSeries is PrepareLand, and with leave PrepareLandable.
func prepareSeries(ts []LandTarget, a Acceptance, verification func(repopkg.Slug) Verification, leave bool) (LandPlan, []LeftOutDoc, error) {
	left := []LeftOutDoc{}
	repo := ts[0].Root
	over := landsOverEdits(ts)
	ref, cur, err := checkHostTree(repo, false, over)
	if err != nil {
		return LandPlan{}, nil, err
	}
	into := strings.TrimPrefix(ref, "refs/heads/")
	p := LandPlan{Ref: ref, Head: cur, overEdits: over, Confirmation: Confirmation{Format: ConfirmationFormat, Repo: repo, Target: TargetLocal, Into: into, Head: cur, Mode: ts[0].mode()}}
	// base stands for the checked-out branch once the first folded steps landed: cur, then a stand-in per step.
	base, folded := cur, 0
	for _, t := range ts {
		if folded < len(p.Steps) {
			prev := p.Steps[folded]
			if base, err = standIn(repo, base, prev.Commit, prev.Tree); err != nil {
				return LandPlan{}, nil, err
			}
			folded++
		}
		s, l, err := prepareStep(t, a, verification(t.Slug), cur, base, into, len(p.Steps) > 0, over)
		var lo *stepLeftOut
		if leave && errors.As(err, &lo) {
			left = append(left, lo.doc(t, p.Steps, cur, into))
			continue
		}
		if err != nil {
			return LandPlan{}, nil, err
		}
		p.Steps = append(p.Steps, s)
		p.Confirmation.Landings = append(p.Confirmation.Landings, l)
	}
	if len(p.Steps) == 0 {
		return p, left, nil
	}
	last := p.Steps[len(p.Steps)-1]
	p.Confirmation.Tree, p.Confirmation.Untrusted.DiffStat = last.Tree, p.Confirmation.Landings[0].Untrusted.DiffStat
	if len(p.Steps) > 1 {
		if p.Confirmation.Untrusted.DiffStat, err = diffStat(repo, cur, last.Tree); err != nil {
			return LandPlan{}, nil, err
		}
		if folded == len(p.Steps) {
			p.Combined = base
		} else if p.Combined, err = standIn(repo, base, last.Commit, last.Tree); err != nil {
			return LandPlan{}, nil, err
		}
	}
	return p, left, nil
}

// prepareStep works out t's landing on base and what the confirmation shows of it. base is cur, the checked-out
// branch's commit, for the first step, and later a stand-in for that branch once the steps before landed. over is
// LandPlan.overEdits.
func prepareStep(t LandTarget, a Acceptance, v Verification, cur, base, into string, later, over bool) (LandStep, ConfirmLanding, error) {
	repo := t.Root
	h, reviewed, err := landHead(t, v)
	if err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	after := ""
	if later {
		after = " once the commits before it in the series have landed"
	}
	tree, err := mergeResult(repo, base, h.sha, t, after)
	if err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	paths, _, _, err := landedPaths(repo, base, tree)
	if err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	if len(paths) == 0 {
		return LandStep{}, ConfirmLanding{}, &stepLeftOut{reason: LeftNothing, commit: h.sha, err: sys.RefuseNoTry(fmt.Sprintf(
			"%s (%s) changes nothing in the checked-out branch of %s%s; nothing to land", sys.SanitizeLine(t.Branch), short12(h.sha), repo, after))}
	}
	// The work tree is still cur's, so the step is checked against cur.
	var edits []LandEdit
	if over {
		if edits, _, err = ownerEdits(t, cur, tree); err != nil {
			return LandStep{}, ConfirmLanding{}, err
		}
	}
	if err := checkWorkTree(repo, cur, tree, paths, edits); err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	r, err := readBranch(repo, h, into, a)
	if err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	text, err := confirmationText(repo, h, r, base, base, tree, ciEntries(paths, a.CIPaths))
	if err != nil {
		return LandStep{}, ConfirmLanding{}, err
	}
	return LandStep{Target: t, Commit: h.sha, Tree: tree, Paths: paths},
		ConfirmLanding{Commit: h.sha, Tree: tree, Task: t.Task, Reviewed: reviewed, Untrusted: text}, nil
}

// standIn is a commit standing for the checked-out branch once commit landed on base as tree: a merge of the two with
// that tree. The next step's merge is worked out on it, so it meets the merge bases its real merge will, whether that
// one fast-forwards or makes a merge commit. It is written to the object store and to no ref.
func standIn(repo, base, commit, tree string) (string, error) {
	cmd, ctx, cancel := repopkg.GitBounded(repo, "commit-tree", "--no-gpg-sign", "-p", base, "-p", commit, "-m", "emu land: stand-in", tree)
	defer cancel()
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=emu", "GIT_AUTHOR_EMAIL=emu@localhost", "GIT_COMMITTER_NAME=emu", "GIT_COMMITTER_EMAIL=emu@localhost")
	out, err := cmd.Output()
	sha := strings.TrimSpace(string(out))
	if err := repopkg.Bounded(ctx, err, "git commit-tree"); err != nil || !repopkg.ObjectID.MatchString(sha) {
		return "", sys.Errorf("cannot work out the series after %s: git commit-tree: %v", short12(commit), err)
	}
	return sha, nil
}

// landHead is t's imported branch with its verify result, and whether emu review --branch showed its tip at a
// terminal; a branch already in the checked-out branch or its upstream is refused.
func landHead(t LandTarget, v Verification) (head, bool, error) {
	ns := "refs/agent/" + t.Slug.String()
	heads, err := importedHeads(t.Root, ns)
	if err != nil {
		return head{}, false, err
	}
	for _, h := range heads {
		if h.branch != t.Branch {
			continue
		}
		if !repopkg.ObjectID.MatchString(h.sha) {
			return head{}, false, sys.Errorf("unexpected commit name %q for %s", h.sha, sys.SanitizeLine(t.Branch))
		}
		h = withVerify([]head{h}, v)[0]
		rec := loadReviewed(v.Reviewed)
		st := statusOf(t.Root, h, rec, resolve(t.Root, "HEAD"), resolve(t.Root, "@{upstream}"), nameForm(h.branch, hostNames(t.Root)), scope{})
		if st.State == StateLanded || st.State == StatePushed {
			return head{}, false, &stepLeftOut{reason: st.State, commit: h.sha, err: sys.RefuseNoTry(fmt.Sprintf(
				"%s (%s) is already in the checked-out branch of %s; nothing to land", sys.SanitizeLine(t.Branch), short12(h.sha), t.Root))}
		}
		return h, rec.reviewedSHA(h.branch) == h.sha, nil
	}
	return head{}, false, sys.Refuse(fmt.Sprintf("no imported branch %s under %s/*", sys.SanitizeLine(t.Branch), ns),
		"emu review"+t.from()+repoSuffix(t.RepoArg))
}

// checkHostTree is the checked-out branch of repo and its commit, once the host tree is known to be clean: HEAD on a
// branch with a commit, no staged or unstaged change to a tracked file, no operation in progress. With later, a
// commit of the same landing came before, so submodules are left out: a landing moves a submodule's pointer and never
// its checkout. With over (LandPlan.overEdits) changes to tracked files are no refusal. Its git status runs the host's own filters over the files the session chose: an accepted read-only
// limit (D-175).
func checkHostTree(repo string, later, over bool) (ref, cur string, err error) {
	out, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
	ref = strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(ref, "refs/heads/") {
		return "", "", sys.Refuse(fmt.Sprintf("HEAD of %s is not on a branch; emu land lands into the checked-out branch", repo),
			"git -C "+sys.ShellQuote(repo)+" switch BRANCH")
	}
	if cur = resolve(repo, "HEAD"); cur == "" {
		return "", "", sys.RefuseNoTry(fmt.Sprintf("%s has no commit on %s to land into", repo, strings.TrimPrefix(ref, "refs/heads/")))
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		if p, err := gitPath(repo, name); err != nil || exists(p) {
			return "", "", sys.Refuse(fmt.Sprintf("%s has a merge, rebase, cherry-pick or revert in progress (%s)", repo, name),
				"git -C "+sys.ShellQuote(repo)+" status")
		}
	}
	if over {
		return ref, cur, nil
	}
	status := []string{"status", "--porcelain=v1", "-z", "--untracked-files=no"}
	if later {
		status = append(status, ignoreSubmodules)
	}
	st, err := reviewOutput(repo, status...)
	if err != nil {
		return "", "", sys.Errorf("git status %s: %v", repo, err)
	}
	if len(st) > 0 {
		return "", "", sys.Refuse(fmt.Sprintf("%s has uncommitted changes; emu land needs a clean tree", repo), "git -C "+sys.ShellQuote(repo)+" status")
	}
	return ref, cur, nil
}

// ignoreSubmodules leaves submodules out of a comparison of the work tree: a landing writes nothing inside one.
const ignoreSubmodules = "--ignore-submodules=all"

// gitPath is the absolute path of name in repo's git directory.
func gitPath(repo, name string) (string, error) {
	out, err := reviewOutput(repo, "rev-parse", "--path-format=absolute", "--git-path", name)
	return strings.TrimSpace(string(out)), err
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// mergeResult is the tree a merge of commit into cur leaves, worked out in the object store alone (git merge-tree)
// with drivers off as the landing's merge has them (repo.DriversOff); a conflict is a refusal naming the conflicting paths,
// with after saying on what the merge was worked out.
func mergeResult(repo, cur, commit string, t LandTarget, after string) (string, error) {
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return "", err
	}
	m, err := mergeTree(repo, drivers, "", cur, commit)
	if err != nil {
		return "", sys.Errorf("git merge-tree %s: %v", short12(commit), err)
	}
	if !m.conflicted {
		return m.tree, nil
	}
	var paths []string
	for _, p := range m.paths[:min(10, len(m.paths))] {
		paths = append(paths, sys.SanitizeLine(p))
	}
	return "", &stepLeftOut{reason: LeftConflict, commit: commit, paths: m.paths, err: sys.RefuseNoTry(fmt.Sprintf(
		"%s (%s) conflicts with the checked-out branch of %s%s in %s; nothing landed", sys.SanitizeLine(t.Branch), short12(commit), repo, after,
		strings.Join(paths, ", ")))}
}

// landedPaths is every path whose content differs between cur and tree, those of them cur does not have (added) and
// those tree does not have (removed). cur may be a commit or a tree.
func landedPaths(repo, cur, tree string) (paths, added, removed []string, err error) {
	out, err := reviewOutput(repo, "diff", "--no-ext-diff", "--no-textconv", allSubmodules, "--name-status", "-z", "--no-renames", cur, tree)
	if err != nil {
		return nil, nil, nil, sys.Errorf("git diff %s: %v", short12(cur), err)
	}
	f := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		paths = append(paths, f[i+1])
		switch f[i] {
		case "A":
			added = append(added, f[i+1])
		case "D":
			removed = append(removed, f[i+1])
		}
	}
	return paths, added, removed, nil
}

// checkWorkTree refuses unless the work tree of repo, at the commit head, can take the landing of tree, which changes
// paths: every path it adds is free (checkAddedFree) and no changed path hides a local edit (checkFlagged). edits are
// the owner's uncommitted changes the landing sets aside, whose files are not in its way.
func checkWorkTree(repo, head, tree string, paths []string, edits []LandEdit) error {
	_, added, removed, err := landedPaths(repo, head, tree)
	if err != nil {
		return err
	}
	added = slices.DeleteFunc(added, func(p string) bool { return slices.ContainsFunc(edits, func(e LandEdit) bool { return e.Path == p }) })
	if err := checkAddedFree(repo, added, removed); err != nil {
		return err
	}
	return checkFlagged(repo, head, paths)
}

// checkAddedFree refuses when the work tree already holds something (an untracked or ignored file, or a file where
// the path needs a directory) at a path the landing adds: the merge would refuse or overwrite it, and an abort would
// remove it. A tracked file or directory the landing itself removes (removed) does not count (freeFor).
func checkAddedFree(repo string, added, removed []string) error {
	for _, p := range added {
		free, err := freeFor(repo, p, removed)
		if err != nil {
			return err
		}
		if !free {
			return sys.Refuse(fmt.Sprintf("the work tree of %s already holds %s, which the landing adds\n  move it away first", repo, sys.SanitizeLine(p)),
				"git -C "+sys.ShellQuote(repo)+" status --ignored")
		}
	}
	return nil
}

// freeFor reports whether the landing can create the file p in repo: walking p from the top, nothing is there, or
// what is there goes in the same landing. A file or symlink goes when it is one of removed, compared as files and not
// by name, so a rename of letter case alone on a case-insensitive volume is free. A directory at p goes when it holds
// no untracked or ignored file.
func freeFor(repo, p string, removed []string) (bool, error) {
	parts := strings.Split(p, "/")
	full := repo
	for i, part := range parts {
		full = filepath.Join(full, part)
		st, err := os.Lstat(full)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return true, nil
		case err != nil:
			return false, sys.Errorf("cannot check %s, which the landing adds: %v", sys.SanitizeLine(p), err)
		case !st.IsDir():
			return isOneOf(repo, st, removed), nil
		case i == len(parts)-1:
			out, err := reviewOutput(repo, "ls-files", "--others", "-z", "--", ":(literal)"+p)
			if err != nil {
				return false, sys.Errorf("git ls-files %s: %v", sys.SanitizeLine(p), err)
			}
			return len(out) == 0, nil
		}
	}
	return true, nil
}

// isOneOf reports whether st, from os.Lstat, is the file at one of paths in repo.
func isOneOf(repo string, st os.FileInfo, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		other, err := os.Lstat(filepath.Join(repo, p))
		return err == nil && os.SameFile(st, other)
	})
}

// confirmationText is the session's text the confirmation shows for h, whose import report r already is: the full
// commit, the commits it brings (from..h), the diff stat from statFrom to tree, and every list of the report, with
// ci (the changed paths that are CI configuration, ciEntries) and the issues the brought commits' messages close.
func confirmationText(repo string, h head, r branchReport, from, statFrom, tree string, ci []string) (ConfirmationText, error) {
	show, err := reviewOutput(repo, "show", "-s", "--no-show-signature", "--format=fuller", h.sha)
	if err != nil {
		return ConfirmationText{}, sys.Errorf("git show %s: %v", short12(h.sha), err)
	}
	log, err := reviewOutput(repo, "log", "--no-decorate", "--format=%H %s", from+".."+h.sha)
	if err != nil {
		return ConfirmationText{}, sys.Errorf("git log %s: %v", short12(h.sha), err)
	}
	stat, err := diffStat(repo, statFrom, tree)
	if err != nil {
		return ConfirmationText{}, err
	}
	closes, err := closedIssues(repo, from+".."+h.sha)
	if err != nil {
		return ConfirmationText{}, err
	}
	commits := []string{}
	for _, l := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		if l != "" {
			commits = append(commits, sys.SanitizeLine(l))
		}
	}
	return ConfirmationText{Branch: sys.SanitizeLine(h.branch), Commit: sys.Sanitize(string(show)), Commits: commits,
		DiffStat: stat, Lists: confirmLists(r, ci, closes), Secrets: confirmSecrets(r.secrets), Verify: confirmVerify(h.verify)}, nil
}

// diffStat is the diff stat from cur to tree, sanitized.
func diffStat(repo, cur, tree string) (string, error) {
	stat, err := reviewOutput(repo, "diff", "--no-ext-diff", "--no-textconv", allSubmodules, "--stat=120", "--stat-count=1000", cur, tree)
	if err != nil {
		return "", sys.Errorf("git diff --stat %s: %v", short12(tree), err)
	}
	return sys.Sanitize(string(stat)), nil
}

// confirmLists is every flag list of r, empty ones included, complete, then ci and closes (ListCIConfig and
// ListClosesIssues).
func confirmLists(r branchReport, ci, closes []string) []ConfirmList {
	entries := func(fs []flag) []string {
		out := []string{}
		for _, f := range fs {
			out = append(out, sys.SanitizeLine(f.path)+"  ("+sys.SanitizeLine(f.why)+")")
		}
		return out
	}
	hidden, large := []string{}, []string{}
	for _, f := range r.hidden {
		hidden = append(hidden, fmt.Sprintf("%s  (%d hidden or bidi characters)", sys.SanitizeLine(f.path), f.count))
	}
	for _, f := range r.large {
		large = append(large, fmt.Sprintf("%s  (%s)", sys.SanitizeLine(f.path), sys.Size(f.size)))
	}
	accepted := entries(r.v.accepted)
	for _, f := range r.secrets.acknowledged {
		accepted = append(accepted, f.String()+"  (secret finding; acknowledged_secrets)")
	}
	return []ConfirmList{
		{ListHooksAndAgentConfig, entries(r.v.block)},
		{ListAcceptedByPolicy, accepted},
		{ListReviewBeforeBuild, entries(r.v.review)},
		{ListHiddenCharacters, hidden},
		{ListLargeFiles, large},
		{ListCIConfig, append([]string{}, ci...)},
		{ListClosesIssues, append([]string{}, closes...)},
	}
}

// ciConfigPaths are the paths that are CI configuration whatever the repo's ci_paths add: GitHub's workflows, which
// an on: push run takes from the pushed commit, and the local actions they call.
var ciConfigPaths = []string{".github/workflows", ".github/actions"}

// isCIConfig reports whether path is CI configuration: one of ciConfigPaths or extra (the repo's ci_paths, literal
// paths without a trailing slash), or below one. Names are compared as blocked paths are (blockLen): it decides what a
// push refuses.
func isCIConfig(path string, extra []string) bool {
	parts := components(path)
	return slices.ContainsFunc(slices.Concat(ciConfigPaths, extra), func(p string) bool { return blockLen(parts, components(p)) > 0 })
}

// ciEntries is the ListCIConfig entries of paths, once each, in order.
func ciEntries(paths, extra []string) []string {
	out := []string{}
	for _, p := range paths {
		if e := sys.SanitizeLine(p) + "  (CI configuration)"; isCIConfig(p, extra) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// closingWords is GitHub's closing keywords, as a regexp group; issueRepo is the OWNER/NAME before a "#N" that names
// another repository's issue.
const (
	closingWords = `(close[sd]?|fix(?:e[sd])?|resolve[sd]?)`
	issueRepo    = `[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+`
)

// closingKeyword finds an issue reference after one of GitHub's closing keywords, anywhere in a commit message, as
// GitHub closes an issue once the commit reaches the default branch: #N, OWNER/NAME#N or an issue URL. GitHub does not
// require the keyword to start a line, so the confirmation's list of the issues a landing may close takes every one, a
// warning that errs towards listing; the landed check, where a false match deletes refs, reads only closingLine
// (closedNumbers, D-440).
var closingKeyword = regexp.MustCompile(`(?i)\b` + closingWords + `\b:?[ \t]+((?:` + issueRepo + `)?#[0-9]+|https?://[^\s/]+/` + issueRepo + `/issues/[0-9]+)`)

// closedIssues is the ListClosesIssues entries of the commits revs names: each issue reference after a closing
// keyword in their messages, with the keyword and the commit, once each.
func closedIssues(repo, revs string) ([]string, error) {
	out, err := reviewOutput(repo, "log", "--no-decorate", "--format=%H%x00%B%x00", revs)
	if err != nil {
		return nil, sys.Errorf("git log %s: %v", revs, err)
	}
	return closingRefs(string(out)), nil
}

// closingRefs reads `git log --format=%H%x00%B%x00` output into closedIssues' entries.
func closingRefs(log string) []string {
	entries := []string{}
	f := strings.Split(log, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		commit := short12(strings.TrimSpace(f[i]))
		for _, m := range closingKeyword.FindAllStringSubmatch(f[i+1], -1) {
			e := sys.SanitizeLine(m[2]) + "  (" + sys.SanitizeLine(m[1]) + ", commit " + commit + ")"
			if !slices.Contains(entries, e) {
				entries = append(entries, e)
			}
		}
	}
	return entries
}

func confirmSecrets(s secretScan) ConfirmSecrets {
	d := s.doc()
	out := ConfirmSecrets{State: d.State, Failure: sys.SanitizeLine(d.Failure), Findings: []string{}}
	for _, f := range d.Findings {
		out.Findings = append(out.Findings, fmt.Sprintf("%s:%d  %s  commit %s", sys.SanitizeLine(f.File), f.Line, sys.SanitizeLine(f.Rule), short12(f.Commit)))
	}
	return out
}

// confirmVerify is r as the confirmation shows it, with no output fence: emu-confirm marks the whole text itself.
func confirmVerify(r *VerifyResult) ConfirmVerify {
	d := verifyDoc(r)
	out := ConfirmVerify{State: d.State, Result: verifyClass(r), Base: flagBase(r)}
	if r == nil {
		return out
	}
	if !r.Ran {
		out.Detail = sys.SanitizeLine(r.Reason)
		return out
	}
	on := short12(r.Commit)
	if r.From != "" {
		on = short12(r.From) + " (same tree)"
	}
	out.Detail = fmt.Sprintf("`%s` on %s in %s: exit %d, %s", sys.SanitizeLine(r.Command), on, sys.SanitizeLine(r.Image), r.Exit, r.Duration)
	if r.NotStarted {
		out.Detail += "; the command never started: " + sys.SanitizeLine(r.Reason)
	}
	if lines := strings.Split(strings.TrimRight(sys.Sanitize(r.Output), "\n"), "\n"); r.Output != "" {
		out.Detail += "\nlast output:\n" + strings.Join(lines[max(0, len(lines)-verifyTailLines):], "\n")
	}
	return out
}
