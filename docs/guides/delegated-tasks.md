# Delegated tasks

`emu task` runs a session on behalf of a lead agent (Claude Code, Codex, omp). It returns at once, the session runs
on without its caller, and a clean end imports itself, as a schedule tick does. The design is
[docs/design/host-tasks.md](../design/host-tasks.md) (sections 4.4, 4.5, 4.6, 4.7, 5.1 to 5.5 and 6.1).
Before a repo's first task, go through [Running tasks for a repo](../reference/host-agents.md#running-tasks-for-a-repo).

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
emu land --task fix-login --branch fix-login ~/src/app   # after your confirmation: see Landing a commit
emu land ~/src/app                                      # every finished task's ready branches, as one series
```

## Starting a task

- **Linked worktrees:** a task belongs to the repository, and is recorded under its main checkout. Every
  command that names a task by its repo (`emu task`, the `--task` of `emu import`, `emu review`, `emu verify` and
  `emu land`, and the control surface) reaches the main checkout's tasks when run in a linked worktree, or given a
  path inside one. The worktree is matched as the policy's worktree match does (see [Policy file](../reference/policy-file.md)):
  a directory whose `.git` file names a repo that does not list it keeps its own tasks.
  - A worktree with a `[repo]` table of its own keeps its own tasks too, under that table: a task always runs on the
    table that applies where it was started, and its import, verify and landing read the same one.
  - `repo` in the `--json` objects, and the repo the next steps name, is the main checkout. So is the checked-out
    branch `emu task conflicts` merges against.
  - `emu land --task` run in a worktree lands into the worktree's checked-out branch, as `emu land` always lands
    into the work tree it runs in. So does `emu land` with no `--branch`, which takes the main checkout's tasks.
  - `emu task start` run in a worktree seeds the task from the worktree's branch unless `--base` names another, and
    says `note: <worktree> is a linked worktree; task NAME is recorded under its main checkout <main> and starts from
    branch BRANCH`. A detached worktree must name `--base`.
  - A quarantined worktree starts no task and sends no text (`emu task start`, `emu task send`, `task_start`,
    `task_send`), as a quarantined main checkout does; its other task commands still work.
  - The worktree keeps its own workspace, slug and session record for `emu run`; only tasks are the main checkout's.
- **start:** `emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]` opens task
  NAME's workspace: its own slug, clone and empty HOME, with nothing in the host repo (see
  [Workspaces](../reference/workspaces.md)). Its first session seeds the workspace from BRANCH (default: the branch HEAD is on in the
  work tree the command runs in).
  - The seed also holds the repo's trunk as `refs/remotes/origin/<trunk>`, with no remote and no local branch of it:
    the policy `base`, else the branch `origin/HEAD` names when the host repo has a local branch of that
    name, at the host commit it names when the first session starts. A task started on an older branch can `git
    rebase origin/<trunk>` onto the host's trunk. The branch the main checkout has checked out never stands in: with
    neither, the seed holds BRANCH alone. A trunk from `origin/HEAD` that is gone by the seed refuses the session with
    `origin/HEAD: REPO has no branch "NAME"`. Later sessions keep the trunk the first one seeded; a newer trunk needs
    a new task.
  - It takes a slot of the machine cap, starts the task's runner, prints `task NAME: running` and returns in well
    under two seconds.
  - On a full machine cap it is refused, or with `--wait` queued (see **Queue** below).
  - If the repo already has a task of that name, it prints that task's state (`queued`, `running`, `ended`, `imported`,
    `refused`) and starts nothing, even on a full machine. A second line says `task NAME already exists (STATE): no new session was started and the prompt was not used`,
    and, for a task that ended or was refused, that a new attempt needs another name. For an `ended` task that `send`
    takes it says so instead: one whose resumed session never started (`send it the text again instead`),
    one whose session ran and exited non-zero (`its session exited N: send it text to continue ...`) and a cancelled one
    (`it was cancelled: send it text to continue ...`). A lead agent is told that only the owner continues a task
    the owner cancelled.
  - The exception is a task whose session never started for a reason of emu's or the machine's: the proxy did
    not come up, docker refused the container (exit 125 or 127), its runner could not start or died while queued,
    a start or send was interrupted before its runner was recorded (a minute later the task reads `ended`), or
    an error of emu's came before the session. Its record has `start_failed`, and its `detail` starts
    `the session did not start`. A start of its name starts it again on the same workspace and base branch, with the
    new prompt, tool and model, after the line `task NAME: its last start's session never started; starting it again under its name`.
    It takes a slot as a new start does (refused on a full machine, queued with `--wait`); `--base` with another
    branch is refused. A cancelled task, and one whose session ran, still need another name for a new start, though
    `send` may continue them; a task never offers both a start and a send.
  - NAME is 1 to 32 lowercase letters, digits and single hyphens.
  - If the repo's own workspace was seeded from a different repository (a new clone at the path, or history rewritten
    since; see [Workspace identity](../reference/workspaces.md#workspace-identity)), a new task is refused, though it would get a workspace of
    its own: that workspace's record blocks every task of the repo. The refusal names `emu rm <slug>` of the old
    workspace, which removes it and its tasks, and `emu rm --archive DIR <slug>`, which saves their commits as bundles
    in DIR first; start the task again after it.
- **Tool and model:** the repo-only policy key `task_tools` lists the tools a task may run and, for each, its allowed
  models. The owner writes it; nothing a session writes reaches it.
  - Form: `[repo."/abs/path".task_tools]` with `claude = ["opus", "sonnet"]` and `codex = ["gpt-5.2"]`, and
    `omp = []` for a tool on its default model only. Or inline, `task_tools = { claude = ["opus"] }`, among the
    repo's keys; the sub-table goes after them.
  - `emu task start --tool TOOL --model MODEL` (and the control surface's `task_start` with `tool` and `model`) must
    name a listed tool and a model listed for it. Either may be given alone: the tool defaults to the policy tool,
    the model to the tool's own default.
  - An unlisted choice, or any choice when the repo has no `task_tools`, is refused with `error:` and `try:` lines
    and starts nothing. The error names the owner's step and the exact line to write, keeping what is already listed
    (`task_tools = { codex = [], omp = ["haiku"] }`), and says whether it replaces the existing key. emu writes
    nothing; the owner edits `policy.toml`.
  - Define `task_tools` once, in one form. An inline key plus a `[repo."/abs/path".task_tools]` sub-table is a
    duplicate key, and the whole policy stops loading. To change the list, replace the existing key or table with the
    printed line.
  - The model reaches the tool as one argument after its own flag (claude `--model`, codex `--model`, omp
    `--model`), never through a shell string. It must be a short identifier: at most 64 letters, digits and
    `. _ - / :`, starting with a letter or digit. gemini takes no model.
  - The start's record line carries the `model`, and the task keeps it in its record. A later `send` resumes on it
    while it is still listed.
  - Without `--tool` and `--model` the task runs the policy tool on its default model, with or without a list.
- **Issues:** `--issue N` (repeatable; the control surface's `task_start` takes `issues`, numbers separated by commas
  or spaces) names issues of the repo's policy `issues_repo`, which is the only tracker a task can read. Every session
  of the task finds each as `$EMU_CONTEXT/issue-N.md` and `issue-N.json`, marked as untrusted input as for
  `emu run --issue` (see [Issues in the session](../reference/github-outbox.md#issues-in-the-session)). A start
  hands the lead agent only the numbers; its `issue_read` shows it an issue whose every part an owner, member or
  collaborator wrote, and refuses any other ([the control surface](../reference/host-agents.md#the-task-control-surface-emu-host-serve)).
  - At most 20 issues, each once, each a positive number. No `--pr`, `--issues` or repo argument.
  - `start` refuses at once, creating nothing, when the repo's policy has no `issues_repo`, or when the task runs on
    `--net dev` (`task_net = "dev"`) and the tracker is public or its visibility cannot be read, unless the repo's
    policy sets `allow_public_tracker`, or unless every issue and comment is by an owner, member or collaborator
    , which `start` reads from `gh` to decide. A comment by anyone else refuses the start, naming the comment's
    number and its author's association, never its text. On `--net llm`, the default, nothing is checked.
  - The host's `gh` fetches the issues when each session starts, so a queued task, and the resumed session of every
    `send`, read them as they are then. The task's record keeps the numbers, never the text, and `emu log` shows
    `--issue N` on the start. A `send` checks the rule again before it resumes. An issue `gh` cannot fetch ends the
    task as a session that did not start, with `gh`'s error in its detail; `start` again retries it.
- **Nothing else a caller can widen:** `start` takes only `--prompt`, `--base`, `--issue`, and `--tool` and `--model`,
  which must come from the owner's `task_tools` (see above). No `--include`, `--publish`, `--fresh` or `--force-linux`.
  - The session runs the repo's policy `tool` (claude, codex, gemini or omp; no tool, or `shell`, is refused) once,
    without a terminal, on the prompt: `claude -p ... --output-format stream-json --verbose`, `codex exec --json`,
    `gemini -p`, `omp -p --mode json`. The structured output carries the conversation id a later `send` resumes, in
    its first event, and emu records it then, while the session still runs.
  - It runs in the tool's no-prompt mode (what `--yolo` maps to) unless the repo's policy sets
    `task_yolo = false`. The key defaults to true and no caller can set it. With `task_yolo = false` the
    tool's own settings decide what it does without asking, such as a settings file `home_seed` copies in.
  - It runs on `--net llm`, whatever the repo's `net` key says, unless the repo's policy sets `task_net = "dev"`.
  - It uses the repo's caps (`mem`, `cpus`, `timeout`, `min_free`). `idle_timeout` defaults to 20m, as in a tick,
    but stays off for claude.
  - It stages GitHub text only for the issues `start` named (above). Since a task has no terminal,
    `emu run`'s own public-tracker check refuses that text outside `--net llm` unless the repo's policy sets
    `allow_public_tracker` or an owner, member or collaborator wrote every issue and comment; `start` and `send`
    apply it before anything runs, and each session applies it again when it starts, so a comment a stranger added in
    between ends the task as one whose session did not start.
  - A lead agent with a shell can still run `emu run` itself with any flag (design section 1.2).
- **Prompt:** at most 64 KiB of UTF-8 with no NUL, not starting with `-` (a tool would read it as a flag).
  - It is scanned with gitleaks as outbox drafts are. A finding, or a scan that fails, refuses the start and
    names the rule and line, never the value. Without gitleaks a note says the scan was skipped.
  - It reaches the tool as one argument, visible in the process list as every argument is.
- **Uncommitted changes:** `start` prints `note: <repo> has uncommitted changes; task NAME starts from branch BRANCH as
  committed and does not see them` when the host tree differs from HEAD.
- **Runner:** the runner is emu itself (`emu --no-input task runner ...`, hidden). It starts in its own session like
  the session watcher, so it outlives the caller, its terminal and its process group. It:
  - holds the machine slot `start` handed it, or for a queued task the slot it waits for;
  - records itself in the task's record `$EMU_STATE/tasks/<repo slug>/<name>.json` (0600, written by emu only:
    state, detail, the runner's pid);
  - runs the session, and logs it with the session's output (text the session wrote) to
    `~/Library/Logs/emu-task-<task workspace>.log`. As in a [schedule's log](scheduled-runs.md), what the session and
    the import print is sanitized, prefixed `  | ` and capped at 4 MiB a runner, so a long session can push the import
    report out of the log (`emu task result` still has it). A log above 64 MiB is moved to `<log>.1` before the next
    runner writes to it. `emu task forget` removes both; `emu rm` keeps them.
- **Queue:** `emu task start --wait` (the control surface's `task_start` with `wait` `"true"`) queues a start that
  finds the machine cap full, instead of refusing it.
  - It records the task `queued`, starts the task's runner holding no slot, prints `task NAME: queued` and a line
    naming the cap's holders and the `emu task cancel` that takes it off the queue, and returns in well under two
    seconds. A start with a free slot runs as without `--wait`.
  - The runner looks for a free slot every 2 to 3 seconds and takes one the way every start and tick does, so the
    cap is never passed. It reads `machine_cap` again at each look, so raising it starts queued tasks. Once it holds
    a slot, the task is `running` and goes on as any task.
  - A queued task holds no slot, so it counts against nothing. Queued tasks start in no set order, and a start or
    tick without `--wait` can take a slot that frees first.
  - A queued task has no time limit. It survives its caller, but not a reboot or a killed runner: a queued task whose
    runner is gone reads as `ended` (`detail`: `the task's runner exited while it was queued for a machine slot`).
  - Its session starts from BRANCH as committed when the session starts, not when it was queued.
  - `emu task send` is never queued: a send on a full cap is refused.

## Ending, cancelling and forgetting a task

- **End:** how a session ends decides the task's state.
  - Exit 0: the session is imported as `emu import --task NAME` would, with no override (rule R8). The task is
    `imported`, its branches under `refs/agent/<task workspace>/`.
  - A refused import leaves the task `refused`, with the refusal in the record and the log naming
    `emu import --task NAME REPO`, until that import succeeds. At a terminal the owner may add `--accept-risky`.
  - Nonzero exit: the task is `ended` with nothing imported. When emu or the backend stopped the session, `detail`
    names why and the limit that applied, for example
    `the session exited 137 (oom: the memory cap of 6g (mem)); nothing imported`, and `end_reason` says it in one
    word (see **status**).
  - When the tool exited non-zero by itself and its output ended on the model provider's error, `cause` says which
    (`rate-limit` or `provider-error`) and `retry_at` when the output said the provider takes requests again, and
    `detail` says it in words, for example `the session exited 1 (rate-limit: the model provider refused requests for
    its rate or usage limit, retry after 2026-12-14T17:24:00Z); nothing imported` (see **status**).
  - A task whose session ran and exited non-zero can be continued with `send` on the
    same workspace and conversation, once the window has passed. Docker's 125 or 127 is not such an exit: the
    session never started, and the task is `start_failed` (see **start** and **send**).
  - A runner that dies without recording its end reads as `ended`.
  - Exit 0 after writing a `## Questions` section in the handoff note leaves the task `waiting` instead, with
    nothing imported yet (see **send** below).
- **cancel:** `emu task cancel NAME [repo]` marks the task cancelled and sends its runner SIGTERM, which ends the
  session as for a schedule's tick. It waits up to 90 seconds for the runner, then prints
  `task NAME: ended; its workspace is kept: emu import --task NAME REPO`.
  - Nothing is imported; the workspace and HOME stay.
  - `send` continues a cancelled task that has a conversation, on the same workspace, where its uncommitted work still
    is. Cancel, then send, is how to redirect a running task.
  - A lead agent can continue only what it cancelled itself. A task you cancel at a terminal stays stopped for it, also
    after your `emu import --task`, until you send to it yourself. A task cancelled before emu recorded who did it
    counts as cancelled by you.
  - A task that is not queued, running or waiting is left alone (`nothing to stop`). If the lead agent had cancelled it,
    your cancel still makes the stop yours: `...; the lead agent had cancelled it, and now only you can continue it`.
  - A runner already importing finishes its import, with its verify run cut short and reported as not run. A cancel
    that arrives before the import has its objects imports nothing.
  - A waiting task has no session or runner, so cancel ends it at once, keeping its workspace.
  - A queued task is ended (`detail`: `cancelled (emu task cancel) while queued for a machine slot; its session never
    started`) before its runner can take a slot, and its runner is stopped and waited for. It held no slot, so none
    frees, and nothing ran. Cancel prints `task NAME: ended; taken off the queue before its session started: nothing
    ran and no machine slot was held`. A runner that took its slot a moment before is cancelled as a running task.
- **forget:** `emu task forget NAME [repo]`, `emu task forget --names NAMES [repo]` and `emu task forget --landed
  [repo]` retire finished tasks, so they leave `emu task ls` and every conflict check.
  - Unfiled issue drafts and queued MCP calls go with the workspace, and do not stop the forget. `emu task result`
    reports both.
  - Each task goes as `emu rm` removes a task workspace (see [Removing workspaces](../reference/workspaces.md#removing-workspaces)): its clone
    and HOME on every backend, then its record, which frees the name, and its runner log. It must not be queued, running or waiting for
    an answer (`try: emu task cancel NAME REPO`), in use, or hold work `emu import` has not brought back
    (`try: emu import --task NAME REPO`).
  - When every branch of its work (not at a seed, not superseded) is `landed` or `pushed`, its imported refs under
    `refs/agent/<task workspace>/` go too, with the reviewed, published and verify records of them: `forgot task NAME
    (workspace SLUG): its workspace, record and imported refs (N branches)`. A ref is deleted only while it still names
    the commit the check read; one already gone counts as deleted, and one that moved keeps all of the task's refs.
    Otherwise they stay, as `emu rm` leaves them: `...; its imported refs under refs/agent/SLUG/ stay, as N branches
    of its work are not landed`.
  - `--landed` trusts the landed check, so a branch the check calls `landed` wrongly loses its refs with the task;
    see the branch `state` `landed` under [Listing workspaces](../reference/workspaces.md#listing-workspaces) for what the closing-reference
    form takes as a landing, and `emu task status NAME` to see each branch's state first.
  - The check runs twice: once to choose the tasks, and again once emu holds the repo's tasks lock and each chosen
    task's workspace lock, which keeps imports and sessions off them. Only the second answer counts: a task whose
    refs moved to work not landed in between is kept (`--landed`) or keeps its refs (named).
  - Named tasks (`NAME`, or `--names` as for `emu task ls`, repeatable) go together or not at all: a name the repo
    lacks, or one task in the way at either check, refuses the command, naming each, and nothing is forgotten.
  - `--landed` takes every task of the repo with at least one `landed` or `pushed` branch and no other branch of
    work, and prints `kept task NAME: <reason>` for each other task.
  - Once checked, the tasks go one at a time, each its refs first, then its workspace and record. A failure stops
    that task alone; the others still go, and the command exits 1 naming it. Refs that cannot be deleted keep the
    whole task (`cannot forget task NAME (workspace SLUG): ...; nothing of it was removed`). A workspace the backend
    cannot remove keeps the workspace and record, its refs of landed work already deleted (`cannot remove task NAME
    ...; its imported refs were deleted, ...`); `emu task forget NAME` finishes it (`--landed` keeps it, as it has
    no branch left).
  - Nothing is landed or pushed, and no host branch is touched.
  - Each forgotten task writes a `forget` line to the session record; `emu log` adds `refs deleted` when its refs
    went. No tool of the control surface runs it.

## Answering a waiting task

- **send:** `emu task send NAME --text TEXT [--base BRANCH] [repo]` answers a `waiting` task, follows up an
  `imported` one, or continues an `ended` one that was cancelled or whose session exited non-zero, such as one a
  provider's rate limit stopped (design sections 5.4 and 13). It delivers TEXT by resuming the tool's
  conversation, by the id the session printed, in a new session on the task's own workspace, where work the session
  left uncommitted still is.
  - Like `start`, it takes a slot of the machine cap (refused when full, never queued: send has no `--wait`), starts a runner
    (`emu task runner --resume`) and returns at once with `task NAME: running`.
  - The new session keeps the first one's options: the tool the first session ran (not the policy's current one),
    the repo's caps, `--net llm` unless `task_net`, and the no-prompt mode unless `task_yolo = false`.
  - The resume forms are `claude -p --resume ID TEXT --output-format stream-json --verbose`, `codex exec resume ID
    --json TEXT` and `omp -p --mode json -r ID -- TEXT`; the live per-tool check is tracked separately.
  - When the session exits 0 its work is imported again (the branch tip moves, so the branch state drops back to
    `imported`), or the task waits again if it asked more.
  - A send to a task whose `retry_at` has not come is accepted, with a line saying until when the provider's limit
    lasts: the time is read from the session's output, and the provider refuses a request that is still too early.
  - `--base BRANCH` continues an `imported` task from the host's version of its work, after the owner rebased or
    squash-merged it into BRANCH. Before the session starts, the runner syncs BRANCH into the workspace
    as `emu sync --branch BRANCH` does and resets the branch the clone has checked out (or its detached HEAD) to the
    commit BRANCH names then: on the container route at once, on the macOS VM route as the queued sync the session
    applies before the tool starts. Uncommitted changes to tracked files and untracked files that are not ignored
    are kept as one stash entry first (`git stash list` in the session; the next import brings it back as
    `emu-stash/<n>`), ignored files stay, and the old commits are no longer on the branch. The task's record keeps
    `reset_base` and `reset_seed` (the branch and the commit), the session record's `send` line `base`, and a branch
    still at `reset_seed` is listed as `unchanged` (see **Unchanged branches**). The resumed conversation still
    remembers the old history, so TEXT should say that the branch was reset. A reset that fails (the workspace in
    use, a sync error) leaves the task `imported`, `detail` saying the text was not delivered and why; on the macOS
    VM route a reset that fails in the guest fails the session's start instead.
- **What send refuses**, sending and recording nothing:
  - a task whose session still runs;
  - from the lead agent (`task_send`), a task the owner cancelled at a terminal (see **cancel**);
  - a task that `ended` otherwise (past the waiting cap, a runner that died without recording an end) or
    was `refused` (only the owner's `emu import --task` ends that pause), each with a `try:` line. A task whose first
    session never started has no conversation, and its `try:` is `emu task start NAME --prompt '<prompt>' REPO`. Three
    `ended` tasks are not refused, and one gate tells them apart: one whose resumed session never
    started (`start_failed`, with a conversation) is sent the text again, and one that was cancelled or whose session
    ran and exited non-zero is continued. A session docker never started (exit 125 or 127) is never taken for
    one that ran and failed;
  - a `gemini` task (its resume flags were never run for lack of a key, design section 13.3) and a `shell` task;
  - a task whose session printed no conversation id (it ended first, or the id was not a UUID);
  - text that is empty, over 64 KiB, not UTF-8, holds a NUL or starts with `-`;
  - a note in HOME that cannot be read to version it;
  - with `--base`, a branch the host repo lacks, and a task that is not `imported`: its workspace may hold work not
    imported yet, which the reset would leave behind. That covers a `waiting` task and the `ended` ones send takes:
    one that was cancelled or whose session exited non-zero imported nothing, and the refusal says so (`task NAME's
    session exited N, so nothing of it was imported`); one whose resumed session never started may have followed a waiting
    one. Send without `--base` continues them on their own work, and `allowed_actions` list `send` without `--base`.
    `--base` is checked after the task's state, tool and conversation id, so it never lets through a task send
    refuses. The `try:` line is the owner's `emu import --task NAME REPO`, after which the task is `imported`.

  The text is scanned with gitleaks as a start prompt is. A finding, or a scan that fails, refuses the send
  and names the rule and line, never the value. The scan does not stop source or other host data; what the sender
  may read decides that. The session record keeps the text's byte length and SHA-256, never the text. Like
  a start's prompt, it is visible in the process list as an argument.
- **Questions and waiting:** `emu-guide.md` tells the agent to ask instead of guessing. It finishes what it can,
  commits, writes `~/emu-handoff.md` with a section headed `## Questions` (a level 1 to 3 heading, with a line under
  it) and ends its turn.
  - The task is `waiting` when the session exits 0, its own note (not one an earlier session wrote) has that
    section, and the conversation can be resumed.
  - While waiting, its work is not imported yet. `allowed_actions` list `cancel` and `send`
    (`emu task send NAME --text '<text>' REPO`, the text a placeholder). `emu task result` shows the questions in
    the handoff note, fenced and marked as the agent's words.
  - A task that cannot be answered (gemini, no id) is imported at once.
  - **A waiting task holds nothing.** The session has exited, so no container, no key forwarder (and so no held
    provider key) and no machine slot stay behind. Each answer is a new session.
  - A session could still use the note to hold its task for an answer that never comes. So a `waiting` task reads
    as `ended` (`detail`: `no answer came within the waiting cap of 1h0m0s; the workspace is kept`) once it has
    waited longer than 1 hour, well under a session's 8 h default deadline. `send` then refuses, and
    `emu import --task NAME REPO` brings the work back. The cap is a constant of emu, not a policy key.

## Listing tasks and waiting on them

- **ls:** `emu task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]` lists every task of the repo, by name, from the records under
  `$EMU_STATE/tasks/<repo slug>/`. `--json` prints one object, `{"tasks": [...], "hidden": [...], "untrusted": true, "notes": [...]}`.
  Each entry is
  `{"name", "repo", "state", "detail", "tool", "model", "cause", "retry_at", "started_at", "updated_at", "deadline_at", "branches", "unchanged", "superseded", "landed", "verify", "flagged", "conflicts", "notes"}`.
  - `state`, `detail`, `tool`, `model`, `cause`, `retry_at` and the three times are the ones `emu task status` reports (see
    **status**), so a runner that died reads as `ended` here too.
  - `branches` counts the branches imported from the task's workspace that hold its work, `unchanged` those
    still at a commit the task was seeded with (see **Unchanged branches** below) and `superseded` those whose work
    another finished task's branch holds (see **Superseded branches**); all three are `null` when they could not be
    read (`notes` says why), and `superseded` also while the task is `queued` or `running`. `verify` takes the verify results of the counted branches together: `flagged` when
    any branch's tip is flagged, `passed` when every one passed, `not_run` otherwise, and `null` for a task with no
    such branch.
  - `landed` counts those of `branches` whose work the checked-out branch or its upstream holds (state `landed` or
    `pushed`, as `emu task forget --landed` counts them); `null` as `branches` is. A finished task whose `landed`
    equals its `branches`, at least one, is finished history. When any listed task is, the top-level `notes` says
    how many and names `emu task forget --landed REPO` as the owner's step that retires them.
  - `flagged` lists each counted branch whose tip is flagged: `{"branch", "commit", "verify_base", "verify_tail"}`.
    `verify_base` is the base's verify state (`failed`, `passed`, `timed_out`, `could_not_start` or `not_run`; see
    [The base commit](../reference/verify.md#verifying-imported-branches)), and `verify_tail` the last lines of the
    branch's output, at most 5, blank lines left out. It is `[]` for none and `null` when the branches could not be
    read. The base is shown, never counted: a branch whose base fails too stays flagged.
  - `conflicts` counts the conflicts `emu task conflicts` reports for the task's branches (see **conflicts**), `null`
    while the task is `queued` or `running`, when its branches could not be read and when none of their merges could
    be worked out.
    The top-level `notes` holds the check's notes that concern every task (a detached HEAD, another task's
    unreadable branches); an entry's `notes` holds those about its own branches.
  - `--state STATE` keeps the tasks in that state (`queued`, `running`, `waiting`, `ended`, `imported` or `refused`).
    It still leaves out the tasks the conflict check cannot place (below) unless `--all` is given too.
  - `--names NAMES` keeps the tasks named, separated by commas or spaces; it may be given more than once. A name the
    repo lacks refuses the command (exit 1) before it prints anything.
  - `--wait DUR` waits first; see **Waiting on tasks from a shell** below.
  - Left out: a finished task whose last state (`updated_at`, else its start) is more than 14 days old
    and whose work the conflict check cannot place on the checked-out branch: a branch of it conflicts with that
    branch, or its conflicts are `null`. `hidden` names them, and the text form ends with
    `hidden: N tasks (NAME, ...) finished over 14 days ago with work the conflict check cannot place on the checked-out branch; ...`.
    `--all` lists them, and so does `--names` for the tasks it names. A task whose branches all landed, or merge
    cleanly with the checked-out branch, is never left out, and a task left out still takes part in the conflict check
    of the others. `task_list` lists every task, with `hidden` empty.
  - `detail` is session text, so the object is marked `"untrusted": true`. Without `--json` each task is one line,
    and the details follow between `BEGIN`/`END SESSION-AUTHORED` lines when stdout is not a terminal. A task with a
    cause reads `task NAME: ended (rate limited, retry after 2026-12-14T17:24:00Z), started ...` (`provider error`
    for the other cause; no time when none is known). A task whose session never started has no cause, and its
    `detail` starts `the session did not start`. A task with unchanged branches has `, N unchanged` on its
    line, one with superseded branches `, N superseded`, and one with conflicts `, N conflicts`. A flagged task's line
    names the base its flagged branches share, `verify flagged (base fails too)` or `verify flagged (base passed)`,
    and each flagged branch follows among the session's text as
    `task NAME branch BRANCH at <sha12>: verify flagged (base ...)` with its last output lines under it.
- **Waiting on tasks from a shell:** `--wait DUR` (`90m`, `8h`, `30s` or a number of seconds, more than 0) makes
  `emu task ls` the wait `task_list` carries on the control surface, for an orchestrator with a shell.
  - It blocks until one of the tasks `--names` selects (every task of the repo without it) that was `queued` or
    `running` when the command began is neither, or `DUR` is up. `--state` filters only what is listed, not what is
    watched. A record removed during the wait counts as finished.
  - It then prints the list as `emu task ls` does. `--json` adds `finished`, the names of the tasks that finished
    (task_list's object); without `--json` a last line says `finished: NAME, ...`, `the wait ran out after DUR: no task
    finished` or `nothing to wait for: no selected task is queued or running`.
  - The exit status says which: 0 when a task finished, 3 when the wait ran out, 4 at once when no selected task was
    queued or running. A refusal is still 1 and a usage error 2.
  - There is no cap beyond `DUR`: the command holds no connection and no slot, only its own process. emu reads the
    repo's task records every 250 ms while it waits and the branches once, for the answer.
  - A loop that blocks on several tasks without polling, until none of them is left queued or running:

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
  - Tasks have no ordering: a task that needs another's work starts, from the host branch, only
    after the owner has landed that work. No task is seeded from another task's imported branch before it is landed.

## Imported branches and conflicts

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, in a repo with no finished task:

```text
$ emu task conflicts
checked 0 branches of finished tasks against the checked-out branch main (9a3314496f6d) and each other
no conflicts
```

- **Unchanged branches:** a task's import brings back every branch of its workspace, so the branch the task started
  from comes back too, and so does the trunk when the session made a branch of it, though the task wrote nothing on
  them. The first session records the commits its workspace is seeded with in the task's record: `seed`,
  the commit the task's base branch named, and `trunk_seed`, the commit the task's trunk named (see **start**: the
  policy `base`, else the repo's default trunk; none when there is none). A send with `--base` adds `reset_seed`, the
  commit it reset the workspace to. A branch whose tip is one of them holds none of the task's work, whatever
  its name.
  - `emu task ls`, `status` and `result` leave such a branch out of `branches`, out of the verify result and out of
    the land steps, and list it in `unchanged`, `{"branch", "commit"}` (`ls` counts them). Without `--json` they are
    one line, `unchanged since the task's seed (none of its work): B at COMMIT, ...`, among the branches between the
    `BEGIN`/`END SESSION-AUTHORED` lines.
  - `task_review` moves such a branch to `unchanged` too, and refuses it as `branch`; `task_land_request` refuses
    it, and `emu land` with no `--branch` leaves it out. `emu import`, `emu review --task` and `emu land --task` still
    see it: the import writes every branch's ref, as for any workspace.
  - A task started before emu recorded its seeds has none, and every branch it brought back counts as its work.
- **Superseded branches:** a branch of a finished task whose work another finished task's branch holds as other
  commits: rebased or cherry-picked copies of each of its commits, or one commit that squashes them. Both
  are measured against the checked-out branch: the patch ids (`git patch-id --stable` of a diff with no context lines,
  renames and the host's diff drivers off) of each branch's commits that the checked-out branch does not reach, and of
  the branch's whole change since its merge base with it. A patch id has no line numbers, so the change must also be
  at the same place: merging the branch into the commit that holds the copy changes nothing there or conflicts (git
  2.40 or later; an older git counts no copy). A branch with a merge of its own change among those commits
  (one that differs from each of its parents: a conflict resolved, the trunk merged in) is held only by a squash of
  its whole change, never by copies of its other commits. The landed state's patch-id rule is the same. The patches
  are kept in `$EMU_STATE/patches/<repo slug>.json`, keyed by the checked-out tip and the branch tip; `emu rm` of the
  repo deletes the file.
  The conflict check also keeps, in `$EMU_STATE/pushed-landed/<repo slug>.json`, its answer to whether the checked-out
  branch holds a pushed branch's work under the patch-id and closing-reference rules, keyed by the two tips and the
  name the closing rule matched by, so a second listing with no ref change runs no git process for them (#248);
  `emu rm` of the repo deletes that file too. Each listing reads the repo's imported refs and checked-out tips once
  for all its tasks, so the git processes it runs do not grow with landed branches.
  - A branch the other branch's tip reaches is not superseded by it: that branch is stacked on it, with the same
    commits. Of two branches that hold each other's work, the one of the task whose state emu recorded last
    (`updated_at`, then the later name) supersedes the other.
  - `emu task ls`, `status` and `result` leave such a branch out of `branches`, the verify result and the land steps,
    and list it in `superseded`: `{"host", "task", "branch", "commit", "by"}`, `by` the branch that holds its work in
    the same form (`ls` counts them). Without `--json` each is a line, `superseded (another task's branch holds its
    work): B at COMMIT, held by task T branch B2 at COMMIT2`, between the `BEGIN`/`END SESSION-AUTHORED` lines.
    `superseded` is `null` while the task is `queued` or `running`.
  - Nothing is checked with HEAD not on a branch. A branch whose patch ids git could not work out is a note, and
    neither superseded nor superseding. `emu import`, `review`, `land --task`, `task_review` and
    `task_land_request` are unchanged; `emu land` with no `--branch` leaves a superseded branch out.
- **conflicts:** `emu task conflicts [--json] [repo]` says which tasks' branches would conflict when landed, before
  the owner lands any. It takes each branch imported from a task that is neither `queued` nor `running`
  and merges it with `git merge-tree` against the checked-out branch (what `emu land` lands into) and against each
  other such branch, with the host's filters and merge drivers off, as `emu land` works a merge out.
  - Left out: a `landed` branch, which the checked-out branch holds (rebased or squashed copies count, and so does a
    squash of a version rebased on the host that closes the branch's issue, see the branch states); a `pushed` one
    (in the upstream) whose merge against the checked-out branch shows that branch holds it too; a branch still at
    the commit its task was seeded from; and a superseded branch (see **Superseded branches**).
  - The seeds are the commits the task's base branch and its trunk named when its first session
    started (see **Unchanged branches**). Without them a task stacked on another task's branch would report that
    branch's conflicts as its own. A task started before emu recorded its seeds has none, and its unchanged base
    branch is checked like its work.
  - It is read-only: no session runs, and no ref, index or work tree is written. `git merge-tree` adds the merged
    trees to the object store, as `emu land`'s check does.
  - `--json` prints one object, `{"repo", "host", "branches", "seeds", "superseded", "conflicts", "untrusted": true, "notes"}`.
    `host` and each entry of `branches` and `seeds` are `{"host", "task", "branch", "commit"}`: `host` is the
    checked-out branch (`"host": true`, `"task": ""`), `null` when HEAD is not on a branch with a commit, and then no
    branch is merged against it. `branches` lists every branch checked, `seeds` those left out at one of their task's
    seed commits; `superseded` those another task's branch holds, each with `by`. Without `--json` the seeds and the
    superseded branches are listed between `BEGIN`/`END SESSION-AUTHORED` lines too.
  - Each conflict is `{"a", "b", "paths", "path_count"}`: two sides as above, `b` being the checked-out branch when
    one side is, at most 20 conflicting paths and how many there are.
  - A merge that cannot be worked out (branches with no common history, which `emu land` refuses too) is a line in
    `notes`, not a conflict, and the other pairs are still checked. A task none of whose merges could be worked out
    has its count (`emu task ls`) and list (`emu task result`) `null`.
  - Pairs are checked two at a time: a branch that merges cleanly with each other one can still conflict when it
    lands after them, and `emu land` works every merge out again.
  - Branch names and paths are session text, so the object is marked `"untrusted": true`, and without `--json` the
    conflict lines are printed between `BEGIN`/`END SESSION-AUTHORED` lines when stdout is not a terminal. The
    command exits 0 whether or not it finds a conflict.
  - A call runs one merge per branch and one per pair of branches; `emu task result` runs only the merges of its own
    task's branches. Each answer, a failure git reported included, is kept in `$EMU_STATE/conflicts/<repo slug>.json`,
    keyed by the pair of commits, so a later call merges only new pairs. A full check keeps only the pairs it asked
    about; `emu task result` keeps the others too. `emu rm` of the repo deletes the file.

## Status, result and the handoff note

- **status:** `emu task status [--json] NAME [repo]` says where the task stands. `--json` prints one object:
  `{"name", "repo", "state", "detail", "tool", "model", "exit_status", "end_reason", "cause", "retry_at", "started_at", "updated_at", "deadline_at", "activity", "branches", "unchanged", "superseded", "allowed_actions", "untrusted", "notes"}`.
  - `state` is one of `queued` (a start with `--wait` waiting for a slot, see **Queue**), `running`, `waiting` (a
    session that ended its turn to ask a question, see **Questions and waiting**), `ended`, `imported` or `refused`.
    A task whose runner died, that was opened and never started, or that waited past the cap, reads as `ended`.
  - `tool` is the agent tool the task's sessions run and `model` the model it was started on, as emu recorded them
    (not session text): `tool` is `null` before the first session starts, `model` when the tool's default runs. `emu task
    send` resumes the same tool and model.
  - `exit_status` is the tool's exit status once its session ran, `null` while it runs and for a session that
    never started, but docker's own 125 or 127 when docker never started the container.
  - `end_reason` is why emu or the backend ended the session, with the same strings `emu log` shows: `deadline`
    (`--timeout`), `idle-timeout` (the tool wrote nothing for `idle_timeout`), `disk-floor` (free space fell below
    `min_free`), `oom` (the memory cap), `signal` (emu was told to stop), `egress-lost` and `vm-exited` (macOS VM
    route). It is `null` when the tool exited on its own, the task was cancelled or its session never ran.
  - `cause` is the model provider's error a session that exited non-zero by itself ended on, as the tool's structured
    output reported it: `rate-limit` (the provider's rate or usage limit, HTTP 429) or `provider-error` (it
    failed or was overloaded: 500, 502, 503, 504, 529). `retry_at` is when that output said the provider takes
    requests again (RFC 3339 in UTC; omp's requested wait, claude's usage-limit reset, a provider's `try again in`).
    Both are `null` otherwise (a session that never started has none), and `cause` is `null` when `end_reason` is
    set. emu reads them from claude's result, codex's `turn.failed` and `error` events and omp's `auto_retry_end` and
    `message_end` events: the last error wins, and an event showing the session went on past it clears it. They are
    read from text the session printed, so a session can forge them; they decide no action. The text form prints
    `cause: rate limited, retry after ...`.
  - `detail` names the limit that applied (`oom: the memory cap of 6g (mem)`, or
    `the default memory cap of 6g (mem)` when `mem` is unset; `idle-timeout: ... 20m`), so a caller can tell a job
    too big for `mem` from a tool that hung. For a session that never started it starts `the session did not start`
    and says why. `detail` is the runner's record, which can quote an import refusal and so a path or branch
    name the session wrote: it is sanitized and the object is marked `"untrusted": true`.
  - `started_at` is when emu opened the task. `updated_at` is when emu last recorded a change of its state (`null`
    for a task never started). `deadline_at` is when the running session's `--timeout` ends it (`null` unless the
    task is running and its session has started). All are RFC 3339 in UTC.
  - `activity` is what the agent did last while the task is `running`, `null` in any other state:
    `{"events": [{"at", "kind", "tool", "text", "truncated"}], "untrusted": true}`, oldest first. `events` is empty
    until the session's first message or tool call, and stays empty for gemini, whose output emu does not read.
    - `kind` is `message` (`text` is what the agent wrote) or `tool` (`tool` names the tool it called and `text` holds
      the call's arguments). A call's output, the agent's thinking and the prompt are never in it. `at` is when emu
      read the event.
    - It holds the latest 20 events, each `text` at most 500 bytes and each `tool` 64. `truncated` says a `text` was
      cut. An event printed as one line of over 4 MiB is left out.
    - It is session text, sanitized as the handoff note is, with line breaks shown as `\n`. It decides no action: an
      event can say anything, true or not. Without `--json` it is the `TASK ACTIVITY` block.
    - The runner writes it to `$EMU_STATE/activity/<task workspace>.json` (mode 600) at most twice a second, and
      deletes the file when the session ends. `emu task result` and `emu task ls` do not carry it.
  - `branches` is the `emu ls --json` list
    (`{"branch", "commit", "state", "verify", "verify_state", "allowed_actions", "untrusted"}`): where each branch
    imported from the task's workspace stands, computed from refs and emu's own records. A branch still at a commit
    the task was seeded with is in `unchanged` instead (see **Unchanged branches**), and one whose work another
    finished task's branch holds in `superseded` (see **Superseded branches**). To know that, status reads the
    branches of the repo's other finished tasks too.
  - `notes` says in emu's words what could not be read.

  `allowed_actions` are the next valid steps, from the recorded state alone. An action marked
  `"owner_step": true` is one no tool runs, so the lead agent shows it to the owner; actions a tool takes lack the
  field.
  - `cancel` while the task is queued, runs or waits.
  - `send` exactly when `emu task send` would take the task: while it waits, once it is `imported`, and for the `ended`
    ones below, when it has a conversation id to resume. `task_status` and `task_result` answer for the lead agent, so
    they do not list it for a task the owner cancelled at a terminal; `emu task status` does.
  - `emu import --task NAME REPO` once it is `ended` or `refused` (marked `"owner_step": true`).
  - Before that import, for an `ended` task one gate lets start or send take, one of them, never
    both: `start` (`emu task start NAME --prompt '<prompt>' REPO`, the prompt a placeholder) when its first session
    never started, so it has no conversation yet; `send` when its resumed session never started, when it was cancelled,
    or when its session ran and exited non-zero.
  - Each branch lists `emu review --task NAME --branch BRANCH REPO` while it is `imported`. The `task_review` tool
    runs it, so it is not marked.
  - Each branch lists `emu land --task NAME --branch BRANCH REPO` while it is `imported`, `reviewed` or `published`
    and its verify result does not flag the tip. It is marked `"owner_step": true`, as is a listed `emu import` or
    `emu verify` of a branch: `task_land_request` only asks the owner to land.
  - When the repo's policy sets `push_remote` and `push_repo`, that step is `emu land --push --task NAME --branch
    BRANCH REPO` instead, in `task status`, `task result`, `task list` and `emu review`. Set both for a repo whose
    `main` is protected on the remote (pull request, required checks): `emu land` merges into the local `main`, and the
    push of that is rejected, while `--push` pushes `emu/NAME/<sha12>` and leaves the host tree alone. Without them the
    step is unchanged.
  - No override is ever listed (`--accept-risky` stays a person's step), and no verify run, which has no `--task`
    yet.
- **result:** `emu task result [--json] NAME [repo]` returns what a subagent returns. Its `--json` object is the
  status's, with five differences:
  - `guest_oom` is, for a Linux VM session whose guest kernel killed processes for memory, the fact read from the
    session's console at its end (`the guest kernel killed 1 process for memory (oxlint)`), `null` otherwise; the text
    form prints it as `guest memory: ...`. macOS guests have no such console, so it is `null` for them. It is set in the same write as the `ended` state, so a
    poll never sees one without the other. It is parsed from console output the guest writes, so the guest can spoof
    it: treat it as a hint, not proof.
  - `branches` holds the objects `emu review --json` prints for each branch imported from the task's workspace but
    those in `unchanged` and `superseded` (commits, `blocking`, `accepted`, `review`, `hidden`, `large_files` and `secrets` flag lists, `verify`, `state`,
    `verify_result`, and for a flagged tip `verify_base` and `verify_tail` as in **ls**). The text form's branch line
    reads `branch feat at <sha12>: imported, verify flagged (base passed)`, with the output's last lines under it.
  - `"conflicts"` lists the conflicts of `emu task conflicts --json` that involve one of the task's branches, `[]`
    for none, and `null` while the task is `queued` or `running`, when its branches could not be read and when none
    of their merges could be worked out (`notes` says why). Only the merges of the task's own branches run.
  - `"outbox_drafts"` counts the drafts the agent left in its outbox, `null` when they could not be read. When it
    is above 0, `allowed_actions` lists `outbox`: `emu outbox --task NAME REPO`, marked `"owner_step": true`,
    which lists the task's drafts; `--show` and `--file` work on them as on a repo's outbox (see
    [A task's drafts](../reference/github-outbox.md#a-tasks-drafts-emu-outbox---task)). Text output prints it as a `next (outbox, ...)` line.
  - `"mcp_queued"` counts the MCP write calls the task's sessions queued, `null` when they could not be read. When it
    is above 0, `allowed_actions` ends with `mcp_queue`: `emu mcp queue --task NAME REPO`, marked `"owner_step": true`
    (see [Remote servers through the MCP gateway](../reference/mcp-servers.md#remote-servers-through-the-mcp-gateway)).
  - `"handoff"` is `{"text", "truncated", "untrusted": true}`, or `null` when the agent wrote no note.

  Without `--json` it prints the same as text, with the session's text between `BEGIN`/`END SESSION-AUTHORED`
  lines when stdout is not a terminal.
- **The handoff note:** `emu-guide.md` tells the agent to write one file, `~/emu-handoff.md`, saying what it
  finished and where, which step needs the host and why, and what it needs decided.
  - Location: `/home/agent/emu-handoff.md` in the HOME volume; `emu-handoff.md` in the agent's home on the macOS VM
    route, read from the store's `home.tar`. It sits beside `~/emu-outbox/`, outside the workspace, and is never
    exported.
  - emu reads it as it reads the outbox: through a helper container with no network and the HOME volume read-only,
    or from `home.tar` as tar data, following no symlink. It sanitizes it as other session text: control characters
    dropped, invisible ones shown as `<U+XXXX>`.
  - A note over 16 KiB is cut there on a character boundary, with `"truncated": true` and a line saying so.
  - The note is only displayed. Nothing in it, nor any other field of the result, changes which actions emu lists
    or what it runs (design rule R5).
  - `~/emu-handoff.md` is emu's own name in HOME, so `home_seed` refuses it as a destination.
  - A note from an earlier session of the same workspace stays until the agent writes a new one. For a task
    resumed by `send`, emu versions it: it stores the note's SHA-256 on resuming. A note with that digest
    when the resumed session ends is the earlier session's, so it neither holds the task waiting nor appears in
    `result` (`notes` says it is withheld). A send that never ran a session withholds no note: `result` shows what
    it showed before that send. Nothing is written into HOME.
- **Session end:** at a terminal, `emu run` prints the note after its end-of-session lines and before it offers the
  import (`==> the agent's handoff note (its words, not emu's; ~/emu-handoff.md):`). With stdout piped it prints
  none of it; a program reads it with `emu task result`. A note that could not be read is reported as such, never
  shown as empty.

## Notifications

`emu task` returns at once, so nothing tells you when a task stops. The policy key `task_notify = true`, global or in a
`[repo]` table (which wins, either way), shows a macOS notification when the task's runner records:

- `waiting`: until what time it waits for an answer, naming `emu task send NAME`;
- `imported`;
- `refused`: naming `emu import --task NAME`;
- `ended`: without an import.

It also notifies when a `send --base` could not reset the workspace: the text sent was not delivered, and the task is
still imported.

- The title is `emu task NAME` and the text starts with the repo directory's name. The rest is emu's own words: no
  handoff note, question, branch name, output or error text reaches a notification.
- Only you turn it on. No caller of `emu task start` or `emu task send`, a lead agent included, can set it. A task a
  lead agent started notifies like any other.
- `quiet` hours do not apply to it.
- A task you cancelled does not notify. Nor does a runner that dies, or a waiting task that passes its cap: neither
  records anything.
- A notification that fails is written to the runner's log and changes nothing about the task.
- macOS may not show it, without emu learning of it: the notification comes from `osascript` (Script Editor), which
  needs notifications allowed in System Settings, and a runner whose `emu lead` or `emu host serve` was started
  outside your desktop session (over SSH) has no desktop to show it on.
- Linux has no notifications: `emu policy show` marks the key as unsupported there, and the runner's log says each one
  failed.

Design: D-561 ([DECISIONS.md](../../DECISIONS.md)).

## Machine cap, disk and cleanup

- **Machine cap:** the global policy key `machine_cap` (1 to 16, default 2) limits how much work runs at once. It
  counts task runners, schedule ticks and the macOS VM slots in use; a task's or tick's own VM counts once.
  - A start beyond the cap is refused at once with `error: the machine cap of N is reached (<holders>); the start is
    refused (emu task start --wait queues it instead)` and a `try:` line to start again later. With `--wait` it is
    queued instead (see **Queue**). A tick skips. A send is refused, never queued.
  - The cap never refuses an interactive `emu run`, but its macOS VM counts.
  - The slots are locked files under `$EMU_HOST_STATE/machine/slots/`, held by the runner or tick while it runs, so a
    crash frees its slot.
- **Disk:** there is no per-task disk limit. The global floor (`--min-free`, policy `min_free`) still ends a session
  when free space on its disk drops below it. Every container session shares Docker's disk, so one task that fills
  it ends every session, including the other tasks and any interactive one.
- **Cleanup:** task cleanup keeps a task whose runner is running or queued, as it keeps one in use.

Design: D-127, D-135 to D-152, D-154, D-168, D-190, D-192, D-193, D-220, D-231, D-240, D-260, D-280, D-281, D-300,
D-301, D-330, D-440 to D-442, D-520, D-524; issues #42, #53, #70, #71, #88, #98, #211, #273
([DECISIONS.md](../../DECISIONS.md)).
