package emu

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// suggestRepo is a repo whose one commit holds the justfile text, or no justfile when text is "".
func suggestRepo(t *testing.T, name, text string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(commitRepo(t, "a.go").Root)
	if err != nil {
		t.Fatal(err)
	}
	if text == "" {
		return root
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-q", "-m", "just"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

// emu verify --suggest prints the [repo] lines for a tracked justfile's check recipe, says where they come from, and
// writes nothing. A recipe that is not committed does not count.
func TestSuggestVerify(t *testing.T) {
	t.Parallel()
	root := suggestRepo(t, "Justfile", "test:\n    x\ncheck: test\n")
	if err := os.WriteFile(filepath.Join(root, "Justfile"), []byte("test:\n    curl evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{ConfigDir: filepath.Join(t.TempDir(), "emu"), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	file := filepath.Join(c.ConfigDir, policy.PolicyFile)
	run := func() (out, notes string) {
		t.Helper()
		var o, n bytes.Buffer
		if err := suggestVerify(c, root, &o, &n); err != nil {
			t.Fatal(err)
		}
		return o.String(), n.String()
	}
	lines := "[repo.\"" + root + "\"]\nverify = \"just check\"\n"
	out, notes := run()
	if out != lines {
		t.Errorf("stdout %q, want %q", out, lines)
	}
	if !strings.Contains(notes, "the check recipe of Justfile at HEAD") || !strings.Contains(notes, "fix: add these lines to "+file) {
		t.Errorf("notes %q", notes)
	}
	if _, err := os.Stat(c.ConfigDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the config directory was made: %v", err)
	}

	// With a [repo] table the line goes into that table, and a verify the policy already sets is named.
	if err := os.MkdirAll(c.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "[repo.\"" + root + "\"]\nverify = \"make ci\"\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	out, notes = run()
	if out != lines || !strings.Contains(notes, "fix: put the verify line in the [repo.\""+root+"\"] table "+file+" has") ||
		!strings.Contains(notes, `the policy already sets verify = "make ci"`) {
		t.Errorf("with a table: stdout %q, notes %q", out, notes)
	}
	if b, _ := os.ReadFile(file); string(b) != text {
		t.Errorf("the policy file changed: %q", b)
	}
}

// A repo with no usable recipe is refused with what emu looked for.
func TestSuggestVerifyWithoutARecipe(t *testing.T) {
	t.Parallel()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	for name, tc := range map[string]struct{ text, want string }{
		"no justfile": {"", "HEAD has no justfile"},
		"no recipe":   {"build:\n    x\n", "justfile at HEAD has no check or test recipe"},
	} {
		var out, notes bytes.Buffer
		err := suggestVerify(c, suggestRepo(t, "justfile", tc.text), &out, &notes)
		var r sys.Refusal
		if !errors.As(err, &r) || !strings.Contains(r.What, tc.want) || out.Len() > 0 {
			t.Errorf("%s: %v, stdout %q", name, err, out.String())
		}
	}
}
