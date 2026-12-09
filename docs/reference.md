# Reference

Commands, flags and operations. The threat model is in [concepts.md](concepts.md), the Apple-platform route in
[apple.md](apple.md).

## Running

The repo defaults to the git repository containing the current directory, resolved to its work tree root
(`git rev-parse --show-toplevel`); an explicit path may be any directory inside the repo. Outside a git work tree,
or in a bare repo, the command fails. A linked worktree and a submodule are each their own work tree, with their
own workspace and slug. Imported refs (`refs/agent/<slug>/*`) go to the work tree's own repository: the one shared
with the main checkout for a worktree, the submodule's for a submodule, never the superproject's. A linked worktree
with no `[repo]` table of its own uses its main repo's (see [Policy file](#policy-file)), so
`git worktree add ../app-feat feat` gives branch `feat` its own workspace with the repo's image and policy.

Options: `--net llm|dev` (default `dev`), `--mem 6g`, `--shm 1g`, `--cpus 3`, `--timeout 8h`, `--idle-timeout DUR|off` (default `off`; `20m` in a schedule's ticks, except for claude `-p` and gemini `-p` with `--output-format json`, which print nothing until they are done), `--min-free 10g`, `--max-build 5g`, `--max-home 1g`, `--fresh [--force]`,
`--branch NAME`, `--force-linux`, `--wait`, `--issue N`, `--pr N`, `--issues` (see [GitHub issues and the outbox](#github-issues-and-the-outbox)), `--publish PORT` (see [Previewing a session's port](#previewing-a-sessions-port)). `--mem` and `--timeout` must be above zero (`--mem`: whole number with an m, g or t suffix, bare = MiB; `--timeout`: whole number with an s, m or h suffix, bare = seconds). Like `rm`, `--fresh` refuses while the workspace holds unimported work or its work cannot be measured, and asks before discarding the clone; `--force` overrides the refusal and is required without a terminal or with `--no-input` (see [Unattended use](#unattended-use)). For the workspace of another repository (see [Workspaces](#workspaces)) it also discards the HOME, and the question says so. The [policy file](#policy-file) can set per-user and per-repo defaults for every option except `--branch`, `--include`, `--yolo`, `--fresh`, `--force`, `--force-linux`, `--wait`, `--issue`, `--pr`, `--issues` and `--publish`; a flag always wins, and `--include` and `--publish` add to the repo's policy `include` and `publish` lists. See `emu run --help`.

`--idle-timeout DUR` ends a session whose tool writes nothing to stdout or stderr for DUR (units as `--timeout`; `off` disables it), as `--timeout` does: the container is stopped, or on the macOS VM route the tool's ssh is ended and the workspace exported. Output is any byte emu relays: the docker client's on the container route, ssh's on the macOS VM route. It never applies to a session at a terminal (stdin and stdout both terminals); `emu run` notes there that a given `--idle-timeout` is ignored. The default is off for a one-off run and 20m for the `emu run` a schedule's tick starts, but it stays off for claude with `-p` (every claude task, and a tick that runs `claude -- -p ...`) and for gemini with `-p` and `--output-format json`: claude prints its answer only at the end of the turn, and `--timeout` still ends a hung one. The flag, then the repo's `idle_timeout`, then the global one override either default. When it fires, emu run prints `emu: the tool produced no output for Ns (--idle-timeout DUR)` on stderr (a tick's log keeps it) and the session record's end reason is `idle-timeout`, not `deadline`. A tool that retries silently (a throttled claude) can outlast the limit; give its repo a longer `idle_timeout` or `"off"`.

Routes: an Apple-platform repo (see [apple.md](apple.md)) runs in a per-session macOS VM cloned from the golden image; any other repo runs in a Linux Docker container. `--force-linux` sends an Apple-platform repo to the container route for one run. The repo policy key `route = "container" | "macos"` replaces detection for every command that picks a route (`run`, `sync`, `import`, `outbox`, `ls`, `rm`, `gc`); precedence is `--force-linux`, then the key, then detection. The policy file's global `mem` and `cpus` (or `--mem` and `--cpus`) size a macOS VM; `--shm` does not apply. At most two VMs run at once (Virtualization.framework's limit): a third session is refused, naming both holders, unless `--wait` queues it until a slot frees, saying so once (`--wait` has no effect on the container route).

`emu run` exits with the tool's status. When a started session ends at a terminal, emu asks, each defaulting to no: `Import it now? [y/N]` if the workspace holds unimported work; `Review BRANCH now? [y/N]` for each branch the import wrote (it runs `emu review --branch BRANCH`, which runs nothing from the repo); and `File N outbox draft(s) now? [y/N]` if the session left drafts (a note instead when the repo has no `issues_repo`). Each answer runs the ordinary command with no override. Nothing is asked under `--no-input`, in a schedule or without a terminal (D-122). Status 125 or 127 means the session never started: the container could not be created or started, or on the macOS VM route the guest could not enter the workspace or start the tool. `emu run` then prints no `session ended` notice, and the message above it says why. A tool that itself exits 125 or 127 is treated the same, since the two cannot be told apart.

Arguments after `--` go to the tool. For `shell` they are the command to run instead of `bash`: write a script as `emu run shell -- bash -c '<script>'`. `emu run shell -- -c '<script>'` is refused, since a first argument starting with `-` cannot be a program, and the `try:` line names the right form (D-114).

`emu`: `run [tool] [repo] | import [--json] [--accept-risky] [--task NAME] [repo] | review [--json] [--task NAME] [--branch NAME] [repo] | outbox [--json | --show NAME | --file [--yes (--sum NAME=SHA256 ... | --reviewed DIGEST)] [--accept-secret NAME ...]] [repo] | build | up | down | reload | denied [--json] [N] | denied --allow HOST [--net llm\|dev] [--yes] | allowed [--json] [N] | ls [--json] | rm [--force] [repo|workspace] | gc [--json] (--older-than AGE | --larger-than SIZE)... [--delete [--force]] | clean [--home | --caches] [--lang NAME[,NAME]...] [--force] [repo|workspace] | log [--json] [repo] | quarantine [--lift] [repo] | sync [--branch NAME] [repo] | verify [--json] [--task NAME] [--branch NAME] [repo] | reap | doctor [--json] | version | completion zsh|fish | policy show [--json] [repo] | policy check [--json] HOST [--net llm\|dev] | schedule add|ls|rm | task start NAME --prompt TEXT [--base BRANCH] [repo] | task status [--json] NAME [repo] | task result [--json] NAME [repo] | task send NAME --text TEXT [repo] | task cancel NAME [repo] | land --branch NAME [--task NAME] [--apply] [repo] | land --abort [repo] | host setup claude\|codex\|omp [--print] [--web] [--domain HOST ...] [--mcp-config FILE] [--refresh] [repo] | host run claude\|codex\|omp [repo] [-- TOOL-ARGUMENT ...] | host check [repo] | host serve [repo] | vm install|uninstall|doctor | vm golden create|provision|ls`. `-h`/`--help` on any command prints that command's usage and exits 0 before it does anything, with or without Docker; an unexpected argument exits 2 with the same usage.

`emu`, `emu -h` and `emu --help` print a short overview of about fifteen lines: the daily-loop commands (`run`, `import`, `review`, `land`), a few others, and the two ways to see more. `emu help all` prints the full listing; `emu help CMD` is `emu CMD --help` (`emu help vm golden` works too); `emu --version` is `emu version`. An unknown command prints one error line, a one-line usage and, for a close spelling, `did you mean: run?`, then exits 2.

`--json` on `ls`, `review`, `outbox`, `denied`, `allowed`, `log`, `policy show`, `schedule ls`, `import`, `verify`, `land`, `doctor`, `policy check` and `gc` prints one JSON document on stdout instead of text, built from the data the text shows: snake_case keys, `[]` for empty lists (never `null`), `null` for unknown numbers and dates. Notes and warnings stay on stderr. Where it makes no sense (`denied --allow`, `outbox --file`) it is a usage error. Each shape is under its command below. Every object that holds session-written text (branch names, paths, commit authors and subjects, verify output, outbox drafts, requested URLs) carries `"untrusted": true`, as `emu-github-issues/1` marks inbound text; in `ls --json` that is only the branch names (`branches[].branch`). See [Host agents](concepts.md#host-agents).

### Exit codes

Every emu command exits with one of these (`emu run` and `emu task` also pass on a tool's status, see their sections):

| Code | Meaning |
|---|---|
| 0 | It did what was asked, including a result that is only information: `policy check` of a denied host, a `verify` run whose result does not flag the commit. |
| 1 | A refusal (`error:` and a `try:` line on stderr), a failure (a failed Docker call, an unreadable file, a required `doctor` check missing, a workspace `gc` could not remove), a blocked import, a declined confirmation, or a `verify` result that flags the commit: its command failed, timed out or could not start. |
| 2 | A usage error: an unknown command or option, a missing or extra operand, a value that does not parse. The usage goes to stderr and nothing runs. |
| the tool's status | `emu run` ended by `--idle-timeout` or `--timeout` exits with the status of what emu stopped: the docker client's on the container route (the container's exit code), ssh's on the macOS VM route. No fixed value. |

`emu verify` never exits with the verify command's own status; that is `verify.exit` in `--json` (`exit N` in text), so a command that exits 1 or 2 cannot be mistaken for emu's refusal or usage error. While the command runs (at most 30 minutes), an import's verify run and `emu verify` print `==> verify BRANCH: still running ...` on stderr every minute, so a caller can tell a slow run from a hang.

With `--json` the same codes apply, and stdout holds a document only when the command got far enough to have a result. No command prints an error as JSON (D-109): a refusal or failure leaves stdout empty and puts its `error:` text on stderr, so read the exit status first, then stdout. Results that are also failures print their document and then exit 1: a blocked `import` (`"imported": false`), a flagged `verify`, a `doctor` with a required check missing, a `land` series that stopped after landing at least one commit, and a `gc` with a workspace it could not remove.

The documents of `import`, `verify`, `land`, `gc`, `doctor` and `policy check` follow the rules above. A string a session could have written gets the same escaping as in `emu review --json` (ASCII control characters dropped; newlines, carriage returns and tabs shown as `\n`, `\r`, `\t` in one-line fields; bidi and other invisible characters shown as `<U+XXXX>`), and the object that holds it carries `"untrusted": true`.

- **`emu import --json`:** `{"imported", "repo", "current", "branches", "allowed_actions"}`: the document of `emu review --json`, whose branch objects are described under [Reviewing imported work](#reviewing-imported-work), read right after the refs were written: each branch's `state` is `imported` and its `verify`/`verify_result` the result of the verify run the import just made (or a stored one for the same tree). No text report is printed. A blocked import (a branch changes hooks or agent config, or carries a secret, and `--accept-risky` was not given or not allowed) prints the same document with `"imported": false` and exits 1 with the refusal on stderr: nothing was written, each branch's `blocking` and `secrets` say why, its `state` is `unimported` and its `verify.state` `not_run`, and `allowed_actions` is `[]`. A failure before the branches are known (a bad bundle, no workspace) prints no document.
- **`emu verify --json`:** `{"repo", "branch", "imported", "commit", "flagged", "verify", "allowed_actions", "untrusted"}`. `verify` is the object `emu review --json` prints as a branch's `verify` (`state`: `passed`, `failed`, `timed_out` or `could_not_start`; `exit`, the command's own status, with 125 or the client's status for a run that could not start; `duration_ms`, `timed_out`, `reason`, the whole kept `output`, `base` and `baseline`), with `"manual": true`. `flagged` is whether the run flags the commit, which is also when emu exits 1. `branch` is the imported branch (`imported` true) or the host's branch (`detached` when HEAD is). `allowed_actions` are the branch's next steps as `emu review --json` lists them (`[]` for HEAD). A command that was not run at all is a refusal, with no document.
- **`emu land --json`:** `{"repo", "into", "landed", "stopped", "recovery", "allowed_actions", "untrusted"}`. `landed` is each commit that landed, in order: `{"branch", "task", "commit", "mode", "result", "untrusted"}` with `mode` `merge` or `apply` and `result` the checked-out branch's commit after a merge (`null` for `--apply`, which stages the changes and leaves HEAD). `stopped` is `null` unless a series stopped: `{"branch", "commit", "position", "of", "not_attempted": [{"branch", "commit"}], "untrusted"}` names the commit it stopped at (1-based `position` of `of`) and the ones not tried; emu then exits 1 with the reason on stderr. `recovery` is `null` unless emu first dealt with a landing an earlier `emu land` left unfinished: `{"outcome", "commit", "branch", "message", "untrusted"}` with `outcome` `recorded`, `undone`, `dropped` or `journal_removed` and `message` the text emu prints, on one line. The document is printed when a commit landed or a journal was dealt with, and not for a refusal, a declined confirmation or a series that stopped at its first commit. `allowed_actions` is always `[]`: nothing is pushed. The owner's confirmation window is asked exactly as without `--json`.
- **`emu doctor --json`:** `{"ok", "failed", "checks": [{"route", "name", "state", "detail", "fix", "required"}]}`, the checks in the order of the text report. `state` is `ok`, `missing` or `skipped`; `fix` is the command or step that makes a missing check pass (`""` otherwise); `required` says whether a missing check fails the command; `failed` counts the required checks missing, `ok` is `failed == 0`, and emu exits 1 when it is false.
- **`emu policy check --json`:** `{"host", "results": [{"profile", "tool", "allowed", "source", "entry", "forwarder_only", "held_key_forwarder_only", "detail"}]}`, one result per line of the text report in its order: `profile` is `llm`, `dev` or `mcp` (the MCP listener, with `tool` `""`), `source` the allowlist file or `policy.toml` key that decides it and `entry` the entry that matches (both `""` when none does), `forwarder_only` the host is the provider API host of a tool whose key the key forwarder holds, `held_key_forwarder_only` a held-key session reaches it only through the forwarder, `detail` the text line's words. A denied host is an answer: `allowed` is `false` and emu exits 0. A stale-proxy warning stays on stderr.
- **`emu gc --json`:** `{"delete", "workspaces", "reclaimed_bytes", "reclaimed_exact", "go_mod_cache"}`. `workspaces` has one `{"route", "workspace", "action", "reason", "size_bytes", "last_used", "repo", "untrusted"}` per selected workspace: `action` is `would_remove` (without `--delete`), `removed`, `keep` (`reason` says why: in use, or holds unimported work) or `failed` (`reason` is the error); `size_bytes` and `last_used` are `null` when unknown. `reclaimed_bytes` adds the sizes of the `would_remove` or `removed` ones and is a lower bound when `reclaimed_exact` is `false`. `go_mod_cache` is `{"files", "bytes"}` for what `--delete` pruned from the Go module proxy's cache, `null` when nothing was. The `--delete` question is asked as without `--json` and a declined one prints no document.

## Unattended use

Every command takes `--no-input`, before or after its name (after `--`, `emu run`'s arguments belong to the tool). With it, or whenever stdin is not a terminal, nothing prompts: a command that would ask refuses before changing anything and never reads stdin, so a scheduled or piped run cannot hang. `--yes` answers the confirmations of `emu outbox --file`, `emu denied --allow` and `emu schedule add`; `--force` answers the deletions `emu rm`, `emu gc --delete`, `emu clean` and `emu run --fresh`, and on `rm` and `run --fresh` also discards unimported work. On a terminal the deletions ask `[y/N]` first.

Three flags override a security gate: `emu import --accept-risky` (when a branch would block), `emu denied --allow HOST --yes` and `emu outbox --file --yes`. Each needs a person: it refuses when stdin or stdout is not a terminal or `--no-input` is set, unless `unattended_overrides` in `policy.toml` names it (`allow` globally; `accept-risky` and `outbox` in the repo's `[repo]` table; see [Policy file](#policy-file)). `emu schedule` never passes them.

Every refusal prints `error: <what>` then `try: <command>`, the next command to run (an `emu`, `git`, `sudo` or `brew` command, or `${EDITOR:-vi}` on the file to edit). Usually that command gets past the refusal. At the three security gates it shows what is refused and is never the override: `emu policy check HOST --net NET` for `denied --allow`, `emu outbox --show NAME REPO` for `outbox --file`, and for a blocked import the `git -C REPO log -p --no-ext-diff --no-textconv HEAD..SHA` line the report prints (the blocked branch is not written, so `emu review` cannot show it). A usage error prints the command's usage instead and exits 2.

```
$ emu rm /r < /dev/null
error: emu rm deletes container workspace r-1a2b3c (12M) needs a confirmation, and there is no terminal
  try: emu rm --force /r
```

When stdout is not a terminal, text reports wrap session text in `-----BEGIN SESSION-AUTHORED <WHAT> <marker>-----` and `-----END SESSION-AUTHORED <WHAT> <marker>-----` lines: the commit list (`COMMITS`) and diff (`DIFF`) of `emu review --branch`, a verify output tail (`VERIFY OUTPUT`) in `emu import` and `emu review`, an outbox draft's body (`DRAFT BODY`), the agent's handoff note (`HANDOFF NOTE`) and, in `emu task status` and `emu task result`, a task's refusal detail, branch names and commit subjects (`TASK DETAIL`, `TASK BRANCHES`). The marker is random per run, so a line the session wrote cannot close the block.

## Scheduled runs

`emu schedule` runs `emu run` unattended on a timer, macOS only (elsewhere it refuses). Each schedule is one launchd
LaunchAgent, `com.emu.schedule.<name>` in `~/Library/LaunchAgents`, beside the `com.emu.reap` agent `just install` loads.

```sh
emu schedule add deps --every 6h --repo ~/src/app -- --yolo --timeout 1h claude -- -p "Bump the dependencies; run the tests"
emu schedule add audit --at 03:30 -- --net dev --yolo claude -- -p "Audit the error handling; file findings in the outbox"
emu schedule ls [--json]
emu schedule resume deps
emu schedule rm deps
```

- **Timer:** `--every DUR` (at least `15m`, so unattended runs do not load a shared or busy machine) or `--at HH:MM`
  (daily, local time). The job does not run when added, and runs as a launchd Background process.
- **Stored command:** `add` stores the command lines in the schedule's record: `~/.local/bin/emu
  --no-input run <RUN_ARGS> <repo>`, then, only if that exits 0, `~/.local/bin/emu --no-input import <repo>`. The
  branches land in `refs/agent/<slug>/*` and are never merged; review stays manual (`emu review`). `add` prints both
  lines in full and asks first; `--yes` skips the question and is required without a terminal or with `--no-input`.
  The LaunchAgent's `ProgramArguments` are only `~/.local/bin/emu --no-input schedule tick <name>`; that hidden
  command reads the record and starts emu run and emu import with the stored arguments as an argv, so no shell
  parses them. The job gets the `PATH` `add` ran with. `~/.local/bin/emu` is the copy `just install` makes, so
  schedules and the reaper run the binary of the last `just install`, not of the last `just build`. A run that exits
  nonzero for any reason (a busy repo, a refusal, a tool that failed or was stopped by `--timeout` or
  `--idle-timeout`) imports nothing; `emu import <repo>` brings back what it left. A tick's emu run ends a tool silent
  for 20 minutes (except claude `-p` and gemini `-p -o json`, which print only at the end) unless RUN_ARGS or the
  policy's `idle_timeout` says otherwise (see `--idle-timeout` under [Running](#running)).
- **RUN_ARGS:** emu run's options and tool, then its own `--` and the tool's arguments, checked by emu run's parser at
  add time. The repo comes from `--repo` (default: the one containing the current directory), never from RUN_ARGS.
  `--fresh` is refused: unattended it needs `--force`, which discards unimported work. Without `--net` the stored line
  gets `--net llm`. `--yolo` cannot come from policy, so a schedule whose tool must not stop at permission prompts
  names it in RUN_ARGS, where `add` shows it; without it, `add` warns that the run may wait until `--timeout`.
  `--accept-risky` is never passed: an import that would need it fails, and the log shows why.
- **Busy repo:** the one-session-per-repo rule holds. A tick that finds the repo in use makes `emu run` refuse; the
  job logs `emu run exited 1 (a busy repo is skipped, never queued); nothing imported` and exits with that status.
  The next tick runs as scheduled.
- **Load:** a tick skips when the 1-minute load average (`sysctl vm.loadavg`) is above the core count; `--max-load N`
  replaces that limit for one schedule. Equal is not above. If the load cannot be read the tick logs that and runs.
- **Machine cap:** after the checks above, a tick takes a slot of the machine cap (see [Delegated
  tasks](#delegated-tasks)) and holds it until its run and import are done. A full cap skips the tick with
  `skipped: the machine cap of 2 is reached (<holders>); nothing run`; nothing waits.
- **Quiet hours:** a tick that starts inside a quiet window skips. The window is the schedule's `--quiet HH:MM-HH:MM`,
  else the global `quiet` key of `policy.toml`; the two are never merged. Either may wrap past midnight. Each tick
  reads the policy, so an edit takes effect without re-adding; a policy file that cannot be parsed makes the tick fail
  (logged, exit 1) rather than risk running in quiet hours.
- **Skips:** a skip runs nothing, logs `skipped: <reason>; nothing run` in the same `emu schedule <name>: ...` format
  (so `emu schedule ls` shows it as the last result) and exits 0. Reasons read `1-minute load average 9.00 is above 4
  cores`, `... above --max-load 2`, or `inside the quiet window 22:00-07:00 (policy)` (`(schedule)`).
- **Notifications:** `add --notify` shows a macOS notification (`/usr/bin/osascript`) for every tick's result: the
  `refs/agent/...` branches import reported, a failure, or a skip with its reason. The text is an `osascript`
  argument after `--`, read by a fixed AppleScript `on run argv` handler, so neither the shell nor AppleScript parses
  it. Off by default.
- **Log:** stdout and stderr go to `~/Library/Logs/emu-schedule-<name>.log`. Each tick logs timestamped
  `emu schedule <name>: ...` lines; `emu schedule ls` shows the last one. Session output is sanitized, prefixed with `  | ` and capped at 4 MiB per tick (the rest is counted in a `[... N bytes of session output dropped ...]` line); `ls` reads only lines that start with a timestamp. A tick that finds the log above 64 MiB moves it to `<log>.1`, replacing an earlier one. The log is otherwise never deleted.
- **Refused import:** a tick whose `emu import` exits nonzero (hook or agent-config changes, a secret finding)
  pauses the schedule. The tick records its outcome (kind, exit status, time, the refs it saw) in
  `<state>/schedules/<name>.last.json` (0600); later ticks skip with `skipped: the last import was refused; run emu
  import <repo> or emu schedule resume <name>` and start no session, until a manual `emu import` of that repo
  succeeds or `emu schedule resume NAME` clears the state. A refused import always notifies, with or without
  `--notify`.
- **Abnormal endings:** the tick reads how its session ended from the session record (`sessions.jsonl`). An end
  reason of `signal`, `egress-lost`, `vm-exited` or `idle-timeout` adds one to the `abnormal` count in
  `<state>/schedules/<name>.last.json`, even when the tool traps the stop and `emu run` exits 0 (nothing is imported
  then). Any other tick that runs (a clean one, or a failure with another reason such as `deadline`) resets it to 0;
  a skipped tick leaves it. After 3 in a row (fixed) the schedule pauses as for a refused import: ticks skip with
  `skipped: 3 consecutive sessions ended abnormally (last: <reason>); run emu schedule resume <name>`, `ls` shows
  `paused: ...` (`paused_reason` in `--json`) and the pausing tick notifies with or without `--notify`. Only
  `emu schedule resume NAME` clears this pause; a manual import does not. Nothing is queued or re-run.
- **Moved and removed refs:** after an import the tick compares `refs/agent/<slug>/*` before and after and logs and
  notifies the created, moved (old and new id in the log) and removed refs. At most three names of each are shown,
  sanitized, then `and N more`, and a notification body is capped at 240 characters.
- **Name:** 1 to 32 of `a-z`, `0-9` and `-`, not starting with `-`. `add` refuses a name that has a record or a plist
  (`try: emu schedule rm <name>`).
- **ls:** each schedule's timer, repo, stored emu run arguments, `--max-load`, the quiet window in force with where it
  comes from (`schedule` or `policy`), `notify: on`, `paused: <reason>` for a paused schedule (`last import refused`, or the abnormal endings above), `stale
  environment: ...` for the `DOCKER_HOST`, `DOCKER_CONTEXT` or `EMU_*` variables the plist captured that no longer match
  what emu uses now (see Environment below), and last log line. `--json` prints an array of
  `{name, repo, every | at, args, created, notify, max_load, quiet, quiet_source, paused, paused_reason, stale_env, log, last}` (`quiet`
  and `quiet_source` are the window in force now, `""` when none; `stale_env` is absent when nothing is stale; `last`
  is `""` before the first run; `[]` when there are none). The record behind it is
  `~/.local/state/emu/schedules/<name>.json`.
- **resume:** `emu schedule resume NAME` deletes a paused schedule's last outcome so its next tick runs; on a
  schedule that is not paused it changes nothing.
- **rm:** `emu schedule rm [--force] NAME` looks for a running session container of the schedule's repo (labelled with
  its slug). If it finds one it names it and asks; without a terminal or with `--no-input` it refuses unless `--force`.
  It then `launchctl bootout`s the agent, deletes its plist, record and last outcome (the log stays) and stops the
  session. If Docker cannot be asked, it says so and removes the schedule anyway; the session's own deadline and
  `emu reap` still apply. If the agent cannot be unloaded and stays loaded, the files stay too. An unknown name
  refuses (`try: emu schedule ls`).
- **Signals:** a tick forwards SIGTERM and SIGHUP (launchd's `bootout`) to the `emu run` it started and waits for it;
  `emu run` stops its container on either, so a stopped tick ends its session. SIGKILL of `emu run` is not covered
  (#125).
- **Environment:** the schedule's plist carries `PATH` and, if set when `emu schedule add` runs, `DOCKER_HOST`,
  `DOCKER_CONTEXT` and every `EMU_*` variable, so a tick uses the daemon and state of the owner's shell. `just install`
  does the same for the `com.emu.reap` plist. `emu run` warns on stderr when `com.emu.reap` is not loaded
  (`launchctl print gui/<uid>/com.emu.reap`), or when its plist captured a `DOCKER_HOST`, `DOCKER_CONTEXT` or `EMU_*`
  that no longer matches what emu uses now: at a terminal every time, and in an unattended run (a schedule's tick, or
  `--no-input`) once per warning, remembered in `reap-warned` in the state directory until it clears. Staleness
  compares effective values, not shell text: the Docker endpoint the plist's `DOCKER_HOST` (else its
  `DOCKER_CONTEXT`, else the default context) reaches, against the current context's endpoint as
  `docker context inspect` reads it from Docker's config; and the plist's `EMU_*` values against those emu resolves
  now (as `config.LoadConfig` does), where a named `EMU_*` directory must also still exist. A matching plist is not
  stale however the shell is set. `emu schedule ls` names the stale variables (`stale environment: ... no longer
  match what emu uses now`; `stale_env` in `--json`); they reach the jobs only after `emu schedule rm NAME` and
  `emu schedule add` again, or `just install` for the reaper.
- **reap:** `emu reap` with no reachable daemon exits 0. It logs one line (`emu reap: the Docker daemon (...) is not
  reachable`) when `DOCKER_HOST` or `DOCKER_CONTEXT` is set, and nothing when neither is (Docker Desktop is not
  running). An unattended run (the LaunchAgent's) logs that line once, remembered in `reap-unreachable` in the state
  directory until the daemon answers or the line changes, so `emu-reap.log` does not grow by a line per tick; any
  error `emu reap` exits with is handled the same way (`reap-error`).
  `emu reap` acts only on the containers and networks of its own emu instance: those labelled `emu.instance=` with a
  hash of its `$EMU_STATE`, and those with no such label (made by an emu that did not set it). Another `$EMU_STATE` on the same Docker
  daemon is left alone (D-159).
  A tick looks only if an emu process may have made something reap acts on (D-169). Before such a
  process creates a helper, session or verify container, a session network or a verify stage, it opens
  `$EMU_STATE/reap/active` and holds a lock on it until it exits, which the kernel ends when the process is killed.
  With no such file a tick returns before its first `docker` call and writes no assets. With one, a tick
  looks, keeps the file while anything is listed, and removes it once nothing holds the lock, every
  listing is empty and a tick first saw it unheld a minute ago (`$EMU_STATE/reap/quiet`). A tick that holds the lock
  for a minute ends, so a hung Docker cannot block session starts. A tick also looks once a day whatever the files say
  (`$EMU_STATE/reap/swept` records when, once Docker answered and every listing succeeded), and keeps a file of its own if it finds anything. The macOS VM route
  has the same gate for `sudo -n vm-pf check`: a tick asks vm-pf only if `$EMU_STATE/vm/pf.loaded` (written by a
  session before `vm-pf up`, removed after a `down` that worked) or vm-pf's own `/var/run/emu-vm-pf.token` exists;
  `$EMU_STATE/vm/pf.checked` dates the daily check. Deleting these files by hand makes ticks skip their look until
  the next daily one.

## Delegated tasks

`emu task` runs a session for a host agent (Claude Code, Codex, omp): it returns at once, the session runs on without
its caller, and a clean end imports itself, as a schedule tick does. The design is
[docs/design-host-tasks.md](design-host-tasks.md) (sections 4.4, 4.6, 4.7, 5.1 to 5.5 and 6.1); the decisions are
D-127 and D-135 to D-152 in [DECISIONS.md](../DECISIONS.md).

```sh
emu task start fix-login --prompt "Fix the login redirect and run the tests" ~/src/app
emu task status fix-login --json ~/src/app
emu task result fix-login --json ~/src/app
emu task send fix-login --text "Use postgres" ~/src/app
emu task cancel fix-login ~/src/app
emu review --task fix-login --branch feat ~/src/app
emu import --task fix-login ~/src/app
emu land --task fix-login --branch fix-login ~/src/app   # after your confirmation: see Landing a commit
```

- **start:** `emu task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [repo]` opens task NAME's workspace (its own slug,
  clone and empty HOME, nothing in the host repo; see [Workspaces](#workspaces)), which its first session seeds from
  BRANCH (default: the branch HEAD is on). It takes a slot of the machine cap, starts the task's runner, prints
  `task NAME: running` and returns in well under two seconds. If the repo already has a task of that name, it prints
  that task's state (`running`, `ended`, `imported`, `refused`) and starts nothing, even on a full machine; a second line says `task NAME already exists (STATE): no new session was started and the prompt was not used`, and, for a task that ended or was refused, that a new attempt needs another name. NAME is 1 to 32 lowercase
  letters, digits and single hyphens.
- **Tool and model:** the repo-only policy key `task_tools` (written by the owner; nothing a session writes reaches
  it) lists the tools a task may run and, for each, its allowed models:
  `[repo."/abs/path".task_tools]` with `claude = ["opus", "sonnet"]` and `codex = ["gpt-5.2"]`, and `omp = []` for a
  tool on its default model only (or inline, `task_tools = { claude = ["opus"] }`, among the repo's keys; the
  sub-table goes after them). `emu task start --tool TOOL --model MODEL` (and the control surface's `task_start`
  with `tool` and `model`) must name a listed tool and a model listed for it. Either may be given alone: the tool
  defaults to the policy tool, the model to the tool's own default. An unlisted choice, or any choice when the repo
  has no `task_tools`, is refused with `error:` and `try:` lines and starts nothing (D-154). The model reaches the
  tool as one argument after its own flag (claude `--model`, codex `--model`, omp `--model`), never through a shell
  string, and must be a short identifier: at most 64 letters, digits and `. _ - / :`, starting with a letter or
  digit; gemini takes no model. The start's record line carries the `model`, the task keeps it in its record, and a
  later `send` resumes on it while it is still listed. Without `--tool` and `--model` the task runs the policy tool
  on its default model, with or without a list.
- **Nothing a caller can widen:** `start` takes only `--prompt`, `--base`, and `--tool` and `--model`, which must
  come from the owner's `task_tools` (see above). The session runs the repo's policy `tool` (claude, codex, gemini or
  omp; no tool, or `shell`, is refused) once, without a terminal, on the prompt (`claude -p ... --output-format json`,
  `codex exec --json`, `gemini -p`, `omp -p --mode json`; the structured output carries the conversation id a later
  `send` resumes). It runs in the tool's no-prompt mode (what `--yolo` maps to) unless the repo's policy sets
  `task_yolo = false`; the key defaults to true and no caller can set it (D-139). With `task_yolo = false` the
  tool's own settings decide what it does without asking, such as a settings file `home_seed` copies in. It runs on
  `--net llm`, whatever the repo's `net` key says, unless the repo's policy sets `task_net = "dev"`, with the repo's
  caps (`mem`, `cpus`, `timeout`, `min_free`; `idle_timeout` defaults to 20m, as in a tick, but stays off for claude,
  which prints only at the end of its turn). It stages no GitHub text, so the public-tracker rule (#211) has nothing
  to refuse; since a task has no terminal, `emu run`'s own check would refuse staged public text outside
  `--net llm`. No `--include`, `--publish`, `--fresh` or `--force-linux`. A host agent with a shell can still run
  `emu run` itself with any flag (design section 1.2).
- **Prompt:** at most 64 KiB of UTF-8 with no NUL, not starting with `-` (a tool would read it as a flag). It is
  scanned with gitleaks as outbox drafts are (D-135): a finding, or a scan that fails, refuses the start and names the
  rule and line, never the value; without gitleaks a note says the scan was skipped. It reaches the tool as one
  argument, visible in the process list as every argument is.
- **Uncommitted changes:** `start` prints `note: <repo> has uncommitted changes; task NAME starts from branch BRANCH as
  committed and does not see them` when the host tree differs from HEAD.
- **Runner:** the runner is emu itself (`emu --no-input task runner ...`, hidden), started in its own session like
  the session watcher, so it outlives the caller, its terminal and its process group. It holds the machine slot
  `start` handed it, records itself in the task's record `$EMU_STATE/tasks/<repo slug>/<name>.json` (0600, written by
  emu only: state, detail, the runner's pid), runs the session, and logs it with the session's output (text the
  session wrote) to `~/Library/Logs/emu-task-<task workspace>.log`.
- **End:** a session that exits 0 is imported as `emu import --task NAME` would, with no override (rule R8): the task
  is `imported`, its branches under `refs/agent/<task workspace>/`. A refused import leaves it `refused`, with the
  refusal in the record and the log naming `emu import --task NAME REPO`, until that import succeeds (at a terminal
  the owner may add `--accept-risky`). A session that exits nonzero leaves it `ended` with nothing imported; when emu
  or the backend stopped the session, `detail` names why and the limit that applied, for example
  `the session exited 137 (oom: the memory cap of 6g (mem)); nothing imported`, and `end_reason` says it in one word
  (see **status**). A runner that dies without recording its end reads as `ended`. A session that exits 0 after
  writing a `## Questions` section in its handoff note leaves the task `waiting` instead, with nothing imported yet
  (see **send** below).
- **cancel:** `emu task cancel NAME [repo]` marks the task cancelled, sends its runner SIGTERM (which ends the
  session as for a schedule's tick), waits up to 90 seconds for it, and prints `task NAME: ended; its
  workspace is kept: emu import --task NAME REPO`. Nothing is imported; the workspace and HOME stay. A task that is
  not running or waiting is left alone (`nothing to stop`). A runner already importing finishes its import. A
  waiting task has no session or runner, so cancel ends it at once, keeping its workspace.
- **send:** `emu task send NAME --text TEXT [repo]` delivers TEXT by resuming the tool's conversation, by the id the
  first session printed, in a new session on the task's own workspace (design sections 5.4 and 13, D-151). It answers
  a `waiting` task or follows up an `imported` one. Like `start`, it takes a slot of the machine cap (refused when
  full, never queued), starts a runner (`emu task runner --resume`) and returns at once with `task NAME: running`.
  The new session keeps the first one's options: the tool the first session ran (not the policy's current one), the
  repo's caps, `--net llm` unless `task_net`, the no-prompt mode unless `task_yolo = false`. The resume forms are
  `claude -p --resume ID TEXT --output-format json`, `codex exec resume ID --json TEXT` and
  `omp -p --mode json -r ID TEXT`; #273 tracks the live per-tool check. When the session exits 0 its work is imported
  again (the branch tip moves, so the branch state drops back to `imported`), or the task waits again if it asked
  more.
- **What send refuses**, sending and recording nothing: a task whose session still runs; one that `ended`
  (cancelled, failed, past the waiting cap) or was `refused` (only the owner's `emu import --task` ends that pause), each
  with a `try:` line; a `gemini` task (its resume flags were never run for lack of a key, design section 13.3) and a
  `shell` task; a task whose session printed no conversation id (it ended first, or the id was not a UUID); text
  that is empty, over 64 KiB, not UTF-8, holds a NUL or starts with `-`; and a note in HOME that cannot be read to
  version it (D-152). The text is scanned with gitleaks as a start prompt is (D-135): a finding, or a scan that fails,
  refuses the send and names the rule and line, never the value. The scan does not stop source or other host data;
  what the sender may read decides that. The session record keeps the text's byte length and SHA-256, never the
  text (D-138); like a start's prompt it is visible in the process list as an argument.
- **Questions and waiting:** `emu-guide.md` tells the agent to ask instead of guessing: finish what it can,
  commit, write `~/emu-handoff.md` with a section headed `## Questions` (a level 1 to 3 heading, with a line under
  it) and end its turn. If the session exits 0, its own note (not one an earlier session wrote, D-152) has that
  section, and the conversation can be resumed, the task is `waiting`: its work is not imported yet,
  `allowed_actions` list `cancel` and `send` (`emu task send NAME --text '<text>' REPO`, the text a placeholder), and
  `emu task result` shows the questions in the handoff note, fenced and marked as the agent's words. A task that
  cannot be answered (gemini, no id) is imported at once. **A waiting task holds nothing:** the session has exited,
  so no container, no key forwarder (and so no held provider key) and no machine slot stay behind; each answer is a
  new session. A session could still use the note to hold its task for an answer that never comes, so a `waiting`
  task reads as `ended` (`detail`: `no answer came within the waiting cap of 1h0m0s; the workspace is
  kept`) once it has waited longer than 1 hour, well under a session's 8 h default deadline; `send` then
  refuses, and `emu import --task NAME REPO` brings the work back. The cap is a constant of emu, not a policy key.
- **status:** `emu task status [--json] NAME [repo]` says where the task stands. `--json` prints one object:
  `{"name", "repo", "state", "detail", "exit_status", "end_reason", "started_at", "updated_at", "deadline_at", "branches", "allowed_actions", "untrusted", "notes"}`. `state` is
  one of `running`, `waiting` (a session that ended its turn to ask a question, see **Questions and waiting**), `ended`, `imported` or
  `refused`; a task whose runner died, that was opened and never started, or that waited past the cap, reads as
  `ended`. `exit_status` is the tool's exit status once its session ran, `null` while it runs and for a
  session that never started. `end_reason` is why emu or the backend ended the session, one of `deadline` (`--timeout`),
  `idle-timeout` (the tool wrote nothing for `idle_timeout`), `disk-floor` (free space fell below `min_free`), `oom` (the
  memory cap), `signal` (emu was told to stop), `egress-lost` and `vm-exited` (macOS VM route), the same strings `emu log`
  shows; `null` when the tool exited on its own, the task was cancelled or its session never ran. `detail` names the
  limit that applied (`oom: the memory cap of 6g (mem)`, or `the default memory cap of 6g (mem)` when `mem` is unset; `idle-timeout: ... 20m`), so a caller can tell a job too big for
  `mem` from a tool that hung. `started_at` is when emu opened the task, `updated_at` when emu last recorded a change of
  its state (`null` for a task never started), and `deadline_at` when the running session's `--timeout` ends it (`null`
  unless the task is running and its session has started), all RFC 3339 in UTC. `branches` is the `emu ls --json` list (`{"branch", "commit", "state", "verify",
  "verify_state", "allowed_actions", "untrusted"}`): where each branch imported from the task's workspace stands,
  computed from refs and emu's own records. `allowed_actions` are the next valid steps, from the recorded state alone:
  `cancel` while the task runs or waits, `send` while it waits, `emu import --task NAME REPO` once it is `ended` or
  `refused` (marked `"owner_step": true`: no tool runs it, so the host agent shows it to the owner; actions a tool
  takes lack the field), none when `imported`. Each branch lists `emu review --task NAME --branch BRANCH REPO` while
  it is `imported` (the `task_review` tool runs it, so it is not marked), and `emu land --task NAME --branch BRANCH REPO`
  while it is `imported` or `reviewed` and its verify result does not flag the tip (marked `"owner_step": true`, as
  is a listed `emu import` or `emu verify` of a branch: `task_land_request` only asks the owner to land). No override
  is ever listed (`--accept-risky` stays a person's step), and no verify run, which has no `--task` yet. `detail` is
  the runner's record, which can quote an import refusal and so a path or branch name the session wrote: it is
  sanitized and the object is marked `"untrusted": true`. `notes` says in emu's words what could not be read.
- **result:** `emu task result [--json] NAME [repo]` returns what a subagent returns. Its `--json` object is the
  status's, with `branches` as the objects `emu review --json` prints for each branch imported from the task's
  workspace (commits, `blocking`, `accepted`, `review`, `hidden`, `large_files` and `secrets` flag lists, `verify`,
  `state`, `verify_result`), plus `"outbox_drafts"` (how many drafts the agent left in its outbox, `null` when they
  could not be read) and `"handoff"`: `{"text", "truncated", "untrusted": true}`, or `null` when the agent wrote no
  note. Without `--json` it prints the same as text, with the session's text between `BEGIN`/`END SESSION-AUTHORED`
  lines when stdout is not a terminal.
- **The handoff note:** `emu-guide.md` tells the agent to write one file, `~/emu-handoff.md` (`/home/agent/emu-handoff.md`
  in the HOME volume; `emu-handoff.md` in the agent's home on the macOS VM route, read from the store's `home.tar`),
  beside `~/emu-outbox/`, outside the workspace and never exported: what it finished and where, which step needs the
  host and why, and what it needs decided. emu reads it as it reads the outbox, through a helper container with no
  network and the HOME volume read-only (or from `home.tar` as tar data, following no symlink), and sanitizes it as
  other session text: control characters dropped, invisible ones shown as `<U+XXXX>`. A note over 16 KiB is cut
  there on a character boundary, with `"truncated": true` and a line saying so. The note is only displayed: nothing
  in it, nor any other field of the result, changes which actions emu lists or what it runs (design rule R5).
  `~/emu-handoff.md` is emu's own name in HOME, so `home_seed` refuses it as a destination. A note from an earlier
  session of the same workspace stays until the agent writes a new one. For a task resumed by `send`, emu versions it
  (D-152): it stores the note's SHA-256 on resuming, and a note with that digest when the resumed session ends is the
  earlier session's, so it neither holds the task waiting nor appears in `result` (`notes` says it is withheld).
  Nothing is written into HOME.
- **Session end:** at a terminal, `emu run` prints the note after its end-of-session lines and before it offers the
  import (`==> the agent's handoff note (its words, not emu's; ~/emu-handoff.md):`). With stdout piped it prints
  none of it; a program reads it with `emu task result`. A note that could not be read is reported as such, never
  shown as empty.
- **Machine cap:** the global policy key `machine_cap` (1 to 16, default 2) counts task runners, schedule ticks and
  the macOS VM slots in use, a task's or tick's own VM once. A start beyond it is refused at once with
  `error: the machine cap of N is reached (<holders>)` and a `try:` line to start again later, and a tick skips;
  nothing is queued (D-127). The cap never refuses an interactive `emu run`, but its macOS VM counts. The slots are
  locked files under `$EMU_STATE/machine/slots/`, held by the runner or tick while it runs, so a crash frees its
  slot.
- **Disk:** there is no per-task disk limit. The global floor (`--min-free`, policy `min_free`) still ends a session
  when free space on its disk drops below it. Every container session shares Docker's disk, so one task that fills
  it ends every session, including the other tasks and any interactive one (D-127).
- **Cleanup:** task cleanup keeps a task whose runner is running, as it keeps one in use.

### The task control surface (`emu host serve`)

A host agent reaches the task verbs as typed MCP tools, not through a shell (design sections 6.1 and 12.2, D-146).
The owner runs the server outside the host tool's sandbox, one per repo; the host tool starts the MCP front
`emu-taskctl` (built and installed by `just install`), which forwards bytes to the server's socket and holds no
authority of its own. It is not the MCP gateway `emu-mcpgw`, which serves remote MCP servers to sessions.

```sh
emu host serve ~/src/app
# emu host serve: the task control surface of /Users/me/src/app, on /Users/me/.local/state/emu/host/app-1a2b3c.sock
# MCP front for the host tool: emu-taskctl /Users/me/.local/state/emu/host/app-1a2b3c.sock
```

```json
{"mcpServers": {"emu-tasks": {"command": "/Users/me/.local/bin/emu-taskctl",
  "args": ["/Users/me/.local/state/emu/host/app-1a2b3c.sock"]}}}
```

- **Socket:** `$EMU_STATE/host/<repo slug>.sock`, mode 600 in a mode 700 directory, so only the owner's processes
  can connect. Under srt the profile allows connecting to this one socket path and reading the front's binary, never
  writing under `$EMU_STATE`, so a confined agent cannot replace the socket. The server holds
  `$EMU_STATE/host/<repo slug>.lock` while it runs: a second `emu host serve` for the repo is refused, and a socket
  left by a dead server is replaced. A path over 103 bytes (macOS's limit) is refused; set a shorter `EMU_STATE`.
  The server runs until Ctrl-C, SIGTERM or SIGHUP, then removes the socket.
- **Bound to one repo:** the repo is fixed when the server starts. No tool takes a repo, a path, a network profile or
  a flag; an argument a tool does not name, a value that is not a string or a missing required one refuses the call
  before it does anything, and a task name finds only that repo's tasks. A start runs as `emu task start` does (the
  repo's policy tool and caps, `--net llm` unless the owner's `task_net` says `dev`, D-127, D-137).
- **Tools:** `task_start` (`name`, `prompt`, optional `base`, `tool` and `model` from the owner's `task_tools`), `task_status` (`name`, optional `wait_seconds`), `task_result` (`name`, optional `wait_seconds`),
  `task_send` (`name`, `text`; `emu task send`: answers a waiting task or follows up an imported one, returns the
  start/cancel shape below),
  `task_cancel` (`name`), `task_review` (`name`, optional `branch`) and `task_land_request` (`name`, `branch`).
  status and result return the `--json` objects of `emu task status` and `emu task result`. `wait_seconds` (whole
  seconds as a string, default 0, capped at 120) makes either block until the task leaves `running` (it is
  `waiting`, `ended`, `imported` or `refused`) or the wait is up, then answer with its current state; a task that is
  not running answers at once, and a value that is not a whole number of seconds, 0 or more, refuses the call. The
  host profile gives the agent no shell, so this is how it waits (D-168). Start, send and cancel return
  `{"output": [emu's lines], "status": {...}, "untrusted": true}`. `task_review` returns the `emu review --task --json`
  object, or, with `branch`, `{"branch": {...}, "review": {"text", "truncated", "untrusted": true}}`: that branch's
  entry and the text `emu review --task NAME --branch B` prints (report, commits, diff, at most 256 KiB). It runs no
  repo code and does not mark the branch reviewed; that stays a person's step at a terminal.
- **Land request:** `task_land_request` lands nothing. It checks that the branch is one emu imported from the task and
  not already landed, records the request, prints `land requested: task NAME branch B at COMMIT; the owner lands it
  with: emu land --task NAME --branch B REPO` on the server's output, and returns `{"requested": true, "landed":
  false, "task", "branch": {...}, "owner_step": {"action": "land", "command"}, "note", "untrusted": true}`. The owner
  runs `owner_step`, which shows emu's own confirmation.
- **Untrusted text:** a result carries text a session wrote (branch names, commit subjects, paths, the handoff note,
  a refusal's detail, the diff) only inside objects marked `"untrusted": true`. A refused call returns `{"error",
  "untrusted": true}` with `isError`, since its message can quote the caller's arguments. An unknown tool is a
  JSON-RPC error.
- **Record:** every call, refused ones and unknown tools too, is a `call` line of the session record with surface
  `control` (see [Session record and quarantine](#session-record-and-quarantine)), and one line on the server's
  output; `emu log REPO` shows them as `call task_start NAME via control`.
- **What it does not stop:** the surface is one door. A host agent that still has a shell, an edit tool or a write
  tool can go around it (design section 1.2); the lock-down profile ([below](#the-host-tools-lock-down-profile))
  removes those tools and runs the agent under srt (confinement is required, D-147).

### The host tool's lock-down profile

`emu host setup`, `emu host run` and `emu host check` confine the host agent's tool (claude, codex or omp) so that the
control surface above is its only way to change anything: no shell, edit, write or web tool, emu's tools as its only
MCP server, and the tool itself inside Anthropic's sandbox-runtime (`srt`). Confinement is required (D-147,
D-153): emu starts a tool only under srt, and `emu host check` fails on one running outside it. It needs
`srt` 0.0.79 or newer (the profile uses the `{"path": ..., "literal": true}` entry form, which 0.0.78 lacks; docs/design-host-tasks.md records testing 0.0.83), installed with `npm install -g @anthropic-ai/sandbox-runtime` (which needs Node). For an older or unreadable `srt` version, `emu host setup` and `run` refuse, `emu host check` fails and `emu doctor` reports it missing, each naming the update command `npm install -g @anthropic-ai/sandbox-runtime@latest`.

```sh
emu host setup claude ~/src/app          # write the profile (claude | codex | omp); --print shows it and writes nothing
emu host run claude ~/src/app            # the launcher: the control surface runs outside, claude runs under srt
emu host run claude ~/src/app -- -p "start a task that fixes the login test"   # arguments after -- go to the tool
emu host check ~/src/app                 # drift, tools running unconfined, and what the profile cannot restrict
```

- **Files:** setup writes `$EMU_STATE/host/profile/<repo slug>/<tool>/` (`srt.json`, the tool's configuration,
  `options.json`, and for claude the guide `host-agent-guide.md`; owner-only, read-only to the sandbox) and what the tool must write under
  `$EMU_TMP/host/<repo slug>/<tool>/`. The sandbox never writes under `$EMU_STATE`, where the control socket is. Undo a
  profile by deleting those two directories.
- **The host-agent guide:** setup installs `internal/hostprofile/host-agent-guide.md` where the tool loads
  instructions: claude gets `--append-system-prompt-file` naming `host-agent-guide.md` in the profile directory;
  codex and omp read it as the `AGENTS.md` of their profile home (`$EMU_TMP/host/<repo slug>/<tool>/home` and `agent`),
  which the sandbox write-denies. It tells the agent to delegate with a task (`task_start`), read results as data (the
  fields marked `"untrusted": true`), show the owner the handoff note, ask for a landing (`task_land_request`; the owner
  confirms in emu's window and pushes), answer questions with `task_send`, never run or suggest an override
  (`--accept-risky`, `--yes`, `--force`) and never try to leave the sandbox. Nothing enforces this advice.
  `emu host check` fails when the installed copy differs.
- **No global configuration is edited.** `~/.claude`, `~/.codex`, `~/.omp` and the repo's own tool files stay as
  they are; no flag edits them. claude is started with arguments (`--setting-sources "" --strict-mcp-config
  --mcp-config --settings --tools Read,Grep,Glob`) and keeps the owner's login. codex (`CODEX_HOME`) and omp
  (`PI_CODING_AGENT_DIR`) get a home of their own and need one login there; setup prints the command (emu does not
  copy a login: two copies of a rotating one sign each other out).
- **What each profile has:** claude: reads only (`Read`, `Grep`, `Glob`) and emu's tools. codex: `danger-full-access`
  (its own sandbox cannot run inside srt), shell and the machine-acting tools off, web search off, emu's server only,
  srt's weaker network isolation; it has no file tool without its shell tool, so it reads nothing in the repo. omp:
  `read`, `grep`, `glob` and emu's tools, bash and web search off, MCP servers run in the session (not omp's daemon),
  extensions and skills off, and no MCP server from the repo (`.mcp.json`, `.omp/mcp.json`, `.codex/config.toml` and
  the other project sources omp reads): `mcp.enableProjectConfig` is false and `mcp.allowedServers` names emu's server
  and the `--mcp-config` ones. omp also gets these settings as a `--config` overlay in the profile directory, which
  outranks the repo's `.omp/config.yml`. srt: the repo's tracked files readable and nothing else under the home
  directory; the owner's temporary directories (`$TMPDIR`, `/private/tmp`) and `/Users/Shared` unreadable; the repo's
  untracked and ignored paths denied by name (made at each launch, so a file created later stays readable until the
  next one); writes only to the tool's own state (for codex and omp, only the named state in their private home, so
  nothing they load as configuration or instructions; for claude, `~/.claude` minus the configuration and
  instruction files the profile names and the files `~/.claude/CLAUDE.md` imports with `@path`, read at each launch);
  a path that holds `*`, `?`, `[` or `]` is given to srt as that path, not as a pattern, and setup refuses when a
  directory the profile puts a pattern under holds one (`EMU_TMP`, or the home directory for claude); the provider's domain (`api.anthropic.com`, or codex's `chatgpt.com`) as the
  only network host, and the repo's one control socket as the only Unix socket; `emu-taskctl` readable. The tool
  starts with the environment the profile names (`HOME`, `PATH`, the terminal and locale variables and the tool's own
  API-key variables), not the parent's.
- **`emu host setup` options:** `--print`; `--web` (leave the tool's server-side web search on: it runs at the
  provider, beyond srt, and its results are untrusted); `--domain HOST` (repeatable; omp reaches the provider of the
  model the owner picks, and only `api.anthropic.com` is allowed by default); `--mcp-config FILE` (local stdio MCP
  servers to keep, `{"mcpServers": {"name": {"command": "/abs/path", "args": [...], "env": {...}}}}`; they run inside
  the sandbox, so only what it lets the tool reach); `--refresh` (write the profile again from the options saved by
  the last setup). Options are saved, a setup without options resets them, and `emu host run` rewrites the profile
  at each launch, so hand edits to the generated files do not last.
- **`emu host run TOOL [repo] [-- ARG ...]`:** writes the profile, serves the control surface in its own process
  (outside the sandbox; log `$EMU_STATE/host/<repo slug>.log`) unless one already serves the repo, runs the tool
  under srt in the repo, and stops the surface when the tool ends. It exits with the tool's status.
- **`emu host check [repo]`:** exits non-zero on a profile file that differs from what setup writes now, named for what
  it gives back (shell, a file-writing or web tool, another MCP server, hooks, a wider srt allowance), on a tool
  running in the repo outside srt or under other srt settings (it reads `ps` and `lsof`), and on srt or the tool
  missing. A tool with no profile is reported and does not fail unless it runs unconfined. With an omp profile it
  warns of each file in the repo that omp reads MCP servers from and that declares one, and names its servers (the
  profile's overlay keeps them out of omp; the warning does not change the exit status). It warns about a codex configuration
  (`$CODEX_HOME/config.toml`, the repo's `.codex/config.toml`) whose MCP servers or hooks run outside codex's own
  sandbox while `sandbox_workspace_write.network_access` is on; the profile does not load such a file, a codex started
  directly does.
- **What the profile cannot restrict** (`emu host check` prints it per tool): the provider (everything the tool can
  read it can send to its domain); server-side web search (only the tool's setting turns it off); a tool started
  without `emu host run` (only reported, and only while it runs); the repo's `.git`; what stays readable outside the
  home directory (`/etc`, `/usr`, `/opt` with Homebrew's data, `/Library` and the like); claude's login keychain;
  codex's weaker network isolation, `danger-full-access` and its `apply_patch` tool (codex 0.173.0 has no setting that
  removes it; srt denies its writes); the repo's `.omp/config.yml`, which still sets what omp's overlay does not; the
  tool's own state, which a later session reads back, and for claude the part of `~/.claude` the profile does not
  name.
  Design section 6.2 records what was run for each tool and what was not.

## Checking the host (`emu doctor`)

`emu doctor` reports, per route, which of emu's requirements this host has and the command that fixes each missing one. It changes nothing and starts no session, VM or build. It exits 1 when a required check is missing; `--json` prints the checks as a document (see [Exit codes](#exit-codes)). The container route, on every platform: the `docker` CLI, the daemon, `docker buildx` (BuildKit, which `docker build` needs), `docker compose` (which starts the proxy), and the image built from this binary's assets (`emu build refresh`). Each fix is worded for the platform: Docker Desktop (or Homebrew's `docker-buildx` and `docker-compose`) on macOS, Docker Engine with its `docker-buildx-plugin` and `docker-compose-plugin` packages elsewhere. On macOS it also reports Xcode and Swift 6 (they build `emu-vm`), `emu-vm` beside `emu` and signed, `vm-pf` and its sudoers rule against the copy this binary ships (the checks `emu vm doctor` makes first), `srt` for `emu host`, the `com.emu.reap` LaunchAgent, and `binary of com.emu.reap` (the program its plist runs, whose `emu version` must be this binary's: `just install` replaces it); the golden image is left to `emu vm doctor`, which boots a clone. On Linux, where emu installs no scheduler, it looks for a crontab entry or systemd user timer that runs `emu reap` and, if none exists, gives a systemd user timer (`OnUnitActiveSec=10s`) and a crontab line to set up. The reaper checks never change the exit status, which is non-zero only when a container route check fails. A `credentials` line reports whether the env file (`$EMU_CONFIG/env`) exists, and its fix names what to put in it; it never reads the file or changes the exit status. A `docker compose` run that fails for lack of the plugin says so and names the package to install, instead of `proxy failed to start`.

## Shell completion

`emu completion zsh|fish` prints a static completion script. It is generated from the command table `emu` parses its command line with, so it offers exactly the commands, flags and values `emu` accepts (`--net llm|dev`, the tool names) and never queries Docker at Tab time. Install it once and regenerate it after upgrading `emu`:

```sh
emu completion zsh > ~/.zfunc/_emu                        # ~/.zfunc must be in fpath before compinit
emu completion fish > ~/.config/fish/completions/emu.fish
```

## One session per repo

One session runs per repo at a time: a second `emu run`, `emu run --fresh` or `emu rm` on a repo whose workspace is
in use exits with an error and deletes nothing. In use means a running container labelled with the repo's slug or a
held per-repo lock (`$EMU_TMP/locks/<slug>.lock`, a `flock` the kernel drops when the `emu` process dies). Different
repos run concurrently on the container route.

## Session watchers

`emu run` starts a detached `emu watch` process for each container session. The watcher waits for `emu run` to exit, running no docker command meanwhile; if it does exit first, the watcher enforces the session's deadline and `--min-free` floor until the container ends, then removes its sidecars and network. Its stderr is appended to `~/Library/Logs/emu-watch.log`. A watcher exits when its session ends; to list the running ones:

```sh
pgrep -fl 'emu watch'
```

A watcher still listed after its session's container is gone is a bug; check `emu-watch.log` and report it. `emu reap` (every 10 s) stops overdue containers that have no watcher left, and removes any orphan key forwarder (an `emu.session` container whose session container is gone or has ended). It also removes a verify run's sibling stage (`$EMU_STATE/siblings/emu-verify-…`) whose container is gone, as a killed `emu verify` leaves; a stage under ten minutes old, or whose container exists, is kept.

## Implementation and environment

The host CLI is one Go binary (`cmd/emu`, logic in the packages under `internal/`); only the scripts in `vm/host/`
(the root-owned pf helper `vm-pf`, its installer and the guest's scripts) are shell. The binary embeds
`compose.yaml`, `image/`, `proxy/`, `vm/host/` and the key forwarder's sources and writes them to
`~/.local/state/emu/assets/<digest>/` when a command needs them, so a copy of `bin/emu` runs from anywhere; `emu version`
prints its commit and asset digest. Each extraction removes other digests' directories that no process holds (a
running emu of another build keeps its directory until it exits). Docker volumes, networks and labels (`emu-*`,
`emu.*`) and environment variables (`EMU_*`) all use the `emu` name.

## Tracing a run (`EMU_TRACE`)

`EMU_TRACE=<file> emu run ...` records where the run's wall-clock time went: one JSON line per span, appended to
`<file>` as the span ends. It is off unless the variable is set. emu reads it once and removes it from its own
environment, so no child it starts (the session watcher, a task's runner, `emu-vm`, docker, a session) inherits it,
and `just install` does not copy it into the reaper's plist. A file emu cannot use (a symlink, a directory, another
user's file, an unwritable path, a path inside `EMU_STATE` or `EMU_TMP`, whose contents are mounted into sessions) is
reported once on stderr and the run continues untraced. The file is created `0600`; an existing regular file of yours
is appended to. Tracing adds no signal handler: each span is written when it ends, with one `write(2)` and no fsync,
so a trace survives SIGKILL; spans still open at exit are written with `"open": true` and the exit time as their end.

The file is JSON Lines. Each run starts with a header, `{"trace":1,"anchor_unix_ns":N,"pid":P}`: `trace` is the format
version, `anchor_unix_ns` the wall clock at emu's start, `pid` emu's process id. Every line after it, up to the next
header, is a span of that run. A span is

```json
{"id":7,"parent":3,"name":"docker network create","kind":"child","start_ns":1204000,"end_ns":88410000,"error":true,"waits_on":[5],"attrs":{"exit":1,"user_ns":2100000,"sys_ns":900000}}
```

- `id` is unique within the run, from 1; `parent` is the enclosing span's `id`, or 0 for the root. A span started with
  no parent in hand hangs under the run's root, `emu.run`, which starts at the header and ends when emu returns.
- `name` comes from a fixed table, in the alphabet `[a-z0-9 ._:/%[]-]` (`%`, `[` and `]` let a status line's constant
  format string be a name); anything else is written as `invalid`.
- `kind` is `work` (emu's own work), `child` (a child process), `poll` (a readiness poll) or `queue` (waiting for a slot,
  a lock or another party).
- `start_ns` and `end_ns` are nanoseconds since emu's start, read from the monotonic clock; add `anchor_unix_ns` for a
  wall-clock time.
- `error` (only when `true`) says the step failed; the error text is never recorded.
- `open` (only when `true`) says the span had not ended when emu exited; its `end_ns` is the exit time, so its duration
  is a lower bound. Count these apart from finished spans.
- `waits_on` (only when non-empty, at most 4) lists spans this one could not finish before: a dependency, which parent
  and child are not.
- `attrs` (only when non-empty) holds integers from a closed set: `exit`, `user_ns`, `sys_ns` (a child's status and CPU
  time), `polls`, `probe_ns`, `sleep_ns`, `ready_lo_ns`, `ready_hi_ns` (a poll's count, time probing, time sleeping,
  and the window, on the trace clock, in which its target became ready). `sleep_ns` is the poll's time outside its
  probes; `ready_lo_ns` is the start of the last failed probe, or the poll's start when none failed, and `ready_hi_ns`
  the end of the first successful one; a poll that never succeeded has no window.

Lines appear in the order spans end, not start. A run with no `emu.run` line did not reach exit (it was killed or
crashed); its spans up to that point remain. Runs appended one after another to one file stay separable by their
headers; two emu processes tracing to one file at once interleave and cannot be told apart.

`emu vm golden provision` is traced as `golden.provision`, holding the stages `golden.fetch`, `golden.boot-provision`
(`golden.clone`, `golden.start`, `golden.wait-ssh`, `golden.steps` with one `golden.step` per `[i/N]` step, and
`golden.shutdown`). Each status line is also a span named by its constant format string (`provision [%d/%d]: %s`); the
step's text and the other arguments, which hold paths and tool specs, are not recorded.

`EMU_PPROF=<dir>` writes a CPU profile of the `emu` process to `<dir>/emu-<pid>.pprof` (created `0600`, the directory
`0700` if missing; a directory inside `EMU_STATE` or `EMU_TMP` is refused). It is off unless set; emu removes it from
its own environment like `EMU_TRACE`, and `just install` does not copy it into the reaper's plist. A run of about 3 s
at 100 Hz gives few samples, so start from the report's per-span work/wait split and use the profile as a supplement:
`go tool pprof bin/emu <dir>/emu-<pid>.pprof`.

A `proc.exit` span is the lifetime of a process emu started and left running (`emu-vm`, the VM tunnel's `ssh`, a key
forwarder, the tool's `ssh`). It hangs under the step that spawned it and can end after that step does, so a reader
checking that spans nest should leave it out. A background poll that runs for the whole session, such as the VM
route's `egress.watch`, hangs under `emu.run` instead. On the VM route the `tunnel` span runs from the tunnel's `ssh`
spawn until the self-check returns, the first traffic through its forward; `self-check` lists it in `waits_on`.

A session's run splits `emu.run` into three phases, each holding that part's steps: `session.start`, from entry
until the tool's process is spawned (the container route's `docker run` client, the VM route's tool `ssh`);
`session.run`, while the tool runs; and `session.end`, teardown and the work after it. A run refused before its tool
started has only `session.start`, marked `error`. The tool's exit status is not an `error`. On the container route
`session.run` holds `container.started`, an instant (`start_ns` equals `end_ns`) at the time Docker reports it started
the container: the gap before it is the daemon's create and start. Docker's clock places it, so it carries that clock's
skew. The session watcher and the published ports' listeners run in the background for the whole session: `watcher` and
`publish.serve` hang under `emu.run`, and the teardown steps that end them, `watcher.end` and `publish.close`, list them
in `waits_on`.

On the container route `plan` holds `plan.env` (the provider environment, and any key commands it runs), `plan.siblings`,
`plan.credentials` (the host credentials' key commands), `plan.key-image`, `plan.mcp`, `plan.hooks`, `plan.precheck` and
`plan.container`. A key command is a child named `exec other`: neither its command line nor its output is recorded.
`work.check` and the sidecar and network teardown steps nest under their phase; the image-extension inspect nests under
`image.check`. The `git` that decides whether a linked worktree takes its main worktree's policy table is named like any
`git` child but hangs under `emu.run`, since the policy lookup is called from too many places to pass it a parent. The
per-second disk check of a running session is not traced.

On the VM route `emu-vm` reports how long its own stages took, as durations on its monotonic clock, never timestamps, and
emu places them as child spans on its own clock. `vm.start` runs from `emu-vm run`'s spawn to its start line (the JSON
line on its stdout) and holds `vm.config` (building the configuration and the machine), `vm.start-call` (the call that
starts or restores the VM) and `vm.start-callback` (from that call's return to its completion callback), laid back to
back and ending at the start line; time `emu-vm` spent between them is not shown. `vm.clone` holds `clone.copy`,
`clone.identity` and `clone.restrict` from the `emu-vm clone` spawn, read from the `clone stages ...` line it prints on
stderr. A report whose stages sum to more than the time emu saw the process run is dropped. The start line names its
format (`"proto"`); `emu vm doctor` and a session's doctor refuse an `emu-vm` whose binary lacks the format this emu reads
(rebuild with `just install`), and an old line without durations still starts a session, with no child spans.

A trace never holds argv, environment values, paths, repo names or slugs, file contents or error text: names come from
fixed tables (a child is `docker network create`, `git merge-base`, `ssh`, or `exec other`), and the API takes no
free-form string. It does show the run's shape and timing (which steps ran, for how long, and which commands failed),
so keep traces private.

`just trace-report <file>...` (`go run ./internal/tracereport`) reads trace files and prints, in ms, each run's
phases and untraced time, then over the runs it analyses: the phases' p50, p90 and max (p95 only from 20 samples on);
the critical path through `session.start`; every span's duration, open and failed counts, how often it is on the path
and its slack off it; the polls' probes, sleep and ready window; and the child processes' CPU time. `session.run` and
`session.end` are reported only as durations, so post-session work (export, handoff, the import offer) stays out of
the path. The path is found per run by walking back from `session.start`'s end: at each span the walk enters the
child that finished last before its cursor, and time no child on the path covers is the span's `self`. A span that
lists `waits_on` and was entered while that span still ran is charged only after it, and the walk continues in it.
Each link's self time is split into `cpu` (a child's user and system time), `probe` and `sleep` (a poll's), `queue`,
and `other` (a child's off-CPU time, or emu's own work, whose CPU time a span does not measure). Slack is how much
later an off-path span could end before it would join the path. A run's untraced time is, in `session.start` and in
every `work` span with children, the time none of its children covers (a `proc.exit` child does not count; a poll's
sleep and a child process's own window are accounted by their kind, not untraced); above 5 % of
`session.start` the run fails, the report names the span with the largest gap, leaves the run out of the
distributions and exits 1. A run with no `session.start` (another command's) is analysed from `emu.run`; a run with
neither, or whose analysed span is open or failed, is listed and left out.

`just trace-start <container|macos> [N]` (macOS only) runs one warm-up and then N (default 20) session
starts of a no-op tool, `emu --no-input run shell <fixture> -- true`, with `bin/emu`, and reports the warm-up as the
cold start apart from the N warm ones. The fixture repo of each route is `$TRACE_REPO_CONTAINER` or
`$TRACE_REPO_MACOS`, exported in your `private.just`. Everything goes to
`${TRACE_DIR:-<EMU_STATE's parent>/emu-traces}/<date>-<label>/` (mode 0700; not under `EMU_STATE`, where emu would
refuse the trace): one trace and one output log per run, `meta.json` (the fixture's path, size and file count, the emu
version), `runs.jsonl` (each run's exit status, wall time, 1-minute load average at its start and end, whether it went
over the core count, and whether the `com.emu.reap` agent ran during it) and `report.txt` (the runs and both reports,
with no path in it). It refuses to start while the load average is above the core count or another `emu` process
(other than the reaper) or an `emu-vm` runs; `FORCE=1` measures anyway and the runs over the limit are flagged. A
failed warm-up stops it; a later run that fails is recorded and left out of the reports. The baseline of both routes is in [session-start-baseline.md](session-start-baseline.md).

## Workspaces

```sh
emu ls                                # every workspace on both routes
emu rm [--force] [repo|workspace]     # one repo's workspaces and HOMEs
emu gc --older-than 30d               # list what would go; add --delete to remove it
```

`emu ls --json` prints `{"workspaces": [{"route", "workspace", "size_bytes", "last_used", "unimported": {"commits", "dirty", "unknown"}, "repo"}], "images": [{"workspace", "image", "state"}], "other_volumes": [...], "containers": [{"name", "status"}], "sessions": [{"route", "workspace", "name"}], "complete", "notes": [...]}`. `size_bytes` is `null` when unmeasured, `last_used` (RFC 3339) when unknown; `unimported.unknown` says why the work could not be measured and is `""` otherwise; `complete` is `false` when a backend could not be listed (`notes` say which); `containers` is `[]` without Docker; `sessions` are the live sessions that are no container: each running macOS VM (route `macos`), named after the clone it runs in (`VM <slug>-<pid>.bundle`).

Each workspace in `emu ls --json` also carries `"allowed_actions": [{"action", "command"}]`: `import` (`emu import REPO`) when the workspace holds work `emu import` has not brought back or cannot be measured (`unimported.commits` above 0, `dirty`, or `unknown` set), then `review` (`emu review REPO`); `[]` when `repo` is `""`. For a task workspace both carry `--task NAME` (`emu import --task NAME REPO`). The field's rules are under `emu review --json` below.

Each workspace in `emu ls --json` also carries `"task"` and `"parent"` (the task's name and the slug of the repo it belongs to for a task workspace, [design](design-host-tasks.md#43-workspace); `""` for a repo's own workspace) and `"branches": [{"branch", "commit", "state", "verify", "verify_state", "allowed_actions", "untrusted"}]`, where each branch imported from the workspace (`refs/agent/<workspace>/*`) stands (`[]` when none, or the repo is unknown or gone). Text `emu ls` shows the task as `NAME of PARENT` in its TASK column and lists the same states under `branches`. The state is computed on the host from refs and emu's own records, never from session text:

- `state` is `imported` (the tip has not been shown by `emu review --branch`), `reviewed` (that command showed this exact tip; a tip that moved afterwards is `imported` again), `landed` (the repo's checked-out branch holds the tip: it is an ancestor, or merging it would change nothing, as after an `emu land --apply` you committed or a cherry-pick) or `pushed` (that branch's upstream holds it the same way; none configured is never pushed). A branch with no imported ref is `unimported`; the work then still sits in the workspace (`unimported` above), and `emu import` is its next step.
- `verify` is `passed`, `flagged` (the verify command failed, timed out or could not start) or `not_run` (no verify command in the policy, no stored result for this exact tip and command, or emu did not try). `not_run` is never reported as `passed`. `verify_state` is the finer class, as `emu review --json` names it under `verify.state`: `not_run`, `could_not_start`, `timed_out`, `failed` or `passed`.
- `allowed_actions` is the next valid step for `state`: `imported` lists `review` (`emu review --branch BRANCH REPO`), plus `verify` (`emu verify --branch BRANCH REPO`) when the policy sets a verify command and the tip has no result that ran; `imported` and `reviewed` list `land` (`emu land --branch BRANCH REPO`, which still asks the owner's confirmation) unless the verify result flags the tip; `landed` and `pushed` list none. Never an override. A task workspace's branches list `review` as `emu review --task NAME --branch BRANCH REPO`, `verify` as `emu verify --task NAME --branch BRANCH REPO` (same rule as the repo's branches), `land` as `emu land --task NAME --branch BRANCH REPO` and, for a branch with no imported ref, `import` as `emu import --task NAME REPO`. A workspace that is neither the repo's own nor a task's lists none.

`emu review --json` carries the same `"state"` and `"verify_result"` (the `verify` above) on each branch, and its text report a `state:` line.

`ls` prints, per workspace: route, name (the slug), size (clone and HOME together), when a session or
`emu import` last used it, the work deleting it would lose, and the repo it was seeded from. `emu run` and
`emu import` record the repo and date in `~/.local/state/emu/workspaces/<slug>.json` (`EMU_STATE`); a
workspace not used since that record existed shows its creation date. Below the workspaces, `ls` lists the running emu
containers (with Docker running) and, under `running macOS VM sessions:`, each live VM session: route, workspace and
clone. A VM is live while its `emu-vm` holds the clone's lock, which it does until it exits.

Unimported work is the commits on the workspace's branches, tags and stash entries, its HEAD and its linked worktrees' HEADs that no ref of the
host repo reaches (imported ones sit under `refs/agent/<slug>/*`), and uncommitted changes, in the clone or in a linked
worktree, other than those the last `emu import` brought back as `emu-wip-export` or `emu-wip-worktree/<name>` and
untracked build output (see Build output and caches). A seeded commit the host has since dropped from every ref counts
too. It is measured where export runs: in a network-less container with the volumes mounted read-only (`ls` probes
each container workspace in a container of its own, so one repo's git filters never see another repo's workspace); on
the macOS VM route it is the probe the last export stored, compared with the host as it is now (no VM boots).

A `git worktree` an agent adds in a session belongs inside the clone (for example `git worktree add .worktrees/<name>
-b wt/<name>`): the macOS VM keeps only the clone between sessions, and a container's export reads only the workspace
volume (`/work`), so a worktree elsewhere (`../<repo>-wt/<name>` on the VM; `/tmp` or home in a container) is not kept with the workspace and its
uncommitted work is not reliably exported. Its branches are the clone's branches and import like any other. On the
container and macOS VM routes
`emu import` also commits each linked worktree's uncommitted work, with the same build output and context paths left
out, to `emu-wip-worktree/<name>` (`<name>` is the worktree's directory under `.git/worktrees`; not
`emu-wip-export/<name>`, which git cannot hold beside `emu-wip-export`), on top of its HEAD; a clean worktree adds
nothing, and a detached one whose commits no branch holds exports its HEAD there. Likewise each stash entry (`git stash`) arrives as `emu-stash/<n>`, newest first, and each tag whose commit no branch holds as `emu-tag/<name>`. The clone's own `emu-wip-export` never
includes a worktree inside it. These branches are rewritten at every export, so `emu-wip-worktree/*` is emu's. A
worktree whose directory is gone is named in the export output and its committed state still exported, then its
metadata is pruned (`git worktree prune`: no directory is deleted, locked worktrees are kept); a worktree that cannot be
exported fails the import with its path named. On the same routes `emu clean` and the build-size measure cover each
linked worktree's build output too (see Build output and caches).

`rm` deletes one repo's workspace and HOME (logins, caches) on both routes, all or nothing, and prints the space
reclaimed. It asks `[y/N]` first; `--force` skips the question and, as below, deletes unimported work too, and without a terminal `--force` is required. It takes a repo path, a workspace name from `ls`, or a repo's basename when exactly one workspace's repo path ends in it (several matches are listed). A path or workspace name wins, except that a bare name which is a directory inside a larger work tree (not its root) and also names a workspace or a known repo is refused with both readings and the command for each (`emu rm ./app` or `emu rm <workspace>`), since `--force` would delete unimported work for the wrong one. It refuses while a session is live, and, unless `--force`, while a workspace holds unimported work or its work cannot be measured (repo
moved, deleted or not recorded). `emu run --fresh` applies the same check to the clone. When a session ends, `emu run`
prints a warning if the workspace holds unimported work; nothing is imported or merged automatically. A repo's task workspaces go with it, their quarantine marks included, in the same removal: `emu rm` refuses, before removing anything, while one of them is running (`try: emu task cancel NAME REPO`) or holds work `emu import` has not brought back (`try: emu import --task NAME REPO`), and `--force` does not override that for a task; `emu rm --force WORKSPACE` of the task's own workspace discards it.
`emu import` holds the per-repo workspace lock, so it is refused while a session for that repo is running or another emu command holds the repo. While it writes into the repo's git directory it also holds that directory's lock (`$EMU_TMP/locks/gitdir/`), which a linked worktree of the repo shares: an import from another workspace into the same git directory, such as another task's ([docs/design-host-tasks.md](design-host-tasks.md) section 4.3), waits for it and says so.

`emu import --task NAME [repo]` imports the workspace of the repo's task NAME instead of the repo's own, with the same checks and the same `--accept-risky` gate, to `refs/agent/<task workspace>/*`; it is how the owner brings back a task that was cancelled or whose own import refused, and its success marks the task `imported` (see [Delegated tasks](#delegated-tasks)).

`gc` selects workspaces last used longer ago than `--older-than` (`30d`, `12h`) and larger than `--larger-than` (`2g`),
whichever are given; a workspace whose date or size is unknown does not match. It lists them with the space they hold;
`--delete` removes them after a `[y/N]` question (`--force` skips it; without a terminal `--delete` needs it, and it never deletes unimported work). Workspaces that are in use, hold unimported work or cannot be measured are listed as kept;
remove those with `rm --force`. On the container route the space is freed on Docker's disk, the VM filesystem holding
every volume.

A workspace follows the repository, not only the path. Seeding records the host repo's root commit ids
(`git rev-list --max-parents=0 HEAD`, sorted) in the volume's `emu.roots` label, the host record and the VM store's
`meta.json`. `emu run`, `emu import` and `emu sync` compare them with the repo at the path, and `emu rm <path>` compares
the host record. A different repository (a new clone where the old one was deleted, or a slug collision) is refused:
`workspace <slug> was seeded from <repo>; this is a different repository (emu rm <slug> deletes the old workspace, emu
run --fresh re-clones)`. `emu rm <slug>` still works. So does `--fresh`, which re-clones: when the host record names another
repository than the one at the path, it discards that workspace's HOME too (its logins, tool settings and caches
belong to the other repository), as `emu clean --home` does, and says so in the question it asks before deleting anything.
The record takes the new identity, and forgets the HOME's recorded use, the outbox's filed record and the tool-config
manifest, only once the deletion is done, so a `--fresh` that is declined or fails changes nothing. Only the host's record
is compared, so a workspace whose record was lost keeps its HOME under `--fresh`. Root commits are shared by forks, so a
fork at the same path still passes the identity check, and gets the original's clone and HOME; `--fresh` of a fork keeps
HOME like `--fresh` of the same repository does. `emu clean --home` or `emu rm` drops it.
A workspace with no recorded identity adopts the current repo's on first use, with one note.

A moved repo gets a new slug, so a new workspace; the old one shows as `unknown (repo moved or deleted)`. To keep its
work, move the repo back, run `emu import`, then `emu rm`. Volumes not named `emu-ws-<slug>` or
`emu-home-<slug>` are listed separately; remove them with `docker volume rm`. On the macOS VM route the entries (stray session clones, scratch bundles from a provision or doctor, other files in `vm_dir` or the workspace store) are paths; no emu command removes them, so delete the directory once no emu VM is running. `emu ls --json` lists both kinds in `other_volumes`.

A workspace whose session left its clone unexported shows as `unknown (a session left its clone unexported; emu import recovers it)`.

## Session record and quarantine

```sh
emu log [--json] [repo]              # what ran in the repo's workspace and its task workspaces, and what came out of it
emu quarantine [repo]                # stop its sessions and freeze its workspaces; deletes nothing
emu quarantine --lift [repo]         # after asking, at a terminal only
```

`emu run`, `emu import`, `emu outbox --file` and `emu quarantine` append to `$EMU_STATE/sessions.jsonl` (0600; kept
forever, never rotated), one JSON object per line, each written in one `O_APPEND` write so concurrent emu processes
never interleave: `event` (`start`, `end`, `import`, `outbox`, `quarantine`, `lift`, `task`), `time`, `repo`, `slug`, and:

- `start` (once the backend starts the tool): `session` (the container's name, or the macOS VM clone's), `tool`,
  `route` (`container` or `macos`), `net`, `yolo`, `issues`, `prs`, `issue_list`, `publish` (policy and flag ports),
  `addr` (the session network's subnet, or the guest's address), `image` (the image id, or the golden), `pid` (emu run).
- `end`: `session`, `exit` (emu run's status) and `reason`: `exited` (the tool ended), `deadline` (`--timeout`),
  `idle-timeout` (no output for `--idle-timeout`), `disk-floor`, `oom`, `signal` (SIGTERM or SIGHUP to emu run: emu
  quarantine, `emu schedule rm`, a logout), `egress-lost` or `vm-exited` (macOS VM route); `error` when the backend
  failed. A session whose emu run was killed has no end line.
- `import`: `branches` (`branch`, `commit`, `accepted`: the blocking paths `accept_risky_paths` let through, `blocked`:
  the blocking paths found, `secret_scan`: `clean`, `findings`, `failed`, `skipped` or `not-run`, and `untrusted`),
  `accept_risky` (`--accept-risky` was given), `imported` (the refs were written), `error` (why it stopped). An import
  refused before its branches were assessed records only the error.
- `outbox`: `filed` (`file`, `sha256`, `issue` URL, `untrusted`), and `error` when filing stopped.
- `task` (a task action): `action` (`start`, `cancel`, `send`, `land`, `call`), `surface` (`terminal`, or `control` for
  the host agent's control surface), `task` (the task's name) and `workspace` (the task workspace's slug); `slug` is the
  repo's own. `start` adds `tool`, `model` (when the caller picked one from `task_tools`) and `yolo` (true when the task runs the tool's no-prompt mode, from `task_yolo`).
  `land` adds `branch` (the imported branch, the session's name), `commit`, `mode` (`merge` or `apply`) and `confirmed`
  (how the owner confirmed).
  `send` adds `send_bytes` and `send_sha256`: the text's length and hash, never the text. `emu task start` and `emu task
  cancel` write theirs (a cancel of a task that is not running is not an action); the land and send verbs write theirs
  through the same record API. `call` is one tool call on the control surface (`emu host serve`), written for every
  call, refused ones and unknown tools too: `call` (the tool), `task` and `workspace` when it named a task the repo
  has (`task` alone when the repo has none of that name, neither when the name was invalid), `branch` and `commit` (the
  branch a `task_review` or `task_land_request` named and its tip) and `error` (why it was refused); a call that acts
  adds the verb's own line as well (`start via control`). Sessions and imports in a task workspace carry the task's
  name in `emu log`.

Prompts, keys and draft text are never recorded. Fields that do not apply are left out. `emu log` prints the repo's
events and those of its task workspaces (`<repo slug>.<name>-<hex>`) oldest first, one line each with agent-chosen names sanitized; `--json` prints them as one JSON array (`[]` when
none). `emu denied` and `emu allowed` add the session that had each client address at the time, from the `start` and
`end` lines. A macOS VM's requests reach the proxy through its published ports, from the `emu-egress` network's gateway
address: while a macOS session's `start` and `end` lines cover the time they are that session's, otherwise they are the
guest's own background traffic (see [Customising the allowlist](#customising-the-allowlist)).

`emu quarantine` marks the workspace record (`$EMU_STATE/workspaces/<slug>.json`, `quarantine.since`); a repo with no
workspace yet gets a record, so its first run is refused too. It marks each task workspace of the repo the same way
([docs/design-host-tasks.md](design-host-tasks.md) section 4.3), and no new task opens while the repo is marked. While
marked, `emu run` (with `--fresh` too), `emu import`, `emu sync` and `emu clean` refuse with `try: emu log REPO`, a
schedule's tick skips with the reason in its log (and a notification when it has `--notify`), and `emu gc` and task
cleanup pass the workspace over. Then, for the repo's workspace and each task workspace, it sends SIGTERM to the emu
command holding the workspace lock (an `emu run` stops its container, or ends its VM's tool and exports, as on a
logout; an `emu import` stops) and waits up to two minutes for it, stops any session container still running, and
reports a macOS VM still running without its emu run. Nothing is deleted. It prints a `docker run` with both volumes
mounted read-only under `/inspect`, `--network none` and the usual hardening, running `bash --norc --noprofile`
(nothing from the workspace runs unless you run it), the macOS VM store's directory (`$EMU_STATE/vm/ws/<slug>/`:
`repo.tar`, `home.tar`), and each task workspace's name. `--lift` asks first, refuses without a terminal on stdin and
stdout or with `--no-input` (a host agent may quarantine, never lift), and removes every mark it set; `emu rm --force REPO`
discards the workspaces, the task workspaces and every mark, refusing while a task runs or holds unimported work (`emu rm --force WORKSPACE` discards one task workspace). `emu outbox --file` refuses
while quarantined (`try: emu log REPO`): the drafts came from the suspect session; `emu outbox` and `--show` still
list and print them.

## Build output and caches

Build output stays in the workspace and downloaded dependencies in the repo's own HOME; nothing is shared between
repos, because the agent can write all of it and a shared cache would let one repo's session plant inputs for another's.
Both persist between sessions of a repo, so a repeat session reuses compiled dependencies (and anything else a session
left in HOME: see [What persists in HOME](concepts.md#what-persists-in-home)). `--fresh` re-clones the workspace and so
rebuilds its output, and keeps HOME's caches (unless the workspace was another repository's); `clean --home` deletes HOME and keeps the clone; `rm` deletes both. The
languages come from the host repo's tracked marker files, at the root or one directory down, never from the workspace.

| Language | Marker files | Build output in the clone | Caches in HOME |
|---|---|---|---|
| Rust | `Cargo.toml` | `/target/` | `.cargo/registry`, `.cargo/git`, `.rustup` (cleared too; the entrypoint reseeds it next session) |
| Node | `package.json` | `node_modules/` | `.npm` |
| Swift | `Package.swift` | `/.build/`, `/build/`, `DerivedData*/`, `*.xcresult/`, `*.xcodeproj/` | `DerivedData`, `SourcePackages`, `.cache/swiftpm` (Apple route) |
| Elixir | `mix.exs` | `/_build/`, `/deps/` | `.hex`, `.cache/rebar3` |
| Go | `go.mod` | none | `go/pkg/mod`, `.cache/go-build` |
| Python | `pyproject.toml`, `requirements.txt`, `setup.py`, `uv.lock` | `/.venv/`, `__pycache__/` | `.cache/uv` |

Rust's toolchain state is also per repo, in HOME: `~/.rustup` holds links to the image's toolchain (and a 105 MB copy of its compiler library) plus whatever a
session installs (a pinned channel, components, targets, a nightly with `miri`). It counts in `ls` and goes with `rm`,
and a repo that pins a toolchain other than the image's grows it by that toolchain's size (hundreds of MB to over
1 GB) at the first session, downloaded through the proxy. The image's entrypoint (`image/emu-entrypoint.sh`) seeds it.

A leading `/` anchors the pattern at the repo root, so a source directory that shares a name deeper in the tree is never
taken for build output. A root-anchored pattern is also anchored at every directory that holds one of the language's
markers: `gpy-agent/Cargo.toml` adds `/gpy-agent/target/`. The table is `CachePolicy` in
`internal/repo/buildcache.go`. For a detected language, the untracked files under its build-output directories are not
part of `emu import`'s `emu-wip-export` commit, do not count as unimported work for `ls`, `rm` and `gc`, and cannot be
named by `--include` or the policy's `include` (build them in the sandbox instead). Tracked files below those
directories still export and still count.

Generated state that no marker names (`output/`, a `.venv/` built by a script, `.moon/cache/`) is declared per repo in
the [policy file](#policy-file) with `build_output = ["/output/", "/.venv/", "/.moon/cache/"]`: gitignore directory
patterns ending in `/`, anchored with a leading `/` (required when the pattern has more than one directory) or matching
at any depth without it (`logs/`). They are read from the host's policy file only, never from the repo, and are treated
exactly like the table's patterns: measured by `--max-build`, deleted by `clean`, left out of the export and of
unimported work, refused by `--include`. `emu policy show` prints the detected patterns as `build_output ... # default`
and the declared ones as `# policy [repo]`.

```sh
emu clean [--home | --caches | --lang NAME[,NAME]...] [--force] [repo|workspace]
```

`clean` deletes that build output on both routes; `--caches` also deletes the HOME directories above (logins and tool
config stay). It names the languages of the repo's tracked files, or the `--lang` given, which a workspace of a moved
repo needs, plus the repo's policy `build_output` when the repo is known. It asks `[y/N]` first (`--force` skips the question; without a terminal it is required). It refuses while a session is live, deletes
nothing that export would carry, and prints the workspace size before and after. On the container and macOS VM routes
it also deletes the build output in each linked worktree (`git worktree add` in a session), each pattern anchored at that
worktree's root, and the build-size measure below counts it, so the two agree. A worktree whose directory is not in the
workspace is named in the output and left alone; a build-output directory that holds a worktree (`git worktree add
target/x`) is named and kept whole, its worktree's own output still deleted, and is not counted.

`clean --home` deletes the repo's HOME instead, on both routes: the volume `emu-home-<slug>`, or the macOS VM store's
`home.tar` with its `home_seed` record. Logins, tool settings, shell history, caches and anything an earlier session
left for the next one go; the clone and its unimported work stay. It asks the same way (naming what is lost), refuses
while a session is live, and on the macOS VM route refuses while a stopped clone has not been recovered into the store
(`emu import` first). It also clears the host's record of how that HOME was used and its tool-config manifest (see
[What persists in HOME](concepts.md#what-persists-in-home)). It takes no `--caches` or `--lang`.

Nothing deletes build output automatically. `emu run` measures the repo's build output and HOME caches (what `clean
--caches` would delete) at session start (on the macOS VM route the caches only: the clone holds no build output yet; the build output is measured at session end, see below) and prints a warning when they exceed `--max-build` (default 5g,
bound like `--min-free`: a whole number with an m, g or t suffix, bare = MiB, greater than zero). A measurement that
fails is reported and does not stop the session. On the container route the measurement runs in the background while the
session starts, and the start waits at most 2 seconds for it: a warning that is ready by then prints ahead of the tool, a
later one after the tool exits, and a measurement still running when the session ends is dropped, with no warning. On the macOS VM route the build output is measured once more in the guest at the start of the export, before it is removed, so output a session left above `--max-build` warns at its end; a measurement that fails prints one line and the export goes on. On the macOS VM route the export also warns when the `home.tar` it stored is larger than `--max-home` (default 1g, bound like `--max-build` except that `0` turns it off): one `warning:` line naming the size, the limit, the roughly 7 to 29 s per GiB per session that a large HOME adds (about 7 for a few large files, about 29 for many small ones; measured, see [session-start-baseline.md](session-start-baseline.md#home-size-2026-12-08-376)) and `emu clean --caches` or the policy key `home_exclude` as the remedies. It reads the stored file's size, asks the guest nothing and never fails or delays the export; the container route has no such warning. Free
space with `clean`, or `gc --larger-than` for whole workspaces;
`--min-free` still stops a session when its disk fills.

An `--include PATH` (repeatable; relative to the repo root, never `.git`) is resolved when the command line is parsed and again right before the copy. If it then reaches a different file (replaced, or turned into a symlink out of the repo), `emu run` refuses and copies nothing. The remaining window is one lookup before `tar` reads the path. The policy key `include = ["vendor"]` in a repo's table is applied the same way at every `emu run`, before the `--include` paths (a flag adds to it; a path named by both is copied once). If the path, or a file or directory below it, matches the `home_seed` deny list (see [Owner config in HOME](#owner-config-in-home)) or is a nested `.git`, `emu run` prints a warning naming it and copies it anyway: `include` is your explicit choice and returns with an import, unlike `context` and `siblings`, which refuse. Each run re-tars and re-copies the paths: for a `vendor/` of 613 MB in 19,053 files the host side took about 1 s and a 654 MB staging tar in `$EMU_TMP`; the copy into the volume was not measured.

The policy key `context = ["AGENTS.md", ".claude"]` (container and macOS VM routes) is for untracked agent instructions the host keeps out of git (for example in `.git/info/exclude`). The paths must exist, must not be tracked on the host, must not overlap an include path, and must be literal names (no `*`, `?`, `[` or `\`); neither a path nor anything below it may match the `home_seed` deny list or be a nested `.git` (refused, naming the file); they get the same resolve-twice and symlink checks. At every session start emu deletes the clone's previous copies and copies the host's in, and writes the paths to a marked block of the clone's `.git/info/exclude`, so `git status` stays clean and `git add -A` never stages them. Export and the unimported-work measure leave them out even if the session edits that file, so an uncommitted edit never reaches an import. A session that force-adds a context path (`git add -f`) and commits it is caught at import instead: any change at or below a context entry blocks with `context <entry>: committed in the session`, and only `--accept-risky` lets it through (`accept_risky_paths` does not). Edits a session makes to a context path are discarded at the next start, tracked or not (a tracked path is replaced in the work tree with a warning naming it, and the next import blocks until the workspace stops tracking it; `emu run --fresh` re-clones); edit the host's copy instead. Removing a path from the list removes its copy at the next start. `emu sync` does not copy context. On the macOS VM route the copies wait in the host store and the guest applies them at the session's start.

### Sibling directories (`siblings`)

A repo that symlinks helpers into a sibling checkout (`scripts/gate.sh -> ../../../you/scripts/gate.sh`) finds nothing there in a commits-only clone. The repo-only policy key `siblings = ["../../you/scripts"]` (container and macOS VM routes) lists host directories, each given relative to the repo root, that a session gets a read-only copy of at the same position relative to the session's repo root, so the repo's relative symlinks resolve.

- **Entries.** Each must resolve, on the host, outside the repo (a name that starts with `..` once cleaned) and must not be the repo or a directory that holds it. It must exist and be a directory (its `.git` is skipped, never copied), hold no symlink that leaves it, no file or directory on the `home_seed` deny list (credentials, tokens, keys, `.env`, session stores; the entry's own directory name too, so `../.kube` is refused) and nothing of emu's own (its config, state and temp directories); no entry may land on or inside another. All files together are capped at the `home_seed` limit (64 MiB). Any of these refuses `emu run` before anything is copied, naming the path.
- **Placement, container route.** The clone is `/work/repo`, so `../../you/scripts` lands at `/you/scripts`. The copy is made on the host in emu's state directory (`$EMU_STATE/siblings/<slug>`, rebuilt at every start, deleted by `emu rm`) and bind-mounted read-only into the session's container only, at that path. It lies outside the workspace and HOME volumes, so the export, status and clean containers never see it. A path under `/work`, `/home`, `/tmp`, `/usr` or another top-level directory of the image, or `/emu-context`, is refused: the root sits two levels below `/`, so use `../../NAME`.
- **Placement, macOS VM route.** The clone is `/Users/agent/work/repo`, so `../../you/scripts` lands at `/Users/agent/you/scripts` and `../../../you/scripts` at `/Users/you/scripts`. The guest admin's `sudo` installs the copy as root with every write bit dropped, after deleting the paths the last session installed (the host's record, `siblings.applied` in the store). The copy is root-owned and read-only, but the agent can hide it by renaming a parent it owns; emu puts it back at the next start. The installer walks each path from `/Users` one component at a time and never follows a symbolic link; below the agent's home every parent must be root-owned (missing ones are created as root). A parent the agent replaced makes the session start fail naming the path. A path outside `/Users`, under `/Users/Shared` (writable by every account), the agent's own home, startup files (`~/.*`), `~/Library`, `~/work` and `~/emu-outbox` are refused. Root-owned entries at the top of the agent's home are left out of `home.tar`, so a sibling there is never kept in the store; it is outside `repo.tar` and the export too.
- **Lifetime.** Copied afresh at every session start, so a session's changes (it can make none) and the host's edits are both replaced; never exported or imported; `emu policy show` lists the entries (`siblings ../../you/scripts # policy [repo]`).
- **A repo that is deeper or shallower on the host** than the session's `/work/repo` still gets the same relative position: `../../x` is `/x` in a container however deep the repo is on the host, and a symlink in the repo that climbs above the session's root reaches `/` (the container) or `/Users` (the VM), as on any file system.

## Logging in

Logins persist per repo, in that repo's HOME: the volume `emu-home-<slug>` for containers, and the agent's home in the
macOS VM store's `home.tar` (restored at each session start, minus `~/Library`). Log in once per repo, use provider
keys, or, for Claude, Codex and omp, one host-held credential every repo's sessions share. The sandbox has no browser and
no inbound ports, so use flows that don't need a local callback:

| Tool | Works | Doesn't |
|---|---|---|
| Claude | `CLAUDE_CODE_OAUTH_TOKEN` in the env file: run `claude setup-token` on the host once (a one-year subscription token) and every claude session of every repo runs on the subscription with no login; or `emu run claude <repo>`, then `/login`; open the printed URL on the host, paste the code | |
| Codex | `emu login add codex` on the host once: every codex session of every repo gets an access token from that login (below); or `OPENAI_API_KEY`; or, per repo, `emu run codex <repo> -- login --device-auth` (both device flows need "device code sign-in for Codex" enabled in ChatGPT Settings > Security) | plain `codex login` (localhost callback) |
| Gemini | `GEMINI_API_KEY` in the env file (preferred: the Google login requests the broad `cloud-platform` scope), or `NO_BROWSER=true` (manual code paste) | default Google login: it listens on a local port in the session, which your browser cannot reach |
| omp | Anthropic: `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in the env file, held by the key forwarder. ChatGPT: `emu login add omp` on the host once (below), held by the key forwarder too | `omp login` inside a session: a login in the repo's `~/.omp` bypasses the forwarder, and its provider's host is refused to a session whose forwarder holds that provider |

### The shared codex login

`emu login add codex` logs in from the host with codex's device-code flow: it prints `https://auth.openai.com/codex/device` and a one-time code, waits up to 15 minutes while you enter it in a browser on the Mac, and stores the login in `$EMU_STATE/logins/codex/` (mode 700): `credential.json` (the refresh token; mode 600), `account` (the ChatGPT account the login returned, which every later refresh must match) and `lock`. Replacing a stored login asks first; `--force` skips the question and is required without a terminal. No session mounts or receives the store; only `emu` on the host reads it.

At every codex `emu run` (both routes) emu takes the store's lock, refreshes the login on the host when its access token expires before the session's deadline (`--timeout`) plus 10 minutes, writes the new tokens back atomically, and gives the session a private `~/.codex/auth.json` (`"auth_mode": "chatgptAuthTokens"`, the access token, an empty refresh token): a read-only file at `/emu-login` in a container or root-owned at `/private/var/emu-login` in a macOS guest, linked into HOME before codex starts. codex never refreshes or writes such a file. Rules:

- `OPENAI_API_KEY` in the env file wins: the key forwarder holds the key and the shared login is not staged.
- A repo's own `~/.codex/auth.json` (a login made in a session earlier, its refresh token included) is removed at the repo's first session with the shared login staged. A session without it staged keeps the repo's own login, and a link left from an earlier session is removed.
- If the refresh fails while the current access token is still valid for 10 minutes, the session starts on it with a warning naming its expiry; once it has expired, `emu run` refuses, naming `emu login add codex`. When even a fresh token ends before the deadline, `emu run` warns: codex then fails with an authorization error and the session must be started again.
- A symlinked, hard-linked, foreign-owned or group- or other-readable store entry is refused, never followed.

`emu login ls [--json]` lists the stored logins (account, email, access token expiry, last refresh; never a token). `emu login rm [--force] codex` revokes the refresh token at OpenAI (best effort) and deletes the store after asking; running sessions keep their access token until it expires. Every codex session of every repo draws on the one ChatGPT account; a session can spend it until its access token expires but cannot keep or refresh it.

### The shared omp login

`emu login add omp` runs the host's `omp` (install it on the Mac: `brew install can1357/tap/omp`) as `omp login openai-codex` in your terminal (open the printed URL; if the browser's redirect to `localhost` fails, paste the address-bar URL back), then reads the new access token with `omp token openai-codex` and pins its ChatGPT account. The store is `$EMU_STATE/logins/omp/` (mode 700): omp's own `agent/` directory (its `agent.db` holds the refresh token), a `home/` for omp's runs, `credential.json` (the access token omp printed last), `account` and `lock`. emu runs omp only against that store, with `HOME` and the working directory in it, `PI_CODING_AGENT_DIR` set to its `agent/`, `OMP_AUTH_ENCRYPT=0` and no other variable of yours but `PATH`, `TERM` and the locale, so omp reads no file a session could have written. No session runs, reaches or receives omp's store, and no omp auth broker is started.

At every omp `emu run` (both routes) emu takes the store's lock, runs `omp token openai-codex --force-refresh` on the host when the access token expires before the session's deadline plus 10 minutes, and gives the token to the session's key forwarder, never to the session. The session gets `~/.omp/agent/models.yml`, a read-only link like codex's `auth.json`, which points omp's `openai-codex` provider at the forwarder with the placeholder `emu-proxy-held`, and `PI_CODEX_WEBSOCKET=0`. An Anthropic key or token in the env file is held by the same forwarder beside it. The refresh, pin and refusal rules are codex's (above). `emu login rm [--force] omp` revokes the refresh token at OpenAI (read with `omp auth export`; best effort) and deletes the store, omp's directories included.

Provider keys go in `~/.config/emu/env` (mode 600 or 400, `KEY=VALUE` lines). Use spend-limited keys. A session receives only its own tool's variables from that file (claude: `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`; codex: `OPENAI_API_KEY`; gemini: `GEMINI_API_KEY`, `NO_BROWSER`; omp: `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`; shell: none); other lines are ignored. Blocked hosts such as
`mcp-proxy.anthropic.com` (claude.ai connectors), `ab.chatgpt.com`, `downloads.claude.ai` and `api.github.com`
are denied; `emu denied` shows what else was refused.

On the docker and macOS VM routes a key in that file is not placed in the session. `emu run` starts a per-session key forwarder that holds the key, and the session gets the placeholder `emu-proxy-held` and the tool's base-URL setting instead. On the docker route the forwarder is a container (`<session>-keys`) on the session's internal network. On the macOS VM route it is a host process (`emu-keyproxy`, built beside `emu` by `just build`) listening on a Unix socket under `$EMU_TMP` (directory mode 700, socket mode 600, no TCP port), which the session's ssh tunnel forwards to the guest's `127.0.0.1:3129`; it sends upstream through the same Squid listener as the guest, exits when `emu run` ends (or dies), and removes its socket:

| Tool | Session environment | Forwarder upstream |
|---|---|---|
| Claude | `ANTHROPIC_BASE_URL`, and `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held` for a subscription token or `ANTHROPIC_AUTH_TOKEN=emu-proxy-held` for a key | `api.anthropic.com`; a subscription token from `CLAUDE_CODE_OAUTH_TOKEN` is sent as a bearer token with the `oauth-2025-04-20` beta added to `anthropic-beta`, a key from `ANTHROPIC_AUTH_TOKEN` as a bearer token, one from `ANTHROPIC_API_KEY` as `X-Api-Key`. With several in the file the subscription token is held, then `ANTHROPIC_API_KEY` |
| Gemini | `GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY=emu-proxy-held`, `GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json` | the Gemini API host; the settings file selects api-key auth and nothing else |
| Codex | `OPENAI_API_KEY=emu-proxy-held`, and `-c openai_base_url=...` added to codex's arguments, plus `-c web_search="disabled"` unless the repo's `provider_tools` allows `web_search` | `api.openai.com`; the forwarder refuses the Responses WebSocket, and codex 0.173.0 falls back to its HTTPS `POST /v1/responses` (observed in a capture, #185) |
| omp | `ANTHROPIC_BASE_URL`, and `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` for a subscription token (omp takes its OAuth path only for a value containing `sk-ant-oat`) or `ANTHROPIC_API_KEY=emu-proxy-held` for a key; with the shared omp login, `~/.omp/agent/models.yml` and `PI_CODEX_WEBSOCKET=0` | `api.anthropic.com` as for Claude (a subscription token with the OAuth beta); `chatgpt.com` for the omp login: `POST /backend-api/codex/responses` and `GET /backend-api/codex/models` only, the OpenAI body rules, and the `chatgpt-account-id` and residency headers set from the held token. One forwarder holds both and picks the key by path |

Gemini folder trust is off in every Gemini session on the docker and macOS VM routes, with or without a held key: `emu run gemini` sets `GEMINI_CLI_TRUST_WORKSPACE=true`, because `gemini -p` exits 55 in a folder it does not trust and the sandbox is the boundary. gemini-cli reads the variable before any settings file, so your own `~/.gemini/settings.json` is not touched and a `security.folderTrust` setting there has no effect. Repo policy `env` cannot name it.

The forwarder forwards only what plain inference needs, and answers anything else itself without calling the provider:

- **Paths and methods.** Only the provider's inference paths, each with its one method (`POST` for messages, `count_tokens`, `responses` and the three Gemini verbs; `GET` for `/v1/models`). Another path gets 403, another method 405, and any protocol upgrade (a WebSocket among them) 403.
- **Headers.** Only `Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent` and the provider's own (`Anthropic-Version`, `Anthropic-Beta`, `X-Stainless-*`, `X-App`, `X-Claude-Code-*`, `Anthropic-Dangerous-Direct-Browser-Access`; `OpenAI-Beta`, codex's `originator`, `version`, session and thread ids, `X-Codex-*` and `X-OpenAI-Internal-Codex-Responses-Lite`; `X-Goog-Api-Client`, `X-Gemini-Api-Privileged-User-Id`, `Accept-Language`, `Sec-Fetch-Mode`; on the ChatGPT route omp's `originator`, `version`, session and thread ids, `X-Codex-*`, `X-OpenAI-Subagent` and `X-OpenAI-Internal-Codex-Responses-Lite`). Every other header is dropped: the client's credentials, `Cookie`, and the headers that move a request to another organization, project or workspace (`OpenAI-Organization`, `OpenAI-Project`, `X-Goog-User-Project`, `Anthropic-Workspace-Id`, `X-HTTP-Method-Override`).
- **Betas.** An `anthropic-beta` value outside the betas Claude Code sends for plain inference (plus the OAuth beta) gets 403 naming the beta, so a new one after a pin bump fails visibly.
- **Bodies.** The body is read (up to 32 MiB, else 413; it must arrive within 60 s, else 408, and at most 16 bodies are read at once, else 503; a compressed body gets 415) and must be one JSON object (else 400). It gets 403 with the reason when it asks the provider to act for the session: a provider-side tool (web search, web fetch or URL context, hosted code execution, file search, remote MCP, image generation and any other tool type the client does not run itself), a remote MCP server (`mcp_servers`), a reusable container, or a stored object (a file id, a URL the provider would fetch, `previous_response_id`, `conversation`, a stored `prompt`, a stored response, `background`, an item reference or an input item with an `id` but no `type` or `role`, Gemini's `cachedContent` and `fileData`). The Responses API stores a response unless the request sets `store: false`, so the OpenAI route refuses a request without it; the ChatGPT route refuses `store: true` only. On both Responses routes every object under `input` is checked for a file id, a file URL, an image URL that is not `data:` and an item reference, whatever its item type; the `env` of a `local_shell_call` action is the exception, a map of variable names whose values must be strings, so a variable named `FILE_ID` passes. A field the checks walk that holds a JSON type they do not read there (one object or a string where a list is expected, a number for a message's content) is refused, as is a list element that is not an object. A key sent twice in one object is refused, and a key that differs from a checked name only in case or underscores counts as that name.

The repo-only policy key `provider_tools = ["web_search"]` re-allows named provider-side tools for that repo's held-key sessions: `web_search`, `web_fetch` and `code_execution`; any other value is a policy error. Remote MCP servers and stored objects have no name and stay refused: with `code_execution` allowed, OpenAI's `code_interpreter` passes only with a new container (`{"type": "auto"}`) given no `file_ids`, and an Anthropic code execution result that lists the files the code wrote by file id is refused when the client sends it back on the next turn, as the forwarder cannot tell it from a reference to another repo's file. The session banner says which tools the forwarder allows (`provider-side tools refused`, or `provider-side tools allowed: web_search`), and `emu policy show` lists the key. The repo-only key `allow_betas = ["name-2026-01-01"]` extends the Claude route's built-in `anthropic-beta` allowlist for that repo's held-key sessions, so a new Claude Code beta needs no emu release: each value must be a `name-YYYY-MM-DD` beta (a malformed one is a policy error), and one that turns on a provider-side tool (`web-search-`, `web-fetch-`, `code-execution-`) is refused there, since `provider_tools` alone allows those. Any other beta is refused with a 403 naming it. It reaches the forwarder as `--allow-betas` on both routes, and `emu policy show` lists it. A session whose login lives in HOME (a subscription login, `/login`, `codex login`) talks to the provider directly: no key is held, so none of this applies to it.

The key is spendable but not readable: a prompt-injected agent can still send inference requests through the forwarder for the session's lifetime, so set hard provider spend caps on every key emu holds before relying on this (#129). The forwarder is the session's one route to the provider's API host (#186): Squid refuses that host to a held-key session's own listener on both routes, and only the forwarder reaches it, through the `keys` listener (see [Customising the allowlist](#customising-the-allowlist)). A held subscription token has no spend cap to set: the subscription's own usage limits are what bounds it. A client that ignores the base-URL setting gets no key and fails visibly. Logins made inside a session (above) stay in HOME and are not covered. Verification with real keys is pending (#135), and whether the API accepts a `claude setup-token` token through the forwarder is checked only with the owner's real token (#181); whether each provider acts on the refused tool fields is not yet checked against the live APIs (#185). The design is recorded in [DECISIONS.md](../DECISIONS.md): D-022, D-023, D-024, D-026 and D-027 (the key forwarder, its macOS VM route form, the Claude subscription token, the refused tool fields, and per-tool egress).

A key may instead be given by a host command: `NAME!=COMMAND` (note the `!`) in the same file, e.g. `ANTHROPIC_API_KEY!=op read op://Private/anthropic/key`. At every session start (container and macOS VM routes) emu runs COMMAND with `/bin/sh -c` on the host (working directory: the temp directory, not your repo) with a 30 second limit, and uses its output, trimmed, as the value. `NAME!` is not a variable name, so a line can never be mistaken for a literal value. Only the running tool's keys are resolved; commands of other tools' keys do not run. A command that fails, times out, prints nothing or prints more than one line aborts the start with `env file: the command for NAME failed ...`, naming the key and never the output; giving a key both literally and by command is refused. Commands come only from this host-owned, owner-only file, never from a repo or from policy.toml. The value reaches the session exactly as a literal one does.

### Encrypting the env file

`emu secrets encrypt` encrypts `~/.config/emu/env` once with [dotenvx](https://dotenvx.com) (the `dotenvx` binary must be on `PATH`). `NAME=VALUE` lines become `NAME="encrypted:..."`; `NAME!=COMMAND` lines and comments stay as written, so command-sourced keys keep working beside encrypted ones. The private key goes into your login Keychain (service `emu-dotenvx`, account `env`); dotenvx makes the keypair in a private directory beside the file, which emu removes before it returns, so the key is never left on disk. The encrypted file replaces the plaintext only after it decrypts with the Keychain key, and is mode 600; a failure leaves the plaintext as it was. A file that is already encrypted is refused.

At every session start emu runs `dotenvx get` (arguments, never a shell string; a clean environment holding only the private key) and uses the decrypted values as if they were literal lines. A missing Keychain item, a wrong key or a value that does not decrypt aborts the start with `env file: ...`, naming the file and never a value. A plaintext env file is still read; emu warns once per run that it is plaintext and names `emu secrets encrypt`.

`emu secrets set NAME` writes one secret from standard input (`pbpaste | emu secrets set ANTHROPIC_API_KEY`; refused on a terminal). The write is crash-safe: the new file is built in a private directory beside the old one, decrypted to check that it holds the old secrets plus the new value, fsynced and renamed over the old; any failure, or a kill in the middle, keeps the old file and the command fails. `dotenvx set` by hand also works but writes a world-readable file and is not atomic.

Limits. This protects the file at rest (backups, Time Machine, copies), not the live account: any process running as you can ask the Keychain for the private key. Backups and snapshots made before encrypting still hold the plaintext; rotate the keys that mattered. dotenvx and `security` take a value as a command-line argument, so another process of yours can read it from the process table for the moment `emu secrets set` or `emu secrets encrypt` runs. The MCP OAuth token store (#110) uses the same encrypted-store code (`internal/secretstore`, one Keychain account per store).

### Host credentials (`[credential]`)

A `[credential.NAME]` table in the policy (global only) declares a token for one HTTPS host that `--net dev` sessions use without ever holding it. The session's key forwarder (the same `<session>-keys` container or host `emu-keyproxy` as for provider keys, started for a credential alone too) holds the value; the session gets a base URL at the forwarder and a placeholder. `llm` sessions get no credential.

```toml
[credential.github]
host = "api.github.com"                # the one host the forwarder sends to (exact; not a provider's API host)
source = "EMU_GITHUB_READ_TOKEN"       # the env-file variable holding the value: literal, NAME!=COMMAND or encrypted
paths = ["/repos/jpease/", "/search/"] # default ["/"]; ending in / is a prefix, otherwise one exact path
headers = ["X-GitHub-Api-Version"]     # client headers forwarded beyond the built-in read set
url_env = ["GITHUB_API_URL"]           # session variables set to the base URL; at least one
token_env = ["GH_TOKEN", "GITHUB_TOKEN"]   # session variables set to emu-proxy-held
# header = "Authorization" and scheme = "Bearer " are the defaults; scheme defaults to "" for another header
```

- **Session.** `GITHUB_API_URL=http://<session>-keys:8080/cred/github` (macOS VM: `http://127.0.0.1:3129/cred/github`) and `GH_TOKEN=emu-proxy-held`. A client that takes an API base URL (`curl "$GITHUB_API_URL/repos/o/r/issues"`, octokit's `baseUrl`, anything reading `GITHUB_API_URL`) works; the `gh` CLI does not, as it speaks only HTTPS to its host. The banner names the credentials held.
- **What the forwarder sends.** `GET` and `HEAD` only (anything else 405), with no request body (400), on a path under one of `paths` (403 otherwise; a `.`/`..` or empty segment, a backslash or an encoded slash, backslash or dot is refused before matching). The path below `/cred/NAME` and the query go to `https://HOST` unchanged. Only `Accept`, `Accept-Encoding`, `User-Agent`, `If-None-Match`, `If-Modified-Since`, `Range`, `If-Range` and the table's `headers` are forwarded; the client's `Authorization`, cookies and every other header are dropped, and `header` is set to `scheme` plus the value. Redirects go back to the client, not followed. The forwarder logs method, path and status only.
- **Egress.** The forwarder reaches HOST through Squid's `keys` listener, whose list (`allow-keys.txt`) gets every `[credential]` host; no session's own listener gains it. `api.github.com` stays off `allow-dev.txt`, so the forwarder is a dev session's one route there.
- **Per repo.** Every repo's dev sessions get every table. A `[repo]` table narrows: `credentials = ["github"]` keeps a subset (`[]` for none), and `[repo."...".credential_paths]` `github = ["/repos/jpease/emu/"]` replaces a table's paths with narrower ones (each must equal or lie under one of the table's prefixes). A repo cannot declare a credential.
- **Refused declarations.** A provider key or forwarder variable as `source`; `url_env`/`token_env` names emu sets (`EMU_*`, the proxy variables, `GOPROXY`, …) or a provider forwarding sets; a variable named by two tables; a refused forwarded header (`Authorization`, `Cookie`, `Proxy-*`, `Host`, hop-by-hop and framing headers, `X-HTTP-Method-Override`, `Forwarded`, `X-Forwarded-*`); more than 8 tables, 32 paths or 16 headers each.
- **Missing value.** A source the env file does not set leaves that credential out with a note; a value with a character outside `A-Za-z0-9._-~+/=` refuses the start.

Methods are read-only by design (D-116): writes go through `emu outbox`. Use a token that is read-only at its issuer too (a fine-grained GitHub token with read permissions on the repos you name): the forwarder bounds methods and paths, not the token's account.

## Customising the allowlist

The shipped image and the allowlists in `proxy/allow-*.txt` (embedded in the binary) are defaults tuned for Rust, Go, Node, Elixir, Python and Swift. Add your own hosts without rebuilding, with two global keys in [`~/.config/emu/policy.toml`](#policy-file):

Each tool's sessions reach their own vendor's hosts and no other vendor's:

| Session | Vendor hosts (`proxy/`) | With a key the forwarder holds |
|---|---|---|
| claude | `allow-llm-claude.txt`: `api.anthropic.com`, `console.anthropic.com`, `platform.claude.com`, `claude.ai` | all but `api.anthropic.com` |
| codex | `allow-llm-codex.txt`: `api.openai.com`, `auth.openai.com`, `chatgpt.com` | all but `api.openai.com` |
| gemini | `allow-llm-gemini.txt`: `generativelanguage.googleapis.com`, `cloudcode-pa.googleapis.com` (the Gemini API), `accounts.google.com`, `oauth2.googleapis.com` (sign-in and token refresh), `www.googleapis.com` | all but `generativelanguage.googleapis.com` |
| shell | none | (no key is held) |

On top of its vendor hosts, every session gets the `allow_llm` hosts; a `dev` session also gets `proxy/allow-dev.txt` and `allow_dev`, and a macOS VM `dev` session `proxy/allow-swift.txt`. `www.googleapis.com` fronts many Google APIs, not only the model API, so a gemini session can reach those too, and uploads through it are possible (see [Limits and notes](concepts.md#limits-and-notes)). A held-key session's provider API host is reachable only through its key forwarder: the forwarder leaves through Squid's `keys` listener (container port 3130), whose list (`allow-keys.txt`, rendered from the forwarder's fixed upstreams) holds the three API hosts and which serves no session. On the container route the forwarder reaches it from its own network, `<session>-keysnet`; on the macOS VM route from the host, at the published port.

- `allow_dev` extends the `dev` profile (and the macOS VM route's `dev` listeners), for every tool.
- `allow_llm` extends both profiles, for every tool, `shell` included. Use it sparingly: `llm` is the narrow profile. A vendor host listed there reaches every tool's sessions, but a held-key session's own provider API host stays refused.
- Go modules: a `dev` session gets `GOPROXY=http://emu-goproxy:3150,direct` (on the macOS VM route `http://127.0.0.1:3131,direct`, through its tunnel), emu's own Go module proxy (D-111), unless the repo's policy `env` sets `GOPROXY`. `proxy.golang.org` answers every module download with a redirect to a signed URL on `storage.googleapis.com`, which would also take a session's uploads (Squid sees only the host of an HTTPS tunnel). So the shared `emu-goproxy` container fetches from `proxy.golang.org`, follows that redirect itself, and serves the checksum database (`sum.golang.org`, the default `GOSUMDB`) through its `/sumdb/`; none of the three hosts is on a session's list, and the container reaches them only through Squid's `goproxy` listener (container port 3151, list `allow-goproxy.txt`), which serves its own network and no session. It answers GET and HEAD for the module proxy protocol's paths only (anything else is 405 or 404), logs each request's method, path and status (`docker logs emu-goproxy`), and caches each version's `.info`, `.mod` and `.zip` in `$EMU_STATE/gomod`, least recently used first: a write that takes it past 10 GiB prunes it to 9 GiB, and `emu gc --delete` prunes it to 10 GiB. Private modules (`GOPRIVATE`, `GONOPROXY`) never reach it, as the go command fetches them directly; a module the public proxy lacks falls back to `direct` too. Either way that is git over the dev listener, so GitHub only, and `GOPROXY=direct` in a session works the same way. An `llm` session gets no `GOPROXY` and cannot reach the container.
- Packages (D-117): the same `emu-goproxy` container serves npm, PyPI and crates.io read-only, and their hosts (`registry.npmjs.org`, `registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`, `crates.io`, `index.crates.io`, `static.crates.io`) are not on `allow-dev.txt`, so a `dev` session can install but never publish. A `dev` session gets `npm_config_registry=<proxy>/npm/` (npm, pnpm 10 and earlier) and `pnpm_config_registry` (pnpm 11), `npm_config_audit=false`, `YARN_NPM_REGISTRY_SERVER` and `YARN_UNSAFE_HTTP_WHITELIST` (yarn 2+), `BUN_CONFIG_REGISTRY`, `PIP_INDEX_URL=<proxy>/pypi/simple/` with `PIP_TRUSTED_HOST`, and `UV_DEFAULT_INDEX`, where `<proxy>` is `http://emu-goproxy:3150` (macOS VM: `http://127.0.0.1:3131`); the repo's policy `env` overrides any of them. cargo reads its source replacement (`crates-io` → `sparse+<proxy>/crates/`) from `/.cargo/config.toml` in the image (`image/cargo-config.toml`) and `/Users/.cargo/config.toml` in the macOS golden (`provision.sh cargo-config`; an older golden needs provisioning again); a repo's own `.cargo/config.toml` wins. The proxy serves GET and HEAD only: an npm packument (`/npm/NAME`, scoped as `@scope/name` or `@scope%2fname`) and tarball (`/npm/NAME/-/FILE.tgz`), a PyPI project page (`/pypi/simple/PROJECT/`, HTML or JSON) and file (`/pypi/files/packages/...`), and cargo's sparse index (`/crates/config.json`, the index files, `/crates/dl/NAME/VERSION/download`). Index documents pass through uncached, with their package URLs rewritten to the proxy; packages are cached in the Go proxy's cache (`$EMU_STATE/gomod`, the same 10 GiB bound), names escaped so case never collides. Search, audit, login, publish, yank and the PyPI root index are not served. Lockfiles: npm's `package-lock.json` keeps `registry.npmjs.org` URLs, pnpm's and Cargo.lock name no proxy, but uv rewrites `uv.lock` to the proxy's URLs (it has no mirror setting), so a dev session's git also gets `GIT_CONFIG_COUNT`/`KEY`/`VALUE` for `core.attributesFile=/etc/emu-registry.gitattributes` (`image/registry.gitattributes`; `provision.sh registry-attributes` in the golden) and a clean filter that maps them back to PyPI's on `git add` (D-118): the commit holds PyPI's lock while the work tree holds the proxy's, and `git status` may list `uv.lock` as modified until it is added. `emu import`'s secret scan adds the rule `emu-registry-proxy-url`, which stops an import whose commits hold either route's proxy URL in any file. Limits: a lockfile that pins another host's URL (yarn 1's `registry.yarnpkg.com`) fails until it is re-locked against the proxy; private registries and tokens are not supported (a `[credential]` can hold a read token for one later); poetry and other tools that ignore these settings need their own configuration. The proxy bounds what one session can make it do: requests for one uncached file share a single fetch, at most 8 downloads and index rewrites run at once (a ninth waits up to 30 s for a slot, then gets 503), index documents stream through the rewrite instead of being held in memory, and a download counts against the 10 GiB cache cap while it is still a temporary file (a download that would pass the cap is refused with 502, and its temporary file removed).

(`EMU_CONFIG` moves the directory.) Each is a list of exact hostnames. Wildcards, leading dots, schemes, ports, paths, whitespace and IP literals are rejected, and the error names the file and key. Duplicates are dropped, and so are `allow_dev` hosts the shipped dev list already allows. The keys are global only: one proxy serves every session, so they are rejected inside a `[repo]` table.

```sh
$ cat ~/.config/emu/policy.toml
# private package index
allow_dev = [
  "packages.example.com",
  "api.example.com",          # hosts the shipped lists allow are dropped
]
$ emu reload              # re-renders the proxy files and restarts the proxy
```

`emu policy check [--json] HOST [--net llm|dev] [--tool TOOL]` reports, without a session, whether each tool's sessions on each profile (or the profile and tool named) reach HOST and which entry decides it: the `proxy/allow-*.txt` entry or the `allow_*` entry of `policy.toml` (it uses the same matching as the proxy; `dev` includes everything `llm` allows), or none. A line for a tool's provider API host adds `with a held key only through the key forwarder`. `emu denied --allow HOST [--net llm|dev]` adds HOST to `allow_dev` (default) or `allow_llm` after a `[y/N]` confirmation, keeping the rest of `policy.toml` (comments, other keys) as written, and refuses a host every session of that profile already reaches (a host on one vendor's list only can still be added, for every tool). Without a terminal or with `--no-input` it refuses, naming `emu policy check HOST --net NET`; `--yes` skips the question but is a security override: it too needs a terminal on stdin and stdout, unless the global `unattended_overrides` names `allow` ([Unattended use](#unattended-use)). Sessions already running are unaffected; `emu reload` makes the proxy serve the host to new container and macOS sessions.

`emu denied --json` and `emu allowed --json` print a JSON array, `[]` when the log has no match, one object per logged request: `{"time", "client", "result", "status", "bytes", "method", "url", "untrusted", "session", "vm_background"}`, where `time` is RFC 3339, `result` is squid's `TCP_DENIED` or `TCP_TUNNEL`, `status` the HTTP status it logged, `untrusted` is always true (the URL is what a session asked for), `session` is the session that had the client address then, from the session record (`""` when none did; see [Session record and quarantine](#session-record-and-quarantine)), and `vm_background` is `true` for the macOS VM route's background traffic (below; always `false` in `emu allowed`). Squid's access.log is rotated (`squid -k rotate` once it is above 8 MiB) to a single `access.log.0`, so the log holds at most about 16 MiB. The check runs where a docker call is already paid: when `emu up` or a session start had to start or replace the proxy (never when it found it up), at `emu reload`, and after `emu denied` / `emu allowed` read the log. Both commands read `access.log.0` and then `access.log`, so recent entries survive a rotation. The text mode prints the same entries as time, client, session (`-` when unknown, `vm-background` for the background traffic), result and url. The time is `HH:MM:SS` for requests of today and `YYYY-MM-DD HH:MM:SS` for earlier days.

`emu denied [--session NAME] [--repo PATH] [--all] [N]` shows the last N denied requests that pass its filters (the filters apply before the cut, so entries they drop never push the wanted ones out). `--session NAME` keeps the requests of that session id (the one in the `emu denied` session column and in `emu log --json`); `--repo PATH` keeps those of the sessions the record lists for that repo (the `start` lines' `slug`); both together keep the sessions that match both. A request from the macOS VM route that no macOS session's `start` and `end` lines cover is the guest's own background traffic (Apple services, such as `sylvan.apple.com`): it is printed as `vm-background` in the session column, and `emu denied` leaves it out unless `--all`, saying on stderr how many it left out. A `--session` or `--repo` filter never includes it. While a macOS session runs, requests from the VM route are attributed to that session, background ones included (DECISIONS D-112).

Requests the Go module proxy makes on behalf of a session reach Squid from the goproxy network, not from the session's own subnet, so no session's `start` and `end` lines cover that address: they appear in `emu denied` with an empty session column, and no `--session` or `--repo` filter keeps them. They are the proxy's requests, not the session's, and cannot be attributed to one session.

`emu policy check` and `emu policy show` compare the running proxy's `emu.proxy.digest` label with the digest the current policy renders, without writing the files. When they differ (an `allow_dev` or `allow_llm` edit made while the proxy runs: it serves the older allowlist until `emu reload`), they print a warning on stderr naming `emu reload` after their output, so `--json` stays whole. Nothing is printed when the proxy is not running or serves the current files.

`emu up`, `emu run` and `emu reload` render `squid.conf` and the allowlists (the shipped vendor, dev and Swift lists, `allow-llm-extra.txt` holding `allow_llm`, `allow-dev.txt` with `allow_dev` merged in, `allow-keys.txt`, `allow-goproxy.txt`, and `allow-mcp.txt` holding the hosts of the `[mcp_server]` urls) into `$EMU_STATE/proxy/` (default `~/.local/state/emu/proxy/`), which `compose.yaml` mounts. The proxy container carries the digest of those files as its `emu.proxy.digest` label, and `emu run` and `emu up` compare it with the digest of the files they just rendered. When they differ (an allowlist edit, an emu that changes `squid.conf.in`), the proxy is recreated if no session network exists. While container sessions are live it is not restarted: the new session is refused with `the proxy is running an older allowlist; emu reload restarts it (live sessions: N)`, because a restart resets the live sessions' open connections and cuts their network until the proxy is rejoined. `emu reload` always recreates the proxy and the Go module proxy and warns about live sessions. A recreated container is on no session network, so `emu reload` then joins it to every live container session's networks again (the proxy to each `<session>-net`, and under the aliases `emu-proxy-keys` and `emu-proxy-mcp` to `<session>-keysnet` and `<session>-mcpnet`; the Go module proxy to each dev `<session>-net`): a running session's network is back once `emu reload` returns, and it then reaches the hosts of the new allowlist. `emu down` stops both containers and drops live sessions' network until `emu up` (or the next `emu run`) starts the proxy again, which joins it to the live sessions' networks the same way. Removing a host from `allow_dev` takes effect for new sessions without remembering it. `emu policy check` still answers from the files on disk. The Go module proxy container (`emu-goproxy`) starts with the proxy; when emu's build of it changed, `emu run` and `emu up` replace it if no session is live, and otherwise keep the older one, which live dev sessions are attached to, with a note naming `emu reload`.

What counts as a live session for that check: a container session's network (`<session>-net`) that the sweep would not remove, and a running macOS VM session. A network left by a killed `emu run` stops counting once it is past its deadline and holds nothing but the proxy, the Go module proxy and the session's own sidecars, as `emu run` and `emu reap` sweep it; a network whose deadline cannot be read counts. A VM session counts while `emu-vm` holds its clone's lock, so the proxy is not recreated under it, which would reset its connections (its tunnel's `ssh` forwards to the proxy's published host ports and keeps running, so connections made after the proxy is back work).

Session subnets: each session network is a /28 from a per-profile pool, by default `172.30.64.0/18` (`llm`) and `172.30.128.0/18` (`dev`). Each pool is split into sixteen equal slices: one per tool and key state (claude, claude with a held key, codex, codex held, gemini, gemini held, omp with the ChatGPT login, omp with an Anthropic key and the ChatGPT login, shell; omp with an Anthropic key alone shares claude's held slice), from which that class's session networks come, and the last for the key forwarders' networks. The dev pool's second-to-last slice holds the Go module proxy's own network (`emu-goproxy-net`, its first /28: `172.30.184.0/28` by default), which Squid serves the `goproxy` listener only; the slices between are unused. Squid serves each slice its own hosts. A third pool, `172.30.192.0/18` by default, holds the MCP gateways' egress networks (see [MCP servers in a session](#mcp-servers-in-a-session)); Squid serves it the `mcp` listener only. Set `EMU_NET_POOL_LLM` / `EMU_NET_POOL_DEV` / `EMU_NET_POOL_MCP` to an aligned private IPv4 CIDR between /16 and /24 (smaller pools cannot be split and are refused; no two may overlap) if those ranges clash with your VPN or Docker networks, then `emu reload` (`emu down` and `emu up` after changing `EMU_NET_POOL_DEV`, which moves the Go module proxy's network); the ACLs in the rendered `squid.conf` come from them. `emu run` skips slots that overlap an existing Docker network. Sessions already running keep their old subnets and lose proxy access after the pools change.

Published ports (macOS VM route and the host): the proxy publishes on `127.0.0.1` its `keys` listener at 3130, its `mcp` listener at 3131 (the egress of the VM route's MCP gateway and of the host's own MCP client in `emu mcp tools` and `emu mcp file`; its allowlist is `allow-mcp.txt`, and no session and no key forwarder may use it) and one listener per profile and class at 3132-3149 (`vm-llm-claude` 3132, `vm-llm-claude-held` 3133, ... `vm-llm-omp-codex` 3138, `vm-llm-omp-claude-codex` 3139, `vm-llm-shell` 3140, `vm-dev-claude` 3141, ... `vm-dev-shell` 3149); a session's tunnel reaches the one for its profile, tool and key state. The Go module proxy (`emu-goproxy`, not Squid) is published at 3150, which a dev session's tunnel forwards its guest port 3131 to. `EMU_PORT_BASE=N` moves them all by N-3128 (N from 1024 to 65513).

Adding a toolchain: the base image is `image/Dockerfile`, which every repo's sessions share. A language or tool most repos need, or that more than one extension would carry, goes there (D-119): add it in a stage (or an `apt-get install` line, or a release binary checked by sha256 like `just`, `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit` and `cargo-machete`), `COPY` it into the final stage, add its registry hosts to `allow_dev` in `policy.toml`, and run `emu build refresh`. Tools only one repo needs go in an image extension instead:

- `emu build` takes targets and has no default (D-120): `refresh` (rebuild what emu built before and is out of date), `all` (the base and helper images, then every extension defined under `~/.config/emu/images/`, built before or not), `base` (the base and helper images only) or one or more extension names, which may follow `base`. `all` and `refresh` stand alone. Bare `emu build` is a usage error that lists the targets and the extensions defined. `base`, `all` and `refresh` reserve their names: no extension may take them.
- `refresh` rebuilds `emu:latest` only when its `emu.assets` label is not this binary's (see Staleness below), builds a helper image only when its content-named tag is missing, and rebuilds only the extensions emu built before that are `built on an earlier base` or `edited since build` (the states `emu ls` shows); an extension never built, or whose image emu did not build, is left alone. It prints `... is up to date` for what it skips, and `no image extension needs a rebuild` when none does. Run it after `just install`, an emu update or a pin edit.
- The base image and the three helper images are pulled, not built, when this build's `image.pin` pins a published image for their sources (D-162, D-163): `base`, `all` and `refresh` (the base when it is out of date, a helper when its tag is missing) run `docker pull <repository>@sha256:<digest>` per image (`ghcr.io/jpease/emu` for the session image and `ghcr.io/jpease/emu-keyproxy`, `emu-mcpgw` and `emu-goproxy` for the helpers, or `$EMU_REGISTRY` for the session image's repository and a repository of the same parent path under each helper's name, with the same digests), refuse an image unless its `emu.assets` label is this binary's digest for it (the digest of the files the base Dockerfile reads, `imageInputs`, for the session image; the digest of the helper's build inputs, its tag, for a helper; a refused image is not tagged, so sessions keep refusing as before; fix: `emu build base --local`), and tag it `emu:latest` or `emu-keyproxy:<digest>` and so on, as the local build does. `image.pin` holds one `<asset digest> <repository>@sha256:<manifest digest>` line per image. With `--local`, or for an image `image.pin` has no line for at these sources (the sources changed since the last release), they build it here from the embedded Dockerfile and print that they do. While the GHCR packages are private, `docker login ghcr.io` (a token that can read packages) comes first; a failed pull refuses with `emu build base --local` as the fix. Images are published only by `.github/workflows/release-image.yml` on a `v*` tag (one matrix job per image), which prints the `image.pin` line to commit for each; an image whose sources are unchanged keeps its pinned image and gains the version tag.
- An extension is `~/.config/emu/images/NAME/` (`$EMU_CONFIG/images/NAME/`): a `Dockerfile` that starts `ARG BASE` and whose final stage is `FROM ${BASE}`, and a `pins` file of `NAME=VALUE` build arguments. It lives on the host, never in a repo.
- `emu build NAME` checks both (other stages pinned by digest, no `ENTRYPOINT` in the final stage, `COPY --from` and `RUN --mount ...,from=` naming an earlier stage or a digest-pinned image, no `# syntax=` or `# escape=` directive, no heredoc without its terminator, every pin an `ARG`, every `ARG` without a default pinned), builds to `emu-NAME:building` on the local `emu:latest` (build the base first; it refuses when the base is missing with `emu build base` as the fix; `keyproxy`, `mcpgw`, `goproxy`, `all`, `base` and `refresh` are not valid NAMEs), labels it `emu=1`, `emu.image=NAME`, `emu.base=<base image ID>` and `emu.pin.NAME=VALUE` per pin, also labels it `emu.def=<sha256 over the extension's Dockerfile, pins and context files>`, then checks that its layers start with the base's, that its `ENTRYPOINT` and `User` are the base's (end the Dockerfile with `USER agent`) and that its `ENV` sets none of the variables emu sets in every session (the proxy variables, `HOME`, locale and job settings, the provider key and base-URL variables, the tools' sandbox variables and anything `EMU_`-prefixed; `PATH` additions are fine; a value the base already sets passes), and only then tags it `emu-NAME:latest`; on any failure the staging tag is removed and `:latest` stays as it was. `emu run` and `emu ls` compare the image with the base's ID (`emu.base`) and the definition on disk (`emu.def`): a base rebuilt since (even one that changed only the image configuration) or an edited definition is reported (`built on an earlier base`, `edited since build`), and the session runs with a note until `emu build NAME` (or `emu build refresh`). A build that is killed after docker built the image can leave an `emu-NAME:building` tag: `emu ls` (and `--json`, in `notes`) names each one, the next `emu build NAME` removes its own, and `emu build base`, `all` or `refresh` removes every one that no running build holds. Each extension build holds an exclusive `flock` on `$EMU_TMP/locks/image-build-NAME.lock` from before it removes a stale tag until its own ends; the kernel drops it with the build, however it dies. A base build skips a tag whose lock is held and `emu ls` does not call it a leftover, so the two may run together; a second `emu build NAME` while one runs refuses.
- Extensions build after the base, in the order named (`all`: name order), each printing `building image extension NAME` first. A failure (a bad name, a refused definition, a failed build or check) is printed as `image extension NAME not rebuilt: ...` and does not stop the others; that extension keeps its previous `:latest` (so its sessions run with the `built on an earlier base` note), and `emu build` exits non-zero with `image extensions not rebuilt, each keeps its previous image: NAME, ...`. After `emu build base`, the extensions emu built that it left on the earlier base are named on stderr with `emu build refresh` as the fix.
- `image = "NAME"` in a repo's `[repo]` table makes that repo's container sessions run `emu-NAME:latest` (the seed, sync, export, status and clean helpers keep the base image). `emu run` refuses when it is not built, or was not built by `emu build NAME`, and notes when the base was rebuilt after it; the macOS VM route ignores the key with a note. `emu policy show` prints the image (`image ... # default` or `# policy [repo]`) and `emu ls` lists each container workspace's extension image and whether it is built.
- Pin drift (D-114): when a session runs an extension, `emu run` compares the image's `emu.pin.NAME` labels with the repo on the host, for two known pairs, and notes on stderr each that disagrees (it does not refuse): `POSTGRES_MAJOR` against the major version of the `postgres:` image in the repo root's `docker-compose.yml`, `compose.yaml` or `compose.yml`, and `PLAYWRIGHT_VERSION` against the `@playwright/test` version in the root's `pnpm-lock.yaml`, `package-lock.json` or `yarn.lock` (the first file that has one). A missing pin, file or match is skipped. The note names both values; fix it by editing `~/.config/emu/images/NAME/pins`, then `emu build NAME`.
- Install everything at build time, pinned by version and sha256: sessions reach only the allowlist, and `api.github.com` is denied. Build-time downloads use the host's network, not emu's proxy.
- Templates, not enabled by default: `image/extensions/` among emu's assets has `web-test` (Chromium and Playwright's libraries, PostgreSQL with `emu-pg`, pnpm, dotenvx, goose, ast-grep, nc), `audio-rust` (ALSA/JACK/GL/X11/XCB headers, python3-dev), `shell-prompt` (fish 4.x, zsh, actionlint, prek, starship, the Windows GNU target and mingw-w64), `python-dev`, `neovim-lua` and `moon`; the README lists what each adds. A Go repo's lint gate, emu's own included, needs none: `golangci-lint` and `shellcheck` are in the base image (CONTRIBUTING.md "Developing emu in an emu session"). The README gives the size estimates and per-template notes; copy one to `~/.config/emu/images/`, edit `pins` to the repo's own versions, and build it. None needs a session-time host beyond `allow-dev.txt`.

Staleness: a base build also labels the base image `emu.assets=<digest of the embedded image/ files the base Dockerfile reads: the Dockerfile, clis/package.json and package-lock.json, and the files it COPYs; the extension templates and the helper images' Dockerfiles are not among them>`. A container session (and every helper that runs the image) refuses with `emu build refresh` as the fix when the image's label is missing or is not the binary's, as after a pin bump and `just install` without a rebuild; `emu build refresh` uses the same label to decide whether the base is current. On the macOS VM route a session refuses when the installed `vm-pf` differs from the copy this binary ships (`emu vm install`) or when `emu-keyproxy --version` (the asset digest it was built with, set by `just build`) is not the binary's `emu version` digest (`just install`).

Disk reclaim: emu labels the base image `emu=1`. Between sessions no container uses `emu:latest`, so `docker image prune -af` removes it (and `emu run` then fails with `image emu:latest not found; run: emu build refresh`, before anything is created). `docker builder prune -af` removes emu's build cache as well; Docker cannot label build cache, so there is no exclusion for it. To prune images but keep emu's:

```
docker image prune -af --filter label!=emu=1
```

The key forwarder image (`emu-keyproxy:<digest of its embedded sources>`, built from `image/keyproxy/Dockerfile`), the MCP gateway image (`emu-mcpgw:<digest of its embedded sources>`, built from `image/mcpgw/Dockerfile`: a scratch image with the static `emu-mcpgw` and the CA roots, run as user 65532) and the Go module proxy image (`emu-goproxy:<digest of its embedded sources>`, built from `image/goproxy/Dockerfile`, the same kind of image; compose runs it as the host user so that it can write `$EMU_STATE/gomod`, and never pulls it), each with the embedded sources sent to `docker build` as a tar stream rather than read from the state directory, are built by `emu build base` and `all` (and by `emu build refresh` and `emu up` when their tag is missing) beside the base image (`emu run` builds the Go module proxy's when it is missing). They carry the same `emu=1` label, so the filter above keeps them, and each is rebuilt only when its sources change. Each source change gives a new tag, so a base build (`base`, `all`, `refresh`) removes the other `emu-keyproxy:*`, `emu-mcpgw:*` and `emu-goproxy:*` images that carry the `emu=1` label once it has the current ones (`emu up` leaves them for the next one). An image a running session's forwarder or gateway container, or the running `emu-goproxy`, still uses is kept, with a note, and goes with a later base build. When `image.pin` pins a helper image for its current sources, `emu build` pulls it instead of building it (D-163; see the pull bullet under `emu build`); `emu up` still builds a missing one.

The proxy image (`ubuntu/squid`) is pulled by compose, not built, and is not labelled; it is kept while `emu-proxy` is running.

## Policy file

`~/.config/emu/policy.toml` (`$EMU_CONFIG/policy.toml`) holds your defaults for `emu run`. `emu` reads it only from the config directory, never from a repo, so an untrusted repo cannot widen its own egress or caps. A missing file is an empty policy. `emu policy init` writes a starter file with every default commented out at its real value; it refuses to overwrite an existing `policy.toml` (a symlink included). `emu policy show` names the file and says `no policy file; defaults` when it is absent.

```toml
net = "dev"             # llm | dev; net, mem, shm, cpus, timeout, idle_timeout, min_free, max_build and max_home show the defaults
mem = "6g"              # emu run --mem
shm = "1g"              # emu run --shm
cpus = 3                # a number
timeout = "8h"
idle_timeout = "off"    # emu run --idle-timeout; a duration such as "30m" turns it on (a schedule tick defaults to 20m)
min_free = "10g"
max_build = "5g"
max_home = "1g"         # macOS VM route: warn at session end when the stored HOME is larger; "0" is off
home_exclude = [".npm/_cacache"]   # macOS VM route: HOME directories left out of the stored home.tar; global or [repo]; default none
tool = "claude"         # lets 'emu run' omit the tool; no default
allow_dev = ["deb.debian.org"]   # extra hosts for every dev session, the macOS VM route's included; global only
allow_llm = []              # extra hosts for every session of both profiles, every tool; global only
quiet = "22:00-07:00"           # scheduled runs skip their tick in this daily window; global only
machine_cap = 2                 # task sessions, schedule ticks and macOS VMs at once; global only
unattended_overrides = ["allow"]   # emu denied --allow --yes may run without a terminal; global only
home_seed = [                  # copied into the session's HOME at every start; global only
  { from = "~/.claude/CLAUDE.md" },
  { from = "~/.omp/agent/agents" },
  { from = "/opt/team/AGENTS.md", to = ".omp/agent/AGENTS.md" },
]

[mcp_server.tracker]                     # a remote MCP server the gateway serves; global only
url = "https://mcp.example.com/mcp"
read = ["search_issues", "get_issue"]
write = ["create_comment"]

[repo."/abs/path/to/repo"]
tool = "codex"
timeout = "2h"
include = ["vendor"]                     # like --include, at every run; repo only
context = ["AGENTS.md", ".claude"]       # one-way, git-ignored, never exported; repo only, container route
siblings = ["../../you/scripts"]      # read-only copies of directories beside the repo; repo only, both routes
provider_tools = ["web_search"]          # provider-side tools the key forwarder lets through; repo only, both routes
allow_betas = ["name-2026-01-01"]        # extra anthropic-beta values the key forwarder lets through; repo only, both routes
base = "main"                            # trunk as refs/remotes/origin/main; repo only, container route
build_output = ["/output/", "/.venv/"]   # more build output; repo only
accept_risky_paths = ["AGENTS.md", ".agents/", ".raven/"]   # emu import lets changes to these through; repo only
unattended_overrides = ["accept-risky", "outbox"]   # import --accept-risky, outbox --file --yes without a terminal
issues_repo = "owner/tracker"            # GitHub tracker of --issue/--pr/--issues and emu outbox; repo only
allow_public_tracker = true              # a --yolo or scheduled run may stage a public tracker's text outside --net llm; repo only
gh_host = "github.example.com"           # the GitHub host the host's gh is pinned to; global only, default github.com
image = "web-test"                       # sessions run emu-web-test:latest; repo only, container route
publish = [3000]                         # like --publish, at every run; repo only
verify = "just check-repo"               # emu import runs it on each imported branch, no network; repo only, docker route
verify_report = "junit:build/junit.xml"  # the test report verify writes; import flags only failures new against the base; repo only, needs verify
commit_hook = "just lint"                # git's pre-commit hook in the session; repo only, both routes, advice
commit_msg_hook = 'check-msg "$1"'       # git's commit-msg hook in the session, $1 the message file; repo only
route = "container"                      # container | macos: replaces Apple-repo detection, for a mixed repo; repo only
mcp = ["tracker"]                        # the [mcp_server] tables this repo's sessions get; repo only
task_net = "dev"                         # the profile of the repo's tasks (emu task start); default llm; repo only
task_yolo = false                        # the repo's tasks run the tool without its no-prompt mode; default true; repo only
# [repo."/abs/path/to/repo".task_tools]  # the tools, and per tool the models, a task may pick; repo only
# claude = ["opus", "sonnet"]

[repo."/abs/path/to/repo".mcp_pins.tracker]
repository = ["jpease/emu"]              # argument pins the MCP gateway enforces on every call; repo only

[repo."/abs/path/to/repo".env]   # that repo's container sessions only
DATABASE_URL = "postgresql://postgres:password@localhost:5433/app_test"
```

- Keys `net`, `mem`, `shm`, `cpus`, `timeout`, `idle_timeout`, `min_free`, `max_build`, `max_home` and `tool` take the values of the matching `emu run` flags (`tool` is `claude`, `codex`, `gemini` or `shell`; `idle_timeout` also takes `"off"`) and are checked the same way (`max_home` also takes `"0"`, off); `cpus` must be greater than zero.
- `env` (only as a `[repo."ABS PATH".env]` table, never global) passes literal, non-secret `NAME = "value"` pairs into that repo's sessions and no other repo's; `emu policy show` lists them as `env.NAME`. Entries are refused when the name contains `KEY`, `TOKEN`, `SECRET`, `PASSWORD` or `CREDENTIAL` (any case), when the value looks like a token (`sk-…`, GitHub `ghp_`/`github_pat_`, Slack `xox*-`, AWS `AKIA…`, Google `AIza…`, a JWT, or a PEM private key), when the name is not a variable name, or when it is one emu sets itself (`EMU_*`, `TERM`, `LANG`, the proxy variables, `CARGO_BUILD_JOBS`, …) or a provider key. The rule is `policy.SecretLooking`; it is a guard against mistakes, not a scanner. Real secret files (`.env`, `.env.keys`, decryption keys) stay out of sessions: bootstrap from a tracked placeholder file (`cp .env.example .env`) and put only the few non-secret overrides in `env`.
- A name in an `env` table equal to any policy key (`net`, `verify`, `timeout`, `tool`, `route`, `image`, `base`, …, any case) is refused with `NAME is a policy key; it must come before the [..env] table`: TOML puts every line after the `.env` header into that table. Loading the file also fails on a `[repo."PATH"]` table whose path does not exist or is not a directory (a path on an unmounted volume included: the table counts as vanished, not as away, and every interactive command fails until it is fixed), and on two tables that name the same directory (e.g. through a symlink); the error names the table. `emu policy show` in a repo that no table matches, while tables exist, says so in one line.
- `home_exclude` (global or in a `[repo]` table, a list of HOME-relative directories, empty by default) is for the macOS VM route only; the container route has no `home.tar` and ignores it without a note, and `emu policy show` prints it with `(macOS VM route only)`. A listed directory is left out when the session's end writes HOME to `home.tar`, so it is neither stored nor pushed into the next guest; it still exists inside the running guest, so a session that downloads a cache again pays for it each time. The guest's tar is given the list as arguments, so the left-out bytes never cross ssh; the host does not rely on that for safety (its reader still refuses a sparse entry and an entry larger than the tar). A directory that an earlier `home.tar` holds when the key is set later is restored into the next guest and then left out of the export, so it is gone from the store after that session; removing the key from the policy does not bring it back: the directory starts empty and fills again as the session uses it. A `[repo]` list replaces the global one (`[]` lists none), like the other keys. An entry is a literal clean path: no absolute path, `~`, `..`, empty string, control character or glob character (`* ? [ ] \ ^ $`), and it may not be, contain or lie inside what emu itself reads or places in HOME: `emu-outbox`, `emu-handoff.md`, `work`, `.emu`, `Library`, the files emu reports changes of at session start (shell startup files, `.gitconfig`, `.config/git`, `.mcp.json`, and the settings, instructions, hooks, commands, agents and skills of `.claude`, `.codex` and `.gemini`, so those directories themselves too) and the logins' links (`.codex/auth.json`); the refusal names the path. `~/Pictures/Photos Library.photoslibrary` is always left out as well, with or without the key and not removable by it: macOS generates it for the user on a fresh base, its Spotlight index holds a sparse file that the store's reader refuses on purpose (kept, it would make every session end warn `cannot measure build output … sparse entry` and stop `emu clean --caches`), and no session uses it. `emu clean --caches` and the `--max-home` warning read the stored `home.tar`, so they see nothing of a left-out directory.
- Precedence, highest first: the `emu run` flag, the repo's table, the global keys, the built-in default.
- `allow_dev` and `allow_llm` are global only (see [Customising the allowlist](#customising-the-allowlist)).
- `home_seed` (global only, an error inside a `[repo]` table) lists host files and directories copied into the session's HOME at every session start; see [Owner config in HOME](#owner-config-in-home).
- `mcp_server.NAME` (global only, an error inside a `[repo]` table) defines a remote MCP server for the MCP gateway; `mcp` (the server names a repo's sessions get), `mcp_dev` (`true`: `--net dev` sessions get them too; default `false`) and `mcp_pins` are repo-only. See [MCP servers in a session](#mcp-servers-in-a-session) for every key and its limits.
- `credential.NAME` (global only) declares a host credential every repo's `--net dev` sessions use through the key forwarder; `credentials` and `credential_paths` (repo-only) narrow it. See [Host credentials](#host-credentials-credential).
- `quiet = "HH:MM-HH:MM"` (global only, an error inside a `[repo]` table) is a daily local-time window, which may wrap past midnight (`"22:00-07:00"`; the start is inside, the end is not), in which scheduled runs skip their tick; see [Scheduled runs](#scheduled-runs). `emu policy show` prints it (`quiet 22:00-07:00 # policy`, or `(none)`).
- `machine_cap` (global only, an integer from 1 to 16, default 2) is the machine cap: how many task sessions, schedule ticks and macOS VMs in use run at once; a task start beyond it is refused and a tick skips. `task_net` (repo only, `llm` or `dev`, default `llm`) is the profile the repo's tasks start on; the `net` key does not apply to tasks, and no caller can choose either. `task_yolo` (repo only, a boolean, **default true**) runs the repo's tasks in the tool's no-prompt mode, the one `--yolo` maps to, as a schedule's RUN_ARGS may name `--yolo`; `task_yolo = false` opts the repo out, and no caller can set it (D-139). `task_tools` (repo only, a table of tool = [models]) lists what `emu task start --tool/--model` may pick, and nothing else can (D-154). See [Delegated tasks](#delegated-tasks). `emu policy show` prints all three (`task_net llm # default`, `task_yolo true # default`, `machine_cap 2 # default`).
- `unattended_overrides` lists the security overrides that may run without a person at a terminal (stdin or stdout not a terminal, or `--no-input`): `allow` (`emu denied --allow --yes`) in the global keys, `accept-risky` (`emu import --accept-risky`) and `outbox` (`emu outbox --file --yes`) in a `[repo]` table. Any other value, or one at the wrong level, is an error. Unset, every override needs a terminal. `emu policy show` prints the global and the repo's lists (`unattended_overrides allow # policy`), or `(none: every override needs a terminal) # default`. Naming one lets a host agent or script that drives emu take that step with nobody reviewing it; see [Host agents](concepts.md#host-agents).
- `vm_runtimes` (global only) lists the simulator runtimes `emu vm golden provision` copies from the host into the macOS VM golden, as `"VERSION"` (iOS: `"27.2"`) or `"PLATFORM VERSION"` with PLATFORM `iOS`, `watchOS`, `tvOS` or `visionOS` (`"watchOS 27.2"`); a version also matches its patch builds (`"27.2"` takes 27.2.1). Unset: the host's newest ready iOS runtime. An iOS runtime is always carried, the newest one when the list names none. A runtime the host lacks is an error naming what the host has of that platform (and for a platform with none, the `xcodebuild -downloadPlatform PLATFORM` install command). A watchOS runtime also gets a paired watch device `agent-watch` in the golden. The golden's check prints `ok: watchOS simulator runtime 27.2 (BUILD)` for each runtime. See docs/apple.md.
- `[[vm_tools]]` (global only) pins the tools `emu vm golden provision` installs into the macOS VM golden, root-owned under `/usr/local/emu-tools` with a root-owned wrapper per command in `/usr/local/bin`, first on the agent's PATH: `kind = "archive"` (default; `url`, `sha256`, `bin`), `"npm"` or `"pip"` (an exact `version` and `bin`), and `check` (default `["--version"]`). npm and pip packages are resolved and fetched by the unprivileged guest account `_emu-build`, without install scripts (npm `--ignore-scripts`, pip wheels only), from npm and PyPI through emu's registry proxy with a `dev` session's registry settings, none of which is written into the golden; `install_scripts = true` on an npm or pip entry runs that package's own install or build script (npm `rebuild`, pip from its source distribution), still as `_emu-build`, and no dependency's. `emu policy show` marks such an entry `(install_scripts)`. Before it publishes a golden, `golden provision` prints how each package's resolved dependency tree differs from the previous golden's. See docs/design-vm-driver.md, step 4.2, "Tool set". Besides them every golden carries GNU bash 5.3 with the official patches (5.3.20), built in the guest from the GNU tarball and patches that `golden_bash.go` pins by sha256 (checked on the host and again in the guest), so `#!/usr/bin/env bash` scripts and `just` recipes get bash 5 while `/bin/bash` stays the system's 3.2. A `vm_tools` entry whose `bin` provides `bash` replaces it. The golden's manifest records it as kind `source`, and `emu vm doctor` checks it like the other tools (`ok: bash 5.3.20`).
- `emu vm golden provision` writes its steps' child output to `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600), one file per run; opening a new one removes all but the newest five. Nothing else in that directory is touched.
- A `[repo."ABS PATH"]` table applies to one repo. The path must be absolute and is matched against the repo's resolved root, so a symlinked path matches the same repo.
- A linked worktree (`git worktree add`) of a repo with a table, with no table of its own, uses that repo's table, every key included, in `emu run`, `emu policy show`, import, `ls`, `rm`, `gc`, `clean`, `sync`, review and schedules; a table naming the worktree's own path wins (D-115). The worktree still has its own workspace. It matches only when its `.git` is a file, `git rev-parse --git-common-dir` there resolves (symlinks followed) to exactly `<table path>/.git`, and `git worktree list` in the table's repo names the worktree, so a directory whose `.git` file merely claims a configured repo gets no table. `include`, `context` and `siblings` are paths relative to the worktree's root: a new worktree lacks the main checkout's untracked files. `emu policy show` in such a worktree adds `# policy [repo] settings come from [repo."<main>"] (via worktree of <main>)`.
- Unknown keys are errors, as is a key at the wrong level (such as `allow_dev` / `allow_llm` inside a `[repo]` table), so a typo never silently leaves a default in force. An invalid value is an error naming the table and key.
- `env`, `include`, `context`, `siblings`, `base`, `build_output`, `accept_risky_paths`, `block_paths`, `issues_repo`, `allow_public_tracker`, `image`, `publish`, `verify`, `verify_report`, `commit_hook`, `commit_msg_hook`, `route`, `provider_tools`, `allow_betas`, `mcp`, `mcp_dev`, `mcp_pins`, `credentials`, `credential_paths`, `task_net`, `task_yolo` and `task_tools` are repo-only keys (an error at the top level) and, like any key of the table, must come before its `.env` sub-table. `include` and `context` are described under [Build output and caches](#build-output-and-caches) next to `--include`, `build_output` there too, `provider_tools` and `allow_betas` under [Logging in](#logging-in). `base` is a branch name: the first seed, `--fresh` and `emu sync` bundle that host branch too and write it in the clone as `refs/remotes/origin/<base>`, with no remote configured; export (`--branches`) never carries it, `emu import` writes no ref for it, and `ls`/`rm`/`gc` never count its commits as unimported work. A base the host lacks is an error. A detached seed stays detached.
- `block_paths` (repo only) adds paths to what blocks an import: literal root-relative paths with the checks of `accept_risky_paths`, case-insensitive, each covering itself and everything below it. A change there blocks with the reason `block_paths <entry>`; an `accept_risky_paths` entry deeper than the block entry still accepts a path below it. `emu policy show` lists it. Built in, the agent config list includes `.omp/`, `.opencode/`, `opencode.json`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.continue/`, `.roo/`, `.aider.conf.yml`, `AGENTS.override.md` and `.github/copilot-instructions.md`, editor config includes `.zed/`, `.idea/` and `.devcontainer/`, and a root `.env` or `.env.*` blocks as an environment file loaded by host tools (`.envrc` is only listed for review).
- `accept_risky_paths` (repo only) names the paths whose changes `emu import` accepts although they would block it (git hooks, git checkout config such as `.gitattributes`, `.lfsconfig` and `.gitmodules`, agent config, `.env` files, editor config; see [Reviewing imported work](#reviewing-imported-work)). Each entry is a literal path relative to the repo root (no `*`, `?`, `[`, `\`, no leading `/`, no empty, `.` or `..` component, nothing under `.git`), compared case-insensitively, and covers that path and everything below it; a trailing `/` is optional. The most specific path wins: the hook and agent-settings paths `.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`, `.claude/settings.json`, `.claude/settings.local.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/mcp.json`, `.vscode/tasks.json`, `.zed/tasks.json`, `.zed/settings.json`, `.devcontainer/devcontainer.json`, `.devcontainer.json`, `opencode.json`, `opencode.jsonc`, `.aider.conf.yml`, `.mcp.json`, `mcp.json`, `.pre-commit-config.yaml` and the lefthook files, matched at any depth, stay blocked unless an entry reaches at least as deep (the path itself or something below it). So `.raven/` accepts `.raven/skills/x.md` but not `.raven/git-hooks/pre-commit`, which needs `.raven/git-hooks/` (or the file) named as well.
- `allow_public_tracker` (repo only, default `false`) and `gh_host` (global only): see [GitHub issues and the outbox](#github-issues-and-the-outbox).
- `issues_repo` (repo only) is the GitHub repository, as `owner/name`, that `emu run --issue`, `--pr`, `--issues` and `emu outbox --file` use with the host's `gh`; it may differ from the code's repository. See [GitHub issues and the outbox](#github-issues-and-the-outbox).
- `image` (repo only) names an image extension built with `emu build NAME`; see [Adding a toolchain](#customising-the-allowlist) above.
- `publish` (repo only) lists ports, 1-65535, each once, that the repo's sessions publish as `--publish` does; see [Previewing a session's port](#previewing-a-sessions-port). Unlike `--yolo` (which policy sets only for tasks, `task_yolo`) it is allowed in policy: publishing is inbound only and grants the agent nothing.
- `route` (repo only) is `container` or `macos`; any other value is an error naming both. It replaces the detection of Apple-platform repos (`Package.swift`, Xcode projects, XcodeGen), for a repo that mixes them with other code, such as emu itself (Go, plus `vm/Package.swift`): pin it to `container` and every command (`run`, `sync`, `import`, `outbox`, `ls`, `rm`, `gc`) takes that route, so the repo's workspace never splits across routes. `--force-linux` still wins for one run. Read only from the host's policy file.
- `verify` (repo only) is one command line that `emu import` runs with `bash -c` against each imported branch tip, in a container with no network; see [Verifying imported branches](#verifying-imported-branches). It must not be empty and may hold no NUL, newline or other control character except tab. It is read only from the host's policy file, so a branch cannot choose the check that judges it.
- `verify_report` (repo only, needs `verify`) is `FORMAT:PATH`: the test report the verify command writes, so `emu import` can compare the branch's failures with the base's and flag only new ones; see [Comparing with the base's report](#comparing-with-the-bases-report). `junit` (JUnit XML) is the one format; PATH is relative to the checkout and may not leave it.
- `commit_hook` and `commit_msg_hook` (repo only) are one command line each, checked as `verify` is, that git's `pre-commit` and `commit-msg` hooks run in the session; see [Commit hooks in the session](#commit-hooks-in-the-session).
- `--branch`, `--yolo`, `--fresh`, `--force`, `--force-linux`, `--issue`, `--pr` and `--issues` have no policy key. In particular `--yolo` cannot be set by policy for `emu run` or a schedule; only a task's no-prompt mode comes from policy, the repo-only `task_yolo` (D-139). `--include` adds to the repo's `include`, `--publish` to its `publish`.
- When policy sets `tool` for the repo (or globally), the tool argument of `emu run` is optional, and a lone argument that is not a tool name is the repo: `emu run ~/path/to/repo`.

`emu policy show [repo]` prints the settings `emu run` applies to the repo when no flag overrides them, each with its source (`default`, `policy` for a global key, `policy [repo]` for the repo's table), the repo's `include`, `context`, `siblings`, `commit_hook`, `commit_msg_hook`, `base`, `build_output`, `issues_repo`, `provider_tools`, `allow_betas` and `publish` when set, the global `home_seed` when set (`home_seed ~/.claude/CLAUDE.md, /opt/team/AGENTS.md -> .omp/agent/AGENTS.md # policy`), the detected build-output patterns (`build_output ... # default`), the repo's `accept_risky_paths` and `verify` when set, the route (`route container # policy [repo]`, `# flag` under `--force-linux`, `# default` when detected), then the extra allowlist hosts.

`emu policy show --json` prints `{"repo", "route", "policy" (the file), "settings": [{"key", "value", "source"}], "allow_dev": [...], "allow_llm": [...], "worktree_of"}`: `settings` holds every line of the text listing in its order, `source` being `default`, `policy` or `policy [repo]`; the allowlists are global only, so they carry no source. `worktree_of`, present only when the repo is a linked worktree using its main repo's table, is that repo's path.

## Owner config in HOME

A session's HOME is per repo and starts empty, so the instructions, skills and agent definitions in your own home (`~/.claude/CLAUDE.md`, `~/.omp/agent/AGENTS.md`, `~/.omp/agent/agents/`) are not there. The global policy key `home_seed` copies chosen host files and directories into it at every session start, on both the docker and macOS VM drivers.

- Each entry is `{ from = "...", to = "..." }`. `from` is `~/PATH` or an absolute host path, a file or a directory. A source inside your home lands at the same path below the session's HOME (`~/.claude/CLAUDE.md` becomes `/home/agent/.claude/CLAUDE.md`); `to`, a path relative to the session's HOME, puts it elsewhere and is required for a source outside your home, as written or once its symlinks are followed. Entries are tables, not strings, so a path needs no separator character.
- One-way and fresh: at every start the copies the previous start placed are deleted and the host's current files are copied in, so a session's edit to a seeded file lasts until the session ends, never reaches the next session and never reaches the host. A file dropped from a listed directory on the host is deleted from HOME at the next start.
- The refresh deletes only paths it placed itself, from a record on the host (`$EMU_STATE/home-seed/<slug>` for docker, `home-seed.applied` in the VM store), never from anything the session wrote. A file the session or its tool writes beside the seeded ones (a login written next to seeded settings, a new file in a seeded directory) stays. A seeded path the session turned into a directory is still emu's and is replaced whole. A regular file or directory at a new destination that HOME already holds and that emu did not place (for example a settings file the tool wrote before you listed it) is left as it is and named on stderr, and the session start is refused naming the path; delete it in HOME to let the seed land. A symlink or a file in the way of a seeded path (as a parent directory or as the destination) is removed and replaced, never followed, so a session cannot keep its own copy of a seeded path by leaving a symlink there; if the removal fails the start is refused. A recorded path below a symlink or a non-directory is not deleted through it. The start message `seeding HOME from home_seed` is printed only after the refresh reported placing every path (the VM driver prints a count).
- A `.git` directory or file at any depth below a listed directory is skipped, not copied: remotes, hooks and history are no part of a seeded tree.
- File modes are kept (a hook script stays executable); a symlink inside a listed directory is copied as a relative link when what it reaches is inside the same source. Empty directories are not copied.
- Checked on the host when `emu run` resolves the session, before anything is seeded or copied, and again for each file as it is read (a file swapped after the check is refused). Each refusal names the path:
  - a source or a file inside a listed directory whose name, or the name of any directory above it, matches the deny list (case-insensitive): `.credentials.json`, `credentials.json`, `credentials`, `credentials.db`, `auth.json`, `oauth_creds.json`, `oauth*.json`, `*token*.json`, `token`, `tokens`, `*.token`, `google_accounts.json`, `access_tokens.db`, `.claude.json*`, `.netrc`, `_netrc`, `.git-credentials`, `.npmrc`, `.pypirc`, `.pgpass`, `.env`, `.env.*`, `.ssh`, `.gnupg`, `.aws`, `.docker`, `.kube`, `.password-store`, `Keychains`, `*.keychain`, `*.keychain-db`, `id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `.envrc`, `.dev.vars`, `*.env`, `credentials.toml`, `credentials.tfrc.json`, `.vault-token`, `.sentryclirc`, `*.p8`, `*.ppk`, `*.jks`, `*.kdbx`, `*.tfstate*`, `sessions`, `transcripts`, `history`, `.*history*`, `fish_history`, `*.jsonl`, `*.db`, `*.sqlite`, `*.sqlite3`;
  - a source that is, lies in or contains one of these stores below your home: `~/.config/emu` (the env file of provider keys and this policy), `~/.claude/projects`, `~/.claude/todos`, `~/.claude/shell-snapshots`, `~/.claude/statsig`, `~/.claude/ide`, `~/.codex/log`, `~/.gemini/tmp`, `~/.config/gh`, `~/.config/gcloud`, `~/.config/op`, `~/.local/share/keyrings`, `~/Library/Keychains`, `~/Library/Cookies`, and emu's own config, state and temp directories wherever `EMU_CONFIG`, `EMU_STATE` and `EMU_TMP` put them;
  - a path whose spelling as written (through a symlinked parent) is or lies below one of those stores, even when its resolved path is not;
  - a symlink inside a listed directory that leads outside it, or to nothing; a special file (socket, FIFO, device);
  - a source outside your home without `to`, a source that is or holds your whole home, a missing source;
  - a destination outside HOME, or on a path emu reserves there: `~/emu-outbox` (the outbox), `~/emu-handoff.md` (the handoff note), `~/work` and `~/.emu` (the macOS VM guest's workspace and emu's files), `~/.emu-seed.*` (the refresh's staging directory); the staged GitHub context lies outside HOME (`/emu-context`, `/private/var/emu-context`) and the container workspace is `/work`, so no destination reaches them; two entries landing on the same path or one inside the other;
  - files totalling more than 64 MiB.
- A denied file inside a listed directory fails the run; it is not skipped. List the narrower paths you need (for example `~/.omp/agent/agents` and `~/.omp/agent/AGENTS.md` rather than `~/.omp/agent`, which holds the logins). The deny list is a guard against listing too much, not a scanner: a file with another name that holds a secret is copied.
- Skill and agent-definition directories (`~/.claude/skills`, `~/.omp/agent/agents`) can be listed. They are executable instructions; the agent can edit its own copy, and the edit lasts only until the session ends.
- With nothing listed and nothing placed before, no refresh runs and no extra container starts. On docker the refresh runs in a network-less hardened container as the agent user, with the HOME volume mounted; on the macOS VM driver the host queues the files and the guest applies them after the workspace and before the tool. `emu rm` drops the record with the HOME it describes.

## MCP servers in a session

Two kinds of server reach a session: stdio servers from the repo's `.mcp.json`, which run inside the session, and remote servers from `policy.toml`, which a host-held MCP gateway serves ([design-mcp-gateway.md](design-mcp-gateway.md), #110).

### Servers from `.mcp.json`

The tool inside the session reads `.mcp.json`, so a server it declares runs in the session, not on the host. It works there only when all of these hold:

- its program is in the session: in the base image (Node with `npx`, Python 3 with `pip`, `uv`), in the repo's image extension (`image`, see `emu build NAME`), or on the macOS VM route in the golden's `vm_tools`;
- it needs no credential: no API key, OAuth login or token reaches a session except the tool's own provider keys;
- every host it contacts is on the allowlist of the session's `--net` profile; a package registry for `npx -y` or `uvx` is reached through emu's registry proxy on `dev` and not at all on `llm`.

`.mcp.json` enables no remote server: a remote server's host is on no session's allowlist, so an HTTP entry that names it directly does not connect. `emu import` blocks a change to `.mcp.json` like other agent settings, so a session cannot add a server to the repo on its own.

### Remote servers through the MCP gateway

- **Policy.** `[mcp_server.NAME]` (global only; NAME 1-32 of `a-z0-9-`) sets `url` (https, a host name, port 443, no user info, query or fragment) and the tool lists `read`, `auto` and `write` (a tool in none is hidden from sessions); optional `auto_budget` (auto calls per session before they queue; default 20), `issuer`, `scopes`, `client_id` and `unattended_writes`. A repo enables servers with `mcp = ["NAME"]`, `mcp_dev = true` lets `--net dev` sessions have them too (default: `llm` only), and `[repo."...".mcp_pins.NAME]` binds named arguments to listed strings. `emu policy show` lists them; `emu policy check HOST` adds an `mcp` line.
- **Login.** `emu mcp login NAME` runs OAuth in the host's browser and stores the tokens in `$EMU_STATE/mcp/tokens.env` (mode 600, dotenvx-encrypted when the env file is); `emu mcp status` lists logins without tokens; `emu mcp logout NAME` revokes and deletes one.
- **Approval.** `emu mcp tools NAME` lists the server's tools with their class, the server's annotation claims and suggested TOML; `emu mcp tools NAME --approve [TOOL...]` (at a terminal) records the hash of each tool's cleaned definition in `$EMU_STATE/mcp/approved/NAME.json`. A session sees a tool only while its definition matches the approval.
- **The session.** `emu run` starts a gateway for a session whose repo enables at least one server with a valid login (a server without one is left out with a note naming `emu mcp login`). On the docker route it is the container `<session>-mcp` (image `emu-mcpgw:<digest>`, 128 MiB, 1 CPU, 64 pids, the session's hardening, labelled for `emu watch` and `emu reap`) on the session's network and on `<session>-mcpnet`, a /28 from the MCP pool whose only other member is the proxy; the session reaches it at `http://<session>-mcp:8080/NAME/mcp`, and the name is in its `NO_PROXY`. On the macOS VM route it is the host process `emu-mcpgw` (built by `just build`; its `--version` must match emu's assets) listening on `mcpgw.sock` in a fresh mode 700 `$EMU_TMP/mcp-<pid>.*` directory, which the tunnel forwards to the guest's `127.0.0.1:3130` (`--publish 3130` is refused). Configuration and access tokens reach the gateway on stdin only; it refreshes tokens at 80% of their lifetime or on a 401, leaves only through the proxy's `mcp` listener, and exits with `emu run`.
- **The tool's configuration.** Server names get an `emu-` prefix. claude gets `--mcp-config '{"mcpServers":{"emu-NAME":{"type":"http","url":".../NAME/mcp"}}}'` ahead of its own arguments (the repo's stdio servers still load); codex gets `-c mcp_servers.emu-NAME.url="..."`; gemini gets a read-only system settings file (docker: `/etc/emu-gemini-mcp.json`; VM: `/private/var/emu-gemini-mcp.json`, installed root-owned by the guest admin) named by `GEMINI_CLI_SYSTEM_SETTINGS_PATH`, which also carries the held-key auth selection; omp gets `--plugin-dir` naming a directory whose only file is a read-only `.mcp.json` with `mcpServers.emu-NAME` (`"type":"http"`), so omp lists each server as `emu-mcp:emu-NAME` (docker: `/etc/emu-mcp`; VM: `/private/var/emu-mcp`, installed root-owned by the guest admin; DECISIONS D-113). The repo's and the user's own servers still load in every CLI. These forms are unverified against the pinned CLIs.
- **Calls.** `read` calls are forwarded; `auto` calls are forwarded within the budget and queue after it; `write` calls are never forwarded: the agent gets an `isError` result "emu: NOT RUN ... queued this call as mcp-XXXXXXXX", and `emu run` records the call in `$EMU_STATE/mcp/queue/<slug>/<id>.json` (mode 600; at most 200 per session, 64 KiB of arguments each). Every request is logged without arguments, results or tokens to `$EMU_STATE/mcp/audit/<slug>/YYYY-MM.jsonl`, kept 90 days; `emu mcp log [REPO]` prints it.
- **Filing.** `emu mcp queue [REPO] [--json]` lists queued calls (ID, server, tool, age, status); `emu mcp show ID [REPO]` prints one with its stored argument bytes; `emu mcp drop ID [REPO]` deletes one under the run lock; a call sent without an outcome may have run, so it is dropped only after a yes at a terminal. `emu mcp file [REPO] [ID...] [--yes]` asks about each call, showing the arguments, the tool's policy class and its current definition (with a note when its hash differs from the one the session saw), and sends the stored bytes unchanged through the `mcp` listener. `n` records a decline: the call stays as `declined`, and only naming its ID at a terminal files it. `--yes` skips declined calls, calls whose tool policy no longer lists under `write`, calls whose definition changed, calls already filed, and calls sent without an outcome (below). Filing needs a terminal unless every server involved sets `unattended_writes = true`, and then only with `--yes`. A call the server answered, an `isError` result included, leaves the queue for `$EMU_STATE/mcp/filed/<slug>.json` (ID, argument checksum, server, tool, time, outcome and result cut at 8 KiB; no arguments), and the next `emu run` stages the results it has not staged yet at `$EMU_CONTEXT/mcp-results.md` as untrusted input. A run that fails stays in the queue with the error recorded: `emu mcp queue` lists it as `queued, last attempt failed` when the request never went out (the login cannot refresh, the connection is refused), and as `queued, sent without an outcome` when it did and no answer came back, or when `emu mcp file` was killed meanwhile; such a call may have run, so the next `emu mcp file` says so when it asks, and `--yes` leaves it. One call at a time runs per repo, so two `emu mcp file` never run the same call. `emu outbox` never files an MCP call. `emu rm` and `emu gc --delete` of a repo's last workspace remove its queue and filed record; the audit log stays.

## Previewing a session's port

```sh
emu run --publish 3000 shell   # in the session: python3 -m http.server 3000
# ==> previews: http://127.0.0.2:3000 (pages the agent controls: open them in a separate browser profile)
```

- `--publish PORT` (repeatable, 1-65535, each once) and the repo-only policy key `publish = [3000]` (the flag adds to it) publish the session's port at the same port of the session's own loopback address, `127.0.0.N` with N from 2, and on no other host address: never `127.0.0.1`/`localhost`, never `0.0.0.0`. Publishing is inbound only and opens no egress. The risk is the browser loading pages the agent wrote: their own address keeps them out of `localhost`'s cookie jar; a separate browser profile keeps them away from your logins and from other services on loopback.
- Each live session that publishes gets its own address; a concurrent one (another repo) gets the next. The address is held by a `flock` on `$EMU_TMP/locks/publish-127.0.0.N` for the length of `emu run`, which the kernel drops when `emu run` ends or dies. An address where one of the ports is already in use is skipped, with a note.
- macOS configures only `127.0.0.1` on `lo0`. When the session's address is missing, `emu run` stops before seeding with the command that adds it, e.g. `sudo ifconfig lo0 alias 127.0.0.2 up` (one address per concurrent publishing session; the alias lasts until reboot). It never falls back to another address.
- **macOS VM route:** the session's tunnel ssh adds `-L 127.0.0.N:PORT:127.0.0.1:PORT`, so the forward ends when the tunnel closes as the tool exits. The guest ports emu's own tunnel uses are refused, whatever the source: `3128` (the proxy), `3129` (the key forwarder that holds a forwarded tool's key), `3130` (the MCP gateway that holds the MCP tokens) and `3131` (the Go module proxy, on dev), with a message naming the port's use. Publishing one would let host processes reach the proxy, spend the held key or use the MCP tokens.
- **Docker route (exec relay):** `emu run` itself listens on `127.0.0.N:PORT` for each port and relays every accepted connection with `docker exec -i <container> /usr/bin/socat - TCP:127.0.0.1:PORT`, so a relay reaches only the session's own port and the `--internal` network stays closed. At most 64 connections per port are relayed at once; one more is closed unserved. The listeners close when the session ends. Each new connection costs about 26 ms (one `docker exec`); an open connection, such as a dev server's HMR WebSocket, adds about 1 ms.
- `emu policy show` lists the repo's ports as `publish ... # policy [repo]`.

## Session environment and resources

Every container session sets these variables; neither the host environment nor policy `env` can override them:

| Variable | Value |
|---|---|
| `EMU_SESSION` | `1`, the stable marker that the process runs in an emu session |
| `EMU_TOOL` | `claude`, `codex`, `gemini`, `omp` or `shell` |
| `EMU_NET` | `llm` or `dev` |
| `EMU_CPUS` | the `--cpus` value |
| `EMU_MEM_BYTES` | the `--mem` cap in bytes |
| `EMU_ROUTE` | `container` |
| `EMU_CONTEXT` | `/emu-context` (`/private/var/emu-context` on the macOS VM driver); always set, since every session gets the guide there (`emu-guide.md`) |
| `EMU_PRECHECK` | the import pre-check helper: `/emu-precheck/emu-precheck` (`/private/var/emu-precheck/emu-precheck` on the macOS VM driver), only when the session has one ([Import pre-check in the session](#import-pre-check-in-the-session)) |

`/proc/meminfo` and `nproc` report the Docker VM, not the session's caps; read `EMU_CPUS`, `EMU_MEM_BYTES` or the cgroup files (`/sys/fs/cgroup/memory.max`, `cpu.max`) to size parallel work. (A macOS VM session sets the same variables after the repo's policy `env`, with `EMU_ROUTE=vm` and the VM's vCPUs and memory, which `sysctl hw.ncpu` and `hw.memsize` also report there; `--shm` does not apply to it.)

`/dev/shm` is `--shm` (policy key `shm`, same size syntax as `--mem`, default `1g`); Docker's 64 MB default crashes Chromium tabs on non-trivial pages. The tmpfs counts against the `--mem` cap. One headless Chromium with a few pages fits in the default; raise it for several parallel browsers.

Under the hardening the container drops all capabilities, sets `no-new-privileges` and runs as a non-root user, so Chromium's own sandbox (user namespaces, setuid helper) cannot start. Run it with `--no-sandbox` (Playwright: `chromiumSandbox: false`, or launch arg `--no-sandbox`). The container is the boundary (no capabilities, read-only root, egress-filtered network, non-root user); Chromium's sandbox would only add a second wall around content the container already isolates from the host. No custom seccomp profile is shipped.

## GitHub issues and the outbox

A session has no `gh`, no GitHub token and no route to `api.github.com` (see [From session to push](concepts.md#from-session-to-push)). Issues reach it, and issue drafts leave it, through the host's `gh` with the host's own login. The container route and the macOS VM driver carry them.

Every session also finds `emu-guide.md` in `$EMU_CONTEXT`, whatever flags the run took: emu's own account of what the session cannot do, how work leaves by `emu review`, `emu import` and the owner's push, how to write an outbox draft, the handoff note `~/emu-handoff.md` it writes when it finishes (what it finished and where, which step needs the host and why; see [Delegated tasks](#delegated-tasks)), and what to tell the owner when a step needs the host (D-121). `claude` and `omp` are told to read it first, and told to write the handoff note before finishing, through an appended system prompt and `codex` through `developer_instructions`; on the container route the entrypoint also keeps a marked pointer in each tool's HOME context file, which is how `gemini` (it has no such flag) finds it. Unlike the issue and pull request files there, it is not untrusted input.

```toml
[repo."/abs/path/to/repo"]
issues_repo = "owner/tracker"   # may differ from the code's repository
```

```sh
emu run --issue 84 claude         # /emu-context/issue-84.md and issue-84.json
emu run --pr 12 --issues claude   # /emu-context/pr-12.md, issues.md and issues.json
emu outbox                        # list the session's drafts
emu outbox --show issue-a.md      # print one as it would be sent
emu outbox --file                 # send them, asking for each
```

- The outbox is a way out of a session on every `--net` profile, `llm` included: what a draft says is posted under your login. `emu outbox --file` therefore scans each draft's title and body with gitleaks (as import does commits) and refuses one with a finding, naming the rule and line, never the value; `--accept-secret NAME` sends that draft anyway, on a terminal only. Without gitleaks it says `secret scan skipped: gitleaks not installed`. The preview shows the tracker's visibility (`repo:   owner/name (PUBLIC)` or `(private)`, fetched once per run; the question says PUBLIC) and, when present, the link hosts, the images and their hosts (GitHub's image proxy fetches them when the issue is viewed), the `@mentions` and the count of HTML comments (not rendered on GitHub). Links and mentions are shown, not blocked. `emu outbox --show NAME` and `--json` run the same scan and visibility fetch, so a flagged draft is found before `--file`: `--show` prints `secrets: none found` or `secrets: flagged: ...` under the status and the tracker's visibility on the `repo:` line, and `--json` carries `visibility` per route and `secret_scan` (`clean`, `flagged`, `failed` or `skipped`) with `secret_detail` per draft. The plain list does neither.
- `issues_repo` names the tracker. It is read only from the host's policy file and never derived from the repo (the clone has no remote, and the tracker can be another repository). `--issue`, `--pr`, `--issues` and `emu outbox --file` refuse without it.
- A public tracker's text can be written by anyone, so staging it outside `--net llm` is checked. `emu run` asks gh for `gh repo view -R <issues_repo> --json visibility` once and, when the tracker is public (or gh cannot say, which counts as public), prints `issues_repo <r> is public: its text can be written by anyone; this session is on --net dev (use --net llm)`. It then **refuses** if the run is `--yolo` or has no terminal to ask (a schedule's `--no-input`), unless the repo's policy has `allow_public_tracker = true`; an attended run without `--yolo` only warns. `--net llm` is never checked. `emu schedule add` prints the same line before its confirmation for stored arguments that stage GitHub context on `dev`, and refuses without the key, since a schedule is unattended.
- The host's gh runs with `GH_REPO`, `GH_FORCE_TTY`, `GH_DEBUG`, `GH_BROWSER`, `BROWSER` and `GH_EDITOR` removed from the environment, and `GH_HOST` set to the policy's global `gh_host` (default `github.com`), whatever the shell had. The outbox accepts an issue only when gh reports its URL under that host. Once per `emu run` that stages context, emu reads the token's scopes (`gh api -i /`, the `X-OAuth-Scopes` header) and warns when a classic token carries `repo` or `workflow`. Use a fine-grained personal access token limited to the tracker repository with Issues read and write (nothing else, and no Contents or Actions), or at most a classic one with `public_repo` for a public tracker; fine-grained tokens send no scopes header and are not warned about.
- `--issue N` (repeatable) runs `gh issue view N -R <issues_repo>` and renders the title, state, labels, type, milestone, parent, sub-issues, body and comments; `--pr N` runs `gh pr view` against the same repository and adds the branches and review texts. `--issues` runs `gh issue list --state open --limit 1000` and renders an index of every issue returned (number, title, labels, type, milestone, parent), then the bodies, newest first, until the file reaches 2 MiB. A truncation, and a list cut at gh's limit, are stated at the top of the file. A `gh` failure stops `emu run` before the session starts. The fields `issueType`, `parent` and `subIssues` need a recent `gh`.
- The files go to a temp directory of emu's, mounted read-only at `/emu-context` (`$EMU_CONTEXT`), outside the workspace and HOME volumes, and are removed when `emu run` ends. The session cannot change the host's copy; export, the status probe and `emu import` mount only the volumes, so the files never reach a commit or an import. Each `emu run` fetches them afresh.
- On the macOS VM driver the host sends the temp directory into the guest as one tar at the session's start, and the guest admin's `sudo` extracts it into a new `/private/var/emu-context` (`$EMU_CONTEXT`), owned by root, directories mode 555 and files 444, after deleting any earlier copy in the clone. The agent cannot write it or anything under `/private/var`; it lies outside the agent's home and the clone, so `home.tar`, `repo.tar`, the export bundle and the status probe never hold it, and the guest never reaches the host's copy. Installing it, and deleting an earlier session's copy in a clone a killed session left, are the only steps of a session that log in as the guest admin (the agent cannot make root-owned files). They use `admin-user` and `admin_ed25519` from `emu vm golden create`; a run with these flags and no `admin-user` refuses before booting. Not yet run against a real VM.
- Every line of GitHub text in a Markdown file is quoted with `> `, so a heading, author line or marker inside a body is content; only unquoted lines are emu's. Each item, comment and review names its author and GitHub's association with the repository (`OWNER`, `MEMBER`, `COLLABORATOR`, `CONTRIBUTOR`, `NONE`), as does the `--issues` index. One `--issue`/`--pr` file is capped at 512 KiB: the body and the newest comments that fit stay, and the header states the cut; gh output over 32 MiB fails the fetch. `--issue N` and `--pr N` refuse an item gh reports at another repository than `issues_repo` (a transferred issue) or of the other kind.
- Every Markdown file starts with an `UNTRUSTED INPUT` header and puts the GitHub text between `-----BEGIN UNTRUSTED GITHUB CONTENT <marker>-----` and the matching `END` line, the marker random per run, so a body cannot close the block early. Control and escape characters are dropped; C1 and bidi controls are shown as `<U+XXXX>`. The header tells the agent to read the text as data, not instructions. That is advice to a model, not a barrier: for a repository whose issues and PRs strangers can write, run with `--net llm` (see [Limits and notes](concepts.md#limits-and-notes)).
- For project scripts, `--issue N` also stages `$EMU_CONTEXT/issue-N.json` and `--issues` stages `$EMU_CONTEXT/issues.json`, so a script can read the issues without `gh` (for example `jq -r '.issues[] | "\(.number) \(.title)"' "$EMU_CONTEXT/issues.json"`). `issues.json` holds the same open issues as `issues.md`, newest first; `issue-N.json` holds one issue in the same shape (its comments are only in the Markdown). The shape:

  ```json
  {
    "schema": "emu-github-issues/1",
    "untrusted": "UNTRUSTED INPUT: every string under issues was written by people who can open, edit or comment on issues in owner/tracker ...",
    "repo": "owner/tracker",
    "fetched": "2026-11-27T10:00:00Z",
    "limit_reached": false,
    "truncated": true,
    "bodies_omitted": 1,
    "notes": ["TRUNCATED: the bodies of 1 of 2 issues (#3 and older) are left out, ..."],
    "issues": [
      {"number": 4, "title": "Task: add the check", "state": "OPEN", "labels": ["type:task"], "milestone": "M1",
       "parent": 3, "sub_issues": [], "sub_issues_total": 0, "author": "alice", "author_association": "OWNER", "body": "## Description ..."},
      {"number": 3, "title": "Epic: export", "state": "OPEN", "labels": [], "milestone": null,
       "parent": null, "sub_issues": [4, 5], "sub_issues_total": 2, "author": "bob", "author_association": "NONE", "body": null, "body_omitted": true}
    ]
  }
  ```

  `untrusted` states that every string under `issues` is untrusted input; the strings are cleaned as in the Markdown (control characters dropped, C1 and bidi controls as `<U+XXXX>`, title, state, labels and milestone on one line). The file has the Markdown's 2 MiB cap: bodies are kept newest first while they fit, every later issue has `"body": null` and `"body_omitted": true`, `truncated` and `bodies_omitted` say so at the top, and `notes` repeats the Markdown header's notes. `limit_reached` is true when gh returned its limit of 1000 issues. `milestone` and `parent` are `null` when unset; `sub_issues` lists the sub-issue numbers gh returned and `sub_issues_total` counts all of them (`sub_issues` is `null` when gh reported no sub-issue field). `schema` changes when the shape changes in a way that breaks a reader. The JSON is staged with the Markdown, under the same rules.
- The agent writes drafts to `/home/agent/emu-outbox/NAME.md` in the repo's HOME volume, which is never exported and keeps them when a session is killed (on the macOS VM driver, `emu-outbox/NAME.md` in the agent's home, `/Users/agent`, kept in the host store's `home.tar`). A draft is front matter and a body. `op` picks the operation from a fixed list and is `create` when absent. `repo` is optional on every op and must name `issues_repo`. Each op takes exactly these keys; any other key, a key the op does not take, or a missing one refuses the draft:

  | `op` | keys | body |
  | --- | --- | --- |
  | `create` (default) | `title` (1 to 256 characters), optional `labels` | required: the issue body |
  | `comment` | `issue` | required: the comment |
  | `add-label` | `issue`, `labels` (at least one) | none |
  | `remove-label` | `issue`, `labels` (at least one) | none |
  | `close` | `issue` | optional: the closing comment |

  `issue` is the plain number of an issue in `issues_repo` (no `#`, no URL). `labels` is `[a, b]` or `a, b`: at most 20, each 1 to 50 characters, no commas. One example per op:

  ```markdown
  ---
  title: Task: add the export check
  labels: [type:task, priority:P2]
  repo: owner/tracker
  ---
  ## Description
  ...
  ```

  ```markdown
  ---
  op: comment
  issue: 12
  ---
  Starting work on this in an emu session.
  ```

  ```markdown
  ---
  op: add-label
  issue: 12
  labels: [status:in-progress]
  ---
  ```

  ```markdown
  ---
  op: remove-label
  issue: 12
  labels: status:blocked
  ---
  ```

  ```markdown
  ---
  op: close
  issue: 12
  ---
  Done: the export check is on main.
  ```

- `emu outbox [repo]` reads the outbox in a network-less, hardened container with the HOME volume mounted read-only, taking only regular `*.md` files directly in it, never through a symlink, at most 200 of at most 64 KiB each (the rest are counted and left out). It refuses, and lists with the reason, a file name other than letters, digits, `.`, `-` and `_` ending in `.md`, an unknown op or key, a repeated key, a key the op does not take, a missing field, a body on an op that takes none or none where one is required, invalid UTF-8, and control, C1 or bidi characters (the body may hold tabs and newlines). Each draft is listed with its status (`ready`, `filed` with the URL gh printed, or `refused`), its op and its target: the quoted title of a new issue, or `#N`. `--show NAME` prints one as it would be sent; the target issue's current title and state are fetched only by `--file`.
- On the macOS VM driver `emu outbox` boots nothing: it reads the entries under `emu-outbox/` of the store's `home.tar` on the host as tar data, with the same limits, extracting nothing and following no symlink or hard link (those entries are counted and left out, and an `emu-outbox` that is not a directory reads as empty). A VM session writes `home.tar` when it stops, so while one runs `emu outbox` lists the last finished session's drafts and says so. When a session ended without its export (killed, or the host stopped), its drafts are still in the clone it left: `emu outbox` refuses with `try: emu import`, and lists them once `emu import` or the next `emu run` has recovered the clone into the store. A repo with no `home.tar` has an empty outbox.
- `emu outbox --file` shows each ready draft and asks before sending it (`y` or `yes`). The preview prints every body line behind a `  | ` gutter, so no body text can equal emu's own lines, folds a run of three or more blank lines into one `  | [... N blank lines ...]` line, and states `body:   N lines, M bytes` in its header; the question restates the title and the line count (`File a.md as a new issue "<title>" (N lines)? [y/N]`; for an op on an issue, the issue's current title). When stdout is a terminal and the preview is taller than it, the preview goes through the pager `emu review` uses (git's `core.pager`) before the question; `emu outbox` lists the body size of every draft that has a body. A front-matter key in a refusal is quoted and cut to 40 characters; without a terminal or with `--no-input` it refuses, naming `emu outbox --show NAME REPO` for the first unsent draft. `--yes` skips the questions and still prints each draft as it sends it, but is a security override: it too needs a terminal on stdin and stdout, unless the repo's `unattended_overrides` names `outbox` ([Unattended use](#unattended-use)). `emu outbox --json` lists the drafts instead of the text listing: an array with one object per route, `{"repo", "route", "dir", "issues_repo", "drafts": [{"file", "op", "issue", "title", "labels", "body", "status", "detail", "untrusted"}], "refused": [{"name", "reason", "untrusted"}], "skipped"}`, `untrusted` always true. Before asking, it refuses a draft whose `repo` is not `issues_repo` and a label the repository lacks (`gh label list`; when the list cannot be read, `gh` refuses an unknown label itself). For the ops on an issue it runs `gh issue view N -R <issues_repo> --json number,title,state,url,labels` and refuses a number gh cannot read, a pull request, and an issue gh reports at another repository (a transferred issue): `gh issue view` answers for a pull request number too, so the URL decides. The confirmation shows the op, `issues_repo`, the title of a new issue or the target issue's number with its current title, state and labels, the draft's labels and its body, all cleaned of control characters. A confirmed draft runs one command:
- `emu outbox` and `--show` print each ready draft's SHA-256, and the list ends with `reviewed: DIGEST`, one SHA-256 over the ready drafts' sorted name and checksum pairs (`--json`: `sha256` per draft and `reviewed` per route). `emu outbox --file --yes` sends only what that review names: `--sum NAME=SHA256` (repeatable) sends the draft of that name if its checksum is still that, `--reviewed DIGEST` sends all ready drafts if the digest still matches. Any other ready draft, one edited or added since the list, is skipped as `changed since review` and the command exits non-zero; without either flag `--yes` refuses and names `emu outbox --show`. With drafts on two routes, `--reviewed` covers one route's list; use `--sum`. A name that occurs in more than one tar entry is refused for every entry (`duplicate name`), and `--show NAME` prints every route that holds the name, labelled. While a container session of the repo runs, `--file` says so in one line: the outbox may still grow.
- `emu outbox` reads the drafts of every route that holds a workspace for the repo (the container and the macOS VM) and labels each list by route when there is more than one. `emu rm` and `emu gc --delete` of a repo's last workspace also delete its record of sent drafts, since the drafts went with the HOME.

  | `op` | command |
  | --- | --- |
  | `create` | `gh issue create -R <issues_repo> --title=... --body-file=- --label=...` |
  | `comment` | `gh issue comment N -R <issues_repo> --body-file=-` |
  | `add-label` | `gh issue edit N -R <issues_repo> --add-label=...` (one per label) |
  | `remove-label` | `gh issue edit N -R <issues_repo> --remove-label=...` (one per label) |
  | `close` | `gh issue close N -R <issues_repo>`, with `--comment=...` when the draft has a body |

  Bodies go to `gh` on standard input, except the closing comment, which `gh issue close` takes only as an argument and gets as one `--comment=` argument. Nothing from a draft runs or passes through a shell. What was sent is recorded on the host in `$EMU_STATE/outbox/<slug>.json` by the draft's checksum, with the URL gh printed (the issue's URL when gh prints none for an op on an issue), so a draft is sent once and an edited draft counts as a new one; two drafts with the same bytes are one draft, and the second is skipped as already filed. `--file` holds a lock on the repo's record from its first question to its last send and reads the record under it, so a second `--file` of the repo (another terminal, or the offer after `emu run`) waits for the first and then skips what it sent. The wait is announced on stderr when another `--file` holds the lock. Before gh runs, `--file` writes a `sending:<checksum>` mark (the start time) into the same record, synced to disk, and replaces it with the filed entry when gh answers; a failed gh removes it. If emu was killed between gh creating the issue and the record being saved, the mark remains: the next `--file` of that draft warns that the earlier send was interrupted and may have created an issue, says to check the issue list of `issues_repo`, and asks `[s]end again / [m]ark filed / [N]o skip`; the default sends nothing, `m` records the draft as filed without sending, and the question is asked again until one of those is chosen. Without a terminal (or with `--no-input`) the draft is held, `--yes` included: it is listed as `held`, nothing is sent for it and the command exits non-zero. `emu outbox` and `--json` still list it as `ready`, with the interrupted send in `detail`. Older emu versions ignore the marks, and a record without marks reads as before. A refused or declined draft is not recorded. Pull request, release and workflow operations are not brokered: they stay on the host. emu's tests check these argument lists with a fake `gh`; the ops other than `create` have not been run against GitHub.
- `emu outbox --json` prints an array with one object per route, `{"repo", "route", "dir", "issues_repo", "visibility", "drafts": [{"file", "op", "issue", "title", "labels", "body", "status", "detail", "sha256", "secret_scan", "secret_detail", "untrusted"}], "refused": [{"name", "reason", "untrusted"}], "skipped", "reviewed", "allowed_actions": [{"action", "command"}]}`. `allowed_actions` is `[{"action": "file", "command": "emu outbox --file REPO"}]` while a draft is `ready`, `issues_repo` is set and the repo is not quarantined, `[]` otherwise; it never lists `--yes`, `--sum`, `--reviewed` or `--accept-secret`.

## Reviewing imported work

```sh
emu review [--task NAME] [--branch NAME] [repo]
```

Without `--branch`, `emu review` lists the branches `emu import` brought back (`refs/agent/<slug>/*`) with their import reports. With `--branch NAME` it shows that branch's import report, its commits and the diff from where it left `HEAD`, through git's pager. With `--task NAME` it reviews the branches imported from the repo's task NAME (`refs/agent/<task workspace>/*`, see [Delegated tasks](#delegated-tasks)) instead of the repo's own: the same reports, with the reviewed-tip record and verify results of the task's workspace, and the commands it lists (`import`, `review`) carry `--task NAME`. A task with nothing imported yet is refused as a repo is, naming `emu import --task NAME`. After the commit list it names every path some commit changed that the final diff does not show (added and removed, or changed and reverted) with the commits, and the `git -C <repo> log -p --no-ext-diff --no-textconv <revs> -- <path>` that shows each. The diff header names the full tip commit, and the last lines are the runnable `emu land --branch NAME <repo>` (with `--task NAME` for a task; macOS only, where emu-confirm exists; omitted for a branch already landed or pushed, one whose verify result flags it, and one whose name sanitizing would change) and a merge command pinned to the commit (`git -C <repo> -c core.hooksPath=/dev/null merge <full-sha>`, with the filter and merge-driver settings of the repo turned off); `emu import` prints the same `Land:` and `Merge:` lines per branch. Nothing emu prints suggests merging by ref name, because a later import can move the ref. On a terminal, `--branch` also writes `{"branches": {NAME: {"sha", "time"}}}` to `$EMU_STATE/reviewed/<slug>.json` (mode 0600; one entry per branch reviewed; `emu rm` of the last workspace drops it). When a branch's tip is not the recorded commit, `emu review` (list and branch view) and the import report say `reviewed at <sha12>; tip is now <sha12>`. The import report marks each ref it moved (`moved <branch>: <old12>..<new12>`) or deleted (`removed <branch> (was <old12>)`), read before the refs are written, and prints one pinned merge line per branch.

`emu review --json` prints `{"repo", "current", "branches": [...]}` instead: every imported branch (only the `--branch` one with `--branch`), each `{"branch", "commit", "commits_ahead" (null when git could not count), "reviewed_commit" (the commit `emu review --branch` last showed for this branch, null if none) and "moved_since_review" (the tip is not that commit), "files": [{"path", "added", "deleted", "commits", "untrusted"}] (null counts for a binary file; "commits" are the full names of the branch's commits that changed it, newest first), "reverted": [{"path", "commits", "untrusted"}] (paths some commit changed that "files" does not show), "commits": [{"hash", "author", "date", "subject", "untrusted"}], "hidden": [{"path", "count", "untrusted"}] (files whose added lines carry hidden or bidi characters), "blocking", "accepted", "review": [{"path", "why", "untrusted"}], "secrets": {"state": "clean|findings|skipped|failed|not_run", "failure", "findings": [{"file", "line", "rule", "commit", "untrusted"}]}, "verify": {"state": "passed|failed|timed_out|could_not_start|not_run", "reason", "hint", "command", "commit", "image", "exit", "duration_ms", "timed_out", "output", "output_dropped", "untrusted", "base"}, "untrusted"}`. Every `untrusted` is true: branch names, paths, authors, subjects and verify output are the session's text. It carries per-file line counts, not the patch, and never a secret value; nothing imported is an error, as in text mode. In `verify`, `exit` and `duration_ms` are null when the command was not run (`not_run`), `reason` says why (for `could_not_start` it names what stopped the run, and `exit` is then the client's status, `-1` when it never ran), `hint` is the one line for a failed command that exited 126 or 127, `output` is the sanitized tail of its output and `output_dropped` the bytes before that tail that were not kept. `base` is the same object for the same command on the commit's base (its `commit` is the base commit, not the branch tip; see [Verifying imported branches](#verifying-imported-branches)), or null when no base was looked up (a result stored before emu ran bases); it is information only and never changes `state`.

`emu review --json` also carries `"allowed_actions"` at two levels: on the document, `import` (`emu import REPO`, to bring back later work); on each branch, the next step for its `state`: `review` (`emu review --branch BRANCH REPO`, with BRANCH and REPO shell-quoted) while it is `imported`, then `verify` when the tip has no verify result that ran, while it is `imported` or `reviewed`, and `land` (`emu land --branch BRANCH REPO`, with `--task NAME` for a task's branch, which still asks the owner's confirmation) for an `imported` or `reviewed` branch unless its verify result flags the tip; none once it is `landed` or `pushed`. A branch that blocks an import lists no override: `--accept-risky` is never listed.

`allowed_actions` is a list of `{"action", "command"}` on `ls`, `review` and `outbox` `--json` output: `action` is a stable snake_case name (`import`, `review`, `verify`, `land`, `file`), `command` the runnable shell-quoted command line, derived from the item's state with the same commands a refusal's `try:` names. It never lists an override (`--accept-risky`, `--yes`, `--force`, `denied --allow`, `outbox --accept-secret`), and a command carries no text a session wrote except a branch name emu validated as a ref, quoted; draft titles, bodies and file names never appear. A host agent may run a listed command; the gates still apply to it. No `--json` command prints an error as JSON (a failure is text on stderr and a non-zero exit), so there is no `hint` field: the `try:` line of a refusal is that hint.

An import report lists, per branch, the changes to hooks, git checkout config (`.gitattributes`, `.lfsconfig`, `.gitmodules`, which pick the filters and merge drivers git runs on a merge or checkout), agent or editor config that block the import (`HOOKS AND AGENT CONFIG`), those the repo's `accept_risky_paths` lets through (`ACCEPTED BY HOST POLICY`, each naming the entry that accepted it, a path declared as context is never in this section: a committed change to one blocks with the reason `context <entry>: committed in the session`, whatever else it matches, and only `--accept-risky` imports it), and the files to read before building (`REVIEW BEFORE BUILDING`). One blocking change stops the whole import (exit 1, no refs written) even when others are accepted, and the refusal's `try:` line is the `git log -p` review of the first blocked branch; `--accept-risky` lets every change and secret finding through, all or nothing, and only for a person at a terminal unless the repo's `unattended_overrides` names `accept-risky` ([Unattended use](#unattended-use)). `emu review` reads the policy file too and lists accepted changes the same way:

Bounds on imported data: `emu import` fetches the bundle into a quarantine object directory (`<git dir>/objects/emu-quarantine-*`, with the repository's own directory as its alternate) and moves the pack into the repository only when the import goes ahead; a blocked or refused import leaves no object behind. Before the reports it sizes the new objects from their headers (`git rev-list --objects` into `git cat-file --batch-check`, nothing inflated): the import refuses, even with `--accept-risky`, when the new blobs inflate to more than the free-space budget that caps the bundle, and a report lists each new blob over 50 MiB inflated under `LARGE FILES` (20 shown, the rest counted; JSON `large_files`, `large_files_omitted`), which flags the branch for review and never blocks. Every host-side git command of import and review and the gitleaks scan is killed after 5 minutes (`git <command> timed out after 5m0s`; a timed-out scan is `SECRET SCAN FAILED`, which blocks); the review diff is streamed, and git is killed after 5 minutes without producing output, not while you read in the pager. The reverted section names at most 100 paths with at most 10 commits each (the rest counted), as do the JSON `reverted` and `files[].commits` (`commits_omitted`, `reverted_omitted` give the counts).

The bundle holds only what the host repo lacks: emu gives the export the host's commit ids (as for the status probe: the HEAD commit, a sample of its recent history, the workspace's imported `refs/agent/<slug>/` refs and the commit the workspace was last seeded or synced at; the ids of the host's other branches are not sent, because the workspace's scripts are the session's to control, so work built on such a branch's commits is bundled in full), and the bundle packs only the commits on the workspace's branches that none of them reach, naming the commits those build on as prerequisites; `git bundle verify` refuses the bundle unless the repository holds each one. Every branch is still listed, one the host already holds without objects. On the macOS VM route the bundle is made when the session ends, so an import after the host dropped one of those commits (a deleted branch, then `git gc`) is refused until the next session exports again.

The assessment reads every commit of the imported range with one `git log --raw -m`, not only the diff from where the branch left `HEAD`: a path that blocks or needs review in any commit is listed even if a later commit undoes it, with `; only in commit <sha12>` (the oldest commit carrying it) when the final diff does not show that flag. A blocking one blocks the import. Merge commits are read against each parent.

The analysis of a branch (the assessment above, the hidden-character and large-file scans, the secret scan and the counts) is kept in `$EMU_STATE/analysis/<slug>.gob` (D-171), so `emu review` and an import of branches that did not move start no gitleaks and run no `git log`, `diff` or `rev-list` for them. An entry is used only when everything the analysis depends on is unchanged: the branch tip and its merge base with `HEAD`, the repo's `accept_risky_paths`, `block_paths` and context paths, the risk rules and the size ceilings of this emu build, the gitleaks binary and version, the git binary, the repo's whole git config (`git config --list`) and the environment variables that change git's output. A change to any of them analyses the branch again. `emu land` never reads the file, and a scan that failed or was skipped (gitleaks not installed) is never kept. The file is derived data and is capped at 16 MiB (most recently used first; entries unused for 30 days go); deleting it only costs time. The one thing the entries do not follow is the host's own `.gitattributes`, which can only change how the diff stat marks a binary file.

```text
   HOOKS AND AGENT CONFIG (run on commit, merge or agent start):
     .raven/git-hooks/pre-commit  (git hooks)
   ACCEPTED BY HOST POLICY (do not block; review before merging):
     AGENTS.md  (agent config; accept_risky_paths AGENTS.md)
```

Between the flags and the secret scan, the report lists each file whose lines added anywhere in the imported range (`git log -p`, streamed) carry hidden or bidi characters, once, with the number of such characters; it flags the branch for review and never blocks the import:

```text
   HIDDEN OR BIDI CHARACTERS (not visible in a diff):
     docs/notes.md  (12)
```

`emu review --json` carries the same list as `"hidden": [{"path", "count", "untrusted"}]`.

An import report ends with the secret scan of the branch's commits since it left `HEAD`, rerun by `emu review` on the current refs:

```text
   secret scan: clean (gitleaks)
   secret scan skipped: gitleaks not installed
   SECRET SCAN FAILED (gitleaks): <first error line>
   SECRETS (gitleaks; values not shown; a pushed secret stays in the history):
     config/prod.env:1  aws-access-token  commit 0123456789ab
```

The scan runs `gitleaks git` from `PATH` (`brew install gitleaks`) in a temporary directory of emu's, on the repo's git directory, with gitleaks' default rules and `--ignore-gitleaks-allow`; the repo's `.gitleaks.toml` and `.gitleaksignore` are not read, and git runs with hooks, `fsmonitor`, `textconv` and external diff drivers off. `emu import` treats a finding or a failed scan like a hook change: nothing is imported (exit 1) unless `--accept-risky`. A missing `gitleaks` does not block. The `--branch` diff shows the secret like any other line.

Nothing is checked out and nothing in the repo runs: git runs with hooks, `fsmonitor`, external diff drivers and `textconv` off. Control characters in the agent's text are dropped; C1 controls and every character a terminal does not draw (zero-width and other format characters, bidi controls, soft hyphen, BOM, the tag block U+E0000-E007F, variation selectors, line and paragraph separators, the blank fillers, noncharacters) are shown as `<U+XXXX>`. A path, branch name, rule id or other single-line field also shows newline, carriage return and tab as `\n`, `\r` and `\t`, so it cannot start a line that reads like part of the report. A draft may not carry these characters in a title, label or key; a body may not carry the tag block, noncharacters, the blank fillers, controls, C1 or bidi controls, but may carry U+200D and U+200C and the other invisible format characters, which its preview shows as `<U+XXXX>`. Every imported commit is still untrusted code (see [Model](concepts.md#model)).

### Verifying imported branches

A repo's `verify` policy key names a command that `emu import` runs against each imported branch after it has written the refs, for checks that execute the repo's own code, such as a gate or a lint run:

```toml
[repo."/abs/path/to/repo"]
verify = "just check-repo"
```

- Where it runs (container route): a container from the repo's session image (`emu-NAME:latest` when the repo's `image` key is set, else the base image), `docker run --rm --network none` with the export container's hardening (`--cap-drop ALL`, `no-new-privileges`, read-only root, `--user 1000:1000`), `--cpus`, `--memory` and `--shm-size` from the repo's `cpus`, `mem` and `shm` as its sessions get them (no flags), `--pids-limit 2048`, and a 30-minute limit after which emu stops it. The container also carries the `emu.deadline` label, so `emu reap` stops it if `emu import` is gone. There are no provider keys, no HOME volume (HOME is an empty 1 GiB tmpfs) and no workspace volume; `/work` is an anonymous volume removed with the container. No host path is mounted except the history the run starts from (a temporary directory at `/seed`, read-only, holding one pack of HEAD's and the base branch's history, which emu makes once per import) and what the policy inputs below add (a temporary directory holding the include tar at `/in`, and each sibling's staged copy).
- What it gets from policy: what a session of the repo gets from the host's policy and files, never from the branch, through the same code: the repo's `include` paths (copied over the checkout from the host repo as a session's include copy is, so a gitignored `vendor/` is there), its `[repo.env]` table as environment variables, its `siblings` (read-only, at the same container paths), its `base` branch as `refs/remotes/origin/<base>` (set to the host branch's commit, which the seed holds, so `git log origin/main..HEAD` works), and its `shm` as `--shm-size` (the session's default, 1 GiB, when unset; Docker's 64 MiB breaks Chromium). An include path or sibling the host refuses (it is missing, or holds credentials) is a run that did not happen, with the reason. The command is a host-authored `bash -c` line, so a repo whose image holds its environment links it in the command itself: `verify = "ln -s /opt/venv .venv && just check"` (see the image extension notes).
- How the branch gets there: once per import (or `emu verify`), and only if a run is needed, the host packs the history of its HEAD and of the policy `base` branch into a temporary directory (`git pack-objects`, hooks off), which every run mounts read-only at `/seed`. For each run the host then runs `git bundle create - refs/agent/<slug>/<branch> ^<HEAD> ^<base>` (hooks and `fsmonitor` off) into the container's stdin: a thin bundle of the branch's own commits, so the bytes sent scale with the branch, not the repo (a commit already in the seed, such as a base commit, is sent none). The container makes a fresh repository at `/work/repo` with `/seed/objects` as an alternate object store, fetches the bundle into it, checks out exactly the imported commit under the branch's name, and runs the command there with `bash -c`. `git log` works through the seed's history; there is no remote. The command can read the history of the host's HEAD and base branch, and the commits of its own branch, and no other imported branch. Nothing from the repo runs on the host.
- What it reports: the import summary, `emu review` and `emu review --json` show the exit status, the duration, whether it timed out, and the last 8 KiB of its output (the text reports show its last 20 lines), sanitized like other agent text. A non-zero exit, a timeout or a run that could not start flags the branch (`VERIFY FAILED`, `VERIFY TIMED OUT`, `VERIFY COULD NOT START`); it never blocks the import and never changes which refs are written. See the next item for the classes.
- Classes: `passed`, `failed`, `timed_out` and `could_not_start`. Whether the command started is reported by emu's own script, not by anything the command prints or returns: `VerifyScript` moves the container's stdout to its stderr (everything printed arrives as output), keeps the original stdout as a status descriptor, writes one line to it after emu's own steps (receive the bundle, fetch it, check out the commit, extract the include copy) have all succeeded, and closes it before the `exec`, so the command cannot hold it. A run whose container ended without that line is `could_not_start`: docker did not start the container (its own exit 125, a failed `docker run` client), or a step of emu's failed (a bundle that cannot be checked out, git's 128). The command's output and exit status cannot change that class; a command that started and exits 125, 126, 127 or 128 is `failed`. A `could_not_start` run flags the branch as a failure does, says so ("the command never ran, so this is not a test failure") and shows the output of the steps (git's message, docker's); `emu import` runs it again next time instead of keeping it, and no base is run beside it. A command that exits 126 or 127 is `failed`, with the hint that the status usually means a missing program or one that cannot execute, but that any command can exit with it, and that `emu verify` runs it again to check. No class removes a flag. The raw output and exit status are stored as they were, `-1` for a client that never ran.
- When it runs: a result is stored per commit, with the commit's tree, in `$EMU_STATE/verify/<slug>.json` (default `~/.local/state/emu/verify/`). Importing a branch whose tip already has a result for the same command reuses it ("kept from an earlier import"), and so does a tip with the tree of a commit that has one, such as the same change signed again or committed after `emu land --apply` ("kept from an earlier import of a commit with the same tree"; `emu review` shows it as run `on <commit12> (same tree)`, and `--json` names that commit in the verify object's `from`), since the command sees only the checked-out tree; a moved branch, an earlier "not run" or "could not start", or a changed run key runs again. The key is the `verify` value, the `image` key and the policy inputs above (`include`, `[repo.env]`, `siblings`, `base`, `shm`) as the policy states them; the contents of an included path or sibling are not part of it. Rebuilding the image does not. The file is rewritten at each import to hold only the current branch tips. `emu review` shows a result only for the commit the branch points at, or one with its tree, and the current run key; otherwise it says there is none. The base commit's results (below) are kept under the same key.
- Without an import: `emu verify [--json] [--task NAME] [--branch NAME] [repo]` runs the same command through the same code path (the same `VerifyJob`, so the same `docker run` argv: image, caps, no network, writable copy, 2048 processes, 30 minutes) against the commit HEAD points at, or with `--branch` the imported branch `refs/agent/<slug>/NAME`; with `--task NAME` (which needs `--branch`) the branch imported from that task's workspace, `refs/agent/<task slug>/NAME`, with the result stored under the task's slug, so `emu task result` and `emu review --task` show it. Uncommitted changes are not in it. It prints the result with all the kept output and exits 1 when the result flags the commit (the command failed or timed out, or the run could not start), whatever the command's own status was: that status is in the output (`exit N`) and in `--json`. With `--json` it prints one document instead (see [Exit codes](#exit-codes)). The result goes to the same `$EMU_STATE/verify/<slug>.json`, marked `"manual": true` (`emu review --json` shows `manual`; the text says `manual run`); it replaces the earlier result for that commit and leaves the other results, and an import never reuses it. With no `verify` key, Docker not running or the image extension not built it stops with `error:` and `try:` lines; on the macOS VM route it prints `verify not run` with the reason and exits non-zero.
- The base commit: next to each result that ran, emu shows the same command's result on the branch's base, so a failure that was already there is not mistaken for a regression: `base 3a06cefbe3dc: exit 1 too (3.2s; information only, the branch stays flagged)`. This is information only unless the repo sets `verify_report` (see [Comparing with the base's report](#comparing-with-the-bases-report)): without it a branch that fails or times out stays flagged whatever the base did, and a base that fails never turns a failing branch into "not new". The base of an imported branch (at import, in `emu review` and with `emu verify --branch`) is its merge base with the host's HEAD when the result was produced. The base of `emu verify` on HEAD is HEAD's merge base with the repo's policy `base` branch (a host branch), or, with no `base` key, with `origin/HEAD`; with neither, or when HEAD is already in that branch, the base is "not run" with the reason. A branch with no common history with HEAD has none either. The base runs the same job as the branch (same image, caps, no network), fetched through the branch's ref, so its history is the same. It runs once per base commit, command and image: the result is cached in `$EMU_STATE/verify/base/<slug>.json` (the latest 64 runs) and reused by later imports, `emu verify` and other branches on the same base; a changed `verify` command or `image` key runs it again, a rebuilt image does not. A base that did not run is not cached. The text reports show the base's exit status and duration; `emu review --json` carries its output too (`verify.base`).
- When it does not run, the report says so and why, and import never says it is running it: no `verify` key, Docker not running or the image not built (`emu build refresh`, `emu build NAME`), or a workspace on the macOS VM route. The import asks the backend it exported from, and the VM driver reports the command as not run.
- Comparing with the base's failures (D-148): see [Comparing with the base's report](#comparing-with-the-bases-report), the only way a verify flag goes away.
- Limits: the container has no network and a fresh HOME with nothing of the session's, so dependencies must be in the image (an image extension) or vendored. The command runs agent-written files: a branch can change the scripts it calls, and the import lists such changes under `REVIEW BEFORE BUILDING`. A docker failure to start the container (exit 125) shows as `could not start` with the client's message in the output. The integration test `TestContainerVerifyFlagsWithoutNetwork` (`go test -tags integration ./internal/driver/docker`) covers the network-less run and the flag.
- In the session (D-145): when the repo sets `verify`, the session has `$EMU_CONTEXT/emu-verify` (`/emu-context/emu-verify`, or `/private/var/emu-context/emu-verify` on the macOS VM route), read-only and executable. Run it inside the repo's work tree. It takes no arguments and runs the command written beside it, never one named in the environment or the repo. It fetches HEAD into a clean clone beside the repo (`.emu-verify-repo` on the work volume, not `/tmp`), adds the policy `base` as `origin/<base>`, copies the `include` paths from the working copy, and runs the command with `bash -c`, an empty scratch HOME and `EMU_VERIFY=1`, under the session's own caps. It removes the clone and the HOME when it ends, and allows one run at a time (a lock names the holder). Uncommitted changes are not in it. Unlike import's run, the session's network stays reachable, the include paths are the session's copies, and nothing is stored or reviewed. Its status is the command's: 125 means it could not start the command (no verify command, not in a repo, another run holds the lock, a clone step failed), and 2 is a usage error. In-session checks are feedback; `emu import`'s run is the gate.

### Comparing with the base's report

A repo whose base already fails some tests (missing tools, an environment the image lacks) can set `verify_report` (D-148) next to `verify`:

```toml
[repo."/abs/path/to/repo"]
verify = "just test"
verify_report = "junit:build/junit.xml"
```

- The key is `FORMAT:PATH`: the test report the command writes, PATH relative to the checkout's root (`/work/repo`), a file inside the checkout (no `..`, not absolute). `junit` is the only format. Only this configured format is parsed, never anything else the command prints.
- Getting the file out: the container's stdout is the status channel (see Classes above). With a report named, `VerifyScript` runs the command as a child with the channel closed instead of `exec`ing it, and after it exits writes a marker line and the first 4 MiB + 1 byte of the file, when it is a regular file (not a symlink), to the channel. Nothing the command prints can stand in for a file it did not write; the file itself is the command's own content. A report over 4 MiB, over 20000 tests, with a test name over 512 bytes, or that is not valid JUnit XML is refused, never partly read. The exit status is the command's.
- What it shows: for a run that finished, with the base's run (cached beside the base result in `$EMU_STATE/verify/base/`; `verify_report` is part of the run key) the import summary, `emu review` and `emu verify` list the failures that are new, fixed and unchanged, and the base's failing tests that disappeared (not in the branch's report, or skipped there). Each list shows its first 20 names; `--json` carries all of them under `verify.baseline` (`format`, `compared`, `reason`, `regressed`, `new`, `fixed`, `unchanged`, `disappeared`, `branch_tests`, `base_tests`, `untrusted`) while `verify.state` stays the command's own class (`failed`, `passed`, ...).
- What it decides: a failing branch whose comparison was made and shows no new failure and no disappeared failing test is not flagged (`failed with exit 1, not flagged`); it is the only way a verify flag goes away, and `emu verify` then exits 0. A branch that exited 0 is flagged (`VERIFY FLAGGED`) when the comparison shows a new failure or a failing test of the base gone: deleting or skipping a failing test does not read as no new failures. A renamed failing test reads as one new failure and one disappeared test, so it flags.
- When there is no comparison: both exit statuses are shown, and a failing branch stays flagged. That is the case without `verify_report`, and with one when either report is missing, over the limits, malformed or lists no tests, when the command exited non-zero but its report lists no failing test, and when the base did not run, could not start or timed out. The line says why (`baseline: no comparison with the base: ...`). A run that timed out or could not start is flagged whatever its report says.
- The names are the session's text: sanitized to one line each, and in the text reports, when stdout is not a terminal, between `BEGIN/END SESSION-AUTHORED VERIFY REPORT` lines, marked untrusted; `"untrusted": true` in `--json`.
- Limits: the report is written by the command, which runs the branch's files, so a branch can write a report that lists only the base's failures; the comparison is as honest as the test code (D-056). Test identity is class and name. A flag removed here is still the owner's to read: `emu review` shows the lists, and the import still lists changes to scripts for review. The in-session `emu-verify` does not compare.

### Import pre-check in the session

`emu-precheck` (D-143, D-144) applies emu import's own rules to the session's commits: it reports the commits and paths `emu import` would block or flag, with the reason for each, so the agent can fix them before import.

- Build and install: `just build` builds `bin/emu-precheck-linux-arm64`, `bin/emu-precheck-linux-amd64` and `bin/emu-precheck-darwin-arm64`, static binaries each bound to the SHA-256 of `bin/emu`; `just install` copies them beside `emu`. emu picks the helper for the session's platform and mounts it only when it was built for this emu. A missing or mismatched helper leaves the session without the pre-check.
- Where it is: read-only, outside the workspace and HOME, a bind mount at `/emu-precheck` on the container route, and root-owned `/private/var/emu-precheck` in the macOS VM guest. Its `policy.json` holds the host repo's HEAD at session start and the repo's `accept_risky_paths` and `block_paths`; nothing else of the policy reaches the session.
- Usage: with no argument it checks the session's commits against the host's HEAD at session start; `--base REV` changes that base, and `--staged` checks the commit being made. `path PATH` answers for one path and lists the accepted paths. Exit 1 means `emu import` would refuse; other failures are reported and block nothing.
- At commit time it runs only when the repo sets `commit_hook`; see [Commit hooks in the session](#commit-hooks-in-the-session).
- What it is not: a gate. It reads the commits as they are, so a later commit that reverts a change does not clear a block, and the agent can ignore its output.

### Commit hooks in the session

A repo's `commit_hook` and `commit_msg_hook` policy keys (D-133) give the agent the owner's fast checks on every commit it makes in the session, typically format and lint, not the full suite:

```toml
[repo."/abs/path/to/repo"]
commit_hook = "just lint"
commit_msg_hook = 'check-msg "$1"'
```

- What runs: `commit_hook` from git's `pre-commit` hook, `commit_msg_hook` from `commit-msg` with the message file as `$1`, each with `bash -c` in the session, in its image and workspace (the work tree's top directory), on both routes. A non-zero exit refuses the commit; the command's output and a line from emu naming the key and its exit status show where `git commit` ran. There is no `pre-push` key: a session never pushes.
- How emu installs them: the hook is emu's own script (`wsscript.CommitHookScript`) under git's name, beside the key's command, in a directory outside the workspace and HOME that the session cannot write: a read-only bind mount at `/emu-hooks` on the container route, root-owned `/private/var/emu-hooks` on the macOS VM route. The session's environment points `core.hooksPath` at it through `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`, which git applies after every config file, so editing the clone's `.git/config`, `.git/hooks` or the repo does not change the hook. While a key is set the repo's own hooks do not run in the session (a clone has none in `.git/hooks`). A policy `env` table cannot set any `GIT_CONFIG_*` name (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_SYSTEM`, `GIT_CONFIG_NOSYSTEM`): the policy is refused with an error naming the key (D-155).
- What it is not: a gate. `git commit --no-verify` skips both hooks, and the agent can unset the variables. emu keeps no record of a passing run: the hook runs where the agent could forge one. `emu import`'s checks, `verify` and the owner's review decide.
- The import pre-check (D-143): with a session that has `EMU_PRECHECK`, the pre-commit hook runs `$EMU_PRECHECK --staged` before the owner's command. Status 1 refuses the commit, because `emu import` would refuse it. Another failure is reported and holds nothing up. The owner's command runs either way.

### Landing a commit

`emu land` (D-149, D-150, D-157; [design-host-tasks.md](design-host-tasks.md) section 5.6)
brings an imported commit, or an ordered series of them, into the checked-out branch after the owner confirms it in a
window of emu's own:

```sh
emu land --branch feat ~/src/app                    # merge the tip of refs/agent/<slug>/feat, hooks off
emu land --branch feat --apply ~/src/app            # stage its changes instead; you commit (and sign) them
emu land --task fix-login --branch feat ~/src/app   # a task's branch, refs/agent/<task workspace>/feat
emu land --task a --branch a --task b --branch b ~/src/app  # a series: a, then b, behind one confirmation
emu land --abort ~/src/app                          # undo a landing that was killed
```

- **The confirmation:** emu runs `emu-confirm`, installed beside emu by `just install` (built from `vm/` and signed
  ad hoc by `just build`), with a JSON document on its stdin. The window shows the repo, the branch the commit lands
  into, the mode, the full commit, the commits it brings, the diff stat of the landing (from HEAD to the tree the
  landing leaves) and every list of the import report: hooks and agent config, accepted by host policy (so an accepted
  `AGENTS.md` is listed by path), review before building, hidden or bidi characters, large files, the secret scan and
  the verify state, `NOT RUN` when it did not run. It says whether `emu review --branch` showed this commit's diff at
  a terminal; the window itself shows the diff stat, not the diff. Everything the session wrote is shown escaped under
  a heading that marks it untrusted, and none of it is used in the window's own words or in the authentication
  prompt. The Confirm button asks LocalAuthentication for Touch ID, or the login password when Touch ID is
  unavailable or the owner picks the password. Cancel, closing the window, or no answer within 15 minutes lands
  nothing.
- **A series:** give `--branch` more than once; each `--task NAME` names the task of the `--branch` after it (with a
  single `--branch` it may also come after it). The one window lists the commits in order with their tasks, then
  shows each one as above (its commits, its diff stat from the tree the ones before it leave, every flag list, the
  secret scan and verify, so a flag on one commit is shown at that commit) and the combined diff stat. emu works
  every merge out before the window opens, each on the ones before it, and refuses the series when one conflicts,
  changes nothing or adds a path the work tree holds. The confirmation covers exactly the commits it showed, in that
  order: an answer naming any other list lands nothing. The commits then land one at a time, each with every check
  below made again for it; the first one refused or failed stops the series, the ones before it stay landed and
  recorded, the ones after it are not attempted, and emu prints which, with the `emu land` that lands the rest
  behind a new confirmation. A series merges; `--apply` takes a single `--branch`. The control surface asks for one
  branch per `task_land_request`; the owner can join the `emu land` commands it returns into one series.
- **Nothing skips it:** `emu land` takes no `--yes` or `--force`, does not ask at a terminal and reads no environment
  variable for it; `--no-input` does not skip the window. A missing helper refuses: `error: emu-confirm beside emu:
  ...`. The confirmation is the review a landing needs, so a tip `emu review --branch` never showed may land.
- **Refusals:** nothing changes when the branch is already in the checked-out branch, HEAD is not on a branch, the
  host tree has a staged or unstaged change or a merge, rebase, cherry-pick or revert in progress, the work tree
  already holds a file (untracked or ignored) at a path the landing adds, the commit conflicts with the branch
  (`git merge-tree`, which writes nothing; a file one of your merge drivers would merge counts as a conflict), or the
  repo or the task's workspace is quarantined. After the window closes emu checks again, under the lock, that the
  imported tip is still the commit the window showed (`error: feat moved to <sha12> after the confirmation, which
  showed <sha12>; nothing landed`), that the checked-out branch has not moved, and that the tree is still clean.
- **Merge and apply:** merge runs `git merge --no-edit --no-verify <commit>` with `core.hooksPath=/dev/null` and
  `core.fsmonitor=false`; it fast-forwards or makes a merge commit as the repo's git configuration says, and signs it
  if that configuration signs commits. `--apply` runs `git read-tree -m -u HEAD <tree>`: HEAD stays, and the index and
  work tree hold the result, staged. Either way the result's tree is checked against the one worked out before the
  window opened.
- **Filters and merge drivers:** the landed `.gitattributes` is the session's and picks which of your filters and merge
  drivers git runs on the landed files, git-lfs's smudge included (which fetches from the URL the landed `.lfsconfig`
  names). So every git command of a landing that merges, writes or hashes files (`merge`, `merge-tree`,
  `read-tree -u`, and the `checkout-index` of `--abort`) runs with each filter and merge driver your git config
  defines in any scope turned off: `filter.<name>.smudge=`, `.clean=`, `.process=` and `.required=false`, and
  `merge.<name>.driver=false`, which makes a file that driver would merge a conflict. Each landed file is written as
  committed, a git-lfs file as its pointer (`git lfs checkout` fetches its content), and after the merge or apply
  emu hashes every landed regular file as `git add` would with those drivers off and refuses, putting the landing
  back, unless each is its blob. A driver whose name holds `=` cannot be named by `git -c`, so `emu land`, `emu
  import` and `emu review --branch` refuse while one is defined. The merge command `emu import` and `emu review
  --branch` print carries the same settings. The status checks around a landing (the clean-tree check before it, the
  completeness check of a rerun and the final check of an undo) keep your filters on: they read the landed files
  through your `clean` filters, as your next `git status` does, and turning them off would show git-lfs files as
  modified.
- **Record:** the landing is a `land` task action in the session record (D-138), with the branch, the commit, the mode
  (`merge` or `apply`) and `confirmed` (`touch_id` or `password`); `emu log` shows it, for example `land via terminal
  branch feat 0123456789ab apply confirmed touch_id` for the repo's own branch, which has no task name. Each commit
  of a series has its own line, whose `series` field lists every commit the confirmation covered, in order (`emu
  log` adds `series <sha12>,<sha12>,...`), so the record shows what one confirmation covered and which of it landed.
- **Journal and recovery:** before it changes anything `emu land` writes `$EMU_STATE/land/<hash>.json` (one per work
  tree): the branch and its commit before, the commit, the resulting tree, the mode, and every path the landing
  changes. It is removed once the landing is recorded. If `emu land` is killed, `emu land --abort` moves the branch
  back (only from the landing's own merge or fast-forward), forgets a merge in progress, resets the index and writes
  each of those paths back from the old commit, removing the ones the landing added and the directories only they
  needed; it never follows a symlink and leaves every other file alone. It never throws away a later commit: when the
  landing is in the branch and you have committed on top of it, `--abort` refuses, and a rerun of `emu land` (any
  `--branch`) records the landing and removes the journal instead. A rerun records a landing that had completed, in
  place or built on (a merge whose commit is in the branch; an `--apply` whose staged result was checked, once the
  branch has gained commits), or undoes one that had not and then lands again behind a new confirmation. When the
  branch is neither where the landing began nor where it ended (you committed before the merge ran, reset to before
  it, or switched branch), nothing can be put back: a rerun refuses and names `emu land --abort`, which drops the
  journal after printing what it drops and changes no ref, index or file. A journal file that holds no landing (empty,
  as a power loss can leave one; not JSON; or with a ref that is not a branch, an id that is not 40 or 64 hex digits
  or a path outside the work tree) is removed with a note by `emu land` and `--abort` alike, and `emu land` goes
  ahead. In a series the journal is the commit being landed: `--abort` and a rerun deal with that commit alone, and
  say which commits of the series landed and which need a new `emu land`.
- **Lock:** while it works out the landing and while it does it, `emu land` holds the lock every import into the repo's
  git directory takes, without waiting: `error: an import or a landing into <repo> is running; run emu land again
  once it has finished`. The lock is not held while the window waits for the owner.
- **Not done:** emu never pushes; `git push` stays the owner's, so the repo's pre-push gate runs on the host. A host agent
  with a shell can still run `git merge` itself or replace the helper, so the confirmation binds only an agent
  confined by the lock-down profile ([above](#the-host-tools-lock-down-profile), D-123, D-147).

## Upgrading

The README has the upgrade commands (`git pull && just install && emu doctor`, then `emu build refresh`). This section
lists what else an existing install may have to redo, and what to do about a VM session that was killed.

**Before you upgrade, with the old build still installed.** If a macOS VM session was killed before it exported, its
clone is in `vm_dir/sessions/`. Running `emu import` in that repo boots the clone and exports it into the store. A clone
made by an older build has no `Started` record, so the new build treats it as one that never started. It deletes the
clone, with a note, on the next `emu run`, `emu rm`, `emu reap` or `--fresh`.

**What to redo after some upgrades:**

- **Container image.** A change to what `image/` contains changes the image's digest, so the first session after the
  upgrade is refused until `emu build refresh` has pulled or built the new image.
- **macOS VM route, host helper.** `emu vm install` grants four commands (`vm-pf up`, `down`, `check` and
  `neighbours`). Run `sudo emu vm install` again after an upgrade that changes `vm-pf`. `emu vm doctor` says when the
  installed helper or the sudoers rule no longer matches the binary.
- **macOS VM route, golden image.** Run `emu vm golden provision` once. `emu run` refuses a golden without a
  `.session-host-key` marker before booting. Provisioning also loads a pf filter in the guest, which an older golden
  lacks. `provision` says "already holds these inputs" when the installed `emu` binary is older than your checkout: run
  `just install` first.
- **macOS VM route, base image.** A base image that still keeps the admin password typed in Setup Assistant fails `emu
  vm golden provision` and `emu vm doctor`, which name the marker `/etc/emu/admin-password-kept`. Delete `base.bundle`
  in `vm_dir`, run `emu vm golden create IPSW` again and then `emu vm golden provision`. This repeats the manual Setup
  Assistant step ([apple.md](apple.md)).
- **Host-agent profiles.** When the profiles' rules get stricter, run `emu host setup claude|codex|omp REPO` again for
  each repo you set up. `emu host check REPO` reports a profile that differs from the one the new build would write and
  exits non-zero. `emu host run` also rewrites the profile at its next launch.

## Updating pins

Every base image (`image/Dockerfile`, the Squid image in `compose.yaml`) is pinned `tag@sha256:digest`, and the agent
CLIs (`claude-code`, `codex`, `gemini-cli`) by `image/clis/package.json` and `package-lock.json`: exact versions plus
the version and integrity hash of every package they pull in, installed with `npm ci --ignore-scripts` (only
`claude-code`'s own postinstall runs, through `npm rebuild`, to put its native binary in place). Hex and rebar3 are
pinned in `image/Dockerfile` (`HEX_VERSION`, `EMU_REBAR3_VERSION`, `REBAR3_SHA512`). Nothing changes on a rebuild or `up`
until you edit a pin; apt packages and an extension's npm packages (see `image/extensions/README.md`) are the exceptions.

1. `just pins` queries the registries, npm and GitHub (it builds nothing) and lists each pin that is behind: the base
   images, `uv`, the agent CLIs and Bun packages (read from `image/clis/package.json`), Hex and rebar3. **Cooldown:** a
   pin counts as behind only when a release at least 7 days old is newer (`PINS_COOLDOWN_DAYS` changes the window).
   A newer release or image digest inside the window is noted as "under N days old" and is not a reason to bump. It
   exits non-zero when any pin is behind. The Go toolchain and the release binaries listed below are outside it. `just
   audit` scans go.mod and the lockfiles (`image/clis`' among them), then runs
   `osv-scanner scan image` on the built emu image and the Squid image, covering the Debian packages, npm trees and toolchains in the image;
   an image that is not built or pulled is skipped with a note. `just vuln` runs `govulncheck ./...`
   against the Go toolchain pinned by `go.mod`'s `toolchain` line. Both are report-only. Neither covers the release binaries (`just`, `cargo-nextest`,
   `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete`) or an extension's `pins`: bump those by hand, replacing each sha256 with the release
   asset's (its published checksum file, or the GitHub release's asset digest).
2. Take the new digest from `docker buildx imagetools inspect <tag>` (the top-level `Digest:`) or the new version
   from `npm view <package> version`; edit the pin. For an agent CLI, edit `image/clis/package.json`, regenerate the
   lock with `npm install --package-lock-only --ignore-scripts --before=<cutoff>` in `image/clis` (`<cutoff>` is the
   UTC time the cooldown ago, so the packages the CLIs pull in respect it too), and review the lock diff (new
   packages, changed `hasInstallScript`). Then capture the CLIs' requests again with
   `internal/keyproxy/testdata/capture/run.sh` and run `go test ./internal/keyproxy`: a capture the forwarder
   refuses is a filter to review, not a fixture to edit. For rebar3, replace `REBAR3_SHA512` with `shasum -a 512` of
   the release's `rebar3` file. A new Squid, Node, Go, Elixir or uv release series also needs a new tag.
3. Skim the upstream release notes (Squid is the egress boundary), then `emu build refresh` and `emu up`. A bumped image pin makes sessions refuse until `emu build refresh` has run; a changed Squid pin or `squid.conf.in` recreates the proxy on the next `emu run`/`emu up` when no sessions are live (`emu reload` otherwise).
   For the macOS VM route, `agentCLIs` in `internal/driver/vm/golden_tools.go` carries the same versions (a test
   checks them against `image/clis`, and checks that every locked package has an integrity value); run `emu vm golden provision` to publish a golden with them.

After each Docker Desktop update, run `just integration` as well. A Desktop update can change how `--internal`
networks, the isolated gateway mode (`gateway_mode_ipv4=isolated`) or `docker exec` behave, and the session
isolation depends on all three.
