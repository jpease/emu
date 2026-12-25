package hostprofile

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// ompProvider is the one domain omp reaches under the profile; --domain adds the provider of another model.
const ompProvider = "api.anthropic.com"

// ompBuiltin are the built-in tools omp keeps: reads only, and ask, which puts a structured choice to the owner and
// reads and writes nothing. omp adds the MCP tools of the servers it loads, and some
// tools of its own whatever --tools says, which ompConfig turns off: report_issue and goal (which lets the model keep
// itself working).
var ompBuiltin = []string{"read", "grep", "glob", "ask"}

// ompAgentWrite are what omp keeps in its agent directory and writes as it runs: its sessions, their blobs, the
// terminal sessions, and its SQLite stores with their -wal and -shm files (agent.db holds the login it refreshes,
// history.db the prompt history). The sandbox may write these and nothing else there, so what omp loads from the
// agent directory as configuration, instructions, rules or code (config.yml, AGENTS.md, SYSTEM.md, APPEND_SYSTEM.md,
// SYSTEM_TEMPLATE.md, instructions/, extensions/, the cache it runs local models from, and whatever a later omp adds)
// stays read-only without being named.
var ompAgentWrite = []string{"sessions", "blobs", "terminal-sessions", "*.db*"}

// ompConfig is the profile's omp settings: the bash tool off whatever --tools says, no web search unless the owner
// asked, MCP servers run inside the session's own process, under the sandbox, not in omp's shared daemon, which would
// run them outside it, and no MCP server but the profile's own: none from the repo (its .omp/mcp.json, .mcp.json,
// .codex/config.toml and the rest), and none another source defines under a name the profile does not have.
func ompConfig(e Env, o Options) string {
	web := "false"
	if o.Web {
		web = "true"
	}
	allowed := ompAllowed(o)
	for i, n := range allowed {
		allowed[i] = fmt.Sprintf("%q", n)
	}
	return "# emu lock-down profile for this repo (docs/design/host-tasks.md section 6.2). Edits are overwritten at the next launch.\n" +
		ownerOMP(e) +
		"bash:\n  enabled: false\n" +
		"dev:\n  autoqa: false\n" +
		"goal:\n  enabled: false\n" +
		"web_search:\n  enabled: " + web + "\n" +
		"mcp:\n  shared: false\n  enableProjectConfig: false\n  allowedServers: [" + strings.Join(allowed, ", ") + "]\n"
}

// ompAllowed are the names of the MCP servers omp may load under the profile: emu's, then the owner's.
func ompAllowed(o Options) []string { return append([]string{ServerName}, sortedKeys(o.MCP)...) }

func ompProfile(e Env, o Options) (Profile, error) {
	dir, run := e.Dir(OMP), e.RunDir(OMP)
	agent := filepath.Join(run, "agent")
	names, servers := mcpServers(e, o)

	mcp := map[string]any{}
	for _, n := range names {
		s := servers[n]
		mcp[n] = struct {
			Type string `json:"type"`
			MCPServer
		}{"stdio", s}
	}
	tools := append([]string{}, ompBuiltin...)
	if o.Web {
		tools = append(tools, "web_search")
	}

	s := srtBase(OMP, e, o, ompProvider)
	// The addon cache lives under dir, already readable and write-denied by srtBase.
	s.Filesystem.AllowRead = append(s.Filesystem.AllowRead, agent)
	for _, n := range ompAgentWrite {
		if err := s.Filesystem.addPattern(&s.Filesystem.AllowWrite, agent, n); err != nil {
			return Profile{}, err
		}
	}

	// The settings go to omp twice: as the agent directory's config.yml, omp's global layer, so nothing else is there,
	// and as a --config overlay in the profile directory, which the sandbox cannot write and which outranks the repo's
	// .omp/config.yml, the layer above the global one.
	overlay, cfg := filepath.Join(dir, "config.yml"), ompConfig(e, o)
	return Profile{
		Files: []File{
			{Path: filepath.Join(dir, "srt.json"), Content: s.text(), Mode: 0o600},
			{Path: overlay, Content: cfg, Mode: 0o600},
			{Path: filepath.Join(agent, "config.yml"), Content: cfg, Mode: 0o600},
			{Path: filepath.Join(agent, "mcp.json"), Content: jsonText(map[string]any{"mcpServers": mcp}), Mode: 0o600},
			{Path: filepath.Join(agent, "AGENTS.md"), Content: Guide, Mode: 0o600},
		},
		MkDirs: []string{filepath.Join(run, "tmp"), filepath.Join(run, "tmp", "daemon")},
		Argv: srtArgv(e, dir, e.ToolBin, "--config", overlay, "--no-lsp", "--no-extensions", "--no-skills", "--offline",
			"--tools", strings.Join(tools, ",")),
		Env: map[string]string{
			"PI_CODING_AGENT_DIR": agent,
			"PI_NATIVES_DIR":      filepath.Join(dir, "natives"),
			"TMPDIR":              filepath.Join(run, "tmp"),
			"OMP_DAEMON_DIR":      filepath.Join(run, "tmp", "daemon"),
			"GIT_CONFIG_GLOBAL":   "/dev/null",
			"GIT_CONFIG_NOSYSTEM": "1",
			"GIT_TERMINAL_PROMPT": "0",
		},
		Pass:   []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY"},
		Login:  ompLogin(e, o, dir, agent),
		Notes:  providerNote(e),
		Limits: []string{"omp reaches only " + ompProvider + " unless --domain names the host of another model's provider"},
	}, nil
}

var (
	ompSetupVersionRE = regexp.MustCompile(`^\d{1,4}$`)
	ompModelRE        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$`)
)

// OwnerOMPSettings reads the owner's own omp config.yml for the only two things the profile takes from it: setupVersion
// (omp's first-run setup is done, so the sandboxed omp does not start by asking for it again) and modelRoles.default,
// the default model. Each is returned only when it is a plain number or a model name of at most 64 safe characters; the
// rest of the owner's configuration (theme, tools, MCP servers, hooks) is not read.
func OwnerOMPSettings(text string) (setup, model string) {
	y := parseFlatYAML(text)
	if v := strings.Trim(y["setupVersion"], `"' `); ompSetupVersionRE.MatchString(v) {
		setup = v
	}
	if v := strings.Trim(y["modelRoles.default"], `"' `); ompModelRE.MatchString(v) {
		model = v
	}
	return setup, model
}

// ownerOMP is the config lines that carry OwnerOMPSettings into the profile's omp configuration.
func ownerOMP(e Env) string {
	s := ""
	if e.OMPSetupVersion != "" {
		s += "setupVersion: " + e.OMPSetupVersion + "\n"
	}
	if e.OMPDefaultModel != "" {
		s += "modelRoles:\n  default: " + e.OMPDefaultModel + "\n"
	}
	return s
}

// ompLogin is the profile's own omp login. emu can check only the Anthropic one, so a profile that may use another
// provider (--domain, or the owner's default model) is left to the owner.
func ompLogin(e Env, o Options, dir, agent string) *Login {
	l := &Login{
		Why:   "omp 19.8 encrypts stored logins with a macOS keychain key the sandbox cannot reach, so this one is stored unencrypted",
		Env:   []string{"OMP_AUTH_ENCRYPT=off", "PI_CODING_AGENT_DIR=" + agent},
		Run:   []string{e.ToolBin, "login"},
		Fresh: filepath.Join(agent, "*.db*"),
		Aside: filepath.Dir(agent), // on the same disk, and not writable by the sandbox
	}
	if len(o.Domains) == 0 && providerNote(e) == nil {
		l.Run = append(l.Run, "anthropic")
		l.Check = srtArgv(e, dir, e.ToolBin, "token", "anthropic")
		l.Missing = "No active credential found"
	}
	return l
}

// providerNote is a note when the owner's default model is not Anthropic's: the profile lets omp reach ompProvider only.
func providerNote(e Env) []string {
	if e.OMPDefaultModel == "" || strings.HasPrefix(e.OMPDefaultModel, "anthropic/") || !strings.Contains(e.OMPDefaultModel, "/") {
		return nil
	}
	return []string{"your omp default model is " + e.OMPDefaultModel + ", not an Anthropic model\n" +
		"  omp under the profile reaches only " + ompProvider + " until --domain names its provider's host\n" +
		sys.TryLine("emu host setup omp --domain HOST")}
}
