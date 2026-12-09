package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

const mcpPolicy = `
[mcp_server.tracker]
url = "https://mcp.example.com/mcp"
read = ["search_issues", "get_issue"]
auto = ["add_label"]
write = ["create_comment"]
auto_budget = 5
issuer = "https://auth.example.com"
scopes = ["issues:read", "issues:write"]
unattended_writes = true
client_id = "emu-local"

[mcp_server.other]
url = "https://other.example.com/mcp"
read = ["x"]

[repo."/a"]
mcp = ["tracker"]
mcp_dev = true

[repo."/a".mcp_pins.tracker]
repository = ["jpease/emu"]
`

func TestMCPKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", mcpPolicy)
	if err != nil {
		t.Fatal(err)
	}
	r := p.MCP("/a")
	if !r.Dev || len(r.Servers) != 1 {
		t.Fatalf("MCP(/a) = %+v", r)
	}
	s := r.Servers[0]
	g := s.Gateway
	if g.Name != "tracker" || g.URL != "https://mcp.example.com/mcp" || g.AutoBudget != 5 || len(g.Read) != 2 ||
		strings.Join(g.Pins["repository"], ",") != "jpease/emu" {
		t.Errorf("gateway server = %+v", g)
	}
	if s.Issuer != "https://auth.example.com" || len(s.Scopes) != 2 || !s.UnattendedWrites || s.ClientID != "emu-local" {
		t.Errorf("server = %+v", s)
	}
	if b := p.MCP("/b"); len(b.Servers) != 0 || b.Dev {
		t.Errorf("another repo got %+v", b)
	}
	if len(p.MCPServers["other"].Gateway.Pins) != 0 {
		t.Error("pins leaked into the global table")
	}
	var o driver.RunOptions
	var shown []string
	for _, e := range p.Apply(&o, "/a", driver.Defaults{}) {
		if strings.HasPrefix(e.Key, "mcp") {
			shown = append(shown, e.Key+"="+e.Value)
		}
	}
	want := "mcp=tracker https://mcp.example.com/mcp (2 read, 1 auto, 1 write; pins repository)|mcp_dev=true"
	if strings.Join(shown, "|") != want {
		t.Errorf("policy show: %q", shown)
	}
}

func TestMCPKeyRefusals(t *testing.T) {
	srv := "[mcp_server.t]\nurl = \"https://m.example.com/mcp\"\n"
	for name, c := range map[string]struct{ text, want string }{
		"server in repo":   {"[repo.\"/a\".mcp_server.t]\nurl = \"https://m.example.com/mcp\"\n", "unknown key"},
		"mcp before table": {"mcp = [\"t\"]\n" + srv, "only allowed inside"},
		"mcp_dev global":   {"mcp_dev = true\n", "mcp_dev: only allowed inside"},
		"bad name":         {"[mcp_server.Tracker]\nurl = \"https://m.example.com/mcp\"\n", "lowercase"},
		"long name":        {"[mcp_server." + strings.Repeat("a", 33) + "]\nurl = \"https://m.example.com/mcp\"\n", "lowercase"},
		"no url":           {"[mcp_server.t]\nread = [\"x\"]\n", "url: required"},
		"http":             {"[mcp_server.t]\nurl = \"http://m.example.com/mcp\"\n", "https"},
		"ip":               {"[mcp_server.t]\nurl = \"https://10.0.0.1/mcp\"\n", "host name"},
		"port":             {"[mcp_server.t]\nurl = \"https://m.example.com:8443/mcp\"\n", "port 443"},
		"query":            {"[mcp_server.t]\nurl = \"https://m.example.com/mcp?a=1\"\n", "query"},
		"overlap":          {srv + "read = [\"x\"]\nwrite = [\"x\"]\n", "more than one"},
		"budget":           {srv + "auto_budget = 0\n", "auto_budget"},
		"budget high":      {srv + "auto_budget = 1001\n", "auto_budget"},
		"issuer http":      {srv + "issuer = \"http://a.example.com\"\n", "issuer"},
		"scope space":      {srv + "scopes = [\"a b\"]\n", "scope token"},
		"tool space":       {srv + "read = [\"a b\"]\n", "tool name"},
		"unknown server":   {"[repo.\"/a\"]\nmcp = [\"nope\"]\n", "names no [mcp_server.nope]"},
		"twice":            {srv + "[repo.\"/a\"]\nmcp = [\"t\", \"t\"]\n", "twice"},
		"pins unnamed":     {srv + "[repo.\"/a\"]\nmcp = []\n[repo.\"/a\".mcp_pins.t]\nr = [\"x\"]\n", "does not name"},
		"pins empty":       {srv + "[repo.\"/a\"]\nmcp = [\"t\"]\n[repo.\"/a\".mcp_pins.t]\nr = []\n", "allowed values"},
		"unknown field":    {srv + "header = \"x\"\n", "unknown key"},
	} {
		_, err := ParsePolicy("p.toml", c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}
