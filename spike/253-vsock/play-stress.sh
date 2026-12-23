# N short ssh connections, 6 at a time: how many end before ssh authenticates. EMU_VM and CONNECT name older builds.
N=${N:-600}; : >"$S/logs/stress.err"
export -f g agent; export S K KH A SOCK EMU_SPIKE_VSOCK_CONNECT; declare -p SSH_OPTS >"$S/logs/opts.sh"
seq "$N" | xargs -P 6 -n 1 bash -c '. "$S/logs/opts.sh"; SSH_OPTS+=(-o LogLevel=INFO); agent true 2>>"$S/logs/stress.err" || echo fail' | sort | uniq -c
sort "$S/logs/stress.err" | uniq -c | sort -rn | head -5; uptime
