# Reference

These pages list emu's commands, flags and operations. The threat model is in [concepts.md](../concepts.md), and the
Apple-platform route is in [apple.md](../apple.md). The [docs landing page](../README.md) finds a page by what you want
to do.

## Run and operate

- [Commands](commands.md): every `emu` command and subcommand, grouped by task, with a link to the section that
  documents it.
- [Running sessions](running.md): `emu run`, its options, idle timeout, routes, how a session ends, JSON output and exit
  codes.
- [Checking the host](doctor.md): `emu doctor`, which of emu's requirements this host has and how to fix each one.
- [Environment, watchers and shell](environment.md): shell completion, one session per repo, session watchers and
  `emu reap`, `EMU_INSTANCE` and `BUILDX_BUILDER`, the session's variables and resources, and previewing its port.
- [Tracing a run](tracing.md): `EMU_TRACE`, the trace format, `EMU_PPROF`, the trace report and measuring session
  starts.
- [Upgrading](upgrading.md): what an existing install may have to redo after an upgrade.
- [Updating pins](pins.md): moving emu's pinned images and CLIs forward.
- [Matching the host's agent CLI versions](cli-match.md): what `emu run` asks when the host's CLI differs from the
  pin, what a match builds, and `emu pins reset`.

## Workspaces and review

- [Workspaces](workspaces.md): listing, removing, archiving and importing workspaces, worktrees, Git LFS and `emu gc`.
- [Session record, transcripts and quarantine](session-record.md): what ran in each workspace, the archived agent
  transcripts, and `emu quarantine`.
- [Build output and caches](build-output.md): what a session keeps, `emu clean`, size warnings, `include`, `context`
  and `siblings`.
- [Reviewing imported work](review.md): `emu review`, the import report, limits on imported data, the import pre-check
  and commit hooks.
- [Verifying imported branches](verify.md): `verify` and `verify_report`.
- [Landing a commit](landing.md): `emu land` and `emu land --push`.
- [GitHub issues and the outbox](github-outbox.md): issues in a session, drafts and `emu outbox`.

## Network and images

- [Customising the allowlist](allowlist.md): what each session reaches, adding hosts, package registries, the proxy
  log, session subnets and published ports.
- [Images and toolchains](images.md): adding a toolchain, `emu build`, image extensions, stale images and disk space.
- [MCP servers in a session](mcp-servers.md): stdio servers from `.mcp.json` and remote servers through the MCP
  gateway.

## Policy and credentials

- [Policy file](policy-file.md): how emu reads `policy.toml`, run defaults, repo-only and global-only keys, and
  `emu policy show`.
- [Policy keys](policy-keys.md): every key with its type, default and scope.
- [Owner config in HOME](owner-config.md): `home_seed`, copying your own instructions and skills into a session's HOME.
- [Logging in](logging-in.md): shared logins, provider keys, the key forwarder and host credentials.

## Lead agents and VMs

- [Lead agents](host-agents.md): what a repo needs before its first task, `emu lead`, `emu host serve` and the lead agent's
  lock-down profile.
- [The Linux VM route](linux-vm-route.md): the Linux guest image, Docker in a session, slots and the memory cap, and
  the proxy VM.

## Guides

- [Credentials](../guides/credentials.md): give a session a model key or login.
- [Iterating on a repo](../guides/iterating-on-a-repo.md): resume a workspace between runs.
- [Delegating from a lead agent](../guides/delegating-from-a-host-agent.md): let a lead agent hand work to emu
  sessions.
- [Delegated tasks](../guides/delegated-tasks.md): every `emu task` verb, from start to cleanup.
- [Scheduled runs](../guides/scheduled-runs.md): run `emu run` unattended on a timer with `emu schedule`.
- [Unattended use](../guides/unattended-use.md): `--no-input`, and running emu where nothing can prompt.
