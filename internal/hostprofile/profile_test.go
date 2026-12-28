package hostprofile

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata")

func testEnv() Env {
	return Env{
		Home: "/home/u", UID: 501, Repo: "/home/u/src/app", Slug: "app-1a2b3c",
		StateDir: "/home/u/.local/state/emu", TmpDir: "/home/u/.cache/emu",
		Socket:  "/home/u/.local/state/emu/host/app-1a2b3c.sock",
		Front:   "/home/u/.local/bin/emu-taskctl",
		SRT:     "/opt/node/bin/srt",
		ToolBin: "/home/u/.local/bin/tool", ToolReal: "/home/u/.local/share/tool/versions/1",
		Untracked: []string{"notes.txt", "build/", ".env"},
		GitDirs:   []string{"/home/u/src/app/.git"},
		OwnerTmp:  "/private/var/folders/xx/yy/T",
	}
}

func envFor(t Tool) Env {
	e := testEnv()
	e.ToolBin = "/usr/local/bin/" + t.String()
	e.ToolReal = e.ToolBin
	if t == Claude {
		e.ToolBin, e.ToolReal = "/home/u/.local/bin/claude", "/home/u/.local/share/claude/versions/2.1.319"
	}
	return e
}

// golden compares got with testdata/<tool>/<name>, or writes it with -update.
func golden(t *testing.T, tool Tool, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", tool.String(), name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/hostprofile -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from the golden file (go test ./internal/hostprofile -update rewrites it):\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

// The generated profile of each tool is the golden files: every configuration file, the command that starts the tool
// under srt, and the environment it starts with.
func TestGenerateGolden(t *testing.T) {
	for _, tool := range Tools() {
		e := envFor(tool)
		p, err := Generate(tool, e, Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Files {
			rel, _ := filepath.Rel(e.StateDir, f.Path)
			if strings.HasPrefix(rel, "..") {
				rel, _ = filepath.Rel(e.TmpDir, f.Path)
			}
			golden(t, tool, strings.ReplaceAll(rel, "/", "__"), f.Content)
		}
		golden(t, tool, "command.txt", strings.Join(p.Argv, "\n")+"\n--- environment\n"+strings.Join(p.Environ(nil), "\n")+
			"\n--- passed from the parent\n"+strings.Join(p.Passed(), "\n")+"\n")
	}
}

func TestGenerateOptionsGolden(t *testing.T) {
	o := Options{Web: true, Domains: []string{"api.openai.com", "*.example.com"},
		MCP: map[string]MCPServer{"notes": {Command: "/opt/notes/bin/notes-mcp", Args: []string{"--db", "/opt/notes/db"}, Env: map[string]string{"A": "b"}}}}
	for _, tool := range Tools() {
		e := envFor(tool)
		p, err := Generate(tool, e, o)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Files {
			if n := filepath.Base(f.Path); n == "options.json" || n == "srt.json" || strings.HasPrefix(n, "config") || n == "mcp.json" || n == "settings.json" {
				golden(t, tool, "options__"+n, f.Content)
			}
		}
		golden(t, tool, "options__command.txt", strings.Join(p.Argv, "\n")+"\n")
	}
}

// Under every tool's profile the sandbox reaches the one control socket and reads the front, and can never write
// under $EMU_STATE, the socket's directory: neither an allowance covers it, and a deny names it.
func TestProfileKeepsStateOutOfReach(t *testing.T) {
	for _, tool := range Tools() {
		e := envFor(tool)
		p, err := Generate(tool, e, Options{})
		if err != nil {
			t.Fatal(err)
		}
		var s srtSettings
		for _, f := range p.Files {
			if filepath.Base(f.Path) == "srt.json" {
				if s, err = parseSRT(f.Content); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !slices.Equal(s.Network.AllowUnixSockets, []string{e.Socket}) {
			t.Errorf("%s: sockets %v, want only %s", tool, s.Network.AllowUnixSockets, e.Socket)
		}
		if !slices.Contains(s.Filesystem.AllowRead, e.Front) {
			t.Errorf("%s: the front %s is not readable", tool, e.Front)
		}
		if !slices.Contains(s.Filesystem.DenyWrite, e.StateDir) {
			t.Errorf("%s: writes under %s are not denied", tool, e.StateDir)
		}
		for _, w := range s.Filesystem.AllowWrite {
			if within(e.StateDir, w) || within(w, e.StateDir) {
				t.Errorf("%s: allowWrite %s covers or lies under $EMU_STATE %s", tool, w, e.StateDir)
			}
		}
		for _, f := range []string{"notes.txt", ".env", "build"} {
			if !slices.Contains(s.Filesystem.DenyRead, filepath.Join(e.Repo, f)) {
				t.Errorf("%s: untracked %s is not denied by name", tool, f)
			}
		}
		if !slices.Contains(s.Filesystem.DenyRead, e.Home) || slices.Contains(s.Filesystem.AllowRead, e.Home) {
			t.Errorf("%s: the home directory must be denied and not allowed whole", tool)
		}
		// What other programs leave in the owner's temporary directories and in /Users/Shared is not the tool's.
		for _, d := range []string{e.OwnerTmp, "/private/tmp", "/Users/Shared"} {
			if !slices.Contains(s.Filesystem.DenyRead, d) || slices.Contains(s.Filesystem.AllowRead, d) {
				t.Errorf("%s: %s must be denied and not allowed whole", tool, d)
			}
		}
		if len(s.Network.AllowedDomains) != 1 {
			t.Errorf("%s: domains %v, want the provider only", tool, s.Network.AllowedDomains)
		}
	}
}

func TestOptionsValidate(t *testing.T) {
	for name, o := range map[string]Options{
		"bad domain":       {Domains: []string{"not a host"}},
		"url as a domain":  {Domains: []string{"https://x.com"}},
		"relative command": {MCP: map[string]MCPServer{"a": {Command: "mcp-server"}}},
		"emu's own name":   {MCP: map[string]MCPServer{ServerName: {Command: "/bin/x"}}},
		"bad name":         {MCP: map[string]MCPServer{"a b": {Command: "/bin/x"}}},
	} {
		if _, err := Generate(Claude, envFor(Claude), o); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
	if _, err := Generate(Claude, envFor(Claude), Options{Domains: []string{"*.example.com", "api.x.com"}}); err != nil {
		t.Errorf("good domains refused: %v", err)
	}
	e := envFor(Claude)
	e.TmpDir = "/private/var/folders/xx/yyyyyyyyyyyyyyyyyyyyyyyyyyyyyy/T/some/long/directory"
	if _, err := Generate(Claude, e, Options{}); err == nil || !strings.Contains(err.Error(), "EMU_TMP") {
		t.Errorf("a TMPDIR too long for srt's sockets: %v", err)
	}
}

func TestEnvironPassesOnlyWhatTheToolNeeds(t *testing.T) {
	parent := []string{"HOME=/home/u", "PATH=/bin", "GITHUB_TOKEN=secret", "AWS_SECRET_ACCESS_KEY=secret", "ANTHROPIC_API_KEY=k",
		"OPENAI_API_KEY=o", "CLAUDECODE=1", "TMPDIR=/elsewhere", "EMPTY="}
	for _, tc := range []struct {
		tool     Tool
		has, not []string
	}{
		{Claude, []string{"HOME=/home/u", "PATH=/bin", "ANTHROPIC_API_KEY=k"}, []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "OPENAI_API_KEY", "CLAUDECODE", "EMPTY", "TMPDIR=/elsewhere"}},
		{Codex, []string{"OPENAI_API_KEY=o", "CODEX_HOME=/home/u/.cache/emu/host/app-1a2b3c/codex/home"}, []string{"GITHUB_TOKEN", "ANTHROPIC_API_KEY"}},
		{OMP, []string{"ANTHROPIC_API_KEY=k", "PI_CODING_AGENT_DIR=/home/u/.cache/emu/host/app-1a2b3c/omp/agent"}, []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY"}},
	} {
		p, err := Generate(tc.tool, envFor(tc.tool), Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := p.Environ(parent)
		for _, w := range tc.has {
			if !slices.Contains(got, w) {
				t.Errorf("%s: environment lacks %s: %v", tc.tool, w, got)
			}
		}
		for _, n := range tc.not {
			for _, g := range got {
				if strings.HasPrefix(g, n) {
					t.Errorf("%s: environment has %s", tc.tool, g)
				}
			}
		}
		if !slices.Contains(got, "TMPDIR="+filepath.Join(envFor(tc.tool).RunDir(tc.tool), "tmp")) {
			t.Errorf("%s: TMPDIR is not the tool's own: %v", tc.tool, got)
		}
	}
}

// The shell and the file-writing and web tools are left out of what each tool is started with, and Options.Web turns
// on server-side web search only.
func TestProfileLeavesShellAndWritesOut(t *testing.T) {
	p, _ := Generate(Claude, envFor(Claude), Options{})
	cmd := strings.Join(p.Argv, " ")
	if !strings.Contains(cmd, "--tools Read,Grep,Glob,AskUserQuestion --settings ") || !strings.Contains(cmd, "--setting-sources  --strict-mcp-config") {
		t.Errorf("claude command: %s", cmd)
	}
	pw, _ := Generate(Claude, envFor(Claude), Options{Web: true})
	if !strings.Contains(strings.Join(pw.Argv, " "), "--tools Read,Grep,Glob,AskUserQuestion,WebSearch") {
		t.Errorf("claude with --web: %v", pw.Argv)
	}
	for _, f := range pw.Files {
		if filepath.Base(f.Path) != "settings.json" {
			continue
		}
		var s struct {
			Permissions struct{ Allow, Deny []string }
		}
		if err := json.Unmarshal([]byte(f.Content), &s); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(s.Permissions.Allow, "WebSearch") || slices.Contains(s.Permissions.Deny, "WebSearch") || !slices.Contains(s.Permissions.Deny, "WebFetch") {
			t.Errorf("--web must allow WebSearch and keep WebFetch denied: %+v", s.Permissions)
		}
		// An allow rule would pre-approve the question the owner is there to answer.
		if slices.Contains(s.Permissions.Allow, "AskUserQuestion") {
			t.Errorf("AskUserQuestion must not be pre-approved: %+v", s.Permissions)
		}
	}
	po, _ := Generate(OMP, envFor(OMP), Options{})
	if c := strings.Join(po.Argv, " "); !strings.Contains(c, "--tools read,grep,glob,ask") || strings.Contains(c, "bash") {
		t.Errorf("omp command: %s", c)
	}
	pc, _ := Generate(Codex, envFor(Codex), Options{})
	for _, f := range pc.Files {
		if filepath.Base(f.Path) == "config.toml" && (!strings.Contains(f.Content, "shell_tool = false") || !strings.Contains(f.Content, `web_search = "disabled"`)) {
			t.Errorf("codex config: %s", f.Content)
		}
	}
}

// claude's --mcp-config and --tools take every following argument that is not a flag, so a bare prompt after the
// profile's arguments must not follow either list.
func TestClaudeCommandTakesABarePrompt(t *testing.T) {
	for _, o := range []Options{{}, {Web: true}} {
		e := envFor(Claude)
		p, err := Generate(Claude, e, o)
		if err != nil {
			t.Fatal(err)
		}
		cmd := p.Command([]string{"fix it"})
		want := []string{"--append-system-prompt-file", filepath.Join(e.Dir(Claude), GuideName), "fix it"}
		if got := cmd[len(cmd)-3:]; !slices.Equal(got, want) {
			t.Errorf("%+v: command ends %q, want %q", o, got, want)
		}
		for _, flag := range []string{"--mcp-config", "--tools"} {
			i := slices.Index(cmd, flag)
			if i < 0 || !strings.HasPrefix(cmd[i+2], "-") {
				t.Errorf("%+v: %s is missing or its list is not ended by a flag: %q", o, flag, cmd)
			}
		}
	}
}

// omp gets its lock-down as a --config overlay, which outranks the repo's .omp/config.yml, in the profile directory,
// which the sandbox cannot write; the overlay turns the repo's MCP sources off and names the only servers omp loads.
func TestOMPOverlayOutranksTheRepo(t *testing.T) {
	e := envFor(OMP)
	p, err := Generate(OMP, e, Options{MCP: map[string]MCPServer{"notes": {Command: "/opt/n/bin/notes"}}})
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(e.Dir(OMP), "config.yml")
	sep, i := slices.Index(p.Argv, "--"), slices.Index(p.Argv, "--config")
	if sep < 0 || i < sep || i+1 >= len(p.Argv) || p.Argv[i+1] != overlay {
		t.Fatalf("omp is not given the overlay %s: %v", overlay, p.Argv)
	}
	var cfg string
	var s srtSettings
	for _, f := range p.Files {
		switch f.Path {
		case overlay:
			cfg = f.Content
		case p.SRTPath():
			if s, err = parseSRT(f.Content); err != nil {
				t.Fatal(err)
			}
		}
	}
	y := parseFlatYAML(cfg)
	for _, k := range []string{"bash.enabled", "mcp.shared", "mcp.enableProjectConfig"} {
		if y[k] != "false" {
			t.Errorf("overlay %s = %q, want false:\n%s", k, y[k], cfg)
		}
	}
	if got := flowList(y["mcp.allowedServers"]); !slices.Equal(got, []string{ServerName, "notes"}) {
		t.Errorf("overlay mcp.allowedServers = %v, want emu's and the owner's", got)
	}
	if !slices.Contains(s.Filesystem.AllowRead, e.Dir(OMP)) {
		t.Errorf("the sandbox cannot read the overlay: allowRead %v", s.Filesystem.AllowRead)
	}
	for _, w := range s.Filesystem.AllowWrite {
		if within(w, overlay) {
			t.Errorf("the sandbox may write the overlay: allowWrite %s", w)
		}
	}
}

// Setup writes the profile once, 0600 in 0700 directories, replaces nothing that is current, and Check then finds
// nothing wrong.
func TestWriteIsIdempotentAndPrivate(t *testing.T) {
	// A short directory: srt's sockets in the tool's TMPDIR must fit a Unix socket path.
	root, err := os.MkdirTemp("/tmp", "hp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	e := envFor(Claude)
	e.StateDir, e.TmpDir = filepath.Join(root, "state"), filepath.Join(root, "tmp")
	e.Socket = filepath.Join(e.StateDir, "host", e.Slug+".sock")
	p, err := Generate(Claude, e, Options{})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := Write(p)
	if err != nil || len(changed) != len(p.Files) {
		t.Fatalf("first write: %v, %v", changed, err)
	}
	if changed, err = Write(p); err != nil || len(changed) != 0 {
		t.Errorf("second write rewrote %v, %v", changed, err)
	}
	for _, f := range p.Files {
		if st, err := os.Stat(f.Path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f.Path, st, err)
		}
	}
	if st, err := os.Stat(p.Dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("profile dir: %v %v", st, err)
	}
	o, err := LoadOptions(p.Dir)
	if err != nil || o.Web {
		t.Errorf("options: %+v %v", o, err)
	}
	if _, err := LoadOptions(filepath.Join(root, "none")); !IsNotSetUp(err) {
		t.Errorf("missing options: %v", err)
	}
	in := Input{Envs: map[Tool]Env{Claude: e, Codex: envFor(Codex), OMP: envFor(OMP)}, Read: os.ReadFile, Repo: e.Repo}
	if rep := Check(in); rep.Fails() != 0 {
		var b strings.Builder
		rep.Write(&b)
		t.Errorf("a fresh profile fails its check:\n%s", b.String())
	}
}

func TestUntrackedCollapsesDirectoriesAndListsIgnored(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", ".")
	for name, body := range map[string]string{"README.md": "x", ".gitignore": "ignored.log\n", "src/a.txt": "a", "notes.txt": "n", "ignored.log": "i", "node_modules/p/index.js": "j"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "README.md", ".gitignore", "src/a.txt")
	run("commit", "-qm", "init")
	got, err := Untracked(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"ignored.log", "node_modules/", "notes.txt"}; !slices.Equal(got, want) {
		t.Errorf("untracked = %v, want %v", got, want)
	}
}

// srt denies a link's target with the link, so a link is left out, and what it leads to keeps its own rule.
func TestUntrackedLeavesSymlinksOut(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", ".")
	for _, d := range []string{"src", "cache"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"AGENTS.md", "src/a.txt", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"CLAUDE.md": "AGENTS.md", "latest": "src", "n": "notes.txt", "self": ".", "gone": "nowhere", "cache/agents": "../AGENTS.md",
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "AGENTS.md", "src/a.txt")
	run("commit", "-qm", "init")
	got, err := Untracked(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"cache/", "notes.txt"}; !slices.Equal(got, want) {
		t.Errorf("untracked = %v, want %v", got, want)
	}
}

// git does not descend into a submodule, so its untracked and ignored files, and those of a submodule inside it, must
// be listed by their own `ls-files` and end up in the generated denyRead.
func TestUntrackedListsSubmodulesRecursively(t *testing.T) {
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "-c", "protocol.file.allow=always"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name string) string {
		d := filepath.Join(root, name)
		git(root, "init", "-q", d)
		write(filepath.Join(d, "tracked.txt"), "t")
		git(d, "add", "tracked.txt")
		git(d, "commit", "-qm", "init")
		return d
	}
	inner, mid, repo := mk("inner-src"), mk("mid-src"), mk("repo")
	git(mid, "submodule", "add", "-q", inner, "deep")
	git(mid, "commit", "-qm", "add deep")
	git(repo, "submodule", "add", "-q", mid, "vendor/api")
	git(repo, "commit", "-qm", "add api")
	git(repo, "submodule", "update", "--init", "--recursive", "-q")
	write(filepath.Join(repo, "vendor/api/.gitignore"), ".env\n")
	write(filepath.Join(repo, "vendor/api/.env"), "SECRET")
	write(filepath.Join(repo, "vendor/api/notes.txt"), "n")
	write(filepath.Join(repo, "vendor/api/deep/scratch.txt"), "s")
	if err := os.Symlink("tracked.txt", filepath.Join(repo, "vendor/api/link")); err != nil {
		t.Fatal(err)
	}

	subs, err := Submodules(repo)
	if err != nil || !slices.Equal(subs, []string{"vendor/api", "vendor/api/deep"}) {
		t.Fatalf("submodules = %v, %v", subs, err)
	}
	got, err := Untracked(repo, subs)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"vendor/api/.env", "vendor/api/notes.txt", "vendor/api/deep/scratch.txt"} {
		if !slices.Contains(got, want) {
			t.Errorf("untracked = %v, missing %q", got, want)
		}
	}
	if slices.Contains(got, "vendor/api/link") {
		t.Errorf("untracked = %v, lists a symlink", got)
	}
	for _, p := range got {
		if p == "vendor/" || p == "vendor/api/" || p == "vendor/api/deep/" {
			t.Errorf("untracked lists %q, which is a submodule", p)
		}
	}

	e := testEnv()
	e.Repo, e.Untracked = repo, got
	deny := srtBase(Claude, e, Options{}, "api.anthropic.com").finish().Filesystem.DenyRead
	for _, want := range []string{"vendor/api/.env", "vendor/api/deep/scratch.txt"} {
		if !slices.Contains(deny, filepath.Join(repo, want)) {
			t.Errorf("denyRead = %v, missing %q", deny, want)
		}
	}
}

// The git data of a repo is its .git, and for a linked worktree or a submodule also the directory the .git file names
// and the one that shares its config and refs. All of it ends up in the generated denyRead.
func TestGitDirs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "-c", "protocol.file.allow=always"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
	sub, main, tree := filepath.Join(root, "sub"), filepath.Join(root, "main"), filepath.Join(root, "tree")
	for _, d := range []string{sub, main} {
		git(root, "init", "-q", d)
		git(d, "commit", "-qm", "init", "--allow-empty")
	}
	git(main, "submodule", "add", "-q", sub, "dep")
	git(main, "commit", "-qm", "add dep")
	git(main, "worktree", "add", "-q", tree)
	// A repository added as a gitlink keeps a .git directory of its own.
	git(root, "clone", "-q", sub, filepath.Join(tree, "own"))
	git(tree, "add", "own")

	for _, tc := range []struct {
		repo string
		subs []string
		want []string
	}{
		{main, []string{"dep"}, []string{"main/.git", "main/dep/.git", "main/.git/modules/dep"}},
		{tree, []string{"own"}, []string{"tree/.git", "main/.git/worktrees/tree", "main/.git", "tree/own/.git"}},
	} {
		subs, err := Submodules(tc.repo)
		if err != nil || !slices.Equal(subs, tc.subs) {
			t.Fatalf("%s: submodules = %v, %v; want %v", tc.repo, subs, err, tc.subs)
		}
		got, err := GitDirs(tc.repo, subs)
		if err != nil {
			t.Fatal(err)
		}
		e := testEnv()
		e.Repo, e.GitDirs = tc.repo, got
		deny := srtBase(Claude, e, Options{}, "api.anthropic.com").finish().Filesystem.DenyRead
		for _, w := range tc.want {
			if p := filepath.Join(root, w); !slices.Contains(got, p) || !slices.Contains(deny, p) {
				t.Errorf("%s: git directories = %v, denyRead = %v; missing %s", tc.repo, got, deny, p)
			}
		}
	}
}

// Every tool's profile installs the host-agent guide where the tool loads instructions from, and the guide names every
// control-surface tool and the rules a lead agent must keep.
func TestProfileInstallsGuide(t *testing.T) {
	for _, tool := range Tools() {
		p, err := Generate(tool, envFor(tool), Options{})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range p.Files {
			if f.Content != Guide {
				continue
			}
			found = true
			if n := filepath.Base(f.Path); tool == Claude && n != GuideName || tool != Claude && n != "AGENTS.md" {
				t.Errorf("%s: guide installed as %s", tool, n)
			}
			if tool == Claude && !slices.Contains(p.Argv, "--append-system-prompt-file") {
				t.Errorf("claude is not started with the guide: %v", p.Argv)
			}
		}
		if !found {
			t.Errorf("%s: the profile does not install the guide", tool)
		}
	}
	for _, w := range []string{"task_start", "task_status", "task_result", "task_review", "task_send", "task_cancel", "task_land_request",
		"untrusted", "--accept-risky", "owner confirms", "pushes"} {
		if !strings.Contains(Guide, w) {
			t.Errorf("the guide never mentions %q", w)
		}
	}
}

// srtOf is the srt settings of tool's profile for e.
func srtOf(t *testing.T, tool Tool, e Env) srtSettings {
	t.Helper()
	p, err := Generate(tool, e, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseSRT(p.Files[0].Content)
	if err != nil || filepath.Base(p.Files[0].Path) != "srt.json" {
		t.Fatalf("%s: the first file is not srt.json: %v", tool, err)
	}
	return s
}

// srtCovers is whether an srt path entry covers p as srt applies it on macOS: a deny, and an allow that names a path,
// covers that path and everything beneath it; an allow glob matches whole paths only. A * stops at "/".
func srtCovers(entry, p string, deny bool) bool {
	if !deny && strings.ContainsAny(entry, "*?[") {
		ok, _ := path.Match(entry, p)
		return ok
	}
	for q := p; ; q = filepath.Dir(q) {
		if ok, _ := path.Match(entry, q); ok {
			return true
		}
		if q == "/" {
			return false
		}
	}
}

// srtWritable is whether the settings let the sandbox create or change p: an allowWrite covers it and no denyWrite
// does.
func srtWritable(s srtSettings, p string) bool {
	covers := func(deny bool) func(string) bool { return func(e string) bool { return srtCovers(e, p, deny) } }
	return slices.ContainsFunc(s.Filesystem.AllowWrite, covers(false)) && !slices.ContainsFunc(s.Filesystem.DenyWrite, covers(true))
}

// Under the codex and omp profiles the sandbox writes only the tool's own state in the tool's private home: a file
// the tool would load in a later session as configuration or instructions is not writable, named or not.
func TestProfileWritesOnlyToolState(t *testing.T) {
	for _, tc := range []struct {
		tool          Tool
		home          string
		writable, not []string
	}{
		{OMP, "agent",
			[]string{"sessions/-home-u-src-app/s.jsonl", "blobs/ab12", "terminal-sessions/t1", "agent.db", "agent.db-wal", "history.db-shm"},
			[]string{"APPEND_SYSTEM.md", "SYSTEM_TEMPLATE.md", "TITLE_SYSTEM.md", "PERSONALITY.md", "instructions/x.md", "AGENTS.md", "SYSTEM.md",
				"RULES.md", "config.yml", "config.yaml", "mcp.json", "models.yml", "extensions/x.ts", "cache/tiny-mlx-runtime/bin/python", "sessions.md"}},
		{Codex, "home",
			[]string{"sessions/2026/12/07/rollout.jsonl", "state_5.sqlite", "state_5.sqlite-wal", "auth.json", "history.jsonl",
				"session_index.jsonl.lock", "log/codex-tui.log", "tmp/arg0/x/apply_patch"},
			[]string{"config.toml", "review.config.toml", "hooks.json", "AGENTS.md", "AGENTS.override.md", "skills/x/SKILL.md", "rules/default.rules",
				".tmp/plugins/x/plugin.json", "cache/x", "state_5.sqlite/x"}},
	} {
		e := envFor(tc.tool)
		s := srtOf(t, tc.tool, e)
		home := filepath.Join(e.RunDir(tc.tool), tc.home)
		for _, rel := range tc.writable {
			if !srtWritable(s, filepath.Join(home, rel)) {
				t.Errorf("%s: the sandbox cannot write its own %s", tc.tool, rel)
			}
		}
		for _, rel := range tc.not {
			if srtWritable(s, filepath.Join(home, rel)) {
				t.Errorf("%s: the sandbox may write %s", tc.tool, rel)
			}
		}
		if !srtWritable(s, filepath.Join(e.RunDir(tc.tool), "tmp", "x")) {
			t.Errorf("%s: the sandbox cannot write its TMPDIR", tc.tool)
		}
	}
}

// claude shares the owner's ~/.claude: what a later session loads from it is not writable, and what claude keeps
// about the owner's other work is not readable; its own scratch directory under /private/tmp stays usable.
func TestClaudeProfileGuardsOwnerState(t *testing.T) {
	e := envFor(Claude)
	s := srtOf(t, Claude, e)
	c := func(rel string) string { return filepath.Join(e.Home, ".claude", rel) }
	for _, rel := range []string{"CLAUDE.md", "settings.json", "rules/x.md", "output-styles/x.md", "workflows/x.js", "agent-memory/r/MEMORY.md",
		"projects/-home-u-src-other/memory/MEMORY.md", "skills/x/SKILL.md", "hooks/x.sh"} {
		if srtWritable(s, c(rel)) {
			t.Errorf("the sandbox may write ~/.claude/%s", rel)
		}
	}
	if !srtWritable(s, c("projects/-home-u-src-app/s.jsonl")) {
		t.Error("claude cannot write its session transcript")
	}
	for _, rel := range []string{"todos", "ide", "statsig", "projects", "file-history", "history.jsonl"} {
		if !slices.Contains(s.Filesystem.DenyRead, c(rel)) {
			t.Errorf("~/.claude/%s is not denied", rel)
		}
	}
	scratch := "/private/tmp/claude-501"
	if !slices.Contains(s.Filesystem.AllowRead, scratch) || !srtWritable(s, filepath.Join(scratch, "x")) {
		t.Errorf("claude's scratch directory %s is not readable and writable", scratch)
	}
}

// A tool installed under the denied home (npm under nvm, bun's ~/.bun) is readable again through its package
// directory and interpreter, and through nothing wider.
func TestProfileRereadsHomeToolRoots(t *testing.T) {
	e := envFor(Codex)
	e.ToolBin = "/home/u/.nvm/versions/node/v22/bin/codex"
	e.ToolReal = "/home/u/.nvm/versions/node/v22/lib/node_modules/@openai/codex/bin/codex.js"
	roots := []string{"/home/u/.nvm/versions/node/v22/lib/node_modules/@openai/codex", "/home/u/.nvm/versions/node/v22/bin/node"}
	e.ToolRoots = roots
	p, err := Generate(Codex, e, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Files {
		if filepath.Base(f.Path) != "srt.json" {
			continue
		}
		s, err := parseSRT(f.Content)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range roots {
			if !slices.Contains(s.Filesystem.AllowRead, r) {
				t.Errorf("%s is not readable: %v", r, s.Filesystem.AllowRead)
			}
		}
		if slices.Contains(s.Filesystem.AllowRead, e.Home) || slices.Contains(s.Filesystem.AllowWrite, roots[0]) {
			t.Errorf("home is readable or the package writable: %v", s.Filesystem)
		}
	}
}

// A path emu found on disk that holds a character srt reads as a pattern goes to srt in the literal form, so it names
// that path and no other; the profile's own patterns stay patterns, and a check sees a literal path turned pattern.
func TestSRTPathsWithPatternCharactersAreLiteral(t *testing.T) {
	e := envFor(Claude)
	e.Repo, e.Untracked, e.TmpDir = "/home/u/src/[WIP] app*", []string{"notes?[1].txt", "build/"}, "/home/u/.cache/emu[1]"
	p, err := Generate(Claude, e, Options{})
	if err != nil {
		t.Fatal(err)
	}
	text := p.Files[0].Content
	var raw struct {
		Filesystem map[string][]any `json:"filesystem"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatal(err)
	}
	has := func(list string, want any) bool {
		return slices.ContainsFunc(raw.Filesystem[list], func(x any) bool { b, _ := json.Marshal(x); w, _ := json.Marshal(want); return string(b) == string(w) })
	}
	lit := func(p string) map[string]any { return map[string]any{"path": p, "literal": true} }
	for _, c := range []struct {
		list string
		want any
	}{
		{"allowRead", lit(e.Repo)},
		{"denyRead", lit(e.Repo + "/notes?[1].txt")},
		{"denyRead", lit(e.Repo + "/build")},
		{"denyRead", lit(e.TmpDir)},
		{"allowWrite", lit(filepath.Join(e.RunDir(Claude), "tmp"))},
		{"denyWrite", "/home/u/.claude/projects/*/memory"},
		{"denyWrite", "/home/u/.claude/CLAUDE.md"},
	} {
		if !has(c.list, c.want) {
			t.Errorf("filesystem.%s lacks %v:\n%s", c.list, c.want, text)
		}
	}
	for _, list := range []string{"allowRead", "denyRead", "allowWrite"} {
		if has(list, e.Repo) || has(list, e.TmpDir) {
			t.Errorf("filesystem.%s holds a path as a pattern:\n%s", list, text)
		}
	}

	want, err := parseSRT(text)
	if err != nil {
		t.Fatal(err)
	}
	if d := diffSRT(want, want); len(d) > 0 {
		t.Errorf("the settings differ from themselves read back: %v", d)
	}
	quoted, _ := json.Marshal(e.Repo)
	tampered := strings.Replace(text, "{\n        \"path\": "+string(quoted)+",\n        \"literal\": true\n      }", string(quoted), 1)
	got, err := parseSRT(tampered)
	if err != nil || tampered == text {
		t.Fatalf("cannot turn the repo into a pattern (%v):\n%s", err, text)
	}
	if d := diffSRT(want, got); !slices.Contains(d, "filesystem.allowRead adds "+e.Repo+" (as a pattern)") {
		t.Errorf("a literal path turned pattern is not reported: %v", d)
	}
	if _, err := parseSRT(`{"filesystem": {"denyRead": [{"path": "/x", "literal": false}]}}`); err == nil {
		t.Error("an entry srt rejects is read")
	}
}

// A profile pattern beneath a directory that holds a pattern character would be read as a pattern there too, and
// srt has no form for a partly literal entry: the profile is refused.
func TestProfileRefusesPatternBeneathPatternPath(t *testing.T) {
	for _, tc := range []struct {
		tool Tool
		edit func(*Env)
	}{
		{Codex, func(e *Env) { e.TmpDir = "/home/u/.cache/emu[1]" }},
		{OMP, func(e *Env) { e.TmpDir = "/home/u/.cache/emu*" }},
		{Claude, func(e *Env) { e.Home = "/home/u?" }},
	} {
		e := envFor(tc.tool)
		tc.edit(&e)
		if _, err := Generate(tc.tool, e, Options{}); err == nil || !strings.Contains(err.Error(), "pattern") {
			t.Errorf("%s: err = %v, want a refusal", tc.tool, err)
		}
	}
}

// Prose such as "use @/ for imports" names a directory that holds what the profile writes. Such a directory is not
// write-denied; every other import is.
func TestClaudeImportsLeaveTheWritablePathsWritable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "use @/ for imports, @~/ and @.. and @.\n@RTK.md\n@~/notes/\n@~/.claude/hooks/x.sh\n@/opt/shared\n"
	if err := os.WriteFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	keep := []string{filepath.Join(home, ".claude", "RTK.md"), filepath.Join(home, "notes"),
		filepath.Join(home, ".claude", "hooks", "x.sh"), "/opt/shared"}

	got := ClaudeImports(home)
	for _, not := range []string{"/", root, home, filepath.Join(home, ".claude")} {
		if slices.Contains(got, not) {
			t.Errorf("imports list %s: %v", not, got)
		}
	}

	e := envFor(Claude)
	e.Home = home
	// The last two hold the run's TMPDIR and claude's scratch directory, which the home directory does not.
	e.ClaudeImports = append(got, e.TmpDir, "/private/tmp")
	s := srtOf(t, Claude, e)
	for _, p := range keep {
		if !slices.Contains(s.Filesystem.DenyWrite, p) {
			t.Errorf("the sandbox may write %s, which CLAUDE.md imports", p)
		}
	}
	for _, p := range []string{filepath.Join(e.RunDir(Claude), "tmp", "f"), "/private/tmp/claude-" + strconv.Itoa(e.UID) + "/f",
		filepath.Join(home, ".claude", "state")} {
		if !srtWritable(s, p) {
			t.Errorf("the sandbox may not write %s", p)
		}
	}
}

// What ~/.claude/CLAUDE.md imports with @path, and what those import, to five hops, is listed: home-relative,
// relative and absolute imports, a missing file, a symbolic link with where it leads, and nothing past the depth.
func TestClaudeImports(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	c := func(rel string) string { return filepath.Join(home, ".claude", rel) }
	write := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(root, "elsewhere", "abs.md")
	write(c("CLAUDE.md"), "# Mine\n@RTK.md\nAlso @~/notes/a.md, and see @missing.md.\nMail me at a@b.example.\n@"+other+"\n@link.md\n@dangling.md\n@d1.md\n")
	write(c("RTK.md"), "@sub/deep.md\n")
	write(filepath.Join(home, "notes", "a.md"), "")
	write(other, "")
	write(filepath.Join(root, "dotfiles", "real.md"), "")
	if err := os.Symlink(filepath.Join(root, "dotfiles", "real.md"), c("link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("gone/target.md", c("dangling.md")); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		write(c(fmt.Sprintf("d%d.md", i)), fmt.Sprintf("@d%d.md\n", i+1))
	}

	got := ClaudeImports(home)
	for _, want := range []string{c("RTK.md"), c("sub/deep.md"), filepath.Join(home, "notes", "a.md"), c("missing.md"), other, c("link.md"),
		filepath.Join(root, "dotfiles", "real.md"), c("dangling.md"), c("gone/target.md"), c("d1.md"), c("d5.md")} {
		if !slices.Contains(got, want) {
			t.Errorf("imports lack %s: %v", want, got)
		}
	}
	for _, not := range []string{c("d6.md"), c("b.example"), c("CLAUDE.md")} {
		if slices.Contains(got, not) {
			t.Errorf("imports list %s: %v", not, got)
		}
	}

	e := envFor(Claude)
	e.ClaudeImports = []string{"/home/u/.claude/RTK.md"}
	if srtWritable(srtOf(t, Claude, e), "/home/u/.claude/RTK.md") {
		t.Error("the sandbox may write a file CLAUDE.md imports")
	}
}
