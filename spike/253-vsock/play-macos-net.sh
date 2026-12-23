# Whether the guest can be given a primary network service, and so its proxy settings, that leads nowhere. No tunnel runs
# here: a small HTTP server on 127.0.0.1:3128 stands for the proxy, so a 200 means URLSession used the system's proxy.
look() { echo "== $1"; admin 'networksetup -listallnetworkservices | tail -n +2; scutil --nwi | sed -n 1,8p; scutil --proxy | grep -E "HTTPS?(Enable|Port|Proxy)"; netstat -rnf inet | sed -n 4,9p'; agent 'xcrun swift /tmp/net.swift'; }
admin 'mkdir -p /tmp/w && cat >/tmp/net.swift && chmod 644 /tmp/net.swift' <net.swift
agent 'cat >/tmp/p.py; (nohup python3 /tmp/p.py >/tmp/p.log 2>&1 &)' <<'PY'
import http.server
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self): self.send_response(200); self.send_header("Content-Length", "2"); self.end_headers(); self.wfile.write(b"ok")
http.server.HTTPServer(("127.0.0.1", 3128), H).serve_forever()
PY
sleep 2
look "as booted, mode ${MODE:-vsock}"
if [ "${MODE:-vsock}" = vsock ]; then
  admin 'sudo -n sh -c "ifconfig feth0 create && ifconfig feth1 create && ifconfig feth0 peer feth1 && ifconfig feth0 inet 192.0.2.2/24 up && ifconfig feth1 up"; printf "%s\n" "d.init" "d.add Addresses * 192.0.2.2" "d.add SubnetMasks * 255.255.255.0" "d.add Router 192.0.2.1" "d.add InterfaceName feth0" "set State:/Network/Service/emu-nowhere/IPv4" "d.init" "d.add HTTPEnable # 1" "d.add HTTPPort # 3128" "d.add HTTPProxy 127.0.0.1" "d.add HTTPSEnable # 1" "d.add HTTPSPort # 3128" "d.add HTTPSProxy 127.0.0.1" "set State:/Network/Service/emu-nowhere/Proxies" quit | sudo -n scutil; sleep 3; ifconfig feth0'
  look "with a feth pair and a dynamic-store service"
else
  admin 'sudo -n networksetup -setmanual Ethernet 192.0.2.2 255.255.255.0 192.0.2.1; sleep 4; ifconfig en0'
  look "with a static address on the dead link"
  for i in $(seq 20); do agent "echo connection $i" 2>&1 | tail -1; sleep 3; done
fi
