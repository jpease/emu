# Delegated tasks

`emu task` runs a session for a lead agent (Claude Code, Codex, omp). It returns at once, the session runs on without
its caller, and a clean end imports itself.

See the [guide](../guides/delegated-tasks.md) for a walkthrough, [Running tasks for a repo](host-agents.md#running-tasks-for-a-repo)
before a repo's first task, and [docs/design/host-tasks.md](../design/host-tasks.md) (sections 4.4, 4.5, 4.6, 4.7, 5.1
to 5.5 and 6.1) for the design.

Contents:

- [Starting a task](#starting-a-task)
- [Ending, cancelling and forgetting a task](#ending-cancelling-and-forgetting-a-task)
- [Answering a waiting task](#answering-a-waiting-task)
- [Listing tasks and waiting on them](#listing-tasks-and-waiting-on-them)
- [Imported branches and conflicts](#imported-branches-and-conflicts)
- [Status, result and the handoff note](#status-result-and-the-handoff-note)
- [Notifications](#notifications)
- [Machine cap, disk and cleanup](#machine-cap-disk-and-cleanup)

```sh
emu task start fix-login --prompt "Fix the login redirect and run the tests" ~/src/app
emu task ls --json ~/src/app
emu task ls --wait 30m --names fix-login,add-docs ~/src/app
emu task conflicts ~/src/app
emu task status fix-login --json ~/src/app
emu task result fix-login --json ~/src/app
emu task send fix-login --text "Use postgres" ~/src/app
emu task cancel fix-login ~/src/app
emu task forget --landed ~/src/app
emu review --task fix-login --branch feat ~/src/app
emu import --task fix-login ~/src/app
emu land --task fix-login --branch feat ~/src/app        # after your confirmation: see Landing a commit
emu land ~/src/app                                      # every finished task's ready branches, as one series
```

## Starting a task

```text
emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]
```

This opens task NAME's own workspace: slug, clone and empty HOME, with nothing in the host repo (see
[Workspaces](workspaces.md)). NAME is 1 to 32 lowercase letters, digits and single hyphens.

`start` takes what the task needs of the host ([Admission](#admission)), starts the task's runner, prints
`task NAME: running` and returns in well under two seconds. Without room it is refused, or with `--wait` queued (see
[Queue](#queue)).

### What the workspace is seeded with

The first session seeds the workspace from BRANCH, by default the branch HEAD is on in the command's work tree.

The seed also holds the trunk as `refs/remotes/origin/<trunk>`, with no remote and no local branch, so a task started
on an older branch can `git rebase origin/<trunk>`.

- The trunk is the policy `base`. Without it, it is the branch `origin/HEAD` names, when the host has a local branch of
  that name, at the host commit it names when the first session starts.
- The main checkout's checked-out branch never stands in. With neither of the above, the seed holds BRANCH alone.
- A trunk from `origin/HEAD` that is gone by the seed refuses the session with `origin/HEAD: REPO has no branch "NAME"`.
- Later sessions keep the first seed's trunk. A newer trunk needs a new task.

With uncommitted changes in the host tree, `start` notes that task NAME does not see them: it starts from the branch as
committed.

### When the name already exists

`start` prints the existing task's state (`queued`, `running`, `ended`, `imported`, `refused`) and starts nothing, even
on a host without room. It then says
`task NAME already exists (STATE): no new session was started`, and that the prompt was not used. For an ended or refused
task it adds that a new attempt needs another name. For an `ended` task that `send` takes, it says one of these
instead:

| Task | Second line |
|---|---|
| Resumed session never started | `send the text again` |
| Session ran and exited non-zero | `its session exited N: send it text to continue ...` |
| Cancelled | `it was cancelled: send it text to continue ...` (a lead agent is told only the owner continues a task the owner cancelled) |

The exception is a task whose session never started for a reason of emu's or the machine's:

- the proxy did not come up;
- docker refused the container (exit 125 or 127);
- its runner could not start or died while queued;
- a start or send was interrupted before its runner was recorded (a minute later the task reads `ended`);
- an error of emu's came before the session.

Its record has `start_failed`, and its `detail` starts `the session did not start`. A start of its name runs it again on
the same workspace and base branch with the new prompt, tool and model, after the line
`task NAME: its last session never started; starting it again`. It takes a slot as a new start
does. `--base` with another branch is refused.

A cancelled task, and one whose session ran, need another name for a new start, though `send` may continue them. A task
never offers both a start and a send.

### A workspace from a different repository

A new task is refused if the repo's own workspace was seeded from a different repository (a new clone at the path, or
rewritten history; see [Workspace identity](workspaces.md#workspace-identity)), because that workspace's record blocks
every task of the repo. The refusal names `emu rm <slug>`, which removes the old workspace and its tasks, and
`emu rm --archive DIR <slug>`, which first saves their commits as bundles in DIR. Start the task again afterwards.

### Linked worktrees

A task belongs to the repository and is recorded under its main checkout. In a linked worktree, or given a path inside
one, `emu task`, the `--task` of `emu import`, `review`, `verify` and `land`, and the control surface reach the main
checkout's tasks. The worktree is matched as the policy's worktree match does (see [Policy file](policy-file.md)): a
directory whose `.git` file names a repo that does not list it keeps its own tasks.

- A worktree with its own `[repo]` table keeps its own tasks too. A task runs on the table that applies where it
  started, and its import, verify and landing read the same one.
- `repo` in `--json` objects and in next steps is the main checkout. `emu task conflicts` merges against its
  checked-out branch.
- `emu land`, with or without `--task` or `--branch`, lands into the worktree's checked-out branch. Without `--branch`
  it takes the main checkout's tasks.
- `emu task start` in a worktree seeds from the worktree's branch unless `--base` names another, and notes that task NAME
  is recorded under the main checkout. A detached worktree must name `--base`.
- A quarantined worktree or main checkout refuses `emu task start`, `emu task send`, `task_start` and `task_send`. Its
  other task commands work.
- `emu run` in the worktree keeps its own workspace, slug and session record. Only tasks are the main checkout's.

### Tool and model

The repo-only policy key `task_tools` lists the tools a task may run and each one's allowed models. Only the owner
writes it. `--tool` and `--model` (the control surface's `tool` and `model`) must name a listed tool and a model listed
for it. Either may be given alone: the tool defaults to the default tool, the model to the tool's own default. Without
both, the task runs the default tool on its default model, with or without a list. The default tool is the policy `tool`,
else, for a start through `emu lead TOOL`, that `TOOL`.

Write it as `[repo."/abs/path".task_tools]` with `claude = ["opus", "sonnet"]` and `codex = ["gpt-5.2"]`; `omp = []`
means the default model only. It can also go inline among the repo's keys (`task_tools = { claude = ["opus"] }`), with
the sub-table form after them. Define it once: an inline key plus the sub-table is a duplicate key, and the whole
policy stops loading.

An unlisted choice, or any choice without `task_tools`, is refused with `error:` and `try:` lines and starts nothing.
The error gives the owner the exact line to write, keeping what is listed (`task_tools = { codex = [], omp = ["haiku"] }`),
and says whether it replaces the existing key. emu writes nothing; the owner edits `policy.toml`.

The model reaches claude, codex and omp as one argument after `--model`, never through a shell string. It is at most 64
letters, digits and `. _ - / :`, starting with a letter or digit. gemini takes no model. The task's record and the
start's record line keep it, and a later `send` resumes on it while it is still listed.

### Issues

`--issue N` names issues of the repo's policy `issues_repo`, the only tracker a task can read. Repeat it for up to 20
issues, each once, each positive (`task_start` takes `issues`, comma- or space-separated). There is no `--pr`,
`--issues` or repo argument.

Every session finds each issue as `$EMU_CONTEXT/issue-N.md` and `issue-N.json`, marked untrusted (see
[Issues in the session](github-outbox.md#issues-in-the-session)). A start hands the lead agent only the numbers. The
lead reads an issue with [`issue_read`](host-agents.md#the-task-control-surface-emu-host-serve).

The host's `gh` fetches the issues when each session starts, so queued tasks and resumed sessions read them as they are
then. The record keeps only numbers, and `emu log` shows `--issue N` on the start. An issue `gh` cannot fetch ends the
task as a session that did not start, with `gh`'s error in its detail; `start` again retries it.

`start` refuses at once, creating nothing, when:

- the repo's policy has no `issues_repo`;
- the task runs on `--net dev` (`task_net = "dev"`), or
  [something widens its `llm` session](github-outbox.md#the-tracker-and-the-hosts-gh), such as `allow_llm`, and the
  tracker is public or its visibility cannot be read, unless the policy sets `allow_public_tracker` or an owner,
  member or collaborator wrote every issue and comment (`start` reads this from `gh`). The refusal for another author's
  comment names its number and author association, never its text. `--net llm`, the default, checks nothing when
  nothing widens it.

`send` checks the rule again before it resumes, and each session applies it again when it starts, so a comment a
stranger added in between ends the task as one whose session did not start.

### What a session runs

`start` takes only `--prompt`, `--base`, `--issue`, `--wait`, `--tool` and `--model`
(see [Tool and model](#tool-and-model)). It has no `--include`, `--publish`, `--fresh` or `--force-linux`, so a caller
has nothing else to widen. A lead agent with a shell can still run `emu run` with any flag (design section 1.2).

The session runs the repo's policy `tool` (claude, codex, gemini or omp) once, without a terminal, on the prompt. No
tool, or `shell`, is refused. The commands are `claude -p ... --output-format stream-json --verbose`,
`codex exec --json`, `gemini -p` and `omp -p --mode json`. emu records the conversation id that a later `send` resumes
from the first output event, while the session runs.

- The tool runs in no-prompt mode (what `--yolo` maps to) unless the policy sets `task_yolo = false` (default true; no
  caller can set it). With `false`, the tool's own settings decide what it does without asking, such as a settings file
  `home_seed` copies in.
- A codex task needs `task_yolo = true` in a Linux session
  ([Codex that cannot ask for approval](running.md#codex-that-cannot-ask-for-approval)). With `false`, `start` and
  `send` refuse and start nothing.
- The profile is `--net llm` whatever the repo's `net` key says, unless the policy sets `task_net = "dev"`. With the
  repo's [`llm_registry`](allowlist.md#registries-for-llm-sessions) an `llm` task installs packages too.
- The repo's caps apply (`mem`, `cpus`, `timeout`, `min_free`). `idle_timeout` defaults to 20m, but stays off for
  claude.
- GitHub text is staged only for the [named issues](#issues).

A task has no terminal, so `emu run`'s public-tracker check applies as in [Issues](#issues).

### Prompt

The prompt is at most 64 KiB of UTF-8, with no NUL and no leading `-`. gitleaks scans it as it scans outbox drafts.
A finding or a failed scan refuses the start and names the rule and line, never the value. Without gitleaks, a note says
the scan was skipped. The prompt is one argument, visible in the process list.

### Runner

The runner is emu itself (`emu --no-input task runner ...`, hidden), in its own session like the session watcher, so it
outlives the caller, its terminal and its process group. It:

- holds the machine slot and its session's VM slot, or waits for them if queued;
- records itself in `$EMU_STATE/tasks/<repo slug>/<name>.json` (mode 600, written only by emu: state, detail, runner
  pid);
- runs the session, and logs it with the session's output to `~/Library/Logs/emu-task-<task workspace>.log`.

As in a [schedule's log](../guides/scheduled-runs.md), session and import output is sanitized, prefixed `  | ` and
capped at 4 MiB a runner, so a long session can push the import report out of the log (`emu task result` still has it).
A log above 64 MiB moves to `<log>.1` before the next runner writes. `emu task forget` removes both; `emu rm` keeps
them.

### Queue

`--wait` (`task_start` `wait` `"true"`) queues a start that finds no room ([Admission](#admission)). With room it runs
as without it. A queued start records the task `queued`, starts its runner with no slot, and returns in well under two
seconds, printing `task NAME: queued` and a line naming the full limit's holders and the `emu task cancel` that removes
it.

- The runner tries the same admission every 2 to 3 seconds, so no limit is ever passed. It holds nothing in between. It
  rereads the policy each time, so raising `machine_cap` or `vm_mem` starts queued tasks.
- The session seeds from BRANCH as committed when it starts.
- A queued task counts against nothing. Queued tasks start in no set order, and a start or tick without `--wait` can
  take a slot first.
- There is no time limit. A queued task survives its caller. After a reboot or a killed runner it reads `ended`
  (`the task's runner exited while it was queued`).
- A task whose VM is larger than `vm_mem` can never start, so it is refused even with `--wait`.
- `emu task send` is never queued; without room it is refused.

## Ending, cancelling and forgetting a task

### How a session's end sets the state

| Session end | Task state |
|---|---|
| Exit 0 | Imported as `emu import --task NAME` would, with no override: `imported`, branches under `refs/agent/<task workspace>/`. |
| Exit 0, and `verify` flags an imported branch, with `task_verify_retries` left | `running` again (see [Sending a failed verify back](#sending-a-failed-verify-back)). |
| Exit 0 with a `## Questions` section in the handoff note | `waiting`, nothing imported yet (see [Answering a waiting task](#answering-a-waiting-task)). |
| Import refused | `refused`, with the refusal in the record and the log naming `emu import --task NAME REPO`, until it succeeds. At a terminal the owner may add `--accept-risky` for blocked paths and `--accept-secrets` for secret findings. |
| Non-zero exit, or runner died unrecorded | `ended`, nothing imported. |

For an `ended` task, `detail` and `end_reason` say what stopped it. When emu or the backend stopped it, `detail` names
the reason and limit, for example `the session exited 137 (oom: the memory cap of 6g (mem)); nothing imported`
(see [status](#status)). When the tool exited non-zero on the model provider's error, `cause` and `retry_at` say so,
for example `the session exited 1 (rate-limit: the model provider refused requests for its rate or usage limit, retry
after 2026-12-14T17:24:00Z); nothing imported`. Continue such a task with `send` once the window has passed. Docker's
125 or 127 is not such an exit: the session never started (`start_failed`; see
[When the name already exists](#when-the-name-already-exists)).

### Sending a failed verify back

With the policy key `task_verify_retries = N` (repo, 0 to 5, default 0), a task whose import flags a branch of its
commits goes on
instead of ending. The runner resumes the task's conversation with the `verify` command, how it ended and the last 8 KiB
of its output, then imports and verifies again. It does this up to N times for each `start` or `send`.

- The task stays `running` meanwhile, and `detail` names the retry. It is `imported` once, after the last import.
- A branch still flagged after the last retry stays flagged. A retry never lowers a flag by itself.
- Each retry is a session with the repo's caps and time limit of its own, then a verify run. It costs model tokens and
  holds the task's machine slot for longer.
- Nothing is sent back when `verify` could not start or was not run, or when a dependency fetch failed during it. The
  same goes for a branch that landed or holds none of the task's work, and for a gemini task.
- Nothing is sent back for a flag on a snapshot of uncommitted or stashed changes: `emu-wip-export`,
  `emu-wip-worktree/*` and `emu-stash/*`. The export makes these again from what the session leaves.
- A retry session that asks questions leaves the task `waiting`. One that fails, or a cancel, leaves it `ended`. The
  branches imported before it stay.
- The output is what the branch's code printed in the verify run, which reaches emu's registry proxy and the
  `verify_allow` hosts. An `llm` task can read what that code fetched there.

The runner's log says why a failed verify was not sent back.

### cancel

`emu task cancel NAME [repo]` stops a task and imports nothing. The workspace and HOME stay. `send` continues a
cancelled task that has a conversation, on the same workspace with its uncommitted work. Cancel then send redirects a
running task.

For a running task, `cancel` marks it cancelled, sends its runner SIGTERM, which ends the session as for a schedule's
tick, waits up to 90 seconds, then prints `task NAME: ended; its workspace is kept: emu import --task NAME REPO`.

A lead agent can continue only what it cancelled itself. A task you cancel at a terminal stays stopped for it, even
after your `emu import --task`, until you send to it yourself. A task cancelled before emu recorded who did it counts as
yours.

Other cases:

- A task not queued, running or waiting is left alone (`nothing to stop`). If the lead agent had cancelled it, your
  cancel still makes the stop yours: `...; the lead agent had cancelled it, and now only you can continue it`.
- A runner already importing finishes the import, with its verify run cut short and reported as not run. A cancel before
  the import has its objects imports nothing.
- A waiting task has no session or runner, so it ends at once.
- A queued task ends before its runner takes a slot, and the runner is stopped and waited for. Its `detail` is
  `cancelled (emu task cancel) while queued; its session never started`, and cancel prints
  `task NAME: ended; taken off the queue, so nothing ran`. No slot was held. A runner
  that took its slots just before is cancelled as running.

### forget

`emu task forget NAME [repo]`, `--names NAMES` and `--landed` retire finished tasks, so they leave `emu task ls` and
every conflict check. Nothing is landed or pushed, no host branch is touched, and no control-surface tool runs it.

Each task goes as `emu rm` removes a task workspace (see [Removing workspaces](workspaces.md#removing-workspaces)):
clone and HOME on every backend, then the record, which frees the name, and the runner log. Unfiled issue drafts and
queued MCP calls go with it without stopping the forget; `emu task result` reports both.

A task cannot be forgotten while it is:

- queued, running or waiting (`try: emu task cancel NAME REPO`);
- in use;
- holding work `emu import` has not brought back (`try: emu import --task NAME REPO`).

Its imported refs under `refs/agent/<task workspace>/`, with their reviewed, published and verify records, go too only
when every branch of its work (ignoring branches at a seed and superseded ones) is `landed` or `pushed`:
`forgot task NAME (workspace SLUG): its workspace, record and imported refs (N branches)`. A ref is deleted only while it
still names the commit the check read. One already gone counts as deleted, and one that moved keeps all of the task's
refs. Otherwise the refs stay, as after `emu rm`:
`kept: its imported refs under refs/agent/SLUG/ (N branches not landed)`.

`--landed` takes every task with at least one `landed` or `pushed` branch and no other branch of work, and prints
`kept task NAME: <reason>` for the rest. It trusts the landed check, so a branch wrongly called `landed` loses its refs.
Check `emu task status NAME` first, and see the branch `state` `landed` under
[Listing workspaces](workspaces.md#listing-workspaces) for when a closing reference counts as a landing.

Named tasks (`NAME`, or `--names` as for `emu task ls`, repeatable) go together or not at all: a missing name, or one
task blocked at either check, refuses the command, naming each.

The check runs twice: to choose tasks, then again under the repo's tasks lock and each task's workspace lock, which
keep imports and sessions off. Only the second answer counts: a task whose refs moved to unlanded work in between is
kept (`--landed`) or keeps its refs (named).

Tasks then go one at a time, refs first. A failure stops only that task, and the command exits 1 naming it.

- Refs that cannot be deleted keep the whole task
  (`cannot forget task NAME (workspace SLUG): ...`, `nothing of it was removed`).
- A workspace the backend cannot remove keeps workspace and record, with landed refs already deleted
  (`cannot remove task NAME ...`, `deleted: its imported refs`). `emu task forget NAME` finishes it.

Each forgotten task writes a `forget` line to the session record; `emu log` adds `refs deleted` when its refs went.

## Answering a waiting task

`emu task send NAME --text TEXT [--base BRANCH] [repo]` answers a `waiting` task, follows up an `imported` one, or
continues an `ended` one that was cancelled or exited non-zero, such as by a rate limit (design sections 5.4 and 13).
It resumes the tool's conversation, by the id the session printed, in a new session on the task's workspace, where
uncommitted work still is.

Like `start`, `send` takes a machine-cap slot, starts a runner (`emu task runner --resume`) and returns at once with
`task NAME: running`. It has no `--wait`: a host without room refuses it.

- The session keeps the first one's tool (even if the policy now names another), the repo's caps, `--net llm` unless
  `task_net`, and no-prompt mode unless `task_yolo = false`.
- The resume forms are `claude -p --resume ID TEXT --output-format stream-json --verbose`,
  `codex exec resume ID --json TEXT` and `omp -p --mode json -r ID -- TEXT`. The live per-tool check is tracked
  separately.
- On exit 0 the work is imported again (the branch tip moves, so its state returns to `imported`), or the task waits
  again.
- A send before `retry_at` is accepted, with a line saying how long the limit lasts. The time comes from session output,
  and the provider still refuses a too-early request.

gitleaks scans the text as it does a start prompt, and a finding or failed scan refuses the send. The scan does not stop
source or other host data; what the sender can read decides that. The session record keeps the text's byte length and
SHA-256, never the text. The text is visible in the process list as an argument.

### Continuing from the host's version with --base

`--base BRANCH` continues an `imported` task from the host's version of its work, after a rebase or squash merge into
BRANCH. The runner first syncs BRANCH into the workspace as `emu sync --branch BRANCH` does, then resets the clone's
checked-out branch (or detached HEAD) to BRANCH's commit. The container route does this at once; the macOS VM route
queues a sync that the session applies before the tool starts.

- Uncommitted tracked changes and unignored untracked files are kept as one stash entry first (`git stash list`; the
  next import brings it back as `emu-stash/<n>`). Ignored files stay.
- The old commits leave the branch, but the resumed conversation remembers them, so TEXT should say the branch was reset.
- The task's record keeps `reset_base` and `reset_seed`, and the session record's `send` line keeps `base`. A branch
  still at `reset_seed` is listed as `unchanged` (see [Unchanged branches](#unchanged-branches)).
- A failed reset (workspace in use, sync error) leaves the task `imported`, with `detail` saying why the text was not
  delivered. A reset that fails inside a macOS VM guest fails the session's start instead.

### What send refuses

A refused send sends and records nothing. `send` refuses:

- a task whose session still runs;
- from the lead agent (`task_send`), a task the owner cancelled at a terminal (see [cancel](#cancel));
- any other `ended` task (past the waiting cap, or a runner that died unrecorded) and a `refused` one (only the owner's
  `emu import --task` ends that pause), each with a `try:` line;
- a `gemini` task (its resume flags never ran for lack of a key, design section 13.3) and a `shell` task;
- a task whose session printed no conversation id (it ended first, or the id was not a UUID);
- text that is empty, over 64 KiB, invalid UTF-8, holds a NUL or starts with `-`;
- a note in HOME that cannot be read to version it;
- with `--base`, a branch the host lacks, or a task that is not `imported`.

A task whose first session never started has no conversation; its `try:` is
`emu task start NAME --prompt '<prompt>' REPO`.

Three `ended` tasks are accepted: a resumed session that never started (`start_failed`, with a conversation) is sent the
text again, and a cancelled one or one whose session ran and exited non-zero is continued. A session docker never
started (exit 125 or 127) never counts as one that ran and failed.

`--base` requires `imported` because other workspaces may hold unimported work the reset would leave behind: a `waiting`
task and every `ended` one above. A cancelled or non-zero one imported nothing, and the refusal says so
(`task NAME's session exited N, so nothing of it was imported`); one whose resumed session never started may have
followed a waiting one. Send without `--base` continues them, and `allowed_actions` lists it that way. `--base` is
checked after state, tool and conversation id, so it never admits a refused task. The `try:` line is the owner's
`emu import --task NAME REPO`, after which the task is `imported`.

### Questions and waiting

`emu-guide.md` tells the agent to ask instead of guessing: finish what it can, commit, write `~/emu-handoff.md` with a
`## Questions` section (a level 1 to 3 heading with a line under it) and end its turn.

The task is `waiting` when the session exits 0, its own note (not an earlier session's) has that section, and the
conversation can be resumed. A task that cannot be answered (gemini, no id) is imported at once.

While waiting, nothing is imported. `allowed_actions` lists `cancel` and `send` (`emu task send NAME --text '<text>'
REPO`). `emu task result` shows the questions in the handoff note, fenced and marked as the agent's words. A waiting
task holds no container, key forwarder (so no held provider key) or machine slot. Each answer is a new session.

A `waiting` task reads `ended` after 1 hour, well under a session's 8 h default deadline, so the note cannot hold a task
forever (`no answer came within the waiting cap of 1h0m0s; the workspace is kept`). `send` then refuses, and
`emu import --task NAME REPO` brings the work back. The cap is a constant with no policy key.

## Listing tasks and waiting on them

`emu task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]` lists the repo's tasks by name from
`$EMU_STATE/tasks/<repo slug>/`.

Without `--json` each task is one line, and session text (`detail`, branch output) follows between `BEGIN`/`END
SESSION-AUTHORED` lines when stdout is not a terminal. A line shows:

- for a cause, `task NAME: ended (rate limited, retry after 2026-12-14T17:24:00Z), started ...` (or `provider error`; no
  time when unknown). A session that never started has no cause;
- `, N unchanged`, `, N superseded` and `, N conflicts`;
- for flagged tasks, `verify flagged (base fails too)` or `verify flagged (base passed)`. Each flagged branch follows
  among the session text as `task NAME branch BRANCH at <sha12>: verify flagged (base ...)` with its last output lines.

### Filtering

- `--state STATE` keeps that state (`queued`, `running`, `waiting`, `ended`, `imported` or `refused`). It still leaves
  out old tasks unless `--all` is given.
- `--names NAMES` keeps the named tasks (comma- or space-separated, repeatable). An unknown name exits 1 before printing.
- `--wait DUR` waits first; see [Waiting from a shell](#waiting-from-a-shell).

### Old tasks left out

The list omits a finished task whose last state (`updated_at`, else its start) is over 14 days old and whose work the
conflict check cannot place on the checked-out branch (a branch conflicts with it, or conflicts are `null`). `hidden`
names them, and the text form ends with
`hidden: N tasks (NAME, ...), over 14 days old with work that conflicts or could not be checked`.

`--all` lists them, as does naming them in `--names`. A task whose branches all landed or merge cleanly is never
omitted, and omitted tasks still take part in other tasks' conflict checks. `task_list` lists every task, with `hidden`
empty.

### The JSON object

`--json` prints `{"tasks": [...], "hidden": [...], "untrusted": true, "notes": [...]}`; `detail` is session text. Each
entry is
`{"name", "repo", "state", "detail", "tool", "model", "cause", "retry_at", "started_at", "updated_at", "deadline_at", "branches", "unchanged", "superseded", "landed", "verify", "flagged", "conflicts", "notes"}`.

- `state`, `detail`, `tool`, `model`, `cause`, `retry_at` and the times are those of [status](#status), so a dead runner
  reads `ended`.
- `branches` counts imported branches holding the task's work, `unchanged` those still at a seed commit
  ([Unchanged branches](#unchanged-branches)), `superseded` those another finished task holds
  ([Superseded branches](#superseded-branches)). All are `null` when unreadable (`notes` says why), and `superseded` also
  while `queued` or `running`.
- `verify` combines the counted branches: `flagged` when any tip is flagged, `passed` when all passed, `not_run`
  otherwise, `null` with no branch.
- `landed` counts branches the checked-out branch or its upstream holds (state `landed` or `pushed`, as
  `forget --landed` counts them), or `null` as `branches` is. A finished task whose `landed` equals `branches` (at least
  one) is history; the top-level `notes` counts them and names `emu task forget --landed REPO` to retire them.
- `flagged` lists counted branches with flagged tips as `{"branch", "commit", "verify_base", "verify_tail"}`: `[]` for
  none, `null` when unreadable. `verify_base` is the base's verify state (`failed`, `passed`, `timed_out`,
  `could_not_start` or `not_run`; see [The base commit](verify.md#verifying-imported-branches)); a branch whose base fails
  too stays flagged. `verify_tail` is the branch output's last 5 lines at most, blanks left out.
- `conflicts` counts what [conflicts](#conflicts) reports for the task. It is `null` while `queued` or `running`, when
  branches are unreadable, and when no merge could be worked out.
- Top-level `notes` concern every task (detached HEAD, another task's unreadable branches); an entry's concern its own
  branches.

### Waiting from a shell

`--wait DUR` (`90m`, `8h`, `30s` or seconds, above 0) is the shell form of `task_list`'s wait. It blocks until a task
among `--names` (or all) that was `queued` or `running` when the command began is neither, or DUR is up. `--state` only
filters output. A record removed during the wait counts as finished.

It then prints the list. `--json` adds `finished`, the finished tasks' names (task_list's object). The text form ends
with `finished: NAME, ...`, `the wait ran out after DUR: no task finished` or
`nothing to wait for: no selected task is queued or running`.

| Exit | Meaning |
|---|---|
| 0 | A task finished. |
| 3 | The wait ran out. |
| 4 | At once: no selected task was queued or running. |
| 1, 2 | Refusal, usage error. |

There is no cap beyond DUR, and the command holds no connection or slot. It reads task records every 250 ms and the
branches once, for the answer.

- A loop that blocks on several tasks without polling until none is queued or running:

    ```sh
    while :; do
      emu task ls --json --wait 1h --names fix-login,add-docs ~/src/app >list.json
      case $? in
        0) jq -r '.finished[]' list.json ;; # act on the tasks that finished
        3) ;;                               # the wait ran out: wait again
        *) break ;;                         # 4: nothing left to wait for; 1 or 2: an error
      esac
    done
    ```

Tasks have no ordering. A task that needs another's work starts from the host branch only after the owner has landed it.

## Imported branches and conflicts

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, in a repo with no finished task:

```text
$ emu task conflicts
checked 0 branches of finished tasks against the checked-out branch main (9a3314496f6d) and each other
no conflicts
```

### Unchanged branches

A task's import brings back every branch of its workspace, including the start branch, and the trunk if the session made
a branch of it, though the task wrote nothing on them.

The first session records its seed commits in the task's record: `seed` (the base branch's) and `trunk_seed` (the
trunk's, none without a trunk; see [What the workspace is seeded with](#what-the-workspace-is-seeded-with)). A send with
`--base` adds `reset_seed`. A branch whose tip is one of these holds none of the task's work, whatever its name.

- `emu task ls`, `status` and `result` leave it out of `branches`, verify results and land steps, and list it in
  `unchanged` as `{"branch", "commit"}`. The text form is one line, `unchanged since the task's seed (none of its work):
  B at COMMIT, ...`, between the `BEGIN`/`END SESSION-AUTHORED` lines.
- `task_review` moves it to `unchanged` and refuses it as `branch`. `task_land_request` refuses it, and `emu land` with
  no `--branch` leaves it out.
- `emu import`, `review --task` and `land --task` still see it.
- A task started before emu recorded seeds has none, and all its branches count as work.

### Superseded branches

A finished task's branch is superseded when another finished task's branch holds its work as other commits: rebased or
cherry-picked copies of each commit, or one squash commit.

- `emu task ls`, `status` and `result` leave it out of `branches`, verify results and land steps, and list it in
  `superseded` as `{"host", "task", "branch", "commit", "by"}`, with `by` in the same form. The text form is
  `superseded (another task's branch holds its work): B at COMMIT, held by task T branch B2 at COMMIT2`, between the
  `BEGIN`/`END SESSION-AUTHORED` lines.
- `superseded` is `null` while the task is `queued` or `running`.
- `emu land` with no `--branch` leaves it out. `emu import`, `review`, `land --task`, `task_review` and
  `task_land_request` are unchanged.
- A branch the other's tip reaches is stacked on it and not superseded. When two hold each other's work, the branch of
  the task emu recorded last (`updated_at`, then the later name) supersedes.
- Nothing is checked with HEAD off a branch. A branch whose patch ids git cannot work out is a note, neither superseded
  nor superseding.

#### How a copy is recognized

Both branches are measured against the checked-out branch by patch id (`git patch-id --stable` of a diff with no context
lines, renames and host diff drivers off), over each branch's commits the checked-out branch lacks and over its whole
change since the merge base. Because a patch id has no line numbers, merging the branch into the commit holding the copy
must also change nothing or conflict (git 2.40 or later; older git counts no copy). A branch with a merge commit
carrying its own change (a resolved conflict, a merged trunk) is held only by a squash of its whole change. The `landed`
state uses the same patch-id rule.

#### Caches

- `$EMU_STATE/patches/<repo slug>.json` keeps patches, keyed by checked-out and branch tips.
- `$EMU_STATE/pushed-landed/<repo slug>.json` keeps whether the checked-out branch holds a pushed branch's work, keyed by
  the two tips and the closing-rule name, so a repeated listing runs no git process for them (#248).
- Each listing reads the repo's imported refs and checked-out tips once, so git processes do not grow with landed
  branches.
- `emu rm` of the repo deletes both files.

### conflicts

`emu task conflicts [--json] [repo]` says which tasks' branches would conflict when landed. It merges each imported
branch of a task not `queued` or `running` with `git merge-tree` against the checked-out branch and against each other
such branch, with host filters and merge drivers off, as `emu land` does. It is read-only (no session, ref, index or
work tree change; merged trees are added to the object store, as `emu land`'s check does) and exits 0 either way.

It leaves out:

- a `landed` branch (rebased or squashed copies count, and so does a squash of a host-rebased version that closes the
  branch's issue; see the branch states);
- a `pushed` one whose merge against the checked-out branch shows that branch holds it;
- a branch still at its task's seed commit (see [Unchanged branches](#unchanged-branches));
- a superseded branch (see [Superseded branches](#superseded-branches)).

Without seeds, a task stacked on another's branch would report that branch's conflicts as its own. A task started before
emu recorded seeds has none, and its unchanged base branch is checked like work.

Pairs are checked two at a time, so a branch that merges cleanly with each other one can still conflict after they land;
`emu land` works every merge out again. A merge that cannot be worked out (no common history, which `emu land` refuses)
is a line in `notes`, never a conflict. A task with no workable merge has a `null` count (`task ls`) and list
(`task result`).

`--json` prints `{"repo", "host", "branches", "seeds", "superseded", "conflicts", "untrusted": true, "notes"}`.

- `host` and each entry of `branches` and `seeds` are `{"host", "task", "branch", "commit"}`. `host` is the checked-out
  branch (`"host": true`, `"task": ""`), or `null` when HEAD is not on a branch with a commit, and then nothing is merged
  against it.
- `branches` lists every branch checked, `seeds` those left out at a seed, and `superseded` those held elsewhere, each
  with `by`.
- Each conflict is `{"a", "b", "paths", "path_count"}`: two sides as above (`b` is the checked-out branch when one side
  is), at most 20 conflicting paths and the total.
- Branch names and paths are session text. Without `--json` the seeds, superseded branches and conflict lines go between
  `BEGIN`/`END SESSION-AUTHORED` lines when stdout is not a terminal.

A call runs one merge per branch and per pair; `emu task result` runs only its task's. Answers, git failures included,
are cached in `$EMU_STATE/conflicts/<repo slug>.json` by commit pair. A full check keeps only the pairs it asked about,
`task result` keeps the others too, and `emu rm` of the repo deletes the file.

## Status, result and the handoff note

### status

`emu task status [--json] NAME [repo]` says where the task stands. `--json` prints
`{"name", "repo", "state", "detail", "tool", "model", "exit_status", "end_reason", "cause", "retry_at", "started_at", "updated_at", "deadline_at", "activity", "branches", "unchanged", "superseded", "allowed_actions", "untrusted", "notes"}`.

| `state` | Meaning |
|---|---|
| `queued` | A `--wait` start waiting for room on the host ([Queue](#queue)). |
| `running` | The session runs. |
| `waiting` | The session asked a question ([Questions and waiting](#questions-and-waiting)). |
| `ended` | Also a dead runner, a task opened and never started, or one past the waiting cap. |
| `imported` | Work brought back. |
| `refused` | Import refused. |

The other fields:

- `tool` and `model` are what emu recorded for the task (not session text), and `send` reuses them. `tool` is `null`
  before the first session, `model` when the default runs.
- `exit_status` is the tool's status, `null` while running and for a session that never started, except docker's 125 or
  127.
- `end_reason` is why emu or the backend ended the session, with `emu log`'s strings: `deadline` (`--timeout`),
  `idle-timeout`, `disk-floor` (free space below `min_free`), `oom` (memory cap), `signal` (emu told to stop),
  `egress-lost` and `vm-exited` (macOS VM route). It is `null` when the tool exited itself, the task was cancelled or no
  session ran.
- `detail` names the limit (`oom: the memory cap of 6g (mem)`, or `the default memory cap of 6g (mem)` when `mem` is unset;
  `idle-timeout: ... 20m`), so a job too big for `mem` differs from a hung tool. A session that never started begins
  `the session did not start`. It can quote an import refusal, so a session-written path or branch name, and is
  sanitized and marked `"untrusted": true`.
- `started_at` is when emu opened the task, `updated_at` the last state change (`null` if never started), `deadline_at`
  the `--timeout` end as computed at the start, which a later sleep of the host moves on (`null` unless running with a
  started session). All are RFC 3339 UTC.
- `notes` says what could not be read.

#### cause and retry_at

`cause` is the model provider's error a non-zero self-exit ended on: `rate-limit` (HTTP 429) or `provider-error` (500,
502, 503, 504, 529). `retry_at` is when the output said requests are accepted again (RFC 3339 UTC: omp's wait, claude's
usage-limit reset, a `try again in`). Both are `null` otherwise, and `cause` is `null` when `end_reason` is set. The text
form prints `cause: rate limited, retry after ...`.

They come from claude's result, codex's `turn.failed` and `error` events and omp's `auto_retry_end` and `message_end`
events; the last error wins, and a later event showing progress clears it. A session can forge them, and they decide no
action.

#### activity

`activity` is what the agent did last while `running`, else `null`:
`{"events": [{"at", "kind", "tool", "text", "truncated"}], "untrusted": true}`, oldest first. It is empty until the first
message or tool call, and stays empty for gemini, whose output emu does not read.

- `kind` is `message` (the agent's text) or `tool` (`tool` names it, `text` holds the arguments). Call output, thinking
  and the prompt are never included. `at` is when emu read the event.
- It holds the latest 20 events, `text` at most 500 bytes and `tool` 64, `truncated` marking cuts. Events printed as one
  line over 4 MiB are left out.
- It is sanitized session text, line breaks shown as `\n`, decides no action and can say anything. The text form shows a
  `TASK ACTIVITY` block.
- The runner writes `$EMU_STATE/activity/<task workspace>.json` (mode 600) at most twice a second and deletes it at
  session end. `task result` and `task ls` omit it.

#### branches

`branches` is the `emu ls --json` list
(`{"branch", "commit", "state", "verify", "verify_state", "allowed_actions", "untrusted"}`), computed from refs and emu's
records. [Unchanged](#unchanged-branches) and [superseded](#superseded-branches) branches are listed separately, so
status reads the repo's other finished tasks' branches too.

#### allowed_actions

The next valid steps from recorded state alone. `"owner_step": true` marks one no tool runs, so the lead shows it to the
owner. No override (`--accept-risky`, `--accept-secrets`) is listed, nor a verify run, which has no `--task` yet.

- `cancel` while queued, running or waiting.
- `send` exactly when `emu task send` would accept: waiting, `imported`, or the accepted `ended` cases with a
  conversation id. `task_status` and `task_result` answer for the lead, so omit it for a task the owner cancelled;
  `emu task status` lists it.
- `emu import --task NAME REPO` once `ended` or `refused` (`owner_step`).
- For an accepted `ended` task, before that import, exactly one of `start` (`emu task start NAME --prompt '<prompt>'
  REPO`; its first session never started) or `send` (resumed session never started, cancelled, or exited non-zero).
- Each `imported` branch lists `emu review --task NAME --branch BRANCH REPO` (the `task_review` tool runs it).
- Each `imported`, `reviewed` or `published` branch whose tip verify does not flag lists
  `emu land --task NAME --branch BRANCH REPO` (`owner_step`, as are a listed `emu import` or `emu verify` of a branch;
  `task_land_request` only asks).

When the policy sets `push_remote` and `push_repo`, the land step is `emu land --push --task NAME --branch BRANCH REPO`
in `task status`, `task result`, `task list` and `emu review`. Set both for a remote-protected `main` (pull request,
required checks): a push of `emu land`'s local merge is rejected, while `--push` pushes `emu/NAME/<sha12>` and leaves the
host tree alone.

### result

`emu task result [--json] NAME [repo]` returns what a subagent returns. Its `--json` object is the status's, with:

- `guest_oom`: for a Linux VM session whose guest kernel killed processes for memory, the console fact
  (`the guest kernel killed 1 process for memory (oxlint)`), else `null`; the text form prints `guest memory: ...`.
  macOS guests have no such console. It is written together with `ended`, so a poll never sees one without the other.
  The guest can spoof it.
- `branches` holds the `emu review --json` branch objects (commits, `blocking`, `accepted`, `review`, `hidden`,
  `large_files`, `secrets`, `verify`, `state`, `verify_result`, and `verify_base` and `verify_tail` for a flagged tip, as
  in [ls](#the-json-object)), without `unchanged` and `superseded` ones. Text shows
  `branch feat at <sha12>: imported, verify flagged (base passed)` with the output's last lines.
- `"conflicts"`: the `emu task conflicts --json` entries involving this task's branches, `[]` for none, `null` as in
  [ls](#the-json-object) (`notes` says why). Only this task's merges run.
- `"outbox_drafts"`: the count of outbox drafts, `null` when unreadable. Above 0, `allowed_actions` lists `outbox`
  (`emu outbox --task NAME REPO`, `owner_step`), which lists them; `--show` and `--file` work on them
  (see [A task's drafts](github-outbox.md#a-tasks-drafts-emu-outbox---task)). Text shows a `next (outbox, ...)` line.
- `"mcp_queued"`: the count of queued MCP write calls, `null` when unreadable. Above 0, `allowed_actions` ends with
  `mcp_queue` (`emu mcp queue --task NAME REPO`, `owner_step`; see
  [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway)).
- `"handoff"`: `{"text", "truncated", "untrusted": true}`, or `null` with no note.

Without `--json` it prints the same as text, with session text between `BEGIN`/`END SESSION-AUTHORED` lines when stdout
is not a terminal.

### The handoff note

`emu-guide.md` tells the agent to write `~/emu-handoff.md`: what it finished and where, which step needs the host and
why, and what it needs decided.

The file is `/home/agent/emu-handoff.md` in the HOME volume (on the macOS VM route, `emu-handoff.md` in the agent's home,
read from the store's `home.tar`), beside `~/emu-outbox/`, outside the workspace, never exported. `home_seed` refuses it
as a destination.

emu reads it as it reads the outbox (a network-less helper container with the HOME volume read-only, or `home.tar` as tar
data, following no symlink) and sanitizes it: control characters dropped, invisible ones shown as `<U+XXXX>`. A note over
16 KiB is cut on a character boundary, with `"truncated": true` and a line saying so.

The note is only displayed: it changes neither listed actions nor anything emu runs (design rule R5).

A note from an earlier session stays until the agent writes a new one. On a `send`, emu stores the note's SHA-256; an
unchanged note after the resumed session neither holds the task waiting nor appears in `result` (`notes` says it is
withheld). A send that ran no session withholds nothing. Nothing is written into HOME.

### Session end

At a terminal, `emu run` prints the note after its end-of-session lines, before offering the import
(`==> the agent's handoff note (its words, not emu's; ~/emu-handoff.md):`). With stdout piped it prints none; use
`emu task result`. An unreadable note is reported as such, never as empty.

## Notifications

`emu task` returns at once, so nothing tells you when a task stops. The policy key `task_notify = true` (global, or a
`[repo]` table that wins either way) shows a macOS notification when the runner records `waiting` (with the wait
deadline and `emu task send NAME`), `imported`, `refused` (naming `emu import --task NAME`) or `ended`, and when a
`send --base` could not reset the workspace (the text was not delivered; the task stays imported).

- The title is `emu task NAME`, and the text starts with the repo directory's name. The rest is emu's own words: no
  handoff note, question, branch name, output or error text.
- Only you turn it on; no caller of `start` or `send`, a lead agent included, can. A lead's tasks notify like others.
- `quiet` hours do not apply.

Some stops send nothing, or you may not see them:

- A cancelled task, a dead runner and a waiting task passing its cap record nothing.
- A failed notification goes to the runner's log and changes nothing.
- macOS may hide it without emu knowing. It comes from `osascript` (Script Editor), which needs notifications allowed in
  System Settings, and a runner whose `emu lead` or `emu host serve` started outside your desktop session (over SSH) has
  no desktop.
- Linux has none: `emu policy show` marks the key unsupported, and the runner's log records each failure.

## Machine cap, disk and cleanup

### Machine cap

The global policy key `machine_cap` (1 to 16, default 2) limits how many task runners and schedule ticks run at once,
over every repo. It counts no interactive session and no VM.

- A start beyond it is refused with `error: the machine cap of N is reached (<holders>); not started` and a `try:` line,
  or queued with `--wait` ([Queue](#queue)).
- A tick skips. A send is refused.
- The cap never refuses an interactive `emu run`.

Slots are locked files under `$EMU_HOST_STATE/machine/slots/`, held by the runner or tick, so a crash frees its slot.

### Admission

On the VM routes a task's or tick's session also needs a VM. So a start, a send and a tick take three things in one
step, or nothing:

- a slot of the machine cap;
- a VM slot of the session's route;
- the VM's memory under `vm_mem` ([Slots and the memory cap](linux-vm-route.md#slots-and-the-memory-cap)).

The same step refuses a VM while the host's [memory pressure](linux-vm-route.md#memory-pressure) is critical. A refusal
names the limit and its holders. A tick skips on any of them.

- The session runs in the VM slot taken for it and gives it up when it ends. The machine slot is held until the import
  is done.
- The import's verify run takes a VM slot of its own then. Without one it is reported as not run.
- A session that `task_verify_retries` starts takes a new VM slot without waiting. Without one the task ends.
- On a Linux host sessions run in containers. There a start takes the machine slot and the session's memory under the
  [container memory budget](resource-limits.md#memory-budget).

### Disk

There is no per-task disk limit. The global floor (`--min-free`, policy `min_free`) still ends a session when its disk
drops below it. All container sessions share Docker's disk, so one task filling it ends every session, interactive ones
included. A start is refused unless the disk also has [room for the live sessions](resource-limits.md#enforcement).

### Cleanup

Task cleanup keeps a task whose runner is running or queued, as it keeps one in use.
