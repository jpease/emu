# Apple-platform route (macOS/iOS/watchOS Swift)

Linux containers can't build for Apple platforms, so emu runs Apple-platform repos in a per-session macOS virtual
machine (VM). The commands are the same as for any repo (`emu run claude <repo>`, `emu import <repo>`, `emu ls`,
`emu rm`).

emu picks this route when the repo tracks one of these files, at most two path levels deep:

- `Package.swift`
- `*.xcodeproj` or `*.xcworkspace`
- an XcodeGen `project.yml` (one with a top-level `name:` or `targets:`)

`emu run --force-linux` sends such a repo to the Linux container instead.

The design is in [design/vm-driver.md](design/vm-driver.md), and the decisions are in [DECISIONS.md](../DECISIONS.md).

## The macOS VM route

### How a session works

The golden image ("golden") is a prepared macOS disk image in `vm_dir`. Each session:

1. clones the newest golden;
2. boots the clone with `emu-vm`, installed beside `emu`, which uses Apple's Virtualization.framework;
3. connects over ssh as the unprivileged guest user `agent`;
4. sets the guest's clock to the Mac's.

The guest reaches no time server. While the session runs, emu sets the clock again within a few seconds of the Mac
waking from sleep.

The clone is deleted after the session. The workspace lives between sessions in `$EMU_STATE/vm/ws/<slug>/`, which holds
the export bundle, `repo.tar`, `home.tar` and the last status probe.

`home.tar` leaves out:

- `~/Library`;
- the workspace;
- emu's own files;
- the Photos library macOS generates in `~/Pictures`;
- the directories in the policy key `home_exclude` (none by default; see [policy file](reference/policy-file.md)).

The golden keeps two build caches outside `~/Library`, so a repo's next session reuses them:

- Xcode's DerivedData, package checkouts included, is `~/DerivedData`;
- SwiftPM's shared cache is `~/.cache/swiftpm`. `~/Library/Caches/org.swift.swiftpm` is a link to it.

They make `home.tar` larger ([Build output and disk use](reference/build-output.md)). A build that passes
`-derivedDataPath` writes where it says.

### Setup

```sh
emu vm install               # once, needs sudo: the root-owned pf helper vm-pf and the sudoers rule for its four commands (`up`, `down`, `check`, and the read-only `neighbours`)
emu vm golden linux          # the Linux golden the proxy VM clones: sessions leave through it
emu vm golden create [IPSW]  # the base image in vm_dir; no typing on macOS 27, else one manual Setup Assistant step
emu vm golden provision      # provision a clone of the base and publish it as the golden sessions clone
emu vm doctor                # check vm-pf, its sudoers rule, emu-vm's entitlement and the golden (boots a throwaway clone)
```

- `emu vm install` installs `/usr/local/libexec/emu-vm/vm-pf` (root-owned) and `/etc/sudoers.d/emu-vm`, which lets you
  run exactly `vm-pf up`, `down`, `check` and `neighbours` as root without a password. `vm-pf` loads the packet filter
  (`pf`) rules for the VMs' network, only while a macOS VM of emu's runs. Run the command again after an emu update
  changes `vm-pf`. Linux VMs, the proxy VM included, have no network device and need no `vm-pf`.
- `emu vm golden create [IPSW]` makes the base image `vm_dir/base.bundle`.
  - It installs macOS from IPSW, a restore image file or an https URL downloaded into `vm_dir/ipsw`
    (`emu-vm ipsw-url` prints the newest).
  - It sets up the admin account ([Setting up the base image](#setting-up-the-base-image)), pins the guest's SSH host
    key in `~/.config/emu/vm/known_hosts` and shuts the guest down.
  - A run that stopped after the install resumes without IPSW.
  - It takes a VM slot. A second run in the same `vm_dir` is refused.
  - The `.ipsw` may be deleted once `base.bundle` exists, and is downloaded again when needed.
- `emu vm golden provision` clones the base and provisions the clone over ssh as the admin:
  - `chmod 700` on the admin's home;
  - the search domain and proxy settings;
  - ad-hoc signing;
  - the user `agent`, with its own key and simulator device;
  - the host's Xcode and iOS simulator runtime.

  It checks the clone as `agent`, shuts it down and publishes it as `vm_dir/golden-<time>-<digest>.bundle`, deleting
  older goldens. It does nothing when a golden of the same scripts, agent key, Xcode and runtime exists. It takes a VM
  slot.
- `emu vm doctor` verifies that:
  - vm-pf is installed root-owned and matches this emu binary;
  - sudo allows exactly its four commands;
  - `emu-vm` carries the virtualization entitlement;
  - the newest golden in `vm_dir` is present and not running, and its base is not running.

  It shows whether vm-pf's rules are loaded. In a throwaway clone (it takes a VM slot) it checks that:
  - `agent` cannot list the admin's home;
  - `scutil --dns` shows no inherited search domain;
  - `agent` is neither staff-primary nor admin;
  - the proxy and ad-hoc signing variables are set;
  - `agent`'s simulator device exists;
  - loginwindow logs `agent` in to the desktop;
  - the guest's pf filter (inbound only from the host) is loaded;
  - on a golden that allows [UI tests](#ui-tests), macOS still allows them and the display is kept awake;
  - `testmanagerd` comes up in that desktop session within 60 seconds ([macOS tests](#macos-tests)).

  It checks the Linux golden too ([The proxy VM](reference/linux-vm-route.md#the-proxy-vm)).

A session's traffic, key forwarder and MCP gateway go through the instance's
[proxy VM](reference/linux-vm-route.md#the-proxy-vm), cloned from the Linux golden. Golden provisioning reaches npm and
PyPI through it too, so make the Linux golden before `emu vm golden provision`.

### Setting up the base image

`emu vm golden create` makes the guest's admin account with no window and nothing to type when all of these hold:

- the host runs macOS 27 or newer;
- IPSW is macOS 27 or newer;
- `emu-vm` was built with the macOS 27 SDK (Xcode 27). `emu-vm can-provision` prints `yes`, or `no:` and the reason. The
  `emu-vm` in the v0.6.1 tarball and earlier was built without it, unlike that of later releases. With one of those,
  [build from source](install.md#building-from-source) with Xcode 27.

macOS then makes the account `admin` on first boot, with Remote Login on and a random password. emu reads the guest's
host key from the VM's disk and pins it before it logs in with that password to run `admin-setup.sh`. The script gives
the account emu's key and passwordless sudo and replaces the password with one nobody keeps. The first password is in no
file, log or command line on the host.

Otherwise emu says why and boots the image in a window for one manual step. Finish Setup Assistant, turn Remote Login
on and run `admin-setup.sh` in the guest's Terminal with the command emu prints. The script asks once for the password
you typed in Setup Assistant and reports the host key emu pins. `emu vm golden create --manual` chooses this step.

The manual step can be interrupted: run `emu vm golden create` again. Before `admin-setup.sh` replaces the password, it
waits up to 30 seconds for emu to keep the account's name and the guest's host key with the installed image. So if the
password was already replaced, the new run finishes over ssh and asks you for nothing. It boots the window again, and
you leave it alone. If the password was not replaced, emu prints the manual step again. If emu cannot reach the guest
or cannot read what it kept, it says which directory to delete before you start again.

The automatic setup runs on a clone of the installed macOS. If it fails (for example the guest does not answer ssh
within 10 minutes), the install is kept: run the command again without IPSW, or with `--manual`. Once the manual step
has started, later runs resume it.

### Disk space and time

- `emu vm golden create` downloads the restore image and reserves 60 GiB for the base image.
- `emu vm golden provision` needs room for the new golden on top. A re-provision holds the old golden, the base and the
  new one at once.
- `--min-free` (10 GiB) must stay free beyond that.

Expect tens of GiB per image and a long first run.

Until a golden exists, `emu run` on an Apple-looking repo refuses before it starts the proxy and names
`emu run --force-linux`.

### Required settings and pre-run checks

These global policy keys are required:

- `mem`: at least 4g, the least a macOS guest boots with. `--mem` sets it per run.
- `cpus`.

`vm_dir` is the directory of the VM images, `~/.local/share/emu/vm` by default (`~/.local/share/emu-NAME/vm` for an
instance NAME). emu makes the default directory with the first golden. Set the key to keep the images elsewhere: an
absolute APFS directory that you own, mode 700, on a volume that keeps ownership. emu never makes a directory you name.

The images can be rebuilt. To keep the default directory out of Time Machine, run
`tmutil addexclusion ~/.local/share/emu/vm`.

Before each session, `emu run` checks the following, and a failure names `emu vm doctor`:

- the proxy is up;
- `emu-vm` is entitled;
- a golden exists;
- the agent key and the pinned host key exist;
- `sudo -n vm-pf check` answers;
- `vm_dir`'s volume and the state directory's volume have
  [room for the session](reference/resource-limits.md#enforcement) above `--min-free`.

### Protecting `vm_dir`

The golden holds the guest's host key, the agent's login password and the admin's password hash. So `emu run` and
`emu vm doctor` refuse a `vm_dir` that:

- is owned by another account;
- grants anything to group or other (fix: `chmod 700 <vm_dir>`);
- sits on a volume mounted ignoring ownership (fix: turn "Ignore ownership on this volume" off in Finder's Get Info,
  or use another volume).

Bundles emu creates or clones are mode 0700 with 0600 files, and the next run or doctor tightens an older one. Doctor
lists any entry of `vm_dir` owned by another account.

### Simulator runtimes

The golden carries the simulator runtimes in the global key `vm_runtimes`, copied from the host's Xcode runtimes
(`xcrun simctl runtime list`). A bare version means iOS. Prefix a platform name for another:

```toml
vm_runtimes = ["27.2", "watchOS 27.2"]   # iOS 27.2 and watchOS 27.2; platforms iOS, watchOS, tvOS, visionOS
```

- Unset, the golden carries the host's newest ready iOS runtime.
- An iOS runtime is always carried, because the agent's iPhone is made on it. A list naming only `"watchOS 27.2"` adds
  the newest iOS runtime.
- With a watchOS runtime, the golden also has a watch device, `agent-watch`, paired with the agent's iPhone, of the
  newest Apple Watch Series type the runtime accepts. A watch app's build and test destinations need it.
- The host must have each named runtime. For a missing watchOS runtime, `emu vm golden provision` says so, and
  `xcodebuild -downloadPlatform watchOS` installs it.

After changing `vm_runtimes`, run `emu vm golden provision`.

### Tools for an XcodeGen app repo

Every golden carries GNU bash, git-lfs, Node and the agent CLIs, with no policy entry.
A [`vm_tools` entry](reference/policy-file.md#macos-vm-keys) that provides one of the first three replaces it.
A Node of your own must include `npm` in its `bin`, which the agent CLIs install with.

Other tools come from the global `[[vm_tools]]` policy tables. This example pins the tools of an XcodeGen app
repo with a watchOS target, on an Apple Silicon host:

```toml
vm_runtimes = ["27.2", "watchOS 27.2"]   # the watch app's build and test destinations need the watchOS runtime

[[vm_tools]]                  # XcodeGen generates the .xcodeproj from project.yml
name = "xcodegen"
version = "2.49.0"
url = "https://github.com/yonaskolb/XcodeGen/releases/download/2.49.0/xcodegen.zip"
sha256 = "ae5598b33a19ad1e23e775d6648f97375c3529c970905f489358a21055b65e53"
bin = ["xcodegen/bin/xcodegen"]

[[vm_tools]]
name = "swiftlint"
version = "0.65.1"
url = "https://github.com/realm/SwiftLint/releases/download/0.65.1/portable_swiftlint.zip"
sha256 = "c1e429b0599cf1b516f369a2d9ec04eaf0e436f3c12b637df8851fa52ff694d0"
bin = ["swiftlint"]

[[vm_tools]]                  # unused-code report; runs on the generated project
name = "periphery"
version = "3.8.0"
url = "https://github.com/peripheryapp/periphery/releases/download/3.8.0/periphery-3.8.0.zip"
sha256 = "07d4e286e31dd79164df39097e0b59f533c94badbe18158464a455ea88a166d7"
bin = ["periphery"]
check = ["version"]           # periphery prints its version with the version subcommand

[[vm_tools]]                  # a bare executable: bin names its one command
name = "yq"
version = "4.54.3"
url = "https://github.com/mikefarah/yq/releases/download/v4.54.3/yq_darwin_arm64"
sha256 = "a2aebb93b5bdcb61bb76f630e42a0ef6a3ee10842a6516cd7b9e4080786ec593"
bin = ["yq"]

[[vm_tools]]
name = "just"
version = "1.59.0"
url = "https://github.com/casey/just/releases/download/1.59.0/just-1.59.0-aarch64-apple-darwin.tar.gz"
sha256 = "6574cea774ed4cae12e24b6aa11857de33e80dab4667cf628fd5840df96a2a9d"
bin = ["just"]

[[vm_tools]]                  # a standalone CPython; the guest's python3 for the pip entry below
name = "python"
version = "3.15.2"
url = "https://github.com/astral-sh/python-build-standalone/releases/download/20261201/cpython-3.15.2%2B20261201-aarch64-apple-darwin-install_only.tar.gz"
sha256 = "f29fe3f13c4f939806e1c28bf3da86068b91c93f5dc9c27811cda8371d43f354"
bin = ["python/bin/python3"]

[[vm_tools]]                  # pip: an exact version from PyPI, no install script
name = "semgrep"
version = "1.188.0"
kind = "pip"
bin = ["semgrep"]
```

`check` defaults to `["--version"]`, and the golden's manifest records each reported version. Pins are exact: to bump
one, edit its table and run `emu vm golden provision`.

### Free-space floor

`emu vm golden create` and `provision` refuse to start unless `vm_dir`'s volume has 10 GiB (the `--min-free` default)
free beyond the new bundle. The new bundle needs the newest golden's size, or 60 GiB when there is no golden or for a
base image.

The provisioning guest, `golden create`'s first boot and `emu vm doctor`'s throwaway clone run with the same floor.
Below it, `emu-vm` stops the VM and provision deletes its scratch bundle.

### Leftover scratch bundles

A provision, `emu vm doctor`, verify or `emu vm open` run that is killed outright (`SIGKILL`, a reboot) leaves its
scratch bundle behind: `vm_dir/provision-PID.bundle`, `doctor-PID.bundle`, `verify-PID.bundle` or `open-PID.bundle`. A
provision's grows toward the size of a golden.

- `emu vm golden ls` lists them last, marking one `stray` once the process in its name is gone and its VM's lock is
  free.
- `emu ls` names their paths among the VM route's other storage.
- `emu reap` deletes every stray bundle, as do the next `emu vm golden provision` and `emu vm doctor` before they
  start. A bundle whose process runs, or whose VM holds its lock, stays.

### Verify runs

`emu import` and `emu verify` run a repo's `verify` command in a throwaway clone of the newest golden. See
[Verifying imported branches](reference/verify.md#verifying-imported-branches) for its network, slot, time limits and
failures.

### Opening a VM by hand

```sh
emu vm open [--allow-host HOST]... [--admin] [--share DIR] [--mem SIZE] [--cpus N]
```

`emu vm open` boots a throwaway clone of the newest golden in a window, so you can test by hand, for example an
installer. It holds no repo, workspace, provider key or MCP server, and nothing is exported from it. It returns when the
VM ends, and the clone is always deleted.

To end it, close the window, press ^C in the terminal or shut the guest down. It also ends at the `--timeout` default
(8 hours of the Mac being awake, or `timeout` in the policy) and below the `--min-free` floor. Restarting the guest ends it too: the VM loses
its connection to the proxy, and emu stops it about a minute later.

It needs a desktop session on the Mac, so it does not work from an ssh login. It takes one of the two macOS VM slots and
is refused while both are taken. `--mem` and `--cpus` default to the policy's global keys.

**Network.** The VM reaches it as a `dev` session of the `shell` tool does: HTTPS to the dev allowlist, through emu's
proxy, which the golden's system proxy settings point at. GitHub is not on that list; `--allow-host github.com` adds it
for the run. An app that ignores the system proxy stays offline. `--allow-host HOST` also allows HOST, for this run
only. It takes what a `[repo]` table's `allow_dev` takes, and may be repeated. `emu denied --all` lists what the proxy
refused.

**Administrator.** The desktop user `agent` is not an administrator, and its password is random and kept by nobody. So
an installer that asks for an administrator fails, and a locked screen stays locked. `--admin` makes `agent` an
administrator of this clone with a new random password, which emu prints on your terminal. Without the flag nothing
changes in the guest.

**Files.** `--share DIR` lets the VM read one directory of your Mac, in `/Volumes/My Shared Files`. The VM cannot write
to it. emu resolves symlinks, refuses a `.git` directory or a path inside one, and warns when the directory holds a name
on the `home_seed` deny list, such as `.ssh`.

### Ports

emu's proxy runs in the [proxy VM](reference/linux-vm-route.md#the-proxy-vm) and listens on no port of your Mac, so
there is nothing to move when a local port is taken. Its listeners are listed in
[The proxy VM's ports](reference/allowlist.md#the-proxy-vms-ports).

### Isolation layers

| Layer | What it does |
|---|---|
| VM | Hides the host from the agent and limits what outlives a session. |
| Guest user | Runs the agent as an unprivileged user. |
| Egress | Limits outbound network traffic to the session's proxy. |
| Caps | `emu-vm` stops the VM at the `--timeout` deadline (plus an export grace; time the Mac sleeps does not count), below `--min-free`, and when `emu run` dies; `--mem` and `--cpus` size the VM. |
| Slots | At most two VMs run at once (Virtualization.framework's limit), sessions, verify runs and `emu vm open`, across every emu instance on the host. A third session is refused, naming both holders; `emu run --wait` queues it. A verify run is not run, and `emu vm open` is refused. The same holds when the VM would pass the memory budget of all VMs, [`vm_mem`](reference/linux-vm-route.md#slots-and-the-memory-cap), and while the host's [memory pressure](reference/linux-vm-route.md#memory-pressure) is critical. |
| Signing | Builds sign ad hoc, without a team, and the session has no access to Apple's developer portal. |

#### VM

The agent sees no host path, user, Keychain or process. The guest is deleted after its export, so no process the agent
starts outlives the session. Files it writes in its home do
([What persists in HOME](security.md#what-persists-in-home)).

emu makes sure it talks to the right VM:

- It pushes the workspace only to an address that the Mac's neighbour (ARP) table maps to the network interface it
  gave this VM. A DHCP lease is not trusted: every clone has the same host key, and a lease names whatever MAC address
  its client declared.
- Before it opens the tunnel or sends anything, emu checks a per-boot identity: 32 random bytes given only to this VM
  on a read-only share. The guest's root mounts the share and reads them back over ssh. Another answer, or none within
  60 seconds, is refused.
- In the same command, the guest's root sets the clock and replaces the clone's host key with a fresh one, which emu
  pins. Every later ssh of the session (tunnel, push, tool, export) must present it, so a VM that takes over the
  address receives nothing.

#### Guest user

`agent` is neither admin nor staff-primary and cannot list the admin's home. The tools (`vm_tools` and the agent CLIs)
are root-owned in the golden.

Provisioning never runs package code as root:

- npm and pip resolve, fetch and run any install script as a separate unprivileged account, `_emu-build`.
- Install scripts are off unless a `vm_tools` entry sets `install_scripts`.
- The agent CLIs come from `image/clis`' lockfile, like the container image's.

loginwindow logs `agent` in to the guest's desktop at boot ([macOS tests](#macos-tests)). sshd accepts public keys
only, from root-owned key files the agent cannot change.

The admin's password is random and kept by nobody. The Setup Assistant account holds the guest's SecureToken, so root
cannot reset its password without the old one, and `admin-setup.sh` replaces it during `emu vm golden create`. A kept
password plus the admin's `NOPASSWD` sudo rule would put guest root one local `su` away.

So `emu vm golden provision` and `emu vm doctor` fail a golden whose admin kept the password, marked by
`/etc/emu/admin-password-kept`. To fix it, delete `base.bundle` in `vm_dir` and run `emu vm golden create` again.

#### Egress

The session's only way out is an `ssh -R` tunnel to its VM slot's proxy listener for its `--net` profile. On `dev` it
also has a tunnel to the Go module proxy.

Each of the two VM slots has its own listeners, so the proxy tells the two VMs apart. A repo's own `allow_llm` or
`allow_dev` hosts ([Hosts for one repo](reference/allowlist.md#hosts-for-one-repo)) apply on its slot's listeners only,
before its tunnel opens. The other slot's VM does not reach them, and a session that takes the slot after a killed one
never gets them.

A verify run's way out is described in [Verifying imported branches](reference/verify.md#verifying-imported-branches).

`emu vm golden provision`'s guest gets the same kind of tunnel to install npm and pip packages, opened once its pf
filter is loaded: to the `dev` listener of a shell session and to emu's registry proxy. It
gets no GitHub: a package with a git dependency there, or an install script that downloads from it, fails.

The vm-pf anchor blocks every other packet from the VMs' subnet, the host's own services included. It is loaded only
while a macOS VM of emu's runs (sessions, verify runs, provisioning and doctor's clone). Otherwise, and while only Linux
VMs run, it affects no other VM on the host's shared network.

The anchor does not see traffic between two guests (layer 2 on the bridge). Each guest's own pf filter covers that:

- `emu vm golden provision` writes /etc/emu/guest-pf.conf and a LaunchDaemon that loads it at every boot.
- The filter accepts inbound IPv4 only from the host (192.168.64.1), so only the guest's root can lift it.
- `emu vm doctor` reports whether it is loaded. A golden without it fails until you provision a new one.
- The integration test `TestVMGuestToGuestBlocked` asserts that another guest is refused. It has not yet been run on
  a real host.

While the tool runs, `emu run` checks `vm-pf` every 5 seconds and watches the tunnel. If the rules are gone or the
tunnel exits, it stops the session without an export (exit 125) and says which.

Before the tool starts, a self-check over the guest admin's login (never the agent's) refuses the session unless:

- the guest's pf filter is loaded this boot;
- direct internet, host ssh and DNS fail;
- the proxy works;
- `github.com` is refused on `llm`;
- the Go module proxy answers on `dev` only.

### Interrupted sessions

`emu import` reads the store's export. A session killed before its export leaves its clone in `vm_dir/sessions/`. The
next `emu run` or `emu import` boots it and exports it into the store first, then starts a fresh clone.

If that export fails, the session is refused, naming `emu import` and `emu run --fresh --force`. `--fresh --force`:

- discards the clone and any work in it that was never exported;
- keeps `home.tar` and the logins;
- prints a line naming the clone it deleted.

`emu rm --force` deletes the whole workspace.

While `vm_dir` is missing (its volume is not mounted), emu cannot see such a clone but keeps its record. `emu import`,
`emu run` and `emu clean --home` refuse, `emu gc` keeps the workspace and `emu rm` needs `--force`. Each names `vm_dir`.
Mount the volume, then run the command again.

A session killed while still starting (the first 20 to 30 s, before its workspace was in the guest) leaves a clone with
nothing the store lacks. The next `emu run`, `emu rm`, `emu reap` or `--fresh` deletes it with a note, and `emu import`
reads the store without booting it.

### Listing and cleanup

`emu ls` shows live VM sessions under `running macOS VM sessions:`.

`emu reap` deletes clones whose export was recorded, and unloads the vm-pf rules when no macOS VM of any emu instance on
the host runs. It asks vm-pf (through sudo) only while `$EMU_HOST_STATE/vm/pf.loaded` or vm-pf's token file says the
rules may be loaded, and once a day, so an idle host runs no sudo.

### Goldens from before the per-boot identity

`emu run` and `emu vm doctor` refuse a golden without a `.session-host-key` sidecar and name
`emu vm golden provision`. Then run `emu vm doctor`, which checks that its clone reports the identity it was given and
presents the host key it reported.

## Trying a golden without replacing the current one

`emu vm golden provision` publishes the new golden as the newest and deletes older ones. To try a new Xcode, runtime or
`vm_tools` pin without losing the working golden, build a trial:

```sh
emu vm golden provision --trial xcode-27   # vm_dir/trial-xcode-27.bundle: not the newest, nothing deleted
emu run --golden xcode-27 shell            # this session clones the trial; every other session the newest golden
emu vm golden rm xcode-27                  # delete the trial when done
```

- A trial's NAME is lower-case letters, digits and hyphens.
- Sessions never clone a trial by default, and no provision prunes it.
- A golden built from the same inputs does not stop a trial from being built.
- A second run building the same NAME is refused.
- `--golden` applies to the macOS VM route only. The container route refuses it.
- `emu vm golden rm` also deletes an older golden by bundle name (`golden-<time>-<digest>.bundle`), never the newest
  one. A bundle a VM is running stays.
- `emu vm golden ls` boots nothing. It lists the goldens oldest first (name, publication time in UTC, digest of what
  provisioning put in, state), then trials, [Linux goldens](reference/linux-vm-route.md#linux-guest-image) and
  [scratch bundles](#leftover-scratch-bundles).

## Keeping the guest current

The guest's macOS never updates. `emu vm golden ls` shows each golden's age and macOS build. `emu vm doctor` warns when
the golden is over 60 days old or the host's macOS is newer than the guest's. To upgrade:

1. Delete `base.bundle` in `vm_dir`.
2. Run `emu vm golden create IPSW` with a newer restore image. It pins the new host key and records the new build.
3. Run `emu vm golden provision`. It builds a new golden and deletes the old one.

`golden create` downloads an IPSW URL over https only (redirects included) and checks no digest. Apple's CDN sends an
`x-amz-meta-digest-sha256` header (seen for 27.3.1), from the same server as the file, so it can detect corruption and
not a compromised server.

### Package dependencies

Only the top version of a `vm_tools` npm or pip package is pinned. Its dependencies are resolved again at each
provision.

Before publishing, `emu vm golden provision` prints each package's dependency lines that changed against the previous
golden (`- there`, `+ now`). Read them before you run sessions on the new golden.

A golden without recorded dependency trees ran these installs as root with open outbound network access and must be
replaced: run `emu vm golden provision` once.

### Provisioning output

`emu vm golden provision` shows one status line: the step, and how long it and the run have taken. The steps' own output
goes to `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600, directory 700), one file per run, keeping the newest
five.

When a step fails, emu prints its last 40 output lines, the log's path and the error. The VM process's output and emu's
own progress lines print as usual.

## macOS tests

`xcodebuild test` with a macOS destination needs `testmanagerd`, which launchd runs only in a desktop (Aqua) login
session. The agent's ssh login is a Background session. Without a desktop login in the guest, the test step fails after
a successful build:

"Failed to establish communication with the test runner ... The connection to service named
com.apple.testmanagerd.control was invalidated: Connection init failed at lookup with error 3 - No such process."

iOS Simulator tests never need it.

### How the golden handles it

The golden logs `agent` in to its desktop at every boot. Provisioning (`provision.sh agent-login`):

- sets a random password on the account that nobody keeps;
- writes it to `/etc/kcpassword` (root-only, mode 600);
- names `agent` as loginwindow's `autoLoginUser`.

So `xcodebuild test -destination platform=macOS` runs package tests and app-hosted unit tests with no change to the
repo. `emu vm doctor` checks the setting and, in its booted clone, that `testmanagerd` is in the agent's desktop
session.

### UI tests

A macOS UI test bundle (XCUITest) needs one thing more: macOS's permission to automate the desktop. Without it, the
test fails before it starts: "Timed out while enabling automation mode." An administrator gives the permission once, on
the guest's own desktop. A session cannot: `agent` is no administrator, and nobody keeps the admin's password. So you
choose it when you make the base image:

```sh
emu vm golden create --ui-automation on IPSW
emu vm golden provision
emu vm doctor
```

- This is off by default. An existing base cannot be changed: delete `base.bundle` in `vm_dir` first. The new base stops
  the current golden from working until `provision` has published the next one.
- Where emu [sets the image up by itself](#setting-up-the-base-image), no window opens and you type nothing. macOS logs
  the new admin in to the desktop and takes that login as the administrator's approval. Before the image is published,
  emu ends the automatic login and deletes the password macOS stored for it.
- macOS counts the login for a few minutes only. After a slow start it can ask instead, and `golden create` then fails
  with the installed macOS kept: run it again, or with `--manual`.
- In the manual step, `admin-setup.sh` opens macOS's dialog, which you approve with the admin's password. If none
  appears, it prints the command to run instead.
- Every golden made from that base allows UI tests. Its display is also kept awake: otherwise the desktop locks after a
  while without input, and a UI test cannot activate its app.
- After a base that allows UI tests, `golden create` refuses to start until you give `--ui-automation on` or `off`, so
  an upgrade does not drop the choice unnoticed.
- The choice covers every repo that uses the golden. [What it lets a session do](security.md#macos-ui-tests).

Seen on macOS 27.3.1 (26C91) with Xcode 27.3: a test that launches an app and clicks a button passes, at once and after
30 minutes without input. `vm/host/proof/ui-automation` holds that test. An app that needs a provisioning profile to
build or launch still needs one here.

### Older goldens

A golden provisioned without this login needs `emu vm golden provision`, then `emu vm doctor`.

Until then, test bundles without a host app run without `testmanagerd`: `swift test` for a package, or
`xcodebuild build-for-testing` then `xcrun xctest <path>/<Name>.xctest`. App-hosted tests (`TEST_HOST`) need the desktop
session.

### What the desktop session changes

- Nothing reaches it from outside the guest. `emu-vm` shows a VM's display only for `emu vm golden create`'s manual
  step and [`emu vm open`](#opening-a-vm-by-hand), never for a session, and the session's only connections are emu's ssh
  logins as `agent`.
- It runs as `agent` and gives the agent's processes the desktop's services (WindowServer, LaunchServices,
  `testmanagerd`), not access to another account.
- The agent cannot read `/etc/kcpassword`. Its encoding is reversible, so root and the admin can recover the password,
  which unlocks only the agent's own account.
- Every session is the agent's first desktop login, so macOS starts its full desktop and first-login work. In a 6 GiB
  VM without the next step, the guest ran 568 processes instead of 235 and compressed 782 MiB after a test run.
- Provisioning marks the first-login Setup Assistant screens as seen (`~/.skipbuddy` and the
  `com.apple.SetupAssistant` keys macOS 27.2.1 records). So no session should leave that window open; this has not yet
  been seen in a VM.
