package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/policy"
)

const mcpTestPolicy = `
[mcp_server.a]
url = "https://a.example.com/mcp"
[mcp_server.b]
url = "https://b.example.com/mcp"
[mcp_server.c]
url = "https://c.example.com/mcp"
`

func TestMCPStatusPrintsNoToken(t *testing.T) {
	p, err := policy.ParsePolicy("p.toml", mcpTestPolicy)
	if err != nil {
		t.Fatal(err)
	}
	st := mcpauth.PlainStore{Path: filepath.Join(t.TempDir(), "tokens.env")}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	_ = mcpauth.Save(st, "a", mcpauth.Record{URL: "https://a.example.com/mcp", Issuer: "https://as.example.com",
		AccessToken: "SECRET-ACCESS", RefreshToken: "SECRET-REFRESH", Scopes: []string{"read"}, Expiry: now.Add(time.Hour)})
	_ = mcpauth.Save(st, "b", mcpauth.Record{URL: "https://elsewhere.example.com/mcp", AccessToken: "SECRET-ACCESS"})
	var b strings.Builder
	if err := writeMCPStatus(&b, p, st, now); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "SECRET") {
		t.Errorf("status prints a token:\n%s", out)
	}
	for _, want := range []string{"logged in; scopes read", "b  ", "void: the login was for https://elsewhere.example.com/mcp", "not logged in"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}
