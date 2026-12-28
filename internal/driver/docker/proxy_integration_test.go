//go:build integration

package docker

import (
	"context"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	proxypkg "github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

// composeProxyImage returns the proxy image reference from compose.yaml, so the test runs the pinned image.
func composeProxyImage(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if ref, ok := strings.CutPrefix(strings.TrimSpace(line), "image: "); ok {
			return ref
		}
	}
	t.Fatal("no image in compose.yaml")
	return ""
}

// testVendors are vendor lists for the tests: each tool's real hosts, and dns.google on claude's as a control host
// that answers fast.
var testVendors = map[tool.Tool]string{
	tool.ToolClaude: "dns.google\napi.anthropic.com\nplatform.claude.com\n",
	tool.ToolCodex:  "api.openai.com\nauth.openai.com\n",
	tool.ToolGemini: "generativelanguage.googleapis.com\nwww.googleapis.com\n",
}

// startTestSquid runs a throwaway Squid with the repo's real squid.conf and shipped lists, the vendor lists replaced
// by testVendors and dns.google as the owner's allow_llm, and returns its container name. Sessions reach it on their networks.
func startTestSquid(t *testing.T) string {
	t.Helper()
	return startTestSquidWith(t)
}

// startTestSquidWith is startTestSquid with extra `docker run` flags (before the image), such as --dns.
func startTestSquidWith(t *testing.T, runFlags ...string) string {
	t.Helper()
	needDocker(t)
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// squid.conf includes sessions/sessions.conf, which compose.yaml mounts as a directory (D-182).
	if err := proxypkg.EnsureSessionsConf(dir); err != nil {
		t.Fatal(err)
	}
	in, err := proxypkg.ShippedInputs(root)
	if err != nil {
		t.Fatal(err)
	}
	in.Pools = defaultPoolsForTest(t)
	maps.Copy(in.Vendors, testVendors)
	in.ExtraLLM = []proxypkg.Host{"dns.google"} // the owner's allow_llm
	files, err := proxypkg.RenderProxy(in)
	if err != nil {
		t.Fatal(err)
	}
	name := "emu-proxytest-" + strings.ReplaceAll(t.Name(), "/", "-")
	_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	args := append([]string{"run", "-d", "--rm", "--name", name, "-v", filepath.Join(dir, "sessions") + ":/etc/squid/sessions:ro"}, runFlags...)
	for f, content := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-v", filepath.Join(dir, f)+":/etc/squid/"+f+":ro")
	}
	args = append(args, composeProxyImage(t, root))
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("starting test squid: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
	// Wait until squid listens inside its container.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && exec.Command("docker", "exec", name, "bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/3128").Run() != nil {
		time.Sleep(time.Second)
	}
	return name
}

func defaultPoolsForTest(t *testing.T) proxypkg.Pools {
	t.Helper()
	ps, err := proxypkg.ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// testNet creates network name on subnet (internal unless told otherwise), joins the proxy to it as emu-proxy (and
// alias, unless "") and removes both at cleanup.
func testNet(t *testing.T, proxy, name string, subnet netip.Prefix, alias string, internal bool) {
	t.Helper()
	args := networkCreateArgs(name, subnet, repo.SlugFor("/r/isolation"), Deadline(time.Now().Add(10*time.Minute).Unix()))
	if !internal {
		// Docker refuses the isolated gateway mode on a non-internal network, so drop it with --internal.
		if i := slices.Index(args, "com.docker.network.bridge.gateway_mode_ipv4=isolated"); i > 0 && args[i-1] == "-o" {
			args = slices.Delete(args, i-1, i+1)
		}
		args = slices.DeleteFunc(args, func(a string) bool { return a == "--internal" })
	}
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("network create: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "network", "disconnect", "-f", name, proxy).Run()
		_ = exec.Command("docker", "network", "rm", name).Run()
	})
	connect := []string{"network", "connect", "--alias", proxypkg.ProxyHost}
	if alias != "" {
		connect = append(connect, "--alias", alias)
	}
	if out, err := exec.Command("docker", append(connect, name, proxy)...).CombinedOutput(); err != nil {
		t.Fatalf("network connect: %v\n%s", err, out)
	}
}

// Each session has its own internal network from its class's pool slice: a session cannot reach another session's
// listening service, can use only its own profile's listener, reaches only its own vendor's hosts, and with a held key
// none of them; the forwarder's network reaches the API host through the keys listener.
func TestSessionNetworksIsolate(t *testing.T) {
	proxy := startTestSquid(t)
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	pools := defaultPoolsForTest(t)
	claude, held := proxypkg.ClassOf(tool.ToolClaude, false), proxypkg.ClassOf(tool.ToolClaude, true)

	// Last slots of each slice, away from where sessions start.
	start := func(name string, subnet netip.Prefix, alias string) {
		t.Helper()
		testNet(t, proxy, name+"-net", subnet, alias, true)
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
		if out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--network", name+"-net", "--entrypoint", "sleep", image, "600").CombinedOutput(); err != nil {
			t.Fatalf("starting %s: %v\n%s", name, err, out)
		}
	}
	start("emu-proxytest-llm-a", pools.Session(proxypkg.NetLLM, claude).Slot(-1), "")
	start("emu-proxytest-llm-b", pools.Session(proxypkg.NetLLM, claude).Slot(-2), "")
	start("emu-proxytest-dev-a", pools.Session(proxypkg.NetDev, claude).Slot(-1), "")
	start("emu-proxytest-held", pools.Session(proxypkg.NetLLM, held).Slot(-1), "")
	start("emu-proxytest-shell", pools.Session(proxypkg.NetLLM, proxypkg.ClassOf(tool.ToolShell, false)).Slot(-1), "")
	start("emu-proxytest-keys", pools.Keys(proxypkg.NetLLM).Slot(-1), keysProxyAlias)

	// The CONNECT status Squid answered ("000" when the listener did not answer at all).
	viaProxy := func(from, proxyHost, port, host string) string {
		out, _ := exec.Command("docker", "exec", from, "curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}",
			"-x", "http://"+proxyHost+":"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	own := func(from, port, host string) string { return viaProxy(from, proxypkg.ProxyHost, port, host) }
	if got := own("emu-proxytest-llm-a", "3128", "dns.google"); got != "200" {
		t.Fatalf("control failed (offline?): llm session through its own listener got %q", got)
	}
	for _, tc := range []struct{ what, from, port, host, want string }{
		{"claude reaches its API host", "emu-proxytest-llm-a", "3128", "api.anthropic.com", "200"},
		{"claude: an OpenAI host", "emu-proxytest-llm-a", "3128", "api.openai.com", "403"},
		{"claude: a Google host", "emu-proxytest-llm-a", "3128", "www.googleapis.com", "403"},
		{"claude: a Google API host", "emu-proxytest-llm-a", "3128", "generativelanguage.googleapis.com", "403"},
		{"dev claude through dev", "emu-proxytest-dev-a", "3129", "dns.google", "200"},
		{"dev claude: an OpenAI host", "emu-proxytest-dev-a", "3129", "auth.openai.com", "403"},
		{"held claude: its API host direct", "emu-proxytest-held", "3128", "api.anthropic.com", "403"},
		{"held claude: the rest of its list", "emu-proxytest-held", "3128", "platform.claude.com", "403"},
		{"held claude: the owner's allow_llm", "emu-proxytest-held", "3128", "dns.google", "200"},
		{"shell: no vendor host", "emu-proxytest-shell", "3128", "api.anthropic.com", "403"},
		{"llm session on the dev listener", "emu-proxytest-llm-a", "3129", "dns.google", "403"},
		{"llm session on the keys listener", "emu-proxytest-llm-a", "3130", "api.anthropic.com", "403"},
		{"held session on the keys listener", "emu-proxytest-held", "3130", "api.anthropic.com", "403"},
		{"llm session on a VM listener", "emu-proxytest-llm-a", "3132", "dns.google", "403"},
		{"dev session on the llm listener", "emu-proxytest-dev-a", "3128", "dns.google", "403"},
		{"dev session on the keys listener", "emu-proxytest-dev-a", "3130", "api.anthropic.com", "403"},
		{"forwarder network on the llm listener", "emu-proxytest-keys", "3128", "dns.google", "403"},
	} {
		if got := own(tc.from, tc.port, tc.host); got != tc.want {
			t.Errorf("%s: %s through %s, CONNECT %s got %q, want %s", tc.what, tc.from, tc.port, tc.host, got, tc.want)
		}
	}
	// The forwarder's route: on its own network, through the keys listener under the alias, to the API hosts only.
	if got := viaProxy("emu-proxytest-keys", keysProxyAlias, "3130", "api.anthropic.com"); got != "200" {
		t.Errorf("the forwarder network's CONNECT api.anthropic.com through the keys listener got %q, want 200", got)
	}
	if got := viaProxy("emu-proxytest-keys", keysProxyAlias, "3130", "dns.google"); got != "403" {
		t.Errorf("the forwarder network's CONNECT dns.google through the keys listener got %q, want 403", got)
	}

	// A service listening in one session is invisible to every other, even on the same profile.
	if out, err := exec.Command("docker", "exec", "-d", "emu-proxytest-llm-b", "python3", "-m", "http.server", "8000").CombinedOutput(); err != nil {
		t.Fatalf("starting listener: %v\n%s", err, out)
	}
	ipOut, err := exec.Command("docker", "inspect", "-f", `{{(index .NetworkSettings.Networks "emu-proxytest-llm-b-net").IPAddress}}`, "emu-proxytest-llm-b").Output()
	if err != nil {
		t.Fatal(err)
	}
	ip := strings.TrimSpace(string(ipOut))
	probe := func(from, host string) string {
		out, _ := exec.Command("docker", "exec", from, "curl", "-s", "-m", "3", "-o", "/dev/null", "-w", "%{http_code}", "http://"+host+":8000/").Output()
		return strings.TrimSpace(string(out))
	}
	deadlineT := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadlineT) && probe("emu-proxytest-llm-b", "127.0.0.1") != "200" {
		time.Sleep(500 * time.Millisecond)
	}
	if got := probe("emu-proxytest-llm-b", "127.0.0.1"); got != "200" {
		t.Fatalf("control failed: listener does not answer inside its own session (%q)", got)
	}
	for _, from := range []string{"emu-proxytest-llm-a", "emu-proxytest-dev-a"} {
		if got := probe(from, ip); got != "000" {
			t.Errorf("%s reached another session's listener at %s: %q", from, ip, got)
		}
	}
}

// sessionNetworkForCheck creates a session network of class c (internal unless open) with the proxy joined, and
// returns its name.
func sessionNetworkForCheck(t *testing.T, proxyName string, p proxypkg.NetProfile, c proxypkg.Class, open bool) string {
	t.Helper()
	net := "emu-selfcheck-" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "-") + "-net"
	testNet(t, proxyName, net, defaultPoolsForTest(t).Session(p, c).Slot(-3), "", !open)
	return net
}

// The claim in docs/reference/network-controls.md that DNS for external names fails inside a session network, on a session network
// (not verify's --network none container), and that the start check passes on a correctly built one, for a claude
// session with and without a held key and for shell.
func TestSessionCannotResolveExternalNames(t *testing.T) {
	proxyName := startTestSquid(t)
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	for _, c := range []proxypkg.Class{proxypkg.ClassOf(tool.ToolClaude, false), proxypkg.ClassOf(tool.ToolClaude, true),
		proxypkg.ClassOf(tool.ToolShell, false)} {
		t.Run(c.String(), func(t *testing.T) {
			net := sessionNetworkForCheck(t, proxyName, proxypkg.NetLLM, c, false)
			out, err := exec.Command("docker", "run", "--rm", "--network", net, "--entrypoint", "getent", image, "ahosts", "example.com").CombinedOutput()
			if err == nil {
				t.Fatalf("an external name resolved inside the session network:\n%s", out)
			}
			if err := checkSessionNetwork(context.Background(), "", net, image, proxypkg.NetLLM, false, c, nil); err != nil {
				t.Errorf("the start check refused a correctly built network: %v", err)
			}
		})
	}
}

// A session network created without --internal is refused by the start check.
func TestSelfCheckRefusesNetworkWithoutInternal(t *testing.T) {
	proxyName := startTestSquid(t)
	c := proxypkg.ClassOf(tool.ToolClaude, false)
	net := sessionNetworkForCheck(t, proxyName, proxypkg.NetLLM, c, true)
	err := checkSessionNetwork(context.Background(), "", net, config.EnvOr("EMU_IMAGE", "emu:latest"), proxypkg.NetLLM, false, c, nil)
	if err == nil || !strings.Contains(err.Error(), "self-check failed") {
		t.Fatalf("err = %v, want a self-check refusal", err)
	}
}

// A network from another class's slice fails the start check: a held claude session's check on a plain claude
// network finds api.anthropic.com reachable.
func TestSelfCheckRefusesWrongClassNetwork(t *testing.T) {
	proxyName := startTestSquid(t)
	net := sessionNetworkForCheck(t, proxyName, proxypkg.NetLLM, proxypkg.ClassOf(tool.ToolClaude, false), false)
	err := checkSessionNetwork(context.Background(), "", net, config.EnvOr("EMU_IMAGE", "emu:latest"), proxypkg.NetLLM, false,
		proxypkg.ClassOf(tool.ToolClaude, true), nil)
	if err == nil || !strings.Contains(err.Error(), "api.anthropic.com") {
		t.Fatalf("err = %v, want a refusal naming api.anthropic.com", err)
	}
}

// stubResolverScript is a DNS server on UDP 53 that logs the name of every query to /tmp/queries and answers
// dns.google with 10.0.0.1 (a private address) and every other name with NXDOMAIN.
const stubResolverScript = `
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.bind(("0.0.0.0", 53))
while True:
    data, addr = s.recvfrom(512)
    i, labels = 12, []
    while data[i]:
        labels.append(data[i + 1:i + 1 + data[i]].decode())
        i += data[i] + 1
    name = ".".join(labels)
    qtype = int.from_bytes(data[i + 1:i + 3], "big")
    question = data[12:i + 5]
    with open("/tmp/queries", "a") as f:
        f.write(name + "\n")
    if name == "dns.google":
        if qtype == 1:
            ans = b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x3c\x00\x04\x0a\x00\x00\x01"
            s.sendto(data[:2] + b"\x81\x80\x00\x01\x00\x01\x00\x00\x00\x00" + question + ans, addr)
        else:
            s.sendto(data[:2] + b"\x81\x80\x00\x01\x00\x00\x00\x00\x00\x00" + question, addr)
    else:
        s.sendto(data[:2] + b"\x81\x83\x00\x01\x00\x00\x00\x00\x00\x00" + question, addr)
`

// Squid must not look up a name before the allowlist has matched it: a lookup carries the name to whatever DNS
// server the proxy uses, a channel out for any session. With a stub resolver as the proxy's only one, a CONNECT
// to a name off the list on any listener must leave no query, and an allowlisted name that resolves to 10.0.0.1 must
// still be refused (after its lookup).
func TestSquidDoesNotResolveNamesOffTheAllowlist(t *testing.T) {
	needDocker(t)
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	stub := "emu-proxytest-stubdns"
	_ = exec.Command("docker", "rm", "-f", "-v", stub).Run()
	if out, err := exec.Command("docker", "run", "-d", "--rm", "--name", stub, "--entrypoint", "python3", image, "-c", stubResolverScript).CombinedOutput(); err != nil {
		t.Fatalf("starting the stub resolver: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", stub).Run() })
	ipOut, err := exec.Command("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", stub).Output()
	if err != nil || strings.TrimSpace(string(ipOut)) == "" {
		t.Fatalf("the stub resolver's address: %v %q", err, ipOut)
	}
	proxy := startTestSquidWith(t, "--dns", strings.TrimSpace(string(ipOut)))
	pools := defaultPoolsForTest(t)
	claude := proxypkg.ClassOf(tool.ToolClaude, false)
	sessions := map[string]string{"llm": "emu-proxytest-dns-llm", "dev": "emu-proxytest-dns-dev"}
	start := func(name string, subnet netip.Prefix) {
		t.Helper()
		testNet(t, proxy, name+"-net", subnet, "", true)
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
		if out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--network", name+"-net", "--entrypoint", "sleep", image, "600").CombinedOutput(); err != nil {
			t.Fatalf("starting %s: %v\n%s", name, err, out)
		}
	}
	start(sessions["llm"], pools.Session(proxypkg.NetLLM, claude).Slot(-1))
	start(sessions["dev"], pools.Session(proxypkg.NetDev, claude).Slot(-1))
	connect := func(from, port, host string) string {
		out, _ := exec.Command("docker", "exec", from, "bash", "-c", selfCheckConnect+`; connect "http://`+proxypkg.ProxyHost+`:$1" "$2"`, "_", port, host).Output()
		return strings.TrimSpace(string(out))
	}
	queries := func() string {
		out, _ := exec.Command("docker", "exec", stub, "cat", "/tmp/queries").Output()
		return string(out)
	}
	// Control: the stub is the proxy's resolver, and a lookup of an allowlisted name is a query it sees.
	if got := connect(sessions["llm"], "3128", "dns.google"); got != "403" {
		t.Fatalf("control: an allowlisted name resolving to 10.0.0.1 got %q on the llm listener, want 403", got)
	}
	if !strings.Contains(queries(), "dns.google\n") {
		t.Fatalf("control: the stub resolver saw no query for dns.google, so the proxy does not use it:\n%s", queries())
	}
	if got := connect(sessions["dev"], "3129", "dns.google"); got != "403" {
		t.Errorf("an allowlisted name resolving to 10.0.0.1 got %q on the dev listener, want 403", got)
	}
	// Every listener, from a source it serves and from ones it refuses: a name off the list is refused, unresolved.
	for _, tc := range []struct{ from, port string }{
		{sessions["llm"], "3128"}, {sessions["llm"], "3129"}, {sessions["llm"], "3130"}, {sessions["llm"], "3131"}, {sessions["llm"], "3132"},
		{sessions["dev"], "3128"}, {sessions["dev"], "3129"}, {sessions["dev"], "3130"}, {sessions["dev"], "3131"}, {sessions["dev"], "3151"},
	} {
		name := "exfil-" + tc.from[len(tc.from)-3:] + tc.port + ".x.example"
		if got := connect(tc.from, tc.port, name); got != "403" {
			t.Errorf("%s through %s: CONNECT %s got %q, want 403", tc.from, tc.port, name, got)
		}
		if strings.Contains(queries(), name) {
			t.Errorf("%s through %s: the proxy looked %s up before refusing it", tc.from, tc.port, name)
		}
	}
}
