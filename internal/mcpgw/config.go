// Package mcpgw is the host-side MCP gateway's decision logic and HTTP handler (docs/design/mcp-gateway.md): it
// serves the MCP servers a repo's policy enables to a session, adds the owner's access token, forwards read calls,
// forwards auto calls within a budget, queues write calls for the owner, and filters what the server returns. It
// holds access tokens only, in memory, and writes no file: what the host must record leaves as events on a writer.
package mcpgw

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
)

// Class is what the gateway does with a call of a tool: policy's read, auto and write lists, and hidden for the rest.
type Class string

// The classes (design section 7).
const (
	ClassRead   Class = "read"
	ClassAuto   Class = "auto"
	ClassWrite  Class = "write"
	ClassHidden Class = "hidden"
)

// DefaultAutoBudget is the auto calls per server per session when policy sets no auto_budget.
const DefaultAutoBudget = 20

// Approval is the owner's approval of one tool's definition: the hash of its cleaned definition (DefinitionHash) and
// the top-level properties its inputSchema declares, which the argument pins check.
type Approval struct {
	Hash  string   `json:"hash"`
	Props []string `json:"props,omitempty"`
}

// Server is one MCP server as the gateway serves it: everything policy and the owner's approvals say about it.
type Server struct {
	Name       string              `json:"name"`
	URL        string              `json:"url"`
	Read       []string            `json:"read,omitempty"`
	Auto       []string            `json:"auto,omitempty"`
	Write      []string            `json:"write,omitempty"`
	AutoBudget int                 `json:"auto_budget,omitempty"`
	Pins       map[string][]string `json:"pins,omitempty"`
	Approved   map[string]Approval `json:"approved,omitempty"`
}

// Config is the gateway's configuration, the first line of its stdin.
type Config struct {
	Session string   `json:"session"`
	Route   string   `json:"route"`
	Servers []Server `json:"servers"`
}

var nameRE = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// CheckName refuses a server name outside lowercase letters, digits and -, 1 to 32 characters: it appears in URL
// paths, file names and tool configuration.
func CheckName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("MCP server name %q: use 1 to 32 lowercase letters, digits and -", name)
	}
	return nil
}

// CheckURL refuses a server URL that is not https:// with a host name on port 443 and no user info, query or
// fragment, so Squid's CONNECT rules (port 443, dstdomain) apply to it unchanged.
func CheckURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.ForceQuery || u.Opaque != "" {
		return fmt.Errorf("MCP server URL %q: use https://HOST/PATH, without user info, query or fragment", s)
	}
	if p := u.Port(); p != "" && p != "443" {
		return fmt.Errorf("MCP server URL %q: only port 443 is reachable through the proxy", s)
	}
	if isIPLiteral(u.Hostname()) {
		return fmt.Errorf("MCP server URL %q: use a host name, not an IP address", s)
	}
	return nil
}

func isIPLiteral(h string) bool {
	return net.ParseIP(h) != nil
}

// Check refuses a configuration emu run should never send: a bad name or URL, a server twice, a tool in two lists.
func (c Config) Check() error {
	if len(c.Servers) == 0 {
		return errors.New("the configuration names no MCP server")
	}
	seen := map[string]bool{}
	for _, s := range c.Servers {
		if err := CheckName(s.Name); err != nil {
			return err
		}
		if seen[s.Name] {
			return fmt.Errorf("MCP server %s is configured twice", s.Name)
		}
		seen[s.Name] = true
		if err := CheckURL(s.URL); err != nil {
			return err
		}
		if t, ok := overlap(s.Read, s.Auto, s.Write); ok {
			return fmt.Errorf("MCP server %s: tool %q is in more than one of read, auto and write", s.Name, t)
		}
		if s.AutoBudget < 0 {
			return fmt.Errorf("MCP server %s: auto_budget must not be negative", s.Name)
		}
	}
	return nil
}

// overlap is a name in more than one of lists.
func overlap(lists ...[]string) (string, bool) {
	seen := map[string]bool{}
	for _, l := range lists {
		for _, t := range slices.Compact(slices.Sorted(slices.Values(l))) {
			if seen[t] {
				return t, true
			}
			seen[t] = true
		}
	}
	return "", false
}

// Class is the class policy gives tool on s.
func (s *Server) Class(tool string) Class {
	switch {
	case slices.Contains(s.Read, tool):
		return ClassRead
	case slices.Contains(s.Auto, tool):
		return ClassAuto
	case slices.Contains(s.Write, tool):
		return ClassWrite
	}
	return ClassHidden
}

// PinWarnings names each pinned argument that no approved tool of s declares, as a misspelled one: pinRefusal lets a
// call without it pass. There are none while no tool a session can call is approved.
func (s *Server) PinWarnings() []string {
	declared := map[string]bool{}
	callable := false
	for t, a := range s.Approved {
		if s.Class(t) == ClassHidden {
			continue
		}
		callable = true
		for _, k := range a.Props {
			declared[k] = true
		}
	}
	if !callable {
		return nil
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(s.Pins)) {
		if !declared[k] {
			out = append(out, fmt.Sprintf("%s: no approved tool declares the pinned argument %q, so the pin restricts none of them; check its spelling in mcp_pins.%s of policy.toml",
				s.Name, k, s.Name))
		}
	}
	return out
}

// budget is s's auto budget.
func (s *Server) budget() int {
	if s.AutoBudget > 0 {
		return s.AutoBudget
	}
	return DefaultAutoBudget
}
