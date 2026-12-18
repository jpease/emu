# Glossary

The terms the README and the other docs use. Each entry is short and links to the section that defines it in full.

- **commit_hook**: A repo policy key: a command that git's `pre-commit` hook runs on every commit the agent makes in a
  session (`commit_msg_hook` does the same from `commit-msg`). It is feedback to the agent, not a check, because `git
  commit --no-verify` skips it. See [Commit hooks in the session](reference/review.md#commit-hooks-in-the-session).
- **golden** (golden image): A prepared VM disk image that sessions clone. Each VM session boots its own clone, and emu
  deletes it when the session ends. The macOS golden (`emu vm golden create`, then `emu vm golden provision`) serves the
  macOS VM route, and the Linux golden (`emu vm golden linux`) serves the Linux route and the proxy VM. See [How a
  session works](apple.md#how-a-session-works) and [Linux VM route](reference/linux-vm-route.md#linux-vm-route).
- **held key**: A provider API key that stays outside the session: the key forwarder holds it, and the session sees only
  the placeholder `emu-proxy-held`. A prompt-injected agent can't read a held key, but it can still spend it through the
  forwarder until the session ends, so use keys with a spend limit. See [Held provider
  keys](concepts.md#held-provider-keys).
- **lead agent**: The agent you start with `emu lead` on your Mac (Claude Code, Codex or omp), outside any session. It
  starts workers as tasks and gets their results back, and emu runs its tool under `srt`. Formerly called the host
  agent. See [Lead agents](concepts.md#lead-agents).
- **imported branch**: A branch that `emu import` brings back from a session, stored as `refs/agent/<slug>/*`. Nothing
  is checked out or merged, and every imported commit is untrusted code until you review and land it. See [Getting work
  out](concepts.md#getting-work-out).
- **key forwarder**: The per-session container that holds a provider key. The session gets the placeholder
  `emu-proxy-held` and the tool's base-URL setting, and the forwarder passes on plain inference requests only. See [The
  key forwarder](reference/logging-in.md#the-key-forwarder).
- **Linux route**: How a session of any repo that isn't an Apple-platform repo runs: in a Linux VM of its own on macOS,
  or in a Docker container on a Linux host. See [Routes](reference/running.md#routes) and [Linux VM
  route](reference/linux-vm-route.md#linux-vm-route).
- **macOS VM route**: How a session of an Apple-platform repo runs: in a per-session macOS VM cloned from the golden
  image, because such a repo can't build in a Linux container. See [The macOS VM route](apple.md#the-macos-vm-route).
- **`--net llm|dev`**: The session's network profile; `emu run` defaults to `dev`. `llm` lets a session reach only its
  own tool's vendor hosts plus any `allow_llm` hosts you added. `dev` adds `proxy/allow-dev.txt` (GitHub and some
  download hosts) and any `allow_dev` hosts, and gives the session emu's package registry proxy. A task runs on `llm`
  unless the repo's `task_net` is `dev`. See
  [What each session reaches](reference/allowlist.md#what-each-session-reaches).
- **outbox**: The `~/emu-outbox/` directory where a session writes drafts of GitHub issues, comments and label changes,
  since it has no `gh` and no GitHub token. `emu outbox --file` sends them with the host's `gh`, after you confirm each.
  See [GitHub issues and the outbox](reference/github-outbox.md).
- **pins**: The exact versions and digests emu holds fixed: base images by `tag@sha256:digest`, agent CLIs by exact
  version in a lockfile, and the Linux guest image's inputs. `just pins` lists the ones that are behind, and a pin moves
  only when you edit it. See [Updating pins](reference/pins.md).
- **proxy VM**: The one Linux VM per emu instance that holds the proxy services for VM sessions on macOS: Squid, the Go
  module proxy, and each session's key forwarder and MCP gateway. Sessions reach it only through the host. See [The
  proxy VM](reference/linux-vm-route.md#the-proxy-vm).
- **quarantine**: `emu quarantine REPO` stops a suspect repo's sessions and freezes its workspaces without deleting
  anything. While a workspace is marked, `emu run`, `emu import`, `emu sync` and `emu clean` refuse, and `emu quarantine
  --lift`, at a terminal only, clears the mark. See [Quarantine](reference/session-record.md#quarantine).
- **reaper**: The `com.emu.reap` LaunchAgent that `emu install` loads. It runs `emu reap`, which stops overdue
  containers that have no watcher left and removes what dead sessions leave behind. See
  [Installing](install.md#installing) and [Session watchers](reference/environment.md#session-watchers).
- **route**: How a session runs: a Linux VM per session (macOS), a Docker container (Linux host), or a macOS VM
  (Apple-platform repos). emu picks one by detection, and the repo's `route` policy key or `--force-linux` overrides it.
  See [Routes](reference/running.md#routes).
- **session image**: The container image that sessions run in: `emu:latest`, or `emu-NAME:latest` when the repo's
  `image` key names an extension. `emu build refresh` pulls or builds it, and sessions refuse an older one. See
  [Images](install.md#images) and [Building images](reference/images.md#building-images-emu-build).
- **slug**: The short name emu gives a workspace. It appears in the workspace's HOME volume, `emu-home-<slug>`, and in
  the refs of imported branches, `refs/agent/<slug>/*`. See [Running](reference/running.md).
- **srt**: Anthropic's sandbox-runtime. `emu lead` starts a lead agent's tool only under `srt`, and `emu host` needs
  `srt` 0.0.79 or newer. See
  [The lead agent's lock-down profile](reference/host-agents.md#the-lead-agents-lock-down-profile).
- **task**: A session that emu runs on behalf of a lead agent, with its own workspace, clone and empty HOME. `emu task
  start` returns at once, and a clean end imports the work itself. See [Delegated tasks](guides/delegated-tasks.md).
- **worker**: A sandboxed session that a lead agent delegates work to, started as a task. Unlike a subagent in the lead's
  own tool, a worker is a separate session with its own caps. See [Delegated tasks](guides/delegated-tasks.md).
- **verify**: A repo policy key naming a command that `emu import` runs against each imported branch tip, in a container
  or throwaway VM. `emu verify` runs it on demand, and a failure flags the branch but never blocks the import. Inside a
  session, `emu-verify` runs it as feedback to the agent only. See [Verifying imported
  branches](reference/verify.md#verifying-imported-branches).
- **verify_report**: A repo policy key, `junit:PATH`, naming the test report that the `verify` command writes. With it,
  `emu import` compares a branch's failures with the base's and flags only new ones. See [Comparing with the base's
  report](reference/verify.md#comparing-with-the-bases-report).
- **workspace**: The clone a repo's sessions work in, which emu keeps between sessions together with the repo's own HOME
  (logins, tool settings, caches). A second `emu run` on the same repo resumes it. See
  [Workspaces](reference/workspaces.md).
