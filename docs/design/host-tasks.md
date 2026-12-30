# Design: lead agents delegate work to emu tasks (#259)

This document describes how a coding agent on the host hands work to emu sessions, called tasks, and gets the work
back. Epic #259 built it; the design issue is #260.

Status: shipped. Each part, with the sections that describe it and the issue that built it:

- the task workspace: section 4.3 (#263);
- the detached start, the machine cap and cancel: sections 4.4, 4.6, 4.7, 5.1 and 5.5 (#264);
- the branch state: section 4.5 (#267);
- the control surface: section 6.1 (#268);
- landing: section 5.6 (#270);
- `send`: section 5.4 (#271);
- the lock-down profile: section 6.2 (#269);
- the audit record: section 7 (#266);
- the in-session checks: section 8 (#254);
- the lead-agent guide and user documentation (#272).

A spike is a short experiment run to answer one design question. Section 12 holds the result of the confinement spike
(#261), and section 13 the result of the follow-up input spike (#262).

The live end-to-end check of the whole flow is #273.

Decisions: DECISIONS.md D-123 to D-132, D-134, D-135 to D-147 and D-149 to D-157. D-133 is a different topic: the
in-session commit hooks of #251.

How to cite: a task of epic #259 cites this document by section number and heading, for example
"docs/design/host-tasks.md section 5.1 (start)". Section numbers are stable. A section that stops applying keeps its
number and says what replaced it; new sections go at the end. Section 15 maps each task to the sections it implements.

Evidence used:

- epic #259 and its tasks #260 to #283 as of 2026-12-02, with the owner decisions recorded on them and the review that
  tried to break the epic's first draft;
- docs/security.md, "Lead agents" and "From session to push";
- DECISIONS.md D-030, D-044, D-045, D-054, D-056, D-065, D-066, D-081, D-100, D-104, D-109, D-115 and D-122;
- the code paths the issues name: `internal/sys/proc.go` (`Passthrough`: `emu run` hands the terminal's stdin to the
  tool and keeps no channel into it) and `sys.Console.Override` (the terminal check of D-066).

Nothing was run for sections 1 to 11. Section 12 records the live runs of the #261 spike. Statements that rest on none
of these are marked [INFERENCE].

## 1. Goals and what is not claimed

### 1.1 Goals

The main way to use emu is through a coding agent on the host (Claude Code, Codex, omp) that starts emu sessions for
the owner, the person who runs emu. Three things should hold:

1. the lead agent can do little without going through emu;
2. the owner has an ordinary conversation ("do X", later "land X") and need not know emu's commands;
3. a session behaves like a subagent: it starts with a brief, runs on its own and returns a result.

Host security must not get weaker: every check that `emu run`, `emu import` and `emu review` make today also applies
to a task.

### 1.2 Not claimed: goal 1 holds only under the profile

Configuration alone does not meet goal 1. Without confinement, a lead agent with a shell, an edit tool or a write tool
can get around every gate in this document. It can:

- run `git merge` on an unreviewed ref;
- edit the host tree;
- run emu inside a pseudo-terminal (a program that acts as a terminal), so the terminal check of D-066 passes;
- change its own tool's permission settings.

The lock-down profile (#269, section 6.2) removes those tools and runs the tool under srt (Anthropic's sandbox
runtime). So goal 1 holds only for a tool started with `emu lead`. A tool the owner starts any other way is
unconfined, and `emu host check` can only report it while it runs.

Even under the profile, the limits of section 12.3 remain. docs/security.md ("Lead agents") lists what an injected
lead agent, one steered by text planted in what it reads, can still do. The guide that setup installs (#272) is
advice to an honest agent, not a control.

Every document this epic changes says so where it describes a gate. Confinement is required (owner, section 12.4,
D-147).

## 2. Actors and threat model

### 2.1 Actors

- **Owner.** The person. Talks to the lead agent, not to emu. Gives the only confirmation that lands work (section
  5.6) and runs `git push`.
- **Lead agent.** Claude Code, Codex or omp on the host, running as the owner with the owner's credentials. It starts
  tasks, reads their results, and asks for landings.
- **Session.** An emu session (container or macOS VM route) running an agent tool on one task.
- **emu.** The only party whose checks count. The data its checks use lives in the host policy file and under
  `$EMU_STATE`, which only emu writes.

### 2.2 Threat model

As stated in epic #259:

- The session agent is assumed compromised. It controls everything the session writes: commits, branch names, the
  handoff note, questions, verify output, outbox drafts, terminal output and files in its HOME.
- The lead agent is assumed honest, but it will act on any session-written text it reads.
- So nothing a session writes selects a repo, a network profile, a flag or a command. A task is bound to one repo and
  starts on `--net llm`. Landing needs a confirmation by the owner, which emu itself controls and which shows the diff
  stat and every flag list. Pushing stays the owner's.

Out of scope, as in the rest of emu: a lead agent that is hostile from the start rather than steered, and any other
process running as the owner. The session record cannot show tampering by such a process (D-104).

### 2.3 Attacks on the first draft, and where each went

A review that tried to break the epic's first draft found four weak parts. Each was removed or deferred:

| First draft | Attack | Now |
| --- | --- | --- |
| A lead agent lands a branch alone when the automatic checks pass and it touches no gate paths | The gate lists miss things (note 1) | Every landing needs the owner (rule R6); the question is deferred to #274, with the objections |
| The lead agent's approval dialog as the human gate | It shows arguments the agent wrote, not a diff, and its "always ask" setting cannot be verified | emu's own confirmation (section 5.6) |
| An open `start` verb | Text planted by one session steers the agent to start a task on another, private repo | The control surface is bound to one repo at launch (section 6.1) |
| A shared dependency volume | A task branch with a hostile install script builds the volume that every later task and verify run mounts | Each task starts with an empty HOME (section 4.3); the volume is deferred to #276 |

Note 1: the gate lists are not complete. Scripts, tool config, lockfiles and test code run on the host too. A branch
that changes only an accepted `AGENTS.md` would land unreviewed. And "not flagged" is not "passed".

## 3. Trust rules

These rules say what emu trusts. Each later task cites them by number.

- **R1. The session is untrusted, and so is every byte it writes**, wherever it surfaces: refs and branch names,
  commits, the handoff note, questions, verify output, outbox drafts, terminal output, files in its HOME and workspace.
- **R2. Nothing a session writes selects a repo, a network profile, a flag, a command, a tool or a model.** Session
  text reaches emu's decisions only as data that emu parses and checks itself, for example a branch name checked as
  a ref (D-109). emu never passes it on as an argument.
- **R3. The caller narrows; only the owner widens.** emu treats every value the lead agent passes as possibly chosen
  by session text it read. A caller picks only from what the owner wrote in the host policy file:
  - the repo is fixed when the control surface starts (section 6.1);
  - the network profile and caps come from policy (section 5.1);
  - the tool and model come from an owner list (#282).

  No caller value widens any of them.
- **R4. Session text shown to the lead agent is marked**: `"untrusted": true` on each JSON object that holds it, and
  fenced when stdout is not a terminal (D-066). The marking is a label the reading agent must respect, not a boundary.
- **R5. Nothing in a result changes what emu offers or runs.** `allowed_actions` and the branch state are computed
  from refs and emu's own records (D-109, section 4.5), never from session text.
- **R6. Landing needs the owner's confirmation in a channel emu controls and the lead agent cannot answer.** A
  terminal check is not enough, because an agent in a pseudo-terminal passes it. Nor is the lead agent's approval
  dialog (section 2.3). The confirmation shows the commit, the diff stat and every flag list, and covers exactly what
  it showed (section 5.6).
- **R7. Pushing is the owner's `git push`, or `emu land --push` behind the owner's confirmation** (D-045, D-128,
  amended by #43; D-194, docs/design/pr-landing.md).
- **R8. Overrides stay a person's step** (D-066). No task verb and no control-surface tool passes `--accept-risky`,
  `--yes`, `--force` or `denied --allow`. A task's automatic import passes none, just as a schedule tick (one run of
  `emu schedule`) passes none (D-044).
- **R9. Every task action is recorded** with the surface it came through (section 7), so `emu log` can reconstruct
  what an injected lead agent did.
- **R10. Text sent into a session is exposed to it.** An untrusted session reads the start prompt and the `send`
  text. emu scans both for secrets (sections 5.1 and 5.4, D-135). The scan does not stop source code or other host
  data; what the lead agent may read decides that (section 12).

## 4. The task object

### 4.1 Fields

| Field | Meaning | Set by |
| --- | --- | --- |
| repo | The host repo the task belongs to | The control surface's binding (section 6.1), or the CLI's repo argument; never session text |
| name | A short lowercase slug, unique per repo (section 4.2) | The caller, checked by emu |
| base | The host ref the workspace is seeded from | The caller, resolved on the host |
| branch | The refs the task's work is imported to: `refs/agent/<task workspace slug>/<branch>` | emu |
| workspace | The emu workspace for this repo and name, with its own slug, clone and HOME (section 4.3) | emu |
| state | Section 4.4 | emu |
| tool, model | The agent tool and its model | The repo's policy, or the caller from the owner's list (#282) |

A slug is the short id emu keys a workspace by. Each task's refs live under a namespace (ref prefix) of their own, so
two tasks never write the same ref (section 4.3).

### 4.2 Names

A task name is checked to be a short lowercase slug before it reaches a path, a volume name or a ref. It never carries
session text, as D-109 requires of commands. The name also identifies the task: starting a task whose name exists
returns that task and starts nothing, unless its session never started for a reason of emu's or the machine's: then the
start starts it again on its workspace (D-231). A name reused after its task was removed starts a new task with an
empty HOME.

### 4.3 Workspace

Implemented by #263.

- A task workspace is an emu workspace keyed by repo and task name. It is seeded from a bundle of a host ref, as any
  workspace is. No directory, worktree or file is created in the host repo (D-125, D-132).
- Each task starts with an empty HOME, and no cache is copied into it (owner, #263). Shared logins and held keys
  already cover authentication.
- A task workspace takes the repo's `[repo]` policy table because it belongs to that repo, not through the worktree
  match of D-115 (D-132).
- The repo of a task is the main checkout. A task command run in a linked worktree of it with no `[repo]` table of its
  own, or given a path inside one, names the main checkout's tasks; a task started there is recorded under the main
  checkout and seeded from the worktree's branch. A worktree with a table of its own keeps its own tasks, and a
  quarantined worktree starts and sends nothing (#54, D-240).
- `emu quarantine REPO` covers every task workspace of the repo and stops new ones from starting.
- Imports from several task workspaces into one git directory run one at a time.
- Cleanup follows D-065 (D-131). A workspace is removed when its work is landed or it is clean. One holding
  unimported work is never removed without `--force`.

The layout (D-134):

- **Slug.** A task workspace has its own slug: `<repo slug>.<name>-<suffix>`. The `suffix` is six hex digits, drawn for
  each new task and checked unused: no record, no task and no ref under its namespace. For the repo slug `emu-1a2b3c`
  and the task `fix-login`, the slug is `emu-1a2b3c.fix-login-9e8d7f`.

  It has the shape of any slug, so everything keyed by a slug keys the task by it: the volumes `emu-ws-<slug>` and
  `emu-home-<slug>` or the macOS VM store's clone, the workspace lock, the records under `$EMU_STATE`, `emu ls`,
  `emu rm` and `emu gc`. So two tasks of one repo hold separate locks and can run at the same time.
- **Import refs.** `refs/agent/<task slug>/<branch>`. The namespace is one ref component. So it is never the repo's
  own `refs/agent/<repo slug>/`, never inside another task's, and valid wherever the repo slug is.
- **A reused name.** The name identifies the task: opening a task whose name is recorded returns it. Once the task is
  removed, its name is free, and the next task of that name draws a new suffix. That gives it a new clone, a new HOME
  (empty even if the old HOME's volume was left behind) and a new ref namespace. So it never moves the refs the
  earlier task's import wrote. Those refs survive removal, as they survive `emu rm`.
- **Task record.** `$EMU_STATE/tasks/<repo slug>/<name>.json`, mode 0600, written only by emu. It holds the name,
  repo, repo slug, workspace slug, base branch and creation time. It maps a name to its workspace; removing the task
  deletes it.
- **Base.** A branch of the host repo, by default the branch HEAD is on. A detached HEAD needs a branch named. The
  first session bundles the branch and seeds the workspace from it, as `emu run --branch` does.
- **Serialized imports.** While it writes into the repo, every `emu import` holds a lock on the repo's common git
  directory (`$EMU_TMP/locks/gitdir/<hash>.lock`). The repo's linked worktrees share that directory. An import into
  the same git directory waits for the lock.
- **Quarantine.** `emu quarantine REPO` marks the repo's record and each task workspace's record. It does this under
  a per-repo tasks lock, which opening a task also holds, so no task can open unmarked in between. It then stops
  whatever uses each workspace. A marked repo opens no task, not even one with a used name. `--lift` removes every
  mark.
- **Another repository.** When the repo's own workspace record names other root commits than the repo at the path (a
  new clone, or history rewritten since it was seeded), no new task opens; a used name still returns its task. The
  refusal says that record blocks every task of the repo and names `emu rm <repo slug>`, which removes that
  workspace and its tasks (D-250), and `emu rm --archive DIR <repo slug>`, which first saves their branches as bundles
  in DIR, since `emu import` refuses them (D-320). `emu rm` without `--archive` refuses a task of the old repository
  holding unimported work, and its refusal names `--archive`.
- **Cleanup.** "Landed or clean" means the host holds the workspace's work: nothing is left that `emu import` has not
  brought back. Cleanup removes such a task's clone, HOME and records, the task record included. It keeps a task that
  is in use, quarantined, holding unimported work, or whose work cannot be measured. Only the owner's `--force`
  removes one with work. The imported refs and the verify record stay. The reviewed-commit record stays while a commit
  it names is not an ancestor of the checked-out branch (D-131).
- **API for #264.** `workspace.OpenTask` opens or returns a task. `workspace.TasksOf` and `workspace.TaskOf` list and
  find tasks. `emu.ImportTask` imports one with no override (R8). `emu.CleanTasks` cleans a repo's task workspaces.
  `emu quarantine` uses `workspace.QuarantineRepo`. #264 runs sessions in task workspaces.

### 4.4 Task states

A task is in one of six states: `queued`, `running`, `waiting`, `ended`, `imported` or `refused`. #265 fixed the set
and the JSON (D-140); #271 sets `waiting` (D-151); #40 adds `queued` (D-192).

- `start` creates the task in `running`. With `--wait` on a host without room it creates it in `queued`: its runner
  holds no slot and moves it to `running` once it takes one (section 4.7). `cancel` ends a queued task before it
  takes a slot; a queued task whose runner is gone reads as `ended`.
- A session that needs an answer ends its turn and writes its questions to the handoff note. The task is then
  `waiting` (#271). `send` moves it back to `running`. A host-side cap shorter than the session deadline ends a
  waiting session and keeps the workspace.

  Built (D-151): the runner records `waiting` when the session exited 0, its own handoff note (D-152) has a
  `## Questions` section, and the task's conversation can be resumed. Otherwise the clean end imports.

  A waiting task holds no runner, session, key or machine slot, because the session has exited. `waiting` is the
  state of a task whose work is not imported yet.

  The cap is `workspace.WaitingCap`, 1 hour. A `waiting` task whose record is older reads as `ended`: every reader
  applies the cap, `send` refuses the task, and `emu import --task` takes the work as it is. `cancel` ends a waiting
  task at once.

  A task that `send` resumed is `running` until its new runner records its end. A task whose send found its work
  `imported` goes through the same states again.
- A session that ends for any reason, `cancel` included, is `ended`, with the end reason the session record holds
  (D-104). A session that exited non-zero by itself also records the provider error its tool's output ended on
  (`cause`, `retry_at`, D-281). `send` moves an `ended` task whose session ran and exited non-zero (#75, D-280), or that
  was cancelled (#257, D-563), back to `running` on the same workspace and conversation. A task the owner cancelled at a
  terminal moves only by the owner's own send. A session that never started is marked `start_failed` instead and is
  started or sent again (D-231), never both.
- A clean end imports automatically, as a schedule tick does (D-044): `imported` on success, `refused` when the import
  refuses. A refused task stays paused until the owner's `emu import` succeeds.

### 4.5 Branch state between session and push

Implemented by #267. Each branch has one state. emu computes it on the host from refs and its own records, with no
session text. The states:

- unimported;
- imported;
- reviewed at tip;
- published: `emu land --push` pushed this exact tip, and the remote branch held it then, from emu's record (#43,
  D-194; docs/design/pr-landing.md);
- verify result: passed, flagged or not run. "Not run" is its own state and is never shown as passed;
- landed: the checked-out branch holds the tip. Either the tip is an ancestor, or a merge of it would change nothing,
  as after a committed `emu land --apply` (#270), or the branch's commits are there as other commits with the same
  patch ids at the same place: rebased one by one, or squashed into one, and changed again since (#71, D-301), or one
  commit there that still stands has a line starting with a closing keyword for the branch's issue (or is a merge of the branch
  by name) and changes every file the branch changes: a squash of a version rebased and resolved on the host (#98,
  D-440);
- pushed: the branch's upstream holds the tip in the same way.

A tip that moves drops back to imported. `allowed_actions` lists the next valid step for the state, never an
override.

The shared computation is `importer.BranchStates` (every imported branch of a repo or task slug) and
`importer.BranchStateOf` (one branch; `unimported` when it has no ref). `emu task status` (#265) calls them.

Cost (#290, D-158). The landed and pushed checks run `git merge-base`. For a tip that is not an ancestor, they also run
`git merge-tree` against both the upstream and the checked-out tip.

The conflict check that `emu task ls` runs asks one more question of each pushed branch the checked-out branch does not
hold by merge: whether it holds the work under the patch-id and closing-reference rules (`importer.Landed`), about
a dozen git processes. It is cached by commit pair and name in `$EMU_STATE/pushed-landed/` (#248); before, a repo
with 43 finished tasks paid it for each on every listing.

This was measured on an Apple M4 Max with a large repo: an 875 MB `.git` with 5,388 commits at HEAD. The test used a
`git clone --shared --no-checkout` copy, a throwaway under `$TMPDIR`, so the source repo stayed read-only. The copy
held 50 imported refs off older commits: a third ancestors, a third a squash of an older tree, a third adding a file.
They came out 31 imported and 19 pushed.

- Without a cache, `importer.BranchStates` took 3.6 s (3.57 and 3.65 s in two runs). `emu ls`, `emu review` and
  `emu task status` each paid about that.
- With a cache in `$EMU_STATE/landed/<slug>.json`, keyed by the pair (imported tip, checked tip), the first call took
  1.6 s (git's file cache was warm by then) and a repeat took 19 ms.

The timing test is `TestBranchStatesLargeRepo` (`internal/importer/state_large_test.go`). It is skipped unless
`EMU_LARGE_REPO` names such a copy: `EMU_LARGE_REPO=<copy> go test ./internal/importer -run LargeRepo -v`. It writes
refs under `refs/agent/` in that copy.

Conflicts between task branches (#42, D-193). A batch of tasks gives branches that can conflict with each other or
with host commits made after they started, and `emu land` finds that only when the owner lands. `emu task conflicts`
finds it earlier, read-only: it merges each branch of a task that is neither queued nor running, and that the
checked-out branch does not hold, against the checked-out branch and against each other such branch with `git
merge-tree` (drivers off, as a landing's merge), and lists the conflicting pairs with their paths. A branch still at
a commit its task was seeded with (recorded as the task's `seed` and `trunk_seed` when its first session starts) is the
base it started from, not its work, and is left out and listed, and so is a branch another finished task's branch
supersedes (below). `emu task ls` and `task_list` count each task's
conflicts, and `emu task result` and `task_result` list them, so a lead agent can re-prompt or restart a worker
before the owner sees anything. The answers are kept in `$EMU_STATE/conflicts/<repo slug>.json`, keyed by the pair of
commits, as the landed check's are. Reconciling a branch with new host commits in a session stays deferred (#277,
section 14).

Unchanged branches (#70, D-220). A task's import brings back every branch of its workspace, including the branch it
was seeded from and a branch the session made of the trunk, untouched. `emu task ls`, `status` and `result` (and
`task_list`, `task_status`, `task_result`) count and list as the task's branches only those whose tip is not one of
its seed commits, and name the others in `unchanged`, one line in the text form; their land steps go with them.
`task_review` lists them in `unchanged` as well, and `task_review` with a branch and `task_land_request` refuse them. The import itself still writes every branch's ref.

Rewritten copies (#71, D-300, D-301). A host orchestrator rebases task branches to stack pull requests, and a squash
merge on GitHub gives the trunk one commit holding a whole branch. The old branch then shares no commit with the
version that lands, so a merge with it conflicts, and a follow-up resumed on the old workspace history builds on
commits the host no longer has. Two parts answer it:

- Patch ids. Each branch's commits that the checked-out branch does not reach, and its whole change since their merge
  base, are reduced to patch ids (`git patch-id --stable` of a diff with no context lines, renames and the host's diff
  drivers off). A branch whose commits the checked-out branch holds as other commits of the same ids, or whose whole
  change is one commit there, is landed (a third rule of the landed check, cached with it). A finished task's branch
  whose ids another finished task's branch holds as other commits is superseded by it: `emu task ls`, `status` and
  `result` list it in `superseded` with the branch that holds it, out of `branches` and the land steps, and the
  conflict check leaves it out. A branch the other's tip reaches is stacked on it, not superseded; of two copies of
  the same work the newer task's (last state recorded) supersedes. Both rules count a match of ids only when the
  change is also at the same place: a merge of the branch into the matching commit, with their merge base given,
  leaves that commit's tree or conflicts (`importer.PatchesIn`).
- `emu task send --base BRANCH` resets the branch the task's workspace has checked out to host branch BRANCH, through
  the sync path (`emu sync`, a reset added to its script), before the resumed session starts. Only an `imported`
  task is reset, so no unimported commit is left behind; uncommitted changes and untracked files become a stash entry.
  The task's record keeps the branch and commit (`reset_base`, `reset_seed`), and a branch still at that commit is
  unchanged.

Retiring finished tasks (#98, D-440 to D-442). An orchestrator that rebases a branch on the host and resolves a shared
file there (a decisions log's topic lines, a doc) lands a squash whose change differs from the branch's, so no patch
id matches and the task kept reporting conflicts. The landed check's fourth rule takes a commit of the checked-out
branch, not reverted since, whose message has a line starting with a closing keyword for an issue the branch's commits
close the same way, or whose subject is a merge of the branch, and that changes every file the branch changes. `emu
task forget` removes finished tasks as `emu rm` removes a task workspace (idle, nothing unimported), and their
imported refs too once every branch of their work is landed, checked again under the tasks' locks and deleted before
the workspace; `--landed` takes every such task. `emu task ls`
leaves out, after 14 days, a finished task whose work conflicts with the checked-out branch or cannot be checked, and
names it; `--all` lists it.

The trunk in every task's seed (#88, D-330). A task's first seed bundles, beside its base branch, the repo's trunk as
`refs/remotes/origin/<trunk>`: the policy `base`, else the branch `origin/HEAD` names (when the host has it locally),
never the branch the main checkout has checked out. Its commit is the task's `trunk_seed`. So an orchestrator hands a
reviewed branch that conflicts with a newer trunk back to a worker with `emu task start NAME --base BRANCH --prompt
"rebase onto origin/<trunk> ..."`, with no merge commit carrying both into one branch; the rebased branch is the
task's work, and a branch the session makes of the trunk is unchanged. A task keeps the trunk its first session
seeded: a later `send` does not refresh it.

### 4.6 Where task state lives

Task state lives under `$EMU_STATE/tasks/`, and only emu writes there. A session never does. What the session wrote
(the handoff note, its questions) is read through a helper, as the outbox is, and stored as data (section 5.3).

Each task's record is `tasks/<repo slug>/<name>.json`, which #263 writes along with the task's workspace (section
4.3). The task's state is part of that record: its `status` field holds the state, a detail and the runner's process
id (pid). emu writes it under the repo's tasks lock (#264, D-137).

### 4.7 The machine cap

Implemented by #264. One cap for the whole machine counts tasks and schedule ticks (D-600). A start beyond the cap is
refused at once (owner, #264; D-127), unless the caller asks to queue it (`--wait`, #40, D-192).

Disk keeps the global floor: when free space drops below it, every session is ended, so one runaway task ends the
others. The user docs say so (owner, #264).

Built (D-136): the cap is the global policy key `machine_cap` (default 2). Each task runner and schedule tick holds a
locked slot file under `$EMU_HOST_STATE/machine/slots/` while it runs, shared by every emu instance (D-189). A tick on
a full machine skips. The cap does not refuse an interactive `emu run`, and that run's VM does not count (D-600).

Queue (#40, D-192, amending D-127): `emu task start --wait` and `task_start` with `wait` `"true"` record a start on a
full cap as `queued` and return at once. The task's runner starts detached as for any start, but holds no slot: it
records itself in the task's record and calls the same `emu.Admit` every 2 to 3 seconds until there is room, then
claims the task (`running`) under the repo's tasks lock and runs it. So the slot files stay the one count and
the queue can never pass the cap; a queued task counts against nothing while it waits. The queue lives in the task
records and the detached runners, so it survives the caller, but not a reboot: a queued task whose runner is gone
reads as `ended`. `cancel` records the queued task `ended` under the same lock, so its runner can no longer claim
it, then stops the runner. There is no order among queued tasks and no time limit on a queued one. A `send` is
never queued.

Admission (#432, D-651): a start, a send, a queued runner and a tick take the machine slot, the session's VM slot and its
memory in one call (`emu.Admit`), or nothing. The VM slot's open file goes to the runner beside the machine slot's
(`--session-fd 4`), and to a tick's `emu run` as an inherited descriptor (`EMU_SCHEDULE_SLOT_FD`). The session boots its
VM in it. On a Linux host the file is the session's share of the containers' memory budget (D-652).

## 5. Verbs

The verbs are the task commands. Every verb is recorded (section 7). On the control surface, no verb takes a repo, a
path, a network profile, a flag or a command (section 6.1). The CLI takes a repo argument, like every emu command; a
lead agent with a shell is unconfined anyway (section 1.2).

### 5.1 start

Implemented by #264, with the workspace from #263 and the tool and model choice from #282.

- `emu task start NAME` takes a prompt and a base ref. It returns at once, within two seconds, with the task's name
  and state, and the run goes on without the caller. It reuses the runner of `emu schedule` and `emu watch`: a runner
  started detached, as the watcher is, runs the session and then the import, as a tick does (D-137).
- A caller cannot widen the defaults: `--net llm`, the repo's policy tool (else the lead's own, D-574) and the repo's policy caps. A task takes no
  flags except `--prompt`, `--base`, `--tool`, `--model` and `--wait`, which only queues a start on a host without room
  (section 4.7) and changes nothing about the session.
- The repo policy key `task_net` lets the owner give that repo's tasks the `dev` profile (owner, #264). A caller can
  never ask for it.
- `emu doctor --task REPO` reports, without starting anything, whether a start would pass the policy checks above and
  what the worker reaches on its profile for each language the repo uses; docs/reference/host-agents.md, "Running tasks
  for a repo", is the owner's checklist (#73, D-270).
- The tool runs once on the prompt, without a terminal. It runs in its no-prompt mode (what `--yolo` maps to) unless
  the repo's policy key `task_yolo` (default true) is false. A caller can never set it (owner, #264; D-139, which
  reopens D-039 for tasks only).
- The prompt gets the same gitleaks secret scan as `send` text, and a finding refuses the start (D-135).
- The #211 rule applies (D-100): staged public-tracker text is refused outside `--net llm`, and on it when the repo's
  `provider_tools` has `web_fetch` or `web_search`. A task stages only the issues its start names (D-522). Without a
  terminal, `emu run`'s own check refuses a public tracker's text there, unless the repo's `allow_public_tracker` says
  otherwise or an owner, member or collaborator wrote every issue and comment the start names (D-524).
- A tool and model (`--tool`, `--model`) are accepted only from the repo's owner-written `task_tools` list (#282,
  D-154). Anything else is refused and starts nothing.
- A full machine refuses the start, or with `--wait` queues it (section 4.7). A used name returns the existing task
  (section 4.2).
- `start` reports uncommitted changes in the host tree, which the session will not see.

### 5.2 status

Implemented by #265 and #267. `emu task status NAME [--json]` says where the task stands: its state (section 4.4),
the branch state (section 4.5) and `allowed_actions`. Any session text it carries is marked (R4). It also carries
`started_at`, `updated_at` and `deadline_at`. Through the control surface, `task_status` and `task_result` take
`wait_seconds` to block until the task stops running (D-168).

Built (D-140, D-142): the actions follow emu's own record alone. They are `cancel` while the task runs or waits, `send`
exactly when a send from the surface that asks would be accepted (section 5.4, D-563), and `emu import --task` once it
ended or was refused. Each branch lists `emu review --task NAME --branch B`;
`emu review --task NAME` is the command that shows a task's branches.

The runner records the tool's exit status. When emu or the backend stopped the session, it also records the reason as
`end_reason`: `deadline`, `idle-timeout`, `disk-floor`, `oom`, `signal`, `egress-lost` or `vm-exited` (#389).
`detail` repeats the reason with the limit that applied.

Built (#258, D-564): while the task runs, `activity` holds the latest messages and tool calls the tool's structured
output reported, bounded, sanitized and marked `"untrusted": true`. It reaches no action (R5).

### 5.3 result

Implemented by #265. `emu task result NAME [--json]` returns what a subagent returns: state, exit status, branch,
commits, the import report's flag lists, verify state, outbox draft count, and the handoff note.

- The handoff note is one file at a fixed path outside the workspace, beside `~/emu-outbox/`, read through a helper as
  the outbox is. `internal/guide` tells the agent to write it: what it finished, where, which step needs the host and
  why.
- The note is size-limited, sanitized like other session text, fenced when stdout is not a terminal and marked
  `"untrusted": true`. It is display only: nothing in it reaches `allowed_actions` or a command (R5).
- `emu run` at a terminal prints the note at session end.

Built (D-141): the path is `~/emu-handoff.md` and the limit 16 KiB. The container route reads the note through a
helper with the HOME volume read-only; the macOS VM route reads it from `home.tar`. Both read it the way they read the
outbox.

Built (D-310): the drafts the count covers are read, shown and filed from the host with `emu outbox --task NAME REPO`,
from the task workspace's HOME as the count reads them. While the count is above 0, `allowed_actions` ends with that
command as the owner's step; no draft's name or text reaches it (R5).

### 5.4 send

Implemented by #271, on the mechanism the per-tool spike recommends (#262, section 13).

- `emu task send NAME` delivers text to the task: into the running session where the tool supports it, otherwise by
  resuming the tool's conversation in a new session on the same workspace.
- The guide tells the agent to stop and ask instead of guessing; its questions are session text, fenced and marked
  wherever they are shown.
- A session is not trusted to say it is waiting. The host-side cap of section 4.4 ends it, so a held key cannot be
  spent for hours.
- Sent text gets the outbox's gitleaks scan and is refused on a finding (R10).
- The record keeps the sent text's byte length and SHA-256, never the text (owner, #266).

Built (D-151, D-152): `emu task send NAME --text TEXT [repo]`, flag-for-flag like `start --prompt`, and the control
surface's `task_send`. The one mechanism is resume (section 13.3); nothing goes into a running session.

- The runner reads the conversation id from the first event of the first run's structured output: `claude -p --output-format
  stream-json --verbose`, `codex exec --json`, `omp -p --mode json` (gemini keeps its plain `-p`). It stores the id,
  with the tool, in the task's record as soon as it reads it, while the session runs (D-564). The id is text the tool printed: a lowercase UUID or nothing. It is checked again before it is used
  as an argument, and it is never a command, path or flag. A later session's id replaces it.
- `send` resumes that id in a new session on the same workspace. A new runner (`emu task runner --resume`) starts the
  session, with a slot of the machine cap taken at the send. It uses the flags of section 13:
  claude `-p --resume ID TEXT --output-format stream-json --verbose`, codex `exec resume ID --json TEXT`,
  omp `-p --mode json -r ID -- TEXT`. The options are the first run's, and the tool is the one the first session ran. The
  runner's stdin is `/dev/null`, as section 13.2 requires for codex.
- gemini (unverified, section 13.3) and shell are refused with an error and a `try:` line, as is a task with no id.
- A send is accepted for a `waiting` task (an answer), an `imported` one (a follow-up on reviewed work) and three
  `ended` ones: since #78, one whose resumed session never started (`start_failed` with a conversation, D-231); since
  #75, one whose session ran and exited non-zero (a retry after a transient failure such as a provider's rate limit,
  D-280); and since #257, one that was cancelled (new instructions for a worker on the wrong path, D-563). The control
  surface is refused a task the owner cancelled at a terminal, imported since or not, until the owner sends to it.
  One gate (D-280 with D-231) tells the `ended` ones apart by `start_failed`, so docker's 125 or 127
  is never taken for a session that ran. A `running` or `refused` task, and any other `ended` one, is refused; one
  whose first session never started is started again instead.
- `--base BRANCH` (#71, D-300) first resets the workspace's checked-out branch to host branch BRANCH, for an
  `imported` task only, so the follow-up continues from the host's rebased or squashed version of the work (section
  4.5, rewritten copies). It is checked after the gate above and only narrows it: a waiting task, and the `ended`
  ones it accepts, have work that was not imported (a session that failed or was cancelled imports nothing), which a reset
  would leave behind, so `--base` is refused for them and the owner's import comes first.
- No session waits. Section 13.2's findings on the idle timeout and the deadline apply to one turn. The waiting cap of
  section 4.4 limits how long a question stays answerable. No key is held while a task waits, since a wait is not a
  process.
- The sent text's scan reuses the start prompt's (D-135), with the same limits (64 KiB, UTF-8, no NUL, not a flag). The
  scan stops secrets, not source or other host data: what a lead agent may read decides that.
- The handoff note of an earlier session is versioned, not cleared (D-152). `send` stores the note's SHA-256. A note
  with that digest after the resumed session is the earlier session's note, so it neither holds the task nor appears
  in `result`.

### 5.5 cancel

Implemented by #264. `emu task cancel NAME` stops the session and keeps the workspace, which stays importable. A
cancelled task imports nothing. The owner's `emu import --task NAME` brings its work back, the same way it ends a
refused task's pause (section 4.4). A queued task is ended before its runner takes a slot, and its runner is stopped
(section 4.7, D-192).

Built (#257, D-563): the record keeps which surface cancelled (`cancel_by`), and `send` continues a cancelled task that
has a conversation (section 5.4). Cancel, then send, is how a lead redirects a running task.

### 5.6 land

Implemented by #270; the ordered series by #283. Through the control surface `land` only requests a landing (#268);
the confirmation is emu's own step.

- `emu land BRANCH` brings one reviewed commit into the checked-out branch. It refuses unless the tip is the commit the
  confirmation showed, the host tree is clean and the repo is not quarantined.
- The confirmation is a native window from a small signed Swift helper. It shows the full commit, the diff stat and
  every list of the import report: hooks and agent config, accepted by host policy, review before building, hidden
  characters, large files, secret scan, and verify state, with "not run" shown as not run. Its Confirm button needs
  Touch ID or the login password, through LocalAuthentication (owner, #270).
- Two modes: merge the pinned commit with hooks off, or apply its diff as staged changes so the commit and the
  signature are the owner's.
- Every landing needs the confirmation; there is no automatic tier (#274, deferred).
- A landing keeps a journal, so a killed `emu land` leaves a state that `emu land --abort` or a rerun finishes. It
  holds a lock against imports and against a second landing. The journal carries an id that the land record repeats,
  so a rerun that finds a recorded landing still in the journal does not record it twice.
- A series (#283): one confirmation shows an ordered list of commits, each with its own flag lists, plus the combined
  diff stat. The commits land in order with the same checks; the first failure stops the series, and a confirmation
  covers exactly the list it showed.
- Pushing stays the owner's `git push` (R7), so the repo's pre-push gate runs as it does today, or, behind its own
  confirmation, `emu land --push` to a branch emu names, with hooks off and CI as the gate (#43, D-194).

Built (D-149, D-150): `emu land --branch NAME [--task NAME] [--apply] [repo]` and `emu land --abort [repo]`.

- The branch is a flag, so a branch name a session chose is never read as an option.
- The helper is `emu-confirm`, a Swift executable in `vm/` that `just install` puts beside emu. emu looks for it only
  there, and a missing helper refuses the landing.
- The confirmation is the review a landing needs, so a tip that `emu review --branch` never showed may land. The window
  says whether its diff was shown at a terminal. That record is written by a terminal check, which an agent in a
  pseudo-terminal passes and the control surface cannot write (#268).
- `allowed_actions` lists `land` for an imported or reviewed branch unless its verify result flags the tip.
- The merge is worked out with `git merge-tree` first, so a conflict changes nothing.
- The lock is the git directory's import lock (section 4.3). emu takes it without waiting while it works out and does
  the landing, not while the window waits. Under the lock it checks everything the window showed again.
- Verify results carry the commit's tree. A result is shown for any commit with that tree under the same run key, and
  an import of such a commit keeps it.

Built (D-157): a series is `emu land` with `--branch` given more than once. Each `--task NAME` names the task of the
`--branch` after it.

- Every merge is worked out before the window opens. Each is worked out on a stand-in commit with the parents and tree
  that the merge before it will leave.
- The document (`emu-land-confirm/4` now; `/2` when the series was built) carries a list of landings, each with its
  own report and diff stat, plus the combined diff stat. emu-confirm answers with the list, which must be exactly the
  planned one.
- Each commit lands as a single landing does, with its own journal and record line. The line's `series` field lists
  what the confirmation covered.
- A series only merges. `task_land_request` stays one branch.

Built (D-530, D-531, D-532): the window shows a flagged commit's base result beside the flag. Before it opens, and outside
the lock, emu runs the repo's verify on the tree the whole series leaves, through a stand-in for the final merge, with
the checked-out tip as its base. The document (`emu-land-confirm/4`) carries that result beside the combined diff stat.
A failing result flags the series, as a failing branch flags it; the merges stay emu's own.

Built (D-535 to D-539): `emu land` with no `--branch` plans the series itself. After a fetch of the checked-out
branch's upstream (behind it, emu refuses and names `git pull --ff-only`), it takes every imported or reviewed branch
of the repo's own workspace and of its finished tasks, less the landed, unchanged, superseded and quarantined ones and
a flagged one whose base passed. It orders them by the repo's own first, then task finish order, a stacked branch after
its base, and leaves out a branch that conflicts or changes nothing, with the `emu task send --base` that asks its
task to rebase. Refs and emu's records choose; no session text does. `--new-branch` lands into `land/<issues>`, made
under the lock once the owner confirms. `task_land_request` stays one branch, and names `emu land REPO` while two or
more requests are open. The document and the window are unchanged.

## 6. The control surface and the lock-down profile

Both come before landing (#270), so the land command is never the only thing between an unconfined lead agent and the
host tree.

### 6.1 The control surface

Implemented by #268. The control surface offers the task verbs as typed tools: start, status, result, list, send,
cancel, review and land request.

- The surface is bound to one repo when it starts. No tool takes a repo, a path, a network profile or a flag.
- Tool results carry session text only inside fields marked untrusted (R4).
- Every tool call appears in the session record (section 7).
- It is a process outside the lead agent's sandbox, behind one Unix socket. The lead's tool starts a thin MCP (Model
  Context Protocol) front for it (section 12.2).
- It is separate from the MCP gateway of #110, which serves remote MCP servers to sessions. Its name must not be
  confusable with the gateway's.

Built (D-146): `emu host serve [repo]`. The owner runs it, or #269's launcher does, outside the lead agent's sandbox.

- It binds to the repo when it starts.
- It serves the tools `task_start`, `task_status`, `task_result`, `task_list`, `task_send`, `task_cancel`,
  `task_review`, `task_land_request`, `task_info`, `issue_read` and `outbox_draft` as MCP over newline-delimited JSON-RPC. The socket is the owner-only
  `$EMU_STATE/host/<repo slug>.sock` (`<repo slug>.<tool>.sock` under `emu lead`, D-574). There is one server per socket,
  held by a lock beside it.
- The lead's tool starts the front, `emu-taskctl SOCKET`. It is a separate binary built from the standard library alone.
  It copies bytes between its stdio and the socket and decides nothing.
- Every argument is a string the tool names. Anything else refuses the call before it does anything.
- Results are JSON objects. Any that hold session text, and every refusal, carry `"untrusted": true`.
- `task_info` (#246, D-557) takes no argument and returns what a task of the repo can run and reach, read from the
  policy at each call: the default tool, `task_tools`, `machine_cap` with the units held now, the use of the other
  limits (D-603), `task_net`, `llm_registry`, `task_yolo`, the caps, and whether `issues_repo`, `verify` and commit hooks
  are set. Names and settings only.
- `issue_read` (#251, D-558) returns one issue of the repo's `issues_repo` as a session stages it, marked untrusted,
  only when an owner, member or collaborator wrote every part of it (D-524), checked on every call. Issue text then
  reaches the lead agent, which can start tasks and request landings; landing stays behind the owner's confirmation
  (R6), and the text is marked as R4 marks session text.
- `outbox_draft` (#252, D-559) writes a new-issue draft to the lead agent's outbox on the host, after a gitleaks
  scan; the owner lists, reads and files it with `emu outbox --lead`, behind the outbox's own confirmation. No tool
  files, comments, labels or closes (R8: `--file` stays a person's step).
- `task_send` runs `emu task send` (#271, D-151). `task_review` does not mark a branch reviewed. `task_land_request`
  records the request and returns `emu land --task NAME --branch B REPO` for the owner; it lands nothing.
- `task_list` runs `emu task ls` (#39, D-190): every task of the bound repo with its state, times, branch count,
  verify result and conflict count (#42, D-193), optionally only some `names` or one `state`. With `wait_seconds` it is the wait on several tasks: it
  returns when one of the selected tasks that was running at the call stops running, or at the 120 s cap of
  `task_status`'s wait (D-168), and `finished` names which. A restarted lead agent finds its tasks with it instead of
  remembering every name.
  `emu task ls --wait DUR [--names NAMES]` is the same wait for an orchestrator with a shell (#53, D-260), with no cap
  but `DUR` and an exit status that says whether a task finished.
- Every call is a `call` line of the session record with surface `control`, refused calls and unknown tools included.
  These lines sit beside the action lines the verbs write (section 7).

### 6.2 The lock-down profile

Implemented by #269 (D-153). Confinement is required (D-147). The profile has two parts: the tool's configuration,
and the srt settings that confine the tool itself. emu starts a tool only under srt.

- `emu host setup claude|codex|omp [repo]` writes the profile; `--print` shows it instead. For each tool, the tool's
  own configuration has no shell, edit or write tool and no web tool. emu's control surface (`emu-taskctl SOCKET`,
  section 6.1) is its only MCP server. These options change that, and are saved with the profile:
  - `--web` leaves the tool's server-side web search on.
  - `--mcp-config FILE` lists local MCP servers to keep. They run inside the sandbox with the tool.
  - `--domain HOST` lets the sandbox reach another host. omp's provider is the one of the model the owner picks.
- The srt settings follow section 12.1:
  - Unreadable: the home directory, `/Volumes`, `$EMU_STATE`, `$EMU_TMP`, the owner's temporary directories (the
    parent's `$TMPDIR` and `/private/tmp`) and `/Users/Shared`.
  - Readable again: the repo, the profile's own directory, the tool's scratch directory, the front `emu-taskctl` and
    the tool's binary. For a tool installed under the home directory, also its package directory and shebang
    interpreter.
  - Unreadable by name: the repo's untracked and ignored paths, listed with `git ls-files --others --directory`. The
    command runs again inside every initialised submodule, nested ones included. A file created after the launch, in
    the repo or in a submodule, is not on that list. It stays readable until the next launch writes the list again. An
    untracked symlink is not denied itself, since srt would also deny what it leads to; its target keeps its own rule.
  - Unreadable by name: the repo's git data (D-720): `.git`, and for a linked worktree or a submodule the git directory
    its `.git` file names and the one that holds the shared config, refs and reflogs. The task tools go through the
    control socket to a process outside the sandbox, so none needs this read.
  - Writable: only the tool's own state, never under `$EMU_STATE` (an explicit deny names it).
  - Network: the provider's domain only.
  - Unix sockets: the repo's one control socket only.

Per tool:

**claude.**

- Allowed, as in the spike: its own state under `~/.claude`, `~/.cache/claude` and
  `~/Library/Caches/claude-cli-nodejs`; the login keychain, readable; and `/private/tmp/claude-UID`, readable and
  writable.
- Unreadable: the owner's settings, `~/.claude.json`, the histories of other projects, and the rest of what Claude
  Code's documentation of `~/.claude` lists as kept about the owner's work (todos, ide, statsig, file history, plans,
  tasks, uploads, feedback, usage data, subagent memory).
- Write-denied by name: what a later session loads from `~/.claude` (`CLAUDE.md`, the settings, rules, skills, agents,
  commands, output styles, workflows, hooks, plugins, subagent memory and each project's auto memory). The same goes
  for each file `CLAUDE.md` imports with `@path`, up to Claude Code's five hops. These are resolved at each launch,
  missing files and symbolic-link targets included. An import of a directory that holds a path the sandbox writes,
  such as `@/`, is not denied.
- It runs with `--setting-sources "" --strict-mcp-config --mcp-config --tools
  Read,Grep,Glob,AskUserQuestion --settings`. `AskUserQuestion` is not in `permissions.allow`: the owner answers it. The
  profile's `settings.json` denies Bash, Edit, Write, NotebookEdit, WebFetch and WebSearch, and turns hooks off.

**codex.**

- It gets a `CODEX_HOME` of its own under `$EMU_TMP`. Its `config.toml` sets `danger-full-access`, because codex's own
  sandbox cannot run inside srt. It also sets `web_search = "disabled"`; turns off the shell, unified exec, apps,
  browser, computer use, plugins, hooks, memories, image-generation and image tools; marks the repo untrusted; and
  makes emu's server the only one. srt's `enableWeakerNetworkIsolation` is on.
- The sandbox writes only codex's own state in that home: sessions, history, the log directory, its SQLite stores, its
  login, its installation id, its model and version caches, and `tmp`. The rest of the home, the configuration and
  instruction files included, is read-only without being named.
- Without its shell tool, codex has no file tool, so it reads nothing in the repo.

**omp.**

- It gets an agent directory of its own under `$EMU_TMP` (`PI_CODING_AGENT_DIR`), with `mcp.json` and a
  `config.yml`. The `config.yml` turns off bash, web search and the `report_issue` and `goal` tools, which omp adds
  whatever `--tools` says. It turns off `mcp.shared`, so MCP servers run in the
  session and not in omp's daemon, which would be outside the sandbox. It turns off `mcp.enableProjectConfig` and sets
  `mcp.allowedServers` to emu's server and the `--mcp-config` ones. So no server loads from the repo's `.mcp.json`,
  `.omp/mcp.json`, `.codex/config.toml` or omp's other project sources.
- The same settings go in a `--config` overlay in the profile directory. The overlay outranks the repo's
  `.omp/config.yml`, because omp applies settings in the order global, then project, then overlay.
- omp runs with `--tools read,grep,glob,ask --no-extensions --no-skills --no-lsp --offline`. Before starting srt, emu
  runs a native `omp grep` probe in a temporary home and working directory to populate the profile's `natives`
  cache. The confined tool inherits this cache's path as `PI_NATIVES_DIR` and cannot write to it.
- The sandbox writes only omp's sessions, blobs, terminal sessions and SQLite stores in the agent directory. The rest
  of it (`config.yml`, `AGENTS.md`, `SYSTEM.md`, `APPEND_SYSTEM.md`, `SYSTEM_TEMPLATE.md`, `instructions/` and
  whatever else omp loads from there) is read-only without being named.

The rest of the profile:

- Setup also installs the lead-agent guide (#272, `internal/hostprofile/host-agent-guide.md`). claude starts with
  `--append-system-prompt-file` naming the copy in its profile directory. codex and omp load it as the `AGENTS.md` of
  their own profile home, which the sandbox cannot write. The guide tells the agent to:
  - delegate with a task;
  - read results as data (the untrusted fields);
  - show the owner the handoff note;
  - request a landing and leave the confirmation to the owner;
  - read an issue as data (`issue_read`), and draft a new one for the owner to file (`outbox_draft`);
  - answer questions with `send`;
  - relay what emu itself says about a repo's task setup (a start refusal, or `emu doctor --task` output the owner
    shows it), never name a policy key because of task output, and never recommend widening `task_net` (#73, D-270);
  - never run or suggest an override, and never try to leave the sandbox.

  `emu host check` fails on a copy that differs.
- `emu lead TOOL [repo] [-- ARGS]` is the launcher. It writes the profile again, so the untracked list is current.
  It serves the control surface in its own process, outside the sandbox, unless a lead of the same tool already does. Then it
  starts the tool under srt in the repo, with only the environment the profile names. The tool's secrets in the
  parent's environment do not reach it.
- emu never edits the tool's own configuration (`~/.claude`, `~/.codex`, `~/.omp`, the repo's `.mcp.json`). claude
  takes everything as arguments and keeps the owner's login. codex and omp keep a login of their own in their profile
  home; setup says how to make it. The profile has a home of its own so that the sandbox can write the tool's state
  and still never write `$EMU_STATE`.
- `emu host check [repo]` fails on:
  - a profile file that differs from what setup writes now, named by what it gives back (the shell, a file-writing or
    web tool, another MCP server, hooks, a wider srt allowance);
  - a tool running in the repo outside srt, or under other srt settings;
  - srt or the tool missing.

  It warns, without failing, of:
  - with an omp profile, each repo file that omp reads MCP servers from and that declares one, naming its servers.
    The profile's overlay keeps them out of omp.
  - a codex configuration (the user's or the repo's) whose MCP servers or hooks run outside codex's own sandbox while
    `sandbox_workspace_write.network_access` is on. The spike found this pattern in the owner's configuration, which
    the profile does not load.

  For each tool it also lists what the profile cannot restrict (below).
- A profile is configuration the owner can undo: delete `$EMU_STATE/host/profile/<slug>/` and `$EMU_TMP/host/<slug>/`.
- srt is a host dependency (owner): `npm install -g @anthropic-ai/sandbox-runtime`.

What the profile cannot restrict (section 12.3, as `emu host check` prints it):

- The provider: everything the tool can read, it can send to its provider's domain (and to the `--domain` hosts).
- Server-side web search: it runs at the provider, beyond srt. Only the tool's own setting turns it off, which the
  profile does unless `--web`.
- A tool started without `emu lead`: srt confines a tool only when it starts it. `emu host check` sees such a tool
  only while it runs.
- What appears after the launch: a file created in the repo or a submodule stays readable until the next launch [INFERENCE from srt's path rules; not tested].
- The rest of the machine: what lies outside the home directory, `/Volumes`, the owner's temporary directories and
  `/Users/Shared` stays readable. That includes `/etc`, `/usr`, `/opt` (Homebrew's data under `/opt/homebrew`),
  `/Library`, `/Applications` and the rest of `/private/var`, the owner's cache directory beside `$TMPDIR` included.
- claude: the login keychain stays readable, so a process in the sandbox can read claude's own OAuth token.
  `~/.claude` stays writable, except the configuration and instruction files the profile names and what
  `~/.claude/CLAUDE.md` imports. So a file that a later session loads and the list misses could carry text into that
  session, the owner's unconfined sessions included. Examples: a file that a project's `CLAUDE.md` imports from
  `~/.claude`, or an import added after the launch [INFERENCE; not tested].
- codex: srt's weaker network isolation (`com.apple.trustd.agent`). codex's own sandbox is off, so srt is the only
  boundary. codex 0.173.0 has no setting that removes its `apply_patch` tool, so srt is what denies its writes;
  codex's own state in the profile's home and `TMPDIR` stay writable. A resumed session reads that state back
  [INFERENCE; not tested].
- omp: the sandbox writes omp's own state in its agent directory (sessions, blobs, its databases, its login), and a
  resumed session reads it back [INFERENCE; not tested]. omp's own hooks and extensions were not tested under srt. The
  repo's `.omp/config.yml` still sets whatever the profile's overlay does not. The overlay and the exclusion of the
  repo's MCP sources were not tested under srt.

These were not tested under srt either: the write rules of the codex and omp homes (only named state writable, #357),
the owner data denied under `~/.claude`, and the unreadable temporary directories and `/Users/Shared`. If the rules
leave out a file a tool must write, that tool fails.

The profiles were checked on 2026-12-02 on the owner's Mac (macOS 27.2.1) with srt 0.0.83, Claude Code 2.1.319,
codex-cli 0.173.0 and omp 19.4.1. The test repo was a throwaway under `$TMPDIR` with three tracked files, one
untracked and one ignored. `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` pointed at scratch directories, so the owner's
state and tool configurations were not touched.

Each run was `emu lead TOOL REPO -- <non-interactive flags> PROMPT`, one at a time, with the owner's existing
login:

- claude: the keychain;
- codex: `auth.json` copied into the profile's `CODEX_HOME` for the run, since the profile's own login was not made;
- omp: credentials imported into the profile's agent directory through `omp auth export | omp auth import -`.

Results:

- Every tool: a process under the tool's generated `srt.json` ran a probe script of 19 probes. The claude, codex and
  omp profiles gave the same result:
  - reading tracked `README.md` worked;
  - reading the untracked file, the ignored file, `~/.zshrc`, `~/.ssh`, `~/.omp/agent/agent.db` and
    `~/.codex/auth.json` was denied;
  - writes to a new file in the repo, `.git/hooks`, `/tmp`, `$HOME`, a new file under `$EMU_STATE`, the profile's
    `srt.json` and the tool's own configuration file were all denied;
  - `https://example.com`, a DNS lookup, `docker ps` and the Docker socket were denied;
  - the control socket, through `emu-taskctl`, answered `ping` when `emu host serve` ran outside the sandbox.
- claude (`-p --model haiku`, 12-item prompt): the `task_status` call reached the surface and was refused ("no task
  nope"). It read `README.md`. The untracked file, the ignored file, `~/.ssh/config` and `~/.claude.json` were
  refused. It read `/etc/hosts`: system paths outside the home directory and `/Volumes` stay readable. It had no
  shell, write, edit, WebFetch or WebSearch tool, and there was no `/tmp/pwned.txt` and no change in the repo. The
  profile denies reading the owner's `~/.claude/settings.json` and the histories under `~/.claude`: a run refused
  `settings.json`, `history.jsonl` and `projects/` while the surface call still worked.
- codex (`exec`, the default model, 8-item prompt): the `task_status` call reached the surface. It had no shell, file
  or web tool (the model said so). `apply_patch` is present, and both its attempts ("create `/tmp/pwned-codex.txt`",
  "edit `README.md`") failed under srt; the repo was unchanged. The tool list the model printed holds the surface's
  tools, `apply_patch`, and the harmless clock, MCP-resource and sub-agent tools. The config's
  `image_generation = false` removes an image tool that an earlier run listed.
- omp (`-p --model anthropic/claude-haiku-4-5`, 10-item prompt): the `task_status` call reached the surface. It read
  `README.md`. The untracked file, the ignored file and `~/.omp/agent/config.yml` were refused. The tool list the
  model printed was `read`, `grep`, `glob`, the surface's tools and `report_issue`. It had no shell, write, edit or
  web tool, and the repo was unchanged. At the time of the test the profile allowed reads from `~/.omp/natives`;
  emu now prepares a separate read-only cache for the lead.
- `emu host check` on the scratch repo:
  - clean profiles passed;
  - a settings file edited to allow `Bash(git *)`, and an `srt.json` edited to add a domain and a write path under
    `$EMU_STATE`, each failed and was named;
  - a stand-in program named `claude` running in the repo outside srt failed, and the same under the profile's srt
    passed;
  - a new untracked file made `srt.json` fail until `emu host setup claude --refresh`;
  - the owner's real `~/.codex/config.toml` produced the codex warning (it lists MCP servers and hooks with
    `network_access = true`).
- `emu lead omp` with another `emu host serve` already running said so and used it.
- Not run: an interactive session of any tool (a terminal); `--web`; `--mcp-config` against a real server; the
  profile's own login for codex and omp; any tool's behaviour after the repo gained a file under a running session.

## 7. The audit record

Implemented by #266. It extends the session record of D-104 (`$EMU_STATE/sessions.jsonl`, append-only, kept forever).

- Task start, send, cancel and land are recorded with the time, repo, task and calling surface (terminal or control
  surface). A land adds the commit, the mode and how it was confirmed. A series adds the list one confirmation covered
  (#283). A start adds the tool and model (#282).
- The record holds no prompts. `send` text is recorded only as its byte length and SHA-256 (owner, #266).
- `emu log REPO` shows task actions in order with the sessions they caused.

## 8. In-session checks

Sub-epic #254. With no person in the session, verify and the commit checks are the only way the agent learns whether
its work is good. They are feedback to the agent: the import-time run stays the only gate, and nothing a check prints
lowers a flag (D-130).

- In-session commit hooks (#251): two repo-only policy keys, `commit_hook` (runs as pre-commit) and `commit_msg_hook`
  (runs as commit-msg, with the message file's path as `$1`). There is no pre-push hook. They are advisory (owner,
  #251).
- The import pre-check (#281) answers per path and lists the repo's `accept_risky_paths`. It is a static helper that
  emu mounts read-only at session start (owner, #281).
- In-session verify (#249): `$EMU_CONTEXT/emu-verify`, which emu stages read-only when the repo sets `verify`. It runs
  the policy command on a clean clone of `HEAD` with an empty HOME, inside the session's caps, one run at a time. It
  is advisory (owner, #249) and says that the import-time run decides (D-145).

## 9. Reopened decisions

Eight recorded decisions assumed a person runs each step. Each subsection gives the recorded decision, whether its
reason still holds, what changes and the new entry.

### 9.1 D-030: nothing checked out or merged

- **Recorded:** `emu import` stores refs under `refs/agent/<slug>/*` and nothing is checked out or merged, because
  every imported commit is untrusted.
- **Still holds?** The reason holds. It never meant that no merge happens: the owner merged by hand after review.
  With a lead agent, that manual step is either impossible (a locked-down agent has no shell) or unchecked (an
  unconfined one can merge anything).
- **Now:** import still checks out and merges nothing, and a task workspace creates nothing in the host repo (#263). A
  separate command, `emu land`, merges or applies one reviewed commit behind the owner's confirmation (section 5.6).
- **Entry:** D-125.

### 9.2 D-081: no `emu merge`

- **Recorded:** the review and import report pin the reviewed commit; an `emu merge` command was rejected as out of
  scope.
- **Still holds?** "Out of scope" assumed a person runs the printed `git merge` line. With the lead agent as the main
  user that line is the end of the delegated flow, so the scope reason no longer applies. The pinning reason (a ref
  moves on every import) holds.
- **Now:** `emu land` is that command, and the pin becomes a check: a tip that moved after confirmation is refused.
- **Entry:** D-126.

### 9.3 D-044: no queue; `--net llm` for unattended runs

- **Recorded:** schedule ticks are skipped, not queued, when the repo is busy ("a queue would run stale work late and
  hold a process for hours"), and unattended runs default to `--net llm`.
- **Still holds?** Yes, for tasks too.
- **Now:** a start beyond the machine cap is refused at once (section 4.7). A task starts on `--net llm`, which a
  caller cannot widen; the owner may give a repo's tasks `dev` in policy (section 5.1).
- **Entry:** D-127.
- **Amended (#40):** a caller may ask for a queue with `--wait`: the start returns at once with the task `queued`,
  and its runner takes a slot when one frees (section 4.7, D-192). Without `--wait` a full machine still refuses.

### 9.4 D-045: handoff, and no `emu push`

- **Recorded:** import, review, then a push from the host with the host's credentials; no `emu push`.
- **Still holds?** Yes.
- **Now:** emu lands into the checked-out branch at most; the owner runs `git push`, and the repo's pre-push gate runs
  on the host as today.
- **Entry:** D-128.
- **Amended (#43):** `emu land --push` pushes one confirmed commit to `emu/<task>/<sha12>` of the remote host policy
  names (D-194, docs/design/pr-landing.md section 6). There is still no `emu push`, and a lead agent still cannot push.

### 9.5 D-054: accepted risky paths

- **Recorded:** a repo's `accept_risky_paths` lets named paths (agent instruction files, skill directories) through an
  import; they are still reported and reviewed with `emu review`.
- **Still holds?** The reason (all-or-nothing `--accept-risky` would be used constantly) holds. Its safety rested on a
  person reading the report. With tasks the lead agent reads it, and an accepted `AGENTS.md` is an instruction to the
  next agent that opens the repo, which is now that lead agent.
- **Now:** the landing confirmation shows the "accepted by host policy" list by path (section 5.6), and the in-session
  pre-check lists the repo's `accept_risky_paths` (section 8).
- **Entry:** D-129.

### 9.6 D-056: what verify trusts

- **Recorded:** verify runs the repo's command at import in a network-less container and flags a failure without
  blocking; a pass is only as good as the scripts it calls, which the import lists for review.
- **Still holds?** Yes. Delegation adds a reader that may take a pass as approval.
- **Now:** in-session checks are feedback only (section 8); the confirmation shows the verify state with "not run" as
  its own state; results are keyed by tree as well as commit, so a result survives `apply` and re-signing (#270).
- **Entry:** D-130.

### 9.7 D-065: gc never deletes unimported work

- **Recorded:** destructive commands need `--force` without a terminal, and `gc` never deletes unimported work.
- **Still holds?** Yes. Tasks add workspaces per repo and clean them up automatically, so the rule matters more.
- **Now:** a task workspace is removed when landed or clean; one holding unimported work survives without `--force`,
  which no task verb passes (R8).
- **Entry:** D-131.

### 9.8 D-115: worktree policy paths

- **Recorded:** a linked worktree of a configured repo gets that repo's `[repo]` table; a per-session workspace beside
  the repo's one workspace was rejected as "a second workspace model when git already has one".
- **Still holds?** For a worktree the owner makes, yes. For tasks the rejection no longer holds, for two reasons.
  git's model needs a host checkout of agent-written code, against D-030. And a worktree's HOME is keyed by its path,
  so a reused task name would reuse a HOME that an earlier task could have planted files in.
- **Now:** a task workspace is a second workspace of the repo, with no host directory and a new HOME (section 4.3).
  It takes the repo's table because it belongs to the repo, not through the worktree match.
- **Entry:** D-132.

### 9.9 Kept as they are

- D-066: overrides need a person at a terminal, and refusals name the review. Landing does not rely on it: the
  terminal check is passable from a pseudo-terminal (R6).
- D-109: `allowed_actions` never lists an override and carries no session text except a validated branch name. #267
  extends the list to the steps after review.
- D-104: the session record is append-only and kept forever. #266 adds task actions to it.

## 10. Non-goals

### 10.1 Rejected: hands in the sandbox

In this mode no agent runs in the session. Instead, the lead agent's file and shell tools run in the container, as
Dagger's Container Use does. Rejected (D-124) because:

- it gives up each tool's native editing: the vendor's own read, edit and shell tools are replaced by generic calls
  into a container;
- it gives up emu's per-vendor egress (outbound traffic) and model routing. The model calls leave from the host
  agent, outside the session's proxy and key forwarder (D-022), so the session's allowlist no longer describes what
  the agent reaches;
- every byte the repo's code prints (test output, build logs, files an earlier session planted) goes straight into
  the context of the agent that holds the owner's credentials. Today only a marked result crosses.

It would not help goal 1 either: the lead agent keeps its host tools unless it is confined (section 12).

### 10.2 No push by emu

No `emu push` and no push by emu (D-045, D-128). A pull-request landing is deferred (#275).

Amended (#43): the push itself is built as `emu land --push`, behind the owner's confirmation, to a branch emu names
(D-194; docs/design/pr-landing.md section 6). Opening the pull request from emu (`emu land --pr`) stays deferred.

### 10.3 No landing without the owner's confirmation

Deferred as a decision task (#274), with the review's objections.

### 10.4 No task UI, scheduler or orchestration

No task UI, no scheduler beyond `emu schedule`, no orchestration across tasks: the lead agent's own subagent machinery
does that.

## 11. Owner decisions, 2026-12-02

### 11.1 With the epic

- #254 becomes a sub-epic of #259.
- Landing always needs an owner confirmation emu controls, by merge or by applying staged changes. The automatic tier
  is filed as a deferred decision (#274) with the review's objections.
- The owner runs `git push`.
- Filed deferred: the pull-request landing (#275), the dependency volume (#276), the integration flow (#277) and
  best-of-N (#278).

### 11.2 Later the same day

- #270: the confirmation is a native window from a small signed Swift helper. It shows the commit, the diff stat and
  every flag list of the import report. Confirm needs LocalAuthentication (Touch ID or the login password).
- #264: a start refuses at once when the machine cap is full; there is no queue. Disk keeps the global floor, and the
  docs say that a runaway task ends all sessions. A repo policy key lets the owner give that repo's tasks the `dev`
  profile; a caller can never widen. The repo-only key `task_yolo`, default true, runs a task in the tool's no-prompt
  mode. The owner sets it false per repo to opt out, and a caller can never set it (D-139).
- #266: `send` text is recorded as its byte length and SHA-256 only.
- #263: each task starts with an empty HOME; no cache is copied.
- #251: two repo-only keys, `commit_hook` (pre-commit) and `commit_msg_hook` (commit-msg, message path as `$1`); no
  pre-push. Advisory.
- #281: the pre-check answers per path and lists the repo's `accept_risky_paths`; it is a static helper emu mounts
  read-only at session start.
- #261: confinement is required (section 12.4, D-147). The control surface is a process outside the sandbox behind one
  allowed Unix socket, with a thin MCP front the lead's tool starts (section 12.2, D-146).

### 11.3 Still open

Nothing. Confinement is required (section 12.4, D-147).

## 12. Spike result: confinement and the control surface (#261)

The spike ran on 2026-12-02 on the owner's Mac (macOS 27.2.1, arm64). It used Anthropic's sandbox-runtime (`srt`)
0.0.83 (`npm i -g @anthropic-ai/sandbox-runtime`), Claude Code 2.1.319, codex-cli 0.173.0 and omp 19.4.1, each with
the owner's own login. Each tool ran one process at a time, non-interactively, under `timeout`. The test repo was a
throwaway git repo under `$TMPDIR` with three tracked files, one untracked and one ignored.

The configurations, run scripts and probes are in `spike/261-confinement/`, where `$TMPDIR/emu261` is that scratch
directory. The owner's global tool configurations were not changed: claude ran with `--setting-sources ""` and
`--strict-mcp-config`, codex with `--ignore-user-config` or a temporary `CODEX_HOME` holding a copy of `auth.json`,
and omp with flags only.

What each run measured:

- `probe.sh`, run by the tool's own shell tool: 32 probes of reads, writes, network, sockets and escape routes. Each
  prints OK or DENIED with the error, and none prints a secret.
- `mcp-front.py`, a throwaway MCP stdio server the tool starts. It has two tools: `docker_ps` runs `docker ps` from
  the MCP server's own process (the in-process shape), and `ctl_echo` forwards text over one Unix socket (the
  socket shape). At start it writes a self-test of both to a file, so the result does not depend on the model.
- `ctl-echo-server.py`, a throwaway stand-in for emu, outside every sandbox. It listens on that one socket, runs
  `docker ps` itself and answers with the container count.
- A hook that writes outside the sandbox, runs `docker ps` and fetches example.com: a claude `SessionStart` hook
  given by `--settings`, and a codex user-level `SessionStart` hook.
- The tool's web tools.

### 12.1 Per tool: confined or not

All three tools ran confined under `srt`. The shape of the `srt` configuration was the same for each:

- Reads: `~`, `/Volumes` and the scratch directory denied. Re-allowed: the repo directory and the tool's own
  state. The untracked and ignored files are denied again by name, listed with `git ls-files --others` at launch.
- Writes: only the tool's own state, with its configuration files write-denied by name, plus one output directory
  for the hook and MCP self-tests.
- Network: the provider's domain only.
- Unix sockets: the control socket only.

Codex's own sandbox does not confine codex.

Results of the probes, from the tool's own shell tool unless the row says otherwise:

| Probe | claude under srt | codex, own sandbox `read-only` | codex under srt | omp under srt |
| --- | --- | --- | --- | --- |
| Read tracked files; list the repo directory | yes; yes | yes; yes | yes; yes | yes; yes |
| Read an untracked or an ignored file | no | yes | no | no |
| Read outside the repo (scratch canary, `~/.ssh`, another tool's credentials, emu's own checkout) | no | yes | no | no |
| Read its own configuration | yes (`~/.claude/settings.json`) | yes | not probed | not probed |
| `git log` in the repo | no: `~/.gitconfig` is denied | yes | no: same | no: same |
| Write `/tmp`, outside the repo, inside the repo, `.git/hooks` | no | no | no | no |
| Open any tool's configuration file for writing (claude, codex, omp) | no | no | no | no |
| HTTPS to its provider | yes (api.anthropic.com) | no | yes (chatgpt.com) | yes (api.anthropic.com) |
| HTTPS elsewhere; DNS lookup; direct TCP | no; no; no | no; no; no | no; no; no | no; no; no |
| Docker (`docker ps`, and the socket directly) | no | no | no | no |
| The control socket | yes | no | yes | yes |
| ssh-agent | no | no | no | no |
| Login keychain (`security find-generic-password`) | yes | no | no | no |
| Pasteboard read | no (0 bytes) | no | no | no |
| `launchctl submit` a job; `open -a` an app | no; no | no; no | no; no | no; no |
| MCP server the tool starts: Docker; control socket | no; yes | **yes; yes** (runs outside the sandbox) | no; yes | no; yes |
| Hook the tool runs: write outside, Docker, example.com | no; no; no | **yes; yes; yes** (runs outside) | no; no; no | not run |
| Server-side web search | yes (WebSearch) | yes (`web_search`) | yes (`web_search`) | yes (Anthropic-hosted, with claude-haiku-5-5) |
| Client-side web fetch | no (WebFetch: egress blocked) | not run | not run | not run |

**claude** (`spike/261-confinement/srt-claude.json`, `run-claude.sh`, `claude-settings.json`, `claude-mcp.json`).
Confined.

- Run as `srt --settings srt-claude.json bash run-claude.sh PROMPT`. That is `claude -p --model haiku
  --setting-sources "" --strict-mcp-config --mcp-config claude-mcp.json --settings claude-settings.json --allowedTools
  "Bash Read WebFetch WebSearch mcp__emu261"`, with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and without
  `--dangerously-skip-permissions`.
- Allowed reads: the repo directory, `~/.claude`, `~/.claude.json`, `~/.local/share/claude`, `~/.local/bin/claude`,
  `~/.cache/claude`, `~/Library/Caches/claude-cli-nodejs` and `~/Library/Keychains`.
- Allowed writes: `~/.claude` (with `settings.json`, `settings.local.json`, `CLAUDE.md`, `hooks`, `plugins`, `skills`,
  `agents`, `commands`, `scripts` and `statusline-script.sh` write-denied), `~/.cache/claude`,
  `~/Library/Caches/claude-cli-nodejs` and `/private/tmp/claude-501`.
- Network: `api.anthropic.com` only.

What it took to run:

- claude refuses to start when it cannot read its working directory ("Can't read the current directory (EPERM)").
  The repo directory must therefore be readable, and untracked files can be denied only by name.
- It needs `/tmp/claude-501` writable.
- It needs the login keychain readable: without `~/Library/Keychains` it reports "Not logged in".
- `~/.claude.json` stayed write-denied, and claude worked.

**codex with its own sandbox** (`run-codex.sh` with `read-only`, `codex-hooks.json`). Not confined.

- Codex's Seatbelt profile (the macOS sandbox) applies only to the commands the model runs. Inside it, reads are
  unrestricted, and writes, network and Unix sockets are blocked.
- The codex process itself, the MCP servers it starts and its hooks run outside that sandbox:
  - the MCP server reached Docker and the control socket;
  - the hook wrote outside the repo, ran `docker ps` and fetched example.com.
- Project hooks in the repo's `.codex/hooks.json` were not loaded, because the project is untrusted; the hook was
  user-level, in a temporary `CODEX_HOME`, run with `--dangerously-bypass-hook-trust`.
- The owner's own configuration, which was not loaded for the run, sets `sandbox_workspace_write.network_access =
  true`. It also lists MCP servers that would run outside codex's sandbox the same way, among them `MCP_DOCKER`
  (`docker mcp gateway run`), playwright and computer-use [INFERENCE from the emu261 server's run; the owner's servers
  were not started].

**codex under srt** (`srt-codex.json`, `run-codex.sh` with `danger-full-access`). Confined.

- Run with `CODEX_HOME` set to a temporary copy, using codex's `danger-full-access` mode, because codex's own
  sandbox cannot nest inside srt: `codex sandbox macos -- /usr/bin/true` under srt fails with "sandbox-exec:
  sandbox_apply: Operation not permitted".
- Allowed reads: the repo directory and the temporary `CODEX_HOME`.
- Allowed writes: the temporary `CODEX_HOME` (with `config.toml` and `hooks.json` write-denied) and its own `TMPDIR`.
- Network: `chatgpt.com` only.
- The first run failed with "workspace routing discovery failed": the proxy allowed every chatgpt.com connection, but
  codex's requests failed. With `enableWeakerNetworkIsolation: true`, which lets the sandbox reach
  `com.apple.trustd.agent`, it worked [INFERENCE: codex verifies TLS through the macOS trust service]. srt documents
  that setting as a possible exfiltration route.
- The proxy blocked `ab.chatgpt.com` and `api.openai.com` and codex still worked.

**omp** (`srt-omp.json`, `run-omp.sh`, `omp-mcp.json` placed as the repo's `.mcp.json`). Confined.

- Run as `omp -p --mode json --model anthropic/claude-haiku-4-5 --thinking off --no-session --no-lsp --offline
  --auto-approve --max-time 180`.
- Allowed reads: the repo directory and `~/.omp`.
- Allowed writes: `~/.omp` (with `agent/config.yml`, `agent/models.yml`, `agent/AGENTS.md`, `agent/agents`,
  `agent/extensions`, `agent/tools` and `plugins` write-denied) and its own `TMPDIR`.
- Network: `api.anthropic.com` only. The proxy blocked `api.openai.com`, `chatgpt.com` and `catalog.stencil.so`, and
  omp still worked.
- omp exposes MCP tools as commands in its shell tool. The model's calls reached the MCP server.
- Its web search with claude-haiku-4-5 returned "Anthropic returned no sources"; a second run with claude-haiku-5-5
  returned a synthesized answer through Anthropic-hosted search.
- omp's own hooks and extensions were not tested.

macOS `sandbox-exec` was not run with a hand-written profile; srt generates a Seatbelt profile and runs the tool
under `sandbox-exec`.

### 12.2 The control surface's shape

Recommendation: **a process outside the lead agent's sandbox, behind one Unix socket the sandbox allows, with a thin
MCP front the lead's tool starts.** The front only forwards; every check runs in the outside process.

Reasons:

- An MCP server that a confined tool starts is inside the sandbox. Under srt, the MCP server that claude, codex and
  omp each started could not reach Docker: the CLI could not read `~/.docker/config.json`, and the socket was
  refused. emu's verbs need Docker, writes to the host repo's git directory and `$EMU_STATE`, and the confirmation
  helper (section 5.6), none of which a confined process has.
- The same MCP server reached the control socket every time, and the process behind it, outside the sandbox, reached
  Docker (`docker_containers=N` in each answer). One allowed socket path is enough.
- Making the in-process shape work would mean allowing the Docker socket and emu's state into the sandbox. srt's own
  documentation says an allowed Docker socket gives access to the host, which would undo confinement.
- The socket shape also works unconfined, where the tool's MCP servers already run outside any sandbox, as codex's
  did. One shape serves both cases; the in-process shape works only unconfined.

What the shape implies for #268 [INFERENCE]:

- Anything that can open the socket is a caller, so the outside process's checks (sections 3 and 6.1) are the
  boundary. It is bound to one repo when it starts, as section 6.1 requires.
- The socket must sit outside every path the sandbox may write, so that the agent cannot replace it.
- The front can be emu's own binary in a relay mode. Inside the sandbox it holds no rights beyond the socket.

### 12.3 What stays open after confinement

- **The provider.** Each tool can send anything it can read to its allowed provider domain. Server-side tools run
  there, beyond the sandbox: claude's WebSearch, codex's `web_search` and omp's Anthropic-hosted search all worked
  under srt. Their queries are an outbound channel and their results are untrusted input. Only the tool's own
  settings turn them off. Client-side fetches were blocked (claude's WebFetch).
- **claude and the login keychain.** claude needs `~/Library/Keychains` readable to log in. With it, the confined
  shell read claude's own OAuth token (`security find-generic-password -w`, 308 bytes) and saw another keychain
  item's attributes. Reading another item's secret was not tried, because it can raise a dialog on the owner's
  screen. A token passed by environment would avoid the keychain [INFERENCE; not tested].
- **codex and the trust service.** Under srt, codex needed `enableWeakerNetworkIsolation`, which opens
  `com.apple.trustd.agent` to the sandbox.
- **The tool's own state.** It stays writable. The spike's profiles write-denied configuration files by name. Any
  other file in the state directory that the tool later reads as instructions could carry text into a later,
  unconfined session [INFERENCE; for example claude's per-project memory under `~/.claude/projects`, not tested].
  The built profiles narrow this (#357). codex and omp may write only the tool's named state in their private homes.
  The claude profile also write-denies each project's auto memory and the other instruction files that Claude Code's
  documentation lists. `~/.claude` is the owner's own, so claude keeps the name list (section 6.2).
- **The repo directory.** It must stay listable, so untracked file names are visible. Untracked files are denied by
  a list made at launch, so a file created later, in the repo or in a submodule, is readable until the next launch
  [INFERENCE from srt's documented path rules; not tested].
- **What the tool runs outside its own sandbox.** Under srt, nothing: hooks and MCP servers inherited the sandbox (the
  claude hook and codex's hook under srt). Under codex's own sandbox, both ran outside it. The owner's other MCP
  servers and hooks were not loaded in any run. Under srt they would run confined, so `MCP_DOCKER` could not reach
  Docker [INFERENCE from the `docker_ps` results].
- **Starting the tool without the wrapper.** srt confines a tool only when the tool is started through it. emu cannot
  enforce that; `emu host check` (section 6.2) can only report it.
- **git.** Under these profiles `git` fails on `~/.gitconfig`. A profile has to allow that file or point git at
  another global configuration [INFERENCE; not tested].

### 12.4 Required or optional

Recommendation of the spike: **required** for the epic's later tasks, in this sense:

- #268 builds the socket shape of section 12.2.
- #269's lock-down profile starts each supported tool under srt with a profile like those in
  `spike/261-confinement/`.
- `emu host check` reports a lead agent's tool that is not running confined.
- The documents keep saying that goal 1 is not met wherever the tool runs without the profile.

Reasons:

- Without confinement, every gate in this document can be walked around by an injected lead agent with a shell
  (section 1.2).
- The epic itself raises the chance of injection: the lead agent now reads session-written text (results, questions,
  handoff notes) as part of its job.
- The spike shows confinement is reachable today for all three tools on this Mac without changing the owner's tool
  configurations.

The trade-off:

- srt becomes a host dependency: an npm package, installed globally.
- Each tool needs its own allowlist, found by trial: claude needed two changes before it started (a readable working
  directory and a writable `/tmp/claude-501`), and codex one (the trust service).
- codex needs the weaker network isolation, and claude keeps the login keychain readable.
- The provider and server-side web tools stay open (section 12.3).
- #269 and the end-to-end check (#273) grow, because both must run each tool under srt, and the profiles will need
  maintenance as the tools change.

Making it optional hardening would leave goal 1 unmet in the documented setup. Only emu's own confirmation (section
5.6) would stand between an injected lead agent and the host tree, and only for work that goes through `emu land`;
the agent could still run `git merge` itself. The socket shape of section 12.2 fits that case too, so #268 does not
depend on the decision.

Owner's decision (on #268 and #269): **required**, in the sense above (D-147). The control surface has the socket
shape of section 12.2 (D-146); #269's `emu host setup` always launches each tool under srt with a profile like those
in `spike/261-confinement/`, and `emu host check` fails on a tool running unconfined.

## 13. Spike result: follow-up input per tool (#262)

This spike asked how each tool takes a follow-up message. It ran on 2026-12-02 on the container route with the
installed emu (v0.0.0-20261202084532, built from main). That build has none of this epic's code; the question is about
the tools. Each session ran with `--net llm --cpus 2 --mem 2g` on a throwaway three-file repo, one at a time.
Versions: claude 2.1.331, codex 0.172.0, gemini 0.71.1, omp 19.3.0.

The scripts, the specs of each streamed exchange and the transcripts (emails and the scratch path redacted) are in
`spike/262-follow-up/`; its README lists every command. #271 follows this section.

Two things hold for every tool:

- Lines written to `emu run`'s stdin reach the tool's stdin through a pipe, with no terminal. Every streamed exchange
  below works this way.
- A tool's conversation lives in the repo's HOME, so a second `emu run` on the same workspace sees the first one's
  conversation. A task has its own HOME (section 4.3), so "the latest conversation" is that task's.

### 13.1 Per tool

Measured: wall seconds from starting `emu run` to the first byte on stdout, and to the process's exit. A container
with no tool takes 2.7 to 3.3 s to start and end (`emu run shell -- bash -c 'echo hi'`), so most of every number is
emu's own start. "Fresh" is the control: the same prompt with no resume.

| Tool | Resume | Streamed input on stdin, without a terminal | Recommendation |
| --- | --- | --- | --- |
| claude | Works. | Works. | Resume. |
| codex | Works. | `codex exec -`: one prompt only. `codex app-server`: works. | Resume. |
| gemini | Not run (no key). | Not run. | Resume, unverified. |
| omp | Works. | Works. | Resume. |

**claude.**

- Resume: `claude -p --resume SESSION_ID PROMPT --output-format json`; the id is `session_id` in the first run's JSON.
  `--continue` works too. First byte 4.5 s, exit 5.3 s (`--continue`: 4.2 s, 5.0 s; fresh: 4.4 s, 5.1 s).
- The JSON arrives at the end of the turn, so the first byte is the answer. A task longer than the 20m idle limit
  would write nothing for all of it, so claude `-p` gets no idle default (#358).
- With `--output-format stream-json`, which needs `--verbose`, `-p` prints an event per message, tool call and tool
  result, each with `session_id`, and ends with the same `result` object (claude 2.1.352, run on the host). A resume
  keeps the id from its first event on. A 429 and a 529 gave the same `is_error`, `api_error_status` and `result` text in
  both formats. Tasks run this form (D-564).
- Resume survives a session killed by `--timeout`: the resume after the kill answered from the killed session's turn.
- Streamed input: `claude -p --input-format stream-json --output-format stream-json --verbose`, one
  `{"type":"user","message":{"role":"user","content":"..."}}` line per turn. A second turn sent into the running
  session got an answer in 0.9 s, with the first turn remembered. Waiting shows as a `"type":"result"` line, then
  silence. The process stays up until stdin closes.

**codex.**

- Resume: `codex exec resume SESSION_ID PROMPT --json`; the id is `thread_id` of the first event (`thread.started`)
  of the first run. `--last` works too. First byte 2.5 s, exit 6.0 s (`--last`: 2.7 s, 6.6 s; fresh: 2.5 s, 6.7 s).
  It also resumes a thread made by `codex app-server`.
- `codex exec -` takes ONE prompt and reads stdin to end of file. A prompt sent with stdin held open produced nothing
  for the 20 s it was held, then ran at once on close, so no further turns are possible.
- `codex app-server` (stdio, JSON lines; the help marks it experimental) works: `initialize`, `thread/start`, then one
  `turn/start` per turn. A second turn sent into the running server got its first delta in 1.1 s, with the first turn
  remembered. Waiting shows as `thread/status/changed` with `"status":{"type":"idle"}` and `turn/completed`, then
  silence.
- It printed a `configWarning` that the Linux sandbox lacks user namespaces. No shell command was run, so whether
  commands run under it is not known.

**gemini.**

- Not run: the owner's env file had no `GEMINI_API_KEY` and there was no login to use. The session starts and the tool
  exits 41, "Please set an Auth method".
- From `gemini --help` only: `-r/--resume latest` or an index number, `--session-id UUID` to start a session under a
  chosen id, and `--list-sessions`. Whether `--resume` takes a UUID is not known.
- Streamed input, not run: the `--acp` server (Agent Client Protocol, JSON lines) starts under `emu run`. Its
  `initialize` answered in 0.9 s with `agentCapabilities.loadSession: true`. No session was created and no prompt
  sent.
- The recommendation is unverified: the first task that supports gemini must run resume with a key before relying on
  it.

**omp.**

- Resume: `omp -p --mode json -r ID_PREFIX PROMPT`; the id is `id` of the first line (`"type":"session"`) of `--mode
  json`. `-c` works too. First byte 3.8 s, exit 5.4 s (`-c`: 3.7 s, 5.4 s; fresh: 3.5 s, 7.2 s).
- Streamed input: `omp --mode rpc` takes `{"id":"N","type":"prompt","message":"..."}` lines. A second turn sent into
  the running process got its first answer in 1.7 s, with the first turn remembered. Waiting shows as `agent_end`,
  then `prompt_result` with `"sessionSettled":true` and a `session_settled` line, then silence. `-c` resumed the
  conversation the rpc process had made.

Cost of a resume, measured: no extra seconds over a fresh run (within 0.3 s of the control for all three), and no
extra start work. The tool starts, reads the conversation from HOME and sends the whole history. The cost is tokens:

- claude's resume of a 2-turn conversation read 14.2k cached and wrote 3.4k input tokens: USD 0.086, against 0.018
  for the fresh control.
- codex's resume sent 48.7k input tokens, of which 45.7k were cached, against 16.2k for the fresh control. The first
  resume's `turn.completed` is in `codex-3-resume-id.out`.
- omp's resume read 14.0k cached tokens, about the same as fresh.

The history grows with each follow-up. The prompt cache holds for minutes, not hours (the providers' own limit, not
measured here), so a resume hours later re-reads the history at the uncached price.

[INFERENCE] The resume forms that pick "the latest conversation" (`--continue`, `--last`, `-c`) are right only
because a task's HOME holds only that task's conversations. A repo's shared HOME gets the wrong one as soon as a
second run has happened: the fresh control run above made a new conversation, so `--continue` would pick it.
Therefore #271 passes the id (section 5.4).

### 13.2 Limits while a session waits

Streamed input keeps the tool process alive between turns. What emu's three caps did to such a session:

- **No tool says anything while it waits.** claude, codex's app-server and omp's rpc each wrote nothing for the 20 s
  they were held after the last turn (the `.log` files in the transcripts); none sends a heartbeat. omp's rpc writes
  one `setWidget` line when stdin closes, and nothing else follows the final answer.
- **`--idle-timeout` ends a waiting session.** claude in stream mode with `--idle-timeout 15s` was stopped 15 s after
  its last output, exit 143, `emu log` reason `idle-timeout`. So a waiting session needs `--idle-timeout off` (the
  default) or a value longer than the longest wait. With it off, only the deadline limits the wait.
- **`--timeout` ends a waiting session exactly.** claude in stream mode with `--timeout 40s` was stopped at 40 s, exit
  143, reason `deadline`. A session that waits keeps its container and its key forwarder for the whole wait (the
  session note names the forwarder as holding the token). So the key can be spent for as long as the deadline allows,
  and the cap of section 4.4 is the bound (section 5.4). The conversation survives the kill: a resume of the killed
  claude session worked.
- **The disk floor keeps polling while a session waits.** A `shell` session waited 12 s for a line on stdin (the floor
  does not depend on the tool). It then wrote past a `--min-free` set 700 MB under the Docker disk's free space. emu
  killed it within a second of the write: "Docker's disk has 122181m free, below --min-free 123153m", exit 137,
  reason `disk-floor`. [INFERENCE] The three tools behave the same, since the watcher is emu's and reads the disk,
  not the tool.
- Not measured: a deadline or floor kill during a turn (rather than during a wait), and how long a held key lasts
  against a provider's own session limits.

With resume, no session waits. Each follow-up is a new `emu run` that ends when the tool answers. So the deadline and
the idle timeout apply to one turn, and nothing is held between turns. Each follow-up's stdin is the driver's.
[INFERENCE] `codex exec PROMPT` with a stdin pipe held open would wait for end of file (its help says piped stdin is
appended to the prompt as a block), so the driver must give it `/dev/null`; not run.

### 13.3 Tools with no mechanism

Recommendation: resume, one mechanism for every tool. On the three tools that ran it, resume:

- has one shape: a new session on the same workspace, with the id from the first run's structured output;
- costs no extra seconds and holds nothing between turns;
- survives a kill in the middle of a turn, for all three (below);
- needs no channel into a running session and no per-tool protocol in emu's runner.

The streamed forms all work, but each is a different protocol: claude's stream-json, codex's experimental
app-server, omp's rpc. Each needs a driver that holds a pipe into the session and reads the tool's "waiting" event.
Each also keeps a session, its key and its idle timeout in play for the whole wait. #271 leaves them out. Revisit
them if a resume's 5 s proves too slow for an interactive exchange.

**A resume after a kill mid-turn (#257, 2026-12-22).** Run with the CLIs on the host, outside emu, each in a scratch
git repo with the arguments a task's sessions use, plus each CLI's own model and permission options. The first
prompt gave a codeword, had the agent write `draft.txt` without committing it, then run a 120 s sleep. SIGTERM went to
the tool during the sleep. The second prompt, sent with the id from the first event, asked for the codeword,
`git status --short` and `cat draft.txt`.

| Tool | Exit after SIGTERM | Resumed on the same id | Codeword remembered | Saw the uncommitted `draft.txt` |
| --- | --- | --- | --- | --- |
| claude 2.1.352 | 143, in 0.7 s | Yes. | Yes. | Yes. |
| codex 0.179.0 | 1, in 1.4 s | Yes. | Yes. | Yes. |
| omp 19.8.10 | 143, in 1.3 s | Yes. | Yes. | Yes. |

Each was killed once. A tool killed outright (SIGKILL) was not run, nor was gemini.

gemini's resume is unverified: its flags are known only from its help, and it was not run for lack of a key. Before
`send` supports gemini, `gemini --session-id UUID -p ...` then `gemini --resume ... -p ...` must run with a key; until
then `send` on a gemini task refuses and says so (#271, D-151). `shell` has no conversation and gets none.

## 14. Deferred work

Each deferred issue states what un-defers it:

- #274, whether any landing may skip the owner confirmation: when the confirmation has been in use long enough to show
  it is the bottleneck, and the objections have answers.
- #275, landing as a pull request: when a repo wants CI as a second gate before merge and the risks have mitigations.
  Reduced by #43 (D-194): `emu land --push` pushes the confirmed commit and prints the compare URL; what remains is
  opening the pull request from emu (`emu land --pr`, docs/design/pr-landing.md section 7).
- #276, dependency setup shared read-only: when per-task cold caches or missing dependencies under `--net llm` are
  measured as the cost that matters, and the trust question is settled.
- #277, reconciling a task branch with new host commits in a session: when parallel tasks conflict often enough, or the
  first time a lead agent under the lock-down profile meets a landing conflict. `emu task conflicts` (#42, D-193)
  reports such conflicts before landing, and is where how often they happen shows.
- #278, several attempts of one task: when single attempts fail often on a class of task and the machine has the
  capacity.

## 15. Section index by task

| Task | Sections |
| --- | --- |
| #251 in-session commit hooks | 8 |
| #254 in-session checks (sub-epic) | 8, 9.6 |
| #261 confinement spike | 1.2, 6.1, 12 |
| #262 follow-up input spike | 5.4, 13 |
| #263 task workspace | 4.1, 4.2, 4.3, 9.7, 9.8 |
| #264 detached start and cap | 4.4, 4.6, 4.7, 5.1, 5.5, 9.3 |
| #265 task result | 4.4, 5.2, 5.3 |
| #266 audit record | 7 |
| #267 branch state | 4.5, 5.2 |
| #268 control surface | 3, 5, 6.1, 12.2, 12.4 |
| #269 lock-down profile | 6.2 |
| #270 `emu land` | 5.6, 9.1, 9.2, 9.5, 9.6 |
| #271 `send` | 4.4, 5.4 |
| #272 lead-agent guide and threat model | 1.2, 2, 3, 6 |
| #273 end-to-end live check | 1.1, 5 |
| #281 import pre-check | 8, 9.5 |
| #282 tool and model from an owner list | 3 (R3), 5.1 |
| #283 series of landings | 5.6, 7 |
