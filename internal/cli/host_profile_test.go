package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/hostprofile"
)

func TestParseHostSetup(t *testing.T) {
	dir := t.TempDir()
	mcp := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(mcp, []byte(`{"mcpServers": {"notes": {"command": "/opt/n/notes", "args": ["--x"], "env": {"A": "b"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, err := ParseCommand([]string{"host", "setup", "omp", "--web", "--domain", "api.openai.com", "--domain", "*.x.com", "--mcp-config", mcp, "/r/app"})
	if err != nil {
		t.Fatal(err)
	}
	o, ok := cmd.(hostSetupCommand)
	if !ok || o.Tool != hostprofile.OMP || o.RepoArg != "/r/app" || !o.Options.Web || o.Refresh || o.Print ||
		!slices.Equal(o.Options.Domains, []string{"*.x.com", "api.openai.com"}) ||
		o.Options.MCP["notes"].Command != "/opt/n/notes" || o.Options.MCP["notes"].Env["A"] != "b" {
		t.Fatalf("got %#v", cmd)
	}
	cmd, err = ParseCommand([]string{"host", "setup", "claude", "--print"})
	if o, ok := cmd.(hostSetupCommand); err != nil || !ok || o.RepoArg != "." || !o.Print || o.Options.Web {
		t.Errorf("defaults: %#v, %v", cmd, err)
	}
	cmd, err = ParseCommand([]string{"host", "setup", "codex", "--refresh", "a"})
	if o, ok := cmd.(hostSetupCommand); err != nil || !ok || !o.Refresh || o.RepoArg != "a" {
		t.Errorf("refresh: %#v, %v", cmd, err)
	}
}

// A remote MCP server cannot run in a sandbox whose network is the provider's alone, and the profile says so rather
// than writing a server that cannot connect.
func TestParseHostSetupRefusesRemoteMCPServers(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"url":   `{"mcpServers": {"x": {"url": "https://mcp.example.com"}}}`,
		"http":  `{"mcpServers": {"x": {"type": "http", "command": "/bin/x"}}}`,
		"bad":   `{"mcpServers": `,
		"names": `{"mcpServers": {"emu-tasks": {"command": "/bin/x"}}}`,
		"rel":   `{"mcpServers": {"x": {"command": "x"}}}`,
	} {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if cmd, err := ParseCommand([]string{"host", "setup", "claude", "--mcp-config", p}); err == nil {
			t.Errorf("%s: parsed as %#v", name, cmd)
		}
	}
}

// Everything after -- goes to the tool; nothing before it can.
func TestParseLead(t *testing.T) {
	cmd, err := ParseCommand([]string{"lead", "claude", "/r/app", "--", "-p", "fix it", "--model", "haiku"})
	if err != nil {
		t.Fatal(err)
	}
	o, ok := cmd.(leadCommand)
	if !ok || o.Tool != hostprofile.Claude || o.RepoArg != "/r/app" || !slices.Equal(o.ToolArgs, []string{"-p", "fix it", "--model", "haiku"}) {
		t.Fatalf("got %#v", cmd)
	}
	cmd, err = ParseCommand([]string{"lead", "codex"})
	if o, ok := cmd.(leadCommand); err != nil || !ok || o.RepoArg != "." || len(o.ToolArgs) != 0 {
		t.Errorf("defaults: %#v, %v", cmd, err)
	}
	if _, err := ParseCommand([]string{"lead", "claude", "--model", "haiku"}); err == nil {
		t.Error("a tool option before -- must be refused")
	}
}

// A profile written when its directories do not exist yet and checked once they do names the same paths: EMU_STATE,
// EMU_TMP and the repo are reached through symlinks (macOS's /tmp and /var are), and srt matches real paths.
func TestSetupAndCheckResolveSymlinkedPathsTheSame(t *testing.T) {
	// A short directory: srt's sockets in the tool's TMPDIR must fit a Unix socket path.
	tmp, err := os.MkdirTemp("/tmp", "hp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	real, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(real, "link")
	if err := os.Mkdir(filepath.Join(real, "target"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(real, "target"), link); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(link, "app")
	if err := os.Mkdir(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repoDir, "init", "-q", ".").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	bin := filepath.Join(real, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"srt", "claude", "codex", "omp", "emu-taskctl"} {
		body := "#!/bin/sh\n"
		if n == "srt" {
			body += "echo 0.0.83\n"
		}
		if err := os.WriteFile(filepath.Join(bin, n), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// State and tmp do not exist yet: their parent is the symlink.
	c := &config.Config{ExeDir: bin, StateDir: filepath.Join(link, "state"), TmpDir: filepath.Join(link, "tmp")}

	for _, tool := range hostprofile.Tools() {
		e, _, err := hostEnv(c, tool, repoDir, true)
		if err != nil {
			t.Fatal(err)
		}
		for name, p := range map[string]string{"repo": e.Repo, "state": e.StateDir, "tmp": e.TmpDir, "socket": e.Socket} {
			if strings.Contains(p, "/link/") {
				t.Errorf("%s path %s was not resolved", name, p)
			}
		}
		p, err := hostprofile.Generate(tool, e, hostprofile.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := hostprofile.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	in := hostprofile.Input{Envs: map[hostprofile.Tool]hostprofile.Env{}, Read: os.ReadFile}
	for _, tool := range hostprofile.Tools() {
		e, _, err := hostEnv(c, tool, repoDir, false)
		if err != nil {
			t.Fatal(err)
		}
		in.Envs[tool], in.Repo = e, e.Repo
	}
	rep := hostprofile.Check(in)
	if rep.Fails() != 0 {
		var b strings.Builder
		rep.Write(&b)
		t.Errorf("check fails right after setup:\n%s", b.String())
	}
}

func TestToolRootsOfAHomeInstall(t *testing.T) {
	home := resolved(t.TempDir())
	pkg := filepath.Join(home, ".nvm", "lib", "node_modules", "codex")
	if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(home, ".nvm", "bin", "node")
	if err := os.MkdirAll(filepath.Dir(node), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(pkg, "bin", "codex.js")
	for p, body := range map[string]string{filepath.Join(pkg, "package.json"): "{}", node: "", entry: "#!" + node + "\n"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := toolRoots(entry, home), []string{pkg, node}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// Outside home nothing is added: the profile does not deny it.
	if got := toolRoots(entry, filepath.Join(home, "elsewhere")); len(got) != 0 {
		t.Errorf("outside home: got %v", got)
	}
}

// A strict hostEnv (setup, run) refuses an srt older than the minimum or one that names no version, saying how to
// update it; a lax one (check) reports the problem on the Env instead.
func TestHostEnvRefusesOldSRT(t *testing.T) {
	repoDir := t.TempDir()
	if out, err := exec.Command("git", "-C", repoDir, "init", "-q", ".").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	bin := t.TempDir()
	for _, n := range []string{"claude", "emu-taskctl"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := &config.Config{ExeDir: bin, StateDir: t.TempDir(), TmpDir: t.TempDir()}
	for _, out := range []string{"0.0.60", "srt"} {
		if err := os.WriteFile(filepath.Join(bin, "srt"), []byte("#!/bin/sh\necho "+out+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, _, err := hostEnv(c, hostprofile.Claude, repoDir, true)
		if err == nil || !strings.Contains(err.Error(), "npm install -g @anthropic-ai/sandbox-runtime@latest") {
			t.Errorf("srt printing %q: strict hostEnv error = %v, want a refusal naming the update", out, err)
		}
		e, _, err := hostEnv(c, hostprofile.Claude, repoDir, false)
		if err != nil || e.SRTProblem == "" {
			t.Errorf("srt printing %q: lax hostEnv = %q, %v; want the problem recorded", out, e.SRTProblem, err)
		}
	}
}

// A tool that does not act on the terminal's Ctrl-C must not trap the owner: the first press is left to the tool, a
// second within three seconds ends it.
func TestRunUnderSRTEndsAToolOnASecondCtrlC(t *testing.T) {
	p := hostprofile.Profile{Argv: []string{"sh", "-c", "trap '' INT; sleep 60"}}
	done := make(chan error, 1)
	go func() { done <- runUnderSRT(p, t.TempDir(), nil, filepath.Join(t.TempDir(), "tool.log")) }()
	time.Sleep(500 * time.Millisecond)
	self := syscall.Getpid()
	_ = syscall.Kill(self, syscall.SIGINT)
	select {
	case err := <-done:
		t.Fatalf("one Ctrl-C ended a tool that ignores it: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	_ = syscall.Kill(self, syscall.SIGINT)
	select {
	case err := <-done:
		if err == nil {
			t.Error("the tool was ended by a signal; want a non-zero exit")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a second Ctrl-C did not end the tool")
	}
}
