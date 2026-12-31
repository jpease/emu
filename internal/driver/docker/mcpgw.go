package docker

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// MCP names the session's MCP gateway container (cmd/emu-mcpgw), which holds the MCP access tokens outside the
// session (docs/design/mcp-gateway.md, 5.1).
func (id SessionID) MCP() string { return id.s + "-mcp" }

// MCPNetwork is the session's MCP gateway network: only the gateway and the proxy join it, and it is the gateway's
// egress to the mcp listener. The session container is never on it.
func (id SessionID) MCPNetwork() string { return id.s + "-mcpnet" }

// mcpProxyAlias is the proxy's name on a session's MCP gateway network only (createMCPNet): the gateway, on both of
// the session's networks, resolves it to the proxy's address there, so its CONNECTs come from the MCP pool.
const mcpProxyAlias = "emu-proxy-mcp"

// mcpProxyURL is the mcp listener as a gateway container reaches it.
var mcpProxyURL = "http://" + mcpProxyAlias + ":" + strconv.Itoa(proxy.ListenerMCP.Port)

// mcpPort is the gateway's port in its container (cmd/emu-mcpgw's Port).
const mcpPort = 8080

// geminiSettingsPath is where a gemini session with MCP servers finds its system settings file (mcprun.GeminiSettings).
const geminiSettingsPath = "/etc/emu-gemini-mcp.json"

// ompMCPDir is the plugin directory an omp session with MCP servers loads them from (mcprun.OmpArgs): its only file
// is the .mcp.json mcprun.OmpMCP writes.
const ompMCPDir = "/etc/emu-mcp"

// mcpPlan is a session's MCP gateway: its container, the URL the session reaches it at, its `docker run` arguments,
// which never contain a token, the session's network, which it joins once it runs, and what emu run feeds it.
type mcpPlan struct {
	name    string
	url     string
	args    []string
	network string
	plan    *mcprun.Plan
	tool    tool.Tool
	// settings is the host file the tool's MCP configuration is mounted from at target (writeMCPFile): gemini's
	// settings or omp's .mcp.json; "" for every other tool.
	settings string
	target   string
	held     bool // the forwarder holds gemini's key: the settings select API-key auth too
}

// planMCP decides the gateway of session id; the tokens travel only on its stdin. A gemini session's settings file
// and an omp session's .mcp.json go into dir.
func planMCP(id SessionID, d Deadline, image string, p *mcprun.Plan, t tool.Tool, dir string, held bool) *mcpPlan {
	p.Config.Session, p.Config.Route = id.String(), "docker"
	name := id.MCP()
	m := &mcpPlan{name: name, url: "http://" + name + ":" + strconv.Itoa(mcpPort), args: mcpArgs(id, d, image),
		network: id.Network(), plan: p, tool: t, held: held}
	switch t {
	case tool.ToolGemini:
		m.settings, m.target = filepath.Join(dir, "gemini-settings.json"), geminiSettingsPath
	case tool.ToolOmp:
		m.settings, m.target = filepath.Join(dir, "omp-mcp.json"), ompMCPDir+"/.mcp.json"
	}
	return m
}

// mcpArgs is the gateway's `docker run`, the key forwarder's (keyArgs) with smaller caps: attached to emu run with
// stdin open, removed when it exits, which it does at its stdin's end of input. It starts on the session's MCP
// network and leaves through the mcp listener; startMCP then joins it to the session's network.
func mcpArgs(id SessionID, d Deadline, image string) []string {
	a := []string{"run", "-i", "--rm", "--sig-proxy=false", "--name", id.MCP(), "--network", id.MCPNetwork(),
		"--memory", "128m", "--memory-swap", "128m", "--cpus", "1", "--pids-limit", "64", "--ulimit", "core=0"}
	a = append(a, strings.Fields(SidecarLogOpts)...)
	a = append(a, HardenArgs()...)
	a = append(a, "--label", "emu=1")
	a = append(a, d.labelArgs()...)
	a = append(a, "--label", id.label())
	a = append(a, instanceLabelArgs()...)
	a = append(a, "-e", "HTTPS_PROXY="+mcpProxyURL, image, "--port", strconv.Itoa(mcpPort))
	return a
}

// mcpToolArgs are the arguments the session's tool gets for the gateway's servers.
func mcpToolArgs(t tool.Tool, m *mcpPlan) []string {
	if m == nil {
		return nil
	}
	if t == tool.ToolOmp {
		return mcprun.OmpArgs(ompMCPDir)
	}
	return mcprun.ToolArgs(t, m.url, m.plan.Names())
}

// mcpSessionEnv is the environment a session with a gateway gets: for gemini, the variable naming its settings file.
func mcpSessionEnv(m *mcpPlan) []string {
	if m == nil || m.tool != tool.ToolGemini {
		return nil
	}
	return []string{mcprun.GeminiSettingsEnv + "=" + geminiSettingsPath}
}

// mcpSessionArgs are the `docker run` options a session with a gateway gets: gemini's settings file or omp's
// .mcp.json, mounted read-only.
func mcpSessionArgs(m *mcpPlan) []string {
	if m == nil || m.settings == "" {
		return nil
	}
	return []string{"-v", m.settings + ":" + m.target + ":ro"}
}

// writeMCPFile writes the tool's MCP configuration file of m, when it has one. It holds no secret, and the session's
// user reads it through the bind mount.
func writeMCPFile(m *mcpPlan) error {
	if m == nil || m.settings == "" {
		return nil
	}
	b := mcprun.OmpMCP(m.url, m.plan.Names())
	if m.tool == tool.ToolGemini {
		b = mcprun.GeminiSettings(m.url, m.plan.Names(), m.held)
	}
	if err := os.WriteFile(m.settings, b, 0o644); err != nil {
		return err
	}
	return shareTree(filepath.Dir(m.settings))
}

// mcpGateway is a running gateway: its sidecar and emu run's side of its stdin and stdout.
type mcpGateway struct {
	side *keySidecar
	live *mcprun.Live
}

// startMCP starts the gateway on its network (createMCPNet), feeds it its configuration and tokens, and joins it to
// the session's network. ctx is the trace parent of its steps.
func startMCP(ctx context.Context, m *mcpPlan) (*mcpGateway, error) {
	g := &mcpGateway{}
	pr, pw := io.Pipe()
	warn := func(msg string) { sys.Interject(sys.WarnLine, "%s: %s", m.name, msg) }
	feed := func(in io.Writer) error {
		live, err := m.plan.Serve(in, pr, warn)
		if err != nil {
			go func() { _, _ = io.Copy(io.Discard, pr) }()
			return err
		}
		g.live = live
		return nil
	}
	side, err := startSidecar(ctx, m.name, m.args, m.network, feed, pw)
	if err != nil {
		if g.live != nil {
			g.live.Stop()
		}
		return nil, err
	}
	g.side = side
	return g, nil
}

// stop ends the gateway, then reports on stderr a gateway that ended before the session did and every token refresh
// that failed.
func (g *mcpGateway) stop(ctx context.Context) {
	select {
	case <-g.side.exited:
		sys.Warn("the MCP gateway %s ended before the session: %s", g.side.name, g.side.failure())
	default:
	}
	g.side.stop(ctx)
	for _, msg := range g.live.Stop() {
		sys.Warn("MCP: %s", sys.SanitizeLine(msg))
	}
}

// runMCP writes the tool's MCP configuration file, creates the session's MCP network and starts the gateway of p on
// it. The returned function stops the gateway and removes the network, its trace parent the context it is given. ctx is the trace parent of the start.
func runMCP(ctx context.Context, p containerPlan, s repo.Slug, start int) (func(context.Context), error) {
	if err := writeMCPFile(p.mcp); err != nil {
		return nil, err
	}
	if err := createMCPNet(ctx, p.id, s, p.deadline, start); err != nil {
		return nil, err
	}
	g, err := startMCP(ctx, p.mcp)
	if err != nil {
		_ = removeSessionNet(ctx, p.id.MCPNetwork())
		return nil, err
	}
	return func(ctx context.Context) {
		g.stop(ctx)
		_ = removeSessionNet(ctx, p.id.MCPNetwork())
	}, nil
}
