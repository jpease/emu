package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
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
		return captureStderr(t, func() { noteHostHead(c, o, root, slug, hostHead(ctx, root), prev, seeded) })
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

// resumeNote is what a run that resumes a clone of r's workspace seeded at prev prints.
func (r *landRepo) resumeNote(t *testing.T, prev string) string {
	t.Helper()
	ctx := context.Background()
	root := repopkg.Path{Root: r.host}
	return captureStderr(t, func() {
		noteHostHead(r.c, &driver.RunOptions{}, root, repopkg.SlugFor(r.host), hostHead(ctx, root), prev, false)
	})
}

// landFeat lands r's reviewed branch feat.
func (r *landRepo) landFeat(t *testing.T) {
	t.Helper()
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedPassword, Target: importer.TargetLocal}})
	if err := r.land(t); err != nil {
		t.Fatal(err)
	}
}

func oldClone(note string) bool { return strings.Contains(note, "this session sees an old clone") }

// A landing is not news to the workspace it came from: neither a fast-forward nor emu's own merge commit.
func TestNoteHostHeadAfterALanding(t *testing.T) {
	t.Run("fast-forward", func(t *testing.T) {
		r := newLandRepo(t)
		r.landFeat(t)
		if got := r.resumeNote(t, r.head); got != "" {
			t.Errorf("printed %q", got)
		}
		gitT(t, r.host, "commit", "-q", "--allow-empty", "-m", "outside")
		if got := r.resumeNote(t, r.head); !oldClone(got) {
			t.Errorf("after an outside commit printed %q", got)
		}
	})
	// synced is a host commit the workspace holds, so the landing is a merge with nothing else new.
	merged := func(t *testing.T) (r *landRepo, synced string) {
		r = newLandRepo(t)
		gitT(t, r.host, "commit", "-q", "--allow-empty", "-m", "host")
		synced = gitT(t, r.host, "rev-parse", "HEAD")
		r.landFeat(t)
		if parents := strings.Fields(gitT(t, r.host, "rev-list", "--parents", "-n1", "HEAD")); len(parents) != 3 {
			t.Fatalf("the landing is no merge: %q", parents)
		}
		return r, synced
	}
	t.Run("merge", func(t *testing.T) {
		r, synced := merged(t)
		if got := r.resumeNote(t, synced); got != "" {
			t.Errorf("printed %q", got)
		}
		// The host commit made before the landing is one the workspace seeded at r.head lacks.
		if got := r.resumeNote(t, r.head); !oldClone(got) {
			t.Errorf("with an outside commit before the landing printed %q", got)
		}
	})
	t.Run("changed merge", func(t *testing.T) {
		r, synced := merged(t)
		if err := os.WriteFile(filepath.Join(r.host, "extra.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, r.host, "add", "-A")
		gitT(t, r.host, "commit", "-q", "--amend", "--no-edit")
		if got := r.resumeNote(t, synced); !oldClone(got) {
			t.Errorf("printed %q", got)
		}
	})
}
