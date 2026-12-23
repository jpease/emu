# Spike #253: VM guests without a network device, ssh over vsock

Result: DECISIONS D-565 and `docs/measurements/vsock-transport.md`. emu's Linux guests now run this way (#266,
`docs/design/vm-driver.md` 5.9), so the spike's Linux guest files are gone. What is left is for trying the macOS guest
again, as D-565 says when. Nothing here is built into emu.

- `emu-vsock.patch`: the changes to a copy of emu (base commit 3c2e6628). `emu-vm` attaches a vsock device and serves
  one Unix socket per VM; the driver's ssh uses it; `spike253_test.go` has the three measuring tests. Settings:
  `EMU_SPIKE_VSOCK_DIR`, `EMU_SPIKE_NO_NIC`, `EMU_SPIKE_VSOCK_CONNECT`.
- `vsock-connect.c`: ssh's `ProxyCommand` on the host. `guest-relay.c`: the macOS guest's relay to its sshd.
- `macos/`: the LaunchDaemons and script the guest gets.
- `env.sh`: the settings and paths every script uses.
- `prep-*.sh`: change the scratch copies of the goldens. `prep-macos-pf.sh` stands in for vm-pf, which needs sudo.
- `run.sh nat|vsock REGEXP LABEL`: one bounded run of the patched driver's tests, below a load of 16.
- `play.sh macos|linux SECONDS SCRIPT`: a throwaway clone without a NIC for one `play-*.sh`. `in.sh` runs a command in a running macOS clone.
- `probe-*.sh`, `net.swift`, `build-macos.sh`, `app/`: what runs in the guests.

To repeat it, in the scratch directory `S` that `env.sh` names:

1. Copy the repo to `S/src`, apply the patch there and copy this directory to `S/src/spike/253-vsock`.
2. Clone the goldens and their keys into `S/vm` and `S/cfg` as the header of `vm_integration_test.go` says, and give
   `S/cfg` a `policy.toml` with `vm_dir`, `mem = "2g"` and `cpus = 2`; `S/cfg-mac` is the same with `8g` and 4.
3. Make `S/logs`, `S/zero.bin` (2 GiB of zeros) and, mode 0700, `/tmp/omp-v253/{s,t,v}`.
4. In `S/src/bin`: `emu-vm` signed as the justfile does, `emu` and its pre-checks, `vsock-connect`, `guest-relay` and
   `vm.test` (`go test -c -tags vm ./internal/driver/vm`).
5. Run `prep-macos.sh`, `prep-macos-pf.sh`, then `run.sh`; `prep-macos-nowhere.sh` before the runs with the fake network.

`app/xcodegen.yml` was `project.yml` when the tests ran. `EMU_SPIKE_NO_NIC=dead`, a NIC whose other end is a socket
nobody answers, did not give macOS a primary network and was dropped.
