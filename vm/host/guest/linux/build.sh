#!/bin/bash
# Builds emu's Linux guest image offline from the pinned inputs of image.env (docs/design/vm-driver.md 10, DECISIONS
# D-390). Run as root on an arm64 Linux host: the release workflow's ubuntu-24.04-arm runner, or a privileged arm64
# container (`just linux-image OUT`). Nothing boots: the image is customised in a chroot.
#   build.sh OUT ASSETS [BASE]
# ASSETS is the image's asset digest (`go run ./ci/image-assets emu-linux`). BASE is a local copy of the pinned Debian
# tarball; without it the tarball is downloaded. Steps:
#   1. the tarball checked against its pinned sha512 and sha256, and its disk.raw against its sha256;
#   2. Docker's repository key downloaded and refused unless its primary key has the pinned fingerprint;
#   3. the root and EFI partitions loop-mounted, with /proc, /sys, /dev and a /run of its own (resolv.conf for apt);
#      services are kept from starting (policy-rc.d);
#   4. provision.sh ASSETS in the chroot;
#   5. everything unmounted, the root file system's free blocks trimmed (holes in the sparse disk) and checked;
#   6. OUT/disk.tar.xz (disk.raw, sparse, fixed owner and time), OUT/manifest and OUT/packages (the image's
#      /etc/emu/manifest and /etc/emu/packages), and OUT/assets.
# Needs curl, gpg, sfdisk, losetup, mount, unshare, e2fsck, fstrim, tar and xz.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=vm/host/guest/linux/image.env
. "$HERE/image.env"
ROOT_TYPE=B921B045-1DF0-41C3-AF44-4C6F280D3FAE # Linux root (arm64)
ESP_TYPE=C12A7328-F81F-11D2-BA4B-00A0C93EC93B  # EFI system partition

fail() { echo "build: error: $*" >&2; exit 1; }

WORK=
LOOPS=()
MNT=
# cleanup: the trap. The chroot has the host's /dev and /sys bind-mounted under WORK, so WORK is deleted only once
# nothing is mounted under it (a lazy unmount when a plain one fails), and never across a file system boundary.
cleanup() {
  local l
  if [ -n "$MNT" ]; then umount -R "$MNT" 2>/dev/null || umount -R -l "$MNT" 2>/dev/null || true; fi
  for l in ${LOOPS[@]+"${LOOPS[@]}"}; do losetup -d "$l" 2>/dev/null || true; done
  [ -n "$WORK" ] || return 0
  if awk -v w="$WORK" '$5 == w || index($5, w "/") == 1 { found = 1 } END { exit !found }' /proc/self/mountinfo; then
    echo "build: warning: $WORK still has mounts under it; left in place" >&2
    return 0
  fi
  rm -rf --one-file-system "$WORK"
}

# sum ALGO WANT FILE: FILE's digest is WANT.
sum() {
  local got
  got=$("$1sum" "$3" | cut -d' ' -f1)
  [ "$got" = "$2" ] || fail "$3: $1 is $got, not the pinned $2"
}

base() {
  if [ -n "${1:-}" ]; then
    cp "$1" "$WORK/base.tar.xz"
  else
    curl -q --fail --silent --show-error --location --proto =https --proto-redir =https -o "$WORK/base.tar.xz" "$DEBIAN_URL"
  fi
  sum sha512 "$DEBIAN_SHA512" "$WORK/base.tar.xz"
  sum sha256 "$DEBIAN_SHA256" "$WORK/base.tar.xz"
  tar -xJf "$WORK/base.tar.xz" -C "$WORK" disk.raw
  rm -f "$WORK/base.tar.xz"
  sum sha256 "$DEBIAN_RAW_SHA256" "$WORK/disk.raw"
}

# docker_key DEST: Docker's repository key, refused unless it holds exactly one primary key, the pinned one.
docker_key() {
  local home fprs
  curl -q --fail --silent --show-error --location --proto =https --proto-redir =https -o "$1" "$DOCKER_KEY_URL"
  home=$(mktemp -d)
  fprs=$(GNUPGHOME=$home gpg --batch --show-keys --with-colons "$1" | awk -F: '$1 == "pub" { p = 1; next } $1 == "fpr" && p { print $10; p = 0 }')
  rm -rf "$home"
  [ "$fprs" = "$DOCKER_KEY_FPR" ] || fail "Docker's repository key is $fprs, not the pinned $DOCKER_KEY_FPR"
}

# part TYPE: "start size" in sectors of the disk's partition of that type.
part() {
  local p
  p=$(sfdisk -d "$WORK/disk.raw" | grep -i "type=$1" || true)
  [ "$(printf '%s\n' "$p" | grep -c .)" -eq 1 ] || fail "disk.raw has not exactly one partition of type $1"
  printf '%s\n' "$p" | sed -E 's/.*start= *([0-9]+), *size= *([0-9]+).*/\1 \2/'
}

# loop TYPE: a loop device over that partition, appended to LOOPS (so not in a subshell: cleanup must see it).
loop() {
  local p s n
  p=$(part "$1")
  read -r s n <<<"$p"
  LOOPS+=("$(losetup --find --show --offset $((s * 512)) --sizelimit $((n * 512)) "$WORK/disk.raw")")
}

mount_image() {
  local root esp
  loop "$ROOT_TYPE"
  loop "$ESP_TYPE"
  root=${LOOPS[0]}
  esp=${LOOPS[1]}
  MNT=$WORK/root
  mkdir "$MNT"
  mount "$root" "$MNT"
  mount "$esp" "$MNT/boot/efi"
  mount -t proc proc "$MNT/proc"
  mount --rbind /sys "$MNT/sys"
  mount --make-rslave "$MNT/sys"
  mount --rbind /dev "$MNT/dev"
  mount --make-rslave "$MNT/dev"
  # The image's resolv.conf links into /run (systemd-resolved); a /run of the build's own holds the host's for apt.
  mount -t tmpfs -o mode=755 tmpfs "$MNT/run"
  mkdir -p "$MNT/run/systemd/resolve"
  cp -L /etc/resolv.conf "$MNT/run/systemd/resolve/stub-resolv.conf"
  [ ! -e "$MNT/usr/sbin/policy-rc.d" ] || fail "the base has a policy-rc.d already"
  printf '#!/bin/sh\nexit 101\n' >"$MNT/usr/sbin/policy-rc.d"
  chmod 755 "$MNT/usr/sbin/policy-rc.d"
}

provision() {
  local in=/var/tmp/emu-linux
  [ ! -e "$MNT$in" ] || fail "the base has $in already"
  cp -R "$HERE" "$MNT$in"
  docker_key "$MNT$in/docker.asc"
  chroot "$MNT" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/root TERM=dumb /bin/bash "$in/provision.sh" "$1"
  rm -rf "$MNT$in" "$MNT/usr/sbin/policy-rc.d"
  cp "$MNT/etc/emu/manifest" "$MNT/etc/emu/packages" "$OUT/"
}

unmount_image() {
  local root=${LOOPS[0]} esp=${LOOPS[1]}
  umount -R "$MNT/run" "$MNT/dev" "$MNT/sys" "$MNT/proc"
  fstrim "$MNT"
  umount "$MNT/boot/efi" "$MNT"
  MNT=
  e2fsck -fn "$root" >/dev/null || fail "the root file system does not check clean"
  losetup -d "$root" "$esp"
  LOOPS=()
}

pack() {
  tar --sparse --format=gnu --owner=0 --group=0 --numeric-owner --mtime=@0 -C "$WORK" -cf - disk.raw |
    xz -6 -T2 >"$OUT/disk.tar.xz.partial"
  mv -f "$OUT/disk.tar.xz.partial" "$OUT/disk.tar.xz"
  printf '%s\n' "$1" >"$OUT/assets"
}

main() {
  [ $# -eq 2 ] || [ $# -eq 3 ] || fail "usage: build.sh OUT ASSETS [BASE]"
  [[ "$2" =~ ^[0-9a-f]{16}$ ]] || fail "ASSETS is not 16 hex digits: $2"
  [ "$(id -u)" -eq 0 ] || fail "run it as root (it loop-mounts the image)"
  [ "$(uname -m)" = aarch64 ] || fail "run it on arm64: the image's packages run in its chroot"
  local c
  for c in curl gpg sfdisk losetup unshare e2fsck fstrim xz; do
    command -v "$c" >/dev/null || fail "$c is missing"
  done
  mkdir -p "$1"
  OUT=$(cd "$1" && pwd)
  WORK=$(mktemp -d "${TMPDIR:-/var/tmp}/emu-linux.XXXXXX")
  trap cleanup EXIT
  base "${3:-}"
  mount_image
  provision "$2"
  unmount_image
  pack "$2"
  echo "build: $OUT/disk.tar.xz for assets $2"
}

main "$@"
