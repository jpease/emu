package emu

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// hostHeads are the host commits a run's note compares: now is the host's HEAD as read before seeding, prev the one the
// record held then. "" is unknown.
type hostHeads struct{ now, prev string }

// newClone is a clone this run made. workSeed is the temporary commit of the host's uncommitted changes in it, "" for
// none.
type newClone struct{ workSeed string }

// hostHead is the commit the host repo at root is on, "" when it cannot be read.
func hostHead(ctx context.Context, root repopkg.Path) string {
	out, err := repopkg.Git(ctx, root.String(), "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return trimNL(out)
}

// noteHostHead keeps the record of what slug's clone on route k holds, after the backend's Seed. seeded is the clone the
// run made, nil for a resumed one: head is then recorded, or nothing for a seed from --branch, which is not HEAD's, and nothing
// is printed, as the seed says what it left out. A run that resumes a clone leaves the record alone and notes what the
// clone lacks. It reads the host's own repo and the session record, no session or workspace.
func noteHostHead(ctx context.Context, c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, k workspace.Kind,
	head, prev string, seeded *newClone) {
	if seeded != nil {
		if o.Branch != nil {
			head = ""
		}
		if err := workspace.SetSeeded(c, slug, k, head, seeded.workSeed); err != nil {
			sys.Warn("cannot record what workspace %s was seeded with: %v", slug, err)
		}
		return
	}
	noteMovedHead(c, o, root, slug, head, prev)
	// A task's session is not the owner's run, and emu sync does not reach its workspace.
	if !o.Task && repopkg.HasUncommitted(ctx, root.String()) {
		name := repopkg.NameIn(root.String(), slug).Flag()
		if workspace.WorkSeed(c, slug, k) != "" {
			sys.Note("this session has your uncommitted changes as they were when it was cloned\n  emu run --fresh%s clones them again", name)
			return
		}
		sys.Note("uncommitted changes are not in this session: %s\n  commit them, then run emu sync%s %s",
			root.String(), name, sys.ShellQuote(root.String()))
	}
}

// noteMovedHead prints one note when the host's HEAD has moved beyond prev; with --branch it notes nothing.
func noteMovedHead(c *config.Config, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug, head, prev string) {
	if o.Branch != nil || head == "" || prev == "" || prev == head {
		return
	}
	// Neither a HEAD the clone already holds (the host went back to an older commit) nor the landing of its own work is
	// news.
	if importer.OnlyLandings(root.String(), prev, head, landedFrom(c, slug)) {
		return
	}
	sys.Note("this session sees an old clone: the host's HEAD moved from %s to %s\n  emu sync adds the new commits under refs/host/; emu run --fresh re-clones\n%s",
		short(prev), short(head), sys.TryLine("emu sync"+repopkg.NameIn(root.String(), slug).Flag()+" "+sys.ShellQuote(root.String())))
}

// landedFrom is the commits emu land merged from the imported branches of workspace slug, as the session record has
// them; none when it cannot be read. A push lands nothing in the host repo, and the commit of an applied landing is the
// owner's.
func landedFrom(c *config.Config, slug repopkg.Slug) []string {
	es, err := workspace.ReadSessions(c, repopkg.Slug{})
	if err != nil {
		return nil
	}
	var commits []string
	for _, e := range es {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionLand && e.Mode == workspace.LandMerge && e.Workspace == slug.String() {
			commits = append(commits, e.Commit)
		}
	}
	return commits
}

// recordHostHead records head as the commit slug's clone on route k holds, with a warning when it cannot.
func recordHostHead(c *config.Config, slug repopkg.Slug, k workspace.Kind, head string) {
	if err := workspace.SetHostHead(c, slug, k, head); err != nil {
		sys.Warn("cannot record the host HEAD of workspace %s: %v", slug, err)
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
