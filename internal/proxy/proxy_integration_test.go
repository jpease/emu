//go:build integration

package proxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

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

// startTestSquid runs a throwaway Squid with the repo's real squid.conf and shipped lists, the vendor lists replaced
// by vendors where it names a tool, and returns the host ports of the listeners at container ports publish (VM, keys
// or mcp listeners: the host is a source they serve), in order.
func startTestSquid(t *testing.T, vendors map[tool.Tool]string, publish ...int) []string {
	return startTestSquidMCP(t, vendors, nil, publish...)
}

// startTestSquidMCP is startTestSquid with mcp as the MCP servers' hosts.
func startTestSquidMCP(t *testing.T, vendors map[tool.Tool]string, mcp []Host, publish ...int) []string {
	t.Helper()
	needDocker(t)
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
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
	name := "emu-proxytest-" + strings.ReplaceAll(t.Name(), "/", "-")
	_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	args := []string{"run", "-d", "--rm", "--name", name}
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
	var ports []string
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
	return ports
}

// The mcp listener (#110) reaches the MCP servers' hosts and nothing else, and those hosts are on no other listener:
// enabling an MCP server adds nothing to any session's egress.
func TestMCPListener(t *testing.T) {
	shell := ClassOf(tool.ToolShell, false)
	ports := startTestSquidMCP(t, nil, []Host{"api.githubcopilot.com"}, ListenerMCP.Port, VMListener(NetDev, shell).Port, ListenerKeys.Port)
	connect := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connect(ports[0], "api.githubcopilot.com"); got != "200" {
		t.Skipf("control failed (offline?): CONNECT api.githubcopilot.com through mcp got %q", got)
	}
	for _, tc := range []struct {
		what, port, host, want string
	}{
		{"mcp", ports[0], "github.com", "403"},
		{"mcp", ports[0], "api.anthropic.com", "403"},
		{"vm-dev-shell", ports[1], "api.githubcopilot.com", "403"},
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
		VMListener(NetLLM, ClassOf(tool.ToolClaude, false)).Port)[0]
	// Positive control: the allowlisted name itself must work, or the checks below prove nothing (offline?).
	if got := curlCode(port, "https://dns.google/"); got == "" || got == "000" {
		t.Skipf("control failed (offline?): https://dns.google/ via the test proxy returned %q", got)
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
// held claude listener refuses api.anthropic.com while the keys listener passes it, and shell reaches no vendor host.
func TestVMListenersPerTool(t *testing.T) {
	claude, held, shell := ClassOf(tool.ToolClaude, false), ClassOf(tool.ToolClaude, true), ClassOf(tool.ToolShell, false)
	ports := startTestSquid(t, nil, VMListener(NetLLM, claude).Port, VMListener(NetLLM, held).Port,
		VMListener(NetDev, shell).Port, ListenerKeys.Port)
	connect := func(port, host string) string {
		out, _ := exec.Command("curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_connect}", "-x", "http://127.0.0.1:"+port, "https://"+host+"/").Output()
		return strings.TrimSpace(string(out))
	}
	if got := connect(ports[0], "api.anthropic.com"); got != "200" {
		t.Skipf("control failed (offline?): CONNECT api.anthropic.com through vm-llm-claude got %q", got)
	}
	for _, tc := range []struct {
		what, port, host, want string
	}{
		{"vm-llm-claude", ports[0], "api.openai.com", "403"},
		{"vm-llm-claude", ports[0], "www.googleapis.com", "403"},
		{"vm-llm-claude", ports[0], "github.com", "403"},
		{"vm-llm-claude-held", ports[1], "api.anthropic.com", "403"},
		{"vm-llm-claude-held", ports[1], "platform.claude.com", "200"},
		{"vm-dev-shell", ports[2], "github.com", "200"},
		{"vm-dev-shell", ports[2], "api.anthropic.com", "403"},
		{"vm-dev-shell", ports[2], "chatgpt.com", "403"},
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
