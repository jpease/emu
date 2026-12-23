#!/bin/bash
# SPIKE #253: the spike may not load the host's vm-pf rules (sudo), and a macOS guest with a NIC fails emu's self-check
# without them. So the scratch golden's own pf gets their effect: DHCP and the host's ssh, nothing else. The guest then
# sees what a session's guest sees today. Run over vsock, without a NIC.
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
in_guest 'sudo -n /bin/sh -c "cat >/etc/emu/guest-pf.conf && chown root:wheel /etc/emu/guest-pf.conf && chmod 644 /etc/emu/guest-pf.conf && /bin/bash /usr/local/libexec/emu-guest/provision.sh guest-pf-load && pfctl -a com.apple/100.EmuGuest -sr"' <<'PF'
pass quick on lo0 all
pass in quick inet proto tcp from 192.168.64.1 to any port 22 keep state
pass in quick inet proto udp from 192.168.64.1 port 67 to any keep state
pass out quick inet proto udp from any port 68 to any port 67 keep state
block drop quick all
PF
in_guest 'sudo -n shutdown -h now' || true
trap - EXIT
wait $VMPID; echo "emu-vm exit $?"
