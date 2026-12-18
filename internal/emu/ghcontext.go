package emu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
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
// llm that is warned about always, and refused when the session is --yolo or unattended (unattended: nothing can
// ask, as under a schedule's --no-input) unless the repo's policy allow_public_tracker says so, or the request names
// issues alone and every issue and comment fetched is by an owner, member or collaborator (D-524). It also warns
// once when the host's gh token carries the wide repo or workflow scope.
func stageGitHubContext(ctx context.Context, c *config.Config, o *driver.RunOptions, gh ghctx.Runner, unattended bool) (string, func(), error) {
	q := ghctx.Request{Issues: o.Issues, PRs: o.PRs, List: o.IssueList}
	switch {
	case q.Empty():
		return "", func() {}, nil
	case o.IssuesRepo.IsZero():
		return "", nil, refuseNoTracker(c, "--issue, --pr and --issues")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
	defer cancel()
	verify, err := checkTracker(ctx, gh, o, unattended, q.IssuesOnly())
	if err != nil {
		return "", nil, err
	}
	if wide := ghctx.WideScopes(ctx, gh); len(wide) > 0 {
		fmt.Fprintf(os.Stderr, "warning: the host's gh token carries the %s scope, wider than staging and filing issues need; use a fine-grained token limited to Issues (docs/reference/github-outbox.md)\n", strings.Join(wide, " and "))
	}
	sys.Info("fetching GitHub context from %s with the host's gh", o.IssuesRepo)
	files, strangers, err := ghctx.Fetch(ctx, gh, o.IssuesRepo, q,
		ghctx.Header{Fetched: time.Now(), Nonce: ghctx.NewNonce()})
	if err != nil {
		return "", nil, err
	}
	if verify != "" {
		if len(strangers) > 0 {
			return "", nil, refuseStrangers(o, verify, strangers)
		}
		sys.Info("every issue and comment staged is by an owner, member or collaborator of the public issues_repo %s, so allow_public_tracker is not needed", o.IssuesRepo)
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
	sys.Info("staged read-only in the session at $EMU_CONTEXT, outside the workspace and HOME (untrusted input): %s", strings.Join(names, " "))
	return dir, cleanup, nil
}

// refuseNoTracker is the refusal of what (the flags or arguments that name issues) for a repo with no issues_repo.
func refuseNoTracker(c *config.Config, what string) error {
	return sys.Refuse(fmt.Sprintf("%s need the repo's tracker: set issues_repo = \"owner/name\" in its [repo] table of %s (emu never derives it from the repo)",
		what, filepath.Join(c.ConfigDir, policy.PolicyFile)), "${EDITOR:-vi} "+filepath.Join(c.ConfigDir, policy.PolicyFile))
}

// CheckTaskIssues is a task start's (or send's) early look at the issues the task names, before any runner exists
// (D-522): the repo's issues_repo, and the public-tracker rule as a session applies it under checkTracker,
// unattended (a task has no terminal). It stages nothing; the session fetches the text, so it is current. The task's
// network profile and the repo's allow_public_tracker come from the policy at root. The caller has validated the
// numbers (ghctx.CheckTaskIssues). A public tracker that allow_public_tracker does not cover is let through only when
// every issue and comment is by an owner, member or collaborator, which reads the issues here, as the session reads
// them again when it starts (D-524).
func CheckTaskIssues(ctx context.Context, c *config.Config, p *policy.Policy, root string, issues []int, gh ghctx.Runner) error {
	if len(issues) == 0 {
		return nil
	}
	k := p.Repo(root)
	if k.IssuesRepo.IsZero() {
		return refuseNoTracker(c, "a task's issues")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ghFetchTimeout)
	defer cancel()
	o := &driver.RunOptions{IssuesRepo: k.IssuesRepo, AllowPublicTracker: k.PublicTracker,
		Net: p.TaskNet(root), Yolo: p.TaskYolo(root), RepoArg: root, Task: true}
	verify, err := checkTracker(ctx, gh, o, true, true)
	if err != nil || verify == "" {
		return err
	}
	strangers, err := ghctx.Strangers(ctx, gh, k.IssuesRepo, issues)
	if err != nil {
		return err
	}
	if len(strangers) > 0 {
		return refuseStrangers(o, verify, strangers)
	}
	return nil
}

// checkTracker applies the public-tracker rule: nothing on --net llm; otherwise a warning when the tracker may be
// written by anyone, and a refusal when the run is --yolo or unattended and the repo's policy has not opted in.
// issuesOnly (ghctx.Request.IssuesOnly) lets a request for numbered issues through that refusal on who wrote the text:
// checkTracker then returns the warning's text, and the caller, once it has the issues, refuses with refuseStrangers
// unless every part is by an owner, member or collaborator. It returns "" when nothing is left to verify.
func checkTracker(ctx context.Context, gh ghctx.Runner, o *driver.RunOptions, unattended, issuesOnly bool) (string, error) {
	if o.Net == proxy.NetLLM {
		return "", nil
	}
	vis := ghctx.RepoVisibility(ctx, gh, o.IssuesRepo)
	if !ghctx.Exposed(vis) {
		return "", nil
	}
	line := ghctx.ExposureLine(o.IssuesRepo, vis, string(o.Net), o.Task)
	fmt.Fprintf(os.Stderr, "warning: %s\n", line)
	if (o.Yolo || unattended) && !o.AllowPublicTracker {
		if issuesOnly {
			return line, nil
		}
		if o.Task {
			return "", sys.Refuse(line+"; refused: a task has no terminal to ask", trackerTry(o))
		}
		why := "--yolo"
		if !o.Yolo {
			why = "no terminal to ask (a schedule or --no-input)"
		}
		return "", sys.Refuse(line+"; refused with "+why, trackerTry(o))
	}
	return "", nil
}

// trackerTry is the try: line of a public-tracker refusal: the owner's way out, in the policy for a task and a flag for
// a session.
func trackerTry(o *driver.RunOptions) string {
	if o.Task {
		return fmt.Sprintf("task_net = \"llm\" in [repo.%q] of policy.toml (a task's network is that key, not --net); allow_public_tracker = true there instead lets anyone's issue text reach a worker on dev", o.RepoArg)
	}
	return "emu run --net llm ... (the same arguments, on the llm profile)"
}

// maxStrangersShown bounds how many parts refuseStrangers lists.
const maxStrangersShown = 5

// refuseStrangers is the refusal of issues of a public tracker that someone other than an owner, member or collaborator
// wrote or that emu cannot attribute. line is checkTracker's warning; strangers are ghctx's words for the parts, which
// carry no text an author wrote.
func refuseStrangers(o *driver.RunOptions, line string, strangers []string) error {
	shown, more := strangers, ""
	if len(shown) > maxStrangersShown {
		shown, more = shown[:maxStrangersShown], fmt.Sprintf(" and %d more", len(strangers)-maxStrangersShown)
	}
	return sys.Refuse(line+"; refused: without allow_public_tracker only issues whose every part is by an owner, member or collaborator "+
		"reach a session that cannot ask ("+strings.Join(shown, "; ")+more+")", trackerTry(o))
}
