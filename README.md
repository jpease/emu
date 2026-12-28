[![Linux CI](https://github.com/jpease/emu/actions/workflows/linux.yml/badge.svg)](https://github.com/jpease/emu/actions/workflows/linux.yml) [![macOS CI](https://github.com/jpease/emu/actions/workflows/macos.yml/badge.svg)](https://github.com/jpease/emu/actions/workflows/macos.yml) [![Release](https://img.shields.io/github/v/release/jpease/emu)](https://github.com/jpease/emu/releases/latest) [![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)

# emu

emu runs Claude Code, Codex, Gemini CLI or omp against a clone of your git repo, in a VM on macOS or a container on
Linux. The agent gets no SSH keys or Keychain, and it can reach only hostnames on an allowlist. Its commits come back
under `refs/agent/`. Your own branches change when you land one.

emu is pre-1.0, so expect breaking changes between releases. [CHANGELOG.md](CHANGELOG.md) lists them with their upgrade
steps.

## Requirements

- A Mac with Apple silicon. Linux hosts run a subset, and Intel Macs are untested ([Platform support](#platform-support)).
- 8 GB of memory and 25 GB of free disk. A session gets 6 GiB by default, 2 GiB on an 8 GB Mac
  ([what the host needs](docs/reference/linux-vm-route.md#what-the-host-needs)).
- A git repo. The agent gets committed work, and with `--uncommitted` your changes to tracked files.
- A model key or login ([Credentials](docs/guides/credentials.md)).

The release tarball needs nothing else on macOS. A Linux host also needs Docker. Building from source needs Go and
`just`, and Xcode on macOS ([full requirements](docs/install.md#requirements)).

## Quickstart

These steps are for macOS. [Installing on Linux](docs/install.md#installing-on-linux) has the Linux ones.

### 1. Install

Download the [latest release](https://github.com/jpease/emu/releases/latest), unpack it, and run this in the unpacked
directory:

```sh
./emu install
```

From a clone, run `just install` instead. Either way the binaries go to `~/.local/bin`, so put that on your `PATH`. If
macOS blocks a binary that your browser downloaded, run `xattr -dr com.apple.quarantine .` in the unpacked directory.

### 2. Set up the machine

```sh
emu doctor                                # lists what is missing and the command that fixes it
emu vm golden linux                       # the Linux VM image that sessions clone, in ~/.local/share/emu/vm
emu build refresh                         # the session image and helper images
```

An Apple-platform Swift repo runs in a macOS VM, which needs its own [setup](docs/apple.md#setup).

### 3. Add a key

For Claude Code with a subscription:

```sh
mkdir -p ~/.config/emu && touch ~/.config/emu/env && chmod 600 ~/.config/emu/env
claude setup-token                        # prints a token
```

Add the token to `~/.config/emu/env` as `CLAUDE_CODE_OAUTH_TOKEN=<token>`. [Credentials](docs/guides/credentials.md)
covers API keys and the other agents.

### 4. Run a session and land its work

```sh
cd ~/path/to/repo
emu run claude                            # the agent works on a clone
```

When the session ends, emu asks `Review and land now?`. A yes imports the agent's commits, prints their diff and opens
a window where you confirm the merge with Touch ID or your password. `emu land --import` does the same later. The steps
are also separate commands:

```sh
emu import                                # its commits come back as branches under refs/agent/
emu review                                # list those branches
emu review --branch NAME                  # one branch's commits and diff
emu land --branch NAME                    # merge it, after you confirm with Touch ID or your password
```

`emu run` never falls back to running the agent on your own account.

## Everyday use

```sh
emu run codex ~/path/to/repo              # claude | codex | gemini | omp | shell; the repo defaults to the current one
emu run --yolo --net llm codex            # skip prompts (the sandbox is the boundary); model API hosts only
emu verify                                # run the repo's verify command on HEAD (--branch NAME, --task NAME)
```

Checks that run inside a session only give the agent feedback. The checks that
[`emu import` runs](docs/reference/verify.md) are the gate.

See also [Iterating on a repo](docs/guides/iterating-on-a-repo.md) and
[Delegating from a lead agent](docs/guides/delegating-from-a-host-agent.md).

## What it stops, and what it doesn't

Stops:

- The agent sees a clone of the repo. It does not get your other files, SSH keys, Keychain or environment
  ([Host files never exposed](docs/security.md#host-files-never-exposed),
  [No credentials](docs/security.md#no-credentials)).
- Provider API keys stay in a key forwarder outside the session.
- Outbound traffic goes through one proxy to allowlisted hostnames, and each agent reaches only its own vendor's hosts
  ([Egress](docs/security.md#egress)).
- CPU, memory, processes, run time and free disk space are capped.
- Your branches stay as they are until you land one, and landing needs your confirmation
  ([Getting work out](docs/security.md#getting-work-out)).

Doesn't stop:

- The allowlist filters by hostname. An agent that a prompt injection hands a token can send data to its own vendor's
  hosts under an attacker's account. On `--net dev` GitHub and the package registries are read-only, but the names an
  agent asks for can carry data out. `--net llm` removes both. The policy key `llm_registry` gives a repo's `llm`
  sessions the registries back.
- Bad code. Imported work is untrusted, so review it before you land it.
- Your model vendor's retention and training settings. emu sets and checks none of them.
- On a Linux host, a session shares the host's kernel with everything else on it. On macOS each session has its own VM.

[The security model](docs/security.md) has the full list of limits. If you think a session was compromised, start with
[incident response](docs/incident-response.md).

<p align="center">
  <img src="./emu.jpg" alt="emu mascot" width="25%">
</p>

## How it works

```mermaid
flowchart LR
  repo[Your repo] -->|emu run: committed work| clone[Clone and agent<br/>in a VM or container]
  clone -->|emu import| refs[refs/agent/ branches]
  refs -->|emu land, you confirm| repo
  clone -->|all outbound traffic| proxy[Proxy] --> hosts[Allowlisted hosts]
```

1. The first `emu run` in a repo clones it into a workspace. Later runs resume that workspace.
2. `emu import` brings the agent's commits back as branches. Nothing is checked out or merged.
3. `emu review` shows the branches, their diffs and any warnings.
4. `emu land` merges one after you confirm it in a window.
5. emu never pushes on its own. You push, or `emu land --push` pushes one confirmed commit to a branch emu names, for a
   pull request.

The [glossary](docs/glossary.md) defines terms such as route, workspace and golden.

## Platform support

A route is how a session runs: a Linux VM per session (macOS), a Docker container (Linux host), or a macOS VM
(Apple-platform repos). Rust, Go, TypeScript, Elixir and Python repos build on the Linux route. Apple-platform Swift
repos can't build on Linux, so they use a macOS VM ([apple.md](docs/apple.md)).

| Platform | Status | What works |
|---|---|---|
| macOS, Apple silicon | Tested. | Everything: both VM routes, `emu land`, `just install`, `emu schedule`. No Docker needed. |
| macOS, Intel | Untested. | Should work the same, but nobody has checked. |
| Linux | Container route only. | `emu run`, import, review and verify, in Docker containers. Install from a release tarball (x86-64 or arm64) or build with `just go-bins` ([Installing on Linux](docs/install.md#installing-on-linux)). Not available: `emu land` (it needs the macOS confirmation window), the macOS VM route, `emu schedule` and `just install`. CI builds and tests on Linux. |

## Documentation

[docs/README.md](docs/README.md) lists every page by what you want to do.

- [Install](docs/install.md): requirements, upgrading, uninstalling, troubleshooting.
- [Security model](docs/security.md): what each control does, and the limits.
- [Command reference](docs/reference/README.md): every command and flag.
- [Comparison](docs/compare.md) with other agent sandboxes, including when another tool is the better fit.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

emu is licensed under the GNU General Public License, version 3 or later (GPL-3.0-or-later). See [LICENSE](LICENSE).
