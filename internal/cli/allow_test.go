package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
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
		"allow-llm-codex.txt": "api.openai.com\nauth.openai.com\n", "allow-llm-gemini.txt": "gemini.example\n", "allow-dev.txt": "dev.example\n"} {
		if err := os.WriteFile(filepath.Join(root, "proxy", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte(commentedPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Config{Root: root, ConfigDir: cfg, TmpDir: t.TempDir()}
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
			"llm  claude allowed  proxy/allow-llm-claude.txt: claude.example; denied with a held key",
			"llm  codex  denied   no entry in the llm allowlists of codex sessions",
			"llm  gemini denied", "llm  omp    denied", "llm  shell  denied",
			"dev  claude allowed  proxy/allow-llm-claude.txt: claude.example",
			"dev  codex  denied", "dev  gemini denied", "dev  omp    denied", "dev  shell  denied",
			"mcp  -      denied   no [mcp_server] url names it"}},
		{[]string{"policy", "check", "api.anthropic.com", "--net", "llm", "--tool", "claude"}, []string{
			"llm  claude allowed  proxy/allow-llm-claude.txt: api.anthropic.com; with a held key only through the key forwarder"}},
		{[]string{"policy", "check", "api.anthropic.com", "--net", "llm", "--tool", "omp"}, []string{
			"llm  omp    allowed  only through the key forwarder"}},
		{[]string{"policy", "check", "api.openai.com", "--net", "llm", "--tool", "omp"}, []string{
			"llm  omp    denied   no entry in the llm allowlists of omp sessions"}},
		{[]string{"policy", "check", "auth.openai.com", "--net", "llm", "--tool", "codex"}, []string{
			"llm  codex  allowed  proxy/allow-llm-codex.txt: auth.openai.com; denied with a held key"}},
		{[]string{"policy", "check", "mine.example", "--tool", "shell"}, []string{"llm  shell  denied",
			"dev  shell  allowed  " + conf + " allow_dev: mine.example"}},
		{[]string{"policy", "check", "Nope.example", "--net", "dev", "--tool", "codex"}, []string{"dev  codex  denied   no entry in the dev allowlists of codex sessions"}},
		{[]string{"policy", "check", "github.com", "--tool", "shell"}, []string{"llm  shell  denied   no entry in the llm allowlists of shell sessions",
			"dev  shell  denied   no entry in the dev allowlists of shell sessions; dev reads GitHub through emu's registry proxy, which forwards no push"}},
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

// policy check --repo names the preset that allows a host, on dev alone. A host the table also lists itself keeps its
// allow_dev line.
func TestPolicyCheckPreset(t *testing.T) {
	c := allowConfig(t)
	root := resolvedTempDir(t)
	pol := "[repo.\"" + root + "\"]\nallow_dev = [\"docs.python.org\"]\nallow_presets = [\"docs\"]\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("%s [repo.%q]", filepath.Join(c.ConfigDir, policy.PolicyFile), root)
	for _, tc := range []struct{ host, root, want string }{
		{"doc.rust-lang.org", root, "dev  shell  allowed  " + table + ` allow_presets "docs": doc.rust-lang.org`},
		{"docs.python.org", root, "dev  shell  allowed  " + table + " allow_dev: docs.python.org"},
		{"doc.rust-lang.org", "", "dev  shell  denied"},
	} {
		var out bytes.Buffer
		if err := (policyCheckCommand{host: tc.host, tool: "shell", root: tc.root}).report(&out, c, p); err != nil {
			t.Fatal(err)
		}
		llm, dev, _ := strings.Cut(out.String(), "\n")
		if !strings.HasPrefix(llm, "llm  shell  denied") || !strings.HasPrefix(dev, tc.want) {
			t.Errorf("%s for %q: %q, want llm denied and prefix %q", tc.host, tc.root, out.String(), tc.want)
		}
	}
}

// policy check --repo: a host only the repo's table lists is allowed to that repo's sessions, allow_dev on dev only,
// with the table as its source; without --repo, and for another repo, it stays denied.
func TestPolicyCheckRepo(t *testing.T) {
	c := allowConfig(t)
	root, other := resolvedTempDir(t), resolvedTempDir(t)
	pol := "[repo.\"" + root + "\"]\nallow_dev = [\"cdn.example\"]\nallow_llm = [\"hub.example\"]\n[repo.\"" + other + "\"]\ntool = \"codex\"\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(c.ConfigDir, policy.PolicyFile)
	table := fmt.Sprintf("%s [repo.%q]", conf, root)
	for _, tc := range []struct {
		host, root string
		want       []string
	}{
		{"cdn.example", root, []string{"llm  shell  denied", "dev  shell  allowed  " + table + " allow_dev: cdn.example"}},
		{"hub.example", root, []string{"llm  shell  allowed  " + table + " allow_llm: hub.example", "dev  shell  allowed  " + table + " allow_llm: hub.example"}},
		{"cdn.example", "", []string{"llm  shell  denied", "dev  shell  denied"}},
		{"cdn.example", other, []string{"llm  shell  denied", "dev  shell  denied"}},
	} {
		var out bytes.Buffer
		if err := (policyCheckCommand{host: tc.host, tool: "shell", root: tc.root}).report(&out, c, p); err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if len(got) != len(tc.want) {
			t.Fatalf("%s for %q: %q", tc.host, tc.root, got)
		}
		for i := range got {
			if !strings.HasPrefix(got[i], tc.want[i]) {
				t.Errorf("%s for %q line %d = %q, want prefix %q", tc.host, tc.root, i, got[i], tc.want[i])
			}
		}
	}
	cmd, err := ParseCommand([]string{"policy", "check", "x.example", "--repo", "/r"})
	if err != nil || cmd != (policyCheckCommand{host: "x.example", repo: "/r"}) {
		t.Errorf("parse --repo = %#v, %v", cmd, err)
	}
	var ue sys.UsageError
	if _, err := ParseCommand([]string{"policy", "check", "x.example", "--repo"}); !errors.As(err, &ue) {
		t.Errorf("--repo without a value: %v", err)
	}
}

// resolvedTempDir is a temporary directory by its resolved path, as a repo root is.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// emu denied --allow --repo adds the host to the repo's table, creating the table at the end of the file and keeping
// the rest as written; the global lists stay as they were, a second add is refused, and a registry host D-117 keeps
// off every list or an image registry host (D-430) is refused without touching the file.
func TestDeniedAllowRepo(t *testing.T) {
	c := allowConfig(t)
	root := resolvedTempDir(t)
	path := filepath.Join(c.ConfigDir, policy.PolicyFile)
	var out bytes.Buffer
	cmd := deniedAllowCommand{host: "cdn.example", net: proxy.NetDev, root: root}
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := commentedPolicy + "\n[repo." + fmt.Sprintf("%q", root) + "]\nallow_dev = [\"cdn.example\"]\n"
	if string(b) != want {
		t.Errorf("policy = %q, want %q", b, want)
	}
	if !strings.Contains(out.String(), "no reload needed") {
		t.Errorf("output lacks the no-reload note: %q", out.String())
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, dev := p.RepoAllow(root); len(dev) != 1 || dev[0] != "cdn.example" || len(p.AllowDev) != 1 {
		t.Errorf("repo allow_dev %v, global %v", dev, p.AllowDev)
	}
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err == nil || !strings.Contains(err.Error(), "already allowed") {
		t.Errorf("second add: %v", err)
	}
	reg := deniedAllowCommand{host: "pypi.org", net: proxy.NetDev, root: root}
	if err := reg.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err == nil || !strings.Contains(err.Error(), "read-only registry proxy") {
		t.Errorf("registry host: %v", err)
	}
	img := deniedAllowCommand{host: "registry-1.docker.io", net: proxy.NetDev, root: root}
	if err := img.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err == nil || !strings.Contains(err.Error(), "read-only image route") {
		t.Errorf("image registry host: %v", err)
	}
	if b2, _ := os.ReadFile(path); string(b2) != want {
		t.Error("a refused add must not change policy.toml")
	}
	// A refusal without a terminal names the check with --repo.
	err = (deniedAllowCommand{host: "other.example", net: proxy.NetLLM, root: root}).run(c, testConsole(strings.NewReader("y\n"), false, &bytes.Buffer{}), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "emu policy check other.example --net llm --repo ") {
		t.Errorf("no terminal: %v", err)
	}
}

// In a linked worktree with no table of its own the host goes to the main checkout's table, so the worktree keeps
// reaching the main checkout's tasks (D-240); the question names that repo.
func TestDeniedAllowInAWorktreeWritesTheMainTable(t *testing.T) {
	base := resolvedTempDir(t)
	main, wt := filepath.Join(base, "app"), filepath.Join(base, "app-feat")
	for _, args := range [][]string{{"-C", base, "init", "-q", "-b", "main", main}, {"-C", main, "commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", main, "worktree", "add", "-q", "-b", "feat", wt}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := allowConfig(t)
	var out bytes.Buffer
	cmd := deniedAllowCommand{host: "cdn.example", net: proxy.NetDev, root: wt}
	if err := cmd.run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err != nil {
		t.Fatal(err)
	}
	if want := "of the [repo] table of " + main + " in "; !strings.Contains(out.String(), want) {
		t.Errorf("the question lacks %q: %q", want, out.String())
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if table, ok := p.RepoTable(wt); !ok || table != main {
		t.Errorf("the worktree's table is %q, %v, want %q", table, ok, main)
	}
	if _, dev := p.RepoAllow(wt); len(dev) != 1 || dev[0] != "cdn.example" {
		t.Errorf("the worktree's allow_dev is %v", dev)
	}
	if got := p.TaskRepo(context.Background(), repo.Path{Root: wt}); got.Root != main {
		t.Errorf("TaskRepo of the worktree = %q, want %q", got.Root, main)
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
	// --repo with --allow names the repo whose table gets the host (D-182); Exec resolves it.
	cmd, err = ParseCommand([]string{"denied", "--repo", "/r", "--allow", "x.example"})
	if err != nil || cmd != (deniedAllowCommand{host: "x.example", net: proxy.NetDev, repo: "/r"}) {
		t.Errorf("--allow --repo = %#v, %v", cmd, err)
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
		{"denied", "--allow", "a.example", "--session", "x"}, {"denied", "--allow", "a.example", "--repo"}} {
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
	if !strings.Contains(out.String(), "emu reload") || !strings.Contains(out.String(), "resets running sessions' open connections") {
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

// The global lists take a registry host, since they are the owner's choice, but emu says what it opens, before the
// question and also when --yes skips it.
func TestDeniedAllowWarnsOfAGlobalRegistryHost(t *testing.T) {
	for host, want := range map[proxy.Host]string{"registry.npmjs.org": "publish", "registry-1.docker.io": "push", "cdn.example": ""} {
		for _, yes := range []bool{false, true} {
			c := allowConfig(t)
			var out bytes.Buffer
			if err := (deniedAllowCommand{host: host, net: proxy.NetDev, yes: yes}).run(c, testConsole(strings.NewReader("y\n"), true, &out), &out); err != nil {
				t.Fatal(err)
			}
			warning, _, _ := strings.Cut(out.String(), "added "+string(host))
			if got := strings.Contains(warning, "warning:"); got != (want != "") || !strings.Contains(warning, want) {
				t.Errorf("%s (yes %v): %q; want a warning naming %q", host, yes, out.String(), want)
			}
			if b, _ := os.ReadFile(filepath.Join(c.ConfigDir, policy.PolicyFile)); !strings.Contains(string(b), string(host)) {
				t.Errorf("%s was not added: %q", host, b)
			}
		}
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

// Adding GitHub to a list says what it opens: the proxy sees the host of a tunnel, so a push passes too.
func TestAllowWordingNamesThePush(t *testing.T) {
	for _, table := range []string{"", "/r/app"} {
		for host, want := range map[proxy.Host]bool{"github.com": true, "cdn.example": false} {
			q, _, _ := deniedAllowCommand{host: host, net: proxy.NetDev}.wording("allow_dev", "policy.toml", table)
			if strings.Contains(q, "push there") != want {
				t.Errorf("%s in table %q: %q", host, table, q)
			}
		}
	}
}

// The shipped lists give no session of either profile a GitHub host.
func TestNoShippedListHoldsGitHub(t *testing.T) {
	c := allowConfig(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	c.Root = root
	p := &policy.Policy{}
	for _, host := range []string{"github.com", "codeload.github.com", "raw.githubusercontent.com"} {
		_, rows, err := policyCheckCommand{host: host}.rows(c, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Allowed {
				t.Errorf("%s: %s %s sessions reach it: %s", host, r.Profile, r.Tool, r.Detail)
			}
		}
	}
}
