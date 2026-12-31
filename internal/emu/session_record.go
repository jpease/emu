package emu

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// sessionRecord writes one emu run's start and end lines to the session record (workspace.SessionsPath).
type sessionRecord struct {
	c     *config.Config
	base  workspace.SessionEvent // repo and slug, then the session id once started
	notes *driver.SessionNotes
	start bool // the start line was written: only then is an end line
}

// newSessionRecord prepares the record of a session of o on backend kind; the backend's start call writes the start
// line, with the flags that matter (--yolo, staged GitHub text, published ports) and never a prompt or key. ctx is the
// trace parent of that write.
func newSessionRecord(ctx context.Context, c *config.Config, kind workspace.Kind, o *driver.RunOptions, root repopkg.Path, slug repopkg.Slug) *sessionRecord {
	r := &sessionRecord{c: c, base: workspace.SessionEvent{Repo: root.String(), Slug: slug.String()}}
	r.notes = &driver.SessionNotes{OnStart: func(s driver.SessionStart) {
		_, span := sys.StartSpan(ctx, spanSessionRecord)
		defer span.End(nil)
		r.base.Session = s.ID
		e := r.base
		e.Event, e.Tool, e.Route, e.Net, e.Yolo = workspace.EventStart, string(o.Tool), string(kind), string(o.Net), o.Yolo
		e.Issues, e.PRs, e.IssueList = o.Issues, o.PRs, o.IssueList
		e.Publish = slices.Concat(o.RepoPublish, o.Publish)
		e.Addr, e.VMSlot, e.Image, e.PID = s.Addr, s.VMSlot, s.Image, os.Getpid()
		// Zero when unreadable: the session's deadline then bounds it in emu denied even while this process runs.
		e.PIDStart, _, _ = sys.StartOf(e.PID)
		e.Deadline = s.Deadline.UTC().Truncate(time.Second)
		workspace.NoteSession(c, e)
		r.start = true
	}}
	return r
}

// ended writes the end line of a session that started: its exit status and why it ended.
func (r *sessionRecord) ended(rc int, err error) {
	if !r.start {
		return
	}
	e := r.base
	e.Event, e.Exit, e.Reason = workspace.EventEnd, &rc, r.notes.Reason()
	switch {
	case err != nil:
		e.Error = err.Error()
	case e.Reason == "":
		e.Reason = "exited"
	}
	workspace.NoteSession(r.c, e)
}
