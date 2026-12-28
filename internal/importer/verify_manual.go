package importer

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// VerifyOptions is the parsed emu verify command line.
type VerifyOptions struct {
	RepoArg string
	Branch  *repopkg.BranchName // nil: the repo's HEAD
	Task    *repopkg.TaskName   // --task: the branch is one imported from this task's workspace
	JSON    bool                // --json: print a VerifyRunDoc instead of text

	Workspace repopkg.WorkspaceName // --workspace: the branch is one imported from this named workspace
	Suggest   bool                  // --suggest: propose a verify command and run nothing
}

// ParseVerify parses `emu verify [--json] [--workspace NAME | --task NAME] [--branch NAME] [repo]` and `emu verify
// --suggest [repo]`; --workspace and --task need --branch, as neither has a HEAD of its own on the host.
func ParseVerify(args []string) (VerifyOptions, error) {
	args, asJSON := sys.TakeFlag(args, "--json")
	args, suggest := sys.TakeFlag(args, "--suggest")
	args, task, err := repopkg.TakeTask(args)
	if err != nil {
		return VerifyOptions{}, err
	}
	args, name, err := repopkg.TakeWorkspace(args, task)
	if err != nil {
		return VerifyOptions{}, err
	}
	s, err := repopkg.ParseSync(args) // same shape: --branch NAME and an optional repo
	if err != nil {
		return VerifyOptions{}, err
	}
	if task != nil && s.Branch == nil {
		return VerifyOptions{}, sys.UsageError{Msg: "--task needs --branch NAME"}
	}
	if name != (repopkg.WorkspaceName{}) && s.Branch == nil {
		return VerifyOptions{}, sys.UsageError{Msg: "--workspace needs --branch NAME"}
	}
	if suggest && (asJSON || s.Branch != nil) {
		return VerifyOptions{}, sys.UsageError{Msg: "--suggest takes only a repo"}
	}
	return VerifyOptions{RepoArg: s.RepoArg, Branch: s.Branch, Task: task, Workspace: name, JSON: asJSON, Suggest: suggest}, nil
}

// VerifyRunDoc is `emu verify --json`: the one run of the policy verify command. Verify is the document `emu review
// --json` prints for a branch's verify result (state passed, failed, timed_out or could_not_start, with the command's
// own exit status in exit); Flagged says whether the run flags the branch, which is also when emu verify exits 1.
// AllowedActions are the commands next valid for an imported branch (as `emu review --json` lists them), and [] for
// HEAD. Branch is the session's name for an imported branch, so the document carries "untrusted": true.
type VerifyRunDoc struct {
	Repo           string       `json:"repo"`
	WorkspaceName  string       `json:"workspace_name"` // the named workspace Branch was imported from; "" for the repo's own, a task's and HEAD
	Branch         string       `json:"branch"`         // sanitized (sys.SanitizeLine): the imported branch, or the host's branch ("detached" when HEAD is)
	Imported       bool         `json:"imported"`       // Branch is an imported branch (--branch), not the host's HEAD
	Commit         string       `json:"commit"`
	Flagged        bool         `json:"flagged"`
	Verify         VerifyDoc    `json:"verify"`
	AllowedActions []sys.Action `json:"allowed_actions"`
	Untrusted      bool         `json:"untrusted"` // Branch and Verify.Output are the session's
}

// VerifyManual is VerifyManualTo to standard output, as text.
func VerifyManual(repo string, slug repopkg.Slug, task *repopkg.TaskName, branch *repopkg.BranchName, repoArg string, v Verification) error {
	return VerifyManualTo(os.Stdout, false, repo, slug, task, branch, repoArg, v)
}

// VerifyManualTo runs v's command through v.Verifier as emu import would (the same VerifyJob), against the repo's HEAD
// commit, or the imported branch refs/agent/<slug>/<branch> with a branch (slug is then a task workspace's when task
// names that task, whose results v.Store holds). It writes the result to w with all the kept output and the result of
// the same command on the commit's base (see baseOf; for HEAD the base is its merge base with the policy base branch),
// as text or, with asJSON, as a VerifyRunDoc, and records it in v.Store as a manual run, beside the import results,
// which it leaves in place. A command that fails, times out or could not start flags the run: it returns a
// sys.ExitError with code 1 after the result is written, whatever the command's own status was (the result carries
// it), so a script cannot take the command's status for emu's own exit 1 or 2; a command that was not run at all is a
// refusal.
func VerifyManualTo(w io.Writer, asJSON bool, repo string, slug repopkg.Slug, task *repopkg.TaskName, branch *repopkg.BranchName, repoArg string, v Verification) error {
	if v.Command == "" {
		return sys.Refuse("no verify command: the repo's [repo] table in policy.toml sets no verify key", "emu verify --suggest"+repoSuffix(repoArg))
	}
	job, against, err := manualJob(repo, slug, task, branch, repoArg, v)
	if err != nil {
		return err
	}
	v.seed = newVerifySeed(v.SeedDir)
	defer v.seed.remove()
	r := v.run(context.Background(), job)
	if !r.Ran {
		return notRunRefusal(r.Reason)
	}
	r.Manual = true
	if r.Executed() {
		r.Base = v.baseOf(context.Background(), job, against)
	}
	recordManual(v.Store, r)
	if asJSON {
		doc := VerifyRunDoc{Repo: repo, WorkspaceName: repopkg.NameIn(repo, slug).String(), Branch: sys.SanitizeLine(job.Branch), Imported: branch != nil, Commit: r.Commit, Flagged: r.Flags(),
			Verify: verifyDoc(&r), AllowedActions: []sys.Action{}, Untrusted: true}
		if branch != nil {
			if st, err := BranchStateOf(repo, slug, task, job.Branch, v); err == nil && st.AllowedActions != nil {
				doc.AllowedActions = st.AllowedActions
			}
		}
		if err := sys.WriteJSON(w, doc); err != nil {
			return err
		}
	} else {
		_, _ = fmt.Fprint(w, r.render(1<<30))
	}
	if r.Flags() {
		return sys.ExitError{Code: 1}
	}
	return nil
}

// manualJob is the job for the target of emu verify, and what its base is taken against: HEAD for an imported branch
// (as an import does), the policy base branch for HEAD itself.
func manualJob(repo string, slug repopkg.Slug, task *repopkg.TaskName, branch *repopkg.BranchName, repoArg string, v Verification) (VerifyJob, baseRef, error) {
	if branch != nil {
		ns := "refs/agent/" + slug.String()
		heads, err := importedHeads(repo, ns)
		if err != nil {
			return VerifyJob{}, baseRef{}, err
		}
		want := branch.String()
		for _, h := range heads {
			if h.branch == want {
				return v.job(repo, slug, ns+"/"+h.branch, h.branch, h.sha), headBase, nil
			}
		}
		return VerifyJob{}, baseRef{}, sys.Refuse(fmt.Sprintf("no imported branch %s under %s/*", sys.SanitizeLine(want), ns), "emu review"+strings.Join(append([]string{""}, scopeOf(repo, slug, task).args()...), " ")+repoSuffix(repoArg))
	}
	out, err := repopkg.Git(context.Background(), repo, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		return VerifyJob{}, baseRef{}, sys.Refuse(fmt.Sprintf("%s has no commit to verify", repo), "git -C "+sys.ShellQuote(repo)+" log")
	}
	name, ref := "detached", "HEAD"
	if b := repopkg.CurrentBranch(context.Background(), repo); b != "" {
		name, ref = b, "refs/heads/"+b
	}
	return v.job(repo, slug, ref, name, strings.TrimSpace(out)), trunkBase(repo, v.Trunk), nil
}

// notRunRefusal is reason (a backend's NotRun text, which may end in a refusal's try line) as a refusal.
func notRunRefusal(reason string) error {
	r := sys.RefusalOf(reason)
	r.What = "verify not run: " + r.What
	return r
}

// recordManual adds r to the results file, replacing the earlier result for the same commit and keeping the rest. A
// file that cannot be read is replaced.
func recordManual(store string, r VerifyResult) {
	prev, err := loadVerifyResults(store)
	if err != nil {
		sys.Warn("cannot read the earlier verify results (%v); replacing them", err)
		prev = map[string]VerifyResult{}
	}
	prev[r.Commit] = r
	rs := make([]VerifyResult, 0, len(prev))
	for _, x := range prev {
		rs = append(rs, x)
	}
	slices.SortFunc(rs, func(a, b VerifyResult) int { return strings.Compare(a.Commit, b.Commit) })
	if err := saveVerifyResults(store, rs); err != nil {
		sys.Warn("verify result not saved; emu review will not show it: %v", err)
	}
}
