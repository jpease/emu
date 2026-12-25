# Scheduled runs

`emu schedule` runs `emu run` unattended on a timer, on macOS only. Each schedule is one launchd LaunchAgent,
`com.emu.schedule.<name>` in `~/Library/LaunchAgents`.

Contents:

- [Adding a schedule](#adding-a-schedule)
- [When a tick skips](#when-a-tick-skips)
- [Notifications, logs and pauses](#notifications-logs-and-pauses)
- [Managing schedules](#managing-schedules)
- [Signals, environment and cleanup](#signals-environment-and-cleanup)

```sh
emu schedule add deps --every 6h --repo ~/src/app -- --yolo --timeout 1h claude -- -p "Bump the dependencies; run the tests"
emu schedule add audit --at 03:30 -- --net dev --yolo claude -- -p "Audit the error handling; file findings in the outbox"
emu schedule ls [--json]
emu schedule resume deps
emu schedule rm deps
```

## Adding a schedule

- **Timer:** `--every DUR` (at least `15m`) or `--at HH:MM` (daily, local time). The job does not run when added, and
  runs as a launchd Background process.
- **Stored command:** `~/.local/bin/emu --no-input run <RUN_ARGS> <repo>`, then, only if that exits 0,
  `~/.local/bin/emu --no-input import <repo>`.
  - Branches land in `refs/agent/<slug>/*` and are never merged. Review with `emu review`.
  - `add` prints both lines and asks first. `--yes` skips the question and is required without a terminal or with
    `--no-input`.
  - Schedules and the reaper run the binary of the last `just install`. A later `just build` has no effect on them.
  - A nonzero run (busy repo, refusal, failed tool, `--timeout`, `--idle-timeout`) imports nothing.
    `emu import <repo>` brings back what it left.
  - A tick ends a tool silent for 20 minutes unless RUN_ARGS or policy `idle_timeout` says otherwise. claude `-p`
    without `--output-format stream-json` and gemini `-p -o json` are exempt, since they print only at the end (see
    `--idle-timeout` under [Running](../reference/running.md)).
  - The LaunchAgent runs only `emu --no-input schedule tick <name>`, which starts emu with the stored arguments as an
    argv, so no shell parses them. The job gets the `PATH` `add` ran with.
- **RUN_ARGS:** `emu run`'s options and tool, then `--` and the tool's arguments, checked at add time.
  - The repo comes from `--repo` (default: the one containing the current directory), never from RUN_ARGS.
  - `--fresh` is refused: unattended it needs `--force`, which discards unimported work.
  - Without `--net` the stored line gets `--net llm`.
  - `--yolo` cannot come from policy. Name it in RUN_ARGS for a tool that must not stop at permission prompts;
    without it, `add` warns that the run may wait until `--timeout`.
  - `--accept-risky` is never passed: an import that would need it fails, and the log shows why.

## When a tick skips

- **Busy repo:** one session per repo. The tick logs `emu run exited 1 (a busy repo is skipped, never queued); nothing
  imported` and exits with that status.
- **Load:** skips when the 1-minute load average (`sysctl vm.loadavg`) is above the core count, or above `--max-load N`.
  Equal is not above. If the load cannot be read, the tick logs that and runs.
- **Machine cap:** after those checks, a tick holds a slot of the [machine
  cap](../reference/delegated-tasks.md#machine-cap-disk-and-cleanup) until run and import are done. A full cap skips
  with `skipped: the machine cap of 2 is reached (<holders>); nothing run`; nothing waits.
- **Quiet hours:** a tick starting inside a quiet window skips. The window is `--quiet HH:MM-HH:MM`, else the global
  `quiet` key of `policy.toml` (never merged), and may wrap past midnight. Each tick reads the policy, so an edit takes
  effect without re-adding. An unparsable policy fails the tick (logged, exit 1).
- **Skips:** a skip runs nothing, exits 0 and logs `skipped: <reason>; nothing run`, which `emu schedule ls` shows as
  the last result. Reasons read `1-minute load average 9.00 is above 4 cores`, `... above --max-load 2`, or
  `inside the quiet window 22:00-07:00 (policy)` (`(schedule)`).

## Notifications, logs and pauses

- **Notifications:** `add --notify` (off by default) shows a macOS notification for every tick's result: imported
  branches, a failure, or a skip with its reason. The text is passed to `osascript` as an argument, so neither the shell
  nor AppleScript parses it.
- **Log:** `~/Library/Logs/emu-schedule-<name>.log` (stdout and stderr).
  - Each tick logs timestamped `emu schedule <name>: ...` lines. `emu schedule ls` shows the last timestamped one.
  - Session output is sanitized, prefixed with `  | ` and capped at 4 MiB per tick, with the rest counted in
    `[... N bytes of session output dropped ...]`.
  - A log above 64 MiB is moved to `<log>.1`, replacing an earlier one. It is otherwise never deleted.
- **Refused import:** a nonzero `emu import` (hook or agent-config changes, a secret finding) pauses the schedule and
  always notifies.
  - Later ticks skip with `skipped: the last import was refused; run emu import <repo> or emu schedule resume <name>`.
  - A successful manual `emu import` of the repo or `emu schedule resume NAME` clears it. `emu import --task` does not.
  - The outcome (kind, exit status, time, refs seen) is in `<state>/schedules/<name>.last.json` (0600).
  - An `emu import` told to stop before it wrote anything (exit 129, 130 or 143) fails the tick and does not pause.
- **Abnormal endings:** the tick reads its session's end from `sessions.jsonl` (the repo's own workspace; tasks are excluded).
  - `signal`, `egress-lost`, `vm-exited` or `idle-timeout` adds one to the `abnormal` count in that file, even when the
    tool traps the stop and `emu run` exits 0 (nothing is imported then).
  - Any other tick that runs resets the count. A skipped tick leaves it.
  - After 3 in a row (fixed) the schedule pauses: ticks skip with
    `skipped: 3 consecutive sessions ended abnormally (last: <reason>); run emu schedule resume <name>`, `ls` shows
    `paused: ...` (`paused_reason` in `--json`) and the pausing tick always notifies.
  - Only `emu schedule resume NAME` clears it. Nothing is queued or re-run.
- **Moved and removed refs:** after an import the tick logs and notifies created, moved (old and new id in the log) and
  removed `refs/agent/<slug>/*` refs: at most three names of each, sanitized, then `and N more`. A notification body is
  capped at 240 characters.

## Managing schedules

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no schedule added:

```text
$ emu schedule ls
no schedules; 'emu schedule add --help' describes adding one
```

- **Name:** 1 to 32 of `a-z`, `0-9` and `-` that does not start with `-`. `add` refuses a name that has a record or plist
  (`try: emu schedule rm <name>`).
- **ls:** shows per schedule:
  - timer, repo, stored run arguments, `--max-load`;
  - the quiet window in force and its source (`schedule` or `policy`);
  - `notify: on`;
  - `paused: <reason>` (`last import refused`, or the abnormal endings above);
  - `stale environment: ...` ([Environment](#signals-environment-and-cleanup));
  - the last log line.

  `--json` prints an array of
  `{name, repo, every | at, args, created, notify, max_load, quiet, quiet_source, paused, paused_reason, stale_env, log, last}`,
  or `[]`. `quiet` and `quiet_source` are `""` when no window is in force, `stale_env` is absent when nothing is stale
  and `last` is `""` before the first run. The record is `~/.local/state/emu/schedules/<name>.json`.
- **resume:** `emu schedule resume NAME` deletes a paused schedule's last outcome so its next tick runs. Otherwise it
  changes nothing. An unparsable outcome file pauses the schedule (ticks fail, `ls` shows
  `paused: last outcome unreadable: ...`), and `resume` deletes it.
- **rm:** `emu schedule rm [--force] NAME`.
  - If an `emu` process holds the repo's workspace (session or import), it names the pid and asks. `--force` skips the
    question. Without a terminal or with `--no-input` it refuses unless `--force`.
  - It `launchctl bootout`s the agent, deletes plist, record and last outcome (the log stays) and stops that process.
  - If it cannot check for a running session, it says so and removes anyway. If it cannot stop the process, the error
    gives the `kill` command. If the agent stays loaded, the files stay too.
  - An unknown name refuses (`try: emu schedule ls`).

## Signals, environment and cleanup

- **Signals:** a tick forwards SIGTERM and SIGHUP (launchd's `bootout`) to its `emu run`, which ends its session on
  either. SIGKILL of `emu run` is not covered.
- **Environment:** the plist carries `PATH` and, if set at `emu schedule add`, `DOCKER_HOST`, `DOCKER_CONTEXT` and every
  `EMU_*` variable, so a tick uses your shell's daemon and state. `just install` does the same for `com.emu.reap`.
  - `emu run` warns on stderr when `com.emu.reap` is not loaded or its captured `DOCKER_HOST`, `DOCKER_CONTEXT` or
    `EMU_*` no longer match what emu uses now: every time at a terminal, once per warning in unattended runs
    (`reap-warned` in the state directory, until it clears).
  - `emu schedule ls` names stale variables (`stale environment: ... no longer match what emu uses now`; `stale_env` in
    `--json`). Fix with `emu schedule rm NAME` and `add` again, or `just install` for the reaper.
  - Staleness compares effective values: the Docker endpoint the plist reaches against the current context's, and its
    `EMU_*` values against those emu resolves now (a named `EMU_*` directory must still exist).
- **reap:** `emu reap` cleans up what dead sessions leave behind
  ([Session watchers](../reference/environment.md#session-watchers) lists what, and for which instance).
  - With no reachable daemon it exits 0, logging `emu reap: the Docker daemon (...) is not reachable` only when
    `DOCKER_HOST` or `DOCKER_CONTEXT` is set.
  - The LaunchAgent logs that line, and any error it exits with, once until it clears or changes (`reap-unreachable`,
    `reap-error` in the state directory).
  - The LaunchAgent serves the default instance only.

  A reap tick looks only if an emu process may have made something it acts on:
  - Before creating a helper, session or verify container, session network or verify stage, a process opens
    `$EMU_STATE/reap/active` and holds a lock on it until it exits. The kernel drops the lock when the process is killed.
  - With no such file a tick returns before its first `docker` call and writes no assets.
  - With one, it keeps the file while anything is listed, and removes it once nothing holds the lock, every listing is
    empty and a tick first saw it unheld a minute ago (`$EMU_STATE/reap/quiet`).
  - A tick holding the lock for a minute ends, so a hung Docker cannot block session starts.
  - A tick also looks once a day regardless, and keeps a file of its own if it finds anything.
    `$EMU_STATE/reap/swept` records when, once Docker answered and every listing succeeded.
  - `sudo -n vm-pf check` is gated likewise: only if `$EMU_HOST_STATE/vm/pf.loaded` or `/var/run/emu-vm-pf.token`
    exists, plus daily (`$EMU_HOST_STATE/vm/pf.checked`).
  - Deleting these files by hand makes ticks skip their look until the next daily one.
