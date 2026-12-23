#!/bin/bash
# SPIKE #253: play.sh macos|linux SECONDS SCRIPT: a fresh clone of the scratch golden, without a NIC, runs SCRIPT (a bash
# file here) on the host with agent()/admin() reaching the guest over vsock; then the clone is stopped.
set -uo pipefail
. "$(dirname "$0")/env.sh"
"${MODE:-vsock}"
os=$1 t=$2 script=$3
if [ "$os" = macos ]; then G=$(ls -d "$S"/vm/golden-2*.bundle) K=$S/cfg/vm KH=$S/cfg/vm/known_hosts A=$(cat "$S/cfg/vm/admin-user") M=02:65:6d:75:00:01 size="4 8" con=()
else G=$(ls -d "$S"/vm/linux-golden-*.bundle) K=$S/cfg/vm/linux KH=$G.known_hosts A=admin M=02:65:6d:75:02:01 size="2 2" con=(--console "$S/logs/play-linux.console"); fi
B=$S/vm/play-$$.bundle
"$S/src/bin/emu-vm" clone "$G" "$B" --mac $M 2>/dev/null || exit 1
boot "$B" $size "$t" ${con[@]+"${con[@]}"}
stop() { kill $VMPID 2>/dev/null; sleep 1; kill $VMPID 2>/dev/null; wait $VMPID; echo "emu-vm exit $?"; echo "clone left: ${B#"$S"/}"; }
trap stop EXIT
SOCK=$V/$(echo $M | tr : -).sock
g() { local who=$1; shift; local u=$who; [ "$who" = admin ] && u=$A
  /usr/bin/ssh "${SSH_OPTS[@]}" -i "$K/${who}_ed25519" -o UserKnownHostsFile="$KH" -o ServerAliveInterval=5 -o ServerAliveCountMax=3 \
    -o ProxyUseFdpass=yes -o "ProxyCommand=$EMU_SPIKE_VSOCK_CONNECT $SOCK" "$u@vsock" "$@"; }
agent() { g agent "$@"; }
admin() { g admin "$@"; }
for _ in $(seq 60); do admin true 2>/dev/null && break; sleep 2; done
. "./$script"
