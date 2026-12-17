[![Linux CI](https://github.com/jpease/emu/actions/workflows/linux.yml/badge.svg)](https://github.com/jpease/emu/actions/workflows/linux.yml) [![macOS CI](https://github.com/jpease/emu/actions/workflows/macos.yml/badge.svg)](https://github.com/jpease/emu/actions/workflows/macos.yml) [![Release](https://img.shields.io/github/v/release/jpease/emu)](https://github.com/jpease/emu/releases/latest) [![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)

# emu

> Enclosing Mechanism for Untrusted agents.

emu runs an AI coding agent (Claude Code, Codex, Gemini CLI or omp) on a private copy of your repo inside a locked-down
container or VM, and nothing it writes reaches your repo until you import, review and land it yourself.

Run on your own account instead, an agent can go wrong in three ways. emu answers each with a control:

- **It has your files in reach.** Your SSH keys, Keychain and environment are within its reach. An emu session
  works on a clone of the repo and gets none of them, and provider API keys stay in a key forwarder outside the
  session ([Host files never exposed](docs/concepts.md#host-files-never-exposed),
  [No credentials](docs/concepts.md#no-credentials)).
- **A prompt-injected agent can send data out.** In emu all outbound traffic goes through one proxy
  to allowlisted hostnames, and each tool reaches only its own vendor's hosts ([Egress](docs/concepts.md#egress)). The
  filter is by hostname, so it narrows where data can go without closing every path; the limits are listed below.
- **Its work can reach your repo unreviewed.** In emu nothing does until you import it as branches, review it and land
  one, and landing needs your confirmation ([Getting work out](docs/concepts.md#getting-work-out)).

**Who it's for.** You use one of those agents on your own git repo from a Mac with Apple silicon, the tested platform,
and want to review the agent's work before it reaches your repo. emu works from committed work and needs a model key or
login ([Credentials](docs/guides/credentials.md)). Rust, Go, TypeScript, Elixir and Python repos build in the container.
Apple-platform Swift repos can't build in a Linux container, so they run in a per-session macOS VM instead
([docs/apple.md](docs/apple.md)). `emu run` never falls back to your own account.

**Who it's not for.** Linux hosts get the container route only, with no `emu land` and no macOS VM route, and Intel
Macs are untested ([Platform support](#platform-support)). emu doesn't make imported work trustworthy: it is untrusted
code, so you review it before you land it.

**Status.** emu is pre-1.0, so expect breaking changes between releases; [CHANGELOG.md](CHANGELOG.md) lists them with
their upgrade steps.

**Install.** Unpack the [latest release](https://github.com/jpease/emu/releases/latest) and run `./emu install`, or run
`just install` from a clone ([Installing](#installing), [Requirements](#requirements)).

<!-- terminal capture of one run, import, review and land cycle: #174 -->

<p align="center">
  <img src="./emu.jpg" alt="emu mascot" width="25%">
</p>

## How it works

1. `emu run claude` starts a session: a locked-down container (a Linux VM on macOS) with a fresh clone of your repo.
   The agent works there.
2. When the agent is done, `emu import` brings its commits back to your repo as branches. Nothing is merged.
3. `emu review` shows you those branches, their diffs and any warnings.
4. `emu land` merges one after you confirm it in a window with Touch ID or your password.
5. emu never pushes on its own. Pushing is yours, or `emu land --push` pushes one confirmed commit to a branch emu
   names, for a pull request.

Imported work is untrusted code, so review it before you land it.

Terms such as route, workspace and `--net dev` are defined in the [glossary](docs/glossary.md).

## What it stops, and what it doesn't

Stops:

- The agent sees a clone of the repo, not your other files, SSH keys, Keychain or environment.
- Outbound traffic goes through emu's proxy to allowlisted hostnames, and a session reaches only its own tool's vendor
  hosts.
- CPU, memory, processes, run time and free disk space are capped.
- Nothing reaches your repo until you import, review and land it, and landing needs your confirmation.

Doesn't stop:

- The allowlist filters by hostname. An agent that a prompt injection hands a token can push to github.com (on `--net
  dev`) or send data to its own vendor's hosts under an attacker's account. `--net llm` removes GitHub and the registries.
- Your model vendor's retention and training settings. emu sets and checks none of them.
- On a Linux host, a session shares the host's kernel with everything else on it. On macOS each session has its own VM.

[docs/concepts.md](docs/concepts.md) is the full threat model and its limits. If you think a session was compromised,
[docs/incident-response.md](docs/incident-response.md) says what to do first.

## Installing

On a Mac with Apple silicon, download the tarball from the [latest release](https://github.com/jpease/emu/releases/latest),
unpack it and run `./emu install` in the unpacked directory. It copies the binaries into `~/.local/bin` and loads
`com.emu.reap`, a LaunchAgent that ends sessions at their deadline. `./emu install --dry-run` shows the plan and changes
nothing. The tarball is ad hoc signed, not notarized, and there is no Homebrew formula yet.

Or clone the repo and run `just install`, which builds from source and then does the same. Put `~/.local/bin` on your
`PATH`; `just install` warns if it isn't.

### Requirements

- **macOS** for the VM routes. Linux hosts run the container route only and need **Docker** with buildx and compose.
- **[Go](https://go.dev/dl/) 1.27 or newer** and **[`just`](https://github.com/casey/just)**, to build from source.
- **[Xcode](https://developer.apple.com/xcode/) with Swift 6**, even if you only use containers: `just install` builds
  the VM tool and the `emu land` window with Swift. Expect a download of several GB and a few minutes for the first
  build.
- `sudo`, once, for `emu vm install`; [`srt`](https://www.npmjs.com/package/@anthropic-ai/sandbox-runtime) 0.0.79 or
  newer, only for `emu host`.

[docs/install.md](docs/install.md) has the full list, what two clones share, upgrading, uninstalling and
troubleshooting.

## Quickstart

```sh
just install                              # from source; from a tarball, ./emu install instead (macOS)
emu doctor                                # what each route needs on this machine, and the fix for each gap
sudo emu vm install                       # once (macOS): the VMs' network filter
emu vm golden linux                       # macOS: the Linux VM image that sessions clone, with the session image in it
emu build refresh                         # Linux host: get the container image and the helper images
```

`just install` builds the binaries, then runs `emu install`, which copies them into `~/.local/bin` and loads the
reaper. On a new machine run `emu doctor` first. For each route it lists what is missing (on macOS emu-vm,
vm-pf and the Linux VM image; on Linux Docker with buildx and compose and the image; Xcode, srt) and the command that
fixes it. Where the images come from, and when to refresh them, is in [docs/install.md](docs/install.md#images).

Your first session needs a model key or login; [Credentials](docs/guides/credentials.md) sets one up.

### Everyday use

```sh
emu run claude                            # in a repo: claude | codex | gemini | omp | shell
emu run claude ~/path/to/repo             # or name the repo
emu run --yolo --net llm codex            # skip prompts (the sandbox is the boundary); model API hosts only
emu import                                # bring commits back (also takes a repo path and --accept-risky)
emu review                                # list imported branches; emu review --branch NAME shows its commits and diff
emu land --branch NAME                    # merge that branch's tip (hooks off) after you confirm it in emu's window
emu verify                                # run the repo's verify command now on HEAD (--branch NAME, --task NAME)
```

The repo defaults to the git repository containing the current directory.

Checks inside a session (`commit_hook`, the import pre-check and `emu-verify`) only give the agent feedback. The checks
that `emu import` runs are the gate.

If a repo's base commit already fails tests, set `verify_report = "junit:build/junit.xml"` next to `verify`. `emu import`
then compares failures against the base and flags only a branch with a new failure or a failing test that disappeared.
Without a usable report on both runs, a failing branch stays flagged.

To resume a repo's workspace between runs, see [Iterating on a repo](docs/guides/iterating-on-a-repo.md). To let a host
agent hand work to emu sessions, see [Delegating from a host agent](docs/guides/delegating-from-a-host-agent.md).

## Platform support

A route is how a session runs: a Linux VM per session (macOS), a Docker container (Linux host), or a macOS VM (Apple-platform repos).

| Platform | Status | What works |
|---|---|---|
| macOS, Apple silicon | Tested. | Everything: the Linux route (a Linux VM per session), the macOS VM route, `emu land`, `just install`, `emu schedule`. No Docker needed. |
| macOS, Intel | Untested. | Should work the same, but nobody has checked. |
| Linux | Container route only. | `emu run`, import, review and verify, with the Linux route in Docker containers. Not available: `emu land` (it needs the macOS confirmation window), the macOS VM route, `emu schedule` and `just install`. CI builds and tests on Linux. |

## Documentation

[docs/README.md](docs/README.md) lists every page by what you want to do.

- [docs/install.md](docs/install.md): requirements, upgrading, uninstalling, troubleshooting.
- [docs/concepts.md](docs/concepts.md): the threat model, what each control does, and the limits.
- [docs/reference.md](docs/reference.md): every command and flag, and the operations behind them.
- [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CHANGELOG.md](CHANGELOG.md).

## License

emu is licensed under the GNU General Public License, version 3 or later (GPL-3.0-or-later); see [LICENSE](LICENSE).

