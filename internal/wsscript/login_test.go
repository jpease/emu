package wsscript

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runLink(t *testing.T, home, root string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", LoginLinkScript, "emu", root}, args...)...)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// A staged login replaces a per-repo auth.json (and its refresh token) with a link; with nothing staged, a link left
// by an earlier session is removed and anything else is left alone; then the tool's command runs.
func TestLoginLinkScript(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	auth := filepath.Join(home, ".codex", "auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auth, []byte(`{"refresh_token":"repo-rt"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "codex-auth.json"), []byte("staged"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runLink(t, home, root, ".codex/auth.json=codex-auth.json", "--", "echo", "ran")
	if err != nil || strings.TrimSpace(out) != "ran" {
		t.Fatalf("%v: %s", err, out)
	}
	if l, err := os.Readlink(auth); err != nil || l != filepath.Join(root, "codex-auth.json") {
		t.Errorf("auth.json link %q, %v", l, err)
	}

	// The next session has no staged login: the delivery directory is the same, the file is gone.
	if err := os.Remove(filepath.Join(root, "codex-auth.json")); err != nil {
		t.Fatal(err)
	}
	if out, err := runLink(t, home, root, ".codex/auth.json=codex-auth.json"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Lstat(auth); !os.IsNotExist(err) {
		t.Errorf("a link from the earlier session survived: %v", err)
	}

	if err := os.WriteFile(auth, []byte("own"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runLink(t, home, root, ".codex/auth.json=codex-auth.json"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if b, _ := os.ReadFile(auth); string(b) != "own" {
		t.Errorf("an unstaged session touched the repo's own auth.json: %q", b)
	}

	for _, bad := range []string{"../x=codex-auth.json", "/etc/x=codex-auth.json", "a/../b=f", ".codex/auth.json=../f"} {
		if _, err := runLink(t, home, root, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
