# Apple-platform route (macOS/iOS/watchOS Swift)

Repos with a tracked `Package.swift`, `*.xcodeproj`, `*.xcworkspace` or XcodeGen `project.yml` (top-level `name:`
or `targets:`; other tools' `project.yml` do not match), within two path levels, are routed automatically to a
**per-session macOS VM**, because Linux containers can't build for Apple platforms. Same commands (`emu run claude
<repo>`, `emu import <repo>`, `emu ls`, `emu rm`, ...); `emu run --force-linux` sends such a repo to the Linux
container instead. Design: [design-vm-driver.md](design-vm-driver.md); decisions in [DECISIONS.md](../DECISIONS.md).

## The macOS VM route

Each session clones the newest golden image in `vm_dir`, boots the clone with `emu-vm` (Virtualization.framework,
installed beside `emu`) and reaches the guest over ssh as its unprivileged user `agent`. Between sessions the
workspace lives in a host store (`$EMU_STATE/vm/ws/<slug>/`: the export bundle, `repo.tar`, `home.tar`, the last
status probe) and the clone is deleted. `home.tar` leaves out `~/Library`, the workspace, emu's own files, the Photos
library macOS generates in `~/Pictures` (always) and the directories of the policy key `home_exclude` (none by
default; [policy file](reference.md#policy-file)).

```sh
emu vm install               # once, needs sudo: the root-owned pf helper vm-pf and the sudoers rule for its four commands (`up`, `down`, `check`, and the read-only `neighbours`)
emu vm golden create [IPSW]  # the base image in vm_dir, with one manual Setup Assistant step
emu vm golden provision      # provision a clone of the base and publish it as the golden sessions clone
emu vm doctor                # check vm-pf, its sudoers rule, emu-vm's entitlement and the golden (boots a throwaway clone)
```

The route needs real disk and time before the first session. `emu vm golden create` downloads the macOS restore image
and builds a base image, which it reserves 60 GiB for; `emu vm golden provision` then needs room for the new golden on
top (a re-provision holds the old golden, the base and the new one at once), and `--min-free` (10 GiB) stays free beyond
that. Expect tens of GiB per image and a long first run (the download, the install and the provisioning), plus the
manual Setup Assistant step. Until a golden exists, `emu run` on an Apple-looking repo refuses before it starts the
proxy and names `emu run --force-linux`, which runs the repo in the Linux container with none of this setup.

The global keys `vm_dir` (an absolute APFS directory that you own, mode 700, on a volume that keeps ownership), `mem` and `cpus` in the policy file are required: the VMs have
no default size. `mem` (or `--mem`) must be at least 4g, the least a macOS guest boots with; less is refused. `emu run`
checks before each session that the proxy is up, `emu-vm` is entitled, a golden exists, the agent key and the pinned
host key exist, `sudo -n vm-pf check` answers, and `--min-free` holds on `vm_dir`'s volume and the state directory's;
it names `emu vm doctor` when one fails. The golden image holds the guest's host key, the agent's login password and the
admin's password hash, so `emu run` and `emu vm doctor` refuse a `vm_dir` that is owned by another account, grants
anything to group or other (fix: `chmod 700 <vm_dir>`), or sits on a volume mounted ignoring ownership (fix: turn
"Ignore ownership on this volume" off in Finder's Get Info, or use another volume). Every bundle emu creates or clones
is 0700 with 0600 files; the next run or doctor tightens an older bundle, and doctor lists any entry of `vm_dir` owned
by another account.

The golden carries the simulator runtimes the global key `vm_runtimes` lists, copied from the host's Xcode runtimes
(`xcrun simctl runtime list`). A bare version is an iOS runtime; a platform name in front selects another platform's:

```toml
vm_runtimes = ["27.2", "watchOS 27.2"]   # iOS 27.2 and watchOS 27.2; platforms iOS, watchOS, tvOS, visionOS
```

Unset, the golden carries the host's newest ready iOS runtime. An iOS runtime is always carried (the agent's iPhone is
made on it), so a list naming only `"watchOS 27.2"` adds the newest iOS runtime to it. With a watchOS runtime the
golden also has a watch device `agent-watch` (the newest Apple Watch Series type the runtime accepts), paired with the
agent's iPhone, which a watch app's build and test destinations need. The host must have each named runtime installed;
if it has no watchOS one, `emu vm golden provision` says so, and `xcodebuild -downloadPlatform watchOS` installs it.
After changing `vm_runtimes`, run `emu vm golden provision` to publish a golden with them.

`emu vm golden create` and `emu vm golden provision` refuse to start unless `vm_dir`'s volume has 10 GiB (the
`--min-free` default) free beyond what the new bundle needs: the newest golden's size, or 60 GiB when there is none or
for a base image. A re-provision holds the old golden, the base and the new scratch bundle at once. The provisioning
guest, `golden create`'s first boot and `emu vm doctor`'s throwaway clone then run with that 10 GiB floor: below it `emu-vm` stops the VM and provision deletes its scratch bundle.

A provision or `emu vm doctor` that is killed outright (`SIGKILL`, a reboot) leaves its scratch bundle,
`vm_dir/provision-PID.bundle` or `vm_dir/doctor-PID.bundle`, behind; a provision's grows toward the size of a golden.
`emu vm golden ls` lists these bundles last, as `stray` once the process named in the bundle's name is gone and its
VM's lock is free; `emu ls` names their paths among the VM route's other storage. The next `emu vm golden provision` or `emu vm doctor` deletes every stray one before it starts. A
bundle whose process runs, or whose VM still holds its lock, stays.

The proxy publishes one listener per profile, tool and key state on `127.0.0.1:3132`-`3149`, where the sessions'
tunnels reach them, and its `keys` listener on `127.0.0.1:3130`, which the host key forwarder leaves through
([Customising the allowlist](reference.md#customising-the-allowlist)). emu's Go module proxy is published on
`127.0.0.1:3150`; a `dev` session's tunnel forwards the guest's `127.0.0.1:3131` to it, as its `GOPROXY`.
`EMU_PORT_BASE=N` in `emu`'s environment moves them all by N-3128 when those ports clash with something on your Mac.

| Layer | What it does |
|---|---|
| VM | The agent sees no host path, user, Keychain or process. The guest is a clone of the golden, deleted after its export, so no process the agent starts outlives the session. Files it writes in the agent's home do: they go into the store's `home.tar` and the next session of the repo starts with them (see [What persists in HOME](concepts.md#what-persists-in-home)). emu pushes the workspace only to an address the Mac's neighbour (ARP) table maps to the NIC it gave this VM, not on a DHCP lease's word: every clone has the same host key, and a lease names whatever MAC its client declared. Before it opens the tunnel or sends anything, emu also checks a per-boot identity: 32 random bytes it gives only this VM, on a read-only share that the guest's root mounts and reads back to emu over ssh. A guest that answers with another identity, or none within 60 seconds, is refused (#187). In the same command the guest's root replaces the clone's host key with a fresh one and prints it after the identity; emu pins that key, and every later ssh of the session (tunnel, push, tool, export) must present it, so a VM that takes the address over after the check fails host-key verification and receives nothing (#344). |
| Guest user | `agent` is neither admin nor staff-primary and cannot list the admin's home. The tools (`vm_tools` and the agent CLIs) are root-owned in the golden. Provisioning never runs package code as root: npm and pip resolve, fetch and run any install script as a separate unprivileged account, `_emu-build`, with install scripts off unless a `vm_tools` entry sets `install_scripts`; the agent CLIs come from `image/clis`' lockfile, like the container image's. loginwindow logs `agent` in to the guest's desktop at boot (see [macOS tests](#macos-tests)). sshd takes public keys only, from root-owned key files the agent cannot change, and the admin account's password is a random one nobody keeps. The Setup Assistant's account holds the guest's SecureToken, whose password root cannot reset without the old one, so `admin-setup.sh` asks once, during `emu vm golden create`, for the password typed in Setup Assistant and replaces it. That password plus the admin's `NOPASSWD` sudo rule would put guest root one local `su` away, whatever sshd accepts, so a golden whose admin kept it (marked by `/etc/emu/admin-password-kept`: a base image whose password `admin-setup.sh` did not replace) fails `emu vm golden provision` and `emu vm doctor`: delete `base.bundle` in `vm_dir` and run `emu vm golden create` again. |
| Egress | The session's only way out is an `ssh -R` tunnel to the proxy listener of its `--net` profile (on `dev` also to the Go module proxy). When `emu vm golden provision`'s guest installs npm or pip packages, it gets the same kind of tunnel, opened once the guest's own pf filter is loaded: to the `dev` listener of a shell session and to emu's registry proxy, through which its npm and pip reach npm and PyPI. The vm-pf anchor, loaded only while an emu VM runs (sessions, `emu vm golden provision` and `emu vm doctor`'s throwaway clone), blocks every other packet from the VMs' subnet, the host's own services included. It does not see traffic between two guests, which crosses the bridge at layer 2. Each guest's own pf filter covers that: `emu vm golden provision` writes /etc/emu/guest-pf.conf and a LaunchDaemon that loads it at every boot, and the filter accepts inbound IPv4 only from the host (192.168.64.1), so only the guest's root can lift it. `emu vm doctor` reports whether the filter is loaded in its throwaway clone; a golden without the filter fails that check until you provision a new one. The integration test `TestVMGuestToGuestBlocked` asserts that another guest is refused; it has not yet been run on a real host. While the tool runs, `emu run` checks `vm-pf` every 5 seconds and watches the tunnel; if the rules are gone or the tunnel exits, it stops the session without an export (exit 125) and says which. Before the tool starts, a self-check over the guest admin's login (never the agent's) refuses the session unless the guest's own pf filter is loaded this boot, direct internet, host ssh and DNS fail, the proxy works, `github.com` is refused on `llm`, and the Go module proxy answers on `dev` only. |
| Caps | `emu-vm` stops the VM at the `--timeout` deadline (plus an export grace) and below `--min-free`, and when `emu run` dies; `--mem` and `--cpus` size the VM. |
| Slots | At most two VMs run at once (Virtualization.framework's limit). A third session is refused, naming both holders; `emu run --wait` queues it until either slot frees. |
| Signing | Builds sign ad hoc, without a team, and the session has no access to Apple's developer portal. |

`emu import` reads the store's export. A session killed before its export leaves its clone in
`vm_dir/sessions/`, which the next `emu run` or `emu import` boots and exports into the store first; the session then starts in a fresh clone, and a failed export refuses it, naming `emu import` and `emu run --fresh --force`. That discards the clone and the work in it that was never exported, keeps `home.tar` and the logins, and prints a line naming the clone it deleted; `emu rm --force` deletes the whole workspace. A session killed while it was still starting, before its workspace was in the guest (the first 20 to 30 s), leaves a clone that holds nothing the store lacks: the next `emu run`, `emu rm`, `emu reap` and `--fresh` delete it with a note, and `emu import` reads the store without booting it. `emu ls` shows each
live VM session under `running macOS VM sessions:`; `emu reap` deletes clones whose export was recorded and unloads
the vm-pf rules when no emu VM runs. It asks vm-pf (through sudo) only while `$EMU_STATE/vm/pf.loaded` or vm-pf's
token file says the rules may be loaded, and once a day, so an idle host runs no sudo.

A golden without a `.session-host-key` sidecar predates the per-boot identity and host key. `emu run` and
`emu vm doctor` refuse it and name `emu vm golden provision`, which builds a new golden because the guest scripts are
part of its digest. Then run `emu vm doctor`: its throwaway clone checks that the guest reports the identity it was
given and presents the host key it reported.

## Trying a golden without replacing the current one

`emu vm golden provision` publishes the new golden as the newest and deletes the older ones. To experiment (a new
Xcode, runtime or `vm_tools` pin) without losing the working golden, build a trial instead:

```sh
emu vm golden provision --trial xcode-27   # vm_dir/trial-xcode-27.bundle: not the newest, nothing deleted
emu run --golden xcode-27 shell            # this session clones the trial; every other session the newest golden
emu vm golden rm xcode-27                  # delete the trial when done
```

A trial is never the golden sessions clone by default and no provision prunes it. A golden of the same inputs does not stop
a trial from being built. `--golden` applies to the macOS VM route only; the container route refuses it. `emu vm golden rm`
also deletes an older golden by its bundle name, but never the newest one. `emu vm golden ls` lists trials after the
goldens.

## Keeping the guest current

The guest's macOS never updates. `emu vm golden ls` shows each golden's age and macOS build, and `emu vm doctor` warns
when the golden is over 60 days old or the host's macOS is newer than the guest's. To upgrade, delete `base.bundle`
in `vm_dir`, run `emu vm golden create IPSW` with a newer restore image (it pins the new host key and records the new
build), then `emu vm golden provision`: the host key and the guest's build are part of the golden's digest, so it
builds a new golden and deletes the old one. `golden create` downloads an IPSW URL over https only (redirects
included) and checks no digest, as Apple publishes none for restore images.

Only the top version of a `vm_tools` npm or pip package is pinned, so its dependencies are resolved again each time a
golden is provisioned. Before publishing, `emu vm golden provision` prints each package's dependency lines that
changed against the previous golden (`- there`, `+ now`); read them before you run sessions on the new golden. A
golden without recorded dependency trees ran these installs as root with open egress and must be replaced: run
`emu vm golden provision` once (the guest scripts are part of the digest, so it builds a new one).

While it runs, `emu vm golden provision` shows one status line (the step, and how long it and the run have taken) and
prints nothing of the steps' own output (pip and npm logs, `simctl` lines): that goes to
`$EMU_STATE/vm/provision-YYYYMMDD-HHMMSS.log` (mode 600, directory 700), one file per run; a new run removes all but the
newest five. When a step fails, emu prints that step's last 40 output lines and the log's path, then the error. The VM
process's output and emu's own progress lines print as usual.

## macOS tests

`xcodebuild test` with a macOS destination needs `testmanagerd`, which launchd runs only in a desktop (Aqua) login
session. The agent's ssh login is a Background session, so without a desktop login in the guest the test step fails
after a successful build: "Failed to establish communication with the test runner ... The connection to service named
com.apple.testmanagerd.control was invalidated: Connection init failed at lookup with error 3 - No such process." iOS
Simulator tests never need it.

The golden logs `agent` in to its desktop at every boot. Provisioning (`provision.sh agent-login`) sets a random
password on the account that nobody keeps, writes it to `/etc/kcpassword` (root-only, mode 600) and names `agent` as
loginwindow's `autoLoginUser`. The session's ssh commands reach that desktop session's `testmanagerd`, so
`xcodebuild test -destination platform=macOS` runs package tests and unit tests hosted in an app with no change to
the repo. `emu vm doctor` checks the setting and, in its booted clone, that `testmanagerd` is in the agent's desktop
session.

A golden provisioned without this login needs `emu vm golden provision` (the guest scripts are part of the golden's
digest, so it builds a new golden), then `emu vm doctor`. Until then, test bundles without a host app run without
`testmanagerd`: `swift test` for a package, or `xcodebuild build-for-testing` and then
`xcrun xctest <path>/<Name>.xctest`. Tests hosted in an app (`TEST_HOST`) need the desktop session.

What the desktop session changes:

- Nothing reaches it from outside the guest: `emu-vm` shows a VM's display only for `emu vm golden create`'s Setup
  Assistant step, and the session's only connections are emu's ssh logins as `agent`.
- It runs as `agent`. What it adds for the agent's processes is the desktop's own services (WindowServer,
  LaunchServices, `testmanagerd`), not access to another account. The agent cannot read `/etc/kcpassword`; the file's
  encoding is reversible, so root and the admin can recover the password, which unlocks only the agent's own account.
- Every session is the agent's first desktop login (the clone starts from the golden), so macOS starts its full
  desktop: Finder, Dock and its first-login work. In a 6 GiB VM, without the next step, the guest ran 568 processes
  instead of 235 and compressed 782 MiB of memory after a test run. Provisioning marks the agent's first-login Setup
  Assistant screens as seen (`~/.skipbuddy`, and in its `com.apple.SetupAssistant` preferences the keys macOS 27.2.1
  records once a user has been through them), so no session should leave that window open; this has not yet been seen
  in a VM.
