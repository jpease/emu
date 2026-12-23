# VM guests without a network device: ssh over vsock (2026-12-22, #253)

This file records what happened when emu's VM guests ran with no network card (NIC) and emu's ssh reached them over a
virtio socket (vsock) instead. The decision is DECISIONS D-565. The scripts, the macOS guest's files and the patch to emu
are in `spike/253-vsock/`; emu's Linux guests now run this way (`docs/design/vm-driver.md` 5.9).

## Conditions

- Apple M4 Max, 16 cores, 64 GiB, macOS 27.3.1 (26C91). The guests: the Linux golden (Debian 13, kernel 6.12.121) and
  the macOS golden (27.2.1, 26B131, Xcode 27.2), both APFS clones of the installed ones.
- The patched driver ran emu's own integration tests as an instance of its own. Linux guests had 2 CPUs and 2 GB, macOS
  guests 4 CPUs and 8 GB, with the proxy VM (2 CPUs, 2 GB) beside them.
- **No host pf rules were loaded in any run**, because the spike ran nothing with sudo. The comparison runs with a NIC
  therefore lack vm-pf's cost, if it has one.
- emu's self-check refuses a macOS guest with a NIC while vm-pf is not loaded. For the macOS comparison the guest's own
  pf blocked the same traffic instead (`prep-macos-pf.sh`): everything but DHCP and the host's ssh.
- The host also runs CI jobs. No guest was started while the 1-minute load average was 16 or more, but the load rose
  above that during some runs. Each table names it.

## How the connection is made

`emu-vm` gives each VM an owner-only Unix socket. A client of the socket gets one connected descriptor to the guest's
vsock port 22 and hands it to ssh (`ProxyUseFdpass`), so no process on the host copies the data.

- **Linux guest:** a systemd socket unit starts `sshd -i` for each connection.
- **macOS guest:** launchd cannot listen on vsock, so a small daemon accepts each connection and relays it to the guest's
  sshd on 127.0.0.1:22.

**The sender must keep the descriptor open until ssh has it.** The first version closed it right after sending, and some
connections ended before login ("Connection closed by UNKNOWN port 65535"). It broke three macOS sessions and failed
two proxy VM boots. [INFERENCE] macOS tears down a socket whose only references are in flight. The
second version holds it until ssh closes its end:

| 600 short ssh connections, 6 at a time, Linux guest | run 1 | run 2 |
|---|---|---|
| closed after sending | 1 failed | 7 failed |
| held until ssh has it | 0 failed | 0 failed |

A further 3,000 connections to a Linux guest had no failure. Of 600 to a macOS guest one failed: the framework refused
the connection. The sessions below marked "second version" had no lost connection.

## Linux sessions

Session VM and proxy VM both without a NIC. All passed unless noted.

| What | Result |
|---|---|
| `TestLinuxVMRoundTrip`: two sessions with commits, uncommitted work and HOME, and an import | passed |
| `TestLinuxVMProxyVMEgress`: `github.com` 200, `example.com` 403, `1.1.1.1` 403, the Go module proxy 200 | passed |
| `TestLinuxVMDocker`, `VerifyGo`, `KilledDuringStartReaped`, `KilledMidSessionRecovered`, `ProxyVMRecovers`, `ProxyVMKeyForwarder` (second version) | passed |
| `TestLinuxVMSessionImage` | failed before any VM started: the golden's image has the default instance's name |

What the guest has:

- A booted guest has one interface, `lo`. A session's guest also has `docker0`, because the session's tool runs in a
  container. It is down and leads nowhere. The one IPv4 route is `docker0`'s own subnet, and there is no default route.
- TCP to 1.1.1.1, 192.168.64.1 and 10.0.0.1 fails at once with "Network is unreachable".
- The session's tool cannot open a vsock socket: the container's seccomp profile refuses it.
- Outside the container, connections by the agent (uid 1000) and by root to the host and to other VMs' numbers, on ports
  22 and 1024, were all reset. The agent cannot listen on port 22.
- The proxy VM's only other interfaces are Docker's bridges, and it has no default route.

## Speed

`TestSpike253Speed`, run in the order NIC, vsock, NIC, vsock. The 1-minute load was 4.9 to 10.0. These runs used the
first version, which carries the data the same way.

| | NIC | vsock | vsock against NIC |
|---|---|---|---|
| one short ssh command, mean of 6 | 0.114 s | 0.085 s | 25 % less time |
| 4 GiB out of the proxy VM over one ssh, mean of 6 | 597 MiB/s | 385 MiB/s | 36 % slower |
| 2 GiB into the proxy VM over one ssh, mean of 6 | 480 MiB/s | 357 MiB/s | 26 % slower |
| a session's 36 MB download, cached in the proxy VM, mean of 12 | 0.157 s | 0.127 s | 19 % less time |
| eight of those at once (2 runs) | 0.88, 0.89 s | 1.06, 1.09 s | about 21 % slower |
| a session's 237.5 MB download through Squid (6 runs) | 3.6 to 16.9 s | 4.0 to 8.2 s | no difference shown |

The last row is `rust-1.83.0-aarch64-unknown-linux-gnu.tar.xz` from static.rust-lang.org. The internet connection set
its pace, and its times vary more within one transport than between the two:

- NIC: 16.9, 14.7, 4.8, 3.6, 3.9, 5.7 s.
- vsock: 6.3, 5.1, 8.2, 4.0, 7.5, 5.9 s.

So vsock is slower for bulk data, but at 357 to 385 MiB/s it stays well above the fastest download seen here (62 MiB/s).

## macOS sessions

The session generated an Xcode project, fetched a Swift package from GitHub, built an iOS app and ran its unit tests in
the iOS 27.2 simulator. The third column adds `macos/nowhere-net.sh`: a fake Ethernet pair inside the guest (`feth`),
registered as the primary network with the proxy settings. It leads nowhere.

| | NIC | no NIC | no NIC, with the fake network |
|---|---|---|---|
| package fetch, build, simulator unit tests | passed (3 of 3) | passed (2 of 2 that got so far) | passed (2 of 2) |
| package fetch | 9, 14, 15 s | 11, 8 s | 7, 7 s |
| build | 8, 11, 14 s | 9, 8 s | 8, 9 s |
| simulator boot and unit tests | 65, 73, 88 s | 198, 61 s | 59, 62 s |
| host load at the run's start and end | 5 to 56, 9 to 15, 14 to 197 | 15 to 17, 16 to 9 | 5 to 6, 6 to 7 |

A third run without a NIC lost its connection before the tool started, with the first version. One more run each belongs
to neither column: a run with the fake network that lost its connection, and one that ran before the fake network was
really installed, passed, and took 57 s for the unit tests.

With the second version and the fake network, `TestVMSessionStartAndSelfCheck`, `ImportRoundTrip`, `WorktreeExport`,
`DetachedHead`, `Fresh` and `SyncQueuedAndApplied` passed. The self-check passed, and the read of the identity share
over ssh (5.8 of the VM design) worked.

### Differences from a guest with a NIC

| | NIC | no NIC | no NIC, with the fake network |
|---|---|---|---|
| `NWPathMonitor`, guest and simulator | satisfied, `en0` | **unsatisfied** | satisfied, `feth0` |
| the system's proxy settings (`scutil --proxy`) | 127.0.0.1:3128 | **none** | 127.0.0.1:3128 |
| `URLSession` to `https://github.com`, guest and simulator | 200 | **error -1009, offline** | 200 |
| `URLSession` with the proxy set in code | 200 | 200 | 200 |
| `curl`, `git`, `xcodebuild`'s package fetch (proxy variables) | work | work | work |
| `URLSession` to a server on `127.0.0.1` | 200 | 200 | 200 |
| `URLSession` in the simulator to a server on `localhost` | 403 from Squid | 200 | 403 from Squid |
| lookup of `github.com` without the proxy | times out after 5 s | fails at once | fails at once |
| DNS server and search domain | 192.168.64.1, `invalid` | none | none |
| IPv4 default route | 192.168.64.1 | none | the fake network's |
| the network service "Ethernet" | listed | listed, without a device | listed, without a device |
| host name, `localhost`, time sync (fails) | same | same | same |
| sshd sees the connection from | 192.168.64.1 | 127.0.0.1 | 127.0.0.1 |

macOS applies its proxy settings only while it has a primary network. So a program that uses `URLSession` and does not
read the proxy variables has no way out of a guest without one.

### A macOS guest kernel fault

The macOS 27.2.1 guest's kernel faulted through the vsock device. Details are withheld until reported to Apple. A guest
without a vsock device, as in today's sessions, cannot reach the fault.

### Not shown

- **UI tests.** The app's one UI test hung in the guest with a NIC and in the one without, and was stopped after 7
  minutes in each. Nothing about UI tests without a NIC is known.
- A real app repo, watchOS, a macOS-destination test, and a guest newer than 27.2.1.

## Golden steps that need a network

This list comes from reading the code. No golden was built without a NIC. "Host" means the host downloads and the guest needs no network.

| Step | Network it needs |
|---|---|
| Linux image build (`build.sh`, in CI or a container) | its own: Debian's tarball and snapshot, Docker's key and packages. No VM |
| `emu vm golden linux`: the image and session image pulls | host |
| its first boot (NoCloud seed) | none |
| its second boot (`docker load`) | the host's ssh |
| `emu build` in a build VM | the host's ssh and the tunnel over it |
| `emu vm golden create`: the IPSW, `vm_tools` and bash downloads | host |
| the macOS install (`VZMacOSInstaller`) | [INFERENCE] none in the guest; the framework does it from the host. The installer VM has a NIC today |
| Setup Assistant, by hand | [INFERENCE] none; its network screen can be skipped |
| `create`'s first ssh after `admin-setup.sh` | the host's ssh. The relay would have to be installed by `admin-setup.sh`, from its share |
| `provision`: every step | the host's ssh |
| `provision`: `network` | a network service to configure. "Ethernet" stays listed without a device, but the settings take effect only with a primary network |
| `provision`: `tool-npm`, `tool-pip`, `agent-clis` | the tunnel to the registry proxy, over the host's ssh |
| `provision`: Xcode, runtimes, archives, bash, simulators | the host's ssh; the files come from the host |

So no guest step needs more than ssh from the host, and what goes out goes through the tunnel over it. The one gap is
the first contact with a new macOS base image, before the relay is in it.
