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

List every task of the repo, by name: its state (queued, running, waiting, ended, imported or refused), when it
started and, while it runs, when its session's deadline ends it, how many branches were imported from its workspace
and their verify result taken together (flagged when any branch is, passed when all are, not run otherwise), with
each flagged branch's base result beside the flag ("flagged (base fails too)", "flagged (base passed)"; the flag
stands either way) and the last lines of its output, and, once it is neither queued nor running, how many conflicts
'emu task conflicts' reports for its branches. A finished task whose last state is more than 14 days old and whose
work the conflict check cannot place on the checked-out branch (a branch of it conflicts with that branch, or its
merges could not be worked out) is left out and named on a last line; --all lists it.

  --json          print one JSON object: tasks [{name, repo, state, detail, started_at, updated_at, deadline_at
                  (null unless running), branches (a count; null when unreadable), unchanged and superseded (counts
                  of the branches left out of branches), verify (null with no branch), flagged [{branch, commit,
                  verify_base, verify_tail}] (the flagged branches, their base's verify state and at most 5 last
                  output lines), conflicts (a count; null while queued or running, or when unreadable), notes}],
                  hidden (the names of the tasks left out as above), untrusted and notes; with --wait also finished
                  (the names of the tasks that finished). detail (an import refusal can quote paths it wrote) and
                  the flagged branches are the session's text; the object is marked "untrusted": true. Without
                  --json, they are printed between BEGIN and END lines when stdout is not a terminal.
  --state STATE   list only the tasks in STATE: queued, running, waiting, ended, imported or refused; it still leaves
                  out the tasks above unless --all is given
  --names NAMES   list only these tasks: names separated by commas or spaces, each one the repo must have
  --wait DUR      first wait, up to DUR (90m, 8h, 30s or seconds), until one of the listed tasks (every task without
                  --names, whatever --state) that was queued or running is neither, then list them and the ones that
                  finished. Exits 0 when one finished, 3 when the wait ran out first, 4 at once when none was queued
                  or running (nothing to wait for).
  --all           also list the finished tasks left out above; --names lists the tasks it names whatever their age
  repo            the git repository (default: the one containing the current directory)
`
	taskConflictsUsage = `usage: emu task conflicts [--json] [repo]

Say which branches imported from the repo's finished tasks (neither queued nor running) would conflict when landed:
each branch the checked-out branch does not hold yet is merged against the checked-out branch, which emu land lands
into, and against each other such branch, with git merge-tree and the host's filters and merge drivers off, as emu
land works a merge out. Each conflicting pair is listed with the paths it conflicts on. A branch still at the commit
its task was seeded from (the base branch it started from, unchanged) is none of the task's work: it is left out and
listed, as is a branch whose commits another task's branch holds as rebased or squashed copies (superseded, matched
by patch id against the checked-out branch). Nothing is landed: no session runs, and no ref, index or work tree is written. A pair that merges cleanly
here can still conflict when landed after another branch; emu land works each merge out again.

  --json    print one JSON object: repo, host {host, task, branch, commit} (the checked-out branch; null when HEAD
            is not on a branch), branches [{host, task, branch, commit}] (every branch checked), seeds (the branches
            left out at their task's seed commit, in the same form), superseded (the branches left out because
            another task's branch holds their work, each with by, that branch), conflicts [{a, b, paths (at most 20),
            path_count}] (b is the checked-out branch when one side is), untrusted and notes.
            Branch names and paths are the sessions' text; the object is marked "untrusted": true. Without --json,
            the conflicts are printed between BEGIN and END lines when stdout is not a terminal.
  repo      the git repository (default: the one containing the current directory)
`
	taskStartUsage = `usage: emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]

Start task NAME of the repo and return at once with its name and state; the session runs on without the caller,
detached, its output in ~/Library/Logs/emu-task-<workspace>.log. A task has a workspace of its own (an empty HOME,
no checkout on the host), seeded from BRANCH, and nothing else is chosen by the caller but a tool and a model from
the owner's list and issue numbers of the repo's tracker: it runs the tool policy.toml names for the repo (or --tool), non-interactively on TEXT, in the tool's no-prompt mode (--yolo) unless the repo's policy sets
task_yolo = false, with the repo's policy caps and on --net llm unless the repo's policy sets task_net = "dev". When
its session exits 0 the work is imported as 'emu import --task NAME'
would, with no override, to refs/agent/<task workspace>/*; a refused import leaves the task refused, paused until the
owner's 'emu import --task NAME' succeeds.

  NAME           1 to 32 lowercase letters, digits and single hyphens; a name the repo already has returns that
                 task as it stands and starts nothing
  --prompt TEXT  what the agent is asked to do: at most 64 KiB, not starting with "-"; refused when gitleaks finds a
                 secret in it, since an untrusted session reads it
  --base BRANCH  the host branch the workspace is seeded from (default: the branch HEAD is on in the work tree the
                 command runs in, a linked worktree's own; the task is still recorded under the main checkout).
                 The seed also holds the repo's trunk (policy base, else the branch origin/HEAD names, if the
                 repo has it) as refs/remotes/origin/<trunk>, which a session can rebase onto
  --tool TOOL    run TOOL (claude, codex, gemini or omp) instead of the policy tool; it must be listed in the repo's
                 policy.toml task_tools, which only the owner writes
  --model MODEL  run the tool on MODEL, passed through the tool's own --model flag; a short identifier (letters,
                 digits and . _ - / :) that task_tools lists for the tool. With no task_tools, --tool and --model
                 are refused and the task runs the policy tool on its default model. The choice is recorded
  --issue N      stage issue N of the repo's policy issues_repo for the task's sessions as $EMU_CONTEXT/issue-N.md and
                 issue-N.json, as 'emu run --issue N' does: fetched with the host's gh when each session starts (so a
                 'task send' sees the issue as it is then), marked untrusted input, and the same public-tracker rule
                 applies (nothing is checked on --net llm; on dev a public tracker is refused unless the repo's
                 policy sets allow_public_tracker or every issue and comment is by an owner, member or collaborator).
                 Give it again for more issues, at most 20, each once. Refused at
                 once when the repo's policy has no issues_repo. The task's record keeps the numbers, never the text
  --wait         when the machine cap is full, queue the task instead of refusing the start (see below)
  repo           the git repository (default: the one containing the current directory)

One machine cap counts task sessions, schedule ticks and macOS VMs in use (policy.toml machine_cap, default 2); a
start beyond it is refused at once. With --wait it is queued instead: start returns at once with the task queued,
and its detached runner, holding no slot, starts the session when a slot frees, never passing the cap ('emu task
cancel NAME' takes it off the queue; a queued task has no time limit and no order among queued tasks). 'start'
notes uncommitted changes in the host tree, which the session does not see. The global disk floor (min_free) still
ends every session when free space drops below it, so one task that fills the disk ends the others.
`
	taskStatusUsage = `usage: emu task status [--json] NAME [repo]

Say where task NAME stands: its state (queued, running, waiting, ended, imported or refused), the exit status of its
session once it ran, where each branch imported from its workspace stands (imported, reviewed at the tip, landed,
pushed; verify passed, flagged or not run) and the next steps emu offers (allowed_actions: cancel while it is queued or runs,
'emu import --task NAME' once it ended or its import was refused, 'emu review --task NAME --branch B' for an
imported branch; never an override).

  --json    print one JSON object: name, repo, state, detail, exit_status (null until the session ran), branches
            [{branch, commit, state, verify, verify_state, allowed_actions, untrusted}], unchanged and superseded
            (branches left out of branches: still at a seed, or held by another task's branch), allowed_actions
            [{action, command}], untrusted and notes. detail and the branch names are the session's text (an import
            refusal can quote paths it wrote); the object is marked "untrusted": true. Without --json, that text is
            printed between BEGIN and END lines when stdout is not a terminal.
  repo      the git repository (default: the one containing the current directory)

Nothing a session wrote decides which actions are listed.
`
	taskResultUsage = `usage: emu task result [--json] NAME [repo]

Return what task NAME produced, as a subagent returns a message: its state and exit status, each branch imported
from its workspace with its commits, the import report's flag lists (blocking, accepted, review before building,
hidden characters, large files, secret scan) and verify state (a flagged one with its base's result beside it and
the last lines of its output), once it is neither queued nor running the conflicts 'emu task conflicts' reports for
its branches, how many issue drafts its agent left in the outbox (with one or more, the next steps list 'emu outbox
--task NAME REPO', the owner's step, which lists, shows and files them), and the handoff note.

The handoff note is the one file ~/emu-handoff.md in the task's HOME, which the agent is told to write at the end of
its session: what it finished and where, which step needs the host and why. emu reads it through a helper
container (the macOS VM route: from the stored HOME), keeps at most 16 KiB of it (a longer note is cut and says
so), shows control characters dropped and invisible ones as <U+XXXX>, and only displays it: nothing in it reaches
allowed_actions or a command.

  --json    print one JSON object: name, repo, state, detail, exit_status, branches (the objects emu review --json
            prints, with allowed_actions, and verify_base and verify_tail for a flagged tip), unchanged and
            superseded (as for status), conflicts (as emu task conflicts --json lists them; null while queued or
            running, or when unreadable), outbox_drafts (null when unreadable), handoff {text, truncated,
            untrusted} (null when there is none), allowed_actions, untrusted and notes. Session text carries
            "untrusted": true; without --json it is printed between BEGIN and END lines when stdout is not a
            terminal.
  repo      the git repository (default: the one containing the current directory)
`
	taskSendUsage = `usage: emu task send NAME --text TEXT [--base BRANCH] [repo]

Send TEXT to task NAME: an answer to a task that is waiting, a follow-up to one whose work was imported, or the next
turn of one that ended because its session exited non-zero (not by a cancel), such as one a provider's rate limit
stopped. emu resumes the tool's conversation, by the id its session printed, in a new session on the task's own
workspace (the same tool, caps, network profile and no-prompt mode as 'emu task start'), where work the session left
uncommitted still is, and returns at once with the task's state, as start does; the new session runs on detached.
When it exits 0 its work is imported again, as after the first session, or the task waits again if it asked more.

A session asks by ending its turn after writing ~/emu-handoff.md with a section headed "## Questions" (emu-guide.md
tells it to; it is told to stop and ask instead of guessing). A session that ended 0 with such a section leaves the
task 'waiting' (and not imported yet): 'emu task result NAME' shows the questions, fenced and marked as the agent's
words. A waiting task holds no session, key or machine slot; it reads as ended once it has waited for 1h without an
answer, its workspace kept ('emu import --task NAME' takes the work as it is). 'emu task cancel' ends it at once.

  NAME         the task; its first session must have ended and printed a conversation id (claude, codex and omp
               do; a gemini task is refused, as its resume was never verified, and shell has no conversation)
  --text TEXT  what to say: at most 64 KiB, not starting with "-"; refused when gitleaks finds a secret in it,
               since an untrusted session reads it (the scan does not stop source or other host data: what the
               sender may read decides that). The session record keeps the text's byte length and SHA-256,
               never the text
  --base BRANCH  first reset the branch the task's workspace has checked out to host branch BRANCH (its commit
               now), so the session continues from the host's version of the work after you rebased or
               squash-merged it; uncommitted changes and untracked files are kept as a stash entry. Only for an
               imported task, so no work is left behind: a waiting task, or one whose session exited non-zero,
               needs 'emu import --task NAME' first. The task's record keeps the branch and commit, and a
               branch still at that commit counts as unchanged. Say in TEXT that the branch was reset
  repo         the git repository (default: the one containing the current directory)

Refused, sending nothing: a task whose session still runs, one that ended otherwise (cancelled, past the waiting cap,
a runner that died) or whose import was refused (only the owner's 'emu import --task NAME' ends that pause), one
whose first session never started ('emu task start NAME' starts it again), --base for a task that is not imported,
and a full machine cap.
The handoff note an earlier session wrote is not carried over: a note the resumed session leaves unchanged is
treated as no note, so a resumed task never shows or waits on stale questions.
`
	taskCancelUsage = `usage: emu task cancel NAME [repo]

Stop task NAME's session and keep its workspace: nothing is imported, and 'emu import --task NAME' brings the work
back later. A waiting task has no session; it is ended. A queued task is taken off the queue and ended: its session
never starts, and it held no machine slot. A task that is not queued, running or waiting is left as it is.
`
	taskForgetUsage = `usage: emu task forget NAME [repo]
       emu task forget --names NAMES [repo]
       emu task forget --landed [repo]

Retire finished tasks of the repo, so they leave 'emu task ls' and every conflict check. A task goes as 'emu rm' removes
a task workspace: its clone and HOME, then its record, which frees its name. When every branch of its work (those not
still at a commit it was seeded with, and not superseded by another task's branch) is landed or pushed, its imported
refs under refs/agent/<task workspace>/ and the review, publish and verify records of them go too; otherwise they
stay, as 'emu rm' leaves them.

  NAME           the task to forget
  --names NAMES  the tasks to forget, separated by commas or spaces; it may be given more than once. Named tasks go
                 together or not at all: one the repo lacks, or one that is queued, running or waiting for an answer,
                 is in use, or holds work 'emu import --task NAME' has not brought back refuses the command, naming
                 each
  --landed       forget every task of the repo that has a landed (or pushed) branch and no branch of work that is
                 neither; every other task is listed as kept, with the reason
  repo           the git repository (default: the one containing the current directory)

A branch is landed when the checked-out branch holds it: as an ancestor, as a merge that would change nothing, as
the same patch ids (a rebase or squash), or as one commit, not reverted later, that changes every file the branch
changes and either has a line starting with a closing keyword for an issue the branch's commits close the same way
('Closes #N') or is a merge of the branch ("Merge branch 'NAME'", "Merge pull request #N from OWNER/NAME"). The issue
numbers come from the session's own commits, so check 'emu task status NAME' before --landed.

The checks run again once emu holds the tasks' locks, and only that answer counts. The tasks then go one at a time,
refs first: a failure keeps that task (its refs already deleted when only its workspace could not be removed, and
'emu task forget NAME' finishes it) and the others still go. Nothing is landed or pushed, and no host branch is
touched.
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
