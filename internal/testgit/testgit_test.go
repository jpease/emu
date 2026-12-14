package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

// A commit in a test ignores a user config that signs every commit with a signer that fails, and is authored by the
// fixed identity.
func TestMainCutsGitOffFromTheUsersConfig(t *testing.T) {
	home := t.TempDir()
	cfg := "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = false\n[user]\n\tname = someone\n\temail = someone@example.com\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("-c", "user.name=other", "commit", "-q", "--allow-empty", "-m", "x")
	if got, want := git("log", "-1", "--format=%an <%ae> %cn <%ce>"), "test <test@localhost> test <test@localhost>"; got != want {
		t.Errorf("author and committer = %q, want %q", got, want)
	}
}

// The config an emu session puts in the environment (GIT_CONFIG_COUNT/KEY_n/VALUE_n, and GIT_CONFIG_PARAMETERS from a
// parent git -c) does not reach a test's git: its hooks do not run and its settings are not in git config (#49).
func TestIsolateDropsTheConfigInTheEnvironment(t *testing.T) {
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", hooks)
	t.Setenv("GIT_CONFIG_KEY_1", "filter.x.clean")
	t.Setenv("GIT_CONFIG_VALUE_1", "false")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'commit.gpgsign'='true' 'gpg.program'='false'")
	if err := isolate(); err != nil {
		t.Fatal(err)
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_CONFIG_") && !strings.HasPrefix(kv, "GIT_CONFIG_GLOBAL=") && !strings.HasPrefix(kv, "GIT_CONFIG_NOSYSTEM=") {
			t.Errorf("%s is still set", kv)
		}
	}
	repo := t.TempDir()
	run := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run("init", "-q"); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if out, err := run("commit", "-q", "--allow-empty", "-m", "x"); err != nil {
		t.Fatalf("git commit ran the environment's hook or signer: %v\n%s", err, out)
	}
	if out, err := run("config", "--get-regexp", `^(core\.hookspath|filter\.|commit\.gpgsign|gpg\.)`); err == nil || out != "" {
		t.Errorf("git config lists the environment's settings: %q (%v)", out, err)
	}
}
