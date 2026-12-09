#!/bin/bash
# spike/pf-guest-anchor.sh: TEMPORARY host pf rules for the #62 macOS VM spike. Run by the owner with sudo only:
#
#   sudo spike/pf-guest-anchor.sh up GUEST_IP:PROFILE [GUEST_IP:PROFILE ...]   e.g. up 192.168.64.7:llm
#   sudo spike/pf-guest-anchor.sh status
#   sudo spike/pf-guest-anchor.sh down
#
# What `up` changes on the host, and nothing else:
#   1. Loads rules into the pf anchor "com.apple/100.EmuVMGuest" (filter and rdr rules). The stock /etc/pf.conf
#      main ruleset already evaluates every com.apple/* child anchor (anchor and rdr-anchor "com.apple/*"); `up`
#      checks that and refuses to run without it. It never loads, flushes or edits the main ruleset, /etc/pf.conf or
#      any other anchor.
#   2. Takes one pf enable reference with `pfctl -E` (pf may already be on) and stores the token in
#      /var/run/emu-vm-guest-pf.token. A rerun of `up` reuses it.
#   3. Records the loaded guests in /var/run/emu-vm-guest-pf.guests.
#   4. Kills pf states whose source is a listed guest, so no connection the guest opened before `up` survives.
#   No LaunchDaemon, no sudoers, no file outside /var/run. Anchors and /var/run do not survive a reboot.
#
# Rules per guest address G (vmnet NAT subnet 192.168.64.0/24; the host is 192.168.64.1 on the bridge):
#   - rdr: TCP from G to 192.168.64.1:3128 goes to the host proxy on 127.0.0.1, at the profile's port: llm -> the
#     emu-proxy llm listener (the port base: EMU_PORT_BASE, default 3128), dev -> the swift listener (base+2, default
#     3130); the container-only dev listener 3129 is not published on the host. sudo drops EMU_PORT_BASE from the
#     environment, so pass it on the command line: `sudo EMU_PORT_BASE=4000 spike/pf-guest-anchor.sh up ...`.
#     The proxy publishes on host loopback only, so the guest has no other way to reach it. Every guest uses the
#     same proxy address, http://192.168.64.1:3128; its profile is set here, per guest address.
#   - pass: that redirected TCP; DHCP from G to the host's bootpd (UDP 68 -> 67), so the lease renews; replies to
#     SSH the host opens to G:22 (the management channel; an `ssh -R` proxy tunnel rides inside it).
#   - block (drop): everything else G sends over IPv4: internet, LAN, DNS (including the NAT resolver
#     192.168.64.1:53), ICMP, and every other host port (the host's sshd answers on 192.168.64.1:22 otherwise).
#   - IPv6: every IPv6 packet arriving on bridge100 is dropped, from any guest, listed or not. A guest gets only a
#     ULA on the bridge's /64 and no IPv6 default route, so IPv6 reaches only the host (and its dual-stack
#     listeners); pf cannot tie a guest's IPv6 addresses to G. Host-to-guest management is IPv4. bridge100 is the
#     interface vmnet creates for the first NAT VM; start the VM before `up` if pf refuses the name. `up` dry-runs
#     the rules (`pfctl -n`) and loads nothing when they do not parse.
#   Not covered: guest-to-guest traffic inside the subnet is bridged at layer 2 and may not reach pf.
#
# `down` removes all of it: flushes the anchor's filter and rdr rules, kills states from the listed guests,
# releases only its own enable reference (`pfctl -X TOKEN`, never `pfctl -d`: pf stays on if anything else holds a
# reference) and deletes the two /var/run files.
#
# SSH sessions to a guest that were open before `up` have no pf state and stall; reconnect after `up`.
set -euo pipefail

ANCHOR="com.apple/100.EmuVMGuest"
TOKEN=/var/run/emu-vm-guest-pf.token
GUESTS=/var/run/emu-vm-guest-pf.guests
PFCTL=/sbin/pfctl
HOST=192.168.64.1
GUEST_PORT=3128

die() { echo "pf-guest-anchor: $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run with sudo"
case "${SUDO_USER:-}" in ''|root) die "run with sudo from the owner's account, not as root directly" ;; esac

# port_base: EMU_PORT_BASE (1024-65533, as emu accepts it), else the default 3128, as emu's proxy publishes it.
port_base() {
  local b="${EMU_PORT_BASE:-}"
  [ -n "$b" ] || { echo 3128; return; }
  case "$b" in 0*|*[!0-9]*) die "EMU_PORT_BASE: bad number $b: 1024 to 65533" ;; esac
  [ "${#b}" -le 5 ] && [ "$b" -ge 1024 ] && [ "$b" -le 65533 ] || die "EMU_PORT_BASE: bad number $b: 1024 to 65533"
  echo "$b"
}

# check_spec SPEC: checks one "IP:PROFILE" argument.
check_spec() {
  local ip="${1%%:*}" prof="${1#*:}" last
  case "$ip" in 192.168.64.*) ;; *) die "guest address must be in 192.168.64.0/24: $1" ;; esac
  last="${ip#192.168.64.}"
  case "$last" in ''|0*|*[!0-9]*) die "bad guest address: $1" ;; esac
  [ "$last" -ge 2 ] && [ "$last" -le 254 ] || die "bad guest address: $1"
  case "$prof" in llm|dev) ;; *) die "profile must be llm or dev: $1" ;; esac
}

rules() {
  local llm swift spec ip prof port
  llm="$(port_base)"
  swift=$((llm + 2))
  echo "# Loaded by spike/pf-guest-anchor.sh (#62 spike, temporary)."
  for spec in "$@"; do
    ip="${spec%%:*}"; prof="${spec#*:}"
    port="$llm"; [ "$prof" = dev ] && port="$swift"
    echo "rdr inet proto tcp from $ip to $HOST port $GUEST_PORT -> 127.0.0.1 port $port"
  done
  for spec in "$@"; do
    ip="${spec%%:*}"; prof="${spec#*:}"
    port="$llm"; [ "$prof" = dev ] && port="$swift"
    echo "pass out quick inet proto tcp from any to $ip port 22 keep state"
    echo "pass in quick inet proto udp from $ip port 68 to any port 67 keep state"
    echo "pass in quick inet proto tcp from $ip to 127.0.0.1 port $port keep state"
    echo "block drop in quick inet from $ip to any"
  done
  echo "block drop in quick on bridge100 inet6 all"
}

main_has_anchor_points() {
  # Captured first: `pfctl | grep -q` under pipefail fails with SIGPIPE when grep exits early.
  local filter nat
  filter="$($PFCTL -sr 2>/dev/null || true)"
  nat="$($PFCTL -sn 2>/dev/null || true)"
  case "$filter" in *'anchor "com.apple/*"'*) ;; *) return 1 ;; esac
  case "$nat" in *'rdr-anchor "com.apple/*"'*) ;; *) return 1 ;; esac
}

kill_guest_states() {
  local spec
  [ -s "$GUESTS" ] || return 0
  while read -r spec; do
    [ -n "$spec" ] && $PFCTL -k "${spec%%:*}" >/dev/null 2>&1 || true
  done < "$GUESTS"
}

up() {
  local spec tmp out tok
  [ $# -ge 1 ] || die "usage: up GUEST_IP:PROFILE [GUEST_IP:PROFILE ...]"
  for spec in "$@"; do check_spec "$spec"; done
  main_has_anchor_points || die "the main pf ruleset lacks anchor/rdr-anchor \"com.apple/*\"; not touching it (see /etc/pf.conf)"
  tmp="$(mktemp)"
  rules "$@" > "$tmp"
  if ! $PFCTL -n -a "$ANCHOR" -f "$tmp" 2>&1; then rm -f "$tmp"; die "pf rejected the rules (nothing loaded)"; fi
  if [ ! -s "$TOKEN" ]; then
    out="$($PFCTL -E 2>&1)"
    tok="$(printf '%s\n' "$out" | sed -n 's/^Token *: *//p' | head -1)"
    case "$tok" in ''|*[!0-9]*) rm -f "$tmp"; die "pfctl -E gave no token: $out" ;; esac
    echo "$tok" > "$TOKEN"
  fi
  $PFCTL -a "$ANCHOR" -f "$tmp" || { rm -f "$tmp"; die "loading the anchor failed; run: sudo $0 down"; }
  rm -f "$tmp"
  printf '%s\n' "$@" > "$GUESTS"
  kill_guest_states
  echo "loaded $ANCHOR for: $*"
  status
}

down() {
  local tok
  $PFCTL -a "$ANCHOR" -F rules >/dev/null 2>&1 || true
  $PFCTL -a "$ANCHOR" -F nat >/dev/null 2>&1 || true
  kill_guest_states
  if [ -s "$TOKEN" ]; then
    tok="$(cat "$TOKEN")"
    case "$tok" in ''|*[!0-9]*) ;; *) $PFCTL -X "$tok" >/dev/null 2>&1 || true ;; esac
  fi
  rm -f "$TOKEN" "$GUESTS"
  echo "removed $ANCHOR rules, guest states and this script's pf enable reference"
  status
}

status() {
  local info
  info="$($PFCTL -s info 2>/dev/null || true)"
  printf '%s\n' "$info" | grep 'Status:' || true
  echo "token file: $( [ -s "$TOKEN" ] && cat "$TOKEN" || echo none)"
  echo "guests: $( [ -s "$GUESTS" ] && tr '\n' ' ' < "$GUESTS" || echo none)"
  echo "--- $ANCHOR rdr rules"
  $PFCTL -a "$ANCHOR" -sn 2>/dev/null || true
  echo "--- $ANCHOR filter rules (with counters)"
  $PFCTL -a "$ANCHOR" -sr -v 2>/dev/null || true
  echo "--- states involving 192.168.64.0/24"
  info="$($PFCTL -ss 2>/dev/null || true)"
  printf '%s\n' "$info" | grep '192\.168\.64\.' || true
}

case "${1:-}" in
  up) shift; up "$@" ;;
  down) down ;;
  status) status ;;
  *) die "usage: sudo $0 up GUEST_IP:PROFILE [...] | down | status" ;;
esac
