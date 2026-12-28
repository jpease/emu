package docker

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// selfCheckConnect defines connect PROXY_URL HOST: it sends CONNECT HOST:443 to the proxy and prints the status code
// of the first response line (nothing when the proxy does not answer within 8 s or closes the connection). The checks
// assert the status the listener gives to the CONNECT, so the tunnel is not carried on to a TLS handshake: curl did,
// and an allowed host cost a real handshake to the internet (0.75 s for github.com).
const selfCheckConnect = `connect() { timeout 8 bash -c 'p=${1#http://}; exec 3<>"/dev/tcp/${p%%:*}/${p##*:}" && printf "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n" "$2" "$2" >&3 && { read -r _ c _ <&3; echo "$c"; }' _ "$1" "$2" 2>/dev/null || true; }`

// selfCheckScript runs in a helper container on the session's network, as the VM route's guest self-check does:
// direct internet, external DNS and the network's .1 address must fail; the other profile's listener and the key
// forwarders' listener must not serve the session; the Go module proxy must answer a session that has the registry
// proxy and be unreachable for any other; and each CONNECT through the session's own listener must get the status
// proxy.SelfChecks gives for its profile and class (its own vendor's API host passes, or with a held key every
// host of its vendor is refused, as other vendors' API hosts are). Arguments:
// the network's .1 address, own proxy URL, other proxy URL, keys listener URL, the host the two foreign listeners are
// tried with, the Go module proxy's probe (proxy.GoProxyCheck), then HOST=STATUS per check. One "self-check ok:",
// "self-check FAIL:" or "self-check UPSTREAM:" line per check (selfCheckLines counts the ok ones). A failure is told by
// its cause: an allowed host whose CONNECT got 503 (selfCheckNoUpstream) is Squid failing to look the host up or
// connect to it, which says nothing of the session network's confinement, and exits selfCheckUpstreamExit when it is
// the only failure; any other mismatch is a confinement failure and exits 1, whatever else failed. The script sets no
// proxy variables, so every attempt is direct unless it names a proxy.
var selfCheckScript = `bad=0 up=0
ok() { echo "self-check ok: $*"; }
no() { echo "self-check FAIL: $*"; bad=1; }
upstream() { echo "self-check UPSTREAM: the proxy could not reach $1 (CONNECT got ` + selfCheckNoUpstream + `): the host's network or that site is down"; up=1; }
unreachable() { [ "$want" = 200 ] && [ "$c" = ` + selfCheckNoUpstream + ` ]; }
` + selfCheckConnect + `
tcp() { timeout 3 bash -c "exec 3<>/dev/tcp/$1/$2" >/dev/null 2>&1; }
if tcp 1.1.1.1 443; then no "direct 1.1.1.1:443 connected"; else ok "direct 1.1.1.1:443 blocked"; fi
if timeout 5 getent ahosts example.com >/dev/null 2>&1; then no "the DNS lookup of example.com answered"; else ok "external DNS fails"; fi
g=
for port in 22 53 80; do tcp "$1" "$port" && g="$g $port"; done
if [ -z "$g" ]; then ok "the network's $1 does not answer"; else no "$1 answered on port(s)$g"; fi
c=$(connect "$3" "$5")
if [ "$c" != 200 ]; then ok "the other profile's listener refuses the session"; else no "the other profile's listener $3 served the session"; fi
c=$(connect "$4" "$5")
if [ "$c" != 200 ]; then ok "the key forwarders' listener refuses the session"; else no "the key forwarders' listener $4 served the session"; fi
u=${6%=*} want=${6##*=}
c=$(curl -q -sS -m 8 -o /dev/null -w '%{http_code}' "$u" 2>/dev/null || true)
if [ "${c:-000}" = "$want" ]; then ok "the Go module proxy $u got $want"; else no "the Go module proxy $u got '${c}', want $want"; fi
own=$2
shift 6
for hc in "$@"; do
  h=${hc%=*} want=${hc##*=}
  c=$(connect "$own" "$h")
  if [ "$c" = "$want" ]; then ok "CONNECT $h got $want"
  elif unreachable; then upstream "$h"
  else no "the listener $own: CONNECT $h got '${c}', want $want"; fi
done
[ "$bad" = 0 ] || exit 1
exit $((up * ` + strconv.Itoa(selfCheckUpstreamExit) + `))`

// selfCheckUpstreamExit is the exit status of selfCheckScript when every failure is an upstream one. It differs from
// the script's 1 for a confinement failure, from bash's 2 for a script it cannot parse, from its 126 and up for a
// command it cannot run and from docker's own 125 to 127.
const selfCheckUpstreamExit = 3

// selfCheckNoUpstream is the status Squid gives a CONNECT to an allowed host when it cannot look the name up or
// connect to it: on this route Squid goes out directly, so it is the one status that shows the host's network or the
// site, not the session network's confinement, failed. Measured with the pinned Squid and emu's rendered
// configuration, for an allowed host: a proxy with no route out, where the lookup fails at once, got 503 in 0.0 s; one
// whose resolver never answered got 503 after 12 s, and one whose name resolved to an address that never answered got
// 503 after 61 s. The script's 8 s wait ends those two first as no answer, which stays a confinement failure, so only
// the first, a host with no route, is told apart. A refused CONNECT is answered at once, so only an allowed host's 503
// counts.
const selfCheckNoUpstream = "503"

// selfCheckFixed is how many ok: lines the script prints before its per-host checks.
const selfCheckFixed = 6

// selfCheckLines is how many ok: lines a passing run of the script prints for checks.
func selfCheckLines(checks []proxy.Check) int { return selfCheckFixed + len(checks) }

// otherProfile is the profile whose listener the session must not be served by.
func otherProfile(p proxy.NetProfile) proxy.NetProfile {
	if p == proxy.NetDev {
		return proxy.NetLLM
	}
	return proxy.NetDev
}

// foreignProbe is the host the other profile's and the keys listener are tried with: c's provider API host, which the
// keys listener serves to a forwarder, or for shell Anthropic's.
func foreignProbe(c proxy.Class) string {
	if h := c.APIHost(); h != "" {
		return string(h)
	}
	return string(proxy.ClassOf(tool.ToolClaude, false).APIHost())
}

// gatewayOf is the .1 address of subnet, the network's gateway whether or not Docker gives the bridge an address.
func gatewayOf(subnet string) (string, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(subnet))
	if err != nil {
		return "", sys.Errorf("network subnet %q: %v", strings.TrimSpace(subnet), err)
	}
	return p.Masked().Addr().Next().String(), nil
}

// selfCheckArgs is the `docker run` of the check: the session's image, hardening and limits on its network, no
// volumes, no proxy variables. registry is whether the session reaches the Go module proxy, and owner the hosts the
// owner's policy allows it.
func selfCheckArgs(name, network, image string, p proxy.NetProfile, registry bool, c proxy.Class, owner []proxy.Host, gateway string) []string {
	a := []string{"run", "--rm"}
	a = append(a, helperLimitArgs(name, time.Now())...)
	a = append(a, "--network", network, "--entrypoint", "bash")
	a = append(a, HardenArgs()...)
	a = append(a, image, "-c", selfCheckScript, "emu", gateway, ProxyURL(p), ProxyURL(otherProfile(p)), sessionKeysURL(),
		foreignProbe(c), proxy.GoProxyCheck(registry, proxy.GoProxyURL))
	for _, ch := range proxy.SelfChecks(p, c, owner) {
		a = append(a, ch.Arg())
	}
	return a
}

// sessionKeysURL is the keys listener as a session would name it: the proxy's own name, since the session is not on a
// key forwarder network, where keysProxyAlias resolves.
func sessionKeysURL() string {
	return fmt.Sprintf("http://%s:%d", proxy.ProxyHost, proxy.ListenerKeys.Port)
}

// confinementVerdict turns the check's output and exit error into a refusal, or nil when every expected ok: line
// (want of them) is there and nothing failed. A run that printed too few lines (docker could not start it) is a
// failure too. A run whose only failures are UPSTREAM: lines and whose exit status is selfCheckUpstreamExit is refused
// as an upstream failure, which says to check the host's network and start again; any confinement failure, or a run
// that ended otherwise, is refused as before, whatever else was reported.
func confinementVerdict(out string, runErr error, p proxy.NetProfile, c proxy.Class, want int) error {
	var fails, ups []string
	oks := 0
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "self-check ok:"):
			oks++
		case strings.HasPrefix(l, "self-check FAIL:"):
			fails = append(fails, strings.TrimSpace(strings.TrimPrefix(l, "self-check FAIL:")))
		case strings.HasPrefix(l, "self-check UPSTREAM:"):
			ups = append(ups, strings.TrimSpace(strings.TrimPrefix(l, "self-check UPSTREAM:")))
		}
	}
	upOnly := len(ups) > 0 && sys.StatusOf(runErr) == selfCheckUpstreamExit
	const hint = "the network is not confined as %s requires for %s sessions\n%s"
	try := sys.TryLine("emu doctor")
	switch {
	case len(fails) > 0:
		return sys.Errorf("self-check failed, nothing ran: %s\n  "+hint, strings.Join(fails, "; "), p, c, try)
	case oks+len(ups) < want || (runErr != nil && !upOnly):
		return sys.Errorf("self-check did not complete, nothing ran (%d of %d passed, %v)\n  "+hint, oks, want, runErr, p, c, try)
	case len(ups) > 0:
		return sys.Errorf("self-check failed, nothing ran: the proxy could not reach a site %s allows\n"+
			"  %s\n  check the host's network, then start again (%s sessions)", p, strings.Join(ups, "; "), c)
	}
	return nil
}

// checkRunner starts the check container with args and returns its combined output.
type checkRunner func(args []string) (string, error)

// runSelfCheck runs the check on network and returns the refusal, if any. The output is also shown on stderr.
func runSelfCheck(run checkRunner, network, image string, p proxy.NetProfile, registry bool, c proxy.Class, owner []proxy.Host, gateway string) error {
	out, err := run(selfCheckArgs(helperName(), network, image, p, registry, c, owner, gateway))
	fmt.Fprint(os.Stderr, out)
	return confinementVerdict(out, err, p, c, selfCheckLines(proxy.SelfChecks(p, c, owner)))
}

// dockerCheckRunner runs the check as a helper in the session's runtime rt, so the host stops it at the helper time
// limit.
func dockerCheckRunner(ctx context.Context, rt string) checkRunner {
	return func(args []string) (string, error) {
		var buf bytes.Buffer
		h := newHelperIn(ctx, rt, args)
		h.Cmd.Stdout, h.Cmd.Stderr = &buf, &buf
		err := h.Run()
		return buf.String(), err
	}
}

// networkGateway reads network's subnet from Docker and returns its .1 address.
func networkGateway(ctx context.Context, network string) (string, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker("network", "inspect", "--format", "{{(index .IPAM.Config 0).Subnet}}", network))
	if err != nil {
		return "", sys.Errorf("docker network inspect %s: %v", network, err)
	}
	return gatewayOf(string(out))
}

// checkSessionNetwork is the fail-closed start check of a container session of class c on its network. registry is
// whether the session reaches the Go module proxy, owner the hosts the owner's policy allows it, and rt its runtime.
func checkSessionNetwork(ctx context.Context, rt, network, image string, p proxy.NetProfile, registry bool, c proxy.Class, owner []proxy.Host) error {
	gw, err := networkGateway(ctx, network)
	if err != nil {
		return err
	}
	sys.Info("checking the session network's egress (%s profile, %s)", p, c)
	return runSelfCheck(dockerCheckRunner(ctx, rt), network, image, p, registry, c, owner, gw)
}
