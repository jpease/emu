# Security model

emu assumes the agent in a session may misbehave, for example after a prompt injection in an issue, a dependency or a
web page. It protects your host files, your credentials, your other repos and your network access from that agent.
Every commit the session produces is untrusted code.

Apple-platform repos run in a per-session macOS VM, which has its own layers ([apple.md](apple.md)). Each guest also
loads a pf firewall filter that accepts inbound traffic only from the host. Design decisions are in
[DECISIONS.md](../DECISIONS.md).

## Model

### Host files never exposed

The repo is **not mounted**. The agent works on a clone of one branch, seeded from a `git bundle`. Untracked files
reach it only when you name them. Uncommitted changes to tracked files reach it only with `emu run --uncommitted` or the
policy key `seed_uncommitted`. A changed credential file then stops the run, judged by its name.

What `home_seed`, `siblings` and policy `context` name is checked twice before it is copied. A file or directory whose
name is on the credential deny list is refused, and then `gitleaks` scans what the files hold: a finding refuses the
start. `--include` and policy `include` are your explicit choice, so both checks only warn. The scan finds the patterns
`gitleaks` knows and passes over binary files and archives, so it is no proof that a file holds no secret.
[What is scanned](reference/owner-config.md#secret-scan-of-copied-files).

The clone has the whole history of the branch, deleted files included. The policy key `seed_depth` limits it to the last
commits ([History depth](reference/session-contents.md#history-depth)).

Before it sends any history to a session, emu scans it with the host's `gitleaks`: the seeded branch, the `base`, the
submodules and uncommitted changes. A secret, or a scan that fails, refuses the start, the sync or the task's reset.
Only an entry in your host policy file lets a reviewed finding through. Without `gitleaks` nothing is scanned, and a note
says so. Verify runs, Git LFS files and commit messages are not scanned.
[What is scanned](reference/session-contents.md#secret-scan-of-the-history).
[What the clone holds](reference/session-contents.md#host-files-never-exposed).

### No credentials

The session gets no `~/.ssh`, no agent socket and no Keychain. Of the host's environment it gets only the terminal's
type (`TERM`, `COLORTERM`). The clone has no remote, and it
[commits as `agent`](reference/session-contents.md#commit-author) unless the repo's policy says otherwise. On the
container and macOS VM routes, a per-session key forwarder holds API keys and the shared logins outside the session.

A login made inside a session is readable. The tool stores it in a file in that repo's HOME, and every later session of
the repo can read the file and send it out, refresh token included. `emu run` warns when HOME holds one for the
session's tool. A key in the env file or `emu login add` keeps the login on the host
([Logins in HOME](reference/logging-in.md#logins-in-home)).

A `[credential]` table lets the `--net dev` sessions of the repos that list it use a host token, read-only, without
holding it ([Host credentials](reference/logging-in.md#host-credentials-credential)).
With `kind = "npm"` or `"pypi"` it installs from a private registry, and publishing is refused.
With `kind = "git"` it fetches private git repositories. The forwarder then sends request bodies of up to 4 MiB to the
declared host, on the declared repositories, and never a push. `paths` limits the repository URL, and a host that shares
objects between forks may serve a related fork's commit by its SHA. Use a token scoped to the declared repositories.
[Where keys and logins live](reference/session-contents.md#no-credentials).

### Per-repo state

A session mounts only its own repo's workspace and HOME, and no volume is shared between repos, so it cannot plant code
that another repo's session runs or imports. It can plant code that the next session of the same repo loads.
[Volumes and cleanup commands](reference/session-contents.md#per-repo-state).

### Egress

All outbound traffic goes through one proxy, to port 443 on allowlisted hostnames only. Each tool reaches its own
vendor's hosts and no other vendor's. With a key or shared login the key forwarder holds, it reaches none of them itself.
`emu run` checks this before the tool starts and refuses the session on a failure.
[How egress is enforced](reference/network-controls.md#egress).

### Remote MCP servers

The OAuth tokens of remote MCP (Model Context Protocol) servers stay on the host. A gateway forwards read tools and
queues write tools for `emu mcp file`. [Gateway details](reference/network-controls.md#remote-mcp-servers).

What a server returns, to a `read` or `auto` call or as the result of a filed one, can be text that strangers wrote.
emu cannot tell, so the [public-tracker check](#what-the-allowlist-does-not-stop) does not cover it. Enable only servers whose content
you would let the session read.

### Container

The session container has a read-only root filesystem, no added capabilities, and CPU, memory, process and time limits.
[Container limits and timeouts](reference/resource-limits.md#container).

### Disk

Volumes have no size limit. `emu run` keeps a free-space floor (`--min-free`, default 10g) and stops a session that
drops below it. A start also needs room for the live sessions. `emu import` limits what a session's bundle can cost the
host.
[Disk floor and import caps](reference/resource-limits.md#disk).

### Getting work out

`emu import` stores a session's commits as `refs/agent/<slug>/*` and checks nothing out. A change to git hooks or agent
config blocks the import unless you pass `--accept-risky`. A secret finding or a failed secret scan blocks it unless you
pass `--accept-secrets` at a terminal. A finding you reviewed can be
[acknowledged in your host policy file](reference/import-controls.md#acknowledging-a-finding) instead.
[What import blocks and lists](reference/import-controls.md#getting-work-out).

`emu diff` shows a running session's work before any import. git runs inside the session's container or VM, as the
session's user, because the clone's git configuration is the agent's. The host runs nothing from the clone, writes no
ref or file, and escapes control characters in what comes back. A hostile session can forge that text, so it proves
nothing about what an import will hold.
[What it shows](reference/review.md#a-running-session).

### Risky-path acceptance

A repo's `accept_risky_paths` key, in your host policy file, names paths whose changes an import lets through.
[How entries match](reference/import-controls.md#risky-path-acceptance).

### Your terminal

emu filters what the tool sends to your terminal, also when you redirect its input or one of its outputs. A session
cannot read or set the clipboard, and cannot have the terminal type an answer of the session's choice into your shell.
Text and drawing pass, so a session can still show you anything, a false prompt included. The repo's `raw_terminal`
policy key turns the filter off.

Links (OSC 8) pass too. One you click opens on your host, outside the session's network allowlist, and its text need not
match its address, so check the address before you click.

What goes to a file or a pipe is not filtered: it gets every byte the tool wrote. So `emu run … | cat`, or showing a
saved file later, lets the sequences in it act on your terminal.
See [What the tool cannot send to your terminal](reference/running.md#what-the-tool-cannot-send-to-your-terminal).

## What persists in HOME

A repo's HOME is not reset between sessions, or by `--fresh` on the same repository. Shell startup files, CLI settings
and hooks, and caches carry over, whatever the next session's `--net` or tool. So a session on untrusted input can
leave something that a later `--net dev` session runs. `emu clean --home` resets it.
[What persists and how emu narrows it](reference/session-contents.md#what-persists-in-home).

The clone's git config, hooks and build output carry over the same way until `emu run --fresh`.
[What persists in the clone](reference/session-contents.md#what-persists-in-the-clone).

## From session to push

You bring work out with `emu import`, look at it with `emu review`, merge it yourself or with `emu land`, and push from
the host. [The steps and their checks](reference/import-controls.md#from-session-to-push).

## Lead agents

A lead agent is an agent on the host that drives emu with your credentials. It is not sandboxed, and it reads text the
session wrote, which can carry instructions to it. `emu lead` starts one under a lock-down profile, and a landing still
needs your confirmation. A tool started any other way has your shell and credentials.
[How emu restricts a lead agent, and what an injected one can still do](reference/lead-agents.md#lead-agents).

## A VM you drive by hand

[`emu vm open`](apple.md#opening-a-vm-by-hand) is driven by you, and it holds no repo and no key. The network rules run
on the Mac, so they hold even with an administrator in the guest (`--admin`).

## If you suspect a session was compromised

[incident-response.md](incident-response.md) has the steps: quarantine, read the record, inspect, discard.

## What a session cannot do

By default a session has no Docker daemon and no socket, and emu runs no service containers. A repo that needs them
either turns Docker on (below) or marks these stages host-only:

- `docker compose` (up, config checks, e2e stacks);
- `docker build`, `docker run`, `docker exec`, `docker info`;
- stages that depend on a daemon: boot checks of built images, compose or CSP lanes, conformance runs, Docker-based
  cross-platform checks, runner images.

A database or other server a gate needs can run as a process inside the session, installed through the per-repo image
extension. The `web-test` template's `emu-pg` starts PostgreSQL. On the Linux VM route, with Docker on, emu can start
[services the repo declares](reference/linux-vm-route.md#services-a-repo-declares) instead.

### Docker in a session

The policy key `docker = true` gives a repo's sessions a Docker engine of their own, and `verify_docker` gives one to its
verify runs. Only the Linux VM route on macOS serves it. Every other route refuses the session.

- The engine is rootless and runs as the agent's uid. `docker run --privileged` never gives root in the guest.
- The VM is the boundary. Nested containers share only the session VM's kernel. They reach no other session and no host
  Docker. A kernel escape reaches only its own VM, which has no network device.
- Nested containers leave only through the session's proxy and lists.
- A service the repo's policy declares is such a container. Its environment is policy text that the session can read, so
  put no secret there.
- On `dev` the engine pulls public images of Docker Hub and `ghcr.io` through emu's read-only image route. A push fails:
  the registries' hosts are on no list. The names of the images it asks for leave the host.
- Nested `--memory` and `--cpus` are not enforced. The VM's memory, with `docker_mem` added, bounds everything.
- What containers write is returned to the agent before export, so it reaches `emu import` like other work.

Image sources per profile, `NO_PROXY` and the rest are in
[Docker in a session](reference/linux-vm-route.md#docker-in-a-session).

### Licensed datasets

Licensed read-only datasets (for example a multi-GB audio corpus) stay host-only, and corpus QA runs on the host and in
CI. One reason is the licence. The other is that a `dev` session can send any file it reads to an allowlisted host.

## Limits and notes

### Submodules and Git LFS

A session clones commits and the tags on them. A submodule arrives from your own copy of it, with the history of the
commit your repo records and no remote. It is read-only: commits made in it are not imported. Submodules inside a
submodule stay out. Git LFS files have their content only when your repo has their objects.
[Details](reference/session-contents.md#submodules-and-git-lfs).

### What the allowlist does not stop

The allowlist works on hostnames, with no TLS interception. It does not limit which account receives traffic, or what
the provider's own servers do for a request.

A `CONNECT` names only the host, so emu cannot see the HTTP `Host` inside the tunnel. When a shared CDN serves an
allowlisted name, the CDN decides what to do with a request whose `Host` differs. This is not tested against any CDN.

The host passes no GitHub or registry credentials to a session, apart from any `[credential]` table the repo lists. But a
prompt-injected agent can use a token supplied in the content it reads to:

- without a held key, send data to its own vendor's hosts under the attacker's account: claude.ai or
  console.anthropic.com from a claude session, chatgpt.com from a codex session, `www.googleapis.com` (a front for many
  Google APIs) from a gemini session;
- upload to a host you added with `allow_dev` or `allow_llm`, if that host takes uploads.

Publishing to npm, PyPI, crates.io, Hex, Maven Central, the Gradle plugin portal, RubyGems or NuGet, and pushing to
GitHub, are closed: their hosts are reached only through emu's read-only registry proxy. A `github.com` you list
yourself in `allow_dev` opens the push.

Reading GitHub still leaks, slowly. A `dev` session chooses the names it asks for (an owner, a repository, a ref, a
file), and emu sends each request to GitHub. An injected agent can encode data in those names. GitHub sees them, and the
owner of a repository may see that it was read. Nothing limits how much a session sends this way. A session can also
read whatever anyone published there, instructions and exploit code included ([GitHub](reference/allowlist.md#github)).

With a key or shared login the key forwarder holds, the session reaches none of its vendor's hosts, unless your policy
adds one. It cannot spend an attacker's key at the provider's API host or bypass the forwarder's filter. A session whose
login lives in HOME still reaches those hosts directly.

A login in HOME lets the session use everything that account can do at the vendor. That may include work on the vendor's
machines, outside emu's network rules. So a claude session needs a held key, unless you start it with `emu run` in a repo whose policy sets
`claude_login` ([Claude logins](reference/logging-in.md#claude-logins)). A key or shared login the forwarder holds passes inference and the model list
only, so prefer one of those. See [Logins in HOME](reference/logging-in.md#logins-in-home).

Use `--net llm` for repos exposed to untrusted content (issues, PRs, dependencies, web pages). It removes the registries
and GitHub (see [Customising the allowlist](reference/allowlist.md)). `dev` stays the default.

The policy key `llm_registry = true` gives a repo's `llm` sessions and tasks the read-only registry proxy, and no GitHub
or web proxy. It opens a slow channel out:

- The session chooses which package names and versions it asks for, and emu forwards each request to the upstream
  registry. An injected agent can encode data in those names.
- A Go module path starts with a host name. For a module it does not hold, the public Go proxy asks that host. So an
  attacker's own server can receive what the path encodes.
- Nothing limits how much a session sends this way. `docker logs emu-goproxy` lists each request on a Linux host.

The key is off by default. `emu run` names the channel at every start of such a session.

emu applies this advice to staged GitHub text. A public `issues_repo` staged outside `llm` gets a warning. It is refused
for `--yolo` runs, tasks and schedules, unless:

- the repo's `allow_public_tracker` policy key says otherwise; or
- the run names issues with `--issue N`, and an owner, member or collaborator wrote every issue and comment.

An `llm` session counts as `dev` here when something lets it reach past the model API:

- `provider_tools` with `web_fetch` or `web_search`, which the provider runs on its own machines;
- a `claude_login` in use;
- codex or gemini without a key or shared login on the host, since a login made in the session talks to the vendor
  itself, past the key forwarder's checks;
- a host in `allow_llm`, global or the repo's; or
- an `mcp` server with `read` or `auto` tools, whose calls are sent without asking you.

These do not count, so a public tracker's text reaches such a session unchecked: `llm_registry`, with the slow channel
above, `code_execution`, omp without a held credential, whose sessions reach no vendor host, and an `mcp` server with
`write` tools only, whose calls wait for you to file them.

### macOS UI tests

`emu vm golden create --ui-automation on` ([apple.md](apple.md#ui-tests)) lets any process in the guest control its
screen, keyboard and pointer without asking. It holds for every session and verify run of that golden, whatever the
repo, and is off by default.

The flag is your consent. macOS has a warning of its own for this step, which says to continue only on a dedicated CI
device without personal data. It appears in the manual step, and not when emu sets the image up by itself.

- **What a hostile agent gains:** it can operate other apps on the guest's desktop, and click through macOS prompts
  that need no administrator. It already runs as the user of that desktop.
- **What stays:** a prompt for an administrator needs a password nobody has. The egress proxy and the VM firewall are on
  the host. The guest gets no file or credential it would not get otherwise, and it is deleted after the session.

### Vendor data retention

Code and conversations go to the model vendor under the retention and training settings of your account with that
vendor. emu sets, checks and reports none of them.

### MCP gateway

Read tools return the service's data to the session, which can pass it on to any host its profile allows. The gateway
limits which tools run, and leaves what a read returns unlimited. Some gateway behaviour is not yet checked live.
[MCP gateway limits](reference/network-controls.md#mcp-gateway).

### One user per Mac

emu assumes one user on the Mac. Other local accounts are considered in two places only: the key forwarder's Unix
socket and the MCP gateway's, each in a mode 700 directory. Nothing else is designed or tested for a second account.

### Trusted vendor CLIs

The vendor CLIs (claude, codex, gemini) and omp are trusted. Their remote configuration flags, telemetry and any
server-driven behaviour run inside the session, with the session's egress.

omp's settings overlay turns off its update, plugin and model-catalog fetches. omp's OAuth requests carry another
client's identity (Claude Code's, the Codex client's). That is an account-terms question for the owner that emu does not
settle.

### Held provider keys

A held key is spendable but not readable. A prompt-injected agent can send inference requests through the forwarder
until the session ends, so set hard provider spend caps on every key emu holds. The forwarder's request filter does not
cover a login that lives in the session's HOME.
[What the forwarder refuses](reference/logging-in.md#what-the-forwarder-passes-on).

### Docker host limits

On a Linux host the container route's sessions are ordinary containers of the host's Docker daemon, whose disk every
volume shares. Set Docker's data root on a volume with room, or Docker's disk can fill the host volume before
`--min-free` sees it fill. Container caps do not bound native processes on the host.

### Shared kernel

On macOS no session shares a kernel with another or with the host. Each runs in a VM of its own, with its Docker engine
if the owner turns one on.

On a Linux host the container route's sessions share the host's kernel with everything else on it: other containers,
Squid, the host's own processes. A kernel escape from a session (no added capabilities, default seccomp, uid 1000) would
reach all of it.

By default these containers run in Docker's default runtime, `runc`. With the global policy key `container_runtime` the
sessions, verify runs and helpers run in a runtime you installed, such as gVisor's `runsc`. An escape then has to get
through that runtime's own kernel first. Squid, the registry proxy, the key forwarder and the MCP gateway stay in
Docker's default. emu's tests do not cover a sandboxed runtime
([Container runtime](reference/resource-limits.md#container-runtime)).

The session network's bridge has no address in the host's root namespace (`gateway_mode_ipv4=isolated`). That keeps
sessions off services listening there, but does not stop a kernel escape. That is why a Linux host's route refuses
`docker = true`.

### Published ports

No session publishes a port unless asked. A published page is the agent's, so open it in a separate browser profile.
[Where a port is published](reference/network-controls.md#published-ports).
