# Policy keys

Every key `policy.toml` accepts, with its type, default and scope. The file is `~/.config/emu/policy.toml`
(`$EMU_CONFIG/policy.toml`). emu reads it only from the config directory, never from a repo, so an untrusted repo
cannot widen its own egress or caps. A missing file is an empty policy. [Policy file](policy-file.md) explains how emu
reads it: precedence, `[repo]` tables, linked worktrees and the starter file `emu policy init` writes.

Contents:

- [Session limits](#session-limits)
- [Network and allowlists](#network-and-allowlists)
- [Workspace and environment](#workspace-and-environment)
- [Verify and import](#verify-and-import)
- [Landing and GitHub](#landing-and-github)
- [Images and toolchains](#images-and-toolchains)
- [Tasks and lead agents](#tasks-and-lead-agents)
- [Credentials and MCP](#credentials-and-mcp)
- [VM and Linux route](#vm-and-linux-route)
- [Other](#other)

How to read the tables:

- **Scope** says where a key may appear. `global` keys go at the top of the file and are an error inside a
  `[repo."/abs/path"]` table. `repo` keys go only inside a `[repo."/abs/path"]` table and are an error at the top level.
  `both` keys may appear in either place; a repo's value wins over the global one, and a flag of `emu run` wins over
  both.
- **Default** is what applies when no flag, repo table or global key sets the key. `none` means the key has no effect
  until you set it.
- Unknown keys are errors, and so is a key at the wrong level. An invalid value is an error that names the table and
  the key.
- A key that takes a table or a list of tables has one row for the key and one row per sub-key, named `KEY.SUBKEY`.
- `emu policy show` prints each setting under its key name, with its source (`default`, `policy` or `policy [repo]`).
  It lists the pairs of `env` as `env.NAME`, each `mcp_server` the repo enables as a `mcp` line and each
  `[credential]` table as a `credential` line. [Checking the result](policy-file.md#checking-the-result-emu-policy-show)
  lists what it prints.
- Keys of a `[repo]` table must come before its `.env` sub-table: TOML puts every line after the `.env` header into
  that table.

## Session limits

Values for the options of `emu run`. Each takes the same value as the flag of the same name and is checked the same way.

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `net` | string | `dev` | both | The egress profile of a session: `llm` or `dev`. | [Options](running.md#options) |
| `mem` | size string | `6g` | both | The memory cap of a session; a whole number with an m, g or t suffix, a bare number is MiB. The macOS VM needs at least 4g. | [Options](running.md#options) |
| `shm` | size string | `1g` | both | The size of `/dev/shm` in a session; it does not apply to the macOS VM route. | [Session environment and resources](environment.md#session-environment-and-resources) |
| `cpus` | number | `3` | both | The CPUs a session gets; must be greater than zero. | [Options](running.md#options) |
| `timeout` | duration string | `8h` | both | Stops a session after this long; a whole number with an s, m or h suffix, a bare number is seconds, above zero. | [Options](running.md#options) |
| `idle_timeout` | duration string | `off` (`20m` for the run a schedule tick starts) | both | Ends a session whose tool writes nothing to stdout or stderr for this long; `"off"` disables it. | [Idle timeout](running.md#idle-timeout) |
| `min_free` | size string | `10g` | both | The free-disk floor: below it a session refuses to start, and a running one is stopped. | [Disk](../concepts.md#disk) |
| `max_build` | size string | `5g` | both | Warns at session start when the repo's build output and HOME caches exceed this size. | [Size warnings](build-output.md#size-warnings) |
| `max_home` | size string | `1g` | both | macOS VM route: warns at session end when the stored HOME is larger; `"0"` turns it off. | [Size warnings](build-output.md#size-warnings) |
| `tool` | string | none | both | The tool `emu run` starts when you name none: `claude`, `codex`, `gemini`, `omp` or `shell`. | [Defaults for `emu run`](policy-file.md#defaults-for-emu-run) |

## Network and allowlists

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `allow_dev` | list of strings | none | both | Extra exact host names for `dev` sessions (the macOS VM route's included); at the top of the file for every session, in a `[repo]` table for that repo's sessions alone, with no reload needed. | [Adding hosts](allowlist.md#adding-hosts), [Hosts for one repo](allowlist.md#hosts-for-one-repo) |
| `allow_llm` | list of strings | none | both | Extra exact host names for every session of both profiles, every tool; at the top of the file for every session, in a `[repo]` table for that repo's sessions alone. | [Adding hosts](allowlist.md#adding-hosts), [Hosts for one repo](allowlist.md#hosts-for-one-repo) |

In a `[repo]` table both keys refuse a registry host that emu's read-only registry proxy serves and an image registry
host that its read-only image route serves.

## Workspace and environment

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `env` | table of strings (`[repo."PATH".env]`, `NAME = "value"`) | none | repo | Passes literal, non-secret `NAME = "value"` pairs into that repo's sessions and no other repo's; names and values that look like secrets are refused. Listed by `emu policy show` as `env.NAME`. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `include` | list of strings | none | repo | Paths copied into the workspace at every run, like `--include`; the flag adds to this list. | [Extra paths in the clone (`include`)](build-output.md#extra-paths-in-the-clone-include) |
| `context` | list of strings | none | repo | One-way untracked context refreshed at every session, git-ignored and never exported. | [Agent instructions kept out of git (`context`)](build-output.md#agent-instructions-kept-out-of-git-context) |
| `siblings` | list of strings | none | repo | Directories beside the repo, copied read-only into the session at the same relative place. | [Sibling directories (`siblings`)](build-output.md#sibling-directories-siblings) |
| `base` | string | none | repo | The trunk branch, seeded into the clone as `refs/remotes/origin/<base>`. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `build_output` | list of strings | none | repo | Extra gitignore directory patterns (each ending in `/`) that count as build output, beside the detected ones. | [How the patterns match](build-output.md#how-the-patterns-match) |
| `publish` | list of integers | none | repo | Ports (1-65535, each once) the repo's sessions publish, like `--publish`; the flag adds to this list. | [Previewing a session's port](environment.md#previewing-a-sessions-port) |
| `home_exclude` | list of strings | none | both | macOS VM route: HOME-relative directories left out of the stored `home.tar`; a `[repo]` list replaces the global one. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `home_seed` | list of tables | none | global | Host files and directories copied into the session's HOME at every session start. | [Owner config in HOME](owner-config.md#owner-config-in-home) |
| `home_seed.from` | string | none (required) | global | The host source: `~/PATH` or an absolute path, a file or a directory. | [Owner config in HOME](owner-config.md#owner-config-in-home) |
| `home_seed.to` | string | the source's own path below HOME | global | Where the entry lands, relative to the session's HOME; required for a source outside your home. | [Owner config in HOME](owner-config.md#owner-config-in-home) |

## Verify and import

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `accept_risky_paths` | list of strings | none | repo | Literal repo-relative paths whose changes `emu import` accepts although they would block it. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `block_paths` | list of strings | none | repo | Extra literal repo-relative paths whose changes block an import, like agent config. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `verify` | string | none | repo | The one command line `emu import` runs with `bash -c` against each imported branch, on the registry proxy only. | [Verifying imported branches](verify.md#verifying-imported-branches) |
| `verify_report` | string (`FORMAT:PATH`) | none | repo | The test report `verify` writes (format `junit`); `emu import` flags only failures new against the base. Needs `verify`. | [Comparing with the base's report](verify.md#comparing-with-the-bases-report) |
| `verify_timeout` | duration string | `30m` | repo | The verify command's time limit, from `5m` to `4h`. Needs `verify`. | [Verifying imported branches](verify.md#verifying-imported-branches) |
| `verify_allow` | list of strings | none | repo | Hosts the verify run also reaches through emu's proxy, besides the registry proxy. Needs `verify`. | [Verifying imported branches](verify.md#verifying-imported-branches) |
| `commit_hook` | string | none | repo | The command git's `pre-commit` hook runs in the session; advice, not a gate. | [Commit hooks in the session](review.md#commit-hooks-in-the-session) |
| `commit_msg_hook` | string | none | repo | The command git's `commit-msg` hook runs in the session, with the message file as `$1`. | [Commit hooks in the session](review.md#commit-hooks-in-the-session) |

## Landing and GitHub

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `push_remote` | string | none | repo | The git remote of the host repo that `emu land --push` pushes to; `--push` needs `push_repo` too. | [Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request) |
| `push_repo` | string (`owner/name`) | none | repo | The GitHub repository that remote's effective URLs must name, on `gh_host`. | [Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request) |
| `push_allow_ci_changes` | bool | `false` | repo | Lets `emu land --push` push changes to CI configuration. | [Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request) |
| `ci_paths` | list of strings | none | repo | Literal repo-relative paths that count as CI configuration besides `.github/workflows` and `.github/actions`. | [Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request) |
| `issues_repo` | string (`owner/name`) | none | repo | The GitHub tracker of `emu run --issue`, `--pr`, `--issues` and `emu outbox`; it may differ from the code's repository. | [The tracker and the host's `gh`](github-outbox.md#the-tracker-and-the-hosts-gh) |
| `allow_public_tracker` | bool | `false` | repo | Lets a `--yolo` or scheduled run stage a public `issues_repo`'s text outside `--net llm`. Without it, `--issue N` and a task's issues pass when an owner, member or collaborator wrote every issue and comment. | [The tracker and the host's `gh`](github-outbox.md#the-tracker-and-the-hosts-gh) |
| `gh_host` | string | `github.com` | global | The GitHub host the host's `gh` is pinned to (`GH_HOST`). | [The tracker and the host's `gh`](github-outbox.md#the-tracker-and-the-hosts-gh) |

## Images and toolchains

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `image` | string | none (the base image) | repo | The image extension, built with `emu build NAME`, that the repo's container sessions run. | [Image extensions](images.md#image-extensions) |

## Tasks and lead agents

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `task_net` | string | `llm` | repo | The egress profile (`llm` or `dev`) the repo's tasks start on; the `net` key does not apply to tasks and no caller can choose either. | [Tasks and unattended runs](policy-file.md#tasks-and-unattended-runs) |
| `task_yolo` | bool | `true` | repo | Runs the repo's tasks in the tool's no-prompt mode; `false` opts the repo out, and no caller can set it. | [Tasks and unattended runs](policy-file.md#tasks-and-unattended-runs) |
| `task_tools` | table of lists (`[repo."PATH".task_tools]`, `TOOL = ["model"]`) | none | repo | The tools, and per tool the models, `emu task start --tool` and `--model` may pick; with no list neither is accepted. A tool with `[]` runs on its own default model. | [Tasks and unattended runs](policy-file.md#tasks-and-unattended-runs) |
| `task_notify` | bool | `false` | both | Shows a macOS notification when a task's runner records `waiting`, `imported`, `refused` or `ended`; `quiet` does not apply. Reported as unsupported on Linux. No caller can set it. | [Notifications](../guides/delegated-tasks.md#notifications) |
| `machine_cap` | integer (1-16) | `2` | global | How many task sessions, schedule ticks and VMs run at once; a task start beyond it is refused or, with `--wait`, queued. | [Tasks and unattended runs](policy-file.md#tasks-and-unattended-runs) |
| `unattended_overrides` | list of strings | none (every override needs a terminal) | both | The security overrides that may run with nobody at a terminal: `allow` at the top of the file, `accept-risky` and `outbox` in a `[repo]` table; any other value or level is an error. | [Unattended use](../guides/unattended-use.md#unattended-use) |
| `quiet` | string (`HH:MM-HH:MM`) | none | global | A daily window in local time, which may wrap past midnight, in which scheduled runs skip their tick. | [Scheduled runs](../guides/scheduled-runs.md#scheduled-runs) |

## Credentials and MCP

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `provider_tools` | list of strings | none | repo | The provider-side tools (`web_search`, `web_fetch`, `code_execution`) the key forwarder lets through for the repo's held-key sessions. | [Allowing provider tools and betas](logging-in.md#allowing-provider-tools-and-betas) |
| `allow_betas` | list of strings | none | repo | Extra `anthropic-beta` values, each `name-YYYY-MM-DD`, the key forwarder lets through beyond its built-in list. | [Allowing provider tools and betas](logging-in.md#allowing-provider-tools-and-betas) |
| `mcp` | list of strings | none | repo | The `[mcp_server]` tables the repo's sessions get. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_dev` | bool | `false` | repo | Gives those servers to `--net dev` sessions too. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_pins` | table of tables of lists (`[repo."PATH".mcp_pins.SERVER]`, `ARG = ["value"]`) | none | repo | Binds a server's named arguments to 1-32 allowed values that the MCP gateway enforces on every call; the repo's `mcp` must name the server. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server` | table of tables (`[mcp_server.NAME]`) | none | global | A remote MCP server the host-held gateway serves; NAME is 1-32 of `a-z`, `0-9` and `-`. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.url` | string | none (required) | global | The server's URL: https, a host name, port 443, no user info, query or fragment. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.read` | list of strings | none | global | The exact tool names forwarded unconfirmed; a tool in none of `read`, `auto` and `write` is hidden. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.auto` | list of strings | none | global | Tools whose calls are forwarded within `auto_budget` and queue after it. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.write` | list of strings | none | global | Tools whose calls are never forwarded from the session; they queue for `emu mcp file`. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.auto_budget` | integer (1-1000) | `20` | global | The `auto` calls per session before they queue. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.issuer` | string | the issuer the server's resource metadata names | global | The OAuth issuer for `emu mcp login`: `https://HOST[/PATH]` with a host name. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.scopes` | list of strings | the server's challenge scope, else none | global | The OAuth scopes `emu mcp login` asks for; at most 32 scope tokens. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.unattended_writes` | bool | `false` | global | Lets `emu mcp file --yes` file this server's queued calls without a terminal. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.client_id` | string | none | global | A pre-registered OAuth client ID for the login. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `credential` | table of tables (`[credential.NAME]`) | none | global | A host credential for one HTTPS host that every repo's `--net dev` sessions use through the key forwarder without holding the token; at most 8 tables. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.host` | string | none (required) | global | The one exact host the forwarder sends to; not a provider's API host. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.source` | string | none (required) | global | The env-file variable that holds the value; not a provider key. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.header` | string | `Authorization` | global | The header that carries the value. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.scheme` | string | `Bearer ` for `Authorization`, else empty | global | The value's prefix in `header`. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.paths` | list of strings | `["/"]` | global | Path prefixes (ending in `/`) or exact paths the forwarder sends; `GET` and `HEAD` only. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.headers` | list of strings | none | global | Client headers forwarded beyond the built-in read set. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.url_env` | list of strings | none (at least one) | global | Session variables set to the forwarder's base URL. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential.token_env` | list of strings | none | global | Session variables set to the placeholder `emu-proxy-held`. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credentials` | list of strings | every `[credential]` table | repo | Narrows the credentials the repo's sessions get to a subset; `[]` for none. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |
| `credential_paths` | table of lists (`[repo."PATH".credential_paths]`, `NAME = ["/path/"]`) | the table's own `paths` | repo | Replaces a credential's paths with narrower ones; each must equal or lie under one of the table's paths. | [Host credentials (`[credential]`)](logging-in.md#host-credentials-credential) |

## VM and Linux route

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `route` | string | detected from the repo | repo | `container` or `macos`: replaces the detection of Apple-platform repos for a repo that mixes them with other code; `--force-linux` still wins for one run. | [Routes](running.md#routes) |
| `docker` | bool | `false` | repo | A Docker engine of its own for the repo's sessions and tasks; served by the Linux VM route only, refused elsewhere, and not with `route = "macos"`. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `verify_docker` | bool | `false` | repo | A Docker engine of its own for the repo's verify runs; needs `verify` (not `docker`); the same routes. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `docker_mem` | size string | the `mem` the repo's sessions get | repo | That engine's memory; needs `docker` or `verify_docker`. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `linux_vm_mem` | size string (at least `1g`) | half the host's memory | global | Caps the memory the Linux VMs (sessions, verify runs, build VMs) get at once, over every emu instance. | [Slots and the memory cap](linux-vm-route.md#slots-and-the-memory-cap) |
| `vm_dir` | string (absolute path) | none | global | The directory of the macOS VM images, on an APFS volume; the macOS VM commands refuse while it is unset. | [Required settings and pre-run checks](../apple.md#required-settings-and-pre-run-checks) |
| `vm_runtimes` | list of strings | the host's newest ready iOS runtime | global | The simulator runtimes the golden carries, each `"VERSION"` (iOS) or `"PLATFORM VERSION"` with PLATFORM `iOS`, `watchOS`, `tvOS` or `visionOS`. | [Simulator runtimes](../apple.md#simulator-runtimes) |
| `vm_tools` | list of tables (`[[vm_tools]]`) | none | global | The tools `emu vm golden provision` installs into the macOS VM golden, root-owned, one table per tool. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.name` | string | none (required) | global | The tool's name: lower-case for an archive, a package name for `npm` or `pip`, a package path for `go`; listed once. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.version` | string | none (required) | global | The exact version; a range or `latest` is refused. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.kind` | string | `archive` | global | How the tool is fetched: `archive`, `npm`, `pip` or `go`. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.url` | string | none (archive: required) | global | An archive's https download URL; only for an archive. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.sha256` | string | none (archive: required) | global | An archive's digest, 64 lower-case hex digits; only for an archive. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.bin` | list of strings | none (required) | global | The commands the tool puts on the agent's PATH: paths inside an archive, command names for `npm` or `pip`, the one command for `go`. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.check` | list of strings | `["--version"]`; none for `go` | global | The version probe's arguments; its output must contain the version. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.install_scripts` | bool | `false` | global | `npm` or `pip` only: lets the package's own install or build script run at provisioning; no dependency's script runs. | [macOS VM keys](policy-file.md#macos-vm-keys) |

## Other

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `repo` | table of tables (`[repo."/abs/path"]`) | none | global | One repo's overrides, keyed by the repo's absolute path, which emu matches against the repo's resolved root. It takes every key marked `repo` or `both` and no key marked `global`. | [How emu reads the file](policy-file.md#how-emu-reads-the-file) |
