[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)

# emu

> Enclosing Mechanism for Untrusted agents.

<p align="center">
  <img src="./emu.jpg" alt="emu mascot" width="66%">
</p>

emu lets you run an AI coding agent (Claude Code, Codex, Gemini CLI or omp) without giving it your machine. The agent
works on a private copy of your repo inside a locked-down container. It can reach the model provider's API and nothing
else you haven't allowed, and its CPU and memory are capped. Nothing it writes reaches your real repo until you import,
review and land it yourself.

Rust, Go, TypeScript, Elixir and Python repos build in the container. Apple-platform Swift repos can't build in a Linux
container, so they run in a per-session macOS VM instead ([docs/apple.md](docs/apple.md)). `emu run` never falls back to
your own account.

**Install:** on a Mac with Apple silicon, download the tarball from the
[latest release](https://github.com/jpease/emu/releases/latest), unpack it and run `./emu install`. Or clone the repo and
run `just install`, which builds from source. There is no Homebrew formula yet, and the tarball is ad hoc signed, not
notarized. See [Installing](#installing) and [Requirements](#requirements).

## How it works

1. `emu run claude` starts a session: a container with a fresh clone of your repo. The agent works there.
2. When the agent is done, `emu import` brings its commits back to your repo as branches. Nothing is merged.
3. `emu review` shows you those branches, their diffs and any warnings.
4. `emu land` merges one after you confirm it in a window with Touch ID or your password.
5. emu never pushes on its own. Pushing is yours, or `emu land --push` pushes one confirmed commit to a branch emu
   names, for a pull request.

Imported work is untrusted code, so review it before you land it.

## Platform support

| Platform | Status | What works |
|---|---|---|
| macOS, Apple silicon | Tested. | Everything: the Linux route (a Linux VM per session), the macOS VM route, `emu land`, `just install`, `emu schedule`. No Docker needed. |
| macOS, Intel | Untested. | Should work the same, but nobody has checked. |
| Linux | Container route only. | `emu run`, import, review and verify, with the Linux route in Docker containers. Not available: `emu land` (it needs the macOS confirmation window), the macOS VM route, `emu schedule` and `just install`. CI builds and tests on Linux. |

### Upgrading from an emu with the container route on macOS

On macOS this emu runs every non-Apple session in a Linux VM and no longer uses Docker (DECISIONS D-512). It doesn't
migrate or import workspaces kept in Docker volumes. **Before upgrading, bring your work back with the earlier emu**:
run `emu import` (or `emu import --all`) in every repo with a container session, and land or push what you need.
Then upgrade and:

1. Delete any `linux_route = ...` line from `~/.config/emu/policy.toml`; this emu refuses the key.
2. Run `sudo emu vm install` (once) and `emu vm golden linux`, then `emu build refresh` if you use image extensions.
3. Run `emu doctor`. It names any Docker volumes the earlier emu left, with the `docker volume rm` command that
   removes them once their work is back.

## Requirements

- **macOS** for `just install` and the VM routes. Linux works for the container route only. emu is developed on
  current macOS and uses `launchd`, `pf` and Virtualization.framework. macOS needs no Docker: sessions, the proxy and
  `emu build` all run in Linux VMs.
- **Docker** with buildx and compose, on a Linux host only, for the container route.
- **[Go](https://go.dev/dl/) 1.27 or newer** to build emu (`brew install go`).
- **[`just`](https://github.com/casey/just)** for the build recipes (`brew install just`).
- **[Xcode](https://developer.apple.com/xcode/) with Swift 6**, even if you only use containers. `just install` builds
  the VM tool and the `emu land` window with Swift. Expect a download of several GB and a few minutes for the first
  build. The container image is another multi-GB download (rough figures, not measured). `just install` first checks
  for missing tools and names them.
- **[`srt`](https://www.npmjs.com/package/@anthropic-ai/sandbox-runtime)** (`npm install -g
  @anthropic-ai/sandbox-runtime`, version 0.0.79 or newer), only for `emu host`, where a host agent's tool runs under
  it.
- **`sudo`**, only for `emu vm install` and `emu vm uninstall`, which set up the VM routes' network filter.
- Optional, for `just check`: `golangci-lint` and `shellcheck`.

## Installing

Clone the repo and run `just install`. It builds the binaries and copies them into `~/.local/bin`, so the clone can live
anywhere. Put `~/.local/bin` on your `PATH`; `just install` warns if it isn't.

Two things are shared by the whole machine, so two clones of emu share them:

- `just install` replaces the `com.emu.reap` LaunchAgent, whichever clone installed the old one.
- `emu build refresh` works on the shared image cache (macOS) or Docker daemon (Linux). It can replace an image another
  install still uses, which that install then rebuilds on its next session.

From a release tarball (macOS, Apple silicon), unpack it and run `./emu install` in the unpacked directory. It does what
`just install` does after building: it copies the binaries into `~/.local/bin` and loads the reaper LaunchAgent.
`./emu install --dry-run` shows the plan and changes nothing.

On macOS the VM routes need `sudo emu vm install` once, and the Linux route a Linux golden (`emu vm golden linux`).

## Quickstart

```sh
just install                              # once, and again after every rebuild or upgrade (macOS)
emu doctor                                # what each route needs on this machine, and the fix for each gap
sudo emu vm install                       # once (macOS): the VMs' network filter
emu vm golden linux                       # macOS: the Linux golden, with the session image in it
emu build refresh                         # Linux host: get the container image and the helper images
```

`just install` builds the binaries, then runs `emu install`, which copies them into `~/.local/bin` and loads the
reaper LaunchAgent. On a new machine run `emu doctor` first. For each route it lists what is missing (on macOS emu-vm,
vm-pf and the Linux golden; on Linux Docker with buildx and compose and the image; Xcode, srt) and the command that
fixes it.

The session image (`emu:latest`) and the helper images (`emu-keyproxy`, `emu-mcpgw`, `emu-goproxy`) come from
`ghcr.io/jpease` when `image.pin` has an image for this build's sources. On macOS `emu vm golden linux` pulls them
into emu's image cache itself; `emu build` builds anything else (`--local`, changed sources, image extensions) in a
throwaway Linux VM, after which `emu vm golden linux` loads the new images. On Linux `emu build refresh` pulls them
into Docker, or builds them there. Run `emu build refresh` again after any update that changes `image/`: sessions
refuse an older image. `emu build all`, `emu build base` and `emu build NAME` cover the other cases.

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

## Upgrading

```sh
git pull && just install && emu doctor
emu build refresh
```

`just install` replaces the binaries in `~/.local/bin` and reloads the reaper, which runs the installed copy, not the
one in your clone. `emu doctor` reports `binary of com.emu.reap` as MISSING when that copy differs from the `emu` that is
asking; `just install` fixes it. `emu build refresh` brings the container image up to date, because sessions refuse an
image built from other assets than the binary's.

After some upgrades you also need to run `sudo emu vm install`, `emu vm golden provision` or `emu host setup` again.
[docs/reference.md](docs/reference.md#upgrading) lists which, and how to recover a VM session that was killed before it
exported. `emu vm doctor` and `emu host check` tell you when they apply.

## Uninstalling

These steps return the machine to its state before `just install`. Do them in order: the first ones need the `emu`
binary, and the work in workspaces is deleted for good.

1. Bring back what you want to keep, then delete the workspaces and shared logins:

   ```sh
   emu ls                                    # workspaces on both routes, and work emu import hasn't brought back
   emu import REPO && emu rm REPO            # per repo; emu rm refuses a workspace with unimported work unless --force
   emu schedule ls                           # scheduled runs are LaunchAgents named com.emu.schedule.NAME
   emu schedule rm NAME                      # per schedule
   emu login rm codex; emu login rm omp     # revoke the shared logins at the provider and delete them
   emu mcp logout NAME                       # per MCP server you logged in to
   emu down                                  # stop the egress proxy and remove its container and networks
   ```

2. If you set up the VM routes, run `sudo emu vm uninstall`. It removes `/etc/sudoers.d/emu-vm` and
   `/usr/local/libexec/emu-vm/vm-pf`, and is refused while an emu VM is running. Then delete the directory that `vm_dir`
   names in `~/.config/emu/policy.toml`. It holds `base.bundle`, the goldens, the Linux build bundle and any trial.
   `emu vm golden rm` never deletes the newest golden, so remove the directory itself.

3. Remove the LaunchAgent and the seven binaries (`emu`, `emu-vm`, `emu-confirm`, `emu-taskctl` and the three
   `emu-precheck-*`), and the `emu-keyproxy` and `emu-mcpgw` an older emu installed:

   ```sh
   just uninstall dry-run                    # lists them; just uninstall asks first, just uninstall yes does not
   just uninstall
   ```

   The logs in `~/Library/Logs` stay (`emu-reap.log`, `emu-watch.log`, `emu-schedule-*.log`, `emu-task-*.log`):
   `rm ~/Library/Logs/emu-*.log`.

4. On a Linux host, or a Mac where an earlier emu used Docker, remove emu's Docker objects. The volumes `emu-ws-*` and
   `emu-home-*` are labelled `emu=1`. A second emu state directory on the same daemon has its own volumes, and this
   deletes those too.

   ```sh
   docker volume rm emu-proxy-log $(docker volume ls -q --filter label=emu=1)
   docker image ls --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*'   # emu, emu-keyproxy, emu-mcpgw, emu-goproxy, your extensions (emu-NAME)
   docker image rm -f $(docker image ls -q --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*' | sort -u)
   ```

   The proxy's own image, `ubuntu/squid` (pinned in `compose.yaml`), isn't named for emu. Remove it with `docker image rm`
   if nothing else uses it.

5. Delete emu's directories (the defaults; `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` change them) and the Keychain item:

   ```sh
   rm -r ~/.local/state/emu ~/.local/state/emu-host-shared ~/.cache/emu ~/.config/emu
   security delete-generic-password -s emu-dotenvx -a env   # only if you ran emu secrets encrypt
   ```

   `~/.config/emu` holds your env file of provider keys, `policy.toml` and any image extensions under `images/`. Delete
   the Keychain item after the env file, which it decrypts. `~/.local/state/emu` holds the records of workspaces,
   shared logins, MCP tokens and host-agent profiles. `~/.local/state/emu-host-shared` (`EMU_HOST_STATE`) holds what
   every instance shares, on macOS the image cache (`images/`) among it. The branches `emu import` made live in your
   repos under `refs/agent/`: `git for-each-ref refs/agent` lists them and `git update-ref -d REF` deletes one.

emu didn't install Docker Desktop, `srt`, `dotenvx`, Go, `just` or Xcode, so they stay.

## Troubleshooting

`emu doctor` checks most of this and prints the fix for each failure.

- **`Docker is not running`** (Linux host). Start the Docker daemon and run the command again. On macOS emu never
  needs Docker.
- **`image emu:latest was built from other assets than this emu binary's`, or `image emu:latest not found`.** Run `emu
  build refresh` (on macOS then `emu vm golden linux`). It is the step after `just install` in [Upgrading](#upgrading).
- **`linux_route was removed`.** Delete the `linux_route` line from `~/.config/emu/policy.toml`: on macOS the Linux
  route always runs in Linux VMs.
- **`pulling ghcr.io/jpease/emu@sha256:... failed`.** Check your network. `emu build base --local` builds the images on
  your machine instead.
- **`vm_dir is not set in policy.toml`, or another `vm_dir` problem.** The macOS VM route needs `vm_dir`, `mem` and `cpus`
  as global keys in `~/.config/emu/policy.toml` (`emu policy init` writes a starter file). `vm_dir` must be an absolute
  path on APFS that you own, with mode 700, on a volume that keeps ownership. `chmod 700 DIR` fixes the mode. `emu vm
  doctor` names each problem ([docs/apple.md](docs/apple.md)).
- **A warning that `com.emu.reap` is not loaded, or no longer matches.** Run `emu install` (or `just install` in the clone). It loads the
  reaper with the Docker and `EMU_*` settings of the shell it runs in. The reaper's log is `~/Library/Logs/emu-reap.log`.

## Documentation

- [docs/concepts.md](docs/concepts.md): the threat model, what each control does, and the limits.
- [docs/reference.md](docs/reference.md): every command and flag, environment, workspaces, build output and caches,
  logging in, the policy file, the allowlist, `emu review`, upgrading, updating pins.
- [docs/apple.md](docs/apple.md): the Apple-platform route (macOS, iOS and watchOS Swift).
- [DECISIONS.md](DECISIONS.md): design decisions and their reasons.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

emu is licensed under the GNU General Public License, version 3 or later (GPL-3.0-or-later); see [LICENSE](LICENSE).
