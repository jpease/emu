# Glossary

The terms the README and the other docs use, each linked to its full definition.

- **commit_hook**: A repo policy key naming a command run from `pre-commit` on every agent commit
  (`commit_msg_hook`: from `commit-msg`). It is feedback only, since `git commit --no-verify` skips it. See
  [Commit hooks in the session](reference/review.md#commit-hooks-in-the-session).
- **golden** (golden image): A prepared VM disk image that sessions clone. Each VM session boots its own clone, deleted
  when the session ends. The macOS golden serves the macOS VM route.
  The Linux golden serves the Linux route and the proxy VM. See [How a session works](apple.md#how-a-session-works) and
  [Linux VM route](reference/linux-vm-route.md#linux-vm-route).
- **held key**: A provider API key kept outside the session, which sees only `emu-proxy-held`. A prompt-injected agent
  cannot read it but can still spend it until the session ends, so use keys with a spend limit. See
  [Held provider keys](security.md#held-provider-keys).
- **lead agent**: The agent you start with `emu lead` on your Mac (Claude Code, Codex or omp), outside any session and
  under `srt`, which delegates work to tasks. Formerly called the host agent. See [Lead agents](security.md#lead-agents).
- **imported branch**: A branch `emu import` brings back as `refs/agent/<slug>/*`. Nothing is checked out or merged, and
  its commits are untrusted until you review and land them. See [Getting work out](security.md#getting-work-out).
- **key forwarder**: The per-session container that holds a provider key. See
  [The key forwarder](reference/logging-in.md#the-key-forwarder).
- **Linux route**: How a non-Apple repo's session runs: in its own Linux VM on macOS, or a Docker container on a Linux
  host. See [Routes](reference/running.md#routes).
- **macOS VM route**: How an Apple-platform repo's session runs: in a per-session macOS VM. See
  [The macOS VM route](apple.md#the-macos-vm-route).
- **`--net llm|dev`**: The session's network profile (`emu run` defaults to `dev`; a task to `llm` unless the repo's
  `task_net` is `dev`). See [What each session reaches](reference/allowlist.md#what-each-session-reaches).
- **outbox**: `~/emu-outbox/`, where a session drafts GitHub issues, comments and label changes, since it has no GitHub
  token. `emu outbox --file` sends them after you confirm each. See
  [GitHub issues and the outbox](reference/github-outbox.md).
- **pins**: The exact versions and digests emu holds fixed. A pin moves only when you edit it, and `just pins` lists
  those behind. See
  [Updating pins](reference/pins.md).
- **proxy VM**: The one Linux VM per emu instance that runs the proxy services for VM sessions on macOS. See
  [The proxy VM](reference/linux-vm-route.md#the-proxy-vm).
- **quarantine**: `emu quarantine REPO` stops a suspect repo's sessions and freezes its workspaces without deleting
  anything. See [Quarantine](reference/session-record.md#quarantine).
- **reaper**: The `com.emu.reap` LaunchAgent, which runs `emu reap` to stop overdue containers and remove what dead
  sessions leave. See [Installing](install.md#installing) and
  [Session watchers](reference/environment.md#session-watchers).
- **route**: How a session runs: Linux VM (macOS), Docker container (Linux host) or macOS VM (Apple repos). The `route`
  policy key or `--force-linux` overrides detection. See [Routes](reference/running.md#routes).
- **session image**: The image sessions run in: `emu:latest`, or `emu-NAME:latest` for the repo's `image` extension
  or `apt` list.
  See [Images](install.md#images) and [Building images](reference/images.md#building-images-emu-build).
- **slug**: The short name of a workspace, seen in `emu-home-<slug>` and `refs/agent/<slug>/*`. See
  [Running](reference/running.md).
- **srt**: Anthropic's sandbox-runtime, which confines lead agents (`emu host` needs 0.0.79 or newer). See
  [The lead agent's lock-down profile](reference/host-agents.md#the-lead-agents-lock-down-profile).
- **task**: A session emu runs for a lead agent, with its own workspace and empty HOME. A clean end imports its work.
  See [Delegated tasks](guides/delegated-tasks.md).
- **worker**: The session a lead agent delegates to, started as a task, with its own caps. See
  [Delegated tasks](guides/delegated-tasks.md).
- **verify**: A repo policy key: a command `emu import` and `emu verify` run against a branch tip. A failure flags the
  branch and never blocks import. In a session, `emu-verify` is feedback only. See
  [Verifying imported branches](reference/verify.md#verifying-imported-branches).
- **verify_report**: A repo policy key, `junit:PATH`, naming `verify`'s test report, so only new failures are flagged.
  See [Comparing with the base's report](reference/verify.md#comparing-with-the-bases-report).
- **workspace**: The clone and HOME emu keeps for a repo between sessions. A repo can have
  [several](reference/workspaces.md#named-workspaces). See [Workspaces](reference/workspaces.md).
