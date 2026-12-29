package wsscript

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func runWelcome(t *testing.T, home string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", ClaudeWelcomeScript, "emu", home)
	cmd.Env = []string{"HOME=/nonexistent", "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("%v: %s", err, out)
	}
}

// Claude Code's welcome screens are marked as done in ~/.claude.json. The rest of the file stays byte for byte, and so
// does a file that has the key or is no JSON object.
func TestClaudeWelcomeScript(t *testing.T) {
	for name, tc := range map[string]struct{ old, want string }{
		"empty object": {"{}\n", `{"hasCompletedOnboarding":true}` + "\n"},
		"other keys": {"{\n  \"cost\": 1.10,\n  \"n\": 12345678901234567890,\n  \"é\": {\"hasCompletedOnboarding\": false}\n}",
			"{\"hasCompletedOnboarding\":true,\n  \"cost\": 1.10,\n  \"n\": 12345678901234567890,\n  \"é\": {\"hasCompletedOnboarding\": false}\n}"},
		"set":        {`{"a":1,"hasCompletedOnboarding":true}`, `{"a":1,"hasCompletedOnboarding":true}`},
		"set false":  {`{"hasCompletedOnboarding": false}`, `{"hasCompletedOnboarding": false}`},
		"array":      {`[{"a":1}]`, `[{"a":1}]`},
		"cut short":  {`{"a":1`, `{"a":1`},
		"empty file": {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			f := filepath.Join(home, ".claude.json")
			if err := os.WriteFile(f, []byte(tc.old), 0o640); err != nil {
				t.Fatal(err)
			}
			runWelcome(t, home)
			runWelcome(t, home) // the next session start
			if b, err := os.ReadFile(f); err != nil || string(b) != tc.want {
				t.Errorf("%q, %v; want %q", b, err, tc.want)
			}
			if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o640 {
				t.Errorf("mode %v, %v; want it kept", st.Mode(), err)
			}
			if left, err := os.ReadDir(home); err != nil || len(left) != 1 {
				t.Errorf("HOME holds %v, %v; want the one file", left, err)
			}
		})
	}
}

// A new HOME gets an owner-only file. A link a session made is neither followed nor replaced.
func TestClaudeWelcomeScriptNewHomeAndLink(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, ".claude.json")
	runWelcome(t, home)
	if b, err := os.ReadFile(f); err != nil || string(b) != `{"hasCompletedOnboarding":true}`+"\n" {
		t.Errorf("%q, %v", b, err)
	}
	if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v; want 0600", st.Mode(), err)
	}

	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f); err != nil {
		t.Fatal(err)
	}
	runWelcome(t, home)
	if st, err := os.Lstat(f); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", st, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "{}" {
		t.Errorf("the link was followed: %q", b)
	}
}
