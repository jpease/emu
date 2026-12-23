# SPIKE #253: the settings every script here uses. Source it. S is the scratch directory: src/ is a copy of the repo with
# emu-vsock.patch applied and built, vm/ the vm_dir with clones of the goldens, cfg/ the config directory with their keys.
S=/Volumes/Extra4/Low/DevData/emu/scratch/253-vsock
X=$S/src/spike/253-vsock
export EMU_INSTANCE=v253 EMU_IT_INSTANCE=v253 EMU_PORT_BASE=6128
export EMU_NET_POOL_LLM=10.253.0.0/18 EMU_NET_POOL_DEV=10.253.64.0/18 EMU_NET_POOL_MCP=10.253.128.0/18
export EMU_CONFIG=$S/cfg EMU_STATE=/tmp/omp-v253/s EMU_TMP=/tmp/omp-v253/t
export EMU_VM_IT_NO_ROOT=1 # the spike never runs sudo
export EMU_SPIKE_VSOCK_CONNECT=${CONNECT:-$S/src/bin/vsock-connect}
V=/tmp/omp-v253/v # the vsock sockets, 0700
vsock() { export EMU_SPIKE_VSOCK_DIR=$V EMU_SPIKE_NO_NIC=1; }
dead() { export EMU_SPIKE_VSOCK_DIR=$V EMU_SPIKE_NO_NIC=dead; }
nat() { unset EMU_SPIKE_VSOCK_DIR EMU_SPIKE_NO_NIC; }
SSH_OPTS=(-F /dev/null -o IdentitiesOnly=yes -o IdentityAgent=none -o GlobalKnownHostsFile=/dev/null
  -o StrictHostKeyChecking=yes -o HostKeyAlias=emu-vm-golden -o BatchMode=yes -o ConnectTimeout=5 -o LogLevel=ERROR)
# boot BUNDLE CPUS GB SECONDS [ARGS]: emu-vm in the background, stopped by its own deadline at the latest. Sets VMPID.
boot() {
  local b=$1 c=$2 m=$3 t=$4; shift 4
  "${EMU_VM:-$S/src/bin/emu-vm}" run "$b" --cpus "$c" --mem-gb "$m" --deadline $(($(date +%s) + t)) --min-free 10737418240 "$@" >>"$S/logs/emu-vm.log" 2>&1 &
  VMPID=$!
}
mac_of() { tr -d ' \n' <"$1/MACAddress.txt"; }
# lease MAC: the newest address bootpd gave it
lease() {
  local m; m=$(printf %s "$1" | sed -E 's/(^|:)0/\1/g')
  awk -F= -v m="1,$m" '/ip_address/{ip=$2} /hw_address/{h=$2} /lease=/{if (h==m) print $2, ip}' /var/db/dhcpd_leases | sort | tail -1 | cut -d' ' -f2
}
export EMU_SPIKE_FILE=$S/zero.bin
mac() { export EMU_CONFIG=$S/cfg-mac; }
