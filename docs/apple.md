# Apple-platform route (macOS/iOS/watchOS Swift)

Linux containers can't build for Apple platforms, so emu runs Apple-platform repos in a **per-session macOS virtual
machine (VM)** instead. You use the same commands as for any other repo: `emu run claude <repo>`, `emu import <repo>`,
`emu ls`, `emu rm`, and so on.

emu picks this route automatically when the repo tracks one of these files, at most two path levels deep:

- `Package.swift`
- `*.xcodeproj` or `*.xcworkspace`
- an XcodeGen `project.yml` (one with a top-level `name:` or `targets:`; other tools' `project.yml` files do not match)

`emu run --force-linux` sends such a repo to the Linux container instead.

The design is in [design/vm-driver.md](design/vm-driver.md), and the decisions are in [DECISIONS.md](../DECISIONS.md).

## The macOS VM route

This section covers how a VM session works, how to set the route up, and what it costs in disk and time.

### How a session works

emu keeps a prepared macOS disk image, the **golden image** (or just "golden"), in `vm_dir`. Each session:

1. clones the newest golden;
2. boots the clone with `emu-vm`, a tool installed beside `emu` that uses Apple's Virtualization.framework;
3. connects to the guest over ssh as its unprivileged user `agent`.

Between sessions, the clone is deleted and the workspace lives in a host store, `$EMU_STATE/vm/ws/<slug>/`. The store
holds the export bundle, `repo.tar`, `home.tar` and the last status probe.

`home.tar` leaves out:

- `~/Library`;
- the workspace;
- emu's own files;
- the Photos library macOS generates in `~/Pictures` (always);
- the directories listed in the policy key `home_exclude` (none by default; see
  [policy file](reference/policy-file.md)).

### Setup

```sh
emu vm install               # once, needs sudo: the root-owned pf helper vm-pf and the sudoers rule for its four commands (`up`, `down`, `check`, and the read-only `neighbours`)
emu vm golden linux          # the Linux golden the proxy VM clones: sessions leave through it
emu vm golden create [IPSW]  # the base image in vm_dir; no typing on macOS 27, else one manual Setup Assistant step
emu vm golden provision      # provision a clone of the base and publish it as the golden sessions clone
emu vm doctor                # check vm-pf, its sudoers rule, emu-vm's entitlement and the golden (boots a throwaway clone)
```

`vm-pf` is a small helper that loads the packet filter (`pf`) rules for the VMs' network.

What each step does:

- **`emu vm install`** installs `/usr/local/libexec/emu-vm/vm-pf`, root-owned, and `/etc/sudoers.d/emu-vm`, which lets
  you run exactly `vm-pf up`, `down`, `check` and `neighbours` as root without a password. Run it again after an emu
  update changes `vm-pf`. vm-pf loads its pf rules only while a macOS VM of emu's runs; installing loads none. Linux
  VMs, the proxy VM included, have no network device and need no `vm-pf`.
- **`emu vm golden create [IPSW]`** makes the base image `vm_dir/base.bundle`. It installs macOS from IPSW, a restore
  image file or an https URL downloaded into `vm_dir/ipsw` (`emu-vm ipsw-url` prints the newest), then sets up its admin
  account, by itself where it can ([Setting up the base image](#setting-up-the-base-image)). It pins the guest's SSH
  host key in `~/.config/emu/vm/known_hosts` and shuts the guest down. A run that stopped after the install resumes
  without IPSW. It takes a VM slot. One run works in a `vm_dir` at a time: a second is refused. The `.ipsw` in
  `vm_dir/ipsw` may be deleted once `base.bundle` exists, and is downloaded again when needed.
- **`emu vm golden provision`** clones the base, boots the clone and provisions it over ssh as the admin: `chmod 700`
  on the admin's home, the search domain and proxy settings, ad-hoc signing, the unprivileged user `agent` with its
  own key and simulator device, and the host's Xcode and iOS simulator runtime. It then checks the clone as `agent`,
  shuts it down and publishes it as `vm_dir/golden-<time>-<digest>.bundle`, deleting the older goldens. Nothing
  happens when a golden of the same scripts, agent key, Xcode and runtime exists. It takes a VM slot.
- **`emu vm doctor`** verifies that vm-pf is installed root-owned and matches this emu binary, that sudo allows exactly
  its four commands, shows whether its pf rules are loaded, and checks that `emu-vm` beside `emu` carries the
  virtualization entitlement. It then checks the newest golden in `vm_dir`: present, not running, and its base not
  running. In a throwaway clone booted for the purpose (it takes a VM slot) it checks that `agent` cannot list the
  admin's home, `scutil --dns` shows no inherited search domain, `agent` is neither staff-primary nor admin, the proxy
  and ad-hoc signing variables are set, `agent`'s simulator device exists, loginwindow logs `agent` in to the desktop,
  the guest's own pf filter (inbound only from the host) is loaded, and `testmanagerd` comes up in that desktop session
  within 60 seconds ([macOS tests](#macos-tests)). It checks the Linux golden too
  ([The proxy VM](reference/linux-vm-route.md#the-proxy-vm)).

A session's traffic, its key forwarder and its MCP gateway go through the instance's proxy VM, a small Linux VM cloned
from the Linux golden that the first session boots (see [The proxy VM](reference/linux-vm-route.md#the-proxy-vm)).
Golden provisioning reaches npm and PyPI through it too, so make the Linux golden before `emu vm golden provision`.

### Setting up the base image

`emu vm golden create` needs an admin account in the new macOS that emu can log in to. It makes one with no window and
nothing to type when all of these hold:

- the host runs macOS 27 or newer;
- IPSW is macOS 27 or newer;
- `emu-vm` was built with the macOS 27 SDK (Xcode 27). `emu-vm can-provision` prints `yes`, or `no:` and the reason. The
  release tarball is built on GitHub's `macos-latest` runner, whose newest SDK was macOS 26.5 in December 2026, so its
  `emu-vm` says no: [build emu from source](install.md#building-from-source) with Xcode 27 to get this.

macOS then makes the account `admin` on its first boot, with Remote Login on and a random password. emu reads the
guest's host key from the VM's own disk and pins it, and only then logs in with that password to run `admin-setup.sh`.
The script gives the account emu's key and passwordless sudo and replaces the password with one nobody keeps. The first
password is in no file, log or command line on the host.

Otherwise emu says why and boots the image in a window for one manual step. You finish Setup Assistant, turn Remote
Login on and run `admin-setup.sh` in the guest's Terminal, with the command emu prints. The script does the same, asks
once for the password you typed in Setup Assistant, and reports the host key emu pins. `emu vm golden create --manual`
chooses this step where emu could do without it.

The automatic setup runs on a clone of the installed macOS. When it fails, for example because the guest does not answer
ssh within 10 minutes, the install is kept: run the command again without IPSW, or with `--manual`. Once the manual step
has started, later runs resume it.

### Disk space and time

The route needs real disk space and time before the first session:

- `emu vm golden create` downloads the macOS restore image (IPSW) and builds a base image. It reserves 60 GiB for the
  base image.
- `emu vm golden provision` then needs room for the new golden on top. A re-provision holds the old golden, the base
  and the new one at once.
- `--min-free` (10 GiB) must stay free beyond that.

Expect tens of GiB per image. The first run is long: the download, the install and the provisioning, plus the
[manual Setup Assistant step](#setting-up-the-base-image) where emu cannot do without it.

Until a golden exists, `emu run` on an Apple-looking repo refuses before it starts the proxy. It names
`emu run --force-linux`, which runs the repo in the Linux container with none of this setup.

### Required settings and pre-run checks

The VMs have no default size. These global keys in the policy file are required:

- `vm_dir`: an absolute APFS directory that you own, mode 700, on a volume that keeps ownership.
- `mem`: at least 4g, the least a macOS guest boots with. Less is refused. `--mem` sets it per run.
- `cpus`.

Before each session, `emu run` checks that:

- the proxy is up;
- `emu-vm` is entitled;
- a golden exists;
- the agent key and the pinned host key exist;
- `sudo -n vm-pf check` answers;
- `--min-free` holds on `vm_dir`'s volume and on the state directory's volume.

When a check fails, it names `emu vm doctor`.

### Protecting `vm_dir`

The golden image holds the guest's host key, the agent's login password and the admin's password hash. So `emu run`
and `emu vm doctor` refuse a `vm_dir` that:

- is owned by another account;
- grants anything to group or other (fix: `chmod 700 <vm_dir>`);
- sits on a volume mounted ignoring ownership (fix: turn "Ignore ownership on this volume" off in Finder's Get Info,
  or use another volume).

Every bundle emu creates or clones is mode 0700 with 0600 files. The next run or doctor tightens an older bundle.
Doctor also lists any entry of `vm_dir` owned by another account.

### Simulator runtimes

The golden carries the simulator runtimes listed in the global key `vm_runtimes`. They are copied from the host's
Xcode runtimes (`xcrun simctl runtime list`). A bare version means an iOS runtime. Put a platform name in front to
select another platform:

```toml
vm_runtimes = ["27.2", "watchOS 27.2"]   # iOS 27.2 and watchOS 27.2; platforms iOS, watchOS, tvOS, visionOS
```

How the list is used:

- Unset, the golden carries the host's newest ready iOS runtime.
- An iOS runtime is always carried, because the agent's iPhone is made on it. A list naming only `"watchOS 27.2"`
  adds the newest iOS runtime to it.
- With a watchOS runtime, the golden also has a watch device, `agent-watch`, paired with the agent's iPhone. It uses
  the newest Apple Watch Series type the runtime accepts. A watch app's build and test destinations need it.
- The host must have each named runtime installed. If it has no watchOS runtime, `emu vm golden provision` says so,
  and `xcodebuild -downloadPlatform watchOS` installs it.

After changing `vm_runtimes`, run `emu vm golden provision` to publish a golden with them.

### Tools for an XcodeGen app repo

The golden's tools come from the global `[[vm_tools]]` tables in the policy file. An app repo that generates its Xcode
project with XcodeGen and lints it needs these. This example pins them for an Apple Silicon host, with a watchOS target:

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

Each entry's `check` defaults to `["--version"]`; the golden's manifest records the version each one reports. Pins are
exact, so to bump one, edit its table and run `emu vm golden provision` again to publish a golden with the new tools.

### Free-space floor

`emu vm golden create` and `emu vm golden provision` refuse to start unless `vm_dir`'s volume has 10 GiB (the
`--min-free` default) free beyond what the new bundle needs. The new bundle needs the newest golden's size, or 60 GiB
when there is no golden or for a base image. A re-provision holds the old golden, the base and the new scratch bundle
at once.

Three VMs then run with that 10 GiB floor: the provisioning guest, `golden create`'s first boot and `emu vm doctor`'s
throwaway clone. Below the floor, `emu-vm` stops the VM and provision deletes its scratch bundle.

### Leftover scratch bundles

A provision, `emu vm doctor` or verify run that is killed outright (`SIGKILL`, a reboot) leaves its scratch bundle
behind: `vm_dir/provision-PID.bundle`, `vm_dir/doctor-PID.bundle` or `vm_dir/verify-PID.bundle`. A provision's bundle
grows toward the size of a golden.

- `emu vm golden ls` lists these bundles last. It marks one `stray` once the process named in the bundle's name is
  gone and its VM's lock is free.
- `emu ls` names their paths among the VM route's other storage.
- `emu reap` deletes every stray bundle, and so do the next `emu vm golden provision` and `emu vm doctor` before they
  start. A bundle whose process runs, or whose VM still holds its lock, stays.

### Verify runs

A repo's `verify` command runs on this route too (see
[Verifying imported branches](reference/verify.md#verifying-imported-branches)). `emu import` and `emu verify` boot a
fresh clone of the newest golden for each run, `vm_dir/verify-PID.bundle`, run the command there as `agent`, and stop
and delete the clone when it ends, however it ends.

- The run takes a VM slot. With both slots in use it is not run and says so, naming the holders; `emu import` never
  waits for one. It counts against `machine_cap` while it runs.
- Its tunnel forwards only the guest's `127.0.0.1:3131`, to emu's registry proxy (see [Egress](#egress)), unless the
  repo's policy sets `verify_allow`: then it also forwards the guest's `127.0.0.1:3128` to the slot's verify listener,
  which lets through those hosts and nothing else. The self-check before the command checks that a host off
  the list (`github.com`, unless listed) is refused there.
- The command has 30 minutes from its start, or the repo's `verify_timeout` (5 minutes to 4 hours). The boot before
  it has its own limit of 15 minutes, which the setting does not change.
- The base commit's run boots its own clone, once per base commit; its result is cached as on the container route.
- `xcodebuild` writes an `.xcresult` bundle, and `verify_report` reads JUnit only. Have the command convert it (see
  [Comparing with the base's report](reference/verify.md#comparing-with-the-bases-report)).
- SwiftPM, CocoaPods and Carthage dependencies come from git hosts, which the run can't reach unless `verify_allow`
  lists them. Vendor them, or keep them in the checkout with `include`.

Design: D-191 ([DECISIONS.md](../DECISIONS.md)).

### Ports

The proxy listens on these local ports:

- `127.0.0.1:3132`-`3149` and `3152`-`3169`: one listener per VM slot, profile, tool and key state, the first range for
  slot 0 and the second for slot 1. The sessions' tunnels reach them here.
- `127.0.0.1:3170` and `3171`: one verify listener per VM slot, for a verify run whose repo sets `verify_allow`.
- `127.0.0.1:3130`: the `keys` listener. The host key forwarder sends its traffic out through it
  (see [Customising the allowlist](reference/allowlist.md)).
- `127.0.0.1:3150`: emu's Go module proxy. A `dev` session's tunnel forwards the guest's `127.0.0.1:3131` to it, as
  its `GOPROXY`. A verify run's tunnel forwards that port and, with `verify_allow`, its slot's verify listener.

If those ports clash with something on your Mac, set `EMU_PORT_BASE=N` in `emu`'s environment. It moves them all by
N-3128.

### Isolation layers

| Layer | What it does |
|---|---|
| VM | Hides the host from the agent and limits what outlives a session. |
| Guest user | Runs the agent as an unprivileged user. |
| Egress | Limits outbound network traffic to the session's proxy. |
| Caps | `emu-vm` stops the VM at the `--timeout` deadline (plus an export grace) and below `--min-free`, and when `emu run` dies; `--mem` and `--cpus` size the VM. |
| Slots | At most two VMs run at once (Virtualization.framework's limit), sessions and verify runs alike, counted across every emu instance on the host. A third session is refused, naming both holders; `emu run --wait` queues it until either slot frees. A verify run is not run. |
| Signing | Builds sign ad hoc, without a team, and the session has no access to Apple's developer portal. |

The first three layers are described below.

#### VM

The agent sees no host path, user, Keychain or process. The guest is a clone of the golden and is deleted after its
export, so no process the agent starts outlives the session.

Files the agent writes in its home do outlive it. They go into the store's `home.tar`, and the next session of the
repo starts with them (see [What persists in HOME](concepts.md#what-persists-in-home)).

emu makes sure it talks to the right VM:

- It pushes the workspace only to an address that the Mac's neighbour (ARP) table maps to the network interface it
  gave this VM. It does not trust a DHCP lease for this: every clone has the same host key, and a lease names whatever
  MAC address its client declared.
- Before it opens the tunnel or sends anything, emu checks a per-boot identity: 32 random bytes it gives only this VM,
  on a read-only share. The guest's root mounts the share and reads the bytes back to emu over ssh. A guest that
  answers with another identity, or with none within 60 seconds, is refused.
- In the same command, the guest's root replaces the clone's host key with a fresh one and prints it after the
  identity. emu pins that key. Every later ssh of the session (tunnel, push, tool, export) must present it, so a VM
  that takes over the address after the check fails host-key verification and receives nothing.

#### Guest user

`agent` is neither admin nor staff-primary, and cannot list the admin's home. The tools (`vm_tools` and the agent
CLIs) are root-owned in the golden.

Provisioning never runs package code as root:

- npm and pip resolve and fetch packages, and run any install script, as a separate unprivileged account,
  `_emu-build`.
- Install scripts are off unless a `vm_tools` entry sets `install_scripts`.
- The agent CLIs come from `image/clis`' lockfile, like the container image's.

loginwindow logs `agent` in to the guest's desktop at boot (see [macOS tests](#macos-tests)).

sshd accepts public keys only, from root-owned key files the agent cannot change. The admin account's password is a
random one nobody keeps.

The Setup Assistant's account holds the guest's SecureToken. Root cannot reset that account's password without the
old one, so `admin-setup.sh` replaces it during `emu vm golden create`, given the old one by emu or, in the manual step,
by you. If the admin kept that password, it plus the admin's `NOPASSWD` sudo rule would put guest root one local
`su` away, whatever sshd accepts.

So a golden whose admin kept the password fails `emu vm golden provision` and `emu vm doctor`. Such a golden is marked
by `/etc/emu/admin-password-kept`: a base image whose password `admin-setup.sh` did not replace. To fix it, delete
`base.bundle` in `vm_dir` and run `emu vm golden create` again.

#### Egress

The session's only way out is an `ssh -R` tunnel to its VM slot's proxy listener for its `--net` profile. On `dev`,
it also has a tunnel to the Go module proxy.

Each of the two VM slots has its own listeners, so the proxy tells the two VMs that may run at once apart. A session
whose repo has its own `allow_llm` or `allow_dev` ([Hosts for one repo](reference/allowlist.md#hosts-for-one-repo))
gets them on its slot's listeners only, before its tunnel opens. Another repo's VM in the other slot does not reach
them, and a session that takes the slot after a killed one never gets the killed session's hosts.

A verify run's only way out is a tunnel to emu's registry proxy (the Go module proxy's port). Nothing answers at the
guest's proxy port. Its self-check, over the guest admin's login, requires the guest's pf filter, a failed direct
connection, host ssh, DNS and proxy port, and an answering registry proxy. When the repo's policy sets `verify_allow`,
the guest's proxy port leads to its slot's verify listener, which allows those hosts alone, and the self-check requires
a host off the list to be refused there instead.

When `emu vm golden provision`'s guest installs npm or pip packages, it gets the same kind of tunnel, opened once the
guest's own pf filter is loaded. The tunnel goes to the `dev` listener of a shell session and to emu's registry proxy,
through which its npm and pip reach npm and PyPI.

The vm-pf anchor blocks every other packet from the VMs' subnet, the host's own services included. It is loaded only
while a macOS VM of emu's runs (sessions, verify runs, `emu vm golden provision` and `emu vm doctor`'s throwaway clone).
Until then, and while only Linux VMs run, it affects no other VM on the host's shared network.

The anchor does not see traffic between two guests, which crosses the bridge at layer 2. Each guest's own pf filter
covers that:

- `emu vm golden provision` writes /etc/emu/guest-pf.conf and a LaunchDaemon that loads it at every boot.
- The filter accepts inbound IPv4 only from the host (192.168.64.1), so only the guest's root can lift it.
- `emu vm doctor` reports whether the filter is loaded in its throwaway clone. A golden without the filter fails that
  check until you provision a new one.
- The integration test `TestVMGuestToGuestBlocked` asserts that another guest is refused. It has not yet been run on
  a real host.

While the tool runs, `emu run` checks `vm-pf` every 5 seconds and watches the tunnel. If the rules are gone or the
tunnel exits, it stops the session without an export (exit 125) and says which.

Before the tool starts, a self-check runs over the guest admin's login (never the agent's). It refuses the session
unless:

- the guest's own pf filter is loaded this boot;
- direct internet, host ssh and DNS fail;
- the proxy works;
- `github.com` is refused on `llm`;
- the Go module proxy answers on `dev` only.

Design: D-188, D-191 ([DECISIONS.md](../DECISIONS.md)).

### Interrupted sessions

`emu import` reads the store's export. A session killed before its export leaves its clone in `vm_dir/sessions/`.
The next `emu run` or `emu import` boots that clone and exports it into the store first. The session then starts in a
fresh clone.

If that export fails, the session is refused, naming `emu import` and `emu run --fresh --force`. `--fresh --force`:

- discards the clone and any work in it that was never exported;
- keeps `home.tar` and the logins;
- prints a line naming the clone it deleted.

`emu rm --force` deletes the whole workspace.

A session killed while it was still starting, before its workspace was in the guest (the first 20 to 30 s), leaves a
clone that holds nothing the store lacks. The next `emu run`, `emu rm`, `emu reap` and `--fresh` delete it with a
note, and `emu import` reads the store without booting it.

### Listing and cleanup

`emu ls` shows each live VM session under `running macOS VM sessions:`.

`emu reap` deletes clones whose export was recorded, and unloads the vm-pf rules when no macOS VM of emu's runs. It asks vm-pf
(through sudo) only while `$EMU_HOST_STATE/vm/pf.loaded` or vm-pf's token file says the rules may be loaded, and once a
day. So an idle host runs no sudo. A macOS VM of any emu instance on the host keeps the rules loaded.

### Goldens from before the per-boot identity

A golden without a `.session-host-key` sidecar predates the per-boot identity and host key. `emu run` and
`emu vm doctor` refuse it and name `emu vm golden provision`. That builds a new golden, because the guest scripts are
part of its digest.

Then run `emu vm doctor`. Its throwaway clone checks that the guest reports the identity it was given and presents the
host key it reported.

## Trying a golden without replacing the current one

`emu vm golden provision` publishes the new golden as the newest and deletes the older ones. To experiment (a new
Xcode, runtime or `vm_tools` pin) without losing the working golden, build a trial instead:

```sh
emu vm golden provision --trial xcode-27   # vm_dir/trial-xcode-27.bundle: not the newest, nothing deleted
emu run --golden xcode-27 shell            # this session clones the trial; every other session the newest golden
emu vm golden rm xcode-27                  # delete the trial when done
```

How trials behave:

- A trial's NAME is lower-case letters, digits and hyphens.
- A trial is never the golden that sessions clone by default, and no provision prunes it.
- A golden built from the same inputs does not stop a trial from being built.
- Two runs that build the same NAME do not run together: the second is refused.
- `--golden` applies to the macOS VM route only. The container route refuses it.
- `emu vm golden rm` also deletes an older golden by its bundle name (`golden-<time>-<digest>.bundle`), but never the
  newest one. A bundle a VM is running stays.
- `emu vm golden ls` boots nothing. It lists the goldens oldest first (name, publication time in UTC, the digest of
  what provisioning put in them, and state), then the trials, then the Linux goldens
  ([Linux guest image](reference/linux-vm-route.md#linux-guest-image)), then the scratch bundles
  ([Leftover scratch bundles](#leftover-scratch-bundles)).

## Keeping the guest current

The guest's macOS never updates. `emu vm golden ls` shows each golden's age and macOS build. `emu vm doctor` warns
when the golden is over 60 days old or the host's macOS is newer than the guest's.

To upgrade:

1. Delete `base.bundle` in `vm_dir`.
2. Run `emu vm golden create IPSW` with a newer restore image. It pins the new host key and records the new build.
3. Run `emu vm golden provision`. The host key and the guest's build are part of the golden's digest, so it builds a
   new golden and deletes the old one.

`golden create` downloads an IPSW URL over https only (redirects included). It checks no digest. Apple's CDN sends an
`x-amz-meta-digest-sha256` header for a restore image (seen for 27.3.1). That header comes from the same server as the
file, so it can detect a corrupted download and cannot detect a compromised server.

### Package dependencies

Only the top version of a `vm_tools` npm or pip package is pinned. Its dependencies are resolved again each time a
golden is provisioned.

Before publishing, `emu vm golden provision` prints each package's dependency lines that changed against the previous
golden (`- there`, `+ now`). Read them before you run sessions on the new golden.

A golden without recorded dependency trees ran these installs as root with open outbound network access, and must be
replaced. Run `emu vm golden provision` once; the guest scripts are part of the digest, so it builds a new one.

### Provisioning output

While it runs, `emu vm golden provision` shows one status line: the step, and how long it and the run have taken. It
prints nothing of the steps' own output (pip and npm logs, `simctl` lines).

That output goes to `$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600, directory 700), one file per run. A new
run removes all but the newest five.

When a step fails, emu prints that step's last 40 output lines and the log's path, then the error. The VM process's
output and emu's own progress lines print as usual.

## macOS tests

`xcodebuild test` with a macOS destination needs `testmanagerd`. launchd runs `testmanagerd` only in a desktop (Aqua)
login session. The agent's ssh login is a Background session. So without a desktop login in the guest, the test step
fails after a successful build:

"Failed to establish communication with the test runner ... The connection to service named
com.apple.testmanagerd.control was invalidated: Connection init failed at lookup with error 3 - No such process."

iOS Simulator tests never need it.

### How the golden handles it

The golden logs `agent` in to its desktop at every boot. Provisioning (`provision.sh agent-login`):

- sets a random password on the account that nobody keeps;
- writes it to `/etc/kcpassword` (root-only, mode 600);
- names `agent` as loginwindow's `autoLoginUser`.

The session's ssh commands reach that desktop session's `testmanagerd`. So `xcodebuild test -destination
platform=macOS` runs package tests and unit tests hosted in an app, with no change to the repo. `emu vm doctor` checks
the setting and, in its booted clone, that `testmanagerd` is in the agent's desktop session.

### Older goldens

A golden provisioned without this login needs `emu vm golden provision` (the guest scripts are part of the golden's
digest, so it builds a new golden), then `emu vm doctor`.

Until then, test bundles without a host app run without `testmanagerd`: `swift test` for a package, or
`xcodebuild build-for-testing` and then `xcrun xctest <path>/<Name>.xctest`. Tests hosted in an app (`TEST_HOST`)
need the desktop session.

### What the desktop session changes

- Nothing reaches it from outside the guest. `emu-vm` shows a VM's display only for `emu vm golden create`'s manual
  Setup Assistant step, and the session's only connections are emu's ssh logins as `agent`.
- It runs as `agent`. It gives the agent's processes the desktop's own services (WindowServer, LaunchServices,
  `testmanagerd`), not access to another account.
- The agent cannot read `/etc/kcpassword`. The file's encoding is reversible, so root and the admin can recover the
  password. That password unlocks only the agent's own account.
- Every session is the agent's first desktop login, because the clone starts from the golden. So macOS starts its
  full desktop: Finder, Dock and its first-login work. In a 6 GiB VM, without the next step, the guest ran 568
  processes instead of 235 and compressed 782 MiB of memory after a test run.
- Provisioning marks the agent's first-login Setup Assistant screens as seen: `~/.skipbuddy`, and, in its
  `com.apple.SetupAssistant` preferences, the keys macOS 27.2.1 records once a user has been through them. So no
  session should leave that window open; this has not yet been seen in a VM.
