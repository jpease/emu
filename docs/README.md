# emu documentation

Find the page by what you want to do. The [README](../README.md) has the short path.

## Start

| I want to... | Page | Section |
| --- | --- | --- |
| Check the requirements, then set emu up | [install.md](install.md) | [Requirements](install.md#requirements), [Setting up](install.md#setting-up-emu-setup) |
| Run my first session | [README.md](../README.md) | [Quickstart](../README.md#quickstart) |
| See what emu stops and what it does not | [README.md](../README.md) | [What it stops, and what it doesn't](../README.md#what-it-stops-and-what-it-doesnt) |
| Check which platforms and repos emu supports | [README.md](../README.md) | [Platform support](../README.md#platform-support) |

## Guides

| I want to... | Page | Section |
| --- | --- | --- |
| Upgrade emu | [install.md](install.md) | [Upgrading](install.md#upgrading) |
| Move from the container route on macOS | [install.md](install.md) | [Upgrading from an emu with the container route on macOS](install.md#upgrading-from-an-emu-with-the-container-route-on-macos) |
| Uninstall emu and remove what it left | [install.md](install.md) | [Uninstalling](install.md#uninstalling) |
| Fix an install or a session that won't start | [install.md](install.md) | [Troubleshooting](install.md#troubleshooting) |
| Work on a macOS, iOS or watchOS Swift repo | [apple.md](apple.md) | [Setup](apple.md#setup) |
| Try a new macOS golden without replacing the current one | [apple.md](apple.md) | [Trying a golden without replacing the current one](apple.md#trying-a-golden-without-replacing-the-current-one) |
| Clean up after an interrupted macOS VM session | [apple.md](apple.md) | [Interrupted sessions](apple.md#interrupted-sessions) |
| Size `mem`, `docker_mem` and `vm_mem` for Linux VM sessions | [linux-vm-load.md](linux-vm-load.md) | [Sizing](linux-vm-load.md#sizing) |
| Contain a session I suspect was compromised | [incident-response.md](incident-response.md) | |
| Put a key or token where every session finds it | [guides/credentials.md](guides/credentials.md) | |
| Resume a repo's workspace, bring in host commits or start over | [guides/iterating-on-a-repo.md](guides/iterating-on-a-repo.md) | |
| Start a lead agent (`emu lead`) that runs emu tasks without a shell | [guides/delegating-from-a-host-agent.md](guides/delegating-from-a-host-agent.md) | |
| Run one delegated task from start to cleanup | [guides/delegated-tasks.md](guides/delegated-tasks.md) | [Start a task](guides/delegated-tasks.md#start-a-task) |
| Schedule unattended runs | [guides/scheduled-runs.md](guides/scheduled-runs.md) | [Adding a schedule](guides/scheduled-runs.md#adding-a-schedule) |
| Run emu from a script or where nothing can prompt | [guides/unattended-use.md](guides/unattended-use.md) | |

## Reference

| I want to... | Page | Section |
| --- | --- | --- |
| See every reference page in one list | [reference/README.md](reference/README.md) | |
| Find the command for a task | [reference/commands.md](reference/commands.md) | |
| Look up a command, flag or exit code | [reference/running.md](reference/running.md) | [Options](reference/running.md#options), [Exit codes](reference/running.md#exit-codes) |
| Look up an `emu task` option, state or refusal | [reference/delegated-tasks.md](reference/delegated-tasks.md) | [Starting a task](reference/delegated-tasks.md#starting-a-task) |
| See exactly what a session holds, can reach and is limited to | [reference/session-contents.md](reference/session-contents.md), [network-controls.md](reference/network-controls.md), [resource-limits.md](reference/resource-limits.md) | |
| See what import blocks and how work reaches the remote | [reference/import-controls.md](reference/import-controls.md) | [Getting work out](reference/import-controls.md#getting-work-out) |
| See what restricts a lead agent | [reference/lead-agents.md](reference/lead-agents.md) | |
| Set run defaults for a repo or for every repo | [reference/policy-file.md](reference/policy-file.md) | [Defaults for `emu run`](reference/policy-file.md#defaults-for-emu-run) |
| Look up a policy key's type, default and scope | [reference/policy-keys.md](reference/policy-keys.md) | |
| Copy my own instructions and skills into a session's HOME | [reference/owner-config.md](reference/owner-config.md) | |
| Let a session reach more hosts, or find out why one was denied | [reference/allowlist.md](reference/allowlist.md) | [Adding hosts](reference/allowlist.md#adding-hosts), [Reading the proxy log](reference/allowlist.md#reading-the-proxy-log) |
| Add a toolchain, build images or reclaim disk space | [reference/images.md](reference/images.md) | [Adding a toolchain](reference/images.md#adding-a-toolchain), [Reclaiming disk space](reference/images.md#reclaiming-disk-space) |
| Sign in to a tool, or share one login across sessions | [reference/logging-in.md](reference/logging-in.md) | [Provider keys](reference/logging-in.md#provider-keys) |
| Review what a session produced | [reference/review.md](reference/review.md) | [The import report](reference/review.md#the-import-report) |
| Run the repo's checks on imported branches | [reference/verify.md](reference/verify.md) | [Comparing with the base's report](reference/verify.md#comparing-with-the-bases-report) |
| Land a reviewed commit, or push it for a pull request | [reference/landing.md](reference/landing.md) | [Pushing a commit for a pull request](reference/landing.md#pushing-a-commit-for-a-pull-request) |
| Give a session GitHub issues, and file the drafts it writes | [reference/github-outbox.md](reference/github-outbox.md) | [Sending drafts](reference/github-outbox.md#sending-drafts-emu-outbox---file) |
| List, import or remove workspaces | [reference/workspaces.md](reference/workspaces.md) | [Listing workspaces](reference/workspaces.md#listing-workspaces), [Removing workspaces](reference/workspaces.md#removing-workspaces) |
| Find out what ran in a repo, or freeze a suspect one | [reference/session-record.md](reference/session-record.md) | [Quarantine](reference/session-record.md#quarantine) |
| Read what an agent did in an ended session | [reference/session-record.md](reference/session-record.md) | [Transcripts](reference/session-record.md#transcripts) |
| Control which build output and caches a session keeps | [reference/build-output.md](reference/build-output.md) | [Cleaning build output and HOME](reference/build-output.md#cleaning-build-output-and-home) |
| Give a session MCP servers | [reference/mcp-servers.md](reference/mcp-servers.md) | [Remote servers through the MCP gateway](reference/mcp-servers.md#remote-servers-through-the-mcp-gateway) |
| Check the host | [reference/doctor.md](reference/doctor.md) | |
| Trace where a run spends its time | [reference/tracing.md](reference/tracing.md) | [Trace report](reference/tracing.md#trace-report) |
| Install shell completion, run a second emu, or preview a session's port | [reference/environment.md](reference/environment.md) | [A second emu instance](reference/environment.md#a-second-emu-instance-emu_instance), [Previewing a session's port](reference/environment.md#previewing-a-sessions-port) |
| Set up what a repo needs before a lead agent starts its tasks | [reference/host-agents.md](reference/host-agents.md) | [Running tasks for a repo](reference/host-agents.md#running-tasks-for-a-repo) |
| Run Docker in a session, or check the Linux VM route on my host | [reference/linux-vm-route.md](reference/linux-vm-route.md) | [Docker in a session](reference/linux-vm-route.md#docker-in-a-session) |
| Know what to redo after an upgrade | [reference/upgrading.md](reference/upgrading.md) | |
| Update the pinned images and CLIs | [reference/pins.md](reference/pins.md) | |
| Find out what a term such as route, golden or slug means | [glossary.md](glossary.md) | |
| See what changed in a release, or what breaks on upgrade | [CHANGELOG.md](../CHANGELOG.md) | [Unreleased](../CHANGELOG.md#unreleased) |

## Understand

| I want to... | Page | Section |
| --- | --- | --- |
| Read the threat model: what emu protects and how | [security.md](security.md) | [Model](security.md#model) |
| Know what a session can reach on the network | [security.md](security.md) | [Egress](security.md#egress) |
| Know what survives between sessions | [security.md](security.md) | [What persists in HOME](security.md#what-persists-in-home) |
| Know how work gets from a session into your repo and onto the remote | [security.md](security.md) | [From session to push](security.md#from-session-to-push) |
| Know the limits of the protection | [security.md](security.md) | [Limits and notes](security.md#limits-and-notes) |
| See how emu compares with Docker Sandboxes, sandbox-runtime, yolobox and other agent sandboxes | [compare.md](compare.md) | [Where another tool is the better fit](compare.md#where-another-tool-is-the-better-fit) |
| Find out why emu works the way it does | [DECISIONS.md](../DECISIONS.md) | [Topics index](../DECISIONS.md#topics-index) |
| Report a vulnerability in emu | [SECURITY.md](../SECURITY.md) | [Reporting a vulnerability](../SECURITY.md#reporting-a-vulnerability) |

## Internals

For changing emu. Most design pages state their status near the top.

| I want to... | Page | Section |
| --- | --- | --- |
| Build, check and submit a change to emu | [CONTRIBUTING.md](../CONTRIBUTING.md) | [Build and check](../CONTRIBUTING.md#build-and-check) |
| Learn how the route drivers, golden images and the proxy VM work | [design/vm-driver.md](design/vm-driver.md) | [The driver interface](design/vm-driver.md#2-the-driver-interface) |
| Learn how a lead agent delegates tasks, and the control surface and its lock-down profile | [design/host-tasks.md](design/host-tasks.md) | [Section index by task](design/host-tasks.md#15-section-index-by-task) |
| Learn how remote MCP servers that need a login reach a session without its token | [design/mcp-gateway.md](design/mcp-gateway.md) | [Overview](design/mcp-gateway.md#2-overview) |
| Learn why omp is a session tool and how one login serves every session | [design/omp-and-shared-logins.md](design/omp-and-shared-logins.md) | [The omp tool](design/omp-and-shared-logins.md#4-design-the-omp-tool) |
| Learn how a reviewed branch is pushed for review on the remote (`emu land --push`) | [design/pr-landing.md](design/pr-landing.md) | [Options](design/pr-landing.md#4-options) |
| Learn how Docker-backed tests run in a session | [design/docker-tests.md](design/docker-tests.md) | [Options](design/docker-tests.md#5-options) |
| Learn how a macOS GitHub Actions runner would run one job per emu VM (declined) | [design/macos-runner.md](design/macos-runner.md) | [Threat model](design/macos-runner.md#3-threat-model) |
| See where `emu run` spends its start-up time, and how HOME size changes it | [measurements/session-start-baseline.md](measurements/session-start-baseline.md) | [Totals](measurements/session-start-baseline.md#totals) |
| See how VM guests ran without a network device, with ssh over vsock (#253) | [measurements/vsock-transport.md](measurements/vsock-transport.md) | [Linux sessions](measurements/vsock-transport.md#linux-sessions) |
| See what suspending an idle Linux VM to disk frees, costs and breaks (#438) | [measurements/vm-suspend.md](measurements/vm-suspend.md) | [Host memory](measurements/vm-suspend.md#host-memory) |
