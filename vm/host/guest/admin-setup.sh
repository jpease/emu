#!/bin/bash
# The guest's half of `emu vm golden create`, run with sudo from the admin account Setup Assistant made. On macOS 27 emu
# runs it over ssh with --password-stdin; otherwise the owner runs it by hand in the new guest's Terminal, from the share
# emu passes to that boot (emu prints the exact command). It reads admin.pub and ui-automation from beside itself and:
#   1. adds that key to the admin account's ~/.ssh/authorized_keys (0700/0600);
#   2. gives the admin account passwordless sudo in /etc/sudoers.d/emu-admin (root:wheel 440, after visudo -c), so
#      `emu vm golden provision` can run as root over ssh with BatchMode;
#   3. replaces the admin's password, set in Setup Assistant, with 128 random bits nobody keeps (#348). It needs the old
#      one, typed by the owner or, with --password-stdin, as the first line of standard input, because the Setup
#      Assistant's account holds the SecureToken and root cannot reset its password without it.
#      /etc/emu/admin-password-replaced then names the admin, so `emu vm golden provision` knows; that sudo rule and key
#      are how emu logs in from then on;
#   4. (done before 3, so a failure leaves the password alone) creates the SSH host keys if sshd has not yet and writes
#      the guest's ed25519 host key to host_ed25519.pub beside itself. emu pins that key: it never trusts a key it first
#      saw over the network. Run by hand, it then writes the admin's short name to admin-name and waits up to 30 seconds
#      for emu to answer in admin-kept that it holds both, so that a later `golden create` can finish without the
#      password. After 3 it writes the name to admin-user, which tells emu the step is done;
#   5. (done before 3, which removes the password it needs) when ui-automation says on, has macOS allow UI automation
#      without a password from then on (#390). Run by hand, the owner approves that in macOS's dialog. With
#      --password-stdin macOS has logged the admin in to the desktop at boot, and takes that login as the approval;
#   6. with --password-stdin, ends that automatic login and deletes the password macOS kept for it.
# Remote Login stays the owner's switch in System Settings; this script only says when it looks off. Rerunning it
# changes nothing more and asks for no password. Bash 3.2 compatible.
set -euo pipefail

REPLACED=/etc/emu/admin-password-replaced
KCPASSWORD=/etc/kcpassword # the automatic login's password, in an encoding that hides nothing

fail() { echo "admin-setup: error: $*" >&2; exit 1; }

# replace_password ADMIN TRIES: ADMIN's password replaced by 128 random bits, with the old one read from stdin; TRIES
# failed tries fail, and so does an old one that still works. A change given the old password keeps ADMIN's SecureToken.
# dscl takes both passwords as arguments; at this step the guest has no login account but ADMIN to read them. REPLACED,
# written last, names ADMIN: a rerun asks nothing.
replace_password() {
  local old new i
  if [ "$(cat "$REPLACED" 2>/dev/null)" = "$1" ]; then return 0; fi
  new=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  [ ${#new} -eq 32 ] || fail "no random password from /dev/urandom"
  for ((i = 1; i <= $2; i++)); do
    [ ! -t 0 ] || printf "admin-setup: %s's Setup Assistant password (replaced by one nobody keeps): " "$1" >&2
    IFS= read -r -s old || fail "no password read"
    [ ! -t 0 ] || echo >&2
    if dscl . -passwd "/Users/$1" "$old" "$new"; then
      ! dscl . -authonly "$1" "$old" >/dev/null 2>&1 || fail "$1's old password still works"
      install -d -o root -g wheel -m 755 "$(dirname "$REPLACED")"
      printf '%s\n' "$1" >"$REPLACED.new"
      chmod 644 "$REPLACED.new"
      mv -f "$REPLACED.new" "$REPLACED"
      sync # emu may cut the VM's power from here on: the record must not be lost where the new password is kept
      return 0
    fi
    echo "admin-setup: warning: $1's password was not changed (try $i of $2)" >&2
  done
  fail "$1's password was not replaced; run the command again"
}

# ensure_host_key: sshd makes the host keys when it first runs, so on a guest where Remote Login was just switched on
# and nothing has connected they may not exist yet. `ssh-keygen -A` creates every missing default host key in /etc/ssh
# (root-owned, 0600/0644), which are the files sshd then uses. The key is the base's; provision.sh replaces each
# clone's per boot.
ensure_host_key() {
  local pub=/etc/ssh/ssh_host_ed25519_key.pub
  [ -s "$pub" ] || ssh-keygen -A >&2 || fail "could not create the SSH host keys (ssh-keygen -A failed)"
  [ -s "$pub" ] || fail "$pub is missing and ssh-keygen -A did not create it"
}

# await_host ADMIN DIR TRIES: name ADMIN in DIR/admin-name and wait TRIES seconds for emu to repeat the name in
# DIR/admin-kept, which it does once it holds it with the host key. No answer fails, with the password untouched.
await_host() {
  local i
  printf '%s\n' "$1" >"$2/.admin-name.new"
  mv -f "$2/.admin-name.new" "$2/admin-name"
  for ((i = 0; i < $3; i++)); do
    if [ "$(cat "$2/admin-kept" 2>/dev/null)" = "$1" ]; then return 0; fi
    sleep 1
  done
  fail "emu did not answer; $1's password is unchanged
  run emu vm golden create again, then this command in the new window"
}

# ui_allowed ADMIN: whether UI automation needs no password. automationmodetool refuses to run as root. Standard input may
# hold the password replace_password reads next, so the tool does not get it.
ui_allowed() {
  local state
  state=$(sudo -u "$1" automationmodetool 2>&1 </dev/null || true)
  case "$state" in *"DOES NOT REQUIRE user authentication"*) return 0 ;; esac
  return 1
}

# allow_ui_automation ADMIN: see 5. A refused dialog, or none, fails with ADMIN's password untouched, so the owner can
# run the tool and then this script again. Once it is allowed, a rerun asks nothing.
allow_ui_automation() {
  if ui_allowed "$1"; then return 0; fi
  echo "admin-setup: approve macOS's dialog to allow UI automation, with $1's password
  no dialog after a few seconds: press Control-C, then run this without sudo and start this script again:
    automationmodetool enable-automationmode-without-authentication" >&2
  sudo -u "$1" automationmodetool enable-automationmode-without-authentication >&2 || true
  ui_allowed "$1" || fail "UI automation is not allowed yet; $1's password is unchanged
  run this without sudo, approve the dialog, then start this script again:
    automationmodetool enable-automationmode-without-authentication"
}

# allow_ui_from_desktop ADMIN SECONDS LOG: see 5, with nobody at the desktop. The password that logged ADMIN in counts as
# an administrator's approval once, for a few minutes, so in that session the tool opens no dialog. It fails at once until
# the session is up, and is run again. One that waits has macOS's dialog open: it is stopped after SECONDS.
allow_ui_from_desktop() {
  local uid i pid=
  uid=$(id -u "$1")
  for ((i = 0; i < $2; i++)); do
    if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
      if ui_allowed "$1"; then return 0; fi
      launchctl asuser "$uid" sudo -u "$1" automationmodetool enable-automationmode-without-authentication >"$3" 2>&1 &
      pid=$!
    fi
    sleep 1
  done
  kill "$pid" 2>/dev/null || true
  cat "$3" >&2
  ui_allowed "$1" || fail "macOS did not take the login as approval of UI automation within $2 seconds
  a slow start can miss the few minutes it counts for; another run may work"
}

# forget_auto_login: no account logs in by itself any more, and the password macOS kept for that is gone.
forget_auto_login() {
  local prefs=/Library/Preferences/com.apple.loginwindow
  rm -f "$KCPASSWORD"
  defaults delete "$prefs" autoLoginUser 2>/dev/null || true
  if [ -e "$KCPASSWORD" ] || defaults read "$prefs" autoLoginUser >/dev/null 2>&1; then
    fail "the automatic login could not be turned off"
  fi
}

stdin=
case "$*" in
  '') ;;
  --password-stdin) stdin=1 ;;
  *) fail "usage: admin-setup.sh [--password-stdin]" ;;
esac
[ "$(id -u)" -eq 0 ] || fail "run it with sudo from the admin account"
admin=${SUDO_USER:-}
[ -n "$admin" ] && [ "$admin" != root ] || fail "run it with sudo from the admin account, not as root"
dir=$(cd "$(dirname "$0")" && pwd)
key=$(head -n 1 "$dir/admin.pub")
case "$key" in "ssh-ed25519 "*) ;; *) fail "$dir/admin.pub is not an ed25519 public key" ;; esac
home=$(dscl . -read "/Users/$admin" NFSHomeDirectory | awk '{print $2}')
[ -d "$home" ] || fail "no home directory for $admin"

group=$(id -gn "$admin")
install -d -o "$admin" -g "$group" -m 700 "$home/.ssh"
auth="$home/.ssh/authorized_keys"
touch "$auth"
grep -qxF "$key" "$auth" || printf '%s\n' "$key" >>"$auth"
chown "$admin:$group" "$auth"
chmod 600 "$auth"

rule="/etc/sudoers.d/emu-admin"
printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$admin" >"/etc/sudoers.d/.emu-admin.new"
chown root:wheel /etc/sudoers.d/.emu-admin.new
chmod 440 /etc/sudoers.d/.emu-admin.new
visudo -cqf /etc/sudoers.d/.emu-admin.new || { rm -f /etc/sudoers.d/.emu-admin.new; fail "the sudoers rule does not parse"; }
mv -f /etc/sudoers.d/.emu-admin.new "$rule"

if ! launchctl print system/com.openssh.sshd >/dev/null 2>&1; then
  echo "admin-setup: warning: Remote Login looks off; turn it on in System Settings > General > Sharing" >&2
fi

# Everything that can fail for the guest's sake comes before the password is replaced.
ensure_host_key
cp /etc/ssh/ssh_host_ed25519_key.pub "$dir/.host_ed25519.pub.new"
mv -f "$dir/.host_ed25519.pub.new" "$dir/host_ed25519.pub"

if [ "$(head -n 1 "$dir/ui-automation")" = on ]; then
  if [ -n "$stdin" ]; then allow_ui_from_desktop "$admin" 120 "$dir/ui-automation.log"
  else allow_ui_automation "$admin"; fi
fi

# With --password-stdin emu already holds the password and the host key: there is nothing to wait for.
if [ -n "$stdin" ]; then
  replace_password "$admin" 1
  forget_auto_login
else
  await_host "$admin" "$dir" 30
  replace_password "$admin" 3 </dev/tty
fi

printf '%s\n' "$admin" >"$dir/.admin-user.new"
mv -f "$dir/.admin-user.new" "$dir/admin-user"
echo "admin-setup: done. Host key emu pins:"
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
