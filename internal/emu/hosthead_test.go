package emu

import (
	"context"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

func TestNoteHostHead(t *testing.T) {
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	commit := func(msg string) string {
		gitT(t, host, "-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", msg)
		return gitT(t, host, "rev-parse", "HEAD")
	}
	first := commit("one")
	root := repopkg.Path{Root: host}
	slug := repopkg.SlugFor(host)
	c := &config.Config{StateDir: t.TempDir()}
	ctx := context.Background()
	if err := workspace.Admit(ctx, c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	o := &driver.RunOptions{}
	note := func(prev string, existing bool) string {
		return captureStderr(t, func() { noteHostHead(ctx, c, o, root, slug, prev, existing) })
	}

	if got := note("", false); got != "" {
		t.Errorf("a seeding run printed %q", got)
	}
	if head, _ := workspace.HostHead(c, slug); head != first {
		t.Fatalf("seed recorded %q, want %q", head, first)
	}
	if got := note(first, true); got != "" {
		t.Errorf("rerun at the same HEAD printed %q", got)
	}
	second := commit("two")
	got := note(first, true)
	if !strings.Contains(got, "note: the host's HEAD") || !strings.Contains(got, "emu sync") || strings.Count(got, "\n") != 1 {
		t.Errorf("rerun after a host commit printed %q", got)
	}
	if head, _ := workspace.HostHead(c, slug); head != first {
		t.Errorf("a note moved the record to %q", head)
	}
	if got := note("", true); got != "" {
		t.Errorf("a record without a head printed %q", got)
	}
	gitT(t, host, "reset", "-q", "--hard", first)
	if got := note(second, true); got != "" {
		t.Errorf("host went back to a commit the clone holds, printed %q", got)
	}
	o.Branch = new(repopkg.BranchName)
	if got := note(first, true); got != "" {
		t.Errorf("--branch printed %q", got)
	}
}
