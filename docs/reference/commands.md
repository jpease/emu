# Commands

Every `emu` command and subcommand, grouped by what you want to do. The last column goes to the page and section that
document it. `emu help all` prints the same list from the program, `emu help CMD` (or `emu CMD --help`) prints one
command's options with a link to the page that documents it, and [Arguments and help](running.md#arguments-and-help)
says how help behaves.

Every command takes `--no-input`: it never prompts, and a command that would ask fails with an `error:` line and a
`try:` line naming the command to run instead (see [Unattended use](../guides/unattended-use.md)). A few commands are
not listed because emu starts them itself: the timer tick of a schedule, a task's detached runner and the proxy VM's
supervisor.

Contents:

- [Run and land work](#run-and-land-work)
- [Inspect and review](#inspect-and-review)
- [Workspaces and cleanup](#workspaces-and-cleanup)
- [Network and allowlist](#network-and-allowlist)
- [Credentials and MCP servers](#credentials-and-mcp-servers)
- [VM and images](#vm-and-images)
- [Lead agents and tasks](#lead-agents-and-tasks)
- [Schedules](#schedules)
- [Admin and diagnostics](#admin-and-diagnostics)

## Run and land work

| Command | What it does | Section |
| --- | --- | --- |
| `run [tool] [repo]` | Runs an agent on a clone of the repo; the tool may come from `policy.toml`. | [Running sessions](running.md#options) |
| `import [--json] [--accept-risky] [--task NAME] [repo]` | Brings the agent's work back, or task NAME's, as refs you can review. | [The import report](review.md#the-import-report) |
| `land [--json] [--new-branch] [repo]` | Lands every branch that is ready as one series, after your confirmation; `--branch NAME [--task NAME]` (repeatable) names the commits instead, `--apply` stages one, `--push` pushes one for a pull request, and `land --abort [repo]` undoes an interrupted landing. | [Landing a commit](landing.md#landing-a-commit) |
| `sync [--branch NAME] [repo]` | Fetches the host's branch into `refs/host/` in the repo's workspace; refused while a session is live. | [Iterating on a repo](../guides/iterating-on-a-repo.md) |

## Inspect and review

| Command | What it does | Section |
| --- | --- | --- |
| `review [--json] [--task NAME] [--branch NAME] [repo]` | Lists imported branches, or shows one's commits and diff, without running repo code. | [Reviewing imported work](review.md#the-branch-view) |
| `verify [--json] [--task NAME] [--branch NAME] [repo]` | Runs the policy `verify` command now, as `emu import` does, against `HEAD` or an imported branch; exits 1 when its result flags the commit. | [Verifying imported branches](verify.md#verifying-imported-branches) |
| `outbox [--task NAME \| --lead] [--json \| --show NAME \| --file [--yes (--sum NAME=SHA256 ... \| --reviewed DIGEST)] [--accept-secret NAME ...]] [repo]` | Lists, shows or sends (with the host's `gh`, after confirmation) the issue drafts a session wrote, or with `--lead` the lead agent's. | [Listing drafts](github-outbox.md#listing-drafts-emu-outbox), [Sending drafts](github-outbox.md#sending-drafts-emu-outbox---file) |
| `log [--json] [repo]` | Prints the repo's session record: each session's tool, profile, flags, start, end and why, imports and filed drafts. | [Reading the record](session-record.md#reading-the-record) |

## Workspaces and cleanup

| Command | What it does | Section |
| --- | --- | --- |
| `ls [--json]` | Lists workspaces on both routes: size, last use, work `emu import` has not brought back, source repo. | [Listing workspaces](workspaces.md#listing-workspaces) |
| `rm [--force] [--archive DIR] [repo\|workspace]` | Deletes a repo's workspaces and HOMEs after asking; refused while a session is live or work is unimported, unless `--force`. | [Removing workspaces](workspaces.md#removing-workspaces) |
| `gc [--json] (--older-than AGE \| --larger-than SIZE)... [--delete [--force]]` | Lists idle workspaces that match every criterion and hold no unimported work; `--delete` removes them after asking. | [Removing old workspaces](workspaces.md#removing-old-workspaces-emu-gc) |
| `clean [--home \| --caches \| --lang NAME[,NAME]...] [--force] [repo\|workspace]` | Deletes a repo's build output (`target/`, `node_modules/`, ...) after asking; `--caches` also its HOME dependency caches, and `--home` deletes the repo's HOME instead. | [Cleaning build output and HOME](build-output.md#cleaning-build-output-and-home) |
| `transcripts ls [--json] [repo\|workspace]` | Lists the repos with archived agent transcripts, or one repo's snapshots, one per session, with the files each holds. | [Transcripts](session-record.md#transcripts) |
| `transcripts rm [--force] REPO` | Deletes a repo's archived transcripts after asking. Nothing else deletes them, `emu rm` included. | [Transcripts](session-record.md#transcripts) |
| `quarantine [--lift] [repo]` | Stops the repo's sessions and freezes its workspaces for inspection: run, import, sync, clean and schedules refuse them. | [Quarantine](session-record.md#quarantine) |

## Network and allowlist

| Command | What it does | Section |
| --- | --- | --- |
| `denied [--json] [--session NAME] [--repo PATH] [--all] [N]` | Shows the last N (default 40) denied proxy requests; `--all` adds macOS VM background traffic. | [Reading the proxy log](allowlist.md#reading-the-proxy-log) |
| `denied --allow HOST [--net llm\|dev] [--repo PATH] [--yes]` | Adds HOST to `allow_dev` or `allow_llm` in `policy.toml`, globally or in the repo's table, after confirmation. | [Checking a host](allowlist.md#checking-a-host) |
| `allowed [--json] [N]` | Shows the last N allowed proxy requests. | [Reading the proxy log](allowlist.md#reading-the-proxy-log) |
| `up` | Starts the egress proxy. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `down` | Stops the egress proxy. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `reload` | Restarts the proxy after you edit the global `allow_dev` or `allow_llm`. | [Reloading the proxy](allowlist.md#reloading-the-proxy) |
| `policy check [--json] HOST [--net llm\|dev] [--repo PATH]` | Checks whether the proxy allows HOST on each profile, and which entry decides it. | [Checking a host](allowlist.md#checking-a-host) |

## Credentials and MCP servers

| Command | What it does | Section |
| --- | --- | --- |
| `login add [--force] codex\|omp` | Logs in from the host; every session of that tool, in every repo, uses the login. | [The shared codex login](logging-in.md#the-shared-codex-login), [The shared omp login](logging-in.md#the-shared-omp-login) |
| `login ls [--json]` | Lists the stored logins: account, email, access token expiry, last refresh. | [The shared codex login](logging-in.md#the-shared-codex-login) |
| `login rm [--force] codex\|omp` | Revokes the stored login at the provider and deletes it, after asking. | [The shared codex login](logging-in.md#the-shared-codex-login), [The shared omp login](logging-in.md#the-shared-omp-login) |
| `secrets encrypt` | Encrypts the env file `~/.config/emu/env` at rest with dotenvx, its private key in the login Keychain (once). | [Encrypting the env file](logging-in.md#encrypting-the-env-file) |
| `secrets set NAME` | Sets one secret in the encrypted env file from standard input. | [Encrypting the env file](logging-in.md#encrypting-the-env-file) |
| `mcp login [--new-issuer] NAME` | Logs in to a `policy.toml` MCP server with OAuth in the host's browser; the tokens stay on the host. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp logout NAME` | Revokes and deletes an MCP server's login. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp status` | Lists the policy's MCP servers and their logins, never a token. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp tools NAME [--approve [TOOL...]]` | Lists an MCP server's tools, their policy class and approval; `--approve` approves the current definitions. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp log [repo] [--task NAME] [--json]` | Prints the MCP gateway's audit log of the repo: requests, queued calls and their filing, never arguments or tokens. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp queue [repo] [--task NAME] [--json]` | Lists the MCP write calls sessions queued for you to confirm. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp show ID [repo] [--task NAME]` | Prints one queued MCP call with its arguments exactly as stored. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp file [repo] [ID...] [--task NAME] [--yes]` | Runs queued MCP calls on the host after confirming each at a terminal. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| `mcp drop ID [repo] [--task NAME]` | Deletes one queued MCP call without running it. | [Remote servers through the MCP gateway](mcp-servers.md#remote-servers-through-the-mcp-gateway) |

## VM and images

| Command | What it does | Section |
| --- | --- | --- |
| `build [--local] refresh \| all \| base [NAME ...] \| NAME ...` | Rebuilds what is out of date, or builds the agent image (`emu:latest`) and its image extensions. | [Building images](images.md#building-images-emu-build) |
| `pins reset [TOOL ...]` | Removes the agent CLI overrides a match on `emu run` wrote, of the tools named or every tool, and says what to rebuild. | [Undoing a match](cli-match.md#undoing-a-match-emu-pins-reset) |
| `vm install` | Installs the macOS VMs' root-owned pf helper `vm-pf` and the sudoers rule that runs it (needs sudo; run once; the Linux route needs neither). | [Setup](../apple.md#setup) |
| `vm uninstall` | Removes them; refused while `vm-pf`'s pf rules are loaded. | [Uninstalling](../install.md#uninstalling) |
| `vm doctor` | Verifies `vm-pf` and its sudoers rule against this binary, shows the pf state, checks `emu-vm`'s entitlement, then checks the golden image. | [Setup](../apple.md#setup) |
| `vm golden create [--manual] [IPSW]` | Installs macOS into `vm_dir/base.bundle` and sets up its admin account; `--manual` does the Setup Assistant step by hand. | [Setting up the base image](../apple.md#setting-up-the-base-image) |
| `vm golden provision [--trial NAME]` | Provisions a clone of the base over ssh and publishes it as the newest golden (`--trial`: builds a trial golden instead). | [Trying a golden without replacing the current one](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden rm NAME` | Deletes a trial golden, or an older golden. | [Trying a golden without replacing the current one](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden ls` | Lists the golden images in `vm_dir` and marks the one sessions clone. | [Trying a golden without replacing the current one](../apple.md#trying-a-golden-without-replacing-the-current-one) |
| `vm golden linux [--file ARCHIVE] [--disk-gb N]` | Pulls and verifies the pinned Linux guest image and makes the Linux golden from it, with the session image. | [Linux guest image](linux-vm-route.md#linux-guest-image) |
| `vm proxy status` | Shows whether this instance's proxy VM (Squid, the Go module proxy and the key forwarders of the VM routes) runs. | [The proxy VM](linux-vm-route.md#the-proxy-vm) |
| `vm proxy stop` | Shuts this instance's proxy VM down; the next VM session starts it again. | [The proxy VM](linux-vm-route.md#the-proxy-vm) |

## Lead agents and tasks

| Command | What it does | Section |
| --- | --- | --- |
| `host setup claude\|codex\|omp [--print] [--web] [--domain HOST ...] [--mcp-config FILE] [--refresh] [repo]` | Writes the lead agent's lock-down profile with options: its configuration and the `srt` settings that confine the tool itself. Needed only to set options; `lead` writes a default profile on first use. | [The lead agent's lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `lead claude\|codex\|omp [repo] [-- TOOL-ARGUMENT ...]` | Starts the lead agent: checks `emu doctor --task`, writes a default profile on first use, serves the control surface outside the sandbox and runs the tool under `srt` with its profile. | [The lead agent's lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `host check [repo]` | Checks the profiles, that each tool in the repo runs under `srt`, and lists what a profile cannot restrict. | [The lead agent's lock-down profile](host-agents.md#the-lead-agents-lock-down-profile) |
| `host serve [repo]` | Serves the repo's task tools to a lead agent (MCP) on an owner-only socket, bound to that repo. | [The task control surface](host-agents.md#the-task-control-surface-emu-host-serve) |
| `task start NAME --prompt TEXT [--base BRANCH] [--tool TOOL] [--model MODEL] [--issue N]... [--wait] [repo]` | Starts task NAME detached in a workspace of its own on the repo's policy tool and caps; returns at once with its state. | [Starting a task](../guides/delegated-tasks.md#starting-a-task) |
| `task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]` | Lists every task of the repo: state, start, deadline, branch count, verify result and conflicts; `--wait` blocks until a listed task stops running. | [Listing tasks and waiting on them](../guides/delegated-tasks.md#listing-tasks-and-waiting-on-them) |
| `task conflicts [--json] [repo]` | Says which finished tasks' branches conflict with the checked-out branch or each other, and on which paths. | [Imported branches and conflicts](../guides/delegated-tasks.md#imported-branches-and-conflicts) |
| `task status [--json] NAME [repo]` | Shows where the task stands: state, exit status, a running task's latest messages and tool calls, each imported branch's state and the next steps. | [Status, result and the handoff note](../guides/delegated-tasks.md#status-result-and-the-handoff-note) |
| `task result [--json] NAME [repo]` | Shows what the task produced: branches, commits, import report flags, verify state, outbox drafts and the agent's handoff note. | [Status, result and the handoff note](../guides/delegated-tasks.md#status-result-and-the-handoff-note) |
| `task send NAME --text TEXT [repo]` | Answers a waiting task, follows up on an imported one, or continues a cancelled or failed one, by resuming its conversation in a new session. | [Answering a waiting task](../guides/delegated-tasks.md#answering-a-waiting-task) |
| `task cancel NAME [repo]` | Stops the task's session (or ends a waiting task) and keeps its workspace. | [Ending, cancelling and forgetting a task](../guides/delegated-tasks.md#ending-cancelling-and-forgetting-a-task) |
| `task forget (NAME \| --names NAMES \| --landed) [repo]` | Retires finished tasks: their workspace and record go, and their imported refs too once their work landed. | [Ending, cancelling and forgetting a task](../guides/delegated-tasks.md#ending-cancelling-and-forgetting-a-task) |

## Schedules

| Command | What it does | Section |
| --- | --- | --- |
| `schedule add NAME (--every DUR \| --at HH:MM) [--repo DIR] [--notify] [--max-load N] [--quiet HH:MM-HH:MM] [--yes] -- RUN_ARGS...` | After showing the stored command lines and asking, installs a LaunchAgent that runs `emu run RUN_ARGS`, then `emu import` if it exited 0. | [Adding a schedule](../guides/scheduled-runs.md#adding-a-schedule) |
| `schedule ls [--json]` | Lists schedules: timer, repo, stored `emu run` arguments, last result. | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |
| `schedule rm [--force] NAME` | Unloads a schedule's LaunchAgent and deletes it (its log is kept). | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |
| `schedule resume NAME` | Runs a schedule again after a refused import paused it. | [Managing schedules](../guides/scheduled-runs.md#managing-schedules) |

## Admin and diagnostics

| Command | What it does | Section |
| --- | --- | --- |
| `doctor [--json] [--task REPO]`, `doctor --task REPO --hooks`, `doctor --legacy` | Checks what each route needs on this host and prints the fix for each missing item; `--task` also checks that REPO's tasks can start; `--hooks` tries REPO's commit hooks in a session; `--legacy` reports the old container route's workspace volumes. | [Checking the host](doctor.md) |
| `policy init` | Writes a starter `policy.toml` in the config directory with every default commented out; refuses to overwrite a file. | [Policy file](policy-file.md) |
| `policy show [--json] [repo]` | Prints the run defaults `policy.toml` gives the repo, with their sources. | [Checking the result](policy-file.md#checking-the-result-emu-policy-show) |
| `reap` | Stops containers past their `--timeout` deadline or below their `--min-free` floor, removes orphan key forwarders and deletes exported macOS VM clones. | [Session watchers](environment.md#session-watchers) |
| `install [--dry-run]` | On macOS, copies emu and the binaries beside it into `~/.local/bin` and loads the reap LaunchAgent. | [Installing](../install.md#installing) |
| `completion zsh\|fish` | Prints a shell completion script. | [Shell completion](environment.md#shell-completion) |
| `version` | Prints the version, commit and embedded asset digest. | [Implementation and environment](environment.md#implementation-and-environment) |
