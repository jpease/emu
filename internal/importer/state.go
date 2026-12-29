package importer

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Where a branch stands between the session and the push (docs/design/host-tasks.md section 4.5). Each is computed on
// the host from refs and emu's own records; nothing the session wrote decides one.
const (
	StateUnimported = "unimported" // the work is still in the workspace: no imported ref for the branch
	StateImported   = "imported"   // refs/agent/<slug>/<branch> exists; its tip has not been shown by emu review --branch
	StateReviewed   = "reviewed"   // emu review --branch showed this exact tip
	StatePublished  = "published"  // emu land --push pushed this exact tip, and the remote branch held it then (emu's record)
	StateLanded     = "landed"     // the host's checked-out branch holds the tip, or every change it brings (inBranch)
	StatePushed     = "pushed"     // that branch's upstream does
)

// The verify result of a branch tip, the three classes of section 4.5. VerifyNotRun is never reported as passed.
const (
	VerifyPassed  = "passed"
	VerifyFlagged = "flagged" // failed, timed_out or could_not_start (VerifyResult.Flags)
	VerifyNotRun  = "not_run"
)

// BranchStatus is where one branch stands. State is one of the State* constants; Verify one of the Verify* constants
// for the branch's tip (VerifyNotRun for an unimported branch); VerifyState is the finer class of `emu review --json`
// (not_run, could_not_start, timed_out, failed, passed). A tip that moved after it was reviewed is imported again, and
// a verify result for another tree is never used.
type BranchStatus struct {
	Branch      string `json:"branch"` // sanitized (sys.SanitizeLine); Ref is the name git knows
	Ref         string `json:"-"`      // the raw branch name, for matching a name the caller gave; never shown
	Commit      string `json:"commit"` // the imported tip; "" when unimported
	State       string `json:"state"`
	Verify      string `json:"verify"`
	VerifyState string `json:"verify_state"`
	// VerifyBase is the state of the base's verify result (as VerifyState names it; not_run when no base ran) beside a
	// flagged tip, and VerifyTail the last lines of the tip's output that are not blank, at most five: what the
	// command printed, session text. Both absent unless Verify is flagged. The base never clears the flag (D-148).
	VerifyBase string   `json:"verify_base,omitempty"`
	VerifyTail []string `json:"verify_tail,omitempty"`
	// AllowedActions is the next valid step for State and never an override. imported, reviewed and published list
	// land (emu land --branch, whose confirmation is the owner's review) unless the verify result flags the tip;
	// landed and pushed list none.
	AllowedActions []sys.Action `json:"allowed_actions"`
	Untrusted      bool         `json:"untrusted"` // Branch and VerifyTail are the session's
}

// scope says which emu command lines the AllowedActions of a branch status carry: the repo's own (commands without
// --task), a task's (the same with --task NAME), a named workspace's (--workspace NAME), or none, for a workspace emu
// has no command for.
type scope struct {
	commands  bool
	task      string
	name      repopkg.WorkspaceName
	landed    *landedCache     // answers of inBranch kept across runs; nil keeps none
	published *publishedRecord // the tips emu land --push pushed; nil: none
	push      bool             // the land step offered is emu land --push: the repo's policy enables it
}

var ownScope = scope{commands: true} // the repo's own workspace

// records sets what sc keeps from v's records: the landed cache and the published record.
func (sc *scope) records(v Verification) {
	sc.landed, sc.published, sc.push = loadLanded(v.Landed), loadPublished(v.Published), v.Push
}

// scopeOf is the workspace slug of the repo at root: that of task, or without one the repo's own, a named one, or one
// emu has no command for.
func scopeOf(root string, slug repopkg.Slug, task *repopkg.TaskName) scope {
	if task != nil {
		return scope{commands: true, task: task.String()}
	}
	own := repopkg.SlugAt(root)
	name, named := repopkg.NameOfSlug(slug, own)
	return scope{commands: named || slug == own, name: name}
}

// args is the option that names scope s's workspace in a command, none for the repo's own.
func (s scope) args() []string {
	if s.task == "" {
		return s.name.Args()
	}
	return []string{"--task", s.task}
}

// importAction is the next step for work no imported ref holds yet: emu import of scope s's workspace.
func (s scope) importAction(repo string) sys.Action {
	return sys.NewOwnerAction("import", append(append([]string{"emu", "import"}, s.args()...), repo)...)
}

// reviewAction is emu review of one branch of scope s's workspace.
func (s scope) reviewAction(branch, repo string) sys.Action {
	return sys.NewAction("review", append(append([]string{"emu", "review"}, s.args()...), "--branch", branch, repo)...)
}

// verifyAction is emu verify of one branch of scope s's workspace.
func (s scope) verifyAction(branch, repo string) sys.Action {
	return sys.NewOwnerAction("verify", append(append([]string{"emu", "verify"}, s.args()...), "--branch", branch, repo)...)
}

// landAction is emu land of one branch of scope s's workspace, with --push when the repo's policy enables it (a
// protected branch takes the push route, not a local landing); it still asks the owner's confirmation.
func (s scope) landAction(branch, repo string) sys.Action {
	argv := []string{"emu", "land"}
	if s.push {
		argv = append(argv, "--push")
	}
	return sys.NewOwnerAction("land", append(append(argv, s.args()...), "--branch", branch, repo)...)
}

// BranchStates is the status of every branch imported under refs/agent/<slug>/ in the host repo, from the refs, v's
// verify results and its reviewed record. slug is the repo's own slug, or a task workspace's (a task's branches are
// imported under the task's slug); task names that task, whose AllowedActions then address it with --task (nil for
// the repo's own, a named one, or a workspace emu has no command for: that lists none). It is the call `emu ls`, `emu review` and
// `emu task status` share. A branch that has no ref is not listed: BranchStateOf says unimported for it.
func BranchStates(repo string, slug repopkg.Slug, task *repopkg.TaskName, v Verification) ([]BranchStatus, error) {
	heads, err := importedHeads(repo, "refs/agent/"+slug.String())
	if err != nil {
		return nil, err
	}
	var tips hostTips
	if len(heads) > 0 {
		tips = readTips(repo)
	}
	return branchStates(repo, slug, task, v, heads, tips), nil
}

// branchStates is BranchStates of the heads already read, against tips.
func branchStates(repo string, slug repopkg.Slug, task *repopkg.TaskName, v Verification, heads []head, tips hostTips) []BranchStatus {
	sc := scopeOf(repo, slug, task)
	sc.records(v)
	return statuses(repo, tips, withVerify(heads, v), loadReviewed(v.Reviewed), sc)
}

// BranchStateOf is the status of branch: unimported when slug has no imported ref for it.
func BranchStateOf(repo string, slug repopkg.Slug, task *repopkg.TaskName, branch string, v Verification) (BranchStatus, error) {
	all, err := BranchStates(repo, slug, task, v)
	if err != nil {
		return BranchStatus{}, err
	}
	for _, s := range all {
		if s.Ref == branch {
			return s, nil
		}
	}
	return BranchStatus{Branch: sys.SanitizeLine(branch), Ref: branch, State: StateUnimported, Verify: VerifyNotRun, VerifyState: VerifyNotRun,
		AllowedActions: []sys.Action{scopeOf(repo, slug, task).importAction(repo)}, Untrusted: true}, nil
}

// hostTips is what the status of a branch is taken against: the checked-out commit and its upstream's ("" for none),
// and the names the closing-reference rule never matches (hostNames).
type hostTips struct {
	cur, up string
	names   []string
}

func readTips(repo string) hostTips {
	return hostTips{cur: resolve(repo, "HEAD"), up: resolve(repo, "@{upstream}"), names: hostNames(repo)}
}

// statuses computes the status of each head, whose verify results are already set (withVerify), against tips. sc says
// which workspace's refs they are, and so which commands AllowedActions carries.
func statuses(repo string, tips hostTips, heads []head, rec *reviewedRecord, sc scope) []BranchStatus {
	out := make([]BranchStatus, len(heads))
	for i, h := range heads {
		out[i] = statusOf(repo, h, rec, tips.cur, tips.up, nameForm(h.branch, tips.names), sc)
	}
	sc.landed.save()
	return out
}

// resolve is the commit rev names in repo; "" when it names none (no upstream, an unborn HEAD).
func resolve(repo, rev string) string {
	out, err := reviewOutput(repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// isAncestor reports whether sha is reachable from tip; false when tip is "".
func isAncestor(repo, sha, tip string) bool {
	if tip == "" {
		return false
	}
	_, err := reviewOutput(repo, "merge-base", "--is-ancestor", sha, tip)
	return err == nil
}

// inBranch reports whether tip holds sha: sha is an ancestor of tip, merging sha into tip with drivers off
// (repo.DriversOff) would change nothing (git merge-tree leaves tip's own tree), as after an `emu land --apply` the owner
// committed, a cherry-pick or a squash, tip holds sha's commits or their squash under the same patch ids
// (PatchesHeld, #71): a rebase or squash that later commits of tip changed again, or one commit of tip closes an issue
// sha's commits close, or names name, and changes every path sha changes (closedIn, #98): a squash of a branch the host
// rebased and resolved a conflict in. name is the branch's name for that rule, "" for none (nameForm). False when tip
// is "".
func inBranch(repo, sha, tip, name string, c *landedCache) bool {
	if tip == "" {
		return false
	}
	key := landedKey(tip, name)
	if held, ok := c.get(sha, key); ok {
		return held
	}
	held := inBranchNow(repo, sha, tip, name)
	c.put(sha, key, held)
	return held
}

// landedKey is the second half of a landed cache key: the checked tip, and the name the closing-reference rule
// matched by when there is one, since the answer depends on it too.
func landedKey(tip, name string) string {
	if name == "" {
		return tip
	}
	return tip + " " + name
}

// inBranchNow is inBranch computed: git merge-tree and the patch ids cost processes and a merge per branch, seconds
// in all on a large repo with many imported branches (docs/design/host-tasks.md section 4.5).
func inBranchNow(repo, sha, tip, name string) bool {
	if isAncestor(repo, sha, tip) {
		return true
	}
	drivers, err := repopkg.DriversOff(repo)
	if err != nil {
		return false
	}
	if m, err := mergeTree(repo, drivers, "", tip, sha); err == nil && !m.conflicted && m.tree == treeOf(repo, tip) {
		return true
	}
	return PatchesHeld(repo, sha, tip) || closedIn(repo, name, sha, tip)
}

// pairCache is answers about pairs of commits, kept in a file under $EMU_STATE. An answer is a function of the two
// commits alone (commits are immutable and their trees come with them), so a hit is never stale; a run keeps the
// pairs it asked about and drops the rest, which bounds the file by the commits in use. A missing or unreadable file
// is an empty cache; a file that cannot be written costs only time. The answers also depend on the rule the check
// applies (merge drivers off), which a commit pair cannot show, so the file carries a version: a file of another
// version is an empty cache, and a change to the rule bumps it. A nil cache keeps nothing.
type pairCache[V any] struct {
	path    string
	version int
	what    string       // the check, for a warning
	known   map[string]V // the file's answers, then this run's
	used    map[string]V // the pairs this run asked about
	dirty   bool         // used differs from the file
}

// pairFile is a pair cache's file.
type pairFile[V any] struct {
	Version int          `json:"version"`
	Answers map[string]V `json:"answers"`
}

// loadPairs reads the cache of check what at path, keeping answers of version; "" keeps none (nil).
func loadPairs[V any](path string, version int, what string) *pairCache[V] {
	if path == "" {
		return nil
	}
	c := &pairCache[V]{path: path, version: version, what: what, known: map[string]V{}, used: map[string]V{}}
	if b, err := os.ReadFile(path); err == nil {
		var f pairFile[V]
		if json.Unmarshal(b, &f) == nil && f.Version == version && f.Answers != nil {
			c.known = f.Answers
		}
	}
	return c
}

func pairKey(a, b string) string { return a + " " + b }

func (c *pairCache[V]) get(a, b string) (v V, ok bool) {
	if c == nil {
		return v, false
	}
	k := pairKey(a, b)
	v, ok = c.known[k]
	if ok {
		c.used[k] = v
	}
	return v, ok
}

func (c *pairCache[V]) put(a, b string, v V) {
	if c != nil {
		k := pairKey(a, b)
		c.known[k], c.used[k], c.dirty = v, v, true
	}
}

// save writes the pairs this run asked about when they differ from the file's.
func (c *pairCache[V]) save() {
	if c == nil || (!c.dirty && len(c.used) == len(c.known)) {
		return
	}
	c.write(c.used)
}

// keep writes the file's answers with this run's when this run added one, dropping none: for a run that asked about
// only some of the pairs in use.
func (c *pairCache[V]) keep() {
	if c != nil && c.dirty {
		c.write(c.known)
	}
}

func (c *pairCache[V]) write(answers map[string]V) {
	b, err := json.Marshal(pairFile[V]{c.version, answers})
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(c.path), 0o700); err == nil {
			err = config.WriteAtomic(c.path, b, 0o600)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		sys.Warn("cannot keep %s: %v", c.what, err)
	}
}

// landedCache is the answers inBranch gave for (branch tip, checked tip) pairs (D-158), the checked tip keyed with
// the name the closing-reference rule matched by (landedKey).
type landedCache = pairCache[bool]

// landedVersion is the version of the rule inBranchNow answers by and of the file's layout; version 1 was the bare
// answers, kept before drivers were turned off, version 2 had no patch-id rule (#71), version 3 no
// closing-reference rule (#98), version 4 a looser one (a keyword or name anywhere in a message, no revert check),
// version 5 one that missed a later commit undoing one of the branch's files and version 6 one that took the same
// lines changed at another place in a file for the branch's.
const landedVersion = 8

// loadLanded reads the landed cache at path; "" keeps none (nil).
func loadLanded(path string) *landedCache {
	return loadPairs[bool](path, landedVersion, "the landed check")
}

// verifyClass maps a stored result to the Verify* constant; nil is not run.
func verifyClass(r *VerifyResult) string {
	switch {
	case r == nil || !r.Ran:
		return VerifyNotRun
	case r.Flags():
		return VerifyFlagged
	}
	return VerifyPassed
}

// statusOf is h's status against the checked-out tip cur and its upstream's tip up; name is h's name for the
// closing-reference rule of the landed check ("" for none, nameForm).
func statusOf(repo string, h head, rec *reviewedRecord, cur, up, name string, sc scope) BranchStatus {
	s := BranchStatus{Branch: sys.SanitizeLine(h.branch), Ref: h.branch, Commit: h.sha, State: StateImported, Verify: verifyClass(h.verify),
		VerifyState: verifyDoc(h.verify).State, VerifyBase: flagBase(h.verify), VerifyTail: flagTail(h.verify), AllowedActions: []sys.Action{}, Untrusted: true}
	switch {
	case inBranch(repo, h.sha, up, name, sc.landed):
		s.State = StatePushed
	case inBranch(repo, h.sha, cur, name, sc.landed):
		s.State = StateLanded
	case sc.published.publishedSHA(h.branch) == h.sha:
		s.State = StatePublished
	case rec.reviewedSHA(h.branch) == h.sha:
		s.State = StateReviewed
	}
	// A name Sanitize would change cannot be shown in a command line that still names the branch, so it gets none.
	if !sc.commands || s.Branch != h.branch {
		return s
	}
	if s.State == StateImported {
		s.AllowedActions = append(s.AllowedActions, sc.reviewAction(h.branch, repo))
	}
	// Neither landed nor in the upstream: a published tip is on the remote under emu's branch, still for the owner to
	// land locally or merge there.
	unlanded := slices.Contains([]string{StateImported, StateReviewed, StatePublished}, s.State)
	// Run (or run again) the verify command when it is configured and the tip has no result of its own. Never
	// for a branch that already landed: its verify result no longer decides anything.
	if unlanded && h.verify != nil && h.verify.Command != "" && !h.verify.Executed() {
		s.AllowedActions = append(s.AllowedActions, sc.verifyAction(h.branch, repo))
	}
	// A flagged branch is not offered for landing: its next step is the owner's look at the failure. emu land itself
	// still lands it after the confirmation, which shows the flag (a verify result flags, never blocks: D-056).
	if unlanded && s.Verify != VerifyFlagged {
		s.AllowedActions = append(s.AllowedActions, sc.landAction(h.branch, repo))
	}
	return s
}

// withStatus is heads with the status of each set, for the reports of emu review of the workspace of scope sc.
func withStatus(repo string, heads []head, rec *reviewedRecord, sc scope) []head {
	out := make([]head, len(heads))
	for i, st := range statuses(repo, readTips(repo), heads, rec, sc) {
		out[i] = heads[i]
		out[i].status = &st
	}
	return out
}

// stateLine is the report line that shows h's status.
func (s BranchStatus) stateLine() string {
	return "   state: " + s.State + "; verify " + VerifyLabel(s.Verify, s.VerifyBase) + "\n"
}
