#!/bin/bash
# SPIKE #253: in.sh BUNDLE agent|admin CMD: a command in a running macOS clone, by whichever way it is reachable.
. "$(dirname "$0")/env.sh"
b=$1 who=$2; shift 2; mac=$(mac_of "$b"); sock=$V/$(echo "$mac" | tr : -).sock
u=agent; [ "$who" = admin ] && u=$(cat "$S/cfg/vm/admin-user")
o=(-i "$S/cfg/vm/${who}_ed25519" -o UserKnownHostsFile="$b/known_hosts") h=$(lease "$mac")
[ "${VSOCK:-}" = 1 ] && { h=vsock; o+=(-o ProxyUseFdpass=yes -o "ProxyCommand=$EMU_SPIKE_VSOCK_CONNECT $sock"); }
exec /usr/bin/ssh "${SSH_OPTS[@]}" "${o[@]}" "$u@$h" "$@"
