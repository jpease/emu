# SPIKE #253: what a macOS session sees of the network, for a guest with a NIC and one without. Run by the session's tool.
s() { echo "--- $*"; "$@" 2>&1; }
s ifconfig -a
s netstat -rn
s networksetup -listallnetworkservices
s networksetup -listallhardwareports
s scutil --nwi
s scutil --proxy
s scutil --dns
s hostname
s scutil --get LocalHostName
s sntp -t 2 time.apple.com
echo "--- direct"; for t in "1.1.1.1 443" "192.168.64.1 22" "192.168.64.1 53"; do nc -z -G 3 $t && echo "$t REACHED" || echo "$t blocked"; done
s curl -sS -m 20 -o /dev/null -w '%{http_code}\n' https://github.com
s curl -sS -m 5 --noproxy '*' -o /dev/null -w '%{http_code}\n' https://github.com
s dscacheutil -q host -a name localhost
s python3 -c 'import socket; print(socket.gethostbyname("localhost")); print(socket.getfqdn())'
cat > /tmp/net.swift <<'SWIFT'
import Foundation
import Network
let m = NWPathMonitor(); let g = DispatchSemaphore(value: 0)
m.pathUpdateHandler = { p in print("NWPathMonitor:", p.status, p.availableInterfaces.map(\.name)); g.signal() }
m.start(queue: .global()); g.wait()
func get(_ u: String, proxyEnv: Bool) {
    let c = URLSessionConfiguration.ephemeral; c.timeoutIntervalForRequest = 20
    if proxyEnv { c.connectionProxyDictionary = ["HTTPSEnable": 1, "HTTPSProxy": "127.0.0.1", "HTTPSPort": 3128] }
    let d = DispatchSemaphore(value: 0)
    URLSession(configuration: c).dataTask(with: URL(string: u)!) { _, r, e in
        print("URLSession", u, "explicit proxy:", proxyEnv, "->", (r as? HTTPURLResponse)?.statusCode ?? 0, (e as NSError?).map { "\($0.domain) \($0.code) \($0.localizedDescription)" } ?? "")
        d.signal()
    }.resume(); d.wait()
}
get("https://github.com", proxyEnv: false)
get("https://github.com", proxyEnv: true)
get("http://127.0.0.1:3131/sumdb/sum.golang.org/supported", proxyEnv: false)
get("http://localhost:3131/sumdb/sum.golang.org/supported", proxyEnv: false)
SWIFT
s xcrun swift /tmp/net.swift
