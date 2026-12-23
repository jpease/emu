package driver

import (
	"slices"
	"strings"
	"testing"
)

func TestParseHomeExclude(t *testing.T) {
	for _, ok := range []string{".npm/_cacache", ".cargo/registry/cache", "Pictures/Photos Library.photoslibrary", "Movies", ".claude/projects", ".cache/go-build", ".omp/agent/sessions", ".codex/sessions", ".omp/natives"} {
		if got, err := ParseHomeExclude(ok); err != nil || got != ok {
			t.Errorf("%q: %q, %v", ok, got, err)
		}
	}
	for _, c := range []struct{ in, want string }{
		{"", "empty"},
		{"/Users/agent/.npm", "relative"},
		{"~/.npm", "relative"},
		{"../x", ".."},
		{"a/../b", ".."},
		{".", "clean"},
		{"a//b", "clean"},
		{"a/", "clean"},
		{"./a", "clean"},
		{"a/*", "glob"},
		{"a?", "glob"},
		{"[a]", "glob"},
		{`a\b`, "glob"},
		{"^a", "glob"},
		{"a\nb", "control"},
		{"emu-outbox", "emu itself"},
		{"emu-handoff.md", "emu itself"},
		{"work", "emu itself"},
		{"work/repo/x", "emu itself"},
		{".emu", "emu itself"},
		{"Library", "emu itself"},
		{".claude", "emu itself"},
		{".claude/skills", "emu itself"},
		{".claude/skills/mine", "emu itself"},
		{".codex", "emu itself"},
		{".codex/auth.json", "emu itself"},
		{".codex/skills", "emu itself"},
		{".omp/agent/extensions", "emu itself"},
		{".agents", "emu itself"},
		{".gemini", "emu itself"},
		{".config", "emu itself"},
		{".config/git", "emu itself"},
		{".GITCONFIG", "emu itself"},
		{"EMU-Outbox", "emu itself"},
	} {
		if _, err := ParseHomeExclude(c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: err %v, want %q", c.in, err, c.want)
		}
	}
}

func TestHomeExcludeAllKeepsTheBuiltInFirstAndOnce(t *testing.T) {
	got := HomeExcludeAll([]string{".npm", BuiltinHomeExclude[0], ".npm"})
	if want := []string{BuiltinHomeExclude[0], ".npm"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := HomeExcludeAll(nil); !slices.Equal(got, BuiltinHomeExclude) {
		t.Errorf("got %q", got)
	}
	for _, b := range BuiltinHomeExclude {
		if _, err := ParseHomeExclude(b); err != nil {
			t.Errorf("built-in %q fails its own check: %v", b, err)
		}
	}
}
