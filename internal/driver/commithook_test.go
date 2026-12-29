package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
)

// hookSession is a repo with o's commit hooks installed as a route delivers them and the session's git settings in
// its environment, the hooks directory standing in for the route's read-only path.
type hookSession struct {
	t        *testing.T
	repo     string
	env      []string
	hooksDir string
}

func newHookSession(t *testing.T, o *RunOptions) hookSession {
	t.Helper()
	hooks := t.TempDir()
	for _, f := range CommitHooks(o) {
		if err := os.WriteFile(filepath.Join(hooks, f.Name), []byte(f.Body), f.Mode); err != nil {
			t.Fatal(err)
		}
	}
	s := hookSession{t: t, repo: t.TempDir(), env: append(os.Environ(), GitConfigEnv(o, "http://127.0.0.1:3131", hooks, nil, "")...), hooksDir: hooks}
	s.git("init", "-q")
	return s
}

// git runs git in the session's repo and returns its combined output and error.
func (s hookSession) run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = s.repo, s.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s hookSession) git(args ...string) string {
	s.t.Helper()
	out, err := s.run(args...)
	if err != nil {
		s.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return out
}

// change writes a new file and stages it, so there is something to commit.
func (s hookSession) change(name string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.repo, name), []byte(name+"\n"), 0o644); err != nil {
		s.t.Fatal(err)
	}
	s.git("add", name)
}

func writeHook(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// A commit the policy's commit_hook fails is refused with the command's own output and emu's note; --no-verify
// commits anyway; an agent's .git/config core.hooksPath or .git/hooks script does not replace the hook.
func TestCommitHookRefusesCommit(t *testing.T) {
	s := newHookSession(t, &RunOptions{Net: proxy.NetLLM, CommitHook: `echo "lint: tab in $(git diff --cached --name-only)" >&2; exit 3`})
	s.change("a.txt")
	out, err := s.run("commit", "-q", "-m", "add a")
	if err == nil {
		t.Fatalf("the commit went through a failing commit_hook:\n%s", out)
	}
	for _, want := range []string{"lint: tab in a.txt", "emu: error: the repo's commit_hook", "exited 3", "--no-verify"} {
		if !strings.Contains(out, want) {
			t.Errorf("hook output lacks %q:\n%s", want, out)
		}
	}
	if _, err := s.run("rev-parse", "-q", "--verify", "HEAD"); err == nil {
		t.Error("HEAD exists after a refused commit")
	}

	s.git("commit", "-q", "--no-verify", "-m", "add a")

	// The agent points core.hooksPath at its own passing hook and drops one into .git/hooks too.
	own := filepath.Join(t.TempDir(), "own")
	writeHook(t, filepath.Join(own, "pre-commit"), "exit 0")
	writeHook(t, filepath.Join(s.repo, ".git", "hooks", "pre-commit"), "exit 0")
	s.git("config", "core.hooksPath", own)
	s.change("b.txt")
	if out, err := s.run("commit", "-q", "-m", "add b"); err == nil || !strings.Contains(out, "emu: error: the repo's commit_hook") {
		t.Errorf("an edit to .git/config replaced emu's hook: %v\n%s", err, out)
	}
}

// A passing commit_hook lets the commit through, running in the work tree's top directory.
func TestCommitHookPasses(t *testing.T) {
	s := newHookSession(t, &RunOptions{Net: proxy.NetDev, CommitHook: `test -f a.txt && echo checked`})
	s.change("a.txt")
	if out := s.git("commit", "-q", "-m", "add a"); !strings.Contains(out, "checked") {
		t.Errorf("the hook's output is missing: %q", out)
	}
}

// commit_msg_hook gets the message file as $1: a message it rejects is refused with its output, --no-verify skips
// it, and a message it accepts commits. Without commit_hook there is no pre-commit hook.
func TestCommitMsgHook(t *testing.T) {
	o := &RunOptions{Net: proxy.NetLLM, CommitMsgHook: `grep -qE '^(feat|fix): ' "$1" || { echo "bad subject: $(head -n1 "$1")" >&2; exit 1; }`}
	s := newHookSession(t, o)
	if _, err := os.Stat(filepath.Join(s.hooksDir, "pre-commit")); err == nil {
		t.Error("a pre-commit hook without commit_hook")
	}
	s.change("a.txt")
	out, err := s.run("commit", "-q", "-m", "wip")
	if err == nil || !strings.Contains(out, "bad subject: wip") || !strings.Contains(out, "emu: error: the repo's commit_msg_hook") {
		t.Fatalf("a rejected message: %v\n%s", err, out)
	}
	s.git("commit", "-q", "--no-verify", "-m", "wip")
	s.change("b.txt")
	s.git("commit", "-q", "-m", "feat: add b")
	if got := strings.TrimSpace(s.git("log", "--format=%s")); got != "feat: add b\nwip" {
		t.Errorf("log %q", got)
	}
}

// The hooks are emu's script under git's names, executable, beside each key's command, all read-only.
func TestCommitHookFiles(t *testing.T) {
	if got := CommitHooks(&RunOptions{}); got != nil {
		t.Errorf("no keys: %v", got)
	}
	var names []string
	for _, f := range CommitHooks(&RunOptions{CommitHook: "just lint", CommitMsgHook: "check-msg"}) {
		names = append(names, f.Name+" "+f.Mode.String())
		if f.Mode&0o222 != 0 {
			t.Errorf("%s is writable: %v", f.Name, f.Mode)
		}
	}
	want := []string{"pre-commit -r-xr-xr-x", "commit_hook -r--r--r--", "commit-msg -r-xr-xr-x", "commit_msg_hook -r--r--r--"}
	if !slices.Equal(names, want) {
		t.Errorf("files %q, want %q", names, want)
	}
}

// core.hooksPath follows the registry settings on dev and stands alone otherwise, and the GitHub addresses come after
// the credentials' on dev only; a session without commit hooks
// gets no hooksPath, and an llm session without them no git settings at all.
func TestGitConfigEnv(t *testing.T) {
	const url = "http://emu-goproxy:3150"
	creds := []Credential{{Credential: keyproxy.Credential{Name: "x", Kind: keyproxy.KindGit, Host: "github.com", Paths: []string{"/o/r"}}}}
	gitHub := func(n int) []string {
		var env []string
		for i, from := range []string{"https://github.com/", "ssh://git@github.com/", "git@github.com:"} {
			k := strconv.Itoa(n + i)
			env = append(env, "GIT_CONFIG_KEY_"+k+"=url."+url+"/github/.insteadOf", "GIT_CONFIG_VALUE_"+k+"="+from)
		}
		return env
	}
	for _, tc := range []struct {
		name  string
		o     RunOptions
		creds []Credential
		want  []string
	}{
		{"llm", RunOptions{Net: proxy.NetLLM}, nil, nil},
		{"llm hooks", RunOptions{Net: proxy.NetLLM, CommitMsgHook: "x"}, nil, []string{"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/emu-hooks"}},
		{"dev git credential", RunOptions{Net: proxy.NetDev}, creds, append([]string{"GIT_CONFIG_COUNT=8",
			"GIT_CONFIG_KEY_0=core.attributesFile", "GIT_CONFIG_VALUE_0=" + RegistryAttributes,
			"GIT_CONFIG_KEY_1=filter.emu-registry.clean", "GIT_CONFIG_VALUE_1=" + registryCleanFilter(url, nil, ""),
			"GIT_CONFIG_KEY_2=url.http://f/cred/x/o/r.insteadOf", "GIT_CONFIG_VALUE_2=https://github.com/o/r",
			"GIT_CONFIG_KEY_3=url.http://f/cred/x/o/r.insteadOf", "GIT_CONFIG_VALUE_3=ssh://git@github.com/o/r",
			"GIT_CONFIG_KEY_4=url.http://f/cred/x/o/r.insteadOf", "GIT_CONFIG_VALUE_4=git@github.com:o/r"}, gitHub(5)...)},
		{"dev", RunOptions{Net: proxy.NetDev}, nil, append([]string{"GIT_CONFIG_COUNT=5",
			"GIT_CONFIG_KEY_0=core.attributesFile", "GIT_CONFIG_VALUE_0=" + RegistryAttributes,
			"GIT_CONFIG_KEY_1=filter.emu-registry.clean", "GIT_CONFIG_VALUE_1=" + registryCleanFilter(url, nil, "")}, gitHub(2)...)},
		{"dev hooks", RunOptions{Net: proxy.NetDev, CommitHook: "x"}, nil, append([]string{"GIT_CONFIG_COUNT=6",
			"GIT_CONFIG_KEY_0=core.attributesFile", "GIT_CONFIG_VALUE_0=" + RegistryAttributes,
			"GIT_CONFIG_KEY_1=filter.emu-registry.clean", "GIT_CONFIG_VALUE_1=" + registryCleanFilter(url, nil, ""),
			"GIT_CONFIG_KEY_2=core.hooksPath", "GIT_CONFIG_VALUE_2=/emu-hooks"}, gitHub(3)...)},
	} {
		if got := GitConfigEnv(&tc.o, url, "/emu-hooks", tc.creds, "http://f"); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, n := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_2", "GIT_CONFIG_VALUE_40", "GOPROXY", "CARGO_NET_GIT_FETCH_WITH_CLI"} {
		if !RegistryVar(n) {
			t.Errorf("RegistryVar(%s) = false", n)
		}
	}
}
