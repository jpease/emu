package task

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ShowOptions is a parsed emu task status or emu task result.
type ShowOptions struct {
	Name    repo.TaskName
	RepoArg string
	JSON    bool
}

// startingGrace is how long a task whose record has no state yet counts as starting: start records the runner
// within moments of opening the task.
const startingGrace = time.Minute

// StatusDoc is `emu task status --json` (docs/design-host-tasks.md section 5.2): where the task stands and what
// emu offers next. Everything in it is emu's own record or computed from refs, except Detail, which can quote an
// import refusal (paths and branch names the session wrote) and the branch names: Untrusted is always true, and
// each branch carries its own. Nothing the session wrote decides AllowedActions (rule R5).
type StatusDoc struct {
	Name  string `json:"name"`
	Repo  string `json:"repo"`
	State string `json:"state"` // queued, running, waiting, ended, imported or refused
	// Detail says why the task is in State, as the runner recorded it; "" when there is nothing to add.
	Detail string `json:"detail"`
	// ExitStatus is the tool's exit status once its session ran; null while it runs, and for a session that never
	// started.
	ExitStatus *int `json:"exit_status"`
	// EndReason is why emu or the backend ended the session, from a fixed set a program can match: deadline (the
	// session's timeout), idle-timeout (the tool wrote nothing for idle_timeout), disk-floor (free disk fell below
	// min_free), oom (the memory cap), signal, egress-lost and vm-exited. Detail names the limit that applied. null when
	// the tool exited on its own, the task was cancelled, or its session never ran.
	EndReason *string `json:"end_reason"`
	// StartedAt is when emu opened the task; UpdatedAt is when emu last recorded a change of its state (null for a task
	// that was never started); DeadlineAt is when the running session's own deadline (--timeout) ends it, null unless
	// the task is running and its session has started. With the time of the call they tell a 30-second-old running
	// task from a 3-hour-old one.
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	DeadlineAt *time.Time `json:"deadline_at"`
	// Branches is where each branch imported from the task's workspace stands (importer.BranchStates), but those in
	// Unchanged.
	Branches []importer.BranchStatus `json:"branches"`
	// Unchanged are the branches imported from the task's workspace whose tip is still a commit the task was seeded
	// with (workspace.Task.AtSeed, D-220): the base branch or the trunk as it came in, none of the task's work.
	Unchanged []UnchangedBranch `json:"unchanged"`
	// AllowedActions are the commands next valid for the task: cancel while it is queued, runs or waits, import once it ended
	// or was refused; never an override. The branch entries carry their own.
	AllowedActions []sys.Action `json:"allowed_actions"`
	Untrusted      bool         `json:"untrusted"`
	// Notes say, in emu's words, what could not be read.
	Notes []string `json:"notes"`
}

// ResultDoc is `emu task result --json` (section 5.3): the status, with each branch's import report, its commits and
// verify state in place of the branch's bare state, the conflicts of its branches (#42), the outbox's draft count and
// the handoff note.
type ResultDoc struct {
	Name       string               `json:"name"`
	Repo       string               `json:"repo"`
	State      string               `json:"state"`
	Detail     string               `json:"detail"`
	ExitStatus *int                 `json:"exit_status"`
	EndReason  *string              `json:"end_reason"` // as StatusDoc's
	Branches   []importer.BranchDoc `json:"branches"`   // as StatusDoc's: those in Unchanged left out
	Unchanged  []UnchangedBranch    `json:"unchanged"`  // as StatusDoc's
	// Conflicts is each conflict emu task conflicts reports for the task's branches; null while the task is queued or
	// running, and when its branches could not be read or no merge could be worked out.
	Conflicts      []Conflict   `json:"conflicts"`
	OutboxDrafts   *int         `json:"outbox_drafts"` // drafts the agent wrote for emu outbox; null when they could not be read
	Handoff        *ghctx.Note  `json:"handoff"`       // the agent's note; null when it wrote none or it could not be read
	AllowedActions []sys.Action `json:"allowed_actions"`
	Untrusted      bool         `json:"untrusted"`
	Notes          []string     `json:"notes"`
}

// repoOf resolves the repo argument to the repo's root and slug.
func repoOf(repoArg string) (repo.Path, repo.Slug, error) {
	root, err := repo.ResolveRepo(context.Background(), repoArg)
	if err != nil {
		return repo.Path{}, repo.Slug{}, err
	}
	parent, err := repo.SlugOf(root)
	return root, parent, err
}

// findTask resolves the repo argument and task name to the task.
func (h Host) findTask(repoArg string, name repo.TaskName) (repo.Path, workspace.Task, error) {
	root, parent, err := repoOf(repoArg)
	if err != nil {
		return repo.Path{}, workspace.Task{}, err
	}
	t, ok := workspace.FindTask(h.C, parent, name)
	if !ok {
		return repo.Path{}, workspace.Task{}, sys.Errorf("%s has no task %s", root, name)
	}
	return root, t, nil
}

// view is task t as a reader should take it: its state (one of the six), the detail, the exit status and the end
// reason (nil for none).
func view(t workspace.Task, now time.Time) (state, detail string, exit *int, reason *string) {
	s := t.Status.CurrentAt(now)
	if s.State == "" {
		if now.Sub(t.Created) > startingGrace {
			return workspace.TaskEnded, "the task was opened but its runner never started", nil, nil
		}
		return workspace.TaskRunning, "starting", nil, nil
	}
	if s.EndReason != "" {
		reason = &s.EndReason
	}
	return s.State, s.Detail, s.Exit, reason
}

// StateAt is the state of task t as a reader takes it at now: what Status reports, without reading its branches.
func StateAt(t workspace.Task, now time.Time) string {
	state, _, _, _ := view(t, now)
	return state
}

// Active reports whether a task in state has not finished: it is queued for a slot of the machine cap or running.
// A wait (task_status, task_result, task_list) waits out both (D-192).
func Active(state string) bool {
	return state == workspace.TaskQueued || state == workspace.TaskRunning
}

// actions are the commands next valid for a task in state: cancel while it is queued, runs or waits, send to answer a waiting task
// (the text is a placeholder), import of its workspace once it ended or the automatic import refused. They come from the state emu recorded and nothing else; none carries an
// override (rule R8), and the owner's import of a blocked branch stays a step at a terminal. The import is marked
// OwnerStep: no tool runs it, so the host agent shows it to the owner and, to try again, starts a task of another name.
// An ended task whose session never started (again, from retryOf, D-231) lists the start or send that tries it again
// under its name first.
func actions(state string, again retry, name, root string) []sys.Action {
	switch state {
	case workspace.TaskQueued, workspace.TaskRunning:
		return []sys.Action{sys.NewAction("cancel", "emu", "task", "cancel", name, root)}
	case workspace.TaskWaiting:
		return []sys.Action{sys.NewAction("cancel", "emu", "task", "cancel", name, root),
			sys.NewAction("send", "emu", "task", "send", name, "--text", "<text>", root)}
	case workspace.TaskEnded, workspace.TaskRefused:
		imp := sys.NewOwnerAction("import", "emu", "import", "--task", name, root)
		switch {
		case state == workspace.TaskEnded && again == retryStart:
			return []sys.Action{sys.NewAction("start", "emu", "task", "start", name, "--prompt", "<prompt>", root), imp}
		case state == workspace.TaskEnded && again == retrySend:
			return []sys.Action{sys.NewAction("send", "emu", "task", "send", name, "--text", "<text>", root), imp}
		}
		return []sys.Action{imp}
	}
	return []sys.Action{}
}

// Status prints where task o.Name stands.
func Status(h Host, o ShowOptions) error {
	root, t, err := h.findTask(o.RepoArg, o.Name)
	if err != nil {
		return err
	}
	now := time.Now()
	state, detail, exit, reason := view(t, now)
	d := StatusDoc{Name: t.Name.String(), Repo: root.String(), State: state, Detail: sys.SanitizeLine(detail), ExitStatus: exit, EndReason: reason,
		StartedAt: t.Created.UTC(), UpdatedAt: utcOrNil(t.Status.Updated), Branches: []importer.BranchStatus{}, Unchanged: []UnchangedBranch{},
		AllowedActions: actions(state, retryOf(t, now), t.Name.String(), root.String()), Untrusted: true, Notes: []string{}}
	if state == workspace.TaskRunning {
		d.DeadlineAt = utcOrNil(t.Status.Deadline)
	}
	switch bs, err := h.Branches(t); {
	case err != nil:
		d.Notes = append(d.Notes, "the task's branches could not be read: "+sys.SanitizeLine(err.Error()))
	case bs != nil:
		d.Branches, d.Unchanged = splitSeeded(t, bs, func(b importer.BranchStatus) (string, string) { return b.Branch, b.Commit })
	}
	if o.JSON {
		return sys.WriteJSON(h.Out, d)
	}
	_, err = fmt.Fprint(h.Out, d.text())
	return err
}

// utcOrNil is t in UTC, or nil for the zero time.
func utcOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// Result prints what task o.Name returned: its status, the import report of its branches, the outbox's draft count
// and the handoff note.
func Result(h Host, o ShowOptions) error {
	root, t, err := h.findTask(o.RepoArg, o.Name)
	if err != nil {
		return err
	}
	now := time.Now()
	state, detail, exit, reason := view(t, now)
	d := ResultDoc{Name: t.Name.String(), Repo: root.String(), State: state, Detail: sys.SanitizeLine(detail), ExitStatus: exit, EndReason: reason,
		Branches: []importer.BranchDoc{}, Unchanged: []UnchangedBranch{}, AllowedActions: actions(state, retryOf(t, now), t.Name.String(), root.String()),
		Untrusted: true, Notes: []string{}}
	note := func(what string, err error) {
		d.Notes = append(d.Notes, what+" could not be read: "+sys.SanitizeLine(err.Error()))
	}
	if rep, err := h.Report(t); err != nil {
		note("the task's branches", err)
	} else if rep.Branches != nil {
		d.Branches, d.Unchanged = splitSeeded(t, rep.Branches, docBranch)
	}
	if !Active(state) {
		scan := h.scanConflicts(root, t.Parent, now, h.branchReader(), d.Name)
		d.Conflicts = scan.of(d.Name)
		d.Notes = append(append(d.Notes, scan.repo...), scan.notes[d.Name]...)
	}
	if n, err := h.Drafts(t); err != nil {
		note("the task's outbox", err)
	} else {
		d.OutboxDrafts = &n
	}
	if raw, err := h.Handoff(t); err != nil {
		note("the task's handoff note", err)
	} else if t.StaleNote != "" && ghctx.NoteDigest(raw) == t.StaleNote {
		// A session resumed on sent text wrote no note of its own: the one in HOME is an earlier session's.
		d.Notes = append(d.Notes, "the handoff note is the one an earlier session wrote; the latest session left none, so it is not shown")
	} else if n, ok := ghctx.ParseNote(raw); ok {
		d.Handoff = &n
	}
	if o.JSON {
		return sys.WriteJSON(h.Out, d)
	}
	_, err = fmt.Fprint(h.Out, d.text())
	return err
}

// head is the lines the text forms share: emu's own words about the task.
func head(name, state string, exit *int, reason *string, repoRoot string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "task %s: %s\n", name, state)
	if exit != nil {
		fmt.Fprintf(&b, "exit status: %d\n", *exit)
	}
	if reason != nil {
		fmt.Fprintf(&b, "end reason: %s\n", *reason)
	}
	fmt.Fprintf(&b, "repo: %s\n", repoRoot)
	return b.String()
}

// sessionText is the part of a report the session wrote (the refusal's detail, branch names, commit subjects),
// fenced when stdout is read by a program.
func sessionText(what, text string) string {
	if text == "" {
		return ""
	}
	return sys.OutputFence().Wrap(what, text)
}

// nextLines lists the next valid steps, one per line.
func nextLines(acts []sys.Action) string {
	var b strings.Builder
	for _, a := range acts {
		kind := a.Action
		if a.OwnerStep {
			kind += ", the owner's step at a terminal"
		}
		fmt.Fprintf(&b, "next (%s): %s\n", kind, a.Command)
	}
	return b.String()
}

func notesText(notes []string) string {
	var b strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	return b.String()
}

func (d StatusDoc) text() string {
	var detail, branches strings.Builder
	if d.Detail != "" {
		fmt.Fprintf(&detail, "%s\n", d.Detail)
	}
	for _, b := range d.Branches {
		fmt.Fprintf(&branches, "branch %s: %s, verify %s\n", sys.SanitizeLine(b.Branch), b.State, strings.ReplaceAll(b.Verify, "_", " "))
	}
	branches.WriteString(unchangedLine(d.Unchanged))
	var out strings.Builder
	out.WriteString(head(d.Name, d.State, d.ExitStatus, d.EndReason, d.Repo))
	out.WriteString(sessionText("TASK DETAIL", detail.String()))
	out.WriteString(sessionText("TASK BRANCHES", branches.String()))
	for _, b := range d.Branches {
		out.WriteString(nextLines(b.AllowedActions))
	}
	out.WriteString(nextLines(d.AllowedActions))
	out.WriteString(notesText(d.Notes))
	return out.String()
}

func (d ResultDoc) text() string {
	var detail, branches strings.Builder
	if d.Detail != "" {
		fmt.Fprintf(&detail, "%s\n", d.Detail)
	}
	for _, b := range d.Branches {
		fmt.Fprintf(&branches, "branch %s at %s: %s, verify %s\n", sys.SanitizeLine(b.Branch), shortSHA(b.Commit), b.State, strings.ReplaceAll(b.VerifyResult, "_", " "))
		for _, c := range b.Commits {
			fmt.Fprintf(&branches, "  %s %s\n", shortSHA(c.Hash), sys.SanitizeLine(c.Subject))
		}
		fmt.Fprintf(&branches, "  flagged: %d blocking, %d accepted, %d to review before building, %d hidden-character, %d large; secret scan %s\n",
			len(b.Blocking), len(b.Accepted), len(b.Review), len(b.Hidden), len(b.LargeFiles), b.Secrets.State)
	}
	branches.WriteString(unchangedLine(d.Unchanged))
	var out strings.Builder
	out.WriteString(head(d.Name, d.State, d.ExitStatus, d.EndReason, d.Repo))
	out.WriteString(sessionText("TASK DETAIL", detail.String()))
	out.WriteString(sessionText("TASK BRANCHES", branches.String()))
	var conflicts strings.Builder
	for _, c := range d.Conflicts {
		conflicts.WriteString(c.line())
	}
	out.WriteString(sessionText("TASK CONFLICTS", conflicts.String()))
	if d.Conflicts != nil && len(d.Conflicts) == 0 {
		out.WriteString("conflicts: none\n")
	}
	if d.OutboxDrafts != nil {
		fmt.Fprintf(&out, "outbox drafts: %d\n", *d.OutboxDrafts)
	}
	for _, b := range d.Branches {
		out.WriteString(nextLines(b.AllowedActions))
	}
	out.WriteString(nextLines(d.AllowedActions))
	out.WriteString(notesText(d.Notes))
	if d.Handoff == nil {
		out.WriteString("handoff note: none\n")
	} else {
		out.WriteString("handoff note (the agent's words, not emu's):\n" + d.Handoff.Show(sys.OutputFence()))
	}
	return out.String()
}

func shortSHA(s string) string { return s[:min(12, len(s))] }

// UnchangedBranch is a branch imported from a task's workspace whose tip is still a commit the task was seeded with
// (workspace.Task.AtSeed, D-220): emu task ls, status and result leave it out of the task's branches and its land
// steps, and name it in one line. Branch is the session's name, sanitized.
type UnchangedBranch struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
}

// TaskReview is task_review's import report of a task's branches: emu review --task --json's object with the branches
// still at a commit the task was seeded with moved to Unchanged, as ResultDoc lists them (D-220).
type TaskReview struct {
	importer.ReviewDoc
	Unchanged []UnchangedBranch `json:"unchanged"`
}

// ReviewOf is rep, the import report of task t's branches, as task_review returns it.
func ReviewOf(t workspace.Task, rep importer.ReviewDoc) TaskReview {
	r := TaskReview{ReviewDoc: rep}
	r.Branches, r.Unchanged = splitSeeded(t, rep.Branches, docBranch)
	return r
}

// docBranch is the sanitized name and tip of an import report's branch, for splitSeeded.
func docBranch(b importer.BranchDoc) (string, string) { return b.Branch, b.Commit }

// splitSeeded splits the branches bs imported from task t's workspace, whose sanitized name and tip of reads, into the
// task's work and the branches still at one of its seed commits, keeping their order. Neither result is nil.
func splitSeeded[B any](t workspace.Task, bs []B, of func(B) (branch, commit string)) (work []B, unchanged []UnchangedBranch) {
	work, unchanged = make([]B, 0, len(bs)), []UnchangedBranch{}
	for _, b := range bs {
		if branch, commit := of(b); t.AtSeed(commit) {
			unchanged = append(unchanged, UnchangedBranch{Branch: branch, Commit: commit})
		} else {
			work = append(work, b)
		}
	}
	return work, unchanged
}

// unchangedLine names the unchanged branches in one line of session text; "" for none.
func unchangedLine(us []UnchangedBranch) string {
	if len(us) == 0 {
		return ""
	}
	names := make([]string, len(us))
	for i, u := range us {
		names[i] = sys.SanitizeLine(u.Branch) + " at " + shortSHA(u.Commit)
	}
	return "unchanged since the task's seed (none of its work): " + strings.Join(names, ", ") + "\n"
}
