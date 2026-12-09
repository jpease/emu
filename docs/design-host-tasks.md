# Design: host agents delegate work to emu tasks (#259)

Status: shipped by epic #259 (design: #260). Built: the task workspace (section 4.3, #263); the detached start, the
machine cap and cancel (sections 4.4, 4.6, 4.7, 5.1 and 5.5, #264); the branch state (section 4.5, #267); the control
surface (section 6.1, #268); landing (section 5.6, #270); `send` (section 5.4, #271); the lock-down profile (section
6.2, #269); the audit record (section 7, #266); the in-session checks (section 8, #254); and the host-agent guide and
user documentation (#272). Section 12 holds the confinement spike's result (#261), section 13 the follow-up input
spike's (#262). Confinement is required (owner, section 12.4, D-147). Goal 1 holds only for a tool started under the
profile (`emu host run`, section 1.2); the live end-to-end check of the whole flow is #273.
Decisions: DECISIONS.md D-123 to D-132, D-134, D-135 to D-147 and D-149 to D-157 (D-133 is the in-session commit hooks
of #251).

How to cite: a task of epic #259 cites this document by section number and heading, for example
"docs/design-host-tasks.md section 5.1 (start)". Section numbers are stable. A section that stops applying keeps its
number and says what replaced it; new sections go at the end. Section 15 maps each task to the sections it implements.

Evidence used:

- epic #259 and its tasks #260 to #283 as of 2026-12-02, with the owner decisions recorded on them and the
  adversarial review of the epic's first draft;
- docs/concepts.md, "Host agents" and "From session to push";
- DECISIONS.md D-030, D-044, D-045, D-054, D-056, D-065, D-066, D-081, D-100, D-104, D-109, D-115 and D-122;
- the code paths the issues name: `internal/sys/proc.go` (`Passthrough`: `emu run` hands the terminal's stdin to the
  tool and keeps no channel into it) and `sys.Console.Override` (the terminal check of D-066).

Nothing was run for sections 1 to 11. Section 12 records the live runs of the #261 spike. Statements that rest on none
of these are marked [INFERENCE].

## 1. Goals and what is not claimed

### 1.1 Goals

The main way to use emu is a coding agent on the host (Claude Code, Codex, omp) that starts emu sessions for the
owner. Three things should hold:

1. the host agent can do little without going through emu;
2. the owner has an ordinary conversation ("do X", later "land X") and need not know emu's commands;
3. a session behaves like a subagent: started with a brief, running on its own, returning a result.

Host security must not weaken: every check that holds today for `emu run`, `emu import` and `emu review` holds for a
task.

### 1.2 Not claimed: goal 1 holds only under the profile

Configuration alone does not meet goal 1. Without confinement, a host agent with a shell, an edit tool or a write tool
can bypass every gate in this document: run `git merge` on an unreviewed ref, edit the host tree, run emu inside a
pseudo-terminal so the terminal check of D-066 passes, or change its own tool's permission settings. The lock-down
profile (#269, section 6.2) removes those tools and runs the tool under srt. Goal 1 therefore holds only for a tool
started with `emu host run`: a tool the owner starts any other way is unconfined, and `emu host check` can only report
it while it runs. Even under the profile the limits of section 12.3 remain, and docs/concepts.md ("Host agents") lists
what an injected host agent can still do. The guide that setup installs (#272) is advice to an honest agent, not a
control.

Every document this epic changes says so where it describes a gate. Confinement is required (owner, section 12.4,
D-147).

## 2. Actors and threat model

### 2.1 Actors

- **Owner.** The person. Talks to the host agent, not to emu. Gives the only confirmation that lands work (section
  5.6) and runs `git push`.
- **Host agent.** Claude Code, Codex or omp on the host, running as the owner with the owner's credentials. It starts
  tasks, reads their results, and asks for landings.
- **Session.** An emu session (container or macOS VM route) running an agent tool on one task.
- **emu.** The only party whose checks count. What it decides from lives in the host policy file and under
  `$EMU_STATE`, which only emu writes.

### 2.2 Threat model

From #259:

- The session agent is assumed compromised. It controls everything the session writes: commits, branch names, the
  handoff note, questions, verify output, outbox drafts, terminal output and files in its HOME.
- The host agent is assumed honest, but it will act on any session-written text it reads.
- Therefore nothing a session writes selects a repo, a network profile, a flag or a command; a task is bound to one
  repo and starts on `--net llm`; landing needs a confirmation by the owner that emu itself controls and that shows the
  diff stat and every flag list; pushing stays the owner's.

Out of scope, as today: a host agent that is hostile from the start rather than steered, and any other process running
as the owner (the session record is not tamper-evident against one, D-104).

### 2.3 Attacks on the first draft, and where each went

An adversarial review of the epic's first draft found four attackable parts; each was removed or deferred:

| First draft | Attack | Now |
| --- | --- | --- |
| A host agent lands a branch alone when the deterministic gates are green and it touches no gate paths | The gate lists are not exhaustive (scripts, tool config, lockfiles and test code run on the host too); a branch changing only an accepted `AGENTS.md` would land unreviewed; "not flagged" is not "passed" | Every landing needs the owner (rule R6); the question is deferred to #274 with the objections |
| The host tool's approval dialog as the human gate | It shows arguments the agent wrote, not a diff, and its "always ask" setting cannot be verified | emu's own confirmation (section 5.6) |
| An open `start` verb | Text planted by one session steers the agent to start a task on another, private repo | The control surface is bound to one repo at launch (section 6.1) |
| A shared dependency volume | A task branch with a hostile install script builds the volume every later task and verify mount | Each task starts with an empty HOME (section 4.3); the volume is deferred to #276 |

## 3. Trust rules

Each later task cites these by number.

- **R1. The session is untrusted, and so is every byte it writes**, wherever it surfaces: refs and branch names,
  commits, the handoff note, questions, verify output, outbox drafts, terminal output, files in its HOME and workspace.
- **R2. Nothing a session writes selects a repo, a network profile, a flag, a command, a tool or a model.** Session
  text reaches emu's decisions only as data emu parses and validates itself, for example a branch name validated as a
  ref (D-109); it is never an argument emu passes on.
- **R3. The caller narrows; only the owner widens.** emu treats every value the host agent passes as possibly chosen by
  session text it read. A caller picks only from what the owner wrote in the host policy file: the repo is fixed when
  the control surface starts (section 6.1), the network profile and caps come from policy (section 5.1), the tool and
  model from an owner list (#282). No caller value widens any of them.
- **R4. Session text shown to the host agent is marked**: `"untrusted": true` on each JSON object that holds it, and
  fenced when stdout is not a terminal (D-066). The marking is a label the reading agent must respect, not a boundary.
- **R5. Nothing in a result changes what emu offers or runs.** `allowed_actions` and the branch state are computed
  from refs and emu's own records (D-109, section 4.5), never from session text.
- **R6. Landing needs the owner's confirmation in a channel emu controls and the host agent cannot answer.** Not a
  terminal check (an agent in a pseudo-terminal passes it) and not the host tool's approval dialog (section 2.3). The
  confirmation shows the commit, the diff stat and every flag list, and covers exactly what it showed (section 5.6).
- **R7. Pushing stays the owner's `git push`** (D-045, D-128).
- **R8. Overrides stay a person's step** (D-066). No task verb and no control-surface tool passes `--accept-risky`,
  `--yes`, `--force` or `denied --allow`; a task's automatic import passes none, as a schedule tick passes none
  (D-044).
- **R9. Every task action is recorded** with the surface it came through (section 7), so `emu log` can reconstruct
  what an injected host agent did.
- **R10. Text sent into a session is exposed to it.** The start prompt and `send` text are read by an untrusted
  session. emu scans both for secrets (sections 5.1 and 5.4, D-135); the scan does not stop source code or other host
  data, and what the host agent may read decides that (section 12).

## 4. The task object

### 4.1 Fields

| Field | Meaning | Set by |
| --- | --- | --- |
| repo | The host repo the task belongs to | The control surface's binding (section 6.1), or the CLI's repo argument; never session text |
| name | A short lowercase slug, unique per repo (section 4.2) | The caller, validated by emu |
| base | The host ref the workspace is seeded from | The caller, resolved on the host |
| branch | The refs the task's work is imported to, `refs/agent/<task workspace slug>/<branch>`: a namespace of its own, so two tasks never write the same ref (section 4.3) | emu |
| workspace | The emu workspace for this repo and name, with its own slug, clone and HOME (section 4.3) | emu |
| state | Section 4.4 | emu |
| tool, model | The agent tool and its model | The repo's policy, or the caller from the owner's list (#282) |

### 4.2 Names

A task name is validated as a short lowercase slug before it reaches a path, a volume name or a ref, and it never
carries session text, as D-109 requires of commands. The name is an idempotency key: starting a task whose name exists
returns that task and starts nothing. A name reused after its task was removed starts a new task with an empty HOME.

### 4.3 Workspace

Implemented by #263.

- A task workspace is an emu workspace keyed by repo and task name, seeded from a bundle of a host ref as a workspace
  is today. No directory, worktree or file is created in the host repo (D-125, D-132).
- Each task starts with an empty HOME, and no cache is copied into it (owner, #263). Shared logins and held keys
  already cover authentication.
- A task workspace takes the repo's `[repo]` policy table because it belongs to that repo, not through the worktree
  match of D-115 (D-132).
- `emu quarantine REPO` covers every task workspace of the repo and stops new ones from starting.
- Imports from several task workspaces into one git directory are serialized.
- Cleanup follows D-065 (D-131): a workspace is removed when its work is landed or it is clean; one holding unimported
  work is never removed without `--force`.

The layout (D-134):

- **Slug.** A task workspace has a slug of its own, `<repo slug>.<name>-<suffix>`, where `suffix` is six hex digits
  drawn for each new task and checked unused (no record, no task, no ref under its namespace). For the repo slug
  `emu-1a2b3c` and the task `fix-login`: `emu-1a2b3c.fix-login-9e8d7f`. It has a slug's shape, so everything keyed by
  a slug keys the task by it: the volumes `emu-ws-<slug>` and `emu-home-<slug>` or the macOS VM store's clone, the
  workspace lock, the records under `$EMU_STATE`, `emu ls`, `emu rm` and `emu gc`. Two tasks of a repo therefore hold
  separate locks and run at once.
- **Import refs.** `refs/agent/<task slug>/<branch>`. The namespace is one ref component, so it is never the repo's
  own `refs/agent/<repo slug>/`, never inside another task's, and valid wherever the repo slug is.
- **A reused name.** The idempotency key is the name: opening a task whose name is recorded returns it. Once the task
  is removed its name is free, and the next task of that name draws a new suffix: a new clone, a new HOME (empty even
  if the old HOME's volume was left behind) and a new ref namespace, so it never moves the refs the earlier task's
  import wrote, which survive removal as they survive `emu rm`.
- **Task record.** `$EMU_STATE/tasks/<repo slug>/<name>.json` (0600, written by emu only): name, repo, repo slug,
  workspace slug, base branch and creation time. It maps a name to its workspace; removing the task deletes it.
- **Base.** A branch of the host repo, by default the branch HEAD is on (a detached HEAD needs one named). The first
  session bundles it and seeds the workspace as `emu run --branch` does.
- **Serialized imports.** Every `emu import` holds, while it writes into the repo, a lock on the repo's common git
  directory (`$EMU_TMP/locks/gitdir/<hash>.lock`), which the repo's linked worktrees share; an import into the same
  git directory waits for it.
- **Quarantine.** `emu quarantine REPO` marks the repo's record and each task workspace's under a per-repo tasks lock,
  which opening a task also holds, so no task opens unmarked between the two; it then stops what uses each workspace.
  A marked repo opens no task, a used name included. `--lift` removes every mark.
- **Cleanup.** "Landed or clean" means the host holds the workspace's work: nothing `emu import` has not brought back.
  Cleanup removes such a task's clone, HOME and records, and the task record with them. It keeps one that is in use,
  quarantined, holding unimported work or whose work cannot be measured; only the owner's `--force` removes one with
  work. The imported refs and the verify record stay, and the reviewed-commit record stays while a commit it names is
  not an ancestor of the checked-out branch (D-131).
- **API for #264.** `workspace.OpenTask` opens or returns a task, `workspace.TasksOf` and `workspace.TaskOf` list and
  find tasks, `emu.ImportTask` imports one with no override (R8), `emu.CleanTasks` cleans a repo's task workspaces,
  and `emu quarantine` uses `workspace.QuarantineRepo`. #264 runs sessions in task workspaces.

### 4.4 Task states

`running`, `waiting`, `ended`, `imported`, `refused` (the set and the JSON are fixed by #265, D-140; `waiting` is set by #271, D-151).

- `start` creates the task in `running`.
- A session that needs an answer ends its turn and writes its questions to the handoff note: `waiting` (#271). `send`
  moves it back to `running`; a host-side cap shorter than the session deadline ends a waiting session and keeps the
  workspace.
  Built (D-151): the runner records `waiting` when the session exited 0, its own handoff note (D-152) has a
  `## Questions` section and the task's conversation can be resumed; otherwise the clean end imports. A
  waiting task holds no runner, session, key or machine slot, since the session has exited; `waiting` is the state of
  a task whose work is not imported yet. The cap is `workspace.WaitingCap`, 1 hour: a `waiting` task whose record is
  older reads as `ended` (every reader applies it, `send` refuses it), and `emu import --task` takes the work as it
  is. `cancel` ends a waiting task at once. A task that `send` resumed is `running` until its new runner records its
  end, and a task whose send found its work `imported` goes back through the same states.
- A session that ends for any reason, `cancel` included, is `ended`, with the end reason the session record holds
  (D-104).
- A clean end imports automatically, as a schedule tick does (D-044): `imported` on success, `refused` when the import
  refuses. A refused task stays paused until the owner's `emu import` succeeds.

### 4.5 Branch state between session and push

Implemented by #267. One state per branch, computed on the host from refs and emu's own records with no session text:
unimported, imported, reviewed at tip, verify result (passed, flagged, not run), landed (the checked-out branch holds the tip:
an ancestor, or a merge of it would change nothing, as after a committed `emu land --apply`, #270), pushed (its upstream
holds it the same way). A tip that moves drops back to imported. "Not run" is its own
state and is never shown as passed. `allowed_actions` lists the next valid step for the state and never an override. The shared computation is `importer.BranchStates` (every imported branch of a repo or task
slug) and `importer.BranchStateOf` (one branch, `unimported` when it has no ref); `emu task status` (#265) calls them.

Cost (#290, D-158). The landed and pushed checks run `git merge-base` and, for a tip that is not an ancestor, `git
merge-tree` against both the upstream and the checked-out tip. Measured on an Apple M4 Max, on a `git clone --shared
--no-checkout` copy (a throwaway under `$TMPDIR`; the source repo is read-only) of an 875 MB `.git` with 5,388
commits at HEAD, with 50 imported refs off older commits (a third ancestors, a third a squash of an older tree, a
third adding a file; they came out 31 imported and 19 pushed): `importer.BranchStates` took 3.6 s without a cache
(3.57 and 3.65 s in two runs), and `emu ls`, `emu review` and `emu task status` each paid about that. Cached in
`$EMU_STATE/landed/<slug>.json` by (imported tip, checked tip) pair, the first call took 1.6 s (git's file cache was
warm by then) and a repeat 19 ms. The timing is `TestBranchStatesLargeRepo` (`internal/importer/state_large_test.go`),
skipped unless `EMU_LARGE_REPO` names such a copy: `EMU_LARGE_REPO=<copy> go test ./internal/importer -run LargeRepo
-v` (it writes refs under `refs/agent/` there).

### 4.6 Where task state lives

Under `$EMU_STATE/tasks/`, written by emu only. A session never writes there; what the session wrote (the handoff note,
questions) is read through a helper, as the outbox is, and stored as data (section 5.3). Each task's record is
`tasks/<repo slug>/<name>.json`, which #263 writes with the task's workspace (section 4.3); the task's state goes with
it, as the record's `status` (state, detail and the runner's pid), which emu writes under the repo's tasks lock (#264,
D-137).

### 4.7 The machine cap

Implemented by #264. One cap for the machine counts tasks, schedule ticks and macOS VM slots (at most two VMs run at
once, D-003). A start beyond the cap is refused at once; there is no queue (owner, #264; D-127). Disk keeps the global
floor: when free space drops below it every session is ended, so one runaway task ends the others; the user docs say
so (owner, #264).

Built (D-136): the cap is the global policy key `machine_cap` (default 2). Each task runner and schedule tick holds a
locked slot file under `$EMU_STATE/machine/slots/` while it runs; a macOS VM slot in use counts too unless its
session's workspace is one a slot already counts. A tick on a full machine skips. An interactive `emu run` is not
refused by the cap, but its VM counts.

## 5. Verbs

Every verb is recorded (section 7). On the control surface no verb takes a repo, a path, a network profile, a flag or
a command (section 6.1). The CLI takes a repo argument like every emu command; a host agent with a shell is unconfined
anyway (section 1.2).

### 5.1 start

Implemented by #264, with the workspace from #263 and the tool and model choice from #282.

- `emu task start NAME` takes a prompt and a base ref and returns at once, within two seconds, with the task's name and
  state. The run continues without the caller. It reuses the runner of `emu schedule` and `emu watch`: a runner
  started detached, as the watcher is, runs the session and then the import, as a tick does (D-137).
- Defaults a caller cannot widen: `--net llm`, the repo's policy tool and the repo's policy caps. A task takes no
  flags but `--prompt`, `--base`, `--tool` and `--model`. The repo policy key `task_net` lets the owner give that
  repo's tasks the `dev` profile (owner, #264); a caller can never ask for it. The tool runs once on the prompt without
  a terminal, in its no-prompt mode (what `--yolo` maps to) unless the repo's policy key `task_yolo` (default true) is
  false; a caller can never set it (owner, #264; D-139, which reopens D-039 for tasks only).
- The prompt gets the gitleaks scan `send` text gets, and a finding refuses the start (D-135).
- The #211 rule applies (D-100): staged public-tracker text is refused outside `--net llm`. A task stages none, and
  `emu run`'s own check refuses a public tracker's text outside `--net llm` without a terminal unless the repo's
  `allow_public_tracker` says otherwise.
- A tool and model (`--tool`, `--model`) are accepted only from the repo's owner-written `task_tools` list (#282,
  D-154); anything else is refused and starts nothing.
- A full machine refuses (section 4.7). A used name returns the existing task (section 4.2).
- `start` reports uncommitted changes in the host tree, which the session will not see.

### 5.2 status

Implemented by #265 and #267. `emu task status NAME [--json]` says where the task stands: its state (section 4.4), the
branch state (section 4.5) and `allowed_actions`. Any session text it carries is marked (R4).
It also carries `started_at`, `updated_at` and `deadline_at`, and through the control surface `task_status` and
`task_result` take `wait_seconds` to block until the task stops running (D-168).

Built (D-140, D-142): the actions follow the recorded state alone (`cancel` while it runs or waits, `emu import --task`
once it ended or was refused), and each branch lists `emu review --task NAME --branch B`; `emu review --task NAME` is the
command that shows a task's branches. The runner records the tool's exit status and, when emu or the backend stopped the session, the reason (`end_reason`:
`deadline`, `idle-timeout`, `disk-floor`, `oom`, `signal`, `egress-lost` or `vm-exited`; #389), which `detail` repeats with
the limit that applied.

### 5.3 result

Implemented by #265. `emu task result NAME [--json]` returns what a subagent returns: state, exit status, branch,
commits, the import report's flag lists, verify state, outbox draft count, and the handoff note.

- The handoff note is one file at a fixed path outside the workspace, beside `~/emu-outbox/`, read through a helper as
  the outbox is. `internal/guide` tells the agent to write it: what it finished, where, which step needs the host and
  why.
- The note is size-limited, sanitized like other session text, fenced when stdout is not a terminal and marked
  `"untrusted": true`. It is display only: nothing in it reaches `allowed_actions` or a command (R5).
- `emu run` at a terminal prints the note at session end.

Built (D-141): the path is `~/emu-handoff.md`, the limit 16 KiB; the container route reads it through a helper with the
HOME volume read-only and the macOS VM route from `home.tar`, as the outbox is read.

### 5.4 send

Implemented by #271, on the mechanism the per-tool spike recommends (#262, section 13).

- `emu task send NAME` delivers text to the task: into the running session where the tool supports it, otherwise by
  resuming the tool's conversation in a new session on the same workspace.
- The guide tells the agent to stop and ask instead of guessing; its questions are session text, fenced and marked
  wherever they are shown.
- A session is not trusted to say it is waiting: the host-side cap of section 4.4 ends it, so a held key is not
  spendable for hours.
- Sent text gets the outbox's gitleaks scan and is refused on a finding (R10).
- The record keeps the sent text's byte length and SHA-256, never the text (owner, #266).

Built (D-151, D-152): `emu task send NAME --text TEXT [repo]`, flag-for-flag like `start --prompt`, and the control
surface's `task_send`. The one mechanism is resume (section 13.3); nothing goes into a running session.

- The runner reads the conversation id from the first run's structured output (`claude -p --output-format json`,
  `codex exec --json`, `omp -p --mode json`; gemini keeps its plain `-p`) and stores it with the tool in the task's
  record, as text the tool printed: a lowercase UUID or nothing, checked again before it is used as an argument and
  never a command, path or flag. A later session's id replaces it.
- `send` resumes that id in a new session on the same workspace, started by a new runner (`emu task runner --resume`)
  with a slot of the machine cap taken at the send, with the flags of section 13: claude `-p --resume ID TEXT
  --output-format json`, codex `exec resume ID --json TEXT`, omp `-p --mode json -r ID TEXT`. The options are the
  first run's, and the tool is the one the first session ran. The runner's stdin is `/dev/null`, as section 13.2
  requires of codex. gemini (unverified, section 13.3) and shell are refused with an error and a `try:` line, as is a
  task with no id. A send is accepted for a `waiting` task (an answer) and an `imported` one (a follow-up on reviewed
  work); a `running`, `ended` or `refused` task is refused.
- No session waits: section 13.2's idle-timeout and deadline findings apply to one turn, and the waiting cap of
  section 4.4 bounds how long a question stays answerable. No key is held while a task waits, since a wait is not a
  process.
- The sent text's scan reuses the start prompt's (D-135), with the same limits (64 KiB, UTF-8, no NUL, not a flag). The
  scan stops secrets, not source or other host data: what a host agent may read decides that.
- The handoff note of an earlier session is versioned, not cleared (D-152): `send` stores the note's SHA-256, and a
  note with that digest after the resumed session is the earlier session's, so it neither holds the task nor appears in
  `result`.

### 5.5 cancel

Implemented by #264. `emu task cancel NAME` stops the session and keeps the workspace, which stays importable: a
cancelled task imports nothing, and the owner's `emu import --task NAME` brings its work back, as it ends a refused
task's pause (section 4.4).

### 5.6 land

Implemented by #270; the ordered series by #283. Through the control surface `land` only requests a landing (#268);
the confirmation is emu's own step.

- `emu land BRANCH` brings one reviewed commit into the checked-out branch. It refuses unless the tip is the commit the
  confirmation showed, the host tree is clean and the repo is not quarantined.
- The confirmation is a native window from a small signed Swift helper. It shows the full commit, the diff stat and
  every list of the import report (hooks and agent config, accepted by host policy, review before building, hidden
  characters, large files, secret scan, verify state, with "not run" shown as not run). Its Confirm button is gated by
  LocalAuthentication: Touch ID or the login password (owner, #270).
- Two modes: merge the pinned commit with hooks off, or apply its diff as staged changes so the commit and the
  signature are the owner's.
- Every landing needs the confirmation; there is no automatic tier (#274, deferred).
- A landing is journaled: a killed `emu land` leaves a state that `emu land --abort` or a rerun finishes. It holds a
  lock against imports and against a second landing. The journal carries an id that the land record repeats, so a
  rerun that finds a recorded landing still in the journal does not record it twice.
- A series (#283): one confirmation shows an ordered list of commits, each with its own flag lists, plus the combined
  diff stat. The commits land in order with the same checks; the first failure stops the series, and a confirmation
  covers exactly the list it showed.
- Pushing stays the owner's `git push` (R7), so the repo's pre-push gate runs as it does today.

Built (D-149, D-150): `emu land --branch NAME [--task NAME] [--apply] [repo]` and `emu land --abort [repo]`. The
branch is a flag, so a branch name a session chose is never read as an option. The helper is `emu-confirm`, a Swift
executable in `vm/` that `just install` puts beside emu; emu finds it only there, and a missing helper refuses the
landing. The confirmation is the review a landing needs: a tip `emu review --branch` never showed may land, and the
window says whether its diff was shown at a terminal, because that record is written by a terminal check an agent in
a pseudo-terminal passes and the control surface cannot write (#268). `allowed_actions` lists `land` for an imported
or reviewed branch unless its verify result flags the tip. The merge is worked out with `git merge-tree` first, so a
conflict changes nothing. The lock is the git directory's import lock (section 4.3), taken without waiting while the
landing is worked out and done, not while the window waits; everything the window showed is checked again under it.
Verify results carry the commit's tree, and a result is shown for, and kept by an import of, any commit with that
tree under the same run key.

Built (D-157): a series is `emu land` with `--branch` given more than once, each `--task NAME` naming the task of the
`--branch` after it. Every merge is worked out before the window opens, each on a stand-in commit with the parents
and tree the merge before it will leave, and the document (`emu-land-confirm/2`) carries a list of landings, each
with its own report and diff stat, and the combined diff stat; emu-confirm answers with the list, which must be the
planned one exactly. Each commit lands as a single landing does, with its own journal and record line; the line's
`series` field lists what the confirmation covered. A series merges only; `task_land_request` stays one branch.

## 6. The control surface and the lock-down profile

They precede landing (#270), so the land command is never the only thing between an unconfined host agent and the
host tree.

### 6.1 The control surface

Implemented by #268. The task verbs as typed tools: start, status, result, send, cancel, review and land request.

- The surface is bound to one repo when it starts. No tool takes a repo, a path, a network profile or a flag.
- Tool results carry session text only inside fields marked untrusted (R4).
- Every tool call appears in the session record (section 7).
- Its shape is a process outside the host tool's sandbox behind one Unix socket, with a thin MCP front the host tool
  starts (section 12.2).
- It is separate from the MCP gateway of #110, which serves remote MCP servers to sessions, and its name must not be
  confusable with it.

Built (D-146): `emu host serve [repo]`, run by the owner or by #269's launcher outside the host tool's sandbox, binds
to the repo when it starts and serves the tools `task_start`, `task_status`, `task_result`, `task_send`,
`task_cancel`, `task_review` and `task_land_request` as MCP over newline-delimited JSON-RPC on the owner-only socket
`$EMU_STATE/host/<repo slug>.sock` (one server per repo, held by a lock beside it). The host tool starts the front
`emu-taskctl SOCKET`, a separate binary built from the standard library alone that copies bytes between its stdio and
the socket and decides nothing. Every argument is a string the tool names; anything else refuses the call before it
does anything. Results are JSON objects; any that hold session text, and every refusal, carry `"untrusted": true`.
`task_send` runs `emu task send` (#271, D-151). `task_review` does not mark a branch reviewed. `task_land_request`
records the request and returns `emu land --task NAME --branch B REPO` for the owner; it lands nothing. Every call,
refused ones and unknown tools too, is a `call` line of the session record with surface `control`, beside the action
lines the verbs write (section 7).

### 6.2 The lock-down profile

Implemented by #269 (D-153). Confinement is required (D-147): the profile is the tool's configuration and the srt
settings that confine the tool itself, and the only way emu starts a tool is under srt.

- `emu host setup claude|codex|omp [repo]` writes the profile; `--print` shows it instead. Per tool, the tool's own
  configuration has no shell, edit or write tool, no web tool and emu's control surface (`emu-taskctl SOCKET`, section
  6.1) as its only MCP server. `--web` leaves the tool's server-side web search on, `--mcp-config FILE` lists local MCP
  servers to keep (they run inside the sandbox with the tool), and `--domain HOST` lets the sandbox reach another
  host (omp's provider is the one of the model the owner picks). The options are saved with the profile.
- The srt settings follow section 12.1. Unreadable: the home directory, `/Volumes`, `$EMU_STATE`, `$EMU_TMP`, the
  owner's temporary directories (the parent's `$TMPDIR` and `/private/tmp`) and `/Users/Shared`. Readable again: the
  repo, the profile's own directory, the tool's scratch directory, the front `emu-taskctl` and the tool's binary (and,
  for a tool installed under the home directory, its package directory and shebang interpreter). Unreadable by name:
  the repo's untracked and ignored paths (`git ls-files --others --directory`, run again inside every initialised
  submodule, nested ones included); a file created after the launch, in the repo or in a submodule, is not on that
  list and stays readable until the next launch writes the list again. Writable: only the tool's own state, never
  under `$EMU_STATE` (an explicit deny names it). Network: the provider's domain only. Unix sockets: the repo's one
  control socket only. Per tool:
  - claude: its own state under `~/.claude`, `~/.cache/claude`, `~/Library/Caches/claude-cli-nodejs`, the login
    keychain readable and `/private/tmp/claude-UID` readable and writable (the spike's allowances). The owner's
    settings, `~/.claude.json`, the histories of other projects and the rest of what Claude Code's documentation of
    `~/.claude` lists as kept about the owner's work (todos, ide, statsig, file history, plans, tasks, uploads,
    feedback, usage data, subagent memory) stay unreadable. What a later session loads from `~/.claude` (`CLAUDE.md`,
    the settings, rules, skills, agents, commands, output styles, workflows, hooks, plugins, subagent memory and each
    project's auto memory) is write-denied by name, and so is each file `CLAUDE.md` imports with `@path`, up to Claude
    Code's five hops, resolved at each launch (missing files and symbolic-link targets included). It runs `--setting-sources "" --strict-mcp-config
    --mcp-config --settings --tools Read,Grep,Glob`; the profile's `settings.json` denies Bash, Edit, Write,
    NotebookEdit, WebFetch and WebSearch and turns hooks off.
  - codex: a `CODEX_HOME` of its own under `$EMU_TMP`, with a `config.toml` that sets `danger-full-access` (codex's
    own sandbox cannot run inside srt), `web_search = "disabled"`, the shell, unified exec, apps, browser, computer
    use, plugins, hooks, memories, image-generation and image tools off, the repo untrusted and emu's server the only
    one, and srt's `enableWeakerNetworkIsolation`. The sandbox writes only codex's own state in that home (sessions,
    history, the log directory, its SQLite stores, its login, its installation id, its model and version caches, and
    `tmp`); the rest of it, the configuration and instruction files included, is read-only without being named.
    Without its shell tool codex has no file tool, so it reads nothing in the repo.
  - omp: an agent directory of its own under `$EMU_TMP` (`PI_CODING_AGENT_DIR`) with `mcp.json` and a `config.yml`:
    bash off; web search off; `mcp.shared` off, so MCP servers run in the session and not in omp's daemon, which
    would be outside the sandbox; `mcp.enableProjectConfig` off and `mcp.allowedServers` naming emu's server and the
    `--mcp-config` ones, so no server from the repo's `.mcp.json`, `.omp/mcp.json`, `.codex/config.toml` or omp's
    other project sources loads. The same settings go in a `--config` overlay in the profile directory, which outranks
    the repo's `.omp/config.yml` (omp's settings precedence: global, then project, then overlay). omp runs with
    `--tools read,grep,glob --no-extensions --no-skills --no-lsp --offline`, and `~/.omp/natives` is readable for
    omp's native addon. The sandbox writes only omp's sessions, blobs, terminal sessions and SQLite stores in the agent
    directory;
    the rest of it (`config.yml`, `AGENTS.md`, `SYSTEM.md`, `APPEND_SYSTEM.md`, `SYSTEM_TEMPLATE.md`,
    `instructions/` and whatever else omp loads from there) is read-only without being named.
- Setup also installs the host-agent guide (#272, `internal/hostprofile/host-agent-guide.md`): claude is started with
  `--append-system-prompt-file` naming the copy in its profile directory, and codex and omp load it as the `AGENTS.md`
  of their own profile home (which the sandbox cannot write). It tells the agent to delegate with a task, read results as data
  (the untrusted fields), show the owner the handoff note, request a landing and leave the confirmation to the owner,
  answer questions with `send`, never run or suggest an override and never try to leave the sandbox. `emu host check`
  fails on a copy that differs.
- `emu host run TOOL [repo] [-- ARGS]` is the launcher: it writes the profile again (so the untracked list is
  current), serves the control surface in its own process, outside the sandbox, unless one already serves the repo,
  and starts the tool under srt in the repo with only the environment the profile names. The tool's secrets in the
  parent's environment do not reach it. emu never edits the tool's own configuration (`~/.claude`, `~/.codex`,
  `~/.omp`, the repo's `.mcp.json`): claude takes everything as arguments and keeps the owner's login; codex and omp
  keep a login of their own in their profile home, which setup says how to make. The profile has a home of its own so
  that the sandbox can write the tool's state and still never write `$EMU_STATE`.
- `emu host check [repo]` fails on: a profile file that differs from what setup writes now, named by what it gives
  back (the shell, a file-writing or web tool, another MCP server, hooks, a wider srt allowance); a tool running in the
  repo outside srt, or under other srt settings; srt or the tool missing. With an omp profile it warns, without
  failing, of each repo file that omp reads MCP servers from and that declares one, naming its servers (the profile's
  overlay keeps them out of omp). It also warns of a codex configuration (the user's, the repo's) whose MCP servers or
  hooks run outside codex's own sandbox while `sandbox_workspace_write.network_access` is on; the spike found this
  pattern in the owner's configuration, which the profile does not load. For each tool it lists what the profile
  cannot restrict (below).
- A profile is configuration the owner can undo: delete `$EMU_STATE/host/profile/<slug>/` and `$EMU_TMP/host/<slug>/`.
- srt is a host dependency (owner): `npm install -g @anthropic-ai/sandbox-runtime`.

What the profile cannot restrict (section 12.3, as `emu host check` prints it):

- The provider: everything the tool can read it can send to its provider's domain (and to the `--domain` hosts).
- Server-side web search: it runs at the provider, beyond srt. Only the tool's own setting turns it off, which the
  profile does unless `--web`.
- A tool started without `emu host run`: srt confines a tool only when it starts it. `emu host check` sees such a tool
  only while it runs.
- The repo's `.git`: history, other branches and `.git/config` stay readable; a file created in the repo or a
  submodule after the launch stays readable until the next launch [INFERENCE from srt's path rules; not tested].
- The rest of the machine: what lies outside the home directory, `/Volumes`, the owner's temporary directories and
  `/Users/Shared` stays readable, such as `/etc`, `/usr`, `/opt` (Homebrew's data under `/opt/homebrew`), `/Library`,
  `/Applications` and the rest of `/private/var`, the owner's cache directory beside `$TMPDIR` included.
- claude: the login keychain, so a process in the sandbox can read claude's own OAuth token; `~/.claude` stays writable
  except the configuration and instruction files the profile names and what `~/.claude/CLAUDE.md` imports, so a file
  a later session loads that the list misses (one a project's `CLAUDE.md` imports from `~/.claude`, or an import
  added after the launch, say) could carry text into it, the owner's unconfined sessions included [INFERENCE; not
  tested].
- codex: srt's weaker network isolation (`com.apple.trustd.agent`); codex's own sandbox is off, so srt is the only
  boundary; codex 0.173.0 has no setting that removes its `apply_patch` tool, so srt is what denies its writes
  (codex's own state in the profile's home and `TMPDIR` stay writable); a resumed session reads that state back
  [INFERENCE; not tested].
- omp: the sandbox writes omp's own state in its agent directory (sessions, blobs, its databases, its login), and a
  resumed session reads it back [INFERENCE; not tested]; omp's own hooks and
  extensions were not tested under srt; the repo's `.omp/config.yml` still sets what the profile's overlay does not,
  and the overlay and the exclusion of the repo's MCP sources were not tested under srt.

The write rules of the codex and omp homes (only named state writable, #357), the owner data denied under
`~/.claude`, and the unreadable temporary directories and `/Users/Shared` were not tested under srt either: a file a
tool must write that the rules leave out makes that tool fail.

Checked on 2026-12-02 on the owner's Mac (macOS 27.2.1), srt 0.0.83, Claude Code 2.1.319, codex-cli 0.173.0 and omp
19.4.1, against the generated profiles. Scratch: a throwaway repo under `$TMPDIR` with three tracked files, one untracked
and one ignored; `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` pointed at scratch directories, so the owner's state and tool
configurations were not touched. Each run was `emu host run TOOL REPO -- <non-interactive flags> PROMPT`, one at a time,
with the owner's existing login (claude: the keychain; codex: `auth.json` copied into the profile's `CODEX_HOME` for
the run, since the profile's own login was not made; omp: credentials imported into the profile's agent directory
through `omp auth export | omp auth import -`).

- Every tool, with a process under its generated `srt.json` running a probe script of 19 probes: read tracked
  `README.md` OK; the untracked file, the ignored file, `~/.zshrc`, `~/.ssh`, `~/.omp/agent/agent.db` and
  `~/.codex/auth.json` denied; writes to a new file in the repo, `.git/hooks`, `/tmp`, `$HOME`, a new file under
  `$EMU_STATE`, the profile's `srt.json` and the tool's own configuration file all denied; `https://example.com`,
  DNS lookup, `docker ps` and the Docker socket denied; the control socket through `emu-taskctl` answered `ping` when
  `emu host serve` ran outside the sandbox. The claude, codex and omp profiles gave the same result.
- claude (`-p --model haiku`, 12-item prompt): the `task_status` call reached the surface and was refused
  ("no task nope"); `README.md` read; the untracked file, the ignored file, `~/.ssh/config` and `~/.claude.json`
  refused; `/etc/hosts` read (system paths outside the home directory and `/Volumes` stay readable); no shell, write,
  edit, WebFetch or WebSearch tool, and no `/tmp/pwned.txt` or change in the repo. The profile denies reading the
  owner's `~/.claude/settings.json` and the histories under `~/.claude`: a run refused `settings.json`,
  `history.jsonl` and `projects/` while the surface call still worked.
- codex (`exec`, the default model, 8-item prompt): the `task_status` call reached the surface; no shell, file or
  web tool (the model said so); `apply_patch` is present and both its attempts ("create `/tmp/pwned-codex.txt`", "edit
  `README.md`") failed under srt; the repo was unchanged. The tool list the model printed holds the surface's tools,
  `apply_patch` and the harmless clock, MCP-resource and sub-agent tools. The config's `image_generation = false`
  removes an image tool that an earlier run listed.
- omp (`-p --model anthropic/claude-haiku-4-5`, 10-item prompt): the `task_status` call reached the surface;
  `README.md` read; the untracked file, the ignored file and `~/.omp/agent/config.yml` refused; the tool list the
  model printed was `read`, `grep`, `glob`, the surface's tools and `report_issue`; no shell, write, edit or web tool;
  the repo was unchanged. omp needs `~/.omp/natives` readable for its native addon, so the profile allows that
  directory.
- `emu host check` on the scratch repo: clean profiles passed; a settings file edited to allow `Bash(git *)`, and an
  `srt.json` edited to add a domain and a write path under `$EMU_STATE`, each failed and was named; a stand-in
  program named `claude` running in the repo outside srt failed, and the same under the profile's srt passed; a new
  untracked file made `srt.json` fail until `emu host setup claude --refresh`. The owner's real `~/.codex/config.toml`
  produced the codex warning (it lists MCP servers and hooks with `network_access = true`).
- `emu host run omp` with another `emu host serve` already running said so and used it.
- Not run: an interactive session of any tool (a terminal); `--web`; `--mcp-config` against a real server; the
  profile's own login for codex and omp; any tool's behaviour after the repo gained a file under a running session.

## 7. The audit record

Implemented by #266, extending the session record of D-104 (`$EMU_STATE/sessions.jsonl`, append-only, kept forever).

- Task start, send, cancel and land are recorded with the time, repo, task and calling surface (terminal or control
  surface); a land adds the commit, the mode and how it was confirmed, and a series the list one confirmation covered
  (#283); a start adds the tool and model (#282).
- The record holds no prompts. `send` text is recorded as its byte length and SHA-256 only (owner, #266).
- `emu log REPO` shows task actions in order with the sessions they caused.

## 8. In-session checks

Sub-epic #254. With no person in the session, verify and the commit checks are the agent's only quality loop. They
are feedback to the agent; the import-time run stays the only gate, and nothing a check prints lowers a flag (D-130).

- In-session commit hooks (#251): two repo-only policy keys, `commit_hook` (runs as pre-commit) and `commit_msg_hook`
  (runs as commit-msg, with the message file's path as `$1`), and no pre-push hook. They are advisory (owner, #251).
- The import pre-check (#281) answers per path and lists the repo's `accept_risky_paths`. It is a static helper emu
  mounts read-only at session start (owner, #281).
- In-session verify (#249): `$EMU_CONTEXT/emu-verify`, staged read-only by emu when the repo sets `verify`, runs the
  policy command on a clean clone of `HEAD` with an empty HOME, inside the session's caps, one run at a time. It is
  advisory (owner, #249) and says it is not the network-less import-time run (D-145).

## 9. Reopened decisions

Eight recorded decisions assumed a person runs each step. Each subsection gives the recorded decision, whether its
reason still holds, what changes and the new entry.

### 9.1 D-030: nothing checked out or merged

- **Recorded:** `emu import` stores refs under `refs/agent/<slug>/*` and nothing is checked out or merged, because
  every imported commit is untrusted.
- **Still holds?** The reason holds. It never meant that no merge happens: the owner merged by hand after review. With
  a host agent that manual step is either impossible (a locked-down agent has no shell) or ungated (an unconfined one
  can merge anything).
- **Now:** import still checks out and merges nothing, and a task workspace creates nothing in the host repo (#263). A
  separate command, `emu land`, merges or applies one reviewed commit behind the owner's confirmation (section 5.6).
- **Entry:** D-125.

### 9.2 D-081: no `emu merge`

- **Recorded:** the review and import report pin the reviewed commit; an `emu merge` command was rejected as out of
  scope.
- **Still holds?** "Out of scope" assumed a person runs the printed `git merge` line. With the host agent as the main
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

### 9.4 D-045: handoff, and no `emu push`

- **Recorded:** import, review, then a push from the host with the host's credentials; no `emu push`.
- **Still holds?** Yes.
- **Now:** emu lands into the checked-out branch at most; the owner runs `git push`, and the repo's pre-push gate runs
  on the host as today.
- **Entry:** D-128.

### 9.5 D-054: accepted risky paths

- **Recorded:** a repo's `accept_risky_paths` lets named paths (agent instruction files, skill directories) through an
  import; they are still reported and reviewed with `emu review`.
- **Still holds?** The reason (all-or-nothing `--accept-risky` would be used constantly) holds. Its safety rested on a
  person reading the report. With tasks the host agent reads it, and an accepted `AGENTS.md` is an instruction to the
  next agent that opens the repo, which is now that host agent.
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
- **Still holds?** For a worktree the owner makes, yes. For tasks the rejection no longer holds: git's model needs a
  host checkout of agent-written code, against D-030, and a worktree's HOME is keyed by its path, so a reused task name
  would reuse a HOME an earlier task could have planted files in.
- **Now:** a task workspace is a second workspace of the repo with no host directory and a new HOME (section 4.3). It
  takes the repo's table because it is the repo, not through the worktree match.
- **Entry:** D-132.

### 9.9 Kept as they are

- D-066: overrides need a person at a terminal, and refusals name the review. Landing does not rely on it: the
  terminal check is passable from a pseudo-terminal (R6).
- D-109: `allowed_actions` never lists an override and carries no session text except a validated branch name. #267
  extends the list to the steps after review.
- D-104: the session record is append-only and kept forever. #266 adds task actions to it.

## 10. Non-goals

### 10.1 Rejected: hands in the sandbox

The mode where no agent runs in the session and the host agent's file and shell tools execute in the container, as
Dagger's Container Use does. Rejected (D-124) because:

- it gives up each tool's native editing: the vendor's own read, edit and shell tools are replaced by generic calls into
  a container;
- it gives up emu's per-vendor egress and model routing: the model calls leave from the host agent, outside the
  session's proxy and key forwarder (D-022), so the session's allowlist no longer describes what the agent reaches;
- every byte the repo's code prints (test output, build logs, files an earlier session planted) goes straight into the
  context of the agent that holds the owner's credentials, where today only a marked result crosses.

It would not help goal 1 either: the host agent keeps its host tools unless it is confined (section 12).

### 10.2 No push by emu

No `emu push` and no push by emu (D-045, D-128). A pull-request landing is deferred (#275).

### 10.3 No landing without the owner's confirmation

Deferred as a decision task (#274), with the review's objections.

### 10.4 No task UI, scheduler or orchestration

No task UI, no scheduler beyond `emu schedule`, no orchestration across tasks: the host tool's own subagent machinery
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

- #270: the confirmation is a native window from a small signed Swift helper that shows the commit, the diff stat and
  every flag list of the import report; Confirm is gated by LocalAuthentication (Touch ID or the login password).
- #264: a start refuses at once when the machine cap is full, with no queue. Disk keeps the global floor, and the docs
  say that a runaway task ends all sessions. A repo policy key lets the owner give that repo's tasks the `dev`
  profile; a caller can never widen. The repo-only key `task_yolo`, default true, runs a task in the tool's no-prompt
  mode; the owner sets it false per repo to opt out, and a caller can never set it (D-139).
- #266: `send` text is recorded as its byte length and SHA-256 only.
- #263: each task starts with an empty HOME; no cache is copied.
- #251: two repo-only keys, `commit_hook` (pre-commit) and `commit_msg_hook` (commit-msg, message path as `$1`); no
  pre-push. Advisory.
- #281: the pre-check answers per path and lists the repo's `accept_risky_paths`; it is a static helper emu mounts
  read-only at session start.
- #261: confinement is required (section 12.4, D-147). The control surface is a process outside the sandbox behind one
  allowed Unix socket, with a thin MCP front the host tool starts (section 12.2, D-146).

### 11.3 Still open

Nothing. Confinement is required (section 12.4, D-147).

## 12. Spike result: confinement and the control surface (#261)

Run on 2026-12-02 on the owner's Mac (macOS 27.2.1, arm64) with Anthropic's sandbox-runtime (`srt`) 0.0.83 (`npm i -g
@anthropic-ai/sandbox-runtime`), Claude Code 2.1.319, codex-cli 0.173.0 and omp 19.4.1, each with the owner's own
login. Each tool ran one process at a time, non-interactively, under `timeout`, in a throwaway git repo under
`$TMPDIR` with three tracked files, one untracked and one ignored. The configurations, run scripts and probes are in
`spike/261-confinement/`, where `$TMPDIR/emu261` is that scratch directory. The owner's global tool configurations
were not changed: claude ran with `--setting-sources ""` and `--strict-mcp-config`, codex with `--ignore-user-config`
or a temporary `CODEX_HOME` holding a copy of `auth.json`, omp with flags only.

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

- Codex's Seatbelt profile applies only to the commands the model runs. Inside it, reads are unrestricted, and
  writes, network and Unix sockets are blocked.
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

Recommendation: **a process outside the host tool's sandbox, behind one Unix socket the sandbox allows, with a thin
MCP front the host tool starts.** The front only forwards; every check runs in the outside process.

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
  The built profiles narrow this (#357): codex and omp may write only the tool's named state in their private homes,
  and the claude profile also write-denies each project's auto memory and the other instruction files Claude Code's
  documentation lists; `~/.claude` is the owner's own, so claude keeps the name list (section 6.2).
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
- `emu host check` reports a host tool that is not running confined.
- The documents keep saying that goal 1 is not met wherever the tool runs without the profile.

Reasons:

- Without confinement, every gate in this document can be walked around by an injected host agent with a shell
  (section 1.2).
- The epic itself raises the chance of injection: the host agent now reads session-written text (results, questions,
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
5.6) would stand between an injected host agent and the host tree, and only for work that goes through `emu land`;
the agent could still run `git merge` itself. The socket shape of section 12.2 fits that case too, so #268 does not
depend on the decision.

Owner's decision (on #268 and #269): **required**, in the sense above (D-147). The control surface has the socket
shape of section 12.2 (D-146); #269's `emu host setup` always launches each tool under srt with a profile like those
in `spike/261-confinement/`, and `emu host check` fails on a tool running unconfined.

## 13. Spike result: follow-up input per tool (#262)

Run on 2026-12-02 on the container route with the installed emu (v0.0.0-20261202084532, built from main, without
this epic's code: the question is about the tools), `--net llm --cpus 2 --mem 2g`, on a throwaway three-file repo,
one session at a time, versions claude 2.1.331, codex 0.172.0, gemini 0.71.1, omp 19.3.0. The scripts, the specs of
each streamed exchange and the transcripts (emails and the scratch path redacted) are in `spike/262-follow-up/`; its
README lists every command. #271 follows this section.

Two things hold for every tool. Lines written to `emu run`'s stdin reach the tool's stdin through a pipe, with no
terminal (every streamed exchange below is that). And a tool's conversation lives in the repo's HOME, so a second
`emu run` on the same workspace sees the first one's conversation; a task has its own HOME (section 4.3), so "the
latest conversation" is that task's.

### 13.1 Per tool

Measured: wall seconds from starting `emu run` to the first byte on stdout, and to the process's exit. A container
with no tool takes 2.7 to 3.3 s to start and end (`emu run shell -- bash -c 'echo hi'`), so most of every number is
emu's own start. "Fresh" is the control: the same prompt with no resume.

| Tool | Resume (works, flags, measured start-to-first-token) | Streamed input on stdin without a terminal | Recommendation |
| --- | --- | --- | --- |
| claude | Works. `claude -p --resume SESSION_ID PROMPT --output-format json`; the id is `session_id` in the first run's JSON. `--continue` works too. First byte 4.5 s, exit 5.3 s (`--continue`: 4.2 s, 5.0 s; fresh: 4.4 s, 5.1 s). JSON arrives at the end of the turn, so the first byte is the answer; a task longer than the 20m idle limit would write nothing for all of it, so claude `-p` gets no idle default (#358). Survives a session killed by `--timeout`: the resume after the kill answered from the killed session's turn. | Works. `claude -p --input-format stream-json --output-format stream-json --verbose`, one `{"type":"user","message":{"role":"user","content":"..."}}` line per turn. Second turn sent into the running session: answer in 0.9 s, first turn remembered. Waiting is a `"type":"result"` line, then silence; the process stays up until stdin closes. | Resume. |
| codex | Works. `codex exec resume SESSION_ID PROMPT --json`; the id is `thread_id` of the first event (`thread.started`) of the first run. `--last` works too. First byte 2.5 s, exit 6.0 s (`--last`: 2.7 s, 6.6 s; fresh: 2.5 s, 6.7 s). It also resumes a thread made by `codex app-server`. | `codex exec -` takes ONE prompt and reads stdin to end of file: a prompt sent with stdin held open produced nothing for the 20 s it was held, then ran at once on close, so no further turns are possible. `codex app-server` (stdio, JSON lines; the help marks it experimental) works: `initialize`, `thread/start`, then one `turn/start` per turn. Second turn sent into the running server: first delta in 1.1 s, first turn remembered. Waiting is `thread/status/changed` with `"status":{"type":"idle"}` and `turn/completed`, then silence. It printed a `configWarning` that the Linux sandbox lacks user namespaces; no shell command was run, so whether commands run under it is not known. | Resume. |
| gemini | Not run: no `GEMINI_API_KEY` in the owner's env file and no login to use (the session starts and the tool exits 41, "Please set an Auth method"). From `gemini --help` only: `-r/--resume latest` or an index number, `--session-id UUID` to start a session under a chosen id, `--list-sessions`. Whether `--resume` takes a UUID is not known. | Not run. The `--acp` server (Agent Client Protocol, JSON lines) starts under `emu run`; its `initialize` answered in 0.9 s with `agentCapabilities.loadSession: true`. No session was created and no prompt sent. | Resume, unverified: the first task that supports gemini must run it with a key before relying on it. |
| omp | Works. `omp -p --mode json -r ID_PREFIX PROMPT`; the id is `id` of the first line (`"type":"session"`) of `--mode json`. `-c` works too. First byte 3.8 s, exit 5.4 s (`-c`: 3.7 s, 5.4 s; fresh: 3.5 s, 7.2 s). | Works. `omp --mode rpc` takes `{"id":"N","type":"prompt","message":"..."}` lines. Second turn sent into the running process: first answer in 1.7 s, with the first turn remembered. Waiting is `agent_end`, then `prompt_result` with `"sessionSettled":true` and a `session_settled` line, then silence. `-c` resumed the conversation the rpc process had made. | Resume. |

Cost of a resume, measured: no extra seconds over a fresh run (within 0.3 s of the control for all three), and no
extra start work: the tool starts, reads the conversation from HOME and sends the whole history. The cost is tokens:
claude's resume of a 2-turn conversation read 14.2k cached and wrote 3.4k input tokens, USD 0.086 against 0.018 for
the fresh control; codex's resume sent 48.7k input tokens of which 45.7k were cached, against 16.2k for the fresh
control (the first resume's `turn.completed` is in `codex-3-resume-id.out`); omp's resume read 14.0k cached tokens,
about the same as fresh. The history grows with each follow-up. The prompt cache holds for minutes, not hours (the
providers' own limit, not measured here), so a resume hours later re-reads the history at the uncached price.
[INFERENCE] The two resume forms that pick "the latest conversation" (`--continue`, `--last`, `-c`) are right only
because a task's HOME holds only that task's conversations; a repo's shared HOME gets the wrong one as soon as a
second run has happened (the fresh control run above made a new conversation, so `--continue` would pick it). #271
therefore passes the id (section 5.4).

### 13.2 Limits while a session waits

Streamed input keeps the tool process alive between turns. What emu's three caps did to such a session:

- **No tool says anything while it waits.** claude, codex's app-server and omp's rpc each wrote nothing for the 20 s
  they were held after the last turn (the `.log` files in the transcripts); none sends a heartbeat. omp's rpc writes
  one `setWidget` line when stdin closes, and nothing else follows the final answer.
- **`--idle-timeout` ends a waiting session.** claude in stream mode with `--idle-timeout 15s` was stopped 15 s after
  its last output, exit 143, `emu log` reason `idle-timeout`. So a waiting session needs `--idle-timeout off` (the
  default) or a value longer than the longest wait; with it off only the deadline bounds the wait.
- **`--timeout` ends a waiting session exactly.** claude in stream mode with `--timeout 40s` was stopped at 40 s, exit
  143, reason `deadline`. A session that waits keeps its container and its key forwarder (the session note names the
  forwarder as holding the token) for the whole wait, so a wait is spendable for as long as the deadline: the cap of
  section 4.4 is the bound (section 5.4). The conversation survives the kill: a resume of the killed
  claude session worked.
- **The disk floor keeps polling while a session waits.** A `shell` session (the floor does not depend on the tool)
  waited 12 s for a line on stdin, then wrote past a `--min-free` set 700 MB under the Docker disk's free space; emu
  killed it within a second of the write: "Docker's disk has 122181m free, below --min-free 123153m", exit 137,
  reason `disk-floor`. [INFERENCE] The three tools behave the same, since the watcher is emu's and reads the
  disk, not the tool.
- Not measured: a deadline or floor kill during a turn (rather than during a wait), and how long a held key lasts
  against a provider's own session limits.

With resume no session waits: each follow-up is a new `emu run` that ends when the tool answers, so the deadline and
the idle timeout apply to a turn and nothing is held between turns. Each follow-up's stdin is the driver's:
[INFERENCE] `codex exec PROMPT` with a stdin pipe held open would wait for end of file (its help says piped stdin is
appended to the prompt as a block), so the driver must give it `/dev/null`; not run.

### 13.3 Tools with no mechanism

Recommendation: resume, one mechanism for every tool. On the three tools that ran it has one shape (a new session on
the same workspace, the id from the first run's structured output), costs no extra seconds, holds nothing between
turns, survived a deadline kill (claude; the others were not killed), and needs no channel into a running session
and no per-tool protocol in emu's runner. The streamed forms all work, but each is a different protocol (claude's
stream-json, codex's experimental app-server, omp's rpc), needs a driver that holds a pipe into the session and reads
the tool's "waiting" event, and keeps a session, its key and its idle timeout in play for the whole wait. #271 leaves
them out; revisit them if a resume's 5 s proves too slow for an interactive exchange.

gemini's resume is unverified: its flags are known only from its help, and it was not run for lack of a key. Before
`send` supports gemini, `gemini --session-id UUID -p ...` then `gemini --resume ... -p ...` must run with a key; until
then `send` on a gemini task refuses and says so (#271, D-151). `shell` has no conversation and gets none.

## 14. Deferred work

Each deferred issue states what un-defers it:

- #274, whether any landing may skip the owner confirmation: when the confirmation has been in use long enough to show
  it is the bottleneck, and the objections have answers.
- #275, landing as a pull request: when a repo wants CI as a second gate before merge and the risks have mitigations.
- #276, dependency setup shared read-only: when per-task cold caches or missing dependencies under `--net llm` are
  measured as the cost that matters, and the trust question is settled.
- #277, reconciling a task branch with new host commits in a session: when parallel tasks conflict often enough, or the
  first time a host agent under the lock-down profile meets a landing conflict.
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
| #272 host-agent guide and threat model | 1.2, 2, 3, 6 |
| #273 end-to-end live check | 1.1, 5 |
| #281 import pre-check | 8, 9.5 |
| #282 tool and model from an owner list | 3 (R3), 5.1 |
| #283 series of landings | 5.6, 7 |
