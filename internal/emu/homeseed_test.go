package emu

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/policy"
)

// emu run checks the global home_seed against the owner's home while it resolves the session, so a credential
// nested in a listed directory stops the run before any workspace is seeded or anything copied.
func TestRunChecksHomeSeedBeforeSeeding(t *testing.T) {
	root := hostRepo(t, "README.md")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COLORTERM", "truecolor")
	writeAll(t, home, ".claude/skills/review/SKILL.md", ".claude/skills/review/.credentials.json")
	c := &config.Config{ConfigDir: t.TempDir(), TmpDir: t.TempDir(), StateDir: t.TempDir()}
	text := "tool = \"shell\"\nhome_seed = [{ from = \"~/.claude/skills\" }]\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	resolve := func() (resolvedRun, error) {
		t.Helper()
		o, err := ParseRun([]string{root.String()})
		if err != nil {
			t.Fatal(err)
		}
		r, err := resolveRun(context.Background(), c, o, root, docker.Driver{Config: c})
		if o.ColorTerm != "truecolor" {
			t.Errorf("the host's COLORTERM did not reach the session's options: %q", o.ColorTerm)
		}
		return r, err
	}
	if _, err := resolve(); err == nil || !strings.Contains(err.Error(), ".claude/skills/review/.credentials.json") {
		t.Fatalf("a nested credential: %v", err)
	}
	if err := os.Remove(filepath.Join(home, ".claude/skills/review/.credentials.json")); err != nil {
		t.Fatal(err)
	}
	r, err := resolve()
	if err != nil {
		t.Fatal(err)
	}
	if got := r.homeSeed.Files(); !slices.Equal(got, []string{".claude/skills/review/SKILL.md"}) {
		t.Errorf("home_seed files %q", got)
	}
}
