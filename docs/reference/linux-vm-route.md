# The Linux VM route

This page covers the arm64 Linux image emu builds for its Linux VMs, and the Linux VM route whose sessions run in VMs
cloned from it.

Contents:

- [Linux guest image](#linux-guest-image)
- [Linux VM route](#linux-vm-route)

## Linux guest image

emu builds its own arm64 Linux image for the Linux VMs (docs/design/vm-driver.md section 10). The Linux VM route's
sessions clone the golden made from it ([Linux VM route](#linux-vm-route)).

- **What is in it.** Debian 13 genericcloud arm64, customised by `vm/host/guest/linux/provision.sh`:
  - the accounts `admin` (passwordless sudo, emu's login for root steps) and `agent` (no sudo), keys only from the
    root-owned `/etc/ssh/emu-keys/USER`, and an sshd that takes only those two users, by key, with remote forwards
    only on ports 3128-3132 of the loopback;
  - the guest filter (nftables, `/etc/emu/guest.nft`): inbound only the host's ssh and DHCP, outbound only replies
    and DHCP, loaded before the network, and sshd does not start without it;
  - Docker Engine at pinned versions, off at boot, with its proxy and every login's proxy variables set to the
    session tunnel's `http://127.0.0.1:3128`;
  - git, Git LFS, curl, the CA certificates and procps, which a session's workspace scripts and self-check use.
    No agent CLI or toolchain: a Linux VM session's tool runs in a container of the session image, which
    the golden carries;
  - `console=hvc0` with `serial-getty@hvc0` masked, no host keys, an empty `/etc/machine-id`, and cloud-init for the
    golden's first boot only;
  - `/etc/emu/manifest` (the pinned inputs and installed versions) and `/etc/emu/packages` (every package);
  - `/usr/local/libexec/emu-guest/guest.sh`, run as root: `seal` (the golden's first boot), `session-id` (the boot's
    session identity from stdin into `/run/emu/session-id`, then a fresh host key, printed) and `check` (one `ok:` or
    `FAIL:` line per check, exit 1 on a failure; it starts dockerd for its checks and stops it again, and checks what
    a Docker session's rootless engine needs: the rootless extras, slirp4netns, `newuidmap` and `newgidmap` set-user-ID
    root with no file capabilities, the agent's subordinate ids and unprivileged user namespaces).
- **`linux-image.pin`.** At most one line, `<asset digest> <repository>@sha256:<manifest digest>`. The asset digest is
  the digest of `vm/host/guest/linux` (`go run ./ci/image-assets emu-linux`). A line for other assets than the
  binary's means no published image matches it.
- **Publishing.** `.github/workflows/release-linux-image.yml` builds the image and pushes it to
  `ghcr.io/<owner>/emu-linux` as an OCI artifact (one `disk.tar.xz` layer, annotation `dev.emu.assets`). Its summary
  prints the `linux-image.pin` line to commit on main. Run by hand (Actions, release-linux-image, Run workflow) on
  any branch, it only builds and keeps the disk as a workflow artifact for 7 days, unless `build_only` is unchecked.
  A release runs it by hand on `main` with `build_only` unchecked, commits the line and tags that commit. The `v*`
  tag's run then only adds the version tag to the pinned image, and `release-binaries.yml` refuses a tag whose
  `linux-image.pin` does not pin its sources (D-528).
  A pull request that changes `vm/host/guest/linux/` or the workflow also runs the build, and never publishes.
  The package must be public for emu's anonymous pull. The Linux VM route needs an image published after its
  packages were added to `provision.sh`: an earlier pin (v0.4.0's included) names other assets, so until a
  release publishes the new image and its line is pinned, build it with `just linux-image` and make the golden with
  `emu vm golden linux --file`.
- **Building it yourself.** `just linux-image OUT [BASE]` runs `vm/host/guest/linux/build.sh` in one privileged arm64
  Docker container (2 CPUs, 4 GB) and writes `OUT/disk.tar.xz`, `OUT/manifest`, `OUT/packages` and `OUT/assets`.
  BASE is a local copy of the pinned Debian tarball. It takes about 3 minutes plus downloads. Two builds of the same
  sources give the same asset digest, manifest and package list and the same files, but not the same disk bytes.
- **`emu vm golden linux [--file ARCHIVE] [--disk-gb N]`.** Pulls the pinned image by digest, refuses it unless the
  manifest, its assets annotation and the disk match, and makes `vm_dir/linux-golden-<digest>.bundle` with
  `emu-vm linux-create`: a sparse disk of N GB (default 32), and a seed with a host key made on the host (pinned in
  `linux-golden-<digest>.bundle.known_hosts` before the guest first runs) and the `admin` and `agent` keys from
  `~/.config/emu/vm/linux/`. The guest boots once (2 CPUs, 2 GB, at most 10 minutes), installs the keys, disables
  cloud-init and powers itself off. A second boot, in a Linux slot of its own (2 CPUs, 2 GB, under `linux_vm_mem`, at
  most 45 minutes), loads the session images into the guest's Docker over the admin's ssh (`docker load` in the guest).
  The session image (`emu:latest`) is the one `image.pin` pins for this emu's `image/` sources, pulled by
  digest with emu's own registry client into the image cache, `~/.local/state/emu-host-shared/images/`: no
  Docker is needed on the host. When no pin names this emu's sources (a checkout whose `image/` changed since the
  release), it is the host Docker's `emu:latest` instead, by `docker save`. Every image extension built on the host's
  base (`emu build NAME`) is loaded too, from the host's Docker (one built on an earlier base is named and left out;
  all of them when Docker is not running). They are recorded in `linux-golden-<digest>.bundle.images` (tag, the host
  image's ID or a pulled image's config digest and its pinned reference, the guest's image ID, the base's asset
  digest, an extension's definition). The digest in the name covers the archive and those IDs: the same inputs find
  the golden made already, and a new golden deletes the older Linux goldens. Once a golden is published, the image
  cache loses what no image this emu pins uses and nothing used for 7 days. `--file` takes an archive from `just
  linux-image` instead, which no pin checks. It refuses when `linux-image.pin` names no image for the binary's sources,
  and, with no session image pinned, when the host's session image was not built from this emu's sources (run `emu
  build refresh` first). It needs no sudo and no vm-pf: the guest's own filter lets nothing out, and the load boot
  reaches the guest only by its pinned host key. It works in `vm_dir/linux-PID.work` (0700) and
  `vm_dir/linux-PID.bundle`; a killed run's are deleted by the next run (and the bundle by `emu reap`). With a 7 GB
  session image it took about 70 s and the golden 7.7 GB on disk, 6.4 GB of it the image.
- **`emu vm golden ls`** lists the Linux goldens after the macOS ones (`MACOS` column `linux`, `DIGEST` that of the
  archive and session images), the newest marked as the one Linux VM sessions clone. `emu vm golden rm NAME` deletes
  an older one with its `.known_hosts`, `.assets` and `.images`; the newest stays.

Design: D-390 to D-394, D-404, D-410, D-411, D-510; issue #62 ([DECISIONS.md](../../DECISIONS.md)).

## Linux VM route

On macOS every session of the Linux route runs in a Linux VM of its own, cloned from
the newest Linux golden (`emu vm golden linux`) and deleted at the session's end. `--force-linux` and
`route = "container"` take it too; Apple repos keep the macOS VM route. A Linux host runs the route in Docker
containers. `emu policy show` prints `linux_vm_mem`.

**Run the root checks below once on your host.** Until they pass, the guest is known to be confined by its own
nftables filter and the session's ssh tunnel only. Its golden needs an image with the session packages.

How a session runs (docs/design/vm-driver.md section 11):

- It is the macOS VM route's session with the Linux guest: a slot (below), a clone of the golden with the slot's MAC
  in `vm_dir/linux-sessions/<slug>-<pid>.bundle`, `emu-vm run` with the session's `--mem` and `--cpus` (default 6 GiB
  and 3 CPUs, as for containers, at least 1 GiB), its deadline and disk floor, and the guest's console in the clone's
  `console.log`. Then `vm-pf up`, the lease and ssh with the golden's pinned host key, the guest filter's unit
  (`emu-guest-filter.service`) active, the session identity over the admin's ssh (`guest.sh session-id`, whose fresh
  host key every later connection pins), the tunnel to its slot's proxy listeners in the instance's proxy VM (below),
  the self-check, the workspace and the tool as `agent` in `/home/agent/work/repo`.
- The tool runs in a container of the golden's copy of the session image, so it has the container route's
  agent CLIs and toolset. While the workspace goes in, the admin starts the guest's Docker; then `sudo docker run`
  over the admin's ssh starts the container with the container route's hardening (no capabilities, read-only root,
  user 1000), the guest's network (its loopback carries the tunnel), `/home` (HOME and workspace) at the guest's
  paths, emu's root-owned installs read-only, the proxy variables pointing at the tunnel's `http://127.0.0.1:3128`,
  and the session's environment. The agent has no Docker socket. A repo's `image = "NAME"` runs the golden's copy of
  `emu-NAME:latest`. `emu verify` runs its command in the same container.
- The workspace lives between sessions in `~/.local/state/emu/vm/linux-ws/<slug>/`, as the macOS VM route's does
  (repo.tar, home.tar, the export and the status probe). `emu ls` shows these workspaces with route `linux-vm`, and
  live sessions under "running VM sessions". `emu sync` queues for the next session.
- A killed `emu run` leaves the clone, stopped by `emu-vm`. Killed before the workspace went in, `emu reap` or the
  next `emu run` deletes it; afterwards `emu import` or the next `emu run` boots it with the host key its session
  pinned, exports it and deletes it, as on the macOS VM route.
- Tasks and schedules run on it like any session, and count against `machine_cap` (a Linux VM's slot is listed with
  the macOS VMs').
- `--shm` sizes the container's `/dev/shm` (default 1g, as on the container route).
- A session refuses a golden whose session image was built from other image sources than this emu's (`image.pin`),
  or that records none, and one that lacks the repo's image extension or holds another build of it than the host's
  (or when the host's Docker cannot report that extension), each with `emu vm golden linux`: after `emu build
  refresh` or `emu build NAME`, make the golden again.

Design: D-400 to D-405, D-411, D-412, D-413, D-512 ([DECISIONS.md](../../DECISIONS.md)).

### Docker in a session

*(`docker`, `verify_docker`, `docker_mem`.)* A repo whose `[repo]` table sets `docker = true` gets a
rootless Docker Engine of the agent's own in its session's VM; a repo without it gets no socket, as above. The engine
runs as the agent's uid (rootlesskit, slirp4netns), so neither the agent nor anything it starts is root in the guest:
the guest's own filter stays loaded, and `docker run --privileged` gives only the root of the engine's user namespace,
which is the agent's uid. Only the owner turns it on, in the host's policy file ([Policy file](policy-file.md)):

```toml
[repo."/abs/path/to/repo"]
docker = true        # sessions and tasks; verify_docker = true is the same for verify runs
docker_mem = "4g"    # optional: the engine's memory, added to the VM's
```

Only this route serves the switches. A Linux host's container route and the macOS VM route refuse a session that sets
one ([Policy file](policy-file.md)).

- **Images, by profile.** Every pull leaves the guest through the proxy VM and the session's lists. On `dev` the
  engine's registry mirror is the read-only image route ([Container images](allowlist.md#container-images)): public images of the
  default registry pull anonymously, private ones and pushes do not, and `registry-1.docker.io` itself is on no
  session's list. A pull from another registry needs that registry's hosts in the repo's `allow_dev`. On `llm` there is
  no mirror: a pull fails unless `allow_llm` names the registry's hosts. Verify runs use the image route only, plus
  `verify_allow` hosts.
- A session or verify run with Docker refuses a golden made from an image older than Docker sessions (its sshd does
  not let the tunnel forward the image route's port 3132, or it has no rootless engine) before its tunnel opens, with
  `emu vm golden linux`.
- The session's container gets the engine's socket at `/run/emu-docker/docker.sock` (the same path in the guest, which
  the Testcontainers reaper mounts), the guest's docker CLI with its compose and buildx plugins (the engine's versions,
  pinned in `image.env`), `DOCKER_HOST` and `TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1`: the engine publishes ports on the
  guest's loopback, which the container shares. Bind mounts of the workspace work as on the host, because the
  container has `/home` at the guest's paths. The container's own hardening is unchanged, and root's engine, which
  runs it, is not shared.
- The engine's images, containers and build cache live in `/var/lib/emu-docker` (not in HOME) and go with the clone.
- The engine's configuration is emu's (`/etc/emu-docker/daemon.json`, root-owned, written before it starts): its pulls
  and BuildKit's fetches go through the session's tunnel to the proxy, on the session's lists. On `dev` its registry
  mirror is emu's read-only image route ([Container images](allowlist.md#container-images)) in the proxy VM, which the tunnel
  forwards the guest's `127.0.0.1:3132` to through the relay's socket for it, so public images of the default registry
  pull while the registry's hosts stay off every session's list. A pull from any other registry, or one naming the
  registry's own host (`registry-1.docker.io/...`), goes to the proxy and is refused unless the repo's `allow_dev`
  names its hosts. On `llm` there is no mirror: a pull fails unless `allow_llm` names the registry's hosts. Every pull
  leaves the guest through the proxy VM; the guest has no other way out.
- Containers the agent starts have no direct connection and no DNS outside their own networks: their traffic leaves
  through slirp4netns as the agent's own connections, which the guest's filter drops, and the guest has no resolver.
  They reach the session's proxy, with its lists, at `10.0.2.2:3128`. `10.0.2.2` is slirp4netns's gateway to the
  guest's whole loopback, so they reach everything listening there too, as the session's container does: the guest's
  sshd and the tunnel's ports 3128 to 3132 (the proxy, the key forwarder, the MCP gateway, the registry proxy and the
  image route).
  Before the tool starts, its container writes that proxy into the docker CLI's `proxies` setting
  (`~/.docker/config.json`), which the CLI gives the containers and builds it starts, with NO_PROXY
  the loopback and the engine's networks (`172.17.0.0/16`, `172.18.0.0/16`). Services of a stack that call each other
  by name need those names in the stack's own NO_PROXY (for compose, an `environment:` entry
  `NO_PROXY: db,cache,...` on each service that calls them), or the call goes to the proxy, which has no such host on
  its list. The engine's start checks this from a container on its default bridge, and a failure refuses the session.
- **Testcontainers.** `TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1` and the socket path above are set for it. Its reaper
  (Ryuk) is an image pulled under the profile's image rule above, and it mounts the socket at the path above.
  `TESTCONTAINERS_RYUK_DISABLED` is Testcontainers' setting, not emu's. emu stops the engine at the session's end
  regardless.
- The VM gets `mem` plus `docker_mem` (default: as much again, so a 12 GiB VM at the defaults), under
  `linux_vm_mem`; the banner names the engine's share. Nested containers' own `--memory` and `--cpus` are not
  enforced (the rootless engine runs without cgroups); the VM's size bounds them. A compose stack of Postgres, Redis
  and a built image ran in 1 GiB plus 1 GiB, 12 % slower than in 2 GiB plus 2 GiB
  ([linux-vm-load.md](../linux-vm-load.md#docker-sessions)).
- At the session's end emu stops the engine with everything it runs and gives the agent back what nested containers
  wrote into its home under other ids, then exports as usual; a recovery export of a killed session's clone does the
  same first.
- `verify_docker = true` gives the repo's verify runs on this route the same engine, with the image route as their
  only image source (and the proxy only for `verify_allow` hosts). An engine that does not start makes the run "not
  run". The run's key includes the Linux image's sources, and the report names the images the engine held at the end
  (`with Docker images NAME@DIGEST`).

Design: D-470 to D-476 ([DECISIONS.md](../../DECISIONS.md)).

### Slots and the memory cap

Linux VMs do not count against the two macOS VMs. They take one of four slots of their
own (`$EMU_HOST_STATE/vm/linux-slots/0` to `3`, MACs `02:65:6d:75:02:01` to `:04`), shared by every instance, and a
session starts only while the memory of every running Linux VM, its own included, fits under the global
`linux_vm_mem` (a size, at least `1g`; default half the host's memory). Beyond either, a session is refused, naming the
holders, or with `--wait` queued. A VM whose size and the proxy VM's 2 GB together exceed `linux_vm_mem` is refused at
once, never queued (so `linux_vm_mem` must be at least `mem` plus 2 GB). A Linux
VM has no memory balloon: its memory goes back to the host when the session ends, so size `mem` for the work
and use `idle_timeout` to end idle sessions.

Measured on one host ([linux-vm-load.md](../linux-vm-load.md)): a Docker session's VM held its whole `mem` within 45 s of
starting, `ps` showed it at up to 1.9 times that, and three 4 GiB sessions at once slowed each other by about 8 %. A
Go module of emu's size built and ran its tests, race tests included, in 2 GiB; at 1 GiB the guest killed race-test
binaries.

Design: D-402 ([DECISIONS.md](../../DECISIONS.md)).

### The proxy VM

The VM routes' sessions, Linux and macOS, do not use the Docker stack's proxy: each emu instance has
a proxy VM of its own (docs/design/vm-driver.md section 13), one Linux VM that
holds only emu's proxy services: Squid with the `squid.conf` and allowlists emu renders for the Docker stack (the same
rules), the Go module proxy, and each session's key forwarder and MCP gateway. A macOS VM session needs a Linux golden
for it (`emu vm golden linux`).

- **Where it lives.** `vm_dir/linux-proxy/emu-proxy.bundle` (`emu-NAME-proxy.bundle` for an instance NAME), a clone of
  the newest Linux golden, kept between boots: its disk holds the Go module cache. Its first boot loads the proxy's
  images: Squid at `compose.yaml`'s pinned digest and the Go module proxy, key forwarder and MCP gateway images for
  this emu's sources, each pulled by digest into the image cache when `image.pin` pins it, else built in this
  host's Docker. Each copy must have the image's layers. `<bundle>.json` records them. A new Linux golden or a changed
  image makes the bundle again (and empties the Go module cache).
- **How sessions reach it.** Through the host only. The proxy VM's relay, an ssh as its admin, forwards owner-only
  sockets in `$EMU_TMP/proxyvm/` (`~/.cache/emu/proxyvm/`) to the listeners in the guest; a session's tunnel forwards
  its guest ports to those sockets instead of the host ports the Docker stack publishes (with Docker, its port 3132 to
  the image route's `l-3248.sock`). A session's key forwarder and
  MCP gateway run as containers in the proxy VM, their keys and tokens sent on the starting ssh's stdin, and its
  tunnel reaches them through a socket of the session's own. Per-session hosts (`allow_llm`, `allow_dev` in a `[repo]`
  table, `verify_allow`) are copied into the proxy VM and applied with `squid -k reconfigure`.
- **What it reaches.** Nothing directly: host pf lets it out no more than any other guest, and its own nftables filter,
  replaced at each boot, lets nothing out either. What Squid's rules allow goes to Squid's one parent, a forward the
  relay's ssh carries to emu's supervisor on the host, which connects as you, with the host's network: only to port 443
  of a host name, at its public IPv4 addresses (no private, shared, loopback, link-local, documentation or
  benchmarking range). A name it cannot look up, or none of whose addresses answers, is tried again each second for
  up to 20 s before Squid gets 502, and `serve.log` says why. Only the Squid container reaches that forward. Its
  names are resolved by emu on the host, with the host's resolver, over the same ssh.
- **When it runs.** The first VM session (or verify run) starts it, through a detached supervisor (`emu vm proxy
  serve`, log `~/.local/state/emu/vm/proxy/serve.log`); a boot takes well under a minute, the first one a little more
  to load the images; the log is rotated to `serve.log.1` past 1 MiB. It is booted again when it stops, or its Squid
  stops answering the supervisor's probe every 10 s three times in a row, while sessions use it (a running session's
  connections fail meanwhile and work again once it is back), and stopped once no session has used it for 10 minutes.
  Its supervisor gives up after three failed boots in a row, or three crashes within 30 minutes; `emu vm proxy status`
  and the sessions say why, and the next `emu run` tries again. It takes one of four
  proxy VM slots (`$EMU_HOST_STATE/vm/proxy-slots/`, MACs `02:65:6d:75:03:01` to `:04`), 2 vCPUs and 2 GB, not counted
  for `machine_cap`. Each Linux VM session counts those 2 GB under `linux_vm_mem` beside its own size (one whose size
  and the proxy VM's together exceed `linux_vm_mem` is refused at once), so the proxy VM can always boot again. A macOS
  VM session does not count it. Measured, it held 1.2 to 1.5 GiB of the host's memory and, with no session, a median
  of 0.3 % of one core ([linux-vm-load.md](../linux-vm-load.md#the-proxy-vm)).
- **Commands.** `emu vm proxy status` shows whether it runs (its address, boot and slot), why its last boot ended, its
  bundle, the service images it holds and its supervisor's log; `emu vm proxy stop` shuts it down and ends its
  supervisor (a session that runs or starts boots it again). `emu up` starts it; `emu down` and `emu reload` stop it,
  each warning first with the count of emu's live VMs; `emu reap` clears what a killed supervisor left. `emu doctor`
  and `emu vm doctor` show its state.
- **Its log.** On macOS `emu denied` and `emu allowed` read the proxy VM's Squid log, and refuse with `emu up` as the
  fix while the proxy VM is not running; when it runs but its log cannot be read, the fix is `emu vm proxy stop`, then
  `emu up`. On a Linux host they read the Docker stack's, and an unreadable one is fixed by `emu up`.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, before any VM session started the proxy VM:

```text
$ emu vm proxy status
proxy VM: not running (the first VM session starts it)
  log: ~/.local/state/emu/vm/proxy/serve.log
```

Paths shortened: `~/.local/state/emu` stands for the state directory.

**`emu vm doctor`** checks this route too, on macOS: vm_dir is set
and holds a Linux golden, its `.known_hosts` pins a host key, its `.assets` (the asset digest of the image it was
made from, written by `emu vm golden linux`; with `--file`, from the `assets` file beside the archive) matches this
emu's image sources, its `.images` holds a session image built from this emu's sources, and the admin's and agent's
keys exist. It prints `Linux golden: OK`, or each problem with `emu vm golden linux` to fix it. A golden made before
emu recorded its image sources or loaded the session image fails the check; make a new one.

**Root checks before turning it on.** These need root and are yours to run once, with a Linux clone running: start
`emu run shell` on a Linux repo (as the tests' instance `it`, for example), which runs `vm-pf up` itself, and keep its
shell open.

1. `sudo /usr/local/libexec/emu-vm/vm-pf check` exits 0 (state up).
2. In the session's shell: `curl -m 5 --noproxy '*' https://1.1.1.1` and
   `timeout 5 bash -c 'exec 3<>/dev/tcp/192.168.64.1/53'` both fail, while the session's ssh keeps working. To see the
   host's rules hold without the guest's own, ssh in as the admin (`ssh -F /dev/null -i
   ~/.config/emu-it/vm/linux/admin_ed25519 -o HostKeyAlias=emu-vm-golden -o UserKnownHostsFile=CLONE/known_hosts
   admin@ADDRESS`, CLONE the session's bundle in `vm_dir/linux-sessions`, ADDRESS its lease), run
   `sudo nft delete table inet emu_guest`, and repeat the two: they must still fail. The clone is deleted at the
   session's end.
3. `sudo /usr/local/libexec/emu-vm/vm-pf neighbours` lists the clone's lease address with its slot's MAC
   (`02:65:6d:75:02:01` for the first Linux slot).
4. The proxy VM, while the session runs: `emu vm proxy status` prints its address, PROXY. `sudo
   /usr/local/libexec/emu-vm/vm-pf check` exits 0 and lists the same rules as in 1, none naming PROXY. In the session's
   shell on dev, `curl -s -o /dev/null -w '%{http_connect}' https://github.com` prints 200, and `https://example.com`
   and `https://1.1.1.1` 403.
5. The host's rules hold the proxy VM without its own: ssh in as its admin (`ssh -F /dev/null -i
   ~/.config/emu-it/vm/linux/admin_ed25519 -o HostKeyAlias=emu-vm-golden -o
   UserKnownHostsFile=VM_DIR/linux-proxy/emu-it-proxy.bundle/known_hosts admin@PROXY`), run `sudo nft delete table inet
   emu_guest`, then `timeout 5 bash -c 'exec 3<>/dev/tcp/1.1.1.1/443'`, `timeout 5 bash -c
   'exec 3<>/dev/tcp/1.1.1.1/80'`, `timeout 5 bash -c 'exec 3<>/dev/tcp/192.168.64.1/53'` and `timeout 5 bash -c
   'exec 3<>/dev/tcp/192.168.64.1/22'`: each must fail. `emu vm proxy stop` (the next boot loads its filter again; the
   session's watch boots it again at once). `TestLinuxVMProxyVMEgress` does the 443 check when run without
   `EMU_VM_IT_NO_ROOT`.
6. End the session and `emu vm proxy stop`; with no other emu VM running, the stop runs `vm-pf down`, and `sudo
   /usr/local/libexec/emu-vm/vm-pf check` then exits 3 (nothing loaded).

**Tests.** `go test -tags vm ./internal/driver/vm/ -run '^TestLinuxVM'` (and `just integration`, which builds with the
`integration` tag) boot Linux VMs as the instance `it`: its config directory (`~/.config/emu-it`, or `EMU_CONFIG`)
must set `vm_dir`, and its vm_dir must hold a Linux golden made from the instance's session
image (`emu-it.emu:latest`); otherwise they skip. They run a session round trip with import, the agent CLIs and the
egress from the container, an image extension (when the golden holds one; `EMU_IT_EXT_CHECK` is a command proving
it is that image), a verify run with `go test`, the refusal of a golden with a stale session image, crash cleanup at
the start and during the tool, the memory cap with `--wait`, a full slot pool, and the proxy VM
(`-run '^TestLinuxVMProxyVM'`): a session's egress only through it (direct egress fails, a fetch from an allowlisted
host passes through Squid's parent, the host's forward, and a CONNECT to another host or to an IP address gets 403, all
in the proxy VM's Squid log; inside the proxy VM, a direct connection to a public HTTPS port fails), a held key's
forwarder in it, a
recovery after its emu-vm is killed mid-session, and its stop once idle. `TestLinuxVMDocker` and
`TestLinuxVMDockerVerify` run Docker sessions and a `verify_docker` run (compose with a bind mount and a mapped port, a
BuildKit build, the Testcontainers reaper, nested egress, pulls through the image route); they pull public images, so
the host needs the internet, and the golden must come from an image with port 3132 in its sshd. Their proxy VM's
supervisor runs in the test process. They load vm-pf with sudo; `EMU_VM_IT_NO_ROOT=1` makes them answer vm-pf
themselves and skip the neighbour check, for a runner without the sudo grant. `EMU_IT_INSTANCE=NAME`, with
`EMU_PORT_BASE` and the three `EMU_NET_POOL_*` set, runs them as the instance NAME instead of `it`.

`go test -tags vm ./internal/driver/vm/ -run '^TestVM'` boots macOS VMs the same way: as the instance `it` (or
`EMU_IT_INSTANCE`), never as the default instance. Every macOS session leaves through the proxy VM, whose supervisor
runs in the test process, so a run as the default instance would give your own sessions that proxy VM and let `emu
down`, `emu reload` and `emu vm proxy stop` signal the test. The tests skip, naming the instance, unless its vm_dir
holds a macOS golden; they also need its Linux golden (`emu vm golden linux`, as for the Linux tests), for the proxy
VM. Three things differ from the Linux tests:

- **A golden.** No emu command copies a macOS golden between instances. `emu vm golden create` and `emu vm golden
  provision` as the instance make one from the IPSW (the manual Setup Assistant step, 60 GiB). A golden of the
  default instance works too, as an APFS clone of its `golden-DATE-DIGEST.bundle` and its three sidecar files
  (`.macos`, `.session-host-key`, `.trees`) into the instance's vm_dir, and of the keys it trusts (`admin_ed25519`,
  `agent_ed25519` and their `.pub`, `known_hosts`, `admin-user` and `guest-macos` in the default instance's
  `~/.config/emu/vm`) into the instance's `$EMU_CONFIG/vm`. The golden is bound to those keys, not to the instance
  that made it: they are in its guest's authorized_keys, its host key is the one `known_hosts` pins, and its admin
  account is `admin-user`'s. No instance name, path or port is in it. Use `cp -c -R` on one APFS volume (a copy
  across volumes duplicates the 150 GiB disk image); the clone shares blocks with the original until a guest writes.
  The header of `internal/driver/vm/vm_integration_test.go` has the commands.
- **Memory.** A macOS guest needs `mem` of at least `4g`, and the Linux tests' policy has `mem = "2g"` for their own
  VMs. One config directory serves both: when the policy's `mem` cannot size a macOS VM, the macOS tests run with a
  copy of the directory whose policy has `mem = "4g"`, made again under the instance's `EMU_TMP` by each run.
  `TestLinuxVMMemoryCap` sets the 2 GiB sessions it counts in itself, whatever the policy's `mem`.
- **Slots.** A test boots one macOS VM, or two for `TestVMThirdSessionRefusedAndQueued`, `TestVMRepoHostsPerSlot`,
  `TestVMGuestToGuestBlocked` and `TestVMLeaseSpoofRecorded`, and the proxy VM beside either. The macOS slots are the
  host's, shared by every instance: a slot holder names its instance.

Design: D-460 to D-467, D-510, D-511 ([DECISIONS.md](../../DECISIONS.md)).
