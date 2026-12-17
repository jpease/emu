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
login ([Credentials](#credentials)). Rust, Go, TypeScript, Elixir and Python repos build in the container.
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
fixes it. The images come from `ghcr.io/jpease` or are built locally; run `emu build refresh` again after any update
that changes `image/`, because sessions refuse an older image ([docs/install.md](docs/install.md#images)).

### Credentials

A session with no key or login stops at the tool's login prompt, and the sandbox has no browser to finish one. Put a
key or token in the env file emu reads at every session start: `~/.config/emu/env`, mode 600, one `NAME=VALUE` per line.
The example below is for Claude Code. Codex, Gemini and omp take their own keys
([docs/reference.md](docs/reference.md#logging-in)).

```sh
mkdir -p ~/.config/emu && touch ~/.config/emu/env && chmod 600 ~/.config/emu/env
claude setup-token                        # on the Mac, once: prints a one-year subscription token
```

Add the token to the file as `CLAUDE_CODE_OAUTH_TOKEN=<token>`. An API key works the same way
(`ANTHROPIC_API_KEY=<key>`); use a key with a spend limit. Every Claude session of every repo then starts signed in.

To encrypt the file, run `emu secrets encrypt` once (it needs the `dotenvx` binary). After that, add a key with
`pbpaste | emu secrets set ANTHROPIC_API_KEY`. `emu secrets set` refuses a plaintext file, so it can't create the first
one.

`emu doctor` reports a missing env file but doesn't fail on it. `emu run` prints a `note:` line when the tool has no key
in the file and no shared login (`emu login add`). A login made inside a repo's own HOME doesn't count, so the note can
appear for a repo you already signed in to.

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

### Iterating on a repo

A repo's workspace is a clone that persists. A second `emu run` on the same repo resumes it: the agent keeps the clone,
its commits and its HOME, and nothing is seeded again. Three things to know:

- Commits you made on the host since the seed are not in the workspace. `emu sync [repo]` fetches the host's
  checked-out branch into `refs/host/` in the workspace without changing the workspace's branch. It is refused while a
  session is live.
- Uncommitted host changes are never cloned, on the first run or after `--fresh`. Commit them first.
- `emu run --fresh` throws the workspace away and clones it again, after asking. It is refused while a session is live
  or while the workspace holds commits that `emu import` hasn't brought back. `--force` discards those too.

When the host's HEAD has moved since the workspace was seeded or last synced, `emu run` prints a `note:` line naming both
commits and the two commands above. The check reads only the host repo. It stays silent when emu has no record of the
workspace, after `--branch`, and when HEAD went back to a commit the workspace already has. It doesn't cover
uncommitted changes.

`--branch NAME` applies only to the first run or to `--fresh`. On an existing workspace emu ignores it and says so.

A typical loop: `emu run`, `emu import`, `emu review`, `emu land --branch NAME`, then `emu sync` (or `emu run --fresh`)
before the next run.

### Delegating from a host agent

You can let Claude Code, Codex or omp on your Mac hand work to emu sessions without giving it a shell. The tool runs
under `srt`'s sandbox, and emu's task tools are the only way it changes anything. You keep the confirmation and the push
([docs/concepts.md](docs/concepts.md#host-agents) says what this does and doesn't stop).

```sh
npm install -g @anthropic-ai/sandbox-runtime    # once: srt
emu doctor --task ~/src/app                     # can the repo's tasks start, and what can they reach (policy: tool, task_net, verify)
emu host setup claude ~/src/app                 # write the lock-down profile and the agent's guide (claude | codex | omp)
emu host check ~/src/app                        # does the profile match, does anything run unconfined
emu host run claude ~/src/app                   # start the control surface and claude under srt
emu task status fix-login ~/src/app             # from your terminal: where a task stands (--json for the shape)
emu task result fix-login ~/src/app             # its branches, review flags and handoff note (the agent's words, untrusted)
emu review --task fix-login --branch fix-login ~/src/app   # read the diff yourself
emu land --task fix-login --branch fix-login ~/src/app      # confirm in emu's window
git -C ~/src/app push                           # pushing is yours (or emu land --push, behind the same window)
```

`emu host setup` prints a one-time login command for codex and omp. The agent calls `task_start`, `task_result`,
`task_send` and `task_land_request`. Only a tool started with `emu host run` is confined; one you start any other way
is not.

Without an agent, the same verbs work from your terminal: `emu task start fix-login --prompt "Fix the login redirect"
~/src/app`, then `emu task send fix-login --text "Use postgres" ~/src/app` to answer a question it left. A task starts
from committed work, runs on `--net llm` unless the repo's `task_net` is `dev`, and is imported by the same checks as
`emu import`. [Running tasks for a repo](docs/reference.md#running-tasks-for-a-repo) lists the policy a repo needs
before its first task.

## Platform support

A route is how a session runs: a Linux VM per session (macOS), a Docker container (Linux host), or a macOS VM (Apple-platform repos).

| Platform | Status | What works |
|---|---|---|
| macOS, Apple silicon | Tested. | Everything: the Linux route (a Linux VM per session), the macOS VM route, `emu land`, `just install`, `emu schedule`. No Docker needed. |
| macOS, Intel | Untested. | Should work the same, but nobody has checked. |
| Linux | Container route only. | `emu run`, import, review and verify, with the Linux route in Docker containers. Not available: `emu land` (it needs the macOS confirmation window), the macOS VM route, `emu schedule` and `just install`. CI builds and tests on Linux. |

## Documentation

- [docs/concepts.md](docs/concepts.md): the threat model, what each control does, and the limits.
- [docs/incident-response.md](docs/incident-response.md): what to do if you suspect a session was compromised.
- [docs/reference.md](docs/reference.md): every command and flag, environment, workspaces, build output and caches,
  logging in, the policy file, the allowlist, `emu review`, upgrading, updating pins.
- [docs/install.md](docs/install.md): requirements, upgrading, uninstalling, troubleshooting.
- [docs/apple.md](docs/apple.md): the Apple-platform route (macOS, iOS and watchOS Swift).
- [docs/glossary.md](docs/glossary.md): what route, golden, workspace, slug, `--net dev` and the other terms mean.
- [docs/linux-vm-load.md](docs/linux-vm-load.md): what Linux VM sessions take from the host, and how to size `mem`,
  `docker_mem` and `linux_vm_mem`.
- [DECISIONS.md](DECISIONS.md): design decisions and their reasons.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

emu is licensed under the GNU General Public License, version 3 or later (GPL-3.0-or-later); see [LICENSE](LICENSE).

