# Policy keys

Every key `policy.toml` accepts, with type, default and scope. [Policy file](policy-file.md) explains the file:
location, precedence, `[repo]` tables, linked worktrees and `emu policy init`.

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

- **Scope:** `global` keys go at the top of the file, `repo` keys only in a `[repo."/abs/path"]` table, `both` in either
  (the repo's value wins, and an `emu run` flag wins over both). A key at the wrong level is an error.
- **Default** applies when nothing sets the key. `none` means no effect.
- A table-valued key has a row per sub-key, `KEY.SUBKEY`.
- [`emu policy show`](policy-file.md#checking-the-result-emu-policy-show) lists each setting by key name with its
  source; `env` pairs as `env.NAME`, each enabled `mcp_server` as `mcp`, each `[credential]` the repo gets as `credential`.

## Session limits

Each takes the same value as the `emu run` flag of the same name, checked the same way.

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `net` | string | `dev` | both | Egress profile: `llm` or `dev`. | [Options](running.md#options) |
| `mem` | size string | `6g`; on macOS less when [`vm_mem`](linux-vm-route.md#slots-and-the-memory-cap) is below 8 GiB | both | Session memory cap (m, g or t; bare is MiB). The macOS VM needs at least 4g. | [Options](running.md#options) |
| `shm` | size string | `1g` | both | `/dev/shm` size; not the macOS VM route. | [Resources](environment.md#session-environment-and-resources) |
| `cpus` | number | `3` | both | Session CPUs, above zero. | [Options](running.md#options) |
| `timeout` | duration string | `8h` | both | Session time limit, counted while the Mac is awake (s, m or h; bare is seconds), above zero. | [Options](running.md#options) |
| `idle_timeout` | duration string | `off` (`20m` for the run a schedule tick starts) | both | Ends a session with no tool output for this long; `"off"` disables. | [Idle timeout](running.md#idle-timeout) |
| `min_free` | size string | `10g` | both | Free-disk floor: below it sessions and container verify runs are stopped. A start also needs 4 GiB for each live session and itself. | [Disk](resource-limits.md#enforcement) |
| `max_build` | size string | `5g` | both | Warns at start when build output and HOME caches exceed this. | [Size warnings](build-output.md#size-warnings) |
| `max_home` | size string | `1g` | both | macOS VM route: warns at end when stored HOME is larger; `"0"` is off. | [Size warnings](build-output.md#size-warnings) |
| `tool` | string | none | both | Default tool: `claude`, `codex`, `gemini`, `omp` or `shell`. | [Defaults for `emu run`](policy-file.md#defaults-for-emu-run) |

## Network and allowlists

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `allow_dev` | list of strings | none | both | Extra exact hosts for `dev` sessions (macOS VM included). A `[repo]` value covers that repo alone, with no reload. | [Adding hosts](allowlist.md#adding-hosts), [Hosts for one repo](allowlist.md#hosts-for-one-repo) |
| `allow_llm` | list of strings | none | both | Extra exact hosts for both profiles and every tool. A `[repo]` value covers that repo alone. | [Adding hosts](allowlist.md#adding-hosts), [Hosts for one repo](allowlist.md#hosts-for-one-repo) |
| `allow_presets` | list of strings | none | repo | Host lists emu ships, for the repo's `dev` sessions. The one preset is `docs`: documentation hosts that take no uploads. | [Documentation hosts](allowlist.md#documentation-hosts-allow_presets) |
| `llm_registry` | bool | `false` | repo | `llm` sessions and tasks install packages through emu's registry proxy. The package names and versions they ask for reach the upstream registries, so an injected agent can send data out in them. | [Registries for llm sessions](allowlist.md#registries-for-llm-sessions) |

A `[repo]` table refuses hosts the read-only registry proxy or image route serves.

## Workspace and environment

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `env` | table of strings (`[repo."PATH".env]`, `NAME = "value"`) | none | repo | Literal non-secret pairs for that repo's sessions; secret-looking names and values are refused. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `include` | list of strings | none | repo | Paths copied in every run; `--include` adds to it. | [`include`](build-output.md#extra-paths-in-the-clone-include) |
| `context` | list of strings | none | repo | Untracked context, refreshed each session, git-ignored and never exported. | [`context`](build-output.md#agent-instructions-kept-out-of-git-context) |
| `siblings` | list of strings | none | repo | Sibling directories, copied read-only to the same relative place. | [`siblings`](build-output.md#sibling-directories-siblings) |
| `base` | string | none | repo | Trunk, seeded as `refs/remotes/origin/<base>`. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `host_git_identity` | bool | `false` | repo | A new clone commits with your `user.name` and `user.email` instead of `agent <agent@localhost>`. | [Commit author](session-contents.md#commit-author) |
| `seed_uncommitted` | bool | `false` | repo | A new clone also gets your uncommitted changes to tracked files, as with `--uncommitted`. | [Uncommitted changes](session-contents.md#uncommitted-changes) |
| `seed_depth` | integer (1 or more) | none | repo | A new clone gets this many commits of history instead of all of it. | [History depth](session-contents.md#history-depth) |
| `claude_login` | bool | `false` | repo | Your `emu run` claude sessions hold no key and use a `/login` made inside them, which can start work outside the sandbox. Tasks and scheduled runs keep the key. | [Claude logins](logging-in.md#claude-logins) |
| `raw_terminal` | bool | `false` | repo | Passes the tool's terminal output unfiltered, clipboard access included. | [Sessions at a terminal](running.md#what-the-tool-cannot-send-to-your-terminal) |
| `build_output` | list of strings | none | repo | Extra build-output directory patterns (ending in `/`). | [How the patterns match](build-output.md#how-the-patterns-match) |
| `publish` | list of integers | none | repo | Published ports (1-65535, each once); `--publish` adds to it. | [Port preview](environment.md#previewing-a-sessions-port) |
| `home_exclude` | list of strings | none | both | macOS VM route: directories left out of `home.tar`; `[repo]` replaces global. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `home_seed` | list of tables | none | global | Host files copied into HOME at every start. | [Owner config](owner-config.md#owner-config-in-home) |
| `home_seed.from` | string | none (required) | global | The host source: `~/PATH` or an absolute path, a file or a directory. | [Owner config](owner-config.md#owner-config-in-home) |
| `home_seed.to` | string | the source's own path below HOME | global | Destination below HOME; required for sources outside your home. | [Owner config](owner-config.md#owner-config-in-home) |
| `transcript_max_age` | age string (`30d`, `12h`) | none (kept forever) | global | `emu gc --delete` deletes the files of archived transcripts older than this. A quarantined repo keeps them. | [Transcript age limit](session-record.md#keeping-transcripts-for-a-limited-time) |

## Verify and import

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `accept_risky_paths` | list of strings | none | repo | Paths whose changes import accepts although they would block. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `block_paths` | list of strings | none | repo | Extra paths whose changes block an import. | [Repo-only keys](policy-file.md#repo-only-keys) |
| `acknowledged_secrets` | list of strings (`COMMIT:PATH:RULE:LINE`) | none | repo | Secret findings you reviewed, which no longer block an import, a new clone or a sync. | [Acknowledging a finding](import-controls.md#acknowledging-a-finding) |
| `verify` | string | none | repo | Command `emu import` runs on each branch, registry proxy only. | [Verify](verify.md#verifying-imported-branches) |
| `verify_report` | string (`FORMAT:PATH`) | none | repo | `junit` test report; only failures new against the base are flagged. Needs `verify`. | [Base report](verify.md#comparing-with-the-bases-report) |
| `verify_timeout` | duration string | `30m` | repo | Verify time limit, `5m` to `4h`. Needs `verify`. | [Verify](verify.md#verifying-imported-branches) |
| `verify_allow` | list of strings | none | repo | Extra hosts for the verify run. Needs `verify`. | [Verify](verify.md#verifying-imported-branches) |
| `commit_hook` | string | none | repo | Session `pre-commit` command; advice only. | [Commit hooks](review.md#commit-hooks-in-the-session) |
| `commit_msg_hook` | string | none | repo | Session `commit-msg` command; `$1` is the message file. | [Commit hooks](review.md#commit-hooks-in-the-session) |

## Landing and GitHub

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `push_remote` | string | none | repo | Remote for `emu land --push`; needs `push_repo`. | [Pushing](landing.md#pushing-a-commit-for-a-pull-request) |
| `push_repo` | string (`owner/name`) | none | repo | Repository the remote's effective URLs must name, on `gh_host`. | [Pushing](landing.md#pushing-a-commit-for-a-pull-request) |
| `push_allow_ci_changes` | bool | `false` | repo | Lets `emu land --push` push changes to CI configuration. | [Pushing](landing.md#pushing-a-commit-for-a-pull-request) |
| `ci_paths` | list of strings | none | repo | CI configuration besides `.github/workflows` and `.github/actions`. | [Pushing](landing.md#pushing-a-commit-for-a-pull-request) |
| `issues_repo` | string (`owner/name`) | none | repo | Tracker for `--issue`, `--pr`, `--issues` and `emu outbox`. | [Tracker](github-outbox.md#the-tracker-and-the-hosts-gh) |
| `allow_public_tracker` | bool | `false` | repo | Lets `--yolo` runs, tasks and scheduled runs stage a public tracker's text outside `--net llm`, or on it when something widens the session, such as `allow_llm`. | [Tracker](github-outbox.md#the-tracker-and-the-hosts-gh) |
| `gh_host` | string | `github.com` | global | GitHub host the host's `gh` is pinned to. | [Tracker](github-outbox.md#the-tracker-and-the-hosts-gh) |

## Images and toolchains

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `cli_match` | string | `ask` | global | `keep` stops `emu run` from comparing the host's agent CLI version with the session's. | [What emu run asks](cli-match.md#what-emu-run-asks) |
| `apt` | list of strings | none | repo | Debian packages for container sessions, in an image emu builds. Not with `image`. | [Debian packages](images.md#debian-packages-apt) |
| `image` | string | none (the base image) | repo | Image extension (`emu build NAME`) for container sessions. | [Image extensions](images.md#image-extensions) |

## Tasks and lead agents

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `task_net` | string | `llm` | repo | Task egress profile (`llm` or `dev`); `net` does not apply. | [Tasks](policy-file.md#tasks-and-unattended-runs) |
| `task_yolo` | bool | `true` | repo | Tasks run in no-prompt mode; no caller can set it. A codex task in a Linux session needs it. | [Tasks](policy-file.md#tasks-and-unattended-runs) |
| `task_verify_retries` | integer (0-5) | `0` | repo | Sessions a task may resume to fix a failed `verify`; needs `verify`. | [Sending a failed verify back](delegated-tasks.md#sending-a-failed-verify-back) |
| `task_tools` | table of lists (`[repo."PATH".task_tools]`, `TOOL = ["model"]`) | none | repo | Tools and models a task start may pick; none without it. `[]` means the default model. | [Tasks](policy-file.md#tasks-and-unattended-runs) |
| `task_notify` | bool | `false` | both | macOS notification when a task waits, imports, is refused or ends. | [Notifications](delegated-tasks.md#notifications) |
| `machine_cap` | integer (1-16) | `2` | global | Concurrent task sessions and schedule ticks. | [Tasks](policy-file.md#tasks-and-unattended-runs) |
| `unattended_overrides` | list of strings | none (every override needs a terminal) | both | Overrides allowed without a terminal: `allow` (global), `accept-risky` (repo, covers blocked paths only) and `outbox` (repo). | [Unattended use](../guides/unattended-use.md#unattended-use) |
| `quiet` | string (`HH:MM-HH:MM`) | none | global | Daily local-time window (may wrap) in which scheduled runs skip. | [Scheduled runs](../guides/scheduled-runs.md#scheduled-runs) |

## Credentials and MCP

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `provider_tools` | list of strings | none | repo | Provider-side tools (`web_search`, `web_fetch`, `code_execution`) the key forwarder lets through for held-key sessions. | [Provider tools](logging-in.md#allowing-provider-tools-and-betas) |
| `allow_betas` | list of strings | none | repo | Extra `anthropic-beta` values (`name-YYYY-MM-DD`) the forwarder lets through. | [Provider tools](logging-in.md#allowing-provider-tools-and-betas) |
| `mcp` | list of strings | none | repo | `[mcp_server]` tables the repo's sessions get. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_dev` | bool | `false` | repo | Gives those servers to `--net dev` sessions too. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_pins` | table of tables of lists (`[repo."PATH".mcp_pins.SERVER]`, `ARG = ["value"]`) | none | repo | Binds arguments to 1-32 allowed values, enforced on every call; `mcp` must name the server. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server` | table of tables (`[mcp_server.NAME]`) | none | global | Remote MCP server; NAME is 1-32 of `a-z`, `0-9`, `-`. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.url` | string | none (required) | global | https URL: host name, port 443, no user info, query or fragment. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.read` | list of strings | none | global | Tools forwarded unconfirmed; tools in no list are hidden. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.auto` | list of strings | none | global | Forwarded within `auto_budget`, then queued. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.write` | list of strings | none | global | Never forwarded; queued for `emu mcp file`. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.auto_budget` | integer (1-1000) | `20` | global | The `auto` calls per session before they queue. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.issuer` | string | the issuer the server's resource metadata names | global | The OAuth issuer for `emu mcp login`: `https://HOST[/PATH]` with a host name. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.scopes` | list of strings | the server's challenge scope, else none | global | The OAuth scopes `emu mcp login` asks for; at most 32 scope tokens. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.unattended_writes` | bool | `false` | global | Lets `emu mcp file --yes` file this server's queued calls without a terminal. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp_server.client_id` | string | none | global | A pre-registered OAuth client ID for the login. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `credential` | table of tables (`[credential.NAME]`) | none | global | Host credential for one HTTPS host, used without holding the token by the `--net dev` sessions of repos that list it in `credentials`; at most 8. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.kind` | string | none | global | `git` fetches git repositories, `npm` and `pypi` install packages; without it the table serves `GET` and `HEAD`. | [Private git](logging-in.md#private-git-repositories-kind--git), [Private registries](logging-in.md#private-npm-and-python-registries-kind--npm-kind--pypi) |
| `credential.index` | string | `/` for `npm`, `/simple/` for `pypi` | global | With `kind = "npm"` or `"pypi"`: the path of the registry's index, ending in `/`. | [Private registries](logging-in.md#private-npm-and-python-registries-kind--npm-kind--pypi) |
| `credential.scopes` | list of strings | none (required with `kind = "npm"`) | global | The npm scopes the session installs from the registry, such as `@acme`. | [Private registries](logging-in.md#private-npm-and-python-registries-kind--npm-kind--pypi) |
| `credential.user` | string | `x-access-token` for `git`, `__token__` for `pypi`, none for `npm` | global | With a `kind`: the user name sent with the token. An `npm` token without one is a bearer token. | [Private git](logging-in.md#private-git-repositories-kind--git) |
| `credential.host` | string | none (required) | global | The one exact host the forwarder sends to; not a provider's API host. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.source` | string | none (required) | global | The env-file variable that holds the value; not a provider key. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.header` | string | `Authorization` | global | The header that carries the value. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.scheme` | string | `Bearer ` for `Authorization`, else empty | global | The value's prefix in `header`. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.paths` | list of strings | none (required) | global | Path prefixes (ending in `/`) or exact paths the forwarder sends; `GET` and `HEAD` only. With `kind = "git"`: the repositories it fetches. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.headers` | list of strings | none | global | Client headers forwarded beyond the built-in read set. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.url_env` | list of strings | none (at least one, except with `kind = "git"` or `"npm"`) | global | Session variables set to the forwarder's base URL. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential.token_env` | list of strings | none | global | Session variables set to the placeholder `emu-proxy-held`. | [Credentials](logging-in.md#host-credentials-credential) |
| `credentials` | list of strings | none | repo | The `[credential]` tables the repo's sessions get. | [Credentials](logging-in.md#host-credentials-credential) |
| `credential_paths` | table of lists (`[repo."PATH".credential_paths]`, `NAME = ["/path/"]`) | the table's own `paths` | repo | Narrower paths, each equal to or under the table's. | [Credentials](logging-in.md#host-credentials-credential) |

## VM and Linux route

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `route` | string | detected from the repo | repo | `container` or `macos`, replacing Apple detection; `--force-linux` still wins. | [Routes](running.md#routes) |
| `docker` | bool | `false` | repo | Docker engine for sessions and tasks; Linux VM route only; refused with `route = "macos"`. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `verify_docker` | bool | `false` | repo | Docker engine for verify runs; needs `verify`; same routes. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `docker_mem` | size string | the `mem` the repo's sessions get | repo | Engine memory; needs one of those. | [Docker in a session](linux-vm-route.md#docker-in-a-session) |
| `services` | table of tables (`[repo."PATH".services.NAME]`) | none | repo | Containers the engine runs before the tool or the verify command starts; NAME is 1-32 of `a-z`, `0-9`, `-`; at most 8. Needs `docker` or `verify_docker`. | [Services](linux-vm-route.md#services-a-repo-declares) |
| `services.image` | string | none (required) | repo | The image reference, such as `redis:8`. | [Services](linux-vm-route.md#services-a-repo-declares) |
| `services.port` | integer (1024-65535) | none (required) | repo | The port the service listens on, published at the same port of `127.0.0.1`. | [Services](linux-vm-route.md#services-a-repo-declares) |
| `services.env` | table of strings | none | repo | The service's environment. Not for secrets. | [Services](linux-vm-route.md#services-a-repo-declares) |
| `services.ready` | string | none (its port is asked) | repo | A shell command that succeeds in the service's container once it is ready. | [Services](linux-vm-route.md#services-a-repo-declares) |
| `container_runtime` | string (a name `docker info` lists) | Docker's default | global | The Docker runtime of a Linux host's session, verify and helper containers. `emu run` refuses one that Docker does not list. macOS ignores it. | [Container runtime](resource-limits.md#container-runtime) |
| `vm_mem` | size string (at least `1g`) | half the host's memory | global | Memory cap over all macOS, Linux and proxy VMs of every instance. A value above the host's memory gives a warning. | [Slots](linux-vm-route.md#slots-and-the-memory-cap) |
| `vm_dir` | string (absolute path) | `~/.local/share/emu/vm` (`emu-NAME` for an instance NAME) | global | APFS directory for the VM images. emu makes the default itself, mode 700. | [Settings](../apple.md#required-settings-and-pre-run-checks) |
| `vm_runtimes` | list of strings | the host's newest ready iOS runtime | global | Golden simulator runtimes, `"VERSION"` (iOS) or `"PLATFORM VERSION"`. | [Simulator runtimes](../apple.md#simulator-runtimes) |
| `vm_tools` | list of tables (`[[vm_tools]]`) | none | global | Tools installed root-owned into the macOS VM golden. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.name` | string | none (required) | global | The tool's name: lower-case for an archive, a package name for `npm` or `pip`, a package path for `go`; no `..`; listed once. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.version` | string | none (required) | global | The exact version; a range, `latest` or `..` is refused. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.kind` | string | `archive` | global | How the tool is fetched: `archive`, `npm`, `pip` or `go`. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.url` | string | none (archive: required) | global | An archive's https download URL; only for an archive. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.sha256` | string | none (archive: required) | global | An archive's digest, 64 lower-case hex digits; only for an archive. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.bin` | list of strings | none (required) | global | The commands the tool puts on the agent's PATH: paths inside an archive, command names for `npm` or `pip`, the one command for `go`. Letters, digits and `@ . _ + - /` only; no `..` and no leading `-` or `/`. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.check` | list of strings | `["--version"]`; none for `go` | global | The version probe's arguments; its output must contain the version. | [macOS VM keys](policy-file.md#macos-vm-keys) |
| `vm_tools.install_scripts` | bool | `false` | global | `npm` or `pip` only: lets the package's own install or build script run at provisioning; no dependency's script runs. | [macOS VM keys](policy-file.md#macos-vm-keys) |

## Other

| Key | Type | Default | Scope | What it does | Details |
|---|---|---|---|---|---|
| `repo` | table of tables (`[repo."/abs/path"]`) | none | global | One repo's overrides by absolute path, matched against its resolved root. | [How emu reads the file](policy-file.md#how-emu-reads-the-file) |
