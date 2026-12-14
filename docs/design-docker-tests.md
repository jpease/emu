# Design: Docker-backed tests for a session's repo (#44)

Status: proposal. Nothing here is built, and no DECISIONS.md entry records it yet. Section 8 lists the decisions the
owner must make, each with a recommendation; section 9 is the implementation plan for the recommended option. Part of
#38.

The problem in one line: a session has no Docker daemon, so a worker cannot run testcontainers, `docker compose`
stacks, image builds or boot checks, and "fully tested in emu" falls back to the owner's host or CI (#44).

How to cite: a task of this design cites it by section number and heading, for example "docs/design-docker-tests.md
section 5.1 (option 1)". Section numbers are stable; a section that stops applying keeps its number and says what
replaced it.

Evidence used:

- the code at commit `7ba813c`: the session's `docker run` (`containerArgs` in
  `internal/driver/docker/session_plan.go`), the hardening every container gets (`hardenArgs` in
  `internal/driver/docker/docker.go`) and its pin
  (`TestContainerArgsHardening` in `internal/driver/docker/emu_test.go`); the session network (`networkCreateArgs` and
  `createSessionNet` in `internal/driver/docker/sessionnet.go`); the address pools (`proxy.Pools.Session`, `Keys` and
  `Verify` in `internal/proxy/netpool.go`); the egress self-check (`selfCheckScript` and `runSelfCheck` in
  `internal/driver/docker/selfcheck.go`); the sidecars (`keyArgs`, `startSidecar`, `orphanSidecars` and
  `reapSidecars` in `internal/driver/docker/keyproxy.go`, `mcpArgs` in `internal/driver/docker/mcpgw.go`); the verify
  run (`verifyArgs` and `createVerifyNet` in `internal/driver/docker/verify.go`); the registry proxy
  (`internal/goproxy/registry.go`); the import's path rules (`rules` in `internal/importer/importer.go`); the task
  profile key (`internal/policy/policy_task.go`);
- DECISIONS.md: the three the issue cites, D-012 (dedicated engine VM, deferred), D-020 (no credentials and no git
  remote in the workspace) and D-092 (a policy file that cannot restrict what it names is an error); and the entries
  they and the code lead to: D-001, D-003, D-005, D-006, D-007, D-010, D-011, D-013, D-014, D-015, D-018, D-019,
  D-022, D-027, D-029, D-045, D-046, D-053, D-055, D-056, D-076, D-100, D-111, D-116, D-117, D-123, D-127, D-130,
  D-136, D-137, D-145, D-147, D-148, D-155, D-159, D-161, D-163, D-180, D-181, D-182, D-183, D-187;
- docs/concepts.md (the threat model: "Container", "Egress", "Checks on imported commits", "What a session cannot do",
  "Shared kernel"), docs/reference.md ("Checking the host"), docs/design-host-tasks.md (the task model).

Nothing was run for this document: the session that wrote it has no Docker engine. Statements about how a daemon,
a runtime or a test library behaves rest on no command run here and are marked [INFERENCE]; section 9 step 1 (the
spike) turns each into a measurement before code depends on it.

## 1. Problem and goal

### 1.1 Problem

A session has no Docker daemon and no socket (docs/concepts.md, "What a session cannot do"; D-046). A repo therefore
marks host-only every stage that needs one: `docker compose` (up, config checks, end-to-end stacks), `docker build`,
`run`, `exec` and `info`, boot checks of built images, compose lanes, conformance runs and cross-platform checks in
containers. The worker cannot run those stages or iterate on their failures, and the import's verify cannot run them
either, so emu's only gate on imported code (D-056, D-130) skips them. The repo's gate "stops at the first stage that
needs Docker" (D-045), and those stages first run on the owner's host or in CI, after review.

The one supported substitute is a server installed in the session's own image and started as a process: the
`web-test` extension's `emu-pg` starts PostgreSQL (D-053, docs/concepts.md). That covers a database, not a library
that starts containers by itself, a compose file or an image build.

### 1.2 Goal

For a repo whose owner opts in, and for the chosen option:

1. a repo whose tests use testcontainers (or a compose stack) passes them in a task (`emu task start`, D-123);
2. egress stays limited to emu's proxy, with the session's own allowlist (D-011, D-019, D-027);
3. nothing in the session, and nothing the session starts, reaches the host's Docker daemon or its socket;
4. the security properties of docs/concepts.md's "Model" table hold for every repo that does not opt in, unchanged.

Acceptance of #44, restated: a DECISIONS.md entry records the decision with the threat model of section 4, and for the
chosen option the three conditions of goal 1 to 3 are shown by an integration test and by one live task run (section
9, steps 8 and 10).

### 1.3 Not in scope

- **The macOS VM route.** The guest is macOS and has no Linux kernel to run containers (D-001, D-003). An Apple-route
  repo that opts in is refused, not silently served (section 7.1).
- **Publishing images.** Nothing pushes an image anywhere. A session's images die with it (section 6).
- **The owner's own engine.** No session, task or verify run uses the host engine's image store, contexts,
  credentials or networks.
- **Docker for the host agent.** The host agent is confined (D-147) and starts tasks only; it gains nothing here.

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

[INFERENCE] The engine's default seccomp profile allows `unshare`, `mount` and `setns` only to a container holding
`CAP_SYS_ADMIN`. With every capability dropped, a session can therefore create no user, mount or network namespace.
This matters for section 4: most of the kernel's attack surface that container escapes have used is reached through
an unprivileged user namespace. Spike step 1 checks it with `unshare -U true` in a session.

### 2.2 The network and egress

- Each session gets its own `--internal` network with an isolated gateway (`networkCreateArgs`,
  `-o com.docker.network.bridge.gateway_mode_ipv4=isolated`; D-011). It has no default route; the only way out is
  Squid, which joins the network.
- The network's /28 comes from the slice of the profile's pool that the session's class owns (`createSessionNet`,
  `proxy.Pools.Session`). Squid tells a session's class, and with it the allowlist it serves, by the source address
  (D-027, docs/concepts.md "How Squid tells sessions apart"). A repo's own hosts reach it by per-session ACLs on the
  same subnet (D-182).
- Package registries are reached only through `emu-goproxy`, a read-only proxy that answers GET and HEAD
  (`internal/goproxy/registry.go`; D-111, D-117). Their hosts are on no session's list, because an allowlist by host
  cannot tell a download from a publish (D-117, "Reason"). An `llm` session has no registry proxy at all.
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
the session ends (D-014). There is no long-lived supervisor, by decision (D-013, D-014); D-013 says to revisit that
"if the engine-VM or in-session Docker epics (#127, #128) are un-deferred".

### 2.4 Verify

`emu import` runs the repo's `verify` command on each imported branch (`verifyArgs`, `createVerifyNet`): a fresh
container from the session image with `hardenArgs`, the repo's caps, `--pids-limit 2048`, 30 minutes, no HOME or
workspace volume, no keys, and a network whose only other member is `emu-goproxy` (D-056, D-181). Its result is a
flag, never an approval (D-130). `emu-verify` runs the same command inside the session as advice (D-145).

### 2.5 The engine and its kernel

The container route has one backend, Docker (D-005). On macOS that is Docker Desktop: every session shares its single
Linux VM kernel with Squid, the key forwarders and every other container on the machine, and Docker Desktop shares
`/Users`, `/Volumes`, `/private`, `/tmp` and `/var/folders` with that VM by default (D-012; docs/concepts.md "Shared
kernel"). On a Linux host the container route runs on Docker Engine (docs/reference.md, "Checking the host"; D-161),
whose kernel is the host's own [INFERENCE: how Docker Engine runs, not checked here]. A kernel escape lands in the
Docker Desktop VM on macOS and on the host itself on Linux.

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

### 2.7 What the import shows a reviewer today

The import's path rules (`rules` in `internal/importer/importer.go`) list build files for review under "build, CI or
toolchain": `Makefile`, `justfile`, `build.rs`, `package.json`, `Cargo.toml` and others. `Dockerfile`,
`Containerfile` and compose files are not on that list; a change to them is listed only when it falls under another
rule (a dotfile, a symlink). The owner runs them on the host when the repo's host-only stages run.

## 3. What Docker-backed tests need

A repo's Docker-backed tests need, from whatever serves them [INFERENCE: from how these tools work in general, not run
here]:

1. **An engine API** the client reaches through `DOCKER_HOST` (the docker CLI, the compose plugin, testcontainers
   libraries).
2. **Image pulls by name**, usually by tag, from more than one registry. testcontainers also starts helper images of
   its own (a resource-reaper container, a socket-proxy image in some languages).
3. **Mapped ports the test process can reach.** The library starts a container, asks the engine for its published
   port, and connects to the engine host's address on it.
4. **Bind mounts of repo paths.** A compose file's `./config:/etc/x` and a testcontainers file mount resolve the path
   on the engine's file system, not the client's.
5. **Container networks and DNS** between the containers of one stack.
6. **Some outbound traffic from containers**: an emulator or a service that fetches at start.
7. **Disk**: hundreds of MiB to GiBs of image layers per stack, and BuildKit's cache for `docker build`.
8. **Sometimes privileges inside the container**: an image that runs its own engine, mounts file systems or changes
   network settings.

## 4. Threat model

### 4.1 Actors and what each controls

- **The agent in a session.** It may be prompt-injected by anything it reads: repo files, dependency code, web pages,
  issue text staged with `--issue`, `--pr` or `--issues` (D-055, D-100). It runs any process as uid 1000 in the
  session, writes the workspace and HOME, and sends any CONNECT its profile's list allows. It can iterate: run, read
  the result, change the attempt, for up to the session's 8 hours. Under options 1 and 3 it also holds the whole API
  of its daemon: it starts any image with any options the daemon grants, including a nested `--privileged` container.
- **A malicious branch.** Code that `emu import`'s verify runs (D-056). It is whatever the verify command calls, and
  the branch can change those scripts. Under option 2 it drives the verify daemon as fully as the agent drives one
  under option 1. It cannot iterate: it gets one run per import, with no web proxy, and its output reaches only the
  last 8 KiB of the verify report.
- **Session text.** Text the session writes and the host agent or the owner reads (D-123: review output, verify
  output, the handoff note). No option adds a new field the host reads; daemon output reaches the host only inside
  the verify output tail, which is already marked untrusted.
- **The host agent.** It starts tasks with a name, base and prompt only (D-137). It must not be able to turn Docker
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
| Engine socket reachable from agent-run code | no | no: a daemon of its own in a separate container | no: a daemon of its own per verify run | no, if the runtime nests a daemon |
| Agent-run code gets namespaces and capabilities inside a user namespace | no [INFERENCE, 2.1] | yes, in the daemon's container, driven interactively | yes, in the verify daemon's container, by branch code, once per import | yes, in the session container itself |
| A kernel escape lands in | the engine (Docker Desktop VM, or the Linux host) | the same | the same | the same, through the runtime's surface too |
| New outer-engine flags | none | on one sidecar per opted-in session | on one sidecar per verify run of an opted-in repo | on every session of an opted-in repo, plus a host runtime install |
| New egress | none | none: the daemon is on the session's network and served as the session (section 5.1) | none: the verify network holds only the registry proxy | none |
| Image pulls | none | through the read-only image route (section 6) on `dev` | through the same route | through the same route |
| Host files | none | none: no host path is mounted | none | none |

### 4.4 Attacks, and what each option leaves

**T1: reach the host engine.** Today the session has no socket and no engine address. Under each option the daemon
the agent drives is a separate process, in its own container (1, 2) or nested in the session (3), with its own image
store and networks. A nested container that bind-mounts the engine socket's usual path gets the nested daemon's own
socket, or nothing, because paths resolve inside the daemon's container. No option mounts a host path into the
daemon. What is left is T2.

**T2: escape through the kernel.** This is the change the feature makes. Today agent code needs a kernel bug reachable
with no capabilities, the default seccomp profile and no user namespace. A daemon that runs rootless inside a
container needs a user namespace, mount and overlay inside it, and network namespaces for its containers [INFERENCE].
The agent's containers then hold every capability inside that user namespace, which exposes netfilter, overlayfs,
mount and namespace code to code the agent chose. An escape from the daemon's container lands where a session escape
lands today (section 2.5): in the Docker Desktop VM with the shared host folders, Squid and every key forwarder, or on
the Linux host. Per option:

- option 1: the widest exposure in time and in control (8 hours, interactive, the web proxy on `dev`);
- option 2: the same kernel surface, reached by static branch code once per import, with no web proxy; a public
  exploit needs no feedback, so this narrows the attacker, it does not close the surface;
- option 3: the same surface inside the session itself, plus the runtime's own code on the host.

The defence that removes T2's blast radius is a kernel that holds nothing else: D-012's engine VM (no host mounts,
only emu's containers) or a VM per daemon (section 8, decision 2).

**T3: get around egress.** The daemon's container sits on the session's internal network with an address from the
session's slice, so Squid serves it the session's list and nothing more (D-027, D-182). Containers it starts live in
its network namespace and leave through it [INFERENCE: rootless networking translates their traffic to the
container's address], so they too reach only Squid, the registry proxy on `dev`, and the session. They have no
external DNS: the engine's resolver answers no external name on an internal network (D-011's self-check). Section 5.1
extends the self-check to run from inside a nested container, so a daemon that breaks this refuses the session.

**T4: publish through a registry.** If registry hosts were on the session's list, `docker push` with a token planted in
the content the agent reads would publish the repo's code or the session's data, the risk D-117 closed for package
registries. Section 6 serves images through a read-only route of the registry proxy, with no registry host on any
session list. No option needs a registry login, so none holds one (A7, D-020).

**T5: carry data out in image names.** A pull names a repository and tag that the upstream registry sees. Branch code
and a `dev` session can already do the same with package names (D-181, "Consequence"). On `llm` the daemon gets no
image route (section 8, decision 4), so no lookup leaves.

**T6: exhaust shared resources.** The daemon's containers live in its cgroup, so its memory, CPU and process caps bound
all of them. Image layers go to a volume on the engine's disk, which the free-space floor already measures and
enforces (D-015), with the documented overshoot of up to about 3 GB under a full-speed write (D-014). Memory is the
new cost: section 8, decision 5.

**T7: persist into a later session.** With the daemon's storage removed at the session's end (section 5.1), a
poisoned image or volume cannot reach the next session. The shared cache in the registry proxy is keyed by digest
and checked against it (section 6), so a session cannot plant a layer another session pulls. Keeping daemon state per
repo would make it like HOME, which a session can already plant into (docs/concepts.md, "What persists in HOME").

**T8: reach another session.** The daemon is on its own session's network only. Other sessions' networks are not
reachable (D-011), and the nested containers' networks are inside the daemon's container.

**T9: damage the workspace.** With the workspace mounted into the daemon's container (section 8, decision 6), a nested
container can write files there under a mapped uid the agent cannot remove, which can make the export or status
helper fail (D-007). That is a denial of the session's own import, not a crossing; the agent can already make its own
files unreadable.

**T10: work on the owner after import.** Tests that pass in emu make it more likely that the owner runs the branch's
compose file or Dockerfile on the host, with the host's engine and credentials. Those files are not on the review
list today (section 2.7). Adding them is independent of the option chosen (section 8, decision 9).

**T11: turn Docker on from inside.** A repo file, a session or the host agent must not enable the feature: the switch
is a repo-only key of the host policy, which emu never reads from the repo (D-053's rule), and a task inherits it
without a caller option (D-137).

## 5. Options

### 5.1 Option 1: a daemon per session, in a sidecar container

**How it works, end to end.** For a repo whose policy sets `docker = true` (section 7.1), on the container route:

1. **Start.** `emu run` (and so a task) starts the sidecar `<session>-docker` before the session, as it starts the key
   forwarder (`startSidecar`). The sidecar runs a rootless daemon (section 8, decision 3) from an emu helper image,
   pinned and published like the others (D-018, D-163). It carries `emu=1`, `emu.session`, the session's deadline
   and its instance labels (D-159, D-187).
2. **Outer flags.** `hardenArgs` where the daemon allows it, plus only what the spike shows it needs. The bound the
   spike must meet: no `--privileged`, no host path, no device beyond `/dev/fuse` and `/dev/net/tun`, a seccomp
   profile that is the engine's default plus the namespace and mount calls, and a root file system that stays
   read-only with the daemon's state on a volume. A sidecar that cannot meet the bound on an engine is refused there
   (section 8, decision 2).
3. **Caps.** Its own `--memory`, `--memory-swap`, `--pids-limit` and `--cpus`, and the session's CPU set (D-183), so
   the nested containers' `nproc` matches the session's.
4. **Storage.** The daemon's state is a volume `<session>-docker-data` with the deadline label. The watcher removes it
   with the sidecar when the session ends; `emu reap` removes a leftover as it removes a session network.
5. **Network.** The sidecar joins the session's network only. Its address comes from the session's /28, so Squid
   serves it the session's list. Nested containers get the session's proxy variables by default (`HTTP_PROXY`,
   `HTTPS_PROXY`, `NO_PROXY` in the daemon's container defaults) [INFERENCE: both candidate daemons accept default
   container environment].
6. **The API.** A Unix socket on a small per-session volume that only the sidecar and the session mount, at a fixed
   path in each. The session gets `DOCKER_HOST=unix://...` for it and, for testcontainers, the sidecar's name as the
   host of mapped ports (`TESTCONTAINERS_HOST_OVERRIDE`) [INFERENCE: the variable name of current testcontainers
   releases]. A TCP listener on the session network would also let Squid, the registry proxy, the key forwarder and
   the MCP gateway drive the daemon; the socket keeps the API between the two containers that need it.
7. **Mapped ports.** Published on the sidecar's address in the session network; the test process connects to the
   sidecar's name.
8. **Bind mounts.** The workspace volume is mounted into the sidecar at `/work`, the same path as in the session, so
   `./x` in a compose file names the same files (section 8, decision 6). HOME is not mounted: it holds the session's
   logins.
9. **Images.** Pulled through the registry proxy's read-only image route (section 6) on `dev`; none on `llm`.
10. **The session image** gains the docker CLI and the compose plugin, pinned by version and checksum (D-018). They
    are inert without `DOCKER_HOST`.
11. **Self-check.** `runSelfCheck` gains a second pass: the same script, run by the daemon as a nested container, must
    show the same results (no direct TCP, no external DNS, the session's CONNECT statuses). It also checks that the
    session cannot reach the daemon over TCP and that the engine the API reports is the sidecar's, not the host's.
    Any failure refuses the session, as today.
12. **End.** The session ends; the watcher (D-014) removes the sidecar, its volumes and the network. A killed `emu
    run` leaves the watcher, then `emu reap` (`orphanSidecars`, `reapSidecars`, the deadline label) as for every
    sidecar. No supervisor is needed (D-013).

The agent sees a working `docker` and `docker compose`, and testcontainers finds its engine with no repo change other
than what the library reads from the environment.

**Security consequences.** T1, T3, T4, T5 (on `llm`), T7 and T8 are closed as section 4.4 says. T2 is the cost: the
agent drives a user namespace with full capabilities inside it for the whole session. D-046's reason ("a daemon or
its socket in the session") does not apply as written: the session container keeps every flag of `hardenArgs`, and
the daemon is outside it. D-145's objection ("outside the session's caps, at the agent's demand") is answered by the
sidecar's own fixed caps: the agent chooses what runs inside them, not how much the host gives.

**Cost.**

- One sidecar per opted-in session: its memory cap (section 8, decision 5), its start time [INFERENCE: seconds; the
  spike measures it], and each nested image's layers on the engine's disk for the session's life.
- First pulls per image through the registry proxy, then from its cache.
- A new helper image to pin, publish and keep current (D-163), and a daemon whose own advisories must be followed.
- Code: a third sidecar kind in the docker driver, volume cleanup in the watcher and reaper, a self-check pass, a
  policy key, the image route (section 6).

**What it rules out later.** Nothing that options 2 or 3 would allow: the sidecar is the component option 2 reuses.
It commits emu to per-session components beyond the two it has, which is the point D-013 asked to revisit. It does
not fit the macOS VM route.

### 5.2 Option 2: a Docker-capable stage in import's verify

**How it works, end to end.** For a repo whose policy sets `docker = true`, `emu import`'s verify (D-056, D-181)
starts the same sidecar for each verify run, on the run's own network (`createVerifyNet`), with the run's deadline and
caps. The verify container gets `DOCKER_HOST` for it. Images come from the registry proxy's image route, which is the
verify network's only other member (D-181). The sidecar and its volumes go with the run. A sidecar that does not
start makes the run "not run", because emu failed, not the branch; once it runs, every non-zero exit flags the branch
(D-056's rule for exit 125). The result joins the verify record like any other, and `verify_report` comparisons work
unchanged (D-148).

**Security consequences.** The daemon runs branch code, so "the agent never drives the daemon" holds only for the
session's agent: the branch drives it, with the same kernel surface (T2, section 4.4). What it narrows is the
attacker: one run per import, no web proxy, no keys, 30 minutes, no feedback before the run ends. Its result stays a
flag (D-130).

**Cost.** The sidecar of option 1 and the image route of section 6, without the session wiring. Each verify run pulls
its images (from cache after the first). Verify already starts the registry proxy first (D-181).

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
engine for opted-in repos.

### 5.4 Comparison

| | Option 1 | Option 2 | Option 3 |
|---|---|---|---|
| Meets acceptance item 1 (passes in a task) | yes | no | yes |
| Gate covers Docker stages (D-056) | only with option 2's stage too | yes | only with option 2's stage too |
| Agent can iterate on failures | yes | no | yes |
| Session container's hardening | unchanged | unchanged | weakened |
| Kernel surface (T2) | widened for opted-in sessions | widened for opted-in verify runs | widened for every process of opted-in sessions |
| Works on Docker Desktop, personal plan | if the spike's bound holds [INFERENCE] | same | no (D-012) |
| New host install | none | none | a runtime |
| New components | one sidecar kind, the image route | same | runtime, image route |

## 6. Image pulls: a read-only route in the registry proxy

Options 1 and 2 both need images, and neither may reach a registry host directly (T4). The registry proxy already
does this for npm, PyPI, crates.io, Hex and rustup: GET and HEAD only, packages cached, index documents passed through
(`internal/goproxy/registry.go`; D-117, D-181). The image route extends it:

- **Path.** One prefix per upstream registry, for example `/oci/<registry>/v2/...`, serving the registry protocol's
  read side only: manifests and blobs, GET and HEAD. Every other method and path gets 405 or 404, so `docker push`
  through it fails.
- **Which registries.** A fixed default (the public default registry) plus a global host-policy list the owner
  extends; the hosts go on Squid's `goproxy` listener list (`allow-goproxy.txt`), on no session list. A registry not
  listed is refused at the proxy.
- **Tokens.** The proxy fetches the anonymous pull token itself and adds it upstream; the client's credentials are
  never forwarded. Private images are unsupported, as private package registries are (D-117), until a host-held
  credential (D-116) is wired to them.
- **Cache.** Blobs and manifests fetched by digest are cached and checked against the digest before they are stored or
  served, so the cache, shared by all sessions, holds only what the digest names. Tag lookups pass through uncached:
  tags move. The cache counts against the proxy's 10 GiB and its concurrent download limit (docs/concepts.md "Other
  caps"; D-181).
- **The daemons.** Each sidecar's registry configuration points every listed registry at its prefix as a mirror
  [INFERENCE: Podman's registries configuration can mirror any registry; Docker's daemon option mirrors only the
  default one, which is part of decision 3].
- **Profiles.** On `dev` sessions and in verify runs only. An `llm` session's daemon has no image source.

[INFERENCE] The public default registry limits anonymous pulls per source address. All of emu's pulls leave from the
owner's address; the cache keeps repeats off that limit for blobs, not for tag lookups.

## 7. Settings and limits

### 7.1 The switch

A repo-only host-policy key, `docker = true`, read only from the owner's policy file, never from the repo (D-053's
rule; T11). Following D-092, it is an error where it cannot act:

- in the global table (repo-only);
- for a repo whose route is the macOS VM (D-001): the session refuses at plan time, naming the key, instead of
  starting without a daemon;
- with names in the repo's `env` table that would redirect the client (`DOCKER_HOST`, `DOCKER_CONTEXT`,
  `DOCKER_CONFIG`, `TESTCONTAINERS_*`), refused as D-155 refuses `GIT_CONFIG_*`.

`emu policy show` names it, and the session banner says the session has a daemon, on which profile, with which image
source. A task inherits it with the rest of the repo's policy; the task caller cannot set or clear it (D-137).

### 7.2 Limits that stay

- The machine cap counts tasks, ticks and VM slots (D-136); a docker-enabled session is still one task.
- The free-space floor covers the daemon's volume, since it is on the engine's disk (D-015).
- The deadline, watcher and reaper apply to the sidecar as to every `emu.session` container (D-013, D-014).
- Nothing the daemon builds or pulls leaves the session; only commits do (D-006, D-007).

## 8. Owner decisions

Each decision lists the options, the recommendation and the best long-term choice. Section 4's threat model is the
basis for each.

1. **Which option.**
   - (a) Option 1 alone. (b) Option 2 alone. (c) Option 1 for sessions and tasks, then option 2's verify stage reusing
     the same sidecar. (d) Option 3.
   - **Recommendation: (c).** Option 1 is the only one that meets acceptance item 1 and lets the worker fix its own
     failures; option 2's stage makes the gate (D-056, D-130) cover the same stages, at little extra cost once the
     sidecar exists. Option 3 fails on Docker Desktop (D-012) and weakens the session container itself.
   - **Best long-term: (c).**
2. **Where the daemon's kernel is.**
   - (a) The current engine, for opted-in repos only, with the T2 exposure stated in docs/concepts.md ("Shared
     kernel") and in the session banner, and refused on an engine where the spike's bound (section 5.1, item 2) does
     not hold. (b) D-012's engine VM first (Lima or Colima, no host mounts), then the feature on it. (c) A Linux VM per
     daemon, through emu's own VM tool.
   - **Recommendation: (a), with D-012 un-deferred now**, because its trigger "the in-session Docker epic is wanted"
     fires with this decision. The feature stays off for every repo the owner does not opt in, and an opted-in repo is
     a choice the owner makes knowing T2. The macOS default host folders shared with Docker Desktop's VM are the
     largest part of T2's blast radius; D-012 removes them.
   - **Best long-term: (b).** It moves every session and daemon off a kernel that sees host folders, without D-005's
     objections to a VM per session (start time, a second backend). (c) isolates each daemon further but needs Linux
     guests in emu's VM tool, works only on macOS, and adds a boot per session.
3. **Which daemon runs in the sidecar.**
   - (a) Rootless Podman serving its Docker-compatible API. (b) Rootless Docker.
   - **Recommendation: let spike step 1 decide, against the bound of section 5.1 item 2, preferring (a)**
     [INFERENCE: Podman runs without a root daemon and mirrors any registry; the rootless Docker images have
     documented the need for `--privileged`]. If neither meets the bound on Docker Desktop, decision 2 becomes (b).
   - **Best long-term:** whichever meets the bound with the fewest outer flags; the API the session sees is the same.
4. **Image source.**
   - (a) The registry proxy's read-only image route (section 6) on `dev` and in verify; none on `llm`. (b) Registry
     hosts on the `dev` list. (c) Images the policy lists, pinned by digest, which the host loads into each sidecar.
   - **Recommendation: (a).** It keeps D-117's rule (no session can publish) and its one-proxy, shared-cache design. A
     repo that needs images in its tasks sets `task_net = "dev"` (D-127). (b) reopens publishing (T4). (c) costs a
     full image transfer per session and makes the owner list every helper image a library starts.
   - **Best long-term: (a)**, with (c) as a later addition only if `llm` tasks need images.
5. **The sidecar's memory and CPU.**
   - (a) Its own repo-only `docker_mem` (default: the repo's `mem`), and the session's CPU set and quota shared. (b) The
     session's memory split between the two. (c) A fixed size.
   - **Recommendation: (a).** A test stack's memory is the stack's, not the tool's; splitting starves both. Sharing the
     CPU set keeps the CPU a session uses where D-183 put it. The cost: a docker-enabled session can use up to twice
     its `mem`, which docs/concepts.md ("Docker Desktop limits") must say.
   - **Best long-term: (a).**
6. **The workspace in the daemon.**
   - (a) Mounted read-write at `/work`. (b) Mounted read-only. (c) Not mounted; files reach containers only through the
     API's copy calls.
   - **Recommendation: (a).** Compose bind mounts and testcontainers file mounts then work unchanged. The risk is T9, a
     denial of the session's own import.
   - **Best long-term: (a).**
7. **How long the daemon's state lives.**
   - (a) One session: removed with the sidecar. (b) Per repo, kept like HOME.
   - **Recommendation: (a).** The registry proxy's digest-checked cache gives most of (b)'s speed, and (a) keeps T7
     closed.
   - **Best long-term: (a).**
8. **Verify's sidecar start failure.**
   - (a) "Not run", stated. (b) A flag.
   - **Recommendation: (a)**, as D-056 treats a `docker run` that never started; a non-zero exit of the command still
     flags.
9. **Review list.**
   - Add `Dockerfile`, `Containerfile`, `*.dockerfile` and compose files (`compose.y(a)ml`, `docker-compose*.y(a)ml`) to
     the import's "build, CI or toolchain" rule (`rules` in `internal/importer/importer.go`).
   - **Recommendation: yes, whatever option is chosen** (T10); it is a review listing, not a block.
10. **Decision records.** On approval: one new DECISIONS.md entry per decision above, with section 4 as the threat
    model; D-046 amended (a daemon outside the session, for opted-in repos), D-145's rejection amended (the sidecar's
    caps are fixed by the host, not chosen by the agent), D-012's status updated per decision 2, and D-013's revisit
    note answered (no supervisor: the watcher and reaper cover the sidecar).

## 9. Implementation plan (recommended option)

Sizes: S is up to a day, M two to four days, L one to two weeks. Each step is one issue. Steps 2 and 3 need nothing
else; 5 needs 1, 3 and 4; 6 needs 5; 7 needs 5; 8 needs 5 to 7.

1. **Spike: the sidecar on each engine (M).** On Docker Desktop (personal plan) and on Docker Engine on Linux: for
   rootless Podman and rootless Docker, the smallest outer flags that run a daemon in a container on an internal
   network; whether the session today can `unshare -U` (section 2.1); nested containers' egress, DNS and source
   address as Squid sees it; a compose stack with a bind mount from a shared volume; a testcontainers test from the
   session over a socket on a shared volume; start time, idle memory and disk per stack; pulls through a registry
   mirror over HTTP. *Output:* a section of this document with the measurements, and decisions 2 and 3 settled.
   *Gate:* if no daemon meets the bound on Docker Desktop, stop and take decision 2 (b).
2. **Review list (S).** `rules` in `internal/importer/importer.go` gains the container files of decision 9; the
   importer's path tests cover them; docs/concepts.md ("Getting work out") names them.
3. **Read-only image route (L).** `internal/goproxy/oci.go` beside `registry.go`: the prefixes, GET and HEAD only,
   the anonymous token, digest checks before cache and serve, size bounds, path validation; the registry list as a
   global policy key; the hosts on `allow-goproxy.txt` (`internal/proxy/proxyconf.go`). *Tests:* unit tests against an
   `httptest` registry (methods refused, push paths refused, a wrong digest never cached or served, tags not cached,
   client credentials dropped); a fuzz target for the path parser; `proxyconf_test.go` for the listener list.
4. **Policy keys (S).** `docker` and `docker_mem` in `internal/policy` (repo-only), the refusals of section 7.1,
   `emu policy show`, `internal/cli/policy.go`'s help. *Tests:* `policy_*_test.go` for placement, the VM route
   refusal and the `env` names.
5. **The sidecar on the docker route (L).** `internal/driver/docker/dockerd.go` beside `keyproxy.go`: the plan, the
   arguments (`dockerdArgs`, pinned by a test as `TestContainerArgsHardening` pins the session's), the data and socket
   volumes with deadline labels, start before the session and readiness, the session's `DOCKER_HOST` and library
   variables in `containerArgs`, the CPU set, removal by the watcher and `emu reap` (volumes added to the sweep), the
   self-check's nested pass in `selfcheck.go`. The daemon image under `image/dockerd/`, built by `emu build` and
   published with an `image.pin` line (D-163). The docker CLI and compose plugin in `image/Dockerfile`, pinned.
6. **Tasks (S).** Nothing beyond policy inheritance; a task test that a docker-enabled repo's task gets the sidecar
   and that no caller field turns it on (`internal/task`).
7. **Verify stage (M).** `verifyArgs` and `createVerifyNet` start the sidecar on the run's network; the "not run" rule
   of decision 8; the run key gains the daemon so an earlier result runs again once (as D-181 did for the network).
8. **Integration tests (M).** Under `just integration`, with a fake registry behind the image route through an
   integration-only override (as D-076 does for the key forwarder): a fixture repo whose test starts a compose stack
   with a bind mount and connects to a mapped port; from a nested container, direct TCP and external DNS fail and
   CONNECTs get the session's statuses; the session has no engine socket and the API reports the sidecar's engine;
   a killed `emu run` leaves no sidecar or volume after the watcher, then after `emu reap`; a verify run passes the
   same test and flags a branch that breaks it.
9. **Documentation (S).** docs/concepts.md: "What a session cannot do", "Container", "Egress", "Disk", "Shared kernel"
   and "Docker Desktop limits"; docs/reference.md: the keys and a "Docker in a session" section; the session guide
   (`internal/guide/guide.go`): that `docker` works when the owner enabled it, and on which profile images come.
10. **Live check and decisions (S).** The owner runs one task on a repo whose tests use testcontainers, with
    `task_net = "dev"`, and checks `emu denied` for the session; the DECISIONS.md entries of decision 10 are added.

Total: about four to six weeks of work, of which steps 3 and 5 are most. Steps 1 and 2 can start at once.

## 10. Risks and what is unverified

- **The spike's bound.** Whether a rootless daemon runs in a container on Docker Desktop without `--privileged` is
  unverified [INFERENCE]; the whole of option 1 on the current engine rests on it (decision 2's gate).
- **The session's namespaces today.** That a session cannot create a user namespace rests on the engine's default
  seccomp profile [INFERENCE]; section 4.3's first row depends on it.
- **Nested networking.** That nested containers' traffic reaches Squid from the sidecar's address, and nothing else,
  is [INFERENCE]; the self-check's nested pass makes it a start-time check rather than an assumption.
- **testcontainers on the chosen daemon.** Its helper containers, its host detection and its use of the Docker API on
  a Podman service are unverified [INFERENCE].
- **Registry behaviour.** Anonymous pull limits, token flows of registries other than the default, and multi-platform
  manifests through the route are unverified.
- **Kernel advisories.** Once agent code holds a user namespace, each kernel advisory with a local escalation through
  one is a D-012 trigger in its own right; the owner follows Docker Desktop's kernel updates as `just integration`
  already asks for engine updates (D-011).
