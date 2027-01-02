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

`emu policy init` writes a starter file with every default commented out at its real value. It never overwrites an existing `policy.toml`, a symlink included. `emu policy show` names the file, or says `no policy file; defaults`.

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
transcript_max_age = "90d"      # emu gc --delete deletes archived transcripts older than this; global only; default: kept forever
machine_cap = 2                 # task sessions and schedule ticks at once; global only
task_notify = true              # notify (macOS) when a task waits, imports, is refused or ends; global or [repo]
vm_mem = "24g"                  # memory all VMs (macOS, Linux, proxy) get at once, every instance's; global only
container_runtime = "runsc"     # Linux host: the Docker runtime sessions run in; default Docker's own; global only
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
seed_uncommitted = true                  # a new clone also gets uncommitted changes to tracked files; default false; repo only
seed_depth = 50                          # a new clone gets this many commits of history; default all of it; repo only
host_git_identity = true                 # a new clone commits with your git identity; default false; repo only
allow_presets = ["docs"]                 # documentation hosts emu ships, for this repo's dev sessions; default none; repo only
llm_registry = true                      # llm sessions reach the registry proxy, a slow channel out; default false; repo only
claude_login = true                      # claude may use /login; it can start work outside the sandbox; default false; repo only
raw_terminal = true                      # the tool's terminal output unfiltered, clipboard copy included; default false; repo only
build_output = ["/output/", "/.venv/"]   # more build output; repo only
accept_risky_paths = ["AGENTS.md", ".agents/", ".raven/"]   # emu import lets changes to these through; repo only
acknowledged_secrets = ["<40 hex digits>:testdata/sample.pem:private-key:1"]   # secret findings you reviewed, as the import report or a refused start prints them; repo only
unattended_overrides = ["accept-risky", "outbox"]   # import --accept-risky (never --accept-secrets), outbox --file --yes without a terminal
issues_repo = "owner/tracker"            # GitHub tracker of --issue/--pr/--issues and emu outbox; repo only
allow_public_tracker = true              # a --yolo or scheduled run may stage a public tracker's text outside --net llm, or on it when something widens the session; repo only
gh_host = "github.example.com"           # the GitHub host the host's gh is pinned to; global only, default github.com
image = "web-test"                       # sessions run emu-web-test:latest; repo only, container and Linux VM routes
# apt = ["libasound2-dev"]               # instead of image: Debian packages in an image emu builds; repo only, same routes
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
services.redis = { image = "redis:8", port = 6379, ready = "redis-cli ping" }   # runs in that engine before the tool starts; repo only, needs docker or verify_docker
allow_dev = ["repo.spring.io"]           # extra hosts for this repo's dev sessions alone; no reload needed
mcp = ["tracker"]                        # the [mcp_server] tables this repo's sessions get; repo only
task_net = "dev"                         # the profile of the repo's tasks (emu task start); default llm; repo only
task_yolo = false                        # the repo's tasks run the tool without its no-prompt mode; default true; repo only
task_verify_retries = 1                  # sessions a task may resume to fix a failed verify; default 0; repo only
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
- A `[repo."ABS PATH"]` table applies to one repo. The path is absolute and matched against the repo's resolved root, so symlinked paths match.
- Write the path in the letter case of the directory's name on disk. On a case-insensitive volume, the macOS default, another case fails the load, and the error gives the spelling to use.
- Unknown keys, keys at the wrong level (such as `vm_dir` in a `[repo]` table) and invalid values are errors naming the table and key.
- Loading fails on a `[repo]` table whose path is missing or not a directory (an unmounted volume included), so every interactive command fails until you fix it. It also fails on two tables naming one directory.
- A `[repo]` table whose directory is not the root of a git repo, such as the directory above a repo or one inside it, applies to no session. Each command that reads the file warns about it once, on stderr. A linked worktree's root counts as a root.
- A schedule's tick (its `emu run` and `emu import`) reads only its repo's table (with its main repo's, for a linked worktree) and the global keys, so another repo's faulty table does not stop it.
- `emu policy show` says in one line when tables exist and none matches the repo.
- A linked worktree (`git worktree add`) without its own table uses its main repo's, every key included, in `emu run`, `policy show`, import, `ls`, `rm`, `gc`, `clean`, `sync`, review and schedules. It still has its own workspace.
  - It matches only when its `.git` is a file, `git rev-parse --git-common-dir` there resolves (symlinks followed) to exactly `<table path>/.git`, and `git worktree list` in that repo names it. A directory whose `.git` file merely claims a configured repo gets no table.
  - `include`, `context` and `siblings` are relative to the worktree's root, which lacks the main checkout's untracked files.
  - `emu policy show` there adds `# policy [repo] settings come from [repo."<main>"] (via worktree of <main>)`.

## Defaults for `emu run`

- `net`, `mem`, `shm`, `cpus`, `timeout`, `idle_timeout`, `min_free`, `max_build`, `max_home` and `tool` take the values of the matching `emu run` flags, checked the same way ([policy keys](policy-keys.md#session-limits)).
- With `tool` set, `emu run`'s tool argument is optional. A lone argument that is not a tool name is then the repo: `emu run ~/path/to/repo`.
- [Running sessions](running.md#options) lists the flags with no policy key.

## Repo-only keys

A key marked `repo` in [policy keys](policy-keys.md) is an error at the top level. In a `[repo]` table it must come before the `.env` sub-table.

- `env` (only `[repo."ABS PATH".env]`, never global) passes literal, non-secret `NAME = "value"` pairs into that repo's sessions and no other repo's. `emu policy show` lists them as `env.NAME`. An entry is refused when:
  - the name contains `KEY`, `TOKEN`, `SECRET`, `PASSWORD` or `CREDENTIAL` (any case);
  - the value looks like a token (`sk-…`, GitHub `ghp_`/`github_pat_`, Slack `xox*-`, AWS `AKIA…`, Google `AIza…`, a JWT, or a PEM private key);
  - the name is not a variable name;
  - the name is a provider key or one emu sets itself (`EMU_*`, `TERM`, `LANG`, the proxy variables, `CARGO_BUILD_JOBS`, …);
  - the name would point a Docker client or Testcontainers at an engine: `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, or anything starting `TESTCONTAINERS_` (as `GIT_CONFIG_*` is refused). `DOCKER_BUILDKIT` and other names are allowed.

  The rule guards against mistakes; it is not a scanner. Keep real secret files (`.env`, `.env.keys`, decryption keys) out of sessions: start from a tracked placeholder (`cp .env.example .env`) and put only non-secret overrides in `env`.
- A name in `env` equal to any policy key (any case) is refused with `NAME is a policy key; it must come before the [..env] table`, since TOML puts every line after the header into that table.
- `include`, `context` and `build_output`: see [Build output and caches](build-output.md). `provider_tools` and `allow_betas`: see [Logging in](logging-in.md#allowing-provider-tools-and-betas).
- `base` is a branch name. The first seed, `--fresh` and `emu sync` bundle it too, as `refs/remotes/origin/<base>` in the clone, with no remote. Without it, a task's seed bundles the branch `origin/HEAD` names (see [the task seed](delegated-tasks.md#what-the-workspace-is-seeded-with)).
  - Export (`--branches`) never carries it, `emu import` writes no ref for it, and `ls`/`rm`/`gc` never count its commits as unimported work.
  - A base the host lacks is an error. A detached seed stays detached.
- `host_git_identity` (default `false`) gives the clone your `user.name` and `user.email`, as git reads them in the host repo.
  - Without it a session commits as `agent <agent@localhost>`, and imported commits carry that author ([Commit author](session-contents.md#commit-author)).
  - It applies at the first seed and with `--fresh`. An existing workspace keeps its identity.
- `allow_presets` lists the host lists emu ships that the repo's `dev` sessions reach. The one preset is `docs`: see [Documentation hosts](allowlist.md#documentation-hosts-allow_presets).
- `seed_uncommitted` (default `false`) seeds a new clone as `emu run --uncommitted` does ([Uncommitted changes](session-contents.md#uncommitted-changes)). A run with `--branch` and a task clone commits only.
- `seed_depth` (unset: the whole history) gives a new clone the last N commits, N at least 1 ([History depth](session-contents.md#history-depth)). An existing workspace keeps its history until `--fresh`.
- `llm_registry` (default `false`) gives the repo's `llm` sessions and tasks the read-only registry proxy and nothing else. It opens a channel out: see [Registries for llm sessions](allowlist.md#registries-for-llm-sessions).
- `claude_login` (default `false`): without it a claude session needs a held key, and one whose HOME holds a login is refused. With it, the sessions you start with `emu run` hold no key and use their own login. See [Claude logins](logging-in.md#claude-logins).
- `raw_terminal` (default `false`) turns off the filter on what a tool sends to your terminal, redirected sessions included, for a tool that needs clipboard copy: see [What the tool cannot send to your terminal](running.md#what-the-tool-cannot-send-to-your-terminal).
- `accept_risky_paths` names paths whose changes `emu import` accepts although they would block it: git hooks, git checkout config (`.gitattributes`, `.lfsconfig`, `.gitmodules`), agent config, `.env` files and editor config (see [Reviewing imported work](review.md)).
  - Entries are literal repo-relative paths: no `*`, `?`, `[`, `\`, leading `/`, empty, `.` or `..` component, nothing under `.git`. A trailing `/` is optional.
  - They compare case-insensitively and cover the path and everything below. Another Unicode spelling (a ligature, a decomposed accent) is not accepted by the plain entry, although `block_paths` and `context` match it.
  - The most specific path wins. These, at any depth, stay blocked unless an entry reaches the path or below: `.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`, `.claude/settings.json`, `.claude/settings.local.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/mcp.json`, `.vscode/tasks.json`, `.zed/tasks.json`, `.zed/settings.json`, `.devcontainer/devcontainer.json`, `.devcontainer.json`, `opencode.json`, `opencode.jsonc`, `.aider.conf.yml`, `.mcp.json`, `mcp.json`, `.pre-commit-config.yaml` and the lefthook files. So `.raven/` accepts `.raven/skills/x.md` but not `.raven/git-hooks/pre-commit`.
- `block_paths` adds paths that block an import, with the same entry checks, compared case-insensitively, each covering everything below. They and the `context` paths also match other Unicode spellings, as macOS does; names differing only in non-ASCII letters may both match.
  - A change there blocks with `block_paths <entry>`. A deeper `accept_risky_paths` entry still accepts below it. `emu policy show` lists the key.
  - Built-in lists already block agent config (`.omp/`, `.opencode/`, `opencode.json`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.continue/`, `.roo/`, `.aider.conf.yml`, `AGENTS.override.md`, `.github/copilot-instructions.md`) and editor config (`.zed/`, `.idea/`, `.devcontainer/`). A root `.env` or `.env.*` blocks as an environment file host tools load; `.envrc` is only listed for review.
- `acknowledged_secrets` lists secret findings you reviewed, which then do not block an import ([Acknowledging a finding](import-controls.md#acknowledging-a-finding)) or refuse a new clone or a sync ([Secret scan of the history](session-contents.md#secret-scan-of-the-history)).
  - An entry is `COMMIT:PATH:RULE:LINE`: the full 40-digit commit in lower case, the path, the rule and the line. Any other form is an error.
  - An entry matches exactly. There are no globs, and letter case counts.
- `issues_repo` (`owner/name`, may differ from the code's repository) and `allow_public_tracker` (default `false`): see [GitHub issues and the outbox](github-outbox.md#the-tracker-and-the-hosts-gh).
- `push_remote`, `push_repo`, `push_allow_ci_changes` and `ci_paths` belong to `emu land --push` ([Pushing a commit for a pull request](landing.md#pushing-a-commit-for-a-pull-request)).
  - `push_remote` is a remote of the host repo (letters, digits, `.`, `_`, `-`); `push_repo` is `owner/name`. `--push` refuses unless both are set, and `task_land_request` offers the push step only then.
  - `ci_paths` entries are literal paths checked as `block_paths` entries are, covering everything below, matched in any case and Unicode spelling. `push_allow_ci_changes` defaults to `false`.
  - emu does not read workflows to find what they run. A local action outside `.github/actions` (`uses: ./tools/action`, or `uses: ./` with a root `action.yml`), a script a workflow `run:`s and the files they run count as CI configuration only when listed: `ci_paths = ["tools/action", "action.yml", "dist", "scripts/ci.sh"]`. Unlisted changes are pushed like other branch code the workflows run, with their job's access; triggers, branch filters, permissions and secrets stay those of workflow files a push may not change. List a path to read its changes before they are pushed.
- `image` names an extension built with `emu build NAME` ([Adding a toolchain](images.md#adding-a-toolchain)).
- `apt` lists Debian packages that emu builds into an image for the repo ([Debian packages](images.md#debian-packages-apt)).
  - An entry is a package name alone: lower-case letters, digits, `+`, `-` and `.`. A version, an architecture, an option or a trailing `-` is an error, before anything is built.
  - `apt` and `image` together are an error.
- `publish` lists ports (1-65535, each once) that sessions publish as `--publish` does ([Previewing a session's port](environment.md#previewing-a-sessions-port)). Policy may set it because publishing is inbound only and grants the agent nothing.
- `route` is `container` or `macos`, anything else an error. It replaces Apple-platform detection (`Package.swift`, Xcode projects, XcodeGen) for a mixed repo such as emu itself (Go plus `vm/Package.swift`). Pinned to `container`, every command takes that route, so the workspace never splits across routes. See [Routes](running.md#routes).
- `docker`, `verify_docker` (booleans, default `false`) and `docker_mem` (a size; needs one of them) give the repo its own Docker engine: for sessions and tasks, for verify runs (needs `verify`, not `docker`), and that engine's memory, default the sessions' `mem`, added to the VM's ([design/docker-tests.md](../design/docker-tests.md), section 7). A task inherits them; its caller cannot set or clear them.
  - Neither switch goes with `route = "macos"`.
  - Only the Linux VM route (the Linux route on macOS) serves them ([Docker in a session](linux-vm-route.md#docker-in-a-session)). Elsewhere a run with a switch on is refused: `emu run`, tasks and schedules stop before anything is copied, and `emu import` and `emu verify` report verify as not run with the refusal as the reason. A Linux host has no isolated engine (the engine would share the host kernel) and no reaper to stop it at its deadline; the macOS VM route has none at all. Remove the key to run without Docker.
  - `emu policy show` lists a switch that is on as `true`, or `true (refused: only the Linux VM route has an engine)`, and `docker_mem` when set or its default (`6g (as mem)`) when a switch is on.
- `services` declares containers that emu starts in that Docker engine, before the tool and before the verify command. It needs `docker` or `verify_docker`. See [Services a repo declares](linux-vm-route.md#services-a-repo-declares).
  - The environment values are policy text. They are no place for a secret: every session of the repo can read them, and `emu policy show` prints them. A value that looks like a token is refused.
- `verify` and the `verify_report`, `verify_timeout` and `verify_allow` keys (all need `verify`): see [Verifying imported branches](verify.md#verifying-imported-branches) and [Comparing with the base's report](verify.md#comparing-with-the-bases-report).
  - `verify` is one non-empty `bash -c` line with no NUL, newline or control character other than tab, read only from the host's policy file, so a branch can't choose its judge.
  - `verify_timeout` is `5m` to `4h` (`90m`, `2h`, or seconds), default 30m, for `emu import`, `emu verify` and the session's `emu-verify` on both routes. `emu policy show` lists the default when unset.
  - `verify_allow` hosts are checked as a `[repo]` table's `allow_dev` is.
- `commit_hook` and `commit_msg_hook` are one line each, checked as `verify` is ([Commit hooks in the session](review.md#commit-hooks-in-the-session)).
- `mcp`, `mcp_dev` and `mcp_pins`: see [MCP servers](mcp-servers.md). `credentials` and `credential_paths`: see [Host credentials](logging-in.md#host-credentials-credential). `task_net`, `task_yolo` and `task_tools`: see [Tasks and unattended runs](#tasks-and-unattended-runs).

`allow_dev` and `allow_llm` work at both levels: top-level hosts apply to every session, `[repo]` hosts to that repo's sessions alone, on both routes. A `[repo]` table refuses registry hosts the read-only registry proxy or image route serves; the top-level keys take them with a warning. See [Adding hosts](allowlist.md#adding-hosts) and [Hosts for one repo](allowlist.md#hosts-for-one-repo).

## Global-only keys

Each is an error inside a `[repo]` table.

- `home_seed`: host files and directories copied into the session's HOME at every start ([Owner config in HOME](owner-config.md)). While it is unset, an attended `emu run` [offers to add it](owner-config.md#the-offer-at-the-first-attended-run) once.
- `mcp_server.NAME`: a remote MCP server for the gateway, enabled per repo with `mcp`, `mcp_dev` and `mcp_pins` ([MCP servers in a session](mcp-servers.md)).
- `credential.NAME`: a host credential for the paths its required `paths` key lists. Only the `--net dev` sessions of a repo whose `credentials` names it use it, through the key forwarder; `credential_paths` narrows the paths ([Host credentials](logging-in.md#host-credentials-credential)).
- `quiet = "HH:MM-HH:MM"`: a daily local-time window where scheduled runs skip their tick ([Scheduled runs](../guides/scheduled-runs.md)). It may wrap past midnight; the start is inside, the end is not. `emu policy show` prints `quiet 22:00-07:00 # policy` or `(none)`.
- `transcript_max_age` is an age such as `90d` or `12h`; zero, a negative or any other value is an error ([Keeping transcripts for a limited time](session-record.md#keeping-transcripts-for-a-limited-time)). Unset keeps transcripts forever, and `emu policy show` prints `(unset: kept forever)`.
- `gh_host` defaults to `github.com` ([GitHub issues and the outbox](github-outbox.md)).
- `cli_match = "ask" | "keep"` (default `"ask"`): `"keep"` runs sessions on their own agent CLI version without checking the host's ([Matching the host's agent CLI versions](cli-match.md#what-emu-run-asks)).

## Tasks and unattended runs

- `machine_cap` (global, 1 to 16, default 2): limits tasks and schedule ticks running at once ([Machine cap](delegated-tasks.md#machine-cap)). Interactive sessions and VMs do not count.
- `vm_mem` (global, at least `1g`, default half the host's memory) caps the memory of all macOS, Linux and proxy VMs together ([Slots and the memory cap](linux-vm-route.md#slots-and-the-memory-cap)). Its old name `linux_vm_mem` is an error.
- `container_runtime` (global, default Docker's own): the Docker runtime of a Linux host's session, verify and helper containers ([Container runtime](resource-limits.md#container-runtime)). `emu policy show` prints `(unset: Docker's default)` without it.
- `task_net` (repo, `llm` or `dev`, default `llm`), `task_yolo` (repo, boolean, **default true**) and `task_tools` (repo): see [What a session runs](delegated-tasks.md#what-a-session-runs) and [Tool and model](delegated-tasks.md#tool-and-model). `net` does not apply to tasks, and no caller can set any of these.
- `task_verify_retries` (repo, 0 to 5, default 0, needs `verify`): see [Sending a failed verify back](delegated-tasks.md#sending-a-failed-verify-back). No caller of a task can set it.
- `task_notify` (global or repo, default `false`; the repo wins, so it can turn the global one off): see [Notifications](delegated-tasks.md#notifications). On Linux `emu policy show` marks it `true (unsupported: notifications need macOS)`.
- `emu policy show` prints `task_net llm # default`, `task_yolo true # default`, `task_verify_retries 0 # default`, `machine_cap 2 # default`, `task_notify false # default`.
- `emu doctor --task REPO` checks a repo's task setup ([Running tasks for a repo](host-agents.md#running-tasks-for-a-repo)).
- `unattended_overrides` lists overrides that may run with no person at a terminal (stdin or stdout not a terminal, or `--no-input`). Unset, all need one.
  - Global: `allow` (`emu denied --allow --yes`). `[repo]`: `accept-risky` (`emu import --accept-risky`) and `outbox` (`emu outbox --file --yes`). Other values or levels are errors, `accept-secrets` included: `emu import --accept-secrets` always needs a terminal.
  - `emu policy show` prints both lists (`unattended_overrides allow # policy`), or `(none: every override needs a terminal) # default`.
  - Naming one lets a lead agent or script take that step with nobody reviewing ([Lead agents](../security.md#lead-agents)).

## macOS VM keys

- `home_exclude` (global or `[repo]`, a repo list replacing the global, empty by default; `[]` lists none) lists HOME-relative directories left out of the stored `home.tar`.
  - macOS VM route only; the container route ignores it silently. `emu policy show` marks it `(macOS VM route only)`.
  - A listed directory is neither stored nor pushed into the next guest, but exists inside the running guest, so a cache is downloaded again each session. The bytes never cross ssh; the host reader still refuses sparse entries and entries larger than the tar.
  - A directory already in `home.tar` is restored once, then dropped. Removing the key does not bring it back.
  - Entries are literal clean paths: no absolute path, `~`, `..`, empty string, control or glob character (`* ? [ ] \ ^ $`).
  - An entry may not be, contain or lie inside what emu reads or places in HOME: `emu-outbox`, `emu-handoff.md`, `work`, `.emu`, `Library`, the files emu reports changes of at session start (shell startup and logout files, `.gitconfig`, `.config/git`, `.mcp.json`; the settings, instructions, hooks, commands, agents and skills of `.claude`, `.codex` and `.gemini`; claude's rules, plugins, output styles, workflows, agent memory and scripts; omp's settings, instructions, MCP, extension, tool and plugin entries under `.omp`, `.agent` and `.agents`, and so the directories holding them) and the logins' links (`.codex/auth.json`). The refusal names the path.
  - `~/Pictures/Photos Library.photoslibrary` is always left out and cannot be put back: its Spotlight index holds a sparse file the store refuses, which would break `emu clean --caches` and size warnings.
  - `emu clean --caches`, the `--max-home` warning and the transcript archive read `home.tar`, so see nothing left out (`.codex/sessions` keeps transcripts out; [Transcripts](session-record.md#transcripts)).
- `vm_runtimes` (global) lists simulator runtimes `emu vm golden provision` copies into the golden.
  - Each is `"VERSION"` (iOS: `"27.2"`) or `"PLATFORM VERSION"`, PLATFORM `iOS`, `watchOS`, `tvOS` or `visionOS`. A version matches its patch builds (`"27.2"` takes 27.2.1).
  - Unset, the host's newest ready iOS runtime. An iOS runtime is always carried.
  - A runtime the host lacks is an error naming what it has, or, for a platform with none, `xcodebuild -downloadPlatform PLATFORM`.
  - A watchOS runtime also gets a paired watch device, `agent-watch`. The golden check prints `ok: watchOS simulator runtime 27.2 (BUILD)` per runtime. See [Apple projects](../apple.md).
- `[[vm_tools]]` (global) pins tools `emu vm golden provision` installs, root-owned under `/usr/local/emu-tools` with a wrapper per command in `/usr/local/bin`, first on the agent's PATH ([design/vm-driver.md](../design/vm-driver.md), step 4.2).
  - Keys: `kind = "archive"` (default; `url`, `sha256`, `bin`), `"npm"` or `"pip"` (exact `version`, `bin`), `"go"`, and `check` (default `["--version"]`; none for `go`).
  - `go` builds one command from source: `name` is its package path, `version` a module tag such as `"v0.1.1"`, `bin` its command name. It needs an archive entry whose `bin` includes `go`, runs `go install` as `_emu-build` through emu's module proxy and checks each module against the Go checksum database.
  - A `pip` package goes in a venv of the archive entry's `python3` when one exists, else `/usr/bin/python3` (3.9).
  - The unprivileged `_emu-build` account fetches npm and pip packages without install scripts (npm `--ignore-scripts`, pip wheels only) through emu's registry proxy with `dev` registry settings, none written into the golden.
  - `install_scripts = true` (npm or pip) runs that package's own install or build script (npm `rebuild`, pip from sdist) as `_emu-build`, never a dependency's. `emu policy show` marks it `(install_scripts)`.
  - Before publishing, `golden provision` prints how each package's dependency tree differs from the previous golden's.
  - Every golden carries GNU bash 5.3 with official patches (5.3.20), built in the guest from sha256-pinned sources checked on host and guest, so `#!/usr/bin/env bash` scripts and `just` recipes get bash 5 while `/bin/bash` stays 3.2. A `vm_tools` entry providing `bash` replaces it (manifest kind `source`, checked by `emu vm doctor` as `ok: bash 5.3.20`).
  - Every golden carries the sha256-pinned upstream darwin-arm64 git-lfs 3.8.1 ([Git LFS in a session](workspaces.md#git-lfs-in-a-session)). A `vm_tools` entry providing `git-lfs` replaces it.
  - Every golden carries Node 26.15.0, the sha256-pinned upstream darwin-arm64 release with `node`, `npm` and `npx`. The agent CLIs install with its `npm`. An archive entry providing `node`, `npm` or `npx` replaces it, and its `bin` must include `npm`.
- `emu vm golden provision` writes child output to `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600), one per run, keeping the newest five. Nothing else there is touched.

## Checking the result (`emu policy show`)

`emu policy show [repo]` prints the settings `emu run` applies without flags, each with its source: `default`, `policy` (global) or `policy [repo]`. It lists:

- the repo's `include`, `context`, `siblings`, `commit_hook`, `commit_msg_hook`, `base`, `host_git_identity`, `seed_uncommitted`, `seed_depth`, `llm_registry`, `claude_login`, `raw_terminal`, `build_output`, `issues_repo`, `provider_tools`, `allow_betas` and `publish`, when set; path lists print as TOML arrays (`include ["My Dir", "vendor"]`), so a path with a space stays one entry;
- the global `home_seed`, when set (`home_seed ~/.claude/CLAUDE.md, /opt/team/AGENTS.md -> .omp/agent/AGENTS.md # policy`);
- detected build-output patterns (`build_output [...] # default`);
- `accept_risky_paths`, `acknowledged_secrets` (a TOML array) and `verify`, when set;
- `push_remote` and `push_repo` (with a note when only one is set), `push_allow_ci_changes` when true and `ci_paths`;
- the route (`route container # policy [repo]`, `# flag` under `--force-linux`, `# default` when detected);
- `docker`, `verify_docker` and `docker_mem`, and a `service.NAME` line for each of `services`;
- the repo's `allow_llm`, `allow_dev` (`allow_dev repo.spring.io # policy [repo]`) and `allow_presets` with its hosts (`allow_presets docs (doc.rust-lang.org docs.python.org) # policy [repo]`), then the global extra hosts.

`--json` prints `{"repo", "route", "policy" (the file), "settings": [{"key", "value", "source"}], "allow_dev": [...], "allow_llm": [...], "worktree_of"}`.

- `settings` holds every text line in order. `value` is a string, except arrays for `include`, `context`, `siblings`, `build_output` and `acknowledged_secrets`.
- `allow_dev` and `allow_llm` are the global ones, with no source, empty when unset. The repo's are in `settings`.
- `worktree_of` appears only when a linked worktree uses its main repo's table, holding that repo's path.
