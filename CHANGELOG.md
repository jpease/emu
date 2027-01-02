# Changelog

All notable changes to emu are listed here, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). emu is pre-1.0, so a minor release can break things; each
breaking change is marked **Breaking** and links to its upgrade steps.

## [Unreleased]

### Security

- **Breaking:** `emu run`, tasks and `emu sync` scan the git history a session would get with the host's `gitleaks`:
  deleted files, submodules, the `base` and uncommitted changes included. A secret or a failed scan refuses. To upgrade,
  rotate a real key, and paste the lines the refusal prints for false positives into the repo's `acknowledged_secrets`
  ([What a session holds](docs/reference/session-contents.md), #577).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** `emu import --accept-risky` no longer accepts secret findings or a failed secret scan, also where
  `unattended_overrides` names `accept-risky`. To upgrade, pass the new `--accept-secrets`, which always needs a
  terminal, or list findings you reviewed in `acknowledged_secrets`. A branch with a blocked path and a secret needs both
  flags ([Import controls](docs/reference/import-controls.md), #578).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** the secret scans of imports, git history and copied files, and CI's, exempt no path. Before, a key in an
  image, a font, a lockfile, `go.sum`, `node_modules` or vendored code passed. Every repo is scanned again once, which
  takes longer with many fonts or images, and a secret found there refuses until you act. To upgrade, rotate a real key,
  and paste the lines the refusal prints for false positives into `acknowledged_secrets`. emu now brings its
  own copy of the rules ([Import controls](docs/reference/import-controls.md#secret-scan), #583).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** a claude session needs `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in the env file, because a
  `/login` made inside a session can start cloud work outside the sandbox. A repo whose HOME holds such a login is
  refused. To upgrade, run `claude setup-token` on the host and add the token, then `emu clean --home` the repo. To keep
  using `/login` instead, set `claude_login = true` in the repo's `[repo]` table: the claude sessions you start there with
  `emu run` then hold no key, while `emu task` and scheduled runs still do (GHSA-3wvg-cxrc-rw34).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- The MCP gateway refuses a call to a tool that the session has not listed with its approved definition. Before, a
  session that skipped `tools/list` could call a tool that had changed since you approved it (GHSA-6fcm-wq64-x8hp).
- A global `allow_dev` or `allow_llm` that names a package or image registry host now warns, and so does
  `emu denied --allow`, since a session that reaches one directly can publish there (GHSA-vwg7-hgxp-p3wq).
- **Breaking:** a `[repo]` table or `verify_allow` that lists `upload.pypi.org` or `test.pypi.org` is refused. To
  upgrade, remove the host (GHSA-vwg7-hgxp-p3wq).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** `--net llm` no longer exempts a session from the public-tracker check when `provider_tools` has
  `web_search` or `web_fetch`, or the session uses its own login through `claude_login`. Such a `--yolo` run, task or
  schedule is refused unless an owner, member or collaborator wrote all the named text. To upgrade, set
  `allow_public_tracker`, or drop the key that widens the session (GHSA-gr3w-m74w-pvgx).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** the public-tracker check on `--net llm` also covers codex and gemini sessions without a key or shared login
  on the host, sessions with a host in `allow_llm` (global or the repo's), and repos that enable an MCP server with `read`
  or `auto` tools. Such a `--yolo` run, task or schedule is refused unless an owner, member or collaborator wrote all the
  named text. To upgrade, run `emu login add codex` or set the provider's key in the env file, remove the `allow_llm` hosts
  or the server the refusal names, or set `allow_public_tracker` ([Tracker](docs/reference/github-outbox.md#the-tracker-and-the-hosts-gh),
  GHSA-fwj4-mqxm-45fr).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `emu run` and `emu mcp tools NAME --approve` warn when `mcp_pins` names an argument that no approved tool declares,
  such as a misspelled one (GHSA-c6xc-c4h5-fvhf).
- The MCP gateway records an `auto` call before it sends it, refuses the call when its log is full, and waits for the
  calls in flight when a session ends (GHSA-f3c5-4664-ww8v).
- `emu import` limits the memory git may allocate for one object of a session's bundle to 1 GiB (GHSA-w8j2-wj52-c2mp).
- **Breaking:** the key forwarder refuses an OpenAI request whose `network_policy` is not type `disabled`, also with
  `code_execution` in `provider_tools`. To upgrade, remove the `network_policy` from the client's tool settings
  (GHSA-whfg-pvg5-hrfg).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** the key forwarder refuses an OpenAI request whose `input` names a container (`container_id`), which
  OpenAI would reuse, or holds a `code_interpreter_call` item, whose outputs can name URLs. codex sends no such item. To
  upgrade, leave those items out of the `input` your client sends back (GHSA-vvhc-68vh-c7hj, GHSA-966w-m5qp-95j8).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- A container session can no longer reach the image route, which only the Linux VM route's Docker engine uses
  (GHSA-v5c3-2cw9-c288).
- The terminal filter drops an escape sequence that a pause splits before it could be judged, so a query cannot reach
  the terminal that way (GHSA-q9m2-85wx-r828).
- emu filters what a session sends to your terminal also when stdin or stdout is redirected. Before, such a run could set
  your clipboard or have your terminal type into your shell. Files and pipes still get every byte, and `raw_terminal`
  turns the filter off ([Redirected sessions](docs/reference/running.md#when-input-or-output-is-redirected),
  GHSA-xmf7-28f8-7x5x).
- A Git LFS batch request that is slow to arrive no longer holds up other sessions' downloads, and may be at most
  128 KiB (GHSA-mjj8-cm89-64hc).
- `cdn.playwright.dev` is no longer on the `dev` allowlist. A repo whose sessions download Playwright's browsers adds
  it with `allow_dev`; a copy of the `web-test` extension adds it to its `build-hosts` (#549).
- On a Linux host the proxy publishes ports 3130, 3131 and 3150 only; the VM slots' listeners are in the proxy VM
  alone. `EMU_PORT_BASE` accepts 1024 to 65513, and a named instance keeps clear of 3128-3150 (#551).
- A Linux VM has no memory balloon device, and `emu-vm run` no longer takes `--balloon` (#550).
- emu warns about a `[repo]` table whose path is not the root of a git repo, which applied to no session (#552).
- The logs Docker keeps of the key forwarder, the MCP gateway, the proxy and the registry proxy have a size limit, and a
  logged request's method and path are cut to a fixed length (GHSA-h9fj-8rxx-496x).
- Large or crafted model requests no longer end a session's key forwarder by using up its memory. Requests it has no room
  for get a 503 to retry, and a request body of more than 250,000 JSON values gets a 413 (GHSA-h9fj-8rxx-496x).
- The proxy's `access.log` is rotated while the proxy runs. It was checked only when an emu command started the proxy or
  read the log, so it could grow without limit between those (GHSA-h9fj-8rxx-496x).
- **Breaking:** the list of changed config in HOME includes claude's rules, plugins, output styles, workflows, agent
  memory and scripts, and `.zlogin` and `.zlogout`. A policy whose `home_exclude` names one of those paths does not load.
  To upgrade, remove it from `home_exclude` (GHSA-pj4c-jgp9-hxqv).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- A download client that stops reading no longer keeps other sessions waiting (GHSA-7848-8q57-f6vw).
- The outbox preview lists images in every form GitHub renders (GHSA-2qpg-c736-56gf).
- After an interrupted session start, the proxy's per-repo hosts are loaded again at the next start or end, so a VM slot
  no longer keeps an earlier repo's hosts (GHSA-hf4v-p4x4-jhcg).
- The key forwarder checks tools wherever a request can define or choose one, a message block that declares a tool
  included, and refuses content types it does not know. In 0.6.1 and earlier, a session with a held Anthropic key could
  turn on a provider tool such as web fetch that `provider_tools` did not allow (GHSA-wjm6-jv67-4v62).
- **Breaking:** Hex packages, Hex and rebar3 come through the registry proxy, and `dev` sessions no longer reach the Hex
  hosts, which take uploads. Private Hex organizations do not work in sessions yet. To upgrade, vendor their packages and
  run `mix hex.publish` on the host. To run `mix local.hex` in a Linux session, set a writable `MIX_ARCHIVES` first
  (GHSA-2rc7-4gvp-29hm).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** `emu run` scans `home_seed`, `siblings` and policy `context` files with gitleaks and refuses to copy one
  that holds a secret. For `--include` and policy `include` it warns. To upgrade, remove the secret or list narrower
  paths (GHSA-hhpx-g5h2-vf2g).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- A lead agent can no longer read the repo's `.git`. `emu host check` lists the denied paths (GHSA-j8p5-45c8-qhj9).
- **Breaking:** at a terminal, emu keeps the tool from reaching your clipboard or having your terminal type text of its
  choice. To keep copying from inside a tool, set `raw_terminal = true` in the repo's `[repo]` table
  (GHSA-xmf7-28f8-7x5x).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `emu run` warns when a `dev` session opens a workspace that a session on untrusted input used. It lists changes to the
  workspace's `.git/config` and `.git/hooks` (GHSA-gp53-m538-mwwc).
- The shared codex login stays in the key forwarder. A codex session no longer gets its access token, and shows no plan or
  usage (GHSA-r75g-fr67-j9x3).

### Added

- `acknowledged_secrets` in a repo's `[repo]` table lists secret findings you reviewed, which then no longer block. The
  reports print the line to paste for each open finding (#577, #578).
- `transcript_max_age`: `emu gc` lists archived transcripts older than it and `emu gc --delete` deletes their files,
  except a quarantined repo's. Unset, transcripts are kept forever (#580).
- CI scans the repository's whole history for secrets; run it locally with `ci/secrets/scan.sh` (#579).
- `emu disk` shows what emu keeps on disk (workspaces, golden images, the Go module cache, transcripts), its size and
  the command that frees it. `emu help` now lists it and `emu gc`, the low-disk refusals name it, and `emu gc` names the
  removal of a workspace whose source repo is gone.
- emu works in a repo that is itself a shallow clone.
- `emu setup` takes a host from an unpacked release to a first session. After a failure it goes on where it stopped (#425).
- `emu upgrade`, run from a new build, installs it and renews what is out of date on this host. It stops first at a
  policy that does not load, live sessions and unexported work. `--dry-run` lists the steps and what is in the way (#426).
- Releases have Linux tarballs (x86-64 and arm64), and `emu install` works on Linux: it copies the files and prints how
  to schedule `emu reap` (#428).
- `emu diff` shows what a running session or task has changed so far, committed or not, without stopping it (#453).
- On a Linux host, `container_runtime` in `policy.toml` runs sessions, verify runs and helpers in a Docker runtime you
  installed, such as gVisor's `runsc` (#445).
- `emu run --uncommitted` (policy `seed_uncommitted`) starts a session from your uncommitted changes to tracked files.
  Import leaves them out, and `emu land` keeps them (#451).
- Sessions and verify runs have your submodules' files, read-only, from your own copies (#471).
- The policy key `seed_depth` gives a new clone only the last N commits (#448).
- A repo can declare services such as Redis (`[repo."PATH".services.NAME]`). They start in the session's Docker engine
  before the tool, on the Linux VM route with `docker = true`. `dev` Docker sessions pull public `ghcr.io` images (#473).
- `allow_presets = ["docs"]` lets a repo's `dev` sessions read the Rust and Python documentation sites (#478).
- A `[credential]` of kind `npm` or `pypi` installs from a private registry. The session does not hold the token (#472).
- `apt = ["NAME"]` in a `[repo]` table adds Debian packages to that repo's sessions. `emu run` offers to build the image,
  and `emu build --print NAME` shows its Dockerfile (#466).
- Image extension templates for Java (Maven, Gradle), Ruby and .NET. Their packages come through emu's read-only registry
  proxy, in sessions and at import (#475).
- `emu run --workspace NAME` runs a second session on a repo at once, with its own clone, HOME and imported refs. A run
  that finds the workspace busy offers one (#454).
- `emu run` warns when a repo's HOME holds a login its sessions can read, and says how to keep it on the host (#444).
- A session at a terminal is warned before `--timeout` ends it, and then told how to go on. emu also switches off
  terminal modes the tool left on (#460).
- Sessions, `emu sync` and the import's verify run have the tags on the seeded history, so `git describe` works. An
  import does not bring them back (#470).
- The repo policy key `llm_registry` lets `llm` sessions and tasks install packages through emu's read-only registry
  proxy, with no GitHub. It is off by default: the package names a session asks for reach the upstream registries, and a
  Go module path can reach a server its author runs (#474).
- `emu ls` and `task_info` show how much of each limit is in use: `machine_cap`, the VM slots, `vm_mem` or
  `container_mem`, and free disk. `emu ls` also names each holder (#441).
- A VM start is refused while macOS reports critical memory pressure; `emu run --wait` queues it. emu warns when
  `vm_mem` is above the host's memory (#437).
- On a Linux host, session and verify containers share a memory budget: the Docker engine's memory minus 2 GiB. A
  session over it is refused naming the holders, or queued with `--wait` (#439).
- A `[credential]` table with `kind = "git"` lets a repo's `dev` sessions clone and fetch the private repositories it
  lists, without holding the token. Pushes are refused (#472).
- The first `emu run` at a terminal offers to copy your own instructions, skills, commands and agents into sessions
  (`home_seed`) (#457).
- The policy key `task_verify_retries` sends a failed verify back to the task's agent, up to that many times. The
  default is 0. `emu import` prints the command that does the same for your own session (#469).
- `emu verify --suggest` proposes a `verify` line from the `check` or `test` recipe of the repo's justfile. It writes
  nothing (#467).
- The policy key `cli_match = "keep"` stops `emu run` from checking the host's agent CLI version. The prompt's fourth
  answer sets it (#458).
- `emu vm open` opens a throwaway clone of the newest golden in a window, to test by hand. It reaches the network as a
  `dev` session does, `--allow-host` adds hosts for the run, `--share` lets it read a directory, and `--admin` makes the
  desktop user an administrator with a printed password
  ([Opening a VM by hand](docs/apple.md#opening-a-vm-by-hand)).
- macOS UI tests (XCUITest) can run in macOS VM sessions, on a base image made with
  `emu vm golden create --ui-automation on`. It is off by default. Where emu sets the image up by itself, no window opens
  and nothing is typed; in the manual step you approve one macOS dialog ([UI tests](docs/apple.md#ui-tests)). The guest
  scripts changed, so the next `emu vm golden provision` builds a new golden.
- A lead can read a large diff: `task_review` returns a branch's text in parts of at most 16 KiB (`part`), and shows one
  file or directory with `path`. `truncated` now means that the text is longer than the 8 MiB emu pages (#401).
- `emu lead codex` and `emu lead omp` offer to log in when the profile has no login, instead of printing a command that
  the tool's screen then hides.
- `emu lead` offers to set a missing `issues_repo` from a GitHub `origin`, so the lead and its tasks can read issues. A
  no is remembered (#388).
- A staged issue, and a lead's `issue_read`, show what blocks the issue and which open sub-issues of an epic are
  blocked. `issue-N.json` has `blocked_by` and `blocked_by_total` (#386).
- An image extension can list hosts its build alone may reach, in a `build-hosts` file. Copy the `web-test`
  template's to `~/.config/emu/images/web-test/`, and add `ARG npm_config_registry` to a Dockerfile copied before this.
- `vm_tools` takes `kind = "go"`, a Go command built from source during provisioning.
- `emu policy init` shows how to allow semgrep.dev for a repo that runs `semgrep mcp`.
- A [style guide for emu's output](docs/reference/output-style.md). On a terminal the line prefixes are coloured;
  `NO_COLOR` turns that off.

### Changed

- A codex session with a held `OPENAI_API_KEY` replaces a codex login in the repo's HOME.
- Up to eight Linux VM sessions run at once on macOS, up from four, as far as `vm_mem` allows (#435).
- **Breaking:** a `[repo]` table can no longer list `ghcr.io` or `pkg-containers.githubusercontent.com`: the image route
  serves their public images. Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** a `[repo]` table can no longer list `plugins.gradle.org`, `rubygems.org`, `www.nuget.org`,
  `central.sonatype.com` or `ossrh-staging-api.central.sonatype.com`: the registry proxy serves their packages.
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `emu down --purge` names the instance's `vm_dir` among the directories it leaves.
- A session with a held key or a shared login reaches none of its vendor's hosts itself. `allow_llm` can add one back
  (#443).
- **Breaking:** `dev` sessions read GitHub through emu's registry proxy and cannot push there. git, Git LFS and the git
  dependencies of package managers work. A tool that opens github.com itself is refused: scripts that call `curl`, npm
  packages that download a prebuilt file, SwiftPM binary targets, CocoaPods `:http` sources. List `github.com` and its
  download host in the repo's `allow_dev` to open it again (#442).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- **Breaking:** Hex packages, Hex and rebar3 come through the registry proxy too. Private Hex organizations do not work in
  sessions yet. Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `trunk.cocoapods.org`, where CocoaPods publishes, is no longer on the Swift list. `pod install` does not use it.
- `vm_dir` has a default, `~/.local/share/emu/vm`, so `emu vm golden linux` works without a policy file (#423).
- On a Mac with less than 16 GB, a session's default memory fits the VM memory cap. `emu doctor` shows how many default
  sessions fit (#424).
- On a Linux host, `emu land` still refuses, and now prints the merge command with hooks off for you to run (#446).
- At the end of a session `emu run` asks one question, `Review and land now?`. A yes imports the work, prints the diff
  and opens the confirmation window. `emu land --import` does the same later (#452).
- **Breaking:** `vm_mem` replaces `linux_vm_mem` and caps the memory of all macOS, Linux and proxy VMs together. A
  policy that sets `linux_vm_mem` is refused until you rename the key. The field in `emu ls --json` and `task_info` has
  the new name too (#433). Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `emu task start` takes the task's machine slot, session slot and memory in one step. When any is full it is refused,
  or queued with `--wait`, and a schedule's tick skips (#432).
- `machine_cap` counts only tasks and schedule ticks. Open VM sessions no longer refuse a task or skip a tick (#434).
- A session starts only when the disk has 4 GiB above `min_free` for each live session and for itself (#440).
- A new workspace's clone commits as `agent <agent@localhost>`, so imported commits carry that author. Set
  `host_git_identity = true` in the repo's table to keep your git identity (#448).
- `emu-verify` runs the verify command with the import run's registry settings, and with no web proxy unless
  `verify_allow` is set. A command that needs GitHub fails in the session as it does at import (#468).
- **Breaking:** a `[credential.NAME]` table must set `paths`; without it the policy does not load. A repo's dev sessions
  get only the credentials its `credentials` key lists. `emu policy show` prints the line to add (#447).
  Upgrade steps: [0.6.1 to 0.7.0](docs/reference/upgrading.md#061-to-070).
- `emu help all`, shell completion and the commands page list the advanced commands in a group of their own (#461).
- Closing the window of a VM, as in the manual step of `emu vm golden create`, now stops the VM. Before, the VM kept
  running with no window.
- `emu vm golden create` finishes a manual setup that was interrupted after the admin's password was replaced, with no
  step for you. Before, it asked for a password that no longer existed.
- The LaunchAgents of schedules and of `com.emu.reap` no longer copy `DOCKER_HOST` or `DOCKER_CONTEXT`, and emu no
  longer reports them as stale. emu uses no Docker on macOS.
- Refusals, warnings, notes and `emu doctor` lines are much shorter: what happened first, then only what you need to
  act. Scripts that match message text need updating.
- `emu lead` prints less before the tool starts: what limits tasks is one note with a line each, with
  `emu doctor --task` for the reasons and fixes.
- Messages follow the output style more closely: commands move to their own `try:` line, long notes are one fact per
  line, and `emu lead` says what a profile limits at the first launch only.
- `emu lead TOOL` no longer needs `tool` in `policy.toml`: where the policy names none, its tasks run `TOOL`.
- `emu lead` and `emu doctor --task` now fail when a task would have no shared login or env file key to authenticate
  with, naming `emu login add TOOL` or the key to add.

- emu's messages use one set of prefixes (`==>`, `note:`, `warning:`, `error:`), and a command to run is on its own
  `try:` line. Scripts that match the old wording need updating.
- The end of a session is easier to read: blank lines between its parts, the issue and title above the outbox
  question, and no ssh, `emu-vm` or socket messages that every normal run produced.
- The documentation is reorganized. `docs/concepts.md` is now [docs/security.md](docs/security.md), with the detail in
  reference pages. Delegated tasks have a [walkthrough](docs/guides/delegated-tasks.md) and a
  [reference page](docs/reference/delegated-tasks.md).
- On the macOS VM route a `pip` tool is installed with the `python3` of a `vm_tools` archive when one provides it. The
  guest's Python 3.9 is the fallback.
- The host version mismatch prompt of `emu run` is laid out as a comparison, says which version emu has tested, and
  lists the rebuild last: **2** now keeps the version and stops asking, **3** matches the host.
- The release tarball's `emu-vm` is built with the macOS 27 SDK, so `emu vm golden create` needs no manual Setup
  Assistant step when the host and the restore image are macOS 27 or newer (#399).

### Fixed

- With `seed_depth`, `emu sync` after a merge of a branch with two or more new commits left the synced branch without a
  common history with the session's clone (#584).
- The in-session import pre-check passes findings that `acknowledged_secrets` lists. Before, it reported them as blocking
  and could advise rewriting the commit, which ends the acknowledgement (#585).
- The refusals of `emu quarantine --lift` and `emu mcp tools NAME --approve` without a terminal no longer say
  `unattended_overrides` can allow them (#586).
- `emu-vm` no longer loses the VM when `--save` fails or when it gets SIGUSR1 without `--save` (#573, #574).
- A VM session on a Mac that slept for more than 10 minutes could be stopped before emu had saved its work. `emu-vm` now
  counts `--timeout` only while the Mac is awake, as emu does, and the warning before the limit names the time the
  session then ends at (#562).
- `emu install` help and `docs/install.md` no longer say `emu reap` stops sessions past their deadline on macOS. It
  removes leftover VM clones there and never stops a VM; `emu-vm` stops its own at the deadline (#570).
- A codex run in a Linux session that cannot ask for approval (`codex exec` or `review`, or `-a never`, without
  `--yolo`; a task with `task_yolo = false`) is now refused before it starts, where it used to start and fail every
  command. Use `--yolo`, `task_yolo = true` or a macOS VM (#563).
- macOS sessions keep working on the current golden between `emu vm golden create` and `emu vm golden provision`, also
  when the new base has another admin account name, and `emu diff` logs in with the running session's own account. If
  you already ran `golden create` with an earlier emu, run `emu vm golden provision` (#564).
- A codex session with a key or login held by the forwarder no longer shows `Reconnecting...` errors with
  `403 emu-keyproxy: protocol upgrades are not forwarded` on its first turn (#565).
- `emu lead claude` starts interactively. It exited at Claude Code's first-run screen with `ERR_PROXY_TUNNEL`. The
  lead now keeps its own claude configuration and history under `$EMU_TMP`, can no longer read or write anything in
  `~/.claude`, and still uses your login; claude asks once per repo whether you trust the folder. An expired login is
  not renewed there: run `claude` outside the sandbox (#543).
- The lead's claude starts in manual permission mode. Claude Code 2.1.358 otherwise starts in auto mode, which approves
  calls the profile does not allow by name.
- In a `codex` session without `--yolo`, on a Linux VM or in a container under Docker's default runtime, codex is told
  that its own sandbox cannot start there, so it asks you to approve a command at once instead of running it first and
  failing with `bwrap: No permissions to create a new namespace`. You are asked about the same commands. A patch still
  asks with "command failed; retry without sandbox?" (#544).
- `emu mcp tools` and `emu mcp file` work on a Mac. They dialed `127.0.0.1:3131`, where nothing listens; they now go
  through the proxy VM, starting it if needed.
- A Linux host no longer publishes the key forwarders' proxy port (3130) on its loopback: nothing used it there. The
  proxy is recreated at its next start.
- Matching your host's `claude`, `codex` or `omp` version works when its platform packages were published after it.
  `claude 2.1.358` was refused as "not matched" (#539).
- A macOS VM session starts with the host's time. It started with the time its golden was provisioned. Running VMs get
  the time again after the host slept (#537).
- The recovery of a macOS VM clone left by an interrupted session sets the clone's clock also after
  `emu vm golden create` has made a base image whose admin account has another name. It warned that it
  `cannot set the guest's clock`. A clone that an earlier emu made, or one whose admin key you have replaced since, still
  gets the warning and is exported all the same (#547).
- `emu run claude`, `codex` and `omp` start at a terminal when emu's key forwarder holds the key (#443).
- A session start no longer lists files that emu or the image wrote as changed, and it names a changed
  `.git/info/attributes` or `.git/info/exclude`. Its hints for a task name the task's workspace.
- A `vm_tools` name or version with `..` is refused when the policy loads.
- The recovery hints for a task's VM workspace name the task, so they no longer act on the repo's own workspace.
- npm no longer warns about an unknown `nodedir` setting in sessions (#484).
- On the VM routes the first Ctrl-C during an export no longer ends it. Ctrl-C in a session without a terminal ends the
  tool and still exports its work (#517).
- Two `emu vm golden provision` runs at once no longer fail each other's downloads with "the pin is wrong" (#514).
- `emu build` no longer takes a shell left shift or a quoted `<<EOF` in an extension's Dockerfile for a heredoc (#516).
- A `vm_tools` `bin` path the guest would refuse fails the policy load (#499).
- After a CLI match on the Linux VM route, repos with other image extensions can still start sessions (#515).
- A macOS golden has Node and the agent CLIs without a `vm_tools` entry. It needs a new golden: run
  `emu vm golden provision` (#463).
- macOS sessions keep Xcode's DerivedData and SwiftPM's cache between runs. This too needs a new golden (#465).
- Verify runs on the VM routes keep to the repo's `min_free` (#483).
- `emu denied --allow --repo` in a linked worktree writes the main checkout's table (#510).
- `emu run` sees a new agent CLI version behind a mise shim (#495).
- `emu rm`, `emu gc --delete` and `emu import` no longer treat a VM workspace as clean while `vm_dir`'s volume is not
  mounted and a session's clone was never exported (#486).
- After `emu run --force-linux`, `emu import` and `emu sync` act on the Linux workspace too. Its branches import as
  `emu-linux-vm/<branch>` (#487).
- `emu run --fresh` over another repository's workspace drops the old HOME on both routes (#498).
- On the VM routes, a `home_seed` or `context` path dropped from the policy is deleted even when a session start failed in
  between (#518).
- A `home_seed` directory that becomes a file or symlink on the host no longer refuses every later session start (#509).
- A file of an ignored name that a session staged with `git add -f` counts as unimported work and is exported (#519).
- `emu lead` exits with 128 plus the signal's number when a signal ends the tool (#513).
- `emu mcp`'s `try:` lines name the repo (#511).
- `emu outbox --show` reports why a draft is refused when another route has none (#512).
- After `emu pins reset TOOL`, the note about suspended overrides names the reset (#497).
- With a mise shim on `PATH`, `emu run` no longer takes mise's version for the agent CLI's (#495).
- `@/` or `@~/` in `~/.claude/CLAUDE.md` no longer makes `emu lead claude` deny writes to its own paths (#496).
- `emu secrets set` refuses a symlinked env file (#506).
- Accepting `emu lead`'s `issues_repo` offer in a linked worktree keeps the main checkout's tasks in view (#510).
- A `[repo]` path in another letter case than the directory's name fails the policy load and names the right one. Before,
  the table was never applied (#494).
- A refused `emu land` no longer removes a file you just created (#488).
- In a container session Ctrl-P reaches the tool at once, and Ctrl-P Ctrl-Q no longer ends the session (#502).
- The registry proxy no longer serves an index or file that was cut off upstream as a complete answer (#503).
- `emu mcp tools`, `emu mcp file` and sessions work with MCP servers that open a stream with an empty event (#504).
- `emu reap` no longer empties the sibling copies of a running session in a repo directory named `emu-verify` (#501).
- Sessions, verify runs and helpers start on a Docker host with fewer CPUs than `cpus` (#500).
- A verify run on a Linux host is stopped at `min_free` and reported as not run (#483).
- `emu import` works for a repo whose path contains `[` (#485).
- An import that cannot run verify keeps an earlier flagged result (#489).
- Merging the host's branch no longer lists the host's own files under hidden characters (#490).
- `task_verify_retries` no longer resumes the agent for a flag on a snapshot of uncommitted or stashed work (#520).
- Rerunning or aborting a killed `emu land` no longer fails over, or unstages, your changes to files the landing did not
  touch (#488).
- `emu land` accepts the confirmation of a series of about 95 commits or more (#492).
- `emu land`'s suggested commands keep `--apply`, and `--new-branch` suggests no branch that does not exist yet (#493).
- The pull request draft of a series names the issues of `issues_repo` in full when it is another repository (#491).
- `emu run` no longer says a session sees an old clone after you land that workspace's own work with `emu land` (#449).
- A resumed `emu run` notes uncommitted host changes, which are not in the session (#450).
- `emu doctor --task`'s memory check says what happens to tasks over the memory cap (#430). It counts `docker_mem` for
  repos with `docker = true`, and rounds each session's memory up to whole GiB (#431).
- Sessions get the host's `COLORTERM` when it is `truecolor` or `24bit`, so tools show true colour (#459).
- `home_seed` can place `CLAUDE.md`, `AGENTS.md` or `GEMINI.md` in a repo whose HOME an earlier container session used
  (#457).
- The Linux VM pages no longer suggest that `idle_timeout` ends an interactive session (#429).
- npm packages without a prebuilt binary compile in Linux sessions and in the import's verify run. The image now has
  Node's headers (#464).
- The session guide on a macOS VM names the tools the golden has, and every guide says that an import brings
  uncommitted changes as `emu-wip-export` (#462).
- On a Linux host, the import's verify run no longer fails when dependencies fill a 1 GiB HOME. HOME is a volume that is
  removed with the run (#476).
- A second or third Ctrl-C in `emu lead` also kills what a helper of the tool started after the first press when the
  helper's own parent had exited by then (#415).
- When git's time limit ends before git has started, as on a very loaded host, an import now says which git command timed
  out, not only "context deadline exceeded" (#412).
- A third Ctrl-C in `emu lead` could leave a process running: one that the tool started while its other processes were
  being killed, as a tool that restarts a dead server does (#411).
- `emu doctor --task REPO --hooks` stops everything a commit hook started, not only the hook, when the hook reaches its
  limit or ends. What was left could change the trial's clone under the next step (#411).
- A test report with a test name over 512 bytes is compared with the base's. The name is shown shortened, with a hash
  of the whole name. A stored result that was refused for this runs again once.
- A lead can read an epic: an issue with sub-issues was always refused, and now is only when someone other than an
  owner, member or collaborator wrote one of them, or one is in another repository. The same holds for a task's issues
  on a public tracker (#385).
- The lead's guide says to report work as blocked when it cannot read the tracker instead of guessing issue state, what
  to do when the owner is away, and how to search around denied directories (#387, #389).
- The `web-test` template builds on macOS again. Builds moved into a VM in 0.5.0 and its downloads were refused.
- `emu lead` starts a tool installed behind more than one symlink, such as omp from Tern; the sandbox refused to run
  it with `Operation not permitted`.
- The notice about a newer omp no longer suggests running the `emu lead` command you just ran.
- The key forwarder accepts the `tool-provenance-2026-10-26` beta, so omp 19.8.10 no longer gets a 403 on every turn.
- Matching the host's agent CLI version no longer fails with npm's "double-loading config" error: the lock generator
  gives npm separate user and global config files.
- When matching the host's agent CLI version fails, `emu run` asks before it starts the session on the version it had,
  and stops unless you answer yes. Before, the session started at once and hid the failure (#380).
- The lead's guide says what a failing base means. It has the lead report a flagged failure as unknown unless a test
  comparison shows nothing new, and send new failures back to the task at most two times (#393).
- `task_review` with a branch holds the verify output once, so a lead loses less of a long diff to its client's cut. The
  base run has no command and no output there (#394).
- `task_review` with a branch shows the `Land:` line only where `emu review` does, so not for a flagged, landed or pushed
  branch (#402).
- `emu denied` and `emu allowed` no longer credit later traffic to a session whose `emu run` was killed. It now ends when
  its VM slot or subnet is used again, or at its deadline. The session record has a new `slot` event and a `deadline` on
  `start` for this ([The session record](docs/reference/session-record.md#the-session-record), #403).

## [0.6.1] - 2026-12-23

### Fixed

- `emu import` and `emu review` no longer list changeset notes (`.changeset/*.md` other than `README.md`) under
  `REVIEW BEFORE BUILDING`. A changeset that is a symlink, executable or a blocked name is still flagged (#395).
- The "HOME changed" notice now checks watched directories 8 levels down, up from 3, and says which watched path holds
  directories at that limit that it did not look into. The first start after the upgrade counts the newly reached files
  once, one line per watched path.
- The "HOME changed" notice on macOS now names hard-linked files. On both routes it names a linked directory above a
  watched path, and past 500 entries it checks the shallowest ones. On macOS it matches names in any letter case. It
  says when a watched path could not be listed, and says to treat HOME as changed when the check fails.
- The boot that exports a leftover VM clone now has a disk floor: `emu run`'s `--min-free`, else the 10 GiB default.
  Below it the VM stops, the clone is kept and the message names `--min-free` (#359).
- A VM session's end no longer hangs while another process, such as a booting proxy VM, holds the sessions lock. It
  gives up after its 15 seconds and says that the repo's hosts stay on the slot for the next session or `emu reap`. An
  interrupted session start stops waiting too. A container session's start and end, which change its repo's hosts
  under the same lock, behave the same way (#360).
- `emu down`, `emu reload` and `emu vm proxy stop` no longer signal an unrelated process that was given the process ID
  of an earlier proxy VM supervisor, or `emu reap` after it cleared what a dead one left (#361).

## [0.6.0] - 2026-12-23

### Added

- `EMU_INSTANCE=NAME emu down --purge` deletes a named instance's Docker containers, networks, volumes and images. It
  lists them and asks at a terminal, and refuses the default instance and one with a live session. Volumes holding work
  `emu import` has not brought back stay, and the output names them. The instance's directories stay too. See
  [docs/reference/environment.md](docs/reference/environment.md#deleting-an-instance-emu-down---purge) (#278). It also
  runs when the instance's policy cannot be read (#280).
- `emu vm golden create` makes the macOS base image with no window and nothing to type when the host and the restore
  image are macOS 27 or newer and `emu-vm` was built with Xcode 27: macOS makes the admin account itself, and emu pins
  the guest's host key from the VM's own disk. Otherwise it says why and keeps the manual Setup Assistant step, which
  `--manual` also chooses. The release tarball's `emu-vm` is built without the macOS 27 SDK, so it takes the manual step;
  build from source to skip it. See [docs/apple.md](docs/apple.md#setting-up-the-base-image) (#268).
- `emu task send` and the lead agent's `task_send` continue a cancelled claude, codex or omp task: the text resumes its
  conversation on the same workspace, uncommitted work included, so a lead can stop a worker and redirect it. A task you
  cancelled at a terminal only you can continue there: a lead's send is refused, also after your import, and so is one
  for a task cancelled before this version. Running `emu task cancel` on a task the lead cancelled makes that stop
  yours. `allowed_actions` now list `send` whenever a send would be accepted, for an `imported` task too. See
  [docs/guides/delegated-tasks.md](docs/reference/delegated-tasks.md#answering-a-waiting-task) (#257).
- `emu task status` and the lead agent's `task_status` show what a running claude, codex or omp task did last: `activity`
  holds its agent's latest 20 messages and tool calls, each cut at 500 bytes, sanitized and marked untrusted. A call's
  output is never in it, and it changes no `allowed_actions`. claude tasks now run with `--output-format stream-json
  --verbose`; `emu task result` is unchanged, and claude tasks still get no default `idle_timeout`. The conversation id
  is recorded from the session's first event, so a claude task a limit of emu's stopped can now be continued with
  `emu task send`. See
  [docs/guides/delegated-tasks.md](docs/reference/delegated-tasks.md#status-result-and-the-handoff-note) (#258).
- The lead agent's tool `issue_read` shows it one issue of the repo's `issues_repo`, with its comments, marked
  untrusted, so it can plan from the text instead of the title. An issue is refused when any part of it is by someone
  other than an owner, member or collaborator, or when it has sub-issues, on a private tracker too and whatever
  `allow_public_tracker` says; the refusal names the parts and never their text. Each read is in the session record.
  See [docs/reference/host-agents.md](docs/reference/host-agents.md#the-task-control-surface-emu-host-serve) (#251).
- The lead agent's tool `outbox_draft` writes a new issue for the repo's `issues_repo` as a draft on your host, and
  `emu outbox --lead` lists, shows and files those drafts. Nothing reaches the tracker until you confirm it. A draft is
  refused for a repo with no `issues_repo` or a quarantined one, when gitleaks finds a secret in it, and while 20 wait
  unfiled. A plain `emu outbox` says when the lead left drafts, and `emu outbox --json` adds `lead`. See
  [docs/reference/github-outbox.md](docs/reference/github-outbox.md#the-lead-agents-drafts-emu-outbox---lead) (#252).
- When a session ends, emu copies the transcripts of claude, codex, gemini and omp from its HOME into
  `$EMU_STATE/transcripts` (mode 0600), on the container route and both VM routes, so a later session cannot rewrite
  the record of an earlier one and `emu rm` does not delete it. A killed session gets its copy when its workspace is
  next exported. Links and anything but regular files are left out, with a warning. A snapshot takes at most 256 MiB
  and a repo 2 GiB; a full archive keeps what it has and takes no more. `emu transcripts ls [REPO]` lists the snapshots
  and `emu transcripts rm REPO` deletes them. See
  [docs/reference/session-record.md](docs/reference/session-record.md#transcripts) (#256).
- The policy key `task_notify` (global, or per repo, which wins; default off) shows a macOS notification when a task's
  runner records `waiting`, `imported`, `refused` or `ended`, in emu's own words with the task's and the repo's name.
  A waiting one says until when the task waits and names `emu task send`. Cancelled tasks do not notify, `quiet` hours
  do not apply, and on Linux the key is reported as unsupported. See
  [docs/guides/delegated-tasks.md](docs/reference/delegated-tasks.md#notifications) (#259).
- `emu run claude|codex|gemini|omp` compares the host's `<tool> --version` with the version the session would run.
  When they differ, at a terminal it offers to keep the version, match the host's, or keep it and stop asking for that
  host version; without a terminal, with `--no-input` or with `--golden` it only warns. A match is a per-host override
  kept in `$EMU_HOST_STATE`: emu generates its lock inside the build environment (never with the host's npm), shows a
  package-level diff, rebuilds only the artifact this run uses (the container image, the Linux golden or the macOS
  golden), checks the CLI's `--version` in it, and only then writes the override. A refused or failed match runs the
  session on what it had and says why. Another route's artifact is offered its rebuild when it next runs. emu's own
  pins, `image.pin` and the published images are unchanged. `emu pins reset [TOOL...]` removes overrides, and
  `emu doctor` lists them. See [docs/reference/cli-match.md](docs/reference/cli-match.md) (#240).
- Once a series of two or more commits has landed whole, `emu land` writes a pull request body to
  `$EMU_STATE/land/pr-<branch>.md` and prints the `git push -u <remote> <branch>` and `gh pr create --base <upstream>
  --head <branch> --title 'Land #205, #210' --body-file <draft>` that push the branch and open the pull request. It
  runs neither, so your pre-push hooks stay the gate. The draft holds a `Closes #N` line for each issue the landed
  tasks' records hold, the breaking commits (a `feat(x)!:` subject or a changeset starting `**Breaking:**`), the
  commits that change a package with no changeset, the files more than one commit changes, and each commit's subjects,
  changesets with their bumps and verify state. Commit subjects, paths and changeset lines are the sessions' text and
  appear only as code spans, so none of them links, mentions or closes anything. `--json` adds `pr_draft`, marked
  untrusted. A single commit gets no draft. See
  [docs/reference/landing.md](docs/reference/landing.md#the-pull-request-draft-of-a-series).
- `emu land` with no `--branch` lands every branch that is ready as one series behind one confirmation: each branch
  imported from the repo's own workspace and its tasks that is imported or reviewed, the repo's own first, then each
  task's in the order the tasks finished, a branch built on another after it. It first fetches the checked-out
  branch's upstream and refuses, naming `git pull --ff-only`, when the branch is behind it. It leaves out, and lists
  with why before the window opens, a branch that is landed, pushed, published, unchanged or superseded, one of a
  queued or running task, one flagged by verify whose base passed, and one that conflicts with the checked-out branch
  or a branch planned before it (with its paths and the `emu task send NAME --base BRANCH` that asks its task to
  rebase). A flagged branch whose base fails too lands, still flagged, and the window shows it so. With nothing to
  land it says so with a count per reason and exits 0. `--json` adds `left_out`. `--new-branch`, with or without
  `--branch`, lands into a new branch `land/<issue numbers>` (`land/205-210`, cut to 100 bytes with `-and-N-more`),
  made at the checked-out commit once you confirm; an existing branch of that name refuses. `task_land_request`
  returns `emu land REPO` as `owner_step` while two or more requests are open, and the lead's guide says to use it. See
  [docs/reference/landing.md](docs/reference/landing.md#landing-what-is-ready).
- `emu doctor` adds a `source checkout` line, in the reaper group, when the running emu was built by `just build` or
  `just install` and the checkout it was built in has gained commits since: `emu is <n> commits behind <checkout>; run
  just install there`. It is advice (`skipped`, never required, in `--json` too). A release binary, a checkout that is
  gone, or one that lacks the build's revision gives no line. `just build` now records the checkout in `bin/emu`; a
  bare `just bins`, which the release workflow runs, records none. See
  [docs/reference/doctor.md](docs/reference/doctor.md).
- `emu doctor --task REPO`, and `emu lead`'s notes, add a `commit hooks` line when the host repo has a `pre-commit`
  or `commit-msg` hook (in `.git/hooks` or `core.hooksPath`) whose `commit_hook` or `commit_msg_hook` is unset, so a
  session's commits skip it. The line names the policy lines to add, `commit_msg_hook` first, with an `include` line
  when the hook's script lies under an untracked directory. It also warns that a hook runs with the session image's
  tools. It reads the hooks and runs none. `emu doctor --task REPO --hooks` tries the configured keys in a session of
  the repo on a scratch clone, and prints each hook's exit status, time and output tail and the message as
  committed. It imports nothing and leaves no commit in the workspace. See
  [docs/reference/doctor.md](docs/reference/doctor.md).
- `emu task status --json`, `emu task result --json`, `emu task ls --json` and the control surface's `task_status`,
  `task_result` and `task_list` carry `tool` and `model`, the tool and model the task runs on (`null`: not started yet,
  or the tool's default model). A lead agent that picks up a task an earlier lead started no longer has to guess them.
  The lead's guide also says to call `task_list` before starting a task and to name what a handoff note says the agent
  found and left alone, and says that once two or more land requests are open, `task_land_request` returns `emu land
  REPO`, which lands every ready branch as one series; a session's guide says to write an outbox draft for anything
  it found and did not do.
- `emu task start --issue N` and the control surface's `task_start` argument `issues` stage issues of the repo's
  `issues_repo` in every session of the task as `$EMU_CONTEXT/issue-N.md`, untrusted input, under the existing
  public-tracker rule. A start returns only the numbers to the lead agent. See
  [docs/guides/delegated-tasks.md](docs/guides/delegated-tasks.md).
- A public `issues_repo` no longer blocks `--issue N` (and a task's `issues`) on `--net dev` for a `--yolo` or unattended
  session when an owner, member or collaborator wrote the issue and every comment: emu reads their author associations
  and stages the issues, so `allow_public_tracker` is not needed for your own issues. Any other author, or an issue with
  sub-issues, refuses the start and names the parts (never their text); `--pr` and `--issues` still need the key. See
  [docs/reference/github-outbox.md](docs/reference/github-outbox.md).
- `task_start`'s description lists the repo's `task_tools`, read from the policy each time the lead agent asks for its
  tools, so the lead agent picks a `tool` and `model` from what the owner allows instead of finding out by refusal.
- `emu lead claude|codex|omp [repo]` starts the agent that plans work and hands it to sandboxed workers. It checks the
  repo's task setup (`emu doctor --task`) first, refusing a repo whose tasks cannot start with the policy line to set and
  printing advice as notes, and it writes the default profile on first use, so `emu host setup` is only for options. The
  agent is now called the lead agent and a task's session a worker.
- `emu-guide.md` tells a session asked to use `task_start` and its siblings that they belong to a lead agent started with
  `emu lead`, and to stop instead of imitating them. The lead agent's guide adds how to plan a batch: queued tasks start
  in no set order, coupled issues go in one task, and work that needs the owner is handed back.
- `emu doctor --legacy` lists the old container route's workspace volumes that hold commits the host repo lacks, or
  uncommitted files. It reads them in containers with no network and read-only mounts. A volume it cannot read is
  counted as not read, and it does not suggest removing it.
- `emu doctor --task` warns when `mem` times `machine_cap`, plus the proxy VM, exceeds the Linux VM memory cap
  (`linux_vm_mem`, else half the host's memory), so the sessions could not all run at once.
- `emu task result` states when a Linux VM session's kernel killed a process for memory (`guest memory:` line,
  `guest_oom` in `--json`).
- `emu doctor` names a loaded `com.emu.reap` agent that runs a different emu than `~/.local/bin/emu`.
- `emu doctor --task` names each `task_tools` tool that has no shared login, with `emu login add`.
- `emu task result`, `task status`, `task list` and `emu review` suggest `emu land --push` when the repo's policy sets
  `push_remote` and `push_repo`.
- `emu task ls`, `emu task status`, `emu task result` (and `task_list`, `task_status`, `task_result`) and the land window
  show a flagged branch's base verify result beside the flag, such as `flagged (base fails too)` or
  `flagged (base passed)`, and the task views the last lines of its failing output. The branch stays flagged. `--json`
  adds `verify_base` and `verify_tail`, and `emu task ls --json` a `flagged` list per task. See
  [docs/reference/verify.md](docs/reference/verify.md).
- `emu land` with two or more `--branch` runs the repo's verify on the tree the whole series leaves before the window
  opens, as an import runs it, with the checked-out tip as its base. The window shows `Combined verify: passed`,
  `flagged (base ...)` or `not run` beside the combined diff stat, and `emu land --json` carries it as
  `combined_verify`. A tree verified before keeps its result. See [docs/reference/landing.md](docs/reference/landing.md).

### Changed

- **Breaking:** Linux VMs (sessions, `emu verify`, `emu build` and the proxy VM) run without a network device. emu
  reaches each one over a socket between the host and that VM alone, and the tunnel to the proxy is its only way out,
  even for root in the guest. The Linux route needs no `sudo emu vm install` any more, and `emu doctor` lists `vm-pf`
  as needed for macOS VM sessions only. A Linux golden made by v0.5.0 or before is refused until you run
  `emu vm golden linux`. Upgrade steps: [docs/reference/upgrading.md](docs/reference/upgrading.md) (#266).
- `emu doctor` reports Xcode and Swift 6 as optional: when absent or too old they are `skipped` with no fix, since they
  only build emu from source. `scripts/preflight.sh` no longer warns that macOS needs Docker, as sessions run in Linux
  VMs. See [docs/reference/doctor.md](docs/reference/doctor.md).
- A policy that still sets `linux_route` is refused as an unknown key (`unknown key(s) linux_route`). v0.5.0 gave a
  message that named the removed key and said to delete the line.
- `emu lead omp` turns off omp's `report_issue` tool (`dev.autoqa: false`), and `emu host check` fails when it is back.
  `emu lead` and `emu host check` warn, and never refuse, when omp is newer than the version emu records as tested.
- An attended `emu run` of claude, codex, gemini or omp whose image or Linux golden is not built from the pins in use
  (after an upgrade that changes `image/`, a missing image, a match on another route, or `emu pins reset`) asks
  whether to rebuild it now (`emu build refresh`, or `emu build refresh && emu vm golden linux`) instead of only
  refusing; declined, or without a terminal, the session refuses as before. On the macOS VM route a golden whose
  recorded CLI versions differ is offered `emu vm golden provision`, and warned about without a terminal. See
  [docs/reference/cli-match.md](docs/reference/cli-match.md#other-routes-and-stale-artifacts).
- **Breaking (JSON):** `emu policy show` prints the path lists `include`, `context`, `siblings` and `build_output` as a
  TOML array (`include ["My Dir", "vendor"]`) instead of paths joined by spaces, so a path with a space is no longer
  ambiguous. In `--json` their `value` is an array of strings, not a string. See
  [docs/reference/policy-file.md](docs/reference/policy-file.md#checking-the-result-emu-policy-show). Upgrade steps:
  [docs/reference/upgrading.md](docs/reference/upgrading.md).
- `emu review`'s `state:` line and `emu ls`'s branch listing show a flagged branch's base result beside the flag
  (`flagged (base fails too)`), as `emu task ls` does. `emu ls --json` already carried `verify_base`.
- `emu land`'s `gh pr create` line names `--repo OWNER/NAME` and `--head OWNER:BRANCH` when the push remote is a fork
  of the base's repository. When a remote's URL cannot be read as a GitHub repository, the line stays and a note says
  so (`pr_draft.note` in `--json`). See
  [docs/reference/landing.md](docs/reference/landing.md#the-pull-request-draft-of-a-series).
- A usage error (such as `emu land --push` with no `--branch`) prints the error, the command's synopsis and
  `see emu <command> --help`, not the whole help text.
- `emu <command> --help` prints the synopsis, a short description, the options and a `Docs:` link to the page that
  documents the command, at your release's tag (or `main` for a build from a checkout). The long prose it used to
  print is in [docs/reference/](docs/reference/README.md); `emu policy show --help` keeps its key listing.
- `emu doctor` no longer counts the old container route's Docker volumes as a missing requirement; it names
  `emu doctor --legacy` and the command that removes them.
- The `emu run` note about a missing key or login and the `emu doctor` env file line now point to
  [docs/guides/credentials.md](docs/guides/credentials.md).
- The reference is split into pages under [docs/reference/](docs/reference/README.md) and how-tos under `docs/guides/`.
  The warning about a wide host `gh` token, `emu run --help` and `emu policy show --help` name the new pages.
- `emu land` sends emu-confirm an `emu-land-confirm/4` document. An emu-confirm from an earlier install refuses it, so
  install emu and emu-confirm together (`just install`, or both from one release).

### Removed

- **Breaking:** `emu host run` is removed, with no alias. `emu lead claude|codex|omp [repo]` replaces it, and profiles
  already written stay valid. Upgrade steps: [docs/reference/upgrading.md](docs/reference/upgrading.md).

### Fixed

- On a Linux host, killing `emu run`, `emu up`, `emu reload` or `emu down` while it ran `docker compose` on the proxy let
  another emu start its own run beside it, and the first could replace the proxy containers under the second. The run
  now holds the proxy lock until it ends, and the other emu waits for it (#275).
- In a macOS VM, `URLSession` sent requests for `localhost` to emu's proxy, which answered 403, so an app test that
  reaches a local server by name failed (`127.0.0.1` worked). The guest's system proxy settings now bypass
  `localhost`, `127.0.0.1` and `::1`. The fix is in the golden: run `emu vm golden provision` to get it (#267).
- On a loaded host, where listing processes is slow, the second and third Ctrl-C in `emu lead` could be counted as
  first presses, leaving a tool that ignores Ctrl-C running (#274).
- A task's log, `~/Library/Logs/emu-task-<task workspace>.log`, is bounded as a schedule's is: a session's output is
  sanitized, prefixed `  | ` and capped at 4 MiB a session, and a log above 64 MiB is moved to `<log>.1` before the
  next runner writes to it. It grew without limit before (#263).
- `emu task cancel` right after `emu task send`, before the new session's runner was recorded, now marks the task
  cancelled and no session starts. The task ended without the mark, so no later `send` took it (#265).
- `emu task cancel` right after `emu task start`, before the runner was recorded, now stops the task. It printed
  `not started; nothing to stop`, and the task then ran (#271).
- `emu task forget` now removes the task's log and its `.1`, which stayed behind. What emu prints while a task's
  session runs and is imported, the import report included, now falls under the log's 4 MiB cap (#272).
- A claude lead now has `AskUserQuestion`, so it can put a decision to you as a structured choice, and the lead's guide
  names each tool's question tool. The tool reads and writes nothing and is not pre-approved in `permissions.allow`
  (#261).
- The session guide's "Task tools are not in this session" section names every lead-agent tool, including `task_info`,
  `task_status`, `task_cancel`, `issue_read` and `outbox_draft` (#262).
- `emu task ls` and `task_list` read the repo's imported refs and checked-out tips once per listing instead of once for
  each task, and keep the landed check of pushed branches, so a repeat listing no longer runs more git processes for
  each landed task (#248).
- The refusal of a `--tool` or `--model` pick that `task_tools` does not allow no longer prints a policy line that stops
  the policy loading: for a model on gemini it says emu passes gemini no model, and it says to delete a
  `[repo."PATH".task_tools]` sub-table and put the line under `[repo."PATH"]` (#247).
- A third Ctrl-C in `emu lead` kills everything the tool started, not only `srt`, including a process whose parent
  exited after the first press (#231).
- `emu lead omp` turns off omp's `goal` tool (`goal.enabled: false`), which omp 19.8.9 offered the model whatever
  `--tools` said, and `emu host check` fails on an omp profile that leaves it on. omp 19.8.9 is now the tested version,
  so a launch with it no longer warns that it is newer. (#241)
- `emu lead omp` prepares its read-only native-addon cache before opening the control socket. First launch after
  installing or upgrading omp no longer needs a separate unconfined launch. If preparation fails, emu reports the
  binary, cache path and cause. (#224)
- On macOS, a missing proxy VM helper image is now caught before any session. This is an image that `image.pin` does
  not pin for this build and that `emu build` has not made. `emu doctor` reports it as required, with the fix
  `emu build base`, then `emu vm golden linux`. `emu task start`, `emu task send` and `emu lead` refuse with
  `emu build base` before starting anything, where a lead's tasks used to end with "the proxy VM did not start". The
  README quickstart and `emu install`'s closing hint now say that `emu build refresh` supplies these images on macOS
  too.
- A release's tarball pulls its own images. Its images are now published and pinned before the release is tagged, and
  the release workflow refuses a tag whose `image.pin` or `linux-image.pin` does not match its sources. The v0.5.0
  tarball pinned none of its five images. `emu build refresh` built the session and helper images in a build VM, and
  `emu vm golden linux` refused, so the Linux route needed a checkout. See
  [docs/install.md](docs/install.md#images).
- A claude session now follows your host's commit-attribution setting. It used to add `Co-Authored-By: Claude ...` to
  every commit, because neither your settings nor the repo's untracked `.claude/settings.json` reaches the session.
  emu reads `attribution` and `includeCoAuthoredBy` from your user settings and the repo's `.claude/settings.json` and
  `.claude/settings.local.json` on the host, and passes only those keys to claude with `--settings`. No other setting
  is carried. codex, omp and gemini have no local setting to carry. See
  [docs/reference/owner-config.md](docs/reference/owner-config.md#commit-attribution).
- `emu run --issue`, `--pr`, `--issues` and `emu task start --issue` work with gh 2.108, whose `issue view` and `pr view`
  refuse the `authorAssociation` JSON field that emu asked for; an item's author association now comes from the REST API.
- `emu lead` no longer lets macOS system-library log lines ("Sandbox restriction", from omp's spell-check lookups the
  sandbox refuses on each key typed) land on omp's screen: when the terminal is the tool's standard error, NSLog lines
  go to `$EMU_STATE/host/<repo slug>.tool.log` and every other line still reaches the terminal.
- `emu lead` puts the terminal in raw mode before it starts the tool (srt does not let the tool do it), so omp no longer
  runs line-buffered with echo on and the terminal's answers to its queries no longer print as `^[[...` text.
- `emu lead omp` no longer opens omp's first-run setup: the profile copies `setupVersion` and the default model from
  your own omp configuration and nothing else of it. A second Ctrl-C within three seconds now ends a tool that ignored
  the first (SIGTERM; a third sends SIGKILL), so a stuck lead cannot trap the terminal.
- A task refused for naming issues of a public tracker on `task_net = "dev"` now says `task_net` (or `allow_public_tracker`) in the repo's policy, in both its warning and its `try:` line,
  where it said `--net llm`, which a task has no flag for.
- The tracker visibility lookup used `gh repo view -R`, which gh rejects, so every tracker was treated as public: a
  private `issues_repo` was refused on `--net dev` unless `allow_public_tracker` was set.
- `emu verify` and an import's verify start when the repo is on another volume than `EMU_TMP`, as with a repo on an
  external drive; the verify seed no longer needs a link across volumes and leaves nothing in the repo's `.git`.
- `emu vm install` run as root refuses before it writes anything under your state directory, and a permission error on
  emu's assets lock names the owner and the `chown` that fixes it.
- An import refuses a file over 256 MiB by name and size, with the fix, instead of failing with an unrelated message.
- On the macOS VM and Linux VM routes, `emu reap` no longer deletes a clone that was never exported because an earlier,
  exported session of the repo had the same pid. (#299)
- On the macOS VM and Linux VM routes, recovering the clone of a session that ended without an export no longer drops
  the sync, `--include` paths, context, `home_seed` files and siblings queued for the next session. (#282)
- `emu land` no longer deletes or overwrites a file you created at a path the landing adds while its window was open, or
  local edits in a file marked `assume-unchanged` or `skip-worktree`: it refuses the landing. A landing git itself
  refused without writing anything is no longer undone, so no file is touched (#287).
- `emu land` works in a sparse checkout when the commit changes files outside it, and leaves them out of the work tree.
  Before, the landing failed and left a journal that `emu land --abort` could not clear (#289).
- `emu land` no longer refuses a commit that turns a file or symlink into a directory or a directory into a file, or
  that renames a path only by letter case (#290).
- `emu land` no longer refuses a file stored with CRLF line endings, as "a git filter rewrote them", when git is set to
  convert line endings (`text=auto`, `core.autocrlf`) (#292).
- On the macOS VM and Linux VM routes, a SIGTERM or SIGHUP that arrived just before the tool started is no longer
  lost: no tool starts. (#297)
- On the macOS VM and Linux VM routes, a clone kept after lost egress, a second ^C or a cancelled recovery is flushed
  before the VM stops, and the repo's hosts are dropped from its slot. A disk-floor breach before the tool starts now
  exits 1 and names `--min-free`; it used to exit 130 as interrupted. (#298)
- On the macOS VM and Linux VM routes, `--timeout` counts from when the session has its VM slot, so time queued with
  `--wait` or spent on a leftover clone no longer shortens the session. `emu run --wait` now queues for a leftover
  clone's export too, and only `emu run` suggests `--wait`. A run warns when the shared login ends before the deadline.
  ^C while a leftover's export is queued or running now exits 130 without advising to discard the clone. (#296)
- `emu land` no longer drops a merge, cherry-pick or revert of your own when an old landing journal is left: it refuses,
  and `emu land --abort` drops the journal and leaves your work as it is (#330).
- An `emu land` series no longer stops after a commit that moves a checked-out submodule, and a landing that moved one
  is recorded or undone as any other. Run `git submodule update` afterwards (#329).
- `emu land --new-branch`: the retry command of a series that stopped at its first commit keeps `--new-branch`, and a
  branch such as `land` that keeps git from creating `land/...` is refused before the verify and the window (#327).
- The combined verify of an `emu land` series runs, and `emu rm --archive` completes a bundle, in a SHA-256 repo and
  when git's default object format differs from the repo's (#328).
- `emu land` without `--branch` works when the checked-out branch's upstream remote is a URL or a path (#328).
- `emu land` without `--branch` no longer offers emu's snapshots of uncommitted or stashed work (`emu-wip-export`,
  `emu-wip-worktree/*`, `emu-stash/*`): it lists them as left out, and `--branch` still lands one (#340).
- A git repository nested in the workspace no longer makes the export fail. It is left out and named, and `emu rm`,
  `emu gc --delete` and `emu run --fresh` keep its workspace unless you pass `--force`. `emu ls --json` adds
  `unimported.nested` (#283).
- `emu import` works again after the export of a detached HEAD or an unfinished rebase was interrupted. Commits that
  only the leftover `emu-detached-head` or `emu-rebasing-head` holds arrive on `emu-earlier-head/<commit>` (#284).
- New files are exported and counted as unimported work when the clone sets `status.showUntrackedFiles=no`, and a
  workspace on a branch without a commit is measured again (#314).
- On a case-insensitive volume, the macOS default, `emu import` no longer fails on every retry after a session renames a
  branch only by case, such as `Fix-login` to `fix-login`, or `Feat` to `feat/a`: the old ref is replaced (#331).
- Git LFS objects that `emu import` could not copy, after a failure or over the free-space budget, are asked for again
  by the next import of the workspace until the branch lands; before, they were never copied (#293).
- A task branch no longer reads as landed, pushed or superseded when the same lines were added or changed at another
  place in the same file, which let `emu task forget --landed` delete work that had not landed. The check needs git
  2.40; with an older git a rebased or squashed branch that changed again reads as not landed (#291).
- Merging the host's branch into a session branch no longer makes `emu import` and `emu-precheck` report the owner's own
  changes and secret findings as the session's. The final state is compared with every merge base (#294).
- A file or directory whose mode denies its owner no longer fails a VM session's export or the recovery of its clone,
  `emu clean` of read-only build output, or the refresh of a read-only `context` or `home_seed` copy (#285).
- A queued `emu sync` that fails in a VM no longer blocks every later session: the session starts with a warning. A
  renamed branch such as `rel` to `rel/1.0` syncs, and `emu task send --base` resets over an unfinished merge (#309).
- A tag with the same name as the checked-out branch no longer makes `emu run`, `emu sync` and `emu task start` fail
  with `has no branch "heads/main"`, and `verify`, `import` and `review` name the branch without `heads/` (#310).
- emu started from a git alias or hook no longer reads the repository in `GIT_DIR` in place of the one it was given,
  and no longer sets `core.bare` in yours. It ignores `GIT_DIR` and the related variables (#311).
- Ctrl-C, SIGTERM or SIGHUP during an import's verify run no longer kills `emu` after the refs are written. The run is
  cancelled and reported as not run, the results and the session record are saved, and a schedule is not paused by an
  import that was told to stop (#295).
- A schedule's saved outcome no longer survives `emu schedule rm`, a truncated outcome file pauses only its own schedule
  until `emu schedule resume` deletes it, and `emu import --task` no longer clears a refused-import pause (#344).
- A scheduled tick no longer judges its run by a task's session, and `emu schedule ls` no longer says a running
  schedule has not run yet after 64 KiB of session output (#345).
- `emu gc --delete` no longer deletes a workspace that was quarantined or used while `gc` ran, and `emu run`,
  `emu import` and `emu sync` no longer erase a quarantine set while they start (#312).
- A schedule that takes its tool from `policy.toml` now gets that tool's idle default, so `claude -p` is no longer
  stopped after 20 quiet minutes (#313).
- `emu run` no longer says the session sees an old clone when it has just made one, after a start that failed before
  the clone existed or after `--fresh --branch` (#339).
- `try:` lines now name `emu import --task` for a task's workspace, repeat a task start's `--issue` numbers and the
  work tree it ran in, and quote the repo path after `emu doctor --task` (#341).
- Encrypting a second instance's secrets no longer makes the first instance's unreadable: each encrypted file has its
  own Keychain item. Stores encrypted before keep working (#286).
- `emu secrets encrypt` no longer changes a value holding `$` or `#` and refuses a symlinked env file, which left the
  plaintext behind. Two commands that first open the MCP token store at once both start (#317).
- A failed `emu login add omp` no longer leaves a ChatGPT refresh token that `emu login ls` and `emu login rm` cannot
  see (#348).
- The log of MCP logins and token refreshes is now deleted after 90 days, like the rest of the MCP audit log (#349).
- `emu run` no longer deletes or re-clones an existing workspace when Docker fails, or you press Ctrl-C, while it
  checks for the workspace's volume. `emu rm`, `emu clean`, `emu import` and `emu sync` report such a failure instead
  of taking the volume for missing (#281).
- On a Linux host, `emu reap` no longer ends a session before `emu run`'s own `--timeout`, which left the session
  record and `emu task status` without the reason `deadline` (#308).
- When Docker restarts during a session on a Linux host, `emu run` says that the container is still there and leaves
  its watcher to enforce the limits and remove it (#336).
- On a Linux host, a session no longer fails to start when another session, a verify run or `emu reload` removes or
  joins a Docker network at the same moment (#337).
- A port published with `emu run --publish` on a Linux host keeps answering after downloads the browser aborted, and no
  longer cuts off a reply that starts more than half a second after the client stopped sending (#306).
- Sessions and verify runs start on a Linux host whose CPUs are not numbered 0 to N-1 (Docker in an LXC container with
  chosen cores, SMT off, offline CPUs) (#307).
- A `COMPOSE_PROJECT_NAME` in the environment no longer moves emu's proxy to another compose project on a Linux host. If
  a proxy was started that way, `docker rm -f emu-proxy emu-goproxy` clears it before the next `emu up` (#334).
- `emu reap` on an idle Linux host starts no docker command between its daily looks, and it cleans up in time zones such
  as Nepal's, whose containers it could not read (#335).
- On a Linux host with a strict umask and a user id other than 1000, sessions can read the commit hooks, the import
  pre-check, the MCP settings, the staged issues and the siblings, and verify runs their history (#338).
- Ending a session during an MCP token refresh no longer loses the login, a late 401 no longer refreshes a new token
  again, and a short network failure no longer stops refreshes (#318).
- An MCP call that is cut off or runs past 120 seconds now returns an error to the agent, idle MCP streams open at once,
  and ending an MCP session no longer reports a 502 (#319).
- `emu mcp login` works again after a logout with servers that check the callback URL exactly, and a running session no
  longer undoes a login or logout (#320).
- MCP write calls a task queued can now be listed, filed and dropped, with `emu mcp queue|show|file|drop|log
  --task NAME`, and `emu task result` reports them (#315).
- `emu mcp file` refuses a quarantined repo, so the write calls a suspect session queued are not sent (#316).
- `emu outbox --file` refuses a `close` draft with a comment when the issue is already closed. It used to drop the
  comment and record the draft as filed. When gh fails on such a draft, the next `--file` asks before sending it
  again, since the comment may be posted (#325).
- `emu outbox --file` exits 1 when a draft it was asked to send is refused, and drafts left unsent on one route no longer
  keep it from the other route's outbox (#326).
- `emu run --pr` leaves out the oldest comments and reviews of a pull request over 512 KiB, where comments went before
  older reviews. An outbox draft's `labels` may be a quoted list without brackets (#355).
- A second `emu vm golden linux` for the same images no longer breaks the golden sessions use, and a golden broken that
  way is replaced by the next run (#300).
- `emu vm golden linux --disk-gb N` makes a golden of that size when one of another size exists, and later runs keep it
  (#303).
- `emu vm golden create` downloads a deleted restore image again, and refuses to run twice at once (#332).
- A failed CLI match on the Linux VM route no longer leaves a repo with an image extension refused (#301).
- The Linux golden no longer takes image extensions built on an earlier session image (#302).
- `emu down`, `emu reload` and `emu vm proxy stop` no longer time out while a VM session runs, and `emu down` keeps the
  proxy VM down (#304).
- The proxy VM's egress forward answers 502 when a host stays unreachable for its whole retry time (#333).
- A `task send` that never reaches a session no longer hides the task's questions or drops your cancel hold, a failed
  `send --base` notifies that the text was not delivered, and a start or send interrupted before its runner was recorded
  can be tried again (#342).
- `emu task cancel` that arrives just as a session ends now ends the task instead of leaving it waiting or importing
  it (#343).
- A task text that starts with `@` (omp), or is the single word `review`, `resume`, `fork` or `help` (codex), now
  reaches the agent as its prompt (#350).
- Another repo's stale or mistyped `[repo]` table in `policy.toml` no longer stops a schedule's runs and imports, and
  an unknown key or a wrong type in one no longer stops `emu reap` from cleaning up VMs (#321).
- The 30 second limit on a key command in the env file now holds for a pipeline or a list, so a hung password manager
  no longer hangs `emu run` (#324).
- `emu denied --allow` runs made at the same time each keep their host in `policy.toml` (#351).
- A `[credential]` table whose `source` is also one of its own session variables loads, instead of failing every command
  (#351).
- After an image update with a newer Rust, `cargo` and `rustc` work again in repos that already had a session. The
  entrypoint removes the earlier image's toolchain links from `~/.rustup` and moves the default to the new image's
  toolchain (#288).
- `go get MODULE@BRANCH` through emu's proxy follows a branch whose name starts with `v` when it moves (#305).
- npm packages whose scope, or name within a scope, starts with `_`, `-` or `~` install through emu's proxy (#305).
- A client that disconnects while its download is queued no longer makes the proxy answer `503` to the others waiting
  for the same file (#305).
- On Linux, `emu doctor` no longer takes a commented-out crontab line for a scheduled `emu reap` (#346).
- fish completion offers only a command's own flags and subcommands. Generate the script again with
  `emu completion fish` (#347).
- The session entrypoint no longer joins its guide block to the last line of a `CLAUDE.md`, `AGENTS.md` or `GEMINI.md`
  without a final newline, and repairs files where it did. A Rust toolchain whose copy into HOME failed is discarded
  and seeded again at the next start (#354).
- A secret can no longer slip past the import's secret scan by being renamed, by a file name ending in a backslash
  (now a failed scan) or through your git config, and the path and hidden-character checks read merges and root
  commits whatever your `log.*` settings are. Renamed files are now scanned under their new name, so moving a file
  that holds a known finding blocks.
- On macOS, other Unicode spellings of a blocked path, such as `.lfsconﬁg`, no longer get past the import's path
  checks, and `ci_paths` and the workflow directories are matched the same way when `emu land` lists or refuses CI
  changes.
- A changed submodule pointer is listed at import, in `emu review` and in the `emu land` window, and blocks under
  `block_paths`, even when git is set to ignore the submodule.
- The review commands emu prints for blocked or reverted changes now show changes made in merge commits, and the
  outbox draft preview lists the hosts of upper-case links and images.
- `emu lead claude [repo] -- "PROMPT"` opens claude on the prompt, where claude read it as a tool name and exited
  (#322).
- An untracked symlink to a tracked file or directory no longer hides its target from the lead agent (#323).
- The "HOME changed" notice now names codex's `hooks.json`, `AGENTS.override.md`, `rules` and `skills`, omp's settings,
  instructions, MCP, extension, tool and plugin files under `.omp`, and `.agent` and `.agents`. The first start after
  the upgrade names those already in HOME, once. `home_exclude` now refuses these paths (#352).
- `emu host check` no longer fails a confined lead when the path of `EMU_STATE` holds a space (#353).
- On macOS a new session no longer joins a proxy VM that still allows hosts the policy has since removed. A session,
  verify run, build, golden provisioning or `emu up` restarts an unused proxy VM, and is refused, naming `emu reload`,
  while another emu process uses it. `emu policy check`, `emu policy show` and `emu doctor --task` warn about an older
  proxy VM.
- A repo's own hosts no longer stay allowed for a VM slot when its session ends while the proxy VM is booting, and a
  session that starts then no longer lacks its hosts.
- The MCP gateway filters tool lists and marks results on every stream, refuses repeated MCP headers, and limits its
  answers to a server's requests.
- The key forwarder passes only `alt=sse` in the query of a Gemini request.

### Security

- One import with very many blocked paths no longer makes the session record unreadable for every repo. An import's
  line holds at most 100 paths of each branch and counts the rest, and a line too long to read is skipped with a warning.
- A tracked `project.yml` that is a symlink, to `/dev/zero` or a huge file, no longer hangs emu or takes the host's
  memory: language detection reads it as route detection does.

## [0.5.0] - 2026-12-16

### Changed

- **Breaking:** on macOS, every Linux-route session now runs in a Linux VM and emu no longer uses Docker there. On a
  Linux host the route still uses containers. emu does not migrate workspaces kept in Docker volumes: bring your work
  back with the earlier emu first. See
  [Upgrading from an emu with the container route on macOS](docs/install.md#upgrading-from-an-emu-with-the-container-route-on-macos).
- `emu doctor` on macOS asks for no Docker; it checks `emu-vm`, `vm-pf` and the Linux golden, and names leftover Docker
  volumes with the command that removes them.
- The macOS VM route's tunnel, key forwarder and MCP gateway run in the proxy VM, and golden provisioning's package
  tunnel goes through it. `emu install` names the host `emu-keyproxy` and `emu-mcpgw` binaries it leaves behind.
- `emu denied` and `emu allowed` read the proxy log of the host's route.
- The session image's Node, Go and Rust stages move to Debian 13 (trixie).

### Added

- Linux VM sessions on macOS, in the pinned session image, with the container route's hardening.
- `docker = true` on a Linux VM session starts a rootless Docker Engine inside the VM; `verify_docker` runs there too,
  with images pulled through a read-only image route on the proxy.
- `emu build` on macOS pulls the published images into a host image cache, or builds them in a throwaway Linux VM.
  `emu vm golden linux` loads the pinned images from that cache with no host Docker.
- `emu task forget` removes finished tasks, and `--landed` removes the ones whose work has landed. `emu task ls` hides
  finished tasks older than 14 days whose work it cannot place; `--all` lists them.
- emu notices when a task's branch was squashed after you rebased it on the host, and counts it as landed.

### Removed

- **Breaking:** the container route on macOS.

### Fixed

- A Linux VM session starts on a Mac where Docker is not running; `emu run` probes Docker only for a container session.
- The proxy reconfigures only once it sees the session files written, so a session no longer starts with a stale host
  list.
- A repo's `allow_dev`, `allow_llm` and `verify_allow` lists refuse the image registry hosts.
- `emu reap` and `emu run` sweep the key-forwarder and MCP-gateway networks left behind when a session's own network is
  gone.
- Linux VM disks are attached with full sync.

## [0.4.0] - 2026-12-14

### Added

- `emu-vm` boots Linux guests on Apple's virtualization framework: a bundle's platform (macOS or Linux) drives `run`
  and `clone`, and `linux-create` makes a Linux bundle from a raw arm64 EFI image.
- emu builds, publishes and pins its Linux guest image (Debian 13, hardened `sshd`, a guest firewall loaded before the
  network, Docker off at boot). `emu vm golden linux` pulls it.

## [0.3.0] - 2026-12-14

### Added

- `emu task ls` lists tasks, and `--wait` waits on several; the `task_list` MCP tool does the same.
- `emu task start --wait` queues the task when the machine cap is full.
- Conflicts between finished task branches are reported before landing.
- `emu land --push` pushes a reviewed task branch.
- `emu doctor --task` checks a repo's task setup.
- `emu outbox --task` reads, shows and files a task's drafts.
- A task whose session exited non-zero can be continued, and the provider's error cause is recorded. A task can also
  be continued from the host's rebased or squashed version of its work.
- Every task's seed bundles the repo's trunk.
- `emu import` lists container build files for review.
- `emu rm --archive DIR` saves a workspace's commits as bundles in `DIR` before it removes the workspace.
- A configurable verify time limit and verify-time hosts.
- The repo-only policy keys `docker`, `verify_docker` and `docker_mem`. They are refused until the Linux VM route
  gets its Docker Engine.

### Changed

- A task start blocked by an old workspace's record names `emu rm` of that workspace.

### Fixed

- The machine cap and the macOS VM slots are shared by every emu instance on the host, not counted per instance.
- Proxy bring-up is serialized across emu processes.
- A task reports only the branches it changed, and lists the rest as unchanged.
- A linked git worktree resolves to its main checkout for task records.
- `emu outbox --task` refuses to file a task's drafts while its repo is quarantined.
- The session image's `semgrep` dependencies are updated for advisory fixes.

## [0.2.0] - 2026-12-13

### Added

- Per-repo `allow_dev` and `allow_llm` hosts, on both the container route and the macOS VM route. `emu policy check`
  and `emu denied --allow` take `--repo`.
- `emu import` and `emu verify` run a repo's verify command on the macOS VM route.
- Verify installs dependencies from the committed lockfile through the read-only registry proxy, which also serves Hex
  and rustup. A failed run tells upstream fetch errors from test failures.
- Git LFS content in sessions.
- `semgrep` in the base image.
- The `web-test` template installs Firefox and WebKit on request (`PLAYWRIGHT_BROWSERS`).
- A `siblings` entry that names a directory beside the repo is placed in the session's `/work` (`~/work` on the macOS
  VM route) as a read-only copy.
- `EMU_INSTANCE=NAME` gives an emu its own proxy, containers, images and directories, for integration tests.

### Changed

- Container sessions are pinned to a CPU set, so `nproc` reports the CPU cap.

### Fixed

- `emu run`, `emu up` and `emu reload` no longer recreate the proxy under a running golden provision, doctor clone or
  VM verify run.

## [0.1.1] - 2026-12-09

### Added

- `emu install` copies the binaries into `~/.local/bin` and loads the reaper LaunchAgent; `just install` runs it, and
  the release tarball installs with `./emu install`.
- Each tagged release attaches a macOS arm64 tarball with its SHA-256 and a build attestation.

## [0.1.0] - 2026-12-09

### Added

- First release: emu runs Claude Code, Codex, Gemini CLI and omp in a locked-down container or macOS VM against a
  private clone of a repo, with egress limited to an allowlist proxy and hard CPU and memory caps.

[Unreleased]: https://github.com/jpease/emu/compare/v0.6.1...HEAD
[0.6.1]: https://github.com/jpease/emu/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/jpease/emu/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/jpease/emu/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/jpease/emu/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/jpease/emu/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/jpease/emu/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/jpease/emu/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/jpease/emu/releases/tag/v0.1.0
