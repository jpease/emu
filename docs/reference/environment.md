# Environment, watchers and shell

This page covers shell completion, the one-session-per-repo rule, session watchers and `emu reap`, how the
binary is built and the variables that change it, the environment and resources a session gets, and previewing a
session's port.

Contents:

- [Shell completion](#shell-completion)
- [One session per repo](#one-session-per-repo)
- [Session watchers](#session-watchers)
- [Implementation and environment](#implementation-and-environment)
- [Session environment and resources](#session-environment-and-resources)
- [Previewing a session's port](#previewing-a-sessions-port)

## Shell completion

`emu completion zsh|fish` prints a static completion script. It is generated from the command table `emu` parses its
command line with, so it offers exactly the commands, flags and values `emu` accepts (`--net llm|dev`, the tool
names). It never queries Docker at Tab time. Install it once and regenerate it after upgrading `emu`:

```sh
emu completion zsh > ~/.zfunc/_emu                        # ~/.zfunc must be in fpath before compinit
emu completion fish > ~/.config/fish/completions/emu.fish
```

## One session per repo

One session runs per repo at a time. A second `emu run`, `emu run --fresh` or `emu rm` on a repo whose workspace is
in use exits with an error and deletes nothing. In use means either:

- a running container labelled with the repo's slug, or
- a held per-repo lock (`$EMU_TMP/locks/<slug>.lock`, a `flock` the kernel drops when the `emu` process dies).

Different repos run at the same time on the container route.

## Session watchers

`emu run` starts a detached `emu watch` process for each container session. The watcher waits for `emu run` to exit
and runs no docker command meanwhile. If `emu run` exits before the container ends, the watcher enforces the
session's deadline and `--min-free` floor until the container ends, then removes its sidecars and network. It also
takes over when `emu run` could not remove the container, as after a Docker restart.

Its stderr is appended to `~/Library/Logs/emu-watch.log`. A watcher exits when its session ends. To list the running
ones:

```sh
pgrep -fl 'emu watch'
```

A watcher still listed after its session's container is gone is a bug; check `emu-watch.log` and report it.

`emu reap` (every 10 s; on macOS the LaunchAgent `just install` loads runs it) cleans up what ended sessions and runs
leave behind:

- It stops overdue containers that have no watcher left (past their `--timeout` deadline), and containers whose
  `--min-free` floor is above Docker's free disk space.
- It removes any orphan key forwarder: an `emu.session` container whose session container is gone or has ended.
- It removes the networks sessions and verify runs left, as `emu run` also does when it starts:
  - a network carrying a deadline (`<session>-net`, `-keysnet`, `-mcpnet`, a verify run's) once it is a minute past
    it and holds nothing but the proxy, the Go module proxy and the session's own sidecars;
  - before the deadline, a `<session>-keysnet` or `<session>-mcpnet` whose `<session>-net` is gone and that holds no
    container but the proxy and the Go module proxy. `emu run` removes those two before `<session>-net`, so its
    session is over; one is left when its removal failed, and it would hold a /28 of its pool until the deadline.
- It removes a verify run's sibling stage (`$EMU_STATE/siblings/emu-verify-…`) whose container is gone, as a killed
  `emu verify` leaves. A stage under ten minutes old, or whose container exists, is kept.
- On the macOS VM route it deletes a stray scratch bundle in `vm_dir` (`verify-PID.bundle`, `provision-PID.bundle`,
  `doctor-PID.bundle`, and `linux-PID.bundle` from `emu vm golden linux`) once the process named in it is gone and
  its VM's lock is free. It also deletes clones whose export was recorded, and unloads the vm-pf rules when no macOS VM
  of any instance runs ([Listing and cleanup](../apple.md#listing-and-cleanup)).
- It touches only the containers and networks of its own emu instance (a hash of `$EMU_STATE` in their `emu.instance`
  label) and those with no such label.
- A run starts no `docker` or `sudo` command unless a marker (`reap/active` in `$EMU_STATE`, `vm/pf.loaded` in
  `$EMU_HOST_STATE`) says an emu process may have made something it acts on, and looks anyway once a day (see
  **reap** under [Signals, environment and cleanup](../guides/scheduled-runs.md#signals-environment-and-cleanup)).

## Implementation and environment

The host CLI is one Go binary (`cmd/emu`, logic in the packages under `internal/`). Only the scripts in `vm/host/`
are shell: the root-owned pf helper `vm-pf`, its installer and the guest's scripts.

The binary embeds `compose.yaml`, `image/`, `proxy/`, `vm/host/` and the key forwarder's sources. It writes them to
`~/.local/state/emu/assets/<digest>/` when a command needs them, so a copy of `bin/emu` runs from anywhere.
`emu version` prints the module version, the commit the binary was built from (`-dirty` when the tree had uncommitted
changes) and the asset digest, the name of that directory. Each extraction removes other digests' directories that no
process holds; a running emu of another build keeps its directory until it exits.

Docker volumes, networks and labels (`emu-*`, `emu.*`) and environment variables (`EMU_*`) all use the `emu` name.

### A second emu instance (`EMU_INSTANCE`)

`EMU_INSTANCE=NAME` (1 to 20 lowercase letters and digits) runs a second emu on the same Docker daemon that never
touches the first, the default instance, or is touched by it. The integration tests use it (`just integration` runs
them as instance `it`, and on a Linux host half of them at the same time as `it2`). With it unset, every name and default below stays what it has always been.

- Its proxy stack is compose project `emu-NAME`: containers `emu-NAME-proxy` and `emu-NAME-goproxy`, networks
  `emu-NAME-egress` and `emu-NAME-goproxy-net`, volume `emu-NAME-proxy-log`. Its workspace volumes are
  `emu-NAME-ws-<slug>` and `emu-NAME-home-<slug>`. Sessions still reach the proxies as `emu-proxy` and `emu-goproxy`.
- Its images are `emu-NAME.emu:latest` (the default `EMU_IMAGE`), `emu-NAME.emu-keyproxy`, `emu-NAME.emu-mcpgw`,
  `emu-NAME.emu-goproxy` and `emu-NAME.emu-<extension>:latest`.
- Everything it creates carries the label `emu.instance.name=NAME`. Its `emu reap`, network sweep, `emu ls`, workspace
  list and live-session counts see only objects with that label; the default instance's see none of them.
- `EMU_STATE`, `EMU_CONFIG` and `EMU_TMP` default to `~/.local/state/emu-NAME`, `~/.config/emu-NAME` and
  `~/.cache/emu-NAME`.
- `EMU_HOST_STATE` (default `~/.local/state/emu-host-shared`) is the same for every instance. It holds the two macOS VM
  slots, the four Linux VM slots (`vm/linux-slots/`), the vm-pf lock and the marker that the vm-pf rules may be loaded
  (`vm/`), and the machine cap's slots
  (`machine/slots/`), because the two-VM limit, the macOS slots' MACs, the pf anchor and the machine are the host's. A named
  instance's VM takes one of the host's two slots, its tasks and ticks count against every instance's machine cap, and
  no instance unloads the rules while any instance's VM runs.
- Every command refuses to run until `EMU_PORT_BASE`, `EMU_NET_POOL_LLM`, `EMU_NET_POOL_DEV` and `EMU_NET_POOL_MCP`
  are set and clear of the default instance's ports (3128-3248) and pools (`172.30.64.0/18`, `172.30.128.0/18`,
  `172.30.192.0/18`). The refusal names each setting at fault and suggests values, such as `EMU_PORT_BASE=4128` and
  pools in `172.31.0.0/16`.
- The reaper's LaunchAgent serves the default instance only, and `emu install` refuses with `EMU_INSTANCE` set. A
  named instance runs `emu reap` itself; `emu down` stops its proxy stack.

#### Deleting an instance (`emu down --purge`)

`EMU_INSTANCE=NAME emu down --purge` stops the instance's proxy and deletes its Docker objects. It lists them, then asks.
It needs a person at a terminal; no flag answers for you, and `--no-input` or a missing terminal refuses. It needs none
of the port and pool settings above.

- **What goes:** containers, networks and volumes labelled `emu.instance.name=NAME`, and those of the compose project
  `emu-NAME` whose name starts with `emu-NAME-`; images named `emu-NAME.*`, labelled or not, and images with the label. An
  image that also has another name keeps that one. Instance `w11` never matches `w110`.
- **What does not go:** an object that only has a name like the instance's; an image or volume with the label and
  another instance's name.
- **Refused:** without `EMU_INSTANCE` (it never deletes the default instance's objects), and while the instance is in use:
  a container of its own that has not ended, a session's network that `emu reap` would not remove yet, a VM, or
  another emu command on one of its workspaces. The refusal names what it found.
- **What stays:** a workspace volume with commits or changes `emu import` has not brought back, one whose work cannot be
  measured (its repo has moved, or the instance's image is gone), and a quarantined one, each with its HOME volume and
  the image that reads it. The output names them with the reason, and the `docker volume rm` that deletes them anyway.
- **Directories:** the instance's `EMU_STATE`, `EMU_CONFIG` and `EMU_TMP` are named and left in place. They hold VM
  workspaces, session records and transcripts.
- **An unreadable policy**, such as one holding a key a newer emu dropped, does not stop the purge. VMs of the instance
  are then neither checked nor stopped, and the output says so.

Design: D-187, D-189, D-567 ([DECISIONS.md](../../DECISIONS.md)).

### Building through a buildx builder (`BUILDX_BUILDER`)

`docker build` uses the builder `BUILDX_BUILDER` names, for `emu build` and for the helper images alike. When it is
set, emu adds `--load`, which a builder on the docker-container driver needs to put the image in the local store,
where sessions run it. With it unset the build is unchanged.

## Session environment and resources

Every container session sets these variables. Neither the host environment nor policy `env` can override them.

| Variable | Value |
|---|---|
| `EMU_SESSION` | `1`, the stable marker that the process runs in an emu session |
| `EMU_TOOL` | `claude`, `codex`, `gemini`, `omp` or `shell` |
| `EMU_NET` | `llm` or `dev` |
| `EMU_CPUS` | the `--cpus` value |
| `EMU_MEM_BYTES` | the `--mem` cap in bytes |
| `EMU_ROUTE` | `container` |
| `EMU_CONTEXT` | `/emu-context` (`/private/var/emu-context` on the macOS VM driver) |
| `EMU_PRECHECK` | the import pre-check helper: `/emu-precheck/emu-precheck` (`/private/var/emu-precheck/emu-precheck` on the macOS VM driver) |

`EMU_CONTEXT` is always set, since every session gets the guide there (`emu-guide.md`). `EMU_PRECHECK` is set only when the session has the helper ([Import pre-check in the session](review.md#import-pre-check-in-the-session)).

On a Linux host a container session is pinned to as many of the Docker daemon's cores as `--cpus` rounded up (`--cpuset-cpus`), next to its `--cpus` quota. Tools that read the CPU affinity report that count: `nproc`, Python's `os.process_cpu_count()` and `len(os.sched_getaffinity(0))`, Node's `os.availableParallelism()`, Rust's `available_parallelism()`. With `--cpus 3` they report 3. With `--cpus 2.5` they report 3, and the quota still holds the session to 2.5 CPUs.

- emu reads the VM's core count (`docker info`) and the sets of the running emu containers (label `emu.cpuset`) at each start, and picks the cores they use least, lowest first. Two concurrent sessions get different cores while the VM has enough. When it runs out, sessions share the least-used cores, and each session's quota still bounds its use.
- Task sessions and the verify container of `emu import` get a set the same way. Helper containers do not.
- When `--cpus` rounded up is the VM's core count or more, the session gets no set and `nproc` reports all the VM's cores. emu prints a note saying so.
- Python's `os.cpu_count()`, Node's `os.cpus()` and psutil's `cpu_count()` ignore the set and report the VM's cores. pytest-xdist's `-n auto` uses psutil when psutil is installed. Give such tools the count from `EMU_CPUS` instead, for example `pytest -n "$EMU_CPUS"` (round it down first when `--cpus` is fractional).

On a Linux host `/proc/meminfo` reports the host's memory, and in a Linux VM the VM's, not the session's memory cap. To size parallel work, read `EMU_CPUS`, `EMU_MEM_BYTES` or the cgroup files (`/sys/fs/cgroup/memory.max`, `cpu.max`).

A macOS VM session sets the same variables after the repo's policy `env`, with `EMU_ROUTE=vm` and the VM's vCPUs and memory. There `sysctl hw.ncpu` and `hw.memsize` report the same values. `--shm` does not apply to it.

`--shm` sets the size of `/dev/shm` (policy key `shm`, same size syntax as `--mem`, default `1g`). Docker's 64 MB default crashes Chromium tabs on non-trivial pages. The tmpfs counts against the `--mem` cap. One headless Chromium with a few pages fits in the default; raise it for several parallel browsers.

The container drops all capabilities, sets `no-new-privileges` and runs as a non-root user, so Chromium's own sandbox (user namespaces, setuid helper) can't start. Run Chromium with `--no-sandbox` (Playwright: `chromiumSandbox: false`, or launch arg `--no-sandbox`).

The container is the boundary: no capabilities, read-only root, egress-filtered network, non-root user. Chromium's sandbox would only add a second wall around content the container already isolates from the host. emu ships no custom seccomp profile.

## Previewing a session's port

`--publish` lets you open a server that runs in the session, such as a dev server, in your browser on the host.

```sh
emu run --publish 3000 shell   # in the session: python3 -m http.server 3000
# ==> previews: http://127.0.0.2:3000 (pages the agent controls: open them in a separate browser profile)
```

- `--publish PORT` (repeatable, 1-65535, each once) publishes the session's port. The repo-only policy key `publish = [3000]` does the same at every run, and the flag adds to it.
- The port appears at the same port number on the session's own loopback address, `127.0.0.N` with N from 2, and on no other host address: never `127.0.0.1`/`localhost`, never `0.0.0.0`.
- Publishing is inbound only and opens no egress. The risk is the browser loading pages the agent wrote. Their own address keeps them out of `localhost`'s cookie jar. A separate browser profile keeps them away from your logins and from other services on loopback.
- Each live session that publishes gets its own address; a concurrent one (another repo) gets the next. A `flock` on `$EMU_TMP/locks/publish-127.0.0.N` holds the address for the length of `emu run`, and the kernel drops it when `emu run` ends or dies. An address where one of the ports is already in use is skipped, with a note.
- macOS configures only `127.0.0.1` on `lo0`. When the session's address is missing, `emu run` stops before seeding and names the command that adds it, for example `sudo ifconfig lo0 alias 127.0.0.2 up`. You need one address per concurrent publishing session, and the alias lasts until reboot. emu never falls back to another address.
- **macOS VM route:** the session's tunnel ssh adds `-L 127.0.0.N:PORT:127.0.0.1:PORT`, so the forward ends when the tunnel closes as the tool exits.
  - The guest ports emu's own tunnel uses are refused, whatever the source, with a message naming the port's use: `3128` (the proxy), `3129` (the key forwarder that holds a forwarded tool's key), `3130` (the MCP gateway that holds the MCP tokens), `3131` (the Go module proxy, on dev) and `3132` (its image route, a Linux VM's Docker engine's registry mirror).
  - Publishing one would let host processes reach the proxy, spend the held key or use the MCP tokens.
- **Docker route (exec relay):** `emu run` itself listens on `127.0.0.N:PORT` for each port. It relays every accepted connection with `docker exec -i <container> /usr/bin/socat -t 30 - TCP:127.0.0.1:PORT`, so a relay reaches only the session's own port and the `--internal` network stays closed.
  - A reply may start up to 30 s after the client has stopped sending.
  - At most 64 connections per port are relayed at once; one more is closed unserved.
  - The listeners close when the session ends.
  - Each new connection costs about 26 ms (one `docker exec`). An open connection, such as a dev server's HMR (hot module reload) WebSocket, adds about 1 ms.
- `emu policy show` lists the repo's ports as `publish ... # policy [repo]`.
