# Checking the host (`emu doctor`)

`emu doctor` reports, per route, which of emu's requirements this host has and the command that fixes each missing
one. It changes nothing and starts no session, VM or build. It exits 1 when a required check is missing; `--json`
prints the checks as a document (see [Exit codes](running.md#exit-codes)).

- **Container route, on a Linux host:** the `docker` CLI, the daemon, `docker buildx` (BuildKit, which
  `docker build` needs), `docker compose` (which starts the proxy), and the image built from this binary's assets
  (`emu build refresh`). The fix names Docker Engine with its `docker-buildx-plugin` and `docker-compose-plugin`
  packages.
- **Linux VM route, on macOS (no Docker):** `emu-vm`, `vm-pf` and its sudoers rule, the Linux golden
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
  sudoers rule against the copy this binary ships (the checks `emu vm doctor` makes first); `srt` for `emu host`;
  the `com.emu.reap` LaunchAgent; and `binary of com.emu.reap`, the program its plist runs, whose `emu version` must
  be this binary's (`just install` replaces it); and `program of loaded com.emu.reap`, shown only when the program
  launchd runs for the loaded agent (`launchctl print`) differs from the `~/.local/bin/emu` that `emu install` puts in
  place, with the fix `just install`. It is quiet when they match. The golden image is left to `emu vm doctor`, which boots a clone.
- **Linux:** emu installs no scheduler there. doctor looks for a crontab entry or systemd user timer that runs
  `emu reap`. If none exists, it gives a systemd user timer (`OnUnitActiveSec=10s`) and a crontab line to set up.
- **Exit status:** the reaper checks never change it; it is non-zero only when a container route check fails, or with
  `--task` the `task start` check.
- **Credentials:** a `credentials` line reports whether the env file (`$EMU_CONFIG/env`) exists, and its fix names
  what to put in it. It never reads the file or changes the exit status.
- **Tasks (`--task REPO`):** `emu doctor --task REPO` adds a `tasks` group about that repo's tasks. It reads
  the policy and the repo's tracked files and starts nothing.
  - `task start` runs the policy checks of `emu task start` without starting a task. It is ok when a start would run
    the policy `tool`, or, with no usable `tool`, when a start that names a `task_tools` tool would. Otherwise it is
    missing, with the refusal and the `tool` line to add as its fix. It is the group's only required check, so a
    repo whose tasks cannot start makes `emu doctor --task` exit 1.
  - `login TOOL` is missing for each `task_tools` tool with no shared login (`emu login ls`), with the fix `emu login
    add TOOL`. A tool with a login, the repo's default `tool`, and a tool that has no shared login to add give no line.
  - `memory` appears only when `mem` x `machine_cap` plus the 2 GiB proxy VM exceeds the Linux VM memory cap
    (`linux_vm_mem`, else half the host's memory, D-402): that many sessions cannot run at once and the others queue.
    It is missing, not required, and its fix is to lower `mem` or `machine_cap` or raise `linux_vm_mem`.
  - `worker network` names `task_net` and its source, and what that profile reaches.
  - One line per language the repo's tracked files show (`go modules`, `npm packages`, `python packages`,
    `rust crates`, `hex packages`, `swift packages`): ok on `dev`, saying how the worker reaches the registry, and
    missing on `llm` with the fix `task_net = "dev"`.
  - `caps` lists `mem`, `cpus`, `timeout`, `min_free` and `machine_cap` with their sources.
  - `verify` shows the repo's `verify` and `verify_timeout`, or is missing when the repo sets no `verify`.
  - `proxy` is missing when the running proxy serves an older allowlist than this emu and policy render; its fix is
    `emu reload`. It is skipped when no proxy runs.

  Only `task start` changes the exit status. See [Running tasks for a repo](host-agents.md#running-tasks-for-a-repo).

- **Legacy volumes (`--legacy`):** `emu doctor --legacy` replaces the checks with a report of the old container
  route's workspace volumes (`emu-ws-<repo>-<hash>`). Per volume it prints the repo, the commits its refs hold that the
  host repo lacks (and the local branches among them), and the uncommitted file count. It writes nothing: each volume
  is read by a short container of emu's image with no network and the volume mounted read-only, and the host repo is
  only asked which commits it holds. It takes no `--json` or `--task`, and exits 0. Once work is saved, or not wanted,
  `docker volume rm NAME` removes a volume.

A `docker compose` run that fails for lack of the plugin says so and names the package to install, instead of
`proxy failed to start`.

Design: D-270, D-512 ([DECISIONS.md](../../DECISIONS.md)).
