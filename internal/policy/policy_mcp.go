package policy

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/proxy"
)

// MCP policy limits (docs/design/mcp-gateway.md, section 3.1).
const (
	maxAutoBudget = 1000
	maxMCPScopes  = 32
	maxPinValues  = 32
)

// mcpServerDoc is one [mcp_server.NAME] table as written. The key is global only, never inside a [repo] table: which
// accounts the owner's tokens reach is never a repo's choice.
type mcpServerDoc struct {
	URL              *string  `toml:"url"`
	Read             []string `toml:"read"`
	Auto             []string `toml:"auto"`
	Write            []string `toml:"write"`
	AutoBudget       *int     `toml:"auto_budget"`
	Issuer           *string  `toml:"issuer"`
	Scopes           []string `toml:"scopes"`
	UnattendedWrites *bool    `toml:"unattended_writes"`
	ClientID         *string  `toml:"client_id"`
}

// MCPServer is one checked [mcp_server.NAME] table: what the gateway serves (Gateway, without pins or approvals) and
// what the host's OAuth login and filing need.
type MCPServer struct {
	Gateway          mcpgw.Server
	Issuer           string   // "" when unset: login accepts the issuer the resource metadata names
	Scopes           []string // nil when unset: login asks for the server's challenge scope, else none
	UnattendedWrites bool     // emu mcp file may file this server's calls without a terminal
	ClientID         string   // a pre-registered OAuth client ID; "" when unset
}

// Auth is what mcpauth's login and refresh need of s.
func (s MCPServer) Auth() mcpauth.Server {
	return mcpauth.Server{Name: s.Gateway.Name, URL: s.Gateway.URL, Issuer: s.Issuer, Scopes: s.Scopes, ClientID: s.ClientID}
}

// MCPRepo is what a repo's policy enables: its servers, with the repo's pins set in Gateway.Pins, sorted by name, and
// whether --net dev sessions get them too.
type MCPRepo struct {
	Servers []MCPServer
	Dev     bool
}

// parseMCPServers checks every [mcp_server.NAME] table into p.MCPServers.
func (p *Policy) parseMCPServers(name string, docs map[string]mcpServerDoc) []error {
	var errs []error
	p.MCPServers = map[string]MCPServer{}
	for _, n := range slices.Sorted(maps.Keys(docs)) {
		s, err := resolveMCPServer(n, docs[n])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: [mcp_server.%s]: %w", name, n, err))
			continue
		}
		p.MCPServers[n] = s
	}
	return errs
}

func resolveMCPServer(name string, d mcpServerDoc) (MCPServer, error) {
	var errs []error
	if err := mcpgw.CheckName(name); err != nil {
		errs = append(errs, err)
	}
	s := MCPServer{Gateway: mcpgw.Server{Name: name, Read: d.Read, Auto: d.Auto, Write: d.Write}, Scopes: d.Scopes}
	if d.URL == nil {
		errs = append(errs, errors.New("url: required"))
	} else if err := mcpgw.CheckURL(*d.URL); err != nil {
		errs = append(errs, fmt.Errorf("url: %w", err))
	} else {
		s.Gateway.URL = *d.URL
	}
	errs = append(errs, checkToolLists(d.Read, d.Auto, d.Write)...)
	if d.AutoBudget != nil {
		if *d.AutoBudget < 1 || *d.AutoBudget > maxAutoBudget {
			errs = append(errs, fmt.Errorf("auto_budget: must be 1 to %d, got %d", maxAutoBudget, *d.AutoBudget))
		}
		s.Gateway.AutoBudget = *d.AutoBudget
	}
	if d.Issuer != nil {
		if err := checkIssuer(*d.Issuer); err != nil {
			errs = append(errs, err)
		}
		s.Issuer = *d.Issuer
	}
	errs = append(errs, checkScopes(d.Scopes)...)
	s.UnattendedWrites = d.UnattendedWrites != nil && *d.UnattendedWrites
	if d.ClientID != nil {
		if *d.ClientID == "" || len(*d.ClientID) > 256 || !scopeToken(*d.ClientID) {
			errs = append(errs, fmt.Errorf("client_id: %q is not a client ID", *d.ClientID))
		}
		s.ClientID = *d.ClientID
	}
	return s, errors.Join(errs...)
}

// checkToolLists refuses a tool name that cannot be a server's exact name, and one in two lists.
func checkToolLists(read, auto, write []string) []error {
	var errs []error
	for _, l := range [][]string{read, auto, write} {
		for _, t := range l {
			if t == "" || len(t) > 128 || strings.ContainsFunc(t, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
				errs = append(errs, fmt.Errorf("tool name %q: use the server's exact tool name", t))
			}
		}
	}
	if t, ok := mcpgwOverlap(read, auto, write); ok {
		errs = append(errs, fmt.Errorf("tool %q is in more than one of read, auto and write", t))
	}
	return errs
}

// checkScopes refuses more than maxMCPScopes scopes and anything that is not a scope token.
func checkScopes(scopes []string) []error {
	var errs []error
	if len(scopes) > maxMCPScopes {
		errs = append(errs, fmt.Errorf("scopes: at most %d", maxMCPScopes))
	}
	for _, sc := range scopes {
		if !scopeToken(sc) {
			errs = append(errs, fmt.Errorf("scopes: %q is not a scope token (printable ASCII without space, \" or \\)", sc))
		}
	}
	return errs
}

// mcpgwOverlap is a tool name in more than one of the lists, as the gateway's configuration check refuses.
func mcpgwOverlap(lists ...[]string) (string, bool) {
	seen := map[string]int{}
	for i, l := range lists {
		for _, t := range l {
			if j, ok := seen[t]; ok && j != i {
				return t, true
			}
			seen[t] = i
		}
	}
	return "", false
}

// checkIssuer refuses an issuer that is not https:// with a host name.
func checkIssuer(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("issuer: %q must be https://HOST[/PATH]", s)
	}
	if net.ParseIP(u.Hostname()) != nil {
		return fmt.Errorf("issuer: %q: use a host name, not an IP address", s)
	}
	return nil
}

// scopeToken reports whether s is an RFC 6749 scope token: printable ASCII without space, " or \.
func scopeToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

// resolveMCPRepo checks the repo-only mcp_pins shape; the names are checked against [mcp_server] tables by
// checkMCPNames once every table is read.
func resolveMCPRepo(s policySettings, r *settings, check func(key string, err error)) {
	r.mcp = s.MCP
	r.mcpDev = s.MCPDev != nil && *s.MCPDev
	r.mcpPins = s.MCPPins
	for srv, pins := range s.MCPPins {
		for arg, vals := range pins {
			if arg == "" {
				check("mcp_pins."+srv, errors.New("an argument name must not be empty"))
			}
			if len(vals) < 1 || len(vals) > maxPinValues {
				check("mcp_pins."+srv+"."+arg, fmt.Errorf("list 1 to %d allowed values", maxPinValues))
			}
		}
	}
}

// checkMCPNames refuses the mcp of the [repo] table at path naming no [mcp_server] table, a name twice, and pins for a
// server that mcp does not name.
func (p *Policy) checkMCPNames(name, path string) []error {
	var errs []error
	r := p.repos[path]
	seen := map[string]bool{}
	for _, n := range r.mcp {
		if _, ok := p.MCPServers[n]; !ok {
			errs = append(errs, fmt.Errorf("%s: [repo.%q]: mcp: %q names no [mcp_server.%s] table", name, path, n, n))
		}
		if seen[n] {
			errs = append(errs, fmt.Errorf("%s: [repo.%q]: mcp: %q is listed twice", name, path, n))
		}
		seen[n] = true
	}
	for _, n := range slices.Sorted(maps.Keys(r.mcpPins)) {
		if !seen[n] {
			errs = append(errs, fmt.Errorf("%s: [repo.%q]: mcp_pins.%s: the repo's mcp does not name %q", name, path, n, n))
		}
	}
	return errs
}

// MCP is what root's policy enables: its servers with the repo's pins, and mcp_dev. root is the repo's resolved root.
func (p *Policy) MCP(root string) MCPRepo {
	t := p.table(root)
	out := MCPRepo{Dev: t.mcpDev}
	for _, n := range slices.Sorted(slices.Values(t.mcp)) {
		s := p.MCPServers[n]
		if pins := t.mcpPins[n]; len(pins) > 0 {
			s.Gateway.Pins = maps.Clone(pins)
		}
		out.Servers = append(out.Servers, s)
	}
	return out
}

// unasked are r's servers with read or auto tools, whose calls the gateway sends without asking the owner.
func (r MCPRepo) unasked() []string {
	var out []string
	for _, s := range r.Servers {
		if len(s.Gateway.Read)+len(s.Gateway.Auto) > 0 {
			out = append(out, s.Gateway.Name)
		}
	}
	return out
}

// MCPPins are the argument pins for server by the path of the [repo] table that sets them.
func (p *Policy) MCPPins(server string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	for path, r := range p.repos {
		if pins := r.mcpPins[server]; len(pins) > 0 {
			out[path] = pins
		}
	}
	return out
}

// mcpEffective lists root's servers as `emu policy show` prints them, one line each with the tool counts, and mcp_dev.
func (p *Policy) mcpEffective(root string) []Effective {
	r := p.MCP(root)
	var out []Effective
	for _, s := range r.Servers {
		g := s.Gateway
		v := fmt.Sprintf("%s %s (%d read, %d auto, %d write", g.Name, g.URL, len(g.Read), len(g.Auto), len(g.Write))
		if len(g.Pins) > 0 {
			v += fmt.Sprintf("; pins %s", strings.Join(slices.Sorted(maps.Keys(g.Pins)), ","))
		}
		out = append(out, Effective{"mcp", v + ")", FromRepo})
	}
	if r.Dev {
		out = append(out, Effective{"mcp_dev", "true", FromRepo})
	}
	return out
}

// MCPHostServers maps the host of every [mcp_server] url to the servers whose url names it, sorted: the mcp
// listener's allowlist (allow-mcp.txt), which only the MCP gateways and the host reach. A url whose host is not a
// valid allowlist host is left out, and no gateway or host client can reach that server.
func (p *Policy) MCPHostServers() map[proxy.Host][]string {
	out := map[proxy.Host][]string{}
	for _, n := range slices.Sorted(maps.Keys(p.MCPServers)) {
		u, err := url.Parse(p.MCPServers[n].Gateway.URL)
		if err != nil {
			continue
		}
		h, err := proxy.ParseHost(u.Hostname())
		if err != nil {
			continue
		}
		out[h] = append(out[h], n)
	}
	return out
}
