package task

import (
	"fmt"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Landable is the tasks' part of emu land with no --branch (#215, D-535) in the work tree here, whose tasks are its
// main checkout's from a linked worktree (D-240): each branch imported from a task that it may land, with what orders
// it, and each it leaves out, with why. It leaves out every branch of a queued or running task, a branch still at a
// commit its task was seeded with (unchanged) and one whose work another task's branch holds (superseded, measured
// against here's checked-out branch as emu task conflicts measures it); importer.Landables.Take decides the rest from
// the branch's state and verify result. It reads only refs and emu's records: the task records, the branch states and
// the patch ids. Nothing a session wrote picks a branch.
func (h Host) Landable(here repo.Path, now time.Time) (importer.Landables, error) {
	r, err := h.locate(here.String())
	if err != nil {
		return importer.Landables{}, err
	}
	branches := h.branchReader()
	sup := h.scanSides(r.here, r.parent, now, branches).doc.Superseded
	var l importer.Landables
	for _, t := range workspace.TasksOf(h.C, r.parent) {
		name, state := t.Name.String(), StateAt(t, now)
		bs, err := branches(t)
		if err != nil {
			l.LeftOut = append(l.LeftOut, importer.LeftOutDoc{Task: name, Reason: importer.LeftUnread,
				Detail: "the task's branches could not be read: " + sys.SanitizeLine(err.Error()), Paths: []string{}, Untrusted: true})
			continue
		}
		for _, b := range bs {
			switch by := supersededBy(sup, name, b); {
			case state == workspace.TaskQueued:
				l.Leave(name, b, importer.LeftQueued, "its task is queued")
			case Active(state):
				l.Leave(name, b, importer.LeftRunning, "its task is running")
			case b.State != importer.StateLanded && t.AtSeed(b.Commit):
				l.Leave(name, b, importer.LeftUnchanged, "it is still at a commit its task was seeded with: none of the task's work")
			case by != nil:
				l.Leave(name, b, importer.LeftSuperseded, fmt.Sprintf("%s (%s) holds its work", by.text(), shortSHA(by.Commit)))
			default:
				l.Take(importer.LandCandidate{Task: name, Slug: t.Slug, Branch: b.Ref, Commit: b.Commit, Issues: t.Issues, Finished: t.Status.Updated}, b)
			}
		}
	}
	return l, nil
}

// supersededBy is the branch whose work holds branch b of task name, among sup; nil when b is not superseded.
func supersededBy(sup []Superseded, name string, b importer.BranchStatus) *ConflictSide {
	for _, s := range sup {
		if s.Task == name && s.Branch == b.Branch && s.Commit == b.Commit {
			return &s.By
		}
	}
	return nil
}
