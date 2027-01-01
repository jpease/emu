# Commands

Every `emu` command, grouped by task, with the page that documents it. `emu help all` prints the same list, and
[Arguments and help](running.md#arguments-and-help) covers help. Every command takes `--no-input`: it never prompts, and
a command that would ask fails with `error:` and `try:` lines (see [Unattended use](../guides/unattended-use.md)).
Commands emu starts itself (a schedule's tick, a task's runner, the proxy VM's supervisor) are not listed.

Contents:

- [Run and land work](#run-and-land-work)
- [Inspect and review](#inspect-and-review)
- [Workspaces and cleanup](#workspaces-and-cleanup)
- [Network and allowlist](#network-and-allowlist)
- [Credentials](#credentials)
- [VM and images](#vm-and-images)
- [Admin and diagnostics](#admin-and-diagnostics)
- [Advanced commands](#advanced-commands): [issue drafts](#issue-drafts), [MCP servers](#mcp-servers),
  [lead agents and tasks](#lead-agents-and-tasks), [schedules](#schedules)

## Run and land work

| Command | What it does | Section |
| --- | --- | --- |
| `run [tool] [repo]` | Runs an agent on a clone of the repo; the tool may come from `policy.toml`. `--workspace NAME` runs a [second session](running.md#a-second-session-on-one-repo). | [Running sessions](running.md#options) |
| `import [--json] [--accept-risky] [--accept-secrets] [--workspace NAME \| --task NAME] [repo]` | Brings the agent's work back as refs, or that of a named workspace or a task. | [The import report](review.md#the-import-report) |
| `land [--json] [--new-branch] [repo]` | Lands all ready branches after confirmation; `[--workspace NAME \| --task NAME] --branch NAME` (repeatable) picks commits, `--apply` stages one, `--push` pushes one for a pull request, `land --abort [repo]` undoes an interrupted landing. | [Landing a commit](landing.md#landing-a-commit) |
| `land --import [--workspace NAME] [--new-branch] [repo]` | Imports, prints each ready branch's diff, then lands them after confirmation. | [Importing and landing in one step](landing.md#importing-and-landing-in-one-step) |
| `sync [--workspace NAME] [--branch NAME] [repo]` | Fetches the host's branch into the workspace's `refs/host/`; refused while a session is live. | [Iterating on a repo](../guides/iterating-on-a-repo.md) |

## Inspect and review

| Command | What it does | Section |
| --- | --- | --- |
| `review [--json] [--workspace NAME \| --task NAME] [--branch NAME] [repo]` | Lists imported branches or shows one's commits and diff, running no repo code. | [Reviewing imported work](review.md#the-branch-view) |
| `diff [--workspace NAME \| --task NAME] [repo]` | Shows what a running session has changed since its seed, committed or not; the session keeps running. | [A running session](review.md#a-running-session) |
| `verify [--json] [--workspace NAME \| --task NAME] [--branch NAME] [repo]` | Runs `verify` on `HEAD` or an imported branch; exits 1 when flagged. | [Verifying imported branches](verify.md#verifying-imported-branches) |
| `verify --suggest [repo]` | Prints policy lines for a `verify` command from the repo's justfile; runs and writes nothing. | [Finding a command](verify.md#finding-a-command-emu-verify---suggest) |
| `log [--json] [repo]` | Prints the repo's session record. | [Reading the record](session-record.md#reading-the-record) |

## Workspaces and cleanup

| Command | What it does | Section |
| --- | --- | --- |
| `ls [--json]` | Lists workspaces (size, last use, unimported work, source repo) and the use of each limit ([capacity](workspaces.md#capacity)). | [Listing workspaces](workspaces.md#listing-workspaces) |
| `disk` | Shows what emu keeps on disk, its size and the command that frees it; deletes nothing. | [Disk use](workspaces.md#disk-use-emu-disk) |
| `rm [--force] [--archive DIR] [--workspace NAME] [repo\|workspace]` | Deletes workspaces and HOMEs after asking; refused while live or unimported, unless `--force`. | [Removing workspaces](workspaces.md#removing-workspaces) |
| `gc [--json] (--older-than AGE \| --larger-than SIZE)... [--delete [--force]]` | Lists idle matching workspaces without unimported work; `--delete` removes them after asking. | [Removing old workspaces](workspaces.md#removing-old-workspaces-emu-gc) |
| `clean [--home \| --caches \| --lang NAME[,NAME]...] [--force] [--workspace NAME] [repo\|workspace]` | Deletes a repo's build output (`target/`, `node_modules/`, ...) after asking; `--caches` also its HOME dependency caches, and `--home` deletes the repo's HOME instead. | [Cleaning](build-output.md#cleaning-build-output-and-home) |
| `transcripts ls [--json] [repo\|workspace]` | Lists archived agent transcripts. | [Transcripts](session-record.md#transcripts) |
| `transcripts rm [--force] REPO` | Deletes a repo's archived transcripts after asking. Only `emu gc --delete` with `transcript_max_age` set deletes any otherwise. | [Transcripts](session-record.md#transcripts) |
| `quarantine [--lift] [repo]` | Stops sessions and freezes workspaces for inspection; run, import, sync, clean and schedules refuse them. | [Quarantine](session-record.md#quarantine) |

## Network and allowlist

| Command | What it does | Section |
| --- | --- | --- |
| `denied [--json] [--session NAME] [--repo PATH] [--all] [N]` | Shows the last N (default 40) denied proxy requests; `--all` adds macOS VM background traffic. | [Reading the proxy log](allowlist.md#reading-the-proxy-log) |
| `denied --allow HOST [--net llm\|dev] [--repo PATH] [--yes]` | Adds HOST to `allow_dev` or `allow_llm`, global or repo, after confirmation. | [Checking a host](allowlist.md#checking-a-host) |
| `allowed [--json] [N]` | Shows the last N allowed proxy requests. | [Reading the proxy log](allowlist.md#reading-the-proxy-log) |
| `up` | Starts the egress proxy. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `down` | Stops the egress proxy. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `reload` | Restarts the proxy after you edit the global `allow_dev` or `allow_llm`. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `policy check [--json] HOST [--net llm\|dev] [--repo PATH]` | Says whether each profile allows HOST, and which entry decides. | [Checking a host](allowlist.md#checking-a-host) |

## Credentials

| Command | What it does | Section |
| --- | --- | --- |
| `login add [--force] codex\|omp` | Logs in from the host, for every session of that tool. | [codex login](logging-in.md#the-shared-codex-login), [omp login](logging-in.md#the-shared-omp-login) |
| `login ls [--json]` | Lists the stored logins: account, email, access token expiry, last refresh. | [codex login](logging-in.md#the-shared-codex-login) |
| `login rm [--force] codex\|omp` | Revokes the stored login at the provider and deletes it, after asking. | [codex login](logging-in.md#the-shared-codex-login), [omp login](logging-in.md#the-shared-omp-login) |
| `secrets encrypt` | Encrypts the env file `~/.config/emu/env` at rest with dotenvx, its private key in the login Keychain (once). | [Encrypting the env file](logging-in.md#encrypting-the-env-file) |
| `secrets set NAME` | Sets one secret in the encrypted env file from standard input. | [Encrypting the env file](logging-in.md#encrypting-the-env-file) |

## VM and images

| Command | What it does | Section |
| --- | --- | --- |
| `build [--local] refresh \| all \| base [NAME ...] \| NAME ...` | Rebuilds what is out of date, or builds the agent image (`emu:latest`) and its image extensions. | [Building images](images.md#building-images-emu-build) |
| `build --print NAME` | Prints an image extension's Dockerfile and builds nothing. | [Debian packages](images.md#debian-packages-apt) |
| `pins reset [TOOL ...]` | Removes the agent CLI overrides a match on `emu run` wrote, of the tools named or every tool, and says what to rebuild. | [Undoing a match](cli-match.md#undoing-a-match-emu-pins-reset) |
| `vm install` | Installs the macOS VMs' root-owned pf helper `vm-pf` and the sudoers rule that runs it (needs sudo; run once; the Linux route needs neither). | [Setup](../apple.md#setup) |
| `vm uninstall` | Removes them; refused while `vm-pf`'s pf rules are loaded. | [Uninstalling](../install.md#uninstalling) |
| `vm doctor` | Verifies `vm-pf` and its sudoers rule against this binary, shows the pf state, checks `emu-vm`'s entitlement, then checks the golden image. | [Setup](../apple.md#setup) |
| `vm open [--allow-host HOST]... [--admin] [--share DIR] [--mem SIZE] [--cpus N]` | Opens a throwaway clone of the newest golden in a window to test by hand, through emu's proxy, and deletes it when the VM ends. | [Opening a VM by hand](../apple.md#opening-a-vm-by-hand) |
| `vm golden create [--manual] [--ui-automation on\|off] [IPSW]` | Installs macOS into `vm_dir/base.bundle` and sets up its admin account; `--manual` does the Setup Assistant step by hand; `--ui-automation on` lets [macOS UI tests](../apple.md#ui-tests) run in sessions. | [Setting up the base image](../apple.md#setting-up-the-base-image) |
| `vm golden provision [--trial NAME]` | Provisions a clone of the base over ssh and publishes it as the newest golden (`--trial`: builds a trial golden instead). | [Trial goldens](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden rm NAME` | Deletes a trial golden, or an older golden. | [Trial goldens](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden ls` | Lists the golden images in `vm_dir` and marks the one sessions clone. | [Trial goldens](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden linux [--file ARCHIVE] [--disk-gb N]` | Pulls and verifies the pinned Linux guest image and makes the Linux golden from it, with the session image. | [Linux guest image](linux-vm-route.md#linux-guest-image) |
| `vm proxy status` | Shows whether this instance's proxy VM (Squid, the Go module proxy and the key forwarders of the VM routes) runs. | [The proxy VM](linux-vm-route.md#the-proxy-vm) |
| `vm proxy stop` | Shuts this instance's proxy VM down; the next VM session starts it again. | [The proxy VM](linux-vm-route.md#the-proxy-vm) |

## Admin and diagnostics

| Command | What it does | Section |
| --- | --- | --- |
| `doctor [--json] [--task REPO]`, `doctor --task REPO --hooks`, `doctor --legacy` | Checks host requirements and prints fixes; `--task` checks REPO's task setup, `--hooks` its commit hooks, `--legacy` old workspace volumes. | [Checking the host](doctor.md) |
| `policy init` | Writes a starter `policy.toml` in the config directory with every default commented out; refuses to overwrite a file. | [Policy file](policy-file.md) |
| `policy show [--json] [repo]` | Prints the run defaults `policy.toml` gives the repo, with their sources. | [Checking the result](policy-file.md#checking-the-result-emu-policy-show) |
| `reap` | Stops containers past `--timeout` or below `--min-free`, removes orphan forwarders and exported macOS clones. | [Session watchers](environment.md#session-watchers) |
| `setup` | Takes this host from an unpacked release to a first session: install, `PATH`, images, model key, `doctor`. Skips the steps that are done. | [Setting up](../install.md#setting-up-emu-setup) |
| `upgrade` | Run from a new build, brings this host up to date with it: binaries, pf helper, images, goldens, proxy. Stops first at live sessions and unexported VM work. | [Upgrading](../install.md#upgrading) |
| `install [--dry-run]` | Copies emu and the binaries beside it into `~/.local/bin`. On macOS it also loads the reap LaunchAgent; on Linux it prints how to schedule `emu reap`. | [Installing](../install.md#installing) |
| `completion zsh\|fish` | Prints a shell completion script. | [Shell completion](environment.md#shell-completion) |
| `version` | Prints the version, commit and embedded asset digest. | [Implementation and environment](environment.md#implementation-and-environment) |

## Advanced commands

The run, import, review and land loop needs none of these. They serve lead agents, delegated tasks, schedules, remote
MCP servers and issue drafts.

### Issue drafts

| Command | What it does | Section |
| --- | --- | --- |
| `outbox [--workspace NAME \| --task NAME \| --lead] [--json \| --show NAME \| --file [--yes (--sum NAME=SHA256 ... \| --reviewed DIGEST)] [--accept-secret NAME ...]] [repo]` | Lists, shows or sends (host `gh`, after confirmation) session issue drafts, or the lead's with `--lead`. | [Listing drafts](github-outbox.md#listing-drafts-emu-outbox), [Sending drafts](github-outbox.md#sending-drafts-emu-outbox---file) |

### MCP servers

| Command | What it does | Section |
| --- | --- | --- |
| `mcp login [--new-issuer] NAME` | OAuth login to a policy MCP server; tokens stay on the host. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp logout NAME` | Revokes and deletes an MCP server's login. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp status` | Lists the policy's MCP servers and their logins, never a token. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp tools NAME [--approve [TOOL...]]` | Lists a server's tools, class and approval; `--approve` approves them. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp log [repo] [--workspace NAME \| --task NAME] [--json]` | Prints the repo's MCP audit log, never arguments or tokens. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp queue [repo] [--workspace NAME \| --task NAME] [--json]` | Lists queued MCP write calls. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp show ID [repo] [--workspace NAME \| --task NAME]` | Prints one queued MCP call with its arguments exactly as stored. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp file [repo] [ID...] [--workspace NAME \| --task NAME] [--yes]` | Runs queued MCP calls on the host after confirming each at a terminal. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp drop ID [repo] [--workspace NAME \| --task NAME]` | Deletes one queued MCP call without running it. | [MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |

### Lead agents and tasks

| Command | What it does | Section |
| --- | --- | --- |
| `host setup claude\|codex\|omp [--print] [--web] [--domain HOST ...] [--mcp-config FILE] [--refresh] [repo]` | Writes the lead's lock-down profile with options; `lead` writes a default one. | [Lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `lead claude\|codex\|omp [repo] [-- TOOL-ARGUMENT ...]` | Starts the lead agent under `srt`, serving the control surface outside the sandbox. | [Lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `host check [repo]` | Checks profiles and confinement, and lists what a profile cannot restrict. | [Lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `host serve [repo]` | Serves the repo's task tools (MCP) on an owner-only socket. | [The task control surface](host-agents.md#the-task-control-surface-emu-host-serve) |
| `task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]` | Starts task NAME detached in its own workspace; returns at once. | [Starting a task](delegated-tasks.md#starting-a-task) |
| `task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]` | Lists the repo's tasks; `--wait` blocks until one stops running. | [Listing tasks](delegated-tasks.md#listing-tasks-and-waiting-on-them) |
| `task conflicts [--json] [repo]` | Lists conflicts among finished tasks' branches and the checked-out branch. | [Conflicts](delegated-tasks.md#imported-branches-and-conflicts) |
| `task status [--json] NAME [repo]` | Shows state, activity, branches and next steps. | [Status and result](delegated-tasks.md#status-result-and-the-handoff-note) |
| `task result [--json] NAME [repo]` | Shows branches, report flags, drafts and handoff note. | [Status and result](delegated-tasks.md#status-result-and-the-handoff-note) |
| `task send NAME --text TEXT [repo]` | Resumes a waiting, imported, cancelled or failed task's conversation. | [Answering a waiting task](delegated-tasks.md#answering-a-waiting-task) |
| `task cancel NAME [repo]` | Stops the task's session (or ends a waiting task) and keeps its workspace. | [Ending a task](delegated-tasks.md#ending-cancelling-and-forgetting-a-task) |
| `task forget (NAME \| --names NAMES \| --landed) [repo]` | Removes finished tasks' workspaces and records, and imported refs once landed. | [Ending a task](delegated-tasks.md#ending-cancelling-and-forgetting-a-task) |

### Schedules

| Command | What it does | Section |
| --- | --- | --- |
| `schedule add NAME (--every DUR \| --at HH:MM) [--repo DIR] [--notify] [--max-load N] [--quiet HH:MM-HH:MM] [--yes] -- RUN_ARGS...` | After confirmation, installs a LaunchAgent running `emu run RUN_ARGS`, then `emu import` on exit 0. | [Adding a schedule](../guides/scheduled-runs.md#adding-a-schedule) |
| `schedule ls [--json]` | Lists schedules: timer, repo, stored `emu run` arguments, last result. | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |
| `schedule rm [--force] NAME` | Unloads a schedule's LaunchAgent and deletes it (its log is kept). | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |
| `schedule resume NAME` | Runs a schedule again after a refused import paused it. | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |
