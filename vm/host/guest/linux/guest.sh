#!/bin/bash
# emu's Linux guest, at run time (docs/design/vm-driver.md 10). provision.sh installs this file root-owned as
# /usr/local/libexec/emu-guest/guest.sh. Every verb runs as root: the golden's seed runs seal, and emu runs the others
# over ssh as admin with `sudo -n`. Written to parse under bash 3.2 too, like the other guest scripts.
#   seal         the golden's first boot, from cloud-init's runcmd: after the seed's keys are in place, disable
#                cloud-init for every later boot, empty /etc/machine-id (each clone makes its own) and delete
#                cloud-init's copies of the seed, which hold the host's private key; the seed then powers the guest off
#   session-id   this boot's session identity from stdin (64 hex digits), written to /run/emu/session-id (root-owned,
#                644, gone at the next boot; DECISIONS D-393); then replace the host key every clone of the golden
#                shares with a fresh one and print its public key: sshd presents it from the next connection on, and
#                emu pins it for the rest of the boot. A second call with the same identity only prints the key; one
#                with another is refused
#   check        the image checks, one ok: or FAIL: line each; exit 1 when any failed: the pinned versions of
#                /etc/emu/manifest installed, sshd's settings, the keys root-owned, no sudo for the agent, sshd on
#                vsock alone, the console getty, sshd-keygen and systemd-ssh-generator masked, cloud-init sealed, no
#                network device, the guest filter loaded, cgroup v2, and Docker: dockerd started (and stopped again
#                when it was not running), overlayfs
#                storage, cgroup v2, the proxy setting, a container run on the default bridge from an image made of
#                the guest's own /usr/bin/true, and what the agent's rootless engine needs (DECISIONS D-470): the
#                rootless extras, newuidmap/newgidmap, slirp4netns, the agent's subordinate ids alone, and unprivileged
#                user namespaces allowed (no AppArmor restriction on them)
set -euo pipefail

SID_DIR=/run/emu
SID=$SID_DIR/session-id
HOST_KEY=/etc/ssh/ssh_host_ed25519_key
KEYS_DIR=/etc/ssh/emu-keys
MANIFEST=/etc/emu/manifest
PROXY=http://127.0.0.1:3128
CHECK_IMAGE=emu-check:latest

fail() { echo "guest: error: $*" >&2; exit 1; }
root() { [ "$(id -u)" -eq 0 ] || fail "$1 needs root"; }

seal() {
  root seal
  [ -s "$HOST_KEY" ] && [ -s "$HOST_KEY.pub" ] || fail "the seed left no ed25519 host key"
  local u
  for u in admin agent; do [ -s "$KEYS_DIR/$u" ] || fail "the seed left no key for $u"; done
  rm -f /etc/ssh/ssh_host_rsa_key* /etc/ssh/ssh_host_ecdsa_key*
  touch /etc/cloud/cloud-init.disabled
  : >/etc/machine-id
  rm -f /var/lib/dbus/machine-id
  rm -f /var/lib/cloud/instance/user-data.txt* /var/lib/cloud/instance/cloud-config.txt \
    /var/lib/cloud/instance/obj.pkl /var/lib/cloud/instances/*/user-data.txt* \
    /var/lib/cloud/instances/*/cloud-config.txt /var/lib/cloud/instances/*/obj.pkl
}

# session_id: see the header. Calls run one at a time (a lock in /run), so two cannot both rotate the key. The host key
# is made beside the old one and renamed over it, private key last, so sshd never reads half a key; each connection's
# sshd reads it afresh.
session_id() {
  root session-id
  local id
  IFS= read -r id || true
  [[ "$id" =~ ^[0-9a-f]{64}$ ]] || fail "the session identity is not 64 hex digits"
  install -d -o root -g root -m 755 "$SID_DIR"
  # 600: an account that could open the lock could hold it and stall the call.
  umask 077
  exec 9>/run/emu.lock
  flock 9
  if [ -e "$SID" ]; then
    [ "$(cat "$SID")" = "$id" ] || fail "this boot holds another session identity"
    cat "$HOST_KEY.pub"
    return
  fi
  rm -f "$HOST_KEY.emu-new" "$HOST_KEY.emu-new.pub"
  ssh-keygen -q -t ed25519 -N '' -C emu-session -f "$HOST_KEY.emu-new" </dev/null >/dev/null
  chmod 600 "$HOST_KEY.emu-new"
  chmod 644 "$HOST_KEY.emu-new.pub"
  mv -f "$HOST_KEY.emu-new.pub" "$HOST_KEY.pub"
  mv -f "$HOST_KEY.emu-new" "$HOST_KEY"
  # Recorded last: a call that failed before here leaves no identity, and the next call makes the key again.
  printf '%s\n' "$id" >"$SID.new"
  chmod 644 "$SID.new"
  mv -f "$SID.new" "$SID"
  cat "$HOST_KEY.pub"
}

FAILED=0
ok() { echo "ok: $*"; }
bad() { echo "FAIL: $*"; FAILED=1; }
# expect WHAT GOT WANT
expect() { if [ "$2" = "$3" ]; then ok "$1: $2"; else bad "$1: $2 (want $3)"; fi; }

# sshd_value KEY: the values sshd -T reports for KEY, one line per value joined by spaces.
sshd_value() {
  printf '%s\n' "$SSHD_T" | awk -v k="$1" '$1 == k { $1 = ""; sub(/^ /, ""); v = v sep $0; sep = " " } END { print v }'
}

check_versions() {
  local p want got
  [ -s "$MANIFEST" ] || { bad "$MANIFEST is missing"; return; }
  for p in docker-ce docker-ce-cli docker-ce-rootless-extras containerd.io docker-buildx-plugin docker-compose-plugin; do
    want=$(awk -v p="$p" '$1 == p { print $2 }' "$MANIFEST")
    got=$(dpkg-query -W -f '${Version}' "$p" 2>/dev/null || true)
    expect "$p" "$got" "$want"
  done
  expect "image assets" "$(awk '$1 == "assets" { print $2 }' "$MANIFEST" | grep -cE '^[0-9a-f]{16}$')" 1
}

check_sshd() {
  local f owner
  SSHD_T=$(/usr/sbin/sshd -T 2>/dev/null || true)
  [ -n "$SSHD_T" ] || { bad "sshd -T printed nothing"; return; }
  expect "sshd permitrootlogin" "$(sshd_value permitrootlogin)" no
  expect "sshd passwordauthentication" "$(sshd_value passwordauthentication)" no
  expect "sshd kbdinteractiveauthentication" "$(sshd_value kbdinteractiveauthentication)" no
  expect "sshd authenticationmethods" "$(sshd_value authenticationmethods)" publickey
  expect "sshd authorizedkeysfile" "$(sshd_value authorizedkeysfile)" "$KEYS_DIR/%u"
  expect "sshd allowusers" "$(sshd_value allowusers)" "admin agent"
  # Any listen address on those ports, which GatewayPorts no keeps on the loopback.
  expect "sshd permitlisten" "$(sshd_value permitlisten)" "*:3128 *:3129 *:3130 *:3131 *:3132"
  expect "sshd gatewayports" "$(sshd_value gatewayports)" no
  expect "sshd allowstreamlocalforwarding" "$(sshd_value allowstreamlocalforwarding)" local
  expect "sshd hostkey" "$(sshd_value hostkey)" "$HOST_KEY"
  owner=$(stat -c '%U:%G %a' "$KEYS_DIR")
  expect "$KEYS_DIR" "$owner" "root:root 755"
  for f in "$KEYS_DIR"/*; do
    [ -f "$f" ] || { bad "$KEYS_DIR holds no keys"; continue; }
    expect "$f" "$(stat -c '%U:%G %a' "$f")" "root:root 644"
  done
}

check_accounts() {
  local out
  out=$(sudo -n -l -U agent 2>&1 || true)
  case "$out" in
    *"not allowed to run sudo"*) ok "the agent has no sudo" ;;
    *) bad "the agent may run sudo: $out" ;;
  esac
  expect "the agent's groups" "$(id -Gn agent)" agent
  expect "the agent's password" "$(getent shadow agent | cut -d: -f2)" '*'
  expect "the admin's password" "$(getent shadow admin | cut -d: -f2)" '*'
}

check_units() {
  expect "emu-sshd-vsock.socket" "$(systemctl is-active emu-sshd-vsock.socket 2>/dev/null || true)" active
  expect "ssh.service" "$(systemctl is-enabled ssh.service 2>/dev/null || true)" masked
  expect "ssh.socket" "$(systemctl is-enabled ssh.socket 2>/dev/null || true)" masked
  expect "serial-getty@hvc0" "$(systemctl is-enabled serial-getty@hvc0.service 2>/dev/null || true)" masked
  expect "sshd-keygen" "$(systemctl is-enabled sshd-keygen.service 2>/dev/null || true)" masked
  expect "systemd-ssh-generator" "$(readlink /etc/systemd/system-generators/systemd-ssh-generator || true)" /dev/null
  expect "cloud-init" "$(test -e /etc/cloud/cloud-init.disabled && echo disabled || echo enabled)" disabled
  expect "the kernel console" "$(grep -o 'console=hvc0' /proc/cmdline | head -n 1)" console=hvc0
  if grep -rlsq 'PRIVATE KEY' /var/lib/cloud; then
    bad "cloud-init's state still holds a private key"
  else
    ok "cloud-init's state holds no private key"
  fi
}

check_filter() {
  local rules i nics=
  for i in /sys/class/net/*; do if [ -e "$i/device" ]; then nics="$nics ${i##*/}"; fi; done
  expect "network devices beside lo" "$([ -e /sys/class/net/lo ] && echo "lo$nics")" lo
  expect "emu-guest-filter.service" "$(systemctl is-active emu-guest-filter.service 2>/dev/null || true)" active
  rules=$(nft list table inet emu_guest 2>/dev/null || true)
  expect "guest filter input policy" "$(printf '%s\n' "$rules" | grep -c 'hook input priority filter - 10; policy drop;')" 1
  expect "guest filter output policy" "$(printf '%s\n' "$rules" | grep -c 'hook output priority filter - 10; policy drop;')" 1
  expect "cgroup filesystem" "$(stat -fc %T /sys/fs/cgroup)" cgroup2fs
}

# check_docker: dockerd started if it is not running, and stopped again afterwards.
check_docker() {
  local was out tar libs
  was=$(systemctl is-active docker.service 2>/dev/null || true)
  if ! systemctl start docker.service; then
    bad "dockerd does not start: $(journalctl -u docker.service -n 5 --no-pager 2>&1 | tr '\n' ' ')"
    return
  fi
  out=$(docker info --format '{{.Driver}} {{.CgroupVersion}} {{.CgroupDriver}} {{.HTTPProxy}} {{.HTTPSProxy}}' 2>&1 || true)
  expect "docker info" "$out" "overlayfs 2 systemd $PROXY $PROXY"
  expect "docker security options" "$(docker info --format '{{join .SecurityOptions " "}}' 2>&1 | grep -oE 'apparmor|seccomp|cgroupns' | sort | tr '\n' ' ')" "apparmor cgroupns seccomp "
  # An image of /usr/bin/true and the libraries it loads, made here: the guest reaches no registry.
  libs=$(ldd /usr/bin/true | grep -oE '/[^ ]+' | sed 's|^/||')
  tar=$(mktemp /tmp/emu-check.XXXXXX)
  # shellcheck disable=SC2086 # one path per word
  tar -C / -chf "$tar" usr/bin/true $libs
  if ! out=$(docker import "$tar" "$CHECK_IMAGE" 2>&1); then
    bad "docker import: $out"
  elif out=$(docker run --rm "$CHECK_IMAGE" /usr/bin/true 2>&1); then
    ok "a container runs on the default bridge"
  else
    bad "a container does not run: $out"
  fi
  docker image rm -f "$CHECK_IMAGE" >/dev/null 2>&1 || true
  rm -f "$tar"
  check_rootless
  if [ "$was" != active ]; then
    systemctl stop docker.service docker.socket containerd.service || bad "dockerd does not stop"
  fi
}

# check_rootless: what the agent's rootless engine needs (D-470).
check_rootless() {
  local f v
  for f in /usr/bin/dockerd-rootless.sh /usr/bin/rootlesskit /usr/bin/slirp4netns; do
    if [ -x "$f" ]; then ok "$f"; else bad "$f is missing"; fi
  done
  # uidmap's helpers are set-user-ID root as Debian ships them, with no file capabilities on top: nothing wider.
  for f in /usr/bin/newuidmap /usr/bin/newgidmap; do
    expect "$f" "$(stat -c '%a %U:%G' "$f" 2>&1)" "4755 root:root"
    expect "$f capabilities" "$(/usr/sbin/getcap "$f" 2>&1)" ""
  done
  expect "/etc/subuid" "$(cat /etc/subuid 2>/dev/null)" "agent:100000:65536"
  expect "/etc/subgid" "$(cat /etc/subgid 2>/dev/null)" "agent:100000:65536"
  for f in /proc/sys/kernel/unprivileged_userns_clone /proc/sys/kernel/apparmor_restrict_unprivileged_userns; do
    [ -r "$f" ] || continue
    v=$(cat "$f")
    case "$f" in
      *clone) expect "${f#/proc/sys/}" "$v" 1 ;;
      *) expect "${f#/proc/sys/}" "$v" 0 ;;
    esac
  done
}

check() {
  root check
  check_versions
  check_sshd
  check_accounts
  check_units
  check_filter
  check_docker
  return "$FAILED"
}

main() {
  local verb=${1:-}
  [ $# -gt 0 ] && shift
  case "$verb:$#" in
    seal:0) seal ;;
    session-id:0) session_id ;;
    check:0) check ;;
    *) fail "usage: guest.sh seal|session-id|check (see the header)" ;;
  esac
}

main "$@"
