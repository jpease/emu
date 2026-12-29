package vm

import (
	"archive/tar"
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/proxy"
)

// What the proxy VM's guest is given at each boot (D-462): the compose project's files under proxyGuestDir, copied in
// as one tar on the admin's ssh (never a share or an argument), the DNS relay, and a filter that replaces the image's
// (D-392) for the boot. The VM has no network device (D-565), and the image's filter, loaded again at every boot, would
// let nothing over one, nor does this one: the guest has no way out but the relay's ssh (D-466). It lets exactly the
// Squid containers reach the relay's forward to the host's egress forward (proxyvm_egress.go), and sends their DNS to
// the DNS relay, which asks the host's DNS answers (proxyvm_dns.go) over the same ssh. Everything else stays as the
// image has it.

// proxyGuestDir is the proxy VM's compose project: compose.yaml, the override, the variables, the rendered files and
// the Go module cache.
const proxyGuestDir = "/var/lib/emu-proxy"

// proxyGuestRun is where the sidecars' socket directories go, on the guest's tmpfs.
const proxyGuestRun = "/run/emu-proxy"

// proxyConfig is what one boot copies into the guest.
type proxyConfig struct {
	compose  string            // emu's compose.yaml
	files    map[string]string // the rendered Squid configurations and allowlists (policy.ProxyFiles)
	sessions map[string]string // the per-session files (proxy.SessionsFiles)
	pools    proxy.Pools
	digest   string // proxy.FilesDigest of files
	images   proxyImages
}

// tar is the boot's tar stream: compose.yaml, compose.vm.yaml (the override), env (the compose variables),
// proxy.nft (the boot's filter), dnsrelay.py and proxy/ with its sessions/ directory.
func (c proxyConfig) tar() (*bytes.Buffer, error) {
	files := map[string]string{
		"compose.yaml":    c.compose,
		"compose.vm.yaml": proxy.VMComposeOverride(proxyGuestTag(roleSquid)),
		"env": proxy.VMComposeEnv(c.pools, proxyGuestDir+"/proxy", c.digest, proxyGuestTag(roleGoProxy),
			proxyGuestDir+"/gomod", proxyGoProxyUser),
		"proxy.nft":   proxyFilter(),
		"dnsrelay.py": proxyDNSRelay,
		"sshd.conf":   proxySSHD,
	}
	for n, v := range c.files {
		files["proxy/"+n] = v
	}
	for n, v := range c.sessions {
		files["proxy/"+proxy.SessionsMountDir+"/"+n] = v
	}
	return proxyTar(files)
}

// proxyGoProxyUser is the user the Go module proxy runs as in the guest, the image's own, which owns the cache.
const proxyGoProxyUser = "65532:65532"

// proxyTar is a tar of files by path, regular files 0644 in name order, with their directories.
func proxyTar(files map[string]string) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dirs := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		for i := strings.Index(name, "/"); i >= 0; i = nextSlash(name, i) {
			d := name[:i+1]
			if !dirs[d] {
				dirs[d] = true
				if err := tw.WriteHeader(&tar.Header{Name: d, Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
					return nil, err
				}
			}
		}
		b := []byte(files[name])
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	return &buf, tw.Close()
}

// nextSlash is the index of the next slash in name after i, or -1.
func nextSlash(name string, i int) int {
	j := strings.Index(name[i+1:], "/")
	if j < 0 {
		return -1
	}
	return i + 1 + j
}

// proxyFilter is the boot's guest filter: the image's table inet emu_guest (D-392), which lets nothing over a network
// device, with the relay's egress forward (proxy.VMEgressPort) open to the Squid containers
// (proxy.VMSquidAddresses) alone, ahead of every other input rule: not to another container, nor to a process of the
// guest's own (the key forwarders and MCP gateways run in its network namespace, D-463), which reach it over the
// loopback. A NAT table sends the Squids' DNS (to the egress network's gateway, port 53, as the override's dns names
// it) to the DNS relay on proxyDNSRelayPort. Both tables are replaced whole, in one transaction.
func proxyFilter() string {
	addresses := make([]string, len(proxy.VMSquidAddresses))
	for i, a := range proxy.VMSquidAddresses {
		addresses[i] = a.String()
	}
	squids, gw := "{ "+strings.Join(addresses, ", ")+" }", proxy.VMEgressGateway.String()
	return `# written by emu for its proxy VM (DECISIONS D-462, D-466): the image's guest filter, and only the Squids reach the way out.
destroy table inet emu_guest
destroy table ip emu_proxy_nat
table inet emu_guest {
	chain input {
		type filter hook input priority filter - 10; policy drop;
		tcp dport ` + strconv.Itoa(proxy.VMEgressPort) + ` ip saddr != ` + squids + ` drop
		tcp dport ` + strconv.Itoa(proxy.VMEgressPort) + ` meta nfproto ipv6 drop
		iifname "lo" accept
		iifname != "en*" accept
	}
	chain output {
		type filter hook output priority filter - 10; policy drop;
		oifname "lo" accept
		oifname != "en*" accept
	}
	chain forward {
		type filter hook forward priority filter - 10; policy accept;
		iifname "en*" drop
		oifname "en*" drop
	}
}
table ip emu_proxy_nat {
	chain prerouting {
		type nat hook prerouting priority dstnat; policy accept;
		iifname != "en*" ip saddr ` + squids + ` ip daddr ` + gw + ` meta l4proto { tcp, udp } th dport 53 redirect to :` + strconv.Itoa(proxyDNSRelayPort) + `
	}
}
`
}

// proxySSHD is the proxy VM's sshd drop-in: the admin's local forwards may reach the sidecars' Unix sockets (D-463),
// and its remote forwards may listen on exactly the DNS forward's loopback port (proxyDNSGuest) and the egress
// forward's address on the egress network (proxyEgressGuest, D-466), which GatewayPorts no would move to the loopback,
// out of the Squid containers' reach. Only emu's keys log in (D-391), and the admin has root in the guest anyway; the
// session VMs keep the image's settings.
var proxySSHD = `# written by emu for its proxy VM (DECISIONS D-463, D-466): local forwards may reach the sidecars' sockets, and
# remote forwards listen on the DNS relay's port and on Squid's way out.
PermitOpen any
GatewayPorts clientspecified
PermitListen ` + proxyDNSGuest + ` ` + proxyEgressGuest + `
`

// proxyDNSRelayPort is the DNS relay's UDP port in the guest, unprivileged.
const proxyDNSRelayPort = 5300

// proxyDNSRelay is the guest's DNS relay (D-462), run by the image's Python 3 (cloud-init's) as a transient unit with a
// dynamic user: each UDP question on proxyDNSRelayPort is asked over TCP of proxyDNSGuest, the relay ssh's forward to
// the host's DNS answers, and the answer goes back as one datagram. At most 64 questions are open at once.
var proxyDNSRelay = `# written by emu for its proxy VM (DECISIONS D-462): the Squid containers' DNS, asked of emu on the host.
import socket, struct, threading

UPSTREAM = ("127.0.0.1", ` + strings.TrimPrefix(proxyDNSGuest, "127.0.0.1:") + `)
LISTEN = ("0.0.0.0", ` + strconv.Itoa(proxyDNSRelayPort) + `)
OPEN = threading.BoundedSemaphore(64)


def recvn(s, n):
    b = b""
    while len(b) < n:
        c = s.recv(n - len(b))
        if not c:
            raise EOFError
        b += c
    return b


def ask(q):
    with socket.create_connection(UPSTREAM, timeout=10) as t:
        t.sendall(struct.pack(">H", len(q)) + q)
        return recvn(t, struct.unpack(">H", recvn(t, 2))[0])


def answer(u, q, peer):
    try:
        u.sendto(ask(q), peer)
    except Exception:
        pass
    finally:
        OPEN.release()


u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
u.bind(LISTEN)
while True:
    q, peer = u.recvfrom(4096)
    if OPEN.acquire(blocking=False):
        threading.Thread(target=answer, args=(u, q, peer), daemon=True).start()
`

// proxySetupScript runs as root (the admin's sudo) with the boot's tar on stdin (proxyConfig.tar): it refuses a guest
// with a way out of its own (linuxUplinks), as a session's self-check does, unpacks the tar into a fresh directory,
// loads the boot's filter, puts the files in place under proxyGuestDir (the Go module cache, owned by the module
// proxy's user, stays), removes any sidecar an earlier run left, starts the DNS relay, and brings the compose project
// down and up again, healthy.
const proxySetupScript = `set -euo pipefail
umask 022
` + linuxUplinks + `
u=$(uplinks "")
if [ -n "$u" ]; then echo "the proxy VM has an interface that leads out: ${u//$'\n'/; }" >&2; exit 1; fi
D=` + proxyGuestDir + `
install -d -o root -g root -m 755 "$D"
rm -rf "$D/in"
install -d -o root -g root -m 700 "$D/in"
tar -x -C "$D/in" --no-same-owner --no-same-permissions -f -
# A kernel that oopses has bad memory (Virtualization.framework has handed 4 KiB-page guests zeroed kernel pages while
# the Mac swaps): it panics and halts (the framework does not act on its reboot) instead of half working and writing
# damaged data to the disk the next boot keeps; the supervisor's health check stops the VM and boots it again.
/usr/sbin/sysctl -q -w kernel.panic_on_oops=1
/usr/sbin/nft -f "$D/in/proxy.nft"
# The image's sshd lets local forwards reach only the loopback's TCP ports (PermitOpen 127.0.0.1:*, which refuses every
# Unix socket); the sidecars' sockets need the admin's forwards to reach them (D-463). sshd keeps the first value it
# reads, and this file sorts before the image's 000-emu.conf. Each connection's sshd reads it, from the next one on.
install -m 644 "$D/in/sshd.conf" /etc/ssh/sshd_config.d/00-emu-proxy.conf
/usr/sbin/sshd -t
install -d -o 65532 -g 65532 -m 700 "$D/gomod"
install -d -o root -g root -m 755 ` + proxyGuestRun + `
ids=$(/usr/bin/docker ps -aq --filter label=emu.proxyvm.sidecar)
if [ -n "$ids" ]; then /usr/bin/docker rm -f $ids >/dev/null; fi
rm -rf "$D/proxy.old"
if [ -e "$D/proxy" ]; then mv "$D/proxy" "$D/proxy.old"; fi
mv "$D/in/proxy" "$D/proxy"
chmod -R a+rX,go-w "$D/proxy"
install -m 644 "$D/in/compose.yaml" "$D/compose.yaml"
install -m 644 "$D/in/compose.vm.yaml" "$D/compose.vm.yaml"
install -m 600 "$D/in/env" "$D/env"
install -m 644 "$D/in/dnsrelay.py" "$D/dnsrelay.py"
rm -rf "$D/proxy.old" "$D/in"
systemctl stop emu-proxy-dns.service >/dev/null 2>&1 || true
systemctl reset-failed emu-proxy-dns.service >/dev/null 2>&1 || true
systemd-run --quiet --unit emu-proxy-dns --property DynamicUser=yes --property Restart=always /usr/bin/python3 "$D/dnsrelay.py"
compose() {
  /usr/bin/docker compose --project-name emu --project-directory "$D" --env-file "$D/env" -f "$D/compose.yaml" -f "$D/compose.vm.yaml" "$@"
}
# What Docker restarted at its start (restart: unless-stopped) after a stop it did not see, with its networks' leftover
# addresses, goes first: the boot starts the project afresh.
compose down --remove-orphans --timeout 5 >/dev/null 2>&1 || true
compose up -d --wait --wait-timeout 120
`

func proxySetupCommand() string {
	return remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", proxySetupScript, "emu")
}

// proxyReconfigureScript runs as root with a tar of the per-session files on stdin (sessionsTar): each replaces the
// guest's copy by rename, a list the tar no longer holds is removed, and proxyReconfigureCommand has the Squids parse
// and reread their configuration after it. The script runs on when its ssh is cut off, so the next one waits for its
// lock.
const proxyReconfigureScript = `set -euo pipefail
umask 022
S=` + proxyGuestDir + `/proxy/` + proxy.SessionsMountDir + `
exec 9>"$S.lock"
flock 9
N=$(mktemp -d "$S.in.XXXXXX")
trap 'rm -rf "$N"' EXIT
tar -x -C "$N" --no-same-owner --no-same-permissions -f -
for f in "$N"/*; do
  [ -f "$f" ] || continue
  chmod 644 "$f"
  mv -f "$f" "$S/$(basename "$f")"
done
for f in "$S"/*.txt; do
  [ -e "$f" ] || continue
  grep -qF "$(basename "$f")" "$S/sessions.conf" || rm -f "$f"
done
`

func proxyReconfigureCommand() string {
	script := proxyReconfigureScript
	for _, args := range proxy.VMReconfigureArgs(proxy.VMSquidContainers) {
		script += remoteCommand(append([]string{"/usr/bin/docker"}, args...)...) + "\n"
	}
	return remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", script, "emu")
}

// sessionsTar is a tar of the per-session files, flat.
func sessionsTar(files map[string]string) (*bytes.Buffer, error) { return proxyTar(files) }
