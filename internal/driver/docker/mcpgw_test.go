package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

func mcpTestPlan() *mcprun.Plan {
	return &mcprun.Plan{Config: mcpgw.Config{Servers: []mcpgw.Server{
		{Name: "tracker", URL: "https://mcp.example.com/mcp", Read: []string{"list_issues"}}}}}
}

func mcpContainerPlan(t *testing.T, o driver.RunOptions, env []string) containerPlan {
	t.Helper()
	h := containerHost{env: env, keyImage: "emu-keyproxy:0123", term: "xterm", pid: 7, now: time.Unix(1795000000, 0),
		mcp: mcpTestPlan(), mcpImage: "emu-mcpgw:4567", mcpDir: t.TempDir()}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if p.mcp == nil {
		t.Fatal("no MCP gateway planned")
	}
	return p
}

func TestPlanContainerMCPClaude(t *testing.T) {
	p := mcpContainerPlan(t, claudeOpts, nil)
	name := p.id.MCP()
	if p.mcp.plan.Config.Session != p.id.String() || p.mcp.plan.Config.Route != "docker" {
		t.Errorf("gateway configuration session %q route %q", p.mcp.plan.Config.Session, p.mcp.plan.Config.Route)
	}
	env := envValues(p.args)
	if v := env["NO_PROXY"]; len(v) != 1 || !strings.HasSuffix(v[0], ","+name) {
		t.Errorf("NO_PROXY = %q, want it to end with %s", v, name)
	}
	want := []string{"--mcp-config", `{"mcpServers":{"emu-tracker":{"type":"http","url":"http://` + name + `:8080/tracker/mcp"}}}`}
	if !containsRun(p.args, append([]string{"img", "claude"}, want...)) {
		t.Errorf("session command lacks the gateway's servers: %q", p.args)
	}
	if !strings.Contains(p.banner, "MCP servers tracker through "+name) {
		t.Errorf("banner %q", p.banner)
	}
	if p.mcp.settings != "" || slices.Contains(p.args, "-v") && strings.Contains(strings.Join(p.args, " "), geminiSettingsPath) {
		t.Error("a claude session got gemini's settings file")
	}
}

func TestMCPArgs(t *testing.T) {
	p := mcpContainerPlan(t, claudeOpts, nil)
	a := p.mcp.args
	for _, run := range [][]string{
		{"--name", p.id.MCP(), "--network", p.id.MCPNetwork()},
		{"-e", "HTTPS_PROXY=http://emu-proxy-mcp:3131", "emu-mcpgw:4567", "--port", "8080"},
		{"--memory", "128m", "--memory-swap", "128m", "--cpus", "1", "--pids-limit", "64", "--ulimit", "core=0"},
		strings.Fields(SidecarLogOpts),
	} {
		if !containsRun(a, run) {
			t.Errorf("gateway args %q lack %q", a, run)
		}
	}
	l := labels(a)
	for _, want := range []string{"emu=1", deadlineLabel + "=" + p.deadline.String(), p.id.label()} {
		if !slices.Contains(l, want) {
			t.Errorf("gateway labels %q lack %q", l, want)
		}
	}
	if p.mcp.network != p.id.Network() {
		t.Errorf("the gateway joins %q, want the session's network", p.mcp.network)
	}
}

func TestPlanContainerMCPCodex(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolCodex
	p := mcpContainerPlan(t, o, nil)
	want := []string{"-c", `mcp_servers.emu-tracker.url="http://` + p.id.MCP() + `:8080/tracker/mcp"`}
	if !containsRun(p.args, want) {
		t.Errorf("codex lacks %q: %q", want, p.args)
	}
}

func TestPlanContainerMCPGemini(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolGemini
	for _, held := range []bool{false, true} {
		var env []string
		if held {
			env = []string{"GEMINI_API_KEY=" + fakeKey}
		}
		p := mcpContainerPlan(t, o, env)
		if (p.keys != nil) != held {
			t.Fatalf("held %v: key forwarder %v", held, p.keys)
		}
		if v := envValues(p.args)["GEMINI_CLI_SYSTEM_SETTINGS_PATH"]; !slices.Equal(v, []string{geminiSettingsPath}) {
			t.Errorf("held %v: GEMINI_CLI_SYSTEM_SETTINGS_PATH = %q", held, v)
		}
		if !containsRun(p.args, []string{"-v", p.mcp.settings + ":" + geminiSettingsPath + ":ro"}) {
			t.Errorf("held %v: no read-only settings mount in %q", held, p.args)
		}
		if err := writeMCPFile(p.mcp); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(p.mcp.settings)
		if err != nil {
			t.Fatal(err)
		}
		if want := string(mcprun.GeminiSettings(p.mcp.url, []string{"tracker"}, held)); string(b) != want {
			t.Errorf("held %v: settings %s, want %s", held, b, want)
		}
		if filepath.Dir(p.mcp.settings) == "" || strings.Contains(strings.Join(p.args, " "), fakeKey) {
			t.Errorf("held %v: the key reached the session's args", held)
		}
	}
}

func TestPlanContainerMCPNeedsImage(t *testing.T) {
	h := containerHost{term: "xterm", pid: 7, now: time.Unix(1795000000, 0), mcp: mcpTestPlan()}
	if _, err := planContainer(&claudeOpts, repo.SlugFor("/r/s"), "img", h); err == nil {
		t.Error("a gateway was planned without its image")
	}
}

func TestSidecarOfMCPNetwork(t *testing.T) {
	id := SessionID{s: "emu-claude-s-7"}
	n := sessionNetwork{Name: id.MCPNetwork()}
	if !n.sidecar(id.MCP()) || n.sidecar(id.String()) {
		t.Error("the MCP network's sidecar is not its gateway")
	}
}

// omp loads the gateway's servers from a plugin directory (mcprun.OmpArgs): the session gets --plugin-dir and the
// directory's .mcp.json mounted read-only, but neither the other CLIs' flags nor gemini's settings file and variable.
func TestPlanContainerMCPOmp(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolOmp
	p := mcpContainerPlan(t, o, nil)
	if want := []string{"--", "omp", "--plugin-dir", ompMCPDir}; !containsRun(p.args, want) {
		t.Errorf("session command lacks %q: %q", want, p.args)
	}
	if !containsRun(p.args, []string{"-v", p.mcp.settings + ":" + ompMCPDir + "/.mcp.json:ro"}) {
		t.Errorf("no read-only .mcp.json mount in %q", p.args)
	}
	joined := strings.Join(p.args, " ")
	for _, bad := range []string{"--mcp-config", "mcp_servers", geminiSettingsPath, "GEMINI_CLI_SYSTEM_SETTINGS_PATH"} {
		if strings.Contains(joined, bad) {
			t.Errorf("an omp session's args hold %q: %q", bad, p.args)
		}
	}
	if err := writeMCPFile(p.mcp); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p.mcp.settings)
	if err != nil {
		t.Fatal(err)
	}
	if want := string(mcprun.OmpMCP(p.mcp.url, []string{"tracker"})); string(b) != want {
		t.Errorf(".mcp.json %s, want %s", b, want)
	}
}

// The session's user need not be the owner: the settings file is readable by any uid under a strict umask.
func TestWriteMCPFileUnderAStrictUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	o := claudeOpts
	o.Tool = tool.ToolGemini
	p := mcpContainerPlan(t, o, nil)
	if err := writeMCPFile(p.mcp); err != nil {
		t.Fatal(err)
	}
	wantPerm(t, p.mcp.settings, 0o644)
}
