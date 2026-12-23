# Session record, transcripts and quarantine

emu records what ran in each repo's workspaces and what came out, and keeps a copy of each session's agent transcripts. `emu quarantine` stops a suspect repo's sessions and
freezes its workspaces without deleting anything. [incident-response.md](../incident-response.md) puts these commands in
the order to use them.

```sh
emu log [--json] [repo]              # what ran in the repo's workspace and its task workspaces, and what came out of it
emu transcripts ls [--json] [repo]   # the repos with archived transcripts, or one repo's snapshots and their files
emu transcripts rm [--force] REPO    # delete a repo's archived transcripts, after asking
emu quarantine [repo]                # stop its sessions and freeze its workspaces; deletes nothing
emu quarantine --lift [repo]         # after asking, at a terminal only
```

## The session record

`emu run`, `emu import`, `emu outbox --file` and `emu quarantine` append to `$EMU_STATE/sessions.jsonl`. The file has
mode 0600 and is kept forever, never rotated. It holds one JSON object per line. Each line is written in one `O_APPEND`
write, so lines from concurrent emu processes never interleave.

Every line has `event` (`start`, `end`, `import`, `outbox`, `quarantine`, `lift`, `task`), `time`, `repo` and `slug`.
Each event adds its own fields:

- `start`, written once the backend starts the tool: `session` (the container's name, or the macOS VM clone's),
  `tool`, `route` (`container` or `macos`), `net`, `yolo`, `issues`, `prs`, `issue_list`, `publish` (policy and flag
  ports), `addr` (the session network's subnet, or the guest's address), `vm_slot` (the macOS VM's slot, 0 or 1),
  `image` (the image id, or the golden) and `pid` (emu run's).
- `end`: `session`, `exit` (emu run's status), `reason`, and `error` when the backend failed. A session whose emu run
  was killed has no end line. `reason` is one of:
  - `exited`: the tool ended.
  - `deadline`: `--timeout`.
  - `idle-timeout`: no output for `--idle-timeout`.
  - `disk-floor` or `oom`.
  - `signal`: SIGTERM or SIGHUP to emu run, from `emu quarantine`, `emu schedule rm` or a logout.
  - `egress-lost` or `vm-exited` (macOS VM route).
- `import`: `branches`, `accept_risky` (`--accept-risky` was given), `imported` (the refs were written) and `error`
  (why it stopped). Each branch has `branch`, `commit`, `accepted` (the blocking paths `accept_risky_paths` let
  through), `blocked` (the blocking paths found), `secret_scan` (`clean`, `findings`, `failed`, `skipped` or
  `not-run`) and `untrusted`. An import refused before its branches were assessed records only the error.
  A line holds at most 100 paths of each branch's `accepted` and `blocked`, and fewer once the import's paths reach
  256 KiB; `accepted_more` and `blocked_more` count the ones left out. A branch name over 512 bytes and an error over
  4 KiB are cut and end in ` (cut)`. `emu log` skips a line over 16 MiB and says how many it skipped.
- `outbox`: `filed` (`file`, `sha256`, `issue` URL, `untrusted`), and `error` when filing stopped.
- `task`: one task action. It has `action` (`start`, `cancel`, `send`, `land`, `forget`, `call`), `surface` (`terminal`, or
  `control` for the lead agent's control surface), `task` (the task's name) and `workspace` (the task workspace's
  slug). Its `slug` is the repo's own. Each action adds fields:
  - `start` adds `tool`, `model` (when the caller picked one from `task_tools`) and `yolo` (true when the task runs the
    tool's no-prompt mode, from `task_yolo`).
  - `land` adds `branch` (the imported branch, the session's name), `commit`, `mode` (`merge` or `apply`) and
    `confirmed` (how the owner confirmed).
  - `send` adds `send_bytes` and `send_sha256`: the text's length and hash, never the text.
  - `forget` adds `dropped`: true when the task's imported refs were deleted with it.
  - `call` is one tool call on the control surface (`emu host serve`). It is written for every call, refused ones and
    unknown tools too. It has `call` (the tool); `task` and `workspace` when the call named a task the repo has (`task`
    alone when the repo has none of that name, neither when the name was invalid); `branch` and `commit` (the branch a
    `task_review` or `task_land_request` named, and its tip); `issues` (the numbers a `task_start` or `issue_read`
    named, never their text); `draft` and `draft_sha256` (the draft an `outbox_draft` wrote, never its text); and
    `error` (why it was refused). A call that acts adds
    the verb's own line as well (`start via control`).

  `emu task start` and `emu task cancel` write their own lines. A cancel of a task that is not queued, running or
  waiting is not an action. The land and send verbs write theirs through the same record API, and `emu task forget`
  one `forget` line per task it forgot, with `dropped` (`refs deleted` in `emu log`) when its imported refs went too.

Sessions and imports in a task workspace carry the task's name in `emu log`.

Issues: #98.

## Reading the record

Prompts, keys and draft text are never recorded. Fields that do not apply are left out.

`emu log` prints the repo's events and those of its task workspaces (`<repo slug>.<name>-<hex>`), oldest first. It
prints one line per event, with agent-chosen names sanitized. `--json` prints them as one JSON array (`[]` when there
are none).

`emu denied` and `emu allowed` add the session that had each client address at the time, taken from the `start` and
`end` lines. A macOS VM's requests reach the proxy VM's Squid through its relay, from the gateway address of the proxy
VM's egress network. While a macOS session's `start` and `end` lines cover the time, those requests are that
session's. Otherwise they are the guest's own background traffic (see [Customising the
allowlist](allowlist.md)).

## Transcripts

When a session ends, emu copies the agent CLIs' transcripts out of its HOME into `$EMU_STATE/transcripts/<repo slug>/`,
on the container route and both VM routes. HOME persists, so a later session can rewrite or delete the ones there. No
session reaches the copy.

What is copied, whichever tool the session ran:

| Tool | Files in HOME |
| --- | --- |
| claude | `.claude/projects/`, `.claude/history.jsonl` |
| codex | `.codex/sessions/`, `.codex/archived_sessions/`, `.codex/history.jsonl` |
| gemini | `.gemini/tmp/<project>/chats/`, `.gemini/tmp/<project>/logs.json` |
| omp | `.omp/agent/sessions/` |

Each session gets a directory `<UTC time>-<session id>` (the id `emu log` shows) with the files under `home/`, at the
paths they had, and a `manifest.json` that lists them with their sizes and SHA-256. Files have mode 0600, directories
0700. A task's snapshots are in its repo's archive.

- **A snapshot never changes.** emu writes each one once. A transcript that an earlier snapshot holds with the same
  content is not stored again (`unchanged` counts them), so a path listed twice changed in between. A session that
  changed no transcript gets no snapshot.
- **The files are untrusted.** Only regular files at the paths above are copied. A symbolic or hard link, a path that
  leads out of HOME, a sparse file and a name the host cannot store are left out. emu warns and names them in the
  manifest (`left_out`, the first 100). Empty files are passed over. Names print sanitized, and emu never prints content.
- **Limits.** A snapshot takes at most 256 MiB and 10,000 files and directories, and never more than half the state
  volume's free space above 10 GiB; what does not fit is left out and named. A repo's archive takes at most 2 GiB and
  100,000 files and directories. When it is full, emu keeps every old snapshot, archives no new one and warns at each
  session's end until you run `emu transcripts rm REPO`.
- **Killed sessions.** A VM session killed before its export gets its snapshot when `emu import` or the next `emu run`
  recovers its clone; discarding the clone first (`emu run --fresh --force`, `emu rm --force`) loses its transcripts. On
  the container route the next `emu run`, `emu import`, `emu rm` or `emu clean --home` takes it before anything else.
- **What you leave out of HOME is not archived**: on the macOS VM route a `home_exclude` entry that covers one of these
  directories keeps it out of the archive too.

A failure to archive is a warning. It never changes the session's exit status or stops an export.

`emu rm`, `emu gc --delete`, `emu clean --home` and `emu task forget` delete no archived transcript. `emu rm` says what it
keeps. `emu transcripts rm REPO` deletes a repo's whole archive after asking (`--force` without a terminal). Both
commands take a repo path, a workspace name or a repo's basename, and work after the repo or its workspaces are gone.

Transcripts hold prompts, and whatever the agent read or a command printed, secrets included.

Design: D-562 ([DECISIONS.md](../../DECISIONS.md)).

## Quarantine

`emu quarantine` marks the workspace record (`$EMU_STATE/workspaces/<slug>.json`, `quarantine.since`). A repo with no
workspace yet gets a record, so its first run is refused too. It marks each task workspace of the repo the same way
([docs/design/host-tasks.md](../design/host-tasks.md) section 4.3), and no new task opens while the repo is marked. Tasks
are recorded under the main checkout, so `emu quarantine` of the main checkout covers the tasks started in its
linked worktrees. Run in a linked worktree, it marks that worktree's own workspace, not the main checkout's tasks;
`emu task start` and `emu task send` in the marked worktree are then refused all the same.

While a workspace is marked:

- `emu run` (with `--fresh` too), `emu import`, `emu sync` and `emu clean` refuse with `try: emu log REPO`.
- a schedule's tick skips, with the reason in its log (and a notification when it has `--notify`).
- `emu gc` and task cleanup pass the workspace over.
- `emu outbox --file` refuses (`try: emu log REPO`), because the drafts came from the suspect session; with `--task`,
  it refuses while the main checkout or the task's workspace is marked. `emu outbox` and `--show` still list and print
  them.
- `emu mcp file` refuses the same way, with and without `--task`, before it asks or contacts a server, because the
  queued calls came from the suspect session. `emu mcp queue`, `show`, `drop` and `log` still work.

After marking, for the repo's workspace and each task workspace, `emu quarantine`:

1. sends SIGTERM to the emu command holding the workspace lock and waits up to two minutes for it. An `emu run` stops
   its container, or ends its VM's tool and exports, as on a logout. An `emu import` stops.
2. stops any session container still running.
3. reports a macOS VM still running without its emu run.

Nothing is deleted. `emu quarantine` then prints:

- a `docker run` with both volumes mounted read-only under `/inspect`, `--network none` and the usual hardening,
  running `bash --norc --noprofile`. Nothing from the workspace runs unless you run it.
- the macOS VM store's directory (`$EMU_STATE/vm/ws/<slug>/`: `repo.tar`, `home.tar`).
- each task workspace's name.

`--lift` asks first and removes every mark it set. It refuses without a terminal on stdin and stdout, or with
`--no-input`: a lead agent may quarantine, never lift.

`emu rm --force REPO` discards the workspaces, the task workspaces and every mark. It refuses while a task runs or
holds unimported work. `emu rm --force WORKSPACE` discards one task workspace. `emu rm --archive` refuses a
quarantined workspace, since its export runs git in it.

Design: D-240 ([DECISIONS.md](../../DECISIONS.md)).
