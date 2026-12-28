# Design decisions

Each entry records one design decision: what was decided, why, what follows from it, and the alternatives turned
down where the repo records them. Where no reason is recorded, the entry says so.

## IDs and index

Every `###` heading in this file is an entry, and each ends in a stable anchor `{#D-NNN}`.

- IDs are unique and increase in file order. They need not be contiguous: a gap is an ID handed out and not used,
  or not used yet.
- A new entry goes at the end of the file and takes a number above the highest one.
- Parallel branches take their IDs from blocks: whoever starts them (an orchestrator, or the owner) hands each
  branch its own block above the highest ID in use and above every block already handed out, and the branch uses
  its block in order. A branch that lands after one holding a higher ID keeps its numbers: its entries move up to sit
  before the first entry with a higher ID, and its IDs go into each topic line in numeric order. That is also how the
  merge conflict of two branches appending at the end resolves.
- An ID is never reused or renumbered, and an unused ID of a block stays unused. A retired entry keeps its heading,
  its ID and a note saying what replaced it.
- Code comments and docs cite an entry by its ID (`DECISIONS D-042`, with the issue number beside it where that
  helps), not by its title or a line number.

`TestDecisionsIDs` (`decisions_test.go`, run by `just check`) fails on:

- a heading without an ID;
- a repeated ID, or an ID lower than the one before it in file order (a gap passes);
- an ID missing from the index below, or an index entry for an ID that does not exist;
- a `D-NNN` cited anywhere in the repo that does not exist.

To find an entry, pick a topic below, then run `rg -nF '{#D-042}' DECISIONS.md`.

## Topics index

- **Platform routing**: D-001, D-002, D-003, D-004, D-005, D-073, D-161, D-400, D-512
- **Container sessions and state**: D-006, D-007, D-008, D-009, D-010, D-017, D-067, D-094, D-096, D-101, D-250, D-320, D-562, D-568, D-610, D-631, D-652, D-700, D-722, D-725, D-730, D-732, D-733, D-735
- **Network and egress**: D-011, D-019, D-027, D-037, D-070, D-088, D-111, D-112, D-117, D-118, D-181, D-182, D-186, D-187, D-188, D-191, D-230, D-392, D-400, D-401, D-411, D-422, D-430, D-431, D-432, D-460, D-462, D-463, D-465, D-466, D-471, D-472, D-511, D-512, D-560, D-565, D-590, D-630, D-641, D-710, D-711, D-712, D-713, D-714, D-716, D-741, D-745, D-746, D-748, D-755, D-756, D-757
- **Isolation limits and hardening**: D-012, D-020, D-028, D-046, D-090, D-092, D-093, D-098, D-147, D-153, D-155, D-166, D-174, D-360, D-370, D-391, D-392, D-393, D-401, D-405, D-411, D-460, D-462, D-463, D-466, D-470, D-476, D-512, D-565, D-579, D-701, D-720, D-721, D-722, D-730, D-736, D-747
- **Deadlines, watchers and resource limits**: D-013, D-014, D-015, D-016, D-084, D-095, D-110, D-159, D-169, D-183, D-187, D-189, D-191, D-402, D-403, D-464, D-474, D-495, D-521, D-600, D-601, D-602, D-603, D-650, D-651, D-652, D-662, D-663, D-700, D-706, D-755, D-758
- **Pinned images, tools and versions**: D-018, D-060, D-070, D-072, D-085, D-114, D-162, D-163, D-185, D-390, D-394, D-404, D-406, D-410, D-412, D-461, D-510, D-527, D-528, D-556, D-572, D-642, D-690, D-713, D-740, D-741
- **Provider keys and the key forwarder**: D-021, D-022, D-023, D-024, D-025, D-026, D-027, D-076, D-105, D-107, D-116, D-463, D-511, D-571, D-620, D-660, D-663, D-710, D-715, D-716, D-748
- **omp and shared logins**: D-025, D-057, D-106, D-107, D-113, D-661, D-715, D-717
- **MCP gateway**: D-029, D-113, D-460, D-463, D-511
- **Import, review and merge**: D-030, D-031, D-045, D-054, D-056, D-077, D-079, D-081, D-122, D-125, D-126, D-128, D-129, D-130, D-134, D-142, D-143, D-144, D-145, D-148, D-149, D-150, D-157, D-158, D-167, D-171, D-173, D-174, D-175, D-181, D-185, D-186, D-191, D-193, D-194, D-220, D-240, D-290, D-301, D-330, D-350, D-440, D-473, D-530, D-531, D-532, D-535, D-536, D-537, D-538, D-539, D-540, D-541, D-542, D-543, D-544, D-570, D-610, D-623, D-624, D-630, D-631, D-640, D-680, D-711, D-726, D-730, D-731, D-732, D-735
- **GitHub context and the outbox**: D-055, D-068, D-080, D-082, D-086, D-100, D-121, D-122, D-135, D-141, D-176, D-310, D-340, D-522, D-524, D-558, D-559, D-577, D-578
- **Policy file and its keys**: D-039, D-047, D-048, D-049, D-050, D-051, D-052, D-053, D-063, D-091, D-115, D-119, D-120, D-132, D-133, D-136, D-137, D-139, D-148, D-172, D-178, D-182, D-184, D-188, D-191, D-194, D-290, D-360, D-361, D-400, D-402, D-470, D-474, D-512, D-561, D-600, D-620, D-621, D-624, D-631, D-641, D-650, D-701, D-705, D-730, D-733, D-736, D-740, D-745, D-747, D-748
- **CLI design and unattended use**: D-034, D-035, D-036, D-064, D-065, D-066, D-109, D-114, D-131, D-137, D-139, D-140, D-146, D-149, D-153, D-154, D-156, D-157, D-165, D-190, D-192, D-193, D-194, D-260, D-270, D-300, D-320, D-441, D-442, D-467, D-520, D-521, D-535, D-539, D-540, D-545, D-546, D-551, D-555, D-556, D-562, D-567, D-569, D-573, D-574, D-575, D-576, D-603, D-621, D-622, D-623, D-640, D-726
- **Host agents and delegated tasks**: D-066, D-109, D-123, D-124, D-125, D-126, D-127, D-128, D-129, D-130, D-131, D-132, D-134, D-135, D-136, D-137, D-138, D-139, D-140, D-141, D-142, D-143, D-144, D-145, D-146, D-147, D-148, D-149, D-150, D-151, D-152, D-153, D-154, D-155, D-156, D-157, D-158, D-168, D-177, D-190, D-192, D-193, D-194, D-200, D-220, D-230, D-231, D-240, D-250, D-260, D-270, D-280, D-281, D-282, D-300, D-301, D-310, D-320, D-330, D-440, D-441, D-442, D-520, D-521, D-522, D-523, D-524, D-525, D-526, D-527, D-529, D-530, D-531, D-535, D-537, D-545, D-546, D-557, D-558, D-559, D-561, D-563, D-564, D-574, D-576, D-577, D-578, D-600, D-603, D-624, D-630, D-651, D-720
- **Code structure, build and assets**: D-032, D-033, D-037, D-038, D-097, D-143, D-160, D-161, D-200, D-550
- **Release, backup and scheduling**: D-040, D-041, D-044, D-095, D-104, D-127, D-136, D-138, D-162, D-163, D-179, D-180, D-390, D-528, D-550, D-651, D-750, D-751, D-752
- **macOS VM driver**: D-003, D-043, D-058, D-069, D-073, D-087, D-103, D-112, D-164, D-166, D-169, D-170, D-172, D-178, D-184, D-186, D-188, D-189, D-191, D-370, D-380, D-381, D-382, D-383, D-384, D-390, D-391, D-392, D-393, D-394, D-400, D-401, D-402, D-403, D-404, D-405, D-406, D-410, D-411, D-412, D-413, D-460, D-461, D-462, D-463, D-464, D-465, D-466, D-467, D-470, D-471, D-472, D-473, D-474, D-475, D-476, D-500, D-510, D-511, D-529, D-560, D-562, D-565, D-575, D-579, D-590, D-601, D-650, D-651, D-680, D-700, D-705, D-706, D-725, D-732, D-733, D-735, D-746, D-747, D-755, D-757, D-758
- **macOS VM golden image**: D-059, D-060, D-061, D-062, D-074, D-075, D-089, D-102, D-108, D-165, D-185, D-566, D-690, D-691
- **macOS VM session security**: D-023, D-078, D-083, D-084, D-088, D-565, D-590
- **Testing**: D-042, D-071, D-076, D-097, D-099, D-159, D-187, D-422, D-495, D-756

## Platform routing

### Linux containers for Linux stacks, a macOS VM for Apple repos {#D-001}

- **Decision:** emu routes each repo by platform. Rust, Go, TypeScript, Elixir and Python repos run in Linux
  containers. A repo with a tracked `Package.swift`, `*.xcodeproj`, `*.xcworkspace` or XcodeGen `project.yml` runs in
  a macOS virtual machine (VM) created for each session.
- **Reason:** Linux containers cannot build for macOS, iOS or watchOS (docs/apple.md).
- **Consequence:**
  - `emu run` never falls back to running on the host.
  - `--force-linux` overrides detection for one run.
  - The repo-only policy key `route = "container" | "macos"` overrides detection for every run. It exists for mixed
    repos such as emu itself (Go plus `vm/Package.swift`).
  - Precedence is flag, then key, then detection. One function, `Registry.For`, applies it, so a repo's workspace
    never splits across routes.
  - Apple sessions need `emu vm install` (once, with sudo) and a golden image.
- **Rejected:** Running Apple repos in Linux containers, which cannot build them.

### Apple repo detection from tracked files {#D-002}

- **Decision:** A repo counts as an Apple repo if its tracked files, up to two path levels deep, include one of the
  markers above. `project.yml` files from other tools do not match.
- **Reason:** Generic `project.yml` files from other tools must not route a repo to the VM (#36).

### Per-session macOS VM as the Apple-route boundary (#62) {#D-003}

- **Decision:** The Apple route runs each session in its own macOS VM. emu drives Apple's Virtualization.framework
  directly, without Tart.
  - Each session clones a golden image (the prepared base VM) with APFS `clonefile`.
  - The session runs as an unprivileged guest user, `agent`. The guest's admin account is used only to provision the
    image.
  - Workspaces move in and out as git bundles and tarballs, not virtiofs shares.
  - Golden images can be rebuilt and are not backed up. They live in the directory the global policy's `vm_dir` names.
- **Reason:** A VM keeps simulators and launchd jobs inside the guest. It needs no host user, no sudoers rule for the
  agent, no permanent pf anchor, no LaunchDaemon and no shared `~/Library`. Measurements on #62 (M4 Max, 4 vCPU and
  16 GB per VM, macOS 27.2.1, Xcode 27.2):
  - Clone: 0.1 s and 0 MiB.
  - Cold boot to SSH: `ssh.wait` 7.3 s plus `boot` 8.6 s
    ([session-start-baseline.md](docs/measurements/session-start-baseline.md)).
  - Clean iOS build: 98.0 s in the guest against 38.3 s on the host, or 75.4 s on the host with `-jobs 4` to match the
    guest's 4 vCPUs (about 1.3x slower like-for-like).
  - Disk: the golden image is 47 GB allocated. Each session starts at 0 MiB and grew 3-7 GiB after build, test and
    save.
- **Consequence:**
  - At most 2 macOS VMs run at once. A third session is queued or refused with a clear message, with no fallback to
    another route. Each VM uses about 19-26 GiB of host memory.
  - Workspaces move as single files because virtiofs is unreliable for large trees: `ditto` hit ELOOP on symlinks,
    and `tar` stopped at ENFILE after 34,871 of 167,226 files.
  - Guest test runs need ad-hoc signing. `CODE_SIGNING_ALLOWED=NO` strips entitlements, and the app host crashes with
    0 tests run. The guest needs no Apple ID or signing identity. Calls that need real CloudKit or iCloud still run on
    the host.
  - A host pf anchor isolates the guest's network (verified with the llm and dev profiles in the spike). The guest
    needs no DNS, since the NAT resolver answers nothing. It reaches the host proxy by IP at 192.168.64.1:3128, and pf
    redirects that, per guest address, to the llm (3128) or dev (3130) listener.
  - Everything else from the guest is blocked: DNS, ICMP, direct internet and every other host port. Without the
    rule, the guest reaches the host's sshd over IPv4 and IPv6. All IPv6 arriving on `bridge100` is dropped. This
    enforces `--net` per session.
  - The 2 perf-budget tests fail in the guest, whose disk flush is 1.7-2.7x slower than the host's. They pass on the
    host, and the guest run skips them. `StoreRecoveryCoordinatorTests` salvage is intermittent (a flake in the app's
    tests, not emu's). The iPhone UI plan passed 64 of about 83 cases with 0 failures before its 60-minute cap; a
    complete run needs a quiet window.
  - The guest user needs only the account, an SSH key with membership in `com.apple.access_ssh`, and its own
    simulator device. Golden provisioning must set `chmod 700` on the admin home, because the agent's `staff` group
    can list it otherwise. It must also drop the host network's DHCP search domain.
  - Not shown in the spike: guest-to-guest traffic inside the subnet (bridged at layer 2, may bypass pf) and a
    complete UI run.
  - #42, #43, #58 and the Apple half of #45 do not apply on the VM route.
- **Rejected:**
  - A dedicated macOS user on the host, confined by Seatbelt and pf. Its gaps are permanent: simulator and launchd
    processes run outside Seatbelt, DNS and ICMP can carry data out, `~/Library` is shared, and the host is changed.
  - A VM as opt-in only: two backends to maintain.
  - More testing before deciding: the pf, DNS and test-triage results already support the decision.
  - Tart (FSL-1.1-ALv2) and Lima (macOS guests since 2.1) for the VM layer (#104). Lima's macOS guests are
    experimental (no display-off, no custom CA certificates). Neither tool provides the per-guest pf profile, the stop
    when the parent dies, or the self-check the route needs, so `emu-vm` would remain. Tart would cover only the golden
    image, clone, run and save.

### `codex --no-daemon` on every route {#D-004}

- **Decision:** `emu run codex` passes `--no-daemon` on every route (`ToolArgs`, `internal/driver/run.go`).
- **Reason:** The daemon copies the image's own 300 MB codex binary plus a 71 MB helper into the repo's HOME, once per
  repo: 426 MB, byte-identical to the image's binary (#6, #19).
- **Consequence:** Codex runs in-process everywhere. A HOME that already holds a daemon copy keeps it until the HOME
  volume is removed (`emu rm`) or `~/.codex/packages` is deleted from inside a session.

## Container route

### Docker as the only container backend (#104, #105) {#D-005}

- **Decision (owner, on #105):** The container route has one backend: Docker. A kernel per session waits for the
  engine-VM epic (#127, D-012).
- **Reason:** The Docker route already has what made Docker Sandboxes (`sbx`) attractive: provider keys held outside
  the session by a per-session key forwarder (#124), CPU and memory caps, default-deny egress through Squid, an
  isolated gateway (#150) and the session watcher (#138-#141). The macOS VM route needs Squid in any case.
- **Consequence:** All Docker-route sessions share Docker Desktop's kernel until #127 lands (D-012). emu needs no Docker
  account.
- **Rejected:** Docker Sandboxes (`sbx`) as the container backend (#104, #105). Its one advantage over Docker is a
  microVM kernel per session. Against it:
  - `emu run` took 8.1 s per session on sbx against 3.0 s on Docker
    ([session-start-baseline.md](docs/measurements/session-start-baseline.md)).
  - sbx requires a Docker account (`sbx login`), and two container backends would both need maintaining.
  - sbx's settings and global network policy are per host user. emu's lockdown (SSH agent forwarding and browser off,
    a deny-all global policy) would govern every sandbox on the host.
  - Local sandboxes outlive a killed client, so the deadline reaper and disk floor would still be needed.
  - `sbx --clone` mounts the host repo read-only, exposing untracked files and every branch, so the workspace would
    have to be seeded through `sbx cp`.
  - sbx cannot hold `ANTHROPIC_AUTH_TOKEN`: its secrets have no header choice (#114).
  - The guest has no memory or pids cgroup for the session, so the out-of-memory message, process cap and sizes would
    need guest-side workarounds.
  - A status probe that booted the sandbox again cost each session about 0.4 s, and `verify` in a throwaway sandbox
    cost about 4 s per branch.
- **Rejected:** Apple's `container` (Apache-2.0, a VM per container, no account). Its `--internal` networks still route
  any outbound TCP through NAT (apple/container#2062, open at 1.7.1; fix PR #2509 unmerged), and they can reach the host
  gateway (#1320, open). Egress would depend on emu's own pf anchor, as on the VM route, and it has no proxy that holds
  keys.
- **Superseded in part (#112, D-512):** on macOS there is no container backend: the Linux route runs each session in a
  Linux VM of its own, so no session shares a kernel with another or with Docker Desktop's containers. Docker stays the
  container backend of a Linux host.

### Clone in a volume, not a bind mount of the repo {#D-006}

- **Decision:** The repo is never mounted. The agent works on a clone seeded from a `git bundle` into the volume
  `emu-ws-<repo>-<hash>`.
- **Reason:** Host files are never exposed to the session (docs/concepts.md, "Host files never exposed").
- **Consequence:**
  - Uncommitted host changes are not cloned. Newer host commits arrive through `emu sync`, and work comes back only
    through `emu import`.
  - Host paths mounted into a container are read-only: the staging directories of the seed bundle, the include and
    context tars, the home_seed refresh and the GitHub context, and the siblings copy in the session.
  - No container gets a writable host path. The export bundle leaves over stdout (D-007).
- **Rejected:** Bind-mounting the repo, which docs/concepts.md's "not mounted" rule excludes.

### Helper containers carry the session's caps {#D-007}

- **Decision:** Every helper container (seed, include, context, export, status, size, clean, sync, outbox,
  home_seed) runs with the session's limits:
  - `--init`, `--memory`/`--memory-swap` 6g, `--cpus 2`, `--pids-limit 512`, and labels `emu=1` and `emu.deadline`.
  - A host-side 10 minute limit (`helperTimeout`). At the limit the host stops the container and the command fails
    saying so.
  - No writable host path. Export writes its bundle to the container's stdout, and the host saves it through a writer
    that stops at the limit.
  - The helper scripts set `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null` beside the hooks and fsmonitor
    settings.
- **Reason:** Helpers run git on a workspace whose `.git/config` and `.gitattributes` the session wrote, so a clean
  filter runs there. The limits are the control, as for a session. `--ulimit fsize` bounds one file, not the host
  directory's total.
- **Consequence:**
  - The deadline label is the limit plus a grace minute, so the host stops the helper first. `emu reap` is the backstop
    if `emu` died.
  - Helpers carry no slug label, because `emu import` reads that label as "a session runs here".
  - The 10 minutes is a proposal, not measured on a large repo's seed or export.
  - The macOS VM route's export command redirects the script's stdout into the guest bundle file.
  - A helper's stderr reaches the owner's terminal only through `sys.Sanitize`, a line at a time. A line over 8 KiB is
    cut with `[cut by emu]`.
  - A helper's stdout is held up to a limit per helper: 64 bytes for size, 1 MiB for the home_seed placed-file list,
    4 MiB for the HOME manifest, 32 MiB for the status probe, and the outbox and handoff caps. Past the limit the host
    stops the container, and the result is unknown or failed (#345).
- **Rejected:** Disabling filters by name (not enumerable); keeping the `/out` mount with a quota.

### One bundle ref per seed {#D-008}

- **Decision:** The bundle holds one ref: the host's checked-out branch (`HEAD` when detached), or `--branch NAME`.
  `sync` fetches the same ref into `refs/host/<branch>`. The one exception is opt-in: a repo whose policy sets `base`
  also gets that branch, as `refs/remotes/origin/<base>` only (see "Opt-in per-repo `base` ref").
- **Reason:** Seeding all branches and tags would expose every private branch and enlarge bundles (#29).
- **Consequence:** `--branch` applies only to the first run or `--fresh`; `--fresh` discards the workspace and its
  unimported work.
- **Amended (#470, owner):** the bundle also holds the tags `git tag --merged` reports for the seeded refs. `emu sync`
  and the import's verify run get them the same way. They add no commit, so a private branch stays private, but their
  names and annotated messages reach the session. A tag on an unrelated branch stays out. There is no opt-out key. D-610
  says how export leaves them out.
- **Amended (#451, owner):** on request the ref holds a temporary commit of the host's uncommitted changes on top of the
  branch (D-730).
- **Amended (#471, owner):** the bundle also holds the commits that the seeded trees' submodules are recorded at (D-732).
- **Amended (#448):** the policy key `seed_depth` cuts the history the bundle holds (D-733).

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
- **Reason:** With one shared internal network, sessions on different repos could reach each other's listening
  services (#27, #45).
- **Consequence:** `emu reap` removes networks left by a killed `emu run`. Only the proxy is reachable from outside the
  network.
- **Isolated gateway (#150):** The network is created with `-o com.docker.network.bridge.gateway_mode_ipv4=isolated`.
  Without the option, the network's `.1` gateway address lives in the VM's root namespace. With it, the bridge has no
  address there, so a session cannot reach services listening there.
  - IPv6 is not enabled on these networks, so no `gateway_mode_ipv6` option is set. Add it if that changes.
  - Checked on a real session (Docker 29.9.3): `docker network inspect` shows `gateway_mode_ipv4` as `isolated`,
    `/proc/net/route` has no default route, a connection to the network's `.1` address on port 80 fails, a direct
    request to 1.1.1.1 fails, and `curl https://api.anthropic.com` through Squid returns an HTTP code (404 for the bare
    URL).
  - Docker Desktop updates can change `--internal` and gateway-mode behaviour, so rerun `just integration` after each
    update.
- **Start-time self-check and verified version (#198):** Before the tool starts, `emu run` runs a short script in a
  helper container on the session's network (session image and hardening, no volumes, no proxy variables). Any failure
  refuses the session, as on the VM route. The script checks that:
  - direct TCP to 1.1.1.1 fails, and an external DNS lookup fails;
  - the network's `.1` address answers on no port tried;
  - the other profile's listener and the `keys` listener do not serve the session;
  - each CONNECT through the session's own listener gets the status its profile and class call for (#186): its
    vendor's API host 200, or 403 with a held key while another host of its list gets 200; every other vendor's API
    host 403; `github.com` 200 on `dev`, 403 on `llm`.

  The VM route's guest check makes the same per-host CONNECTs through its tunnel. Nothing is cached.

  After a full passing run, `just integration` writes the Docker server version and asset digest to
  `$EMU_STATE/verified.json`. `emu run` (through `emu doctor`'s checks) notes `Docker <v> has not been through just
  integration` when the version differs or none is recorded. No minimum Docker version is required.

  Cost of the check on Docker 29.10.1 (`emu run shell --net llm|dev -- true`, three runs each): `llm` 0.22-0.43 s,
  `dev` 0.75-1.29 s (`dev` adds the `github.com` CONNECT that succeeds). The first run of each was the slowest.
- **Amended (#159):** the container route's check tells an allowed host the proxy could not reach from a confinement
  failure, as the VM routes' does (D-466, #152). An allowed host whose CONNECT gets 503 is an upstream failure: the
  script prints a `self-check UPSTREAM:` line naming the host and exits 3 when no other check failed, and the session
  is refused with a message that names the host's network or the site and says to check the connection and start
  again, not that the network is not confined. Any other mismatch is a confinement failure and exits 1, which wins when
  both occur. Only 503 counts, and only for a host that is allowed: a refused CONNECT is answered at once.
  - Squid here goes out directly, so its own failure to look the host up or connect to it is the status, 503 (not the
    VM route's 502). With the pinned Squid and the rendered configuration, an allowed host's CONNECT got 503 in 0.0 s
    from a proxy with no route out (an `--internal` network only), 503 after 12 s from one whose resolver never
    answered, and 503 after 61 s from one whose name resolved to an address that never answered. The helper's wait
    for a status line is still 8 s, so the last two stay as they were, no answer and a confinement failure.
  - No offline Linux host was tried.

### Dedicated engine VM for emu (!D) {#D-012}

- **Decision (deferred):** Move emu's engine (sessions plus Squid) into its own Lima or Colima VM (VZ backend, no host
  mounts), reached by a docker context. A kernel escape from a session would then land in a VM that holds only emu's
  containers. The spike, backend and heavy-workload verification tasks (#152, #153, #154) wait on the triggers below.
  The isolated gateway (D-011) does not depend on this entry and is in place.
- **Reason:** All Docker-route sessions share Docker Desktop's single Linux kernel with Squid and every other container
  on the host, such as a CI runner or development databases. By default Docker Desktop shares `/Users`, `/Volumes`,
  `/private`, `/tmp` and `/var/folders` with that VM. A kernel escape from a session (no added capabilities, default
  seccomp, uid 1000) would therefore reach those containers' credentials and data and the host's files (epic #127).
  On a personal plan, Docker Desktop offers no stronger runtime.
- **Deferred because:** It costs a second VM (RAM and disk, with Squid moving) and changes the install. The keys and
  crash-gap epics reduce more risk per day.
- **Un-defer when:** any of these happens:
  - a kernel or runc advisory affects the pinned Docker Desktop kernel or runc with a container-escape path;
  - the in-session Docker epic is wanted (#78 is its precondition);
  - a container sharing Docker Desktop's VM gains credentials worth isolating beyond today's.
- **Rejected:** on Docker Desktop (personal plan):
  - ECI (Enhanced Container Isolation) needs a Business subscription.
  - Kata Containers need KVM, which the VM does not have.
  - Sysbox is not installable.
  - userns-remap conflicts with the containerd image store.
  - gVisor inside Docker Desktop's VM is unsupported.
  - AppArmor is absent from the VM.
- **Non-goals:** a VM per repo or per session (that is the macOS VM route, #62); Apple `container` (its issue #2062 was
  open at 1.7.1).
- **Consequence:** Until a trigger fires, the shared-kernel exposure stands, and docs/concepts.md states it (Limits and
  notes). If the engine moves, Squid moves with it, but its rules do not change (#23). The keys forwarder image and
  sidecar would have to run unchanged on the engine VM, and the crash-gap watcher and reap would have to work on the
  VM's docker context.
- **Amended (#57):** the repo-only keys `docker` and `verify_docker` (D-360) refuse every session and verify run that
  turns them on until this engine VM exists, which the owner made in-session Docker's precondition (#44).
- **Amended (#58, #62):** un-deferred for Docker-backed tests (#44). The spike (#58) ran the engine VM on Lima and
  passed; the backend is built by extending emu's own VM driver, `emu-vm`, not on Lima or Colima (D-370).
- **Amended (#110):** the Linux VM route's Squid, key forwarders, MCP gateways and Go module proxy run in a proxy VM
  of each instance's own, with the same rendered rules (D-460).
- **Amended (#111):** the engine for a repo's `docker` key is a rootless engine of the agent's own in the session's own
  Linux VM (D-470), on the Linux VM route only; the container route keeps refusing it.
- **Superseded (#112, D-512):** emu on macOS no longer uses Docker Desktop: sessions, the proxy and the image builds
  run in emu's own Linux VMs (a VM per session, D-400; the proxy VM, D-460; the build VM).
- **Amended (#445):** gVisor was rejected for Docker Desktop's VM. On a Linux host the owner can name a runtime that the
  host's daemon has (D-736).

### Container deadline enforced by a LaunchAgent {#D-013}

- **Decision:** `emu run` records `emu.deadline` as a container label. The LaunchAgent `com.emu.reap` runs `emu reap`
  every 10 seconds and stops overdue containers.
- **Reason:** Without it, a killed `emu run` leaves a `--rm` container running with no deadline (#22).
- **Consequence:** `just install` loads the agent. When `emu run` is killed, the session's watcher (D-014) keeps the
  deadline and floor. The reaper is the backstop: it stops an overdue container within about 20 seconds of its
  deadline, and matters only if the watcher is gone too.
- **No supervisor:** The per-session watcher and this reaper are the enforcement design. A single long-lived supervisor
  owning session lifecycle (#64) is not planned. Revisit it if the engine-VM or in-session Docker epics (#127, #128)
  are un-deferred, since they add per-session components to manage (owner decision).
- **Amended (#110):** the Linux VM route's proxy VM has a supervisor (D-464). It owns that VM alone, not any session's
  lifecycle; the watcher and the reaper stay the sessions' enforcement.
- **Amended (#308):** `emu run`'s own timer runs to the label's deadline, and the deadline is set after the image
  builds, so the reaper cannot reach it early.

### Session watcher takes over enforcement when emu run dies (#138-#141) {#D-014}

- **Decision:** `emu run` starts a detached `emu watch` process for each session. It runs in its own session and
  appends its stderr to `~/Library/Logs/emu-watch.log`.
  - The watcher checks that the `emu run` pid's start time matches the one `emu run` recorded, then waits on a kqueue
    `NOTE_EXIT` for that pid. If the pid is already gone when the watcher starts, it takes over at once.
  - A per-session `flock` keeps one watcher per session.
  - When `emu run` exits, the watcher takes over until the session container ends. It enforces the deadline (stop, as
    `emu reap` does) and the `--min-free` floor (1-second poll, then kill, retried until a kill lands).
  - Then it removes the session's `emu.session` sidecars and its network.
- **Reason:** With the reaper alone, the deadline can be up to about 40 seconds late after a SIGKILL of `emu run`. The
  floor is polled only every 30 seconds, so a fast write could fill a shared disk (about 18 GB at 600 MB/s). The
  watcher closes that gap without a long-lived supervisor.
- **Rejected:** A container health-check: it cannot enforce anything after its own container stops, and it has no
  host-side access to the disk floor. A warden process, or the long-lived supervisor of #64: one more component, with
  its own lifecycle, restart story and attack surface, for a gap the watcher already closes.
- **Consequence:** A killed `emu run` does not end the session early; it only loses its own timer. The integration
  tests (#141) assert that, after a SIGKILL of `emu run` with the reaper never run, the container stops within 3
  seconds of its deadline and is killed within 3 seconds of the disk crossing the floor. Killing the whole process
  tree, or pid reuse that defeats the start-time check, falls back to the reaper.
- **Measured (#142, quiet box, CI runner stopped, Docker route):**
  - Deadline: after `kill -9` of `emu run`, the container was gone 0.78 s after its `emu.deadline` (label resolution
    1 s; criterion 13 s).
  - Floor: a `dd` fill with the floor 5 GiB below free space overshot the floor by 3,091,904 KB (2.95 GiB). The poll
    saw the crossing about 1.7 s after the kill, but the container stayed up about 8.8 s longer and the write went on.
  - That delay is Docker's, not the watcher's. With no emu involved, `docker kill` of a container writing at full
    speed took 7.2 s to return (`docker pause` 7.3 s, `docker rm -f` 17.7 s, `docker stop -t 0` 30 s), so no other
    stop is faster. The overshoot is bounded by write rate times that delay: about 3 GB on this machine, against a
    criterion of 3 GiB (#255).
  - On a Linux host with a 150 MB/s disk (nested Docker 29.10.2), a session that had just written 640 MiB through the
    page cache got its kill 0.5 s after the crossing and ended 4.2 s after the kill, the time that disk needs for
    640 MiB. The floor's integration test therefore writes with `oflag=dsync`, so that its 3 seconds time the watcher
    and not the disk (#270).
  - One `emu reap` takes 0.10 s real and 0.08 s CPU (0.04 user + 0.04 sys; #256). Almost all of it is the
    `docker version` daemon liveness probe in `NeedDocker`.
- **Amended (#336):** `emu run` ends the watcher only when the session container is gone. When it cannot remove it, as
  after a Docker restart, it says so and leaves the watcher to take over.

### Free-space floor on the session's disk {#D-015}

- **Decision:** `emu run` refuses to start below `--min-free` (default 10g) on the disk the session writes to. A
  1-second poll kills the session when free space drops below the floor.
- **Reason:** Volumes and the agent's home have no size limit, so one runaway write could fill the disk (#17, commit
  bf46f07).
- **Consequence:** A fast write overshoots the floor by what it writes before the kill lands. Docker's own stop calls
  stall for seconds while the VM's disk is saturated, so a full-speed write overshoots by up to about 3 GB (#255,
  D-014). This is documented. Writes are not throttled, and a projected breach does not stop the session (owner
  decision). `emu import` refuses bundles larger than half the free space above 10g.
- **Enforcement outside `emu run`:** Container sessions carry the floor as label `emu.minfree`, and `emu reap` stops
  those whose floor is above Docker's free space (#56). The macOS route has no such backstop.
- **Unmeasured space counts as a breach (#197):** emu warns about failed readings for 30 seconds, then treats them as
  below the floor (`free space unmeasured for 30s`), and `emu run` and `emu watch` kill the session.
  - The container probe runs `df` in the proxy. When that fails, it runs `df` in a network-less helper that mounts
    `emu-proxy-log` read-only. Every probe, stop and kill has a timeout.
  - `emu reap` stops sessions past their deadline before it measures. It keeps no memory between runs, so it stops
    floored sessions when neither probe answers.
  - The macOS route's poll of `vm_dir`'s volume uses the same rule and stops the VM after 30 seconds of failed readings.
  - `emu down` and `emu reload` report the live sessions and keep working.

  Rejected: refusing `down`/`reload` while sessions are live (the owner's restart must stay possible); a persisted
  failure counter for `emu reap` (state for a case the helper fallback already narrows).
- **Amended (#440):** a start needs 4 GiB above the floor for each live session and the new one (D-602). Running
  sessions keep the floor as it is.

### Build output size: warn, never delete {#D-016}

- **Decision:** `emu run` warns at session start when a repo's build output and HOME caches exceed `--max-build`
  (default 5g). Nothing is deleted or refused automatically.
- **Reason:** Audited workspaces were 0.5-4 GB, and the `--min-free` floor already bounds the disk. Automatic cleaning
  or refusing would act on the user's data silently (#9).
- **Consequence:** `emu clean` stays the way to reclaim space. On the Apple route, the simulator device set and
  SwiftPM's config, security and mirrors settings stay shared between repos, and the docs say so. Moving SwiftPM under
  HOME waits for a real Xcode build that confirms the shims.
- **Amended (#421):** on the macOS VM route, build output is measured at session end (D-170), so the warning comes
  then. The container route warns at session start.

### Workspace lifecycle commands {#D-017}

- **Decision:** `emu ls`, `rm` and `gc` manage workspaces on every route. `rm` and `gc --delete` refuse workspaces that
  hold unimported work unless `--force` is given.
- **Reason:** Workspaces and HOMEs grow without bound and could otherwise be deleted with unimported work in them (#7).
- **Consequence:** A moved repo gets a new slug and shows as `unknown (repo moved or deleted)`.

### Pinned images and CLIs {#D-018}

- **Decision:** Every image and agent CLI is pinned.
  - Base images are pinned `tag@sha256:digest`.
  - The agent CLIs are locked in `image/clis/package.json` and `package-lock.json` (the whole tree, with integrity
    hashes) and installed with `npm ci --omit=dev --ignore-scripts`. Only `@anthropic-ai/claude-code` runs its
    postinstall, through `npm rebuild`, because it places the native binary.
  - Hex and rebar3 are pinned by version (rebar3 also by sha512).
  - The macOS VM golden installs the CLIs from the same lock with the same two commands, as the unprivileged
    `_emu-build` account (#201). `agentCLIs` names them, and a test checks it against the lock.
- **Reason:** #24 asks for images and CLIs pinned by digest and version. #204: top-level pins alone leave the
  transitive tree to resolve at build time, with install scripts running as root on an open network.
  docs/reference/pins.md ("Updating pins") states that nothing changes on a rebuild until a pin is edited.
- **Consequence:** A rebuild or `up` picks up no image or CLI change until a pin is edited. `just pins` lists the pins
  that are behind, and `just audit` scans the lock. A CLI bump regenerates the lock, and its diff is reviewed.
- **Rejected / deferred:** Installing the CLIs from upstream release binaries (not every CLI publishes one; deferred).
- **Amended (#240, D-556):** one exception to "no CLI change until a pin is edited": an owner who matches a host CLI's
  version on `emu run` gets a per-host override whose lock is generated in the build environment at that time and
  shown, not reviewed and committed. The install is still `npm ci --omit=dev --ignore-scripts` from a lock with
  integrity hashes, with only claude-code's postinstall run. The golden takes `agentCLIs`' versions from the
  package.json in use, override included; the test keeps checking `agentCLIs` against the embedded lock.

### Hostname allowlist via Squid, with no TLS inspection {#D-019}

- **Decision:** Egress is limited to the Squid proxy. CONNECT goes to port 443 and only to allowlisted hostnames
  (`dstdomain -n`). There are two profiles, `llm` and `dev`; `dev` adds `proxy/allow-dev.txt`. Within each profile, a
  session gets only its own tool's vendor list (`proxy/allow-llm-<tool>.txt`, #186) and the owner's `allow_llm` and
  `allow_dev`.
- **Reason:** Hostname-level control without TLS interception (docs/concepts.md). Reverse DNS lets IP addresses match
  names, so `-n` turns it off (#44).
- **Consequence:** The allowlist limits destinations, not accounts: an agent can upload to any allowed host with an
  attacker-supplied token.
  - Maintainer decision (#23): document this, keep `dev` as the default, recommend `--net llm` for repos exposed to
    untrusted content, and do not add SSL-bump.
  - On the Docker route a session's own provider key never enters the session. It sits in the key forwarder (D-022),
    so this channel cannot carry that key out. Subscription and OAuth logins in HOME still can be carried out.
  - Per-tool egress (#186) narrows the channel. A session reaches only its own vendor's hosts, and with a held key not
    the provider's API host, so the session cannot spend an attacker-supplied API key there.
- **Amended (#338):** every `http_access allow` rule ends in `!private_dst !private_dst6`, and no rule before the
  allows uses a `dst` ACL. Squid resolves a name to evaluate `dst`. A standalone refusal would therefore send every
  requested name, listed or not, to the proxy's resolver, which has external DNS, and a session could send data out in
  the name's labels. With this order, only a name already on the source's list is looked up, and one that resolves to
  a private address is still refused. `TestSquidConfDstOnlyAfterAllowlist` pins the order.
- **Amended (#442):** `dev` no longer adds GitHub. Sessions read it through the registry proxy, which forwards no push
  (D-710). `dev` stays the default.
- **Amended (#478):** a repo's `dev` sessions also reach the hosts of the presets its `allow_presets` names (D-745).

### No credentials and no git remote in the workspace {#D-020}

- **Decision:** Sessions get no `~/.ssh`, agent socket, Keychain or host environment. The seeded clone has its `origin`
  removed.
- **Reason:** Not stated in the code or issues; docs/concepts.md lists "No credentials" as a model property.
- **Consequence:** The clone cannot push to the host's remotes with host credentials. It can still push with a token an
  agent obtains inside the session (D-019).

### Each tool receives only its own provider keys {#D-021}

- **Decision:** A session receives only its own tool's variables from the env file (docs/reference/logging-in.md,
  "Logging in"):
  - claude: `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN`;
  - codex: `OPENAI_API_KEY`;
  - gemini: `GEMINI_API_KEY` and `NO_BROWSER`;
  - shell: none.
- **Reason:** One session should not see another tool's keys (#47).
- **Consequence:** Env files must be mode 600 or 400. On the Docker and macOS VM routes the session's key forwarder
  holds the key, and the session sees only the placeholder `emu-proxy-held`.

### Provider keys held in a per-session key forwarder (#124, supersedes #106) {#D-022}

- **Decision:** On the Docker route, a session whose tool has a provider key in the env file gets a key forwarder. The
  forwarder, `emu-keyproxy`, is a small Go reverse proxy in its own container (`<session>-keys`) on the session's
  `--internal` network. `emu run` starts it and labels it `emu.session`.
  - It receives the key on stdin at session start (command-sourced keys included, #107) and keeps it in memory only.
  - It forwards to one fixed provider host through Squid's `keys` listener, from its own second network (#186).
  - It allows only listed paths and methods: another path gets 403, another method 405. It applies the header, beta
    and body policy of #185 (D-026).
  - It forwards only the route's allowlisted headers, so the client's credentials are always dropped. It refuses
    Gemini's `?key=` query parameter. Its logs, labels and arguments never contain the key.
  - `emu reap` and `emu watch` remove a forwarder whose session is gone.

  Instead of the key, the session container gets the placeholder `emu-proxy-held` and the tool's base-URL setting:
  - Claude: `ANTHROPIC_BASE_URL` with `ANTHROPIC_AUTH_TOKEN`. A key that came from `ANTHROPIC_AUTH_TOKEN` goes upstream
    as a bearer token, and one from `ANTHROPIC_API_KEY` as `X-Api-Key`.
  - Gemini: `GOOGLE_GEMINI_BASE_URL`, placeholder `GEMINI_API_KEY`, and
    `GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json`. That file selects api-key auth and nothing else
    (gemini-cli 0.71.1 rejects its gateway type under `-p`; folder trust is D-028).
  - Codex: `-c openai_base_url=...` on its command line, plus placeholder `OPENAI_API_KEY`. Codex's Responses WebSocket
    is refused (#185), and its HTTPS fallback goes through the forwarder.
- **Reason:** A prompt-injected agent can read a key in the session's environment (`docker run -e NAME`) and send it
  to any allowlisted host. A key held outside the session can only be spent on plain inference while the session runs.
  A path allowlist alone does not ensure that: the inference endpoints accept fields that make the provider's servers
  fetch URLs, search the web, run code, connect to remote MCP servers and keep stored objects (#185).
- **Live check (#185 task 1), Anthropic:** run through the host `emu-keyproxy` with the owner's Claude subscription
  token, going out through the `keys` listener.
  - With `--provider-tools web_fetch`, a `web_fetch_20250910` request for `https://example.com/` came back 200 with a
    `web_fetch_tool_result` holding the page's text ("Example Domain"). Anthropic's servers fetched a URL the caller
    named, so the refused fields are a real channel.
  - Without the opt-in, the same request was refused 403 (`the anthropic-beta "web-fetch-2025-09-10" is not
    forwarded`; without the beta header, `the provider-side tool web_fetch ... is not forwarded`). So were
    `mcp_servers` and a `file_id` source.
  - `TRACE`, `OPTIONS`, `GET` and `PUT` on `/v1/messages` got 405; a plain turn got 200. Log lines held only method,
    path and status.
  - A held-token `emu run claude --net llm` answered on both routes.
  - OpenAI and Gemini were not run (no key or login on the host). For them the refused fields rest on the providers'
    public API documentation, and the filter ships for both regardless.
- **Live check (#180), ChatGPT through omp:** one host `emu login add omp` (ChatGPT Plus). `emu run omp --net llm --
  --provider openai-codex -p 'Reply with exactly: pong'` answered `pong` in two repos on the container route (base
  image and an extension image) and on the macOS VM route. The forwarder held the login, and the session held none.
  The ChatGPT backend accepted the forwarded requests with only the account headers, their bodies passed the OpenAI
  body policy, and `emu denied` showed no denial from those sessions.
- **Consequence:**
  - The key can be spent but not read. For the session's lifetime (and until reap after a crash) the forwarder will
    answer any allowed request with it, so hard provider spend caps (#129) are a prerequisite for every key emu holds.
  - Subscription and OAuth logins stay in HOME and are not covered.
  - Clients that ignore the base-URL setting get no key and fail visibly.
  - A new CLI endpoint outside the path allowlist fails with 403 until the allowlist is extended from observed
    traffic. Review it on each CLI pin bump.
  - The macOS VM route runs the same forwarder on the host (D-023, #137).
  - End-to-end verification with real keys is pending (#135).
- **Reused from #106:** where each key sits; the residual-risk text (key spendable, data still sendable to the
  provider, other channels open); the credential headers to strip and add per provider, refusing Gemini's `?key=`; the
  places a key must not land (proxy dir, inspect/env/labels, logs, core dumps); the placeholder `emu-proxy-held`;
  subscription logins not covered; keys resolved at session start, never on disk; the acceptance checks
  (`/proc/*/environ`, a grep of the volumes).
- **Amended (query):** beside `?key=`, Google takes `$key`, a project (`$userProject`) and a content type (`$ct`) in
  the query, so a Gemini request may carry only `alt=sse`, the one parameter a pinned CLI was seen to send.
- **Dropped from #106:** TLS interception of any kind (#23 stands): the CA and its rotation, the bump listeners, the
  `squid-openssl` image and the per-tool pool split.
- **Rejected:** (B) Squid bump, the interception design of #106: adding SSL-bump to Squid for the provider hosts. It
  needs a CA the session must trust, a Squid build with OpenSSL, and per-host certificate handling, and it widens what a
  Squid bug exposes. A plain reverse proxy that the CLIs address by base URL needs none of that.
- **Rejected:** (D) LiteLLM: an off-the-shelf LLM gateway would be a large dependency on the key path. LiteLLM in
  particular has a published advisory, GHSA-5mg7-485q-xm76. Holding every key in it would add attack surface where a
  few hundred lines of standard-library Go suffice.

### The macOS VM route's key forwarder runs on the host behind a Unix socket (#137) {#D-023}

- **Decision:** A macOS VM session whose tool has a provider key in the env file runs `emu-keyproxy` as a host
  process, in its own process group. `just build` builds it beside `emu`. It uses the same forwardings table,
  placeholders and base-URL settings as the Docker route (`tool.HoldKey`, `SessionEnv`, `SessionArgs`).
  - It reads the key on stdin.
  - It listens on `keyproxy.sock` in a fresh mode-700 directory under `$EMU_TMP` and makes the socket mode 600. The
    directory is a `keys-<pid>.*` temp directory, which the next `emu run` or `emu import` sweeps once its emu is gone.
  - It exits when its stdin closes: when `emu run` closes it at the session's end, or dies.
  - The session's tunnel ssh adds `-R 127.0.0.1:3129:<socket>`, and the guest's tool gets `http://127.0.0.1:3129` as
    its base URL (the golden's `NO_PROXY` already covers 127.0.0.1).
  - The forwarder's whole environment is `HTTPS_PROXY=http://127.0.0.1:<port>`: Squid's `keys` listener as the proxy
    publishes it (#186).
- **Reason:** A TCP port on the host would expose the key to any local process or user. A socket in a directory only
  the owner can enter does not. Egress goes through Squid, not directly: `emu-keyproxy` refuses to run without an
  egress proxy. Through the `keys` listener, the forwarder's requests reach only the providers' API hosts and appear
  in Squid's log like the guest's other traffic. The forwarder's own fixed upstream and path allowlist are unchanged.
- **Consequence:**
  - The session is refused if the path under `$EMU_TMP` is longer than macOS's 103-byte socket limit, or holds a colon
    or white space (ssh's `-R` cannot take it). The fix is to move `EMU_TMP`.
  - Processes of the owner's own account can still reach the socket, as they can read the env file.
  - The forwarder is a host process, not a container, so `emu reap` does not watch it. Its stdin closing and the temp
    sweep take that role.
  - Gemini's held-key settings file (`GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json`) comes from
    golden provisioning (`provision.sh gemini-settings`). `gemini -p` with a held key needs a golden provisioned with
    that step.
- **Superseded in part (#112, D-511):** the forwarder no longer runs on the host. It runs in the instance's proxy VM as
  the Linux VM route's does (D-463), leaving through that Squid's `keys` listener; the socket under `$EMU_TMP`, the
  `-R 127.0.0.1:3129` and the key on stdin are as above. `just build` builds no `emu-keyproxy` any more.

### The key forwarder holds a Claude subscription token (#181) {#D-024}

- **Decision:** The claude session's key forwarder holds `CLAUDE_CODE_OAUTH_TOKEN` like a key, on both routes. This is
  the one-year token `claude setup-token` prints on the host, set in the env file literally or command-sourced with
  `!=`.
  - It is preferred over `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` when the file has several.
  - The forwarder runs with `--auth oauth`. It strips the client's credentials, sends `Authorization: Bearer <token>`,
    and adds `oauth-2025-04-20` to the request's `anthropic-beta` unless the client sent it.
  - The session gets `ANTHROPIC_BASE_URL` and `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held`, and no `ANTHROPIC_AUTH_TOKEN`.
- **Reason:** One `setup-token` serves every repo's claude sessions, with no login in any of them and the token in no
  session (owner decision). Claude Code 2.1.331 was run with a fake token against a local listener:
  - With the placeholder in `CLAUDE_CODE_OAUTH_TOKEN`, it sends its OAuth requests to `ANTHROPIC_BASE_URL` with
    `Authorization: Bearer <placeholder>` and the `oauth-2025-04-20` beta.
  - With an `ANTHROPIC_AUTH_TOKEN` beside it, it sends a plain bearer request without the beta, so that variable must
    stay out.

  The forwarder adds the beta for clients that take the placeholder for an API key. Design and evidence:
  docs/design/omp-and-shared-logins.md.
- **Consequence:**
  - A subscription has no hard spend cap (#129 cannot apply). Its usage limits bound what a session can spend through
    the forwarder, and every claude session draws on the same subscription.
  - Whether the API accepts the token through the forwarder, and with which headers, is unproven until the owner runs
    it with the real token (#181). A fake token cannot show it.
  - The forwarder never refreshes. A `setup-token` token has no refresh token, and the owner replaces it in the env
    file when it expires.
  - A Claude login inside a session still works and still lives in HOME.

### One host-held codex login serves every repo; sessions get an access token only (#181) {#D-025}

- **Decision:** `emu login add codex` runs codex's device-code login from the host. Only `emu` on the host reads or
  writes the result; no container mounts it and no guest receives it.
  - **Store:** `$EMU_STATE/logins/codex/` (mode 700) holds `credential.json` (codex's auth.json format,
    `"auth_mode": "chatgpt"`, refresh token included, mode 600), `account` and `lock`. `account` is the pin: the
    `chatgpt_account_id` of the `id_token` the token endpoint returned to the host.
  - **Refresh:** at every codex session start, `emu run` takes the store's `flock`. It refreshes when the access token
    expires before the session's deadline plus 10 minutes, and writes the result back atomically (temp file
    `O_EXCL|O_NOFOLLOW` in the store, `fsync`, `rename`, directory `fsync`).
  - **Delivery:** `emu run` stages a private `auth.json` with `"auth_mode": "chatgptAuthTokens"`, the access token
    (also as `id_token`), `"refresh_token": ""` and the pinned account. The container route mounts it read-only at
    `/emu-login`. The macOS VM route installs it root-owned at `/private/var/emu-login`. On both, a link step makes
    `~/.codex/auth.json` a symlink to it before codex starts.
  - `OPENAI_API_KEY` in the env file wins: the forwarder holds the key, and the shared login is not staged (one
    credential per session).
  - A per-repo `~/.codex/auth.json` (a login made inside a session, refresh token included) is removed at the repo's
    first session with the shared login staged.
  - A failed refresh warns and starts the session on the old token while that token outlives now plus 10 minutes.
    Once it has expired, the session is refused with a message naming `emu login add codex`.
  - `emu login ls [--json]` shows account, email and expiry. `emu login rm` revokes the refresh token (best effort)
    and deletes the store.
- **Reason:** Owner decision after the security review on #181. A shared, writable `emu-login-codex` volume had four
  problems:
  - it would break "No volume is shared between repos" (D-010);
  - any session could forge or race a pin read from unverified claims;
  - a symlinked `auth.json` would let one session aim another's refresh write anywhere;
  - the directory would be a channel between repos.

  With the store on the host and each session holding only an expiring access token, none of that exists. A session
  can spend the login until the token expires, but cannot keep it, refresh it, or change what another repo's session
  gets. codex treats `chatgptAuthTokens` as managed elsewhere and never refreshes or writes it
  (docs/design/omp-and-shared-logins.md section 3). The store's file is named `credential.json`, not `auth.json`: it
  is emu's file, which codex never reads, and the session's `auth.json` is a different document.
- **Consequence:**
  - Every codex session of every repo draws on one ChatGPT account.
  - A session that outlives its access token fails with an authorization error and must be restarted. `emu run` says
    so at start when even a fresh token expires before the deadline.
  - Every symlinked, hard-linked, foreign-owned or group/other-accessible store entry is refused, never followed.
  - A refresh that succeeded but could not be saved warns that the stored refresh token may be spent.
  - Whether codex 0.172.0 runs a whole session on the staged file is unproven until the owner logs in for real.
  - `internal/login` is per tool, so omp (#180) adds a second provider on the same store, lock, pin and delivery.
- **Rejected:**
  - The shared `emu-login-codex` volume mounted read-write in every codex session (the reviewed design).
  - Verifying the `id_token` signature and re-checking the pin at session end to keep that volume: it still left a
    channel between repos.
  - Holding the ChatGPT access token in the key forwarder: codex talks to `chatgpt.com` as a ChatGPT login, not
    through a base URL the forwarder could stand in for.
- **Amended (D-715):** the key forwarder holds the access token. The staged `auth.json` holds a placeholder, and the
  session holds no token of the login. The store, the refresh and the pin are unchanged.

### The key forwarder refuses provider-side tools and stored objects (#185) {#D-026}

- **Decision:** The key forwarder (`internal/keyproxy`) forwards plain inference only, on both routes. It checks
  method, headers, betas and body, and forwards the checked bytes unchanged.

  **Methods.** Each allowlisted path takes one method: `POST` for messages, count_tokens, responses and the three
  Gemini verbs, and `GET` for `/v1/models`. Another method gets 405. Any protocol upgrade (Codex's Responses WebSocket
  among them) gets 403.

  **Headers.** Outbound headers come from a per-route allowlist; everything else is dropped, `Cookie` and the
  re-scoping headers included. The allowlist is `Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent`, and each
  provider's own:
  - Anthropic: `Anthropic-Version`, `Anthropic-Beta`, `X-Stainless-*`, `X-App`, `X-Claude-Code-*`,
    `Anthropic-Dangerous-Direct-Browser-Access`;
  - OpenAI: `OpenAI-Beta`, codex's `originator`, `version`, session and thread ids, `X-Codex-*`,
    `X-OpenAI-Internal-Codex-Responses-Lite`;
  - Gemini: `X-Goog-Api-Client`, `X-Gemini-Api-Privileged-User-Id`, `Accept-Language`, `Sec-Fetch-Mode`.

  **Betas.** Every `anthropic-beta` value must be on an allowlist, else 403 naming it. The list is Claude Code's beta
  registry less the betas of provider-side tools, MCP, files, threads, server-held memory and remote environments,
  plus the OAuth beta, plus the repo's `allow_betas` values.

  **Body.** The body is read up to 32 MiB (else 413; a compressed body gets 415) and must be one UTF-8 JSON object
  (else 400). It gets 403 with a reason when it asks for any of these:
  - a provider-side tool: any tool type the client does not run itself. Anthropic and OpenAI tool search over the
    request's own tools counts as the client's.
  - a remote MCP server or a provider container;
  - a stored object: file ids, URL sources, `previous_response_id`, `conversation`, a stored `prompt`, a stored
    response, `background`, item references, `cachedContent`, `fileData`.

  Rules for finding those:
  - The Responses API stores a response unless the request sets `store: false`, so the OpenAI route refuses a request
    without it. The ChatGPT route, whose backend refuses to store, refuses only `store: true`.
  - An input item with an `id` but no `type` or `role` counts as an item reference.
  - On the Responses routes (OpenAI and ChatGPT), the tools any input item declares, whatever its type, are checked
    like the top-level `tools`. The Responses Lite shape (`X-OpenAI-Internal-Codex-Responses-Lite`) carries the
    request's tools in an `additional_tools` input item (`TestInputItemToolsRefused`).
  - Likewise, the tools of an input item's content and output parts, and the `tools`, `mcp_servers` and `container`
    of each Anthropic message (a mid-conversation system message among them), are checked as at the top level
    (`TestMessageLevelToolsRefused`).
  - Every object under the Responses `input`, whatever its item or part type, is checked for file ids, file URLs,
    non-`data:` image URLs and item references. A one-object `computer_call_output` output or a new item shape cannot
    hide them. A function tool's parameter schema is not walked.
  - The checks walk `messages`, `tools`, `content`, `system`, `input`, `output`, `contents`, `parts`,
    `systemInstruction`, `functionResponse` and `generateContentRequest`. If one of those fields holds a JSON type the
    checks do not read there, or a list holds an element that is not an object, the request is refused. Skipping it
    would pass whatever it held, and Google's JSON mapping may read one object where a list is expected (#340;
    `TestUnexpectedJSONTypesRefused`).
  - The types a field normally takes pass: text for a message's content, the Responses `input` and a tool output; one
    object for an Anthropic block's content (a server tool's result) and a Responses tool output. Gemini lists are
    arrays only, as every captured CLI request sends them.
  - An object with a duplicate key is refused. A key that equals a checked name up to case (Unicode simple folding, as
    Go's `encoding/json` matches) and underscores (Google's JSON takes snake_case and lowerCamelCase) counts as that
    name. Two such spellings in one object are refused.

  **Policy keys.** Two repo-only keys loosen the defaults. Both reach the forwarder from both routes' forwarder start
  (the container's `docker run` args and the VM host's `emu-keyproxy`), and `emu policy show` lists both.
  - `provider_tools` takes the fixed vocabulary `web_search`, `web_fetch` and `code_execution`; any other value is a
    policy error. It reaches the forwarder as `--provider-tools`. The session banner says `provider-side tools
    refused` or `provider-side tools allowed: ...`. A codex session with a held key gets `-c web_search="disabled"`
    unless the key allows `web_search`, so its plain turn asks for no tool the forwarder refuses.
  - `allow_betas = ["name-YYYY-MM-DD", ...]` (owner decision, #226) adds beta names to the Claude route's allowlist for
    that repo's sessions. Each must match `name-YYYY-MM-DD` and must not be a provider-tool beta (`web-search-`,
    `web-fetch-`, `code-execution-`), else a policy error. It reaches the forwarder as `--allow-betas`.
- **Reason:** Owner decision: refuse provider-side tools by default, and re-allow named ones by host policy. Those
  request fields make the provider's servers act for the session on the owner's key. That opens a two-way channel to
  hosts outside the allowlist, which Squid logs only as the provider's host. Through stored objects, it also opens a
  channel between repos that share a key. The refusal text names what was refused, never the policy key (#188:
  refusals at security gates do not name the override). Refusing, rather than forwarding a re-encoding, keeps the bytes
  the provider reads the same as the bytes that were checked.
- **Consequence:**
  - The header, beta and tool allowlists track the pinned CLIs and need review on every pin bump. A new beta or tool
    type fails visibly with 403. The `allow_betas` key lets the owner extend the beta allowlist without a release; a
    new beta still needs it or a code change.
  - The request fixtures under `internal/keyproxy/testdata` are captured from one plain turn of each pinned CLI in
    emu's session image, against a local listener in a `--network none` container: Claude Code 2.1.334 (`claude -p
    hello`, subscription-token form), codex-cli 0.173.0 (`codex exec hello`) and gemini-cli 0.72.0 (`gemini -p hello`:
    its routing classifier's `generateContent` and the turn's `streamGenerateContent`). testdata/README.md has the
    method and the trimming. Every captured body passes the body policy.
  - The header allowlist holds the headers the CLIs send. None of them re-scopes the key, makes the provider act for
    the session, or carries a host value:
    - `Anthropic-Dangerous-Direct-Browser-Access` only asks the API for CORS response headers, which nothing in a
      session reads.
    - `X-OpenAI-Internal-Codex-Responses-Lite` selects the Responses request shape codex 0.172.0 sends, with its tools
      in an `additional_tools` input item. The body policy checks those like the top-level tools (above), so the shape
      reaches no tool the policy refuses.
    - `X-Gemini-Api-Privileged-User-Id` is gemini-cli's installation id: a random UUID kept in the session's own HOME
      (`~/.gemini`), not the host's, that names no project or account.
    - `Accept-Language` (`*`) and `Sec-Fetch-Mode` (`cors`) are fixed defaults of gemini-cli's fetch and say nothing
      about the host.
  - The beta list is read from the 2.1.331 binary's registry. It includes `mid-conversation-system-2026-04-07` (a
    system message inside `messages`) and `token-counting-2024-11-01` (the SDK's count_tokens beta, on an allowlisted
    path). It leaves out the registry's `advisor-tool` and `web-search-results-only` (provider-side tools; the latter
    passes with `web_search` allowed, as a `web-search-` beta), `tool-provenance` (Claude Code Remote), and
    `resumption` and `subagent-review`, whose effect the binary does not show (`allow_betas` admits them for a repo
    that needs them).
  - Codex tries its Responses WebSocket seven times against the listener's 403, then sends the turn as an HTTPS
    `POST /v1/responses`, so no WebSocket support is needed.
  - The forwarder container's memory cap is 256m, because it holds a body of up to 32 MiB while it parses it.
  - A session whose login lives in HOME is not filtered: it talks to the provider directly. With a held key, the
    session cannot reach the provider hosts itself, so the filter binds (D-027).
- **Rejected:** stripping the refused fields and forwarding the rest (the client would not learn why its tool failed,
  and the forwarder would re-encode); a denylist of known provider tools (a new tool type would pass); a policy key per
  provider (one vocabulary covers the three providers' equivalent tools).
- **Amended (#350):** the 32 MiB body is read under limits. On the VM route the forwarder is a plain host process with
  no memory cap, so a guest could pin 32 MiB per stalled connection.
  - A body must arrive within 60 s of the read starting (else 408).
  - At most 16 bodies are read at once across the forwarder's providers; the 17th request gets 503.
  - The MCP gateway has the same shape for its 1 MiB body: 30 s and 16.
  - A refused or timed-out request gets `Connection: close` and an expired read deadline, so the server does not wait
    to drain a body a stalled client never sends.
  - The deadline is cleared after a good read, so a response streams as long as the provider sends
    (`TestStalledBodyReleased`, `TestBodySlotsFull`, `TestStreamingResponseOutlivesBodyDeadline`).
- **Amended (D-663):** the bytes of all bodies and the JSON values of each are bounded too.
- **Amended (#407):**
  - A `code_interpreter` tool's `container` passes only as a new one (`{"type": "auto"}`) with no `file_ids`. A string
    (a stored container), another container type, stored files and any other JSON type are refused.
  - A `local_shell_call` action's `env` maps the names of the variables the client sets to their values, so its keys
    are not checked as field names (a variable `FILE_ID` is not a file id). Its values must be strings, so nothing the
    walk checks can sit under it. The rest of the action, and an `env` under any other item type, are walked as before
    (`TestLocalShellEnvNamesAreNotFields`).
  - An Anthropic code execution result that lists the files the code wrote by `file_id` stays refused when replayed on
    the next turn with `code_execution` allowed. Those are stored files, and the forwarder cannot tell a replay from a
    reference to another repo's file.

### Per-tool egress; the key forwarder is the only route to the provider's API host (#186) {#D-027}

- **Decision:** A session reaches only its own tool's vendor hosts.
  - Lists: claude `proxy/allow-llm-claude.txt`, codex `proxy/allow-llm-codex.txt`, gemini
    `proxy/allow-llm-gemini.txt`. Every session of both profiles adds the owner's `allow_llm` (its own list,
    `allow-llm-extra.txt`). On `dev`, sessions also get `allow-dev.txt` with `allow_dev`.
  - With a key the forwarder holds, the session's own listener refuses the provider's API host, ahead of every allow
    rule, `allow_llm` included. That host is the forwarder's fixed upstream: `api.anthropic.com`, `api.openai.com` or
    `generativelanguage.googleapis.com`.
  - Only the forwarder reaches the API host, through a `keys` listener (3130) whose list is the three API hosts and
    which no session may use.

  **Container route: by source address.** Each profile's pool is split into eight equal slices: one per class
  (claude, claude held, codex, codex held, gemini, gemini held, shell) and the last for key forwarder networks. A
  session's network comes from its class's slice. A held-key session's forwarder gets a second network,
  `<session>-keysnet`, from the keys slice. Only the forwarder and Squid join it; Squid joins under the alias
  `emu-proxy-keys`, so the forwarder, on both networks, reaches it there.

  **macOS VM route: by listener.** There is one published listener per profile and class (3132-3145). The tunnel's
  `-R` targets the session's listener, and the host forwarder's `HTTPS_PROXY` is the published `keys` listener.

  Other rules:
  - Owner decisions: `shell` sessions get no vendor host, on `llm` and on `dev`; `dev` splits per tool as `llm` does.
  - `EMU_NET_POOL_LLM` / `_DEV` stay the settings. A pool smaller than /25 cannot be split and is refused with the fix.
  - `emu policy check HOST` reports per profile and tool (`--tool` narrows it) and notes a held-key session's API
    host. `emu denied --allow` refuses only a host every session of the profile already reaches.
  - The start self-checks of both routes check the class's hosts (D-011, #198).
- **Reason:**
  - Each tool receives only its own keys (#47). Without per-tool egress, a claude session could reach OpenAI's and
    Google's hosts, `www.googleapis.com` among them.
  - A held-key session could otherwise CONNECT to the provider's API host itself, with any other credential. That
    would make the forwarder's path and request policy (#185) advisory.
  - `shell` gets no provider key, so it needs no vendor host (owner decision). One rule on both profiles is simpler to
    state and check (owner decision).
  - The second network reuses the mechanism docs/design/mcp-gateway.md 5.4 chose for the MCP gateway.
  - One `keys` listener for the three providers is enough: a forwarder sends only to its own fixed upstream, and no
    session can use the listener. The keys slice comes from each profile's pool rather than a third pool, so no new
    setting is needed.
- **Consequence:**
  - A session with a login in HOME (no held key) still reaches its provider's API host directly. Its vendor's other
    hosts (claude.ai, chatgpt.com, `www.googleapis.com`) stay upload channels for an attacker's account.
  - Each class has an eighth of its profile's pool: 128 concurrent sessions per class with the default /18 pools.
    Pools of /26 to /28 are refused.
  - The proxy publishes 15 host ports (3130, 3132-3145; `EMU_PORT_BASE` moves them, 1024 to 65518) and not 3128.
    3131 stays free for the MCP gateway.
  - A held-key container session has a second network. `emu watch`, the network sweep and the forwarder cleanup
    remove it.
  - Not run yet: `just integration` (`TestSessionNetworksIsolate`, `TestSessionCannotResolveExternalNames`,
    `TestSelfCheckRefusesWrongClassNetwork`, `TestVMListenersPerTool`, the key forwarder session tests) and a VM
    session. Until then it is unverified whether a forwarder on two networks resolves the alias only on its keys
    network, and what the per-class start-time cost is.
- **Rejected:**
  - A listener per class on the container route: the source slice already decides, so two container listeners are
    enough.
  - A third pool and `EMU_NET_POOL_KEYS`: one more setting for the same isolation.
  - One `keys` listener per provider: three more ports, no gain while the forwarder's upstream is fixed.
  - Keeping the union of the vendor lists for `shell` or `dev` (owner decisions above).
  - An empty-file ACL for an empty `allow_llm`: Squid warns about an empty ACL, so the rules are left out instead.
- **Amended (#25):** on the macOS VM route each of the two VM slots has its own listener per profile and class:
  slot 0's at 3132-3149, slot 1's at 3152-3169 (D-188).
- **Amended (#443, D-716):** a held-key session reaches no host of its vendor's list, where it lost only the API host.

### Gemini folder trust is off in every sandboxed session (#164) {#D-028}

- **Decision:** Every Gemini session on the Docker and macOS VM routes gets `GEMINI_CLI_TRUST_WORKSPACE=true`, held
  key or not.
  - `Tool.SandboxEnv()` names it and `driver.SessionEnv` adds it, so both routes share one value.
  - gemini-cli 0.71.1 reads it before any settings file and then treats the workspace as trusted. In effect, folder
    trust is off.
  - Only the api-key auth selection stays tied to a held key (`GEMINI_CLI_SYSTEM_SETTINGS_PATH`, the Docker image's
    `image/gemini-held-key.json` and the golden's copy).
  - Repo policy env cannot set the name (`driver.ReservedEnv`).
- **Reason:** `gemini -p` exits 55 in a folder it does not trust, whatever the login, so trust is off for every
  session, not only held-key ones (#132). The sandbox, not the CLI's folder prompt, is the boundary (owner decision).
- **Consequence:**
  - `emu run` sets the variable, and it needs nothing from the image.
  - The user's own `~/.gemini` settings are never written, and a `security.folderTrust` setting there has no effect.
  - On VM sessions this was covered by unit tests of the session environment, not run. #164's real-session checks ran
    on the Docker route only.
  - A pin bump that drops or renames the variable brings back exit 55 in untrusted folders. Check `gemini -p` in a
    fresh workspace on each bump.
- **Rejected:** a second system settings file. `GEMINI_CLI_SYSTEM_SETTINGS_PATH` names one file, so trust for every
  session plus auth for held-key sessions would need two image files, with the held-key one repeating the trust
  setting, and an older image would lack the new one. The variable works with the held-key file as it is.

### Host-side MCP gateway for remote servers (#110) {#D-029}

- **Decision:** emu supports remote MCP (Model Context Protocol) servers only, reached through `emu-mcpgw`, a gateway
  emu owns that holds the credentials. stdio servers on the host are refused. The design is
  docs/design/mcp-gateway.md; the real-server check is on the owner's list with #135.
  1. Policy lists per-server `read`, `auto` and `write` tool names. Annotations are hints shown by `emu mcp tools`.
  2. Writes are queued. The agent gets an `isError: true` "queued as mcp-ID" result at once, so unattended runs queue
     writes and the owner files them in the morning.
  3. The gateway's egress is a dedicated `mcp` Squid listener that session pools cannot use.
  4. OAuth tokens are records in #173's `internal/secretstore` store `$EMU_STATE/mcp/tokens.env`: mode 600,
     dotenvx-encrypted at rest when the owner encrypts, key in the Keychain, excluded from Time Machine. They are read
     and written through a small `SecretStore` interface (`Get`, `Set`).
  5. Client registration goes in order: Client ID Metadata Documents, with a document emu hosts at
     `https://jpease.github.io/emu-client/mcp-client.json` (the public repo jpease/emu-client); then Dynamic Client
     Registration; then a `client_id` from policy. Otherwise the login stops and says why.

  From the security review (epic #183):

  6. The gateway decodes strictly: duplicate names refused at every depth, exact names, valid UTF-8, numbers as
     written. It forwards and queues a re-encoding of what it classified, never the client's bytes.
  7. A third class, `auto`, runs low-risk writes unconfirmed within a per-session budget, logged as `auto`. Repo-only
     `mcp_pins` bind named arguments to listed values. A `dev` session gets no gateway unless the repo sets `mcp_dev`.
  8. Queued calls are filed by `emu mcp file`, never `emu outbox`. `n` records a decline that `--yes` skips, and
     `--yes` never files a changed definition. Filing needs a terminal unless the server sets `unattended_writes`.
  9. Policy `scopes` and `issuer` bound a login, which prints the authorization host and scopes before the browser
     opens. A tool whose definition hash differs from the owner's last approval is hidden until re-approved. Schema
     strings are cleaned and bounded, and `icons` and `_meta` are dropped.
  10. A per-session rate limit (20/s, burst 100), coalesced refusal lines, and an 8 MiB event cap after which the
      gateway fails closed.
- **Reason:** Owner decisions on #110:
  - The owner, not the server, decides what runs unconfirmed. The specification treats annotations as untrusted.
  - A queue works unattended.
  - With a separate listener, enabling a server grants a session nothing but the gateway.
  - Files match the env file's protection without cgo.
  - Metadata documents are the method the specification prefers.
  - Decisions 6 to 10 close the five findings of the security review: decoder disagreement between classified and
    forwarded bytes; account-wide reads and writes spelled `read`; a shared `--yes` that files declined calls;
    unbounded scopes and silent definition changes; and a session that can fill the host's disk.
- **Consequence:**
  - The agent never sees a write's result in the session that made it, so a write that depends on an earlier write
    needs a second session.
  - Tokens are plaintext at rest until the owner encrypts the stores.
  - The Squid change adds a listener, a pool and a second network per Docker session.
  - The published metadata URL can never change.
  - Every server's tools need approving once, and again after any definition change.
  - Pins do not parse free-text arguments.
  - The gateway answers server requests and `input_required` results with errors, so servers that need sampling,
    elicitation or roots do not work through it.
- **Live check (#110), Linear:**
  - `emu mcp login linear` against `https://mcp.linear.app/mcp` works. Linear's tokens hold ':', so the login and the
    gateway check them with `keyproxy.CheckBearer` (visible ASCII but quote and backslash) rather than the
    provider-key character set.
  - `emu mcp tools linear` (79 tools, all hidden until listed) and `--approve` of seven worked.
  - A claude session with `--allowedTools 'mcp__emu-linear__*'` called `whoami` and `list_teams` and answered with the
    workspace and team. This worked on the container route (the `-mcp` sidecar) and the macOS VM route (the host
    gateway). `emu mcp log` recorded each call as `read forwarded`. Without `--allowedTools`, claude's own `-p`
    permission check refuses the calls before they reach the gateway.
  - A session's `save_comment` was queued, not sent. `emu mcp file` ran it on the host after the owner confirmed, and
    the comment appeared in Linear.
  - omp reached the gateway too (`whoami`, `list_teams` forwarded).
  - Codex 0.172 speaks only revision 2025-06-18, which the gateway handles like 2025-11-25 (design 6.1).
  - Gemini was not run (no key).
- **Rejected:**
  - Annotations deciding read versus write: a compromised server could mark a destructive tool read-only.
  - A synchronous `emu mcp approve` prompt: it never works unattended.
  - MCP hosts on the session's own listener: each one becomes an upload channel for every session.
  - Keychain storage, which any same-account process can read back through `security` [INFERENCE]; and an external
    secret manager, which must write back every rotation.
  - Registration by pre-registered `client_id` only, or by Dynamic Client Registration only: each leaves out servers
    that offer just the other method.
  - Forwarding the client's bytes after a check.
  - The `read` list as the unattended write list.
  - A flag on `emu outbox` sharing its `--yes`.
  - Logging a changed definition only.
  - Rotating the audit log, which lets a session erase its trail.
- **Amended (#112, D-511):** on both VM routes the gateway runs in the instance's proxy VM (D-463), no longer as a
  host process, and leaves through that Squid's `mcp` listener.
- **Amended (#315):** `emu mcp queue`, `show`, `file`, `drop` and `log` take `--task NAME` for the calls a task's
  session queued, and `emu task result` reports their number. `emu task forget` still removes them unasked, as it does
  unfiled drafts.
- **Amended (items 6 and 9):** a request that repeats a header the gateway checks or relies on is refused. Tool lists
  and results are filtered on every stream by what they hold, so a definition that differs from the approval stays
  hidden wherever it arrives. Answers to a server's own requests are limited to 8 in flight per server.

## Import

### Imported commits are untrusted; no checkout or merge {#D-030}

- **Decision:** `emu import` exports a bundle from a network-less container and fetches its objects on the host with
  hooks disabled and fsck on. It stores branches as `refs/agent/<slug>/*`. Nothing is checked out or merged.
- **Reason:** Every imported commit is untrusted code (docs/concepts.md; #16).
- **Consequence:** A branch that changes git hooks or agent and editor config blocks the whole import. Uncommitted work
  lands on `emu-wip-export`. Commits on a detached HEAD or mid-rebase land on `emu-detached-head` or
  `emu-rebasing-head`.
- **Reopened (#259):** import still checks out and merges nothing. An owner-confirmed `emu land` may merge one
  reviewed commit (D-125).
- **Update (#336):** the sandbox writes the bundle's header, so its branch names are checked before the fetch, as
  `--branch` values are (`repo.ParseBranchName`: git-check-ref-format(1), plus no `HEAD` or leading `-`). One bad
  name refuses the whole bundle. Without the check, a name holding `:` would make the fetch's source refspec
  `src:dst`, and git would write that ref (`refs/heads/*`, `refs/replace/*`, `refs/tags/*`) before any gate ran.
- **Amended (#284):** an export overwrites an `emu-detached-head` or `emu-rebasing-head` it finds: an interrupted export
  left it, and refusing made every later export fail. Commits that only that branch holds first get the branch
  `emu-earlier-head/<commit>`, so a branch the agent made under the name loses nothing.

### Import prunes stale refs {#D-031}

- **Decision:** `emu import` prunes stale `refs/agent` refs when it writes a bundle, in the same `update-ref`
  transaction as the new refs. A failed update therefore leaves every previously imported ref in place. (A ref that a
  new ref's directory replaces is deleted first and put back on failure.) On a case-insensitive volume, a bundle whose
  branch names differ only by case is refused before anything is written.
- **Reason:** Without pruning, a renamed branch makes every later import fail (#33).

## Code structure

### Host CLI in Go; root-owned and guest helpers stay Bash {#D-032}

- **Decision:** The host CLI is one Go binary named `emu`, with subcommands (`cmd/emu`, logic in the packages under
  `internal/`). The root-owned pf helper `vm-pf`, its installer and the guest scripts in `vm/host/` stay shell.
- **Reason:** Workspace registry, JSON state, subcommands and flag parsing are awkward in Bash, and the reviews need
  to run against the shipped code (#15).
- **Consequence:** The Bash helpers must stay small and auditable, and run under the system bash 3.2.
- **Rejected:** Moving the root-owned helper (`vm/host/vm-pf`) into the Go binary (#66). For one helper of about 200
  lines, a compiled root binary is harder to audit, and the one-language argument does not apply (owner decision).

### The binary carries its assets; no checkout at run time {#D-033}

- **Decision:** `compose.yaml`, `image/`, `proxy/`, `vm/host/` and the key forwarder's sources are embedded in the
  binary (`go:embed`, root package `emu`).
  - On each command, emu writes them to `~/.local/state/emu/assets/<content digest>/`. It rewrites any file whose
    content, type or mode differs from the embedded copy.
  - emu runs compose, `docker build` and the installers from that directory.
  - `emu version` prints the Go build stamp (module version, commit, `-dirty`) and the asset digest.
- **Reason:** emu must not depend on a git checkout (#63). Rewriting on every use means a file edited on disk never
  reaches docker or `sudo`. Each version gets its own directory, so two emu versions running at once don't overwrite
  each other's files.
- **Consequence:** Editing `vm/host/` or `proxy/allow-*.txt` takes effect only after `just build`. Users add hosts
  with `allow_dev` and `allow_llm` in `~/.config/emu/policy.toml`. `emu vm doctor` compares the installed `vm-pf` with
  the binary's copy. Old asset directories are not pruned (about 100 KB each).
- **Not done yet:** signed releases with checksums and a Homebrew tap, held until emu is tested (#63; see "Release
  distribution held" below).

### The name `emu` {#D-034}

- **Decision:** The tool and its binary are named `emu`, short for "enclosing mechanism for untrusted agents". The Go
  module is `github.com/jpease/emu`. `emu run` and `emu import` are the run and import commands, and every other
  command is an `emu` subcommand. Every name emu installs or stores uses `emu`:
  - directories: `~/.config/emu`, `~/.cache/emu`, `~/.local/state/emu`;
  - the image `emu:latest`, the compose project `emu` and the launchd label `com.emu.reap`;
  - Docker volumes, networks, labels and containers: `emu-*` and `emu.*` (`emu-ws-<slug>`, `emu-home-<slug>`,
    `emu-proxy`, `emu-egress`, `emu-proxy-log`, `emu.deadline`);
  - environment variables: `EMU_*`;
  - exported branches: `emu-wip-export`, `emu-detached-head` and `emu-rebasing-head`.
- **Reason:** Owner decision (#60): one command, a name unlikely to clash with another command in a user's shell, and
  the same naming across the project.
- **Consequence:** The GitHub repository keeps its name.

### One command table for parsing and completions {#D-035}

- **Decision:** `commandRoot` in `internal/cli/command_table.go` lists every command with its flags, value hints and
  operands. `ParseCommand` dispatches through it. `emu completion zsh|fish` prints a static script that pure functions
  generate from it.
- **Reason:** Owner decision (#5, #59): static scripts, no Docker query on each Tab press, and no list that can drift
  from the real commands.
- **Consequence:** Each command's parser is still written by hand. Tests fail when the table and the parsers disagree:
  - each listed flag must be accepted;
  - `emu run`'s table must equal its flag map;
  - every option a usage text names must be in the table.

### `--json` on the listing commands (#111) {#D-036}

- **Decision:** `emu ls`, `review`, `denied`, `allowed` and `policy show` take `--json`. Each prints one indented JSON
  document on stdout.
  - Keys are snake_case, empty lists are `[]`, and unmeasured numbers and dates are `null`.
  - Notes and warnings stay on stderr.
  - Each command builds the document from the same data as its text output, never by parsing the text.
  - `denied --allow --json` is a usage error.
  - `policy show --json` lists every setting as `{key, value, source}`, with the same source string the text prints.
    The global-only allowlists are separate arrays without a source.
- **Decision:** `review --json` gives per-file line counts (`git diff --numstat`) and the commit list, not the patch,
  even with `--branch`. The patch is untrusted agent text that scripts should not have to carry or sanitize; git or
  the text mode shows it. A repo with nothing imported is still an error in JSON mode, as in text mode.
- **Decision:** emu reads the `--json` flag before the command's own parser runs (`sys.TakeFlag`), so the existing
  parsers and their error texts stay unchanged.
- **Reason:** #111: scripts, scheduled runs (#109) and agents should not have to parse text.

### pf rules, Squid, Dockerfile and compose stay declarative {#D-037}

- **Decision:** These files are configuration. The CLI does not generate them.
- **Reason:** Owner decision (#15).
- **Consequence:** `emu vm install` copies `vm-pf`, which holds the pf (macOS packet filter) rules, into
  `/usr/local/libexec/emu-vm`, owned by root.

### Docker through its CLI, behind one wrapper {#D-038}

- **Decision:** emu keeps calling the `docker` CLI. Every call goes through one typed wrapper that resolves docker to an
  absolute path (#65). `go.mod` takes no dependency for this; the next entry names the one dependency it has.
- **Reason:** Owner decision. One wrapper fixes the scattered calls and the PATH injection risk; the CLI itself needs
  no replacing.
- **Consequence:** emu still detects container exit and deadlines by polling; there is no event stream. `Docker` and
  `DockerContext` in `internal/docker/docker.go` find the CLI once (PATH, then Homebrew, `/usr/local/bin`,
  `~/.docker/bin`, Docker.app), so the `com.emu.reap` LaunchAgent needs no PATH override.
- **Rejected:**
  - A hand-written Engine API client: emu would own an HTTP client against a moving API.
  - The Docker Go SDK: a large dependency tree to pin and audit in a security tool.

### Run defaults in a host policy file, parsed with BurntSushi/toml {#D-039}

- **Decision:** `~/.config/emu/policy.toml` holds run defaults (`net`, `mem`, `cpus`, `timeout`, `min_free`,
  `max_build`, `tool`), set globally or per repo in `[repo."ABS PATH"]` tables. It also holds the global-only extra
  allowlist hosts `allow_dev` and `allow_llm`.
  - Precedence: flag, then repo table, then global keys, then built-in default.
  - `emu policy show [repo]` prints what `emu run` applies, using the same code.
  - Unknown keys and invalid values are errors that name the table and key.
  - The parser is `github.com/BurntSushi/toml` v1.6.0, the module's first and only dependency.
- **Reason:** Owner decision (#67).
  - emu never reads policy from a repo, so an untrusted repo cannot widen its own egress or caps.
  - Allowlist hosts stay global because one proxy serves every session. Per-repo hosts would need a Squid ACL (access
    control list) for each session's subnet and a proxy reload at every start.
  - TOML has editor support. The library is MIT-licensed, has no dependencies of its own, has no OSV (Open Source
    Vulnerabilities) advisories for v1.6.0, and only parses a file the owner writes.
- **Consequence:** `emu run` with no tool name uses the policy's `tool`; a lone argument that is not a tool name is the
  repo. Policy cannot set `--yolo` (owner decision): skipping permission prompts stays a flag you type.
- **Rejected:** An in-house TOML subset (about 150 lines to own, escapes included); plain `key = value` (no editor
  support); per-repo allowlist hosts.
- **Reopened (#259):** This stands for `emu run` and schedules. A delegated task takes the tool's no-prompt mode from
  the repo-only `task_yolo` key, default true, which no caller can set (D-139).
- **Amended (#17):** `allow_dev` and `allow_llm` are now allowed in a `[repo]` table too, for that repo's container
  sessions alone, applied per session with `squid -k reconfigure` instead of a reload (D-182).
- **Amended (#25):** they reach that repo's macOS VM sessions too, on their VM slot's listeners (D-188).

## Operations

### Release distribution held until emu is tested (#63) {#D-040}

- **Decision:** Developer ID signing, notarization and a Homebrew tap wait until emu has been tested.
- **Reason:** Owner decision. The signing identity and the tap repository are not chosen yet (see D-033).
- **Consequence:** Releases are built from source with `just build` and `just install`. `emu vm doctor` checks the
  installed `vm-pf` against the binary's copy (#25).
  - The repo is public. Private vulnerability reporting is on, and no open issue describes an unfixed weakness.
- **Amended (D-179):** a release also attaches a macOS tarball, ad hoc signed until the Developer ID secrets exist.
  Developer ID signing and notarization are written but have not run. The Homebrew tap is not started.

### Backup: push unpushed branches, keep the Time Machine exclusion (#13) {#D-041}

- **Decision:** Unpushed branches are pushed to their remotes. The Time Machine exclusion of the external volume that
  holds the repos and their build output stays in place.
- **Reason:** Owner decision on #13.
- **Consequence:** VM images, which can be rebuilt, are not backed up (see D-043).

### Heavy-load verification only in a capped container {#D-042}

- **Decision:** Heavy-load checks run only in a Docker container capped with `--cpus`, not directly on the host.
- **Reason:** Owner decision.
- **Consequence:** Heavy-load results are measured under the container's cap.

### VM driver design choices (#61, design in docs/design/vm-driver.md) {#D-043}

- **Decision:** Owner decisions on the driver design:
  - A root-owned Bash helper, `vm-pf up|down|check`, loads the pf anchor (emu's named set of packet-filter rules). It
    takes no arguments, and a sudoers rule allows exactly those three commands, only while an emu VM runs. A signed
    root-owned binary (#66) or an SMAppService daemon is revisited once signed releases exist.
  - An `ssh -R` tunnel per session enforces `--net`. The host's ssh arguments set the profile, and the pf rules do not
    depend on the guest's address. Acceptance includes a throughput test. The fallback is the pf redirect per guest
    address, verified in #62.
  - The VM tool is `emu-vm`, written in Swift in this repo, built and ad-hoc signed by `just`, and installed beside
    `emu`.
  - The driver interface is introduced inside `internal/emu` first; the package is then split along it.
  - On stop, a VM session exports its workspace to a host store, and the clone is deleted.
  - A third concurrent macOS session is refused, naming the sessions that hold the slots; `--wait` queues it.
  - VM `--mem` and `--cpus` have no built-in default; policy sets them per host.
  - Guest-to-guest traffic is tested first. If guests can reach each other, an inbound filter set during golden
    provisioning closes it.
  - There is no migration tooling: emu is pre-release, so VM workspaces start empty.
- **Reason:** The smallest standing root surface, a profile that a guest with root cannot change, and no migration
  code in a pre-release tool.
- **Consequence:** D-003's proxy-path text (#62; a pf redirect per guest address) describes the fallback, not the
  chosen path.
- **Consequence:** A VM `--mem` below 4 GiB, from a flag or policy, is refused before the clone (#166). `emu-vm
  install` reports the image's minimum as 4 GB. A 1 or 2 GiB guest never brought up vmnet's bridge, so the session
  failed a minute later with "no bridge carries 192.168.64.1/24". `--cpus 1` boots, so `--cpus` has no floor.
- **Consequence:** `vm_dir` is owner-only (#200). The golden holds the guest's host key, `/etc/kcpassword` and the
  admin's password hash, and sessions boot the newest golden by name. Another account that can read or write `vm_dir`
  could open or replace every session.
  - `vmDirProblems` refuses a `vm_dir` not owned by the caller, one with any group or other mode bit, or one on a
    volume with `MNT_IGNORE_OWNERSHIP`. Each refusal names the fix.
  - Bundles are created and cloned with mode 0700 and files 0600. `emu-vm` and an `os.Chmod` after each clone set
    this; the chmod also runs on the base and golden before cloning, which fixes older bundles.
  - `emu vm doctor` lists entries owned by another account.
  - Encrypting the golden and verifying its image against a digest are not done.
- **Amended (#423):** `vm_dir` has a default, held to the same checks (D-705).
- **Rejected:**
  - An argument-taking helper or an SMAppService daemon now: they need signing and an app bundle.
  - The pf redirect as the primary path: it needs privileged arguments per session.
  - cgo or an embedded Swift binary.
  - Splitting packages first.
  - Persistent per-repo clones.
  - Queueing by default.

### Scheduled runs: `emu schedule`, one LaunchAgent per schedule (#109) {#D-044}

- **Decision:** `emu schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--yes] -- RUN_ARGS...`, plus `ls` and
  `rm`. They work on macOS only and refuse elsewhere.
  - Each schedule is a LaunchAgent `com.emu.schedule.<name>` whose `ProgramArguments` are
    `~/.local/bin/emu --no-input schedule tick <name>`.
  - `add` fixes the command lines in a JSON record at `<state>/schedules/<name>.json`. Each tick reads it and runs
    `emu --no-input run RUN_ARGS REPO`, then, only when that exits 0, `emu --no-input import REPO`. Both run as argv
    and log timestamped lines to `~/Library/Logs/emu-schedule-<name>.log`.
  - `add` shows both lines and asks. `--yes` skips the question; `--no-input` without `--yes` refuses.
  - emu run's parser checks RUN_ARGS. The repo comes only from `--repo`. `--fresh` is refused. A line without `--net`
    gets `--net llm`. `--every` is at least 15m.
  - The record also feeds `ls`, which shows the last line of each log.
  - launchctl (`bootstrap gui/<uid>`, `bootout gui/<uid>/<label>`) runs behind an interface, so tests use a fake.
- **Reason:** Issue #109, option (a).
  - launchd already runs `emu reap`.
  - A stored command line that `add` shows keeps `--yolo`, which policy cannot set, a visible choice per schedule.
  - With one session per repo, `emu run` refuses on a busy repo, so the tick is skipped with its status and a log
    line. Importing only after a clean exit keeps the busy case from running a second command that would also be
    refused. Import never merges, so review stays manual.
  - The 15-minute floor keeps unattended runs from loading a shared or busy machine.
  - The tick is a hidden emu command (owner decision) because the load, quiet-hours and notification logic is
    testable Go, not shell. The stored arguments reach emu as argv, so no shell parses them.
  - The plist is XML-escaped with `encoding/xml`. Characters XML cannot carry are refused, not replaced.
  - The job gets the `PATH` that `add` saw, because launchd's default lacks docker, git and gh.
  - `--net llm` is the issue's proposed default for unattended runs.
- **Consequence:** A run that exits nonzero for any reason, including a tool stopped by `--timeout`, imports nothing;
  `emu import` brings that work back by hand. A schedule runs whatever `~/.local/bin/emu` is at the time, and a moved
  repo makes each tick fail in `emu run`.
- **Consequence:** Ticks skip, and log `skipped: <reason>` in the last-result format:
  - under load (#169): the 1-minute load average is above the core count (or above `--max-load N`);
  - in quiet hours (#170): `--quiet HH:MM-HH:MM` per schedule, else the global policy `quiet` key, read at each tick.
    The schedule's window wins, and both may wrap past midnight.
- **Consequence:** `--notify` (#168) shows every result as an osascript notification, with the text passed as argv.
- **Consequence:** The log is bounded (#196). Session output is sanitized, prefixed `  | ` and capped at 4 MiB per
  tick. `ls` reads only timestamped lines. A tick rotates a log above 64 MiB to `<log>.1`. Keeping full transcripts
  was rejected.
- **Consequence:** A tick whose `emu import` exits nonzero (#190) records that in `<state>/schedules/<name>.last.json`
  and pauses the schedule. Later ticks skip with `the last import was refused; run emu import <repo> or emu schedule
  resume <name>`.
  - The pause ends when a manual `emu import` of the repo succeeds (the CLI clears it), or with `emu schedule resume
    NAME`.
  - A refused import notifies as `--notify` says, and `ls` shows `paused: last import refused`.
  - The log and the notification name the created, moved (old and new id) and removed refs, at most three names each,
    sanitized.
  - Any nonzero import pauses, not only a policy refusal, so a failing import never repeats a run that spends the held
    key.
- **Abnormal session endings pause a schedule (#228):** A tick whose session ended in `signal`, `egress-lost`,
  `vm-exited` or `idle-timeout` adds to a count in `<name>.last.json`. Any other ended tick resets the count.
  - **Decision:** 3 abnormal endings in a row pause the schedule, like a refused import, and notify as `--notify`
    says. N is fixed (owner decision).
  - **Reason:** Otherwise a timer re-runs a dying session forever (a dropped tunnel, a dead VM), spending the held key
    each time.
  - **Consequence:** `emu schedule resume NAME` clears the pause. A manual import does not, since it does not fix the
    cause. `ls`, its JSON (`paused_reason`) and the log name the reason.
  - **Rejected:** a configurable N; queueing or retrying the tick (this is a failure count only; see the queueing
    rejection below); counting `deadline`, `oom` or `disk-floor`, endings the owner chose rather than the
    environment.
- **Rejected:**
  - `sbx schedule` (Docker Sandboxes): cloud-only. It starts a cloud sandbox from a kit and cannot drive local
    sessions.
  - A documented launchd or cron recipe: it cannot skip a busy repo, import, or keep the minimum interval.
  - Queueing a tick behind a live session: there is one session per repo, and a queue would run stale work late and
    hold a process for hours.
  - A `/bin/sh` script in the plist: its load, quiet-hours and notification logic could not be tested as Go.
- **Reopened (#259):** A delegated task keeps both rules: a full machine refuses, and a task starts on `--net llm`
  (D-127).
- **Amended (#344):** `emu import --task` does not end a refused-import pause, since it deals with a task's work. An
  outcome file that does not parse counts as a pause until `emu schedule resume`: it may have held a refusal.
- **Amended (#295):** an `emu import` that exits 129, 130 or 143 was told to stop before it wrote anything. It fails
  the tick and does not pause.
- **Amended (#454):** a repo can have more workspaces, one session in each (D-725). A schedule uses the repo's own and
  skips while that one is busy (D-726).

## Sibling-project decisions (owner)

These entries answer the issues (#73, #80, #93, #97) filed from the sibling projects, the owner's other repos that use
emu. Each entry states its status. "Decided" means recorded here, not claimed to be in the code.

### Session-to-push handoff: import, review, host push; no `emu push` (#77, shared with #84) {#D-045}

- **Decision:** The supported flow is `emu import`, then `emu review`, then a push from the host with the host's
  credentials. Check attestations and verified-cache pre-push stamps are made again on the host, on the imported SHA;
  they are not carried over from the session. There is no `emu push` command. `api.github.com` stays denied in `--net
  dev`, and a session has no `gh` (shared with #84). Status: documented in docs/concepts.md.
- **Reason:** A session cannot produce a valid attestation or stamp, and an untrusted session should not be able to.
  Its gate (the repo's check script) stops at the first stage that needs Docker, and only the host's wrapper writes
  the stamp, after a pass on a clean tree. All three sibling repos agree. Gate scripts are repo files a session can
  edit, so review has to cover them before the host runs a gate from an imported branch.
- **Consequence:** The host re-runs the gate on code the owner has reviewed. Session commits are unsigned; signing
  happens on the host.
- **Rejected:**
  - `emu push`: host credentials stay out of the flow's tooling until needed.
  - Carrying attestations with a SHA check: there is nothing valid to carry.
  - Read-only `gh`, or a token with `api.github.com` allowlisted: the allowlist works per hostname, so the token could
    be sent out of the session.
- **Reopened (#259):** This stands. emu lands at most into the checked-out branch, and the owner pushes (D-128).
- **Amended (#43, owner):** emu pushes in one place only, `emu land --push`, after the owner confirms in emu-confirm.
  It pushes one confirmed commit, by object name, to `refs/heads/emu/<task>/<sha12>` (`emu/land/<sha12>` for the
  repo's own workspace) of the remote the repo's host policy names (`push_remote`), when the effective fetch and push
  URLs name the policy's repository (`push_repo`), and when, after a fresh fetch of the base, the push adds no commit
  that a host ref outside `refs/agent/` holds. It pushes with the owner's git credentials on the host, with hooks off
  and without force; it never pushes or deletes another ref and opens no pull request. There is still no `emu push`
  command, a session still has no remote, token or `gh`, and the decision's rejections stand. The repo's pre-push
  hook does not run on this push; CI on the remote is the gate after the confirmation. (D-194.)

### Docker-dependent operations are host-only; no supervised service containers (#78) {#D-046}

- **Decision:** A session has no Docker daemon. emu documents the operations it cannot do, and a repo marks those
  stages host-only. They include `docker compose`, `docker build`/`run`/`exec`/`info`, and stages that need the daemon,
  such as image boot checks, compose lanes, conformance runs and cross-platform checks in containers. Status:
  documented in docs/concepts.md.
- **Reason:** A daemon or its socket in the session would break the isolation (no caps, no-new-privileges, read-only
  root). No sibling repo needs service containers: a server a gate needs can run as a process in the session,
  installed through the image extension.
- **Consequence:** Repos keep Docker stages on the host and in CI.
- **Rejected:** A supervised "service" feature (sibling containers declared in policy, with lifecycle, caps and
  reaping): a larger feature that no case requires.
- **Amended (#111):** on the Linux VM route a repo's `docker = true` gives its sessions a rootless engine of the
  agent's own in their VM, outside the session container's profile, which stays unchanged (D-470). Every other session
  still has no daemon or socket.
- **Amended (#473):** a repo with that engine can declare services, which emu starts in it before the tool (D-747).

### Licensed read-only datasets stay host-only (#89) {#D-047}

- **Decision:** Corpus QA stays on the host and in CI. emu does not change, and no licensed data enters a session.
  Status: no work needed.
- **Reason:** The licence terms, and the risk of data leaving through dev egress: a session with `dev` egress can send
  any file it can read to an allowlisted host.
- **Consequence:** An agent cannot run or debug the corpus lanes.
- **Rejected:** A read-only named volume with `emu data import`; `--include` of the data on each run (5.1 GB per run).

### Policy `include` key (#88) {#D-048}

- **Decision:** A repo's table in the host policy file may carry an include list. It works like `--include`, and the
  flag still adds to it. Status: implemented as `include = [...]` in a `[repo]` table.
  - Policy paths are copied first, then the flag's, each once.
  - The same resolve-twice and symlink checks apply as for the flag, and a path that is build output is refused.
  - `emu policy show` lists the paths with their source.
- **Reason:** The same trust boundary as the other policy keys: the host owns the file and emu never reads it from the
  repo, so the repo cannot widen it. Without the key, the flag must be typed on every run.
- **Consequence:** A stale or tampered included path reaches every session. The agent can edit its copy, but
  gitignored paths are never imported. The copy is repeated at every `emu run`.
  - Measured on the host (a synthetic tree of 613 MB in 19,053 files, APFS, warm cache): `tar -cf` takes 1.1 s and
    writes a 654 MB staging tar to emu's temp directory; a plain `tar -xf` takes 3.8 s.
  - Extraction into the Docker volume was not measured (it needs a container session).
- **Skip-if-unchanged not done:** The only record of what the workspace holds is in the volume, which the agent can
  write. A skip would trust the agent to report its copy unchanged, and a stamp on the host cannot see an edit made in
  the session. Revisit if extraction into the volume proves slow.
- **Rejected:** Merging `include` and `context` into one key (see D-049).

### Policy `context` key: one-way, never exported (#94) {#D-049}

- **Decision:** A separate per-repo `context` key, distinct from `include`, for untracked agent-context files
  (`AGENTS.md`, `.claude/`, ...).
  - Context is copied fresh at every session start and written to the clone's `.git/info/exclude`.
  - It is never exported.
  - A path the host tracks in git is refused.
  - Status: implemented on the container route and in the macOS VM driver. The VM driver applies it after the include
    at every session start, from a record the host keeps in the store.
- **Mechanics:** At every session start, a container with no network:
  - deletes the previous copies (the paths the host recorded in `$EMU_STATE/context/<slug>`, never a list read from
    the clone) and the current paths;
  - moves in the host's copies;
  - rewrites one marked block in `.git/info/exclude`.

  A path the clone tracks (the agent ran `git add -f`) is replaced the same way, leaving the index and `HEAD` alone,
  with a warning that names it. Export and the status probe also get the context paths as patterns, so a session that
  edits `.git/info/exclude` still cannot export them. Context paths are literal names (glob characters are refused)
  and may not overlap an include path. `emu sync` does not copy context; the next session start refreshes it.
- **Reason:** The two keys mean different things. `include` brings in untracked work the agent may continue and
  return; context is one-way input. Without the exclusion, `git add -A` stages private agent configuration and every
  import blocks on risky paths.
- **Consequence:** Session edits to a context path are discarded at the next start, and untracked edits never reach
  the export commit. A context path that a session force-adds and commits does reach it:
  - import treats it as a blocking change (`context <entry>: committed in the session`);
  - only `--accept-risky` lets it through; `accept_risky_paths` does not (#184);
  - the next refresh replaces the work-tree copy, and each later import keeps blocking until the workspace stops
    tracking the path (`emu run --fresh`).
  - **Amended (#519):** one that a session force-adds and does not commit reaches it too, and blocks the same way. The
    export takes every file the session staged.
- **Rejected:** Extending `include` so that every included path is excluded and never exported. A repo could then no
  longer include an untracked draft and get the agent's edits back.

### Policy `siblings` key: read-only copies of directories beside the repo (#175) {#D-050}

- **Decision:** A repo-only key, `siblings = ["../../you/scripts"]`, lists host directories outside the repo, given
  relative to the repo root. Each is copied read-only into the session at the same position relative to the session's
  repo root, so the repo's relative symlinks into a sibling checkout resolve. For the example:
  - container route: the repo is `/work/repo`, so the copy is at `/you/scripts`;
  - macOS VM: the repo is `/Users/agent/work/repo`, so the copy is at `/Users/agent/you/scripts`.

  Both routes support the key. The copy is refreshed at every start and never exported or imported. It is
  size-capped and deny-listed like `home_seed`, by the same checker: no credential or key names, no symlink leaving the
  directory, nothing of emu's own, at most 64 MiB. A failed check refuses before anything is copied.
- **Mechanics:**
  - The container route extracts the checked copy on the host into `$EMU_STATE/siblings/<slug>` and bind-mounts each
    directory read-only at its path, in the session's container only (like the GitHub context). Nothing is written
    into the workspace or HOME volumes, so export, status and clean containers never see it.
  - The VM route queues a tar and the guest paths in the store. In the guest, the admin's `sudo` first deletes the
    paths the host's record names, then installs the copies root-owned with write bits removed. Root-owned top-level
    entries of the agent's home are left out of `home.tar`.
- **Reason:** Eight repos symlink helpers into `../../../you/scripts`. A clone that holds only commits has nothing
  there, so their gates failed with "helper missing". `include` refuses symlinks, and `context` takes only paths
  inside the repo.
- **Consequence:** The relative position is kept exactly and symlinks are never rewritten, so placement depends on
  the route's root. A container path always starts at `/`; a guest path under `/Users`. Entries that would land in the
  image, the volumes, `/emu-context`, the agent's startup files or emu's files are refused, with the route's own
  message.
- **Consequence:** A copy inside the guest's home is root-owned, so the agent cannot edit or delete it. When the
  policy drops an entry, a recovered VM clone has it deleted at the next start, using the record.
- **Rejected:**
  - Mounting the host directory itself: a live view with no size cap or deny list, so the session reads whatever the
    host adds.
  - Extracting into the workspace volume: a write outside the clone's own paths, which export can reach.
  - Rewriting the repo's symlinks: it would show as a change in every diff.
- **Amended (#19):** `../NAME`, which lands directly beside the clone in `/work` or `~/work`, is now allowed (D-184).
  The refusal of the workspace stands for every deeper path.

### Opt-in per-repo `base` ref (#81) {#D-051}

- **Decision:** A per-repo `base` policy key (a branch name), off by default, seeds the host's trunk branch into the
  clone as `refs/remotes/origin/<base>`. It is never exported. Status: implemented on the container route and in the
  macOS VM driver (first seed, `--fresh` and `emu sync`).
- **Reason:** Gates that check a range (`origin/main...HEAD`, merge-base) fail open or closed without a trunk ref.
  Trunk is normally reachable from the checked-out branch anyway, so the bundle grows little.
- **Consequence:** This is the one opt-in exception to seeding a single ref. A repo with a private trunk loses nothing,
  because the default is off; the seed carries no other branch, to avoid that leak (#29).
  - Export bundles `--branches` only. The status probe counts branches, `HEAD`, tags and stash entries (D-167) but not
    the base. So the base is never imported and never counts as unimported work.
  - No remote is configured. A detached seed stays detached; no local branch is made for the base.
- **Rejected:** Seeding trunk for every repo.
- **Amended (#398):** Export bundles only the branches, not the whole history at every import.
  - Import passes the export the host's "haves" (the commits the host already has) on stdin, through
    `workspace.ReadHostView`: the ref tips, a sample of recent history and the recorded host head, as the status probe
    gets them.
  - The bundle packs only the objects that none of the haves held by the clone can reach. It names the commits those
    objects build on as prerequisites, and `git bundle verify` refuses the bundle unless the repo holds them.
  - Every branch is still listed, including one whose tip the host already holds (listed without objects), so import
    does not prune its ref. `git bundle create` would drop such a branch, so the export script writes the bundle.
  - The pack is not thin, so the pack the host keeps is the bundle's size, and the free-space budget still bounds it.
  - No import check depends on the haves: the range that is reviewed and scanned still runs from where the branch
    leaves the host's HEAD.
  - The container export, which runs the workspace's git with the workspace writable, gets the host's commit ids the
    same way the macOS guest does.
  - On the macOS route the bundle is made when the session ends. If the host drops a prerequisite before the import (a
    deleted ref, then `git gc`), the import is refused until the next session exports again.
- **Amended (#419):** The haves go to the workspace, which the session controls. So they hold only the host's `HEAD`
  and its history, the workspace's own `refs/agent/<slug>/` refs and the recorded host head, not the ids of the host's
  other branches. Work that builds on another branch's commits is bundled in full: a seed with `--branch`, or a `HEAD`
  that moved to another branch since the seed with no host head recorded. The macOS VM export records the host head
  too, so a host far ahead of the seed does not make the status probe list the seed history.

### Policy `build_output` key (#90) {#D-052}

- **Decision:** A per-repo host policy key lists extra build-output paths. It uses the same gitignore-style anchoring
  as the built-in patterns and is never read from the repo. Declared paths count in `--max-build`, `emu ls` and `emu
  clean`; they are not exported and not counted as unimported work. Status: implemented as `build_output = [...]` in a
  `[repo]` table. Directory patterns end in `/`, and a pattern may have several components only when it is anchored
  with a leading `/`.
- **Reason:** The built-in table is fixed in Go. Large state such as `output/`, `.venv/` and `vendor/` is invisible to
  the size warning and to `emu clean`, and a session can fill the disk to the floor with it.
- **Consequence:** The host owner names the paths; the repo cannot. A declared path cannot be included. The built-in
  root-anchored patterns are also anchored at every directory that holds the language's marker file (a repo's
  `engine/Cargo.toml` gives `/engine/target/`), so a crate one directory down needs no policy entry.
- **Rejected:** Letting the repo's own files extend the table (an untrusted repo must not).

### Per-repo image extension from the host policy (#75, #87, #95) {#D-053}

- **Decision:** Per-repo tool sets come from an image extension, chosen by the host policy file and never by the repo.
  An extension is built on the pinned base image and records its own pins. `cargo-nextest`, `cargo-deny`, `just` and
  `gitleaks` go in the base image or a shared rust-dev layer. Status: implemented. The templates were built and checked
  on arm64 (image/extensions/README.md) but not run against the sibling repos' gates.
  - `[repo."/abs"] image = "NAME"` selects `~/.config/emu/images/NAME/`: a `Dockerfile` with `ARG BASE` and a final
    `FROM ${BASE}`, and a `pins` file of build arguments.
  - `emu build --image NAME` checks both, builds `emu-NAME:latest` on the local `emu:latest` with the pins as
    `emu.pin.*` labels, and checks that the result sits on the base.
  - Container sessions of that repo run the extension and refuse while it is not built. `emu policy show` and `emu
    ls` name it.
  - Three templates ship in `image/extensions/`, not enabled: `web-test`, `audio-rust`, `shell-prompt`.
  - The four shared tools went into the base image as release binaries pinned by version and sha256. There is no
    separate rust-dev layer: it would be one more image to build and keep current, for about 65 MB unpacked.
- **Reason:** The repos' tool sets are disjoint (Chromium and Postgres for a web repo, audio libraries for a plugin
  workspace, shells and Rust tooling for another), while some tools appear in several. Extending per repo keeps the
  default image, and every session's pull, small.
- **Consequence:** Every download is pinned by version, digest or checksum, with three exceptions:
  - apt packages (as in the base image);
  - Playwright's browser archives (pinned by the Playwright version);
  - the extensions' npm packages (`playwright`, `pyright`: exact version, `--ignore-scripts`, no lockfile; see
    image/extensions/README.md).
- **Consequence:** The default image grows only by the four shared tools. An extension is rebuilt by hand after `emu
  build`; until then its sessions run on the older base, with a note. A repo's Playwright version must match the
  extension's pin. Image sizes are in image/extensions/README.md. The sibling repos' gates in a session (the
  acceptance of #75, #87, #95) are not measured yet.
- **Rejected:** One omnibus `--image test` variant: it grows to the union of every repo's tools.
- **Amended by D-119:** Five more shared tools moved into the base, `go-dev` was dropped, and a plain `emu build`
  rebuilds every defined extension, so extensions are no longer rebuilt by hand.
- **Amended (#475):** templates for Java, Ruby and .NET (D-741).
- **Amended (#466):** the policy key `apt` makes emu write an extension from a list of Debian packages (D-740).
- **Amended (#22):** The `web-test` template installs Firefox and WebKit on request: `PLAYWRIGHT_BROWSERS` in its
  `pins` (default `chromium`) is a comma-separated list, because pin values hold no spaces. The Dockerfile refuses any
  other name and passes the list to both `playwright install` and `install-deps`.

### Per-path risky-import acceptance (#76) {#D-054}

- **Decision:** A host policy key lets the owner accept named risky paths per repo. It separates two kinds of path:
  - agent instruction paths (`AGENTS.md`, `CLAUDE.md`, skill directories). These are not documentation: they are
    instructions that the next agent to open the repo carries out (see #188);
  - executable paths (hooks, `.claude/hooks/`, `.pre-commit-config.yaml`, `.mcp.json`).

  The hooks subtree can be accepted apart from the rest of `.raven/`. Accepted paths are still reported and reviewed
  with `emu review`; other risky paths still block. Status: implemented as `accept_risky_paths = [...]` in a `[repo]`
  table. Entries are literal paths from the repo root (no globs, `.` or `..`), and each covers itself and everything
  below it.
- **Mechanics:** The most specific path wins.
  - A fixed list of hook and agent-settings paths (`.githooks/`, `.husky/`, `.raven/git-hooks/`, `.claude/hooks/`,
    `.claude/settings.json`, `.codex/config.toml`, `.mcp.json`, `.pre-commit-config.yaml`, lefthook files, ...)
    matches at any depth. A listed path below a named directory stays blocked unless an entry reaches at least as
    deep: naming `.raven/` leaves `.raven/git-hooks/` blocked until it is named too.
  - The settings files are on the list because they launch commands (hooks, MCP servers) as surely as a hook script
    does.
  - One path that is still blocked stops the whole import. The report names each accepted and each blocked path.
  - `--accept-risky` stays all-or-nothing.
- **Reason:** Sibling repos touch these paths in 3-5% of commits (documentation edits, skill syncs). An all-or-nothing
  `--accept-risky` would be used constantly and would wave through every other kind of risky path.
- **Consequence:** This key does not accept a path declared as context (#94). A committed change to one blocks with its
  own reason, and only `--accept-risky` lets it through (#184).
- **Blocking list and `block_paths` (#207):**
  - The compiled "agent config" list also covers omp's project `.omp/`, `.opencode/`, `opencode.json`,
    `.cursorrules`, `.windsurfrules`, `.clinerules`, `.continue/`, `.roo/`, `.aider.conf.yml`, `AGENTS.override.md`
    and `.github/copilot-instructions.md`.
  - The "editor config" list adds `.zed/`, `.idea/` and `.devcontainer/`.
  - A root `.env` or `.env.*` blocks as "environment file loaded by host tools". `.envrc` stays at review level.
  - `opencode.json`, `.aider.conf.yml`, `.zed/tasks.json`, `.zed/settings.json` and `.devcontainer/devcontainer.json`
    are executable paths too.
  - A repo key `block_paths = [...]`, with the same syntax checks as `accept_risky_paths`, adds paths the owner
    chooses. A change at or below one blocks with the reason `block_paths <entry>`. An `accept_risky_paths` entry
    strictly deeper than it still accepts the path below.
  - `.omp/` is not an executable path (no `.omp` file is known to launch commands), so naming `.omp` accepts all of
    it.
  - Unconfirmed: that omp reads `.omp/` and `.env` from the project comes from `docs/design/omp-and-shared-logins.md`
    (`dirs.ts:658`), not from omp's source. The other tools' paths come from the issue's list, not from their
    documentation.
- **Rejected:**
  - Keeping `--accept-risky` all-or-nothing: acceptable only for repos that never hit the list.
  - Letting an entry equal to or above a `block_paths` entry accept it: it would undo the block in one line.
- **Reopened (#259):** This stands. The landing confirmation shows every accepted path (D-129).

### Host-brokered GitHub context (#84) {#D-055}

- **Decision:** `emu run --issue N`, `--pr N` and `--issues` run `gh` on the host and place the content, read-only,
  outside the repo. A per-repo `issues_repo` key names the issue tracker. The session writes drafts, each with front
  matter, to an outbox. After the owner confirms, `emu outbox` carries them out with the host's `gh`, limited to that
  repo: new issues, comments, adding and removing labels, and closing (#80's verbs). Status: implemented on the
  container route (`internal/ghctx`) and in the VM driver, including the extra verbs and the JSON snapshot
  (owner-approved).
- **Mechanics:**
  - The host's `gh` runs with `-R <issues_repo>`, outside the repo. The rendered Markdown goes to an emu temp
    directory bind-mounted read-only at `/emu-context` (`$EMU_CONTEXT`). It is outside the workspace and HOME
    volumes, so export, the status probe and import never see it.
  - Each file opens with a header marking it as untrusted input, and holds the GitHub text between BEGIN and END
    lines that carry a random marker.
  - `--issues` keeps an index of every open issue (up to gh's limit of 1000) and the bodies up to 2 MiB, and states
    any cut.
  - A hardened container with no network and HOME read-only reads the drafts in `/home/agent/emu-outbox/`, as a tar
    of regular files only.
  - The host refuses unsafe names, unknown front-matter keys and control characters, and checks labels against `gh
    label list`. It asks per draft (or takes `--yes`), passes the body on stdin, and records filed drafts by checksum
    in `$EMU_STATE/outbox/<slug>.json`.
  - An operation on an existing issue first looks it up with `gh issue view`. It refuses a missing number, a pull
    request (gh answers for those too; the URL tells them apart) and an issue that gh reports at another repository.
  - `--issue N` and `--issues` also place `issue-N.json` and `issues.json` (schema `emu-github-issues/1`), with the
    same cap, a `truncated` flag, a per-issue `body_omitted` and an `untrusted` field.
- **Inside the block (#210):**
  - Every line of GitHub text is quoted with `> `. No body line can then start at column 0 and pose as emu's
    `### Comment N by ...` or `### #N:` heading, or as a marker line.
  - Items, comments, reviews and the `--issues` index name the author with GitHub's `authorAssociation` (`OWNER`,
    `MEMBER`, `COLLABORATOR`, `CONTRIBUTOR`, `NONE`). `issues.json` carries `author` and `author_association`. The
    association says who wrote the text, not that it is safe. It is not a filter; filtering by author stays out of
    scope.
  - One issue or pull request file is capped at 512 KiB. The body is kept (cut only if it alone exceeds the room),
    with the newest comments and reviews that fit, and the header states the cut.
  - `HostGH.Run` kills gh past 32 MiB of output.
  - `--issue N` and `--pr N` refuse an item whose URL is not that number in `issues_repo` (a transferred issue, or an
    issue number that is a pull request), as the outbox does for writes.
- **Reason:** The issue is the task, and follow-ups must not be lost, but no token and no `api.github.com` access may
  enter a session. Issue and PR text is untrusted input and is marked off as such.
- **Consequence:** There is no live round trip, and there is one more host command.
  - A session can claim, comment on, relabel and close issues of its `issues_repo` only through the owner's
    confirmation. Pull request, release and workflow operations stay host-only.
  - Project scripts read the JSON snapshot instead of calling `gh`.
  - Repo-specific issue conventions (required label prefixes, body templates) are not checked.
  - The verbs beyond `create` are tested only with a fake `gh`.
- **Rejected:** A read-only token plus `api.github.com` on the allowlist; leaving the human to paste and file.
- **Decision (implementer):** The draft format stays one Markdown file per operation. An `op:` front-matter key takes
  one value from a fixed list (`create`, `comment`, `add-label`, `remove-label`, `close`) and defaults to `create`. The
  other ops take `issue: N` as a plain number. Each op accepts exactly its own keys and body rule: a body for
  `comment`, none for the label ops, an optional closing comment for `close`. Anything else refuses the draft.
  - **Reason:** Existing create drafts stay valid byte for byte, so their checksums, and the filed record, do not
    change. The reader in the session and its `*.md` limits need no change. A fixed key set per op refuses a
    half-formed operation instead of guessing.
  - **Rejected:** A separate JSON or YAML op file (a second parser and file kind in the session reader); several ops
    per file (one confirmation and one record entry would cover several GitHub writes).
- **Decision (implementer):** Before confirming an op on an existing issue, the owner sees, all sanitized: the op,
  `issues_repo`, the issue number with its current title, state and labels (fetched with the host's `gh`), the labels
  the draft adds or removes, and the body. The question names the action (for example "File c.md as a comment on
  owner/name#12?"). `emu outbox --show` shows only the number and does not call `gh`.
  - **Reason:** The number alone does not show which issue a comment or close lands on. `--show` keeps working
    without `issues_repo` or network. The closing comment goes to `gh issue close --comment=` as one argument, because
    that command has no `--body-file`. Splitting it into a comment and a close would be two writes behind one
    confirmation.
- **Decision (implementer):** On the VM driver the context goes into the guest as one tar over the guest admin's ssh.
  There `sudo` replaces `/private/var/emu-context` with it, then runs `chown -R root:wheel` and `chmod -R a=rX`.
  `EMU_CONTEXT` names that path. The tar is built in memory from emu's temp directory and never written to the store.
  A session never takes over a killed session's clone (#202), so there is no earlier copy to delete.
  - **Reason:**
    - The agent cannot make a root-owned directory. The admin key and its passwordless sudo are already in every
      clone from `golden provision`, so no golden needs provisioning again.
    - `/private/var` is root-owned and outside the agent's home and the clone. So `home.tar`, `repo.tar`, export and
      status never hold it, and the agent cannot plant a symlink in its place.
    - The store keeps unimported work and is backed up; GitHub text has no reason to be in it.
  - **Consequence:** Sessions with these flags log in as the guest admin for that one step, an exception to design
    4.2, where sessions use only the agent key. They need `admin-user` from `emu vm golden create`.
  - **Rejected:** An agent-owned directory with mode 444 files (the agent could chmod them back); a sudoers rule
    letting the agent run a root extraction script (a root parser of input the agent supplies, and a golden change);
    writing the tar into the store's `pending/` (it would outlive the run that placed it).
- **Decision (implementer):** On the VM driver, `emu outbox` reads `emu-outbox/` on the host, as tar data from the
  store's `home.tar`.
  - It reads regular `*.md` entries one level deep, within `MaxDraftBytes` and `MaxDrafts`, and counts the rest as
    skipped. Symlinks and hard links are entries and are never followed. An `emu-outbox` that is not a directory
    reads as empty.
  - Drafts become readable once a session's export is committed. While a session runs, `emu outbox` lists the
    previous session's drafts with a note. While a clone is left unexported, it refuses with `try: emu import`.
  - **Reason:** Model A writes the store only at stop, and booting a VM (a slot and about 14 s) just to list drafts is
    out of proportion. Recovery already exists in `emu import` and the next `emu run`.
  - **Rejected:** Booting the leftover clone from `emu outbox` (a slot and a VM boot for a read); reading a live guest
    over ssh (the session's agent could change the outbox mid-read, and a second ssh into a live session is a new
    path).

### Imported commits: gitleaks and `verify` (#96) {#D-056}

- **Decision:** `emu import` runs `gitleaks` (a secret scanner) over the imported range on the host. The import
  report and `emu review` show the result, and say so when `gitleaks` is missing. A per-repo `verify` command also
  runs against each imported branch in a container with no network, and `emu review` flags a failure without
  blocking.
  - Status: both are implemented. `verify` is the repo-only `verify` policy key on the docker route, with unit tests
    and one integration test (`TestContainerVerifyFlagsWithoutNetwork`). The macOS VM driver reports it as not run.
- **Reason:** The scan reads data and runs nothing from the repo. A secret in a pushed public commit is not undone by
  CI failing. The verify command runs untrusted code only inside the session's own boundary.
- **Consequence:** The verify container uses export's profile (`--network none`, `hardenArgs`) with a session's caps.
  It runs from the repo's session image, as the agent user, with no provider keys, no HOME or workspace volume and no
  host path mounted. The branch arrives as a one-ref `git bundle` on stdin.
  - Dependencies must be in the image or vendored.
  - A branch can change the scripts the command calls, so a pass is only as good as those files. The import lists
    them for review.
- **Consequence (#252):** The in-session checks (commit hooks, the import pre-check and emu-verify; see D-133,
  D-143..D-145) are feedback for the agent. Only import's run counts.
- **Rejected:** Documentation only (it runs untrusted build scripts on the host).
- **Decision (implementer):** `verify` runs during `emu import`, after the refs are written, not later in `emu
  review`.
  - **Reason:** Import already holds the workspace lock and knows which backend it exported from, which decides
    whether and how the command runs. Review stays read-only and fast. Running after the refs are written means a
    result can never change which refs are written. An import interrupted during verify leaves the refs written and
    the branch without a result, which review states.
  - **Rejected:** Running in review (every review would start containers, and review has no backend to ask); running
    before the block decision (wasted on a blocked import).
- **Decision (implementer):** The limits are fixed: 30 minutes of wall-clock time, `--pids-limit 2048`, and the last
  8 KiB of output kept (20 lines shown in text, all of it in `--json`). `--cpus` and `--memory` are the repo's `cpus`
  and `mem`, as its sessions get them from policy. No new policy key sets them.
  - **Reason:** The caps a repo's sessions get already state what the owner lets that repo use. A separate timeout key
    can be added when a real check needs more than 30 minutes.
  - **Rejected:** `verify_timeout` and output-size keys now (no repo needs them yet).
- **Decision (implementer):** Results are stored per commit in `$EMU_STATE/verify/<slug>.json`, each with the command
  it ran. An import reuses the result for a branch tip that already has one for the same command. It runs anything
  else again: a moved branch, a changed `verify` value, or an earlier "not run" (Docker down, image not built). The
  file is rewritten to hold only the current tips. Rebuilding the image does not make it run again.
  - **Reason:** An unchanged commit with an unchanged command gives the same answer, up to the image. Re-running a
    long gate on every import of an unchanged branch costs minutes.
  - **Rejected:** Keying on the branch name (a moved branch would show the old commit's result); re-running every
    branch on every import.
- **Decision (implementer):** `emu review` shows a result only when its commit is the branch tip and its command is
  the policy's current one. Otherwise it says there is no result and that `emu import` runs it.
  - **Reason:** A stale result, for a moved branch or for a command the owner has since changed, would vouch for code
    it never ran on.
- **Decision (implementer):** The backend that ran the export decides (`Driver.Verify`), so no route check sits
  outside a driver. The docker driver runs the command in a fresh container. The macOS VM driver returns "not run"
  with the reason. A non-zero exit, including docker's own 125, flags the branch; only a `docker run` that never
  started counts as "not run".
  - **Reason:** An agent-written script that exits 125 must not turn a failure into "not run".
- **Reopened (#259):** This stands. In-session checks are feedback only, and "not run" is never shown as passed
  (D-130).
- **Amended (#15):** `--network none` is replaced. The verify container runs on a network of its own whose only other
  member is emu's read-only registry proxy, with a dev session's registry settings, so dependencies no longer have to
  be in the image or vendored (D-181). The integration test is now `TestContainerVerifyReachesOnlyTheRegistryProxy`.
- **Amended (#16):** the macOS VM driver no longer reports verify as not run. It runs the command in a throwaway clone
  of the newest golden, in a VM slot of its own, with the registry proxy as its only network, and deletes the clone
  after the run (D-186). It is not run only when no slot is free or the VM cannot start.
- **Amended (#41):** the 30-minute limit is the default. A repo's `verify_timeout` sets it from 5 minutes to 4 hours,
  and its `verify_allow` lists hosts the run also reaches through emu's proxy (D-191).
- **Amended (#295):** SIGINT, SIGTERM or SIGHUP during the run no longer ends the import. The run is cancelled, the
  branch and those still to run are stored as not run, and the import finishes with exit status 0, so a task is not
  recorded as refused and a schedule is not paused.
- **Amended:** the scan reads every file under every name (`--no-renames`), and each git setting that could change the
  patch or commit headers gitleaks parses is set on its command line or in its environment. A file whose name ends in
  a backslash fails the scan, since gitleaks passes over it silently. Such a name anywhere in the range, a deleted
  file included, also keeps every finding a merge took from the host, because gitleaks can then name the wrong commit.
- **Amended (#476):** on the container route HOME is an anonymous volume removed with the container, as `/work` is, and
  no longer a 1 GiB tmpfs that spent the run's memory. No state is shared between runs. No free-space floor covers a
  verify run (`min_free` is a session's), so its time limit is what bounds the two volumes.
- **Amended (#483):** on the container route a verify run has the repo's `min_free` floor, as a session does. It is
  labelled for `emu reap`, killed below the floor and reported as not run.

### `omp` stays on the host; sessions run claude, codex and gemini (#85, option A; superseded by #180) {#D-057}

- **Decision:** `omp` is not a session tool. It runs on the host and drives `emu run`. Sandboxed work runs `claude`,
  `codex`, `gemini` or `shell`, so model routing across providers (`[A]/[G]/[O]/[S]` workers) applies to dispatch on
  the host, not to an agent inside a session. Owner decision.
  - Owner-level config reaches a session through the global `home_seed` key (one-way, credential stores refused).
  - Amended (#457): an attended run offers to set `home_seed` once while the policy leaves it unset (D-661).
  - docs/reference/mcp-servers.md "MCP servers in a session" states that the image does not ship `semgrep` or
    `mcp-language-server`, and that a repo must not depend on servers the session lacks.
  - Status: superseded for the session tools by "omp is a session tool" (#180). There the forwarder holds omp's
    credentials, and egress follows omp's providers. The `home_seed` decisions below stand.
- **Reason:** `omp` logs in with OAuth subscription tokens kept in HOME, which the key forwarder (#124, #137) does not
  cover, so a sandboxed `omp` would put readable credentials back into the session. It would also widen `llm` egress to
  every provider it routes to.
- **Consequence:** A repo whose workflow dispatches sub-agents by model states that the routing happens on the host.
- **Rejected:** B: `omp` as a fifth tool (OAuth tokens in the session HOME, wider egress, more pins); C: a generic
  custom-harness tool.
- **Decision (implementer):** The key is `home_seed`, global only: a list of `{ from, to }` tables.
  - `from` is `~/PATH` or an absolute host path.
  - `to` is a path relative to the session's HOME. It is optional for a source inside the owner's home (the copy lands
    at the same relative path) and required for one outside it.
  - In a `[repo]` table it is an unknown key.
  - **Reason:** Tables carry a destination without a separator inside a path string, and the `~/` form keeps the
    common entry short. A global key means no repo chooses what of the owner's home its sessions get.
  - **Rejected:** A list of strings with a `SRC:DEST` separator (paths containing that character could not be named);
    a per-repo key (the issue requires global).
- **Decision (implementer):** A file on the deny list inside a listed directory fails the run, naming the path; it is
  not skipped. The total is capped at 64 MiB. The deny list (full list in docs/reference/owner-config.md) matches:
  - names, in any path component and ignoring case: logins, token files, keys and key stores, `.env*`, session,
    transcript and history stores, databases;
  - well-known paths below the home (`~/.config/emu`, `~/.claude/projects`, `~/.config/gh`, ...);
  - emu's config, state and temp directories.
  - **Reason:** A credential in a listed directory means the entry is too broad. A skip, even a printed one, leaves a
    run that looks complete; failing makes the owner list narrower paths.
  - **Rejected:** Skipping with a printed list.
- **Decision (implementer):** Skill and agent-definition directories (`~/.claude/skills`, `~/.omp/agent/agents`) can
  be copied.
  - **Reason:** The worker definitions are the reason for the key: without them an omp session has no workers. The
    copy is one-way. The agent can edit its own HOME copy, which lasts only until the session ends and never reaches
    the host or the next session.
  - **Consequence:** An edited skill can steer the rest of the session that edited it, as any file the agent writes
    can.
  - **Rejected:** Refusing executable instructions (the routing would not work).
- **Decision (implementer):** The refresh runs at every session start, from a record on the host of the files it
  placed (per file, not per entry).
  - It deletes the recorded paths, then moves each new copy in and prints it. The host records only the printed paths
    it asked for.
  - A new destination that HOME already holds and the record does not name is left alone and named.
  - A path below a symlink or a non-directory in HOME is neither deleted nor written.
  - A recorded path the session turned into a directory is deleted whole.
  - **Reason:** Per-file records let a tool's login next to seeded settings survive, as well as a file the session
    adds to a seeded directory. Recording only what was placed means nothing the session wrote can make a later
    refresh delete it. Replacing a recorded path, whatever it now is, keeps the session from blocking the next seed.
  - **Consequence:** Directories the refresh created stay, empty, when their files go. A file the tool wrote before
    its path was listed blocks that seed until it is removed.
  - **Rejected:** Deleting whole entries (that would delete tool state written inside a seeded directory); reading
    what to delete from HOME.
- **Decision (implementer):** A session can never switch off the refresh for a path (#205).
  - A symlink or a file that is an ancestor of a seeded path, or the destination itself, is removed (`rm -f`, which
    fails the script on error) and the host's copy is placed. Only a real directory ancestor is kept.
  - A regular file or directory the record does not name is still left alone. But on the docker and VM drivers the
    host compares the paths the script reports placing with the paths it sent, and refuses the session start, naming
    any missing one. The "seeding HOME" message is printed after that check.
  - **Reason:** Otherwise a session that leaves a symlink where `~/.claude` was keeps its own instructions and settings
    for every later session, while each start reports seeding: the script exits 0 and the record drops the path.
  - **Consequence:** A file the tool wrote at a newly listed path refuses the start until it is removed.
  - **Rejected:** Keeping the skip with a louder stderr line (the session still keeps its copy); replacing regular
    files too (that loses a tool's own file at a path the owner just listed).
- **Decision (implementer):** The macOS VM driver applies `home_seed` too, through the host store.

### One VM session per repo; parallelism inside via worktrees (#103, option A) {#D-058}

- **Decision:** One VM session per repo. The agent harness fans out into git worktrees inside it.
  - Export captures each linked worktree's uncommitted state as `emu-wip-worktree/<worktree>`. (git cannot hold
    `emu-wip-export/<worktree>` beside the main tree's `emu-wip-export`.) Export fails, naming the path, when a
    worktree cannot be exported.
  - Worktrees live inside the clone. Committed `wt/*` branches appear in `refs/agent/<slug>/`.
  - Status: implemented on the container and macOS VM routes. This covers export, the unimported-work measure that
    `ls`, `rm` and `gc` use, and `emu clean` and the build-size measure. These last two cover each linked worktree's
    build output and name any worktree they cannot reach.
  - Not done: the memory and wall-time measurements with 2 and 3 builds, and the `vm_cpus`/`vm_mem` recommendation
    for the sibling Xcode app repo.
- **Reason:** This is closest to the per-repo lock model, and the 2-VM cap makes several sessions per repo
  self-defeating.
- **Consequence:** Parallel builds share the guest's vCPUs. A worktree the export cannot reach (outside `/work` in a
  container; outside the clone once a VM session has ended) has its uncommitted work named but not exported, and its
  metadata pruned. `emu-wip-worktree/*` belongs to emu and is rewritten at every export.
- **Rejected:** B: several sessions per repo (breaks the lock, naming and ref namespace; revisit if the 2-VM cap
  rises); C: parallel agents stay on the host.

### Golden simulator runtimes from a host list (#98) {#D-059}

- **Decision:** A global-only `vm_runtimes` key names the iOS simulator runtime versions the golden carries. The
  default is the host's newest ready runtime. The key is part of the golden's digest. A version the host lacks is an
  error that names the versions it has. Devices stay the repo's (`simctl create` as `agent`); emu's `agent-iphone` is
  made on the newest listed runtime.
  - Status: implemented in `emu vm golden provision` and `emu vm doctor` (which prints each runtime's device types),
    and provisioned on a real VM.
  - Not measured: the golden size and provision time with 27.2 + 27.1 (+ 18.6), and the memory of a full `just test`
    with two simulators.
- **Update (#176):** An entry may name a platform, `"watchOS 27.2"` (iOS, watchOS, tvOS, visionOS; a bare version
  stays iOS).
  - The key stays a plain list of strings, so `vm_runtimes = ["27.2", "watchOS 27.2"]` reads as the host's own runtime
    names and existing policies parse unchanged. A table form would break them.
  - The iOS runtime is always carried. A watchOS one adds a paired `agent-watch` device.
  - Not yet provisioned on a real VM.
- **Open (owner):** Whether 18.6 is carried for the StoreKit lane, or that lane stays host-only. The key carries
  whatever is listed.

### Golden tool set: pinned, root-owned, host-global (#99) {#D-060}

- **Decision (implemented as the issue recommends; owner to confirm):** One host-global tool set in `[[vm_tools]]`,
  not a per-repo golden variant.
  - Release archives are pinned by URL and sha256, checked on the host and again in the guest.
  - npm and pip packages are pinned at an exact version. Their dependencies are resolved at provisioning and recorded
    beside them.
  - Everything is root-owned under `/usr/local/emu-tools`, and reached through root-owned wrappers in a root-owned
    `/usr/local/bin`. Each wrapper execs its command by its real path. They are not symlinks: XcodeGen finds its
    `SettingPresets` beside its unresolved path, and through a symlink every target loses `PRODUCT_NAME`, as seen in a
    real VM.
  - The set is part of the golden's digest and of `/etc/emu/manifest`. `emu vm doctor` checks each command's
    ownership and version.
  - The agent CLIs are installed from `image/clis`' lock when the set provides Node. A test fails when the two pin
    sets drift apart.
  - **Amended (#463):** every golden has Node, so every golden has the agent CLIs (D-690).
  - Status: implemented and provisioned on a real VM. The package installs run unprivileged and without install
    scripts, under the vm-pf rules (#201; see "Golden package installs run as `_emu-build`").
- **Reason:** The VM route has one global image and a 2-VM cap; a variant per repo costs 47 GB or more each. There is
  no Homebrew and there are no new proxy hosts: archives come over the host's network, and packages through the dev
  profile's proxy.
- **Open (owner):** Host-global versus per-repo for the VM route, to be decided with #75/#95 (the container route
  chose per-repo image extensions). npm and pip dependency trees beyond the agent CLIs' are not hash-pinned; #201
  shows their changes instead.

### Ad-hoc signing through `XCODE_XCCONFIG_FILE`, no repo change (#100, option 1) {#D-061}

- **Decision (implementer, from xcodebuild(1); owner to confirm):** Option 1, without the `xcodebuild` wrapper. The
  golden's `/etc/zshenv` exports `XCODE_XCCONFIG_FILE=/etc/emu/adhoc.xcconfig`. xcodebuild(1) states that the settings
  in that file "override all other settings, including settings passed individually on the command line", so they win
  over a target's Automatic signing style and team. Status: provisioned. The proof (`TestVMProofAdhocSigning` with
  `vm/host/proof/adhoc-signing.sh`, docs/design/vm-driver.md step 5) is written but not run.
- **Consequence:** A repo cannot get real signing in a session, and a script that clears the variable loses the
  default. If the proof fails on precedence, the fallback is the issue's root-owned `xcodebuild` wrapper.
- **Rejected:** Option 2 (every Apple repo would repeat the opt-in).

### Out-of-repo helper scripts: the repo vendors them (#101, option 1) {#D-062}

- **Decision (owner):** The sibling Xcode app repo copies its simulator-setup script into its own `scripts/`. Status:
  no emu work. Option 2, a policy key that places directories from outside the repo in the session, was not adopted
  for this case. The `siblings` key (D-050) later added read-only copies of directories beside the repo, for repos
  that symlink into a sibling checkout.

### Host conveniences: `policy check`, `denied --allow`, command-sourced keys (#107) {#D-063}

- **Decision (implementer):** Three conveniences:
  - `emu policy check` calls `proxy.MatchHost`, which uses the rendered proxy's allowlist matching
    (`baseEntries`/`coveringEntry`), so the answer cannot drift from enforcement.
  - `emu denied --allow` edits `policy.toml` as text (appending to the array, or adding the key at the top of the
    file) and parses the result before replacing the file, so comments and other keys survive. It refuses a host the
    profile already allows, and without a terminal it needs `--yes`.
  - A key in `~/.config/emu/env` can be `NAME!=COMMAND`. `NAME!` is not a valid variable name, so it is never read as
    a literal value. The one reader (`tool.ProviderEnv`, used by the container and VM routes) runs the command on the
    host at session start.
- **Consequence:** The env file may run host commands, so it stays owner-only (already enforced) and is the only place
  commands are read from; repos and policy tables cannot name one.

### Publishing a session port on its own loopback address (#108, options a and c) {#D-064}

- **Decision (owner):** `emu run --publish PORT` (repeatable) and a repo-only policy key `publish = [3000]`, which the
  flag adds to, publish a port from the guest. It appears at the same port on a loopback address that belongs to that
  session alone, `127.0.0.N` (N >= 2), never `127.0.0.1`/`localhost` or `0.0.0.0`. The banner prints each URL and
  suggests a separate browser profile. Policy may set this key, unlike `--yolo`, because publishing is inbound only
  and grants the agent nothing.
  - Status: implemented in the VM driver (`-L` on the session's tunnel ssh) and on the docker route (#145, below).
  - Verified on a real VM: the page was served on `127.0.0.2`, `127.0.0.1` refused, other sessions could not reach
    it, and the address was released at session end. A second publisher at the same time needs `127.0.0.3` aliased
    and was not run.
  - After `kill -9` of `emu run`, the binding lives about 50 s on the VM route: the guest keeps serving during the VM
    process's 30 s shutdown wait, then the tunnel `ssh` lingers.
- **Mechanics (implementer):** `emu run` leases the address with a non-blocking `flock` on
  `$EMU_TMP/locks/publish-<addr>`. It takes the first of `127.0.0.2`-`.254` that no live session holds, and holds it
  for the session. Each port is probed by binding it at that address. A port in use moves on to the next address.
  `EADDRNOTAVAIL` (macOS configures only `127.0.0.1` on `lo0`) fails before seeding with
  `try: sudo ifconfig lo0 alias <addr> up`.
- **Reason:** A `flock` is the same mechanism as the per-repo lock. The kernel drops it when `emu run` ends or dies,
  so a lease never goes stale and reap has nothing to release. The bind probe tests exactly what the listeners need,
  works the same on both routes, and needs no parsing of `ifconfig`. emu does not add the alias itself: that needs
  root, and it changes the host's network configuration.
- **Consequence:** Each publishing session running at the same time needs one alias, which lasts until reboot.
- **Docker route (#145, owner-approved):** An exec relay. `emu run` listens on `127.0.0.N:PORT` itself and relays
  each connection with `docker exec -i <session> /usr/bin/socat - TCP:127.0.0.1:PORT` (socat comes from #144), at
  most 64 at once per port. Listeners close at session end. The session network stays `--internal`.
  - **Amended (#306):** socat runs with `-t 30`. Its default stops the relay 0.5 s after the client stops sending,
    which cut off slow replies. A client that has gone looks the same, so 30 s also bounds how long an idle abandoned
    connection holds one of the 64 slots.
- **Measured (#147, docker route, `--cpus 2`, shared box at load about 2):**
  - A new connection costs about 26 ms more through the relay than inside the session (median 25.8 ms, p95 27.2 ms
    over 50 requests).
  - A six-request Vite page load costs about 40 ms more.
  - A Vite HMR (hot module replacement) update over the relayed WebSocket arrives in about 3 ms.
  - These figures are far under the thresholds for a sidecar (median overhead above 300 ms, or HMR slower than 1 s),
    so the exec relay stays and the sidecar (#148) stays deferred.
  - The VM route was not measured.
- **Reason (docker route):** `docker exec` reaches the container through the Docker daemon, not the session network,
  so the relay opens no egress and connects only to the session's own `127.0.0.1`.
- **Rejected:**
  - (b) `127.0.0.1`: it shares `localhost`'s cookie jar.
  - (d) Previewing after `emu import`: it runs agent code on the host.
  - `-p` plus a normal network: it grants egress. Docker drops `-p` on networks that are only `--internal` (moby
    discussion #53256), so publishing that way needs a network that can reach the internet.

### Unattended use: `--no-input`, one refusal format, destructive commands need `--force` (#111, items 1, 3, 4) {#D-065}

- **Decision (implementer):** `--no-input` is a global flag. `ParseCommand` strips it wherever it stands before a `--`
  (`emu --no-input rm`, `emu rm --no-input`) and sets one switch in `sys`. The table declares it once, on the root,
  and the completion scripts add it to every command.
  - A `sys.Console` (stdin, a prompt stream, whether stdin is a terminal, and the switch) is the only place emu asks a
    question. `Gate` refuses before anything is read when there is no terminal or `--no-input` is set, so a piped or
    closed stdin can never block.
  - Every refusal is a `sys.Refusal{What, Try}`, printed as `error: <what>` then `  try: <command>`.
    `Refusal.Error()` carries both lines, so `main` needs no special case, and usage errors keep their own
    usage-print path.
  - `TestEveryRefuseSiteNamesACommand` parses the sources: each `sys.Refuse` names an
    `emu`/`git`/`sudo`/`brew`/`${EDITOR:-vi}` command, and no try line is written by hand.
  - The import refusal names its cause (risky paths, secret scan, or both); `--accept-risky` overrides all of them.
  - The try line of the three security gates names the review, not the override, and their overrides need a terminal
    (#188, next entry).
- **Decision (implementer):** One `--force` covers both meanings on `rm`, `run --fresh` and `clean`/`gc --delete`:
  "do not ask" and, where the command checks for it, "discard unimported work".
  - The alternative, `--yes` for the question and `--force` for the work, would make a scheduled `emu rm` need two
    flags, and make `--yes` mean "delete" on some commands and "add a host" on others.
  - `--yes` stays for the confirmations that delete nothing (`outbox --file`, `denied --allow`, `schedule add`).
  - `gc` never deletes unimported work, so `gc --delete --force` only skips the question.
- **Decision (implementer):** On a terminal, the destructive commands ask `[y/N]` before deleting. Without a terminal,
  or with `--no-input`, they refuse unless `--force` is given. The refusal for unimported work names `emu import`, the
  safe fix. The refusal for work that cannot be measured names the same command with `--force`. `sys.Rerun` builds
  that command from the command line `ParseCommand` recorded, placing `--force` right after the command name so it
  cannot land after a `--`.
- **Not done:** `emu run --fresh` asks even when the repo has no workspace yet (the driver cannot tell before the
  clone is destroyed). The two `emu clean` language refusals, and a few message-only errors that stop the user without
  a single fixing command (`--lang NAME` needs a value), stay `sys.Errorf`.
- **Decision (helper containers):** Every helper container (`helperArgs`: size, clean, home_seed refresh, outbox,
  seed, sync, export, status probe, context) clears the image entrypoint with `--entrypoint ""`. Only a session runs
  `emu-entrypoint`.
  - **Reason:** The entrypoint seeds rustup state into HOME from the base image. A HOME first touched by a helper (for
    example `emu size`) would get the base toolchain instead of the repo image's, and helpers with a read-only HOME
    would print `mkdir: cannot create directory '/home/agent/.rustup'`. The entrypoint also skips seeding quietly when
    it cannot write there.
  - **Rejected:** A per-helper `--entrypoint bash` (every helper already names its command).
- **Reopened (#259):** The rule covers task workspaces; no task verb passes `--force` (D-131).

### Host agents: security refusals name the review, overrides need a terminal (#188) {#D-066}

- **Decision (owner):** Refusals at the three security gates name the command that shows what is being refused,
  never the override:
  - a blocked `emu import`: the blocked branch's `git -C REPO log -p --no-ext-diff --no-textconv HEAD..SHA` (a blocked
    import writes no refs, so `emu review` cannot show it);
  - `emu denied --allow`: `emu policy check HOST --net NET`;
  - `emu outbox --file`: `emu outbox --show NAME REPO`.
- **Decision (owner):** The overrides (`--accept-risky`, `denied --allow --yes`, `outbox --file --yes`) refuse when
  stdin or stdout is not a terminal or `--no-input` is set, unless the host policy key `unattended_overrides` names
  them: `["allow"]` globally (one proxy serves every repo), `["accept-risky", "outbox"]` in a `[repo]` table. Unknown
  values and values at the wrong level are policy errors. `emu policy show` lists the key. One implementation,
  `sys.Console.Override`, sits beside `Gate` and `Confirm`.
- **Decision (implementer):** `--accept-risky` is checked when it would let a blocked branch through
  (`Acceptance.Override`), not at parse time, so its refusal can name the blocked branch's review. An unattended
  `--accept-risky` on a clean import does nothing and passes.
  - `--json` of `emu review`, `emu outbox` (the listing only), `emu denied` and `emu allowed` carries
    `"untrusted": true` on each object that holds session text. `emu ls --json` has no session text and no marker.
  - When stdout is not a terminal, text reports wrap the commit list, the diff, a verify tail and a draft body in
    `-----BEGIN/END SESSION-AUTHORED <WHAT> <nonce>-----` lines (`sys.Fence`, one random nonce per run).
- **Reason:** A host agent with the owner's credentials (omp driving `emu run`, see "`omp` stays on the host") reads
  text the session wrote: run output, commit subjects, verify output, drafts. A `try:` line that is the override, or
  an instruction planted in that text, would let it import blocked hook changes, widen the allowlist or file drafts
  with nobody reviewing.
- **Consequence:** A script or agent that relies on `--yes`/`--accept-risky` without a terminal is refused until the
  owner names the step in `unattended_overrides`. `emu schedule` never passes the overrides and is unaffected. Limits:
  - an agent run inside a pseudo-terminal still passes the check;
  - the markers label text; they do not confine it;
  - once a branch is merged, its files are in the host tree.
- **Rejected:**
  - Keeping the override in `try:` and relying on the What text: the agent follows the command line.
  - A per-command environment variable instead of a policy key: an instruction planted in the session can set one;
    the policy file is the owner's.
  - Refusing `--accept-risky` before the import runs: its refusal could not name the branch.
- **Amended:** the blocked import's command is `git -C REPO log -p --root --diff-merges=separate
  --ignore-submodules=none --text --no-ext-diff --no-textconv HEAD..SHA`, which shows merge, root commit and submodule
  changes.

### Removing the last workspace drops the outbox record, keeps the verify record (#117) {#D-067}

- **Decision:** When `emu rm` or `emu gc --delete` removes a repo's last workspace, it also deletes
  `$EMU_STATE/outbox/<slug>.json`. `$EMU_STATE/verify/<slug>.json` stays.
  - "Last" means the inventory is complete and nothing of the slug is left: the same condition that drops the
    last-use record.
  - The deletion goes through `workspace.DropRecords`. `workspace.OutboxRecordPath` is the one place that builds the
    path, shared with `emu outbox`.
  - A missing file is not an error; any other failure warns.
- **Reason:** Drafts live in the session HOME, which rm deletes. Afterwards the filed record guards nothing and could
  wrongly refuse a new, identical draft as already sent. The verify record is keyed by commit and describes
  `refs/agent/<slug>/*`, which survive rm.
- **Rejected:** Keeping both records (stale filed state refuses a legitimate draft); deleting both (loses the verdict
  on refs that still exist).
- **Consequence:** A repo whose inventory was incomplete keeps all its records.

### `emu outbox` reads every route that holds state (#118) {#D-068}

- **Decision:** `emu outbox` finds every backend whose `Inventory` holds a workspace for the repo's slug (as `ls` and
  `rm` do) and reads each one's drafts.
  - With more than one route, drafts are labelled by route (`docker`, `macOS VM`).
  - With no state anywhere, it reads the repo's own route.
  - `--show` takes the first route that holds the draft.
  - `--file` files route by route, reloading the filed record between them.
  - There is no `--force-linux`: no command but `run` has it, and reading every route makes it unnecessary.
- **Reason:** Reading only the route that `For(root, false)` picks would hide drafts left on the other route (after
  `--force-linux`).

### The VM route measures build output in the booted guest, for `--max-build` only (#119; moved to the session end by D-170) {#D-069}

- **Decision:** After the workspace is in the guest and before the tool starts, a VM session runs
  `wsscript.SizeScript` over the build-output patterns. It is the script the container route's `Size` and `clean`
  use, and it covers the main tree and linked worktrees. The session prints the usual `--max-build` warning; a failed
  measurement warns and the session goes on. A limit of 0 measures nothing.
- **Decision:** `Driver.Size` still reports the home.tar caches, and its type is unchanged. Between sessions the store
  holds no build output (export removes it before the clone is taken) and no guest exists. `emu ls` and `emu clean`
  never boot a VM to measure, so their build-output figure there is 0 by construction, not unknown.
- **Reason:** Build output exists only in a live guest. The one cheap moment to see it is a session that is already
  booted.
- **Rejected:** Booting a VM from `Size` (seconds and a VM slot to print `ls`); a stored size (stale).
- **Amended (D-170, #403):** the measurement runs at the end of the session, at the start of the export and before the
  build output is removed, not at session start. At session start the route shows the container route's `--max-build`
  warning over `Driver.Size`. The script, the limit and the warning wording are unchanged.

### The Squid pin moves to the `_edge` tag of the 6.6-24.04 series (#115) {#D-070}

- **Decision:** `compose.yaml` pins
  `ubuntu/squid:6.6-24.04_edge@sha256:d9c34c5ab74c6dd41cf1070d9b4221aac072e67e983527ca2d41512958f77506`. This is the
  index digest; its linux/arm64 manifest is `eecf3533…`, built 2026-11-18. It replaces
  `6.6-24.04_beta@sha256:6a097f68…`, built 2025-11-24.
- **Reason:** The image has no version label. It runs `apt-get full-upgrade` and installs `squid` when it is built, so
  each digest carries the Squid version that noble-security/updates had on its build date. Docker Hub has not rebuilt
  the `_beta` tag for 6.6-24.04 since 2025-11-24; only `_edge` was rebuilt (2026-11-18). The `_edge` image declares the
  same `VOLUME [/var/log/squid /var/spool/squid]`, so each test proxy container leaves two anonymous volumes unless it
  is removed with `docker rm -v`. By Launchpad, the Squid versions are:
  - old digest: 6.13-0ubuntu0.24.04.3 (Security 2025-10-28);
  - new digest: 6.14-0ubuntu0.24.04.5 (Security 2026-10-20, Updates 2026-10-21);
  - [INFERENCE] from build dates: `squid -v` was not run on either image (no pulls). To confirm after the proxy
    integration run: `docker run --rm --entrypoint squid <ref> -v`.
- **Rejected:**
  - Staying on the `_beta` digest: it predates the .4 and .5 security updates.
  - `7.2-26.04`: a new release series on a new Ubuntu base, with a different squid.conf surface to re-verify.
- **Consequence:** After the next pull, re-check `squid -v` and the proxy integration tests.

### Integration tests remove containers by their own names, with `-v` (#120) {#D-071}

- **Decision:** Integration tests remove the containers they create by name, with `-v` so the containers' volumes go
  too. `TestContainerDeadlineSurvivesKill` runs `docker rm -f -v` on its session container, stopped or not, before
  `newRepo`'s `emu rm --force` runs. It finds the container by the name ending in the test's emu PID. Test proxy and
  session containers are also removed with `-v`.
- **Reason:** `emu reap` stopped a container but did not remove it (see the #416 amendment). A stopped container still
  holds the workspace and HOME volumes, so `emu rm --force` could not delete them. Each proxy container left behind also
  left two anonymous Squid volumes.
- **Rejected:** `docker system prune` or `volume prune`: they touch the owner's other containers and volumes.
- **Amended (#416):** `emu reap` removes a session it stops (`docker stop`, then `docker rm -f`). Nothing reads the
  stopped container: its volumes hold the work, and a leftover container blocked `emu rm` and the removal of its
  network.
- **Amended (#423):** A session killed by the disk floor is removed by `emu run`, which reads its `OOMKilled` flag
  first, or by its watcher once `emu run` is gone. If neither is left (the watcher died too), `emu reap` removes the
  ended session container once its deadline is a minute past. That is the same age at which its network counts as
  abandoned.
  - Only the reaper can act then. Nothing records whether an owner is alive, so the deadline label is the limit.
  - A container the floor killed before its deadline waits for the deadline. Until then, its network counts as live.
  - A container still in `created` state holds the same network and volumes and is removed under the same rule. This
    happens when `docker run` made it and emu was killed, or the daemon failed, before the start. Before its deadline
    an `emu run` may be about to start it, so it stays and counts as live.

### Rust base image pin moved to the current `1-bookworm` digest; 1.100.1 is not published (#122) {#D-072}

- **Decision:** `RUST_IMAGE` in `image/Dockerfile` pins `rust:1-bookworm@sha256:75d26c23...`. This is the index digest
  of both `rust:1-bookworm` and `rust:1.100.0-bookworm`: the same Rust version with refreshed Debian layers.
- **Reason:** Docker Hub has no `rust:1.100.1*` tag; its `1.100` tags stop at `1.100.0`. So the pin can only follow the
  rolling tag, and the newer digest brings the current bookworm packages. When Docker Hub publishes 1.100.1, rerun
  `just pins` and bump the pin again.
- **Amended (#112):** the Rust, Node and Go copy stages follow their `-trixie` tags (`rust:1-trixie`,
  `node:26-trixie`, `golang:1.27-trixie`, each pinned by its index digest), as the final stage's `elixir` image
  already did, so every input of the image is Debian 13; the helper images pin the same Go image.

### Apple repos run on the VM driver (#61 steps 6-7) {#D-073}

- **Decision:** `emu.Drivers` puts the VM driver in `Registry.MacOS`. Every command that picks a backend for a repo
  then sends Apple-platform repos to a per-session macOS VM: `run`, `import`, `sync`, `ls`, `rm`, `gc`, `clean`,
  `outbox`, `reap` and `policy show`. `--force-linux` sends an Apple repo to the container route, and other repos take
  the container route.
  - `emu run --wait` queues a third VM session for a slot instead of refusing it (`RunOptions.Wait` reaches the session
    plan). It does nothing on the container route.
  - `emu ls` (text, and `sessions` in `--json`) lists each live VM session from `Driver.Live`: the clones whose
    `emu-vm` holds the bundle lock.
  - `emu doctor` checks what each route needs on the host (Docker, buildx, compose, Xcode, srt, vm-pf, the image).
    `emu run` runs the VM driver's per-session doctor, and `emu vm doctor` is the standalone VM check.
- **Amended (#298):** a kept clone's guest is flushed before the stop, also when the session was cancelled. Two
  endings skip the flush: a disk-floor breach, because the writes would use the space that is missing, and lost vm-pf
  rules, because an unconfined VM is stopped at once.
- **Amended (#296):** the `--timeout` deadline counts from when the session takes its slot, and a recovery's export
  grace from when it takes its own; `--wait` also queues for a leftover's recovery. The shared login is not refreshed
  again after the queue: its files are staged and the key forwarder has its token by then, so the run only warns when
  the token ends before the deadline.
- **Reason:** The VM is the Apple-route boundary (#62). The owner verified this on a real VM.
- **Consequence:** #42, #43, #45 and #58 do not apply on the VM route (design section 7).
- **Rejected:** Keeping a second macOS backend registered: two backends of kind `macos` make `Registry.Of` ambiguous.

### The golden ships GNU bash 5.3 built from the GNU source (owner decision) {#D-074}

- **Decision:** Every golden carries GNU bash 5.3 with the official patches (5.3.20 at this pin). It is a built-in
  default, not a `[[vm_tools]]` entry.
  - `golden_bash.go` pins the GNU tarball and each patch from ftp.gnu.org by sha256, in one place.
  - The host downloads them into `vm_dir/tools` and checks each digest.
  - In the guest, `provision.sh tool-bash` checks the digests again, applies the patches in order and builds with the
    golden's Xcode (`configure --disable-nls`, no network). It installs into `/usr/local/emu-tools/bash-5.3.20`, with a
    root-owned wrapper `/usr/local/bin/bash` like every tool.
  - `/bin/bash` (3.2) is untouched.
  - A `vm_tools` entry whose `bin` provides `bash` replaces the default, so emu never overrides an owner's pin.
  - The pins are part of the golden's digest and its manifest (kind `source`). `agent.sh check` (`emu vm doctor`)
    checks them like any tool.
- **Reason:** A sibling Xcode app repo's justfile and scripts need bash 4.4 or newer (`#!/usr/bin/env bash`, `set -u`
  with empty arrays, `mapfile`). They failed on the guest's bash 3.2 in a VM verification run (VMVerify2). The GNU
  source is the upstream itself, signed by its maintainer. When the files were pinned, each was checked against its
  GNU `.sig` (Chet Ramey, key `7C0135FB088AAF6C66C650B9BB5869F064EA74AB`, from `gnu-keyring.gpg`). Provisioning checks
  only the sha256 pins, because the host has no gpg by default. A test build on the host took 38 s and links only
  system libraries.
- **Rejected:**
  - A third-party static binary (robxu9/bash-static, the VMVerify2 workaround): it puts one person's build pipeline
    between emu and upstream, and it lagged at 5.2.15.
  - Homebrew: it is not in the guest, it would add its prefix, its network access and its own update schedule, and
    the golden avoids Homebrew (#99).
  - Replacing `/bin/bash`: it is protected by System Integrity Protection (SIP) and part of the system.
- **Consequence:** A new upstream patch is a pin change in `golden_bash.go` and produces a new golden.
  `TestGNUBashPins` checks the URLs, their order and the form of the digests. Verified on a real VM:
  - provisioning took 331 s (279 s before, downloads included);
  - in a session, the agent's `bash` is 5.3.20 from the root-owned wrapper, and `/bin/bash` is 3.2.57;
  - `declare -A`, `mapfile` and empty arrays under `set -u` work from `#!/usr/bin/env bash` and from a `just` recipe;
  - the agent cannot write the wrapper or the install.

### The golden logs the agent in to its desktop at boot (#174) {#D-075}

- **Decision:** `emu vm golden provision` turns on loginwindow's auto-login for `agent` (`provision.sh agent-login`).
  It sets a random 128-bit password on the account, keeps it only in `/etc/kcpassword` (root:wheel 600), and sets
  `autoLoginUser agent`. Every session's clone then boots into the agent's desktop (Aqua) session. `agent.sh check`
  checks the setting, and `emu vm doctor` also waits up to 60 s for `testmanagerd` in the agent's desktop session.
- **Reason:** `xcodebuild test` with a macOS destination builds, then asks launchd for
  `com.apple.testmanagerd.control`. launchd loads that service only in a desktop session:
  `/System/Library/LaunchAgents/com.apple.testmanagerd.plist` sets `LimitLoadToSessionType` to LoginWindow and Aqua.
  The agent's ssh login is a Background session in `user/601`, and nobody was logged in to the guest's desktop
  (`launchctl print gui/601`: "Domain does not support specified action"; loginwindow ran as root). So the lookup
  failed with "error 3 - No such process", both for a SwiftPM package's tests and for unit tests hosted in an app.
  Measured in a session (macOS 27.2.1, Xcode 27.2), with the setting applied to the clone and the clone rebooted:
  - `gui/601` was an Aqua domain created by loginwindow;
  - `testmanagerd` was registered in it by the time the tool started;
  - from the same ssh login (still a Background session), both test kinds passed with plain
    `xcodebuild test -destination platform=macOS`;
  - so did a Swift app's unit tests hosted in the app (722 Swift Testing tests, UI tests skipped as its `just test`
    does, 56 s).
- **Rejected:**
  - `launchctl bootstrap gui/601 .../com.apple.testmanagerd.plist` as the agent: no gui domain exists without a
    login ("125: Domain does not support specified action").
  - A copy of the plist without `LimitLoadToSessionType`, bootstrapped into `user/601` as the agent: refused
    ("5: Input/output error"), under Apple's label and under a renamed one.
  - `launchctl asuser 601`: needs root ("Operation not permitted"), and without a desktop session it only reaches
    `user/601`.
  - Running test bundles with `xcrun xctest` or `swift test`, which need no `testmanagerd`. This works for bundles
    without a host app (the documented workaround on an older golden), but tests hosted in an app need the app
    launched in a desktop session.
  - `sysadminctl -autologin set`: on macOS 27.2.1 it failed with "SACSetAutoLoginPassword error:22", wrote no
    kcpassword and left auto-login off. Provisioning writes the file itself instead.
  - Logging the admin in instead: its desktop session would not serve the agent's lookups [INFERENCE: launchd keeps a
    gui domain per user; not tried], and the admin's session must stay out of the agent's reach.
  - An empty password for `agent`: anything that takes a password (the login window, `su`) would let anyone in as
    `agent`. A random password that nobody keeps leaves nothing to guess.
- **Consequence:** Every session runs the agent's full desktop as its first login (Finder, Dock, first-login work). In
  a 6 GiB VM that meant 568 processes instead of 235, and 782 MiB compressed after a test run, measured while the
  first-login Setup Assistant screens still opened. Provisioning marks those screens as seen, so they should not open;
  this is not yet confirmed on a VM. It writes `~/.skipbuddy` and the per-user `com.apple.SetupAssistant` keys that a
  user who went through the screens has on macOS 27.2.1, with the guest's version and build.
  - A macOS update that adds a screen needs its key added to `SETUP_SEEN` in `provision.sh`.
  - Nothing outside the guest sees the display.
  - The kcpassword encoding is reversible, so root and the admin can recover the password. It unlocks only the
    agent's account.
  - A golden provisioned without this setting fails these tests until `emu vm golden provision` builds a new one (the
    guest scripts are in its digest).

### Key forwarder tests: a build-tagged upstream and image override, no production knob (#134) {#D-076}

- **Decision:** The `TestKeyProxy*` integration tests run the real route (`emu run`, the sidecar, the tool's base-URL
  setting) against a local upstream that records requests. Only the destination differs from production: the path
  allowlist and header handling are the same. Two overrides make this possible, and both exist only under the
  `integration` build tag:
  - `internal/keyproxy/upstream_integration.go` replaces the provider's host with a value set by the linker
    (`-ldflags -X ...keyproxy.testUpstream=`) when the test builds the forwarder image.
  - `internal/driver/docker/keyimage_integration.go` lets an emu built with the tag (`bin/emu-keytest`) run that
    image, named by the variable `EMU_TEST_KEYPROXY_IMAGE`.
- **Reason:** A flag, environment variable or config key that redirects the forwarder would let a prompt-injected agent
  or a bad config send the held key somewhere else. Behind the build tag, the symbol is not in the binary at all.
  `internal/keyproxy/override_test.go` builds the forwarder without the tag and checks with `go tool nm` that the
  variable is absent (and, as a control, present with the tag). It also checks that no file of a production build
  names either override.
- **Rejected:**
  - A `--upstream` flag guarded by a runtime check: still compiled in.
  - Tagging a test image with the name emu computes for its own forwarder image: it would replace the production
    image in the local store.
- **Consequence:** The tests cover the forwarder's behaviour end to end, except its TLS leg to the real provider
  through Squid, which needs a real key (#135). After a SIGKILL of `emu run`:
  - the one guarantee is that the forwarder exits on end of input, so nothing serves the key;
  - the watcher removes the rest when the session ends;
  - `emu reap` removes a sidecar that outlived both, once it is older than the start grace.

### Risky-path assessment covers every commit of the imported range (#191) {#D-077}

- **Decision:** `readBranch` classifies the changes of every commit in `base..tip`, not only the final diff. When the
  tip shares no history with HEAD, it reads every commit reachable from the tip. One
  `git log --raw -z --no-renames -m` reads them all.
  - A flag that only an intermediate commit raises gets the reason suffix `; only in commit <sha12>` (the oldest
    commit carrying it). It blocks or asks for review like any other flag.
  - `emu review --branch` lists the paths changed in some commit but absent from the final diff, with those commits
    and the `git log -p` command that shows them.
  - `emu review --json` gives each file's commits and a `reverted` list.
- **Reason:** A change made in one commit and undone in the next is in no base-to-tip diff. It is still in the history
  the owner merges, and a rebase, bisect, cherry-pick or checkout checks it out. Without this, a `.husky` hook added and
  then removed never blocked, and its content never reached the screen. The secret scan already covers every commit.
- **Consequence:** The log output is parsed in order, because a path the agent chooses can hold any byte except NUL.
  The cost is one extra `git log` per branch. History is not rewritten or squashed.
- **Rejected:**
  - One `git diff` per commit: the cost grows with the branch.
  - Squashing the agent's history: out of scope.
- **Amended (#294):** in a merge of the range, a path whose content and mode (or absence) equal those in a parent
  outside the range is left out of the flags, the touched paths and the secret findings (`trunkmerge.go`): HEAD's
  history already holds that content, so checking out the merge exposes nothing new. The final state is compared with
  every merge base of HEAD and the tip, or a merge of two of the host's lines could bring back an older hook that one
  base matches. Past 100 parent diffs the remaining merges are assessed whole.

### The VM route accepts a guest only from the slot's own NIC and with this boot's identity (#187) {#D-078}

- **Decision:** Before it trusts a guest, the VM route checks two things: the guest answers from the slot's own
  network card (NIC), and it holds a token made for this boot.
  - **Same NIC.** `waitSSH` takes every DHCP lease that names the slot's MAC address, newest first. Session start,
    `emu vm doctor`, `emu vm golden provision` and `golden create`'s first boot all use it. After a `true` probe over
    ssh, it accepts an address only if the host's neighbour (ARP) table maps it to that MAC. emu reads the table as
    root through `sudo -n vm-pf neighbours` (the `neighbour` effect), because macOS 27's `arp` lists no entry to an
    unprivileged user. A missing or different entry skips the address, and the wait goes on to the next lease or poll.
    The timeout error names the last skipped address and the NIC that answered for it.
  - **Boot identity.** Each boot of a fresh session clone gets a per-session identity (`session_id.go`). emu writes 32
    random bytes (hex) into a fresh 0700 directory under `$EMU_TMP` (temp kind `vm-id`) and passes it to `emu-vm run`
    as `--share emu-id=DIR:ro`.
  - **Reading the token.** After `waitSSH`, and before the tunnel or any push, emu runs
    `sudo -n provision.sh session-id-read` over the guest admin's login (#202). The script mounts the share with
    `mount_virtiofs` on a fresh 0700 root mount point under `/private/var/run`, prints the token and unmounts it. emu
    retries for up to 60 s (`Driver.idLimit` in tests) and compares with `crypto/subtle.ConstantTimeCompare`. It
    refuses at once on a different token, and after the wait on no token. It deletes the host directory when `boot`
    returns, whatever the outcome.
  - **Golden sidecar.** `golden provision` writes the sidecar `vm_dir/<golden>.session-id-read` beside a golden it
    publishes, as #213 does for `.macos`. `emu run` and the route's `Doctor` refuse a newest golden without it before
    anything boots, naming `emu vm golden provision`.
  - `emu vm doctor`'s throwaway clone gets an identity too and reads it over the admin's login.
  - A root LaunchDaemon that copies the token at boot does not work. macOS 27's privacy controls deny a launchd job
    reading a virtiofs share (`System Policy: head deny(1) file-read-data`), while the same read under sshd is allowed
    (owner decision, seen on a live boot).
- **Reason:**
  - A lease records the hardware address its client declares, and every clone has the same host key and authorized
    keys. A guest that got a lease recorded under the other slot's MAC would therefore receive the next session's
    workspace, HOME, GitHub context and env file.
  - `emu-vm` sets the NIC's MAC, and a guest without root cannot answer ARP with another one.
  - The check follows the probe because the host has a neighbour entry only for an address it has just talked to. The
    probe pushes nothing, and the key it signs with is one every clone accepts.
  - Trying older leases too keeps a planted lease from blocking the slot's real one.
  - A guest with root may be able to send frames and answer ARP under another MAC [INFERENCE: whether vmnet drops
    frames whose source is not the NIC's MAC is untested]. Only the VM booted with the share holds its token, even
    against root in the other guest. A different token means another VM answered, so there is no retry.
  - The guest may still be finishing its boot when ssh first answers, hence the wait.
  - Sessions boot the newest golden whatever its digest. Without the sidecar, an older golden would fail every session
    on the 60 s timeout instead of naming the fix.
- **Consequence:**
  - Each accepted probe costs one root `arp` read, and each session boot one to a few ssh reads.
  - The guest scripts change, as with #199, #200, #201 and #213: a golden needs `emu vm golden provision`, then
    `emu vm doctor`.
  - Verified live on host macOS 27.2.1 (26B131): provision, then doctor, pass with the identity read over ssh.
    `TestVMLeaseSpoofRecorded` (`-tags vm`, two sessions) found that `bootpd` refused a lease for slot 1's address
    under slot 0's MAC when an unprivileged guest process asked for it; slot 0's leases were unchanged. So on this
    macOS the unprivileged spoof does not work at all. The neighbour check and the identity hold either way, and the
    test reruns after macOS updates.
  - Not covered: provisioning's own boot, `golden create`'s first boot, and `emu import`'s recovery boot of a leftover
    clone. A recovery boot sends no workspace, environment or key (only the host's commit ids for the status probe),
    and its export goes through the same review as any session's.
- **Rejected:**
  - Trusting the pinned host key: every clone shares it.
  - A host key regenerated per clone at boot: it needs the same root daemon to report the new key, and a pin taken
    from the guest proves less than a token emu chose.
  - Random MACs per session: the lease's self-declared address stays the only link, and they use up the /24 (design
    5.4).
  - Checking the identity on a recovery boot: a leftover clone from an older golden could then never be exported, and
    its work would be lost.
  - Reading the token over the agent's login in a session: under the #202 rule, a check emu trusts runs over the
    admin's login.
  - Retrying on a different token: it cannot be a partial write, because the daemon renames the file into place.
- **Amended (#344):** The token alone proves only the connection it came on. Every later ssh (tunnel, push, tool,
  export) would trust the address and the golden's shared host key, so a guest with root could take over the address
  after the check. So `session-id-read` also replaces the clone's ed25519 host key with a fresh one once the token is
  read, and prints the new public key after the token. emu pins it in `known_hosts` in the clone's bundle
  (`cloneKnown`). Every later ssh of the boot, and `emu vm doctor`'s checks after its identity read, use that file.
  - The rejection of a per-clone key above does not apply: the key comes from the guest's root over the token-checked
    connection, not from a boot daemon.
  - A recovery boot pins its leftover clone's file when there is one.
  - The golden sidecar is `<golden>.session-host-key`. A golden with only `.session-id-read` is refused before it
    boots, naming `emu vm golden provision`.
  - `TestImpostorAfterIdentityCheckRejected` and `TestSessionPinsItsHostKeyOnEveryConnection` pin this with a fake
    guest. It is not yet confirmed on a live boot.

### Sanitize shows every invisible code point; single-line fields use SanitizeLine (#193) {#D-079}

- **Decision:** `sys.Sanitize` shows invisible code points as `<U+XXXX>`. It covers C1 controls, every Unicode `Cf`
  (format) character, U+2028/2029, the tag block, variation selectors, the Hangul and half-width fillers, U+034F,
  U+180E and noncharacters.
  - `sys.SanitizeLine` is `Sanitize` plus newline, carriage return and tab shown as `\n`, `\r`, `\t`. Every
    single-line field that holds text a session wrote uses it: paths, branch names, rule ids, the verify command and
    image, draft names and keys, and proxy log URLs.
  - A draft title, label or key refuses all of these characters. A body refuses controls, C1, bidi, the tag block,
    noncharacters and the fillers, and allows ZWJ and ZWNJ.
  - The import report and `emu review --json` list, with a count, each file whose added lines carry such characters
    or bidi controls. The lines are read with a streamed `git log -p -m`.
- **Reason:** Text in invisible characters is in the bytes that get merged, posted or handed to a model, but not on the
  owner's screen. A newline in a path could print lines that look like emu's own report.
- **Consequence:** The listing flags a branch for review and does not block it. `sys.ShownAsCodePoint` is the one test
  of what is shown as a code point; other previews (outbox, staged GitHub text) rely on it through `Sanitize`.
- **Rejected:**
  - Blocking the import on these characters: legitimate text uses ZWJ and BOM.
  - Homoglyph detection: out of scope.

### The outbox preview puts the body behind a gutter and states its size at the question (#194) {#D-080}

- **Decision:** `emu outbox --file` and `--show` print the body behind a gutter and state its size.
  - Every body line prints as `  | <line>`, and three or more blank lines fold into `  | [... N blank lines ...]`.
  - The header shows `body:   N lines, M bytes`.
  - The question reads `File a.md as a new issue "<title>" (N lines)? [y/N]`. For an operation on an existing issue,
    it shows the issue's current title.
  - When stdout is a terminal and the preview is taller than it, the preview goes through `emu review`'s pager
    (`importer.Page`) before the question.
  - `Status` shows the body size for every operation that has a body.
  - A front-matter key in an error is quoted and cut to 40 runes (characters).
- **Reason:** The question is the only control on what is posted under the owner's login. A body of blank lines
  followed by a copy of emu's header could show a different draft above the real prompt.
- **Consequence:** No body line starts at column 0. A body line equal to the fold marker looks like a fold, but the byte
  and line counts in the header and question stay true.
- **Rejected:**
  - Truncating the body: the owner must see what is sent.
  - Escaping body lines that look like the marker: the counts already give the true size.

### The merge hint and review pin the reviewed commit; imports report moved refs (#189) {#D-081}

- **Decision:** Review output and merge hints name the exact commit that was reviewed, and imports report the refs
  they moved.
  - `emu review --branch` prints the full tip SHA in its diff header, and a merge line pinned to it. The import report
    prints one such line per branch instead of `<ns>/<branch>`.
  - Before `writeRefs`, the import reads the refs under its namespace (a snapshot of branch -> commit). It reports
    each ref it moved (`moved <branch>: <old12>..<new12>`) or deleted (`removed <branch> (was <old12>)`).
  - `emu review --branch` on a terminal writes `{"branches": {NAME: {sha, time}}}` to
    `$EMU_STATE/reviewed/<slug>.json` (0600, `config.WriteAtomic`).
  - When the tip differs from that record, `emu review` and the import report print
    `reviewed at <sha12>; tip is now <sha12>`, and `emu review --json` carries `reviewed_commit` and
    `moved_since_review`.
  - `emu rm` of the last workspace drops the record, as it does the outbox record.
- **Reason:** The ref moves on every import, and `emu schedule` imports after each clean run. A merge by ref name can
  therefore merge a commit nobody reviewed. Files marked "review before building" are not blocked, so that code
  reaches the host.
- **Consequence:** The record keeps one entry per branch, so reviewing B keeps A's entry. A branch viewed off a terminal
  records nothing. Nothing stops a merge of a moved ref; the owner is told. A schedule that pauses on a moved ref can
  reuse the snapshot.
- **Rejected:**
  - An `emu merge` command: out of scope.
  - Refusing the import when a reviewed ref would move: a person reviewing never blocks the agent's work, and the
    report is the signal.
- **Reopened (#259):** `emu land` is the merge command, and the pin becomes a refusal of a moved tip (D-126).

### `outbox --file --yes` sends only drafts named by checksum (#195) {#D-082}

- **Decision:** An unattended send names each draft it sends by checksum.
  - `emu outbox` and `--show` print each ready draft's SHA-256. The list ends with `reviewed: DIGEST`, one SHA-256
    over the ready drafts' sorted `(name, sum)` pairs.
  - `--file --yes` refuses without `--sum NAME=SHA256` (repeatable) or `--reviewed DIGEST`. A ready draft the set
    does not name, or names with another sum, is skipped as `changed since review`, and the command exits non-zero.
  - On both routes, `ReadDrafts` refuses every entry of a name that occurs more than once (`duplicate name`).
  - `--show NAME` prints every route holding the name, labelled.
  - `--file` says in one line when a container session of the repo is running.
  - The interactive path is unchanged.
- **Reason:** The list, `--show` and `--file --yes` each read the outbox afresh. A running session, or a guest-written
  tar with a repeated name, could change what is sent between those reads. The checksum ties what was read to what is
  sent.
- **Consequence:** An unattended caller reads the list first and passes what it read. `--reviewed` covers the ready
  drafts of one route; with drafts on two routes, use `--sum`. The note about a running session is advisory: the
  listing can still grow.
- **Rejected:**
  - A session lock during review: the outbox is the session's to write.
  - Sending the first of two same-named entries: nothing tells which one was read.
- **Amended (#326):** a refused draft that was asked for also makes `--file` exit non-zero, and every route is worked
  through, so `--sum` reaches a draft on the second.

### The guest's sshd takes only root-owned public keys; the admin's password is discarded (#199) {#D-083}

- **Decision:** The guest's sshd accepts only public keys kept in root-owned files, and the admin's password is
  replaced with one nobody keeps.
  - Golden provisioning (`sshd-config`) writes `/etc/ssh/sshd_config.d/000-emu.conf` (`PasswordAuthentication no`,
    `KbdInteractiveAuthentication no`, `PermitRootLogin no`, `PermitUserRC no`,
    `AuthorizedKeysFile /etc/ssh/emu-keys/%u`). It moves the admin's and the agent's keys to root-owned files there.
  - A last step (`admin-lock`) replaces the admin's password with 128 random bits nobody keeps.
  - Root cannot reset an admin that holds the guest's SecureToken without the old password (`dscl . -passwd` fails
    with `eDSAuthFailed`, -14090). The Setup Assistant's first account holds one. So `admin-setup.sh`, which the owner
    runs with sudo at `emu vm golden create`, asks once for the password typed in Setup Assistant (on macOS 27 emu
    runs it and gives it the password, D-566). It replaces it with 128 random bits through
    `dscl . -passwd /Users/ADMIN OLD NEW`, which keeps the SecureToken because it is given the old password. It then
    names the admin in `/etc/emu/admin-password-replaced`.
  - `admin-lock` asks `sysadminctl -secureTokenStatus ADMIN` and skips the reset of a SecureToken holder that record
    names. Without the record, it keeps the password and writes `/etc/emu/admin-password-kept` (root-owned, 644). Any
    other admin is reset, and a failed reset fails the step.
  - `agent.sh check` (`emu vm doctor`) asserts that sshd offers only `publickey`, that the key directory is root-owned
    and not writable by the agent, and that `sudo -n` fails for the agent.
  - `agent.sh check` prints `FAIL:` on the kept marker, so `golden provision`'s last step and `emu vm doctor` fail.
    Keys-only sshd does not cover the local path: the password plus `NOPASSWD: ALL` is guest root one `su` away.
- **Reason:** Nothing configured the guest's sshd. The admin password the owner typed, plus `NOPASSWD: ALL`, was guest
  root one `su` away. The agent owned `~/.ssh/authorized_keys` and `~/.ssh/rc`, so it could change the path emu logs in
  by.
- **Consequence:** The guest scripts are in the golden's digest, so a new golden is built (reprovision once). A base
  image without the replaced-password record needs remaking: delete `base.bundle` and run `emu vm golden create`. The
  agent's auto-login password (#174) stays. Guest-to-guest filtering is unchanged.
- **Rejected:**
  - Keeping the keys in the home directories with stricter modes: the agent owns the directory.
  - An admin password the owner chooses: it is guessable, and emu controls no rate limit.

### A VM session checks its pf rules and tunnel every 5 seconds and stops when either is gone (#203) {#D-084}

- **Decision:** From the tunnel's start until the tool ends, `emu run` runs `sudo -n vm-pf check` every 5 seconds and
  watches the tunnel's `ssh` process. A failure ends the session the way a floor breach does: the tool is ended,
  nothing is exported, and the clone is kept.
  - A failure is any exit status but 0 from the check (a failing `sudo` included), or the tunnel exiting.
  - emu says `emu: the vm-pf rules are no longer in force (...); the session was stopped` or
    `emu: the ssh tunnel to the proxy exited (status N); the session was stopped`, and exits 125.
  - The rules are not reloaded.
- **Reason:** `pfctl -d`, a flushed anchor, or a main ruleset without the `com.apple/*` anchor point (VPN clients,
  firewall tools) left the guest with vmnet NAT's access for the rest of the session, unnoticed. A dead tunnel went
  unnoticed the same way.
- **Consequence:** The check runs in `emu run`, because `emu-vm` outlives it and stops the VM when it dies. A session
  runs at most one interval (plus one check) after the rules go. The cost of one `sudo -n vm-pf check` every 5 s is not
  yet measured on a real VM host; the interval is `Driver.pfPoll`. A guest's open connections end with the VM.
- **Rejected:**
  - Reloading the rules under a running guest: its connections may already be open.
  - Skipping a check that fails for a reason other than the rules: an unverified confinement is not a confinement.

### Sessions refuse to run on an allowlist, image, helper or forwarder older than the binary (#208) {#D-085}

- **Decision:** A session refuses to start, or warns, when something it runs on is older than the emu binary.
  1. **Proxy allowlist.** The digest of the rendered proxy files is the `emu.proxy.digest` label on the proxy
     container. When the label differs and no session network (`emu.deadline` label) exists, `proxy.Up` recreates the
     proxy. Otherwise it refuses the new session with
     `the proxy is running an older allowlist; emu reload restarts it (live sessions: N)`. `emu reload` recreates the
     proxy (`up --force-recreate`) instead of running `restart`, so the label follows the files.
  2. **Base image.** `emu build` labels the base image
     `emu.assets=<digest of the image/ files its Dockerfile reads>`. `ensureImage` refuses a different or missing
     label, naming `emu build`. It refuses rather than warns, because the image is the sandbox.
  3. **Extension images.** They carry `emu.def=<sha256 over every file of the extension's directory>`. `Check` adds
     the state `Edited` (the definition differs from the label). It treats an `emu.base` label other than the base's
     image ID as `Stale`, so a config-only base rebuild is noticed. Both only warn, as `Stale` always did, because the
     extension's content is the owner's.
  4. **VM route.** Session start compares the installed `vm-pf` with the shipped copy, as `emu vm doctor` does, and
     refuses on a difference, naming `emu vm install`. `emu-keyproxy --version` prints the asset digest that
     `just build` injects with `-ldflags -X`. A VM session that holds a key refuses a forwarder whose digest is not
     the binary's. (Retired by D-511: the forwarder is the proxy VM's image, checked by its layers, D-461, and
     `--version` is gone.)
- **Reason:** Each of these ran on older code than `emu version` described, with no notice. The proxy case fails open:
  a host removed from `allow_dev` stayed reachable until the owner remembered to run `emu reload`.
- **Consequence:**
  - A proxy container without the label is recreated at the next `emu run`. An image without the label is refused
    until `emu build` runs.
  - An image without `emu.def` shows `edited since build` until rebuilt.
  - A forwarder from `go install` or `go build` without the flag reports `unknown` and is refused.
  - Live sessions (#226): a session network counts as live when the sweep would not remove it. The sweep removes an
    `abandoned` network: past its deadline plus a grace minute, with only the proxy and the session's sidecars
    attached. So the network a killed `emu run` left does not block the recreate once its session is over.
  - A running macOS VM session also counts (a clone whose `emu-vm` lock is held, `vm.Driver.LiveSessions`), so a
    recreate does not reset its connections. The tunnel's `ssh` itself survives a recreate (#413): its `-R` targets
    the proxy's published host port and opens a connection per request, so only traffic during the gap fails.
  - **Amended (#26):** the provision, doctor and verify scratch bundles in `vm_dir` count too, while `emu-vm` holds
    their lock (`vm.Driver.LiveSessions`, same `lockHeld` as `stray` detection), so a provision or verify run keeps
    its tunnel. A scratch whose lock is free is a stray and does not count.
  - `proxy` cannot see the backends, so `proxy.Up` and `policy.EnsureProxy` take the counter, built by
    `docker.CountLive`. A network whose deadline label cannot be read counts as live. So does a killed run's network,
    until its deadline plus the grace minute has passed, because a session may still be running.
- **Rejected:**
  - Restarting the proxy under live sessions: their network drops.
  - Hashing the whole asset tree into the image label: a proxy-only change would force an image rebuild.
  - A warning for the base image: an old sandbox would run without notice.
- **Amended (point 1 on macOS):** the proxy VM publishes the digest in `vm/proxy/state.json`. A new start replaces a
  proxy VM with another or no digest when no other process holds the use lock, which decides it: a session that boots or
  waits for a slot has no VM to count yet. Otherwise the start is refused, naming `emu reload`.

### Outbox drafts are scanned for secrets and shown with the tracker's visibility and hidden content (#209) {#D-086}

- **Decision:** Before it asks, `emu outbox --file` scans each draft for secrets and shows the tracker's visibility and
  any hidden content.
  - The scan covers the title and body with the importer's gitleaks scan: the same config and flags as for commits,
    run on a file in emu's own 0700 temp directory.
  - A finding, or a scan that failed, refuses the draft. The refusal names the rule and line, never the value.
  - `--accept-secret NAME` sends one draft anyway. It needs a terminal even when `unattended_overrides` names
    `outbox`.
  - If gitleaks is missing, emu says so (`secret scan skipped: gitleaks not installed`) and filing goes on.
  - When non-empty, the preview adds `links:` (hosts only), `images: N (hosts)`, `mentions:` and
    `HTML comments: N (not rendered on GitHub)`.
  - `repo:` shows the tracker's visibility, from one `gh repo view --json visibility` per run. The question says
    PUBLIC for a public tracker.
  - `emu outbox --show NAME` and `--json` run the same scan and the same visibility fetch (owner decision, #226).
    `--show` adds `secrets: none found | flagged: ... | skipped` and the visibility on `repo:`. `--json` adds
    `visibility` per route, and `secret_scan` and `secret_detail` per draft. The plain list does neither, so it stays
    a local read.
- **Reason:** The outbox posts session text under the owner's login on every `--net` profile, `llm` included, and a
  posted secret stays public. GitHub's image proxy fetches images when the issue is viewed, so a URL path can carry
  data. HTML comments are invisible on GitHub but present in the text.
- **Consequence:** `emu outbox --file` needs the scanner to be useful, but filing does not depend on it, as import does
  not. Links and mentions are shown, not blocked.
- **Rejected:**
  - Blocking links or mentions: they are legitimate in issues.
  - A provenance trailer on filed text: it marks the text as agent-written, but it changes what the owner approved and
    does not stop leaks.

### The VM sibling installer walks paths without following links (#212) {#D-087}

- **Decision:** `siblingsScript` resolves each path one component at a time from `/Users`, with `cd -P`.
  - It refuses a component that is a symlink, or one below `/Users/agent` that is not owned by root.
  - It creates missing parents as root, and deletes and installs relative to that directory (`rm -rf ./leaf`,
    `mv ... ./leaf`).
  - `guestRefusal` refuses `/Users/Shared`.
  - A refusal fails the session start and names the path.
- **Reason:** The agent owns its home and can turn a parent into a symlink before the refresh. Root then deleted and
  wrote at the path the agent chose.
- **Consequence:** A copy is root-owned and read-only, but the agent can still hide it by renaming a parent it owns;
  the next start puts it back. A sibling whose parent the agent replaced stops the start until the parent is removed.
- **Rejected:**
  - Checking the path only as text: that was the bug.
  - Changing the owner of agent-owned parents, or removing them: it would delete agent files silently.

### A VM session refuses to publish emu's own tunnel ports (#214) {#D-088}

- **Decision:** On the macOS VM route, `--publish` and the policy `publish` key refuse guest ports 3128 (the proxy's
  tunnel) and 3129 (the key forwarder's tunnel). The refusal comes before the session boots, with a message naming what
  the port is for. Other ports publish as before. The check is in the VM session plan, so the flag and the key are
  checked the same way.
- **Reason:** A `-L` publish forwards the session's loopback address to the guest's loopback port of the same number.
  For 3129 that reaches the forwarder, which holds the provider key, so any local process or user could spend the key.
  For 3128 it reaches the proxy. This was found by reading how the arguments are built (`keyproxy.go` says "No host TCP
  port carries the key"); the attack chain was not run.
- **Consequence:** A repo whose policy publishes 3128 or 3129 cannot start VM sessions, with that error, until the port
  is changed. The container route is unchanged, because its forwarder is a separate container. If per-tool listeners
  land (#186), the tunnel ports change and this list must follow. `TestPublishRefusesTunnelPorts` fails until the port
  constants and the tunnel strings agree again.
- **Rejected:**
  - Dropping the publish silently: the owner asked for a port and would not know why nothing appeared.
  - Refusing only at the flag: the policy key reaches the same plan and would get around the check.

### A golden is tied to its base and shows the guest's macOS and age (#213) {#D-089}

- **Decision:** A golden is tied to its base image and shows the guest's macOS version and age.
  - The golden's digest also covers the pinned host key line and the guest's `sw_vers` version and build.
    `golden create` records the version and build in `guest-macos` beside `known_hosts`, and the manifest gets a
    `macos VERSION BUILD` line.
  - Each golden has a `.macos` sidecar in `vm_dir`. `golden ls` and `emu vm doctor` print it with the golden's age.
  - Doctor warns, without failing, past 60 days or when the host's macOS is newer than the guest's.
  - The IPSW download follows redirects over https only, like `fetchFile`. No digest is checked. Apple's CDN sends an
    `x-amz-meta-digest-sha256` header for a restore image (seen for 27.3.1). That header comes from the same server as
    the file, so it can detect a corrupted download and cannot detect a compromised server.
- **Reason:** After a new base, provisioning reported "nothing to provision" and every session failed the host-key
  pin. Nothing showed how old the guest's OS was, though a guest privilege escalation is the route's stated
  precondition.
- **Consequence:** The next `golden provision` builds a new golden, since the digest changed. A base made earlier has no
  `guest-macos`; provisioning asks the booted clone once. Updating macOS inside a golden stays out of scope.
- **Rejected:**
  - Reading the build from the stopped base: not possible without booting.
  - Putting the version in the golden's name: other code relies on the name pattern.
  - A file inside the bundle: `emu-vm` owns its contents.
  - Making old age fail doctor: an old golden still works.

### Host state is owner-only, assets are the embedded tree, every temp kind is swept (#216) {#D-090}

- **Decision:** Host state is readable only by the owner, assets come from the embedded tree, and every kind of temp
  directory is swept.
  - `LoadConfig` creates `$EMU_STATE` with mode 0700, and chmods an existing one. `siblings/` and `siblings/<slug>`
    are 0700; each numbered leaf, the bind mount's source, stays 0755.
    - **Amended (#338):** the container route sets the modes of everything it mounts read-only into a session or verify
      container itself (read for all, execute where the owner has it), so the umask does not matter: the container's
      uid need not be the owner's.
  - `materializeAssets` writes the embedded assets to disk. It removes every on-disk entry that is not embedded, and
    replaces a directory that is a symlink or not mode 0755.
  - The key forwarder's image tag is the digest of the embedded files. `docker build` receives the embedded inputs as
    a tar stream on stdin, so the build does not read the state directory.
  - `MkTemp` takes a typed kind, and the sweep covers that list of kinds. A name's kind is everything before the last
    `-<pid>.`, so `home-seed`, `sync` and `vm-setup` directories left by a killed process are swept.
- **Reason:** `$EMU_STATE` was 0755, with world-readable sibling copies. A `.go` file planted under the materialised
  `internal/keyproxy/` was compiled into the binary that holds the provider key. Three temp kinds were never
  recognised, so a tar of home files outlived a crash.
- **Consequence:** The materialised directory is not a trust boundary against a process running as the owner, which
  can still write there between the check and a `sudo`; the code comment says so. The container user reads staged
  siblings through the 0755 leaf, and dockerd resolves the 0700 parents as root. [INFERENCE] Not run against Docker
  Desktop: if uid 1000 cannot read a staged sibling there, stage under `$EMU_TMP` instead.
- **Rejected:**
  - Hashing the on-disk tree: that was the bug.
  - A dockerignore on the on-disk context: it filters, it does not attest.
  - Checking file metadata only for known files: a new file would pass.

### Image extensions build to a staging tag and refuse Dockerfiles emu cannot read (#215) {#D-091}

- **Decision:** `emu build --image NAME` builds to `emu-NAME:building`, checks the result against the local base, and
  only then tags `emu-NAME:latest`.
  - The checks cover layers, labels and `ENTRYPOINT`. Any failure removes the staging tag and leaves `:latest` alone.
  - The built image must also keep the base's `User` and set none of the variables emu owns (`imageext.OwnsEnv`:
    proxy, locale, job, forwarder, sandbox and `EMU_` variables, and `HOME`). `PATH` is allowed, and the entrypoint
    keeps additions; a value equal to the base's passes. Otherwise the build refuses and `:latest` stays.
  - `CheckDockerfile` refuses a `# syntax=` or `# escape=` directive before the first instruction, a heredoc without
    its terminator, and a `COPY --from` or `RUN --mount from=` that is neither an earlier stage nor pinned by digest.
  - `ParseName` reserves `keyproxy`.
  - A killed build can leave an `emu-NAME:building` tag. `emu ls` notes each one, `emu build --image NAME` removes its
    own before building, and a plain `emu build` removes every one that no running build holds.
- **Reason:** A failed post-build check left an image runnable under `:latest`. emu's parser could be blinded by a
  heredoc opener it matched inside a quoted string, and unpinned `--from` images were pulled unchecked.
- **Consequence:** emu still parses with its own line scanner, so the check guards against mistakes in the owner's own
  file; it is not a sandbox. A legitimate Dockerfile that needs a syntax directive must drop it.
  - A staging tag is not guarded by its name alone (#234). Each extension build holds a `flock` on
    `$EMU_TMP/locks/image-build-NAME.lock` from before it removes a stale tag until it ends.
  - A plain `emu build` (and the `emu ls` note) skips a tag whose lock is held. `emu build` takes the lock itself
    while it removes a tag.
  - A second `emu build --image NAME` while one runs refuses.
  - The kernel drops the lock with its holder, so a killed build's tag is a leftover at once.
- **Rejected:**
  - Replacing the parser with BuildKit's: out of scope.
  - Untagging `:latest` after a failed check: it would break a working image.

### A policy file that cannot restrict what it names is an error (#217) {#D-092}

- **Decision:** A policy file fails to load when it cannot restrict what it names.
  - A name in a repo's `env` table that equals any policy key (ignoring case) is refused with
    `NAME is a policy key; it must come before the [..env] table`.
  - `LoadPolicy` fails on a `[repo."PATH"]` table whose path does not exist or is not a directory, and on two tables
    naming the same directory (`os.SameFile`).
  - `emu policy show` says in one line when tables exist and none matches the repo.
- **Reason:** TOML puts every line after `[repo."P".env]` into that table. So `net = "llm"` or `verify = ...` written
  there became an environment variable, and the repo silently ran on defaults. A table for a mistyped or moved path
  matched nothing, and two tables for one directory overwrote each other in map order.
- **Consequence:**
  - A policy file that names a vanished repo stops every emu command until the table is removed.
  - `ParsePolicy` (no filesystem access) is unchanged, except that it also refuses two keys that clean to one path
    (`/r` and `/r/`), naming both. The path checks are in `LoadPolicy`.
  - `LoadGlobalPolicy` reads no `[repo]` table, so `vm_dir`, and with it the reaper's VM pass, does not depend on one
    (#368).
  - An unattended `emu reap` prints a given error once (`reap-error` stamp in the state directory).
- **Amended (#368):** A `[repo."PATH"]` table whose path is on an unmounted volume counts as vanished. Every
  interactive command fails until the table is fixed; the path is not treated as away. The reaper does not read
  `[repo]` tables, so such a table cannot stop it, and a restriction must never silently drop.
- **Amended (#423):** The unattended schedule agent loads the policy for the one repo it acts for (`LoadPolicyFor`).
  It skips another repo's `[repo]` table that is faulty in any way: path gone, not a directory, doubled, relative, or
  an invalid setting value. That repo's restrictions do not apply to this one, and every interactive command still
  fails on it. A fault in the repo's own table, a bad global key or invalid TOML still fails.
- **Amended (#321):** the tick's `emu run` and `emu import` load for their one repo too, and each `[repo]` table is
  decoded by itself, so an unknown key or a wrong type stays with its table. A linked worktree's main table counts as
  its own. `LoadGlobalPolicy` ignores any fault inside a `[repo]` table that is valid TOML.
- **Amended (#494):** `LoadPolicy` also fails on a `[repo."PATH"]` table whose path differs in letter case from the
  directory's name on disk, and the error gives that name. On a case-insensitive volume such a path passes the existence
  check, and the table applies to nothing, because it is looked up by the spelling git reports.
- **Rejected:**
  - Warning instead of failing: the review's point is that the restriction goes unnoticed.
  - Matching paths case-insensitively: not verified, and wrong on case-sensitive volumes.

### One credential deny list for include, context, siblings and home_seed (#218) {#D-093}

- **Decision:** `homeseed.DeniedName` is the one name check for credential files.
  - `context` paths and `siblings` roots are refused when they, or anything below them, match it or hold a nested
    `.git`, as `home_seed` refuses. A sibling root's own basename is checked too.
  - `include` only warns on stderr, because it is the owner's explicit choice and comes back with an import.
  - `home_seed` trees skip `.git` (directory or file) at any depth. A walk also checks each path as written, through
    its symlinked parents, against the denied home stores.
  - The list includes `.envrc`, `.dev.vars`, `*.env`, `credentials.toml`, `credentials.tfrc.json`, `.vault-token`,
    `*.p8`, `*.ppk`, `*.jks`, `*.kdbx`, `*.tfstate*`, `.sentryclirc` and `fish_history`.
- **Reason:** The same file was refused by one route and copied by the others. `.git/config` remotes and hooks rode
  along with a cloned skills directory.
- **Consequence:** A context directory with a `sessions/` or `*.db` file is refused until narrowed. An include with a
  denied file still copies it, after a warning.
- **Rejected:**
  - Refusing in `include`: it breaks deliberate `.env` fixtures.
- **Amended (D-721):** the contents of `home_seed`, `siblings` and `include` files are scanned as well.

### A workspace is tied to the repository's root commits, not only its path (#219) {#D-094}

- **Decision:** A workspace records which repository it belongs to by that repository's root commits. Seeding records
  the host repo's root commit ids, sorted (`git rev-list --max-parents=0 HEAD`), in the volume label `emu.roots`, the
  host record (`roots`) and the VM store's `meta.json`.
  - `emu run`, `import` and `sync` refuse when the repo at the path has other root commits. `emu rm <path>` refuses
    likewise; `emu rm <slug>` does not.
  - A workspace without an identity adopts the current repo's on first use, with a note.
  - **Owner (#226):** `run --fresh` over another repository's workspace (the host record names other root commits)
    also discards its HOME, like `emu clean --home` (#206), and says so in its question. `preflight` finds such a
    workspace with `workspace.OtherRepo` and asks. It then calls `Destroy` with `ScopeAll` instead of `ScopeClone`, and
    only then `workspace.Replace`. That records the new identity and date, and none of the HOME's recorded use, the
    outbox's filed record or the tool-config manifest (`ResetHome`).
    - **Amended (#498):** the workspaces of every route go this way before the record is replaced, since it is one for
      all of them. A route that cannot be listed refuses the `--fresh`.
  - `Admit` lets `--fresh` through without writing the record. A declined or failed `--fresh` therefore changes
    nothing, and the next one still sees the other repository.
  - **Shallow clones (#168):** `repo.RootCommits` refuses a shallow clone, naming `git -C <repo> fetch --unshallow`.
    git lists the commits its history is cut at as root commits, so the identity recorded for one was not the
    repository's: the deepened clone was then refused as a different repository, and a session seeded from the
    shallow one failed in the guest, after its VM had booted (seen on the Linux VM route; the others not run). Every
    command that reads the identity refuses, `emu run` at `Admit`: before the record is written, with or without
    `--fresh`, and before any VM boots.
- **Reason:** The slug is a basename plus 24 bits of a path hash. A new clone at an old path, or a deliberate
  collision, therefore started on another repository's clone, HOME and `refs/agent/<slug>` namespace. A HOME kept
  across `--fresh` carried the old repository's logins, caches and tool config into the new one.
- **Consequence:**
  - A legacy container volume has no label; only the host record guards it until `--fresh` or `rm`.
  - Adoption trusts the first repo to run after the upgrade.
  - Forks share root commits, so a fork at the same path passes the identity check. It is served the original's clone
    and HOME, and its `--fresh` keeps HOME like any same-repository `--fresh`.
  - Only the host record decides whether the HOME goes. A workspace whose record was lost keeps its HOME under
    `--fresh`; the volume label or the store's `meta.json` still guard its clone. `--fresh` asks before deleting
    either way.
  - The unimported-work check is unchanged. It measures the clone against the repository now at the path, so over
    another repository's clone it probably needs `--force` (not run).
  - Not run against Docker or a VM; the driver side is the existing `ScopeAll` of `emu rm`.
- **Rejected:**
  - Lengthening the hash: it renames every volume.
  - Comparing the path alone: a moved or recloned repo at the same path is the case this fixes.
  - Refusing `--fresh`: the message names it as the way past.
  - Writing the new identity in `Admit` and resetting HOME afterwards: a declined `--fresh` would lose the fact that
    the HOME is another repository's.
  - A `Driver` method that also reports the volume label's or store's identity: a larger interface for the rare
    lost-record case.

### Removing a schedule stops its session; a signalled tick stops its container; the reaper says when it is blind (#220) {#D-095}

- **Decision:** Removing a schedule stops its running session, a tick passes stop signals on to its session, and the
  reaper says when it cannot see the daemon.
  - `emu schedule rm` names the running session container of the schedule's repo (docker route) and asks. Without a
    terminal it refuses unless given `--force`. It stops the container after the schedule's agent is booted out.
  - A tick forwards SIGTERM and SIGHUP to its `emu run` and waits. `emu run` passes an `onStop` that runs
    `stopContainer` on the same signals.
  - `emu reap` logs one line when it cannot reach a daemon and `DOCKER_HOST` or `DOCKER_CONTEXT` names one.
  - `just install` and `emu schedule add` copy `DOCKER_HOST`, `DOCKER_CONTEXT` and `EMU_*` into the plists.
  - `emu run` warns when `com.emu.reap` is not loaded.
- **Reason:** A `--yolo` session ran on to its deadline after its schedule was removed. A reaper that looked at a
  different daemon or state than the owner's shell did so with no sign.
- **Consequence:** A variable changed after `add` or `just install` needs a re-add or re-install to reach the jobs.
  `rm` does not look for the VM route's sessions; their `emu run` already stops the VM on SIGTERM. A reap on a host
  with no daemon variables set stays silent when Docker Desktop is down.
- **Rejected:**
  - Logging on every unreachable reap: Docker Desktop being off is normal.
  - Copying the whole environment into the plists: secrets would land in a world-readable plist.
- **Decision (follow-up, #226):** Stale captured variables are named, not refreshed.
  - `emu schedule ls` compares each plist's `EnvironmentVariables` with what emu uses now (`schedule.StaleEnv`; the
    #235 follow-up below defines the comparison). It prints
    `stale environment: NAMES no longer match what emu uses now; run 'emu schedule rm NAME', then 'emu schedule add' again`
    and adds `stale_env` to `--json`.
  - `emu run` does the same for the `com.emu.reap` plist and says `run 'just install'`.
  - A person at a terminal sees the not-loaded and stale warnings every time. An unattended run (no terminal, or
    `--no-input`, as in a schedule's tick) sees them once. `reap-warned` in the state directory holds the last text
    such a run printed, and is deleted when the warning goes away, so a fix and a later regression warn again.
- **Reason:** A tick every few minutes logged the same warning each time and buried the log. A stale plist was only
  discoverable by reading it.
- **Consequence:** Nothing rewrites a plist; the owner re-adds. A schedule's own log still gets the warning once after
  each change.
- **Rejected:**
  - Rewriting the plists from `emu run`: an unattended job would edit its own launchd definition.
  - A rate limit by time: the warning would return while the fault stands.
  - Silencing the warning for unattended runs: nobody would see it.
- **Decision (follow-up, #235):** "Stale" compares effective values, not the text in the invoking shell.
  - A plist's Docker endpoint is its `DOCKER_HOST`, else its `DOCKER_CONTEXT`'s endpoint, else the default
    context's. It is compared with the current context's endpoint. Both are read with `docker context inspect` from
    Docker's own config, with the shell's `DOCKER_HOST` and `DOCKER_CONTEXT` removed from that call.
  - A plist context Docker no longer knows is stale. An unreadable current context gives no verdict.
  - The plist's `EMU_*` values are compared with `config.EmuEnv` (what `config.LoadConfig` uses now). An
    `EMU_CONFIG`, `EMU_STATE` or `EMU_TMP` directory the plist names must still exist.
  - The message reads `NAMES no longer match what emu uses now`, and `stale_env` keeps its shape.
  - The resolver is injected (`schedule.Effective.Endpoint`, `Host.Endpoint`), so unit tests run no docker.
- **Reason:** Comparing with the shell's text called a correctly captured plist stale from any shell that set the
  variables differently, or not at all.
- **Consequence:** `ls` and `emu run` give the same answer from any shell. A change of Docker's current context, or of
  the `EMU_*` directories, shows as stale at once.
- **Rejected:** Comparing with what `emu schedule add` would capture from the shell: still depends on the shell.
- **Amended (#384):** the plists carry `EMU_*` only, and staleness compares only those. LaunchAgents exist only on
  macOS, where emu uses no Docker (D-512). So `DOCKER_HOST` and `DOCKER_CONTEXT` are neither captured nor checked, and
  one an older emu captured is ignored. The unreachable-daemon line of `emu reap` stays for a Linux host's cron job or
  systemd timer.

### A bare name that is both a subdirectory and a workspace or repo name is refused (#221) {#D-096}

- **Decision:** `rm` and `clean` refuse a bare name that could mean two things. A bare name has no separator and is not
  `.` or `..`. It is refused when it is a directory inside a larger work tree (not a work-tree root) and also names a
  workspace or a known repo. The message gives both readings, with the command for each (`emu rm ./app`,
  `emu rm <workspace>`). Names with a separator, and work-tree roots, keep the directory meaning.
- **Reason:** The directory won silently. So `emu rm --force app`, meant for repo `app`, deleted the enclosing
  monorepo's workspace and its unimported work.
- **Consequence:** `--force` works as before; only the ambiguous case needs `./name` or the slug.
- **Rejected:**
  - Making the workspace win: it breaks `emu rm dir` for the enclosing repo.
  - Changing `--force`.

### Fuzz targets for session bytes, a non-writable toolchain, an audit of what ships, a pinned Go toolchain (#223) {#D-097}

- **Decision:** Several checks harden what emu parses, builds and ships.
  - **Fuzzing.** Each parser of bytes a session wrote has a native Go fuzz target with an invariant. The seeds run in
    `just test`; fuzzing itself stays manual (CONTRIBUTING.md).
  - **Toolchain modes.** The Dockerfile's rust stage runs `chmod -R go-w` on the toolchain trees before the final
    stage copies them. A unit test checks the Dockerfile. The opt-in integration tests
    `TestImageHasNoWorldWritableFiles` and `TestImageSetuidBinariesAreKnown` check the built image.
  - **Audit.** `just audit` also runs `osv-scanner scan image` on the emu and Squid images when they are present, and
    `just vuln` runs `govulncheck`. Both only report.
  - **Pinned Go.** `go.mod` pins `toolchain go1.27.4`.
  - **Scripts.** `check` runs `vm-test` when Swift is installed. The image's two scripts join the `just lint-sh` and
    `just syntax` lists, and a `wsscript` test runs shellcheck (`-S error`) over each embedded script.
- **Reason:** `--include` validation was bypassed twice for lack of adversarial input. The `rust` image's toolchain is
  world-writable (183 entries in the built image, all under `/opt/rustup` and `/opt/cargo`). The audit saw one Go
  dependency, and the host key forwarder was built with whatever Go was installed.
- **Consequence:**
  - An existing image keeps its modes until `emu build`.
  - The fuzz seeds are the only fuzzing `just test` does.
  - The setuid allowlist is the Debian base's (trixie, the final stage's; #112). A new package that adds a setuid
    binary fails the test until reviewed.
  - `just audit` skips an image that is not built.
  - `toolchain` must be raised by hand on a Go advisory.
- **Rejected:**
  - A fuzz time budget in `just test`: a shared machine, and a flaky gate.
  - Failing `audit` or `vuln` on findings: an unchanged commit would fail overnight.
  - chmod in the final stage: it puts a second copy of the trees in a layer.

### Host work on imported data is bounded in time, memory and disk (#222) {#D-098}

- **Decision:** Host work on imported data has limits on time, memory and disk.
  - **Quarantine.** `emu import` fetches into a quarantine object directory, `<git dir>/objects/emu-quarantine-*`,
    with the repository's directory as its alternate and packs forced with `fetch.unpackLimit=1`.
    `GIT_OBJECT_DIRECTORY` selects it for the length of the report phase. The pack moves in only once the import goes
    ahead.
  - **Size.** New blobs are sized from object headers. The import refuses when they inflate past the bundle's
    free-space budget, and lists blobs over 50 MiB as `LARGE FILES` (review, not block).
  - **Time.** Host git commands and gitleaks run under a 5-minute timeout (`repo.GitTimeout`). The review diff streams
    through the sanitizer under an idle timeout.
  - **Output.** Report sections and JSON arrays that grow with the history are capped.
  - `RouteOf` opens `project.yml` with `O_NOFOLLOW`, only as a regular file, reading at most 1 MiB.
  - **Amended (language detection):** `BuildOf`, which finds a repo's languages in the same file, reads it through the
    same reader.
- **Reason:** A small bundle can inflate to gigabytes, and a command without a timeout blocks the owner's workstation.
  A blocked import left unreachable objects behind.
- **Consequence:**
  - `GIT_OBJECT_DIRECTORY` is set for the whole process during the report phase; emu is single-threaded there.
  - A blocked import's objects stay in `objects/emu-quarantine-*`, not in the object store. The review command the
    refusal names therefore works:
    `env GIT_OBJECT_DIRECTORY=<dir> GIT_ALTERNATE_OBJECT_DIRECTORIES=<objects> git -C <repo> log -p ...`.
  - The next import sweeps such directories older than 24 hours. It never sweeps fresh ones, because a linked worktree
    may be importing into the same directory. SIGINT and SIGTERM remove a running import's own directory.
  - An over-size refusal discards its quarantine.
  - Git's output about the bundle is bounded too (#354). The branch list, `diff --raw` and `log --raw` are read
    through a byte cap (`repo.GitCapped`) that kills git past it. An import refuses more than 1000 branches or 1M
    changed paths. The branches reach `git fetch` on stdin, not as arguments.
  - A diff that legitimately needs more than 5 minutes per command is reported as a timeout.
  - Not run against a real VM or container.
  - The two size refusals are `sys.Refusal`s built by `sys.RefuseNoTry` (#226): the inflated-blob ceiling, and an
    export stream past its limit (`ExportJob.TooBig`). `RefuseNoTry` has no `try:` line, because no command gets past
    a size ceiling. `sys.Refuse` still demands a runnable command, and its source scan does not cover `RefuseNoTry`.
  - The verify run's `git bundle create` (`driver.RunVerify`) is a `repo.GitBounded` command too. It is killed after
    `repo.GitTimeout`, and its failure line says `git bundle timed out`.
- **Rejected:**
  - A per-command environment passed through every git call: a large change for the same effect.
  - A total timeout on the review diff: it would kill git while a person reads.
  - Keeping the direct fetch.

### Git-backed unit tests run without the owner's git configuration (#226) {#D-099}

- **Decision:** `internal/testgit.Main` keeps git-backed unit tests away from the owner's git config. Each package whose
  unit tests run git calls it from a `TestMain`: cli, driver, driver/vm, emu, importer, repo, schedule and workspace.
  For the whole test binary it sets `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`, and a fixed author and
  committer (`test <test@localhost>`).
- **Reason:** Git-backed tests committed under the owner's global config, so `commit.gpgsign=true` made them run gpg and
  fail now and then (`gpg: signing failed: Cannot allocate memory`). The two identity tests failed the same way under
  `just check`. A per-test `t.Setenv` gets forgotten by the next test that commits.
  - The vm package's `newRig` commits a repo (`gitRepo`) in almost every test. A transient gpg failure under the
    parallel load of `go test ./...` therefore fails whichever vm test it hits [INFERENCE]. That is the likeliest
    cause of a vm unit failure that passed on rerun.
  - It did not reproduce: `go test -count=20 -race ./internal/driver/vm` passed. The poll goroutines (`watchEgress`,
    `watchFloor`) are each stopped and awaited at the session's end (`stopEgressWatch`, `stopFloorWatch`).
- **Consequence:**
  - The environment identity outranks `-c user.name`/`user.email` in a test's own git calls, so every commit a test
    makes is authored by `test`.
  - A new package whose tests commit needs the one-line `TestMain` (CONTRIBUTING.md says so). Nothing fails when it is
    missing; the tests just read the owner's config again.
  - The docker package has no such `TestMain`. Its integration tests set `-c commit.gpgsign=false` per call, and its
    one unit test that runs git only does `git init`.
- **Rejected:**
  - A `go test` wrapper or `just` variable that sets the environment: a bare `go test ./pkg` would skip it.
  - One shared `TestMain`: Go allows one per package.
  - A test that fails when a package lacks the call: a source scan for git use is a guess about what counts as running
    git.
- **Amended (#49):** it also drops the git config in the environment: `GIT_CONFIG_COUNT` with its
  `GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`, and `GIT_CONFIG_PARAMETERS`. An emu session sets them for the registry
  filter and the commit hooks. Inside a session that filter cleaned a test repo's `uv.lock` on `git add`, so
  `TestGitleaksFindsRegistryProxyURL` saw no proxy URL in it. `repo.DriversOff` listed the filter, so the merge line of
  `TestReviewTextPinsMergeToTip` carried its `-c` overrides. The gitleaks version was not a cause. A third failure,
  `TestAnalysisCacheKeyCoversTheInputs/git_environment`, set `LC_ALL` to `C.UTF-8`, which a session already has; it now
  picks a value that differs from the current one.

### A public tracker's text outside --net llm is warned about, and refused for --yolo and schedules (#211) {#D-100}

- **Decision (owner):** emu always warns when a session outside `--net llm` reads a public tracker. It refuses when
  `--yolo` or a schedule is involved, unless a per-repo policy key opts in.
  - On any profile but `llm`, `stageGitHubContext` reads `gh repo view -R <issues_repo> --json visibility` once (the
    lookup from #209). It warns
    `issues_repo <r> is public: its text can be written by anyone; this session is on --net dev (use --net llm)`. A
    visibility gh cannot state counts as public.
  - It then refuses when the run is `--yolo` or cannot ask: no terminal, or `--no-input`, which every schedule's run
    passes. The repo's `allow_public_tracker = true` lifts the refusal. **Amended by D-524:** a request for `--issue N`
    alone also passes when an owner, member or collaborator wrote every issue and comment.
  - `emu schedule add` prints the same line and refuses the same way before its confirmation.
  - The policy keys are `allow_public_tracker` (repo only) and `gh_host` (global only).
  - The host's gh runs through the pure function `ghEnv`. It drops `GH_REPO`, `GH_FORCE_TTY`, `GH_DEBUG`,
    `GH_BROWSER`, `BROWSER` and `GH_EDITOR`, and pins `GH_HOST` (policy `gh_host`, default `github.com`). The outbox
    compares the whole issue URL, host included.
  - Once per run, emu reads the token's scopes and warns on `repo` or `workflow`.
- **Reason:** `--issues --yolo` on a public tracker handed strangers' text to an agent with dev egress and no
  permission prompts, while the docs only advised `--net llm`. gh also inherited the owner's variables that redirect
  it.
- **Consequence:**
  - An unattended or `--yolo` run on a public tracker needs `--net llm` or the key.
  - At run time "no terminal" stands in for "a schedule", so a CI or cron `emu run` is treated the same way.
  - A tracker whose visibility lookup fails is refused for those runs rather than let through.
  - A token with no scopes header (fine-grained) never triggers the scope warning.
  - Not run against real gh.
- **Rejected:**
  - Warn only: leaves the unattended case open.
  - Refuse always: blocks deliberate manual runs.
  - A `--allow-public-tracker` flag: a flag is what an agent driving emu would pass.
  - Reusing `unattended_overrides`: it covers only runs without a terminal, and `--yolo` at a terminal is also refused.
- **Amended (#69, owner):** the rule is not widened to sessions of a repo with `docker = true`. The Docker design
  (docs/design/docker-tests.md, section 8, decision 10) planned to treat such a session like one outside `--net llm`,
  because its sidecar would have given a public tracker's text a wider surface of the shared kernel to aim at. Docker
  was built on a VM per session instead: the kernel a Docker session reaches is its own VM's, which holds no key and
  no other session (D-476), and its nested containers leave only through the session's proxy (D-472). On `llm` the
  rule stays silent with or without the key.

### A repo's HOME can be reset alone, and reopening it wider than its narrowest use warns (#206) {#D-101}

- **Decision (owner):** The command is `emu clean --home [repo|workspace]`; an `emu run --fresh-home` may follow as a
  convenience. Reopening a "tainted" HOME with a wider profile warns and never refuses.
  - `clean --home` deletes the HOME volume, or the VM store's `home.tar` with its `home_seed` record, and keeps the
    clone. It asks like `rm` (`--force` without a terminal) and refuses while a VM clone awaits recovery.
  - The workspace record (`$EMU_STATE/workspaces/<slug>.json`, 0600) gains `home`: the narrowest `--net` the HOME was
    opened with, and whether `--issue`/`--pr`/`--issues` or `--yolo` was used. `--fresh` keeps it; `clean --home`
    clears it.
  - Opening a HOME that saw `llm` or staged GitHub text on `dev` prints
    `this HOME was used by a session on untrusted input; emu clean --home resets it`.
  - At each session start, emu prints one line per watched shell, git or CLI config file in HOME that changed since the
    last session start, minus what `home_seed` placed. It keeps a per-route manifest
    (`$EMU_STATE/home-manifest/<slug>.json`, 0600).
  - The container entrypoint restores the image toolchain's `~/.rustup/toolchains/<tc>/bin` links at every start.
  - **Amended (#288):** it also removes a toolchain an earlier image seeded and this one lacks, and moves a default
    that named it to this image's toolchain.
- **Reason:** HOME persists across sessions, profiles, tools and `--fresh`. A session on untrusted input could leave
  shell startup files, CLI hooks or MCP servers, or a replaced `cargo`, for a later `dev`, `--yolo` or scheduled
  session. Only `emu rm` reset HOME, and it deleted the workspace too.
- **Consequence:**
  - The manifest is taken at session start, not at session end: by a helper on the container route, from `home.tar` on
    the VM route. That needs one helper per session instead of two, and compares the same points in time (start to
    start).
  - The manifest is agent-written data and is only printed.
  - Claude Code rewrites `~/.claude.json` on most runs, so it is often listed.
  - The manifest holds at most 500 entries per watched path, so a flooded directory cannot hide the others. A path cut
    short is recorded in the manifest, and each start prints
    `HOME: manifest truncated at 500 entries under ~/<path>; N more watched paths there not checked` (#355).
  - A `rust-toolchain.toml` can still select a toolchain installed in HOME, and the copied `librustc_driver` is not
    re-checked.
  - Which files each pinned CLI auto-loads was not tested. Nothing here was run against a real container or VM.
- **Rejected:**
  - Refusing a tainted HOME without a flag: the owner chose to warn.
  - `emu run --fresh-home` as the only form: `clean` already deletes parts of a workspace.
  - A fresh HOME per session by default: out of scope, because of logins and caches.
- **Amended (#352):** the watched list also names codex's `.codex/hooks.json`, `AGENTS.override.md`, `rules` and
  `skills`; omp's configuration, instruction, MCP, extension, tool and plugin entries under `.omp/agent` and
  `.omp/plugins`; and `.agent` and `.agents`. Sessions, databases and logins stay unwatched. Two paths are left out on
  purpose: omp's `models.yml`, which emu links into HOME for a shared login, and codex's `NAME.config.toml` profiles,
  which a list of literal paths cannot name.
- **Amended:** a watched directory is walked 8 levels down (was 3), and the 500-entry cap is the other bound. A watched
  path holding a directory at the limit is recorded and named at each start, since its content is not checked. A stored
  manifest records its depth. Against one without it, the files below 3 levels are counted in one line per watched path:
  nothing exists to compare them with, and naming each as changed would bury the real changes.
- **Amended:** the cap keeps the shallowest entries, then by name. A linked directory above a watched path is recorded
  itself and never followed. A hard link counts as the file it names. A HOME that cannot be read for the listing prints
  that it is to be treated as changed. The container script names a watched path it could not list in full and leaves
  modes alone. The macOS guest's volume folds case, so its paths match in any spelling (`foldpath.Fold`). Known limits: edits behind a linked watched directory are not seen; deletions,
  permission changes and same-size edits above 1 MiB are not compared; scripts in unwatched paths that a watched file
  runs are not listed; the first start after the depth change only counts the files below 3 levels.
- **Amended (D-722):** the clone's use is recorded and warned of too, and its git config and hooks are listed. The HOME's
  use is noted once the workspace is seeded, so that one warning covers both.

### Golden package installs run as `_emu-build`, script-free, under the vm-pf rules (#201) {#D-102}

- **Decision (owner: the installs run as a new `_emu-build` account created by `provision.sh`):** Golden package
  installs run without install scripts, as an unprivileged account, under the vm-pf rules.
  - **The account.** `provision.sh` creates `_emu-build`: uid and gid 602, hidden, no password, shell
    `/usr/bin/false`, home `/var/empty`, not in `com.apple.access_ssh`, and refused if it is an admin.
  - npm and pip resolve, download and run any allowed script as that account, in a staging directory with a cleared
    environment. Its leftover processes are killed after each command.
  - **npm** installs with `--ignore-scripts` into a staging prefix that root copies into place
    (`ditto --noextattr --noacl --noqtn`, then made root-owned). A link that resolves outside the tool is refused.
  - **pip** builds a wheelhouse with `pip wheel --only-binary :all:`, and root installs only those wheels, offline.
    The venv's python runs only as `_emu-build`, because `.pth` files run at its startup.
  - **`install_scripts`.** The per-entry policy key `install_scripts = true` (npm and pip only) runs that package's
    own script and no dependency's, still as `_emu-build`. npm runs `npm rebuild NAME`; pip builds NAME alone from
    source into a wheel.
  - **Agent CLIs** install from `image/clis`' lock with `npm ci --omit=dev --ignore-scripts` and
    `npm rebuild @anthropic-ai/claude-code`, as in the image. The two files are part of the golden's digest.
  - **Network.** `golden provision` and `emu vm doctor`'s throwaway clone load the vm-pf anchor once the VM has
    started and vmnet's bridge is up, before the first ssh. They end it with a session's slot accounting after the VM
    has stopped (`pfCtl`, shared with sessions). Provisioning refuses to start without vm-pf installed.
  - **Dependency trees.** `provision.sh` prints each vm_tools package's resolved tree (sorted). The tree is kept in
    the golden's `.trees` sidecar in `vm_dir`, and its differences from the newest earlier golden's are printed before
    the new golden is published.
- **Reason:** Without this, every transitive dependency resolved on provisioning day runs its install scripts as guest
  root with the NAT's open egress. It does so in the clone that becomes every Apple session's golden, and
  `agent.sh check` would pass a root-level change.
- **Consequence:**
  - The golden carries one more account.
  - `provision.sh`, the lock and `install_scripts` are inputs to the golden's digest.
  - A package whose command needs its install script (a native binary fetched at install) fails `agent.sh check`
    until its entry names `install_scripts`.
  - A package with no wheel for the guest's Python fails at `pip wheel` unless it opts in.
  - The tree comparison is shown, not enforced. A golden with no earlier `.trees` has nothing to compare with.
  - Not exercised: no VM was booted for this change. `_emu-build`'s creation, `ditto`'s copy, the npm and pip commands
    and the anchor during provisioning are tested only with fakes on the host.
- **Rejected:**
  - The existing admin without sudo: the owner chose against it, because the admin owns the staging tree, and the
    admin's key and sudo rule stay usable while scripts run.
  - Installing into the final path as the build account and then changing ownership: the build account's files,
    links and ACLs would be reused.
  - `pip install` as root from the index: resolution and any sdist build would run as root.
  - Hash-pinning every transitive dependency of `vm_tools` packages: out of scope.

### On the macOS VM route the agent's startup files never answer a check emu trusts (#202) {#D-103}

- **Decision (owner):** A leftover clone is exported, and the session starts from a fresh clone. `emu run` first
  recovers each clone an earlier session left unexported, as `emu import` does: boot, export into the store, stop,
  delete. Then it clones the golden. A failed export refuses the session, keeps the clone and names `emu import`.
- **Decision (implementer, per the issue):** Checks emu trusts run over the guest admin's login, not the agent's.
  - The egress self-check runs over the guest admin's login.
  - The include extraction and the context and `home_seed` refreshes, with the files they receive, run over the
    admin's login as
    `sudo -n -u agent /usr/bin/env -i HOME=/Users/agent PATH=... /bin/bash --noprofile --norc -c <script>`.
  - Every session needs the guest admin's name, which `emu vm golden create` writes.
- **Reason:** Each command over the agent's ssh login runs the agent's shell startup files first. Those files persist
  in `home.tar` and in a reused clone. So the party being checked could answer the egress check, or skip a refresh,
  while emu reported it done. pf confines the VM, not a user, so the admin gets the same answer the agent would.
- **Consequence:**
  - A run after a killed session costs one more boot and export.
  - A clone taken over can no longer hold a previous session's GitHub context, so there is no "clear" path.
  - Other steps over the agent's login (seed, sync, status, export, the tool) still run the agent's startup files.
    Their results are agent-written data already.
  - The agent's login shell's behaviour when `sshd` runs a command, and the guest admin's `sudo -u agent`, were not
    exercised on a real VM.
- **Amended (#410, owner decision):** A leftover whose recovery keeps failing refuses every run.
  - The refusal from `emu run` and the failure from `emu import` both name `emu import` and
    `emu run --fresh --force`. The latter discards the clone and the never-exported work in it, and keeps `home.tar`
    and the logins. A recovery that fails for a reason outside the clone (no slot, the disk floor) names no discard.
  - When `Destroy` deletes a started clone that was never exported (`--fresh`, `emu rm`), it prints one line naming
    it. The store's meta record holds only that clone's name, which carries the session's pid; nothing else is
    recorded.
  - Rejected: a durable lost-work record. Only a person's own `--fresh --force` or `rm --force` discards a leftover,
    schedules refuse `--fresh`, and a record needs a state file, a reader and an expiry. Also rejected: a new flag,
    which would duplicate `--fresh --force`.
- **Amended (#359):** a recovery boot has a disk floor: `emu run`'s `--min-free`, else the default. A breach stops the
  VM, keeps the clone and names `--min-free`. The floor is no fault of the clone, so no discard is advised.
- **Amended (#282):** Recovering a leftover keeps what was queued after its workspace went in.
  - The store renames `pending/` to `applied/` and only then records the clone as started. An export drops
    `applied/`; if the clone is gone without one, its contents are queued again.
  - Reason for the order: an interruption between the two leaves `applied/` with no record, which is queued again. The
    other order would leave a started clone beside a full `pending/`, which cannot be told from newly queued work, so
    a queued reset could run twice.
- **Output (#346):** The host keeps at most 1 MiB of a guest command's stdout and 16 MiB of the status probe's. It
  stops a command that prints more and fails the step. Unrouted guest stdout and stderr reach the terminal through
  `sys.Sanitize`, a line at a time, after a `guest: ` prefix; a line over 8 KiB is cut with `[cut by emu]`. A
  helper's stderr is handled the same way (D-007). Only the tool's own ssh keeps the raw terminal.
- **Amended (#460):** the tool's ssh gets a terminal of emu's relay, which filters what reaches the owner's (D-700,
  D-701).
- **Rejected:**
  - Keeping reuse and relying on the admin self-check alone: the tool would still start where the earlier agent's
    files and processes ran.
  - Running the refreshes as root: the files they write must stay the agent's.

### A session record kept forever, and emu quarantine to stop and freeze a repo (#224) {#D-104}

- **Decision (owner):** `$EMU_STATE/sessions.jsonl` (0600) is an append-only session record, kept forever and never
  rotated. `emu quarantine` stops and freezes a repo and offers no bundle export; `emu import` after the lift does
  that.
  - **Runs.** `emu run` writes a start line once the backend starts the tool: session id, tool, route, `--net`,
    `--yolo`, `--issue`/`--pr`/`--issues`, published ports, subnet or guest address, image id or golden, and pid. It
    writes an end line with the exit status and a reason: `exited`, `deadline`, `disk-floor`, `oom`, `signal`,
    `egress-lost` or `vm-exited`.
  - **Imports.** `emu import` writes each assessed branch (commit, `accept_risky_paths` acceptances, blocking paths,
    secret-scan state), whether `--accept-risky` was given, and whether it imported.
  - **Outbox.** `emu outbox --file` writes each sent draft's name, checksum and issue.
  - Each line is one write to an `O_APPEND` file.
  - **Reading it.** `emu log [--json] [repo]` prints a repo's events. `emu denied` and `emu allowed` match each
    client address and time to a container session's subnet.
  - **Quarantine.** `emu quarantine [repo]` marks the workspace record (`quarantine.since`), creating a record when
    there is none. `Admit` (run, import, sync), `emu clean` and schedule ticks then refuse or skip the repo with
    `try: emu log REPO`, and `emu gc` passes over it. emu then sends SIGTERM to the holder of the workspace lock (the
    lock file holds its pid), stops leftover session containers, and prints a read-only, network-less `docker run`
    and the macOS VM store's path.
  - `--lift` needs a terminal; `emu rm --force` discards.
- **Reason:** After a suspected injection, the owner needs to know which sessions ran with what, how they ended and
  what each import accepted. The owner also needs to stop and freeze a repo without `emu rm`, which destroys the
  evidence.
- **Consequence:**
  - The record grows without limit, but it is small: a few hundred bytes a session.
  - It is not tamper-evident against a process running as the owner (out of scope).
  - A session whose `emu run` is SIGKILLed has no end line; the proxy join treats it as still running.
  - macOS VM traffic reaches the proxy through the ssh tunnel, so `denied` and `allowed` cannot name a VM session.
  - Stopping a macOS VM session goes through its `emu run`: SIGTERM ends the tool and exports the clone, as on a
    logout. A VM whose `emu run` is gone is only reported.
  - `emu outbox --file` refuses while quarantined, because the drafts came from the suspect session. Listing and
    `--show` stay allowed.
  - `emu run` has no `--inspect` mode. On the container route, the printed `docker run` is the way to inspect; on the
    VM route, read the store's tar files.
  - Not run against a real container, VM or schedule.
- **Rejected:**
  - Rotating the record by size: the owner chose to keep it forever.
  - Exporting a bundle from `emu quarantine`: the owner said no.
  - A separate quarantine file beside the workspace record: the record already gates run, import and sync through
    `Admit`.
  - Letting `unattended_overrides` cover `--lift`: a host agent may quarantine, never lift.
- **Amended (#312):** every change to a workspace record reads and writes it under `workspaces/<slug>.lock`, so no
  command erases a mark. `emu gc` reads the record again with the workspace lock held, and checks the mark and deletes
  under the repo's tasks lock, which `emu quarantine` holds while it marks. Lock order: workspace, tasks, record.
- **Amended (#316):** `emu mcp file` refuses while quarantined too, with `--task` for the repo's or the task's mark.
- **Amended (line length):** an import's line holds a bounded share of what a session wrote: the first 100 paths of
  each list, 256 KiB of paths in all, cut names and error, and counts of the rest, so it stays under 4 MiB. A reader
  skips a line over 16 MiB with a warning and keeps the others: the record is never rewritten.

### Host secrets encrypted at rest with dotenvx, key in the login Keychain (#173) {#D-105}

- **Decision (owner):** emu reads and writes dotenvx-encrypted secret stores itself.
  - Two stores use this: the env file (`~/.config/emu/env`) and the MCP OAuth token store (#110). Both go through
    one package, `internal/secretstore` (`All`, `Get`, `Set`, `Encrypt`).
  - The private key is in the login Keychain: service `emu-dotenvx`, one account per store (`env` for the env file).
    emu reads it with `security find-generic-password -w`.
  - emu runs the `dotenvx` binary through `sys.CmdContext` with an argument vector, never a shell string. The
    environment holds only the private key (`DOTENV_PRIVATE_KEY_*`, named after the file's public-key variable).
    dotenvx lets a variable already in its environment win over the file, so no host variable may reach it.
  - `Set` works on a copy, under a `flock` on `<store>.lock`. It copies the store into a private directory beside
    it (same file name) and runs `dotenvx set`. It then decrypts the copy with the Keychain key and checks it holds
    the old secrets plus the new value. Last, it fsyncs, sets mode 600, renames over the store and fsyncs the
    directory. Any failure removes the copy and returns an error; the old file stays untouched.
  - `emu secrets encrypt` migrates a plaintext file, or creates a store holding one seed value, the same way. dotenvx
    makes the keypair in that private directory; emu moves the key into the Keychain and removes the directory.
  - `emu secrets set NAME` reads the value from standard input.
  - dotenvx leaves `NAME!=COMMAND` lines (#107) alone, so they keep working in an encrypted file.
  - emu still reads a plaintext env file, with one warning per run. Refusing it would break the sessions of anyone
    who upgrades.
- **Reason:** backups, Time Machine and copies held readable provider keys and tokens. The owner already uses dotenvx,
  and running its binary keeps its cryptography out of emu.
- **Consequence:**
  - This protects data at rest only: a process running as the owner can ask the Keychain for the key.
  - dotenvx and `security` take the value (or key) as an argument, so it shows in the process table while they run.
    During migration the new private key sits in a mode 700 directory.
  - A plaintext file replaced by `emu secrets encrypt` leaves its old disk blocks and any earlier backup readable.
    Rotate the keys.
  - A session start with an encrypted file needs the `dotenvx` binary on `PATH`.
  - A value with a line break is not passed to a session.
  - Not exercised: the Time Machine snapshot check, and a real Keychain write. Tests use an in-memory Keychain; the
    real dotenvx was run against a temp store.
- **Rejected:**
  - A Go dotenvx implementation: a new dependency and our own crypto.
  - The private key in a `.env.keys` file: a plaintext key beside the data.
  - `dotenvx set` in place: not atomic, writes mode 644, and creates a new keypair when the file has none.
  - Refusing a plaintext env file: breaks existing setups.
  - Passing the value to dotenvx on standard input: dotenvx does not read it.
- **Amended (#286):** the Keychain account is `env:<public key>` or `mcp:<public key>`, so each encrypted file has its
  own item and keeps it when moved. One account per kind of store let a second instance replace the first one's key.
  `SetKey` never replaces an item. The bare `env` and `mcp` accounts of earlier stores are asked for only when the named
  item does not exist, and are never rewritten.
- **Amended (#317):** `Encrypt` hands dotenvx every unquoted `NAME=VALUE` value single-quoted, which dotenvx neither
  expands nor cuts, and keeps the plaintext unless each value reads back as emu read it (a multi-line value is checked
  for presence). A symbolic link is refused: following it would write into a directory emu does not own.

### omp is a session tool (#180) {#D-106}

- **Decision (owner):** `emu run omp` starts omp as a fifth tool, on both routes, at the version `image/clis` pins.
  - **Install.** omp comes from `@oh-my-pi/pi-coding-agent` through `image/clis`' lockfile (#204) with install
    scripts off. The Bun runtime comes from the same lock's `@oven/bun-*` platform packages. Both go in the image and
    the VM golden.
  - **Keys.** omp's env-file keys are `CLAUDE_CODE_OAUTH_TOKEN` and `ANTHROPIC_API_KEY`, and the key forwarder holds
    them. The session gets `ANTHROPIC_BASE_URL` plus either `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` or
    `ANTHROPIC_API_KEY=emu-proxy-held`. (omp takes its OAuth path only for a value containing `sk-ant-oat`.) Its
    ChatGPT provider is the shared omp login (next entry).
  - **Flags and settings.** `--yolo` is `--auto-approve`. Every omp session gets
    `PI_CONFIG_FILES=/etc/emu-omp-settings.yml`. This settings overlay turns off the npm update and plugin checks and
    disables every provider except `anthropic` and `openai-codex`. Policy `env` may not set `PI_CONFIG_FILES` or
    `PI_CODEX_WEBSOCKET`. Antigravity is left out.
  - **Egress.** The session may reach the vendor hosts of the providers its forwarder holds keys for (#186): claude's
    list for Anthropic, codex's for the ChatGPT login. Each list drops the upstream host only the forwarder reaches.
    Anthropic alone is claude's held class. The ChatGPT login alone is a new class, `omp-codex`. Both together are
    `omp-claude-codex`. Neither is the shell class.
  - **Import.** `.omp/` is on the import's blocking agent-config list and `.env` on its blocking environment-file list
    (#207). A session cannot plant config that the host's omp loads.
- **Reason:** without the forwarder, omp's OAuth logins would sit readable in the session, and its egress would widen
  to every provider it routes to (#85). With both providers held by the forwarder, the session holds no credential and
  reaches only its providers' vendor hosts. In the owner's test the openai-codex login and a prompt worked with no new
  host. The only hosts refused were the npm registry and unused providers' model catalogs; the overlay turns those
  off rather than allowing them. The npm lockfile install (the owner's choice over the release binary) gives omp the
  same pin, integrity check and script-free install as the other CLIs.
- **Consequence:**
  - Two more egress classes. Each profile's pool now splits into 16 slices: the smallest pool is a /24, and /25 pools
    are refused. The macOS VM listeners use ports 3132-3149 (`EMU_PORT_BASE` up to 65514).
  - A login made inside an omp session (in the repo's `~/.omp`) reaches no provider. Its upstream is refused whenever
    the forwarder holds that provider. An omp session with neither key nor login reaches no vendor host.
  - omp's OAuth requests carry another client's identity, with a token every repo shares. That is an account-terms
    risk emu cannot settle.
  - Not run live: an Anthropic prompt on each route (owner).
- **Rejected:**
  - The pinned release binary (section 1.1 of the design): the owner chose the npm lockfile.
  - Allowing the catalog and registry hosts the test saw.
  - A per-session login inside omp.
  - Antigravity: it downloads Google's agy at first use and would need its own pin and hosts.
- **Amended (#240, D-556):** "at the version `image/clis` pins" is the version of the pins in use on the host: emu's
  own, or an override `emu run` matched from the host's omp. A matched omp whose `engines.bun` the pinned Bun misses
  moves the three `@oven/bun-*` pins with it; `image/omp-settings.yml` stays written for the pinned omp, which the
  match prompt says.
- **Amended (#443, D-716):** the vendor hosts of the providers its forwarder holds are no longer in an omp session's
  reach. The classes stay, each with the upstream hosts it refuses.

### omp's ChatGPT login is held on the host and by the key forwarder (#180) {#D-107}

- **Decision (owner):** sessions never talk to omp's auth broker. The ChatGPT login lives on the host, and the key
  forwarder uses it for the session.
  - **The store.** `emu login add omp` runs the host's `omp login openai-codex` against an owner-only store,
    `$EMU_STATE/logins/omp/` (#181's store, lock and pin). It holds omp's own `agent/` directory, a `home/`, and
    `credential.json` (the access token omp printed last).
  - **Host runs of omp.** Each gets only `HOME` and the working directory in the store,
    `PI_CODING_AGENT_DIR=<store>/agent`, `OMP_AUTH_ENCRYPT=0`, and the host's `PATH`, terminal and locale.
  - **Session start.** emu reads the token under the store lock. If the token would not outlive the deadline plus
    10 minutes, emu runs `omp token openai-codex --force-refresh` (no listener) and pins its account.
  - **The forwarder.** The token goes to the session's key forwarder on stdin, on a new `chatgpt` route:
    `POST /backend-api/codex/responses` and `GET /backend-api/codex/models`, with the OpenAI body rules, and
    `chatgpt-account-id` and residency set from the token's claims. One forwarder holds the env file's Anthropic key
    and the ChatGPT token together and picks the key by path. `emu-keyproxy` takes `--provider` once per key, and one
    key per stdin line. `chatgpt.com` joins the keys listener.
  - **The session side.** The session gets `~/.omp/agent/models.yml`, linked read-only as codex's `auth.json` is. It
    points openai-codex at the forwarder with a placeholder key and remote compaction off. The session also gets
    `PI_CODEX_WEBSOCKET=0`.
  - **Logout.** `emu login rm omp` reads the refresh token from `omp auth export`, revokes it at `auth.openai.com`
    with codex's client id, then deletes the store.
- **Reason:** an auth broker would run a large third-party runtime as a process sessions can reach, with the owner's
  rights, accepting credential uploads from anyone holding its bearer token. One session could then plant a login that
  every later session of every repo would use (security review, epic #183). `omp token` has no listener, and no
  session can reach the store. omp accepts a `models.yml` base URL for openai-codex and sends the account header only
  for a JWT. So the forwarder can stand in for `chatgpt.com` and add the header itself. Unlike codex (D-025), the
  session then needs no token at all.
- **Consequence:**
  - Every omp session of every repo draws on one ChatGPT account, spendable only through the forwarder's two paths.
  - `emu login add omp`, and every omp session start that needs a refresh, depend on omp on the host. Without it they
    fail and name the install.
  - The forwarder's key line limit rises to 8 KiB to fit the JWT.
  - Tested with fake tokens and a fake omp only. Whether the ChatGPT backend wants more than the account and
    residency headers from this client is unverified until the owner's live prompt in two repos.
- **Rejected:**
  - The omp auth broker as a session sidecar or host process (above).
  - A shared `agent.db` in sessions: shared writable state across repos, as #181 rejected for codex.
  - Giving the session the access token, as codex does: the forwarder can hold it, so it should.

### A provisioning run's child output goes to a log file, not the scrollback {#D-108}

- **Decision (owner):** `emu vm golden provision` writes its child programs' output to a log file instead of the
  screen.
  - The children are each step's host programs: ssh into the guest, and the tar pipe. Their stdout and stderr go to
    `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log`. The file is mode 600 in a 700 directory, one per run, with a
    `==> STEP` heading before each step's output.
  - While steps succeed, none of it is printed, with or without a terminal.
  - When a step fails, emu prints that step's last 40 log lines (each through `sys.SanitizeLine`), then the log's
    path, then the error.
  - Unchanged: emu's own `Info` lines, the `emu-vm` process's stderr, and the downloads before the first step.
- **Reason:** pip resolver logs, npm warnings and `simctl` lines flooded the scrollback. They hid the single status
  line and emu's own messages.
- **Consequence:** the log can hold what the guest's tools print, so it is owner-only. emu keeps the logs and does not
  prune them. A step's output is not shown live; read the log with `tail -f`.
- **Rejected:**
  - Printing everything when stderr is not a terminal: the capture is the same either way, so a CI run is just as
    quiet and just as easy to debug.
  - Deleting the log after a success: the owner may want to read the warnings of a good run.

### `allowed_actions` in `ls`, `review` and `outbox --json`, and no `hint` (#229) {#D-109}

- **Decision (owner):** three `--json` outputs carry `allowed_actions`, a list of what the reader can run next.
  - Where: `emu ls --json` (per workspace), `emu review --json` (on the document and on each branch) and
    `emu outbox --json` (per route).
  - Each item looks like `{"action": "import", "command": "emu import /repo"}`: a stable snake_case name and a
    runnable, shell-quoted command.
  - The list follows the item's state and uses the commands emu's own refusals already name. `import` is for a
    workspace holding work emu import has not brought back. `review` is for a repo or an imported branch. `file` is
    for an outbox with a ready draft.
  - There is no `hint` field, because no `--json` command prints an error as JSON. The `try:` line of a refusal on
    stderr is the hint.
- **Reason:** a host agent driving emu had to encode the state machine itself to know what is valid next.
- **Consequence:**
  - The field never lists `--accept-risky`, `--yes`, `--force`, `denied --allow`, `--accept-secret`, `--sum` or
    `--reviewed`.
  - A command carries no text a session wrote, except a branch name emu validated as a ref, quoted with
    `sys.ShellQuote`. Draft titles, bodies and file names never appear. Tests assert both rules.
  - A listed command is not a grant: the gates still apply when it runs.
- **Rejected:**
  - Listing the override beside the review: it hands a program the way past a gate (#76).
  - `outbox --show NAME` as an action: the file name is the session's text.
  - An error object with a `hint` in `--json`: nothing prints one, and adding it would change the contract for every
    command.

### An idle watchdog for runs without a terminal: `--idle-timeout`, 20m in schedule ticks (#227) {#D-110}

- **Decision (owner):** an unattended session ends when its tool goes quiet for too long.
  - Set it with `emu run --idle-timeout DUR|off` or the policy key `idle_timeout` (global or per repo). A session
    whose tool writes nothing to stdout or stderr for DUR ends the way `--timeout` ends it. Container: stop, then
    remove. macOS VM: SIGTERM to the tool's ssh, then the export.
  - "Output" is any byte emu relays: the docker client's on the container route, ssh's on the macOS VM route.
  - Defaults: off for a one-off run, 20m in a schedule's ticks (the tick sets `EMU_SCHEDULE_TICK` in emu run's
    environment). The flag wins, then the repo's table, then the global key.
  - A session at a terminal never gets it.
  - The session record's end `reason` is `idle-timeout`; `deadline` stays the reason for the total limit. emu run's
    stderr, which a tick logs, says `the tool produced no output for Ns (--idle-timeout DUR)`.
- **Reason:** `--timeout` bounds only total time. A hung CLI in an unattended run held the repo's one session slot
  until the full timeout.
- **Consequence:**
  - With the watchdog on, emu relays the tool's output through a pipe instead of giving the docker client or ssh its
    own stdout and stderr.
  - A tool that thinks or retries silently for longer than the limit is ended, for example a throttled claude retrying
    429s. Such a repo sets `idle_timeout` higher or to `"off"`.
  - `idle-timeout` counts as an abnormal end toward a schedule's pause (#228).
- **Rejected:**
  - A default for every run without a terminal: the owner wants one-off runs to keep it off.
  - Storing `--idle-timeout 20m` in each schedule's arguments, as `--net llm` is stored: the flag would beat the
    policy key, and existing schedules would not get it.
  - Using `--timeout`'s reason for both limits: the record could not tell a hang from a long run.
- **Amended (#454):** the slot a hung run holds is that of its workspace. Another workspace of the repo stays free
  (D-725).

### Dev sessions get Go modules from emu's own module proxy, never from storage.googleapis.com (#237) {#D-111}

- **Decision (owner):** dev sessions fetch Go modules from `emu-goproxy`, one shared container that speaks the Go
  module proxy protocol.
  - **What it is.** Code in `cmd/emu-goproxy` and `internal/goproxy`; image `emu-goproxy:<digest of its sources>`,
    built by `emu build` and `emu up`. It runs in the proxy's compose project.
  - **What it answers.** GET and HEAD only (anything else gets 405). Only the protocol's paths, with the module path
    and version in their escaped form (anything else gets 404). `/sumdb/sum.golang.org/...` passes through to
    `sum.golang.org`, and the container answers `supported` itself.
  - **Where it fetches.** From `proxy.golang.org`, following the redirect to `storage.googleapis.com` itself. It goes
    out only through Squid's `goproxy` listener (container port 3151). That listener serves only its own internal
    network, and its list (`allow-goproxy.txt`) is exactly those three hosts. `proxy.golang.org` and `sum.golang.org`
    are not in `proxy/allow-dev.txt`.
  - **How sessions reach it.** A dev container session's network gets the container joined to it, and the session
    gets `GOPROXY=http://emu-goproxy:3150,direct`. A dev macOS VM session's tunnel adds
    `-R 127.0.0.1:3131:127.0.0.1:<published port>`, and the session gets `GOPROXY=http://127.0.0.1:3131,direct`. A
    `GOPROXY` in the repo's policy env wins.
  - **Cache.** The responses that never change (.info, .mod, .zip) are cached under `$EMU_STATE/gomod`, least recently
    used dropped first. A write that takes the cache past 10 GiB prunes it to 9 GiB; the proxy counts the bytes it
    writes and walks the cache only then. `emu gc --delete` prunes it to 10 GiB.
  - It logs method, path and status only. The start self-check expects it to answer on dev and not on llm.
  - Amended (#15): each log line also names the client's address, so emu can count a verify run's failed fetches
    (D-181).
  - **Amended (#305):** only the `.info`, `.mod` and `.zip` of a complete semantic version are cached. An `.info` for a
    branch or a short version passes through, as its answer moves.
- **Reason:** `proxy.golang.org` redirects every module zip to a signed URL on `storage.googleapis.com`. Allowing that
  host would let a dev session upload to any bucket it names. Squid sees only the host of a tunnel; reading the
  method and path needs TLS interception, which D-022 rejects.
- **Consequence:**
  - The go command fetches `GOPRIVATE`/`GONOPROXY` modules directly, never through a proxy. So the proxy and its cache
    only ever hold public modules.
  - A module `proxy.golang.org` lacks falls back to `direct`: git through the dev listener, so GitHub only.
  - An llm session has no Go module access.
  - `GOSUMDB` stays the default and goes through the proxy; `sum.golang.org` is on no session's list.
  - The container's port is published on the host's loopback (`EMU_PORT_BASE` + 22, default 3150). The egress network
    (not internal) is attached for that alone. The binary sends every request through the proxy URL it is given and
    ignores `NO_PROXY`.
  - Recreating the container drops it from live sessions' networks. So `emu run` keeps an older one while sessions are
    live, and `emu reload` replaces it.
  - Rejoining: `emu reload`, and `emu up` or `emu run` when the proxy was not running (after `emu down`), rejoin the
    proxy to every live session network (aliased on the key forwarder and MCP gateway networks). They also rejoin the
    Go module proxy to each dev network (`docker.ReconnectProxy`, #360). The drop lasts only while the containers
    restart.
  - The same rejoin runs when `docker compose up` itself started or replaced a container (a changed `compose.yaml`).
    `proxy.Up` reports this as `started`: it did real work, not the quick no-`--wait` path. So a session start with
    both containers up and unchanged adds no docker call (#413).
- **Rejected:**
  - `storage.googleapis.com` in `allow_dev`: it allows uploads.
  - One proxy per session: the cache would not be shared, and each session would start another container.
  - Serving private modules: they never reach a proxy.
  - Caching the version list, `@latest` or the checksum database: they change upstream.
- **Amended (#442):** `direct` reaches GitHub through the proxy's GitHub route (D-710), as no session's list has
  github.com.

### `emu denied` hides the macOS VM's background traffic by default and attributes the rest by time (#238) {#D-112}

- **Decision:** `emu denied` sorts the macOS VM route's denials by time and hides the guest's own background traffic.
  - The VM route's connections reach the proxy through published ports. So the proxy sees them from the `emu-egress`
    network's gateway address (`docker network inspect`), not from the guest. `emu denied` and its resolver treat
    that address as the VM route.
  - A request made while a macOS session's `start`/`end` lines cover its time belongs to that session.
  - Any other request is `vm-background`, the guest's own Apple traffic. It is hidden unless `--all`, and counted on
    stderr.
  - `--session NAME` and `--repo PATH` keep only that session's entries, or the repo's sessions' entries (by the
    `start` lines' `slug`). They never keep the background.
  - The filters run before the last-N cut.
- **Reason:** background traffic can fill the log (1928 of the last 2000 entries in one sample). It pushes a session's
  own denials out of `emu denied N`.
- **Consequence:** the guest's background requests made while a macOS session runs show as that session's. The proxy
  cannot tell them from the agent's: same address, and no listener in the log. `--json` gains `vm_background`; its
  other fields are unchanged.
- **Rejected:**
  - Hiding everything from the gateway address: it would hide a macOS session's real denials.
  - Logging the listener port in squid's access log: a format change for the proxy, and the digest label would mark
    every running proxy stale.

### omp sessions load the MCP gateway's servers from a read-only plugin directory (#110, #180) {#D-113}

- **Decision:** an omp session with MCP servers gets `--plugin-dir DIR` ahead of its own arguments
  (`mcprun.OmpArgs`, `mcprun.OmpMCP`).
  - DIR holds one file, `.mcp.json`:
    `{"mcpServers":{"emu-NAME":{"type":"http","url":"<gateway>/NAME/mcp"}}}`.
  - On docker, DIR is `/etc/emu-mcp`, with the file bind-mounted read-only, as gemini's settings are. On the VM it is
    `/private/var/emu-mcp`, installed root-owned by the guest admin, as gemini's settings are.
  - omp names each server `emu-mcp:emu-NAME`.
- **Reason:** omp 19.3.0 (`@oh-my-pi/pi-coding-agent`, `image/clis/package-lock.json`) has no MCP flag or variable
  (`src/cli/flag-tables.ts`). It reads MCP servers, http and sse included, from three places:
  - `.omp/mcp.json` in the project;
  - `mcp.json` in its agent directory (`~/.omp/agent`, `src/discovery/builtin.ts`);
  - plugin roots. `--plugin-dir` adds a root. A root without a `plugin.json` is a Claude-style plugin, and omp loads
    its root `.mcp.json` (`src/discovery/claude-plugins.ts`, `resolvePluginMCPConfig`; `legacyProviderAllowed`
    admits it).

  A plugin root keeps the configuration out of the repo and out of HOME, where `~/.omp/agent` also holds the shared
  login's `models.yml`. The repo's and the user's own servers still load.
- **Consequence:** server names in omp carry the plugin's name as a prefix. Like the other CLIs' forms, this one was
  read from the pinned sources, not run against a live gateway. An omp pin bump must recheck `--plugin-dir` and the
  plugin `.mcp.json` lookup.
- **Rejected:**
  - `~/.omp/agent/mcp.json`: a second file in HOME beside the login's `models.yml`, which a session's agent could
    rewrite.
  - `PI_CODING_AGENT_DIR`: it moves omp's whole agent directory, and the login with it.
  - `<repo>/.omp/mcp.json`: it writes into the repo the session exports.
- **Amended (#409):** the repo's own project MCP servers still load in an omp container or VM session. That covers
  `.omp/mcp.json`, `.mcp.json` and the other project sources omp reads.
  - This is by design and matches every other tool. Those servers run inside the sandbox like any other repo code the
    agent runs, and an omp-only switch would make omp differ from claude and codex.
  - `emu host run` does set `mcp.enableProjectConfig: false` (and `mcp.allowedServers`) in its omp overlay, because
    there the tool runs on the host, not in a session.
  - Rejected: an omp-only `--config` overlay with `mcp.enableProjectConfig: false` (inconsistent across tools);
    `mcp.allowedServers` (unverified against plugin-prefixed names); turning repo-local MCP off for every tool (a
    larger policy change).
  - omp 19.3.0 and 19.4.8 have no Cursor project MCP source. (`~/.cursor/mcp.json` appears only in their one-time
    home-directory migration.) So the host profile's source list is complete.

### Image-extension pin drift is warned about at `emu run`, and `shell` arguments after `--` are the command (#182) {#D-114}

- **Decision:** two small `emu run` changes.
  - **(A) Pin drift.** A container session on an image extension warns on stderr, without refusing, about each known
    pin that differs from the host checkout. The image's side is its `emu.pin.NAME` labels. Two pins are checked:
    - `POSTGRES_MAJOR`, against the major version of the `postgres:` image in the repo root's compose file
      (`docker-compose.yml`, `compose.yaml`, `compose.yml`);
    - `PLAYWRIGHT_VERSION`, against the resolved `@playwright/test` in `pnpm-lock.yaml`, `package-lock.json` or
      `yarn.lock`.

    The table is `pinChecks` in `internal/emu/pindrift.go`. A missing label, file or match is skipped. Each file is
    read up to 16 MiB.
  - **(B) `shell` arguments.** For the `shell` tool, what follows `--` is the command to run. A first argument
    starting with `-` (`-- -c '...'`) is refused, and the message names `emu run shell -- bash -c '<command>'`.
- **Reason:** a template's pins can drift from the repo it serves with no warning (#182): PostgreSQL 17 against a
  repo needing 18, or a Playwright whose browsers path is read-only and cannot fix itself. And
  `emu run shell ... -- -c ...` would run a program named `-c`, which looks like a bash flag.
- **Consequence:** only these two pairs are checked; a new pair is a row in the table. The check reads the repo root
  only, never a monorepo package's workspace and never the session. It does not run on the macOS routes, which run no
  extension image.
- **Rejected:**
  - Refusing on drift: a pin may differ on purpose.
  - Checking at `emu build --image`: the image then has no session or repo to compare.
  - Passing `-c` through to bash for `shell`: the tool's command is the program and its arguments, as everywhere
    else after `--`.

### A linked worktree of a configured repo uses that repo's `[repo]` table (#182) {#D-115}

- **Decision:** a linked worktree (`git worktree add`) of a repo that has a `[repo."<path>"]` table uses that table,
  unless the worktree has a table of its own.
  - It gets every key, the repo-only ones included, in every lookup: `emu run`, `emu policy show`, import, ls, rm,
    gc, clean, sync, review, verify, schedules, MCP. A table naming the worktree's own path wins.
  - The match (`internal/policy/policy_worktree.go`) needs all three checks to pass:
    - the root's `.git` is a regular file;
    - `git rev-parse --git-common-dir` in the root resolves (symlinks followed) to exactly `<table path>/.git`;
    - `git worktree list --porcelain` in the table's repo names the root.
  - Both git commands run with hooks and fsmonitor off and a 10-second limit. The answer is cached per root for the
    command.
  - `emu policy show` adds `# policy [repo] settings come from [repo."<main>"] (via worktree of <main>)`, and
    `--json` adds a `worktree_of` field.
  - The worktree keeps its own workspace and slug (`repo.SlugOf` hashes its own real path). So a branch gets its own
    session with the main repo's image and policy.
- **Reason:** a host worktree already gets its own workspace. Without the table, though, it runs the base image without
  the repo's `image`, `mem` and `context`, so testing a branch would mean checking it out inside the repo's one
  workspace (#182). A worktree is the same owner's checkout of the same repository, so inheriting the table is
  intended.
- **Consequence:**
  - The table carries keys that widen a repo's session: `env`, `siblings`, `accept_risky_paths`, `provider_tools`,
    `allow_betas`, `mcp`, `unattended_overrides`.
  - A directory with a crafted `.git` file gets no table. That holds whether the file names a configured repo's git
    directory or an existing worktree's admin directory, because the configured repo's own worktree list does not
    name it.
  - `include`, `context` and `siblings` name paths relative to the worktree's own root. Untracked files in the main
    checkout are not in a new worktree, and a worktree at another depth finds siblings at other paths.
  - A worktree whose directory is gone matches nothing.
- **Rejected:**
  - Matching by the `.git` file's text alone: any directory could claim any repo.
  - A per-session `--branch` workspace beside the repo's one workspace: a second workspace model when git already has
    one.
- **Reopened (#259):** this stands for host worktrees. A task workspace is a second workspace, not a worktree, and the
  rejection of a second workspace model no longer holds for tasks (D-132).
- **Amended (#54):** the git checks of the match moved to `internal/repo/worktree.go` (`LinkedCommonDir`,
  `ListsWorktree`), which also resolve a task command's linked worktree to its main checkout (D-240).

### Read-only host credentials held by the key forwarder (#242) {#D-116}

- **Decision (owner):** the session's key forwarder can hold read-only host credentials, declared in a global
  `[credential.NAME]` policy table.
  - The table's keys: host, env-file `source`, `header`, `scheme`, `paths`, `headers`, `url_env`, `token_env`.
  - The forwarder is `emu-keyproxy`: the same `<session>-keys` container or host process, which now also starts for a
    credential alone. Only `--net dev` sessions get credentials.
  - The session reaches the credential at `<forwarder>/cred/NAME` through the variables in `url_env`, and gets
    `emu-proxy-held` in `token_env`.
  - The forwarder sends `GET`/`HEAD` only, with no body, on the declared paths. It checks the escaped path: no empty,
    `.` or `..` segment, and no encoded slash, backslash or dot.
  - It forwards a fixed set of read headers plus the table's `headers`, replaces the client's credentials, does not
    follow redirects, and logs method, path and status.
  - Every repo gets every table. A `[repo]` table can only narrow it: `credentials` picks a subset, and
    `credential_paths` sets narrower paths.
  - Declared hosts join `allow-keys.txt`, never a session's list.
- **Amended (#447):** a table without `paths` is an error, and a repo gets only the tables its `credentials` lists,
  none without the key (D-620).
- **Amended (#472):** a table with `kind = "git"` fetches git repositories over smart HTTP, which needs `POST` (D-660).
- **Amended (#472):** with `kind = "npm"` or `"pypi"` it rewrites the addresses in a registry's documents (D-748).
- **Reason:** a session needed a GitHub read token (and later registry tokens) that it cannot read, the same property
  D-022 gives provider keys. TLS interception stays rejected, so clients reach the host by base URL.
- **Consequence:**
  - The `gh` CLI cannot use it, since it speaks only HTTPS to its host. `curl`, octokit and other base-URL clients
    can.
  - A token can be spent on reads within the declared paths for the session's lifetime. Use one that is read-only at
    its issuer.
  - A provider's API host or key cannot be declared.
  - Writes stay on `emu outbox`.
- **Rejected:**
  - Write methods behind an opt-in: the owner said never.
  - git smart-HTTP fetch through the forwarder: it needs POST to `git-upload-pack`; out of scope.
  - A per-repo opt-in like `mcp`: the owner chose global with narrowing.
  - Credentials in llm sessions.
  - A `gh` shim via `GH_HOST=github.localhost`: it relies on an undocumented gh dev path.

### Dev sessions get npm, PyPI and crates.io through emu's read-only registry proxy (#243) {#D-117}

- **Decision (owner):** the `emu-goproxy` container (D-111) also serves npm, PyPI and crates.io to dev sessions.
  - Paths: npm at `/npm/`, PyPI at `/pypi/`, crates.io's sparse index at `/crates/`. GET and HEAD only, through the
    same Squid `goproxy` listener and the same 10 GiB cache.
  - These hosts are no longer in `allow-dev.txt`: `registry.npmjs.org`, `registry.yarnpkg.com`, `pypi.org`,
    `files.pythonhosted.org`, `crates.io`, `index.crates.io` and `static.crates.io`.
  - Index documents (npm packuments, PyPI project pages, sparse index files) pass through uncached. Their package URLs
    are rewritten to the address the client used.
  - Packages (tarballs, wheels and sdists, `.crate` files) are cached. Path elements are validated, and upper case is
    escaped (`!x`) so names never collide on the host's case-insensitive file system.
  - Dev sessions get `npm_config_registry`, `pnpm_config_registry` (pnpm 11 ignores the npm one, #322),
    `npm_config_audit=false`, `YARN_NPM_REGISTRY_SERVER`, `YARN_UNSAFE_HTTP_WHITELIST`, `BUN_CONFIG_REGISTRY`,
    `PIP_INDEX_URL`, `PIP_TRUSTED_HOST` and `UV_DEFAULT_INDEX`. Policy `env` wins, as for `GOPROXY`.
  - cargo takes no source replacement from the environment (checked with cargo 1.100). It reads it from
    `/.cargo/config.toml` in the image and `/Users/.cargo/config.toml` in the macOS golden.
- **Reason:** Squid allows by CONNECT host only. So a session that could download from a registry could also publish
  there with an attacker's token, the risk D-111 closed for `storage.googleapis.com`. Reading the method needs TLS
  interception, which D-022 rejects.
- **Consequence:**
  - No session can publish, search, audit or log in to these registries.
  - Lockfiles naming another host (yarn 1's `registry.yarnpkg.com`) need re-locking. uv rewrites `uv.lock` against the
    proxy (D-118).
  - Private registries are unsupported until a `[credential]` (D-116) is wired to them.
  - An older macOS golden lacks the cargo file until provisioned again (the golden digest includes it).
  - An llm session still has no registry.
- **Rejected:**
  - A separate container and listener per ecosystem, or one for all three: the owner wants one proxy, one listener
    and a shared cache, and the Go proxy's container already has the network, port, tunnel and cache.
  - Caching index documents: they change upstream.
  - cargo configuration in the session's HOME: the agent can write it, and it is kept per repo.
- **Amended (#424):** `emu vm golden provision` also installs its npm and pip packages (`vm_tools` and the agent CLIs)
  through the registry proxy, because the dev listener refuses the registries (403).
  - The tunnel forwards the guest's `127.0.0.1:3131` to the registry proxy, beside `127.0.0.1:3128` to the dev
    listener of a shell session.
  - `provision.sh tool-npm`, `tool-pip` and `agent-clis` get a dev session's registry settings (`driver.RegistryEnv`
    at the guest's `127.0.0.1:3131`). They go as `--env` arguments into `_emu-build`'s environment only, and are
    written nowhere in the golden.
  - The web proxy stays for what no registry serves: a git dependency, or an allowed install script's download.
  - The tunnel opens as a step after `guest-pf`. The guest's filter keeps state only from a connection's first packet,
    so a tunnel opened before it is dropped (ECONNREFUSED 127.0.0.1:3128).
  - `npm ci` of `image/clis`' lock fetches its `registry.npmjs.org` URLs from the configured registry
    (`replace-registry-host`'s default, read in npm 11.20, Node 26.13.1's). It still checks every integrity hash.
  - No proxy or host port reaches the recorded trees, the manifest or the digest. npm's hidden lockfile keeps the
    lock's URLs, a global install writes none, and neither `npm ls --parseable --long` nor `pip freeze` prints a URL.
  - Rejected: the registry hosts on the dev listener (reopens publishing).
- **Amended (#64):** the same container serves container images read-only, on a listener of its own whose root is
  `/v2/` (D-430), with its own token handling (D-431) and digest-checked cache (D-432).
- **Amended (#474):** an `llm` session of a repo with `llm_registry = true` has the registries too (D-641).
- **Amended (#442):** the same container serves GitHub read-only to dev sessions (D-710). Golden provisioning gets the
  port without it, and no GitHub from the web proxy either (D-711).
- **Amended (#475):** the proxy also serves Maven Central, the Gradle plugin portal, RubyGems and NuGet (D-741).
- **Amended (#472):** a private registry needs a `[credential]`, whose forwarder holds the token (D-748).

### uv.lock goes through a git clean filter in dev sessions; proxy URLs stop the import (#243) {#D-118}

- **Decision (owner):** in dev sessions, git cleans proxy URLs out of `uv.lock` when it is staged, and the import stops
  on any proxy URL left.
  - The problem: uv has no mirror setting (astral-sh/uv#9053, closed by design; #6349 open). So a session's `uv sync`
    against `UV_DEFAULT_INDEX` rewrites every `uv.lock` URL to the registry proxy's (checked with uv 0.9.16 on two
    other repos).
  - Dev sessions get `GIT_CONFIG_COUNT`/`KEY`/`VALUE` that set two things. `core.attributesFile` points to
    `/etc/emu-registry.gitattributes` (`image/registry.gitattributes`, in the image, and in the macOS golden by
    `provision.sh registry-attributes`). `filter.emu-registry.clean` is a `sed` that maps the session's proxy URLs
    back to `https://pypi.org/simple` and `https://files.pythonhosted.org/`.
  - So `git add uv.lock` stages PyPI's lock.
  - The import's gitleaks config adds the rule `emu-registry-proxy-url`. It finds either route's proxy URL in any
    imported file and stops the import like a secret.
- **Reason:** this keeps PyPI publishing closed (D-117) and uv usable. The import rule catches what the filter misses:
  another lockfile format, a tool that replaces `GIT_CONFIG_COUNT`, or an agent that edits its git config.
- **Consequence:**
  - In a session the work-tree `uv.lock` holds the proxy's URLs while the commit holds PyPI's. `git status` can list
    it as modified until `git add`.
  - Resolution kept the locked versions on both repos (the staged lock equalled HEAD).
  - `core.attributesFile` replaces a session's own global attributes file.
  - An older macOS golden lacks the attributes file until provisioned again (the golden digest includes it). Until
    then its filter is unset, and the import rule stops a rewritten lock.
- **Rejected:**
  - Putting pypi.org and files.pythonhosted.org back on the dev list: reopens publishing.
  - Dropping `UV_DEFAULT_INDEX`: uv repos could not install in a session.
  - `uv sync --frozen`: it downloads from the denied files host.

### Shared linters in the base; plain `emu build` rebuilds every extension (#179, #244) {#D-119}

- **Decision (owner):** tools that more than one repo needs go in the base image (D-053's rule), and a plain
  `emu build` rebuilds every extension.
  - `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete` (release binaries pinned by version and sha256) and
    `lsof` (apt) are in `image/Dockerfile`, not the templates.
  - The `go-dev` template, which held only `golangci-lint` and `shellcheck`, is removed. emu's own repo needs no
    extension on the container route. `moon` keeps only moon.
  - A template that would carry a tool another template already carries moves that tool to the base instead.
  - A plain `emu build` rebuilds every extension defined under `~/.config/emu/images/`, after the base and helper
    images, in name order. One that fails (bad name, refused definition, failed build or check) is reported, keeps
    its previous `:latest`, and does not stop the others. `emu build` then exits non-zero naming each.
  - `emu build --image NAME` still builds one.
- **Reason:**
  - Templates pinned the same tools: `shellcheck` in three, and `golangci-lint`, `cargo-audit` and `cargo-machete` in
    two each, all at the same versions. The duplicate sha256 pins can drift apart, and each image stores the same
    layers again (#179, #244). A repo can select only one image, so a repo needing two templates' tools forces the
    duplication.
  - A base rebuild left every extension on the old base until rebuilt by hand. That delays the base's fixes to those
    sessions and keeps the old base's layers on disk.
- **Consequence:**
  - The base grows by the five tools for every repo. They are linters only: no daemons, listeners or setuid.
  - They are one version for every repo. A repo that needs another version installs it in its extension over
    `/usr/local/bin`.
  - The templates' recorded sizes predate the move.
  - `emu build` takes as long as the defined extensions take to build. Moving a directory out of `images/` leaves
    that extension out. An owner's copy of `go-dev` under `~/.config/emu/images/` still builds until removed.
- **Amended (#21):** `semgrep` joins the shared tools in the base image (D-053's rule: gates and `semgrep mcp` in
  `.mcp.json` need it on PATH in more than one repo).
  - It is a uv venv at `/opt/semgrep` installed from `image/semgrep-requirements.txt` (`--require-hashes --no-deps`),
    the pattern of the `python-dev` template; `just pins` reads its version from that file.
  - `SEMGREP_SEND_METRICS=off` and `SEMGREP_ENABLE_VERSION_CHECK=0` are set in the image.
  - Registry rules (`--config auto`, `p/...`) need semgrep.dev, which stays off the allowlist; local rule files work.
  - Rejected: a template (a repo can select only one image, so a second template would carry it again); `pipx` or
    `pip install` into the system Python (no hash check on the dependency tree).
  - It adds 353 MB to the image (`/opt/semgrep`, semgrep 1.188.0 on arm64).
- **Rejected:**
  - One combined image (D-053): per-repo pins such as Playwright's conflict.
  - `--image all` with the default unchanged: stale extensions would stay the default.
  - Stopping at the first failed extension: one broken definition would block the rest.
- **Amended by D-120:** bare `emu build` no longer builds anything. `emu build all` does what it did, and
  `emu build refresh` rebuilds only what emu built before and is out of date.
- **Amended (#55):** `image/semgrep-requirements.txt` overrides semgrep's own pins of `mcp` (1.29.0) and `wcmatch`
  (8.x) with releases that fix their advisories (1.30.0, 13.0), as no semgrep release allows them.
  - The file's header lists the overrides and the `uv pip compile` command; the other pins are unchanged.
  - `--no-deps` installs the venv without checking semgrep's declared ranges. A scan's results, its rule `paths`
    globs and the `semgrep mcp` tools are unchanged with the overrides.
  - Each override is dropped once a semgrep release allows a fixed version.
- **Amended (#100):** `semgrep mcp` does not run in a session, so the #21 reason above holds for gates only.
  - At startup, for every transport (stdio included), it fetches OAuth authorization-server metadata from
    semgrep.dev. The proxy refuses that host, and the server exits before it reads stdin.
  - It also exports OpenTelemetry traces and logs to telemetry.semgrep.dev despite `SEMGREP_SEND_METRICS=off`; the
    proxy refuses those too.
  - Scans with local rule files work. semgrep stays in the base image for them.
  - Rejected: allowlisting semgrep.dev (it would also open registry rules and telemetry); patching semgrep in the
    image. Revisit once a semgrep release skips the lookup for the stdio transport.

### `emu build` takes explicit targets: refresh, all, base or extension names (#179, #244) {#D-120}

- **Decision (owner):** `emu build` has no default target. Bare `emu build` is a usage error that names the targets
  and the defined extensions.
  - **Targets**, given as operands:
    - `all`: base and helper images, then every extension under `~/.config/emu/images/`, whether built before or not;
    - `base`: base and helper images only;
    - extension names: several allowed, and beside `base` too;
    - `refresh`.
  - `all` and `refresh` stand alone. A target named twice is an error.
  - **`refresh`** rebuilds `emu:latest` only when its `emu.assets` label is not the binary's digest. It builds a helper
    image only when its content-named tag is missing. It rebuilds only extensions in the `Stale` or `Edited` state
    (`imageext.Check`), never one that was never built or that emu did not build.
  - After `base`, emu names on stderr the built extensions it left on the earlier base, with `emu build refresh` as
    the fix.
  - **Reserved extension names:** `all`, `base`, `refresh`, `mcpgw`, `goproxy` and `keyproxy`. A base build deletes
    the other tags of emu's own `emu-mcpgw` and `emu-goproxy` repositories, which would take an extension's `:latest`.
  - `--image` is removed.
  - Refusals that name a rebuild say `emu build refresh` (base out of date or missing), `emu build base` (building an
    extension without a base) or `emu build NAME`.
- **Reason:** one set of targets is easier to read and extend than a bare command plus a flag, and a required operand
  is the usual form of a required input. `all` builds templates the owner copied but never built. `refresh` is the
  routine command after an update or a pin edit: it skips what has not changed, so a rebuild costs only what changed.
- **Consequence:** bare `emu build` and `emu build --image NAME` are usage errors. `refresh` trusts the labels: an apt
  or upstream change with the same `image/` assets does not rebuild the base. Use `base` or `all` for that.
- **Rejected:**
  - A required `--image` flag taking `all`, `base` or a name: a flag that must always be given is an operand, and it
    takes one name per flag.
  - Keeping bare `emu build` as all: the targets stay split between two forms.
  - Naming the refresh target `upgrade` (suggests version bumps, which it never makes) or `stale`.

### Every session gets an emu guide, and claude and omp are told to read it (#257) {#D-121}

- **Decision (owner):** `emu run` writes `emu-guide.md` into the session's context directory (`$EMU_CONTEXT`), and
  tells the agent to read it.
  - It is written on both routes, whether or not the run staged issues, pull requests or MCP results. So
    `$EMU_CONTEXT` is always set.
  - The text is `guide.Text`, compiled into the binary. It covers:
    - what the sandbox cannot do and why: no `gh`, token, remote or credentials; the proxy's allowlist; the owner's
      own machine for a pinned binary, a certifying run or listening;
    - the rule that a step needing the host stops with a report: what is finished and where, the step and why, and
      the exact commands;
    - the handoff: `emu review`, `emu import`, a host `git push`;
    - the outbox: draft names, front matter, the five ops.
  - Unlike the other files in that directory, it is emu's text, so it is not marked as untrusted input.
  - The agent is pointed at it two ways. First, a one-sentence prompt naming the file (`guide.Prompt`, added by
    `driver.ToolArgs` on both routes): `claude` and `omp` get `--append-system-prompt`, and `codex` gets
    `-c developer_instructions=...`. Second, on the container route the image entrypoint keeps one marked block
    (`<!-- emu:begin -->` to `<!-- emu:end -->`) in `~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`,
    `~/.gemini/GEMINI.md` and `~/.omp/agent/AGENTS.md`. It replaces the block at each start and leaves the rest of
    each file alone.
- **Reason:** without it, an agent in a session cannot learn why it has no `gh` or remote, or how its work and drafts
  reach the tracker. The owner had to explain it each time; one agent stopped without a usable handoff. One compiled
  text cannot drift from the commands, and it is the same on both routes.
- **Rejected:**
  - Seeding the tools' own context files only: it collides with a repo's or the owner's own `AGENTS.md`, and the VM
    route would need its own writer.
  - A session-side `emu-help` command: the agent finds it only if it already knows to run it, and the image can lag
    the binary.
  - A flag for `gemini`: `@google/gemini-cli` 0.71.1 has none that appends to its prompt. `GEMINI_SYSTEM_MD` replaces
    the whole system prompt, and `-i` would send a first message the owner did not type.
- **Consequence:**
  - The sentence in a claude or omp session's system prompt, and the HOME block, cost a few tokens in every session.
  - `gemini` finds the guide only through the HOME block, so on the macOS VM route nothing points it there. The file
    is still there, and `$EMU_CONTEXT` is set.
  - The guide enforces nothing. An agent can ignore it; the security gates stay where they are.
- **Amended (#462):** the text is `guide.Linux` or `guide.MacOS`, chosen by the session's route. The macOS one points at
  the golden's `/etc/emu/manifest` for its tools, since `vm_tools` decides them, and at the VM's own CPUs and memory.

### At a terminal, the end of a session offers the import and then the outbox (#258, extends D-045) {#D-122}

- **Decision (owner):** at a terminal, when a session ends, `emu run` offers to import the work, then to file the
  outbox drafts.
  - **When it asks.** The session started, stdin and stdout are terminals, and `--no-input` is off.
  - **Import.** If the workspace holds work the host lacks, it asks `Import it now? [y/N]`. It does not ask when the
    workspace is clean or cannot be measured. A yes releases the workspace lock and runs the ordinary
    `emu import REPO`. The default is no.
  - **Outbox.** Then, if the session's outbox holds drafts `emu outbox --file` would offer, it asks
    `File N outbox draft(s) now? [y/N]`. A yes runs `emu outbox --file REPO`, which still shows every draft in full
    and asks about each. When the repo has no `issues_repo`, the offer is a note instead of a question.
  - A refused import or filing prints its `error:` and `try:` lines, and the exit status stays the tool's.
  - Neither question passes `--accept-risky`, `--yes` or `--accept-secret`.
- **Decision (owner, #279):** a third question sits between the two. After an import that wrote refs, it asks
  `Review BRANCH now? [y/N]` once per imported branch, default no.
  - A yes runs the ordinary `emu review --branch BRANCH`, which runs nothing from the repo. A failed review is printed,
    and the next branch is still offered.
  - It asks under the same conditions as the import question: terminal on stdin and stdout, no `--no-input`, no
    schedule.
  - The import summary prints one runnable `Review:` line per imported branch above the merge lines, with no
    `<branch>` placeholder. The session guide lists `emu import` before `emu review`.
- **Reason:** `==> session ended. Bring work back with: emu import ...` made the owner copy a command they have to run
  anyway. Both steps keep their gates; the questions only save typing.
- **Rejected:**
  - A policy key that turns the questions on: the owner wanted the flow by default.
  - Offering the override when an import is blocked: it would put a security override one keystroke from every session
    end, against D-045 and the rule that overrides need a deliberate step.
  - One combined question: the two steps have different checks, and either may be wanted alone.
- **Consequence:**
  - A session run at a terminal with a one-shot tool argument (`emu run claude -- -p ...`) is asked too. A bare Enter
    declines.
  - The outbox is read once more at session end: by a helper container on the container route, from `home.tar` on the
    macOS VM route.
  - Under a schedule, `--no-input` or piped streams, nothing is asked.
- **Amended (#452):** one question, `Review and land now?`, replaces the import and review questions (D-640).

### Host agents delegate work to emu tasks: the task model and its trust rules (#259, #260) {#D-123}

- **Decision (owner):** emu's primary use is a coding agent on the host (Claude Code, Codex, omp) that starts emu
  tasks for the owner.
  - **A task** is a session bound to one repo, with its own name, workspace and HOME, a branch and a state. Six verbs
    drive it: start, status, result, send, cancel, land.
  - **Trust rules:**
    - The session and every byte it writes are untrusted.
    - The host agent is honest but acts on any session-written text it reads. So nothing a session writes selects a
      repo, a network profile, a flag, a command, a tool or a model.
    - A caller picks only from what the owner wrote in host policy, and never widens it.
    - A task starts on `--net llm`.
    - Landing needs an owner confirmation that emu controls, showing the diff stat and every flag list.
    - Pushing stays the owner's.
  - Design: docs/design/host-tasks.md (sections 3 to 5).
- **Reason:**
  - Without tasks the owner has four manual steps after a session: review, merge, host gate, push.
  - A session cannot ask a question, and `emu run` holds no channel into the tool.
  - One session per repo keeps two delegated tasks from overlapping.
  - A host agent is not sandboxed, and it passes the terminal check from a pseudo-terminal (#259).
  - The review found each of these open to attack: an automatic landing rule, reliance on the host tool's approval
    dialog, an open `start` verb, and a shared dependency volume.
- **Consequence:**
  - Goal 1, that the host agent can do little without going through emu, is not met until the result of the
    confinement spike (#261) ships. Until then a host agent with a shell can go around every gate, and the docs say
    so. Whether confinement is required or optional is open until #261.
  - Eight recorded decisions are reopened, each with its own entry: D-030 (D-125), D-081 (D-126), D-044 (D-127),
    D-045 (D-128), D-054 (D-129), D-056 (D-130), D-065 (D-131), D-115 (D-132). D-066 and D-109 stand unchanged.
- **Rejected:**
  - An automatic landing tier: deferred to #274 with the review's objections.
  - The host tool's approval dialog as the human gate: it shows arguments the agent wrote, not a diff, and its
    "always ask" setting cannot be verified.
  - A `start` that accepts any repo: planted text could steer the agent to a private repo.
  - A dependency volume shared by tasks: deferred to #276.
  - "Hands in the sandbox" (D-124).

### Rejected: "hands in the sandbox", the host agent's tools running in the container (#259, #260) {#D-124}

- **Decision (owner):** every session keeps its own agent tool. emu does not offer a mode where no agent runs in the
  session and the host agent's file and shell tools run in the container instead, as Dagger's Container Use does.
- **Reason:**
  - It gives up each tool's native editing: the vendor's own read, edit and shell tools become generic calls into a
    container.
  - It gives up emu's per-vendor egress and model routing. The model calls leave from the host agent, outside the
    session's proxy and key forwarder (D-022), so the session's allowlist no longer describes what the agent reaches.
  - It puts every byte the repo's code prints into the context of the agent holding the owner's credentials. In the
    task model only a marked result crosses.
- **Consequence:** it would not help goal 1 either: the host agent keeps its host tools unless confined (#261). See
  docs/design/host-tasks.md section 10.1.

### D-030 reopened: an owner-confirmed `emu land` may merge one reviewed commit (#259, #270) {#D-125}

- **Decision:** D-030 stands for `emu import` and for task workspaces. Import checks out and merges nothing, and a task
  workspace creates no directory, worktree or file in the host repo (#263). What changes: a separate command,
  `emu land` (#270), brings one reviewed commit into the checked-out branch after an owner confirmation emu controls.
  It either merges the pinned commit with hooks off, or applies its diff as staged changes.
- **Reason:** D-030's reason still holds and still decides how the commit is handled: every imported commit is
  untrusted. It never meant that nothing is merged; the owner merged by hand after review. With a host agent that step
  is either impossible (an agent under the lock-down profile has no shell) or ungated (an unconfined agent can merge
  any ref). A merge inside emu can pin the commit, turn hooks off, check the host tree, and show every flag list in a
  confirmation the agent cannot answer.
- **Consequence:** a landing writes the host tree, where the next agent to open the repo reads agent instruction files.
  So the confirmation shows the "accepted by host policy" list (D-129). Until confinement ships, an unconfined host
  agent can still run `git merge` itself (D-123). #270 records the mechanics.
- **Rejected:** a host checkout per task with `git worktree add`: it runs `post-checkout` and LFS smudge on the host,
  and puts agent-written files where editors index them.

### D-081 reopened: `emu land` is the merge command D-081 left out (#259, #270) {#D-126}

- **Decision:** the `emu merge` that D-081 rejected as out of scope is added as `emu land` (#270). D-081's pin stands
  and becomes a check: `emu land` refuses unless the tip is the commit the confirmation showed.
- **Reason:** "out of scope" assumed a person runs the printed `git merge` line. With the host agent as the main user,
  that line ends the delegated flow in a command the owner has to copy, or that a locked-down agent cannot run. The
  rest of D-081's reason holds: a ref moves on every import, so a merge by name can merge a commit nobody reviewed.
  That is why the landing pins the commit.
- **Consequence:** the review and the import report keep printing the pinned `git merge` line for an owner at a
  terminal. Refusing an import when a reviewed ref would move stays rejected.

### D-044 for tasks: a full machine refuses, and a task starts on `--net llm` (#259, #264) {#D-127}

- **Decision (owner):** D-044's rejection of a queue stands for tasks.
  - `emu task start` refuses at once when the machine cap is full. The cap counts tasks, schedule ticks and macOS VM
    slots.
  - A task starts on `--net llm` with the repo's policy tool and caps, and takes no flags. A repo policy key lets the
    owner give that repo's tasks the `dev` profile. A caller can never widen it.
  - The #211 rule applies (D-100). Disk keeps the global floor.
- **Reason:** D-044's reasons hold. A queue would run stale work late and hold a process for hours, and a run nobody
  watches gets the narrowest egress. A refusal at start tells the host agent at once, so it can retry or tell the
  owner. A wait would break the start's promise to return at once.
- **Consequence:** the floor check ends every session when global free space drops, so one runaway task ends the
  others. The docs say so.
- **Rejected:**
  - A bounded wait at start: stale work, and a start that blocks.
  - A per-task disk limit: the owner chose to keep the global floor and document it.
- **Amended (#40):** a caller may now queue a start on a full cap with `emu task start --wait` (`task_start` with `wait`
  `"true"`): the start still returns at once, with the task `queued`, and its detached runner takes a slot when one
  frees. Without `--wait` a full cap still refuses. A send is never queued (D-192).
- **Amended (#111):** a task of a repo with `docker = true` gets the engine on `llm` too (D-470), with no image source
  there: the image route is the engine's mirror on `dev` only, so a pull on `llm` fails unless the repo's `allow_llm`
  names the registry's hosts (D-471). A repo whose tasks pull images sets `task_net = "dev"`.
- **Amended (#434):** the cap counts only tasks and schedule ticks (D-600).
- **Amended (#440):** a start reserves disk space for each live session (D-602). There is still no per-task limit.

### D-045 stands: no `emu push`, and pushing stays the owner's (#259) {#D-128}

- **Decision:** D-045 is unchanged. emu lands at most into the checked-out branch (D-125); the owner runs `git push`.
- **Reason:** D-045's reasons hold: host credentials stay out of emu's tooling, and the repo's pre-push gate runs on
  the host on the landed commit. Delegation adds one more: a host agent that could push through emu could publish an
  injected commit with no step after it.
- **Consequence:** the delegated flow ends at "landed". The branch state of #267 shows "pushed" from the upstream. A
  pull-request landing is deferred (#275).
- **Amended (#43, owner):** the delegated flow may end at "published": the confirmed commit on `emu/<task>/<sha12>`
  of the owner's remote (D-045's amendment). A host agent still cannot push: `task_land_request` returns the owner
  step, and the push happens only behind emu-confirm. Rule R7 of docs/design/host-tasks.md section 3 reads: "Pushing
  is the owner's `git push`, or `emu land --push` behind the owner's confirmation." The pull-request landing (#275 in
  section 14) is reduced to opening the pull request (`emu land --pr`). (D-194.)

### D-054 stands; the landing confirmation shows every accepted path (#259, #270, #281) {#D-129}

- **Decision:** per-path acceptance is unchanged. Two places now show the accepted paths:
  - the owner's landing confirmation (#270) lists, by path, what the repo's `accept_risky_paths` let through;
  - the in-session pre-check lists the repo's `accept_risky_paths` (#281, owner decision).
- **Reason:** D-054's reason holds: an all-or-nothing `--accept-risky` would be used constantly. Its safety rested on a
  person reading the import report and reviewing the accepted paths with `emu review`. With delegated tasks, the host
  agent reads the report and the owner may not. An accepted `AGENTS.md` or skill directory instructs the next agent
  that opens the repo, which is now that host agent. The confirmation is where the owner sees it.
- **Consequence:** a branch whose only change is a policy-accepted `AGENTS.md` still shows it at landing (#270).

### D-056 stands: a verify result is a flag, never an approval (#259, #254, #270) {#D-130}

- **Decision:** D-056 stands. Verify runs untrusted code only inside a session's own boundary, the import-time run is
  the only one that counts, and its result flags without blocking. Added:
  - In-session checks are feedback to the agent and never lower a flag. These are #254's checks, the commit hooks of
    #251 and the pre-check of #281.
  - The landing confirmation shows the verify state, with "not run" as its own state (#267, #270).
  - Results are keyed by tree as well as commit, so a result survives `apply` and re-signing (#270).
- **Reason:** D-056's reason holds: a branch can change the scripts the command calls, so a pass is only as good as
  those files. Delegation adds a reader that may take a pass as approval: the host agent. So the owner sees the result
  beside the other flag lists at landing.
- **Consequence:** the verify record (`$EMU_STATE/verify/<slug>.json`) gains a tree key; #270 makes the change.
- **Amended (#111):** verify with a Docker engine is opted in by `verify_docker` (Linux VM route only). Its run key
  gains the key and the engine's sources (the Linux image's asset digest), and its result names the images the engine
  pulled; a run whose engine does not start is not run, and a pass is still a flag's absence (D-473).
- **Amended (#469):** a flagged result may be sent back to the agent that wrote the branch (D-624). The flag stays until
  a later import's own run passes.

### D-065 covers task workspaces: unimported work is never removed without `--force` (#259, #263) {#D-131}

- **Decision:** a task workspace is removed when its work is landed or it is clean. One holding unimported work is
  never removed without `--force`, as D-065 requires of `gc`. The reviewed record of an unlanded branch survives the
  removal of other workspaces.
- **Reason:** D-065's reason holds: removing unimported work destroys the only copy. Tasks add workspaces per repo and
  clean them up with no person involved, so the automatic path must be the one that cannot lose work.
- **Consequence:** `--force` stays the owner's flag. No task verb and no control-surface tool passes it, and
  `allowed_actions` never lists it (D-109).

### D-115 stands for host worktrees; a task workspace is not a worktree (#259, #263) {#D-132}

- **Decision:** D-115 is unchanged for a linked worktree the owner creates. A task workspace is different: a second
  workspace of the same repo, keyed by repo and task name, with no directory in the host repo and a new HOME per task.
  It takes the repo's `[repo]` table because it belongs to that repo, not through D-115's worktree match.
- **Reason:** D-115 rejected "a per-session `--branch` workspace beside the repo's one workspace (a second workspace
  model when git already has one)". For tasks that reason no longer holds:
  - git's model needs a host checkout of agent-written code, against D-030 (D-125);
  - a worktree's HOME is keyed by its path, so a reused task name would reuse a HOME an earlier task could have
    planted files in.

  For a worktree the owner makes, D-115's reason holds: it is the owner's own checkout of the same repository.
- **Consequence:** a repo can have more than one workspace in two ways: a host worktree (D-115) and a task (#263).

### Commit hooks in the session: `commit_hook` (pre-commit) and `commit_msg_hook` (commit-msg), advice only (#251) {#D-133}

- **Decision (owner):** two repo-only policy keys run the owner's commit checks inside the session. Each is one
  command line, checked as `verify` is (D-056).
  - `commit_hook` runs from git's `pre-commit` hook. `commit_msg_hook` runs from `commit-msg`, with the message file as
    `$1`.
  - Both run with `bash -c` in the session's image and workspace, on the container and the macOS VM routes.
  - The hook is emu's fixed script (`wsscript.CommitHookScript`). It picks the key by the name git runs it under. It
    runs emu's own steps for that hook first (none yet; the import pre-check of #281 goes there), then the owner's
    command. On a failure it says which key failed and that it is advice.
  - emu puts the scripts and each key's command outside the workspace and HOME, where the session cannot write them:
    a read-only bind mount at `/emu-hooks` in a container, root-owned `/private/var/emu-hooks` in the guest.
  - emu selects them with `core.hooksPath` in `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`
    (`driver.GitConfigEnv`, after a dev session's registry settings of D-118), never in the clone's `.git/config`.
  - Both keys are refused in the global section. There is no `pre-push` key, and no record of a passing run.
- **Reason:**
  - A clone has no hooks, and the host's cannot be reused: their shims `exec` absolute host paths, and the scripts
    need the session image. So agents commit what the host's pre-commit would reject.
  - The environment outranks every config file and the directory is not the agent's. So neither an edit to
    `.git/config` nor to the repo changes the hook.
  - commit-msg is included because with #270's merge mode a session's messages enter history as written, and git runs
    no hook on commits that arrive by merge.
  - pre-push would never fire, since a session never pushes. Its counterpart is the in-session verify (#249).
  - A record of a pass would be written where the agent could forge it.
- **Consequence:**
  - Advisory only: `git commit --no-verify` skips both, and the agent can unset the variables. Import's checks,
    `verify` and the owner's review stay the gate.
  - While a key is set, the repo's own `.git/hooks` do not run in the session.
  - A repo whose policy `env` sets a `GIT_CONFIG_*` variable replaces emu's, as it replaces the registry settings.
  - On the macOS VM route the guest's `/bin/bash` (3.2) runs the script.
- **Rejected:**
  - pre-commit only: it leaves merged messages unchecked.
  - A pre-push key: it never fires.
  - Writing `core.hooksPath` into the clone's `.git/config`: the agent can edit it.
  - Copying the host's `.git/hooks`: their shims point at host paths.
  - A global key: a hook belongs to one repo's toolchain, as `verify` does.

### A task workspace has a slug of its own, drawn new for each task, and imports under it (#259, #263) {#D-134}

- **Decision (implementer):** a task workspace's slug is `<repo slug>.<task name>-<6 hex>`. The suffix is drawn at
  random for each new task and checked unused: no record, no task and no ref under `refs/agent/<slug>/`.
  - Everything keyed by a slug keys the task by it: its volumes or macOS VM store clone, its workspace lock, its
    records, `emu ls`, `rm` and `gc`, and its import refs `refs/agent/<task slug>/<branch>`.
  - The name is a short lowercase slug (`repo.TaskName`) and the idempotency key: the same name always means the same
    task. `$EMU_STATE/tasks/<repo slug>/<name>.json` maps it to the workspace. Removing the task deletes that record,
    which frees the name.
  - **Amended (#78):** a start of a name whose task never started its session (D-231) starts that task again, on the
    same workspace; any other existing task is still returned as it stands.
  - Every `emu import` holds a lock on the repo's common git directory while it writes there.
  - `emu quarantine` marks the repo and each task workspace under a per-repo tasks lock, which opening a task also
    takes.
  - Task cleanup removes a workspace only when the host holds its work. It keeps the reviewed-commit record while a
    commit it names is not landed.
  - See docs/design/host-tasks.md section 4.3.
- **Reason:**
  - A slug made from the repo and name alone would give a name reused after removal the same HOME volume name and ref
    namespace. A HOME left behind by a failed removal would become the new task's, and the new task's import would
    move refs an earlier review pinned (D-081). A fresh suffix makes both impossible.
  - Keeping the slug's shape lets every existing slug-keyed path (locks, records, quarantine, gc's checks of
    unimported work) cover tasks without a second model.
  - Each workspace's own lock lets two tasks import at once into one git directory. Each import fetches into a
    quarantine object directory, moves the objects in and writes refs. The git-directory lock makes them take turns,
    and covers a repo's linked worktrees too.
- **Consequence:**
  - A task's refs and verify record survive its removal, like a repo's after `emu rm`.
    `emu rm --force <task slug>` discards one task workspace.
  - A second import into the same git directory waits rather than refuses, so two tasks ending together both import.
- **Rejected:**
  - `refs/agent/<repo slug>/task/<name>/*`: a git directory/file conflict with an agent branch named `task`, and one
    namespace for a reused name.
  - A fixed slug from the repo and name (above).
  - A second store for task workspaces beside the workspace records: every slug-keyed check would need a second path.

### A task's start prompt gets the gitleaks scan that `send` text gets (#259, #264, #271) {#D-135}

- **Decision (implementer, from #260's review):** `emu task start` scans its prompt with the gitleaks text scan that
  emu outbox runs on drafts.
  - The scan is `importer.ScanText`: emu's own rule set, `gitleaks:allow` ignored, values redacted.
  - A finding, or a scan that fails, refuses the start. The message names the rule and line, never the value.
  - Without gitleaks, it prints that the scan was skipped and starts, as emu outbox does.
  - Nothing is opened or started before the scan passes.
  - #271 applies the same scan to `send` text.
- **Reason:** rule R10 of docs/design/host-tasks.md: an untrusted session reads the prompt exactly as it reads `send`
  text. A host agent that builds a brief from what it read (a log, an env file, an earlier result) can paste a
  credential into it. Once in the session, the credential can leave through the session's egress or land in a commit.
  One rule for all incoming text is simpler to state and to check than two. A scan costs one gitleaks run, well inside
  the start's two seconds.
- **Consequence:** the scan stops credential-shaped strings only. Source code or other host data in a prompt is not
  stopped (R10, section 12). There is no override: the prompt is the caller's, and no task verb carries an override
  (R8).
- **Rejected:**
  - No scan for the prompt: the two ways text reaches a session would follow different rules.
  - Refusing when gitleaks is not installed: emu outbox and the import report a skipped scan instead.

### The machine cap is a set of locked slot files, `machine_cap` defaults to 2, and a VM counts once (#259, #264) {#D-136}

- **Decision (implementer):** D-127's machine cap is a set of slot files under `$EMU_STATE/machine/slots/`. The work a
  slot counts holds it with an exclusive `flock`.
  - A task start or a schedule tick takes a slot without waiting. The holder writes its workspace slug first, then
    what it is.
  - The count is the slots held, plus the macOS VM slots in use (`$EMU_STATE/vm/slots/`) whose session's slug no held
    slot already names. So a task or tick on the VM route counts once.
  - The limit is the global-only policy key `machine_cap`, 1 to 16, default 2.
  - `emu task start` takes the slot and hands its open file to the runner as file descriptor 3. The runner locks it
    again, which succeeds only for that open file or a free slot, and holds it until it exits.
  - A tick takes a slot after its quarantine, quiet and load checks. It holds it through emu run and emu import, and
    skips when the cap is full.
  - The cap does not refuse an interactive `emu run`, but its VM slot counts against the cap.
- **Reason:**
  - The kernel drops a lock when the last process holding its file exits. So a runner or tick that crashes never
    leaks a slot, and no count file or daemon needs repair. The VM slots (D-003, docs/design/vm-driver.md 4.5) work
    the same way.
  - Handing the open file down closes the gap between start's check and the runner's start.
  - The default of 2 suits a workstation that also runs CI runners (#264). The right number depends on the machine,
    so the owner sets it once for the machine, which makes it global.
- **Consequence:**
  - Two starts racing for the last slot may both be refused, since each sees the other's slot for a moment. Neither
    passes a full cap.
  - A VM that an interactive session boots after a task started can put the count over the cap until it ends. The
    next start or tick is refused.
  - Lowering `machine_cap` stops nothing that is running.
- **Rejected:**
  - Counting running session containers by label: a Docker call per start, blind to a tick between its run and its
    import, and not atomic.
  - A count file: it needs repair after a crash.
  - Refusing an interactive `emu run` on a full cap: the cap guards unattended work, not a person at a terminal.
  - A fixed constant.
- **Amended (#434):** the count is the held slots alone. A VM slot no longer counts, so an interactive session's VM
  neither refuses a task nor skips a tick (D-600). The default stays 2.

### A task runs in a detached emu runner, and its caller chooses only the name, base and prompt (#259, #264) {#D-137}

- **Decision (implementer):** `emu task start NAME --prompt TEXT [--base BRANCH] [repo]` starts a detached runner that
  runs the session and then the import.
  - **Start.** It checks the task's options and the prompt (D-135). If a task of that name exists, it returns it as it
    stands. Otherwise it takes a slot of the cap (D-136) and opens the task's workspace (`workspace.OpenTask`, D-134).
  - **Runner.** It then starts `emu --no-input task runner --slot-fd 3 NAME REPO PROMPT` detached, as emu run starts
    emu watch. Detached means `sys.Detached`: its own session, stdin on `/dev/null`, output to
    `~/Library/Logs/emu-task-<task workspace>.log`.
  - **Run, then import.** The runner runs the session in-process with `emu.RunTask`, which takes the task's slug as
    the workspace and its base as `--branch`. Then it runs `emu.ImportTask`, the way a tick runs emu run and then emu
    import. Outcomes:
    - a clean session and import leave the task `imported`;
    - a refused import leaves it `refused`, paused until the owner's new `emu import --task NAME` succeeds;
    - a session that fails leaves it `ended`.
  - **Options** (`emu.TaskOptions`) are only these:
    - the repo's policy tool (claude, codex, gemini or omp; `shell` is refused), in its one-shot mode on the prompt
      (`-p`, or `codex exec`), never `--yolo`;
    - the profile of the repo-only key `task_net` (default `llm`; the `net` key does not apply);
    - the repo's caps and a tick's `--idle-timeout` default.

    A prompt starting with `-` is refused.
  - **State** lives in the task's record (`status`: state, detail, the runner's pid and start time), written under the
    repo's tasks lock. A running record whose runner is gone reads as ended.
  - **Cancel.** `emu task cancel` marks the task cancelled, sends the runner SIGTERM and waits up to 90 seconds. If the
    runner stopped before its session began, cancel settles the task itself.
- **Reason:**
  - In-process, nothing a caller passes beyond the name, base and prompt reaches the session (rules R2 and R3). And
    emu run needs no flag naming a task workspace, which any caller could pair with `--net dev` or `--yolo`.
  - Detached like the watcher, the run outlives the caller's tool call, terminal and process group.
  - Run then import is the tick's sequence. So the import is the same one, with no override (R8), and a refusal
    pauses as a tick's does (D-044).
  - The cancel mark is written before the signal, so a session that ends cleanly at that moment still imports
    nothing.
  - `--yolo` stays off because policy cannot set it (D-039) and a task has no typed flags.
  - `emu import --task` gives a refused or cancelled task a command to bring its work back.
- **Consequence:**
  - A tool that stops for permission prompts does less in a task, unless its own settings allow more (`home_seed` can
    copy them in).
  - The prompt is visible in the process list, as every argument is.
  - A runner killed with SIGKILL leaves its session to the watcher's deadline and floor, and the task reads as ended.
  - The hidden runner can be run by hand, but only on an existing task of the repo, with the same options, holding a
    slot of its own.
- **Rejected:**
  - Starting `emu run` as a child, as a tick does: it would need a way to name the task workspace on emu run's command
    line.
  - A daemon or a queue (D-044, D-127).
  - Keeping the prompt under `$EMU_STATE`: records hold no prompts (docs/design/host-tasks.md section 7).
- **Superseded in part:** a task runs in the tool's no-prompt mode unless the repo's `task_yolo` is false (D-139).
- **Amended (#40):** a start may queue on a full cap (D-192). There is still no daemon: the queue is the task records
  and each queued task's own detached runner, which waits for a slot instead of being handed one.
- **Amended (#263):** the runner's log is bounded as a schedule's is (#196). The session's standard output and error
  are copied to it sanitized, prefixed `  | ` and capped at 4 MiB a session, with the same writer; the conversation
  id, cause and activity are still read from all of it. A log above 64 MiB is moved to `<log>.1` before a new runner
  is started on it.
- **Amended (#272):** what emu itself prints while the session runs and while it is imported goes through the same
  writer and cap, as a tick's `emu run` and `emu import` do; only the runner's own lines are outside it. The runner,
  a process of its own, replaces `os.Stdout` and `os.Stderr` with a pipe for those two steps, so no backend and no
  importer has to be handed a writer. A report pushed out of the log by the cap is still in `emu task result`.

### Task actions are recorded; `send` text as its length and SHA-256 only (#259, #266) {#D-138}

- **Decision (owner):** the session record (D-104) gains task actions.
  - Actions: `start` and `cancel` now, `send` and `land` when their verbs exist.
  - Each has time, repo, task, task workspace and the calling surface: `terminal`, or `control` for the host agent's
    control surface. The zero value is the terminal.
  - A `land` adds the commit, the mode (`merge` or `apply`) and how the owner confirmed. A `start` adds the tool.
  - A `send` records the text's byte length and SHA-256, never the text.
  - `emu log REPO` reads the repo's own workspace and its task workspaces (`<repo slug>.<name>-<hex>`) in one order,
    and names the task on every line of a task workspace.
- **Reason:** the record holds no prompts, as D-104 and docs/design/host-tasks.md section 7 say. Yet it must let the
  owner reconstruct what an injected host agent did. The hash proves what was sent.
- **Consequence:**
  - A short or guessable text can be recovered from its hash by guessing. The owner accepts that.
  - The record API (`workspace.NoteTaskStart`, `NoteTaskCancel`, `NoteTaskSend`, `NoteTaskLand`) is the only writer.
    So the later verbs (#270, #271) and the control surface (#268) pass their values and cannot record more.
- **Rejected:**
  - Logging the text: a prompt in a record kept forever.
  - Recording nothing for send: no proof of what the agent sent.
  - A separate task log: `emu log` would need to merge two files.

### D-039 reopened for tasks: the repo-only `task_yolo`, default true, runs a task in no-prompt mode (#259, #264) {#D-139}

- **Decision (owner):** a new repo-only policy key, `task_yolo` (bool), decides whether a delegated task runs its tool
  in the no-prompt mode that `--yolo` maps to (`tool.YoloFlag`). It is the task counterpart of a schedule's RUN_ARGS
  `--yolo`.
  - It defaults to true. The owner sets `task_yolo = false` per repo to opt out.
  - It is refused in the global section, as `task_net` is.
  - No caller can set or widen it: `emu task start` takes no flag, and `emu.TaskOptions` reads it from the repo's
    table only.
  - `emu policy show` prints it with its source. The task's start record (D-138) carries `yolo` as a session's start
    line does, and `emu log` shows `--yolo` on that start.
  - D-039 stands for `emu run` and schedules.
- **Reason:** D-039 records the owner's choice without a reason; a typed flag means a person decides it for each run.
  A task has no person and no flags, and its tool runs once without a terminal. With prompts on, it stops at the first
  action that needs approval and does little until its deadline. The sandbox is the permission boundary, as it is for
  a schedule the owner gave `--yolo`. The task already runs on `--net llm` unless the owner widened it. Defaulting to
  true makes a task useful as configured, and the owner keeps a per-repo opt-out.
- **Consequence:**
  - A task's agent runs commands and edits without asking, inside the session.
  - A repo whose policy sets `allow_public_tracker` still gets no staged tracker text from a task, since a task stages
    none. **Superseded in part (D-522):** a task stages the issues its start names.
  - This key replaces D-137's "never `--yolo`".
- **Rejected:**
  - A caller flag: rule R3 says the caller narrows and only the owner widens.
  - Default false: tasks would stall on their first permission prompt.
  - A global key: whether an agent may act unasked is a per-repo choice, as `task_net` is.

### `emu task status` and `result` return emu's record, the branches' states and the agent's note, marked untrusted (#259, #265) {#D-140}

- **Decision (implementer):** `emu task status NAME [--json]` and `emu task result NAME [--json]` read the task's
  record and the branches imported from its workspace. The branch objects are the ones `emu review --json` prints
  (`importer.BranchStates`, `importer.TaskReport`).
  - **State** is one of `running`, `waiting`, `ended`, `imported` and `refused`. `waiting` is valid in a record and
    shown, but nothing sets it until #271.
  - A record with no state counts as running for a minute and as ended after that. A running record whose runner is
    gone reads as ended (D-137).
  - The runner also records the tool's exit status (`status.exit`; absent until a session ran). The owner's
    `emu import --task` keeps it.
  - `result` adds the outbox's draft count and the handoff note (D-141).
  - **`allowed_actions`** come from the recorded state alone: `cancel` while the task runs or waits,
    `emu import --task NAME REPO` once it ended or was refused, none when imported, and each branch's own.
  - **Session text** is everything the session wrote: `detail` (which can quote an import refusal), branch names,
    commit subjects, the note. It is sanitized. The document carries `"untrusted": true`, and so does each object
    holding session text. In text mode that text is fenced when stdout is not a terminal.
- **Reason:** rules R4 and R5 of docs/design/host-tasks.md: a host agent reads these documents, and nothing the
  session wrote may decide what emu offers it or run. Reusing the review objects gives the host agent the flag lists
  and verify state in a shape it already parses, and the owner the same words in both places.
- **Consequence:**
  - A reader that fails (Docker down, a repo that moved) becomes a `notes` entry and a `null` field, never a failed
    command. So the state and exit status are always returned.
  - `result` runs gitleaks over the branches as `emu review` does, so it takes as long as a review.
- **Rejected:**
  - A state field derived from the log or the note.
  - A separate flag-list type for results.
  - Failing `result` when the outbox cannot be read.
- **Amended (#40):** a sixth state, `queued`, for a start that waits for a slot of the machine cap (D-192). `cancel`
  is offered while it is queued.
- **Amended (#75):** `allowed_actions` list `send` for an `ended` task whose session ran, exited non-zero and can be
  resumed (D-280; with D-231's start or send, at most one of the two is listed), and the documents carry `cause` and
  `retry_at`, the provider error the session ended on (D-281).
- **Amended (#257):** `allowed_actions` list `send` exactly when a send would be accepted from the surface that reads
  them, so for an `imported` task and a cancelled one too (D-563).

### The handoff note is `~/emu-handoff.md`, read through a helper as the outbox is, at most 16 KiB (#259, #265) {#D-141}

- **Decision (implementer):** the agent leaves a closing note in one file, `~/emu-handoff.md`, and emu shows it.
  - **Where.** Directly in its HOME beside `emu-outbox/`: outside the workspace, never exported. `internal/guide` tells
    the agent to write it last, what to say, and that it is only shown.
  - **Reading it, container route.** emu reads it as it reads the outbox: a helper container with no network and the
    HOME volume read-only. The helper prints the first 16 KiB plus one byte of the regular file, and nothing for a
    symlink or a missing file.
  - **Reading it, macOS VM route.** emu reads the entry of the store's `home.tar` as tar data. The last entry of the
    name decides, and a link is no note.
  - **Cleaning it.** The host cuts at 16 KiB on a character boundary, replaces invalid UTF-8, and sanitizes it as other
    session text: controls dropped, invisible characters shown as `<U+XXXX>`. It says when it cut.
  - `~/emu-handoff.md` is reserved in HOME (`home_seed`, macOS VM siblings).
  - **Showing it.** `emu run` at a terminal prints it after the end-of-session lines and before the import offer. With
    stdout piped it prints nothing. `emu task result` carries it.
- **Reason:**
  - A closing message is gone when the session closes. The guide already tells the agent to say what it finished and
    which step needs the host.
  - One fixed path outside the workspace keeps the note out of commits and out of the import report.
  - Reading it the way the outbox is read gives it the same hardening on each route (no network, read-only, no
    symlink, bounded), with no second mechanism.
  - The one extra byte lets the host see a note was cut, without the helper speaking a protocol.
- **Consequence:**
  - The note is the session's text and is only displayed (R1, R4, R5). No field of it reaches an action or a command.
  - A note from an earlier session of the same workspace stays until the agent writes a new one. A task starts with an
    empty HOME, so only a task resumed by `send` (#271) or an `emu run` workspace can show an old one.
  - A session that ended without its VM export has its note in the clone. The read is refused with `try: emu import`,
    as the outbox's is.
- **Rejected:**
  - Capturing the tool's final message from its output: formats differ per tool, and an interactive session has none.
  - A note inside the workspace: it would be committed and imported.
  - emu deleting the note at each session start: a write into the HOME on each route, for a case #271 can handle.

### `emu review --task` and task-addressed actions list review and import for a task's branches (#259, #265, #267) {#D-142}

- **Decision (implementer):** `emu review --task NAME [--branch B] [repo]` reviews the branches imported from the
  repo's task NAME (`refs/agent/<task workspace>/*`), the same branches `emu import --task` imports.
  - It shows the same reports and the task workspace's reviewed-tip record and verify results. Every command it
    lists carries `--task NAME`.
  - The branch states (`importer.BranchStates`, `BranchStateOf`, `emu ls --json`) list `review` for a task's branch
    (`emu review --task NAME --branch B REPO`), and `import` when it has no imported ref (`emu import --task NAME
    REPO`).
  - In `emu ls --json`, a task workspace's workspace-level actions carry `--task NAME`. A workspace that belongs to
    neither the repo nor a task lists none.
  - A task's branch lists `verify` (`emu verify --task NAME --branch B REPO`) under the repo's rule (#286).
- **Reason:** with the flag, a task's branches get the same next step as the repo's own. The host agent needs this to
  review what `emu task result` returns. The actions stay the same two steps and never an override (R5, R8).
- **Consequence:** the reviewed record and verify results are kept per task workspace, so reviewing a branch of one
  task does not mark another's. `emu verify --task NAME --branch B` (#286) verifies a task's branch by hand and
  stores the result under the task's workspace, where `emu task result` and `emu review --task` read it.
- **Rejected:** a separate `emu task review` verb (one more command for what `review` already does); addressing the
  task's refs by a ref name, which would let a name the session wrote choose what is reviewed.

### The import pre-check is a static helper bound to the emu binary, mounted read-only at session start (#281) {#D-143}

- **Decision (owner on the delivery; implementer on the rest):** `cmd/emu-precheck` runs the same checks emu
  import runs (`internal/importer`): `readBranch` against a given base; hook and agent config paths with the repo's
  `accept_risky_paths`, `block_paths` and context paths; every commit of the range; the gitleaks scan; hidden or bidi
  characters; large files.
  - **Build.** `just build` builds it static (`CGO_ENABLED=0`) once per session platform: `bin/emu-precheck-linux-arm64`,
    `-linux-amd64` and `-darwin-arm64`. Each carries the SHA-256 of `bin/emu` as `-ldflags -X main.emu=...`.
    `just install` copies them beside emu.
  - **Delivery.** At each session start emu picks the helper for the session's platform (the OS and architecture from
    `docker image inspect`; `darwin-arm64` in the macOS VM guest). It reads the hash from the helper's Go build
    information without running the helper, and delivers only a helper built for itself. With it goes `policy.json`
    (`importer.PrecheckPolicy`: the host repo's HEAD now and the three path lists).
  - Both are read-only and outside the workspace and HOME: a bind mount at `/emu-precheck` in a container, and
    root-owned `/private/var/emu-precheck` in the guest, installed the way the commit hooks are. `EMU_PRECHECK` names
    the helper.
  - **Use.** With no argument it reports every local branch (and a detached HEAD) against the host's HEAD at session
    start, in the same form as emu import's report, then gives the verdict. `--base REV` replaces that base.
    `--staged` checks the commit being made (the index written as an unreferenced commit on HEAD). `path PATH...`
    answers per path. Exit 1 means emu import would refuse.
  - **Commit hook.** emu's pre-commit hook (D-133) runs `--staged` before the owner's `commit_hook`. Status 1 refuses
    the commit; any other failure is reported and holds nothing up. The owner's command runs either way.
  - A missing or mismatched helper leaves the session without the pre-check, with a note naming `just install`.
- **Reason:** the image can lag the binary (D-121), so a helper baked into the image would check with older rules
  than the emu that imports. The assets digest that binds the key forwarder (D-085) does not cover
  `internal/importer`, so it would pass a stale helper; the hash of emu covers it. Build information can be read from
  a Linux helper on the macOS host, where the helper cannot run. The commit-time check gives the import's reason at
  the one moment when leaving the change out is cheap: the import reads every commit, so a later revert does not
  clear a block.
- **Consequence:** advice only (D-130). `git commit --no-verify` skips the hook, and the agent can unset
  `EMU_PRECHECK` or ignore the output; emu import stays the gate.
  - The base is the host's HEAD at session start. An owner who moves HEAD before importing can change the range. A
    workspace that lacks that commit (the host moved on since the seed) gets an error asking for `--base`.
  - Uncommitted changes are not read; the import checks them as the export's WIP commit.
  - The check runs at commit time only in a session whose repo sets `commit_hook`, since only then does emu install
    pre-commit. Otherwise the agent runs it on demand.
  - gitleaks runs where it is installed (the image has it; the guest may not). A scan that fails in the session is
    shown but does not count as a block, since it says nothing about the host's scan.
  - `--staged` drops a flag on a path that the branch, with the new commit, leaves as the host's HEAD has it. So an
    amend that takes a change back out passes.
  - `go build ./cmd/emu` alone leaves sessions without the pre-check.
- **Rejected:** the helper in the image (D-121); embedding the helpers in emu with `go:embed` (emu's build would
  depend on generated files, and the binary would grow by about 15 MB); a host process the session calls through a
  socket (a new channel out of the sandbox for an advisory check); the assets digest as the binding; installing
  pre-commit in every session (`core.hooksPath` would turn off the repo's own `.git/hooks` in all of them).

### The pre-check answers per path and lists the repo's `accept_risky_paths` (#281) {#D-144}

- **Decision (owner):** the pre-check says what emu import does with a change to any path, with the import's reasons
  ("accepted by host policy" and the matching entry). After each report it lists the repo's `accept_risky_paths`
  entries. The session's `policy.json` holds the host's HEAD, `accept_risky_paths`, `block_paths` and the context
  paths, and the agent can read it. Nothing else from `policy.toml` reaches the session through it.
- **Reason:** per-path answers already reveal whether any path the agent tries is accepted, so withholding the list
  only stops the agent from listing them all. The list helps the agent plan legitimate edits. Accepted paths are
  still shown in the import report and in the #270 confirmation. `block_paths` only add blocks, and the context
  paths are already copied into the session.
- **Consequence:** an injected agent learns which risky paths pass (an accepted `AGENTS.md`, for example) and can aim
  its change there. Such a change is still listed as accepted for the owner's review and the landing confirmation
  (D-054, D-129).
- **Rejected:** reporting an accepted path only as "will be shown for review" without listing the policy: it hides
  nothing a per-path answer does not reveal.

### `emu-verify`: the agent runs the policy verify command in the session, advisory only (#249, #254) {#D-145}

- **Decision (owner on the in-session script and on "advisory only"; implementer on the delivery):** when the repo's
  policy sets `verify`, emu run stages an executable `emu-verify` script (`wsscript.VerifySessionScript`) in the
  session's context directory.
  - **Where.** Beside it sit the command (`verify-command`) and, when set, the policy include paths (`verify-include`)
    and base (`verify-base`). The directory is read-only at `$EMU_CONTEXT`: a bind mount in a container, and the
    root-owned `/private/var/emu-context` in the macOS guest, which keeps a staged file's execute bit.
  - **Input.** The script takes no arguments and reads the command from the file beside it. Nothing in the
    environment, an argument or the repo names the command. It starts with `bash -p`, so `BASH_ENV` and exported
    functions do not run in it.
  - **Run.** It fetches `HEAD` of the repo it runs in into a new repository beside that repo: `.emu-verify-repo` in
    the work volume, not the 1 GiB `/tmp`, at the repo's depth so relative sibling paths resolve the same. It checks
    out under the branch's name, adds the base as `refs/remotes/origin/<base>` and copies the include paths from the
    working copy, as the import's `VerifyScript` does from the host.
  - It runs the command there with `bash -c`, an empty scratch HOME and `EMU_VERIFY=1`, inside the session and its
    caps, and removes both directories afterwards.
  - A symlink lock naming the holder's pid allows one run at a time; a dead holder's lock is taken over.
  - **Result.** Its exit status is the command's; 125 means it could not start the command, 2 a usage error. Before
    and after the command it says it is advisory, and that the session's network (the proxy, the registry proxy, the
    key forwarder) stays reachable here, while emu import runs verify with no network.
- **Reason:** the agent that caused a failure is the one that can fix it, and the import's verify runs after the
  session ends. The host cannot run a container for the session on request: the MCP gateway is a sidecar that exists
  only when the repo enables an MCP server, and it cannot start containers. A second container would also run outside
  the session's caps, at the agent's demand. emu stages the script rather than baking it into the image because the
  image can lag the binary (D-121), as with the pre-check (D-143). The context directory is already read-only on both
  routes and always staged. A clean clone of `HEAD` catches a file the agent forgot to commit; the empty HOME keeps
  the agent's caches and settings out.
- **Consequence:** advice only (D-130, D-133, D-143). The agent can ignore it, run its own command, or shadow tools
  on `PATH`. A pass here can depend on the network or on the session's copies of the include paths. emu import's
  run without network is the gate, and nothing here lowers a flag. The run competes with the agent for the session's
  CPU, memory and disk, and has no timeout beyond the session's. Its clone and HOME take room on the work volume while
  it runs. A repo without `verify` gets no script.
- **Rejected:** a host-run container on the agent's request through the gateway (above); the script in the image
  (D-121); reading the command from an environment variable or a repo file (the agent could choose its own check);
  the scratch under `/tmp` (a 1 GiB tmpfs) or in HOME (exported with the agent's files on the macOS route).
- **Amended (#41):** the run is no longer bounded by the session alone. emu-verify stops the command at the import
  run's limit (30 minutes, or the repo's `verify_timeout`), staged beside it as `verify-timeout`, and exits 124 (D-191).
- **Amended (#111):** the rejection of a container at the agent's demand stands for the host. With a repo's
  `docker = true` on the Linux VM route, the agent starts containers itself on the rootless engine in its own VM
  (D-470). They stay inside that VM, whose memory (`mem` plus `docker_mem`, D-474), deadline and egress are set from
  the host (D-476).
- **Amended (#468):** the command starts with the import run's registry settings, and with no web proxy unless the repo
  sets `verify_allow` (D-630). The session's network stays reachable to a process that sets the proxy again.
- **Amended (#442):** the command also starts without the session's git and GitHub settings (D-711).

### The task control surface is `emu host serve` behind one owner-only socket, with the thin MCP front `emu-taskctl` (#259, #261, #268) {#D-146}

- **Decision (owner on the shape; implementer on details):** a host agent reaches emu's task verbs as typed MCP
  tools, served by a process outside the host tool's sandbox.
  - **Server.** `emu host serve [repo]`, started by the owner or by `emu host run`, binds to the repo when it starts.
    It listens on `$EMU_STATE/host/<repo slug>.sock` (mode 600 in a mode 700 directory). There is one server per
    repo, held by a lock beside the socket; a socket left by a dead server is replaced.
  - **Front.** The host tool starts `emu-taskctl SOCKET`, a separate binary built from the standard library alone. It
    only copies bytes between its stdio and the socket.
  - **Tools.** `task_start`, `task_status`, `task_result`, `task_send`, `task_cancel`, `task_review` and
    `task_land_request`. Each argument is a string the tool names. An unknown argument, a non-string value or a
    missing required one refuses the call. A task name finds only the bound repo's tasks.
  - **Results** are JSON objects. One holding session text, and every refusal, carries `"untrusted": true`.
  - `task_review` with a branch returns the text `emu review --task --branch` prints, at most 256 KiB, and does not
    record the branch as reviewed.
  - **Amended (#394):** the result holds the branch's verify output once, in `branch.verify.output`:
    `branch.verify.base` has no `command` and no `output`, and `branch` has no `verify_tail`. `review.text` is the
    report, commits and diff without the state line and verify result that the terminal command prints. Clients cut
    long results, and a repeated output cost the lead part of the diff. `emu review --json` is unchanged.
  - **Amended (#402):** `review.text` takes its land line from the branch's status, as `emu review` does, so a flagged,
    landed or pushed branch has none. A lead could read the line as advice to land a flagged branch.
  - **Amended (#401, owner's decision):** `task_review` takes `path` and `part` with a branch. The text comes in parts of
    at most 16 KiB, cut at line ends, up to 8 MiB in all; `path` limits it to the diff of one literal pathspec. Only
    part 1 without `path` carries the branch's whole entry, so the verify output is sent once.
    - **Reason:** clients document limits of about 10,000 tokens or 50,000 characters for a tool result, so the 256 KiB
      this returned before was partly unread, and a lead has no shell to page it. The limits were not measured.
    - **Rejected:** `part` alone (a lead pages through generated files to reach the code) and `path` alone (one large
      file stays unreadable).
  - `task_land_request` checks that the branch is imported from the task and not landed, records the request with
    its tip, prints it on the server's output and returns `emu land --task NAME --branch B REPO` for the owner. It
    lands nothing.
  - **Record.** Every call, including refused ones and unknown tools, is a `call` line in the session record
    (`workspace.NoteControlCall`, surface `control`), beside the action lines the verbs write themselves.
- **Reason:** an MCP server that a confined tool starts is confined too, and cannot reach Docker or emu's state. One
  allowed socket reaches a process outside that can (design section 12.2). Allowing Docker into the sandbox would
  undo confinement. One shape serves both a confined and an unconfined tool. Binding at start, and typed, closed
  argument lists, keep session text from choosing a repo, a profile or a flag (rules R2, R3). A front that decides
  nothing has nothing to attack. As its own stdlib-only binary it carries none of emu's code into the sandbox and
  cannot be confused with the MCP gateway `emu-mcpgw` (#110). A call line for every call, separate from the action
  lines, keeps the record complete for reads and refusals without changing what #266's action lines mean (R9).
- **Consequence:** anything that can open the socket is a caller, so the server's checks are the boundary. The
  socket's directory must stay outside every path a sandbox profile lets the agent write (#269).
  - A started task gets two record lines: the call and `start via control`.
  - The reviewed-tip record stays a person's step at a terminal, so a branch the host agent reviewed is still
    `imported`.
  - MCP is spoken by hand (newline-delimited JSON-RPC: `initialize`, `tools/list`, `tools/call`, `ping`), with no new
    dependency. A message over 1 MiB ends the connection.
- **Rejected:** an MCP server inside the host tool's process tree doing the work itself (confined, it cannot reach
  Docker; unconfined, it is not a boundary); the front as a mode of the emu binary (it would carry all of emu's code
  and state handling into the sandbox); a socket per task or a repo argument per call (the binding would move to text
  the agent passes); recording reads only as action lines (one call would read as two actions, or a refused call not
  at all); landing from the surface after the host tool's approval dialog (rule R6, design section 2.3).

### Confinement of the host agent is required (#259, #261, #268, #269) {#D-147}

- **Decision (owner):** confinement is required for the epic's later tasks; it is not optional hardening.
  - The control surface has the socket shape (D-146).
  - `emu host setup` (#269) always launches each supported tool (claude, codex, omp) under Anthropic's
    sandbox-runtime (`srt`), with a profile like those proven in `spike/261-confinement/`.
  - `emu host check` fails on a tool running unconfined.
  - The documents state that goal 1 of design section 1.1 is not met wherever a tool runs without the profile.
- **Reason:** without confinement, an injected host agent with a shell, edit or write tool walks around every gate
  (design section 1.2). The epic raises the chance of injection, because the host agent reads session-written text
  as part of its job. The spike ran all three tools confined on the owner's Mac without changing their
  configurations (design sections 12.1 and 12.4).
- **Consequence:** srt is a host dependency (a global npm package). Each tool needs its own allowlist, kept up to date
  as the tools change. codex needs srt's weaker network isolation, and claude a readable login keychain. The
  provider and server-side web tools stay open (design section 12.3). #269 and the live check (#273) run each tool
  under srt. emu cannot prevent a tool from starting without the wrapper; `emu host check` reports it.
- **Rejected:** confinement as optional hardening, which leaves goal 1 unmet in the documented setup and only `emu
  land`'s confirmation between an injected agent and the host tree, for work that goes through it; codex's own
  sandbox, which confines only the commands its model runs, not codex, its MCP servers or its hooks (design section
  12.1).

### `verify_report`: a parsed comparison with the base may remove a verify flag, nothing else may (#253, #254) {#D-148}

- **Decision (owner on the only flag removal in #254; implementer on the design):** a repo-only policy key
  `verify_report = "FORMAT:PATH"` names the test report the verify command writes. It needs `verify`. `junit` is the
  one format, and a format is one entry in `reportParsers`. PATH is relative to the checkout and inside it.
  - **Comparison.** With the key set, the import's run and the base's run (D-056, #280) each take the report out of
    the container. `emu import`, `emu review` and `emu verify` compare the two. The summary lists new, fixed and
    unchanged failures, and the base's failing tests that disappeared (absent from the branch's report or skipped
    there).
  - **Unflagging.** A branch is left unflagged only when the comparison was made and found no new failure and no
    disappeared failing test. Then a failing exit status no longer flags it.
  - A branch that exited 0 is flagged when the comparison finds either, so a deleted failing test does not read as a
    pass.
  - **When a comparison is made.** Only when the run finished and both reports are usable: not missing, not over
    4 MiB, not over 20000 tests, not malformed, and listing at least one test. For a failing exit status, the report
    must also list at least one failing test (an exit the report does not explain is a failure it does not show).
    Otherwise both exit statuses are shown and a failing branch stays flagged.
  - A run that timed out or could not start is flagged whatever its report says.
  - **Cache.** The base's report is cached with its result under `$EMU_STATE/verify/base/`. The run key includes
    `verify_report`, so changing it runs the base again. The stored results hold the parsed tests, not the file.
- **Delivery:** the report leaves the container on the status channel (D-056's `VerifyScript`), not in the output.
  When a report is named, the script runs the command as a child (not with `exec`) with the channel closed. After the
  command exits, the script writes a marker line and at most 4 MiB + 1 byte of the file, if it is a regular file and
  not a symlink. The host keeps at most that many bytes of the channel. Nothing the command prints can stand in for a
  file it did not write. The status line that decides "could not start" is written before the command starts. The
  exit status is the command's.
- **Reason:** in #253, 46 environmental failures flagged every branch of a repo and hid the regressions among them.
  The base result (#280) shows that the base fails too, but not which failures are new. Test names make the
  comparison exact. Counting a missing or skipped failing test as "disappeared" keeps deletion from reading as a fix.
  Only the owner's configured format is parsed, by a bounded streaming XML reader (no entity or DTD expansion). The
  names are the session's text, so they are sanitized to one line, shown in a fenced `VERIFY REPORT` block marked
  untrusted, and carried as `untrusted` in `--json` (`verify.baseline`, with `verify.state` still the command's own
  result).
- **Why removal is safe, and its limits:** the command always controlled the exit status. A branch that edits the
  test script can exit 0 or delete the failing tests, and D-056 already says a pass is only as good as the scripts the
  branch can change. The base's report comes from a run on the base commit, which the branch does not control. So
  the comparison adds the base's failures as a reference the branch cannot move, and removes no flag the branch could
  not already clear by exiting 0. It remains a flag the owner reads, never an approval (D-130), and the import still
  lists changes to the scripts for review. Limits:
  - The branch's report is the command's own file, so a branch can write a report that lists only the base's failures
    and reads as unchanged. A report that drops one of them reads as "disappeared".
  - A renamed test reads as one new failure and one disappeared test, which flags (the safe error).
  - A test the base skipped or never ran, and the branch fails, reads as new.
  - A runner killed after writing a partial report is flagged only when a failing test of the base is missing from it.
  - A test's identity is its class and name, so equal names merge to the worst status.
  - A command that opens the script's status descriptor through `/proc` can add report bytes, but not the start line.
  - The in-session `emu-verify` (D-145) does not compare: it stays advice.
- **Consequence:** `emu verify` exits 0 for a failing run that is not flagged. The policy file gains a repo-only key
  (`emu policy show` lists it with its source). The verify record and base cache gain a `report` field.
- **Rejected:** a baseline mode with no parser, treating "same exit status as the base" as no new failures (a new
  failure behind an old one would pass); reading the report from the output (the command could print a report);
  `docker cp` after the run (the container is `--rm`, and a path read after exit cannot be bounded the same way);
  comparing only failing names (a deleted failing test would read as fixed); unflagging on a failing exit with an
  unusable report; a host directory mounted for the report (a path the command controls on the host).
- **Amended (#392):** a test identity over 512 bytes no longer makes the report unusable. It becomes a prefix cut
  between runes, then ` [...sha256:HEX]` with 32 hex digits of the SHA-256 of the raw identity, 512 bytes at most.
  A stored result whose report carries the old refusal is not reused, so it runs again once. Reason: one such test
  kept a repo from ever getting a comparison. The hash keeps tests that share a prefix separate.

### `emu land` is confirmed in emu-confirm, a signed Swift window gated by LocalAuthentication, and that confirmation is the review (#259, #270) {#D-149}

- **Decision (owner, on the form; the rest by #270):** `emu land --branch NAME [--task NAME] [--apply] [repo]`
  (docs/design/host-tasks.md section 5.6) runs `emu-confirm`, a small Swift program in the `vm/` package. `just build`
  signs it ad hoc and `just install` copies it beside emu.
  - **No way around it.** emu finds the helper only beside its own binary. No flag, terminal answer, `--no-input`,
    setting or environment variable selects another confirmer or skips it. A missing or failing helper refuses the
    landing.
  - **Input.** emu passes a JSON document (`emu-land-confirm/2`, D-157) on stdin: the repo, the branch it lands into,
    HEAD, the commit, the resulting tree, the mode, the task, and whether `emu review --branch` showed this commit at
    a terminal. Marked untrusted, it also carries the session's text: branch name, full commit (`git show -s
    --format=fuller`), the commits it brings, the diff stat of the landing, and every list of the import report
    (hooks and agent config, accepted by host policy, review before building, hidden characters, large files, the
    secret scan, the verify state with `not_run` as its own state).
  - **Checks and display.** The helper refuses a document that lacks any of those lists, or whose object names, mode
    or task name it cannot check. It writes the window's wording and the authentication prompt's reason itself, from
    the checked values. It shows everything else escaped, under a heading that marks it untrusted: C0 controls
    dropped, and bidi, zero-width and other invisible characters shown as `<U+XXXX>`, as emu's sanitizer does.
  - **Confirm** calls LocalAuthentication (the macOS framework behind Touch ID): Touch ID (`touch_id`), or the
    device-owner prompt that offers the login password when Touch ID is unavailable or the owner chooses the password
    (`password`). The record's `confirmed` field takes those values (`workspace.ConfirmedTouchID`,
    `ConfirmedPassword`). emu then checks that the answer names the commit it asked about.
  - **It is the review.** The confirmation is the review a landing needs: a tip that `emu review --branch` never
    showed may land once confirmed, and the window says whether the diff was shown at a terminal.
  - **Offered actions.** `allowed_actions` lists `land` (with `--task NAME` for a task's branch) for an imported or
    reviewed branch, unless its verify result flags the tip.
  - **Landed.** A branch counts as landed when the checked-out branch holds its tip as an ancestor, or when merging
    the tip would change nothing (`git merge-tree`). So an `--apply` the owner committed is not offered again.
  - A verify result carrying a test report (`verify_report`, D-148) is not reused for another commit with the same
    tree (D-130), since its flag comes from comparing with its own commit's base.
- **Reason:** synthetic input from an agent with Accessibility permission cannot pass the system's authentication
  prompt, and the agent does not know the password. A plain dialog can be clicked through System Events, and an agent
  in a pseudo-terminal passes a second terminal step (owner, #270). The reviewed record is written by `emu review
  --branch` at a terminal, which is the same terminal check. Requiring it would add a step for the owner without
  adding a gate an agent cannot pass, and the control surface (#268) cannot write it at all. The branch is a flag,
  not an operand, so a branch name a session chose is never read as an option.
- **Consequence:** the window shows the diff stat, not the diff. An owner who wants the diff runs `emu review
  --branch` first, and the window says when that did not happen.
  - Proven without a person: the land path has no branch that skips the confirmer (unit tests with a fake, and one in
    a pseudo-terminal with no helper installed).
  - Left to the manual live check (#273): that Touch ID and the password prompt behave as described, and that the
    window opens from an emu started by a host agent.
  - An unconfined host agent can replace the helper beside emu or run `git merge` itself (D-123).
- **Rejected:** a second step at a terminal emu did not start (an agent can open a pseudo-terminal); a plain AppKit or
  AppleScript dialog (clickable by another process); the host tool's approval dialog (shows the agent's arguments,
  not a diff); requiring the reviewed record before landing (a terminal check, see Reason); a positional BRANCH (a
  session's branch name could be read as a flag).
- **Amended (#43, owner):** the document is `emu-land-confirm/3` (D-194): it adds a target (`local` or `push`), a
  push's publish block, and the lists `ci_config` and `closes_issues` to every landing. When `emu review --branch` did
  not show a commit at a terminal, the window's first line says "Diff not read" and the authentication prompt reads
  `land unread commit <sha12> (<mode>)` (`push unread commit <sha12> to <owner/name>` for a push). It still warns and
  never refuses, for the Reason above. The answer carries the target, and emu acts only on an answer whose target is
  the one it asked.

### A landing is journaled, holds the import lock, and is undone by `emu land --abort` or a rerun (#259, #270) {#D-150}

- **Decision:** before it changes anything, `emu land` writes a journal (`$EMU_STATE/land/<hash of the work tree's
  real path>.json`, 0600). It holds the repo, the branch landed into and its commit before, the commit, the tree the
  landing leaves, the mode, every path the landing changes, how it was confirmed, and the step (`started`,
  `landed`).
  - **Landing.** The merge result is worked out first with `git merge-tree --write-tree`, so a conflict refuses with
    nothing changed. Merge mode runs `git merge --no-edit --no-verify` with hooks and fsmonitor off, and checks the
    result's tree. Apply mode runs `git read-tree -m -u HEAD <tree>`, leaving HEAD alone with the result staged. The
    landing is recorded with `workspace.NoteTaskLand`, then the journal is removed.
  - **Abort.** `emu land --abort` puts the branch back (only from the landing's own merge or fast-forward), forgets a
    merge in progress, resets the index, writes every landed path back from the old commit and removes the ones it
    added, never following a link. It refuses when the branch has moved on since.
  - **Rerun.** A rerun records a landing that had completed. It undoes one that had not, then lands again behind a
    new confirmation.
  - **Lock.** The landing takes the git directory's import lock (D-134's per-git-directory lock) without waiting:
    while an import or another landing holds it, `emu land` refuses. The lock is held while the landing is worked
    out and while it is done, not while the window waits for the owner. So everything the window showed is checked
    again under the lock: the imported tip, HEAD's branch and commit, the clean tree, the quarantine.
- **Reason:** a kill partway through a merge or a checkout leaves a tree that is neither the old commit nor the new
  one; the journal names exactly what to restore. Refusing rather than waiting keeps a landing from starting on refs
  an import is about to move.
- **Consequence:** a landing needs a clean tree (no staged or unstaged change, no operation in progress). It refuses
  when the work tree already holds a file at a path it adds. An abort rewrites only the paths the landing changes,
  so an edit the owner made to one of them after a kill is lost.
- **Rejected:** `git reset --hard` on abort (it would discard unrelated edits); waiting for the lock (a landing
  confirmed against refs an import then moves).
- **Amended (#362):** a journal does not block every later landing once the branch has moved on: each stale case has
  a command that clears it.
  - **Landed, with commits on top** (a merge whose commit is reachable from the branch; an apply whose journal
    reached `landed`, once the branch has gained commits): a rerun records the landing. `--abort` refuses, because
    putting the landing back would throw the later commits away, and names the rerun.
  - **Branch elsewhere** (neither where the landing began nor where it ended: a commit before the merge ran, a reset
    to before it, another branch checked out): nothing can be put back. A rerun refuses and names `--abort`.
    `--abort` prints what it drops, then drops the journal, changing no ref, index or file. A landing that had
    completed there goes unrecorded.
  - **Empty or unreadable journal:** either command removes it, and the landing goes ahead.
  - **Validation.** The file is read back from disk, and anything running as the owner can write it. So a ref that
    is not a branch, an id that is not 40 or 64 hex digits, or a path that leaves the work tree makes it unreadable.
    A forged `head` of `-d` would delete the branch through `git update-ref`, and a path of `../x` would remove a
    file outside the repo.
  - `config.WriteAtomic` syncs the file before it renames it, so a power loss does not leave an empty journal. A
    plain rerun never drops a journal whose landing may have completed; only `--abort` does.
- **Amended (#488):** abort and rerun read and write the landed paths alone, in the index and the work tree. An abort
  no longer resets the whole index, so changes staged elsewhere stay staged. It refuses while another file is in the
  way of a path it has to write back.
- **Amended (#423, owner):** `config.WriteAtomic` also fsyncs the parent directory after the rename, on every call,
  so a power loss cannot drop the rename either (the sending mark of D-176 included).
  - **Cost.** Measured with `go test -bench`, 300 writes of one byte on the development Mac: 4.8-4.9 ms per call
    without the directory fsync, 8.8-10.0 ms with it. That is about +4 to 5 ms per call: up to about 45 ms more on a
    VM start of about 9 writes, and 0-10 ms on a container start.
  - **Errors.** A directory fsync that fails returns its error although the file is already in place: the write
    landed but is not known durable. A filesystem with no directory fsync (EINVAL, ENOTSUP/EOPNOTSUPP, ENOSYS: some
    FUSE and network mounts) counts as success. EIO and every other errno are returned.
  - Rejected: syncing the directory only for the records whose loss is not self-healing (a second write path and a
    list of which records qualify), and never syncing it (the rename of the sending mark can be lost).
- **Amended (#43):** `emu land --push` uses the same journal path, one pending landing of either kind per work tree,
  with mode `push`, the steps `started` and `pushed`, and a publish block validated on read like the other fields. A
  rerun asks the remote instead of the work tree; `--abort` drops a push's journal and changes nothing (D-194).
- **Amended (#330):** the "Branch elsewhere" case of the note `Amended (#362)` also covers an operation of the owner's
  in progress: a cherry-pick, a revert, or a merge other than the landing's own (a merging landing's `MERGE_HEAD`
  holding its commit alone). A rerun refuses and names `--abort`, which drops the journal and leaves the operation and
  its staged work as they are.
- **Amended (#287):** after the window closes, each step checks again, under the lock, that the paths it adds are free
  and that no changed file marked assume-unchanged or skip-worktree differs from HEAD (also checked before the
  window). A landing git itself refused is not rolled back: when git exited above 0 with HEAD, the index, every tracked
  file and the merge state as they were, only the journal is removed, so an undo cannot delete or overwrite a file the
  landing never wrote. A rerun or `--abort` after a kill still undoes in full.
- **Amended (#289):** a path the sparse checkout leaves out is neither hashed after the landing nor written by an undo.
  The journal records which landed paths were marked skip-worktree and whether each had a file, so an undo marks them
  again and writes only those that had one. Without this, a landing in a sparse checkout left a journal that neither
  command could clear.
- **Amended (#290):** a tracked file, symlink or directory that the landing itself removes does not count as the work
  tree already holding something at an added path. A directory counts only when it holds an untracked or ignored file.
  `os.SameFile` decides what is the same file, so case-only renames land on case-insensitive volumes.
- **Amended (#451):** a branch of a session seeded with the host's uncommitted changes lands over them (D-731).

### `emu task send` resumes the tool's conversation by id; a question leaves the task waiting, holding nothing (#259, #262, #271) {#D-151}

- **Decision (implementer; design sections 5.4 and 13):** `emu task send NAME --text TEXT [repo]` (and the control
  surface's `task_send`) delivers text by resuming the tool's conversation. A new runner (`emu task runner --resume`)
  starts a new session on the task's own workspace.
  - **Resume flags**, as the #262 spike ran them: claude `-p --resume ID TEXT --output-format json`, codex `exec
    resume ID --json TEXT`, omp `-p --mode json -r ID TEXT`.
  - **Capturing the id.** The id comes from the first run's structured output, so a task's first session runs claude
    with `--output-format json`, codex with `exec --json` and omp with `--mode json` (gemini keeps its plain `-p`).
    The runner reads the output through `tool.Capture` (`IDCapture` before #75). It relays everything to the log and
    keeps the first lowercase-UUID-shaped id from the tool's own event: claude's `session_id`, codex's
    `thread.started` `thread_id`, omp's `session` line `id`.
  - The id and the tool are stored in the task's record, beside the status, not inside it. A later session's id
    replaces it. The id is the tool's text: its shape is checked when it is read and again before it goes on a
    command line, and it is never a command, a path or a flag.
  - **Refused tools.** gemini (resume flags known from its help only, never run) and shell (no conversation) are
    refused with an error and a `try:` line. So is a task whose session printed no id.
  - **Task states.** A send is accepted for a `waiting` task (an answer) and an `imported` one (a follow-up on
    reviewed work). A `running` task has nothing to resume. An `ended` task (cancelled, failed, past the waiting cap)
    or a `refused` one (paused until the owner's import) is refused with the command that applies.
  - **Text rules.** Sent text follows the start prompt's rules (at most 64 KiB, UTF-8, no NUL, not a flag) and gets
    its gitleaks scan (D-135, rule R10). A finding or a failed scan refuses it. The docs say the scan stops secrets,
    not source or other host data; what the sender may read decides that. The record keeps the text's byte length
    and SHA-256 (D-138).
  - **Slot and options.** A send takes a slot of the machine cap, and is refused when the cap is full (D-127). It
    hands the slot to the new runner and returns at once, as `start` does. The resumed session gets the first run's
    options (policy caps, `--net llm` unless `task_net`, `task_yolo`) and the tool the first session ran, not the
    policy's current one. Its stdin is the detached runner's, `/dev/null`, so codex's `exec` does not wait for end of
    file.
- **Amended (#350):** omp's text (first run and resume) and codex's first prompt follow `--`. Without it omp reads a
  leading `@` as a file to attach, and codex reads `review` or `help` as an `exec` subcommand. A leading `-` is still
  refused for every tool.
- **Waiting:** a session that ends its turn to ask exits 0 after writing `~/emu-handoff.md` with a section headed
  `## Questions`. `internal/guide` tells it so; `ghctx.HasQuestions` looks for a level 1 to 3 heading of that name
  with a line under it.
  - emu records `waiting` when the session exited 0, the note is the session's own (D-152), and the task's
    conversation can be resumed. A task that could not be answered is imported, and the log says why.
  - A waiting task is not imported: the work waits with it. The owner's `emu import --task` or the answer ends that.
  - The questions are session text. `emu task result` shows the note fenced and marked. `allowed_actions` lists
    `cancel` and `send` from the recorded state alone. The one bit the note gives emu (waiting or not) chooses no
    command, argument or action (R5).
- **The cap:** with resume, no session waits, so no container, key forwarder or machine slot is held while a task is
  `waiting`. (#262 measured that a held session keeps its key for the whole deadline; here the session has already
  exited.) The risk is a note that holds a task for an answer that never comes, so the host bounds the wait.
  - A `waiting` task reads as `ended` once it has waited longer than `workspace.WaitingCap` (1 hour, a constant, well
    under a session's 8 h default deadline). Its workspace is kept and `emu import --task` is offered. A send past the
    cap is refused.
  - The cap is a reading of the record's time (`TaskStatus.CurrentAt`), enforced by every reader and by send, so no
    process has to stay alive to end the wait.
  - `emu task cancel` ends a waiting task at once.
- **Reason:** one mechanism for the three tools that ran, with no channel into a running session, no per-tool
  protocol, and nothing held between turns (design 13.3). The id is the only thing the runner must learn, and the
  tools print it in structured output without changing what they do. Reading `waiting` from the session's exit and
  note limits the state to data emu holds and the one bit it needs. A lying note can only turn that bit into a delay
  that the cap ends.
- **Consequence:**
  - A task's log holds the tool's JSON output, not text.
  - A first session killed before claude's result line has no id, so the task cannot be sent text.
  - A resume re-reads the conversation's history, which costs tokens (design 13.1).
  - A follow-up on an `imported` task imports again when it ends, moving the branch tip; the branch state drops back
    to imported (design 4.5).
  - A send is a new runner, so it shows as an action line `send` in the session record and a changed record, not as
    a message into a live process.
  - The live per-tool check of the three resume forms belongs to #273.
- **Rejected:** streamed input into a running session (a different protocol per tool, each keeps a session, its key and
  its idle timeout in play for the whole wait; design 13.3); `--continue`, `--last`, `-c` (right only while a HOME holds
  one conversation); choosing the id for the tool (not every tool takes one, and the capture works for all three); a policy key for the
  cap (nothing asks for one yet); keeping the waiting runner alive to enforce the cap (a process and a slot held for
  nothing); importing at the moment a task starts to wait (partial work, and a refused import would pause a task that
  is only asking).
- **Amended (#75):** a send is accepted for an `ended` task too when its session ran and exited non-zero and was not
  cancelled (D-280); `allowed_actions` then list `send`. The capture also reads the provider error the session ended
  on (D-281).

### A resumed session's handoff note is told from the earlier one by its digest, not by deleting the note (#259, #265, #271) {#D-152}

- **Decision (implementer):** at each resume, `send` reads the handoff note in HOME (as `result` does). When it moves
  the task to running, it stores the note's SHA-256 in the task's record (`stale_note`).
  - A note that still has that digest when the resumed session ends is the earlier session's. It does not hold the
    task waiting, and `emu task result` does not show it; instead it says, in `notes`, that the earlier session's
    note is withheld.
  - A note with another digest is the resumed session's own.
  - A send that cannot read the note refuses, sending nothing.
- **Reason:** clearing the note means writing into HOME: on the container route through a read-write helper on the
  volume, and on the macOS VM route by rewriting `home.tar`. A failure halfway leaves a state to reason about. The
  digest needs only the read emu already does on both routes, and one field in emu's own record. The guide tells the
  agent to write the note last and to replace the old one.
- **Consequence:** a resumed session that rewrites the note byte for byte as it was reads as not having written one.
  A repeated question is then not waited on, and the task imports as if it had none. The old note stays in HOME for
  the agent to read.
- **Rejected:** deleting or renaming the note at each resume (a write per route, and a window in which a session
  can start without it); a timestamp or a counter in the note (session text); treating every note of a resumed task as
  stale until the session says otherwise (the session cannot be trusted to say it).
- **Amended (#342):** the record keeps what a send replaced (`before_send`). A send that never ran a session withholds
  no note: a failed spawn or reset puts `stale_note` and `cancel_by` back, and while the task is `start_failed`
  readers use the earlier digest.

### The host tool's lock-down profile is generated, launched under srt and checked (#259, #269) {#D-153}

- **Decision (owner, on D-147; details implementer):** `emu host setup claude|codex|omp [repo]` writes two things for
  each tool (`internal/hostprofile`):
  - its configuration: no shell, edit, write or web tool, and emu's control surface (`emu-taskctl` on the repo's
    socket) as its only MCP server. `--web`, `--mcp-config FILE` and `--domain HOST` are the owner's way to allow
    more.
  - the srt settings that confine the tool itself.

  **Where files go.** The files go to `$EMU_STATE/host/profile/<slug>/<tool>/`, read-only to the sandbox. What the tool
  must write goes to `$EMU_TMP/host/<slug>/<tool>/`, so the sandbox never writes under `$EMU_STATE`.

  **The tool's own configuration is untouched.** claude takes arguments (`--setting-sources "" --strict-mcp-config
  --mcp-config --settings --tools`) and keeps the owner's login. codex (`CODEX_HOME`) and omp
  (`PI_CODING_AGENT_DIR`) get a home and a login of their own.

  **`emu host run TOOL [repo] [-- ARGS]`** writes the profile again (the untracked list is made at launch). Unless a
  server already serves the repo, it serves the control surface in its own process outside the sandbox. It starts
  the tool under srt with only the environment the profile names.

  **`emu host check [repo]`**:
  - fails on a profile file that differs from what setup writes now, named for what it gives back (shell, write or
    web tool, another MCP server, hooks, a wider srt allowance);
  - fails on a tool running in the repo outside srt or under other settings, and on srt or the tool missing;
  - warns about a codex config whose MCP servers or hooks run outside codex's own sandbox with `network_access` on;
  - lists, for each tool, what the profile cannot restrict.

  srt (`npm install -g @anthropic-ai/sandbox-runtime`) is a host dependency, owner-approved.
- **Reason:** D-147 made confinement required, and a profile that is only advice, or that the tool can rewrite,
  confines nothing. The #261 spike proved the allowances per tool. Runs with the profile found more: codex keeps
  `apply_patch` and has no file tool without its shell tool; omp needs its native addon readable; and claude's own
  settings and histories are readable unless denied. A launcher that rewrites the profile keeps the untracked-file
  denials current, so check's drift report is about files someone changed. The environment filter keeps the owner's
  secrets out of the tool. A home of their own for codex and omp avoids copying a rotating login and keeps the
  owner's global MCP servers and hooks out of the profile.
- **Consequence:**
  - codex and omp need a login of their own, once.
  - claude's login keychain stays readable.
  - codex runs with srt's weaker network isolation and `danger-full-access` (srt is its only boundary). Its
    `apply_patch` tool is there, with srt denying its writes.
  - The provider and server-side web search stay open (design sections 6.2 and 12.3).
  - A tool started without `emu host run` is only reported, and only while it runs.
  - The profiles need upkeep as the tools change. The design records the per-tool live runs (6.2).
  - omp reads MCP servers and settings from the repo itself (`.mcp.json`, `.codex/config.toml`, `.omp/config.yml` and
    more). So its profile's settings also reach it as a `--config` overlay that outranks the repo's, with project
    MCP sources off and only the profile's servers allowed. Check warns while the repo has such a source (#341). This
    is not a failure, since the owner cannot clear it without deleting tracked files.
- **Rejected:** editing the owner's tool configuration in place (no flag does it; setup prints what it wrote and
  says that it changed nothing else); copying the owner's codex or omp login into the profile (two copies of a
  rotating credential sign each other out); a launcher script generated beside the settings (the launcher is a
  command, so its checks are code and testable); codex's own sandbox as the confinement (design section 12.1);
  inheriting the parent's environment (secrets in it would reach the tool and the servers it starts).
- **Amended (#323):** untracked symlinks are left out of the read denials. srt applies a denial to a link's target too,
  so a link into the tracked tree hid tracked files. An untracked target keeps its own denial, and the link's text is
  all that becomes readable.
- **Amended (D-720):** the repo's git data is unreadable too.

### A task picks its tool and model only from a list the owner writes (#259, #282) {#D-154}

- **Decision:** the repo-only policy key `task_tools` is a table from a tool name to the models a task may run on it
  (`claude = ["opus", "sonnet"]`; `omp = []` allows only the tool's default model).
  - **Choosing.** `emu task start --tool T --model M` and the control surface's `task_start` (`tool`, `model`) take a
    tool and a model that the list names. Either alone is allowed: the tool defaults to the policy tool, the model to
    the tool's own default.
  - **Refusing.** Anything else, or any choice in a repo with no list, is refused with `error:`/`try:` lines before a
    task, a runner or a slot exists. Without a choice, a task runs the policy tool on its default model, list or not.
  - **Validation.** The key is refused in the global section. A value that is not a table of lists of identifiers is
    a policy error, not an empty list.
  - **Passing the model.** The model reaches the tool as the argument after the tool's own flag (claude, codex and
    omp: `--model M`, as the installed CLIs' help lists, on a first run and on a resume), never through a shell
    string. A model is a short identifier: at most 64 letters, digits and `. _ - / :`, starting with a letter or
    digit, so no tool reads it as a flag. gemini takes no model, because its flag was never checked against an
    installed tool.
  - **Runner.** The choice travels to the detached runner as `--tool` and `--model` on its command line, and is checked
    there again against the policy file as it stands. The task's record keeps the model so a `send` resumes on it,
    while it is still listed.
  - The start's record line carries the `model` (a `SessionEvent` field and a `NoteTaskStart` parameter).
- **Reason:** a host agent that matches work to a model (a design task to a stronger one, a rote one to a cheaper
  one) needs a way to say so. A tool or model name is text a caller chooses, so it must be bounded by what the owner
  wrote, as a profile or the no-prompt mode is (D-137, D-139). The owner's list is the only way to widen the choice,
  and nothing a session writes reaches the policy file.
- **Consequence:** an owner who wants model choice writes the list once per repo. A model dropped from the list stops
  later sends to tasks that started on it. A tool's alias such as `opus` is whatever that tool resolves it to at run
  time; emu does not check that a model exists.
- **Rejected:** a global list (which repo may use which model is the repo owner's call); free model text with a
  denylist (a flag-shaped or quoted name is only safe as an identifier); a model on the policy `tool` key (one value
  could not serve a task that names another tool); reading the choice from the task's record in the runner (a
  runner restarted after a crash could not tell a caller's choice from the tool the first session recorded).

### A policy `env` table cannot set `GIT_CONFIG_*` names (#254, #287) {#D-155}

- **Decision:** a per-repo policy `env` table refuses any name equal to `GIT_CONFIG` or starting `GIT_CONFIG_`
  (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`, `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_GLOBAL`,
  `GIT_CONFIG_SYSTEM`, `GIT_CONFIG_NOSYSTEM`). The error names the key, as for other invalid policy values. A global
  `[env]` table is already refused whole. `emu policy show` runs the same parser, so it reports the error too.
- **Reason:** emu points git at its read-only hooks and the registry filter through `GIT_CONFIG_COUNT` and its
  numbered pairs, which git applies after every config file (#251). A policy that set the same names would replace
  emu's settings, and the commit hooks would silently not run. `GIT_CONFIG_PARAMETERS` is git's older channel for the
  same settings, and `_GLOBAL`/`_SYSTEM`/`_NOSYSTEM` change which config files git reads. So the whole prefix is
  treated as one family, rather than a list to keep in step.
- **Consequence:** an owner who wants a git setting in sessions puts it in the repo's own config or an emu feature.
  Other `GIT_*` names (`GIT_AUTHOR_NAME`) still pass.
- **Rejected:** letting policy values win (silently disables the hooks); merging policy pairs after emu's (the
  count would have to be rewritten and the owner's index numbers would clash); refusing only `COUNT`/`KEY_n`/`VALUE_n`
  (leaves `PARAMETERS`, which git also honors).

### `emu rm` of a repo removes its task workspaces and their quarantine marks (#259, #288) {#D-156}

- **Decision (owner):** `emu rm REPO` (with or without `--force`) removes the repo's task workspaces along with its
  own, and every quarantine mark with them, as one removal. Before removing anything, it refuses while any task:
  - is running or in use (`try: emu task cancel NAME REPO`), or
  - holds work that `emu import` has not brought back, or that cannot be measured (`try: emu import --task NAME
    REPO`).

  `--force` does not override a task's refusal. `emu rm --force WORKSPACE` on the task's own workspace discards it.
- **Reason:** unimported work is the only copy (D-065, D-131). A repo-level `--force` exists for the repo's own
  workspace, not for work a delegated task made. Leaving task workspaces behind would keep marks and clones for a
  repo the owner had discarded.
- **Consequence:** the quarantine report says `emu rm --force REPO` discards the tasks too. A repo with only task
  workspaces can be removed by path.
- **Amended (#83):** `emu rm --archive DIR REPO` saves every task's branches as bundles in DIR and then removes the
  tasks with their work, so a task's unimported work does not refuse it; a running task still does. A task whose own
  record names another repository than the one at the path holds work `emu import --task` refuses, so the refusal of
  that task names `emu rm --archive '<dir>' <repo slug>` instead (D-320).
- **Amended (#98):** `emu task forget` removes chosen finished tasks under the same proofs, and their imported refs
  once their work landed (D-441).
- **Amended (#454):** the repo's named workspaces stay. Each goes with its own `emu rm` (D-726).

### One confirmation covers an ordered series of landings, each landed with every single-landing check (#259, #283) {#D-157}

- **Decision (implementer):** `emu land` takes `--branch` more than once. The tips land in the order given, behind
  one confirmation.
  - **Arguments.** A `--task NAME` names the task of the `--branch` after it (`emu land --task a --branch a --task b
    --branch b`). With a single `--branch`, it may also come after it.
  - **Usage errors:** the same branch twice; a `--task` with no `--branch` after it in a series; `--apply` with more
    than one `--branch`. (What an apply stages is the owner's to commit before the next landing can find a clean
    tree.)
  - **Planning.** emu works the series out before the window opens. It merges each commit with `git merge-tree` on
    the result of the ones before it. For that it uses a stand-in merge commit (`git commit-tree`, no ref, no
    signature) with the parents and tree the real merge will have, so the merge bases are the real ones whether or
    not the real merge fast-forwards. A commit that conflicts with the ones before it, adds nothing to them, or adds
    a path the work tree already holds refuses the series before the window opens.
  - **Confirmation document** (`emu-land-confirm/2`): the repo, the branch, HEAD, the mode, the tree the last
    landing leaves, and a list of landings. Each landing has its commit, the tree after it, its task, whether `emu
    review --branch` showed it, and its own untrusted text (branch, full commit, the commits it brings, its diff stat
    from the tree before it, every flag list, the secret scan and verify). The whole series also gets a combined diff
    stat, also untrusted. A single landing is a series of one.
  - **emu-confirm** refuses a document with no landing, a commit listed twice, apply with more than one landing, or
    a top-level tree that is not the last landing's. It checks every landing as it checks a single one. It shows
    each commit's flag counts in its own words, and each commit's full lists in its own section of the marked pane.
    It answers `{"commits":[...],"method":...}`.
  - **Answer check.** emu lands only when the answer lists exactly the planned commits, in order. A commit missing,
    added, reordered or replaced refuses, with nothing landed.
  - **Landing.** Each commit then lands as a single landing does, under the import lock held for the whole series.
    The quarantine, the imported tip, the checked-out branch (where the commit before it left it) and the clean tree
    are checked again. Each commit gets its own journal (with the series' list) and its own `land` record line with
    its own `land_id` (D-150, #289). The line's `series` field lists the commits the confirmation covered.
  - **Stopping.** The first commit refused or failed stops the series. The ones before it stay landed and recorded;
    the ones after it are not attempted. emu prints which, with the `emu land` that lands the rest behind a new
    confirmation.
  - **Killed series.** It leaves the journal of the commit it was landing. `--abort` undoes that commit alone; a rerun
    records or undoes it. Either says which commits of the series landed and which need a new `emu land`.
  - `emu log` shows a land line's series as short commit names.
  - The control surface's `task_land_request` stays one branch per call: its arguments are strings, and the owner
    joins the `owner_step`s of several requests into one series.
- **Reason:** the epic's Risk 2 (#283): a host agent that delegated N tasks has N landings, and confirmations that
  come in a row become a reflex. One window that shows every commit in full keeps the review while asking once.
  Landing each commit with the single landing's checks and journal keeps every guarantee of D-149 and D-150 per
  commit. Stopping at the first failure keeps a later commit from landing on a state the owner did not see. One
  record line per commit, each carrying the list, says both what one confirmation covered and what of it landed,
  and keeps #289's one-line-per-landing rule.
- **Consequence:** a series is merge mode only. The stand-in commits are loose objects that `git gc` prunes. Undoing a
  completed series is done with the owner's own git, as for a single landing: `--abort` only finishes a killed
  landing. A rerun of the same series after a stop refuses at its first landed branch, so the owner runs the printed
  command for the rest.
- **Rejected:** one journal and one record line for the whole series (an abort would undo landings already recorded,
  and the record would not say which landed); undoing the earlier landings when a later one fails (the owner
  confirmed each, and each was checked and is whole); a `--task` that applies to every later `--branch` (a series is
  usually one branch per task, and a sticky flag would land a branch from the wrong workspace when one is left out);
  a series in apply mode (each landing needs a clean tree); a list argument on `task_land_request` (its arguments
  are strings by D-146).
- **Amended (#329):** from the second commit of a series on, the clean-tree check leaves submodules out
  (`--ignore-submodules=all`): the landing moved the pointer and never touches the checkout. The first commit still
  needs a clean tree, submodules included. The checks that decide whether a landing is complete, undone or unwritten
  leave the checkouts out too.

### The landed check of a branch tip is cached under `$EMU_STATE` (#259, #290) {#D-158}

- **Decision (implementer):** emu caches the answers of the landed and pushed checks of a branch state in
  `$EMU_STATE/landed/<slug>.json`. (Those checks, from section 4.5 of the design: the tip is an ancestor of the
  checked-out or upstream tip, or a `git merge-tree` of it leaves that tip's tree.) Each answer is keyed by the pair
  (imported tip, checked tip). A run reads the file, asks git only for pairs it has no answer for, and writes back
  the pairs it asked about. Other pairs are dropped, so the file follows the branches and tips in use. `emu land`'s
  own already-landed check does not use the cache.
- **Reason:** measured on a 875 MB repo (5,388 commits, Apple M4 Max) with 50 imported branches, the check took
  3.6 s per `BranchStates` call (`emu ls`, `emu review`, `emu task status`). Almost all of it was `git merge-tree`
  and `git merge-base`, run twice per branch (upstream, then checked-out). With the cache a repeated call took 19 ms.
  An answer depends on the two commits alone, and commits never change, so a kept answer is never stale.
- **Consequence:** the file is derived data: deleting it only costs time, and an unwritable one is a warning. `emu rm`
  keeps it, as it keeps the verify record, because the refs it describes survive.
- **Amended (#71):** the checks gain a third rule, patch ids (D-301): a branch whose commits the tip holds as rebased
  or squashed copies is landed or pushed. The cache's version is 3, so answers kept before are asked again.
- **Rejected:** a cache keyed only by the branch tip (the checked-out branch moves with every commit); caching in the
  repo's `.git` (emu keeps its own state under `$EMU_STATE`); dropping the content check (a squash or cherry-pick would then
  show as not landed, #270).
- **Amended (#98):** a fourth rule, the closing reference (D-440); an answer is keyed by the branch's name for that
  rule too, and the version is 6 (4 was that rule before its keyword was anchored, its name form narrowed to merge
  subjects and reverts checked, 5 before a later commit undoing one of the branch's files counted as a revert).

### `emu reap` acts only on its own instance's objects, by an `emu.instance` label (#292) {#D-159}

- **Decision (owner):** every container, sidecar and network emu creates (session, key forwarder, MCP gateway,
  verify, helper, session networks) carries the label `emu.instance=<12 hex digits of the SHA-256 of the resolved
  $EMU_STATE directory>` (absolute, symlinks resolved).
  - `emu reap`, and the network sweep `emu run` does at start, act on an object only if its instance label is their
    own or the object has none.
  - An object made by an emu older than the label is still handled by any instance's reap, under the usual rules
    (orphan, or past its deadline).
  - An object labelled for another instance is never touched.
  - Volumes are not reaped and carry no label.
- **Reason:** without the label, the reap keyed only on `emu.session` and `emu.deadline`, so the installed
  `com.emu.reap` agent removed the objects of a second instance, or of an integration test on the same daemon.
- **Consequence:**
  - The first gate stays: each listing still filters on a label emu sets (`emu.deadline`, `emu.session`). An object
    without emu's labels is never listed, whatever its instance label; the instance filter only narrows that set.
    "Unlabelled" means emu-labelled without `emu.instance`.
  - The proxy-restart live count (`CountLive`) stays daemon-wide: the proxy is shared, so any instance's live network
    counts.
  - Verify stages live under the instance's own `$EMU_STATE`, so they are per instance.
  - The test sets its own `EMU_STATE` and labels its sidecar with that instance, so its reap is the only one that can
    remove it. It asserts that its own reap reports `<name> outlived its session`.
- **Rejected:** a random per-install id (a second state directory would need a stored file, and tests would need to
  write one); reaping only labelled objects (a session started before the upgrade would never be reaped); reaping
  every instance's objects (the bug).
- **Amended (#27):** a named instance (`EMU_INSTANCE`, D-187) has its own proxy, and its objects carry
  `emu.instance.name`. Every listing, `CountLive` included, now keeps to the instance's own objects; within the default
  instance the hash rule above still applies, and `CountLive` still counts every default-instance session.
- **Amended (#111):** a Docker session adds nothing for the reap to find. The agent's engine, its containers, images
  and volumes are in the session's own Linux VM and go with its clone (D-470, D-475); the socket volume and the volume
  sweep of the Docker design (docs/design/docker-tests.md, section 8, decision 10) were not built. "Volumes are not
  reaped" stands.

### Tracing is off by default, writes each span as it ends, and takes no free-form text (#294, #295) {#D-160}

- **Decision:** `EMU_TRACE=<file>` turns on span tracing (`internal/sys/trace.go`). A span is one timed step of a run.
  emu reads the variable once and unsets it, so no child inherits it.
  - **Writing.** Each finished span is one `write(2)` of one JSON line to an `O_APPEND` file created `0600` with
    `O_NOFOLLOW`. Spans still open at exit are written with `"open": true`. A span is written once: whichever of `End`
    and the exit-time flush takes it from the open set writes it. Tracing installs no signal handler.
  - **Off.** With tracing off, a span is one atomic load and allocates nothing.
  - **No free-form text.** Span names are a `SpanName` type (a constant converts, a string variable does not).
    Attributes are a closed set of integers, and an error is recorded as a boolean. A child process is named by
    fixed tables (`docker <subcommand>`, `git <subcommand>`, `ssh`, `exec other`).
  - **Clock.** Nanoseconds since emu's start, from the monotonic clock, with one wall-clock anchor in the header.
  - **Path checks.** A trace path inside `EMU_STATE` or `EMU_TMP` (the sources of every session mount) is refused,
    after resolving symlinks. An existing file is appended to only if `lstat` and the opened descriptor's `fstat`
    agree it is the same regular file, owned by the user.
- **Reason:** a trace exists to find the chain of serial steps that bounds `emu run`'s wall-clock time, so recording
  must not move it: no I/O waits until exit, no fsync, no lock across processes. Writing at exit would lose every
  span to a SIGKILL, and a handler to flush them would change how emu dies in the windows that catch no signal.
  Free-form attributes would put argv, env values and paths (held keys, repo paths) in a file the owner might share.
- **Consequence:** children do not get `EMU_TRACE` (the reaper's plist leaves it out too), so `emu-vm` cannot share
  the file; it reports durations that emu places as spans (#299). With tracing on, a span costs one allocation and
  one write of a few hundred bytes, against the tens of milliseconds of the smallest step traced (a docker or ssh
  round trip).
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
  session count; `emu up`'s proxy count; quarantine; outbox; `home_routes`; `ReadSlotUse` for `emu ls`; the
  `emu vm` command table), and its `Inventory`, `Live`, `LiveSessions`, `ReadSlotUse`, `Reap`, `ReadOutbox` and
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
- **Amended (#446, owner):** the Linux refusal of `emu land` has a `try:` line, the hooks-off merge command `emu review
  --branch` prints (`importer.MergeByHand`). It still lands nothing itself. A confirmer behind the desktop's polkit
  agent waits for a spike: nobody has shown that its prompt resists synthetic input as D-149 requires.

### The session image is published to GHCR by the release workflow only, and the binary pulls it by a digest pinned per image/ asset digest (#320, #321) {#D-162}

- **Decision (owner, on #320: registry and publisher; implementer: the pin):** only the release workflow publishes
  the base session image, and a binary pulls it by a pinned digest.
  - Where: `ghcr.io/jpease/emu`. Only `.github/workflows/release-image.yml` publishes it. A push of a `v*` tag runs
    it, with the job's `GITHUB_TOKEN` granted `packages: write`. No other workflow and no local `docker push`
    publishes.
  - What: it builds `image/` for linux/amd64 and linux/arm64, labelled `emu=1` and `emu.assets=<digest of image/>`,
    and tags it `:<version>` and `:assets-<digest>`. `go run ./ci/image-assets` prints that digest; `emu build base
    --local` labels its own build with the same value.
  - The pin: the binary embeds `image.pin` at build time (`emu.ImagePin`, outside `Assets`). It holds one line,
    `<image/ asset digest> <repository>@sha256:<manifest digest>`. The workflow prints this line in its job summary,
    and the owner commits it on main.
  - The pull: `emu build base`, `all` and `refresh` (when the base is not current) pull `<repository>@<digest>` when
    the line's asset digest matches the binary's. They refuse the pulled image unless its `emu.assets` label matches
    the binary's; a refused image is never tagged, so sessions still refuse it. Otherwise they tag it `emu:latest`.
  - The fallback: with `--local`, or with no line for the binary's image/ assets, they build `emu:latest` from the
    embedded assets.
  - `$EMU_REGISTRY` replaces the pinned repository (a mirror). The digest stays the pinned one.
  - A tag whose image/ equals the pinned assets publishes nothing new. The workflow adds the version tag to the
    pinned image, so its digest and the pin stay.
- **Reason:** the local build is the largest and most platform-specific first-run step.
  - A digest names the exact content. Neither a moved tag nor a compromised registry account can swap the image a
    binary pulls, and docker checks the pulled content against the digest.
  - Keying the pin by the image/ asset digest lets the existing `emu.assets` label check decide which image a binary
    may use. A binary built from a changed image/ never pulls an image built from other assets; it builds locally.
  - An embedded tracked file works for every way emu is built today (`just install`, `go build`, `go install`) and
    needs no network access at build time.
- **Consequence:** first run on a released tree is `emu build refresh`: one pull, no `docker build` of the session
  image. The helper images are pulled the same way (D-163). A tagged commit cannot hold its own new pin. So a release
  that changes image/ pulls only from the commit that adds its pin; before that, a build makes the image locally, as a
  development build does. A failed pull refuses and names `emu build base --local`.
- **Rejected:**
  - ldflags set by the release: no released binary exists yet (#63), and source builds would never get them.
  - Pulling by tag: tags move, and the only check is a label that anyone who can push can set.
  - A registry lookup at build or refresh time: needs the network at build time, and trusts a tag again.
  - Publishing from a developer machine: the owner chose the release workflow only.
  - Letting the workflow commit the pin: needs `contents: write`, which the owner did not grant.
- **Amended (#112, D-512):** on macOS the pull goes into emu's image cache through emu's registry client (D-510), not
  `docker pull`, and the fallback build runs in a build VM, its image checked and tagged in that cache.
- **Amended (#213, D-528):** a release publishes its images before it is tagged. The workflow also runs by hand on
  `main`, where it pushes `:assets-<digest>` only. The owner commits the lines and tags that commit, so a release's
  tagged commit holds its own pins, and `release-binaries.yml` refuses a tag that does not.
- **Amended (#240, D-556):** `go run ./ci/image-assets`, `image.pin` and the published label stay the digest of the
  embedded image/ files. A local build (`emu build base --local`, or any `emu build` while an agent CLI override is
  active) labels its image with the digest of the image/ tree it was built from, the override's `image/clis` included.
  With an override no line of `image.pin` matches, so `emu build` builds locally and says why.

### The helper images are published and pinned by the same workflow and format, one image.pin line each (#323) {#D-163}

- **Decision (implementer; extends D-162):** the release workflow also publishes the three helper images, and
  `image.pin` holds one line per image.
  - `.github/workflows/release-image.yml` publishes `emu-keyproxy`, `emu-mcpgw` and `emu-goproxy`, one matrix job
    each, to `ghcr.io/<owner>/<name>` for linux/amd64 and linux/arm64. Each is built from the same Dockerfile and
    sources `emu build base --local` uses, labelled `emu=1` and `emu.assets=<digest>`, and tagged `:<version>` and
    `:assets-<digest>`.
  - A helper's digest is the hash of its build inputs, the one in its local tag (`emu-keyproxy:<digest>`).
    `go run ./ci/image-assets IMAGE` prints it.
  - `image.pin` keeps D-162's line format, `<asset digest> <repository>@sha256:<manifest digest>`, and holds up to
    four lines, one per image name. The name is the repository's last path component; the session image is `emu`.
  - `emu build base`, `all` and `refresh` pull a helper by its line's digest when the first field matches the
    binary's digest for that image. They refuse it unless its `emu.assets` label matches, and tag it as the local
    build would, so `emu up` finds it. With `--local`, or with no line for the binary's sources, they build it
    locally. `refresh` touches a helper only when its tag is missing.
  - `$EMU_REGISTRY` still names the session image's repository. A helper is read from a sibling repository under the
    same parent path, with its own name.
- **Reason:** this extends D-162's "no `docker build` on first run" to the helpers. Each image already carries its
  asset digest, so the one `emu.assets` check decides every image. The local build stays the fallback for a source
  tree that changed since the last release.
- **Consequence:** a release run prints four lines, one per matrix job's summary. The owner replaces each image's line
  in `image.pin` and commits it on main. An image published for sources that later change is not pulled. A helper
  image whose digest differs from the binary's is refused and never tagged.
- **Rejected:** a second pin file or format for the helpers (D-162's line carries everything); one digest for all four
  images (they change independently: a keyproxy edit must not invalidate the session image's pin).
- **Amended (#112, D-512):** on macOS `emu build` pulls a pinned helper into emu's image cache and tags it there, and
  builds an unpinned one in a build VM; `emu up` starts the proxy VM, which loads them from that cache.
- **Amended (#111):** Docker in a session added no helper image. The sidecar and self-check images of the Docker
  design (docs/design/docker-tests.md, section 8, decision 10) were not built: the rootless engine is part of the
  Linux guest image, which has its own pin (`linux-image.pin`, D-390, D-394), and the engine's start check uses a
  container made of the guest's own tools (D-472).

### The workspace push shares one ssh connection per login and runs the root installs beside the agent's steps (#307) {#D-164}

- **Decision (implementer; the issue's open question, #202 argued from the code):** the push into the VM reuses one ssh
  connection per login and runs the root-owned installs in parallel with the agent's steps.
  - Shared connection: all of `workspace.in`'s ssh calls for one login use one OpenSSH connection (`ControlMaster=auto`,
    `ControlPersist=60`). Each login gets its own control socket in a 0700 directory under `$EMU_TMP`, kind `vm-ssh`.
    The login's first call opens it. `workspace.in` closes it (`ssh -O exit`) before it returns, so before the tool
    starts.
  - The admin's and the agent's calls never share a connection. A socket belongs to one login, and only that login's
    calls name it.
  - Every step still runs its own `ssh`, with its own command, stdin, exit status, span and failure message.
  - Two lanes: the steps that install a root-owned path under `/private/var` through the admin's sudo
    (`github.context.in`, `hooks`, `precheck`, `mcp.file`) run concurrently with the agent's `tar.repo`, `tar.home`,
    `clone.ensure`, `include`, `context`, `home-seed`, `siblings`, `login` and `env`. The first failure ends the other
    lane and is the error returned.
  - Unchanged: the self-check, the tunnel, the tool's ssh, the export's calls and the xcrun warm-up each keep their
    own connection. The control options replace `ControlMaster=no` and `ControlPath=none` only for the push calls.
  - A socket path ssh could not bind or would expand (over 86 bytes, or containing `%`, `$`, `~`, `"` or `\`) gets
    no sharing; those calls open their own connections.
- **Reason:** connecting was most of the cost of each small call, and the root installs waited for no reason.
  - Each small call spent about 0.2 s of its 0.23 s on connect, key exchange and authentication. `seeded?` took
    227 ms alone and 43 ms on a shared connection; `env` took 335 ms and 48 ms.
  - The root installs, 1.3 s of a 7.7 s push, waited behind `tar.home`, though they read only their own stdin and
    write only their own path.
  - `workspace.in` went from 7.7 s to 3.2 s at p50 and from 9.2 s to 3.9 s at p90 (20 warm runs, quiet box).
- **Why #202 holds:** nothing runs under another login or with other rights.
  - A command on a shared connection runs as the login that opened it, through that login's shell and startup files,
    exactly as on its own connection. The admin's refreshScripts still start `/bin/bash --noprofile --norc` under
    `env -i` as `agent`, and the root installs are the same sudo commands.
  - The agent's startup files, restored by `home.tar`, run at each of its sessions as before and decide nothing emu
    trusts.
  - Only the host account that holds both keys can reach the sockets. The connections close before the tool or any
    agent process starts.
  - The root installs write `/private/var/emu-context`, `emu-hooks`, `emu-precheck` and the MCP files, which the agent
    cannot write. So their order relative to the agent's extraction changes nothing either side can see. Nothing is
    pushed before the self-check passes.
- **Consequence:**
  - The order of ssh calls across the two lanes is not fixed. Tests assert only that every install precedes the tool.
  - A connection left open by a killed `emu` exits after 60 s with no command.
  - With a long `$EMU_TMP` path the push is as slow as before.
  - `session.start` itself did not get shorter (p50 26.7 s to 27.1 s). The step after the push, `buildsize.warn`, ends
    about 0.1 s (p50) after the xcrun warm-up's `xcrun -f git` in the guest. That call takes 17.4 s from its start
    however early the workspace is ready (#312), so the saving shows there only once that is fixed.
- **Rejected:**
  - One staged tar and one script per login: each step's own message and span would be lost, and the script would
    hold the #202 split in shell.
  - Merging the context's or the login's two calls: a failure could no longer say which half failed.
  - Compressing the pre-check helper (7.6 MB to 4.5 MB): saves about 0.2 s and adds a decompressor to root's `tar`.

### A trial golden is built and used by name, and never becomes the default or gets pruned (#329) {#D-165}

- **Decision (owner delegated the design):** a trial golden is a VM image built under its own name, for testing,
  that sessions use only when asked.
  - `emu vm golden provision --trial NAME` builds `vm_dir/trial-NAME.bundle` instead of publishing
    `golden-<time>-<digest>.bundle`. It publishes no golden and prunes none. An existing golden with the same inputs
    does not stop it.
  - A trial's name never matches the golden pattern. So it is never `newest` (the golden every session clones), and
    no provision deletes it.
  - `emu run --golden NAME` makes one macOS VM session clone that trial. Every other session still clones the newest
    golden. The container route refuses `--golden`.
  - `emu vm golden rm NAME` deletes a trial, or an older golden by its bundle name, with the files beside it. It
    refuses the newest golden and any bundle whose lock is held.
  - `emu vm golden ls` lists trials after the goldens.
  - `NAME` is lower-case letters, digits and hyphens, at most 31 characters, so it is one safe path element.
- **Reason:** a normal provision publishes the new image as the newest golden and prunes the older ones. An experiment
  with Xcode, a runtime or a `vm_tools` pin would replace the working golden, and undoing it costs a 47 GB
  re-provision. A trial is a different kind of name, not a flag on a golden, so `goldens()`, `newest` and `prune` stay
  unchanged and the default path cannot reach a trial by mistake.
- **Consequence:** `--golden` is not a policy key; a trial is for one run. `emu vm doctor` and the recovery boot of a
  leftover clone still use the newest golden. A trial keeps its own `.macos`, `.trees` and session-identity files
  beside it, as a golden does, so `--golden` passes the same identity check.
- **Rejected:**
  - `--name NAME --no-publish` (the issue's example): `--name` alone has no meaning, and two flags would be needed for
    one behaviour.
  - An `EMU_GOLDEN` environment variable: invisible, with no help or completion.
  - Letting `emu run --golden` name a published golden: a session could start in one that the next provision deletes.

### Each macOS guest filters its own inbound traffic; the docs claim only what that does (#349) {#D-166}

- **Decision (owner decision 9a, design 5.7; completes the conditional filter of D-043):** each macOS guest runs a
  packet filter (pf) that drops inbound traffic from anywhere but the host.
  - The golden provisioning step `provision.sh guest-pf` writes `/etc/emu/guest-pf.conf` and a LaunchDaemon. At every
    boot the daemon loads the rules into the guest's pf anchor `com.apple/100.EmuGuest`.
  - The rules pass loopback and inbound IPv4 from the host `192.168.64.1`, and drop every other inbound packet.
  - `guest-pf-load` writes the root-owned record `/var/run/emu-guest-pf` only once the anchor holds the rules and pf
    is enabled. `agent.sh check` reads that record, so `emu vm doctor` reports whether the filter is loaded.
  - `TestVMGuestToGuestBlocked` fails when one guest reaches a listener in the other.
  - `docs/apple.md` states what the filter does, and that its effect between two live guests is asserted by that test,
    not yet run on a host.
  - The help and docs for the vm-pf sudoers rule name its four commands, including the read-only `neighbours`.
- **Reason:** the host's vm-pf anchor may not see guest-to-guest traffic, which crosses the bridge at layer 2. The
  test that D-043 promised before building the filter only logged its result. Only the receiving guest's root can lift
  its own filter, and that root is not the attacker; the host stays untouched.
- **Consequence:** a golden provisioned before this step has no filter, and fails `emu vm doctor`'s guest checks until
  a new golden is provisioned. A guest compromised to root opens only itself. The rules were not loaded or run when
  written.
- **Rejected:** `net.link.bridge.pfil_member=1` (host-wide; affects other bridges); accepting the exposure (agents'
  listening services stay reachable from the other session).
- **Amended (#410):** the session's self-check, which already runs over the admin's login, reads the same record and
  rules file. It refuses the session when the filter is not loaded (an old golden, or a daemon that failed this boot).
  This adds no round trip and no guest-side change. A golden provisioned before the filter fails every session until
  `emu vm golden provision`, as it fails doctor.
- **Amended (#410, first real boot):** every boot of a golden clone waits for the filter to load before it uses ssh.
  - Why: the daemon finishes after sshd already answers. The filter keeps state only for connections whose first packet
    it saw. So a long-lived ssh opened before it loads (the tunnel, a shared connection, doctor's checks) loses its
    inbound packets once it loads, and a self-check run earlier could fail a healthy guest.
  - Which boots: a session, doctor's throwaway clone and a leftover clone's recovery. Each waits right after ssh first
    answers, before the identity check, the tunnel or any shared connection.
  - How long: until the guest's record reads `loaded`, for up to 2 minutes. That is twice the 60 s `emu vm doctor`
    gives the agent's desktop login, the boot step the daemon competes with.
  - Cost: the probe that proves ssh already prints the filter's state, so a guest with the filter loaded costs no
    extra ssh. Otherwise it polls once a second, each poll on its own connection cut off after 20 s, so a connection
    the load drops just retries.
  - Refusals: a golden without the rules file or the daemon's plist is refused at once with the provisioning advice. A
    recovery boot of such a clone goes on without the wait, since emu only exports from it. A daemon that records
    nothing in time is a separate refusal that names the wait.
  - No wait: provisioning's boot of a base clone and `golden create`'s first boot have no daemon. The self-check keeps
    its read.

### Stash entries and tag-only commits are unimported work and are exported (#361) {#D-167}

- **Decision:** work kept only in a stash or a tag counts as unimported, and the export carries it.
  - The status probe also walks every tag and every `refs/stash` reflog entry.
  - Export bundles each stash entry as a temporary branch `emu-stash/<n>` (`<n>` counts from the newest), and each tag
    whose commit no branch holds as `emu-tag/<name>`. It then deletes these from the workspace.
  - Import stores them like any branch under `refs/agent/<slug>/`. Until imported, they show as unimported work, and
    `emu rm`, `emu gc --delete`, `emu run --fresh` and `emu clean` refuse without `--force`.
- **Reason:** `git stash` is a common agent step. A session that ends before `git stash pop` leaves a clean work tree,
  with its work in `refs/stash`, which neither the probe nor the bundle read. Counting it without exporting it would
  make the count impossible to clear.
- **Consequence:** a tag whose commit a branch holds adds nothing to the bundle. A tag naming no commit, or whose name
  is not a valid branch name, is neither counted nor bundled. A stash entry's commit count includes the index and
  untracked-file commits git makes for it.
- **Rejected:** reporting stash entries as `Dirty` only (nothing would clear it, and the work could not be imported);
  bundling `--tags` and `refs/stash` as they are (the importer fetches only `refs/heads/*`, and keeps one ref per name).

### `task_status` and `task_result` can wait, and the status carries times (#379) {#D-168}

- **Decision:** `task_status` and `task_result` can block until the task finishes, and the status reports when things
  happened.
  - Both take an optional `wait_seconds`: a whole number of seconds, sent as a string like every argument. The call
    blocks until the task is no longer `running` or the time is up, then answers with the task's current state.
  - Default 0 (no wait), capped at 120. Anything other than a whole number 0 or more refuses the call. While waiting,
    the server reads the task's record every 250 ms.
  - `StatusDoc` carries three times: `started_at` (when emu opened the task); `updated_at` (the record's last change of
    state; null for a task never started); and `deadline_at` (the running session's start plus its `--timeout`; null
    unless the task runs and its session has started). The runner records the deadline when the session starts.
- **Reason:** the host profile gives the agent no shell, so no `sleep`. Without a wait it polled, one model turn and one
  round trip per look, and could not tell a new running task from an old one.
- **Consequence:** a wait holds its connection (which serves one call at a time) for at most 120 s; the host agent
  calls again for a longer wait. There are still seven tools. `emu task status --json` carries the same times.
- **Rejected:** a new `task_wait` tool (a second tool to learn for the same answer, and the allow-lists and docs that
  count tools would change); MCP progress or resource notifications (the front end forwards bytes, and not all host
  tools act on them); a wait with no cap (a stuck call with no way out).
- **Amended (#39):** an eighth tool, `task_list`, lists the repo's tasks and carries the wait on several tasks, with the
  same `wait_seconds`, cap and poll (D-190). The single-task wait stays on `task_status` and `task_result`.
- **Amended (#40):** the wait also waits out `queued` (D-192): it ends when the task is neither queued nor running.

### `emu reap` looks only where a file says something may exist (#396) {#D-169}

- **Decision:** `emu reap` (the cleanup job for expired sessions) starts no docker or sudo command unless an
  owner-readable file says an emu process may have made something for it to clean up.
  - Container route marker: `$EMU_STATE/reap/active`. Before an emu process creates a helper, session or verify
    container, a session network or a verify stage, it opens this file and takes a shared `flock`. It holds the lock
    until it exits.
  - Clearing the marker: a reap run takes the lock exclusively, without waiting, before its first listing. It removes
    the file only if all of these hold: it got the lock; `docker ps`, the sidecar list, the network list and the verify
    stages all came back empty; and a run first saw the file unheld at least a minute ago (`startGrace`). It records
    that time in `$EMU_STATE/reap/quiet`. A process that marks itself in between restarts the count.
  - Hung Docker: reap checks that Docker answers before taking the lock. A run that holds the lock for a minute ends
    its process, which releases the lock and keeps the file. So a hung Docker cannot make every session start wait out
    `reapWait`.
  - VM route marker: `$EMU_STATE/vm/pf.loaded`. `pfCtl.up` writes it under the pf lock before `vm-pf up` runs. A
    successful `down`, or a `check` that found nothing loaded, removes it under the same lock. vm-pf's root-owned
    `/var/run/emu-vm-pf.token`, which an unprivileged `stat` can see, counts as the same signal.
  - Daily sweep: each route also looks once a day without a marker (`$EMU_STATE/reap/swept`,
    `$EMU_STATE/vm/pf.checked`). The container route counts the day as done only when Docker answered and every
    listing succeeded.
  - `emu reap` loads its config without writing the embedded assets (`config.LoadLocations`).
- **Reason:** the LaunchAgent starts `emu reap` 8,640 times a day on a mostly idle machine. Each run started at least
  four docker clients, and on the VM route `sudo -n vm-pf check`, a root script of about eleven child processes. One
  container-route run on an idle host took 0.12 s of CPU, about 17 CPU-minutes a day (#396, #256).
- **Consequence:**
  - The interval stays 10 seconds (D-013).
  - Whatever creates an object with the `emu.deadline` label must first call `markReapable` (`reapable` wraps a docker
    command that does). A process that cannot make the marker creates nothing and says so.
  - When in doubt, reap looks: a marker that is unreadable, or whose absence cannot be confirmed, makes a run look, and
    a Docker that does not answer keeps the marker.
  - The first run after an upgrade has no daily stamp, so it looks. If it finds an object made by an emu without
    markers, it creates the marker itself. The same applies when someone deleted the marker.
  - A session container that has ended but still shows in `docker ps -a` is not work.
  - The exclusive lock is held across the listings, so a process that starts meanwhile waits for the run to decide. If
    the run removed the file, the process sees the path no longer names the file it locked, and makes a new one before
    creating anything.
  - A docker client left behind by a killed emu run can still be creating its container when the lock goes. The quiet
    minute covers it, as `startGrace` does for the watcher (D-014).
  - `vm-pf` is unchanged, so an installed copy needs no `emu vm install` for this.
- **Rejected:**
  - A marker written at session start and released, cleared under the same short lock: a reap that lists after the
    release but before the container exists clears the marker, and the container goes unwatched.
  - Clearing on time alone, after so many quiet minutes: a session that plans for longer than that (an image build,
    for instance) creates its container unmarked.
  - Marking every `emu` command: `emu ls` and `emu task status` would keep the reaper busy for a minute after each.
  - Changing `vm-pf` to leave a readable state file: the root-owned copy would need `emu vm install` again, while the
    owner-readable marker under the pf lock needs no root change.

### A VM session measures build output at its end, not at its start (#403) {#D-170}

- **Decision:** on the macOS VM route, the build-output measurement from D-069 runs at the start of the export, before
  `cleanCommand` removes the build output. It keeps the same `wsscript.SizeScript`, `--max-build` limit, warning
  wording and capped `guest.output`; its `buildsize.warn` span moves to the `export` stage. A failed or over-cap
  measurement prints one `cannot measure build output` line, and the export goes on. At session start this route now
  gives the container route's `--max-build` warning, over `Driver.Size`: the HOME caches in `home.tar`.
- **Reason:** at start, the clone was just restored from a store that never holds build output (the export runs
  `clean` before `repo.tar`). A measurement there sees an empty tree and cannot warn, yet it held up the start by 4 to
  10 s (p50 10.9 s, 31 % of `session.start`). D-069's "the one cheap moment" is the end of the session, while the
  output exists.
- **Rejected:** keeping the start measurement for `--include` and tracked paths (rare, not worth the wait).
- **Consequence:** a 6 GB `DerivedData` left by the tool warns at session end. The tool's first `git` may now pay the
  rest of the xcrun-cache wait itself, which `buildsize.warn` absorbed when it ran at start (`xcrun.warm` takes about
  17.8 s, #312). The export gains one guest `ssh` (the size script), run before the export itself.

### The review analysis of a branch is kept under `$EMU_STATE` and keyed by everything it depends on (#400) {#D-171}

- **Decision (implementer, on #400):** emu caches each branch's review analysis on disk, keyed by every input it
  reads.
  - What is cached: `readBranchFrom`'s result (verdict, touched paths, hidden-character and large-file lists, secret
    findings, commit count, diff stat), in `$EMU_STATE/analysis/<slug>.gob`.
  - Who uses it: `emu review`, `emu review --task`, `emu import` (also for the `ImportDoc` built after the refs are
    written) and `TaskReport`. `emu land` does not: its confirmation is the last gate and is always computed fresh.
  - The key is a SHA-256 over: the branch tip; the merge base (or the empty tree); `accept_risky_paths`,
    `block_paths` and the context paths (not `--accept-risky`, `MaxNewBytes` or `Override`); `analysisVersion`; a
    digest of the rule list and `executablePaths`; `maxRawLen`, `maxRawEntries` and `largeBlobBytes`; the emu binary
    (path, size, mtime); emu's gitleaks config; the gitleaks binary (path, size, mtime, `gitleaks version`); the git
    binary; the repo's `git config --list -z`; and the git-relevant environment (`analysisEnv`).
  - If any part of the key cannot be read (gitleaks missing), the cache is off for that run.
  - A result is stored only when every part was read. A failed or skipped scan, or a failed count or stat, is not
    stored. The commit count is `rev-list --count` of the range assessed, so the key determines it.
- **Reason:** the analysis costs about ten git processes and a gitleaks run per branch. It repeated for every branch on
  every review and import (twice per import with `--json`), though the answer cannot change while the inputs do not.
  The analysis feeds the import gate, so a stale hit could let through or refuse the wrong thing. That is why the key
  covers every input the code reads, not just the tip.
- **Consequence:**
  - The file is derived data, written whole through `config.WriteAtomic`, and capped at 16 MiB of entries (this run's
    first, then most recently used). An entry unused for 30 days or over 1 MiB is dropped. The file is deleted with
    the workspace's records and discarded when `analysisVersion` changes.
  - `analysisVersion` must be raised when code the key cannot see changes a branch's report: the mode rules' match
    functions, `assessHistory`, or the parsing of the scanner's report. Rule patterns, policy, caps and binaries are
    already in the key.
  - Not in the key: the host's work-tree `.gitattributes` (it can change only the binary marking in the diff stat
    text), and `refs/replace`, grafts and shallow files (owner-written; a bundle writes only `refs/agent/*`).
- **Rejected:**
  - Keying on tip, merge base, policy and emu version alone: misses the host config, caps, risk rules and scanner
    version the analysis reads, so a hit could be stale.
  - JSON for the file: a path is arbitrary bytes, and JSON would rewrite one that is not UTF-8, so a hit would differ
    from a fresh analysis.
  - Keying on `HEAD`'s tip: every host commit would drop every entry, and the analysis reads the merge base.
  - Caching `emu land`'s read: it is the one gate whose result the owner confirms.
- **Amended:** every diff and log that compares commits or trees passes `--ignore-submodules=none`: `.gitmodules` is
  not in the key, and git would otherwise leave an ignored submodule out. `analysisVersion` and the landed, held and
  patch-id cache versions are raised.

### A VM session warns when the stored HOME is large, above `--max-home` (#376) {#D-172}

- **Decision:** on the macOS VM route, after the export stores `home.tar`, a session prints one `warning:` line when
  the file is larger than `--max-home`.
  - The limit: policy `max_home`, default `1g`; `0` turns it off.
  - The warning gives the size, the limit, the cost of about 7 s per GiB per session, and `emu clean --caches`.
  - The flag and key work like `--max-build`: same naming, parsing (`m`/`g`/`t`; a bare number is MiB) and order
    (flag over repo table over global over default), shown by `emu policy show` and written by `emu policy init`. The
    one difference: `0` is accepted and means off.
  - The size is a stat of the stored file; the guest is not asked. The warning never fails or delays the export.
  - The container route has no equivalent: its HOME is a Docker volume, and reading its size at session end would
    need a docker call.
- **Reason:** a 5 GiB HOME was measured (docs/measurements/session-start-baseline.md): about 32 s more at the start push and about
  15 to 16 s more at the end, so about 7 to 8 s per GiB per session. `home.tar` is stored whole and uncompressed. 1 GiB
  is the whole-GiB size that adds about 10 s per session.
- **Consequence:** the default is a starting point from one incompressible file on one machine, not a tuned value. A
  HOME of many small files, and the container route, are unmeasured. There is no `exclude_from_home_tar` key.
  *Amended (#422):* the policy key `home_exclude` and a built-in exclusion leave directories out (D-178); by default
  no language cache is excluded. The warning states a range, about 7 to 29 s per GiB (a few large files versus many
  small ones: D-178's measurement), and names `home_exclude` beside `emu clean --caches`.
- **Rejected:** failing or refusing a session above the limit (advisory only); measuring in the guest (an extra call
  for a number the host already has); changing what `home.tar` holds by default (a separate decision).

### The landed cache has a file version, and `emu rm` deletes it (#408) {#D-173}

- **Decision (implementer, on #408):** `$EMU_STATE/landed/<slug>.json` is `{"version": N, "answers": {...}}`.
  - A file of another version (such as an older bare answers map with no version) reads as an empty cache and is
    replaced on the next write.
  - A change to the rule that produces the answers (D-158's check, with merge drivers off, #337) bumps the version.
  - `emu rm` of a repo's last workspace deletes the file with the repo's other derived data. This amends D-158's
    "`emu rm` keeps it".
- **Reason:** an answer depends on two commits and on the rule. Without a version, answers from an older rule stay
  until their pair is dropped. The file holds only derived data, rebuilt in seconds, so keeping one per slug ever used
  has no value once the repo is gone.
- **Consequence:** the first run after an upgrade recomputes every pair once. Nothing else reads the file.
- **Rejected:** keying each pair by the rule's version (leaves dead entries to drop one by one); keeping the file for
  a removed repo (one more file per slug ever used).

### Import refuses a thin pack and bounds what it reads of the bundle (#412) {#D-174}

- **Decision:** `emu import` checks that a bundle is self-contained before fetching it, and caps what it reads.
  - Before `git fetch`, it indexes the bundle's pack alone in an empty scratch repository next to the bundle. A pack
    that does not index there is refused, and nothing is kept. That covers a thin pack (whose deltas build on objects
    outside it) and a damaged one.
  - Caps: `git bundle verify` is read through `repo.GitCapped` (8 MiB). The per-branch subject list printed after an
    import is cut to branch names and ids past 1 MiB. A `git cat-file` line is read up to 64 KiB. A range with more
    than 100,000 new blobs over 50 MiB is refused.
  - The hidden-character report shows the paths themselves. The tab git appends to a `+++` header name and its
    C-quoting are undone, and the diff prefixes are set explicitly so a host's `diff.noprefix` cannot change the
    header.
- **Reason:** `git fetch` completes a thin pack with the host's objects. So a bundle of kilobytes can make the host
  write as much as the repository holds, which `sys.ImportBudget` (about the bundle's size) does not count. The export
  script makes packs that are not thin, so honest bundles, incremental ones included, are unaffected.
- **Consequence:** each import makes one more pass over the pack (index-pack of the pack alone). A bundle made by plain
  `git bundle create` from a range is thin and does not import; emu's export never makes one.
- **Rejected:** counting the pack's bytes after the fetch (the disk is already written); capping the large-file list at
  its largest entries (the report's "and N more" would then be wrong).

### The landing's own status checks run the host's clean filters, an accepted read-only limit (#408) {#D-175}

- **Decision (owner, on #408):** `emu land`'s read-only checks of the host tree keep the host's git filters on.
  - The checks: `git status` before a landing, the `git diff` of a rerun's completeness check, and the final
    `git status` of an undo.
  - The remaining exposure: a filter your git config defines runs its `clean` command over the landed files, which the
    session chose, while `emu land` runs. It only reads them.
  - Every command that writes or hashes a landed file keeps the filters off (`merge`, `read-tree -u`,
    `checkout-index`, `hash-object`).
- **Reason:** once a landing is in the work tree, your next plain `git status` runs the same filters over the same
  files. Turning them off in the landing's checks removes no exposure that outlasts the landing. And turning them off
  makes files your checkout smudged (git-lfs) read as modified, which refuses every landing there and reports a false
  "still differs" after an undo.
- **Consequence:** a repo whose tracked files carry a filter lands as before. A filter that never exits or writes
  elsewhere still runs during the check; for that filter, the check is not read-only.
- **Rejected:**
  - Filters off in all three checks: refuses landings in git-lfs repos.
  - Filters off only after the session's `.gitattributes` takes effect: the same false positives from the second step
    of a series on.
  - Comparing only the landed paths with filters off: leaves unchecked a session `.gitattributes` that selects a
    filter for an existing host file.
- **Also closed (#408): `branchDoc`'s three git calls per branch.** On an analysis-cache hit (D-171), `emu review
  --json` costs three short git calls per branch (`reviewRange`'s base, `diff --numstat`, `log`). Caching them would
  widen the cache's format for no measured gain, so they stay.

### `emu outbox --file` writes a sending mark first and asks about a draft whose send was interrupted (#415) {#D-176}

- **Decision (owner, on #415):** `--file` records that a send is in progress, so an interrupted send is caught on the
  next run instead of sent twice.
  - Before gh runs, `--file` saves `sending:<checksum>` (value: the start time) in the filed record, synced to disk.
    When gh answers, the same save replaces it with the filed entry. A gh failure removes it, except when the call was
    cancelled, which may have reached GitHub.
  - A later `--file` that finds the mark but no filed entry warns that the earlier send may have created an issue, and
    names the target's issue list as the place to check. It asks: send again / mark filed / skip, defaulting to skip.
  - Without a terminal, or with `--no-input`, the draft is held and the command exits non-zero, even with `--yes`: no
    existing flag answers this question.
  - `emu outbox` and `--json` show the draft as `ready`, with the interrupted send in `detail`. No new JSON key.
  - `--file` reads the record under the lock for the refusal text, and says it is waiting when another `--file` holds
    the lock.
- **Compatibility:** the record stays one JSON object of strings. A mark is an extra key (hex checksums never start with
  `sending:`). An older emu reads and rewrites the file ignoring it, and this emu reads an older file as having no
  marks. An older emu writes no marks, so a kill while it runs is not covered.
- **Reason:** without the mark, a kill after gh creates the issue but before the record is saved sends the same draft
  again on the next run.
- **Rejected:** a hard block until cleared by hand (strands unattended use); documenting the gap (a duplicate stays
  possible); a try-lock that refuses a second `--file` (the existing lock waits, as `emu mcp file` does, so emu states
  the wait instead).
- **Amended (#325):** a gh failure keeps the mark of a `close` draft with a comment: gh posts the comment and then
  closes, so the comment may be there.

### `owner_step` marks the branch-level import, verify and land; an `oom` end names the cap it applied (#420) {#D-177}

- **Decision:** two changes.
  - (1) `owner_step` keeps its one definition: a step that no tool of the host agent's surface runs. That surface is
    `task_start`, `task_status`, `task_result`, `task_cancel`, `task_review`, `task_send` and `task_land_request`.
    - So the `import`, `verify` and `land` actions in every `allowed_actions` list carry `"owner_step": true`, and
      `review` does not (`task_review` runs it). The lists are: a branch's (in `emu ls`, `emu review`, `emu import`,
      `emu verify` and a task's `branches`), the repo's own and a task's, and the workspace list's `import`.
    - Text output that lists next steps says so (`next (import, the owner's step at a terminal): ...`). A report's
      `Review:` and `Land:` lines print only the command.
    - `task_land_request` returns its own `owner_step` object, built outside `allowed_actions`, so nothing is wrapped
      twice.
  - (2) A task whose session ended `oom` always names the memory cap the backend applied: `the memory cap of 8g (mem)`
    when `mem` is set, `the default memory cap of 8g (mem)` when it is not (the route's default applies). No JSON field
    carries it.
    - The container driver records the size it passed as `--memory` beside the reason (`SessionNotes.EndOOM`), and
      `emu` hands it to the task runner through `RunOptions.OOMCap`.
    - The macOS VM route never ends a session as `oom`, so it has nothing to carry.
- **Compatibility:** the mark is an optional key, absent when false, so a reader that ignores it is unaffected. The
  `oom` detail is text written once, at the end of the session, and no record is reread to build it. So an older record
  keeps its text, and an `oom` end with no cap carried (an older or other backend) reads as before: `the memory cap of
  <mem> (mem)` or `the memory cap (mem)`.
- **Reason:** marking only some branch-level actions would leave the same `import` marked in a task's result and
  unmarked per branch. The owner chose to apply the field's definition as written.
- **Rejected:** marking all four branch actions (contradicts the definition: `task_review` runs review); marking only
  `land` (import stays inconsistent); leaving the marks as they were; a new JSON field for the cap (the other limits are
  text only); recomputing the default inside the task package (it could drift from what the driver applied).

### `home_exclude` leaves directories out of the VM's stored `home.tar`; the Photos library is always left out (#422) {#D-178}

- **Decision (owner, on #422):** two ways to keep directories out of the stored HOME.
  - (1) Policy key `home_exclude`: a list of HOME-relative directories that the macOS VM route leaves out of
    `home.tar` when the session's end writes it.
    - Set globally or in a `[repo]` table. The table's list replaces the global one; `[]` lists none. Empty by
      default.
    - The guest's tar gets the list as arguments (`--exclude "^dir"`, anchored at HOME), so the bytes never cross ssh
      and a name with a space needs no quoting.
    - The directory stays in the running guest; it is just not stored or pushed into the next guest. If an earlier
      `home.tar` holds it, it is restored, then left out of the export, so it leaves the store at that session's end.
      Removing the key does not restore it; the directory fills again as sessions use it.
    - The container route has no `home.tar` and ignores the key silently (`emu policy show` prints `(macOS VM route
      only)`).
  - (2) A built-in list, always on and not switched off by any key value, is left out the same way:
    `Pictures/Photos Library.photoslibrary`.
    - A fresh macOS 27.2.1 base's agent HOME holds it, with a Spotlight index that contains a sparse file, which the
      store's reader refuses (`checkEntry`). Without the exclusion every session end prints `warning: cannot measure
      build output of <slug>: .../home.tar: sparse entry … refused`, and `emu clean --caches` refuses the same.
    - The reader's guard stays strict.
    - Nothing else is built in: no other entry is shown to be system-generated, per-user, recreated on demand and of
      no use to a session.
- **Validation:** an entry must be a literal, clean, HOME-relative path.
  - Not allowed: an empty string, an absolute path, `~`, `..`, control characters, or glob characters
    (`* ? [ ] \ ^ $`, which the guest's tar would read as a pattern).
  - It may not be, contain or lie inside (case-insensitively) a path emu reads or places in HOME: the outbox, the
    handoff note, `work`, `.emu`, `Library`, the files homewatch reports (shell startup files, `.gitconfig`,
    `.config/git`, `.mcp.json`, the tools' settings, hooks, commands, agents, skills and instructions, so `.claude`,
    `.codex` and `.gemini` themselves) and the logins' links.
  - `home_seed` destinations are not cross-checked: a seeded file is placed again at every start.
- **Reason:** caches can be costly to carry. Many small files cost about 29 s per GB of `home.tar` at session start
  (about 50 000 files of 20 KiB, 1.03 GB: `tar.home` 29 to 31 s against 1.4 s without them) and nothing measurable at
  the end. One large file costs 7 to 8 s per GB, start and end together (docs/measurements/session-start-baseline.md). An owner
  whose caches are not worth that can leave them out per repo. The host does not rely on the guest honouring the list:
  `checkEntry` still refuses sparse and oversized entries in whatever `home.tar` arrives.
- **Consequence:**
  - `emu clean --caches` and the `--max-home` warning read the stored tar, so they see nothing of a left-out directory.
  - A recovery export applies the repo's policy list too.
  - The guest script is `session_guest.go`'s `homeTarScript`, a host-side string passed over ssh, not `provision.sh`
    or `agent.sh`. So the golden's digest does not change and no re-provision is needed.
  - A `home.tar` already stored with the Photos library loses it at the next export.
- **Rejected:**
  - Excluding language cache directories by default: every session would start with cold caches and download again
    through the registry proxy.
  - No key at all.
  - Making the readers skip sparse entries: the guard is there against a tar that expands hugely.
  - Glob patterns for the key: a literal directory means the same thing to the guest's tar and to the validation.
  - A user switch for the built-in list.

### A release attaches a macOS arm64 tarball with a checksum and an attestation (#7) {#D-179}

- **Decision:** pushing a `v*` tag runs `.github/workflows/release-binaries.yml` on a hosted arm64 macOS runner. It
  runs `just bins`, packs `emu`, `emu-vm`, `emu-confirm`, `emu-keyproxy`, `emu-mcpgw`, `emu-taskctl` and the three
  `emu-precheck-*` helpers with LICENSE, README and an `INSTALL.txt` into `emu_VERSION_darwin_arm64.tar.gz`, and
  attaches it with a SHA-256 file and a build provenance attestation to the GitHub release (created if missing).
  - **Signing:** the justfile signs with `EMU_SIGN_IDENTITY`, ad hoc (`-`) when unset. With a Developer ID identity it
    adds the hardened runtime and a secure timestamp, and `emu-vm` keeps its virtualization entitlement. The workflow
    imports the certificate and notarizes the binaries only when its secrets (`DEVELOPER_ID_CERT_P12_BASE64`,
    `DEVELOPER_ID_CERT_PASSWORD`, `NOTARY_KEY_BASE64`, `NOTARY_KEY_ID`, `NOTARY_ISSUER_ID`) exist.
  - **Order:** `bin/emu` is signed before the pre-check helpers are built, because each helper embeds the SHA-256 of
    `bin/emu` and emu checks it before mounting one.
  - **Testing:** a pull request that touches the workflow, the justfile or `vm/` builds the tarball without publishing
    it.
- **Reason:** the session image already has a release workflow; users on macOS also need the host binaries without
  installing Go and Xcode. A hosted runner is free for a public repo.
- **Consequence:**
  - The tarball installs with `emu install` (D-180).
  - The certificate and notarization steps are untested until the secrets exist.
  - Not decided: whether Developer ID signing works with the virtualization entitlement without a provisioning
    profile (believed, not verified).
- **Rejected:**
  - Building from source in a Homebrew formula: it needs Go, Swift and Xcode on every user's machine.
  - A universal or Intel build: Intel is untested.
- **Amended (#112, D-511):** the tarball no longer holds `emu-keyproxy` or `emu-mcpgw`: the macOS VM route's key
  forwarder and MCP gateway run in the proxy VM.
- **Amended (#428):** a release also has tarballs for `linux_amd64` and `linux_arm64`, and one job attaches all three
  (D-750).

### `emu install` copies the binaries and loads the reaper LaunchAgent (#10) {#D-180}

- **Decision:** `emu install [--dry-run]` copies `emu` and the eight binaries beside it from its own directory into
  `~/.local/bin`, then unloads and loads the `com.emu.reap` LaunchAgent, which runs `~/.local/bin/emu reap` every 10
  seconds and at load. `just install` builds and then runs `bin/emu install`, so there is one implementation. The
  agent's plist comes from the same `Job` code as a schedule's, with two options a schedule does not use: run at load,
  and no Background process type, so launchd does not throttle the reaper. Like a schedule it now carries a PATH (the
  one `emu install` ran with). It copies `DOCKER_HOST`, `DOCKER_CONTEXT` and the `EMU_*` variables of the shell, except
  `EMU_TRACE` and `EMU_PPROF`. It refuses on Linux and before changing anything when a binary is missing.
- **Reason:** a release tarball (D-179) has no justfile, and the reaper is what stops a session whose `emu run` died.
- **Consequence:** the list of installed files exists in Go and in `just uninstall`; a test keeps the two equal. There is
  no `emu uninstall`: `just uninstall` is the only way to remove an install, and a tarball user removes the files and
  the agent by hand.
- **Rejected:** a second plist writer in the justfile and in Go (they would drift); symlinks into the unpacked tarball
  (the reaper would depend on a directory the user may delete or that is on a volume launchd cannot read).
- **Amended (#112, D-511):** `emu-keyproxy` and `emu-mcpgw` are no longer installed. `emu install` names either when an
  earlier emu left it in `~/.local/bin` and leaves it; `just uninstall` lists and removes them after the installed
  files, and the test keeps that list equal to the installed files followed by those two.
- **Amended (#384):** the reaper's plist copies no `DOCKER_HOST` or `DOCKER_CONTEXT`: emu uses no Docker on macOS
  (D-512).
- **Amended (#428):** on Linux it copies the files a container session needs and prints how to schedule `emu reap`
  (D-750).

### Verify reaches emu's read-only registry proxy and nothing else (#15, replaces D-056's `--network none`) {#D-181}

- **Decision (owner):** the verify container runs on a network whose only other member is `emu-goproxy` (D-111,
  D-117), with the registry settings a `dev` session gets. Verify then installs from the committed lockfile, and the
  base image serves every repo.
  - **The network.** One per run, named `<verify container>-vnet`. It is internal, with the bridge's gateway isolated,
    like a session's. `emu-goproxy` is joined to it; Squid never is. So the run reaches no web proxy, no GitHub and no
    key forwarder.
  - **Its settings.** A dev session's (`GOPROXY`, `npm_config_registry` and the rest, `driver.RegistryEnv`'s list),
    plus `HEX_MIRROR=<proxy>/hex` and `RUSTUP_DIST_SERVER=<proxy>/rustup`. The repo's policy `env` wins, as in a
    session.
  - **Two more routes**, GET and HEAD only, in the same cache. Hex's repository at `/hex/`: `names`, `versions` and
    `packages/NAME` pass through uncached, and `tarballs/NAME-VERSION.tar` is cached. rustup's dist server at
    `/rustup/`: `dist/channel-rust-*.toml` (and `.sha256`, `.asc`) passes through uncached, and `dist/YYYY-MM-DD/FILE`
    is cached. Bytes pass unchanged, so Hex's registry signature and tarball checksums, and rustup's hashes, still
    check.
  - `repo.hex.pm` and `static.rust-lang.org` join `allow-goproxy.txt`. They stay on `allow-dev.txt`.
- **Reason:** with no network, a check passed only when every dependency and toolchain was in an image extension or
  vendored. Most repos have neither: a pinned Rust toolchain, a pnpm, uv or mix lock could not install. An extension
  needs a rebuild on every lockfile change, and a host `node_modules`, `.venv` or `_build` copied in with `include`
  holds macOS binaries.
- **Consequence:**
  - Verify gets nothing a session of the repo does not have: no keys, no HOME, only the policy's include paths,
    siblings and env. Branch code can still encode data in package lookups that reach the upstream registries. A dev
    session can already do the same.
  - A registry outage, or a proxy too busy to fetch, fails the run. The flag stands, and the report names the fetch
    failure (below).
  - Downloads count against the proxy's 10 GiB cache and its 8 concurrent downloads, shared with sessions. A toolchain
    or a large lock can evict cached packages, and a run can wait behind sessions (503 after 30 s).
  - Verify starts the proxy first, as `emu run` does. When the proxy cannot start or refuses to restart, the run does
    not happen and says why.
  - The run key gains the network, so a result stored by a network-less run runs again once.
- **Decision (implementer):** the network takes a /28 from a slice of the dev pool that no session class uses
  (`proxy.Pools.Verify`, the slice before the Go module proxy's). It carries the run's deadline label, so `emu reap`
  removes a leftover as it does a session's network. `emu reload` joins `emu-goproxy` back to it, never Squid.
  - **Reason:** session networks are allocated the same way, and no listener's source ACL names that slice.
  - **Rejected:** Docker's default address pools. Docker can hand out a range that overlaps emu's pools, and sessions
    could not get a network while the run lasted.
- **Decision (implementer):** a failed fetch is named apart from a test failure. `emu-goproxy` logs each request's
  client address. After a run that failed or timed out, emu counts the proxy's 5xx answers to the run's subnet since
  the run began (`docker logs --since`).
  - With any, the report adds "dependency fetch failed (N upstream errors)", and `emu review --json` carries
    `fetch_errors`.
  - The flag stands. The result is not kept: the next import runs it again, and a base result with failed fetches is
    not cached.
  - **Amended (#489):** an import that cannot run verify keeps that result, as it keeps a manual one.
  - A 404 is the registry's own answer, not a failed fetch.
  - **Reason:** the count comes from the proxy's log, which branch code does not write. The output can't be trusted to
    say which failure it was. Branch code can provoke 5xx answers, but that only costs it a rerun; it never lowers a
    flag.
  - **Rejected:** reading the command's output for network errors (the branch writes it); a per-client counter
    endpoint on the proxy (another path every client could read).
- **Decision (implementer):** git dependencies stay a documented limit. Verify gets no GitHub route, so mix `github:`
  and `git:` deps, Cargo git sources, npm git URLs and Go modules that `proxy.golang.org` lacks (the `direct` fallback)
  fail. They must be vendored or in an image extension.
  - **Reason:** GitHub is a host a branch could push to with any token it finds. With it, verify's network would be a
    session's.
- **Decision (implementer):** sessions do not get `HEX_MIRROR` or `RUSTUP_DIST_SERVER`. They keep reaching
  `repo.hex.pm` and `static.rust-lang.org` through the dev listener.
  - **Reason:** Mix also reads `HEX_MIRROR` for `mix local.hex` (`builds.hex.pm`), and Hex uses it for organizations'
    repositories. The proxy serves neither, so the direct path would break for them. Sessions gain nothing from
    rustup through the proxy, since `static.rust-lang.org` takes no uploads.
  - **Rejected:** both variables in sessions, with `hex.pm`, `repo.hex.pm` and `static.rust-lang.org` off
    `allow-dev.txt` (breaks `mix local.hex` and private Hex packages).
- **Decision (implementer):** uv keeps D-118's limit. With no mirror setting, `uv sync` against `UV_DEFAULT_INDEX`
  rewrites `uv.lock` in the run's checkout, which is thrown away. A verify command uses `uv sync`, not `--locked` or
  `--frozen`.
- **Amended (#41):** "nothing else" is the default. A repo's `verify_allow` lists hosts the run also reaches through
  emu's proxy: on the container route Squid joins the run's network (`-vhnet`) and allows those hosts to its subnet
  alone, on the macOS VM route the slot's verify listener does. GitHub stays out unless the owner lists it (D-191).
- **Amended (#111):** a `verify_docker` run on the Linux VM route also reaches the registry proxy's read-only image
  route (D-430), as its engine's mirror and its only image source (D-473). The run key gains `verify_docker` and the
  engine's sources, so an earlier result runs again once.
- **Amended (#442):** the proxy has a GitHub route, which refuses a verify run (D-711). A git dependency still fails
  there.
- **Amended (registry proxy for Hex):** sessions get `HEX_MIRROR` too, and `hex.pm`, `repo.hex.pm` and `builds.hex.pm`
  leave `allow-dev.txt`. The proxy serves what `mix local.hex` and `mix local.rebar` install. Private organizations stop
  working (D-714). `RUSTUP_DIST_SERVER` stays with the runs that reach nothing else.

### A repo's own `allow_dev` and `allow_llm` reach its container sessions alone, by per-session ACLs (#17) {#D-182}

- **Decision (owner):** `allow_dev` and `allow_llm` may also be set in a `[repo."PATH"]` table, for hosts one repo needs
  (a model hub, an advisory API, a Maven repository, a vendor's binary CDN). They reach that repo's sessions and no
  other repo's. Squid tells sessions apart by their /28, so each live session with repo hosts gets an ACL on its own
  subnet, applied with `squid -k reconfigure` rather than by recreating the proxy. This reopens D-039, which rejected
  per-repo hosts because of a reload at every start.
- **Decision (implementer):** A repo table may not list a registry host D-117 took off the dev list
  (`registry.npmjs.org`, `registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`, `crates.io`, `index.crates.io`,
  `static.crates.io`). The policy error and `emu denied --allow --repo` name D-117.
  - **Reason:** a session that reached one directly could publish there with an attacker's token, which D-117 closed.
  - **Rejected:** refusing them in the global lists too: out of this issue's scope, and the global keys are the
    owner's explicit, every-session choice.
- **Decision (implementer):** The per-session state lives in `$EMU_STATE/proxy/sessions/`, which `compose.yaml` mounts
  as a directory: `sessions.json` (each session network's subnet and hosts), `sessions.conf` (a `src` ACL, a
  `dstdomain -n` ACL on the session's own `<network>.txt` list, and an allow rule ending in the private-address ACLs, per
  session) and the lists. `squid.conf.in` includes `sessions.conf` after the held-key refusals, so a held key's
  provider API host stays refused whatever a repo lists. `FilesDigest` does not cover the directory, so `planUp` never
  sees a session start or end as an outdated proxy.
  - **Reason:** files bind-mounted one by one cannot appear or disappear while the container runs; a directory can.
    Keeping the fragment out of the digest is what lets a reconfigure replace a recreate.
  - **Rejected:** inline host lists in `sessions.conf`: the issue asks for one list per session, and long lines are
    harder to read in the container.
- **Decision (implementer):** `emu run` updates the state once the session's network exists and before anything runs on
  it, and again at the session's end, under a config lock. A starting session drops every entry whose subnet overlaps
  its own, then adds its own when it has hosts. Nothing is written and no docker call is made when neither the state
  nor `sessions.conf` changes, which covers every start and end while no session has repo hosts. A change runs
  `squid -k parse && squid -k reconfigure` in the proxy container; when that fails, `sessions.conf` is restored, the
  state is not recorded, and the session is refused.
  - **Reason:** two live networks never overlap, so an overlapping entry belongs to a session whose `emu run` died
    before its end; dropping it at the next start on that subnet is what keeps a new session from inheriting another
    repo's hosts, without a docker listing at every start. `squid -k parse` first keeps a file Squid refuses from
    reaching a reconfigure, which would stop Squid.
  - **Rejected:** pruning entries against `docker network ls` at every start: a docker call per start for a case the
    overlap rule already covers.
- **Decision (owner):** The macOS VM route does not support repo hosts yet; a follow-up issue will cover per-slot
  listeners. Until then it refuses a session that would get repo hosts (`allow_llm` on either profile, `allow_dev` on
  `dev`), naming the hosts and `emu run --force-linux`, in words. The `emu policy show` lines
  carry the hosts with source `policy [repo]`; `emu policy check HOST --repo PATH` and
  `emu denied --allow HOST --repo PATH` read and write the repo's table, the latter keeping the rest of `policy.toml`
  as written.
  - **Reason:** VM sessions reach the proxy through per-profile, per-class listeners (ports 3132-3149) on published
    host ports, so every VM session arrives from the egress network's gateway and source ACLs cannot tell them apart.
    Per-slot listeners would mean new published ports (moving the port base and the Go module proxy's port), a slot
    lease shared by the VM processes with crash recovery, and per-slot copies of every class rule; a stale lease would
    hand one repo's hosts to another repo's VM. That is not safe to build without testing it on a host, so it is left
    to the follow-up issue.
  - **Rejected:** giving VM sessions the repo hosts on their shared listener: every concurrent VM session of the
    profile and class would get them.
- **Consequence:**
  - A repo's hosts reach its container sessions without `emu reload`. Each session gets the table as it was at its
    start.
  - A rule left by a killed `emu run` stays in Squid until a session takes an overlapping subnet. No session's address
    matches it meanwhile.
  - Open risk: a reconfigure must keep live sessions' tunnels open. `TestReconfigureKeepsLiveTunnels` (integration tag)
    opens a TLS tunnel, reconfigures, and uses the tunnel again; it has not been run. Squid also closes and reopens
    its listening ports during a reconfigure, so a connection attempt at that moment may be refused.
  - Not verified: `squid -k reconfigure` returns before Squid has reread its files. The session's start check
    (`net.check`, a probe container through the proxy) runs between the reconfigure and the session's container,
    which is believed to leave Squid enough time; nothing waits for it explicitly.
  - Upgrading changes `squid.conf.in` and `compose.yaml`, so the first start after it recreates the proxy, or is
    refused while sessions are live, as for any `squid.conf.in` change.
- **Amended (#25):** the macOS VM route supports repo hosts (D-188). Each VM slot has its own listeners, and a VM
  session's hosts are allowed on its slot's listeners alone. The refusal, and its `emu run --force-linux` advice, are
  gone.
- **Amended (#123):** the reconfigure first waits, up to 15 s, until the proxy container sees every file emu just
  wrote in the sessions directory as written, and only then runs `squid -k parse && squid -k reconfigure` (D-422).
- **Amended (#127, owner):** a repo table may not list the image registry's hosts either (D-430):
  `registry-1.docker.io`, `auth.docker.io`, `production.cloudflare.docker.com`, `production.cloudfront.docker.com` and
  `docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com` (`proxy.imageHosts`, from the
  `goproxy` constants). The policy error and `emu denied --allow --repo` say the read-only image route serves them and
  that a repo's Docker engine (the `docker` key) is to pull through that route; `verify_allow` refuses them the same
  way.
  - **Reason:** a session that reached the registry directly could push images with a token of its own, around the
    read-only route, as D-117 closed for the package registries.
  - **Consequence:** a policy file whose repo table lists one of them stops loading. The global `allow_dev` and
    `allow_llm` may still list them, and `allow-goproxy.txt` is unchanged.
  - **Rejected:** allowing them with a warning, or leaving them allowed and documenting that listing one enables push.
- **Amended (#475):** the refused hosts include those of Maven Central, the Gradle plugin portal, RubyGems and NuGet
  that take uploads (D-741).

### Container sessions are pinned to a CPU set the size of `--cpus` (#18) {#D-183}

- **Decision (owner):** a container session gets `--cpuset-cpus` with ceil(N) cores next to its `--cpus N` quota, so
  `nproc` and everything else that reads the CPU affinity (Python's `os.process_cpu_count()`, Node's
  `os.availableParallelism()`, Rust's `available_parallelism`) reports the cap instead of the Docker VM's cores.
  Task sessions and the `emu import` verify container get a set the same way.
- **Decision (implementer):** at each start emu reads the VM's core count (`docker info` NCPU, once per start through
  the start's daemon facts) and the label `emu.cpuset` of every running container that has one, and takes the
  ceil(N) cores those sets use least, the lowest index first on a tie. The label holds the same comma list as
  `--cpuset-cpus`; a value that is not such a list of cores the VM has is ignored whole.
  - **Reason:** the running containers are the state, so there is no host file to lock, repair or reap. Least-used
    gives two concurrent sessions different cores while the VM has enough, and spreads the overlap when it does not.
  - **Rejected:** round-robin from a stored cursor (a state file that drifts from what runs); refusing to start when
    the cores run out (the quota already bounds each session, and sharing a core only shares its time).
  - **Amended (#307):** the core numbers come from this host's CPU list (cgroup's effective cpuset, else the online
    CPUs) when it has as many entries as the engine reports, else they are 0 to N-1. An LXC container with chosen
    cores, SMT off or offline CPUs leave gaps, where Docker refuses a number it does not have; a list of another
    length belongs to another host than the engine's.
- **Decision (implementer):** a fractional N takes ceil(N) cores (2.5 gets 3) and keeps the quota of N. When ceil(N)
  is the VM's core count or more, the container gets no set, and emu prints a note that `nproc` reports all the VM's
  cores.
  - **Reason:** fewer cores than the quota would cap the session below N; a set of every core changes nothing.
  - **Amended (#500):** Docker refuses a quota above its core count, so sessions, verify runs and helpers get `--cpus`
    lowered to that count. The note then names the new value. Helpers therefore ask for the count too (`docker info`,
    once per start through the start's daemon facts).
- **Decision (implementer):** helper containers, the key forwarder and the MCP gateway get no set.
  - **Reason:** they run git, `df` or a small proxy, never a test runner sized by `nproc`, and a set would cost each
    helper a `docker info` and a `docker ps`.
- **Consequence:**
  - Every container session and verify run costs one `docker info` and one `docker ps` at start (span
    `plan.cpuset` for a session).
  - Two sessions that start at once can pick the same cores: each reads the labels before the other's container
    exists. They overlap, and their quotas still bound them.
  - All emu instances on one engine count each other's sets, since they share its cores.
  - Python's `os.cpu_count()`, Node's `os.cpus()` and psutil's `cpu_count()` (pytest-xdist's `-n auto` when psutil
    is installed) ignore the set. The docs and the session guide point such tools at `EMU_CPUS`.
  - The macOS VM route is unchanged: its VM has exactly the vCPUs of its cap.

### Siblings may land directly beside the repo in `/work` and `~/work` (#19) {#D-184}

- **Decision:** A `siblings` entry that lands directly in the workspace, `../NAME` (`/work/NAME` in a container,
  `/Users/agent/work/NAME` in the VM), is allowed. Anything deeper in the workspace is still refused. On the container
  route the copy is a read-only bind mount nested in the workspace volume, in the session's container only (and in
  import's verify container, at the same path). On the VM route it is a root-owned read-only copy installed by the same
  admin script, recorded in `siblings.applied` and removed when dropped; the script accepts the agent-owned `~/work` as
  the one parent it does not require to be root-owned, and only for a leaf directly in it.
- **Decision (implementer):** The refused names live in one list, `siblings.WorkReserved`: `repo`, `.seed`,
  `.context` (and `.context.*`), `.emu-verify-repo`, `.emu-verify-home`, `.emu-verify.lock`, `emu-verify.bundle`.
  The match ignores case. The policy parser refuses them for `../NAME` when the file is read, and each route refuses
  them again when it places the path (the record that names what the guest deletes is held to the same rule).
  - **Reason:** these are every name emu creates beside the clone, in the scripts and drivers; a sibling on one would
    be deleted or overwritten by a seed, a context refresh or a verify run. The list is checked by tests on both routes.
  - **Rejected:** refusing every dot name (it would also refuse a user's `../.tools`); a different list per route (the
    two workspaces hold the same names).
- **Decision (implementer):** Nothing else changes for the exclusions. Export, status, clean, the size measurement and
  `emu-verify` work on `/work/repo` and its clone, and `repo.tar` holds only `repo` while `home.tar` skips `~/work`, so
  a sibling beside the repo is outside all of them already.
  - **Reason:** adding a filter would be a second rule that could drift from the placement.
- **Consequence:** Docker creates the mount point `/work/NAME` in the workspace volume. It stays as an empty directory
  after the entry is dropped; it is outside the clone and harmless.
- **Consequence:** In the VM `~/work` is agent-owned, so the agent can replace or hide `~/work/NAME` between starts,
  like any parent it owns; the next start puts it back. The installer refuses to install over a leaf that appears
  between its delete and its move.

### The host copies Git LFS objects into a session and back, checking each against its pointer (#20) {#D-185}

- **Decision (owner, on #20):** a session gets the content of its Git LFS files with no network. The image (apt) and
  every golden (a pinned release, `golden_tools.go`) carry git-lfs. At a seed, `--fresh` and `emu sync` the host copies
  the objects the seeded commits name from its own `.git/lfs/objects` into the workspace's; an object the host lacks
  stays a pointer, with a note. The clone's `lfs.url` points at nothing. Import carries pointers in the commits and the
  new objects beside them. Verify gets the objects through the same staging as `include`.
- **Reason:** a repo whose tests or checks read LFS-tracked fixtures failed in the session for a reason the agent could
  not fix.
- **Consequence:**
  - The host needs no git-lfs. emu reads pointers out of git's objects (`repo.ParseLFSPointer`: at most 1024 bytes,
    the spec's v1 lines, a `sha256` oid and a size) and copies objects between stores, checking size and sha256 as it
    copies (`repo.WriteLFSTar`, `repo.ReceiveLFSTar`).
  - D-157 is unchanged: a landing still writes every file as committed, with every filter off, so an LFS file lands as
    its pointer. What changes is that the object is then in the host's store, where `emu import` put it, so
    `git lfs checkout` writes the content without fetching and `git lfs fsck` passes. The landing's status checks
    (D-175) keep the filters on as before.
- **Decision (implementer):** seed and sync read the pointers in the trees of the seeded tips only (the branch, and the
  policy base), at paths whose `filter` attribute is `lfs` in that tree. The attributes come from
  `git check-attr --cached` on a temporary index of the tree in the git directory.
  - **Reason:** the tip is what the session checks out; history can hold far more objects than one checkout uses, and
    `git lfs fetch` itself defaults to recent refs. `git check-attr --source` needs git 2.40, newer than the git macOS
    ships.
  - **Consequence:** a file in an older commit stays a pointer when checked out.
  - **Rejected:** every object of the bundled history (unbounded size); every blob that parses as a pointer,
    attributes ignored (would copy objects for files git-lfs never smudges).
- **Decision (implementer):** seed size is reported, not capped. emu prints the count and size of what it copied and
  warns above 1 GiB, as `max_build` warns, since every seed, `--fresh` and sync copies the objects again. A failure to
  read pointers or copy objects is a warning, and the files stay pointers.
  - **Reason:** the objects are the repo's own and the host already holds them; refusing the seed would stop the
    session for content it can run without. A new policy key for the threshold has no user yet.
  - **Rejected:** a policy key like `max_build`; copying only objects the workspace lacks (the host would have to trust
    the workspace's listing of its own store).
- **Decision (implementer):** the clone gets `git lfs install --local --skip-smudge --skip-repo`, `lfs.url` set to
  `http://127.0.0.1:9/emu-lfs-off` and `lfs.locksverify=false`, only when it has no `filter.lfs.process` yet. A seed
  runs `git lfs checkout`; a sync leaves the work tree alone. The verify run sets up the same config before its
  checkout. `emu-verify` in a session points its clone's `lfs.storage` at the session's store.
  - **Reason:** `--skip-smudge` makes the filter read a local object and leave a missing one as its pointer, never
    fetch; without it a checkout of a commit whose object is missing fails on the unreachable URL. `--skip-repo` adds no
    hooks, so a sync cannot fail on an agent's own hook. A loopback port nothing listens on fails at once, and no proxy
    takes a loopback address.
  - **Rejected:** a `file://` URL (git-lfs treats it as a local remote with its own transfer agent, one more path that
    could reach files); `--force` on a clone the agent already set up (would overwrite its settings at every sync).
- **Decision (implementer):** on import the host lists the pointers among the blobs the imported commits add that no
  ref reached before (`git rev-list --objects <tips> --not --all`), whatever their attributes, and asks the workspace
  (`Driver.ExportLFS`) for the objects its store lacks: a helper container with the volume read-only on the container
  route, the stored `repo.tar` on the macOS VM route. It keeps an entry only when it is a regular file named
  `aa/bb/<oid>` for an asked oid, of its pointer's size and sha256, and refuses everything else. The report and stderr
  (with `--json`) give the counts. It runs once the import goes ahead, before the refs are written and before verify.
  It never blocks the import; asked objects over the bundle's free-space budget are not copied at all.
  - **Reason:** the host decides what it asks for and checks everything that comes back, so a session can only add
    objects its own commits name, each content-addressed. The commits are what the import is about; a missing object
    leaves a pointer the owner can fill with `git lfs fetch` or a new session. Attributes need a tree per blob, and a
    verified object the host never smudges costs only space.
  - **Rejected:** a tar beside the export bundle chosen by the workspace (the host would read whatever the session
    chose to send, and the container export has one output); the JSON document's schema gaining an `lfs` field (a
    public format change this issue does not need).
- **Amended (#293):** the listing leaves the importing workspace's own `refs/agent/<slug>/*` out of the refs that
  exclude a blob (`--not --exclude=refs/agent/<slug>/* --all`), so each import asks again for the objects a failed or
  over-budget copy left out. A branch the host has merged is excluded by the host's own ref and is not retried.

### Verify runs on the macOS VM route in a throwaway clone of the golden (#16) {#D-186}

- **Decision (owner):** on the macOS VM route, each verify run (an import's, `emu verify`'s and a base commit's) boots
  a fresh clone of the newest golden, applies the branch as the container route does (the seed's history plus the
  branch's thin bundle), runs the command as `agent` with only emu's read-only registry proxy reachable (D-181), returns
  the result and deletes the clone. It replaces D-056's "the macOS VM driver reports it as not run".
  - **The run.** The same `VerifyScript`, its `/work`, `/in` and `/seed` moved to `~/work`, `~/.emu/in` and
    `~/.emu/seed` in the guest, over ssh as the agent. The include tar, the commit's Git LFS objects (D-185), the
    siblings (installed root-owned through the admin's sudo, at a session's guest paths, `~/work/NAME` included) and
    the seed go in first; `~/work` is made as the agent before the siblings, so a sibling there never leaves it
    root-owned. The policy env and a dev session's registry
    settings point at the guest's `127.0.0.1:3131`. Nothing of a workspace goes in or out: no `home.tar`, no store.
  - **The egress.** The tunnel forwards the guest's `127.0.0.1:3131` to the registry proxy alone: no proxy listener,
    key forwarder or MCP gateway. A self-check over the admin's login (the session's, with a CONNECT to the guest's
    proxy port that must get no answer) and the `vm-pf` and tunnel watch run as for a session.
  - **The classes.** `driver.RunVerifyClient` is the container route's code with the client as a function, so the
    status channel, the report and the classes are the same. A runner's exit status counts as the client's, so
    ssh's 255 before the start is `could_not_start`.
- **Reason:** Swift and Xcode repos had no import-time check beyond gitleaks, so a branch could be landed before
  anything had built it. A per-run clone keeps the container route's guarantees: nothing of the session's, nothing
  left behind, and egress that only reaches the registries.
- **Consequence:**
  - A run holds a VM slot for its boot and command, and a branch whose base is not cached takes two runs in turn.
  - SwiftPM, CocoaPods and Carthage fetch dependencies from git hosts, which the run can't reach: they must be
    vendored or included.
  - `fetch_errors` is not counted on this route (below).
- **Decision (implementer):** with no free VM slot the run is not run, with the reason `no VM slot` naming the holders
  and the `emu verify` command that runs it again. Import never waits and nothing is queued. `emu verify` has no
  `--wait`, so it refuses the same way. The slot counts against `machine_cap` like a session's, through the slot holder
  line (`<slug> verify, pid N`); a run does not check the cap itself, as `emu run` does not.
  - **Reason:** an import must not stall behind a long session, and a not-run result is run again by the next import.
    A queue would need state that outlives the import.
  - **Rejected:** waiting for a slot (an import could block for hours); a persistent queue.
- **Decision (implementer):** the command keeps the 30-minute `VerifyTimeout`, counted from its client's start, so
  the clone and boot are not part of it. Everything before the command (clone, boot, identity check, tunnel,
  self-check, inputs) has its own fixed limit of 15 minutes. At the limit emu ends the agent's processes in the guest,
  as `docker stop` does in a container. emu-vm's own deadline is both limits plus the export grace.
  - **Reason:** a boot costs minutes the container route does not pay, and a cold Xcode build may need all 30.
    Two fixed limits keep the run bounded without a policy key.
  - **Rejected:** a per-route `VerifyTimeout` (the command's budget would depend on boot time); a `verify_timeout`
    policy key (D-056 turned it down until a repo needs it).
- **Decision (implementer):** a failure before the command (route not set up, golden refused, VM not booting, failed
  self-check, an input that can't be sent) is `not run`, with the reason and `emu vm doctor` to try, as the container
  route's network and mount failures are. A run the floor, a lost confinement, an interrupt or a stopped VM ended is
  `not run` too: its status is not the command's.
  - **Reason:** none of those says anything about the branch, and a not-run result is run again.
- **Decision (implementer):** the clone is a scratch bundle, `vm_dir/verify-PID.bundle`, not a workspace clone under
  `vm_dir/sessions/`. `emu reap` now runs the scratch sweep, which deletes a scratch bundle whose process is gone and
  whose lock is free (provision's and doctor's too).
  - **Reason:** the scratch sweep already tells a live owner from a gone one by pid and lock. A clone under
    `sessions/` would read as an unstarted session clone, which a concurrent `emu run` of the repo deletes.
  - **Rejected:** a clone under `sessions/` (the race above, and `emu ls` would count a run as the repo's session).
- **Decision (implementer):** `verify_report` stays JUnit only. A command on Xcode converts its `.xcresult` itself (a
  repo script on `xcrun xcresulttool`, or `swift test --xunit-output`).
  - **Reason:** the report is the command's own content either way, and a second parser of a format Apple changes
    between Xcode releases is more host code reading untrusted data.
  - **Rejected:** parsing `.xcresult` in emu.
- **Decision (implementer):** `fetch_errors` is not counted on this route. The registry proxy logs the host as the
  client of every VM's tunnel, so a run's 5xx answers can't be told from a session's.
  - **Rejected:** counting every 5xx during the run (a session's failed fetches would count as the run's).
- **Amended (#41):** the command's limit is the repo's `verify_timeout` when set, from 5 minutes to 4 hours, which this
  entry rejected as a policy key; the boot's 15 minutes stay fixed. With `verify_allow` the tunnel also forwards the
  guest's 3128 to the slot's verify listener (D-191).
- **Amended (#434):** a verify run's VM slot does not count against `machine_cap` (D-600).

### `EMU_INSTANCE` runs a second, isolated emu on the same Docker daemon (#27) {#D-187}

- **Decision (owner):** `EMU_INSTANCE=NAME` (1 to 20 lowercase letters and digits) selects a named emu instance;
  unset is the default instance, whose names, labels and defaults are exactly what they were. A named instance gets
  its own proxy stack, objects, images, directories, ports and pools, and lists, counts and reaps only its own
  objects. The integration tests (`just integration`) run the docker and proxy packages as instance `it`.
  - **Reason:** the tests ran the branch's `bin/emu` against the machine's real emu: they replaced the installed proxy
    and Go module proxy, rebuilt helper images and could reap the installed emu's containers or have theirs reaped.
- **Decision (implementer):** containers, networks and volumes another instance could also make are named
  `emu-NAME-<what>` where the default instance's are `emu-<what>`: `emu-NAME-proxy`, `emu-NAME-goproxy`,
  `emu-NAME-egress`, `emu-NAME-goproxy-net`, `emu-NAME-proxy-log`, `emu-NAME-ws-<slug>`, `emu-NAME-home-<slug>`. One
  helper (`internal/instance`) builds every such name. compose.yaml takes the prefix from `EMU_OBJECT_PREFIX`, and a
  named instance's compose project is `emu-NAME` (`COMPOSE_PROJECT_NAME`). Session, sidecar, helper and verify
  container names stay as they are: they carry the emu process's pid, so two instances never pick the same one.
  - **Reason:** a name prefix keeps a named instance's objects apart in `docker ps` and away from every default name.
  - **Rejected:** a per-instance name for every container (nothing collides, and tests match those names).
- **Decision (implementer):** a named instance's containers join session networks under the default names too
  (`--alias emu-proxy`, `--alias emu-goproxy`), and sessions keep using those names (`HTTPS_PROXY`, `NO_PROXY`,
  `GOPROXY`, the image's cargo config).
  - **Reason:** the image is shared between instances and names `emu-goproxy` itself; an alias costs nothing.
  - **Rejected:** passing the instance's names into sessions (the image would need a change, and its cargo config
    would differ per instance).
- **Decision (implementer):** a named instance's images are the default's names behind `emu-NAME.`:
  `emu-NAME.emu:latest` (the default `EMU_IMAGE`), `emu-NAME.emu-keyproxy:<digest>` and the other helpers,
  `emu-NAME.emu-<extension>:latest`.
  - **Reason:** an image extension may be named anything of lowercase words and dashes, so any `emu-NAME-<what>`
    repository could be a default-instance extension's; an extension name has no dot. The repository stays one path
    component, so a missing image is never looked up in a Docker Hub user's namespace.
  - **Rejected:** `emu-NAME-goproxy` (collides with an extension named `NAME-goproxy`); `emu-NAME/emu` (a pull of a
    missing image would ask the Docker Hub user `emu-NAME`).
- **Decision (implementer):** everything a named instance creates also carries the label `emu.instance.name=NAME`
  (containers, networks, volumes, images it builds). Its listings filter on it with `--filter label=...`. The default
  instance's objects carry no such label. Docker's `--filter` for `ps`, `volume ls` and `network ls` has no negation
  (`label!=` is only for `prune`), so the default instance's listings print nothing for an object with the label:
  their `--format` template is wrapped in `{{if not (.Label "emu.instance.name")}}`, and the parsers skip empty lines.
  That narrows reap, the network sweep, the running-session checks of `emu import` and of schedules, `emu ls`, the
  workspace inventory, verify stages and the live-session count the proxy restart uses.
  - **Reason:** the `emu.instance` label already holds a hash of `$EMU_STATE` (D-159), which every default instance
    with its own state directory has; a name in that label could not be told from such a hash, so the default
    instance could not tell another default state directory's objects, which share its proxy, from a named
    instance's, which do not.
  - **Rejected:** putting NAME in `emu.instance` (above); a second listing to subtract labelled objects (one more
    docker call on every reap tick).
  - **Consequence:** the live-session count the proxy restart uses (D-159's `CountLive`) now counts the instance's
    own sessions, since each instance has its own proxy. Default-instance processes with different `$EMU_STATE` still
    share one proxy and count each other's sessions. `cpuset` stays daemon-wide: every instance shares the cores.
- **Decision (implementer):** a named instance defaults `EMU_STATE`, `EMU_CONFIG` and `EMU_TMP` to
  `~/.local/state/emu-NAME`, `~/.config/emu-NAME` and `~/.cache/emu-NAME`. Every command refuses to run unless
  `EMU_PORT_BASE` and `EMU_NET_POOL_LLM`, `EMU_NET_POOL_DEV` and `EMU_NET_POOL_MCP` are set and clear of the default
  instance's ports (3128-3150) and pools. The refusal names each setting at fault and suggests values (ports at 4128,
  pools in 172.31/16). An invalid `EMU_INSTANCE` is refused when the configuration loads.
  - **Reason:** the ports are published on the host and the pools hand out subnets, so an instance on the default's
    would fail to start or hand out a subnet another instance's squid serves.
  - **Rejected:** deriving ports and pools from the name (an implicit range can still clash with a VPN or another
    tool, and the owner would not know which to move).
- **Decision (implementer):** `emu build` and the helper image builds add `--load` when `BUILDX_BUILDER` is set.
  `docker build` reads `BUILDX_BUILDER` itself; a builder on the docker-container driver keeps its result in its own
  cache unless told to load it, and emu runs images from the local store. The default builder gets no new argument.
- **Decision (implementer):** `emu install` refuses in a named instance, saying to run it from a shell without
  `EMU_INSTANCE`. The reaper's LaunchAgent copies the `EMU_*` settings it is installed with and serves the default
  instance only; a named instance runs `emu reap` itself.
- **Decision (implementer):** the integration harness (`internal/testinstance`) sets `EMU_INSTANCE=it`,
  `EMU_PORT_BASE=4128`, the pools `172.31.64.0/18`, `172.31.128.0/18` and `172.31.192.0/18`, `EMU_IMAGE` to the
  instance's own `emu-it.emu:latest`, and `EMU_STATE` and `EMU_TMP` in a scratch directory, whatever the environment
  says. The tests build no image: with Docker up and that image missing, the docker package fails before any test,
  naming the `bin/emu build all` command that builds the instance's images. It runs `emu down` for the instance when
  its tests end.
  - **Reason:** a session refuses an image built from other assets than its binary's, so the branch under test cannot
    run the installed `emu:latest`; building into the default instance's image is what the instance exists to avoid.
  - **Rejected:** building the image in `TestMain` (a full image build hidden in a test run).
- **Decision (implementer):** after a full passing run the docker package writes `verified.json` into the default
  instance's state directory, resolved as emu resolves it with `EMU_INSTANCE` and `EMU_STATE` unset. It is the only
  file a test run writes outside its instance.
  - **Reason:** the file records that this Docker engine passed `just integration` for these assets, and the default
    instance's `emu run` reads it to note an engine that has not; written into the scratch state it would be lost.
  - **Rejected:** the instance's own state (deleted with the run, so the note would show forever).
- **Amended (#270):** `just integration-images` builds the instance's images in the host's Docker, since `emu build` on
  macOS does not (D-512), and the docker package also fails before any test when the image was built from other assets.
  It stops the instance's proxy stack itself, because `emu down` on macOS stops a proxy VM. `verified.json` is written
  only after a run on a Linux host: the run on macOS leaves out the container route's tests, and no `emu run` reads the
  file there.
- **Amended (#369):** on a Linux host `just integration` runs two `go test` processes at once. The docker package's
  `TestKeyProxy*` and `TestMCP*` tests, about half of its time, run as a second instance, `it2`, with the proxy package.
  The rest run as `it`. `it2` has `EMU_PORT_BASE=5128` and the pools `172.28.64.0/18`, `172.28.128.0/18` and
  `172.28.192.0/18` (172.29/16 holds the proxy VM's egress network). `just integration-images` makes its images from the
  layers of the first instance's. A unit test fails unless each test runs in exactly one process. The run fails when a
  container or network of the tests is left. The part that ends last writes `verified.json`, once both have passed.
  - **Reason:** the tests took 8 of the job's 11 minutes and mostly wait for deadlines and grace periods. The instances
    share only what belongs to the whole Docker host.
  - **Consequence:** the free space of Docker's disk is shared, so the two disk-floor tests and the `keys` tests that
    build images or run sessions take turns under a lock (`testinstance.QuietDisk`, `WritesDisk`).
  - **Rejected:** `t.Parallel()` inside one instance (its tests share the proxy, the ports and the reaper); two CI jobs
    (each installs the tools and makes the images again, about 4 minutes); a shorter `startGrace` in tests (the real
    value would go untested).

### A repo's own hosts reach its macOS VM sessions on their VM slot's listeners (#25) {#D-188}

- **Decision (owner):** the macOS VM route supports a `[repo]` table's `allow_dev` and `allow_llm` (D-182). Each of
  the two VM slots has its own listener per profile and class, published on `127.0.0.1` and moved by `EMU_PORT_BASE`
  like the others. A session's tunnel reaches its slot's listener, and the slot's rule holds that repo's hosts.
- **Decision (implementer):** slot 0's listeners keep ports 3132-3149; slot 1's take 3152-3169, after the Go module
  proxy's port (3150) and Squid's `goproxy` listener (3151). The listeners are named `vm<slot>-<profile>-<class>`.
  Every class rule names both slots' listeners, so the class rules stay in `squid.conf` and are the same for each
  slot; only a repo's hosts are per slot.
  - **Reason:** no port that was already published moves, the Go module proxy's included.
  - **Consequence:** 18 more published ports. The highest is slot 1's last listener, at the base plus 41, so
    `EMU_PORT_BASE` accepts 1024 to 65494 (65513 before). A named instance (D-187) must keep clear of the default
    instance's 3128-3169; the suggested base 4128 publishes 4130-4169, and the integration tests' instance still fits.
  - **Rejected:** one listener per slot that carries the class in its rule, the issue's other option: every VM start
    and end would rewrite and reconfigure its slot's rule, sessions without repo hosts included, and that rule would
    copy each class rule and name ACLs such as `extra_llm_hosts` that `squid.conf` defines only while the global list
    has hosts, so a reload could leave Squid unable to parse `sessions.conf`. Per-slot copies for sessions with repo
    hosts only, beside the shared listeners: 36 more ports, and `emu denied` still could not tell the other VM
    sessions apart.
- **Decision (implementer):** a slot's rule is an entry of the per-session state (D-182) named `vm-slot-N`: a
  `myportname` ACL on the slot's 18 listeners, a `dstdomain -n` ACL on its own `vm-slot-N.txt`, and the allow rule.
  Each slot also has a lease, `vm-slot-N.lease` in the same directory, naming the VM clone, the repo's slug and
  `emu run`'s pid. Only the session that holds the slot (its slot lock) writes the lease, under the sessions lock and
  before the entry; the entry is removed before the lease. So a slot has an entry only while it has a lease.
  - Once a session's clone has booted, and before its tunnel opens, the session sets its slot's entry: its repo's
    hosts, or none. That replaces whatever a killed session left on the slot. A slot without a lease costs no lock and
    no docker call, so a session of a repo without hosts pays nothing unless a killed session left one.
  - The session's end drops the entry and then the lease, once its tunnel is closed and before it releases the slot.
    When the reconfigure fails, the lease stays and the failure is printed.
  - **Amended (#360):** the wait for the sessions lock ends with the start's or end's context, because a booting proxy
    VM holds that lock. The wait retries a non-blocking `flock`. An end that gives up keeps the lease and says so. A
    container session's start and end wait the same way; its end has a limit of its own, which a signal does not cancel.
  - `emu reap` drops the entry and the lease of a slot no process holds. It probes the slot under the sessions lock,
    so a session that takes the slot meanwhile writes its own lease after the drop.
  - `emu vm golden provision` drops a stale entry of its slot before its tunnel to the slot's `dev` shell listener.
  - **Reason:** the slot lock already says whether a VM runs in the slot: `emu-vm` inherits it and holds it until the
    VM stops, even when `emu run` dies. A lease whose slot is free is stale, with no pid check. Writing the lease
    first means a crash between the two steps leaves a lease that the slot's next holder or the reap acts on.
  - **Rejected:** a pid check on the lease (a pid comes round again); dropping a stale entry only at the slot's next
    start (a killed session's hosts would stay in Squid while no VM uses the slot).
- **Decision (implementer):** `emu denied` and `emu allowed` attribute a VM request to the session that held the slot
  whose listener it came in on. The access log uses Squid's native format with the listener's port (`%>lp`) added at
  the end (`logformat emu`), and a VM session's `start` line records its slot (`vm_slot`).
  - **Reason:** every VM request comes from the egress network's gateway, so with two VM sessions running the one
    that started last took both sessions' requests.
  - **Consequence:** lines logged before this, and requests on the `keys` and `mcp` listeners, are attributed as
    before, to the macOS session that started last. The `--json` output is unchanged.
- **Consequence:**
  - The container route is unchanged (D-182).
  - A slot change runs `squid -k reconfigure` like a container session's, with the same open risk: Squid reopens its
    listening ports, so another session's new connection at that moment may be refused once. The session's own
    self-check retries its first CONNECT while its tunnel comes up.
  - Upgrading changes `squid.conf.in` and `compose.yaml`, so the first start after it recreates the proxy, or is
    refused while sessions are live.
  - Not run: `TestSlotHostsPerSlot` (integration tag, a throwaway Squid) and `TestVMRepoHostsPerSlot` (`-tags vm`,
    real VMs), which check two concurrent VM sessions of different repos and a session after a killed one in the same
    slot.
- **Amended (#41):** each slot also has a verify listener, `vm0-verify` (3170) and `vm1-verify` (3171), for a verify
  run's `verify_allow` hosts, an entry of the same state on that listener alone. The highest published port is the base
  plus 43, so `EMU_PORT_BASE` accepts 1024 to 65492 and a named instance keeps clear of 3128-3171 (D-191).
- **Amended (#110):** on the Linux VM route the Linux slots' listeners are the proxy VM's Squid's, which a slot's repo
  hosts reach by copying the per-session files into the guest (D-465).
- **Amended (#112, D-511):** the macOS slots' listeners a session's tunnel reaches are the proxy VM's too, through the
  relay's socket for each port, as the Linux slots' are (D-463); their ports in the guest are the container ports
  above, whatever `EMU_PORT_BASE` says. The rules and leases are unchanged, and a slot's repo hosts reach that Squid
  as D-465 says.
- **Amended (#403, owner's decision):** a killed session no longer holds its slot in the record for ever. Start lines
  carry `deadline` (emu-vm's `--deadline`, or the container's deadline label), and every take of a session VM slot
  writes a `slot` line. A session with no end line ends at its deadline, at the next `start` or `slot` line of its slot,
  or at the next one on an overlapping subnet, whichever is first.
  - **Reason:** a killed `emu run` writes no end line. Verify runs, the doctor, golden commands and `emu vm open` write no
    session, so `emu denied` credited their requests to the dead one, and did so again after each later session ended.
  - Sessions write a `slot` line too: their egress self-check reaches the proxy before their start line is written. A
    container session's has its subnet (`addr`) instead of a slot, written once its network exists. Only sessions take
    these subnets (verify runs have a slice of the pool of their own, D-181), so no other container run writes one.
  - **Rejected:** ending the old session only at the next recorded session, which leaves unrecorded runs wrong; an end
    line written by whoever takes the slot, which would claim to know why and when the session ended.

### The macOS VM slots and the vm-pf lock and marker are the host's, shared by every emu instance (#32) {#D-189}

- **Decision (owner):** every emu instance (D-187) takes its VM slots and its vm-pf lock, and writes and reads the
  marker that the rules may be loaded, in one directory: `EMU_HOST_STATE` (under `vm/`), default `~/.local/state/emu-host-shared` for
  every instance. Each instance keeps its own goldens, clones, workspace store and proxy.
  - **Reason:** the slots, the pf lock and the marker lived under each instance's `EMU_STATE` and `EMU_TMP`, but what
    they guard is the host's. Virtualization.framework runs two macOS VMs per host, not per instance. Slot N always
    boots with the same MAC, so a VM of each instance in slot 0 would share a MAC and its DHCP lease. vm-pf's anchor
    is global, so an instance whose own slots were free ran `vm-pf down` (its session end, or the default instance's
    reap every 10 s) while another instance's VM ran, and that guest's egress was no longer confined.
  - **Implementer:** the default name has a hyphen after `emu-`, which an instance name cannot have (`[a-z0-9]+`), so
    no instance's own directory is that one. A named instance's slot holder adds `, instance NAME` to what it writes,
    so a refusal names whose VM holds the slot.
  - **Rejected:** only the default instance may run macOS VMs (named instances, the integration tests' included,
    could never exercise the route); documenting a per-instance limit (leaves the MAC clash and the unloaded rules).
- **Consequence:**
  - A named instance's VM takes one of the host's two slots, and each instance's machine cap counts the VMs of every
    instance as `vm.HeldSlots` reports them.
  - A slot's repo hosts (D-188) left by a killed session stay in that instance's proxy while another instance's VM
    holds the slot; the reap after it frees drops them. No VM of the first instance can use those listeners meanwhile.
  - Upgrading: an emu from before this locks the old per-instance paths, so upgrade with no macOS VM running. A
    leftover `$EMU_STATE/vm/pf.loaded` is ignored; the daily `vm-pf check` (now dated by
    `$EMU_HOST_STATE/vm/pf.checked`) still finds rules an old emu left loaded. vm-pf itself is unchanged, so no new
    `emu vm install` is needed.
- **Amended (#36, owner):** the machine cap (D-136) is the host's too: its slots move from `$EMU_STATE/machine/slots/`
  to `$EMU_HOST_STATE/machine/slots/`, so the design's "one cap for the whole machine" holds across instances. The
  setting #32 named `EMU_VM_STATE` (default `~/.local/state/emu-vm-host`) is renamed `EMU_HOST_STATE` (default
  `~/.local/state/emu-host-shared`), with the VM files under `vm/`, before any release shipped the old name.
  - Each instance refuses at its own `machine_cap`, counting every instance's slots. A named instance's holder ends
    with `, instance NAME`, and a VM counts once only against a slot of the same slug in the same instance.
  - **Rejected:** keeping `EMU_VM_STATE` and adding `machine/slots/` under it (a name that says VM for the task cap);
    documenting a per-instance cap (a test or second instance could double the unattended load on a shared machine).
  - Upgrading: a task or tick that an older emu started holds a slot in the old directory, which this emu does not
    count; upgrade with none running.
- **Amended (#434):** the machine cap counts no VM, of any instance (D-600).

### `emu task ls` and `task_list` list a repo's tasks, and `task_list` waits on several (#39) {#D-190}

- **Decision:** `emu task ls [--json] [--state STATE] [repo]` lists every task record of the repo, and the control
  surface's new `task_list` returns the same object. With `names` and `wait_seconds`, `task_list` is the wait on
  several tasks.
  - Each entry: `name`, `repo`, `state`, `detail`, `started_at`, `updated_at`, `deadline_at` (as `emu task status`
    reports them), `branches` (a count, null when unreadable, with a note) and `verify`: the branches' verify results
    together (`flagged` if any is, `passed` if all are, else `not_run`; null with no branch). The object is marked
    untrusted, since `detail` is session text.
  - `state` filters the answer to one of the five states; `names` (task names separated by commas or spaces, every
    one of which the bound repo must have when the call begins) selects the tasks. Every argument stays a string
    (D-146).
  - The wait watches the selected tasks that were running when the call began. It returns when one is no longer
    running, naming each such task in `finished`, or at `wait_seconds`, capped at 120 s and polled every 250 ms as
    D-168's. A call with no selected task running answers at once. Without `names` it watches every running task.
  - `finished` ignores `state`, so a task that finished is named even when the filter leaves it out of `tasks`. A
    record removed during the wait counts as finished, with or without `names`, so a wait never outlasts what it
    watches.
- **Reason:** an orchestrator running several tasks had to remember every name and poll each with its own call; a
  restarted one had no way to find its tasks at all. The host profile gives it no shell to read the records with.
- **Consequence:**
  - There are eight tools; the property names a tool may take now include `state` and `names`. The host-agent guide
    describes `task_list`.
  - Each look of a wait reads the repo's task records only; branches are read once, for the answer.
  - emu still orchestrates nothing (design section 10.4): it lists and waits, and the host agent decides.
  - `emu task ls` takes no wait: a terminal caller has a shell to loop with.
- **Rejected:** a list of names on `task_status` (its `name` is a required single string, and its answer is one
  task's); a separate `task_wait` tool (two new tools where one answers both questions, against D-168's reason); a
  JSON array for `names` (every argument of the surface is a string, which keeps the argument checks one rule); a
  wait for every selected task to finish (the caller wants to act on the first that does, and can call again).
- **Amended (#40):** the wait watches the selected tasks that were `queued` or `running` when the call began, and
  `finished` names one once it is neither (D-192). `state` also takes `queued`.
- **Amended (#42):** each entry also has `conflicts`, the count of its branches' conflicts (D-193), and the object a
  top-level `notes` for the conflict check's notes that concern every task.
- **Amended (#70):** `branches` counts only the branches that hold the task's work, and `unchanged` those still at a
  commit the task was seeded with, which `verify` leaves out too (D-220).
- **Amended (#53):** `emu task ls` takes the wait too, as `--wait DUR` with `--names`, uncapped and with an exit status
  that says whether a task finished (D-260). The consequence that it takes no wait no longer holds: a shell can loop,
  but only by polling.
- **Amended (#98):** `emu task ls` leaves out finished tasks the conflict check cannot place after 14 days and names
  them in `hidden` (D-442); `--all` lists them. `task_list` lists every task, with `hidden` empty.

### Verify's time limit and the hosts it reaches are repo policy keys (#41, amends D-181) {#D-191}

- **Decision (owner):** two repo-only policy keys, each needing `verify`, change the run D-056, D-145, D-181 and D-186
  fixed.
  - `verify_timeout` is the command's time limit, from 5 minutes to 4 hours (`driver.VerifyTimeoutMin`,
    `driver.VerifyTimeoutMax`); unset is the 30 minutes before (`driver.VerifyTimeout`). It applies to emu import's
    run, `emu verify` and the session's `emu-verify`, on both routes. On the macOS VM route the boot's 15 minutes stay
    apart and fixed.
  - `verify_allow` lists hosts the run also reaches, through emu's proxy, as a `[repo]` table's `allow_dev` reaches a
    session (D-182, D-188). It is off by default, so a repo without it gets D-181's network unchanged. The record of
    the run names them: `hosts` in the stored result and in `emu review --json`, and the import summary and `emu
    review` text.
- **Reason:** a long integration suite could not pass in 30 minutes, and a suite that downloads a browser or fetches
  from another host failed unless that was baked into an image.
- **Decision (implementer):** `verify_allow` is checked like a `[repo]` table's `allow_dev` (`resolveRepoHosts`): exact
  names, and the registry hosts D-117 took off the dev list are refused. GitHub is not refused.
  - **Reason:** the run holds none of a session's tokens, and listing GitHub is the owner's explicit choice for that
    repo; D-181 kept GitHub out by default, which stands.
- **Decision (implementer):** on the container route a run with hosts gets a network named `<container>-vhnet` (not
  `-vnet`), which Squid joins beside `emu-goproxy`, and a dev session's web proxy settings for Squid's `dev` listener.
  Its subnet gets the hosts through the per-session state (`proxy.StartSessionHosts`, D-182) once the network exists,
  and loses them before the network goes. `squid.conf` names the dev pool's verify slice (`net_verify`) only to bind it:
  the `dev` listener serves it, it reaches no other listener, and no class rule names it, so its only allow rule is
  its own entry. `emu reload` rejoins Squid to a `-vhnet` network, never to a `-vnet` one.
  - **Reason:** the per-session state already allows hosts to one subnet with a reconfigure, not a proxy recreate; the
    slice is no session's, so no class's hosts (`allow-dev.txt`, a vendor's, the owner's `allow_llm`) leak to it.
  - **Rejected:** the dev listener's class rules (every `allow-dev.txt` host, GitHub among them); a listener of its own
    for container runs (a fixed listener per run would need the same per-subnet rule anyway).
- **Decision (implementer):** on the macOS VM route each VM slot gets a verify listener, `vm0-verify` (3170) and
  `vm1-verify` (3171), published after slot 1's listeners. A verify run with hosts sets its slot's entry of the
  per-session state on that listener alone (a lease marked `verify`), before its tunnel opens, and drops it after the
  tunnel closes, as a session does (D-188). Its tunnel then forwards the guest's 3128 to that listener beside the
  registry proxy's 3131; the golden's proxy settings already point at 3128. The self-check wants a host off the list
  (`github.com`, or `example.invalid` when GitHub is listed) refused there. `emu denied` attributes a request on a
  verify listener to its slot, where no session runs while the verify run holds it.
  - **Reason:** every VM listener of a slot carries a class's rules (the owner's `allow_llm` on every `llm` listener,
    `allow-dev.txt` and Swift's on every `dev` one), so none allows a slot's hosts alone.
  - **Consequence:** two more published ports. The highest is the base plus 43, so `EMU_PORT_BASE` accepts 1024 to
    65492, and a named instance must keep clear of the default instance's 3128-3171.
- **Decision (implementer):** `verify_timeout` and `verify_allow` join the run key, left out when unset, so a repo with
  neither keeps its stored results, and raising the limit runs a timed-out commit again.
- **Decision (implementer):** the session's `emu-verify` reads the limit from `verify-timeout` (whole seconds) staged
  beside it, and runs the command in a process group of its own (`set -m`). A watcher in a group of its own sleeps the
  limit, creates `.emu-verify.stopped` beside the lock, then sends the command's group SIGTERM, and SIGKILL after ten
  seconds; the marker alone makes the run exit 124, so a command that ends just inside the limit keeps its status.
  When the command ends, emu-verify kills the watcher and what the command left in its group before removing the
  clone. The watcher is plain bash 3.2, as the macOS guest has no `timeout`.
  - **Reason:** D-145 left the in-session run with no limit but the session's, so a run past the import's limit passed
    there and timed out at import.
- **Consequence:**
  - Upgrading changes `squid.conf.in` and `compose.yaml`, so the first start after it recreates the proxy, or is
    refused while sessions are live (as D-188's upgrade).
  - A listed host is a channel for branch code to send data out, as a session's repo hosts are.
  - Not run here: `TestContainerVerifyReachesItsAllowedHosts` (integration tag, Docker) and the VM route's real verify
    run with hosts (`-tags vm`).

### `emu task start --wait` queues a start at a full machine cap (#40, amends D-127) {#D-192}

- **Decision (owner):** a start that finds the machine cap full may be queued instead of refused, when the caller
  asks: `emu task start --wait`, or `task_start` with `wait` `"true"` (every argument of the surface is a string,
  D-146). The start records the task `queued` and returns at once; a detached runner takes a slot of the cap when one
  frees and the task goes on as any task. `emu task ls`, `task_list`, `emu task status` and `task_status` show
  `queued`, and `cancel` takes a queued task off the queue and leaves no runner. Without `--wait` a full cap still
  refuses at once (D-127).
- **Reason:** an orchestrator starting more tasks than the cap had to catch each refusal and retry on its own. The
  queue in emu survives the orchestrator, and the cap stays the one count.
- **Decision (implementer):**
  - **Start.** A start with `--wait` tries the slot as any start does (`machinecap.Take`). With a free slot it runs as
    without `--wait`. On a full cap it opens the task, records it `queued` (`workspace.TaskQueued`) under the repo's
    tasks lock, and starts the runner detached (`emu --no-input task runner --wait NAME REPO PROMPT`, in place of
    `--slot-fd 3`), handing it no slot. It records the runner's pid as for a running task and prints
    `task NAME: queued` with the cap's holders and the cancel command.
  - **Runner.** It records itself as the queued task's runner, then calls `machinecap.Take` every 2 seconds plus up to
    1 at random, reading the policy again at each look so a raised `machine_cap` applies. Before each look it reads
    the task's record and leaves, holding nothing, once the task is not queued. Once it holds a slot it claims the
    task (`running`) under the tasks lock, as every runner does, and runs it.
  - **Cancel.** It records a queued task `ended` (`cancelled (emu task cancel) while queued for a machine slot; its
    session never started`) under the tasks lock, then sends the runner SIGTERM and waits for it to exit. A runner
    that took a slot just before cannot claim an ended task and releases the slot; one that claimed first leaves the
    task running, and cancel then cancels it as a running task.
  - **Reading.** A queued record with a live runner reads as `queued`, with no time limit. One whose runner is gone
    reads as `ended`; one whose runner start has not recorded yet gets the minute a resumed task gets. Every wait
    (`task_status`, `task_result`, `task_list`) treats `queued` as not finished. `allowed_actions` offer `cancel`.
  - **Send** is not queued: a send on a full cap is refused as before.
- **Reason (implementer):**
  - A queued runner holds no slot, and takes one only through `machinecap.Take`, the call every start and tick makes.
    So the slot files stay the one count, the queue can never pass the cap (`TestQueuedRunnersNeverPassTheCap` races
    eight queued runners and outside takers on a cap of 2), and a queued task counts against nothing.
  - The queue is the task records and one detached runner per queued task, as a running task is a record and its
    runner: no daemon, and a crash leaves nothing to repair. The claim under the tasks lock is what makes cancel and
    a slot that frees at the same moment come out one way or the other, never both.
  - Cancel ends the task rather than removing its record: the task record and the session record keep the start and
    the cancel for the owner (D-138), as for every cancelled task.
  - Polling, not a wake-up: the slots are locks whose release no other process sees, and a look every 2 to 3 seconds
    costs a few file opens.
- **Consequence:**
  - Queued tasks start in no set order, and a start without `--wait` or a tick can take a freed slot first.
  - A queued task waits without a time limit and starts from its base branch as committed when its session starts.
    The caller cancels a task it no longer wants.
  - The queue survives the caller but not a reboot or a killed runner: such a task reads as `ended`, and a new start
    takes a new name.
  - There are six task states. The `wait` argument joins the property names a tool may take.
- **Rejected:**
  - A start that blocks until a slot frees (the issue's option 2): it ties up the caller and breaks the start's
    two-second promise.
  - A runner that holds a slot while it waits, or a count of queued tasks in the cap: either would let waiting work
    refuse running work.
  - A queue daemon or a FIFO across instances: a second process to keep alive, for an order the owner did not ask for.
  - Removing a cancelled queued task's record: it would drop the audit trail of a start a host agent made.
- **Amended (#78):** a queued task whose runner died never started its session, so a start of its name starts it
  again on its workspace instead of needing a new name (D-231).
- **Amended (#432, owner):** a queued task waits for a VM slot and its VM's memory too, through the one admission call of
  D-651. Its record says that the host has no room, without naming the holders.

### `emu task conflicts` reports conflicts between finished task branches before landing, read-only (#42) {#D-193}

- **Decision (owner):** option 1 of the issue only. `emu task conflicts [--json] [repo]` merges each finished task
  branch (imported under `refs/agent/<task workspace>/*`) against the host branch it would land on and against each
  other with `git merge-tree`, and reports the conflicting pairs and paths. A summary goes into `emu task ls` /
  `task_list` and `task_result`. No session runs, and no ref or work tree is written. The reconcile step (a rebase
  in a fresh session, the integration flow #277) stays deferred.
- **Reason:** a series of tasks is worked out in order only when the owner lands it, so a conflict between two
  workers, or with a host commit made after a task started, surfaced at the owner's landing. Found earlier, the
  orchestrator can re-prompt or restart a worker before the owner sees anything.
- **Decision (implementer):**
  - **What is checked.** Every branch of a task that is neither `queued` nor `running` (`waiting`, `ended`,
    `imported` and `refused` are finished: their refs no session is moving), as `importer.BranchStates` reads it. The
    host branch is the checked-out branch, which `emu land` lands into; with HEAD not on a branch no branch is merged
    against it, a note says so, and the pairs are still checked.
  - **What is left out.** A branch the checked-out branch holds: a `landed` one, and a `pushed` one (in
    `@{upstream}`, which says nothing of HEAD) whose merge against the checked-out branch leaves HEAD's tree. A branch
    that conflicts with one conflicts with the checked-out branch. Also a branch still at its task's seed commit,
    listed in `seeds`.
  - **The seed.** A task imports every branch of its workspace, the base branch it was seeded from included, so a
    task stacked on another task's unlanded branch reported that branch's conflicts as its own (found running the
    check on real tasks). The runner now records in the task record `seed`, the commit `refs/heads/<base>` names when
    the first session starts (a resume keeps the clone, so the seed stays); the workspace is seeded from it moments
    later. A branch whose tip is the seed holds none of the task's work. A commit on the base branch in between
    seeds the workspace instead; the recorded commit is then an older one of the branch, and a branch at it carries
    none of the task's work either. A task recorded before has no seed, and nothing of it is left out.
    **Amended (#70):** the record also keeps `trunk_seed`, the policy `base` branch's commit at the same moment, and
    a branch at either seed is left out (D-220).
  - **How.** `importer.Merger` runs the merge `emu land` works out (`git merge-tree --write-tree`, the host's filters
    and merge drivers off, `repo.DriversOff`), now shared with the landing's `mergeResult` and the landed check
    (`mergeTree`). The task branch is merged into the checked-out branch, and a later branch into an earlier one
    (tasks by name, branches by ref). Commits with no common history are a note, not a conflict.
  - **Output.** `--json` is `{repo, host, branches, seeds, conflicts, untrusted, notes}`; a side is `{host, task, branch,
    commit}` and a conflict `{a, b, paths, path_count}`, at most 20 paths (`importer.MaxConflictPaths`). Branch names
    and paths are session text, so the object is untrusted and the text form fences the conflict lines. The command
    exits 0 whatever it finds.
  - **Summary.** `emu task ls` / `task_list` entries get `conflicts`, a count, and `emu task result` / `task_result`
    gets `conflicts`, the list of the task's own conflicts (the orchestrator needs the paths to re-prompt a worker,
    and has no shell to run the command). Both are null while the task is queued or running, when its branches could
    not be read and when none of its merges could be worked out; a single merge that fails is a note. The check runs
    only when the answer holds a finished task, and `task_result` runs only the merges of its own task's branches
    (and of other tasks' pushed branches, to know whether HEAD holds them), linear in the branches. There is no tool
    of its own on the control surface.
  - **Cache.** Each pair's answer is kept in `$EMU_STATE/conflicts/<repo slug>.json`, keyed by the two commits and
    versioned by the rule, as D-158's landed check is (the two now share `pairCache`). A failure git reported (no
    common history) is kept too, so such a pair is not merged again; a timeout is not. A full check keeps only the
    pairs it asked about; `task_result`'s keeps the others. `emu rm` of the repo deletes the file with the landed
    cache (D-173).
- **Reason (implementer):** a call costs one merge per branch and one per pair, quadratic in the branches, and
  `task_list` and `task_result` run it on every answer; tasks whose branches are never landed stay in the check
  until they are removed. A merge answer is a function of the two commits under a fixed rule, so a kept answer is
  never stale.
- **Consequence:**
  - Pairs are checked two at a time: branches that merge cleanly pairwise can still conflict when landed one after
    another, and `emu land` works every merge out again.
  - `git merge-tree` writes the merged trees into the host repo's object store, as `emu land`'s own check does.
  - The host guide tells the host agent to tell the owner about a conflict before asking for a landing, and that a
    follow-up through `task_send` cannot bring host commits into a task's workspace.
- **Amended (#71):** a branch another finished task's branch holds as rebased or squashed copies is superseded and
  left out too, listed in `superseded` (D-301); a branch rebased or squashed into the checked-out branch is landed by
  the patch-id rule. A follow-up through `task_send` with `base` now continues from a host branch (D-300), so the
  guide names it.
- **Rejected:** the reconcile step in a session (the owner's decision: deferred, #277); a tool of its own on the
  control surface (the summary in `task_list` and `task_result` answers the orchestrator's question); a non-zero exit
  on a conflict (a conflict is a finding, not a failure of the command).

### `emu land --push` pushes one confirmed commit to an emu-named branch for a pull request (#43) {#D-194}

- **Decision (owner):** the first cut of docs/design/pr-landing.md, "confirm, then push only" (section 6), with every
  recommendation of its section 8.2: the flag is `--push` (`--pr` later means push and open, and never changes
  meaning); CI configuration is refused unless the repo allows it; "Diff not read" is said, never enforced, for local
  landings too; the keys are repo-only `push_remote` and `push_repo`; LFS pointers are refused; the base is the
  checked-out branch's upstream on `push_remote`; the import lock is held during the push; the window lists closing
  keywords. D-045 and D-128 carry the amendment text of section 8.4.
- **Decision (implementer):**
  - **Command.** `emu land --push [--task NAME] --branch B [repo]`. `--push` with `--apply`, a second `--branch` or
    `--abort` is a usage error; a series stays local (D-157). The branch stays a flag (D-149).
  - **Policy.** `push_remote` (a git remote name), `push_repo` (owner/name), `push_allow_ci_changes` (default false)
    and `ci_paths` (literal paths, as `block_paths`) are repo-only. `--push` refuses unless both of the first two are
    set, naming the policy file. `gh_host` (global) is the host the URLs must name. `emu policy show` lists them.
  - **Names.** The source is the confirmed commit's full object name; the destination `refs/heads/emu/<task>/<sha12>`,
    `emu/land/<sha12>` for the repo's own workspace. The session's branch name reaches no argument, ref or URL.
  - **URLs.** `git remote get-url --all` and `--push --all` must each return exactly one URL, in the form
    `https://`, `ssh://git@` or `git@HOST:` that names `push_repo` on `gh_host` (`ghctx.ParseRepoURL`, compared as
    `Repo.Same`). A URL with credentials in it is refused, and none is printed (`ghctx.ShowURL`).
  - **Only the session's commits.** The base is fetched alone (`fetch --no-tags`, hooks off) before planning and
    again under the lock after the window. R (`rev-list <commit> ^refs/remotes/<remote>/<base>`) must equal S (the same
    `--not` every host ref outside `refs/agent/` and `refs/remotes/<remote>/emu/`); the refusal names the commits in R
    alone and the local landing. After the second fetch R must be the list the window showed. The tracking refs of
    the remote's `emu/` branches are left out: git push leaves one per push, holding only what a confirmed push
    published, and it outlives the remote branch, so it would refuse a new push of a tip whose branch the owner
    deleted.
  - **CI and LFS.** A path under `.github/workflows`, `.github/actions` or `ci_paths`, changed by the push's net diff
    from the merge base or by one of its non-merge commits, refuses without `push_allow_ci_changes`; with it the
    window shows the list first, as "Runs in CI with the repository's secrets when pushed". A new LFS pointer among
    the push's blobs refuses.
  - **`emu-land-confirm/3`.** The document gains `target` (`local`, or `push` with mode `push`), `publish` (remote,
    push URL, repo, host, base, head) for a push, and two lists on every landing: `ci_config` and `closes_issues`
    (each issue reference after a closing keyword in the commits' messages, with the keyword and the commit).
    emu-confirm refuses a push with more than one landing, a head that is not `emu/<task or land>/<sha12 of its
    commit>`, or a publish field it cannot check, and a local landing with a publish block. It writes the push's
    wording and prompt reason (`push [unread ]commit <sha12> to <owner/name>`) itself. Its answer adds `target`; emu
    pushes only for an answer naming exactly the planned commit with target `push`, and lands only for target
    `local`.
  - **The push.** `git -c core.hooksPath=/dev/null -c core.fsmonitor=false push --no-verify --porcelain
    --recurse-submodules=no --no-follow-tags <remote> <commit>:refs/heads/emu/...`, with the owner's credential
    helper or ssh agent. The quarantine (D-104) is checked before planning and again under the lock immediately
    before the push. The host tree is neither read nor written, so a dirty tree does not refuse.
  - **Journal and rerun.** The land journal (D-150) with mode `push`, steps `started` and `pushed`, and a publish
    block. A rerun first checks that the remote's effective URLs still name the repository and that the push URL is
    the journaled one, else it refuses, keeps the journal and asks nothing: the question runs with the owner's
    credentials. It then asks `git ls-remote <remote> refs/heads/<head>`: the commit there is recorded once (by
    `land_id`) with no window; no ref drops the journal and the push goes ahead only behind a new confirmation;
    another commit refuses naming `--abort`; an unreachable remote refuses and keeps the journal. `--abort` drops the
    journal and prints the remote branch if it exists (when the URL check passes), changing nothing on the remote. A
    push that fails is asked about the same way: the journal goes only when the remote says the commit is not there.
  - **Record and state.** A `land` line with mode `push`, `push_repo` and `remote_ref` (`workspace.NoteTaskPush`),
    and an entry in `$EMU_STATE/published/<slug>.json`, kept by `emu rm` as the verify record is. The branch state
    `published` comes from that entry for the exact tip, between `reviewed` and `landed`, and still offers a local
    `land`; once the owner merges on GitHub and fetches, `pushed` applies (D-158). A later `emu land --push` of a
    published tip that `ls-remote` confirms, after the same URL checks as a push, prints the push again without a
    window.
  - **Output.** The remote branch and commit, the compare URL (`https://<host>/<owner>/<name>/compare/<base>...<head>
    ?expand=1`, each path segment percent-encoded) and that `gh pr merge --match-head-commit <commit>` merges only the
    confirmed head. `--json` adds `pushed`.
  - **Control surface.** `task_land_request` returns `owner_step_push` beside `owner_step` when both keys are set; its
    note says the owner chooses. `emu host serve` never pushes; the host-agent guide says the agent never pushes and
    may offer the step.
- **Reason:** the push has the same gate as a local landing (R6): a window no other process can answer, covering
  exactly what is published, with every value that reaches git chosen by emu or host policy. Hooks stay off because
  the repo's pre-push hook would run scripts the branch may have changed, on the host, with the owner's credentials;
  CI is the gate after the confirmation. Refusing commits the owner holds keeps the push from publishing unpushed host
  work. Refusing CI changes keeps the owner's `branches-ignore` and environment rules in force, since an `on: push`
  workflow comes from the pushed commit. Holding the lock keeps an import from moving the refs the push checked.
- **Consequence:**
  - What a pushed branch gets from CI is decided by the owner's GitHub settings, which emu cannot see; the reference
    lists the advice of docs/design/pr-landing.md section 3.5.
  - A commit stacked on an earlier push's commit can be pushed: the earlier commits are in R and the window, and the
    tracking ref of the earlier `emu/` branch does not refuse them. A commit on another remote's branch still does.
  - Left to the owner's live check (section 10 of the design): GitHub's behaviour for pushed branches and closing
    keywords, the compare URL, and that the `/3` window opens and authenticates as `/2` did.
- **Rejected:** `--pr` now (it would change meaning later); flagging CI changes only (the branch could name any secret
  or drop `branches-ignore`); refusing an unread commit (an agent in a pseudo-terminal passes a terminal step, D-149);
  a `push_base` key (the upstream is the branch a local landing lands into); `git lfs push` without its hook (not yet
  checked live); releasing the lock during the network push.
- **Amended (#76):** a local action outside `.github/actions`, or a script a workflow runs, is CI configuration only
  when `ci_paths` lists it; emu does not parse the workflows to find them (D-290).

### Decision IDs increase in file order and may have gaps, so parallel branches take ID blocks (#74) {#D-200}

- **Decision (owner):** option 1 of the issue. Decision IDs must be unique and increase in file order; they need not
  be contiguous. Whoever starts parallel branches hands each branch its own block of IDs.
- **Decision (implementer):**
  - `checkDecisions` (`decisions_test.go`) reports a repeated ID and an ID lower than the one before it in file
    order, and accepts a gap. The index check still covers every ID up to the highest, so an entry after a gap that
    the index leaves out still fails.
  - A branch that lands after one holding a higher ID keeps its numbers: its entries move up before the first entry
    with a higher ID, and its IDs go into each topic line in numeric order (the rules under "IDs and index").
  - An unused ID of a block stays unused; IDs are still never reused or renumbered.
- **Reason:** with contiguous IDs, a branch could take an ID only once every branch holding a lower one had landed.
  Two parallel branches that both took the next ID collided, and the one landing second had to be renumbered by
  hand, citations included. With blocks, each branch's IDs are fixed when it starts and stay valid in any landing
  order, while the test still catches a duplicate.
- **Consequence:**
  - Gaps in the sequence are normal and say nothing about a retired entry; a retired entry keeps its heading (D-001
    to D-194 are contiguous because they were assigned one at a time).
  - Landing parallel branches can still conflict textually at the end of the file and on the topic lines; the
    resolution keeps both sides in ID order and changes no number.
- **Rejected:** a placeholder ID (`D-NEW-<branch>`) renumbered by a merge step (a helper script and a step every
  landing must run, and citations that are not stable until then); keeping IDs contiguous and having orchestrators
  assign them to stacked branches (branches could no longer land in any order).

### A task lists as its branches only those not at a commit it was seeded with (#70) {#D-220}

- **Decision (implementer):** the issue's "at least report" option. A task's import still brings back every branch of
  its workspace; `emu task ls`, `status` and `result` (and `task_list`, `task_status`, `task_result`) leave out of
  `branches`, the folded verify result and the land steps each branch whose tip is a commit the task was seeded with,
  and list those as `unchanged` (`{branch, commit}`; a count in `ls`; one line of session text without `--json`).
  `task_review` lists them in `unchanged` too and refuses one as its `branch`, and `task_land_request` refuses such a
  branch. `emu import`, `emu review --task` and `emu land --task` are unchanged.
  - **The seeds.** The first session records, beside `seed` (D-193), `trunk_seed`: the commit the repo's policy
    `base` names when the session starts, which the seed bundles and writes as `refs/remotes/origin/<base>`. A session
    that makes a local branch of it (`git branch main origin/main`) brings that branch back untouched. Those are the
    only host commits a seed carries as branch tips, so they are the commits a branch can sit at without the task
    having written anything; a branch at either is unchanged whatever its name (`workspace.Task.AtSeed`).
  - **Old tasks.** A task recorded before #42 has no seeds and one recorded before #70 no `trunk_seed`; their
    branches are listed as before, with nothing left out.
  - **One rule.** The conflict check (D-193) uses the same `AtSeed`, so a branch is a seed there exactly when it is
    unchanged here.
- **Reason:** a task stacked on another task's branch, or one whose session checked out the trunk, reported "2
  branches" for one branch of work, offered land steps for branches it never touched and, before D-193's seed, checked
  them for conflicts as its own. Filtering what is reported fixes every place the orchestrator reads from, with no
  change to the import's checks: the import writes, verifies and scans every ref it writes, and an owner reviewing
  with `emu review --task` still sees all of them.
- **Consequence:**
  - A branch the task created and never committed on is unchanged too, and reported so.
  - A host agent reviews and asks to land only what `task_result` lists; the owner's `emu review --task` shows every
    imported branch.
  - A branch the session moved back to a seed commit (a reset of its own work) is reported unchanged, as it holds
    none of the task's work.
  - The unchanged branches still have refs under `refs/agent/<task workspace>/`, so `emu import`'s verify runs and
    `emu ls` still cover them.
- **Amended (#71):** a send with `--base` records `reset_seed`, the commit it reset the workspace to, and a branch at
  it is unchanged too (D-300). Superseded branches (D-301) are left out of `branches` and listed the same way.
- **Rejected:** leaving unchanged branches out of the import itself (the bundle's branch list is the import's unit:
  its checks, records and ref deletions would each need the task's seeds, for no gain to a reader of `task result`);
  matching a seed by branch name as well as commit (a branch of any name at a seed commit holds no work).
- **Amended (#88):** `trunk_seed` is the commit of the task's trunk, which its seed bundles as
  `refs/remotes/origin/<trunk>`: the policy `base`, else the repo's default trunk (D-330). A task of a repo with no
  policy `base` records one too, and a branch its session makes of that trunk is unchanged.

### One emu at a time brings the proxy up: a host lock around the render, compose run and health wait (#78) {#D-230}

- **Decision (implementer):**
  - Every emu process of an instance takes an exclusive `flock` on `$EMU_TMP/locks/proxy-up` (`proxy.lockUp`) before
    it touches the proxy's compose project, and holds it to the end: `proxy.Up` (every session start, `emu up`, a
    verify run, the VM route's proxy start) from rendering the proxy's files through the digest check, the compose
    runs and their health wait; `proxy.Recreate` (`emu reload`) from the render through its `--wait`;
    `proxy.DockerCompose` (`emu down`). The render moved under the lock: `proxy.Up` and `proxy.Recreate` take it as a
    function (`policy.RenderProxyConfig`).
  - A process that finds the lock held says `emu: another emu is starting or replacing the proxy; waiting for it` on
    stderr and waits. Once it holds the lock it plans afresh: it reads the running proxy's digest and health again,
    finds the proxy the first process brought up current, and pays only the quick check (`started` false), instead of
    running its own recreate on a plan made before the first one's.
  - The lock is per instance, as the proxy project is (`$EMU_TMP` is the instance's).
  - Each `docker compose` run inherits the lock's open file (`proxy.composeCmd`), as a task's runner inherits its
    machine slot. A run that outlives a killed emu so keeps the lock until it ends, and no other emu starts its own
    beside it (#275).
- **Reason:** two task starts at the same second after an upgrade both saw a proxy to recreate and both ran
  `docker compose up` on it. One lost the container name ("is already in use"), the other's run failed under it, and
  both sessions ended "did not start" while the proxy itself came up healthy. Taking turns makes the second start a
  no-op, which is what it would have been a moment later. The render is inside because it rewrites the files a
  proxy that is starting reads.
- **Consequence:**
  - A start waits for another emu's proxy start or recreate, which lasts a compose run and its health wait (seconds),
    or a whole `emu reload`. A start that finds the proxy up and current holds the lock only for the quick check.
  - The lock does not cover the Go module proxy's image build (`SetGoProxyImage`) or the rejoin of live session
    networks (`ReconnectProxy`), which tolerates a join that already exists.
  - `TestConcurrentUpsRecreateOnce` races two starts through a fake compose project that fails overlapping runs, as
    compose does; both start and the proxy is recreated once. The real two-start race is left to the integration run.
- **Amended (#337):** every join of the proxy or the Go module proxy tolerates one that already exists, a session's own
  and a verify run's too, since a rejoin may come first.
- **Rejected:** retrying a failed compose run (it still races, and a second recreate drops the first start's
  network); a lock around the whole session start (it would serialize every session's start, not only the proxy's);
  killing the compose run with its emu (a parent-death signal exists on Linux only and ends `docker` alone; the
  compose plugin it started goes on).

### A task whose session never started is tried again under its name: `start` without a conversation, `send` with one (#78) {#D-231}

- **Decision (implementer):** the issue asked that a task failing before its session starts, for a reason of emu's or
  the machine's, be retryable with `emu task send` or a restart, without a new name (see #75).
  - **Marking.** The runner records such an end `ended` with `start_failed` set in the task's record
    (`workspace.TaskStatus.StartFailed`): an error before the session ran (`emu.RunTask` failed: a proxy that did not
    come up, docker not answering, the policy refusing the options, a workspace check), docker's 125 or 127
    (`driver.SessionStartFailed`), a runner start could not spawn, and a queued runner that could not take a slot.
    A queued task whose runner died reads that way too. A cancel, a session that ran and failed, and a running task
    whose runner died (its session may have run) are not marked; a task start opened and never left a runner for
    (no state after a minute) counts as marked.
  - **Start again.** `emu task start NAME` (and `task_start`) of such a task with no conversation id starts it again
    instead of returning it: on its own workspace and base branch, with this start's prompt, tool and model, through
    the machine cap as a new start (refused when full, queued with `--wait`). It moves the task to `running` or
    `queued` under the repo's tasks lock, so of two starts at once one starts it and the other is told it runs. A
    `--base` other than the task's is refused. The start is recorded as a `start` action, and the line
    `task NAME: its last start's session never started; starting it again under its name` comes first.
  - **Send again.** A task whose resumed session never started keeps the conversation id of its earlier session:
    `emu task send` resumes it again, and a start of the name says to send instead.
  - **Offered.** `allowed_actions` of such an `ended` task list `start` (`emu task start NAME --prompt '<prompt>'
    REPO`) or `send` before the owner's import. A send to a task with no conversation is refused with the start as
    its `try:`.
- **Reason:** a start that loses a race on the proxy, or meets docker restarting, did nothing: no session ran and the
  workspace holds no work of it. Making the caller invent a new name for the same work leaves a dead task beside it
  and a workspace that is never used. Every other end still needs a new name, because a session that ran may have
  left work the next prompt would build on without anyone deciding so.
- **Consequence:**
  - A start again runs on the workspace the failed start prepared, as a send's session does; the task's branches and
    refs stay under its slug.
  - The record keeps the first start's `created` time; `updated_at` and the session record show the start again.
  - A start that keeps failing can be started again each time; the machine cap and each start's own checks bound it.
- **Rejected:** a separate `emu task restart` verb (a new verb for what `start` of the same name already means to a
  caller); retrying inside the runner (it would hide a failure that is not transient, such as a refused policy);
  marking every `ended` task retryable (a session that ran may have left work).
- **Amended (#342):** a `running` record with no pid, older than a minute, reads as `ended` and `start_failed` (unless
  cancelled): no runner was recorded, so no session ran. A `running` record whose recorded runner is gone stays
  unmarked.

### A task command run in a linked worktree names its main checkout's tasks (#54) {#D-240}

- **Decision:** tasks belong to the repository and are recorded under its main checkout. Every command that names a
  task by its repo resolves a linked worktree with no `[repo]` table of its own to its main checkout first
  (`Policy.TaskRepo`): `emu task start`, `ls`, `conflicts`, `status`, `result`, `send`, `cancel` and the runner, the
  `--task` of `emu import`, `emu review`, `emu verify` and `emu land`, and the control surface (`emu host serve`).
  - The match is D-115's: the work tree's `.git` is a file, its common git directory is exactly `<main>/.git`, and
    `git worktree list` in the main checkout names it, with hooks and fsmonitor off and a 10-second limit. The checks
    live in `internal/repo/worktree.go` (`LinkedCommonDir`, `ListsWorktree`, `MainCheckout`); the policy's worktree
    match uses the same functions. Anything else keeps its own tasks: a main checkout, a submodule, a worktree of a
    bare repo, a directory whose `.git` file names a repo that does not list it.
  - A worktree the owner gave a `[repo]` table of its own keeps its own tasks, under that table (#54 review). Every
    policy lookup of a task, from its start check through its sessions, sends, import, verify, landing and push, keys
    by the repo the task is recorded under, and the table that applies to a worktree without one of its own is its
    main checkout's (D-115). So the table a start is checked against in a worktree (`emu.TaskOptions` on the work
    tree the start ran in) is the one the task runs on wherever it is looked at from, and a narrower worktree table
    is never widened to the main checkout's.
  - A quarantined worktree starts no task and sends no text (`emu task start`, `emu task send`, `task_start`,
    `task_send`), though the task it would reach is its main checkout's, whose own mark `workspace.OpenTask` and the
    session check (#54 review). Its read-only task commands and `emu task cancel` still work.
  - `repo` in the task documents and the repo the allowed actions name are the main checkout, so every next step
    works from anywhere. `emu task conflicts` merges against the main checkout's checked-out branch.
  - What stays the work tree's: `emu land --task` run in a worktree lands into the worktree's checked-out branch, as
    `emu land` lands into the work tree it runs in. `emu task start` run in a worktree seeds the task from the
    worktree's branch (a branch of the main checkout's repository too) unless `--base` names another, notes
    uncommitted changes in the worktree, and says the task is recorded under the main checkout. A detached worktree
    must name `--base`. A control surface started in a worktree listens on the worktree's socket, which its host
    profile names, and starts tasks as `emu task start` run there does.
- **Reason:** an orchestrator works in one linked worktree per issue. With the task records keyed by the worktree's
  own path, `emu task status NAME` there said `<worktree> has no task NAME`, and `emu task ls` an empty list, though
  the task existed; each command needed the main checkout's path. The branches, the import refs and the import lock
  are already the repository's, shared by its worktrees; only the record key differed.
- **Consequence:**
  - A task record kept under the own slug of a worktree with no table of its own is reached by no task command;
    `emu ls`, `emu rm` and `emu gc` still list and remove its workspace, and `emu quarantine` of the worktree still
    marks it.
  - `emu quarantine` stays per work tree: quarantining the main checkout covers every task of the repo, wherever it was
    started, and stops new ones; quarantining a worktree marks the worktree's own workspace and stops starts and sends
    run in it, not the main checkout's running tasks.
  - Adding or removing a worktree's own `[repo]` table moves which tasks its task commands reach: the worktree's own,
    or the main checkout's.
  - A worktree keeps its own workspace, slug, session record and policy lookup (D-115) for `emu run`; the task
    records are the one exception.
  - A command run in a worktree runs up to two small git reads to decide; a main checkout's `.git` directory ends
    the check without git.
- **Rejected:**
  - Refusing in a worktree with a message naming the main checkout: every caller in a worktree would still have to
    pass the main path to every command.
  - Seeding a task started in a worktree from the main checkout's HEAD: the caller sees the worktree's branch as
    "the branch HEAD is on", and the start did that before.
  - Keeping the worktree's own tasks beside the main checkout's: two task lists for one repository, which is what
    hid the tasks.
  - Checking a start against the worktree's own table while recording the task under the main checkout: the runner,
    a send, the import, verify, landing and push all key their policy lookups by the recorded repo, so the session
    would run on the main checkout's table, not the one the start was checked against. Keying those lookups by a
    second, recorded work tree would split each of them between two tables.

### A task start refused by the repo's old workspace record names emu rm of that workspace (#72) {#D-250}

- **Decision:** `workspace.OpenTask` keeps refusing a new task while the repo's own workspace record names another
  repository (other root commits, D-094), but with a refusal of its own (`wsRecord.refuseOtherRepo`). It says the task
  was not started, that the old workspace was seeded from another repository (a new clone at the path, or history
  rewritten since) and that its record blocks every task of the repo, and its `try:` is `emu rm <repo slug>`, which
  removes that workspace and its tasks. Admit's refusal (`repo.CheckIdentity`), which `emu run`, `import` and `sync`
  still give, is unchanged. OpenTask now reads the record once for the quarantine mark and the identity, and the
  root commits once.
- **Reason:** the start gave Admit's message, which names `emu run --fresh`. That re-clones the repo's own workspace
  in an attended session, which a host agent starting a task neither runs nor asked for, and the message did not
  say why a task with a workspace of its own was refused.
- **Consequence:**
  - A rewritten history blocks every new task until the owner removes the old workspace. `emu rm` asks first, needs
    `--force` for the old workspace's unimported commits and still refuses an old task's unimported work (D-156), which
    `emu import --task` cannot bring back while that task's record names the old root commits;
    `emu rm --force <task workspace>` discards one.
  - `emu run --fresh` also takes the record over and so unblocks task starts, but the refusal does not name it.
  - A used task name is still returned as it stands before the identity is compared, as before.
- **Rejected:**
  - Checking only the task's own workspace identity: the repo's tasks are keyed under its slug, and `emu rm` and
    `emu quarantine` of that slug cover them, so the old repository's tasks and the new one's would mix under one
    slug and one removal.
  - A one-step archive (`emu rm --archive DIR`) that saves the old workspace's commits before removing it: an export
    path to a host directory on both routes, larger than this fix; left for a separate issue.
- **Amended (#83):** the refusal also names `emu rm --archive DIR <slug>`, which saves the old workspace's and its
  tasks' commits as bundles before removing them; the try line stays `emu rm <slug>` (D-320).

### `emu task ls --wait` is `task_list`'s wait for a shell, and its exit status says whether a task finished (#53) {#D-260}

- **Decision:** `emu task ls` takes `--wait DUR` and `--names NAMES`, the CLI form of `task_list`'s `wait_seconds` and
  `names` (D-190, D-192). One wait serves both: `task.Host.ListWait`, which `task_list` now calls too.
  - `--names` selects tasks by name, separated by commas or spaces, and may repeat; a name the repo lacks when the
    command begins refuses it. Without `--wait` it only selects.
  - `--wait DUR` takes what `emu run --timeout` takes (`90m`, `8h`, `30s`, seconds; more than 0). It watches the
    selected tasks that were `queued` or `running` at the start, whatever `--state` lists, and returns when one is
    neither or `DUR` is up, polling the records every 250 ms as the surface does. A removed record counts as
    finished.
  - It prints the list as `emu task ls` does: `--json` prints `task_list`'s object, with `finished`; text ends in one
    line saying which tasks finished or why none did. Without `--wait`, `emu task ls --json` has no `finished`.
  - Exit status: 0 when a task finished, 3 when the wait ran out, 4 at once when no selected task was queued or
    running. Refusals stay 1 and usage errors 2.
  - No cap beyond `DUR`.
- **Reason:** a host orchestrator that is a shell, not an MCP client, had to poll `emu task status --json` per task in
  a sleep loop. The 120 s cap protects the control surface's one connection (D-168); a CLI wait holds only its own
  process, which the caller can kill.
- **Consequence:**
  - A shell blocks on N tasks with one command per finished task: exit 0 means act on `finished` and call again, 3
    means call again, 4 means nothing is left to wait for. 4 differs from 3 so that such a loop ends instead of
    spinning once every task has finished.
  - The exit table in the reference gains 3 and 4, for this command only.
  - emu still orchestrates nothing (design section 10.4).
- **Rejected:** `emu task wait NAME... [--timeout D]` (a second command for what `task ls` and `task_list` already
  answer, as D-190 turned down a `task_wait` tool); exit 1 when no task finished (a shell could not tell a wait that
  ran out from a refusal); one status for a wait that ran out and one with nothing to wait on (a loop that calls again
  on it would spin); keeping the 120 s cap on the CLI (nothing shared to protect, and a cap forces the loop the issue
  removes); Go's `time.ParseDuration` syntax (emu's other duration options take `90m`, `8h`, seconds).

### `emu doctor --task REPO` and a checklist say what a repo's tasks need before the first one (#73) {#D-270}

- **Decision (implementer):** what a repo's tasks need from the owner is one checklist, "Running tasks for a repo" in
  docs/reference/host-agents.md, and one check, `emu doctor --task REPO`. The check adds a `tasks` group to
  `emu doctor`'s report:
  - `task start` runs `emu.TaskOptions`, the policy checks of `emu task start`, on a probe prompt without starting
    anything. It is ok when a start would run the policy `tool`, or, with no usable `tool`, when a start naming a
    tool from `task_tools` would. Otherwise it is missing with the refusal's text and the `tool` line to add. It is
    the group's only required check, so `emu doctor --task` exits 1 when no task of the repo can start.
  - `worker network` names `task_net` and its source, and one line per language the repo's tracked files show
    (`repo.DetectLangs`: go, node, python, rust, elixir, swift) says how a `dev` worker reaches that registry, or, on
    `llm`, that it reaches none, with `task_net = "dev"` as the fix.
  - `caps` (the repo's `mem`, `cpus`, `timeout`, `min_free` and the global `machine_cap`, with sources), `verify`
    (missing when unset) and `proxy` (missing when the running proxy serves an older allowlist than this emu and
    policy render, fix `emu reload`; `policy.StaleProxyWarning`) are advice and never change the exit status.
  - The host-agent guide gets a section naming the same keys. A confined host agent relays what emu itself says
    about a repo's task setup (a `task_start` refusal and its `try:` line, or `emu doctor --task` output the owner
    shows it), and only that; it never recommends widening `task_net`.
- **Reason:** dogfooding #38 found each first-run step only by failing: a start refused for a missing `tool` or
  `task_tools`, a Go repo's task on the default `llm` that had no `GOPROXY` and found out only inside the worker, a
  stale proxy after an upgrade refusing starts while other tasks ran, and an unbuilt image. Running the start's own
  policy checks, rather than a copy of them, keeps the check from drifting from what `emu task start` refuses. Detecting
  the languages from tracked files (as build-output detection already does) is what lets the check say "go test
  cannot fetch modules" before a task runs, not after.
- **Consequence:**
  - `emu doctor` without `--task` is unchanged. With it, the host checks run as before and the group follows them;
    `--json` carries the group's checks with route `tasks`.
  - The check reads the policy and the repo's tracked files; it starts no session and changes nothing. The proxy line
    asks Docker for the running proxy's digest label only.
  - The advice lines use the `missing` state with `required` false, as the macOS checks do, so a reader sees a fix
    for each without the exit status changing.
  - The guide's "never suggest a widened network profile" stays. The agent may relay what an emu refusal or doctor
    line says, including the key it names, but a handoff note, verify output or other task output never triggers
    naming a key: that text is session-authored, and a prompt-injected task could otherwise steer the agent toward
    recommending `dev` and its GitHub egress (review of #73).
- **Rejected:** a line in `emu policy show` (its settings are key, value and source; "can a task start" and "what does
  the worker reach for Go" are derived answers with a fix, which is doctor's shape); defaulting `task_net` to `dev` for
  repos whose languages need a registry (widening a task's egress stays the owner's explicit choice, D-137); a
  separate `emu task check` command (a second place for host-readiness checks beside `emu doctor`).

### `emu task send` continues a task whose session exited non-zero, on the same workspace and conversation (#75) {#D-280}

- **Decision (owner, #75):** a send is accepted for an `ended` task whose session ran and exited non-zero, as for a
  `waiting` or `imported` one (D-151): it resumes the conversation id the record holds, in a new session on the task's
  own workspace, so an orchestrator can retry after a transient failure such as a provider's rate limit. Work the
  session left uncommitted is still in that workspace.
  - **Which ended tasks** (`workspace.TaskStatus.Resumable`): a recorded exit status other than 0, not a cancel, and
    not a session that never started (`start_failed`, D-231). Every limit of emu's (deadline, idle-timeout, oom,
    disk-floor, signal) counts, as does a tool that failed by itself. Still refused: a cancelled task (`cancel` stays
    set on the ended status of every task a cancel ended, and wins over `start_failed` when both would apply), a task
    past the waiting cap (exit 0), one whose runner died without recording an end, and one opened and never started
    (no exit status). The tool and conversation id checks of D-151 apply unchanged, so a session that ended before it
    printed an id is refused.
  - **With D-231.** D-231 already sends again to a task whose resumed session never started, and starts again one
    whose first session never started. The two decisions share one gate (`retryOf`, which `checkSendable` and the
    restart of `emu task start` both take an `ended` task through): `start_failed` with no conversation is a start
    (`retryStart`); `start_failed` with a conversation is a send again (`retrySend`); `Resumable` with a conversation
    is a send that continues (`retryResume`); anything else is neither. `start_failed` and `Resumable` exclude each
    other, so docker's 125 or 127, recorded as the exit status of a session that never started, is never taken for a
    session that ran and failed, and a task is never offered both a start and a send. A resume that never started
    after a send of this decision is `start_failed`, and the next send is D-231's.
  - **Actions.** `allowed_actions` of an `ended` task list at most one of `start` and `send` before the owner's
    import: `start` when `retryOf` says start, else `send` (`emu task send NAME --text '<text>' REPO`) exactly when
    the send would be accepted (`checkSendable`). `emu task start` of the existing name says that a send continues
    it, or, for D-231's case, that a send tries it again.
  - **The window.** A send before the retry time a rate-limited session recorded (D-281) is accepted; `send` prints a
    note naming the time. The time is read from the session's output, and a changed key or plan can lift the limit
    earlier; the provider refuses a request that is still too early.
- **Reason:** a task that a 429 stopped after two hours of work could only be imported by the owner (an import takes
  commits, and the work was uncommitted) or redone by a new task. The resume mechanism of D-151 already keeps the
  workspace and conversation; only the state gate kept it from applying.
- **Consequence:** a failed task can be resumed any number of times, each a new session holding a machine slot; a
  task whose failure is not transient fails again. Its clean end imports as any task's does.
- **Amended (#71):** `send --base` (D-300) takes only an `imported` task, so a send that continues a failed task this
  way never resets its workspace; the owner imports the task first to continue it from a host branch.
- **Rejected:** resuming only tasks with a recorded provider error (the cause is session text, D-281, and other
  failures, such as a deadline reached mid-work, are worth continuing too); refusing a send before the recorded retry
  time (session text would then gate an action, R5); resuming cancelled tasks (the owner's cancel would not hold).
- **Amended (#257):** a cancelled task with a conversation is resumed too, by the owner alone when the owner cancelled
  it (D-563).

### A session's last provider error is recorded as the task's cause, with the retry time its output gave (#75) {#D-281}

- **Decision (owner, #75; implementer for the reading):** when a task's session exits non-zero by itself (no
  `end_reason`), the runner records the model provider's error the tool's structured output ended on: `cause`, one of
  `rate-limit` (the provider's rate or usage limit, HTTP 429) and `provider-error` (it failed or was overloaded: 500,
  502, 503, 504, 529), and `retry_at`, when that output said the provider takes requests again. `emu task status`,
  `result` and `ls` (and `task_status`, `task_result`, `task_list`) return both, `null` otherwise; the detail says it
  in words (`the session exited 1 (rate-limit: the model provider refused requests for its rate or usage limit, retry
  after 2026-12-14T17:24:00Z); nothing imported`), the text forms add `cause: rate limited, retry after ...`, and an
  `ls` line reads `task NAME: ended (rate limited, retry after ...), started ...`.
  - **Reading** (`tool.Capture`, which also reads the conversation id): the last error event wins, and an event that
    shows the session went on past it clears it.
    - claude's `--output-format json` result with `is_error`: its `api_error_status`, else its `result` text;
      `usage limit reached|<unix seconds>` gives the retry time.
    - codex's `turn.failed` (`error.message`) and `error` (`message`) events; `turn.completed` clears.
    - omp's `auto_retry_end` (`success`, `finalError`, whose `Provider requested Nms wait` gives the retry time) and
      the assistant's `message_end` (`stopReason` `error`, `errorMessage`); a retry that succeeded or a later turn
      that did not fail clears.
    - The text is classified by fixed words (`rate_limit`, `usage limit`, `too many requests`, `resource_exhausted`,
      `overloaded`, `service unavailable`, ...) and status codes standing alone. Other retry forms read: `try again
      in N s|m|h`, `retry after N ...`, `retry_after: N`. A retry time before the output was read or more than a week
      after it is dropped; one given only as a local clock time (codex's `try again at 3:04 PM`) is not read.
  - A limit of emu's that ended the session (`end_reason`) is the cause shown; no provider cause is recorded then.
- **Reason:** a task a 429 stopped read only `the session exited 1; nothing imported`; the cause was in a 22 MB log.
  The tools already print the error in the structured output a task runs them with (D-151), so the runner reads it
  where it reads the conversation id, with no second pass over the log.
- **Consequence:**
  - The cause and its time are read from text the session printed, so a session can forge them. They are emu's fixed
    words and a parsed time, shown outside the fenced session text, and they decide nothing: send is offered for any
    non-zero exit of a session that ran (D-280; one that never started is D-231's) and never waits for `retry_at`.
  - A provider message emu does not recognise records no cause; the task still reads `ended` and can be resumed.
  - The capture parses every line of the tool's output, not just until the id; lines without an event's marker are
    not decoded.
- **Rejected:** reading the runner's log after the session (a second pass over a log that reaches tens of MB, and it
  holds the runner's own lines too); a cause for gemini (no structured output, D-151); a new task state
  (`rate-limited`): the six states (D-140) stay, and the cause is a field beside `end_reason`.

### The guide tells a session to commit work in progress at checkpoints (#75) {#D-282}

- **Decision (owner, #75):** `emu-guide.md` (`internal/guide`) tells the agent to commit work in progress at each
  checkpoint, not only at the end, with a `wip:` commit squashed before it finishes allowed, because a session can stop
  without warning (a provider's rate limit, a time or memory cap, a crash) and an import takes commits only.
- **Reason:** the task in #75 stopped after two hours with all its work uncommitted, so neither the automatic import
  nor the owner's took anything.
- **Consequence:** a session that follows it leaves importable commits when it stops; the owner may see `wip:`
  commits in an import of a session that stopped before it squashed them.
- **Amended (#462):** an import does take uncommitted work, as `emu-wip-export`, and `emu land` leaves that branch out
  unless it is named. The guide gives that as the reason to commit.

### `emu land --push` reads no workflow to find local actions; `ci_paths` lists those the owner wants refused (#76) {#D-290}

- **Decision (implementer; the owner had not chosen between the issue's two options):** the CI-change refusal of
  `emu land --push` (D-194) still covers `.github/workflows`, `.github/actions` and the repo's `ci_paths` alone. emu
  does not parse the base's workflows for the local actions (`uses: ./…`) and scripts they run. The reference says,
  beside `ci_paths`, that a local action outside `.github/actions` (`uses: ./tools/action`, a root `action.yml` for
  `uses: ./`), a script a workflow `run:`s and the files they run count only when listed there, with an example.
- **Reason:**
  - The refusal closes A2w of docs/design/pr-landing.md (section 6.5): a pushed commit's workflow files decide the
    triggers, branch filters, token permissions, environments and secrets a job gets. A local action decides none of
    them. It is a step of a job the base's workflow defines and gets what that job hands it, as a changed test,
    `Makefile` or script does (A2, section 3.3 item 1). Refusing local actions alone would leave the rest of A2 open
    while looking as if it covered it; the owner's GitHub settings (section 3.5) are what limit A2.
  - Finding `uses: ./…` reliably needs a YAML parser. The module's one dependency is the TOML parser (D-039), whose
    entry turned down an in-house subset; a line scan misses flow mappings, anchors and quoted keys. A parse would
    still miss what an action runs outside its own directory and every script a `run:` names.
- **Consequence:**
  - An owner who wants a local action's or a script's changes read before a push lists its path in `ci_paths`; the
    push then refuses it unless `push_allow_ci_changes = true`, and the landing window lists it as CI configuration.
  - `.github/actions` stays in the built-in list, as the usual home of local actions.
- **Rejected:**
  - Parsing the base's `.github/workflows`, and the composite `action.yml` files they reach, for `uses: ./…` and
    treating those paths as CI configuration: a new YAML dependency or an in-house parser, for part of A2.
  - Refusing a change to any file a workflow runs: every test and build file is one, so nearly every push would
    refuse.

### `emu task send --base BRANCH` resets a task's workspace branch to a host branch before the resume (#71) {#D-300}

- **Decision (owner):** both options of the issue; this entry is the first, D-301 the second. `emu task send --base
  BRANCH` resets the task's workspace branch to a host branch before resuming, recorded in the task record.
- **Decision (implementer):**
  - **What is reset.** The branch the workspace clone has checked out (or its detached HEAD), to the commit host branch
    BRANCH names when the resumed session's runner starts: `git reset --hard`, after uncommitted changes to tracked
    files and untracked files that are not ignored are kept as one stash entry (`git stash push --include-untracked`),
    so no path the commit tracks overwrites one of them; ignored files stay. The next export carries the entry as
    `emu-stash/<n>` (D-167). The workspace's other branches are left as they are. The sync script checks `RESET` is a
    full object name again before it uses it.
  - **How.** The runner, before the session (`emu task runner --resume --base BRANCH`), runs `emu.ResetTask`: the sync
    of `emu sync --branch BRANCH` (the policy `base` refreshed with it) under the workspace lock, with the commit passed
    to the sync script as `RESET` (`driver.Driver.Sync` gained the commit). The container route resets at once in the
    sync's helper container; the macOS VM route queues it beside the sync bundle (`<sync>.reset`), and the session
    applies it before the tool starts, as every queued sync.
  - **Only an imported task.** `send --base` refuses a branch the host repo lacks, and a task that is not `imported`:
    a waiting task's work is not imported yet, and an ended one's may not be, so the reset would leave commits behind
    that no export carries. The `try:` is the owner's `emu import --task`, which makes the task `imported`.
  - **With D-280's gate.** `--base` is a check after `checkSendable` (`checkBase`), never a way past it: a task send
    refuses is refused with or without `--base`, with the same refusal. Of the `ended` tasks `retryOf` lets send take,
    neither is `imported`, so `--base` refuses both: a session that ran and exited non-zero (`retryResume`) imported
    nothing, and its refusal says so (`task NAME's session exited N, so nothing of it was imported`); a resumed session
    that never started (`retrySend`) may have followed a waiting task. A send without `--base` continues either on its
    own work, as D-280 and D-231 say; the owner's import first, then `--base`, moves it to the host's version.
    `allowed_actions` are unchanged: no entry carries `--base`, a `send` listed for a waiting or `ended` task is the
    one `checkSendable` accepts (D-280) without it, and an `imported` task, the only one `--base` takes, lists none.
    Amended (#257): an `imported` task lists `send` too, without `--base` (D-563).
  - **Record.** The task record keeps `reset_base` and `reset_seed` (the branch and the commit); `workspace.Task.AtSeed`
    counts `reset_seed` beside `seed` and `trunk_seed`, so a branch still at it is listed `unchanged` (D-220). The
    session record's `send` line keeps `base`; `emu log` shows `--base BRANCH`.
  - **A failed reset.** One that fails on the host (workspace in use, a sync error) leaves the task `imported`, its
    `detail` saying the text was not delivered and why, so a send with `--base` can try again. On the macOS VM route a
    reset that fails in the guest fails the session's start, which a send may retry (D-231); `--base` then needs the
    owner's import first.
    **Amended (#309):** a reset records unmerged files with `git add -u` first, so the stash takes them. A queued sync
    without a reset that fails in the guest only warns, and the session starts.
  - **Surfaces.** The control surface's `task_send` takes `base`; the host-agent guide tells the agent to send with
    `base` to continue from a host branch that holds the task's work, and to say so in the text.
- **Reason:** dogfooding #38, an orchestrator rebased task branches on the host to stack pull requests; the next send
  resumed the worker on the old history, and its follow-up had to be cherry-picked onto the host branch. A squash
  merge on GitHub leaves every landed task in the same place. The sync path already brings a host branch into a
  workspace on both routes, so the reset is one step added to it, inside the same network-less helper.
- **Consequence:**
  - The resumed conversation still remembers the old history; the caller's text says that the branch was reset.
  - A reset that kept a stash entry brings it back with the next import, as a branch `emu-stash/<n>` of the task.
  - An ignored file at a path the commit tracks is overwritten, as `git reset --hard` does; stashing ignored files
    would take every build output with it.
  - The old commits stay reachable in the clone's reflog until git prunes them, and on the host under the task's
    imported refs until the next import moves them.
  - A later reset replaces `reset_seed`; a branch left at an earlier reset's commit is counted as work again.
- **Rejected:** a separate `emu task sync` verb (a send is the only point where the workspace's next session starts,
  and a reset without a session to use it would sit unseen); resetting a waiting task (its work would be lost to the
  import); checking out a new branch for the host's version (the agent would keep committing on the old one, which
  the import still brings back).

### A task branch whose commits are rebased or squashed copies reads as landed or superseded (#71) {#D-301}

- **Decision (owner):** patch-id detection: a task branch whose patches are all contained in the host branch (or in
  another task's newer branch) reads as landed or superseded in `emu task ls` and the conflict check.
- **Decision (implementer):**
  - **Patch ids.** `git patch-id --stable` of a diff with no context lines (so an id survives a rebase past nearby
    edits), renames, external diffs and textconv off and binary changes in full (`importer.Patches`): one per non-merge
    commit of the branch that the other side does not reach, and one for the branch's whole change since the merge
    base. A branch's work is held by another line of history when each of its commits' ids is among that side's own
    commits' ids (a rebase or cherry-pick), or one of them has the whole change's id (a squash). A merge among the
    branch's commits that differs from each of its parents (in the paths checked: a conflict resolved in it, or the
    trunk merged in) has a change of its own that no id stands for, so with one only the squash rule applies (review
    of #71).
  - **Landed.** The landed and pushed checks (D-158) gain the rule as a third, after ancestry and the merge: it finds a
    rebased or squash-merged branch that later host commits changed again, which the merge saw as a conflict. Both
    sides are limited to the paths the branch changes (at most 256; a branch that changes more is compared whole), so
    a long trunk costs only the commits touching them. The cache version goes to 3. A landed branch is left out of the
    conflict check, as before.
  - **Superseded.** Among the branches the conflict check would merge, a branch of one task is superseded by a
    branch of another whose commits (measured against the checked-out branch) hold its work as other commits: not when
    that branch's tip reaches it, which is a branch stacked on it with the same commits, as D-220's stacked tasks are.
    Of two copies that hold each other, the task whose state emu recorded last (then the later name) supersedes. With
    HEAD not on a branch nothing is superseded; a branch whose ids git cannot work out is a note.
  - **Reported.** `emu task conflicts` lists `superseded` (each side with `by`) and leaves them out of the merges;
    `emu task ls` counts `superseded`, and `status` and `result` list them; all three leave them out of `branches`,
    the verify result and the land steps, as unchanged branches are (D-220). `status` now reads the other finished
    tasks' branches for it, unless the task has no branch of work left beside its unchanged ones. `task_review`,
    `task_land_request`, `emu review` and `emu land` are unchanged.
  - **Cache.** Each branch's patches are kept in `$EMU_STATE/patches/<repo slug>.json`, keyed by the pair
    (checked-out tip, branch tip) and versioned by the rule (`importer.PatchCache`, a pair cache as D-158's and
    D-193's); a call keeps the pairs it asked about. `emu rm` of the repo deletes the file with the other caches.
- **Reason:** the conflict check of #38 reported many pairs that were old and rebased copies of the same work, and a
  GitHub squash merge gives the trunk one commit whose tree holds a branch but shares no commit with it. The merge
  rule of D-158 already finds a squash the trunk has not touched since; once a later commit changes the same lines the
  merge conflicts, while the change itself is still there. Patch ids say that directly. A stacked branch is the same
  commits, not a copy, and the orchestrator lands it in order, so it stays a branch of its own.
- **Consequence:**
  - A branch whose work landed and was reverted since reads as landed, as `git cherry` would; the merge rule alone did
    not.
  - A copy that differs in any changed line (a conflict resolved during a rebase, a squash with more in it) is not
    matched, and the branch stays in the check.
  - A branch that merged the trunk in is matched only by a squash of its whole change: copies of its other commits
    leave the merge's own change out, so a rebase that drops the merge is not taken as holding it.
  - A listing computes the patch ids of a branch the check would merge (a few git processes) once per checked-out
    tip; the landed rule is cached with the landed check.
- **Rejected:** comparing trees or combined diffs with context lines (a squash rebased past nearby edits would not
  match); a patch-id rule only against the checked-out branch (a stacked rebase onto another task's branch is the case
  #38 hit); superseding by ancestry (stacked branches would vanish from `branches`).
- **Amended (#98):** a copy that differs in changed lines is still landed when one commit of the checked-out branch
  closes an issue the branch's commits close (or names the branch) and changes every file the branch changes
  (D-440); the patch-id rule stays the exact match.
- **Amended (#291):** a patch id has no line numbers, so a match counts only when the change is at the same place
  (`importer.PatchesIn`): merging the branch into the newest matching commit, with the branch's merge base given
  (`git merge-tree --merge-base`, git 2.40), must leave that commit's tree. A clean merge that adds something is another
  place. A conflict still counts as held: a neighbouring line differs, as after a rebase past a nearby edit, and only
  the id can tell. The merge is at the matching commit, since later edits conflict at the tip.

### `emu outbox --task NAME` reads, shows and files a task's drafts, and `task_result` names it (#84) {#D-310}

- **Decision (implementer):** `emu outbox` takes `--task NAME`. It reads the drafts from the HOME of the task's own
  workspace (`workspace.Task.Slug`), through the same backends and readers `emu task result` counts them with
  (`emu.HomeRoutes`, `emu.ReadOutbox`, as `emu.TaskDrafts`). `NAME` resolves as `emu import --task` resolves it,
  including from a linked worktree (D-240), and the task's record must still match its repo.
  - Listing, `--json`, `--show` and `--file` (with `--yes`, `--sum`, `--reviewed` and `--accept-secret`) behave as for
    a repo's outbox: the same secret scan, visibility fetch, confirmation, override gate and filed-once record.
  - The tracker is the repo's `issues_repo`, and `--file --yes` without a terminal needs the repo's
    `unattended_overrides` to name `outbox`: a task is the repo's work and has no policy table of its own.
  - The filed record and its lock are the task workspace's (`$EMU_STATE/outbox/<task slug>.json`, which `emu rm` of
    the task already deletes). The session record's `outbox` event carries the task slug, so `emu log` shows it as the
    task's.
  - **Amended (#93):** `--file` refuses while the task workspace or the repo's main checkout is quarantined (D-340);
    the task workspace's mark alone left a repo's quarantine short of its tasks.
  - Every command the outbox prints (the review step of a refusal, the held-draft error, `--json`'s `file` action)
    carries `--task NAME`; the listing's header names the task; `--json` has `"task"` (`""` for the repo's own).
  - `emu task result` (and `task_result`) appends `outbox`, `emu outbox --task NAME REPO`, marked `"owner_step": true`,
    to `allowed_actions` while `outbox_drafts` is above 0. No tool of the host agent's surface runs `emu outbox`, so it
    is the owner's step under D-177's definition.
- **Reason:** dogfooding #38 found that `emu task result` reported drafts nobody could reach: `emu outbox` read only
  the repo's own HOME, which a repo driven only by tasks never has, and which holds another session's drafts when it
  does. Reusing the readers the count already uses keeps the count and the listing from disagreeing.
- **Consequence:**
  - R5 (docs/design/host-tasks.md) holds: the draft count decides only whether one fixed command, built from the task's
    name and the repo, is listed, as `emu outbox --json` lists `file` only while a draft is ready. No draft's name or
    text reaches an action.
  - The count includes filed and refused drafts, so the step stays listed after filing; the listing then shows each as
    `filed` or `refused`.
  - Byte-identical drafts in the repo's and a task's outbox are recorded separately, so each can be filed once.
  - The container route's missing-HOME error now says "for this workspace" instead of "for this repo".
- **Rejected:** a separate `emu task outbox` verb (a second front for one outbox and its gates); reading a task's
  drafts into the repo's own outbox listing (a repo with several tasks would mix drafts from sessions the owner reviews
  apart); filing with a task-level `issues_repo` (no such policy scope exists).

### `emu rm --archive DIR` saves each workspace's branches as a bundle in DIR, then removes as `--force` does (#83) {#D-320}

- **Decision (implementer):** `emu rm` takes `--archive DIR`. Before removing anything, it exports every workspace the
  removal takes into DIR as `<workspace>.<route>.bundle`: the repo's own on each route and each task's. It imports
  nothing, and then removes the workspaces as `--force` does.
  - **The export** is `emu import`'s (`Driver.Export`): every branch, plus the commits of uncommitted work, linked
    worktrees, stashes and loose tags. It is capped at half of DIR's free space above the 10 GiB floor
    (`ExportJob.Archive` words the refusal).
  - **Container route:** the job has no haves, so the bundle holds the whole history and names no prerequisite.
  - **macOS VM route:** the store's bundle was made at session end against the host's haves then, so it names
    prerequisites. When the repo at the recorded path still holds them, emu fetches the bundle (hooks off, fsck on)
    into a scratch bare repository whose `objects/info/alternates` is the repo's objects, and writes
    `git bundle create - --branches` of that, which needs nothing, through a writer cut off at the same limit
    (measured again after the export), since it can hold the repo's whole history. Otherwise, or when it would be
    over the limit, the store's bundle is kept as it is.
  - **Incomplete bundles:** each kept with prerequisites gets a note on stderr when it is placed, and again after the
    last line of the removal, which then exits 5 (`ExitArchiveIncomplete`): everything was archived and removed, but
    a script must not take the archive for one `git fetch` reads anywhere.
  - **All or nothing:** the bundles go into a directory inside DIR. Only once every export succeeded is each flushed
    to disk (fsync) and given its name by `os.Link`, which never replaces a file (a copy opened with `O_EXCL` and
    flushed on a volume without hard links), and DIR is flushed after them; only then are the workspaces removed. An
    existing file of the same name refuses, as does a failed export. A name that cannot be given takes back the
    bundles placed before it, so a retry is not refused by them. Nothing is removed in any of these. DIR is made when
    missing.
  - **Implies `--force`:** no question, and the repo's own unimported work goes. A path is not checked against the
    workspace's recorded identity (`CheckRecorded`), so it works after a history rewrite or a new clone at the path.
    `PlanTaskRemoval` does not measure a task's work, but a running or in-use task still refuses.
  - **Quarantine:** a quarantined workspace refuses the archive, because the export runs git in it (and on the VM
    route may boot a leftover clone). `emu rm --force` still discards it.
  - **Refusals name it:** `emu rm` without `--force` of a workspace whose record names another repository than the
    one at its path (`workspace.OtherRepo`) names `--archive` instead of `emu import`, which would refuse. So does a
    task's refusal for unimported work when the task's own record names another repository (D-156), and D-250's
    refusal of a task start.
- **Reason:** after a history rewrite or a new clone at the path, the old workspace and its tasks record the old root
  commits. `emu import` and `emu import --task` refuse them (D-094), so their unimported commits could only be
  discarded: the repo's with `emu rm --force SLUG`, each task's with `emu rm --force TASK-WORKSPACE`, one at a time
  (D-156). A bundle in a host directory keeps them, without writing another repository's commits into the repo at the
  path.
- **Consequence:**
  - An archive of a large repository holds its whole history on the container route, and on the VM route when the
    bundle is completed.
  - The bundle is the session's work, unchecked: no risky-path, secret or verify check runs on it, and nothing reads
    it until the owner fetches it.
  - Completing a VM bundle runs git on the host: a fetch of the bundle, as `emu import` does, into a scratch
    repository, never into the repo.
  - A workspace with no clone (a HOME only) has nothing to export and is removed with a line saying so.
  - Not run against Docker or a VM here: the export is each driver's existing `Export`. The host side is unit tested
    with the export script on scratch repos, and `Remove` end to end with stand-in backends.
- **Rejected:**
  - Importing into a separate ref namespace of the repo: the import's checks compare against the repo now at the
    path, a different repository, and its commits would sit in that repo's object store.
  - Exporting the VM store's `repo.tar` on the host to build a complete bundle: that runs git on a repository the
    agent wrote, which emu keeps inside the session boundary.
  - Booting the stored VM workspace to export it with no haves: a session's boot and slot for a removal.
  - Leaving each bundle in DIR as soon as it is made: a failure part way would leave a partial archive that blocks
    the next attempt's names.
  - Exiting 1 for an incomplete bundle: 1 reads as a refusal, though everything was archived and removed; and 0
    would let a script take the archive for a complete one.
  - Refusing the removal when a bundle cannot be completed: the old repository's commits may be gone from every
    clone, so the workspace would stay until `--force` discarded what the thin bundle still holds.

### Every task's seed carries the repo's trunk: the policy base, else the branch origin/HEAD names (#88) {#D-330}

- **Decision (implementer for option 1, which the brief preferred; owner for the trunk's sources, on review):** a
  task's first session seeds its workspace with the repo's trunk beside its base branch, written as
  `refs/remotes/origin/<trunk>` as the policy `base` is (D-051), and records its commit as the task's `trunk_seed`
  (D-220). The trunk is the policy `base` when the repo sets one, else `repo.DefaultTrunk`: the branch
  `refs/remotes/origin/HEAD` names, when the host repo has a local branch of that name. Nothing else stands in: with
  neither, the seed holds the base branch alone and `trunk_seed` stays empty, as before.
  - The default trunk reaches the seed as `RunOptions.Trunk`, which the runner sets beside the record
    (`sessionOptions`, under the context the session then runs under); the seed bundles it only when the policy sets
    no `base`, and the policy `base` alone still decides everything else it decides (emu sync, the in-session
    `emu-verify`'s `origin/<base>`, emu import's verify run and its base), so a repo with no `base` verifies as before.
  - A seed that cannot find its base names where the name came from (`SeedSpec.BaseFrom`): `policy base: REPO has no
    branch "B"`, or `origin/HEAD: ...` for a default trunk deleted between the record and the seed.
  - `emu run` sessions and later sessions of a task (`send`) are unchanged: only a task's seed bundles the default
    trunk, once.
- **Reason:** an orchestrator handing a reviewed branch that conflicts with a newer trunk back to a worker
  (`emu task start NAME --base BRANCH --prompt "rebase onto origin/main"`) got a workspace holding the base branch
  alone, so the worker could not rebase. Orchestrators had built a merge commit carrying both into one branch to work
  around it. The trunk is a host commit the task did not write, so D-220 already reports a branch at it as unchanged,
  and the export (`git bundle --branches`) never carries a remote-tracking ref, so it is never imported as the task's
  work. The bundle grows only by the trunk's commits the base branch lacks.
  - Only `origin/HEAD`, never the branch the main checkout has checked out: that branch may be the owner's private
    work in progress, and falling back to it would send it into every task's sandbox. `origin/HEAD` names the
    remote's default branch, which the owner already shares, whatever is checked out; the base of `emu verify` on
    HEAD falls back to it too. A repo with no remote, or whose `origin/HEAD` names no local branch, sets `base` to
    give its tasks a trunk.
- **Consequence:**
  - A task's session sees the trunk's history, which a task started on the trunk already did; a task on another
    branch now sees the trunk's commits as well as its own base's.
  - The trunk is the host's local branch of that name, so it is as current as the owner's local trunk, not the
    remote's.
  - A task keeps the trunk its first session seeded; a newer trunk needs a new task.
  - A repo whose `origin/HEAD` is unset (a remote added by hand rather than cloned) has no default trunk until the
    owner sets `base` or runs `git remote set-head origin --auto`.
  - A task whose base branch is the trunk gets both the local branch and `origin/<trunk>` at the same commit.
- **Rejected:**
  - Falling back to the branch the main checkout has checked out when `origin/HEAD` names none (the first version of
    this change): it could be private work in progress, which would then reach every task's session.
  - `emu task start/send --with REF` (the issue's option 2): a caller-chosen list of refs to bundle widens what a task
    caller can put in a session (D-137 lets a caller choose only the name, base and prompt, D-154 a listed tool and
    model), and every extra ref would need its own seed record for D-220.
  - Bundling the trunk in every `emu run` seed too: the issue is about tasks, and a plain session's owner can set
    `base`.
  - Refreshing the trunk on each `send`: a task's workspace takes no sync, and each refresh would add a seed commit
    to record.

### A task's drafts are not filed while its repo is quarantined (#93) {#D-340}

- **Decision (implementer):** `emu outbox --task NAME --file` refuses when the repo's main checkout (the task's
  `Parent`, which `Policy.TaskRepo` resolves, D-240) or the task's own workspace is quarantined, as
  `emu land --task` refuses (`refuseQuarantinedLand`). The main checkout's mark is checked first. The refusal is
  `workspace.RefuseQuarantined`'s, with `try: emu log REPO`, as for every other quarantine refusal; with `--yes`,
  `--sum` or `--reviewed` it refuses before anything is asked or sent. Listing and `--show` still work, and `--json`
  lists no `file` action while either mark is set.
- **Reason:** quarantine of the main checkout covers all of the repo's tasks (D-240, docs/reference/session-record.md
  "Quarantine"), so whether a task's drafts may be filed must not depend on the task workspace carrying a mark of its
  own. #84 (D-310) checked only the task workspace's mark.
- **Rejected:** checking only the main checkout's mark (a task workspace marked on its own would file again).

### Container build files are on the import's review list (#56) {#D-350}

- **Decision (owner, decision 9 of the Docker-tests design, #44):** `emu import` and `emu review` list changes to
  container build files under `REVIEW BEFORE BUILDING`, with the reason `container build`.
- **Decision (implementer):** the rule's names are the files `docker build`, `docker compose` and `docker buildx bake`
  read by default or by common convention, at any depth and in any case (like every path rule):
  - `Dockerfile` and `Containerfile`, with a `.<name>`, `-<name>` or `_<name>` suffix too, and `<name>.Dockerfile`
    and `<name>.Containerfile`;
  - `compose.yaml`, `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`, and `<base>.<name>.yaml` (or `.yml`, or
    `-`/`_` before the name) variants such as `compose.override.yaml` and `docker-compose-dev.yml`;
  - `docker-bake.hcl` and `docker-bake.json` (bake loads both by default) and `<base>.<name>` variants such as
    `docker-bake.override.hcl`.
  - The rule has its own reason rather than joining `build, CI or toolchain`, so the report says why a compose file,
    which reads as plain configuration, is listed. It sits after that rule and before `dotfile`: a Dockerfile under
    `.devcontainer/` still blocks as editor config, one under `.github/` keeps the CI reason, and `.dockerignore` stays
    a `dotfile`.
- **Reason:** with Docker tests (#44) a session writes these files, and the owner's engine runs their `RUN` steps,
  build contexts, bind mounts and service commands when the owner builds or tests the branch. That is the same
  exposure as a `Makefile`, which is already listed.
- **Consequence:**
  - Review level only: nothing new blocks an import, and `accept_risky_paths` is not involved.
  - The pattern is part of `rulesDigest`, so the review analysis cache (D-171) misses once for every branch and
    re-analyses it; `analysisVersion` is unchanged.
  - `Dockerfile.<name>` also matches a file such as `Dockerfile.md`. Over-listing at review level costs a glance;
    listing fewer names would miss the conventional `Dockerfile.dev` family.
- **Rejected:** blocking these files like hooks (they run only when the owner builds, as other build files do); only
  the four default names (`Dockerfile.*`, `*.Dockerfile` and compose overrides are passed with `-f` in practice and
  run the same way).
- **Amended (#395):** the `dotfile` rule no longer lists a changeset (`isChangeset`, D-543) whose new mode is a plain
  regular file, or one that is deleted. A changeset runs nothing on the host, and on one task branch all five review
  entries were changesets. It is a riskNone rule before `dotfile`, so every earlier rule still decides first and
  `rulesDigest` changes. A deletion is judged by its path like any other (no changeset is a guard whose removal
  matters, and a release deletes them all). The name matches in any ASCII case, as the path rules do, but not by
  `foldpath.Fold`, which may only widen what is flagged.

### Repo-only `docker`, `verify_docker` and `docker_mem` parse now and refuse until the engine VM exists (#57) {#D-360}

- **Decision (owner, on #44: option (B), the engine VM first):** step C2 of docs/design/docker-tests.md (section 9.1)
  adds three repo-only policy keys, with the switches and refusals of its section 7.1 and the memory of its decision 5:
  - `docker = true` gives the repo's sessions and tasks a Docker engine (the design's session sidecar). A task
    inherits it with the rest of the repo's policy; its caller cannot set or clear it (D-137).
  - `verify_docker = true` gives the repo's verify runs one (`emu import`, `emu verify`). It needs `verify`, not
    `docker`.
  - `docker_mem` (a size) is that engine's memory, by default the `mem` the repo's sessions get. It needs one of the
    two switches on: with neither, it cannot act, which D-092 makes an error.

  Each is an error at the top level, and a switch that is on goes with no `route = "macos"`. Every session and verify
  run that turns a switch on is refused (`policy.DockerRefusal`) until emu has its engine VM (D-012; the design's
  step B4 lifts the refusal on that engine only). `emu run` refuses before anything is copied, so tasks and schedules
  are refused too; a verify run is left unready, so import and `emu verify` report the branch's verify as not run,
  with the refusal as the reason, and run nothing (the design's decision 8). The refusal names the open precondition
  for the case at hand:
  - the container route on macOS: the engine VM is not built yet, and an engine inside Docker Desktop's VM would share
    its kernel with every other container;
  - a Linux host: emu has no isolated engine there (the engine VM is a macOS design, so an engine would run on the
    host's own kernel) and installs no reaper to stop it at its deadline (the design's section 7.2 and decision 2);
  - the macOS VM route, detected or pinned: it has no Docker engine at all.

  `emu policy show` lists each switch that is on with `(refused until emu has its engine VM)`, and `docker_mem` when
  set, or its default (`6g (as mem)`) when a switch is on. `verify_docker` is part of the verify run's key, so a
  result stored without an engine is never reused for a run that asks for one (the design's D-130 amendment, whose
  sidecar image digest step C7 adds).
- **Reason:** a policy that names the keys today keeps working when the engine VM lands, and a typo or misplaced key
  fails now, as every policy key does (D-039). A session given Docker before the engine VM would hand the agent the
  relaxed engine of the design's section 5.1 on Docker Desktop's shared kernel, the exposure D-012 describes;
  refusing names why instead of silently running without Docker.
- **Consequence:** no session has Docker yet. Step B4 replaces the refusal on the container route when the engine is
  the VM; on Linux it stays until a scheduled `emu reap` and an isolated engine exist there; the macOS VM route's
  refusal stays. A refusal has no try line: no command gets past it, only taking the key out of the policy does.
- **Rejected:** accepting the keys and ignoring them until the backend exists (a session would run without the
  engine its tests need and fail late, with no reason given); leaving the keys out until B4 (owners could not write the
  policy for the epic, and C2's checks would land with B4's larger change); a `docker_mem` without a switch, kept for
  later (D-092).
- **Amended (#111):** step B4 for the engine-VM shape: the Linux VM route serves both switches (D-470, D-473) and
  `docker_mem` sizes its VM (D-474); the container route on either host and the macOS VM route keep these refusals
  and messages.

### A policy `env` table cannot set the names that point a Docker client at an engine (#57) {#D-361}

- **Decision:** a repo's policy `env` table refuses `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG` and any name
  starting `TESTCONTAINERS_`, for every repo, with or without `docker`, as D-155 refuses `GIT_CONFIG_*`
  (docs/design/docker-tests.md, section 7.1). The error names the variable. Other `DOCKER_*` names (`DOCKER_BUILDKIT`,
  `DOCKER_TLS_VERIFY`) and names that only contain `TESTCONTAINERS` still pass.
- **Reason:** these choose the engine a Docker client or a Testcontainers library talks to: `DOCKER_HOST` and
  `DOCKER_CONTEXT` directly, `DOCKER_CONFIG` through the client config's current context, and the Testcontainers
  libraries through their `TESTCONTAINERS_*` settings (`TESTCONTAINERS_HOST_OVERRIDE`, the socket override, the
  reaper switches). A session with Docker gets the engine from emu (the design's step C5 sets `DOCKER_HOST` and
  `TESTCONTAINERS_HOST_OVERRIDE`); a policy that set them would point it elsewhere. The Testcontainers settings are
  treated as one family, as the `GIT_CONFIG_` prefix is, rather than a list to keep in step with each library.
  Refusing them now, before any session has an engine, means no policy written today changes meaning when one does.
- **Consequence:** an owner who wants a Testcontainers setting in sessions puts it in the repo's own
  `.testcontainers.properties` or its test code. Image extensions are not affected: the names join emu's own session
  variables (`driver.ReservedEnv`, `imageext.OwnsEnv`) only when step C5 sets them.
- **Rejected:** a list of single `TESTCONTAINERS_*` names (each library adds its own); reserving the whole `DOCKER_`
  prefix (it would refuse build switches that choose no engine); refusing the names only while `docker` is on (a
  policy would change meaning when the switch is turned on).

### The engine VM is emu's own: `emu-vm` boots it, not Lima or Colima (#58, #62) {#D-370}

- **Decision (owner, on #62):** the engine VM of D-012 is built by extending `emu-vm`, emu's Virtualization.framework
  driver for the macOS VM route, to boot a Linux guest that runs Docker Engine. Lima and Colima are not used.
- **Spike (#58, 2026-12-14):** Lima 2.3.1 booted a VZ Linux VM (4 vCPU, 8 GiB, 60 GiB, no mounts) as the quickest way
  to test the design. emu's Squid and key forwarder ran unchanged on it, and the rootless sidecar passed the whole
  compatibility matrix of docs/design/docker-tests.md section 11 (nested run, BuildKit cache, compose with a workspace
  bind, testcontainers with Ryuk, egress only through Squid). It also found a sixth relaxation, R6: an AppArmor
  profile that allows user namespaces for the sidecar. Warm boot to the Docker API took 6.4 s; the VM idled at
  about 0.5 % of a core and held 2 GB fresh, about 7 GB after the matrix.
- **Reason:** both tools give the same hypervisor boundary and about the same running cost (the guest dominates), but
  `emu-vm`:
  - lets the host enforce the engine VM's egress with `vm-pf`, as for macOS VMs; on Lima egress is enforced only
    inside the guest, which runs untrusted builds;
  - has nothing to switch off: Lima's defaults (a home mount, guest ports forwarded to the host's localhost, an SSH
    user with passwordless sudo, a root guest agent) would each have to be overridden and kept so;
  - carries the Docker API on a dedicated vsock endpoint instead of Lima's general tunnel;
  - adds no external dependency or second VM manager: the reaper, machine cap, slot locks and session records already
    cover `emu-vm`, and its code is reviewed and released with emu;
  - gives direct hooks for returning memory (the VZ balloon device) and stopping the VM when no session needs it.
- **Requirements for #62:** host pf confines the engine VM's egress to emu's proxy, with the in-guest container
  firewall kept as defence in depth and applied at every boot; Docker over vsock only; no mounts, port forwarding or
  SSH; a Linux guest image pinned by digest and released with emu; the R6 profile loaded at every boot; memory returned
  when idle and the VM stopped when unused; lifecycle under the reaper, machine cap and slot locks.
- **Rejected:** Lima and Colima (above); revisit only if a Linux guest under `emu-vm` proves impractical.
- **Consequence:** emu owns new code: a Linux guest image build, first-boot provisioning and the vsock socket path,
  each reviewed as security-relevant. The spike's report and logs are kept outside the repo; its results are on #58.

### A bundle names its guest platform in a `Platform` file; no file means macOS (#107) {#D-380}

- **Decision:** `emu-vm` bundles carry a `Platform` file holding `macos` or `linux`. `install` writes `macos`,
  `linux-create` writes `linux`, `clone` copies it, and every command branches on it: the configuration `run`
  builds, the machine identifier `clone` writes (Mac or generic), and the flags `run` accepts. A bundle without the
  file is macOS; an unknown value is an error.
- **Reason:** the #106 spike inferred Linux from the presence of `EFIVariableStore`, which ties the platform to a
  file that exists for another purpose. An explicit marker is read in one place and refuses a bundle it does not
  know. Reading a missing marker as macOS keeps every golden made before it working, with no migration.
- **Consequence:** a flag of the other platform is refused with status 2 once the bundle is read, before the lock is
  taken or the framework is touched: `--share` and `--gui` for Linux, `--console`, `--console-max` and `--balloon`
  for macOS.
- **Rejected:** inferring the platform from the bundle's files (the spike); a platform flag on `run` (the caller
  could disagree with the bundle).
- **Amended (#135):** the platform also picks how disk images are attached: a Linux bundle's disk and seed are
  attached with `cachingMode: .cached` and `synchronizationMode: .full`, a macOS bundle's disk as before (D-500).

### The balloon target is read from a file on SIGUSR2 (#107) {#D-381}

- **Decision:** a Linux VM always has a traditional virtio balloon. `run --balloon FILE` installs a SIGUSR2 handler
  that reads a whole number of MiB from FILE and sets the balloon's target to it, kept between the framework's
  minimum memory and `--mem-gb`, on whole MiB. A missing or unreadable FILE, a bad number, or a VM that is not
  running leaves the target unchanged, with one log line. The target starts at `--mem-gb`.
- **Reason:** #62 needs idle memory returned (D-370), and the caller that knows a VM is idle may not be the process
  that started it. A file plus a signal is idempotent (the same file sets the same target again), carries any value,
  and needs nothing but the pid from the start line. A second pair of signals for "shrink" and "grow" would be a
  toggle the caller cannot read back; a command pipe on stdin would end with the parent.
- **Measured (#107, Debian 13 genericcloud arm64, 2 vCPU, 2 GB, macOS 27.2):** setting 512 MiB made the guest give
  the balloon about 1.5 GB (`free -m` used rose from 242 to 1716 MB), and setting 2048 MiB returned it. The host did
  not get the memory back: the framework's VM process grew from 641 MB to 2.15 GB RSS when the balloon first
  inflated, and its `footprint` stayed about 1.96 GB after a deflate and a second inflate, 30 s later.
- **Consequence:** the control works from the guest's side, but on this host inflating the balloon makes the VM
  process hold more memory, not less. emu must not count on it to return idle memory until a later measurement
  shows the host reclaiming ballooned pages; stopping an idle VM is the dependable way.
- **Rejected:** a `run` flag for a fixed target (no change while running); a stdin control channel (above).

### The Linux console goes to a file rotated at a cap (#107) {#D-382}

- **Decision:** `run --console FILE` attaches the guest's virtio console (hvc0) for output only, through a pipe that
  `emu-vm` copies into FILE, created `0600` and appended to. When FILE reaches `--console-max` bytes (default
  8 MiB), it becomes `FILE.1`, replacing an older one, and a new FILE starts. A write error drops the rest of the
  console with one log line, so a full volume never stalls the guest.
- **Reason:** the framework's file attachment appends forever, and a guest that loops on its console would fill
  `vm_dir`'s volume. One rotation keeps the newest output (what a hang needs) and bounds the console at twice the
  cap. Without input attached, the guest's login prompt on hvc0 is harmless.
- **Rejected:** keeping the first N bytes (loses the end of a long run); the framework's file attachment (no cap).

### The start line carries the guest platform; format `emu-vm-start-line/3` (#107) {#D-383}

- **Decision:** `run`'s start line gains `"platform"`: `macos` or `linux`, the bundle's (D-380). `startProtocol` in
  EmuVMCore and `startLineProtocol` in `internal/driver/vm/stages.go` move to `emu-vm-start-line/3` together.
- **Reason:** the Linux session driver (#109) needs to know what started without reading the bundle again, and the
  drift check (doctor) has to name an `emu-vm` that cannot boot Linux bundles.
- **Consequence:** an `emu-vm` built before this change is reported stale by `emu vm doctor` and a session's doctor,
  and `just install` rebuilds it. The Go driver reads only the stage durations, so the macOS route is otherwise
  unchanged.
- **Amended (#266, D-565):** the format is `emu-vm-start-line/4`; a Linux bundle's line has no `mac`.

### A Linux bundle's seed lasts until its guest powers off by itself; busy platform storage is retried (#107) {#D-384}

- **Decision:**
  - `linux-create --seed ISO` copies the seed into the bundle as `Seed.iso`, which `run` attaches read-only. `run`
    deletes it only when the guest powers off by itself, with no stop under way (`removesSeed` in EmuVMCore). A stop
    `run` began (SIGINT, SIGTERM, the parent's exit), a forced stop, a deadline or floor stop, a state save and a
    VM error all keep it. `clone` never copies it.
  - A start or a restore that fails because the framework still holds the bundle's platform storage (macOS: the
    auxiliary storage lock, POSIX EAGAIN; Linux: the EFI variable store "already in use", VZErrorDomain 50002, at
    any depth of underlying errors) is retried once a second, up to 30 times, then reported.
- **Reason:** the seed provisions the golden (user, keys, network) and must not reach a session, where cloud-init
  would see it again. A requested stop can arrive before cloud-init has finished, and deleting the seed then would
  leave a half-provisioned golden with no datasource; the image build (#108) powers the guest off from cloud-init
  once provisioning is done, which is the one stop that proves it. The #106 spike met the busy EFI store on a
  restore right after a save, which cleared within 30 s, and `run` retried only starts, only for the macOS error,
  for 5 s.
- **Consequence:** where the seed lives for the image build (L3, #108) is still that issue's choice; `emu-vm` only
  attaches and drops it. A macOS start now retries for up to 30 s instead of 5 s.

### The Linux guest image is built offline in CI from pinned inputs and pulled by a pinned digest (#108) {#D-390}

- **Decision (owner, on #108: offline CI build, ghcr, a pin like image.pin; implementer: the rest):**
  - Inputs: `vm/host/guest/linux/`. `image.env` pins the Debian 13 genericcloud arm64 tarball (URL, the sha512
    Debian publishes, its sha256 and the sha256 of its `disk.raw`), a snapshot.debian.org timestamp for the Debian
    packages the image adds, Docker's repository key by fingerprint, and each Docker package by exact version.
  - Build: `build.sh` (as root on an arm64 Linux host) checks the tarball and the key, loop-mounts the root and EFI
    partitions and runs `provision.sh` in a chroot; nothing boots. It trims the free blocks and writes
    `disk.tar.xz` (a sparse GNU tar of `disk.raw`, owner and time fixed), the image's manifest and package list.
    `just linux-image OUT` runs it in one privileged arm64 container capped at 2 CPUs and 4 GB.
  - Publication: `.github/workflows/release-linux-image.yml` builds on `ubuntu-24.04-arm`, in the same pinned Debian
    container as `just linux-image` (the runner's older e2fsprogs cannot check the Debian 13 file system), for a `v*`
    tag, a pull request that changes the image's inputs (build only), or by hand on any branch (build only by
    default). A separate job, the only one with `packages: write`, pushes an OCI
    artifact to `ghcr.io/<owner>/emu-linux` with oras: artifact type `application/vnd.emu.linux-image.v1`, one
    `application/vnd.emu.linux-disk.tar+xz` layer, and the annotation `dev.emu.assets=<asset digest>`; then it pulls
    it back with emu's own code (`ci/linux-image verify`) and prints the pin line.
  - The pin: `linux-image.pin`, embedded as `emu.LinuxImagePin` outside `Assets`, holds at most one line,
    `<asset digest> <repository>@sha256:<manifest digest>`. The asset digest is the digest of `vm/host/guest/linux`
    (`go run ./ci/image-assets emu-linux`). A line for other assets means no published image matches the binary.
  - The pull: `emu vm golden linux` fetches the manifest by digest over the registry API (anonymous bearer token),
    refuses it unless its sha256 is the pinned digest, its artifact type and assets annotation match, and it has one
    layer of the disk type, then refuses the layer unless its size and sha256 match the manifest. Only then is the
    file renamed into place. `--file ARCHIVE` takes a local build instead, which no pin checks.
- **Reason:**
  - The owner chose an offline build: it needs no VM on the runner, and a chroot that runs only package scripts
    takes about 3 minutes locally.
  - Pinning the base by its published digests, the packages by version from a dated snapshot and the Docker
    repository key by fingerprint makes every input of a build named, so the same sources resolve the same packages.
  - A digest pin keyed by the asset digest follows D-162: a binary never uses an image built from other sources.
  - The build runs package maintainer scripts as root; keeping `packages: write` out of that job limits what a
    compromised package could publish.
- **Reproducibility (measured, two local builds of the same sources):** the same asset digest, an identical manifest
  and package list, and identical file trees (every path's content, mode, owner and size compared on the mounted
  disks). The disk bytes differ: about 448 MiB of the 3 GiB in 4 KiB blocks, from ext4's block placement of the
  installed files, inode times and the journal, so the compressed archive's digest differs on every build. That is
  why the pin names the published artifact by digest and its assets by the digest of the sources, not the disk. The
  build removes ldconfig's `aux-cache`, the one file whose content differed.
- **Rejected:** booting the image in CI or on the owner's host to provision it (needs a VM, slower, and the spike's
  seed then carried a sudo user); apt from the live mirrors (each build would take whatever is newest); publishing
  the raw disk without compression (3 GiB) or with gzip (larger; macOS `tar` reads xz).
- **Amended (#118):** `just pins` checks `image.env` under the same cooldown as the other pins: the base is behind
  when a newer dated build directory is dated before the cutoff, a Docker package when its repository's trixie arm64
  index has a newer version whose `.deb` has a `Last-Modified` before it. It also fails when the pinned sha512 is not
  the line in Debian's `SHA512SUMS`, the snapshot is older than the base's build date, or the key at the key URL has
  another fingerprint. `systemd-ssh-generator`, which fails at every boot for want of a vsock device, is masked and
  `guest.sh check` checks it.
- **Amended (#213, D-528):** a release publishes the image by hand on `main` (`build_only` unchecked) and commits its
  `linux-image.pin` line before it is tagged. `release-binaries.yml` refuses a tag whose `linux-image.pin` does not pin
  its sources.

### A Linux guest has an admin with sudo and an agent without; keys and the host key come from emu's seed (#108) {#D-391}

- **Decision:**
  - The image holds two accounts with no password (`*`, not locked, so sshd under PAM takes their keys): `admin`
    (uid 1001, `NOPASSWD: ALL` in `/etc/sudoers.d/emu-admin`), the login emu uses for root steps as on the macOS
    route, and `agent` (uid 1000, as in the session image), in no group but its own and without sudo.
  - sshd reads keys only from the root-owned `/etc/ssh/emu-keys/USER` (`AuthorizedKeysFile`), allows only those two
    users, public keys only, no root login, no tunnel, agent or X11 forwarding, no user rc or environment. Remote
    forwards listen only on the session tunnel's ports 3128-3131, on the loopback (`GatewayPorts no`); local
    forwards reach only `127.0.0.1` and the guest's unix sockets.
  - The image has no host key and `sshd-keygen` is masked. `emu vm golden linux` makes an ed25519 host key, pins it
    in `<golden>.known_hosts` before the first boot, and passes it with the accounts' public keys
    (`~/.config/emu/vm/linux/`) in a NoCloud seed. cloud-init runs on that boot only: no default user, no generated
    keys, no network rendering. Its last step, `guest.sh seal`, disables cloud-init, empties `/etc/machine-id` and
    deletes cloud-init's copies of the seed; then the guest powers itself off, which is when `emu-vm` drops the seed
    (D-384).
- **Reason:** the host key is known before the guest runs (no trust on first use, as with the macOS golden), and no
  account can add a key sshd honours. The session driver needs root in the guest (the session identity, Docker), as
  the macOS route needs its admin; the agent does not.
- **Consequence:** the seed's cloud-config gave no schema warning on Debian's cloud-init 25.1.4 (the #106 spike's had
  one). Every clone shares the golden's host key until its session identity is set (D-393).
- **Rejected:** a seed that creates the users (the spike's, with a sudo user and a schema warning); root login with a
  forced command (`PermitRootLogin no` was asked for).
- **Amended (#111):** remote forwards may also listen on 3132, the guest's end of the image route, a Docker session's
  registry mirror (D-471).

### The Linux guest filters its own traffic with nftables, loaded before the network (#108) {#D-392}

- **Decision:** `/etc/emu/guest.nft` (table `inet emu_guest`), loaded by `emu-guest-filter.service` before
  `network-pre.target`; `ssh.service` requires it, so a guest whose filter failed is unreachable.
  - Inbound on the uplink (`en*`): only the host's (192.168.64.1) ssh and DHCP replies, and replies to what the guest
    started; everything else is dropped, IPv6 included.
  - Outbound on the uplink: only replies (the host's ssh sessions, which carry the session's tunnel) and DHCP.
  - Nothing is forwarded between the uplink and any other interface (Docker's bridges).
  - Loopback and the guest's other interfaces are not filtered.
  - DHCP gives no DNS, NTP or host name, and IPv6 is off on the uplink (netplan).
- **Reason:** as on the macOS guest (design 5.7, decision 9a), another guest on the bridge must not reach this one,
  whatever the bridge does. Unlike the macOS guest filter it also stops egress: everything the guest reaches goes
  through the session's tunnel on its loopback, so host pf (vm-pf) is not the only layer.
- **Consequence:** measured in a clone with vm-pf not loaded: TCP to 1.1.1.1:443 and to the host's port 53 timed
  out, the tunnel on 127.0.0.1:3128 carried HTTP to a host listener, and a remote forward of port 4000 was refused.
  Docker's own rules (iptables-nft) coexist with the table; a container on the default bridge ran.
- **Amended (#110):** the proxy VM replaces this table at each of its boots with one that also lets its Squid
  container, and nothing else, reach the relay's egress forward (D-462, D-466); it lets nothing out of the uplink
  either. The image's table loads again at the next boot.
- **Amended (#266, D-565):** the guest has no uplink. The filter stays as a second layer and lets nothing over a network
  device, the host's ssh and DHCP included; the image configures no network.

### The host gives a Linux session VM its session identity over ssh, into /run/emu (#108) {#D-393}

- **Decision (owner, on #108: over the pinned ssh connection, no virtiofs; implementer: the place):** as root (the
  admin's sudo), `guest.sh session-id` reads 64 hex digits from stdin and refuses anything else. It replaces the
  host key every clone shares with a fresh one, reloads sshd, records the identity in `/run/emu/session-id`
  (root-owned, 644: the agent reads it and cannot change it; `/run` is cleared at every boot) and prints the new
  public key. A second call with the same identity prints the key again; one with another identity is refused.
- **Reason:** Linux guests have no shares (D-380). Recording the identity last means a call that failed part way
  leaves none, so it can be repeated. The new host key is what ties later connections to this VM, as on the macOS
  route (#344).
- **Consequence:** over ssh the identity proves nothing about which VM answered; the lease and ARP tie and the
  rotated host key do that (#109). The driver (#109) calls it before the agent starts.
- **Amended (#266, D-565):** the VM's own ssh socket says which VM answers, in place of the lease and the ARP tie.

### Docker Engine is in the Linux image, off at boot, proxied through the session's tunnel (#108) {#D-394}

- **Decision:** `docker-ce`, `docker-ce-cli`, `containerd.io`, `docker-buildx-plugin` and `docker-compose-plugin`
  at the versions of `image.env`, held by apt pins and `apt-mark hold`; `docker.service`, `docker.socket` and
  `containerd.service` are disabled. `/etc/docker/daemon.json` sets the daemon's proxy to `http://127.0.0.1:3128`,
  the session tunnel's guest end, which `/etc/environment` sets for every login too. `guest.sh check` starts dockerd
  when it is not running, checks it and stops it again.
- **Reason:** only a session whose repo sets `docker` needs dockerd (#111), and an idle daemon costs memory in every
  session VM. The versions are pinned at least 7 days after their release, as `just pins` counts.
- **Measured (the risk #106 left open):** on the Debian cloud kernel 6.12.121, Docker 29.10.1 runs with the
  containerd `overlayfs` snapshotter, cgroup v2 with the systemd driver, AppArmor, seccomp and cgroup namespaces, and
  its iptables-nft rules on nf_tables; a container ran on the default bridge.
- **Amended (#120):** every Linux VM session now starts dockerd, over the admin's login, for the session image's
  container its tool runs in (D-411); it stays off at boot and the agent still has no Docker of its own (#111).
- **Amended (#111):** the image also holds Docker's rootless extras at the engine's pinned version, with uidmap and
  slirp4netns from the snapshot and the agent's subordinate ids. A session or verify run with Docker starts a rootless
  engine as the agent beside root's, with a configuration emu writes (D-470, D-471); root's stays the session
  container's alone. `guest.sh check` checks the rootless prerequisites.

### The Linux route runs a session in a Linux VM of its own while `linux_route = "vm"`; off by default (#109) {#D-400}

- **Decision (owner, on #62 and #109: one Linux VM per container session, cloned from emu's Linux golden, behind a
  switch that stays off until the cutover, #112):** the global-only policy key `linux_route` is `"container"` (the
  default) or `"vm"`. With `"vm"`, `Registry.For` gives the Linux route, `--force-linux` and `route = "container"`
  included, to the Linux VM driver (`vm.NewLinux`, workspace kind `linux-vm`) instead of the docker driver. Apple
  repos keep the macOS VM route.
- **Implementer:** the Linux VM driver is the macOS VM driver with a platform of its own (`platform.go`): emu's
  Linux golden (`emu vm golden linux`, the newest by its host key pin's time), clones under `vm_dir/linux-sessions`,
  a store under `<StateDir>/vm/linux-ws`, its own slot pool (D-402), the Linux guest's layout and checks (D-401) and
  its identity over ssh (D-405). Everything else is the same code: the store model and recovery of design 4.4 and
  4.7, the ssh tunnel to the proxy, the key forwarder and MCP gateway on the host, the vm-pf rules, the reaper, the
  scratch sweep, the machine cap and verify.
  - The proxy gives the Linux VM slots listeners of their own, proxy slots 2 to 5 after the two macOS slots (D-188):
    container ports 3172-3247, each slot's 18 listeners then its verify listener. The highest published port is the
    base plus 119, so `EMU_PORT_BASE` takes 1024 to 65416 and a named instance keeps clear of 3128-3247. Only the
    macOS slots' dev listeners serve Swift's hosts, so a Linux VM's dev profile reaches what a container's does.
  - `Registry.All` lists the Linux VM driver whether the switch is on or not, so `ls`, `import`, `rm`, `gc` and `reap`
    still reach its workspaces after the switch is turned off; `emu import` tries it after the container driver.
- **Reason:** sessions must not move to Linux VMs before the owner has run the root checks of vm-pf with a Linux
  guest (docs/reference/linux-vm-route.md, Linux VM route), and the cutover is its own step. Sharing the driver keeps
  one implementation of the session's confinement, store and recovery for both guests.
- **Consequence:** the proxy's port span and listener set change, so its first start after the upgrade recreates
  it (refused while sessions are live). The Linux VM route needs Docker for its proxy, as the macOS VM route does,
  until the proxy VM (#110).
- **Rejected:** a separate driver package (a second copy of the session, store and recovery code); an environment
  variable as the switch (the owner's other host settings are policy keys, and a test instance has its own policy).
- **Amended (#110):** the Linux VM route no longer needs the Docker stack for its proxy: its sessions use their
  instance's proxy VM (D-460). The host's Docker still builds and holds the images the goldens and the proxy VM load.
- **Superseded in part (#112, D-512):** the switch is gone. On macOS the Linux route always runs in Linux VMs, and on a
  Linux host always in containers; `Registry.All` lists only the backends the host has.
- **Amended (#112, D-512):** the images the goldens and the proxy VM load are no longer the host Docker's.
- **Amended (#435, D-755):** the Linux slots are proxy slots 2 to 9. Slots 6 to 9 have container ports 3250-3325 in the
  proxy VM alone, so the published span and `EMU_PORT_BASE` stay as they are.

### The Linux guest's layout, filter probe and self-check (#109) {#D-401}

- **Decision:** a session's guest paths and the commands that depend on the guest OS come from a layout per OS
  (`session_guest.go`). The Linux guest's: the agent's home `/home/agent` (the workspace at `~/work/repo`, emu's files
  at `~/.emu`), the per-session root installs (GitHub context, commit hooks, import pre-check, login, MCP file)
  under `/var/lib/emu-*`, owned `root:root` through `/usr/bin/chown`, and siblings below `/home`. The workspace
  scripts are the containers' unchanged. `home.tar` is made with GNU tar's `--anchored --exclude ./DIR` for the
  excluded directories (bsdtar's `^DIR` on macOS).
  - The boot's wait for the guest's filter (`waitBooted`) asks, as the agent, whether `emu-guest-filter.service` is
    active (it loads the nftables table before the network, and sshd requires it), pending while it is not, absent
    without the unit.
  - The self-check, over the admin's login, lists `table inet emu_guest` with root and requires both drop policies,
    and probes the host's ports 22 and 53 with bash's `/dev/tcp` under `timeout` (no BSD `nc -G`).
  - No xcrun warm-up; `--shm` is ignored with a note (the guest's `/dev/shm` is its own).
- **Reason:** the macOS layout's paths (`/Users`, `/private/var`), group (`wheel`), tools (`/usr/sbin/chown`, bsdtar's
  anchors, BSD `nc`, `stat -f`) do not exist on Debian; the scripts that run in containers are already Linux-native.
- **Consequence:** the outbox of a Linux VM session is at the container's path (`/home/agent/emu-outbox`).
- **Amended (#120):** `--shm` applies on the Linux VM route: it sizes the session container's `/dev/shm` (D-411).

### Linux VM slots are a pool of four apart from the macOS limit, under a memory cap; idle memory comes back by stopping the VM (#109) {#D-402}

- **Decision (implementer, from the #106 spike and D-381):**
  - Linux VMs take slots of their own, `$EMU_HOST_STATE/vm/linux-slots/{0..3}`, with MACs `02:65:6d:75:02:01` to
    `02:65:6d:75:02:04`; they never take a macOS slot, which Virtualization.framework limits to two (Linux guests do
    not count against it, #106). Four is the number of Linux slots the proxy has listeners for.
  - A Linux slot is held only while the memory of every running Linux VM, this one included, fits under the global
    `linux_vm_mem` (default half the host's memory, `sysctl hw.memsize`). Each holder writes its VM's GiB into its
    slot file; a holder that wrote none yet counts as the size of the VM asking, so two racing starts may both
    refuse, never both pass. A start over the cap is refused naming the holders, or with `--wait` queued, retrying
    every second plus up to half a second of jitter.
  - A VM bigger than the whole cap can never start: it is refused at once, naming its size and `linux_vm_mem`, and
    never queued, even with `--wait`.
  - Session VMs get no balloon. A Linux session VM runs only for its session (its end, deadline, idle timeout, disk
    floor or `emu run`'s death stops it), so its memory goes back to the host when it stops.
  - The vm-pf rules, the reap's slot probes and the machine cap count both pools: `vm-pf down` waits until no VM of
    either OS holds a slot, and `HeldSlots` lists both.
- **Reason:** host memory, not the VZ limit, bounds Linux VMs (about 0.4-0.5 GB of host memory per idle 2 GB guest,
  more under load). D-381 measured that inflating the balloon made the VM process hold more host memory, not less.
- **Rejected:** a count cap alone (a 16 GB session counts like a 2 GB one); the balloon (D-381).
- **Amended (#266, D-565):** these slots have no MACs, and Linux VMs neither load the vm-pf rules nor keep them loaded.
- **Amended (#434):** the machine cap counts neither pool (D-600). The slots and `linux_vm_mem` are what limits VMs.
- **Amended (#437):** a start also reads the host's memory pressure, and warns when `linux_vm_mem` is above the host's
  memory (D-601).
- **Amended (#433, owner):** the cap covers macOS VMs too, and its key is `vm_mem` (D-650).
- **Amended (#432, owner):** a task or tick takes its VM slot and memory together with its machine slot (D-651).
- **Amended (#435, owner):** there are eight Linux slots, `linux-slots/{0..7}` (D-755).

### A Linux session VM's size defaults to the container route's (#109) {#D-403}

- **Decision:** a Linux session VM gets `--mem` and `--cpus` from the flags or policy, else the container route's
  defaults (6 GiB, 3 CPUs), rounded up to whole GiB and CPUs, at least 1 GiB. Its console goes to `console.log` in
  the clone's bundle (D-382), deleted with the clone.
- **Reason:** the Linux VM route replaces the container route (#112), so a repo's sizes carry over; the macOS VMs
  keep no default (D-043) because their image's minimum is 4 GB.
- **Amended (#424, owner):** the default memory is less where `vm_mem` leaves less than 6 GiB beside the proxy VM (D-706).

### The Linux image carries git, Git LFS, curl, CA certificates and procps (#109) {#D-404}

- **Decision:** `provision.sh` installs `git git-lfs curl ca-certificates procps` from the pinned snapshot beside
  Docker (D-390), and records their versions in `/etc/emu/manifest`.
- **Reason:** the workspace scripts clone, fetch and export with git and Git LFS; the self-check uses curl; the tool
  script ends the tool's process group with `ps`. Debian's genericcloud image lacks git.
- **Consequence:** the image's asset digest changes, so `linux-image.pin` names no published image until the next
  release; `emu vm golden linux --file` takes a local build meanwhile. The agent CLIs are not in the image: a Linux VM
  session runs the tool by name and exits 127 without it. The owner's direction is the session image running as a
  container inside each VM (#120), outside this change.
- **Amended (#120):** a Linux VM session's tool runs in the session image's container (D-411), which has the agent
  CLIs and the toolset; the guest keeps these packages for the workspace scripts and the self-check.

### A Linux session's identity goes over the admin's ssh, and its host key pin stays with the clone (#109) {#D-405}

- **Decision:** a fresh Linux clone boots with the golden's pin (`<golden>.known_hosts`). Once the guest answers and
  its filter is loaded, emu sends 32 random bytes to `sudo -n guest.sh session-id` over the admin's login (D-393),
  pins the host key the guest prints in the clone's own `known_hosts`, and every later connection of the boot uses
  that pin. ssh failing (status 255) is retried for up to 60 s; any other failure, such as a guest that already holds
  another identity, refuses the session at once. A recovery boot of a leftover clone uses the clone's `known_hosts`,
  since the guest keeps the rotated key on its disk.
- **Reason:** a Linux guest has no shares (D-380). Over ssh the identity proves nothing about which VM answered;
  the neighbour check ties the address to the slot's MAC, and the rotated key ties every later connection to the
  guest that took the identity, as on macOS (#344).
- **Amended (#266, D-565):** the VM's own ssh socket takes the place of the neighbour check.

### `emu vm doctor` checks the Linux VM route, and a Linux golden records its image sources (#109) {#D-406}

- **Decision (owner):** `emu vm doctor` checks the Linux VM route when `linux_route = "vm"` or vm_dir holds a Linux
  golden: vm_dir set, a Linux golden, its `.known_hosts` pinning a host key, its image sources matching the binary's,
  and the admin's and agent's keys. Each problem names `emu vm golden linux`.
- **Decision (implementer):** `emu vm golden linux` writes the image's asset digest into `<golden>.assets` before the
  golden takes its name: the pinned one it pulled, or with `--file` the `assets` file `just linux-image` wrote beside
  the archive (none: nothing recorded, and doctor says so). `emu vm golden rm` deletes it with the golden.
- **Reason:** the golden's name carries its archive's digest, which says nothing about the sources it was built from,
  and a session's self-check finds an outdated image only after a boot.
- **Amended (#120):** doctor also refuses a Linux golden whose session image is not this emu's, or that records none
  (D-412).

### A Linux golden carries the session images, loaded in a second boot of its making (#120) {#D-410}

- **Decision (owner, on #109 and #120: the session image runs as a container inside each Linux session VM, preloaded
  in the golden, with no registry pull at session start; implementer: how):**
  - `emu vm golden linux` refuses before anything else unless the host's Docker holds the instance's session image
    (`emu:latest`, `emu-it.emu:latest` for the instance `it`) built from this binary's `image/` sources, the container
    route's own check, which names `emu build refresh`, and for `linux/arm64`. It also takes every image extension
    defined under the config directory whose `emu-NAME:latest` is on that base (current, or edited since), and names
    each one it leaves out.
  - After the seed's first boot (D-391), it boots the scratch golden a second time in a Linux slot of its own (2 vCPU,
    2 GB, under `linux_vm_mem`, the free-space floor, a 45-minute deadline), waits for the guest filter's unit and the
    admin's ssh with the scratch golden's own host key pinned, starts Docker, streams `docker save --platform
    linux/arm64` of those images from the host into `sudo docker load` over that login, reads the guest's image IDs,
    stops Docker, trims the file system and shuts the guest down. The bundle gets the golden's MAC back.
  - Each image's ID and labels are read once, from one inspect, when the record is made. The save takes the images by
    those IDs (a temporary host tag made from each ID, `emu-golden-load:PID-N`, removed afterwards; the guest renames
    it to the image's tag), so an `emu build` during the run cannot change what is loaded. After the load the guest's
    copy of each image must carry the labels the record names (the base's `emu.assets`; an extension's `emu.image`,
    `emu.def` and `emu.base`), or the run fails and nothing is published.
  - This boot runs without vm-pf and without the neighbour check: the guest's own filter (D-392) lets nothing out but
    the host's ssh, and the host key was made for this golden, so no other VM presents it before the golden is
    published.
  - `<golden>.images` (JSON, 0600) records each image's tag, the host's image ID, the guest's image ID (they differ:
    a single-platform save gets a manifest of its own), and the base's `emu.assets` or an extension's `emu.def` and
    `emu.base`. It goes down before the bundle takes its name, beside `.assets` and `.known_hosts`, and `emu vm golden
    rm` deletes it with the golden.
  - The golden's name digests the archive's digest and the host's image IDs, so the same inputs find the golden made
    already and a new session image makes another. Publishing a golden deletes the older Linux goldens (a running one
    stays): each holds a copy of the images.
- **Reason:** loading from the host's store needs no registry, no egress in the guest and no second copy of the
  pin's logic, and gives the guest exactly the image the container route runs. APFS clones share the loaded blocks, so
  a session's clone costs nothing more.
- **Measured (macOS 27.2, the instance `it`, `emu-it.emu:latest` at `image.pin`'s digest, 6.98 GB as Docker reports
  it, a golden from `just linux-image` with `--file`):**
  - disk: the sealed golden took 1.3 GB (1309 MiB) on the APFS volume, 7.7 GB (7866 MiB) once the image was loaded:
    6.4 GB more. In the guest, 7.7 GB of the 32 GB disk is used, 6.6 GB of it `/var/lib/containerd`. A tiny extension
    on the same base added under 1 MiB.
  - time: `emu vm golden linux --file` took 65 s and 70 s end to end (the disk's extraction about 11 s, the first
    boot 4-5 s, the load boot 49-55 s, of which the save, copy and load about 40-47 s), and 105 s with one extension
    (its load boot 87 s).
  - a session's start: in a fresh clone (2 vCPU, 2 GB) the admin's ssh answered 4 s after `emu-vm run`; starting
    Docker took 1.07 s, the first container (`/bin/true`) 0.61 s, `claude --version` in a container 0.86 s, a second
    container 0.46 s; 311 MB of the guest's memory was in use afterwards. The round trip test (two sessions and an
    import) took 29.6 s and 24.7 s in two runs, against 25.6-25.8 s before (D-400): Docker starts beside the
    workspace push (D-411), and the container's own start, under a second, is what a session adds.
- **Rejected:** a tar of the images on the seed ISO (ISO 9660's 4 GiB file limit; the seed is the golden's first
  boot's); a pull in the guest (no egress, and #120 wants none at session start); the images in the Linux image built
  in CI (the session image is released and pinned apart, and extensions are the owner's).
- **Amended (#112):** the base image comes from its registry, not the host's Docker, when `image.pin` pins one for
  this binary's `image/` sources: emu's registry client pulls it by digest into the host's image cache and streams it
  into the guest's `docker load` (D-510). The record's `host_id` is then the image's config digest and `pulled` names
  the image by digest. Extensions, and a base no pin names, still come from the host's Docker as above.
- **Amended (#112, D-510, D-512):** every image comes from emu's image cache, not the host's Docker: a pinned one
  pulled into it, any other the one `emu build` made in a build VM and tagged there (the record names that tag), each
  streamed into the guest as an OCI archive. With no session image for this binary's sources the run makes only the
  build bundle (the scratch golden after its first boot, before this load, cloned to `linux-build-<digest>.bundle`)
  and names `emu build base`; every run keeps that bundle beside the golden.
- **Amended (#300):** one `emu vm golden linux` works in a `vm_dir` at a time, under `golden-linux.lock` there (each
  instance keeps its own goldens, D-189). A golden or build bundle counts as made only with its host key pin.
- **Amended (#303):** the names of the golden and the build bundle cover a disk size other than 32 GB (default-size
  names are unchanged), and a bundle counts as made only with a disk of the size asked for. Without `--disk-gb`, a plain
  run too, the size is the newest golden's, else the newest build bundle's, else 32 GB: emu's refusals name the plain
  command, which must not shrink the owner's disk.

### A Linux VM session runs its tool in the session image's container, started through the admin's sudo (#120) {#D-411}

- **Decision (owner: the VM stays the isolation boundary; the session process runs in the pinned session image as a
  container inside the VM with the container route's workspace, HOME, environment and proxy wiring, the proxy reached
  over the VM's ssh tunnel; the agent gets no access to the VM's Docker; implementer: how):**
  - The workspace push, the store, the workspace scripts and the export stay as they were: in the guest, over the
    agent's and the admin's ssh (D-401). Beside the root installs, the admin starts the guest's Docker (off at boot,
    D-394) and checks that it holds the session's image ID.
  - The tool's ssh is the admin's. `sudo -n bash` runs `docker run --name emu-session --rm --init --pull never
    --network host` with the container route's hardening (`HardenArgs`: no capabilities, no new privileges, a
    read-only root, user 1000:1000, a `/tmp` tmpfs), its `--pids-limit 2048` and open-file limit and its `/dev/shm`
    (`--shm`, default 1 GiB), the guest's `/home` at the same path (the agent's HOME and workspace, and the siblings
    beside it), the root installs under `/var/lib/emu-*` and `/run/emu` read-only, the container route's proxy
    variables set to the tunnel's guest end `http://127.0.0.1:3128` with `NO_PROXY` the loopback,
    `NODE_USE_ENV_PROXY=1`, `CARGO_BUILD_JOBS` the VM's vCPUs, `LANG=C.UTF-8`, the login's `TERM`, and `EMU_CONTEXT`
    when the session has GitHub context. The image's entrypoint runs; then the container reads the session's
    environment file (policy env, emu's variables, the keys not held), deletes it and starts the tool in
    `/home/agent/work/repo`; a missing workspace still exits 125 and a missing tool 127.
  - The script first removes a container an earlier run left under the name. It removes its container when it ends,
    on SIGHUP (a terminal's hangup when emu ends the tool's ssh) or SIGTERM, which interrupt its wait at once (docker
    runs in the background with the script's stdin), and, without a terminal, when the ssh session's own process (its
    first ancestor named `sshd*`) is gone: nothing signals the script then, so a watchdog checks every second. The
    session's end still kills every process of the agent's (`kill -KILL -1` as the agent), the container's included.
  - The container has no memory or CPU limit of its own: the VM's size is the session's.
- **Reason:** the guest's network namespace carries the tunnel's ends (the proxy, the key forwarder, the MCP gateway,
  the Go module proxy) and published ports on its loopback, and the guest's own filter and vm-pf confine it as
  before; the agent sees no more of it than when it ran in the guest itself (D-400). The Docker socket stays root's:
  `agent` is in no group but its own and nothing mounts the socket. Starting Docker in the push's root lane hides its
  second.
- **Consequence:** the tool gets the session image's whole toolset (the agent CLIs, the compilers, the entrypoint's
  rustup seed and guide pointer). `--shm` applies on this route. Paths stay the guest's (`/home/agent/work/repo`, not
  the container route's `/work/repo`). Docker for the agent's own use is still #111's.
- **Rejected:** the agent in the `docker` group (root in the guest); a bridge network with a relay for the tunnel's
  ports (more parts, the same confinement); the container route's `/work` and HOME volumes (the store and the scripts
  use the guest's paths).
- **Amended (#111):** a repo whose policy sets `docker = true` gives its sessions' container the socket of a rootless
  engine run as the agent (D-470), never root's; without the key nothing changes.

### A Linux golden whose session image is not this emu's is refused, naming the command that remakes it (#120) {#D-412}

- **Decision (owner: emu refuses a golden whose digest no longer matches `image.pin` and its extensions, and `emu vm
  doctor` reports it; implementer: what is compared):**
  - The base: the golden's recorded `emu.assets` must be this binary's asset digest of the session image's sources
    (`ImageAssets`, the field `image.pin`'s line for it is keyed by, and the label `emu build` checks). A session
    (before it takes a slot), the driver's doctor at `emu run` and `emu vm doctor` refuse a golden with another, or
    with no record (one made before this change), with `emu vm golden linux` (after `emu build refresh` when the
    host's image is out of date too).
  - Extensions: a repo whose policy sets `image = "NAME"` runs the golden's copy of `emu-NAME:latest`. A golden without
    one is refused with `emu build NAME, then emu vm golden linux`, and so is a session whose host's Docker cannot
    report `emu-NAME:latest` (not built there, or Docker not answering): nothing can check the copy then. A golden
    whose copy is not the image the host holds now (rebuilt since) is refused with `emu vm golden linux`. One built
    from an earlier definition runs with the container route's note. `emu run`'s host-side check of the extension is
    skipped for this route.
- **Reason:** the asset digest, not an image ID, says which sources an image was built from: a pinned pull and a
  local build of the same sources pass the container route alike, and the guest's image ID differs from the host's
  (D-410).
- **Amended (#302):** an extension's `emu.assets` must be the golden's base's. `emu vm golden linux` leaves another one
  out, and a session refuses a golden that holds one, with `emu build refresh, then emu vm golden linux`. The refusal
  for a golden without the extension is now `emu build refresh, then emu build NAME, then emu vm golden linux`.

### A Linux VM verify run runs its command in the session image's container (#120) {#D-413}

- **Decision:** on the Linux VM route a verify run boots its throwaway clone as before (D-186), starts the guest's
  Docker after the self-check and runs `driver.VerifyScript` in the golden's copy of the job's image (the base, or the
  policy's extension) with the session's container options (D-411), over the admin's login, the environment of the
  container route's verify (`EMU_VERIFY=1`, the policy env, the registry settings) and the image's PATH and locale. The
  time limit's stop still kills the agent's processes, which ends the container.
- **Reason:** a verify command (`go test`, `cargo test`) needs the toolset a session has; the guest has none of it.
- **Measured:** `go test ./...` of a small module passed on a working commit and failed with the test's output on a
  broken one, each run 17-18 s from the clone to the stop.

### A per-session hosts reconfigure waits until the proxy container sees the files emu wrote (#123) {#D-422}

- **Decision (implementer):** before `squid -k parse && squid -k reconfigure`, the command emu runs in the proxy
  container checks the sessions directory against the SHA-256 of each file emu just wrote (`sessions.conf` and every
  host list), 0.2 s apart, up to 75 checks (15 s). It parses and reconfigures at the first check that passes; past the
  bound it fails, naming the files that do not read as written, and the change is put back as for a refused
  reconfigure (D-182). The integration tests' throwaway proxies run the same command.
- **Reason:** in one full `just integration` run, two proxy tests' first reconfigure failed with `FATAL: Unable to open
  configuration file: /etc/squid/sessions/sessions.conf: (2) No such file or directory`, while the file was on the
  host throughout: emu replaces it by rename (`config.WriteAtomic`) and removes nothing but gone sessions' lists, the
  mount is read-only, and no other integration package touches the test's temp directory or container. The container
  read it through a bind mount that had not yet caught up with the rename [INFERENCE: Docker Desktop's file sharing on
  macOS, under the load of the parallel packages; not reproduced]. A view that lags can as well show a file's old
  content: a slot's list keeps its name from holder to holder, so the next session in the slot could be given the
  earlier holder's hosts, which a check on presence alone would not catch.
- **Rejected:** retrying the parse on ENOENT: it passes a stale `sessions.conf` or list. Writing the files in place
  instead of by rename: a reader can then see a half-written file, and a cached size can cut it short. Fixing the test
  helper alone: emu's own proxy reads the same mount the same way.
- **Consequence:** with no lag the first check passes and nothing waits. The proxy image must ship `sha256sum` and a
  `sleep` that takes fractions (GNU coreutils); the integration tests run the command on the pinned image.

### The registry proxy serves container images read-only on a listener of its own whose root is `/v2/` (#64) {#D-430}

- **Decision (#64, step C6 of docs/design/docker-tests.md, the image source of its section 6; implementer: the port
  and the hosts):** `emu-goproxy` serves the image registry API's read paths on a second listener, container
  port 3248 (`goproxy.ImagePort`), whose root is `/v2/`, beside the module and package routes on 3150 (D-111, D-117).
  - It answers GET and HEAD of `/v2/`, `/v2/NAME/manifests/TAG`, `/v2/NAME/manifests/DIGEST` and
    `/v2/NAME/blobs/DIGEST`, and nothing else: another method is 405, another path 404, so push, the catalog, tag
    lists and logins fail. `/v2/` is answered by the proxy itself with `Docker-Distribution-API-Version`.
  - NAME, TAG and DIGEST follow the distribution specification's grammar (lower-case name components with `.`, `_`,
    `__` or dashes between them, at most 255 bytes; a tag of at most 128; a `sha256` or `sha512` digest in lower-case
    hex), checked on the escaped path, so no escape, empty or dot-led element passes (`parseImagePath`, with the fuzz
    target `FuzzParseImagePath`).
  - It serves the public default registry only: the API `registry-1.docker.io`, its token service `auth.docker.io`,
    and the hosts its API redirects blob downloads to, `production.cloudflare.docker.com`,
    `production.cloudfront.docker.com` and
    `docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com` (Docker's allowlist page,
    https://docs.docker.com/desktop/enterprise/allow-list/, lists the CloudFront host as the Pull/Push blob host;
    docker/hub-feedback issue #2442 reports the Cloudflare and R2 hosts as anonymous-pull redirect targets; a missing
    one shows as a refused host in the proxy's log at the first pull). They join `allow-goproxy.txt`; no session list has them.
  - The port follows the last Linux VM slot's listeners (3172-3247, D-400). It is not published on the host and no
    session is pointed at it yet: the session VM's daemon is wired to it as its mirror separately, with the check that
    dockerd accepts it.
  - The health check (`emu-goproxy --check`) asks both listeners; either listener failing ends the process.
- **Reason:** dockerd's `registry-mirrors` takes a mirror as a scheme, host and port whose root serves `/v2/`, so the
  route cannot sit under a path prefix of the existing listener (docs/design/docker-tests.md section 6). Serving it from the same container keeps
  D-117's one proxy, one cache and one egress listener, and it moves with the proxy stack unchanged.
- **Consequence:** a Docker daemon can pull public images of the default registry without reaching a registry host it
  could push to. An image of any other registry is not served. The route counts against the proxy's 10 GiB cache and
  its 8 download slots, shared with sessions and verify runs.
- **Rejected:** a path prefix (`/oci/REGISTRY/v2/`) on port 3150 (dockerd refuses a mirror with a path); a container
  of its own (a second cache, network and egress listener for the same job); the registry hosts on the dev list
  (reopens pushing, D-117).
- **Amended (#127):** a repo table's `allow_dev`, `allow_llm` and `verify_allow` refuse these hosts, as they refuse
  the package registry hosts (D-182).
- **Amended (#111):** a Linux VM session's or verify run's Docker engine pulls through the route as its registry
  mirror (D-471). It reaches the proxy VM's route through the relay's socket for port 3248 (D-463), so the port stays
  unpublished on the host.
- **Amended (#442):** a third port serves GitHub in the proxy VM (D-711).
- **Amended (#473):** the route also serves public images of `ghcr.io`, which a client names in the `ns` query (D-746).
- **Amended (#435):** the port follows the last published listener. Further Linux slots have ports after it (D-755).

### The image route fetches with its own anonymous pull token and sends nothing of the client's request (#64) {#D-431}

- **Decision (implementer):** the proxy asks the registry with a fixed request: its own User-Agent, for a manifest a
  fixed Accept naming the OCI and Docker index and manifest types, and a pull token. Nothing of the client's request
  is forwarded: not its Authorization, cookies or other headers.
  - The token is anonymous. On the registry's 401 the proxy asks the configured token service
    (`https://auth.docker.io/token`, service `registry.docker.io`), never the realm the challenge names, for the scope
    `repository:NAME:pull` alone, and retries once. It keeps the token per repository for the life the service gives
    (60 s to 1 h, less 10 s), at most 256 repositories.
  - A 401 or 403 after a fresh token, which the registry gives a repository that does not exist or is not public, is
    404, the registry's own 404 passes through, and every other failure (the token service's included) is 502.
- **Reason:** a client credential sent upstream would be the session's, and a token the proxy fetched for one client
  must not carry more than a public pull. A fixed realm keeps a registry answer from choosing where the proxy sends
  its next request. Mapping the "missing or private" 401 to 404 keeps it out of verify's fetch error count (D-181) and
  keeps the client from starting a login against the proxy.
- **Consequence:** private images are not served until a host-held credential (D-116) is wired to them, as for the
  package registries (D-117).

### The image route caches by digest after checking it, passes tags through and bounds what it reads (#64) {#D-432}

- **Decision (implementer):**
  - **Cache.** A manifest or blob named by digest is cached in the proxy's cache under
    `oci/<registry host>/<manifests|blobs>/<algorithm>/<hex>`, filed by digest alone, so two repositories share a
    layer. A blob is hashed as it is written and renamed into place only when its hash is the digest
    (`cache.storeChecked`); a manifest is read whole and checked before it is stored. Bytes that do not match are
    removed, answered 502 and fetched again on the next request.
  - **Tags.** A manifest asked by tag passes through uncached. A GET reads it whole and serves it with the digest of
    its bytes, and only when that equals the digest the registry claims in `Docker-Content-Digest`. A HEAD is the
    registry's HEAD, answered with the digest the registry names (the client checks it when it fetches by digest): a
    registry may not count a HEAD against its anonymous pull limit, and a pull resolves its tag by HEAD.
  - **HEAD of a blob** in the cache is served from it; one not in the cache is the registry's HEAD, so a client's
    check does not download a layer. A HEAD of a manifest by digest fills the cache, as the client fetches it next.
  - **Media type.** A manifest's `Content-Type` comes from the manifest itself: its `mediaType`, which must be an OCI or
    Docker index or manifest, or for an OCI manifest without one, `manifests` (index) or `config` (manifest). A body
    that is not a schema 2 manifest is 502 and never cached. The cached file holds the type on its first line and the
    manifest after it, so a hit is served from the file in place, never held in memory.
  - **Bounds.** A manifest is at most 4 MiB (the size the distribution specification requires a registry to accept),
    a blob at most 2 GiB (the registry routes' package bound, which the upstream client's 15-minute limit can fetch),
    the request path at most 512 bytes and a token answer 64 KiB. A blob whose announced length is over the bound is
    refused before any byte is stored. Fills share the 8 download slots and the single-flight of the other routes;
    tag GETs take a slot too. A manifest is held whole only while it is fetched, so at most 8 are in memory.
- **Reason:** the cache is shared by every session and verify run, so it may hold only what the digest names
  (docs/design/docker-tests.md section 6). A tag moves, so caching it would serve a stale image. Keeping the type in
  the manifest's own file keeps one file per object, which the cache's pruning removes whole, and the container's
  256 MiB holds however many clients ask for cached manifests at once.
- **Consequence:** a blob is served only once it is downloaded whole, so a client waits for a large layer's download
  before its first byte. A layer over 2 GiB cannot be pulled through the route.
- **Rejected:** checking the digest again on every serve (the cache is written only by the proxy, and rehashing a
  layer on each hit costs its read); passing a tag's HEAD as a GET (counts against the pull limit on every pull).

### A branch squash-merged after a rebase on the host reads as landed by its closing reference and its files (#98) {#D-440}

- **Decision (owner):** a task branch counts as landed when a commit on the checked-out branch since the branch's
  base carries the branch's `Closes #N` (or its branch name) and touches every file the branch changed. The patch-id
  rule (D-301) stays the exact match.
- **Decision (implementer):**
  - **Where.** A fourth rule of the landed check (`importer.inBranchNow`), after ancestry, the merge and the patch ids,
    so every reader of a branch state takes it: `emu task ls`, `status`, `result`, `emu task conflicts`, `emu ls`,
    `emu review` and `emu land`'s already-landed refusal. The conflict check asks it of a pushed branch too
    (`importer.Landed`), as it asked the patch-id rule. The pushed state takes it against the upstream.
  - **The commits looked at.** Those the checked-out tip reaches and the branch tip does not (`tip ^branch`), so the
    commits since their merge base; a merge commit is compared with its first parent.
  - **The closing reference.** An issue number the branch's own commits (those the checked-out tip does not reach)
    close by a closing line, and a commit there that closes the same number by one. A closing line starts a line of
    the message (subject, body line or trailer), after at most `* ` or `- ` as a GitHub squash body lists the
    branch's commits: `^(close[sd]?|fix(e[sd])?|resolve[sd]?)[: ]+(OWNER/REPO)?#N\b`, case-insensitive
    (`importer.closingLine`). A keyword inside a sentence (`This does not close #98`), on a quoted (`> `) or indented
    line, a bare mention (`(#98)`, a pull request's number) and a reference to another repository's issue are not
    one. The keywords are `emu land`'s (`closingWords`); its list of the issues a landing closes keeps matching them
    anywhere, as GitHub does, since that list is a warning and must not miss one.
  - **The branch name.** Only a merge commit's subject in the forms git and GitHub write: exactly `Merge branch
    'NAME'`, optionally followed by ` into OTHER`, or `Merge pull request #N from OWNER/NAME`. The name in free text
    is not one: a short branch name (`docs`, `fix`, `wip`, `dev`) appears in ordinary subjects such as `docs: update
    README`. Never the checked-out branch's name or its upstream's: a session that committed on the base it was seeded
    from brings back a branch of that name, and `Merge branch 'main' into feat/x` names it for another reason.
  - **The files.** The paths the branch changes since the merge base, renames off; the commit must change each of
    them, whatever else it changes.
  - **Not reverted.** A later commit of the checked-out branch whose message has `This reverts commit <id>` for the
    matching commit (an abbreviated id too), or whose change to one of the paths the branch changes has the patch id
    of the matching commit's change to that path reversed, takes it back, wholly or in part: it does not count. Each
    path's change is a patch of its own for `git patch-id` (`importer.filePatches`), so a later `drop a` commit that
    restores only `a.txt` is a revert, and a whole revert, which reverses every path's change, is one too. A revert
    reverted again still counts as reverted, and a revert git cannot check counts too; both leave the branch not
    landed, the safe side for `emu task forget --landed`.
  - **Cache.** The landed cache keys an answer by the branch tip, the checked tip and the name the rule matched by;
    its version goes to 6 (4 had the unanchored keyword, the name anywhere and no revert check, 5 the revert check of
    the whole change only).
  - **What the rule trusts, and what it does not.** The landed state decides what `emu task forget --landed` deletes
    (D-441), so a false `landed` loses the refs of work that did not land. The rule trusts the issue numbers in the
    branch's own commits, which the session wrote, and the host's commit messages. It checks that the host commit
    says so on a line of its own (the anchored keyword), that it changes every path the branch changes, and that no
    later commit reverts it, whole or for any one of those paths. It does not check the hunks: a session that writes
    another task's issue number into its trailer, or a host commit that closes the same issue and touches the same
    files with a different change, makes the branch read as landed though its own change is not there. Nor does it
    see an undo that is not the exact reverse of one path's change: a later commit that takes back one hunk of a
    path's several, or takes back a path's change and edits that path further in the same commit, or a merge whose
    own change takes it back (merges have no patch id), leaves the branch landed. `emu task status NAME` shows each
    branch's state before a forget; a named forget of a task whose branch reads as landed has the same risk.
- **Reason:** dogfooding #38 after #71, about 20 finished tasks read as conflicting with `main` though all were
  squash-merged: the orchestrator rebased each branch on the host and resolved `DECISIONS.md` (topic lines, entry
  order) or small conflicts there, so the landed squash differed from the branch by those hunks and no patch id
  matched. A message that says which work it lands, with a change to every file that work touched, is what such a
  landing leaves.
- **Consequence:**
  - A commit that closes the same issue and touches the same files lands the branch, whatever its hunks: a host fix
    of the same issue makes the task's branch read as landed, `emu land` refuses it as already in the branch, and
    `emu task forget` deletes its refs (see what the rule trusts, above).
  - A squash whose message closes the issue only inside a sentence, or a merge with a reworded subject, is not
    matched, and the branch stays in the checks until the owner forgets the task by name, with its refs kept.
  - A squash that drops one of the branch's files is not matched, and the branch stays in the checks.
  - Each unlanded branch costs, once per pair of tips, a `git log` of its own commits and a `git log --grep` over
    the checked-out branch's new commits, besides, for each commit that matches, a diff, a `git log` of the commits
    after it and their patch ids over its paths.
- **Rejected:** per-file patch ids of every file but those the host changed too (a resolution in a file the host
  also changed would leave that file unchecked, and the issue's cases have the message to go by); a host branch of the
  same name merged into the checked-out branch (a GitHub squash leaves no such branch behind); the branch name or a
  closing keyword anywhere in a message, as first built (an ordinary `docs: ...` commit landed a branch `docs`, and
  `This does not close #98` landed #98's branch, each deleting refs under `forget --landed`); checking the hunks
  of the matching commit (the host's resolution is exactly what differs, the case this rule exists for).

### `emu task forget` retires finished tasks, and their imported refs once their work landed (#98) {#D-441}

- **Decision (owner):** `emu task forget NAME...` and `--landed` drop finished tasks (record, refs, agent refs) after
  their work landed, keeping `emu rm`'s workspace rules.
- **Decision (implementer):**
  - **Command.** `emu task forget NAME [repo]`, `--names NAMES [repo]` (as `emu task ls --names`, repeatable) and
    `--landed [repo]`. Several names go through `--names`, so the repo stays the last operand as in every task command.
  - **What goes.** The task's workspace (clone and HOME on every backend) and its records, as `emu rm` removes a task
    workspace (`workspace.PlanTasksRemoval`, sharing `PlanTaskRemoval`'s proofs: idle, not in use, no work `emu
    import` has not brought back, under the repo's tasks lock), which frees the name. When every branch of its work
    (not at a seed, D-220, and not superseded, D-301) is `landed` or `pushed`, its refs under
    `refs/agent/<task workspace>/` go too, with the reviewed, published and verify records of them
    (`importer.DropImported`): a ref already gone counts as deleted; a ref that names another commit than the check
    read refuses the drop, and none of the task's refs is deleted; the others go in one `git update-ref --stdin`
    transaction that deletes each only while it names the commit read.
  - **Checked under the locks.** A first check picks the tasks to plan. The plan holds the repo's tasks lock and each
    planned workspace's lock (an import of a task takes its workspace lock, so none writes its refs meanwhile); the
    check runs again there on the records and refs as they are then, and only that answer counts. A task that no
    longer qualifies leaves the plan (`TaskRemoval.Retain`): `--landed` lists it as kept; a named forget refuses.
    Commits on the checked-out branch are the owner's and take no lock: one that moves `HEAD` after the second check
    is not seen.
  - **Order, and partial failure.** Each planned task goes in turn, the locks held (`TaskRemoval.RemoveEach`): its
    refs first, then its workspace and record. A failure stops that task alone, the others still go, and the command
    exits 1 naming it. Refs that cannot be deleted keep the whole task, so no ref is left without a task. A workspace
    the backend cannot remove keeps its workspace and record with its refs already deleted (its work is landed); a
    named `emu task forget NAME` finishes it, while `--landed` keeps it as having no landed branch.
  - **A task with work not landed.** Named, it is forgotten with its refs kept, as `emu rm` keeps them: the refs are
    the host's copy of that work, and a task reworked by another one (#98's second case) has no other way to leave the
    listing. `--landed` keeps it.
  - **Refusals.** Named tasks go together or not at all as far as the checks go: a name the repo lacks, or a task
    queued, running, waiting for an answer, in use or holding unimported work at either check, refuses the command
    before anything is removed, naming each with its `try:`. A failure while removing (above) is not a refusal.
    `--landed` takes each task with at least one landed (or pushed) branch and no other branch of work, and lists
    every other task as kept with the reason.
  - **Record.** Each forgotten task writes a `forget` action line to the session record (`dropped` when its refs
    went); `emu log` shows `refs deleted`.
  - **Surfaces.** The terminal only: no tool of the control surface runs it, so a host agent without a shell cannot
    remove a task's workspace or refs.
  - **Amended (#272):** the task's runner log and its rotated copy go too, once the workspace and record are removed; a
    log that cannot be removed warns. `emu rm` keeps a task's log, as `emu schedule rm` keeps a schedule's and as
    transcripts are kept.
- **Reason:** a finished task's record and branches stayed in `emu task ls` and in every conflict check until `emu rm`
  of its workspace, one task at a time, and `emu rm` keeps the refs, so the task's branches stayed as orphans.
- **Consequence:**
  - A forgotten task's landed work is reachable only from the branch it landed on; its refs and verify results are
    gone. A branch the landed check calls landed wrongly (D-440, what the rule trusts) loses its refs this way.
  - A waiting task is refused: `emu task cancel` ends it first.
  - The conflict check's caches are the repo's and are not touched; the pairs of a forgotten task drop out at the next
    full check.
- **Rejected:** variadic `NAME...` operands (the repo operand of every task command would then be ambiguous with a
  task name); deleting the refs of work not landed (the only copy once the workspace is gone, against D-131's reason);
  a `--force` (the owner's flag, which no task verb takes, D-131).

### `emu task ls` leaves out, after 14 days, finished tasks the conflict check cannot place (#98) {#D-442}

- **Decision (owner):** `emu task ls` hides tasks the conflict check cannot place after 14 days; `--all` shows them.
- **Decision (implementer):**
  - **Cannot place.** A finished task with a branch of work that conflicts with the checked-out branch, or whose
    conflicts are not known (its branches unreadable, or none of its merges worked out). A task whose branches are all
    landed, unchanged or superseded, or merge cleanly with the checked-out branch, can be landed or forgotten and
    stays listed; a conflict with another task's branch alone does not hide one either.
  - **14 days** after the task's last recorded state (`updated_at`, else its start), as `HideAfter`.
  - **Shown.** `--json` names the tasks left out in `hidden`; the text form ends with one line naming them, `emu task
    ls --all` and `emu task forget`. `--all` lists every task, and `--names` lists the tasks it names whatever their
    age. A task left out still takes part in the conflict check, so another task's count can include a pair with it.
  - **`task_list`** returns every task, as before, with `hidden` empty: it has no `--all` to show the rest, and the
    host agent has no `forget` to retire them.
- **Reason:** tasks whose work landed in a form no rule matches, or that were abandoned, kept their conflicts in every
  listing; after two weeks a conflicting finished task is either landed in another form or stale.
- **Consequence:** a task with a real conflict waiting for the owner for more than 14 days drops out of the default
  listing; the last line names it.

### The Linux VM route's proxy is a proxy VM of the instance's own (#110) {#D-460}

- **Decision (owner, on #62: Squid, the key forwarders and the Go module proxy in one long-lived proxy VM, reached over
  the pinned ssh tunnel; implementer: the rest):** while `linux_route = "vm"`, the Linux VM route's sessions and
  verify runs use their emu instance's proxy VM, one Linux VM that holds only emu's proxy services:
  - the proxy's compose project, `compose.yaml` unchanged, in the guest's Docker: Squid with the `squid.conf` and lists
    emu renders for the Docker stack, so its rules are the Docker stack's (D-012's consequence), and the Go module
    proxy with its image route (#64);
  - each session's key forwarder and MCP gateway, as containers of their images (D-463).
  The container route and the macOS VM route keep the Docker stack; moving them is #112. (Amended by D-511: the macOS
  VM route uses the proxy VM too. Superseded by D-512: a macOS host has no Docker stack, only the proxy VM; a Linux
  host's container route keeps the Docker stack.)
- **The MCP gateway moves too:** it holds the MCP servers' access tokens, key material as much as the provider keys,
  and leaves through Squid's mcp listener. Left on the host, every Linux VM session with an MCP server would still need
  the Docker stack's mcp listener for it, and its tokens would stay outside the VM boundary the keys moved behind. In
  the proxy VM it leaves through that Squid's mcp listener, which no session reaches.
- **Reason:** the services that hold the keys and decide every session's egress no longer share Docker Desktop's
  kernel with the sessions or with other containers (D-012), and nothing in the VM reaches the internet but through
  Squid and emu's forward on the host (D-466). One VM per instance, not per session: the Go module cache, Squid's log
  and the start cost are paid once.
- **Consequence:**
  - The Linux VM route no longer starts the Docker stack. The host's Docker still builds and holds the images the
    goldens and the proxy VM load.
  - `emu denied` and `emu allowed` read the Docker stack's log only. A Linux VM session's requests are in the proxy VM's
    Squid log (`docker exec emu-proxy` in the guest); reading it is not part of #110.
  - `emu reload` stops the proxy VM, which boots again with the current policy (D-467).
- **Rejected:** a Squid in each session VM (the agent's VM would hold the allowlist's enforcement and the keys); a proxy
  VM per session (a cache and a start per session); the Docker stack for the Linux VM route until #112.

### The proxy VM is a clone of the Linux golden, its service images loaded from the host and checked by their layers (#110) {#D-461}

- **Decision (owner: preloaded and digest-checked the way the session image is, or native with a reason; implementer:
  preloaded):**
  - The bundle is `vm_dir/linux-proxy/<instance's prefix>proxy.bundle` (`emu-proxy.bundle`, `emu-NAME-proxy.bundle`), an
    APFS clone of the newest Linux golden, kept between boots.
  - The first boot of a new bundle loads, from the host's Docker, Squid at `compose.yaml`'s pinned digest (pulled on the
    host when missing, as compose would), and the Go module proxy, key forwarder and MCP gateway images built from this
    binary's sources (their tags carry their sources' digest; built when missing). Each is saved by its image ID and
    loaded over the admin's ssh as the golden's session images are (D-410), and tagged `emu-proxyvm/ROLE:loaded` in the
    guest. A copy whose layers (the ordered digests of its uncompressed layers, which a save and a load keep) are not
    the host image's is refused, and nothing starts.
  - `<bundle>.json` (0600) records the golden and, per image, its host ID, its layers' digest and its guest ID. Every
    boot compares the record with the host's images now and the newest golden, and makes the bundle again when either
    changed (the Go module cache goes with it); before compose starts, it compares the guest's image IDs with the
    record and loads the images again when they differ.
  - A bundle whose guest no longer matches its host key pin (ssh's "Host key verification failed") loses its record,
    so the next boot makes it again instead of every boot failing.
- **Reason:** what the Linux golden does for the session image (D-410): no registry pull in the guest, which has no
  egress but Squid's, and exactly the images the Docker stack runs. Layers rather than IDs: a single-platform save gets
  a manifest of its own, so the guest's ID is not the host's (D-410), and labels would not cover Squid, which emu does
  not build.
- **Consequence:** the bundle also holds the golden's session images, which APFS shares and nothing in it runs. A new
  Linux golden or a changed service image costs one image load (the four images are about 390 MB as Docker reports
  them, Squid's 365 MB).
- **Rejected:** Squid and the Go binaries installed in the Linux image: Debian's Squid is not the pinned image (another
  version and layout), and every change to the key forwarder or the Go module proxy would need a new Linux image and a
  release (D-390); a pull in the guest (registry egress of its own).
- **Amended (#112):** Squid, and each helper image `image.pin` pins for this binary's sources, is pulled by digest into
  the host's image cache and loaded from it (D-510); its record's layers come from its config's `diff_ids`, which the
  guest's copy must match as before. Only a helper no pin names is still built and saved by the host's Docker.
- **Amended (#112, D-510, D-512):** the service images come from emu's image cache: pinned ones pulled there, an
  unpinned helper the one `emu build` made in a build VM, refused naming `emu build base` when the cache lacks it.
  Layers are read from the cached image's config.

### The proxy VM's configuration goes in over the admin's ssh; its filter lets nothing out; emu answers its DNS (#110) {#D-462}

- **Decision:**
  - At each boot the supervisor copies one tar, on the admin's ssh stdin, into `/var/lib/emu-proxy` (root-owned):
    `compose.yaml`, an override (`compose.vm.yaml`: the guest's Squid tag with `pull_policy: never`, its DNS at the
    egress network's gateway, its fixed address 172.29.254.2 on an egress network of 172.29.254.0/29, and the image
    route's port published on the loopback), the compose variables (the default instance's names, every port at its
    container port, the instance's Go module proxy subnet, which `squid.conf` names), the rendered files, the
    per-session files, the boot's filter, the DNS relay and an sshd drop-in. No share or argument carries them, and no
    key or token is among them (D-463). The pools may not overlap the egress network: Squid's VM listeners refuse the
    pools' sources, and the tunnels arrive from its gateway.
  - The boot's filter replaces the image's `table inet emu_guest` (D-392) in one transaction: input and output as the
    image has them, with the egress forward's port open to Squid's address alone ahead of the input rules (D-466);
    forwarded, only replies come in from the uplink and nothing goes out; a NAT table sends Squid's DNS (port 53 of
    the gateway) to the relay.
  - DNS: the supervisor answers A and AAAA questions with the host's own resolver (30 s TTL, at most 512 bytes, other
    types refused) on an owner-only Unix socket; the relay's ssh forwards the guest's 127.0.0.1:3129, a port the
    image's sshd lets a remote forward use (D-391) and nothing in the proxy VM uses, to it; in the guest a Python relay
    (the image's Python 3, cloud-init's), a transient unit with a dynamic user, asks each UDP question over that TCP
    forward.
  - The sshd drop-in, in a file that sorts before the image's `000-emu.conf`: `PermitOpen any` lets the admin's local
    forwards reach the sidecars' Unix sockets (D-463); `GatewayPorts clientspecified` with `PermitListen
    127.0.0.1:3129 172.29.254.1:3127` lets its remote forwards listen on the DNS forward's port and on the egress
    forward's (D-466), and nowhere else. Only emu's keys log in, and the admin has root in the guest.
- **Reason (measured on the development host, macOS 27.2):** vmnet's DNS forwarder at 192.168.64.1:53 answered no
  query from the guest, over UDP or TCP, with the uplink open; a listener of an ad hoc signed program on vmnet's host
  address got no packet (the macOS application firewall; the system's Python, which Apple signs, got them); the guest
  has no resolver of its own (D-392). sshd's `PermitOpen 127.0.0.1:*` refuses every Unix socket ("Received request to
  connect to path ..., but the request was denied").
- **Rejected:** systemd-resolved with the forward as its server (it asks over UDP first; refused questions fail until
  it falls back to TCP, and it tries UDP again later); DNS over TLS through resolved (it ended the handshake with a
  self-signed certificate); a public resolver (another party learns the names, and the host's resolver settings no
  longer apply); editing `compose.yaml` (the Docker stack's file stays as it is; the override carries the
  differences).
- **Amended (#435):** the override adds a second Squid at 172.29.254.3. The filter's rules name both addresses, and
  Docker gives other containers of the egress network addresses out of 172.29.254.4/30 (D-755).

### A Linux VM session reaches the proxy VM through the host's sockets; its key forwarder and MCP gateway run there (#110) {#D-463}

- **Decision:**
  - The relay is one ssh as the proxy VM's admin, with a `-L` from `$EMU_TMP/proxyvm/l-PORT.sock` (the directory 0700,
    each socket 0600, replaced when the relay starts again) to the guest's loopback port PORT, for every Linux slot's
    VM listeners and verify listener and the Go module proxy's two ports, the DNS forward of D-462 and the egress
    forward of D-466.
  - A session's tunnel keeps its `-R` forwards and its guest ports (D-188, D-411); each forward to the proxy ends on the
    relay's socket for its listener instead of a host port: the slot's listener for its profile and class, the
    verify listener for a verify run, the Go module proxy for dev. Squid tells the slots, profiles and classes apart by
    listener, as before.
  - The key forwarder and the MCP gateway: the session's ssh as the admin runs, as root, a container of the guest's
    copy of their image with `--network host`, the admin's user, no capabilities, no new privileges, a read-only root,
    256 MB, one CPU and 64 processes, listening on a socket in `/run/emu-proxy/KIND-PID-RANDOM` (0700, the admin's) and
    leaving through Squid's keys or mcp listener on the loopback. The same ssh forwards the session's owner-only host
    socket, which its tunnel already forwards the guest's port to, to that socket, and carries the keys, credentials,
    tokens and the gateway's protocol on its stdin and stdout. Closing its stdin ends the container; the ssh's end
    (emu run gone) removes it; each boot removes any left.
  - The image route's socket (`l-3248.sock`) is ready for the session VMs' Docker (#111), whose forward is #111's.
- **Reason:** no host TCP port carries a key or reaches a slot's listeners (design section 8 item 9): another local
  user can enter neither socket directory. A session VM never reaches the proxy VM: every guest's filter and the
  host's pf drop guest-to-guest traffic.
- **Consequence:** while the proxy VM is down a session's connections fail at once and work again once the relay is
  back; nothing in the session VM changes.
- **Rejected:** the session VM reaching the proxy VM directly (a jump through the host's ssh: the session VM would
  reach the proxy VM's sshd); host TCP ports; the forwarders on the host (the keys would stay outside the VM boundary).
- **Amended (#112, D-511):** a macOS VM session's tunnel, key forwarder and MCP gateway work the same way, and the
  relay forwards the macOS slots' listeners and verify listeners too.
- **Amended (#111):** a Docker session's or `verify_docker` run's tunnel forwards the guest's `127.0.0.1:3132`, its
  engine's registry mirror, to `l-3248.sock` (D-471).

### The proxy VM has a supervisor of its own: started on demand, stopped when idle, booted again after a crash (#110) {#D-464}

- **Decision:**
  - The supervisor, the hidden `emu vm proxy serve`, is started detached (its own session; its log is
    `<StateDir>/vm/proxy/serve.log`, which a start over 1 MiB makes `serve.log.1`) by a session or verify run that finds
    none running, and holds the instance's
    `run.lock` for its life. It publishes `state.json`: its pid, the boot's number, ready or not, the address and slot,
    the last failure or how the last boot ended.
  - Every emu process that needs the proxy VM holds the instance's `use.lock` shared until it exits. The supervisor
    looks every second; once nobody has held it for 10 minutes, it takes it exclusively (a session that comes waits),
    shuts the guest down and exits.
  - A proxy VM that stops by itself while sessions use it (a crash, emu-vm killed, the boot's 24-hour deadline) is
    booted again, with every boot's checks. So is one whose Squid stops answering: every 10 seconds the supervisor
    sends Squid a CONNECT to a `.invalid` name (refused without a lookup) through the relay, and after three probes
    in a row without a status line it stops the VM. Virtualization.framework has handed 4 KiB-page Linux guests
    zeroed pages while the Mac was short of memory (seen here: an inode block read wrong and ext4 read-only, which
    D-500's disk caching mode addresses, and oopses on zeroed kernel memory, which it does not), with the VM and its
    sshd still up; the guest's `kernel.panic_on_oops=1` halts such a kernel instead of letting it write damaged data
    to the disk the next boot keeps (the framework does not act on its reboot, so the probe stops the VM). The
    supervisor gives up after three failed boots in a row while used, or after the third ready boot within 30 minutes
    that ended by itself; its state then holds why, which `emu vm proxy status`, the doctors and the sessions report.
  - A Linux VM session watches its proxy VM every second: it starts a supervisor when none runs, except after `emu
    down` (the state says so: only a new session starts it) or within 10 minutes of one giving up, which it tells the
    session's terminal once; and in a later boot it starts its key forwarder and MCP gateway again (emu run still
    holds their values). A new session always tries.
  - Proxy VMs take slots of their own: four, `$EMU_HOST_STATE/vm/proxy-slots/{0..3}`, MACs `02:65:6d:75:03:01` to
    `:04`, 2 vCPUs and 2 GB each. A proxy VM's slot is taken outside the memory cap, so no session can keep it from
    booting or booting again; the sessions pay for it instead: under `linux_vm_mem` (D-402)
    a Linux VM session or verify run counts its instance's proxy VM's 2 GB, refused at once when the two can never fit
    (naming the proxy VM), and reserved in every start while that proxy VM holds no slot (when it does, its slot's
    holder line counts it). They do not count for `machine_cap` (no session runs there) nor stop the reaper deleting
    unstarted clones; they keep the vm-pf rules loaded.
  - **Amended (#361):** `state.json` also holds the supervisor's start time. A stop signals the pid only when the
    process has that start time. A state without one, from an earlier emu, is trusted by pid. `emu reap` clears a dead
    supervisor's ready state and keeps its pid and start time.
- **Reason:** emu-vm stops its VM when its parent exits, so the proxy VM needs a parent that outlives any one session.
  D-013 rejects a supervisor of sessions; this one owns the proxy VM alone.
- **Consequence:** `emu down` and `emu vm proxy stop` end it cleanly (SIGTERM); a killed supervisor takes emu-vm with
  it (parent-death stop), and a running session's watch, or the next session, starts another.
- **Rejected:** the first session as the proxy VM's parent (its end would cut the others); a LaunchAgent (it would run
  while no Linux VM session does, and adds to the install).
- **Amended (#266, D-565):** proxy VMs' slots have no MACs, and a proxy VM neither loads the vm-pf rules nor keeps them
  loaded.
- **Amended (#433):** a macOS VM session, verify run, `emu vm open` or golden provisioning counts its proxy VM's 2 GB
  too (D-650).
- **Amended (#435):** the health probe asks both Squids, and one that does not answer counts as a miss (D-757). The
  supervisor raises its open file limit for the relay (D-758).

### Per-session hosts reach the proxy VM's Squid by copying the files in, then parse and reconfigure (#110) {#D-465}

- **Decision (owner, after #123: the reconfigure takes the files and does the same visible-before-parse check; over ssh
  copying them in and parsing is enough):** the Linux VM driver's reconfigure sends the rendered per-session files (the
  files D-422 checks for) as a tar on the admin's ssh into the guest's sessions directory, each by rename, removes the
  lists `sessions.conf` no longer names, then runs `squid -k parse && squid -k reconfigure` in the proxy container as
  root. With no proxy VM ready it sends nothing: each boot copies the host's sessions directory, under the sessions
  lock, before Squid starts.
- **Reason:** the files are written in the guest, in the directory Squid's bind mount shows directly: the lag D-422
  waits for is Docker Desktop's file sharing between the host and its VM, which this path does not cross.
- **Consequence:** the host's sessions directory stays the one state (D-182, D-188), and the Docker stack's copy also
  holds the Linux slots' entries, which match nothing there. `emu reap`'s drop of a dead session's slot lease
  reconfigures the Docker stack only; the proxy VM keeps that entry until the slot's next holder replaces it before its
  tunnel opens, or the proxy VM's next boot.
- **Amended (ready state):** the boot publishes it under the sessions lock, after sending what changed since its copy.
  A change made before that is applied by the boot, a later one by the session that makes it.
- **Amended (#435):** both Squids parse the files before the first rereads them (D-757).

### The proxy VM gets no pf rule: Squid's upstream leaves through emu's forward on the host, over the relay's ssh (#110) {#D-466}

- **Decision (owner, after the security review of a `vm-pf proxy` pass rule: a host-side forward over the ssh emu
  already holds, as D-462 does for DNS):**
  - The host's pf treats the proxy VM like every other guest. vm-pf keeps its four verbs and its one anchor, no rule
    names a guest's address, and `up` kills the guest addresses' states at every run. Root in any guest gets no direct
    egress.
  - The proxy VM's `squid.conf` is the Docker stack's, rendered from the same policy, plus one parent:
    `cache_peer 172.29.254.1 parent 3127 0 no-query no-digest no-netdb-exchange default name=emu_host` and
    `never_direct allow all` (`proxy.VMSquidConf`). Squid's own rules decide what goes there, unchanged: CONNECT to
    port 443 of an allowlisted name, no IP literal, no name resolving to a private address. Nothing goes direct.
  - 172.29.254.1:3127, the egress network's gateway, where the Squid container reaches it, is the relay's `-R` to an
    owner-only socket of the supervisor, `$EMU_TMP/proxyvm/egress.sock`. The proxy VM's sshd drop-in sets
    `GatewayPorts clientspecified` and `PermitListen 127.0.0.1:3129 172.29.254.1:3127` (D-462). The guest's filter
    drops anything to port 3127 that is not from Squid's address, ahead of its other input rules, so no other container
    and no process of the guest (the sidecars share its network namespace, D-463) reaches it. Its forward chain lets
    nothing out of the uplink.
  - The supervisor serves one HTTP CONNECT per connection, as the owner, with the host's resolver and network. It
    accepts only port 443 of a host name, never an IP literal. It looks the name up itself and dials, by address,
    only its public IPv4 addresses (not 0/8, 10/8, 100.64/10, 127/8, 169.254/16, 172.16/12, 192.0.0/24, 192.0.2/24,
    192.168/16, 198.18/15, 198.51.100/24, 203.0.113/24 or 224/3). A name with none gets 403; a dial that fails, 502.
    It answers 200 and carries the bytes. When the boot ends, it closes every connection it carries.
- **Reason:** the earlier version of this entry added a fifth verb, `vm-pf proxy`. It passed TCP from each running
  proxy VM's address to port 443 of public addresses, in an anchor evaluated before the guests' block. pf has no MAC
  binding there. Root in any session guest could take a proxy VM's address and answer ARP for it, or get its own
  address added with a DHCP lease under a proxy VM's MAC, and so reach any public HTTPS address past Squid. A rule
  could also outlive its proxy VM when `vm-pf proxy` failed, and pass a later guest of that address. A macOS guest's
  filter is inbound only, so that guest's agent needed no root. The states of dropped addresses were never killed.
  Without a rule, none of these exist. The forward gives Squid the reach the rule gave it, port 443 of public IPv4
  addresses, and enforces it on the host, where no guest can change it.
- **Measured (2026-12-15, the development host, macOS 27.2, the instance `w110`, `EMU_VM_IT_NO_ROOT=1`):** the
  download was static.rust-lang.org's `rust-1.83.0-aarch64-unknown-linux-gnu.tar.xz` (237,502,772 bytes, dev's
  allowlist), three times from a dev session (its tunnel, the relay, Squid) and three times from the proxy VM's own
  loopback through Squid's dev listener. The rule version ran first and this version straight after, on the same
  bundle. No pf was loaded in either run (the test answers vm-pf), so the rule version's path was vmnet's NAT. The
  host was busy: load average 24.0 at the first run's start, 20.7 at the second's, 9.0 at the end.

  | path | rule version (s) | forward (s) |
  |---|---|---|
  | session | 55.7, 61.8, 53.3 (mean 56.9) | 52.1, 47.6, 56.6 (mean 52.1) |
  | proxy VM's loopback | 65.5, 58.4, 59.5 (mean 61.1) | 59.5, 62.2, 46.9 (mean 56.2) |

  - The same file fetched on the host took 50.1 s before the runs and 53.8 s after them, so the internet link (about
    4.5 MB/s) set every number.
  - Time to first byte through a session was 0.34 to 0.44 s with the rule and 0.26 to 0.43 s with the forward.
  - The forward cost nothing measurable at this link speed. Its cost at higher speeds was not measured: the forward
    refuses private addresses, so no faster local source can stand in for the internet.
- **Consequence:**
  - An upstream byte crosses the relay's ssh twice on its way to a session: in through the egress forward, and out
    through the listener's socket.
  - Squid logs the parent (`FIRSTUP_PARENT/172.29.254.1`) instead of the server's address.
  - While the relay starts again, Squid's requests fail, as the sessions' do already.
  - Root in the proxy VM itself still reaches what the forward allows, as it did under the rule.
  - The sudoers rule, `emu vm install` and `emu vm doctor` are as before #110.
- **Rejected:**
  - the pass rule with a fresh ARP check of the address (no MAC binding: above);
  - a vmnet network of its own for the proxy VM, or a rule on its bridge member (`net.link.bridge.pfil_member`, a
    host-wide change);
  - ssh's dynamic `-R` (SOCKS), which Squid cannot use as a parent;
  - keeping `up`'s kill of guest states only on a not-up to up change. It kept the proxy VM's connections alive across
    a session start. Those connections are now the host's own, which `pfctl -k` of guest addresses does not touch.
- **Amended (#139):** a failed lookup, or a lookup whose every public address fails to connect, is tried again each
  second for up to 20 s before the 502. The refusal in `serve.log` gives the last error and the number of tries, and
  a later try that connects logs the error before it. In one root run of the Linux VM suite, two tests a minute apart
  each got 502 for all five CONNECTs to github.com their guest's self-check made a second apart, while the host
  reached it right after; the forward kept no reason. Squid hands a parent's 502 to its client and tries no other path
  (one parent, `never_direct`), so one failed lookup or dial on the host, which can fail for seconds while its network
  changes, was the client's answer. Stopping a boot also ends the lookups and dials it waits on.
- **Amended (#152):** the session's self-check tells that 502 apart from a confinement failure. An allowed site whose
  CONNECT gets 502 is an upstream failure: the script prints its own line naming the site and exits 3 when no other
  check failed, and the session is refused with a message that names the host's network or the site and says to check
  the connection and start again, not that the guest's network is not confined. Any other mismatch (an allowed site
  refused or unanswered, a denied one let through or answered 502, the filter, direct internet, the host's ports, the
  Go module proxy) is a confinement failure and exits 1, which wins when both occur. Only 502 counts: Squid relays the
  parent's non-200 reply as it is.
  - Measured on a live proxy VM (#160), no state gave an allowed CONNECT 503 or 504. With the relay's ssh gone it got
    no status at all, at once, until the supervisor had started the relay again about 3 s later, which the first
    check's tries cover. With the forward's socket gone while the relay was up it got a 502 at once, Squid's own, which
    the check cannot tell from the forward's by the status line; only a stopped proxy VM closes the forward, and a
    session start then waits for a new one, so no session's check runs in that state.
  - The forward answers that 502 only once its whole 20 s budget is spent, so the guest's CONNECT waits for a status
    line for that budget plus 5 s, derived from it (`selfCheckConnectWait`); it had waited 8 s, which read an offline
    host as no answer. Only a proxy that says nothing waits that long: a refused CONNECT is answered at once.
  - The first check's five tries, which cover a tunnel still coming up (no answer), end at once on a 502 from an
    allowed site, the forward's final answer; every other mismatch keeps them.
  - Worst cases of a dev-profile self-check of a claude session (four CONNECTs, two of them allowed): with the host
    offline, each allowed one waits the forward's 20 s, about 40 s, and the refused two are answered at once; with a
    proxy that accepts the connection and never answers, the first check makes five tries of 25 s with a second between
    them, 129 s, and each of the other three one try, 75 s: about 3 min 24 s, and 25 s more for each further check.
- **Amended (#153):** each address's dial gets 5 s of its own within the 20 s. The dial had no timeout of its own, so
  an address whose SYN is dropped held the whole 20 s and the name's other addresses were never tried, though one of
  them would have answered. The addresses are still dialled in order, one at a time, and a dial that fails sooner
  (refused, no route) moves on at once.
- **Amended (#435):** the guest's filter lets two addresses reach port 3127, one for each Squid (D-755).

### `emu vm proxy status|stop`, doctor, down, reload and reap cover the proxy VM (#110) {#D-467}

- **Decision:**
  - `emu vm proxy status` prints the supervisor's state, the bundle and its images, and the log; `emu vm proxy stop`
    ends the proxy VM (a running session boots it again).
  - `emu down` stops it, and its state then says so: no running session's watch starts it again, so it stays down
    until the next `emu run`; the compose project is brought down whether or not that stop failed. `emu reload` stops
    it, so it boots with the current policy. Neither makes the proxy VM's state directory for an instance that never
    ran one.
  - `emu doctor` has a "Linux VM route: proxy VM" line while `linux_route = "vm"`, missing only when its last boot
    failed and no supervisor is trying again; `emu vm doctor` prints its state.
  - `emu reap` (the Linux driver's part) clears what a killed supervisor left: its sockets and its ready state.
- **Reason:** the proxy VM is a long-lived VM that sessions depend on; each place that already covers emu's proxy and
  VMs covers it too.
- **Amended (#304):** `emu down`'s mark is the file `down` in the proxy VM's state directory, written before the
  supervisor is signalled and removed only by a new start. A stop waits for the signalled process: a running session's
  watch may take the run lock for a new supervisor before the stop sees it free.

### A Linux VM session's agent gets a rootless Docker Engine of its own in its VM when the repo sets `docker` (#111) {#D-470}

- **Decision (owner, on #111: the engine runs rootless, as the agent user in its VM; the agent must not be able to
  unload the guest's filter or get root in the VM; implementer: how):**
  - On the Linux VM route (`linux_route = "vm"`) a session whose repo sets `docker = true` gets a second engine
    beside root's (D-411): rootless dockerd (Docker's `dockerd-rootless.sh` and rootlesskit, the rootless extras of
    the engine's pinned version), run as the agent's uid in a transient system unit, `emu-docker.service`, that the
    admin starts with its cgroup delegated. Its data, XDG data and config homes are under `/var/lib/emu-docker`
    (outside HOME, so the export keeps none of it), its socket in `/run/emu-docker` (the agent's, 0700), and its
    configuration a root-owned file emu writes (D-471), so nothing in HOME chooses where it sends traffic.
  - The session's container, which root's engine still runs, gets `/run/emu-docker` at the same path (a client such
    as the Testcontainers reaper mounts the socket path it reaches the engine by), the guest's docker CLI with its
    compose and buildx plugins read-only (the session image has none; these are the engine's pinned versions),
    `DOCKER_HOST` and `TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1` (rootlesskit publishes mapped ports on the guest's
    loopback, which the container shares). Root's engine's socket is never shared; its profile is unchanged.
  - The engine's user namespace maps root to the agent's uid and 1-65536 to the agent's subordinate ids
    100000-165535 (`/etc/subuid`, `/etc/subgid`: the agent's line only), through `newuidmap` and `newgidmap`
    (Debian's uidmap). Its containers' network is rootlesskit's, behind slirp4netns, while dockerd itself stays in
    the guest's network namespace (rootlesskit's detached network namespace, which Docker 29.10.1's script uses).
  - A repo without the key gets none of this. `policy.DockerRefusal` returns nil for the Linux VM route only; every
    other route refuses with its message of D-360, and `emu policy show` marks the switches refused there.
- **Network driver: slirp4netns, not pasta.** The #44 and #58 spikes measured rootless Docker's whole matrix with
  slirp4netns, and it is the driver Docker's script picks when installed; its gateway forwards to the guest's
  loopback (rootlesskit's host loopback, left on) so nested containers reach the session's proxy there, and every
  other connection it makes for them is a socket of the agent's in the guest, which the guest's filter drops. pasta
  would do the same faster, but it was not measured, and throughput is not what these sessions need.
- **The sidecar's R1 to R6** (design 5.1, section 12) are not carried over, and nothing replaces them: the session's
  VM is the boundary (D-476).
- **What holds, measured in a session (#111):** the agent has no sudo; a `--privileged` nested container's uid map
  starts `0 1000 1` (its root is the agent); it cannot write the guest's `/usr` through `-v /:/host` or the guest's
  `/proc/1` with `--pid host`, cannot add a link to the guest's network with `--network host`, and has no direct
  connection there either; after those attempts the session itself still has no direct egress. The guest's
  nftables filter is root's and stays loaded, so vm-pf is not the only egress layer.
- **Reason:** the owner's: the agent must not be root in its VM, so the guest's own filter, the root-owned installs,
  sshd and the host key stay out of its reach, as without Docker.
- **Consequence:** two engines start in a Docker session (root's for the session container, the agent's for its
  work); the image gains the rootless extras, uidmap and slirp4netns. The design's sidecar (section 5.1), its helper
  image and its volume reaping are not built.
- **Rejected:** giving the session container root's engine (root in the guest: the agent could unload the guest's
  filter, the first version of this change); the R1-R6 sidecar on root's engine (the relaxations again, around a
  kernel that holds nothing else, D-476); the agent in the guest's docker group (the same root); pasta (above).

### A Docker session's engine pulls through the tunnel: its proxy is the session's, its mirror the image route (#111) {#D-471}

- **Decision (implementer):**
  - The agent's engine's configuration is written in one place, `dockerDaemonConfig`
    (`internal/driver/vm/linux_docker.go`), root-owned at `/etc/emu-docker/daemon.json`: its proxy (its own pulls and
    BuildKit's fetches) is the tunnel's `127.0.0.1:3128`; on `dev` and in verify runs its registry mirror is
    `http://127.0.0.1:3132` (dockerd allows plain HTTP on the loopback); the bridge `172.17.0.1/16` and every other
    network from `172.18.0.0/16` in /24s, inside the engine's namespace, so NO_PROXY can name them; and the cgroupfs
    driver, since the agent has no systemd user manager.
  - The tunnel forwards the guest's `127.0.0.1:3132` to the image route (D-430) of the instance's proxy VM, as it
    forwards the proxy's and the Go module proxy's ports: to the relay's socket for the route's port 3248,
    `$EMU_TMP/proxyvm/l-3248.sock`, which the relay forwards to the proxy VM's loopback, where its compose override
    publishes the route (D-463). The port is not published on the host. sshd's `PermitListen` gains 3132, and
    `--publish` refuses that port as it refuses the tunnel's others.
  - An `llm` session's engine has no mirror: a pull goes through the session's `llm` listener, which has no registry
    host, and fails unless the repo's `allow_llm` names one.
- **Measured (#111, macOS 27.2, Docker Engine 29.10.1 with the containerd image store):** the engine took the route as
  its mirror and pulled `busybox:1.37` and the Testcontainers reaper through it (the route logged the tag's HEAD, the
  manifests and blobs, asked with `?ns=docker.io`). With the route failing, the engine fell back to
  `registry-1.docker.io` through its proxy, which Squid refused: closed. A pull of an image on another registry
  (`ghcr.io/...`) never reached the route and was refused at the proxy. The blobs came from
  `production.cloudfront.docker.com`, which the route allows (#129). Again through the proxy VM (after #110, with
  vm-pf not loaded, so the guest's filter alone confined the session VM): the proxy VM's Go module proxy logged the
  tag's HEAD, the manifests and the blobs of `busybox:1.37`, all from the relay (the client its egress network's
  gateway, 172.29.254.1). From the session, a pull of `registry-1.docker.io/library/busybox:1.37` (a registry the
  mirror does not serve), a TCP connection to `registry-1.docker.io` without the proxy and a CONNECT to it through the
  session's proxy (403) all failed.
- **Reason:** the tunnel is the session's one way out, and the image route is the only registry path that cannot push
  (D-117, T4 of the design). The proxy VM (#110) holds the Linux VM route's proxy services, so the engine's pulls go
  where its other traffic goes: no guest gets a way out of its own, no host port is published for it, and host pf
  gains nothing (D-466). Keeping the mirror's address with the tunnel's other ports made the move change only the
  forward's host end.
- **Consequence:** the route's fills go out as the proxy VM's Go module proxy's: through Squid's goproxy listener and
  its parent, the host's egress forward (D-466), and into the proxy VM's cache, not the Docker stack's. The Linux
  image's sources change, so a golden needs an image built from them.
- **Rejected:** publishing the route on the host at the port base plus 120 and forwarding to that port (this entry's
  first version, before #110): the Linux VM route no longer uses the Docker stack's proxy, and a host port is reachable
  by every local process.
- **Amended (#473):** the engine also gets a `hosts.toml` for `ghcr.io`, whose images the route now serves (D-746).

### Nested containers reach the network only through the session's proxy, at slirp4netns's gateway (#111) {#D-472}

- **Decision (implementer):**
  - rootlesskit keeps slirp4netns's host loopback on, so nested containers reach the session's proxy at
    `10.0.2.2:3128`, which is the guest's `127.0.0.1:3128`. Every other connection slirp4netns makes for them is a
    socket of the agent's in the guest, which the guest's filter (D-392) drops on the uplink; the guest has no
    resolver, so slirp4netns's DNS answers nothing.
  - Before the tool starts, the session's container writes the docker CLI's `proxies` setting into
    `~/.docker/config.json` (keeping the rest of the file): `http://10.0.2.2:3128` with NO_PROXY the loopback and both
    of the engine's networks. The CLI gives it to the containers and builds it starts (run, compose, build). The
    session's own NO_PROXY gains the two networks too.
  - The engine's start checks, from a container on its default bridge made of the guest's own bash, timeout and
    getent (imported into the engine and removed again, so nothing is pulled), that a direct connection and a DNS
    lookup fail and that the proxy answers a CONNECT; a failure refuses the session as the self-check does.
- **Measured (#111):** from nested containers on the default bridge and on a compose project's network: no direct TCP
  to 1.1.1.1:443, no external DNS, compose service names resolving, and through the proxy `CONNECT github.com` 200 on
  `dev` and `example.com` 403. A `--network host` container shares the guest's network as the agent, where the same
  filter applies.
- **Reason:** the agent's engine cannot open listeners or forwards anywhere but as the agent, and slirp4netns's
  gateway is the one address in the engine's namespace that leads to the guest's loopback, where the tunnel ends.
- **Consequence:** HOME is the agent's, so the proxies setting is a default, not a control: a container without it
  has no way out at all. A stack whose services call each other by name lists them in its own NO_PROXY. `10.0.2.2` is
  the guest's whole loopback: nested containers also reach the guest's sshd and the tunnel's other ports (3129 to
  3132: the key forwarder, the MCP gateway, the registry proxy, the image route), which the session's container
  reaches already; none of them gives more than it gives the session.
- **Rejected:** a relay on the bridge (needs root, and the engine's bridge is in its own namespace); host loopback off
  (nested containers would have no proxy).

### `verify_docker` runs the verify command with its VM's rootless engine; a run that cannot start it is not run (#111) {#D-473}

- **Decision (design decision 8 and its D-130 amendment, on the engine-VM shape; implementer: the rest):**
  - On the Linux VM route a verify run of a repo with `verify_docker = true` gets the agent's rootless engine as a
    session does (D-470), its mirror the image route (its only image source; with `verify_allow` hosts its proxy
    reaches those too), and the VM grows by `docker_mem` (D-474).
  - An engine that does not start, or whose nested check fails, makes the run "not run", with the reason: emu failed,
    not the branch. Once the command runs, every non-zero exit flags the branch, as for any verify run.
  - The run key gains the engine's sources, the Linux image's asset digest (`Verification.Engine`), beside
    `verify_docker` itself: a result stored by another engine runs again once.
  - The result names the images the run's engine held when the command ended, as `NAME@DIGEST`
    (`VerifyResult.Images`, in the report line and in `--json`), read from the engine itself: the route's log cannot
    tell VMs apart (every tunnel reaches it through the proxy VM's relay). Branch code drives the engine, so the list
    is information, not a check.
- **Measured (#111):** a command that pulls through the route and runs a container passed, and the report named
  `busybox@sha256:…`; the same repo with the file the command tests removed was flagged.
- **Consequence:** container and macOS VM routes leave a `verify_docker` run unready, as before (D-360). Tags resolve
  at run time, so the same commit can verify differently another day; the image list shows what it ran with.
- **Amended (#473):** the run gets the repo's declared services too. One that is not ready makes it "not run" (D-747).

### `docker_mem` is added to the Linux VM's memory (#111) {#D-474}

- **Decision (design decision 5 on the engine-VM shape):** a Linux VM with Docker gets the session's memory (`mem`,
  default 6 GiB, D-403) plus `docker_mem` (default: as much again), rounded up to whole GiB, for a session and for a
  `verify_docker` run alike. The engines and the session's container share the VM; none has a limit of its own. The
  banner names the engine's share; `EMU_MEM_BYTES` stays the session's own `mem`, not the VM's.
- **Reason:** a test stack's memory is the stack's, not the tool's (the design's reason), and the VM is the only bound
  either has. The memory cap (`linux_vm_mem`, D-402) counts the whole VM, so a Docker session takes a slot only when
  both fit.
- **Consequence:** a Docker session at the defaults is a 12 GiB VM, held by the host until the session ends (D-381,
  D-402). Nested containers' own `--memory` and `--cpus` are not enforced: measured, the engine runs "in rootless-mode
  without cgroups" (no systemd user manager) and a nested `--memory 64m` saw `memory.max` `max`, as in the design's
  sidecar (T6). The VM's size bounds them all.

### A clone's workspace is given back to the agent before every Linux export (#111) {#D-475}

- **Decision (implementer):** before the export of a Docker session, after the agent's processes are killed, and
  before every recovery export of a Linux clone, the admin stops the agent's engine with everything it runs (its
  unit's cgroup), then gives the agent every file under its home's agent-owned top-level entries that is not the
  agent's (`chown -h agent:agent`). Top-level entries root owns (the siblings' copies) are left alone, as the export
  leaves them out.
- **Reason:** a nested container that writes as a non-root uid leaves files owned by one of the agent's subordinate
  ids, which the export's clean and tar, as the agent, could not read or remove (T9 of the design): the clone would be
  kept. A recovery boot does it too, since a session killed mid-tool left such files with no session end to fix them.
- **Measured (#111):** a compose service's 0700 directory owned by its uid 1234 (subordinate id 101233) came back
  through `emu import`, from a session's end and from a killed session's recovered clone.
- **Consequence:** the step costs one ssh call per export; it is not a boundary (the files were the agent's work).
- **Amended (#285):** on both VM routes, before the export the agent also gets read access to its own files back; the
  status probe does it, so it takes no extra ssh call.

### The sidecar's R1 to R6 are not needed in a Docker session's VM, and nothing replaces them: the VM is the boundary (#111) {#D-476}

- **Decision (implementer, on the owner's engine-VM shape and D-470's rootless engine):** a Docker session on the
  Linux VM route applies none of the sidecar's settings R1 to R6 (docs/design/docker-tests.md 5.1 and section 12) and
  none of their narrowing steps: no seccomp profile or `SystemCallFilter` on `emu-docker.service`, no AppArmor
  profile, no outer container around the engine. Item by item:
  - R1 (`seccomp=unconfined`) and R2 (`systempaths=unconfined`) relaxed an outer container so rootlesskit could clone
    into a user namespace and nested containers could mount `/proc`. There is no outer container: dockerd runs in the
    guest as the agent's uid, with no seccomp filter. Nested containers get the engine's default seccomp profile and
    masked paths unless the agent asks otherwise (`--privileged`), which then reaches only the engine's user
    namespace.
  - R3 (`SETUID`, `SETGID`) and R4 (no `no-new-privileges`) let the id-map helpers' privilege take effect in the
    sidecar. In the guest it is the helpers' own: `newuidmap` and `newgidmap` are set-user-ID root as Debian ships
    them, and map only the ranges `/etc/subuid` and `/etc/subgid` grant the agent (its line alone). What the sidecar's
    image had to guarantee (no other way to switch uid, step C3), `guest.sh check` checks: both helpers `4755
    root:root` with no file capabilities.
  - R5 (`/dev/net/tun`): slirp4netns opens its tap device inside the engine's own user and network namespace; nothing
    is granted.
  - R6 (an AppArmor profile allowing user namespaces) answered Ubuntu's `apparmor_restrict_unprivileged_userns` on the
    #58 spike's guest. Debian 13's kernel has no such restriction: the engine and its nested containers started with
    no AppArmor change (measured). `guest.sh check` fails an image whose `kernel.unprivileged_userns_clone` is not 1
    or whose `apparmor_restrict_unprivileged_userns` is not 0, where they exist.
- **Reason:** R1 to R6 were the cost of a daemon on the shared Docker Desktop kernel (design 2.5 and T2), which holds
  every session, emu's Squid, key forwarders and MCP gateways: a kernel bug reached through the relaxed sidecar would
  reach all of them, so the design kept each relaxation as narrow as measured and proposed a seccomp profile to narrow
  R1 further. A Docker session's kernel is its own VM's, which holds this session alone: since #110 the proxy, the key
  forwarders and the MCP gateways run in the proxy VM (D-460, D-463), so no provider key, MCP token or other session
  is in it, and what is (the session's workspace, HOME and logins) the agent holds already. A kernel escape from a
  nested container gets root in that VM, and what confines it then is outside the guest and holds whatever its kernel
  does: the VM itself; the host's pf, where no rule names a guest and guest-to-guest traffic is dropped (D-463,
  D-466); the tunnel, whose forwards end only on the session's sockets on the host, the proxy VM relay's (the image
  route's included) and its key forwarder's and MCP gateway's (D-463, D-471); and emu-vm's memory and deadline. A
  filter in the guest would make such an escape less likely, not change where it ends. Without a kernel bug the agent
  is not root in the guest (D-470), so the guest's own filter (D-392) still confines the engine and its containers.
- **Consequence:** the agent's code reaches unprivileged user namespaces with every capability inside them (T2), and
  every system call through a `--privileged` nested container, but only in its own VM, and never as the guest's root
  without a kernel bug. `guest.sh check` keeps what R3, R4 and R6 guarded true of every image: the helpers' modes, the
  subordinate ranges and the user namespace switches.
- **Rejected:** a seccomp filter on `emu-docker.service`, inherited by every nested container (the narrowing step of
  design 5.1): it must keep namespace creation, the core of T2, so it trims only its edges, it was never measured
  against compose, BuildKit and the Testcontainers reaper, and it is one more profile to keep in step with the engine;
  the engine in a container in the guest under R1 to R5 (the sidecar again, for a kernel that holds nothing else).

### The network sweep removes a key forwarder or MCP network whose session network is gone (#128) {#D-495}

- **Decision (implementer):**
  - **Sweep.** `emu reap` and `emu run`'s start sweep (`sweepSessionNetworks`) remove, besides an abandoned network
    (D-085), an orphaned one: a `<session>-keysnet` or `<session>-mcpnet` whose `<session>-net` is not in the listing
    (an unreadable listing line counts as present) and that holds no container but the proxy and the Go module
    proxy, whatever its deadline says. `emu reload`'s rejoin skips it as it skips an abandoned one.
  - **Test.** `TestMCPGatewayDockerSession` detaches its fake MCP server from the session's MCP network before the
    session ends, fails when that network outlives `emu run`, and its cleanup removes the session's networks after a
    killed run.
- **Reason:** the test attached its fake server to the session's `-mcpnet` and detached it only in its cleanup, after
  `emu run` had ended. `emu run`'s removal of the network was refused while the server was on it, and that error is
  not reported, so every run of the test left an empty `-mcpnet` holding a /28 of the MCP pool. The test's
  `EMU_STATE` is a temporary directory, so no `emu reap` ever runs as its instance (D-159), and the default
  instance's reap does not list a named instance's networks (D-187): nothing removed them. In the product, `emu run`
  and its watcher create both sidecar networks after `<session>-net` and remove them before it, so one without its
  session network belongs to a session that is over; before this, it held its /28 until its deadline plus a minute.
- **Consequence:** a sidecar network left by a failed removal goes at the next reap tick or `emu run` start, not at
  its deadline. One that still holds any other container (the session's gateway or forwarder, or a container the
  owner attached) is left to the deadline rule; `reapSidecars` removes a gateway or forwarder whose session is gone.
- **Rejected:**
  - Making the session teardown disconnect every container on its MCP network before removing it: only a test ever
    attaches one, and the teardown would then pull a network from under a container emu does not own.
  - A sweep of the tests' instance at the end of `TestMain`: it would hide a leak the test should report.

### Linux guest disks use the framework's cached mode with full synchronization (#135) {#D-500}

- **Decision:** `emu-vm` attaches a Linux bundle's `Disk.img` and `Seed.iso` with
  `VZDiskImageStorageDeviceAttachment(url:readOnly:cachingMode: .cached, synchronizationMode: .full)`. A macOS
  bundle's disk keeps `VZDiskImageStorageDeviceAttachment(url:readOnly:)`, the framework's default. The mode is
  chosen from the bundle's platform (D-380) in code; neither the start line nor the bundle records it.
- **Observed (#135, while testing #110):** with the host swapping heavily (load average 65-185, 3.5 of 4 GB swap in
  use), the proxy VM's Debian guest logged `EXT4-fs error … iget: checksum invalid`, remounted its root read-only,
  then oopsed (`pc : 0x0`), with zeroed module code, and panicked. A second run, eight busy loops in the guest while
  the host swapped, ended in `corrupted stack end detected inside scheduler`. #110's health check now reboots a
  proxy VM whose Squid stops answering, with `kernel.panic_on_oops=1`; session VMs have no such detection.
- **Reason:** Apple's `VZDiskImageCachingMode` documentation
  (https://developer.apple.com/documentation/virtualization/vzdiskimagecachingmode) defines `.automatic` (the
  framework chooses, the default when no mode is given), `.uncached` (the host's cache is bypassed) and `.cached`
  (the host caches the image's data). Other Virtualization.framework front ends moved Linux guests to `.cached`
  after zeroed pages under host memory pressure; these reports are not verified here, and `.cached` is the cheapest
  candidate to ship before the spike. `synchronizationMode: .full` keeps the guest's flushes as real flushes to
  the host's storage (`VZDiskImageSynchronizationMode`), so a guest fsync still means what ext4's journal expects;
  `.fsync` or `.none` would trade that for speed on a disk whose integrity is the problem.
- **Unknown:** whether `.cached` alone stops the corruption, and whether the guest's 4 KiB pages matter: reports
  show 16 KiB-page guests avoiding the crash, but a 16K kernel breaks some software built for 4K pages.
- **Consequence:** a capped A/B spike (#135) will reproduce the corruption under host memory pressure and count
  crashes for 4K + default, 4K + `.cached` and 16K + `.cached`; a 16K kernel is taken only if `.cached` alone does
  not stop it. macOS guests stay on the default until a measurement says otherwise.
- **Rejected:** `.cached` for macOS guests too (no failure observed there, and it would change a measured
  configuration unmeasured); recording the mode in the start line or the bundle (it follows from the platform).

### The Linux VMs' pinned images come from their registries through emu's own client, not the host's Docker (#112) {#D-510}

- **Decision (owner, on #112: emu's Go registry client pulls pinned images by digest into a verified blob cache, then
  streams them as an OCI tar into the guest's `docker load`; implementer: how):**
  - **Which images.** The session image and each helper image (key forwarder, MCP gateway, Go module proxy) whose
    `image.pin` line names this binary's asset digest for it (D-162, D-163; `EMU_REGISTRY` moves the repository as it
    does for `emu build`), and Squid at `compose.yaml`'s digest. An image no pin names for this binary (its sources
    changed since the release) and every image extension still come from the host's Docker, as before.
  - **The client** (`internal/registry`) fetches over https only, answering a registry's bearer challenge anonymously
    (the code that fetched the Linux image, D-390, moved there). For an index it takes the one `linux/arm64` manifest
    (variant `v8` or none); the manifest must be schema 2 with a config and 1 to 512 layers of the OCI or Docker tar
    layer types (uncompressed, gzip, zstd; foreign layers refused), and the config must say `linux`/`arm64` and list
    one `diff_id` per layer. A pulled published image must carry the `emu.assets` label its pin names, the check
    `emu build` makes.
  - **The cache** is `<EMU_HOST_STATE>/images/blobs/sha256/<hex>`, shared by every instance. Every manifest, config and
    layer is written through a temporary file and renamed only once its size and sha256 are the ones that named it,
    within bounds (manifest 4 MiB, config 8 MiB, layer 16 GiB). A blob already there is not fetched again, so a proxy VM
    boot that pulls its images sends no request once it has them; a cached manifest, config or other blob of at most
    8 MiB is hashed again first and fetched again when it no longer matches. A pull and a load set each blob's time to
    now.
  - **The load.** The archive is what `docker save` writes: `oci-layout`, `index.json` (each image's manifest
    annotated with its full name and tag, for the containerd image store), Docker's `manifest.json` (config, tag,
    layers, for Docker's own store) and each blob once. It is written from the cache into the admin's ssh to `sudo
    docker load -q`; every blob is hashed again as it is read, and one that changed is removed from the cache and fails
    the load. The guest's tags are given in the archive, so no temporary host tag or retag is needed.
  - **Records.** A pulled image's `host_id` (the golden's `.images`, the proxy bundle's `.json`) is its config digest,
    the ID Docker's own store gives it, and `pulled` names it by digest; the golden's name and the proxy bundle's
    rebuild follow from them as from a host image ID. A pulled service image's layers digest is computed from its
    config's `diff_ids`, which is what the guest's `docker image inspect` lists after the load.
  - **Pruning.** After a golden is published and after a proxy VM's images are loaded, the cache loses each blob that
    no image this binary pins uses (read from the cache alone) and that nothing pulled or loaded for 7 days, and any
    temporary file as old; each blob's time is read again just before it is removed, so one another process used since
    the listing stays. A prune that fails only says so. An archive removes a blob that no longer matches only while it
    is still the file it read.
- **Reason:** a fresh install must make a Linux golden and boot the proxy VM with no Docker Desktop (#112). The host's
  Docker held these images only as a copy of what the registry serves by digest; the client checks the same digests
  Docker's pull did, and the guest's `docker load` checks each layer against its `diff_id` again.
- **Measured (2026-12-15, the development host, macOS 27.3, the instance `w112`, `DOCKER_HOST` pointing at no
  socket):** `emu vm golden linux --file` with the pinned session image took 148 s end to end, the pull into an empty
  cache included (1.7 GB of blobs); its load boot loaded the image in 38 s, and the golden's disk took 7892 MiB, 6558
  MiB of it the image. Squid and the two pinned helper images (79 MB of compressed blobs) pulled into an empty cache
  in 8 s; their archive loaded into Docker Desktop 29.10.2's containerd store, and each loaded image's layer list gave
  the digest computed from its config.
- **Consequence:** the Linux VM route needs the host's Docker only to build an image no pin names and for image
  extensions, until `emu build` builds in a Linux VM (#112's next part). The cache holds about one copy of the
  pinned images (1.7 GB for the session image) beside the goldens, which hold their own.
- **Rejected:** a pull in the guest (the golden's load boot and the proxy VM have no egress but Squid's, D-410,
  D-461); a third-party registry library (emu has one dependency, and the pull needs only manifests and blobs by
  digest); only `index.json` or only `manifest.json` in the archive (each image store reads one of them).
- **Amended (#112, D-512):** an image no pin names and every image extension come from the same cache, under the tag
  `emu build` gave it in a build VM; the host's Docker is no longer read on macOS, and pruning keeps every tagged image.

### The macOS VM route leaves through the proxy VM too: its tunnels, key forwarder and MCP gateway (#112) {#D-511}

- **Decision (owner, on #112: the macOS VM route moves onto the proxy VM, its tunnels to relay sockets as D-463, the
  key forwarder and MCP gateway as proxy-VM sidecars, the macOS slots' listeners with them; implementer: how):**
  - A macOS VM session's and verify run's tunnel forwards each guest port to the proxy VM relay's socket for its
    listener (`tunnelMode`): the slot's listener for its profile and class (slots 0 and 1, D-188), the slot's verify
    listener, the Go module proxy. The relay (`proxy.VMRelayPorts`) forwards every VM slot's listeners, the macOS
    slots' included, and still not the `keys` or `mcp` listener.
  - The key forwarder and the MCP gateway of a macOS session are the proxy VM's sidecars (D-463): the same containers,
    stdin and sockets as a Linux session's. The host processes (D-023, the gateway of docs/design/mcp-gateway.md 5.2)
    are gone, with `emu-keyproxy --version` (D-085) and the binaries in `just bins`, the release tarball and `emu
    install`. `emu install` names an `emu-keyproxy` or `emu-mcpgw` an earlier emu left in `~/.local/bin` and leaves
    it; `just uninstall` removes them.
  - `emu vm golden provision`'s package tunnel (npm, pip) ends on the relay's sockets for slot 0's or 1's dev listener
    and the Go module proxy, with the proxy VM ready.
  - The proxy VM is the macOS driver's too (`Driver.proxyVM` boots it as the Linux platform): a macOS session starts
    its supervisor and holds its use lock, and its watch restarts the sidecars after a reboot of the proxy VM (D-464).
    Its slot is taken outside `linux_vm_mem`, which only Linux VMs reserve it under (D-464).
  - A VM route uses the proxy VM, and so needs a Linux golden, once `linux_route = "vm"` or `vm_dir` holds a macOS
    golden (`usesProxyVM`). `emu vm doctor` then checks the Linux golden and the proxy VM, and `emu doctor` has a "VM
    routes' proxy VM" line. A macOS session's check, before the proxy VM starts, refuses at once when vm_dir holds no
    Linux golden (naming `emu vm golden linux`) or vm-pf's setup is not this emu's (naming `emu vm install`), as the
    Linux VM route's does, rather than after the supervisor's retries; so does golden provisioning's package tunnel.
  - `emu denied` and `emu allowed` read the proxy VM's Squid log (over the admin's ssh, in the proxy container, rotated
    after the read as the Docker stack's is) beside the Docker stack's when each can be read, and merge the entries in
    time order. A proxy VM entry's session is named from its listener's slot, its client being the egress network's
    gateway (D-462). A log that cannot be read is left out with a note; none readable is the error it was. grep's
    no-match is an empty log, but a missing proxy container or a failing daemon, which exit 1 too, is a log not read.
    The supervisor's health probe (a CONNECT to `emu-health.invalid:443` on the relay's first listener every 10 s) is
    left out.
- **Reason:** the forwarders hold provider keys and MCP tokens: on the host they were outside the VM boundary the Linux
  route's moved behind (D-460), and every macOS session needed the Docker stack and Docker Desktop for Squid. With
  both VM routes on the proxy VM, only the container route uses the Docker stack.
- **Consequence:**
  - The macOS VM route needs a Linux golden and boots a 2 GB proxy VM beside its macOS VMs; the proxy VM's first boot
    loads its service images (D-461, D-510).
  - `TestVMMCPGatewaySession` and its Linux twin run the gateway in the proxy VM as the integration build of
    `emu-mcpgw`, loaded into its Docker and named by `EMU_TEST_MCPGW_IMAGE`, which only an emu built with the
    `integration` or `vm` tag reads. The fake MCP server runs in the proxy VM on its loopback, which that gateway dials
    directly: through Squid, the one parent, the host's egress forward, refuses private addresses (D-466).
  - The Docker stack's restart check still counts running VM sessions (D-085), which no longer use it; the container
    route's own cutover removes that check with the stack.
- **Rejected:** the host forwarders leaving through the proxy VM's `keys` and `mcp` listeners over relay sockets (the
  keys stay outside the VM boundary, and the relay would carry the listeners only the proxy VM's own sidecars should
  reach); a second proxy VM for the macOS route (a second Squid with the same rules, cache and boot cost).
- **Amended (#435):** the proxy VM has two Squids, and `emu denied` and `emu allowed` read both logs (D-757).

### On macOS the Linux route runs in Linux VMs only, and emu needs no Docker there; a Linux host keeps containers (#112) {#D-512}

- **Decision (owner, on #112: a clean break, no flag and no migration; the macOS VM route and the Linux route both on
  the proxy VM, the host compose stack removed on macOS; images pulled by emu's own client and built in a build VM;
  implementer: how):**
  - The host decides the Linux route. A macOS host's registry has the macOS VM driver and the Linux VM driver and no
    container driver; a Linux host's has the container driver, and the macOS VM driver only to refuse. `linux_route`
    is gone: a policy that sets it is refused, naming the line to delete. `--force-linux` and `route = "container"`
    lead to the host's Linux route.
  - `emu up` starts the instance's proxy VM on macOS, `emu down` and `emu reload` stop it (each warns with the count of
    emu's live VMs); on a Linux host they drive the Docker stack as before. `emu denied` and `emu allowed` read the
    host's one proxy log.
  - `emu doctor` on macOS asks for no Docker. Its required checks are emu-vm, vm-pf and its sudoers rule, and the Linux
    golden; it reports the proxy VM's state. When the host's Docker answers and holds this instance's volumes of the
    container route, it names them with `docker volume rm` and says to bring their work back with the earlier emu
    first.
  - `emu schedule rm` finds a schedule's running session by its repo's workspace lock, on any route, and stops it with
    SIGTERM to the emu command that holds it.
  - The docker driver's restart check counts only container sessions.
  - `emu build` on macOS keeps every image in the host's image cache (`<host state>/images`, shared by instances), with
    a record per local tag. An image `image.pin` pins for this binary's sources is pulled into it and tagged. Any
    other (`--local`, a checkout's changed sources, an image extension) is built in a build VM: one throwaway Linux VM
    per `emu build`, cloned from the build bundle (`linux-build-<digest>.bundle`, the Linux golden's disk after its
    first boot and before its images, which `emu vm golden linux` keeps), in a Linux slot under `linux_vm_mem`, booted
    and checked as a session is. Its root Docker builds with the host network namespace; `docker save` brings the
    image back, which emu checks (an extension as before) and then tags. The goldens and the proxy VM load from the
    cache.
  - Every image a Dockerfile's `FROM`, `COPY --from` or `RUN --mount from=` names is pulled on the host into the cache
    by emu's registry client, by its digest, and loaded into the build VM under a local tag: through a build argument
    when the reference is one ARG, else a named build context. The guest pulls no image. A reference with no digest is
    refused, naming the `IMAGE@sha256:` form. Reason: the guest's dockerd (BuildKit with the containerd image store)
    fetched registry tokens directly, ignoring both daemon.json's proxies and a systemd proxy environment, and every
    image is now checked by its digest in one place.
  - The build VM's egress is the tunnel to the proxy VM's dev listener of its slot: the dev profile's lists, plus on
    its slot the Debian archive (`deb.debian.org`, `security.debian.org`, for `apt-get`; owner, on #112), and no
    registry. No session's slot gets the Debian archive from emu. Squid passes no plain HTTP, so `image/Dockerfile`
    switches the image's apt sources to https first; an extension inherits them. RUN steps get the proxy as Docker's
    proxy build arguments and a dev session's registry-proxy settings as build arguments a Dockerfile may declare
    without a default (`image/Dockerfile` does for npm and uv).
  - With no session image for this binary's sources (a development checkout), `emu vm golden linux` makes the build
    bundle only and names `emu build base && emu vm golden linux`. A build VM then needs no golden (its plan checks
    the build bundle, vm-pf and emu-vm), and the proxy VM clones the newest build bundle when vm_dir holds no Linux
    golden: it needs only the Debian disk and its service images (amends D-461).
  - The helper images build first, offline (owner, on #112). The proxy VM runs them, so a checkout whose helpers no
    pin names and emu build has not made has no proxy VM to build anything through. Their Dockerfiles need only the
    pinned Go image and the standard library (`go mod init`, no modules, `FROM scratch`). The host pulls that Go
    image as it pulls every FROM image, and the build VM boots with no tunnel, its egress closed by vm-pf
    as a session's before its tunnel. It loads the Go image and builds each helper with `--network none`. Once they
    are checked and tagged, a running proxy VM is stopped so it boots with them. Only then does the build VM get its
    tunnel for the base and the extensions. Any `emu build` makes a helper whose tag the cache lacks. It refuses only
    when the Go image cannot be pulled. Rejected: the previous release's helpers in front of the checkout's sessions
    (a key forwarder and MCP gateway of other sources); a second, Squid-only proxy VM mode; a host Docker for
    development.
- **Reason:** a session on the container route shared Docker Desktop's kernel with every other session, the proxy and
  the host's other containers (D-012). With the Linux route in Linux VMs, the proxy in the proxy VM (D-460, D-511)
  and the images pulled by emu's own client (D-510), nothing of a session's needs Docker Desktop on macOS. One route
  per host keeps one implementation to test there, which a switch would double.
- **Consequence:**
  - An existing container route workspace is not migrated and not imported by this emu: the owner imports its work
    with the earlier emu before upgrading (README), and `emu doctor` names what is left.
  - A macOS host needs a Linux golden for any non-Apple repo, and every session's egress goes through the proxy VM.
  - The macOS VM route's tests and the Linux route's run on the same host setup (vm-pf, emu-vm, the goldens).
  - The container route's integration tests need a Linux host (#270). The linux workflow's `integration` job builds the
    image and runs them on a GitHub-hosted runner. On macOS `just integration` still runs the docker package's tests
    that call the driver directly, and lists the others as not run; selecting only such tests fails.
    - **Rejected:** building those tests on Linux only (a Mac would not say what it left out, nor vet them); a switch
      that gives macOS its container route back for the tests (it would test a route no macOS user has).
  - **Amended (#367):** the `integration` job is skipped when every changed file is documentation: `docs/**/*.md` and
    the root prose files that `ci/changes/integration.sh` names. The job builds and runs none of them. Every other path
    runs it, as does a change that cannot be listed. A push to `main` also runs it unless the previous push's run
    passed, because a push cancels the run before it.
    - **Rejected:** `paths-ignore` on the workflow (the required checks would stay pending); a third-party
      changed-files action.
- **Rejected:** a flag to keep the container route for one release (the owner chose a clean break); migrating Docker
  volume workspaces into Linux VM stores (their HOME and clone layouts differ, and the owner chose an import with the
  earlier emu instead); refusing each run on a host with leftover volumes (the doctor's report is enough).
- **Amended (#192, owner):** the refusal of a `linux_route` line is removed: a policy that sets it now fails as any
  unknown key does (`unknown key(s) linux_route`). No release ever had the key. It existed only on `main` between 0.4.0
  and 0.5.0 (D-400), so the tailored message and its upgrade step in `docs/install.md` helped no one who upgrades from a
  release.
- **Amended (#442):** the build VM's slot also gets GitHub's download hosts (D-713).

### Tasks have no ordering: a task that needs another's work starts after the owner lands it (#209) {#D-520}

- **Decision (owner):** emu builds no ordering between tasks. A task that needs another task's work (its successor)
  is started, by the owner or the orchestrator, once the owner has landed the predecessor's branch: `emu task start`
  seeds it from a host branch (`--base BRANCH`, default the checked-out one) that now holds the landed work. There is
  no `--after NAME`, and no task is seeded from another task's imported branch.
  - Waiting on several tasks needs no new command: it is `emu task ls --wait DUR --names NAMES` (`task_list` with
    `wait_seconds` on the control surface), called once per finished task (D-260). Exit 0: act on `finished` and call
    again; 3: the wait ran out, call again; 4: none of the named tasks is queued or running, nothing is left to wait
    for.
- **Reason:** a task's branch is session-authored. Landing is the owner's confirmed step (design sections 5.6 and
  10.3), and the import report, verify and review exist for that step. A branch that seeds another session before a
  human has reviewed and landed it would carry unreviewed session work into a second session, past the one gate
  between them, and the successor would build on work the owner may still reject.
- **Consequence:**
  - A chain of tasks runs one landing at a time: predecessor ends, the owner reviews and lands it, the successor
    starts from the host branch. The successor sees only what the host branch holds.
  - emu still orchestrates nothing (design section 10.4); the orchestrator decides when to start the successor.
- **Rejected:** `emu task start --after NAME`, a task queued until its predecessor is landed and then seeded from the
  host branch (emu would schedule work across tasks, and the start would run unattended long after the caller asked,
  on whatever the host branch then holds); seeding a successor from the predecessor's imported branch before it is
  landed (a session-authored branch must not seed another session before a human has reviewed and landed it); a
  separate `emu task wait NAME... [--timeout D]` (D-260 already answers it with `emu task ls --wait --names`).

### A task's result says when the guest kernel killed a process for memory, read from the Linux console at teardown (#211) {#D-521}

- **Decision:** a Linux VM session's teardown reads the last 1 MiB of its clone's `console.log` and `console.log.1`
  (D-382) before the clone is deleted, and looks for the kernel's `Out of memory: Killed process N (name)` lines (also
  behind `Memory cgroup`). It records one short fact on the session notes, and the task's status keeps it as
  `guest_oom` (`the guest kernel killed 2 processes for memory (node x2, oxlint)`). `emu task result` prints it as
  `guest memory: ...` and its `--json` has `guest_oom` (`null` when none). It is a note beside the end: it changes
  neither `end_reason` nor the exit status nor any action.
- **Reason:** the guest's grub command line has `console=hvc0` (`vm/host/guest/linux/files/etc/default/grub.d/90-emu.cfg`)
  and emu-vm writes hvc0 to the console file, so kernel messages, the OOM kill among them, reach it. A tool killed that
  way often exits non-zero with only "Killed" in its output, which a caller reads as a tool failure and not as a memory
  limit of the VM. The console is deleted with the clone, so it must be read at teardown. Process names are the guest's
  text: only the kernel's comm characters are taken, and the line is sanitized when shown.
- **Consequence:** only the Linux VM route has it; a macOS guest has no console file, and a container session's memory
  kill is already `end_reason` `oom` (the cap). A kill older than the last 1 MiB of the console is not seen. An old task
  record without the field loads as before.
- **Rejected:** ending the session as `oom` when the console shows a kill (the tool may have survived a killed child,
  and the exit status is the tool's); keeping the console after the session (it holds guest text and its size is
  bounded by D-382 for the session's life only); asking the guest over ssh at the end (a guest that was OOM-killed may
  not answer, and the console needs no cooperation).

### A task's start names issues of the repo's tracker, and each session stages them as untrusted input (D-139 amended) {#D-522}

- **Decision (owner, choice B of three offered):** `emu task start --issue N` (repeatable) and the control surface's
  `task_start` argument `issues` (numbers separated by commas or spaces, as a string) name issues of the repo's policy
  `issues_repo`. Every session of the task stages them as `$EMU_CONTEXT/issue-N.md` and `issue-N.json`, as
  `emu run --issue N` does, with the same untrusted-input header and markers. The host agent never handles the text
  (**amended by D-558:** `issue_read` shows the lead an issue an owner, member or collaborator wrote all of).
  - Only issue numbers: no `--pr`, no `--issues` list, no repo argument. The tracker is always the policy's
    `issues_repo`; none set refuses the start with the `try:` line `emu run --issue` gives, naming the policy key.
    At most 20 numbers (`ghctx.MaxTaskIssues`), each once, each a positive integer.
  - The public-tracker rule of D-100 (`checkTracker`) is reused and not changed (**amended by D-524:** issues by an
    owner, member or collaborator alone pass without the key). On `--net llm` (the `task_net`
    default) nothing is checked; on dev a public tracker, or one whose visibility `gh` cannot state, is refused
    unless the repo's policy sets `allow_public_tracker`. A task has no terminal, so it is always `unattended`.
  - The task's record keeps the numbers (`issues`), never the text. A session reads them from the record: the first
    session, a queued one that starts when a slot frees, and the resumed session of every `task send`, which has a
    fresh `$EMU_CONTEXT`. The runner's command line carries none, so a start's argument cannot reach it another way.
  - The control surface's `call task_start` line, the task's `start` line and `emu log` show `--issue N` for each
    number and never the text. The tool description says the staged files are untrusted data.
- **Reason:** a host agent with no shell and no `gh` could brief a worker only from issue titles; the text is what
  the work is about. Staging it through emu keeps the host agent out of the tracker text and keeps the
  gate where an unattended run already has one. The caller names numbers and cannot name a place or a wider read.
  - **Fetch timing:** the text is fetched when each session starts (`runSession`, as for `emu run`), not at
    `task start`. A queued or resumed session then reads the issue as it is then, which a copy taken at the start
    would not, and nothing session-bound is stored. What is decided without the text is decided early: `task start`
    and `task send` call `CheckTaskIssues` (count, duplicates, `issues_repo`, the tracker rule with one visibility
    lookup of the host's `gh`) before a task or a runner exists, so `task_start` itself returns the refusal, not a
    task that later reads `ended`. The session applies the same rule again when it starts, since the policy or the
    tracker's visibility can change in between.
- **Consequence:**
  - An issue `gh` cannot fetch (a wrong number, no network, a changed `issues_repo`) is seen when the session
    starts: the task ends as one whose session did not start (`StartFailed`), with the `gh` error in its detail, and
    `emu task start NAME` again starts it, with that start's issues replacing the record's.
  - A `task send` to a task with issues re-checks the tracker rule before it resumes, so a repo that has since set
    `task_net = "dev"` against a public tracker, or dropped `issues_repo`, refuses the send with nothing started.
  - Text in `$EMU_CONTEXT` is session-visible untrusted input in a session that may have the dev network: the
    owner's `task_net` and `allow_public_tracker` stay the only widening, as before.
  - A task whose HOME an earlier session left tainted gets the warning of `noteHomeUse`, as a run with `--issue`.
- **Rejected:**
  - Fetching at `task start` and storing the text in the record or a state directory: stale for a queued or resumed
    session, and holds tracker text beside the record.
  - A caller-chosen repo, `--pr` or `--issues`: a wider read, and a repo argument would let the caller pick a tracker.
  - Checking nothing early: the refusal would show only as an `ended` task.

### The agent that delegates is started with `emu lead`, replacing `emu host run`; it is the lead agent and its sessions are workers (D-147 amended) {#D-523}

- **Decision (owner):** `emu lead claude|codex|omp [repo] [-- ARG ...]` starts the agent that plans work and hands it to
  sandboxed sessions through the task control surface. It replaces `emu host run`, which is removed with no alias.
  - It first reads the checks of `emu doctor --task`. A repo whose tasks cannot start is refused with the policy line
    that fixes it; a missing advisory check (no `verify`, no registry for a language the repo uses, a stale proxy) is
    printed as a note and the tool starts.
  - With no profile it writes the default one (no `--web`, no `--domain`, no MCP servers but emu's) and says so,
    printing the profile's notes (a codex or omp login). `emu host setup` remains only to set options, which a launch
    keeps. `emu host serve` and `emu host check` are unchanged.
  - Vocabulary: **lead agent** (formerly "host agent") for the agent `emu lead` starts, **worker** for a task's sandboxed
    session, "orchestration" as the category word in prose. `host` keeps meaning the owner's machine (`emu host ...`,
    "the host's gh").
  - A session's `emu-guide.md` says the `task_*` tools belong to a lead agent started with `emu lead`, and tells a
    session asked to use them to say so and stop, not to stand in for them with its own subagents, worktrees or branches.
- **Reason:** an owner pasted a lead's prompt into an `emu run` session (no task tools, a shell), and the agent
  improvised per-issue branches that skipped the caps, the import checks and the landing step. The two modes give the
  agent opposite powers, so the verb should name the role, and a person should reach the right one in one command.
  - The names follow products that already teach the words: Claude Code's agent teams call the coordinating session the
    *lead*, and its delegated agents *subagents* or *teammates*. emu does not use those two: a subagent shares its
    parent's session and a teammate messages its peers, while a worker here is a separate sandbox with its own caps.
  - A verb for the delegating role, not for the placement, because the safe default (`emu run`, the sandbox) must stay
    the short one and the weaker boundary (the lead runs on the host under srt) must be a deliberate choice.
- **Consequence:** this is **Breaking** (`CHANGELOG.md`, `docs/reference/upgrading.md`): scripts and notes that run
  `emu host run` change to `emu lead`. Profiles already written stay valid. File names that carry the old term
  (`internal/hostprofile/host-agent-guide.md`, `docs/reference/host-agents.md`) keep them so links and the
  `emu host check` comparison do not move; their text says lead agent.
- **Rejected:**
  - Swapping `emu run` to the lead and moving the sandbox to a new verb: it points every new user at the weaker
    boundary, needs `srt`, a profile and a login first, breaks stored schedules (they store `emu run` arguments), and
    `emu vm` already names a route.
  - `delegate` or `dispatch`: they read as handing work to the named tool, the reverse of what the tool does.
  - A stub `emu-tasks` server in every `emu run` session that answers `task_*` with the fix: it helps only an agent that
    calls the tools, which the failure did not, and needs a new always-on injection path across both drivers and four
    tools (the MCP gateway wires only policy-enabled remote servers).
  - A control surface inside sessions that spawns narrower tasks: session text would write child prompts, undoing
    the untrusted-reader split of D-146 and D-147.

### A public tracker's issues reach a session that cannot ask when an owner, member or collaborator wrote all of them (D-100 and D-522 amended) {#D-524}

- **Decision (owner, one of three offered):** outside `--net llm`, a request that names issues alone (`emu run --issue N`,
  and a task's `issues`) is no longer refused outright for a `--yolo` or unattended session on a public `issues_repo`
  that has no `allow_public_tracker`. emu fetches the issues, and stages them only when the issue and each comment is by
  an `OWNER`, `MEMBER` or `COLLABORATOR` (GitHub's `author_association`). Anything else refuses, with the parts named.
  - `--pr` and `--issues` keep the outright refusal: a pull request adds branch names from forks, and the list carries
    no association.
  - A part counts as a stranger's when its association is `CONTRIBUTOR`, `NONE`, `FIRST_TIMER`, empty or not one of
    GitHub's values, and so does an issue with sub-issues, whose titles are other issues' text that emu does not
    attribute (**amended by D-577:** each sub-issue is attributed).
  - The refusal names parts by number and association (`comment 2 of issue #12 is by an author associated as NONE`),
    at most five and a count of the rest. It never quotes a login, title or body, so a stranger's text does not reach
    the lead agent through the refusal.
  - The check reads the same fetch the session stages from (`ghctx.Fetch` reports `strangers` beside the files), so
    nothing can change between the check and the staging. A task start (`CheckTaskIssues`) reads the issues once more
    (`ghctx.Strangers`) so that `task_start` itself refuses; each session checks again when it starts.
  - `allow_public_tracker = true` still lets everything through, a schedule's `add` still refuses without it, and an
    attended run without `--yolo` still only warns.
- **Reason:** a repo whose tracker is public and whose issues the owner alone writes could not use `task_start`'s
  `issues` on `task_net = "dev"` without a repo-wide key that also admits a stranger's issue or comment later; the
  workers need `dev` to install dependencies. The rule exists to keep strangers' text from a yolo session with network,
  and the author association says who wrote it.
- **Consequence:**
  - A start on a public tracker reads the named issues (one `gh issue view` and one `gh api` per issue) before it
    creates a task; an issue `gh` cannot fetch refuses that start, where under D-522 it ended the task later.
  - A comment a stranger adds after the start refuses the session that reads it, so the task ends as one whose session
    did not start, not as a refused `task_start`.
  - An organization member of a large organization counts as trusted, since `MEMBER` says so; the owner who wants
    narrower trust keeps `task_net = "llm"` or the issues in a private tracker.
- **Rejected:**
  - Waiving on the issue's author alone: a comment is as much text as the body.
  - Matching logins against an allowlist in policy: a second list to keep, for a fact GitHub already states.
  - Letting `--pr` through on its author: the branch name and the commits behind it come from a fork.

### The lead agent reads the owner's `task_tools` in `task_start`'s description (D-154 and D-523 amended) {#D-525}

- **Decision (owner, one of three offered):** `tools/list` ends `task_start`'s description with the repo's `task_tools`
  (`claude: opus, sonnet; codex`), or says the owner set none, so every `tool` and `model` pick is refused. The server
  reads the policy each time `tools/list` is asked. The guide tells the lead agent to pick from that list or leave both
  out, and that it cannot read the policy file.
- **Reason:** the list is the owner's and decides what a start accepts, but the lead agent could only find it by being
  refused. A prompt that said "pick the best tool and model from the allowed list" could not be followed.
  - The names in it passed `resolveTaskTools` (tool names and `tool.ParseModel` identifiers), so the text carries nothing
    an agent could take as an instruction.
- **Consequence:** `tools()` stays static and the eight tools stay the whole surface (**amended by D-557:** a ninth,
  `task_info`, returns the list from the policy at each call); `toolDefs` is a method of the
  server. A policy that cannot be read leaves the description without the list; the call that needs the policy reports
  the error. The list the agent saw can be out of date after the owner edits the policy until its next `tools/list`;
  `CheckTaskPick` still decides.
- **Rejected:**
  - A read-only `task_tools` tool: the same information through a ninth tool, which changes the surface the tests pin
    and the guide.
  - Reword the guide only: a prompt that asks for the best pick stays unanswerable except by trying picks.

### A task's status, result and list entry name its tool and model; the guides say what to do with findings {#D-526}

- **Decision (owner, from a list of fixes after a six-task batch):** `emu task status --json`, `emu task result --json`
  and `emu task ls --json` (and so `task_status`, `task_result` and `task_list`) carry `tool` and `model`, read from the
  task record (`workspace.Task.Tool`, `.Model`). `tool` is `null` before the first session starts, `model` when the
  tool's default runs. The lead's guide says to call `task_list` before starting anything, to name a finding a handoff
  note mentions that has no draft, and that ready branches may be offered as one `emu land` series. A session's guide
  says to write an outbox draft for anything it found and did not do.
- **Reason:** a lead that picked up a task an earlier lead started reported all six as run on Sonnet; one ran on Opus.
  The record held both facts and no document carried them. One of the six agents named a separate bug only in its
  handoff note, which files nothing, and a second lead started a task for an issue an earlier lead's task already held.
- **Consequence:** two fields on three documents, null-able, no change to the text forms. The text forms keep their
  lines; a caller that wants the tool reads `--json`.
- **Rejected:**
  - An import check or policy key that flags or blocks AI-attribution trailers in task commits, which the batch also
    showed: the owner's position is that emu does not enforce that rule; it respects the host's own (#214).

### A claude session carries the host's commit-attribution keys and no other setting (#214) {#D-527}

- **Decision (owner):** emu respects the host's attribution rule rather than enforcing one. For a claude session, emu
  reads `attribution` and `includeCoAuthoredBy` from the host's user settings (`$CLAUDE_CONFIG_DIR` or `~/.claude`)
  and from the repo's `.claude/settings.json` and `.claude/settings.local.json` in the host working tree. It lays them
  over each other as Claude Code does and passes only those keys as `--settings '<json>'` (`tool.ClaudeAttribution`,
  `driver.ToolArgs`). A host that sets neither key adds nothing. codex 0.173.0 has no local key: its trailer follows
  the ChatGPT account's server-side setting (`codex-rs/ext/git-attribution`), which a session on the same login already
  shares. omp 19.4.1 and gemini 0.72.0 add no trailer. docs/reference/owner-config.md says so for each tool.
- **Reason:** six commits from a statebloom task batch carried `Co-Authored-By: Claude ...` although the owner's user
  settings, the repo's settings and the repo's commit-msg hook all said not to. None of the three reached the session:
  HOME starts empty, the repo gitignores `.claude/`, and its hooks are untracked.
- **Why settings files are otherwise not carried:** the owner's `~/.claude/settings.json` holds `hooks`, `statusLine`,
  `enabledPlugins`, `permissions` and host paths. In a session these would run host commands or widen permissions,
  and the paths would point nowhere. Owner config that should reach a session is listed in `home_seed`, one file at a
  time and deny-listed.
- **Mechanism (owner, from three options):** the `--settings` flag rather than writing `~/.claude/settings.json` in the
  session's HOME. Nothing lands in HOME, so it cannot collide with `home_seed` or a settings file the session wrote,
  nothing is left behind, and no route needs a pre-tool step. Trade-off: the value ranks above the clone's own project
  settings. It differs from the host only when the clone's tracked `.claude/settings.json` disagrees with the host
  working tree's.
- **Rejected:**
  - Replacing the session's `~/.claude/settings.json` with the keys at each start: a new pre-tool step on every route,
    it wipes what the session saved there, and a `home_seed` entry for the path would refuse the start.
  - Merging the keys into that file with jq: the same step, plus a JSON merge in shell and handling for a file that is
    already broken.
  - Seeding the whole settings file, and an emu-side rule, import check or policy key against trailers (D-526).

### A release publishes and pins its images before it is tagged, and a tag whose pins miss its sources fails (#213; D-162 and D-390 amended) {#D-528}

- **Decision (owner, from three options):** a release's images are published, and their lines committed to
  `image.pin` and `linux-image.pin`, before the release is tagged.
  - `release-image.yml` also runs by hand on `main` and pushes only `:assets-<digest>`. A manual run off `main` fails.
    `release-linux-image.yml` already had that mode (`build_only` unchecked).
  - The owner commits the printed lines on `main` and tags that commit. The tag's runs find every image pinned and
    only add the version tag.
  - `release-binaries.yml` runs `go run ./ci/image-assets -check-pins` on a tag before building. It makes the lookups
    `emu build` and `emu vm golden linux` make, and fails naming each image the tag's pin files do not pin for its
    sources. CONTRIBUTING.md lists the steps, and docs/install.md says what a release and a build from `main` each
    get.
- **Reason:** a tag could not hold its own new pins (D-162), so a tarball embedded the previous release's. For
  `v0.5.0` none of the five pins in its tarball matched its sources: its `image.pin` named the v0.4.0-era digests, and
  `644af9a4` pinned the real ones four hours after the tag. The session and helper images have a fallback: a local
  build in a build VM. The Linux guest image has none. `emu vm golden linux` refuses, `just linux-image` needs a
  checkout, and on macOS the Linux route runs only in Linux VMs (D-512). So a v0.5.0 tarball user could not run a
  Linux session.
- **Consequence:** a release takes two steps: the manual runs and the pin commit, then the tag, with a wait for the
  image builds in between. The owner still commits the pins, and no workflow holds `contents: write`, as D-162 chose.
  Tarballs up to v0.5.0 keep the old behaviour.
- **Rejected:**
  - Accepting it and documenting the fallback: a release that changes the guest image ships a tarball with no working
    Linux route, and that comes back with every such release.
  - Having `release-binaries.yml` wait for the image workflows (`workflow_run`) and write their lines into its build
    uncommitted: the released binary would no longer be built from the tagged tree, and the coordination across
    workflows fails when any image job fails.
  - Letting a workflow commit the pins or move the tag: needs `contents: write`, which D-162 rejected.

### A missing proxy VM helper image is reported by emu doctor and refuses task start, task send and emu lead (#212) {#D-529}

- **Decision (owner, from three options, on the issue's open question):** on macOS, a helper image the proxy VM
  loads (`emu-goproxy`, `emu-keyproxy`, `emu-mcpgw`) is missing when `image.pin` pins none for the binary's sources and
  the host image cache holds no local build of it. `vm.missingProxyHelpers` makes the same choice the proxy VM boot
  makes (`wantProxyImages`), without pulling or loading anything.
  - `emu doctor` reports it as a required check, with the fix `emu build base`, then `emu vm golden linux`.
  - `emu task start` and `emu task send` (`task.Host.SessionImages`) and `emu lead`'s preflight refuse with
    `emu build base` before a task, runner or tool starts (`vm.CheckProxyHelpers`). A Linux host, whose sessions run
    no proxy VM (D-512), passes.
- **Reason:** a lead started six tasks on a host whose `emu-mcpgw` was neither pinned nor built. Each ended with "the
  proxy VM did not start", after three boot attempts per task. Nothing had said so beforehand: doctor checked images
  only on the container route, and the README and `emu install` presented `emu build refresh` as a Linux step.
- **Consequence:** the check reads `image.pin` and the image cache's tag files only, so it adds no measurable time to a
  start. An image deleted after the lead launched is caught at the next `task_start` or `task_send`, not by an ended
  task.
- **Rejected:**
  - `emu doctor` only: anyone who skips doctor still meets the failure as an ended task.
  - `emu doctor` and `emu lead` only: a helper removed after the launch still ends tasks.

### A flagged branch shows its base's verify result beside the flag in task ls, task result and the land window (#216; D-148 kept) {#D-530}

- **Decision (owner):** wherever emu shows a branch's verify result as `flagged` outside `emu import` and `emu review`,
  it shows the base's result beside it: `emu task ls`, `emu task status`, `emu task result` (so `task_list`,
  `task_status`, `task_result`) and each landing of the land window. The words are `flagged (base fails too)`,
  `(base passed)`, `(base timed out)`, `(base could not start)` and `(base not run)`. The JSON carries the base's
  `verify.state` as `verify_base` and the last lines of the branch's output as `verify_tail`: at most 5, blank lines
  left out, session text under the document's `untrusted`. `emu task ls --json` lists the flagged branches of each task
  in `flagged`; its text line names a base only when all of them share it. The window's document carries each verify's
  `result` and `base`, and its format becomes `emu-land-confirm/4`, so an emu-confirm that cannot show them refuses it.
- **Reason:** an environment failure that flags every branch read as "flagged" alone in these views, so a reader could
  not tell which flags the base shares from which failure is the branch's own.
- **Consequence:** the flag is unchanged. D-148 stands: only a `verify_report` comparison clears a flag. A matching
  exit status does not: on 2026-12-18, i206's own failure (`pnpm install --frozen-lockfile` against a lockfile that
  did not match its override) and its base's environment failure (a lockfile-age guard that needs the npm registry)
  both exited 1. The base result already stored with each import's result is read; nothing new runs.
- **Rejected:**
  - Clearing or softening a flag whose base fails too: the case above shows an exit status cannot tell them apart.

### A land series runs the repo's verify on the tree it leaves before the window opens (#216) {#D-531}

- **Decision (owner):** once a series of two or more commits is planned, `emu land` runs the repo's verify command
  on the tree the whole series leaves. It is import's run (`Verification.job`: command, image, policy inputs, run key
  and time limit), through `importVerification` on the backend `emu verify` picks for the repo, with the registry proxy
  (and `verify_allow`) as its only network. Its base is the checked-out branch's tip, run and cached in the base cache.
  Results are kept by tree and run key in `$EMU_STATE/verify/combined/<slug>.json`, the latest 64, so a series that
  leaves a tree verified before keeps that result without a run. The window shows `Combined verify (the tree all N
  commits leave): passed`, `flagged (base ...)` or `not run` beside the combined diff stat, and its detail in the
  untrusted pane. `emu land --json` carries it as `combined_verify`. It runs after the plan is worked out under the
  import lock and before the window opens, outside the lock; each step's tree is still checked again under the lock as
  it lands. With no verify command it is `not run` and no backend is looked up.
- **Reason:** each branch is verified alone at import, and a series' merges are worked out on stand-in commits only for
  conflicts, so two branches that pass alone and fail together showed it only after they landed on the host.
- **Consequence:** a series with a verify command takes a verify run, and on the macOS VM route a VM boot, before its
  window opens; a series left as it was costs a cache read. A flagged combined verify flags, as a flagged branch does,
  and never blocks. Integration stays emu's deterministic merge; a conflict or a flagged combined verify goes back to a
  worker (`emu task start NAME --base BRANCH --prompt "rebase onto ..."`).
- **Rejected (owner, 2026-12-18):**
  - A worker session that merges the branches: its conflict resolutions would be session-written code, and the
    per-branch flag lists would collapse into one.

### The combined verify runs on a stand-in commit through a ref of its own while it runs (#216) {#D-532}

- **Decision:** the combined verify runs on a stand-in commit for the last merge of the series (`standIn`, with the
  tree the last step leaves), made by `PrepareLand` with the other stand-ins. While the run reads it,
  `refs/emu/verify/<stand-in>` names that commit, written and deleted with `git update-ref` and hooks off; the job's
  ref is that ref and its branch `emu-combined`.
- **Reason:** the issue left open whether verify can run on a stand-in as it stands. It cannot without a ref: a backend
  sends a run its commits as `git bundle create - <ref> ^<seed tips>`, and git bundle records refs only (a bare commit
  name is "Refusing to create empty bundle"), while the run fetches that ref from the bundle. A ref keeps the job, the
  bundle and the run script exactly import's.
- **Consequence:** the host repo holds one extra ref for the length of the run. A killed `emu land` can leave it;
  `git update-ref -d` removes it, and nothing reads `refs/emu/`. The result's `verify.commit` names the stand-in, which
  no ref holds afterwards.
- **Rejected:**
  - An entry point that takes a tree: every backend's bundle step and the run script would need a second path for one
    caller.
  - A ref under `refs/agent/<slug>/`: imports, `emu ls` and the task views would list it as an imported branch.
  - A pseudo-ref in the git directory (`EMU_..._HEAD`): it sits among git's own state files, and a bundle of one is
    not a documented use.

### `emu land` with no `--branch` lands every branch that is ready as one series, chosen from refs and emu's records (#215; D-148 kept) {#D-535}

- **Decision (owner, on #215; the implementer chose where each part lives):** `emu land [--json] [--new-branch] [repo]`
  with no `--branch` plans one series from emu's own state and opens one confirmation for it.
  - **Candidates.** Every branch imported from the repo's own workspace and from its tasks whose state
    (`importer.BranchStates`) is imported or reviewed. Left out, each with a reason: landed, pushed, published,
    unchanged (still at a seed commit, `workspace.Task.AtSeed`), superseded (`emu task conflicts`' check, D-301), a
    branch of a queued or running task, a quarantined task workspace, a task whose branches cannot be read, and a
    branch flagged by verify whose base passed. A flagged branch whose base failed too, timed out, could not start or
    has no result is a candidate; the window shows its flag beside its base (D-530), and it stays flagged: D-148 holds.
  - **Where the parts live.** `importer.Landables.Take` applies the state and verify rule to any branch. The task rules
    (finished or not, unchanged, superseded) are `task.Host.Landable`, which reuses the task views' branch reader and
    `scanSides`. `internal/task` imports `internal/emu`, so `emu.Land` takes them as a `TaskLandables` function, which
    the CLI passes; `emu.Land` reads the repo's own branches itself.
  - **Output.** Before the window opens emu prints, in words, a line for each branch left out that needs the owner (a
    conflict with its fix, a flag whose base passed, a queued, running, quarantined or unreadable task's branch), and
    one line counting the rest by reason (`Also left out: 6 pushed, 7 unchanged`): in the first run on a real repo, 13
    of 14 such lines were seed or pushed branches. With nothing to land it prints the count per reason and exits 0.
    `--json` keeps every entry, with its reason code: the series document with `left_out`
    (`{task, branch, commit, reason, detail, paths, fix}`, untrusted) beside what landed, `[]` for an explicit series;
    with nothing to land it prints that document with nothing landed. A refusal prints only its message, as before.
  - `--apply` and `--push` stay single-branch, so `emu land --push` with no `--branch` is a usage error.
  - `task_land_request` returns `emu land REPO` as `owner_step` while two or more requests are open: requests emu
    recorded without a refusal whose branch is still at the requested commit and still imported or reviewed. The lead's
    guide says so.
- **Reason:** the owner typed one `--task NAME --branch NAME` pair per branch to land a run's work. On 2026-12-18
  seven of eight flagged branches had failed for an environment reason (a repo guard that needs the npm registry), so
  leaving every flagged branch out would have offered nothing; a flag whose base passed is the branch's own failure.
- **Consequence:** the window, the checks under the lock, the journal and the record are unchanged; the confirmation
  covers exactly the planned list, in order (D-157). The window stays (R6); one window per batch is the saving. No text
  a session wrote picks a branch: the selection reads refs, the task records, the reviewed, published and verify
  records and the quarantine (R2, R5).
- **Rejected:**
  - Leaving out every flagged branch: see the reason.
  - Unflagging a branch whose base fails too: D-148 and D-530 keep the flag.
- **Amended (#340):** the export's snapshots of uncommitted or stashed changes (`emu-wip-export`,
  `emu-wip-worktree/*`, `emu-stash/*`) are not candidates: they are left out as `uncommitted_snapshot`, one line each,
  and an explicit `--branch` lands one. A session may have dropped those changes since, so merging them is the owner's
  choice. The branches stay: the commit may be the last copy. `emu-detached-head`, `emu-rebasing-head` and
  `emu-tag/*` hold the session's commits and stay candidates.
- **Amended (#454):** the branches of the repo's named workspaces are candidates too, under the rules of its own, and
  `left_out` entries carry `workspace_name` (D-726).

### A planned series lands the repo's own branches first, then each task's in the order the tasks finished, a stacked branch after its base (#215) {#D-536}

- **Decision (owner, on #215; the implementer chose the ties):** `importer.OrderLand` orders the candidates of
  `emu land` with no `--branch`. The repo's own workspace's branches come first, then each task's in the order of
  the task's last recorded state (`Status.Updated`, then the task's name), each workspace's branches in ref order. A
  branch whose tip reaches another candidate's tip goes after that candidate, wherever the finish order put it.
- **Reason:** a branch stacked on another cannot land first without bringing the other's commits under its own
  name. The finish order is the order the work was done, and it is emu's record, not session text.
- **Consequence:** which tip reaches which is read once per candidate, as `git rev-list TIP ^HEAD`: one process each,
  not one per pair. Two candidates at the same commit are not stacked; the second changes nothing once the first lands
  and is left out (D-537).

### A planned series leaves out a branch that conflicts or changes nothing; an explicit series still refuses (#215) {#D-537}

- **Decision (owner, on #215):** `importer.PrepareLandable` works out the merges as `PrepareLand` does, each on a
  stand-in for the ones before it, and leaves out instead of refusing:
  - a branch whose merge conflicts with the checked-out branch, or with a candidate planned before it. The entry lists
    the conflicting paths (at most 20, with a count beyond) and names what it conflicts with: the checked-out branch
    when the merge on it conflicts, else the first earlier candidate the pairwise merge conflicts with. A task's branch
    gets the fix `emu task send NAME --base BRANCH --text "rebase onto BRANCH and resolve the conflicts with it"`,
    with BRANCH the branch the series lands into;
  - a branch already in the checked-out branch or its upstream, and one that changes nothing once the branches before
    it land. The task views measure a linked worktree's task branches against its main checkout (D-240), so this
    check, under the lock, is the one that counts there.
  The rest land as one series. Any other refusal (a dirty tree, a path the work tree holds) still refuses the whole.
- **Reason:** for a batch emu chose itself, refusing on the first conflict would let one branch hold back the
  independent ones.
- **Consequence:** an explicit `--branch` series keeps its refusal: the owner named that list. The left-out branch
  goes back to its task, as D-531 sends a flagged combined verify back.

### Before it plans a series, `emu land` fetches the upstream and refuses a checked-out branch behind it (#215) {#D-538}

- **Decision (owner, on #215):** `emu land` with no `--branch` first fetches the checked-out branch's upstream as
  `emu land --push` fetches its base (`fetchBase`: that branch alone, into its remote-tracking ref, no tags, hooks
  off). Behind it, emu refuses, names `git -C REPO pull --ff-only` and plans nothing. A branch with no upstream goes
  ahead without a fetch; an upstream on the local repo (`remote = .`) is read without one; HEAD off a branch is left
  to the clean-tree check, which refuses it.
- **Reason:** on 2026-12-18 local `main` was behind a merged pull request that held six of the candidates. On a stale
  base, work the upstream already holds reads as landable or conflicting.
- **Consequence:** the planned series needs the remote reachable when an upstream is set; a failed fetch refuses
  with git's error. An explicit `--branch` series does not fetch: the owner named it.
- **Amended (#328):** a `branch.<name>.remote` that `git remote` does not list is a URL or a path, with no tracking
  ref. emu reads the branch with `git ls-remote` and fetches it with `--no-write-fetch-head`, so it writes no ref and
  leaves the owner's `FETCH_HEAD` alone. Credentials in the URL are left out of every message.

### `--new-branch` creates `land/<issues>` and switches to it under the lock, after the confirmation (#215) {#D-539}

- **Decision (owner on the name; the implementer on when it is made):** `emu land --new-branch`, with or without
  `--branch`, lands into a new branch made at the checked-out commit.
  - **Name** (`importer.NewBranchName`): `land/`, then the issue numbers the planned tasks' records hold, ascending
    and once each, then the name of each planned task that has none, joined by `-` (`land/205-210-fix-login`). Both come
    from the task's start and its validated name, never from session text. The repo's own workspace adds nothing; a plan
    of its branches alone is `land/<the first commit's 12 hex digits>`, as `--push` names `emu/land/<sha12>`.
  - **Length.** A name longer than 100 bytes keeps the first parts that fit and ends in `-and-N-more` for the N parts
    it drops (30 issues from 1001 give `land/1001-1002-...-1016-and-14-more`). 100 bytes is well under the 255 a
    loose ref's last component may have as a file name, and stays readable in `git branch`, a prompt and a pull
    request's head. One part always fits: a task name is at most 32 bytes. Two batches that differ only in the parts
    dropped get the same name, and the second is refused as an existing branch.
  - **Existing name.** A branch of that name refuses as soon as the series is planned, before the combined verify
    runs and the window opens, and `git update-ref` refuses it again under the lock when the branch is made.
  - **When.** The window names the new branch as the branch the commits land into. Once the owner confirms, under
    the import lock, emu checks HEAD is still on the planned branch at the planned commit with a clean tree, makes the
    branch with `git update-ref` and moves HEAD with `git symbolic-ref`. Neither touches the index or the work tree, and
    no hook runs. The series then lands into it.
  - **Undo.** When the series lands nothing (the first commit refused, or an answer that does not cover the list), emu
    moves HEAD back and deletes the branch, so nothing changed. When a commit landed, the branch stays checked out with
    what landed. A killed landing leaves the journal on the new branch: `emu land --abort` puts that branch back at the
    commit it was made from and leaves it checked out, and the branch it was made from is as it was.
- **Reason:** a repo whose default branch is protected lands every batch on a branch of its own. Making the branch
  only after the confirmation means a cancelled window, a refusal before it, or a landing of nothing changes nothing.
- **Rejected:**
  - `git switch -c` before the window: it runs the post-checkout hook, and a cancelled window would leave a branch.
- **Amended (#327):** "Existing name" covers a branch above or below the new name too (`land` or `land/x/y` for
  `land/x`), which git's file ref store cannot hold beside it: planning refuses and names that branch.

### Once a series lands whole, `emu land` drafts the pull request body and prints the push and `gh pr create`, and runs neither (#219) {#D-540}

- **Decision (owner, on #219; the implementer chose when a draft is written and how the file is named):** once a
  series of two or more commits has landed whole, with or without `--branch` and `--new-branch`, `emu land` writes a
  pull request body to `$EMU_STATE/land/pr-<branch>.md` (`importer.DraftPR`) and prints `git push -u <remote>
  <branch>` and `gh pr create [--base <base>] --head <branch> --title '<title>' --body-file <draft>` (D-541). It
  pushes nothing and opens no pull request.
  - **When.** A single commit gets no draft. A series that stopped gets none either: some of its issues did not land,
    and the owner deals with the stop before anything is pushed. The draft is written under the import lock once the
    last commit is recorded. A draft that cannot be written is a warning on stderr naming its path and the error, and
    `--json` carries it in `pr_draft_error` with `pr_draft` null; `emu land` still exits 0, since the series landed and
    is recorded, and automation reads exit 1 as refused or failed.
  - **File.** `<branch>` is the branch the series landed into, with each `/` as `-` and every other byte but an ASCII
    letter, digit, `.`, `_` or `-` as `_`, cut to 200 bytes: one file name under `land/`, never a path. Names that
    map alike (`land/a` and `land-a`, or two repos landing into `main`) share the file, and the later draft replaces
    the earlier; the next series into the same branch replaces it too.
  - **Title.** `Land`, then the landed tasks' issues ascending, then the name of each task with none (`Land #205,
    #210, fix-login`), the parts D-539 names a new branch with; `Land N commits` for the repo's own workspace's
    commits alone.
- **Reason:** on 2026-12-18 the body of statebloom#237 was written by hand from inputs emu already held. The owner's
  `git push` runs the repo's pre-push hooks, which that day caught six AI attribution trailers; `emu land --push`
  runs none (D-194).
- **Rejected:** pushing the branch or opening the pull request from emu (deferred, #275); a draft for a stopped
  series, whose `Closes` lines would name issues whose commits did not land.
- **Amended (#491):** a task's issues are numbers in the repo's `issues_repo`. The title and the `Closes` lines write
  them as `OWNER/NAME#N` unless the base's remote URL names that repository on `gh_host`. A bare `#N` would close an
  unrelated issue of the base repository, and GitHub accepts the long form for the same repository too.

### The draft's push remote is the one `git push` would use, and its base the upstream of the branch the series started from (#219) {#D-541}

- **Decision (the implementer, within the owner's brief):** `importer.prTargetOf` reads git config only.
  - **Remote.** `branch.<branch>.pushRemote`, then `remote.pushDefault`, then `branch.<branch>.remote`: git's own
    order for the branch the series landed into. A branch `--new-branch` made has no config yet and stands in for the
    branch it was made from, so that branch's `pushRemote` comes before `remote.pushDefault` and its `remote` after.
    With none set, `origin`, as git falls back. A remote of `.` (the repo itself) or one that starts with `-` counts
    as unset.
  - **Base.** The upstream branch of the branch the series started from (`branch.<name>.merge` without
    `refs/heads/`) when `branch.<name>.remote` names a remote. Otherwise `--base` is left out and gh uses the
    repository's default branch.
  - **No pull request.** When that base is the branch itself on the push remote (a series landed on `main` tracking
    `origin/main`), emu prints the push, says there is no pull request to open and names `--new-branch`; `pr_create`
    is `null`.
- **Reason:** without `--new-branch` this is git's answer, and `git push -u` then records it. With `--new-branch`,
  git would push the new branch to `remote.pushDefault` or `origin` whatever its source branch pushes to, so a repo
  whose remote is not called `origin`, or whose branches push to a fork, would get a command that fails or goes
  elsewhere.
- **Consequence:** `--head` is the bare branch, as the owner asked, when the push remote is the base's repository. When
  it is a fork of the base repository, gh needs `--head OWNER:BRANCH` and `--repo`, and `importer.prTarget.withFork`
  (#223) prints both. It compares the push remote's push URL with the base remote's fetch URL (`git remote get-url`)
  through `ghctx.ParseRepoURL`, the parser `emu land --push` uses. Identical URLs are the same repository without
  parsing. A URL that does not parse, or two hosts, keeps the bare line and `pr_draft.note` and a printed `Note:` say
  emu could not tell.

### Session text in the draft is a code span, and `pr_draft` is marked untrusted (#219) {#D-542}

- **Decision (owner, on #219, that session text is quoted as data and marked; the implementer chose how):** every
  commit subject, path, package name and changeset line in the draft passes `sys.SanitizeLine` and is written as an
  inline code span (`importer.mdCode`): a backtick fence one longer than the longest backtick run in the text, with a
  space inside each fence when the text starts or ends with a backtick or a space (CommonMark strips one again). The
  rest is emu's own: the `Closes` lines, headings, task names, short commit names, the bump words (only `major`,
  `minor` and `patch` are read) and verify labels. An imported branch of the repo's own workspace is a code span too.
  An HTML comment at the top, which GitHub does not show, tells the owner which text is the sessions'. `--json`'s
  `pr_draft` is `"untrusted": true`.
- **Reason:** GitHub does not turn `#123`, `@name`, URLs, emoji or HTML inside a code span into links, mentions or
  markup, so a subject reading `fixes #99 cc @someone` neither closes nor pings anything: only emu's `Closes` lines
  name issues. A span opened before the text is closed only by a backtick run of its own length, which the text
  cannot hold, and the text keeps every character.
- **Rejected:** escaping markdown characters (GitHub links more than CommonMark marks: `#N`, `GH-N`, commit names,
  mentions, bare URLs); one fenced block for all of it (it reads poorly per commit, and a fence needs the same
  longer-run rule); replacing backticks, which changes the text.

### A changeset is a `.changeset/*.md` a commit adds, and a package is a directory with a `package.json` (#219) {#D-543}

- **Decision (owner, on #219, on what is breaking and that a package change with no changeset is named; the
  implementer on the rules):**
  - **Changesets.** The `.md` files directly under `.changeset/`, other than `README.md`, that a commit adds to the
    tree the commits before it leave. The bumps come from the front matter between the first two `---` lines:
    `'<package>': major|minor|patch`, with single, double or no quotes; other lines are skipped. A changeset whose
    text after the front matter starts with `**Breaking:**` is breaking. A file over 64 KiB is listed with no bump
    read.
  - **Packages.** A directory below the top of the repo that holds a `package.json` in the tree the series leaves; a
    changed file belongs to the nearest one above it. A commit that changes a package's files and adds no changeset
    is named with those packages. The top `package.json` is the workspace's, not a package.
  - With no `.changeset/` in that tree there are no changeset lines and no package section; a `!` subject is still
    breaking (D-544).
- **Reason:** every workspace package has a `package.json`, so the directory rule finds statebloom's (`packages/*`,
  `examples/*`) without reading `pnpm-workspace.yaml` or a `workspaces` field, whose forms differ per package manager.
  Changesets versions private packages by default, so `examples/*` count.
- **Consequence:** a `package.json` outside the workspace (a test fixture, a vendored copy) counts as a package. A
  commit with a changeset for one package that also changes another is not named: the note is for a commit with none.

### A draft commit lists its merge's files, every subject it brings and the verify the window showed (#219) {#D-544}

- **Decision (the implementer):** each landed commit of the draft comes from the plan the owner confirmed.
  - **Files.** The paths its merge changes in the tree the commits before it leave (`LandStep.Paths`, which the
    window's diff stat counts). A path two or more commits change is listed once, with those commits; a commit that
    makes a change the one before it already made changes nothing there and is not counted.
  - **Subjects.** Every commit it brings, oldest first, from the window's list. Any subject `type!:` or
    `type(scope)!:` makes it breaking; a `BREAKING CHANGE:` footer is not read.
  - **Verify.** The result and base the window showed, in `VerifyLabel`'s words, and the series' combined verify.
  - **Names.** A commit is named by its task (or its branch, for the repo's own workspace) and its first 12 hex
    digits, not by issue number: only the `Closes` lines name issues.
- **Reason:** the draft says what the window said, from the same merges, and reads git only for the changesets and
  the tree's file list.

### `emu doctor --task` notes the host's commit hooks a session skips, `commit_msg_hook` first (#218) {#D-545}

- **Decision (owner, on #218; the implementer chose which directory is read and how the script is found):**
  `emu doctor --task REPO` and `emu lead`'s notes add a `commit hooks` line (advice: `missing`, never required) when
  the host repo has a hook a session won't run and the policy sets no key for it.
  - The hooks are an executable `pre-commit` or `commit-msg` in the directory git runs hooks from: the one
    `core.hooksPath` names in any config scope (relative to the work tree's top), else `.git/hooks`. A `.sample`
    file, or one without an execute bit, is not a hook git runs. Each hook is checked against its own key
    (`commit_hook`, `commit_msg_hook`).
  - doctor finds the script a hook runs from its paths and text and never runs a hook: the hook itself when it lies
    in the work tree, else what its symlink reaches, else the first path in its text that names a file of the repo
    (raven's shims name `$(git rev-parse --show-toplevel)/.raven/git-hooks/<hook>`). When git tracks no file under a
    leading part of that path, the fix adds that topmost untracked path to `include`, unless an include already
    covers the script.
  - The fix lists `commit_msg_hook` before `commit_hook`, and the line says that a hook runs with the session image's
    tools and names `emu doctor --task REPO --hooks` (D-546) to try a `commit_hook`.
- **Reason:** on 2026-12-18 six statebloom task commits carried `Co-Authored-By` trailers that the host's commit-msg
  hook strips and its pre-push hook refuses; nothing said beforehand that the repo's hooks, raven shims into a
  gitignored `/.raven/`, would not run in a session. Copying the pre-commit as it stood refused every commit, since
  `just check-fast` needs pnpm, which the session image lacks. A commit-msg hook that only rewrites the message is
  the safe first step.
- **Consequence:** when `core.hooksPath` is set, hooks left in `.git/hooks` are not reported, because git does not
  run them either. A hook whose script is outside the repo, or that names no file of it, gets a placeholder command
  and a detail saying to copy the script into the repo. The line reads only the hooks' paths, symlinks and their
  first 64 KiB.
- **Rejected:** reporting `.git/hooks` beside a set `core.hooksPath` (a note about a hook the host itself never
  runs); copying the host's hooks into the session (D-133: they exec host paths and need the host's tools).

### `emu doctor --task REPO --hooks` tries the configured commit hooks in a session, on a scratch clone (#218) {#D-546}

- **Decision (owner, on #218; the implementer chose how the session runs the hooks):** `--hooks` (with `--task`, text only) runs, after the checks, a shell session of the
  repo through `emu.RunTrial`: the repo's own workspace, route, policy and `include` paths, as `emu run shell REPO`,
  but without emu run's end (no import note, handoff or import offer). The session runs
  `wsscript.HookTrialScript`:
  - it clones the workspace into a scratch directory, removes the clone's `origin`, copies the include paths in, sets
    a test identity and stages a one-line file with a message carrying `Co-Authored-By: Claude
    <noreply@anthropic.com>`;
  - it runs emu's installed hooks under `core.hooksPath` directly, as git would (from the work tree's top, commit-msg
    with `.git/COMMIT_EDITMSG` as `$1`, stdin closed), each timed, and commit-msg even when pre-commit refused;
  - it commits with `--no-verify` only when every hook passed, then compares the workspace's refs, `HEAD` and status
    with their state before the trial and deletes the scratch directory.
  - The report is marked lines on the tool's stdout (`o.Stdout`), which `parseHookTrial` reads past anything a
    terminal adds. doctor prints each hook's key, command, exit status, time and last 20 output lines, the message as
    committed or as the hooks left it, and whether the workspace stayed as it was. It exits 1 when a hook fails or the
    workspace changed; a policy that sets neither key is refused before any session starts.
- **Reason:** it automates the check done by hand on 2026-12-18 with `emu run shell REPO -- bash -c '...'`, which
  found `pnpm: not found` in statebloom's pre-commit. Running each hook directly, rather than through one
  `git commit`, is what gives each its own status, time and output; commit-msg still runs after a pre-commit failure
  so one trial shows both.
- **Consequence:** the hooks run only in the session, never on the host. A clone without `origin` gives a hook no
  path back into the workspace; the before-and-after comparison reports a hook that writes there by absolute path.
  Nothing is imported, and the workspace keeps no commit. The session needs the workspace idle, as any `emu run`
  does.
- **Rejected:** a throwaway workspace per trial (a second seed and its cleanup, where a scratch clone inside the
  session leaves the workspace untouched); committing in the workspace and resetting (it would move the workspace's
  refs and could lose its work); `--json` (no consumer yet).

### `just build` records its checkout in `bin/emu`; a release build records none (#220) {#D-550}

- **Decision (owner, on #220; the implementer chose how the path is set):** `bin/emu` carries the path of the source
  checkout it was built in, in the string variable `internal/cli.sourceCheckout`, set with `-ldflags -X` in the
  `bins` recipe's `go build` of `bin/emu`. The recipe takes the path as an argument (`bins checkout=""`): `build`
  passes `justfile_directory()`, so `just build` and `just install` record it, and a bare `just bins`, which the
  release workflow runs, records nothing.
- **Reason:** `bin/emu` is signed and then hashed into the `emu-precheck-*` binaries, so the path has to be in the
  first build of `bin/emu`, not added afterwards. A release binary built on a CI runner must not name that runner's
  directory, which exists nowhere else and would be a pointless string in every user's binary.
- **Consequence:** only `just build`/`just install` (and `just bins <path>`) record a checkout. `go build`,
  `go install` and a release tarball record none, and `emu doctor` says nothing about them (D-551). The path is the
  checkout at build time, so a moved or deleted checkout is the same as none. `emu version` is unchanged.
- **Rejected:** recording the checkout whenever `CI` is unset (a release built outside CI would embed a path; opt-in
  by argument cannot); a file beside the binary (`emu install` copies binaries, not a record of where they came
  from); the path in every build, `go install` included (it has no checkout to name).

### `emu doctor` says when the installed emu is behind the checkout it was built from (#220) {#D-551}

- **Decision (owner, on #220; the implementer chose the check's group and state):** when the binary records a
  checkout (D-550) and a VCS revision (`vcs.revision` of the Go build info, the one `emu version` prints), doctor runs
  `git -C <checkout> rev-list --count <revision>..HEAD`. A count above zero adds a `source checkout` line to the
  reaper group: `emu is <n> commits behind <checkout>; run just install there` ("1 commit" for one).
  - It is advice: the state is `skipped` (as the leftover-volumes line is), never `missing`, never required, and
    carries no fix, since the line names the command. `--json` carries it like any check.
  - No recorded checkout or revision, a checkout that is gone, a revision it lacks, a git failure, or a count of zero
    print nothing.
  - The reaper's `binary of com.emu.reap` check is unchanged: it compares the reaper with the running binary, not
    with the source.
- **Reason:** on 2026-12-18 the #214 fix was committed at 19:29 but `~/.local/bin/emu` was still the 16:53 build, so
  task sessions started at 20:08 ran the old binary and six commits came back with trailers the fix exists to
  prevent. Nothing said the installed emu was behind its source.
- **Consequence:** the count is of the checkout's current `HEAD`, so a checkout on another branch, or one holding
  only newer unrelated work, still counts; the line says how far behind, not whether the commits matter. A build with
  uncommitted changes counts from the commit it was built on. The git call has the host probe limit.
- **Rejected:** comparing file modification times (a rebase or `git pull` moves them without new commits, and they
  say nothing about which commits are missing); failing the doctor on it (a stale binary is not a missing
  requirement, and a checkout one commit ahead should not exit 1).

### `--help` is the synopsis, a short description, the options and a link to the docs of the running version (#217) {#D-555}

- **Decision (owner, on #217):** a command's `--help` prints its synopsis, one to three lines on what it does, its
  operand and option table, and a last line `Docs: <url>` naming the page and section that document it. The prose
  that used to follow (refusal lists, JSON shapes, exit codes, caveats) lives only in `docs/`; every fact a help text
  dropped was first checked to be in the docs, or moved there.
  - The usage text holds the placeholder `{docs}`, which `cmd/emu` expands when it prints (`cli.ExpandDocs`) to
    `https://github.com/jpease/emu/blob/<ref>/docs`. `<ref>` is the module version when it names a release tag
    (`vMAJOR.MINOR.PATCH`, an optional pre-release, no pseudo-version and no `+dirty`), else `main`.
  - `emu policy show --help` keeps its `policy.toml` key listing, which `internal/policy/policy.go` names as a list to
    keep in step with the code.
  - `TestEveryHelpLinksItsDocs` (`internal/cli/docs_test.go`) checks that every command's help ends in such a line
    and that the page and heading exist in the checkout.
- **Reason:** most help texts repeated their reference page (`emu land --help` was 76 lines, `emu policy show --help`
  207), so the two copies drifted, and a usage text was the wrong place to read a JSON shape.
- **Consequence:** a binary installed from a release links the docs of its own tag; a checkout build links `main`,
  which may describe a newer emu. Help needs a browser or a checkout for the detail it leaves out. Renaming a docs
  heading breaks a help link, which the test catches.
- **Rejected:** a repo path such as `docs/reference/landing.md` (an installed binary has no `docs/` beside it);
  embedding the docs in the binary and printing a page (`emu help land --full`; a second renderer of the same
  markdown, and the binary grows by every page); linking `main` from every build (a release user would read docs
  for features their version lacks).

### `emu run` offers to match a tool's host version; the match is a per-user pin override (#240) {#D-556}

- **Decision (owner, on #240):** when `emu run <tool>` (omp, claude, codex, gemini) finds the host's `<tool> --version`
  differs from the version the session would run, it offers a choice instead of silently running the pin.
  - **Prompt (terminal attached, `--no-input` off).** Keep the pin; match the host; keep the pin and stop asking for
    this host version. The prompt says the host version is untested by emu: the key forwarder refuses an
    `anthropic-beta` value it has not reviewed, and `image/omp-settings.yml` is written for one omp version. Keep
    prints one line naming the version that runs. "Stop asking" is stored per tool and host version.
  - **No terminal.** A warning on stderr naming both versions. Never a prompt, never a rebuild. A tool absent from the
    host, a binary inside the repo, or equal versions print nothing. "Stop asking" silences the warning too, so a
    scheduled run does not warn on every tick.
  - **Where it runs.** An attended `emu run` only, after the route is picked and before the workspace lock is taken.
    Tasks (`emu task`) and the trial run of `emu doctor --task --hooks` never ask. With `--golden NAME` (a trial
    golden, D-165) it only warns.
  - **Probe.** `<tool> --version` runs in a temp directory that is also its HOME, with only PATH in its environment,
    stdin from `/dev/null`, a timeout, and only stdout read. The answer is cached by the binary's path, size and
    modification time.
  - **Match.** The override lives in `EMU_HOST_STATE/clipin/state.json` (shared by instances, as the macOS goldens and
    the image cache are; mode 0600, written atomically under a file lock). It holds the matched versions, the
    `image/clis` package.json and lock built for them, and the digest of the embedded `image/clis` they were made
    from. Every build that takes `image/clis` (the container image, the build VM's base, the macOS golden) takes the
    override's files instead.
  - **Lock.** The lock is generated inside the build environment (a container of the image's pinned Node on a Linux
    host, the build VM on macOS), never on the host, starting from the current lock:
    `npm install --package-lock-only --ignore-scripts` with an empty npm userconfig, the registry named explicitly
    and `--before` set to the matched version's own publish time (`npm view <package> time`). Every `resolved` URL
    must be `https://registry.npmjs.org/`. emu shows a package-level summary (added, removed, changed, new install
    scripts) before it builds. The install stays `npm ci --omit=dev --ignore-scripts` with integrity hashes (D-018).
   - **Refusals.** (Amended, #380: emu says why and asks before the session starts on the version it would have run;
     anything but yes stops the run.) A match is refused when npm has no such version, npm
     fails, the lock is not `lockfileVersion` 3, a new claude-code lacks its linux-arm64, linux-x64 or darwin-arm64
    platform package at the same version, or a new omp's `engines.bun` names a range emu cannot meet. When the
    pinned Bun is below that range's floor, the three `@oven/bun-*` pins move to it (and so does the golden's Bun).
  - **Build.** A match rebuilds only the artifact the current run uses, and writes the override last:
    - Container: the base to a staging tag, each overridden CLI's `--version` checked in it, then under the store's
      lock the tag moved to `emu:latest`, the run's image extension rebuilt on it, and the override written.
    - Linux VM: the base built and checked in the build VM and tagged in the image cache, the run's extension
      rebuilt, then the Linux golden made with them, and only then the override written.
    - macOS VM: a new golden provisioned (its manifest check runs each CLI's `--version`) and published, then the
      override written.
    A failure before the write leaves the override unwritten and puts the base tag back on the image it named; the
    old Linux golden stays until a new one is made. An extension rebuilt before such a failure reads as on an earlier
    base until `emu build refresh`. The write is refused (a `MatchError`, nothing written) when the pins in use changed
    since the match began (another instance's match, or a reset: the store is host-wide). On the VM routes the golden
    is then already rebuilt, which the message says; the next `emu run` offers to rebuild it.
  - **Amended (#301):** on the Linux VM route a failure before the golden is made also puts the run's `emu-NAME:latest`
    back (or removes it when there was none), since a session refuses a golden whose copy differs (D-412). After a
    failed write of the override the extension stays on the image the new golden holds.
  - **Other routes.** An artifact behind the active pins (another route's, or after `emu pins reset`) is not
    rebuilt by the match. The next attended `emu run` that uses it offers its rebuild. Without a terminal the
    container and Linux VM routes refuse with the command, as before; the macOS VM route, which never compared its
    golden with its inputs, warns and runs it.
  - **Undo.** `emu pins reset [TOOL...]` removes the overrides and "stop asking" answers (every tool's when none is
    named) and prints what to rebuild. `emu doctor` lists active and suspended overrides.
  - **Drop and suspend.** An override is dropped, and said so, once an emu pins the tool at a version other than the
    one recorded with the override and at or past the matched version; a deliberate downgrade survives until emu's
    own pin moves. An override made from other embedded `image/clis` (an emu upgrade) is suspended with one notice:
    nothing builds from it, `emu build refresh` included, and the next `emu run` of the tool offers the match again.
  - **Unchanged.** The embedded pins, `just pins`, `just audit`, `ImageAssets`, `image.pin` and the released image
    digests (D-162): the release tooling and the tests never read the override. `emu lead` keeps running the host's
    tool.
- **Reason:** `emu lead omp` runs the host's omp and `emu run omp` an older pin, which surprises a user who expects
  the version they run directly. A prompt closes the gap when the user wants it and leaves the reviewed pin when they
  do not. The `--before` cutoff is the matched version's own publish time, not the 7-day cooldown of
  `docs/reference/pins.md`: the host already runs that version, so a cooldown would refuse the usual case (a release
  under a week old), and its publish time keeps the rest of the new tree no newer than the version itself. The lock
  is generated in the build environment so the host needs no npm (the release binary needs nothing installed). The
  store is host-wide because the macOS golden is.
- **Consequence:**
  - D-018's "a rebuild picks up no CLI change until a pin is edited" has one exception: a user-chosen override. Its
    lock is generated at build time and shown, not reviewed and committed.
  - Amended (#458): the policy key `cli_match = "keep"`, which a fourth answer sets, turns the check off (D-621).
  - Matching costs a rebuild before the session: minutes for the container image, longer for a golden. A macOS
    golden or Linux golden rebuilt for a match changes the version for every repo's sessions on that route.
  - Published image digests do not cover an override build; it is built locally, and image.pin never names it.
  - A matched version can build and still fail at run time (an unreviewed beta header, an omp setting); the way back
    is `emu pins reset`.
  - A macOS golden records its CLI versions beside it (`<golden>.clis`), so `emu run` compares the host with what the
    golden runs; a golden provisioned before this records none and is not compared.
- **Rejected:**
  - Installing the host's version on every build with no lock (non-reproducible, drops transitive integrity).
  - Editing `image/clis/` in a source tree (a release binary embeds its pins).
  - Copying the host's install tree into the image (darwin binaries do not run in the Linux image).
  - Warn only (leaves lead and run apart until someone bumps a pin by hand).
  - Generating the lock with the host's npm (a new host requirement; the release binary needs nothing installed).
  - The 7-day `--before` cooldown (refuses the version the host already runs).
  - Rebuilding every artifact on a match (a match from one route would stop the others' sessions until each was
    rebuilt; each route rebuilds its own when next run instead).
  - The per-instance config directory as the store (the macOS golden and the image cache are shared by instances).
- **Amended (#515, owner):** on the Linux VM route a match, and the rebuild offered for a golden behind the pins, also
  rebuild every image extension the current golden holds and that is still defined, before the new golden is made. A
  golden made without one would refuse that repo's sessions. When one cannot be rebuilt, the old golden is kept and
  the extension named. A match then puts every tag back.

### The lead agent reads what a task can run and reach with `task_info`, from the policy at each call (#246; D-525 amended) {#D-557}

- **Decision (owner, in #246):** the control surface gets a ninth tool, `task_info`. It takes no argument and returns,
  from the policy as it is at that call: the tool a start without `tool` runs (`null` when the policy names none),
  `task_tools` with each tool's models (`null` when unset), `machine_cap` and `slots_in_use`, `task_net`, `task_yolo`,
  the caps `mem`, `cpus`, `timeout`, `idle_timeout` and `min_free` with where each came from (`repo`, `global` or
  `default`, the route's own), and whether `issues_repo`, `verify` and commit hooks are set.
  - Names and settings only: the tracker's name, the verify command, the hook commands, paths, `env` values and
    credentials are not in it. The three `_set` fields are booleans.
  - `slots_in_use` is `machinecap.InUse`: each slot file another process holds, plus each VM slot in use that no held
    slot counts, as `machinecap.Take` counts them. It probes each slot file with a non-blocking shared `flock` that
    it drops at once, and creates no file. `null` when the VM slots cannot be read.
  - The guide tells the lead to call it before it plans a batch and again before a new one.
  - `task_start`'s description keeps the `task_tools` list of D-525.
- **Reason:** the lead learned a repo's limits by being refused. Its one source, the list at the end of
  `task_start`'s description, names no default tool and is read at `tools/list`, so a client that caches the list keeps
  the old one after the owner edits the policy, while the server reloads the policy on every call. A lead probed with
  a real `task_start` to see a refusal, and planned eight tasks without knowing `machine_cap`. D-525 rejected a
  read-only `task_tools` tool as the same information through a ninth tool. `task_info` carries what the description
  cannot: the default tool, the cap and its use now, and the current policy.
- **Consequence:**
  - The surface has nine tools; the tests that pin the list, the guide and the reference name it.
  - It widens what the lead reads and leaves what it can do as it was: every value is the owner's setting or emu's
    count, and `task_start` still decides each pick (`CheckTaskPick`) and the cap (`machinecap.Take`).
  - A `Take` that runs while the probe holds a slot's shared lock counts that slot as held and may refuse a start
    that would have fit. The probe holds each lock for the length of one `flock` call; a start with `wait` queues and
    takes the slot on its next try.
  - Each call is recorded as a `call task_info` line, refused ones with their error.
- **Rejected:**
  - Adding the default tool and `machine_cap` to `task_start`'s description: still stale in a client that caches
    `tools/list`, and the slots in use change between calls.
  - Reporting the tracker's name and the verify and hook commands: the lead needs to know whether they are set, and
    the issue asks for names and settings only.
  - Counting slots from task records: the cap also counts schedule ticks, VMs and other repos' tasks, which the bound
    surface does not read.
- **Amended (#434):** `slots_in_use` counts the held machine slots, tasks and ticks, and no VM slot (D-600).
- **Amended (#441):** `capacity` gives the use of every limit, as `emu ls` shows it (D-603). The slot probe is
  `slotfile.Holders`, for the VM slots too.

### The lead agent reads an issue of the repo's tracker when an owner, member or collaborator wrote all of it (#251; D-522 amended) {#D-558}

- **Decision (owner, 2026-12-21, in #251):** the control surface gets `issue_read` (`number`). It returns one issue
  of the bound repo's `issues_repo` as a session stages it (`issue-N.md`: emu's untrusted-input header, then the
  issue and its comments between nonce-marked lines), in `{"issue", "text", "untrusted": true}`.
  - The author rule of D-524 is applied on every call: the issue, each comment and a sub-issue list must be by an
    `OWNER`, `MEMBER` or `COLLABORATOR` (**amended by D-577:** each sub-issue, in the tracker itself). Unlike a task start, the tracker's visibility, `task_net` and
    `allow_public_tracker` change nothing: a private tracker and a public one are checked alike, and the owner's key
    does not lift it.
  - A refusal names at most five parts by number and association (`ghctx`'s own words) and never a login, title or
    body.
  - The check reads the fetch it returns (`ghctx.Fetch`'s strangers), so nothing changes between them.
  - A repo with no `issues_repo`, a number `gh` cannot fetch as an issue of it (a pull request is refused by the
    URL check of `ghctx.view`) and anything but one positive number refuse the call.
  - Each call is a `call issue_read` line with the number in `issues`, never the text; the server's output line
    names it (`issue_read #7: ok`).
  - D-522's "the host agent never handles the text" no longer holds for such an issue. `task_start` still names
    issues by number only, and its description, the guide and the design say where the text can be read.
- **Reason:** the lead got issue numbers only. It grouped 16 issues into tasks from titles the owner pasted and
  could not tell whether one needed an owner decision. The issue text is what the work is about. An issue written
  by people with a role in the repo is text the owner already trusts with a task's session; the author rule says who
  wrote it and keeps a stranger's text away from a session that can start tasks and request landings.
- **Consequence:**
  - Issue text reaches the lead agent, which starts tasks and requests landings. An injected instruction in a trusted
    author's issue (a compromised member account, or an owner quoting a stranger) can steer the lead's next calls.
    The bounds stay: the surface is bound to one repo, every tool's arguments are typed, landing needs the owner's
    confirmation (R6), pushing stays the owner's (R7), and the guide tells the lead to read the text as data.
  - A large organization's members count as trusted, as under D-524.
  - Each read costs one `gh issue view` and, when its JSON lacks the association, one `gh api` call with the host's
    `gh`.
- **Rejected:**
  - Applying the check only on a public tracker or the dev profile, as `task start` does: the lead runs on the host
    outside a session's sandbox, and the issue asks for the check always.
  - Letting `allow_public_tracker` lift it: that key admits strangers' text to a worker on the dev profile, a
    sandbox the owner chose to expose; the lead runs on the host.
  - A list or search tool (`--issues`): the list carries no association, so its text could not be attributed.

### The lead agent drafts new issues into an outbox of its own, which the owner files with `emu outbox --lead` (#252) {#D-559}

- **Decision (owner, 2026-12-21, in #252, on the tool; implementer on where the drafts live):** the control surface
  gets `outbox_draft` (`name`, `title`, `body`). It writes one new-issue draft for the bound repo's `issues_repo`; the
  owner lists, reads and files the drafts with `emu outbox --lead REPO`, which confirms each as `emu outbox --file`
  does. No tool files.
  - **Where:** `$EMU_STATE/outbox/lead/<repo slug>/NAME.md` (mode 600, directory 700), keyed by the repo the surface
    is bound to (its main checkout from a linked worktree, D-240). Neither a session nor the lead's sandbox writes
    under `$EMU_STATE`. What was filed is recorded in `$EMU_STATE/outbox/<slug>.lead.json`, with its own lock.
  - **New issues only:** emu writes the front matter (a quoted `title`) around the lead's values. A title with a line
    break is refused before anything is composed, and the file must parse back (`ghctx.ParseDraft`) as a `create`
    draft of exactly that title and body, with no labels, `issue` or `repo`. So no value adds a key or an op.
  - **Checks, each refusing with nothing written:** an `issues_repo`; no quarantine of the repo's main checkout or of
    the bound work tree; a plain draft name the outbox does not have (a draft is never replaced, so what the owner
    read under a name is what is filed); everything the outbox's reader checks (title of 1 to 256 characters, a body,
    at most 64 KiB, no control, C1 or bidi characters); gitleaks, as for a task's prompt (a finding or a failed scan
    refuses, a missing gitleaks writes and says so); at most 20 drafts not yet filed (`workspace.MaxLeadPending`)
    and 200 files (`ghctx.MaxDrafts`, what `emu outbox` reads).
  - **Record:** the `call outbox_draft` line carries `draft` and `draft_sha256`, never the text; the server's output
    names the draft and `emu outbox --lead`.
  - **The owner's side:** `emu outbox --lead` is the repo outbox's code with the lead's drafts: listing, `--show`, the
    secret scan again, visibility, the confirmation of each draft, `--yes` only with `--sum` or `--reviewed` and the
    repo's `unattended_overrides`, and `--file` refused while the repo is quarantined. Its header says
    `outbox of the lead agent of REPO`, its commands carry `--lead`, and `--json` has `"lead": true`. A plain
    `emu outbox REPO` prints a note on stderr while the lead's outbox holds drafts not filed yet.
- **Reason:** the owner asked a lead to open issues for the friction it hit. It had no way to file or draft one, so a
  finding survived only if a task was spent writing it down. A draft is the outbox's existing shape: the owner reads
  it and files it under their login after emu's confirmation, which is where the tracker's gate already is.
  - A flag of its own, as `--task` is (D-310), keeps the lead's drafts apart from the sessions' drafts the owner
    reviews, and lets `emu outbox --lead` work for a repo that never ran a session of its own, whose own outbox read
    fails for want of a HOME.
- **Consequence:**
  - The lead can put text of its choosing, which may come from session output or an issue it read, in front of the
    owner as a proposed issue. It reaches the tracker only through the owner's confirmation; the secret scan runs at
    the write and again at `--file`.
  - Drafts stay on the host until the owner deletes them; filed ones count toward the 200 files and leave the 20
    pending. `emu rm` of the repo does not remove them.
  - The surface has eleven tools.
- **Rejected:**
  - Comment, label and close drafts: the issue asks for new issues only, and each acts on an issue someone else wrote.
  - Labels on a new draft: no part of the issue asks for them, and the owner can add them when filing.
  - Writing into the repo's own HOME outbox: the lead has no session, the HOME may not exist or may be a VM store's
    `home.tar`, and the drafts would mix with a session's.
  - Listing the lead's drafts inside the plain `emu outbox` output: that read fails for a repo with no session HOME,
    which is the common case for a repo driven by a lead.
  - A tool that files after the lead's own approval dialog: filing stays the owner's step (R8).

### No self-hosted macOS runner for a public repository; its macOS jobs stay on hosted runners (#244) {#D-560}

- **Decision:** emu does not run a GitHub Actions runner in a macOS VM for statebloom/statebloom. The repository's
  macOS jobs stay on GitHub-hosted runners, and a workflow there reruns, at most twice, a run whose job no hosted
  runner picked up. The jobs join its required check once that failure is rare.
- **Reason:** the owner does not want other people's forks or pull requests running on their machine. On a public
  repository a fork's workflow can name the self-hosted labels, so only GitHub's approval of fork runs would keep it
  off: one repository setting and one click. Hosted macOS runners are free for a public repository.
- **Consequence:**
  - docs/design/macos-runner.md stays as the record of the analysis. Nothing in it is built and its section 9 is
    not decided.
  - The hosted capacity shortage that prompted #244 remains: on 2026-12-21 and 2026-12-22 many macOS job attempts
    there were never picked up, which GitHub attributed to macOS arm64 capacity.
- **Rejected:**
  - One runner per throwaway VM (the design): the VM boundary holds the job, but the owner's condition is that
    fork code never reaches the machine.
  - A paid larger hosted runner: the standard one is free, and the shortage may pass.
- **Amended (#370):** emu's own repository has the same rerun, `.github/workflows/rerun-unacquired.yml`, for `macos`
  and for pull request runs of `release-binaries`, at most twice.
  - A run is rerun only when every job that did not pass has no runner, no steps and GitHub's "not acquired"
    annotation, and its branch still points at the run's commit. A queued job cancelled by a newer push also has no
    runner, and rerunning it would cancel the newer run.
  - Tag and manual runs of `release-binaries` publish a release, so a person reruns those.
  - **Rejected:** splitting the macOS tests over several jobs: each needs its own runner.

### `task_notify` tells the owner when a task's runner records a new state (#259) {#D-561}

- **Decision:** the policy key `task_notify` (default `false`) shows a macOS notification, through the schedule's
  `osascript` path, when a task's runner records `waiting`, `imported`, `refused` or `ended`.
  - It is a global key with a per-repo override: the repo's value wins and may turn it on or off.
  - `quiet` hours do not suppress it.
  - On Linux the file loads, and emu reports the key as unsupported: `emu policy show` marks it, and the runner's log
    says so at each event.
  - The title and body are emu's words, the validated task name and the repo directory's sanitized name. No field of
    the task's status detail, which can quote session text, is used.
  - A task the owner cancelled does not notify. A failed notification is logged and changes nothing.
- **Reason:** `emu task` returns at once, and a `waiting` task left unanswered for the waiting cap can no longer be
  sent text. `quiet` is the window in which scheduled runs do not start; a task was started on purpose, and a dropped
  notification of a waiting task would cost the answer. One `policy.toml` may serve both kinds of host, so Linux does
  not refuse the file.
- **Consequence:** only the owner's policy decides, read when the state is recorded; no flag or control-surface
  argument exists. A runner that dies and a waiting cap that passes record nothing, so neither notifies. macOS can drop
  a notification without `osascript` failing.
- **Amended (#342):** a `send --base` whose reset fails notifies that the text was not delivered and the task is still
  imported. The send had already returned success, so silence would hide the failure.

### The host keeps a copy of each session's agent transcripts, up to a limit, until the owner deletes it (#256) {#D-562}

- **Decision:** at the end of each session emu copies the transcript files of claude, codex, gemini and omp from the
  session's HOME to `$EMU_STATE/transcripts/<repo slug>/<time>-<session>/`, files 0600 and directories 0700.
  - **Source.** The VM routes read the exported `home.tar`, before the export is committed. The container route reads the
    HOME volume through a network-less helper with the volume mounted read-only.
  - **Checks.** Only regular files at the CLIs' own transcript paths are copied. Links, sparse files, absolute paths,
    `..`, repeated names and names the host cannot store are left out, named in the manifest and warned about.
    Files are made through an `os.Root` in a staging directory, which is renamed into place whole.
  - **Snapshots are written once.** A file an earlier snapshot holds at the same path with the same SHA-256 is only
    counted.
  - **Limits (owner).** 256 MiB and 10,000 files and directories a snapshot, 2 GiB and 100,000 a repo, its tasks
    included. A full archive keeps its snapshots, takes no new one, and warns at each session's end.
  - **Deletion (owner).** Only `emu transcripts rm REPO` deletes; `emu rm` says what it keeps. `emu transcripts ls`
    inspects.
  - **Killed sessions.** A VM clone's recovery is an export, so it archives. The container route marks a session before
    its tool starts (`$EMU_STATE/transcripts-pending/`). The next seed, export or HOME deletion finds the mark and
    archives first.
- **Reason:** the session record (D-104) holds no prompts. The transcripts lie in a HOME that every later session can
  write and that `emu rm --force`, the last step after a quarantine, deletes. So the account of what an agent read and
  did could be altered or lost when it was needed.
- **How this differs from D-044:** D-044 rejected full transcripts in a schedule's log. That was the terminal output of
  each tick, appended without a bound to one log the owner reads for results, where session text could pass for emu's own
  lines. These are the CLIs' own files, for sessions of every kind, in a directory of their own with a size limit. emu
  prints their names only, sanitized. A schedule's log keeps its 4 MiB a tick.
- **Consequence:**
  - Prompts, and secrets an agent read, now outlive the HOME, on a disk the owner may back up.
  - A session can delete or falsify its own transcripts before it ends; the copy shows what it left.
  - A process running as the owner can change the archive, as it can the session record.
  - A VM clone discarded before its export takes its transcripts with it, and a macOS VM `home_exclude` that covers a
    transcript directory keeps it out of the archive.
  - A CLI that moves its transcripts needs a new path in `internal/transcripts`.
- **Rejected:**
  - Evicting the oldest snapshot when full: a session that writes a lot could push out the record of an earlier one.
  - Failing the session or the export when the copy fails: the work matters more than its transcript.
  - Opening the files by path on the host, as sand does: `os.Open` follows a link the session planted.
- **Amended (#454):** a named workspace's sessions go into the archive of its repo (D-725).

### `emu task send` resumes a cancelled task, and the owner's cancel holds against a lead (#257) {#D-563}

- **Decision:** a send is accepted for an `ended` task that a cancel ended, when it has a conversation id, whatever its
  exit status. It resumes that conversation on the task's workspace, as D-280's send does.
  - **The owner's cancel.** The task's record keeps which surface cancelled it (`cancel_by`: `terminal` or `control`).
    `task_send` refuses a task cancelled at a terminal; `emu task send` at a terminal takes it, and that send ends the
    hold. The mark is the task's and not its status's, so the owner's `emu import --task` does not lift it.
  - When both cancelled a task, in either order, the cancel is the owner's. `emu task cancel` at a terminal on a task
    the lead has already cancelled stops nothing, makes the cancel the owner's and says so.
  - A cancelled task whose record names no surface, from an emu before this one, counts as the owner's.
  - Amended (#265, #271): a cancel between a send, or a start, and the record of its runner marks the task cancelled
    like any other, under the tasks lock, and that runner starts nothing. After a send it used to end the task unmarked,
    which no send takes; after a start it did nothing and the task ran.
  - **Actions.** `allowed_actions` list `send` exactly when a send from the surface that reads them would be accepted
    (`checkSendable`). So `task_status` and `emu task status` differ for a task the owner cancelled, and an `imported`
    task now lists `send`.
  - A cancelled task is still never started again under its name, and `--base` is refused for it (D-300). gemini and
    `shell` are refused as before.
- **Reason:** a lead could stop a worker on the wrong path only by losing its conversation and uncommitted work.
  D-280 left cancelled tasks out so that the owner's cancel would hold. Knowing whose cancel it was keeps that and
  lets the lead take back its own.
- **Consequence:**
  - A task cancelled before its first session printed its id cannot be resumed: it takes a task of another name.
  - A lead's cancel of a `waiting` task takes it off the waiting cap, and a send continues it at any later time. It
    holds no session, key or machine slot meanwhile.
  - The surface is the one emu was called through. A host agent that can run `emu` in a shell acts as the terminal, as
    for every verb; the lock-down profile prevents that (docs/design/host-tasks.md section 6.2).
- **Rejected:**
  - Accepting a send from either surface whoever cancelled: a lead would undo the owner's stop.
  - Letting the owner's import lift the hold: an import takes the work, and does not say that the task may go on.
  - Reading who cancelled from the session record: it is a log, and a line missing from it would lift the hold.

### A lead reads a running task's latest messages and tool calls, and claude tasks stream their events (#258) {#D-564}

- **Decision:** `emu task status --json` and `task_status` have `activity`, `{"events", "untrusted": true}`, while the
  task is `running`, and `null` otherwise. The text form prints it as a fenced `TASK ACTIVITY` block.
  - **What a lead now reads mid-run:** the messages the agent wrote, and the name and arguments of each tool call it
    started. A call's output, the agent's thinking and the prompt are left out. gemini's output is not read, so its
    `events` stay empty.
  - **Bounds:** the latest 20 events, 500 bytes of text and 64 of a tool's name each, cut before and after sanitizing
    (`sys.SanitizeLine`: the handoff note's rules, on one line). An event line over 4 MiB is skipped.
  - It decides nothing: `allowed_actions` come from the recorded state alone, as before.
  - The runner keeps the events in memory and writes them to `$EMU_STATE/activity/<task slug>.json`, at most twice a
    second, with its pid and start time, and deletes the file when the session ends. A reader takes only the file of the
    runner the task's record names, so what a killed runner left is never shown as another session's.
  - claude tasks run with `--output-format stream-json --verbose` instead of `json`. The stream ends with the same
    `result` object, so the cause (D-281) is read as before.
  - The conversation id is recorded from the first event that carries it, for claude, codex and omp, while the session
    runs. `emu task send` accepts the same states as before.
  - claude tasks still get no default `idle_timeout`, though they now stream (owner, 2026-12-22). A policy
    `idle_timeout` applies to them as before.
- **Reason:** a lead could not tell a worker on the wrong path from one doing well until its session ended. The
  events come from the session's stdout, which the runner already reads on every route, so no route needs a reader of
  its own.
- **Consequence:**
  - Session text reaches a lead earlier and more often than the handoff note did. A hostile session can write its
    messages to steer the lead, as it can its note: the text is marked, the guide says to read it as data, and no tool
    of the surface takes an action from it. Arguments can quote file content or a secret the session holds, cut at
    500 bytes.
  - A claude session a limit of emu's ended has a conversation id, which the `json` format printed only at the end, so
    `send` continues it as it does a codex or omp one (D-280).
  - A claude task's log holds every event, tool output included, as a codex or omp task's does.
- **Rejected:**
  - Reading the tail of the runner's log: one large event would push out the rest, and each reader would parse
    unbounded session text.
  - The events in the task's record: the runner would take the repo's tasks lock and rewrite the record for each write.
  - Tool output in the events: it is the largest part, the most likely to quote third-party text, and not needed to see
    what the agent is doing.
  - `--session-id` to choose claude's id: the first event gives it, as codex's and omp's do.

### Linux VM guests are to lose their network device, with ssh over vsock; the macOS guest keeps its own for now (#253) {#D-565}

- **Decision:**
  - **Linux guests (session, proxy and build VMs): adopt.** They are to run without a network device. emu's ssh reaches
    them through an owner-only Unix socket of `emu-vm`, which connects it to the guest's vsock port 22. Nothing of it is
    in emu yet: the spike's patch and scripts are in `spike/253-vsock/`, and the change is a follow-up.
  - **macOS guest: reject for now.** It keeps its NIC, the vm-pf rules, the lease and the neighbour check.
- **Reason:**
  - **Linux.** A session and its proxy VM, both without a NIC, ran a tool, reached `github.com` through the proxy and
    were imported. The Docker, verify, killed-session and proxy VM recovery tests passed too. The guest has no route
    out, which no longer depends on rules that must be loaded and watched. Neither the agent nor root in the guest
    reached the host or another VM over vsock.
  - **macOS.** The build and the simulator's unit tests passed without a NIC, but:
    - the guest's kernel (27.2.1) faulted through the vsock device. A guest without the device cannot reach that
      fault. Details are withheld until reported to Apple;
    - macOS drops its proxy settings without a primary network, so `URLSession` reports the guest as offline. A fake
      network inside the guest repaired that, but it is an undocumented setup that every macOS update could break;
    - launchd cannot listen on vsock, so the guest needs a relay daemon of emu's own;
    - no UI test completed, with a NIC or without, so nothing is known about them.
- **Cost (measured, `docs/measurements/vsock-transport.md`):** one ssh stream carried 385 MiB/s out of a guest and 357
  MiB/s in, against 597 and 480 with a NIC. A 36 MB cached download took 0.127 s against 0.157 s. A 237 MB internet
  download showed no difference, as the internet connection set its pace.
- **What the Linux change has to hold:**
  - `emu-vm` hands ssh the connected descriptor (`ProxyUseFdpass`) and keeps its own copy until ssh has it. Closing it
    earlier lost connections. The dial is retried: the framework refused one connection in 600 to a macOS guest.
  - The guest's sshd listens through a unit of emu's own, which needs the guest filter's unit, as `ssh.service` does.
    `systemd-ssh-generator` stays masked. That changes the Linux image, so it needs a release of the image and a new
    golden.
  - The socket names the VM, so the lease, the neighbour check and the wait for vmnet's bridge go for these guests. The
    session identity and the per-boot host key stay.
  - The self-check has to fail when a Linux guest has an interface that leads out.
  - The image's filter stays as a second layer until the change has run for a while.
- **Consequence:**
  - `emu vm install`, `vm-pf` and its sudoers rule stay while the macOS route needs them. A host that runs only Linux
    VMs will not need them once the change is built.
  - Linux guests will no longer share a bridge with other guests, and vm-pf will not be loaded for them, so it will
    not affect other vmnet guests while only Linux VMs run.
- **Revisit macOS when** a guest macOS no longer has that kernel fault, and a real app's UI tests have run in a guest
  without a NIC.
- **Not verified:** the comparison runs had no vm-pf rules loaded, as the spike used no sudo. A guest newer than macOS
  27.2.1 was not tried.
- **Rejected:** copying the bytes through `emu-vm`, as #253 proposed: handing over the descriptor needs no copy.
- **Amended (#266):** built for the Linux guests (docs/design/vm-driver.md 5.9). `emu-vm run --ssh-socket` serves the
  socket, and `emu-vm ssh-connect` is ssh's ProxyCommand, so both ends of the handover are in one binary.
  - **Old bundles are refused.** An image from before answers ssh only on a NIC, so keeping it would
    keep the NIC, its pf rules and its lease as a second route. `emu vm golden linux` writes the file `SSHOverVsock`
    into a bundle whose image has the vsock unit; clones carry it, and emu boots no Linux bundle without it. The
    refusal names `emu vm golden linux`, or `emu vm proxy stop` for a proxy VM left running. The proxy VM's bundle is
    made again from the new golden. A killed session's clone from before is kept, and only the older emu can export it.
  - **The filter is tighter.** It lets nothing over a network device, where it allowed the host's ssh and DHCP. The
    self-check, and the proxy VM's setup, fail on any interface with a device behind it or a default route.
  - **`ssh.service` and `ssh.socket` are masked**, so nothing in the guest's image listens for ssh on TCP, its loopback
    included.
  - **vm-pf is loaded and unloaded by macOS VMs alone**, and a host that runs only Linux VMs needs no `emu vm install`.
    `vm-pf` itself is unchanged, so an installed copy needs no reinstall.
  - **Slots have no MACs** for Linux and proxy VMs; the start line has none for a Linux bundle, and its format is
    `emu-vm-start-line/4`.
  - **Verified** (2026-12-22, macOS 27.3.1, an image built with `just linux-image`): `emu build base` in a build VM; an
    `emu run shell` session that got 200 from `github.com` through the proxy VM, had no network device and was
    imported; the image's `guest.sh check`; the integration tests for a session, verify, Docker, a killed session's
    recovery, a held key, an MCP gateway, the memory cap, and the proxy VM's egress, crash, hang and idle stop. An older
    image and a golden without `SSHOverVsock` were refused.
  - **Not verified:** a proxy VM or a killed session's clone left by an older emu (unit tests only), and a pull of a
    published image with these sources, as none is released yet.

### Adopt Apple's guest provisioning for the base image's Setup Assistant step (#254) {#D-566}

- **Decision:** `emu vm golden create` runs with no window and no typing on a macOS 27 host with a macOS 27 guest.
  - **The account.** The first boot after the install starts with `VZMacGuestProvisioningOptions` (macOS 27): account
    `admin`, a random 128-bit password, Remote Login on, no automatic login. Setup Assistant makes the account itself.
  - **The host key.** One connection to port 22, whose answer is not trusted, makes sshd create its keys. emu then
    makes an APFS clone of the running VM's `Disk.img`, attaches it read-only as the user, reads
    `/private/etc/ssh/ssh_host_ed25519_key.pub` from the Data volume and pins it. The password is sent only after that.
  - **The rest.** `admin-setup.sh` runs over ssh, with `sudo` and the password. It installs emu's key and the
    sudoers rule and replaces the password with one nobody keeps.
- **Observed** (the spike's scripts, `spike/254-guest-provisioning` in the git history before #268;
  host and guest 27.3.1, build 26C91, 4 CPUs, 8 GB, 1-minute load 2 to 6):
  - Two runs from a pristine install passed, 38 s and 40 s from first boot to clean shutdown. The install took 192 s.
  - The key on the disk was the one the guest reported from `/etc/ssh`. No host step used root.
  - `/etc/sudoers.d/emu-admin` and the host key are owned by 0:0, as is `.AppleSetupDone`. Nothing is written offline,
    so no file has a wrong owner.
  - `admin` holds the SecureToken, as the account made by hand does, and the first password no longer logs in.
  - A clone answered ssh to the admin key under the pin and passed the account, sshd, login, pf and `admin-lock` steps
    of `provision.sh`. After a reboot `agent` was on the desktop with `testmanagerd` and no Setup Assistant.
- **Not checked:** `emu vm golden provision` of such a base under the vm-pf rules, another
  27.x release, and the disk attach from a process with other privacy (TCC) grants than the spike's terminal.
- **What a new macOS release would break:**
  - The provisioning options are a public API, so a new Setup Assistant screen should be Apple's to handle
    [INFERENCE]. Apple says a guest before macOS 27 ignores them, as does one already set up. The sign is that ssh
    never answers: the boot needs a time limit and an error that names the manual step.
  - The host key step depends on undocumented layout: sshd's key path, its creation at the first connection, a Data
    volume the host can mount without a password, and the output of `hdiutil` (whose `attach` options already print a
    deprecation warning on 27.3.1) and `diskutil`. A host older than the guest may not mount its APFS volume. Each
    of these fails with no key and so no pin; none falls back to trusting the network.
  - `admin-setup.sh` depends on `dscl . -passwd`, as before.
- **Amended (#268):** `golden create` uses it.
  - **When.** `emu-vm can-provision BUNDLE` answers `yes` or `no: REASON` from its own build, the host's macOS and the
    guest's, which `emu-vm install` records in the bundle. After a no, emu prints the reason and takes the manual step.
    `--manual` chooses that step.
  - **A failure does not fall back by itself.** It is an error that names `--manual`. The setup runs on a clone of the
    installed macOS, because macOS takes the account on its first boot only: the unbooted install stays for the next
    try. The boot has 10 minutes to answer ssh, and the key 2 more to reach the disk.
  - **The build.** The code is compiled only when the SDK's Virtualization module has version 260 or higher (308 in the
    27.3 SDK, 259 in 26.5). The Swift version does not say which SDK is used.
  - **The password.** emu makes it, and gives it to `emu-vm` and to `admin-setup.sh --password-stdin` on standard input.
    ssh gets it from an `SSH_ASKPASS` program that reads a named pipe. On the host it is in no argument, environment
    variable, file or log. In the guest `dscl` still takes it as an argument, as in the manual step.
  - **The pins of the goldens in use** (`known_hosts`, `admin-user`, `guest-macos`) are replaced only once the new guest
    has shut down cleanly.
  - **Observed** (2026-12-22, host and guest 27.3.1, build 26C91, 4 CPUs, 8 GB):
    - `golden create IPSW` made a base from nothing in 247 s: install 212 s, then 32 s from first boot to clean
      shutdown, with standard input closed. A listing of the host's windows, taken throughout, showed none of `emu-vm`'s.
    - No 32-digit hex string was in the arguments or environment of emu's processes in that run, sampled every 0.3 s.
    - An earlier run read the wrong field of `ssh-keyscan`'s output, matched no key and stopped before sending the
      password. The next run used the kept install.
    - All 22 steps of `golden provision` passed on that base, the golden checks included: Xcode 27C47, the iOS 27.2
      runtime, bash and git-lfs. That build had vm-pf's rules and the neighbour check taken out, because the run could
      not use sudo. The unchanged build got as far as its first `sudo -n vm-pf up`.
    - `emu-vm`'s sources, compiled against the macOS 26.5 SDK, answer `no`. Without the version check they do not
      compile.
- **Rejected:**
  - Lume's offline patch (`MacOSOfflineSetupPatcher.swift`). It writes the account record, group membership, launchd's
    override list and preferences into the Data volume, all private formats, and its preset is for macOS 26. It sets no
    owner offline; it runs `chown` on two marker files later, over ssh. Its account is `lume` with password `lume`.
  - Writing a host key made on the host into the guest's disk: it needs a writable mount and a root-owned file.
  - Pinning the key `ssh-keyscan` prints: that is trust on first use over the network.
  - Calling the API by name through the Objective-C runtime, so that a build with an older SDK has it (#268): the compiler
    would check none of it.
- **Amended (#399):** releases are built with the macOS 27 SDK.
  - `release-binaries.yml` builds on GitHub's `xcode-27` runner (macOS 27, Xcode 27.1 by default) and fails unless
    `emu-vm can-provision` prints `yes`, so releases after v0.6.1 can do this. v0.6.1 and earlier were built on
    `macos-latest`, whose SDKs went up to 26.5, and cannot.
  - The workflow also fails when a macOS binary's minimum macOS moves: 14.0 for the Swift tools, and 13.0 for the Go
    binaries, which the Go toolchain sets.
  - `macos.yml` runs on `macos-latest` and `xcode-27`, so both sides of the SDK check are compiled and tested. The
    check `macos`, which branch protection requires, stays the `macos-latest` one.
- **Amended (#391):** an interrupted manual step finishes without the owner once the password is replaced.
  - Before it replaces the password, `admin-setup.sh` run by hand names the admin in the share and waits up to 30 s for
    emu to answer. emu answers only after it wrote the name and the guest's host key into the partial base. So the
    password is never replaced while emu cannot log in later, even if emu has died. `--password-stdin` waits for nothing.
  - A rerun logs in with that record and reads `/etc/emu/admin-password-replaced`. Where it names the admin, the run
    finishes. Where it does not, the owner still knows the password and gets the manual step again.
  - The record is in the partial base. The pins in the keys directory serve the goldens in use until the new base is done.
  - **Rejected:** going on without emu's answer. The password prompt usually gives emu enough time to read the name. A
    miss leaves a guest that only a new install replaces.
- **Amended (#398):** with `--ui-automation on` the account also logs in to the desktop automatically, once (D-579).
- **Amended (#525, owner):** on a pull request `macos-27` runs only when a changed file can behave differently under the
  macOS 27 SDK: `vm/**`, `internal/driver/vm/**`, `justfile` and `.github/workflows/**` (`ci/changes/macos-27.sh`). A
  push to `main` always runs it.
  - **Reason:** the `xcode-27` runner is scarce. A pull request waited over 45 minutes for it after `macos` had passed.
  - **Consequence:** a macOS 27 failure outside those paths shows on `main`, after the merge.

### `emu down --purge` deletes a named instance's Docker objects, and only what is provably its own (#278) {#D-567}

- **Decision (owner):** `EMU_INSTANCE=NAME emu down --purge` lists the instance's containers, networks, volumes and
  images and asks. It refuses the default instance and a live session, and keeps volumes holding unimported work.
  - **Reason:** nothing removed what a named instance (D-187) left on the Docker daemon.
- **Decision (implementer):** a container, network or volume is the instance's when its compose project is `emu-NAME` and
  its name starts with `emu-NAME-`, or, with no compose project, when its label `emu.instance.name` is `NAME`. Both are
  compared whole, so `w11` never matches `w110`. An image is the instance's by its name, `emu-NAME.*`, or the label.
  - **Reason:** compose's objects lack emu's label. A container inherits its image's labels, and instances share images,
    so a proxy of `w110` can carry `w11`'s label: the project decides first. Pulled images have no instance label.
  - **Rejected:** the name prefix alone for containers, networks and volumes. `emu-ws-<slug>` is the default instance's
    workspace and also starts like an object of an instance called `ws`; `emu-linux-runner-work` is nobody's of emu's.
- **Decision (implementer):** images are removed by name, never by id, and nothing but the proxy stack is forced.
  - **Reason:** instances share image ids. Docker's own refusal to remove what is in use then covers a session that
    starts in the last moment.
  - **Consequence:** an image with the label under another instance's name, the default's included, stays and is named.
- **Decision (implementer):** live means a container of the instance outside the proxy stack that has not ended, a session
  network `CountLive` counts, a VM, or a held workspace lock. Purge holds the proxy lock and every workspace lock while
  it asks, and looks for live sessions again after the answer.
  - **Consequence:** a killed session's network refuses the purge until `emu reap` would remove it.
- **Decision (implementer):** work that cannot be measured counts as unimported, and a quarantined workspace stays too. A
  kept workspace keeps its HOME and the session image, without which its work can never be measured again. Work is
  measured on the container route's driver on macOS as well, where that route no longer runs (D-512).
- **Decision (implementer):** no `--force`. The refusal without a terminal names the same command, to run at one.
  - **Rejected:** `--force` as `emu rm` has it: a script or a lead agent could then delete an instance unseen.
- **Decision (implementer):** the instance's directories are named, never deleted: they hold VM workspaces, transcripts
  and records, and `EMU_STATE` may point anywhere. Purge does not ask for the instance's ports and pools
  (`proxy.CheckInstance`), which it does not use and which may no longer be known.

### A repository nested in the workspace is not exported, and its workspace is not deleted without `--force` (#283) {#D-568}

- **Decision (implementer):** export leaves an untracked git repository inside a work tree out and names it. A gitlink
  the session committed stays. The status probe counts both, and `rm`, `gc` and `--fresh` need `--force` while one is
  there. `emu rm --archive` does not save it.
  - **Reason:** `git add -A` fails on one without a commit and records only a commit id for one with commits, so the
    only copy of its files could be deleted. Refusing the deletion loses nothing.
  - **Rejected:** importing it as plain files or bundling its history: a feature that needs its own import checks.
  - **Rejected:** an exclude-file pattern: a `!` rule of the repo's `.gitignore` outranks it.
- **Amended (#471):** a submodule the host seeded, untouched by the session, does not count (D-732).

### emu ignores the variables that tie git to one repository (#311) {#D-569}

- **Decision (implementer):** `emu` unsets `GIT_DIR`, `GIT_WORK_TREE` and the other repository variables of `git
  rev-parse --local-env-vars` but its `GIT_CONFIG*` ones, and `GIT_NAMESPACE`, before it runs any git, without a
  message. git's configuration variables and `GIT_SSH_COMMAND` stay.
  - **Reason:** they outrank `-C`, so emu read the wrong repository, and `git init --bare` set `core.bare` in the
    owner's. emu names several repositories in one command, so it cannot honour them.
  - **Consequence:** a user with a separate git directory passes a path git can resolve by itself.
  - **Rejected:** a note: it would appear on every run from an alias.

### Blocking rules compare names as a case-insensitive macOS volume does {#D-570}

- **Decision (implementer):** the built-in rules, `block_paths`, `context`, the CI configuration paths (`ci_paths`
  included) and the depth of an executable path match a name as committed or folded (`foldpath.Fold`): ASCII lower-cased,
  the 13 code points below written out, invisible characters dropped, and every run of other characters, composed or
  decomposed accents included, reduced to one U+FFFD. `accept_risky_paths` keeps simple case folding. Reports show the
  committed bytes.
  - The table: U+00DF and U+1E9E `ss`, U+017F `s`, U+037E `;`, U+1FEF `` ` ``, U+212A `k`, U+FB00 `ff`, U+FB01 `fi`,
    U+FB02 `fl`, U+FB03 `ffi`, U+FB04 `ffl`, U+FB05 and U+FB06 `st`.
  - **How it was found:** every code point outside ASCII was looked up on APFS against files named with each printable
    ASCII character, each pair of letters, `ffi` and `ffl`. Exactly these match an ASCII name.
  - **Consequence:** two different non-ASCII spellings can compare equal, so an entry `café` also blocks `cafö`. Only
    entries with non-ASCII letters are affected, and the error is on the side of blocking. The comparison does not
    depend on the host's OS or `core.ignorecase`.
  - **Rejected:** a Unicode normalization dependency.

### The key forwarder forwards the tool-provenance beta (amends D-026) {#D-571}

- **Decision (owner):** `tool-provenance-2026-10-26` is on the Claude route's built-in `anthropic-beta` list.
  - **Reason:** omp 19.8.10 sends it on every turn, so each request was refused. Claude Code sends it on ordinary
    subscription calls since 2.1.318, so it is not only Claude Code Remote's, as D-026 assumed.
  - **What it adds:** an `ownership_metadata` label on a tool definition (`verified: false`, `owner: "mcp"`, an optional
    `server_url`). The tool stays client-run; `mcp_servers` and provider-side tool types stay refused.
  - **Accepted risk:** Anthropic documents neither the beta nor the label. That the API never contacts `server_url`
    is inferred from the client, and Claude Code can tell Anthropic an MCP server's address through it. omp 19.8.10
    sends the header without the label.
  - **Rejected:** `allow_betas` per repo, which every repo running a newer omp would need.

### vm_tools builds Go commands, and pip tools use the tool set's Python {#D-572}

- **Decision (owner):** `vm_tools` takes `kind = "go"`: a package path at a module tag, built in the guest with the
  tool set's `go` as `_emu-build`. A `pip` tool's venv is made with the `python3` an archive entry provides.
  - **Reason:** `mcp-language-server` publishes source only. semgrep's `mcp` command needs the Pro Engine in 1.136.0,
    the last release for the guest's Python 3.9; current releases need 3.10 or later.
  - **Consequence:** every `pip` tool moves to the tool set's Python. A `go` tool has no version probe by default:
    `go install` builds the version asked for, checked against the Go checksum database.
  - **Rejected:** hosting prebuilt binaries as archives: a rebuild and upload per version.

### One output style: the kind of a line is its prefix, coloured on a terminal (amends D-080) {#D-573}

- **Decision (owner):** emu's messages follow [the output style guide](docs/reference/output-style.md).
  - A line starts with its kind: `==>`, `note:`, `warning:` or `error:`. `emu:` (or a helper's name) comes first only
    where the line lands inside other output.
  - A command to run is on its own `try:` line.
  - On a terminal the prefixes are coloured; `NO_COLOR` and `TERM=dumb` turn it off.
  - A normal run prints nothing expected that needs no action: ssh's closing line, emu-vm's two lines about emu's own
    stop and tar's socket warnings are gone (the export removes sockets from the guest first).
  - The outbox question has the issue and its title above it and keeps the body's line count (D-080).
  - The handoff note is shown with a blank line under each heading; its `--json` text is as the agent wrote it.
- **Reason:** the same kind of line was written as `emu:`, `note:` or `==> note:`, and expected noise read as failure.
- **Consequence:** `internal/sys/style_test.go` fails on a prefix written by hand.
- **Rejected:**
  - `emu:` on every line: noisier, and it would change the `error:` form host agents read (D-065).
  - Converting the session end only: two styles until the rest followed.

### A task defaults to the lead's tool, and a lead starts only where a task can authenticate (amends D-154, D-270) {#D-574}

- **Decision (owner):** where the policy names no `tool`, a task started through `emu lead TOOL` runs `TOOL`. A policy
  `tool` still wins. `emu task start` and `emu host serve` have no lead and need the policy tool as before.
  - `emu lead` and `emu doctor --task` require a credential for the default tool (a shared login or an env file key),
    unless a `task_tools` tool can start instead, which makes it a note.
  - Each lead tool serves its own socket, `<repo slug>.<tool>.sock`, and its sandbox reaches no other.
- **Reason:** emu cannot know which agent a user prefers, and refusing `emu lead omp` until the policy says `omp` asked
  for what the command already said. A lead exists to run workers, so starting one that cannot is worse than refusing.
  The owner types the lead's tool, so no caller gains a choice (D-154). An env file that cannot be read counts as holding
  a key.
- **Rejected:**
  - A global `tool` line in `emu policy init`: it picks a tool for users who prefer another.
  - The tool read from the MCP client's `initialize`: the confined agent can write that itself.
  - One socket per repo with the first lead's tool: a second lead's tasks would run the wrong tool.
  - A note instead of a refusal for a missing credential: the first `task_start` fails after the lead has planned.

### An image extension names the hosts its build alone may reach (amends D-512) {#D-575}

- **Decision (owner):** an extension's optional `build-hosts` file adds those hosts to the build VM's slot for that
  extension's build. The next build's list replaces them. No session gets them. A registry host is refused (D-117).
- **Reason:** builds used the host's network while macOS built in Docker. The build VM has only the dev lists, so the
  `web-test` template stopped building: PostgreSQL's apt repository and the Google Storage host that
  `cdn.playwright.dev` redirects to were refused.
- **Rejected:**
  - The hosts in `allow_dev`: every dev session reaches them, and Google Storage accepts uploads.
  - The hosts on every build VM's slot, as the Debian archive is: a host one extension needs would open to all.

### emu lead offers a profile's missing login, and starts nothing without one {#D-576}

- **Decision (owner):** when a codex or omp profile has no login, `emu lead` asks to run it, and without one the tool
  does not start.
  - The check runs under srt. It counts a login as missing only when the tool says so; any other failure is a note.
  - The login runs outside the sandbox, from an empty directory. The profile's `*.db*` files, which the sandboxed
    tool can write, are first moved out of the agent directory.
  - An omp profile that may use another provider is not checked.
- **Reason:** the command was printed just before the tool drew over the screen, so the owner did not see it, and a lead
  with no model can do nothing.
- **Rejected:**
  - Checking outside the sandbox: a session could plant what the unconfined tool then reads or runs.
  - Copying the owner's login into the profile: the sandboxed tool would hold it (D-025).

### An epic is read when a trusted author wrote each sub-issue, and blockers are shown by number (amends D-524, D-558) {#D-577}

- **Decision (owner, in #385 and #386; implementer on the repository check):** an issue with sub-issues is no longer
  refused outright. Each sub-issue must be by an `OWNER`, `MEMBER` or `COLLABORATOR` and in the tracker itself. This
  holds for `issue_read` and for a task's issues on a public tracker.
  - One `gh api graphql` call per issue reads the sub-issues with their authors, and the blockers. The titles rendered
    are the ones that answer attributed.
  - A failed call, or fewer sub-issues than GitHub counts, refuses where the author rule applies. Elsewhere the issue is
    staged with its blockers `unknown`.
  - A blocker is a number and a state, never a title, so it needs no author.
- **Reason:** a lead asked to work through an epic could not read it, although members wrote all of it.
- **Rejected:**
  - Trusting the association alone: GitHub states it for the repository that holds the sub-issue, so an outsider is the
    owner of one in a repository of their own.
  - Hiding only the untrusted titles: the lead would plan from an epic with holes in it.
  - Dropping the titles of all sub-issues: the lead then needs one call per sub-issue to plan.

### emu lead offers the repo's origin as its tracker, once (amends D-522) {#D-578}

- **Decision (owner, in #388; implementer on asking once):** when the policy names no `issues_repo` and `origin` is on
  `gh_host`, `emu lead` shows the line and the file and asks to add it. A no is recorded in `$EMU_STATE/host` and not
  asked again. Without a terminal nothing is asked.
- **Reason:** an owner who hands over issue numbers and leaves finds out afterwards that the lead could not read them.
- **Rejected:**
  - Using `origin` unasked: the repo would choose the tracker, which only the policy file does.
  - Asking at each launch: some repos keep their issues elsewhere.

### macOS UI tests are allowed when the base image is made, by one approval in its window {#D-579}

- **Decision (owner, in #390):** `emu vm golden create --ui-automation on|off`, off by default. `on` takes the manual
  step, where the owner approves macOS's dialog before `admin-setup.sh` replaces the admin's password.
  - Provisioning asks the booted base for its state and records the answer. `emu vm doctor` checks it.
  - After a base with `on`, the next `create` needs the flag.
  - Such a golden runs `caffeinate` from boot. After 30 minutes without input the desktop was locked and the UI test
    could not activate its app; with the display kept awake it passed.
- **Reason:** from macOS 27.3 `automationmodetool` takes no password on standard input, only a dialog an administrator
  answers on the desktop. The admin's password exists only while the base is made (#348). The setting survives the
  clone's new machine identifier.
- **Rejected:**
  - A policy key: only a new base can change the state, so the policy and the image could disagree.
  - A `[repo]` key: all repos share one golden, so it would isolate nothing.
  - Creating the tool's approval file as root, or loosening its authorization right: both forge an approval that Apple
    has just made stricter, in places it does not document.
  - On for every golden: it forces the manual step on everyone (against D-566).
- **Amended (#398):** `on` needs nobody at the Mac where D-566's conditions hold. With `--manual`, or without them, the
  owner approves the dialog as before.
  - **How.** macOS logs the temporary admin in to the desktop (`logsInAutomatically`). `admin-setup.sh` runs Apple's
    tool in that session (`launchctl asuser`) before it replaces the password. macOS takes the login as the
    administrator's approval, and no dialog opens. The script then ends the automatic login, deletes `/etc/kcpassword`,
    and checks both and that the old password is refused.
  - **Why it works.** authd logs `Validating shared credential admin (501) for default`. The right the tool asks for,
    `authenticate-admin-nonshared`, is the name of a rule and not of a right, so authd falls back to its default rule.
    That rule accepts a password given in the same login session up to 300 s earlier. The first request used it up.
  - **Observed** (2026-12-25, host and guest 27.3.1, build 26C91, 4 CPUs, 8 GB):
    - In 9 of 9 first boots of an installed macOS the tool was accepted with no dialog, 20 to 110 s after boot.
      The account was logged in 20 to 25 s after boot, and no Setup Assistant screen covered its desktop.
    - `golden create --ui-automation on IPSW` took 235 s with standard input closed. The setup after the install
      took 46 to 53 s. No 32-digit hex string of emu's was in a process's arguments or environment, sampled 669 times.
    - `golden provision` passed on that base, and `vm/host/proof/ui-automation` passed in sessions of the golden, at
      once and after 1800 s without input.
    - Before the desktop is up the tool fails at once ("session has no ui access"), also when started over plain ssh.
      Neither uses the login up, so the script tries again each second.
    - With the login used up, the tool waited in its dialog. The script stopped it after 120 s, the dialog closed, and
      the password was unchanged.
  - **What a new macOS release would break:** the fallback to the default rule looks like an oversight that Apple may
    correct [INFERENCE]. The tool then asks every time, and `golden create` fails with an error that names `--manual`.
  - **Rejected:** typing the password into the dialog through the VM's keyboard. It worked in the trial, with key events
    given to a `VZVirtualMachineView` in a window that was never shown: 7 of 7 times when the dialog's process was the
    front app in the guest. Once the dialog had opened during the login, Finder was in front and took the password. It
    needs an AppKit run loop in `emu-vm`, a check of the guest's front app and a key map, for a dialog that 27.3.1 does
    not open here.

### emu vm open is a confined VM a person drives, with no repo and no record {#D-590}

- **Decision (owner and orchestrator, in #383):** `emu vm open` boots a throwaway clone of the newest golden in a window.
  - The network is a `dev` session's of the `shell` class, through the proxy VM, with the run's `--allow-host` hosts on
    its slot, checked as a `[repo]` table's `allow_dev`. vm-pf is loaded and watched as for a session.
  - `--admin` makes `agent` an administrator of the clone with a one-time password, printed on a terminal and sent to
    the guest on standard input. Without it the guest is as a session's.
  - `--share` is one read-only host directory.
  - It takes a session VM slot. It is no session in the record, where only its `slot` line shows (D-188, #403), and has no
    workspace, so `emu ls` and `emu import` never meet it.
  - Closing the window, a signal, the guest's shutdown, the timeout and the disk floor end it. A tunnel that goes while
    the VM still runs a minute later is lost egress, which also covers a guest restart.
- **Reason:** testing by hand needed a VM, and a VM started outside emu has no network while an emu macOS VM runs:
  vm-pf drops direct traffic from every NAT guest then.
- **Rejected:**
  - An open proxy listener or direct NAT: a second egress policy to keep safe.
  - Administrator by default: the common use needs no change to the guest.
  - A read-write share: the guest would write to the host outside `emu import`'s review.
  - Opening the tunnel again after a guest restart: a second path through the confinement for a rare case.

### The machine cap counts tasks and schedule ticks; VM slots and `linux_vm_mem` limit VMs (#434; D-127 and D-136 amended) {#D-600}

- **Decision (owner):** `machine_cap` counts the task runners and schedule ticks that hold a machine slot, and nothing
  else. The default stays 2.
- **Reason:** with the default cap, two interactive VM sessions refused every task and skipped every tick on a host with
  room for them. The VM slots and the Linux VMs' memory cap already limit how many VMs run, over every instance.
- **Consequence:** unattended work may take a VM slot or memory that the next interactive session then waits for.
- **Rejected:** keeping one count over tasks, ticks and VMs, with a default derived from the host's memory and cores: an
  interactive session would still refuse unattended work on a host with room.

### A VM start is refused at the critical memory pressure level and warned about at the warning level (#437; D-402 amended) {#D-601}

- **Decision (owner):** a VM that has taken its slot keeps it only when `kern.memorystatus_vm_pressure_level` is below
  critical.
  - At the critical level the start is refused, naming memory pressure, or with `--wait` queued. At the warning level it
    warns and goes on.
  - A reading that fails is a warning and refuses nothing.
  - A `linux_vm_mem` above the host's memory is a warning naming both sizes, in `emu vm doctor` and at a Linux VM
    session's start.
- **Decision (implementer):** the check covers every VM but the proxy VM. A running session has no network without its
  proxy VM, so that one starts at any level.
- **Reason:** `linux_vm_mem` is arithmetic over emu's own Linux VMs. It sees neither the macOS VMs nor Docker Desktop or
  other programs. The kernel's level covers the whole host.
- **Consequence:** the check comes after the session's proxy VM is up, so a start refused for memory pressure may have
  booted the proxy VM. That one stops after 10 idle minutes.
- **Rejected:**
  - Refusing at the warning level: a busy workstation is often there, and it would block work that fits.
  - A warning alone: it never prevents an overload.
  - Refusing a `linux_vm_mem` above the host's memory in the policy: every command that reads the policy would fail.
- **Amended (#433):** the key is `vm_mem`, and a macOS VM session's start warns too (D-650).

### A session's start reserves 4 GiB of disk for each live session and itself (#440; D-015 and D-127 amended) {#D-602}

- **Decision (owner):** both routes require `--min-free` plus 4 GiB for each live session and 4 GiB for the new one. The
  refusal names the free space, the floor and the live sessions. Running sessions keep the floor alone.
- **Decision (implementer):**
  - The live sessions are what each route already counts before it restarts the proxy: `CountLive`, the session networks
    that are not abandoned, and `LiveSessions`, the VM bundles whose lock is held. There is no new state.
  - On the VM routes both `vm_dir`'s and the state directory's volumes must hold it, as both had to hold the floor.
  - A verify run and a build VM check the floor alone, as before.
- **Reason:** a session could start just above the floor, and its next writes ended every session on that disk. Session
  clones grew by 0.7 to 3.4 GiB in the measured runs (docs/linux-vm-load.md), so 4 GiB covers one of them.
- **Consequence:**
  - A session that has written its 4 GiB still counts for 4 more.
  - Two starts at the same moment do not see each other, and sessions of another emu instance are not counted. The floor
    still catches both.
- **Rejected:** a quota for each clone: it contains a runaway write, at a much higher cost, and reopens D-127.

### `emu ls` and `task_info` show the use of every limit, from one reading (#441; D-557 amended) {#D-603}

- **Decision (owner):** `emu ls` and its JSON get a capacity block: `machine_cap`, the macOS and Linux VM slots, the GiB
  under `linux_vm_mem` with the proxy VMs', free disk against `min_free`, and each holder with its size. `task_info`
  returns the same totals. `emu.Capacity` computes both.
- **Decision (implementer):**
  - The slots are read as D-557 reads the machine cap's: a shared lock on each file, dropped at once, and no file made.
  - A macOS VM's holder line records its memory too, as a Linux VM's does.
  - `task_info` leaves the holders out: their lines name other repos' workspaces.
  - On a Linux host the disk is asked of the running proxy container alone. A report starts no helper container.
- **Reason:** a user learned the VM memory total and its holders only from a refusal, and a lead could not tell how many
  more sessions would start.
- **Rejected:** a new `emu capacity` command: users already run `emu ls`.
- **Amended (#433):** the memory line and JSON field are `vm_mem` and count the macOS VMs (D-650).
- **Amended (#439):** on a Linux host `container_mem` gives the use of the containers' memory budget (D-652).

### The clone records the tags the host sent, and export leaves those out (#470) {#D-610}

- **Decision (implementer):** seed writes `.git/emu-host-tags` in the clone, one `<object> <refname>` line per seeded
  tag, and sync adds the lines of its bundle.
  - Export and the status probe skip a tag whose current value is a line of the file. Every other tag is the agent's.
  - Sync moves a tag only when its current value is a line of the file. It keeps the agent's tags and names them.
  - `emu-verify` gives its clone the tags of the file, as the import's run gets the host's.
- **Reason:** a tag on the base's history, or on a commit only a sync brought, is on no branch of the clone, which is
  export's test for work only a tag holds. The host may have dropped the tag or its commit since, so the host's refs at
  export time don't tell either.
- **Consequence:** the file is the agent's to edit. An edit only decides which of the clone's tags come back, which the
  agent decides anyway. A workspace seeded before this has no file until its next sync, and no host tags.
- **Rejected:** skipping tags that `refs/host/*` or `refs/remotes/origin/*` reach (a sync of rewritten history leaves
  old tags that nothing reaches, and an agent's tag on a host commit would stop exporting); a second copy of each tag
  under another ref prefix (every `git log --decorate` in the session would show both).

### A host credential needs its paths and a repo that lists it (#447) {#D-620}

- **Decision (owner):** a `[credential.NAME]` table without `paths` is a policy error that names the key. A repo's dev
  sessions get only the tables its `credentials` key lists, and none without the key.
  - `emu policy show` prints the `credentials` line to add when the file declares a credential and the repo has no key.
  - `credential_paths` without `credentials` has no effect and is no error.
- **Reason:** the forwarder limits methods and paths, and the token's account is outside its control. With both
  defaults one declared token served every repo's dev sessions on every path of its host.
- **Consequence:** each repo that uses a credential needs one more line of policy. This reverses D-116's rejection of a
  per-repo opt-in.
- **Rejected:** an error for a declared credential that no repo lists, or for `credential_paths` without the key: a
  fault in the policy file stops the runs of every repo.

### `cli_match = "keep"` stops the check of the host's agent CLI version (#458) {#D-621}

- **Decision (owner):** the global policy key `cli_match` is `"ask"` (the default) or `"keep"`. With `keep` an attended
  `emu run` skips the host probe, the prompt and the warning.
  - The prompt's fourth answer writes the key, with the edit that `emu denied --allow` uses. When the file cannot be
    edited, emu prints the line to add and the session starts.
  - The store's notices and the offer to rebuild an artifact behind the active pins stay: they are about emu's own
    pins and overrides.
- **Reason:** "stop asking" is stored per host version (D-556), so the question returns with the next update of a CLI
  that updates itself.
- **Rejected:** a value that always matches. It would start long builds of versions emu has not tested.

### The advanced commands keep their names and are listed as a group (#461) {#D-622}

- **Decision (owner):** `lead`, `host`, `task`, `mcp`, `schedule` and `outbox` keep their names. `emu help all`, the zsh
  and fish completions and docs/reference/commands.md list them as "advanced", apart from the other commands.
  - `advanced` in the command table (`internal/cli/command_table.go`) marks them. `TestAdvancedCommandsAreGrouped`
    checks the listing and the page against it.
- **Reason:** a new user sees which commands the run, import, review and land loop needs, and no script breaks.
- **Consequence:** the number of top-level commands stays.
- **Rejected:** one namespace for them. It would break scripts, lead profiles, the command lines schedules store, and
  every message that names one of the commands.

### `emu verify --suggest` proposes a verify command from justfile recipe names (#467) {#D-623}

- **Decision (owner):** `emu verify --suggest [repo]` prints the `[repo]` lines for `verify = "just check"`, or `just
  test` without a `check` recipe. The "no verify command" message names it.
  - It reads the root `justfile` at HEAD from git, by recipe name only. It runs nothing from the repo.
  - It writes nothing. The owner pastes the lines.
- **Reason:** without `verify` the import has no gate (D-056), and a new user has to learn the key first. A session can
  edit the justfile, so a suggestion emu applied itself would let the judged branch pick its judge.
- **Rejected:** the `run:` steps of CI workflows. They often need services and secrets the verify run lacks.

### `task_verify_retries` sends a failed verify back to the task's agent (#469) {#D-624}

- **Decision (owner):** the repo-only key `task_verify_retries` (default 0) is how many times a task's runner resumes
  the conversation on a flagged branch, with the command, how it ended and the kept output, then imports and verifies
  again. For `emu run`, `emu import` only prints the command that resumes.
  - It stops at the limit, on a pass, when verify could not start and when a dependency fetch failed.
  - **Amended (#520):** a flag on an export snapshot (`emu-wip-export`, `emu-wip-worktree/*`, `emu-stash/*`) is not
    sent back.
- **Decision (implementer):**
  - The limit is 5, and it counts per runner: each start and each send has its own. The key needs `verify`.
  - The runner keeps its machine slot between the sessions, and the task stays `running`. A reader never sees it
    imported in between, so a waiting lead and `task_notify` hear of it once.
  - The text is not scanned by gitleaks as a sent text is (D-135). It holds the owner's command and what the branch's
    code printed in a run that holds no secret of the host.
  - The command for `emu run` holds the verify command and its status, and points at `emu-verify` for the output. A
    line the owner pastes into a shell then holds no output of the session's.
- **Reason:** the agent holds the context to fix its own failure, and before this the owner or lead had to read the
  result and write the text.
- **Consequence:** each retry costs a session and a verify run with nobody watching. Output of the verify run, which
  reaches the registry proxy and the `verify_allow` hosts, reaches an `llm` task's agent, at most 8 KiB a branch.
- **Rejected:** automatic retries for `emu run`: a larger design, and the owner is at the terminal.

### `emu-verify` starts its command with the import gate's network settings (#468) {#D-630}

- **Decision (owner):** the command of the session's `emu-verify` (D-145) starts with the registry settings of
  `driver.VerifyRegistryEnv`, the function the import gate uses, `HEX_MIRROR` and `RUSTUP_DIST_SERVER` included.
  - The web proxy variables are dropped unless the repo sets `verify_allow`.
  - `GOPROXY` loses its `direct`, which reaches GitHub in a session.
  - It stays advisory. A process can set the variables again.
  - On `llm` it says before the command that dependency installs will fail.
- **Decision (implementer):** the changes are staged beside the script as `verify-env`, made on the host by
  `driver.SessionVerifyEnv`. Without that file `emu-verify` does not start the command.
- **Reason:** a command that needs GitHub passed in a `dev` session and failed at import, so the agent learned of it only
  after the session.
- **Consequence:** with `verify_allow` the command reaches every host of the session, and with GitHub listed there a Go
  module the registry proxy lacks fails in the session and can pass at import.
- **Rejected:** the registry proxy for `llm` sessions. That is a policy choice about `llm` egress of its own.
- **Amended (#442):** the session's git and GitHub settings are dropped too, with `verify_allow` or without (D-711).

### A session's clone commits as `agent` (#448) {#D-631}

- **Decision (owner):** a seed sets `user.name` to `agent` and `user.email` to `agent@localhost`. The repo-only key
  `host_git_identity = true` seeds the host repo's values.
- **Decision (implementer):** the identity is set by the seed alone, so an existing workspace keeps its own until
  `--fresh`.
- **Reason:** the clone's configuration gave every session the owner's name and address, which it does not need.
- **Consequence:** imported commits carry the neutral author until the owner rewrites or squashes them. The history in
  the clone still names its authors.

### One question at the end of a session runs the import, the review and the landing (#452) {#D-640}

- **Decision (owner):** at a terminal, the end of a session with unimported work asks `Review and land now?`, default
  no. A yes imports, prints the diff of each ready branch and opens the confirmation window for the series.
  - The window stays the only confirmation (D-149), and `emu import` merges nothing (D-030, D-125).
  - A blocked import, a flagged verify or a dirty host tree prints its refusal and stops.
  - A no names the command for later. On a Linux host the flow ends in the refusal that prints the merge command.
- **Decision (implementer):** the command is `emu land --import`, and the question runs it.
  - The series is the one `emu land` with no `--branch` plans (D-535), the tasks' ready branches included.
  - A flagged branch of the repo's own workspace stops the flow also when its base failed too, where `emu land` would
    offer it. A task's flagged branch follows D-535.
  - The diffs are shown after the plan and before the combined verify. The window then reads the reviewed record again,
    so it says that a diff was read only when a terminal showed that commit.
  - The import ends a schedule's refused-import pause, as `emu import` does.
- **Reason:** the owner typed `emu land` after answering two questions, and a bare agent CLI needs none of it.
- **Rejected:** `emu import --land`. The import command would then merge, against D-030.

### `llm_registry` gives a repo's `llm` sessions the registry proxy (#474) {#D-641}

- **Decision (owner):** the repo-only key `llm_registry`, off by default, lets `llm` sessions reach emu's registry proxy
  and nothing else. They get no GitHub and no web proxy, and `GOPROXY` has no `direct`.
  - Tasks start on `llm` (D-127) and follow the key.
  - security.md, allowlist.md, policy-keys.md and the start banner name the channel it opens.
- **Decision (implementer):**
  - The session gets the settings of a verify run (D-181), `HEX_MIRROR` and `RUSTUP_DIST_SERVER` included: it reaches
    neither repo.hex.pm nor static.rust-lang.org directly.
  - On the container route the Go module proxy joins the session's network, which the label `emu.registry` marks for a
    later rejoin. On the VM routes the tunnel forwards its port.
  - The proxy's image route (D-430) refuses the llm pool's addresses, since the container it runs in is on the session's
    network. A VM session has no forward to it.
  - The start self-check expects the registry proxy to answer and github.com to be refused.
  - `emu-verify` learns from a staged file whether the session has the registry proxy.
  - The public-tracker rule (D-100) and the HOME notice still count such a session as `llm`.
- **Reason:** on `llm` a task could not add a dependency or start on an empty HOME, and `dev` also opens GitHub, where an
  attacker's token can push.
- **Consequence:** the session chooses the package names and versions it asks for, and the requests reach the upstream
  registries. An injected agent can encode data in them. A Go module path names a host, which proxy.golang.org asks for a
  module it does not hold.
- **Rejected:** filling HOME on the host from the lockfile before the session. It opens no path out, but the agent could
  not add a dependency.
- **Amended (#442):** the registry proxy also reads GitHub, for dev sessions only. It refuses an `llm` session (D-711).

### The session image has node's headers, so native npm addons compile with no download (#464) {#D-642}

- **Decision (owner):** the image copies `/usr/local/include/node` from the Node stage and sets
  `npm_config_nodedir=/usr/local`.
- **Reason:** `node-gyp` downloads missing headers from nodejs.org, which no allowlist names. The copied headers match
  the shipped `node` and need no egress.
- **Consequence:** npm 11 warns about the variable on every command, and says that its next major version stops
  supporting it. `node-gyp` 12 still reads it, and prefers `npm_package_config_node_gyp_nodedir`.
- **Amended (#484):** the variable is `NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR`, which npm does not warn about. `node-gyp`
  11.4 and later read it in any case. In lower case, pnpm 10 to 12 drop it before a build and `node-gyp` downloads.
- **Rejected:** nodejs.org on the dev list. The import gate, which has no web proxy, would still fail.

### One memory budget covers macOS, Linux and proxy VMs: `vm_mem` (#433; D-402 amended) {#D-650}

- **Decision (owner):** the memory cap of D-402 counts every VM emu starts, of every instance.
  - Every macOS slot holder records its GiB and starts only under the cap: sessions, recoveries, verify runs,
    `emu vm open`, `emu vm doctor`'s clone and the golden commands. Over it, the start is refused naming the holders, or
    queued with `emu run --wait`.
  - The policy key `linux_vm_mem` becomes `vm_mem`. The old key is an error that names the new one. There is no alias.
  - The default stays half the host's memory.
- **Decision (implementer):** a macOS VM that leaves through the proxy VM counts that VM's 2 GB as a Linux VM session
  does (D-464). `golden create` and the doctor's clone use no proxy VM and count themselves alone.
- **Reason:** two macOS VMs could add any configured `mem` on top of a cap that defaults to half the host's memory.
- **Consequence:**
  - On a 16 GB host the default is 8 GiB, so a VM session above 6 GiB is refused until the owner raises `vm_mem`.
  - A policy that sets `linux_vm_mem` stops every command that reads it until the key is renamed.
- **Rejected:** keeping the name `linux_vm_mem`: it needs no edit of a policy, but misnames what it limits.

### One admission call takes a task's or tick's machine slot, VM slot and memory together (#432; D-192 and D-402 amended) {#D-651}

- **Decision (owner):** `emu.Admit` takes a slot of the machine cap, a VM slot of the session's route and the VM's
  memory, or nothing. `task start` is refused when any is full. `task start --wait` records `queued` and retries the
  call, holding nothing in between. A tick skips on any of them.
- **Decision (implementer):**
  - The order is fixed: the machine slot, then the VM slot, whose memory is checked while it is held. No step waits.
  - The host's memory pressure (D-601) is part of the call, as the slot pools already check it with the slot. Disk stays
    a refusal at the session's start.
  - A session whose VM is larger than `vm_mem` can never start, so it is refused at once, even with `--wait`.
  - The locked slot file is handed on as an open file: to the runner beside the machine slot's, and to a tick's `emu run`
    as an inherited descriptor. The receiver marks it close-on-exec first, so that no process it starts holds it.
  - The session boots its VM in that slot, and so does the recovery of a leftover clone before it. A slot taken for less
    memory than the VM needs now, or in another pool, is given up, and the session takes one of its own without waiting.
  - `task send` uses the same call. It is refused without room, never queued.
  - The VM slot is free once the session ends. The import's verify run and a session of `task_verify_retries` take one
    of their own, without waiting.
  - On the container route the call takes the machine slot and the session's memory (D-652).
- **Reason:** a start took only the machine slot. With the VM slots or the memory full, a task ended and a tick failed,
  though both could have waited or skipped.
- **Consequence:**
  - A task holds its VM slot from the start, about a minute before its VM boots when the proxy VM is down.
  - Each try of a queued task holds the machine slot for a moment, so another start at that moment may be refused.
- **Rejected:** `--wait` for task sessions at the VM slot: a waiting runner would hold a slot of the machine cap.

### Containers share a memory budget: the engine's memory minus 2 GiB (#439; D-136 and D-603 amended) {#D-652}

- **Decision (owner):** on a Linux host each session and verify run holds a locked file that records its GiB, under the
  Docker engine's memory minus a fixed 2 GiB. Over it, a session is refused naming the holders, or queued with `--wait`.
  One larger than the whole budget is refused at once, as it can never start. `emu ls` and `task_info` show the use.
- **Decision (implementer):**
  - The files are `$EMU_HOST_STATE/containers/slots/N`, shared by every instance, as the engine's memory is the host's.
    Their number is not limited: each counts at least 1 GiB.
  - `MemTotal` is rounded up to whole GiB, because the kernel keeps part of the memory for itself: an 8 GB host reports
    less than 8 GiB. Rounded down, its budget would refuse every session of the default 6 GiB.
  - A guard lock is held while the files are looked at, by takers and readers. Two starts at once never both pass the
    budget, nor refuse each other when one fits.
  - The session's watcher inherits the open file. A SIGKILL of `emu run` leaves the container running, and its memory
    stays held until the watcher has ended it. On a normal end `emu run` unlocks the file for both.
  - The 2 GiB cover the sidecars and helper containers, which hold no file.
  - A task or tick takes the memory in its one admission call (D-651).
- **Reason:** nothing summed the containers' `--memory`. Two default sessions could claim 12 GiB on an 8 GB host.
- **Consequence:**
  - A verify run has no watcher. When its `emu` is killed, its memory counts as free while its container runs on until
    its deadline.
  - Each process of the Linux integration tests has a host state of its own, and so a budget of its own. In one shared
    budget, two sessions of one process and one of the other would be refused on a 16 GB host.
- **Rejected:**
  - Counting running containers by label: D-136 names a Docker call per start that is not atomic.
  - Half of the engine's memory: it refuses a default session on an 8 GB host.

### A git credential fetches private repositories through the key forwarder (#472) {#D-660}

- **Decision (owner):** a `[credential.NAME]` table with `kind = "git"` lets the forwarder send the two requests of a
  git fetch on the declared repositories: `GET .../info/refs?service=git-upload-pack` and `POST .../git-upload-pack`.
  - `git-receive-pack` and every other service, method, query and path are refused. Redirects are not followed.
  - The session's git reaches it by `url.<base>.insteadOf` for the declared paths, set through `GitConfigEnv`.
  - D-620 holds: `paths` is required and a repo gets the tables it lists. Verify runs get no credential.
  - Private npm and PyPI registries stay out.
- **Decision (implementer):**
  - The token is the password of basic authentication, which GitHub and GitLab take for git. `user` names the user.
  - A request body is at most 4 MiB, as sent and as unpacked. The forwarder unpacks gzip, the one encoding git uses, and
    sends the plain bytes.
  - All git credentials of one forwarder share 8 slots for pack requests, each held until its response ends. Without a
    free one the answer is 503. The bodies then hold at most 32 MiB of the forwarder's 256 MiB.
  - An upstream answer passes only with status 200 and git's content type. Anything else is a 502 that names the status.
  - Refusals are plain text, the one type git prints.
  - Each path is rewritten from its https, ssh and scp-like address, since manifests use all three and a session has no
    ssh key.
- **Reason:** a private git dependency had to be vendored through `include`. This is the smart-HTTP fetch D-116 left out
  of scope.
- **Consequence:**
  - A request body from the session reaches an authenticated host. It can only ask for objects the token reads.
  - `insteadOf` matches a prefix, so a repository whose name continues a declared one goes to the forwarder and is
    refused.
- **Rejected:** a credential helper in the session. It would hand the token to the agent.
- **Amended (#442):** the registry proxy's GitHub route uses the same code for the two requests (`keyproxy.GitFetch`). A
  credential's paths win over it (D-710).
- **Amended (#472):** private npm and PyPI registries are kinds of their own (D-748).

### The first attended run offers to seed the owner's instructions (#457) {#D-661}

- **Decision (owner):** an attended `emu run` whose policy does not set `home_seed` lists the instruction files, skills,
  commands and agent definitions the host has for the session's tool, and asks once whether to add them.
  - Settings files, `~/.claude.json` and anything on the deny list are never offered. A directory holding a denied file
    is left out and named.
  - The offer says that skills and commands are executable instructions, and that the agent can edit its copy.
  - A no is remembered and writes nothing to the policy. Without a terminal or under `--no-input` nothing is asked.
- **Decision (implementer):**
  - The paths are a fixed table per tool (`seedPlaces`, `internal/emu/seedoffer.go`). Each goes through the checks of
    `home_seed` itself.
  - The answer covers every tool and is kept in the state all instances share. An empty `home_seed = []` counts as set.
  - codex skills are offered one by one. codex unpacks its own into `skills/.system`, and a whole-directory entry would
    land on those files in a HOME codex has used, which refuses the start.
  - The question comes before the workspace lock, and the accepted entries seed the session that asked.
  - The refresh replaces a context file that holds only the guide block of the image's entrypoint. Each HOME has those
    files after its first container session, and the refresh used to refuse them.
- **Reason:** a new user's agent behaved unlike the one on their host, and nothing pointed at the key.
- **Consequence:** a user who accepts for one tool adds the paths of the next one by hand.
- **Rejected:** a question per tool. It would return after a no.

### The proxy container's health check rotates Squid's logs {#D-662}

- **Decision (implementer):** the `healthcheck` of the proxy in `compose.yaml` runs `squid -k rotate` when a log in
  `/var/log/squid` is above 8 MiB, then probes the port as before. The host no longer rotates the log.
- **Reason:** the host looked at the size only when it started or replaced the proxy, at `emu reload`, and after `emu
  denied` or `emu allowed`. A session could grow the log without limit between those. Squid has no size limit of its own.
- **Consequence:**
  - Both routes are covered, since the proxy VM runs the same `compose.yaml`, and no emu process has to run.
  - The log can pass the limit by what Squid writes in the 5 s between two checks.
  - A session that floods the proxy pushes older entries out of the log.
- **Rejected:**
  - A rotation from `emu reap`. It would need a docker call, or an ssh into the proxy VM, every 10 s, and a host where
    the reaper is not scheduled would have none.
  - Keeping the host's rotation too. Two rotations at once would replace `access.log.0` with an almost empty log.
- **Amended (#435):** the probe asks the last listener of the Squid's configuration (D-756), and each Squid of the proxy
  VM has a log volume and a health check of its own (D-757).

### The key forwarder's request bodies share a memory budget {#D-663}

- **Decision (implementer):** what a session sends cannot take the key forwarder past its container's 256 MiB.
  - Provider bodies hold at most 64 MiB together, counted from before a body is read until it has been sent upstream.
    One that does not fit gets 503 with `Retry-After`. A body without a length counts as 64 MiB while it is read.
  - A body holds at most 250,000 JSON values (else 413), and one body is checked at a time.
  - The check reads the body in place (`encoding/json/jsontext`) and decodes only the part of a string it keeps.
  - Request headers are at most 64 KiB, and the Go runtime has a soft limit of 208 MiB.
- **Reason:** the 16 slots of D-026's amendment covered the read alone. Each body then stayed in memory until its
  response ended, and the check copied it. One 32 MiB body of `{}` elements was enough to get the forwarder killed.
- **Measured (container of 256 MiB and one CPU, 12 clients sending 32 MiB bodies of seven shapes, a stalled egress proxy,
  8 git packs held):** the forwarder before this change was killed by the first shape, plain strings. After it, none of
  the shapes killed it (MEASURED).
- **Consequence:** the number of connections is not bounded. A session that opens very many can still end its own
  forwarder, and so lose its model key, but reaches nothing else.
- **Rejected:**
  - A slot held until the response ends, as for git packs. Answers stream for minutes, so agents working in parallel
    would be refused.
  - A larger container. One crafted body took more than any size worth giving it.

### `emu import` and `emu sync` act on every route that holds a workspace (#487) {#D-680}

- **Decision (owner):** both commands act on each route that holds a workspace for the repo, as `emu outbox` does
  (D-068). `emu sync` records the host's HEAD per workspace it queued for. When one route fails, the other is still done
  and the command fails.
- **Decision (implementer):**
  - The refs of the repo's own route keep the session's branch names. Another route's go under `emu-<route>/` in the
    same namespace, `refs/agent/<slug>/`. An import deletes stale refs of its own route alone.
  - A bundle with a branch under such a prefix is refused, in any case of its letters.
  - `emu verify --branch` runs on the backend of the route the branch came from.
  - With `--json` the branches of both routes are in one document, and `imported` is false when either failed.
  - The workspace record holds the host's HEAD by route. The single one of an older record is not read: which clone it
    belonged to is unknown.
- **Reason:** `emu run --force-linux` leaves an Apple-platform repo with two workspaces. Import and sync took the macOS
  one, so the Linux session's commits could not be reached, and a sync silenced the note about an old clone for both.
- **Consequence:** after a change of the `route` key, the next import writes each workspace's refs under its new names.
- **Rejected:**
  - A refusal that asks for a flag naming the route. Every import after a `--force-linux` run would need it.
  - Names that depend on how many routes hold a workspace. A second workspace would rename the refs of the first.
  - A namespace of its own for the second route. `emu review`, `land`, `verify` and `ls` read one per workspace name.

### A pinned Node is a built-in golden tool (#463) {#D-690}

- **Decision (owner):** every macOS golden carries Node, as it carries git-lfs, and a `vm_tools` entry replaces it.
- **Decision (implementer):**
  - The version is the one the image's pinned Node holds. The sha256 of the darwin-arm64 `.tar.gz` comes from
    nodejs.org's `SHASUMS256.txt`. `just pins` compares both.
  - An archive entry providing `node`, `npm` or `npx` replaces it. It must provide `npm`, or provisioning is refused.
  - An npm or pip package naming one of those commands does not replace it.
- **Reason:** a golden without `npm` had no agent CLI, and the setup page did not ask for one.
- **Consequence:** every golden provision installs packages, so it needs the proxy VM and its Linux golden. The golden
  is larger, and there is one more pin to bump.
- **Rejected:** keeping Node optional and refusing to provision without it unless a flag asks for a shell-only golden.

### Xcode's and SwiftPM's caches are kept outside `~/Library` in the guest (#465) {#D-691}

- **Decision:** golden provisioning sets the agent's `IDECustomDerivedDataLocation` to `~/DerivedData`, and makes
  `~/Library/Caches/org.swift.swiftpm` a link to `~/.cache/swiftpm`. Both names are among Swift's HOME caches.
- **Reason:** `home.tar` leaves `~/Library` out and the clone is deleted, so each session built from nothing.
- **Consequence:** `home.tar` grows, which `--max-home` warns about, and `emu clean --caches` removes both caches. No
  macOS session has yet shown a second build reusing the first one's cache.
- **Rejected:** keeping `~/Library/Developer` and `~/Library/Caches` in `home.tar`, which carries the rest of those
  directories too.

### emu relays between the owner's terminal and the tool (#460) {#D-700}

- **Decision (owner):** a session keeps its 8 h limit at a terminal too, and is warned some minutes before. On both
  routes emu puts a relay between the owner's terminal and the docker client or ssh. Without a terminal there is no relay
  and no warning.
- **Decision (implementer):**
  - The docker client or ssh leads a session of its own on a pseudo-terminal of emu's. The owner's terminal is in raw
    mode, so every key goes to the pseudo-terminal, and the modes the client sets there decide what the key does.
  - A shell process keeps the terminal's modes and restores them when emu ends without doing it. Go runs no deferred
    call of `main` when another goroutine panics, and nothing runs after a SIGKILL.
  - The warning comes 10 minutes before the deadline, or halfway through a shorter timeout. It goes on the last row,
    between a saved and a restored cursor. It waits for one second without output, no saved cursor of the tool's and no
    open synchronized update. After a minute, any place between two sequences will do.
  - 20 seconds later the relay changes the tool's terminal by one row and back. A tool that draws only what changed
    would otherwise leave the line there.
  - An incomplete sequence is held for 50 ms at most. All other output goes out as it comes.
  - At the end emu discards unread input before it restores the terminal. When a request the terminal answers went out
    within the last 200 ms, it first waits out that time.
  - The relay tracks the alternate screen, mouse and focus reporting, bracketed paste and pushed keyboard flags. At the
    end it switches off those the tool left on, and sends nothing for the others.
  - `sys.Interject` goes through the relay when it would write to a terminal. The line shows like the warning, and is
    printed after the tool's end, as leaving the alternate screen removes what was drawn there. The latest 20 are kept.
- **Reason:** `docker` and `ssh` held the terminal themselves, so emu could not tell when a line would land inside a
  sequence or a redraw.
- **Consequence:**
  - A SIGKILL of `emu run` closes the pseudo-terminal, which hangs up the docker client or ssh. The container goes on
    until its watcher ends it.
  - A session at a terminal has one more host process, waiting.
- **Rejected:**
  - No limit for a session at a terminal: an abandoned one would keep its slot.
  - A desktop notification: macOS only, and macOS can drop one without an error (D-561).

### The relay filters what a tool sends to the terminal (#460) {#D-701}

- **Decision (owner):** the relay drops OSC 52, OSC 1337, DCS strings and the requests a terminal answers on its input.
  It passes colours, cursor control, the alternate screen, mouse, bracketed paste and OSC 8. The repo key `raw_terminal`
  turns the filter off.
- **Decision (owner):** the test for a request is its reply. It passes when the reply is numbers in a fixed form, which
  leave a session no text of its choice, or the terminal's name and version. It is dropped when the reply can echo text
  a session set, or reveals more about the terminal than a tool needs to draw. A new sequence is judged by the same
  test.
  - Passed: the cursor position (`CSI 6 n`, `CSI ? 6 n`), device attributes (`CSI c`, `CSI > c`), the name and version
    (`CSI > q`), mode reports (`CSI $ p`, `CSI ? $ p`), the keyboard flags (`CSI ? u`), and the text and background
    colours (OSC 10 and 11 with `?`). A session can set these colours, so it can choose the hexadecimal digits of that
    reply and nothing else in it.
  - Dropped: title and icon reports, DECRQSS, XTGETTCAP, the answerback, window position and size reports, palette
    requests, and every request not listed as passed.
- **Decision (implementer):**
  - `docs/reference/running.md` lists what is dropped. Beyond the owner's list these are OSC 5522 (kitty's clipboard),
    OSC 5113 (kitty's file transfer), APC, PM and SOS strings, the 8-bit C1 controls and `ESC %`. An APC string can be a
    graphics request, which a terminal answers. Outside UTF-8 the bytes of a character could be controls.
  - An OSC outside a short list of text strings is held to its end, and dropped when it holds a `?`. So a request with a
    number emu does not know is dropped too.
  - A string that another sequence cuts short is closed first, since terminals differ on where it ends.
  - A sequence that went out in part and is then dropped is ended with CAN.
- **What the pinned CLIs ask** (read in their published source, or for claude in the text of its program; none was run):
  - claude 2.1.334: name and version, keyboard flags, mode 2026, cursor position, cell size, background colour, kitty
    graphics, OSC 7501. It writes the clipboard with OSC 52.
  - codex 0.173.0: text and background colour, keyboard flags, mode 1007, device attributes (both), cursor position, and
    in some terminals kitty graphics. Without a cursor position it would draw from the top left corner. It writes the
    clipboard with OSC 52.
  - gemini 0.72.0: keyboard flags, background colour, name and version, modified keys, cursor position, device
    attributes. It would wait up to a second without the last one. It reads the clipboard with OSC 52.
  - omp 19.4.1: keyboard flags, background colour, colour scheme, modes 1010, 1011, 2004, 2026, 2027, 2031 and 2048, name
    and version, cell size, graphics limits, notifications (OSC 99), its glyph and terminal protocols (APC), cursor
    position, device attributes. It waits 250 ms at the start and has a fallback for each.
- **Consequence:** a session learns which terminal the owner uses. claude needs that to draw without flicker: it asks for
  the state of mode 2026 only of a terminal it knows by name.
- **Rejected:**
  - Answering the requests in emu: the answers differ per terminal, and a wrong one is worse than none.
  - A list of what passes: every new drawing sequence would need a release of emu.

### `vm_dir` defaults to a directory under the home directory (#423) {#D-705}

- **Decision (implementer):** without the key, `vm_dir` is `~/.local/share/emu/vm`, and `~/.local/share/emu-NAME/vm` for
  an instance NAME.
  - The golden commands and `emu vm doctor` make the default, mode 0700. They never make a directory the policy names,
    whose volume may not be mounted.
  - Every check of D-043 applies to the default. A refusal names `vm_dir` and the key that moves it.
- **Reason:** `emu vm golden linux`, the second command of the Quickstart, stopped until the owner wrote a policy file.
- **Consequence:**
  - A named instance does not see the default instance's goldens. A golden admits only the keys in its maker's config
    directory, so sharing them would not work.
  - Time Machine backs the default up unless the owner excludes it. `docs/apple.md` gives the command.
- **Rejected:** a directory under `EMU_STATE`, which holds unimported work that must be backed up. The images can be
  rebuilt.

### The default `mem` of a Linux VM session fits the memory cap (#424; D-403 amended) {#D-706}

- **Decision (owner):** without `mem` in a flag or the policy, a Linux VM session gets `vm_mem` minus the proxy VM's
  2 GiB, at most 6 GiB. `emu run` prints a note when that is below 6 GiB.
- **Decision (implementer):**
  - The default never goes below 1 GiB, the least a session VM takes (D-403). Under a `vm_mem` below 3 GiB the start is
    refused as before.
  - `docker_mem` is not subtracted. A Docker session's VM is `mem` and `docker_mem` together (D-474), so on a host with
    less than 32 GB the owner sets both.
- **Reason:** `vm_mem` defaults to half the host's memory (D-650). On an 8 GB host that is 4 GiB, and a 6 GiB session
  could never start.
- **Consequence:** a session on an 8 GB host has 2 GiB, in which a large build may run out of memory. From 16 GB up the
  default stays 6 GiB.
- **Rejected:** a higher default cap on small hosts. It takes the memory from the host.

### dev sessions read GitHub through the registry proxy, and no session can push there (#442; D-019 and D-111 amended) {#D-710}

- **Decision (owner):** `emu-goproxy` serves github.com read-only under `/github/OWNER/REPO/`, and GitHub's hosts leave
  `allow-dev.txt`.
  - It passes the ref advertisement and the pack request of `git-upload-pack`, and GET or HEAD for archives, raw files,
    release assets and Git LFS downloads (D-712).
  - It refuses `git-receive-pack`, the API and every other method and path, and says that dev reads GitHub only.
  - It follows GitHub's redirects itself, to a fixed list of hosts. A session never names one.
- **Decision (implementer):**
  - The two git requests go through `keyproxy.GitFetch`, the code of the git credentials (D-660). The proxy's image
    compiles that package.
  - No credential, cookie or trailer of a client goes up. A download request carries nothing of the client's but its
    path.
  - A path is checked escaped and unescaped. An escaped slash is allowed, as release tags hold them. A query is refused.
  - 16 pack requests and 8 downloads run at once. A pack request holds at most 4 MiB until it has been sent.
  - git gets there by `url.<proxy>/github/.insteadOf` for the three forms of the address, after the credentials'
    settings. git takes the longest match, and the first of two as long, so a credential wins for its declared paths.
  - uv, mise and cargo get a setting each, and `EMU_GITHUB_URL` is for downloads written out by hand.
  - `github.com` is still accepted in `allow_dev`. The question of `emu denied --allow` says that it opens a push.
- **Reason:** Squid allows by the host of a tunnel, so a session that could fetch from github.com could also push there
  with a token it found. D-117 closed the same gap for the registries.
- **Consequence:**
  - A tool that connects to a GitHub host itself is refused. `docs/reference/allowlist.md` lists the cases.
  - A session can still encode data in the names it asks for, and GitHub sees them.
  - The start self-check of a dev session wants `static.rust-lang.org` to pass and `example.invalid` to be refused. It
    does not try github.com, since `allow_dev` and a build VM (D-713) may name it.
- **Rejected:**
  - `llm` as the default profile: a session would have no registry and no GitHub until the owner passes `--net dev`.
  - Rewriting a CONNECT to github.com: it needs TLS interception, which D-022 rejects.

### Only dev sessions get the GitHub route: by address in the Docker stack, by port in the proxy VM (#442; D-181 and D-641 amended) {#D-711}

- **Decision (implementer):**
  - In the Docker stack the proxy serves GitHub on its one port to the clients in `EMU_GOPROXY_GITHUB_CLIENTS`, the
    slices of the dev pool that sessions take. The llm pool and the verify slice are not among them. An empty list
    serves nobody.
  - In the proxy VM every tunnel comes from the same address. There the proxy also listens on port 3249, which serves
    GitHub to every client. A dev session's tunnel ends on it. `goproxy.PortFor` gives every other tunnel port 3150.
  - Golden provisioning gets port 3150, so its packages can have no git dependency on GitHub.
  - `emu-verify` drops the session's git and GitHub settings, since the import's run has no GitHub.
- **Reason:** verify runs and `llm_registry` sessions reach the same container, and D-181 and D-641 give them no GitHub.
- **Rejected:** a second container (a further image, network membership and health check); a secret in the URL, which a
  session could pass on.

### Git LFS downloads are answered by the proxy (#442) {#D-712}

- **Decision (implementer):**
  - git-lfs asks where its objects are with a POST. The proxy answers it itself, with addresses of its own, and sends
    nothing of that request up. An upload is refused.
  - When the client downloads an object, the proxy asks GitHub for that one object. The request holds the checked object
    ID and size only.
  - It fetches the object from the store GitHub names, when that is `github-cloud.githubusercontent.com` or
    `github-cloud.s3.amazonaws.com`. It checks the SHA-256 and caches the object under it.
- **Reason:** the batch request is the only way git-lfs downloads. Forwarding it would put a body the session wrote on
  GitHub's LFS API, which also takes uploads.
- **Consequence:** one request to GitHub per object. The two store names come from GitHub's documentation and git-lfs
  clients; no real LFS download has been run through the route.
- **Rejected:** passing the request and rewriting the answer.

### A build VM reaches GitHub's download hosts (#442; D-512 amended) {#D-713}

- **Decision (implementer):** `emu build`'s build VM gets `github.com`, `codeload.github.com`,
  `raw.githubusercontent.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com` on its slot,
  beside the Debian archive.
- **Reason:** `image/Dockerfile` and the extension templates download pinned releases from `https://github.com`. The VM
  runs the owner's Dockerfiles, and holds no credential and no agent.
- **Consequence:** a Dockerfile's build step could push to GitHub with a token the Dockerfile brings.
- **Rejected:** the proxy's GitHub route in Dockerfiles. On a Linux host a build has no such proxy, so every Dockerfile
  would need both addresses.

### Hex comes through the registry proxy, and private organizations wait for a credential (D-181 amended) {#D-714}

- **Decision (owner):** `hex.pm`, `repo.hex.pm` and `builds.hex.pm` leave `allow-dev.txt`. The registry proxy serves
  what `mix local.hex`, `mix local.rebar` and `mix deps.get` read, and every session with the proxy gets `HEX_MIRROR`.
- **Decision (implementer):**
  - The installs under `/hex/installs/` come from `builds.hex.pm`, uncached. The accepted names are the lists and files
    of Elixir 1.15 and later.
  - `keys/intermediate`, `keys/signing` and the response header `X-Hex-Freshness` pass, because Hex 2.8.0 refuses a
    registry resource without them.
  - A repo table may not list `hex.pm`, like the registries' hosts of D-117.
  - A build VM gets `builds.hex.pm` and `repo.hex.pm` on its slot, as `image/Dockerfile` installs Hex without a mirror.
- **Reason:** `hex.pm` takes uploads, and Squid cannot tell a download from one.
- **Consequence:** private organizations, Hex's API and `mix hex.docs fetch` do not work in a session. Hex sends no
  credential to a `HEX_MIRROR`, so organizations need a `[credential]` that covers `repo.hex.pm`.
- **Rejected:** leaving the two download hosts on the list. Without `HEX_MIRROR` a session would work, but its requests
  would skip the cache and differ from the import's verify run.

### The key forwarder holds the codex login's access token {#D-715}

- **Decision:** a codex session with the shared login gets no token. Its key forwarder holds the access token on the
  `chatgpt` route it has for omp (D-107).
  - The session gets `-c openai_base_url="<forwarder>/backend-api/codex"` and a read-only `~/.codex/auth.json` holding
    `emu-proxy-held` as an API key.
  - The login is refreshed on the host, as in D-025. `OPENAI_API_KEY` in the env file still takes the login's place, as
    codex has one base URL.
  - The session's listener refuses `chatgpt.com`, `auth.openai.com` and `api.openai.com`. A codex session with a held
    API key has the same class and the same refusals.
- **Reason:** a session could read the access token and send it to any allowed host. D-025 took codex to have no base URL
  for the ChatGPT backend. codex 0.173.0 uses `openai_base_url` for its built-in provider whatever the credential, and
  treats a base URL ending in `/backend-api/codex` as the Codex backend (`codex-rs/model-provider-info/src/lib.rs`).
- **Checked:** codex 0.173.0 ran against a local listener, with every other host refused and a placeholder credential. It
  sent `POST /backend-api/codex/responses`, which the forwarder passes (`internal/keyproxy/testdata/codex-login.json`),
  and completed the turn. No request was sent to the ChatGPT backend with a real token.
- **Consequence:**
  - codex takes itself for an API key client. It has no plan or usage display, no model list from the account, no commit
    trailer from the account's setting, and no ChatGPT apps.
  - `emu login rm codex` leaves the token with the forwarders of running sessions until it expires.
- **Rejected:**
  - `"auth_mode": "chatgptAuthTokens"` with a made-up JWT: codex asks `chatgpt.com` itself for the workspace's backend
    before each request and fails without an answer.
  - `auth.openai.com` left open for a login inside the session: such a login would sit in the session's HOME.

### A held-key session reaches no vendor host (#443) {#D-716}

- **Decision (owner):** a session whose key or shared login the key forwarder holds reaches no host of its vendor's
  list. Before, it lost only the provider's API host (D-027).
- **Decision (implementer):**
  - The owner's `allow_llm` and `allow_dev` still apply, so the owner can give one host back. The API hosts of the held
    class stay refused ahead of them.
  - The start self-check tries every host of the vendor's list and wants a refusal, except for a host the policy allows.
    It has no vendor host that must pass, as for `shell`.
- **Reason:** claude.ai, chatgpt.com and `www.googleapis.com` take data under any account. With the key in the
  forwarder, no tool is known to need them for a prompt.
- **Checked:** claude, codex and gemini at their pins each ran one prompt against a local listener, with a placeholder key
  and every other host refused. All three completed it. claude 2.1.334 asked for no other host. codex 0.173.0 asked for `chatgpt.com`,
  `ab.chatgpt.com`, `github.com` and `api.github.com`. gemini 0.72.0 asked for `play.googleapis.com`. omp was read in
  its source and not run. No interactive session and no real key was tried.
- **Consequence:** a sign-in inside a held-key session fails.
- **Rejected:** refusing the vendor's hosts ahead of `allow_llm` too: a CLI that turns out to need one would have no way
  out but a release of emu.

### `emu run` warns about a login in HOME and does not remove it (#444) {#D-717}

- **Decision:** after the seed, `emu run` looks in the repo's HOME for the file the session's tool stores a login in
  (`tool.HomeLogin`). When it is there, one warning names the file, what keeps the login on the host, and
  `emu clean --home`. The session starts.
  - The look is by name. emu never opens the file. A link at the path is none, as a staged login's is one.
  - A codex session with the shared login gets no warning, since the link step replaces the file.
  - omp gets none: its `agent.db` holds settings too, so its presence says nothing. An omp session reaches no vendor
    host to sign in at (D-716).
- **Reason:** every session of the repo runs as the same user on the same HOME, so any of them can read the login and
  its refresh token.
- **Consequence:** on the container route each start of a claude, codex or gemini session runs one more helper
  container.
- **Rejected:**
  - Refusing the session, or deleting the file: the per-repo login is documented and may be the owner's only one.
  - Watching the path as homewatch does: its manifest holds a hash of the content, which would mean reading the login.

### The lead agent cannot read the repo's git data {#D-720}

- **Decision:** every tool's srt settings deny reading the repo's `.git`. Where `.git` is a file (a linked worktree, a
  submodule), they also deny the git directory it names and the common one, which holds the config, refs and reflogs.
  Submodules are covered one by one, since one can keep a `.git` directory of its own. `emu host check` names the denied
  paths while `srt.json` matches, and fails when one is missing from it.
- **Reason:** a remote URL can hold a token. Ref names and reflogs tell of work the lead was not given. The lead writes
  task prompts and issue drafts, so whatever it reads can end up there and at its provider.
- **Consequence:**
  - The task tools need no such read. The front only relays to the control socket, and the process behind it runs git
    outside the sandbox. `task_review` is how a lead reads commits.
  - Under srt 0.0.83 on macOS the denied `.git` still shows in a listing, so ripgrep goes on honouring `.gitignore`.
    `git` in the repo fails.
- **Rejected:** denying `.git/config` and `logs` by name: `packed-refs`, `FETCH_HEAD` and hooks hold the same kind of
  data, and a new git version can add files.

### Files copied from the host are scanned for secrets {#D-721}

- **Decision:** once every check by name has passed, `emu run` scans the files of `home_seed` and `siblings` with the
  gitleaks rules of an import. A finding, or a scan that fails, refuses the start with file, line and rule. Without
  gitleaks a note says so and the start goes on, as for a task prompt.
  - For `include` a finding joins the warning about names, as D-093 decided for names. Above 64 MiB a path is not
    scanned, since an include has no size limit.
  - gitleaks reads private copies in `$EMU_TMP`, one run for all files. `$EMU_STATE/secret-scan.json` keeps rule and line
    by a digest of a file's name and content. The name is part of the key because gitleaks has rules and exceptions by
    path. A changed gitleaks or rule set drops the whole cache.
  - The first-run offer (D-661) leaves out an entry with a finding, since the next start would refuse it.
  - The siblings of an import's verify run are scanned too, because the branch's code reads them there.
- **Reason:** the deny list knows names. A token pasted into `CLAUDE.md` or a sibling's script passed it.
- **Consequence:**
  - A false positive has no override but a narrower list or a changed file: `gitleaks:allow` is ignored, as in an import.
  - A file that changes between the scan and the copy is copied as it is then.
  - `context` files are checked by name alone.
- **Rejected:** a cache by path and modification time (a restored file keeps its old time); a process per file (a skills
  directory has hundreds).

### A clone's use is recorded, and its git config and hooks are listed, as a HOME's are {#D-722}

- **Decision:** the workspace record keeps, for each route's clone, what it keeps for the HOME (D-101): the narrowest
  `--net`, staged GitHub text and `--yolo`.
  - Opening on `dev` a clone that saw `llm` or GitHub text warns and never refuses. One warning covers clone and HOME. It
    names `emu run --fresh`, `emu clean --home` or both, whichever drops what was used.
  - Each start lists `.git/config` and the files in `.git/hooks` that changed since the last start, with the HOME
    listing's code, limits and manifest (`$EMU_STATE/clone-manifest/<slug>.json`). `*.sample` files are left out.
  - The record and, on the container route, the manifest start over when a start makes the clone. No command that deletes
    a clone has to reset them.
- **Reason:** `--fresh` is not the default, so a hook, a `core.fsmonitor` command or a planted build artifact of an `llm`
  session ran in the next `dev` session without a word.
- **Consequence:**
  - The container route starts a second listing helper, beside the first.
  - A new clone on a VM route is recorded as empty, since the guest makes it later. So its second session names
    `.git/config` once.
  - Submodules' config and hooks, `.git/info/attributes` and build output are covered by the warning alone.
- **Rejected:**
  - One record for all routes: `--fresh` drops the clone of one route, and the other's would lose its warning.
  - Naming `emu clean --home` when only the clone was used: it would delete logins for nothing.
  - Listing build output: every session changes it.

### A repo can have named workspaces beside its own, each with a slug of its own (#454) {#D-725}

- **Decision (owner):** a second session on a repo gets a real second workspace: a clone, a HOME and an imported ref
  namespace of its own. `emu run --workspace NAME` makes or resumes it.
- **Decision (implementer):**
  - The name is part of the slug: `<directory>_<name>-<hash>`, with the directory and hash of the repo's own slug
    (`app_two-1a2b3c` beside `app-1a2b3c`). Locks, volumes, stores, records, manifests, queues and `refs/agent/<slug>/`
    are all keyed by the slug, so they separate without code of their own.
  - A name follows a task's rule (lowercase letters, digits, single hyphens, at most 32). The `_` before it keeps it
    apart from a task's slug, which goes on with `.`. A name never stands inside a ref namespace, so it cannot meet the
    `emu-<route>/` branches of D-680.
  - No list of names is stored. The workspace records and the imported refs give the slugs, and a slug with the
    repo's path gives the name.
  - A directory called `app_two` could get the slug of the workspace `two` of `app`, since the hash has 24 bits. Every
    command that resolves a workspace compares the repo in its record, and refuses one of another path. Linked worktrees
    share their root commits, so the identity check of D-094 does not tell them apart.
  - The repo's own workspace keeps its slug, and nothing migrates.
- **Reason:** one lock per repo refused the second session. A linked worktree was the only way to one.
- **Consequence:**
  - A new workspace starts with an empty HOME, so a tool without a shared login (D-661) logs in again.
  - Quarantine marks and stops every workspace of the repo, and a new name is refused while the repo is quarantined.
  - The transcript archive and its limit stay one per repo (D-562).
  - VM slots, the memory caps and the disk floor count sessions, whatever their workspace.
- **Rejected:**
  - A shared HOME: two sessions would write the same logins and histories.
  - Running it as a task: tasks are unattended, import on their own and draw a new slug each time.

### A command acts on the repo's own workspace unless it names another, and says so when there are several (#454) {#D-726}

- **Decision:**
  - `run`, `import`, `review`, `diff`, `land`, `sync`, `verify --branch`, `outbox`, `mcp log|queue|show|file|drop`,
    `rm` and `clean` take `--workspace NAME`. Without it they mean the repo's own workspace. When the repo has others, a note
    names the one used and the others.
  - The commands emu prints or lists as next steps carry the flag. JSON documents carry `workspace_name`, `""` for the
    repo's own workspace, as `task` is.
  - `emu run` on a busy workspace offers the lowest number from 2 whose workspace is free (`--workspace 2`). Unattended,
    under `--no-input` and with `--fresh` it refuses. The first two refusals name the flag.
  - A schedule runs in the repo's own workspace and skips while it is busy. `emu schedule add` refuses `--workspace`.
  - `emu land` with no `--branch` plans the branches of every workspace, the repo's own first (D-535, D-536).
  - `emu rm REPO` removes the repo's own workspace and its tasks, and leaves the named ones.
- **Reason:** a refusal whenever a repo has two workspaces would break scripts and schedules that ran before. A silent
  default would leave the work of the other one unseen.
- **Consequence:** emu's confirmation window has no field for the workspace, so `emu land` prints it before the window
  opens.
- **Rejected:** offering a free workspace with a name the owner chose, which may be kept for other work. Offering one
  with `--fresh --force`, which would then discard that workspace's work instead.
- **Amended (#453):** `emu diff` takes the flag too (D-735).

### A seed takes uncommitted changes as a temporary commit, which import takes out again (#451) {#D-730}

- **Decision (owner):** `emu run --uncommitted` and the repo-only key `seed_uncommitted`, both off by default, seed the
  tracked files as they are in the work tree. The host's files, index, refs and reflogs stay as they are. Clean filters
  do not run.
- **Decision (implementer):**
  - The commit is made in a bare repository under emu's temp directory that borrows the host's objects
    (`repo.InitBorrowing`), and is bundled from there. The host's object store gets nothing either.
  - A changed file with a filter attribute is seeded as the index has it, and named. Its raw bytes would undo what the
    filter is for: LFS content in a git blob, or the plain text of an encrypted file.
  - A changed path on the deny list (D-093) refuses. With `--fresh` this is checked before the old clone goes. gitleaks
    does not scan the changes.
  - The host's record names the commit, never the session. Only that commit is taken out.
  - `emu import` makes the commits on top of it anew, on its parent. `refs/agent/<slug>/` then holds the session's work
    alone, and review, verify, land and push need no rule of their own. Dates, author and message stay, so the same work
    gives the same ids at every import.
  - Where a commit changes the same lines as the owner did, git cannot tell the two apart. The new commit holds that file
    whole, and the import names it.
  - `refs/emu/session/<slug>/` keeps the session's own commits. They are haves for the next export, and they show that the
    workspace has nothing unimported. `refs/emu/seed/<slug>/` keeps the temporary commit for D-731.
  - `--branch` and tasks seed commits only. A delegated agent does not get the owner's unfinished work through a policy
    key.
- **Reason:** a user had to commit half-done work before an agent could see it.
- **Consequence:** imported commits have other ids than in the session, and no signature. A session that rewrites the
  temporary commit imports the owner's changes as its own. `refs/emu/` holds the owner's changes, so `git push --mirror`
  would publish them, as it does `refs/agent/`.
- **Rejected:**
  - A patch applied in the session: import could not tell its lines from the session's.
  - The temporary commit left in the imported history: a landing or push would publish the owner's changes.
  - Refusing an import that cannot tell the two apart: the session's work would be stuck.

### `emu land` lands over the uncommitted changes a session was seeded with (#451) {#D-731}

- **Decision (implementer):** a branch with a ref under `refs/emu/session/` lands into a work tree with uncommitted changes.
  Other branches, and `--apply`, still need a clean tree (D-150).
  - emu works out each uncommitted change to a landed file on top of the landing, as a three-way merge, before it writes
    anything. A conflict refuses.
  - A file that still is what the seed held, landing as the session left it, becomes the session's version. It has the
    owner's change in it already.
  - The journal holds each such file's bytes, permissions and index entry. An abort or a failure puts them back.
  - emu does the merge's steps itself (`read-tree -m -u`, then the branch's move), since `git merge` refuses a changed
    file and any staged change.
- **Reason:** the owner's changes are still uncommitted when the session ends. That is what the flag is for.
- **Consequence:** a landing killed before its journal says `landed` is undone and not completed, because an uncommitted
  change can still be set aside then.
- **Rejected:** `git merge --autostash`: a conflict leaves the owner's changes in a stash entry and markers in files.

### Submodules are seeded read-only from the host's own copies (#471) {#D-732}

- **Decision (owner):** a seed carries each submodule at its recorded commit from the host's objects, with no remote URL,
  and says that it is read-only. Nested submodules are named and left out. An unchanged seeded submodule is no unexported
  work.
- **Decision (implementer):**
  - The seed's one bundle also holds the commits, under `refs/emu/submodule/`, so both routes, `--fresh` and `emu sync`
    carry them with no file of their own. It is made in a throwaway repository that borrows the repo's objects and the
    submodules' (`repo.BorrowSubmodules`). The import's verify seed is packed from the same.
  - In the clone the commits stay in the pack they came in, which a `.keep` file protects from `git gc`. Each submodule's
    `.git/modules/<name>` borrows the clone's objects by a relative path. A ref in the clone would put the submodules'
    history into `git log --all`, and a second copy would double their size.
  - The files lose their write permission. Directories keep it, so a build can write its output there.
  - `emu-seeded` in the submodule's git directory lists what the host sent. The status probe and the export compare with
    it. The session can edit it, which hides only its own work, as with D-610.
  - A sync changes no work tree. A task's reset moves the untouched submodules, since an export would otherwise commit the
    old pointers as the session's change.
  - A shallow copy is cut at the same commits in the clone (`refs/emu/shallow/`).
  - A submodule's name comes from `.gitmodules`, which an imported commit can have changed. A name that leaves
    `modules/` is ignored, on the host and in the clone.
- **Reason:** a repo that builds or tests against a submodule could not run its loop in a session.
- **Consequence:** the whole history of the recorded commit reaches the session. A stored verify result of a repo with
  submodules is from a run without them until its tree or its run key changes.
- **Rejected:** bringing commits in submodules back as bundles of their own, for now: each would need its own review and
  landing.

### `seed_depth` cuts the history of a new clone, which git fetch makes from a cut bundle (#448) {#D-733}

- **Decision (implementer):** the repo-only key `seed_depth = N` seeds the last N commits of the branch. Unset, a clone
  has all of it.
- **Whether git can do it:** `git clone` refuses a bundle whose history is cut, and `git clone --depth` of a full one
  ignores the depth (`TestGitClonesNoCutBundle`). `git fetch` takes a cut bundle when `.git/shallow` lists the cuts
  first. Checked with git 2.98 and Apple's 2.54. The in-container test runs with the image's git.
- **How:**
  - The host cuts the history in a throwaway repository that borrows the repo's objects, and bundles it from there. Refs
    under `refs/emu/cut/` name the cuts. The clone script lists those in `.git/shallow` and fetches.
  - The policy `base` gets a depth of its own and never lengthens the branch's history.
  - A sync sends the commits since the recorded host head, however many, so the synced branch joins the clone's history. The
    clone cuts only where it lacks a parent.
  - An export names the parents that a cut commit lacks as prerequisites. `git bundle verify` on the host then says
    what is missing, and `emu rm --archive` completes its bundle from the repo.
- **Reason:** a file deleted from the branch long ago was still in every clone.
- **Consequence:** history commands in the session stop at the cut. The import's verify run still starts from the whole
  history, since it shares one object store between branches.
- **Rejected:** a default depth: `git blame`, `git bisect` and merge bases would fail in repos that never asked for one.
  A depth for submodules: the host's own copy says how much of their history there is.

### The diff of a running session is made inside it, and another emu process reaches its VM by a file in the clone's bundle (#453) {#D-735}

- **Decision (owner):** `emu diff [repo]` shows a running session's commits and uncommitted changes against its seed. git
  runs inside the session's VM or container with the export scripts' hardening. The output is bounded in size and time
  and escaped as `emu review` does. The command takes no lock a session holds and writes nothing on the host. With no
  running session it refuses and names `emu review`.
- **Decision (implementer):**
  - A VM session writes `reach.json` into its clone's bundle once the workspace is in the guest, and removes it when the
    tool has ended. It holds the guest's address or the path of its VM's ssh socket (D-565). The other process pins the
    host key that this boot made (D-078), so a stale file reaches no other guest.
  - In a VM the script runs as the agent over the admin's login, without the agent's startup files. In a container it is
    a `docker exec` without the session's environment.
  - git reads through a copy of the index, in which untracked and unmerged paths have the empty blob for content. The
    script so stores no file content: a container's `/tmp` is memory the session shares.
  - The seed is the merge base of `HEAD` and what the host gave the clone: the commit in the clone's first reflog entry,
    the host commit on record, `refs/host/` and `refs/remotes/origin/`.
  - The script ends itself at 8 MiB or 60 seconds, since an ended `docker exec` client or ssh leaves the process
    running. The host enforces the same limits. Neither limit was measured.
- **Reason:** the repo is not mounted, and `emu import` waits for the session's end.
- **Consequence:** the session can forge everything the command shows. The docs say so, and the import stays the check.
- **Rejected:**
  - A helper container with the volume mounted: the VM routes have no counterpart to it.
  - The shared ssh connection of the session's start (`sshMux`): it is closed before the tool starts.
  - `emu_tree`, which the export uses: it stores every changed file as an object.

### A policy key names the Docker runtime of the containers that hold a session's work (#445; D-012 amended) {#D-736}

- **Decision (owner):** the global key `container_runtime` names a Docker runtime, such as gVisor's `runsc`. It is off by
  default and applies on a Linux host's container route alone, to sessions, verify runs and helpers. `emu run` refuses
  when `docker info` does not list the runtime. `emu doctor` says which runtime sessions use.
- **Decision (implementer):**
  - The option is added where the container route starts a container. `HardenArgs` stays without it, since a Linux VM
    session's container uses that list too (D-411).
  - The key forwarder, the MCP gateway, Squid and the registry proxy keep Docker's default. They run emu's programs, and
    the session reaches them over the network alone.
  - The helper that reads Docker's free disk keeps it too. The disk floor must hold when the runtime is broken.
  - A helper does not start when the policy cannot be read, because the key might be set.
  - The key is part of a verify result's key.
- **Not measured:** no test and no measurement used `runsc`. CI runs a session with the key set to
  `io.containerd.runc.v2`, which Docker lists beside its default.
- **Reason:** a kernel escape from a session on a Linux host reaches everything on it.
- **Rejected:**
  - `userns-remap` or rootless Docker: they are settings of the whole daemon, and emu could only report them.
  - Falling back to the default when the runtime is missing: the owner would run without the isolation asked for.
  - A `[repo]` key: a repo that fails in the sandbox would be the first to lose it.

### Debian packages a repo needs are a policy key, and emu writes the extension (#466) {#D-740}

- **Decision (owner):** `apt = ["NAME", ...]` in a `[repo]` table. emu generates an image extension that installs the
  packages on the base image. `apt` beside `image` is an error. An attended `emu run` offers the build when the image is
  missing; an unattended one refuses with the command.
- **Decision (implementer):**
  - The extension is `apt-<12 hex digits>`, from the digest of its Dockerfile. So "the list and the image differ" is "no
    image of that name", which every check of an extension already answers.
  - It is generated in memory from the policy file and has no directory under `images/`. `emu build --print NAME` shows
    it.
  - `emu build` of one brings the base up to date on macOS and then makes the Linux golden. It also removes the images
    of lists no `[repo]` table has.
  - A name must match Debian's package name syntax and must not end in `-`, which apt-get reads as a removal. Names go
    after `--`, with `APT::Cmd::Pattern-Only`, so apt-get reads none as a regular expression.
- **Reason:** one system library took a Dockerfile, a pins file, two builds and a policy edit.
- **Consequence:** the packages are unpinned, like the base image's apt line. A session's user, root filesystem and
  capabilities do not change (D-046).
- **Rejected:**
  - Installing on top of the repo's own `image`: a second way to order layers, for packages its Dockerfile can install.
  - One image per repo, named for it: a changed list would need its own state in every check, and two repos with one
    list would build it twice.

### Java, Ruby and .NET come as templates, and their registries through the registry proxy (#475; D-053, D-117 amended) {#D-741}

- **Decision (owner):** `image/extensions/` gets the templates `java` (Temurin, Maven, Gradle), `ruby` and `dotnet`,
  each download pinned by the vendor's own checksum. The registry proxy serves Maven Central, the Gradle plugin
  portal, RubyGems and NuGet, GET and HEAD only, with the bounds and the cache of the other registries. No image is
  published.
- **Decision (implementer):**
  - Every run with the registry proxy gets `EMU_REGISTRY_URL`. None of these clients takes a registry from a variable of
    its own that fits, so a settings file in each template reads this one. `./mvnw` has `MVNW_REPOURL`.
  - Maven gets a mirror of `central` alone and Bundler one of `https://rubygems.org` alone. Asking the proxy for a
    package of a private source would look its name up in the public registry, where anyone can register it.
  - NuGet has no mirror setting, and a repo's `nuget.config` often names nuget.org itself. `RestoreConfigFile` makes a
    restore read the template's file alone, which also carries the permission for plain HTTP that NuGet wants.
  - The proxy writes NuGet's service index itself. The real one names a publish address, and a repository signature
    address that NuGet refuses over plain HTTP.
  - A released Maven file is cached when its name starts with its artifact and version. Every other file but
    `maven-metadata.xml` is 404, snapshots included.
  - A repo table may not list `plugins.gradle.org`, `rubygems.org`, `www.nuget.org`, `central.sonatype.com` or
    `ossrh-staging-api.central.sonatype.com`. `repo.maven.apache.org` and `api.nuget.org` take no uploads and stay
    accepted.
- **Reason:** an owner of such a repo wrote a Dockerfile and listed registry hosts by hand, and the import gate could
  not install without `verify_allow`.
- **Consequence:** `./gradlew` cannot fetch its Gradle, so a session runs the image's `gradle`. A second Maven
  repository needs `allow_dev` and Java's own proxy properties. A restore of a repo with a private NuGet source asks
  nuget.org for the private names, where Maven and Bundler do not. Every start of Bundler's resolver downloads the 26
  MB version list whole, as the proxy forwards no range.
- **Rejected:**
  - `mirror.all` for Bundler and `RestoreSources` for NuGet: the first moves private sources too, the second loses the
    permission for plain HTTP when a repo's `nuget.config` clears its sources.
  - The settings files in the base image: it has none of these tools.

### Documentation hosts are a preset a repo turns on, and a host needs proof to be on it (#478; D-019 amended) {#D-745}

- **Decision (owner):** `allow_presets = ["docs"]` in a `[repo]` table, off by default. A host is on the list only when
  its own documentation or an unauthenticated read shows that it takes no uploads and serves no user content.
- **Decision (implementer):**
  - The list is `doc.rust-lang.org` and `docs.python.org`. `docs/reference/allowlist.md` records how each was checked.
  - `docs.rs`, `pkg.go.dev` and `hexdocs.pm` show text anyone can publish as a package. `pkg.go.dev` and
    `developer.mozilla.org` also store what a visitor sends their playgrounds. All four stay off.
  - The hosts reach the proxy as the repo's `allow_dev` hosts do (D-182, D-188), on `dev` alone.
  - `emu policy check` and `emu policy show` name the preset.
- **Reason:** with a held key the provider's web search is off by default, so a session could not look up a library.
- **Consequence:** the list is part of the binary. A host that starts to take uploads stays on it until a release drops
  it.
- **Rejected:** `allow_dev` lines to copy from the documentation, which go stale in owners' files.

### The image route serves ghcr.io too, chosen by the `ns` query (#473; D-430 amended) {#D-746}

- **Decision (owner):** the image route also serves public images of `ghcr.io`: anonymous GET and HEAD alone, with the
  token exchange inside the proxy and its scope limited to a pull.
- **Decision (implementer):**
  - containerd adds `ns=REGISTRY` to what it asks of a mirror. The route picks the registry by it. Without the query it
    is Docker Hub; an unknown name, or two names, is 404.
  - Kept tokens are filed by registry and repository, so one registry never gets the other's token.
  - dockerd's `registry-mirrors` covers Docker Hub alone. For `ghcr.io` the session's engine gets
    `certs.d/ghcr.io/hosts.toml`, with the capabilities `pull` and `resolve`. dockerd 29 reads it with the containerd
    image store, its default for a new data directory. BuildKit in the engine reads it too.
  - A rootless engine looks for `certs.d` below its `XDG_CONFIG_HOME`. That directory is now `/etc/emu-docker/config`,
    root's, so nothing of the agent's chooses where the engine pulls from.
  - `ghcr.io` and `pkg-containers.githubusercontent.com`, where it redirects blob downloads, join `allow-goproxy.txt`. A
    `[repo]` table may no longer list them, as it may not list Docker Hub's (D-182).
- **Consequence:** a `[repo]` table that lists `ghcr.io` fails to load. A private `ghcr.io` image needs the global
  `allow_dev`, which also opens a push.
- **Rejected:**
  - A listener for each registry: another port through the proxy VM and the session's tunnel for each one.
  - A path prefix for each registry (`override_path`): the `ns` query comes with every request already.

### A repo declares services, which emu starts in the session's own Docker engine (#473; D-046 amended) {#D-747}

- **Decision (owner):** `[repo."PATH".services.NAME]` with an image, a port, an environment and an optional readiness
  command. The services run in the session's own engine, so they need `docker = true` and the Linux VM route. emu starts
  them before the tool and says what is not ready. A verify run gets them with `verify_docker`. The environment is
  policy text and holds no secret.
- **Decision (implementer):**
  - One script starts all services at once over the admin's login (`internal/service`). A service has 60 seconds to
    become ready after its start, and its pull 10 minutes.
  - Without a readiness command the port is asked. The engine's port forward accepts a connection while nothing listens
    behind it and then closes it, so a service is ready once a connection stays open for a second or brings data.
  - A session starts without a service that is not ready, with a warning. A verify run is not run, since its result
    would say nothing about the commit.
  - The declarations are part of the verify run's key.
  - The secret rule of `env` refuses names such as `POSTGRES_PASSWORD`, which database images require. A
    service's environment is checked for token-shaped values alone.
  - One port, the same inside and outside, from 1024: the engine is the agent's, which may not listen below that.
- **Reason:** the agent or the owner set the same database up again in each repo.
- **Consequence:** an `llm` session has no image source, so its services do not start.
- **Rejected:**
  - A helper such as `emu-pg` for each service: it would serve every Linux route, at the cost of a program per service.
  - Refusing the session when a service is not ready: the agent can often repair or do without it.
  - Restarting a service that exits: the reason for the exit would be lost to the agent.

### Private npm and PyPI registries are kinds of credential, and the forwarder rewrites their documents (#472; D-116, D-117, D-660 amended) {#D-748}

- **Decision (owner):** a `[credential]` kind for private npm and PyPI registries. The absolute file URLs of an index
  document are rewritten to the forwarder and limited to the declared host and paths. Bodies and trailers have the
  bounds of the git kind. Publishing is refused.
- **Decision (implementer):**
  - Two kinds, `npm` and `pypi`. They differ in their documents' media types, in the encoded slash npm sends in a scoped
    name, and in how the session's client is pointed at the forwarder.
  - The forwarder makes each upstream request itself, from the path, the query and four headers. No body and no trailer
    passes.
  - An answer whose media type is an index document's is streamed with `https://HOST/` replaced by the credential's
    address. The path rule then applies to every file the client asks for. Any other answer is a file and passes
    unchanged.
  - `scopes` is required for npm, and the session gets `npm_config_@SCOPE:registry`. Of npm's settings only this one
    replaces an address in the repo's `.npmrc`. Its name is no shell identifier, so a VM session's tool script hands it
    to `env`.
  - The session gets no Python variable by itself. pip has no index per package, and an extra index lets a public
    package of the same name win. The owner names the variable in `url_env`.
  - npm would record the forwarder's address in `package-lock.json`, so such a session sets
    `omit-lockfile-registry-resolved`. For `uv.lock` the clean filter of D-118 maps the address back.
  - A redirect to another host goes to the client. The forwarder reaches the declared hosts alone.
- **Measured:** npm 11, pnpm 10, pip 26 and uv installed from a fake registry through the forwarder's handler on the
  development host. `npm publish` got the refusal. No real private registry was asked.
- **Consequence:** `npm ci` fails on a lockfile that holds the registry's own addresses, until it is written again
  without them.
- **Rejected:**
  - The registry proxy with a token: it is shared by every session of the instance, and its cache would hold private
    packages.
  - Reading the scopes from `paths`: a GitLab project's path names no scope.

### Linux hosts get release tarballs, and `emu install` there schedules nothing (#428; D-179, D-180 amended) {#D-750}

- **Decision (owner):** a release has a tarball for `linux_amd64` and one for `linux_arm64`, each with a checksum and an
  attestation, and the docs name `just go-bins` for a build from source. `emu install` on Linux copies the files and
  prints how to schedule `emu reap`. It installs no unit.
- **Decision (implementer):**
  - Each Linux tarball is built on a runner of its own architecture, which then runs it. The binaries are static
    (`CGO_ENABLED=0`), so the runner's C library does not limit the distributions they run on.
  - It holds `emu`, `emu-taskctl` and the two Linux `emu-precheck-*` helpers. The Swift tools and the macOS guest's
    helper have no use there.
  - One job attests and attaches every tarball after all builds passed. A release never holds a part of them, and the
    build jobs need no write permission.
- **Reason:** `go build ./...` with several packages writes no binary, and a bare `go build ./cmd/emu` lacks the helpers
  that hold its hash. A Linux user had no documented way to a complete emu.
- **Rejected:**
  - Cross-compiling both on one runner: the arm64 binary would ship without having run.
  - A systemd user timer installed by `emu install`: a host may use cron or neither, and the job needs the `DOCKER_*`
    settings the owner's sessions use.

### `emu setup` takes a new host to its first session, one skippable step at a time (#425) {#D-751}

- **Decision (owner):** one command runs the steps a new user did by hand: install, `PATH`, images, model key, checks. A
  step that is done is skipped, so a run that failed goes on where it stopped. The key prompt does not echo, and the env
  file has mode 600 before anything is written to it. No shell file is edited without a yes. The macOS VM route, which
  needs sudo, stays a separate setup.
- **Decision (implementer):**
  - Whether a step is done comes from the checks of `emu doctor` (`hostSteps`, shared with `emu upgrade`). No state file
    records progress.
  - After the install, each step runs the installed `emu` as a child, with the command an owner would type. A failure
    shows the command to repeat.
  - The image step starts with `emu vm golden linux` while no build bundle exists. With published images that is all. A
    checkout gets the bundle alone, then `emu build refresh` and the golden.
  - It works on Linux too, where the image step is `emu build refresh`.
  - The key is recognized by its prefix: a Claude token or an Anthropic API key. Other agents have `emu login add` or a
    line in the env file.
  - Under `--no-input` the steps that need no answer run. The key step refuses.
- **Reason:** the Quickstart had four stages and an env file to edit, against an install and a login for a bare CLI.
- **Rejected:**
  - `vm_dir` as a question: its default works on an APFS home volume, and `emu vm golden linux` says when it does not.
  - Running the steps inside the process: the proxy VM's supervisor would run from the unpacked directory, which the
    owner may delete.

### `emu upgrade` runs from the new build and takes the steps whose inputs changed (#426) {#D-752}

- **Decision (owner):** one command, run from the new build, does what an upgrade needs on this host. It looks for live
  sessions and unexported work first and stops there. The step that uses sudo asks. It shares its steps and its checks
  with `emu setup` and `emu doctor`. Fetching the new build stays manual.
- **Decision (implementer):**
  - The check for work comes before the install, so the emu that made a clone is still the installed one and can export
    it. A clone with no record of its session's start stops the upgrade as well: an emu from before that record made
    such clones, and the new reaper deletes them.
  - The macOS golden is out of date when `emu vm golden provision` would make another (`MacGoldenStale`). That includes
    a change of the host's Xcode. A host that cannot answer keeps its golden, with a warning.
  - A no to sudo leaves out the pf helper and the provisioning that needs it. The rest of the upgrade runs.
  - On macOS the proxy VM is stopped after any other step, because a running one keeps the images it booted with.
  - Profiles of lead agents are left alone: `emu lead` writes them again at each launch.
- **Reason:** the owner had to match the release to a list of steps, or run two more checks per repo to learn which
  apply.
- **Rejected:**
  - Downloading the release: it needs a way to verify the download, and the clone and the tarball differ.
  - Asking before the provisioning: `emu upgrade` was the request, and the run says how long it takes.

### Eight Linux VM slots, with a second Squid in the proxy VM for the last four (#435; D-400, D-402 amended) {#D-755}

- **Decision (owner):** eight Linux VM slots, with the memory admission of `vm_mem` as the real limit. A count derived
  from the host comes later.
- **Decision (coordinator, reversible):** a second Squid beside the first has the listeners of the slots above the
  fourth. Each listener keeps meaning one slot, profile and class (D-186, D-188).
- **Decision (implementer):**
  - The second Squid is a container of its own, the service `proxy-2` of the proxy VM's override. It extends the `proxy`
    service of `compose.yaml` and replaces the configuration, the log volume, the address and the ports.
  - One generator renders both configurations. The rules name every slot's listeners, so only the `http_port` lines
    differ.
  - It runs in the proxy VM alone, which serves both VM routes (D-511). A Linux host has no VM slots to use (D-512).
  - Its listeners take the container ports 3250-3325, after the image route's 3248 and the GitHub route's 3249. No
    port moves.
- **Reason:** Squid opens at most 128 listeners, a constant compiled in (`MAXTCPLISTENPORTS`, `src/anyp/PortCfg.h` of
  Squid 6.14, the version in the pinned image; Ubuntu's packaging does not set it). The six slots had 119 already.
- **Consequence:**
  - The host publishes no new port. `EMU_PORT_BASE` still takes 1024 to 65416.
  - The proxy VM keeps its 2 GB. The second Squid has the first one's limits, 256 MB and half a CPU. Its idle memory
    was not measured before this change; the integration test prints it. Docker runs a small forwarding process for each
    published port, so 76 more.
- **Rejected:**
  - Fewer listeners for each slot, with the class set by a rule for each session: a session's class would be decided at
    run time.
  - A Squid built with a higher constant: emu would publish and update a Squid image of its own.
  - Both processes in one container: one health check and one restart policy would stand for two processes.

### A listener that Squid skips fails its health check (#435) {#D-756}

- **Decision (implementer):** a unit test refuses a rendered configuration with more than 120 listeners. The health
  check of each Squid asks the last listener of its configuration. The integration test on the pinned image connects to
  every listener and fails on Squid's warning.
- **Reason:** Squid logs a warning for each listener above its limit and goes on without it. The skipped ones are the
  last ones of the file, so the old probe of the first port would have passed.
- **Rejected:** a health check that greps Squid's log for the warning: the log is rotated away.

### The proxy VM's two Squids are read, reloaded and watched as one (#435; D-464, D-465, D-511, D-662 amended) {#D-757}

- **Decision (implementer):**
  - Each Squid has a log volume of its own and rotates its own log. `emu denied` and `emu allowed` read both and sort
    the entries by time. If one log cannot be read, the command fails.
  - A change of the per-session hosts is parsed by both Squids before the first rereads its configuration.
  - The supervisor's probe asks one listener of each. Three rounds in a row that either leaves unanswered stop the VM.
- **Reason:**
  - With one shared log, a rotation by one Squid would leave the other writing to the renamed file, which its own
    rotation then replaces.
  - A reload that failed on the second Squid after the first had taken it would leave a refused session's hosts on the
    first.
- **Consequence:** while one Squid is down, no session with repo hosts starts, whichever Squid serves its slot.

### The proxy VM's supervisor raises the open file limit for the relay's ssh (#435) {#D-758}

- **Decision (implementer):** `emu vm proxy serve` sets its soft limit of open files to 10240, which its children
  inherit.
- **Reason:** the relay is one ssh with a listening socket for each port of `proxy.VMRelayPorts`, now 193, and one more
  descriptor for each connection of every session. macOS starts processes with a soft limit of 256. Go raises the limit
  of its own process and gives a child the original one.
- **Rejected:** a second relay ssh for the second Squid: each would still have the limit of 256.
