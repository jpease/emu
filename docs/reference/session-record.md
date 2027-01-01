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

`emu run`, `emu import`, `emu outbox --file`, `emu quarantine` and every command that takes a VM slot append to `$EMU_STATE/sessions.jsonl` (mode 0600, kept forever, never rotated). It holds one JSON object per line, each written in one `O_APPEND` write, so concurrent lines never interleave.

Every line has `event` (`start`, `end`, `import`, `outbox`, `quarantine`, `lift`, `task`, `slot`), `time`, `repo` and `slug`. Each event adds its own fields:

- `start`, written once the backend starts the tool: `session` (the container's name, or the VM clone's), `tool`, `route` (`container`, `macos` or `linux-vm`), `net`, `yolo`, `issues`, `prs`, `issue_list`, `publish` (policy and flag ports), `addr` (the session network's subnet, or the macOS guest's address), `vm_slot` (0 or 1 for a macOS VM, 2 to 5 for a Linux VM), `image` (the image id, or the golden), `pid` (emu run's), `pid_start` (when that process started, as the kernel records it, which tells it apart from a later process with the same pid) and `deadline`.
  - `deadline` is when the session is stopped even if emu run is dead, in UTC. For a container it is the `--timeout` deadline that its watcher and `emu reap` enforce. For a VM it is 10 minutes later, when emu-vm stops the VM, which leaves time for the export. emu-vm counts only the time the Mac is awake, so a VM that was running while the Mac slept can run past the recorded time. `emu denied` and `emu allowed` hold a session to it only once its emu run is gone ([Reading the record](#reading-the-record)).
- `slot`: a VM slot or a container session's subnet was taken. It has `vm_slot`, or `addr` for a subnet, and `purpose` (`session`, `recovery`, `verify`, `open`, `doctor`, `golden create`, `golden provision`, `golden linux` or `linux-builder`; always `session` for a subnet). Its `repo` and `slug` are empty. A session writes one before its `start` line. The proxy VM's own slots write none.
- `end`: `session`, `exit` (emu run's status), `reason`, and `error` when the backend failed. A session whose emu run was killed has no end line; `deadline` and later lines show how long it can have run ([Reading the record](#reading-the-record)). `reason` is one of:

  | `reason` | Cause |
  | --- | --- |
  | `exited` | the tool ended |
  | `deadline` | `--timeout` |
  | `idle-timeout` | no output for `--idle-timeout` |
  | `disk-floor`, `oom` | |
  | `signal` | SIGTERM or SIGHUP to emu run, from `emu quarantine`, `emu schedule rm` or a logout; on a VM route also Ctrl-C in a session without a terminal |
  | `egress-lost`, `vm-exited` | macOS VM route |

- `import`: `branches`, `accept_risky` (`--accept-risky` was given), `accept_secrets` (`--accept-secrets` was given), `imported` (the refs were written) and `error` (why it stopped). Each branch has `branch`, `commit`, `accepted` (blocking paths `accept_risky_paths` let through), `blocked` (blocking paths found), `secret_scan` (`clean`, `findings`, `failed`, `skipped` or `not-run`), `secrets_acknowledged` (how many findings `acknowledged_secrets` let through, which `secret_scan` leaves out; absent when none) and `untrusted`. An import refused before its branches were assessed records only the error.
  - A line holds at most 100 paths of each branch's `accepted` and `blocked`, and fewer once the import's paths reach 256 KiB. `accepted_more` and `blocked_more` count the rest.
  - A branch name over 512 bytes and an error over 4 KiB are cut and end in ` (cut)`. `emu log` skips a line over 16 MiB and says how many it skipped.
- `outbox`: `filed` (`file`, `sha256`, `issue` URL, `untrusted`), and `error` when filing stopped.
- `task`: one task action, with `action` (`start`, `cancel`, `send`, `land`, `forget`, `call`), `surface` (`terminal`, or `control` for the lead agent's control surface), `task` (its name) and `workspace` (its slug). `slug` is the repo's own. Each action adds:
  - `start`: `tool`, `model` (when the caller picked one from `task_tools`) and `yolo` (true when the task runs the tool's no-prompt mode, from `task_yolo`).
  - `land`: `branch` (the imported branch, the session's name), `commit`, `mode` (`merge` or `apply`; pushes are under [Pushing](landing.md#pushing-a-commit-for-a-pull-request)) and `confirmed` (how the owner confirmed).
  - `send`: `send_bytes` and `send_sha256`, never the text.
  - `forget`: one line per task forgotten, with `dropped` true when its imported refs were deleted too (`refs deleted` in `emu log`).
  - `call`: one tool call on the control surface (`emu host serve`), written for every call, refused ones and unknown tools too. A call that acts adds the verb's own line as well (`start via control`). It has:
    - `call`: the tool.
    - `task` and `workspace`: when the call named a task the repo has. `task` alone when the repo has none of that name, neither when the name was invalid.
    - `branch` and `commit`: the branch a `task_review` or `task_land_request` named, and its tip.
    - `issues`: the numbers a `task_start` or `issue_read` named, never their text.
    - `draft` and `draft_sha256`: the draft an `outbox_draft` wrote, never its text.
    - `error`: why it was refused.

  A cancel of a task that is not queued, running or waiting is not an action.

Sessions and imports in a task workspace carry the task's name in `emu log`. Those in a [named workspace](workspaces.md#named-workspaces), and landings from it, carry its name (`workspace_name` in `--json`).

## Reading the record

Prompts, keys and draft text are never recorded. Fields that do not apply are left out.

`emu log` prints the repo's events and those of its task workspaces (`<repo slug>.<name>-<hex>`) and named ones, oldest first, one line per event, with agent-chosen names sanitized. `--json` prints one JSON array (`[]` when there are none). `slot` lines belong to no repo, so it shows none.

`emu denied` and `emu allowed` add the session that had each client address at the time, from the `start`, `end` and `slot` lines. A session runs from its `start` line to its `end` line. A session with no `end` line runs until the earliest of these:

- its `deadline`, unless its emu run (`pid` and `pid_start`) still runs.
- for a VM, the next `start` or `slot` line with its `vm_slot`.
- for a container, the next `start` or `slot` line whose subnet overlaps its own.

A VM's requests reach the proxy VM's Squids through its relay, from the gateway address of the proxy VM's egress network. While a VM session in the slot whose listener a request came in on covers the time, the request is that session's. Otherwise it is the guest's own background traffic (see [Customising the allowlist](allowlist.md)).

## Transcripts

When a session ends, emu copies the agent CLIs' transcripts out of its HOME into `$EMU_STATE/transcripts/<repo slug>/`, on the container route and both VM routes. HOME persists, so a later session can rewrite or delete the ones there. No session reaches the copy.

What is copied, whichever tool the session ran:

| Tool | Files in HOME |
| --- | --- |
| claude | `.claude/projects/`, `.claude/history.jsonl` |
| codex | `.codex/sessions/`, `.codex/archived_sessions/`, `.codex/history.jsonl` |
| gemini | `.gemini/tmp/<project>/chats/`, `.gemini/tmp/<project>/logs.json` |
| omp | `.omp/agent/sessions/` |

Each session gets a directory `<UTC time>-<session id>` (the id `emu log` shows) with the files under `home/`, at the paths they had, and a `manifest.json` listing their sizes and SHA-256. Files have mode 0600, directories 0700. A task's snapshots are in its repo's archive.

- **A snapshot is written once.** Only [`transcript_max_age`](#keeping-transcripts-for-a-limited-time) changes one afterwards, by deleting its files. A transcript an earlier snapshot holds with the same content is not stored again (`unchanged` counts them), so a path listed twice changed in between. A session that changed no transcript gets no snapshot.
- **The files are untrusted.** Only regular files at the paths above are copied. A symbolic or hard link, a path that leads out of HOME, a sparse file and a name the host cannot store are left out; emu warns and names them in the manifest (`left_out`, the first 100). Empty files are passed over. Names print sanitized, and emu never prints content.
- **Limits.** A snapshot takes at most 256 MiB and 10,000 files and directories, and never more than half the state volume's free space above 10 GiB; what does not fit is left out and named. A repo's archive takes at most 2 GiB and 100,000 files and directories. When full, emu keeps every old snapshot, archives no new one and warns at each session's end until you run `emu transcripts rm REPO` or `emu gc --delete` prunes old files.
- **Killed sessions.** A VM session killed before its export gets its snapshot when `emu import` or the next `emu run` recovers its clone; discarding the clone first (`emu run --fresh --force`, `emu rm --force`) loses its transcripts. On the container route the next `emu run`, `emu import`, `emu rm` or `emu clean --home` takes it before anything else.
- **What you leave out of HOME is not archived**: on the macOS VM route a `home_exclude` entry covering one of these directories keeps it out of the archive too.

A failure to archive is a warning. It never changes the session's exit status or stops an export.

`emu rm`, `emu clean --home` and `emu task forget` delete no archived transcript, and neither does `emu gc --delete` unless the policy sets an age limit. `emu rm` says what it keeps. `emu transcripts rm REPO` deletes a repo's whole archive after asking (`--force` without a terminal). Both commands take a repo path, a workspace name or a repo's basename, and work after the repo or its workspaces are gone.

Transcripts hold prompts, and whatever the agent read or a command printed, secrets included.

### Keeping transcripts for a limited time

Transcripts are kept forever unless the policy file sets `transcript_max_age`, a global key:

```toml
transcript_max_age = "90d"   # days, or hours, minutes or seconds: 30d, 12h
```

The value is a positive whole number with a unit, as `emu gc --older-than` takes it. It cannot be set in a `[repo]` table.

With it set, `emu gc` also lists the snapshots taken longer ago than that, per repo, with their number and size. It does so whatever its `--older-than` and `--larger-than` say, which select workspaces. `emu gc --delete` deletes their files after the same question as for workspaces (`--force` skips it).

- **The manifest stays.** It gets a `pruned` time, and `emu transcripts ls` shows that the files it lists are deleted. Their bytes no longer count towards the archive's size limit.
- **A pruned file is not archived again** while its content stays the same. A changed one is.
- **A quarantined repo keeps everything.** A mark on the repo's own workspace, a named one or a task's keeps the whole archive.

A shorter limit leaves less secret data on disk, and less evidence for an incident found late.

## Quarantine

`emu quarantine` marks the workspace record (`$EMU_STATE/workspaces/<slug>.json`, `quarantine.since`). A repo with no workspace yet gets a record, so its first run is refused too. It marks each named and task workspace of the repo too ([docs/design/host-tasks.md](../design/host-tasks.md) section 4.3), and no new task opens while the repo is marked. Tasks are recorded under the main checkout, so quarantining the main checkout covers tasks started in its linked worktrees. Run in a linked worktree, it marks that worktree's own workspace and leaves the main checkout's tasks unmarked; `emu task start` and `emu task send` in that worktree are then refused all the same.

While a workspace is marked:

- `emu run` (with `--fresh` too), `emu import`, `emu sync` and `emu clean` refuse with `try: emu log REPO`.
- a schedule's tick skips, with the reason in its log (and a notification with `--notify`).
- `emu gc` and task cleanup pass the workspace over.
- `emu outbox --file` refuses (`try: emu log REPO`), because the drafts came from the suspect session; with `--task` or `--workspace`, it refuses while the repo or that workspace is marked. `emu outbox` and `--show` still list and print them.
- `emu mcp file` refuses the same way, with and without `--task` or `--workspace`, before it asks or contacts a server. `emu mcp queue`, `show`, `drop` and `log` still work.

After marking, for the repo's workspace and each named and task workspace, `emu quarantine`:

1. sends SIGTERM to the emu command holding the workspace lock and waits up to two minutes. An `emu run` stops its container, or ends its VM's tool and exports, as on a logout. An `emu import` stops.
2. stops any session container still running.
3. reports a macOS VM still running without its emu run.

Nothing is deleted. `emu quarantine` then prints:

- a `docker run` with both volumes mounted read-only under `/inspect`, `--network none` and the usual hardening, running `bash --norc --noprofile`. Nothing from the workspace runs unless you run it.
- the macOS VM store's directory (`$EMU_STATE/vm/ws/<slug>/`: `repo.tar`, `home.tar`).
- each named and task workspace's name.

`--lift` asks first and removes every mark it set. It refuses without a terminal on stdin and stdout, or with `--no-input`: a lead agent may quarantine, never lift.

`emu rm --force REPO` discards the repo's own workspace, its task workspaces and their marks. It refuses while a task runs or holds unimported work. A named workspace stays: `emu rm --force WORKSPACE` discards one, or one task workspace. `emu rm --archive` refuses a quarantined workspace, since its export runs git in it.
