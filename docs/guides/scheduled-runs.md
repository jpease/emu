# Scheduled runs

`emu schedule` runs `emu run` unattended on a timer. It works on macOS only and refuses elsewhere. Each schedule is
one launchd LaunchAgent, `com.emu.schedule.<name>` in `~/Library/LaunchAgents`, beside the `com.emu.reap` agent
`just install` loads.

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

- **Timer:** `--every DUR` (at least `15m`, so unattended runs do not load a shared or busy machine) or `--at HH:MM`
  (daily, local time). The job does not run when added, and runs as a launchd Background process.
- **Stored command:** `add` stores two command lines in the schedule's record:
  `~/.local/bin/emu --no-input run <RUN_ARGS> <repo>`, then, only if that exits 0,
  `~/.local/bin/emu --no-input import <repo>`.
  - The branches land in `refs/agent/<slug>/*` and are never merged; review stays manual (`emu review`).
  - `add` prints both lines in full and asks first. `--yes` skips the question and is required without a terminal or
    with `--no-input`.
  - The LaunchAgent's `ProgramArguments` are only `~/.local/bin/emu --no-input schedule tick <name>`. That hidden
    command reads the record and starts emu run and emu import with the stored arguments as an argv, so no shell
    parses them. The job gets the `PATH` `add` ran with.
  - `~/.local/bin/emu` is the copy `just install` makes. Schedules and the reaper run the binary of the last
    `just install`, not of the last `just build`.
  - A run that exits nonzero for any reason (a busy repo, a refusal, a tool that failed or was stopped by
    `--timeout` or `--idle-timeout`) imports nothing. `emu import <repo>` brings back what it left.
  - A tick's emu run ends a tool silent for 20 minutes, unless RUN_ARGS or the policy's `idle_timeout` says
    otherwise. claude `-p` without `--output-format stream-json` and gemini `-p -o json` are exempt, since they print
    only at the end (see
    `--idle-timeout` under [Running](../reference/running.md)).
- **RUN_ARGS:** emu run's options and tool, then its own `--` and the tool's arguments. emu run's parser checks them
  at add time.
  - The repo comes from `--repo` (default: the one containing the current directory), never from RUN_ARGS.
  - `--fresh` is refused: unattended it needs `--force`, which discards unimported work.
  - Without `--net` the stored line gets `--net llm`.
  - `--yolo` cannot come from policy. A schedule whose tool must not stop at permission prompts names it in
    RUN_ARGS, where `add` shows it. Without it, `add` warns that the run may wait until `--timeout`.
  - `--accept-risky` is never passed: an import that would need it fails, and the log shows why.

## When a tick skips

- **Busy repo:** the one-session-per-repo rule holds. A tick that finds the repo in use makes `emu run` refuse; the
  job logs `emu run exited 1 (a busy repo is skipped, never queued); nothing imported` and exits with that status.
  The next tick runs as scheduled.
- **Load:** a tick skips when the 1-minute load average (`sysctl vm.loadavg`) is above the core count; `--max-load N`
  replaces that limit for one schedule. Equal is not above. If the load cannot be read the tick logs that and runs.
- **Machine cap:** after the checks above, a tick takes a slot of the machine cap (see [Delegated
  tasks](delegated-tasks.md)) and holds it until its run and import are done. A full cap skips the tick with
  `skipped: the machine cap of 2 is reached (<holders>); nothing run`; nothing waits.
- **Quiet hours:** a tick that starts inside a quiet window skips. The window is the schedule's `--quiet HH:MM-HH:MM`,
  else the global `quiet` key of `policy.toml`; the two are never merged. Either may wrap past midnight. Each tick
  reads the policy, so an edit takes effect without re-adding; a policy file that cannot be parsed makes the tick fail
  (logged, exit 1) rather than risk running in quiet hours.
- **Skips:** a skip runs nothing, logs `skipped: <reason>; nothing run` in the same `emu schedule <name>: ...` format
  (so `emu schedule ls` shows it as the last result) and exits 0. Reasons read `1-minute load average 9.00 is above 4
  cores`, `... above --max-load 2`, or `inside the quiet window 22:00-07:00 (policy)` (`(schedule)`).

## Notifications, logs and pauses

- **Notifications:** `add --notify` shows a macOS notification (`/usr/bin/osascript`) for every tick's result: the
  `refs/agent/...` branches import reported, a failure, or a skip with its reason. The text is an `osascript`
  argument after `--`, read by a fixed AppleScript `on run argv` handler, so neither the shell nor AppleScript parses
  it. Off by default.
- **Log:** stdout and stderr go to `~/Library/Logs/emu-schedule-<name>.log`.
  - Each tick logs timestamped `emu schedule <name>: ...` lines; `emu schedule ls` shows the last one, and reads only
    lines that start with a timestamp.
  - Session output is sanitized, prefixed with `  | ` and capped at 4 MiB per tick. The rest is counted in a
    `[... N bytes of session output dropped ...]` line.
  - A tick that finds the log above 64 MiB moves it to `<log>.1`, replacing an earlier one. The log is otherwise
    never deleted.
- **Refused import:** a tick whose `emu import` exits nonzero (hook or agent-config changes, a secret finding)
  pauses the schedule. The tick records its outcome (kind, exit status, time, the refs it saw) in
  `<state>/schedules/<name>.last.json` (0600); later ticks skip with `skipped: the last import was refused; run emu
  import <repo> or emu schedule resume <name>` and start no session, until a manual `emu import` of that repo
  succeeds or `emu schedule resume NAME` clears the state. A refused import always notifies, with or without
  `--notify`. An `emu import --task` does not clear the pause. An `emu import` told to stop before it wrote anything
  (exit 129, 130 or 143) fails the tick and does not pause.
- **Abnormal endings:** the tick reads how its session ended from the session record (`sessions.jsonl`). Only the
  sessions of the repo's own workspace count; a session of one of its tasks is ignored.
  - An end reason of `signal`, `egress-lost`, `vm-exited` or `idle-timeout` adds one to the `abnormal` count in
    `<state>/schedules/<name>.last.json`. This holds even when the tool traps the stop and `emu run` exits 0
    (nothing is imported then).
  - Any other tick that runs (a clean one, or a failure with another reason such as `deadline`) resets the count to
    0. A skipped tick leaves it.
  - After 3 in a row (fixed) the schedule pauses as for a refused import. Ticks skip with
    `skipped: 3 consecutive sessions ended abnormally (last: <reason>); run emu schedule resume <name>`, `ls` shows
    `paused: ...` (`paused_reason` in `--json`), and the pausing tick notifies with or without `--notify`.
  - Only `emu schedule resume NAME` clears this pause; a manual import does not. Nothing is queued or re-run.
- **Moved and removed refs:** after an import the tick compares `refs/agent/<slug>/*` before and after and logs and
  notifies the created, moved (old and new id in the log) and removed refs. At most three names of each are shown,
  sanitized, then `and N more`, and a notification body is capped at 240 characters.

## Managing schedules

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no schedule added:

```text
$ emu schedule ls
no schedules; 'emu schedule add --help' describes adding one
```

- **Name:** 1 to 32 of `a-z`, `0-9` and `-`, not starting with `-`. `add` refuses a name that has a record or a plist
  (`try: emu schedule rm <name>`).
- **ls:** shows, for each schedule:
  - its timer, repo, stored emu run arguments and `--max-load`;
  - the quiet window in force, with where it comes from (`schedule` or `policy`);
  - `notify: on`;
  - `paused: <reason>` for a paused schedule (`last import refused`, or the abnormal endings above);
  - `stale environment: ...` for the `DOCKER_HOST`, `DOCKER_CONTEXT` or `EMU_*` variables the plist captured that
    no longer match what emu uses now (see Environment below);
  - the last log line.

  `--json` prints an array of
  `{name, repo, every | at, args, created, notify, max_load, quiet, quiet_source, paused, paused_reason, stale_env, log, last}`,
  or `[]` when there are none. `quiet` and `quiet_source` are the window in force now, `""` when none. `stale_env`
  is absent when nothing is stale. `last` is `""` before the first run. The record behind it is
  `~/.local/state/emu/schedules/<name>.json`.
- **resume:** `emu schedule resume NAME` deletes a paused schedule's last outcome so its next tick runs; on a
  schedule that is not paused it changes nothing.
  - A last outcome that cannot be parsed (a truncated file) pauses that schedule: its ticks fail, `ls` shows
    `paused: last outcome unreadable: ...`, and `resume` deletes the file.
- **rm:** `emu schedule rm [--force] NAME` removes a schedule.
  - It first looks for a running session container of the schedule's repo (labelled with its slug). If it finds one
    it names it and asks; `--force` skips the question. Without a terminal or with `--no-input` it refuses unless
    `--force`.
  - It then `launchctl bootout`s the agent, deletes its plist, record and last outcome (the log stays) and stops the
    session.
  - If Docker cannot be asked, it says so and removes the schedule anyway; the session's own deadline and
    `emu reap` still apply.
  - If the agent cannot be unloaded and stays loaded, the files stay too.
  - An unknown name refuses (`try: emu schedule ls`).

## Signals, environment and cleanup

- **Signals:** a tick forwards SIGTERM and SIGHUP (launchd's `bootout`) to the `emu run` it started and waits for it;
  `emu run` stops its container on either, so a stopped tick ends its session. SIGKILL of `emu run` is not covered.
- **Environment:** the schedule's plist carries `PATH` and, if set when `emu schedule add` runs, `DOCKER_HOST`,
  `DOCKER_CONTEXT` and every `EMU_*` variable. So a tick uses the daemon and state of the owner's shell.
  `just install` does the same for the `com.emu.reap` plist.
  - `emu run` warns on stderr when `com.emu.reap` is not loaded (`launchctl print gui/<uid>/com.emu.reap`), or when
    its plist captured a `DOCKER_HOST`, `DOCKER_CONTEXT` or `EMU_*` that no longer matches what emu uses now.
  - At a terminal it warns every time. In an unattended run (a schedule's tick, or `--no-input`) it warns once per
    warning, remembered in `reap-warned` in the state directory until it clears.
  - Staleness compares effective values, not shell text. The Docker endpoint the plist's `DOCKER_HOST` (else its
    `DOCKER_CONTEXT`, else the default context) reaches is compared with the current context's endpoint, as
    `docker context inspect` reads it from Docker's config. The plist's `EMU_*` values are compared with those emu
    resolves now (as `config.LoadConfig` does), and a named `EMU_*` directory must also still exist. A matching
    plist is not stale however the shell is set.
  - `emu schedule ls` names the stale variables (`stale environment: ... no longer match what emu uses now`;
    `stale_env` in `--json`). They reach the jobs only after `emu schedule rm NAME` and `emu schedule add` again,
    or `just install` for the reaper.
- **reap:** `emu reap` cleans up what dead sessions leave behind.
  - With no reachable daemon it exits 0. It logs one line (`emu reap: the Docker daemon (...) is not reachable`)
    when `DOCKER_HOST` or `DOCKER_CONTEXT` is set, and nothing when neither is (no daemon is running).
  - An unattended run (the LaunchAgent's) logs that line once, remembered in `reap-unreachable` in the state
    directory until the daemon answers or the line changes, so `emu-reap.log` does not grow by a line per tick. Any
    error `emu reap` exits with is handled the same way (`reap-error`).
  - It acts only on the containers and networks of its own emu instance: those labelled `emu.instance=` with a hash
    of its `$EMU_STATE`, and those with no such label (made by an emu that did not set it). Another `$EMU_STATE` on
    the same Docker daemon is left alone, and so is a named instance's (`EMU_INSTANCE`, see
    [A second emu instance](../reference/environment.md#a-second-emu-instance-emu_instance)), whose reap sees only its own objects.
  - The LaunchAgent runs it for the default instance only.

  A tick looks only if an emu process may have made something reap acts on:
  - Before such a process creates a helper, session or verify container, a session network or a verify stage, it
    opens `$EMU_STATE/reap/active` and holds a lock on it until it exits. The kernel drops the lock when the process
    is killed.
  - With no such file a tick returns before its first `docker` call and writes no assets.
  - With one, a tick looks and keeps the file while anything is listed. It removes the file once nothing holds the
    lock, every listing is empty and a tick first saw it unheld a minute ago (`$EMU_STATE/reap/quiet`).
  - A tick that holds the lock for a minute ends, so a hung Docker cannot block session starts.
  - A tick also looks once a day whatever the files say, and keeps a file of its own if it finds anything.
    `$EMU_STATE/reap/swept` records when, once Docker answered and every listing succeeded.
  - The macOS VM route has the same gate for `sudo -n vm-pf check`. A tick asks vm-pf only if
    `$EMU_HOST_STATE/vm/pf.loaded` (written by a session before `vm-pf up`, removed after a `down` that worked) or
    vm-pf's own `/var/run/emu-vm-pf.token` exists. `$EMU_HOST_STATE/vm/pf.checked` dates the daily check.
  - Deleting these files by hand makes ticks skip their look until the next daily one.

Design: D-159, D-169; issue #125 ([DECISIONS.md](../../DECISIONS.md)).
