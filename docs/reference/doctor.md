# Checking the host (`emu doctor`)

`emu doctor` reports, per route, which of emu's requirements this host has and the command that fixes each missing
one. It changes nothing and starts no session, VM or build. It exits 1 when a required check is missing; `--json`
prints the checks as a document (see [Exit codes](running.md#exit-codes)).

| Host | Checks |
|---|---|
| Linux (container route) | The `docker` CLI, the daemon, `docker buildx`, `docker compose` (starts the proxy), the image built from this binary's assets (`emu build refresh`), and the [container runtime](resource-limits.md#container-runtime) sessions use. The fix names Docker Engine with its `docker-buildx-plugin` and `docker-compose-plugin` packages. |
| macOS (Linux VM route, no Docker) | `emu-vm`, the Linux golden (`emu vm golden linux`) and the proxy VM's helper images (`emu-goproxy`, `emu-keyproxy`, `emu-mcpgw`), all required. The proxy VM's state is reported only. `VM memory cap` gives [`vm_mem`](linux-vm-route.md#slots-and-the-memory-cap) and how many sessions fit under it; it is missing, but not required, when none does. |

- A helper image is missing when `image.pin` pins none for this binary's sources and `emu build` has not built one. The
  fix is `emu build base`, then `emu vm golden linux`. `emu task start`, `emu task send` and `emu lead` also refuse on a
  missing helper, naming `emu build base`, before anything starts.
- On macOS a `Docker volumes` line names `emu doctor --legacy` and the `docker volume rm` command when a Docker engine
  still holds volumes of an earlier emu's container route (this instance's, label `emu=1`). It is `skipped`, so it does
  not change the exit status.
- macOS also checks:
  - Xcode and Swift 6, needed only to build emu from source: absent or too old they are `skipped`;
  - `emu-vm` beside `emu` and signed;
  - `vm-pf` and its sudoers rule against the copy this binary ships (not required: only macOS VM sessions need them);
  - `srt` for `emu host`;
  - the `com.emu.reap` LaunchAgent, and `binary of com.emu.reap`, whose `emu version` must be this binary's
    (`just install` replaces it);
  - `program of loaded com.emu.reap`, shown only when launchd runs a program other than `~/.local/bin/emu` (fix:
    `just install`).

  The golden image is left to `emu vm doctor`, which boots a clone.
- A `source checkout` line reads `emu is <n> commits behind <checkout>; run just install there` when a `just build` or
  `just install` binary's checkout has a `HEAD` (any branch) ahead of the binary's revision. It is `skipped`, never
  `missing`. No line appears for other builds, a binary without a VCS revision, or a checkout that is gone, lacks the
  revision or is at it.
- On Linux emu installs no scheduler, and `emu install` prints the crontab line. doctor looks for a crontab entry or
  systemd user timer that runs `emu reap`. If none exists, it gives a crontab line. A systemd user timer works too:
  `OnBootSec=10s`, `OnUnitActiveSec=10s`, service `ExecStart=%h/.local/bin/emu reap`, enabled with `systemctl --user
  enable --now emu-reap.timer`. Give the job your shell's `DOCKER_HOST`, `DOCKER_CONTEXT` and `EMU_*` environment.
- The reaper checks never change the exit status. It is non-zero only when a container route check fails, or with
  `--task` the `task start` check.
- A `credentials` line reports whether the env file (`$EMU_CONFIG/env`) exists, and its fix names what to put in it. It
  never reads the file or changes the exit status.
- An `agent CLI override` line says whether the CLIs are at emu's pins or at an override, and names each override that
  no longer applies (suspended after an upgrade, or caught up by emu's pins). A store it cannot read is `missing`, with `emu pins reset` as the fix. It never changes the exit
  status ([Matching the host's agent CLI versions](cli-match.md)).
- **Tasks (`--task REPO`):** `emu doctor --task REPO` adds a `tasks` group. It reads the policy and the repo's tracked
  files and starts nothing. Only `task start` changes the exit status.
  See [Running tasks for a repo](host-agents.md#running-tasks-for-a-repo).

  | Line | Meaning |
  |---|---|
  | `task start` | The policy checks of `emu task start`, and a credential for the task (a shared login or an env file key). Required. Ok when a start would run the default tool (the policy `tool`, else `emu lead`'s own), or, with no default, when a start naming a `task_tools` tool would. A default tool with no credential is missing but not required while a `task_tools` tool can start. Otherwise missing, with the refusal and the line or command that fixes it. |
  | `login TOOL` | Missing for each `task_tools` tool with no shared login (`emu login ls`); fix `emu login add TOOL`. No line for the policy `tool`, which `task start` checks, or a tool with no shared login to add. |
  | `key claude` | Missing (not required) when `task_tools` lists `claude` and the env file holds no `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN`: claude has no shared login, and a task cannot log in at a prompt. A `NAME!=COMMAND` line counts and is never run. Skipped when the file cannot be read. |
  | `issues_repo` | The repo's value. Missing (not required) when unset: a lead's `issue_read` and `outbox_draft` and `task_start` with `issues` are refused, and `emu outbox --file` cannot file drafts. Fix: `issues_repo = "OWNER/NAME"` in the repo's table, which `emu lead` offers to add when `origin` is on GitHub. |
  | `memory` | Appears when the VMs of `machine_cap` sessions plus the 2 GiB proxy VM exceed `vm_mem` (else half the host's memory). A session's VM is `mem`; with `docker = true` it also gets `docker_mem` (default: `mem` again). Each size is rounded up to whole GiB. The extra tasks are refused, or with `emu task start --wait` queued. Missing (not required); lower `mem`, `docker_mem` or `machine_cap`, or raise `vm_mem`. |
  | `worker network` | `task_net`, its source and what it reaches (`llm`: the model API only, and emu's registry proxy with `llm_registry`; `dev`: emu's registry proxy and GitHub, read-only through it, too). |
  | one per language (`go modules`, `npm packages`, `python packages`, `rust crates`, `hex packages`, `swift packages`) | Shown for languages in tracked files. Ok on `dev`, saying how the worker reaches the registry; missing on `llm` without `llm_registry` (only vendored dependencies work), fix `llm_registry = true` or `task_net = "dev"`. Swift needs `dev`. |
  | `caps` | `mem`, `cpus`, `timeout`, `min_free` and `machine_cap` with their sources. |
  | `verify` | `verify` and `verify_timeout`; missing when the repo sets no `verify`. |
  | `commit hooks` | Only when the host repo has a hook a session won't run (below). |
  | `proxy` | Missing when the running proxy serves an older allowlist than this emu and policy render; fix `emu reload`. A stale proxy refuses every session start while a session runs. Skipped when no proxy runs. |

- **The `commit hooks` line:** a hook a session won't run is an executable `pre-commit` or `commit-msg` (not a
  `.sample`) in the directory `core.hooksPath` names in any config scope, else in `.git/hooks`, whose policy key
  (`commit_hook`, `commit_msg_hook`) is unset. A session's clone has no hooks, so its commits skip them.
  - The line names each hook and the script it runs, found from the hook's path, symlink or the repo paths its text
    names. It never runs a hook.
  - The fix lists the policy lines to add, `commit_msg_hook` first, and `include = ["<dir>"]` when the script lies under
    an untracked directory (such as a gitignored `/.raven/`).
  - It warns that a hook runs with the session image's tools: one that calls a missing tool refuses every commit the
    worker makes. A commit-msg hook that only rewrites the message is the safe first step, and `--hooks` tries a
    `commit_hook` before tasks rely on it.
  - `emu lead` prints this line as a note.

- **Trying the commit hooks (`--task REPO --hooks`):** after the checks, it tries the configured `commit_hook` and
  `commit_msg_hook` in a shell session of the repo, on its route and with its `include` paths. The hooks never run on the
  host. Nothing is imported, the workspace keeps no commit, the scratch directory is deleted, and it takes no `--json`.
  - In a scratch clone without `origin` it stages a one-line file, writes a message with a
    `Co-Authored-By: Claude <noreply@anthropic.com>` trailer and runs each hook as git would. The commit-msg hook runs
    even when pre-commit refuses. The commit is made only when every hook passes.
  - Per hook it prints the exit status, duration and last 20 lines of output. It also prints the message, and whether the
    workspace's refs, `HEAD` and status are unchanged.
  - Each hook may run 2 minutes and the whole session 10. A hook still running is stopped and reported.
    Whatever a hook leaves running is stopped too.
  - It exits 1 naming the key when a hook refuses or times out. It also exits 1 when the policy sets neither key, before
    any session starts.
  - A line of hook output starting with the report's own mark is shown with `| ` in front, so a hook cannot forge the
    report.

- **Legacy volumes (`--legacy`):** `emu doctor --legacy` replaces the checks with a report of the old container route's
  workspace volumes (`emu-ws-<repo>-<hash>`): per volume the repo, the commits its refs hold that the host repo lacks (and
  the local branches among them), and the uncommitted file count. Remove a volume with `docker volume rm NAME` once its
  work is saved or unwanted.
  - It writes nothing: each volume is read by a short container of emu's image with no network and the volume mounted
    read-only, and the host repo is only asked which commits it holds.
  - A volume whose clone git cannot read, or whose scan is cut short, is printed as `not read` with the reason, never as
    0 commits and 0 files. The last line counts such volumes apart and does not suggest removing them.
  - It takes no `--json` or `--task`, and exits 0.

A `docker compose` run that fails for lack of the plugin names the package to install.
