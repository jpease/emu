# Spike #254: a macOS base image with no Setup Assistant step

Result: DECISIONS D-566 (adopt; not wired into `emu vm golden create`). This directory holds what produced it.

- `boot.swift`: boots a bundle headless; with `--provision USER` it passes the account to Setup Assistant through
  `VZMacGuestProvisioningOptions`, password on stdin. At most 4 CPUs and 8 GB, with a time bound.
- `host-key.sh`: prints the guest's ed25519 host key from an APFS clone of `Disk.img`, attached read-only as the user.
- `ssh-setup.sh`: runs the unchanged `vm/host/guest/admin-setup.sh` over ssh under that pinned key.
- `run.sh`: all of it, from an installed bundle nothing has booted to a base image.
- `clone-check.sh`: boots a clone of that base and runs the account steps of `provision.sh`, then reboots it.

To repeat it (`S` is a scratch directory on APFS; `emu-vm` is the installed one):

```sh
swiftc -O -target arm64-apple-macosx27.0 boot.swift -o "$S/boot"
codesign -f -s - --entitlements ../../vm/emu-vm.entitlements "$S/boot"
emu-vm install "$S/installed.bundle" "$IPSW" --cpus 4 --mem-gb 8
./run.sh "$S/installed.bundle" "$S/trial" "$S/boot"
./clone-check.sh "$S/trial" "$S/boot" "$(which emu-vm)"
```

## Runs (2026-12-22)

Host and guest macOS 27.3.1 (26C91), guest 4 CPUs and 8 GB, no window.

| Run | Result | 1-min load |
| --- | --- | --- |
| install | 192 s | 2.6 to 8.4 |
| trial 1 | account made; `host-key.sh` matched a volume type that `hdiutil` prints cut short, so no key was read | 4.4 to 9.4 |
| trial 2 | key read; an `expect` script on the host hung at the sudo prompt until the VM's time bound (cause not found) | 4.2 to 4.6 |
| trial 2, booted again | `ssh-setup.sh` without `expect` passed | not recorded |
| trial 3, pristine install | passed: ssh port open at 19 s, key read at 27 s, clean shutdown at 40 s | 2.2 to 5.8 |
| trial 4, pristine install | passed: 17 s, 25 s, 38 s | 4.3 to 4.9 |
| clone of trial 4 | passed | 4.4 to 5.4 |

In trials 3 and 4 the key read from the disk was the one the guest reported from `/etc/ssh`.
