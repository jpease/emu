package hostprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// Level ranks a finding. Check fails on a Fail; a Warn is something the owner should know and does not stop the
// profile from holding; a Fix says what to do about the Fails above it.
type Level int

// The levels, least severe first.
const (
	Info Level = iota
	Fix
	Warn
	Fail
)

func (l Level) String() string { return [...]string{"ok  ", "fix ", "warn", "FAIL"}[l] }

// Finding is one line of a tool's report.
type Finding struct {
	Level Level
	Msg   string
}

// ToolReport is what Check found for one tool.
type ToolReport struct {
	Tool     Tool
	Dir      string
	SetUp    bool
	Findings []Finding
	// Limits are what the profile cannot restrict for this tool, always listed.
	Limits []string
}

// Report is the result of Check.
type Report struct{ Tools []ToolReport }

// Fails counts the Fail findings.
func (r Report) Fails() int {
	n := 0
	for _, t := range r.Tools {
		for _, f := range t.Findings {
			if f.Level == Fail {
				n++
			}
		}
	}
	return n
}

// Write prints the report: per tool its findings, then what its profile cannot restrict.
func (r Report) Write(w io.Writer) {
	for i, t := range r.Tools {
		if i > 0 {
			_, _ = fmt.Fprintln(w)
		}
		_, _ = fmt.Fprintf(w, "%s (profile %s)\n", t.Tool, t.Dir)
		for _, f := range t.Findings {
			kind := sys.WarnLine
			switch f.Level {
			case Info:
				kind = sys.StepLine
			case Fail:
				kind = sys.ErrorLine
			}
			_, _ = fmt.Fprintf(w, "  %s  %s\n", sys.Mark(w, kind, f.Level.String()), strings.ReplaceAll(f.Msg, "\n", "\n        "))
		}
		_, _ = fmt.Fprintln(w, "  the profile cannot restrict:")
		for _, l := range t.Limits {
			_, _ = fmt.Fprintf(w, "    - %s\n", l)
		}
	}
}

// Proc is a running process, as `ps` and `lsof` report it.
type Proc struct {
	PID, PPID int
	Args      []string
	Cwd       string // empty when it could not be read
}

// Input is everything Check looks at, so that it does no I/O of its own.
type Input struct {
	// Envs is the Env of each tool; a tool that is not installed has an empty ToolBin.
	Envs map[Tool]Env
	// Read reads a file; its error is fs.ErrNotExist for a missing one.
	Read func(path string) ([]byte, error)
	// Procs are the running processes; ProcsErr is why they could not be listed.
	Procs    []Proc
	ProcsErr error
	// CodexConfigs are the codex configuration files outside the profile that codex would load when run directly:
	// the user's and the repo's.
	CodexConfigs []string
	Repo         string
}

// Check compares each tool's profile with the disk and the process list.
func Check(in Input) Report {
	var r Report
	for _, t := range Tools() {
		r.Tools = append(r.Tools, checkTool(t, in))
	}
	return r
}

func checkTool(t Tool, in Input) ToolReport {
	env := in.Envs[t]
	rep := ToolReport{Tool: t, Dir: env.Dir(t), Limits: Limits(t)}
	add := func(l Level, format string, a ...any) {
		rep.Findings = append(rep.Findings, Finding{l, fmt.Sprintf(format, a...)})
	}

	var want Profile
	optText, err := in.Read(OptionsPath(rep.Dir))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		add(Warn, "no profile: until one is written %s is not launched under srt by emu.\n%s", t, sys.TryLine(fmt.Sprintf("emu host setup %s %s", t, in.Repo)))
	case err != nil:
		add(Fail, "cannot read the profile's options: %v", err)
	default:
		o, err := ParseOptions(optText)
		if err == nil {
			rep.SetUp = true
			if w := ToolVersionWarning(t, env.ToolVersion); w != "" {
				add(Warn, "%s", w)
			}
			if env.ToolBin == "" {
				add(Fail, "%s is not on PATH, so the profile cannot be rebuilt", t)
			} else if env.SRT == "" {
				add(Fail, "srt is not on PATH (npm install -g @anthropic-ai/sandbox-runtime): without it %s cannot be confined", t)
			} else if env.SRTProblem != "" {
				add(Fail, "%s", env.SRTProblem)
			} else if want, err = Generate(t, env, o); err != nil {
				add(Fail, "cannot rebuild the profile: %v", err)
			} else {
				rep.Findings = append(rep.Findings, checkFiles(want, in, o, env.GitDirs)...)
			}
		} else {
			add(Fail, "options.json: %v", err)
		}
	}
	rep.Findings = append(rep.Findings, checkProcs(t, env, want, in)...)
	if t == Codex {
		rep.Findings = append(rep.Findings, checkCodexConfigs(in)...)
	}
	if t == OMP && rep.SetUp {
		rep.Findings = append(rep.Findings, checkOMPProjectMCP(in)...)
	}
	return rep
}

// checkFiles compares each generated file with the one on disk. A file that differs is explained, where the
// difference is one that matters (the shell back, another MCP server, a wider allowance), and otherwise said to
// differ. gitDirs are what a matching srt.json keeps unreadable of the repo's git data, which is reported.
func checkFiles(want Profile, in Input, o Options, gitDirs []string) []Finding {
	var out []Finding
	var same []string
	drift := false
	for _, f := range want.Files {
		name := filepath.Base(f.Path)
		if name == "options.json" {
			continue
		}
		got, err := in.Read(f.Path)
		if err != nil {
			out = append(out, Finding{Fail, fmt.Sprintf("%s: %s", name, shortErr(err))})
			drift = true
			continue
		}
		if string(got) == f.Content {
			same = append(same, name)
			if f.Path == want.SRTPath() {
				out = append(out, Finding{Info, "the repo's git data is unreadable: " + strings.Join(gitDirs, ", ")})
			}
			continue
		}
		why := explain(want, f, string(got), o)
		if len(why) == 0 {
			why = []string{"differs from the profile"}
		}
		for _, w := range why {
			out = append(out, Finding{Fail, fmt.Sprintf("%s: %s", name, w)})
		}
		drift = true
	}
	if len(same) > 0 {
		out = append([]Finding{{Info, strings.Join(same, ", ") + " match the profile"}}, out...)
	}
	if drift {
		out = append(out, Finding{Fix, fmt.Sprintf("`emu lead %s` writes the profile again at its next launch, and so does `emu host setup %s` (in %s)", want.Tool, want.Tool, want.Dir)})
	}
	return out
}

func shortErr(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "missing"
	}
	return err.Error()
}

// explain says what a changed file lets the tool do that the profile does not.
func explain(p Profile, f File, got string, o Options) []string {
	name := filepath.Base(f.Path)
	switch {
	case name == "srt.json":
		g, err := parseSRT(got)
		if err != nil {
			return []string{err.Error()}
		}
		w, _ := parseSRT(f.Content)
		return diffSRT(w, g)
	case p.Tool == Claude && name == "settings.json":
		return claudeSettingsProblems(got, o)
	case p.Tool == Codex && name == "config.toml":
		return codexConfigProblems(got, o)
	case p.Tool == Codex && name == "hooks.json":
		return hooksProblems(got)
	case p.Tool == OMP && name == "config.yml":
		return ompConfigProblems(got, o)
	case name == "mcp.json":
		return extraServers(got, p)
	}
	return nil
}

// toolProblem says what a permissions.allow entry gives back that the profile took away, or "" for an entry that
// gives nothing back.
func toolProblem(entry string, o Options) string {
	base, _, _ := strings.Cut(entry, "(")
	switch base {
	case "Bash", "BashOutput", "KillShell", "PowerShell":
		return fmt.Sprintf("shell re-enabled: permissions.allow has %q", entry)
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return fmt.Sprintf("a file-writing tool is back: permissions.allow has %q", entry)
	case "WebFetch":
		return fmt.Sprintf("a web tool is back: permissions.allow has %q", entry)
	case "WebSearch":
		if !o.Web {
			return fmt.Sprintf("a web tool is back: permissions.allow has %q", entry)
		}
	case "*":
		return `every tool is allowed: permissions.allow has "*"`
	}
	return ""
}

func claudeSettingsProblems(got string, o Options) []string {
	var s struct {
		Permissions struct {
			Allow       []string `json:"allow"`
			Deny        []string `json:"deny"`
			DefaultMode string   `json:"defaultMode"`
		} `json:"permissions"`
		Hooks map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(got), &s); err != nil {
		return []string{"not valid JSON: " + err.Error()}
	}
	var out []string
	for _, a := range s.Permissions.Allow {
		if p := toolProblem(a, o); p != "" {
			out = append(out, p)
		}
	}
	if !slices.Contains(s.Permissions.Deny, "Bash") {
		out = append(out, `the deny rule for "Bash" is gone`)
	}
	switch s.Permissions.DefaultMode {
	case "bypassPermissions", "acceptEdits", "auto":
		out = append(out, fmt.Sprintf("permission checks are loosened: permissions.defaultMode is %q", s.Permissions.DefaultMode))
	}
	if len(s.Hooks) > 0 {
		out = append(out, "hooks are configured: they run commands")
	}
	return out
}

func hooksProblems(got string) []string {
	var h struct {
		Hooks map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(got), &h); err != nil {
		return []string{"not valid JSON: " + err.Error()}
	}
	if len(h.Hooks) > 0 {
		return []string{"hooks are configured: codex runs them outside its own sandbox"}
	}
	return nil
}

// extraServers lists the MCP servers of an mcp.json that the profile does not have.
func extraServers(got string, p Profile) []string {
	var m struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		return []string{"not valid JSON: " + err.Error()}
	}
	var want struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	for _, f := range p.Files {
		if filepath.Base(f.Path) == "mcp.json" {
			_ = json.Unmarshal([]byte(f.Content), &want)
		}
	}
	var out []string
	for _, n := range sortedKeys(m.Servers) {
		if _, ok := want.Servers[n]; !ok {
			out = append(out, fmt.Sprintf("MCP server %q is not in the profile: it would run in the sandbox with the tool", n))
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func ompConfigProblems(got string, o Options) []string {
	y := parseFlatYAML(got)
	var out []string
	if y["bash.enabled"] != "false" {
		out = append(out, "shell re-enabled: bash.enabled is not false")
	}
	if y["web_search.enabled"] == "true" && !o.Web {
		out = append(out, "a web tool is back: web_search.enabled is true")
	}
	if y["dev.autoqa"] != "false" {
		out = append(out, "omp's report_issue tool is back: dev.autoqa is not false")
	}
	if y["goal.enabled"] != "false" {
		out = append(out, "omp's goal tool is back: goal.enabled is not false")
	}
	if y["mcp.shared"] != "false" {
		out = append(out, "MCP servers would run in omp's shared daemon, outside the sandbox: mcp.shared is not false")
	}
	if y["mcp.enableProjectConfig"] != "false" {
		out = append(out, "the repo's MCP servers would load: mcp.enableProjectConfig is not false")
	}
	allowed := flowList(y["mcp.allowedServers"])
	if len(allowed) == 0 {
		out = append(out, "every MCP server omp finds would load: mcp.allowedServers is empty or missing")
	}
	want := ompAllowed(o)
	for _, n := range allowed {
		if !slices.Contains(want, n) {
			out = append(out, fmt.Sprintf("MCP server %q is not in the profile: mcp.allowedServers names it", n))
		}
	}
	return out
}

// flowList reads a one-line YAML list of plain or double-quoted strings, as ompConfig writes it.
func flowList(v string) []string {
	if !strings.HasPrefix(v, "[") || !strings.HasSuffix(v, "]") {
		return nil
	}
	var out []string
	for _, x := range strings.Split(v[1:len(v)-1], ",") {
		if x = strings.Trim(strings.TrimSpace(x), `"`); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// ompProjectMCP are the files in the repo omp reads MCP servers from (omp's MCP configuration guide), with the key
// that holds them: omp's own project config, the root fallbacks, and the project configs of claude, codex and
// opencode that omp translates.
var ompProjectMCP = []struct{ path, key string }{
	{".omp/mcp.json", "mcpServers"}, {".omp/.mcp.json", "mcpServers"}, {"mcp.json", "mcpServers"}, {".mcp.json", "mcpServers"},
	{".claude/.mcp.json", "mcpServers"}, {".claude/mcp.json", "mcpServers"}, {".codex/config.toml", "mcp_servers"},
	{"opencode.json", "mcp"}, {"opencode.jsonc", "mcp"}, {".opencode/opencode.json", "mcp"}, {".opencode/opencode.jsonc", "mcp"},
}

// checkOMPProjectMCP warns of the repo's project MCP sources, each named with its servers. The overlay's settings
// keep them out of omp; a warning, because the owner cannot clear it without deleting tracked files.
func checkOMPProjectMCP(in Input) []Finding {
	var found []string
	for _, src := range ompProjectMCP {
		b, err := in.Read(filepath.Join(in.Repo, src.path))
		if err != nil {
			continue
		}
		var servers map[string]any
		if src.key == "mcp_servers" {
			var c codexFile
			c, err = parseCodexFile(string(b))
			servers = c.MCPServers
		} else {
			var f map[string]json.RawMessage
			if err = json.Unmarshal(b, &f); err == nil && f[src.key] != nil {
				err = json.Unmarshal(f[src.key], &servers)
			}
		}
		switch {
		case err != nil:
			found = append(found, src.path+" (not parsed, so its servers are unknown)")
		case len(servers) > 0:
			found = append(found, fmt.Sprintf("%s (%s)", src.path, strings.Join(sortedKeys(servers), ", ")))
		}
	}
	if len(found) == 0 {
		return nil
	}
	return []Finding{{Warn, "the repo has MCP servers omp loads from project sources: " + strings.Join(found, "; ") +
		". The profile turns them off (mcp.enableProjectConfig: false and mcp.allowedServers, in its --config overlay); if omp ignored that, they would start inside the sandbox beside emu's tools"}}
}

// parseFlatYAML reads the two-level mapping the profile writes ("a:" then "  b: v" lines) into "a.b" keys. It reads
// nothing else.
func parseFlatYAML(text string) map[string]string {
	out := map[string]string{}
	section := ""
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case !strings.HasPrefix(line, " "):
			section = k
			if v != "" {
				out[k] = v
			}
		case section != "":
			out[section+"."+k] = v
		}
	}
	return out
}

// Limits are what the profile of a tool cannot restrict (design section 12.3), always reported.
func Limits(t Tool) []string {
	provider := map[Tool]string{Claude: claudeProvider, Codex: codexProvider, OMP: ompProvider}[t]
	l := []string{
		"the provider: everything the tool can read it can send to " + provider + " (and to the hosts --domain adds); srt allows that domain",
		"server-side web search: it runs at the provider, beyond srt, so only the tool's own settings turn it off (the profile does, unless --web)",
		"a tool started without `emu lead`: srt confines a tool only when it starts it, and check sees such a tool only while it runs",
		"what appears after the launch: a file created in the repo or a submodule stays readable until the next launch [INFERENCE from srt's path rules; not tested]",
		"the rest of the machine: what lies outside the home directory, /Volumes, the owner's temporary directories ($TMPDIR, /private/tmp) and /Users/Shared stays readable, such as /etc, /usr, /opt (Homebrew's data under /opt/homebrew), /Library, /Applications and the rest of /private/var, the owner's cache directory beside $TMPDIR included",
	}
	switch t {
	case Claude:
		l = append(l,
			"the login keychain: claude needs it readable, so a process inside the sandbox can read claude's own OAuth token",
			"~/.claude: it stays writable except the configuration and instruction files the profile names and what ~/.claude/CLAUDE.md imports, so a file a later session loads that the list misses (one a project's CLAUDE.md imports from ~/.claude, or an import added after the launch, say) could carry text into it, the owner's unconfined sessions included [INFERENCE; not tested]")
	case Codex:
		l = append(l,
			"srt's weaker network isolation, which codex needs to verify TLS (com.apple.trustd.agent); srt documents it as a possible exfiltration route",
			"codex's own sandbox: it cannot run inside srt, so codex runs with danger-full-access and srt is the only boundary",
			"codex's apply_patch tool: codex 0.173.0 has no setting that turns it off, so the tool is there and srt is what denies its writes (it can write codex's own state in its home, and its TMPDIR)",
			"codex's home: the sandbox writes only codex's own state there (sessions, history, logs, its databases, its login), and a resumed session reads that state back [INFERENCE; not tested]")
	case OMP:
		l = append(l,
			"omp's agent directory: the sandbox writes only omp's own state there (sessions, blobs, its databases, its login), and a resumed session reads that state back [INFERENCE; not tested]",
			"omp's own hooks and extensions: the profile turns extension discovery off, and that was not tested under srt",
			"the repo's own omp settings and MCP servers: the profile's --config overlay outranks the repo's .omp/config.yml and turns project MCP sources off, but the repo's file still sets what the overlay does not, and none of it was tested under srt")
	}
	return l
}
