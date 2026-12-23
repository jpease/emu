#!/bin/bash
# Spike #254: run the unchanged vm/host/guest/admin-setup.sh in the provisioned guest over ssh, with the host key
# already pinned by host-key.sh, so the password goes only to the guest that holds that key.
#   ssh-setup.sh WORKDIR IP USER REPO     (WORKDIR has known_hosts, admin_ed25519[.pub] and password, all 0600)
set -euo pipefail
work=$1 ip=$2 user=$3 repo=$4
export PW_FILE=$work/password
cat >"$work/askpass" <<'A'
#!/bin/sh
exec cat "$PW_FILE"
A
chmod 700 "$work/askpass"
opts=(-F /dev/null -o "UserKnownHostsFile=$work/known_hosts" -o GlobalKnownHostsFile=/dev/null
  -o StrictHostKeyChecking=yes -o HostKeyAlias=emu-vm-golden -o HostKeyAlgorithms=ssh-ed25519 -o CheckHostIP=no
  -o UpdateHostKeys=no -o IdentityAgent=none -o IdentitiesOnly=yes -o ConnectTimeout=5 -o ServerAliveInterval=15
  -o ServerAliveCountMax=4 -o NumberOfPasswordPrompts=1)
pw_ssh() {
  SSH_ASKPASS="$work/askpass" SSH_ASKPASS_REQUIRE=force \
    ssh "${opts[@]}" -o PubkeyAuthentication=no -l "$user" "$ip" "$@"
}
tar -cf - -C "$repo/vm/host/guest" admin-setup.sh -C "$work" admin.pub |
  pw_ssh 'umask 077 && mkdir -p emu-setup && tar -xf - -C emu-setup'
# admin-setup.sh reads the old password from the guest's terminal, so this answers its two prompts as they appear.
mkfifo "$work/answers"
: >"$work/admin-setup.log"
answer() {
  local prompt i
  for prompt in 'SUDO-PW:' 'nobody keeps): '; do
    for ((i = 0; ; i++)); do
      grep -qF "$prompt" "$work/admin-setup.log" && break
      [ "$i" -lt 120 ] || { echo "ssh-setup: no prompt '$prompt'" >&2; return 1; }
      sleep 0.5
    done
    cat "$work/password"
  done
}
answer >"$work/answers" &
pw_ssh -tt 'sudo -p "SUDO-PW:" /bin/bash emu-setup/admin-setup.sh' <"$work/answers" >"$work/admin-setup.log"
wait $!
cat "$work/admin-setup.log"
key_ssh() { ssh "${opts[@]}" -i "$work/admin_ed25519" -o BatchMode=yes -o PasswordAuthentication=no -l "$user" "$ip" "$@"; }
echo "== key login, sudo rule, state"
# shellcheck disable=SC2016 # expanded in the guest
key_ssh 'sudo -n true && echo sudo-ok; sw_vers; id; sysadminctl -secureTokenStatus "$USER"
  ls -ln /etc/sudoers.d/emu-admin /etc/ssh/ssh_host_ed25519_key.pub /var/db/.AppleSetupDone
  cat emu-setup/admin-user; pgrep -lx "Setup Assistant" || echo no-setup-assistant; stat -f "console %Su" /dev/console'
key_ssh 'cat emu-setup/host_ed25519.pub' >"$work/host-key.guest"
key_ssh 'cat emu-setup/admin-user' >"$work/admin-user"
key_ssh sw_vers | awk '/ProductVersion/ {v = $2} /BuildVersion/ {print v, $2}' >"$work/guest-macos"
echo "== the old password no longer opens the account"
if pw_ssh true 2>/dev/null; then echo "FAIL: it does"; exit 1; else echo refused; fi
echo "== clean shutdown"
key_ssh 'rm -r emu-setup; sudo -n shutdown -h now' || true
