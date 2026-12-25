package emu

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// headFixture is a host repo with one commit, its workspace admitted, and commit to add an empty one.
func headFixture(t *testing.T) (c *config.Config, root repopkg.Path, slug repopkg.Slug, first string, commit func(string) string) {
	t.Helper()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	commit = func(msg string) string {
		gitT(t, host, "-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", msg)
		return gitT(t, host, "rev-parse", "HEAD")
	}
	first = commit("one")
	root, slug = repopkg.Path{Root: host}, repopkg.SlugFor(host)
	c = &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	return c, root, slug, first, commit
}

func TestNoteHostHead(t *testing.T) {
	c, root, slug, first, commit := headFixture(t)
	ctx := context.Background()
	o := &driver.RunOptions{}
	note := func(prev string, seeded bool) string {
		return captureStderr(t, func() { noteHostHead(ctx, c, o, root, slug, hostHead(ctx, root), prev, seeded) })
	}
	recorded := func() string {
		head, _ := workspace.HostHead(c, slug)
		return head
	}

	if got := note("", true); got != "" {
		t.Errorf("a seeding run printed %q", got)
	}
	if head := recorded(); head != first {
		t.Fatalf("seed recorded %q, want %q", head, first)
	}
	if got := note(first, false); got != "" {
		t.Errorf("rerun at the same HEAD printed %q", got)
	}
	second := commit("two")
	got := note(first, false)
	if !strings.Contains(got, "note: this session sees an old clone: the host's HEAD moved") || !strings.Contains(got, "\n  try: emu sync ") || strings.Count(got, "note:") != 1 {
		t.Errorf("rerun after a host commit printed %q", got)
	}
	if head := recorded(); head != first {
		t.Errorf("a note moved the record to %q", head)
	}
	if got := note("", false); got != "" {
		t.Errorf("a record without a head printed %q", got)
	}
	if head := recorded(); head != first {
		t.Errorf("a run that resumes a clone moved the record to %q", head)
	}
	if got := note(first, true); got != "" || recorded() != second {
		t.Errorf("seeding after a stale head printed %q and recorded %q, want %q", got, recorded(), second)
	}
	gitT(t, root.String(), "reset", "-q", "--hard", first)
	if got := note(second, false); got != "" {
		t.Errorf("host went back to a commit the clone holds, printed %q", got)
	}
	o.Branch = new(repopkg.BranchName)
	commit("three")
	if got := note(first, false); got != "" || recorded() != second {
		t.Errorf("--branch on a resumed clone printed %q and recorded %q", got, recorded())
	}
	if got := note(first, true); got != "" || recorded() != "" {
		t.Errorf("seeding from --branch printed %q and recorded %q, want nothing", got, recorded())
	}
}

// failingSeed is a backend whose Seed fails, after it made the clone when seeded is set.
type failingSeed struct {
	driver.Driver
	seeded bool
}

func (d failingSeed) Seed(context.Context, workspace.Idle, driver.SeedSpec) (bool, error) {
	return d.seeded, errors.New("seed failed")
}

// A start that fails before the clone is made leaves the record alone; one that fails after records the HEAD.
func TestRunSessionRecordsTheHeadOnceTheCloneIsMade(t *testing.T) {
	for _, seeded := range []bool{false, true} {
		c, root, slug, first, commit := headFixture(t)
		if err := workspace.SetHostHead(c, slug, first); err != nil {
			t.Fatal(err)
		}
		heads := hostHeads{now: commit("two"), prev: first}
		o := &driver.RunOptions{Tool: tool.ToolShell}
		var err error
		got := captureStderr(t, func() {
			_, _, err = runSession(c, context.Background(), failingSeed{seeded: seeded}, o, root, resolvedRun{slug: slug}, workspace.Idle{Slug: slug}, heads)
		})
		if err == nil || err.Error() != "seed failed" {
			t.Fatalf("seeded %v: runSession = %v", seeded, err)
		}
		want := first
		if seeded {
			want = heads.now
		}
		if head, _ := workspace.HostHead(c, slug); head != want || strings.Contains(got, "has moved on") {
			t.Errorf("seeded %v: recorded %q, want %q; printed %q", seeded, head, want, got)
		}
	}
}
