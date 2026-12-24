# Concepts

This page is the threat model: what emu protects, how it does it, and where the protection stops.

Apple-platform repos run in a per-session macOS VM, which has its own layers ([apple.md](apple.md)). Each guest also
loads a pf firewall filter that accepts inbound traffic only from the host. Design decisions and their reasons are in
[DECISIONS.md](../DECISIONS.md).

## Model

Each row is one protection. The sections below the table explain each one.

| Property | In short |
|---|---|
| [Host files never exposed](#host-files-never-exposed) | The agent works on a clone, never on your repo. |
| [No credentials](#no-credentials) | The session gets no SSH keys, Keychain or host environment, and API keys stay outside it where possible. |
| [Per-repo state](#per-repo-state) | Each repo has its own volumes. No volume is shared between repos. |
| [Egress](#egress) | Outbound traffic goes only through emu's proxy, to allowlisted hostnames. |
| [Remote MCP servers](#remote-mcp-servers) | MCP logins stay on the host; a gateway forwards reads and queues writes. |
| [Container](#container) | Locked-down containers with CPU, memory, process and time limits. |
| [Disk](#disk) | A free-space floor stops a session before it fills the disk. |
| [Getting work out](#getting-work-out) | `emu import` brings commits back as branches and blocks risky changes. |
| [Risky-path acceptance](#risky-path-acceptance) | The owner can let named risky paths through an import. |

### Host files never exposed

The repo is **not mounted**. The agent works on a clone seeded from a `git bundle` into the volume
`emu-ws-<repo>-<hash>`.

Only commits are cloned. Uncommitted host changes and untracked data (large outputs, caches) are not.

The bundle holds one ref: the branch checked out on the host (a detached `HEAD` as `HEAD`), or `--branch NAME`. Other
branches and tags never enter the workspace.

There is one opt-in exception. When the repo's policy sets `base = "main"`, that branch is bundled too. It is written
only as `refs/remotes/origin/main` (no remote is configured), so that gates that compare against a range of commits find
a trunk. It is never exported or counted as unimported work.

`--branch` applies to the first run or to `--fresh`. On an existing workspace it is ignored with a note.

To bring newer host commits into an existing workspace without losing its work, run `emu sync [--branch NAME] [repo]`
while no session is live. It fetches the same ref into `refs/host/<branch>` (`refs/host/HEAD` when detached) and
refreshes the base when policy sets one. It checks out and merges nothing; the agent does the merge.

Untracked files reach the clone only when you name them:

- `--include` or the policy's `include`: copied at every run, and returned by import like other work.
- The policy's `context` (container and macOS VM routes): refreshed from the host at every session start, ignored by
  git in the clone, and never exported. A session's edits to it are discarded. Committing one blocks the import until
  `--accept-risky`.

Files from your own home reach the session's HOME only through the global policy key `home_seed` (container and macOS
VM routes). The copy goes one way. It is copied fresh over the previous copies at every session start, so a session's
edit lasts until the session ends and reaches neither the next session nor the host.

Credential, token, key and session stores (`.credentials.json`, `auth.json`, `.netrc`, `.ssh`, `.env*`,
`~/.config/emu`, ...) are refused before anything is copied (see [Owner config in HOME](reference/owner-config.md)).

### No credentials

The session gets no `~/.ssh`, no agent socket, no Keychain and no host environment. The clone has no remote.

Provider API keys come only from `~/.config/emu/env` (mode 600). `emu secrets encrypt` encrypts that file at rest with
dotenvx, with the key in the login Keychain (see reference/logging-in.md). Each tool gets only its own key.

On the docker route, a held key stays outside the session, for Claude, Gemini, Codex and omp:

- A per-session key forwarder (`<session>-keys`) holds the key. The session sees only the placeholder `emu-proxy-held`
  and a base-URL setting.
- The forwarder sits on the session's internal network and on its own `<session>-keysnet`. That is the only network
  whose traffic Squid lets reach the provider's API host for that session.

The shared codex login (`emu login add codex`) stays on the host in `$EMU_STATE/logins/codex`. No session mounts or
receives it. emu refreshes it there. Each codex session gets a read-only `auth.json` with an expiring access token and
no refresh token. So a session can spend the login until the token expires, but cannot keep, refresh or change it for
another repo.

The shared omp login (`emu login add omp`) stays on the host in `$EMU_STATE/logins/omp`. Only the host's `omp` runs it,
with no auth broker and nothing a session can reach. Its access token goes to the session's key forwarder. An omp
session holds no token, only a `models.yml` naming the forwarder.

### Per-repo state

A session mounts only its own repo's workspace and HOME (`emu-home-<slug>`: logins, tool config, caches). No volume is
shared between repos, so a session cannot plant code that another repo's session runs or imports.

It can plant code that the next session of the same repo loads. HOME persists across sessions, net profiles, tools and
`--fresh` (see [What persists in HOME](#what-persists-in-home)).

The agent CLIs sit on the read-only root filesystem, ahead of every HOME directory on `PATH`.

What the cleanup commands delete:

- `emu rm` deletes both volumes.
- `--fresh` re-clones the workspace and keeps HOME. The exception: if the workspace was made for another repository
  that once sat at the same path, it deletes that HOME too.
- `emu clean --home` deletes HOME and keeps the workspace.
- None of them deletes the agent transcripts emu copied to the host at each session's end
  ([Transcripts](reference/session-record.md#transcripts)); `emu transcripts rm` does.

### Egress

Egress means outbound network traffic from the session. emu sends all of it through one proxy and lets it reach only
hostnames on an allowlist.

**Network.** On a Linux host each session gets its own `--internal` Docker network (`<session>-net`). It is a /28 from
its class's slice of a per-profile pool. `emu run` creates it, joins the proxy to it and removes it at the end. `emu
reap` removes any that a killed `emu run` left. Sessions therefore cannot reach each other's listening services.

On macOS each session runs in a VM of its own (the Linux route in a Linux VM), whose only way out is its ssh tunnel to
the session's slot of listeners in the proxy VM, so sessions cannot reach each other there either. A Linux VM has no
network device at all ([Linux VM route](reference/linux-vm-route.md#linux-vm-route)); a macOS VM has one, which the
guest's own filter and the host's pf confine.

**Proxy.** The only route out is the Squid proxy: CONNECT to port 443, to allowlisted hostnames only. It is the
`emu-proxy` container on a Linux host and runs in the proxy VM on macOS. Squid serves each listener
only to its own profile's sessions, so an `llm` session cannot use the `dev` listener.

**Per-tool lists.** Each session reaches its own tool's vendor hosts and no other vendor's:

- claude: `proxy/allow-llm-claude.txt`
- codex: `proxy/allow-llm-codex.txt`
- gemini: `proxy/allow-llm-gemini.txt`
- shell: none
- omp: the lists of the providers its forwarder holds keys for. That is claude's for an Anthropic key, codex's for the
  shared omp login, both for both, and none without either.

**Held keys.** With a key the key forwarder holds, the session does not reach its provider's API host itself
(`api.anthropic.com`, `api.openai.com`, `generativelanguage.googleapis.com`, and `chatgpt.com` for omp's login). Only
its forwarder does, from a second network (`<session>-keysnet`) the session is not on, through Squid's `keys` listener.

**Your additions.** Every session also gets the `allow_llm` hosts of your `~/.config/emu/policy.toml`. `dev` adds
`proxy/allow-dev.txt` and `allow_dev` (see [Customising the allowlist](reference/allowlist.md)). The
same two keys in a repo's `[repo]` table reach that repo's sessions only: Squid allows them from each such container
session's own subnet, or on the listeners of each such macOS VM session's slot
([Hosts for one repo](reference/allowlist.md#hosts-for-one-repo)).

**Go modules** come from emu's Go module proxy. A `dev` session's network also gets the shared `emu-goproxy` container
(on the VM routes, a tunnel port) as its `GOPROXY`. It answers only GET and HEAD for the module proxy protocol. It
fetches public modules and checksums from `proxy.golang.org`, `sum.golang.org` and `storage.googleapis.com` through
Squid's own `goproxy` listener. None of those hosts is on a session's list, so a session cannot upload to Google Cloud
Storage, where module zips live.

**How Squid tells sessions apart.** It uses the source address: each tool, with and without a held key, has its own
slice of the pool. On the macOS VM route it uses the listener, since each has its own published port, and each of the
two VM slots has its own set.

**Other refusals:**

- Private and loopback destinations are refused.
- Squid resolves a name only once it is on the session's list. A name off the list is refused without any DNS query
  leaving the proxy.
- DNS for external names fails inside the network.

**Self-check.** Before the tool starts, `emu run` checks all this from a short helper container on the session's network
(same image and hardening, no volumes). These must fail or refuse:

- a direct connection to a public address;
- an external DNS lookup;
- the network's `.1` address;
- the other profile's listener and the `keys` listener;
- every other vendor's API host.

And these must hold:

- The Go module proxy answers on `dev` and is unreachable on `llm`.
- The session's own listener passes a CONNECT to its vendor's API host. With a held key it must refuse that host
  instead, and pass another host of its list.
- `github.com` passes only on `dev`.

A failure refuses the session; `self-check FAIL:` lines say which check failed. On the VM route, an allowed host that
the proxy could not reach (its CONNECT got 502: the host was offline or its network changing) is reported as that, not as
a confinement failure: check the host's network connection and start the session again. The container route does the
same when an allowed host's CONNECT gets 503 within the helper's 8 s wait (the proxy has no route out, so the lookup
fails at once); a lookup or connection that takes longer than the wait shows as no answer, which stays a confinement
failure. `emu run` notes when the running engine's version differs from the one in `$EMU_STATE/verified.json`.
On a Linux host `just integration`, which runs as two emu instances of its own, records the version it passed on in the default
instance's `verified.json` (`~/.local/state/emu`): the only file a test run writes outside its instance.

Design: D-460 to D-467, D-512 ([DECISIONS.md](../DECISIONS.md)).

### Remote MCP servers

MCP (Model Context Protocol) servers give the agent extra tools. emu reaches remote ones through a gateway.

**No credentials.** The OAuth tokens of `[mcp_server]` tables stay in `$EMU_STATE/mcp/tokens.env` on the host. They
reach only the MCP gateway, on its stdin. The gateway is `<session>-mcp` on docker, and a container in the proxy VM
behind the tunnel's guest port 3130 on the VM routes.

**Egress.** The gateway leaves only through Squid's `mcp` listener, from its own `<session>-mcpnet` network in the MCP
pool (or the proxy VM's own network on the VM routes). No session can use that listener, so enabling a server adds no
host to any session's allowlist.

Read tools are forwarded. Write tools are queued for `emu mcp file` on the host. See
[MCP servers in a session](reference/mcp-servers.md).

### Container

The session container runs with:

- a read-only root filesystem, `--cap-drop ALL`, `no-new-privileges`, uid 1000;
- `/tmp` as a 1g tmpfs;
- `--memory/--memory-swap 6g`, `--cpus 3`, `--pids-limit 2048`;
- `--cpuset-cpus` with 3 of the Docker daemon's cores, the ones the running sessions use least, so `nproc` reports 3
  (Linux host).

On macOS the session container runs inside its Linux VM with the same hardening and no Docker socket. The VM's
memory and CPU count (`mem`, 3 CPUs by default) are the limits, and `emu-vm` enforces the deadline and the disk floor
there.

**Helper containers** (seed, include, context, export, status, size, clean, sync, outbox, home_seed, HOME manifest)
have no network and the same hardening. They run with `--init`, `--memory/--memory-swap 6g`, `--cpus 2` and
`--pids-limit 512`. They carry labels `emu=1` and `emu.deadline` (10 minutes plus a grace minute) but no slug label.

- The host stops a helper after 10 minutes, and the command then fails naming the stop.
- `emu reap` stops a helper whose `emu` died.
- Helpers mount no writable host path. Export streams the bundle over stdout, and the host writes it under the size
  limit.

**Timeout.** `emu run` stops the container at `--timeout` and records the deadline as label `emu.deadline` (Unix
seconds). The limit counts from the end of planning, after any image build, so it includes the few seconds that set up
the session's networks.

`emu run` also starts a detached `emu watch` per session. It waits for `emu run` to exit (kqueue `NOTE_EXIT`, checked
against the pid's start time). Once `emu run` exits, the watcher enforces the deadline and the `--min-free` floor (1 s
poll) until the container ends. It then removes the container's sidecars and network. So a SIGKILLed `emu run` does not
leave the session unenforced.

`--idle-timeout` ends a session whose tool writes nothing for that long. It is off for a one-off run and 20m for a
schedule tick's run. Only `emu run` enforces it. Once `emu run` is killed, only `--timeout` still holds, enforced by
`emu watch` and then `emu reap`.

**Backstop.** The LaunchAgent `com.emu.reap` is installed by `just install`, runs every 10s and logs to
`~/Library/Logs/emu-reap.log`. It stops containers past their deadline, so a session ends within about 20 s of its
deadline even when the watcher is gone too. To remove it:
`launchctl bootout gui/$(id -u)/com.emu.reap; rm ~/Library/LaunchAgents/com.emu.reap.plist`.

### Disk

Volumes and the agent's home have no size limit. Instead, `emu run` keeps a free-space floor (`--min-free`, default
10g) on the disk the session writes to:

- On a Linux host: Docker's disk (the filesystem holding every volume).
- On the VM routes (macOS): `vm_dir`'s volume (the clone) and the state directory's volume (the store). There, `emu-vm`
  itself also stops the VM below the floor. A Docker session's engine keeps its images, containers and build cache in
  the clone, so they count against the same floor.

**Enforcement.** Below the floor a session refuses to start. Once it runs, a 1-second poll kills it when free space
drops below the floor, whatever filled the disk.

A runaway write overshoots the floor by what it writes until the kill lands. A 600 MB/s `dd` in a container went about
3 GB past it (Docker's own stop calls take seconds under that load). A write that finishes before the kill lands (the
kill stalls while the VM flushes a big write) still ends the container session with status 137 and a message, never 0.

**After `emu run` dies.** A container session carries its floor as label `emu.minfree` (bytes). `emu reap` (every 10s,
as above) stops labelled containers while Docker's free space is below it, so the floor still holds. A macOS VM keeps
its floor and deadline in `emu-vm`, which outlives `emu run`.

**Measuring free space.** On the container route the reading is `df` through the proxy container. When that fails (a
restarting or stopped proxy), it goes through a network-less helper that mounts the proxy log volume read-only. Each
call is time-limited.

- On either route, a session whose free space stays unmeasured for 30 seconds is treated as below the floor and killed.
- `emu reap` does the same when neither probe answers, after stopping sessions past their deadline.
- `emu down` and `emu reload` say how many sessions are live and that their floor is measured through the helper
  meanwhile.

**Import size.** `emu import` refuses an export bundle larger than half the free space above 10g on the smaller of the
temp and repo volumes. The bundle and the pack fetched from it each take its size.

`emu import` also bounds what the host does with the bundle:

- It fetches into a quarantine object directory inside the repository and moves the pack in only when the import goes
  ahead. A blocked or refused import keeps nothing.
- It lists new blobs over 50 MiB inflated under `LARGE FILES`, read from object headers and never inflated.
- It refuses a branch that adds a file over 256 MiB inflated, naming the file and its size: the hidden-character scan
  reads every added line, so it does not run on a file that large. Delete the file or add it to `.gitignore`.
- It refuses when the new blobs together inflate to more than the free-space budget the bundle is capped at.
  `--accept-risky` does not lift that.
- Each host-side git command and the secret scan is killed after 5 minutes. A timed-out scan is a failed scan, which
  blocks.

**Other caps:**

- `emu review --branch` streams the diff to the pager through the sanitizer, killing git only after 5 minutes without
  output. It caps the reverted-paths section and JSON arrays.
- `RouteOf` and `BuildOf` read a tracked `project.yml` only as a regular file, never through a symlink, and at most
  1 MiB.
- The registry proxy's cache (`$EMU_STATE/gomod`) is on the host's disk, not Docker's. It holds at most 10 GiB,
  downloads in progress included, so one session's parallel downloads cannot grow it past that.

### Getting work out

`emu import` exports a bundle from a network-less container. It fetches the bundle's objects on the host with hooks
disabled and fsck on, and stores the branches as `refs/agent/<slug>/*`. Nothing is checked out or merged.

Work that is not on a normal branch is kept too:

- Uncommitted work is preserved on branch `emu-wip-export`.
- Commits made on a detached HEAD or in an unfinished rebase are preserved on `emu-detached-head` /
  `emu-rebasing-head`, and the import says so. The names are emu's own: commits that only a branch already so named
  holds move to `emu-earlier-head/<commit>`.
- Stash entries and commits that only a tag holds arrive on `emu-stash/<n>` and `emu-tag/<name>`.
- A `git worktree` made in a session is kept with the workspace when it lies inside the clone. Its branches import like
  any other, and its uncommitted work arrives on `emu-wip-worktree/<name>` (see Workspaces in the reference).

A git repository nested in the workspace is not brought back; emu names it and keeps the workspace until `--force`.

**Every imported commit is untrusted code.**

**Blocked paths.** A branch that changes any of these, including deleting it, blocks the whole import (exit 1, no refs
written) unless you pass `--accept-risky`:

- git hooks and git checkout config;
- agent or editor config: `.claude/`, `.codex/`, `.gemini/`, `.agents/`, `.mcp.json`, `AGENTS.md`, `CLAUDE.md`,
  `.vscode/`, `.githooks/`, `.husky/`, `.raven/`, `.pre-commit-config.yaml`, `.gitattributes`, `.lfsconfig`,
  `.gitmodules`.

Build files, scripts, toolchain files, other dotfiles, symlinks, submodules and newly executable files are listed for
review. So are container build files, whose steps run on the owner's engine when they build: `Dockerfile` and
`Containerfile` (also `Dockerfile.*` and `*.Dockerfile`), compose files (`compose.yaml`, `docker-compose.yml` and their
`.override` or other variants) and `docker-bake.hcl` (or `.json`).

**Secret scan.** Each branch's commits since it left `HEAD` (a merge commit against its first parent) are scanned for
secrets with the host's `gitleaks`. The scan uses gitleaks' default rules from a config emu writes. The repo's
`.gitleaks.toml`, `.gitleaksignore` and `gitleaks:allow` comments are ignored, and nothing from the repo runs.

- A finding is reported by file, line, rule and commit, never by value.
- A finding, or a scan that fails, blocks the import like a hook change until `--accept-risky`. A pushed secret stays in
  the public history.
- Without `gitleaks` on `PATH`, the report says `secret scan skipped: gitleaks not installed` and the import goes ahead.

**Every commit is checked.** The assessment covers every commit of the imported range, not only the diff from the base
to the tip. A hook or build script added in one commit and removed in a later one is still in the history the owner
merges, and is checked out on a rebase, bisect or cherry-pick. So it blocks, or is listed with `; only in commit <sha12>`,
and `emu review --branch` names such paths. What a merge takes unchanged from the host's own history is left out.

The lists are not exhaustive. A repo's `block_paths` key adds paths to the blocking list, and omp's `.omp/`, a root
`.env` and other agent harness files are on it. Any file can run on the host through a tool that reads it.

**Merging safely.** Merge with the command `emu import` and `emu review --branch` print:
`git -c core.hooksPath=/dev/null merge ...`, plus a `-c` for each filter and merge driver your git config defines
(`filter.<name>.smudge=`, `.clean=`, `.process=` and `.required=false`; `merge.<name>.driver=false`). Why:

- Hooks symlinked into the repo, or a `core.hooksPath` inside it, would be the agent's versions. `--no-verify` still
  runs `post-merge`.
- The branch's `.gitattributes` picks which of your filters and merge drivers run on its files. That includes
  git-lfs's smudge, which fetches from the URL in the branch's `.lfsconfig` and writes bytes nobody reviewed.

With them off, each file is written as committed (a git-lfs file as its pointer), and a file one of your merge drivers
would merge is a conflict. `emu land` does the same.

### Risky-path acceptance

`--accept-risky` stays all-or-nothing, and needs a person at a terminal (see [Lead agents](#lead-agents)).

For finer control, a repo's `accept_risky_paths` names paths whose changes, deletions included, an import lets through.
It lives in the host policy file and is never read from the repo. Typical entries are agent instruction files
(`AGENTS.md`, `CLAUDE.md`) and skill directories (`.agents/`, `.raven/`).

Such files are instructions that the next agent to open the repo, on the host too, reads and acts on. Accepting them
decides what that agent will be told.

How entries match:

- Each entry covers that path and everything below it, but the most specific path wins.
- Hook and agent-settings paths (`.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`,
  `.claude/settings.json`, `.pre-commit-config.yaml`, `.mcp.json`, ...) below a named directory still block until they
  are named themselves. Naming `.raven/` leaves `.raven/git-hooks/` blocked.
- A path declared as `context` is never accepted by it. A committed change to one blocks the import, whatever it
  matches, until `--accept-risky`.

The import report lists each accepted path and each still-blocked path. One still-blocked path stops the whole import.
`emu review` lists accepted paths the same way.

The blocking list also holds:

- other agent harness config: `.omp/`, `.opencode/`, `.continue/`, `.roo/`, `opencode.json`, `.cursorrules`,
  `.windsurfrules`, `.clinerules`, `.aider.conf.yml`, `AGENTS.override.md`, `.github/copilot-instructions.md`;
- editor config: `.vscode/`, `.zed/`, `.idea/`, `.devcontainer/`;
- a root `.env` or `.env.*`.

The repo key `block_paths` adds the owner's own paths. Entries are literal root-relative paths, with the same checks as
`accept_risky_paths`, and are reported as `block_paths <entry>`. Only a strictly deeper `accept_risky_paths` entry
accepts a path below one.

Paths are matched in any case, and `block_paths`, `context` and the built-in lists also match other Unicode spellings
that macOS opens as the same file, such as a ligature for two letters.

## What persists in HOME

A repo's HOME (`emu-home-<slug>`, or `home.tar` in the macOS VM store) is not reset between sessions. Whatever one
session writes there, the next session of the same repo starts with, whatever its `--net`, tool or `--yolo`.

`--fresh` keeps HOME. A `--fresh` over another repository's workspace deletes it with the clone; a fork at the same path
counts as the same repository.

What persists includes:

- shell startup files (`~/.bashrc`, `~/.profile`);
- each CLI's settings, hooks, commands and MCP server definitions (`~/.claude/`, `~/.claude.json`,
  `~/.codex/config.toml`, `~/.gemini/settings.json`);
- agent memory files and `~/.gitconfig`;
- dependency caches, and toolchains installed under `~/.rustup`.

On the macOS VM route, the policy key `home_exclude` leaves chosen directories out of `home.tar`. The Photos library
macOS generates in `~/Pictures` is always left out. See the [policy file](reference/policy-file.md).

This has two consequences:

- A session on untrusted input (`--net llm`, or GitHub text staged with `--issue`, `--pr` or `--issues`) can leave
  something that a later `--net dev` session runs with wider egress.
- A gemini session can leave config that a later claude session loads, though each tool still gets only its own keys.

emu narrows this three ways. None of them refuses a session:

- **It records history.** Per repo, in the state directory (mode 600), emu records the narrowest `--net` a HOME was
  opened with and whether GitHub text or `--yolo` was ever used. Opening with `dev` a HOME that saw an `llm` session or
  staged GitHub text prints `this HOME was used by a session on untrusted input; emu clean --home resets it`.
- **It lists changed config.** At each session start emu lists, one line each, the shell, git and CLI config files in
  HOME that changed since the last session start, leaving out what `home_seed` placed. It compares names, sizes and
  hashes with a manifest the host keeps. The manifest is taken by a network-less helper on the container route, and
  read from `home.tar` on the macOS VM route. It is agent-written data and is only printed. A watched directory is
  walked 8 levels down, up to 500 entries. A line names each watched path that holds directories at the depth limit,
  whose content is not checked, or more entries than the cap. On the first start after upgrading from 0.6.0, which
  walked 3 levels, one line per watched path counts the deeper files, which have nothing to compare with. Past the cap
  the shallowest entries are the ones checked. A linked directory above a watched path is named and not followed. The
  container route names a watched path it could not list in full. If emu cannot read HOME for the listing, it says to
  treat HOME as changed. On the macOS VM route names match in any letter case. Not noticed: edits behind a linked
  watched directory, deletions, permission changes, same-size edits above 1 MiB, edits to unwatched scripts that a
  watched file runs, and files below 3 levels on the first start after the upgrade.
- **It restores Rust links.** The image's Rust toolchain links in `~/.rustup/toolchains/<image toolchain>/bin` are
  restored at every container start, so `cargo` and `rustc` stay the image's. A `rust-toolchain.toml` or
  `rustup default` can still select another toolchain installed in HOME, which runs as installed. A toolchain an
  earlier image seeded is removed, and a default that names it moves to the current image's.

On the macOS VM route, what emu trusts does not pass through these files:

- The egress self-check runs over the guest admin's login.
- The include, context and `home_seed` steps run as `agent` through the admin's `sudo`, with no startup file and an
  empty environment.
- A session never starts in a clone an earlier session ran in. A leftover clone is exported first.

`emu clean --home` deletes the HOME alone (logins, tool settings, shell history, caches) and keeps the clone. The next
session starts with a new HOME. `emu rm` deletes both.

## From session to push

A session has no remote and no credentials. Work leaves it through `emu import` and is pushed from the host:

1. `emu import` stores the branches as `refs/agent/<slug>/*`.
2. `emu review` shows them. See [Reviewing](#reviewing) below.
3. Merge it yourself by the full commit, or let `emu land --branch NAME` do it after you confirm. See
   [Landing](#landing) below.
4. Push from the host, with the host's credentials. Session commits are unsigned; sign on the host if the repo requires
   it. emu pushes only through `emu land --push`, which pushes one commit you confirmed in the same window to a branch
   emu names (`emu/<task>/<sha12>`) on the remote your policy names, with hooks off, and prints the URL that opens the
   pull request ([Pushing a commit for a pull request](reference/landing.md#pushing-a-commit-for-a-pull-request)). The
   pushed branch runs CI with what your workflows give it, before any merge.

### Reviewing

Review covers the gate paths too (`scripts/`, `justfile`, CI config), not only the paths the import blocks. A host gate
run on an imported branch executes agent-written code with the host's credentials.

Merge by the full commit that `emu review --branch` and the import report print, not by `refs/agent/<slug>/<branch>`.
A later import (`emu schedule` imports after every clean run) rewrites that ref in place.

- The import report marks every ref it moved (`moved <branch>: <old12>..<new12>`) or deleted
  (`removed <branch> (was <old12>)`).
- `emu review --branch` on a terminal records the commit it showed, per branch, in `$EMU_STATE/reviewed/<slug>.json`.
  `emu review` and the next import say `reviewed at <sha12>; tip is now <sha12>` when the tip has moved since.

### Landing

`emu land --branch NAME` merges after you confirm in emu's own window (`emu-confirm`, beside emu). The window shows the
commit in full, the diff stat of the landing and every list of the import report, with the session's text marked
untrusted. Its Confirm button asks for Touch ID or your login password.

Another process cannot answer that prompt. That is why emu uses it rather than a question at a terminal (an agent in a
pseudo-terminal passes one) or a dialog (another process can click it). Nothing skips it, and the confirmation is the
review a landing needs.

`emu land` merges the commit with hooks off. With `--apply` it stages the changes for you to commit and sign instead.

It refuses:

- a tip that moved after the window showed it;
- a branch that moved;
- a host tree that is not clean;
- a conflict;
- a quarantined repo.

A killed landing is undone by `emu land --abort` or finished by a rerun
([Landing a commit](reference/landing.md#landing-a-commit)).

Design: D-149, D-150 ([DECISIONS.md](../DECISIONS.md)).

### Checks on imported commits

emu runs some checks on imported commits, in three places. Some checks it does not run at all.

**On the host, reading data only:** the risky-path assessment and the `gitleaks` secret scan. They execute nothing from
the repo.

**In a container or a throwaway VM, executing the repo's code:** the repo's `verify` policy key, for example
`verify = "just check-repo"`. It is set in the host policy file and never read from the repo.

- After the refs are written, `emu import` runs it with `bash -c` against a checkout of each branch tip.
- It runs as the agent user with the repo's `cpus` and `mem`, a 2048-process cap and a 30-minute limit, which the
  repo's `verify_timeout` can set from 5 minutes to 4 hours.
- It has no provider keys and no host path. It runs in a fresh container from the repo's session image, with the
  export container's hardening, and with no HOME or workspace volume.
- Its only network reaches emu's read-only registry proxy (`emu-goproxy`), with a `dev` session's registry settings
  plus Hex's and rustup's mirrors. There is no web proxy, no GitHub and no key forwarder, unless the repo's
  `verify_allow` lists hosts: the run then reaches those alone through emu's proxy.
- The branch's own commits arrive as a thin git bundle on stdin, on top of a read-only copy of the history of the host's
  HEAD and base branch.

A failure or timeout flags the branch in the import summary and in `emu review` (text and `--json`, with the exit
status, duration and the last 8 KiB of output). It never blocks the import or changes which refs are written.

The untrusted code runs only inside that container or VM. Its result is only as good as the files it runs: a branch can change
the scripts the command calls, which the import lists under "review before building".

- On the macOS VM route it runs in a fresh clone of the golden, booted for the run and deleted after it, with the same
  inputs and the registry proxy as its only network. It needs a free VM slot; without one the summary says
  it was not run.
- Dependencies come from the committed lockfile through the registry proxy: npm, PyPI, crates.io, Hex, Go modules and
  rustup toolchains. A git dependency, or anything else the proxy does not serve, must be in the image (an `image`
  extension) or vendored. A registry outage fails the run, and the report names the failed fetch.
- Branch code can encode data in the package names it asks the registries for. A `dev` session can do the same, and
  the run holds nothing a session of the repo does not.
- With `verify_report` set, the branch's test report is compared with the base's. A failing branch with no new
  failure is not flagged; this is the only way a flag goes away. The report is the command's own file, read as
  untrusted text.

**In the session, as advice:** the repo's `commit_hook` and `commit_msg_hook` policy keys. git's `pre-commit` and
`commit-msg` hooks run them on every commit the agent makes, from a hooks directory the session cannot write.
`git commit --no-verify` skips them and nothing records a pass. So they are feedback to the agent, not a check (see
[Commit hooks in the session](reference/review.md#commit-hooks-in-the-session)).

**Not run anywhere by emu:**

- the repo's own hooks (pre-commit, commit-msg, pre-push);
- whatever of its gate (privacy patterns, license metadata, links, formatting, lint, tests) and attribution scans the
  `verify` command does not cover.

Inside a session these run only if the agent runs them or a commit hook key names them, which is advice, not a check.
Run them on the host before pushing, knowing they execute agent-written code, or put them in `verify`. Otherwise CI is
the first place they run, after the branch is public.

Check attestations and verified-cache pre-push stamps are **not carried** from a session. A session cannot produce a
valid one: its gate stops at the first stage that needs Docker, and only the host's wrapper writes the stamp. Both are
regenerated on the host, on the imported SHA. There is no `emu push` command.

Design: D-148, D-181, D-186, D-191 ([DECISIONS.md](../DECISIONS.md)).

### GitHub access

`api.github.com` stays denied in `--net dev`, and a session has no `gh` and no GitHub token. The host reads issues and
PRs and files follow-ups on the session's behalf (container and macOS VM routes):

- `emu run --issue N`, `--pr N` and `--issues` run the host's `gh` against the repo's `issues_repo` policy key.
- They stage the text read-only at `$EMU_CONTEXT` (`/emu-context` in a container, `/private/var/emu-context` in a macOS
  VM), outside the workspace and HOME. The text is delimited as untrusted input, with a JSON copy of the issues for
  project scripts.
- The session writes drafts to `~/emu-outbox/`: new issues, comments, label additions and removals, closing.
- `emu outbox --file` sends them with the host's `gh` after the owner confirms each (see
  [GitHub issues and the outbox](reference/github-outbox.md)).

## Lead agents

Besides the session and the owner, emu has a third actor, and it is the main way to use emu: an agent on the host that
drives emu with the owner's credentials. An example is omp running `emu run`, `emu review` and `emu outbox`
(the host's `omp` runs on the host).

This agent is not sandboxed, and it reads text the session wrote: `emu run -p` output, commit subjects and diffs in
`emu review`, verify output, outbox drafts, denied hosts, and the files of every merged branch. Text a session plants
there can be an instruction to that agent, as an issue body can be one to the session.

**The task model.** A lead agent does not run sessions itself. It starts a *task* for the owner and gets it back like a
subagent's result ([design/host-tasks.md](design/host-tasks.md)). The flow is:

1. `task_start` (or `emu task start`) opens the task's own workspace, with its own clone, an empty HOME and nothing in
   the host repo. It runs one session on `--net llm` with the repo's caps and no option the caller can widen. It returns
   at once.
2. When the session ends cleanly, its work is imported by the same pipeline as `emu import`, with no override. The task
   is then `imported`, `refused` (the owner clears that at a terminal), `ended` (nothing imported) or, if the agent
   asked a question in its handoff note, `waiting`.
3. `task_result` returns the branches with their review flags and the agent's handoff note. Every field the session
   wrote is marked `"untrusted": true`. `task_send` answers a question or follows up.
4. The agent asks for a landing with `task_land_request`. It lands nothing. The owner runs
   `emu land --task NAME --branch B`, and emu's own window (a signed helper, `emu-confirm`) shows the commit, the diff
   stat and every flag list. Confirm needs Touch ID or the owner's password.

Several requests can be landed as one series, with `--task NAME --branch B` repeated, behind one confirmation that
shows every commit with its own flag lists. `emu land REPO` with no `--branch` plans that series itself: every branch
that is ready, with the ones it leaves out listed and why; `task_land_request` returns it while two or more requests
are open. The owner pushes with their own `git push`; there is no `emu push`. When
the repo's policy sets `push_remote` and `push_repo`, `task_land_request` also returns `emu land --push`, which pushes the
confirmed commit to a branch emu names for a pull request instead; the lead agent still cannot push.

The verbs, the trust rules and the shapes are in [Delegated tasks](guides/delegated-tasks.md),
[The task control surface](reference/host-agents.md#the-task-control-surface-emu-host-serve) and
[Landing a commit](reference/landing.md#landing-a-commit). Every start, send, cancel, land request and land is a line of
the session record, which `emu log` prints.

Design: D-057, D-123 ([DECISIONS.md](../DECISIONS.md)).

### What emu does about it

**It marks the session's text.** The `--json` output of `emu review`, `emu outbox`, `emu denied` and `emu allowed`
carries `"untrusted": true` on every object holding the session's text. That covers branch names, paths, commit authors
and subjects, verify output, draft titles and bodies, and requested URLs. The staged `emu-github-issues/1` snapshot does
the same for issue text going in. `emu ls --json` holds only the branch names of `branches`.

- Those fields are sanitized as the text reports are. Characters a terminal does not draw as they are (bidi controls,
  zero-width and tag characters, C1 controls) read `<U+XXXX>`.
- A branch whose name that would change lists no `allowed_actions` with `--branch`.
- When stdout is not a terminal, the text reports put the commit list, the diff, a verify output tail and a draft body
  between `BEGIN SESSION-AUTHORED` and `END SESSION-AUTHORED` lines, with a marker that is random per run
  ([Unattended use](guides/unattended-use.md)).

**It names the review, not the override.** These refuse with a `try:` line that shows what is being refused:

- the three security gates: an import that a hook, agent-config change or secret finding blocks;
- `emu denied --allow`;
- `emu outbox --file`.

The `try:` line names the blocked branch's `git log -p`, `emu policy check HOST` or `emu outbox --show NAME`, never
`--accept-risky` or `--yes`. The flags stay in `--help` and the reference.

**Overrides need a terminal.** `emu import --accept-risky` (once a branch would block), `emu denied --allow --yes` and
`emu outbox --file --yes` refuse when stdin or stdout is not a terminal or `--no-input` is set. The owner opts a step in
with `unattended_overrides` in `policy.toml` (`allow` globally; `accept-risky` and `outbox` per repo). That decides which
steps a lead agent or script may take with nobody reviewing them. `emu schedule` never passes these flags.

**It lists the next valid commands.** `emu ls --json`, `emu review --json` and `emu outbox --json` carry
`allowed_actions`. This is a list of `{"action", "command"}`: a stable snake_case name and a runnable, shell-quoted
command, derived from each item's state. A lead agent need not encode the state machine itself.

- The list holds the commands a refusal's `try:` names (`import`, `review`, `file`) and a branch's next steps (`verify`,
  and `land`, which still asks for the owner's confirmation).
- It never holds an override (`--accept-risky`, `--yes`, `--force`, `denied --allow`).
- A command carries no text a session wrote, except a branch name emu validated as a ref, quoted.

Shapes are in [JSON output](reference/running.md#json-output).

### What the control surface and the profile restrict

`emu lead` sets up a lock-down profile for the lead's tool (`emu host setup` sets its options, `emu host check` verifies it)
([The lead agent's lock-down profile](reference/host-agents.md#the-lead-agents-lock-down-profile)):

- claude, codex or omp get no shell, edit, write or web tool.
- emu's seven task tools, bound to one repo, are the tool's only MCP server.
- The tool runs under Anthropic's sandbox-runtime (`srt`). srt hides the home directory, `$EMU_STATE` and `$EMU_TMP`,
  the repo's untracked and ignored files, and every network host but the tool's provider. It never lets the tool write
  under `$EMU_STATE`, where the control socket is.

Confinement is required: emu starts a tool only under srt.

The profile also installs a guide for the agent
([internal/hostprofile/host-agent-guide.md](../internal/hostprofile/host-agent-guide.md)): delegate with a task, read
results as data, show the owner the handoff note, request a landing, answer questions with `send`, never run or suggest
an override, never try to leave the sandbox. The guide is advice to a well-behaved agent. The limits below hold with or
without it.

**Goal 1 holds only under the profile.** The goal that the lead agent can do little without going through emu is met
only for a tool started with `emu lead`. A tool started any other way (the owner's own `claude`, a terminal tab,
another agent) has its shell and your credentials. It can run `git merge` on an unreviewed ref, run emu in a
pseudo-terminal so the terminal check passes, and edit its own settings. `emu host check` sees such a tool only while it
runs, and emu cannot stop it.

Design: D-147, D-153 ([DECISIONS.md](../DECISIONS.md)).

### What an injected lead agent can still do

Even under the profile, a lead agent that has been prompt-injected can still do the following. `emu host check` prints
this per tool ([design/host-tasks.md](design/host-tasks.md) sections 6.2 and 12.3).

- **Send what it can read to its provider.** Everything the tool can read can leave to the provider's domain (and the
  `--domain` hosts). srt allows that domain and cannot see inside the connection. What it can read:
  - the repo's tracked files and its `.git` (history, other branches, `.git/config`);
  - what lies outside the home directory, `/Volumes`, the owner's temporary directories and `/Users/Shared` (`/etc`,
    `/usr`, `/opt` with Homebrew's data, `/Library` and the like);
  - every result the surface returns.
- **Search the web at the provider.** Server-side web search runs at the provider, beyond srt. The profile turns it off
  in the tool's own settings unless `--web`. Its queries are an outbound channel and its results are untrusted input.
- **Use the task tools in ways the owner did not mean.** It can start tasks (up to the machine cap), send, cancel and
  request landings for the repo it is bound to. Each is recorded. A landing still needs the owner's confirmation in
  emu's window, so the owner is the check: read what the window shows. A request or a result that pushes you to
  confirm quickly is the injection.
- **Plant text for the owner and for later agents.** It writes the prompt of the next task, and the owner reads its
  summary of the result. A task's output can still carry an instruction into a merged file.
- **claude:** read claude's own OAuth token, because the login keychain stays readable, and write the part of
  `~/.claude` the profile does not write-deny.
- **codex:** codex runs with `danger-full-access`, because its own sandbox cannot run inside srt. It also gets srt's
  weaker network isolation, so srt is its only boundary.
  - Its `apply_patch` tool cannot be turned off, and srt is what denies its writes.
  - codex's own state in its profile home (such as sessions and history) and its `TMPDIR` stay writable. Nothing it
    loads as configuration or instructions does.
  - It has no file tool under the profile and reads nothing in the repo.
- **omp:** write its own state in its agent directory (sessions, blobs, its databases; nothing it loads as
  configuration or instructions). Its own hooks and extensions were not tested under srt.
- **Anything the owner does outside the profile.** The owner's own terminal is outside every control here. A person, or
  an agent the person lets in, who runs `emu import --accept-risky`, `emu land` or `git merge` there is not stopped by
  the profile.

What it also cannot cover:

- An agent at a terminal is indistinguishable from a person. An agent that runs emu inside a pseudo-terminal passes the
  check, which the profile prevents only by taking its shell away.
- The markers are a label the reading agent must respect, not a boundary.
- Once a branch is merged, its files are in the host tree. There, an agent instruction file (`AGENTS.md`, `CLAUDE.md`,
  a skill directory) is read by the next agent to open the repo. Review covers those files as code. Scanning imported
  files for instructions is out of scope.

## If you suspect a session was compromised

[incident-response.md](incident-response.md) has the steps: quarantine, read the record, inspect, discard.

## What a session cannot do

By default a session has no Docker daemon and no socket, and emu runs no supervised service containers. A repo that
needs them either turns Docker on (below) or marks those stages host-only:

- `docker compose` (up, config checks, e2e stacks);
- `docker build`, `docker run`, `docker exec`, `docker info`;
- stages that depend on a daemon: boot checks of built images, compose or CSP lanes, conformance runs, Docker-based
  cross-platform checks, runner images.

A database or other server a gate needs can run as a process inside the session, installed through the per-repo image
extension; the `web-test` template's `emu-pg` starts PostgreSQL.

**Docker in a session.** The owner can give a repo's sessions a Docker engine of their own with the policy key
`docker = true` (and its verify runs one with `verify_docker`). Only the Linux VM route on macOS serves it;
every other route refuses the session, since a Linux host's engine would share the host's kernel. What it does and
does not hold:

- **Not root.** The engine is rootless and runs as the agent's uid. `docker run --privileged` gives the root of the
  engine's user namespace, which is that uid, never root in the guest; the guest's filter stays loaded.
- **The VM is the boundary.** Nested containers share the session VM's kernel and nothing else: no other session, no
  host Docker. A kernel escape from one reaches only its own VM, which has no network device: the tunnel and Squid's
  lists still confine it.
- **Egress is the session's.** Nested containers have no direct connection and no DNS; they reach the session's proxy
  and its lists, as the agent does. On `dev`, public images of the default registry come through emu's read-only image
  route and no registry host is on any session's list; on `llm` a pull fails unless `allow_llm` names the hosts.
- **Limits are the VM's.** Nested `--memory` and `--cpus` are not enforced; `docker_mem` is added to the VM's memory,
  which bounds everything.
- **Nothing outlives the VM.** The engine is stopped and the files its containers wrote under other ids are given back
  to the agent before every export, recovery included, so they reach `emu import` like any other work.

The mechanics, the image source per profile and the `NO_PROXY` rule are in
[Docker in a session](reference/linux-vm-route.md#docker-in-a-session).

Licensed read-only datasets (for example a multi-GB audio corpus) stay host-only, and corpus QA runs on the host and in
CI. There are two reasons: the licence, and the fact that a `dev` session can send any file it reads to an allowlisted
host.

Design: D-470, D-471, D-472, D-474, D-475, D-476 ([DECISIONS.md](../DECISIONS.md)).

## Other owner decisions and their status

[DECISIONS.md](../DECISIONS.md) gives each of these decisions with its reasons and its status:

- policy keys `include`, `context`, `siblings`, `base`, `build_output`;
- a per-repo image extension. It is implemented on the container route as the `image` policy key and
  `emu build NAME`; see [Adding a toolchain](reference/images.md#adding-a-toolchain).
- risky-path acceptance;
- host-brokered GitHub context, implemented on the container and macOS VM routes;
- checks on imported commits. The gitleaks scan at import is implemented, and so is the `verify` policy key on
  both routes; see [From session to push](#from-session-to-push).
- `omp` stays on the host and sessions run claude, codex and gemini. Owner config reaches a session through
  `home_seed`; see [Owner config in HOME](reference/owner-config.md) and
  [MCP servers in a session](reference/mcp-servers.md).
- capturing linked worktrees on export;
- Docker as the container backend. On macOS it is superseded: the Linux route runs in Linux VMs, and
  Docker serves the container route on a Linux host.

Where this page does not describe a mechanism, treat it as not yet available.

Design: D-005, D-048, D-049, D-050, D-051, D-052, D-053, D-054, D-055, D-056, D-057, D-058, D-186, D-512
([DECISIONS.md](../DECISIONS.md)).

## Limits and notes

### Submodules and Git LFS

A session clones commits only.

- **Submodule contents** do not arrive. The clone holds the gitlinks, the directories are empty, and a session has no
  route to fetch the submodules. `emu run` prints a note naming them, so a build or test failure on those paths is not
  mistaken for a repo bug.
- **Git LFS files** have their content when your repo has their objects. At a seed, `--fresh` and `emu sync`, emu
  copies the objects the seeded trees name from your `.git/lfs/objects` into the workspace, checking each, and the
  session's git-lfs reads them there. It never fetches or pushes. An object your repo lacks stays a pointer, and emu
  prints a note with the count. Commits carry pointers. `emu import` copies the objects the imported commits add back
  into your `.git/lfs/objects`, keeping only those whose sha256 and size match their pointers. See
  [Git LFS in a session](reference/workspaces.md#git-lfs-in-a-session).

### What the allowlist does not stop

The allowlist works on hostnames, with no TLS interception. It limits where traffic goes. It does not limit which
account receives it, or what the provider's own servers do for a request.

A `CONNECT` names only the host, so emu cannot see the HTTP `Host` inside the tunnel. When a shared CDN serves an
allowlisted name, what it does with a request whose `Host` differs is the CDN's rule, not emu's. This follows from
hostname-level filtering; it is not tested against any CDN.

The host passes no GitHub or registry credentials. But a prompt-injected agent can use a token supplied in the content
it reads to:

- push the repo to github.com;
- send data to its own vendor's hosts under the attacker's account: claude.ai or console.anthropic.com from a claude
  session, chatgpt.com from a codex session, `www.googleapis.com` (a front for many Google APIs) from a gemini session.

Publishing to npm, PyPI or crates.io is closed: their hosts are reached only through emu's read-only registry proxy.

A session reaches only its own tool's vendor hosts. A claude session cannot reach OpenAI's or Google's, and a `shell`
session reaches none.

With a key the key forwarder holds, the session cannot reach its provider's API host either. So it cannot spend an
attacker's API key there or send its data around the forwarder's filter. A session whose login lives in HOME (no held
key) still reaches that host directly.

`llm` removes the registries and GitHub (see [Customising the allowlist](reference/allowlist.md)). Use
`--net llm` for repos exposed to untrusted content (issues, PRs, dependencies, web pages); `dev` stays the default.

emu applies this advice to staged GitHub text. A public `issues_repo` staged outside `llm` gets a warning. It is refused
for `--yolo` runs and schedules unless the repo's `allow_public_tracker` policy key says otherwise, or the run names issues
with `--issue N` and an owner, member or collaborator wrote every issue and comment.

### Vendor data retention

Code and conversations go to the model vendor under the retention and training settings of the owner's account with
that vendor. emu sets, checks and reports none of them.

### MCP gateway

- Read tools return the service's data to the session, which can pass it on to any host its profile allows. The gateway
  limits which tools run, not what a read returns.
- A queued write never runs in the session that queued it. An agent cannot build on its result until a later session
  reads `$EMU_CONTEXT/mcp-results.md`.
- The tool-configuration forms for claude, codex and gemini, and the interoperability with real OAuth servers, are not
  yet checked live (the owner's manual list).
- Other local accounts cannot enter the VM gateway's mode 700 socket directory, as for the key forwarder.

Issues: #135.

### One user per Mac

emu assumes one user on the Mac. Other local accounts are considered in two places only: the key forwarder's Unix
socket and the MCP gateway's. Each is in a mode 700 directory only the owner can enter. Nothing else is designed or
tested for a second account.

Design: D-023 ([DECISIONS.md](../DECISIONS.md)).

### Trusted vendor CLIs

The vendor CLIs (claude, codex, gemini) and omp are trusted. Their remote configuration flags, telemetry and any
server-driven behaviour run inside the session, with the session's egress.

omp's settings overlay turns off its update, plugin and model-catalog fetches. omp's OAuth requests carry another
client's identity (Claude Code's, the Codex client's). That is an account-terms question for the owner that emu does not
settle.

### Held provider keys

Provider keys on the docker and macOS VM routes are spendable but not readable. The key forwarder never shows the key to
the session. But a prompt-injected agent can still send inference requests through it until the session ends. Hard
provider spend caps on every key emu holds are therefore a prerequisite.

The forwarder forwards plain inference only:

- other paths get 403, other methods 405, and protocol upgrades 403;
- only the provider's own headers pass.

A request asking the provider to act for the session gets 403. Such a request would make the provider's servers a
channel to hosts outside the allowlist, or between repos sharing a key. That covers:

- a provider-side tool (web search, web fetch, hosted code execution, ...);
- a remote MCP server;
- a reusable container;
- a stored object (files, stored responses, cached content). An OpenAI request must set `store: false`, as the API
  stores by default.
- Anthropic betas outside the plain inference set.

A body field the forwarder checks that holds a JSON type it does not read there (one object where a list is expected)
gets 403 too.

The repo-only policy key `provider_tools` re-allows `web_search`, `web_fetch` or `code_execution` by name. MCP servers
and stored objects are never re-allowed.

The filter covers held keys only. A session whose subscription or OAuth login lives in its HOME talks to the provider
directly, unfiltered.

A held-key session cannot reach its provider's API host itself. Squid refuses it on the session's own listener on both
routes, and only the forwarder reaches it, through the `keys` listener.

Verification with real keys is pending, and whether each provider acts on the refused fields is not yet checked
live.

Issues: #135.

### Rust toolchains

`/opt/rustup` (the image's toolchain) is read-only. Each repo has its own writable `RUSTUP_HOME` (`~/.rustup` in its
HOME volume). At session start it is seeded with links to the image's toolchain, plus a 105 MB copy of its compiler
library, so the compiler finds the targets and components added under that state.

A `rust-toolchain.toml` that names another channel, extra components (`llvm-tools-preview`), extra targets or a pinned
nightly (`rustup toolchain install nightly-YYYY-MM-DD --profile minimal --component miri --component rust-src`)
installs into that state through the proxy (`static.rust-lang.org`) on first use.

- A pin equal to the image's toolchain downloads nothing.
- A pin equal to an earlier image's toolchain is downloaded on first use once the image has moved on.
- The first session with a new pin pays the download. A toolchain is roughly 0.5-1 GB on disk; a minimal nightly with
  miri takes more.
- It then persists in that repo's HOME, is not shared with other repos, and goes with `emu rm`.

The image's `/opt` toolchain and the agent CLIs stay read-only. The image drops group and other write from the toolchain
trees at build time (the official `rust` image ships them world-writable), so read-only does not rest on `--read-only`
alone. An integration test looks for any world-writable file outside a sticky directory.

### Proxy log rotation

The proxy log is rotated once above 8 MiB, to one `access.log.0`; `emu denied` and `emu allowed` read both. Rotation
happens only when the proxy is started or replaced, at `emu reload`, and after `emu denied` / `emu allowed`. A session
start that finds the proxy up does not check it, so a long-lived proxy grows its log until one of those runs.

### Docker host limits

On a Linux host the container route's sessions are ordinary containers of the host's Docker daemon. The daemon's disk
is shared by every volume; set Docker's data root on a volume with room, or Docker's disk can fill the host volume
before `--min-free` sees it fill. Container caps do not bound native processes on the host.

### Shared kernel

On macOS no session shares a kernel with another or with the host: each runs in a VM of its own, and so does
its Docker engine when the owner turns one on. Nested containers share only that VM's kernel.

On a Linux host the container route's sessions share the host's kernel with everything else on it: other containers,
Squid, the host's own processes. A kernel escape from a session (no added capabilities, default seccomp, uid 1000)
would reach all of it. The session network's bridge has no address in the host's root namespace
(`gateway_mode_ipv4=isolated`). That keeps sessions off services listening there, but does not stop a kernel escape.
That is why a Linux host's route refuses `docker = true`.

Design: D-012, D-470, D-512 ([DECISIONS.md](../DECISIONS.md)).

### Non-interactive runs

When stdin is not a TTY, the container still gets `-i`. Give non-interactive runs `</dev/null` if the tool might wait on
stdin.

### Published ports

No session publishes a port unless asked. `emu run --publish PORT`, or the repo's policy `publish` key, publishes it on
the container and macOS VM routes at the session's own loopback address `127.0.0.N`, never `localhost` or `0.0.0.0`.

Publishing opens no egress, but the page is the agent's. Open it in a separate browser profile (see
[Previewing a session's port](reference/environment.md#previewing-a-sessions-port)). Previewing after `emu import`
instead runs agent-written code on the host.

On the macOS VM route, ports 3128 and 3129 are refused, because emu's own tunnels use them.
