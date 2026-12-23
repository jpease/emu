package task

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ForgetOptions is a parsed emu task forget (#98): the tasks named, or with Landed every task of the repo whose work
// landed.
type ForgetOptions struct {
	Names   []repo.TaskName
	Landed  bool
	RepoArg string
	Surface workspace.Surface // what called, for the session record; the zero value is the terminal
}

// forgetCheck is what forget finds of one task before its workspace is planned for removal: why it stays (none when
// it may go) with the command that helps, its imported refs, and how many of its branches of work are landed (or
// pushed) and how many are not. Branches still at a seed (D-220) and superseded ones (D-301) are neither.
type forgetCheck struct {
	why, try         string
	refs             []importer.BranchStatus
	landed, unlanded int
}

// dropsRefs reports whether the task's imported refs go with it: none of its work is left only there.
func (c forgetCheck) dropsRefs() bool { return c.unlanded == 0 }

// Forget retires finished tasks of the repo (#98, DECISIONS D-441): each task's workspace goes as emu rm removes a
// task's (it must be idle and hold no work emu import has not brought back), with its record, which frees the name,
// and its imported refs under refs/agent/<workspace>/ when every branch of its work is landed (or pushed), so the task
// leaves emu task ls and every conflict check. A task with a branch of work not landed is forgotten with its refs
// kept, as emu rm keeps them. Its runner log goes too, with the rotated copy.
//
// A first check picks the tasks to plan. The plan holds the repo's tasks lock and each planned workspace's lock, so no
// import writes their refs and no task changes state; the check runs again there, on the records and refs as they are
// then, and only that answer counts. Named tasks go together or not at all at either check: one queued, running,
// waiting, in use or holding unimported work refuses the command, naming each. With Landed every task of the repo
// whose branches of work are all landed (at least one) is forgotten, and each other one is listed as kept with the
// reason.
//
// Each planned task then goes in turn, the locks still held: its refs first (forgetRefs), then its workspace and
// record. A failure stops that task alone, and the others still go: refs that could not be deleted keep the whole
// task; a workspace that could not be removed keeps the task's workspace and record, its refs already gone, and a
// named forget of it finishes it.
func Forget(h Host, o ForgetOptions) error {
	r, err := h.locate(o.RepoArg)
	if err != nil {
		return err
	}
	ts, err := h.selectTasks(r.root, r.parent, o.Names, true)
	if err != nil {
		return err
	}
	_, names, kept := h.checkAll(ts, r.root, r.parent, o.Landed)
	if !o.Landed && len(kept) > 0 {
		return forgetRefusal(kept)
	}
	if len(names) == 0 {
		_, _ = fmt.Fprint(h.Out, strings.Join(kept, ""), "no task to forget\n")
		return nil
	}
	plan, held, err := workspace.PlanTasksRemoval(h.C, r.parent, h.Backend(r.root), names)
	if err != nil {
		return err
	}
	for _, k := range held {
		kept = append(kept, keptLine(k.Task.Name.String(), k.Why, k.Try))
	}
	checks, _, rekept := h.checkAll(plan.Tasks(), r.root, r.parent, o.Landed)
	kept = append(kept, rekept...)
	if !o.Landed && len(kept) > 0 {
		plan.Release()
		return forgetRefusal(kept)
	}
	if len(checks) == 0 {
		plan.Release()
		_, _ = fmt.Fprint(h.Out, strings.Join(kept, ""), "no task to forget\n")
		return nil
	}
	plan.Retain(func(t workspace.Task) bool { _, ok := checks[t.Name]; return ok })
	_, _ = fmt.Fprint(h.Out, strings.Join(kept, ""))
	return h.removeChecked(plan, checks, r.root, o.Surface)
}

// removeChecked removes the tasks of plan, of the repo at root, each with its refs first when its check says they go
// (forgetRefs), and says what went of each; the error names each task a failure kept, whole or in part.
func (h Host) removeChecked(plan *workspace.TaskRemoval, checks map[repo.TaskName]forgetCheck, root repo.Path, surface workspace.Surface) error {
	dropped := map[repo.TaskName]bool{}
	results := plan.RemoveEach(func(t workspace.Task) error {
		ok, err := h.forgetRefs(t, root, checks[t.Name])
		dropped[t.Name] = ok
		return err
	})
	var failed error
	for _, res := range results {
		t, c := res.Task, checks[res.Task.Name]
		switch {
		case res.Err != nil && dropped[t.Name]:
			failed = errors.Join(failed, sys.Errorf("cannot remove task %s (workspace %s): %v; its imported refs were deleted, as its work is landed, "+
				"and its workspace and record stay (try: emu task forget %s %s)", t.Name, t.Slug, res.Err, t.Name, sys.ShellQuote(root.String())))
		case res.Err != nil:
			failed = errors.Join(failed, sys.Errorf("cannot forget task %s (workspace %s): %v; nothing of it was removed", t.Name, t.Slug, res.Err))
		default:
			workspace.NoteTaskForget(h.C, workspace.TaskAction{Root: root, Task: t, Surface: surface}, dropped[t.Name])
			removeFiles(h.logPath(t), h.logPath(t)+".1")
			_, _ = fmt.Fprint(h.Out, forgotLine(t, c, dropped[t.Name]))
		}
	}
	return failed
}

// checkAll is checkForget of each of ts, the tasks of the repo at root (slug parent): the checks of those that may go,
// with their names, and a kept line for each other one. With landed, a task with no landed branch or one of work not
// landed stays too.
func (h Host) checkAll(ts []workspace.Task, root repo.Path, parent repo.Slug, landed bool) (map[repo.TaskName]forgetCheck, []repo.TaskName, []string) {
	now := time.Now()
	branches := h.branchReader()
	scan := h.scanSides(root, parent, now, branches)
	checks := map[repo.TaskName]forgetCheck{}
	var names []repo.TaskName
	var kept []string
	for _, t := range ts {
		c := h.checkForget(t, root, now, branches, scan)
		if landed && c.why == "" && (c.landed == 0 || c.unlanded > 0) {
			c.why = notLandedWhy(c)
		}
		if c.why != "" {
			kept = append(kept, keptLine(t.Name.String(), c.why, c.try))
			continue
		}
		checks[t.Name] = c
		names = append(names, t.Name)
	}
	return checks, names, kept
}

// forgetRefs deletes task t's imported refs, with the records of them, when c says none of its work is left only there
// (dropped); RemoveEach runs it before the task's workspace goes, so a failure keeps the whole task.
func (h Host) forgetRefs(t workspace.Task, root repo.Path, c forgetCheck) (dropped bool, err error) {
	if !c.dropsRefs() {
		return false, nil
	}
	if err := importer.DropImported(root.String(), t.Slug, c.refs); err != nil {
		return false, sys.Errorf("its imported refs under %s could not be deleted: %v", t.RefPrefix(), err)
	}
	dropRefRecords(h, t)
	return true, nil
}

// checkForget is what forget finds of task t of the repo at root at now: it stays while it is queued, running or
// waiting for an answer, or when its branches cannot be read; scan is the conflict check's sides, for the superseded
// branches.
func (h Host) checkForget(t workspace.Task, root repo.Path, now time.Time, branches func(workspace.Task) ([]importer.BranchStatus, error),
	scan conflictScan) forgetCheck {
	name := t.Name.String()
	cancel := "emu task cancel " + name + " " + sys.ShellQuote(root.String())
	switch st := StateAt(t, now); st {
	case workspace.TaskQueued, workspace.TaskRunning:
		return forgetCheck{why: "is " + st, try: cancel}
	case workspace.TaskWaiting:
		return forgetCheck{why: "is waiting for an answer", try: cancel}
	}
	bs, err := branches(t)
	if err != nil {
		return forgetCheck{why: "has branches that could not be read: " + sys.SanitizeLine(err.Error())}
	}
	c := forgetCheck{refs: bs}
	work, _ := splitSeeded(t, bs, statusBranch)
	if sup := scan.supersededOf(name); sup != nil {
		work = splitSuperseded(work, sup, statusBranch)
	}
	for _, b := range work {
		if b.State == importer.StateLanded || b.State == importer.StatePushed {
			c.landed++
		} else {
			c.unlanded++
		}
	}
	return c
}

// notLandedWhy is why forget --landed keeps a task c says has no work landed, or work not landed.
func notLandedWhy(c forgetCheck) string {
	if c.unlanded > 0 {
		return fmt.Sprintf("has %s of work not landed", branchCount(c.unlanded))
	}
	return "has no landed branch"
}

// keptLine is one task forget leaves, with why and the command that helps ("" for none).
func keptLine(name, why, try string) string {
	if try != "" {
		why += " (try: " + try + ")"
	}
	return "kept task " + name + ": " + why + "\n"
}

// forgetRefusal refuses a forget of named tasks, naming each that stays.
func forgetRefusal(kept []string) error {
	return sys.RefuseNoTry(strings.TrimSuffix(strings.Join(kept, ""), "\n") + "\nnothing was forgotten")
}

// forgotLine says what went of task t; its refs stay (not dropped) only for work not landed (forgetRefs).
func forgotLine(t workspace.Task, c forgetCheck, dropped bool) string {
	switch {
	case dropped && len(c.refs) > 0:
		return fmt.Sprintf("forgot task %s (workspace %s): its workspace, record and imported refs (%s)\n", t.Name, t.Slug, branchCount(len(c.refs)))
	case dropped:
		return fmt.Sprintf("forgot task %s (workspace %s): its workspace and record\n", t.Name, t.Slug)
	}
	return fmt.Sprintf("forgot task %s (workspace %s): its workspace and record; its imported refs under %s stay, as %s of its work %s not landed\n",
		t.Name, t.Slug, t.RefPrefix(), branchCount(c.unlanded), isAre(c.unlanded))
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// dropRefRecords deletes what the host keeps about task t's imported refs once they are gone: the reviewed and
// published records and the verify results, which describe nothing any more.
func dropRefRecords(h Host, t workspace.Task) {
	removeFiles(workspace.ReviewedRecordPath(h.C, t.Slug), workspace.PublishedRecordPath(h.C, t.Slug),
		importer.VerifyStore(h.C.StateDir, t.Slug), importer.VerifyBaseStore(h.C.StateDir, t.Slug))
}

// removeFiles deletes what a forgotten task leaves behind. A missing file is fine; any other failure warns.
func removeFiles(paths ...string) {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		}
	}
}
