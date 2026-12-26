package emu

import (
	"context"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// MaxPromptBytes caps a task's start prompt, which reaches the tool as one argument.
const MaxPromptBytes = 64 << 10

// TaskOptions are the emu run options of a session of a task of the repo at root (docs/design/host-tasks.md section
// 5.1, D-127): --net llm unless the owner's task_net for the repo gives dev, the repo's policy tool (or tl, "" for
// none), its no-prompt mode (--yolo) unless the owner's task_yolo for the repo is false (D-139), the repo's policy
// caps (resolveRun applies them, as for every run), taskIdleDefault, and prompt as the tool's
// one non-interactive argument. tl and model are a caller's choice and must be on the owner's task_tools for the repo
// (Policy.CheckTaskPick, D-154); model reaches the tool through its own flag (tool.ModelArgs). issues are numbers
// of the repo's issues_repo the session stages as --issue does (D-522); they are the only GitHub context a task asks
// for. Nothing else a caller passes reaches any other option: no --pr, --issues, --include, --publish, --fresh or
// --force-linux.
func TaskOptions(p *policy.Policy, root, prompt string, tl, lead tool.Tool, model string, issues []int) (*driver.RunOptions, error) {
	if err := checkText("prompt", prompt); err != nil {
		return nil, err
	}
	o, err := taskRun(p, root, issues)
	if err != nil {
		return nil, err
	}
	picked := tl != "" || model != ""
	if model != "" {
		if _, err := tool.ParseModel(model); err != nil {
			return nil, err
		}
	}
	if tl == "" {
		if tl = toolOf(p, root); tl == "" {
			tl = lead
		}
		if tl == "" {
			return nil, sys.Refuse("policy.toml sets no tool for "+root+", so the task has none to run",
				"emu policy show "+sys.ShellQuote(root))
		}
	} else if _, err := tool.ParseTool(string(tl)); err != nil {
		return nil, err
	}
	if picked {
		if err := p.CheckTaskPick(root, tl, model); err != nil {
			return nil, err
		}
	}
	o.Tool, o.Given["tool"] = tl, true
	if o.Extra, err = tool.PromptArgs(o.Tool, prompt, model); err != nil {
		return nil, err
	}
	taskIdleDefault(o)
	return o, nil
}

// ResumeOptions are the emu run options of a later session of a task: the options of TaskOptions, with the tool the
// task's first session ran (never the policy's current choice: the conversation is that tool's) and its model ("" for
// the tool's default; a model must still be on the owner's task_tools) resuming its conversation id on text
// (docs/design/host-tasks.md section 5.4, tool.ResumeArgs). issues are the task's recorded issue numbers, staged
// afresh for this session.
func ResumeOptions(p *policy.Policy, root string, t tool.Tool, model, id, text string, issues []int) (*driver.RunOptions, error) {
	if err := checkText("text", text); err != nil {
		return nil, err
	}
	if model != "" {
		if err := p.CheckTaskPick(root, t, model); err != nil {
			return nil, err
		}
	}
	args, err := tool.ResumeArgs(t, id, text, model)
	if err != nil {
		return nil, err
	}
	o, err := taskRun(p, root, issues)
	if err != nil {
		return nil, err
	}
	o.Tool, o.Given["tool"], o.Extra = t, true, args
	taskIdleDefault(o)
	return o, nil
}

// taskIdleDefault gives a task's session a schedule tick's --idle-timeout default, but none to claude, though it
// streams (DECISIONS D-564). The policy's idle_timeout still applies to every tool.
func taskIdleDefault(o *driver.RunOptions) {
	if o.Tool != tool.ToolClaude {
		idleDefault(o, o.Tool, true, false)
	}
}

// taskRun is the options every task session shares, before its tool and arguments.
func taskRun(p *policy.Policy, root string, issues []int) (*driver.RunOptions, error) {
	o, err := ParseRun(nil)
	if err != nil {
		return nil, err
	}
	o.RepoArg, o.Issues = root, slices.Clone(issues)
	o.Net, o.Given["--net"] = p.TaskNet(root), true
	o.Task = true
	o.Yolo = p.TaskYolo(root)
	return o, nil
}

// checkText refuses text (what: "prompt" or "text") that is empty, larger than MaxPromptBytes, not UTF-8, or carries a
// NUL, which no argument can.
func checkText(what, text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return sys.Errorf("the %s is empty", what)
	case len(text) > MaxPromptBytes:
		return sys.Errorf("the %s is %d bytes; at most %d", what, len(text), MaxPromptBytes)
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		return sys.Errorf("the %s must be UTF-8 text without NUL characters", what)
	}
	return nil
}

// TaskBranches is where each branch imported from task t's workspace stands (importer.BranchStates), with the
// task's own commands in the allowed actions.
// reads shares the git reads of the tasks one answer covers.
func TaskBranches(c *config.Config, t workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error) {
	root, p, err := taskRepoPolicyBy(c, t, reads.Root)
	if err != nil {
		return nil, err
	}
	return reads.BranchStates(root, t.Slug, &t.Name, verificationOf(c, p, root, t.Slug))
}

// TaskReport is the import report of each branch imported from task t's workspace, as emu review --task --json
// prints it.
func TaskReport(c *config.Config, t workspace.Task) (importer.ReviewDoc, error) {
	root, p, err := taskRepoPolicy(c, t)
	if err != nil {
		return importer.ReviewDoc{}, err
	}
	return importer.TaskReport(root, t.Slug, t.Name, acceptanceOf(p, root, false), verificationOf(c, p, root, t.Slug))
}

// TaskBranchReview writes the report, commits and diff of imported branch b of task t to w, or with path only the diff
// of that path (importer.WriteTaskBranch), recording nothing.
func TaskBranchReview(c *config.Config, t workspace.Task, b repopkg.BranchName, path importer.ReviewPath,
	w io.Writer) error {
	root, p, err := taskRepoPolicy(c, t)
	if err != nil {
		return err
	}
	a, v := acceptanceOf(p, root, false), verificationOf(c, p, root, t.Slug)
	return importer.WriteTaskBranch(w, root, t.Slug, t.Name, b, path, a, v)
}

// taskRepoPolicy is the root of task t's repo, once it is known that the task and the repo are still what the record
// says, and the host policy.
func taskRepoPolicy(c *config.Config, t workspace.Task) (string, *policy.Policy, error) {
	return taskRepoPolicyBy(c, t, resolveRepo)
}

// taskRepoPolicyBy is taskRepoPolicy with the task's repo resolved by resolve.
func taskRepoPolicyBy(c *config.Config, t workspace.Task, resolve func(string) (repopkg.Path, error)) (string, *policy.Policy, error) {
	root, err := taskRootBy(c, t, resolve)
	if err != nil {
		return "", nil, err
	}
	p, err := policy.Load(c)
	return root.String(), p, err
}

// FindTask is task name of the repo whose tasks the work tree at root names (its main checkout's from a linked
// worktree with no [repo] table of its own, D-240), and the root of the repo it belongs to once it is known that the
// task and that repo are still what the record says: emu outbox --task reads the task's HOME as TaskDrafts does, and
// files with that repo's policy.
func FindTask(c *config.Config, root repopkg.Path, name repopkg.TaskName) (workspace.Task, repopkg.Path, error) {
	t, err := findTask(c, root, name)
	if err != nil {
		return workspace.Task{}, repopkg.Path{}, err
	}
	r, err := taskRoot(c, t)
	return t, r, err
}

// TaskDrafts is how many drafts the agent of task t wrote to its outbox, whether or not emu outbox can file them,
// across the backends that hold the task's workspace.
func TaskDrafts(c *config.Config, t workspace.Task) (int, error) {
	root, err := taskRoot(c, t)
	if err != nil {
		return 0, err
	}
	ctx := context.Background()
	routes, err := HomeRoutes(ctx, Drivers(c), root, t.Slug)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range routes {
		raw, _, err := ReadOutbox(ctx, c, d, t.Slug)
		if err != nil {
			return 0, err
		}
		drafts, refused, err := ghctx.ReadDrafts(raw)
		if err != nil {
			return 0, err
		}
		n += len(drafts) + len(refused)
	}
	return n, nil
}

// TaskHandoff is the raw handoff note of task t (at most ghctx.MaxHandoffBytes+1 bytes): the first one found on the
// backends that hold its workspace, nothing when its agent wrote none.
func TaskHandoff(c *config.Config, t workspace.Task) ([]byte, error) {
	root, err := taskRoot(c, t)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	routes, err := HomeRoutes(ctx, Drivers(c), root, t.Slug)
	if err != nil {
		return nil, err
	}
	for _, d := range routes {
		raw, err := ReadHandoff(ctx, c, d, t.Slug)
		if err != nil || len(raw) > 0 {
			return raw, err
		}
	}
	return nil, nil
}
