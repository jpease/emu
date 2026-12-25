package task

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ListOptions is a parsed emu task ls: the repo, the one state to list ("": every state), the tasks to list (nil:
// every task), the wait on them (#53, D-260), whether to list the tasks the conflict check cannot place too (All,
// #98) and the output form.
type ListOptions struct {
	RepoArg string
	State   string
	Names   []repo.TaskName
	Wait    sys.Timeout // 0: no wait; else wait up to Wait for a selected task to finish, and exit by the outcome
	All     bool
	JSON    bool
}

// HideAfter is how long after its last recorded state a finished task the conflict check cannot place stays in
// emu task ls without --all (#98, DECISIONS D-442).
const HideAfter = 14 * 24 * time.Hour

// The exit statuses of emu task ls --wait that are no failure (D-260): 0 is a selected task finished.
const (
	// ExitWaitOver is the wait running out with every watched task still queued or running: call again to go on.
	ExitWaitOver = 3
	// ExitNothingToWait is a wait on selected tasks none of which was queued or running: nothing will finish.
	ExitNothingToWait = 4
)

// states are the states a reader sees (view), in the order docs/design/host-tasks.md section 4.4 gives them.
var states = []string{workspace.TaskQueued, workspace.TaskRunning, workspace.TaskWaiting, workspace.TaskEnded, workspace.TaskImported, workspace.TaskRefused}

// ParseState checks a state filter: "" (every state) or one of the six states.
func ParseState(s string) (string, error) {
	if s != "" && !slices.Contains(states, s) {
		return "", sys.Errorf("unknown task state %q: one of %s", clipArg(s), strings.Join(states, ", "))
	}
	return s, nil
}

// clipArg keeps a caller's argument short and on one line in a message.
func clipArg(s string) string {
	s = sys.SanitizeLine(s)
	if r := []rune(s); len(r) > 32 {
		return string(r[:32]) + "..."
	}
	return s
}

// ListEntry is one task of `emu task ls --json` and of the control surface's task_list (#39): the fields of
// StatusDoc a caller needs to pick the task to look at, with its branches counted, their verify results folded
// into one and their conflicts counted (#42). Detail is session text (StatusDoc's), so the list that holds the entry
// is marked untrusted.
type ListEntry struct {
	Name       string     `json:"name"`
	Repo       string     `json:"repo"`
	State      string     `json:"state"`
	Detail     string     `json:"detail"`
	Tool       *string    `json:"tool"`     // as StatusDoc's
	Model      *string    `json:"model"`    // as StatusDoc's
	Cause      *string    `json:"cause"`    // as StatusDoc's
	RetryAt    *time.Time `json:"retry_at"` // as StatusDoc's
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	DeadlineAt *time.Time `json:"deadline_at"`
	// Branches counts the branches imported from the task's workspace but those still at one of the task's seed
	// commits, which Unchanged counts (D-220), and those another finished task's branch holds, which Superseded
	// counts (#71, D-301); the first two null when they could not be read, Superseded null too while the task is
	// queued or running.
	Branches   *int `json:"branches"`
	Unchanged  *int `json:"unchanged"`
	Superseded *int `json:"superseded"`
	// Landed counts the branches of Branches whose work the checked-out branch or its upstream holds (state landed or
	// pushed), as emu task forget --landed counts them (#248); null as Branches is. A task whose Landed equals its
	// Branches, at least one, is fully landed.
	Landed *int `json:"landed"`
	// Verify is the verify result of the task's branches taken together: flagged when any branch's tip is flagged,
	// passed when every branch's tip passed, not_run otherwise. null when the task has no branch or its branches
	// could not be read.
	Verify *string `json:"verify"`
	// Flagged is each counted branch whose tip's verify result flags it, with the base's verify state beside it and the
	// last lines of its output (FlaggedBranch); [] for none, null when the branches could not be read.
	Flagged []FlaggedBranch `json:"flagged"`
	// Conflicts counts the conflicts emu task conflicts reports for the task's branches: merges with the checked-out
	// branch or with another finished task's branch that conflict. null while the task is queued or running, and when
	// its branches could not be read or no merge could be worked out.
	Conflicts *int     `json:"conflicts"`
	Notes     []string `json:"notes"`
}

// FlaggedBranch is a task's branch whose tip's verify result flags it: VerifyBase is the base's verify state beside
// it (importer.BranchStatus's; it never clears the flag, D-148) and VerifyTail the last lines of its output that are
// not blank, at most five. Branch and VerifyTail are session text.
type FlaggedBranch struct {
	Branch     string   `json:"branch"`
	Commit     string   `json:"commit"`
	VerifyBase string   `json:"verify_base"`
	VerifyTail []string `json:"verify_tail"`
}

// flaggedOf is the branches of bs whose tips are flagged, in order; never nil.
func flaggedOf(bs []importer.BranchStatus) []FlaggedBranch {
	out := []FlaggedBranch{}
	for _, b := range bs {
		if b.Verify == importer.VerifyFlagged {
			out = append(out, FlaggedBranch{Branch: b.Branch, Commit: b.Commit, VerifyBase: b.VerifyBase, VerifyTail: append([]string{}, b.VerifyTail...)})
		}
	}
	return out
}

// ListDoc is `emu task ls --json`: the repo's tasks by name, the names of those left out as unplaced (Hidden, #98),
// and notes on the conflict check that concern every task.
type ListDoc struct {
	Tasks []ListEntry `json:"tasks"`
	// Hidden names the tasks left out because they finished more than HideAfter ago and the conflict check cannot
	// place their work (unplaced); emu task ls --all lists them. Always empty for task_list and with --names.
	Hidden    []string `json:"hidden"`
	Untrusted bool     `json:"untrusted"`
	Notes     []string `json:"notes"`
}

// List prints every task of the repo, or those o.Names selects, or those in state o.State. With o.Wait it first
// waits up to it for a selected task that was queued or running to finish (ListWait), prints the list with the tasks
// that finished, and returns ExitWaitOver or ExitNothingToWait as an exit status when none did.
func List(h Host, o ListOptions) error {
	r, err := h.locate(o.RepoArg)
	if err != nil {
		return err
	}
	d, watched, err := h.ListWait(r.root, r.parent, o.Names, o.State, o.Wait.Duration(), o.Names == nil && !o.All)
	if err != nil {
		return err
	}
	switch {
	case o.Wait == 0 && o.JSON:
		return sys.WriteJSON(h.Out, d.ListDoc)
	case o.Wait == 0:
		_, err = fmt.Fprint(h.Out, d.text())
		return err
	case o.JSON:
		err = sys.WriteJSON(h.Out, d)
	default:
		_, err = fmt.Fprint(h.Out, d.text()+d.waitText(watched, o.Wait))
	}
	switch {
	case err != nil:
		return err
	case len(d.Finished) > 0:
		return nil
	case watched == 0:
		return sys.ExitError{Code: ExitNothingToWait}
	}
	return sys.ExitError{Code: ExitWaitOver}
}

// Listing is the list of tasks ts of the repo at root, keeping only those in state ("": all) as a reader takes them
// at now; parent is the repo's slug. When a kept task is finished, the conflict check (scanConflicts) takes every
// finished task of the repo. Only the kept tasks' branches are read, and those of every finished task for the check;
// each once. With hide, a kept task the check cannot place (unplaced) is named in Hidden instead of listed.
func (h Host) Listing(root repo.Path, parent repo.Slug, ts []workspace.Task, state string, now time.Time, hide bool) ListDoc {
	d := ListDoc{Tasks: []ListEntry{}, Hidden: []string{}, Untrusted: true, Notes: []string{}}
	var kept []workspace.Task
	finished := false
	for _, t := range ts {
		if st := StateAt(t, now); state == "" || st == state {
			kept = append(kept, t)
			finished = finished || !Active(st)
		}
	}
	var landed []string // the listed tasks that are fully landed
	branches := h.branchReader()
	var scan conflictScan
	if finished {
		scan = h.scanConflicts(root, parent, now, branches, "")
		d.Notes = append(d.Notes, scan.repo...)
	}
	for _, t := range kept {
		s := view(t, now)
		st := s.State
		e := ListEntry{Name: t.Name.String(), Repo: root.String(), State: st, Detail: sys.SanitizeLine(s.Detail),
			Tool: orNil(t.Tool), Model: orNil(t.Model), Cause: orNil(s.Cause), RetryAt: utcOrNil(s.RetryAt), StartedAt: t.Created.UTC(), UpdatedAt: utcOrNil(t.Status.Updated), Notes: []string{}}
		if st == workspace.TaskRunning {
			e.DeadlineAt = utcOrNil(t.Status.Deadline)
		}
		fillBranches(&e, t, scan, branches)
		cs := scan.of(e.Name)
		if cs != nil {
			n := len(cs)
			e.Conflicts = &n
		}
		if hide && unplaced(t, st, cs, now) {
			d.Hidden = append(d.Hidden, e.Name)
			continue
		}
		e.Notes = append(e.Notes, scan.notes[e.Name]...)
		d.Tasks = append(d.Tasks, e)
		if !Active(st) && e.fullyLanded() {
			landed = append(landed, e.Name)
		}
	}
	if len(landed) > 0 {
		d.Notes = append(d.Notes, landedNote(landed, root))
	}
	return d
}

// fillBranches sets e's branch counts, verify result and landed count from the branches of task t, or a note saying
// they could not be read; scan is the conflict check's, for the superseded ones.
func fillBranches(e *ListEntry, t workspace.Task, scan conflictScan, branches func(workspace.Task) ([]importer.BranchStatus, error)) {
	bs, err := branches(t)
	if err != nil {
		e.Notes = append(e.Notes, "the task's branches could not be read: "+sys.SanitizeLine(err.Error()))
		return
	}
	work, unchanged := splitSeeded(t, bs, statusBranch)
	if sup := scan.supersededOf(e.Name); sup != nil {
		work = splitSuperseded(work, sup, statusBranch)
		s := len(sup)
		e.Superseded = &s
	}
	n, u, l := len(work), len(unchanged), landedIn(work)
	e.Branches, e.Unchanged, e.Verify, e.Flagged, e.Landed = &n, &u, verifyOf(work), flaggedOf(work), &l
}

// landedIn is how many of bs hold work the checked-out branch or its upstream holds.
func landedIn(bs []importer.BranchStatus) int {
	n := 0
	for _, b := range bs {
		if b.State == importer.StateLanded || b.State == importer.StatePushed {
			n++
		}
	}
	return n
}

// fullyLanded reports whether every branch of the task's work is landed, and there is one: what emu task forget
// --landed forgets.
func (e ListEntry) fullyLanded() bool {
	return e.Branches != nil && e.Landed != nil && *e.Landed > 0 && *e.Landed == *e.Branches
}

// landedNote tells a reader that the tasks named are finished history, and whose step retiring them is (#248).
func landedNote(names []string, root repo.Path) string {
	what := fmt.Sprintf("%d tasks are", len(names))
	if len(names) == 1 {
		what = "1 task is"
	}
	return fmt.Sprintf("%s fully landed (every branch of its work is in the checked-out branch or its upstream): finished history, nothing pending; "+
		"retiring them is the owner's step%semu task forget --landed %s", what, sys.RunJoint, sys.ShellQuote(root.String()))
}

// unplaced reports whether task t, in state st at now with conflicts cs (scanConflicts' of; nil when not known), is
// one emu task ls leaves out without --all (#98, D-442): finished, its last state recorded more than HideAfter ago,
// and with work the conflict check cannot place on the checked-out branch: a branch that conflicts with it, or
// conflicts that could not be worked out. A task whose branches are all landed, unchanged or superseded, or merge
// cleanly with the checked-out branch, stays listed.
func unplaced(t workspace.Task, st string, cs []Conflict, now time.Time) bool {
	last := t.Status.Updated
	if last.IsZero() {
		last = t.Created
	}
	if Active(st) || now.Sub(last) <= HideAfter {
		return false
	}
	return cs == nil || slices.ContainsFunc(cs, func(c Conflict) bool { return c.A.Host || c.B.Host })
}

// verifyOf folds the verify results of a task's branches into one (ListEntry.Verify); nil for no branch.
func verifyOf(bs []importer.BranchStatus) *string {
	if len(bs) == 0 {
		return nil
	}
	v := importer.VerifyPassed
	for _, b := range bs {
		switch b.Verify {
		case importer.VerifyFlagged:
			v = importer.VerifyFlagged
			return &v
		case importer.VerifyPassed:
		default:
			v = importer.VerifyNotRun
		}
	}
	return &v
}

func (d ListDoc) text() string {
	if len(d.Tasks) == 0 && len(d.Hidden) == 0 {
		return "no tasks\n"
	}
	var out, details, flagged strings.Builder
	for _, e := range d.Tasks {
		out.WriteString(e.line())
		if e.Detail != "" {
			fmt.Fprintf(&details, "task %s: %s\n", e.Name, e.Detail)
		}
		for _, f := range e.Flagged {
			fmt.Fprintf(&flagged, "task %s branch %s at %s: verify %s\n%s", e.Name, sys.SanitizeLine(f.Branch), shortSHA(f.Commit),
				importer.VerifyLabel(importer.VerifyFlagged, f.VerifyBase), tailLines(f.VerifyTail, "  "))
		}
	}
	out.WriteString(sessionText("TASK DETAILS", details.String()))
	out.WriteString(sessionText("TASK VERIFY", flagged.String()))
	for _, e := range d.Tasks {
		for _, n := range e.Notes {
			sys.Say(&out, sys.NoteLine, "task %s: %s", e.Name, n)
		}
	}
	if n := len(d.Hidden); n > 0 {
		what := fmt.Sprintf("%d tasks", n)
		if n == 1 {
			what = "1 task"
		}
		fmt.Fprintf(&out, "hidden: %s (%s) finished over %d days ago with work the conflict check cannot place on the checked-out branch; "+
			"emu task ls --all lists them, emu task forget retires them\n", what, strings.Join(d.Hidden, ", "), int(HideAfter/(24*time.Hour)))
	}
	out.WriteString(notesText(d.Notes))
	return out.String()
}

// line is entry e's line of the text form: its state with the provider's cause, times and counts; no session text.
func (e ListEntry) line() string {
	var out strings.Builder
	fmt.Fprintf(&out, "task %s: %s", e.Name, e.State)
	if e.Cause != nil {
		fmt.Fprintf(&out, " (%s)", causeLabel(*e.Cause, e.RetryAt))
	}
	fmt.Fprintf(&out, ", started %s", e.StartedAt.Format(time.RFC3339))
	if e.DeadlineAt != nil {
		fmt.Fprintf(&out, ", deadline %s", e.DeadlineAt.Format(time.RFC3339))
	}
	switch {
	case e.Branches == nil:
	case e.Verify == nil:
		fmt.Fprintf(&out, ", %s", branchCount(*e.Branches))
	default:
		fmt.Fprintf(&out, ", %s, verify %s", branchCount(*e.Branches), importer.VerifyLabel(*e.Verify, sharedBase(e.Flagged)))
	}
	if e.Unchanged != nil && *e.Unchanged > 0 {
		fmt.Fprintf(&out, ", %d unchanged", *e.Unchanged)
	}
	if e.Superseded != nil && *e.Superseded > 0 {
		fmt.Fprintf(&out, ", %d superseded", *e.Superseded)
	}
	if e.Landed != nil && *e.Landed > 0 {
		fmt.Fprintf(&out, ", %d landed", *e.Landed)
	}
	if e.Conflicts != nil && *e.Conflicts > 0 {
		fmt.Fprintf(&out, ", %s", conflictCount(*e.Conflicts))
	}
	out.WriteString("\n")
	return out.String()
}

// sharedBase is the base state the flagged branches fs share, for the list line; "" when there are none, or when
// their bases differ (each is named in the text's TASK VERIFY block).
func sharedBase(fs []FlaggedBranch) string {
	if len(fs) == 0 {
		return ""
	}
	for _, f := range fs[1:] {
		if f.VerifyBase != fs[0].VerifyBase {
			return ""
		}
	}
	return fs[0].VerifyBase
}

// tailLines is the last lines of a flagged branch's output, one per line after indent and "| ", as the text forms
// show them; "" for none.
func tailLines(lines []string, indent string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(indent + "| " + sys.SanitizeLine(l) + "\n")
	}
	return b.String()
}

func conflictCount(n int) string {
	if n == 1 {
		return "1 conflict"
	}
	return fmt.Sprintf("%d conflicts", n)
}

func branchCount(n int) string {
	if n == 1 {
		return "1 branch"
	}
	return fmt.Sprintf("%d branches", n)
}
