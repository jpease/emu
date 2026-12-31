package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/sys"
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
		if want := []string{filepath.Join(e.Repo, ".git")}; !slices.Equal(e.GitDirs, want) {
			t.Errorf("git directories = %v, want %v", e.GitDirs, want)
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

// claude finds the owner's login by CLAUDE_SECURESTORAGE_CONFIG_DIR, which the lead keeps as the owner's claude
// would have it although its own CLAUDE_CONFIG_DIR differs: the owner's value, else the owner's CLAUDE_CONFIG_DIR,
// else empty, which is the default keychain entry.
func TestLeadClaudeKeepsTheOwnersLogin(t *testing.T) {
	repoDir := t.TempDir()
	if out, err := exec.Command("git", "-C", repoDir, "init", "-q", ".").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	bin := t.TempDir()
	for _, n := range []string{"claude", "srt", "emu-taskctl"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\necho 0.0.83\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := &config.Config{ExeDir: bin, StateDir: t.TempDir(), TmpDir: t.TempDir()}
	const unset = "unset"
	for _, tc := range []struct{ storage, config, want string }{
		{unset, unset, ""},
		{unset, "/elsewhere/claude", "/elsewhere/claude"},
		{"/store", "/elsewhere/claude", "/store"},
		{"", "/elsewhere/claude", ""},
	} {
		for name, v := range map[string]string{"CLAUDE_SECURESTORAGE_CONFIG_DIR": tc.storage, "CLAUDE_CONFIG_DIR": tc.config} {
			t.Setenv(name, v)
			if v == unset {
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
		}
		e, _, err := hostEnv(c, hostprofile.Claude, repoDir, false)
		if err != nil {
			t.Fatal(err)
		}
		e.TmpDir = "/private/tmp/e"
		p, err := hostprofile.Generate(hostprofile.Claude, e, hostprofile.Options{})
		if err != nil {
			t.Fatal(err)
		}
		want := "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + tc.want
		if got := p.Environ(os.Environ()); !slices.Contains(got, want) {
			t.Errorf("owner's storage %q, config %q: environment lacks %q: %v", tc.storage, tc.config, want, got)
		}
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

// ctrlCWait bounds each wait of the Ctrl-C tests. A press waits for `ps`, which takes many seconds on a loaded host.
// Their tools sleep longer than this, so that none ends by itself inside a wait.
const ctrlCWait = 2 * time.Minute

// eventually polls ok until it holds or ctrlCWait has passed.
func eventually(ok func() bool) bool {
	for end := time.Now().Add(ctrlCWait); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// waitPID returns the pid a test's script writes to file.
func waitPID(t *testing.T, file string) (pid int) {
	t.Helper()
	if !eventually(func() bool {
		b, err := os.ReadFile(file)
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		return pid != 0
	}) {
		t.Fatalf("the tool never wrote %s", filepath.Base(file))
	}
	return pid
}

// leftWait is how long a killed process may take to be gone before watchLeft calls it left running. It is shorter than
// any sleep these tests start, so that none ends by itself inside the wait.
const leftWait = 30 * time.Second

// watchLeft returns the write end of a pipe for a test to hand to what it starts. Every process below that inherits it,
// so a pipe still open once the test is over means that one still runs, and the test fails. A process that held the test
// binary's own output instead would fail the whole package and name no test: go test waits for it (#411).
func watchLeft(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer func() { _ = r.Close() }()
		_ = w.Close()
		if err := r.SetReadDeadline(time.Now().Add(leftWait)); err != nil {
			t.Fatal(err)
		}
		out, err := io.ReadAll(r)
		if len(out) != 0 {
			t.Logf("output of what the test started:\n%s", out)
		}
		if err != nil {
			t.Errorf("a process the test started still runs %s after its end (%v)", leftWait, err)
		}
	})
	return w
}

// startUnderSRT runs script under runUnderSRT, as a tool that ignores the signals in ignore, and returns once the tool
// has started: runUnderSRT listens for signals by then, so a press cannot end the test binary. done gets the run's
// result. However the test ends, the tool is killed and the run is over before the next test starts: one left behind
// would act on that test's presses. A process of the tool's that outlives the run fails the test (watchLeft).
func startUnderSRT(t *testing.T, ignore, script string) (done <-chan error) {
	t.Helper()
	out, stdout, stderr := watchLeft(t), os.Stdout, os.Stderr
	os.Stdout, os.Stderr = out, out
	pidFile := filepath.Join(t.TempDir(), "tool.pid")
	p := hostprofile.Profile{Argv: []string{"sh", "-c", "trap '' " + ignore + "; echo $$ > " + pidFile + "; " + script}}
	dir, log := t.TempDir(), filepath.Join(t.TempDir(), "tool.log")
	res, over := make(chan error, 1), make(chan struct{})
	go func() {
		res <- runUnderSRT(p, dir, nil, log)
		close(over)
	}()
	var tool int
	t.Cleanup(func() {
		defer func() { os.Stdout, os.Stderr = stdout, stderr }()
		select {
		case <-over:
			return
		default:
		}
		if tool != 0 {
			_ = syscall.Kill(tool, syscall.SIGKILL)
		}
		select {
		case <-over:
		case <-time.After(ctrlCWait):
			t.Error("the run did not end with its tool killed")
		}
	})
	tool = waitPID(t, pidFile)
	return res
}

// ctrlC sends this process a Ctrl-C, and leaves time for it to be counted apart from the next.
func ctrlC() {
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	time.Sleep(300 * time.Millisecond)
}

// A tool that a signal ends gives the shell's status for it, 128 plus the signal's number.
func TestRunUnderSRTReportsTheSignalThatEndedTheTool(t *testing.T) {
	done := startUnderSRT(t, "HUP", "kill -TERM $$")
	select {
	case err := <-done:
		var exit sys.ExitError
		if !errors.As(err, &exit) || exit.Code != 128+int(syscall.SIGTERM) {
			t.Errorf("got %v, want exit status 143", err)
		}
	case <-time.After(ctrlCWait):
		t.Fatal("the run did not end with its tool")
	}
}

// A tool that does not act on the terminal's Ctrl-C must not trap the owner: the first press is left to the tool, a
// second within three seconds ends it.
func TestRunUnderSRTEndsAToolOnASecondCtrlC(t *testing.T) {
	done := startUnderSRT(t, "INT", "exec sleep 600")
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
	case <-time.After(ctrlCWait):
		t.Fatal("a second Ctrl-C did not end the tool")
	}
}

// A tool that ignores SIGTERM, with a child that ignores it and has forked a child of its own: the third Ctrl-C within
// three seconds must leave no process of the tool's tree running, not only the wrapper. That holds too for a grandchild
// whose parent exits after the first press, which nothing then links to the tool.
func TestRunUnderSRTThirdCtrlCKillsTheToolsChildren(t *testing.T) {
	for _, tc := range []struct {
		name        string
		parentExits bool
	}{{"child running", false}, {"child exits after the first press", true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			childFile, grandFile, listed := filepath.Join(dir, "child.pid"), filepath.Join(dir, "grandchild.pid"), filepath.Join(dir, "listed")
			// listed appears once ps has answered: the first press has then listed the tool's descendants.
			ps, err := exec.LookPath("ps")
			if err != nil {
				t.Fatal(err)
			}
			fakePS(t, ps+` "$@" && : > `+listed+"\n")
			// The bounded loop and sleeps limit what a failed run leaves behind.
			done := startUnderSRT(t, "INT TERM",
				"sh -c 'sleep 600 & echo $! > "+grandFile+"; wait' & echo $! > "+childFile+"; wait; sleep 600")
			var pids [2]int
			for i, f := range []string{childFile, grandFile} {
				pid := waitPID(t, f)
				pids[i] = pid
				t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			}
			gone := func(pid int) bool { return eventually(func() bool { return !pidAlive(pid) }) }
			ctrlC()
			if tc.parentExits {
				if !eventually(func() bool { _, err := os.Stat(listed); return err == nil }) {
					t.Fatal("the first press never listed the tool's processes")
				}
				_ = syscall.Kill(pids[0], syscall.SIGKILL)
				if !gone(pids[0]) {
					t.Fatal("the child did not exit")
				}
			}
			ctrlC()
			ctrlC()
			select {
			case err := <-done:
				_ = err // the killed tool's exit status
			case <-time.After(ctrlCWait):
				t.Fatal("three Ctrl-Cs did not end the tool")
			}
			for _, pid := range pids {
				if !gone(pid) {
					t.Errorf("process %d of the tool's tree survived the third Ctrl-C", pid)
				}
			}
		})
	}
}

// A tool that starts another process once its child is killed, as one that restarts a dead server does, must not leave
// that one running after the third Ctrl-C, even when it starts too late for the list of processes that emu then reads.
func TestRunUnderSRTThirdCtrlCKillsWhatTheToolStartsMeanwhile(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	ps, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	// From the third press on, a list that is ready waits half a second for the tool to see its child gone. If it does,
	// the tool starts its next process only then, and the list, without it, is given once it runs.
	fakePS(t, `wait_for() { i=0; while [ ! -e "$1" ] && [ $i -lt "$2" ]; do sleep 0.02; i=$((i+1)); done; [ -e "$1" ]; }
list=$(`+ps+` "$@") || exit 1
if [ -e `+file("third")+` ] && wait_for `+file("woke")+` 25; then
  : > `+file("listed")+`
  wait_for `+file("late")+` 500
fi
printf '%s\n' "$list"
`)
	done := startUnderSRT(t, "INT TERM", "sleep 600 & wait; : > "+file("woke")+
		"; while [ ! -e "+file("listed")+" ]; do :; done; sleep 600 & : > "+file("late")+"; wait")
	ctrlC()
	ctrlC()
	if err := os.WriteFile(file("third"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctrlC()
	select {
	case err := <-done:
		_ = err // the killed tool's exit status
	case <-time.After(ctrlCWait):
		t.Fatal("three Ctrl-Cs did not end the tool")
	}
}

// A helper whose own parent has exited no longer leads back to the tool. What it starts after the first Ctrl-C must be
// killed with it all the same (#415): after a third press, and after a second one that the tool exits on.
func TestRunUnderSRTCtrlCKillsWhatAnOrphanStartsLater(t *testing.T) {
	for _, tc := range []struct {
		name, ignore, onTerm string
		presses              int
	}{{"third press", "INT TERM", "", 3}, {"second press ends the tool", "INT", "trap 'exit 0' TERM; ", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			parentFile, helperFile, lateFile := filepath.Join(dir, "parent.pid"), filepath.Join(dir, "helper.pid"), filepath.Join(dir, "late.pid")
			listed, orphaned := filepath.Join(dir, "listed"), filepath.Join(dir, "orphaned")
			ps, err := exec.LookPath("ps")
			if err != nil {
				t.Fatal(err)
			}
			fakePS(t, ps+` "$@" && : > `+listed+"\n")
			helper := "while [ ! -e " + orphaned + " ]; do sleep 0.05; done; sleep 600 & echo $! > " + lateFile + "; wait"
			done := startUnderSRT(t, tc.ignore, tc.onTerm+
				"sh -c '("+helper+") & echo $! > "+helperFile+"; wait' & echo $! > "+parentFile+"; wait; while :; do sleep 0.1; done")
			parent := waitPID(t, parentFile)
			waitPID(t, helperFile)
			ctrlC()
			if !eventually(func() bool { _, err := os.Stat(listed); return err == nil }) {
				t.Fatal("the first press never listed the tool's processes")
			}
			_ = syscall.Kill(parent, syscall.SIGKILL)
			if !eventually(func() bool { return !pidAlive(parent) }) {
				t.Fatal("the helper's parent did not exit")
			}
			if err := os.WriteFile(orphaned, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitPID(t, lateFile)
			for range tc.presses - 1 {
				ctrlC()
			}
			select {
			case err := <-done:
				_ = err // the tool's exit status
			case <-time.After(ctrlCWait):
				t.Fatalf("%d Ctrl-Cs did not end the tool", tc.presses)
			}
		})
	}
}

// Presses that arrive while an earlier one is still being handled count together, however long that takes: on a loaded
// host listing the processes can outlast the three seconds.
func TestRelaySignalsCountsPressesQueuedBehindASlowProcessList(t *testing.T) {
	ps, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	slowed := filepath.Join(t.TempDir(), "slowed")
	fakePS(t, "[ -e "+slowed+" ] || { : > "+slowed+"; sleep 3.2; }\nexec "+ps+" \"$@\"\n")
	cmd := exec.Command("sh", "-c", "trap '' INT TERM; exec sleep 60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sigs := make(chan os.Signal, 3)
	for range 3 {
		sigs <- syscall.SIGINT
	}
	done, exited := make(chan struct{}), make(chan struct{})
	go relaySignals(cmd, sigs, done, &treeRecord{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer close(done)
	select {
	case <-exited:
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
			t.Errorf("the tool ended with %v, want SIGKILL", cmd.ProcessState)
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-exited
		t.Fatal("three queued Ctrl-Cs did not kill the tool")
	}
}

// pidAlive is whether pid is a running process; a zombie that nothing has reaped yet is not.
func pidAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err != nil || !strings.Contains(string(b), ") Z")
}

func TestTreeBelow(t *testing.T) {
	ps := "  1 0 Mon Dec 22 04:00:00 2026\n 10 1 Mon Dec 22 04:00:01 2026\n 11 10 Mon Dec 22 04:00:02 2026\n" +
		" 12 11 Mon Dec 22 04:00:03 2026\n 20 1 Mon Dec 22 04:00:04 2026\n x y\n"
	var got []int
	for _, p := range treeBelow(10, parsePS(ps)) {
		got = append(got, p.pid)
	}
	if !slices.Equal(got, []int{11, 12}) {
		t.Errorf("treeBelow = %v, want [11 12]", got)
	}
}

// A tool that exits on SIGTERM leaves a child that ignores it: no third press can follow, so the sweep after the tool
// exits must kill that child.
func TestRunUnderSRTSecondCtrlCSweepsTheChildThatOutlivesTheTool(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	done := startUnderSRT(t, "INT", "(trap '' INT TERM; exec sleep 600) & echo $! > "+pidFile+"; trap 'exit 0' TERM; while :; do sleep 0.1; done")
	child := waitPID(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	self := syscall.Getpid()
	for i := 0; i < 2; i++ {
		_ = syscall.Kill(self, syscall.SIGINT)
		time.Sleep(200 * time.Millisecond)
	}
	select {
	case err := <-done:
		_ = err // the tool's own exit status
	case <-time.After(ctrlCWait):
		t.Fatal("two Ctrl-Cs did not end the tool")
	}
	if !eventually(func() bool { return !pidAlive(child) }) {
		t.Errorf("the tool's child %d survived the tool", child)
	}
}

// The sweep leaves alone a pid that now belongs to a process that started at another time.
func TestSweepSkipsAReusedPid(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	rec := &treeRecord{procs: []proc{{pid: cmd.Process.Pid, start: "Mon Jan  1 00:00:00 1990"}}}
	rec.sweep()
	time.Sleep(200 * time.Millisecond)
	if !pidAlive(cmd.Process.Pid) {
		t.Error("sweep killed a process whose start time differs from the recorded one")
	}
	// With the start time ps reports, the same pid is the recorded process and is killed.
	rows, err := psRows()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.pid == cmd.Process.Pid {
			rec = &treeRecord{procs: []proc{r.proc}}
		}
	}
	rec.sweep()
	_ = cmd.Wait()
	if pidAlive(cmd.Process.Pid) {
		t.Error("sweep did not kill the recorded process")
	}
}

// relaySignals returns once done is closed, so a launch does not leave its goroutine behind.
func TestRelaySignalsReturnsWhenDone(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	done, returned := make(chan struct{}), make(chan struct{})
	go func() { relaySignals(cmd, make(chan os.Signal), done, &treeRecord{}); close(returned) }()
	close(done)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("relaySignals kept running after done was closed")
	}
}

// A terminal that cannot enter raw mode is said, not dropped.
func TestEnterRawSaysWhenItFails(t *testing.T) {
	var w bytes.Buffer
	restore := enterRaw(os.Stdin, &w, func(*os.File) (func(), error) { return nil, errors.New("inappropriate ioctl") })
	restore()
	if got := w.String(); !strings.HasPrefix(got, "note: ") || !strings.Contains(got, "inappropriate ioctl") {
		t.Errorf("note = %q", got)
	}
	w.Reset()
	called := false
	enterRaw(os.Stdin, &w, func(*os.File) (func(), error) { return func() { called = true }, nil })()
	if w.Len() != 0 || !called {
		t.Errorf("a working raw mode printed %q or did not restore (%v)", w.String(), called)
	}
}

// The profile's notes (the login command) are printed at every launch, since a profile without a login needs them;
// its limits need no action and are said at the first launch only.
func TestPrintLeadNotesEveryLaunch(t *testing.T) {
	notes, limits := []string{"log in with omp login"}, []string{"omp reaches only the provider"}
	for _, first := range []bool{true, false} {
		var w bytes.Buffer
		printLeadNotes(&w, first, "omp", notes, limits)
		if !strings.Contains(w.String(), "note: "+notes[0]) || strings.Contains(w.String(), limits[0]) != first {
			t.Errorf("first=%v: %q", first, w.String())
		}
		if strings.Contains(w.String(), "first omp session") != first {
			t.Errorf("first=%v: first-use line wrong: %q", first, w.String())
		}
	}
}

// fakePS puts a `ps` first in PATH that prints rows in the C locale's format and anything else under another locale,
// as macOS's ps does, or fails when body says so.
func fakePS(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// ps runs in the C locale whatever the owner's locale is: lstart is locale-formatted, and a format that does not parse
// would leave the escape and the sweep with nothing.
func TestPSRowsRunsInTheCLocale(t *testing.T) {
	fakePS(t, `if [ "$LC_ALL" = C ] && [ -z "$LANG" ] && [ -z "$LC_TIME" ]; then echo " 10 1 Mon Dec 22 04:00:01 2026"; else echo " 10 1 lun. 22 déc. 04:00:01 2026"; fi
`)
	t.Setenv("LC_ALL", "fr_FR.UTF-8")
	t.Setenv("LANG", "fr_FR.UTF-8")
	t.Setenv("LC_TIME", "fr_FR.UTF-8")
	rows, err := psRows()
	if err != nil || len(rows) != 1 || rows[0].start != "Mon Dec 22 04:00:01 2026" {
		t.Errorf("psRows = %v, %v", rows, err)
	}
}

func TestCLocaleEnv(t *testing.T) {
	got := cLocaleEnv([]string{"PATH=/bin", "LANG=de_DE", "LC_TIME=de_DE", "LC_ALL=de_DE", "LANGUAGE=de", "LCX=keep"})
	want := []string{"PATH=/bin", "LCX=keep", "LC_ALL=C"}
	if !slices.Equal(got, want) {
		t.Errorf("cLocaleEnv = %v, want %v", got, want)
	}
}

// A ps that fails, or prints nothing that parses, is said once with a note inside the tool's output, not skipped
// silently.
func TestProcessListFailureIsSaid(t *testing.T) {
	for name, body := range map[string]string{
		"fails":      "exit 3\n",
		"unparsable": "echo 'lun. 22 déc. 04:00:01'\n",
	} {
		t.Run(name, func(t *testing.T) {
			fakePS(t, body)
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			old := os.Stderr
			os.Stderr = w
			defer func() { os.Stderr = old }()
			rec := &treeRecord{say: true}
			if got := rec.rows(); got != nil {
				t.Errorf("rows = %v", got)
			}
			rec.record(os.Getpid())
			rec.sweep()
			_ = w.Close()
			b, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(b); !strings.HasPrefix(got, "\r\nemu: note: could not list processes") || strings.Count(got, "emu: note:") != 1 {
				t.Errorf("note = %q, want one interjected note", got)
			}
		})
	}
}

// A tool found through a chain of links, as Tern installs omp (bin/omp -> app/bin/omp -> ../versions/1), needs every
// link readable, or the sandbox refuses to run it.
func TestToolRootsHoldTheLinksBetweenTheToolAndItsBinary(t *testing.T) {
	home := resolved(t.TempDir())
	version := filepath.Join(home, "app", "versions", "1")
	middle := filepath.Join(home, "app", "bin", "omp")
	entry := filepath.Join(home, "bin", "omp")
	for _, d := range []string{filepath.Dir(version), filepath.Dir(middle), filepath.Dir(entry)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(version, []byte("\x00bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../versions/1", middle); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(middle, entry); err != nil {
		t.Fatal(err)
	}
	if got := toolRoots(entry, home); !slices.Contains(got, middle) {
		t.Errorf("toolRoots = %v; want the middle link %s", got, middle)
	}
}
