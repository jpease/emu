# emu

<p align="center">
  <img src="./emu.jpg" alt="emu mascot" width="66%">
</p>

emu: enclosing mechanism for untrusted agents.

It runs Claude Code, Codex, Gemini CLI and omp (the `omp` CLI of oh-my-pi, package `@oh-my-pi/pi-coding-agent`) in a
locked-down Linux container against a **private clone**
of a repo, with egress restricted to an allowlist proxy and hard CPU/memory caps.

Rust, Go, TypeScript, Elixir and Python repos build in the container. Apple-platform Swift repos (Linux containers can't
build for macOS/iOS/watchOS) run in a per-session macOS VM instead ([docs/apple.md](docs/apple.md)); `emu run` never
falls back to your own account.

**Install:** emu is built from source. There are no binary releases or Homebrew formula yet. Clone the repo and run
`just install` (see [Installing](#installing) and [Requirements](#requirements)).

## Platform support

| Platform | Status | What works, and what does not |
|---|---|---|
| macOS, Apple silicon | Tested. | Every route: the container route, the macOS VM route, `emu land`, `just install`, `emu schedule`. |
| macOS, Intel | Untested. The code has no architecture check. | The same commands as Apple silicon, unverified. The container image builds for the host's native architecture. |
| Linux | Container route only. | `emu run`, import, review and verify on the Docker route. `emu land` refuses, since it needs emu-confirm, the macOS window; import and review print no `Land:` line. The macOS VM route and `emu schedule` need macOS. There is no install recipe: `just install` and `just build` start with `scripts/preflight.sh`, which exits on any system but macOS. CI (`.github/workflows/linux.yml`) builds, vets and tests on GitHub-hosted `ubuntu-latest`. |

## Requirements

- macOS for `just install` and the macOS VM route; Linux for the container route only (see [Platform
  support](#platform-support)). No minimum macOS version is enforced in the code; it is developed on current macOS
  releases and relies on `launchd`, `pf` and Virtualization.framework.
- Apple silicon is the tested architecture. Intel is untested: the code has no architecture check, and the container
  image builds for the host's native architecture.
- Docker Desktop, for the container route (and for `just config` and `just pins`).
- `sudo`, only for `emu vm install` and `emu vm uninstall` (the pf helper of the macOS VM route).
- [Go](https://go.dev/dl/) 1.27 or newer (`go.mod`; toolchain go1.27.4), to build `emu` (`brew install go`, or the
  official installer).
- [`srt`](https://www.npmjs.com/package/@anthropic-ai/sandbox-runtime) (Anthropic's sandbox-runtime, `npm install -g
  @anthropic-ai/sandbox-runtime`, needs Node; version 0.0.79 or newer, which `emu doctor` and `emu host` check), only for `emu host setup`, `run` and `check`: a host agent's tool is
  started only under it.
- [`just`](https://github.com/casey/just), for the build and check recipes (`brew install just`).
- [Xcode](https://developer.apple.com/xcode/) (App Store or developer.apple.com) with Swift 6 (`vm/Package.swift`, tools
  version 6.0, macOS 14 or newer), for every install, container-only or not: `just install` builds `bin/emu-vm` and
  `bin/emu-confirm` (the `emu land` window) with `swift build` and ad-hoc signs them. Expect a multi-GB Xcode download
  and a few minutes for the first Swift build; the container image `emu build refresh` fetches is a further multi-GB
  download (rough figures, not measured). `just install` runs `scripts/preflight.sh` first (also `just doctor`), which
  names any missing tool before anything compiles.
- Optional, for `just check`: `golangci-lint` and `shellcheck`.

## Installing

emu is built from source: clone the repo and run `just install`. There are no binary releases yet. `just install`
copies the binaries into `~/.local/bin` (put it on your `PATH`; `just install` warns when it is not), so the clone can
live anywhere. Two things are machine-wide, though. `just install` replaces the `com.emu.reap` LaunchAgent, booting out
the one already loaded, whichever clone installed it. `emu build refresh` acts on the shared Docker daemon, not on the
clone: it can remove the stale image another install still uses, which that install then rebuilds on its next session
or refresh. Two clones on one machine share both. The macOS VM route also needs `sudo emu vm install` once, for the pf
helper. On Linux only the container route runs; see [Platform support](#platform-support).

## Quickstart

```sh
just install                              # once, and again after every rebuild or upgrade (macOS)
emu doctor                                # what each route needs on this host, and the fix for each gap
emu build refresh                         # get the container image and the helper images
```

`just install` builds `bin/emu`, `bin/emu-keyproxy`, `bin/emu-vm` and `bin/emu-confirm`, copies them into
`~/.local/bin`,
and loads the reap LaunchAgent. Run `emu doctor` first on a new machine: it reports, per route, what is missing (Docker
with buildx and compose, Xcode, srt, vm-pf, the image) and the command that fixes each gap.

`emu build refresh` gets the container image (`emu:latest`) and the helper images (`emu-keyproxy`, `emu-mcpgw`,
`emu-goproxy`). Each is pulled by digest from `ghcr.io/jpease` when `image.pin` pins one for this build's sources
(`docker login ghcr.io` while the packages are private), and built here otherwise (`--local` always builds). It also
rebuilds the image extensions you built on this machine. Run it again after every update that changes `image/`, because
sessions refuse an older image. `emu build all`, `emu build base` and `emu build NAME` cover the others.

### Credentials

A session with no key or login stops at the tool's login prompt, and the sandbox has no browser to finish one. Put a key
or token in the env file that emu reads at every session start: `~/.config/emu/env`, mode 600, one `NAME=VALUE` per
line. The example is Claude Code; codex, gemini and omp take their own keys
([docs/reference.md](docs/reference.md#logging-in)).

```sh
mkdir -p ~/.config/emu && touch ~/.config/emu/env && chmod 600 ~/.config/emu/env
claude setup-token                        # on the Mac, once: prints a one-year subscription token
```

Add the token to the file as `CLAUDE_CODE_OAUTH_TOKEN=<token>`. An API key works the same way as
`ANTHROPIC_API_KEY=<key>`; use a key with a spend limit. Every claude session of every repo then starts signed in, with
no `/login`.

To encrypt the file at rest, run `emu secrets encrypt` once (it needs the `dotenvx` binary). After that, add a key with
`pbpaste | emu secrets set ANTHROPIC_API_KEY`; `emu secrets set` refuses a plaintext file, so it cannot create the first
one.

`emu doctor` reports the env file as MISSING when it does not exist (a line in the `credentials` group; it does not fail
the exit status). `emu run` prints one `note:` line at the start when the tool has no key in the file and no shared
login (`emu login add`); a login made inside the repo's HOME is not visible to it, so the note can appear for a repo you
already signed in to.

```sh
emu run claude                            # in a repo: claude | codex | gemini | omp | shell
emu run claude ~/path/to/repo             # or name the repo explicitly
emu run --yolo --net llm codex            # skip prompts (the sandbox is the boundary); egress to the model API hosts only; a held key's forwarder also refuses provider-side tools, a login in HOME is not filtered
emu import                                # bring commits back; also takes a repo path and --accept-risky
emu review                                # list imported branches; emu review --branch NAME shows one's commits and diff
emu land --branch NAME                    # merge that branch's tip (hooks off) after you confirm it in emu's window with Touch ID or your password
emu verify                                # run the repo's verify command now on HEAD (--branch NAME for an imported branch, --task NAME for a task's); a check, not the gate
```

The repo defaults to the git repository containing the current directory. Imported work is untrusted code:
review it with `emu review` before merging.

In a session, the checks there (commit_hook, the import pre-check and emu-verify) are feedback for the agent. The checks
that `emu import` runs are the gate.

A repo whose base already fails tests can set `verify_report = "junit:build/junit.xml"` next to `verify`: `emu import`
then lists the failures that are new, fixed and unchanged against the base and flags only a branch with a new failure
or a failing test that disappeared. Without a usable report on both runs a failing branch stays flagged.

### Iterating on a repo

A repo's workspace is a clone that persists. A second `emu run` on the same repo resumes it: the agent keeps the clone,
its commits and its HOME, and nothing is seeded again. Three things differ from the first run:

- Commits made on the host since the seed are not in the workspace. `emu sync [repo]` fetches the host's checked-out
  branch into `refs/host/` in the workspace; it does not change the workspace's checked-out branch. It is refused while
  a session is live.
- Uncommitted host changes are never cloned, on the first run or after `--fresh`. Commit them on the host first.
- `emu run --fresh` discards the workspace and re-clones it from the host, after asking. It is refused while a session
  is live and while the workspace holds commits that `emu import` has not brought back; `--force` discards those too.

When the host's HEAD has moved since the workspace was seeded or last synced with `emu sync`, `emu run` prints one
`note:` line naming both commits and the two commands above. The check reads only the host repo: it compares HEAD with
the commit emu recorded, and stays silent for a workspace emu has no record for, after `--branch`, and when HEAD went
back to a commit the workspace already holds. Uncommitted changes are not covered by it.

`--branch NAME` applies only to the first run or to `--fresh`; on a seeded workspace emu ignores it and prints a line
saying so.

A typical loop is `emu run`, `emu import`, `emu review`, `emu land --branch NAME`, then `emu sync` (or `emu run
--fresh`) before the next run.

### Delegating from a host agent

Let Claude Code, Codex or omp on your Mac hand work to emu sessions without a shell of its own. The tool runs under
`srt`'s sandbox with emu's task tools as the only way it changes anything; you keep the confirmation and the push
([docs/concepts.md](docs/concepts.md#host-agents) says what that does and does not stop).

```sh
npm install -g @anthropic-ai/sandbox-runtime    # once: srt
emu host setup claude ~/src/app                 # write the lock-down profile and the agent's guide (claude | codex | omp; codex and omp print a one-time login command)
emu host check ~/src/app                        # profile matches, nothing runs unconfined, what the profile cannot restrict
emu host run claude ~/src/app                   # starts the control surface (outside the sandbox) and claude under srt; the agent calls task_start, task_result, task_send, task_land_request
emu task status fix-login ~/src/app             # from your own terminal: where a task stands (--json for the shape)
emu task result fix-login ~/src/app             # its branches, review flags and handoff note (the agent's words, untrusted)
emu review --task fix-login --branch fix-login ~/src/app   # read the diff yourself
emu land --task fix-login --branch fix-login ~/src/app      # confirm in emu's window with Touch ID or your password
git -C ~/src/app push                           # emu never pushes: this is yours
```

Only a tool started with `emu host run` is confined; one you start any other way is not. Without the agent, the same
verbs work from your terminal: `emu task start fix-login --prompt "Fix the login redirect" ~/src/app`, then `emu task
send fix-login --text "Use postgres" ~/src/app` to answer a question it left. A task starts from committed work, runs
on `--net llm` and is imported by the same checks as `emu import`.

## Upgrading

```sh
git pull && just install && emu build refresh
emu doctor
```

`just install` replaces the binaries in `~/.local/bin` and reloads the reaper. The reaper (`com.emu.reap`) runs the
installed copy, not `bin/emu` in the clone; `emu doctor` runs it with `version` and reports `binary of com.emu.reap` as
MISSING when its version line differs from the `emu` that is asking (the fix is `just install`). `emu build refresh`
brings the container image up to the new binary: sessions refuse an image built from other assets (`image emu:latest was
built from other assets than this emu binary's`), and the refusal names that command. It pulls by digest when
`image.pin` has one for the new sources, and builds otherwise (`--local` always builds). It also rebuilds the image
extensions that sit on an older base.

Before the first command, with the old build still installed: if a macOS VM session was killed before it exported, its
clone is in `vm_dir/sessions/`, and `emu import` in that repo boots it and exports it into the store. A clone made by an
older build has no `Started` record, so the new build treats it as one that never started and deletes it, with a note,
on the next `emu run`, `emu rm`, `emu reap` or `--fresh`.

What an existing install has to redo:

- **Container image.** The base image's digest changed (it covers fewer files and the entrypoint text changed), so the
  first session after upgrading from an older build is refused until `emu build refresh` has pulled or built the new
  image.
- **macOS VM route, host helper.** `emu vm install` grants four commands (`vm-pf up`, `down`, `check` and
  `neighbours`). Run `sudo emu vm install` again after an upgrade that changes `vm-pf`; `emu vm doctor` says when the
  installed helper or the sudoers rule no longer matches the binary.
- **macOS VM route, golden image.** Run `emu vm golden provision` once. `emu run` refuses a golden without a
  `.session-host-key` marker before booting. Provisioning also loads a pf filter in the guest, which an older golden
  lacks.
- **macOS VM route, base image.** A base image that still keeps the admin password typed in Setup Assistant fails `emu
  vm golden provision` and `emu vm doctor`, which name the marker `/etc/emu/admin-password-kept`. Delete `base.bundle`
  in `vm_dir`, run `emu vm golden create IPSW` again and then `emu vm golden provision`. This repeats the manual Setup
  Assistant step ([docs/apple.md](docs/apple.md)).
- **Host-agent profiles.** The profiles' rules are stricter. Run `emu host setup claude|codex|omp REPO` again for each
  repo you set up; `emu host check REPO` reports a profile that differs from the one the new build would write and exits
  non-zero. `emu host run` also rewrites the profile at its next launch.

## Uninstalling

This sequence returns the machine to its state before `just install`. Do the steps in order: the first ones need the
`emu` binary, and the work in workspaces is deleted for good.

1. Bring back what you want to keep, then delete the workspaces and the shared logins:

   ```sh
   emu ls                                    # workspaces on both routes, and work emu import has not brought back
   emu import REPO && emu rm REPO            # per repo; emu rm refuses a workspace with unimported work unless --force
   emu schedule ls                           # scheduled runs are LaunchAgents named com.emu.schedule.NAME
   emu schedule rm NAME                      # per schedule
   emu login rm codex; emu login rm omp     # revoke the shared logins at the provider and delete them
   emu mcp logout NAME                       # per MCP server you logged in to
   emu down                                  # stop the egress proxy and remove its container and networks
   ```

2. If you set up the macOS VM route: `sudo emu vm uninstall` removes `/etc/sudoers.d/emu-vm` and
   `/usr/local/libexec/emu-vm/vm-pf` (it is refused while vm-pf's pf rules are loaded, that is while an emu VM runs).
   Then delete the directory `vm_dir` names in `~/.config/emu/policy.toml`: it holds `base.bundle`, the goldens and any
   trial. `emu vm golden rm` never deletes the newest golden, so remove the directory itself.

3. Remove the LaunchAgent and the nine binaries (`emu`, `emu-vm`, `emu-confirm`, `emu-keyproxy`, `emu-mcpgw`,
   `emu-taskctl` and the three `emu-precheck-*`):

   ```sh
   just uninstall dry-run                    # lists them; just uninstall asks first, just uninstall yes does not
   just uninstall
   ```

   The reaper's log, `~/Library/Logs/emu-reap.log`, stays, as do `emu-watch.log`, `emu-schedule-*.log` and
   `emu-task-*.log` in the same directory: `rm ~/Library/Logs/emu-*.log`.

4. Remove emu's Docker objects. The volumes `emu-ws-*` and `emu-home-*` are labelled `emu=1`; a second emu state
   directory on the same daemon has its own, and this deletes those too.

   ```sh
   docker volume rm emu-proxy-log $(docker volume ls -q --filter label=emu=1)
   docker image ls --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*'   # emu, emu-keyproxy, emu-mcpgw, emu-goproxy, your extensions (emu-NAME)
   docker image rm -f $(docker image ls -q --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*' | sort -u)
   ```

   The proxy's own image, `ubuntu/squid` (pinned in `compose.yaml`), is not named for emu; `docker image rm` it if
   nothing else uses it.

5. Delete emu's directories (the defaults; `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` change them) and the Keychain item:

   ```sh
   rm -r ~/.local/state/emu ~/.cache/emu ~/.config/emu
   security delete-generic-password -s emu-dotenvx -a env   # only if you ran emu secrets encrypt
   ```

   `~/.config/emu` holds your env file of provider keys, `policy.toml` and any image extensions under `images/`; delete
   the Keychain item after the env file, which it decrypts. `~/.local/state/emu` holds the host's records of workspaces,
   the shared logins, MCP tokens and host-agent profiles. The branches `emu import` made live in your repos, under
   `refs/agent/`; `git for-each-ref refs/agent` lists them, and `git update-ref -d REF` deletes one.

What emu did not install stays: Docker Desktop, `srt`, `dotenvx`, Go, `just` and Xcode.

## Troubleshooting

`emu doctor` checks most of this and prints the fix for each failure.

- **`Docker is not running`.** Start Docker Desktop and wait until it reports the engine running, then run the command
  again.
- **`image emu:latest was built from other assets than this emu binary's`, or `image emu:latest not found`.** Run `emu
  build refresh`; it is the step after `just install` in Upgrading.
- **`pulling ghcr.io/jpease/emu@sha256:... failed`.** The published packages need `docker login ghcr.io` if they are
  private. Without a login, `emu build base --local` builds the images on this machine instead.
- **`vm_dir is not set in policy.toml`, or a `vm_dir ...` problem.** The macOS VM route needs `vm_dir`, `mem` and `cpus`
  as global keys in `~/.config/emu/policy.toml` (`emu policy init` writes a starter file). `vm_dir` must be an absolute
  path on APFS that you own, mode 700, on a volume that keeps ownership: `chmod 700 DIR` fixes the mode. `emu vm doctor`
  names each problem ([docs/apple.md](docs/apple.md)).
- **A warning that `com.emu.reap` is not loaded, or no longer matches.** Run `just install` in the clone; it loads the
  reaper with the Docker and `EMU_*` settings of the shell it runs in. The reaper's log is
  `~/Library/Logs/emu-reap.log`.

## Documentation

- [docs/concepts.md](docs/concepts.md): the threat model, what each control does, and the limits.
- [docs/reference.md](docs/reference.md): every command and flag, environment, workspaces, build output and caches,
  logging in, the policy file, the allowlist, `emu review`, updating pins.
- [docs/apple.md](docs/apple.md): the Apple-platform route (macOS/iOS/watchOS Swift).
- [DECISIONS.md](DECISIONS.md): design decisions and their reasons.
- [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

emu is licensed under the GNU General Public License, version 3 or later (GPL-3.0-or-later); see [LICENSE](LICENSE).
