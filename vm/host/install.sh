#!/bin/bash
# Installs or removes the macOS VM route's host setup: the root-owned pf helper vm-pf and the sudoers rule that runs
# it. Run by `emu vm install` and `emu vm uninstall`, which pass the arguments; it runs itself again with sudo.
#   install RULE   1. copies vm-pf (beside this script) to /usr/local/libexec/emu-vm/vm-pf, root:wheel 755, in a
#                     root:wheel 755 directory, once `bash -n` accepts the copy
#                  2. writes RULE, the sudoers text emu generated for the invoking user (`vm-pf up`, `vm-pf down`,
#                     `vm-pf check`, `vm-pf neighbours` and `vm-pf proxy` as exact command lines), to
#                     /etc/sudoers.d/emu-vm,
#                     root:wheel 440, once `visudo -c` accepts it alone; if sudo's whole configuration then fails
#                     `visudo -c`, the rule is removed again
#   uninstall      refused while vm-pf's rules are loaded; removes the sudoers rule, then the helper and its directory
# Each file is written beside its target under a dotted name and renamed into place: sudo skips names containing a
# dot, so it never reads a partial rule, and a running vm-pf keeps its file. The grant is written only once the helper
# is in place, and removed before it. Nothing else on the host changes: no pf rules, no LaunchDaemon (vm-pf loads its
# rules only while an emu VM runs). Bash 3.2 compatible.
set -euo pipefail
usage() { echo "usage: install.sh install RULE | uninstall" >&2; exit 2; }
case "${1:-}:$#" in install:2|uninstall:1) ;; *) usage ;; esac
[ "$(id -u)" -eq 0 ] || exec sudo "$0" "$@"
: "${SUDO_USER:?run via sudo from your own account}"
SRC="$(cd "$(dirname "$0")" && pwd)"
DIR=/usr/local/libexec/emu-vm
HELPER="$DIR/vm-pf"
SUDOERS=/etc/sudoers.d/emu-vm

fail() { echo "install: $*" >&2; exit 1; }

install_helper() {
  install -d -o root -g wheel -m 755 /usr/local/libexec "$DIR"
  install -o root -g wheel -m 755 "$SRC/vm-pf" "$HELPER.new"
  /bin/bash -n "$HELPER.new" || { rm -f "$HELPER.new"; fail "vm-pf does not parse; $HELPER unchanged"; }
  mv -f "$HELPER.new" "$HELPER"
}

# write_sudoers RULE
write_sudoers() {
  (umask 077; printf '%s' "$1" > "$SUDOERS.new")
  visudo -cf "$SUDOERS.new" || { rm -f "$SUDOERS.new"; fail "visudo rejected the rule; $SUDOERS unchanged"; }
  chown root:wheel "$SUDOERS.new"
  chmod 440 "$SUDOERS.new"
  mv -f "$SUDOERS.new" "$SUDOERS"
  visudo -c >/dev/null || { rm -f "$SUDOERS"; fail "sudo's configuration does not parse with the rule; removed $SUDOERS"; }
}

uninstall() {
  local rc=0
  if [ -x "$HELPER" ]; then
    "$HELPER" check >/dev/null 2>&1 || rc=$?
    [ "$rc" = 3 ] || fail "vm-pf's pf rules are loaded or partly removed (vm-pf check exit $rc); stop every emu VM, then run: sudo $HELPER down"
  fi
  rm -f "$SUDOERS" "$SUDOERS.new"
  rm -f "$HELPER" "$HELPER.new"
  if [ -d "$DIR" ]; then rmdir "$DIR"; fi
  echo "removed $SUDOERS and $HELPER"
}

case "$1" in
  install)
    install_helper
    write_sudoers "$2"
    echo "installed $HELPER and $SUDOERS: $SUDO_USER may run vm-pf up, down, check, neighbours and proxy as root"
    "$HELPER" check || true ;;
  uninstall) uninstall ;;
esac
