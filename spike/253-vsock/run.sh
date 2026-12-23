#!/bin/bash
# SPIKE #253: run.sh vsock|nat TEST-REGEXP [LABEL]: one go test run of the patched driver, bounded; waits up to 30
# minutes for a 1-minute load below 16. The log is $S/logs/LABEL.log.
set -uo pipefail
. "$(dirname "$0")/env.sh"
mode=$1 re=$2 label=${3:-$1-$(date +%H%M%S)}
for _ in $(seq 360); do
  load=$(sysctl -n vm.loadavg | awk "{print \$2}"); awk "BEGIN{exit !($load<16)}" && break; sleep 5
done
if awk "BEGIN{exit !($load>=16)}"; then echo "load $load for 30 minutes; not booting" >&2; exit 75; fi
"$mode"; case $re in *Mac*|*TestVM*) mac ;; esac
cd "$S/src/internal/driver/vm" || exit 1
echo "SPIKE start $(date '+%F %T') mode $mode load $(sysctl -n vm.loadavg)" >"$S/logs/$label.log"
"$S/src/bin/vm.test" -test.run "$re" -test.v -test.count=1 -test.timeout "${LIMIT:-40m}" >>"$S/logs/$label.log" 2>&1
rc=$?
echo "SPIKE end $(date '+%F %T') rc $rc load $(sysctl -n vm.loadavg)" >>"$S/logs/$label.log"
/bin/ps -axo pid,etime,command | grep -E "253-vsock.*(emu-vm|vm\.test|vsock-connect)" | grep -v -e grep -e run.sh
exit $rc
