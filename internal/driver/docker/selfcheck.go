package docker

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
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
// forwarders' listener must not serve the session; the Go module proxy must answer on dev and be unreachable on llm;
// and each CONNECT through the session's own listener must get the status proxy.SelfChecks gives for its profile and
// class (its own vendor's hosts pass, other vendors' API hosts and, with a held key, its own are refused). Arguments:
// the network's .1 address, own proxy URL, other proxy URL, keys listener URL, the host the two foreign listeners are
// tried with, the Go module proxy's probe (proxy.GoProxyCheck), then HOST=STATUS per check. One "self-check ok:" or
// "self-check FAIL:" line per check (selfCheckLines counts them); exit 1 on a failure. The script sets no proxy
// variables, so every attempt is direct unless it names a proxy.
const selfCheckScript = `bad=0
ok() { echo "self-check ok: $*"; }
no() { echo "self-check FAIL: $*"; bad=1; }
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
  if [ "$c" = "$want" ]; then ok "CONNECT $h got $want"; else no "the listener $own: CONNECT $h got '${c}', want $want"; fi
done
exit "$bad"`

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
// volumes, no proxy variables.
func selfCheckArgs(name, network, image string, p proxy.NetProfile, c proxy.Class, gateway string) []string {
	a := []string{"run", "--rm"}
	a = append(a, helperLimitArgs(name, time.Now())...)
	a = append(a, "--network", network, "--entrypoint", "bash")
	a = append(a, hardenArgs()...)
	a = append(a, image, "-c", selfCheckScript, "emu", gateway, ProxyURL(p), ProxyURL(otherProfile(p)), sessionKeysURL(),
		foreignProbe(c), proxy.GoProxyCheck(p, proxy.GoProxyURL))
	for _, ch := range proxy.SelfChecks(p, c) {
		a = append(a, ch.Arg())
	}
	return a
}

// sessionKeysURL is the keys listener as a session would name it: the proxy's own name, since the session is not on a
// key forwarder network, where keysProxyAlias resolves.
func sessionKeysURL() string {
	return fmt.Sprintf("http://%s:%d", proxy.ProxyContainer, proxy.ListenerKeys.Port)
}

// confinementVerdict turns the check's output and exit error into a refusal, or nil when every expected ok: line
// (want of them) is there and nothing failed. A run that printed too few lines (docker could not start it) is a
// failure too.
func confinementVerdict(out string, runErr error, p proxy.NetProfile, c proxy.Class, want int) error {
	var fails []string
	oks := 0
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "self-check ok:"):
			oks++
		case strings.HasPrefix(l, "self-check FAIL:"):
			fails = append(fails, strings.TrimSpace(strings.TrimPrefix(l, "self-check FAIL:")))
		}
	}
	const hint = "its network is not confined as the %s profile requires for %s sessions; nothing ran. Run emu doctor, and check whether a Docker update changed --internal or DNS behaviour (just integration)"
	switch {
	case len(fails) > 0:
		return sys.Errorf("the session's self-check failed: %s; "+hint, strings.Join(fails, "; "), p, c)
	case oks < want || runErr != nil:
		return sys.Errorf("the session's self-check did not complete (%d of %d checks passed, %v); "+hint, oks, want, runErr, p, c)
	}
	return nil
}

// checkRunner starts the check container with args and returns its combined output.
type checkRunner func(args []string) (string, error)

// runSelfCheck runs the check on network and returns the refusal, if any. The output is also shown on stderr.
func runSelfCheck(run checkRunner, network, image string, p proxy.NetProfile, c proxy.Class, gateway string) error {
	out, err := run(selfCheckArgs(helperName(), network, image, p, c, gateway))
	fmt.Fprint(os.Stderr, out)
	return confinementVerdict(out, err, p, c, selfCheckLines(proxy.SelfChecks(p, c)))
}

// dockerCheckRunner runs the check as a helper, so the host stops it at the helper time limit.
func dockerCheckRunner(ctx context.Context) checkRunner {
	return func(args []string) (string, error) {
		var buf bytes.Buffer
		h := newHelper(ctx, args)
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

// checkSessionNetwork is the fail-closed start check of a container session of class c on its network.
func checkSessionNetwork(ctx context.Context, network, image string, p proxy.NetProfile, c proxy.Class) error {
	gw, err := networkGateway(ctx, network)
	if err != nil {
		return err
	}
	sys.Info("checking the session network's egress (%s profile, %s)", p, c)
	return runSelfCheck(dockerCheckRunner(ctx), network, image, p, c, gw)
}
