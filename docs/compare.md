# emu compared with other agent sandboxes

Checked on 2026-12-17. microsandbox and sand were added, and their sources read, on 2026-12-22. Other tools change, so
each claim about one cites that tool's own docs in a numbered source, with the date the source was read. emu's column
links to emu's own docs.

## The tools

- **Docker Sandboxes** (`sbx`): runs a coding agent in a microVM, locally or in Docker's cloud, from a CLI, a web
  console or an API [\[1\]][1].
- **sandbox-runtime** (`srt`): Anthropic's OS-level sandbox for any process. Its README calls it a "Beta Research
  Preview" [\[10\]][10]. The `anthropic-experimental/sandbox-runtime` repository now redirects to
  `anthropics/sandbox-runtime`.
- **yolobox**: runs an agent in a container with your project mounted and your home directory left out
  [\[12\]][12].
- **container-use**: Dagger's MCP server that gives each agent a container and a git branch. Its README says the
  project is archived and no longer maintained [\[17\]][17].
- **claude-code-devcontainer**: Trail of Bits' dev container for Claude Code. Its README says it is archived, will get
  no new features, and recommends [coop](https://github.com/trailofbits/coop) instead [\[21\]][21].
- **microsandbox** (`msb`): local microVMs for untrusted workloads, driven from a CLI or an SDK. Its README calls it
  "beta software" [\[26\]][26].
- **sand**: runs a coding agent in a local Linux container on Apple's `container` runtime, on a copy-on-write clone of
  your project [\[33\]][33].
- **Dev containers**: the Development Container Specification, as used by VS Code's Dev Containers extension
  [\[23\]][23] [\[25\]][25].

## At a glance

A cell that says "not documented" means the tool's own docs, as read on the date above, don't say.

| | emu | Docker Sandboxes | sandbox-runtime | yolobox | container-use | claude-code-devcontainer | Dev containers | microsandbox | sand |
|---|---|---|---|---|---|---|---|---|---|
| Isolation boundary | A Linux VM per session on macOS, with the session's container inside it; on a Linux host, a Docker container that shares the host's kernel; a macOS VM per session for Apple-platform repos ([Platform support](../README.md#platform-support), [Shared kernel](concepts.md#shared-kernel), [apple.md](apple.md)) | A microVM per sandbox, with its own filesystem [\[1\]][1] [\[2\]][2] | OS-level sandbox that works without requiring a container: `sandbox-exec` on macOS, bubblewrap on Linux, a dedicated user account with a Windows Filtering Platform fence on Windows [\[10\]][10] | A container (Docker, Podman or Apple container); for hostile code its README suggests rootless Podman or a VM [\[12\]][12] [\[13\]][13] | A container per environment, powered by Dagger [\[17\]][17] | A Docker dev container; the README calls a container "containment, not a strong security boundary" [\[21\]][21] | A container, through Docker or a Docker-compliant CLI [\[23\]][23] | A microVM per sandbox, with its own Linux kernel and a hardware hypervisor (KVM on Linux, Hypervisor.framework on macOS) [\[28\]][28] | A local Linux container on Apple Containerization, which the docs describe as hardware isolation via Apple silicon [\[33\]][33] [\[34\]][34] <!-- raven-hygiene: allow --> |
| Network egress control | All traffic through one proxy, to allowlisted hostnames only; each tool reaches its own vendor's hosts; `--net llm` drops GitHub and the package registries ([Egress](concepts.md#egress), [What the allowlist does not stop](concepts.md#what-the-allowlist-does-not-stop)) | Outbound connections denied unless a rule allows them; Locked Down, Balanced and Open presets; a host proxy enforces the policy [\[2\]][2] [\[3\]][3] | All network denied by default; allowed domains go through proxies on the host; optional, experimental TLS termination for request filtering [\[10\]][10] | The runtime's normal bridged network; `--no-network` turns networking off [\[14\]][14] | Not documented | Full outbound access by default; an optional iptables allowlist you apply inside the container, which the container's user can change [\[21\]][21] | Not documented | Default: the public internet only, with private ranges, loopback, cloud metadata and the host denied; custom policies can allow hostnames, and an HTTPS rule by hostname needs TLS inspection by default; `--no-net` turns networking off [\[29\]][29] [\[30\]][30] | Optional: `--allowed-domains-file` filters by DNS name in the kernel with eBPF, after `sand install-ebpf-support`; behaviour without it not documented [\[35\]][35] |
| How model credentials reach the agent | Keys come from `~/.config/emu/env`; on the container and VM routes a per-session key forwarder holds the key and the session sees a placeholder; a login made inside a session stays in that repo's HOME and talks to the provider directly ([No credentials](concepts.md#no-credentials), [Held provider keys](concepts.md#held-provider-keys), [Credentials](guides/credentials.md)) | A proxy outside the sandbox adds a saved API key to matching requests, so the agent uses the key without reading it; a Claude subscription signs in with `/login` in the sandbox [\[4\]][4] [\[5\]][5] | The optional `credentials` setting withholds environment variables or files, or masks them with a sentinel that the proxy swaps for the real value on egress [\[10\]][10] | Passes a short list of common API and token variables from the host automatically; `--no-env-passthrough` turns that off [\[14\]][14] | Model keys: not documented, since your agent calls it as an MCP server [\[17\]][17]; project secrets are references (1Password, environment, Vault, file) resolved into the container's environment [\[19\]][19] | `CLAUDE_CODE_OAUTH_TOKEN` is forwarded into the container, and tokens there are readable from inside it [\[21\]][21] | Model keys: not documented; the extension reuses your local Git credential helper and forwards a running SSH agent [\[24\]][24] | A secret binding puts a placeholder in the guest's environment; the host-side proxy swaps in the real value on requests to hosts you allow, which needs TLS inspection for that host [\[31\]][31] | Reads an `.env` file or named host variables, passing only the subset a command needs; the Claude Code how-to saves a `CLAUDE_CODE_OAUTH_TOKEN` in `.env` [\[37\]][37] [\[38\]][38] |
| How the agent gets the repo | A clone seeded from a git bundle of the checked-out branch; the repo is not mounted, and uncommitted changes are not copied ([Host files never exposed](concepts.md#host-files-never-exposed)) | Your current directory, mounted read-write by default; in clone mode a private clone, with the host repo mounted read-only [\[6\]][6] [\[7\]][7] | The command runs on your files in place, writing only to paths you allow, such as `.` [\[10\]][10] | Your project directory, mounted read-write at its real path; `--readonly-project` mounts it read-only and writes outputs to `/output`; `fork` gives the agent a copied folder [\[14\]][14] [\[16\]][16] | A fresh environment from your current branch, on its own git branch [\[18\]][18] | Your project directory, with `/workspace` as the working directory; `.git/config` and `.git/hooks` mounted read-only [\[21\]][21] | A folder mounted from your machine, or a repo cloned into an isolated container volume [\[23\]][23] | A host directory you bind-mount, writable or read-only, or copy in with `--copy-dir`; its agent guides mount the project writable [\[32\]][32] [\[40\]][40] | An APFS copy-on-write clone of your working directory, mounted at `/app`; host filesystem access is limited to the clone [\[34\]][34] [\[36\]][36] |
| How its work returns to your repo | `emu import` brings commits back as `refs/agent/...` branches and blocks risky paths and found secrets; `emu review` shows them; `emu land` merges one after you confirm with Touch ID or your password ([Getting work out](concepts.md#getting-work-out), [Landing](concepts.md#landing)) | Direct mount: changes appear in your checkout as the agent makes them. Clone mode: you fetch the branch, or the agent pushes it to a remote [\[7\]][7] | Writes land in your files directly; review step not documented [\[10\]][10] | Edits land in the mounted project; with `fork`, your Git remote is the sync point [\[16\]][16] | You inspect with `log`, `diff` or `checkout`, then `container-use merge` or `container-use apply` (staged changes) [\[18\]][18] | Edits land in the project directory; `devc cp` copies a path out of the container; review step not documented [\[21\]][21] | With a mounted folder, edits land in your folder; review step not documented [\[23\]][23] | Writes through a bind mount land in the host directory; from a copied project, its guide exports a patch; review step not documented [\[32\]][32] [\[40\]][40] | Pull-only: commit in the sandbox, then `git pull sand/<name> <branch>` from the host; the sandbox's `origin` push is disabled [\[33\]][33] [\[36\]][36] |
| Host platforms | macOS on Apple silicon (tested); Intel Macs untested; Linux runs the container route only, without `emu land` ([Platform support](../README.md#platform-support)) | macOS 14 or later on Apple silicon; Windows 11 on x86-64; Ubuntu 24.04 or later on x86-64 or Arm64; also cloud sandboxes [\[8\]][8] [\[9\]][9] | macOS and Linux; Windows in alpha [\[10\]][10] | macOS (Docker Desktop, OrbStack, Colima, Podman machine, Apple container) and Linux (Docker, Podman) [\[15\]][15] | Needs Docker and Git; Homebrew for macOS, an install script for all platforms [\[20\]][20] | A Docker runtime: Docker Desktop, OrbStack or Colima [\[21\]][21] | Windows, macOS and Linux with Docker, or a remote Docker host [\[23\]][23] | macOS on Apple silicon; Linux with KVM; Windows with WHP [\[26\]][26] | Apple silicon Mac, macOS 26 or later, Apple `container` CLI 1.7.1 [\[33\]][33] |
| Licence | GPL-3.0-or-later ([LICENSE](../LICENSE)) | Not stated on the pages read; `sbx login` signs in to Docker, and cloud sandboxes need a Docker Sandboxes plan [\[5\]][5] | Apache-2.0 [\[11\]][11] | MIT [\[12\]][12] | Apache-2.0 [\[17\]][17] | Apache-2.0 [\[22\]][22] | The specification: CC-BY-4.0 [\[25\]][25] | Apache-2.0 [\[26\]][26] [\[27\]][27] | Apache-2.0 [\[39\]][39] |

## Where another tool is the better fit

- **You work on Windows, or Linux is your main machine.** Docker Sandboxes installs on Windows 11, Ubuntu and Apple
  silicon macOS [\[8\]][8]. srt runs on macOS and Linux, with Windows in alpha [\[10\]][10]. Dev containers run wherever
  Docker does [\[23\]][23]. emu's platform table lists macOS and Linux only, and on Linux there is no `emu land` and
  no macOS VM route ([Platform support](../README.md#platform-support)).
- **You want a microVM on Linux or Windows.** microsandbox boots each sandbox as a microVM with its own kernel, on
  Linux with KVM and on Windows with WHP, as well as on Apple silicon [\[26\]][26] [\[28\]][28]. emu's Linux route is a
  container that shares the host's kernel, and it has no Windows route
  ([Platform support](../README.md#platform-support), [Shared kernel](concepts.md#shared-kernel)).
- **You want to run sandboxes from your own code.** microsandbox has SDKs for TypeScript, Rust, Python, Go and Ruby,
  starts a microVM as a child process, and can fork or snapshot a running sandbox [\[26\]][26]. emu is a command-line
  tool for agent sessions ([README](../README.md#everyday-use)).
- **You want the agent to start from your uncommitted work.** sand clones your working directory, so the agent starts
  from the files as they are now [\[36\]][36]. microsandbox can mount your project directory itself [\[40\]][40]. emu
  seeds the clone from the checked-out branch's committed work only
  ([Host files never exposed](concepts.md#host-files-never-exposed)).
- **You want an OS-level sandbox around one command, without a VM or a container.** srt wraps any command or local MCP
  server with the operating system's own sandbox [\[10\]][10]. emu itself uses srt to confine a lead agent that hands
  work to emu sessions ([Delegating from a lead agent](guides/delegating-from-a-host-agent.md)).
- **You want to see the agent's edits in your editor as it makes them.** Docker Sandboxes shares your directory by
  default, so you and the agent work on the same files [\[6\]][6], and microsandbox's agent guides mount your project
  writable [\[40\]][40]. The Dev Containers extension runs your editor's extensions inside the container [\[23\]][23];
  claude-code-devcontainer's README warns that this path lets code in the container run commands on your host
  [\[21\]][21]. In emu the agent works on a clone, and you see its work only after `emu import`
  ([Getting work out](concepts.md#getting-work-out)).
- **An organization sets the rules for its developers' sandboxes.** Docker Sandboxes lets administrators apply
  organization policies for network access, filesystem access and MCP tools to licensed members' local sandboxes
  [\[2\]][2] [\[3\]][3]. microsandbox documents a protected `managed.json` that overrides users' own settings on employee
  devices [\[42\]][42]. emu's allowlist additions live in your own `~/.config/emu/policy.toml`
  ([Egress](concepts.md#egress)).
- **You want the agent to keep working while your computer is off.** Docker Sandboxes also runs cloud sandboxes on
  Docker-managed infrastructure [\[9\]][9], and Microsandbox Cloud runs sandboxes on infrastructure its makers manage
  [\[41\]][41]. emu sessions run on your own machine ([How it works](../README.md#how-it-works)).
- **You use an agent emu doesn't run.** yolobox has shortcuts for Claude Code, Codex, Kimi Code, Gemini, Antigravity,
  OpenCode, Copilot and Pi [\[12\]][12], and Docker Sandboxes lets you package your own agent [\[1\]][1]. sand wires up
  OpenCode [\[33\]][33], and microsandbox has a guide for running it [\[40\]][40]. emu runs Claude Code, Codex, Gemini
  CLI, omp or a plain shell ([README](../README.md#everyday-use)).
- **You want filtering inside HTTPS requests, not just by hostname.** srt documents an experimental TLS-terminating mode
  that can filter the decrypted requests [\[10\]][10]. microsandbox's TLS inspection enables URL policy checks and
  request logging [\[30\]][30]. emu's proxy allows CONNECT to port 443 for allowlisted hostnames
  and filters by hostname ([Egress](concepts.md#egress),
  [What the allowlist does not stop](concepts.md#what-the-allowlist-does-not-stop)).

## Where emu is narrower

These limits come from emu's own docs.

- **Pre-1.0.** Expect breaking changes between releases ([README](../README.md)).
- **Apple silicon macOS is the tested platform.** Intel Macs are untested, and the release tarball is built for
  Apple silicon only ([Platform support](../README.md#platform-support),
  [install.md](install.md#from-the-release-tarball)).
- **Linux gets a subset.** A Linux host has the container route only: no `emu land`, no macOS VM route and no
  `emu schedule`. Its sessions share the host's kernel ([Platform support](../README.md#platform-support),
  [Shared kernel](concepts.md#shared-kernel)).
- **GPL-3.0-or-later.** sandbox-runtime, container-use, claude-code-devcontainer, microsandbox and sand use
  Apache-2.0, and yolobox uses MIT ([LICENSE](../LICENSE)).
- **The allowlist filters by hostname.** It limits where traffic goes, not which account receives it. An agent handed a
  token by a prompt injection can push to github.com on `--net dev`, or send data to its own vendor's hosts under
  another account ([What the allowlist does not stop](concepts.md#what-the-allowlist-does-not-stop)).
- **It needs a git repo and committed work.** The agent gets committed work only: uncommitted changes are not cloned,
  and submodule contents don't arrive ([Host files never exposed](concepts.md#host-files-never-exposed),
  [Submodules and Git LFS](concepts.md#submodules-and-git-lfs)).
- **It needs a model key or login.** A session has no browser to finish a login, so you set a key or token up first
  ([Credentials](guides/credentials.md)).
- **Some protections are not yet checked live.** The key forwarder's verification with real keys is pending
  ([Held provider keys](concepts.md#held-provider-keys)).
- **It doesn't set your vendor's retention or training settings**
  ([Vendor data retention](concepts.md#vendor-data-retention)).

## How this page was checked

The page was checked on 2026-12-17; the microsandbox and sand claims, sources 26 to 42, were read on 2026-12-22.
Every claim about another tool comes from that tool's own README or docs, listed below; none comes from third-party
articles. Claims about emu come from emu's own docs. If something here is out of date, an
[issue or pull request](https://github.com/jpease/emu/issues) is welcome.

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
