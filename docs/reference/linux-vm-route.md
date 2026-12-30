# The Linux VM route

This page covers the arm64 Linux image emu builds for its Linux VMs, and the Linux VM route whose sessions run in VMs
cloned from it.

Contents:

- [Linux guest image](#linux-guest-image)
- [Linux VM route](#linux-vm-route)

## Linux guest image

emu builds its own arm64 Linux image for the Linux VMs ([design](../design/vm-driver.md), section 10). The Linux VM
route's sessions clone the golden made from it ([Linux VM route](#linux-vm-route)).

- **What is in it.** Debian 13 genericcloud arm64, customised by `vm/host/guest/linux/provision.sh`:
  - `admin` (passwordless sudo, emu's login for root steps) and `agent` (no sudo). Their keys come only from the
    root-owned `/etc/ssh/emu-keys/USER`. sshd takes only those two users, by key, with remote forwards only on loopback
    ports 3128-3132;
  - no network configuration: the VMs have no network device. sshd listens on vsock port 22 alone, which only the host
    reaches;
  - a second-layer guest filter (nftables, `/etc/emu/guest.nft`): nothing in or out over a network device. sshd does not
    start without it;
  - Docker Engine at pinned versions, off at boot, with its proxy and every login's proxy variables set to the session
    tunnel's `http://127.0.0.1:3128`;
  - git, Git LFS, curl, CA certificates and procps. There is no agent CLI or toolchain: the tool runs in a container of
    the session image, which the golden carries;
  - no host keys, an empty `/etc/machine-id`, cloud-init for the golden's first boot only, and `serial-getty@hvc0`
    masked;
  - `/etc/emu/manifest` (pinned inputs and installed versions) and `/etc/emu/packages` (every package).
- **`guest.sh` commands** (`/usr/local/libexec/emu-guest/guest.sh`, run as root):
  - `seal`: the golden's first boot.
  - `session-id`: reads the boot's session identity from stdin, then makes a fresh host key and prints it.
  - `check`: prints `ok:` or `FAIL:` per check and exits 1 on a failure. It checks that there is no network device and
    that a Docker session's rootless engine has what it needs.
- **`linux-image.pin`.** At most one line, `<asset digest> <repository>@sha256:<manifest digest>`. The asset digest is
  the digest of `vm/host/guest/linux` (`go run ./ci/image-assets emu-linux`). A line for other assets than the binary's
  means no published image matches it.
- **Publishing.** `.github/workflows/release-linux-image.yml` pushes the image to the public package
  `ghcr.io/<owner>/emu-linux`, which emu pulls anonymously, and prints the `linux-image.pin` line to commit. A release
  runs it on `main` before tagging. `release-binaries.yml` refuses a tag whose `linux-image.pin` does not pin its
  sources. A manual run keeps the disk as a 7-day artifact unless `build_only` is unchecked. A pull request that changes
  the image or the workflow builds it and never publishes.
- **An image without ssh over vsock.** The route needs an image whose sshd listens on vsock. v0.5.0's pinned image and
  earlier ones do not. When `linux-image.pin` names other assets than your binary's, build with `just linux-image` and
  make the golden with `emu vm golden linux --file`, which refuses an archive of an older image.
- **Building it yourself.** `just linux-image OUT [BASE]` runs `vm/host/guest/linux/build.sh` in one privileged arm64
  Docker container (2 CPUs, 4 GB) and writes `OUT/disk.tar.xz`, `OUT/manifest`, `OUT/packages` and `OUT/assets`. BASE
  is a local copy of the pinned Debian tarball. It takes about 3 minutes plus downloads. Two builds of the same sources
  give the same asset digest, manifest, package list and files, but not the same disk bytes.
- **`emu vm golden linux [--file ARCHIVE] [--disk-gb N]`** makes the golden. It needs no sudo.
  - `--file` takes an archive from `just linux-image`, which no pin checks. Without it, the command refuses when
    `linux-image.pin` names no image for the binary's sources.
  - With no session image to load (none pinned, and none built by `emu build` from these sources), it makes only the
    build bundle and names `emu build base && emu vm golden linux`.
  - It pulls the pinned image by digest and refuses it unless the manifest, assets annotation and disk match.
  - The session host key is made on the host and pinned before the guest first runs. The `admin` and `agent` keys come
    from `~/.config/emu/vm/linux/`.
  - It boots the guest twice (at most 10 and 45 minutes, 2 CPUs and 2 GB each). The second boot takes a Linux slot under
    `vm_mem` and loads the session images into the guest's Docker.
- **Which images go in.** All come from the host's image cache (`~/.local/state/emu-host-shared/images/`), so the host
  needs no Docker.
  - The session image (`emu:latest`) is the one `image.pin` pins for this emu's `image/` sources. When no pin names them,
    or an agent CLI override is active, it is the one `emu build` made in the build VM.
  - Every image extension built on the host's base (`emu build NAME`) is loaded. One built from other image sources than
    the golden's base is named and left out (`emu build refresh, then emu vm golden linux`).
  - `linux-golden-<digest>.bundle.images` records them.
- **Golden size and name.**
  - `--disk-gb` sets the disk size. Without it, the size is the newest golden's, else the newest build bundle's, else
    32 GB.
  - The digest in the name covers the archive, the image IDs and a size other than 32 GB.
  - The same inputs find the golden made already. A new golden deletes the older Linux goldens.
- **Cache and leftovers.**
  - One run works in a `vm_dir` at a time: a second is refused.
  - A run works in `vm_dir/linux-PID.work` (0700) and `vm_dir/linux-PID.bundle`. A killed run's are deleted by the next
    run (the bundle also by `emu reap`).
  - Once a golden is published, the image cache loses what no image this emu pins uses and nothing used for 7 days.
  - With a 7 GB session image a run took about 70 s and the golden 7.7 GB on disk, 6.4 GB of it the image.
- **`emu vm golden ls`** lists Linux goldens after the macOS ones (`MACOS` column `linux`, `DIGEST` that of the archive
  and session images), the newest marked as the one sessions clone. `emu vm golden rm NAME` deletes an older one with its
  `.known_hosts`, `.assets` and `.images`; the newest stays.

## Linux VM route

On macOS every session of the Linux route runs in a Linux VM of its own, cloned from the newest Linux golden
(`emu vm golden linux`) and deleted at the session's end. `--force-linux` and `route = "container"` take it too; Apple
repos keep the macOS VM route. A Linux host runs the route in Docker containers. `emu policy show` prints
`vm_mem`.

**The VM has no network device.** Its only connection is the ssh emu opens to it over vsock, a socket between the host
and one VM, and that ssh's tunnel to the proxy is the session's only way out. So the route needs no `sudo`, no
`emu vm install` and no firewall rules on the host, and root in the guest has no route out either.

A session ([design](../design/vm-driver.md), section 11):

- takes a [slot](#slots-and-the-memory-cap) and clones the golden into `vm_dir/linux-sessions/<slug>-<pid>.bundle`;
- runs the VM with `--mem` and `--cpus` (default 3 CPUs and [at most 6 GiB](#slots-and-the-memory-cap), at least 1 GiB),
  its deadline and disk floor, the console going to the clone's `console.log`;
- connects through the VM's own owner-only socket (`$EMU_TMP/vm-sock-PID.*/ssh.sock`) with the golden's pinned host key,
  then sets the guest's clock to the host's and pins a fresh host key for every later connection;
- opens the tunnel to its slot's listeners in the [proxy VM](#the-proxy-vm), then runs the self-check;
- copies in the workspace and runs the tool as `agent` in `/home/agent/work/repo`.

While the session runs, emu sets the guest's clock again within a few seconds of the host waking from sleep.

The self-check refuses the session when:

- the guest has a network device, or a default route on any interface;
- its filter is not loaded;
- a direct connection works;
- the proxy answers otherwise than the session's profile says.

The tool runs in a container of the golden's copy of the session image (a repo's `image = "NAME"` runs
`emu-NAME:latest`, and its [`apt`](images.md#debian-packages-apt) list the image built from it), so it has the
container route's agent CLIs and toolset. `emu verify` runs its command in the same container. It gets:

- the container route's hardening (no capabilities, read-only root, user 1000);
- the guest's network (its loopback carries the tunnel);
- `/home` (HOME and workspace) at the guest's paths;
- emu's root-owned installs, read-only;
- the proxy variables pointing at `http://127.0.0.1:3128`, and the session's environment.

The agent has no Docker socket.

- The workspace lives between sessions in `~/.local/state/emu/vm/linux-ws/<slug>/`, as the macOS VM route's does
  (repo.tar, home.tar, the export and the status probe). `emu ls` shows these workspaces with route `linux-vm`, and
  live sessions under "running VM sessions". `emu sync` queues for the next session.
- A killed `emu run` leaves the clone, stopped. Killed before the workspace went in, `emu reap` or the next `emu run`
  deletes it. Killed afterwards, `emu import` or the next `emu run` boots it with the session's pinned host key, exports
  it and deletes it.
- Tasks and schedules run on it like any session, and also count against
  [`machine_cap`](delegated-tasks.md#machine-cap). An interactive session does not.
- `--shm` sizes the container's `/dev/shm` (default 1g).
- A session refuses a golden, naming `emu vm golden linux`, when its session image was built from other image sources
  than this emu's (`image.pin`) or records none, or when it lacks the repo's image extension or holds another build than
  the host's (or the host's cache lacks the extension). So make the golden again after `emu build refresh` or
  `emu build NAME`. The build of an `apt` image makes the golden itself.
- It also refuses a golden whose extension copy was built from other image sources than the golden's base, naming
  `emu build refresh, then emu vm golden linux`. When the golden holds no copy, it names
  `emu build refresh, then emu build NAME, then emu vm golden linux`.
- A session, a verify run, `emu build` and the proxy VM refuse a golden or build bundle from an image without ssh over
  vsock (any made by v0.5.0 or before), before anything boots, with `emu vm golden linux`. See
  [Upgrading](upgrading.md) for what else that change needs, and for a killed session's clone from before it.

### Docker in a session

*(`docker`, `verify_docker`, `docker_mem`.)* A repo whose `[repo]` table sets `docker = true` gets a
rootless Docker Engine of the agent's own in its session's VM. A repo without it gets no socket, as above. The engine
runs as the agent's uid (rootlesskit, slirp4netns), so neither the agent nor anything it starts is root in the guest.
The guest's own filter stays loaded, and `docker run --privileged` gives only the root of the engine's user namespace,
which is the agent's uid. Only the owner turns it on, in the host's policy file ([Policy file](policy-file.md)):

```toml
[repo."/abs/path/to/repo"]
docker = true        # sessions and tasks; verify_docker = true is the same for verify runs
docker_mem = "4g"    # optional: the engine's memory, added to the VM's
```

Only this route serves the switches. A Linux host's container route and the macOS VM route refuse a session that sets
one ([Policy file](policy-file.md)).

- **Images, by profile.** Every pull leaves the guest through the proxy VM, on the session's lists. The guest has no
  other way out.

  | Profile | Pulls |
  |---|---|
  | `dev` | The engine's registry mirror is emu's read-only image route ([Container images](allowlist.md#container-images)). Public images of Docker Hub and `ghcr.io` pull anonymously; private ones and pushes do not; the registries' hosts stay off every list. |
  | `dev`, any other registry | Refused unless the repo's `allow_dev` names its hosts. |
  | `dev`, `registry-1.docker.io/...` | Refused. The global `allow_dev` can name the host, which also opens a push. |
  | `llm` | No mirror: a pull fails unless `allow_llm` names the registry's hosts. |
  | verify run | The image route, plus `verify_allow` hosts. |

- A session or verify run with Docker refuses a golden from an image older than Docker sessions (no forward for port
  3132, or no rootless engine) before its tunnel opens, with `emu vm golden linux`.
- The session's container gets the engine's socket at `/run/emu-docker/docker.sock` (the same path in the guest), the
  guest's docker CLI with its compose and buildx plugins (the engine's versions, pinned in `image.env`), `DOCKER_HOST`
  and `TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1`.
  The engine publishes ports on the guest's loopback, which the container shares. Workspace bind mounts work as on the
  host. The container's hardening is unchanged, and root's engine, which runs it, is not shared.
- The engine's images, containers and build cache live in `/var/lib/emu-docker` (not in HOME) and go with the clone.
- The engine's configuration is emu's (`/etc/emu-docker/daemon.json`, root-owned). Its pulls and BuildKit's fetches go
  through the session's tunnel, on the session's lists.
- Containers the agent starts have no direct connection and no DNS outside their own networks. Their traffic leaves
  as the agent's own connections, which the guest's filter drops, and the guest has no resolver.
  - They reach the session's proxy, with its lists, at `10.0.2.2:3128`.
  - `10.0.2.2` is slirp4netns's gateway to the guest's whole loopback, so they reach everything listening there, as the
    session's container does: the tunnel's ports 3128 to 3132 (the proxy, the key forwarder, the MCP gateway, the
    registry proxy and the image route). The guest's sshd listens on vsock alone.
  - The session writes that proxy into the docker CLI's `proxies` setting (`~/.docker/config.json`), which covers the
    containers and builds it starts. NO_PROXY is the loopback and `172.17.0.0/16`, `172.18.0.0/16`.
  - Services that call each other by name need those names in the stack's own NO_PROXY, or the proxy refuses them. For
    compose, add an `environment:` entry `NO_PROXY: db,cache,...` on each calling service.
  - The engine's start checks this from a container on its default bridge, and a failure refuses the session.
- **Testcontainers.** The override and socket path above are set for it. Its reaper (Ryuk) pulls under the image rule
  above and mounts the socket at that path. `TESTCONTAINERS_RYUK_DISABLED` is a Testcontainers setting, which emu does not define. emu stops the engine at the session's end
  regardless.
- The VM gets `mem` plus `docker_mem` (default: as much again, so 12 GiB at the defaults), under `vm_mem`. The
  banner names the engine's share. Nested containers' own `--memory` and `--cpus` are not enforced (no cgroups); the VM's
  size bounds them. A compose stack of Postgres, Redis and a built image ran in 1 GiB plus 1 GiB, 12 % slower than in
  2 GiB plus 2 GiB ([linux-vm-load.md](../linux-vm-load.md#docker-sessions)).
- At the session's end emu stops the engine with everything it runs and gives the agent back what nested containers
  wrote into its home under other ids, then exports. A recovery export of a killed session's clone does the same.
- `verify_docker = true` gives the repo's verify runs the same engine, with the image route as their only image source
  (and the proxy only for `verify_allow` hosts). An engine that does not start makes the run "not run". The run's key
  includes the Linux image's sources, and the report names the images held at the end
  (`with Docker images NAME@DIGEST`).

### Services a repo declares

A repo that needs a database or a cache declares it in its `[repo]` table. emu starts it in the session's own Docker
engine, so it needs `docker = true` and works on this route alone. A session on any other route is refused with the
reason.

```toml
[repo."/abs/path/to/repo"]
docker = true

[repo."/abs/path/to/repo".services.redis]
image = "redis:8"
port = 6379
ready = "redis-cli ping"

[repo."/abs/path/to/repo".services.db]
image = "postgres:17"
port = 5432
ready = "pg_isready -h 127.0.0.1 -U postgres"
env = { POSTGRES_PASSWORD = "postgres" }
```

- **What the tool finds.** Each service answers at `127.0.0.1` on its `port` when the tool starts. `port` is the one the
  service listens on in its container. The container is `emu-service-NAME`, so `docker logs emu-service-redis` shows its
  log.
- **Ready.** `ready` is a shell command that emu runs in the service's container until it succeeds. Without it, a
  service is ready once its port accepts a connection and keeps it open. A service has 60 seconds after its start.
- **Not ready.** The session starts anyway. A warning names each service that was not pulled, did not start, exited or
  was not ready in time, with the last line it printed.
- **Images.** They pull by the rules of [the engine](#docker-in-a-session): on `dev`, public images of Docker Hub and
  `ghcr.io`. An `llm` session, and so a task without `task_net = "dev"`, has no image source, and its services do not
  start.
- **No secrets.** `env` is text of the policy file, and every session of the repo can read it. A password there is for a
  throwaway database. emu refuses a value that looks like a token.
- **Lifetime.** Services share the engine's memory (`docker_mem`). They and their data go with the session's VM, so each
  session starts with empty ones.
- **Limits.** At most 8 services. A port is from 1024, and 3128 to 3132 are emu's own.

With `verify_docker = true` a verify run gets the same services before its command starts. A run whose service is not
ready is "not run", with the reason, and does not flag the branch. A changed declaration makes the next import run the
command again.

### Slots and the memory cap

Linux VMs do not count against the two macOS VMs. They take one of eight slots of their own
(`$EMU_HOST_STATE/vm/linux-slots/0` to `7`), shared by every instance. On most hosts the memory below is used up first.

All VMs share one memory budget, the global `vm_mem` (a size, at least `1g`, default half the host's memory). It covers
macOS VMs, Linux VMs and [proxy VMs](#the-proxy-vm), of every instance.

- A VM starts only while its memory and that of every running VM fit under `vm_mem`. This holds for sessions, the
  recovery of a killed session, verify runs, build VMs, `emu vm open`, `emu vm doctor`'s clone and golden commands.
- With no slot free or the budget used up, the start is refused, naming the holders. `emu run --wait` queues it.
- `vm_mem` must be at least a session's `mem` plus the proxy VM's 2 GB. A larger VM is refused at once, never queued.
- Without `mem` in the policy or `--mem`, a Linux VM session gets 6 GiB, or what `vm_mem` leaves beside the proxy VM when
  that is less. `emu run` then prints a note with the size. An explicit `mem` is never lowered.
- `emu doctor` prints the budget and how many sessions of the global `mem`, or its default, fit at once.

| Host memory | Default `vm_mem` | Default `mem` | Default sessions at once |
|---|---|---|---|
| 8 GB | 4 GiB | 2 GiB | 1 |
| 16 GB | 8 GiB | 6 GiB | 1 |
| 32 GB | 16 GiB | 6 GiB | 2 |
| 64 GB | 32 GiB | 6 GiB | 5 |
| 128 GB | 64 GiB | 6 GiB | 8, all slots |

A Docker session or `verify_docker` run needs `docker_mem` on top of `mem`, by default as much again. The default does
not make room for it, so on a host with less than 32 GB set both keys.

#### What the host needs

- **Memory: 8 GB.** The default session then has 2 GiB. A Go module's build, tests and race tests passed in a 2 GiB VM,
  and 1 GiB was too little ([measurements](../linux-vm-load.md)). A build that needs more may run out of memory.
- **Disk: 25 GB free** before the first `emu vm golden linux`, as the sum of:
  - 7.7 GiB for the golden and 1.7 GB for the pinned images in the host's cache, both measured with a 7 GB session
    image;
  - 14 GiB that a first session's start asks for: `--min-free` (10 GiB) and
    [4 GiB for the session](resource-limits.md#enforcement).

  Each further live session needs 4 GiB more. Workspaces, the proxy VM's own disk and image extensions come on top.

A policy that sets the key's old name, `linux_vm_mem`, is refused with an error naming `vm_mem`.

`emu ls` shows the slots and memory in use, and each holder ([Capacity](workspaces.md#capacity)).

When `vm_mem` is above the host's memory, it no longer protects the host. `emu vm doctor` and each start of a VM session
then warn, naming both sizes, and go on.

A Linux VM has no memory balloon: its memory goes back to the host when the session ends. So size `mem` for the work.
Exit an interactive session to return its memory. `idle_timeout` never ends a session at a terminal; it applies only to
sessions without one ([Idle timeout](running.md#idle-timeout)). A Docker session's VM held its whole `mem` within 45 s
of starting; sizing measurements are in [linux-vm-load.md](../linux-vm-load.md).

### Memory pressure

`vm_mem` counts only emu's VMs. So before a VM starts, on either VM route, emu also reads the memory pressure level macOS
reports for the whole host:

- **Critical:** the start is refused with `the host's memory pressure is critical`, or with `--wait` queued until the
  level drops. This covers sessions, the recovery of a killed session, verify runs, build VMs, `emu vm open`,
  `emu vm doctor`'s clone and golden commands. Only `emu run` takes `--wait`.
- **Warning:** the start prints a warning and goes on.
- **Unreadable:** the start prints a warning and goes on.

A running VM is never stopped for memory pressure. The [proxy VM](#the-proxy-vm) starts at any level, because sessions
have no network without it.

### The proxy VM

The VM routes' sessions, Linux and macOS, do not use the Docker stack's proxy. Each emu instance has a proxy VM of its
own ([design](../design/vm-driver.md), section 13), a Linux VM that holds only emu's proxy services: two Squids with the
same rules and allowlists as the Docker stack's one, the Go module proxy, and each session's key forwarder and MCP
gateway. A macOS VM session needs a Linux golden for it (`emu vm golden linux`).

Only these two Squids listen for the VM slots. The Docker stack's has no such listener. One Squid can listen on at most
128 ports, and each VM slot needs 19. The first Squid (`emu-proxy`) has the listeners of the two macOS slots and the
first four Linux slots. The second (`emu-proxy-2`) has those of the other four Linux slots.

- **Where it lives.** `vm_dir/linux-proxy/emu-proxy.bundle` (`emu-NAME-proxy.bundle` for an instance NAME), a clone of
  the newest Linux golden, kept between boots: its disk holds the Go module cache. A new Linux golden or a changed image
  makes the bundle again and empties that cache.
- **What it loads.** On first boot: Squid at `compose.yaml`'s pinned digest, and the Go module proxy, key forwarder and
  MCP gateway images for this emu's sources, pulled by digest when `image.pin` pins them, else built in this host's
  Docker.
- **How sessions reach it.** Through the host only. An ssh as its admin forwards owner-only sockets in
  `$EMU_TMP/proxyvm/` (`~/.cache/emu/proxyvm/`) to the guest's listeners, and a session's tunnel forwards to those
  sockets.
- **What runs for a session.** Its key forwarder and MCP gateway run as containers in the proxy VM. Their keys and tokens
  are sent on the starting ssh's stdin, and the tunnel reaches them through a socket of the session's own. Per-session
  hosts (`allow_llm`, `allow_dev` in a `[repo]` table, `verify_allow`) are applied with `squid -k reconfigure`.
- **What it reaches.** Nothing directly: it has no network device, and its setup refuses a guest with an interface that
  leads out. What Squid's rules allow goes to a parent forward that runs in emu's supervisor on the host. Only the two
  Squid containers reach that forward.
  - The supervisor connects as you, with the host's network: only to port 443 of a host name, at its public IPv4
    addresses (no private, shared, loopback, link-local, documentation or benchmarking range).
  - Names are resolved on the host with the host's resolver.
  - A name that cannot be looked up or reached is retried each second for up to 20 s before Squid gets 502, and
    `serve.log` says why.
- **When it runs.** The first VM session or verify run starts it through a detached supervisor (`emu vm proxy serve`,
  log `~/.local/state/emu/vm/proxy/serve.log`, rotated to `serve.log.1` past 1 MiB). A boot takes under a minute, the
  first a little more. It stops once no session has used it for 10 minutes.
- **Restarts.** While sessions use it, it is booted again when it stops, or when either Squid fails the supervisor's
  probe (every 10 s) three times in a row. Running sessions' connections fail meanwhile and work again once it is back.
  The supervisor gives up after three failed boots in a row, or three crashes within 30 minutes. `emu vm proxy status`
  and the sessions say why, and the next `emu run` tries again.
- **Its clock.** It is the host's, set at each boot and again after the host slept.
- **Slot and memory.** It takes one of four proxy VM slots (`$EMU_HOST_STATE/vm/proxy-slots/`), 2 vCPUs and 2 GB. Each
  VM session, Linux or macOS, counts those 2 GB under `vm_mem`, so the proxy VM can always boot again. With one Squid it
  held 1.2 to 1.5 GiB of host memory and a median 0.3 % of one core when idle
  ([linux-vm-load.md](../linux-vm-load.md#the-proxy-vm)). The second Squid has a limit of 256 MB inside the same 2 GB.
- **An older allowlist.** A session, verify run, build, golden provisioning or `emu up` restarts a proxy VM whose
  allowlists the policy no longer renders, when no other emu process uses it. Otherwise the start is refused, naming
  `emu reload` ([Reloading the proxy](allowlist.md#reloading-the-proxy)).
- **Commands.**
  - `emu vm proxy status`: whether it runs (boot and slot), why the last boot ended, its bundle, service images and log.
    `emu doctor` and `emu vm doctor` show its state too.
  - `emu vm proxy stop`: shuts it down and ends the supervisor. A session that runs or starts boots it again.
  - `emu up` starts it. `emu down` and `emu reload` stop it, warning first with the count of live VMs.
  - `emu reap` clears what a killed supervisor left.
- **Its log.** On macOS `emu denied` and `emu allowed` read both Squids' logs and print them in time order. While the
  proxy VM is not running they refuse with `emu up` as the fix. When it runs but a log cannot be read, the fix is
  `emu vm proxy stop`, then `emu up`. On a Linux host they read the Docker stack's, and an unreadable one is fixed by
  `emu up`.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, before any VM session started the proxy VM:

```text
$ emu vm proxy status
proxy VM: not running (the first VM session starts it)
  log: ~/.local/state/emu/vm/proxy/serve.log
```

Paths shortened: `~/.local/state/emu` stands for the state directory.

**`emu vm doctor`** checks this route too, on macOS:

- `vm_dir` is set and holds a Linux golden whose guest answers ssh over vsock;
- the golden's `.known_hosts` pins a host key;
- its `.assets` matches this emu's image sources (with `--file`, taken from the `assets` file beside the archive);
- its `.images` holds a session image built from this emu's sources;
- the admin's and agent's keys exist.

It also warns when `vm_mem` is above the host's memory.

It prints `Linux golden: OK`, or each problem with `emu vm golden linux` to fix it. A golden made before emu recorded its
image sources or loaded the session image fails the check. Make a new one.

**Tests.** `just integration`, or `go test -tags vm ./internal/driver/vm/` with `-run '^TestLinuxVM'` or `'^TestVM'`,
boots real VMs as the instance `it` (or `EMU_IT_INSTANCE`), never the default one. They need no sudo. The Linux tests
skip unless the instance's `vm_dir` (default `~/.local/share/emu-it/vm`) holds a Linux golden, and the macOS tests skip
unless it holds a macOS golden (they also need the Linux one, for the proxy VM).
The rest of the setup, including reusing the default instance's macOS golden, is at the top of
`internal/driver/vm/linux_integration_test.go` and `vm_integration_test.go`.
