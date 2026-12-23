#!/bin/bash
# SPIKE #253: returns once the 1-minute load is below 16, or 1 after an hour.
for _ in $(seq 720); do l=$(sysctl -n vm.loadavg | awk '{print $2}'); awk "BEGIN{exit !($l<16)}" && { echo "load $l at $(date +%T)"; exit 0; }; sleep 5; done; echo "load $l"; exit 1
