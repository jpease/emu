# Installing, upgrading and uninstalling

The README has the short path: the release tarball or `just install`, then the Quickstart. This page has the full
requirements, what a second clone shares, the macOS migration from the container route, upgrading, uninstalling and
troubleshooting.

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

### Images

The session image (`emu:latest`) and the helper images (`emu-keyproxy`, `emu-mcpgw`, `emu-goproxy`) come from
`ghcr.io/jpease` when `image.pin` has an image for this build's sources. On macOS `emu vm golden linux` pulls them
into emu's image cache itself; `emu build` builds anything else (`--local`, changed sources, image extensions) in a
throwaway Linux VM, after which `emu vm golden linux` loads the new images. On Linux `emu build refresh` pulls them
into Docker, or builds them there. Run `emu build refresh` again after any update that changes `image/`: sessions
refuse an older image. `emu build all`, `emu build base` and `emu build NAME` cover the other cases.

## Upgrading from an emu with the container route on macOS

On macOS this emu runs every non-Apple session in a Linux VM and no longer uses Docker (DECISIONS D-512). It doesn't
migrate or import workspaces kept in Docker volumes. **Before upgrading, bring your work back with the earlier emu**:
run `emu import` (or `emu import --all`) in every repo with a container session, and land or push what you need.
Then upgrade and:

1. Delete any `linux_route = ...` line from `~/.config/emu/policy.toml`; this emu refuses the key.
2. Run `sudo emu vm install` (once) and `emu vm golden linux`, then `emu build refresh` if you use image extensions.
3. Run `emu doctor`. It names any Docker volumes the earlier emu left, with the `docker volume rm` command that
   removes them once their work is back.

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
[reference.md](reference.md#upgrading) lists which, and how to recover a VM session that was killed before it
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
  doctor` names each problem ([apple.md](apple.md)).
- **A warning that `com.emu.reap` is not loaded, or no longer matches.** Run `emu install` (or `just install` in the clone). It loads the
  reaper with the Docker and `EMU_*` settings of the shell it runs in. The reaper's log is `~/Library/Logs/emu-reap.log`.
