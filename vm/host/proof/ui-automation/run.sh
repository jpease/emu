#!/bin/bash
# Proof that a macOS UI test runs in a macOS VM session (#390), run as the agent in a copy of this directory that is a
# git repo of its own. It passes when the hosted unit test and then the UI test each ran exactly one test and passed.
#   run.sh [IDLE-SECONDS]   wait that long, without input, before the UI test
# Exit status: 0 both passed; 1 the control (the build or the unit test) failed, so the result says nothing about UI
# automation; 2 usage; 3 the UI test failed for want of Automation Mode; 4 it failed for another reason.
set -uo pipefail

idle=${1:-0}
[[ "$idle" =~ ^[0-9]+$ ]] || { echo "usage: run.sh [IDLE-SECONDS]" >&2; exit 2; }
cd "$(dirname "$0")" || exit 1
out=$HOME/ui-proof
rm -rf "$out"
mkdir -p "$out"

# state WHEN: what decides whether a UI test can run. Recorded, not judged.
state() {
  echo "--- state $1 ($(date '+%H:%M:%S'))"
  echo "macOS $(sw_vers -productVersion) ($(sw_vers -buildVersion)), $(xcodebuild -version | tr '\n' ' ')"
  automationmodetool 2>&1
  DevToolsSecurity -status 2>&1
  echo "_developer: $(dsmemberutil checkmembership -U "$(id -un)" -G _developer 2>&1)"
  pmset -g 2>&1 | grep -E '^ *(displaysleep|sleep|disksleep) '
  echo "screen saver idle time: $(defaults -currentHost read com.apple.screensaver idleTime 2>&1 | tail -n 1)"
  echo "screen locked: $(ioreg -n Root -d1 -a | plutil -extract IOConsoleLocked raw -o - - 2>&1)"
  pgrep -lf 'ScreenSaverEngine|SecurityAgent|Setup Assistant' || echo "no screen saver, SecurityAgent or Setup Assistant process"
}

# run_tests TARGET LIMIT: runs one test target. xcodebuild gets SIGTERM after LIMIT seconds.
run_tests() {
  local target=$1 limit=$2 pid timer rc
  xcodebuild test-without-building -project UIProof.xcodeproj -scheme UIProof -destination platform=macOS \
    -derivedDataPath "$out/dd" -parallel-testing-enabled NO -only-testing:"$target" >"$out/$target.log" 2>&1 &
  pid=$!
  (sleep "$limit" && echo "run.sh: stopped after ${limit}s" >>"$out/$target.log" && kill "$pid") 2>/dev/null &
  timer=$!
  wait "$pid"
  rc=$?
  kill "$timer" 2>/dev/null
  tail -n 40 "$out/$target.log"
  [ "$rc" -eq 0 ] && [ "$(grep -c "^Test Case .* passed (" "$out/$target.log")" -eq 1 ]
}

state "at the start"
xcodegen generate --quiet || { echo "PROOF CONTROL FAILED: xcodegen"; exit 1; }
if ! xcodebuild build-for-testing -project UIProof.xcodeproj -scheme UIProof -destination platform=macOS \
  -derivedDataPath "$out/dd" >"$out/build.log" 2>&1; then
  tail -n 40 "$out/build.log"
  echo "PROOF CONTROL FAILED: the build"
  exit 1
fi
run_tests UIProofTests 300 || { echo "PROOF CONTROL FAILED: the unit test"; exit 1; }
echo "proof ok: the hosted unit test passed"

if [ "$idle" -gt 0 ]; then
  echo "waiting ${idle}s without input"
  sleep "$idle"
  state "after the wait"
fi
if run_tests UIProofUITests 600; then
  echo "PROOF PASS: the UI test passed after ${idle}s idle"
  exit 0
fi
state "after the failure"
screencapture -x "$out/screen.png" 2>&1 && echo "screenshot: $out/screen.png"
log show --last 15m --style compact --predicate \
  'process == "testmanagerd" OR process == "automationmode-writer" OR process CONTAINS "UIProof"' >"$out/unified.log" 2>&1
tail -n 40 "$out/unified.log"
if grep -q 'Timed out while enabling automation mode' "$out/UIProofUITests.log"; then
  echo "PROOF FAIL: no Automation Mode"
  exit 3
fi
echo "PROOF FAIL: another reason"
exit 4
