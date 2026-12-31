// Package hostprofile generates and checks the lock-down profile of a lead agent's tool
// (docs/design/host-tasks.md section 6.2, D-153, D-147): for each of claude, codex and omp, the tool's own
// configuration (no shell, edit or write tools; emu's control surface as the only MCP server), an srt settings file
// (Anthropic's sandbox-runtime, which confines the tool itself) and the environment the sandboxed tool starts with.
// Confinement is required: a profile is always launched under srt (`emu lead`), and Check fails on a tool that
// runs outside it. Everything here is pure: Generate builds the files from an Env, Check compares them with the disk
// and the process list it is given, and the command layer does the file and process I/O.
package hostprofile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// Tool is a lead agent's tool the profile supports.
type Tool string

// The supported tools.
const (
	Claude Tool = "claude"
	Codex  Tool = "codex"
	OMP    Tool = "omp"
)

// Tools lists the supported tools in the order commands report them.
func Tools() []Tool { return []Tool{Claude, Codex, OMP} }

// ParseTool is the tool a command line names.
func ParseTool(s string) (Tool, error) {
	for _, t := range Tools() {
		if string(t) == s {
			return t, nil
		}
	}
	return "", fmt.Errorf("unknown lead tool %q: choose claude, codex or omp", s)
}

// String is the tool's name, which is also its command.
func (t Tool) String() string { return string(t) }

// maxSocketPath is the longest Unix socket path macOS takes.
const maxSocketPath = 103

// ServerName is the one MCP server a profile configures: emu's control surface, through the front emu-taskctl.
const ServerName = "emu-tasks"

// MCPServer is an MCP server the owner lists to keep in the tool. It runs under the profile's sandbox, so it reaches
// only what the sandbox lets the tool reach. Only a local command is supported: a remote server needs network the
// profile does not allow.
type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Options are what the owner chose beyond the default profile. They are saved in the profile directory
// (options.json) so that a launch regenerates the same profile.
type Options struct {
	// Web leaves the tool's server-side web search on. It reaches the provider, beyond the sandbox, and its results
	// are untrusted input. The tool's client-side fetch stays off: the sandbox's network allowlist blocks it.
	Web bool `json:"web,omitempty"`
	// Domains are hosts the sandbox may reach besides the tool's provider (for omp, the provider of the model the
	// owner picks).
	Domains []string `json:"domains,omitempty"`
	// MCP are the other MCP servers the tool keeps, by name.
	MCP map[string]MCPServer `json:"mcp,omitempty"`
}

var (
	domainRE = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	nameRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Validate refuses options a profile cannot honour, and puts them in a fixed order.
func (o *Options) Validate() error {
	for _, d := range o.Domains {
		if !domainRE.MatchString(d) {
			return fmt.Errorf("bad domain %q: give a host name such as api.example.com, or *.example.com", d)
		}
	}
	o.Domains = uniqSorted(o.Domains)
	for name, s := range o.MCP {
		switch {
		case !nameRE.MatchString(name):
			return fmt.Errorf("bad MCP server name %q: letters, digits, _ and - only", name)
		case name == ServerName:
			return fmt.Errorf("MCP server name %q is emu's own control surface", name)
		case !filepath.IsAbs(s.Command):
			return fmt.Errorf("MCP server %s: command %q must be an absolute path, because the sandbox hides the rest of the home directory", name, s.Command)
		}
	}
	return nil
}

// Env is everything a profile depends on, all of it absolute and with symlinks resolved, so a profile is a pure
// function of its Env and Options.
type Env struct {
	Home     string // the owner's home directory
	UID      int
	Repo     string // the repo's work tree
	Slug     string // the repo's slug
	StateDir string // $EMU_STATE
	TmpDir   string // $EMU_TMP
	Socket   string // $EMU_STATE/host/<slug>.sock
	Front    string // the front emu-taskctl
	SRT      string // the srt binary
	// SRTProblem is what is wrong with SRT's version (SRTVersionProblem), "" when it is fine or was not asked.
	SRTProblem string
	// ToolVersion is what ToolBin --version printed, for a tool with a TestedVersion; "" otherwise.
	ToolVersion string
	// OMPSetupVersion and OMPDefaultModel are the two scalars the owner's own omp configuration holds that the omp
	// profile takes over (OwnerOMPSettings): that the first-run setup was done, and the default model. "" for none.
	OMPSetupVersion, OMPDefaultModel string
	ToolBin                          string // the tool's binary as found on PATH
	// ToolReal is ToolBin with symlinks resolved.
	ToolReal string
	// ToolRoots are the links between ToolBin and ToolReal, the tool's package directory and shebang interpreter when they sit under Home, which the profile
	// denies; each is made readable again, and only those.
	ToolRoots []string
	// Untracked are the repo's untracked and ignored paths, relative to the repo; a directory that holds nothing
	// tracked ends in "/".
	Untracked []string
	// GitDirs hold the repo's git data (see GitDirs), as absolute paths.
	GitDirs []string
	// OwnerTmp is the owner's own temporary directory (the parent's os.TempDir()). The tool gets a TMPDIR of its own,
	// and what other programs leave in the owner's is not for it to read.
	OwnerTmp string
	// ClaudeSecureStorage is what names the keychain entry of the owner's claude login: the owner's
	// CLAUDE_SECURESTORAGE_CONFIG_DIR, else CLAUDE_CONFIG_DIR, else "". The lead's claude, which has a
	// CLAUDE_CONFIG_DIR of its own, is given it.
	ClaudeSecureStorage string
}

// Dir is where the owner-only, read-only side of the tool's profile lives: $EMU_STATE/host/profile/<slug>/<tool>.
// The sandbox may read it and never write it.
func (e Env) Dir(t Tool) string {
	return filepath.Join(e.StateDir, "host", "profile", e.Slug, t.String())
}

// RunDir is where the sandboxed tool keeps what it writes: $EMU_TMP/host/<slug>/<tool>. It is outside $EMU_STATE, so
// the sandbox can allow writing it and still never write under $EMU_STATE.
func (e Env) RunDir(t Tool) string { return filepath.Join(e.TmpDir, "host", e.Slug, t.String()) }

// File is one generated file.
type File struct {
	Path    string
	Content string
	Mode    fs.FileMode
	// Seed is a file the tool rewrites as it runs: it is written only when there is none, and Check does not compare
	// it.
	Seed bool
}

// Login is a tool's own login under its profile, separate from the owner's.
type Login struct {
	Why string // why it is separate, in a line
	// Env are the NAME=VALUE pairs the login command takes, and Run that command, which runs at the owner's terminal
	// outside the sandbox.
	Env []string
	Run []string
	// Check exits 0 when the tool has a login. It runs under srt: the sandboxed tool can write what it reads. nil when
	// emu cannot tell. A check that fails without saying Missing on stderr is a failure of its own, not a missing login.
	Check   []string
	Missing string
	// KeyVars are variables of the owner's shell that stand in for a login.
	KeyVars []string
	// Fresh matches the files the sandboxed tool can write that the login would read; they are moved to Aside first.
	Fresh, Aside string
}

// Command is the login as the owner types it.
func (l Login) Command() string {
	words := make([]string, 0, len(l.Env)+len(l.Run))
	for _, kv := range l.Env {
		name, value, _ := strings.Cut(kv, "=")
		words = append(words, name+"="+sys.ShellQuote(value))
	}
	for _, a := range l.Run {
		words = append(words, sys.ShellQuote(a))
	}
	return strings.Join(words, " ")
}

// Note says how to log in.
func (l Login) Note() string {
	return "the tool keeps a login of its own under the profile: log in once, outside the sandbox\n  " + l.Why + "\n" + sys.TryLine(l.Command())
}

// Profile is what one tool's profile consists of.
type Profile struct {
	Tool  Tool
	Dir   string // the profile directory (Env.Dir)
	Files []File
	// MkDirs are directories the sandboxed tool writes, created at setup.
	MkDirs []string
	// Argv starts the tool under srt; extra arguments from the owner go after it. The tool's own arguments are the
	// ones after "--".
	Argv []string
	// Env is the environment the sandboxed tool starts with, besides what Environ takes from the parent.
	Env map[string]string
	// Pass are the names of the parent's variables the tool keeps.
	Pass []string
	// Login is the login the tool keeps under the profile; nil when it uses the owner's.
	Login *Login
	// Notes are what the owner has to do, printed by setup and at every launch.
	Notes []string
	// Limits are what the profile takes away or leaves open and need no action, printed by setup and at the first
	// launch only (docs/reference/output-style.md).
	Limits []string
}

// SRTPath is the profile's srt settings file.
func (p Profile) SRTPath() string { return filepath.Join(p.Dir, "srt.json") }

// OptionsPath is where the options are saved.
func OptionsPath(dir string) string { return filepath.Join(dir, "options.json") }

// Command is the command line that starts the tool under srt, with extra tool arguments after the profile's own.
func (p Profile) Command(extra []string) []string { return append(slices.Clone(p.Argv), extra...) }

// basePass are the parent's variables every sandboxed tool keeps: the rest of the environment, secrets in it
// included, never reaches the tool or what it starts.
var basePass = []string{"HOME", "USER", "LOGNAME", "SHELL", "PATH", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "COLORTERM", "TERM_PROGRAM", "NO_COLOR", "FORCE_COLOR", "TZ"}

// Passed are the names of the parent's variables the tool keeps, in the order Environ lists them.
func (p Profile) Passed() []string { return append(slices.Clone(basePass), p.Pass...) }

// Environ builds the sandboxed tool's environment from the parent's: the variables the profile passes through, then
// the profile's own. The order is fixed.
func (p Profile) Environ(parent []string) []string {
	have := map[string]string{}
	for _, kv := range parent {
		if k, v, ok := strings.Cut(kv, "="); ok {
			have[k] = v
		}
	}
	var out []string
	for _, k := range p.Passed() {
		if v, ok := have[k]; ok && v != "" {
			if _, own := p.Env[k]; !own {
				out = append(out, k+"="+v)
			}
		}
	}
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+p.Env[k])
	}
	return out
}

// Generate builds the profile of tool t for the Env and Options.
func Generate(t Tool, e Env, o Options) (Profile, error) {
	if err := o.Validate(); err != nil {
		return Profile{}, err
	}
	if e.ToolBin == "" || e.SRT == "" || e.Front == "" || e.Socket == "" {
		return Profile{}, fmt.Errorf("the profile needs the tool, srt, emu-taskctl and the socket path")
	}
	// srt makes sockets in the tool's TMPDIR, and a Unix socket path holds 103 bytes on macOS.
	if tmp := filepath.Join(e.RunDir(t), "tmp"); len(tmp)+len("/srt-mux-99999-99.sock") > maxSocketPath {
		return Profile{}, fmt.Errorf("%s is too long for srt's sockets in it (a Unix socket path holds %d bytes); set EMU_TMP to a shorter directory", tmp, maxSocketPath)
	}
	var p Profile
	var err error
	switch t {
	case Claude:
		p, err = claudeProfile(e, o)
	case Codex:
		p, err = codexProfile(e, o)
	case OMP:
		p, err = ompProfile(e, o)
	default:
		return Profile{}, fmt.Errorf("unknown lead tool %q", t)
	}
	if err != nil {
		return Profile{}, err
	}
	p.Tool, p.Dir = t, e.Dir(t)
	p.Files = append(p.Files, File{Path: OptionsPath(p.Dir), Content: jsonText(o), Mode: 0o600})
	return p, nil
}

// jsonText is v as indented JSON with a final newline, without HTML escaping.
func jsonText(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		panic(err) // the values encoded here are plain strings, lists and maps
	}
	return b.String()
}

func uniqSorted(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return slices.Compact(out)
}

// mcpServers are the servers a tool keeps: emu's control surface, then the owner's, by name.
func mcpServers(e Env, o Options) (names []string, byName map[string]MCPServer) {
	byName = map[string]MCPServer{ServerName: {Command: e.Front, Args: []string{e.Socket}}}
	names = []string{ServerName}
	for n, s := range o.MCP {
		byName[n] = s
		names = append(names, n)
	}
	sort.Strings(names[1:])
	return names, byName
}

// absPaths are the absolute paths among a server's command and arguments: the sandbox must let the tool read them
// for the server to start.
func absPaths(s MCPServer) []string {
	var out []string
	for _, a := range append([]string{s.Command}, s.Args...) {
		if filepath.IsAbs(a) {
			out = append(out, a)
		}
	}
	return out
}
