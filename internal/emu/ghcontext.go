package emu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// numberFlag is --issue or --pr: a number appended to the list field picks from the options.
func numberFlag(flag string, field func(o *driver.RunOptions) *[]int) func(o driver.RunOptions, v string) (driver.RunOptions, error) {
	return func(o driver.RunOptions, v string) (driver.RunOptions, error) {
		n, err := ghctx.ParseNumber(flag, v)
		if err != nil {
			return o, err
		}
		list := field(&o)
		*list = append(slices.Clip(*list), n)
		return o, nil
	}
}

// ghFetchTimeout bounds the host's gh calls for one emu run.
const ghFetchTimeout = 5 * time.Minute

// stageGitHubContext fetches what --issue, --pr and --issues ask for from the repo's issues_repo with the host's gh
// and writes it to a temp directory the session sees read-only. It returns the directory and its removal; ""
// when nothing was asked. No token or GitHub host ever reaches the session.
//
// A tracker that is public (or whose visibility gh cannot state) hands strangers' text to the session. Outside --net
// llm, and on it when something lets the session reach past it (ghctx.Reach), that is warned about always, and
// refused when the session is --yolo or unattended (unattended: nothing can ask, as under a schedule's --no-input)
// unless the repo's policy allow_public_tracker says so, or the request names issues alone and every issue and comment
// fetched is by an owner, member or collaborator (D-524). It also warns once when the host's gh token carries the wide
// repo or workflow scope.
func stageGitHubContext(ctx context.Context, c *config.Config, o *driver.RunOptions, gh ghctx.Runner, unattended bool) (string, func(), error) {
	q := ghctx.Request{Issues: o.Issues, PRs: o.PRs, List: o.IssueList}
	switch {
	case q.Empty():
		return "", func() {}, nil
	case o.IssuesRepo.IsZero():
		return "", nil, refuseNoTracker(c, o.RepoArg, "--issue, --pr and --issues")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
	defer cancel()
	reach, err := TrackerReach(c, o)
	if err != nil {
		return "", nil, err
	}
	verify, err := checkTracker(ctx, gh, o, reach, unattended, q.IssuesOnly())
	if err != nil {
		return "", nil, err
	}
	if wide := ghctx.WideScopes(ctx, gh); len(wide) > 0 {
		sys.Warn("the host's gh token has the %s scope, more than issues need\n  use a fine-grained token limited to Issues (docs/reference/github-outbox.md)", strings.Join(wide, " and "))
	}
	sys.Info("fetching GitHub context from %s with the host's gh", o.IssuesRepo)
	files, strangers, err := ghctx.Fetch(ctx, gh, o.IssuesRepo, q,
		ghctx.Header{Fetched: time.Now(), Nonce: ghctx.NewNonce()})
	if err != nil {
		return "", nil, err
	}
	if verify != "" {
		if len(strangers) > 0 {
			return "", nil, refuseStrangers(o, reach, verify, strangers)
		}
		sys.Note("every staged issue and comment of %s is by an owner, member or collaborator", o.IssuesRepo)
	}
	dir, err := c.MkTemp(config.TempGhctx, 0o755)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := ghctx.WriteFiles(dir, files); err != nil {
		cleanup()
		return "", nil, err
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	sys.Info("staged at $EMU_CONTEXT, read-only (untrusted input): %s", strings.Join(names, " "))
	return dir, cleanup, nil
}

// refuseNoTracker is the refusal of what (the flags or arguments that name issues) for a repo with no issues_repo.
func refuseNoTracker(c *config.Config, root, what string) error {
	path := filepath.Join(c.ConfigDir, policy.PolicyFile)
	return sys.Refuse(what+" need the repo's tracker: "+policy.IssuesRepoFix(path, root), policy.EditPolicyTry(path))
}

// CheckTaskIssues is a task start's (or send's) early look at the issues the task names, before any runner exists
// (D-522): the repo's issues_repo, and the public-tracker rule as a session applies it under checkTracker,
// unattended (a task has no terminal). It stages nothing; the session fetches the text, so it is current. task is the
// session's options (TaskOptions, ResumeOptions); the policy at root is applied to a copy, as the session's start does.
// The caller has validated the numbers (ghctx.CheckTaskIssues). A public tracker that allow_public_tracker does not cover is let through only when
// every issue and comment is by an owner, member or collaborator, which reads the issues here, as the session reads
// them again when it starts (D-524).
func CheckTaskIssues(ctx context.Context, c *config.Config, p *policy.Policy, root string, task *driver.RunOptions, gh ghctx.Runner) error {
	if len(task.Issues) == 0 {
		return nil
	}
	o := *task
	p.Apply(&o, root, driver.Defaults{})
	if o.IssuesRepo.IsZero() {
		return refuseNoTracker(c, root, "a task's issues")
	}
	reach, err := TrackerReach(c, &o)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
	defer cancel()
	verify, err := checkTracker(ctx, gh, &o, reach, true, true)
	if err != nil || verify == "" {
		return err
	}
	strangers, err := ghctx.Strangers(ctx, gh, o.IssuesRepo, o.Issues)
	if err != nil {
		return err
	}
	if len(strangers) > 0 {
		return refuseStrangers(&o, reach, verify, strangers)
	}
	return nil
}

// LeadIssue is issue n of the repo's issues_repo for the lead agent's issue_read (#251, D-558): the issue-N.md a
// session would stage, with its untrusted-input header and nonce-marked block. It is refused when the repo at root
// has no issues_repo, when gh cannot fetch n as an issue of it, and when any part of the issue is by someone other
// than an owner, member or collaborator or cannot be attributed (ghctx's strangers, D-524). That last check runs
// always: the tracker's visibility, the repo's task_net and allow_public_tracker do not lift it. The refusal names
// the parts by number and association, never their text.
func LeadIssue(ctx context.Context, c *config.Config, p *policy.Policy, root string, n int, gh ghctx.Runner) (string, error) {
	k := p.Repo(root)
	if k.IssuesRepo.IsZero() {
		return "", refuseNoTracker(c, root, "issues the lead agent reads")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
	defer cancel()
	files, strangers, err := ghctx.Fetch(ctx, gh, k.IssuesRepo, ghctx.Request{Issues: []int{n}},
		ghctx.Header{Fetched: time.Now(), Nonce: ghctx.NewNonce()})
	if err != nil {
		return "", err
	}
	if len(strangers) > 0 {
		shown, more := strangers, ""
		if len(shown) > maxStrangersShown {
			shown, more = shown[:maxStrangersShown], fmt.Sprintf(" and %d more", len(strangers)-maxStrangersShown)
		}
		return "", sys.RefuseNoTry(fmt.Sprintf("issue #%d of %s is not shown to the lead agent: only an issue whose every part is by "+
			"an owner, member or collaborator is (%s%s). Its number in task_start's issues stages it in a task's session "+
			"under that rule's own checks, or the owner can tell you what it asks", n, k.IssuesRepo, strings.Join(shown, "; "), more))
	}
	for _, f := range files {
		if f.Name == "issue-"+strconv.Itoa(n)+".md" {
			return f.Text, nil
		}
	}
	return "", sys.Errorf("gh returned no issue #%d", n)
}

// TrackerReach is the session of o, which has the policy applied, as the public-tracker rule judges it.
func TrackerReach(c *config.Config, o *driver.RunOptions) (ghctx.Reach, error) {
	r := ghctx.Reach{Net: string(o.Net), Task: o.Task, Tools: o.ProviderTools, OwnLogin: o.OwnLogin,
		GlobalAllowLLM: len(o.AllowLLM) > 0, RepoAllowLLM: len(o.RepoAllowLLM) > 0, MCP: o.MCPUnasked}
	// claude is refused without a credential (requireClaudeKey), and an omp session reaches no vendor host itself.
	if o.Tool == tool.ToolCodex || o.Tool == tool.ToolGemini {
		held, err := holdsCredential(c, o.Tool)
		if err != nil {
			return ghctx.Reach{}, err
		}
		if !held {
			r.Unheld, r.HoldFix = string(o.Tool), tool.LoginRemedy(o.Tool, filepath.Join(c.ConfigDir, "env"))
		}
	}
	return r, nil
}

// holdsCredential reports whether the forwarder of a session of t would hold a key from the env file or t's shared
// login, without running a key command or refreshing the login.
func holdsCredential(c *config.Config, t tool.Tool) (bool, error) {
	held, err := tool.WouldHoldKey(c, t)
	if err != nil || held {
		return held, err
	}
	if _, ok := login.For(string(t)); !ok {
		return false, nil
	}
	return login.Open(c.StateDir, string(t)).Exists()
}

// checkTracker applies the public-tracker rule: nothing on --net llm that nothing widens; otherwise a warning when
// the tracker may be written by anyone, and a refusal when the run is --yolo or unattended and the repo's policy has not
// opted in. issuesOnly (ghctx.Request.IssuesOnly) lets a request for numbered issues through that refusal on who wrote
// the text: checkTracker then returns the warning's text, and the caller, once it has the issues, refuses with
// refuseStrangers unless every part is by an owner, member or collaborator. It returns "" when nothing is left to verify.
func checkTracker(ctx context.Context, gh ghctx.Runner, o *driver.RunOptions, reach ghctx.Reach, unattended, issuesOnly bool) (string, error) {
	if reach.Exempt() {
		return "", nil
	}
	vis := ghctx.RepoVisibility(ctx, gh, o.IssuesRepo)
	if !ghctx.Exposed(vis) {
		return "", nil
	}
	line := reach.Warning(o.IssuesRepo, vis)
	sys.Warn("%s", line)
	if (o.Yolo || unattended) && !o.AllowPublicTracker {
		if issuesOnly {
			return line, nil
		}
		if o.Task {
			return "", refuseTracker(o, reach, line+"\n  refused: a task cannot be asked")
		}
		why := "--yolo"
		if !o.Yolo {
			why = "no terminal to ask (a schedule or --no-input)"
		}
		return "", refuseTracker(o, reach, line+"\n  refused with "+why)
	}
	return "", nil
}

// refuseTracker is a public-tracker refusal with the owner's way out: a policy line for a task and what to
// change for a widened session, a command for any other session.
func refuseTracker(o *driver.RunOptions, reach ghctx.Reach, what string) error {
	if fix := reach.WidenedFix(); fix != "" {
		return sys.RefuseNoTry(what + fix)
	}
	if o.Task {
		return sys.RefuseNoTry(what + fmt.Sprintf("\n  fix: task_net = \"llm\" in [repo.%q] of policy.toml"+
			"\n  or: allow_public_tracker = true there, which lets anyone's issue text reach a dev worker", o.RepoArg))
	}
	return sys.Refuse(what, "emu run --net llm ... (the same arguments, on the llm profile)")
}

// maxStrangersShown bounds how many parts refuseStrangers lists.
const maxStrangersShown = 5

// refuseStrangers is the refusal of issues of a public tracker that someone other than an owner, member or collaborator
// wrote or that emu cannot attribute. line is checkTracker's warning; strangers are ghctx's words for the parts, which
// carry no text an author wrote.
func refuseStrangers(o *driver.RunOptions, reach ghctx.Reach, line string, strangers []string) error {
	shown, more := strangers, ""
	if len(shown) > maxStrangersShown {
		shown, more = shown[:maxStrangersShown], fmt.Sprintf(" and %d more", len(strangers)-maxStrangersShown)
	}
	return refuseTracker(o, reach, line+"\n  refused without allow_public_tracker: some issue text is not by an owner, member or collaborator"+
		"\n  "+strings.Join(shown, "; ")+more)
}
