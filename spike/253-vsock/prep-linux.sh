#!/bin/bash
# SPIKE #253: adds sshd's vsock units to the scratch copy of the Linux golden. This boot has the NIC (and the image's own
# filter), because the golden as built answers ssh nowhere else.
set -euo pipefail
. "$(dirname "$0")/env.sh"
export EMU_SPIKE_VSOCK_DIR=$V
G=$(ls -d "$S"/vm/linux-golden-*.bundle)
boot "$G" 2 2 600 --console "$S/logs/prep-linux.console"
trap 'kill $VMPID 2>/dev/null || true; wait $VMPID || true' EXIT
in_guest() { /usr/bin/ssh "${SSH_OPTS[@]}" -i "$EMU_CONFIG/vm/linux/admin_ed25519" -o UserKnownHostsFile="$G.known_hosts" admin@"$ip" "$@"; }
for _ in $(seq 60); do ip=$(lease "$(mac_of "$G")"); [ -n "$ip" ] && in_guest true 2>/dev/null && break; sleep 2; done
echo "guest at $ip"
tar -C "$X/linux" -cf - . | in_guest 'sudo tar -C /etc/systemd/system --no-same-owner -xf - && sudo systemctl daemon-reload && sudo systemctl enable --now emu-sshd-vsock.socket && systemctl status --no-pager emu-sshd-vsock.socket; lsmod | grep vsock; ls -l /dev/vsock; ip -br addr'
/usr/bin/ssh "${SSH_OPTS[@]}" -i "$EMU_CONFIG/vm/linux/admin_ed25519" -o UserKnownHostsFile="$G.known_hosts" \
  -o ProxyUseFdpass=yes -o "ProxyCommand=$EMU_SPIKE_VSOCK_CONNECT $V/$(mac_of "$G" | tr : -).sock" admin@vsock 'echo "over vsock: $SSH_CONNECTION"; sudo shutdown -h now' || true
trap - EXIT
wait $VMPID; echo "emu-vm exit $?"
