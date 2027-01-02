package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

const mcpToolsUsage = `usage: emu mcp tools NAME [--approve [TOOL...]]

List the tools the MCP server NAME offers, with their policy class and whether their current definition is approved;
tools no policy list names are printed as suggested TOML. A session sees a tool only while its definition is approved.

  NAME                 the [mcp_server.NAME] table of policy.toml
  --approve [TOOL...]  approve the current definition of the named tools, or of every tool policy lists when none
                       is named. Needs a person at a terminal.

Docs: {docs}/reference/mcp-servers.md#remote-servers-through-the-mcp-gateway
`

type mcpToolsCommand struct {
	name    string
	approve bool
	tools   []string
}

func parseMCPTools(args []string) (Command, error) {
	rest, approve := sys.TakeFlag(args, "--approve")
	pos, err := operands(rest, len(rest))
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "emu mcp tools needs a server NAME"}
	}
	if !approve && len(pos) > 1 {
		return nil, sys.UsageError{Msg: "unexpected argument: " + pos[1]}
	}
	return mcpToolsCommand{name: pos[0], approve: approve, tools: pos[1:]}, nil
}

// proxyVMEgress opens the way to the proxy VM's mcp listener (vm.Driver.MCPEgress); a test replaces it.
var proxyVMEgress = func(ctx context.Context, c *config.Config) (string, func(), error) {
	return vm.New(c).MCPEgress(ctx)
}

// mcpTransport carries the host's MCP client through the proxy's mcp listener, its only way to a server: on macOS the
// proxy VM's, over a forward that lasts until stop (D-795), else the one the Docker stack publishes on the loopback.
func mcpTransport(ctx context.Context, c *config.Config) (t *http.Transport, stop func(), err error) {
	if macOSHost {
		sock, stop, err := proxyVMEgress(ctx, c)
		if err != nil {
			return nil, nil, err
		}
		// The proxy URL's address is never dialled: every connection goes to the socket.
		t = mcpgw.Transport(&url.URL{Scheme: "http", Host: proxy.ProxyHost + ":" + strconv.Itoa(proxy.SquidPortMCP)})
		t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}
		return t, stop, nil
	}
	h, err := proxy.HostPortsFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	egress := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(h.Of(proxy.ListenerMCP))}
	return mcpgw.Transport(egress), func() {}, nil
}

// withMCPClient connects to s with a fresh token and runs f; on a 401 it refreshes the token once and runs f again.
func withMCPClient(ctx context.Context, c *config.Config, s policy.MCPServer, f func(*mcpgw.Client) error) error {
	st, err := mcprun.OpenStore(c)
	if err != nil {
		return err
	}
	transport, stop, err := mcpTransport(ctx, c)
	if err != nil {
		return err
	}
	defer stop()
	defer transport.CloseIdleConnections()
	hc := &http.Client{Transport: transport, Timeout: 120 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rf := mcprun.NewRefresher(c, st)
	stale := ""
	for attempt := 0; ; attempt++ {
		r, err := rf.Fresh(ctx, s.Auth(), stale)
		if errors.Is(err, mcpauth.ErrNeedsLogin) {
			return sys.Refuse(err.Error(), "emu mcp login "+s.Gateway.Name)
		}
		if err != nil {
			return err
		}
		cl := &mcpgw.Client{URL: s.Gateway.URL, Token: r.AccessToken, HTTP: hc}
		err = cl.Connect(ctx)
		if err == nil {
			err = f(cl)
		}
		if !errors.Is(err, mcpgw.ErrUnauthorized) || attempt > 0 {
			return err
		}
		stale = r.AccessToken
	}
}

func (o mcpToolsCommand) Exec(c *config.Config) error {
	p, s, err := mcpServer(c, o.name)
	if err != nil {
		return err
	}
	if o.approve {
		if err := sys.StdConsole().OverrideAttended("--approve", "no policy allows it unattended", "emu mcp tools "+o.name); err != nil {
			return err
		}
	}
	var tools []*mcpgw.Object
	if err := withMCPClient(context.Background(), c, s, func(cl *mcpgw.Client) (err error) {
		tools, err = cl.ListTools(context.Background())
		return err
	}); err != nil {
		return sys.Errorf("emu mcp tools %s: %v", o.name, err)
	}
	approved, err := mcpstate.Approvals(c.StateDir, o.name)
	if err != nil {
		return err
	}
	if o.approve {
		names, err := approveTools(tools, s.Gateway, approved, o.tools)
		if err != nil {
			return err
		}
		if err := mcpstate.SaveApprovals(c.StateDir, o.name, approved); err != nil {
			return err
		}
		sys.Info("%s: approved %s", o.name, strings.Join(names, ", "))
		for _, w := range pinWarnings(p, o.name, approved) {
			sys.Warn("%s", w)
		}
	}
	writeToolList(os.Stdout, tools, s.Gateway, approved)
	return nil
}

// approveTools records the current cleaned definition of each named tool (every policy-listed one when none is
// named) in approved, and returns the names. A name the server does not offer, or that policy lists in no class, is
// an error.
func approveTools(tools []*mcpgw.Object, s mcpgw.Server, approved map[string]mcpgw.Approval, names []string) ([]string, error) {
	byName := map[string]*mcpgw.Object{}
	var listed []string
	for _, t := range tools {
		n := toolName(t)
		byName[n] = t
		if s.Class(n) != mcpgw.ClassHidden {
			listed = append(listed, n)
		}
	}
	if len(names) == 0 {
		names = listed
	}
	for _, n := range names {
		t, ok := byName[n]
		switch {
		case !ok:
			return nil, sys.Errorf("%s offers no tool %q", s.Name, sys.SanitizeLine(n))
		case s.Class(n) == mcpgw.ClassHidden:
			return nil, sys.Errorf("%s: list %s in read, auto or write of [mcp_server.%s] before approving it", s.Name, n, s.Name)
		}
		clean, err := mcpgw.CleanTool(t)
		if err != nil {
			return nil, sys.Errorf("%s: tool %s cannot be shown to a session: %v", s.Name, n, err)
		}
		approved[n] = mcpgw.Approval{Hash: mcpgw.DefinitionHash(clean), Props: mcpgw.SchemaProps(clean)}
	}
	if len(names) == 0 {
		return nil, sys.Errorf("%s: policy lists none of the server's tools", s.Name)
	}
	return names, nil
}

// pinWarnings are the pins of server, in any repo's table of p, that none of its approved tools declares.
func pinWarnings(p *policy.Policy, server string, approved map[string]mcpgw.Approval) []string {
	s := p.MCPServers[server].Gateway
	s.Approved = approved
	pins := p.MCPPins(server)
	var out []string
	for _, path := range slices.Sorted(maps.Keys(pins)) {
		s.Pins = pins[path]
		for _, w := range s.PinWarnings() {
			out = append(out, fmt.Sprintf("[repo.%q]: %s", path, w))
		}
	}
	return out
}

func toolName(t *mcpgw.Object) string {
	v, _ := t.Get("name")
	n, _ := v.(string)
	return n
}

// writeToolList prints each tool with its class, approval, claimed annotations and description, then suggested
// TOML for the tools policy does not list.
func writeToolList(w io.Writer, tools []*mcpgw.Object, s mcpgw.Server, approved map[string]mcpgw.Approval) {
	var readOnly, other []string
	for _, t := range tools {
		n := sys.SanitizeLine(toolName(t))
		class := s.Class(toolName(t))
		state := "invalid: hidden from sessions"
		var claims []string
		desc := ""
		if clean, err := mcpgw.CleanTool(t); err == nil {
			switch a, ok := approved[toolName(t)]; {
			case !ok:
				state = "not approved"
			case a.Hash != mcpgw.DefinitionHash(clean):
				state = "changed since approval"
			default:
				state = "approved"
			}
			claims = annotationClaims(clean)
			d, _ := clean.Get("description")
			desc, _ = d.(string)
		}
		if class == mcpgw.ClassHidden {
			state = "-"
			if slices.Contains(claims, "readOnlyHint") {
				readOnly = append(readOnly, strconv.Quote(n))
			} else {
				other = append(other, strconv.Quote(n))
			}
		}
		_, _ = fmt.Fprintf(w, "%-32s %-7s %s\n", n, class, state)
		if len(claims) > 0 {
			_, _ = fmt.Fprintf(w, "    server claims (hints only): %s\n", strings.Join(claims, ", "))
		}
		if desc != "" {
			first, _, _ := strings.Cut(desc, "\n")
			_, _ = fmt.Fprintf(w, "    %s\n", sys.SanitizeLine(first))
		}
	}
	if len(readOnly)+len(other) > 0 {
		_, _ = fmt.Fprintf(w, "\n# not in policy; suggested lines for [mcp_server.%s], from the server's claims:\n", s.Name)
		_, _ = fmt.Fprintf(w, "# read = [%s]\n# write = [%s]\n", strings.Join(readOnly, ", "), strings.Join(other, ", "))
	}
}

// annotationClaims are the boolean annotations a tool claims true.
func annotationClaims(clean *mcpgw.Object) []string {
	v, _ := clean.Get("annotations")
	a, _ := v.(*mcpgw.Object)
	if a == nil {
		return nil
	}
	var out []string
	for i, k := range a.Keys {
		if b, ok := a.Vals[i].(bool); ok && b {
			out = append(out, sys.SanitizeLine(k))
		}
	}
	return out
}
