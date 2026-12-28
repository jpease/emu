package proxy

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/tool"
)

func TestClassOf(t *testing.T) {
	for _, tc := range []struct {
		t    tool.Tool
		held bool
		want string
	}{
		{tool.ToolClaude, false, "claude"}, {tool.ToolClaude, true, "claude-held"}, {tool.ToolCodex, true, "codex-held"},
		{tool.ToolGemini, false, "gemini"}, {tool.ToolShell, false, "shell"}, {tool.ToolShell, true, "shell"},
		{"other", true, "shell"},
	} {
		if got := ClassOf(tc.t, tc.held).String(); got != tc.want {
			t.Errorf("ClassOf(%s, %v) = %s, want %s", tc.t, tc.held, got, tc.want)
		}
	}
	if len(classes) > keysSlice {
		t.Errorf("%d classes for %d session slices", len(classes), keysSlice)
	}
}

// An omp session's class follows the providers its forwarder holds (#180): an Anthropic key alone is claude's held
// class, the ChatGPT login brings codex's list less chatgpt.com, both bring both lists less both upstreams, and none
// is shell. Every other tool's class depends only on whether a key is held.
func TestClassFor(t *testing.T) {
	a, c := keyproxy.Anthropic, keyproxy.ChatGPT
	for _, tc := range []struct {
		t    tool.Tool
		held []keyproxy.Provider
		want string
		deny []Host
	}{
		{tool.ToolOmp, nil, "shell", nil},
		{tool.ToolOmp, []keyproxy.Provider{a}, "claude-held", []Host{"api.anthropic.com"}},
		{tool.ToolOmp, []keyproxy.Provider{c}, "omp-codex", []Host{"chatgpt.com"}},
		{tool.ToolOmp, []keyproxy.Provider{a, c}, "omp-claude-codex", []Host{"api.anthropic.com", "chatgpt.com"}},
		{tool.ToolCodex, []keyproxy.Provider{keyproxy.OpenAI}, "codex-held", []Host{"api.openai.com"}},
		{tool.ToolClaude, nil, "claude", nil},
	} {
		got := ClassFor(tc.t, tc.held)
		if got.String() != tc.want || !slices.Equal(got.HeldHosts(), tc.deny) || !slices.Contains(classes, got) {
			t.Errorf("ClassFor(%s, %v) = %s denying %v, want %s denying %v", tc.t, tc.held, got, got.HeldHosts(), tc.want, tc.deny)
		}
	}
}

// MatchHost gives an omp session with both providers both vendor lists, and sends their upstreams to the forwarder.
func TestMatchHostOmp(t *testing.T) {
	c := ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT})
	root := filepath.Join("..", "..")
	for h, want := range map[Host]Match{
		"platform.claude.com":               {Allowed: true, Entry: "platform.claude.com", Source: "proxy/allow-llm-claude.txt"},
		"auth.openai.com":                   {Allowed: true, Entry: "auth.openai.com", Source: "proxy/allow-llm-codex.txt"},
		"chatgpt.com":                       {Forwarder: true},
		"api.anthropic.com":                 {Forwarder: true},
		"generativelanguage.googleapis.com": {},
	} {
		if got, err := MatchHost(root, NetLLM, c, Extras{}, h); err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", h, got, err, want)
		}
	}
}

// Each vendor class's API host is its forwarder's upstream host, and the shipped vendor list holds it, so a session
// without a held key reaches it; the held probe is in the list too. Every forwarded tool has a vendor list.
func TestVendorLists(t *testing.T) {
	for _, vt := range vendorTools {
		c := ClassOf(vt, false)
		p, ok := tool.ForwardedProvider(vt)
		if !ok || string(c.APIHost()) != keyproxy.UpstreamHost(p) || c.APIHost() == "" {
			t.Errorf("%s: API host %q, forwarder upstream %q", vt, c.APIHost(), keyproxy.UpstreamHost(p))
		}
		b, err := os.ReadFile(filepath.Join("..", "..", "proxy", c.ListFile()))
		if err != nil {
			t.Fatal(err)
		}
		set := baseEntries(string(b))
		for _, h := range []Host{c.APIHost(), heldProbe[vt]} {
			if !covered(set, h) {
				t.Errorf("proxy/%s lacks %s", c.ListFile(), h)
			}
		}
	}
	for _, s := range tool.ToolTable() {
		if _, forwarded := tool.ForwardedProvider(s.Tool); forwarded && s.Tool != tool.ToolOmp && ClassOf(s.Tool, false).ListFile() == "" {
			t.Errorf("%s is forwarded but has no vendor list", s.Tool)
		}
	}
}

func TestSelfChecks(t *testing.T) {
	args := func(cs []Check) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Arg())
		}
		return out
	}
	for _, tc := range []struct {
		p    NetProfile
		c    Class
		want []string
	}{
		{NetLLM, ClassOf(tool.ToolClaude, false), []string{"api.anthropic.com=200", "github.com=403",
			"api.openai.com=403", "generativelanguage.googleapis.com=403"}},
		{NetLLM, ClassOf(tool.ToolClaude, true), []string{"platform.claude.com=200", "api.anthropic.com=403",
			"github.com=403", "api.openai.com=403", "generativelanguage.googleapis.com=403"}},
		{NetDev, ClassOf(tool.ToolCodex, true), []string{"static.rust-lang.org=200", "auth.openai.com=200", "api.openai.com=403",
			"example.invalid=403", "api.anthropic.com=403", "generativelanguage.googleapis.com=403"}},
		{NetDev, ClassOf(tool.ToolGemini, false), []string{"static.rust-lang.org=200", "generativelanguage.googleapis.com=200",
			"example.invalid=403", "api.anthropic.com=403", "api.openai.com=403"}},
		{NetLLM, ClassOf(tool.ToolShell, false), []string{"github.com=403", "api.anthropic.com=403", "api.openai.com=403",
			"generativelanguage.googleapis.com=403"}},
		{NetDev, ClassOf(tool.ToolShell, false), []string{"static.rust-lang.org=200", "example.invalid=403", "api.anthropic.com=403", "api.openai.com=403",
			"generativelanguage.googleapis.com=403"}},
		{NetLLM, ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.ChatGPT}), []string{"auth.openai.com=200",
			"chatgpt.com=403", "github.com=403", "api.anthropic.com=403", "generativelanguage.googleapis.com=403"}},
		{NetLLM, ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT}), []string{
			"platform.claude.com=200", "api.anthropic.com=403", "chatgpt.com=403", "github.com=403",
			"generativelanguage.googleapis.com=403"}},
	} {
		if got := args(SelfChecks(tc.p, tc.c)); !slices.Equal(got, tc.want) {
			t.Errorf("SelfChecks(%s, %s) = %q, want %q", tc.p, tc.c, got, tc.want)
		}
	}
}
