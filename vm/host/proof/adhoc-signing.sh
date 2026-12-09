#!/bin/bash
# Proof of the golden's ad-hoc signing default (#100), run as the agent in a VM session on a fresh seed of an Xcode
# app repo whose project keeps Automatic signing, a team and keychain/app-group entitlements. It runs the repo's own,
# unmodified recipes and fails on what the issue measured without signing: keychain entitlement errors in the tests,
# or a build that tries to provision a team. The owner runs it through TestVMProofAdhocSigning
# (internal/driver/vm/vm_proof_test.go); docs/design-vm-driver.md 4.2 gives the command. Bash 3.2 compatible.
#   adhoc-signing.sh PROJECT RUNNER SUITE [TARGET]
#     PROJECT  the Xcode project's name: when PROJECT.xcodeproj is missing, `just generate` makes it
#     RUNNER   the repo's test script, run as `RUNNER -t SUITE` (for example ./scripts/test)
#     SUITE    an xcodebuild -only-testing target of a keychain-using suite, as RUNNER -t takes it
#     TARGET   a whole unit-test target (for example AppTests), also run and summarized, for the record
# The repo also needs a `just build-ios-tests` recipe. Logs go to ~/proof-adhoc-*.log in the guest; the session's
# home.tar keeps them.
set -uo pipefail

project=${1:-}
runner=${2:-}
suite=${3:-}
target=${4:-}
logs=$HOME/proof-adhoc
[ -n "$project" ] && [ -n "$runner" ] && [ -n "$suite" ] || {
  echo "usage: adhoc-signing.sh PROJECT RUNNER SUITE [TARGET]" >&2
  exit 2
}

fail() { echo "PROOF FAIL: $*"; exit 1; }
pass() { echo "proof ok: $*"; }

# 1. The session and the golden are what the proof is about.
[ "${EMU_SESSION:-}" = 1 ] && [ "${EMU_ROUTE:-}" = vm ] || fail "not in an emu VM session (EMU_SESSION=${EMU_SESSION:-} EMU_ROUTE=${EMU_ROUTE:-})"
[ "${XCODE_XCCONFIG_FILE:-}" = /etc/emu/adhoc.xcconfig ] || fail "XCODE_XCCONFIG_FILE is '${XCODE_XCCONFIG_FILE:-}'"
for s in 'CODE_SIGN_STYLE = Manual' 'CODE_SIGN_IDENTITY = -' 'DEVELOPMENT_TEAM =' 'PROVISIONING_PROFILE_SPECIFIER ='; do
  grep -qxF "$s" "$XCODE_XCCONFIG_FILE" || fail "$XCODE_XCCONFIG_FILE lacks '$s'"
done
pass "XCODE_XCCONFIG_FILE=$XCODE_XCCONFIG_FILE"
[ -z "$(git status --porcelain --untracked-files=no)" ] || fail "the clone has tracked changes; the proof runs the repo's scripts unmodified"
pass "unmodified clone at $(git rev-parse --short HEAD)"
ids=$(security find-identity -v -p codesigning 2>&1 || true)
case "$ids" in *"0 valid identities found"*) pass "no signing identity in the guest" ;; *) fail "the guest has a signing identity: $ids" ;; esac

# 2. The repo's own recipes, as they are.
step() {
  local name=$1
  shift
  echo "proof: running $* (log $logs-$name.log)"
  "$@" >"$logs-$name.log" 2>&1
  local rc=$?
  tail -n 20 "$logs-$name.log"
  return "$rc"
}
if [ ! -d "$project.xcodeproj" ]; then
  step generate just generate || fail "just generate failed"
fi
step build just build-ios-tests || fail "just build-ios-tests failed"
# A build that tries to reach a team or the developer portal is the failure option 1 has to rule out.
if grep -n -E -e '-allowProvisioningUpdates|No Account for Team|requires a development team|No profiles for|Provisioning profile .* doesn.t include|Signing for .* requires' "$logs-build.log"; then
  fail "the build asked for a team or a provisioning profile (above)"
fi
pass "the build signed without a team"
step test "$runner" -t "$suite"
rc=$?
# The issue's measurement without signing: 1172 of 4940 unit tests failed, 702 of them .encryptionFailed.
if grep -n -E -e 'encryptionFailed|errSecMissingEntitlement|-34018|missing entitlement' "$logs-test.log"; then
  fail "keychain entitlement errors in $suite (above)"
fi
[ "$rc" -eq 0 ] || fail "$runner -t $suite exited $rc"
pass "$suite passed with no keychain entitlement error"

# 3. The built app carries the app group and a keychain access group. Without a team Xcode writes no
# keychain-access-groups for an app that does not declare them (a team-signed build gets them from the profile), but
# it still writes application-identifier (FAKETEAMID.<bundle id>) into the simulated entitlements, and the keychain
# takes that as the app's default access group.
found=
while IFS= read -r app; do
  ent=$(codesign -d --entitlements - --xml "$app" 2>/dev/null || true)
  bin="$app/$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$app/Info.plist" 2>/dev/null || true)"
  [ -f "$bin" ] && ent="$ent$(strings - "$bin" 2>/dev/null | grep -E 'keychain-access-groups|application-identifier|application-groups' || true)"
  case "$ent" in
    *application-groups*) ;;
    *) continue ;;
  esac
  case "$ent" in
    *keychain-access-groups* | *application-identifier*)
      pass "$app has com.apple.security.application-groups and a keychain access group (keychain-access-groups or application-identifier)"
      found=1
      ;;
  esac
done < <(find . "$HOME/Library/Developer/Xcode/DerivedData" -type d -name '*.app' -path '*-iphonesimulator/*' ! -path '*.app/*' 2>/dev/null)
[ -n "$found" ] || fail "no simulator .app with both the app group and a keychain access group entitlement"

# 4. For the record: a whole unit-test target.
if [ -n "$target" ]; then
  step full "$runner" -t "$target"
  echo "proof: full $target exited $?; summary:"
  grep -E 'Executed [0-9]+ tests?|Test Suite .* (passed|failed)|error: -\[|failed \(' "$logs-full.log" | tail -n 40
fi
echo "PROOF PASS"
