#!/bin/bash
# SPIKE #253: installs the vsock relay (guest-relay.c) as a LaunchDaemon in the scratch copy of the macOS golden. This
# boot has the NIC, as the golden answers ssh nowhere else; the guest runs no session and is confined by its own pf only
# for inbound, so it is up for a minute and runs nothing but these commands.
set -euo pipefail
. "$(dirname "$0")/env.sh"
export EMU_SPIKE_VSOCK_DIR=$V
G=$(ls -d "$S"/vm/golden-2*.bundle)
ADMIN=$(cat "$EMU_CONFIG/vm/admin-user")
boot "$G" 4 8 900
trap 'kill $VMPID 2>/dev/null || true; sleep 1; kill $VMPID 2>/dev/null || true; wait $VMPID || true' EXIT
in_guest() { /usr/bin/ssh "${SSH_OPTS[@]}" -i "$EMU_CONFIG/vm/admin_ed25519" -o UserKnownHostsFile="$EMU_CONFIG/vm/known_hosts" "$ADMIN@$ip" "$@"; }
for _ in $(seq 90); do ip=$(lease "$(mac_of "$G")"); [ -n "$ip" ] && in_guest true 2>/dev/null && break; sleep 2; done
echo "guest at $ip"
in_guest 'sudo -n /bin/sh -c "cat >/usr/local/libexec/emu-guest/vsock-relay && chown root:wheel /usr/local/libexec/emu-guest/vsock-relay && chmod 755 /usr/local/libexec/emu-guest/vsock-relay"' <"$S/src/bin/guest-relay"
in_guest 'sudo -n /bin/sh -c "cat >/Library/LaunchDaemons/dev.emu.vsock-ssh.plist && chown root:wheel /Library/LaunchDaemons/dev.emu.vsock-ssh.plist && chmod 644 /Library/LaunchDaemons/dev.emu.vsock-ssh.plist && launchctl bootstrap system /Library/LaunchDaemons/dev.emu.vsock-ssh.plist"' <"$X/macos/dev.emu.vsock-ssh.plist"
sleep 2
/usr/bin/ssh "${SSH_OPTS[@]}" -i "$EMU_CONFIG/vm/admin_ed25519" -o UserKnownHostsFile="$EMU_CONFIG/vm/known_hosts" \
  -o ProxyUseFdpass=yes -o "ProxyCommand=$EMU_SPIKE_VSOCK_CONNECT $V/$(mac_of "$G" | tr : -).sock" "$ADMIN@vsock" \
  'echo "over vsock: $SSH_CONNECTION"; sw_vers; sudo -n launchctl print system/dev.emu.vsock-ssh | grep -E "state|runs"; sudo -n shutdown -h now' || true
trap - EXIT
wait $VMPID; echo "emu-vm exit $?"
