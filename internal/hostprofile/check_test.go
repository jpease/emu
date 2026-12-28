package hostprofile

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

// memFS is the disk Check reads in these tests: every file of the generated profiles, to be edited per case.
type memFS map[string]string

func (m memFS) read(path string) ([]byte, error) {
	if s, ok := m[path]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func profileFS(t *testing.T, o Options) (memFS, map[Tool]Env) {
	t.Helper()
	m := memFS{}
	envs := map[Tool]Env{}
	for _, tool := range Tools() {
		e := envFor(tool)
		envs[tool] = e
		p, err := Generate(tool, e, o)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Files {
			m[f.Path] = f.Content
		}
	}
	return m, envs
}

func check(t *testing.T, m memFS, envs map[Tool]Env, procs []Proc, codexConfigs ...string) Report {
	t.Helper()
	return Check(Input{Envs: envs, Read: m.read, Procs: procs, Repo: testEnv().Repo, CodexConfigs: codexConfigs})
}

// findings are the messages of a tool's report at or above the level.
func findings(r Report, tool Tool, min Level) []string {
	var out []string
	for _, tr := range r.Tools {
		if tr.Tool != tool {
			continue
		}
		for _, f := range tr.Findings {
			if f.Level >= min {
				out = append(out, f.Level.String()+" "+f.Msg)
			}
		}
	}
	return out
}

func wantFinding(t *testing.T, r Report, tool Tool, min Level, substr string) {
	t.Helper()
	for _, f := range findings(r, tool, min) {
		if strings.Contains(f, substr) {
			return
		}
	}
	var b strings.Builder
	r.Write(&b)
	t.Errorf("%s: no finding with %q at level >= %v:\n%s", tool, substr, min, b.String())
}

func TestCheckCleanProfile(t *testing.T) {
	m, envs := profileFS(t, Options{})
	r := check(t, m, envs, nil)
	if r.Fails() != 0 {
		t.Errorf("clean profiles fail: %v", findings(r, Claude, Warn))
	}
	for _, tr := range r.Tools {
		if !tr.SetUp || len(tr.Limits) < 5 {
			t.Errorf("%s: set up %v, limits %v", tr.Tool, tr.SetUp, tr.Limits)
		}
		wantFinding(t, r, tr.Tool, Info, "ok   the repo's git data is unreadable: /home/u/src/app/.git")
	}
}

func TestCheckNotSetUpIsReportedNotFailed(t *testing.T) {
	_, envs := profileFS(t, Options{})
	r := check(t, memFS{}, envs, nil)
	if r.Fails() != 0 {
		t.Errorf("a tool with no profile fails: %v", findings(r, Claude, Warn))
	}
	wantFinding(t, r, Claude, Warn, "\n  try: emu host setup claude")
}

// Each way a profile file can give back the shell, a write, the web or another MCP server is named for what it gives
// back, not only reported as a difference.
func TestCheckFlagsWhatADriftedFileGivesBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool Tool
		file string // under the profile dir; "!" prefix: under the run dir
		edit func(string) string
		want string
	}{
		{"claude allows Bash", Claude, "settings.json", func(s string) string {
			return strings.Replace(s, `"mcp__emu-tasks"`, `"mcp__emu-tasks", "Bash(git *)"`, 1)
		}, `shell re-enabled: permissions.allow has "Bash(git *)"`},
		{"claude allows Write", Claude, "settings.json", func(s string) string { return strings.Replace(s, `"Read"`, `"Write", "Read"`, 1) }, `a file-writing tool is back`},
		{"claude allows WebFetch", Claude, "settings.json", func(s string) string { return strings.Replace(s, `"Read"`, `"WebFetch", "Read"`, 1) }, `a web tool is back`},
		{"claude loses the Bash deny", Claude, "settings.json", func(s string) string { return strings.Replace(s, `"Bash",`, ``, 1) }, `the deny rule for "Bash" is gone`},
		{"claude bypasses permissions", Claude, "settings.json", func(s string) string {
			return strings.Replace(s, `"permissions": {`, `"permissions": {"defaultMode": "bypassPermissions",`, 1)
		}, `permission checks are loosened`},
		{"claude gets a hook", Claude, "settings.json", func(s string) string {
			return strings.Replace(s, `"disableAllHooks": true,`, `"hooks": {"SessionStart": []}, "disableAllHooks": true,`, 1)
		}, `hooks are configured`},
		{"claude gets another MCP server", Claude, "mcp.json", func(s string) string {
			return strings.Replace(s, `"mcpServers": {`, `"mcpServers": {"docker": {"command": "docker"},`, 1)
		}, `MCP server "docker" is not in the profile`},
		{"srt may write emu's state", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"allowWrite": [`, `"allowWrite": [
      "/home/u/.local/state/emu",`, 1)
		}, `filesystem.allowWrite adds /home/u/.local/state/emu`},
		{"srt reaches another host", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"api.anthropic.com"`, `"api.anthropic.com", "evil.example.com"`, 1)
		}, `network.allowedDomains adds evil.example.com`},
		{"srt reads the home directory", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"allowRead": [`, `"allowRead": [
      "/home/u",`, 1)
		}, `filesystem.allowRead adds /home/u`},
		{"srt forgets an untracked file", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"/home/u/src/app/notes.txt"`, `"/home/u/src/app/other.txt"`, 1)
		}, `filesystem.denyRead lacks /home/u/src/app/notes.txt`},
		{"srt lets the tool read .git", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"/home/u/src/app/.git"`, `"/home/u/src/app/.gitx"`, 1)
		}, `filesystem.denyRead lacks /home/u/src/app/.git`},
		{"srt stops denying writes to emu's state", Claude, "srt.json", func(s string) string {
			i := strings.Index(s, `"denyWrite"`)
			return s[:i] + strings.Replace(s[i:], `"/home/u/.local/state/emu"`, `"/nowhere"`, 1)
		}, `filesystem.denyWrite lacks /home/u/.local/state/emu`},
		{"srt reaches the Docker socket", Claude, "srt.json", func(s string) string {
			return strings.Replace(s, `"allowUnixSockets": [`, `"allowUnixSockets": [
      "/var/run/docker.sock",`, 1)
		}, `network.allowUnixSockets adds /var/run/docker.sock`},
		{"codex shell tool back", Codex, "!home/config.toml", func(s string) string { return strings.Replace(s, "shell_tool = false", "shell_tool = true", 1) }, `shell re-enabled: features.shell_tool is not false`},
		{"codex shell tool unset", Codex, "!home/config.toml", func(s string) string { return strings.Replace(s, "shell_tool = false\n", "", 1) }, `shell re-enabled: features.shell_tool is not false`},
		{"codex web search live", Codex, "!home/config.toml", func(s string) string {
			return strings.Replace(s, `web_search = "disabled"`, `web_search = "live"`, 1)
		}, `a web tool is back: web_search is "live"`},
		{"codex another MCP server", Codex, "!home/config.toml", func(s string) string {
			return s + "\n[mcp_servers.MCP_DOCKER]\ncommand = \"docker\"\n"
		}, `MCP servers MCP_DOCKER are not in the profile`},
		{"codex MCP server and network", Codex, "!home/config.toml", func(s string) string {
			return s + "\n[mcp_servers.MCP_DOCKER]\ncommand = \"docker\"\n\n[sandbox_workspace_write]\nnetwork_access = true\n"
		}, `MCP servers or hooks run outside codex's own sandbox, whose network is on`},
		{"codex gets hooks", Codex, "!home/hooks.json", func(string) string { return `{"hooks": {"SessionStart": [{"hooks": []}]}}` }, `hooks are configured`},
		{"omp bash back", OMP, "!agent/config.yml", func(s string) string { return strings.Replace(s, "enabled: false", "enabled: true", 1) }, `shell re-enabled: bash.enabled is not false`},
		{"omp report_issue back", OMP, "!agent/config.yml", func(s string) string { return strings.Replace(s, "autoqa: false", "autoqa: true", 1) }, `report_issue tool is back: dev.autoqa is not false`},
		{"omp goal back", OMP, "!agent/config.yml", func(s string) string {
			return strings.Replace(s, "goal:\n  enabled: false\n", "", 1)
		}, `goal tool is back: goal.enabled is not false`},
		{"omp shared MCP daemon", OMP, "!agent/config.yml", func(s string) string { return strings.Replace(s, "shared: false", "shared: true", 1) }, `mcp.shared is not false`},
		{"omp web search", OMP, "!agent/config.yml", func(s string) string {
			return strings.Replace(s, "web_search:\n  enabled: false", "web_search:\n  enabled: true", 1)
		}, `a web tool is back: web_search.enabled is true`},
		{"omp overlay lets the repo's MCP servers in", OMP, "config.yml", func(s string) string {
			return strings.Replace(s, "enableProjectConfig: false", "enableProjectConfig: true", 1)
		}, `mcp.enableProjectConfig is not false`},
		{"omp overlay allows every MCP server", OMP, "config.yml", func(s string) string {
			return strings.Replace(s, `allowedServers: ["emu-tasks"]`, `allowedServers: []`, 1)
		}, `mcp.allowedServers is empty or missing`},
		{"omp overlay allows another MCP server", OMP, "config.yml", func(s string) string {
			return strings.Replace(s, `allowedServers: ["emu-tasks"]`, `allowedServers: ["emu-tasks", "semgrep"]`, 1)
		}, `MCP server "semgrep" is not in the profile: mcp.allowedServers names it`},
		{"omp overlay shares the MCP daemon", OMP, "config.yml", func(s string) string { return strings.Replace(s, "shared: false", "shared: true", 1) }, `mcp.shared is not false`},
		{"omp another MCP server", OMP, "!agent/mcp.json", func(s string) string {
			return strings.Replace(s, `"mcpServers": {`, `"mcpServers": {"x": {"type": "stdio", "command": "/bin/x"},`, 1)
		}, `MCP server "x" is not in the profile`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, envs := profileFS(t, Options{})
			path := ""
			if strings.HasPrefix(tc.file, "!") {
				path = envs[tc.tool].RunDir(tc.tool) + "/" + strings.TrimPrefix(tc.file, "!")
			} else {
				path = envs[tc.tool].Dir(tc.tool) + "/" + tc.file
			}
			old, ok := m[path]
			if !ok {
				t.Fatalf("no generated file %s", path)
			}
			m[path] = tc.edit(old)
			if m[path] == old {
				t.Fatal("the edit changed nothing")
			}
			r := check(t, m, envs, nil)
			if r.Fails() == 0 {
				t.Fatal("check passed")
			}
			wantFinding(t, r, tc.tool, Fail, tc.want)
			wantFinding(t, r, tc.tool, Fix, "`emu lead")
		})
	}
}

func TestCheckMissingFileAndMissingTools(t *testing.T) {
	m, envs := profileFS(t, Options{})
	delete(m, envs[Claude].Dir(Claude)+"/settings.json")
	r := check(t, m, envs, nil)
	wantFinding(t, r, Claude, Fail, "settings.json: missing")

	m, envs = profileFS(t, Options{})
	e := envs[OMP]
	e.SRT = ""
	envs[OMP] = e
	wantFinding(t, check(t, m, envs, nil), OMP, Fail, "srt is not on PATH")
	e.SRT, e.SRTProblem = "/x/srt", "srt 0.0.60 is older than the 0.0.79 emu's settings need"
	envs[OMP] = e
	wantFinding(t, check(t, m, envs, nil), OMP, Fail, "older than the 0.0.79")
	e.SRTProblem, e.ToolBin = "", ""
	envs[OMP] = e
	wantFinding(t, check(t, m, envs, nil), OMP, Fail, "omp is not on PATH")
}

func TestCheckHonoursOptions(t *testing.T) {
	o := Options{Web: true, MCP: map[string]MCPServer{"notes": {Command: "/opt/n/bin/notes"}}}
	m, envs := profileFS(t, o)
	if r := check(t, m, envs, nil); r.Fails() != 0 {
		t.Errorf("a profile with options fails: %v", findings(r, Claude, Warn))
	}
	// The same files are drift for a profile saved without the options.
	for _, tool := range Tools() {
		m[envs[tool].Dir(tool)+"/options.json"] = jsonText(Options{})
	}
	r := check(t, m, envs, nil)
	if r.Fails() == 0 {
		t.Error("options removed, files kept: check passed")
	}
}

func proc(pid, ppid int, cwd string, args ...string) Proc {
	return Proc{PID: pid, PPID: ppid, Args: args, Cwd: cwd}
}

// A tool running in the repo that was not started under srt fails the check, a tool under the profile's srt does
// not, and one under another srt settings file does.
func TestCheckProcesses(t *testing.T) {
	m, envs := profileFS(t, Options{})
	e := envs[Claude]
	repo := e.Repo
	srtJSON := e.Dir(Claude) + "/srt.json"
	node := proc(100, 1, "", "node", "/opt/node/bin/srt", "--settings", srtJSON, "--", "/home/u/.local/bin/claude")
	for _, tc := range []struct {
		name  string
		procs []Proc
		fail  string
		clean bool
	}{
		{"unconfined", []Proc{proc(10, 1, repo, "/home/u/.local/bin/claude")}, "claude (pid 10) runs in this repo outside srt", false},
		{"unconfined in a subdirectory", []Proc{proc(10, 1, repo+"/src", "claude", "-p", "x")}, "outside srt", false},
		{"under the profile", []Proc{node, proc(101, 100, repo, "/home/u/.local/bin/claude")}, "", true},
		{"under other settings", []Proc{
			proc(100, 1, "", "node", "/opt/node/bin/srt", "--settings", "/tmp/mine.json", "--", "claude"),
			proc(101, 100, repo, "claude")}, "under srt with settings /tmp/mine.json, not the profile's", false},
		{"under srt without settings", []Proc{
			proc(100, 1, "", "srt", "--", "claude"), proc(101, 100, repo, "claude")}, "settings (none given)", false},
		{"another directory is not this repo's", []Proc{proc(10, 1, "/home/u/other", "claude")}, "", true},
		{"its helper under an unconfined tool is not a second report", []Proc{
			proc(10, 1, repo, "claude"), proc(11, 10, repo, "claude", "--chrome-native-host")}, "pid 10", false},
		{"directory unknown", []Proc{proc(10, 1, "", "claude")}, "", false},
		{"another tool is not this one", []Proc{proc(10, 1, repo, "vim", "claude.txt")}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := check(t, m, envs, tc.procs)
			fails := findings(r, Claude, Fail)
			if tc.clean && len(fails) != 0 {
				t.Errorf("unexpected failures: %v", fails)
			}
			if tc.fail != "" {
				wantFinding(t, r, Claude, Warn, tc.fail)
			}
			if tc.name == "its helper under an unconfined tool is not a second report" {
				n := 0
				for _, f := range fails {
					if strings.Contains(f, "outside srt") {
						n++
					}
				}
				if n != 1 {
					t.Errorf("%d reports for one tool: %v", n, fails)
				}
			}
		})
	}
	// A process list that could not be read is said, and fails nothing.
	r := Check(Input{Envs: envs, Read: m.read, ProcsErr: os.ErrPermission, Repo: repo})
	wantFinding(t, r, Claude, Warn, "could not list processes")
	if r.Fails() != 0 {
		t.Error("an unreadable process list fails the check")
	}
}

// ps joins the arguments with spaces, so a settings path that holds spaces arrives split; only the whole path, ending
// where the next option or srt's "--" begins, is the profile's.
func TestRunsSettings(t *testing.T) {
	const path = "/x/My  State/srt.json"
	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		{"srt --settings " + path + " -- claude", true},
		{"srt -s " + path + " -- claude", true},
		{"srt --settings=" + path + " -- claude", true},
		{"srt --settings /x/My -- claude", false},
		{"srt --settings " + path + " extra -- claude", false},
		{"srt --settings " + path + "x -- claude", false},
		{"srt -- claude --settings " + path, false},
		{"srt -- claude", false},
	} {
		if got := runsSettings(ParsePS("10 1 " + tc.cmd)[0].Args, path); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

// A lead confined by a profile under a state directory with a space passes.
func TestCheckProcessesWithASpaceInTheStateDir(t *testing.T) {
	e := envFor(Claude)
	e.StateDir = "/home/u/My State/emu"
	p, err := Generate(Claude, e, Options{})
	if err != nil {
		t.Fatal(err)
	}
	m := memFS{}
	for _, f := range p.Files {
		m[f.Path] = f.Content
	}
	procs := ParsePS("100 1 node /opt/node/bin/srt --settings " + p.SRTPath() + " -- /home/u/.local/bin/claude\n" +
		"101 100 /home/u/.local/bin/claude\n")
	procs[1].Cwd = e.Repo
	r := check(t, m, map[Tool]Env{Claude: e}, procs)
	wantFinding(t, r, Claude, Info, "claude (pid 101) runs in this repo under the profile's srt settings")
	if f := findings(r, Claude, Fail); len(f) != 0 {
		t.Errorf("unexpected failures: %v", f)
	}
}

// The pattern in the owner's own codex configuration: MCP servers and hooks, which run outside
// codex's own sandbox, next to a sandbox whose network is on.
func TestCheckCodexConfigPattern(t *testing.T) {
	m, envs := profileFS(t, Options{})
	m["/home/u/.codex/config.toml"] = `
model = "x"
[sandbox_workspace_write]
network_access = true
[mcp_servers.MCP_DOCKER]
command = "docker"
args = ["mcp", "gateway", "run"]
[mcp_servers.playwright]
command = "npx"
`
	m["/home/u/src/app/.codex/config.toml"] = "[mcp_servers.x]\ncommand = \"x\"\n"
	r := check(t, m, envs, nil, "/home/u/.codex/config.toml", "/home/u/src/app/.codex/config.toml", "/nowhere/config.toml")
	wantFinding(t, r, Codex, Warn, "/home/u/.codex/config.toml: MCP servers or hooks run outside codex's own sandbox, whose network is on: the MCP servers MCP_DOCKER, playwright")
	wantFinding(t, r, Codex, Info, "/home/u/src/app/.codex/config.toml: the MCP servers x run outside codex's own sandbox")
	if f := findings(r, Codex, Fail); len(f) != 0 {
		t.Errorf("a config the codex profile does not load fails codex's check: %v", f)
	}
	for _, f := range findings(r, Codex, Info) {
		if strings.Contains(f, "nowhere") {
			t.Errorf("a missing config is reported: %s", f)
		}
	}
	// Hooks alone, with the network on, are the same pattern.
	m["/home/u/.codex/config.toml"] = "[sandbox_workspace_write]\nnetwork_access = true\n[hooks]\nsession_start = \"x\"\n"
	wantFinding(t, check(t, m, envs, nil, "/home/u/.codex/config.toml"), Codex, Warn, "its hooks")
	// Network off: nothing to warn about.
	m["/home/u/.codex/config.toml"] = "[mcp_servers.x]\ncommand = \"x\"\n"
	for _, f := range findings(check(t, m, envs, nil, "/home/u/.codex/config.toml"), Codex, Warn) {
		t.Errorf("warning without the network on: %s", f)
	}
}

// omp reads MCP servers from the repo's own files; check warns of each one that declares a server, named with its
// servers, while omp has a profile.
func TestCheckOMPProjectMCPSources(t *testing.T) {
	m, envs := profileFS(t, Options{})
	repo := envs[OMP].Repo
	m[repo+"/.mcp.json"] = `{"mcpServers": {"semgrep": {"command": "semgrep", "args": ["mcp"]}}}`
	m[repo+"/.codex/config.toml"] = "model = \"x\"\n[mcp_servers.lsp]\ncommand = \"mcp-language-server\"\n[mcp_servers.docs]\ncommand = \"d\"\n"
	m[repo+"/.claude/mcp.json"] = `{"mcpServers": `
	m[repo+"/.omp/mcp.json"] = `{"mcpServers": {}}`
	m[repo+"/opencode.json"] = `{"theme": "x"}`
	r := check(t, m, envs, nil)
	wantFinding(t, r, OMP, Warn, ".mcp.json (semgrep); .claude/mcp.json (not parsed")
	wantFinding(t, r, OMP, Warn, ".codex/config.toml (docs, lsp)")
	if f := findings(r, OMP, Fail); len(f) != 0 {
		t.Errorf("a repo MCP source fails the check: %v", f)
	}
	for _, f := range findings(r, OMP, Warn) {
		if strings.Contains(f, ".omp/mcp.json") || strings.Contains(f, "opencode.json") {
			t.Errorf("a source with no server is named: %s", f)
		}
	}
	if n := len(findings(r, Claude, Fail)) + len(findings(r, Codex, Fail)); n != 0 {
		t.Errorf("the repo's MCP sources fail another tool's check: %d", n)
	}
	// Without an omp profile omp is not launched by emu, and the repo's files are its own business.
	delete(m, envs[OMP].Dir(OMP)+"/options.json")
	for _, f := range findings(check(t, m, envs, nil), OMP, Warn) {
		if strings.Contains(f, "MCP servers omp loads") {
			t.Errorf("no omp profile, yet: %v", f)
		}
	}
}

func TestReportWritesLimitsForEveryTool(t *testing.T) {
	m, envs := profileFS(t, Options{})
	var b strings.Builder
	check(t, m, envs, nil).Write(&b)
	out := b.String()
	for _, want := range []string{
		"the provider", "server-side web search", "a tool started without `emu lead`",
		"the login keychain", "srt's weaker network isolation", "codex's own sandbox", "apply_patch", "omp's agent directory",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report never says %q:\n%s", want, out)
		}
	}
}

func TestParsePSAndLsof(t *testing.T) {
	ps := "  101     1 /usr/bin/foo --bar\n  202   101 node /opt/bin/srt --settings /x/srt.json -- claude\nbad line\n  303   202 claude -p hi\n"
	procs := ParsePS(ps)
	if len(procs) != 3 || procs[1].PID != 202 || procs[1].PPID != 101 || settingsOf(procs[1].Args) != "/x/srt.json" || !isSRT(procs[1].Args) {
		t.Errorf("ParsePS = %+v", procs)
	}
	if !IsHostTool(procs[2]) || IsHostTool(procs[0]) {
		t.Error("IsHostTool")
	}
	cwd := ParseLsofCwd("p303\nfcwd\nn/home/u/src/app\np404\nfcwd\nn/tmp\n")
	if cwd[303] != "/home/u/src/app" || cwd[404] != "/tmp" || len(cwd) != 2 {
		t.Errorf("ParseLsofCwd = %v", cwd)
	}
}
