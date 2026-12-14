// Package importer brings a workspace's work back to the host: bundle verification, risk assessment, ref
// writing and emu review.
package importer

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

const ImportUsage = `usage: emu import [--json] [--accept-risky] [--task NAME] [repo]

  repo             the git repository (default: the one containing the current directory)
  --accept-risky   import even if a branch changes git hooks, agent or editor config, or gitleaks finds a secret in
                   its commits (review it first); all or nothing. A security override: when a branch would block,
                   it needs a terminal (stdin and stdout) and no --no-input, unless the repo's
                   unattended_overrides in policy.toml names accept-risky
  --task NAME      import the workspace of the repo's task NAME (emu task start) instead of the repo's own, as
                   refs/agent/<task workspace>/*; a task whose own import refused stays refused until this succeeds
  --json           print one JSON object on stdout instead of the text report: {"imported", "repo", "current",
                   "branches", "allowed_actions"}, the branches as emu review --json prints them (verify result
                   included). A blocked import prints it too, with "imported": false, a branch's "blocking" and
                   "secrets" saying why, and still exits 1 with the refusal on stderr. Any other failure prints no
                   document, only its message on stderr. Exit status: 0 imported, 1 refused or failed, 2 usage

Every imported commit is untrusted code. Nothing is checked out or merged. The imported commits are scanned for
secrets with gitleaks when it is installed; the report says when it is not. A repo's accept_risky_paths in
policy.toml (emu policy show --help) lets changes to the named paths through; the report lists them as accepted
and any other hook or agent config change still blocks. Once the branches are written, a repo's policy verify
command runs against each branch tip in a fresh container, or on the macOS VM route a throwaway clone of the golden,
that reaches only emu's read-only registry proxy; a failure or timeout flags the branch in the summary and in emu
review, and never blocks the import.
`

// ImportOptions is the parsed emu import command line.
type ImportOptions struct {
	RepoArg     string
	AcceptRisky bool
	Task        *repo.TaskName // --task: the task workspace to import instead of the repo's own
	JSON        bool           // --json: write an ImportDoc instead of the text report
}

// ParseImport parses [--json] [--accept-risky] [--task NAME] [repo], flags in any position.
func ParseImport(args []string) (ImportOptions, error) {
	args, asJSON := sys.TakeFlag(args, "--json")
	args, task, err := takeTask(args)
	if err != nil {
		return ImportOptions{}, err
	}
	o := ImportOptions{RepoArg: ".", Task: task, JSON: asJSON}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--accept-risky":
			o.AcceptRisky = true
		case a == "-h" || a == "--help":
			return ImportOptions{}, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return ImportOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		return ImportOptions{}, sys.UsageError{}
	}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return o, nil
}

// fileMode is a git tree entry mode; 0 is the absent side of an add or delete.
type fileMode uint32

const (
	modeExec    fileMode = 0o100755
	modeSymlink fileMode = 0o120000
	modeGitlink fileMode = 0o160000
)

// change is one entry of `git diff --raw -z --no-renames`.
type change struct {
	path             string
	oldMode, newMode fileMode
}

// parseRawDiff parses `git diff --raw -z --no-renames`: ":<old> <new> <oldsha> <newsha> <status>" NUL <path> NUL.
func parseRawDiff(out string) ([]change, error) {
	if out == "" {
		return nil, nil
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%2 != 0 {
		return nil, sys.Errorf("unexpected git diff --raw output")
	}
	if len(fields)/2 > maxRawEntries {
		return nil, sys.Errorf("the diff changes over %d paths; emu import refuses so large a change", maxRawEntries)
	}
	cs := make([]change, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		meta, ok := strings.CutPrefix(fields[i], ":")
		f := strings.Fields(meta)
		if !ok || len(f) != 5 || fields[i+1] == "" {
			return nil, sys.Errorf("unexpected git diff --raw entry: %q", fields[i])
		}
		oldMode, err1 := strconv.ParseUint(f[0], 8, 32)
		newMode, err2 := strconv.ParseUint(f[1], 8, 32)
		if err1 != nil || err2 != nil {
			return nil, sys.Errorf("unexpected git diff --raw modes: %q", fields[i])
		}
		cs = append(cs, change{path: fields[i+1], oldMode: fileMode(oldMode), newMode: fileMode(newMode)})
	}
	return cs, nil
}

// risk is how much a changed path can do on the host once it is merged.
type risk int

const (
	riskNone   risk = iota
	riskReview      // runs when the owner builds, tests or runs a tool in the repo
	riskBlock       // runs on the next commit, merge, checkout or host agent/editor start, with no further step
)

type rule struct {
	risk    risk
	why     string
	match   func(change) bool
	pattern string // the path pattern match tests, "" for a rule that tests the modes (rulesDigest keys the review cache on it)
}

// pathRule matches case-insensitively: on the default macOS filesystem .Claude/settings.json is .claude/settings.json.
func pathRule(r risk, why, pattern string) rule {
	re := regexp.MustCompile(`(?i)` + pattern)
	return rule{r, why, func(c change) bool { return re.MatchString(c.path) }, pattern}
}

// rules are tried in order; the first match decides. Directory names end in (/|$) so that replacing the
// directory with a symlink to an unflagged one is caught too. Deletions are classified by path as well:
// removing a hook or agent setting can disable a guard the owner relies on.
var rules = []rule{
	pathRule(riskBlock, "git hooks", `(^|/)(\.githooks|\.husky|\.raven)(/|$)|(^|/)(\.pre-commit-config\.ya?ml|\.?lefthook(-local)?\.ya?ml)$`),
	pathRule(riskBlock, "git checkout config", `(^|/)(\.gitattributes|\.lfsconfig|\.gitmodules)$`),
	pathRule(riskBlock, "agent config", `(^|/)(\.claude|\.codex|\.gemini|\.agents|\.cursor|\.omp|\.opencode|\.continue|\.roo)(/|$)|(^|/)(\.?mcp\.json|AGENTS(\.override)?\.md|CLAUDE(\.local)?\.md|GEMINI\.md|opencode\.jsonc?|\.cursorrules|\.windsurfrules|\.clinerules|\.aider\.conf\.yml)$|^\.github/copilot-instructions\.md$`),
	pathRule(riskBlock, "environment file loaded by host tools", `^\.env(\..*)?$`),
	pathRule(riskBlock, "editor config", `(^|/)(\.vscode|\.zed|\.idea|\.devcontainer)(/|$)`),
	{riskReview, "symlink", func(c change) bool { return c.newMode == modeSymlink }, ""},
	{riskReview, "submodule", func(c change) bool { return c.newMode == modeGitlink }, ""},
	{riskReview, "made executable", func(c change) bool { return c.newMode == modeExec && c.oldMode != modeExec }, ""},
	pathRule(riskReview, "build, CI or toolchain", `(^|/)(\.github|\.cargo)(/|$)|(^|/)(Makefile|justfile|build\.rs|Package\.swift|mix\.exs|package(-lock)?\.json|Cargo\.(toml|lock)|go\.(mod|sum)|pyproject\.toml|setup\.py|project\.yml|Podfile|rust-toolchain(\.toml)?|\.?mise\.toml|\.npmrc|\.yarnrc\.yml|\.envrc|[^/]*\.(sh|py|xcconfig|pbxproj|xcscheme))$`),
	// The files docker build, docker compose and docker buildx bake read by default or by convention: their RUN steps,
	// build contexts, mounts and commands run on the owner's engine (DECISIONS D-350).
	pathRule(riskReview, "container build", `(^|/)((Dockerfile|Containerfile)([-._][^/]*)?|[^/]+\.(Dockerfile|Containerfile)|(docker-)?compose([-._][^/]+)?\.ya?ml|docker-bake([-._][^/]+)?\.(hcl|json))$`),
	pathRule(riskReview, "dotfile", `(^|/)\.`),
}

func classify(c change) (risk, string) {
	for _, r := range rules {
		if r.match(c) {
			return r.risk, r.why
		}
	}
	return riskNone, ""
}

// flag is a changed path that needs the owner's attention.
type flag struct {
	path, why string
	context   bool // a committed context path: only --accept-risky lets it through
}

// verdict is import's decision for one branch: any block entry stops the import unless --accept-risky; accepted
// entries would block but the host policy lets them through; review entries are listed for reading before building.
type verdict struct{ block, accepted, review []flag }

func assess(cs []change, a Acceptance) verdict {
	var v verdict
	for _, c := range cs {
		if e := a.contextEntry(c.path); e != "" {
			v.block = append(v.block, flag{path: c.path, why: "context " + e + ": committed in the session", context: true})
			continue
		}
		r, why := classify(c)
		accepted := ""
		if b := a.blockEntry(c.path); b != "" {
			r, why = riskBlock, "block_paths "+b
			accepted = a.acceptsBelow(c.path, b)
		} else if r == riskBlock {
			accepted = a.accepts(c.path)
		}
		switch {
		case accepted != "":
			v.accepted = append(v.accepted, flag{path: c.path, why: why + "; " + accepted})
		case r == riskBlock:
			v.block = append(v.block, flag{path: c.path, why: why})
		case r == riskReview:
			v.review = append(v.review, flag{path: c.path, why: why})
		}
	}
	return v
}

// head is a branch in the export bundle, or an imported one. verify is the result emu review shows for its tip
// (withVerify); nil in import's own report, which runs verify after the refs are written.
type head struct {
	branch, sha string
	tree        string // the commit's tree; set for an imported branch (importedHeads), "" for a bundle's
	verify      *VerifyResult
	status      *BranchStatus // emu review's report shows it (withStatus); nil in import's own
}

// Transient branches the export script (wsscript.ExportScript) creates for a HEAD that is not on a branch.
const (
	DetachedBranch = "emu-detached-head"
	rebasingBranch = "emu-rebasing-head"
)

type headKind int

const (
	onBranch headKind = iota
	detached
	rebasing
)

// headState is where the agent left HEAD. Commits made there are on no branch, so the export scripts bundle them
// under a branch whose name records the state; otherwise they would be dropped.
type headState struct {
	kind headKind
	sha  string
}

// parseHeadState reads the state off the exported branches. A rebase wins over detached: a rebase always detaches.
func parseHeadState(heads []head) headState {
	s := headState{kind: onBranch}
	for _, h := range heads {
		switch h.branch {
		case rebasingBranch:
			return headState{rebasing, h.sha}
		case DetachedBranch:
			s = headState{detached, h.sha}
		}
	}
	return s
}

// notice is the message for the owner, or "" when nothing needs saying. ns is the ref namespace the branches land in.
func (s headState) notice(ns string) string {
	switch s.kind {
	case detached:
		return fmt.Sprintf("WARNING: the agent left HEAD detached. Commits made there belong to no branch; HEAD was imported as %s/%s.", ns, DetachedBranch)
	case rebasing:
		return fmt.Sprintf("WARNING: the agent left a rebase unfinished. HEAD (the partly rewritten history) was imported as %s/%s; the branch being rebased still points at its pre-rebase commits.", ns, rebasingBranch)
	}
	return ""
}

// parseHeads parses `git bundle list-heads`. Branch names come from the bundle's header, which the sandbox can forge:
// each is held to repo.ParseBranchName before it reaches the fetch, because a ':' would turn the source refspec
// into src:dst and write a ref anywhere in the host repo, and a glob character would turn it into a pattern.
func parseHeads(out string) ([]head, error) {
	var hs []head
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if l == "" {
			continue
		}
		sha, ref, ok := strings.Cut(l, " ")
		name, isBranch := strings.CutPrefix(ref, "refs/heads/")
		branch, err := repo.ParseBranchName(name)
		if !ok || !repo.ObjectID.MatchString(sha) || !isBranch || err != nil {
			return nil, sys.Errorf("unexpected bundle head: %q", l)
		}
		if len(hs) == maxHeads {
			return nil, sys.Errorf("bundle has more than %d branches; emu import refuses so many (prune the branches in the session)", maxHeads)
		}
		hs = append(hs, head{branch: branch.Name, sha: sha})
	}
	return hs, nil
}

// Ceilings on what a bundle can make the host hold (D-098, D-174). A bundle of a few kilobytes can name a hundred thousand
// branches, or hold commits that each touch hundreds of thousands of paths; git's output for it is cut or refused here,
// not buffered whole. They are variables so tests can lower them.
var (
	maxHeads       = 1000      // branches in one bundle
	maxHeadListLen = 1 << 20   // bytes of `git bundle list-heads`: maxHeads names of up to 255 bytes fit
	maxRawLen      = 128 << 20 // bytes of one `git diff --raw -z` or `git log --raw -z`
	maxRawEntries  = 1_000_000 // changed paths, over all commits, of one branch
	maxLargeFiles  = 100_000   // new blobs over largeBlobBytes inflated, in the commits of one branch or the whole bundle
	maxVerifyLen   = 8 << 20   // bytes of `git bundle verify`: the branch list and the prerequisites it names
)

// fetchArgs fetches the objects of the bundle's branches with fsck on, writing no refs. The branches are read from
// stdin (fetchInput), so that their number cannot overflow the argument list.
func fetchArgs(bundle string) []string {
	return []string{"-c", "transfer.fsckObjects=true", "-c", "fetch.unpackLimit=1", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"--no-write-fetch-head", "--stdin", bundle}
}

// fetchInput is the refspecs fetchArgs reads from stdin: one per branch.
func fetchInput(heads []head) string {
	var b strings.Builder
	for _, h := range heads {
		b.WriteString("refs/heads/" + h.branch + "\n")
	}
	return b.String()
}

func flagLines(title string, fs []flag) string {
	if len(fs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("   " + title + "\n")
	for _, f := range fs {
		fmt.Fprintf(&b, "     %s  (%s)\n", sys.SanitizeLine(f.path), f.why)
	}
	return b.String()
}

// branchReport is what import shows for one branch: count is `git rev-list --count` output or "?", stat is
// `git diff --stat` output when hasStat, secrets the gitleaks scan of its imported commits, verify the head's.
type branchReport struct {
	branch, cur, count string
	sha                string // the branch's imported commit
	stat               string
	hasStat            bool
	v                  verdict
	touched            []touched // every path any commit of the range changed
	secrets            secretScan
	hidden             []hiddenFile // files whose added lines carry hidden or bidi characters
	large              []largeFile  // new blobs over largeBlobBytes inflated
	verify             *VerifyResult
	status             *BranchStatus
}

// blocks reports whether the branch stops the import unless --accept-risky.
func (r branchReport) blocks() bool { return len(r.v.block) > 0 || r.secrets.blocks() }

func (r branchReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "== %s: %s commits ahead of %s\n", sys.SanitizeLine(r.branch), strings.TrimSpace(r.count), sys.SanitizeLine(r.cur))
	if r.status != nil {
		b.WriteString(r.status.stateLine())
	}
	if r.hasStat {
		lines := strings.Split(strings.TrimRight(r.stat, "\n"), "\n")
		if len(lines) > 3 {
			lines = lines[len(lines)-3:]
		}
		for _, l := range lines {
			b.WriteString("   " + sys.Sanitize(l) + "\n")
		}
	}
	b.WriteString(r.flagsText())
	if r.verify != nil {
		b.WriteString(r.verify.String())
	}
	return b.String()
}

// flagsText is the report's lists of flagged paths, hidden characters, large files and the secret scan.
func (r branchReport) flagsText() string {
	return flagLines("HOOKS AND AGENT CONFIG (run on commit, merge or agent start):", r.v.block) +
		flagLines("ACCEPTED BY HOST POLICY (do not block; review before merging):", r.v.accepted) +
		flagLines("REVIEW BEFORE BUILDING (executes on the host):", r.v.review) +
		hiddenLines(r.hidden) + largeLines(r.large) + r.secrets.String()
}

// staleRefs returns the refs under ns whose branch is absent from the bundle. Left in place they keep showing as
// commits ahead, and a renamed branch (feat -> feat/a) cannot be written while refs/agent/<slug>/feat exists.
func staleRefs(existing []string, ns string, heads []head) []string {
	want := make(map[string]bool, len(heads))
	for _, h := range heads {
		want[ns+"/"+h.branch] = true
	}
	var stale []string
	for _, r := range existing {
		if !want[r] {
			stale = append(stale, r)
		}
	}
	return stale
}

func deleteRefsScript(refs []string) string {
	var b strings.Builder
	for _, r := range refs {
		fmt.Fprintf(&b, "delete %s\n", r)
	}
	return b.String()
}

func updateRefsScript(ns string, heads []head) string {
	var b strings.Builder
	for _, h := range heads {
		fmt.Fprintf(&b, "update %s/%s %s\n", ns, h.branch, h.sha)
	}
	return b.String()
}

// blockCause is what stopped an import: changes to hooks or agent config, a committed context path, a secret-scan
// finding (or a scan that failed), or any mix.
type blockCause struct{ risky, secret, context bool }

// reason is the refusal text naming the cause. --accept-risky overrides every cause, all or nothing, so a secret
// finding is accepted by the same flag; the text says so, and never repeats the secret itself (the report redacts it).
func (c blockCause) reason() string {
	switch {
	case c.context:
		return "import blocked: the session committed a context path (copied in from the host at every start, never imported); " +
			"review the changes above" + riskyAndSecret(c) + " (--accept-risky imports them)"
	case c.risky && c.secret:
		return "import blocked: the changes above touch hooks or agent config and the secret scan reported a finding or failed; " +
			"review them (--accept-risky accepts both)"
	case c.secret:
		return "import blocked: the secret scan above reported a finding or failed; review it (--accept-risky imports the commits with the secret in them)"
	}
	return "import blocked: the changes above touch hooks or agent config; review them"
}

func riskyAndSecret(c blockCause) string {
	switch {
	case c.risky && c.secret:
		return ", the hooks or agent config they touch and the secret scan finding"
	case c.risky:
		return " and the hooks or agent config they touch"
	case c.secret:
		return " and the secret scan finding"
	}
	return ""
}

// blockedText is the review commands for the branches that stopped an import.
func blockedText(repo string, blocked []head, env string) string {
	var b strings.Builder
	b.WriteString("Nothing imported. Review the branches that change hooks or agent config, commit a context path, or carry a secret:\n")
	for _, h := range blocked {
		fmt.Fprintf(&b, "  %s    # %s\n", blockedLog(repo, h, env), sys.SanitizeLine(h.branch))
	}
	return b.String()
}

// blockedLog is the command that shows what a blocked branch adds, without running repo code. A blocked import
// writes no refs, so emu review cannot show it yet.
func blockedLog(repo string, h head, env string) string {
	return env + fmt.Sprintf("git -C %s log -p --text --no-ext-diff --no-textconv HEAD..%s", sys.ShellQuote(repo), h.sha)
}

// blockedRefusal is the refusal of an import that blocked: it names the review of the first blocked branch, never
// --accept-risky, so a program driving emu is pointed at the review a person must do.
func blockedRefusal(repo string, blocked []head, cause blockCause, env string) error {
	return sys.Refuse(cause.reason(), blockedLog(repo, blocked[0], env))
}

// importedText closes a finished import; refs is the `git for-each-ref` listing of ns, heads the imported tips and
// notes the refs the import moved or deleted and the branch moved since its review, drivers the repo's filters and
// merge drivers the merge turns off (hostDrivers); sc is the workspace the commands name. Merging is by full commit, never by ref name: a later import can
// move the ref.
func importedText(repo, ns, refs string, sc scope, s headState, heads []head, notes string, drivers []string) string {
	var b strings.Builder
	b.WriteString("Imported branches (nothing checked out or merged):\n")
	b.WriteString(sys.Sanitize(refs))
	b.WriteString(notes)
	if msg := s.notice(ns); msg != "" {
		b.WriteString(msg + "\n")
	}
	b.WriteString("\nEvery imported commit is untrusted code.\n")
	for i, h := range heads {
		fmt.Fprintf(&b, "Review:  %s", sc.reviewAction(sys.SanitizeLine(h.branch), repo).Command)
		if i == 0 {
			b.WriteString("    (diff without running repo code)")
		}
		b.WriteString("\n")
	}
	for _, h := range heads {
		b.WriteString(landLine(sc, repo, h.branch))
	}
	for _, h := range heads {
		fmt.Fprintf(&b, "Merge:   %s    # %s/%s (or cherry-pick)\n", mergeCommand(repo, h.sha, drivers), ns, sys.SanitizeLine(h.branch))
	}
	b.WriteString("         Hooks off: if core.hooksPath or a hook symlink points into the repo, the merge would run the agent's hooks.\n")
	if len(drivers) > 0 {
		b.WriteString("         Filters and merge drivers off: the branch's .gitattributes would pick which of yours run on its files.\n")
	}
	return b.String()
}

// landLine is the runnable emu land line for branch, or "" where it cannot be offered: a host without emu-confirm
// (emu land refuses every landing there), or a branch name Sanitize would change, which no command line can name
// (the same rule that withholds the land action from the JSON).
func landLine(sc scope, repo, branch string) string {
	if !landAvailable || sys.SanitizeLine(branch) != branch {
		return ""
	}
	return "Land:    " + sc.landAction(branch, repo).Command + "    # confirm it in emu's window; hooks off\n"
}

// landAvailable is whether this host has emu-confirm, the macOS confirmation window every landing needs.
var landAvailable = runtime.GOOS == "darwin"

// mergeCommand merges the full commit sha, which stays what was reviewed when a later import moves the ref, with hooks
// and drivers (hostDrivers) off.
func mergeCommand(repo, sha string, drivers []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "git -C %s -c core.hooksPath=/dev/null", sys.ShellQuote(repo))
	for _, d := range drivers {
		b.WriteString(" -c " + sys.ShellQuote(d))
	}
	return b.String() + " merge " + sha
}

// ExportJob is one export of a workspace into out/export.bundle, capped at limit bytes. Haves are the host's commit ids
// the export may leave out of the bundle (wsscript.ExportScript); nothing import checks depends on them. Archive is
// the directory emu rm --archive exports into (D-320), "" for an import: it words TooBig.
type ExportJob struct {
	Repo     string
	Slug     repo.Slug
	Out      string
	Patterns []string
	Haves    []string
	Limit    sys.Size
	Archive  string
}

func (j ExportJob) Bundle() string { return filepath.Join(j.Out, "export.bundle") }

// TooBig is the refusal of an export that grew past Limit; no command gets past it, so it names none.
func (j ExportJob) TooBig(tmpDir string) error {
	if j.Archive != "" {
		return sys.RefuseNoTry(fmt.Sprintf("export bundle exceeds %s, the limit at the current free space (%s must stay free on %s); nothing archived or removed",
			j.Limit, sys.DefaultMinFree, j.Archive))
	}
	return sys.RefuseNoTry(fmt.Sprintf("export bundle exceeds %s, the limit at the current free space (%s must stay free on %s and %s); not importing",
		j.Limit, sys.DefaultMinFree, tmpDir, j.Repo))
}
