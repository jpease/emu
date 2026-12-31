# Resource limits

Limits on a session's processes, time and disk. The summary is in the [security model](../security.md#model).

## Processes, memory and time

### Container

The session container runs with:

- a read-only root filesystem, `--cap-drop ALL`, `no-new-privileges`, uid 1000;
- `/tmp` as a 1g tmpfs;
- `--memory/--memory-swap 6g`, `--cpus 3`, `--pids-limit 2048`;
- on a Linux host, `--cpuset-cpus` with the 3 daemon cores that running sessions use least, so `nproc` reports 3.

On a Linux host whose Docker engine has fewer CPUs than `cpus`, sessions, verify runs and helper containers get
`--cpus` lowered to the engine's count, as Docker refuses more. `emu run` and verify runs print a note with the new
value, and the session reports it in `EMU_CPUS`.

On macOS the session container runs inside its Linux VM with the same hardening and no Docker socket. The VM's memory
and CPU count (`mem`, 3 CPUs by default) are the limits, and `emu-vm` enforces the deadline and the disk floor there.
The deadline counts only the time the Mac is awake, in `emu run` and in `emu-vm` alike.

#### Container runtime

On a Linux host, containers run in the Docker daemon's default runtime, which is `runc` unless you changed it. They
then share the host's kernel. The global policy key `container_runtime` names another one that you registered with the
daemon, such as gVisor's `runsc`, which puts a kernel of its own between the container and the host's:

```toml
container_runtime = "runsc"
```

- It applies to session containers, verify runs, the start's egress self-check and helper containers.
- It does not apply to the proxy, the registry proxy, a session's key forwarder and MCP gateway, image builds, and the
  helper that measures Docker's free disk. Those run emu's own programs or your build files.
- `emu run` and verify runs refuse a runtime that `docker info` does not list. `emu doctor` names the runtime sessions
  use.
- A changed key runs `verify` again for commits that already have a result.
- emu's tests run no sandboxed runtime. Whether a repo's toolchain works in one, how much slower its builds are, and
  what the limits above do in it are not measured. Try it on one repo first.
- macOS ignores the key: each session has a VM of its own there.

#### Memory budget

On a Linux host, session containers and verify runs share one memory budget, over every emu instance. It is the memory
of the Docker engine (`docker info`'s `MemTotal`, rounded up to whole GiB) minus 2 GiB. The 2 GiB are for the host,
emu's proxy and sidecars, and the helper containers. There is no setting for it.

- A container counts its whole `--memory`, rounded up to whole GiB. At the default of 6 GiB an 8 GB host runs one session
  at a time and a 16 GB host two.
- A session over the budget is refused with `container memory budget reached`, naming the holders and their sizes.
  `emu run --wait` queues it until one ends.
- A session larger than the whole budget can never start, so it is refused even with `--wait`. Lower `mem`.
- A verify run never waits. Over the budget it is reported as not run.
- Each holds a locked file under `$EMU_HOST_STATE/containers/slots/`. When `emu run` is killed, the session's watcher
  keeps the lock until the container has ended.
- When a verify run's `emu` is killed, its memory counts as free at once, though its container runs until its deadline.

[`emu ls`](workspaces.md#capacity) shows the budget and its holders as `container_mem`. On macOS the limit is
[`vm_mem`](linux-vm-route.md#slots-and-the-memory-cap).

#### Helper containers

Helper containers (seed, include, context, export, status, size, clean, sync, outbox, home_seed, the listing of changes in HOME and the clone) have no
network and the same hardening, with `--init`, `--memory/--memory-swap 6g`, `--cpus 2` and `--pids-limit 512`. They
carry labels `emu=1` and `emu.deadline` but no slug label.

- The host stops a helper after 10 minutes (the label adds a grace minute), and the command fails naming the stop.
- `emu reap` stops a helper whose `emu` died.
- Helpers mount no writable host path. Export streams the bundle over stdout, and the host writes it under the size
  limit.

#### Timeout

`emu run` stops the container at `--timeout` and records the deadline as label `emu.deadline` (Unix seconds). The limit
counts from the end of planning, after any image build, so it includes the few seconds of network setup.

`emu run`, `emu watch` and `emu reap` all count the limit while the host is awake, so a session on a Linux host that was
suspended ends that much later by the time of day. For this, containers and networks also carry label
`emu.awakedeadline`, the deadline on the host's monotonic clock with the boot's id. After a reboot, or for a container
of an older emu without that label, `emu watch` and `emu reap` go by the time of day in `emu.deadline`.

A detached `emu watch` per session takes over when `emu run` exits, even by SIGKILL. It enforces the deadline and the
`--min-free` floor until the container ends, then removes the container's sidecars and network.

`--idle-timeout` ends a session whose tool writes nothing for that long. It is off for a one-off run and 20m for a
schedule tick's run. Only `emu run` enforces it. Once `emu run` is killed, only `--timeout` still holds, enforced by
`emu watch` and then `emu reap`.

#### Backstop

`just install` installs the LaunchAgent `com.emu.reap`, which runs every 10s and logs to `~/Library/Logs/emu-reap.log`.
It stops containers past their deadline, so a session ends within about 20 s of it even without the watcher. To remove
it:
`launchctl bootout gui/$(id -u)/com.emu.reap; rm ~/Library/LaunchAgents/com.emu.reap.plist`.

### Non-interactive runs

When stdin is not a TTY, the container still gets `-i`. Give non-interactive runs `</dev/null` if the tool might wait on
stdin.

## Disk space

### Disk

Volumes and the agent's home have no size limit. Instead, `emu run` keeps a free-space floor (`--min-free`, default 10g)
on the disk the session writes to:

- On a Linux host: Docker's disk (the filesystem holding every volume).
- On the VM routes (macOS): `vm_dir`'s volume (the clone) and the state directory's volume (the store). `emu-vm` also
  stops the VM below the floor. A Docker session's images, containers and build cache live in the clone, so they count
  too.

#### Enforcement

A session starts only when the disk holds the floor plus 4 GiB for each live session and 4 GiB for itself. With the
default floor and two live sessions that is 22 GiB. The refusal names the free space, the floor and the number of live
sessions.

- The live sessions are those of the same route family and emu instance: containers on a Linux host, VMs on macOS.
  Running provision, doctor and verify VMs count too.
- On the VM routes both volumes must hold that much.
- The 4 GiB is checked at the start alone. It is no quota: a session may write more.
- A verify run and a build VM need only the floor.

Once a session or a verify run has started, a 1-second poll kills it when free space drops below the floor, whatever
filled the disk. A verify run killed this way is reported as not run.

A runaway write overshoots the floor until the kill lands. A 600 MB/s `dd` in a container went about 3 GB past it. A
write can also finish first, because the kill stalls while the VM flushes a big write. The container session still ends
with status 137 and a message, never 0.

#### After `emu run` dies

A container session carries its floor as label `emu.minfree` (bytes), and `emu reap` stops labelled containers while
Docker's free space is below it. A macOS VM keeps its floor and deadline in `emu-vm`, which outlives `emu run`.

#### Measuring free space

On the container route the reading is `df` through the proxy container, or, when that fails, through a network-less
helper that mounts the proxy log volume read-only. Each call is time-limited.

- On either route, a session whose free space stays unmeasured for 30 seconds is treated as below the floor and killed.
- `emu reap` does the same when neither probe answers, after stopping sessions past their deadline.
- `emu down` and `emu reload` say how many sessions are live and that their floor is measured through the helper
  meanwhile.

#### Import size

`emu import` refuses an export bundle larger than half the free space above 10g on the smaller of the temp and repo
volumes. The bundle and the pack fetched from it each take its size.

`emu import` also bounds what the host does with the bundle:

- It fetches into a quarantine object directory inside the repository and moves the pack in only when the import goes
  ahead. A blocked or refused import keeps nothing.
- It lists new blobs over 50 MiB inflated under `LARGE FILES`, read from object headers and never inflated.
- It refuses a branch that adds a file over 256 MiB inflated, naming the file and its size, because the
  hidden-character scan cannot run on it. Delete the file or add it to `.gitignore`.
- It refuses when the new blobs together inflate to more than the bundle's free-space budget. `--accept-risky` does not
  lift that.
- Each host-side git command and the secret scan is killed after 5 minutes. A timed-out scan is a failed scan, which
  blocks.

#### Other caps

- `emu review --branch` streams the diff to the pager through the sanitizer, killing git only after 5 minutes without
  output. It caps the reverted-paths section and JSON arrays.
- `emu diff` takes at most 8 MiB and one minute. Its git runs under the session's own memory, CPU and process limits.
- A tracked `project.yml` is read only as a regular file of at most 1 MiB, never through a symlink.
- The registry proxy's cache (`$EMU_STATE/gomod`) is on the host's disk, apart from Docker's. It holds at most 10 GiB,
  downloads in progress included, so parallel downloads cannot grow it past that.
