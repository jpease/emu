# Policy file

`~/.config/emu/policy.toml` (`$EMU_CONFIG/policy.toml`) holds your defaults for `emu run`. emu reads it only from the config directory, never from a repo, so an untrusted repo can't widen its own egress or caps. A missing file is an empty policy.

[Policy keys](policy-keys.md) lists every key with its type, default and scope.

Contents:

- [How emu reads the file](#how-emu-reads-the-file)
- [Defaults for `emu run`](#defaults-for-emu-run)
- [Repo-only keys](#repo-only-keys)
- [Global-only keys](#global-only-keys)
- [Tasks and unattended runs](#tasks-and-unattended-runs)
- [macOS VM keys](#macos-vm-keys)
- [Checking the result (`emu policy show`)](#checking-the-result-emu-policy-show)

`emu policy init` writes a starter file in the config directory with every default commented out at its real value; uncomment a line to change it. It refuses to overwrite an existing `policy.toml`, a symlink included, and then changes nothing. `emu policy show` names the file, and says `no policy file; defaults` when there is none.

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
allow_dev = ["deb.debian.org"]   # extra hosts for every dev session, the macOS VM route's included; global or [repo]
allow_llm = []              # extra hosts for every session of both profiles, every tool; global or [repo]
quiet = "22:00-07:00"           # scheduled runs skip their tick in this daily window; global only
machine_cap = 2                 # task sessions, schedule ticks and VMs at once; global only
task_notify = true              # notify (macOS) when a task waits, imports, is refused or ends; global or [repo]
linux_vm_mem = "24g"            # memory the Linux VMs (sessions, builds) get at once, every instance's; global only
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
image = "web-test"                       # sessions run emu-web-test:latest; repo only, container and Linux VM routes
publish = [3000]                         # like --publish, at every run; repo only
verify = "just check-repo"               # emu import runs it on each imported branch, registry proxy only; repo only, both routes
verify_report = "junit:build/junit.xml"  # the test report verify writes; import flags only failures new against the base; repo only, needs verify
verify_timeout = "2h"                    # verify's time limit, 5m to 4h, default 30m; repo only, needs verify, both routes
verify_allow = ["cdn.example.com"]       # hosts verify also reaches through the proxy; default none; repo only, needs verify
commit_hook = "just lint"                # git's pre-commit hook in the session; repo only, both routes, advice
commit_msg_hook = 'check-msg "$1"'       # git's commit-msg hook in the session, $1 the message file; repo only
route = "container"                      # container | macos: replaces Apple-repo detection, for a mixed repo; repo only
docker = true                            # a Docker engine for the repo's sessions and tasks; repo only; Linux VM route only
verify_docker = true                     # a Docker engine for its verify runs; repo only, needs verify (not docker); likewise
docker_mem = "4g"                        # that engine's memory, default the sessions' mem; repo only, needs docker or verify_docker
allow_dev = ["repo.maven.apache.org"]    # extra hosts for this repo's dev sessions alone; no reload needed
mcp = ["tracker"]                        # the [mcp_server] tables this repo's sessions get; repo only
task_net = "dev"                         # the profile of the repo's tasks (emu task start); default llm; repo only
task_yolo = false                        # the repo's tasks run the tool without its no-prompt mode; default true; repo only
push_remote = "origin"                   # the remote emu land --push pushes to; needs push_repo too; repo only
push_repo = "owner/app"                  # the GitHub repository that remote's effective URLs must name, on gh_host; repo only
push_allow_ci_changes = true             # emu land --push may push CI configuration changes; default false; repo only
ci_paths = [".gitlab-ci.yml"]            # CI configuration besides .github/workflows and .github/actions, such as a local action elsewhere; repo only
# [repo."/abs/path/to/repo".task_tools]  # the tools, and per tool the models, a task may pick; repo only
# claude = ["opus", "sonnet"]

[repo."/abs/path/to/repo".mcp_pins.tracker]
repository = ["jpease/emu"]              # argument pins the MCP gateway enforces on every call; repo only

[repo."/abs/path/to/repo".env]   # that repo's container sessions only
DATABASE_URL = "postgresql://postgres:password@localhost:5433/app_test"
```

## How emu reads the file

- Precedence, highest first: the `emu run` flag, the repo's table, the global keys, the built-in default.
- A `[repo."ABS PATH"]` table applies to one repo. The path must be absolute. emu matches it against the repo's resolved root, so a symlinked path matches the same repo.
- Unknown keys are errors, and so is a key at the wrong level (such as `vm_dir` inside a `[repo]` table). A typo never silently leaves a default in force. An invalid value is an error naming the table and key.
- Loading the file fails on a `[repo."PATH"]` table whose path does not exist or is not a directory. This includes a path on an unmounted volume: the table counts as vanished, not as away, and every interactive command fails until you fix it. Loading also fails on two tables that name the same directory (for example through a symlink). The error names the table.
- A schedule's tick (its `emu run` and `emu import`) reads only its own repo's table (with its main repo's, for a linked worktree) and the global keys, so another repo's faulty table does not stop it.
- `emu policy show` in a repo that no table matches, while tables exist, says so in one line.
- A linked worktree (`git worktree add`) with no table of its own uses its main repo's table, every key included. This holds in `emu run`, `emu policy show`, import, `ls`, `rm`, `gc`, `clean`, `sync`, review and schedules. A table naming the worktree's own path wins. The worktree still has its own workspace.
  - The worktree matches only when its `.git` is a file, `git rev-parse --git-common-dir` there resolves (symlinks followed) to exactly `<table path>/.git`, and `git worktree list` in the table's repo names the worktree. A directory whose `.git` file merely claims a configured repo gets no table.
  - `include`, `context` and `siblings` are paths relative to the worktree's root. A new worktree lacks the main checkout's untracked files.
  - `emu policy show` in such a worktree adds `# policy [repo] settings come from [repo."<main>"] (via worktree of <main>)`.

Design: D-115 ([DECISIONS.md](../../DECISIONS.md)).

## Defaults for `emu run`

- `net`, `mem`, `shm`, `cpus`, `timeout`, `idle_timeout`, `min_free`, `max_build`, `max_home` and `tool` take the values of the matching `emu run` flags, and emu checks them the same way.
  - `tool` is `claude`, `codex`, `gemini`, `omp` or `shell`.
  - `idle_timeout` also takes `"off"`, and `max_home` also takes `"0"` (off).
  - `cpus` must be greater than zero.
- When policy sets `tool` for the repo (or globally), the tool argument of `emu run` is optional. A lone argument that is not a tool name is then the repo: `emu run ~/path/to/repo`.
- `--branch`, `--yolo`, `--fresh`, `--force`, `--force-linux`, `--wait`, `--golden`, `--issue`, `--pr` and `--issues` have no policy key. Policy can't set `--yolo` for `emu run` or a schedule. Only a task's no-prompt mode comes from policy, through the repo-only `task_yolo`.
- `--include` adds to the repo's `include`, and `--publish` to its `publish`.

Design: D-139 ([DECISIONS.md](../../DECISIONS.md)).

## Repo-only keys

These keys are allowed only in a `[repo]` table and are an error at the top level: `env`, `include`, `context`, `siblings`, `base`, `build_output`, `accept_risky_paths`, `block_paths`, `issues_repo`, `allow_public_tracker`, `image`, `publish`, `verify`, `verify_report`, `verify_timeout`, `verify_allow`, `commit_hook`, `commit_msg_hook`, `route`, `docker`, `verify_docker`, `docker_mem`, `provider_tools`, `allow_betas`, `mcp`, `mcp_dev`, `mcp_pins`, `credentials`, `credential_paths`, `task_net`, `task_yolo`, `task_tools`, `push_remote`, `push_repo`, `push_allow_ci_changes` and `ci_paths`. Like any key of the table, each must come before the table's `.env` sub-table.

- `env` passes literal, non-secret `NAME = "value"` pairs into that repo's sessions and no other repo's. It exists only as a `[repo."ABS PATH".env]` table, never global. `emu policy show` lists the pairs as `env.NAME`. An entry is refused when:
  - the name contains `KEY`, `TOKEN`, `SECRET`, `PASSWORD` or `CREDENTIAL` (any case);
  - the value looks like a token (`sk-…`, GitHub `ghp_`/`github_pat_`, Slack `xox*-`, AWS `AKIA…`, Google `AIza…`, a JWT, or a PEM private key);
  - the name is not a variable name;
  - the name is one emu sets itself (`EMU_*`, `TERM`, `LANG`, the proxy variables, `CARGO_BUILD_JOBS`, …) or a provider key;
  - the name would point a Docker client or a Testcontainers library at an engine: `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, or any name starting `TESTCONTAINERS_`, refused as `GIT_CONFIG_*` is. Other names such as `DOCKER_BUILDKIT` are allowed.

  The rule is `policy.SecretLooking`. It guards against mistakes; it is not a scanner. Real secret files (`.env`, `.env.keys`, decryption keys) stay out of sessions: start from a tracked placeholder file (`cp .env.example .env`) and put only the few non-secret overrides in `env`.
- A name in an `env` table that equals any policy key (`net`, `verify`, `timeout`, `tool`, `route`, `image`, `base`, …, any case) is refused with `NAME is a policy key; it must come before the [..env] table`. TOML puts every line after the `.env` header into that table.
- `include`, `context` and `build_output` are described under [Build output and caches](build-output.md), next to `--include`. `provider_tools` and `allow_betas` are described under [Logging in](logging-in.md).
- `base` is a branch name. The first seed, `--fresh` and `emu sync` bundle that host branch too and write it in the clone as `refs/remotes/origin/<base>`, with no remote configured. Without it, a task's seed bundles the branch `origin/HEAD` names, if any (see `emu task start`).
  - Export (`--branches`) never carries it, `emu import` writes no ref for it, and `ls`/`rm`/`gc` never count its commits as unimported work.
  - A base the host lacks is an error. A detached seed stays detached.
- `accept_risky_paths` names paths whose changes `emu import` accepts although they would block it: git hooks, git checkout config such as `.gitattributes`, `.lfsconfig` and `.gitmodules`, agent config, `.env` files and editor config (see [Reviewing imported work](review.md)).
  - Each entry is a literal path relative to the repo root: no `*`, `?`, `[`, `\`, no leading `/`, no empty, `.` or `..` component, nothing under `.git`. A trailing `/` is optional.
  - Entries are compared case-insensitively. Each covers that path and everything below it. Another Unicode spelling of a name (a ligature, a decomposed accent) is not accepted by the plain entry, although `block_paths` and `context` match it.
  - The most specific path wins. These hook and agent-settings paths, matched at any depth, stay blocked unless an entry reaches at least as deep (the path itself or something below it): `.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`, `.claude/settings.json`, `.claude/settings.local.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/mcp.json`, `.vscode/tasks.json`, `.zed/tasks.json`, `.zed/settings.json`, `.devcontainer/devcontainer.json`, `.devcontainer.json`, `opencode.json`, `opencode.jsonc`, `.aider.conf.yml`, `.mcp.json`, `mcp.json`, `.pre-commit-config.yaml` and the lefthook files.
  - So `.raven/` accepts `.raven/skills/x.md` but not `.raven/git-hooks/pre-commit`, which needs `.raven/git-hooks/` (or the file) named as well.
- `block_paths` adds paths that block an import. Entries are literal root-relative paths with the same checks as `accept_risky_paths`, compared case-insensitively, each covering itself and everything below it. They and the `context` paths also match other Unicode spellings of the same name, as the macOS filesystem does; two names that differ only in non-ASCII letters may both match.
  - A change there blocks with the reason `block_paths <entry>`. An `accept_risky_paths` entry deeper than the block entry still accepts a path below it. `emu policy show` lists the key.
  - The built-in lists already include agent config (`.omp/`, `.opencode/`, `opencode.json`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.continue/`, `.roo/`, `.aider.conf.yml`, `AGENTS.override.md` and `.github/copilot-instructions.md`) and editor config (`.zed/`, `.idea/` and `.devcontainer/`). A root `.env` or `.env.*` blocks as an environment file that host tools load; `.envrc` is only listed for review.
- `issues_repo` is the GitHub repository, as `owner/name`, that `emu run --issue`, `--pr`, `--issues` and `emu outbox --file` use with the host's `gh`. It may differ from the code's repository. `allow_public_tracker` defaults to `false`; without it, `--issue N` and a task's issues still reach a `--yolo` or unattended session when an owner, member or collaborator wrote every issue and comment. Both are described under [GitHub issues and the outbox](github-outbox.md).
- `push_remote`, `push_repo`, `push_allow_ci_changes` and `ci_paths` are the keys of `emu land --push`; see [Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request).
  - `push_remote` is a git remote of the host repo (letters, digits, `.`, `_`, `-`); `push_repo` is `owner/name`. `--push` refuses unless both are set, and `task_land_request` offers the push step only then.
  - `ci_paths` entries are literal root-relative paths checked as `block_paths` entries are, each covering itself and everything below it, and matched as they are: in any case and in other Unicode spellings of the name. `push_allow_ci_changes` defaults to `false`.
  - emu does not read your workflows to find what they run. A local action outside `.github/actions` (`uses: ./tools/action`, or `uses: ./` with a root `action.yml`), a script a workflow `run:`s, and the files either of them runs are CI configuration only when listed here. For example: `ci_paths = ["tools/action", "action.yml", "dist", "scripts/ci.sh"]`, for a local action, a root JavaScript action with its built `dist/`, and a script. Unlisted, a change to them is pushed like any other branch code the workflows run: it gets what its job has, while the triggers, branch filters, permissions and secrets stay those of the workflow files, which a push may not change. List one to read its changes before they are pushed.
- `image` names an image extension built with `emu build NAME`; see [Adding a toolchain](allowlist.md) above.
- `publish` lists ports (1-65535, each once) that the repo's sessions publish as `--publish` does; see [Previewing a session's port](environment.md#previewing-a-sessions-port). Policy may set it, unlike `--yolo` (which policy sets only for tasks, through `task_yolo`): publishing is inbound only and grants the agent nothing.
- `route` is `container` or `macos`; any other value is an error naming both. It replaces the detection of Apple-platform repos (`Package.swift`, Xcode projects, XcodeGen) for a repo that mixes them with other code, such as emu itself (Go, plus `vm/Package.swift`).
  - Pin it to `container` and every command (`run`, `sync`, `import`, `outbox`, `ls`, `rm`, `gc`) takes that route, so the repo's workspace never splits across routes.
  - `--force-linux` still wins for one run. emu reads `route` only from the host's policy file.
- `docker` and `verify_docker` (`true` or `false`, default `false`) ask for a Docker engine of the repo's own: `docker` for its sessions and tasks, `verify_docker` (needs `verify`, not `docker`) for its verify runs. A task inherits them with the rest of the repo's policy; its caller cannot set or clear them. `docker_mem` (a size such as `4g`; needs one of them `true`) is that engine's memory, by default the `mem` the repo's sessions get, added to the VM's ([design/docker-tests.md](../design/docker-tests.md), section 7).
  - Neither switch goes with `route = "macos"`: the macOS VM route has no Docker engine.
  - **Only the Linux VM route (the Linux route on macOS) serves them:** each session or verify run gets the engine of its own Linux VM ([Linux VM route](linux-vm-route.md#linux-vm-route)).
  - **On every other route a session or verify run that turns a switch on is refused.** `emu run` (and a task or schedule) stops before anything is copied. `emu import` and `emu verify` report the verify run as not run, with the refusal as the reason, and run nothing. The refusal says which precondition is open: on a Linux host, emu has no isolated engine (the engine VM is a macOS design, so an engine there would share the host's own kernel) and installs no reaper to stop it at its deadline; on the macOS VM route, there is no engine at all. Remove the key to run the repo without Docker.
  - `emu policy show` lists a switch that is on as `true`, on other routes than the Linux VM route as `true (refused: only the Linux VM route has an engine)`, and `docker_mem` when set, or its default (`6g (as mem)`) when a switch is on.
- `verify` is one command line that `emu import` runs with `bash -c` against each imported branch tip, in a container (or, on the macOS VM route, a throwaway clone of the golden) whose only network reaches emu's registry proxy; see [Verifying imported branches](verify.md#verifying-imported-branches). It must not be empty and may hold no NUL, newline or other control character except tab. emu reads it only from the host's policy file, so a branch can't choose the check that judges it.
- `verify_report` (needs `verify`) is `FORMAT:PATH`: the test report the verify command writes. With it, `emu import` compares the branch's failures with the base's and flags only new ones; see [Comparing with the base's report](verify.md#comparing-with-the-bases-report). `junit` (JUnit XML) is the only format. PATH is relative to the checkout and may not leave it.
- `verify_timeout` (needs `verify`) is the verify command's time limit, from `5m` to `4h` (`90m`, `2h`, or seconds), instead of 30 minutes. It applies to `emu import`'s run, `emu verify` and the session's `emu-verify`, on both routes; see [Verifying imported branches](verify.md#verifying-imported-branches). `emu policy show` lists it with the default when unset.
- `verify_allow` (needs `verify`) lists hosts the verify run also reaches, through emu's proxy, beside the registry proxy. It is checked like a `[repo]` table's `allow_dev`: exact host names, and the registry hosts the registry proxy serves and the image registry's hosts the image route serves are refused. Unset or empty, the run reaches the registry proxy alone. See [Verifying imported branches](verify.md#verifying-imported-branches).
- `commit_hook` and `commit_msg_hook` are one command line each, checked as `verify` is. git's `pre-commit` and `commit-msg` hooks run them in the session; see [Commit hooks in the session](review.md#commit-hooks-in-the-session).
- `mcp`, `mcp_dev` and `mcp_pins` are described with `mcp_server` below, and `credentials` and `credential_paths` with `credential`. `task_net`, `task_yolo` and `task_tools` are under [Tasks and unattended runs](#tasks-and-unattended-runs).

`allow_dev` and `allow_llm` are allowed at both levels, with a different reach. At the top of the file they add hosts for every session; in a `[repo]` table, for that repo's sessions alone on both routes, and a registry host the read-only registry proxy serves, or an image registry host the read-only image route serves, is refused there. See [Adding hosts](allowlist.md#adding-hosts) and [Hosts for one repo](allowlist.md#hosts-for-one-repo).

Design: D-182, D-188, D-290, D-330, D-360, D-361, D-430, D-470, D-474 ([DECISIONS.md](../../DECISIONS.md)).

## Global-only keys

Each of these is an error inside a `[repo]` table.

- `home_seed` lists host files and directories copied into the session's HOME at every session start; see [Owner config in HOME](owner-config.md).
- `mcp_server.NAME` defines a remote MCP (Model Context Protocol) server for the MCP gateway. Three repo-only keys go with it:
  - `mcp`: the server names a repo's sessions get;
  - `mcp_dev`: `true` gives them to `--net dev` sessions too (default `false`);
  - `mcp_pins`.

  See [MCP servers in a session](mcp-servers.md) for every key and its limits.
- `credential.NAME` declares a host credential that every repo's `--net dev` sessions use through the key forwarder. The repo-only keys `credentials` and `credential_paths` narrow it. See [Host credentials](logging-in.md#host-credentials-credential).
- `quiet = "HH:MM-HH:MM"` is a daily window in local time in which scheduled runs skip their tick; see [Scheduled runs](../guides/scheduled-runs.md).
  - It may wrap past midnight (`"22:00-07:00"`). The start is inside the window, the end is not.
  - `emu policy show` prints it (`quiet 22:00-07:00 # policy`, or `(none)`).
- `gh_host` defaults to `github.com`; see [GitHub issues and the outbox](github-outbox.md).

## Tasks and unattended runs

- `machine_cap` (global only, an integer from 1 to 16, default 2) is the machine cap: how many task sessions, schedule ticks and VMs in use (macOS and Linux) run at once. A task start beyond it is refused (with `emu task start --wait`, queued until a slot frees), and a tick skips.
- `linux_vm_mem` (global only, a size of at least `1g`, default half the host's memory) caps the memory the Linux VMs (sessions, verify runs, build VMs) get at once, over every instance. See [Linux VM route](linux-vm-route.md#linux-vm-route).
- `task_net` (repo only, `llm` or `dev`, default `llm`) is the profile the repo's tasks start on. The `net` key does not apply to tasks, and no caller can choose either.
- `task_yolo` (repo only, a boolean, **default true**) runs the repo's tasks in the tool's no-prompt mode, the one `--yolo` maps to, as a schedule's RUN_ARGS may name `--yolo`. `task_yolo = false` opts the repo out. No caller can set it.
- `task_tools` (repo only, a table of tool = [models]) lists what `emu task start --tool/--model` may pick, and nothing else can. See [Delegated tasks](../guides/delegated-tasks.md).
- `task_notify` (global or repo, a boolean, default `false`) shows a macOS notification when a task's runner records `waiting`, `imported`, `refused` or `ended`; see [Notifications](../guides/delegated-tasks.md#notifications). A repo's value wins over the global one, so it can turn the global one off. `quiet` does not apply to it. No caller of `emu task start` or `emu task send` can set it. On Linux there are no notifications: `emu policy show` marks a key that is on as `true (unsupported: notifications need macOS)`, and the runner's log says each notification failed.
- `emu policy show` prints `task_net`, `task_yolo`, `machine_cap` and `task_notify` (`task_net llm # default`, `task_yolo true # default`, `machine_cap 2 # default`, `task_notify false # default`).
- `emu doctor --task REPO` says whether the repo's tasks can start and what their worker reaches for each language the repo uses. [Running tasks for a repo](host-agents.md#running-tasks-for-a-repo) lists the keys a repo needs before its first task.
- `unattended_overrides` lists the security overrides that may run with no person at a terminal (stdin or stdout not a terminal, or `--no-input`). Unset, every override needs a terminal.
  - In the global keys: `allow` (`emu denied --allow --yes`).
  - In a `[repo]` table: `accept-risky` (`emu import --accept-risky`) and `outbox` (`emu outbox --file --yes`).
  - Any other value, or one at the wrong level, is an error.
  - `emu policy show` prints the global and the repo's lists (`unattended_overrides allow # policy`), or `(none: every override needs a terminal) # default`.

  Naming an override lets a lead agent or script that drives emu take that step with nobody reviewing it; see [Lead agents](../concepts.md#lead-agents).

Design: D-139, D-154, D-402 ([DECISIONS.md](../../DECISIONS.md)).

## macOS VM keys

- `home_exclude` lists HOME-relative directories to leave out of the stored HOME. It is global or per `[repo]` table and empty by default. A `[repo]` list replaces the global one (`[]` lists none), like the other keys.
  - It applies to the macOS VM route only. The container route has no `home.tar` and ignores the key without a note. `emu policy show` prints it with `(macOS VM route only)`.
  - A listed directory is left out when the session's end writes HOME to `home.tar`, so it is neither stored nor pushed into the next guest. It still exists inside the running guest, so a session that downloads a cache again pays for it each time.
  - The guest's tar gets the list as arguments, so the left-out bytes never cross ssh. The host doesn't rely on that for safety: its reader still refuses a sparse entry and an entry larger than the tar.
  - If you set the key later, a directory that an earlier `home.tar` holds is restored into the next guest and then left out of the export. It is gone from the store after that session. Removing the key doesn't bring it back: the directory starts empty and fills again as the session uses it.
  - An entry is a literal clean path: no absolute path, `~`, `..`, empty string, control character or glob character (`* ? [ ] \ ^ $`).
  - An entry may not be, contain or lie inside what emu itself reads or places in HOME: `emu-outbox`, `emu-handoff.md`, `work`, `.emu`, `Library`, the files emu reports changes of at session start (shell startup files, `.gitconfig`, `.config/git`, `.mcp.json`, and the settings, instructions, hooks, commands, agents and skills of `.claude`, `.codex` and `.gemini`, omp's settings, instructions, MCP, extension, tool and plugin entries under `.omp`, `.agent` and `.agents`, so the directories that hold them too) and the logins' links (`.codex/auth.json`). The refusal names the path.
  - `~/Pictures/Photos Library.photoslibrary` is always left out, with or without the key, and the key can't put it back. macOS generates it for the user on a fresh base, and no session uses it. Its Spotlight index holds a sparse file that the store's reader refuses on purpose. Kept, it would make every session end warn `cannot measure build output … sparse entry` and stop `emu clean --caches`.
  - `emu clean --caches` and the `--max-home` warning read the stored `home.tar`, so they see nothing of a left-out directory. Neither does the transcript archive: an entry covering a CLI's transcripts (`.codex/sessions`) keeps them out of it ([Transcripts](session-record.md#transcripts)).
- `vm_runtimes` (global only) lists the simulator runtimes that `emu vm golden provision` copies from the host into the macOS VM golden.
  - Write each as `"VERSION"` (iOS: `"27.2"`) or `"PLATFORM VERSION"`, with PLATFORM `iOS`, `watchOS`, `tvOS` or `visionOS` (`"watchOS 27.2"`). A version also matches its patch builds: `"27.2"` takes 27.2.1.
  - Unset, it means the host's newest ready iOS runtime. An iOS runtime is always carried: the newest one when the list names none.
  - A runtime the host lacks is an error naming what the host has of that platform. For a platform with none, the error names the install command, `xcodebuild -downloadPlatform PLATFORM`.
  - A watchOS runtime also gets a paired watch device, `agent-watch`, in the golden.
  - The golden's check prints `ok: watchOS simulator runtime 27.2 (BUILD)` for each runtime. See docs/apple.md.
- `[[vm_tools]]` (global only) pins the tools `emu vm golden provision` installs into the macOS VM golden. They are root-owned under `/usr/local/emu-tools`, with a root-owned wrapper per command in `/usr/local/bin`, first on the agent's PATH. See docs/design/vm-driver.md, step 4.2, "Tool set".
  - Keys: `kind = "archive"` (the default; with `url`, `sha256` and `bin`), `"npm"` or `"pip"` (with an exact `version` and `bin`), `"go"`, and `check` (default `["--version"]`; none for `go`).
  - `kind = "go"` builds one command from source during provisioning: `name` is its package path, `version` a module tag such as `"v0.1.1"`, `bin` its one command name. It needs an archive entry whose `bin` includes `go`. `go install` runs as `_emu-build` through emu's module proxy, and each module is checked against the Go checksum database.
  - A `pip` package is installed in a venv of the `python3` an archive entry provides, when one does, else of the guest's `/usr/bin/python3` (3.9).
  - The unprivileged guest account `_emu-build` resolves and fetches npm and pip packages without install scripts (npm `--ignore-scripts`, pip wheels only). It fetches from npm and PyPI through emu's registry proxy with a `dev` session's registry settings. None of those settings is written into the golden.
  - `install_scripts = true` on an npm or pip entry runs that package's own install or build script (npm `rebuild`, pip from its source distribution), still as `_emu-build`. No dependency's script runs. `emu policy show` marks such an entry `(install_scripts)`.
  - Before it publishes a golden, `golden provision` prints how each package's resolved dependency tree differs from the previous golden's.
  - Every golden also carries GNU bash 5.3 with the official patches (5.3.20). It is built in the guest from the GNU tarball and patches that `golden_bash.go` pins by sha256, checked on the host and again in the guest. So `#!/usr/bin/env bash` scripts and `just` recipes get bash 5, while `/bin/bash` stays the system's 3.2.
  - A `vm_tools` entry whose `bin` provides `bash` replaces that bash. The golden's manifest records it as kind `source`, and `emu vm doctor` checks it like the other tools (`ok: bash 5.3.20`).
  - Every golden also carries git-lfs 3.8.1, the upstream darwin-arm64 release that `golden_tools.go` pins by sha256, checked on the host and again in the guest. It gives a session's Git LFS files their content (see [Git LFS in a session](workspaces.md#git-lfs-in-a-session)). A `vm_tools` entry whose `bin` provides `git-lfs` replaces it.
- `emu vm golden provision` writes its steps' child output to `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600), one file per run. Opening a new one removes all but the newest five. Nothing else in that directory is touched.

## Checking the result (`emu policy show`)

`emu policy show [repo]` prints the settings `emu run` applies to the repo when no flag overrides them. Each setting names its source: `default`, `policy` for a global key, or `policy [repo]` for the repo's table. The listing has:

- the repo's `include`, `context`, `siblings`, `commit_hook`, `commit_msg_hook`, `base`, `build_output`, `issues_repo`, `provider_tools`, `allow_betas` and `publish`, when set. The path lists (`include`, `context`, `siblings`, `build_output`) print as a TOML array, `include ["My Dir", "vendor"]`, so a path with a space is one entry and `["My Dir"]` differs from `["My", "Dir"]`;
- the global `home_seed`, when set (`home_seed ~/.claude/CLAUDE.md, /opt/team/AGENTS.md -> .omp/agent/AGENTS.md # policy`);
- the detected build-output patterns (`build_output [...] # default`);
- the repo's `accept_risky_paths` and `verify`, when set;
- the repo's `push_remote` and `push_repo` (with a note when only one is set), `push_allow_ci_changes` when true and `ci_paths`, when set;
- the route (`route container # policy [repo]`; `# flag` under `--force-linux`; `# default` when detected);
- the repo's own `allow_llm` and `allow_dev`, when set (`allow_dev repo.maven.apache.org # policy [repo]`);
- then the global extra allowlist hosts.

`emu policy show --json` prints `{"repo", "route", "policy" (the file), "settings": [{"key", "value", "source"}], "allow_dev": [...], "allow_llm": [...], "worktree_of"}`.

- `settings` holds every line of the text listing, in its order. `source` is `default`, `policy` or `policy [repo]`. `value` is a string, except for `include`, `context`, `siblings` and `build_output`, whose `value` is an array of paths (`["My Dir", "vendor"]`).
- The `allow_dev` and `allow_llm` lists are the global ones, so they carry no source, and are empty when unset. The repo's own are in `settings`, with source `policy [repo]`.
- `worktree_of` is present only when the repo is a linked worktree using its main repo's table. It holds that repo's path.
