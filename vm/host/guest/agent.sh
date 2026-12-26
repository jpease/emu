#!/bin/bash
# The golden image's agent-side steps. emu streams this file over ssh as the guest user agent
# (`bash -s -- VERB ARGS`): during `emu vm golden provision`, and for the in-guest checks of `emu vm doctor`. It changes
# nothing outside the agent's own account. Everything runs from main, called on the last line, so no command reads
# the rest of the script from stdin. Bash 3.2 compatible.
#   simulator RUNTIME   print the UDID of the agent's one simulator device agent-iphone, creating it on RUNTIME (a
#                       runtime identifier) as the newest numbered iPhone type RUNTIME accepts when there is not
#                       exactly one device of that name; extra ones are deleted, because two devices with one name
#                       break name= destinations
#   watch RUNTIME       print the UDID of the agent's one watch device agent-watch, creating it on RUNTIME (a watchOS
#                       runtime identifier) as the newest numbered Apple Watch Series type RUNTIME accepts, like
#                       simulator, and pairing it with agent-iphone (xcodebuild's watch app destinations want a pair);
#                       a pairing the runtimes refuse is reported on stderr, not fatal
#   check ADMIN_HOME    the golden checks, one ok: or FAIL: line each; exit 1 when any failed. They include every
#                       runtime and tool of /etc/emu/manifest: each runtime listed by simctl, each tool's commands on
#                       PATH at /usr/local/bin, root-owned, not agent-writable, and its version probe printing its pin,
#                       and loginwindow set to log the agent in to its desktop at boot
#                       and sshd offering only publickey, /etc/ssh/emu-keys root-owned and not agent-writable, and
#                       no sudo for the agent (#199)
#                       and the admin's Setup Assistant password gone: a FAIL: line when the admin kept it
#                       (/etc/emu/admin-password-kept, provision.sh admin-lock; #348)
#                       and the guest's own pf filter loaded at this boot: inbound only from the host, so another
#                       guest on the bridge cannot connect (provision.sh guest-pf; design 5.7). `emu vm doctor` shows
#                       it, as it runs this check in a freshly booted clone
#                       and, only when the manifest says the base allows UI automation, that macOS still does and that
#                       the display is kept awake (provision.sh display-awake; #390)
#   desktop SECONDS     wait up to SECONDS for testmanagerd in the agent's desktop (Aqua) session, which the golden
#                       logs in at boot; one ok: or FAIL: line, exit 1 on FAIL. `emu vm doctor` runs it in a freshly
#                       booted clone; provisioning cannot, as its own boot predates the auto-login setting
set -euo pipefail

NAME=agent-iphone
WATCH_NAME=agent-watch
SIM_FILE=/etc/emu/agent-simulator
PROXY=http://127.0.0.1:3128
GUEST_PF_CONF=/etc/emu/guest-pf.conf
GUEST_PF_LOADED=/var/run/emu-guest-pf
MANIFEST=/etc/emu/manifest
LOGIN_PREFS=/Library/Preferences/com.apple.loginwindow
KCPASSWORD=/etc/kcpassword
KEYS_DIR=/etc/ssh/emu-keys
ADMIN_KEPT=/etc/emu/admin-password-kept
# A session's tool runs with /usr/local/bin first (toolScript in internal/driver/vm); so do the checks.
PATH=/usr/local/bin:$PATH

fail() { echo "agent: error: $*" >&2; exit 1; }

# udids_named [NAME]: the UDIDs of the agent's devices called NAME (default $NAME).
udids_named() {
  local n=${1:-$NAME}
  xcrun simctl list devices | sed -n "s/^ *$n (\([0-9A-F-]\{36\}\)) .*/\1/p"
}

simulator() {
  local rt=$1 udids types type u
  udids=$(udids_named)
  if [ -n "$udids" ] && [ "$(printf '%s\n' "$udids" | wc -l | tr -d ' ')" -eq 1 ]; then
    printf '%s\n' "$udids"
    return
  fi
  for u in $udids; do xcrun simctl delete "$u"; done
  # Newest first by number: the listing's own order changes between Xcode versions (Xcode 27 lists iPhone 7 last),
  # and a runtime refuses device types it does not support ("Incompatible device").
  types=$(xcrun simctl list devicetypes | sed -n 's/^iPhone \([0-9][0-9]*\) (\(com\.apple\.[^)]*\))$/\1 \2/p' | sort -rn | cut -d' ' -f2)
  [ -n "$types" ] || fail "no iPhone device type in this Xcode"
  for type in $types; do
    if xcrun simctl create "$NAME" "$type" "$rt" 2>/dev/null; then
      return
    fi
  done
  fail "$rt accepts none of the numbered iPhone device types: $(printf '%s\n' "$types" | tr '\n' ' ')"
}

# watch RUNTIME: see the header.
watch() {
  local rt=$1 udids types type u phone
  udids=$(udids_named "$WATCH_NAME")
  if [ -n "$udids" ] && [ "$(printf '%s\n' "$udids" | wc -l | tr -d ' ')" -eq 1 ]; then
    u=$udids
  else
    for u in $udids; do xcrun simctl delete "$u"; done
    # Newest series first, the larger case first: "Apple Watch Series 11 (46mm)" is what the repos' destinations name.
    types=$(xcrun simctl list devicetypes | sed -n 's/^Apple Watch Series \([0-9][0-9]*\) (\([0-9][0-9]*\)mm) (\(com\.apple\.[^)]*\))$/\1 \2 \3/p' | sort -k1,1rn -k2,2rn | cut -d' ' -f3)
    [ -n "$types" ] || fail "no Apple Watch Series device type in this Xcode"
    u=
    for type in $types; do
      if u=$(xcrun simctl create "$WATCH_NAME" "$type" "$rt" 2>/dev/null); then
        break
      fi
      u=
    done
    [ -n "$u" ] || fail "$rt accepts none of the Apple Watch Series device types: $(printf '%s\n' "$types" | tr '\n' ' ')"
  fi
  phone=$(udids_named | sed -n 1p)
  if [ -z "$phone" ]; then
    echo "agent: warning: no $NAME to pair $WATCH_NAME with" >&2
  elif ! xcrun simctl list pairs | grep -qF -- "$u"; then
    xcrun simctl pair "$u" "$phone" >&2 || echo "agent: warning: could not pair $WATCH_NAME with $NAME" >&2
  fi
  printf '%s\n' "$u"
}

check() {
  local admin_home=$1 bad=0 domains other udid
  ok() { echo "ok: $*"; }
  no() { echo "FAIL: $*"; bad=1; }

  if ls "$admin_home" >/dev/null 2>&1; then no "agent can list $admin_home"; else ok "agent cannot list $admin_home"; fi

  domains=$(scutil --dns | sed -n 's/^ *search domain\[[0-9]*\] : //p' | sort -u)
  other=$(printf '%s\n' "$domains" | grep -v -x -e invalid -e '' || true)
  if [ -z "$other" ]; then
    ok "scutil --dns shows no inherited search domain"
  else
    no "scutil --dns shows search domain(s): $(printf '%s\n' "$other" | tr '\n' ' ')"
  fi

  if [ "$(id -gn)" = staff ]; then no "agent's primary group is staff"; else ok "agent's primary group is $(id -gn)"; fi
  if dsmemberutil checkmembership -U "$(id -un)" -G admin | grep -q 'is a member'; then
    no "agent is an admin"
  else
    ok "agent is not an admin"
  fi

  if [ "${HTTPS_PROXY:-}" = "$PROXY" ] && [ "${HTTP_PROXY:-}" = "$PROXY" ]; then
    ok "proxy variables point at $PROXY"
  else
    no "proxy variables: HTTPS_PROXY=${HTTPS_PROXY:-} HTTP_PROXY=${HTTP_PROXY:-}"
  fi
  if [ -n "${XCODE_XCCONFIG_FILE:-}" ] && [ -f "$XCODE_XCCONFIG_FILE" ]; then
    ok "XCODE_XCCONFIG_FILE is $XCODE_XCCONFIG_FILE"
  else
    no "XCODE_XCCONFIG_FILE is unset or missing"
  fi

  udid=$(cat "$SIM_FILE" 2>/dev/null || true)
  if [ -n "$udid" ] && [ "$(udids_named)" = "$udid" ]; then
    ok "simulator $NAME is $udid"
  else
    no "simulator: $SIM_FILE holds '${udid}', agent's $NAME devices: $(udids_named | tr '\n' ' ')"
  fi
  check_login
  check_guest_pf
  check_ssh_auth
  check_admin_password
  check_manifest
  return "$bad"
}

# check_login: loginwindow logs the agent in to its desktop at boot (provision.sh agent-login), so testmanagerd, which
# a macOS-destination `xcodebuild test` needs, runs. It reports through check's ok and no.
check_login() {
  local user kc=missing
  user=$(defaults read "$LOGIN_PREFS" autoLoginUser 2>/dev/null || true)
  [ ! -e "$KCPASSWORD" ] || kc=present
  if [ "$user" = "$(id -un)" ] && [ "$kc" = present ]; then
    ok "the desktop logs $user in at boot"
  else
    no "desktop auto-login: autoLoginUser is '${user}', $KCPASSWORD is $kc"
  fi
}

# check_guest_pf: provision.sh guest-pf-load, run by a LaunchDaemon at every boot as root, records in GUEST_PF_LOADED
# (under /var/run, so cleared at boot) that the guest's pf anchor holds the rules of GUEST_PF_CONF and pf is enabled.
# The agent cannot read pf's own state, so it reads that record, root-owned, and the rules file it names. It reports
# through check's ok and no.
check_guest_pf() {
  if [ "$(cat "$GUEST_PF_LOADED" 2>/dev/null || true)" = loaded ] && [ "$(stat -f %u "$GUEST_PF_LOADED")" = 0 ] &&
    [ "$(stat -f %u "$GUEST_PF_CONF")" = 0 ] && [ ! -w "$GUEST_PF_CONF" ]; then
    ok "the guest's pf filter is loaded this boot: inbound only from the host"
  else
    no "no pf filter: another guest may connect (no root-owned $GUEST_PF_LOADED)
  try: emu vm golden provision"
  fi
}

# check_admin_password: provision.sh admin-lock records in ADMIN_KEPT that the admin kept its Setup Assistant password
# (it holds the SecureToken and admin-setup.sh did not replace it). That password plus the admin's NOPASSWD sudo rule
# is guest root one local `su` away, keys-only sshd or not, so it fails. It reports through check's ok and no.
check_admin_password() {
  if [ -f "$ADMIN_KEPT" ]; then
    no "the admin keeps its Setup Assistant password: delete vm_dir/base.bundle first
  try: emu vm golden create"
  else
    ok "the golden's admin password was replaced by one nobody keeps"
  fi
}

# check_ssh_auth: sshd lists only publickey for a login that offers nothing, the key directory is root's alone, and the
# agent has no sudo (provision.sh sshd-config). It reports through check's ok and no.
check_ssh_auth() {
  local methods d
  methods=$(ssh -o PreferredAuthentications=none -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o LogLevel=ERROR 127.0.0.1 true 2>&1 </dev/null | sed -n 's/.*Permission denied (\(.*\))\..*/\1/p' | head -n 1 || true)
  if [ "$methods" = publickey ]; then ok "sshd offers only publickey"; else no "sshd offers '${methods}', not only publickey"; fi
  if [ -d "$KEYS_DIR" ] && [ "$(stat -f %u "$KEYS_DIR")" = 0 ] && [ ! -w "$KEYS_DIR" ]; then
    ok "$KEYS_DIR is root-owned and not agent-writable"
  else
    no "$KEYS_DIR is missing, not root-owned or agent-writable"
  fi
  if sudo -n true >/dev/null 2>&1; then no "agent can sudo"; else ok "agent cannot sudo"; fi
}

# desktop SECONDS: testmanagerd answers lookups only in a desktop session, which loginwindow starts some seconds into a
# boot; the ssh login's own session (Background) has none.
desktop() {
  local limit=$1 uid i=0
  [[ "$limit" =~ ^[0-9]+$ ]] || fail "desktop: SECONDS is not a number: $limit"
  uid=$(id -u)
  while ! launchctl print "gui/$uid/com.apple.testmanagerd" >/dev/null 2>&1; do
    if [ "$i" -ge "$limit" ]; then
      echo "FAIL: no testmanagerd in the agent's desktop session (gui/$uid) after ${limit}s"
      return 1
    fi
    sleep 1
    i=$((i + 1))
  done
  echo "ok: testmanagerd is in the agent's desktop session (gui/$uid)"
}

# check_ui_automation: a macOS UI test can start, and can still activate its app after a long wait. launchd may have
# started caffeinate only just now. It reports through check's ok and no.
check_ui_automation() {
  local state i=0
  state=$(automationmodetool 2>&1 || true)
  case "$state" in
    *"DOES NOT REQUIRE user authentication"*) ok "macOS UI tests need no password" ;;
    *) no "macOS UI tests cannot start; automationmodetool printed '$(printf '%s' "$state" | tr '\n' ' ')'" ;;
  esac
  while :; do
    state=$(pmset -g assertions 2>&1 || true)
    if [[ "$state" =~ PreventUserIdleDisplaySleep[[:space:]]+1 ]]; then
      ok "the display is kept awake"
      return 0
    fi
    [ "$i" -lt 10 ] || break
    sleep 1
    i=$((i + 1))
  done
  no "the display can sleep, and the desktop then locks"
}

# check_manifest: these lines of the golden's manifest (tab-separated, "-" for an empty field):
#   ui-automation on
#   runtime PLATFORM VERSION BUILD IDENTIFIER
#   tool    KIND NAME VERSION COMMANDS CHECK-ARGS SHA256
# It reports through check's ok and no.
check_manifest() {
  local kind a b c d e f rts
  if [ ! -f "$MANIFEST" ]; then
    no "$MANIFEST is missing"
    return 0
  fi
  if [ -w /usr/local/bin ]; then no "agent can write /usr/local/bin"; else ok "agent cannot write /usr/local/bin"; fi
  rts=$(xcrun simctl list runtimes 2>/dev/null || true)
  while IFS=$'\t' read -r kind a b c d e f; do
    case "$kind" in
      ui-automation) check_ui_automation ;;
      runtime)
        if printf '%s\n' "$rts" | grep -qF -- "$d"; then ok "$a simulator runtime $b ($c)"; else no "$a simulator runtime $b ($c, $d) is not available"; fi
        if [ "$a" = watchOS ]; then
          if [ "$(udids_named "$WATCH_NAME" | wc -l | tr -d ' ')" -eq 1 ]; then ok "simulator $WATCH_NAME exists"; else no "simulator: agent's $WATCH_NAME devices: $(udids_named "$WATCH_NAME" | tr '\n' ' ')"; fi
        fi
        ;;
      tool) check_tool "$b" "$c" "$d" "$e" ;;
    esac
  done <"$MANIFEST"
  : "$f"
}

# check_tool NAME VERSION COMMANDS CHECK-ARGS
check_tool() {
  local name=$1 version=$2 cmds=$3 args=$4 cmd p out first=""
  for cmd in $cmds; do
    p=$(command -v "$cmd" || true)
    if [ "$p" != "/usr/local/bin/$cmd" ]; then
      no "$name: $cmd resolves to '${p}', not /usr/local/bin/$cmd"
      continue
    fi
    if [ -w "$p" ] || [ "$(stat -f %u "$p")" != 0 ] || [ "$(stat -L -f %u "$p")" != 0 ]; then
      no "$name: $p is agent-writable or not root-owned"
      continue
    fi
    [ -n "$first" ] || first=$p
  done
  [ -n "$first" ] || return 0
  if [ "$args" = - ]; then
    ok "$name $version installed"
    return 0
  fi
  # shellcheck disable=SC2086 # the check arguments are words without spaces
  out=$("$first" $args </dev/null 2>&1 | head -n 5 || true)
  case "$out" in
    *"$version"*) ok "$name $version" ;;
    *) no "$name: '$first $args' printed '$(printf '%s\n' "$out" | head -n 1)', not $version" ;;
  esac
}

main() {
  local verb=${1:-}
  [ $# -gt 0 ] && shift
  case "$verb:$#" in
    simulator:1) simulator "$1" ;;
    watch:1) watch "$1" ;;
    check:1) check "$1" ;;
    desktop:1) desktop "$1" ;;
    *) fail "usage: agent.sh simulator RUNTIME | watch RUNTIME | check ADMIN_HOME | desktop SECONDS" ;;
  esac
}

main "$@"
