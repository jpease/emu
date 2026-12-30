//go:build integration

package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
)

// TestMain makes the package an emu instance of its own (testinstance.Enter), as the docker package's integration
// tests are, so nothing the tests run reads or writes the machine's own emu instance. The package's unit tests, which
// expect the default instance, are left to `go test ./...` (testinstance.OnlyIntegrationTests).
func TestMain(m *testing.M) {
	_, file, _, _ := runtime.Caller(0)
	if _, err := testinstance.OnlyIntegrationTests(filepath.Dir(file)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	leave, err := testinstance.Enter()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	leave()
	os.Exit(code)
}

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

// startTestSquid runs a throwaway Squid with the proxy VM's real configuration and the shipped lists, the vendor lists replaced
// by vendors where it names a tool, and returns the host ports of the listeners at container ports publish (VM, keys
// or mcp listeners: the host is a source they serve), in order.
func startTestSquid(t *testing.T, vendors map[tool.Tool]string, publish ...int) []string {
	return startTestSquidMCP(t, vendors, nil, publish...)
}

// startTestSquidMCP is startTestSquid with mcp as the MCP servers' hosts.
func startTestSquidMCP(t *testing.T, vendors map[tool.Tool]string, mcp []Host, publish ...int) []string {
	t.Helper()
	_, _, ports := startTestSquidAt(t, vendors, mcp, publish...)
	return ports
}

// startTestSquidAt is startTestSquidMCP that also returns the container's name and the directory of its rendered
// files, whose sessions directory it mounts as compose.yaml does.
func startTestSquidAt(t *testing.T, vendors map[tool.Tool]string, mcp []Host, publish ...int) (name, dir string, ports []string) {
	t.Helper()
	needDocker(t)
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	dir = t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSessionsConf(dir); err != nil {
		t.Fatal(err)
	}
	in, err := ShippedInputs(root)
	if err != nil {
		t.Fatal(err)
	}
	in.Pools = defaultPoolsForTest(t)
	in.MCP = mcp
	for k, v := range vendors {
		in.Vendors[k] = v
	}
	files, err := RenderProxy(in)
	if err != nil {
		t.Fatal(err)
	}
	files[SquidConfFile] = files[VMSquidConfFiles[0]] // it has the VM listeners too
	name = "emu-proxytest-" + strings.ReplaceAll(t.Name(), "/", "-")
	_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	args := []string{"run", "-d", "--rm", "--name", name, "-v", sessionsDirOf(dir) + ":" + sessionsMount + ":ro"}
	for _, p := range publish {
		args = append(args, "-p", "127.0.0.1::"+strconv.Itoa(p))
	}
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
	for _, p := range publish {
		out, err := exec.Command("docker", "port", name, strconv.Itoa(p)+"/tcp").Output()
		if err != nil {
			t.Fatal(err)
		}
		hostport := strings.TrimSpace(strings.Split(string(out), "\n")[0])
		ports = append(ports, hostport[strings.LastIndex(hostport, ":")+1:])
	}
	// Wait until squid itself answers (a plain-HTTP request is refused with 403); Docker accepts the TCP
	// connection earlier.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && curlCode(ports[0], "http://127.0.0.1/") != "403" {
		time.Sleep(time.Second)
	}
	return name, dir, ports
}

// The shipped health check makes a real Squid move a large access log to access.log.0 and go on logging to a new one.
func TestHealthCheckRotatesSquidsLog(t *testing.T) {
	name, _, ports := startTestSquidAt(t, nil, nil, VMListener(0, NetLLM, ClassOf(tool.ToolClaude, false)).Port)
	inSquid := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", append([]string{"exec", name}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	inSquid("sh", "-c", "head -c 9437184 /dev/zero >> /var/log/squid/access.log")
	inSquid(proxyHealthCheck(t)...)
	size := func(f string) string {
		return inSquid("sh", "-c", "stat -c %s /var/log/squid/"+f+" 2>/dev/null || echo none")
	}
	deadline := time.Now().Add(20 * time.Second)
	for size("access.log.0") == "none" && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if n, err := strconv.Atoi(size("access.log.0")); err != nil || n < 9<<20 {
		t.Fatalf("access.log.0 has size %s, want the rotated log", size("access.log.0"))
	}
	curlCode(ports[0], "http://after-rotation.example/")
	for !strings.Contains(inSquid("cat", "/var/log/squid/access.log"), "after-rotation.example") {
		if time.Now().After(deadline) {
			t.Fatal("Squid does not log to the new access.log")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// The mcp listener (#110) reaches the MCP servers' hosts and nothing else, and those hosts are on no other listener:
// enabling an MCP server adds nothing to any session's egress.
func TestMCPListener(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	ports := startTestSquidMCP(t, nil, []Host{"api.githubcopilot.com"}, ListenerMCP.Port, VMListener(0, NetDev, shell).Port, ListenerKeys.Port)
	connect := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connect(ports[0], "api.githubcopilot.com"); got != "200" {
		t.Fatalf("control failed (offline?): CONNECT api.githubcopilot.com through mcp got %q", got)
	}
	for _, tc := range []struct {
		what, port, host, want string
	}{
		{"mcp", ports[0], "github.com", "403"},
		{"mcp", ports[0], "api.anthropic.com", "403"},
		{"vm0-dev-shell", ports[1], "api.githubcopilot.com", "403"},
		{"keys", ports[2], "api.githubcopilot.com", "403"},
	} {
		if got := connect(tc.port, tc.host); got != tc.want {
			t.Errorf("%s: CONNECT %s got %q, want %s", tc.what, tc.host, got, tc.want)
		}
	}
}

// curlCode returns curl's HTTP status through the proxy ("000" when the CONNECT was refused or failed).
func curlCode(port, url string) string {
	out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_code}", "-x", "http://127.0.0.1:"+port, url).Output()
	return strings.TrimSpace(string(out))
}

// dstdomain does a reverse lookup for IP-literal requests unless told not to, so allowlisting a name (here
// dns.google) must not also allow any IP whose PTR record is that name (8.8.8.8). Literal IPs, in any spelling,
// are never allowed.
func TestProxyAllowlistIgnoresIPLiterals(t *testing.T) {
	port := startTestSquid(t, map[tool.Tool]string{tool.ToolClaude: "dns.google\napi.anthropic.com\n"},
		VMListener(0, NetLLM, ClassOf(tool.ToolClaude, false)).Port)[0]
	// Positive control: the allowlisted name itself must work, or the checks below prove nothing (offline?).
	if got := curlCode(port, "https://dns.google/"); got == "" || got == "000" {
		t.Fatalf("control failed (offline?): https://dns.google/ via the test proxy returned %q", got)
	}
	for _, url := range []string{
		"https://8.8.8.8/",                // PTR is dns.google
		"https://8.8.4.4/",                // PTR is dns.google
		"https://[2001:4860:4860::8888]/", // IPv6 literal, PTR is dns.google
		"https://134744072/",              // 8.8.8.8 as a single decimal number
		"https://0x08.0x08.0x08.0x08/",    // hex octets
		"https://8.8.8.8.nip.io/",         // not allowlisted, resolves to 8.8.8.8
	} {
		if got := curlCode(port, url); got != "000" {
			t.Errorf("%s through the llm listener returned %q, want 000 (CONNECT refused)", url, got)
		}
	}
	if got := curlCode(port, "https://example.com/"); got != "000" {
		t.Errorf("non-allowlisted host returned %q", got)
	}
}

// The macOS VM route's listeners (#186): a claude listener reaches its own vendor's hosts and no other vendor's, the
// held claude listener refuses all of them while the keys listener passes it, and shell reaches no vendor host.
func TestVMListenersPerTool(t *testing.T) {
	claude, held, shell := ClassOf(tool.ToolClaude, false), ClassOf(tool.ToolClaude, true), ClassOf(tool.ToolShell, false)
	ports := startTestSquid(t, nil, VMListener(0, NetLLM, claude).Port, VMListener(0, NetLLM, held).Port,
		VMListener(0, NetDev, shell).Port, ListenerKeys.Port)
	connect := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connect(ports[0], "api.anthropic.com"); got != "200" {
		t.Fatalf("control failed (offline?): CONNECT api.anthropic.com through vm0-llm-claude got %q", got)
	}
	for _, tc := range []struct {
		what, port, host, want string
	}{
		{"vm0-llm-claude", ports[0], "api.openai.com", "403"},
		{"vm0-llm-claude", ports[0], "www.googleapis.com", "403"},
		{"vm0-llm-claude", ports[0], "github.com", "403"},
		{"vm0-llm-claude-held", ports[1], "api.anthropic.com", "403"},
		{"vm0-llm-claude-held", ports[1], "platform.claude.com", "403"},
		{"vm0-dev-shell", ports[2], "static.rust-lang.org", "200"},
		{"vm0-dev-shell", ports[2], "github.com", "403"},
		{"vm0-dev-shell", ports[2], "api.anthropic.com", "403"},
		{"vm0-dev-shell", ports[2], "chatgpt.com", "403"},
		{"keys", ports[3], "api.anthropic.com", "200"},
		{"keys", ports[3], "github.com", "403"},
	} {
		if got := connect(tc.port, tc.host); got != tc.want {
			t.Errorf("%s: CONNECT %s got %q, want %s", tc.what, tc.host, got, tc.want)
		}
	}
}

// Each session has its own internal network: a session cannot reach another session's listening service, and a
// session can use its own profile's proxy listener only.
func defaultPoolsForTest(t *testing.T) Pools {
	t.Helper()
	ps, err := ParsePools("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// Per-session hosts (D-182) are applied with squid -k reconfigure while sessions run: a tunnel opened before the
// reconfigure keeps carrying data after it (the open risk D-182 names), and the fragment's host is allowed from its
// subnet once the reconfigure is done and refused again after the session's end. The test's requests come through a
// published port, so Squid sees the container network's gateway as their source; the fragment's subnet is that address.
func TestReconfigureKeepsLiveTunnels(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	name, dir, ports := startTestSquidAt(t, nil, nil, VMListener(0, NetDev, shell).Port)
	port := ports[0]
	connectCode := func(host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connectCode("static.rust-lang.org"); got != "200" {
		t.Fatalf("control failed (offline?): CONNECT static.rust-lang.org through vm0-dev-shell got %q", got)
	}
	out, err := exec.Command("docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.Gateway}} {{end}}", name).Output()
	gw, perr := netip.ParseAddr(strings.TrimSpace(strings.SplitN(strings.TrimSpace(string(out)), " ", 2)[0]))
	if err != nil || perr != nil {
		t.Fatalf("no gateway address for %s: %v %v", name, err, perr)
	}
	// A tunnel opened before the reconfigure, with its TLS session up.
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Minute))
	if _, err := conn.Write([]byte("CONNECT static.rust-lang.org:443 HTTP/1.1\r\nHost: static.rust-lang.org:443\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %v %v", resp, err)
	}
	tlsConn := tls.Client(&bufferedConn{Conn: conn, r: br}, &tls.Config{ServerName: "static.rust-lang.org"})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("TLS through the tunnel: %v", err)
	}
	reconfigure := func(ctx context.Context, files map[string]string) error { return reconfigureIn(ctx, name, files) }
	sessions := sessionsDirOf(dir)
	src := netip.PrefixFrom(gw, gw.BitLen())
	if got := connectCode("example.com"); got != "403" {
		t.Fatalf("example.com before the session's rule: %q, want 403", got)
	}
	if err := applySessions(context.Background(), sessions, containerPending, func(st sessionState) sessionState {
		return startSession(st, "emu-test-net", src, []Host{"example.com"})
	}, reconfigure); err != nil {
		t.Fatal(err)
	}
	waitFor := func(host, want string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		got := connectCode(host)
		for got != want && time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
			got = connectCode(host)
		}
		if got != want {
			t.Errorf("CONNECT %s got %q, want %s", host, got, want)
		}
	}
	waitFor("example.com", "200")
	// The old tunnel still carries a request and its answer.
	if _, err := tlsConn.Write([]byte("HEAD / HTTP/1.1\r\nHost: static.rust-lang.org\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatalf("writing through the tunnel after the reconfigure: %v", err)
	}
	if resp, err := http.ReadResponse(bufio.NewReader(tlsConn), &http.Request{Method: http.MethodHead}); err != nil {
		t.Fatalf("the tunnel opened before the reconfigure is gone: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if err := applySessions(context.Background(), sessions, containerPending, func(st sessionState) sessionState {
		return endSession(st, "emu-test-net")
	}, reconfigure); err != nil {
		t.Fatal(err)
	}
	waitFor("example.com", "403")
}

// A repo's hosts on a macOS VM slot (D-188) reach that slot's listeners and no other's: two VMs' sessions of different
// repos each reach their own repo's host only; the next session in a slot whose session was killed, of a repo without
// hosts, no longer reaches the killed session's; and emu reap drops the hosts of a killed session whose slot nobody
// took. Each change goes through squid -k reconfigure, as on the host.
func TestSlotHostsPerSlot(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	name, dir, ports := startTestSquidAt(t, nil, nil, VMListener(0, NetDev, shell).Port, VMListener(1, NetDev, shell).Port)
	connectCode := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connectCode(ports[1], "static.rust-lang.org"); got != "200" {
		t.Fatalf("control failed (offline?): CONNECT static.rust-lang.org through vm1-dev-shell got %q", got)
	}
	h := slotHosts{dir: sessionsDirOf(dir), lock: func(context.Context) (func(), error) { return func() {}, nil },
		reconfigure: func(ctx context.Context, files map[string]string) error { return reconfigureIn(ctx, name, files) }}
	waitFor := func(slot int, host, want string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		got := connectCode(ports[slot], host)
		for got != want && time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
			got = connectCode(ports[slot], host)
		}
		if got != want {
			t.Errorf("slot %d: CONNECT %s got %q, want %s", slot, host, got, want)
		}
	}
	ctx := context.Background()
	if err := h.start(ctx, SlotLease{Slot: 0, Session: "a-1.bundle", Slug: "a"}, []Host{"example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := h.start(ctx, SlotLease{Slot: 1, Session: "b-2.bundle", Slug: "b"}, []Host{"example.org"}); err != nil {
		t.Fatal(err)
	}
	waitFor(0, "example.com", "200")
	waitFor(1, "example.org", "200")
	waitFor(0, "example.org", "403")
	waitFor(1, "example.com", "403")
	// Slot 0's session is killed: its lease and hosts stay until the slot's next session starts.
	if err := h.start(ctx, SlotLease{Slot: 0, Session: "c-3.bundle", Slug: "c"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(0, "example.com", "403")
	waitFor(1, "example.org", "200")
	// Slot 1's session is killed and no session takes the slot.
	if _, err := h.reap(ctx, func(int) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	waitFor(1, "example.org", "403")
}

// The docs preset's hosts are refused to a dev session until its repo's hosts carry them, and then each is reached.
func TestDocsPresetHosts(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	name, dir, ports := startTestSquidAt(t, nil, nil, VMListener(0, NetDev, shell).Port)
	connectCode := func(host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+ports[0], "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	for _, host := range PresetDocs.Hosts() {
		if got := connectCode(string(host)); got != "403" {
			t.Errorf("without the preset: CONNECT %s got %q, want 403", host, got)
		}
	}
	h := slotHosts{dir: sessionsDirOf(dir), lock: func(context.Context) (func(), error) { return func() {}, nil },
		reconfigure: func(ctx context.Context, files map[string]string) error { return reconfigureIn(ctx, name, files) }}
	if err := h.start(context.Background(), SlotLease{Slot: 0, Session: "a-1.bundle", Slug: "a"}, PresetDocs.Hosts()); err != nil {
		t.Fatal(err)
	}
	for _, host := range PresetDocs.Hosts() {
		deadline := time.Now().Add(20 * time.Second)
		got := connectCode(string(host))
		for got != "200" && time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
			got = connectCode(string(host))
		}
		if got != "200" {
			t.Errorf("with the preset: CONNECT %s got %q, want 200", host, got)
		}
	}
}

// bufferedConn is a net.Conn whose reads drain r first: the reader that took the CONNECT response may hold the start
// of the TLS stream.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// A macOS VM verify run's verify_allow hosts (D-191) reach its slot's verify listener alone: the listed host passes
// there, an unlisted one (static.rust-lang.org, which every dev listener allows) is refused there, and the slot's session listeners do
// not get the listed host. Without an entry the verify listener allows nothing.
func TestVerifyListenerAllowsItsHostsAlone(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	name, dir, ports := startTestSquidAt(t, nil, nil, VMVerifyListener(0).Port, VMListener(0, NetDev, shell).Port)
	connectCode := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connectCode(ports[1], "static.rust-lang.org"); got != "200" {
		t.Fatalf("control failed (offline?): CONNECT static.rust-lang.org through vm0-dev-shell got %q", got)
	}
	if got := connectCode(ports[0], "static.rust-lang.org"); got != "403" {
		t.Errorf("the verify listener without an entry: CONNECT static.rust-lang.org got %q, want 403", got)
	}
	h := slotHosts{dir: sessionsDirOf(dir), lock: func(context.Context) (func(), error) { return func() {}, nil },
		reconfigure: func(ctx context.Context, files map[string]string) error { return reconfigureIn(ctx, name, files) }}
	if err := h.start(context.Background(), SlotLease{Slot: 0, Session: "verify-1.bundle", Slug: "a", Verify: true}, []Host{"example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ port, host, want string }{
		{ports[0], "example.com", "200"}, {ports[0], "static.rust-lang.org", "403"}, {ports[1], "example.com", "403"},
	} {
		got := connectCode(tc.port, tc.host)
		for deadline := time.Now().Add(20 * time.Second); got != tc.want && time.Now().Before(deadline); got = connectCode(tc.port, tc.host) {
			time.Sleep(500 * time.Millisecond)
		}
		if got != tc.want {
			t.Errorf("port %s: CONNECT %s got %q, want %s", tc.port, tc.host, got, tc.want)
		}
	}
}
