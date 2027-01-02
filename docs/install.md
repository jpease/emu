# Installing, upgrading and uninstalling

The [README](../README.md) has the short path. This page has the full requirements, the macOS migration from the
container route, upgrading, uninstalling and troubleshooting.

## Requirements

### From the release tarball

On macOS:

- **Apple silicon** (`darwin_arm64`). There is no Intel Mac build.
- **8 GB of memory and 25 GB of free disk**
  ([what the host needs](reference/linux-vm-route.md#what-the-host-needs)).
- Nothing else to install: no Go, `just`, Xcode or Docker. Sessions, the proxy and `emu build` all run in Linux VMs.
- The tarball's `emu-vm` can set up the macOS base image with no manual Setup Assistant step when the host and the
  restore image are macOS 27 or newer ([Setting up the base image](apple.md#setting-up-the-base-image)). The v0.6.1
  tarball and earlier cannot: theirs is built without the macOS 27 SDK.
- `emu doctor` reports a missing Xcode or Swift 6 as `skipped` (optional).

On Linux:

- **x86-64 or arm64** (`linux_amd64`, `linux_arm64`). The binaries are static, so any distribution runs them. v0.6.1 and
  earlier have no Linux tarball.
- **Docker** with buildx and compose, which every session runs in.

### Building from source

On macOS:

- `just build` and `just install` run on macOS only (they build Swift tools and load a LaunchAgent). emu is developed on
  current macOS and uses `launchd`, `pf` and Virtualization.framework.
- **[Go](https://go.dev/dl/) 1.27 or newer** (`brew install go`).
- **[`just`](https://github.com/casey/just)** (`brew install just`).
- **[Xcode](https://developer.apple.com/xcode/) with Swift 6**, even if you only use containers: `just install` builds
  `emu-vm` and the `emu land` window (`emu-confirm`) with Swift. Expect several GB of download and a few minutes for the
  first build. `just install` names missing tools first.
- Optional, for `just check`: `golangci-lint` and `shellcheck`.

On Linux you need Go 1.27 or newer and `just`, plus Docker for the sessions. [Installing on
Linux](#installing-on-linux) has the commands.

### For a route or command, however you installed emu

- **Docker** with buildx and compose: Linux host only, for the container route.
- **`sudo`**: only for `emu vm install` and `emu vm uninstall` (the macOS VM route's network filter).
- **[`srt`](https://www.npmjs.com/package/@anthropic-ai/sandbox-runtime)** (`npm install -g
  @anthropic-ai/sandbox-runtime`, 0.0.79 or newer): only for `emu lead` and `emu host`.
- **The session image**, a multi-GB download (a rough figure, not measured): see [Images](#images).
- **No npm on the host.** Matching a host CLI's version runs npm inside the build environment
  ([Matching the host's agent CLI versions](reference/cli-match.md)).

## Setting up (`emu setup`)

`emu setup` takes a host from an unpacked release to a first session. Unpack the tarball and run this in the unpacked
directory:

```sh
./emu setup
```

From a clone, install first (`just install`, or on Linux `just go-bins && bin/emu install`), then run `emu setup`.

It takes these steps in order:

1. **Install.** Copies the binaries into `~/.local/bin` and, on macOS, loads the reaper, as
   [`emu install`](#installing) does.
2. **`PATH`.** Prints the line that puts `~/.local/bin` on your `PATH`. For zsh and bash it offers to add the line to
   your startup file, and writes nothing without a yes.
3. **Images.** Runs `emu vm golden linux` on macOS and `emu build refresh` on Linux. A build whose images are not
   published takes both on macOS ([Images](#images)).
4. **Model key.** Asks for a Claude token or an Anthropic API key, without showing it, and adds it to
   `~/.config/emu/env`. The file has mode 600 before the key is written to it. When `claude` is on the host, it offers
   to run `claude setup-token`, which prints a token. A key already in the file or a shared login (`emu login add`)
   skips this step, and Enter leaves it out; `emu run claude` is then refused.
   [Credentials](guides/credentials.md) covers the other agents.
5. **Check.** Runs `emu doctor`.

A step that is done is skipped, so a second run changes nothing. After a failure, fix what it reports and run `emu
setup` again. With `--no-input` or without a terminal it does the steps that need no answer and stops at the key.

It never uses sudo. The macOS VM route for Apple-platform repos needs sudo and has its own [setup](apple.md#setup).

`vm_dir` needs no setting unless your home directory's volume cannot hold the VM images
([Troubleshooting](#troubleshooting)).

The sections below describe the steps one by one.

## Installing

Clone the repo and run `just install`. It copies the binaries into `~/.local/bin`, so the clone can live anywhere. Put
that directory on your `PATH`; `just install` warns if it isn't.

From a release tarball, unpack it and run `./emu install` in the unpacked directory, which copies the binaries and loads
the reaper LaunchAgent. `./emu install --dry-run` shows the plan and changes nothing. There is no Homebrew formula yet.

The tarball is ad hoc signed and not notarized. If macOS blocks a browser-downloaded binary, run
`xattr -dr com.apple.quarantine` on the unpacked directory.

Run `emu install` from the directory that holds the binaries (an unpacked release, or `bin/` in a build), and keep them
together: emu finds `emu-vm`, `emu-confirm`, `emu-taskctl` and the `emu-precheck-*` helpers beside itself.

When emu already runs from `~/.local/bin` it copies nothing. Either way, on macOS it loads the `com.emu.reap`
LaunchAgent again with the `EMU_*` settings of your shell. The agent runs `emu reap` every 10 seconds. On macOS that
removes leftover VM clones and never stops a VM, since `emu-vm` stops its own at the deadline. On Linux, where cron or a
timer runs `emu reap` instead, it stops containers past their deadline or below their `--min-free` floor, and removes
what a dead session left.

Two things are shared by the whole machine, so by two clones of emu:

- `just install` replaces the `com.emu.reap` LaunchAgent, whichever clone installed it.
- `emu build refresh` works on the shared image cache (macOS) or Docker daemon (Linux). It can replace an image another
  install uses, which then rebuilds it on its next session.

### Installing on Linux

From a release tarball, unpack it and run `./emu install` in the unpacked directory. From a clone:

```sh
just go-bins                              # bin/emu, bin/emu-taskctl and the emu-precheck-* helpers
bin/emu version
bin/emu install                           # copies them into ~/.local/bin
```

`go build ./cmd/emu` alone is not enough: each `emu-precheck-*` helper holds the hash of the `emu` it was built with.

`emu install` copies the files and installs no scheduler. Without one, a session whose `emu run` is killed keeps running
past its deadline. Add this line with `crontab -e`, with your shell's `DOCKER_*` and `EMU_*` settings:

```text
* * * * * $HOME/.local/bin/emu reap
```

[Checking the host](reference/doctor.md) describes a systemd user timer that runs it every 10 seconds instead. Then:

```sh
emu doctor                                # lists what is missing and the command that fixes it
emu build refresh                         # the session image and helper images
```

### The Linux golden on macOS

On macOS, run `emu vm golden linux` next, because both VM routes need a Linux golden. It goes in `~/.local/share/emu/vm`
unless the policy key [`vm_dir`](reference/policy-keys.md#vm-and-linux-route) names another directory. The macOS VM
route also needs `emu vm install` once.

### Images

The session image (`emu:latest`) and helper images (`emu-keyproxy`, `emu-mcpgw`, `emu-goproxy`) come from
`ghcr.io/jpease` when `image.pin` has an image for this build's sources. On macOS `emu vm golden linux` pulls them; on
Linux `emu build refresh` does. Otherwise they are built locally
([Building images](reference/images.md#building-images-emu-build)).

Run `emu build refresh` after any update that changes `image/`: sessions refuse an older image.

What you get depends on what you installed:

- **A release (tarball, or a build of its tag).** All five images (session, three helpers, Linux guest) are published
  and pinned before the tag, so `emu build refresh` and `emu vm golden linux` pull them and build nothing.
- **A build from `main` between releases.** An image whose sources changed since the last release is built locally
  (`emu build` says `no published image for this binary's ... assets; building ...`). `emu vm golden linux` refuses when
  the Linux guest's sources changed, until you run `just linux-image OUT` and
  `emu vm golden linux --file OUT/disk.tar.xz` ([Linux VM route](reference/linux-vm-route.md)).
- **The v0.5.0 tarball and earlier.** Built before their images were pinned, so they behave like a build from `main`,
  and the Linux golden needs a checkout for `just linux-image`. Use a later release.

## Upgrading from an emu with the container route on macOS

On macOS emu now runs every non-Apple session in a Linux VM and no longer uses Docker. It doesn't migrate or import
workspaces kept in Docker volumes. **Before upgrading, bring your work back with the earlier emu**: run `emu import` (or
`emu import --all`) in every repo with a container session, and land or push what you need. Then upgrade and:

1. Run `emu vm golden linux`. With image extensions, run `emu build refresh` and then `emu vm golden linux` again. For
   the macOS VM route, also run `emu vm install` once (it asks for sudo).
2. Run `emu doctor`. It names leftover Docker volumes with the `docker volume rm` command to run once their work is
   back.

## Upgrading

Fetch the new emu, then run its `emu upgrade`. From a release tarball, unpack the new one and run this in the unpacked
directory:

```sh
./emu upgrade
```

From a clone:

```sh
git pull && just build && bin/emu upgrade      # on Linux, just go-bins instead of just build
```

`emu upgrade` first loads your whole policy and looks for live sessions and for VM sessions that ended before their work
was exported. It stops there and names what is in the way, with nothing changed. Then it takes each step whose inputs
changed, in this order:

1. copy the binaries into `~/.local/bin` and, on macOS, reload the reaper (`emu install`);
2. replace the macOS VM route's pf helper (`emu vm install`), after asking, since it uses sudo;
3. rebuild the session image, the helper images and the outdated image extensions (`emu build refresh`), and on macOS
   the Linux golden (`emu vm golden linux`);
4. restart the proxy (`emu reload`) when it serves an older allowlist, and on macOS after any step above;
5. provision the macOS golden again (`emu vm golden provision`), after asking, since it takes an hour or more;
6. check the host (`emu doctor`).

Steps 2 and 5 apply only to a host that set up the macOS VM route. The macOS golden also counts as out of date after you
update Xcode or change `vm_tools`. With nothing out of date, `emu upgrade` changes nothing. After a failure, fix what it
reports and run it again. Without a terminal, or with `--no-input`, it stops at step 2 or 5 when that step is needed and
prints its command. It looks for live sessions again before steps 4 and 5, and a restart that failed or was left out
runs the next time.

`emu upgrade --dry-run` lists the steps that are out of date, whether sudo or provisioning is needed and what is in the
way, and changes nothing. It judges the images and goldens as the new build, the one you run it from, would make them.

Do not run `just install` before `emu upgrade`: it replaces the installed `emu`, which is the one that can export work a
killed VM session left behind.

[reference/upgrading.md](reference/upgrading.md) lists what a release may need beyond this, and how to recover a VM
session killed before it exported.

`just install` replaces the binaries in `~/.local/bin` and reloads the reaper, which runs that installed copy and not
the one in your clone. `emu doctor` reports `binary of com.emu.reap` as MISSING when the installed copy differs from the
`emu` asking; `just install` fixes it.

## Uninstalling

Do these in order: the first need the `emu` binary, and the work in workspaces is deleted for good.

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

2. If you ran `emu vm install`, run `emu vm uninstall` (it asks for sudo). It removes `/etc/sudoers.d/emu-vm` and
   `/usr/local/libexec/emu-vm/vm-pf`, and is refused while vm-pf's pf rules are loaded (a macOS VM of emu's runs). Then
   delete the VM images' directory (`base.bundle`, goldens, the Linux build bundle, trials). It is
   `~/.local/share/emu/vm`, or what `vm_dir` names in `~/.config/emu/policy.toml`. `emu vm golden rm` never deletes the newest golden, so remove the directory itself.

3. Remove the LaunchAgent and the seven binaries (`emu`, `emu-vm`, `emu-confirm`, `emu-taskctl` and the three
   `emu-precheck-*`), plus the `emu-keyproxy` and `emu-mcpgw` an older emu installed:

   ```sh
   just uninstall dry-run                    # lists them; just uninstall asks first, just uninstall yes does not
   just uninstall
   ```

   On Linux, remove the line that runs `emu reap` from your crontab (or the systemd timer), then the four binaries:
   `cd ~/.local/bin && rm emu emu-taskctl emu-precheck-linux-arm64 emu-precheck-linux-amd64`.

   The logs in `~/Library/Logs` stay (`emu-reap.log`, `emu-watch.log`, `emu-schedule-*.log`, `emu-task-*.log`):
   `rm ~/Library/Logs/emu-*.log*`.

4. On a Linux host, or a Mac where an earlier emu used Docker, remove emu's Docker objects (volumes `emu-ws-*` and
   `emu-home-*` are labelled `emu=1`). This also deletes the volumes of a second emu state directory on the same daemon.

   ```sh
   docker volume rm emu-proxy-log $(docker volume ls -q --filter label=emu=1)
   docker image ls --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*'   # emu, emu-keyproxy, emu-mcpgw, emu-goproxy, your extensions (emu-NAME)
   docker image rm -f $(docker image ls -q --filter 'reference=emu*' --filter 'reference=ghcr.io/jpease/emu*' | sort -u)
   ```

   The proxy's image, `ubuntu/squid` (pinned in `compose.yaml`), isn't named for emu. Remove it with `docker image rm` if
   nothing else uses it.

5. Delete the Keychain items and emu's directories (defaults; `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` change them):

   ```sh
   key() { sed -nE 's/^DOTENV_PUBLIC_KEY[A-Za-z0-9_]*="?([0-9a-fA-F]+)"?.*/\1/p' "$1" | head -n 1; }
   # only if you ran emu secrets encrypt
   security delete-generic-password -s emu-dotenvx -a "env:$(key ~/.config/emu/env)"
   # only if the MCP token store is encrypted
   security delete-generic-password -s emu-dotenvx -a "mcp:$(key ~/.local/state/emu/mcp/tokens.env)"
   rm -r ~/.local/state/emu ~/.local/state/emu-host-shared ~/.cache/emu ~/.config/emu
   ```

   Run the Keychain commands first: each account is named after a key read from its file. A store made by an earlier emu
   uses the bare account `env` or `mcp` (`security delete-generic-password -s emu-dotenvx -a env`). Another instance may
   still need that one.

   - `~/.config/emu`: your env file of provider keys, `policy.toml` and image extensions under `images/`.
   - `~/.local/state/emu`: workspace records, archived transcripts, shared logins, MCP tokens and lead-agent profiles.
   - `~/.local/state/emu-host-shared` (`EMU_HOST_STATE`): what every instance shares, including the macOS image cache
     (`images/`).

   `emu import`'s branches live in your repos under `refs/agent/`, and what it keeps of a session seeded with
   uncommitted changes under `refs/emu/`: list them with `git for-each-ref refs/agent refs/emu`, delete with
   `git update-ref -d REF`.

emu didn't install Docker Desktop, `srt`, `dotenvx`, Go, `just` or Xcode, so they stay.

## Troubleshooting

`emu doctor` checks most of this and prints the fix for each failure.

- **`Docker is not running`** (Linux host). Start the Docker daemon.
- **`image emu:latest was built from other assets than this emu binary's`, or `image emu:latest not found`.** Run
  `emu build refresh` (on macOS then `emu vm golden linux`).
- **`pulling ghcr.io/jpease/emu@sha256:... failed`.** Check your network, or build locally with
  `emu build base --local`.
- **A `vm_dir` problem.** `vm_dir` holds the VM images, by default in `~/.local/share/emu/vm`. It must be yours, mode
  700 and on an APFS volume that keeps ownership. `chmod 700 DIR` fixes a wrong mode. When your home directory's volume
  does not qualify, set `vm_dir` in `policy.toml` to a directory on one that does.
- **`set the global mem and cpus in policy.toml`.** The macOS VM route needs both as global keys
  ([Required settings](apple.md#required-settings-and-pre-run-checks)). `emu policy init` writes a starter file.
- **A warning that `com.emu.reap` is not loaded, or no longer matches.** Run `emu install` (or `just install`). The
  reaper's log is `~/Library/Logs/emu-reap.log`.
