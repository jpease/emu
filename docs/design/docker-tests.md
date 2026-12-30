# Design: Docker-backed tests for a session's repo (#44)

Status: proposal, revised after the spike. Step C6, the image route of section 6, is built (D-430 to D-432). On the
engine-VM shape the owner chose (#62: one Linux VM per session), Docker in a session and in verify is built on the
Linux VM route without the sidecar (#111, D-470 to D-476); section 13 says what that shape changed in this design.

- The owner chose to run a spike first (comment on #44). It ran on the host on 2026-12-13 on Docker Desktop 29.10.1;
  section 11 holds its results. They replace the inferences of the first draft that the spike measured, and settle
  which daemon runs in the sidecar: rootless Docker (section 8, decision 3).
- This revision also takes in the review of the first draft (the review comment on #44): the image route's shape
  (section 6), where the nested self-check's image comes from (section 5.1), the missing volume reaper and the Linux
  host (section 7.2), the amendments the feature needs (section 8, decision 10), the image route waiting for the
  owner's decision (section 9), and verify's daemon as a separate opt-in (section 5.2).
- One owner decision is now open: (A) the relaxed rootless-Docker sidecar on the shared Docker Desktop kernel for
  opted-in repos, or (B) the engine VM first (D-012). Section 8 states it with a recommendation; section 9 gives a
  plan and a size for each.

Part of #38.

The problem in one line: a session has no Docker daemon, so a worker cannot run testcontainers, `docker compose`
stacks, image builds or boot checks, and "fully tested in emu" falls back to the owner's host or CI (#44).

How to cite: a task of this design cites it by section number and heading, for example "docs/design/docker-tests.md
section 5.1 (option 1)". Section numbers are stable; a section that stops applying keeps its number and says what
replaced it, and new sections go at the end.

Evidence used:

- the code at commit `7ba813c`: the session's `docker run` (`containerArgs` in
  `internal/driver/docker/session_plan.go`) and its proxy exclusions (`noProxy` there), the hardening every container
  gets (`hardenArgs` in `internal/driver/docker/docker.go`) and its pin (`TestContainerArgsHardening` in
  `internal/driver/docker/emu_test.go`); the session network (`networkCreateArgs`, `createSessionNet` and
  `sweepSessionNetworks` in `internal/driver/docker/sessionnet.go`); the address pools (`proxy.Pools.Session`, `Keys`
  and `Verify` in `internal/proxy/netpool.go`); the egress self-check (`selfCheckScript` and `runSelfCheck` in
  `internal/driver/docker/selfcheck.go`); the sidecars (`keyArgs`, `startSidecar`, `orphanSidecars` and
  `reapSidecars` in `internal/driver/docker/keyproxy.go`, `mcpArgs` in `internal/driver/docker/mcpgw.go`); the verify
  run (`verifyArgs`, `createVerifyNet` and `fetchErrors` in `internal/driver/docker/verify.go`); the registry proxy
  (`internal/goproxy/registry.go`); the import's path rules (`rules` in `internal/importer/importer.go`); the task
  profile key (`internal/policy/policy_task.go`);
- DECISIONS.md: the three the issue cites, D-012 (dedicated engine VM, deferred), D-020 (no credentials and no git
  remote in the workspace) and D-092 (a policy file that cannot restrict what it names is an error); and the entries
  they and the code lead to: D-001, D-003, D-005, D-006, D-007, D-010, D-011, D-013, D-014, D-015, D-018, D-019,
  D-022, D-027, D-029, D-044, D-045, D-046, D-053, D-055, D-056, D-076, D-100, D-111, D-116, D-117, D-123, D-127,
  D-130, D-136, D-137, D-139, D-145, D-147, D-148, D-155, D-159, D-161, D-163, D-180, D-181, D-182, D-183, D-187;
- docs/security.md (the threat model: "Container", "Egress", "Checks on imported commits", "What a session cannot do",
  "Shared kernel"), docs/reference/doctor.md ("Checking the host"), docs/design/host-tasks.md (the task model);
- the spike of 2026-12-13 on Docker Desktop 29.10.1 (section 11). Its raw output stays with the spike report on the
  host and is not in the repository. Results it measured are cited as "spike, section 11.N".

Nothing was run for this document itself: the session that wrote it has no Docker engine. A statement that rests on
neither the code, a decision, nor the spike is marked [INFERENCE].

## 1. Problem and goal

### 1.1 Problem

A session has no Docker daemon and no socket (docs/security.md, "What a session cannot do"; D-046). A repo therefore
marks host-only every stage that needs one: `docker compose` (up, config checks, end-to-end stacks), `docker build`,
`run`, `exec` and `info`, boot checks of built images, compose lanes, conformance runs and cross-platform checks in
containers. The worker cannot run those stages or iterate on their failures, and the import's verify cannot run them
either, so emu's only gate on imported code (D-056, D-130) skips them. The repo's gate "stops at the first stage that
needs Docker" (D-045), and those stages first run on the owner's host or in CI, after review.

The one supported substitute is a server installed in the session's own image and started as a process: the
`web-test` extension's `emu-pg` starts PostgreSQL (D-053, docs/security.md). That covers a database. It does not cover
a library that starts containers by itself, a compose file or an image build.

### 1.2 Goal

For a repo whose owner opts in, and for the chosen option:

1. a repo whose tests use testcontainers (or a compose stack) passes them in a task (`emu task start`, D-123);
2. egress stays limited to emu's proxy, with the session's own allowlist (D-011, D-019, D-027);
3. nothing in the session, and nothing the session starts, reaches the host's Docker daemon or its socket;
4. the security properties of docs/security.md's "Model" table hold for every repo that does not opt in, unchanged.

Acceptance of #44, restated: a DECISIONS.md entry records the decision with the threat model of section 4, and for the
chosen option the three conditions of goal 1 to 3 are shown by an integration test and by one live task run (section
9, steps C8 and C10).

### 1.3 Not in scope

- **The macOS VM route.** The guest is macOS and has no Linux kernel to run containers (D-001, D-003). An Apple-route
  repo that opts in is refused, not silently served (section 7.1).
- **Publishing images.** Nothing pushes an image anywhere. A session's images die with it (section 6).
- **The owner's own engine.** No session, task or verify run uses the host engine's image store, contexts,
  credentials or networks.
- **Docker for the lead agent.** The lead agent is confined (D-147) and starts tasks only; it gains nothing here.

## 2. Current behavior, with evidence

### 2.1 The session container

`containerArgs` (`internal/driver/docker/session_plan.go`) builds every session's `docker run`. It adds `hardenArgs`
(`internal/driver/docker/docker.go`): `--cap-drop ALL`, `--security-opt no-new-privileges`, `--read-only`, `--user
1000:1000` and a 1 GiB `/tmp` tmpfs. It caps memory (6 GiB by default), CPUs and processes (`--pids-limit 2048`), and
mounts only the repo's workspace and HOME volumes (D-006, D-010). It passes no seccomp option, so the engine's default
profile applies.

`TestContainerArgsHardening` (`internal/driver/docker/emu_test.go`) pins this: it fails when the arguments hold
`--privileged` or `docker.sock`. No Go file mounts an engine socket or sets `DOCKER_HOST` for a container: its only
uses are the environment the reaper's scheduled job is installed with (`internal/cli/install.go`, `reapcheck.go`,
`doctor.go`).

**Measured: today's session cannot create a namespace, and seccomp is the only barrier** (spike, section 11.2). With
`hardenArgs` reproduced exactly, a container has no effective or bounding capabilities, `NoNewPrivs 1` and a seccomp
filter, and every `unshare` of a user, mount or network namespace fails with `Operation not permitted`. Adding only
`--security-opt seccomp=unconfined`, with capabilities still empty and `no-new-privileges` still set, makes
`unshare -U -r` succeed. The kernel allows unprivileged user namespaces; the engine's default seccomp profile is what
stops a session from reaching them. This matters for section 4: most of the kernel's attack surface that container
escapes have used is reached through an unprivileged user namespace.

### 2.2 The network and egress

- Each session gets its own `--internal` network with an isolated gateway (`networkCreateArgs`,
  `-o com.docker.network.bridge.gateway_mode_ipv4=isolated`; D-011). It has no default route; the only way out is
  Squid, which joins the network.
- The network's /28 comes from the slice of the profile's pool that the session's class owns (`createSessionNet`,
  `proxy.Pools.Session`). Squid tells a session's class, and with it the allowlist it serves, by the source address
  (D-027, docs/security.md "How Squid tells sessions apart"). A repo's own hosts reach it by per-session ACLs on the
  same subnet (D-182).
- Squid refuses private destinations on every allow rule (D-019, "Amended (#338)"). So a client that sends a request
  for a name on the session network through `HTTP_PROXY` is refused; `noProxy` lists the names a session reaches
  directly: loopback, the proxy, the registry proxy when it has one, the key forwarder and the MCP gateway.
- Package registries are reached only through `emu-goproxy`, a read-only proxy that answers GET and HEAD
  (`internal/goproxy/registry.go`; D-111, D-117). Their hosts are on no session's list, because an allowlist by host
  cannot tell a download from a publish (D-117, "Reason"). An `llm` session has the
  registry proxy only with its repo's `llm_registry`, and then no image route (D-641).
- A task starts on `--net llm` unless the repo's `task_net` key gives its tasks `dev` (D-127,
  `internal/policy/policy_task.go`). A caller cannot widen it (D-137).
- Before the tool starts, `runSelfCheck` runs `selfCheckScript` in a helper on the session's network: direct TCP and
  external DNS must fail, the network's `.1` must not answer, foreign listeners must refuse, and each CONNECT must get
  its profile's status. Any failure refuses the session (D-011, "Start-time self-check").

### 2.3 Sidecars and cleanup

A session can already have two sidecar containers, started by `emu run` before the session and labelled
`emu.session`: the key forwarder (`keyArgs`, 256 MiB, 1 CPU, 64 processes) and the MCP gateway (`mcpArgs`, 128 MiB).
Both get `hardenArgs`, a second network of their own and the session's deadline (D-022, D-029). `orphanSidecars`
picks a sidecar whose session is gone, `reapSidecars` removes it, and the watcher removes the sidecars and network when
the session ends (D-014). `emu run`'s start sweeps leftover session networks (`sweepSessionNetworks`).

**Volumes are not reaped.** D-159: every container, sidecar and network carries `emu.instance`, and "Volumes are not
reaped and carry no label". Nothing removes a leftover volume today; the only per-run volume is verify's anonymous
`/work`, which `--rm` removes with its container (`verifyArgs`).

**The reaper is a macOS LaunchAgent.** `com.emu.reap` runs `emu reap` every 10 seconds (D-013). On Linux emu installs
no scheduler; `emu doctor` looks for a crontab entry or systemd user timer that runs `emu reap` and suggests one
(docs/reference/doctor.md, "Checking the host"). The watcher runs on both (D-161). So on a Linux host the backstop
behind the watcher exists only if the owner set it up.

There is no long-lived supervisor, by decision (D-013, D-014); D-013 says to revisit that "if the engine-VM or
in-session Docker epics (#127, #128) are un-deferred".

### 2.4 Verify

`emu import` runs the repo's `verify` command on each imported branch (`verifyArgs`, `createVerifyNet`): a fresh
container from the session image with `hardenArgs`, the repo's caps, `--pids-limit 2048`, 30 minutes, no HOME or
workspace volume, no keys, and a network whose only other member is `emu-goproxy` (D-056, D-181). `fetchErrors`
counts the registry proxy's 5xx answers to the run's subnet from the proxy's own log, which branch code does not
write (D-181). The result is a flag, never an approval, keyed by commit, tree and command (D-130). `emu-verify` runs
the same command inside the session as advice (D-145).

### 2.5 The engine and its kernel

The container route has one backend, Docker (D-005). On macOS that is Docker Desktop: every session shares its single
Linux VM kernel with Squid, the key forwarders and every other container on the machine, and Docker Desktop shares
`/Users`, `/Volumes`, `/private`, `/tmp` and `/var/folders` with that VM by default (D-012; docs/security.md "Shared
kernel"). On a Linux host the container route runs on Docker Engine (docs/reference/doctor.md, "Checking the host";
D-161), whose kernel is the host's own [INFERENCE: how Docker Engine runs, not checked here]. A kernel escape lands in
the Docker Desktop VM on macOS and on the host itself on Linux.

The spike's engine (section 11.1): Docker Desktop 29.10.1, kernel 7.0.14-linuxkit, cgroup v2, the builtin seccomp
profile, no AppArmor, no SELinux, no userns-remap, and the containerd snapshotter.

D-012 records what Docker Desktop on a personal plan cannot offer: Enhanced Container Isolation (Business plan), Kata
(no KVM), Sysbox (not installable), userns-remap (conflicts with the containerd image store), gVisor (unsupported) and
AppArmor (absent). Its un-defer triggers include "the in-session Docker epic is wanted (#78 is its precondition)".

### 2.6 Decisions this feature reopens

- **D-046** decides there is no daemon in a session: "A daemon or its socket in the session would break the isolation
  (no caps, no-new-privileges, read-only root)". It rejects a supervised service-container feature as "a larger feature
  that no case requires". #44 is that case.
- **D-145** rejects a container the host runs at the agent's request: "A second container would also run outside the
  session's caps, at the agent's demand".
- **D-012**'s trigger above fires when this is wanted.
- **D-117** keeps registry hosts off session lists; image registries are the same kind of host.
- **D-020** keeps credentials out; an engine's registry login is a credential.
- **D-092** makes a policy entry that cannot do what it names an error; a Docker key on a route that cannot serve it
  must fail, not be ignored.
- **D-159** leaves volumes unlabelled and unreaped; the sidecar needs volumes.
- **D-127**, **D-100**, **D-130** and **D-163** need amendments; section 8, decision 10 lists them.

### 2.7 What the import shows a reviewer today

The import's path rules (`rules` in `internal/importer/importer.go`) list build files for review under "build, CI or
toolchain": `Makefile`, `justfile`, `build.rs`, `package.json`, `Cargo.toml` and others. `Dockerfile`,
`Containerfile` and compose files are not on that list; a change to them is listed only when it falls under another
rule (a dotfile, a symlink). The owner runs them on the host when the repo's host-only stages run.

## 3. What Docker-backed tests need

What a repo's Docker-backed tests need from whatever serves them, with what the spike showed for each (section 11.4):

1. **An engine API** the client reaches through `DOCKER_HOST` (the docker CLI, the compose plugin, testcontainers
   libraries). Measured: the docker CLI, compose and testcontainers-go v0.45.0 in a session with today's profile
   drove a sidecar's daemon over a socket on a shared volume.
2. **Image pulls by name**, usually by tag. testcontainers also starts a helper image of its own, the resource-reaper
   container. Measured: the reaper ran unprivileged in the nested daemon.
3. **Mapped ports the test process can reach.** Measured: published ports listen in the sidecar's network namespace,
   so testcontainers needs `TESTCONTAINERS_HOST_OVERRIDE` set to the sidecar's name.
4. **Bind mounts of repo paths.** A compose file's `./data:/x` and a testcontainers file mount resolve the path on
   the engine's file system. Measured: with the workspace volume at the same path in session and sidecar, a compose
   bind served the session's files and a nested write came back owned by uid 1000. The reaper mounts the socket path
   it reads from `DOCKER_HOST`, so the socket must be at the same path in both containers too.
5. **Container networks and DNS** between the containers of one stack. Measured: compose service-to-service names
   resolve.
6. **Some outbound traffic from containers.** Measured: through `HTTP(S)_PROXY` to Squid only.
7. **Disk.** Measured for one small build plus one pulled base image: 120.1 MB on the daemon's overlayfs with the
   containerd snapshotter. A real stack takes more [INFERENCE].
8. **BuildKit for `docker build`.** Measured: the default `docker build` with a cache mount works against rootless
   Docker; against Podman the CLI's BuildKit path fails (section 11.3).
9. **Resource limits on nested containers.** Measured: nested `--memory` and `--cpus` are accepted and not enforced
   on either daemon (section 11.4). A test that asserts on them misbehaves.

## 4. Threat model

### 4.1 Actors and what each controls

- **The agent in a session.** It may be prompt-injected by anything it reads: repo files, dependency code, web pages,
  issue text staged with `--issue`, `--pr` or `--issues` (D-055, D-100). It runs any process as uid 1000 in the session,
  writes the workspace and HOME, and sends any CONNECT its profile's list allows; on `dev` it also reads GitHub through
  the registry proxy (D-710), so it can fetch published exploit code. It can iterate (run, read the result, change the
  attempt) for up to the session's 8 hours. Under options 1 and 3 it also holds the whole API of its daemon: it starts
  any image with any options the daemon grants.
- **A malicious branch.** Code that `emu import`'s verify runs (D-056). It is whatever the verify command calls, and
  the branch can change those scripts. Under option 2 it drives the verify daemon as fully as the agent drives one
  under option 1. It cannot iterate: it gets one run per import, with no web proxy, and its output reaches only the
  last 8 KiB of the verify report. Imports also run unattended, after every clean schedule run.
- **Session text.** Text the session writes and the lead agent or the owner reads (D-123: review output, verify
  output, the handoff note). No option adds a new field the host reads; daemon output reaches the host only inside
  the verify output tail, which is already marked untrusted.
- **The lead agent.** It starts tasks with a name, base and prompt only (D-137). It must not be able to turn Docker
  on: the switch is host policy (section 7.1).

### 4.2 Assets

| # | Asset | Why it matters |
|---|---|---|
| A1 | The host engine and its socket | Control of every container (Squid, forwarders, other sessions) and every path the engine can mount, which on Docker Desktop includes the shared host folders. |
| A2 | The engine's kernel | An escape reaches A1 and everything in A3 to A5 at once (section 2.5). |
| A3 | The egress boundary | The internal network, Squid's per-source lists, no external DNS (D-011, D-019, D-027). |
| A4 | Other sessions | Their networks, workspaces and the key forwarders holding provider keys in memory (D-022). |
| A5 | The engine's disk and memory | Shared by every session; the free-space floor guards the disk (D-015). |
| A6 | The import gate | A verify result is a flag, never an approval (D-130). |
| A7 | Registry credentials | The owner's engine logins; no session may hold one (D-020). |

### 4.3 What crosses to the host

| | Today | Option 1 | Option 2 | Option 3 |
|---|---|---|---|---|
| Engine socket reachable from agent-run code | no | no: a daemon of its own in a separate container (spike 11.5) | no: a daemon of its own per verify run | no, if the runtime nests a daemon |
| Agent-run code gets namespaces and capabilities inside a user namespace | no (spike 11.2) | yes, in the sidecar, driven interactively (spike 11.5) | yes, in the verify sidecar, by branch code, once per import | yes, in the session container itself |
| Agent-run code without a seccomp filter | no | yes under the measured flags; bounded by a custom profile under option A's narrowing (section 5.1) | same | depends on the runtime |
| A kernel escape lands in | the engine (Docker Desktop VM, or the Linux host) | the same, unless the engine VM (D-012) holds it | the same | the same, through the runtime's surface too |
| New outer-engine flags | none | the five relaxations, on one sidecar per opted-in session | the same, on one sidecar per verify run of a repo that opts verify in | on every session of an opted-in repo, plus a host runtime install |
| New egress | none | none: the sidecar is served as the session (spike 11.4) | none: the verify network holds only the registry proxy | none |
| Image pulls | none | through the read-only image route (section 6) on `dev` | through the same route | through the same route |
| Host files | none | none: no host path is mounted (spike 11.5) | none | none |

### 4.4 Attacks, and what each option leaves

**T1: reach the host engine.** Today the session has no socket and no engine address. Under each option the daemon
the agent drives is a separate process, in its own container (1, 2) or nested in the session (3), with its own image
store and networks. Measured (spike, section 11.5): a nested `-v /:/x` lists the sidecar's own file system, with
`/Users` and `/Volumes` absent; no host path is reachable through the API. No option mounts a host path into the
daemon. What is left is T2.

**T2: escape through the kernel.** This is the change the feature makes. Today agent code meets a kernel with no
capabilities, the default seccomp filter and no namespaces (spike, section 11.2). The relaxed sidecar gives
agent-chosen code, on the same kernel (spike, sections 11.5 and 11.6):

- processes with no seccomp filter (the daemon's own, and any nested container the agent starts with
  `seccomp=unconfined`: measured on Podman, [INFERENCE] on rootless Docker);
- unprivileged user namespaces with every capability inside them, which open mount, overlayfs, tmpfs and proc mounts,
  new network namespaces with their netfilter tables, network devices, and tun/tap devices;
- the `/proc` and `/sys` paths Docker normally masks;
- uid and gid maps written through the setuid and setgid file capabilities of the uid-map helpers.

That is the code most published container escapes have used [INFERENCE: from the class of known bugs; none was tried].
An escape from the sidecar lands where a session escape lands today (section 2.5): in the Docker Desktop VM with the
shared host folders, Squid and every key forwarder, or on the Linux host. What changes is how much kernel code agent
code reaches on the way. Per option:

- option 1: the widest exposure in time and in control (8 hours, interactive, the web proxy on `dev`);
- option 2: the same kernel surface, reached by static branch code once per import, with no web proxy; a public
  exploit needs no feedback, so this narrows the attacker, it does not close the surface;
- option 3: the same surface inside the session itself, plus the runtime's own code on the host.

A custom seccomp profile for the sidecar narrows the second half of the list but not the first (section 5.1). The
defence that removes T2's blast radius is a kernel that holds nothing else: D-012's engine VM (no host mounts, only
emu's containers), section 8's option (B).

**T3: get around egress.** Measured (spike, section 11.4) on an internal network with Squid as the only way out: the
sidecar has no direct egress; nested containers have no external DNS (SERVFAIL) and no direct TCP; they reach the
internet only through `HTTP(S)_PROXY`; and Squid sees nested traffic and pulls from the sidecar's own address. So the
sidecar, with an address from the session's slice, gets the session's list and nothing more (D-027, D-182). Nested
containers resolve and reach the proxy and the session by name; on a real session network they also reach the key
forwarder and the MCP gateway [INFERENCE], which the session itself already reaches, so they gain nothing the session
lacks. Section 5.1 extends the self-check to run from inside a nested container, so a daemon that breaks this refuses
the session.

**T4: publish through a registry.** In the spike the daemon pulled through Squid with `HTTPS_PROXY` set on the
sidecar, from the default registry's API, token and content-delivery hosts (spike, section 11.4). That works only
with those hosts on the session's list, and then `docker push` with a token planted in the content the agent reads
would publish the repo's code or the session's data: the risk D-117 closed for package registries. The design gives
the daemon no proxy variables and serves images through a read-only route of the registry proxy (section 6), with no
registry host on any session list. No option needs a registry login, so none holds one (A7, D-020).

**T5: carry data out in image names.** A pull names a repository and tag that the upstream registry sees. Branch code
and a `dev` session can already do the same with package names (D-181, "Consequence"). On `llm` the daemon gets no
image route (section 8, decision 4), so no lookup leaves.

**T6: exhaust shared resources.** Nested `--memory` and `--cpus` are accepted and not enforced: rootless Docker runs
without cgroups and the cgroup mount is read-only (spike, section 11.4). Each nested container sees the sidecar's own
`memory.max` and `cpu.max`, so the sidecar's caps bound every nested container; that they bound the sum of all of them
follows from the cgroup tree [INFERENCE: one cgroup holds the whole sidecar]. A runaway nested container hits the
sidecar's memory cap, and the kernel's out-of-memory killer may then kill the daemon too [INFERENCE]. The sidecar's
`--pids-limit` bounds processes. Image layers go to a volume on the engine's disk, which the free-space floor measures
and enforces (D-015), with the documented overshoot of up to about 3 GB under a full-speed write (D-014). Memory is
the new cost: section 8, decision 5.

**T7: persist into a later session.** With the daemon's storage removed at the session's end (section 5.1), a
poisoned image or volume cannot reach the next session. The shared cache in the registry proxy is keyed by digest
and checked against it (section 6), so a session cannot plant a layer another session pulls. Keeping daemon state per
repo would make it like HOME, which a session can already plant into (docs/security.md, "What persists in HOME").

**T8: reach another session.** The sidecar is on its own session's network only. Other sessions' networks are not
reachable (D-011), and the nested containers' networks are inside the sidecar.

**T9: damage the workspace.** With the workspace mounted into the sidecar (section 8, decision 6), a nested container
running as a non-root uid writes files owned by a subordinate uid (the spike's map: 0 to 1000, 1 to 100000 and up,
section 11.3), which the agent cannot remove and the export or status helper (D-007) may fail to read. That is a
denial of the session's own import, not a crossing; the agent can already make its own files unreadable.

**T10: work on the owner after import.** Tests that pass in emu make it more likely that the owner runs the branch's
compose file or Dockerfile on the host, with the host's engine and credentials. Those files are not on the review
list today (section 2.7). Adding them is independent of the option chosen (section 8, decision 9).

**T11: turn Docker on from inside.** A repo file, a session or the lead agent must not enable the feature: the switch
is a repo-only key of the host policy, which emu never reads from the repo (D-053's rule), and a task inherits it
without a caller option (D-137).

**T12: outlive the session.** A sidecar that keeps running after its session keeps the relaxed flags and every nested
container the agent left running. The watcher stops it at the session's end (D-014) and the reaper past its deadline
(D-013); on a Linux host without a scheduled `emu reap` only the watcher does (section 2.3). Its volumes are reaped by
nothing today (D-159). Section 7.2 closes both.

## 5. Options

### 5.1 Option 1: a daemon per session, in a sidecar container

**Replaced on the engine-VM shape (#111):** there is no sidecar. A session's own Linux VM runs a rootless engine as the
agent, and the session's container gets its socket; R1 to R6 are reassessed in section 13 and D-476. Items 5, 6, 8,
9, 10 and 13 below carry over in the form section 13 gives them.

**How it works, end to end.** For a repo whose policy sets `docker = true` (section 7.1), on the container route:

1. **Start.** `emu run` (and so a task) starts the sidecar `<session>-docker` before the session, as it starts the key
   forwarder (`startSidecar`). The sidecar runs rootless Docker (`dockerd` under rootlesskit; section 8, decision 3)
   from an emu helper image built on the digest-pinned upstream rootless image and published like the other helpers
   (D-018, D-163; section 8, decision 10). It carries `emu=1`, `emu.session`, the session's deadline and its instance
   labels (D-159, D-187).
2. **Outer flags: exactly five relaxations of `hardenArgs`** (spike, section 11.3). Everything else of `hardenArgs`
   stays: `--cap-drop ALL`, `--read-only`, `--user 1000:1000`, the `/tmp` tmpfs, plus a tmpfs at `/run/user/1000`.

   | # | Relaxation | Why the daemon needs it (measured failure without it) | What it adds to the kernel surface |
   |---|---|---|---|
   | R1 | `--security-opt seccomp=unconfined` | rootlesskit cannot clone into a user namespace: `fork/exec /proc/self/exe: operation not permitted` | Every process in the sidecar runs with no syscall filter: user, mount and network namespaces, and every syscall the default profile blocks. Seccomp filters are inherited and cannot be removed, so with no outer filter a nested container the agent starts unconfined has none either [INFERENCE: kernel seccomp semantics]. |
   | R2 | `--security-opt systempaths=unconfined` | the daemon starts, but every nested container fails: `error mounting "proc" to rootfs at "/proc"` | Docker's masked and read-only `/proc` and `/sys` paths are exposed in the sidecar. Files writable only by the VM's root stay unwritable to uid 1000 and to nested root, which maps to uid 1000 [INFERENCE]; what remains is mostly information. |
   | R3 | `--cap-add SETUID --cap-add SETGID` | `fork/exec /usr/bin/newuidmap: operation not permitted` | The two capabilities enter the bounding set, so the file capabilities of `newuidmap` and `newgidmap` take effect and map subordinate uid ranges. Any setuid-root binary in the sidecar's image could also switch to any uid, with only these two capabilities; the image must ship none but the uid-map helpers (section 9, step C3). |
   | R4 | no `--security-opt no-new-privileges` | `newuidmap: Could not set caps` | File capabilities and setuid bits take effect on exec in the sidecar (needed for R3). |
   | R5 | `--device /dev/net/tun` | rootless networking cannot create its tap device: `ip tuntap add name tap0 mode tap: exit status 1` | The tun/tap driver is reachable; nested networking uses it. |

   Measured as not needed: `--privileged`, `/dev/fuse` (the daemon uses native overlayfs in the user namespace) and
   an AppArmor option (the engine has none). The session container keeps today's profile unchanged; measured inside
   it during the spike: no capabilities, `NoNewPrivs 1`, a seccomp filter.

   **Narrowing step, not measured: a custom seccomp profile instead of R1.** The engine's default profile plus the
   calls the daemon needs (`clone` and `unshare` with namespace flags, `mount`, `umount2`, `setns`, `pivot_root`, and
   `keyctl` if needed) [INFERENCE: the list a spike step settles]. It keeps the rest of the filter for the sidecar's
   processes, and, because a filter applies to every descendant and a nested runtime can only add filters, for every
   nested container as well, including one the agent starts with `seccomp=unconfined` [INFERENCE: kernel seccomp
   semantics]. (The spike report inferred the opposite for nested containers; the next spike step measures it with a
   nested `seccomp=unconfined` container calling a syscall the custom profile blocks.) It does not remove the
   namespaces and in-namespace capabilities of T2, which the daemon needs.
3. **Caps.** Its own `--memory`, `--memory-swap`, `--pids-limit` and `--cpus`, and the session's CPU set (D-183), so
   the nested containers' `nproc` matches the session's. These are the only limits nested containers get (T6).
4. **Storage.** The daemon's state (`/home/rootless/.local/share/docker` in the image) is an anonymous volume of the
   sidecar, removed with it by `--rm`, as verify's `/work` is (`verifyArgs`). Nothing else holds it, so no named
   volume needs reaping for it.
5. **The socket, at the same path.** A named volume, `<session>-docker-sock`, mounted by the sidecar and the session
   only, at the same path in both (for example `/run/emu-docker`); the daemon listens on `docker.sock` there. The
   path must be the same because the testcontainers reaper mounts the socket path from `DOCKER_HOST` inside the
   daemon's file system (spike, section 11.4). A TCP listener on the session network would also let Squid, the
   registry proxy, the key forwarder and the MCP gateway drive the daemon; the socket keeps the API between the two
   containers that need it. The volume carries the session's labels; section 7.2 reaps it.
6. **The session's environment.** `DOCKER_HOST=unix:///run/emu-docker/docker.sock`,
   `TESTCONTAINERS_HOST_OVERRIDE=<session>-docker` (measured as needed, spike section 11.4), and `NO_PROXY` and
   `no_proxy` (`noProxy`) extended with `<session>-docker`. Without that, a test's HTTP client that honours
   `HTTP_PROXY` sends the request for a mapped port to Squid, which refuses private destinations (D-019).
7. **The daemon's environment: no proxy.** The sidecar gets no `HTTP(S)_PROXY`. Its pulls go only to the registry
   route (section 6), set as a mirror in its daemon configuration; a pull the mirror cannot serve fails, closed. The
   spike's passing pulls went through Squid to the registry hosts with `HTTPS_PROXY` on the sidecar (section 11.4),
   which is what T4 refuses.
8. **Nested containers' proxy and `NO_PROXY`.** dockerd has no default container environment; the docker CLI applies
   the `proxies` setting of its configuration (`~/.docker/config.json`) to the containers and builds it starts
   [INFERENCE: the CLI's documented behaviour; compose's use of it is not checked]. emu writes that setting into
   HOME at session start when the repo enables Docker: `HTTP_PROXY` and `HTTPS_PROXY` set to the session's listener,
   and `NO_PROXY` set to the session's `noProxy` list, the sidecar's name, loopback and the nested address pool as a
   CIDR. The daemon's `default-address-pools` is fixed to a range of emu's choosing so that CIDR is known in advance.
   A client that reads no CIDR in `NO_PROXY` still sends a compose service's name to Squid, which refuses it; such a
   stack lists its service names in its own `NO_PROXY`. HOME is the agent's, so this is a default, not a control:
   egress is bounded by the network either way (T3). Containers testcontainers starts get no proxy, as it does not
   read the CLI's configuration [INFERENCE].
9. **Mapped ports.** Published on the sidecar's address in the session network; the test process connects to the
   sidecar's name (measured: `http://<sidecar>:32769/` answered 200 from the session).
10. **Bind mounts.** The workspace volume is mounted into the sidecar at `/work`, the same path as in the session, so
    `./x` in a compose file names the same files (measured with the spike's shared workspace volume; section 8,
    decision 6). HOME is not mounted: it holds the session's logins.
11. **Images.** Pulled through the registry proxy's read-only image route (section 6) on `dev`; none on `llm`.
12. **The session image** gains the docker CLI, the compose plugin and the buildx plugin, pinned by version and
    checksum (D-018). They are inert without `DOCKER_HOST`.
13. **Self-check, with an image that is never pulled.** `runSelfCheck` gains a second pass that runs the same checks
    from a nested container: no direct TCP, no external DNS, the network's `.1` silent, the session's CONNECT
    statuses. It also checks that the session cannot reach the daemon over TCP and that the API reports the
    sidecar's engine, not the host's. The nested pass needs an image inside a daemon whose store is empty and which,
    on `llm`, has no image source; pulling it would also make the check depend on the route it is part of checking.
    So emu ships a small self-check image (a static shell with the network tools the script uses, and the script),
    pinned and published as a helper (D-163), and loads it into the nested daemon at start: the host pipes
    `docker save` of the pinned image into `docker exec -i <session>-docker docker load` [INFERENCE: load time, to be
    measured]. Any failure refuses the session, as today.
14. **End.** The session ends; the watcher (D-014) removes the sidecar, which takes its anonymous data volume with it,
    then the socket volume and the network. A killed `emu run` leaves the watcher, then `emu reap` (`orphanSidecars`,
    `reapSidecars`, the deadline label), and the volume sweep of section 7.2. No supervisor is needed (D-013).

The agent sees a working `docker`, `docker build` and `docker compose`, and testcontainers finds its engine with no
repo change.

**Security consequences.** T1, T3, T4, T5 (on `llm`), T7 and T8 are closed as section 4.4 says. T2 is the cost: the
agent drives a user namespace with every capability inside it, for the whole session, on the shared kernel, with no
seccomp filter under the measured flags. D-046's reason ("a daemon or its socket in the session") does not apply as
written: the session container keeps every flag of `hardenArgs`, and the daemon is outside it. D-145's objection
("outside the session's caps, at the agent's demand") is answered by the sidecar's own fixed caps: the agent chooses
what runs inside them, not how much the host gives.

**Cost.**

- One sidecar per opted-in session: its memory cap (section 8, decision 5), 73 MiB and 30 processes idle after one
  nested run (spike, section 11.4), its start time [INFERENCE: not measured], and each nested image's layers on the
  engine's disk for the session's life.
- The self-check image's load at each start, and first pulls per image through the registry proxy, then its cache.
- Two new helper images to pin, publish and keep current (D-163), and a daemon whose advisories must be followed.
- Code: a third sidecar kind in the docker driver, a volume sweep, a self-check pass, policy keys, the image route.

**What it rules out later.** Nothing that options 2 or 3 would allow: the sidecar is the component option 2 reuses.
It commits emu to per-session components beyond the two it has, which is the point D-013 asked to revisit. It does
not fit the macOS VM route.

### 5.2 Option 2: a Docker-capable stage in import's verify, opted in separately

**On the engine-VM shape (#111):** the verify run's throwaway Linux VM runs the engine, with no sidecar; the separate
key, the "not run" rule and the run key stand (section 13, D-473).

**How it works, end to end.** For a repo whose policy sets `verify_docker = true`, a key of its own beside
`docker = true` (section 7.1), `emu import`'s verify (D-056, D-181) starts the same sidecar for each verify run, on the
run's own network (`createVerifyNet`), with the run's deadline and caps. The verify container gets the same
`DOCKER_HOST` and `TESTCONTAINERS_HOST_OVERRIDE`. Images come from the registry proxy's image route, which serves the
verify network as it serves the package registries (D-181). The sidecar and its volumes go with the run. A sidecar
that does not start makes the run "not run", because emu failed, not the branch; once it runs, every non-zero exit
flags the branch (D-056's rule for exit 125). The result joins the verify record, and `verify_report` comparisons work
unchanged (D-148).

**Why a separate key.** `docker = true` puts the relaxed sidecar in front of the owner's agent, during a session the
owner started. `verify_docker` puts it in front of branch code, at every import, including the unattended import after
every clean schedule run (D-044). The owner may want the first without the second; a single key would make
interactive use imply unattended runs of branch code in a relaxed container.

**Security consequences.** The daemon runs branch code, so "the agent never drives the daemon" holds only for the
session's agent: the branch drives it, with the same kernel surface (T2). What it narrows is the attacker: one run per
import, no web proxy, no keys, 30 minutes, no feedback before the run ends. Its result stays a flag (D-130). Image
tags resolve at run time, so the same commit can verify differently on another day; the record names the image
digests the run pulled, read from the registry proxy's log by the run's subnet, as `fetchErrors` reads 5xx answers
(section 8, decision 10).

**Cost.** The sidecar of option 1 and the image route of section 6, without the session wiring. Each verify run loads
the self-check image and pulls its images (from cache after the first).

**What it rules out.** On its own, acceptance item 1: a task's agent still cannot run or debug the stages, and finds a
failure only after the session ended. It does not rule out option 1 later; option 1 later reuses everything built for
it.

### 5.3 Option 3: a container runtime inside the session container

**How it works.** The session container runs under a runtime that allows a daemon inside it without privileges (a
Sysbox-style system-container runtime), and the session image starts a rootless daemon at session start.

**Security consequences.** The session container itself needs a user namespace with mounts and the runtime's own
privileged host component. The kernel surface of T2 then applies to every process of the session, including the
tool, and the runtime's code runs on the host or in the engine VM. D-046's reason applies as written: the session's
`no-new-privileges` and read-only root no longer bound what runs in it. `TestContainerArgsHardening` would no longer
describe the session.

**Cost.** A runtime emu must install and pin on the host. On Docker Desktop with a personal plan it is not
installable (D-012), so it fails emu's primary platform outright. On Linux it is a root install `emu install` does not
do today (D-180).

**What it rules out.** The session's hardening as the product (`TestContainerArgsHardening`); Docker Desktop as the
engine for opted-in repos. The spike did not test it.

### 5.4 Comparison

| | Option 1 | Option 2 | Option 3 |
|---|---|---|---|
| Meets acceptance item 1 (passes in a task) | yes (spike: compose and testcontainers pass from a session with today's profile) | no | yes |
| Gate covers Docker stages (D-056) | only with option 2's stage too | yes | only with option 2's stage too |
| Agent can iterate on failures | yes | no | yes |
| Session container's hardening | unchanged (measured) | unchanged | weakened |
| Kernel surface (T2) | widened for opted-in sessions | widened for verify runs of repos that opt verify in | widened for every process of opted-in sessions |
| Works on Docker Desktop, personal plan | yes, with the five relaxations (measured) | same | no (D-012) |
| New host install | none | none | a runtime |
| New components | one sidecar kind, the image route, the self-check image | same | runtime, image route |

## 6. Image pulls: a read-only, `/v2/`-shaped route in the registry proxy

Options 1 and 2 both need images, and neither may reach a registry host directly (T4). The registry proxy already
does this for npm, PyPI, crates.io, Hex and rustup: GET and HEAD only, packages cached, index documents passed through
(`internal/goproxy/registry.go`; D-117, D-181). The first draft placed images under a path prefix such as
`/oci/<registry>/v2/`; the review showed that cannot work with dockerd, so the route changes shape:

- **Shape.** dockerd's `registry-mirrors` takes a mirror as a scheme, host and port whose root serves the registry
  API at `/v2/`, and refuses a mirror URL with a path [INFERENCE: dockerd's mirror validation; the implementation's
  first test settles it]. So the route is its own listener of `emu-goproxy`, on a port of its own, whose root is
  `/v2/`: `/v2/`, `/v2/<name>/manifests/<ref>` and `/v2/<name>/blobs/<digest>`, GET and HEAD only. Every other method
  and path gets 405 or 404, so `docker push` through it fails. The daemon's configuration lists the route as its
  mirror and as an insecure (plain HTTP) registry, since it is reached by name on emu's internal network [INFERENCE:
  dockerd needs both for an HTTP mirror].
- **Which registries.** dockerd applies `registry-mirrors` to the default registry only [INFERENCE: documented
  behaviour; whether the daemon's containerd image store honours per-registry mirror configuration is a test of step
  C6]. The first cut therefore serves the public default registry only. An image named on another registry fails to
  pull, closed, and the docs say so; serving more registries needs either a per-registry mirror the daemon honours or
  a listener per registry, decided when a repo needs one. The testcontainers reaper image is on the default registry
  (spike, section 11.1).
- **Upstream.** The registry's API, token and content-delivery hosts go on Squid's `goproxy` listener list
  (`allow-goproxy.txt`), on no session list.
- **Tokens.** The proxy fetches the anonymous pull token itself and adds it upstream; the client's credentials are
  never forwarded. Private images are unsupported, as private package registries are (D-117), until a host-held
  credential (D-116) is wired to them.
- **Cache.** Blobs and manifests fetched by digest are cached and checked against the digest before they are stored
  or served, so the cache, shared by all sessions, holds only what the digest names. Tag lookups pass through
  uncached: tags move. The cache counts against the proxy's 10 GiB and its concurrent download limit
  (docs/security.md "Other caps"; D-181).
- **Profiles.** On `dev` sessions and in verify runs only. An `llm` session's daemon has no image source; its only
  image is the self-check image emu loads (section 5.1, item 13).
- **Log.** Each request's client address and path go to the proxy's log, as for the other routes, so verify can name
  the digests a run pulled (section 5.2).

[INFERENCE] The public default registry limits anonymous pulls per source address. All of emu's pulls leave from the
owner's address; the cache keeps repeats off that limit for blobs, not for tag lookups.

## 7. Settings and limits

### 7.1 The switches

Two repo-only host-policy keys, read only from the owner's policy file, never from the repo (D-053's rule; T11):

- `docker = true`: the session sidecar of option 1, for the repo's sessions and tasks;
- `verify_docker = true`: the verify sidecar of option 2, for the repo's imports. It needs `verify` and does not need
  `docker`.

Following D-092, each is an error where it cannot act:

- in the global table (repo-only);
- for a repo whose route is the macOS VM (D-001): the session or verify refuses at plan time, naming the key, instead
  of running without a daemon;
- on a host where emu cannot keep the sidecar from outliving its session (section 7.2): refused at plan time with the
  reason;
- with names in the repo's `env` table that would redirect the client (`DOCKER_HOST`, `DOCKER_CONTEXT`,
  `DOCKER_CONFIG`, `TESTCONTAINERS_*`), refused as D-155 refuses `GIT_CONFIG_*`.

`emu policy show` names them, and the session banner says the session has a daemon, on which profile, with which image
source, and that nested resource limits are not enforced. A task inherits them with the rest of the repo's policy; the
task caller cannot set or clear them (D-137).

### 7.2 Limits and cleanup

**On the engine-VM shape (#111):** nothing outlives the VM, which the watcher, the reaper and emu-vm's deadline stop
and whose clone is deleted, so no socket or data volume exists to label or reap (C4 is not needed). The Linux host
keeps its refusal.

- **Volumes.** The data volume is anonymous and goes with the sidecar (section 5.1, item 4). The socket volume is
  named, so D-159 is amended: it carries `emu=1`, `emu.session`, the deadline and `emu.instance` labels, and both
  `emu reap` and `emu run`'s start sweep remove a labelled volume whose session is gone or whose deadline passed, by
  the instance rule D-159 applies to containers. This is a new reaper path; none exists today (section 2.3).
- **The Linux host.** emu installs no reaper there (section 2.3). `docker = true` and `verify_docker = true` are
  refused on Linux unless `emu doctor`'s reaper check finds a scheduled `emu reap`, so a sidecar whose watcher died is
  still stopped at its deadline. Under option (B) of section 8, Linux needs its own isolated engine as well (section
  8, decision 2).
- The machine cap counts tasks and ticks (D-136, D-600); a docker-enabled session is still one task.
- The free-space floor covers the sidecar's volumes, since they are on the engine's disk (D-015).
- The deadline, watcher and reaper apply to the sidecar as to every `emu.session` container (D-013, D-014).
- Nested resource limits are not enforced; the sidecar's caps are the bound (T6). The session guide says so, so an
  agent does not trust a nested `--memory`.
- Nothing the daemon builds or pulls leaves the session; only commits do (D-006, D-007).

## 8. Owner decisions

Each decision lists the options, the recommendation and the best long-term choice. Section 4's threat model and the
spike (section 11) are the basis for each. Decision 2 is the one now open; decisions 1 and 3 to 10 follow from the
draft, the spike and the review, and stand under either answer to decision 2 unless they say otherwise.

1. **Which option.**
   - (a) Option 1 alone. (b) Option 2 alone. (c) Option 1 for sessions and tasks, and option 2's verify stage reusing
     the same sidecar, each behind its own key. (d) Option 3.
   - **Recommendation: (c).** Option 1 is the only one that meets acceptance item 1 and lets the worker fix its own
     failures; option 2's stage makes the gate (D-056, D-130) cover the same stages once the sidecar exists, and its
     own key keeps unattended runs of branch code a separate choice. Option 3 fails on Docker Desktop (D-012) and
     weakens the session container itself.
   - **Best long-term: (c).**
2. **Open: where the relaxed sidecar runs.**
   - **(A) The relaxed rootless-Docker sidecar on the shared Docker Desktop kernel, for opted-in repos.** The five
     relaxations of section 5.1, with the custom seccomp profile replacing R1 as a narrowing step once measured. Agent
     code on that kernel then reaches unprivileged user namespaces with every capability inside them, tun/tap, the
     unmasked `/proc` and `/sys` paths, and, until the custom profile lands, no syscall filter (T2). An escape lands
     in the Docker Desktop VM, which holds Squid, every key forwarder and the shared host folders (`/Users` among
     them), or on the Linux host. To be acceptable it needs at least: the custom seccomp profile as a precondition,
     not a later step; the keys off by default and refused on Linux (section 7.2); the D-100 refusal widened to
     docker-enabled sessions (decision 10); and the exposure stated in docs/security.md and the session banner.
     Docker Desktop's file sharing cannot simply be emptied to shrink the blast radius: emu's include, context and
     siblings staging are host directories mounted read-only into helpers (D-006), so the shared list must keep
     emu's temporary and state directories [INFERENCE: which directories each staging path needs].
   - **(B) The engine VM first (D-012), then the same sidecar on it.** A Lima or Colima VM (VZ backend, no host
     mounts) holding only emu's containers, reached by a docker context (D-012). The sidecar, its five relaxations
     and every other part of this design move there unchanged. A kernel escape from a sidecar then lands in a VM with
     no host folders and nothing but emu: it still reaches Squid, other sessions and their key forwarders on that VM,
     but no host file and none of the owner's other containers. D-012's consequences come with it: Squid moves,
     the key forwarder and sidecars run on the VM's context, the watcher and reaper work through it, and include,
     context and siblings staging can no longer be host bind mounts (they are copied in instead) [INFERENCE: how
     staging changes without host mounts; D-012's spike settles it].
   - **Recommendation: (B).** The spike measured exactly the surface the first draft feared: R1 to R5 give
     agent-chosen code, for up to 8 hours, interactively, with the `dev` list's code host reachable to fetch published
     exploit code, the kernel paths most container escapes use, on the kernel that sees the owner's home directory
     and every provider key emu holds. A prompt-injected agent with a working local privilege escalation would then
     defeat every property of docs/security.md's "Model" table at once. The custom seccomp profile narrows what is
     reachable but leaves the user-namespace paths open, so it does not change that conclusion. The work in section
     9's core track does not depend on the kernel and proceeds while D-012 lands, behind keys that refuse until the
     engine VM is in use, so (B) delays the feature by the engine VM's work, not by the whole design.
   - If the owner chooses (A): take it with every condition listed under (A), and treat D-012 as un-deferred anyway,
     since its trigger "the in-session Docker epic is wanted" fires with either answer.
   - **Best long-term: (B).** It moves every session and sidecar off a kernel that sees host folders, without D-005's
     objections to a VM per session (start time, a second backend). A Linux VM per sidecar would isolate each daemon
     further, but needs Linux guests in emu's VM tool, works only on macOS, and adds a boot per session.
   - **Linux hosts** under either answer: refused until they have a reaper (section 7.2); under (B) also until an
     isolated engine is designed for them, since D-012's engine VM is a macOS design and a Linux host's engine kernel
     is the host's own (section 2.5).
3. **Which daemon runs in the sidecar: rootless Docker** (settled by the spike, section 11.3). Both daemons need the
   same five relaxations. Rootless Docker passes the default `docker build` with BuildKit and cache mounts, compose,
   testcontainers with its reaper, and the egress checks with no client changes, and its default nested profile
   denies nested user namespaces. Podman fails the docker CLI's default BuildKit path (the CLI creates its own
   privileged BuildKit container, which then fails), works only with the deprecated classic builder, and its default
   nested profile allows nested user namespaces.
   - **Best long-term:** rootless Docker; the API the session sees is the same either way.
4. **Image source.**
   - (a) The registry proxy's read-only `/v2/` route (section 6) on `dev` and in verify, the default registry only at
     first; none on `llm`. (b) Registry hosts on the `dev` list, with the daemon pulling through Squid as in the spike.
     (c) Images the policy lists, pinned by digest, which the host loads into each sidecar.
   - **Recommendation: (a).** It keeps D-117's rule (no session can publish) and its one-proxy, shared-cache design. A
     repo that needs images in its tasks sets `task_net = "dev"` (D-127, amended in decision 10). (b) reopens
     publishing (T4). (c) costs a full image transfer per session and makes the owner list every helper image a
     library starts.
   - **Best long-term: (a)**, with (c) as a later addition only if `llm` tasks need images.
5. **The sidecar's memory and CPU.**
   - (a) Its own repo-only `docker_mem` (default: the repo's `mem`), and the session's CPU set and quota shared. (b) The
     session's memory split between the two. (c) A fixed size.
   - **Recommendation: (a).** A test stack's memory is the stack's, not the tool's; splitting starves both. The sidecar
     cap is also the only limit nested containers get (T6). Sharing the CPU set keeps the CPU a session uses where
     D-183 put it. The cost: a docker-enabled session can use up to twice its `mem`, which docs/security.md ("Docker
     Desktop limits") must say.
   - **Best long-term: (a).**
6. **The workspace in the sidecar.**
   - (a) Mounted read-write at `/work`. (b) Mounted read-only. (c) Not mounted; files reach containers only through the
     API's copy calls.
   - **Recommendation: (a).** Compose bind mounts and testcontainers file mounts then work unchanged (measured). The
     risk is T9, a denial of the session's own import.
   - **Best long-term: (a).**
7. **How long the daemon's state lives.**
   - (a) One session: an anonymous volume removed with the sidecar. (b) Per repo, kept like HOME.
   - **Recommendation: (a).** The registry proxy's digest-checked cache gives most of (b)'s speed, and (a) keeps T7
     closed and needs no reaper for the data.
   - **Best long-term: (a).**
8. **Verify's sidecar start failure.**
   - (a) "Not run", stated. (b) A flag.
   - **Recommendation: (a)**, as D-056 treats a `docker run` that never started; a non-zero exit of the command still
     flags.
9. **Review list.**
   - Add `Dockerfile`, `Containerfile`, `*.dockerfile` and compose files (`compose.y(a)ml`, `docker-compose*.y(a)ml`)
     to the import's "build, CI or toolchain" rule (`rules` in `internal/importer/importer.go`).
   - **Recommendation: yes, whatever is decided otherwise** (T10); it is a review listing, not a block.
10. **Decision records.** On approval, one new DECISIONS.md entry per decision above, with section 4 as the threat
    model and section 11 as its evidence, and these amendments:
    - **D-046:** a daemon outside the session, in a sidecar, for repos that opt in; the session keeps its profile.
    - **D-145:** its rejection of a container at the agent's demand is answered by the sidecar's host-fixed caps.
    - **D-012:** un-deferred (its trigger fires); under (B) it becomes the precondition.
    - **D-013:** its revisit note answered: no supervisor; the watcher, the reaper and the new volume sweep cover the
      sidecar.
    - **D-159:** sidecar socket volumes carry the instance, session and deadline labels and are reaped; on Linux the
      keys need a scheduled `emu reap`.
    - **D-163:** two new helper images, the sidecar (built on the digest-pinned upstream rootless image with emu's
      daemon configuration) and the self-check image, each with its `image.pin` line, published by the release
      workflow.
    - **D-127:** a docker-enabled repo's tasks get the sidecar on `llm` too, with no image source; images need
      `task_net = "dev"`.
    - **D-100:** the public-tracker rule treats a docker-enabled session like one outside `--net llm`: it warns, and
      refuses for `--yolo` and unattended runs unless `allow_public_tracker` is set. Under `llm` the sidecar still
      gives staged strangers' text a widened kernel to aim at. Tasks stage no GitHub text, so `task_yolo` (D-139) is
      unaffected.
    - **D-130:** verify with a daemon is opted in by `verify_docker`; the run key gains the key and the sidecar image
      digest, so an earlier result runs again once (as D-181 did for the network); the record names the image
      digests the run pulled; a pass is still a flag's absence, never an approval, and tags resolved at run time make
      it less repeatable than a run without a daemon.

## 9. Implementation plan

Sizes: S is up to a day, M two to four days, L one to two weeks. Each step is one issue. The core track (C) is the
same under (A) and (B); each option adds its own track before the keys are allowed to work. Totals are estimates
[INFERENCE].

### 9.1 Core track

- **C1. Review list (S).** No dependency; can start now. `rules` in `internal/importer/importer.go` gains the
  container files of decision 9; the importer's path tests cover them; docs/security.md ("Getting work out") names
  them.
- **C2. Policy keys (S).** `docker`, `verify_docker` and `docker_mem` in `internal/policy` (repo-only), the refusals
  of section 7.1, `emu policy show`, `internal/cli/policy.go`'s help. Until A1 or B4 is done, both keys refuse with a
  message naming the open precondition. *Tests:* `policy_*_test.go` for placement, the VM route refusal, the Linux
  refusal and the `env` names.
- **C3. Helper images (M).** `image/dockerd/`: built on the digest-pinned upstream rootless image, with emu's daemon
  configuration (mirror, insecure registry, fixed address pool), and a build check that the image holds no setuid-root
  binary except the uid-map helpers (R3). `image/selfcheck/`: a static shell, the network tools and the script. Both
  built by `emu build`, published with `image.pin` lines (D-163).
- **C4. Volume labels and sweep (M).** The amended D-159: labels on the socket volume, removal in `emu reap`,
  `emu run`'s start sweep beside `sweepSessionNetworks`, and the watcher. *Tests:* a reap test with a labelled
  volume of another instance left alone, and a leftover of its own removed.
- **C5. The sidecar on the docker route (L).** Needs C2, C3, C4. `internal/driver/docker/dockerd.go` beside
  `keyproxy.go`: the plan; `dockerdArgs` with exactly R1 to R5 (or the custom profile), pinned by a test as
  `TestContainerArgsHardening` pins the session's, which itself stays unchanged; the anonymous data volume and the
  socket volume at the same path; readiness; the session's `DOCKER_HOST`, `TESTCONTAINERS_HOST_OVERRIDE` and the
  extended `noProxy`; the HOME `proxies` setting with its `NO_PROXY`; the CPU set; the self-check image load and the
  nested pass in `selfcheck.go`; removal by the watcher and the reaper. The docker CLI, compose and buildx plugins in
  `image/Dockerfile`, pinned.
- **C6. Read-only `/v2/` image route (L).** Waits for the owner's decision 2, because its listener, pool and upstream
  list live in the proxy stack that (B) moves into the engine VM. `internal/goproxy/oci.go` beside `registry.go`: the
  listener whose root is `/v2/`, GET and HEAD only, the anonymous token, digest checks before cache and serve, size
  bounds, path validation; the registry's hosts on `allow-goproxy.txt` (`internal/proxy/proxyconf.go`); a test that
  dockerd accepts the listener as its mirror, and whether its containerd store honours mirrors for other registries.
  *Tests:* unit tests against an `httptest` registry (methods refused, push paths refused, a wrong digest never cached
  or served, tags not cached, client credentials dropped); a fuzz target for the path parser; `proxyconf_test.go`.
  - **Built (#64), but for the daemon check:** the listener is `emu-goproxy`'s container port 3248, unpublished
    (D-430); tokens per D-431; cache, tags and bounds per D-432; the fuzz target is `FuzzParseImagePath`. The test
    that dockerd accepts the listener as its mirror, and the containerd store question, need a daemon and move to the
    step that points the session VM's daemon at the route.
  - **Daemon check done (#111, D-471):** Docker Engine 29.10.1 with the containerd store takes the route as its
    mirror through the tunnel and pulls through it; an image of another registry never reaches the route. The route
    gained the blob host the registry actually redirected to, and its port is published for the tunnels.
  - **Since GHSA-v5c3-2cw9-c288** the proxy VM alone serves the route. The Docker stack's `emu-goproxy` has no listener for
    it.
- **C7. Verify stage (M).** Needs C5, C6. `verifyArgs` and `createVerifyNet` start the sidecar on the run's network
  when `verify_docker` is set; the "not run" rule of decision 8; the run key and the pulled digests of the D-130
  amendment.
- **C8. Integration tests (M).** Needs C5 to C7. Under `just integration`, with a fake registry behind the image route
  through an integration-only override (as D-076 does for the key forwarder): a fixture repo whose test starts a
  compose stack with a bind mount and connects to a mapped port; a testcontainers-style start with the reaper on the
  same-path socket; from a nested container, direct TCP and external DNS fail and CONNECTs get the session's
  statuses; the session has no engine socket and the API reports the sidecar's engine; a killed `emu run` leaves no
  sidecar or volume after the watcher, then after `emu reap`; an `llm` session's daemon pulls nothing and still passes
  the nested self-check; a verify run passes the same test and flags a branch that breaks it.
- **C9. Documentation (S).** docs/security.md: "What a session cannot do", "Container", "Egress", "Disk", "Shared
  kernel" and "Docker Desktop limits"; docs/reference/: the keys and a "Docker in a session" section; the session
  guide (`internal/guide/guide.go`): that `docker` works when the owner enabled it, on which profile images come,
  that nested limits are not enforced, and the `NO_PROXY` rule for compose service names.
- **C10. Live check and decisions (S).** The owner runs one task on a repo whose tests use testcontainers, with
  `task_net = "dev"`, and checks `emu denied` for the session; the DECISIONS.md entries of decision 10 are added.

Core track total: about four to five weeks.

### 9.2 Track (A): the shared Docker Desktop kernel

- **A1. Custom seccomp profile (M).** A spike step on Docker Desktop: the engine's default profile plus the calls of
  section 5.1's narrowing step, shipped as an asset and passed as `--security-opt seccomp=<file>` instead of R1. It
  must keep the matrix of section 11.4 passing, and a nested container started with `seccomp=unconfined` must still
  be refused a call the profile blocks (the measurement that settles the inheritance question). Precondition for the
  keys to work.
- **A2. The (A) conditions (S).** The widened D-100 rule, the session banner's exposure line, and docs/security.md's
  "Shared kernel" stating what R2 to R5 and the profile still allow.

Total under (A): core plus A1 and A2, about five to six weeks.

### 9.3 Track (B): the engine VM first

- **B1. Engine VM spike (M).** D-012's spike (#152): a Lima or Colima VM with the VZ backend and no host mounts, a
  docker context, Squid and the key forwarder running unchanged on it, and section 11's matrix rerun inside it. Done
  (#58, 2026-12-14, on Lima): it passed and added R6, an AppArmor profile for the sidecar (section 12).
- **B2. Engine VM backend (L).** D-012's backend task (#153), built by extending `emu-vm` (D-370), not on Lima:
  emu's docker calls through the VM's context, the proxy
  stack moved, staging by copy instead of host bind mounts, the watcher and reaper working through the context,
  `emu doctor` and the install.
- **B3. Heavy-workload verification (M).** D-012's verification task (#154) with sessions and a docker-enabled
  session under load; memory and disk of the VM sized.
- **B4. Keys enabled on the engine VM only (S).** C2's refusal lifted when the engine is the VM; on any other engine
  the keys keep refusing. Done for the Linux VM route (#111, D-470): the refusal is lifted there only.

Total under (B): B1 to B4, about four to six weeks, plus the core track; with the core track run in parallel where it
does not need the VM (C1 to C5, C9), about six to eight weeks elapsed, eight to eleven weeks of work.

## 10. Risks and what is unverified

- **The custom seccomp profile.** Whether a profile that keeps the daemon working exists with a useful remainder, and
  whether it binds nested unconfined containers as kernel semantics predict, is unmeasured (step A1).
- **Nested out-of-memory.** That a runaway nested container can take the daemon down with it is [INFERENCE] (T6).
- **Start time and the self-check load.** Not measured; the spike measured idle memory, not start latency.
- **dockerd's mirror rules.** The root-only mirror shape, the HTTP mirror needing an insecure-registry entry, and the
  default-registry-only scope are [INFERENCE] (section 6); step C6's first test settles them.
- **The CLI's `proxies` setting under compose**, and testcontainers ignoring it, are [INFERENCE].
- **Nested containers reaching the key forwarder and the MCP gateway** on a real session network is [INFERENCE]; it
  gives them nothing the session lacks.
- **One engine, one load.** The spike ran on one Docker Desktop version on a loaded workstation, with 4 GiB and 2 CPU
  sidecars; a kernel or Docker Desktop update can change any measured flag. `just integration` reruns the matrix after
  each update (D-011's rule for engine updates).
- **Kernel advisories.** Under (A), each advisory with a local escalation reachable from a user namespace is a D-012
  trigger in its own right.

## 11. Spike result: a rootless daemon in a sidecar on Docker Desktop (2026-12-13)

Run on the host on 2026-12-13, about 19 minutes, by the owner's request on #44. Every spike container ran with
`--cpus 2 --memory 4g --pids-limit 2048` (the proxy with `--cpus 0.5 --memory 512m`), at most two at once except the
egress check's three. Its raw output is kept with the spike report, outside the repository. Each result below is
measured unless marked [INFERENCE]. The spike touched no emu container, network, volume or image and cleaned up its
own.

### 11.1 Environment

| Item | Value |
|---|---|
| Engine | Docker Desktop, server 29.10.1, Apple silicon (arm64), 8 CPUs, 19.5 GiB in the VM |
| Kernel | 7.0.14-linuxkit |
| Security options | builtin seccomp profile, cgroup namespaces; no AppArmor, no SELinux, no userns-remap |
| Cgroups | v2, `cgroupfs` driver |
| Storage | overlayfs with the containerd snapshotter |
| User-namespace sysctls, seen from a container | `user.max_user_namespaces=80024`, `kernel.unprivileged_userns_clone=1` |
| Daemon images | Docker's rootless image (Docker 29.10.2, rootlesskit 3.4.0, compose 5.8.1, buildx 0.39.1); the upstream Podman image (Podman 6.2.1, crun 1.31, pasta, fuse-overlayfs 1.17) |
| Images in the nested daemons | a small base image, a small web server, the testcontainers reaper 0.14.0, the BuildKit image |

### 11.2 Baseline: today's session

With `hardenArgs` reproduced exactly, on a Debian image and on `emu:latest`: `CapEff 0`, `CapBnd 0`, `NoNewPrivs 1`,
`Seccomp 2`. Every `unshare` tried (`-U -r`, `-U`, `-m`, `-U -r -m`, `-U -r -n`, `-n`) fails with `Operation not
permitted`; `/dev/fuse` and `/dev/net/tun` are absent. Adding only `--security-opt seccomp=unconfined` keeps `CapEff
0` and `NoNewPrivs 1`, and `unshare -U -r`, `-U -r -m` and `-U -r -n` then succeed. Seccomp is the only barrier.

### 11.3 The least relaxation set

Rootless Docker (`dockerd` on a socket in a shared volume, storage on a named volume), adding one change at a time:

| Step | Added | Result |
|---|---|---|
| a | emu's profile | fails: `[rootlesskit:parent] error: failed to start the child: fork/exec /proc/self/exe: operation not permitted` |
| b | `seccomp=unconfined` | fails: `newuidmap ... fork/exec /usr/bin/newuidmap: operation not permitted` |
| c | AppArmor and system paths unconfined | fails as b |
| d | `SETUID`, `SETGID`, no `no-new-privileges` | user namespace set up; networking fails: `ip tuntap add name tap0 mode tap: exit status 1` |
| e | `/dev/fuse`, `/dev/net/tun` | passes: nested container runs, uid map `0→1000, 1→100000 (65536)` |
| f | reference only: `--privileged` | passes; the daemon still reports no cgroups |

Removing one change at a time from (e): without `/dev/fuse`, passes; without `systempaths=unconfined`, nested
containers fail with `error mounting "proc" to rootfs at "/proc"`; with `no-new-privileges`, `newuidmap: Could not
set caps`; without `SETUID`/`SETGID`, `newuidmap` cannot run; without the AppArmor option, passes (the engine has
none). The least set is section 5.1's R1 to R5.

Rootless Podman needs the same five, with `--storage-opt overlay.mount_program=` so it uses native overlay instead of
fuse-overlayfs (which fails here with or without `/dev/fuse`). Without `/dev/net/tun` its networking fails (`Failed to
open() /dev/net/tun`); without `systempaths=unconfined`, `netavark: set sysctl ... route_localnet: Read-only file
system`. A single-uid-map variant that keeps `no-new-privileges` and adds no capabilities runs a base image, but any
image that uses a second uid fails (a web server's `chown(..., 101) failed (22: Invalid argument)`), which breaks
compose and testcontainers.

### 11.4 Compatibility with the least set

The session used emu's exact `hardenArgs` (measured inside: `CapEff 0`, `NoNewPrivs 1`, `Seccomp 2`) with the docker
CLI and its plugins, `DOCKER_HOST` on the shared socket volume, and the workspace volume at the same path as in the
sidecar. Neither is a host path.

| Check | Rootless Docker | Rootless Podman |
|---|---|---|
| Nested run | pass | pass |
| `docker build` with `RUN --mount=type=cache`, default CLI (BuildKit) | pass; the cache persists across builds | fail: the CLI creates a privileged BuildKit container, which fails with `failed to prepare cgroup controllers: mkdir /sys/fs/cgroup/init: read-only file system` |
| Same build with the classic builder | fails as expected (`--mount` needs BuildKit) | pass |
| Compose: two services, a bind from the shared workspace, service-to-service DNS | pass; the nested write came back owned by uid 1000 | pass |
| Nested `--memory 256m` | not enforced: nested `memory.max` is the sidecar's 4 GiB; a 600 MB process survives | not enforced |
| Nested `--cpus 1` | not enforced: nested `cpu.max` is the sidecar's 2 CPUs | not enforced |
| Daemon cgroups | none (`Running in rootless-mode without cgroups`), the same under `--privileged` | controllers listed, but `/sys/fs/cgroup` is read-only, so limits drop |
| Nested direct egress | blocked: no external DNS (SERVFAIL), no TCP to 1.1.1.1:443 | blocked |
| Nested egress through `HTTP(S)_PROXY` | pass (HTTP 200, CONNECT 200, a package install) | pass |
| Nested resolves and reaches the proxy and the session by name | pass (resolver of the rootless network stack) | pass |
| Source address Squid sees for nested traffic and pulls | the sidecar's own | the sidecar's own |
| Daemon pulls through Squid with `HTTPS_PROXY` on the sidecar | pass (the default registry's API and content hosts) | pass (also its token host) |
| Sidecar's own direct egress | blocked | blocked |
| testcontainers-go v0.45.0 with its reaper, from the session | pass, with `TESTCONTAINERS_HOST_OVERRIDE` set to the sidecar's name; the reaper ran unprivileged | pass |
| Storage driver | native overlayfs (containerd snapshotter), no fuse | native overlay once `mount_program` is unset |
| Disk: one small build plus one pulled base image | 120.1 MB (overlayfs); 63.25 MB (vfs) | 54.1 MB (overlay); 62.74 MB (vfs) |
| Idle sidecar after one nested run | 73 MiB, 30 processes | 82 MiB, 19 processes |

The reaper mounts the socket path it reads from `DOCKER_HOST` inside the daemon's file system, which works because the
socket is at the same path in both containers (the pass is measured; the explanation is [INFERENCE]). The larger
overlayfs figure on rootless Docker is the containerd snapshotter keeping compressed blobs beside unpacked layers
[INFERENCE]; one small build does not rank the drivers for real stacks.

### 11.5 What the agent can do with the relaxed sidecar

- A default nested container on rootless Docker: `CapEff 00000000a80425fb`, `NoNewPrivs 0`, `Seccomp 2`, and
  `unshare -U -r` denied. On Podman: `CapEff 00000000800405fb`, `Seccomp 2`, and `unshare -U -r` succeeds.
- An agent-chosen `--privileged --security-opt seccomp=unconfined` nested container: on Podman it starts with every
  capability inside the user namespace (`CapEff 000001ffffffffff`) and `Seccomp 0`; tmpfs mounts and `unshare -U -r
  -m -n` work; creating a dummy network link is refused. On rootless Docker it fails (`error mounting "sysfs" to
  rootfs at "/sys"`). A nested container with chosen capabilities and `seccomp=unconfined` but without
  `--privileged` was not tried on rootless Docker [INFERENCE: likely starts].
- Host paths: a nested `-v /:/x` lists the sidecar's own file system (its socket and workspace mounts); `/Users` and
  `/Volumes` do not exist there.
- The sidecar's processes (the daemon, rootlesskit, the user-mode network stack) run with no seccomp filter, can
  create user, mount and network namespaces, have `/dev/net/tun`, and hold `SETUID` and `SETGID` in the bounding set
  without `no-new-privileges`, so the uid-map helpers' file capabilities take effect. `systempaths=unconfined`
  removes Docker's masked and read-only `/proc` and `/sys` paths for that container.

### 11.6 The spike's conclusion

A rootless daemon in a sidecar runs on this Docker Desktop without `--privileged`, `/dev/fuse` or an AppArmor option,
with the five relaxations of section 5.1, while the session keeps today's profile and reaches the daemon only through
a socket on a shared volume. Rootless Docker is the daemon to use (decision 3). Nested resource limits are not
enforced on either daemon. Egress holds, and Squid sees the sidecar's address for all nested traffic. Compared with
today's session, agent-chosen code gains unfiltered processes, unprivileged user namespaces with every capability
inside them, tun/tap and unmasked system paths, on the one kernel shared with Squid, the key forwarders, other
sessions and the shared host folders. An escape lands where a session escape lands today; what changes is how much
kernel code agent code can reach on the way. Only a kernel that holds nothing else removes the added blast radius
(section 8, decision 2 (B)).

## 12. Spike result: the engine VM on Lima (2026-12-14)

Run for #58 on Lima 2.3.1 (VZ, 4 vCPU, 8 GiB, 60 GiB, `mounts: []`), Ubuntu 26.04.1 with kernel 7.0 and Docker Engine
29.10.2, the sidecar's rootless image pinned by digest. Lima was the quickest way to boot a VZ Linux VM for the test;
the backend extends `emu-vm` instead (D-370).

- emu's Squid (the running instance's rendered config and allowlists, copied in) and the key forwarder ran unchanged;
  a request from a session reached the provider through the forwarder and Squid.
- Each of R1 to R5 is still needed. On Ubuntu's AppArmor, the sidecar also needs R6: a profile that allows user
  namespaces (docker-default refuses the daemon's mounts; `unconfined` meets
  `apparmor_restrict_unprivileged_userns=1`). It is no narrower than `unconfined` today.
- Section 11.4's matrix passed: nested run, BuildKit cache mount, compose with a workspace bind (files owned by uid
  1000), testcontainers (nginx, postgres module) with Ryuk emptying the nested daemon in about 20 s, and the CLI's
  `proxies` setting reaching run and compose containers (answering section 10). Nested limits are not enforced.
- Egress: nested containers had no external DNS and no direct TCP; through Squid, listed hosts got 200 and others 403;
  Squid saw the sidecar's address. A firewall rule in the VM dropped direct container egress except Squid's, but it
  was gone after a restart. External DNS still resolved on non-session networks, and the VM itself had open egress.
- Resources: warm boot to the Docker API 6.4 s; idle about 0.5 % of a core; 2.0 GB resident fresh and 6.7 to 7.2 GB
  after the matrix (not returned while running); 4.6 GB of disk. The sidecar idled at 88 MiB and was ready in 1.2 to
  1.5 s.
- A `-v` bind of a host path gave an empty directory (no host mounts): config is copied in, and emu's proxy compose
  file needs an equivalent on the VM.

## 13. What the engine-VM shape changed (#111)

The owner's shape for #62 is one Linux VM per container session, cloned from emu's Linux golden and deleted at its
end, with the session's tool in a container of the session image inside it (D-400, D-411). Docker in a session and in
verify is built on that route (D-470 to D-476). Against this design:

| Part of this design | On the engine-VM shape |
|---|---|
| Option 1's sidecar (5.1), rootless Docker (decision 3) | No sidecar, but rootless Docker stands: the session's VM runs rootless dockerd as the agent's uid (rootlesskit, slirp4netns), in a unit the admin starts, beside root's engine for the session container; with `docker = true` the container gets its socket (D-470). |
| R1 to R5 (5.1) and R6 (section 12) | Not applied, nor the seccomp profile proposed to narrow R1: there is no outer container to relax, and what each granted is what rootlessness needs in the guest itself (unprivileged user namespaces, the id-map helpers, a tap device), on a kernel that holds only this session. The VM is the boundary; `guest.sh check` keeps the helpers' modes and the user namespace switches. R6 is not needed: Debian's kernel does not restrict user namespaces (D-476). |
| The socket volume at the same path (5.1 item 5) | The engine's runtime directory `/run/emu-docker`, mounted into the container at the same path; the container shares the guest's `/home`, so workspace binds resolve alike. |
| `DOCKER_HOST`, `TESTCONTAINERS_HOST_OVERRIDE`, NO_PROXY (item 6) | Set; the override is `127.0.0.1`, since rootlesskit publishes ports on the guest's loopback, which the container shares. The docker CLI and its plugins come from the guest, at the engine's pinned versions, not from the session image (item 12). |
| The daemon's egress (item 7, decision 4) | The engine's proxy is the session's tunnel; its mirror is the image route in the proxy VM, through the tunnel's `127.0.0.1:3132` and the relay's socket for it, on `dev` and in verify, none on `llm` (D-471, D-463). Other registries go to the proxy and its lists. |
| Nested proxy and NO_PROXY (item 8) | slirp4netns's gateway `10.0.2.2` to the guest's loopback, and the CLI's `proxies` setting written at the tool's start, with the engine's fixed networks in NO_PROXY; everything else leaves as the agent's own connections, which the guest's filter drops (D-472). |
| The nested self-check and its image (item 13) | The engine's start checks from a container made of the guest's own bash, timeout and getent, imported and removed again; no self-check image is built (C3 not needed). |
| Volumes and reaping (items 4, 14; 7.2; D-159 amendment) | Nothing outlives the VM; the engine is stopped and files nested containers wrote under other ids are given back to the agent before every Linux export, recovery included (D-475). C4 not needed. |
| Memory (decision 5) | `docker_mem` is added to the VM's memory; one VM bounds both (D-474). Nested limits are not enforced, as in the sidecar (no cgroups in rootless mode without a user manager). |
| Verify (5.2, decision 8, D-130 amendment) | The verify run's VM runs the agent's engine; not run when it does not start; the key has the engine's sources; the result names the pulled images, read from the engine, since the route cannot tell VMs apart (D-473). |
| Threat model T2 (4.4) | The agent's code reaches user namespaces with full capabilities inside them, but only in its own VM and never as root of the guest; the guest's filter, the host's vm-pf, the tunnel, Squid's lists and emu-vm's limits all still apply (D-470). |
| The Linux host and the macOS VM route (7.1, decision 2) | Unchanged: refused. So is the container route on macOS. |
| The public-tracker rule (decision 10, D-100 amendment) | Not widened to Docker sessions (owner, #69): the amendment answered a sidecar on the shared kernel, and a Docker session's kernel is its own VM's (D-476). |
