package proxy

import (
	"net/netip"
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
		"proxy.golang.org\nsum.golang.org\nstorage.googleapis.com\nregistry.npmjs.org\npypi.org\nfiles.pythonhosted.org\nindex.crates.io\nstatic.crates.io\n"+
		"repo.hex.pm\nbuilds.hex.pm\nstatic.rust-lang.org\nrepo.maven.apache.org\nplugins.gradle.org\nplugins-artifacts.gradle.org\nrubygems.org\napi.nuget.org\nregistry-1.docker.io\nauth.docker.io\nproduction.cloudflare.docker.com\nproduction.cloudfront.docker.com\n"+
		"docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com\nghcr.io\npkg-containers.githubusercontent.com\n"+
		"github.com\ncodeload.github.com\nraw.githubusercontent.com\nobjects.githubusercontent.com\nrelease-assets.githubusercontent.com\n"+
		"media.githubusercontent.com\ngithub-cloud.githubusercontent.com\ngithub-cloud.s3.amazonaws.com\n" {
		t.Errorf("allow-goproxy.txt = %q", got)
	}
}

// The Go module, registry and GitHub hosts left the dev list: sessions reach them through the proxy only, and the zip
// host, which takes uploads, was never on it (#237, #243, #442). rustup's dist server, which takes none,
// stays on it: the proxy serves it for verify runs, and sessions still reach it directly (D-181).
func TestAllowDevHasNoGoHosts(t *testing.T) {
	b, err := os.ReadFile("../../proxy/allow-dev.txt")
	if err != nil {
		t.Fatal(err)
	}
	set := baseEntries(string(b))
	for _, h := range goproxy.Hosts() {
		if direct := h == goproxy.RustupHost; direct != covered(set, Host(h)) {
			t.Errorf("allow-dev.txt allows %s: %v, want %v", h, !direct, direct)
		}
	}
	for _, h := range []Host{"hex.pm", "plugins.gradle.org", "central.sonatype.com", "ossrh-staging-api.central.sonatype.com",
		"rubygems.org", "www.nuget.org"} {
		if covered(set, h) || !RegistryHost(h) {
			t.Errorf("%s, which takes uploads, is on allow-dev.txt or a repo table may list it", h)
		}
	}
}

// The web-test extension's build downloads Playwright's browsers through the build VM's proxy. No dev session needs that
// host by default, so the extension names it for its build alone.
func TestPlaywrightHostIsTheBuildsAlone(t *testing.T) {
	const host = "cdn.playwright.dev"
	dev, err := os.ReadFile("../../proxy/allow-dev.txt")
	if err != nil {
		t.Fatal(err)
	}
	if covered(baseEntries(string(dev)), host) {
		t.Errorf("allow-dev.txt allows %s", host)
	}
	const file = "../../image/extensions/web-test/build-hosts"
	build, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if hosts, err := ParseHosts(file, string(build)); err != nil || !slices.Contains(hosts, host) {
		t.Errorf("web-test's build hosts %v lack %s (%v)", hosts, host, err)
	}
}

// The registry proxy serves GitHub to the dev sessions' networks alone: not to the llm pool, whose sessions may have the
// registries (D-641), and not to the verify runs' slice. compose.yaml's default names no client.
func TestGitHubClients(t *testing.T) {
	ps := defaultTestPools(t)
	var nets []netip.Prefix
	for _, s := range strings.Split(ps.GitHubClients(), ",") {
		nets = append(nets, netip.MustParsePrefix(s))
	}
	served := func(p Pool) bool {
		return slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Overlaps(p.prefix) })
	}
	for _, c := range classes {
		if !served(ps.Session(NetDev, c)) {
			t.Errorf("a dev %s session has no GitHub", c)
		}
	}
	for name, p := range map[string]Pool{"llm": ps.LLM, "verify": ps.Verify(), "dev key forwarders": ps.Keys(NetDev), "MCP": ps.MCP} {
		if served(p) {
			t.Errorf("the %s networks have GitHub", name)
		}
	}
	compose, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if want := goProxyGitHubEnv + ": ${" + goProxyGitHubEnv + ":-}\n"; !strings.Contains(string(compose), want) {
		t.Errorf("compose.yaml lacks %q", want)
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
		"test: [\"CMD\", \"/emu-goproxy\", \"--check\"]",
		"container_name: ${" + objectPrefixEnv + ":-emu-}goproxy", "\n  " + goProxyService + ":\n", "pull_policy: never",
	} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("compose.yaml lacks %q", want)
		}
	}
	// Its container is on session networks, which must not reach the image route.
	if strings.Contains(string(compose), "--image-port") {
		t.Error("compose.yaml serves the image route in the Docker stack")
	}
}

// The verify runs' networks come from a slice of the dev pool that no session network, key forwarder network or the
// Go module proxy's own network can overlap, and that no listener's source ACL names but net_verify (D-191), which no
// class rule names, so a verify run's address is never taken for a session's (D-181).
func TestVerifyPool(t *testing.T) {
	if len(classes) > verifySlice {
		t.Fatalf("%d classes reach the verify slice %d", len(classes), verifySlice)
	}
	for _, pools := range []string{"", "10.1.0.0/16 10.2.0.0/16", "192.168.10.0/24 192.168.11.0/24"} {
		llm, dev, _ := strings.Cut(pools, " ")
		ps, err := ParsePools(llm, dev, "")
		if err != nil {
			t.Fatal(err)
		}
		v := ps.Verify()
		if !ps.Dev.prefix.Contains(v.prefix.Addr()) || v.prefix.Bits() != ps.Dev.prefix.Bits()+sliceBits {
			t.Errorf("verify pool %s is not a slice of the dev pool %s", v, ps.Dev)
		}
		taken := []netip.Prefix{ps.GoProxy(), ps.Keys(NetDev).prefix, ps.Keys(NetLLM).prefix}
		for _, p := range []NetProfile{NetLLM, NetDev} {
			for _, c := range classes {
				taken = append(taken, ps.Session(p, c).prefix)
			}
		}
		for _, p := range taken {
			if v.prefix.Overlaps(p) {
				t.Errorf("verify pool %s overlaps %s", v, p)
			}
		}
		conf := strings.Replace(squidSourceLines(ps, true, true), "acl net_verify src "+v.String()+"\n", "", 1)
		if strings.Contains(conf, v.String()) || strings.Contains(conf, v.Slot(0).String()) || strings.Contains(conf, "net_verify") {
			t.Errorf("a source ACL other than net_verify names the verify pool %s:\n%s", v, conf)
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

// The self-check expects the Go module proxy to answer a session that reaches it and nothing to answer any other.
func TestGoProxyCheck(t *testing.T) {
	if got := GoProxyCheck(true, "http://g:1"); got != "http://g:1/sumdb/sum.golang.org/supported=200" {
		t.Errorf("with the registry proxy: %s", got)
	}
	if got := GoProxyCheck(false, "http://g:1"); got != "http://g:1/sumdb/sum.golang.org/supported=000" {
		t.Errorf("without it: %s", got)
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
