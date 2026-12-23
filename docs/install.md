# Installing, upgrading and uninstalling

The README has the short path: the release tarball or `just install`, then the Quickstart. This page has the full
requirements, what a second clone shares, the macOS migration from the container route, upgrading, uninstalling and
troubleshooting.

## Requirements

What you need depends on how you install emu: the release tarball holds prebuilt binaries, so it asks for much less than
a build from source. A few needs belong to a route or command whichever way you installed; they come last.

### From the release tarball

- **macOS on Apple silicon.** The release publishes one tarball, built for `darwin_arm64`. There is no Linux or Intel
  Mac build.
- Nothing else to install. `emu install` only copies the binaries into `~/.local/bin` and loads the reaper
  LaunchAgent, so Go, `just` and Xcode are not needed, and neither is Docker: sessions, the proxy and `emu build` all
  run in Linux VMs.
- The tarball's `emu-vm` is built without the macOS 27 SDK, so `emu vm golden create` needs its manual Setup Assistant
  step, and says so. A build from source with Xcode 27 does without it
  ([Setting up the base image](apple.md#setting-up-the-base-image)).
- `emu doctor` reports Xcode and Swift 6 as `skipped` (optional) on a machine without them: they only build emu from
  source.

### Building from source

- **macOS.** `just build` and `just install` refuse to run on another system, because they build Swift tools and load a
  LaunchAgent. emu is developed on current macOS and uses `launchd`, `pf` and Virtualization.framework.
- **[Go](https://go.dev/dl/) 1.27 or newer** (`brew install go`).
- **[`just`](https://github.com/casey/just)** for the build recipes (`brew install just`).
- **[Xcode](https://developer.apple.com/xcode/) with Swift 6**, even if you only use containers: `just install` always
  builds the VM tool (`emu-vm`) and the `emu land` window (`emu-confirm`) with Swift. Expect a download of several GB
  and a few minutes for the first build. `just install` first checks for missing tools and names them.
- Optional, for `just check`: `golangci-lint` and `shellcheck`.

On a Linux host there is no tarball and `just install` refuses to run. emu is a Go program, so you need Go 1.27 or newer
to build it there (CI builds it on Linux with `go build ./...`).

### For a route or command, however you installed emu

- **Docker** with buildx and compose, on a Linux host only, for the container route. macOS needs none.
- **`sudo`**, only for `emu vm install` and `emu vm uninstall`, which set up the macOS VM route's network filter. The
  Linux route needs none.
- **[`srt`](https://www.npmjs.com/package/@anthropic-ai/sandbox-runtime)** (`npm install -g
  @anthropic-ai/sandbox-runtime`, version 0.0.79 or newer), only for `emu lead` and `emu host`, where a lead agent's tool runs under
  it.
- **The session image**, a multi-GB download (a rough figure, not measured): see [Images](#images).
- **No npm on the host.** When `emu run` matches a host CLI's version, npm runs inside the build environment (a
  container of the image's Node, or the build VM), never on the host
  ([Matching the host's agent CLI versions](reference/cli-match.md)).

## Installing

Clone the repo and run `just install`. It builds the binaries and copies them into `~/.local/bin`, so the clone can live
anywhere. Put `~/.local/bin` on your `PATH`; `just install` warns if it isn't.

From a release tarball, unpack it and run `./emu install` in the unpacked directory. It does what `just install` does
after building: it copies the binaries into `~/.local/bin` and loads the reaper LaunchAgent. The binaries must stay
together, because emu finds `emu-vm`, `emu-confirm`, `emu-taskctl` and the `emu-precheck-*` helpers beside itself.
`./emu install --dry-run` shows the plan and changes nothing. The tarball is ad hoc signed and not notarized, so if
macOS blocks a binary that a browser downloaded, run `xattr -dr com.apple.quarantine` on the unpacked directory. There
is no Homebrew formula yet.

Run `emu install` from the directory that holds the binaries: an unpacked release, or `bin/` in a build. When emu
already runs from `~/.local/bin` it copies nothing. Either way it loads the `com.emu.reap` LaunchAgent again with the
`DOCKER_HOST`, `DOCKER_CONTEXT` and `EMU_*` settings of the shell it runs in. The LaunchAgent runs `emu reap` every 10
seconds, which stops any session that outlives its deadline.

Two things are shared by the whole machine, so two clones of emu share them:

- `just install` replaces the `com.emu.reap` LaunchAgent, whichever clone installed the old one.
- `emu build refresh` works on the shared image cache (macOS) or Docker daemon (Linux). It can replace an image another
  install still uses, which that install then rebuilds on its next session.

On macOS both VM routes need a Linux golden (`emu vm golden linux`), and the macOS VM route `emu vm install` once (it asks for sudo).

### Images

The session image (`emu:latest`) and the helper images (`emu-keyproxy`, `emu-mcpgw`, `emu-goproxy`) come from
`ghcr.io/jpease` when `image.pin` has an image for this build's sources. On macOS `emu vm golden linux` pulls them
into emu's image cache itself; `emu build` builds anything else (`--local`, changed sources, image extensions) in a
throwaway Linux VM, after which `emu vm golden linux` loads the new images. On Linux `emu build refresh` pulls them
into Docker, or builds them there. Run `emu build refresh` again after any update that changes `image/`: sessions
refuse an older image. `emu build all`, `emu build base` and `emu build NAME` cover the other cases.

What you get depends on what you installed:

- **A release (its tarball, or a build of its tag).** A release's images are published before it is tagged, and the
  tagged commit pins all five: the session image, the three helper images and the Linux guest image. `emu build
  refresh` and `emu vm golden linux` pull them and build nothing. The release workflow refuses a tag whose pins do not
  match its sources.
- **A build from `main` between releases.** The pins name what the last release published. An image whose sources
  changed since then is built locally: `emu build` says `no published image for this binary's ... assets; building
  ...` (in a build VM on macOS). `emu vm golden linux` refuses when the Linux guest's sources changed, until you build
  the guest image with `just linux-image OUT` and run `emu vm golden linux --file OUT/disk.tar.xz`
  ([Linux VM route](reference/linux-vm-route.md)).
- **The v0.5.0 tarball and earlier.** These were built before their images were pinned, so they behave like a build
  from `main`. The images are built locally, and the Linux golden needs a checkout for `just linux-image`. Use a later
  release.

## Upgrading from an emu with the container route on macOS

On macOS this emu runs every non-Apple session in a Linux VM and no longer uses Docker. It doesn't
migrate or import workspaces kept in Docker volumes. **Before upgrading, bring your work back with the earlier emu**:
run `emu import` (or `emu import --all`) in every repo with a container session, and land or push what you need.
Then upgrade and:

1. Run `emu vm golden linux`. If you use image extensions, run `emu build refresh` and then `emu vm golden linux`
   again. For the macOS VM route, also run `emu vm install` once (it asks for sudo).
2. Run `emu doctor`. It names any Docker volumes the earlier emu left, with the `docker volume rm` command that
   removes them once their work is back.

Design: D-512 ([DECISIONS.md](../DECISIONS.md)).

## Upgrading

```sh
git pull && just install && emu doctor
emu build refresh
```

`just install` replaces the binaries in `~/.local/bin` and reloads the reaper, which runs the installed copy, not the
one in your clone. `emu doctor` reports `binary of com.emu.reap` as MISSING when that copy differs from the `emu` that is
asking; `just install` fixes it. `emu build refresh` brings the container image up to date, because sessions refuse an
image built from other assets than the binary's.

After some upgrades you also need to run `emu vm golden linux`, `emu vm install`, `emu vm golden provision` or `emu host setup` again (if you set options).
[reference/upgrading.md](reference/upgrading.md) lists which, and how to recover a VM session that was killed before it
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

2. If you ran `emu vm install`, run `emu vm uninstall` (it asks for sudo). It removes `/etc/sudoers.d/emu-vm` and
   `/usr/local/libexec/emu-vm/vm-pf`, and is refused while vm-pf's pf rules are loaded (a macOS VM of emu's runs). Then delete
   the directory that `vm_dir` names in `~/.config/emu/policy.toml`. It holds `base.bundle`, the goldens, the Linux
   build bundle and any trial.
   `emu vm golden rm` never deletes the newest golden, so remove the directory itself.

3. Remove the LaunchAgent and the seven binaries (`emu`, `emu-vm`, `emu-confirm`, `emu-taskctl` and the three
   `emu-precheck-*`), and the `emu-keyproxy` and `emu-mcpgw` an older emu installed:

   ```sh
   just uninstall dry-run                    # lists them; just uninstall asks first, just uninstall yes does not
   just uninstall
   ```

   The logs in `~/Library/Logs` stay (`emu-reap.log`, `emu-watch.log`, `emu-schedule-*.log`, `emu-task-*.log`):
   `rm ~/Library/Logs/emu-*.log*`.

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

5. Delete the Keychain items and emu's directories (the defaults; `EMU_STATE`, `EMU_TMP` and `EMU_CONFIG` change them):

   ```sh
   key() { sed -nE 's/^DOTENV_PUBLIC_KEY[A-Za-z0-9_]*="?([0-9a-fA-F]+)"?.*/\1/p' "$1" | head -n 1; }
   # only if you ran emu secrets encrypt
   security delete-generic-password -s emu-dotenvx -a "env:$(key ~/.config/emu/env)"
   # only if the MCP token store is encrypted
   security delete-generic-password -s emu-dotenvx -a "mcp:$(key ~/.local/state/emu/mcp/tokens.env)"
   rm -r ~/.local/state/emu ~/.local/state/emu-host-shared ~/.cache/emu ~/.config/emu
   ```

   Run the Keychain commands first: each account is named after a key read from its file. A store made by an earlier
   emu uses the bare account `env` or `mcp` (`security delete-generic-password -s emu-dotenvx -a env`); another instance
   may still need that one. `~/.config/emu` holds your env file of provider keys, `policy.toml` and any image
   extensions under `images/`. `~/.local/state/emu` holds the records of workspaces,
   the sessions' archived transcripts, shared logins, MCP tokens and lead-agent profiles. `~/.local/state/emu-host-shared` (`EMU_HOST_STATE`) holds what
   every instance shares, on macOS the image cache (`images/`) among it. The branches `emu import` made live in your
   repos under `refs/agent/`: `git for-each-ref refs/agent` lists them and `git update-ref -d REF` deletes one.

emu didn't install Docker Desktop, `srt`, `dotenvx`, Go, `just` or Xcode, so they stay.

## Troubleshooting

`emu doctor` checks most of this and prints the fix for each failure.

- **`Docker is not running`** (Linux host). Start the Docker daemon and run the command again. On macOS emu never
  needs Docker.
- **`image emu:latest was built from other assets than this emu binary's`, or `image emu:latest not found`.** Run `emu
  build refresh` (on macOS then `emu vm golden linux`). It is the step after `just install` in [Upgrading](#upgrading).
- **`pulling ghcr.io/jpease/emu@sha256:... failed`.** Check your network. `emu build base --local` builds the images on
  your machine instead.
- **`vm_dir is not set in policy.toml`, or another `vm_dir` problem.** The macOS VM route needs `vm_dir`, `mem` and `cpus`
  as global keys in `~/.config/emu/policy.toml` (`emu policy init` writes a starter file). `vm_dir` must be an absolute
  path on APFS that you own, with mode 700, on a volume that keeps ownership. `chmod 700 DIR` fixes the mode. `emu vm
  doctor` names each problem ([apple.md](apple.md)).
- **A warning that `com.emu.reap` is not loaded, or no longer matches.** Run `emu install` (or `just install` in the clone). It loads the
  reaper with the Docker and `EMU_*` settings of the shell it runs in. The reaper's log is `~/Library/Logs/emu-reap.log`.
