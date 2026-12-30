# Environment, watchers and shell

This page covers shell completion, the one-session-per-workspace rule, session watchers and `emu reap`, how the
binary is built and the variables that change it, the environment and resources a session gets, and previewing a
session's port.

Contents:

- [Shell completion](#shell-completion)
- [One session per workspace](#one-session-per-workspace)
- [Session watchers](#session-watchers)
- [Implementation and environment](#implementation-and-environment)
- [Session environment and resources](#session-environment-and-resources)
- [Previewing a session's port](#previewing-a-sessions-port)

## Shell completion

`emu completion zsh|fish` prints a static completion script offering exactly the commands, flags and values `emu`
accepts. The [advanced commands](commands.md#advanced-commands) are a group of their own in zsh and start with
`advanced:` in fish. It never queries Docker at Tab time. Regenerate it after upgrading `emu`:

```sh
emu completion zsh > ~/.zfunc/_emu                        # ~/.zfunc must be in fpath before compinit
emu completion fish > ~/.config/fish/completions/emu.fish
```

## One session per workspace

One session runs in a workspace at a time. `emu run --fresh` or `emu rm` on a workspace in use exits with an error and
deletes nothing. A second `emu run` offers [a workspace of its own](running.md#a-second-session-on-one-repo) at a
terminal and refuses elsewhere. In use means a running container labelled with the workspace's slug, or a held lock (`$EMU_TMP/locks/<slug>.lock`, a `flock` the kernel drops when the `emu` process dies). Different repos run at the same time on the container route.

## Session watchers

`emu run` starts a detached `emu watch` process for each container session. If `emu run` exits before the container
ends, the watcher enforces the session's deadline and `--min-free` floor, then removes its sidecars and network. It also
takes over when `emu run` could not remove the container, as after a Docker restart. It logs to
`~/Library/Logs/emu-watch.log` and exits when its session ends. To list the running ones:

```sh
pgrep -fl 'emu watch'
```

A watcher still listed after its session's container is gone is a bug; check `emu-watch.log` and report it.

`emu reap` cleans up what ended sessions and runs leave behind. On macOS, where the LaunchAgent `just install` loads
runs it every 10 s:

- Linux and macOS VM clones whose export was recorded, or whose session was killed before the workspace went in;
- the state a proxy VM's killed supervisor left;
- stray scratch bundles in `vm_dir` (once their process is gone and their VM's lock is free);
- the vm-pf rules when no macOS VM of any instance runs ([Listing and cleanup](../apple.md#listing-and-cleanup)), and
  the repo hosts of a macOS VM slot that no VM holds.

On a Linux host:

- containers past their `--timeout` deadline with no watcher left, or whose `--min-free` floor is above Docker's free
  disk space;
- orphan key forwarders, whose session container is gone or has ended;
- session and verify-run networks, as `emu run` also does at start: one a minute past its deadline that holds only the
  proxy, the Go module proxy and the session's sidecars, or a leftover `<session>-keysnet` or `<session>-mcpnet` whose
  `<session>-net` is gone and that holds no container but the proxy and the Go module proxy;
- a killed `emu verify`'s sibling stage (`$EMU_STATE/siblings/emu-verify-…`), unless under ten minutes old or its
  container exists.

There it touches only containers and networks of its own emu instance (a hash of `$EMU_STATE` in their `emu.instance`
label) and those with no such label. With Docker not answering it exits 0, and warns once that no session is checked if
`DOCKER_HOST` or `DOCKER_CONTEXT` is set. It looks only if an emu process may have made something it acts on:

- Before creating a helper, session or verify container, session network or verify stage, a process opens
  `$EMU_STATE/reap/active` and holds a lock on it until it exits. The kernel drops the lock when the process is killed.
- With no such file a run returns before its first `docker` call and writes no assets.
- With one, it keeps the file while anything is listed, and removes it once nothing holds the lock, every listing is
  empty and a run first saw it unheld a minute ago (`$EMU_STATE/reap/quiet`).
- A run holding the lock for a minute ends, so a hung Docker cannot block session starts.
- A run also looks once a day regardless, and keeps a file of its own if it finds anything.
  `$EMU_STATE/reap/swept` records when, once Docker answered and every listing succeeded.
- Deleting these files by hand makes runs skip their look until the next daily one.

## Implementation and environment

The host CLI is one Go binary (`cmd/emu`, `internal/`). Only the scripts in `vm/host/` are shell: the root-owned pf
helper `vm-pf`, its installer and the guest's scripts.

The binary embeds its assets (`compose.yaml`, `image/`, `proxy/`, `vm/host/`, the key forwarder's sources) and writes
them to `~/.local/state/emu/assets/<digest>/` when needed, so a copy of `bin/emu` runs from anywhere. `emu version`
prints the module version, the build commit (`-dirty` when the tree had uncommitted changes) and the asset digest.
Each extraction removes other digests' directories that no process holds.

Docker volumes, networks and labels (`emu-*`, `emu.*`) and environment variables (`EMU_*`) all use the `emu` name.

### A second emu instance (`EMU_INSTANCE`)

`EMU_INSTANCE=NAME` (1 to 20 lowercase letters and digits) runs a second emu on the same Docker daemon. It and the
default instance never touch each other. Unset, every name and default stays as documented. The integration tests use
it.

| What | Named instance |
|---|---|
| Proxy stack | compose project `emu-NAME`: containers `emu-NAME-proxy`, `emu-NAME-goproxy`; networks `emu-NAME-egress`, `emu-NAME-goproxy-net`; volume `emu-NAME-proxy-log`. Sessions still reach `emu-proxy` and `emu-goproxy`. |
| Workspace volumes | `emu-NAME-ws-<slug>`, `emu-NAME-home-<slug>` |
| Images | `emu-NAME.emu:latest` (default `EMU_IMAGE`), `emu-NAME.emu-keyproxy`, `.emu-mcpgw`, `.emu-goproxy`, `.emu-<extension>:latest` |
| Label on everything it creates | `emu.instance.name=NAME`; its reap, network sweep, `emu ls`, workspace list and live-session counts see only these |
| `EMU_STATE`, `EMU_CONFIG`, `EMU_TMP` | default `~/.local/state/emu-NAME`, `~/.config/emu-NAME`, `~/.cache/emu-NAME` |
| VM images (`vm_dir`) | default `~/.local/share/emu-NAME/vm` |

- `EMU_HOST_STATE` (default `~/.local/state/emu-host-shared`) is shared by every instance, because its limits are the
  host's: the two macOS VM slots, eight Linux VM slots (`vm/linux-slots/`), vm-pf lock and loaded marker (`vm/`), the
  containers' memory budget on a Linux host (`containers/slots/`) and machine cap slots (`machine/slots/`). A named
  instance's macOS VM takes one of the two slots, its tasks and ticks count against every instance's machine cap, and no
  instance unloads the pf rules while any instance's VM runs.
- Every command refuses to run until `EMU_PORT_BASE`, `EMU_NET_POOL_LLM`, `EMU_NET_POOL_DEV` and `EMU_NET_POOL_MCP` are
  set and clear of the default instance's ports (3128-3150) and pools (`172.30.64.0/18`, `172.30.128.0/18`,
  `172.30.192.0/18`). The refusal names each setting at fault and suggests values, such as `EMU_PORT_BASE=4128` and pools
  in `172.31.0.0/16`.
- The reaper's LaunchAgent serves the default instance only, and on macOS `emu install` refuses with `EMU_INSTANCE` set.
  A named instance runs `emu reap` itself; `emu down` stops its proxy stack.

#### Deleting an instance (`emu down --purge`)

`EMU_INSTANCE=NAME emu down --purge` stops the instance's proxy and deletes its Docker objects. It lists them, then asks.
It needs a person at a terminal: no flag answers for you, and `--no-input` or a missing terminal refuses. It needs none
of the port and pool settings above.

- **What goes:** containers, networks and volumes labelled `emu.instance.name=NAME`, and those of compose project
  `emu-NAME` named `emu-NAME-*`; images named `emu-NAME.*` or carrying the label (one with another name keeps that
  name). Instance `w11` never matches `w110`.
- **What does not go:** an object that only has a name like the instance's; an image or volume with the label and another
  instance's name.
- **Refused:** without `EMU_INSTANCE`, and while the instance is in use (an unended container, a session network
  `emu reap` would not remove yet, a VM, or another emu command on one of its workspaces). The refusal names what it
  found.
- **What stays:** a workspace volume with unimported commits or changes, one whose work cannot be measured (repo moved, or
  the instance's image gone), and a quarantined one, each with its HOME volume and the image that reads it. The output
  names them with the reason and the `docker volume rm` that deletes them anyway.
- **Directories:** `EMU_STATE`, `EMU_CONFIG`, `EMU_TMP` and the VM images' `vm_dir` are named and left in place.
  `EMU_STATE` holds VM workspaces, session records and transcripts.
- An unreadable policy (such as a key a newer emu dropped) does not stop the purge. The instance's VMs are then neither
  checked nor stopped, and the output says so.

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

A `dev` session also has `EMU_GITHUB_URL`, the address that stands in for `https://github.com` in a download
([GitHub](allowlist.md#github)).

On every route a session also gets the host's `COLORTERM` when it is `truecolor` or `24bit`, so a tool shows true colour
as it does on the host. Any other value is left out. A `COLORTERM` in the repo's policy `env` replaces it.

`EMU_CONTEXT` is always set, since every session gets the guide there (`emu-guide.md`). `EMU_PRECHECK` is set only when the session has the helper ([Import pre-check in the session](review.md#import-pre-check-in-the-session)).

On a Linux host a container session is pinned (`--cpuset-cpus`) to `--cpus` rounded up cores, and the `--cpus` quota
still applies. So `nproc` and other affinity-based counts (Python's `os.process_cpu_count()`, Node's
`os.availableParallelism()`, Rust's `available_parallelism()`) report 3 for `--cpus 3` or `2.5`.

- emu picks the cores running emu sessions use least, so concurrent sessions get different cores while the VM has enough,
  and otherwise share them. Task sessions and `emu import`'s verify container do the same; helper containers do not.
- When `--cpus` rounded up is the VM's core count or more, there is no pinning, `nproc` reports all cores and emu says so.
- Python's `os.cpu_count()`, Node's `os.cpus()`, psutil's `cpu_count()` and so pytest-xdist's `-n auto` (with psutil)
  ignore the pinning. Pass them `EMU_CPUS`, for example `pytest -n "$EMU_CPUS"` (round down a fractional `--cpus`).

On a Linux host `/proc/meminfo` reports the host's (in a Linux VM, the VM's) memory. It does not report the session's cap. To size parallel work, read
`EMU_CPUS`, `EMU_MEM_BYTES` or the cgroup files (`/sys/fs/cgroup/memory.max`, `cpu.max`).

A macOS VM session sets the same variables after the repo's policy `env`, with `EMU_ROUTE=vm` and the VM's vCPUs and
memory, which `sysctl hw.ncpu` and `hw.memsize` also report.

`--shm` sets the size of `/dev/shm` (policy key `shm`, same size syntax as `--mem`, default `1g`; not on the macOS VM
route). Docker's 64 MB default crashes Chromium tabs. The tmpfs counts against `--mem`. One headless Chromium with a few
pages fits in the default; raise it for several parallel browsers.

The container drops all capabilities, sets `no-new-privileges` and runs as non-root, so Chromium's own sandbox cannot
start. Run Chromium with `--no-sandbox` (Playwright: `chromiumSandbox: false`, or launch arg `--no-sandbox`). The
container is the boundary (no capabilities, read-only root, egress-filtered network, non-root user), and emu ships no
custom seccomp profile.

## Previewing a session's port

`--publish` lets you open a server that runs in the session, such as a dev server, in your browser on the host.

```sh
emu run --publish 3000 shell   # in the session: python3 -m http.server 3000
# ==> previews: http://127.0.0.2:3000 (pages the agent controls: open them in a separate browser profile)
```

- `--publish PORT` (repeatable, 1-65535, each once) publishes the session's port. The repo-only policy key
  `publish = [3000]` does the same at every run, and the flag adds to it. `emu policy show` lists them as
  `publish ... # policy [repo]`.
- The port appears at the same number on the session's own loopback address, `127.0.0.N` with N from 2, and on no other
  host address: never `127.0.0.1`/`localhost`, never `0.0.0.0`.
- Publishing is inbound only and opens no egress. The risk is the browser loading pages the agent wrote. Their own address
  keeps them out of `localhost`'s cookie jar. A separate browser profile keeps them away from your logins and other
  loopback services.
- Each live publishing session gets its own address, held until `emu run` ends or dies. An address where one of the ports
  is in use is skipped, with a note.
- macOS configures only `127.0.0.1` on `lo0`. When the session's address is missing, `emu run` stops before seeding and
  names the command that adds it, for example `sudo ifconfig lo0 alias 127.0.0.2 up`. The alias lasts until reboot. emu
  never falls back to another address.
- **macOS VM route:** the session's tunnel ssh forwards the port, so it ends when the tunnel closes as the tool exits.
  - The guest ports of emu's own tunnel are refused, whatever the source, with a message naming the use: `3128` (proxy), `3129` (key forwarder
    holding a forwarded tool's key), `3130` (MCP gateway holding the MCP tokens), `3131` (Go module proxy, on dev),
    `3132` (image route).
  - Publishing one would let host processes reach the proxy, spend the held key or use the MCP tokens.
- **Docker route (exec relay):** `emu run` listens on `127.0.0.N:PORT` and relays each connection with
  `docker exec` and `socat` to the session's own loopback port, so the `--internal` network stays closed.
  - A reply may start up to 30 s after the client has stopped sending.
  - At most 64 connections per port are relayed at once; one more is closed unserved.
  - The listeners close when the session ends.
  - A new connection costs about 26 ms. An open one, such as an HMR WebSocket, adds about 1 ms.
