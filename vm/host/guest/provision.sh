#!/bin/bash
# Golden provisioning, guest side (docs/design/vm-driver.md 4.2). `emu vm golden provision` boots a clone of the base
# image, installs this file root-owned as /usr/local/libexec/emu-guest/provision.sh, and runs one verb per ssh call as
# the guest's admin account, under `sudo -n` unless noted. Every verb is idempotent, so provisioning can run again on
# a clone. Bash 3.2 compatible.
#   admin-home ADMIN       chmod 700 on ADMIN's home: every local user is in staff through localaccounts, so the
#                          agent could list it otherwise
#   network                for every enabled network service: search domain "invalid" (a manual value overrides the
#                          one DHCP passes in from the host's network), no DNS servers, and the web and secure web
#                          proxy 127.0.0.1:3128 (the session's ssh -R tunnel), bypassed for localhost, 127.0.0.1 and ::1
#                          (URLSession, unlike curl, ignores NO_PROXY and would send http://localhost to the proxy) and
#                          for macOS's own defaults, *.local and 169.254/16
#   signing                /etc/emu/adhoc.xcconfig: ad-hoc signing as the build default
#   zshenv                 the emu block of /etc/zshenv: the proxy variables and XCODE_XCCONFIG_FILE
#   gemini-settings        /etc/emu-gemini-held-key.json, image/gemini-held-key.json's settings: gemini-cli's api-key
#                          auth, which `-p` needs in a session whose key the host's forwarder holds (the session then
#                          names it in GEMINI_CLI_SYSTEM_SETTINGS_PATH)
#   omp-settings           /etc/emu-omp-settings.yml from stdin, image/omp-settings.yml: omp's settings overlay in
#                          every omp session (PI_CONFIG_FILES), which turns off its update and plugin checks and the
#                          model discovery of providers emu does not configure
#   cargo-config           /Users/.cargo/config.toml from stdin (directory root-owned, 755): cargo's source
#                          replacement, crates.io through emu's registry proxy on the session's tunnel (#243); cargo
#                          reads it in every directory below /Users
#   registry-attributes    /etc/emu-registry.gitattributes from stdin, image/registry.gitattributes: a dev session's
#                          git attributes, uv.lock through the clean filter that maps the registry proxy's URLs back
#                          to PyPI's (driver.RegistryEnv, #243)
#   agent-user ADMIN KEY   group agent (gid 601) and user agent (uid 601, primary group agent, /bin/zsh, no password,
#                          hidden), KEY as its only authorized key, membership in com.apple.access_ssh next to ADMIN;
#                          an existing agent with another primary group is moved to group agent; one with another
#                          uid, or an admin, is refused
#   sshd-config ADMIN      sshd takes public keys only: /etc/ssh/sshd_config.d/000-emu.conf (no passwords, no keyboard-
#                          interactive, no root login, no ~/.ssh/rc) and the keys of ADMIN and agent moved to root-owned
#                          /etc/ssh/emu-keys/USER, which AuthorizedKeysFile names; the per-user authorized_keys are
#                          removed, so a session cannot add a key sshd honours (#199). Needs both accounts
#   admin-lock ADMIN       ADMIN's password replaced by 128 random bits nobody keeps; its key and sudo rule keep working.
#                          Root cannot reset the password of an ADMIN holding a SecureToken (the Setup Assistant's first
#                          account does) without the old one: admin-setup.sh replaced it at `emu vm golden create` and
#                          recorded that in /etc/emu/admin-password-replaced (#348). Without that record such an ADMIN
#                          keeps its Setup Assistant password: that is said, and recorded in
#                          /etc/emu/admin-password-kept, which fails the golden checks
#   agent-login            log agent in to the desktop at every boot: a new random password nobody keeps, set on the
#                          account and written to /etc/kcpassword (root 600), and loginwindow's autoLoginUser.
#                          testmanagerd, which a macOS-destination `xcodebuild test` needs, runs only in a desktop
#                          (Aqua) session (#174). The agent's first-login Setup Assistant screens are marked as seen
#                          (~/.skipbuddy and its com.apple.SetupAssistant preferences), so no session opens them
#   agent-caches           agent's Xcode DerivedData and SwiftPM shared cache moved out of ~/Library, which home.tar
#                          leaves out, to ~/DerivedData and ~/.cache/swiftpm (#465)
#   guest-pf               the guest's own inbound filter against guest-to-guest traffic (design 5.7, decision 9a): the
#                          pf rules /etc/emu/guest-pf.conf, a LaunchDaemon that loads them at every boot, and a load
#                          now. Inbound IPv4 passes only from the host, 192.168.64.1 (its ssh, which carries the
#                          session's tunnel, and its DHCP server); everything else, another guest's included, is
#                          dropped. Only root can lift it
#   guest-pf-load          what the daemon runs: load those rules into the pf anchor com.apple/100.EmuGuest, enable pf,
#                          and, only when the anchor holds them and pf is enabled, record that in /var/run/emu-guest-pf
#                          (cleared at every boot), which agent.sh check reads
#   display-awake          only on a base that allows UI automation (#390): a LaunchDaemon that runs caffeinate from boot,
#                          started now too. A display that sleeps locks the desktop after some minutes without input,
#                          nobody has the agent's password to unlock it, and a UI test cannot activate an app on a locked
#                          one. Not a screen saver or lock preference: macOS keeps those per hardware UUID, which every
#                          clone gets anew
#   xcode-build            print /Applications/Xcode.app's ProductBuildVersion, or nothing (no sudo needed)
#   xcode-install          replace /Applications/Xcode.app with the contents of an Xcode.app in the tar stream on stdin
#   xcode-setup            xcode-select, accept the license, run the first-launch packages
#   runtime-add            as the admin, without sudo: add the simulator runtime disk image on stdin
#   record-simulator UDID  /etc/emu/agent-simulator: the agent's simulator device, root-owned
#   tool-archive NAME VERSION SHA256 FORMAT CMD...
#                          the release file on stdin, checked against SHA256, unpacked (FORMAT zip, tar, or file for a
#                          bare executable named CMD) into /usr/local/emu-tools/NAME-VERSION; each CMD (a path in it)
#                          linked into /usr/local/bin
#   tool-bash VERSION SHA256 PATCH-SHA256...
#                          GNU bash from source: a tar on stdin of the release tarball and the official patches, each
#                          named by its sha256 and checked against it; the patches applied in order, then configure,
#                          make and make install with the guest's Xcode, offline, into /usr/local/emu-tools/bash-VERSION;
#                          its bin/bash linked into /usr/local/bin. /bin/bash stays the system's.
#   tool-npm [--env NAME=VALUE]... NAME VERSION [--scripts] CMD...
#                          npm install -g --ignore-scripts NAME@VERSION with /usr/local/bin/npm, as _emu-build into a
#                          staging prefix, from the registry npm_config_registry names; with --scripts, then `npm
#                          rebuild NAME`, still as _emu-build: NAME's own install script, no dependency's. The prefix
#                          is copied root-owned into /usr/local/emu-tools/npm/; each CMD linked into /usr/local/bin
#   tool-pip [--env NAME=VALUE]... NAME VERSION [--scripts] CMD...
#                          as _emu-build, `pip wheel --only-binary :all:` of NAME==VERSION from the index PIP_INDEX_URL
#                          names (with --scripts NAME alone is built from its source distribution); then as root,
#                          offline, a venv in /usr/local/emu-tools/pip/ with those wheels, which run no code when
#                          installed, of /usr/local/bin/python3 when an archive entry of vm_tools provides it, else of
#                          /usr/bin/python3; each CMD linked into /usr/local/bin
#   tool-go [--env NAME=VALUE]... PACKAGE VERSION CMD
#                          as _emu-build, `go install PACKAGE@VERSION` with /usr/local/bin/go (an archive entry of
#                          vm_tools) through the module proxy GOPROXY names, each module checked against the Go
#                          checksum database; the one binary CMD copied root-owned into /usr/local/emu-tools/gopkg/ and
#                          linked into /usr/local/bin
#   agent-clis [--env NAME=VALUE]... [--scripts PKG]... CMD...
#                          the agent CLIs from a tar on stdin of image/clis' package.json and package-lock.json: as
#                          _emu-build, `npm ci --omit=dev --ignore-scripts` (the lock's whole tree, integrity-checked)
#                          from the registry npm_config_registry names (npm fetches the lock's registry.npmjs.org URLs
#                          from it), then `npm rebuild PKG` for each PKG alone; copied root-owned into
#                          /usr/local/emu-tools/npm/agent-clis-LOCKSUM; each CMD linked into /usr/local/bin: a bare
#                          name is node_modules/.bin/CMD, a path is taken in the tree as it is (Bun's binary, which
#                          its platform package lists as no bin)
#   record-manifest        /etc/emu/manifest from stdin: what provisioning put into the golden, root-owned
#   session-id-read        run by emu over the admin's login once ssh answers, not by provisioning: mount the emu-id
#                          virtiofs share emu gives each boot of a session clone on a fresh root-only mount point,
#                          print its 64 hex digits and unmount it (#187). Only the VM booted with the share can print
#                          them, which proves to emu that this VM is the one it booted, before it sends anything. Not
#                          a boot-time LaunchDaemon: macOS's privacy controls deny a launchd job reading a virtiofs
#                          share; a process under sshd may. Then replace the clone's ed25519 host key, which every
#                          clone of the golden shares, with a fresh one and print its public key on the next line
#                          (#344): emu pins it for every later ssh of the boot, and launchd's sshd, started per
#                          connection, presents it from the next connection on
# Every tool is root-owned and not writable by group or others, as are /usr/local/bin and /usr/local/emu-tools, so
# the agent cannot replace one. A package install never runs package code as root (#201): npm and pip resolve,
# download and run any allowed script as the _emu-build account (uid and gid 602, hidden, no password, no shell, not
# in com.apple.access_ssh), and root only copies the staged tree or installs wheels. A package's resolved dependency
# tree, sorted, is kept beside it in emu-resolved.txt and printed on stdout, so the host can compare it with the
# previous golden's.
# The package verbs reach npm and PyPI only through emu's registry proxy, as a dev session does: their --env settings
# are a dev session's registry settings (npm_config_registry, PIP_INDEX_URL and the rest), naming the guest's end of
# the provisioning tunnel's forward to it, 127.0.0.1:3131. Anything else they fetch (a git dependency, an allowed
# install script's download) goes through the tunnel's web proxy at 127.0.0.1:3128. The settings go into
# _emu-build's environment only, for that one command: nothing of them is written into the golden.
set -euo pipefail

AGENT=agent
AGENT_ID=601
BUILD=_emu-build
BUILD_ID=602
PROXY_HOST=127.0.0.1
PROXY_PORT=3128
ETC=/etc/emu
ADMIN_KEPT=$ETC/admin-password-kept
ADMIN_REPLACED=$ETC/admin-password-replaced
XCCONFIG=$ETC/adhoc.xcconfig
XCODE=/Applications/Xcode.app
BEGIN='# >>> emu (written by emu vm golden provision; do not edit)'
END='# <<< emu'
BIN=/usr/local/bin
SSHD_DIR=/etc/ssh
SSHD_DROPIN=$SSHD_DIR/sshd_config.d/000-emu.conf
KEYS_DIR=$SSHD_DIR/emu-keys
TOOLS=/usr/local/emu-tools
PYTHON=/usr/bin/python3
PROXY_URL="http://$PROXY_HOST:$PROXY_PORT"
SELF=/usr/local/libexec/emu-guest/provision.sh
SESSION_ID_TAG=emu-id
GUEST_PF_ANCHOR=com.apple/100.EmuGuest
GUEST_PF_CONF=$ETC/guest-pf.conf
GUEST_PF_PLIST=/Library/LaunchDaemons/dev.emu.guest-pf.plist
GUEST_PF_LOADED=/var/run/emu-guest-pf
AWAKE_LABEL=dev.emu.display-awake
AWAKE_PLIST=/Library/LaunchDaemons/$AWAKE_LABEL.plist
HOST_ADDR=192.168.64.1
# The per-user Setup Assistant keys macOS 27.2.1 records once a user has been through the first-login screens: a flag
# per screen, and the product version for the screens that come back after an update.
SETUP_SEEN="DidSeeAccessibility DidSeeActivationLock DidSeeAppStore DidSeeAppearanceSetup DidSeeApplePaySetup
DidSeeCloudSetup DidSeeLockdownMode DidSeePrivacy DidSeeScreenTime DidSeeSiriSetup DidSeeSyncSetup DidSeeSyncSetup2
DidSeeTermsOfAddress DidSeeTouchIDSetup DidSeeiCloudLoginForStorageServices GPOnboardingHasShown"
SETUP_VERSION_KEYS="DidSeeNewFeaturesProductVersion LastSeenCloudProductVersion LastSeenDiagnosticsProductVersion
LastSeenGlassTintUpsellProductVersion LastSeenIntelligenceProductVersion LastSeenSiriProductVersion
LastSeenSyncProductVersion"

fail() { echo "provision: error: $*" >&2; exit 1; }
root() { [ "$(id -u)" -eq 0 ] || fail "$1 needs root"; }

# write PATH MODE: stdin to PATH, root:wheel MODE, through a dotted temporary beside it (removed first, so a
# symlink planted under that name is replaced, not followed).
write() {
  local tmp
  tmp="$(dirname "$1")/.$(basename "$1").new"
  rm -f "$tmp"
  cat >"$tmp"
  chown root:wheel "$tmp"
  chmod "$2" "$tmp"
  mv -f "$tmp" "$1"
}

home_of() { dscl . -read "/Users/$1" NFSHomeDirectory | awk '{print $2}'; }

admin_home() {
  root admin-home
  local home
  home=$(home_of "$1")
  [ -d "$home" ] || fail "no home directory for $1"
  chmod 700 "$home"
}

network() {
  root network
  local svc n=0
  while IFS= read -r svc; do
    case "$svc" in '' | '*'*) continue ;; esac
    networksetup -setsearchdomains "$svc" invalid
    networksetup -setdnsservers "$svc" Empty
    networksetup -setwebproxy "$svc" "$PROXY_HOST" "$PROXY_PORT" off
    networksetup -setsecurewebproxy "$svc" "$PROXY_HOST" "$PROXY_PORT" off
    networksetup -setwebproxystate "$svc" on
    networksetup -setsecurewebproxystate "$svc" on
    networksetup -setproxybypassdomains "$svc" localhost 127.0.0.1 ::1 '*.local' 169.254/16
    n=$((n + 1))
  done < <(networksetup -listallnetworkservices | tail -n +2)
  [ "$n" -gt 0 ] || fail "no enabled network service"
}

signing() {
  root signing
  install -d -o root -g wheel -m 755 "$ETC"
  printf '%s\n' \
    'CODE_SIGN_STYLE = Manual' \
    'CODE_SIGN_IDENTITY = -' \
    'DEVELOPMENT_TEAM =' \
    'PROVISIONING_PROFILE_SPECIFIER =' | write "$XCCONFIG" 644
}

zshenv() {
  root zshenv
  local url="http://$PROXY_HOST:$PROXY_PORT" rest=""
  if [ -f /etc/zshenv ]; then
    rest=$(awk -v b="$BEGIN" -v e="$END" '$0 == b {skip = 1} !skip {print} $0 == e {skip = 0}' /etc/zshenv)
  fi
  {
    [ -z "$rest" ] || printf '%s\n' "$rest"
    printf '%s\n' "$BEGIN" \
      "export HTTPS_PROXY=$url HTTP_PROXY=$url https_proxy=$url http_proxy=$url" \
      "export NO_PROXY=localhost,127.0.0.1,::1 no_proxy=localhost,127.0.0.1,::1" \
      "export XCODE_XCCONFIG_FILE=$XCCONFIG" \
      "$END"
  } | write /etc/zshenv 644
}

gemini_settings() {
  root gemini-settings
  printf '%s\n' '{"security":{"auth":{"selectedType":"gemini-api-key"}}}' | write /etc/emu-gemini-held-key.json 644
}

omp_settings() {
  root omp-settings
  write /etc/emu-omp-settings.yml 644
}

cargo_config() {
  root cargo-config
  mkdir -p /Users/.cargo
  chown root:wheel /Users/.cargo
  chmod 755 /Users/.cargo
  write /Users/.cargo/config.toml 644
}

registry_attributes() {
  root registry-attributes
  write /etc/emu-registry.gitattributes 644
}

# field RECORD KEY: one attribute of a local directory record, empty when unset.
field() { dscl . -read "$1" "$2" 2>/dev/null | awk 'NR == 1 {print $2}'; }

agent_group() {
  if ! dscl . -read "/Groups/$AGENT" >/dev/null 2>&1; then
    [ -z "$(dscl . -search /Groups PrimaryGroupID "$AGENT_ID")" ] || fail "gid $AGENT_ID is taken"
    dscl . -create "/Groups/$AGENT"
    dscl . -create "/Groups/$AGENT" PrimaryGroupID "$AGENT_ID"
    dscl . -create "/Groups/$AGENT" Password '*'
  fi
  [ "$(field "/Groups/$AGENT" PrimaryGroupID)" = "$AGENT_ID" ] || fail "group $AGENT exists with another gid"
}

agent_account() {
  local u="/Users/$AGENT"
  if ! dscl . -read "$u" >/dev/null 2>&1; then
    [ -z "$(dscl . -search /Users UniqueID "$AGENT_ID")" ] || fail "uid $AGENT_ID is taken"
    dscl . -create "$u"
    dscl . -create "$u" UniqueID "$AGENT_ID"
    dscl . -create "$u" PrimaryGroupID "$AGENT_ID"
    dscl . -create "$u" UserShell /bin/zsh
    dscl . -create "$u" NFSHomeDirectory "/Users/$AGENT"
    dscl . -create "$u" RealName "emu agent"
    dscl . -create "$u" Password '*'
    dscl . -create "$u" IsHidden 1
  fi
  [ "$(field "$u" UniqueID)" = "$AGENT_ID" ] || fail "user $AGENT exists with another uid"
  if dsmemberutil checkmembership -U "$AGENT" -G admin | grep -q 'is a member'; then
    fail "user $AGENT is an admin"
  fi
  # From /: createhomedir starts a shell as the agent, which cannot enter the admin's 0700 home (the step's cwd).
  (cd / && createhomedir -c -u "$AGENT" >/dev/null)
  [ "$(field "$u" PrimaryGroupID)" = "$AGENT_ID" ] || fail "user $AGENT exists with another primary group"
}

agent_user() {
  root agent-user
  local admin=$1 key=$2 home
  case "$key" in "ssh-ed25519 "*) ;; *) fail "the agent key is not an ed25519 public key" ;; esac
  agent_group
  agent_account
  home=$(home_of "$AGENT")
  install -d -o "$AGENT" -g "$AGENT" -m 700 "$home/.ssh"
  printf '%s\n' "$key" | write "$home/.ssh/authorized_keys" 600
  chown "$AGENT:$AGENT" "$home/.ssh/authorized_keys"
  dscl . -read /Groups/com.apple.access_ssh >/dev/null 2>&1 || dseditgroup -o create -q com.apple.access_ssh
  # admin first: a newly created group must never lock the provisioning account out.
  dseditgroup -o edit -a "$admin" -t user com.apple.access_ssh
  dseditgroup -o edit -a "$AGENT" -t user com.apple.access_ssh
}

# random_password: 128 random bits as 32 hex digits.
random_password() {
  local pw
  pw=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  [ ${#pw} -eq 32 ] || fail "no random password from /dev/urandom"
  printf '%s' "$pw"
}

# sshd_dropin: the drop-in's text. sshd keeps the first value it reads for a keyword, and sshd_config includes
# sshd_config.d/* first, so the 000 name wins over the owner's own files.
sshd_dropin() {
  printf '%s\n' '# written by emu vm golden provision; do not edit' \
    'PasswordAuthentication no' \
    'KbdInteractiveAuthentication no' \
    'PermitRootLogin no' \
    'PermitUserRC no' \
    "AuthorizedKeysFile $KEYS_DIR/%u"
}

# sshd_config ADMIN: see the header. The keys move before the setting that names them, so a failure never leaves sshd
# looking for keys that are not there.
sshd_config() {
  root sshd-config
  local u home src
  install -d -o root -g wheel -m 755 "$KEYS_DIR" "$SSHD_DIR/sshd_config.d"
  for u in "$1" "$AGENT"; do
    home=$(home_of "$u")
    src="$home/.ssh/authorized_keys"
    if [ -f "$src" ]; then
      write "$KEYS_DIR/$u" 644 <"$src"
      rm -f "$src"
    fi
    [ -s "$KEYS_DIR/$u" ] || fail "no key for $u"
  done
  sshd_dropin | write "$SSHD_DROPIN" 644
  grep -Eq '^[[:space:]]*Include[[:space:]].*sshd_config\.d' "$SSHD_DIR/sshd_config" || fail "$SSHD_DIR/sshd_config does not include sshd_config.d"
  /usr/sbin/sshd -t || fail "sshd rejects its configuration"
}

# admin_lock ADMIN: see the header. sysadminctl prints the token status on stderr.
admin_lock() {
  local status
  root admin-lock
  rm -f "$ADMIN_KEPT"
  status=$(sysadminctl -secureTokenStatus "$1" 2>&1 || true)
  case "$status" in
    *"is ENABLED"*)
      if [ "$(cat "$ADMIN_REPLACED" 2>/dev/null)" = "$1" ]; then
        echo "admin-lock: admin-setup.sh already replaced $1's password"
      else
        echo "admin-lock: warning: $1 keeps the password set in Setup Assistant
  the golden checks fail; delete vm_dir/base.bundle, then make a new base image
  try: emu vm golden create"
        printf '%s\n' "$1" | write "$ADMIN_KEPT" 644
      fi
      ;;
    *) dscl . -passwd "/Users/$1" "$(random_password)" ;;
  esac
}

# kcpassword PASSWORD: loginwindow's auto-login file for PASSWORD: the password and a NUL, padded with NULs to a
# multiple of 12 bytes, XORed with loginwindow's fixed 11-byte key. The encoding hides nothing; the file's mode does.
kcpassword() {
  local pw=$1 key=(125 137 82 35 210 188 221 234 163 185 31) n i c out=""
  n=$(((${#pw} / 12 + 1) * 12))
  for ((i = 0; i < n; i++)); do
    c=0
    if [ "$i" -lt "${#pw}" ]; then c=$(printf '%d' "'${pw:i:1}"); fi
    out=$out$(printf '\\0%03o' $((c ^ key[i % 11])))
  done
  printf '%b' "$out"
}

# agent_login: auto-login needs a password loginwindow can present, so the agent gets 128 random bits that only
# /etc/kcpassword keeps. sysadminctl -autologin is not used: on macOS 27.2.1 it fails (SACSetAutoLoginPassword
# error:22) and writes no kcpassword. dscl takes the password as an argument; no agent process runs during
# provisioning to read it.
agent_login() {
  root agent-login
  local pw
  pw=$(random_password)
  dscl . -passwd "/Users/$AGENT" "$pw"
  kcpassword "$pw" | write /etc/kcpassword 600
  defaults write /Library/Preferences/com.apple.loginwindow autoLoginUser "$AGENT"
  skip_setup_assistant "$(home_of "$AGENT")"
}

# setup_assistant_plist VERSION BUILD: com.apple.SetupAssistant preferences that mark every first-login screen as seen
# on macOS VERSION (BUILD).
setup_assistant_plist() {
  local version=$1 build=$2 k
  printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>' \
    '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
    '<plist version="1.0">' '<dict>'
  for k in $SETUP_SEEN; do printf '\t<key>%s</key>\n\t<true/>\n' "$k"; done
  for k in $SETUP_VERSION_KEYS; do printf '\t<key>%s</key>\n\t<string>%s</string>\n' "$k" "$version"; done
  printf '\t<key>LastSeenBuddyBuildVersion</key>\n\t<string>%s</string>\n' "$build"
  printf '%s\n' '</dict>' '</plist>'
}

# skip_setup_assistant HOME: every session is the agent's first desktop login (the clone starts from the golden), and
# Setup Assistant would open its first-login screens in each, with nobody to answer them. The agent's preferences mark
# them as seen; ~/.skipbuddy is the older per-user marker. Written before any agent process runs, so no cached copy
# of the preferences overrides the file.
skip_setup_assistant() {
  local home=$1 prefs="$1/Library/Preferences"
  install -d -o "$AGENT" -g "$AGENT" -m 700 "$home/Library" "$prefs"
  setup_assistant_plist "$(sw_vers -productVersion)" "$(sw_vers -buildVersion)" | write "$prefs/com.apple.SetupAssistant.plist" 600
  write "$home/.skipbuddy" 644 </dev/null
  chown "$AGENT:$AGENT" "$prefs/com.apple.SetupAssistant.plist" "$home/.skipbuddy"
}

# agent_caches: a session ends with its clone, and home.tar leaves ~/Library out, so the build caches Xcode and SwiftPM
# keep there move to names emu keeps for a Swift repo. Xcode takes a setting; SwiftPM has none, so its directory is a
# link. All of it as the agent: root follows nothing in the agent's home.
agent_caches() {
  root agent-caches
  local home
  home=$(home_of "$AGENT")
  cd / # sudo keeps the cwd, the admin's 0700 home, which the agent cannot enter
  sudo -u "$AGENT" -H mkdir -p "$home/DerivedData" "$home/.cache/swiftpm" "$home/Library/Caches"
  sudo -u "$AGENT" -H rm -rf "$home/Library/Caches/org.swift.swiftpm"
  sudo -u "$AGENT" -H ln -s "$home/.cache/swiftpm" "$home/Library/Caches/org.swift.swiftpm"
  sudo -u "$AGENT" -H defaults write com.apple.dt.Xcode IDECustomDerivedDataLocation -string "$home/DerivedData"
}

# guest_pf_rules: the guest's pf rules. Loopback is the session's proxy tunnel and local tests. Inbound IPv4 passes only
# from the host (a pass keeps state, so the host's ssh and its replies work); every other inbound packet is dropped,
# IPv6 too. Outbound traffic passes with state, so the replies to what the guest starts are not dropped by the block.
guest_pf_rules() {
  printf '%s\n' '# written by emu vm golden provision; do not edit' \
    'pass quick on lo0 all' \
    "pass in quick inet from $HOST_ADDR" \
    'pass out quick all keep state' \
    'block drop in quick all'
}

# guest_pf_plist: the LaunchDaemon that loads the rules at every boot.
guest_pf_plist() {
  printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>' \
    '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
    '<plist version="1.0">' '<dict>' \
    '	<key>Label</key>' '	<string>dev.emu.guest-pf</string>' \
    '	<key>ProgramArguments</key>' '	<array>' '		<string>/bin/bash</string>' "		<string>$SELF</string>" \
    '		<string>guest-pf-load</string>' '	</array>' \
    '	<key>RunAtLoad</key>' '	<true/>' \
    '</dict>' '</plist>'
}

# guest_pf: see the header. The daemon is only written here: launchd loads it from the next boot, and this run loads the
# rules itself so the golden's own checks see them.
guest_pf() {
  root guest-pf
  install -d -o root -g wheel -m 755 "$ETC"
  guest_pf_rules | write "$GUEST_PF_CONF" 644
  guest_pf_plist | write "$GUEST_PF_PLIST" 644
  plutil -lint "$GUEST_PF_PLIST" >/dev/null || fail "$GUEST_PF_PLIST is not a valid property list"
  guest_pf_load
}

# guest_pf_load: see the header. The record is removed first and written last, so it never names rules that are not in.
guest_pf_load() {
  root guest-pf-load
  local want rules
  [ -f "$GUEST_PF_CONF" ] || fail "$GUEST_PF_CONF is missing (provision.sh guest-pf)"
  rm -f "$GUEST_PF_LOADED"
  /sbin/pfctl -q -a "$GUEST_PF_ANCHOR" -f "$GUEST_PF_CONF" || fail "pfctl cannot load $GUEST_PF_CONF"
  /sbin/pfctl -q -E >/dev/null 2>&1 || fail "pfctl cannot enable pf"
  want=$(grep -c -v '^#' "$GUEST_PF_CONF" || true)
  rules=$(/sbin/pfctl -a "$GUEST_PF_ANCHOR" -sr 2>/dev/null || true)
  [ "$(printf '%s\n' "$rules" | grep -c . || true)" -eq "$want" ] || fail "the anchor $GUEST_PF_ANCHOR does not hold the guest's rules"
  printf '%s\n' "$rules" | grep -q '^block' || fail "the anchor $GUEST_PF_ANCHOR holds no block rule"
  /sbin/pfctl -s info 2>/dev/null | grep -q '^Status: Enabled' || fail "pf is not enabled"
  printf 'loaded\n' | write "$GUEST_PF_LOADED" 644
}

# display_awake_plist: the LaunchDaemon that holds off display and idle sleep.
display_awake_plist() {
  printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>' \
    '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
    '<plist version="1.0">' '<dict>' \
    '	<key>Label</key>' "	<string>$AWAKE_LABEL</string>" \
    '	<key>ProgramArguments</key>' '	<array>' '		<string>/usr/bin/caffeinate</string>' '		<string>-di</string>' '	</array>' \
    '	<key>RunAtLoad</key>' '	<true/>' \
    '	<key>KeepAlive</key>' '	<true/>' \
    '</dict>' '</plist>'
}

# display_awake: see the header. It starts now too, so the golden's own checks see it.
display_awake() {
  root display-awake
  display_awake_plist | write "$AWAKE_PLIST" 644
  plutil -lint "$AWAKE_PLIST" >/dev/null || fail "$AWAKE_PLIST is not a valid property list"
  launchctl print "system/$AWAKE_LABEL" >/dev/null 2>&1 || launchctl bootstrap system "$AWAKE_PLIST"
}

xcode_build() {
  [ -f "$XCODE/Contents/version.plist" ] || return 0
  plutil -extract ProductBuildVersion raw -o - "$XCODE/Contents/version.plist"
}

xcode_install() {
  root xcode-install
  local tmp=/Applications/.emu-xcode.partial
  rm -rf "$tmp"
  mkdir -m 755 "$tmp" "$tmp/Xcode.app"
  tar -xpf - -C "$tmp/Xcode.app"
  [ -f "$tmp/Xcode.app/Contents/version.plist" ] || fail "the tar stream held no Xcode.app contents"
  chown -R root:wheel "$tmp/Xcode.app"
  rm -rf "$XCODE"
  mv "$tmp/Xcode.app" "$XCODE"
  rmdir "$tmp"
}

xcode_setup() {
  root xcode-setup
  [ -d "$XCODE" ] || fail "$XCODE is missing"
  xcode-select -s "$XCODE/Contents/Developer"
  xcodebuild -license accept
  xcodebuild -runFirstLaunch
}

runtime_add() {
  [ "$(id -u)" -ne 0 ] || fail "runtime-add runs as the admin, not root"
  scratch runtime
  cat >"$SCRATCH/runtime.dmg"
  xcrun simctl runtime add "$SCRATCH/runtime.dmg"
}

record_simulator() {
  root record-simulator
  [[ "$1" =~ ^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$ ]] || fail "bad simulator UDID: $1"
  install -d -o root -g wheel -m 755 "$ETC"
  printf '%s\n' "$1" | write "$ETC/agent-simulator" 644
}

# safe WORD: an argument provisioning passes on to a path or a package manager; no "..", no leading / or -. In the C
# locale, since elsewhere a range such as A-Z can hold accented letters.
safe() {
  local LC_ALL=C
  case "$1" in '' | /* | -* | *..* | *[!A-Za-z0-9@/._+-]*) fail "unsafe argument: $1" ;; esac
}

tool_dirs() {
  install -d -o root -g wheel -m 755 "$BIN" "$TOOLS"
  chown root:wheel "$BIN" "$TOOLS"
  chmod 755 "$BIN" "$TOOLS"
}

# publish DEST CMD...: DEST root-owned, not writable by group or others and without set-id bits; each CMD (a path in
# DEST) must be an executable file and gets a root-owned wrapper in /usr/local/bin under its base name that execs it
# by its real path. Not a symlink: a tool that finds its resources beside its own unresolved path would miss them
# (XcodeGen's SettingPresets: every target lost PRODUCT_NAME and an Xcode app's build failed).
publish() {
  local dest=$1 c
  shift
  [ $# -gt 0 ] || fail "$dest: no command to link"
  chown -R root:wheel "$dest"
  chmod -R go-w,ug-s "$dest"
  # Every account runs the tools: the tree's own directory must not keep a stage's private mode.
  chmod 755 "$dest"
  for c in "$@"; do
    { [ -f "$dest/$c" ] && [ -x "$dest/$c" ]; } || fail "$dest: $c is not an executable file in it"
    printf '#!/bin/sh\nexec %s "$@"\n' "'$dest/$c'" | write "$BIN/$(basename "$c")" 755
  done
}

# REGISTRY: the registry settings a package verb got as --env NAME=VALUE (see the header), for as_build's environment.
REGISTRY=()

# registry_add NAME=VALUE: one --env setting into REGISTRY.
registry_add() {
  [[ "$1" =~ ^[A-Za-z_][A-Za-z0-9_]*= ]] || fail "bad --env setting: $1"
  REGISTRY+=("$1")
}

# registry_of VERB NAME: the value of the setting NAME in REGISTRY, which VERB's package manager reaches its registry
# by; VERB fails without it.
registry_of() {
  local s
  for s in ${REGISTRY[@]+"${REGISTRY[@]}"}; do
    case "$s" in "$2"=*) printf '%s\n' "${s#*=}" && return ;; esac
  done
  fail "$1: no $2 among the --env settings"
}

# scratch NAME: a fresh temporary directory in SCRATCH, deleted when the script exits. SCRATCH is global so the
# trap can still name it after the function that made it has returned.
SCRATCH=
scratch() {
  SCRATCH=$(mktemp -d "${TMPDIR:-/tmp}/emu-$1.XXXXXX")
  trap 'rm -rf "$SCRATCH"' EXIT
}

# build_user: group and user _emu-build (gid and uid 602), the account package installs run as: hidden, no password,
# no login shell, home /var/empty, in no other group, so it cannot log in over ssh. One that exists with other ids, or
# as an admin, is refused.
build_user() {
  local g="/Groups/$BUILD" u="/Users/$BUILD"
  if ! dscl . -read "$g" >/dev/null 2>&1; then
    [ -z "$(dscl . -search /Groups PrimaryGroupID "$BUILD_ID")" ] || fail "gid $BUILD_ID is taken"
    dscl . -create "$g"
    dscl . -create "$g" PrimaryGroupID "$BUILD_ID"
    dscl . -create "$g" Password '*'
  fi
  [ "$(field "$g" PrimaryGroupID)" = "$BUILD_ID" ] || fail "group $BUILD exists with another gid"
  if ! dscl . -read "$u" >/dev/null 2>&1; then
    [ -z "$(dscl . -search /Users UniqueID "$BUILD_ID")" ] || fail "uid $BUILD_ID is taken"
    dscl . -create "$u"
    dscl . -create "$u" UniqueID "$BUILD_ID"
    dscl . -create "$u" PrimaryGroupID "$BUILD_ID"
    dscl . -create "$u" UserShell /usr/bin/false
    dscl . -create "$u" NFSHomeDirectory /var/empty
    dscl . -create "$u" RealName "emu package builds"
    dscl . -create "$u" Password '*'
    dscl . -create "$u" IsHidden 1
  fi
  [ "$(field "$u" UniqueID)" = "$BUILD_ID" ] || fail "user $BUILD exists with another uid"
  [ "$(field "$u" PrimaryGroupID)" = "$BUILD_ID" ] || fail "user $BUILD exists with another primary group"
  if dsmemberutil checkmembership -U "$BUILD" -G admin | grep -q 'is a member'; then
    fail "user $BUILD is an admin"
  fi
}

# build_scratch NAME: scratch NAME, and WORK in it, a directory _emu-build owns: its HOME, caches and staging tree.
WORK=
build_scratch() {
  scratch "$1"
  chmod 711 "$SCRATCH"
  WORK="$SCRATCH/build"
  install -d -o "$BUILD" -g "$BUILD" -m 700 "$WORK"
}

# as_build DIR CMD...: CMD as _emu-build in DIR, in an environment of its own: the registry settings, then HOME and
# TMPDIR in WORK, /usr/local/bin first on PATH and the provisioning tunnel's proxy, which win over a setting of the
# same name. A process it leaves running is killed when CMD ends.
as_build() {
  local dir=$1 rc=0
  shift
  (cd "$dir" && sudo -n -u "$BUILD" /usr/bin/env -i ${REGISTRY[@]+"${REGISTRY[@]}"} HOME="$WORK" TMPDIR="$WORK" \
    PATH="$BIN:/usr/bin:/bin:/usr/sbin:/sbin" \
    HTTPS_PROXY="$PROXY_URL" HTTP_PROXY="$PROXY_URL" https_proxy="$PROXY_URL" http_proxy="$PROXY_URL" \
    NO_PROXY=localhost,127.0.0.1,::1 NODE_USE_ENV_PROXY=1 "$@") || rc=$?
  pkill -KILL -U "$BUILD" || [ $? -eq 1 ] || fail "cannot stop the processes of $BUILD"
  return "$rc"
}

# stage_into STAGE DEST: the tree _emu-build staged, copied by root into a new DEST without extended attributes, ACLs
# or quarantine (publish then makes it root-owned), and refused when a link in it resolves outside DEST: nothing the
# build account made is used in place, and no link leads out of the tool.
stage_into() {
  local stage=$1 dest=$2 real l t
  rm -rf "$dest"
  mkdir -p "$(dirname "$dest")"
  ditto --noextattr --noacl --noqtn "$stage" "$dest"
  real=$(readlink -f "$dest")
  find "$dest" -type l | while IFS= read -r l; do
    t=$(readlink -f "$l") || fail "$l is a dangling link"
    case "$t" in "$real"/*) ;; *) fail "$l leads out of $dest, to $t" ;; esac
  done
}

# npm_tree DIR NPM-ARGS...: `npm ls --all --parseable --long` in DIR as _emu-build, DIR taken out of every path,
# sorted: one line per package and place, so two trees compare line by line. npm's complaints (a missing peer) go to
# stderr and do not stop provisioning.
npm_tree() {
  local dir=$1
  shift
  { as_build "$dir" npm ls --all --parseable --long "$@" || true; } | sed -e "s|$dir/||g" -e "s|$dir||g" -e '/^$/d' | LC_ALL=C sort
}

# resolved DEST FILE: FILE as DEST's emu-resolved.txt, and on stdout for the host.
resolved() {
  install -m 644 "$2" "$1/emu-resolved.txt"
  cat "$1/emu-resolved.txt"
}

tool_archive() {
  root tool-archive
  local name=$1 version=$2 sum=$3 format=$4 a dest
  shift 4
  for a in "$name" "$version" "$@"; do safe "$a"; done
  [[ "$sum" =~ ^[0-9a-f]{64}$ ]] || fail "bad sha256: $sum"
  tool_dirs
  scratch tool
  cat >"$SCRATCH/file"
  [ "$(shasum -a 256 "$SCRATCH/file" | awk '{print $1}')" = "$sum" ] || fail "$name $version: the file does not match its sha256"
  dest="$TOOLS/$name-$version"
  rm -rf "$dest"
  mkdir -m 755 "$dest"
  case "$format" in
    zip) ditto -x -k "$SCRATCH/file" "$dest" ;;
    tar) tar -xf "$SCRATCH/file" -C "$dest" ;;
    file)
      { [ $# -eq 1 ] && [ "$(basename "$1")" = "$1" ]; } || fail "a bare executable is one command name"
      install -m 755 "$SCRATCH/file" "$dest/$1"
      ;;
    *) fail "bad archive format: $format" ;;
  esac
  publish "$dest" "$@"
}

tool_bash() {
  root tool-bash
  local version=$1 a src dest
  shift
  safe "$version"
  for a in "$@"; do [[ "$a" =~ ^[0-9a-f]{64}$ ]] || fail "bad sha256: $a"; done
  tool_dirs
  scratch bash
  mkdir "$SCRATCH/in" "$SCRATCH/src"
  tar -xf - -C "$SCRATCH/in"
  for a in "$@"; do
    [ -f "$SCRATCH/in/$a" ] || fail "bash $version: the stream lacks the file $a"
    [ "$(shasum -a 256 "$SCRATCH/in/$a" | awk '{print $1}')" = "$a" ] || fail "bash $version: a file does not match its sha256 $a"
  done
  tar -xzf "$SCRATCH/in/$1" -C "$SCRATCH/src"
  src="$SCRATCH/src/bash-${version%.*}"
  [ -d "$src" ] || fail "bash $version: the tarball holds no bash-${version%.*}/"
  shift
  for a in "$@"; do patch -s -N -p0 -d "$src" <"$SCRATCH/in/$a" || fail "bash $version: patch $a does not apply"; done
  dest="$TOOLS/bash-$version"
  rm -rf "$dest"
  # shellcheck disable=SC2016 # the inner sh expands them
  if ! (cd "$src" && env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME="$SCRATCH" TMPDIR="$SCRATCH" \
    sh -c './configure --prefix="$1" --disable-nls && make -j"$(sysctl -n hw.ncpu)" && make install' sh "$dest") \
    >"$SCRATCH/build.log" 2>&1; then
    tail -n 30 "$SCRATCH/build.log" >&2
    fail "bash $version: the build failed"
  fi
  publish "$dest" bin/bash
}

# package_bins DIR CMD...: the commands as paths under DIR of a package tree.
package_bins() {
  local dir=$1 c
  shift
  for c in "$@"; do printf '%s/%s\n' "$dir" "$c"; done
}

# agent_bins CMD...: agent-clis' commands as paths in the tree: a bare name under node_modules/.bin, a path as it is.
agent_bins() {
  local c
  for c in "$@"; do
    case $c in
      */*) printf '%s\n' "$c" ;;
      *) package_bins node_modules/.bin "$c" ;;
    esac
  done
}

# npm_ready: the checks every npm verb starts with; npm comes from Node, the golden's own or a vm_tools one.
npm_ready() {
  [ -x "$BIN/npm" ] || fail "$1: $BIN/npm is missing"
  tool_dirs
  build_user
}

tool_npm() {
  root tool-npm
  while [ "${1:-}" = --env ]; do
    registry_add "${2:-}"
    shift 2
  done
  [ $# -ge 2 ] || fail "tool-npm: no NAME and VERSION"
  local name=$1 version=$2 scripts="" a dest reg
  shift 2
  if [ "${1:-}" = --scripts ]; then scripts=1 && shift; fi
  [ $# -gt 0 ] || fail "tool-npm $name: no command"
  for a in "$name" "$version" "$@"; do safe "$a"; done
  reg=$(registry_of tool-npm npm_config_registry)
  npm_ready tool-npm
  build_scratch npm
  as_build "$WORK" npm install -g --prefix "$WORK/stage" --ignore-scripts --no-fund --no-audit --no-update-notifier \
    "$name@$version" >&2 || fail "tool-npm $name@$version: npm install from $reg failed"
  if [ -n "$scripts" ]; then as_build "$WORK" npm rebuild -g --prefix "$WORK/stage" "$name" >&2; fi
  npm_tree "$WORK/stage" -g --prefix "$WORK/stage" >"$SCRATCH/resolved"
  dest="$TOOLS/npm/$(printf '%s' "$name" | tr '/' '+')-$version"
  stage_into "$WORK/stage" "$dest"
  # shellcheck disable=SC2046 # one command name per line, each a safe word
  publish "$dest" $(package_bins bin "$@")
  resolved "$dest" "$SCRATCH/resolved"
}

tool_pip() {
  root tool-pip
  while [ "${1:-}" = --env ]; do
    registry_add "${2:-}"
    shift 2
  done
  [ $# -ge 2 ] || fail "tool-pip: no NAME and VERSION"
  local name=$1 version=$2 from=--only-binary=:all: a dest reg py=$PYTHON
  shift 2
  # The python vm_tools provides (archives install first): current packages no longer support the guest's own.
  if [ -x "$BIN/python3" ]; then py=$BIN/python3; fi
  if [ "${1:-}" = --scripts ]; then from=--no-binary=$name && shift; fi
  [ $# -gt 0 ] || fail "tool-pip $name: no command"
  for a in "$name" "$version" "$@"; do safe "$a"; done
  reg=$(registry_of tool-pip PIP_INDEX_URL)
  tool_dirs
  build_user
  build_scratch pip
  # --no-binary=NAME after --only-binary=:all: makes NAME alone come from source, built into a wheel here.
  as_build "$WORK" "$py" -m pip wheel --no-cache-dir --disable-pip-version-check --wheel-dir "$WORK/wheels" \
    --only-binary=:all: "$from" "$name==$version" >&2 || fail "tool-pip $name==$version: pip wheel from $reg failed"
  dest="$TOOLS/pip/$name-$version"
  rm -rf "$dest"
  mkdir -p "$TOOLS/pip"
  "$py" -m venv "$dest"
  "$dest/bin/python3" -m pip install --no-index --find-links "$WORK/wheels" --only-binary=:all: --no-cache-dir \
    --disable-pip-version-check "$name==$version" >&2
  # As _emu-build: the venv's python runs the installed packages' .pth files at startup.
  as_build "$WORK" "$dest/bin/python3" -m pip freeze --all --disable-pip-version-check | LC_ALL=C sort >"$SCRATCH/resolved"
  # shellcheck disable=SC2046 # one command name per line, each a safe word
  publish "$dest" $(package_bins bin "$@")
  resolved "$dest" "$SCRATCH/resolved"
}

tool_go() {
  root tool-go
  while [ "${1:-}" = --env ]; do
    registry_add "${2:-}"
    shift 2
  done
  [ $# -eq 3 ] || fail "tool-go: PACKAGE VERSION and one command"
  local name=$1 version=$2 cmd=$3 a dest reg
  for a in "$name" "$version" "$cmd"; do safe "$a"; done
  reg=$(registry_of tool-go GOPROXY)
  [ -x "$BIN/go" ] || fail "tool-go: $BIN/go is missing (Go comes from an archive entry of vm_tools)"
  tool_dirs
  build_user
  build_scratch go
  # GOTOOLCHAIN=local: never fetch another toolchain than the pinned one. -modcacherw: the scratch can be removed.
  as_build "$WORK" /usr/bin/env GOBIN="$WORK/stage/bin" GOPATH="$WORK/gopath" GOCACHE="$WORK/cache" \
    GOTOOLCHAIN=local "GOFLAGS=-trimpath -modcacherw" "$BIN/go" install "$name@$version" >&2 ||
    fail "tool-go $name@$version: go install from $reg failed"
  [ -x "$WORK/stage/bin/$cmd" ] || fail "tool-go $name@$version builds no command $cmd"
  # The binary's module list, without its path in the stage or the toolchain's header line.
  as_build "$WORK" "$BIN/go" version -m "$WORK/stage/bin/$cmd" | sed -n -E 's/^[[:space:]]+(mod|dep)[[:space:]]+/\1 /p' |
    LC_ALL=C sort >"$SCRATCH/resolved"
  dest="$TOOLS/gopkg/$(printf '%s' "$name" | tr '/' '+')-$version"
  stage_into "$WORK/stage" "$dest"
  publish "$dest" "bin/$cmd"
  resolved "$dest" "$SCRATCH/resolved"
}

agent_clis() {
  root agent-clis
  local rebuild="" a p dest sum reg
  while [ "${1:-}" = --env ]; do
    registry_add "${2:-}"
    shift 2
  done
  while [ "${1:-}" = --scripts ]; do
    [ $# -ge 2 ] || fail "agent-clis: --scripts names no package"
    safe "$2"
    rebuild="$rebuild $2"
    shift 2
  done
  [ $# -gt 0 ] || fail "agent-clis: no command"
  for a in "$@"; do safe "$a"; done
  reg=$(registry_of agent-clis npm_config_registry)
  npm_ready agent-clis
  build_scratch clis
  mkdir "$SCRATCH/in"
  tar -xf - -C "$SCRATCH/in"
  for a in package.json package-lock.json; do
    [ -f "$SCRATCH/in/$a" ] || fail "agent-clis: the stream lacks $a"
  done
  # 755, not 700: stage_into copies the stage's own mode to the published tree, which the agent must traverse. WORK
  # (700, _emu-build's) still keeps every other account out while it is built.
  install -d -o "$BUILD" -g "$BUILD" -m 755 "$WORK/stage"
  install -o "$BUILD" -g "$BUILD" -m 644 "$SCRATCH/in/package.json" "$SCRATCH/in/package-lock.json" "$WORK/stage"
  sum=$(shasum -a 256 "$SCRATCH/in/package-lock.json" | cut -c 1-12)
  as_build "$WORK/stage" npm ci --omit=dev --ignore-scripts --no-fund --no-audit --no-update-notifier >&2 ||
    fail "agent-clis: npm ci from $reg failed"
  for p in $rebuild; do as_build "$WORK/stage" npm rebuild "$p" >&2; done
  npm_tree "$WORK/stage" >"$SCRATCH/resolved"
  dest="$TOOLS/npm/agent-clis-$sum"
  stage_into "$WORK/stage" "$dest"
  # shellcheck disable=SC2046 # one command path per line, each a safe word
  publish "$dest" $(agent_bins "$@")
  resolved "$dest" "$SCRATCH/resolved"
}

record_manifest() {
  root record-manifest
  install -d -o root -g wheel -m 755 "$ETC"
  write "$ETC/manifest" 644
}

# session_id_read: see the header. The mount point is a new 0700 root directory, whatever owner and mode the share's
# files show in the guest, and it is gone again before the token is printed. The host key changes only once the token
# is read: a VM without its share keeps the golden's.
session_id_read() {
  root session-id-read
  local mnt token
  mnt=$(mktemp -d /private/var/run/emu-id.XXXXXX)
  chmod 700 "$mnt"
  if ! /sbin/mount_virtiofs "$SESSION_ID_TAG" "$mnt" 2>/dev/null; then
    rmdir "$mnt"
    fail "this VM has no $SESSION_ID_TAG share"
  fi
  token=$(head -c 64 "$mnt/token" 2>/dev/null || true)
  /sbin/umount "$mnt" || /sbin/umount -f "$mnt" || echo "provision: warning: cannot unmount $mnt" >&2
  rmdir "$mnt" 2>/dev/null || true
  [[ "$token" =~ ^[0-9a-f]{64}$ ]] || fail "the $SESSION_ID_TAG share holds no session identity"
  session_host_key
  printf '%s\n' "$token"
  cat "$SSHD_DIR/ssh_host_ed25519_key.pub"
}

# session_host_key: the boot's own ed25519 host key, made beside the golden's and renamed over it, private key last,
# so sshd never reads half a key.
session_host_key() {
  local hk=$SSHD_DIR/ssh_host_ed25519_key
  rm -f "$hk.emu-new" "$hk.emu-new.pub"
  /usr/bin/ssh-keygen -q -t ed25519 -N '' -C emu-session -f "$hk.emu-new" </dev/null >/dev/null
  chown root:wheel "$hk.emu-new" "$hk.emu-new.pub"
  chmod 600 "$hk.emu-new"
  chmod 644 "$hk.emu-new.pub"
  mv -f "$hk.emu-new.pub" "$hk.pub"
  mv -f "$hk.emu-new" "$hk"
}

# at_least N MIN: the verb's argument count is at least MIN.
at_least() {
  [ "$1" -ge "$2" ] || fail "usage: provision.sh VERB [ARGS] (see the header)"
}

main() {
  local verb=${1:-}
  [ $# -gt 0 ] && shift
  case "$verb:$#" in
    admin-home:1) admin_home "$1" ;;
    network:0) network ;;
    signing:0) signing ;;
    zshenv:0) zshenv ;;
    gemini-settings:0) gemini_settings ;;
    omp-settings:0) omp_settings ;;
    cargo-config:0) cargo_config ;;
    registry-attributes:0) registry_attributes ;;
    agent-user:2) agent_user "$1" "$2" ;;
    sshd-config:1) sshd_config "$1" ;;
    admin-lock:1) admin_lock "$1" ;;
    agent-login:0) agent_login ;;
    agent-caches:0) agent_caches ;;
    xcode-build:0) xcode_build ;;
    xcode-install:0) xcode_install ;;
    xcode-setup:0) xcode_setup ;;
    runtime-add:0) runtime_add ;;
    record-simulator:1) record_simulator "$1" ;;
    tool-bash:*) at_least $# 2; tool_bash "$@" ;;
    tool-archive:*) at_least $# 5; tool_archive "$@" ;;
    tool-npm:*) at_least $# 3; tool_npm "$@" ;;
    tool-pip:*) at_least $# 3; tool_pip "$@" ;;
    tool-go:*) at_least $# 3; tool_go "$@" ;;
    agent-clis:*) at_least $# 1; agent_clis "$@" ;;
    record-manifest:0) record_manifest ;;
    guest-pf:0) guest_pf ;;
    guest-pf-load:0) guest_pf_load ;;
    display-awake:0) display_awake ;;
    session-id-read:0) session_id_read ;;
    *) fail "usage: provision.sh VERB [ARGS] (see the header)" ;;
  esac
}

main "$@"
