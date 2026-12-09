package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// allowConfig is a config with small allowlist files and commentedPolicy as policy.toml.
func allowConfig(t *testing.T) *config.Config {
	t.Helper()
	root, cfg := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"allow-llm-claude.txt": "api.anthropic.com\nclaude.example\n",
		"allow-llm-codex.txt": "api.openai.com\n", "allow-llm-gemini.txt": "gemini.example\n", "allow-dev.txt": "dev.example\n"} {
		if err := os.WriteFile(filepath.Join(root, "proxy", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte(commentedPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Config{Root: root, ConfigDir: cfg}
}

const commentedPolicy = "# my policy\ntool = \"claude\"\nallow_dev = [\n  \"mine.example\", # for the build\n]\n\n[repo.\"/\"]\ntool = \"codex\"\n"

func TestPolicyCheck(t *testing.T) {
	c := allowConfig(t)
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(c.ConfigDir, "policy.toml")
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"policy", "check", "claude.example"}, []string{
			"llm  claude allowed  proxy/allow-llm-claude.txt: claude.example",
			"llm  codex  denied   no entry in the llm allowlists of codex sessions",
			"llm  gemini denied", "llm  omp    allowed  proxy/allow-llm-claude.txt: claude.example", "llm  shell  denied",
			"dev  claude allowed  proxy/allow-llm-claude.txt: claude.example",
			"dev  codex  denied", "dev  gemini denied", "dev  omp    allowed", "dev  shell  denied",
			"mcp  -      denied   no [mcp_server] url names it"}},
		{[]string{"policy", "check", "api.anthropic.com", "--net", "llm", "--tool", "claude"}, []string{
			"llm  claude allowed  proxy/allow-llm-claude.txt: api.anthropic.com; with a held key only through the key forwarder"}},
		{[]string{"policy", "check", "api.anthropic.com", "--net", "llm", "--tool", "omp"}, []string{
			"llm  omp    allowed  only through the key forwarder"}},
		{[]string{"policy", "check", "api.openai.com", "--net", "llm", "--tool", "omp"}, []string{
			"llm  omp    allowed  proxy/allow-llm-codex.txt: api.openai.com"}},
		{[]string{"policy", "check", "mine.example", "--tool", "shell"}, []string{"llm  shell  denied",
			"dev  shell  allowed  " + conf + " allow_dev: mine.example"}},
		{[]string{"policy", "check", "Nope.example", "--net", "dev", "--tool", "codex"}, []string{"dev  codex  denied   no entry in the dev allowlists of codex sessions"}},
	} {
		cmd, err := ParseCommand(tt.args)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := cmd.(policyCheckCommand).report(&out, c, p); err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if len(got) != len(tt.want) {
			t.Fatalf("%q: %q", tt.args, got)
		}
		for i := range got {
			if !strings.HasPrefix(got[i], tt.want[i]) {
				t.Errorf("%q line %d = %q, want prefix %q", tt.args, i, got[i], tt.want[i])
			}
		}
	}
}

// A host a [mcp_server] url names is allowed on the mcp listener only, and the line names the table.
func TestPolicyCheckMCP(t *testing.T) {
	c := allowConfig(t)
	pol := "[mcp_server.tracker]\nurl = \"https://mcp.example.com/mcp\"\nread = [\"get_issue\"]\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (policyCheckCommand{host: "mcp.example.com"}).report(&out, c, p); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "mcp  -      allowed  ") || !strings.Contains(last, "[mcp_server.tracker] url") {
		t.Errorf("mcp line %q", last)
	}
	for _, l := range lines[:len(lines)-1] {
		if !strings.Contains(l, "denied") {
			t.Errorf("a session profile reaches an MCP host: %q", l)
		}
	}
}

func TestParsePolicyCheckErrors(t *testing.T) {
	for _, args := range [][]string{
		{"policy", "check"},
		{"policy", "check", "a.example", "b.example"},
		{"policy", "check", "a.example", "--net", "x"},
		{"policy", "check", "a.example", "--net"},
		{"policy", "check", "a.example", "--tool", "nope"},
		{"policy", "check", "a.example", "--tool"},
	} {
		var ue sys.UsageError
		if _, err := ParseCommand(args); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}

func TestPolicyCheckRejectsBadHost(t *testing.T) {
	cmd, err := ParseCommand([]string{"policy", "check", "*.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	var ue sys.UsageError
	if err := cmd.(policyCheckCommand).report(&bytes.Buffer{}, allowConfig(t), &policy.Policy{}); !errors.As(err, &ue) {
		t.Errorf("err = %v, want a usage error", err)
	}
}

func TestParseDenied(t *testing.T) {
	cmd, err := ParseCommand([]string{"denied", "--allow", "X.Example", "--net", "llm", "--yes"})
	if err != nil || cmd != (deniedAllowCommand{host: "x.example", net: proxy.NetLLM, yes: true}) {
		t.Errorf("= %#v, %v", cmd, err)
	}
	if cmd, err = ParseCommand([]string{"denied", "5"}); err != nil || cmd != (proxyLogCommand{kind: "TCP_DENIED", lines: 5, hideBackground: true}) {
		t.Errorf("= %#v, %v", cmd, err)
	}
	for _, args := range [][]string{{"denied", "--net", "dev"}, {"denied", "--yes"}, {"denied", "--allow"}, {"denied", "--allow", "a.example", "5"}, {"denied", "--allow", "bad"}} {
		var ue sys.UsageError
		if _, err := ParseCommand(args); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
}

func TestParseDeniedFilters(t *testing.T) {
	cmd, err := ParseCommand([]string{"denied", "--session", "emu-x-1", "--repo", "/r", "--all", "--json", "7"})
	want := proxyLogCommand{kind: "TCP_DENIED", lines: 7, json: true, session: "emu-x-1", repo: "/r"}
	if err != nil || cmd != want {
		t.Errorf("= %#v, %v; want %#v", cmd, err, want)
	}
	for _, args := range [][]string{{"denied", "--session"}, {"denied", "--repo"}, {"denied", "--allow", "a.example", "--all"},
		{"denied", "--allow", "a.example", "--session", "x"}, {"denied", "--allow", "a.example", "--repo", "."}} {
		var ue sys.UsageError
		if _, err := ParseCommand(args); !errors.As(err, &ue) {
			t.Errorf("%q: %v, want a usage error", args, err)
		}
	}
	// emu allowed takes none of them.
	if _, err := ParseCommand([]string{"allowed", "--all"}); err == nil {
		t.Error("allowed --all parsed")
	}
}

// emu policy check and show name emu reload when the running proxy's digest label differs from the current policy's.
func TestWarnStaleProxy(t *testing.T) {
	c := allowConfig(t)
	for name, body := range map[string]string{"squid.conf.in": "@LISTENERS@\n@SOURCES@\n@BIND@\n@EGRESS@\n", "allow-swift.txt": "s.example\n"} {
		if err := os.WriteFile(filepath.Join(c.Root, "proxy", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(proxy.PoolLLMEnv, "")
	t.Setenv(proxy.PoolDevEnv, "")
	for _, tc := range []struct {
		name   string
		digest string
		up     bool
		want   bool
	}{{"older", "0123456789abcdef", true, true}, {"not running", "0123456789abcdef", false, false}} {
		var b bytes.Buffer
		warnStaleProxy(&b, c, func() (string, bool) { return tc.digest, tc.up })
		if got := strings.Contains(b.String(), "emu reload"); got != tc.want || !tc.want && b.Len() != 0 {
			t.Errorf("%s: output %q, want a warning naming emu reload: %v", tc.name, b.String(), tc.want)
		}
	}
}

func TestDeniedAllowEditsPolicy(t *testing.T) {
	c := allowConfig(t)
	var out bytes.Buffer
	cmd := deniedAllowCommand{host: "new.example", net: proxy.NetDev}
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile))
	want := strings.Replace(commentedPolicy, "  \"mine.example\", # for the build\n", "  \"mine.example\", # for the build\n  \"new.example\",\n", 1)
	if string(b) != want {
		t.Errorf("policy = %q, want %q", b, want)
	}
	if !strings.Contains(out.String(), "emu reload") || !strings.Contains(out.String(), "sessions already running once the restart is done") {
		t.Errorf("output lacks the reload note: %q", out.String())
	}
	// now allowed: a second add is refused and changes nothing
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err == nil || !strings.Contains(err.Error(), "already allowed") {
		t.Errorf("second add: %v", err)
	}
	if b2, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); string(b2) != want {
		t.Error("a refused add must not change policy.toml")
	}
}

// A host on one vendor's list only is not allowed to every session of the profile, so allow_llm can still take it.
func TestDeniedAllowVendorHostIsNotProfileWide(t *testing.T) {
	c := allowConfig(t)
	var out bytes.Buffer
	cmd := deniedAllowCommand{host: "claude.example", net: proxy.NetLLM}
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); !strings.Contains(string(b), "claude.example") {
		t.Errorf("policy = %q", b)
	}
}

func TestDeniedAllowLLMKeyAndDecline(t *testing.T) {
	c := allowConfig(t)
	var out bytes.Buffer
	if err := (deniedAllowCommand{host: "l.example", net: proxy.NetLLM}).run(c, testConsole(strings.NewReader("n\n"), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); string(b) != commentedPolicy {
		t.Error("declining must not change policy.toml")
	}
	// --yes at a terminal adds without reading an answer
	if err := (deniedAllowCommand{host: "l.example", net: proxy.NetLLM, yes: true}).run(c, testConsole(strings.NewReader(""), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil || len(p.AllowLLM) != 1 || p.AllowLLM[0] != "l.example" || len(p.AllowDev) != 1 {
		t.Errorf("%+v, %v", p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); !strings.Contains(string(b), "# my policy\n") || !strings.Contains(string(b), "# for the build") {
		t.Errorf("comments lost: %q", b)
	}
}

func TestDeniedAllowNoTTYRefuses(t *testing.T) {
	c := allowConfig(t)
	err := (deniedAllowCommand{host: "new.example", net: proxy.NetDev}).run(c, testConsole(strings.NewReader("y\n"), false, &bytes.Buffer{}), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no terminal") || !strings.Contains(err.Error(), "\n  try: emu policy check new.example --net dev") {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); string(b) != commentedPolicy {
		t.Error("a refused add must not change policy.toml")
	}
}

// testConsole is a console reading in, writing to out; tty says whether in and stdout are terminals.
func testConsole(in io.Reader, tty bool, out io.Writer) sys.Console {
	return sys.Console{In: in, Out: out, TTY: tty, OutTTY: tty}
}

func TestDeniedAllowNoInputRefuses(t *testing.T) {
	c := allowConfig(t)
	con := testConsole(strings.NewReader("y\n"), true, &bytes.Buffer{})
	con.NoInput = true
	err := (deniedAllowCommand{host: "new.example", net: proxy.NetDev}).run(c, con, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--no-input") || !strings.Contains(err.Error(), "\n  try: emu policy check new.example --net dev") {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); string(b) != commentedPolicy {
		t.Error("a refused add must not change policy.toml")
	}
}
