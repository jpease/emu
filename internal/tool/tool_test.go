package tool

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/keyproxy"
)

func TestParseTool(t *testing.T) {
	for _, s := range []string{"claude", "codex", "gemini", "shell"} {
		if got, err := ParseTool(s); err != nil || string(got) != s {
			t.Errorf("ParseTool(%q) = %q, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "Claude", "bash", "claude "} {
		if _, err := ParseTool(s); err == nil {
			t.Errorf("ParseTool(%q) accepted", s)
		}
	}
}

func TestToolEnv(t *testing.T) {
	const file = `# comment
ANTHROPIC_API_KEY=sk-ant
ANTHROPIC_AUTH_TOKEN=tok
CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-fake
OPENAI_API_KEY=sk-oa=with=equals
GEMINI_API_KEY=g
NO_BROWSER=true
GITHUB_TOKEN=ghp
ANTHROPIC_API_KEY_EXTRA=x
malformed
=novalue
`
	tests := []struct {
		tool Tool
		want []string
	}{
		{ToolClaude, []string{"ANTHROPIC_API_KEY=sk-ant", "ANTHROPIC_AUTH_TOKEN=tok", "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-fake"}},
		{ToolCodex, []string{"OPENAI_API_KEY=sk-oa=with=equals"}},
		{ToolGemini, []string{"GEMINI_API_KEY=g", "NO_BROWSER=true"}},
		{ToolShell, nil},
	}
	for _, tt := range tests {
		if got := envLines(file, tt.tool.providerKeys()); !slices.Equal(got, tt.want) {
			t.Errorf("envLines(%s) = %q, want %q", tt.tool, got, tt.want)
		}
	}
	if got := envLines("OPENAI_API_KEY=k\r\n", ToolCodex.providerKeys()); !slices.Equal(got, []string{"OPENAI_API_KEY=k"}) {
		t.Errorf("CRLF: %q", got)
	}
}

func TestHoldKey(t *testing.T) {
	tests := []struct {
		name     string
		tool     Tool
		env      []string
		held     string // the variable held; "" for none
		value    string
		wantRest []string
	}{
		{"api key", ToolClaude, []string{"ANTHROPIC_API_KEY=sk-a"}, "ANTHROPIC_API_KEY", "sk-a", nil},
		{"auth token", ToolClaude, []string{"ANTHROPIC_AUTH_TOKEN=tok"}, "ANTHROPIC_AUTH_TOKEN", "tok", nil},
		// One key is held and neither variable reaches the session.
		{"both, api key preferred", ToolClaude, []string{"ANTHROPIC_AUTH_TOKEN=tok", "ANTHROPIC_API_KEY=sk-a"}, "ANTHROPIC_API_KEY", "sk-a", nil},
		{"empty api key", ToolClaude, []string{"ANTHROPIC_API_KEY=", "ANTHROPIC_AUTH_TOKEN=tok"}, "ANTHROPIC_AUTH_TOKEN", "tok", nil},
		{"value with =", ToolClaude, []string{"ANTHROPIC_API_KEY=a=b"}, "ANTHROPIC_API_KEY", "a=b", nil},
		// A subscription token wins over both API credentials, and none of the three reaches the session.
		{"oauth token preferred", ToolClaude, []string{"ANTHROPIC_API_KEY=sk-a", "CLAUDE_CODE_OAUTH_TOKEN=oat", "ANTHROPIC_AUTH_TOKEN=tok"}, "CLAUDE_CODE_OAUTH_TOKEN", "oat", nil},
		{"empty oauth token", ToolClaude, []string{"CLAUDE_CODE_OAUTH_TOKEN=", "ANTHROPIC_API_KEY=sk-a"}, "ANTHROPIC_API_KEY", "sk-a", nil},
		// No key: the subscription login path, env unchanged.
		{"no key", ToolClaude, nil, "", "", nil},
		{"only empty keys", ToolClaude, []string{"ANTHROPIC_API_KEY="}, "", "", []string{"ANTHROPIC_API_KEY="}},
		{"gemini", ToolGemini, []string{"GEMINI_API_KEY=g", "NO_BROWSER=true"}, "GEMINI_API_KEY", "g", []string{"NO_BROWSER=true"}},
		{"codex", ToolCodex, []string{"OPENAI_API_KEY=sk-o"}, "OPENAI_API_KEY", "sk-o", nil},
		// A ChatGPT login has no key in the env file: nothing to hold.
		{"codex login", ToolCodex, nil, "", "", nil},
		{"tool not forwarded", ToolShell, []string{"OPENAI_API_KEY=sk-o"}, "", "", []string{"OPENAI_API_KEY=sk-o"}},
		{"shell", ToolShell, nil, "", "", nil},
	}
	for _, tc := range tests {
		k, rest, ok := HoldKey(tc.tool, tc.env)
		if ok != (tc.held != "") || k.Name != tc.held || k.Value != tc.value || !slices.Equal(rest, tc.wantRest) {
			t.Errorf("%s: HoldKey = %q %q, %q, %v", tc.name, k.Name, k.Value, rest, ok)
		}
	}
}

func TestHeldKeyString(t *testing.T) {
	k, _, _ := HoldKey(ToolClaude, []string{"ANTHROPIC_API_KEY=sk-secret"})
	for _, s := range []string{fmt.Sprint(k), fmt.Sprintf("%v", k), k.String()} {
		if strings.Contains(s, "sk-secret") || !strings.Contains(s, "ANTHROPIC_API_KEY") {
			t.Errorf("formatted HeldKey = %q", s)
		}
	}
}

func TestForwardingSessionEnv(t *testing.T) {
	k, _, _ := HoldKey(ToolClaude, []string{"ANTHROPIC_API_KEY=sk-a"})
	got := k.SessionEnv("http://s-keys:8080")
	want := []string{"ANTHROPIC_BASE_URL=http://s-keys:8080", "ANTHROPIC_AUTH_TOKEN=" + PlaceholderKey}
	if !slices.Equal(got, want) {
		t.Errorf("SessionEnv = %q, want %q", got, want)
	}
	if k.Provider != keyproxy.Anthropic {
		t.Errorf("provider %q", k.Provider)
	}
}

func TestHeldKeyAuth(t *testing.T) {
	tests := []struct {
		tool Tool
		env  string
		want keyproxy.Auth
	}{
		{ToolClaude, "ANTHROPIC_API_KEY=k", keyproxy.AuthDefault},
		{ToolClaude, "ANTHROPIC_AUTH_TOKEN=k", keyproxy.AuthBearer},
		{ToolClaude, "CLAUDE_CODE_OAUTH_TOKEN=k", keyproxy.AuthOAuth},
		{ToolGemini, "GEMINI_API_KEY=k", keyproxy.AuthDefault},
	}
	for _, tc := range tests {
		k, _, ok := HoldKey(tc.tool, []string{tc.env})
		if !ok || k.Auth() != tc.want {
			t.Errorf("%s: Auth = %q (held %v), want %q", tc.env, k.Auth(), ok, tc.want)
		}
	}
}

// A held subscription token gives the session its placeholder in CLAUDE_CODE_OAUTH_TOKEN, which keeps Claude Code on
// its OAuth requests, and no ANTHROPIC_AUTH_TOKEN, which would take precedence as a plain bearer token.
func TestOAuthSessionEnv(t *testing.T) {
	k, _, ok := HoldKey(ToolClaude, []string{"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-fake"})
	if !ok {
		t.Fatal("not held")
	}
	got := k.SessionEnv("http://s-keys:8080")
	want := []string{"ANTHROPIC_BASE_URL=http://s-keys:8080", "CLAUDE_CODE_OAUTH_TOKEN=" + PlaceholderKey}
	if !slices.Equal(got, want) {
		t.Errorf("SessionEnv = %q, want %q", got, want)
	}
	if strings.Contains(strings.Join(got, "\n"), "sk-ant-oat01-fake") {
		t.Error("the token reaches the session")
	}
}

func TestGeminiSessionEnv(t *testing.T) {
	k, _, _ := HoldKey(ToolGemini, []string{"GEMINI_API_KEY=g"})
	got := k.SessionEnv("http://s-keys:8080")
	if want := []string{"GOOGLE_GEMINI_BASE_URL=http://s-keys:8080", "GEMINI_API_KEY=" + PlaceholderKey,
		"GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json"}; !slices.Equal(got, want) {
		t.Errorf("SessionEnv = %q, want %q", got, want)
	}
	if k.Provider != keyproxy.Gemini {
		t.Errorf("provider %q", k.Provider)
	}
}

// Codex takes its base URL from a config key, not a variable: the forwarder's URL goes in as `-c`, the placeholder
// in OPENAI_API_KEY.
func TestCodexForwarding(t *testing.T) {
	k, _, ok := HoldKey(ToolCodex, []string{"OPENAI_API_KEY=sk-o"})
	if !ok || k.Provider != keyproxy.OpenAI || k.Auth() != keyproxy.AuthDefault {
		t.Fatalf("held %v, provider %q, auth %q", ok, k.Provider, k.Auth())
	}
	if got, want := k.SessionEnv("http://s-keys:8080"), []string{"OPENAI_API_KEY=" + PlaceholderKey}; !slices.Equal(got, want) {
		t.Errorf("SessionEnv = %q, want %q", got, want)
	}
	// Without web_search in the policy's provider_tools, codex's web search is turned off as well.
	if got, want := k.SessionArgs("http://s-keys:8080"), []string{"-c", `openai_base_url="http://s-keys:8080/v1"`, "-c", `web_search="disabled"`}; !slices.Equal(got, want) {
		t.Errorf("SessionArgs = %q, want %q", got, want)
	}
	k.Tools = []keyproxy.ProviderTool{keyproxy.WebSearch}
	if got, want := k.SessionArgs("http://s-keys:8080"), []string{"-c", `openai_base_url="http://s-keys:8080/v1"`}; !slices.Equal(got, want) {
		t.Errorf("SessionArgs with web_search allowed = %q, want %q", got, want)
	}
	files := k.SessionFiles("http://s-keys:8080")
	if len(files) != 1 || files[0].Home != ".codex/auth.json" || !strings.Contains(string(files[0].Data), PlaceholderKey) {
		t.Errorf("session files %+v, want an auth.json with the placeholder", files)
	}
	// The other tools take their URL from a variable and add no arguments.
	c, _, _ := HoldKey(ToolClaude, []string{"ANTHROPIC_API_KEY=sk-a"})
	if got := c.SessionArgs("http://s-keys:8080"); got != nil {
		t.Errorf("claude SessionArgs = %q", got)
	}
}

// The shared codex login is held as a key: codex reaches the forwarder's ChatGPT route through the config key it has for
// a key, and its auth.json holds the placeholder in place of the token.
func TestCodexLoginForwarding(t *testing.T) {
	const token = "eyJ.FAKECHATGPT.sig"
	k, ok := LoginKey(ToolCodex, token)
	if !ok || k.Provider != keyproxy.ChatGPT || k.Value != token {
		t.Fatalf("held %v, provider %q", ok, k.Provider)
	}
	if got := k.SessionEnv("http://s-keys:8080"); len(got) != 0 {
		t.Errorf("SessionEnv = %q, want none", got)
	}
	if got, want := k.SessionArgs("http://s-keys:8080"), []string{"-c", `openai_base_url="http://s-keys:8080/backend-api/codex"`, "-c", `web_search="disabled"`}; !slices.Equal(got, want) {
		t.Errorf("SessionArgs = %q, want %q", got, want)
	}
	files := k.SessionFiles("http://s-keys:8080")
	if len(files) != 1 || files[0].Home != ".codex/auth.json" {
		t.Fatalf("session files %+v", files)
	}
	var a map[string]string
	if err := json.Unmarshal(files[0].Data, &a); err != nil || !maps.Equal(a, map[string]string{"auth_mode": "apikey", "OPENAI_API_KEY": PlaceholderKey}) {
		t.Errorf("auth.json %s, %v", files[0].Data, err)
	}
}

// codex has one base URL, so its env-file key and its login exclude each other. omp's two are for two providers.
func TestKeyDisplacesLogin(t *testing.T) {
	for tl, want := range map[Tool]bool{ToolCodex: true, ToolOmp: false, ToolClaude: false} {
		if got := KeyDisplacesLogin(tl); got != want {
			t.Errorf("KeyDisplacesLogin(%s) = %v, want %v", tl, got, want)
		}
	}
}

// Only a claude session whose key is held needs its welcome screens skipped: they check api.anthropic.com, which that
// session does not reach.
func TestSkipsClaudeWelcome(t *testing.T) {
	for _, tc := range []struct {
		tool Tool
		env  []string
		want bool
	}{
		{ToolClaude, []string{"CLAUDE_CODE_OAUTH_TOKEN=t"}, true},
		{ToolClaude, []string{"ANTHROPIC_API_KEY=k"}, true},
		{ToolClaude, nil, false},
		{ToolOmp, []string{"ANTHROPIC_API_KEY=k"}, false},
		{ToolCodex, []string{"OPENAI_API_KEY=k"}, false},
	} {
		ks, _ := HoldKeys(tc.tool, tc.env, nil)
		if got := ks.SkipsClaudeWelcome(tc.tool); got != tc.want {
			t.Errorf("%s with %q: %v, want %v", tc.tool, tc.env, got, tc.want)
		}
	}
}

// Folder trust is off for Gemini only; the variable does not depend on a held key.
func TestSandboxEnv(t *testing.T) {
	if got, want := ToolGemini.SandboxEnv(), []string{"GEMINI_CLI_TRUST_WORKSPACE=true"}; !slices.Equal(got, want) {
		t.Errorf("gemini SandboxEnv = %q, want %q", got, want)
	}
	for _, tl := range []Tool{ToolClaude, ToolCodex, ToolShell} {
		if got := tl.SandboxEnv(); got != nil {
			t.Errorf("%s SandboxEnv = %q, want none", tl, got)
		}
	}
}

// The forms a task runs claude, codex and omp in write as they go; claude's plain and json output buffers.
func TestBuffersOutput(t *testing.T) {
	for _, streaming := range []Tool{ToolClaude, ToolCodex, ToolOmp} {
		if args, err := PromptArgs(streaming, "refactor", ""); err != nil || BuffersOutput(streaming, args) {
			t.Errorf("%s PromptArgs %v (%v) streams events and must not count as buffering", streaming, args, err)
		}
	}
	for _, tc := range []struct {
		name string
		t    Tool
		args []string
		want bool
	}{
		{"claude json", ToolClaude, []string{"-p", "x", "--output-format", "json"}, true},
		{"claude --print", ToolClaude, []string{"--print", "x"}, true},
		{"claude streaming", ToolClaude, []string{"-p", "x", "--output-format", "stream-json", "--verbose"}, false},
		{"claude interactive", ToolClaude, nil, false},
		{"codex exec", ToolCodex, []string{"exec", "--json", "x"}, false},
		{"gemini -p", ToolGemini, []string{"-p", "x"}, false},
		{"gemini json", ToolGemini, []string{"-p", "x", "--output-format", "json"}, true},
		{"gemini -o json", ToolGemini, []string{"--prompt=x", "-o", "json"}, true},
		{"gemini json =", ToolGemini, []string{"-p", "x", "--output-format=json"}, true},
		{"gemini stream-json", ToolGemini, []string{"-p", "x", "-o", "stream-json"}, false},
		{"gemini json overridden", ToolGemini, []string{"-p", "x", "-o", "json", "-o", "text"}, false},
		{"gemini interactive json", ToolGemini, []string{"-o", "json"}, false},
	} {
		if got := BuffersOutput(tc.t, tc.args); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHomeLogin(t *testing.T) {
	for tl, want := range map[Tool]string{ToolClaude: ".claude/.credentials.json", ToolCodex: ".codex/auth.json",
		ToolGemini: ".gemini/oauth_creds.json", ToolOmp: "", ToolShell: ""} {
		if got := HomeLogin(tl); got != want {
			t.Errorf("HomeLogin(%s) = %q, want %q", tl, got, want)
		}
	}
}
