#!/bin/bash
# Spike #254: what `emu vm golden provision` needs of the base run.sh made: a clone of it boots, answers ssh to the
# admin key under the pinned host key, and takes the account steps of vm/host/guest/provision.sh; after a reboot the
# agent is logged in to its desktop with no Setup Assistant. Xcode, runtimes, tools and vm-pf are left out.
#   clone-check.sh WORKDIR BOOT EMU_VM
set -euo pipefail
work=$1 boot=$2 emuvm=$3 start=$SECONDS
repo=$(cd "$(dirname "$0")/../.." && pwd)
mark() { printf '[%4ds, load %s] %s\n' $((SECONDS - start)) "$(sysctl -n vm.loadavg | awk '{print $2}')" "$*"; }
umask 077
[ -f "$work/agent_ed25519" ] || ssh-keygen -q -t ed25519 -N '' -C emu-vm-agent -f "$work/agent_ed25519"
"$emuvm" clone "$work/base.bundle" "$work/clone.bundle"
mac=$(tr -d '[:space:]' <"$work/clone.bundle/MACAddress.txt")
short=$(sed -E 's/(^|:)0/\1/g' <<<"$mac")
vm=
trap '[ -z "$vm" ] || { kill -TERM $vm 2>/dev/null || true; wait $vm 2>/dev/null || true; }' EXIT
as() {
  local who=$1; shift
  ssh -F /dev/null -i "$work/${who}_ed25519" -o "UserKnownHostsFile=$work/known_hosts" -o GlobalKnownHostsFile=/dev/null \
    -o StrictHostKeyChecking=yes -o HostKeyAlias=emu-vm-golden -o HostKeyAlgorithms=ssh-ed25519 -o CheckHostIP=no \
    -o UpdateHostKeys=no -o IdentityAgent=none -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=5 \
    -l "$who" "$ip" "$@"
}
up() {
  "$boot" "$work/clone.bundle" 4 8 900 2>>"$work/clone.log" &
  vm=$!
  local t=$SECONDS
  until ip=$(awk -v m="1,$short" -F= '/ip_address/ {i = $2} /hw_address/ && $2 == m {print i; exit}' /var/db/dhcpd_leases) &&
    [ -n "$ip" ] && as admin true 2>/dev/null; do
    kill -0 $vm 2>/dev/null && [ $((SECONDS - t)) -lt 300 ] || { mark "no ssh as admin"; exit 1; }
    sleep 2
  done
  mark "ssh as admin at $ip"
}
down() { as admin 'sudo -n shutdown -h now' || true; wait $vm; vm=; mark "the guest shut down"; }
up
as admin 'sudo -n install -d -o root -g wheel -m 755 /usr/local/libexec/emu-guest && sudo -n tee /usr/local/libexec/emu-guest/provision.sh >/dev/null' \
  <"$repo/vm/host/guest/provision.sh"
p() { as admin "sudo -n /bin/bash /usr/local/libexec/emu-guest/provision.sh $*" && echo "ok: provision.sh ${1}"; }
p admin-home admin
p network
p signing
p zshenv
p agent-user admin "'$(cat "$work/agent_ed25519.pub")'"
p sshd-config admin
p agent-login
p guest-pf
p admin-lock admin
as admin 'sudo -n test ! -e /etc/emu/admin-password-kept && echo "ok: admin password not kept"
  for u in admin agent; do sysadminctl -secureTokenStatus $u; done; diskutil apfs listUsers /'
down
up
sleep 60
as agent 'id; launchctl print "gui/$(id -u)/com.apple.testmanagerd" >/dev/null 2>&1 && echo "ok: testmanagerd" || echo "no testmanagerd (no Xcode here)"'
as admin 'stat -f "console %Su" /dev/console; pgrep -lx "Setup Assistant" || echo "ok: no Setup Assistant"; pgrep -lx Dock
  for u in admin agent; do sysadminctl -secureTokenStatus $u; done'
down
