#!/bin/sh
# SPIKE #253, macOS guest without a network device: a primary network service that leads nowhere, so macOS applies the
# system proxy settings (the session's tunnel at 127.0.0.1:3128) and reports a network. feth0 is a fake Ethernet whose
# only peer is feth1, which nothing reads. A guest with a NIC (en0) is left alone.
ifconfig en0 >/dev/null 2>&1 && exit 0
ifconfig feth0 create && ifconfig feth1 create && ifconfig feth0 peer feth1 || exit 1
ifconfig feth0 inet 192.0.2.2/24 up && ifconfig feth1 up || exit 1
scutil <<'SC'
d.init
d.add Addresses * 192.0.2.2
d.add SubnetMasks * 255.255.255.0
d.add Router 192.0.2.1
d.add InterfaceName feth0
set State:/Network/Service/emu-nowhere/IPv4
d.init
d.add HTTPEnable # 1
d.add HTTPPort # 3128
d.add HTTPProxy 127.0.0.1
d.add HTTPSEnable # 1
d.add HTTPSPort # 3128
d.add HTTPSProxy 127.0.0.1
set State:/Network/Service/emu-nowhere/Proxies
quit
SC
