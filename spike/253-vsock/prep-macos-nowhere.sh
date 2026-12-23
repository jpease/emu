#!/bin/bash
# SPIKE #253: installs macos/nowhere-net.sh and its LaunchDaemon in the scratch macOS golden. Run over vsock, without a NIC.
set -euo pipefail
. "$(dirname "$0")/env.sh"
vsock
G=$(ls -d "$S"/vm/golden-2*.bundle)
ADMIN=$(cat "$EMU_CONFIG/vm/admin-user")
boot "$G" 4 8 600
trap 'kill $VMPID 2>/dev/null || true; sleep 1; kill $VMPID 2>/dev/null || true; wait $VMPID || true' EXIT
in_guest() { /usr/bin/ssh "${SSH_OPTS[@]}" -i "$EMU_CONFIG/vm/admin_ed25519" -o UserKnownHostsFile="$EMU_CONFIG/vm/known_hosts" \
  -o ProxyUseFdpass=yes -o "ProxyCommand=$EMU_SPIKE_VSOCK_CONNECT $V/$(mac_of "$G" | tr : -).sock" "$ADMIN@vsock" "$@"; }
for _ in $(seq 90); do in_guest true 2>/dev/null && break; sleep 2; done
tar -C "$X/macos" -cf - nowhere-net.sh dev.emu.nowhere-net.plist | in_guest 'sudo -n /bin/sh -c "cd /usr/local/libexec/emu-guest && tar --no-same-owner -xf - && chown root:wheel nowhere-net.sh dev.emu.nowhere-net.plist && chmod 644 dev.emu.nowhere-net.plist && mv dev.emu.nowhere-net.plist /Library/LaunchDaemons/ && launchctl bootstrap system /Library/LaunchDaemons/dev.emu.nowhere-net.plist && sleep 2 && scutil --nwi && scutil --proxy"'
in_guest 'sudo -n shutdown -h now' || true
trap - EXIT
wait $VMPID; echo "emu-vm exit $?"
