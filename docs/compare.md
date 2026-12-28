# emu compared with other agent sandboxes

Checked on 2026-12-17; microsandbox and sand were added, and their sources read, on 2026-12-22. Each claim about another
tool cites that tool's own docs in a numbered source. Claims about emu link to emu's docs in the notes under the tables.

## The tools

- **Docker Sandboxes** (`sbx`): a coding agent in a microVM, local or in Docker's cloud, from a CLI, web console or API
  [\[1\]][1].
- **sandbox-runtime** (`srt`): Anthropic's OS-level sandbox for any process, a "Beta Research Preview" per its README
  [\[10\]][10]. `anthropic-experimental/sandbox-runtime` now redirects to `anthropics/sandbox-runtime`.
- **yolobox**: a container with your project mounted and your home directory left out [\[12\]][12].
- **container-use**: Dagger's MCP server giving each agent a container and a git branch. Its README says the project is
  archived and no longer maintained [\[17\]][17].
- **claude-code-devcontainer**: Trail of Bits' dev container for Claude Code. Its README says it is archived, gets no
  new features and recommends [coop](https://github.com/trailofbits/coop) [\[21\]][21].
- **microsandbox** (`msb`): local microVMs for untrusted workloads, from a CLI or SDK; "beta software" per its README
  [\[26\]][26].
- **sand**: a coding agent in a local Linux container on Apple's `container` runtime, on a copy-on-write clone of your
  project [\[33\]][33].
- **Dev containers**: the Development Container Specification, as used by VS Code's Dev Containers extension
  [\[23\]][23] [\[25\]][25].

## At a glance

The two tables give the short answers, and the notes under them add the detail. "Not documented" means the tool's own
docs, as read on the date above, don't say.

| Tool | Isolation boundary | Network egress control | Model credentials |
|---|---|---|---|
| emu | VM per session on macOS; shared-kernel container on Linux | One proxy, allowlisted hostnames only | Forwarder holds keys; session sees a placeholder |
| Docker Sandboxes | MicroVM per sandbox [\[1\]][1] [\[2\]][2] | Denied unless a rule allows [\[2\]][2] [\[3\]][3] | Host proxy adds saved API keys [\[4\]][4] |
| sandbox-runtime | OS-level sandbox, no container required [\[10\]][10] | Denied by default; allowed domains via proxies [\[10\]][10] | Optionally withholds or masks credentials [\[10\]][10] |
| yolobox | Docker, Podman or Apple container [\[12\]][12] | Normal bridged network; `--no-network` turns it off [\[14\]][14] | Passes common token variables from host [\[14\]][14] |
| container-use | Container per environment, powered by Dagger [\[17\]][17] | Not documented | Model keys not documented; project secrets go into environment [\[17\]][17] [\[19\]][19] |
| claude-code-devcontainer | Docker dev container [\[21\]][21] | Full by default; optional, user-changeable allowlist [\[21\]][21] | Forwarded OAuth token, readable inside [\[21\]][21] |
| Dev containers | Container, through Docker or a Docker-compliant CLI [\[23\]][23] | Not documented | Model keys not documented; shares Git and SSH access [\[24\]][24] |
| microsandbox | MicroVM per sandbox, own Linux kernel [\[28\]][28] | Public internet only by default [\[29\]][29] | Guest gets placeholder; host proxy swaps it [\[31\]][31] |
| sand | Local Linux container on Apple Containerization [\[33\]][33] [\[34\]][34] | Optional DNS-name filter; otherwise not documented [\[35\]][35] | `.env` file or named host variables [\[37\]][37] |

| Tool | Gets the repo as | Work comes back by | Host platforms | Licence |
|---|---|---|---|---|
| emu | Clone of committed work; no mount | `emu import`, `review`, then `land` | macOS; Linux in part | GPL-3.0-or-later |
| Docker Sandboxes | Read-write mount, or private clone [\[6\]][6] [\[7\]][7] | Live edits, fetch or push [\[7\]][7] | macOS, Windows, Ubuntu, cloud [\[8\]][8] [\[9\]][9] | Not stated on pages read [\[5\]][5] |
| sandbox-runtime | Your files, in place [\[10\]][10] | Direct writes; review step not documented [\[10\]][10] | macOS, Linux; Windows alpha [\[10\]][10] | Apache-2.0 [\[11\]][11] |
| yolobox | Read-write mount of project [\[14\]][14] | Edits mounted project; with `fork`, syncs via Git remote [\[16\]][16] | macOS, Linux [\[15\]][15] | MIT [\[12\]][12] |
| container-use | Fresh environment on own git branch [\[18\]][18] | `container-use merge` or `apply` [\[18\]][18] | Needs Docker and Git [\[20\]][20] | Apache-2.0 [\[17\]][17] |
| claude-code-devcontainer | Your project directory [\[21\]][21] | Direct edits; review step not documented [\[21\]][21] | Docker Desktop, OrbStack or Colima [\[21\]][21] | Apache-2.0 [\[22\]][22] |
| Dev containers | Mounted folder, or clone in isolated volume [\[23\]][23] | Mounted folder edits; review step not documented [\[23\]][23] | Docker on Windows, macOS, Linux, or remote host [\[23\]][23] | Specification: CC-BY-4.0 [\[25\]][25] |
| microsandbox | Bind mount or copy [\[32\]][32] | Mount writes or patch; review not documented [\[32\]][32] [\[40\]][40] | macOS (Apple silicon), Linux (KVM), Windows (WHP) [\[26\]][26] | Apache-2.0 [\[26\]][26] [\[27\]][27] |
| sand | Copy-on-write clone of working directory [\[36\]][36] | Pull-only: `git pull` from the host [\[33\]][33] [\[36\]][36] | Apple silicon, macOS 26 or later [\[33\]][33] | Apache-2.0 [\[39\]][39] |

### Isolation boundary

- emu on macOS gives each session a Linux VM with the session's container inside. A Linux host's session is a Docker
  container sharing the host's kernel. Apple-platform repos get a macOS VM
  ([Platform support](../README.md#platform-support), [Shared kernel](security.md#shared-kernel), [apple.md](apple.md)).
- Each Docker Sandboxes microVM has its own filesystem [\[1\]][1] [\[2\]][2].
- sandbox-runtime uses `sandbox-exec` on macOS, bubblewrap on Linux, and on Windows a dedicated user account with a
  Windows Filtering Platform fence [\[10\]][10].
- For hostile code, yolobox's README suggests rootless Podman or a VM [\[12\]][12] [\[13\]][13].
- claude-code-devcontainer's README calls a container "containment, not a strong security boundary" [\[21\]][21]. <!-- raven-hygiene: allow -->
- microsandbox microVMs run on a hardware hypervisor: KVM on Linux, Hypervisor.framework on macOS [\[28\]][28].
- sand's docs describe Apple Containerization as hardware isolation via Apple silicon [\[33\]][33] [\[34\]][34].

### Network egress control

- emu sends all traffic through one proxy. Each tool reaches its own vendor's hosts, and `--net llm` drops GitHub and
  the package registries ([Egress](security.md#egress),
  [What the allowlist does not stop](security.md#what-the-allowlist-does-not-stop)).
- Docker Sandboxes has Locked Down, Balanced and Open presets, enforced by a host proxy [\[2\]][2] [\[3\]][3].
- sandbox-runtime's allowed domains go through host proxies. TLS termination for request filtering is optional and
  experimental [\[10\]][10].
- claude-code-devcontainer's optional iptables allowlist runs inside the container, where its user can change it
  [\[21\]][21].
- microsandbox by default denies private ranges, loopback, cloud metadata and the host. Custom policies can allow
  hostnames; an HTTPS rule by hostname needs TLS inspection by default. `--no-net` turns networking off [\[29\]][29]
  [\[30\]][30].
- sand's `--allowed-domains-file` filters DNS names in the kernel with eBPF, after `sand install-ebpf-support`
  [\[35\]][35].

### How model credentials reach the agent

- emu reads keys from `~/.config/emu/env`. On the container and VM routes a per-session key forwarder holds the key. A
  login made inside a session stays in that repo's HOME and talks to the provider directly
  ([No credentials](security.md#no-credentials), [Held provider keys](security.md#held-provider-keys),
  [Credentials](guides/credentials.md)).
- Docker Sandboxes' proxy runs outside the sandbox, so the agent uses a saved key without reading it. A Claude
  subscription signs in with `/login` in the sandbox [\[4\]][4] [\[5\]][5].
- sandbox-runtime's `credentials` setting withholds environment variables or files, or masks them with a sentinel the
  proxy swaps for the real value on egress [\[10\]][10].
- yolobox passes a short list of common API and token variables; `--no-env-passthrough` turns that off [\[14\]][14].
- container-use's docs don't cover model keys, since your agent calls it as an MCP server [\[17\]][17]. Project
  secrets are references (1Password, environment, Vault, file) resolved into the container's environment [\[19\]][19].
- claude-code-devcontainer forwards `CLAUDE_CODE_OAUTH_TOKEN`; tokens are readable inside the container [\[21\]][21].
- The Dev Containers extension reuses your local Git credential helper and forwards a running SSH agent [\[24\]][24].
- A microsandbox secret binding puts a placeholder in the guest; the host proxy swaps in the value for allowed hosts,
  which needs TLS inspection for that host [\[31\]][31].
- sand passes only the variables a command needs. Its Claude Code how-to saves a `CLAUDE_CODE_OAUTH_TOKEN` in `.env`
  [\[37\]][37] [\[38\]][38].

### How the agent gets the repo

- emu seeds a clone from a git bundle of the checked-out branch, without mounting the repo. Uncommitted changes to
  tracked files go in on request ([Host files never exposed](security.md#host-files-never-exposed)).
- Docker Sandboxes mounts your current directory by default. Clone mode gives a private clone with the host repo mounted
  read-only [\[6\]][6] [\[7\]][7].
- sandbox-runtime runs on your files, writing only to paths you allow, such as `.` [\[10\]][10].
- yolobox mounts your project at its real path. `--readonly-project` mounts it read-only with outputs in `/output`;
  `fork` gives a copied folder [\[14\]][14] [\[16\]][16].
- container-use starts from your current branch [\[18\]][18].
- claude-code-devcontainer works in `/workspace` and mounts `.git/config` and `.git/hooks` read-only [\[21\]][21].
- microsandbox bind-mounts a host directory, writable or read-only, or copies it with `--copy-dir`; its agent guides
  mount it writable [\[32\]][32] [\[40\]][40].
- sand's APFS clone is mounted at `/app`, and host filesystem access is limited to it [\[34\]][34] [\[36\]][36].

### How its work returns to your repo

- `emu import` brings commits back as `refs/agent/...` branches and blocks risky paths and found secrets. `emu review`
  shows them. `emu land` merges one after Touch ID or your password
  ([Getting work out](security.md#getting-work-out), [Landing](reference/import-controls.md#landing)).
- With Docker Sandboxes' direct mount, changes appear in your checkout as made. In clone mode you fetch the branch, or
  the agent pushes it to a remote [\[7\]][7].
- container-use: inspect with `log`, `diff` or `checkout`, then `container-use merge`, or `container-use apply` to stage
  [\[18\]][18].
- claude-code-devcontainer's `devc cp` copies a path out of the container [\[21\]][21].
- microsandbox's guide exports a patch from a copied project; bind-mount writes land in the host directory
  [\[32\]][32] [\[40\]][40].
- sand: commit in the sandbox, then `git pull sand/<name> <branch>` on the host. The sandbox's `origin` push is disabled
  [\[33\]][33] [\[36\]][36].

### Host platforms

- emu is tested on Apple silicon macOS; see [Where emu is narrower](#where-emu-is-narrower).
- Docker Sandboxes installs on macOS 14 or later (Apple silicon), Windows 11 (x86-64) and Ubuntu 24.04 or later (x86-64
  or Arm64), and has cloud sandboxes [\[8\]][8] [\[9\]][9].
- yolobox runs on macOS with Docker Desktop, OrbStack, Colima, Podman machine or Apple container, and on Linux with
  Docker or Podman [\[15\]][15].
- container-use installs with Homebrew on macOS, or with an install script on all platforms [\[20\]][20].
- sand needs Apple `container` CLI 1.7.1 [\[33\]][33].

### Licence

- emu's licence is in [LICENSE](../LICENSE).
- The Docker Sandboxes pages read don't state a licence. `sbx login` signs in to Docker, and cloud sandboxes need a
  Docker Sandboxes plan [\[5\]][5].

## Where another tool is the better fit

- **You work on Windows, or Linux is your main machine.** Docker Sandboxes installs on Windows 11, Ubuntu and Apple
  silicon macOS [\[8\]][8]; srt on macOS and Linux, Windows in alpha [\[10\]][10]; dev containers wherever Docker
  runs [\[23\]][23]. emu lists macOS and Linux only, with no `emu land` or macOS VM route on Linux
  ([Platform support](../README.md#platform-support)).
- **You want a microVM on Linux or Windows.** microsandbox gives each sandbox a microVM and kernel on Linux (KVM),
  Windows (WHP) and Apple silicon [\[26\]][26] [\[28\]][28]. emu's Linux route shares the host's kernel, and it has
  no Windows route ([Platform support](../README.md#platform-support), [Shared kernel](security.md#shared-kernel)).
- **You want to run sandboxes from your own code.** microsandbox has SDKs for TypeScript, Rust, Python, Go and Ruby,
  starts a microVM as a child process and can fork or snapshot a running sandbox [\[26\]][26]. emu is a command-line
  tool for agent sessions ([README](../README.md#everyday-use)).
- **You want the agent to start from your uncommitted work.** sand clones your working directory as it is now
  [\[36\]][36], and microsandbox can mount your project [\[40\]][40]. emu seeds committed work, and
  with `--uncommitted` your changes to tracked files ([Host files never exposed](security.md#host-files-never-exposed)).
- **You want an OS-level sandbox around one command, without a VM or container.** srt wraps any command or local MCP
  server [\[10\]][10]. emu uses it to confine a lead agent
  ([Delegating from a lead agent](guides/delegating-from-a-host-agent.md)).
- **You want to see the agent's edits in your editor as it makes them.** Docker Sandboxes shares your directory by
  default [\[6\]][6], microsandbox's guides mount your project writable [\[40\]][40], and the Dev Containers
  extension runs your editor's extensions inside the container [\[23\]][23]. claude-code-devcontainer's README warns
  that this path lets code in the container run commands on your host [\[21\]][21]. In emu you see work only after
  `emu import` ([Getting work out](security.md#getting-work-out)).
- **An organization sets the rules for its developers' sandboxes.** Docker Sandboxes administrators can apply network,
  filesystem and MCP tool policies to licensed members' local sandboxes [\[2\]][2] [\[3\]][3]. microsandbox
  documents a protected `managed.json` overriding users' settings on employee devices [\[42\]][42]. emu's allowlist
  additions live in your own `~/.config/emu/policy.toml` ([Egress](security.md#egress)).
- **You want the agent to keep working while your computer is off.** Docker Sandboxes runs cloud sandboxes on
  Docker-managed infrastructure [\[9\]][9], and Microsandbox Cloud on infrastructure its makers manage
  [\[41\]][41]. emu sessions run on your machine ([How it works](../README.md#how-it-works)).
- **You use an agent emu doesn't run.** yolobox has shortcuts for Claude Code, Codex, Kimi Code, Gemini, Antigravity,
  OpenCode, Copilot and Pi [\[12\]][12]; Docker Sandboxes lets you package your own agent [\[1\]][1]; sand wires up
  OpenCode [\[33\]][33]; microsandbox has a guide for it [\[40\]][40]. emu runs Claude Code, Codex, Gemini CLI, omp
  or a shell ([README](../README.md#everyday-use)).
- **You want filtering inside HTTPS requests.** srt's experimental TLS-terminating mode can filter decrypted requests
  [\[10\]][10]. microsandbox's TLS inspection enables URL policy checks and request logging [\[30\]][30]. emu's
  proxy allows CONNECT to port 443 for allowlisted hostnames and filters by hostname
  ([Egress](security.md#egress), [What the allowlist does not stop](security.md#what-the-allowlist-does-not-stop)).

## Where emu is narrower

These limits come from emu's own docs.

- **Pre-1.0.** Expect breaking changes between releases ([README](../README.md)).
- **Apple silicon macOS is the tested platform.** Intel Macs are untested, and the release tarball is Apple silicon only
  ([Platform support](../README.md#platform-support), [install.md](install.md#from-the-release-tarball)).
- **Linux gets a subset.** Container route only: no `emu land`, macOS VM route or `emu schedule`, and sessions share the
  host's kernel ([Platform support](../README.md#platform-support), [Shared kernel](security.md#shared-kernel)).
- **GPL-3.0-or-later.** sandbox-runtime, container-use, claude-code-devcontainer, microsandbox and sand use Apache-2.0,
  and yolobox MIT ([LICENSE](../LICENSE)).
- **The allowlist filters by hostname**, so it limits where traffic goes and not which account receives it. A token
  handed over by a prompt injection can send data to the agent's own vendor under another account ([What the allowlist
  does not stop](security.md#what-the-allowlist-does-not-stop)).
- **It needs a git repo.** Untracked files are not cloned and submodule contents don't arrive
  ([Host files never exposed](security.md#host-files-never-exposed),
  [Submodules and Git LFS](security.md#submodules-and-git-lfs)).
- **It needs a model key or login**, set up first since a session has no browser
  ([Credentials](guides/credentials.md)).
- **Some protections are not yet checked live.** The key forwarder's verification with real keys is pending
  ([Held provider keys](security.md#held-provider-keys)).
- **It doesn't set your vendor's retention or training settings**
  ([Vendor data retention](security.md#vendor-data-retention)).

## How this page was checked

Claims about other tools come from their own READMEs or docs, listed below, with none from third-party articles. If
something is out of date, an [issue or pull request](https://github.com/jpease/emu/issues) is welcome.

## Sources

1. Docker Sandboxes, [Docker Sandboxes](https://docs.docker.com/sandboxes/), accessed 2026-12-17.
2. Docker Sandboxes, [Security model](https://docs.docker.com/sandboxes/security/), accessed 2026-12-17.
3. Docker Sandboxes, [Outbound network access](https://docs.docker.com/sandboxes/network-access/), accessed
   2026-12-17.
4. Docker Sandboxes, [Credentials and secrets](https://docs.docker.com/sandboxes/credentials/), accessed 2026-12-17.
5. Docker Sandboxes, [Get started with Docker Sandboxes](https://docs.docker.com/sandboxes/get-started/), accessed
   2026-12-17.
6. Docker Sandboxes, [Workspaces and files](https://docs.docker.com/sandboxes/workspaces/), accessed 2026-12-17.
7. Docker Sandboxes, [Use Git with sandboxes](https://docs.docker.com/sandboxes-cli/workflows/git/), accessed
   2026-12-17.
8. Docker Sandboxes, [Install Docker Sandboxes](https://docs.docker.com/sandboxes-cli/install/), accessed 2026-12-17.
9. Docker Sandboxes, [Local and cloud sandboxes](https://docs.docker.com/sandboxes/local-and-cloud/), accessed
   2026-12-17.
10. sandbox-runtime, [README](https://github.com/anthropics/sandbox-runtime), accessed 2026-12-17.
11. sandbox-runtime, [LICENSE](https://github.com/anthropics/sandbox-runtime/blob/main/LICENSE), accessed 2026-12-17.
12. yolobox, [README](https://github.com/finbarr/yolobox), accessed 2026-12-17.
13. yolobox, [Security Model](https://yolobox.dev/security), accessed 2026-12-17.
14. yolobox, [Flags](https://yolobox.dev/flags), accessed 2026-12-17.
15. yolobox, [Installation & Setup](https://yolobox.dev/getting-started), accessed 2026-12-17.
16. yolobox, [Commands](https://yolobox.dev/commands), accessed 2026-12-17.
17. container-use, [README](https://github.com/dagger/container-use), accessed 2026-12-17.
18. container-use, [Environment Workflow][18], accessed 2026-12-17.
19. container-use, [Secrets Management](https://github.com/dagger/container-use/blob/main/docs/secrets.mdx), accessed
    2026-12-17.
20. container-use, [Quickstart](https://github.com/dagger/container-use/blob/main/docs/quickstart.mdx), accessed
    2026-12-17.
21. claude-code-devcontainer, [README](https://github.com/trailofbits/claude-code-devcontainer), accessed 2026-12-17.
22. claude-code-devcontainer, [LICENSE](https://github.com/trailofbits/claude-code-devcontainer/blob/main/LICENSE),
    accessed 2026-12-17.
23. VS Code, [Developing inside a Container](https://code.visualstudio.com/docs/devcontainers/containers), accessed
    2026-12-17.
24. VS Code, [Sharing Git credentials with your container][24], accessed 2026-12-17.
25. Development Container Specification, [README](https://github.com/devcontainers/spec), accessed 2026-12-17.
26. microsandbox, [README](https://github.com/superradcompany/microsandbox), accessed 2026-12-22.
27. microsandbox, [LICENSE](https://github.com/superradcompany/microsandbox/blob/main/LICENSE), accessed 2026-12-22.
28. microsandbox, [Isolation boundary](https://github.com/superradcompany/microsandbox/blob/main/docs/security/isolation.mdx),
    accessed 2026-12-22.
29. microsandbox, [Networking](https://github.com/superradcompany/microsandbox/blob/main/docs/networking/overview.mdx),
    accessed 2026-12-22.
30. microsandbox, [TLS inspection](https://github.com/superradcompany/microsandbox/blob/main/docs/networking/tls.mdx),
    accessed 2026-12-22.
31. microsandbox, [Secret handling](https://github.com/superradcompany/microsandbox/blob/main/docs/security/secrets.mdx),
    accessed 2026-12-22.
32. microsandbox, [Volumes](https://github.com/superradcompany/microsandbox/blob/main/docs/sandboxes/volumes.mdx),
    accessed 2026-12-22.
33. sand, [README](https://github.com/banksean/sand), accessed 2026-12-22.
34. sand, [Architecture and Trade-Offs](https://github.com/banksean/sand/blob/main/doc/ARCHITECTURE.md), accessed
    2026-12-22.
35. sand, [Network Filtering](https://github.com/banksean/sand/blob/main/doc/NETWORK_FILTERING.md), accessed 2026-12-22.
36. sand, [Git Remotes Between Host and Sandbox](https://github.com/banksean/sand/blob/main/doc/GIT_REMOTES.md),
    accessed 2026-12-22.
37. sand, [Configuration](https://github.com/banksean/sand/blob/main/doc/CONFIGURATION.md), accessed 2026-12-22.
38. sand, [Claude Code setup](https://github.com/banksean/sand/blob/main/doc/CLAUDE_CODE_HOWTO.md), accessed 2026-12-22.
39. sand, [LICENSE](https://github.com/banksean/sand/blob/main/LICENSE), accessed 2026-12-22.
40. microsandbox, [OpenCode guide](https://github.com/superradcompany/microsandbox/blob/main/docs/how-to/agents/opencode.mdx),
    accessed 2026-12-22.
41. microsandbox, [Microsandbox Cloud](https://github.com/superradcompany/microsandbox/blob/main/docs/cloud/overview.mdx),
    accessed 2026-12-22.
42. microsandbox,
    [Enforce team settings](https://github.com/superradcompany/microsandbox/blob/main/docs/enterprise/managed-configuration.mdx),
    accessed 2026-12-22.

[1]: https://docs.docker.com/sandboxes/
[2]: https://docs.docker.com/sandboxes/security/
[3]: https://docs.docker.com/sandboxes/network-access/
[4]: https://docs.docker.com/sandboxes/credentials/
[5]: https://docs.docker.com/sandboxes/get-started/
[6]: https://docs.docker.com/sandboxes/workspaces/
[7]: https://docs.docker.com/sandboxes-cli/workflows/git/
[8]: https://docs.docker.com/sandboxes-cli/install/
[9]: https://docs.docker.com/sandboxes/local-and-cloud/
[10]: https://github.com/anthropics/sandbox-runtime
[11]: https://github.com/anthropics/sandbox-runtime/blob/main/LICENSE
[12]: https://github.com/finbarr/yolobox
[13]: https://yolobox.dev/security
[14]: https://yolobox.dev/flags
[15]: https://yolobox.dev/getting-started
[16]: https://yolobox.dev/commands
[17]: https://github.com/dagger/container-use
[18]: https://github.com/dagger/container-use/blob/main/docs/environment-workflow.mdx
[19]: https://github.com/dagger/container-use/blob/main/docs/secrets.mdx
[20]: https://github.com/dagger/container-use/blob/main/docs/quickstart.mdx
[21]: https://github.com/trailofbits/claude-code-devcontainer
[22]: https://github.com/trailofbits/claude-code-devcontainer/blob/main/LICENSE
[23]: https://code.visualstudio.com/docs/devcontainers/containers
[24]: https://code.visualstudio.com/remote/advancedcontainers/sharing-git-credentials
[25]: https://github.com/devcontainers/spec
[26]: https://github.com/superradcompany/microsandbox
[27]: https://github.com/superradcompany/microsandbox/blob/main/LICENSE
[28]: https://github.com/superradcompany/microsandbox/blob/main/docs/security/isolation.mdx
[29]: https://github.com/superradcompany/microsandbox/blob/main/docs/networking/overview.mdx
[30]: https://github.com/superradcompany/microsandbox/blob/main/docs/networking/tls.mdx
[31]: https://github.com/superradcompany/microsandbox/blob/main/docs/security/secrets.mdx
[32]: https://github.com/superradcompany/microsandbox/blob/main/docs/sandboxes/volumes.mdx
[33]: https://github.com/banksean/sand
[34]: https://github.com/banksean/sand/blob/main/doc/ARCHITECTURE.md
[35]: https://github.com/banksean/sand/blob/main/doc/NETWORK_FILTERING.md
[36]: https://github.com/banksean/sand/blob/main/doc/GIT_REMOTES.md
[37]: https://github.com/banksean/sand/blob/main/doc/CONFIGURATION.md
[38]: https://github.com/banksean/sand/blob/main/doc/CLAUDE_CODE_HOWTO.md
[39]: https://github.com/banksean/sand/blob/main/LICENSE
[40]: https://github.com/superradcompany/microsandbox/blob/main/docs/how-to/agents/opencode.mdx
[41]: https://github.com/superradcompany/microsandbox/blob/main/docs/cloud/overview.mdx
[42]: https://github.com/superradcompany/microsandbox/blob/main/docs/enterprise/managed-configuration.mdx
