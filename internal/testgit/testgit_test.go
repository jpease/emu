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
