package emu

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// noteHostHead keeps the record of the host commit slug's clone holds, and prints one note when the host's HEAD has
// moved beyond it. prev is the record before this run and existing says the run resumes a clone: a run that seeds
// (the first, or --fresh) records the current HEAD instead. It reads the host's own repo only (rev-parse and one
// merge-base), no session or workspace. A seed from --branch is not HEAD's, so it records nothing and notes nothing.
func noteHostHead(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, prev string, existing bool) {
	if o.Branch != nil {
		return
	}
	out, err := repopkg.Git(ctx, root.String(), "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return
	}
	head := trimNL(out)
	if !existing {
		recordHostHead(c, slug, head)
		return
	}
	if prev == "" || prev == head {
		return
	}
	// A HEAD the clone already holds (the host went back to an older commit) is not news.
	if _, err := repopkg.Git(ctx, root.String(), "merge-base", "--is-ancestor", head, prev); err == nil {
		return
	}
	sys.Info("note: the host's HEAD (%s) has moved on since this workspace was seeded or synced (%s); the session sees the old clone. emu sync fetches the new commits into refs/host/, emu run --fresh re-clones",
		short(head), short(prev))
}

// recordHostHead records head as the commit slug's clone holds, with a warning when it cannot.
func recordHostHead(c *config.Config, slug repopkg.Slug, head string) {
	if err := workspace.SetHostHead(c, slug, head); err != nil {
		sys.Info("warning: cannot record the host HEAD of workspace %s: %v", slug, err)
	}
}

func trimNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func short(h string) string {
	if len(h) > 9 {
		return h[:9]
	}
	return h
}
