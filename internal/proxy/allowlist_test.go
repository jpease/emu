package proxy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/tool"
)

func TestParseHost(t *testing.T) {
	good := map[string]Host{"example.com": "example.com", "Pkg.Example.COM": "pkg.example.com", "a-b.c1.io": "a-b.c1.io", "xn--bcher-kva.example": "xn--bcher-kva.example"}
	for in, want := range good {
		if got, err := parseHost(in); err != nil || got != want {
			t.Errorf("parseHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := map[string]string{
		"*.example.com":       "wildcard",
		"exa*mple.com":        "wildcard",
		".example.com":        "leading dot",
		"https://example.com": "scheme",
		"example.com:443":     "ports",
		"example.com/path":    "path",
		"user@example.com":    "path",
		"a b.com":             "whitespace",
		"1.2.3.4":             "numeric",
		"134744072":           "fully qualified",
		"0x08.0x08.0x08.0x08": "numeric",
		"[::1]":               "ports",
		"::1":                 "ports",
		"localhost":           "fully qualified",
		"example..com":        "invalid DNS label",
		"-a.example.com":      "invalid DNS label",
		"exa_mple.com":        "invalid DNS label",
		"example.com.":        "invalid DNS label",
	}
	for in, want := range bad {
		if _, err := parseHost(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parseHost(%q) error = %v, want one containing %q", in, err, want)
		}
	}
}

func TestParseHosts(t *testing.T) {
	text := "# mine\n\nb.example.com\n  a.example.com  # inline\nb.example.com\n"
	got, err := ParseHosts("f.txt", text)
	if err != nil || len(got) != 3 || got[0] != "b.example.com" || got[1] != "a.example.com" {
		t.Errorf("parseHosts = %v, %v", got, err)
	}
	_, err = ParseHosts("/home/u/hosts.txt", "ok.example.com\n*.bad.com\n\nhttp://x.com\n")
	if err == nil {
		t.Fatal("invalid lines must fail")
	}
	for _, want := range []string{"/home/u/hosts.txt:2:", "*.bad.com", "/home/u/hosts.txt:4:", "scheme"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if got, err := ParseHosts("f", ""); err != nil || len(got) != 0 {
		t.Errorf("empty = %v, %v", got, err)
	}
}

func TestMergeAllowlist(t *testing.T) {
	base := "# header\napi.example.com\n.covered.org  # subdomains\n\nGitHub.com\n"
	tests := []struct {
		name   string
		base   string
		extras []Host
		want   string
	}{
		{"none", base, nil, base},
		{"adds after base", base, []Host{"x.io", "y.io"}, base + "\n" + extrasHeader + "x.io\ny.io\n"},
		{"duplicate of base", base, []Host{"api.example.com", "github.com"}, base},
		{"duplicate among extras", base, []Host{"x.io", "x.io"}, base + "\n" + extrasHeader + "x.io\n"},
		{"covered by a dot entry", base, []Host{"sub.covered.org", "a.b.covered.org", "covered.org2.com"}, base + "\n" + extrasHeader + "covered.org2.com\n"},
		{"base without trailing newline", "a.com", []Host{"b.com"}, "a.com\n\n" + extrasHeader + "b.com\n"},
	}
	for _, tc := range tests {
		if got := mergeAllowlist(tc.base, tc.extras); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// A session reaches its own vendor's list and no other's, the profile-wide lists in order, and with a held key never
// its provider's API host, whatever list holds it.
func TestMatchHost(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"allow-llm-claude.txt": "# claude\napi.anthropic.com\nclaude.example\n",
		"allow-llm-codex.txt":  "api.openai.com\n",
		"allow-llm-gemini.txt": "generativelanguage.googleapis.com\n",
		"allow-dev.txt":        "crates.example\n.pkg.example\n",
	} {
		if err := os.WriteFile(filepath.Join(root, "proxy", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	x := Extras{LLM: []Host{"mine.llm.example", "claude.example", "api.anthropic.com"}, Dev: []Host{"mine.dev.example"},
		RepoLLM: []Host{"repo.llm.example", "mine.llm.example", "api.anthropic.com"}, RepoDev: []Host{"repo.dev.example"}}
	claude, held, codex, shell := ClassOf(tool.ToolClaude, false), ClassOf(tool.ToolClaude, true),
		ClassOf(tool.ToolCodex, false), ClassOf(tool.ToolShell, false)
	tests := []struct {
		p         NetProfile
		c         Class
		host      Host
		want      bool
		source    string
		entry     string
		forwarder bool
	}{
		{NetLLM, claude, "claude.example", true, "proxy/allow-llm-claude.txt", "claude.example", false}, // the vendor file wins over the duplicate extra
		{NetDev, claude, "claude.example", true, "proxy/allow-llm-claude.txt", "claude.example", false},
		{NetLLM, codex, "claude.example", true, "allow_llm", "claude.example", false}, // only through the owner's extra
		{NetLLM, codex, "api.openai.com", true, "proxy/allow-llm-codex.txt", "api.openai.com", false},
		{NetLLM, claude, "api.openai.com", false, "", "", false},
		{NetDev, claude, "generativelanguage.googleapis.com", false, "", "", false},
		{NetLLM, shell, "api.openai.com", false, "", "", false},
		{NetLLM, held, "api.anthropic.com", false, "", "", true}, // in its vendor list and in allow_llm, still refused
		{NetDev, held, "api.anthropic.com", false, "", "", true},
		{NetLLM, held, "claude.example", true, "allow_llm", "claude.example", false}, // a held class has no vendor list
		{NetLLM, shell, "mine.llm.example", true, "allow_llm", "mine.llm.example", false},
		{NetLLM, shell, "crates.example", false, "", "", false},
		{NetDev, shell, "crates.example", true, "proxy/allow-dev.txt", "crates.example", false},
		{NetDev, codex, "x.pkg.example", true, "proxy/allow-dev.txt", ".pkg.example", false},
		{NetDev, shell, "mine.dev.example", true, "allow_dev", "mine.dev.example", false},
		{NetLLM, claude, "mine.dev.example", false, "", "", false},
		{NetDev, claude, "other.example", false, "", "", false},
		// A repo's hosts come after the global lists, allow_dev on dev only, and never pass a held refusal.
		{NetLLM, shell, "repo.llm.example", true, SourceRepoLLM, "repo.llm.example", false},
		{NetLLM, shell, "mine.llm.example", true, "allow_llm", "mine.llm.example", false},
		{NetDev, codex, "repo.dev.example", true, SourceRepoDev, "repo.dev.example", false},
		{NetLLM, codex, "repo.dev.example", false, "", "", false},
		{NetLLM, held, "api.anthropic.com", false, "", "", true},
	}
	for _, tt := range tests {
		got, err := MatchHost(root, tt.p, tt.c, x, tt.host)
		if err != nil || got.Allowed != tt.want || got.Source != tt.source || got.Entry != tt.entry || got.Forwarder != tt.forwarder {
			t.Errorf("MatchHost(%s, %s, %s) = %+v, %v; want allowed=%v %s %s forwarder=%v", tt.p, tt.c, tt.host, got, err,
				tt.want, tt.source, tt.entry, tt.forwarder)
		}
	}
}
