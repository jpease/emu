# emu documentation

Find the page for what you are doing. Each row says when to read the page; the last column goes to the section. The
[README](../README.md) has the short path: the pitch, installing and the Quickstart.

## Start

| I want to... | Page | Section |
| --- | --- | --- |
| Check the requirements, then install emu | [install.md](install.md) | [Requirements](install.md#requirements), [Installing](install.md#installing) |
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
| Size `mem`, `docker_mem` and `linux_vm_mem` for Linux VM sessions | [linux-vm-load.md](linux-vm-load.md) | [Sizing](linux-vm-load.md#sizing) |
| Contain a session I suspect was compromised | [incident-response.md](incident-response.md) | |
| Schedule unattended runs | [reference.md](reference.md) | [Scheduled runs](reference.md#scheduled-runs) |
| Hand work from a host agent to emu tasks | [reference.md](reference.md) | [Delegated tasks](reference.md#delegated-tasks) |
| Put a key or token where every session finds it | [guides/credentials.md](guides/credentials.md) | |
| Resume a repo's workspace, bring in host commits or start over | [guides/iterating-on-a-repo.md](guides/iterating-on-a-repo.md) | |
| Let a host agent run emu tasks without a shell | [guides/delegating-from-a-host-agent.md](guides/delegating-from-a-host-agent.md) | |

## Reference

| I want to... | Page | Section |
| --- | --- | --- |
| Look up a command, flag or exit code | [reference.md](reference.md) | [Running](reference.md#running), [Exit codes](reference.md#exit-codes) |
| Set run defaults for a repo or for every repo | [reference.md](reference.md) | [Policy file](reference.md#policy-file) |
| Let a session reach more hosts, or find out why one was denied | [reference.md](reference.md) | [Customising the allowlist](reference.md#customising-the-allowlist), [Reading the proxy log](reference.md#reading-the-proxy-log) |
| Sign in to a tool, or share one login across sessions | [reference.md](reference.md) | [Logging in](reference.md#logging-in) |
| Review what a session produced, then land it | [reference.md](reference.md) | [Reviewing imported work](reference.md#reviewing-imported-work), [Landing a commit](reference.md#landing-a-commit) |
| List, import or remove workspaces | [reference.md](reference.md) | [Workspaces](reference.md#workspaces) |
| Control which build output and caches a session keeps | [reference.md](reference.md) | [Build output and caches](reference.md#build-output-and-caches) |
| Give a session MCP servers | [reference.md](reference.md) | [MCP servers in a session](reference.md#mcp-servers-in-a-session) |
| Check the host, or trace where a run spends its time | [reference.md](reference.md) | [Checking the host](reference.md#checking-the-host-emu-doctor), [Tracing a run](reference.md#tracing-a-run-emu_trace) |
| Update the pinned images and CLIs | [reference.md](reference.md) | [Updating pins](reference.md#updating-pins) |
| Find out what a term such as route, golden or slug means | [glossary.md](glossary.md) | |
| See what changed in a release, or what breaks on upgrade | [CHANGELOG.md](../CHANGELOG.md) | [Unreleased](../CHANGELOG.md#unreleased) |

## Understand

| I want to... | Page | Section |
| --- | --- | --- |
| Read the threat model: what emu protects and how | [concepts.md](concepts.md) | [Model](concepts.md#model) |
| Know what a session can reach on the network | [concepts.md](concepts.md) | [Egress](concepts.md#egress) |
| Know what survives between sessions | [concepts.md](concepts.md) | [What persists in HOME](concepts.md#what-persists-in-home) |
| Know how work gets from a session into your repo and onto the remote | [concepts.md](concepts.md) | [From session to push](concepts.md#from-session-to-push) |
| Know the limits of the protection | [concepts.md](concepts.md) | [Limits and notes](concepts.md#limits-and-notes) |
| Find out why emu works the way it does | [DECISIONS.md](../DECISIONS.md) | [Topics index](../DECISIONS.md#topics-index) |
| Report a vulnerability in emu | [SECURITY.md](../SECURITY.md) | [Reporting a vulnerability](../SECURITY.md#reporting-a-vulnerability) |

## Internals

Read these to change emu or to see how a feature was designed and what was measured. Most design pages state their
status (built, proposed or shipped) near the top.

| I want to... | Page | Section |
| --- | --- | --- |
| Build, check and submit a change to emu | [CONTRIBUTING.md](../CONTRIBUTING.md) | [Build and check](../CONTRIBUTING.md#build-and-check) |
| Learn how the route drivers, golden images and the proxy VM work | [design/vm-driver.md](design/vm-driver.md) | [The driver interface](design/vm-driver.md#2-the-driver-interface) |
| Learn how a host agent delegates tasks, and the control surface and its lock-down profile | [design/host-tasks.md](design/host-tasks.md) | [Section index by task](design/host-tasks.md#15-section-index-by-task) |
| Learn how remote MCP servers that need a login reach a session without its token | [design/mcp-gateway.md](design/mcp-gateway.md) | [Overview](design/mcp-gateway.md#2-overview) |
| Learn why omp is a session tool and how one login serves every session | [design/omp-and-shared-logins.md](design/omp-and-shared-logins.md) | [The omp tool](design/omp-and-shared-logins.md#4-design-the-omp-tool) |
| Learn how a reviewed branch is pushed for review on the remote (`emu land --push`) | [design/pr-landing.md](design/pr-landing.md) | [Options](design/pr-landing.md#4-options) |
| Learn how Docker-backed tests run in a session | [design/docker-tests.md](design/docker-tests.md) | [Options](design/docker-tests.md#5-options) |
| See where `emu run` spends its start-up time, and how HOME size changes it | [measurements/session-start-baseline.md](measurements/session-start-baseline.md) | [Totals](measurements/session-start-baseline.md#totals) |
