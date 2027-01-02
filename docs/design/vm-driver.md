# Design: the driver interface and the macOS VM driver (#61)

Status: implemented. It follows the owner decision on #62 recorded in DECISIONS.md (D-003) and the owner's note on #61 that
the Apple driver targets a VM. *As implemented* notes mark where the build differs from the original proposal.

Evidence used:

- the code at commit `8e18198` (`internal/emu`, `compose.yaml`, `justfile`);
- the spike tool `spike/macvm` and the anchor script `spike/pf-guest-anchor.sh`;
- the spike logs and scripts of 2026-11-26 (kept on the owner's machine, not in the repo);
- issues #61, #62, #64, #66, #42, #43, #45, #58, #63, #69 and #19.

Statements that rest on neither the code nor a spike result are marked [INFERENCE]. Section 9 lists the owner
decisions; each place below names the option it assumes.

## 1. Where the routes differ

Every step that depends on the route goes through `driver.Driver`: run, sync, export, inventory, status, idleness,
clean, build size and destroy. Only `Registry.For` reads `repo.RouteApple`.

Two differences between the backends shape the interface:

- **What makes a workspace idle.** A container can outlive `emu run`, so the idle check needs the per-repo `flock`
  and a `docker ps` by slug label. A VM is live while its `emu-vm` holds the clone's lock.
- **What enforces the caps after `emu run` dies.** For containers, the `com.emu.reap` LaunchAgent and the per-session
  watcher. For a VM, `emu-vm` itself.

On macOS `emu run` needs no Docker: every VM session's egress goes through the proxy VM (D-511, D-512). The container
route, and with it the Docker stack's proxy, runs on Linux hosts only.

## 2. The driver interface

### 2.1 What the code needs, compared with the issue's proposal

Issue #61 proposes `Driver{Seed, Run, Export, Status, Clean, Destroy, Doctor}`. The call sites need these changes:

- **Add `Inventory`.** `ls`, `rm`, `gc` and `clean` list each backend's workspaces (docker volumes, the VM store).
- **Add `Live`.** The idle check needs an answer from the backend: running containers by label, or a VM still
  shutting down. The caller keeps the per-repo lock and builds `Idle` from the lock and `Live`, as `proveIdle` does.
- **Add `Sync`.** It differs from `Seed`: it fetches into `refs/host/` of an existing clone and fails without one
  (`sync.go:108-145`).
- **Add `Size`.** `warnBuildSize` and `clean`'s before/after report measure build output per backend. On the VM
  route, the size is measured in the guest at export (`session.warnBuildSize`).
- **Add `Reap`.** `emu reap` is the backstop that runs outside the `emu run` process. Each backend has its own:
  deadlines, floors and session networks for containers; orphan clones and leftover pf rules for VMs.
- **Fold `Include` into `Seed`.** It always follows the seed in the same preflight.
- **Batch `Status`.** It takes every workspace in one call. The container backend probes each workspace in its own
  container, a few at a time (`runProbes`), so one repo's git filters never see another repo's workspace (D-010).
- **Give `Destroy` a scope.** `--fresh` drops the clone and keeps HOME; over another repository's workspace it drops
  both (#219). `rm` and `gc` drop both.
- **`Doctor` is the per-session preflight**, including the free-space floor at start. Long checks, such as the golden
  boot of `emu vm doctor`, are admin commands of one backend, not interface methods.
- **Keep admin commands out of the interface.** `emu vm install` and similar commands belong to one backend.

### 2.2 Go signatures

Package `internal/driver`. The types it uses come from the packages in section 3: `repo`, `workspace`, `sys`.

```go
// Kind names a backend in ls output, messages and policy show: "container" or "macos".
type Kind string

// Defaults are a backend's run defaults that policy show prints when no flag or policy sets them.
type Defaults struct {
	Mem  sys.Mem
	CPUs string
}

// SeedSpec is what a session or --fresh needs in the workspace before the tool starts.
type SeedSpec struct {
	Slug    repo.Slug
	Repo    repo.Path
	Src     repo.SeedSource              // branch to bundle
	Ident   repo.GitIdent                // user.name / user.email for the clone
	Bundle  func(ctx context.Context) (string, error) // makes the seed bundle; called only when the workspace has no clone
	Include string                       // tar of --include paths, "" for none
}

// Session is one resolved emu run, after flags and policy.
type Session struct {
	Slug    repo.Slug
	Tool    tool.Tool
	Args    []string     // tool.Args(o): --no-daemon, the yolo flag, extra args
	Net     proxy.Profile
	Mem     sys.Mem
	CPUs    string
	Timeout sys.Timeout
	MinFree sys.Size
	Env     []string     // the tool's provider keys, NAME=value
	TTY     bool
}

// StatusJob asks for one workspace's unimported work.
type StatusJob struct {
	Slug     repo.Slug
	Patterns []string // build-output patterns that are not work
	Haves    []string // host commits, see workspace.Haves
}

// Scope selects what Destroy removes.
type Scope int

const (
	ScopeClone Scope = iota // the clone only (--fresh); HOME and logins stay
	ScopeAll                // clone and HOME (rm, gc --delete)
)

type Driver interface {
	Kind() Kind
	Defaults() Defaults

	// Doctor refuses unless a session on repo can start now, including the --min-free floor on the disk the
	// session writes to and room there for the live sessions (D-602). It never falls back to another backend.
	Doctor(ctx context.Context, repo repo.Path, minFree sys.Size) error

	// Inventory lists this backend's workspaces; (nil, nil) when the backend is not set up on this host.
	Inventory(ctx context.Context) ([]workspace.Info, error)

	// Live names what is still using slug's workspace beyond the per-repo lock (running containers, a VM shutting down).
	Live(ctx context.Context, slug repo.Slug) ([]string, error)

	Seed(ctx context.Context, idle workspace.Idle, s SeedSpec) error
	Sync(ctx context.Context, idle workspace.Idle, bundle string, src repo.SeedSource) error

	// Run runs one session to its end and returns the tool's exit status. err is set only when the tool never
	// started. The backend enforces s.Timeout, s.MinFree, s.Mem and s.CPUs, including after the emu process dies.
	Run(ctx context.Context, idle workspace.Idle, s Session) (rc int, err error)

	// Export writes a git bundle of the workspace's branches (uncommitted work on emu-wip-export) to w. The caller
	// caps w (importBudget) and verifies the bundle on the host.
	Export(ctx context.Context, idle workspace.Idle, slug repo.Slug, patterns []string, w io.Writer) error

	// Status reports, per job, what export would bring back that the host lacks.
	Status(ctx context.Context, jobs []StatusJob) []workspace.Probe

	// Size is what Clean with the same arguments would free.
	Size(ctx context.Context, slug repo.Slug, langs []repo.Lang) (sys.Size, error)
	Clean(ctx context.Context, idle workspace.Idle, langs []repo.Lang, caches bool) error
	Destroy(ctx context.Context, idle workspace.Idle, scope Scope) error

	// Reap is the backstop `emu reap` runs every 10 s from the com.emu.reap LaunchAgent.
	Reap(ctx context.Context) error
}

// Registry picks backends. For is the only place a repo's platform turns into a backend.
type Registry struct{ Container, MacOS Driver }

func (r Registry) For(p repo.Path, forceLinux bool) Driver // MacOS for Apple-platform repos unless forceLinux
func (r Registry) All() []Driver                          // ls, rm, gc, clean, reap
```

`workspace.Probe` is the parsed status probe, so each backend parses its own output. `probeOutcome` stays in the
workflow and compares the probe with the host's `hostView`.

**`Export` takes `Idle`.** `Import` takes the per-repo lock, as `sync`, `rm` and `clean` do. So it waits for nothing,
and it is refused while another emu command holds the repo.

**Which backend `Import` uses:** the backends whose `Inventory` holds the slug, preferring `For(repo, false)`.

### 2.3 What the workflow keeps

`Run`, `Import`, `Sync`, `list`, `remove`, `gc`, `clean` and `policy show` keep these steps and call the driver
for everything else:

- policy, slug and `--include` parsing;
- the per-repo lock and the `removable` check before `--fresh` or `rm`;
- the session-end note (`sessionEnded`) and `sessionStartFailed`;
- the workspace records (`~/.local/state/emu/workspaces/<slug>.json`);
- the host half of import (`importBundle`: verify, fetch with hooks off, assess, write `refs/agent/<slug>/*`).

`RouteApple` appears only in `Registry.For`. That meets the acceptance test #61 states: "no route checks outside
drivers".

### 2.4 The drivers

- **`docker`**: the container code: `containerSession`, `superviseContainer`, `sessionnet.go`, `reap.go`, and the
  seed, sync, export, status, clean and size scripts.
- **`vm`**: section 4. Kind `macos`; it is `Registry.MacOS`.

## 3. Package split

### 3.1 Layout

`internal/emu` holds the workflow layer; everything else has its own package.

| Package | Holds |
|---|---|
| `cmd/emu` | `main` (unchanged) |
| `internal/cli` | command table, parsing, completion, usage text, `Execute`, `version` |
| `internal/emu` | the workflow: `Run`, `Import`, `Sync`, `ls`/`rm`/`gc`/`clean`, session-end notes, records |
| `internal/driver` | the interface, `Registry`, `Session`, `SeedSpec`, shared helpers (`parseKiB`) |
| `internal/driver/docker` | the container backend |
| `internal/driver/vm` | the macOS VM backend |
| `internal/wsscript` | the Bash scripts that run inside an untrusted workspace: seed, sync, export, status, clean, size (3.2) |
| `internal/docker` | the docker CLI wrapper (#65), used by `driver/docker` and `proxy` |
| `internal/proxy` | Squid config rendering, allowlists, pools, `NetProfile`, host ports, `Up`, compose |
| `internal/importer` | bundle verification, risk assessment, ref writing, `emu review` |
| `internal/workspace` | per-repo lock, `Idle`, `LiveError`, records, `Info`, `Probe`, `workState`, gc policy, `ls` rendering |
| `internal/repo` | `Path`, `Slug`, platform detection, `IncludePath`, `BranchName`, `SeedSource`, bundles, `Lang` and cache policy |
| `internal/policy` | `policy.toml` |
| `internal/tool` | tool table, provider-key filtering, `Args` (the tool's arguments and its yolo flag) |
| `internal/config` | `Config`, `LoadConfig`, assets materialization, temp dirs |
| `internal/sys` | units, `diskProbe`, `cappedWriter`, `passthrough`, `info`/`quiet`/`statusOf`, `shellQuote`, `sanitize`, the error types |

`policy.EnsureProxy` renders the proxy files and calls `proxy.Up`.

Tests sit with the code they test. The integration tests split by backend: container tests go to `driver/docker`,
VM tests to `driver/vm`. Proxy tests go to `proxy`.

### 3.2 Shared workspace scripts

The `wsscript` package holds the Bash that runs inside an untrusted workspace. The docker and VM drivers run the same
scripts. In the guest they run under macOS `/bin/bash` 3.2. They use arrays, `read -d ''` and process substitution,
which 3.2 supports [INFERENCE: not run].

## 4. The VM driver

### 4.1 The VM tool: build, entitlement, shipping

The VM tool is a small Swift program that drives Virtualization.framework. The spike (the prototype work for #62)
built `spike/macvm` (Swift, 324 lines), which covers what the driver needs:

- `install`: hardware model, machine identifier, auxiliary storage, a sparse disk and `VZMacOSInstaller`.
- `clone`: `FileManager.copyItem`, which is an APFS `clonefile`, plus a fresh machine identifier and MAC address.
- `run`: NAT networking, `--cpus`/`--mem-gb`, save and restore. SIGINT or SIGTERM asks the guest to stop; a second
  signal forces the stop.

`just macvm` builds it with `swift build -c release` and signs it ad hoc:
`codesign -f -s - --entitlements macvm.entitlements` (`com.apple.security.virtualization`). The spike ran it
headless as a command-line binary, with no app bundle or provisioning profile.

The production tool, `emu-vm`, adds:

1. **`run --deadline UNIX --min-free BYTES`.** The VM process enforces the deadline. Every second it checks the free
   space on its bundle's volume (`statfs`). When either limit trips, it pauses the VM, then stops it.
2. **Stop when the parent dies.** At start it watches its parent process
   (`DispatchSource.makeProcessSource(.exit)` on `getppid()`). If `getppid()` already returns 1, the parent is gone
   and it exits at once. When `emu run` dies, it asks the guest to stop, then forces the stop after a grace period.
   No VM outlives the `emu run` that started it.
3. **Locks.** It holds an `flock` on `<clone>/lock` for its whole life. It also inherits `emu run`'s slot-lock file
   descriptor (`ExtraFiles`), so the slot frees only after the VM process exits (4.5).
4. **`clone --mac MAC`.** A fixed MAC address per slot instead of a random one (5.4).
5. **A machine-readable start line** on stdout, such as JSON with the pid, MAC and bundle path.

Where the tool lives and how it ships is owner decision 3 (section 9). The options are a Swift binary beside `emu`,
the same binary embedded in emu's assets, or Go with cgo inside `emu`. The choice affects #63 (a self-contained
binary):

- **Embedding** means `go build` needs the Swift build first. `go:embed` fails at compile time when a pattern matches
  no file. So plain `go build ./...` and `go test ./...` would break on a machine without the Swift output, unless a
  build tag guards the embed. The copy written out under `~/.local/state/emu/assets/<digest>/` keeps a valid ad-hoc
  signature, because the signature is part of the Mach-O bytes [INFERENCE: not run from that path].
- **A binary beside `emu`** keeps `go build` free of the Swift step. `just build` and `just install` then build, sign
  and install both. `emu`'s doctor checks that `emu-vm` exists and carries the entitlement
  (`codesign -d --entitlements`).
- **Developer ID signing and notarization stay on hold** (D-040). When they happen, `emu-vm` is signed with the same
  identity. [INFERENCE] `com.apple.security.virtualization` is not a restricted entitlement (ad hoc signing works,
  per the spike), so Developer ID signing needs no provisioning profile. Not verified.

### 4.2 Golden image lifecycle and provisioning

A golden image is the prepared macOS VM that every session clones. Images live under a host-specific directory; they
can be regenerated and are not backed up (D-003). `emu` cannot hard-code that path, so the proposal is a global-only
policy key, `vm_dir`, with a default under the home directory (D-705). It must be on APFS, and the golden and its clones
must share a volume so `clonefile` works. `doctor` refuses when `vm_dir` is not APFS or has no golden.

Building a golden has these stages:

1. **Base install** (`emu vm golden create IPSW`): `emu-vm ipsw-url`, a `curl -C -` download, then `emu-vm install`.
   The spike took 296 s for a 150 GB sparse disk. On macOS 27 emu then sets the admin account up by itself (D-566).
   Otherwise the owner does a manual step: first boot with `--gui`, Setup Assistant, an admin account, Remote Login on,
   no Apple Account. In the spike, Setup Assistant hung on its last screen until a forced restart (#62).
2. **Provision** (`emu vm golden provision`): clone the base, boot the clone, and run an embedded provisioning script
   over SSH as admin. Then shut the clone down cleanly and publish it, stopped and read-only, as
   `golden-<date>-<script digest>`. The base and the published golden never boot again. Sessions clone the newest
   golden. A golden is deleted once a newer one exists. Deleting it breaks no clone, because APFS clones are
   independent files. Provisioning holds a VM slot (4.5).
3. **What the script does.** Each step comes from the spike unless marked otherwise.
   - `chmod 700 /Users/admin`. The agent's primary group is `staff`, so without this it could list admin's home
     (#62 spike section 4; D-003).
   - Drop the search domain that DHCP passes in from the host's network (the spike's guest inherited one).
     [INFERENCE] Set a manual search domain such as `invalid` with `networksetup -setsearchdomains`: a manual value
     overrides the DHCP one, and `Empty` reverts to DHCP. Check with `scutil --dns`. Untested.
   - No DNS servers. `networksetup -setdnsservers Ethernet Empty` leaves only the DHCP resolver 192.168.64.1, which
     answered nothing on the spike host and which pf blocks anyway.
   - Set the system web and secure web proxy (`networksetup -setwebproxy/-setsecurewebproxy`), plus
     `HTTPS_PROXY`/`HTTP_PROXY` and their lower-case forms in a root-owned `/etc/zshenv` block. Both point at the
     guest-side address of the chosen proxy path: `127.0.0.1:3128` for the `ssh -R` tunnel, `192.168.64.1:3128` for
     pf rdr (section 5). The system settings bypass the proxy for `localhost`, `127.0.0.1` and `::1`: `URLSession`
     reads them and not `NO_PROXY`, and without the bypass sends `http://localhost` to the proxy (#267).
   - Create user `agent`: `dscl` with `UniqueID 601`, `PrimaryGroupID 20`, shell `/bin/zsh`, `Password '*'`, then
     `createhomedir`, and add it to `com.apple.access_ssh`. No admin rights, sudo, `_developer` group or
     `DevToolsSecurity`. Its desktop login at boot is the one exception (`agent-login`, #174). On a base that allows UI
     automation (D-579), `display-awake` also keeps the display from sleeping; UI tests need no `DevToolsSecurity`.
   - **sshd** (#199). `/etc/ssh/sshd_config.d/000-emu.conf` allows public keys only: no password, no
     keyboard-interactive, no root login, no `~/.ssh/rc`. It reads each account's key from a root-owned
     `/etc/ssh/emu-keys/USER`, so the agent cannot add a key sshd honours. The per-user `authorized_keys` files are
     removed.
   - **Admin password.** It is replaced by 128 random bits that nobody keeps; the admin's key and sudo rule stay.
     Root cannot reset the password of an admin that holds the guest's SecureToken without the old password. The
     Setup Assistant's first account holds it (`sysadminctl -secureTokenStatus` says ENABLED). So `admin-setup.sh`
     replaces that password at `golden create` (stage 1) and records it in `/etc/emu/admin-password-replaced`
     (#348), and `admin-lock` then skips the reset. A token holder without that record keeps its Setup Assistant
     password. `admin-lock` says so and writes `/etc/emu/admin-password-kept`. The golden checks
     (`golden provision`'s last step, `emu vm doctor`) fail on that marker, because that password plus the sudo rule
     puts guest root one local `su` away. The golden checks test all three: public keys only, the root-owned keys
     and the admin password.
   - **Session identity** (#187). Nothing is installed for it. Once ssh answers, emu runs
     `provision.sh session-id-read` as root over the admin's login. The script mounts the `emu-id` virtiofs share
     on a fresh 0700 root mount point under `/private/var/run`, prints its 64 hex digits and unmounts it. It then
     replaces the clone's ed25519 host key with a fresh one and prints the new public key (5.8, #344). When
     `golden provision` publishes a golden whose `provision.sh` does both, it writes the sidecar file
     `vm_dir/golden-....bundle.session-host-key` beside it.
   - The agent's own simulator device (`xcrun simctl create agent-iphone ...`, run as agent). Its UDID is recorded in
     a root-owned file, because two devices with the same name broke `name=` destinations.
   - Xcode and the iOS runtime, copied in as a tar stream over SSH (spike: 9.9 GB in 51 s), never over virtiofs.
     Then `simctl runtime add` for the runtime cryptex, and `xcodebuild -license accept` and `-runFirstLaunch`
     [INFERENCE: the spike accepted the license but did not record the commands].
   - The agent CLIs at the versions `image/Dockerfile` pins (`@anthropic-ai/claude-code@2.1.334`,
     `@openai/codex@0.173.0`, `@google/gemini-cli@0.72.0`), root-owned under `/usr/local`. They install through the
     dev proxy path, so a pin change means a new golden.
   - Ad-hoc signing as the default for builds. [INFERENCE] `XCODE_XCCONFIG_FILE` points at a root-owned xcconfig
     with `CODE_SIGN_STYLE=Manual`, `CODE_SIGN_IDENTITY=-`, `DEVELOPMENT_TEAM=` and
     `PROVISIONING_PROFILE_SPECIFIER=`, the flags that made 6111 tests run in the spike. Untested as an environment
     default.
   - A guest firewall against guest-to-guest traffic (5.7): `provision.sh guest-pf`, owner decision 9a (#349).
   - The golden's SSH host public key goes into a host-side `known_hosts` under `~/.config/emu/vm/`. The spike used
     `StrictHostKeyChecking=no`; the driver must not.
4. **Admin SSH access.** Admin keeps passwordless sudo and its SSH key, so provisioning can be rerun on a clone.
   `golden provision` uses the host-side admin key. A session uses it for the steps whose result the agent must not
   supply (#202):
   - the self-check (4.3 step 5);
   - the include, context and `home_seed` refreshes (step 6), run as `agent` through the admin's `sudo`;
   - installing the GitHub context as root (step 6, #84).

   Every other session step uses the agent key. Both keys stay under `~/.config/emu/vm/`, mode 600.

### 4.3 One session

This section walks through one session. It assumes persistence model A (4.4, owner decision 5) and the `ssh -R` proxy
path (owner decision 2).

1. **Workflow.** Take the per-repo lock, check `Live` (no clone of this slug may hold its lock), and check
   `removable` for `--fresh`.
2. **`Doctor`.** The proxy is up. `emu-vm` exists and has the entitlement. A golden exists, with the
   `.session-host-key` sidecar (#187, #344). The pf helper is installed (`sudo -n vm-pf check`). `--min-free` holds
   on `vm_dir`'s volume and on the state directory's volume.
3. **`Seed`.** Host side only. When the store (4.4) holds no workspace for the slug, write the seed bundle and the
   `--include` tar into the store's `pending/`.
4. **`Run`:**
   0. **Recover leftovers.** Export each leftover clone of the slug into the store as `emu import` does (boot,
      export, stop, delete), or refuse and name `emu import` (#202). A session never starts in a guest an earlier
      session ran in.
   1. **Take a slot** (4.5), or refuse.
   2. **Load the pf rules.** Run `sudo -n vm-pf up` under a host-wide `flock` (`$EMU_HOST_STATE/vm/vm-pf.lock`, shared by
      every emu instance, D-189), so it never runs at the same time as `down` (5.3).
   3. **Clone and boot.** Clone the golden to `vm_dir/sessions/<slug>-<pid>.bundle` with the slot's MAC. Start
      `emu-vm run` with `--cpus`, `--mem-gb`, the deadline plus an export grace, the floor, and
      `--share emu-id=DIR:ro`. DIR is a new 0700 directory under `$EMU_TMP` that holds this boot's 32 random bytes
      as hex (#187). A golden without the `.session-host-key` sidecar is refused before anything boots, naming
      `emu vm golden provision`.
   4. **Wait for the guest and check its identity.**
      - Wait for the slot MAC's lease in `/var/db/dhcpd_leases` (world-readable; the spike's `ipfor` read it), then
        for SSH as `agent` with the pinned host key.
      - The wait for ssh also waits for the guest's pf filter (5.7). The probe that proves ssh prints the filter's
        state. While the record is missing, each one-second poll is a new short ssh, for up to 2 minutes. Nothing
        long-lived opens before the filter is loaded.
      - Run `provision.sh session-id-read` over the guest admin's login, retrying for up to 60 s. Compare its output
        with DIR's token in constant time. A different token refuses the session at once, and so does no token
        within the 60 s. In both cases nothing has been sent to the guest.
      - On a match, pin the host key the guest printed after the token in the clone's `known_hosts`. Every later ssh
        of the session uses that file, never the golden's pin again (#344).
      - DIR is deleted when this step ends, whatever its result (5.8).
      - The same command first sets the guest's clock to the host's and last prints the guest's time (D-770). A clock
        more than 2 s off then is set once more, with the offset added. From here on `followClock` compares the host's
        time of day with its monotonic clock every 2 s and sets the guest's clock when they moved 1 s apart, as they do
        while the host sleeps (D-771).
   5. **Self-check** over the guest admin's login. A failure refuses the session. The check uses the admin's login
      because the confinement is the VM's, and the agent's startup files and key play no part in that login (#202).
      - The guest's own pf filter must be loaded at this boot: the root-owned record `/var/run/emu-guest-pf` and the
        root-owned, unwritable `/etc/emu/guest-pf.conf` (#410; the same read `agent.sh check` does).
      - Direct `https://1.1.1.1`, `192.168.64.1:22` and `192.168.64.1:53` must fail.
      - The proxy must reach an allowlisted host.
      - For llm, `github.com` must get a 403.

      This catches a missing pf anchor without reading pf state.
   6. **Push the workspace in** over SSH stdin, each item as a single file:
      - the stored `repo.tar` and `home.tar`, or the pending seed bundle;
      - pending sync bundles;
      - the include tar;
      - with `emu run --issue`, `--pr` or `--issues` (#84), the staged GitHub context;
      - a 0600 env file with the provider keys.

      The GitHub context travels as a tar built in memory from emu's temp directory, and is never written to the
      store. It goes over the guest admin's ssh: `sudo` deletes `/private/var/emu-context`, extracts the tar into a
      new one, then runs `chown -R root:wheel` and `chmod -R a=rX`. `EMU_CONTEXT` in the env file names it. The path
      is outside the agent's home and the clone, so `home.tar`, `repo.tar`, the export and the status probe never
      hold it.

      The env file's keys come from the host's `~/.config/emu/env` through `toolEnv`, as for containers. The
      exception is a key the forwarder holds (*as implemented*, #137). That key goes on the stdin of a host
      `emu-keyproxy`, which listens on an owner-only Unix socket under `$EMU_TMP`. The env file gets the tool's base
      URL `http://127.0.0.1:3129` and the placeholder instead (D-023: the macOS VM route's key forwarder runs on the
      host behind a Unix socket). Since #112 the forwarder is a container in the proxy VM, behind the same socket
      (D-511, section 13).

      Guest scripts come from `wsscript` and run as `agent` with `bash -c`. Once `home.tar` is in, the agent's ssh
      login runs its shell startup files first. So the include extraction and the context and `home_seed` refreshes
      (with the files they receive) run over the admin's login, as
      `sudo -n -u agent /usr/bin/env -i HOME=... PATH=... /bin/bash --noprofile --norc -c <script>` (#202). A
      refresh that fails or does not place a path stops the start.

      The calls of one login share one ssh connection for the push (5.8). Some steps install a root-owned path
      under `/private/var`: the GitHub context, the commit hooks, the import pre-check, an MCP file. They run
      alongside the agent's steps instead of after them, since each reads only its own stdin and writes only its
      own path. Each step keeps its own ssh call, span and failure message, and the first failure stops the push
      (D-164).
   7. **Open the tunnel, then start the tool.** The tunnel is `ssh -N -R 127.0.0.1:3128:127.0.0.1:<port>`, plus
      `-R 127.0.0.1:3129:<socket>` when a key is held. The tool runs with `ssh -t agent@G ...`. `emu run` keeps its
      1-second disk poll and its timer.
   8. **Export.** When the tool exits, times out or is interrupted, export as `agent` into the store, capped by
      `importBudget` on the state volume: the bundle (`export`), `repo.tar` (the work tree and `.git` minus output
      patterns), `home.tar` and the status probe output. The status probe runs first and gives the agent back read access
      to its own files in the clone and in what `home.tar` holds.
   9. **Stop.** Ask the guest to stop (the spike's t62 stopped in 11 s), then delete the clone. Call `vm-pf down` if
      no other emu VM holds a slot, and release the slot.
5. **Workflow.** `sessionEnded` uses `Status`, which reads the stored probe.

**Start cost.** These numbers come from the session-start trace: 20 warm runs of `emu run shell -- true` on a 29 KB
fixture, on one M4 Max ([session-start-baseline.md](../measurements/session-start-baseline.md)). p50 is the median and p90 the 90th
percentile.

- `session.start` is 35.0 s at p50, and `emu run` takes 41.9 s end to end.
- The clone takes 7 ms.
- `vm.start` to a working SSH is 7.3 s. Of that, `ssh.wait` is two probes taking 5.3 s together, with a 2.0 s sleep
  between them.
- `boot` as a whole is 8.6 s, counting the bridge wait (0.76 s), `pf.up` (0.13 s) and the session-id check (0.23 s).
- The self-check takes 8.9 s.
- `workspace.in`, which pushes the repo, HOME and seed, takes 5.0 s for the fixture. `tar.repo` is 0.66 s at p50
  (2.1 s at p90) for 29 KB, so the cost is mostly a fixed cost per `ssh` call.

The spike's 9.9 GB copy took 51 s. A 5 GiB HOME adds about 32 s to this push and about 15 s to the export
([HOME size](../measurements/session-start-baseline.md#home-size-2026-12-08-376)). Repo-size scaling is not measured.

With one ssh connection per login and the root installs running alongside the agent's steps (D-164, #307),
`workspace.in` is 3.2 s at p50 and 3.9 s at p90 on the same fixture (20 warm runs). `session.start` is then 27.8 s at
p50; the step after `workspace.in` waits on the guest's first `xcrun` (#312).

**Warm start.** A warm start (4.8 s) restores a bundle's own saved state (`measure.sh`: s1 saved, then s1 restored).
Sessions boot cold, so they cannot use it. A fresh clone gets a new machine identifier, so it cannot restore the
golden's saved state [INFERENCE: untested]. Keeping the golden's identifier in every clone would allow it, but that is
untested. It would also bring two VMs with one identifier, a 3.7 GB state file per session, and a stale DHCP lease and
clock in the restored guest.

### 4.4 Workspace persistence between sessions

Where a VM session's workspace lives between sessions is owner decision 5. The container route keeps a workspace
volume and a HOME volume per repo. `ls`, `rm`, `gc` and the session-end note probe that state for unimported work
without running a session. With a VM per session there are three models, and the sections above assume model A.

- **A: export when the session stops.** The clone is deleted after every session. A host-side store,
  `~/.local/state/emu/vm/ws/<slug>/`, holds:
  - `repo.tar`, `home.tar` and `export.bundle`;
  - `status`, the probe output with the host's haves at export time;
  - `pending/` (seed bundle, sync bundles, include tar), `applied/` (what the started clone took from `pending/`) and
    `meta.json`.

  The outbox of #84 (`emu-outbox/` in the agent's home) is part of `home.tar`. `emu outbox` reads it from there on
  the host with Go's `archive/tar`, as tar data only. It takes the regular `*.md` entries directly under
  `emu-outbox/`, within ghctx's size and count limits, and counts and leaves out the rest. The outbox is readable
  once a session's export is committed. While a session runs, it shows the previous session's drafts. With a
  leftover clone, it refuses until `emu import` or the next `emu run` recovers the clone (4.7).

  Nothing in the store is extracted or run on the host. `export.bundle` goes through `importBundle`'s checks. The
  tars are opened only in the next guest, except that `emu outbox` and `Clean` read `home.tar` as tar data. What each
  command does under A:
  - **Import** reads `export.bundle`.
  - **`Status`** applies `probeOutcome` to the stored probe with the current host view.
  - **`Sync`** stores the bundle in `pending/`. It is fetched into `refs/host/` at the next session's start, so the
    message says "queued for the next session" instead of "synced".
  - **`Clean`** without `--caches` frees nothing, because output patterns are never stored. `--caches` rewrites
    `home.tar` without the `HomeDirs` entries, using Go's `archive/tar` (entries copied, never extracted).
  - **`Destroy`** deletes files.

  None of them boots a VM or takes a slot. Every session runs on the newest golden. The store must not sit under
  `vm_dir`, because it holds unimported work and `vm_dir` is not backed up. Under `~/.local/state` it is covered by
  the Time Machine policy of #13 [INFERENCE: the state directory is not in the exclusion].
- **B: a persistent clone per repo.** Session start is simpler. But `import`, `ls` statuses, `sync` and `clean` each
  have to boot the clone, which takes a slot and about 14 s. Anything the agent planted in the guest system or its
  `~/Library/LaunchAgents` survives into the next session of that repo: the persistence #42 was about. The clone
  also stays pinned to the golden it came from until `--fresh`, and each clone holds 3-7 GiB (spike).
- **C: a per-repo data disk attached to a fresh clone.** No tarballs. But host-side status and import would need
  either a boot or a host mount of an APFS image the agent wrote, and emu should not mount that. Mounting it in the
  guest without a GUI login is untested.

Under A, what `home.tar` carries is part of the decision. The proposal is the agent's home minus `~/Library`, which is
outside the per-repo HOME. Golden provisioning keeps DerivedData and SwiftPM's shared cache outside `~/Library`
(D-691), so `home.tar` carries them. The spike
measured a 17.5 s package resolve with the checkouts seeded.

### 4.5 Slots and the two-VM limit

Virtualization.framework allows at most two macOS VMs to run at once on a host. The spike's third VM got
`VZErrorDomain Code=6 "The maximum supported number of active virtual machines has been reached."`
VMs that emu does not manage count against the limit, and so does golden provisioning. Whether Docker Desktop's Linux
VM counts was not isolated [#62].

- **Slots** are `$EMU_HOST_STATE/vm/slots/{0,1}` (default `~/.local/state/emu-host-shared`), each taken with a
  non-blocking `flock`. Every emu instance (`EMU_INSTANCE`) shares them, since the limit and the slots' MACs are the
  host's (D-189).
  The holder writes its slug, purpose (session, provision, recovery), the VM's memory, pid and, for a named instance,
  the instance into the file, for messages and `emu ls` (D-603). `emu run` passes the descriptor to `emu-vm`, so a slot
  stays taken until the VM process exits, not just until `emu run` does. Without this, a new session could start while a
  killed one is still shutting down, and fail with Code=6.
- **A third session** is refused or queued with a clear message (owner decision 6). There is no fallback to another
  route. The default is to refuse and name the holders:
  ```
  error: both macOS VM slots are in use (app-1a2b3c session, 16 GiB, pid 4242; emu-4d5e6f session, 16 GiB, pid 4311);
  run again when one ends, or add --wait to queue
  ```
  `--wait` blocks on the slot locks in order and prints the same line once.
- **Code=6 with a free emu slot** means a macOS VM outside emu holds the license slot. Refuse with that message;
  do not retry.
- **Host memory.** Every VM, macOS, Linux or proxy, takes its slot only while all of them fit under `vm_mem` (D-650).
  With a 16 GB guest, each VM's process used 18.0-18.8 GiB during builds and 25-26 GiB during tests
  (spike). Two VMs plus Docker Desktop's 19.5 GiB cap can exceed the spike host's 64 GiB. VM sizing is owner
  decision 8.

### 4.6 Caps without a supervisor

The table shows what enforces each cap on each route, and what still enforces it after `emu run` dies.

| Cap | Containers | VM driver | After `emu run` dies |
|---|---|---|---|
| `--timeout` | `emu run` timer; `emu reap` reads the `emu.deadline` label | `emu run`, backed by `emu-vm --deadline` (note 1) | `emu-vm` stops the VM at once (parent death) |
| `--min-free` | 1 s poll; `emu reap` reads the `emu.minfree` label | `emu run` and `emu-vm` both poll `vm_dir`'s volume (note 2) | `emu-vm` |
| `--mem` | `docker --memory` | `VZVirtualMachineConfiguration.memorySize` (note 3) | the framework |
| `--cpus` | `docker --cpus` | `cpuCount`, rounded up, at least the image's minimum | the framework |

1. At the deadline, `emu run` ends the tool, exports and stops the VM. `emu-vm --deadline` is set to the deadline
   plus an export grace. Both count only the time the Mac is awake: emu passes the time of day the deadline falls at
   when it starts `emu-vm`, which counts from there on `mach_absolute_time` (D-800).
2. `emu run` polls every 1 s. On a breach it pauses the VM, skips the export and stops the VM, leaving the clone for
   recovery (4.7).
3. `memorySize` is the guest's RAM. The guest pages or kills processes inside itself; there is no host-side kill and
   no "memory cap" message. The VM process's resident memory on the host sits above this size (4.5).

The VM process is the session and dies with `emu run`. So the VM route needs no polling enforcer, and it has no
container-style gap of the kind #22 and #64 describe (up to about 20 s, the reaper interval). It still has a gap:
after `kill -9` of `emu run`, the guest keeps running for about 30 s (the VM process's shutdown wait), with its
published port and tunnel egress live. The published address stays held about 20 s longer (#108). `emu reap` only
cleans up after VMs (4.7).

### 4.7 Crash recovery and reaping

This section covers what happens to a VM session that ends without a clean stop.

- **`emu run` killed (or a host crash) after the workspace is in the guest.** `emu-vm` stops the guest. The clone
  stays on disk unexported and holds the session's work. `Inventory` reports it as a `macos` workspace with status
  "unexported clone". `meta.json` marks the clone as started (`started`) once the push in `workspace.in` finishes,
  before the tool can spawn.
  - The next `emu run` on the slug first recovers it as `emu import` does, then starts in a fresh clone. If the
    export fails, it refuses and names `emu import` and `emu run --fresh --force` (#202).
  - `emu import` boots it as a recovery (taking a slot), exports it, stops it and deletes it. If that fails, it says
    so and also names `emu run --fresh --force`.
  - `emu run --fresh --force` deletes it (`Destroy` with `ScopeClone`) and the store's clone files, and keeps
    `home.tar` and the logins. `emu rm --force` deletes it with the whole workspace.
  - Either of those prints one `discarded <clone>` line to stderr. The line names the clone that started but was
    never exported, and the work it held that is now gone (#410). A clone whose export is recorded, or one killed
    before its workspace went in, prints nothing: the store has what it held.

  Nothing deletes it automatically.

  While `vm_dir` is missing (an unmounted volume), the clone cannot be listed, but `meta.json` still names it
  as started and not as exported. `Status` then reports the workspace as unexported with the missing `vm_dir` as the
  reason, `Inventory` leaves it unsized, and `Export`, the outbox, `clean --home` and a session's start refuse. A
  `Destroy` after `--force` drops the record too, so `emu reap` deletes the clone once `vm_dir` is back.
- **`emu run` killed during the start** (#371), before the `started` record. The clone holds nothing the store lacks.
  The guest may have no repo yet, a half-extracted tree, or a host key that its identity check swapped and the host
  never pinned (no `known_hosts` in the bundle). Booting it to export would fail, or would export a truncated tree
  over the store's last good copy and drop the pending seed and syncs.

  So a stopped clone with no record is not a leftover. The next `emu run` on the slug, `emu rm`, `--fresh`,
  `clean --home` and `emu reap` delete it with a note. `emu reap` does so only while no slot is held, since a
  starting session creates its clone before `emu-vm` holds its lock. `emu import` boots nothing for it and exports
  from the store. `Status` and `Inventory` ignore it. The records of the started and of the exported clone are cleared
  when the next session starts, so a later clone with the same pid-based name is not mistaken for either.
- **Killed between export and delete.** `meta.json` records the export, and `emu reap` or the next `emu run` deletes
  clones whose lock is free and whose export is recorded.
- **What was queued** (sync, `--include`, context, `home_seed`, siblings). `pending/` holds what the next session
  applies, `applied/` what the started clone already holds. The rename comes before the `started` record: the other
  order would leave a started clone beside a full `pending/`, which cannot be told from newly queued work. Recovering
  a leftover drops `applied/` and leaves `pending/` for the next session. Before it reads or writes the queue, emu
  settles `applied/`:
  - the export of the started clone is recorded: it is removed;
  - the started clone exists, or `vm_dir` is missing (an unmounted volume, the clone may come back): it is kept;
  - otherwise it is queued again, and a newer entry of the same name in `pending/` wins. The records of what the clone
    held (`context.applied`, `home-seed.applied`) are dropped with it.

  A leftover of an emu without `applied/` has its whole `pending/` counted as applied. `emu run --fresh` and `emu rm`
  drop both directories.
- **pf rules left loaded.** When `emu reap` can take the pf `flock` without waiting and no macOS slot lock is held, it runs
  `sudo -n vm-pf check`, then `down` unless nothing is loaded.

  *As implemented*, reap only probes each slot: it takes the slot and drops it at once, and holds none while sudo
  runs. So a session starting meanwhile is not refused with both slots in use. That session loads the rules under
  the pf `flock`, so after the `down`.

  To keep an idle host from running sudo every 10 s, reap asks only while a file this user can read says the rules
  may be loaded. That file is the marker `$EMU_HOST_STATE/vm/pf.loaded`, or vm-pf's own `/var/run/emu-vm-pf.token`
  (owned by root, mode 0600, in a directory anyone may search, so `stat` works without privileges).
  - `up` writes the marker under the pf `flock` before it runs vm-pf, since a failed `up` rolls nothing back.
  - Under the same `flock`, `end` removes the marker after a `down` that worked. `reap` removes it after a `check`
    that found nothing loaded or a `down` that worked.
  - Once a day (`$EMU_HOST_STATE/vm/pf.checked` dates it), a `check` runs without either file. This catches an anchor
    loaded by hand or by an emu that wrote no marker.

  None of this changes vm-pf, so an installed copy needs no new `emu vm install`.
- **A hung guest.** `emu-vm` forces the stop after its grace period. `emu reap` never kills VMs.

### 4.8 Command surface

- `emu vm install` / `emu vm uninstall`: install or remove the root-owned pf helper and its sudoers rule (section
  5.3). They use sudo, once.
- `emu vm golden create IPSW`, `emu vm golden provision`, `emu vm golden ls`. *As implemented*, `ls` boots nothing.
  It lists `vm_dir`'s goldens oldest first, each with:
  - its publication time (UTC) and age in days;
  - the guest's macOS version and build (from a `.macos` file beside each golden);
  - the digest of its inputs;
  - its state: the newest is the one sessions clone, and `running` means its emu-vm lock is held.
- `emu vm doctor`: the per-session `Doctor`, plus a golden check run in a recovery-style boot (admin home 700, search
  domain, no DNS, agent in `com.apple.access_ssh`, agent simulator, CLI pins). It prints the guest's macOS and the
  golden's age. It warns past 60 days, or when the host's macOS is newer than the guest's; the guest never updates.

`--force-linux` sends an Apple-platform repo to the container route.

## 5. Network enforcement per session

This section describes the macOS guest, which has a NIC on vmnet that vm-pf confines. A Linux guest (sessions, the proxy
VM, the build VM and the golden's boots) has no network device, so none of 5.2's rules, 5.3, 5.4, 5.6 or 5.7 applies to
it: 5.9 describes it. Running the macOS guest that way too is rejected for now (DECISIONS D-565,
[measurements](../measurements/vsock-transport.md)).

### 5.1 What has to hold (spike, verified with the llm and dev profiles)

- The guest reaches only the host proxy, on its session's profile.
- DNS, ICMP, direct internet, the LAN and every other host port are blocked. Without a rule, the spike guest
  reached the host's sshd over IPv4 and IPv6.
- All IPv6 arriving on `bridge100` is dropped. Guests get a ULA on the bridge's /64 and no IPv6 default route, so
  IPv6 reaches only the host.
- DHCP to the host's bootpd and host-initiated SSH to the guest's port 22 stay open.

### 5.2 Proxy path (owner decision 2)

Both paths worked in the spike. Either way pf must drop guest egress, IPv6 and host ports.

- **pf redirect (rdr) per guest address** (`spike/pf-guest-anchor.sh`, recorded in DECISIONS D-003). Every guest uses
  `192.168.64.1:3128`, and pf redirects it per guest address to `127.0.0.1:<llm port>` or `<swift port>`. The
  profile depends on the guest's IPv4 address, so the anchor changes on every session start and stop, with
  arguments. A guest that gains root can take another address. It can take the other guest's address to get that
  guest's profile, or an unlisted address that no rule matches unless a subnet-wide block follows the per-guest
  rules (the spike's rules have none).
- **`ssh -R` tunnel** (tested in the spike with `-R 127.0.0.1:3128:127.0.0.1:3128 -R 127.0.0.1:3130:...`: llm
  404, dev 200, github.com refused on llm). The guest uses `127.0.0.1:3128`. The host's `ssh` forwards only the
  profile's port, which the guest cannot change. pf then needs no per-guest rule: it drops everything guests on
  the subnet send except DHCP and SSH replies. Egress ends when the host's `ssh` ends, including when `emu run`
  dies. All proxy traffic for a session goes through one SSH connection. The spike moved 9.9 GB over SSH in 51 s,
  but proxy throughput through `-R` with many parallel fetches was not measured.

emu uses the `ssh -R` tunnel. It removes per-session pf arguments, the address-spoofing case and the rdr rule, and
changes the wording of the DECISIONS D-003 consequence that names the rdr.

Rules for the `ssh -R` path, in an anchor under `com.apple/` (the stock `/etc/pf.conf` evaluates
`anchor "com.apple/*"`, which the spike script checks before loading):

```
pass out quick on bridge100 inet proto tcp from 192.168.64.1 to 192.168.64.0/24 port 22 keep state
pass in  quick on bridge100 inet proto udp from any port 68 to any port 67 keep state
block drop in quick on bridge100 inet from 192.168.64.0/24 to any
block drop in quick on bridge100 inet6 all
```

No rule names a guest or lets one out, so root in any guest gets no direct egress.

While loaded, these rules affect every vmnet NAT guest on the host, so they are loaded only while a macOS VM of emu's
runs (5.3). `bridge100` is the interface vmnet creates for the first NAT VM, and `192.168.64.0/24` is the default shared
subnet. The helper must find the bridge whose IPv4 address is `192.168.64.1` and refuse if there is none
[INFERENCE: the name and subnet can differ when other vmnet users exist or the subnet setting is changed; not seen
in the spike].

### 5.3 Installing the rules without a hand-run sudo script (owner decision 1)

The VM route needs root for one thing: loading and flushing the pf anchor and holding a pf enable reference. The
options:

1. **An argument-less root-owned helper plus one sudoers rule.** `/usr/local/libexec/emu/vm-pf` (Bash, about 60
   lines; the spike script minus argument parsing) is copied root-owned by `emu vm install`. `/etc/sudoers.d/emu`
   grants the user exactly `vm-pf up`, `vm-pf down` and `vm-pf check`, as full command lines, after `visudo -c`.
   - `up` loads the static rules above and takes a `pfctl -E` token (stored in `/var/run`).
   - `down` flushes them, kills guest states and releases only its own token.
   - `check` prints whether the anchor holds the rules and pf is enabled.

   The rules exist only while an emu VM runs, and nothing survives a reboot (anchors and `/var/run` do not, and
   neither do VMs). `emu` serialises `up`/`down` with a user-owned `flock`. Drift is the existing content check
   (`drift.go`) on one file.
2. **A boot-time LaunchDaemon with a static anchor.** No sudoers rule. The rules are loaded permanently and
   re-asserted on a timer. Other vmnet NAT guests on the host lose egress permanently.
3. **The emu Go binary installed root-owned with fixed subcommands** (#66's proposal). The same sudoers shape as
   1, but the privileged code is compiled Go and harder to read than 60 lines of shell (#66's trade-off). For one
   helper of this size, #66's argument for one language mostly does not apply.
4. **An `SMAppService` launchd daemon with XPC.** Needs an app bundle and signing (#63, held), plus approval in
   System Settings [INFERENCE: ad hoc is likely refused for daemons; untested].

emu uses 1, the smallest standing root surface: no daemon, no arguments, rules only while VMs run. The privileged
code stays readable shell.

### 5.4 Guest addresses

vmnet's DHCP server (`bootpd`) assigns addresses. The driver reads the lease for the clone's MAC from
`/var/db/dhcpd_leases`, as the spike did. Each slot has a fixed, locally administered MAC, so the leases file holds two
emu entries instead of one per session. [INFERENCE] With random MACs and a one-day lease, a few hundred sessions a
day could exhaust the /24. In the spike a DHCP renewal kept `.7`.

With the `ssh -R` path the address carries no network profile (with rdr it would). It still decides which VM
receives the workspace, HOME, GitHub context and env file, so the driver does not take the lease's word for it. A
lease records whatever hardware address its client declares, and every clone has the same host key (5.8). Neither
identifies the VM that answers.

`waitGuest` does the check. It sits behind `waitSSH` and `waitBooted`, which session start, `emu vm doctor`,
`emu vm golden provision` and `golden create`'s first boot use. It works like this:

- It tries every lease naming the slot's MAC, newest first.
- It sends a `true` probe to the address. The host has a neighbour (ARP) entry only for an address it has just
  talked to, so the probe comes first. The probe pushes nothing.
- It accepts the address only when the host's neighbour table maps it to the slot's MAC, which `emu-vm` sets on the
  VM's network card (NIC).

emu reads the table with `arp -an -i <bridge>` as root, through `sudo -n vm-pf neighbours`, because macOS 27's `arp`
shows an unprivileged user no entries. A guest without root cannot answer ARP with another NIC's MAC.

`TestVMLeaseSpoofRecorded` (`-tags vm`, two sessions) checks whether `bootpd` records a lease under a client
identity that an unprivileged guest process chooses. On host macOS 27.2.1 (26B131) `bootpd` refused it (slot 0's
leases unchanged). The test is rerun after macOS updates, and the neighbour check holds either way. Against a guest
with root, the per-session identity of 5.8 ties the answering VM to the boot.

### 5.5 `--net` mapping

| `--net` | Host listener the tunnel forwards to | Allowlist |
|---|---|---|
| `llm` | `127.0.0.1:<PORT_LLM>` (default 3128) | `allow-llm.txt` (+ `allow_llm`) |
| `dev` | `127.0.0.1:<PORT_SWIFT>` (default 3130) | `allow-llm` + `allow-dev` + `allow-swift` (+ `allow_dev`), the swift listener |

The container-only dev listener 3129 is not published on the host (`compose.yaml`). Squid's `swift` listener
serves only sources outside the container pools (`squid.conf.in:45-46`). Connections from the host's `ssh` qualify.

### 5.6 IPv6

Dropped on `bridge100` by the static rule. The guest gets no IPv6 route out, and IPv6 only ever reached the host
(spike).

### 5.7 Guest to guest

Two guests share the vmnet bridge. Traffic between them is bridged at layer 2, where host pf may not see it
(`spike/pf-guest-anchor.sh` header; DECISIONS D-003). So an agent in one guest could reach services the other agent
runs, such as a dev server on `0.0.0.0`.

It cannot log in to the other guest's sshd. sshd takes public keys only, the agent's private key stays on the host,
and the agent's own password (#174) is useless to sshd.

emu implements option (a) (#349, owner decision 9). It is not tested on a real host. The options:

- **(a)** A pf ruleset inside each guest, set by golden provisioning, that accepts inbound only from
  `192.168.64.1`. Only the receiving guest's root can lift it, and that root is not the attacker.
- **(b)** The host sysctl `net.link.bridge.pfil_member=1`, so the host's pf sees bridged traffic. This is a
  host-wide change.
- **(c)** Accept the exposure, with at most 2 guests.

The test: two clones, `nc -l` in one, `nc` from the other, with the anchor loaded (`TestVMGuestToGuestBlocked`, which fails on a reachable listener).

### 5.7a Watching the rules and the tunnel during a session (#203)

`watchEgress` (beside `watchFloor`) checks the pf rules and the tunnel from the tunnel's start until the tool ends.
Every 5 seconds it runs `sudo -n vm-pf check`.

Either of two events ends the session: a status other than 0 (a `sudo` failure included), or the tunnel's `ssh`
exiting. The session ends like a floor breach: the tool is ended, there is no export, the clone is kept, emu exits
125, and the message names which of the two happened. The rules are not reloaded, and a guest may hold open
connections.

The poll lives in `emu run`, because `emu-vm` outlives it and stops the VM when it dies. The poll's cost on a real
host is not measured.

### 5.8 SSH client hardening

Every `ssh` emu runs uses:

- `-F /dev/null`, so the owner's `~/.ssh/config` (ForwardAgent, ControlMaster, ProxyCommand) never applies;
- `-i <key> -o IdentitiesOnly=yes -o UserKnownHostsFile=<pinned> -o StrictHostKeyChecking=yes`;
- `-o HostKeyAlgorithms=ssh-ed25519`, the one key type emu pins, so a server offering another is refused;
- `-o ForwardAgent=no -o ForwardX11=no -o ExitOnForwardFailure=yes -o BatchMode=yes`;
- on connections other than the tunnel, `-o ClearAllForwardings=yes`;
- `-o ControlMaster=no -o ControlPath=none`, except for the calls of step 6's push (4.3). There, each login's calls
  share one connection (`ControlMaster=auto`, `ControlPersist=60`, one socket per login in a 0700 directory under
  `$EMU_TMP`). emu asks that connection to exit when the push ends, before the tool starts.

A shared socket belongs to the login that opened it, and only that login's calls name it. So no command ever runs
under another login (#202). The commands and their shell startup files are the same as on a connection of their own
(DECISIONS D-164).

OpenSSH refuses server requests to open forwarded channels for ports it did not forward.

A guest command run over the agent's login prints text the agent controls, because the login's startup files run
first. emu limits what it takes in:

- The host keeps at most 1 MiB of a command's stdout, and 16 MiB of the status probe's. A command that prints more
  is stopped and its step fails (#346).
- Stdout and stderr that no caller routed reach the owner's terminal one line at a time through `sys.Sanitize`,
  each line after `guest: `. A line over 8 KiB is cut with `[cut by emu]`.
- Only the tool's own ssh gets a terminal: emu's relay between it and the owner's, whose filter leaves out what does
  more than draw (DECISIONS D-700, D-701). Without the relay, emu filters the tool's stdout and stderr where they are a
  terminal.

All clones share the golden's host key. So the golden's pin identifies "a clone of this golden", not one session.
emu ties a connection to one session in three layers.

**The neighbour check** (5.4) ties the address to the NIC `emu-vm` gave this VM. An unprivileged guest cannot
imitate it. A guest that gains root may be able to send frames and answer ARP under the other slot's MAC
[INFERENCE: whether vmnet drops frames whose source is not the NIC's MAC is untested].

**The per-session identity** (#187) closes that at boot:

- Each boot of a session clone gets 32 random bytes in a read-only `emu-id` virtiofs share that only that VM has.
- emu has the guest's root mount the share and print the bytes (`provision.sh session-id-read`, over the admin's
  login, #202).
- emu compares them in constant time before the tunnel opens or anything is pushed (4.3 step 4).

Root in the other guest has no such share, so it cannot answer with the token. A boot-time LaunchDaemon cannot read
the token: macOS's privacy controls deny a launchd job reading a virtiofs share, while a process under sshd may.

**A fresh host key per boot** (#344) covers the rest of the boot. The token proves only the connection it arrives
on. A guest with root could still take the address over after the check, and every later connection would trust
the golden's key, which that guest holds too. So the same command binds the rest of the boot to the checked VM:

- Once the token is read, the guest's root replaces the clone's ed25519 host key with a fresh one and prints its
  public key after the token.
- emu pins it in `known_hosts` inside the clone's bundle. The tunnel, the self-check, the push (its shared
  connections included), the tool, the status probe and the export all use that file.
- A guest that answers at the address later presents the golden's key, or any other key, and fails host-key
  verification before it receives anything.

launchd starts sshd per connection, so the new key is presented from the next connection on [INFERENCE: not yet
confirmed on a live boot].

The pin stays with the clone. So `emu import`'s recovery of a leftover clone pins the key its session's guest made.
A clone older than #344 has no such file and is reached with the golden's pin.

`emu vm doctor`'s throwaway clone also gets an identity and a fresh key and reads them the same way. That makes
doctor the live check; it verified the identity read on macOS 27.2.1 (26B131).

Boots without a share are not checked: provisioning, `golden create`'s first boot, and `emu import`'s recovery of a
leftover clone. The recovery boot sends the guest no workspace, environment or key, only the host's commit ids for
the status probe. Provisioning and the recovery boot set the guest's clock over the admin's login (D-770).

### 5.9 Linux guests: no network device, ssh over vsock (#266, D-565)

`emu-vm run` gives a Linux guest no network device, so the guest has no route out, whatever runs in it and whatever its
root does. ssh is the only connection, and emu opens it:

```
ssh -o ProxyUseFdpass=yes -o ProxyCommand="emu-vm ssh-connect SOCK" ... -- NAME
 `- emu-vm ssh-connect SOCK          connects to SOCK, receives one descriptor, passes it to ssh, waits for ssh to have it
     `- emu-vm run --ssh-socket SOCK connects to the guest's vsock port 22 and sends the descriptor (SCM_RIGHTS)
         `- guest: emu-sshd-vsock.socket, `sshd -i` per connection
```

- **The socket** is one VM's: mode 0600 in a 0700 directory, `$EMU_TMP/vm-sock-PID.*/ssh.sock`, or
  `$EMU_TMP/proxyvm/ssh.sock` for the proxy VM. It also refuses a client of another uid. So a connection's VM is known
  without a lease, a neighbour check or an address. The host key pin and the per-boot identity stay as they were
  (D-393, D-405).
- **No byte passes through emu-vm.** Both ends hold their copy of the descriptor until ssh has it: macOS can tear down
  a socket whose only references are in flight (D-565).
- **A refused connection** is tried 5 times, 0.2 s apart, by `emu-vm run`. `ssh-connect` gives up after 10 s.
- **The guest's sshd** listens on vsock alone. `emu-sshd-vsock.socket` requires `emu-guest-filter.service`, so a guest
  without its filter is unreachable. Each connection's sshd reads the host key and its configuration afresh, so
  neither a new host key nor the proxy VM's drop-in needs a reload.
- **The self-check** fails when an interface of the guest has a device behind it or carries a default route, whether or
  not it is up (`linuxUplinks`). `proxySetupScript` refuses the proxy VM for the same.
- **The guest's filter** (D-392) stays as a second layer and lets nothing over a network device.
- **`watchEgress`** watches the tunnel alone.

**Bundles from before.** An image built before this answers ssh only on a NIC. The file `SSHOverVsock` in a bundle says
that its image does not. A golden, build bundle or running proxy VM without it is refused before anything boots, naming
`emu vm golden linux` or `emu vm proxy stop`; the new golden makes the proxy VM's bundle again. A session's clone
without it that was never exported is kept and refused: only the emu that made it can export its work.

## 6. Build order

Each step depends on the ones before it: the package split follows the interface (owner decision 4), and the VM
driver needs the tool, the pf helper and a golden. Each *As implemented* note says where the result differs from
sections 2 to 5.

1. **Driver interface.** `Run`, `Import`, `Sync`, `ls`, `rm`, `gc`,
   `clean`, `reap` and `policy show` dispatch through `Driver` and `Registry`, and `Import` takes the per-repo lock.
   *Acceptance:* `rg 'RouteApple'` matches only `Registry.For` and the drivers.

   *As implemented*, the interface differs from 2.2:
   - `Inventory` also returns the backend's storage that belongs to no workspace (the container's stray volumes for
     `ls`).
   - `Import` and `Sync` do not pick the backend through `Inventory`. They run on each of `Registry.OwnFirst` (the
     repo's backend, then the others), and a backend's `Export` or `Sync` returns `driver.ErrNoClone` when it has no
     clone (D-680).
   - `workspace.Info` carries a `workspace.Kind`, and `Registry.Of(kind)` dispatches `rm`, `gc`, `clean` and the
     status probes.
   - `import` holds the per-repo lock, so a running container session refuses it with the `LiveError` text.
2. **Package split along the interface** (section 3).
   *Acceptance:* `go build ./... && go vet ./... && go test ./...` pass.

   *As implemented*, the layout is 3.1's, except where it would make an import cycle or where Go forces a change:
   - Methods live with their type, so a method whose code left its receiver's package is a function taking the
     receiver first: the `Config` methods (`emu.Run(c, o)`, `workspace.LockWorkspace(c, slug)`, ...),
     `NetProfile.ProxyURL` and `exportJob.dockerArgs`. Identifiers used across packages are exported; the ones 2.2
     names are renamed to its names (`repo.Path`, `repo.Slug`, `workspace.Info`), as are `workspace.Lock` and
     `docker.Driver`. `Route` and `NetProfile` keep their names.
   - `RunOptions` is in `driver`, not `emu`: `driver.Session` holds it. `toolArgs` (`driver.ToolArgs`, not
     `tool.Args`), `sessionStartFailed` and `syncedMessage` are in `driver` too, because every backend uses them.
     `policy` imports `driver` for `RunOptions` and `Defaults`.
   - `Kind` is `workspace.Kind`: `workspace.Info` carries it and `driver` imports `workspace`. `probeRun` is
     `workspace.ProbeRun`, as `Status` returns it.
   - `RenderProxyConfig` and `loadProxyInputs` are in `policy`: they read `policy.toml`'s allowlist extras, and
     `policy` imports `proxy` for `Host` and `NetProfile`. For the same reason `policy.EnsureProxy` renders the files
     and calls `proxy.Up`, which publishes the host ports from `EMU_PORT_BASE` or `proxy.DefaultPortBase` and starts
     the proxy.
   - Shared helpers live below their users: `isHelp`, `stdio` and `execScript` in `sys`; `toolNames` in `tool`;
     `git`, `gitNoHooks`, `objectID`, `parseSlug`, `ParseSync` and `SyncOptions` in `repo` (`emu review` parses like
     `emu sync`); `proxyContainer` in `proxy`. `emu review`'s command type and usage are in `cli` with the other
     commands. `Registry` construction is `emu.Drivers`, since `driver` cannot import its backends.
   - Tests live with the code they test. A test helper used by tests in several packages is copied into each.
     The integration tests are in `driver/docker` (container, including the import round trips), `driver/vm` and
     `proxy`; `just integration` runs those three packages on macOS, and `driver/docker` and `proxy` on a Linux host.
3. **`emu-vm` in its permanent place** (decision 3), with `--deadline`, `--min-free`, parent-death stop, the bundle
   lock, the inherited slot descriptor and fixed MACs. `just build` builds and signs it.
   *Acceptance:* killing the parent stops the VM; a 60 s deadline stops it; the bundle lock is held exactly while
   the VM process lives; `codesign -d --entitlements` shows the entitlement.

   *As implemented*, the tool is the Swift package `vm/`. `just build` builds it and
   signs `bin/emu-vm` ad hoc with `vm/emu-vm.entitlements`, `just install` links it beside `emu`, `just vm-check`
   prints its entitlements, and `just vm-test` runs its XCTest suite (not part of `just check`). `emu-vm help`
   documents the commands. Where it differs from 4.1 or fills a gap:
   - `EmuVMCore` holds everything that needs no Virtualization.framework: argument parsing, the stop logic
     (`Controller`, driving a `Machine` protocol that a fake stands in for in the tests), the 1-second
     `Supervisor`, `run`'s process setup and host watch (`prepareRun`, `watchHost`), the locks, `statfs`, the
     start line, the bundle's files and platform (`clone`, and `linux-create` with the framework calls passed in),
     the busy-storage retry and the console log. The tests boot no VM. The test-only executable
     `emu-vm-fake` runs that setup and watch around a fake guest, so the tests start it in each launch shape below
     and kill its parent; `just build` neither copies nor signs it.
   - Exit statuses: 0 the guest shut down (or its state was saved), 1 error, 2 usage, 3 deadline, 4 disk floor, 5
     stop forced after the grace period or by a second signal, 6 the parent process exited (the guest was stopped,
     on request or forced, or never started).
   - The grace period is `--grace SECONDS`, default 30. Parent death, SIGINT and SIGTERM ask the guest to shut down
     (`requestStop`) and force the stop after the grace; a second signal forces it at once, also when both arrive
     before the handler runs. When the guest cannot take a request yet (still starting or restoring), the stop is
     forced at once. If the framework never completes a pause or a stop, the process exits one grace period later,
     which ends the VM with it [INFERENCE: the VM does not outlive its client process; not tested].
   - emu's macOS guests ignore the stop request [INFERENCE: because nobody is logged in to their desktop]. A SIGTERM
     to a clone of the golden ended forced after 30 s and after 90 s, while `sudo shutdown -h now` in the guest
     stops it in about 10 s. So a requested stop ends forced, status 5 (6 after parent death), and the request is a
     best effort.
   - emu-vm has no SSH client and no stop hook. A caller that needs a clean shutdown runs it in the guest:
     - `golden provision` runs `sudo shutdown -h now` as admin and waits for status 0.
     - At a session's end (4.3 step 9) the driver sends SIGTERM twice and expects status 5. The export is done, the
       clone is deleted next, and `agent` cannot shut the guest down.
     - After parent death the stop is forced after the grace. The clone kept for recovery (4.7) holds what the
       guest had written to its disk [INFERENCE: writes still in the guest's cache are lost].
   - A golden logs `agent` in to the desktop at boot (#174). How such a guest answers the stop request is not
     measured. No caller depends on it: a session's end and the doctor force the stop, and provisioning shuts its
     guest down with `sudo shutdown` before any boot with the login.
   - The parent watch is the process source plus a check of `getppid()` in the 1-second poll. The check catches a
     parent that exited before the source was armed. A parent already gone when `run` starts refuses the start with
     status 6.
   - Unless `run` leads its process group, it moves to a session of its own (`setsid`). Signals sent to the
     parent's group (a terminal's ^C or hangup, a launcher killing its job's group) then reach the parent only, and
     the parent's exit stops the guest. The driver may still start it with `Setpgid`.
   - `run` ignores SIGHUP and SIGPIPE and writes its log with write(2). `FileHandle.write` raises an Objective-C
     exception on EPIPE. Once a parent holding its stderr pipe (emu run's `exec.Cmd`) has died, that exception
     aborts the process at its first log line and leaves the VM unstopped (shown with `emu-vm-fake`:
     `-[NSConcreteFileHandle writeData:]`, SIGABRT).
   - Testing caveat: the agent tool shell runs `sh -c` in-process (its `$$` is not a real pid, and background jobs
     are children of the agent process, which does not die), and it SIGKILLs the process group of a job once the
     job's first process has died. A parent-death test run from it either kills no real parent or kills emu-vm
     with the group. Real parent-death tests use an external wrapper such as `/bin/bash -c` or a Go `exec.Cmd`.
   - `run` refuses to start once `--deadline` has passed (status 3) or the volume is below `--min-free` (status 4).
     A failed `statfs` warns once per run of failures and never trips, as emu's own disk watch does.
   - `run` takes `--slot-fd FD`. Before it opens any file of its own, it checks that FD is a regular file and locks
     it again, which fails when the slot is held through any open file description other than the one emu passed.
     `install` takes neither the bundle lock nor a slot descriptor: `emu vm golden create` holds the slot until
     `emu-vm install` exits.
   - `run` has no built-in `--cpus` or `--mem-gb` (DECISIONS D-043); `install` uses the image's minimum unless asked
     for more. The start line is printed once the VM runs or has resumed:
     `{"bundle":...,"mac":...,"pid":...,"platform":...,"proto":...,"stages":{"config_ns":...,"call_ns":...,"callback_ns":...}}`
     (stage durations on the monotonic clock for `EMU_TRACE`, #299; `clone` prints its own as one stderr line).
     `platform` is the bundle's, `macos` or `linux`; `proto` is `emu-vm-start-line/4` (DECISIONS D-383); a Linux
     bundle's line has no `mac` (D-565).
   - `clone --mac` takes a locally administered unicast MAC. There is no lease lookup in the tool: the driver reads
     `/var/db/dhcpd_leases` (5.4).
   - **Linux guests (#107, for the #62 engine and session VMs, DECISIONS D-370).** A bundle's `Platform` file names
     its guest, `macos` or `linux`; a bundle without one is macOS, so goldens made before it still work (D-380).
     Every command branches on it:
     - `linux-create BUNDLE RAW [--disk-gb N] [--seed ISO]` clones a raw arm64 EFI image in as
       `Disk.img`, grows it sparsely (default 8 GB, never below the image), and writes a new `EFIVariableStore`, a
       generic machine identifier and `Platform`. A failure removes the partial bundle.
     - The NoCloud seed (`Seed.iso`) is attached read-only while the bundle holds it. `run` deletes it only when the
       guest powers off by itself (the image build's first boot does once cloud-init is done). A requested, forced or
       deadline stop, or an error, keeps it for the next boot; `clone` never copies it (D-384).
     - `clone` writes a generic machine identifier for a Linux golden and a Mac one for a macOS golden, and refuses
       `--mac` for a Linux one.
     - `run` configures the generic platform: EFI boot with the bundle's variable store, the raw disk (and the seed,
       read-only) on virtio-blk with the framework's `.cached` caching mode and `.full` synchronization (D-500; a
       macOS disk keeps the default),
       entropy, and the virtio console and socket devices when asked. There are no network device, memory balloon,
       shares, display or input devices: `--share` and `--gui` are refused for a Linux bundle, and `--console`,
       `--console-max` and `--ssh-socket` for a macOS one (status 2).
     - `--ssh-socket PATH` is ssh's only way in (5.9); `ssh-connect PATH` is the ProxyCommand that uses it.
     - `--console FILE` writes the guest's console output (hvc0; no input is attached) to FILE, created `0600`, and
       rotates it to `FILE.1` at `--console-max` bytes (default 8 MiB), so it holds at most twice that (D-382).
     - SIGTERM, SIGINT and the parent's exit ask the guest to shut down, as for macOS; a Debian guest powers off
       cleanly and `run` exits 0 (6 after the parent's exit). The deadline and the floor pause and stop it (3, 4).
     - A start or restore that meets the bundle's platform storage still held by the framework (the macOS auxiliary
       storage, or the Linux EFI variable store "already in use" right after a save) is retried once a second, up to
       30 times.
4. **pf helper and `emu vm install`.**
   *Acceptance:* `sudo -n -l` lists only the `vm-pf` commands; `t62-verify-pf.sh` passes for llm and dev through the
   tunnel and for the baseline after `down`; IPv6 to the host is blocked; a reboot leaves no anchor.

   *As implemented*, the helper is `vm/host/vm-pf` and its installer `vm/host/install.sh`; root `assets.go` embeds
   `vm/host` alone (not the Swift package), so the binary ships both. `emu vm install|uninstall|doctor` live in
   `internal/driver/vm`. Where it differs from 5.2, 5.3 and 4.3:
   - **Installed paths.** `/usr/local/libexec/emu-vm/vm-pf` and `/etc/sudoers.d/emu-vm`, not
     `/usr/local/libexec/emu/vm-pf` and `/etc/sudoers.d/emu`. `internal/driver/vm`'s
     `TestSudoGrantsOnlyTheVMPFCommands` expects exactly the four `vm-pf` lines under `/usr/local/libexec/emu-vm`.
   - **Rules** (anchor `com.apple/100.EmuVM`). The IPv4 block is `block drop in quick on IF inet all`, not `from
     192.168.64.0/24`, so a guest using an address outside the subnet is dropped too. The DHCP pass goes only to
     `192.168.64.1`, `192.168.64.255` and `255.255.255.255` port 67, not to any address: through NAT, `to any port
     67` lets a guest with root send UDP to any host on the internet.
   - **When `up` runs.** It needs the bridge carrying `192.168.64.1/24`, which vmnet creates when the first NAT VM
     starts, and refuses without it (5.2). In 4.3, `vm-pf up` therefore comes after `emu-vm run` has started and
     before the lease wait and the first SSH, not before the clone. `up` kills the pf states opened from guest
     addresses (`.2`-`.255`), so nothing a guest opened before `up` survives; the host's SSH states are kept.
   - **`check`** exits 0 when the anchor holds exactly `up`'s rules for the bridge they name, the token file holds a
     reference and pf is enabled; 3 when nothing of vm-pf's is loaded; 4 otherwise. `emu vm doctor` accepts 0 and 3.
     `up` runs the same assessment after loading and fails unless it says loaded; it rolls nothing back, because
     flushing would open a running guest's egress. The loaded rules are compared as text with `pfctl -nv` output for
     the same rules.
   - **Locking.** Each `vm-pf` run holds a lock on its own file, so runs never interleave. Deciding that the last VM
     has stopped stays with emu's own lock (4.3).
   - **Drift and the grant.** `helperDrift`, `fileDigest` and the digest type are in `internal/driver`
     (`HelperDrift`, `FileDigest`, `DigestOf`), which `vm doctor` uses. `vm doctor` reads the grant from
     `sudo -n -l` (the passwordless commands under `/usr/local/libexec/emu-vm` must be exactly the four, none with
     `SETENV`, and no command-specific Defaults may name them), because `sudo -l CMD` also reports commands that
     only a password rule such as admin's `ALL` allows. It then runs `sudo -n vm-pf check`. It checks that the helper
     and every directory above it are root-owned and writable by root alone, and that `emu-vm` beside `emu` carries
     the virtualization entitlement.
   - **The verify script.** `t62-verify-pf.sh` targets the rdr path. For the tunnel, the guest's proxy is
     `127.0.0.1:3128` through `ssh -R 127.0.0.1:3128:127.0.0.1:<3128 for llm, 3130 for dev>`, and `192.168.64.1:3128`
     must be blocked; `on` mode needs the VM running before `vm-pf up`.
   - Unverified until the owner runs them: anything as root, whether `pfctl -nv` prints rules exactly as `pfctl -sr`
     does, whether `pfctl -k` takes a network, and the acceptance above.
5. **Golden provisioning** (`emu vm golden create/provision`).
   *Acceptance:* a fresh golden passes `emu vm doctor`'s golden checks; the agent cannot list `/Users/admin`;
   `scutil --dns` shows no inherited search domain; an Xcode app repo's unit tests run as `agent` with the perf
   suites skipped, as the repo's own `just test` skips them.

   *As implemented*, in `internal/driver/vm` (`golden*.go`) with guest scripts in `vm/host/guest/` (Bash 3.2), shipped
   in the assets with `vm/host`. Where it differs from 4.2, 4.8 and 5.8 or fills a gap:
   - **`vm_dir`** is a global-only `policy.toml` key, an absolute path; `emu policy show` prints it. The golden
     commands make its default (D-705), and refuse a directory that the policy names and that is missing. The commands
     and `doctor` refuse one that is not APFS. The VMs they boot take the global `mem` and `cpus` (rounded up to whole
     GiB and CPUs), and refuse when those are unset. Each takes a slot (4.5,
     `$EMU_HOST_STATE/vm/slots/{0,1}`), passed to `emu-vm run` as `--slot-fd`; a clone boots with its slot's MAC.
   - **Layout.** `emu vm golden create [IPSW]` installs into `vm_dir/base.partial.bundle` and renames it
     `base.bundle` once the owner's step is done, or sets up a clone, `setup-PID.bundle`, that becomes `base.bundle`; a
     run that stopped after the install resumes without IPSW. IPSW is a file or an https URL, downloaded with `curl
     --continue-at -` into `vm_dir/ipsw/`. Goldens are `golden-<UTC yyyymmdd-hhmmss>-<digest>.bundle`. The digest covers
     the guest scripts, the agent's public key, the build numbers of the host's selected Xcode and of each simulator
     runtime provisioning copies in, and every field of the tool set (`vm_tools`, the built-in bash and the agent CLIs).
     Provisioning with unchanged inputs does nothing.
   - **Runtimes (#98, #176).** The global-only key `vm_runtimes = ["27.2", "27.1", "18.6", "watchOS 27.2"]` names the
     simulator runtimes the golden carries. Unset, it is the host's newest ready iOS version.
     - An entry is a version (iOS) or `"PLATFORM VERSION"` (iOS, watchOS, tvOS, visionOS). The iOS runtime is always
       carried.
     - Each version takes the host's newest ready build of it (`"27.2"` also matches 27.2.x; of two 27.2 builds,
       the later). A version the host lacks is an error listing what it has.
     - The version's general runtime (`SimRuntime.iOS-27-2`) wins over a device-specific one such as
       `SimRuntime.iOS-27-2-iPhone19-4` (build 24B91016s on the owner's Mac, iPhone Duo only, on which the agent's
       iPhone cannot be created).
     - A runtime that simctl lists by its MobileAsset `AssetData` directory is copied as the one disk image under its
       `Restore/`. Each runtime is copied as its own step, skipped when the guest has that build.
     - The agent's own `agent-iphone` is made on the newest of them and stays emu's selfcheck device. The repo
       creates its own devices as `agent` (`simctl create` needs no sudo). `emu vm doctor` prints each iOS runtime in
       the golden with the device types it supports.
     - A watchOS runtime is copied the same way. The host's `xcrun simctl runtime list` shows it by its
       `com_apple_MobileAsset_watchOSSimulatorRuntime` AssetData directory, or a file under
       `/Library/Developer/CoreSimulator/Images`. It adds the step `agent.sh watch`, which makes `agent-watch` on the
       newest watchOS runtime as the newest Apple Watch Series type it accepts and pairs it with `agent-iphone`. A
       pairing the runtimes refuse is reported, not fatal. It also adds the manifest line
       `runtime PLATFORM VERSION BUILD IDENTIFIER`.
     - Size and provision time per extra runtime are not measured (about 10 GB and a minute each, from the spike's
       one runtime [INFERENCE]).
   - **Tool set (#99).** The global-only `[[vm_tools]]` tables pin the guest's tools.
     - `kind = "archive"` (the default) is a release file: `url` (https), `sha256` and `bin` (paths in the archive,
       or one command name for a bare executable). The host downloads it into `vm_dir/tools/<sha256>` with curl,
       checks the digest (a mismatch is deleted and refused) and streams it in; `provision.sh tool-archive` checks
       the digest again and unpacks it into `/usr/local/emu-tools/<name>-<version>`.
     - `kind = "npm"` and `kind = "pip"` are a package at an exact version, with `bin` naming its commands. They
       install through one ssh tunnel, the provisioning guest's only way out, which forwards the guest's
       `127.0.0.1:3128` to the dev profile's VM listener of a shell session and its `127.0.0.1:3131` to emu's
       registry proxy, as a dev session's tunnel does (#424). npm and pip reach npm and PyPI only through the
       registry proxy (D-117): `golden provision` starts it with the proxy, and `provision.sh tool-npm`, `tool-pip`
       and `agent-clis` get the package managers' settings (`driver.PackageEnv` at `127.0.0.1:3131`) as `--env`
       arguments. Those go into `_emu-build`'s environment for that command only; none of them is written into the
       golden. The web proxy carries the rest (an allowed install script's download). GitHub is on neither
       (D-711, D-713).
     - The tunnel is a step of its own, after the `guest-pf` step: the guest's filter keeps state only for a
       connection it saw open, so a tunnel opened earlier is dropped. `golden provision` (and `emu vm doctor`'s
       throwaway clone) loads the vm-pf anchor once emu-vm has started and vmnet's bridge is up, before the first
       ssh, and ends it like a session (`down`, or `check` while another emu VM holds a slot) once the VM has stopped
       (#201).
     - `kind = "go"` is a command built from source: `provision.sh tool-go` runs `go install PACKAGE@VERSION` as
       `_emu-build` with the tool set's `go`, `GOTOOLCHAIN=local`, through the same registry proxy (D-572). A `pip`
       venv is made with the tool set's `python3` when an archive provides one (D-572).
     - No package code runs as root (#201). npm and pip resolve, download and run any allowed install script as
       `_emu-build` (uid and gid 602, created by `provision.sh`, hidden, no password, no shell, not in
       `com.apple.access_ssh`), in a staging directory, with a cleared environment; a process it leaves running is
       killed. npm installs with `--ignore-scripts` into a staging prefix that root copies into place (`ditto`
       without extended attributes or ACLs, then root-owned; a link that resolves outside the tool is refused). pip
       builds a wheelhouse with `pip wheel --only-binary :all:`, and root installs only those wheels, offline, into a
       venv of `/usr/bin/python3` (a wheel runs no code when installed; the venv's python, which runs `.pth` files,
       is started only as `_emu-build`). `install_scripts = true` on an npm or pip entry runs that package's own
       script and no dependency's: `npm rebuild NAME`, or NAME alone built from its source distribution into a
       wheel, both still as `_emu-build`.
     - Only the top package is pinned; the rest of the tree is resolved on the day. Each tree, sorted (npm:
       `npm ls --all --parseable --long` with the staging path removed; pip: `pip freeze --all`), is kept in
       `emu-resolved.txt` beside the tool and in the golden's sidecar `vm_dir/golden-....bundle.trees`.
       `golden provision` prints how it differs from the newest earlier golden's before it publishes the new one.
     - Every tool is root-owned with no group or other write, as are `/usr/local/emu-tools` and `/usr/local/bin`,
       where each command gets a root-owned wrapper that execs it by its real path (a symlink hid XcodeGen's
       `SettingPresets` from it). `check` (default `["--version"]`, `[]` for none) is the version probe
       `agent.sh check` runs as the agent; its output must contain the version. Unpinned entries (no version, a
       range, no digest, http) are refused when the policy is read; `emu policy show` lists the set. The set is
       host-global, one golden, per the recommendation in #99; the per-repo-variant alternative is an open owner
       decision shared with #75/#95.
   - **GNU bash (default).** Every golden builds GNU bash 5.3 with the official patches (5.3.20 at this pin) from the
     GNU source: `golden_bash.go` pins the tarball and each patch by sha256, the host downloads them into
     `vm_dir/tools`, and `provision.sh tool-bash` checks them again and builds with the golden's Xcode (no network)
     into `/usr/local/emu-tools/bash-5.3.20`, behind a root-owned wrapper `/usr/local/bin/bash` like every tool.
     `/bin/bash` (3.2) is untouched. A `vm_tools` entry whose `bin` provides `bash` replaces the built-in one
     (DECISIONS D-074: the golden ships GNU bash 5.3).
   - **Node (default, D-690).** Every golden carries Node 26.15.0, the version of the image's pinned Node: the
     darwin-arm64 release from nodejs.org, pinned by sha256 and installed as an archive is (`goldenNode`). A
     `vm_tools` archive whose `bin` provides `node`, `npm` or `npx` replaces it, and must provide `npm`.
   - **Agent CLIs.** The golden installs `claude`, `codex` and `gemini` from `image/clis/package.json` and
     `package-lock.json`, the lock the container image uses (`agentCLIs` in `golden_tools.go` names them;
     `TestAgentCLIPinsMatchTheImage` fails when they drift). `provision.sh agent-clis` gets both files on stdin and, as
     `_emu-build`, runs `npm ci --omit=dev --ignore-scripts` (every package at the lock's version and integrity hash;
     npm fetches the lock's `registry.npmjs.org` URLs from the registry proxy, `replace-registry-host`'s default)
     and then `npm rebuild @anthropic-ai/claude-code` alone, as the image does; root copies the tree into
     `/usr/local/emu-tools/npm/agent-clis-<lock sha256, 12 digits>`. Both files are inputs of the golden's digest.
     It runs after `vm_tools`, with the tool set's `npm`. A tool
     that would claim one of their commands, or a `vm_tools` npm entry naming one of them, is refused.
   - **Manifest.** `/etc/emu/manifest` (root-owned, tab-separated) records the Xcode build, each runtime and each
     tool with its kind (`archive`, `npm`, `pip`, or `source` for the built-in bash), version, commands, check and
     digest. `agent.sh check` reads it.
   - **Goldens are not made read-only.** `emu-vm clone` copies with `copyItem`, which keeps file modes, then writes a
     new identity into the copy, so a read-only golden would yield unwritable clones.
   - **The manual step and the host key pin.** The first boot gets a window and a read-write virtiofs share (tag
     `emu`) holding `admin-setup.sh` and the admin public key. In the guest's Terminal the owner mounts it and runs
     the script with sudo. The script:
     - installs the key;
     - gives the admin `NOPASSWD: ALL` in `/etc/sudoers.d/emu-admin` after `visudo -c`;
     - asks once for the admin's Setup Assistant password and replaces it with 128 random bits nobody keeps
       (`dscl . -passwd` given the old one, which root needs for the SecureToken holder; #348);
     - writes the guest's ed25519 host key and the admin's short name back into the share.

     emu pins that key in `~/.config/emu/vm/known_hosts` under `HostKeyAlias=emu-vm-golden`. A key is never learned
     over the network, and the pin does not depend on a clone's lease address. `admin_ed25519`, `agent_ed25519` and
     `admin-user` sit beside it. `golden create` also records the guest's `sw_vers` version and build in
     `guest-macos`.

     On a macOS 27 host and guest, with an `emu-vm` built with the macOS 27 SDK, `golden create` does this with no
     window and no typing (D-566, `golden_setup.go`). `emu-vm can-provision BUNDLE` answers whether it can, from its
     build, the host and the bundle's `InstalledOS` file, which `emu-vm install` writes. `emu-vm run --provision admin`
     takes the password on its standard input, and macOS makes the account. emu reads the host key from an APFS clone of
     the running VM's disk and pins it in a temporary file. It then runs `admin-setup.sh --password-stdin` over ssh,
     with the password from an `SSH_ASKPASS` program that reads a named pipe. The files in `~/.config/emu/vm` are
     written last. A "no" is printed and leads to the manual step; a failure is an error that names `--manual`.

     With `--ui-automation on`, `emu-vm run` also gets `--auto-login`, so macOS logs the admin in to the desktop. The
     script runs `automationmodetool` in that session with `launchctl asuser`, before it replaces the password. macOS
     takes the login as the approval and opens no dialog (D-579). The script then turns the automatic login off,
     deletes `/etc/kcpassword`, and fails if either is still there.

     A new base replaces the pin and the admin's name, so each golden and trial golden keeps its own base's beside it
     (`.known_hosts`, `.admin-user`), and every clone of it is booted and logged in to with those (D-810). `golden
     provision` writes the two files. `golden create` writes any that are missing from `~/.config/emu/vm` before it
     replaces what is there. The pinned key line and the guest's macOS
     version and build are inputs of the golden's digest, so `golden provision` after a new base builds a new
     golden. For a base made before `guest-macos` existed, it asks the guest once, while it is booted. The manifest's
     `macos` line records the same two values.
   - **SSH.** One function builds every ssh argument list, with 5.8's options plus `IdentityAgent=none`,
     `GlobalKnownHostsFile=/dev/null`, `CheckHostIP=no`, `UpdateHostKeys=no`, `ConnectTimeout=5`,
     `ControlPath=none` (except the workspace push's calls, 5.8), no password or keyboard-interactive authentication,
     and `-T`. Nothing uses scp: files go as ssh stdin streams.
   - **Provisioning order**, one ssh call per step, each idempotent:
     1. install `provision.sh` root-owned at `/usr/local/libexec/emu-guest/`;
     2. `chmod 700` on the admin's home;
     3. for every enabled network service: search domain `invalid`, DNS servers `Empty`, and web and secure web
        proxy `127.0.0.1:3128`;
     4. `/etc/emu/adhoc.xcconfig`;
     5. the emu block of `/etc/zshenv` (proxy variables, `NO_PROXY` for loopback, `XCODE_XCCONFIG_FILE`);
     6. group and user `agent` (uid and gid 601, primary group `agent`, not `staff` as 4.2 had it; `/bin/zsh`, no
        password, hidden), its key, and `com.apple.access_ssh` with the admin added first;
     7. the agent's desktop login at boot, for `testmanagerd` (#174): a random password nobody keeps,
        `/etc/kcpassword` and loginwindow's `autoLoginUser`, with the agent's first-login Setup Assistant screens
        marked as seen (see [apple.md](../apple.md#macos-tests));
     8. the host's Xcode as a tar stream, unless the guest has the same build; `xcode-select`, license,
        `-runFirstLaunch`;
     9. the host's iOS runtime image over ssh stdin and `simctl runtime add` as the admin, unless the guest has that
        build;
     10. `agent.sh simulator` over the agent's own ssh, then the UDID recorded root-owned in
         `/etc/emu/agent-simulator`;
     11. `agent.sh check` as the agent.

     Then `sudo shutdown -h now` and `emu-vm` exiting 0, the rename to the golden name, and deletion of older
     goldens whose lock is free. A failed run deletes its clone.
   - **Build caches (#465, D-691).** After `agent-login`, `provision.sh agent-caches` points Xcode's DerivedData at
     `~/DerivedData` and links SwiftPM's shared cache to `~/.cache/swiftpm`, both outside `~/Library`.
   - **The guest firewall** (5.7, #349) is the step after `agent-caches`. `provision.sh guest-pf` writes
     `/etc/emu/guest-pf.conf` and the LaunchDaemon `dev.emu.guest-pf`, which loads the rules into the guest's pf
     anchor `com.apple/100.EmuGuest` at every boot (`guest-pf-load`), and loads them once for the provisioning boot.
     They accept inbound IPv4 from `192.168.64.1` only (plus loopback) and drop the rest. `guest-pf-load` writes the
     root-owned record `/var/run/emu-guest-pf` only when the anchor holds the rules and pf is enabled. `agent.sh
     check` runs as the agent and cannot read pf, so it reads that record, and `emu vm doctor` reports the filter
     loaded or not; a session's self-check (4.3 step 5) reads it too and refuses the session without it (#410). A
     golden without this step fails that check and every session.

     The daemon finishes after sshd answers (seen on a real guest), and the filter drops the packets of a
     connection that was open before it loaded. So every boot of a golden clone (session, `emu vm doctor`'s clone,
     a leftover clone's recovery) waits for the record right after ssh first answers. `waitBooted` does this and
     `waitSSH` does not: provisioning's base-clone boot and `golden create`'s first boot have no daemon. The probe
     that proves ssh also prints the filter's state (`loaded`; `pending` for a golden with the rules file and the
     plist; `absent` for one without), so a loaded guest costs no extra ssh, and each further poll is its own
     connection with a 20 s cap. `absent` refuses a session at once with the provisioning advice (doctor goes on to
     `agent.sh check`, which reports it; a recovery boot goes on, as it only exports). `pending` for 2 minutes
     (twice the 60 s the agent's desktop login is given) is a separate refusal that names the wait.
     `TestVMGuestToGuestBlocked` asserts that the other guest is then refused; it has not run on a real host. The
     provisioning guest runs under the host's vm-pf anchor like a session (#201), so the proxy tunnel is its only
     way out.
   - **`emu vm doctor`** checks the newest golden: present, its and the base's bundle locks free (neither running),
     and the host-side files present. It then clones the golden, boots the clone under the vm-pf anchor and runs
     `agent.sh check` as the agent, which checks:
     - `/Users/<admin>` is not listable;
     - no `scutil --dns` search domain but `invalid`;
     - the primary group is not `staff`, and the agent is not an admin;
     - the proxy and xcconfig variables are set;
     - the recorded simulator is present, and `simctl` lists every manifest runtime;
     - `/usr/local/bin` is not agent-writable;
     - each manifest tool's commands resolve to root-owned wrappers in `/usr/local/bin` that the agent cannot write,
       and whose version probe prints the pin;
     - loginwindow is set to log the agent in.

     Then `agent.sh desktop 60` waits up to 60 s for `testmanagerd` in the agent's desktop session. Provisioning
     cannot check that, because its own boot predates the setting. Doctor then prints the golden's simulator runtimes
     and their device types, forces the throwaway clone's stop and deletes it.
   - **Ad-hoc signing (#100).** No wrapper is needed. `xcodebuild(1)` documents that the settings in
     `XCODE_XCCONFIG_FILE` "override all other settings, including settings passed individually on the command line".
     So the golden's `/etc/emu/adhoc.xcconfig` (`CODE_SIGN_STYLE = Manual`, `CODE_SIGN_IDENTITY = -`, empty
     `DEVELOPMENT_TEAM` and `PROVISIONING_PROFILE_SPECIFIER`) outranks a target's own Automatic style and team, and
     the repo needs no change (#100 option 1). The variable reaches every session: ssh runs the tool's command line
     through the agent's zsh, which reads `/etc/zshenv`.

     Limits: a repo cannot get real signing in a session (there is no account anyway), and a script that clears the
     variable loses the default. Not run yet. The owner's proof:
     `EMU_VM_PROOF_REPO=<checkout> EMU_VM_PROOF_PROJECT=<Xcode project name> EMU_VM_PROOF_RUNNER=<test script>
     EMU_VM_PROOF_SUITE=<TestTarget/a keychain-using suite> go test -tags vm -count=1 -timeout 4h -v
     ./internal/driver/vm/ -run '^TestVMProofAdhocSigning$'`. `EMU_VM_PROOF_FULL=<TestTarget>` adds that whole
     target's run for the record; `EMU_VM_PROOF_KEEP=1` keeps the workspace and its `~/proof-adhoc-*.log`.

     The proof clones the checkout and runs `vm/host/proof/adhoc-signing.sh PROJECT RUNNER SUITE [TARGET]` as the
     shell tool on `--net dev`. It passes only on `PROOF PASS`, which needs:
     - the xcconfig in force, an unmodified clone and no signing identity;
     - `just generate` (when `PROJECT.xcodeproj` is not generated) and `just build-ios-tests` with no team/profile
       request in the log;
     - `RUNNER -t SUITE` passing with no `encryptionFailed`, `errSecMissingEntitlement` or `-34018`;
     - a simulator `.app` carrying `com.apple.security.application-groups` and a keychain access group:
       `keychain-access-groups`, or `application-identifier`. Xcode writes the latter (`FAKETEAMID.<bundle id>`)
       without a team, and the keychain takes it as the default group. An app that declares no
       `keychain-access-groups` gets them only from a team's profile.

     The golden needs `vm_tools` with `just` and `xcodegen` and the repo's runtimes. The repo needs its vendored
     simulator-setup script (#101) wherever its recipes look simulators up. Afterwards
     `emu denied | grep -i -E 'developerservices|appstoreconnect|idmsa'` must be empty (no portal access).
   - The guest scripts pass `bash -n` and `shellcheck -S error`; the Go side is tested with a fake runner. The
     `vm`-tagged tests of step 6 exercise them on real VMs.
6. **The VM driver** (`internal/driver/vm`).
   *Acceptance* (an opt-in `vm` build tag):
   - session start and self-check;
   - import round trip, detached HEAD, `--fresh`, `sync` queued and applied;
   - deadline after SIGKILL of `emu run`;
   - disk floor;
   - a third session refused with holders named, and `--wait` queues;
   - a leftover clone recovered by `import`;
   - guest-to-guest (5.7) blocked (`TestVMGuestToGuestBlocked`).

   *As implemented*, `vm.New(c)` returns a `*vm.Driver` that satisfies `driver.Driver`, and `emu.Drivers` puts it in
   `Registry.MacOS`. Every effect outside the store goes through small interfaces (`effects` in `driver_effects.go`:
   runner, process starter, clock, leases reader, free space, clone deletion, terminal check, signals), which the
   golden commands of step 5 use too.

   A session runs in this order: leftover clones exported (below); slot; clone with the slot's MAC; `emu-vm run` in
   its own process group with the slot as fd 3, `--deadline` at the timeout plus a 10-minute export grace, and
   `--min-free`; at its start line, `vm-pf up`; lease and ssh as `agent`, then the guest's pf filter; the tunnel; the
   self-check (admin); workspace in; the tool. Then: close the tunnel, `kill -KILL -1` as `agent`, export into the
   store, SIGTERM twice (status 5 expected), `vm-pf down` (or `check` while the other slot is held), delete the clone,
   release the slot. Where it differs from 4.3-4.7 and 5:
   - **The tunnel opens before the self-check**, not after the workspace push (4.3 steps 5 and 7): the self-check
     needs the proxy. Its proxy probe retries for 5 s while the tunnel comes up, and reads curl's
     `%{http_connect}`: 200 for `api.anthropic.com`, 403 for `github.com` on llm.
   - **`--wait`** is `emu run --wait` (`RunOptions.Wait` reaches the session plan). It polls both slots every second
     rather than blocking on them in order, so it takes whichever frees first, and says it is waiting once.
   - **The guest layout.** The `wsscript` scripts run unchanged except that their container paths are rewritten:
     `/work` → `/Users/agent/work`, `/in` → `~/.emu/in`, `/out` → `~/.emu/out`. `home.tar` is the agent's home minus
     `Library`, `work` and `.emu` (the provider-key file is read and deleted when the tool starts). `repo.tar` is
     taken after the clean script has removed the guest's build output, which is deleted with the clone anyway.
   - **The store** is `<StateDir>/vm/ws/<slug>/` with `meta.json` (repo, the clone whose export it holds), `status`
     (probe output and exit status as JSON), and `pending/` (`seed.bundle` with `seed.json`, `sync-<ns>.bundle` with
     its refspec, `include.tar`). Once the workspace is in the guest, `pending/` is renamed to `applied/` and then the
     clone is recorded as started, so what is queued later is kept apart. `applied/` is removed only when an export is
     committed, and its contents are queued again when the recorded clone is gone without one (4.7). A session that
     fails before the rename reapplies `pending/` next time; the seed is applied only to a guest without a finished
     clone. The export
     is staged and renamed into place; until `meta.json` names the clone, the clone counts as unexported. All four
     export files share one cap: half the state volume's free space above 10 GiB.
   - **Leftover clones** are `vm_dir/sessions/<slug>-<pid>.bundle` with a free lock that `meta.json` names as
     started (#371) but not as exported. A free-lock clone it names as neither was killed before its workspace was
     in: it is deleted, never booted (4.7).

     `emu import` and the next `emu run` boot a leftover clone (its `MACAddress.txt` rewritten to the slot's MAC)
     without tunnel, self-check or tool, export it and delete it. `emu run` then starts in a fresh clone. When the
     export fails, it refuses and names `emu import` and `emu run --fresh --force` (#202).

     `Status` reports a leftover clone as exit status 4. `ls` shows that as "unknown (status failed, exit status 4)",
     and `rm`/`--fresh` refuse without `--force`. The text "unexported clone" would need a change in `workspace`.
     `Inventory` leaves such a workspace unsized.
   - **The disk floor** cannot pause the VM from outside: on a breach `emu run` ends the tool, skips the export,
     forces the stop and keeps the clone. A tool that still exited 0 makes the session exit 137, as on containers.
     emu-vm's own exit 4 during the tool is treated the same. A breach before the tool starts exits 1 with an error
     that names `--min-free`; nothing ran.
   - **Signals.** Until the tool's process exists, any signal abandons the start: no tool runs and the fresh clone is
     deleted. While the tool runs, SIGTERM and SIGHUP end it. ^C is the tool's at a terminal, whose relay sends it on as a key; without one it ends the
     tool too, and the export follows. During the export the first ^C only says that a second abandons it, keeping the
     clone. emu's ssh and `vm-pf` children run in process groups of their own, so a terminal's ^C reaches emu alone.
   - **Sizes.** `Defaults` is empty and `--cpus` counts only from the flag or policy, so the container default of 3
     does not size a VM. Recovery boots by `emu import` take the policy's size.
   - **Code=6 with an emu slot held** is recognised in emu-vm's stderr and refused as a VM emu does not manage.
   - **Parity with the container route** (#79, #81, #82, #88, #94), sharing the container route's code
     (`driver.SessionEnv`, `driver.NotWork`, `driver.ReadPathRecord`/`WritePathRecord`, the `wsscript` scripts):
     - the guest env file carries the repo's policy `env` (checked by `policy.SecretLooking` when the policy is
       read), then `EMU_SESSION=1`, `EMU_TOOL`, `EMU_NET`, `EMU_CPUS` and `EMU_MEM_BYTES` with the VM's real vCPUs
       and memory, and `EMU_ROUTE=vm`, then the provider keys;
     - `base` is bundled by the seed (`seed.json` records it, `BASE` reaches the seed script) and every queued sync
       carries its refspec as a second line of `<sync>.refspec` (`BASE_REFSPEC`);
     - `include` and `--include` are a pending tar; `context` is a pending `context.tar` plus the list
       `pending/context`, applied after the include by `wsscript.ContextScript` with the paths of the store's
       `context.applied` record as the previous ones. A repo with no context and no record queues nothing. The new
       record, like `home-seed.applied`, is written to `applied/` with the `started` record and moves into the store
       when the clone's export is committed: a start that fails deletes its clone and leaves the records as they were;
     - export and the status probe leave out the policy's `build_output` and the context copies, as on containers
       (`driver.NotWork`), not only the built-in output patterns;
     - `shm` does not apply: macOS has no `/dev/shm` to size. A `--shm` flag prints a note; the policy key is
       ignored on this route.
   - The "unexported clone" status text of 4.7 is not implemented.
   - The agent CLIs come from golden provisioning (step 5); a golden without them runs the tool by name on
     `/usr/local/bin` first and ends with 127.
   - Not run against a VM: the unit tests, which use fakes for every effect. The `vm`-tagged tests in
     `vm_integration_test.go` cover the acceptance list and run only on the owner's host:
     `go test -tags vm -count=1 -timeout 90m -v ./internal/driver/vm/ -run '^TestVM'`, as the test instance `it`, not
     the default one (docs/reference/linux-vm-route.md, Linux VM route, "Tests"). Each test of the acceptance
     list has passed against real VMs there except `TestVMGuestToGuestBlocked`, which has not run on a real host (5.7).
7. **Routing.** `emu.Drivers` puts the VM driver in `Registry.MacOS`, `emu run --wait` queues a third
   session, and `emu ls` lists live VM sessions. docs/apple.md describes the VM route.
   *Acceptance:* the integration suite passes on containers and VMs.
8. **Close or rescope issues** *(open)* (section 7).

## 7. Effect on existing issues

| Issue | After this design |
|---|---|
| #42 launchd/simulator escape | Moot: there is no host user, Seatbelt or shared uid. With model A, nothing in the guest outlives the session |
| #43 world-writable host paths | Moot for emu: the agent sees no host path. The owner's `chmod` cleanup is outside emu |
| #45 `--net llm` (Apple half) | Fixed by the tunnel's profile plus the subnet-wide pf block (5.2) |
| #58 SwiftPM config per HOME | Moot: SwiftPM state is per VM |
| #19 per-repo state (closed; Apple remainder documented) | The shared `~/Library` and `~/.swiftpm` exposure ends: each session is its own guest, and `home.tar` is per repo |
| #64 supervisor | Changes. VMs need no polling enforcer (4.6), so only containers remain. The objection to a container-only daemon (the Apple route would still need root helpers) no longer applies. Revisit |
| #66 root helpers into Go | Mostly moot: what is left is the one `vm-pf` helper and its installer, covered by owner decision 1 |
| #40 volume `chmod 700` (closed) | Moot: the agent sees no host volume |
| #63 self-contained binary | Gains a second executable or an embedded one (4.1, decision 3). Signing stays held |
| #61 | Closes at step 1 or 2 (its acceptance), with steps 3-8 tracked separately |

## 8. Risks and what is untested

- **Guest-to-guest traffic** (5.7): the guest's own filter (`guest-pf`, #349) should drop it. `TestVMGuestToGuestBlocked` asserts that and has not run on a real host; neither have the filter's rule syntax and the LaunchDaemon load.
- **The cost of the 5-second `vm-pf check` poll** (5.7a): not measured on a real host.
- **Proxy throughput** through `ssh -R` for parallel SwiftPM/npm fetches: untested.
- **Collateral on other vmnet NAT guests** (UTM, Lima, Tart) while the anchor is loaded. The bridge name and
  subnet are assumed.
- **Search-domain removal** method: untested (4.2).
- **`XCODE_XCCONFIG_FILE`** as the ad-hoc signing default: untested.
- **Bash 3.2 compatibility** of the shared workspace scripts: not run.
- **Clean guest shutdown under pf** (`requestStop`): the spike's verify script hung in its own stop step while pf
  was up; the cause was the script, not pf (#62). A manual `shutdown -h now` took about 10 s, and the t62 shutdown
  took 11 s. The driver's stop path needs its own test with the anchor loaded.
- **Export cost and size** of `repo.tar` for large repos, and the export grace added to `--deadline`: not measured.
  A large HOME is measured: about 7 to 8 s per GiB per session for one large file (a 5 GiB `home.tar` exports in
  17.8 to 20.1 s), and about 29 s per GB at session start for many small files
  ([session-start-baseline.md](../measurements/session-start-baseline.md#home-size-2026-12-08-376)). `--max-home` warns above 1g, and
  `home_exclude` leaves named directories out.
- **The UI test plan**: 64 of about 83 cases passed with 0 failures before a 60-minute cap; there is no complete run
  (DECISIONS D-003).
- **Perf-budget tests** fail in the guest because its disk flush is 1.7-2.7x the host's. Guest runs skip those
  suites.
- **Host memory**: two VMs at 19-26 GiB plus Docker Desktop's VM can exceed 64 GiB. Swapping slows both sessions
  [INFERENCE].
- **Shared host key** across clones (5.8). Three checks cover it:
  - the neighbour check (5.4) stops an unprivileged guest from posing as the other slot's VM;
  - the per-session identity (5.8, #187) stops a guest with root from answering for the other VM at boot;
  - the host key the checked guest makes for its boot (#344) stops one taking over the address after it.

  The first two ran live on macOS 27.2.1 (26B131). `emu import`'s recovery boot carries no identity, and pushes no
  workspace.
- **Lease spoofing by an unprivileged guest** (5.4): refused by `bootpd` on macOS 27.2.1 (26B131),
  `TestVMLeaseSpoofRecorded`.
- **The two-VM limit** counts VMs emu does not manage. Whether Docker Desktop's VM counts was not isolated.
- **A warm start from a golden saved state**: untested and not used.
- **The DHCP resolver root cause** on the spike host (a DNS filter on loopback) is an inference. The design does not
  depend on it, because the guest has no DNS.
- **Spike timings** were taken under load (load1 1-8). Treat them as approximate.

## 9. Owner decisions

Each lists the options, a recommendation and its trade-off. Sections 4 to 6 describe what emu implements; for
decision 8 that is (c) (DECISIONS D-043).

1. **Privileged helper model for the pf anchor.**
   - (a) Argument-less root-owned Bash `vm-pf up|down|check` and a sudoers rule for exactly those commands. Rules
     are loaded only while an emu VM runs.
   - (b) A boot-time LaunchDaemon with a permanent static anchor.
   - (c) A root-owned copy of the emu Go binary with fixed subcommands (#66).
   - (d) An `SMAppService` daemon over XPC.

   *Recommendation: (a).* It has the smallest standing root surface: no daemon, no arguments, nothing after a
   reboot, readable shell. *Trade-off:* it keeps a sudoers rule. (b) avoids sudoers but blocks every other vmnet
   NAT guest's egress all the time. (c) and (d) cost readability or need signing (#63) for one 60-line helper.
2. **Proxy path for `--net`.**
   - (a) An `ssh -R` tunnel per session, with the profile set by the host's `ssh` arguments and pf rules that do not
     depend on the guest address.
   - (b) pf rdr per guest address, as in the spike script and the DECISIONS D-003 wording.

   *Recommendation: (a).* The profile cannot be changed from inside the guest even with root, pf needs no
   per-session arguments, and egress ends when `emu run` dies. *Trade-off:* all proxy traffic rides one SSH
   connection, with untested throughput, and the DECISIONS D-003 consequence text changes. (b) is the variant verified
   end to end but needs per-session privileged arguments and a subnet-wide catch-all to cover address changes.
3. **Where the VM tool lives.**
   - (a) A Swift `emu-vm` in this repo, built and ad-hoc signed by `just`, installed beside `emu`.
   - (b) The same binary embedded in emu's assets.
   - (c) Go with cgo (for example `Code-Hex/vz`) inside `emu`, which then carries the entitlement.
   - (d) A separate repository.

   *Recommendation: (a).* Virtualization.framework is native to Swift, the spike code exists, the entitlement stays
   on a small binary, and `go build`/`go test` stay pure Go. *Trade-off:* two toolchains and two installed
   executables, a step back from #63's single binary. (b) restores the single file but makes `go build` depend on a
   Swift build. (c) adds a cgo dependency to audit, and signing of every `emu` build.
4. **Package split before or after the driver interface.**
   - (a) The interface inside `internal/emu` first, then the split along it.
   - (b) The split first, then the interface.
   - (c) Both in one change.

   *Recommendation: (a).* The interface decides the package boundaries. Splitting first moves files before it is
   known which backend owns them, and gets the boundaries wrong where files mix backends (`buildcache.go`,
   `run.go`, `seed.go`, `workspace_run.go`). *Trade-off:* step 1 changes call sites inside a 44-file package before
   the structure improves. (c) gives one large diff that is hard to review.
5. **Workspace persistence between VM sessions.**
   - (a) Export when the session stops into a host store, and delete the clone (4.4).
   - (b) A persistent clone per repo.
   - (c) A per-repo data disk attached to a fresh clone.

   For (a), also decide what `home.tar` carries. The proposal is the agent's home minus `~/Library`.

   *Recommendation: (a).* `ls`, `rm`, `gc`, `import`, `sync` and `clean` never boot a VM or take a slot, every
   session runs on the newest golden, and nothing the agent plants in the guest system survives. *Trade-off:*
   export time at every session end, `sync` applied at the next start instead of at once, and DerivedData and
   package caches rebuilt each session. (b) makes those commands boot VMs; (c) needs a boot or a host mount of an
   agent-written disk.
6. **A third concurrent macOS session.**
   - (a) Refuse and name the holders, with `--wait` to queue.
   - (b) Queue by default, with `--no-wait` to refuse.
   - (c) Refuse only.

   *Recommendation: (a).* Nothing blocks silently, and an unattended caller gets an immediate error. *Trade-off:* an
   interactive user re-runs or adds a flag. (b) suits interactive use but can sit unnoticed behind a long session.
7. **Moving existing Apple workspaces into the VM store.** None: emu is pre-release, so the VM route starts with no
   workspaces and ships no migration tooling (DECISIONS D-043).
8. **VM size defaults** (`--mem`, `--cpus` for the macOS driver).
   - (a) 16 GB and 4 vCPU, as measured in the spike.
   - (b) 12 GB and 4 vCPU.
   - (c) No built-in default beyond the image minimum; policy sets it per host.

   *Recommendation: (a).* Every build and test number in DECISIONS D-003 was measured at that size. *Trade-off:* two
   sessions take 38-52 GiB of host memory before Docker Desktop. (b) leaves headroom but its build and test times
   are unmeasured.
9. **Guest-to-guest isolation**, after the 5.7 test.
   - (a) An inbound filter inside each guest, set by golden provisioning.
   - (b) The host sysctl `net.link.bridge.pfil_member=1`, so host pf sees bridged traffic.
   - (c) Accept the exposure, with at most 2 guests.

   *Recommendation: (a)* if the test shows guests reach each other. The receiving guest's root is not the
   attacker, and the host stays untouched. *Trade-off:* it relies on the golden's configuration, and a guest
   compromised to root opens only itself. (b) is host-wide and affects other bridges. (c) leaves services the
   agents start reachable from the other session.

## 10. The Linux guest image (#108)

The Linux VMs of the #62 plan (sub-epic #105) clone a golden made from an image emu builds itself. This section
covers that image and the golden; section 11 the session driver that clones it (#109); the proxy VM is #110. Decisions: D-390
(build, publication, pin), D-391 (accounts, keys, cloud-init), D-392 (guest filter), D-393 (session identity), D-394
(Docker).

### 10.1 Build

`vm/host/guest/linux/` holds the image's sources, and their digest is its asset digest:

- `image.env`: the pinned inputs. The Debian 13 genericcloud arm64 tarball by URL, Debian's published sha512, its
  sha256 and its `disk.raw`'s sha256; a snapshot.debian.org timestamp; Docker's repository key by fingerprint; each
  Docker package by exact version. `just pins` compares them with what Debian and Docker publish (#118).
- `build.sh`, as root on an arm64 Linux host: checks the tarball and the key, attaches the root and EFI partitions as
  loop devices by their offsets (no partition device nodes, so it works in a container), mounts them with `/proc`,
  `/sys`, `/dev` and a `/run` of its own (the image's `resolv.conf` points there), keeps services from starting
  (`policy-rc.d`) and runs `provision.sh` in a chroot. Then it unmounts, trims the root file system's free blocks
  (holes in the sparse disk), checks it with `e2fsck -n` and writes `disk.tar.xz`: a sparse GNU tar of `disk.raw`
  with owner and time fixed, about 240 MB.
- `provision.sh`, in the chroot: Docker and its one Debian dependency, `nftables`, from the build's own apt sources
  (the snapshot and Docker's repository; the image's `debian.sources` is left as it was), the accounts, `files/`,
  the units, `console=hvc0` added to `grub.cfg` in place (`update-grub` in a chroot of a loop device cannot name
  the root partition by PARTUUID as the image does), an `sshd -t`, the manifest, and a reset: no host keys, an
  empty `/etc/machine-id`, no cloud-init state, apt lists, logs or ldconfig cache.
- `guest.sh`: the verbs the running guest has (10.3).
- `files/`: the sshd drop-in, cloud-init's settings, the grub drop-in, Docker's `daemon.json`, `/etc/environment`, the
  guest filter and its unit, sshd's vsock units (5.9), `/run/emu`, and the admin's sudo rule.

The image runs no service of its own beyond the filter and sshd's socket, and configures no network. dockerd,
containerd, unattended upgrades and the apt timers are off. Masked are `ssh.service` and `ssh.socket` (sshd listens on
vsock alone), `serial-getty@hvc0` (emu-vm attaches the console output-only), `sshd-keygen` (host keys come only from
the seed), `systemd-networkd-wait-online` (there is no network to wait for) and `systemd-ssh-generator`, which would
listen on vsock port 22 without needing the filter.

Two builds of the same sources give the same asset digest, manifest, package list and file tree, but not the same
disk bytes (D-390): the pin names the published artifact, not a rebuild.

### 10.2 Publication and the pin

The release workflow `release-linux-image.yml` builds on `ubuntu-24.04-arm`, inside the same pinned Debian container
as `just linux-image`, for a `v*` tag and, in a separate job
that alone holds `packages: write`, pushes an OCI artifact with oras to `ghcr.io/<owner>/emu-linux`: artifact type
`application/vnd.emu.linux-image.v1`, one `application/vnd.emu.linux-disk.tar+xz` layer, annotation
`dev.emu.assets`. It pulls the artifact back with `ci/linux-image verify` (the code emu uses) and prints the line for
`linux-image.pin`, which the owner commits on main, as for `image.pin` (D-162). An unchanged asset digest builds
nothing; the pinned artifact gains the tag. By hand on a branch it builds only, unless told to publish.

`internal/linuximage` holds the pin's parser, the asset digest and the fetch. A fetch is two requests over the
registry API with an anonymous bearer token: the manifest by its pinned digest, refused unless its sha256 matches,
it is an OCI manifest of the artifact type, its assets annotation is the binary's and it has exactly one layer of
the disk type; then the layer, written through `.partial` and renamed only when its size and sha256 match. Redirects
must stay on https.

### 10.3 The golden

`emu vm golden linux [--file ARCHIVE] [--disk-gb N]`:

1. pulls and checks the pinned artifact into `vm_dir/linux-PID.work` (or takes ARCHIVE from `just linux-image`,
   unchecked);
2. extracts `disk.raw` through `/usr/bin/tar -xOf` and writes it sparse: macOS `tar` writes a sparse member's holes
   as zeros, and APFS allocates the zeros a write seeks over, so the zero runs are punched out (`F_PUNCHHOLE`)
   afterwards. The golden takes about 1.2 GB instead of 2.5 GB;
3. makes the admin's and agent's keys once (`~/.config/emu/vm/linux/`) and a fresh ed25519 host key;
4. writes the NoCloud seed (`hdiutil makehybrid`, volume `cidata`): the host key pair, the two public keys into
   `/etc/ssh/emu-keys/USER`, `guest.sh seal`, and a power-off once seal has disabled cloud-init. An image without
   `emu-sshd-vsock.socket` says so on the console and powers off unsealed, and the run refuses it;
5. runs `emu-vm linux-create vm_dir/linux-PID.bundle disk.raw --disk-gb N --seed seed.iso`
   (`linux-PID.bundle` is a scratch bundle the next sweep deletes if the run dies);
6. boots it once (2 CPUs, 2 GB, a 10 minute deadline, the console to a file in the work directory). The run succeeds
   only when `emu-vm` exits 0 with the seed gone, which happens only when the guest powered itself off (D-384);
   otherwise the console's end is shown. The bundle then gets the file `SSHOverVsock`, which every clone of it
   carries and without which emu boots no Linux bundle (5.9);
7. boots it a second time and loads the host's session images into the guest's Docker (section 12, D-410);
8. writes `linux-golden-<digest>.bundle.known_hosts` (the host key under the alias `emu-vm-golden`, as `sshArgs`
   uses it), `.assets` and `.images`, and renames the scratch bundle to `linux-golden-<digest>.bundle`, digest being
   that of the archive, the host's image IDs and a disk size other than the default 32 GB; then deletes the older Linux goldens.

The first boot takes about 15 s; cloud-init reports no error or warning. It needs no network.

The guest's `guest.sh` verbs run as root (`sudo -n` as admin):

- `seal`: on the golden's first boot only.
- `session-id`: the boot's identity from stdin into `/run/emu/session-id`, a fresh host key, its public key printed
  (D-393). The driver pins that key for the rest of the boot, as it does for macOS (#344).
- `check`: the image checks: the pinned versions installed, sshd's effective settings, the keys' owners and modes,
  no sudo and no extra groups for the agent, sshd's vsock socket active, the masked units, cloud-init sealed with no
  private key left in its state, `console=hvc0`, no network device, the guest filter loaded with its drop policies,
  cgroup v2, and Docker (10.4).

### 10.4 Measured in a clone of the golden (#108)

These measurements are from before D-565, when the guests had a NIC.

Debian 13 genericcloud 20261209-2687, kernel 6.12.121+deb13-cloud-arm64; 2 vCPU, 2 GB, macOS 27.2; vm-pf not loaded.

- Boot: `systemd-analyze` 1.8-1.9 s; 257 MB used of 1976 MB after `check`.
- Pinned ssh as admin and as agent with emu's `sshArgs` options and the golden's `known_hosts`. Root login refused.
- `guest.sh check`: every line ok in 2.8 s. Docker 29.10.1 on the cloud kernel: the containerd `overlayfs`
  snapshotter, cgroup v2 with the systemd driver, AppArmor, seccomp and cgroup namespaces; its iptables-nft rules
  load beside the guest filter's table; a container made from the guest's own `/usr/bin/true` ran on the default
  bridge. The risk the #106 spike left open is closed for these checks; compose, BuildKit and testcontainers are
  #111's.
- The agent: no sudo, cannot write `/etc/ssh/emu-keys`, reads `/run/emu/session-id` but cannot write it.
- Egress from the guest: TCP to 1.1.1.1:443 and to the host's port 53 time out. A `-R 127.0.0.1:3128:...` tunnel
  carried HTTP to a host listener; `-R` of port 4000 was refused; `-R 0.0.0.0:3129:...` listened on the loopback only.
- `session-id`: the host key changed (the golden's pin then fails verification, a pin of the printed key works); the
  same identity again printed the same key; another identity and a malformed one were refused.
- Each clone made its own `/etc/machine-id`; the console showed no login prompt.

Not run: the release workflow itself (it runs on a tag or by hand on GitHub) and a pull from ghcr.io (nothing is
published yet; the fetch is tested against a local TLS registry); vm-pf with a Linux guest (needs root, #109).

## 11. The Linux session VM driver (#109)

On macOS the Linux route's sessions run in a Linux VM of their own, each cloned from the Linux golden (section 10.3)
and deleted at its end (D-512; the `linux_route` switch is gone). Decisions: D-400 (the driver and the proxy slots),
D-401 (the guest's layout and checks), D-402
(slots and the memory cap), D-403 (sizes), D-404 (the image's session tools), D-405 (identity and host key pins).

### 11.1 One driver, two platforms

`vm.NewLinux` is section 4's driver with a `platform` (`internal/driver/vm/platform.go`) that holds what the guest OS
changes:

| | macOS VM route (`vm.New`) | Linux VM route (`vm.NewLinux`) |
|---|---|---|
| workspace kind | `macos` | `linux-vm` |
| golden | newest `golden-*.bundle`, pinned in its `.known_hosts` | newest `linux-golden-*.bundle` (by its pin's time), pinned in its `.known_hosts` |
| logins | `agent`, the admin of the golden's base (its `.admin-user`) | `agent`, `admin`, keys in `~/.config/emu/vm/linux/` |
| clones | `vm_dir/sessions/` | `vm_dir/linux-sessions/` |
| store | `<StateDir>/vm/ws/` | `<StateDir>/vm/linux-ws/` |
| slots | `$EMU_HOST_STATE/vm/slots/{0,1}`, MACs `02:65:6d:75:00:0N` | `$EMU_HOST_STATE/vm/linux-slots/{0..7}`, memory cap |
| network | a NIC on vmnet: vm-pf, the lease, the neighbour check (5.1 to 5.7) | none: ssh over vsock (5.9) |
| proxy slots | 0, 1 | 2 to 9 |
| identity | `emu-id` share read by root (#187) | `guest.sh session-id` on the admin's stdin (D-393) |
| guest filter wait | the LaunchDaemon's record | `emu-guest-filter.service` active |
| layout | `/Users/agent`, root installs in `/private/var`, bsdtar | `/home/agent`, root installs in `/var/lib`, GNU tar |
| size | policy only, at least 4 GiB (D-043) | container defaults (6 GiB, 3 CPUs), less memory under a small `vm_mem` (D-706), at least 1 GiB |

Everything else is shared: the session's order (section 6 step 6), the store and recovery (4.4, 4.7), the tunnel and
the key forwarder and MCP gateway on the host, the egress and floor watches, verify (a Linux run's
scratch bundle is `linux-verify-PID.bundle`), `Inventory`, `Status`, `Export`, `Sync`, `Clean`, `Destroy` and the
reaper.

### 11.2 A session

1. A slot of the Linux pool, held only while every running VM's memory and this one's fit under `vm_mem` (default half
   the host's memory, D-650); refused naming the holders, or queued with `--wait`.
2. `emu-vm clone` of the newest Linux golden, then `emu-vm run` with the size, the deadline plus the export grace, the
   floor, the slot's descriptor, `--ssh-socket $EMU_TMP/vm-sock-*/ssh.sock` and `--console <clone>/console.log`.
3. ssh as `agent` through that socket (5.9) with the golden's pin, whose first probe also asks whether the guest
   filter's unit is active.
4. The identity: 32 random bytes to `sudo -n guest.sh session-id` as `admin`. The guest records them, rotates its
   host key and prints the new public key, which goes into the clone's `known_hosts`; every later connection of the
   boot pins it (D-405). The same command sets the guest's clock, which is then followed as on macOS (D-770, D-771).
5. The slot's repo hosts, the tunnel (`-R` to the slot's proxy listener, the key forwarder, the MCP gateway and the Go
   module proxy), the self-check as `admin` (no interface that leads out, the nftables table with both drop policies,
   no direct internet, the host's ports 22 and 53 unreachable, the proxy's answers for the profile and class), the
   workspace push, the tool.
6. At the end: the export into the store, the VM stopped (Debian powers off at the first SIGTERM), the clone and the
   socket's directory deleted, the slot released.

A clone left by a killed `emu run` is handled as on macOS (4.7). A Linux guest keeps its rotated host key on its disk,
so a recovery boot pins the clone's own `known_hosts`, never the golden's.

### 11.3 What is shared with the macOS VM route on the host

- The vm-pf anchor is the macOS route's alone: `othersIdle` probes the macOS slots, so the rules are unloaded with the
  last macOS VM while Linux VMs run on.
- `LiveSessions` counts both routes' clones for the proxy's restart check.
- The macOS driver's reap does vm_dir's and the host's part (the scratch sweep, vm-pf, stale slot hosts) once for
  both; the Linux driver's reaps its own clones.
- `emu vm golden ls` lists both kinds of golden; `emu vm golden rm` deletes an older Linux golden with its pin.

*Since #110:* the Linux VM route's proxy, key forwarders and MCP gateways are not the host's: they run in the
instance's proxy VM (section 13), and a Linux session's tunnel ends on that VM's relay sockets.

### 11.4 Measured and not run

These measurements are from before D-565, when the guests had a NIC; D-565 has those without one.

Measured on macOS 27.2 with the instance `it`, a Linux golden built from `just linux-image` and vm-pf answered by the
test (`EMU_VM_IT_NO_ROOT=1`): two sessions of `shell` (each booting, passing the self-check and exporting) and an
`emu import` between them took 26 s; a second VM refused at a 3 GiB cap ran once the first ended with `--wait`; a kill
during the start left a clone `emu reap` deleted, and a kill during the tool left one `emu import` recovered, both VMs
stopping about 1 s after the kill.

Not run: a session with published ports; a tool other than `shell` (the image carries no agent CLI; section 12 runs the
tool in the session image).

## 12. The session image in a Linux VM (#120)

A Linux VM session's tool runs in a container of the pinned session image inside its VM, so it has the container
route's agent CLIs and toolset while the VM stays the isolation boundary. Decisions: D-410 (the golden carries the
images), D-411 (the session's container), D-412 (the drift refusals), D-413 (verify).

### 12.1 The golden's images

`emu vm golden linux` reads, before anything else, what it will load (`sessionImages`): the instance's session image
(`config.Config.Image`) and each extension under the config directory's `images/` whose `emu-NAME:latest` is current
or edited on the host's base. The session image is the published one `image.pin` pins for this binary's `image/`
sources, pulled by digest for `linux/arm64` into the host's image cache by `internal/registry` (D-510); with no such
pin, the one `emu build` made from those sources in a build VM and tagged in the same cache (D-512). Extensions come
from that cache too. With no base at all, it makes the build bundle only (below) and names `emu build base`. After
the seed's first boot (10.3), it clones the scratch bundle to the build bundle `linux-build-<digest>.bundle`, which
build VMs clone; then `loadImages` boots the scratch bundle again:

1. a Linux slot (`linuxSlots.sessionSlot` without waiting, under `vm_mem`);
2. `emu-vm run` at 2 vCPU and 2 GB with the floor, a 45-minute deadline, an ssh socket (5.9) and a console file in the
   work directory;
3. `waitBooted` as `admin` with the scratch golden's pin and the guest filter's unit;
4. `sudo systemctl start docker.service`; a pulled image goes as the cache's archive (`registry.WriteArchive`:
   `oci-layout`, `index.json`, `manifest.json` and the blobs, each hashed again as it is read) piped into `sudo docker
   load -q` over the admin's ssh, tagged in the archive. For the host's images, a temporary tag
   `emu-golden-load:PID-N` from each image ID the record holds, then `docker save --platform linux/arm64` of those tags
   piped into a second load; in the guest each temporary tag becomes the image's tag (`loadInto`), and the host's go
   again;
5. `sudo docker image inspect` of each tag for the guest's ID and labels (`recordGuestIDs`): the labels must be the
   record's (`emu.assets`; `emu.image`, `emu.def`, `emu.base`) or the run fails; the IDs are recorded (a
   single-platform save makes a manifest of its own, so they are not the host's);
6. Docker stopped, `fstrim /`, and a clean shutdown.

`<golden>.images` records, per image, the tag, the host's ID (a pulled image's config digest, with `pulled`, its
reference by digest), the guest's ID, and the base's `emu.assets` or an extension's `emu.def` and `emu.base`. Once the
golden is published, `pruneImageCache` drops the cached blobs no pinned image uses and nothing used for 7 days.

### 12.2 A session

The session of 11.2 with these changes:

- The plan (`planImage`) reads the golden's record: `checkGoldenImages` refuses a base built from other sources than
  `ImageAssets` (also in the driver's doctor), and `sessionImage` picks the base or the repo's extension, refusing one
  the golden lacks, one the host's image cache does not hold, or one whose host image changed since.
- `rootInstalls` starts with `docker.start`: the admin starts Docker and checks the guest holds the image ID, in the
  lane beside the agent's HOME and clone.
- `runTool` runs `containerToolCommand` over the admin's ssh: `containerScript` (as root through `sudo -n bash`)
  runs `docker run --name emu-session` with `containerOptions` (`--rm --init --pull never --network host`,
  `dockerdriver.HardenArgs`, the pids and file limits, `--shm-size`, `-v /home:/home`, `-v /run/emu:/run/emu:ro`, the
  proxy, locale and build variables), the root installs that exist mounted read-only, and the login's `TERM`, after
  removing a container left under that name. Docker runs in the background with the script's stdin and the script
  waits for it, so SIGHUP (a terminal's hangup) and SIGTERM remove the container at once; without a terminal a
  watchdog removes it once the ssh session's process (the first ancestor named `sshd*`) is gone. In the container,
  after the image's entrypoint, `containerToolScript` changes to the repo, sources and deletes the session's
  environment file and execs the tool.
- The export, the store and the workspace scripts are unchanged; `kill -KILL -1` as the agent at the end also ends the
  container's processes, which run as uid 1000.

### 12.3 Measured

macOS 27.2, the instance `it`, `emu-it.emu:latest` at `image.pin`'s digest (6.98 GB), 2 vCPU and 2 GB VMs, vm-pf
answered by the tests (`EMU_VM_IT_NO_ROOT=1`):

- golden: 1.3 GB on disk sealed, 7.7 GB with the image (6.4 GB more; 6.6 GB in the guest's `/var/lib/containerd`);
  `emu vm golden linux --file` 65-70 s (load boot 49-55 s), 105 s with one small extension;
- a fresh clone: Docker started in 1.07 s, the first container in 0.61 s, `claude --version` in 0.86 s; the round
  trip test 24.7 s and 29.6 s in two runs, against 25.6-25.8 s before;
- every `TestLinuxVM` test passed with the tool in the container, as did `claude`, `codex`, `omp`, `gemini`, `go`,
  `node`, `python3` and `cargo` in a session, an extension's session, and a verify run of `go test`.

Not run: a pull of the published Linux image (the image was built with `just linux-image`).

## 13. The proxy VM (#110)

The VM routes' sessions, Linux and macOS (#112), reach the providers and registries through a proxy VM of their emu
instance's own, not the Docker stack, which only the container route keeps. Decisions: D-460 (what it holds, the MCP
gateway included), D-461 (the bundle and its images), D-462 (configuration, filter and DNS), D-463 (the relay and the
sidecars), D-464 (lifecycle and slots), D-465 (per-session hosts), D-466 (the egress forward), D-467 (the commands),
D-511 (the macOS VM route), D-565 (no network device). Code: `internal/driver/vm/proxyvm*.go`,
`internal/proxy/vmstack.go`.

### 13.1 What runs where

```
session VM                      host                                   proxy VM
127.0.0.1:3128 --ssh -R--> $EMU_TMP/proxyvm/l-<port>.sock --relay -L--> 127.0.0.1:<port> -> Squid (compose)
127.0.0.1:3131 --ssh -R--> $EMU_TMP/proxyvm/l-3150.sock   --relay -L--> 127.0.0.1:3150   -> Go module proxy
127.0.0.1:3129 --ssh -R--> $EMU_TMP/keys-*/keyproxy.sock  --ssh -L-->   /run/emu-proxy/keys-*/keyproxy.sock
127.0.0.1:3130 --ssh -R--> $EMU_TMP/mcp-*/mcpgw.sock      --ssh -L-->   /run/emu-proxy/mcp-*/mcpgw.sock
                           $EMU_TMP/proxyvm/dns.sock <--relay -R-- 127.0.0.1:3129 <- DNS relay <- Squid's DNS
internet <- egress forward <- $EMU_TMP/proxyvm/egress.sock <--relay -R-- 172.29.254.1:3127 <- Squid (its parent)
```

- The session's tunnel keeps its guest ports and its slot, profile and class (D-188, D-411); only the host end of each
  forward changes, from a port the Docker stack published to the relay's socket for that listener (`tunnelMode`).
  A Docker session's or `verify_docker` run's tunnel adds the guest's 3132, its engine's registry mirror, to the
  image route's socket (#111, D-471).
- The relay (`proxyBoot.startRelay`) is one ssh as the proxy VM's admin: a `-L` per VM slot listener (each slot's
  18 VM listeners and its verify listener), the Go module proxy's port and its image route's (3248, a Docker session's
  mirror, #111), and the `-R`s of the DNS answers and the egress forward. ExitOnForwardFailure makes a socket it
  cannot make fail the start.
- The egress forward (`proxyvm_egress.go`, D-466) is the proxy VM's only way out: Squid's squid.conf gains
  `cache_peer 172.29.254.1 parent 3127` and `never_direct allow all` (`proxy.VMSquidConf`), the guest's filter lets
  only the Squids' addresses reach that port, the VM has no network device, and the supervisor dials, as the owner, only
  port 443 of a host name's public IPv4 addresses for each CONNECT, trying a failed lookup or dial again each second
  for up to 20 s (#139). Stopping a boot closes every connection it carries.
- Two Squids share the listeners (D-755): `emu-proxy` has those of the proxy slots 0 to 5, `emu-proxy-2` those of 6 to 9
  at 3250-3325. Only the `http_port` lines of their configurations differ, from each other and from the Docker stack's,
  whose Squid has no VM listener. Each has a log volume and an address of its
  own (172.29.254.2 and 172.29.254.3), and both leave through the same parent.
- In the proxy VM: the compose project from `compose.yaml` plus `compose.vm.yaml` (`proxy.VMComposeOverride`) and
  the variables of `proxy.VMComposeEnv`, all under `/var/lib/emu-proxy`; the key forwarders and MCP gateways as
  `docker run` containers of the session's ssh (`sidecarScript`); the DNS relay as the transient unit
  `emu-proxy-dns`.

### 13.2 A boot (`proxyVM.boot`)

1. The bundle (`proxyBundle`): kept when `<bundle>.json` names the newest Linux golden and the host's images now
   (`wantProxyImages`: Squid at `compose.yaml`'s digest, the three helper images of this binary); otherwise deleted and
   cloned again from the golden.
2. A proxy VM slot, taken outside `vm_mem` (the sessions reserved its 2 GB, D-464), and `emu-vm run` (2 vCPUs,
   2 GB, the floor, a 24-hour deadline, the console in the bundle, `--ssh-socket $EMU_TMP/proxyvm/ssh.sock`, through
   which every emu process of the instance reaches the VM's admin).
3. `waitBooted` as the admin, with the bundle's own pin after its first boot (the guest keeps its rotated key, D-405),
   the golden's before (a bundle that fails its pin loses its record and is made again at the next boot);
   `giveSessionID` sets the guest's clock (D-770), rotates the host key again and pins it in the bundle.
4. Docker started; the service images loaded when the bundle is new or the guest's IDs are not the record's
   (`loadServices`, layers checked).
5. The configuration tar on the admin's stdin and `proxySetupScript`, which refuses a guest with an interface that leads
   out: the boot's nftables (nothing over a network device; the egress forward's port for the Squids alone; their DNS to
   the relay), the sshd drop-in, the files (each Squid's configuration with its parent), the DNS relay, `docker compose
   down` and `up --wait`. The per-session files are copied under the sessions lock.
6. The relay, the DNS answers and the egress forward. Then, under the sessions lock, the per-session files that changed
   since step 5's copy are sent (`sendSessions`) and the state becomes ready (`announce`). A boot that cannot send them
   fails.

### 13.3 Lifecycle

- `emu vm proxy serve`, started detached by a session's or verify run's `ensure` when no supervisor holds the run
  lock (and `emu down` has not marked it stopped), runs boots (`supervision.run`) until it is stopped (SIGTERM: `emu down`, `emu reload`, `emu vm proxy stop`),
  idle (no process has held the use lock shared for 10 minutes), three boots in a row fail while it is used, or a
  third ready boot within 30 minutes ends by itself; the last two leave the reason in its state.
- `watch` polls every second: the VM's exit (booted again while used), the relay's (started again), the use lock, and
  whether the host slept, after which it sets the guest's clock again (D-771);
  every 10 s `proxyHealth` sends each Squid a CONNECT through the relay (`squidsAnswer`), and three rounds in a row that
  either left unanswered stop the VM as a crash. The guest runs with `kernel.panic_on_oops=1`.
- A Linux VM session's `watchProxyVM` starts a supervisor when none runs (`proxyState.respawnable`: not after `emu
  down`, not within 10 minutes of one giving up) and restarts the session's sidecars in a later boot; its tunnel does
  not change.
- `emu down` writes the file `down` beside the state before it signals the supervisor. While it is there a supervisor
  exits at once, a session's watch starts none and a session's restarts are refused; a new start (a session, a verify
  run, a build, a provisioning or `emu up`) removes it. Every stop then waits until the signalled process has exited
  (or the run lock is free), whoever holds the lock by then.
- A new start (a session, a verify run, a build, a provisioning or `emu up`) goes through `ensureCurrent`: the ready
  state holds the digest of the files the boot's Squid was set up from, and one that differs from the current policy's
  (an empty one included) stops the proxy VM for a new boot. The use lock decides whether another process uses it, and
  then the start is refused, naming `emu reload`. `start.lock` makes simultaneous starts take turns. A running session's
  `ensure` compares nothing.
- `emu reap` (the Linux driver's part, `reapProxyVM`) clears a killed supervisor's sockets and state; the supervisor's
  forward dies with it.
- A proxy VM that an emu from before D-565 left running has no `ssh.sock`; a session then refuses, naming `emu vm proxy
  stop`.

### 13.4 Measured (macOS 27.2, the instance `w110`, `EMU_VM_IT_NO_ROOT=1`)

- `TestLinuxVMProxyVMEgress`: from a fresh bundle (clone, image load, boot) to a dev session's export, 38 s in one
  run; the session's direct egress failed, `github.com` got 200 and `example.com` 403, both in the proxy VM's Squid
  log, and the Go module proxy answered through the relay.
- `TestLinuxVMProxyVMRecovers`: the proxy VM's emu-vm killed (SIGKILL) during a session: its CONNECTs failed, the
  supervisor booted it again (the first reboot's compose start failed on Docker's leftover network state, which led to
  the `compose down` before each `up`), and they passed again with the session's tunnel unchanged.
- `TestLinuxVMProxyVMKeyForwarder`: a held key's forwarder started in the proxy VM, answered through the session's
  socket, and its container went when its stdin closed.
- `TestLinuxVMProxyVMIdleStop`: with a 20 s idle time the supervisor stopped the proxy VM after the session; its slot,
  state and sockets went with it.
- DNS: vmnet's forwarder answered nothing from the guest; a host listener of an ad hoc signed binary on vmnet's address
  got nothing (the application firewall); the relay over the ssh forward answered (D-462).
- The egress forward (D-466): `TestLinuxVMProxyVMEgress` got 200 for `https://github.com` (Squid logged
  `FIRSTUP_PARENT/172.29.254.1`) and 403 for `CONNECT 1.1.1.1:443`. From the Squid container's network namespace,
  TCP to 1.1.1.1:443 failed; the same check against the earlier pass-rule version connected. A 237 MB download through
  Squid took 52 s on average with the forward and 57 s with the rule version, and the host's own fetch took 50 to 54 s:
  the internet link set the pace (D-466 has the runs and the load).

D-565 has what was run since, without a NIC.
