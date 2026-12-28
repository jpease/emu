package cli

import (
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/task"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

const (
	taskUsage = `usage: emu task <start|ls|conflicts|status|result|send|cancel|forget>

Delegated tasks (docs/design/host-tasks.md): a session started for a lead agent that returns at once, runs on
without its caller, and imports its own work when it ends cleanly. 'emu task <command> --help' describes one.
Tasks are the repository's: run in a linked worktree with no policy [repo] table of its own, every command names the
tasks of its main checkout.
`
	taskLsUsage = `usage: emu task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]

List the repo's tasks: state, start, deadline, branch count, verify result and conflicts.

  --json          print one JSON object; the session's text in it is marked "untrusted": true
  --state STATE   list only the tasks in STATE: queued, running, waiting, ended, imported or refused
  --names NAMES   list only these tasks, separated by commas or spaces
  --wait DUR      first wait, up to DUR, until a listed task that was queued or running is neither; exits 0 when
                  one finished, 3 when the wait ran out, 4 when none was queued or running
  --all           also list the finished tasks over 14 days old whose work the conflict check cannot place
  repo            the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#listing-tasks-and-waiting-on-them
`
	taskConflictsUsage = `usage: emu task conflicts [--json] [repo]

Say which branches of the repo's finished tasks would conflict when landed, with the checked-out branch or each
other, and on which paths. Nothing is landed or written.

  --json    print one JSON object; branch names and paths in it are marked "untrusted": true
  repo      the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#imported-branches-and-conflicts
`
	taskStartUsage = `usage: emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]

Start task NAME detached, in a workspace of its own, on the repo's policy tool and caps, and return at once with its
state. A clean end imports its work as 'emu import --task NAME' would.

  NAME           1 to 32 lowercase letters, digits and single hyphens; an existing name starts nothing
  --prompt TEXT  what the agent is asked to do: at most 64 KiB, not starting with "-", refused on a secret
  --base BRANCH  the host branch to seed the workspace from (default: the branch HEAD is on)
  --tool TOOL    run TOOL instead of the policy tool; it must be in the repo's task_tools
  --model MODEL  run the tool on MODEL; it must be in the repo's task_tools for the tool
  --issue N      stage issue N of the repo's issues_repo in the task's sessions (repeatable, at most 20)
  --wait         queue the task when the host has no room (machine cap, VM slots, VM memory), instead of refusing
  repo           the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#starting-a-task
`
	taskStatusUsage = `usage: emu task status [--json] NAME [repo]

Say where task NAME stands: its state, its session's exit status, a running session's latest messages and tool calls,
each imported branch's state and the next steps.

  --json    print one JSON object; the session's text in it is marked "untrusted": true
  repo      the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#status-result-and-the-handoff-note
`
	taskResultUsage = `usage: emu task result [--json] NAME [repo]

Show what task NAME produced: its branches and commits, import report flags, verify state, conflicts, outbox drafts
and the agent's handoff note.

  --json    print one JSON object; the session's text in it is marked "untrusted": true
  repo      the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#status-result-and-the-handoff-note
`
	taskSendUsage = `usage: emu task send NAME --text TEXT [--base BRANCH] [repo]

Send TEXT to task NAME: answer a waiting task, follow up an imported one, or continue one that was cancelled or whose
session exited non-zero. It resumes the tool's conversation in a new detached session on the task's workspace and
returns at once.

  NAME           the task; its first session must have ended with a conversation id (not gemini or shell)
  --text TEXT    what to say: at most 64 KiB, not starting with "-", refused on a secret
  --base BRANCH  first reset the task's branch to host branch BRANCH, keeping uncommitted work as a stash (an
                 imported task only)
  repo           the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#answering-a-waiting-task
`
	taskCancelUsage = `usage: emu task cancel NAME [repo]

Stop task NAME's session, or end it while it is queued or waiting, and keep its workspace; nothing is imported.
'emu task send' continues it. A lead agent cannot continue a task you cancelled here.

  NAME   the task
  repo   the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#ending-cancelling-and-forgetting-a-task
`
	taskForgetUsage = `usage: emu task forget NAME [repo]
       emu task forget --names NAMES [repo]
       emu task forget --landed [repo]

Retire finished tasks: their workspace and record go, and their imported refs too once their work landed.

  NAME           the task to forget
  --names NAMES  the tasks to forget, separated by commas or spaces (repeatable); all go or none does
  --landed       forget every task whose work is landed (or pushed); the others are listed as kept
  repo           the git repository (default: the one containing the current directory)

Docs: {docs}/reference/delegated-tasks.md#ending-cancelling-and-forgetting-a-task
`
	taskRunnerUsage = `usage: emu task runner [--slot-fd N | --wait] [--tool TOOL] [--model MODEL] [--resume [--base BRANCH]] NAME REPO PROMPT

The detached process emu task start leaves running. It is not meant to be run by hand.
`
)

// parseTaskStart parses `emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]...
// [--wait] [repo]`, options in any position. It knows no other option, so no caller can ask for a wider profile,
// --yolo or a flag of emu run's; the tool and model are only checked against the owner's task_tools when the task
// starts, and the issue count and duplicates when it starts too.
func parseTaskStart(args []string) (Command, error) {
	var o task.StartOptions
	prompted := false
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case a == "--wait":
			o.Wait = true
		case a == "--prompt" || a == "--base" || a == "--tool" || a == "--model" || a == "--issue":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			if err := parseTaskStartValue(&o, &prompted, a, args[i]); err != nil {
				return nil, err
			}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	name, err := taskOperands(pos)
	if err != nil {
		return nil, err
	}
	if !prompted {
		return nil, sys.UsageError{Msg: "missing --prompt"}
	}
	o.Name, o.RepoArg, o.Surface = name, repoOperand(pos), workspace.SurfaceTerminal
	return taskStartCommand(o), nil
}

// parseTaskStartValue sets the option a of emu task start to its value v.
func parseTaskStartValue(o *task.StartOptions, prompted *bool, a, v string) error {
	var err error
	switch a {
	case "--prompt":
		o.Prompt, *prompted = v, true
	case "--tool":
		o.Tool, err = tool.ParseTool(v)
	case "--model":
		o.Model, err = tool.ParseModel(v)
	case "--issue":
		var n int
		if n, err = ghctx.ParseNumber(a, v); err == nil {
			o.Issues = append(o.Issues, n)
		}
	default:
		var b repo.BranchName
		if b, err = repo.ParseBranchName(v); err == nil {
			o.Base = &b
		}
	}
	if err != nil {
		return sys.UsageError{Msg: err.Error()}
	}
	return nil
}

// parseTaskSend parses `emu task send NAME --text TEXT [--base BRANCH] [repo]`, options in any position.
func parseTaskSend(args []string) (Command, error) {
	var o task.SendOptions
	texted := false
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case a == "--text" || a == "--base":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			if a == "--text" {
				o.Text, texted = args[i], true
				continue
			}
			b, err := repo.ParseBranchName(args[i])
			if err != nil {
				return nil, sys.UsageError{Msg: err.Error()}
			}
			o.Base = &b
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	name, err := taskOperands(pos)
	if err != nil {
		return nil, err
	}
	if !texted {
		return nil, sys.UsageError{Msg: "missing --text"}
	}
	o.Name, o.RepoArg, o.Surface = name, repoOperand(pos), workspace.SurfaceTerminal
	return taskSendCommand(o), nil
}

// parseTaskLs parses `emu task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [repo]`, options in any
// position. --names may be given more than once; the names add up, each kept once.
func parseTaskLs(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	o := task.ListOptions{JSON: asJSON}
	var pos []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case a == "--all":
			o.All = true
		case a == "--state" || a == "--names" || a == "--wait":
			if i+1 >= len(rest) {
				return nil, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			if err := setTaskLsOption(&o, a, rest[i]); err != nil {
				return nil, err
			}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		return nil, sys.UsageError{Msg: "unexpected argument: " + pos[1]}
	}
	o.RepoArg = "."
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return taskLsCommand(o), nil
}

// setTaskLsOption sets option opt of emu task ls to v, refusing a value that does not parse as a usage error.
func setTaskLsOption(o *task.ListOptions, opt, v string) error {
	switch opt {
	case "--state":
		st, err := task.ParseState(v)
		if err != nil || st == "" {
			return sys.UsageError{Msg: "--state takes queued, running, waiting, ended, imported or refused"}
		}
		o.State = st
	case "--names":
		names, err := task.ParseNames(v)
		if err != nil {
			return sys.UsageError{Msg: "--names: " + err.Error()}
		}
		o.Names = addNames(o.Names, names)
	case "--wait":
		d, err := sys.ParseTimeout(v)
		if err != nil {
			return sys.UsageError{Msg: "--wait: " + err.Error()}
		}
		o.Wait = d
	}
	return nil
}

// parseTaskConflicts parses `emu task conflicts [--json] [repo]`.
func parseTaskConflicts(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	o := task.ConflictsOptions{RepoArg: ".", JSON: asJSON}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return taskConflictsCommand(o), nil
}

// parseTaskShow parses `emu task status|result [--json] NAME [repo]`.
func parseTaskShow(args []string) (task.ShowOptions, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 2)
	if err != nil {
		return task.ShowOptions{}, err
	}
	name, err := taskOperands(pos)
	if err != nil {
		return task.ShowOptions{}, err
	}
	return task.ShowOptions{Name: name, RepoArg: repoOperand(pos), JSON: asJSON}, nil
}

func parseTaskStatus(args []string) (Command, error) {
	o, err := parseTaskShow(args)
	return taskStatusCommand(o), err
}

func parseTaskResult(args []string) (Command, error) {
	o, err := parseTaskShow(args)
	return taskResultCommand(o), err
}

// parseTaskCancel parses `emu task cancel NAME [repo]`.
func parseTaskCancel(args []string) (Command, error) {
	pos, err := operands(args, 2)
	if err != nil {
		return nil, err
	}
	name, err := taskOperands(pos)
	if err != nil {
		return nil, err
	}
	return taskCancelCommand{Name: name, RepoArg: repoOperand(pos), Surface: workspace.SurfaceTerminal}, nil
}

// parseTaskForget parses `emu task forget NAME [repo]`, `emu task forget --names NAMES [repo]` and `emu task forget
// --landed [repo]`, options in any position. --names may be given more than once; the names add up, each kept once.
// With --names or --landed the one operand is the repo.
func parseTaskForget(args []string) (Command, error) {
	o := taskForgetCommand{RepoArg: ".", Surface: workspace.SurfaceTerminal}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case a == "--landed":
			o.Landed = true
		case a == "--names":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			names, err := task.ParseNames(args[i])
			if err != nil {
				return nil, sys.UsageError{Msg: "--names: " + err.Error()}
			}
			o.Names = addNames(o.Names, names)
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	switch {
	case o.Landed && o.Names != nil:
		return nil, sys.UsageError{Msg: "--landed takes no task names"}
	case o.Landed || o.Names != nil:
		if len(pos) > 1 {
			return nil, sys.UsageError{Msg: "unexpected argument: " + pos[1]}
		}
		o.RepoArg = repoOperand(append([]string{""}, pos...))
		return o, nil
	}
	name, err := taskOperands(pos)
	if err != nil {
		return nil, err
	}
	o.Names, o.RepoArg = []repo.TaskName{name}, repoOperand(pos)
	return o, nil
}

// addNames is names with each of more not already in it added, in order.
func addNames(names, more []repo.TaskName) []repo.TaskName {
	for _, n := range more {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

// parseTaskRunner parses the hidden `emu task runner`.
func parseTaskRunner(args []string) (Command, error) {
	o, err := task.ParseRunner(args)
	return taskRunnerCommand(o), err
}

// taskOperands checks NAME [repo] and returns the name.
func taskOperands(pos []string) (repo.TaskName, error) {
	switch {
	case len(pos) == 0:
		return repo.TaskName{}, sys.UsageError{Msg: "missing the task name"}
	case len(pos) > 2:
		return repo.TaskName{}, sys.UsageError{Msg: "unexpected argument: " + pos[2]}
	}
	name, err := repo.ParseTaskName(pos[0])
	if err != nil {
		return repo.TaskName{}, sys.UsageError{Msg: err.Error()}
	}
	return name, nil
}

func repoOperand(pos []string) string {
	if len(pos) == 2 {
		return pos[1]
	}
	return "."
}

type taskStartCommand task.StartOptions

type taskLsCommand task.ListOptions

type taskConflictsCommand task.ConflictsOptions

type taskStatusCommand task.ShowOptions

type taskResultCommand task.ShowOptions

type taskSendCommand task.SendOptions

type taskCancelCommand task.CancelOptions

type taskRunnerCommand task.RunnerOptions

type taskForgetCommand task.ForgetOptions

func (o taskStartCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Start(h, task.StartOptions(o))
}

func (o taskLsCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.List(h, task.ListOptions(o))
}

func (o taskConflictsCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Conflicts(h, task.ConflictsOptions(o))
}

func (o taskStatusCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Status(h, task.ShowOptions(o))
}

func (o taskResultCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Result(h, task.ShowOptions(o))
}

func (o taskSendCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Send(h, task.SendOptions(o))
}

func (o taskCancelCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Cancel(h, task.CancelOptions(o))
}

func (o taskRunnerCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Runner(h, task.RunnerOptions(o))
}

func (o taskForgetCommand) Exec(c *config.Config) error {
	h, err := task.StdHost(c)
	if err != nil {
		return err
	}
	return task.Forget(h, task.ForgetOptions(o))
}
