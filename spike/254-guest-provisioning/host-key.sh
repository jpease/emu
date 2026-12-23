#!/bin/bash
# Spike #254: print the guest's ed25519 SSH host key, read from the VM's own disk and not over the network.
#   host-key.sh BUNDLE WORKDIR
# Works while the VM runs: it reads an APFS clone of Disk.img, attached read-only as the calling user (no root).
# The clone and the mount are gone when it returns. Exit 3: the key is not on the disk yet.
set -euo pipefail
work=$2/host-key.$$
mkdir -m 700 "$work"
dev=
cleanup() {
  if [ -n "$dev" ]; then hdiutil detach -quiet "$dev" || hdiutil detach -quiet -force "$dev"; fi
  rm -f "$work/disk.img"
  rmdir "$work/mnt" "$work"
}
trap cleanup EXIT
mkdir "$work/mnt"
cp -c "$1/Disk.img" "$work/disk.img"
out=$(hdiutil attach -readonly -nomount -imagekey diskimage-class=CRawDiskImage "$work/disk.img")
dev=$(awk '$2 == "GUID_partition_scheme" {print $1}' <<<"$out")
[ -n "$dev" ] || { echo "host-key: no partition map in: $out" >&2; exit 1; }
data=
for c in $(awk '$2 ~ /^EF57347C-/ {print $1}' <<<"$out"); do
  v=$(diskutil apfs list -plist "$c" | plutil -convert json -o - - |
    jq -r '.Containers[].Volumes[] | select(.Roles == ["Data"]) | .DeviceIdentifier')
  data=$data$v
done
[ -n "$data" ] || { echo "host-key: no Data volume in: $out" >&2; exit 1; }
diskutil mount readOnly nobrowse -mountPoint "$work/mnt" "$data" >&2
f=$work/mnt/private/etc/ssh/ssh_host_ed25519_key.pub
ls -ln "$work/mnt/private/etc/ssh" >&2 || true
ls -ln "$work/mnt/private/var/db/.AppleSetupDone" >&2 || true
rc=0
if [ -s "$f" ]; then cat "$f"; else rc=3; fi
diskutil unmount "$work/mnt" >&2
exit "$rc"
