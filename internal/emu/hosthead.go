package emu

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// hostHeads are the host commits a run's note compares: now is the host's HEAD as read before seeding, prev the one the
// record held then. "" is unknown.
type hostHeads struct{ now, prev string }

// hostHead is the commit the host repo at root is on, "" when it cannot be read.
func hostHead(ctx context.Context, root repopkg.Path) string {
	out, err := repopkg.Git(ctx, root.String(), "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return trimNL(out)
}

// noteHostHead keeps the record of the host commit slug's clone holds, after the backend's Seed. seeded says the run
// made the clone: head is then recorded, or nothing for a seed from --branch, which is not HEAD's, and nothing is
// printed. A run that resumes a clone leaves the record alone and prints one note when the host's HEAD has moved beyond
// prev; with --branch it notes nothing. It reads the host's own repo only (one merge-base), no session or workspace.
func noteHostHead(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, head, prev string, seeded bool) {
	if seeded {
		if o.Branch != nil {
			head = ""
		}
		recordHostHead(c, slug, head)
		return
	}
	if o.Branch != nil || head == "" || prev == "" || prev == head {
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
