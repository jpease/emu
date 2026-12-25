# Reference

emu's commands, flags and operations. The threat model is in [security.md](../security.md), the Apple-platform route in
[apple.md](../apple.md), and the [docs landing page](../README.md) finds a page by task.

## How the protection works

- [What a session holds](session-contents.md): clone, credentials, volumes, HOME, submodules, Git LFS.
- [Network controls](network-controls.md): egress, remote MCP servers, held keys, published ports.
- [Resource limits](resource-limits.md): container limits, timeouts, disk floor.
- [Import controls](import-controls.md): what import blocks, review, landing, GitHub access.
- [The agent on the host](lead-agents.md): what a lead agent can do and what restricts it.

## Run and operate

- [Commands](commands.md): every `emu` command by task.
- [Running sessions](running.md): `emu run` options, idle timeout, routes, session end, JSON, exit codes.
- [Checking the host](doctor.md): `emu doctor`.
- [Environment, watchers and shell](environment.md): completion, watchers, `emu reap`, `EMU_INSTANCE`, session
  variables, port previews.
- [Tracing a run](tracing.md): `EMU_TRACE`, `EMU_PPROF`, the trace report.
- [Upgrading](upgrading.md): what to redo after an upgrade.
- [Updating pins](pins.md): pinned images and CLIs.
- [Matching the host's agent CLI versions](cli-match.md): version matching and `emu pins reset`.
- [Output style](output-style.md): line prefixes, layout, colour, `NO_COLOR`.

## Workspaces and review

- [Workspaces](workspaces.md): list, remove, archive, import, worktrees, Git LFS, `emu gc`.
- [Session record, transcripts and quarantine](session-record.md)
- [Build output and caches](build-output.md): `emu clean`, size warnings, `include`, `context`, `siblings`.
- [Reviewing imported work](review.md): `emu review`, the import report, pre-check, commit hooks.
- [Verifying imported branches](verify.md): `verify`, `verify_report`.
- [Landing a commit](landing.md): `emu land`, `--push`.
- [GitHub issues and the outbox](github-outbox.md): issues, drafts, `emu outbox`.

## Network and images

- [Customising the allowlist](allowlist.md): added hosts, registries, proxy log, ports.
- [Images and toolchains](images.md): toolchains, `emu build`, extensions, disk space.
- [MCP servers in a session](mcp-servers.md): stdio and gateway servers.

## Policy and credentials

- [Policy file](policy-file.md): `policy.toml`, scopes, `emu policy show`.
- [Policy keys](policy-keys.md): every key's type, default and scope.
- [Owner config in HOME](owner-config.md): `home_seed`.
- [Logging in](logging-in.md): shared logins, provider keys, key forwarder, host credentials.

## Lead agents and VMs

- [Lead agents](host-agents.md): repo setup, `emu lead`, `emu host serve`, lock-down profile.
- [Delegated tasks](delegated-tasks.md): every `emu task` verb.
- [The Linux VM route](linux-vm-route.md): guest image, Docker in a session, memory cap, proxy VM.

## Guides

- [Credentials](../guides/credentials.md): a model key or login.
- [Iterating on a repo](../guides/iterating-on-a-repo.md): resume a workspace.
- [Delegating from a lead agent](../guides/delegating-from-a-host-agent.md)
- [Delegated tasks walkthrough](../guides/delegated-tasks.md)
- [Scheduled runs](../guides/scheduled-runs.md): `emu schedule`.
- [Unattended use](../guides/unattended-use.md): `--no-input`.
