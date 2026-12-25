#!/bin/bash
# emu's Linux guest image, inside the image (docs/design/vm-driver.md 10, DECISIONS D-390). build.sh runs this file
# as root in a chroot of the pinned Debian base, with this directory copied beside it and Docker's verified repository
# key as docker.asc in it; nothing in the image runs, it only gets files and packages:
#   provision.sh ASSETS
# ASSETS is the asset digest of vm/host/guest/linux (the image's name in linux-image.pin), recorded in the manifest.
#   - git, Git LFS, curl, the CA certificates and procps from the pinned snapshot, which a session needs (D-404);
#   - Docker Engine at the pinned versions of image.env, held there by apt pins, with nftables from the pinned Debian
#     snapshot; dockerd and containerd do not start at boot (a session that needs Docker starts them, #111), and
#     dockerd's proxy is the session's tunnel, 127.0.0.1:3128;
#   - rootless Docker for the agent (DECISIONS D-470): Docker's rootless extras at the engine's pinned version, and
#     uidmap and slirp4netns from the pinned snapshot; the agent's subordinate ids 100000-165535 (and no one else's);
#   - the accounts: admin (uid 1001, passwordless sudo: emu's login for root steps) and agent (uid 1000, as in the
#     session image; no sudo, in no group but its own), neither with a password; their keys come from the golden's
#     seed into the root-owned /etc/ssh/emu-keys/USER (D-391);
#   - files/: the sshd drop-in, cloud-init's settings, the console on hvc0, Docker's proxy, the proxy environment, the
#     guest filter and its unit (D-392), sshd's vsock units (D-565), /run/emu (D-393) and the admin's sudo rule;
#   - no network configuration: the VM has no network device (D-565);
#   - the units: the guest filter and ssh over vsock on; ssh over TCP, serial-getty@hvc0, sshd-keygen and the wait for a
#     network masked (the console has no input; host keys come only from the seed); Docker, unattended upgrades and the
#     apt timers off;
#   - guest.sh as /usr/local/libexec/emu-guest/guest.sh;
#   - no host keys, an empty /etc/machine-id, no cloud-init state, no apt lists;
#   - /etc/emu/manifest (the pins and the installed versions) and /etc/emu/packages (every package, sorted).
# Runs under Debian's bash; written to parse under bash 3.2 too, like the other guest scripts.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=vm/host/guest/linux/image.env
. "$HERE/image.env"
FILES=$HERE/files
GUEST=/usr/local/libexec/emu-guest/guest.sh
KEYRING=/etc/apt/keyrings/docker.asc
DOCKER_PKGS="docker-ce=$DOCKER_CE_VERSION docker-ce-cli=$DOCKER_CE_VERSION docker-ce-rootless-extras=$DOCKER_CE_VERSION containerd.io=$CONTAINERD_VERSION docker-buildx-plugin=$DOCKER_BUILDX_VERSION docker-compose-plugin=$DOCKER_COMPOSE_VERSION"
# What the agent's rootless engine needs besides Docker's rootless extras (D-470): newuidmap and newgidmap for its user
# namespace's id maps, and slirp4netns for its network. From the pinned snapshot.
ROOTLESS_PKGS="uidmap slirp4netns"
# What a session's workspace scripts and self-check run (DECISIONS D-404): git and Git LFS for the clone, curl and the
# CA certificates for the proxy checks, procps for the tool script's process-group cleanup. From the pinned snapshot.
SESSION_PKGS="git git-lfs curl ca-certificates procps"

fail() { echo "provision: error: $*" >&2; exit 1; }

# put SRC DEST MODE: SRC installed as DEST, root-owned, MODE.
put() { install -D -o root -g root -m "$3" "$1" "$2"; }

# apt_build ARGS...: apt-get with only the build's sources: the pinned Debian snapshot and Docker's repository. The
# image's own sources (deb.debian.org) would resolve whatever is newest today.
apt_build() {
  apt-get -q -o Dir::Etc::SourceList="$HERE/build.list" -o Dir::Etc::SourceParts="$HERE/no-parts" \
    -o Acquire::Check-Valid-Until=false -o APT::Install-Recommends=false -o Dpkg::Options::=--force-confold "$@"
}

packages() {
  local snap=https://snapshot.debian.org/archive
  put "$HERE/docker.asc" "$KEYRING" 644
  mkdir -p "$HERE/no-parts"
  printf '%s\n' \
    "deb $snap/debian/$DEBIAN_SNAPSHOT trixie main" \
    "deb $snap/debian/$DEBIAN_SNAPSHOT trixie-updates main" \
    "deb $snap/debian-security/$DEBIAN_SNAPSHOT trixie-security main" \
    "deb [arch=arm64 signed-by=$KEYRING] $DOCKER_REPO trixie stable" >"$HERE/build.list"
  apt_build update
  # shellcheck disable=SC2086 # one word per package=version
  apt_build install -y $DOCKER_PKGS $SESSION_PKGS $ROOTLESS_PKGS
  # shellcheck disable=SC2046,SC2086 # one word per package name
  apt-mark hold $(printf '%s\n' $DOCKER_PKGS | sed 's/=.*//') >/dev/null
  apt-get clean
  rm -rf /var/lib/apt/lists/* "$HERE/build.list" "$HERE/no-parts"
  # Docker's repository for the image's own apt, pinned to the installed versions.
  printf '%s\n' 'Types: deb' "URIs: $DOCKER_REPO" 'Suites: trixie' 'Components: stable' 'Architectures: arm64' \
    "Signed-By: $KEYRING" >/etc/apt/sources.list.d/docker.sources
  chmod 644 /etc/apt/sources.list.d/docker.sources
  local p
  for p in $DOCKER_PKGS; do
    printf 'Package: %s\nPin: version %s\nPin-Priority: 1001\n\n' "${p%%=*}" "${p#*=}"
  done >/etc/apt/preferences.d/emu-docker
  chmod 644 /etc/apt/preferences.d/emu-docker
}

# account NAME UID: a user and group NAME with that id, a bash shell and a home only it reads, no password (not
# locked: sshd under PAM still takes its key), in no other group.
account() {
  getent group "$1" >/dev/null || groupadd -g "$2" "$1"
  getent passwd "$1" >/dev/null || useradd -m -u "$2" -g "$1" -s /bin/bash -c "emu $1" "$1"
  [ "$(id -u "$1")" = "$2" ] || fail "user $1 exists with another uid"
  [ "$(id -G "$1")" = "$2" ] || fail "user $1 is in another group than its own"
  usermod -p '*' "$1"
  chmod 700 "/home/$1"
}

accounts() {
  account agent 1000
  account admin 1001
  install -d -o root -g root -m 755 /etc/ssh/emu-keys
  # The agent's rootless engine maps its user namespace's ids 1-65536 here (D-470); useradd may have given every
  # account a range, and only the agent's engine needs one.
  printf 'agent:100000:65536\n' >/etc/subuid
  printf 'agent:100000:65536\n' >/etc/subgid
  chmod 644 /etc/subuid /etc/subgid
}

files() {
  put "$FILES/etc/ssh/sshd_config.d/000-emu.conf" /etc/ssh/sshd_config.d/000-emu.conf 644
  put "$FILES/etc/cloud/cloud.cfg.d/90-emu.cfg" /etc/cloud/cloud.cfg.d/90-emu.cfg 644
  put "$FILES/etc/default/grub.d/90-emu.cfg" /etc/default/grub.d/90-emu.cfg 644
  put "$FILES/etc/docker/daemon.json" /etc/docker/daemon.json 644
  put "$FILES/etc/environment" /etc/environment 644
  put "$FILES/etc/emu/guest.nft" /etc/emu/guest.nft 644
  put "$FILES/etc/systemd/system/emu-guest-filter.service" /etc/systemd/system/emu-guest-filter.service 644
  put "$FILES/etc/systemd/system/emu-sshd-vsock.socket" /etc/systemd/system/emu-sshd-vsock.socket 644
  put "$FILES/etc/systemd/system/emu-sshd-vsock@.service" /etc/systemd/system/emu-sshd-vsock@.service 644
  put "$FILES/etc/tmpfiles.d/emu.conf" /etc/tmpfiles.d/emu.conf 644
  visudo -cqf "$FILES/etc/sudoers.d/emu-admin" || fail "the admin's sudo rule does not parse"
  put "$FILES/etc/sudoers.d/emu-admin" /etc/sudoers.d/emu-admin 440
  put "$HERE/guest.sh" "$GUEST" 755
  # Whatever the base configures for a NIC: a VM of emu's has none, and one that did would stay down.
  rm -f /etc/netplan/*.yaml /etc/systemd/network/*.network
  # Checked, not loaded: nft parses the rules in a network namespace of its own.
  unshare --net nft -c -f /etc/emu/guest.nft || fail "nft rejects /etc/emu/guest.nft"
}

units() {
  systemctl enable emu-guest-filter.service emu-sshd-vsock.socket
  systemctl disable ssh.service ssh.socket
  systemctl mask ssh.service ssh.socket serial-getty@hvc0.service sshd-keygen.service systemd-networkd-wait-online.service
  # The generator would listen on vsock port 22 too, without needing the guest filter; emu-sshd-vsock.socket does that.
  install -d -o root -g root -m 755 /etc/systemd/system-generators
  ln -sfn /dev/null /etc/systemd/system-generators/systemd-ssh-generator
  systemctl disable docker.service docker.socket containerd.service unattended-upgrades.service \
    apt-daily.timer apt-daily-upgrade.timer
}

# console: the image's kernel line gets console=hvc0. grub.cfg is edited in place rather than regenerated: update-grub
# in a chroot of a loop device cannot name the root partition the way the image's own grub.cfg does (PARTUUID).
console() {
  local cfg=/boot/grub/grub.cfg
  grep -q 'console=hvc0' "$cfg" || sed -i -E 's|^([[:space:]]*linux[[:space:]]+/boot/vmlinuz-[^[:space:]]+[[:space:]].*)$|\1 console=hvc0|' "$cfg"
  [ "$(grep -cE '^[[:space:]]*linux[[:space:]]+/boot/vmlinuz-' "$cfg")" = "$(grep -cE '^[[:space:]]*linux[[:space:]].*console=hvc0' "$cfg")" ] ||
    fail "$cfg: not every kernel line got console=hvc0"
}

# sshd_check: sshd accepts its configuration, with a throwaway host key where the drop-in names one (reset deletes
# it: the image has none).
sshd_check() {
  local key=/etc/ssh/ssh_host_ed25519_key
  rm -f "$key" "$key.pub"
  ssh-keygen -q -t ed25519 -N '' -f "$key"
  mkdir -p /run/sshd
  /usr/sbin/sshd -t || fail "sshd rejects its configuration"
  rm -f "$key" "$key.pub"
}

# reset: nothing of one machine or build stays in the image. Host keys come from the golden's seed; each boot without
# a machine id makes its own; cloud-init starts from nothing on the golden's first boot. ldconfig's aux-cache (inode
# numbers and times, the one file two builds wrote differently) is remade when needed.
reset() {
  rm -f /etc/ssh/ssh_host_*
  : >/etc/machine-id
  rm -f /var/lib/dbus/machine-id
  cloud-init clean --logs >/dev/null
  rm -rf /var/lib/cloud/* /var/cache/apt/*.bin /var/cache/debconf/*-old /var/lib/dpkg/*-old /var/cache/ldconfig/aux-cache
  find /var/log -type f \( -name '*.log' -o -name 'history.log*' -o -name 'term.log*' \) -exec truncate -s 0 {} +
}

# manifest: /etc/emu/manifest names the image's inputs and the versions they gave; /etc/emu/packages lists every
# installed package. Both root-owned, 644.
manifest() {
  local p v kernel
  install -d -o root -g root -m 755 /etc/emu
  kernel=$(dpkg-query -W -f '${Depends}' linux-image-cloud-arm64 | sed 's/[ ,].*//')
  {
    echo "assets $1"
    echo "base $DEBIAN_URL"
    echo "base-sha512 $DEBIAN_SHA512"
    echo "debian-snapshot $DEBIAN_SNAPSHOT"
    echo "docker-key $DOCKER_KEY_FPR"
    echo "kernel $kernel $(dpkg-query -W -f '${Version}' "$kernel")"
    for p in $DOCKER_PKGS; do
      v=$(dpkg-query -W -f '${Version}' "${p%%=*}")
      [ "$v" = "${p#*=}" ] || fail "${p%%=*} is $v, not the pinned ${p#*=}"
      echo "${p%%=*} $v"
    done
    for p in nftables openssh-server cloud-init systemd $SESSION_PKGS $ROOTLESS_PKGS; do echo "$p $(dpkg-query -W -f '${Version}' "$p")"; done
  } >/etc/emu/manifest
  dpkg-query -W -f '${Package} ${Version} ${Architecture}\n' | LC_ALL=C sort >/etc/emu/packages
  chmod 644 /etc/emu/manifest /etc/emu/packages
}

main() {
  [ $# -eq 1 ] && [[ "$1" =~ ^[0-9a-f]{16}$ ]] || fail "usage: provision.sh ASSETS (16 hex digits)"
  [ "$(id -u)" -eq 0 ] || fail "run it as root, in the image's chroot"
  [ -f "$HERE/docker.asc" ] || fail "$HERE/docker.asc is missing (build.sh verifies it and puts it there)"
  export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8
  packages
  accounts
  files
  units
  console
  sshd_check
  manifest "$1"
  reset
}

main "$@"
