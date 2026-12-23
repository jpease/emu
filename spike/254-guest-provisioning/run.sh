#!/bin/bash
# Spike #254: from a bundle `emu-vm install` made and nothing has booted, to a base image `emu vm golden provision`
# could clone, with no window and no typing.
#   run.sh INSTALLED_BUNDLE WORKDIR BOOT    (BOOT: boot.swift, compiled and signed with emu-vm.entitlements)
# WORKDIR must not exist. Leaves base.bundle, known_hosts, admin-user, guest-macos and the logs in it.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
work=$2 boot=$3 user=admin start=$SECONDS
mark() { printf '[%4ds, load %s] %s\n' $((SECONDS - start)) "$(sysctl -n vm.loadavg | awk '{print $2}')" "$*"; }
umask 077
mkdir "$work"
cp -c -R "$1" "$work/base.bundle"
ssh-keygen -q -t ed25519 -N '' -C emu-vm-admin -f "$work/admin_ed25519"
cp "$work/admin_ed25519.pub" "$work/admin.pub"
od -An -N16 -tx1 /dev/urandom | tr -d ' \n' >"$work/password"
echo >>"$work/password"
mac=$(tr -d '[:space:]' <"$work/base.bundle/MACAddress.txt")

"$boot" "$work/base.bundle" 4 8 1200 --provision "$user" <"$work/password" 2>"$work/boot.log" &
vm=$!
trap 'kill -TERM $vm 2>/dev/null || true; wait $vm 2>/dev/null || true' EXIT
mark "booted with provisioning options, MAC $mac"

# vmnet's lease file drops leading zeros in each octet.
short=$(sed -E 's/(^|:)0/\1/g' <<<"$mac")
ip=
until [ -n "$ip" ] && nc -z -G 2 "$ip" 22 2>/dev/null; do
  kill -0 $vm 2>/dev/null || { mark "the VM exited"; cat "$work/boot.log"; exit 1; }
  [ $((SECONDS - start)) -lt 900 ] || { mark "no ssh port"; exit 1; }
  sleep 3
  ip=$(awk -v m="1,$short" -F= '/ip_address/ {i = $2} /hw_address/ && $2 == m {print i; exit}' /var/db/dhcpd_leases)
done
mark "port 22 open at $ip"
# launchd's sshd makes the host keys at the first connection; nothing read here is trusted.
ssh-keyscan -T 10 -t ed25519 "$ip" >"$work/keyscan.untrusted" 2>/dev/null || true
while :; do
  rc=0
  "$here/host-key.sh" "$work/base.bundle" "$work" >"$work/host.pub" 2>>"$work/host-key.log" || rc=$?
  [ "$rc" != 0 ] || break
  [ "$rc" = 3 ] || { mark "host-key.sh failed"; tail "$work/host-key.log"; exit 1; }
  [ $((SECONDS - start)) -lt 1000 ] || { mark "no host key on the disk"; tail "$work/host-key.log"; exit 1; }
  sleep 5
done
mark "host key read from the disk"
awk '{print "emu-vm-golden", $1, $2}' "$work/host.pub" >"$work/known_hosts"
"$here/ssh-setup.sh" "$work" "$ip" "$user" "$repo"
wait $vm && rc=0 || rc=$?
trap - EXIT
mark "the guest shut down, boot exit $rc"
rm -f "$work/password" "$work/askpass" "$work/answers"
echo "disk key:    $(awk '{print $2}' "$work/host.pub")"
echo "guest key:   $(awk '{print $2}' "$work/host-key.guest")"
echo "network key: $(awk '{print $3}' "$work/keyscan.untrusted")"
[ "$rc" = 0 ] && [ "$(awk '{print $2}' "$work/host.pub")" = "$(awk '{print $2}' "$work/host-key.guest")" ]
