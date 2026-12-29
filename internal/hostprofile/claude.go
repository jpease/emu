package hostprofile

import (
	"os"
	"path/filepath"
	"regexp"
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

// ClaudeLoads are the entries of ~/.claude that claude loads as instructions, commands or code in a later session. A
// session's HOME is watched for changes to the same ones (homewatch).
var ClaudeLoads = []string{"settings.json", "settings.local.json", "CLAUDE.md", "rules", "hooks", "plugins", "skills", "agents",
	"commands", "output-styles", "workflows", "agent-memory", "scripts", "statusline-script.sh"}

// claudeStateDirs are the directories of claude's own state under the home directory, which the profile writes.
func claudeStateDirs(home string) []string {
	return []string{filepath.Join(home, ".claude"), filepath.Join(home, ".cache", "claude"),
		filepath.Join(home, "Library", "Caches", "claude-cli-nodejs")}
}

// holdsAny reports whether dir is one of paths or holds one.
func holdsAny(dir string, paths []string) bool {
	under := strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator)
	return slices.ContainsFunc(paths, func(p string) bool { return p == dir || strings.HasPrefix(p, under) })
}

// claudeState adds to f claude's own state under the home directory: its configuration, caches and the login's
// keychain, which are the allowances claude needed to start under srt (design section 12.1), and what stays out of its
// reach. The names under ~/.claude are the ones Claude Code's documentation of that directory gives.
func claudeState(f *srtFilesystem, e Env) error {
	h := func(rel ...string) string { return filepath.Join(append([]string{e.Home}, rel...)...) }
	// claude's scratch directory: /private/tmp is unreadable to every profile, and claude needs its own entry there.
	scratch := "/private/tmp/claude-" + strconv.Itoa(e.UID)
	f.AllowRead = append(f.AllowRead, h(".claude"), h(".local", "share", "claude"), h(".local", "bin", "claude"), h(".cache", "claude"),
		h("Library", "Caches", "claude-cli-nodejs"), h("Library", "Keychains"), scratch)
	f.AllowWrite = append(append(f.AllowWrite, claudeStateDirs(e.Home)...), scratch)
	// What claude keeps about the owner's other work and sessions, and the owner's own settings (which can hold tokens,
	// and which claude does not load under the profile), are not for the agent to read. todos, ide and statsig are on
	// homeseed's never-seeded list too.
	for _, n := range []string{"projects", "history.jsonl", "sessions", "paste-cache", "shell-snapshots", "session-env", "backups", "debug", "jobs",
		"todos", "ide", "statsig", "logs", "file-history", "plans", "tasks", "uploads", "image-cache", "feedback", "feedback-bundles", "usage-data",
		"agent-memory", "settings.json", "settings.local.json", ".credentials.json"} {
		f.DenyRead = append(f.DenyRead, h(".claude", n))
	}
	// What claude loads in a later session is not for it to change: the owner's unconfined sessions load the same
	// ~/.claude. That is ClaudeLoads, the files CLAUDE.md imports, and each project's auto memory (projects/*/memory),
	// which loads at session start.
	for _, n := range ClaudeLoads {
		f.DenyWrite = append(f.DenyWrite, h(".claude", n))
	}
	// An import that holds a path the profile writes is left writable: prose such as "use @/ for imports" names one.
	for _, p := range e.ClaudeImports {
		if !holdsAny(p, f.AllowWrite) {
			f.DenyWrite = append(f.DenyWrite, p)
		}
	}
	return f.addPattern(&f.DenyWrite, h(".claude", "projects"), filepath.Join("*", "memory"))
}

// claudeImportDepth is how many hops of @path imports Claude Code follows from a CLAUDE.md.
const claudeImportDepth = 5

// claudeImport is an @path import in a CLAUDE.md: an @ at the start of a line or after white space, then the path, in
// which "\ " is a space.
var claudeImport = regexp.MustCompile(`(?:^|\s)@((?:\\ |\S)+)`)

// ClaudeImports lists the files ~/.claude/CLAUDE.md imports with @path, and the files those import, to the depth
// Claude Code follows. Every claude session loads them with CLAUDE.md, the owner's unconfined ones included, so the
// profile write-denies them as it does CLAUDE.md. The list errs towards more: every @word counts, inside code too, as
// written and without a #fragment or trailing punctuation, and a relative one against the importing file's directory
// both as written and as resolved. A file that is not there is listed, so the sandbox cannot create it; a symbolic
// link is listed with where it leads, and a path with symbolic links in its directories as resolved too, because srt
// applies a rule where the path really is. Only a regular file is read for further imports. What the imports are is
// read at each launch, so an import added later is not covered until the next one. A directory that holds claude's own
// state, such as /, is left out.
func ClaudeImports(home string) []string {
	var out []string
	read := map[string]bool{}
	var walk func(file string, depth int)
	walk = func(file string, depth int) {
		if depth >= claudeImportDepth || read[file] {
			return
		}
		read[file] = true
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			return
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return
		}
		dirs := []string{filepath.Dir(file)}
		if r, err := filepath.EvalSymlinks(file); err == nil && filepath.Dir(r) != dirs[0] {
			dirs = append(dirs, filepath.Dir(r))
		}
		for _, m := range claudeImport.FindAllStringSubmatch(string(text), -1) {
			for _, p := range claudeImportPaths(m[1], home, dirs) {
				out = append(out, withLinks(p, 8)...)
				walk(p, depth+1)
			}
		}
	}
	walk(filepath.Join(home, ".claude", "CLAUDE.md"), 0)
	var state []string
	for _, d := range claudeStateDirs(home) {
		state = append(state, withLinks(d, 8)...)
	}
	return uniqSorted(slices.DeleteFunc(out, func(p string) bool { return holdsAny(p, state) }))
}

// claudeImportPaths are the absolute paths an @path import may name: as written, without a #fragment, and without
// trailing punctuation; ~/ is the home directory, and a relative path is taken against each of dirs.
func claudeImportPaths(spec, home string, dirs []string) []string {
	spec = strings.ReplaceAll(spec, `\ `, " ")
	specs := []string{spec}
	if s, _, ok := strings.Cut(spec, "#"); ok {
		specs = append(specs, s)
	}
	for _, s := range slices.Clone(specs) {
		specs = append(specs, strings.TrimRight(s, ".,;:!?)]}>'\"`"))
	}
	var out []string
	for _, s := range specs {
		switch {
		case s == "" || s == "~":
		case strings.HasPrefix(s, "~/"):
			out = append(out, filepath.Join(home, s[2:]))
		case filepath.IsAbs(s):
			out = append(out, filepath.Clean(s))
		default:
			for _, d := range dirs {
				out = append(out, filepath.Join(d, s))
			}
		}
	}
	return uniqSorted(out)
}

// withLinks is p, p with the symbolic links in the part of it that exists resolved, and, while hops last, the same for
// where p leads when it is itself a symbolic link, one that leads nowhere included.
func withLinks(p string, hops int) []string {
	out := []string{p}
	rest := ""
	for d := p; ; d = filepath.Dir(d) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			out = append(out, filepath.Join(r, rest))
			break
		}
		if d == filepath.Dir(d) {
			break
		}
		rest = filepath.Join(filepath.Base(d), rest)
	}
	if t, err := os.Readlink(p); err == nil && hops > 0 {
		if !filepath.IsAbs(t) {
			t = filepath.Join(filepath.Dir(p), t)
		}
		out = append(out, withLinks(filepath.Clean(t), hops-1)...)
	}
	return out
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
		"permissions":                map[string]any{"allow": allow, "deny": deny},
		"disableAllHooks":            true,
		"enableAllProjectMcpServers": false,
	}

	s := srtBase(Claude, e, o, claudeProvider)
	if err := claudeState(&s.Filesystem, e); err != nil {
		return Profile{}, err
	}

	mcpPath, settingsPath, guidePath := filepath.Join(dir, "mcp.json"), filepath.Join(dir, "settings.json"), filepath.Join(dir, GuideName)
	return Profile{
		Files: []File{
			{Path: filepath.Join(dir, "srt.json"), Content: s.text(), Mode: 0o600},
			{Path: settingsPath, Content: jsonText(settings), Mode: 0o600},
			{Path: mcpPath, Content: jsonText(map[string]any{"mcpServers": mcp}), Mode: 0o600},
			{Path: guidePath, Content: Guide, Mode: 0o600},
		},
		MkDirs: []string{filepath.Join(run, "tmp")},
		// The owner's arguments follow these, so a flag that takes a list (--mcp-config, --tools) never comes last:
		// claude would read a bare prompt as one more value of it.
		Argv: srtArgv(e, dir, e.ToolBin, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpPath,
			"--tools", strings.Join(tools, ","), "--settings", settingsPath, "--append-system-prompt-file", guidePath),
		Env: map[string]string{
			"TMPDIR": filepath.Join(run, "tmp"),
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
