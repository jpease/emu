package hostprofile

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// claudeProvider is the one domain claude reaches under the profile.
const claudeProvider = "api.anthropic.com"

// claudeBuiltin are the built-in tools claude keeps: reads only. Bash, Edit, Write, NotebookEdit and WebFetch are not
// among them, and WebSearch only with Options.Web.
var claudeBuiltin = []string{"Read", "Grep", "Glob"}

// claudeAsk puts a structured choice to the owner and reads and writes nothing. It is in --tools but not in
// permissions.allow: it needs no permission, and the answer is the owner's to give.
const claudeAsk = "AskUserQuestion"

// claudeDenied are the tools settings.json denies in addition to leaving them out of --tools.
var claudeDenied = []string{"Bash", "Edit", "Write", "NotebookEdit", "WebFetch"}

// ClaudeLoads are the entries of claude's configuration directory (~/.claude) that claude loads as instructions, commands or code in a later session. A
// session's HOME is watched for changes to the same ones (homewatch).
var ClaudeLoads = []string{"settings.json", "settings.local.json", "CLAUDE.md", "rules", "hooks", "plugins", "skills", "agents",
	"commands", "output-styles", "workflows", "agent-memory", "scripts", "statusline-script.sh"}

// claudeState adds to f claude's own state: the configuration directory the profile gives it (CLAUDE_CONFIG_DIR),
// writable except what a later session would load from it, its install, the login's keychain and its scratch
// directory (design section 12.1). Nothing of the owner's ~/.claude, ~/.claude.json or claude's caches is allowed.
func claudeState(f *srtFilesystem, e Env, config string) error {
	h := func(rel ...string) string { return filepath.Join(append([]string{e.Home}, rel...)...) }
	// claude's scratch directory: /private/tmp is unreadable to every profile, and claude needs its own entry there.
	scratch := "/private/tmp/claude-" + strconv.Itoa(e.UID)
	f.AllowRead = append(f.AllowRead, config, h(".local", "share", "claude"), h(".local", "bin", "claude"), h("Library", "Keychains"), scratch)
	f.AllowWrite = append(f.AllowWrite, config, scratch)
	// ClaudeLoads and each project's auto memory (projects/*/memory), which loads at session start.
	for _, n := range ClaudeLoads {
		f.DenyWrite = append(f.DenyWrite, filepath.Join(config, n))
	}
	return f.addPattern(&f.DenyWrite, filepath.Join(config, "projects"), filepath.Join("*", "memory"))
}

func claudeProfile(e Env, o Options) (Profile, error) {
	dir, run := e.Dir(Claude), e.RunDir(Claude)
	names, servers := mcpServers(e, o)

	tools := append(append([]string{}, claudeBuiltin...), claudeAsk)
	deny := append([]string{}, claudeDenied...)
	if o.Web {
		tools = append(tools, "WebSearch")
	} else {
		deny = append(deny, "WebSearch")
	}
	allow := slices.DeleteFunc(slices.Clone(tools), func(t string) bool { return t == claudeAsk })
	mcp := map[string]any{}
	for _, n := range names {
		allow = append(allow, "mcp__"+n)
		mcp[n] = servers[n]
	}
	settings := map[string]any{
		// Without defaultMode claude starts in auto mode, which approves calls the allow list does not name.
		"permissions":                map[string]any{"allow": allow, "deny": deny, "defaultMode": "default"},
		"disableAllHooks":            true,
		"enableAllProjectMcpServers": false,
	}

	config := filepath.Join(run, "home")
	s := srtBase(Claude, e, o, claudeProvider)
	if err := claudeState(&s.Filesystem, e, config); err != nil {
		return Profile{}, err
	}

	mcpPath, settingsPath, guidePath := filepath.Join(dir, "mcp.json"), filepath.Join(dir, "settings.json"), filepath.Join(dir, GuideName)
	return Profile{
		Files: []File{
			{Path: filepath.Join(dir, "srt.json"), Content: s.text(), Mode: 0o600},
			{Path: settingsPath, Content: jsonText(settings), Mode: 0o600},
			{Path: mcpPath, Content: jsonText(map[string]any{"mcpServers": mcp}), Mode: 0o600},
			{Path: guidePath, Content: Guide, Mode: 0o600},
			// Without it claude runs its first-run screens, whose connectivity check reaches a host the sandbox does
			// not allow (#543). The repo is not marked trusted: claude asks the owner once.
			{Path: filepath.Join(config, ".claude.json"), Content: "{\"hasCompletedOnboarding\": true}\n", Mode: 0o600, Seed: true},
		},
		// srt refuses to create a directory that a deny pattern lies beneath, so projects/, which holds the auto
		// memory pattern, is there before claude writes its first transcript in it.
		MkDirs: []string{filepath.Join(run, "tmp"), filepath.Join(config, "projects")},
		// The owner's arguments follow these, so a flag that takes a list (--mcp-config, --tools) never comes last:
		// claude would read a bare prompt as one more value of it.
		Argv: srtArgv(e, dir, e.ToolBin, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpPath,
			"--tools", strings.Join(tools, ","), "--settings", settingsPath, "--append-system-prompt-file", guidePath),
		Env: map[string]string{
			"TMPDIR":            filepath.Join(run, "tmp"),
			"CLAUDE_CONFIG_DIR": config,
			// claude names its keychain entry after CLAUDE_CONFIG_DIR unless this says otherwise; empty is the
			// default entry. Claude Code does not document it (anthropics/claude-code#79223).
			"CLAUDE_SECURESTORAGE_CONFIG_DIR":          e.ClaudeSecureStorage,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			"GIT_CONFIG_GLOBAL":                        "/dev/null",
			"GIT_CONFIG_NOSYSTEM":                      "1",
			"GIT_TERMINAL_PROMPT":                      "0",
		},
		Pass: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"},
		Limits: []string{
			"claude keeps the owner's login: it reads it from the login keychain, which the profile leaves readable",
		},
	}, nil
}
