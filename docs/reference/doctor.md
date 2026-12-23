# Checking the host (`emu doctor`)

`emu doctor` reports, per route, which of emu's requirements this host has and the command that fixes each missing
one. It changes nothing and starts no session, VM or build. It exits 1 when a required check is missing; `--json`
prints the checks as a document (see [Exit codes](running.md#exit-codes)).

- **Container route, on a Linux host:** the `docker` CLI, the daemon, `docker buildx` (BuildKit, which
  `docker build` needs), `docker compose` (which starts the proxy), and the image built from this binary's assets
  (`emu build refresh`). The fix names Docker Engine with its `docker-buildx-plugin` and `docker-compose-plugin`
  packages.
- **Linux VM route, on macOS (no Docker):** `emu-vm`, the Linux golden
  (`emu vm golden linux`), and the proxy VM's helper images (`emu-goproxy`, `emu-keyproxy`, `emu-mcpgw`), all
  required. A helper image is missing when `image.pin` pins none for this binary's sources and `emu build` has not
  built one into the image cache; the fix is `emu build base`, then `emu vm golden linux`. The proxy VM's state is
  reported only. `emu task start`, `emu task send` and `emu lead` refuse on the same missing helper, naming
  `emu build base`, before any task or session starts. When a Docker engine answers and holds
  this instance's emu volumes (label `emu=1`) the container route of an earlier emu used, one `Docker volumes` line
  (skipped, never missing, so it does not change the exit status) names `emu doctor --legacy` and the
  `docker volume rm` command for them.
- **macOS also:** Xcode and Swift 6 only build emu from source, so absent or too old they are `skipped` with no fix,
  never missing; `emu-vm` beside `emu` and signed; `vm-pf` and its
  sudoers rule against the copy this binary ships (the checks `emu vm doctor` makes first), missing but not required,
  as only macOS VM sessions need them; `srt` for `emu host`;
  the `com.emu.reap` LaunchAgent; and `binary of com.emu.reap`, the program its plist runs, whose `emu version` must
  be this binary's (`just install` replaces it); and `program of loaded com.emu.reap`, shown only when the program
  launchd runs for the loaded agent (`launchctl print`) differs from the `~/.local/bin/emu` that `emu install` puts in
  place, with the fix `just install`. It is quiet when they match. The golden image is left to `emu vm doctor`, which boots a clone.
- **Installed emu behind its source:** a binary built by `just build` or `just install` records the checkout it was
  built in, and the VCS revision it was built from (the commit `emu version` prints). When that checkout still exists
  and its `HEAD` is ahead of that revision, a `source checkout` line in the reaper group reads `emu is <n> commits
  behind <checkout>; run just install there`. It is advice: `skipped`, never `missing`, never required, so it does not
  change the exit status, and `--json` carries it like any check. A release binary, a `go build` or `go install`
  binary, a binary built without a VCS revision, a checkout that is gone or no longer holds the revision, and a
  checkout at the revision all give no line. It counts the checkout's current `HEAD`, whatever branch that is.
- **Linux:** emu installs no scheduler there. doctor looks for a crontab entry or systemd user timer that runs
  `emu reap`. If none exists, it gives a systemd user timer (`OnUnitActiveSec=10s`) and a crontab line to set up.
- **Exit status:** the reaper checks never change it; it is non-zero only when a container route check fails, or with
  `--task` the `task start` check.
- **Credentials:** a `credentials` line reports whether the env file (`$EMU_CONFIG/env`) exists, and its fix names
  what to put in it. It never reads the file or changes the exit status.
- **Agent CLI pins:** an `agent CLI override` line says whether the CLIs are at emu's pins or at an override
  `emu run` matched from the host, and names each override that no longer applies (suspended after an upgrade, or
  caught up by emu's pins). A store it cannot read is `missing`, with `emu pins reset` as the fix. None of these
  lines changes the exit status ([Matching the host's agent CLI versions](cli-match.md)).
- **Tasks (`--task REPO`):** `emu doctor --task REPO` adds a `tasks` group about that repo's tasks. It reads
  the policy and the repo's tracked files and starts nothing.
  - `task start` runs the policy checks of `emu task start` without starting a task. It is ok when a start would run
    the policy `tool`, or, with no usable `tool`, when a start that names a `task_tools` tool would. Otherwise it is
    missing, with the refusal and the `tool` line to add as its fix. It is the group's only required check, so a
    repo whose tasks cannot start makes `emu doctor --task` exit 1.
  - `login TOOL` is missing for each `task_tools` tool with no shared login (`emu login ls`), with the fix `emu login
    add TOOL`. A tool with a login, the repo's default `tool`, and a tool that has no shared login to add give no line.
  - `key claude` is missing, not required, when `task_tools` lists `claude` and the env file holds no
    `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN`: claude has no shared login, and a task's
    HOME is empty, so it cannot log in at a prompt. The fix names the keys to add. A `NAME!=COMMAND` line counts as a
    key and its command is never run. It is skipped when the env file cannot be read.
  - `issues_repo` shows the repo's `issues_repo`, or is missing, not required, when it is unset: `task_start` with
    `issues` is then refused and `emu outbox --file` cannot file a task's drafts. The fix is `issues_repo =
    "OWNER/NAME"` in the repo's table.
  - `memory` appears only when `mem` x `machine_cap` plus the 2 GiB proxy VM exceeds the Linux VM memory cap
    (`linux_vm_mem`, else half the host's memory): that many sessions cannot run at once and the others queue.
    The product is summed in bytes and rounded up to whole GiB, so `mem = "1536m"` counts as 1.5 GiB a session.
    It is missing, not required, and its fix is to lower `mem` or `machine_cap` or raise `linux_vm_mem`.
  - `worker network` names `task_net` and its source, and what that profile reaches (`llm`: the model API only;
    `dev`: GitHub and emu's registry proxy too).
  - One line per language the repo's tracked files show (`go modules`, `npm packages`, `python packages`,
    `rust crates`, `hex packages`, `swift packages`): ok on `dev`, saying how the worker reaches the registry, and
    missing on `llm` with the fix `task_net = "dev"`.
  - `caps` lists `mem`, `cpus`, `timeout`, `min_free` and `machine_cap` with their sources.
  - `verify` shows the repo's `verify` and `verify_timeout`, or is missing when the repo sets no `verify`.
  - `commit hooks` appears only when the host repo has a hook a session won't run: an executable `pre-commit` or
    `commit-msg` (not a `.sample`) in the directory `core.hooksPath` names in any config scope, else in `.git/hooks`,
    whose policy key (`commit_hook`, `commit_msg_hook`) is unset. A session's clone has no hooks, so its commits skip
    them. The line names each hook and the script it runs, which doctor finds from the hook's path, its symlink or
    the repo paths its text names. It never runs a hook. The fix lists the policy lines to add, `commit_msg_hook`
    first, and `include = ["<dir>"]` when the script lies under a directory git does not track (such as a gitignored
    `/.raven/`). The line warns that a hook runs in the session image, with that image's tools: a hook that calls a
    tool the image lacks refuses every commit the worker makes. A commit-msg hook that only rewrites the message is
    the safe first step; `--hooks` tries a `commit_hook` before tasks rely on it. `emu lead` prints this line as a
    note, like the other advice.
  - `proxy` is missing when the running proxy serves an older allowlist than this emu and policy render; its fix is
    `emu reload`. A stale proxy refuses every session start while a session runs. It is skipped when no proxy runs.

  Only `task start` changes the exit status. See [Running tasks for a repo](host-agents.md#running-tasks-for-a-repo).

- **Trying the commit hooks (`--task REPO --hooks`):** after the checks, `emu doctor --task REPO --hooks` tries the
  repo's configured `commit_hook` and `commit_msg_hook` in a shell session of the repo, on its route and with its
  `include` paths, as `emu run shell REPO` would start it. Inside the session it clones the workspace into a scratch
  directory, removes the clone's `origin`, copies the include paths in and stages a one-line file. It then writes a
  message carrying a `Co-Authored-By: Claude <noreply@anthropic.com>` trailer and runs each hook as git would. The
  commit-msg hook runs even when pre-commit refuses. The commit is made only when every hook passes. Per hook it
  prints the exit status, how long it took and the last 20 lines of its output. It also prints the message as
  committed (or as the hooks left it), and whether the workspace's refs, `HEAD` and status are as they were. Nothing
  is imported, the workspace keeps no commit, and the scratch directory is deleted. The hooks run only in the
  session, never on the host. Each hook may run 2 minutes and the whole session 10: a hook still running is stopped
  and reported as such, and the exit is 1 naming the key. A line of hook output that starts with the report's own
  mark is shown with `| ` in front, so a hook cannot forge the report. It exits 1 when a hook refuses the commit, naming the key, and when the policy sets
  neither key, before any session starts. It takes no `--json`.

- **Legacy volumes (`--legacy`):** `emu doctor --legacy` replaces the checks with a report of the old container
  route's workspace volumes (`emu-ws-<repo>-<hash>`). Per volume it prints the repo, the commits its refs hold that the
  host repo lacks (and the local branches among them), and the uncommitted file count. It writes nothing: each volume
  is read by a short container of emu's image with no network and the volume mounted read-only, and the host repo is
  only asked which commits it holds. A volume whose clone git cannot read (`git status`, `for-each-ref` or `rev-list`
  fails, or the scan is cut short) is printed as `not read` with the reason, never as 0 commits and 0 files. The last
  line counts such volumes apart from the ones that hold nothing and does not suggest removing them. It takes no `--json` or `--task`, and exits 0. Once work is saved, or not wanted,
  `docker volume rm NAME` removes a volume.

A `docker compose` run that fails for lack of the plugin says so and names the package to install, instead of
`proxy failed to start`.

Design: D-270, D-402, D-512, D-545, D-546, D-550, D-551 ([DECISIONS.md](../../DECISIONS.md)).
