package hostprofile

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// codexProvider is the one domain codex reaches under the profile.
const codexProvider = "chatgpt.com"

// codexOff are the features the profile turns off: the shell tool, its unified variant, and the tools that act on the
// machine or reach beyond the repo. Without the shell tool codex has no file tool either; it can only call emu's.
var codexOff = []string{"shell_tool", "unified_exec", "apps", "browser_use", "browser_use_external", "computer_use", "plugins", "hooks",
	"memories", "view_image", "image_generation", "daemon_auto_start"}

// codexHomeWrite are what codex keeps in CODEX_HOME and writes as it runs: its sessions and their index, the prompt
// history, its log directory, its SQLite stores with their -wal and -shm files (state, logs, goals and the rest, the
// schema version in each name), the login it refreshes (auth.json and its locks), its installation id, its model and
// version caches, and tmp, where it links apply_patch for the run. The sandbox may write these and nothing else
// there, so what codex loads from its home as configuration, instructions, rules or code (config.toml and the
// profile-name.config.toml files, hooks.json, AGENTS.md, AGENTS.override.md, skills/, rules/, the plugins it unpacks
// in .tmp/, and whatever a later codex adds) stays read-only without being named.
var codexHomeWrite = []string{"sessions", "archived_sessions", "session_index.jsonl*", "history.jsonl*", "log", "*.sqlite*", "auth.json*",
	"auth.lock", "installation_id", "models_cache.json", "version.json", "tmp"}

// tomlQuote is s as a TOML basic string.
func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlList(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = tomlQuote(s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// codexConfig is the config.toml of the profile's CODEX_HOME. codex's own sandbox cannot run inside srt
// ("sandbox_apply: Operation not permitted"), so codex runs with danger-full-access: srt is the boundary, and the
// shell tool that sandbox mode would have confined is off.
func codexConfig(e Env, o Options) string {
	var b strings.Builder
	b.WriteString("# emu lock-down profile for this repo (docs/design/host-tasks.md section 6.2). Edits are overwritten at the next launch.\n")
	b.WriteString("sandbox_mode = \"danger-full-access\"\n")
	b.WriteString("approval_policy = \"never\"\n")
	if o.Web {
		b.WriteString("web_search = \"live\"\n")
	} else {
		b.WriteString("web_search = \"disabled\"\n")
	}
	b.WriteString("\n[features]\n")
	for _, f := range codexOff {
		fmt.Fprintf(&b, "%s = false\n", f)
	}
	fmt.Fprintf(&b, "\n[projects.%s]\ntrust_level = \"untrusted\"\n", tomlQuote(e.Repo))
	names, servers := mcpServers(e, o)
	for _, n := range names {
		s := servers[n]
		fmt.Fprintf(&b, "\n[mcp_servers.%s]\ncommand = %s\n", n, tomlQuote(s.Command))
		if len(s.Args) > 0 {
			fmt.Fprintf(&b, "args = %s\n", tomlList(s.Args))
		}
		b.WriteString("default_tools_approval_mode = \"approve\"\n")
		if len(s.Env) > 0 {
			fmt.Fprintf(&b, "\n[mcp_servers.%s.env]\n", n)
			keys := make([]string, 0, len(s.Env))
			for k := range s.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "%s = %s\n", tomlQuote(k), tomlQuote(s.Env[k]))
			}
		}
	}
	return b.String()
}

func codexProfile(e Env, o Options) (Profile, error) {
	dir, run := e.Dir(Codex), e.RunDir(Codex)
	home := filepath.Join(run, "home")

	s := srtBase(Codex, e, o, codexProvider)
	s.EnableWeakerNetworkIsolation = true
	s.Filesystem.AllowRead = append(s.Filesystem.AllowRead, home)
	for _, n := range codexHomeWrite {
		if err := s.Filesystem.addPattern(&s.Filesystem.AllowWrite, home, n); err != nil {
			return Profile{}, err
		}
	}

	return Profile{
		Files: []File{
			{Path: filepath.Join(dir, "srt.json"), Content: s.text(), Mode: 0o600},
			{Path: filepath.Join(home, "config.toml"), Content: codexConfig(e, o), Mode: 0o600},
			{Path: filepath.Join(home, "hooks.json"), Content: "{\"hooks\": {}}\n", Mode: 0o600},
			{Path: filepath.Join(home, "AGENTS.md"), Content: Guide, Mode: 0o600},
		},
		MkDirs: []string{filepath.Join(run, "tmp")},
		Argv:   srtArgv(e, dir, e.ToolBin, "--no-daemon"),
		Env: map[string]string{
			"CODEX_HOME":          home,
			"TMPDIR":              filepath.Join(run, "tmp"),
			"GIT_CONFIG_GLOBAL":   "/dev/null",
			"GIT_CONFIG_NOSYSTEM": "1",
			"GIT_TERMINAL_PROMPT": "0",
		},
		Pass: []string{"OPENAI_API_KEY", "CODEX_API_KEY"},
		Login: &Login{
			Why:     "emu does not copy your ~/.codex/auth.json: two copies of a rotating login can sign each other out",
			Env:     []string{"CODEX_HOME=" + home},
			Run:     []string{e.ToolBin, "login"},
			Check:   srtArgv(e, dir, e.ToolBin, "login", "status"),
			Missing: "Not logged in",
			KeyVars: []string{"OPENAI_API_KEY", "CODEX_API_KEY"},
		},
		Limits: []string{"codex has no file tool without its shell tool, so under the profile it reads no files; its only tools are emu's"},
	}, nil
}
