# Design decisions

Each entry gives the decision, the reason as stated in the docs, code, commits or issues, the consequence,
and the rejected alternatives where the repo records them. Where no reason is recorded, the entry says so.

## IDs and index

Every `###` heading in this file is an entry and ends in a stable anchor `{#D-NNN}`. The IDs run `D-001`, `D-002`, ... in
file order at the time each was assigned. A new entry takes the next number after the highest one, wherever it sits in
the file. An ID is never reused or renumbered, and a retired entry keeps its heading, ID and a note saying what
replaced it. Cite an entry from code comments and docs by its ID (`DECISIONS D-042`, with the issue number beside it
where that helps), not by its title or a line number. `TestDecisionsIDs` (`decisions_test.go`, run by `just check`)
fails on a heading without an ID, a repeated or non-sequential ID, an ID missing from the index below, an index
entry for an ID that does not exist, and a `D-NNN` cited anywhere in the repo that does not exist.

To find an entry: pick a topic below, then `rg -nF '{#D-042}' DECISIONS.md`.

## Topics index

- **Platform routing**: D-001, D-002, D-003, D-004, D-005, D-073, D-161
- **Container sessions and state**: D-006, D-007, D-008, D-009, D-010, D-017, D-067, D-094, D-096, D-101
- **Network and egress**: D-011, D-019, D-027, D-037, D-070, D-088, D-111, D-112, D-117, D-118
- **Isolation limits and hardening**: D-012, D-020, D-028, D-046, D-090, D-092, D-093, D-098, D-147, D-153, D-155, D-166, D-174
- **Deadlines, watchers and resource limits**: D-013, D-014, D-015, D-016, D-084, D-095, D-110, D-159, D-169
- **Pinned images, tools and versions**: D-018, D-060, D-070, D-072, D-085, D-114, D-162, D-163
- **Provider keys and the key forwarder**: D-021, D-022, D-023, D-024, D-025, D-026, D-027, D-076, D-105, D-107, D-116
- **omp and shared logins**: D-025, D-057, D-106, D-107, D-113
- **MCP gateway**: D-029, D-113
- **Import, review and merge**: D-030, D-031, D-045, D-054, D-056, D-077, D-079, D-081, D-122, D-125, D-126, D-128, D-129, D-130, D-134, D-142, D-143, D-144, D-145, D-148, D-149, D-150, D-157, D-158, D-167, D-171, D-173, D-174, D-175
- **GitHub context and the outbox**: D-055, D-068, D-080, D-082, D-086, D-100, D-121, D-122, D-135, D-141, D-176
- **Policy file and its keys**: D-039, D-047, D-048, D-049, D-050, D-051, D-052, D-053, D-063, D-091, D-115, D-119, D-120, D-132, D-133, D-136, D-137, D-139, D-148, D-172, D-178
- **CLI design and unattended use**: D-034, D-035, D-036, D-064, D-065, D-066, D-109, D-114, D-131, D-137, D-139, D-140, D-146, D-149, D-153, D-154, D-156, D-157, D-165
- **Host agents and delegated tasks**: D-066, D-109, D-123, D-124, D-125, D-126, D-127, D-128, D-129, D-130, D-131, D-132, D-134, D-135, D-136, D-137, D-138, D-139, D-140, D-141, D-142, D-143, D-144, D-145, D-146, D-147, D-148, D-149, D-150, D-151, D-152, D-153, D-154, D-155, D-156, D-157, D-158, D-168, D-177
- **Code structure, build and assets**: D-032, D-033, D-037, D-038, D-097, D-143, D-160, D-161
- **Release, backup and scheduling**: D-040, D-041, D-044, D-095, D-104, D-127, D-136, D-138, D-162, D-163
- **macOS VM driver**: D-003, D-043, D-058, D-069, D-073, D-087, D-103, D-112, D-164, D-166, D-169, D-170, D-172, D-178
- **macOS VM golden image**: D-059, D-060, D-061, D-062, D-074, D-075, D-089, D-102, D-108, D-165
- **macOS VM session security**: D-023, D-078, D-083, D-084, D-088
- **Testing**: D-042, D-071, D-076, D-097, D-099, D-159

## Platform routing

### Linux containers for Linux stacks, a macOS VM for Apple repos {#D-001}

- **Decision:** Repos are routed by platform. Rust, Go, TypeScript, Elixir and Python run in containers; repos with a
  tracked `Package.swift`, `*.xcodeproj`, `*.xcworkspace` or XcodeGen `project.yml` run in a per-session macOS VM.
- **Reason:** Linux containers cannot build for macOS, iOS or watchOS (docs/apple.md).
- **Consequence:** `emu run` never falls back to the host. `--force-linux` overrides detection for one run; the
  repo-only policy key `route = "container" | "macos"` overrides it in place for mixed repos such as emu itself (Go
  plus `vm/Package.swift`). Precedence is flag, key, detection, applied by the one `Registry.For`, so a repo's
  workspace never splits across routes. Apple sessions need `emu vm install` (sudo, once) and a golden image.
- **Rejected:** Running Apple repos in Linux containers, which cannot build them.

### Apple repo detection from tracked files {#D-002}

- **Decision:** A repo is Apple-platform if its tracked files (within two path levels) include the markers above. Other
  tools' `project.yml` files do not match.
- **Reason:** Generic `project.yml` files from other tools must not route a repo to the VM (#36).

### Per-session macOS VM as the Apple-route boundary (#62) {#D-003}

- **Decision:** The Apple route is a per-session macOS VM, using Virtualization.framework directly (no Tart).
  Each session clones a golden image with APFS `clonefile` and runs as an unprivileged guest user `agent`; the
  guest's admin account is used only for provisioning. Workspaces move in and out as git bundles and tarballs, not
  virtiofs shares. Golden images are regenerable and not backed up; they live in the directory the global policy's
  `vm_dir` names.
- **Reason:** Spike measurements on #62 (M4 Max, 4 vCPU and 16 GB per VM, macOS 27.2.1, Xcode 27.2): clone 0.1 s and
  0 MiB; cold boot to SSH `ssh.wait` 7.3 s plus `boot` 8.6 s ([session-start-baseline.md](docs/session-start-baseline.md));
  guest iOS clean build 98.0 s against 38.3 s on the host, or 75.4 s on the host with `-jobs 4` to match the guest's
  4 vCPUs (about 1.3x slower like-for-like). The golden image is 47 GB allocated; each session starts at 0 MiB and
  grew 3-7 GiB after build, test and save. A VM keeps simulators and launchd jobs inside the guest and needs no host
  user, sudoers rule for the agent, permanent pf anchor, LaunchDaemon or shared `~/Library`.
- **Consequence:**
  - At most 2 concurrent macOS VMs. A third session is queued or refused with a clear message; there is no fallback
    to another route. Each VM uses about 19-26 GiB of host memory.
  - virtiofs is unreliable for large trees (`ditto` hit ELOOP on symlinks; `tar` stopped at ENFILE after 34,871 of
    167,226 files), so workspaces move as single files.
  - Guest test runs need ad-hoc signing. `CODE_SIGNING_ALLOWED=NO` strips entitlements and the app host crashes
    with 0 tests run. No Apple ID or signing identity is needed in the guest; calls that need real CloudKit or iCloud
    still run on the host.
  - Guest network isolation works with a host pf anchor (verified with the llm and dev profiles in the spike). The
    NAT resolver answers nothing, so the guest needs no DNS: it reaches
    the host proxy at 192.168.64.1:3128 by IP, and pf redirects that per guest address to the llm (3128) or dev
    (3130) listener. Everything else from the guest is blocked, including DNS, ICMP, direct internet and every other
    host port; without the rule the guest reaches the host's sshd over IPv4 and IPv6. All IPv6 arriving on
    `bridge100` is dropped. This enforces `--net` per session.
  - The 2 perf-budget tests fail in the guest because its disk flush is 1.7-2.7x slower than the host's; they pass on
    the host, and the guest run skips them. `StoreRecoveryCoordinatorTests` salvage is intermittent (a flake in the
    app's tests, not emu's). The iPhone UI plan passed 64 of about 83 cases with 0 failures before its 60-minute cap;
    a complete run needs a quiet window.
  - The unprivileged guest user needs only the account, an SSH key with membership in `com.apple.access_ssh`, and its
    own simulator device. Golden provisioning must set `chmod 700` on the admin home (the agent's `staff` group can
    list it otherwise) and drop the host network's DHCP search domain.
  - Not shown in the spike: guest-to-guest traffic inside the subnet (bridged at layer 2, may bypass pf) and a
    complete UI run.
  - #42, #43, #58 and the Apple half of #45 are moot on the VM route.
- **Rejected:**
  - A dedicated macOS user on the host, confined by Seatbelt and pf: permanent caveats (simulator and launchd
    processes outside Seatbelt, DNS/ICMP exfiltration, shared `~/Library`, host mutation).
  - A VM as opt-in only: two backends to maintain.
  - More spiking before deciding: the pf, DNS and test-triage results already support the decision.
  - Tart (FSL-1.1-ALv2) and Lima (macOS guests since 2.1) for the VM layer (#104): Lima's macOS guests are
    experimental (no display-off, no custom CA certificates), and neither tool provides the per-guest pf profile,
    the parent-death stop or the self-check the route needs, so `emu-vm` would remain. Tart would cover only the
    golden image, clone, run and save.

### `codex --no-daemon` on every route {#D-004}

- **Decision:** `emu run codex` passes `--no-daemon` on every route (`ToolArgs`, `internal/driver/run.go`).
- **Reason:** The daemon copies the image's own 300 MB codex binary plus a 71 MB helper into the repo's HOME (426 MB,
  byte-identical to the image's binary), once per repo (#6, #19).
- **Consequence:** Codex runs in-process everywhere. A HOME that already holds a daemon copy keeps it until the HOME
  volume is removed (`emu rm`) or `~/.codex/packages` is deleted from inside a session.

## Container route

### Docker as the only container backend (#104, #105) {#D-005}

- **Decision (owner, on #105):** The container route has one backend, Docker. Docker Sandboxes (`sbx`) is rejected
  (#104, #105). A kernel per session is deferred to the engine-VM epic (#127, "Dedicated engine VM for emu").
- **Reason:** The docker route has what made sbx attractive: provider keys held outside the session by a
  per-session key forwarder (#124), CPU and memory caps, default-deny egress through Squid, an isolated gateway
  (#150) and the session watcher (#138-#141). Squid stays for the macOS VM route in any case.
- **Consequence:** All docker-route sessions share Docker Desktop's kernel until #127 lands (see "Dedicated engine VM
  for emu"). emu needs no Docker account.
- **Rejected:** Docker Sandboxes (`sbx`) as the container backend (#104, #105). Its one advantage over docker is a
  microVM kernel per session.
  - **Reason:** `emu run` took 8.1 s per session on the sbx driver against 3.0 s on docker ([session-start-baseline.md](docs/session-start-baseline.md)). sbx requires a Docker
    account (`sbx login`). Two container backends would both need maintaining. Other costs of sbx:
    sbx's settings and global network policy are per host user, so emu's lockdown (SSH agent forwarding and browser
    off, a deny-all global policy) would govern every sandbox on the host; local sandboxes outlive a killed client, so
    the deadline reaper and disk floor would still be needed; `sbx --clone` mounts the host repo read-only, exposing
    untracked files and every branch, so the workspace must be seeded through `sbx cp` instead; `ANTHROPIC_AUTH_TOKEN`
    cannot be held (sbx secrets have no header choice, #114); and the guest has no memory or pids cgroup for the
    session, so the OOM message, process cap and sizes would need guest-side workarounds. A status probe that booted the
    sandbox again cost each session about 0.4 s, and `verify` in a throwaway sandbox cost about 4 s per branch.
- **Rejected:** Apple's `container` (Apache-2.0, a VM per container, no account):
  `--internal` networks still route arbitrary outbound TCP through NAT (apple/container#2062, open at 1.7.1;
  fix PR #2509 unmerged), and the host gateway is reachable from them (#1320, open). Egress would depend on
  emu's own pf anchor, as on the VM route, and it has no proxy that holds keys.

### Clone in a volume, not a bind mount of the repo {#D-006}

- **Decision:** The repo is never mounted. The agent works on a clone seeded from a `git bundle` into the volume
  `emu-ws-<repo>-<hash>`.
- **Reason:** Host files are never exposed to the session (docs/concepts.md, "Host files never exposed").
- **Consequence:** Uncommitted host changes are not cloned. Newer host commits arrive through `emu sync`, and work
  returns only through `emu import`. The host paths mounted into a container are read-only: the staging directories of
  the seed bundle, the include and context tars, the home_seed refresh and the GitHub context, and the siblings copy
  in the session. No container gets a writable host path: the export bundle leaves over stdout (see "Helper
  containers carry the session's caps").
- **Rejected:** Bind-mounting the repo, which docs/concepts.md's "not mounted" rule excludes.

### Helper containers carry the session's caps {#D-007}

- **Decision:** Every helper container (seed, include, context, export, status, size, clean, sync, outbox,
  home_seed) runs with `--init`, `--memory`/`--memory-swap` 6g, `--cpus 2`, `--pids-limit 512`, labels `emu=1` and
  `emu.deadline`, and a host-side 10 minute limit (`helperTimeout`), after which the host stops the container and the
  command fails saying so. Export writes its bundle to the container's stdout and the host writes it through a
  writer that stops at the limit; no helper mounts a writable host path. The helper scripts set
  `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null` beside the hooks and fsmonitor settings.
- **Reason:** Helpers run git on a workspace whose `.git/config` and `.gitattributes` the session wrote, so a clean
  filter runs there; the limits are the control, as for a session. `--ulimit fsize` bounds one file, not the host
  directory's total.
- **Consequence:** The deadline label is the limit plus a grace minute, so the host stops first and `emu reap` is the
  backstop if `emu` died. Helpers carry no slug label: `emu import` reads that label as "a session runs here". The
  10 minutes is a proposal and was not measured on a large repo's seed or export. The macOS VM route's export
  command redirects the script's stdout into the guest bundle file. A helper's stderr reaches the owner's terminal only
  through `sys.Sanitize`, a line at a time (a line over 8 KiB is cut with `[cut by emu]`), and its stdout is held up
  to a limit per helper (64 bytes size, 1 MiB home_seed placed-file list, 4 MiB HOME manifest, 32 MiB status probe, the outbox and handoff caps): past
  it the host stops the container and the result is unknown or failed (#345).
- **Rejected:** Disabling filters by name (not enumerable); keeping the `/out` mount with a quota.

### One bundle ref per seed {#D-008}

- **Decision:** The bundle holds one ref: the host's checked-out branch (`HEAD` when detached), or `--branch NAME`.
  `sync` fetches the same ref into `refs/host/<branch>`. The one exception is opt-in: a repo whose policy sets `base`
  also gets that branch, as `refs/remotes/origin/<base>` only (see "Opt-in per-repo `base` ref").
- **Reason:** Seeding all branches and tags would expose every private branch and enlarge bundles (#29).
- **Consequence:** `--branch` applies only to the first run or `--fresh`; `--fresh` discards the workspace and its
  unimported work.

### One session per repo {#D-009}

- **Decision:** A second `emu run`, `emu run --fresh` or `emu rm` on a repo whose workspace is in use exits with an
  error.
- **Reason:** A second session on the same volume, or a `--fresh` during a live session, could destroy a live workspace
  (#20).
- **Consequence:** "In use" means a running container with the repo's slug label or a held per-repo `flock`. Different
  repos run concurrently on the container route.

### Per-repo state volumes {#D-010}

- **Decision:** Each repo has its own HOME volume `emu-home-<slug>` and workspace volume. No volume is shared between
  repos.
- **Reason:** A shared tool volume would let a session on one repo plant code that another repo's session would run or
  import (#19).
- **Consequence:** Logins are per repo. No helper container mounts two repos' volumes either: helpers run the
  workspace's git filters (D-007), so the status probe behind `emu ls` runs one container per workspace (#339).

### Per-session internal networks and per-profile proxy listeners {#D-011}

- **Decision:** Each session gets its own `--internal` network from its class's slice of a per-profile pool, and the
  proxy joins it. Squid serves each listener only to its own profile's sessions, and each slice only its own tool's
  hosts (#186, D-027).
- **Reason:** Sessions on different repos could reach each other's listening services through one shared internal
  network (#27, #45).
- **Consequence:** `emu reap` removes networks left by a killed `emu run`. Only the proxy is reachable out of the
  network.
- **Isolated gateway (#150):** The network is created with `-o com.docker.network.bridge.gateway_mode_ipv4=isolated`, so
  the bridge has no address in the VM's root namespace and a session cannot reach services listening there (without the
  option, the network's `.1` gateway address lives in that namespace). IPv6 is not enabled on these networks, so no
  `gateway_mode_ipv6` option is set; add it if that changes. On a real session (Docker 29.9.3) `docker network
  inspect` shows `gateway_mode_ipv4` as `isolated`, `/proc/net/route` has no default route, a connection to the
  network's `.1` address on port 80 fails, a direct request to 1.1.1.1 fails, and `curl https://api.anthropic.com`
  through Squid returns an HTTP code (404 for the bare URL). Docker Desktop updates can change `--internal` and
  gateway-mode behaviour, so rerun `just integration` after each update.
- **Start-time self-check and verified version (#198):** Before the tool starts, `emu run` runs a short script in a helper
  container on the session's network (session image and hardening, no volumes, no proxy variables) and refuses the
  session on any failure, as the VM route does: direct TCP to 1.1.1.1 fails, an external DNS lookup fails, the
  network's `.1` address answers on no port tried, the other profile's listener and the `keys` listener do not serve
  the session, and each CONNECT through the session's own listener gets the status its profile and class call for
  (#186: its vendor's API host 200, or 403 with a held key while another host of its list gets 200; every other
  vendor's API host 403; `github.com` 200 on `dev`, 403 on `llm`). The VM route's guest check makes the same
  per-host CONNECTs through its tunnel. Nothing is cached. `just integration` writes the Docker server version and
  asset digest to `$EMU_STATE/verified.json` after a full passing run, and `emu run` (through `emu doctor`'s checks)
  notes `Docker <v> has not been through just integration` when the version differs or none is recorded. A minimum
  Docker version is not required. The check adds, on Docker 29.10.1 (`emu run shell --net llm|dev -- true`, three
  runs each): `llm` 0.22-0.43 s, `dev` 0.75-1.29 s (`dev` adds the `github.com` CONNECT that succeeds). The first run
  of each was the slowest.

### Dedicated engine VM for emu (!D) {#D-012}

- **Decision (deferred):** Move emu's engine (sessions plus Squid) into its own Lima or Colima VM (VZ backend, no host
  mounts), reached by a docker context, so a kernel escape from a session lands in a VM that holds only emu's
  containers. The spike, backend and heavy-workload verification tasks (#152, #153, #154) wait on the triggers
  below. The isolated gateway (D-011) does not depend on this entry and is in place.
- **Reason:** All docker-route sessions share Docker Desktop's single Linux kernel with every other container on the
  host, such as a CI runner or development databases, and Squid. Docker Desktop shares `/Users`, `/Volumes`, `/private`,
  `/tmp` and `/var/folders` with that VM by default. A kernel escape from a session (no added capabilities, default
  seccomp, uid 1000) would therefore reach those containers' credentials and data and the host's files (epic #127). On a
  personal plan Docker Desktop offers no stronger runtime.
- **Deferred because:** It costs a second VM (RAM and disk, with Squid moving), it changes the install, and the keys and
  crash-gap epics reduce more risk per day.
- **Un-defer when:** any of these happens:
  - a kernel or runc advisory affects the pinned Docker Desktop kernel or runc with a container-escape path;
  - the in-session Docker epic is wanted (#78 is its precondition);
  - a container sharing Docker Desktop's VM gains credentials worth isolating beyond today's.
- **Rejected:** on Docker Desktop (personal plan): ECI (Enhanced Container Isolation) needs a Business subscription.
  Kata Containers need KVM, which is not available in the VM. Sysbox is not installable. userns-remap conflicts with the
  containerd image store. gVisor inside Docker Desktop's VM is unsupported. AppArmor is absent from the VM.
- **Non-goals:** a VM per repo or per session (that is the macOS VM route, #62); Apple `container` (its issue #2062 was
  open at 1.7.1).
- **Consequence:** Until a trigger fires, the shared-kernel exposure stands and is stated in docs/concepts.md (Limits
  and notes). Squid would move with the engine but its rules would not change (#23). The keys forwarder image and
  sidecar would have to run unchanged on the engine VM, and the crash-gap watcher and reap would have to operate on the
  VM's docker context.

### Container deadline enforced by a LaunchAgent {#D-013}

- **Decision:** `emu run` records `emu.deadline` as a container label. The LaunchAgent `com.emu.reap` runs `emu reap`
  every 10 seconds and stops overdue containers.
- **Reason:** Without it, a killed `emu run` leaves a `--rm` container running with no deadline (#22).
- **Consequence:** `just install` loads the agent. When `emu run` is killed, the session's watcher (next entry) keeps
  the deadline and floor; the reaper is the backstop and stops an overdue container within about 20 seconds of its
  deadline only if the watcher is gone too.
- **No supervisor:** The per-session watcher and this reaper are the enforcement design; a single long-lived
  supervisor owning session lifecycle (#64) is not planned. Revisit it if the engine-VM or in-session Docker epics
  (#127, #128) are un-deferred, since they add per-session components to manage (owner decision).

### Session watcher takes over enforcement when emu run dies (#138-#141) {#D-014}

- **Decision:** `emu run` starts a detached `emu watch` process per session (its own session, stderr appended to
  `~/Library/Logs/emu-watch.log`). The watcher waits on a kqueue `NOTE_EXIT` for the `emu run` pid, after checking that
  the pid's start time matches the one `emu run` recorded. A per-session `flock` keeps one watcher per session. When
  `emu run` exits, the watcher takes over: it enforces the deadline (stop, as `emu reap` does) and the `--min-free`
  floor (1-second poll, kill, retried until a kill lands) until the session container ends, then removes the session's
  `emu.session` sidecars and its network. If the pid is already gone when the watcher starts, it takes over at once.
- **Reason:** With the reaper alone, the deadline can be up to about 40 seconds late after a SIGKILL of `emu run`, and
  the floor is polled only every 30 seconds, so a fast write could fill a shared disk (about 18 GB at 600 MB/s).
  The watcher closes that gap without a long-lived supervisor.
- **Rejected:** A container health-check cannot run enforcement after its own container is stopped and has no host-side
  access to the disk floor. A warden process, or the long-lived supervisor of #64, would be one more component that
  needs its own lifecycle, restart story and attack surface for a gap the watcher already closes.
- **Consequence:** Takeover keeps the session's semantics: a killed `emu run` does not end the session early, it only loses
  its own timer. The integration tests (#141) assert that, after a SIGKILL of `emu run` with the reaper never run, the
  container stops within 3 seconds of its deadline and is killed within 3 seconds of the disk crossing the floor.
  Killing the whole process tree, or pid reuse that defeats the start-time check, falls back to the reaper.
- **Measured (#142, quiet box, CI runner stopped, Docker route):** after `kill -9` of `emu run` the container was
  gone 0.78 s after its `emu.deadline` (label resolution 1 s; criterion 13 s). A `dd` fill with the floor 5 GiB below
  free space overshot the floor by 3,091,904 KB (2.95 GiB): the poll saw the crossing about 1.7 s after the kill, but
  the container stayed up about 8.8 s longer and the write continued meanwhile. That is Docker's latency, not the
  watcher's: with no emu involved, `docker kill` of a container writing at full speed took 7.2 s to return (`docker
  pause` 7.3 s, `docker rm -f` 17.7 s, `docker stop -t 0` 30 s), so no other stop is faster. The overshoot bound is
  write rate times that latency, about 3 GB on this machine, and the criterion is 3 GiB (#255). One `emu reap` takes
  0.10 s real and 0.08 s CPU (0.04 user + 0.04 sys; #256), almost all of it the `docker version` daemon liveness
  probe in `NeedDocker`.

### Free-space floor on the session's disk {#D-015}

- **Decision:** `emu run` refuses to start below `--min-free` (default 10g) on the disk the session writes to, and a
  1-second poll kills the session when free space drops below the floor.
- **Reason:** Volumes and the agent's home have no size limit, so one runaway write could fill the disk (#17, commit
  bf46f07).
- **Consequence:** A fast write overshoots the floor by what it writes before the kill lands. Docker's own stop calls
  stall for seconds while the VM's disk is saturated, so on a full-speed write that is up to about 3 GB (#255,
  D-014). This is documented; writes are not throttled and a projected breach does not stop the session (owner decision). `emu import` refuses
  bundles larger than half the free space above 10g.
- **Enforcement outside `emu run`:** Container sessions carry the floor as label `emu.minfree`, and `emu reap` stops
  those whose floor is above Docker's free space (#56). The macOS route has no such backstop.
- **Unmeasured space counts as a breach (#197):** Failed readings are warned about for 30 seconds and then treated as
  below the floor (`free
  space unmeasured for 30s`): `emu run` and `emu watch` kill the session. The container probe runs `df` in the proxy
  and, when that fails, in a network-less helper mounting `emu-proxy-log` read-only; every probe, stop and kill has a
  timeout. `emu reap` stops sessions past their deadline before it measures, and, having no memory between runs, stops
  floored sessions when neither probe answers. The macOS route's poll of `vm_dir`'s volume uses the same rule and
  stops the VM after 30 seconds of failed readings. `emu down` and `emu reload` report the live sessions and keep working.
  Rejected: refusing `down`/`reload` while sessions are live (the owner's restart must stay possible); a persisted
  failure counter for `emu reap` (state for a case the helper fallback already narrows).

### Build output size: warn, never delete {#D-016}

- **Decision:** `emu run` warns at session start when a repo's build output and HOME caches exceed `--max-build`
  (default 5g). Nothing is deleted or refused automatically.
- **Reason:** Audited workspaces were 0.5-4 GB and the `--min-free` floor already bounds the disk; automatic cleaning or
  refusing would act on the user's data silently (#9).
- **Consequence:** `emu clean` stays the way to reclaim space. The simulator device set and SwiftPM's config, security
  and mirrors settings stay shared between repos on the Apple route and are documented as such; moving SwiftPM under
  HOME waits for a real Xcode build that confirms the shims.
- **Amended (#421):** on the macOS VM route the build output is measured at session end (D-170), so the warning comes
  then; the container route warns at session start.

### Workspace lifecycle commands {#D-017}

- **Decision:** `emu ls`, `rm` and `gc` manage workspaces on every route. `rm` and `gc --delete` refuse workspaces that
  hold unimported work unless `--force` is given.
- **Reason:** Workspaces and HOMEs grow without bound and could otherwise be deleted with unimported work in them (#7).
- **Consequence:** A moved repo gets a new slug and shows as `unknown (repo moved or deleted)`.

### Pinned images and CLIs {#D-018}

- **Decision:** Base images are pinned `tag@sha256:digest`. The agent CLIs are locked in `image/clis/package.json` and
  `package-lock.json` (the whole tree, with integrity hashes) and installed with `npm ci --omit=dev --ignore-scripts`;
  only `@anthropic-ai/claude-code` runs its postinstall, through `npm rebuild`, because it places the native binary.
  Hex and rebar3 are pinned by version (rebar3 also by sha512). The macOS VM golden installs the CLIs from the same
  lock with the same two commands, as the unprivileged `_emu-build` account (#201; `agentCLIs` names them and a test
  checks it against the lock).
- **Reason:** Issue #24 (pin images and CLIs by digest and version); #204: top-level pins alone leave the transitive tree to
  resolve at build time, with install scripts running as root on an open network. docs/reference.md ("Updating pins")
  states that nothing changes on a rebuild until a pin is edited.
- **Consequence:** A rebuild or `up` does not pick up image or CLI changes until a pin is edited; `just pins` lists the
  pins that are behind and `just audit` scans the lock. A CLI bump regenerates the lock and its diff is reviewed.
- **Rejected / deferred:** Installing the CLIs from upstream release binaries (not every CLI publishes one; deferred).

### Hostname allowlist via Squid, with no TLS inspection {#D-019}

- **Decision:** Egress is limited to the Squid proxy. CONNECT goes to port 443 and only to allowlisted hostnames
  (`dstdomain -n`). Two profiles exist: `llm` and `dev`, which adds `proxy/allow-dev.txt`; within each, a session gets
  only its own tool's vendor list (`proxy/allow-llm-<tool>.txt`, #186), and the owner's `allow_llm` and `allow_dev`.
- **Reason:** Hostname-level control without TLS interception (docs/concepts.md). Reverse DNS lets IP addresses match
  names, so `-n` disables it (#44).
- **Consequence:** The allowlist limits destinations, not accounts: an agent can upload to any allowed host with an
  attacker-supplied token. Maintainer decision (#23): document this, keep `dev` as the default, recommend `--net llm`
  for repos exposed to untrusted content, and do not add SSL-bump. On the docker route a session's own provider key does
  not travel in the session: it sits in the key forwarder (see "Provider keys held in a per-session key forwarder"), so
  this channel cannot carry that key out. Subscription and OAuth logins in HOME still can be. Per-tool egress (#186)
  narrows the channel: a session reaches only its own vendor's hosts, and with a held key not the provider's API host, so an
  attacker-supplied API key cannot be spent there from the session.
- **Amended (#338):** every `http_access allow` rule ends in `!private_dst !private_dst6`, and no rule before the allows
  uses a `dst` ACL. Squid resolves a name to evaluate `dst`, so a standalone refusal sends every requested name,
  listed or not, to the proxy's resolver, which has external DNS: a session could send data out in the name's
  labels. Only a name already on the source's list is looked up, and one that resolves to a private address is still
  refused. `TestSquidConfDstOnlyAfterAllowlist` pins the order.

### No credentials and no git remote in the workspace {#D-020}

- **Decision:** Sessions get no `~/.ssh`, agent socket, Keychain or host environment. The seeded clone has its `origin`
  removed.
- **Reason:** Not stated in the code or issues; docs/concepts.md lists "No credentials" as a model property.
- **Consequence:** The clone cannot push to the host's remotes with host credentials. It can still push with a token an
  agent obtains in-session (see the allowlist decision above).

### Each tool receives only its own provider keys {#D-021}

- **Decision:** A session receives only its own tool's variables from the env file: claude gets
  `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN`, codex `OPENAI_API_KEY`, gemini
  `GEMINI_API_KEY` and `NO_BROWSER`, and shell none
  (docs/reference.md, "Logging in").
- **Reason:** One session should not see another tool's keys (#47).
- **Consequence:** Env files must be mode 600 or 400. On the docker and macOS VM routes the key is held by the
  session's key forwarder and the session sees only the placeholder `emu-proxy-held`.

### Provider keys held in a per-session key forwarder (#124, supersedes #106) {#D-022}

- **Decision:** On the docker route a session whose tool has a provider key in the env file gets a key forwarder:
  `emu-keyproxy`, a small Go reverse proxy in its own container (`<session>-keys`) on the session's `--internal`
  network, started by `emu run` and labelled `emu.session`. It receives the key on stdin at session start
  (command-sourced keys included, #107), keeps it in memory only, and forwards to one fixed provider host through
  Squid's `keys` listener from its own second network (#186), with a path and method allowlist (another path gets
  403, another method 405) and the header, beta and body policy of #185 (D-026).
  The session container gets the placeholder
  `emu-proxy-held` and the tool's base-URL setting instead of the key: Claude `ANTHROPIC_BASE_URL` with
  `ANTHROPIC_AUTH_TOKEN` (a key that came from `ANTHROPIC_AUTH_TOKEN` goes upstream as a bearer token,
  `ANTHROPIC_API_KEY` as `X-Api-Key`); Gemini `GOOGLE_GEMINI_BASE_URL`, placeholder `GEMINI_API_KEY`, and
  `GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json`, which selects api-key auth (gemini-cli 0.71.1 rejects
  its gateway type under `-p`) and nothing else (folder trust is a separate decision below); Codex `-c
  openai_base_url=...` on its command line plus placeholder `OPENAI_API_KEY`. Codex's Responses WebSocket is refused
  (#185) and its HTTPS fallback goes through the forwarder. Only the route's allowlisted headers are forwarded, so the
  client's credentials are always dropped; Gemini's `?key=` query parameter is refused, and the forwarder's logs,
  labels and arguments never contain the key.
  `emu reap` and `emu watch` remove a forwarder whose session is gone.
- **Reason:** A key in the session's environment (`docker run -e NAME`) can be read by a prompt-injected agent and sent
  to any allowlisted host. Held outside the session, it can only be spent on plain inference while the session runs:
  a path allowlist alone does not ensure that, because the inference endpoints accept fields that make the provider's servers
  fetch URLs, search the web, run code, connect to remote MCP servers and keep stored objects (#185).
- **Live check (#185 task 1), Anthropic:** through the host `emu-keyproxy` with the owner's Claude
  subscription token, egressing through the `keys` listener. With `--provider-tools web_fetch`, a
  `web_fetch_20250910` request for `https://example.com/` came back 200 with a `web_fetch_tool_result` holding the
  page's text ("Example Domain"): Anthropic's servers fetched a URL the caller named, so the refused fields are a real
  channel. Without the opt-in the same request was refused 403 (`the anthropic-beta "web-fetch-2025-09-10" is not
  forwarded`; without the beta header, `the provider-side tool web_fetch ... is not forwarded`), as were
  `mcp_servers` and a `file_id` source; `TRACE`, `OPTIONS`, `GET` and `PUT` on `/v1/messages` got 405; a plain turn
  got 200. Log lines held only method, path and status. A held-token `emu run claude --net llm` answered on both
  routes. OpenAI and Gemini were not run (no key or login on the host); for them the refused fields rest on the
  providers' public API documentation, and the filter ships for both regardless.
- **Live check (#180), ChatGPT through omp:** one host `emu login add omp` (ChatGPT Plus); `emu run omp
  --net llm -- --provider openai-codex -p 'Reply with exactly: pong'` answered `pong` in two repos on the container
  route (base image and an extension image) and on the macOS VM route, with the login held by the forwarder and none in
  the session. The ChatGPT backend accepted the forwarded requests with only the account headers, their bodies passed
  the OpenAI body policy, and `emu denied` showed no denial from those sessions.
- **Consequence:** The key is spendable but not readable: the forwarder is an oracle for the session's lifetime (and
  until reap after a crash), so hard provider spend caps (#129) are a prerequisite for every key emu holds. Subscription
  and OAuth logins stay in HOME and are not covered. Clients that ignore the base-URL setting get no key and fail
  visibly. A new CLI endpoint outside the path allowlist fails with 403 until the allowlist is extended from observed
  traffic; review it on each CLI pin bump. The macOS VM route runs the same forwarder on the host (next entry, #137).
  End-to-end verification with real keys is pending (#135).
- **Reused from #106:** where each key sits; the residual-risk text (key spendable, data still sendable to the
  provider, other channels open); the credential headers to strip and add per provider, refusing Gemini's `?key=`; the
  places a key must not land (proxy dir, inspect/env/labels, logs, core dumps); the placeholder `emu-proxy-held`;
  subscription logins not covered; keys resolved at session start, never on disk; the acceptance checks
  (`/proc/*/environ`, a grep of the volumes).
- **Dropped from #106:** TLS interception of any kind (#23 stands): the CA and its rotation, the bump listeners, the
  `squid-openssl` image and the per-tool pool split.
- **Rejected:** (B) Squid bump: adding SSL-bump to Squid for the provider hosts is the interception design of #106. It
  needs a CA the session must trust, a Squid build with OpenSSL, and per-host certificate handling, and it widens what a
  Squid bug exposes; a plain reverse proxy that the CLIs address by base URL needs none of that.
- **Rejected:** (D) LiteLLM: an off-the-shelf LLM gateway would be a large dependency on the key path. LiteLLM in
  particular has a published advisory, GHSA-5mg7-485q-xm76, so holding every key in it would add attack surface where a
  few hundred lines of standard-library Go suffice.

### The macOS VM route's key forwarder runs on the host behind a Unix socket (#137) {#D-023}

- **Decision:** A macOS VM session whose tool has a provider key in the env file runs `emu-keyproxy` (built by `just
  build` beside `emu`) as a host process in its own process group, with the same forwardings table, placeholders and
  base-URL settings as the docker route (`tool.HoldKey`, `SessionEnv`, `SessionArgs`). It reads the key on stdin,
  listens on `keyproxy.sock` in a fresh mode-700 directory under `$EMU_TMP` (a `keys-<pid>.*` temp directory, which
  the next `emu run` or `emu import` sweeps once its emu is gone), makes the socket mode 600, and exits at its stdin's
  end of input, which comes when `emu run` closes it at the session's end or dies. The session's tunnel ssh adds `-R
  127.0.0.1:3129:<socket>`, and the guest's tool gets `http://127.0.0.1:3129` as its base URL (the golden's
  `NO_PROXY` already covers 127.0.0.1). The forwarder's whole environment is `HTTPS_PROXY=http://127.0.0.1:<port>`:
  Squid's `keys` listener as the proxy publishes it (#186).
- **Reason:** A TCP port on the host would expose the key to any local process or user; a socket in a directory only
  the owner can enter does not. Egress goes through Squid, not
  directly: `emu-keyproxy` refuses to run without an egress proxy, and through the `keys` listener the forwarder's
  requests reach only the providers' API hosts and appear in Squid's log like the guest's other traffic. The
  forwarder's own fixed upstream and path allowlist are unchanged.
- **Consequence:** A path under `$EMU_TMP` longer than macOS's 103-byte socket limit, or holding a colon or white space
  (ssh's `-R` cannot take it), refuses the session; move `EMU_TMP`. Processes of the owner's own account can still
  reach the socket, as they can read the env file. The forwarder is a host process, not a container: `emu reap` does
  not watch it; its stdin's end of input and the temp sweep take its place. Gemini's held-key settings file
  (`GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json`) comes from golden provisioning (`provision.sh
  gemini-settings`), so `gemini -p` with a held key needs a golden provisioned with that step.

### The key forwarder holds a Claude subscription token (#181) {#D-024}

- **Decision:** `CLAUDE_CODE_OAUTH_TOKEN` in the env file (literal or `!=` command-sourced), the one-year token
  `claude setup-token` prints on the host, is held by the claude session's key forwarder like a key, on both routes.
  It is preferred over `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` when the file has several. The forwarder runs
  with `--auth oauth`: it strips the client's credentials, sends `Authorization: Bearer <token>` and adds
  `oauth-2025-04-20` to the request's `anthropic-beta` unless the client sent it. The session gets
  `ANTHROPIC_BASE_URL` and `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held`, and no `ANTHROPIC_AUTH_TOKEN`.
- **Reason:** One `setup-token` serves every repo's claude sessions, with no login in any of them and the token
  nowhere in a session (owner decision). Claude Code 2.1.331, run with a fake token against a local
  listener, sends its OAuth requests to `ANTHROPIC_BASE_URL` with `Authorization: Bearer <placeholder>` and the
  `oauth-2025-04-20` beta when the placeholder is in `CLAUDE_CODE_OAUTH_TOKEN`; with an `ANTHROPIC_AUTH_TOKEN` beside
  it, it sends a plain bearer request without the beta, so that variable must stay out. The forwarder adds the beta
  for clients that take the placeholder for an API key. Design and evidence: docs/design-omp-and-shared-logins.md.
- **Consequence:** A subscription has no hard spend cap (#129 cannot apply): its usage limits bound what a session can
  spend through the forwarder, and every claude session draws on the same subscription. Whether the API accepts the
  token through the forwarder, and with which headers, is unproven until the owner runs it with the real token (#181);
  a fake token cannot show it. The forwarder never refreshes: a `setup-token` token has no refresh token, and the owner
  replaces it in the env file when it expires. A Claude login inside a session still works and still lives in HOME.

### One host-held codex login serves every repo; sessions get an access token only (#181) {#D-025}

- **Decision:** `emu login add codex` runs codex's device-code login from the host and stores it in
  `$EMU_STATE/logins/codex/` (mode 700): `credential.json` (codex's auth.json format, `"auth_mode": "chatgpt"`,
  refresh token included, mode 600), `account` (the `chatgpt_account_id` of the `id_token` the token endpoint
  returned to the host: the pin) and `lock`. Only `emu` on the host reads or writes the store; no container mounts it
  and no guest receives it. At every codex session start `emu run` takes the store's `flock`, refreshes when the
  access token expires before the session's deadline plus 10 minutes, writes the result back atomically (temp file
  `O_EXCL|O_NOFOLLOW` in the store, `fsync`, `rename`, directory `fsync`) and stages a private `auth.json` with
  `"auth_mode": "chatgptAuthTokens"`, the access token (also as `id_token`), `"refresh_token": ""` and the pinned
  account. The container route mounts it read-only at `/emu-login`; the macOS VM route installs it root-owned at
  `/private/var/emu-login`; on both a link step makes `~/.codex/auth.json` a symlink to it before codex starts.
  `OPENAI_API_KEY` in the env file wins: the forwarder holds the key and the shared login is not staged (one
  credential per session). A per-repo `~/.codex/auth.json` (a login made inside a session, refresh token included) is
  removed at the repo's first session with the shared login staged. A failed refresh warns and starts the session on
  the old token while that outlives now plus 10 minutes, and refuses once it has expired, naming `emu login add codex`.
  `emu login ls [--json]` shows account, email and expiry; `emu login rm` revokes the refresh token (best effort) and
  deletes the store.
- **Reason:** Owner decision after the security review on #181: a shared, writable `emu-login-codex` volume would
  break "No volume is shared between repos" (D-010), a pin read from unverified claims any session could forge or
  race, a symlinked `auth.json` would let one session aim another's refresh write anywhere, and the directory would
  be a channel between repos. With the store on the host and a session holding an
  expiring access token only, none of that exists: a session can spend the login until the token expires but cannot
  keep it, refresh it, or change what another repo's session gets. codex treats `chatgptAuthTokens` as externally
  managed and never refreshes or writes it (docs/design-omp-and-shared-logins.md section 3). The store's file is
  named `credential.json`, not `auth.json`: it is emu's file, which codex never reads, and the session's `auth.json`
  is a different document.
- **Consequence:** Every codex session of every repo draws on one ChatGPT account. A session that outlives its access
  token fails with an authorization error and must be restarted; `emu run` says so at start when even a fresh token
  expires before the deadline. Every symlinked, hard-linked, foreign-owned or group/other-accessible store entry is
  refused, never followed. A refresh that succeeded but could not be saved warns that the stored refresh token may be
  spent. Whether codex 0.172.0 runs a whole session on the staged file is unproven until the owner logs in for real.
  `internal/login` is per tool, so omp (#180) adds a second provider on the same store, lock, pin and delivery.
- **Rejected:** The shared `emu-login-codex` volume mounted read-write in every codex session (the reviewed design);
  verifying the `id_token` signature and re-checking the pin at session end to keep that volume (it still left a
  cross-repo channel); holding the ChatGPT access token in the key forwarder (codex talks to `chatgpt.com` as a
  ChatGPT login, not through a base URL the forwarder could stand in for).

### The key forwarder refuses provider-side tools and stored objects (#185) {#D-026}

- **Decision:** The key forwarder (`internal/keyproxy`) forwards plain inference only, on both routes. Each allowlisted
  path takes one method (`POST` for messages, count_tokens, responses and the three Gemini verbs, `GET` for
  `/v1/models`); another gets 405, and any protocol upgrade (Codex's Responses WebSocket among them) 403. The outbound
  headers are built from a per-route allowlist (`Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent`, and each
  provider's own: `Anthropic-Version`, `Anthropic-Beta`, `X-Stainless-*`, `X-App`, `X-Claude-Code-*`,
  `Anthropic-Dangerous-Direct-Browser-Access`; `OpenAI-Beta`, codex's `originator`, `version`, session and thread
  ids, `X-Codex-*`, `X-OpenAI-Internal-Codex-Responses-Lite`; `X-Goog-Api-Client`,
  `X-Gemini-Api-Privileged-User-Id`, `Accept-Language`, `Sec-Fetch-Mode`); everything else is dropped, `Cookie` and
  the re-scoping headers included. Every `anthropic-beta` value must be on an allowlist (Claude Code's beta registry
  less the betas of provider-side tools, MCP, files, threads, server-held memory and remote environments, plus the
  OAuth beta, plus the repo's `allow_betas` values), else 403 naming it. The body is read up to 32 MiB (else 413; a compressed one 415), must be one UTF-8
  JSON object (else 400), and gets 403 with a reason when it asks for: a provider-side tool (any tool type the client
  does not run itself; Anthropic and OpenAI tool search over the request's own tools counts as the client's), a remote
  MCP server, a provider container, or a stored object (file ids, URL sources, `previous_response_id`,
  `conversation`, a stored `prompt`, a stored response, `background`, item references, `cachedContent`, `fileData`).
  The Responses API stores a response unless the request sets `store: false`, so the OpenAI route refuses a request
  without it; the ChatGPT route, whose backend refuses to store, refuses `store: true` only. An input item with an
  `id` but no `type` or `role` counts as an item reference. On
  the Responses routes (OpenAI and ChatGPT) the tools any input item declares, whatever its type, are checked like the
  top-level `tools`: the Responses Lite shape (`X-OpenAI-Internal-Codex-Responses-Lite`) carries the request's tools
  in an `additional_tools` input item (`TestInputItemToolsRefused`). Likewise the tools of an input item's
  content and output parts, and the `tools`, `mcp_servers` and `container` of each Anthropic message (a
  mid-conversation system message among them), are checked as at the top level (`TestMessageLevelToolsRefused`).
  Every object under the Responses `input`, whatever its item or part type, is checked for file ids, file URLs,
  non-`data:` image URLs and item references, so a one-object `computer_call_output` output or a new item shape
  cannot hide them; a function tool's parameter schema is not walked. A field the checks walk (`messages`, `tools`,
  `content`, `system`, `input`, `output`, `contents`, `parts`, `systemInstruction`, `functionResponse`,
  `generateContentRequest`) that holds a JSON type they do not read there is refused, as is a list element that is
  not an object: skipping it would pass whatever it held, and Google's JSON mapping may read one object where a list is
  expected (#340; `TestUnexpectedJSONTypesRefused`). The types a field takes pass: text for a message's content, the
  Responses `input` and a tool output; one object for an Anthropic block's content (a server tool's result) and a
  Responses tool output. Gemini lists are arrays only, as every captured CLI request sends them. An
  object with a duplicate key is refused, and a key equal to a checked name up to case (Unicode simple folding, as
  Go's `encoding/json` matches) and underscores (Google's JSON takes snake_case and lowerCamelCase) counts as that
  name; two such spellings in one object are refused. The checked bytes are forwarded unchanged. The repo-only host
  policy key is `provider_tools`, with the fixed vocabulary `web_search`, `web_fetch` and
  `code_execution`; any other value is a policy error. It reaches the forwarder as `--provider-tools` from both
  routes' forwarder start, `emu policy show` lists it, and the session banner says `provider-side tools refused` or
  `provider-side tools allowed: ...`. A codex session with a held key gets `-c web_search="disabled"` unless the key
  allows `web_search`, so its plain turn asks for no tool the forwarder refuses. The repo-only key `allow_betas =
  ["name-YYYY-MM-DD", ...]` (owner decision, #226) adds beta names to the Claude route's allowlist for that
  repo's sessions: each must match `name-YYYY-MM-DD` and must not be a provider-tool beta (`web-search-`, `web-fetch-`,
  `code-execution-`), else a policy error. It reaches the forwarder as `--allow-betas` from both routes' forwarder start
  (the container's `docker run` args and the VM host's `emu-keyproxy`), as `provider_tools` does, and `emu policy show`
  lists it.
- **Reason:** Owner decision: refuse provider-side tools by default, re-allow named ones by host policy.
  Those request fields make the provider's servers act for the session on the owner's key: a two-way channel to hosts
  outside the allowlist that Squid logs only as the provider's host, and, through stored objects, a channel between
  repos that share a key. The refusal text names what was refused, never the policy key (#188: refusals at security
  gates do not name the override). Refusing, rather than forwarding a re-encoding, keeps the bytes the provider reads
  the bytes that were checked.
- **Consequence:** The header, beta and tool allowlists track the pinned CLIs and need review on every pin bump; a new
  beta or tool type fails visibly with 403. The request fixtures under `internal/keyproxy/testdata` are captured
  from one plain turn of each pinned CLI in emu's session image against a local listener in a
  `--network none` container: Claude Code 2.1.334 (`claude -p hello`, subscription-token form), codex-cli 0.173.0
  (`codex exec hello`) and gemini-cli 0.72.0 (`gemini -p hello`: its routing classifier's `generateContent` and the
  turn's `streamGenerateContent`); testdata/README.md has the method and the trimming. Every captured body passes
  the body policy. The header allowlist holds the headers the CLIs send, none of
  which re-scopes the key, makes the provider act for the session or carries a host value:
  `Anthropic-Dangerous-Direct-Browser-Access` only asks the API for CORS response headers, which nothing in a session
  reads; `X-OpenAI-Internal-Codex-Responses-Lite` selects the Responses request shape codex 0.172.0 sends, its tools
  in an `additional_tools` input item, which the body policy checks like the top-level tools (above), so the shape
  reaches no tool the policy refuses; `X-Gemini-Api-Privileged-User-Id` is gemini-cli's installation id, a random
  UUID kept in the session's own HOME (`~/.gemini`), not the host's, that names no project or account;
  `Accept-Language` (`*`) and `Sec-Fetch-Mode` (`cors`) are fixed defaults of gemini-cli's fetch and say nothing
  about the host. The beta list is read from the 2.1.331 binary's registry, including
  `mid-conversation-system-2026-04-07` (a system message inside `messages`) and
  `token-counting-2024-11-01` (the SDK's count_tokens beta, on an allowlisted path), and leaves out the registry's
  `advisor-tool` and `web-search-results-only` (provider-side tools; the latter passes with `web_search` allowed, as a
  `web-search-` beta), `tool-provenance` (Claude Code Remote), and `resumption` and `subagent-review`, whose effect
  the binary does not show (`allow_betas` admits them for a repo that needs them). Codex tries its Responses
  WebSocket seven times against the listener's 403 and then sends the turn as an HTTPS `POST /v1/responses`, so no
  WebSocket support is needed. The forwarder container's memory cap is 256m: it holds a
  body of up to 32 MiB while it parses it. A session whose login lives in HOME is not filtered: it talks to the
  provider directly. With a held key the session cannot reach the provider hosts itself, so the filter binds (D-027).
  The `allow_betas` key lets the owner extend the beta allowlist without a release; a new beta still needs it or a
  code change.
- **Rejected:** stripping the refused fields and forwarding the rest (the client would not learn why its tool failed,
  and the forwarder would re-encode); a denylist of known provider tools (a new tool type would pass); a policy key per
  provider (one vocabulary covers the three providers' equivalent tools).
- **Amended (#350):** the 32 MiB body is read under a bound, because on the VM route the forwarder is a plain host
  process with no memory cap and a guest could pin 32 MiB per stalled connection. A body must arrive within 60 s
  of the read starting (else 408), and at most 16 bodies are read at once across the forwarder's providers (the
  17th request gets 503). The MCP gateway has the same shape for its 1 MiB body: 30 s and 16. A refused request, or
  one that timed out, gets `Connection: close` and an expired read deadline, so the server does not wait to drain a
  body a stalled client never sends. The deadline is cleared after a good read, so a response streams as long as the
  provider sends (`TestStalledBodyReleased`, `TestBodySlotsFull`, `TestStreamingResponseOutlivesBodyDeadline`).
- **Amended (#407):** a `code_interpreter` tool's `container` passes only as a new one (`{"type": "auto"}`) given
  no `file_ids`; a string (a stored container), another container type, stored files and any other JSON type are
  refused. A `local_shell_call` action's `env` maps the names of the variables the
  client sets to their values, so its keys are not checked as field names (a variable `FILE_ID` is not a
  file id); its values must be strings, so nothing the walk checks can sit under it, and the rest of the
  action and an `env` under any other item type are walked as before (`TestLocalShellEnvNamesAreNotFields`). An
  Anthropic code execution result that lists the files the code wrote by `file_id` stays refused when replayed on
  the next turn with `code_execution` allowed: those are stored files, and the forwarder cannot tell a replay from a
  reference to another repo's file.

### Per-tool egress; the key forwarder is the only route to the provider's API host (#186) {#D-027}

- **Decision:** A session reaches only its own tool's vendor hosts: claude `proxy/allow-llm-claude.txt`, codex
  `proxy/allow-llm-codex.txt`, gemini `proxy/allow-llm-gemini.txt`, plus the
  owner's `allow_llm` (its own list, `allow-llm-extra.txt`, for every session of both profiles) and on `dev`
  `allow-dev.txt` with `allow_dev`. With a key the forwarder holds, the session's own listener refuses the provider's
  API host (the forwarder's fixed upstream: `api.anthropic.com`, `api.openai.com`, `generativelanguage.googleapis.com`),
  ahead of every allow rule, `allow_llm` included; only the forwarder reaches it, through a `keys` listener (3130)
  whose list is the three API hosts and which no session may use. Enforcement is by source address on the container
  route: each profile's pool is split into eight equal slices, one per class (claude, claude held, codex, codex held,
  gemini, gemini held, shell) and the last for key forwarder networks; a session's network comes from its class's
  slice, and a held-key session's forwarder gets a second network, `<session>-keysnet`, from the keys slice, which
  only the forwarder and Squid join (the proxy under the alias `emu-proxy-keys`, so the forwarder, on both networks,
  reaches it there). On the macOS VM route it is by listener: one published listener per profile and class
  (3132-3145), the tunnel's `-R` targets the session's, and the host forwarder's `HTTPS_PROXY` is the published
  `keys` listener. Owner decisions: `shell` sessions get no vendor host, on `llm` and on `dev`; `dev`
  splits per tool as `llm` does. `EMU_NET_POOL_LLM` / `_DEV` stay the knobs; a pool smaller than /25 cannot be split
  and is refused with the fix. `emu policy check HOST` reports per profile and tool (`--tool` narrows it) and notes a
  held-key session's API host; `emu denied --allow` refuses only a host every session of the profile already reaches.
  The start self-checks of both routes check the class's hosts (D-011, #198).
- **Reason:** Each tool receives only its own keys (#47); without per-tool egress a claude session could
  reach OpenAI's and Google's hosts, `www.googleapis.com` among them. And a held-key session could CONNECT to the
  provider's API host itself, with any other credential, making the forwarder's path and request policy (#185)
  advisory. `shell` gets no provider key, so it needs no vendor host (owner decision); one rule on both profiles is
  simpler to state and check (owner decision). The second network reuses the mechanism docs/design-mcp-gateway.md
  5.4 chose for the MCP gateway. One `keys` listener for the three providers suffices: a forwarder sends only to its
  own fixed upstream, and no session can use the listener. The keys slice comes from each profile's pool rather than
  a third pool, so no new knob is needed.
- **Consequence:** A session with a login in HOME (no held key) still reaches its provider's API host directly, and
  its vendor's other hosts (claude.ai, chatgpt.com, `www.googleapis.com`) stay upload channels for an attacker's
  account. Each class has an eighth of its profile's pool: 128 concurrent sessions per class with the
  default /18 pools. The proxy publishes 15 host ports (3130, 3132-3145; `EMU_PORT_BASE` moves them, 1024 to
  65518) and not 3128; 3131 stays free for the MCP gateway. Pools of /26 to /28
  are refused. A held-key container session has a second network; `emu watch`, the network sweep
  and the forwarder cleanup remove it. Not run yet: `just integration` (`TestSessionNetworksIsolate`,
  `TestSessionCannotResolveExternalNames`, `TestSelfCheckRefusesWrongClassNetwork`, `TestVMListenersPerTool`, the
  key forwarder session tests) and a VM session; whether a dual-homed forwarder resolves the alias only on its keys
  network, and the per-class start-time cost, are unverified until then.
- **Rejected:** a listener per class on the container route (the source slice already decides; two container
  listeners suffice); a third pool and `EMU_NET_POOL_KEYS` (one more knob for the same isolation); one `keys`
  listener per provider (three more ports, no gain while the forwarder's upstream is fixed); keeping the union of the
  vendor lists for `shell` or `dev` (owner decisions above); an empty-file ACL for an empty `allow_llm` (Squid warns
  about an empty ACL, so the rules are left out instead).

### Gemini folder trust is off in every sandboxed session (#164) {#D-028}

- **Decision:** Every Gemini session on the docker and macOS VM routes gets `GEMINI_CLI_TRUST_WORKSPACE=true`, held
  key or not. `Tool.SandboxEnv()` names it and `driver.SessionEnv` adds it, so both routes share one value.
  gemini-cli 0.71.1 reads it before any settings file and then treats the workspace as trusted, which is folder trust
  off in effect. Only the api-key auth selection stays tied to a held key (`GEMINI_CLI_SYSTEM_SETTINGS_PATH`, the
  docker image's `image/gemini-held-key.json` and the golden's copy). The name is reserved against repo policy env
  (`driver.ReservedEnv`).
- **Reason:** `gemini -p` exits 55 in a folder it does not trust, whatever the login, so trust is off for every
  session, not only held-key ones (#132). The sandbox, not the CLI's folder prompt, is the boundary (owner
  decision).
- **Consequence:** The variable is set by `emu run` and needs nothing from the image. The user's own `~/.gemini`
  settings are never written, and a `security.folderTrust` setting there has no effect. The VM sessions were
  covered by unit tests of the session environment, not run (#164's real-session checks ran on the docker route only). A
  pin bump that drops or renames the variable brings back exit 55 in untrusted folders; check `gemini -p` in a fresh
  workspace on each bump.
- **Rejected:** a second system settings file: `GEMINI_CLI_SYSTEM_SETTINGS_PATH` names one file, so trust for every
  session plus auth for held-key sessions would need two image files, the held-key one repeating the trust setting, and
  an older image would lack the new one. The variable composes with the held-key file as it is.

### Host-side MCP gateway for remote servers (#110) {#D-029}

- **Decision:** Design: docs/design-mcp-gateway.md; the real-server check is on the owner's list with
  #135. Remote MCP servers only, reached through
  `emu-mcpgw`, a gateway emu owns that holds the credentials; stdio servers on the host are refused. (1) Policy lists
  per-server `read`, `auto` and `write` tool names; annotations are hints shown by `emu mcp tools`. (2) Writes are
  queued; the agent gets an `isError: true` "queued as mcp-ID" result at once, so unattended runs queue writes and
  the owner files them in the morning. (3) The gateway's egress is a dedicated `mcp` Squid listener that session pools
  cannot use. (4) OAuth tokens are records in #173's `internal/secretstore` store `$EMU_STATE/mcp/tokens.env` (mode
  600, dotenvx-encrypted at rest when the owner encrypts, key in the Keychain), excluded from Time Machine, read and
  written through a small `SecretStore` interface (`Get`, `Set`). (5) Client registration goes in order:
  Client ID Metadata Documents with a document emu hosts at `https://jpease.github.io/emu-client/mcp-client.json`
  (the public repo jpease/emu-client), then
  Dynamic Client Registration, then a `client_id` from policy; otherwise the login stops and says why. From the
  security review (epic #183): (6) the gateway decodes strictly (duplicate names refused at every depth, exact
  names, valid UTF-8, numbers as written) and forwards and queues a re-encoding of what it classified, never the
  client's bytes; (7) a third class `auto` runs low-risk writes unconfirmed within a per-session budget and is logged
  as `auto`, repo-only `mcp_pins` bind named arguments to listed values, and a `dev` session gets no gateway unless
  the repo sets `mcp_dev`; (8) queued calls are filed by `emu mcp file`, never `emu outbox`; `n` records a decline
  that `--yes` skips, `--yes` never files a changed definition, and filing needs a terminal unless the server sets
  `unattended_writes`; (9) policy `scopes` and `issuer` bound a login, which prints the authorization host and scopes
  before the browser opens, and a tool whose definition hash differs from the owner's last approval is hidden until
  re-approved, with schema strings cleaned and bounded and `icons` and `_meta` dropped; (10) a per-session rate limit
  (20/s, burst 100), coalesced refusal lines and an 8 MiB event cap after which the gateway fails closed.
- **Reason:** The owner, not the server, decides what runs unconfirmed, and annotations are untrusted by the
  specification. A queue works unattended. A separate listener means enabling a server grants a session nothing but
  the gateway. Files match the env file's protection without cgo. Metadata documents are the method the specification
  prefers. Decisions 6 to 10 close the five findings of the security review: decoder disagreement between
  classified and forwarded bytes, account-wide reads and writes spelled `read`, a shared `--yes` that files declined
  calls, unbounded scopes and silent definition changes, and a session that can fill the host's disk. Owner
  decisions on #110.
- **Consequence:** The agent never sees a write's result in the session that made it, so a write that depends on an
  earlier write needs a second session. Tokens are plaintext at rest until the owner encrypts the stores. The Squid
  change adds a listener, a pool and a second network per docker session. The published metadata URL can never
  change. Every server's tools need approving once, and again after any definition change. Pins do not parse
  free-text arguments. The gateway answers server requests and `input_required` results with errors, so servers that
  need sampling, elicitation or roots do not work through it.
- **Live check (#110), Linear:** `emu mcp login linear` against `https://mcp.linear.app/mcp` works. Linear's tokens
  hold ':', so the login and the gateway check them with `keyproxy.CheckBearer` (visible ASCII but quote and
  backslash) rather than the provider-key character set. `emu mcp tools
  linear` (79 tools, all hidden until listed) and `--approve` of seven worked. A claude session with
  `--allowedTools 'mcp__emu-linear__*'` called `whoami` and `list_teams` and answered with the workspace and team on
  the container route (the `-mcp` sidecar) and the macOS VM route (the host gateway); `emu mcp log` recorded each call
  as `read forwarded`. Without `--allowedTools`, claude's own `-p` permission check refuses the calls before they
  reach the gateway. A session's `save_comment` was queued, not sent, and `emu mcp file`
  ran it on the host after the owner confirmed; the comment appeared in Linear. omp reached the gateway too
  (`whoami`, `list_teams` forwarded). Codex 0.172 speaks only revision 2025-06-18, which the gateway handles like
  2025-11-25 (design 6.1). Gemini was not run (no key).
- **Rejected:** Annotations deciding read versus write, which lets a compromised server mark a destructive tool
  read-only. A synchronous `emu mcp approve` prompt, which never works unattended. MCP hosts on the session's own
  listener, which makes each one an upload channel for every session. Keychain storage, which any same-account process
  can read back through `security` [INFERENCE], and an external secret manager, which must write back every rotation.
  Registration by pre-registered `client_id` only or by Dynamic Client Registration only, which leave out servers
  that offer just the other method. Forwarding the client's bytes after a check. The `read` list as the unattended
  write list. A flag on `emu outbox` sharing its `--yes`. Logging a changed definition only. Rotating the audit log,
  which lets a session erase its trail.

## Import

### Imported commits are untrusted; no checkout or merge {#D-030}

- **Decision:** `emu import` exports a bundle from a network-less container, fetches its objects on the host with hooks
  disabled and fsck on, and stores branches as `refs/agent/<slug>/*`. Nothing is checked out or merged.
- **Reason:** Every imported commit is untrusted code (docs/concepts.md; #16).
- **Consequence:** A branch that changes git hooks or agent and editor config blocks the whole import. Uncommitted work
  lands on `emu-wip-export`, and commits on a detached HEAD or mid-rebase land on `emu-detached-head` or
  `emu-rebasing-head`.
- **Reopened (#259):** import still checks out and merges nothing; an owner-confirmed `emu land` may merge one reviewed
  commit (D-125).
- **Update (#336):** the bundle's header is written by the sandbox, so its branch names are checked before the fetch
  as `--branch` values are (`repo.ParseBranchName`, git-check-ref-format(1) plus no `HEAD` or leading `-`); one that
  fails refuses the whole bundle. Without the check, a name holding `:` would make the fetch's source refspec
  `src:dst`, and git would write that ref (`refs/heads/*`, `refs/replace/*`, `refs/tags/*`) before any gate ran.

### Import prunes stale refs {#D-031}

- **Decision:** `emu import` prunes stale `refs/agent` refs when it writes a bundle, in the same `update-ref` transaction as the new refs, so a failed
  update leaves every previously imported ref in place (a ref that a new ref's directory replaces is deleted first and
  put back on failure). A bundle whose branch names differ only by case is refused on a
  case-insensitive volume before anything is written.
- **Reason:** Without pruning, a renamed branch makes every later import fail (#33).

## Code structure

### Host CLI in Go; root-owned and guest helpers stay Bash {#D-032}

- **Decision:** The host CLI is one Go binary (`cmd/emu`, logic in the packages under `internal/`) named `emu`, with
  subcommands. The root-owned pf helper `vm-pf`, its installer and the guest scripts in `vm/host/` remain shell.
- **Reason:** Workspace registry, JSON state, subcommands and flag parsing are awkward in Bash, and the reviews need
  to run against the shipped code (#15).
- **Consequence:** The Bash helpers must stay small and auditable and run under the system bash 3.2.
- **Rejected:** Moving the root-owned helper (`vm/host/vm-pf`) into the Go binary (#66): for one helper of about 200
  lines, a compiled root binary is harder to audit and the one-language argument does not apply (owner decision).

### The binary carries its assets; no checkout at run time {#D-033}

- **Decision:** `compose.yaml`, `image/`, `proxy/`, `vm/host/` and the key forwarder's sources are embedded in the
  binary (`go:embed`, root package `emu`). On each command emu writes them to `~/.local/state/emu/assets/<content
  digest>/`, rewriting any file whose content, type or mode differs from the embedded copy, and runs compose, `docker
  build` and the installers from there. `emu version` prints the Go build stamp (module version, commit, `-dirty`) and
  the asset digest.
- **Reason:** emu must not depend on a git checkout (#63). Rewriting on every use means a file edited
  on disk never reaches docker or `sudo`. Each version gets its own directory, so two emu versions running at once
  don't overwrite each other's files.
- **Consequence:** Editing `vm/host/` or `proxy/allow-*.txt` takes effect only after `just build`; user allowlist
  additions are `allow_dev` and `allow_llm` in `~/.config/emu/policy.toml`. `emu vm doctor` compares the installed
  `vm-pf` with the binary's copy. Old asset directories are not pruned (about 100 KB each).
- **Not done yet:** signed releases with checksums and a Homebrew tap, held until emu is tested (#63; see "Release
  distribution held" below).

### The name `emu` {#D-034}

- **Decision:** The tool and its binary are `emu`, for "enclosing mechanism for untrusted agents"; the Go module is
  `github.com/jpease/emu`. `emu run` and `emu import` are the run and import commands, and every other command is an
  `emu` subcommand. Every installed and persisted name uses `emu`: `~/.config/emu`, `~/.cache/emu`,
  `~/.local/state/emu`, the image `emu:latest`, the compose project `emu`, the launchd label `com.emu.reap`; Docker
  volumes, networks, labels and containers are `emu-*` and `emu.*` (`emu-ws-<slug>`, `emu-home-<slug>`, `emu-proxy`,
  `emu-egress`, `emu-proxy-log`, `emu.deadline`); variables are `EMU_*`; exported branches are `emu-wip-export`,
  `emu-detached-head` and `emu-rebasing-head`.
- **Reason:** Owner decision (#60): one command, a name unlikely to clash with another command in a user's shell, and
  consistent naming across the project.
- **Consequence:** The GitHub repository keeps its name.

### One command table for parsing and completions {#D-035}

- **Decision:** `commandRoot` in `internal/cli/command_table.go` lists every command with its flags, value hints and
  operands. `ParseCommand` dispatches through it, and `emu completion zsh|fish` prints a static script generated from it
  by pure functions.
- **Reason:** Owner decision (#5, #59): static scripts, no Docker query per Tab press, and no list that can drift from
  the real surface.
- **Consequence:** Tests fail when the table and the parsers disagree: each listed flag must be accepted, `emu run`'s
  table must equal its flag map, and every option a usage text names must be in the table. Per-command parsers remain
  hand-written.

### `--json` on the listing commands (#111) {#D-036}

- **Decision:** `emu ls`, `review`, `denied`, `allowed` and `policy show` take `--json`: one indented JSON document on
  stdout, snake_case keys, empty lists `[]`, unmeasured numbers and dates `null`; notes and warnings stay on stderr.
  Each command builds its document from the same data its text is rendered from, never by parsing the text. `denied
  --allow --json` is a usage error. `policy show --json` lists every setting as `{key, value, source}` with the source
  string the text prints; the global-only allowlists are separate arrays without a source.
- **Decision:** `review --json` carries per-file line counts (`git diff --numstat`) and the commit list, not the patch,
  even with `--branch`: the patch is untrusted agent text that scripts should not have to carry or sanitize, and git or
  the text mode shows it. A repo with nothing imported stays an error in JSON mode, as in text mode.
- **Decision:** The `--json` value is read before the command's own parser (`sys.TakeFlag`), so the existing parsers and
  their error texts are unchanged.
- **Reason:** #111: scripts, scheduled runs (#109) and agents should not parse text.

### pf rules, Squid, Dockerfile and compose stay declarative {#D-037}

- **Decision:** Those files are configuration, not generated by the CLI.
- **Reason:** Owner decision (#15).
- **Consequence:** `emu vm install` copies `vm-pf`, which holds the pf rules, root-owned into
  `/usr/local/libexec/emu-vm`.

### Docker through its CLI, behind one wrapper {#D-038}

- **Decision:** `emu` keeps invoking the `docker` CLI; every call goes through one typed wrapper with docker resolved to
  an absolute path (#65). `go.mod` takes no dependency for this (see the next entry for the one it has).
- **Reason:** Owner decision. One wrapper fixes the scattered calls and PATH injection; the CLI itself needs no
  replacing.
- **Consequence:** Container exit and deadlines are still detected by polling; there is no event stream. `Docker` /
  `DockerContext` in `internal/docker/docker.go` resolve the CLI once (PATH, then Homebrew, `/usr/local/bin`,
  `~/.docker/bin`, Docker.app), so the `com.emu.reap` LaunchAgent needs no PATH override.
- **Rejected:** A hand-rolled Engine API client (owning an HTTP client against a moving API); the Docker Go SDK (a large
  dependency tree to pin and audit in a security tool).

### Run defaults in a host policy file, parsed with BurntSushi/toml {#D-039}

- **Decision:** `~/.config/emu/policy.toml` holds run defaults (`net`, `mem`, `cpus`, `timeout`, `min_free`,
  `max_build`, `tool`) globally and in `[repo."ABS PATH"]` tables, plus the global-only extra allowlist hosts
  `allow_dev` and `allow_llm`. Precedence: flag, repo table, global keys, built-in default. `emu policy show [repo]`
  prints what `emu run` applies, from the same code. Unknown keys and invalid values are errors naming the table and
  key. It is parsed with `github.com/BurntSushi/toml` v1.6.0, the module's first and only dependency.
- **Reason:** Owner decision (#67). Policy is never read from a repo, so an untrusted repo cannot widen
  its own egress or caps. Allowlist hosts stay global because one proxy serves every session; per-repo hosts would
  need a Squid ACL per session subnet and a reload on every start. TOML gives editor support; the library is MIT,
  has no dependencies of its own, has no OSV advisories for v1.6.0, and only parses a file the owner writes.
- **Consequence:** `emu run` with no tool name takes the policy's `tool`; a lone argument that is not a tool name is
  the repo. `--yolo` cannot be set by policy (owner decision): skipping permission prompts stays a typed flag.
- **Rejected:** An in-house TOML subset (about 150 lines to own, escapes included); plain `key = value` (no editor
  support); per-repo allowlist hosts.
- **Reopened (#259):** stands for `emu run` and schedules; a delegated task takes the tool's no-prompt mode from the
  repo-only `task_yolo`, default true, which no caller can set (D-139).

## Operations

### Release distribution held until emu is tested (#63) {#D-040}

- **Decision:** Developer-ID signing, notarization and a Homebrew tap wait until emu has been tested.
- **Reason:** Owner decision. The signing identity and tap repository are open (see D-033).
- **Consequence:** Releases are built from source with `just build` and `just install`. `emu vm doctor` checks the
  installed `vm-pf` against the binary's copy (#25).
  - Open-sourcing checklist. Before the repo goes public:
    - enable GitHub private vulnerability reporting (SECURITY.md already points reporters to it);
    - close the security issues of epic #183, which describe unfixed weaknesses in detail, or move what remains to
      private security advisories.

### Backup: push unpushed branches, keep the Time Machine exclusion (#13) {#D-041}

- **Decision:** Unpushed branches are pushed to their remotes, and the existing Time Machine exclusion of the external
  volume that holds the repos and their build output stays in place.
- **Reason:** Owner decision on #13.
- **Consequence:** Regenerable VM images are not backed up (see D-043).

### Heavy-load verification only in a capped container {#D-042}

- **Decision:** Heavy-load checks run only in a Docker container capped with `--cpus`, not directly on the host.
- **Reason:** Owner decision.
- **Consequence:** Heavy-load results come from the container's cap.

### VM driver design choices (#61, design in docs/design-vm-driver.md) {#D-043}

- **Decision:** Owner decisions on the driver design:
  - The pf anchor is loaded by a root-owned Bash helper `vm-pf up|down|check` with no arguments and a sudoers rule
    for exactly those commands, only while an emu VM runs. A signed root-owned binary (#66) or an SMAppService
    daemon is revisited once signed releases exist.
  - `--net` is enforced by an `ssh -R` tunnel per session, with the profile set by the host's ssh arguments and pf rules
    that do not depend on the guest address. Acceptance includes a throughput test; the per-guest-address pf redirect
    verified in the #62 spike is the fallback.
  - The VM tool is a Swift `emu-vm` in this repo, built and ad-hoc signed by `just`, installed beside `emu`.
  - The driver interface is introduced inside `internal/emu` first, then the package is split along it.
  - A VM session exports its workspace to a host store on stop and the clone is deleted.
  - A third concurrent macOS session is refused with the holders named; `--wait` queues.
  - VM `--mem` and `--cpus` have no built-in default; policy sets them per host.
  - Guest-to-guest traffic is tested first; if guests reach each other, an inbound filter set in golden provisioning
    closes it.
  - There is no migration tooling: emu is pre-release, so VM workspaces start empty.
- **Reason:** Smallest standing root surface, a profile a rooted guest cannot change, and no migration code in a
  pre-release tool.
- **Consequence:** The proxy-path text in D-003 (#62; pf redirect per guest address) describes the fallback, not
  the chosen path.
  A VM `--mem` (flag or policy) below 4 GiB is refused before the clone (#166): `emu-vm install` reports the image's
  minimum as 4 GB, and a 1 or 2 GiB guest never brought vmnet's bridge up, so the session failed a minute later with
  "no bridge carries 192.168.64.1/24". `--cpus 1` boots, so `--cpus` has no floor.
  `vm_dir` is owner-only (#200): the golden holds the guest's host key, `/etc/kcpassword` and the admin's password hash,
  and sessions boot the newest golden by name, so another account able to read or write `vm_dir` could open or replace
  every session. `vmDirProblems` refuses a `vm_dir` not owned by the caller, with any group or other mode bit, or on a
  volume with `MNT_IGNORE_OWNERSHIP`, each naming the fix. Bundles are created and cloned 0700 with 0600 files
  (`emu-vm` and `os.Chmod` after each clone, also on the base and golden before cloning, which fixes older ones);
  `emu vm doctor` lists entries owned by another account. Encrypting the golden and verifying its image against a
  digest are not done.
- **Rejected:** Argument-taking helper or SMAppService daemon now (signing and app bundle); pf redirect as the primary
  path (per-session privileged arguments); cgo or an embedded Swift binary; splitting packages first; persistent
  per-repo clones; queueing by default.

### Scheduled runs: `emu schedule`, one LaunchAgent per schedule (#109) {#D-044}

- **Decision:** `emu schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--yes] -- RUN_ARGS...`, `ls` and `rm`
  (macOS only; elsewhere they refuse). Each schedule is a LaunchAgent `com.emu.schedule.<name>` whose
  `ProgramArguments` are `~/.local/bin/emu --no-input schedule tick <name>`. The command lines are fixed at add time in
  a JSON record in `<state>/schedules/<name>.json`; the tick reads it and runs `emu --no-input run RUN_ARGS REPO` and,
  only when it exits 0, `emu --no-input import REPO`, as argv, logging timestamped lines to
  `~/Library/Logs/emu-schedule-<name>.log`. `add` shows both lines and asks (`--yes` skips; `--no-input` without it
  refuses). RUN_ARGS are checked by emu run's parser; the repo comes only from `--repo`; `--fresh` is refused; a line
  without `--net` gets `--net llm`. `--every` is at least 15m. The record also feeds `ls`, which shows each log's last
  line. launchctl (`bootstrap gui/<uid>`, `bootout gui/<uid>/<label>`) runs behind an interface so tests use a fake.
- **Reason:** Issue #109, option (a). launchd already runs `emu reap`; a stored, shown command line keeps `--yolo`,
  which policy cannot set, a visible per-schedule choice. One session per repo means a busy repo makes `emu run` refuse,
  so the tick is skipped with its status and a log line. Importing only after a clean exit keeps the busy case from
  running a second refused command; import never merges, so review stays manual. The 15-minute floor keeps
  unattended runs from loading a shared or busy machine. The tick is a hidden emu command (owner decision)
  because the load, quiet-hours and notification logic is testable Go, not shell; the stored arguments
  reach emu as an argv, so no shell parses them. The plist is XML-escaped with `encoding/xml` (characters XML cannot
  carry are refused rather than replaced). The job gets the `PATH` `add` saw because launchd's default lacks docker,
  git and gh. `--net llm` is the issue's proposed default for unattended runs.
- **Consequence:** A run that exits nonzero for any reason, including a tool stopped by `--timeout`, imports nothing;
  `emu import` brings that work back by hand. Ticks skip under load (#169: 1-minute load average above the core count,
  or `--max-load N`) and in quiet hours (#170: `--quiet HH:MM-HH:MM` per schedule, else the global policy `quiet` key,
  read at each tick; the schedule's window wins; both may wrap past midnight), logging `skipped: <reason>` in the
  last-result format; `--notify` (#168) shows every result as an osascript notification, the text passed as argv.
  The log is bounded (#196): session output is sanitized, prefixed `  | ` and capped at 4 MiB per tick, `ls` reads only timestamped lines, and a tick rotates a log above 64 MiB to `<log>.1`. Rejected: keeping full transcripts. A schedule runs whatever `~/.local/bin/emu` is at the time, and a moved repo makes each
  tick fail in emu run.
  A tick whose `emu import` exits nonzero (#190) records that in `<state>/schedules/<name>.last.json` and pauses the
  schedule: later ticks skip (`the last import was refused; run emu import <repo> or emu schedule resume <name>`)
  until a manual `emu import` of the repo succeeds (the CLI clears it) or `emu schedule resume NAME` does; a refused
  import notifies whatever `--notify` says, `ls` shows `paused: last import refused`, and the log and notification
  name created, moved (old and new id) and removed refs, at most three names each, sanitized. Any nonzero import
  pauses, not only a policy refusal, so a failing import never repeats a run that spends the held key.
- **Abnormal session endings pause a schedule (#228):** a tick whose session ended in `signal`, `egress-lost`,
  `vm-exited` or `idle-timeout` is counted in `<name>.last.json`; any other ended tick resets the count.
  - **Decision:** 3 consecutive abnormal endings (N fixed, owner decision) pause the schedule like a refused import
    and notify whatever `--notify` says.
  - **Reason:** a timer otherwise re-runs a dying session forever (a dropped tunnel, a dead VM), spending the held key
    each time.
  - **Consequence:** `emu schedule resume NAME` clears it; a manual import does not, since it does not address the
    cause. `ls` and its JSON (`paused_reason`) and the log name the reason.
  - **Rejected:** a configurable N; queueing or retrying the tick (failure count only, see the queueing rejection
    below); counting `deadline`, `oom` or `disk-floor`, which the owner chose, not the environment, to end.
- **Rejected:** `sbx schedule` (Docker Sandboxes; cloud-only: it starts a cloud sandbox from a kit and cannot drive
  local sessions); a documented launchd or cron recipe (it cannot do the busy-repo skip, the import or the minimum
  interval); queueing a tick behind a live session (one session per repo; a queue would run stale work late and hold a
  process for hours); a `/bin/sh` script in the plist (its load, quiet-hours and notification logic could not be
  tested as Go).
- **Reopened (#259):** a delegated task keeps both rules: a full machine refuses, and a task starts on `--net llm`
  (D-127).

## Sibling-project decisions (owner)

Decisions taken on the issues the sibling projects filed (#73, #80, #93, #97). Status is stated per entry; "decided"
means recorded here and not claimed in the code.

### Session-to-push handoff: import, review, host push; no `emu push` (#77, shared with #84) {#D-045}

- **Decision:** The supported flow is `emu import`, then `emu review`, then a push from the host with the host's
  credentials. Check attestations and verified-cache pre-push stamps are regenerated on the host, on the imported SHA,
  not carried from the session. There is no `emu push` command. `api.github.com` stays denied in `--net dev` and a
  session has no `gh` (shared with #84). Status: documented in docs/concepts.md.
- **Reason:** A session cannot produce a valid attestation or stamp (its gate stops at the first stage that needs
  Docker; the stamp is written only by the host's wrapper after a clean-tree pass), and an untrusted session should not
  be able to. All three sibling repos agree. Gate scripts are repo files a session can edit, so review has to cover
  them before the host runs a gate from an imported branch.
- **Consequence:** The host re-runs the gate on code the owner has reviewed. Session commits are unsigned; signing
  happens on the host.
- **Rejected:** `emu push` (host credentials stay out of the flow's tooling until needed); carrying attestations with
  an SHA check (nothing valid to carry); read-only `gh` or a token with `api.github.com` allowlisted (the allowlist is
  hostname-level, so the token is exfiltrable).
- **Reopened (#259):** stands; emu lands at most into the checked-out branch and the owner pushes (D-128).

### Docker-dependent operations are host-only; no supervised service containers (#78) {#D-046}

- **Decision:** A session has no Docker daemon. Emu documents the operations it cannot do (`docker compose`,
  `docker build`/`run`/`exec`/`info`, daemon-dependent stages such as image boot checks, compose lanes, conformance
  runs, container cross-platform checks) and a repo marks those stages host-only. Status: documented in
  docs/concepts.md.
- **Reason:** A daemon or socket in the session breaks the isolation (no caps, no-new-privileges, read-only root). No
  sibling repo needs service containers: servers a gate needs can be processes in the session via the image extension.
- **Consequence:** Repos keep Docker stages on the host and CI.
- **Rejected:** A supervised "service" notion (policy-declared sibling containers, lifecycle, caps, reaping): a larger
  feature that no case forces.

### Licensed read-only datasets stay host-only (#89) {#D-047}

- **Decision:** Corpus QA stays on the host and CI. No emu change, and no licensed data enters a session. Status: no
  work needed.
- **Reason:** The licence terms, and the dev-egress exfiltration channel: a session with `dev` egress can send any file
  it can read to an allowlisted host.
- **Consequence:** An agent cannot run or debug the corpus lanes.
- **Rejected:** A read-only named volume with `emu data import`; `--include` of the data per run (5.1 GB per run).

### Policy `include` key (#88) {#D-048}

- **Decision:** The per-repo host policy file may carry an include list, applied like `--include` with a flag still
  adding to it. Status: implemented (`include = [...]` in a `[repo]` table; policy paths are copied first, then the
  flag's, once each; same resolve-twice and symlink checks, refused when build output; `emu policy show` lists them
  with their source).
- **Reason:** Same trust boundary as the other policy keys: host-owned, never read from the repo, so the repo cannot
  widen it. Without the key the flag must be typed on every run.
- **Consequence:** A stale or tampered included path reaches every session; the agent can edit its copy, but gitignored
  paths never import. The copy is repeated at every `emu run`. Measured on the host (synthetic tree of 613 MB in 19,053
  files, APFS, warm cache): `tar -cf` 1.1 s and a 654 MB staging tar in emu's temp directory, a plain `tar -xf` 3.8 s;
  the extraction into the Docker volume was not measured (it needs a container session).
- **Skip-if-unchanged not done:** the only record of what the workspace holds is in the agent-writable volume, so a
  skip would trust the agent to say its copy is unchanged, and a host-side stamp cannot see an edit made in the
  session. Revisit if the in-volume extraction proves slow.
- **Rejected:** Merging `include` and `context` into one key (see D-049).

### Policy `context` key: one-way, never exported (#94) {#D-049}

- **Decision:** A separate per-repo `context` key, distinct from `include`, for untracked agent-context files
  (`AGENTS.md`, `.claude/`, ...). Context is copied fresh at every session start, written to the clone's
  `.git/info/exclude`, never exported, and a path tracked on the host is refused. Status: implemented on the
  container route and in the macOS VM driver (applied after the include at every session start, from a host-side
  record in the store).
- **Mechanics:** At every session start a network-less container deletes the previous copies (the paths the host
  recorded in `$EMU_STATE/context/<slug>`, never a list read from the clone) and the current paths, moves in the
  host's copies, and rewrites one marked block in `.git/info/exclude`. A path the clone tracks (the agent ran `git add -f`) is replaced the same way, leaving the index and `HEAD` alone, with a warning naming it. Export
  and the status probe also get the context paths as patterns, so a session that edits `.git/info/exclude` still
  cannot export them. Context paths are literal names (glob characters refused) and may not overlap an include path.
  `emu sync` does not copy context: the next session start refreshes it.
- **Reason:** The semantics differ: `include` brings in untracked work the agent may continue and return; context is
  one-way input. Without exclusion, `git add -A` stages private agent configuration and every import blocks on risky
  paths.
- **Consequence:** Session edits to a context path are discarded at the next start. Untracked edits never reach the
  export commit. A session that force-adds and commits a context path does: import assesses it as a blocking change
  (`context <entry>: committed in the session`), only `--accept-risky` lets it through (`accept_risky_paths` does not,
  #184), and the next refresh replaces the work-tree copy while the next import keeps blocking until the workspace
  stops tracking it (`emu run --fresh`).
- **Rejected:** Extending `include` so every included path is excluded and never exported (a repo could no longer
  include an untracked draft and get the agent's edits back).

### Policy `siblings` key: read-only copies of directories beside the repo (#175) {#D-050}

- **Decision:** A repo-only `siblings = ["../../you/scripts"]` key lists host directories, relative to the repo
  root, that resolve outside it. Each is copied read-only into the session at the same position relative to the
  session's repo root (container route: `/work/repo`, so `/you/scripts`; macOS VM: `/Users/agent/work/repo`, so
  `/Users/agent/you/scripts`), so the repo's relative symlinks into a sibling checkout resolve. Both routes.
  Refreshed at every start, never exported or imported, size-capped and deny-listed like `home_seed` (the same
  checker: no credential or key names, no symlink leaving the directory, nothing of emu's own, 64 MiB), refused
  before anything is copied.
- **Mechanics:** The container route extracts the checked copy on the host into `$EMU_STATE/siblings/<slug>` and
  bind-mounts each directory read-only at its path in the session's container alone (like the GitHub context): not a
  write into the workspace or HOME volumes, so export, status and clean containers never see it. The VM route
  queues a tar and the guest paths in the store; the guest admin's `sudo` installs them root-owned with write bits
  dropped, deleting the paths the host's record names first. Root-owned top-level entries of the agent's home are
  left out of `home.tar`.
- **Reason:** Eight repos symlink helpers into `../../../you/scripts`; a commits-only clone has nothing there, so
  their gates failed with "helper missing". `include` refuses symlinks and `context` only takes paths inside the
  repo.
- **Consequence:** The relative position is kept exactly, never rewritten symlinks, so the placement depends on the
  route's root: a container path always starts at `/`, a guest path under `/Users`; entries that would land in the
  image, the volumes, `/emu-context`, the agent's startup files or emu's files are refused with the route's own
  message. A copy inside the guest's home is root-owned: the agent cannot edit or delete it. A recovered VM clone
  whose policy dropped an entry has it deleted at the next start from the record.
- **Rejected:** Mounting the host directory itself (a live view, no size cap or deny list, the session reading
  whatever the host adds); extracting into the workspace volume (a write outside the clone's own paths, reachable by
  export); rewriting the repo's symlinks (it would show as a change in every diff).

### Opt-in per-repo `base` ref (#81) {#D-051}

- **Decision:** A per-repo `base` policy key (a branch name), default off, seeds the host's trunk as
  `refs/remotes/origin/<base>` in the clone, never exported. Status: implemented on the container route and in the
  macOS VM driver (first seed, `--fresh` and `emu sync`).
- **Reason:** Range-based gates (`origin/main...HEAD`, merge-base) fail open or closed without a trunk ref. Trunk is
  normally reachable from the checked-out branch anyway, so the bundle grows little.
- **Consequence:** This is the one opt-in exception to the one-ref seed. A repo with a private trunk loses nothing
  because the default is off (the seed carries no other branch, #29, to avoid that leak). Export bundles `--branches`
  only and the status probe counts branches, `HEAD`, tags and stash entries (D-167) but not the base, so the base is never imported nor unimported work; no
  remote is configured and a detached seed stays detached (no local branch is made for the base).
- **Rejected:** Seeding trunk for every repo.
- **Amended (#398):** export bundles the branches only, and not the whole history at every import. Import
  gives the export the host's haves on stdin (`workspace.ReadHostView`: the ref tips, a sample of recent history and
  the recorded host head, as the status probe gets them); the bundle packs only the objects none of the haves the
  clone holds reach, and names the commits they build on as prerequisites, which `git bundle verify` refuses unless
  the repo holds them. Every branch is still listed, one whose tip the host already holds without objects, so import
  does not prune its ref (`git bundle create` would drop it, so the export script writes the bundle). The pack is not
  thin, so the pack the host keeps is the bundle's size and the free-space budget still bounds it. No import check
  depends on the haves: the reviewed and scanned range still runs from where the branch leaves the host's HEAD. The
  container export, which runs the workspace's git with the workspace writable, gets the host's commit ids as the
  macOS guest does. On the macOS route the bundle is made when the session ends, so a prerequisite the
  host drops before the import (a deleted ref, then `git gc`) refuses the import until the next session exports again.
- **Amended (#419):** the haves go to the workspace, which the session controls, so they hold only the host's `HEAD`
  and its history, the workspace's own `refs/agent/<slug>/` refs and the recorded host head, not the ids of the host's
  other branches. Work that builds on such a branch's commits (a seed with `--branch`, or a `HEAD` that moved to
  another branch since the seed and no host head recorded) is bundled in full. The macOS VM export records the host
  head too, so a host far ahead of the seed does not make the status probe list the seed history.

### Policy `build_output` key (#90) {#D-052}

- **Decision:** A per-repo host policy key lists extra build-output paths, with the same gitignore-style anchoring as
  the built-in patterns and never read from the repo. Declared paths count in `--max-build`, `emu ls` and `emu clean`
  and are not exported or counted as unimported work. Status: implemented (`build_output = [...]` in a `[repo]`
  table; directory patterns ending in `/`, several components only when anchored with a leading `/`).
- **Reason:** The built-in table is fixed in Go; large state such as `output/`, `.venv/` and `vendor/` is invisible to
  the size warning and to `emu clean`, and a session can fill the disk to the floor with it.
- **Consequence:** The host owner names the paths; the repo cannot. A declared path cannot be included. The built-in
  root-anchored patterns are also anchored at every directory holding the language's marker (gpy's
  `gpy-agent/Cargo.toml` gives `/gpy-agent/target/`), so a crate one directory down needs no policy entry.
- **Rejected:** Letting the repo's own files extend the table (an untrusted repo must not).

### Per-repo image extension from the host policy (#75, #87, #95) {#D-053}

- **Decision:** Per-repo tool sets come from an image extension point selected by the host policy file, never by the
  repo, built on the pinned base image and recording its own pin set. `cargo-nextest`, `cargo-deny`, `just` and
  `gitleaks` go in the base or a shared rust-dev layer. Status: implemented; the templates were built and checked on
  arm64 (image/extensions/README.md), and not run against the sibling repos' gates. `[repo."/abs"] image =
  "NAME"` selects `~/.config/emu/images/NAME/` (a `Dockerfile` with `ARG BASE` and a final `FROM ${BASE}`, and a `pins`
  file of build arguments); `emu build --image NAME` checks both, builds `emu-NAME:latest` on the local `emu:latest`
  with the pins as `emu.pin.*` labels and checks that it sits on the base; container sessions of that repo run it and
  refuse while it is not built; `emu policy show` and `emu ls` name it. Three templates ship unenabled in
  `image/extensions/` (`web-test`, `audio-rust`, `shell-prompt`). The four shared tools went into the base image as
  release binaries pinned by version and sha256 (no separate rust-dev layer: one more image to build and keep current
  for about 65 MB unpacked).
- **Reason:** The repos' tool sets are disjoint (Chromium and Postgres for a web repo, audio libraries for a plugin
  workspace, shells and Rust tooling for another) while some tools appear in several; extending per repo keeps the
  default image and every session's pull small.
- **Consequence:** Every download is pinned by version, digest or checksum, except apt packages (as in the base
  image), Playwright's browser archives (pinned by the Playwright version) and the extensions' npm packages
  (`playwright`, `pyright`: exact version, `--ignore-scripts`, no lockfile; see image/extensions/README.md). The default image grows only by the
  four shared tools. An extension is rebuilt by hand after `emu build`; until then sessions run on the older base,
  with a note. A repo's Playwright version must match the extension's pin. Image sizes are in
  image/extensions/README.md; the sibling repos' gates in a session (#75, #87, #95 acceptance) are not measured yet.
- **Rejected:** One omnibus `--image test` variant (it grows to the union of all repos' tools).
- **Amended by D-119:** five more shared tools moved into the base, `go-dev` was dropped, and a plain
  `emu build` rebuilds every defined extension, so extensions are no longer rebuilt by hand.

### Per-path risky-import acceptance (#76) {#D-054}

- **Decision:** A host policy key lets the owner accept named risky paths per repo, separating agent instruction
  paths (`AGENTS.md`, `CLAUDE.md`, skill directories: not documentation, but instructions the next agent to open the
  repo executes; see #188) from executable paths (hooks, `.claude/hooks/`, `.pre-commit-config.yaml`, `.mcp.json`);
  the hooks subtree is separable from the rest of `.raven/`. Accepted paths are still reported and reviewed with
  `emu review`; other risky paths still block. Status: implemented as `accept_risky_paths = [...]` in a `[repo]`
  table: literal root-relative paths (no globs, `.` or `..`), each covering itself and everything below it.
- **Mechanics:** The most specific path wins. A fixed list of hook and agent-settings paths (`.githooks/`, `.husky/`,
  `.raven/git-hooks/`, `.claude/hooks/`, `.claude/settings.json`, `.codex/config.toml`, `.mcp.json`,
  `.pre-commit-config.yaml`, lefthook files, ...), matched at any depth, stays blocked below a named directory unless
  an entry reaches at least as deep: naming `.raven/` leaves `.raven/git-hooks/` blocked until it is named too. The
  settings files are on the list because they launch commands (hooks, MCP servers) as surely as a hook script does.
  One still-blocked path stops the whole import; the report names each accepted and each blocked path.
  `--accept-risky` stays all-or-nothing.
- **Reason:** Sibling repos touch these paths in 3-5% of commits (documentation edits, skill syncs), so all-or-nothing
  `--accept-risky` would be used constantly and wave through every other kind of risky path.
- **Consequence:** A path declared as context (#94) is not accepted by this key: a committed change to one blocks
  with its own reason and only `--accept-risky` lets it through (#184).
- **Blocking list and `block_paths` (#207):** The compiled "agent config" list also covers omp's project `.omp/`,
  `.opencode/`, `opencode.json`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.continue/`, `.roo/`,
  `.aider.conf.yml`, `AGENTS.override.md` and `.github/copilot-instructions.md`; "editor config" adds `.zed/`,
  `.idea/` and `.devcontainer/`. A root `.env` or `.env.*` blocks as "environment file loaded by host tools"
  (`.envrc` stays review-level). `opencode.json`, `.aider.conf.yml`, `.zed/tasks.json`, `.zed/settings.json` and
  `.devcontainer/devcontainer.json` are executable paths too. A repo key `block_paths = [...]` (same syntax checks
  as `accept_risky_paths`) adds owner-chosen paths: a change at or below one blocks with the reason
  `block_paths <entry>`, and an `accept_risky_paths` entry strictly deeper than it still accepts the path below.
  Unconfirmed: that omp reads `.omp/` and `.env` from the project is taken from `docs/design-omp-and-shared-logins.md`
  (`dirs.ts:658`), not from omp's source; the other tools' paths come from the issue's list, not from their
  documentation. `.omp/` is not an executable path (no `.omp` file is known to launch commands), so naming `.omp`
  accepts all of it.
- **Rejected:** Keeping `--accept-risky` all-or-nothing (acceptable only for repos that never hit the list).
  Letting an entry equal to or above a `block_paths` entry accept it (it would undo the block in one line).
- **Reopened (#259):** stands; the landing confirmation shows every accepted path (D-129).

### Host-brokered GitHub context (#84) {#D-055}

- **Decision:** `emu run --issue N`, `--pr N` and `--issues` run `gh` on the host and stage the content read-only
  outside the repo. A per-repo `issues_repo` key names the tracker. The session writes drafts to an outbox with
  front matter; `emu outbox` carries them out with the host's `gh` after confirmation, restricted to that repo: new
  issues, comments, label additions and removals, and closing (#80's verbs). Status: implemented on the container
  route (`internal/ghctx`) and the VM driver, including the further verbs and the JSON snapshot (owner-approved).
- **Mechanics:** The host's `gh` runs with `-R <issues_repo>` outside the repo; the rendered Markdown goes to an emu
  temp directory bind-mounted read-only at `/emu-context` (`$EMU_CONTEXT`), outside the workspace and HOME volumes,
  so export, the status probe and import never see it. Each file opens with an untrusted-input header and holds the
  GitHub text between BEGIN/END lines carrying a random marker. `--issues` keeps an index of every open issue (up to
  gh's limit of 1000) and the bodies up to 2 MiB, stating any cut. Drafts in `/home/agent/emu-outbox/` are read by a
  network-less hardened container with HOME read-only, as a tar of regular files only; the host refuses unsafe names,
  unknown front-matter keys and control characters, checks labels against `gh label list`, asks per draft (or
  `--yes`), passes the body on stdin, and records filed drafts by checksum in `$EMU_STATE/outbox/<slug>.json`. The
  ops on an issue look it up with `gh issue view` first and refuse a missing number, a pull request (gh answers for
  those too; the URL tells them apart) and an issue reported at another repository. `--issue N` and `--issues` also
  stage `issue-N.json` and `issues.json` (schema `emu-github-issues/1`) with the same cap, a `truncated` flag and
  per-issue `body_omitted`, and an `untrusted` field.
- **Inside the block (#210):** every line of GitHub text is quoted with `> `, so no body line can start at column 0
  and pose as emu's `### Comment N by ...` or `### #N:` heading, or as a marker line. Items, comments, reviews and the
  `--issues` index name the author with GitHub's `authorAssociation` (`OWNER`, `MEMBER`, `COLLABORATOR`,
  `CONTRIBUTOR`, `NONE`); `issues.json` carries `author` and `author_association`. One
  issue or pull request file is capped at 512 KiB: the body is kept (cut only if it alone exceeds the room) with the
  newest comments and reviews that fit, and the header states the cut. `HostGH.Run` kills gh past 32 MiB of output.
  `--issue N` and `--pr N` refuse an item whose URL is not that number in `issues_repo` (a transferred issue, or an
  issue number that is a pull request), as the outbox does for writes. The association says who wrote text, not
  that it is safe: it is not a filter (filtering by author stays out of scope).
- **Reason:** The issue is the task and follow-ups must not be lost, but no token or `api.github.com` access may enter a
  session. Issue and PR text is untrusted input and is delimited as such.
- **Consequence:** No live round trip; one more host command. A session can claim, comment on, relabel and close
  issues of its `issues_repo` only through the owner's confirmation; pull request, release and workflow operations
  stay host-only. Project scripts read the JSON snapshot instead of calling `gh`. Repo-specific issue conventions
  (required label prefixes, body templates) are not checked. The verbs beyond `create` are tested with a fake `gh`
  only.
- **Rejected:** A read-only token plus `api.github.com` on the allowlist; leaving it to the human to paste and file.
- **Decision (implementer):** The draft format stays one Markdown file per operation, with an `op:` front-matter key
  from a fixed list (`create`, `comment`, `add-label`, `remove-label`, `close`) defaulting to `create`, and `issue: N`
  as a plain number for the others. Each op takes exactly its own keys and body rule (a body for `comment`, none for the
  label ops, an optional closing comment for `close`); anything else refuses the draft.
  - **Reason:** existing create drafts stay valid byte for byte (their checksums, and so the filed record, are
    unchanged), the in-session reader and its `*.md` limits need no change, and a fixed per-op key set refuses a
    half-formed operation instead of guessing.
  - **Rejected:** a separate JSON or YAML op file (a second parser and file kind in the session reader), several ops per
    file (one confirmation and one record entry would cover several GitHub writes).
- **Decision (implementer):** Before confirming an op on an existing issue the owner sees the op, `issues_repo`, the
  issue number with its current title, state and labels fetched from the host's `gh`, the labels the draft adds or
  removes, and the body, all sanitized; the question names the action (for example "File c.md as a comment on
  owner/name#12?"). `emu outbox --show` shows the number only, without calling `gh`.
  - **Reason:** the number alone does not show which issue a comment or close lands on, and `--show` keeps working
    without `issues_repo` or network. The closing comment goes to `gh issue close --comment=` as one argument, because
    that command has no `--body-file`; splitting it into a comment and a close would be two writes behind one
    confirmation.
- **Decision (implementer):** On the VM driver the context goes into the guest as one tar on the guest admin's ssh, and
  `sudo` there replaces `/private/var/emu-context` with it, `chown -R root:wheel` and `chmod -R a=rX`; `EMU_CONTEXT`
  names that path. The tar is built in memory from emu's temp directory, never written to the store. (A session never
  takes over a killed session's clone, #202, so no earlier copy exists to delete.)
  - **Reason:** the agent cannot make a root-owned directory, and the admin key and its passwordless sudo are already in
    every clone from `golden provision`, so no golden needs reprovisioning; `/private/var` is root-owned, outside the
    agent's home and the clone, so `home.tar`, `repo.tar`, export and status never hold it, and the agent cannot plant a
    symlink in its place; the store keeps unimported work and is backed up, which GitHub text has no reason to be.
  - **Consequence:** sessions with these flags log in as the guest admin for that one step (an exception to design
    4.2, where sessions use only the agent key), and need `admin-user` from `emu vm golden create`.
  - **Rejected:** an agent-owned directory with mode 444 files (the agent could chmod them back); a sudoers rule letting
    the agent run a root extraction script (a root parser of agent-supplied input, and a golden change); writing the tar
    into the store's `pending/` (it would outlive the run that staged it).
- **Decision (implementer):** On the VM driver `emu outbox` reads `emu-outbox/` from the store's `home.tar` on the host
  as tar data (regular `*.md` entries one level deep, `MaxDraftBytes` and `MaxDrafts`, the rest counted as skipped;
  symlinks and hard links are entries, never followed; an `emu-outbox` that is not a directory is empty). The drafts
  become readable when a session's export is committed. While a session runs, it lists the previous session's drafts
  with a note; while a clone is left unexported it refuses with `try: emu import`.
  - **Reason:** model A writes the store only at stop, and booting a VM (a slot and about 14 s) to list drafts is out of
    proportion; recovery already exists in `emu import` and the next `emu run`.
  - **Rejected:** booting the leftover clone from `emu outbox` (a slot and a VM boot for a read); reading a live guest
    over ssh (the session's agent could change the outbox mid-read, and a second ssh into a live session is a new path).

### Imported commits: gitleaks now, `verify` later (#96) {#D-056}

- **Decision:** `emu import` runs `gitleaks` over the imported range on the host now, reported in the import report and
  `emu review`, a missing `gitleaks` stated. Later, with the image extension, a per-repo `verify` command runs against
  each imported branch in a network-less container and flags a failure in `emu review` without blocking. Status: the
  gitleaks scan is implemented; `verify` is implemented on the docker route as the repo-only `verify` policy key, with
  unit tests and one integration test (`TestContainerVerifyFlagsWithoutNetwork`). The macOS VM driver reports it as not
  run.
- **Reason:** The scan reads data and executes nothing from the repo; a secret in a pushed public commit is not undone
  by CI failing. The verify command runs untrusted code only inside the session's own boundary.
- **Consequence:** The verify container is export's profile (`--network none`, `hardenArgs`) with a session's caps,
  from the repo's session image, as the agent user, with no provider keys, no HOME or workspace volume and no host
  path mounted; the branch arrives as a one-ref `git bundle` on stdin. Dependencies must be in the image or vendored.
  A branch can change the scripts the command calls, so a pass is only as good as those files, which the import lists
  for review.
- **Consequence (#252):** the in-session checks (commit hooks, the import pre-check and emu-verify; see D-133, D-143..D-145) are feedback for the agent. Import's run is the only one that counts.
- **Rejected:** Documentation only (it runs untrusted build scripts on the host).
- **Decision (implementer):** `verify` runs during `emu import`, after the refs are written, not lazily in `emu review`.
  - **Reason:** import already holds the workspace lock and knows the backend it exported from, which decides whether
    and how the command runs; review stays read-only and fast, and running after the refs are written means a result can
    never change which refs are written. An import interrupted during verify leaves the refs written and the branch
    without a result, which review states.
  - **Rejected:** running in review (every review would start containers, and review has no backend to ask); running
    before the block decision (wasted on a blocked import).
- **Decision (implementer):** The limits are fixed: 30 minutes of wall clock, `--pids-limit 2048`, the last 8 KiB of
  output kept (20 lines shown in text, all of it in `--json`); `--cpus` and `--memory` are the repo's `cpus` and `mem`
  as its sessions get them from policy. No new policy key sets them.
  - **Reason:** the caps a repo's sessions get are already the owner's statement of what that repo may use, and a
    separate timeout key can be added when a real check needs more than 30 minutes.
  - **Rejected:** `verify_timeout` and output-size keys now (no repo needs them yet).
- **Decision (implementer):** Results are stored per commit in `$EMU_STATE/verify/<slug>.json`, each with the command it
  ran. An import reuses the result for a branch tip that already has one for the same command, and runs anything else
  again: a moved branch, a changed `verify` value, or an earlier "not run" (Docker down, image not built). The file is
  rewritten to hold only the current tips. Rebuilding the image does not run it again.
  - **Reason:** an unchanged commit with an unchanged command gives the same answer up to the image, and re-running a
    long gate on every import of an unchanged branch costs minutes.
  - **Rejected:** keying on the branch name (a moved branch would show the old commit's result); re-running every branch
    on every import.
- **Decision (implementer):** `emu review` shows a result only when its commit is the branch tip and its command is the
  policy's current one; otherwise it says there is no result and that `emu import` runs it.
  - **Reason:** a stale result for a moved branch, or for a command the owner has since changed, would vouch for code it
    never ran on.
- **Decision (implementer):** The backend that ran the export decides (`Driver.Verify`). The docker driver runs the
  command in a fresh container; the macOS VM driver returns "not run" with the reason, so no route check sits outside
  a driver. A non-zero exit, including docker's own 125, flags the branch; only a `docker run` that never started is
  "not run".
  - **Reason:** an agent-written script that exits 125 must not turn a failure into "not run".
- **Reopened (#259):** stands; in-session checks are feedback only and "not run" is never shown as passed (D-130).

### `omp` stays on the host; sessions run claude, codex and gemini (#85, option A; superseded by #180) {#D-057}

- **Decision:** `omp` is not a session tool. It runs on the host and drives `emu run`; sandboxed work runs `claude`,
  `codex`, `gemini` or `shell`, so model routing across providers (`[A]/[G]/[O]/[S]` workers) applies to host-side
  dispatch, not to an agent inside a session. Owner-level config reaches a session through the global `home_seed` key
  (one-way, credential stores refused), and docs/reference.md "MCP servers in a session" states that the image does
  not ship `semgrep` or `mcp-language-server` and that a repo must not depend on servers the session lacks. Owner
  decision. Status: superseded for the session tools by "omp is a session tool" (#180), whose forwarder
  holds omp's credentials and whose egress follows its providers; the `home_seed` decisions below stand.
- **Reason:** `omp` logs in with OAuth subscription tokens kept in HOME, which the key forwarder (#124, #137) does not
  cover, so a sandboxed `omp` would put readable credentials back into the session. It would also widen `llm` egress
  to every provider it routes to.
- **Consequence:** A repo whose workflow dispatches sub-agents by model states that the routing is host-side.
- **Rejected:** B: `omp` as a fifth tool (OAuth tokens in the session HOME, wider egress, more pins); C: a generic
  custom-harness tool.
- **Decision (implementer):** The key is `home_seed`, global only, a list of `{ from, to }` tables: `from` is `~/PATH`
  or an absolute host path, `to` a path relative to the session's HOME, optional for a source inside the owner's home
  (it lands at the same relative path) and required outside it. In a `[repo]` table it is an unknown key.
  - **Reason:** tables carry a destination without a separator inside a path string, and the `~/` form keeps the common
    entry short; a global key means no repo chooses what of the owner's home its sessions get.
  - **Rejected:** a list of strings with a `SRC:DEST` separator (paths with that character could not be named); a
    per-repo key (the issue requires global).
- **Decision (implementer):** A file on the deny list inside a listed directory fails the run, naming the path; it is
  not skipped. The deny list matches names (any component, case-insensitive: logins, token files, keys and key stores,
  `.env*`, session, transcript and history stores, databases) and well-known paths below the home (`~/.config/emu`,
  `~/.claude/projects`, `~/.config/gh`, ...) and emu's config, state and temp directories; the full list is in
  docs/reference.md. The total is capped at 64 MiB.
  - **Reason:** a credential in a listed directory means the entry is too broad, and a skip, even printed, leaves a run
    that looks complete; failing makes the owner list narrower paths.
  - **Rejected:** skipping with a printed list.
- **Decision (implementer):** Skill and agent-definition directories (`~/.claude/skills`, `~/.omp/agent/agents`) are
  copyable.
  - **Reason:** the worker definitions are the reason for the key (without them an omp session has no workers), and the
    copy is one-way: the agent can edit its own HOME copy, which lasts only until the session ends and never reaches the
    host or the next session.
  - **Consequence:** an edited skill can steer the rest of the session that edited it, as any file the agent writes can.
  - **Rejected:** refusing executable instructions (the routing would not work).
- **Decision (implementer):** The refresh runs at every session start from a host-side record of the files it placed
  (per file, not per entry): it deletes the recorded paths, then moves each new copy in and prints it, and the host
  records only the printed paths it asked for. A new destination HOME already holds that the record does not name is
  left and named; a path below a symlink or a non-directory in HOME is neither deleted nor written. A recorded path the
  session turned into a directory is deleted whole.
  - **Reason:** per-file records let a tool's login next to seeded settings, or a file the session adds to a seeded
    directory, survive; recording only what was placed means nothing the session wrote can make a later refresh delete
    it; replacing a recorded path whatever it now is keeps the session from blocking the next seed.
  - **Consequence:** directories the refresh created stay, empty, when their files go; a file the tool wrote before its
    path was listed blocks that seed until it is removed.
  - **Rejected:** deleting whole entries (would delete tool state written inside a seeded directory); reading what to
    delete from HOME.
- **Decision (implementer):** The refresh never lets a session switch it off for a path (#205). A symlink or a file
  that is an ancestor of a seeded path, or the destination itself, is removed (`rm -f`, failing the script on error)
  and the host's copy placed; only a real directory ancestor is kept. A regular file or directory the record does not
  name is still left alone, but the host compares the paths the script reported placing with the paths sent and
  refuses the session start naming any missing one, on the docker and VM drivers; the "seeding HOME" message is
  printed after that check.
  - **Reason:** otherwise a session that leaves a symlink where `~/.claude` was keeps its own instructions and
    settings for every later session while each start reports seeding: the script exits 0 and the record drops the
    path.
  - **Consequence:** a file the tool wrote at a newly listed path refuses the start until it is removed.
  - **Rejected:** keeping the skip with a louder stderr line (the session still keeps its copy); replacing regular
    files too (loses a tool's own file at a path the owner just listed).
- **Decision (implementer):** The macOS VM driver applies `home_seed` too, through the host store.

### One VM session per repo; parallelism inside via worktrees (#103, option A) {#D-058}

- **Decision:** One VM session per repo; the agent harness fans out in git worktrees inside it. Export captures every
  linked worktree's dirty state as `emu-wip-worktree/<worktree>` (git cannot hold `emu-wip-export/<worktree>` beside the
  main tree's `emu-wip-export`), and fails with the path named when a worktree cannot be exported; worktrees live inside
  the clone; committed `wt/*` branches appear in `refs/agent/<slug>/`. Status: implemented on the container and macOS
  VM routes (export, the unimported-work measure `ls`/`rm`/`gc` use, and `emu clean` and the build-size measure, which
  cover each linked worktree's build output and name a worktree they cannot reach); the 2- and 3-build memory and
  wall-time measurements and the `vm_cpus`/`vm_mem` recommendation for the sibling Xcode app repo are not done.
- **Reason:** Closest to the per-repo lock model, and the 2-VM cap makes several sessions per repo self-defeating.
- **Consequence:** Parallel builds share the guest's vCPUs. A worktree the export cannot reach (outside `/work` in a
  container; outside the clone once a VM session has ended) has its uncommitted work named, not exported, and its
  metadata pruned; `emu-wip-worktree/*` is emu's and rewritten at every export.
- **Rejected:** B: several sessions per repo (breaks the lock, naming and ref namespace; revisit if the 2-VM cap
  rises); C: parallel agents stay on the host.

### Golden simulator runtimes from a host list (#98) {#D-059}

- **Decision:** A global-only `vm_runtimes` key names the iOS simulator runtime versions the golden carries, default the
  host's newest ready one; part of the golden's digest; a version the host lacks is an error naming what it has. Devices
  stay the repo's (`simctl create` as `agent`); emu's `agent-iphone` is made on the newest listed runtime. Status:
  implemented in `emu vm golden provision` and `emu vm doctor` (which prints each runtime's device types); provisioned
  on a real VM. The golden size and provision time with 27.2 + 27.1 (+ 18.6) and the two-simulator memory
  of a full `just test` are not measured.
- **Update (#176):** an entry may name a platform, `"watchOS 27.2"` (iOS, watchOS, tvOS, visionOS; a bare version stays
  iOS). The key stays a plain string list, so `vm_runtimes = ["27.2", "watchOS 27.2"]` reads as the host's own runtime names and
  existing policies parse unchanged; a table form would break them. The iOS runtime is always carried; a watchOS one adds
  a paired `agent-watch` device. Not yet provisioned on a real VM.
- **Open (owner):** whether 18.6 is carried for the StoreKit lane or that lane stays host-only; the key carries
  whatever is listed.

### Golden tool set: pinned, root-owned, host-global (#99) {#D-060}

- **Decision (implemented as the issue recommends; owner to confirm):** One host-global tool set in `[[vm_tools]]`,
  not a per-repo golden variant: release archives pinned by URL and sha256 (checked on the host and again in the
  guest), npm and pip packages at an exact version (their dependencies resolved at provisioning and recorded beside
  them), all root-owned under `/usr/local/emu-tools` and reached through root-owned wrappers in a root-owned
  `/usr/local/bin` that exec each command by its real path (not symlinks: XcodeGen finds its `SettingPresets` beside
  its unresolved path, and through a symlink every target loses `PRODUCT_NAME`, as seen in a real VM).
  Part of the golden's digest and of `/etc/emu/manifest`; `emu vm doctor` checks each command's ownership and
  version. The agent CLIs are installed from `image/clis`' lock when the set provides Node; a test fails when the
  two pin sets drift. Status: implemented; provisioned on a real VM. The package installs run unprivileged and
  script-free under the vm-pf rules (#201; see "Golden package installs run as `_emu-build`").
- **Reason:** The VM route has one global image and a 2-VM cap; a variant per repo costs 47 GB+ each. No Homebrew and
  no new proxy hosts: archives come over the host's network, packages through the dev profile's proxy.
- **Open (owner):** host-global versus per-repo for the VM route, to be decided with #75/#95 (the container route
  chose per-repo image extensions); npm and pip dependency trees beyond the agent CLIs' are not hash-pinned (#201
  shows their changes instead).

### Ad-hoc signing through `XCODE_XCCONFIG_FILE`, no repo change (#100, option 1) {#D-061}

- **Decision (implementer, from xcodebuild(1); owner to confirm):** Option 1 without the `xcodebuild` wrapper. The
  golden's `/etc/zshenv` exports `XCODE_XCCONFIG_FILE=/etc/emu/adhoc.xcconfig`, and xcodebuild(1) states that the
  settings in that file "override all other settings, including settings passed individually on the command line", so
  a target's Automatic style and team lose to it. Status: provisioned; the proof (`TestVMProofAdhocSigning` with
  `vm/host/proof/adhoc-signing.sh`, docs/design-vm-driver.md step 5) is written and not run.
- **Consequence:** A repo cannot get real signing in a session; a script that clears the variable loses the default.
  If the proof fails on precedence, the fallback is the issue's root-owned `xcodebuild` wrapper.
- **Rejected:** Option 2 (every Apple repo would repeat the opt-in).

### Out-of-repo helper scripts: the repo vendors them (#101, option 1) {#D-062}

- **Decision (owner):** The sibling Xcode app repo vendors `ensure_simulator.py` into its own `scripts/`;
  no emu change. Status: no emu work. The policy key staging out-of-repo directories (option 2) is not adopted.

### Host conveniences: `policy check`, `denied --allow`, command-sourced keys (#107) {#D-063}

- **Decision (implementer):** `emu policy check` calls `proxy.MatchHost`, which uses the allowlist matching of the
  rendered proxy (`baseEntries`/`coveringEntry`), so the answer cannot drift from enforcement.
  `emu denied --allow` edits `policy.toml` as text (append to the array, or add the key at the top of the file) and
  parses the result before replacing the file, so comments and other keys survive; it refuses a host the profile
  already allows, and without a terminal needs `--yes`. A key in `~/.config/emu/env` can be `NAME!=COMMAND`; `NAME!` is
  not a variable name, so it is never a literal, and the one reader (`tool.ProviderEnv`, used by the container and VM
  routes) runs it on the host at session start.
- **Consequence:** The env file may run host commands, so it stays owner-only (already enforced) and is the only place
  commands are read from; repos and policy tables cannot name one.

### Publishing a session port on its own loopback address (#108, options a and c) {#D-064}

- **Decision (owner):** `emu run --publish PORT` (repeatable) and a repo-only policy key `publish = [3000]`,
  which the flag adds to, publish the guest's port at the same port of a per-session loopback address `127.0.0.N`
  (N >= 2), never `127.0.0.1`/`localhost` or `0.0.0.0`. The banner prints each URL and suggests a separate browser
  profile. The key is allowed in policy, unlike `--yolo`, because publishing is inbound only and grants the agent
  nothing. Status: implemented in the VM driver (`-L` on the session's tunnel ssh) and on the docker route (#145,
  below). Verified on a real VM (page served on `127.0.0.2`, `127.0.0.1` refused, other sessions cannot
  reach it, released at session end); a second concurrent publisher needs `127.0.0.3` aliased and was not run. After
  `kill -9` of `emu run` the binding lives about 50 s on the VM route (the guest keeps serving for the VM process's
  30 s shutdown wait, then the tunnel `ssh` lingers).
- **Mechanics (implementer):** The address is leased with a non-blocking `flock` on `$EMU_TMP/locks/publish-<addr>`,
  the first of `127.0.0.2`-`.254` no live session holds, held by `emu run` for the session. Each port is probed by
  binding it at that address: in use skips to the next address; `EADDRNOTAVAIL` (macOS configures only `127.0.0.1` on
  `lo0`) fails before seeding with `try: sudo ifconfig lo0 alias <addr> up`.
- **Reason:** A `flock` is the per-repo lock's mechanism: the kernel drops it when `emu run` ends or dies, so a lease
  never goes stale and reap has nothing to release. The bind probe tests exactly what the listeners need, works the
  same on both routes, and needs no parsing of `ifconfig`. emu does not add the alias itself: that needs root, and it
  changes the host's network configuration.
- **Consequence:** Each concurrent publishing session needs one alias, which lasts until reboot.
- **Docker route (#145, owner-approved):** implemented by an exec relay. `emu run` listens on
  `127.0.0.N:PORT` itself and relays each connection with `docker exec -i <session> /usr/bin/socat - TCP:127.0.0.1:PORT`
  (socat comes from #144), at most 64 at once per port; listeners close at session end. The session network stays
  `--internal`.
- **Measured (#147, docker route, `--cpus 2`, shared box at load about 2):** a fresh connection costs
  about 26 ms more through the relay than inside the session (median 25.8 ms, p95 27.2 ms over 50 requests); a
  six-request Vite page load about 40 ms more; a Vite HMR update over the relayed WebSocket arrives in about 3 ms.
  Both are far under the sidecar thresholds (median overhead above 300 ms, or HMR slower than 1 s), so the exec relay
  stays and the sidecar (#148) stays deferred. The VM route was not measured.
- **Reason (docker route):** `docker exec` reaches the container through the daemon, not the session network, so the
  relay opens no egress and dials only the session's own `127.0.0.1`.
- **Rejected:** (b) `127.0.0.1` (shares `localhost`'s cookie jar); (d) previewing after `emu import` (runs agent code
  on the host); `-p` plus a normal network (grants egress): Docker drops `-p` on `--internal`-only networks
  (moby discussion #53256), so publishing that way needs a network that can reach the internet.

### Unattended use: `--no-input`, one refusal format, destructive commands need `--force` (#111, items 1, 3, 4) {#D-065}

- **Decision (implementer):** `--no-input` is a global flag. `ParseCommand` strips it wherever it stands before a `--`
  (`emu --no-input rm`, `emu rm --no-input`) and sets one switch in `sys`; the table declares it once, on the root,
  and the completion scripts add it to every command. A `sys.Console` (stdin, a prompt stream, whether stdin is a
  terminal, the switch) is the only place emu asks: `Gate` refuses before anything is read when there is no terminal or
  `--no-input` is set, so a piped or closed stdin can never block. Every refusal is a `sys.Refusal{What, Try}`, printed
  `error: <what>` then `  try: <command>`; `Refusal.Error()` carries both lines, so `main` needs no special case, and
  usage errors keep their usage-print path. `TestEveryRefuseSiteNamesACommand` parses the sources: each `sys.Refuse`
  names an `emu`/`git`/`sudo`/`brew`/`${EDITOR:-vi}` command and no try line is written by hand. The three security
  gates' try line names the review, not the override, and their overrides need a terminal (#188, next entry).
- **Decision (implementer):** One `--force` covers both meanings on `rm`, `run --fresh` and `clean`/`gc --delete`: "do
  not ask" and, where the command checks for it, "discard unimported work". The alternative, `--yes` for the question
  and `--force` for the work, would make a scheduled `emu rm` need two flags and make `--yes` mean "delete" on some
  commands and "add a host" on others. `--yes` stays for the non-destructive confirmations (`outbox --file`, `denied
  --allow`, `schedule add`). `gc` never deletes unimported work, so `gc --delete --force` only skips the question.
- **Decision (implementer):** On a terminal the destructive commands ask `[y/N]` before deleting. Without a terminal, or
  with `--no-input`, they refuse unless `--force` is given. The refusal for unimported work names `emu import` (the safe
  fix) and the unmeasurable-work refusal names the same command with `--force`, built by `sys.Rerun` from the command
  line `ParseCommand` recorded, with `--force` placed right after the command name so it cannot land after a `--`.
- **Not done:** `emu run --fresh` asks even when the repo has no workspace yet (the driver cannot say before the
  clone is destroyed); the two `emu clean` language refusals and a few message-only errors that stop the user without a
  single fixing command (`--lang NAME` needs a value) stay `sys.Errorf`.
- **Decision (helper containers):** Every helper container (`helperArgs`: size, clean, home_seed refresh, outbox, seed,
  sync, export, status probe, context) clears the image entrypoint with `--entrypoint ""`; only a session runs
  `emu-entrypoint`.
  - **Reason:** the entrypoint seeds rustup state into HOME from the base image, so a HOME first touched by a helper
    (e.g. `emu size`) would get the base toolchain instead of the repo image's, and helpers with a read-only HOME
    would print `mkdir: cannot create directory '/home/agent/.rustup'`. The entrypoint also skips seeding quietly
    when it cannot write there.
  - **Rejected:** a per-helper `--entrypoint bash` (every helper already names its command). The import refusal names
    its cause (risky paths, secret scan, both); `--accept-risky` overrides all.
- **Reopened (#259):** the rule covers task workspaces; no task verb passes `--force` (D-131).

### Host agents: security refusals name the review, overrides need a terminal (#188) {#D-066}

- **Decision (owner):** Refusals at the three security gates (a blocked `emu import`, `emu denied --allow`,
  `emu outbox --file`) name the command that shows what is being refused, never the override: the blocked branch's
  `git -C REPO log -p --no-ext-diff --no-textconv HEAD..SHA` (a blocked import writes no refs, so `emu review` cannot
  show it), `emu policy check HOST --net NET`, `emu outbox --show NAME REPO`. The overrides (`--accept-risky`,
  `denied --allow --yes`, `outbox --file --yes`) refuse when stdin or stdout is not a terminal or `--no-input` is set,
  unless the host policy key `unattended_overrides` names them: `["allow"]` globally (one proxy serves every repo),
  `["accept-risky", "outbox"]` in a `[repo]` table. Unknown values and values at the wrong level are policy errors;
  `emu policy show` lists the key. One implementation, `sys.Console.Override`, beside `Gate` and `Confirm`.
- **Decision (implementer):** `--accept-risky` is checked when it would let a blocked branch through (`Acceptance.Override`),
  not at parse time, so its refusal can name the blocked branch's review; an unattended `--accept-risky` on a clean
  import does nothing and passes. `--json` of `emu review`, `emu outbox` (the listing only), `emu denied` and
  `emu allowed` carries `"untrusted": true` on each object holding session text; `emu ls --json` has no session text
  and no marker. With stdout not a terminal, text reports wrap the commit list, the diff, a verify tail and a draft
  body in `-----BEGIN/END SESSION-AUTHORED <WHAT> <nonce>-----` lines (`sys.Fence`, one random nonce per run).
- **Reason:** A host agent with the owner's credentials (omp driving `emu run`, see "`omp` stays on the host") reads
  session-written text: run output, commit subjects, verify output, drafts. A `try:` line that is the override, or a
  planted instruction, would let it import blocked hook changes, widen the allowlist or file drafts with nobody
  reviewing.
- **Consequence:** A script or agent that relies on `--yes`/`--accept-risky` without a terminal refuses until the
  owner names the step in `unattended_overrides`. An agent run inside a pseudo-terminal still passes the check; the
  markers label text, they do not confine it; once a branch is merged its files are in the host tree. `emu schedule`
  never passes the overrides and is unaffected.
- **Rejected:** Keeping the override in `try:` and relying on the What text (the agent follows the command line);
  a per-command environment variable instead of a policy key (a session-planted instruction can set one; the policy
  file is the owner's); refusing `--accept-risky` before the import runs (its refusal could not name the branch).

### Removing the last workspace drops the outbox record, keeps the verify record (#117) {#D-067}

- **Decision:** When `emu rm` or `emu gc --delete` removes a repo's last workspace (inventory complete, none of the
  slug left: the same condition that drops the last-use record), it also deletes `$EMU_STATE/outbox/<slug>.json`,
  through `workspace.DropRecords`; `workspace.OutboxRecordPath` is the one place that builds the path, shared with
  `emu outbox`. A missing file is not an error; any other failure warns. `$EMU_STATE/verify/<slug>.json` stays.
- **Reason:** Drafts live in the session HOME, which rm deletes, so the filed record guards nothing afterwards and could
  wrongly refuse a new, identical draft as already sent. The verify record is keyed by commit and describes
  `refs/agent/<slug>/*`, which survive rm.
- **Rejected:** keeping both records (stale filed state refuses a legitimate draft); deleting both (loses the verdict
  on refs that still exist).
- **Consequence:** A repo whose inventory was incomplete keeps all its records.

### `emu outbox` reads every route that holds state (#118) {#D-068}

- **Decision:** `emu outbox` lists the backends whose `Inventory` holds a workspace for the repo's slug (as `ls` and
  `rm` do) and reads each one's drafts, labelled by route (`docker`, `macOS VM`) when there is more than one;
  with no state anywhere it reads the repo's own route. `--show` takes the first route holding the draft;
  `--file` files route by route, reloading the filed record between them. No `--force-linux`: no command but `run` has
  it, and reading every route makes it unnecessary.
- **Reason:** Reading only the route `For(root, false)` picks would hide drafts left on the other route (after
  `--force-linux`).

### The VM route measures build output in the booted guest, for `--max-build` only (#119; moved to the session end by D-170) {#D-069}

- **Decision:** After the workspace is in the guest and before the tool starts, a VM session runs `wsscript.SizeScript`
  (the script the container route's `Size` and `clean` use) over the build-output patterns, covering the main tree and
  linked worktrees, and prints the usual `--max-build` warning; a failed measurement warns and the session goes on.
  `Driver.Size` stays the home.tar caches, the type unchanged: between sessions the store holds no build output (the
  export removes it before the clone is taken) and no guest exists, and `emu ls` and `emu clean` never boot a VM to
  measure, so their build-output figure is 0 there by construction, not unknown. A limit of 0 measures nothing.
- **Reason:** build output exists only in a live guest; the one cheap moment to see it is a session that is already
  booted.
- **Rejected:** booting a VM from `Size` (seconds and a VM slot to print `ls`); a stored size (stale).

### The Squid pin moves to the `_edge` tag of the 6.6-24.04 series (#115) {#D-070}

- **Decision:** `compose.yaml` pins
  `ubuntu/squid:6.6-24.04_edge@sha256:d9c34c5ab74c6dd41cf1070d9b4221aac072e67e983527ca2d41512958f77506` (index digest;
  linux/arm64 manifest `eecf3533…`, built 2026-11-18) in place of `6.6-24.04_beta@sha256:6a097f68…` (built 2025-11-24).
- **Reason:** the image runs `apt-get full-upgrade` and installs `squid` at build time, and carries no version label, so
  a digest's Squid is the noble-security/updates version at its build date. By Launchpad, that was 6.13-0ubuntu0.24.04.3
  (Security 2025-10-28) for the old digest and 6.14-0ubuntu0.24.04.5 (Security 2026-10-20, Updates 2026-10-21) for the
  new one. [INFERENCE] from build dates: `squid -v` was not run on either (no pulls). To confirm after the proxy
  integration run: `docker run --rm --entrypoint squid <ref> -v`. Docker Hub's `_beta` tag for 6.6-24.04 has not been
  rebuilt since 2025-11-24; only `_edge` was (2026-11-18). The `_edge` image declares the same `VOLUME [/var/log/squid
  /var/spool/squid]`, so each test proxy container leaves two anonymous volumes unless removed with `docker rm -v`.
- **Rejected:** staying on the `_beta` digest (predates the .4 and .5 security updates); `7.2-26.04` (new release
  series, new Ubuntu base, a different squid.conf surface to re-verify).
- **Consequence:** Re-check `squid -v` and the proxy integration tests after the next pull.

### Integration tests remove containers by their own names, with `-v` (#120) {#D-071}

- **Decision:** `TestContainerDeadlineSurvivesKill` removes its session container with `docker rm -f -v`, stopped ones
  included (matched by the name ending in the test's emu PID), before `newRepo`'s `emu rm --force` runs; test proxy and
  session containers are removed with `-v`.
- **Reason:** `emu reap` stops but does not remove a container, and a stopped container still holds the workspace and
  HOME volumes, so `emu rm --force` could not delete them; unremoved proxy containers left two anonymous Squid volumes
  each.
- **Rejected:** `docker system prune`/`volume prune` (touches the owner's other containers and volumes).
- **Amended (#416):** `emu reap` now removes a session it stops (`docker stop`, then `docker rm -f`), since nothing reads
  the stopped container: its volumes hold the work, and a leftover one blocked `emu rm` and its network's removal.
- **Amended (#423):** a session killed by the disk floor is removed by `emu run`, which reads its `OOMKilled` flag first,
  or by its watcher once `emu run` is gone. When neither is left (the watcher died too), `emu reap` removes the
  ended session container once its deadline is past by a minute, the same age that makes its network abandoned. Only
  the reaper can act then: nothing records whether an owner is alive, so the deadline label is the bound. An
  ended container that floor-killed before its deadline waits for that; the network it holds counts as live until then.
  A container still in `created` (docker run made it and emu was killed, or the daemon failed, before the start) holds
  the same network and volumes and is removed under the same rule; before its deadline an emu run may be about to start
  it, so it stays and counts as live.

### Rust base image pin moved to the current `1-bookworm` digest; 1.100.1 is not published (#122) {#D-072}

- **Decision:** `RUST_IMAGE` in `image/Dockerfile` pins `rust:1-bookworm@sha256:75d26c23...` (the index digest of
  `rust:1-bookworm` and `rust:1.100.0-bookworm`), a Debian-layer refresh of the same Rust version.
- **Reason:** Docker Hub has no `rust:1.100.1*` tag, and its `1.100` tags stop at `1.100.0`, so the pin can only
  follow the rolling tag; the newer digest takes the current bookworm packages. When Docker Hub publishes 1.100.1,
  rerun `just pins` and bump again.

### Apple repos run on the VM driver (#61 steps 6-7) {#D-073}

- **Decision:** `emu.Drivers` puts the VM driver in `Registry.MacOS`, so every command that picks a backend for a
  repo (`run`, `import`, `sync`, `ls`, `rm`, `gc`, `clean`, `outbox`, `reap`, `policy show`) takes Apple-platform
  repos to a per-session macOS VM; `--force-linux` sends one to the container route, and other repos take the
  container route. `emu run --wait` queues a third VM session for a slot instead of refusing it (`RunOptions.Wait`
  reaches the session plan); it does nothing on the container route. `emu ls` (text and `--json` `sessions`) lists
  each live VM session from `Driver.Live` (the clones whose `emu-vm` holds the bundle lock). There is no top-level
  `emu doctor`: `emu run` runs the VM driver's per-session doctor, and `emu vm doctor` is the standalone check.
- **Reason:** The VM is the Apple-route boundary (#62), verified on a real VM (owner).
- **Consequence:** #42, #43, #45 and #58 are moot on the VM route (design section 7).
- **Rejected:** keeping a second macOS backend registered (two backends of kind `macos` make `Registry.Of`
  ambiguous).

### The golden ships GNU bash 5.3 built from the GNU source (owner decision) {#D-074}

- **Decision:** Every golden carries GNU bash 5.3 with the official patches (5.3.20 at this pin) as a first-party
  default, not a `[[vm_tools]]` entry. `golden_bash.go` pins the GNU tarball and each patch from ftp.gnu.org by
  sha256 in one place; the host downloads them into `vm_dir/tools` and checks each digest, `provision.sh tool-bash`
  checks them again in the guest, applies the patches in order and builds with the golden's Xcode (`configure
  --disable-nls`, no network) into `/usr/local/emu-tools/bash-5.3.20`, with a root-owned wrapper
  `/usr/local/bin/bash` like every tool. `/bin/bash` (3.2) is untouched. A `vm_tools` entry whose `bin` provides
  `bash` replaces the default, so an owner pin is never overridden. The pins are part of the golden's digest and its
  manifest (kind `source`), which `agent.sh check` (`emu vm doctor`) checks like any tool.
- **Reason:** The sibling Xcode app repo's justfile and scripts (`#!/usr/bin/env bash`, `set -u` with empty arrays,
  `mapfile`) need bash >= 4.4 and failed on the guest's 3.2 (VMVerify2). GNU source is the upstream itself, signed by
  its maintainer: each file was checked against its GNU `.sig` (Chet Ramey, key
  `7C0135FB088AAF6C66C650B9BB5869F064EA74AB`, from `gnu-keyring.gpg`) when it was pinned; provisioning itself checks
  only the sha256 pins (the host has no gpg by default). A host test build took 38 s and links only system libraries.
- **Rejected:** a third-party static binary (robxu9/bash-static, the VMVerify2 workaround: one person's build
  pipeline between us and upstream, and it lagged at 5.2.15); Homebrew (not in the guest, would add its prefix,
  its network and its own update cadence, and the golden avoids Homebrew per #99); replacing `/bin/bash` (SIP-protected
  and part of the system).
- **Consequence:** a new upstream patch is a pin change in `golden_bash.go` (`TestGNUBashPins` checks the URLs, order
  and digests' form) and yields a new golden. Verified on a real VM: provisioning took 331 s (279 s
  before, downloads included); in a session the agent's `bash` is 5.3.20 from the root-owned wrapper, `/bin/bash` is
  3.2.57, `declare -A`, `mapfile` and empty arrays under `set -u` work from `#!/usr/bin/env bash` and a `just`
  recipe, and the agent cannot write the wrapper or the install.

### The golden logs the agent in to its desktop at boot (#174) {#D-075}

- **Decision:** `emu vm golden provision` sets loginwindow's auto-login for `agent` (`provision.sh agent-login`): a
  random 128-bit password set on the account and kept only in `/etc/kcpassword` (root:wheel 600), and
  `autoLoginUser agent`. Every session's clone boots into the agent's desktop (Aqua) session. `agent.sh check`
  checks the setting; `emu vm doctor` also waits up to 60 s for `testmanagerd` in the agent's desktop session.
- **Reason:** a macOS-destination `xcodebuild test` builds, then asks launchd for `com.apple.testmanagerd.control`.
  `/System/Library/LaunchAgents/com.apple.testmanagerd.plist` has `LimitLoadToSessionType` LoginWindow and Aqua, so
  launchd loads it only in a desktop session. The agent's ssh login is a Background session in `user/601`, and
  nobody was logged in to the guest's desktop (`launchctl print gui/601`: "Domain does not support specified
  action"; loginwindow ran as root), so the lookup failed with "error 3 - No such process" for a SwiftPM package's
  tests and for unit tests hosted in an app. Measured in a session (macOS 27.2.1, Xcode 27.2): with the
  setting applied to the clone and the clone rebooted, `gui/601` was an Aqua domain created by loginwindow,
  `testmanagerd` was registered in it by the time the tool started, and from the same ssh login (still a Background
  session) both test kinds passed with plain `xcodebuild test -destination platform=macOS`, as did hopkey's unit tests
  hosted in its app (722 Swift Testing tests, UI tests skipped as its `just test` does, 56 s).
- **Rejected:**
  - `launchctl bootstrap gui/601 .../com.apple.testmanagerd.plist` as the agent: no gui domain exists without a
    login ("125: Domain does not support specified action").
  - A copy of the plist without `LimitLoadToSessionType`, bootstrapped into `user/601` as the agent: refused
    ("5: Input/output error"), under Apple's label and under a renamed one.
  - `launchctl asuser 601`: needs root ("Operation not permitted"), and without a desktop session it only reaches
    `user/601`.
  - Running test bundles with `xcrun xctest` or `swift test`, which need no `testmanagerd`: they work for bundles
    without a host app (documented as the workaround on an older golden), but tests hosted in an app need the app
    launched in a desktop session.
  - `sysadminctl -autologin set`: on macOS 27.2.1 it failed with "SACSetAutoLoginPassword error:22", wrote no
    kcpassword and left auto-login off, so provisioning writes the file itself.
  - Logging the admin in instead: its desktop session would not serve the agent's lookups [INFERENCE: launchd keeps a
    gui domain per user; not tried], and the admin's session must stay out of the agent's reach.
  - An empty password for `agent`: anything that takes a password (the login window, `su`) would let anyone in as
    `agent`; a random one that nobody keeps leaves nothing to guess.
- **Consequence:** every session runs the agent's full desktop as its first login (Finder, Dock, first-login work):
  in a 6 GiB VM, 568 processes instead of 235 and 782 MiB compressed after a test run, measured while the first-login
  Setup Assistant screens still opened. Provisioning marks those screens as seen (`~/.skipbuddy` and the per-user
  `com.apple.SetupAssistant` keys a user who went through them has on macOS 27.2.1, with the guest's version and
  build), so they should not open; this is not yet confirmed on a VM. A macOS update that adds a screen needs its key
  added to `SETUP_SEEN` in `provision.sh`.
  Nothing outside the guest sees the display. The kcpassword encoding is reversible, so root and the admin can
  recover the password; it unlocks only the agent's account. A golden provisioned without this setting fails these
  tests until `emu vm golden provision` builds a new one (the guest scripts are in its digest).

### Key forwarder tests: a build-tagged upstream and image override, no production knob (#134) {#D-076}

- **Decision:** The `TestKeyProxy*` integration tests run the real route (`emu run`, sidecar, the tool's base-URL
  setting) against a local upstream that records requests. Two overrides make that possible, and both exist only
  under the `integration` build tag: `internal/keyproxy/upstream_integration.go` replaces the provider's host with a
  value set by the linker (`-ldflags -X ...keyproxy.testUpstream=`) when the test builds the forwarder image, and
  `internal/driver/docker/keyimage_integration.go` lets an emu built with the tag (`bin/emu-keytest`) run that image
  by the variable `EMU_TEST_KEYPROXY_IMAGE`. The path allowlist and header handling are unchanged: only the
  destination differs.
- **Reason:** a flag, environment variable or config key that redirects the forwarder would be a way for a
  prompt-injected agent or a bad config to send the held key somewhere else. With the tag the symbol is not in the
  binary at all. `internal/keyproxy/override_test.go` builds the forwarder without the tag and checks with `go tool nm`
  that the variable is absent (and, as a control, present with the tag), and that no file of a production build names
  either override.
- **Rejected:** a `--upstream` flag guarded by a runtime check (still compiled in); tagging a test image with the name
  emu computes for its own forwarder image (it would replace the production image in the local store).
- **Consequence:** the tests cover the forwarder's behaviour end to end except its TLS leg to the real provider through
  Squid, which needs a real key (#135). After a SIGKILL of `emu run`, what is guaranteed is that the forwarder exits
  on end of input, so nothing serves the key; the watcher removes the rest when the session ends; `emu reap` removes a
  sidecar that outlived both, once it is older than the start grace.

### Risky-path assessment covers every commit of the imported range (#191) {#D-077}

- **Decision:** `readBranch` classifies the changes of every commit in `base..tip` (or all commits reachable from the tip
  when it shares no history with HEAD), read with one `git log --raw -z --no-renames -m`, in addition to the final
  diff. A flag that only an intermediate commit raises is kept with the reason suffix `; only in commit <sha12>` (the
  oldest commit carrying it) and blocks or asks for review like any other. `emu review --branch` lists the paths changed
  in some commit but absent from the final diff, with the commits and the `git log -p` command that shows them;
  `emu review --json` gives each file's commits and a `reverted` list.
- **Reason:** a change made in one commit and undone in the next is in no base-to-tip diff but is in the history the
  owner merges, and is checked out on rebase, bisect, cherry-pick or checkout. Without this, a `.husky` hook added and
  then removed never blocked, and its content never reached the screen. The secret scan already covers every commit.
- **Consequence:** the log output is parsed sequentially, because an agent-chosen path can hold any byte but NUL. The
  cost is one extra `git log` per branch. History is not rewritten or squashed.
- **Rejected:** one `git diff` per commit (cost grows with the branch); squashing the agent's history (out of scope).

### The VM route accepts a guest only from the slot's own NIC and with this boot's identity (#187) {#D-078}

- **Decision:** `waitSSH`, which session start, `emu vm doctor`, `emu vm golden provision` and `golden create`'s first
  boot all use, takes every lease that names the slot's MAC, newest first, and accepts an address only when, after
  its `true` probe over ssh, the host's neighbour table (read as root through `sudo -n vm-pf neighbours`, the
  `neighbour` effect, since macOS 27's `arp` lists no entry to an unprivileged user) maps it to
  that MAC. A missing or different entry skips the address, and the wait goes on to the next lease or poll; the
  timeout error names the last skipped address and the NIC that answered for it. Then, for each boot of a fresh
  session clone, a per-session identity (`session_id.go`): emu writes 32 random bytes (hex) into a fresh 0700
  directory under `$EMU_TMP` (temp kind `vm-id`) and passes it to `emu-vm run` as `--share emu-id=DIR:ro`. After
  `waitSSH` and before the tunnel or any push, emu runs `sudo -n provision.sh session-id-read` over the guest admin's
  login (#202): it mounts the share with `mount_virtiofs` on a fresh 0700 root mount point under
  `/private/var/run`, prints the token and unmounts it. emu retries for up to 60 s (`Driver.idLimit` in tests),
  compares with `crypto/subtle.ConstantTimeCompare`, refuses at once on a different token and after the wait on
  none, and deletes the host directory when `boot` returns, whatever the outcome. `golden provision` writes the
  sidecar `vm_dir/<golden>.session-id-read` beside a golden it publishes, as #213 does for `.macos`; `emu run` and
  the route's `Doctor` refuse a newest golden without it before anything boots, naming `emu vm golden provision`.
  `emu vm doctor`'s throwaway clone gets an identity too and reads it over the admin's login. A root LaunchDaemon
  copying the token at boot does not work: macOS 27's privacy controls deny a launchd job reading a virtiofs share
  (`System Policy: head deny(1) file-read-data`), while the same read under sshd is allowed (owner decision, seen on
  a live boot).
- **Reason:** a lease records the hardware address its client declares, and every clone has the same host key and
  authorized keys, so a guest that got a lease recorded under the other slot's MAC would receive the next session's
  workspace, HOME, GitHub context and env file. The NIC's MAC is set by `emu-vm`, and a guest without root cannot
  answer ARP with another one. The check follows the probe because the host has a neighbour entry only for an
  address it has just talked to; the probe pushes nothing, and the key it signs with is one every clone accepts.
  Trying older leases too keeps a planted lease from blocking the slot's real one. A guest root may be able to send
  frames and answer ARP under another MAC [INFERENCE: whether vmnet drops frames whose source is not the NIC's MAC
  is untested]; only the VM booted with the share holds its token, root in the other guest included, and a
  different token means another VM answered: no retry. The guest may still be finishing its boot when ssh first
  answers, hence the wait. Sessions boot the newest golden whatever its digest, so without
  the sidecar an older golden would fail every session on the 60 s timeout instead of naming the fix.
- **Consequence:** one root `arp` read per accepted probe and one to a few ssh reads per session boot. The guest
  scripts change, as with #199, #200, #201 and #213: a golden needs `emu vm golden provision`, then `emu vm doctor`.
  **Verified live on host macOS 27.2.1 (26B131):** provision then doctor pass with the identity read over
  ssh; and `TestVMLeaseSpoofRecorded` (`-tags vm`, two sessions) found that `bootpd` **refused** a lease for slot
  1's address under slot 0's MAC requested by an unprivileged guest process (slot 0's leases unchanged), so on this
  macOS the unprivileged spoof does not work at all; the neighbour check and the identity hold either way, and the
  test reruns after macOS updates. Not covered: provisioning's own boot, `golden create`'s first boot, and `emu
  import`'s recovery boot of a leftover clone, which sends no workspace, environment or key (only the host's commit
  ids for the status probe); its export is imported through the same review as any session's.
- **Rejected:** trusting the pinned host key (shared by every clone); a host key regenerated per clone at boot (it
  needs the same root daemon to report the new key, and a pin taken from the guest proves less than a token emu
  chose); random MACs per session (the lease's self-declared address stays the only link, and they exhaust the /24,
  design 5.4); checking the identity on a recovery boot (a leftover clone from an older golden could then never be
  exported, and its work would be lost); reading the token over the agent's login in a session (the #202 rule: a
  check emu trusts runs over the admin's); retrying on a different token (it cannot be a partial write: the
  daemon renames the file into place).
- **Amended (#344):** the token alone proves only the connection it came on: every later ssh (tunnel, push, tool,
  export) would trust the address and the golden's shared host key, so a guest with root could take the address over
  after the check. `session-id-read` therefore also replaces the clone's ed25519 host key with a fresh one once the
  token is read and prints its public key after the token; emu pins it in `known_hosts` in the clone's bundle
  (`cloneKnown`), and every later ssh of the boot, and `emu vm doctor`'s checks after its identity read, use that
  file. The rejection of a per-clone key above does not apply: the key arrives on the token-checked connection from
  the guest's root, not from a boot daemon. A recovery boot pins its leftover clone's file when there is one. The
  golden sidecar is `<golden>.session-host-key`; a golden with only `.session-id-read` is refused before it boots,
  naming `emu vm golden provision`. `TestImpostorAfterIdentityCheckRejected` and
  `TestSessionPinsItsHostKeyOnEveryConnection` pin it with a fake guest; not yet confirmed on a live boot.

### Sanitize shows every invisible code point; single-line fields use SanitizeLine (#193) {#D-079}

- **Decision:** `sys.Sanitize` writes C1 controls, every Unicode `Cf` character, U+2028/2029, the tag block, variation
  selectors, the Hangul and half-width fillers, U+034F, U+180E and noncharacters as `<U+XXXX>`. `sys.SanitizeLine` is
  `Sanitize` plus newline, carriage return and tab shown as `\n`, `\r`, `\t`; every single-line field with
  session-authored text (paths, branch names, rule ids, verify command and image, draft names and keys, proxy log
  URLs) uses it. A draft title, label or key refuses all of these; a body refuses controls, C1, bidi, the tag block,
  noncharacters and the fillers, and keeps ZWJ and ZWNJ legal. The import report and `emu review --json` list each
  file whose added lines (read with a streamed `git log -p -m`) carry such characters or bidi controls, with a count.
- **Reason:** text in invisible characters is in the bytes that get merged, posted or handed to a model but not on the
  owner's screen; a newline in a path could print lines that read like emu's own report.
- **Consequence:** the listing flags a branch for review and does not block it. `sys.ShownAsCodePoint` is the one
  predicate other previews (outbox, staged GitHub text) rely on through `Sanitize`.
- **Rejected:** blocking the import on these characters (legitimate text uses ZWJ and BOM); homoglyph detection (out of
  scope).

### The outbox preview puts the body behind a gutter and states its size at the question (#194) {#D-080}

- **Decision:** `emu outbox --file` and `--show` print every body line as `  | <line>`, fold three or more blank lines
  into `  | [... N blank lines ...]`, print `body:   N lines, M bytes` in the header, and ask `File a.md as a new issue
  "<title>" (N lines)? [y/N]` (for an op on an issue, the issue's current title). When stdout is a terminal and the
  preview is taller than it, it goes through `emu review`'s pager (`importer.Page`) before the question. `Status` shows
  the body size for every op with a body. A front-matter key in an error is quoted and cut to 40 runes.
- **Reason:** the question is the only control on what is posted under the owner's login; a body of blank lines
  followed by a copy of emu's header could show a different draft above the real prompt.
- **Consequence:** no body line is at column 0. A body line equal to the fold marker looks like a fold; the byte and
  line counts in the header and question stay true.
- **Rejected:** truncating the body (the owner must see what is sent); escaping marker-like body lines (the counts
  already give the true size).

### The merge hint and review pin the reviewed commit; imports report moved refs (#189) {#D-081}

- **Decision:** `emu review --branch` prints the full tip SHA in its diff header and a merge line pinned to it, and the
  import report prints one such line per branch instead of `<ns>/<branch>`. The import reads the refs under its
  namespace before `writeRefs` (a snapshot of branch -> commit) and reports each one it moved
  (`moved <branch>: <old12>..<new12>`) or deleted (`removed <branch> (was <old12>)`). `emu review --branch` on a terminal
  writes `{"branches": {NAME: {sha, time}}}` to `$EMU_STATE/reviewed/<slug>.json` (0600, `config.WriteAtomic`); `emu review` and the
  import report print `reviewed at <sha12>; tip is now <sha12>` when the tip differs, and `emu review --json` carries
  `reviewed_commit` and `moved_since_review`. `emu rm` of the last workspace drops the record like the outbox record.
- **Reason:** the ref moves on every import (`emu schedule` imports after each clean run), so a merge by ref name can
  merge a commit nobody reviewed; "review before building" files are not blocked, so that code reaches the host.
- **Consequence:** one entry per branch, so reviewing B keeps A's. A branch viewed off a terminal records nothing.
  Nothing stops a merge of a moved ref; the owner is told. The snapshot is reusable by a schedule that pauses on a moved ref.
- **Rejected:** an `emu merge` command (out of scope); refusing the import when a reviewed ref would move (a person
  reviewing never blocks the agent's work; the report is the signal).
- **Reopened (#259):** `emu land` is the merge command, and the pin becomes a refusal of a moved tip (D-126).

### `outbox --file --yes` sends only drafts named by checksum (#195) {#D-082}

- **Decision:** `emu outbox` and `--show` print each ready draft's SHA-256, and the list ends with `reviewed: DIGEST`,
  one SHA-256 over the ready drafts' sorted `(name, sum)` pairs. `--file --yes` refuses without `--sum NAME=SHA256`
  (repeatable) or `--reviewed DIGEST`; a ready draft the set does not name, or names with another sum, is skipped as
  `changed since review` and the command exits non-zero. `ReadDrafts` refuses every entry of a name that occurs more
  than once (`duplicate name`), on both routes. `--show NAME` prints every route holding the name, labelled.
  `--file` says in one line when a container session of the repo is running. The interactive path is unchanged.
- **Reason:** the list, `--show` and `--file --yes` each read the outbox afresh, and a running session, or a guest-written
  tar with a repeated name, could change what is sent between them; the checksum ties what was read to what is sent.
- **Consequence:** an unattended caller reads the list first and passes what it read. `--reviewed` covers the ready
  drafts of one route; with drafts on two routes use `--sum`. The live-session note is advisory: the listing can still grow.
- **Rejected:** a session lock during review (the outbox is the session's to write); sending the first of two same-named
  entries (nothing tells which one was read).

### The guest's sshd takes only root-owned public keys; the admin's password is discarded (#199) {#D-083}

- **Decision:** golden provisioning writes `/etc/ssh/sshd_config.d/000-emu.conf` (`PasswordAuthentication no`,
  `KbdInteractiveAuthentication no`, `PermitRootLogin no`, `PermitUserRC no`, `AuthorizedKeysFile
  /etc/ssh/emu-keys/%u`) and moves the admin's and the agent's keys to root-owned files there (`sshd-config`). A last
  step (`admin-lock`) replaces the admin's password with 128 random bits nobody keeps. Root cannot reset an admin that
  holds the guest's SecureToken, as the Setup Assistant's first account does, without the old password (`dscl .
  -passwd` fails with `eDSAuthFailed`, -14090). So `admin-setup.sh`, which the owner runs with sudo at `emu vm golden
  create`, asks once for the password typed in Setup Assistant and replaces it with 128 random bits through `dscl .
  -passwd /Users/ADMIN OLD NEW` (given the old password, the change keeps the SecureToken), then names the admin in
  `/etc/emu/admin-password-replaced`. `admin-lock` asks `sysadminctl -secureTokenStatus ADMIN` and skips the reset of a
  SecureToken holder that record names. Without the record it keeps the password and writes
  `/etc/emu/admin-password-kept` (root-owned, 644). Any other admin is reset, and a failed reset fails the step.
  `agent.sh check` (`emu vm doctor`) asserts that sshd offers only `publickey`, that the key directory is root-owned
  and not agent-writable, and that `sudo -n` fails for the agent. It prints `FAIL:` on the kept marker, so `golden
  provision`'s last step and `emu vm doctor` fail: keys-only sshd does not cover the local path, as the password plus
  `NOPASSWD: ALL` is guest root one `su` away.
- **Reason:** nothing configured the guest's sshd, so the owner-typed admin password plus `NOPASSWD: ALL` was guest
  root one `su` away, and the agent, owning `~/.ssh/authorized_keys` and `~/.ssh/rc`, could change the path emu logs in by.
- **Consequence:** the guest scripts are in the golden's digest, so a new golden is built (reprovision once). A base
  image without the replaced-password record needs remaking (delete `base.bundle`, run `emu vm golden create`). The
  agent's auto-login password (#174) stays. Guest-to-guest filtering is unchanged.
- **Rejected:** keeping the keys in the home directories with stricter modes (the agent owns the directory); a
  password the owner chooses for the admin (guessable, and no rate limit emu controls).

### A VM session checks its pf rules and tunnel every 5 seconds and stops when either is gone (#203) {#D-084}

- **Decision:** from the tunnel's start until the tool ends, `emu run` polls `sudo -n vm-pf check` every 5 seconds
  and watches the tunnel's `ssh` process. Any status but 0 from the check (a failing `sudo` included), or the tunnel
  exiting, ends the session as a floor breach does: the tool is ended, nothing is exported, the clone is kept. emu says
  `emu: the vm-pf rules are no longer in force (...); the session was stopped` or `emu: the ssh tunnel to the proxy
  exited (status N); the session was stopped` and exits 125. The rules are not reloaded.
- **Reason:** `pfctl -d`, a flushed anchor, or a main ruleset without the `com.apple/*` anchor point (VPN clients,
  firewall tools) left the guest with vmnet NAT's access for the rest of the session, unnoticed; a dead tunnel went the same way.
- **Consequence:** the poll lives in `emu run`, because `emu-vm` outlives it and stops the VM when it dies. A session
  runs at most one interval (plus one check) after the rules go. The cost of one `sudo -n vm-pf check` every 5 s is
  pending measurement on a real VM host; the interval is `Driver.pfPoll`. A guest's open connections end with the VM.
- **Rejected:** reloading the rules under a running guest (its connections may already be open); skipping a check that
  fails for a reason other than the rules (an unverified confinement is not a confinement).

### Sessions refuse to run on an allowlist, image, helper or forwarder older than the binary (#208) {#D-085}

- **Decision:** (1) The rendered proxy files' digest is the `emu.proxy.digest` label on the proxy container. `proxy.Up`
  recreates a proxy whose label differs when no session network (`emu.deadline` label) exists, and refuses the new
  session with `the proxy is running an older allowlist; emu reload restarts it (live sessions: N)` otherwise;
  `emu reload` recreates the proxy (`up --force-recreate`) instead of `restart`, so the label follows the files.
  (2) `emu build` labels the base image `emu.assets=<digest of the image/ files its Dockerfile reads>`; `ensureImage` refuses a
  different or missing label, naming `emu build`. It refuses, not warns: the image is the sandbox. (3) Extension images
  carry `emu.def=<sha256 over every file of the extension's directory>`; `Check` adds the state `Edited` (definition
  differs from the label) and treats an `emu.base` label other than the base's image ID as `Stale`, so a config-only
  base rebuild is noticed. Both only warn, as `Stale` always did: the extension's content is the owner's. (4) The VM
  route's session start compares the installed `vm-pf` with the shipped copy as `emu vm doctor` does, and refuses on
  drift naming `emu vm install`; `emu-keyproxy --version` prints the asset digest `just build` injects with
  `-ldflags -X`, and a VM session that holds a key refuses a forwarder whose digest is not the binary's.
- **Reason:** each of these ran on older code than `emu version` described, without a note, and the proxy case fails
  open: a host removed from `allow_dev` stayed reachable until the owner remembered `emu reload`.
- **Consequence:** a proxy container without the label is recreated at the next `emu run`, and an image without the
  label is refused until `emu build` runs. An image without `emu.def` shows `edited since build` until rebuilt. A
  forwarder from `go install` or `go build` without the flag reports `unknown` and is refused.
  Follow-up (#226): "live" is a session network the sweep would not remove (`abandoned`: past its deadline plus a
  grace minute with only the proxy and the session's sidecars attached), so the network a killed `emu run` left does
  not block the recreate once its session is over, and a running macOS VM session (a clone whose `emu-vm` lock is
  held, `vm.Driver.LiveSessions`) counts, so a recreate does not reset its connections (#413: the tunnel's `ssh` itself
  survives a recreate, as its `-R` targets the proxy's published host port and opens a connection per request; only
  traffic during the gap fails). `proxy` cannot see the backends,
  so `proxy.Up` and `policy.EnsureProxy` take the counter, built by `docker.CountLive`; a network whose deadline
  label cannot be read counts as live. Not counted: a killed run's network before its deadline, which may still have
  a running session.
- **Rejected:** restarting the proxy under live sessions (their network drops); hashing the whole asset tree into the
  image label (a proxy-only change would force an image rebuild); a warning for the base image (an old sandbox would
  run unremarked).

### Outbox drafts are scanned for secrets and shown with the tracker's visibility and hidden content (#209) {#D-086}

- **Decision:** `emu outbox --file` scans each draft's title and body with the importer's gitleaks scan (same config
  and flags as commits, run on a file in emu's own 0700 temp directory) before asking. A finding, or a scan that
  failed, refuses the draft by rule and line, never by value; `--accept-secret NAME` sends one draft anyway and needs
  a terminal even when `unattended_overrides` names `outbox`. A missing gitleaks is said (`secret scan skipped:
  gitleaks not installed`) and filing goes on. The preview adds `links:` (hosts only), `images: N (hosts)`,
  `mentions:` and `HTML comments: N (not rendered on GitHub)` when non-empty, and `repo:` carries the tracker's
  visibility from one `gh repo view --json visibility` per run; the question says PUBLIC for a public tracker.
  `emu outbox --show NAME` and `--json` run the same scan and the same visibility fetch (owner decision, #226):
  `--show` adds `secrets: none found | flagged: ... | skipped` and the visibility on `repo:`; `--json` adds
  `visibility` per route and `secret_scan` and `secret_detail` per draft. The plain list does not, so it stays a
  local read.
- **Reason:** the outbox posts session text under the owner's login on every `--net` profile, `llm` included, and a
  posted secret stays public. Images are fetched by GitHub's image proxy when the issue is viewed, so a URL path can
  carry data; HTML comments are invisible on GitHub but present in the text.
- **Consequence:** `emu outbox --file` needs the scanner to be useful, but filing does not depend on it, as import
  does not. Links and mentions are shown, not blocked.
- **Rejected:** blocking links or mentions (legitimate in issues); a provenance trailer on filed text (it marks the
  text as agent-written but changes what the owner approved and does not stop leaks).

### The VM sibling installer walks paths without following links (#212) {#D-087}

- **Decision:** `siblingsScript` resolves each path one component at a time from `/Users` with `cd -P`, refuses a
  component that is a symlink or, below `/Users/agent`, is not owned by root, creates missing parents as root, and
  deletes and installs relative to that directory (`rm -rf ./leaf`, `mv ... ./leaf`). `/Users/Shared` is refused by
  `guestRefusal`. A refusal fails the session start naming the path.
- **Reason:** the agent owns its home and can make a parent a symlink before the refresh; root then deleted and wrote
  at the path the agent chose.
- **Consequence:** a copy is root-owned and read-only, but the agent can still hide it by renaming a parent it owns;
  the next start puts it back. A sibling whose parent the agent replaced stops the start until the parent is removed.
- **Rejected:** only checking the path as text (the bug); chown/removal of agent-owned parents (it would delete
  agent files silently).

### A VM session refuses to publish emu's own tunnel ports (#214) {#D-088}

- **Decision:** on the macOS VM route, `--publish` and the policy `publish` key refuse guest ports 3128 (the proxy's
  tunnel) and 3129 (the key forwarder's tunnel) before the session boots, with a message naming the port's use. Other
  ports publish as before. The refusal is in the VM session plan, so both sources are checked the same way.
- **Reason:** a `-L` publish forwards the session's loopback address to the guest's loopback port of the same number.
  For 3129 that reaches the forwarder, which holds the provider key, so any local process or user could spend it; for
  3128 it reaches the proxy. Found by reading the argument construction (`keyproxy.go` says "No host TCP port
  carries the key"); the chain was not run.
- **Consequence:** a repo whose policy publishes 3128 or 3129 stops its VM sessions with that error until the port is
  changed. The container route is not changed: its forwarder is a separate container. If per-tool listeners land
  (#186), the tunnel ports change and this list must follow; `TestPublishRefusesTunnelPorts` fails until the port
  constants and the tunnel strings agree again.
- **Rejected:** dropping the publish silently (the owner asked for a port and would not know why nothing appeared);
  refusing only at the flag (the policy key reaches the same plan and would bypass it).

### A golden is tied to its base and shows the guest's macOS and age (#213) {#D-089}

- **Decision:** the golden's digest also covers the pinned host key line and the guest's `sw_vers` version and build;
  `golden create` records the latter in `guest-macos` beside `known_hosts`, and the manifest gets a `macos VERSION
  BUILD` line. Each golden has a `.macos` sidecar in `vm_dir` that `golden ls` and `emu vm doctor` print with the
  golden's age; doctor warns (without failing) past 60 days or when the host's macOS is newer than the guest's.
  The IPSW download follows redirects over https only, like `fetchFile`; no digest is checked because Apple
  publishes none for a restore image.
- **Reason:** after a new base, provisioning reported "nothing to provision" and every session failed the host-key
  pin; and nothing showed how old the guest's OS was, though a guest escalation is the route's stated precondition.
- **Consequence:** the next `golden provision` builds a new golden (the digest changed). A base made
  earlier has no `guest-macos`; provisioning asks the booted clone once. Updating macOS inside a golden stays out of
  scope.
- **Rejected:** reading the build from the stopped base (not possible without booting); putting the version in the
  golden's name (the name pattern is relied on); a file inside the bundle (emu-vm owns its contents); making old age
  fail doctor (an old golden still works).

### Host state is owner-only, assets are the embedded tree, every temp kind is swept (#216) {#D-090}

- **Decision:** `LoadConfig` creates `$EMU_STATE` mode 0700 and chmods an existing one; `siblings/` and
  `siblings/<slug>` are 0700 (each numbered leaf, the bind mount's source, stays 0755). `materializeAssets` removes
  every on-disk entry that is not embedded and replaces a directory that is a symlink or not mode 0755. The key
  forwarder's image tag is the digest of the embedded files, and `docker build` receives the embedded inputs as a tar
  stream on stdin, so the build does not read the state directory. `MkTemp` takes a typed kind; the sweep set is that
  kind list, and a name's kind is everything before the last `-<pid>.`, so `home-seed`, `sync` and `vm-setup`
  directories left by a killed process are swept.
- **Reason:** `$EMU_STATE` was 0755 with world-readable sibling copies, and a `.go` file planted under the
  materialised `internal/keyproxy/` was compiled into the binary that holds the provider key. Three temp kinds were
  never recognised, so a tar of home files outlived a crash.
- **Consequence:** the materialised directory is not a trust boundary against a process running as the owner, which
  can still write there between the check and a `sudo`; the code comment says so. The container user reads staged
  siblings through the 0755 leaf; dockerd resolves the 0700 parents as root. [INFERENCE] Not run against Docker
  Desktop: if uid 1000 cannot read a staged sibling there, stage under `$EMU_TMP` instead.
- **Rejected:** hashing the on-disk tree (the bug); a dockerignore on the on-disk context (it filters, it does not
  attest); stat-checking only known files (a new file would pass).

### Image extensions build to a staging tag and refuse Dockerfiles emu cannot read (#215) {#D-091}

- **Decision:** `emu build --image NAME` builds to `emu-NAME:building`, checks layers, labels and `ENTRYPOINT`
  against the local base, and only then tags `emu-NAME:latest`; any failure removes the staging tag and leaves
  `:latest` alone. `CheckDockerfile` refuses a `# syntax=` or `# escape=` directive before the first instruction, a
  heredoc without its terminator, and a `COPY --from` or `RUN --mount from=` that is neither an earlier stage nor
  digest-pinned. `ParseName` reserves `keyproxy`.
- **Reason:** a failed post-build check left an image runnable under `:latest`; emu's parser could be blinded by a
  heredoc opener it matched inside a quoted string, and unpinned `--from` images were pulled unchecked.
  The built image must also keep the base's `User` and set none of the variables emu owns (`imageext.OwnsEnv`: proxy,
  locale, job, forwarder, sandbox and `EMU_` variables and `HOME`; `PATH` is allowed, the entrypoint keeps additions;
  a value equal to the base's passes), else the build refuses and `:latest` stays. A killed build can leave an
  `emu-NAME:building` tag: `emu ls` notes each one, `emu build --image NAME` removes its own before building and a plain
  `emu build` removes every one no running build holds.
- **Consequence:** emu still parses with its own line scanner, so the check is a guard against mistakes in the owner's
  own file, not a sandbox. A legitimate Dockerfile that needs a syntax directive must drop it.
  A staging tag is not guarded by its name alone (#234): each extension build holds a `flock` on
  `$EMU_TMP/locks/image-build-NAME.lock` from before it removes a stale tag until it ends, and a plain `emu build`
  (and the `emu ls` note) skips a tag whose lock is held, taking the lock itself while it removes one. A second
  `emu build --image NAME` while one runs refuses. The kernel drops the lock with its holder, so a killed build
  leaves a tag that is a leftover at once.
- **Rejected:** replacing the parser with BuildKit's (out of scope); untagging `:latest` after a failed check (it
  would break a working image).

### A policy file that cannot restrict what it names is an error (#217) {#D-092}

- **Decision:** a name in a repo's `env` table equal to any policy key (case-insensitive) is refused with `NAME is a
  policy key; it must come before the [..env] table`. `LoadPolicy` fails on a `[repo."PATH"]` table whose path does
  not exist or is not a directory, and on two tables naming the same directory (`os.SameFile`). `emu policy show`
  says in one line when tables exist and none matches the repo.
- **Reason:** TOML puts every line after `[repo."P".env]` into that table, so `net = "llm"` or `verify = ...` written
  there became an environment variable and the repo silently ran on defaults; a table for a mistyped or moved path
  matched nothing, and two tables for one directory overwrote each other in map order.
- **Consequence:** a policy file that names a vanished repo stops every emu command until the table is removed.
  `ParsePolicy` (no filesystem) is unchanged except that it also refuses two keys that clean to one path (`/r` and
  `/r/`), naming both; the path checks are in `LoadPolicy`. `LoadGlobalPolicy` reads no `[repo]` table, so `vm_dir`
  (and with it the reaper's VM pass) does not depend on one (#368); an unattended `emu reap` prints a given error
  once (`reap-error` stamp in the state directory).
- **Amended (#368):** a `[repo."PATH"]` table whose path is on an unmounted volume counts as vanished: every
  interactive command fails until the table is fixed; it is not treated as away. The reaper does not read `[repo]`
  tables, so such a table cannot stop it, and a restriction must never silently drop.
- **Amended (#423):** the unattended schedule agent loads the policy for the one repo it acts for (`LoadPolicyFor`): another
  repo's `[repo]` table that is faulty in any way (path gone, not a directory, doubled, relative, or an invalid
  setting value) is skipped, since that repo's restrictions do not apply to this one and every interactive command
  still fails on it. A fault in the repo's own table, a bad global key or invalid TOML still fails.
- **Rejected:** warning instead of failing (the review's point is that the restriction goes unnoticed); matching
  paths case-insensitively (not verified, and wrong on case-sensitive volumes).

### One credential deny list for include, context, siblings and home_seed (#218) {#D-093}

- **Decision:** `homeseed.DeniedName` is the one name check. `context` paths and `siblings` roots are refused when
  they, or anything below them, match it or hold a nested `.git`, as `home_seed` refuses; a sibling root's own
  basename is checked too. `include` only warns on stderr, because it is the owner's explicit choice and comes back
  with an import. `home_seed` trees skip `.git` (directory or file) at any depth, and a walk also checks each path as
  written (through the symlinked parents) against the denied home stores. The list includes `.envrc`, `.dev.vars`,
  `*.env`, `credentials.toml`, `credentials.tfrc.json`, `.vault-token`, `*.p8`, `*.ppk`, `*.jks`, `*.kdbx`,
  `*.tfstate*`, `.sentryclirc` and `fish_history`.
- **Reason:** the same file was refused by one route and copied by the others; `.git/config` remotes and hooks rode
  along with a cloned skills directory.
- **Consequence:** a context directory with a `sessions/` or `*.db` file is refused until narrowed. An include
  with a denied file still copies it, after a warning.
- **Rejected:** refusing in `include` (breaks deliberate `.env` fixtures); scanning file contents (out of scope).

### A workspace is tied to the repository's root commits, not only its path (#219) {#D-094}

- **Decision:** seeding records the host repo's sorted root commit ids (`git rev-list --max-parents=0 HEAD`) in the
  volume label `emu.roots`, the host record (`roots`) and the VM store's `meta.json`. `emu run`, `import` and `sync`
  refuse when the repo at the path has other root commits; `emu rm <path>` refuses likewise, `emu rm <slug>` does not.
  A workspace without an identity adopts the current repo's on first use, with a note. **Owner (#226):**
  `run --fresh` over another repository's workspace (the host record names other root commits) discards its HOME
  too, like `emu clean --home` (#206), and says so in its question. `preflight` finds it with `workspace.OtherRepo`,
  asks, calls `Destroy` with `ScopeAll` instead of `ScopeClone`, and only then `workspace.Replace`: the new identity
  and date, and none of the HOME's recorded use, the outbox's filed record and the tool-config manifest (`ResetHome`).
  `Admit` lets `--fresh` through without writing the record, so a declined or failed `--fresh` changes nothing and
  the next one still sees the other repository.
- **Reason:** the slug is a basename plus 24 bits of a path hash, so a new clone at an old path, or a deliberate
  collision, started on another repository's clone, HOME and `refs/agent/<slug>` namespace. A HOME kept across
  `--fresh` carried the old repository's logins, caches and tool config into the new one.
- **Consequence:** a legacy container volume has no label; only the host record guards it until `--fresh` or `rm`.
  Adoption trusts the first repo to run after the upgrade. Root commits are shared by forks, so a fork at the same
  path passes the identity check: it is served the original's clone and HOME, and its `--fresh` keeps HOME like any
  same-repository `--fresh`. Only the host record decides whether the HOME goes: a workspace whose record was lost
  (the volume label or the store's `meta.json` still guard its clone) keeps its HOME under `--fresh`. `--fresh`
  asks before deleting either way. The unimported-work check is unchanged: it measures the clone against the
  repository now at the path, so over another repository's clone it probably needs `--force` (not run). Not run
  against Docker or a VM; the driver side is the existing `ScopeAll` of `emu rm`.
- **Rejected:** lengthening the hash (renames every volume); comparing the path alone (a moved or recloned repo at
  the same path is the case); refusing `--fresh` (the message names it as the way past); writing the new identity in
  `Admit` and resetting HOME afterwards (a declined `--fresh` would lose the fact that the HOME is another
  repository's); a `Driver` method that reports the volume label's or store's identity too (a larger interface for the
  rare lost-record case).

### Removing a schedule stops its session; a signalled tick stops its container; the reaper says when it is blind (#220) {#D-095}

- **Decision:** `emu schedule rm` names the running session container of the schedule's repo (docker route), asks, or
  refuses without a terminal unless `--force`, and stops it after the agent is booted out. A tick forwards SIGTERM and
  SIGHUP to its `emu run` and waits; `emu run` passes an `onStop` that runs `stopContainer` on the same signals. `emu
  reap` logs one line when it cannot reach a daemon and `DOCKER_HOST` or `DOCKER_CONTEXT` names one. `just install` and
  `emu schedule add` copy `DOCKER_HOST`, `DOCKER_CONTEXT` and `EMU_*` into the plists; `emu run` warns when
  `com.emu.reap` is not loaded.
- **Reason:** a `--yolo` session ran on to its deadline after its schedule was removed, and a reaper that looked at
  another daemon or state than the owner's shell did so without a sign.
- **Consequence:** a variable changed after `add` or `just install` needs a re-add or re-install to reach the jobs. The
  VM route's sessions are not looked for by `rm` (its `emu run` stops the VM on SIGTERM already). A reap on a host
  with no daemon variables set stays silent when Docker Desktop is down.
- **Rejected:** logging on every unreachable reap (Docker Desktop being off is normal); copying the whole environment
  into the plists (secrets would land in a world-readable plist).
- **Decision (follow-up, #226):** stale captured variables are named, not refreshed. `emu schedule ls` compares each
  plist's `EnvironmentVariables` with what emu uses now (first the shell's `DOCKER_HOST`, `DOCKER_CONTEXT` and `EMU_*`; see #235) (`schedule.StaleEnv`),
  prints `stale environment: NAMES no longer match what emu uses now; run 'emu schedule rm NAME', then 'emu schedule add'
  again` and adds `stale_env` to `--json`. `emu run` does the same for the `com.emu.reap` plist and says `run 'just
  install'`. The not-loaded and stale warnings are printed every time to a person at a terminal, and once to an
  unattended run (no terminal or `--no-input`, which is a schedule's tick): `reap-warned` in the state directory holds
  the last text such a run printed and is deleted when the warning goes away, so a fix and a later regression warn
  again.
- **Reason:** a tick every few minutes logged the same warning each time and buried the log; a stale plist was only
  discoverable by reading it.
- **Consequence:** nothing rewrites a plist; the owner re-adds. A schedule's own log still gets the warning once,
  after each change. The #235 entry below defines the comparison.
- **Rejected:** rewriting the plists from `emu run` (an unattended job editing its own launchd definition); a rate
  limit by time (the warning would return while the fault stands); silencing the warning for unattended runs (nobody
  would see it).
- **Decision (follow-up, #235):** "stale" compares effective values, not the invoking shell's text. A plist's docker
  endpoint (its `DOCKER_HOST`, else its `DOCKER_CONTEXT`'s, else the default context's) is compared with the current
  context's endpoint, both read with `docker context inspect` from Docker's own config (the shell's `DOCKER_HOST` and
  `DOCKER_CONTEXT` are removed from that call); a plist context Docker no longer knows is stale, and an unreadable
  current context gives no verdict. The plist's `EMU_*` values are compared with `config.EmuEnv` (what
  `config.LoadConfig` uses now), and an `EMU_CONFIG`, `EMU_STATE` or `EMU_TMP` directory the plist names must still
  exist. The message reads `NAMES no longer match what emu uses now` and `stale_env` keeps its shape. The resolver is
  injected (`schedule.Effective.Endpoint`, `Host.Endpoint`), so unit tests run no docker.
- **Reason:** comparing with the shell's text called a correctly captured plist stale from any shell that set the
  variables differently (or not at all).
- **Consequence:** `ls` and `emu run` give the same answer from any shell; a change of Docker's current context or of
  the `EMU_*` directories shows as stale at once.
- **Rejected:** comparing with what `emu schedule add` would capture from the shell (still shell-dependent).

### A bare name that is both a subdirectory and a workspace or repo name is refused (#221) {#D-096}

- **Decision:** `rm` and `clean` refuse a bare name (no separator, not `.`/`..`) that is a directory inside a larger
  work tree, not a work-tree root, when it also names a workspace or a known repo; the message gives both readings
  with the command for each (`emu rm ./app`, `emu rm <workspace>`). Names with a separator and work-tree roots keep
  the directory meaning.
- **Reason:** The directory won silently, so `emu rm --force app` meant for repo `app` deleted the enclosing
  monorepo's workspace and unimported work.
- **Consequence:** `--force` semantics are unchanged; only the ambiguous case needs `./name` or the slug.
- **Rejected:** Making the workspace win (breaks `emu rm dir` for the enclosing repo); changing `--force`.

### Fuzz targets for session bytes, a non-writable toolchain, an audit of what ships, a pinned Go toolchain (#223) {#D-097}

- **Decision:** each parser of bytes a session wrote has a native fuzz target with an invariant, its seeds run in
  `just test`, and fuzzing stays manual (CONTRIBUTING.md). The Dockerfile's rust stage runs `chmod -R go-w` on the
  toolchain trees before the final stage copies them; a unit test checks the Dockerfile, and the opt-in integration
  tests `TestImageHasNoWorldWritableFiles` and `TestImageSetuidBinariesAreKnown` check the built image. `just audit`
  also runs `osv-scanner scan image` on the emu and Squid images when they are present, and `just vuln` runs
  `govulncheck`; both stay report-only. `go.mod` pins `toolchain go1.27.4`. `check` runs `vm-test` when Swift is
  installed; the image's two scripts join the `just lint-sh` and `just syntax` lists, and a `wsscript` test runs
  shellcheck (`-S error`) over each embedded script.
- **Reason:** `--include` validation was bypassed twice for want of adversarial input, the `rust` image's toolchain is
  world-writable (183 entries in the built image, all under `/opt/rustup` and `/opt/cargo`), the audit saw one Go
  dependency, and the host key forwarder was built with whatever Go was installed.
- **Consequence:** an existing image keeps its modes until `emu build`. The fuzz seeds are the only fuzzing `just test`
  does. The setuid allowlist is the Debian bookworm base's; a new package that adds one fails the test until reviewed.
  `just audit` skips an image that is not built; `toolchain` must be raised by hand on a Go advisory.
- **Rejected:** a fuzz time budget in `just test` (a shared machine, and a flaky gate); failing `audit` or `vuln` on
  findings (an unchanged commit would fail overnight); chmod in the final stage (a second copy of the trees in a layer).

### Host work on imported data is bounded in time, memory and disk (#222) {#D-098}

- **Decision:** `emu import` fetches into a quarantine object directory (`<git dir>/objects/emu-quarantine-*`, the
  repository's directory as its alternate, packs forced with `fetch.unpackLimit=1`) selected through
  `GIT_OBJECT_DIRECTORY` for the length of the report phase, and moves the pack in only once the import goes ahead. New
  blobs are sized from object headers; the import refuses when they inflate past the bundle's free-space budget and
  lists blobs over 50 MiB as `LARGE FILES` (review, not block). Host git commands and gitleaks run under a 5-minute
  timeout (`repo.GitTimeout`); the review diff streams through the sanitizer under an idle timeout; report sections
  and JSON arrays that grow with the history are capped. `RouteOf` opens `project.yml` with `O_NOFOLLOW`, only as a
  regular file, reading at most 1 MiB.
- **Reason:** a small bundle can inflate to gigabytes and a command without a timeout blocks the owner's workstation;
  a blocked import left unreachable objects behind.
- **Consequence:** `GIT_OBJECT_DIRECTORY` is set process-wide during the report phase (emu is single-threaded there);
  a blocked import's objects stay in `objects/emu-quarantine-*`, not in the object store, so the review command the
  refusal names (`env GIT_OBJECT_DIRECTORY=<dir> GIT_ALTERNATE_OBJECT_DIRECTORIES=<objects> git -C <repo> log -p ...`)
  works; the next import sweeps such directories older than 24 hours (never fresh ones: a linked worktree may be
  importing into the same directory), and SIGINT/SIGTERM remove a running import's own. An over-size refusal discards
  its quarantine. Git's output about the bundle is bounded too (#354): the branch list, `diff --raw` and `log --raw`
  are read through a byte cap (`repo.GitCapped`) that kills git past it, an import refuses more than 1000 branches or
  1M changed paths, and the branches reach `git fetch` on stdin, not argv. A diff
  that legitimately needs more than 5 minutes per command is reported as a timeout. Not run against a real VM or
  container. Follow-up (#226): the two size refusals (the inflated-blob ceiling, and an export stream past its limit,
  `ExportJob.TooBig`) are now `sys.Refusal`s built by `sys.RefuseNoTry`, which has no `try:` line because no command
  gets past a size ceiling; `sys.Refuse` still demands a runnable command, and its source scan does not cover
  `RefuseNoTry`. The verify run's `git bundle create` (`driver.RunVerify`) is a `repo.GitBounded` command too, killed
  after `repo.GitTimeout`, and its failure line says `git bundle timed out`.
- **Rejected:** a per-command environment threaded through every git call (large change for the same effect);
  a total timeout on the review diff (it would kill git while a person reads); keeping the direct fetch.

### Git-backed unit tests run without the owner's git configuration (#226) {#D-099}

- **Decision:** `internal/testgit.Main`, called from a `TestMain` in each package whose unit tests run git (cli, driver,
  driver/vm, emu, importer, repo, schedule, workspace), sets `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1` and
  a fixed author and committer (`test <test@localhost>`) for the whole test binary.
- **Reason:** git-backed tests committed under the owner's global config, so `commit.gpgsign=true` made them run gpg
  and fail intermittently (`gpg: signing failed: Cannot allocate memory`; the two identity tests failed the same way
  under `just check`). A test-by-test `t.Setenv` is forgotten by the next test that commits. The vm package's `newRig`
  commits a repo (`gitRepo`) in almost every test, so a transient gpg failure under the parallel load of `go test
  ./...` fails whichever vm test it hits [INFERENCE]: the likeliest cause of a vm unit failure that passed on rerun.
  It did not reproduce: `go test -count=20 -race ./internal/driver/vm` passed, and the poll goroutines
  (`watchEgress`, `watchFloor`) are each stopped and awaited at the session's end (`stopEgressWatch`,
  `stopFloorWatch`).
- **Consequence:** the environment identity outranks `-c user.name`/`user.email` in a test's own git calls, so every
  commit a test makes is authored by `test`. A new package whose tests commit needs the one-line `TestMain`
  (CONTRIBUTING.md says so); nothing fails when it is missing, the tests just read the owner's config again. The
  docker package has no `TestMain` of this kind: its integration tests set `-c commit.gpgsign=false` per call, and its
  one unit test that runs git only does `git init`.
- **Rejected:** a `go test` wrapper or `just` variable setting the environment (a bare `go test ./pkg` would skip it);
  one shared `TestMain` (Go allows one per package); a test that fails when a package lacks the call (a source scan
  for git use is a guess about what counts as running git).

### A public tracker's text outside --net llm is warned about, and refused for --yolo and schedules (#211) {#D-100}

- **Decision (owner):** warn always; refuse when `--yolo` or a schedule is involved, unless a per-repo policy
  key opts in. `stageGitHubContext` reads `gh repo view -R <issues_repo> --json visibility` once (the lookup from #209)
  on any profile but `llm` and warns `issues_repo <r> is public: its text can be written by anyone; this session is on
  --net dev (use --net llm)`. A visibility gh cannot state counts as public. It then refuses when the run is `--yolo`
  or cannot ask (no terminal, or `--no-input`, which every schedule's run passes), unless the repo's `allow_public_tracker
  = true`. `emu schedule add` prints the same line and refuses the same way before its confirmation. The policy keys
  are `allow_public_tracker` (repo only) and `gh_host` (global only). The host's gh runs through the
  pure `ghEnv`, which drops `GH_REPO`, `GH_FORCE_TTY`, `GH_DEBUG`, `GH_BROWSER`, `BROWSER`, `GH_EDITOR` and pins
  `GH_HOST` (policy `gh_host`, default `github.com`); the outbox compares the whole issue URL, host included. Once per
  run emu reads the token's scopes and warns on `repo` or `workflow`.
- **Reason:** `--issues --yolo` on a public tracker handed strangers' text to an agent with dev egress and no
  permission prompts, while the docs only advised `--net llm`; gh inherited the owner's redirecting variables.
- **Consequence:** an unattended or `--yolo` run of a public tracker needs `--net llm` or the key. "No terminal" stands
  in for "a schedule" at run time, so a CI or cron `emu run` is treated alike. A tracker whose visibility lookup fails
  is refused for those runs rather than let through. A token with no scopes header (fine-grained) is never warned about.
  Not run against real gh.
- **Rejected:** warn only (leaves the unattended case open); refuse always (blocks deliberate manual runs); a
  `--allow-public-tracker` flag (a flag is what an agent driving emu would pass); reusing `unattended_overrides` (it
  covers only runs without a terminal, and `--yolo` at a terminal is also refused).

### A repo's HOME can be reset alone, and reopening it wider than its narrowest use warns (#206) {#D-101}

- **Decision (owner):** the command is `emu clean --home [repo|workspace]` (an `emu run --fresh-home` may
  follow as a convenience); reopening a "tainted" HOME with a wider profile warns and never refuses. `clean --home`
  deletes the HOME volume, or the VM store's `home.tar` with its `home_seed` record, keeps the clone, asks like `rm`
  (`--force` without a terminal) and refuses while a VM clone awaits recovery. The workspace record
  (`$EMU_STATE/workspaces/<slug>.json`, 0600) gains `home`: the narrowest `--net` the HOME was opened with and whether
  `--issue`/`--pr`/`--issues` or `--yolo` was used; `--fresh` keeps it, `clean --home` clears it. Opening a HOME that
  saw `llm` or staged GitHub text on `dev` prints `this HOME was used by a session on untrusted input; emu clean --home
  resets it`. At each session start emu prints one line per watched shell, git or CLI config file in HOME that changed
  since the last session start, minus what `home_seed` placed, and keeps a per-route manifest
  (`$EMU_STATE/home-manifest/<slug>.json`, 0600). The container entrypoint restores the image toolchain's
  `~/.rustup/toolchains/<tc>/bin` links at every start.
- **Reason:** HOME persists across sessions, profiles, tools and `--fresh`, so a session on untrusted input could leave
  shell startup files, CLI hooks or MCP servers, or a replaced `cargo`, for a later `dev`, `--yolo` or scheduled
  session; only `emu rm` reset HOME, and it deleted the workspace too.
- **Consequence:** the manifest is taken at session start (a helper on the container route, `home.tar` on the VM
  route), not at session end: one helper per session instead of two, and it compares the same
  points in time (start to start). It is agent-written data, only printed. Claude Code rewrites `~/.claude.json` on
  most runs, so it is often listed. The manifest holds at most 500 entries per watched path, so a flooded directory
  cannot hide the others; a path cut short is recorded in the manifest and each start prints `HOME: manifest truncated
  at 500 entries under ~/<path>; N more watched paths there not checked` (#355). A `rust-toolchain.toml` can still select a toolchain installed in HOME, and the
  copied `librustc_driver` is not re-checked. Which files each pinned CLI auto-loads was not tested; nothing here was
  run against a real container or VM.
- **Rejected:** refusing a tainted HOME without a flag (owner's choice: warn); `emu run --fresh-home` as the only shape
  (`clean` already deletes parts of a workspace); a fresh HOME per session by default (out of scope: logins and caches).

### Golden package installs run as `_emu-build`, script-free, under the vm-pf rules (#201) {#D-102}

- **Decision (owner: the installs run as a new `_emu-build` account created by `provision.sh`):**
  `provision.sh` creates `_emu-build` (uid and gid 602, hidden, no password, shell `/usr/bin/false`, home
  `/var/empty`, not in `com.apple.access_ssh`, refused if an admin). npm and pip resolve, download and run any
  allowed script as that account in a staging directory with a cleared environment; its leftover processes are
  killed after each command. npm installs with `--ignore-scripts` into a staging prefix that root copies into place
  (`ditto --noextattr --noacl --noqtn`, then root-owned; a link resolving outside the tool is refused). pip builds a
  wheelhouse with `pip wheel --only-binary :all:` and root installs only those wheels, offline; the venv's python
  runs only as `_emu-build`, since `.pth` files run at its startup. A new per-entry policy key
  `install_scripts = true` (npm and pip only) runs that package's own script and no dependency's (`npm rebuild
  NAME`; pip builds NAME alone from source into a wheel), still as `_emu-build`. The agent CLIs are installed
  from `image/clis`' lock with `npm ci --omit=dev --ignore-scripts` and `npm rebuild @anthropic-ai/claude-code`,
  as in the image; the two files are part of the golden's digest. `golden provision` and `emu vm doctor`'s
  throwaway clone load the vm-pf anchor once the VM has started and vmnet's bridge is up, before the first ssh, and
  end it with a session's slot accounting after the VM has stopped (`pfCtl`, shared with sessions); provisioning
  refuses to start without vm-pf installed. Each vm_tools package's resolved tree (sorted) is printed by
  `provision.sh`, kept in the golden's `.trees` sidecar in `vm_dir`, and its differences from the newest earlier
  golden's are printed before the new golden is published.
- **Reason:** without this, every transitive dependency resolved on provisioning day runs its install scripts as guest
  root with the NAT's open egress, in the clone that becomes every Apple session's golden, and `agent.sh check` would
  pass a root-level change.
- **Consequence:** the golden carries one more account. `provision.sh`, the lock and `install_scripts` are golden
  digest inputs. A package whose command
  needs its install script (a native binary fetched at install) fails `agent.sh check` until its entry names
  `install_scripts`. A package with no wheel for the guest's Python fails at `pip wheel` unless it opts in. The tree
  comparison is shown, not enforced; a golden with no earlier `.trees` has nothing to compare with.
  Not exercised: no VM was booted for this change; `_emu-build`'s creation, `ditto`'s copy, the npm and pip commands
  and the anchor during provisioning are tested only with fakes on the host.
- **Rejected:** the existing admin without sudo (owner's choice: the admin owns the staging tree, and the admin's
  key and sudo rule stay usable while scripts run); installing into the final path as the build account and
  chowning (the build account's files, links and ACLs would be reused); `pip install` as root from the index
  (resolution and any sdist build would run as root); hash-pinning every transitive dependency of `vm_tools`
  packages (out of scope).

### On the macOS VM route the agent's startup files never answer a check emu trusts (#202) {#D-103}

- **Decision (owner):** a leftover clone is exported and the session starts from a fresh clone. `emu run`
  first recovers each clone an earlier session left unexported, as `emu import` does (boot, export into the store, stop,
  delete), then clones the golden; a failed export refuses the session, keeps the clone and names `emu import`.
  **Decision (implementer, per the issue):** the egress self-check runs over
  the guest admin's login; the include extraction and the context and `home_seed` refreshes, with the files they
  receive, run over the admin's login as `sudo -n -u agent /usr/bin/env -i HOME=/Users/agent PATH=... /bin/bash
  --noprofile --norc -c <script>`. Every session needs the guest admin's name (`emu vm golden create` writes it).
- **Reason:** each command over the agent's ssh login runs the agent's shell startup files first, and those persist in
  `home.tar` and in a reused clone, so the party being checked could answer the egress check or skip a refresh while
  emu reported it done. pf confines the VM, not a user, so the admin's answer is the same one.
- **Consequence:** a run after a killed session costs one more boot and export. A clone taken over can no longer hold a
  previous session's GitHub context, so there is no "clear" path. Other agent-login steps (seed, sync, status, export,
  the tool) still run the agent's startup files: their results are agent-authored data already. The agent's login
  shell's behaviour under `sshd` command execution, and the guest admin's `sudo -u agent`, were not exercised on a
  real VM.
- **Amended (#410, owner decision):** a leftover whose recovery keeps failing refuses every run. The refusal of `emu
  run` and the failure of `emu import` name `emu import` and `emu run
  --fresh --force`, which discards the clone and the work in it that was never exported and keeps `home.tar` and the
  logins. When `Destroy` deletes a started, never exported clone (`--fresh`, `emu rm`) it prints one line naming it;
  the store's meta record holds only that clone's name, which carries the session's pid, and nothing else is recorded.
  Rejected: a durable lost-work record (only a person's own `--fresh --force` or `rm --force` discards a leftover,
  schedules refuse `--fresh`, and a record needs a state file, a reader and an expiry) and a new flag (it would
  duplicate `--fresh --force`).
- **Output (#346):** the host keeps at most 1 MiB of a guest command's stdout and 16 MiB of the status probe's, stops
  a command that prints more and fails the step. Unrouted guest stdout and stderr reach the terminal through
  `sys.Sanitize` a line at a time after a `guest: ` prefix (a line over 8 KiB is cut with `[cut by emu]`), as a
  helper's stderr does (D-007). Only the tool's own ssh keeps the raw terminal.
- **Rejected:** keeping reuse and relying on the admin self-check alone (the tool would still start where the earlier
  agent's files and processes ran); running the refreshes as root (the files they write must stay the agent's).

### A session record kept forever, and emu quarantine to stop and freeze a repo (#224) {#D-104}

- **Decision (owner):** `$EMU_STATE/sessions.jsonl` (0600) is append-only and kept forever, never
  rotated; `emu quarantine` stops and freezes and offers no bundle export (`emu import` after the lift does that).
  `emu run` writes a start line once the backend starts the tool (session id, tool, route, `--net`, `--yolo`,
  `--issue`/`--pr`/`--issues`, published ports, subnet or guest address, image id or golden, pid) and an end line
  (exit status; reason `exited`, `deadline`, `disk-floor`, `oom`, `signal`, `egress-lost`, `vm-exited`); `emu import`
  writes each assessed branch (commit, `accept_risky_paths` acceptances, blocking paths, secret-scan state), whether
  `--accept-risky` was given and whether it imported; `emu outbox --file` writes each sent draft's name, checksum and
  issue. Each line is one write to an `O_APPEND` file. `emu log [--json] [repo]` prints a repo's events; `emu denied`
  and `emu allowed` join each client address and time to a container session's subnet. `emu quarantine [repo]` marks the
  workspace record (`quarantine.since`, making a record when there is none), which `Admit` (run, import, sync),
  `emu clean` and schedule ticks refuse or skip with `try: emu log REPO`, and `emu gc` passes over; it then SIGTERMs the
  holder of the workspace lock (the lock file holds its pid), stops leftover session containers, and prints a
  read-only, network-less `docker run` and the macOS VM store's path. `--lift` needs a terminal; `emu rm --force`
  discards.
- **Reason:** after a suspected injection the owner needs to know which sessions ran with what, how they ended and what
  each import accepted, and to stop and freeze a repo without `emu rm`, which destroys the evidence.
- **Consequence:** the record grows without bound (small: a few hundred bytes a session). It is not tamper-evident
  against a process running as the owner (out of scope). A session whose emu run is SIGKILLed has no end line; the
  proxy join treats it as still running. macOS VM traffic reaches the proxy through the ssh tunnel, so `denied` and
  `allowed` cannot name a VM session. Stopping a macOS VM session goes through its emu run (SIGTERM ends the tool and
  exports the clone, as on a logout); a VM whose emu run is gone is only reported. `emu outbox --file` refuses while
  quarantined (the drafts came from the suspect session; listing and `--show` stay allowed). `emu run` has no
  `--inspect` mode: the printed `docker run` is the container route's inspection, and the VM route's is reading the
  store's tar files. Not run against a real container, VM or schedule.
- **Rejected:** rotating the record by size (owner: keep forever); exporting a bundle from `emu quarantine` (owner: no);
  a separate quarantine file beside the workspace record (the record already gates run, import and sync through
  `Admit`); letting `unattended_overrides` cover `--lift` (a host agent may quarantine, never lift).

### Host secrets encrypted at rest with dotenvx, key in the login Keychain (#173) {#D-105}

- **Decision (owner):** emu reads and writes dotenvx-encrypted stores itself: the env file
  (`~/.config/emu/env`) and, through the same package (`internal/secretstore`: `All`, `Get`, `Set`, `Encrypt`), the MCP
  OAuth token store (#110). The private key is in the login Keychain (service `emu-dotenvx`, one account per store;
  `env` for the env file), read with `security find-generic-password -w`. emu runs the `dotenvx` binary through
  `sys.CmdContext` with an argument vector, never a shell string, in a clean environment holding only the private key
  (`DOTENV_PRIVATE_KEY_*`, named after the file's public-key variable): dotenvx lets a variable already in its
  environment win over the file, so a host variable must not reach it. `Set` copies the store into a private
  directory beside it under the same file name, runs `dotenvx set`, decrypts the copy with the Keychain key and checks
  it holds the old secrets plus the new value, fsyncs, sets mode 600, renames over the store and fsyncs the directory,
  under a `flock` on `<store>.lock`; any failure removes the copy and returns an error, the old file untouched.
  `emu secrets encrypt` migrates a plaintext file (or creates a store holding one seed value) the same way, with
  dotenvx's keypair made in that private directory, the key moved into the Keychain and the directory removed.
  `emu secrets set NAME` reads the value from standard input. `NAME!=COMMAND` lines (#107) are left alone by dotenvx
  and keep working in an encrypted file. A plaintext env file is still read, with one warning per run
  (conservative: refusing would break the sessions of anyone who upgrades).
- **Reason:** backups, Time Machine and copies held readable provider keys and tokens. dotenvx is the format the owner
  already uses, and shelling out keeps its cryptography out of emu.
- **Consequence:** a process running as the owner can ask the Keychain for the key, so this protects data at rest only.
  dotenvx and `security` take the value (or key) as an argument, visible in the process table for the moment they
  run; the new private key sits in a mode 700 directory for the length of the migration. A plaintext file replaced by
  `emu secrets encrypt` leaves its old blocks and any earlier backup readable (rotate keys). Needs the `dotenvx`
  binary on `PATH` for session starts with an encrypted file. A value with a line break is not passed to a session.
  Not exercised: the Time Machine snapshot check, and a real Keychain write (tests use an in-memory Keychain; the real
  dotenvx was run against a temp store).
- **Rejected:** a Go dotenvx implementation (a new dependency and our own crypto); keeping the private key in a
  `.env.keys` file (plaintext key beside the data); `dotenvx set` in place (not atomic, writes mode 644, and creates a
  new keypair when the file has none); refusing a plaintext env file (breaks existing setups); passing the value to
  dotenvx over standard input (it does not take one).

### omp is a session tool (#180) {#D-106}

- **Decision (owner):** `emu run omp` starts omp (the version `image/clis` pins) as a fifth tool, on both routes.
  It is installed from `@oh-my-pi/pi-coding-agent` through `image/clis`' lockfile (#204) with install scripts off,
  with the Bun runtime from the same lock's `@oven/bun-*` platform packages, in the image and the VM golden. Its
  env-file keys are `CLAUDE_CODE_OAUTH_TOKEN` and `ANTHROPIC_API_KEY`, which the key forwarder holds: the session gets
  `ANTHROPIC_BASE_URL` and `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` (omp takes its OAuth path only for a
  value containing `sk-ant-oat`) or `ANTHROPIC_API_KEY=emu-proxy-held`. Its ChatGPT provider is the shared omp login
  (next entry). `--yolo` is `--auto-approve`. Every omp session gets `PI_CONFIG_FILES=/etc/emu-omp-settings.yml`, a
  settings overlay that turns off the npm update and plugin checks and disables every provider but `anthropic` and
  `openai-codex`; `PI_CONFIG_FILES` and `PI_CODEX_WEBSOCKET` are reserved against policy `env`. Antigravity is left
  out. The session's egress is the vendor lists of the providers its forwarder holds keys for (#186): claude's for
  Anthropic, codex's for the ChatGPT login, each less the upstream host only the forwarder reaches. Anthropic alone is
  claude's held class; the ChatGPT login alone is the new class `omp-codex`, both are `omp-claude-codex`, neither is
  the shell class. `.omp/` is on the import's blocking agent-config list and `.env` on its blocking environment-file
  list (#207), so a session cannot plant config the host's omp loads.
- **Reason:** without the forwarder, omp's OAuth logins would sit readable in the session and its egress would widen to
  every provider it routes to (#85). With both of omp's providers held by the forwarder, the session holds no
  credential, and its egress is exactly its providers' vendor hosts. In the owner's spike the openai-codex login and a
  prompt worked with no new host; the only hosts omp was refused were the npm registry and unused providers' model
  catalogs, which the overlay turns off instead of allowlisting. The npm lockfile install (the owner's choice over the
  release binary) gives omp the same pin, integrity check and script-free install as the other CLIs.
- **Consequence:** Two more egress classes: each profile's pool splits into 16 slices (the smallest pool is a
  /24; /25 pools are refused) and the macOS VM listeners run 3132-3149 (`EMU_PORT_BASE` up to
  65514). A login made inside an omp session (in the repo's
  `~/.omp`) reaches no provider: its upstream is refused to the session whenever the forwarder holds that provider,
  and an omp session with neither key nor login has no vendor host at all. omp's OAuth requests carry another
  client's identity with a token every repo shares, an account-terms risk emu cannot settle. Not run live: an
  Anthropic prompt on each route (owner).
- **Rejected:** the pinned release binary (section 1.1 of the design; owner chose the npm lockfile); allowlisting the
  catalog and registry hosts the spike saw; a per-session login inside omp; Antigravity (it downloads Google's agy at
  first use and would need its own pin and hosts).

### omp's ChatGPT login is held on the host and by the key forwarder (#180) {#D-107}

- **Decision (owner):** Sessions never talk to omp's auth broker. `emu login add omp` runs the host's
  `omp login openai-codex` against an owner-only store, `$EMU_STATE/logins/omp/` (#181's store, lock and pin), which
  holds omp's own `agent/` directory, a `home/` and `credential.json` (the access token omp printed last). Every host
  run of omp gets only `HOME` and the working directory in the store, `PI_CODING_AGENT_DIR=<store>/agent`,
  `OMP_AUTH_ENCRYPT=0`, and the host's `PATH`, terminal and locale. At an omp session start emu reads the token under
  the store lock and, when it would not outlive the deadline plus 10 minutes, runs `omp token openai-codex
  --force-refresh` (no listener) and pins its account. The token goes to the session's key forwarder on stdin, on a
  new `chatgpt` route (`POST /backend-api/codex/responses`, `GET /backend-api/codex/models`, the OpenAI body rules,
  `chatgpt-account-id` and residency set from the token's claims). One forwarder holds the env file's Anthropic key
  and the ChatGPT token together and picks the key by path; `emu-keyproxy` takes `--provider` once per key and one key
  per stdin line. The session gets `~/.omp/agent/models.yml` (linked read-only, as codex's `auth.json`) pointing
  openai-codex at the forwarder with a placeholder key and remote compaction off, and `PI_CODEX_WEBSOCKET=0`.
  `chatgpt.com` joins the keys listener. `emu login rm omp` revokes the refresh token read from `omp auth export` at
  `auth.openai.com` with codex's client id, then deletes the store.
- **Reason:** an auth broker would run a large third-party runtime as a session-reachable process with the owner's
  rights, accepting credential uploads from any bearer holder, so one session could plant a login every later session
  of every repo would use (security review, epic #183). `omp token` has no listener and the store
  is reachable by no session. omp takes a `models.yml` base URL for openai-codex and sends the account header only
  for a JWT, so the forwarder can stand in for `chatgpt.com` and add the header itself; unlike codex (D-025), the
  session then needs no token at all.
- **Consequence:** Every omp session of every repo draws on one ChatGPT account, spendable through the forwarder's two
  paths only. omp on the host is a dependency of `emu login add omp` and of every omp session start that needs a
  refresh; without it those fail naming the install. The forwarder's key line limit rises to 8 KiB for the JWT. Tested
  with fake tokens and a fake omp only; whether the ChatGPT backend wants more than the account and residency headers
  from this client is unverified until the owner's live prompt in two repos.
- **Rejected:** the omp auth broker as a session sidecar or host process (above); a shared `agent.db` in sessions
  (shared writable state across repos, as #181 rejected for codex); giving the session the access token as codex does
  (the forwarder can hold it, so it should).

### A provisioning run's child output goes to a log file, not the scrollback {#D-108}

- **Decision (owner):** `emu vm golden provision` captures what each step's host programs (ssh into the
  guest and the tar pipe) write to stdout and stderr, in `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600,
  directory 700, one file per run, with a `==> STEP` heading before each step's output). With a terminal and without,
  nothing of it is printed while steps succeed. When a step fails, emu prints that step's last 40 log lines, each
  through `sys.SanitizeLine`, then the log's path, then the error. emu's own `Info` lines, the `emu-vm` process's stderr
  and the downloads before the first step are unchanged.
- **Reason:** pip resolver logs, npm warnings and `simctl` lines flooded the scrollback and hid the single status line
  and emu's own messages.
- **Consequence:** the log can hold what the guest's tools print, so it is owner-only. Logs are kept; emu does not prune
  them. A step's output is not shown live; read the log with `tail -f`.
- **Rejected:** printing everything when stderr is not a terminal (the capture is the same either way, so a CI run is
  as quiet and as debuggable); deleting the log after a success (the owner may want to read warnings of a good run).

### `allowed_actions` in `ls`, `review` and `outbox --json`, and no `hint` (#229) {#D-109}

- **Decision (owner):** `emu ls --json` (per workspace), `emu review --json` (on the document and on each
  branch) and `emu outbox --json` (per route) carry `allowed_actions`, a list of `{"action": "import", "command":
  "emu import /repo"}`: a stable snake_case name and a runnable, shell-quoted command, derived from the item's state
  with the commands emu's own refusals already name (`import` for a workspace holding work emu import has not brought
  back, `review` for a repo or an imported branch, `file` for an outbox with a ready draft). No `--json` command prints
  an error as JSON, so there is no `hint` field: the `try:` line of a refusal on stderr is the hint.
- **Reason:** a host agent driving emu had to encode the state machine itself to know what is valid next.
- **Consequence:** the field never lists `--accept-risky`, `--yes`, `--force`, `denied --allow`, `--accept-secret`,
  `--sum` or `--reviewed`, and a command carries no text a session wrote except a branch name emu validated as a ref,
  quoted with `sys.ShellQuote`; draft titles, bodies and file names never appear. Tests assert both. A listed command
  is not a grant: the gates still apply when it runs.
- **Rejected:** listing the override beside the review (it hands a program the way past a gate, #76); `outbox --show
  NAME` as an action (the file name is the session's text); an error object with a `hint` in `--json` (nothing prints
  one, and adding it would change the contract for every command).

### An idle watchdog for runs without a terminal: `--idle-timeout`, 20m in schedule ticks (#227) {#D-110}

- **Decision (owner):** `emu run --idle-timeout DUR|off` and the policy key `idle_timeout` (global or per
  repo) end a session whose tool wrote nothing to stdout or stderr for DUR, as `--timeout` ends it (container: stop,
  then remove; macOS VM: SIGTERM to the tool's ssh, then the export). Liveness is any byte emu relays: the docker
  client's output on the container route, ssh's on the macOS VM route. It is off by default for a one-off run and
  20m in a schedule's ticks (the tick sets `EMU_SCHEDULE_TICK` in emu run's environment); the flag, then the repo's
  table, then the global key override either default. A session at a terminal never gets it. The session record's
  end `reason` is `idle-timeout` (`deadline` stays the total limit's), and emu run's stderr, which a tick logs, says
  `the tool produced no output for Ns (--idle-timeout DUR)`.
- **Reason:** `--timeout` bounds only total time, so a hung CLI in an unattended run held the repo's one session slot
  until the full timeout.
- **Consequence:** with the watchdog on, emu relays the tool's output through a pipe instead of handing the docker
  client or ssh its own stdout and stderr. A tool that thinks or retries silently for longer than the limit (a
  throttled claude retrying 429s) is ended; such a repo sets `idle_timeout` higher or `"off"`. `idle-timeout` counts
  as an abnormal end toward a schedule's pause (#228).
- **Rejected:** a default for every run without a terminal (owner: one-off runs keep it off); storing
  `--idle-timeout 20m` in each schedule's arguments, as `--net llm` is stored (the flag would beat the policy key, and
  existing schedules would not get it); using `--timeout`'s reason for both limits (the record could not tell a hang
  from a long run).

### Dev sessions get Go modules from emu's own module proxy, never from storage.googleapis.com (#237) {#D-111}

- **Decision (owner):** one shared container, `emu-goproxy` (`cmd/emu-goproxy`, `internal/goproxy`, image
  `emu-goproxy:<digest of its sources>` built by `emu build` and `emu up`), runs in the proxy's compose project and
  serves the Go module proxy protocol to dev sessions: GET and HEAD only (anything else 405), only the protocol's paths
  with the module path and version in their escaped form (anything else 404), `/sumdb/sum.golang.org/...` passed
  through to `sum.golang.org` with `supported` answered itself. It fetches from `proxy.golang.org` and follows the
  redirect to `storage.googleapis.com` server-side, leaving only through Squid's `goproxy` listener (container port
  3151), which serves its own internal network alone and whose list (`allow-goproxy.txt`) is exactly those three
  hosts. `proxy.golang.org` and `sum.golang.org` left `proxy/allow-dev.txt`. A dev container session's network gets
  the container joined to it, and the session `GOPROXY=http://emu-goproxy:3150,direct`; a dev macOS VM session's
  tunnel adds `-R 127.0.0.1:3131:127.0.0.1:<published port>` and `GOPROXY=http://127.0.0.1:3131,direct`. A
  `GOPROXY` in the repo's policy env wins. The immutable responses (.info, .mod, .zip) are cached under
  `$EMU_STATE/gomod`, least recently used first: a write that takes the cache past 10 GiB prunes it to 9 GiB (the
  proxy counts the bytes it writes and walks the cache only then), and `emu gc --delete` prunes it to 10 GiB. It logs
  method, path and status only. The start self-check expects it to answer on dev and not on llm.
- **Reason:** `proxy.golang.org` redirects every module zip to a signed URL on `storage.googleapis.com`. Allowing that
  host lets a dev session upload to any bucket it names: Squid sees only the host of a tunnel, and reading the method
  and path needs TLS interception (rejected in D-022).
- **Consequence:** the go command fetches `GOPRIVATE`/`GONOPROXY` modules directly, never through a proxy, so the
  proxy and its cache only ever hold public modules. A module `proxy.golang.org` lacks falls back to `direct` (git
  through the dev listener, so GitHub only). An llm session has no Go module access. `GOSUMDB` stays the default and
  goes through the proxy; `sum.golang.org` is on no session's list. The container's port is published on the host's
  loopback (`EMU_PORT_BASE` + 22, default 3150), so the egress network (not internal) is attached for that alone; the
  binary sends every request through the proxy URL it is given, `NO_PROXY` ignored. A recreate drops the container from
  live sessions' networks, so `emu run` keeps an older one while sessions are live and `emu reload` replaces it.
  `emu reload`, and `emu up` or `emu run` when the proxy was not running (after `emu down`), rejoin the proxy to every
  live session network (aliased on the key forwarder and MCP gateway networks) and the Go module proxy to each dev one
  (`docker.ReconnectProxy`, #360), so the drop lasts only while the containers restart. The same rejoin runs when
  `docker compose up` itself started or replaced a container (a changed `compose.yaml`), which `proxy.Up` reports as
  `started` (it ran real work, not the quick no-`--wait` path), so the session-start fast path with both containers up
  and unchanged adds no docker call (#413).
- **Rejected:** `storage.googleapis.com` in `allow_dev` (allows uploads); one proxy per session (the
  cache would not be shared, and each session would start another container); serving private modules (they never
  reach a proxy); caching the version list, `@latest` or the checksum database (they change upstream).

### `emu denied` hides the macOS VM's background traffic by default and attributes the rest by time (#238) {#D-112}

- **Decision:** the macOS VM route's connections reach the proxy through published ports, so the proxy sees them from the
  `emu-egress` network's gateway address (`docker network inspect`), not from the guest. `emu denied` and its
  resolver treat that address as the VM route: a request made while a macOS session's `start`/`end` lines cover its
  time is attributed to that session; any other is `vm-background` (the guest's own Apple traffic), hidden unless
  `--all` and counted on stderr. `--session NAME` and `--repo PATH` keep the entries of that session or of the repo's
  sessions (the `start` lines' `slug`) and never the background. The filters run before the last-N cut.
- **Reason:** that traffic can fill the log (1928 of the last 2000 entries in one sample), pushing a session's own
  denials out of `emu denied N`.
- **Consequence:** the guest's background requests made while a macOS session runs read as that session's: the proxy
  cannot tell them from the agent's (same address, no listener in the log). `--json` gains `vm_background`; its
  other fields are unchanged.
- **Rejected:** hiding everything from the gateway address (it would hide a macOS session's real denials); logging
  the listener port in squid's access log (a format change for the proxy, and the digest label would flip every
  running proxy to stale).

### omp sessions load the MCP gateway's servers from a read-only plugin directory (#110, #180) {#D-113}

- **Decision:** An omp session with MCP servers gets `--plugin-dir DIR` ahead of its own arguments, with DIR holding
  one file, `.mcp.json`, `{"mcpServers":{"emu-NAME":{"type":"http","url":"<gateway>/NAME/mcp"}}}` (`mcprun.OmpArgs`,
  `mcprun.OmpMCP`). DIR is `/etc/emu-mcp` on docker (the file bind-mounted read-only, as gemini's settings) and
  `/private/var/emu-mcp` on the VM (installed root-owned by the guest admin, as gemini's settings). omp names each
  server `emu-mcp:emu-NAME`.
- **Reason:** omp 19.3.0 (`@oh-my-pi/pi-coding-agent`, `image/clis/package-lock.json`) has no MCP flag or variable
  (`src/cli/flag-tables.ts`). It reads MCP servers, http and sse included, from `.omp/mcp.json` in the project, from
  `mcp.json` in its agent directory (`~/.omp/agent`, `src/discovery/builtin.ts`), and from plugin roots;
  `--plugin-dir` adds a root, and a root without a `plugin.json` is a Claude-style plugin whose root `.mcp.json` it
  loads (`src/discovery/claude-plugins.ts`, `resolvePluginMCPConfig`; `legacyProviderAllowed` admits it). That keeps
  the configuration out of the repo and out of HOME, where `~/.omp/agent` also holds the shared login's `models.yml`,
  and leaves the repo's and the user's own servers loading.
- **Consequence:** The server names in omp carry the plugin's name as a prefix. Like the other CLIs' forms, this one
  was read from the pinned sources, not run against a live gateway. An omp pin bump must recheck `--plugin-dir` and the
  plugin `.mcp.json` lookup.
- **Rejected:** `~/.omp/agent/mcp.json`, a second file staged in HOME beside the login's `models.yml`, which a
  session's agent could rewrite; `PI_CODING_AGENT_DIR`, which moves omp's whole agent directory and the login with it;
  `<repo>/.omp/mcp.json`, which writes into the repo the session exports.
- **Amended (#409):** the repo's own project MCP servers (`.omp/mcp.json`, `.mcp.json` and the other project sources
  omp reads) still load in an omp container or VM session, by design and as in every other tool: they run inside the
  sandbox like any other repo code the agent runs, and an omp-only switch would make omp differ from claude and codex.
  `emu host run` does set `mcp.enableProjectConfig: false` (and `mcp.allowedServers`) in its omp overlay, because
  there the tool runs on the host, not in a session. Rejected: an omp-only `--config` overlay with
  `mcp.enableProjectConfig: false` (inconsistent across tools); `mcp.allowedServers` (unverified against
  plugin-prefixed names); turning repo-local MCP off for every tool (a larger policy change). omp 19.3.0 and 19.4.8
  have no Cursor project MCP source (`~/.cursor/mcp.json` appears only in their one-time home-directory migration),
  so the host profile's source list is complete.

### Image-extension pin drift is warned about at `emu run`, and `shell` arguments after `--` are the command (#182) {#D-114}

- **Decision:** (A) A container session on an image extension notes on stderr, without refusing, each known pin that
  disagrees with the host checkout: `POSTGRES_MAJOR` against the major of the `postgres:` image in the repo root's
  compose file (`docker-compose.yml`, `compose.yaml`, `compose.yml`), `PLAYWRIGHT_VERSION` against the resolved
  `@playwright/test` in `pnpm-lock.yaml`, `package-lock.json` or `yarn.lock`. The image's side is its `emu.pin.NAME`
  labels. The table is `pinChecks` in `internal/emu/pindrift.go`; a missing label, file or match is skipped, and each
  file is read up to 16 MiB. (B) For the `shell` tool what follows `--` is the command to run; a first argument
  starting with `-` (`-- -c '...'`) is refused, naming `emu run shell -- bash -c '<command>'`.
- **Reason:** a template's pins can drift from the repo it serves (PostgreSQL 17 against a repo needing 18, a
  Playwright whose browsers path is read-only and cannot self-heal) with no warning (#182). `emu run shell ... -- -c ...`
  would execute a program named `-c`, which looks like a bash flag.
- **Consequence:** Only these two pairs are checked; a new pair is a row in the table. The check reads the repo root
  only, not workspaces of a monorepo's packages, and never the session. It does not run on the macOS routes, which
  run no extension image.
- **Rejected:** Refusing on drift (a pin may differ on purpose); checking at `emu build --image` (the image then
  has no session or repo to compare); passing `-c` through to bash for `shell` (the tool's command is the program
  and its arguments, as everywhere else after `--`).

### A linked worktree of a configured repo uses that repo's `[repo]` table (#182) {#D-115}

- **Decision:** A repo root with no `[repo."<path>"]` table of its own that is a linked worktree (`git worktree add`)
  of a repo with a table gets that table: every key, the repo-only ones included, and in every lookup (`emu run`,
  `emu policy show`, import, ls, rm, gc, clean, sync, review, verify, schedules, MCP). A table naming the worktree's
  own path wins. The match (`internal/policy/policy_worktree.go`) needs all three: the root's `.git` is a regular
  file, `git rev-parse --git-common-dir` in the root resolves (symlinks followed) to exactly `<table path>/.git`, and
  `git worktree list --porcelain` in the table's repo names the root. Both git commands run with hooks and fsmonitor
  off and a 10-second bound; the answer is cached per root for the command. `emu policy show` adds
  `# policy [repo] settings come from [repo."<main>"] (via worktree of <main>)`, and `--json` a `worktree_of` field.
  The worktree keeps its own workspace and slug (`repo.SlugOf` hashes its own real path), so a branch gets its own
  session with the main repo's image and policy.
- **Reason:** a host worktree already gets its own workspace, but without the table it runs the base image without the
  repo's `image`, `mem` and `context`, so testing a branch would mean checking it out inside the repo's one workspace
  (#182). A worktree is the same owner's checkout of the same repository, so inheriting the table is intended.
- **Consequence:** The table carries keys that widen a repo's session (`env`, `siblings`, `accept_risky_paths`,
  `provider_tools`, `allow_betas`, `mcp`, `unattended_overrides`). A directory with a crafted `.git` file naming a
  configured repo's git directory, or an existing worktree's admin directory, gets no table, as the configured
  repo's own worktree list does not name it. `include`, `context` and `siblings` name paths relative to the
  worktree's own root: untracked files the main checkout has are not in a new worktree, and a worktree at another
  depth finds siblings at other paths. A worktree whose directory is gone matches nothing.
- **Rejected:** Matching by the `.git` file's text alone (any directory could claim any repo); a per-session
  `--branch` workspace beside the repo's one workspace (a second workspace model when git already has one).
- **Reopened (#259):** stands for host worktrees; a task workspace is a second workspace, not a worktree, and the
  rejection of a second workspace model no longer holds for tasks (D-132).

### Read-only host credentials held by the key forwarder (#242) {#D-116}

- **Decision (owner):** a global `[credential.NAME]` policy table (host, env-file `source`, `header`,
  `scheme`, `paths`, `headers`, `url_env`, `token_env`) is held by the session's key forwarder (`emu-keyproxy`, the
  same `<session>-keys` container or host process, now started for a credential alone too) for `--net dev` sessions
  only. The session reaches it at `<forwarder>/cred/NAME` through the variables in `url_env` and gets
  `emu-proxy-held` in `token_env`. The forwarder sends `GET`/`HEAD` only, no body, on the declared paths (escaped
  path checked: no empty, `.` or `..` segment, no encoded slash, backslash or dot), forwards a fixed read header set
  plus the table's `headers`, replaces the client's credentials, does not follow redirects, and logs method, path and
  status. Every repo gets every table; a `[repo]` table narrows only (`credentials` subset, `credential_paths`
  narrower paths). Declared hosts join `allow-keys.txt`, never a session's list.
- **Reason:** a session needed a GitHub read token (and later registry tokens) without it being readable in the
  session, the same property D-022 gives provider keys. TLS interception stays rejected, so clients reach the host
  by base URL.
- **Consequence:** the `gh` CLI cannot use it (it speaks only HTTPS to its host); `curl`, octokit and other
  base-URL clients can. A token is spendable for reads within the declared paths for the session's lifetime: use one
  that is read-only at its issuer. A provider's API host or key cannot be declared. Writes stay on `emu outbox`.
- **Rejected:** write methods behind an opt-in (owner: never); git smart-HTTP fetch through the forwarder (needs POST
  to `git-upload-pack`; out of scope); per-repo opt-in like `mcp` (owner: global with narrowing); credentials in llm
  sessions; a `gh` shim via `GH_HOST=github.localhost` (relies on an undocumented gh dev path).

### Dev sessions get npm, PyPI and crates.io through emu's read-only registry proxy (#243) {#D-117}

- **Decision (owner):** the `emu-goproxy` container (D-111) also serves npm (`/npm/`), PyPI
  (`/pypi/`) and crates.io's sparse index (`/crates/`), GET and HEAD only, through the same Squid `goproxy` listener
  and the same 10 GiB cache; `registry.npmjs.org`, `registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`,
  `crates.io`, `index.crates.io` and `static.crates.io` left `allow-dev.txt`. Index documents (npm packuments, PyPI
  project pages, sparse index files) pass through uncached, with package URLs rewritten to the address the client
  used; packages (tarballs, wheels and sdists, `.crate` files) are cached, path elements validated and upper case
  escaped (`!x`) so names never collide on the host's case-insensitive file system. Dev sessions get
  `npm_config_registry`, `pnpm_config_registry` (pnpm 11 ignores the npm one, #322), `npm_config_audit=false`, `YARN_NPM_REGISTRY_SERVER`, `YARN_UNSAFE_HTTP_WHITELIST`,
  `BUN_CONFIG_REGISTRY`, `PIP_INDEX_URL`, `PIP_TRUSTED_HOST` and `UV_DEFAULT_INDEX` (policy `env` wins, like
  `GOPROXY`); cargo, which takes no source replacement from the environment (checked with cargo 1.100), reads it
  from `/.cargo/config.toml` in the image and `/Users/.cargo/config.toml` in the macOS golden.
- **Reason:** Squid allows by CONNECT host only, so a session that could download from a registry could also publish
  there with an attacker's token: the risk D-111 closed for `storage.googleapis.com`. Reading the method needs TLS
  interception (rejected in D-022).
- **Consequence:** no session can publish, search, audit or log in to these registries. Lockfiles naming another
  host (yarn 1's `registry.yarnpkg.com`) need re-locking; uv rewrites `uv.lock` against the proxy (D-118). Private
  registries are unsupported until a `[credential]` (D-116) is wired to them. An older macOS golden lacks the cargo
  file until provisioned again (the golden digest includes it). An llm session still has no registry.
- **Rejected:** a separate container and listener per ecosystem or for all three (owner: one proxy, one listener,
  shared cache; the Go proxy's container already has the network, port, tunnel and cache); caching index documents
  (they change upstream); cargo configuration in the session's HOME (writable by the agent and kept per repo).
- **Amended (#424):** `emu vm golden provision` installs its npm and pip packages (`vm_tools` and the agent CLIs)
  through the registry proxy too: the dev listener refuses the registries (403). The tunnel forwards
  the guest's `127.0.0.1:3131` to the registry proxy beside `127.0.0.1:3128` to the dev listener of a shell session,
  and `provision.sh tool-npm`, `tool-pip` and `agent-clis` get a dev session's registry settings (`driver.RegistryEnv`
  at the guest's `127.0.0.1:3131`) as `--env` arguments into `_emu-build`'s environment only, written nowhere in the
  golden. The web proxy stays for what no registry serves (a git dependency, an allowed install script's download).
  The tunnel opens as a step after `guest-pf`: the guest's filter keeps state only from a connection's first packet,
  so a tunnel opened before it is dropped (ECONNREFUSED 127.0.0.1:3128). `npm ci` of `image/clis`' lock fetches its
  `registry.npmjs.org` URLs from the configured registry (`replace-registry-host`'s default, read in npm 11.20, Node
  26.13.1's) and still checks every integrity hash; its hidden lockfile keeps the lock's URLs, a global install writes
  none, and neither `npm ls --parseable --long` nor `pip freeze` prints a URL, so the recorded trees, the manifest and
  the digest name no proxy and no host port. Rejected: the registry hosts on the dev listener (reopens publishing).

### uv.lock goes through a git clean filter in dev sessions; proxy URLs stop the import (#243) {#D-118}

- **Decision (owner):** uv has no mirror setting (astral-sh/uv#9053, closed by design; #6349 open), so a
  session's `uv sync` against `UV_DEFAULT_INDEX` rewrites every `uv.lock` URL to the registry proxy's (checked with
  uv 0.9.16 on two other repos). Dev sessions get `GIT_CONFIG_COUNT`/`KEY`/`VALUE` setting `core.attributesFile` to
  `/etc/emu-registry.gitattributes` (`image/registry.gitattributes`, in the image and, by `provision.sh
  registry-attributes`, the macOS golden) and `filter.emu-registry.clean` to a `sed` that maps the session's proxy
  URLs back to `https://pypi.org/simple` and `https://files.pythonhosted.org/`, so `git add uv.lock` stages PyPI's
  lock. The import's gitleaks config adds the rule `emu-registry-proxy-url`, which finds either route's proxy URL in
  any imported file and stops the import like a secret.
- **Reason:** keeps PyPI publishing closed (D-117) and uv usable; the import rule catches what the filter misses
  (another lockfile format, a tool that replaces `GIT_CONFIG_COUNT`, an agent that edits its git config).
- **Consequence:** in a session the work-tree `uv.lock` holds the proxy's URLs while the commit holds PyPI's; `git
  status` can list it as modified until `git add`. Resolution kept the locked versions on both repos (the staged lock
  equalled HEAD). `core.attributesFile` replaces a session's own global attributes file. An older macOS golden lacks
  the attributes file until provisioned again (the golden digest includes it); until then its filter is unset and the
  import rule stops a rewritten lock.
- **Rejected:** putting pypi.org and files.pythonhosted.org back on the dev list (reopens publishing); dropping
  `UV_DEFAULT_INDEX` (uv repos could not install in a session); `uv sync --frozen` (downloads from the denied files
  host).

### Shared linters in the base; plain `emu build` rebuilds every extension (#179, #244) {#D-119}

- **Decision (owner):** D-053's rule, tools more than one repo needs go in the base, applies:
  `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete` (release binaries pinned by version and sha256) and
  `lsof` (apt) are in `image/Dockerfile`, not the templates. The `go-dev` template, which held only `golangci-lint`
  and `shellcheck`, is removed: emu's own repo needs no extension on the container route. `moon` keeps only moon. A
  template that would carry a tool another already carries moves that tool to the base instead. A plain `emu build`
  rebuilds every extension defined under `~/.config/emu/images/` after the base and helper images, in name order;
  one that fails (bad name, refused definition, failed build or check) is reported, keeps its previous `:latest`, and
  does not stop the others, and `emu build` exits non-zero naming each. `emu build --image NAME` still builds one.
- **Reason:** templates that each pin the same tool (`shellcheck` in three, `golangci-lint`, `cargo-audit` and
  `cargo-machete` in two each, all at the same versions) carry duplicate sha256 pins that can drift apart and store
  the same layers once per image (#179, #244). A repo can select only one image, so a repo needing two templates'
  tools forces the duplication. A base rebuild leaves every extension on the old base until rebuilt by hand, which
  delays the base's fixes to those sessions and keeps the old base's layers on disk.
- **Consequence:** the base grows by the five tools for every repo (linters only: no daemons, listeners or setuid).
  They are one version for every repo; one that needs another installs it in its extension over `/usr/local/bin`.
  The templates' recorded sizes predate the move. `emu build` takes as long as the defined extensions take to build;
  moving a directory out of `images/` leaves that extension out. An owner's copy of `go-dev` under
  `~/.config/emu/images/` still builds until removed.
- **Rejected:** one combined image (D-053; per-repo pins such as Playwright's conflict); `--image all` with the
  default unchanged (stale extensions would stay the default); stopping at the first failed extension (one broken
  definition would block the rest).
- **Amended by D-120:** bare `emu build` no longer builds anything; `emu build all` does what it did,
  and `emu build refresh` rebuilds only what emu built before and is out of date.

### `emu build` takes explicit targets: refresh, all, base or extension names (#179, #244) {#D-120}

- **Decision (owner):** `emu build` has no default target; bare `emu build` is a usage error naming the
  targets and the extensions defined. Targets, as operands: `all` (base and helper images, then every extension
  under `~/.config/emu/images/`, built before or not), `base` (base and helper images only), extension names (several
  allowed, beside `base` too), and `refresh`. `all` and `refresh` stand alone; a target named twice is an error.
  `refresh` rebuilds `emu:latest` only when its `emu.assets` label is not the binary's digest, builds a helper image
  only when its content-named tag is missing, and rebuilds only the extensions in the `Stale` or `Edited` state
  (`imageext.Check`): never one never built or one emu did not build. After `base`, emu names on stderr the built
  extensions it left on the earlier base, with `emu build refresh` as the fix. `all`, `base` and `refresh` are
  reserved extension names, and so are `mcpgw` and `goproxy` beside `keyproxy` (a base build deletes the other tags of
  emu's own `emu-mcpgw` and `emu-goproxy` repositories, which would take an extension's `:latest`). `--image` is
  removed. Refusals that name a rebuild say `emu build refresh` (base out of date or missing), `emu build base`
  (building an extension without a base) or `emu build NAME`.
- **Reason:** one namespace of targets is easier to read and extend than a bare command plus a flag, and a required
  operand is the usual form of a required input. `all` builds templates the owner copied but never built; `refresh`
  is the routine command after an update or a pin edit and skips what has not changed, so a rebuild costs only what
  changed.
- **Consequence:** bare `emu build` and `emu build --image NAME` are usage errors. `refresh` trusts the labels: an apt
  or upstream change with the same `image/` assets does not rebuild the base (use `base` or `all` for that).
- **Rejected:** a required `--image` flag taking `all`, `base` or a name (a flag that must always be given is an
  operand; one name per flag); keeping bare `emu build` as all (the namespace stays split); naming the refresh target
  `upgrade` (suggests version bumps, which it never makes) or `stale`.

### Every session gets an emu guide, and claude and omp are told to read it (#257) {#D-121}

- **Decision (owner):** `emu run` writes `emu-guide.md` into the session's context directory
  (`$EMU_CONTEXT`) on both routes, whether or not the run staged issues, pull requests or MCP results (so
  `$EMU_CONTEXT` is always set). The text is `guide.Text`, compiled into the binary: what the sandbox cannot do and
  why (no `gh`, token, remote or credentials; the proxy's allowlist; the owner's own machine for a pinned binary, a
  certifying run or listening), the rule that a step needing the host stops with a report (what is finished and
  where, the step and why, the exact commands), the handoff (`emu review`, `emu import`, a host `git push`), and the
  outbox (draft names, front matter, the five ops). Unlike the other files there it is emu's text, not delimited as
  untrusted input. The agent is pointed at it two ways: `claude` and `omp` get `--append-system-prompt`, and `codex`
  gets `-c developer_instructions=...`, each with one sentence naming the file (`guide.Prompt`, added by
  `driver.ToolArgs` on both routes), and on the container route
  the image entrypoint keeps one marked block (`<!-- emu:begin -->` to `<!-- emu:end -->`) in `~/.claude/CLAUDE.md`,
  `~/.codex/AGENTS.md`, `~/.gemini/GEMINI.md` and `~/.omp/agent/AGENTS.md`, replacing it at each start and leaving
  the rest of each file alone.
- **Reason:** without it an agent in a session cannot learn why it has no `gh` or remote, or how its work and drafts
  reach the tracker, so the owner has to explain it each time (#1991's agent stopped without a usable handoff). One
  compiled text cannot drift from the commands, and it is the same on both routes.
- **Rejected:** seeding the tools' own context files only (collides with a repo's or the owner's own `AGENTS.md`, and
  the VM route would need its own writer); a session-side `emu-help` command (found only if the agent already knows to
  run it, and the image can lag the binary); a flag for `gemini` (`@google/gemini-cli` 0.71.1 has none that appends to
  its prompt: `GEMINI_SYSTEM_MD` replaces the whole system prompt, and `-i` would send a first message the owner did
  not type).
- **Consequence:** the sentence in a claude or omp session's system prompt and the HOME block cost a few tokens in
  every session. `gemini` finds the guide only through the HOME block, so on the macOS VM route it is not pointed at it (the file
  is still there, and `$EMU_CONTEXT` is set). An agent that ignores the guide gets no
  enforcement from it: the security gates stay where they are.

### At a terminal, the end of a session offers the import and then the outbox (#258, extends D-045) {#D-122}

- **Decision (owner):** when `emu run` ends a session that started, stdin and stdout are terminals and
  `--no-input` is off, it asks `Import it now? [y/N]` if the workspace holds work the host lacks (not when the
  workspace is clean or cannot be measured). A yes runs the ordinary `emu import REPO` after releasing the workspace
  lock; the default is no. After that, if the session's outbox holds drafts `emu outbox --file` would offer, it asks
  `File N outbox draft(s) now? [y/N]`; a yes runs `emu outbox --file REPO`, which still shows every draft in full
  and asks about each. When the repo has no `issues_repo`, the offer is a note instead of a question. A refused
  import or filing prints its `error:` and `try:` lines, and the exit status stays the tool's. Neither question
  passes `--accept-risky`, `--yes` or `--accept-secret`.
- **Decision (owner, #279):** a third question sits between the two: after an import that wrote refs, it asks
  `Review BRANCH now? [y/N]` once per imported branch, default no. A yes runs the ordinary `emu review --branch BRANCH`,
  which runs nothing from the repo; a failed review is printed and the next branch is still offered. The offer is
  made under the same conditions as the import question (terminal on stdin and stdout, no `--no-input`, no schedule).
  The import summary prints one runnable `Review:` line per imported branch above the merge lines, with no
  `<branch>` placeholder, and the session guide lists `emu import` before `emu review`.
- **Reason:** `==> session ended. Bring work back with: emu import ...` makes the owner copy a command they have to
  run anyway. Both steps keep their gates; the questions only save typing.
- **Rejected:** a policy key that turns the questions on (the owner wanted the flow by default); offering the
  override when an import is blocked (it would put a security override one keystroke from every session end, against
  D-045 and the rule that overrides need a deliberate step); one combined question (the two steps have different
  checks and either may be wanted alone).
- **Consequence:** a session run at a terminal with a one-shot tool argument (`emu run claude -- -p ...`) is asked
  too; a bare Enter declines. The outbox is read once more at session end (a helper container on the container
  route, `home.tar` on the macOS VM route). Under a schedule, `--no-input` or piped streams nothing is asked.

### Host agents delegate work to emu tasks: the task model and its trust rules (#259, #260) {#D-123}

- **Decision (owner):** the primary use of emu is a coding agent on the host (Claude Code, Codex,
  omp) that starts emu tasks for the owner. A task is a session bound to one repo, with a name, a workspace and HOME of
  its own, a branch and a state, driven by six verbs: start, status, result, send, cancel, land. The trust rules: the
  session and every byte it writes are untrusted; the host agent is honest but acts on any session-written text it
  reads, so nothing a session writes selects a repo, a network profile, a flag, a command, a tool or a model; a caller
  picks only from what the owner wrote in host policy and never widens it; a task starts on `--net llm`; landing needs
  an owner confirmation emu controls that shows the diff stat and every flag list; pushing stays the owner's. Design:
  docs/design-host-tasks.md (sections 3 to 5).
- **Reason:** without tasks the owner has four manual steps after a session (review, merge, host gate, push); a
  session cannot ask a question and `emu run` holds no channel into the tool; one session per repo keeps two delegated
  tasks from overlapping; and a host agent is not sandboxed and passes the terminal check from a pseudo-terminal
  (#259). The review showed an automatic landing rule, reliance on the host tool's approval dialog, an open `start`
  verb and a shared dependency volume each attackable.
- **Consequence:** goal 1, that the host agent can do little without going through emu, is not met until the result
  of the confinement spike (#261) ships: until then a host agent with a shell can go around every gate, and the docs
  say so. Whether confinement is required or optional is open until #261. Eight recorded decisions are reopened, each
  with its own entry: D-030 (D-125), D-081 (D-126), D-044 (D-127), D-045 (D-128), D-054 (D-129), D-056 (D-130), D-065
  (D-131), D-115 (D-132). D-066 and D-109 stand unchanged.
- **Rejected:** an automatic landing tier (deferred to #274 with the review's objections); the host tool's approval
  dialog as the human gate (it shows arguments the agent wrote, not a diff, and its "always ask" setting cannot be
  verified); a `start` that accepts any repo (planted text could steer the agent to a private repo); a dependency
  volume shared by tasks (deferred to #276); "hands in the sandbox" (D-124).

### Rejected: "hands in the sandbox", the host agent's tools running in the container (#259, #260) {#D-124}

- **Decision (owner):** every session keeps its own agent tool. emu does not offer the mode in which no
  agent runs in the session and the host agent's file and shell tools execute in the container, as Dagger's Container
  Use does.
- **Reason:** it gives up each tool's native editing (the vendor's own read, edit and shell tools become generic calls
  into a container) and emu's per-vendor egress and model routing: the model calls leave from the host agent, outside
  the session's proxy and key forwarder (D-022), so the session's allowlist no longer describes what the agent reaches.
  It also puts every byte the repo's code prints into the context of the agent holding the owner's credentials, where
  in the task model only a marked result crosses.
- **Consequence:** it would not help goal 1 either: the host agent keeps its host tools unless confined (#261).
  docs/design-host-tasks.md section 10.1.

### D-030 reopened: an owner-confirmed `emu land` may merge one reviewed commit (#259, #270) {#D-125}

- **Decision:** D-030 stands for `emu import` and for task workspaces: import checks out and merges nothing, and a
  task workspace creates no directory, worktree or file in the host repo (#263). What changes: a separate command,
  `emu land` (#270), brings one reviewed commit into the checked-out branch after an owner confirmation emu controls,
  by merging the pinned commit with hooks off or by applying its diff as staged changes.
- **Reason:** D-030's reason, that every imported commit is untrusted, still holds and still decides how the commit
  is handled. It never meant that nothing is merged: the owner merged by hand after review. With a host agent that
  step is either impossible (an agent under the lock-down profile has no shell) or ungated (an unconfined agent can
  merge any ref). A merge inside emu can pin the commit, turn hooks off, check the host tree, and show every flag list
  in a confirmation the agent cannot answer.
- **Consequence:** a landing writes the host tree, where agent instruction files are read by the next agent to open
  the repo; the confirmation therefore shows the "accepted by host policy" list (D-129). Until confinement ships, an
  unconfined host agent can still run `git merge` itself (D-123). #270 records the mechanics.
- **Rejected:** a host checkout per task with `git worktree add` (it runs `post-checkout` and LFS smudge on the host
  and puts agent-written files where editors index them).

### D-081 reopened: `emu land` is the merge command D-081 left out (#259, #270) {#D-126}

- **Decision:** the `emu merge` that D-081 rejected as out of scope is added as `emu land` (#270). D-081's pin stands
  and becomes a check: `emu land` refuses unless the tip is the commit the confirmation showed.
- **Reason:** "out of scope" assumed a person runs the printed `git merge` line. With the host agent as the main user,
  that line ends the delegated flow in a command the owner has to copy, or that a locked-down agent cannot run. The
  rest of D-081's reason, that a ref moves on every import so a merge by name can merge a commit nobody reviewed,
  holds, and is why the landing pins the commit.
- **Consequence:** the review and the import report keep printing the pinned `git merge` line for an owner at a
  terminal. Refusing an import when a reviewed ref would move stays rejected.

### D-044 for tasks: a full machine refuses, and a task starts on `--net llm` (#259, #264) {#D-127}

- **Decision (owner):** D-044's rejection of a queue stands for tasks: `emu task start` refuses at once
  when the machine cap, which counts tasks, schedule ticks and macOS VM slots, is full. A task starts on `--net llm`
  with the repo's policy tool and caps and takes no flags; a repo policy key lets the owner give that repo's tasks the
  `dev` profile, and a caller can never widen. The #211 rule applies (D-100). Disk keeps the global floor.
- **Reason:** D-044's reasons hold: a queue would run stale work late and hold a process for hours, and a run nobody
  watches gets the narrowest egress. A refusal at start tells the host agent at once, which can retry or tell the
  owner; a wait would break the start's promise to return at once.
- **Consequence:** the floor poll ends every session when global free space drops, so one runaway task ends the
  others; the docs say so.
- **Rejected:** a bounded wait at start (stale work, and a start that blocks); a per-task disk limit (owner: keep the
  global floor and document it).

### D-045 stands: no `emu push`, and pushing stays the owner's (#259) {#D-128}

- **Decision:** D-045 is unchanged. emu lands at most into the checked-out branch (D-125); the owner runs `git push`.
- **Reason:** D-045's reasons hold: host credentials stay out of emu's tooling, and the repo's pre-push gate runs on
  the host on the landed commit, as today. Delegation adds one: a host agent that could push through emu could
  publish an injected commit with no step after it.
- **Consequence:** the delegated flow ends at "landed"; the branch state of #267 shows "pushed" from the upstream. A
  pull-request landing is deferred (#275).

### D-054 stands; the landing confirmation shows every accepted path (#259, #270, #281) {#D-129}

- **Decision:** per-path acceptance is unchanged. The owner's landing confirmation (#270) lists the paths the repo's
  `accept_risky_paths` let through, by path, and the in-session pre-check lists the repo's `accept_risky_paths` (#281,
  owner decision).
- **Reason:** D-054's reason, that all-or-nothing `--accept-risky` would be used constantly, holds. Its safety rested
  on a person reading the import report and reviewing the accepted paths with `emu review`. With delegated tasks the
  host agent reads the report and the owner may not, and an accepted `AGENTS.md` or skill directory instructs the next
  agent that opens the repo, which is now that host agent. The confirmation is where the owner sees it.
- **Consequence:** a branch whose only change is a policy-accepted `AGENTS.md` still shows it at landing (#270).

### D-056 stands: a verify result is a flag, never an approval (#259, #254, #270) {#D-130}

- **Decision:** D-056 stands: verify runs untrusted code only inside a session's own boundary, the import-time run is
  the only one that counts, and its result flags without blocking. Added: in-session checks (#254, with the commit
  hooks of #251 and the pre-check of #281) are feedback to the agent and never lower a flag; the landing confirmation
  shows the verify state with "not run" as its own state (#267, #270); results are keyed by tree as well as commit, so
  a result survives `apply` and re-signing (#270).
- **Reason:** D-056's reason holds: a branch can change the scripts the command calls, so a pass is only as good as
  those files. Delegation adds a reader that may take a pass as approval, the host agent; so the owner sees the result
  beside the other flag lists at landing.
- **Consequence:** the verify record (`$EMU_STATE/verify/<slug>.json`) gains a tree key; #270 makes the change.

### D-065 covers task workspaces: unimported work is never removed without `--force` (#259, #263) {#D-131}

- **Decision:** a task workspace is removed when its work is landed or it is clean; one holding unimported work is
  never removed without `--force`, as D-065 requires of `gc`. The reviewed record of an unlanded branch survives the
  removal of other workspaces.
- **Reason:** D-065's reason holds: removing unimported work destroys the only copy. Tasks add workspaces per repo
  and clean them up without a person, so the automatic path must be the one that cannot lose work.
- **Consequence:** `--force` stays the owner's flag: no task verb and no control-surface tool passes it, and
  `allowed_actions` never lists it (D-109).

### D-115 stands for host worktrees; a task workspace is not a worktree (#259, #263) {#D-132}

- **Decision:** D-115 is unchanged for a linked worktree the owner creates. A task workspace is a second workspace of
  the same repo, keyed by repo and task name, with no directory in the host repo and a new HOME per task. It takes the
  repo's `[repo]` table because it belongs to that repo, not through D-115's worktree match.
- **Reason:** D-115 rejected "a per-session `--branch` workspace beside the repo's one workspace (a second workspace
  model when git already has one)". For tasks that reason no longer holds: git's model needs a host checkout of
  agent-written code, against D-030 (D-125), and a worktree's HOME is keyed by its path, so a reused task name would
  reuse a HOME an earlier task could have planted files in. For a worktree the owner makes, D-115's reason (it is the
  owner's own checkout of the same repository) holds.
- **Consequence:** a repo can have more than one workspace in two ways: a host worktree (D-115) and a task (#263).

### Commit hooks in the session: `commit_hook` (pre-commit) and `commit_msg_hook` (commit-msg), advice only (#251) {#D-133}

- **Decision (owner):** two repo-only policy keys, each one command line checked as `verify` is (D-056):
  `commit_hook`, run by git's `pre-commit` hook, and `commit_msg_hook`, run by `commit-msg` with the message file as
  `$1`. Both run with `bash -c` in the session's image and workspace, on the container and the macOS VM routes. The
  hook is emu's fixed script (`wsscript.CommitHookScript`), which picks the key by the name git runs it under, runs
  emu's own steps for that hook first (none yet; the import pre-check of #281 goes there) and then the owner's
  command, and on a failure says which key failed and that it is advice. emu delivers the scripts and each key's
  command outside the workspace and HOME where the session cannot write them (a read-only bind mount at `/emu-hooks`
  in a container, root-owned `/private/var/emu-hooks` in the guest) and selects them with `core.hooksPath` in
  `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n` (`driver.GitConfigEnv`, after a dev session's registry
  settings of D-118), never in the clone's `.git/config`. Both keys are refused in the global section. No `pre-push`
  key. No record of a passing run.
- **Reason:** a clone has no hooks and the host's cannot be reused (their shims `exec` absolute host paths and the
  scripts need the session image), so agents commit what the host's pre-commit would reject. The environment
  outranks every config file and the directory is not the agent's, so neither an edit to `.git/config` nor to the
  repo changes the hook. commit-msg is included because with #270's merge mode a session's messages enter
  history verbatim and git runs no hook on commits that arrive by merge. pre-push would never fire (a session never
  pushes); its counterpart is the in-session verify (#249). A record of a pass would be written where the agent could
  forge it.
- **Consequence:** advisory only: `git commit --no-verify` skips both and the agent can unset the variables; import's
  checks, `verify` and the owner's review stay the gate. While a key is set the repo's own `.git/hooks` do not run in
  the session. A repo whose policy `env` sets a `GIT_CONFIG_*` variable replaces emu's (as it replaces the registry
  settings). On the macOS VM route the guest's `/bin/bash` (3.2) runs the script.
- **Rejected:** pre-commit only (leaves merged messages unchecked); a pre-push key (never fires); writing
  `core.hooksPath` into the clone's `.git/config` (the agent can edit it); copying the host's `.git/hooks` (their
  shims point at host paths); a global key (a hook belongs to one repo's toolchain, as `verify` does).

### A task workspace has a slug of its own, drawn new for each task, and imports under it (#259, #263) {#D-134}

- **Decision (implementer):** a task workspace's slug is `<repo slug>.<task name>-<6 hex>`, the suffix drawn at random
  for each new task and checked unused (no record, no task and no ref under `refs/agent/<slug>/`). Everything keyed by
  a slug keys the task by it: its volumes or macOS VM store clone, its workspace lock, its records, `emu ls`, `rm` and
  `gc`, and its import refs `refs/agent/<task slug>/<branch>`. The name is a short lowercase slug (`repo.TaskName`)
  and the idempotency key: `$EMU_STATE/tasks/<repo slug>/<name>.json` maps it to the workspace, and removing the task
  deletes that record, which frees the name. Every `emu import` holds a lock on the repo's common git directory while
  it writes there. `emu quarantine` marks the repo and each task workspace under a per-repo tasks lock that opening a
  task also takes. Task cleanup removes a workspace only when the host holds its work, and keeps the reviewed-commit
  record while a commit it names is not landed. docs/design-host-tasks.md section 4.3.
- **Reason:** a slug derived from the repo and name alone would give a name reused after removal the same HOME volume
  name and ref namespace: a HOME left behind by a failed removal would be the new task's, and the new task's import
  would move refs an earlier review pinned (D-081). A fresh suffix makes both impossible, and keeping the slug's shape
  lets every existing slug-keyed path (locks, records, quarantine, gc's checks of unimported work) cover tasks without
  a second model. Each workspace's own lock lets two tasks import at once into one git directory, where each import
  fetches into a quarantine object directory, moves the objects in and writes refs; the git-directory lock makes them
  take turns, and covers a repo's linked worktrees too.
- **Consequence:** a task's refs and verify record survive its removal, like a repo's after `emu rm`; `emu rm --force
  <task slug>` discards one task workspace. A second import into the same git directory waits rather than refuses, so
  two tasks ending together both import.
- **Rejected:** `refs/agent/<repo slug>/task/<name>/*` (a git directory/file conflict with an agent branch named
  `task`, and one namespace for a reused name); a deterministic slug from the repo and name (above); a second store
  for task workspaces beside the workspace records (every slug-keyed check would need a second path).

### A task's start prompt gets the gitleaks scan that `send` text gets (#259, #264, #271) {#D-135}

- **Decision (implementer, from #260's review):** `emu task start` scans its prompt with the gitleaks text
  scan emu outbox runs on drafts (`importer.ScanText`: emu's own rule set, `gitleaks:allow` ignored, values redacted)
  and refuses the start on a finding or on a scan that fails, naming the rule and line, never the value. Without
  gitleaks it prints that the scan was skipped and starts, as emu outbox does. Nothing is opened or started before
  the scan passes. #271 applies the same scan to `send` text.
- **Reason:** rule R10 of docs/design-host-tasks.md: the prompt is read by an untrusted session exactly as `send` text
  is. A host agent that builds a brief from what it read (a log, an env file, an earlier result) can paste a
  credential into it, and once in the session it can leave through the session's egress or land in a commit. One
  rule for all text going in is simpler to state and to check than two. A scan costs one gitleaks run, well inside
  the start's two seconds.
- **Consequence:** the scan stops credential-shaped strings only; source code or other host data in a prompt is not
  stopped (R10, section 12). There is no override: the prompt is the caller's, and no task verb carries an override
  (R8).
- **Rejected:** no scan for the prompt (the two ways text reaches a session would follow different rules); refusing
  when gitleaks is not installed (emu outbox and the import report a skipped scan instead).

### The machine cap is a set of locked slot files, `machine_cap` defaults to 2, and a VM counts once (#259, #264) {#D-136}

- **Decision (implementer):** D-127's cap is a set of files under `$EMU_STATE/machine/slots/`, each held with an
  exclusive `flock` by the work it counts. A task start or a schedule tick takes one without waiting; the holder writes
  its workspace slug first, then what it is. The count is the slots held plus the macOS VM slots in use
  (`$EMU_STATE/vm/slots/`) whose session's slug is not one a held slot already names, so a task or tick on the VM
  route counts once. The limit is the global-only policy key `machine_cap`, 1 to 16, default 2. `emu task start`
  takes the slot and hands its open file to the runner as file descriptor 3; the runner locks it again, which
  succeeds only for that open file or a free slot, and holds it until it exits. A tick takes one after its
  quarantine, quiet and load checks, holds it through emu run and emu import, and skips when the cap is full. An
  interactive `emu run` is not refused by the cap; its VM slot counts against it.
- **Reason:** the kernel drops a lock when the last process holding its file exits, so a runner or tick that crashes
  never leaks a slot, and no count file or daemon needs repair; the VM slots (D-003, docs/design-vm-driver.md 4.5)
  work the same way. Handing the open file down closes the gap between start's check and the runner's start. The
  default of 2 suits a workstation that also runs CI runners (#264); the right number depends on the machine, so the
  owner sets it, once for the machine, so globally.
- **Consequence:** two starts racing for the last slot may both be refused (each sees the other's slot for a moment);
  neither passes a full cap. A VM that an interactive session boots after a task started can put the count over the
  cap until it ends; the next start or tick is refused. Lowering `machine_cap` stops nothing that runs.
- **Rejected:** counting running session containers by label (a Docker call per start, blind to a tick between its
  run and its import, and not atomic); a count file (needs repair after a crash); refusing an interactive `emu run` on
  a full cap (the cap guards unattended work, not a person at a terminal); a fixed constant.

### A task runs in a detached emu runner, and its caller chooses only the name, base and prompt (#259, #264) {#D-137}

- **Decision (implementer):** `emu task start NAME --prompt TEXT [--base BRANCH] [repo]` checks the task's options and
  the prompt (D-135), returns an existing task of that name as it stands, takes a slot of the cap (D-136), opens the
  task's workspace (`workspace.OpenTask`, D-134) and starts `emu --no-input task runner --slot-fd 3 NAME REPO PROMPT`
  detached (`sys.Detached`: its own session, stdin on `/dev/null`, output to `~/Library/Logs/emu-task-<task
  workspace>.log`), as emu run starts emu watch. The runner runs the session in-process with `emu.RunTask`, which
  takes the task's slug as the workspace and its base as `--branch`, and then `emu.ImportTask`, as a tick runs emu run
  and then emu import: a clean session and import leave the task `imported`, a refused import `refused` (paused until
  the owner's new `emu import --task NAME` succeeds), a session that fails `ended`. The task's options
  (`emu.TaskOptions`) are the repo's policy tool (claude, codex, gemini or omp; `shell` is refused) in its one-shot
  mode on the prompt (`-p`, or `codex exec`), never `--yolo`, the profile of the repo-only key `task_net` (default
  `llm`; the `net` key does not apply), the repo's caps and a tick's `--idle-timeout` default, and nothing else; a
  prompt starting with `-` is refused. The state lives in the task's record (`status`: state, detail, the runner's pid
  and start time), written under the repo's tasks lock; a running record whose runner is gone reads as ended.
  `emu task cancel` marks the task cancelled, sends the runner SIGTERM and waits up to 90 seconds; a runner stopped
  before its session began is settled by cancel.
- **Reason:** in-process, nothing a caller passes beyond the name, base and prompt reaches the session (rules R2 and
  R3), and emu run needs no flag naming a task workspace, which any caller could pair with `--net dev` or `--yolo`.
  Detached as the watcher is, the run outlives the caller's tool call, terminal and process group. Run then import is
  the tick's sequence, so the import is the same one with no override (R8) and a refusal pauses as a tick's does
  (D-044). The cancel mark is written before the signal, so a session that ends cleanly at that moment still imports
  nothing. `--yolo` stays off because policy cannot set it (D-039) and a task has no typed flags. `emu import --task`
  gives a refused or cancelled task a command to bring its work back.
- **Consequence:** a tool that stops for permission prompts does less in a task unless its own settings allow more
  (`home_seed` can copy them in). The prompt is visible in the process list, as every argument is. A runner killed
  with SIGKILL leaves its session to the watcher's deadline and floor, and the task reads as ended. The hidden runner
  can be run by hand, but only on an existing task of the repo, with the same options, holding a slot of its own.
- **Rejected:** starting `emu run` as a child, as a tick does (it would need a way to name the task workspace on emu
  run's command line); a daemon or a queue (D-044, D-127); keeping the prompt under `$EMU_STATE` (records hold no
  prompts, docs/design-host-tasks.md section 7).
- **Superseded in part:** a task runs in the tool's no-prompt mode unless the repo's `task_yolo` is false (D-139).

### Task actions are recorded; `send` text as its length and SHA-256 only (#259, #266) {#D-138}

- **Decision (owner):** the session record (D-104) gains task actions: `start` and `cancel` now, `send` and `land` when
  their verbs exist, each with time, repo, task, task workspace and the calling surface (`terminal`, or `control` for
  the host agent's control surface; the zero value is the terminal). A `land` adds the commit, the mode (`merge` or
  `apply`) and how the owner confirmed; a `start` the tool. A `send` records the text's byte length and SHA-256 and
  never the text. `emu log REPO` reads the repo's own workspace and its task workspaces (`<repo slug>.<name>-<hex>`) in
  one order, and names the task on every line of a task workspace.
- **Reason:** the record holds no prompts, as D-104 and docs/design-host-tasks.md section 7 say, yet it must let the
  owner reconstruct what an injected host agent did; the hash proves what was sent.
- **Consequence:** a short or guessable text can be recovered from its hash by guessing; the owner accepts that. The
  record API (`workspace.NoteTaskStart`, `NoteTaskCancel`, `NoteTaskSend`, `NoteTaskLand`) is the only writer, so
  the later verbs (#270, #271) and the control surface (#268) pass their values and cannot record more.
- **Rejected:** logging the text (a prompt in a record kept forever); recording nothing for send (no proof of what
  the agent sent); a separate task log (`emu log` would need to merge two files).

### D-039 reopened for tasks: the repo-only `task_yolo`, default true, runs a task in no-prompt mode (#259, #264) {#D-139}

- **Decision (owner):** a new repo-only policy key `task_yolo` (bool) decides whether a delegated task runs
  its tool in the no-prompt mode `--yolo` maps to (`tool.YoloFlag`): the task counterpart of a schedule's RUN_ARGS
  `--yolo`. It defaults to true, and the owner sets `task_yolo = false` per repo to opt out. It is refused in the
  global section, as `task_net` is. No caller can set or widen it: `emu task start` takes no flag, and
  `emu.TaskOptions` reads it from the repo's table only. `emu policy show` prints it with its source, and the task's
  start record (D-138) carries `yolo` as a session's start line does; `emu log` shows `--yolo` on that start. D-039
  stands for `emu run` and schedules.
- **Reason:** D-039 records the owner's choice without a reason; a typed flag means a person decides it for each run.
  A task has no person and no flags, and its tool runs once without a terminal, so with prompts on it stops at the
  first action that needs approval and does little until its deadline. The sandbox is the permission boundary, as it
  is for a schedule the owner gave `--yolo`, and the task already runs on `--net llm` unless the owner widened it.
  Defaulting to true makes a task useful as configured; the owner keeps a per-repo opt-out.
- **Consequence:** a task's agent runs commands and edits without asking, inside the session. A repo whose policy
  sets `allow_public_tracker` still gets no staged tracker text from a task, which stages none. D-137's "never
  `--yolo`" is replaced by this key.
- **Rejected:** a caller flag (rule R3: the caller narrows, only the owner widens); default false (tasks that stall on
  their first permission prompt); a global key (whether an agent may act unasked is a per-repo choice, as `task_net`
  is).

### `emu task status` and `result` return emu's record, the branches' states and the agent's note, marked untrusted (#259, #265) {#D-140}

- **Decision (implementer):** `emu task status NAME [--json]` and `emu task result NAME [--json]` read the task's
  record and the branches imported from its workspace (`importer.BranchStates`, `importer.TaskReport`: the objects
  `emu review --json` prints). The task's state is one of `running`, `waiting`, `ended`, `imported` and `refused`
  (`waiting` is valid in a record and shown, and nothing sets it until #271); a record with no state counts as running
  for a minute and as ended after it; a running record whose runner is gone reads as ended (D-137). The runner also
  records the tool's exit status (`status.exit`; absent until a session ran), and the owner's `emu import --task` keeps
  it. `result` adds the outbox's draft count and the handoff note (D-141). `allowed_actions` come from the recorded state
  alone: `cancel` while the task runs or waits, `emu import --task NAME REPO` once it ended or was refused, none when
  imported, and each branch's own. Everything the session wrote (`detail`, which can quote an import refusal, branch
  names, commit subjects, the note) is sanitized, the document carries `"untrusted": true` and so does each object holding
  session text, and in text mode that text is fenced when stdout is not a terminal.
- **Reason:** rules R4 and R5 of docs/design-host-tasks.md: a host agent reads these documents, and nothing the session
  wrote may decide what emu offers it or run. Reusing the review objects gives the host agent the flag lists and verify
  state in the shape it already parses, and the owner the same words in both places.
- **Consequence:** a reader that fails (Docker down, a repo that moved) is a `notes` entry and a `null` field, never a
  failed command, so the state and exit status are always returned. `result` runs gitleaks over the branches as
  `emu review` does, so it takes as long as a review.
- **Rejected:** a state field derived from the log or the note; a separate flag-list type for results; failing `result`
  when the outbox cannot be read.

### The handoff note is `~/emu-handoff.md`, read through a helper as the outbox is, at most 16 KiB (#259, #265) {#D-141}

- **Decision (implementer):** the agent writes one file, `~/emu-handoff.md`, directly in its HOME beside `emu-outbox/`
  (outside the workspace, never exported); `internal/guide` tells it to write it last, what to say and that it is only
  shown. emu reads it as it reads the outbox: a helper container with no network and the HOME volume read-only, which
  prints the first 16 KiB plus one byte of the regular file and nothing for a symlink or a missing file, or, on the
  macOS VM route, the entry of the store's `home.tar` as tar data (the last entry of the name decides, a link is no
  note). The host cuts at 16 KiB on a character boundary, replaces invalid UTF-8, sanitizes as other session text
  (controls dropped, invisible characters as `<U+XXXX>`) and says when it cut. `~/emu-handoff.md` is reserved in HOME
  (`home_seed`, macOS VM siblings). `emu run` at a terminal prints it after the end-of-session lines and before the
  import offer; with stdout piped it prints nothing, and `emu task result` carries it.
- **Reason:** a closing message is gone when the session closes, and the guide already tells the agent to say what it
  finished and which step needs the host. One fixed path outside the workspace keeps it out of commits and of the import
  report; reading it as the outbox is read gives it the same hardening (no network, read-only, no symlink, bounded) on
  each route, with no second mechanism. The one-byte overshoot lets the host see a note was cut without the helper
  speaking a protocol.
- **Consequence:** the note is the session's text and is only displayed (R1, R4, R5): no field of it reaches an action
  or a command. A note from an earlier session of the same workspace stays until the agent writes a new one; a task
  starts with an empty HOME, so only a task resumed by `send` (#271) or an `emu run` workspace can show an old one. A
  session ended without its VM export has its note in the clone: the read is refused with `try: emu import`, as the
  outbox's is.
- **Rejected:** capturing the tool's final message from its output (formats differ per tool and an interactive
  session has none); a note inside the workspace (it would be committed and imported); emu deleting the note at each
  session start (a write into the HOME on each route, for a case #271 can handle).

### `emu review --task` and task-addressed actions list review and import for a task's branches (#259, #265, #267) {#D-142}

- **Decision (implementer):** `emu review --task NAME [--branch B] [repo]` reviews the branches
  imported from the repo's task NAME (`refs/agent/<task workspace>/*`), as `emu import --task` imports them: the same
  reports, the reviewed-tip record and verify results of the task's workspace, and the commands it lists carry
  `--task NAME`. The branch states (`importer.BranchStates`, `BranchStateOf`, `emu ls --json`) list for a task's branch
  `review` (`emu review --task NAME --branch B REPO`) and, with no imported ref, `import` (`emu import --task NAME REPO`),
  and the workspace-level actions of a task workspace in `emu ls --json` carry `--task NAME`. A workspace that is neither
  the repo's nor a task's lists none. A task's branch lists `verify` (`emu verify --task NAME --branch B REPO`) by
  the repo's rule (#286).
- **Reason:** with the flag a task's branches have the same next step as the repo's own, which the host agent
  needs to review what `emu task result` returns. The
  actions stay the same two steps and never an override (R5, R8).
- **Consequence:** the reviewed record and verify results are per task workspace, so reviewing a branch of one task
  does not mark another's. `emu verify --task NAME --branch B` (#286) verifies a task's branch by hand, and its result is stored under the task's
  workspace, which `emu task result` and `emu review --task` read.
- **Rejected:** a separate `emu task review` verb (one more command for what `review` already does); addressing the
  task's refs by a ref name, which would let a name the session wrote choose what is reviewed.

### The import pre-check is a static helper bound to the emu binary, mounted read-only at session start (#281) {#D-143}

- **Decision (owner on the delivery; implementer on the rest):** `cmd/emu-precheck` runs emu import's own
  assessment (`internal/importer`: `readBranch` against a given base, hook and agent config paths with the repo's
  `accept_risky_paths`, `block_paths` and context paths, every commit of the range, the gitleaks scan, hidden or bidi
  characters, large files). `just build` builds it static (`CGO_ENABLED=0`) once per session platform,
  `bin/emu-precheck-linux-arm64`, `-linux-amd64` and `-darwin-arm64`, each with the SHA-256 of `bin/emu` as
  `-ldflags -X main.emu=...`, and `just install` copies them beside emu. At each session start emu picks the helper
  for the session's platform (the image's `docker image inspect` OS and architecture; `darwin-arm64` in the macOS VM
  guest), reads that hash from the helper's Go build information without running it, and delivers only a helper
  built for itself, with `policy.json` (`importer.PrecheckPolicy`: the host repo's HEAD now and the three path lists),
  read-only outside the workspace and HOME: a bind mount at `/emu-precheck` in a container, root-owned
  `/private/var/emu-precheck` in the guest, installed as the commit hooks are. `EMU_PRECHECK` names the helper. With no
  argument it reports every local branch (and a detached HEAD) against the host's HEAD at session start, as emu
  import's report reads, then the verdict; `--base REV` replaces that base; `--staged` checks the commit being made
  (the index written as an unreferenced commit on HEAD); `path PATH...` answers per path. Exit 1 means emu import
  would refuse. emu's pre-commit hook (D-133) runs `--staged` before the owner's `commit_hook`: status 1 refuses the
  commit, any other failure is reported and holds nothing up, and the owner's command runs either way. A missing or
  mismatched helper leaves the session without the pre-check, with a note naming `just install`.
- **Reason:** D-121: the image can lag the binary, so a helper baked into the image would check with older rules than
  the emu that imports. The assets digest that binds the key forwarder (D-085) does not cover `internal/importer`, so
  it would pass a stale helper; the hash of emu does. Build information can be read from a Linux helper on the macOS
  host, where it cannot run. The commit-time check gives the reason the import will give at the one moment leaving the
  change out is cheap: the import reads every commit, so a later revert does not clear a block.
- **Consequence:** advice only (D-130): `git commit --no-verify` skips the hook, and the agent can unset
  `EMU_PRECHECK` or ignore the output; emu import stays the gate. The base is the host's HEAD at session start: an
  owner who moves HEAD before importing can change the range, and a workspace that lacks that commit (the host moved
  on since the seed) gets an error asking for `--base`. Uncommitted changes are not read (the import checks them as
  the export's WIP commit). The check runs at commit time only in a session whose repo sets `commit_hook` (only then
  does emu install pre-commit); otherwise the agent runs it on demand. gitleaks runs where it is installed (the image
  has it; the guest may not), and a scan that fails in the session is shown without counting as a block, since it
  says nothing of the host's scan. `--staged` drops a flag on a path the branch, with the new commit, leaves as the
  host's HEAD has it, so an amend that takes a change back out passes. `go build ./cmd/emu` alone leaves sessions
  without the pre-check.
- **Rejected:** the helper in the image (D-121); embedding the helpers in emu with `go:embed` (emu's build would
  depend on generated files, and the binary would grow by about 15 MB); a host process the session calls through a
  socket (a new channel out of the sandbox for an advisory check); the assets digest as the binding; installing
  pre-commit in every session (`core.hooksPath` would turn off the repo's own `.git/hooks` in all of them).

### The pre-check answers per path and lists the repo's `accept_risky_paths` (#281) {#D-144}

- **Decision (owner):** the pre-check says what emu import does with a change to any path, with the
  import's reasons ("accepted by host policy" and the entry included), and lists the repo's `accept_risky_paths`
  entries after each report. The session's `policy.json` holds the host's HEAD, `accept_risky_paths`, `block_paths`
  and the context paths, and the agent can read it; nothing else of `policy.toml` reaches the session through it.
- **Reason:** per-path answers already reveal acceptance for any path the agent tries, so withholding the list only
  stops enumeration, and the list lets the agent plan legitimate edits; accepted paths are still shown in the import
  report and in the #270 confirmation. `block_paths` only add blocks, and the context paths are already copied into
  the session.
- **Consequence:** an injected agent learns which risky paths pass (an accepted `AGENTS.md`, for one) and can aim its
  change there; such a change is still listed as accepted for the owner's review and the landing confirmation (D-054,
  D-129).
- **Rejected:** reporting an accepted path only as "will be shown for review" without listing the policy: it hides nothing a per-path answer does not reveal.

### `emu-verify`: the agent runs the policy verify command in the session, advisory only (#249, #254) {#D-145}

- **Decision (owner on the in-session script and on "advisory only"; implementer on the delivery):** when
  the repo's policy sets `verify`, emu run stages `emu-verify` (`wsscript.VerifySessionScript`) executable in the
  session's context directory, beside the command in `verify-command` and, when set, the policy include paths
  (`verify-include`) and base (`verify-base`): read-only at `$EMU_CONTEXT`, a bind mount in a container and the
  root-owned `/private/var/emu-context` in the macOS guest, which keeps a staged file's execute bit. The script takes
  no arguments and reads the command from the file beside itself; nothing in the environment, an argument or the repo
  names it, and it starts with `bash -p`, so `BASH_ENV` and exported functions do not run in it. It fetches `HEAD` of
  the repo it is run in into a new repository beside that repo (`.emu-verify-repo` in the work volume, not the 1 GiB
  `/tmp`, at the repo's depth so relative sibling paths resolve the same), checks it out under the branch's name, adds
  the base as `refs/remotes/origin/<base>` and copies the include paths from the working copy, as the import's
  `VerifyScript` does from the host. It runs the command there with `bash -c`, an empty scratch HOME and
  `EMU_VERIFY=1`, inside the session and its caps, and removes both directories after. A symlink lock naming the
  holder's pid allows one run at a time (a dead holder's lock is taken over). Its status is the command's; 125 means
  it could not start the command, 2 a usage error. Before and after the command it says it is advisory and that the
  session's network (the proxy, the registry proxy, the key forwarder) stays reachable while emu import runs verify
  with none.
- **Reason:** the agent that caused a failure is the one that can fix it, and verify runs after the session ends. The
  host cannot run a container for the session on request: the MCP gateway is a sidecar that exists only when the repo
  enables an MCP server and cannot start containers, and a second container would run outside the session's caps on
  the agent's demand. Staged by emu rather than baked into the image because the image can lag the binary (D-121), as
  the pre-check (D-143) is; the context directory is already read-only on both routes and always staged. A clean
  clone of `HEAD` catches a file the agent forgot to commit; the empty HOME keeps the agent's caches and settings out.
- **Consequence:** advice only (D-130, D-133, D-143): the agent can ignore it, run its own command, or shadow tools on
  `PATH`, and a pass here can depend on the network or on the session's copies of the include paths; emu import's
  network-less run is the gate and nothing here lowers a flag. The run competes with the agent for the session's CPU,
  memory and disk, has no timeout of its own beyond the session's, and its clone and HOME take room on the work
  volume while it runs. A repo without `verify` gets no script.
- **Rejected:** a host-run container on the agent's request through the gateway (above); the script in the image
  (D-121); reading the command from an environment variable or a repo file (the agent could choose its own check);
  the scratch under `/tmp` (a 1 GiB tmpfs) or in HOME (exported with the agent's files on the macOS route).

### The task control surface is `emu host serve` behind one owner-only socket, with the thin MCP front `emu-taskctl` (#259, #261, #268) {#D-146}

- **Decision (owner on the shape; implementer on details):** a host agent reaches emu's task
  verbs as typed MCP tools served by a process outside the host tool's sandbox. `emu host serve [repo]`, started by the
  owner or by `emu host run`, binds to the repo when it starts and listens on `$EMU_STATE/host/<repo slug>.sock`
  (mode 600 in a mode 700 directory; one server per repo, held by a lock beside the socket; a socket left by a dead
  server is replaced). The host tool starts `emu-taskctl SOCKET`, a separate binary built from the standard library
  alone, which copies bytes between its stdio and the socket. The tools are `task_start`, `task_status`,
  `task_result`, `task_send`, `task_cancel`, `task_review` and `task_land_request`;
  each argument is a string the tool names, and an unknown argument, a non-string value or a missing required one
  refuses the call. A task name finds only the bound repo's tasks. Results are JSON objects; one holding session text,
  and every refusal, carries `"untrusted": true`. `task_review` with a branch returns the text `emu review --task
  --branch` prints, at most 256 KiB, and does not record the branch as reviewed. `task_land_request` checks the branch
  is imported from the task and not landed, records the request with its tip, prints it on the server's output and
  returns `emu land --task NAME --branch B REPO` for the owner; it lands nothing. Every call, refused ones and unknown
  tools too, is a `call` line of the session record (`workspace.NoteControlCall`, surface `control`), beside the
  action lines the verbs write themselves.
- **Reason:** an MCP server a confined tool starts is confined too and cannot reach Docker or emu's state, while
  one allowed socket reaches a process outside that can (design section 12.2); allowing Docker
  into the sandbox would undo confinement. One shape serves a confined and an unconfined tool. Binding at start and
  typed, closed argument lists keep session text from choosing a repo, a profile or a flag (rules R2, R3). A front
  that decides nothing has nothing to attack, and as its own stdlib-only binary it carries none of emu's code into
  the sandbox and cannot be confused with the MCP gateway `emu-mcpgw` (#110). A call line for every call, separate
  from the action lines, keeps the record complete for reads and refusals without changing what #266's action lines
  mean (R9).
- **Consequence:** anything that can open the socket is a caller, so the server's checks are the boundary, and the
  socket's directory must stay outside every path a sandbox profile lets the agent write (#269). A started task gets
  two record lines (the call and `start via control`). The reviewed-tip record stays a person's step at a terminal,
  so a branch the host agent reviewed is still `imported`. MCP is spoken by hand (newline-delimited JSON-RPC:
  `initialize`, `tools/list`, `tools/call`, `ping`), with no new dependency. A message over 1 MiB ends the
  connection.
- **Rejected:** an MCP server inside the host tool's process tree doing the work itself (confined, it cannot reach
  Docker; unconfined, it is not a boundary); the front as a mode of the emu binary (it would carry all of emu's code
  and state handling into the sandbox); a socket per task or a repo argument per call (the binding would move to text
  the agent passes); recording reads only as action lines (one call would read as two actions, or a refused call not
  at all); landing from the surface after the host tool's approval dialog (rule R6, design section 2.3).

### Confinement of the host agent is required (#259, #261, #268, #269) {#D-147}

- **Decision (owner):** confinement is required for the epic's later tasks, not optional hardening. The
  control surface has the socket shape (D-146); `emu host setup` (#269) always
  launches each supported tool (claude, codex, omp) under Anthropic's sandbox-runtime (`srt`) with a profile like
  those proven in `spike/261-confinement/`, and `emu host check` fails on a tool running unconfined. The documents
  state that goal 1 of design section 1.1 is not met wherever a tool runs without the profile.
- **Reason:** without confinement an injected host agent with a shell, an edit or a write tool walks around every
  gate (design section 1.2), and the epic raises the chance of injection because the host agent reads
  session-written text as part of its job. The spike ran all three tools confined on the owner's Mac without
  changing their configurations (design sections 12.1 and 12.4).
- **Consequence:** srt is a host dependency (a global npm package); each tool needs its own allowlist and its
  upkeep as the tools change; codex needs srt's weaker network isolation and claude a readable login keychain; the
  provider and server-side web tools stay open (design section 12.3). #269 and the live check (#273) run each tool
  under srt. Starting a tool without the wrapper is not something emu can prevent; `emu host check` reports it.
- **Rejected:** confinement as optional hardening, which leaves goal 1 unmet in the documented setup and only `emu
  land`'s confirmation between an injected agent and the host tree, for work that goes through it; codex's own
  sandbox, which confines only the commands its model runs, not codex, its MCP servers or its hooks (design section
  12.1).

### `verify_report`: a parsed comparison with the base may remove a verify flag, nothing else may (#253, #254) {#D-148}

- **Decision (owner on the only flag removal in #254; implementer on the design):** a
  repo-only policy key `verify_report = "FORMAT:PATH"` (needs `verify`; `junit` is the one format, and a format is one
  entry in `reportParsers`) names the test report the verify command writes, PATH relative to the checkout and inside
  it. With it set, the import's run and the base's run (D-056, #280) each take the report out of the container, and
  `emu import`, `emu review` and `emu verify` compare the two. The summary lists failures that are new, fixed and
  unchanged, and the base's failing tests that disappeared (absent from the branch's report or skipped there). A
  branch is not flagged only when the comparison was made, found no new failure and no disappeared failing test; then
  a failing exit status no longer flags it. A branch that exited 0 is flagged when the comparison finds either (a
  failing test deleted does not read as a pass). A comparison is made only when the run finished and both reports are
  usable: not missing, over 4 MiB, over 20000 tests, malformed, or listing no tests, and, for a failing exit status,
  listing at least one failing test (an exit the report does not explain is a failure it does not show). Otherwise
  both exit statuses are shown and a failing branch stays flagged. A run that timed out or could not start is flagged
  whatever its report says. The base's report is cached with its result under `$EMU_STATE/verify/base/` (the run key
  includes `verify_report`, so changing it runs the base again), and the stored results hold the parsed tests, not the
  file.
- **Delivery:** the report leaves the container on the status channel (D-056's `VerifyScript`), not in the output: when
  a report is named the script runs the command as a child (not with `exec`) with the channel closed, and after it
  exits writes a marker line and at most 4 MiB + 1 byte of the file, if it is a regular file and not a symlink. The
  host keeps at most that many bytes of the channel. Nothing the command prints can stand in for a file it did not
  write, and the status line that decides "could not start" is written before the command starts. The
  exit status is the command's.
- **Reason:** in #253, 46 environmental failures flagged every branch of a repo and hid the regressions among
  them; the base result (#280) shows that the base fails too but not which failures are new. Test names make the
  comparison exact, and counting a missing or skipped failing test as "disappeared" keeps deletion from reading as a
  fix. Only the owner's configured format is parsed, by a bounded streaming XML reader (no entity or DTD expansion);
  the names are the session's text, so they are sanitized to one line, shown in a fenced `VERIFY REPORT` block marked
  untrusted, and carried as `untrusted` in `--json` (`verify.baseline`, with `verify.state` still the command's own
  result).
- **Why removal is safe, and its limits:** the exit status was always command-controlled: a branch that edits the
  test script can exit 0 or delete the failing tests, and D-056 already says a pass is only as good as the scripts the
  branch can change. The base's report comes from a run on the base commit, which the branch does not control, so
  the comparison adds the base's failures as a reference the branch cannot move; it removes no flag the branch could
  not already have cleared by exiting 0. It remains a flag the owner reads, never an approval (D-130), and the import
  still lists changes to the scripts for review. Limits: the branch's report is the command's own file, so a branch
  can write a report that lists only the base's failures and reads as unchanged (a report that drops one of them is
  "disappeared"); a test renamed reads as one new failure and one disappeared test, which flags (the safe error); a
  test the base skipped or never ran and the branch fails reads as new; a runner killed after writing a partial report
  is flagged only when a failing test of the base is missing from it; a test's identity is its class and name, so equal
  names merge to the worst status; and a command that opens the script's status descriptor through `/proc` can add
  report bytes but not the start line. The in-session `emu-verify` (D-145) does not compare: it stays advice.
- **Consequence:** `emu verify` exits 0 for a failing run that is not flagged; the policy file gains a repo-only key
  (`emu policy show` lists it with its source); the verify record and base cache gain a `report` field.
- **Rejected:** a baseline mode with no parser, treating "same exit status as the base" as no new failures (a new
  failure behind an old one would pass); reading the report from the output (the command could print a report);
  `docker cp` after the run (the container is `--rm`, and a path read after exit cannot be bounded the same way);
  comparing only failing names (a deleted failing test would read as fixed); unflagging on a failing exit with an
  unusable report; a host directory mounted for the report (a path the command controls on the host).

### `emu land` is confirmed in emu-confirm, a signed Swift window gated by LocalAuthentication, and that confirmation is the review (#259, #270) {#D-149}

- **Decision (owner, on the form; the rest by #270):** `emu land --branch NAME [--task NAME] [--apply]
  [repo]` (docs/design-host-tasks.md section 5.6) runs `emu-confirm`, a small Swift executable in the `vm/` package
  that `just build` signs ad hoc and `just install` copies beside emu. emu finds it only beside its own binary; no
  flag, terminal answer, `--no-input`, setting or environment variable selects another confirmer or skips it, and a
  missing or failing helper refuses the landing. emu passes a JSON document (`emu-land-confirm/2`, D-157) on stdin: the repo,
  the branch it lands into, HEAD, the commit, the resulting tree, the mode, the task, whether `emu review --branch`
  showed this commit at a terminal, and, marked untrusted, the session's text: branch name, full commit
  (`git show -s --format=fuller`), the commits it brings, the diff stat of the landing, and every list of the import
  report (hooks and agent config, accepted by host policy, review before building, hidden characters, large files,
  the secret scan, the verify state with `not_run` as its own state). The helper refuses a document that lacks any of
  those lists, or whose object names, mode or task name it cannot check; it writes its window's wording and the
  authentication prompt's reason itself from the checked values, and shows everything else escaped (C0 controls
  dropped, bidi, zero-width and other invisible characters as `<U+XXXX>`, as emu's sanitizer does) under a heading
  that marks it untrusted. Confirm calls LocalAuthentication: Touch ID (`touch_id`), or the device-owner prompt that
  offers the login password when Touch ID is unavailable or the owner chooses the password (`password`); the record's
  `confirmed` field takes those values (`workspace.ConfirmedTouchID`, `ConfirmedPassword`). emu then checks that the
  answer names the commit it asked about. The confirmation is the review a landing needs: a tip that `emu review
  --branch` never showed may land once confirmed, and the window says whether the diff was shown at a terminal.
  `allowed_actions` lists `land` (with `--task NAME` for a task's branch) for an imported or reviewed branch unless its
  verify result flags the tip. A branch counts as landed when the checked-out branch holds its tip as an ancestor or
  when merging the tip would change nothing (`git merge-tree`), so an `--apply` the owner committed is not offered
  again. A verify result carrying a test report (`verify_report`, D-148) is not reused for another commit with the
  same tree (D-130), since its flag comes from comparing with its own commit's base.
- **Reason:** synthetic input from an agent with Accessibility permission cannot pass the system's authentication
  prompt, and the agent does not know the password; a plain dialog can be clicked through System Events, and a second
  terminal step is passed by an agent in a pseudo-terminal (owner, #270). The reviewed record is written by `emu review
  --branch` at a terminal, which is the same terminal check, so requiring it would add a step for the owner without
  adding a gate an agent cannot pass, and the control surface (#268) cannot write it at all. The branch is a flag, not
  an operand, so a branch name a session chose is never read as an option.
- **Consequence:** the window shows the diff stat, not the diff; an owner who wants the diff runs `emu review --branch`
  first, and the window says when that did not happen. What is proven without a person: the land path has no branch
  that skips the confirmer (unit tests with a fake, and one in a pseudo-terminal with no helper installed). That Touch
  ID and the password prompt behave as described, and that the window opens from an emu started by a host agent, is
  the manual live check (#273). An unconfined host agent can replace the helper beside emu or
  run `git merge` itself (D-123).
- **Rejected:** a second step at a terminal emu did not start (an agent can open a pseudo-terminal); a plain AppKit or
  AppleScript dialog (clickable by another process); the host tool's approval dialog (shows the agent's arguments,
  not a diff); requiring the reviewed record before landing (a terminal check, see Reason); a positional BRANCH (a
  session's branch name could be read as a flag).

### A landing is journaled, holds the import lock, and is undone by `emu land --abort` or a rerun (#259, #270) {#D-150}

- **Decision:** before it changes anything `emu land` writes a journal (`$EMU_STATE/land/<hash of the work tree's
  real path>.json`, 0600): the repo, the branch landed into and its commit before, the commit, the tree the landing
  leaves, the mode, every path the landing changes, how it was confirmed and the step (`started`, `landed`). The merge
  result is worked out first with `git merge-tree --write-tree`, so a conflict refuses with nothing changed. Merge mode
  runs `git merge --no-edit --no-verify` with hooks and fsmonitor off and checks the result's tree; apply mode runs
  `git read-tree -m -u HEAD <tree>`, leaving HEAD alone with the result staged. The landing is recorded with
  `workspace.NoteTaskLand`, then the journal is removed. `emu land --abort` puts the branch back (only from the
  landing's own merge or fast-forward), forgets a merge in progress, resets the index, writes every landed path back
  from the old commit and removes the ones it added, never following a link; it refuses when the branch has moved on
  since. A rerun records a landing that had completed and undoes one that had not before it lands again behind a new
  confirmation. The landing takes the git directory's import lock (D-134's per-git-directory lock), without waiting:
  while an import or another landing holds it, `emu land` refuses. The lock is held while the landing is worked out
  and while it is done, not while the window waits for the owner, so everything the window showed is checked again
  under the lock: the imported tip, HEAD's branch and commit, the clean tree, the quarantine.
- **Reason:** a kill partway through a merge or a checkout leaves a tree that is neither the old commit nor the new
  one; the journal names exactly what to restore. A refusal rather than a wait keeps a landing from starting on refs
  an import is about to move.
- **Consequence:** a landing needs a clean tree (no staged or unstaged change, no operation in progress) and refuses
  when the work tree already holds a file at a path it adds; an abort rewrites only the paths the landing changes,
  so an edit the owner made to one of them after a kill is lost.
- **Rejected:** `git reset --hard` on abort (it would discard unrelated edits); waiting for the lock (a landing
  confirmed against refs an import then moves).
- **Amended (#362):** a journal does not block every later landing once the branch has moved on: each stale shape
  has a command that clears it. A rerun also records a landing that is in
  the branch with commits built on top of it (a merge whose commit is reachable from the branch; an apply whose
  journal reached `landed`, once the branch has gained commits). `--abort` still refuses
  there, because putting the landing back would throw the later commits away, and names the rerun. Where the branch
  is neither where the landing began nor where it ended (a commit before the merge ran, a reset to before it,
  another branch checked out), nothing can be put back: a rerun refuses and names `--abort`, which drops the
  journal after printing what it drops, changing no ref, index or file; a landing that had completed there goes
  unrecorded. An empty or unreadable journal is removed by either, and the landing goes ahead. The file is read back
  from disk, and anything running as the owner can write it, so a ref that is not a branch, an id that is not 40 or
  64 hex digits or a path that leaves the work tree makes it unreadable: a forged `head` of `-d` would delete
  the branch through `git update-ref`, and a path of `../x` would remove a file outside the repo. `config.WriteAtomic`
  syncs the file before it renames it, so a power loss does not leave an empty journal. A plain rerun never drops
  a journal whose landing may have completed; only `--abort` does.
- **Amended (#423, owner):** `config.WriteAtomic` also fsyncs the parent directory after the rename, on every
  call, so a power loss cannot drop the rename either (the sending mark of D-176 included). Measured with `go test
  -bench`, 300 writes of one byte on the development Mac: 4.8-4.9 ms per call before, 8.8-10.0 ms with the directory
  fsync, so about +4 to 5 ms per call (up to about 45 ms more on a VM start of about 9 writes, 0-10 ms on a container
  start). A directory fsync that fails returns its error although the file is already in place: the write landed but
  is not known durable. A filesystem with no directory fsync (EINVAL, ENOTSUP/EOPNOTSUPP, ENOSYS: some FUSE and
  network mounts) counts as success; EIO and every other errno are returned. Rejected: syncing the directory only
  for the records whose loss is not self-healing (a second write path and a list of which records qualify) and never
  (the rename of the sending mark can be lost).

### `emu task send` resumes the tool's conversation by id; a question leaves the task waiting, holding nothing (#259, #262, #271) {#D-151}

- **Decision (implementer; design sections 5.4 and 13):** `emu task send NAME --text TEXT [repo]`
  (and the control surface's `task_send`) delivers text by resuming the tool's conversation in a new session on the
  task's own workspace, started by a new runner (`emu task runner --resume`), for claude, codex and omp, with the flags
  the #262 spike ran: claude `-p --resume ID TEXT --output-format json`, codex `exec resume ID --json TEXT`, omp `-p --mode
  json -r ID TEXT`. The id comes from the first run's structured output, so a task's first session runs claude
  with `--output-format json`, codex with `exec --json` and omp with `--mode json` (gemini keeps its plain `-p`): the
  runner reads the output through `tool.IDCapture`, which relays everything to the log and keeps the first id of a
  lowercase-UUID shape from the tool's own event (claude's `session_id`, codex's `thread.started` `thread_id`, omp's
  `session` line `id`). The id and the tool are stored in the task's record, beside, not inside, the status; a later
  session's id replaces it. The id is the tool's text: it is checked for its shape when read and again before it is put
  on a command line, and it never is a command, a path or a flag. gemini (resume flags known from its help only, never
  run) and shell (no conversation) are refused with an error and a `try:` line; so is a task whose session printed no id.
  A send is accepted for a `waiting` task (an answer) and an `imported` one (a follow-up on reviewed work); a `running` task has nothing to resume, an `ended` one (cancelled, failed, past the
  waiting cap) or a `refused` one (paused until the owner's import) is refused with the command that applies.
  Sent text is held to the start prompt's rules (at most 64 KiB, UTF-8, no NUL, not a flag) and its gitleaks scan
  (D-135, rule R10): a finding or a failed scan refuses it, and the docs say the scan stops secrets, not source or other
  host data (what the sender may read decides that). The record keeps its byte length and SHA-256 (D-138). A send takes
  a slot of the machine cap, refused when full (D-127), hands it to the new runner, and returns at once, as `start`
  does; the resumed session has the first run's options (policy caps, `--net llm` unless `task_net`, `task_yolo`), the
  tool the first session ran rather than the policy's current one, and the detached runner's stdin, `/dev/null`, so
  codex's `exec` does not wait for end of file.
- **Waiting:** a session that ends its turn to ask exits 0 after writing `~/emu-handoff.md` with a section headed
  `## Questions` (`internal/guide` says so; `ghctx.HasQuestions` reads a level 1 to 3 heading of that name with a line
  under it). emu records `waiting` when the session exited 0, that note is the session's own (D-152), and the
  task's conversation can be resumed; a task that could not be answered is imported and the log says why.
  A waiting task is not imported: the work waits with it, and the owner's `emu import --task` or the answer ends that.
  The questions are session text: `emu task result` shows the note fenced and marked, `allowed_actions` list `cancel`
  and `send` from the recorded state alone, and the one bit the note gives emu (waiting or not) chooses no command,
  argument or action (R5).
- **The cap:** with resume no session waits, so no container, key forwarder or machine slot is held while a task is
  `waiting` (#262 measured that a held session keeps its key for the whole deadline; here the session has already
  exited). What the note can do is hold a task for an answer that never comes, so the host bounds it: a `waiting` task
  reads as `ended` once it has waited longer than `workspace.WaitingCap` (1 hour, a constant, well under a session's 8 h
  default deadline), with its workspace kept and `emu import --task` offered, and a send past the cap is refused. The cap
  is a reading of the record's time (`TaskStatus.CurrentAt`), enforced by every reader and by send, so no process has to
  stay alive to end the wait. `emu task cancel` ends a waiting task at once.
- **Reason:** one mechanism for the three tools that ran, with no channel into a running session, no per-tool
  protocol, and nothing held between turns (design 13.3); the id is the only thing the runner must learn, and the
  tools print it in structured output without any change to what they do. Reading `waiting` from the session's exit
  and note keeps the state to data emu holds and the one bit it needs, which a lying note can only turn into a delay the
  cap ends.
- **Consequence:** a task's log holds the tool's JSON output, not text; a first session killed before claude's result
  line has no id, so the task cannot be sent text; a resume re-reads the conversation's history, which costs tokens
  (design 13.1); a follow-up on an `imported` task imports again when it ends, moving the branch tip (the branch state
  drops back to imported, design 4.5); a send is a new runner, so it is an action line `send` in the session record
  and a changed record, not a message into a live process. The live per-tool check of the three resume forms belongs to
  #273.
- **Rejected:** streamed input into a running session (a different protocol per tool, each keeps a session, its key and
  its idle timeout in play for the whole wait; design 13.3); `--continue`, `--last`, `-c` (right only while a HOME holds
  one conversation); choosing the id for the tool (not every tool takes one, and the capture works for all three); a policy key for the
  cap (nothing asks for one yet); keeping the waiting runner alive to enforce the cap (a process and a slot held for
  nothing); importing at the moment a task starts to wait (partial work, and a refused import would pause a task that
  is only asking).

### A resumed session's handoff note is told from the earlier one by its digest, not by deleting the note (#259, #265, #271) {#D-152}

- **Decision (implementer):** at each resume, `send` reads the
  handoff note in HOME (as `result` does) and stores its SHA-256 in the task's record (`stale_note`) when it moves the
  task to running. A note that still has that digest when the resumed session ends is the earlier session's: it does
  not hold the task waiting, and `emu task result` does not show it (it says, in `notes`, that the earlier session's
  note is withheld). A note with another digest is the resumed session's own. A send that cannot read the note refuses,
  sending nothing.
- **Reason:** clearing writes into HOME, on the
  container route through a read-write helper on the volume and on the macOS VM route a rewrite of `home.tar`, and a
  failure half way leaves a state to reason about; the digest needs only the read emu already has, on both routes,
  and one field in emu's own record. The guide tells the agent to write the note last and to replace the old one.
- **Consequence:** a resumed session that rewrites the note byte for byte as it was reads as not having written one
  (a repeated question is then not waited on, and the task imports as if it had none). The old note stays in HOME for the agent to read.
- **Rejected:** deleting or renaming the note at each resume (a write per route, and a window in which a session
  can start without it); a timestamp or a counter in the note (session text); treating every note of a resumed task as
  stale until the session says otherwise (the session cannot be trusted to say it).

### The host tool's lock-down profile is generated, launched under srt and checked (#259, #269) {#D-153}

- **Decision (owner, on D-147; details implementer):** `emu host setup claude|codex|omp
  [repo]` writes, for each tool, its configuration (no shell, edit, write or web tool; emu's control surface,
  `emu-taskctl` on the repo's socket, as its only MCP server; `--web`, `--mcp-config FILE` and `--domain HOST` are the
  owner's way to list more) and the srt settings that confine the tool itself (`internal/hostprofile`). The files go
  to `$EMU_STATE/host/profile/<slug>/<tool>/`, read-only to the sandbox; what the tool must write goes to
  `$EMU_TMP/host/<slug>/<tool>/`, so the sandbox never writes under `$EMU_STATE`. emu edits none of the tool's own
  configuration: claude takes arguments (`--setting-sources "" --strict-mcp-config --mcp-config --settings --tools`)
  and keeps the owner's login; codex (`CODEX_HOME`) and omp (`PI_CODING_AGENT_DIR`) get a home of their own and a
  login of their own. `emu host run TOOL [repo] [-- ARGS]` writes the profile again (the untracked list is made at
  launch), serves the control surface in its own process outside the sandbox unless one already serves the repo,
  and starts the tool under srt with only the environment the profile names. `emu host check [repo]` fails on a
  profile file that differs from what setup writes now (named for what it gives back: shell, write or web tool,
  another MCP server, hooks, a wider srt allowance), on a tool running in the repo outside srt or under other
  settings, and on srt or the tool missing; it warns about a codex config whose MCP servers or hooks run outside
  codex's own sandbox with `network_access` on; and for each tool it lists what the profile cannot restrict. srt
  (`npm install -g @anthropic-ai/sandbox-runtime`) is a host dependency, owner-approved.
- **Reason:** D-147 made confinement required, and a profile that is only advice, or that the tool can rewrite,
  confines nothing. The allowances were proven per tool in the #261 spike; runs with the profile found more: codex keeps
  `apply_patch` and has no file tool without its shell tool, omp needs its native addon readable, and claude's own
  settings and histories are readable unless denied. A launcher that rewrites the profile
  keeps the untracked-file denials current, so check's drift report is about files someone changed, and the
  environment filter keeps the owner's secrets out of the tool. A home of its own for codex and omp avoids copying a
  rotating login and keeps the owner's global MCP servers and hooks out of the profile.
- **Consequence:** codex and omp need a login of their own once; claude's login keychain stays readable, codex runs
  with srt's weaker network isolation and `danger-full-access` (srt is its only boundary) and its `apply_patch`
  tool is there with srt denying its writes; the provider and server-side web search stay open (design sections 6.2
  and 12.3). A tool started without `emu host run` is only reported, and only while it runs. The profiles need
  upkeep as the tools change. The design records the per-tool live runs (6.2). omp reads MCP servers and settings
  from the repo itself (`.mcp.json`, `.codex/config.toml`, `.omp/config.yml` and more), so its profile's settings
  also reach it as a `--config` overlay that outranks the repo's, with project MCP sources off and only the profile's
  servers allowed, and check warns while the repo has such a source (#341; not a failure, since the owner cannot clear it without
  deleting tracked files).
- **Rejected:** editing the owner's tool configuration in place (no flag does it; setup prints what it wrote and
  says that it changed nothing else); copying the owner's codex or omp login into the profile (two copies of a
  rotating credential sign each other out); a launcher script generated beside the settings (the launcher is a
  command, so its checks are code and testable); codex's own sandbox as the confinement (design section 12.1);
  inheriting the parent's environment (secrets in it would reach the tool and the servers it starts).

### A task picks its tool and model only from a list the owner writes (#259, #282) {#D-154}

- **Decision:** the repo-only policy key `task_tools` is a table from a tool name to the models a task may run on it
  (`claude = ["opus", "sonnet"]`, `omp = []` for the tool's default model only). `emu task start --tool T --model M`
  and the control surface's `task_start` (`tool`, `model`) take a tool and a model that the list names; either alone
  is allowed (the tool defaulting to the policy tool, the model to the tool's own), and anything else, or any choice
  in a repo with no list, is refused with `error:`/`try:` lines before a task, a runner or a slot exists. Without a
  choice a task runs the policy tool on its default model, list or not. The key is refused in the global section,
  and a value that is not a table of lists of identifiers is a policy error, not an empty list. The model reaches
  the tool as the argument after its own flag (claude, codex and omp: `--model M`, as the installed CLIs' help
  lists, on a first run and on a resume), never through a shell string, and a model is a short identifier (at most
  64 letters, digits and `. _ - / :`, starting with a letter or digit, so no tool reads it as a flag); gemini takes
  no model because its flag was never checked against an installed tool. The choice travels to the detached runner
  as `--tool` and `--model` on its command line and is checked there again against the policy file as it stands; the
  task's record keeps the model so a `send` resumes on it, while it is still listed. The start's record line carries
  the `model` (a `SessionEvent` field and a `NoteTaskStart` parameter).
- **Reason:** a host agent that matches work to a model (a design task to a stronger one, a rote one to a cheaper
  one) needs a way to say so, and a tool or model name is text a caller chooses, so it must be bounded by what the
  owner wrote, as a profile or the no-prompt mode is (D-137, D-139). The owner's list is the only widening, and
  nothing a session writes reaches the policy file.
- **Consequence:** an owner who wants model choice writes the list once per repo; a model dropped from the list
  stops later sends to tasks that started on it. A tool's alias such as `opus` is whatever that tool resolves it to
  at run time; emu does not check that a model exists.
- **Rejected:** a global list (which repo may use which model is the repo owner's call); free model text with a
  denylist (a flag-shaped or quoted name is only safe as an identifier); a model on the policy `tool` key (one value
  could not serve a task that names another tool); reading the choice from the task's record in the runner (a
  runner restarted after a crash could not tell a caller's choice from the tool the first session recorded).

### A policy `env` table cannot set `GIT_CONFIG_*` names (#254, #287) {#D-155}

- **Decision:** a policy `env` table, per repo, refuses any name equal to `GIT_CONFIG` or starting `GIT_CONFIG_`
  (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_GLOBAL`,
  `GIT_CONFIG_SYSTEM`, `GIT_CONFIG_NOSYSTEM`) with an error naming the key, as other invalid policy values are.
  A global `[env]` table is already refused whole. `emu policy show` runs the same parser, so it reports it too.
- **Reason:** emu points git at its read-only hooks and the registry filter through `GIT_CONFIG_COUNT` and its
  numbered pairs, which git applies after every config file (#251). A policy that set the same
  names would replace emu's settings, and the commit hooks would silently not run. `GIT_CONFIG_PARAMETERS` is git's older
  channel for the same settings, and `_GLOBAL`/`_SYSTEM`/`_NOSYSTEM` redirect which config files git reads, so the
  whole prefix is one family rather than a list to keep in step.
- **Consequence:** an owner who wants a git setting in sessions puts it in the repo's own config or an emu feature;
  other `GIT_*` names (`GIT_AUTHOR_NAME`) still pass.
- **Rejected:** letting policy values win (silently disables the hooks); merging policy pairs after emu's (the
  count would have to be rewritten and the owner's index numbers would clash); refusing only `COUNT`/`KEY_n`/`VALUE_n`
  (leaves `PARAMETERS`, which git also honors).

### `emu rm` of a repo removes its task workspaces and their quarantine marks (#259, #288) {#D-156}

- **Decision (owner):** `emu rm REPO` (and `--force`) removes the repo's task workspaces with its own, and
  every quarantine mark with them, as one removal. It refuses, before removing anything, while any task is running or
  in use (`try: emu task cancel NAME REPO`) or holds work `emu import` has not brought back or that cannot be
  measured (`try: emu import --task NAME REPO`). `--force` does not override a task's refusal; `emu rm --force
  WORKSPACE` of the task's own workspace discards it.
- **Reason:** D-065 and D-131: unimported work is the only copy, and a repo-level `--force` was written for the repo's
  own workspace, not for work a delegated task made. Leaving task workspaces behind would keep marks and clones for a repo
  the owner had discarded.
- **Consequence:** the quarantine report says `emu rm --force REPO` discards the tasks too; a repo with only task
  workspaces can be removed by path.

### One confirmation covers an ordered series of landings, each landed with every single-landing check (#259, #283) {#D-157}

- **Decision (implementer):** `emu land` takes `--branch` more than once; the tips land in the order given
  behind one confirmation. A `--task NAME` names the task of the `--branch` after it (`emu land --task a --branch a
  --task b --branch b`); with a single `--branch` it may also come after it. The same branch given twice,
  a `--task` with no `--branch` after it in a series, and `--apply` with more than one `--branch` are usage errors:
  what an apply stages is the owner's to commit before the next landing can find a clean tree. emu works the series
  out before the window opens: each commit's merge with `git merge-tree` on the result of the ones before it, using a
  stand-in merge commit (`git commit-tree`, no ref, no signature) with the parents and tree the real merge will have,
  so its merge bases are the real ones whether the real merge fast-forwards or not. A commit that conflicts with or
  adds nothing to the ones before it, or adds a path the work tree already holds, refuses the series before the
  window. The confirmation document is `emu-land-confirm/2`: the repo, the branch, HEAD, the mode, the tree the
  last landing leaves, and a list of landings, each with its commit, the tree after it, its task, whether `emu review
  --branch` showed it, and its own untrusted text (branch, full commit, the commits it brings, its diff stat from the
  tree before it, every flag list, the secret scan and verify); for the whole series, the combined diff stat, also
  untrusted. A single landing is a series of one. emu-confirm refuses a document with no landing, a commit listed
  twice, apply with more than one landing, or a top-level tree that is not the last landing's, checks every landing
  as it checks a single one, shows each commit's flag counts in its own words and each commit's full lists in its
  own section of the marked pane, and answers `{"commits":[...],"method":...}`. emu lands only when the answer lists
  exactly the planned commits in order: one missing, added, reordered or replaced refuses with nothing landed. Each
  commit then lands as a single landing does, under the import lock held for the whole series: the quarantine, the
  imported tip, the checked-out branch (where the commit before it left it) and the clean tree are checked again,
  it gets its own journal (with the series' list) and its own `land` record line with its own `land_id` (D-150,
  #289), and the line's `series` field lists the commits the confirmation covered. The first commit refused or failed
  stops the series: the ones before it stay landed and recorded, the ones after it are not attempted, and emu prints
  which, with the `emu land` that lands the rest behind a new confirmation. A killed series leaves the journal of
  the commit it was landing: `--abort` undoes that commit alone and a rerun records or undoes it, and either says
  which commits of the series landed and which need a new `emu land`. `emu log` shows a land line's series as its
  short commit names. The control surface's `task_land_request` stays one branch per call: its arguments are
  strings, and the owner joins the `owner_step`s of several requests into one series.
- **Reason:** the epic's Risk 2 (#283): a host agent that delegated N tasks has N landings, and confirmations that
  come in a row become a reflex. One window that shows every commit in full keeps the review while asking once.
  Landing each commit with the single landing's checks and journal keeps every guarantee of D-149 and D-150 per
  commit; stopping at the first failure keeps a later commit from landing on a state the owner did not see. One
  record line per commit, each carrying the list, says both what one confirmation covered and what of it landed,
  and keeps #289's one-line-per-landing rule.
- **Consequence:** a series is merge mode only. The stand-in commits are loose objects that `git gc` prunes. Undoing a
  completed series is the owner's git (as for a single landing): `--abort` only finishes a killed landing. A rerun
  of the same series after a stop refuses at its first landed branch, so the owner runs the printed command for the
  rest.
- **Rejected:** one journal and one record line for the whole series (an abort would undo landings already recorded,
  and the record would not say which landed); undoing the earlier landings when a later one fails (the owner
  confirmed each, and each was checked and is whole); a `--task` that applies to every later `--branch` (a series is
  usually one branch per task, and a sticky flag would land a branch from the wrong workspace when one is left out);
  a series in apply mode (each landing needs a clean tree); a list argument on `task_land_request` (its arguments
  are strings by D-146).

### The landed check of a branch tip is cached under `$EMU_STATE` (#259, #290) {#D-158}

- **Decision (implementer):** the answer of the landed and pushed checks of a branch state (section 4.5 of
  the design: the tip is an ancestor of the checked-out or upstream tip, or a `git merge-tree` of it leaves that tip's
  tree) is kept in `$EMU_STATE/landed/<slug>.json`, keyed by the pair (imported tip, checked tip). A run reads the
  file, asks git only for pairs it has no answer for, and writes back the pairs it asked about (others are dropped,
  so the file follows the branches and tips in use). `emu land`'s own already-landed check does not use it.
- **Reason:** measured on a 875 MB repo (5,388 commits, Apple M4 Max) with 50 imported branches, the check took
  3.6 s per `BranchStates` call (`emu ls`, `emu review`, `emu task status`), almost all in `git merge-tree` and
  `git merge-base`, run twice per branch (upstream, then checked-out). With the cache a repeated call took 19 ms.
  An answer depends on the two commits alone, and commits are immutable, so a kept answer is never stale.
- **Consequence:** the file is derived data: deleting it only costs time, and an unwritable one is a warning.
  `emu rm` keeps it, as it keeps the verify record, because the refs it describes survive.
- **Rejected:** a cache keyed only by the branch tip (the checked-out branch moves with every commit); caching in the
  repo's `.git` (emu keeps its own state under `$EMU_STATE`); dropping the content check (a squash or cherry-pick would then
  show as not landed, #270).

### `emu reap` acts only on its own instance's objects, by an `emu.instance` label (#292) {#D-159}

- **Decision (owner):** every container, sidecar and network emu creates (session, key forwarder, MCP gateway,
  verify, helper, session networks) carries `emu.instance=<12 hex digits of the SHA-256 of the resolved
  $EMU_STATE directory>` (absolute, symlinks resolved). `emu reap`, and the network sweep `emu run` does at
  start, act on an object only if its instance label is their own or the object has none: an object made by an emu older than
  the label is still handled by any instance's reap, under the same rules as before (orphan, or past its
  deadline). An object labelled for another instance is never touched. Volumes are not reaped and carry no label.
- **Reason:** the reap keyed only on `emu.session` and `emu.deadline`, so the installed `com.emu.reap` agent removed
  the objects of a second instance or of an integration test on the same daemon.
- **Consequence:** the first gate stays: each listing still filters on a label emu sets (`emu.deadline`,
  `emu.session`), so an object that does not carry emu's labels is never listed, whatever its instance label; the
  instance filter only narrows that set. "Unlabelled" means emu-labelled without `emu.instance`. The proxy-restart
  live count (`CountLive`) stays daemon-wide: the proxy is shared, so any instance's live network counts. Verify
  stages live under the instance's own `$EMU_STATE` and are per instance. The test sets its own
  `EMU_STATE` and labels its sidecar with that instance, so its reap is the only one that can remove it, and it
  asserts that its own reap reports `<name> outlived its session`.
- **Rejected:** a random per-install id (a second state directory would need a stored file, and tests would need to
  write one); reaping only labelled objects (a session started before the upgrade would never be reaped); reaping
  every instance's objects (the bug).

### Tracing is off by default, writes each span as it ends, and takes no free-form text (#294, #295) {#D-160}

- **Decision:** `EMU_TRACE=<file>` turns on span tracing (`internal/sys/trace.go`); emu reads it once and unsets it, so
  no child inherits it. Each finished span is one `write(2)` of one JSON line to an `O_APPEND` file created `0600` with
  `O_NOFOLLOW`; spans still open at exit are written with `"open": true`. Tracing installs no signal handler. Off, a
  span is one atomic load and allocates nothing. Span names are a `SpanName` type (a constant converts, a string
  variable does not); attributes are a closed set of integers; an error is recorded as a boolean. A child process is
  named by fixed tables (`docker <subcommand>`, `git <subcommand>`, `ssh`, `exec other`). The trace clock is
  nanoseconds since emu's start from the monotonic clock, with one wall-clock anchor in the header. A trace path inside
  `EMU_STATE` or `EMU_TMP` (the sources of every session mount) is refused, after resolving symlinks, and an existing
  file is appended to only if `lstat` and the opened descriptor's `fstat` agree it is the same regular file of the
  user's. A span is written once: whichever of `End` and the exit-time flush takes it from the open set writes it.
- **Reason:** a trace exists to find the serial chain that bounds `emu run`'s wall-clock time, so recording must not
  move it: no I/O waits until exit, no fsync, no lock across processes. Writing at exit would lose every span to a
  SIGKILL, and a handler to flush it would change how emu dies in the windows that catch no signal. Free-form
  attributes would put argv, env values and paths (held keys, repo paths) in a file the owner might share.
- **Consequence:** the child's `EMU_TRACE` is gone (the reaper's plist leaves it out too), so `emu-vm` cannot share the
  file; it reports durations that emu places as spans (#299). The cost of a span with tracing on is one allocation and
  one write of a few hundred bytes, against the tens of milliseconds of the smallest step traced (a docker or ssh round
  trip).
- **Rejected:** writing at exit (loses a killed run); an exit handler or a signal handler for the flush (changes
  behaviour the issue puts out of scope); free-form string attributes (leak); a clock shared with `emu-vm` (Go exposes
  no absolute monotonic reading without a new dependency).

### Platform seams: the host services emu calls go behind seams with macOS as the only implementation, and the VM route stays macOS-only (#316, #321) {#D-161}

- **Decision (implementer, on #316):** a host service gets a seam where emu calls an OS tool or an OS path directly
  on a path a Linux host would take, and the seam lives in the package that uses it. Its macOS code goes in a
  `<name>_darwin.go` file and its Linux code in `<name>_linux.go`, the filename convention `internal/sys`
  (`procwatch_*`, `termios_*`) and `internal/driver/vm` (`golden_statfs_*`) use, with no `//go:build` line. WSL2
  builds as linux; native Windows stays out (#321). A Linux file implements the service only where its Linux form is
  a fixed path or one standard command with the same contract (the log directory, the URL opener). Every other Linux
  file is a stub that refuses with an error naming the service and the host OS, and never stands in a weaker
  substitute. Code that only renders or parses a macOS format (`job.plist`, `plistEnv`, `notifyArgv`, `arpEntryMAC`,
  `parseSudoList`, `parseAgent`) stays untagged, so the Linux CI job keeps testing it. Code a test builds over a fake
  also stays untagged. The seams (#317, #318):
  1. **User log directory**, a function, not an interface: `func LogDir(home string) string` in
     `internal/sys/logdir_darwin.go` and `logdir_linux.go`, used by `schedule.Host.logPath`, `task.StdHost`'s `LogDir`
     and `docker.planWatchSpawn`. macOS: `home/Library/Logs`. Linux: `$XDG_STATE_HOME` when set and absolute, else
     `home/.local/state`; the session watcher runs on the Linux container route, so this one is used there.
  2. **URL opener**: `func OpenURL(url string) error` in `internal/sys/openurl_darwin.go` and `openurl_linux.go`, which
     `internal/cli/mcp.go` passes as `mcpauth.Login.Open`. macOS: `open URL`. Linux: `xdg-open URL`; Linux's `open` is
     another program (openvt).
  3. **The pf helper**, no interface (see below): `pfCtl` in `internal/driver/vm/pf.go`, where `pfCtl.run` is the only
     place that builds `sudo -n <vm-pf> <verb>`. `arpMAC`'s `neighbours` (which reads `pfCtl.run`'s combined output)
     and `hostProblems`' `check` call it, and the grant listing `sudo -n -l` sits beside it as `pfGrants`;
     `hostProblems` runs `pfGrants` and `check` with `execRunner`.
  4. **Background jobs** (the scheduler): the interface and `Job` in `internal/schedule/agents.go`:
     ```go
     // Agents is the host's per-user job scheduler: a schedule's tick and the reaper (com.emu.reap).
     type Agents interface {
         Install(j Job) error                         // write and load; a failed load removes the definition
         Uninstall(label string) error                // unload and delete; still loaded: definition kept, error
         Loaded(label string) bool                    // loaded now
         Env(label string) (map[string]string, error) // its environment, PATH left out; fs.ErrNotExist: none
         Definition(label string) string              // where the definition lives, for messages
     }
     type Job struct { // replaces the unexported job; its plist method stays in plist.go
         Label string   // Label(name), or com.emu.reap
         Argv  []string // run directly, never through a shell
         When  When     // an interval or a daily time
         Path  string   // PATH the job runs with
         Env   []string // KEY=VALUE (envPairs)
         Log   string   // stdout and stderr
     }
     func StdAgents() (Agents, error)
     ```
     macOS: `launchdAgents{home string; uid int}` plus a `launchctl func(args ...string) error` field, in the untagged
     `agents_launchd.go` so the schedule tests build it over a fake `launchctl` on Linux. It holds the `launchctl`
     calls (`bootstrap`, `bootout`, `print`), the plist path and the plist read through `plistEnv`. `Install` creates
     the LaunchAgents and log directories and removes the plist after a failed load; `Uninstall` deletes it, so `Host`
     keeps only the record and outcome. The tagged `agents_darwin.go` holds `StdAgents`, `runLaunchctl` (the one
     `exec` of launchctl, which `StdAgents` passes in), `osascript` (`Host.Notify`) and `sysctlLoad` (`Host.Load`);
     `agents_linux.go` holds their refusing stubs (ticks run only under the scheduler). `Host.Agents` is the
     scheduler; `refuseTaken` asks `Env` for `fs.ErrNotExist`; `StdHost` calls `StdAgents` first and returns its error.
     `StaleEnv` is `StaleEnv(captured map[string]string, cur Effective) []string`. `internal/cli/reapcheck.go` takes
     an `Agents`, asks `Loaded(reapAgent)` and `Env(reapAgent)`, and warns nothing when `StdAgents` fails. `emu doctor`
     (#319) asks `Agents.Loaded` for com.emu.reap through `doctorEnv.ReapLoaded`. Linux: `StdAgents` refuses with `emu
     schedule needs macOS: schedules are launchd LaunchAgents, and this host runs linux`, so every `emu schedule`
     command refuses there (`tick` too, which nothing can schedule on Linux).
  5. **Landing confirmation:** `importer.Confirmer` (`ConfirmLanding(Confirmation) (Confirmed, error)`), implemented
     by `helperConfirmer`, which runs emu-confirm. `land.go` keeps `var landConfirmer = platformConfirmer`;
     `landconfirm_darwin.go` holds `platformConfirmer`, `helperConfirmer`, `confirmTimeout` and `maxConfirmAnswer`;
     `landconfirm_linux.go`'s `platformConfirmer` refuses every landing (`emu land needs emu-confirm, the macOS
     confirmation window, and this host runs linux; nothing landed`). `land_test.go`'s `helperConfirmer` cases sit
     in a `_darwin_test.go`. D-149 holds on every platform: no terminal prompt, flag or variable stands in for the
     window.
  6. **Key store:** `secretstore.Keychain` (`Key(account string) (string, error)`, `SetKey(account, key string)
     error`), implemented by `SecurityKeychain` (`/usr/bin/security`). `keychain_darwin.go` holds `SecurityKeychain`,
     `securityBin` and `defaultKeychain() Keychain`, which `New` calls; `keychain_linux.go`'s refuses both calls
     (`no key store for emu on linux: keep the env file in plaintext or use NAME!=COMMAND lines`). A plaintext env
     file and command-sourced keys work without a key store, so the Linux container route keeps its keys.

  The VM route's gate is `func hostSupport() error` in `internal/driver/vm/hostos_darwin.go` (nil) and
  `hostos_linux.go` (a `sys.Refuse` that the macOS VM route needs a macOS host, try `emu run --force-linux` or
  `route = "container"`). `(*Driver).Doctor` calls it first, so an Apple repo on Linux refuses with that instead of
  a list of missing vm-pf, emu-vm and golden image, and so does every `emu vm` command but `golden ls`. The check is
  `GOOS=linux go build ./...`, `GOOS=darwin go build ./...`, `GOOS=linux go vet ./...` and the Linux CI job.
- **macOS-only for good:** the VM route: emu-vm on Virtualization.framework, APFS clones, vmnet, pf and vm-pf, the
  golden image's host tools (`codesign`, `xcode-select`, `xcrun`, `plutil`, `sw_vers`) and every `sudo` inside the
  guest; and the Swift tools emu-vm and emu-confirm. The `vm` package stays untagged but for the gate: eight files in
  `cli`, `emu`, `schedule` and `task` import it (`emu.Drivers`, which also hands it to the docker driver as its VM
  session count; `emu up`'s proxy count; quarantine; outbox; `home_routes`; `HeldSlots` for the machine cap; the
  `emu vm` command table), and its `Inventory`, `Live`, `LiveSessions`, `HeldSlots`, `Reap`, `ReadOutbox` and
  `ReadHandoff` find nothing on a host with no `vm_dir` and an empty store, so `emu ls`, `rm`, `reap` and the
  proxy's live count work on Linux unchanged. The pf helper gets no interface: it will only ever have the macOS
  implementation, and `pfCtl` already runs through the driver's `runner`, which the tests fake.
- **Out of scope:** a Linux implementation of the scheduler (systemd user units), the reaper's scheduling (`just
  install` loads `com.emu.reap` with `launchctl`, so a Linux `emu run` that is killed has no backstop; `emu doctor`,
  #319, should say so), notifications, the load average, the key store (Secret Service) and the confirmation window;
  `just install` and the Swift builds on Linux (packaging, #63); host-agent confinement (`emu host`, the srt profiles
  of `internal/hostprofile`, which name macOS paths such as `~/Library/Keychains`, and `listProcs`' `ps` and `lsof`),
  untagged and not run on Linux (#314 did not cover it); the trace harness (`internal/tracereport`), a dev tool that
  refuses off macOS at run time and keeps its own `launchctl print`; Docker discovery's Docker Desktop paths and
  wording (#319); and `sys/trace.go`'s case-insensitive path compare on darwin, a file-system rule and not a service.
- **Reason:** on linux/arm64, build, vet and every test pass (#313), and the container route works end to end on a
  Linux Docker host (#314). The gap is the host services emu calls directly. Most sit behind a seam
  (`importer.Confirmer`, `secretstore.Keychain`, `Host.Notify` and `Host.Load`, `mcpauth.Login.Open`, the VM driver's
  `effects`), so new seams go only where a call was made in place: `launchctl` in `schedule` and `cli`, `sudo` of
  vm-pf at three sites, `Library/Logs` at three. Refusing stubs keep `GOOS=linux go build ./...` passing and keep a
  Linux binary from reaching a macOS tool; a weaker fallback would break D-149 for `emu land` and would lose keys or
  schedules without a word.
- **Consequence:** Linux keeps building, vetting and testing every package, and a container-route session on Linux
  is unaffected. On Linux, `emu schedule`, `emu land`, an encrypted env file, `emu secrets encrypt`, `emu vm` and an
  Apple repo refuse with the service named. A Linux release adds `_linux.go` implementations behind the same seams
  without touching their callers. A build for any OS other than darwin and linux fails, as `internal/sys` already does.
- **Rejected:** tagging the whole `vm` package darwin (its eight importers would need a mirrored stub API that
  drifts, and the Linux CI job would lose the VM driver's tests, which run on fakes); one `platform` package with an
  interface for every service (it couples unrelated services and makes each user depend on all of them); run-time
  `runtime.GOOS` checks in place of build tags (the Linux binary would still carry the macOS calls, and #318 asks for
  tags); an interface for the pf helper (one implementation ever, already faked through `runner`); a terminal
  confirmation for `emu land` on Linux (D-149); `//go:build` lines or `_other.go` stubs (the repo names files by
  OS, and native Windows is a non-goal).

### The session image is published to GHCR by the release workflow only, and the binary pulls it by a digest pinned per image/ asset digest (#320, #321) {#D-162}

- **Decision (owner, on #320: registry and publisher; implementer: the pin):** the base session image is published
  to `ghcr.io/jpease/emu`, and only `.github/workflows/release-image.yml` publishes it: a push of a `v*` tag runs it
  with the job's `GITHUB_TOKEN` granted `packages: write`; no other workflow and no local `docker push` does. It
  builds `image/` for linux/amd64 and linux/arm64, labelled `emu=1` and `emu.assets=<digest of image/>` (printed by
  `go run ./ci/image-assets`, the value `emu build base --local` labels its build with), and tags it `:<version>` and
  `:assets-<digest>`. The binary learns which image to pull from `image.pin`, embedded at build time (`emu.ImagePin`,
  outside `Assets`): one line `<image/ asset digest> <repository>@sha256:<manifest digest>`, which the workflow
  prints in its job summary for the owner to commit on main. `emu build base`, `all` and `refresh` (when the base is
  not current) pull `<repository>@<digest>` when the line's asset digest is the binary's, refuse the pulled image
  unless its `emu.assets` label is the binary's (it is then never tagged, so sessions still refuse), and tag it
  `emu:latest`. With `--local`, or with no line for the binary's image/ assets, they build `emu:latest` from the
  embedded assets. `$EMU_REGISTRY` replaces the pinned repository (a mirror); the digest stays the
  pinned one. A tag whose image/ equals the pinned assets publishes nothing new: the workflow adds the version tag to
  the pinned image, so its digest and the pin stay.
- **Reason:** the local build is the largest and the most platform-specific first-run step. A digest names the exact
  content, so neither a moved tag nor a compromised registry account can swap the image a binary pulls, and docker
  checks the pulled content against it. Keying the pin by the image/ asset digest makes the one existing check, the
  `emu.assets` label, decide which image a binary may use: a binary built from a changed image/ never pulls an image
  built from other assets, and falls back to the local build. Embedding a tracked file works for every way emu is
  built today (`just install`, `go build`, `go install`) with no build-time network access.
- **Consequence:** first run on a released tree is `emu build refresh`: one pull, no `docker build` of the session
  image. The helper images are pulled the same way (D-163). The tagged commit cannot hold its own new pin, so a release
  that changes image/ pulls only from the commit that adds its pin; until then such a build makes the image locally,
  as a development build does. A failed pull refuses and names `emu build base --local`.
- **Rejected:** ldflags set by the release (no released binary exists yet, #63; source builds would never get it);
  pulling by tag (mutable, checked only by a label that anyone who can push sets); a registry lookup at build or
  refresh time (network at build time, and trust in a tag again); publishing from a developer machine (owner: the
  release workflow only); letting the workflow commit the pin (needs `contents: write`, which the owner did not grant).

### The helper images are published and pinned by the same workflow and format, one image.pin line each (#323) {#D-163}

- **Decision (implementer; extends D-162):** `.github/workflows/release-image.yml` also publishes `emu-keyproxy`,
  `emu-mcpgw` and `emu-goproxy` (matrix jobs, one per image), each to `ghcr.io/<owner>/<name>` for linux/amd64 and
  linux/arm64, built from the Dockerfile and sources `emu build base --local` builds it from, labelled `emu=1` and
  `emu.assets=<digest>`, tagged `:<version>` and `:assets-<digest>`. A helper's digest is the one that names its local
  tag (`emu-keyproxy:<digest>`: the hash of its build inputs), printed by `go run ./ci/image-assets IMAGE`. `image.pin`
  keeps D-162's line, `<asset digest> <repository>@sha256:<manifest digest>`, and holds up to four, one per image
  name (the repository's last path component; the session image is the one no helper owns, `emu`). `emu build base`,
  `all` and `refresh` pull each helper by its line's digest when its first field is the binary's digest for that image,
  refuse it unless its `emu.assets` label is that digest, and tag it as the local build tags it, so `emu up` finds it;
  with `--local`, or with no line for the binary's sources, they build it locally. `refresh` touches a helper
  only when its tag is missing. `$EMU_REGISTRY` stays the session image's repository; a helper is read from a
  repository of the same parent path under its own name.
- **Reason:** D-162's "no `docker build` on first run" then covers the helper images too. The pin is keyed by the
  asset digest each image already carries, so the one `emu.assets` check decides every image, and the local build
  stays the fallback for a source tree that changed since the last release.
- **Consequence:** a release run prints four lines (one per matrix job's summary); the owner replaces each image's
  line in `image.pin` and commits it on main. An image published for a tree whose sources later change is not
  pulled. A helper image whose digest differs from the binary's is refused, never tagged.
- **Rejected:** a second pin file or format for the helpers (D-162's line carries everything); one image.pin digest
  for all four (they change independently: a keyproxy edit must not invalidate the session image's pin).

### The workspace push shares one ssh connection per login and runs the root installs beside the agent's steps (#307) {#D-164}

- **Decision (implementer; the issue's open question, #202 argued from the code):** `workspace.in`'s ssh calls of one
  login ride one OpenSSH connection (`ControlMaster=auto`, `ControlPersist=60`, a control socket per login in a 0700
  directory under `$EMU_TMP`, kind `vm-ssh`), opened by that login's first call and asked to exit (`ssh -O exit`) before
  `workspace.in` returns, so before the tool starts. The admin's and the agent's calls never share a connection: a socket
  is made for one login and only that login's calls name it. Every step still runs its own `ssh` with its own command,
  stdin, exit status, span and failure message. The steps that install a root-owned path under `/private/var` through
  the admin's sudo (`github.context.in`, `hooks`, `precheck`, `mcp.file`) run as a second lane, concurrently with the
  agent's `tar.repo`, `tar.home`, `clone.ensure`, `include`, `context`, `home-seed`, `siblings`, `login` and `env`; the
  first failure ends the other lane and is the one returned. The self-check, the tunnel, the tool's ssh and the
  export's calls keep a connection each, as does the xcrun warm-up. The control options replace `ControlMaster=no` and
  `ControlPath=none` only for those calls; a path ssh could not bind or would expand (over 86 bytes, or holding `%`,
  `$`, `~`, `"` or `\`) gets no sharing and the calls open their own connections.
- **Reason:** each small call spent about 0.2 s of its 0.23 s on connect, key exchange and authentication (`seeded?`
  227 ms before, 43 ms on a shared connection; `env` 335 ms, 48 ms), and the root installs, 1.3 s of a push of 7.7 s,
  waited behind `tar.home` though they read only their own stdin and write only their own path. `workspace.in` went
  from 7.7 s to 3.2 s at p50 and from 9.2 s to 3.9 s at p90 (20 warm runs, quiet box).
- **Why #202 holds:** nothing runs under another login or with other rights. A command on a shared connection runs
  as the login that opened it, through that login's shell with its startup files, as on a connection of its own; the
  admin's refreshScripts still start `/bin/bash --noprofile --norc` under `env -i` as `agent`, and the root installs
  are the same sudo commands. The agent's startup files, restored by `home.tar`, run at each of its sessions as before and
  decide nothing emu trusts. The sockets are reachable only by the host account that holds both keys, and the
  connections are gone before the tool or any process of the agent's starts. The root installs write
  `/private/var/emu-context`, `emu-hooks`, `emu-precheck` and the MCP files, which the agent cannot write, so the order
  between them and the agent's extraction changes nothing either can see; nothing is pushed before the self-check
  passes.
- **Consequence:** the order of ssh calls in a session is not fixed between the two lanes (tests assert only that
  every install precedes the tool). A connection a killed `emu` leaves open exits after 60 s of no command. With a long
  `$EMU_TMP` the push is as slow as before. `session.start` itself did not shorten (p50 26.7 s to 27.1 s): the step after
  the push, `buildsize.warn`, ends about 0.1 s (p50) after the xcrun warm-up's `xcrun -f git` in the guest, which takes
  17.4 s from its start however early the workspace is in (#312), so the saving shows there until that is fixed.
- **Rejected:** a staged tar per login with one script per login (a step's own message and span would go, and the
  script would hold the #202 split in shell); merging the context's or the login's two calls (a failure could no longer
  say which half failed); compressing the pre-check helper (7.6 MB to 4.5 MB, saves about 0.2 s and adds a decompressor
  to root's `tar`).

### A trial golden is built and used by name, and never becomes the default or gets pruned (#329) {#D-165}

- **Decision (owner delegated the design):** `emu vm golden provision --trial NAME` builds
  `vm_dir/trial-NAME.bundle` instead of publishing `golden-<time>-<digest>.bundle`: no golden is published, none is
  pruned, and an existing golden with the same inputs does not stop it. A trial's name never matches the golden
  pattern, so it is never `newest` (the golden every session clones) and no provision deletes it. `emu run --golden NAME`
  makes one macOS VM session clone that trial; every other session still clones the newest golden. The container route
  refuses `--golden`. `emu vm golden rm NAME` deletes a trial, or an older golden by its bundle name, with the files
  beside it; it refuses the newest golden and a bundle whose lock is held. `emu vm golden ls` lists trials after the
  goldens. `NAME` is lower-case letters, digits and hyphens, at most 31 characters, so it is one safe path element.
- **Reason:** provisioning publishes the new image as the newest golden and prunes the older ones, so an experiment
  with Xcode, a runtime or a `vm_tools` pin published that way replaces the working golden and costs a 47 GB
  re-provision with no way back. Making a trial a different kind of name, not a flag on a golden, keeps `goldens()`, `newest` and `prune`
  unchanged, so the default path cannot reach a trial by mistake.
- **Consequence:** `--golden` is not a policy key: a trial is for one run. `emu vm doctor` and the recovery boot of a
  leftover clone still use the newest golden. The trial's own `.macos`, `.trees` and session-identity files sit beside
  it as a golden's do, so `--golden` passes the same identity check.
- **Rejected:** `--name NAME --no-publish` (the issue's example: `--name` alone has no meaning, and two flags must be
  combined to get one behaviour); an `EMU_GOLDEN` environment variable (invisible, and no help or completion);
  letting `emu run --golden` name a published golden (a session could then start in one the next provision deletes).

### Each macOS guest filters its own inbound traffic; the docs claim only what that does (#349) {#D-166}

- **Decision (owner decision 9a, design 5.7; completes the conditional filter of D-043):** golden provisioning step
  `provision.sh guest-pf` writes `/etc/emu/guest-pf.conf` and a LaunchDaemon that loads it into the guest's pf anchor
  `com.apple/100.EmuGuest` at every boot. The rules pass loopback and inbound IPv4 from the host `192.168.64.1`, and drop
  every other inbound packet. `agent.sh check` reads the root-owned record `/var/run/emu-guest-pf`, which
  `guest-pf-load` writes only once the anchor holds the rules and pf is enabled, so `emu vm doctor` reports the filter
  loaded. `TestVMGuestToGuestBlocked` fails when one guest reaches a listener in the other. `docs/apple.md` states what
  the filter does and that its effect between two live guests is asserted by that test, not yet run on a host.
  The help and docs for the vm-pf sudoers rule name its four commands, `neighbours` (read-only) included.
- **Reason:** the host's vm-pf anchor may not see guest-to-guest traffic, which crosses the bridge at layer 2, and the
  test that D-043 promised before building the filter only logged its verdict. Only the receiving guest's root can lift
  its own filter, and that root is not the attacker; the host stays untouched.
- **Consequence:** a golden provisioned before this step lacks the filter and fails `emu vm doctor`'s guest checks until a
  new golden is provisioned. A guest compromised to root opens only itself. The rules were not loaded or run when written.
- **Rejected:** `net.link.bridge.pfil_member=1` (host-wide, affects other bridges); accepting the exposure (agents'
  listening services stay reachable from the other session).
- **Amended (#410):** the session's self-check, which already runs over the admin's login, reads the same record and
  rules file and refuses the session when the filter is not loaded (an old golden, or a daemon that failed this boot).
  It adds no round trip and no guest-side change. A golden provisioned before the filter fails every
  session until `emu vm golden provision`, as it fails doctor.
- **Amended (#410, first real boot):** the daemon finishes after sshd already answers. The filter keeps
  state only for a connection whose first packet it saw, so a long-lived ssh opened before it loads (the tunnel, a
  shared connection, doctor's checks) loses its inbound packets when it does, and the self-check run before it could
  fail a healthy guest. Every boot of a golden clone (session, doctor's throwaway clone, a leftover clone's recovery)
  waits, right after ssh first answers and before the identity check, the tunnel or any shared connection, until
  the guest's record reads `loaded`, for up to 2 minutes (twice the 60 s `emu vm doctor` gives the agent's desktop
  login, the boot step the daemon competes with). The probe that proves ssh already prints the filter's state, so a
  guest whose filter is loaded costs no extra ssh; otherwise each poll is a connection of its own, one a second, cut
  off after 20 s, so one the load drops only retries. A golden without the rules file or the daemon's plist is
  refused at once with the provisioning advice (a recovery boot of such a clone goes on without the wait, since emu
  only exports from it); a daemon that records nothing in time is a different refusal, naming the wait. Provisioning's
  boot of a base clone and `golden create`'s first boot have no daemon and do not wait. The self-check keeps its read.

### Stash entries and tag-only commits are unimported work and are exported (#361) {#D-167}

- **Decision:** The status probe also walks every tag and every `refs/stash` reflog entry. Export bundles the stash
  entries as transient branches `emu-stash/<n>` (`<n>` from the newest) and each tag whose commit no branch holds as
  `emu-tag/<name>`, then deletes them from the workspace; import stores them like any branch under
  `refs/agent/<slug>/`, so a stash or a tag-only commit shows as unimported work until imported, and `emu rm`,
  `emu gc --delete`, `emu run --fresh` and `emu clean` refuse it without `--force`.
- **Reason:** `git stash` is a common agent step, and a session that ends before `git stash pop` leaves a clean work tree
  with its work in `refs/stash`, which neither the probe nor the bundle read. Counting it without exporting it would make
  the count impossible to clear.
- **Consequence:** A tag whose commit a branch holds adds nothing to the bundle. A tag naming no commit, or whose name
  is no branch name, is neither counted as exported work nor bundled. The count of commits for a stash entry includes
  the index and untracked-file commits git makes for it.
- **Rejected:** Reporting stash entries as `Dirty` only (nothing would clear it, and the work would not be importable);
  bundling `--tags` and `refs/stash` as they are (the importer fetches `refs/heads/*` only, and keeps one ref per name).

### `task_status` and `task_result` can wait, and the status carries times (#379) {#D-168}

- **Decision:** `task_status` and `task_result` take an optional `wait_seconds`, a whole number of seconds sent as a
  string like every argument. With it the call blocks until the task's state is no longer `running` or the wait is up,
  then answers as the task stands. It defaults to 0 (no wait) and is cut to 120; a value that is not a whole number of
  seconds, 0 or more, refuses the call. The server reads the task's record every 250 ms while it waits. `StatusDoc`
  carries `started_at` (when emu opened the task), `updated_at` (the record's last change of state; null for a task never
  started) and `deadline_at` (the running session's start plus its `--timeout`; null unless the task runs and its
  session has started). The runner records the deadline in the task's status when its session starts.
- **Reason:** the host profile gives the agent no shell and so no `sleep`; without a wait it polled, one model turn and
  one round trip per look, and could not tell a young running task from an old one.
- **Consequence:** a wait ties up its connection (a connection serves one call at a time) for at most 120 s; the host
  agent calls again for a longer wait. The tool count stays seven. `emu task status --json` carries the same times.
- **Rejected:** a new `task_wait` tool (a second tool to learn for the same answer, and the allow-lists and docs that
  count tools would change); MCP progress or resource notifications (the front forwards bytes and the host tools do not
  all act on them); a wait with no cap (a stuck call with no way out).

### `emu reap` looks only where a file says something may exist (#396) {#D-169}

- **Decision:** `emu reap` starts no docker or sudo command unless a file the owner can read says an emu process may
  have made something it acts on. On the container route that is `$EMU_STATE/reap/active`. An emu process opens it and
  takes a shared `flock` before it creates a helper, session or verify container, a session network or a verify
  stage, and keeps the lock until it exits. A reap run takes the lock exclusively, without waiting, before its first
  listing, and removes the file only if it got the lock, `docker ps`, the sidecar list, the network list and the verify
  stages all came back empty, and a run first saw it unheld at least a minute (`startGrace`) ago, which it records in
  `$EMU_STATE/reap/quiet`; a process that marks itself in between starts the count over. It asks Docker whether it
  answers before it takes the lock, and a run that holds the lock for a minute ends its process, which releases the
  lock and keeps the file, so that a hung Docker cannot make every session start wait out `reapWait`. On the macOS VM route the file
  is `$EMU_STATE/vm/pf.loaded`: `pfCtl.up` writes it under the pf lock before `vm-pf up` runs, and a `down` that
  worked, or a `check` that found nothing loaded, removes it under the same lock. vm-pf's root-owned
  `/var/run/emu-vm-pf.token`, which an unprivileged `stat` sees, counts as the same signal. Each route also looks once
  a day without a file (`$EMU_STATE/reap/swept`, `$EMU_STATE/vm/pf.checked`); the container route spends the day only
  when Docker answered and every listing succeeded. `emu reap` loads its config without
  writing the embedded assets (`config.LoadLocations`).
- **Reason:** the LaunchAgent starts `emu reap` 8,640 times a day on a machine that is mostly idle. Each tick started at
  least four docker clients, and on the VM route `sudo -n vm-pf check`, a root script of about eleven child
  processes. One container-route tick on an idle host took 0.12 s of CPU, about 17 CPU-minutes a day (#396, #256).
- **Consequence:** the interval stays 10 seconds (D-013). Whatever creates an object with the `emu.deadline` label
  must first call `markReapable` (`reapable` wraps a docker command that does); a process that cannot make the marker
  creates nothing and says so. A marker that is unreadable, or whose absence cannot be told, makes a tick look, and a
  Docker that does not answer keeps it. The first tick after an upgrade has no daily stamp, so it looks, and it makes
  the marker itself when it finds an object that an emu without markers made; the same goes for a marker someone
  deleted. A session container that has ended and still sits in `docker ps -a` is not work. The exclusive lock is
  held across the listings, so a process that starts then waits for the run to decide: if the run removed the file,
  the process finds the path no longer names the file it locked and makes a new one before it creates anything.
  A docker client that a killed emu run left behind can still be creating its container when the lock goes; the
  quiet minute covers it, as `startGrace` covers it for the watcher (D-014). `vm-pf` is unchanged, so an installed
  copy needs no `emu vm install` for this.
- **Rejected:** a marker written and released at session start with the clear under the same short lock: a reap that
  lists after the release and before the container exists clears the marker, and the container is then unwatched. A
  gate on time alone (clear after so many quiet minutes): a session that takes longer than that to plan, an image build
  for instance, creates its container unmarked. Marking every `emu` command: `emu ls` and `emu task status` would keep
  the reaper busy for the minute after each. Changing `vm-pf` to leave a readable state file: the root-owned copy
  would need `emu vm install` again, and the owner-readable marker under the pf lock needs no root change.

### A VM session measures build output at its end, not at its start (#403) {#D-170}

- **Decision:** the guest measurement D-069 added runs at the start of the export, before `cleanCommand` removes the
  build output: the same `wsscript.SizeScript`, `--max-build` limit and warning wording, the capped `guest.output`,
  and the `buildsize.warn` span in the `export` stage. A failed or over-cap measurement prints one `cannot measure
  build output` line and the export goes on. The session start's `--max-build` warning on this route is the
  container route's, over `Driver.Size`: the HOME caches in `home.tar`.
- **Reason:** at start the clone was just restored from a store that never holds build output (the export runs `clean`
  before `repo.tar`), so a measurement there sees an empty tree and cannot warn, and it held the start 4 to 10 s (p50
  10.9 s, 31 % of `session.start`). D-069's "the one cheap moment" is the end of the session, while the output exists.
- **Rejected:** keeping the start measurement for `--include` and tracked paths (rare, not worth the wait).
- **Consequence:** a 6 GB `DerivedData` left by the tool warns at session end. The tool's first `git` may pay the rest of
  the xcrun-cache wait itself, which `buildsize.warn` absorbed when it ran at start (`xcrun.warm` takes about 17.8 s,
  #312). The export gains one guest `ssh` (the size script), run before the export itself.

### The review analysis of a branch is kept under `$EMU_STATE` and keyed by everything it depends on (#400) {#D-171}

- **Decision (implementer, on #400):** `readBranchFrom` keeps its result (verdict, touched paths, hidden-character and
  large-file lists, secret findings, commit count, diff stat) in `$EMU_STATE/analysis/<slug>.gob`, used by `emu review`,
  `emu review --task`, `emu import` (also for the `ImportDoc` built after the refs are written) and `TaskReport`. The
  key is a SHA-256 over the branch tip, the merge base (or the empty tree), `accept_risky_paths`, `block_paths` and the
  context paths (not `--accept-risky`, `MaxNewBytes`, `Override`), `analysisVersion`, a digest of the rule list and
  `executablePaths`, `maxRawLen`, `maxRawEntries` and `largeBlobBytes`, the emu binary (path, size, mtime), emu's gitleaks
  config, the gitleaks binary (path, size, mtime, `gitleaks version`), the git binary, `git config --list -z` of the repo
  and the git-relevant environment (`analysisEnv`). A part that cannot be named (gitleaks missing) turns the cache off for
  the run. A result is kept only when every part was read: a failed or skipped scan, a failed count or stat is not. The
  count of commits ahead is `rev-list --count` of the range assessed, so it is a function of the key. `emu land`
  does not use the cache: its confirmation is the last gate and stays computed.
- **Reason:** the analysis costs about ten git processes and a gitleaks run per branch, repeated for every branch on every
  review and import (and twice per import with `--json`), for an answer that cannot change while those inputs do not. The
  analysis feeds the import gate, so a hit that outlived one of its inputs would let through or refuse the wrong thing;
  the key therefore covers every input the code reads, not the tip alone.
- **Consequence:** the file is derived data, written whole through `config.WriteAtomic`, bounded at 16 MiB of entries (this
  run's first, then most recently used; an entry unused for 30 days or over 1 MiB is dropped), dropped with the
  workspace's records and discarded when `analysisVersion` changes. `analysisVersion` must be raised when code the
  key cannot see changes what a branch's report holds (the match functions of the mode rules, `assessHistory`, the parsing
  of the scanner's report); the rule patterns, the policy, the caps and the binaries are in the key already. Not in the
  key: the host's work-tree `.gitattributes` (it can change only the binary marking in the diff stat text), and
  `refs/replace`, grafts and shallow files (owner-written; a bundle writes `refs/agent/*` only).
- **Rejected:** keying on (tip, merge base, policy, emu version) alone (it misses the host config, caps, risk rules
  and scanner version the analysis reads, so a hit could be stale); JSON for the file (a
  path is arbitrary bytes and JSON would rewrite one that is not UTF-8, so a hit would differ from a fresh analysis);
  keying on `HEAD`'s tip (every host commit would drop every entry, and the merge base is what the analysis reads);
  caching `emu land`'s read (the one gate whose result the owner confirms).

### A VM session warns when the stored HOME is large, above `--max-home` (#376) {#D-172}

- **Decision:** on the macOS VM route, after the export has stored `home.tar`, a session prints one `warning:` line when
  the file is larger than `--max-home` (policy `max_home`, default `1g`, `0` is off): the size, the limit, the cost of
  about 7 s per GiB per session, and `emu clean --caches`. The flag and key are named, parsed (`m`/`g`/`t`, bare =
  MiB), ordered (flag over repo table over global over default), shown by `emu policy show` and written by
  `emu policy init` like `--max-build`, except that `0` is accepted and means off. The size is a stat of the stored
  file; the guest is not asked. The warning never fails or delays the export. The container route has no equivalent:
  its HOME is a Docker volume whose size emu would need a docker call to read at session end.
- **Reason:** a 5 GiB HOME was measured (docs/session-start-baseline.md): about 32 s more at the start push
  and about 15 to 16 s more at the end, about 7 to 8 s per GiB per session, and `home.tar` is stored whole and
  uncompressed. 1 GiB is the whole-GiB size that adds about 10 s per session.
- **Consequence:** the default is a starting point from one incompressible file on one machine, not a tuned value; a
  HOME of many small files and the container route are unmeasured. There is no `exclude_from_home_tar` key.
  *Amended (#422):* the policy key `home_exclude` and a built-in exclusion leave directories out (D-178); by default
  no language cache is excluded. The warning states a range, about 7 to 29 s per GiB (a few large files, many small
  ones: D-178's measurement), and names `home_exclude` beside `emu clean --caches`.
- **Rejected:** failing or refusing a session above the limit (advisory only); measuring in the guest (an extra call
  for a number the host already has); changing what `home.tar` holds by default (a separate decision).

### The landed cache has a file version, and `emu rm` deletes it (#408) {#D-173}

- **Decision (implementer, on #408):** `$EMU_STATE/landed/<slug>.json` is `{"version": N, "answers": {...}}`; a file
  of another version (such as an unversioned bare answers map) is read as an empty cache and replaced on the next
  write. A change to the rule that gives the answers (D-158's check, with merge drivers off, #337) bumps the version. `emu rm`
  of a repo's last workspace deletes the file with the repo's other derived data, which amends D-158's "`emu rm`
  keeps it".
- **Reason:** an answer is a function of two commits and of the rule; without a version, answers from an older rule
  stay until their pair is dropped. The file's other data is
  derived and rebuilt in seconds, so a file per ever-used slug has no value after the repo is gone.
- **Consequence:** the first run after an upgrade recomputes every pair once. Nothing else reads the file.
- **Rejected:** keying each pair by the rule's version (a file of dead entries to drop one by one); keeping the file
  for a removed repo (it grows by one file per slug ever used).

### Import refuses a thin pack and bounds what it reads of the bundle (#412) {#D-174}

- **Decision:** before `git fetch`, `emu import` indexes the bundle's pack alone in an empty scratch repository next to
  the bundle; a pack that does not index there (a thin pack, whose deltas build on objects outside it, or a damaged one)
  is refused with nothing kept. `git bundle verify` is read through `repo.GitCapped` (8 MiB), the per-branch subject
  list printed after an import is cut to the branch names and ids past the 1 MiB cap, a `git cat-file` line is read up to
  64 KiB, and a range with more than 100,000 new blobs over 50 MiB is refused. Paths in the hidden-character report are
  the paths themselves: the tab git appends to a `+++` header name and its C-quoting are undone, and the diff prefixes
  are set explicitly so a host's `diff.noprefix` cannot change the header.
- **Reason:** `git fetch` completes a thin pack with the host's objects, so a bundle of kilobytes can make the host
  write as much as the repository holds, which `sys.ImportBudget` (about the bundle's size) does not count. The export
  script makes a pack that is not thin, so an honest bundle, incremental ones included, is unaffected.
- **Consequence:** one more pass over the pack per import (index-pack of the pack alone). A bundle made by plain
  `git bundle create` from a range, which is thin, does not import; none comes from emu's export.
- **Rejected:** counting the pack's bytes after the fetch (the disk is already written); capping the large-file list at
  its largest entries (the report's "and N more" would then be wrong).

### The landing's own status checks run the host's clean filters, an accepted read-only limit (#408) {#D-175}

- **Decision (owner, on #408):** `emu land`'s checks of the host tree (`git status` before a landing, the
  `git diff` of a rerun's completeness check and the final `git status` of an undo) keep the host's git filters on.
  The exposure that remains: a filter your git config defines runs its `clean` command over the landed files, which
  the session chose, while `emu land` runs, and only reads them. Every command that writes or hashes a landed file
  keeps the filters off (`merge`, `read-tree -u`, `checkout-index`, `hash-object`).
- **Reason:** once a landing is in the work tree, your next plain `git status` runs the same filters over the same
  files, so turning them off in the landing's checks removes no exposure that outlives the landing. Turning them off
  makes files your own checkout smudged (git-lfs) read as modified, which refuses every landing there and reports a
  false "still differs" after an undo.
- **Consequence:** a repo whose tracked files carry a filter lands as before. A filter that never exits or writes
  elsewhere still runs during the check; its mutation is not read-only for it.
- **Rejected:** turning the filters off in all three checks (refuses landings in git-lfs repos); turning them off only
  after the session's `.gitattributes` is in effect (the same false positives from the second step of a series on);
  comparing only the landed paths with them off (leaves a session `.gitattributes` that selects a filter for an
  existing host file unchecked).
- **Also closed (#408): `branchDoc`'s three git calls per branch.** On an analysis-cache hit (D-171) `emu review
  --json` costs three short git calls per branch (`reviewRange`'s base, `diff --numstat`, `log`). Caching them would
  widen the analysis cache's format for no measured gain, so they stay.

### `emu outbox --file` writes a sending mark first and asks about a draft whose send was interrupted (#415) {#D-176}

- **Decision (owner, on #415):** before gh runs, `--file` saves `sending:<checksum>` (the start time) in the
  filed record, synced, and replaces it with the filed entry in the same save when gh answers; a gh failure removes it
  (not when the call was cancelled, which may have reached GitHub). A later `--file` that finds the mark and no filed
  entry warns that the earlier send may have created an issue, names the target's issue list as where to check, and
  asks send again / mark filed / skip, defaulting to skip. Without a terminal or with `--no-input` the draft is held
  and the command exits non-zero, `--yes` included: no existing flag answers this question. `emu outbox` and `--json`
  show it as `ready` with the interrupted send in `detail`, with no new JSON key. `--file` reads the record under the
  lock for the refusal text, and announces the wait when another `--file` holds the lock.
- **Compatibility:** the record stays one JSON object of strings. A mark is an extra key (hex checksums never start with
  `sending:`), so an older emu reads and rewrites the file ignoring it, and this emu reads an older file as having no
  marks. An older emu does not write marks, so a kill under it is not covered.
- **Reason:** without the mark, a kill after gh creates the issue and before the record is saved sends the same draft
  again on the next run.
- **Rejected:** a hard block until cleared by hand (strands unattended use); documenting the gap (a duplicate stays
  possible); a try-lock that refuses a second `--file` (the existing lock waits, as `emu mcp file` does, so the wait is
  stated instead).

### `owner_step` marks the branch-level import, verify and land; an `oom` end names the cap it applied (#420) {#D-177}

- **Decision:** (1) `owner_step` keeps its one definition: no tool of the host agent's surface runs the step. That
  surface is `task_start`, `task_status`, `task_result`, `task_cancel`, `task_review`, `task_send` and
  `task_land_request`, so the `import`, `verify` and `land` actions of every `allowed_actions` list (a branch's in
  `emu ls`, `emu review`, `emu import`, `emu verify` and a task's `branches`, the repo's own and a task's, and the
  workspace list's `import`) carry `"owner_step": true`, and `review` does not (`task_review` runs it). Text output
  that lists the next steps (`next (import, the owner's step at a terminal): ...`) says so; the `Review:` and `Land:`
  lines of a report print the command only. `task_land_request` returns its own `owner_step` object, built outside
  `allowed_actions`, so nothing is wrapped twice. (2) A task whose session `oom` ended always names the cap the
  backend applied: `the memory cap of 8g (mem)` when `mem` is set, `the default memory cap of 8g (mem)` when it is
  not (the route's default, so the policy key is unset). No JSON field carries it. The container driver records the
  size it passed as `--memory` beside the reason (`SessionNotes.EndOOM`), and `emu` hands it to the task runner
  through `RunOptions.OOMCap`. The macOS VM route never ends a session as `oom` (it sets no reason of that kind), so
  it has nothing to carry.
- **Compatibility:** the mark is an optional key that is absent when false, so a reader that ignores it is unaffected.
  The detail is text written once, at the end of the session; no record is reread to build it, so an older record
  keeps its text, and an `oom` end with no cap carried (an older or other backend) reads as it did: `the memory cap
  of <mem> (mem)` or `the memory cap (mem)`.
- **Reason:** marking only some branch-level actions would leave the same `import` marked in a task's result and
  unmarked per branch; the owner chose to apply the field's definition as written.
- **Rejected:** marking all four branch actions (contradicts the definition: `task_review` runs review); marking only
  `land` (import stays inconsistent); leaving the marks as they were; a new JSON field for the cap (the other limits
  are text only); recomputing the default inside the task package (it could drift from what the driver applied).

### `home_exclude` leaves directories out of the VM's stored `home.tar`; the Photos library is always left out (#422) {#D-178}

- **Decision (owner, on #422):** (1) a policy key `home_exclude`, global or in a `[repo]` table (the
  table's list replaces the global one, `[]` lists none), empty by default, lists HOME-relative directories that the
  macOS VM route leaves out of `home.tar` when the session's end writes it: the guest's tar is given the list as
  arguments (`--exclude "^dir"`, anchored at HOME, so the bytes never cross ssh and a name with a space needs no
  quoting). The directory stays in the running guest; it is neither stored nor pushed into the next guest. One an
  earlier `home.tar` holds is restored, then left out of the export, so it leaves the store at that session's end;
  removing the key does not restore it, the directory fills again as sessions use it. The container route has no
  `home.tar` and ignores the key silently (`emu policy show` prints `(macOS VM route only)`). (2) a built-in list,
  always on and not switched off by any key value, is left out through the same mechanism: `Pictures/Photos
  Library.photoslibrary`. A fresh macOS 27.2.1 base's agent HOME holds it, with a Spotlight index that contains a
  sparse file, which the store's reader refuses (`checkEntry`); without the exclusion every session end prints
  `warning: cannot measure build output of <slug>: .../home.tar: sparse entry … refused` and `emu clean --caches`
  refuses the same.
  The reader's guard stays strict. No other entry is built in: none is shown to be system-generated, per-user,
  recreated on demand and of no use to a session.
- **Validation:** an entry is a literal, clean, HOME-relative path: no empty string, absolute path, `~`, `..`, control
  or glob character (`* ? [ ] \ ^ $`, which the guest's tar would read as a pattern), and it may not be, contain or lie
  inside (case-insensitively) a path emu reads or places in HOME: the outbox, the handoff note, `work`, `.emu`,
  `Library`, the files homewatch reports (shell startup files, `.gitconfig`, `.config/git`, `.mcp.json`, the tools'
  settings, hooks, commands, agents, skills and instructions, so `.claude`, `.codex` and `.gemini` themselves) and the
  logins' links. `home_seed` destinations are not cross-checked: a seeded file is placed again at every start.
- **Reason:** a HOME of caches costs about 29 s per GB of `home.tar` at session start for many small files (about
  50 000 of 20 KiB, 1.03 GB: `tar.home` 29 to 31 s against 1.4 s without them) and nothing measurable at the end,
  against 7 to 8 s per GB, start and end together, for one large file (docs/session-start-baseline.md). An owner whose
  caches are not worth that can leave them out per repo. The host does not rely on the guest honouring the list:
  `checkEntry` still refuses sparse and oversized entries of whatever `home.tar` arrives.
- **Consequence:** `emu clean --caches` and the `--max-home` warning read the stored tar and see
  nothing of a left-out directory. A recovery export applies the repo's policy list too. The guest script is
  `session_guest.go`'s `homeTarScript`, a host-side string passed over ssh, not `provision.sh` or `agent.sh`, so the
  golden's digest does not change and no re-provision is needed. A `home.tar` already stored with the Photos library
  loses it at the next export.
- **Rejected:** excluding the language cache directories by default (every session would start with cold caches and
  download again through the registry proxy); no key at all; making the readers skip sparse entries (the guard is
  there against a tar that expands hugely); glob patterns for the key (a literal directory means one thing to the
  guest's tar and to the validation); a user switch for the built-in list.
