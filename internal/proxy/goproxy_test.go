package proxy

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/goproxy"
)

// The goproxy listener serves the Go module proxy's network alone, which reaches no other listener; its list is the
// one place proxy.golang.org, sum.golang.org and storage.googleapis.com are allowed, and the refusals come before
// any allow (#237).
func TestRenderSquidConfGoProxy(t *testing.T) {
	conf := renderTest(t, true)
	for _, want := range []string{"http_port 3151 name=goproxy", "acl on_goproxy myportname goproxy",
		"acl net_goproxy src 10.2.224.0/28", "http_access deny on_goproxy !net_goproxy",
		"http_access deny net_goproxy !on_goproxy"} {
		if !strings.Contains(conf, want+"\n") {
			t.Errorf("squid.conf lacks %q", want)
		}
	}
	if strings.Index(conf, "http_access deny net_goproxy !on_goproxy") > strings.Index(conf, "http_access allow") {
		t.Error("an allow rule precedes the goproxy refusals")
	}
	tmpl, err := os.ReadFile("../../proxy/squid.conf.in")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`acl goproxy_hosts dstdomain -n "/etc/squid/allow-goproxy.txt"`, "http_access allow on_goproxy goproxy_hosts" + " !private_dst !private_dst6"} {
		if !strings.Contains(string(tmpl), "\n"+want+"\n") {
			t.Errorf("squid.conf.in lacks %q", want)
		}
	}
	if strings.Count(string(tmpl), "goproxy_hosts") != 2 {
		t.Error("goproxy_hosts is allowed beyond the goproxy listener")
	}
	if got := goproxyList(); got != "# The Go module proxy's upstream hosts (internal/goproxy); emu writes this file.\n"+
		"proxy.golang.org\nsum.golang.org\nstorage.googleapis.com\nregistry.npmjs.org\npypi.org\nfiles.pythonhosted.org\nindex.crates.io\nstatic.crates.io\n" {
		t.Errorf("allow-goproxy.txt = %q", got)
	}
}

// The Go module and registry hosts left the dev list: sessions reach them through the proxy only, and the zip host,
// which takes uploads, was never on it (#237, #243).
func TestAllowDevHasNoGoHosts(t *testing.T) {
	b, err := os.ReadFile("../../proxy/allow-dev.txt")
	if err != nil {
		t.Fatal(err)
	}
	set := baseEntries(string(b))
	for _, h := range goproxy.Hosts() {
		if covered(set, Host(h)) {
			t.Errorf("allow-dev.txt allows %s", h)
		}
	}
}

// The Go module proxy's network is a /28 of the dev pool's slice before the key forwarders', which no class's
// sessions take, so no session network can overlap it; compose.yaml's default is the default pools' value.
func TestGoProxySubnet(t *testing.T) {
	if len(classes) > goproxySlice {
		t.Fatalf("%d classes reach the Go module proxy's slice %d", len(classes), goproxySlice)
	}
	ps := defaultTestPools(t)
	sub := ps.GoProxy()
	if sub.Bits() != SessionSubnetBits || !ps.Dev.prefix.Contains(sub.Addr()) || ps.Keys(NetDev).prefix.Overlaps(sub) {
		t.Errorf("subnet %s outside the dev pool or on the key forwarders' slice", sub)
	}
	for _, p := range []NetProfile{NetLLM, NetDev} {
		for _, c := range classes {
			if ps.Session(p, c).prefix.Overlaps(sub) {
				t.Errorf("%s %s sessions' slice overlaps %s", p, c, sub)
			}
		}
	}
	compose, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"${" + goProxySubnetEnv + ":-" + sub.String() + "}",
		"HTTPS_PROXY: http://emu-proxy-goproxy:" + strconv.Itoa(SquidPortGoProxy),
		`"127.0.0.1:${` + ProxyPortGoProxyEnv + ":-" + strconv.Itoa(PortsAt(DefaultPortBase).GoProxy()) + "}:" + strconv.Itoa(goproxy.Port) + `"`,
		"${" + GoProxyImageEnv + ":-", "${" + goProxyCacheEnv + ":-", "${" + goProxyUserEnv + ":-",
		"container_name: " + GoProxyContainer, "\n  " + goProxyService + ":\n", "pull_policy: never",
	} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("compose.yaml lacks %q", want)
		}
	}
}

// A recreated proxy gets a compose run of its own, since --force-recreate would recreate the Go module proxy too; the
// Go module proxy is left out when an older one serves live sessions.
func TestUpRuns(t *testing.T) {
	up := []string{"compose", "-f", "c.yaml", "up", "-d", "--wait"}
	with := func(extra ...string) []string { return append(slices.Clone(up), extra...) }
	for _, tc := range []struct {
		recreate, withGo bool
		want             [][]string
	}{
		{false, true, [][]string{with("proxy", "goproxy")}},
		{false, false, [][]string{with("proxy")}},
		{true, true, [][]string{with("--force-recreate", "proxy"), with("goproxy")}},
		{true, false, [][]string{with("--force-recreate", "proxy")}},
	} {
		got := upRuns("c.yaml", tc.recreate, tc.withGo)
		if !slices.EqualFunc(got, tc.want, slices.Equal) {
			t.Errorf("upRuns(%v, %v) = %q, want %q", tc.recreate, tc.withGo, got, tc.want)
		}
	}
}

// The self-check expects the Go module proxy to answer on dev and nothing to answer on llm.
func TestGoProxyCheck(t *testing.T) {
	if got := GoProxyCheck(NetDev, "http://g:1"); got != "http://g:1/sumdb/sum.golang.org/supported=200" {
		t.Errorf("dev: %s", got)
	}
	if got := GoProxyCheck(NetLLM, "http://g:1"); got != "http://g:1/sumdb/sum.golang.org/supported=000" {
		t.Errorf("llm: %s", got)
	}
}

// A run that recreates nothing is tried without --wait, naming the same services; a force-recreate run is not, since
// it always needs the new container healthy before the session starts.
func TestNoWait(t *testing.T) {
	fast, services, ok := noWait([]string{"compose", "-f", "c.yaml", "up", "-d", "--wait", "proxy", "goproxy"})
	if !ok || !slices.Equal(fast, []string{"compose", "-f", "c.yaml", "up", "-d", "proxy", "goproxy"}) || !slices.Equal(services, []string{"proxy", "goproxy"}) {
		t.Errorf("noWait = %q, %q, %v", fast, services, ok)
	}
	if _, _, ok := noWait([]string{"compose", "-f", "c.yaml", "up", "-d", "--wait", "--force-recreate", "proxy"}); ok {
		t.Error("a force-recreate run must wait")
	}
	if _, _, ok := noWait([]string{"compose", "-f", "c.yaml", "up", "-d", "--wait"}); ok {
		t.Error("a run naming no service has nothing to check")
	}
}
