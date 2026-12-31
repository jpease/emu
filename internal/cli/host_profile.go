package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/task"
	"github.com/jpease/emu/internal/taskctl"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

const (
	hostSetupUsage = `usage: emu host setup claude|codex|omp [--print] [--web] [--domain HOST ...] [--mcp-config FILE] [repo]
       emu host setup claude|codex|omp --refresh [repo]

Write the lock-down profile of a lead agent's tool for the repo: its configuration, with emu's task tools as its only
way to act, and the srt settings that confine it. Needed only to set options; 'emu lead' writes a default profile.

  --print            write nothing; print each file and where it would go
  --web              leave the tool's server-side web search on
  --domain HOST      let the sandbox reach HOST too (repeatable)
  --mcp-config FILE  keep the stdio MCP servers FILE lists; they run inside the sandbox
  --refresh          write the profile again from the options the last setup saved
  repo               the git repository (default: the one containing the current directory)

Docs: {docs}/reference/host-agents.md#the-lead-agents-lock-down-profile
`
	hostCheckUsage = `usage: emu host check [repo]

Check the repo's lead-agent profiles and that each tool running in the repo runs under srt with them; exit non-zero
on a problem. Also list what each profile cannot restrict.

  repo   the git repository (default: the one containing the current directory)

Docs: {docs}/reference/host-agents.md#the-lead-agents-lock-down-profile
`
	leadUsage = `usage: emu lead claude|codex|omp [repo] [-- TOOL-ARGUMENT ...]

Start a lead agent: check that the repo's tasks can start, write the tool's lock-down profile, serve the task control
surface outside the sandbox and run the tool under srt in the repo.

  repo              the git repository (default: the one containing the current directory)
  TOOL-ARGUMENT     passed to the tool (for example -p "prompt" to claude)

Docs: {docs}/reference/host-agents.md#the-lead-agents-lock-down-profile
`
)

type hostSetupCommand struct {
	Tool    hostprofile.Tool
	RepoArg string
	Print   bool
	Refresh bool
	Options hostprofile.Options
}

type hostCheckCommand struct{ RepoArg string }

type leadCommand struct {
	Tool     hostprofile.Tool
	RepoArg  string
	ToolArgs []string
}

// takeValue is the value of the flag at args[*i], advancing *i past it.
func takeValue(args []string, i *int) (string, error) {
	if *i+1 >= len(args) {
		return "", sys.UsageError{Msg: args[*i] + " needs a value"}
	}
	*i++
	return args[*i], nil
}

// parseHostSetupFlags splits the arguments of `emu host setup` into its flags and operands.
func parseHostSetupFlags(args []string) (o hostSetupCommand, pos []string, mcpFile string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case sys.IsHelp(a):
			return o, nil, "", sys.UsageError{Help: true}
		case a == "--print":
			o.Print = true
		case a == "--refresh":
			o.Refresh = true
		case a == "--web":
			o.Options.Web = true
		case a == "--domain" || a == "--mcp-config":
			v, err := takeValue(args, &i)
			if err != nil {
				return o, nil, "", err
			}
			if a == "--domain" {
				o.Options.Domains = append(o.Options.Domains, v)
			} else {
				mcpFile = v
			}
		case strings.HasPrefix(a, "-"):
			return o, nil, "", sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	return o, pos, mcpFile, nil
}

func parseHostSetup(args []string) (Command, error) {
	o, pos, mcpFile, err := parseHostSetupFlags(args)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "missing the tool: claude, codex or omp"}
	}
	if len(pos) > 2 {
		return nil, sys.UsageError{Msg: "unexpected argument: " + pos[2]}
	}
	if o.Tool, err = hostprofile.ParseTool(pos[0]); err != nil {
		return nil, sys.UsageError{Msg: err.Error()}
	}
	o.RepoArg = "."
	if len(pos) == 2 {
		o.RepoArg = pos[1]
	}
	if o.Refresh && (o.Print || o.Options.Web || len(o.Options.Domains) > 0 || mcpFile != "") {
		return nil, sys.UsageError{Msg: "--refresh takes the saved options and no others"}
	}
	if mcpFile != "" {
		if o.Options.MCP, err = readMCPConfig(mcpFile); err != nil {
			return nil, sys.UsageError{Msg: err.Error()}
		}
	}
	if err := o.Options.Validate(); err != nil {
		return nil, sys.UsageError{Msg: err.Error()}
	}
	return o, nil
}

// readMCPConfig reads the servers of an MCP configuration file the owner lists, refusing what the profile cannot
// run in its sandbox.
func readMCPConfig(path string) (map[string]hostprofile.MCPServer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Servers map[string]struct {
			Type string `json:"type"`
			hostprofile.MCPServer
			URL string `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]hostprofile.MCPServer{}
	for name, s := range f.Servers {
		if s.URL != "" || (s.Type != "" && s.Type != "stdio") {
			return nil, fmt.Errorf("%s: MCP server %s is remote; only local stdio servers run in the sandbox, whose network is the provider's alone", path, name)
		}
		out[name] = s.MCPServer
	}
	return out, nil
}

func parseHostCheck(args []string) (Command, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return nil, err
	}
	o := hostCheckCommand{RepoArg: "."}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return o, nil
}

func parseLead(args []string) (Command, error) {
	before, after := args, []string(nil)
	for i, a := range args {
		if a == "--" {
			before, after = args[:i], args[i+1:]
			break
		}
	}
	pos, err := operands(before, 2)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, sys.UsageError{Msg: "missing the tool: claude, codex or omp"}
	}
	t, err := hostprofile.ParseTool(pos[0])
	if err != nil {
		return nil, sys.UsageError{Msg: err.Error()}
	}
	o := leadCommand{Tool: t, RepoArg: ".", ToolArgs: after}
	if len(pos) == 2 {
		o.RepoArg = pos[1]
	}
	return o, nil
}

// resolved is path made absolute with its symlinks resolved. A path that does not exist yet is resolved up to its
// longest existing prefix and the rest appended, so the same path resolves the same way before and after it is
// created (setup resolves a directory it is about to make, check one that exists).
func resolved(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	var rest []string
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(append([]string{r}, rest...)...)
		}
		if filepath.Dir(p) == p {
			return filepath.Clean(path)
		}
		rest = append([]string{filepath.Base(p)}, rest...)
	}
}

// findFront is the MCP front the profile points the tool at: beside the emu binary (where `just install` puts both),
// else in ~/.local/bin, else on PATH.
func findFront(c *config.Config, home string) string {
	for _, p := range []string{filepath.Join(c.ExeDir, "emu-taskctl"), filepath.Join(home, ".local", "bin", "emu-taskctl")} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	if p, err := exec.LookPath("emu-taskctl"); err == nil {
		return resolved(p)
	}
	return ""
}

// hostEnv gathers what the profile of tool t for the repo depends on. A missing srt, tool or front is left empty,
// and strict makes each of them an error.
func hostEnv(c *config.Config, t hostprofile.Tool, repoArg string, strict bool) (hostprofile.Env, repo.Path, error) {
	root, err := repo.ResolveRepo(context.Background(), repoArg)
	if err != nil {
		return hostprofile.Env{}, root, err
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		return hostprofile.Env{}, root, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return hostprofile.Env{}, root, err
	}
	home = resolved(home)
	e := hostprofile.Env{
		Home: home, UID: os.Getuid(), Repo: resolved(root.String()), Slug: slug.String(),
		StateDir: resolved(c.StateDir), TmpDir: resolved(c.TmpDir), OwnerTmp: resolved(os.TempDir()),
		Front: findFront(c, home),
	}
	e.Socket = filepath.Join(e.StateDir, "host", taskctl.Endpoint(slug, tool.Tool(t))+".sock")
	if p, err := exec.LookPath("srt"); err == nil {
		e.SRT = resolvedAbs(p)
		e.SRTProblem = hostprofile.CheckSRT(context.Background(), e.SRT)
	}
	if p, err := exec.LookPath(t.String()); err == nil {
		e.ToolBin, e.ToolReal = resolvedAbs(p), resolved(p)
		e.ToolRoots = toolRoots(e.ToolBin, home)
		e.ToolVersion = hostprofile.ToolVersionOutput(context.Background(), t, e.ToolBin)
	}
	if err := repoDenials(&e); err != nil {
		return e, root, err
	}
	if t == hostprofile.Claude {
		e.ClaudeSecureStorage = claudeSecureStorage()
	}
	if t == hostprofile.OMP {
		e.OMPSetupVersion, e.OMPDefaultModel = ownerOMPSettings(home)
	}
	if strict {
		switch {
		case e.SRT == "":
			return e, root, sys.RefuseNoTry("srt (Anthropic's sandbox-runtime) is not on PATH, and confinement of the lead tool is required\n" + sys.TryLine("npm install -g @anthropic-ai/sandbox-runtime"))
		case e.SRTProblem != "":
			// The refusal is main's to print: the command goes on its own try line.
			if what, ok := strings.CutSuffix(e.SRTProblem, hostprofile.SRTUpdateJoint+hostprofile.SRTUpdate); ok {
				return e, root, sys.Errorf("%s\n%s", what, sys.TryLine(hostprofile.SRTUpdate))
			}
			return e, root, sys.RefuseNoTry(e.SRTProblem)
		case e.ToolBin == "":
			return e, root, sys.Errorf("%s is not on PATH", t)
		case e.Front == "":
			return e, root, sys.RefuseNoTry("emu-taskctl, the MCP front of the control surface, is not beside emu or in ~/.local/bin\n  build and install it from emu's checkout\n" + sys.TryLine("just install"))
		}
	}
	return e, root, nil
}

// claudeSecureStorage is what names the keychain entry of the owner's claude login (hostprofile.Env.ClaudeSecureStorage).
func claudeSecureStorage() string {
	if v, ok := os.LookupEnv("CLAUDE_SECURESTORAGE_CONFIG_DIR"); ok {
		return v
	}
	return os.Getenv("CLAUDE_CONFIG_DIR")
}

// repoDenials sets what of e.Repo the profile keeps unreadable.
func repoDenials(e *hostprofile.Env) error {
	subs, err := hostprofile.Submodules(e.Repo)
	if err != nil {
		return err
	}
	if e.Untracked, err = hostprofile.Untracked(e.Repo, subs); err != nil {
		return err
	}
	e.GitDirs, err = hostprofile.GitDirs(e.Repo, subs)
	return err
}

// toolRoots is what a tool installed under home (npm under nvm, fnm or volta, bun's ~/.bun) needs besides its entry
// file: the nearest package directory above real (one holding package.json, never home itself) and the interpreter
// named by its shebang. Anything outside home is already readable, so it is left out.
func toolRoots(bin, home string) []string {
	real := resolved(bin)
	var roots []string
	add := func(p string) {
		if rel, err := filepath.Rel(home, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			roots = append(roots, p)
		}
	}
	// Running bin reads each link on the way to the binary, not only its two ends (at most 40, as the kernel follows).
	for p, i := bin, 0; i < 40; i++ {
		next, err := os.Readlink(p)
		if err != nil {
			break
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(resolved(filepath.Dir(p)), next)
		}
		if p = next; p != real {
			add(p)
		}
	}
	for d := filepath.Dir(real); d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "package.json")); err == nil {
			add(d)
			break
		}
	}
	if interp := shebangInterpreter(real); interp != "" {
		add(resolved(interp))
	}
	return roots
}

// shebangInterpreter is the program a script's first line names ("#!/usr/bin/env node" gives node's path on PATH),
// or "" for a file that is not a script or whose interpreter is not found.
func shebangInterpreter(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	line, _, _ := bufio.NewReader(f).ReadLine()
	rest, ok := strings.CutPrefix(string(line), "#!")
	if !ok {
		return ""
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	prog := fields[0]
	if filepath.Base(prog) == "env" {
		for _, a := range fields[1:] {
			if !strings.HasPrefix(a, "-") {
				p, err := exec.LookPath(a)
				if err != nil {
					return ""
				}
				return p
			}
		}
		return ""
	}
	return prog
}

func resolvedAbs(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func (o hostSetupCommand) Exec(c *config.Config) error {
	e, root, err := hostEnv(c, o.Tool, o.RepoArg, !o.Print)
	if err != nil {
		return err
	}
	opts := o.Options
	if o.Refresh {
		if opts, err = hostprofile.LoadOptions(e.Dir(o.Tool)); err != nil {
			if hostprofile.IsNotSetUp(err) {
				return sys.Refuse("no profile to refresh for "+o.Tool.String(), "emu host setup "+o.Tool.String()+" "+sys.ShellQuote(root.String()))
			}
			return err
		}
	}
	if o.Print {
		return o.print(e, opts)
	}
	p, err := hostprofile.Generate(o.Tool, e, opts)
	if err != nil {
		return err
	}
	changed, err := hostprofile.Write(p)
	if err != nil {
		return err
	}
	if o.Refresh {
		return nil
	}
	w := os.Stdout
	sys.Say(w, sys.StepLine, "the %s profile for %s is in %s", o.Tool, e.Repo, p.Dir)
	for _, f := range p.Files {
		state := "unchanged"
		if contains(changed, f.Path) {
			state = "written"
		}
		_, _ = fmt.Fprintf(w, "  %-9s %s\n", state, f.Path)
	}
	_, _ = fmt.Fprintf(w, "\nemu changed no configuration of %s outside its own directories (~/.claude, ~/.codex, ~/.omp and the repo are as they were).\n", o.Tool)
	_, _ = fmt.Fprintf(w, "Start it under srt, with the control surface running outside the sandbox:\n%s\n", sys.TryLine(fmt.Sprintf("emu lead %s %s", o.Tool, sys.ShellQuote(e.Repo))))
	notes := slices.Clone(p.Notes)
	if p.Login != nil {
		notes = append(notes, p.Login.Note())
	}
	for _, n := range append(notes, p.Limits...) {
		_, _ = fmt.Fprintln(w)
		sys.Say(w, sys.NoteLine, "%s", n)
	}
	_, _ = fmt.Fprintf(w, "\nWhat the profile cannot restrict:\n%s\n", sys.TryLine("emu host check "+sys.ShellQuote(e.Repo)))
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// print shows the files the profile would write, without writing any.
func (o hostSetupCommand) print(e hostprofile.Env, opts hostprofile.Options) error {
	p, err := hostprofile.Generate(o.Tool, e, opts)
	if err != nil {
		return err
	}
	for i, f := range p.Files {
		if i == 0 {
			sys.Say(os.Stdout, sys.StepLine, "%s", f.Path)
		} else {
			sys.Section(os.Stdout, "%s", f.Path)
		}
		_, _ = io.WriteString(os.Stdout, f.Content)
		if !strings.HasSuffix(f.Content, "\n") {
			_, _ = fmt.Fprintln(os.Stdout)
		}
	}
	sys.Section(os.Stdout, "the tool is started with")
	_, _ = fmt.Fprintln(os.Stdout, shellLine(p.Command(nil)))
	sys.Section(os.Stdout, "in the environment")
	_, _ = fmt.Fprintf(os.Stdout, "%s\nand, from the parent's, only: %s\n", strings.Join(p.Environ(nil), "\n"), strings.Join(p.Passed(), " "))
	_, _ = fmt.Fprintln(os.Stdout, "nothing was written")
	return nil
}

func shellLine(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = sys.ShellQuote(a)
	}
	return strings.Join(q, " ")
}

func (o hostCheckCommand) Exec(c *config.Config) error {
	in := hostprofile.Input{Envs: map[hostprofile.Tool]hostprofile.Env{}, Read: os.ReadFile}
	var root repo.Path
	for _, t := range hostprofile.Tools() {
		e, r, err := hostEnv(c, t, o.RepoArg, false)
		if err != nil {
			return err
		}
		in.Envs[t], root = e, r
		in.Repo = e.Repo
	}
	in.Procs, in.ProcsErr = listProcs()
	home := in.Envs[hostprofile.Codex].Home
	codexHome := config.EnvOr("CODEX_HOME", filepath.Join(home, ".codex"))
	in.CodexConfigs = []string{filepath.Join(codexHome, "config.toml"), filepath.Join(in.Repo, ".codex", "config.toml")}
	rep := hostprofile.Check(in)
	rep.Write(os.Stdout)
	if n := rep.Fails(); n > 0 {
		return sys.Errorf("emu host check: %d problem(s) with the lead tools' profiles for %s", n, root)
	}
	return nil
}

// listProcs lists the user's processes with the working directory of the lead tools among them.
func listProcs() ([]hostprofile.Proc, error) {
	out, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil, err
	}
	procs := hostprofile.ParsePS(string(out))
	var pids []string
	for _, p := range procs {
		if hostprofile.IsHostTool(p) {
			pids = append(pids, fmt.Sprint(p.PID))
		}
	}
	if len(pids) == 0 {
		return procs, nil
	}
	// A process that ended between the two commands makes lsof exit non-zero, with the others still listed.
	lsof, _ := exec.Command("lsof", "-a", "-d", "cwd", "-Fpn", "-p", strings.Join(pids, ",")).Output()
	cwd := hostprofile.ParseLsofCwd(string(lsof))
	for i := range procs {
		procs[i].Cwd = cwd[procs[i].PID]
	}
	return procs, nil
}

// surface is the control surface of one repo, served from this process.
type surface struct {
	ln  net.Listener
	log *os.File
}

func (s *surface) stop() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
	if s.log != nil {
		_ = s.log.Close()
	}
}

// serveInBackground starts the control surface of the repo for the lead tool in this process, logging to logPath and not to the terminal
// the tool owns. It returns an empty surface when another lead of the same tool already serves it.
func serveInBackground(c *config.Config, repoArg string, lead tool.Tool, logPath string) (*surface, error) {
	h, err := task.StdHost(c)
	if err != nil {
		return nil, err
	}
	review := func(t workspace.Task, b repo.BranchName, p importer.ReviewPath, w io.Writer) error {
		return emu.TaskBranchReview(c, t, b, p, w)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	srv, err := taskctl.New(c, h, review, repoArg, logf)
	if err != nil {
		_ = logf.Close()
		return nil, err
	}
	srv.LeadTool = lead
	sock := taskctl.SocketPath(c, srv.Slug(), lead)
	if conn, err := net.DialTimeout("unix", sock, time.Second); err == nil {
		_ = conn.Close()
		_ = logf.Close()
		return &surface{}, nil
	}
	ln, err := taskctl.Listen(c, srv.Slug(), lead)
	if err != nil {
		_ = logf.Close()
		return nil, err
	}
	go func() { _ = srv.Serve(ln) }()
	return &surface{ln: ln, log: logf}, nil
}

func (o leadCommand) Exec(c *config.Config) error {
	e, _, err := hostEnv(c, o.Tool, o.RepoArg, true)
	if err != nil {
		return err
	}
	if w := hostprofile.ToolVersionWarning(o.Tool, e.ToolVersion); w != "" {
		sys.Note("%s", w)
	}
	first := false
	opts, err := hostprofile.LoadOptions(e.Dir(o.Tool))
	if err != nil {
		if !hostprofile.IsNotSetUp(err) {
			return err
		}
		opts, first = hostprofile.Options{}, true
	}
	td, err := hostTaskDoctor(context.Background(), c, o.RepoArg)
	if err != nil {
		return err
	}
	td.leadTool = tool.Tool(o.Tool)
	if err := checkLeadRepo(c, td, filepath.Join(e.StateDir, "host", e.Slug+".no-tracker")); err != nil {
		return err
	}
	if err := vmdriver.CheckProxyHelpers(c); err != nil {
		return err
	}
	p, err := hostprofile.Generate(o.Tool, e, opts)
	if err != nil {
		return err
	}
	if _, err := hostprofile.Write(p); err != nil {
		return err
	}
	printLeadNotes(os.Stderr, first, string(o.Tool), p.Notes, p.Limits)
	if err := prepareLeadTool(p, e.ToolBin); err != nil {
		return err
	}
	if err := ensureLogin(p, e.Repo); err != nil {
		return err
	}
	logPath := filepath.Join(e.StateDir, "host", e.Slug+".log")
	s, err := serveInBackground(c, o.RepoArg, tool.Tool(o.Tool), logPath)
	if err != nil {
		return err
	}
	defer s.stop()
	return runUnderSRT(p, e.Repo, o.ToolArgs, filepath.Join(e.StateDir, "host", e.Slug+".tool.log"))
}

// printLeadNotes is what emu lead says about the profile before the tool starts. The first-use line and the profile's
// limits come once; its notes, which need the owner to act, come at every launch.
func printLeadNotes(w io.Writer, first bool, tool string, notes, limits []string) {
	if first {
		sys.Say(w, sys.NoteLine, "first %s session in this repo: no web search, extra domains or other MCP servers\n%s", tool, sys.TryLine("emu host setup "+tool))
		notes = append(append([]string{}, notes...), limits...)
	}
	for _, n := range notes {
		sys.Say(w, sys.NoteLine, "%s", n)
	}
}

// leadPreflight reads the checks of `emu doctor --task` before the tool starts, so a repo whose tasks cannot start
// is refused here, with what fixes it, and not by the agent's first task_start. A missing required check refuses the
// launch. The missing advisory ones make one note, a line each, and the tool starts: why and how to fix them is in the
// report it names (docs/reference/output-style.md).
func leadPreflight(w io.Writer, root string, checks []doctorCheck) error {
	for _, c := range checks {
		if c.State != checkMissing || !c.Required {
			continue
		}
		what := "tasks cannot start in this repo: " + c.Detail
		if isCommand(c.Fix) {
			return sys.Refuse(what, c.Fix)
		}
		return sys.RefuseNoTry(what + "\n  fix: " + c.Fix)
	}
	var limits strings.Builder
	for _, c := range checks {
		if c.State == checkMissing {
			limits.WriteString("\n  " + c.Brief)
		}
	}
	if limits.Len() > 0 {
		sys.Say(w, sys.NoteLine, "tasks here are limited%s\n%s", limits.String(), sys.TryLine("emu doctor --task "+sys.ShellQuote(root)))
	}
	return nil
}

// isCommand reports whether a check's fix is a command to run as typed, not a policy line or a sentence.
func isCommand(fix string) bool {
	return strings.HasPrefix(fix, "emu ") && !strings.ContainsAny(fix, ",(")
}

// ownerOMPSettings reads the owner's omp config.yml (under PI_CODING_AGENT_DIR, else ~/.omp/agent) for the two scalars
// the omp profile takes over, hostprofile.OwnerOMPSettings; an unreadable file gives neither.
func ownerOMPSettings(home string) (setup, model string) {
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".omp", "agent")
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err != nil || len(b) > 1<<20 {
		return "", ""
	}
	return hostprofile.OwnerOMPSettings(string(b))
}

// prepareTerminal sets up the owner's terminal for a tool that srt confines, and returns what puts it back.
//   - srt's profile lets a sandboxed process read and write the terminal it inherited but not change its modes (that
//     needs allowPty, which opens every terminal of the owner's), so the tool cannot enter raw mode itself: the terminal
//     would stay line-buffered with echo on, and what it answers to the tool's queries would print as ^[[... text. This
//     process, outside the sandbox, does it before the tool starts. Ctrl-C stays a signal, so relaySignals' escape works.
//   - When stderr is the terminal, the system libraries' NSLog lines the sandbox provokes go to toolLog (toolStderr).
func prepareTerminal(cmd *exec.Cmd, toolLog string) func() {
	var undo []func()
	if sys.IsTTY(os.Stderr) {
		log, closeLog := openToolLog(toolLog)
		filter := &toolStderr{dst: os.Stderr, log: log}
		cmd.Stderr = filter
		undo = append(undo, closeLog, func() { _ = filter.Close() })
	}
	if sys.IsTTY(os.Stdin) {
		undo = append(undo, enterRaw(os.Stdin, os.Stderr, sys.MakeRaw))
	}
	return func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
}

// enterRaw puts the terminal f in raw mode with makeRaw and returns what restores it. When that fails the tool starts
// with the terminal as it is (line-buffered, echo on), so a note on w says so and why.
func enterRaw(f *os.File, w io.Writer, makeRaw func(*os.File) (func(), error)) func() {
	restore, err := makeRaw(f)
	if err != nil {
		sys.Say(w, sys.NoteLine, "could not put the terminal in raw mode (%v); the tool starts with the terminal as it is, so input may be line-buffered with echo on and its terminal replies may print as text", err)
		return func() {}
	}
	return restore
}

// relaySignals handles what this process receives while the tool runs, until done is closed. The terminal sends Ctrl-C
// to the tool's own process group, so a first Ctrl-C is the tool's to act on. A tool that does not (hung, or a screen
// that takes Ctrl-C as input) must not trap the owner: a second Ctrl-C within three seconds ends it with SIGTERM, a
// third kills it and everything it started with SIGKILL. SIGTERM and SIGHUP are relayed. The tool's descendants are
// listed at the first press, and once a second one escalates, those and the ones alive then go into rec, for the sweep
// after the tool exits: a process whose parent has exited in between no longer leads back to the tool. The three seconds
// run from when a press has been handled: listing the processes can take longer than that on a loaded host, and the
// presses that waited behind it still count with it.
func relaySignals(cmd *exec.Cmd, sigs <-chan os.Signal, done <-chan struct{}, rec *treeRecord) {
	var last time.Time
	presses := 0
	var first []proc // the tool's descendants at the first press
	for {
		var sig os.Signal
		select {
		case sig = <-sigs:
		case <-done:
			return
		}
		if sig != syscall.SIGINT {
			_ = cmd.Process.Signal(sig)
			continue
		}
		if time.Since(last) > 3*time.Second {
			presses = 0
		}
		presses++
		switch presses {
		case 1:
			first = treeBelow(cmd.Process.Pid, rec.rows())
		case 2:
			rec.add(first)
			rec.record(cmd.Process.Pid)
			_ = cmd.Process.Signal(syscall.SIGTERM)
		default:
			rec.record(cmd.Process.Pid)
			killTree(cmd.Process, rec)
		}
		last = time.Now()
	}
}

// proc is a process as `ps` shows it: its pid and the time it started, which tells it from an unrelated process that
// later got the same pid.
type proc struct {
	pid   int
	start string
}

// treeRecord holds the descendants of the tool seen when a second Ctrl-C ended it. A tool that exits on SIGTERM leaves
// a child that ignores it running, and no third press can follow once the tool is gone, so sweep kills what is left.
type treeRecord struct {
	mu     sync.Mutex
	procs  []proc
	say    bool // whether a failure to list processes is said
	warned bool // the note was printed, once per launch
}

// rows lists the processes. When that fails the Ctrl-C escape and the sweep can only do less than they should, so a
// note says so, once, when r.say is set.
func (r *treeRecord) rows() []procRow {
	rows, err := psRows()
	if err == nil {
		return rows
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.say && !r.warned {
		r.warned = true
		sys.Interject(sys.NoteLine, "could not list processes (%v); Ctrl-C may leave the tool's child processes running", err)
	}
	return nil
}

// record adds the descendants of root now alive to the record.
func (r *treeRecord) record(root int) { r.add(treeBelow(root, r.rows())) }

// add puts ps into the record.
func (r *treeRecord) add(ps []proc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range ps {
		if !slices.Contains(r.procs, p) {
			r.procs = append(r.procs, p)
		}
	}
}

// sweep SIGKILLs what is left of the recorded processes once the tool has exited, with all they started.
func (r *treeRecord) sweep() {
	r.mu.Lock()
	recorded := len(r.procs)
	r.mu.Unlock()
	if recorded != 0 {
		r.kill(nil)
	}
}

// left returns the processes in rows to kill, parents first: those below tool (nil once it has exited), and every
// recorded one with those below it. A recorded process whose parent has exited no longer leads back to the tool, and
// neither does what it started since (#415). One whose pid now started at another time is some other process.
func (r *treeRecord) left(tool *os.Process, rows []procRow) []proc {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []proc
	if tool != nil {
		all = treeBelow(tool.Pid, rows)
	}
	for _, row := range rows {
		if slices.Contains(r.procs, row.proc) {
			all = append(append(all, row.proc), treeBelow(row.pid, rows)...)
		}
	}
	return all
}

// kill SIGKILLs every process left returns.
//
// Each is stopped (SIGSTOP), parents first, before any is killed. Killed one by one, a process still running could
// answer a child's death by starting another after the last list was read, and a child outlives its parent as an orphan
// that no longer leads back to it (#411). A stopped process starts nothing, so the tree is complete once a list shows
// nothing new; the rounds are bounded, as a tree that grows faster than that must not keep the tool alive.
func (r *treeRecord) kill(tool *os.Process) {
	stopped := map[int]bool{}
	for range 5 {
		fresh := false
		for _, p := range r.left(tool, r.rows()) {
			if !stopped[p.pid] {
				_ = syscall.Kill(p.pid, syscall.SIGSTOP)
				stopped[p.pid], fresh = true, true
			}
		}
		if !fresh {
			break
		}
	}
	for pid := range stopped {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// killTree SIGKILLs p and every process it started. The tool stays in this process's group, because the terminal's
// Ctrl-C must reach this process too (that is how the presses are counted), so the group cannot be signalled; the
// processes are found by parent pid and from the record instead. p is stopped first, so that it starts nothing more.
func killTree(p *os.Process, rec *treeRecord) {
	_ = p.Signal(syscall.SIGSTOP)
	rec.kill(p)
	_ = p.Kill()
}

// psRows lists every process from `ps` (pid, parent pid, start time), which macOS and Linux share. lstart is
// formatted by the locale, so ps runs in the C locale. A failing ps, or output with no row that parses, is an error:
// an empty list would pass for "nothing is running".
func psRows() ([]procRow, error) {
	cmd := exec.Command("ps", "-A", "-o", "pid=,ppid=,lstart=")
	cmd.Env = cLocaleEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	rows := parsePS(string(out))
	if len(rows) == 0 {
		return nil, errors.New("no row of the ps output could be read")
	}
	return rows, nil
}

// cLocaleEnv is env with every locale setting replaced by the C locale.
func cLocaleEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != "LANG" && k != "LANGUAGE" && !strings.HasPrefix(k, "LC_") {
			out = append(out, kv)
		}
	}
	return append(out, "LC_ALL=C")
}

type procRow struct {
	proc
	ppid int
}

// parsePS parses `ps -o pid=,ppid=,lstart=` output; lstart is five words ("Mon Dec 22 04:22:41 2026").
func parsePS(psOut string) []procRow {
	var rows []procRow
	for _, line := range strings.Split(psOut, "\n") {
		f := strings.Fields(line)
		if len(f) != 7 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			rows = append(rows, procRow{proc{pid, strings.Join(f[2:], " ")}, ppid})
		}
	}
	return rows
}

// treeBelow returns the processes below root in rows, root itself not included.
func treeBelow(root int, rows []procRow) []proc {
	kids := map[int][]procRow{}
	for _, r := range rows {
		kids[r.ppid] = append(kids[r.ppid], r)
	}
	var all []proc
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 {
		for _, k := range kids[queue[0]] {
			if !seen[k.pid] {
				seen[k.pid] = true
				all = append(all, k.proc)
				queue = append(queue, k.pid)
			}
		}
		queue = queue[1:]
	}
	return all
}

// runUnderSRT runs the profile's command in dir with the profile's environment and the terminal, and returns the
// tool's exit status as an ExitError.
func runUnderSRT(p hostprofile.Profile, dir string, extra []string, toolLog string) error {
	argv := p.Command(extra)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = p.Environ(os.Environ())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	done := prepareTerminal(cmd, toolLog)
	defer done()
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return err
	}
	relayDone, relayExited := make(chan struct{}), make(chan struct{})
	rec := &treeRecord{say: true}
	go func() { relaySignals(cmd, sigs, relayDone, rec); close(relayExited) }()
	err := cmd.Wait()
	close(relayDone)
	<-relayExited
	rec.sweep()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ee):
		return sys.ExitError{Code: sys.StatusOf(ee)}
	}
	return err
}
