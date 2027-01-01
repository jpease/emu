package task

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// ShowOptions is a parsed emu task status or emu task result.
type ShowOptions struct {
	Name    repo.TaskName
	RepoArg string
	JSON    bool
	// Surface is what reads: the control surface is not offered a send of a task the owner cancelled (D-563). The zero
	// value is the terminal.
	Surface workspace.Surface
}

// startingGrace is how long a task whose record has no state yet counts as starting: start records the runner
// within moments of opening the task.
const startingGrace = time.Minute

// StatusDoc is `emu task status --json` (docs/design/host-tasks.md section 5.2): where the task stands and what
// emu offers next. Everything in it is emu's own record or computed from refs, except Detail, which can quote an
// import refusal (paths and branch names the session wrote), the branch names and Activity: Untrusted is always true,
// and each branch and Activity carry their own. Nothing the session wrote decides AllowedActions (rule R5).
type StatusDoc struct {
	Name  string `json:"name"`
	Repo  string `json:"repo"`
	State string `json:"state"` // queued, running, waiting, ended, imported or refused
	// Detail says why the task is in State, as the runner recorded it; "" when there is nothing to add.
	Detail string `json:"detail"`
	// Tool is the agent tool the task's sessions run, and Model the model it was started on (workspace.Task's fields):
	// emu's own record, not session text. Tool is null before the first session starts; Model is null when the tool's
	// default model runs. emu task send resumes the same tool and model.
	Tool  *string `json:"tool"`
	Model *string `json:"model"`
	// ExitStatus is the tool's exit status once its session ran; null while it runs, and for a session that never
	// started.
	ExitStatus *int `json:"exit_status"`
	// EndReason is why emu or the backend ended the session, from a fixed set a program can match: deadline (the
	// session's timeout), idle-timeout (the tool wrote nothing for idle_timeout), disk-floor (free disk fell below
	// min_free), oom (the memory cap), signal, egress-lost and vm-exited. Detail names the limit that applied. null when
	// the tool exited on its own, the task was cancelled, or its session never ran.
	EndReason *string `json:"end_reason"`
	// Cause is the model provider's error a session that exited non-zero on its own ended on, as the tool's output
	// reported it (D-281): rate-limit (the provider's rate or usage limit) or provider-error (it failed or was
	// overloaded). RetryAt is when that output said the provider takes requests again. Both null otherwise; read from
	// session text, so they decide nothing.
	Cause   *string    `json:"cause"`
	RetryAt *time.Time `json:"retry_at"`
	// StartedAt is when emu opened the task; UpdatedAt is when emu last recorded a change of its state (null for a task
	// that was never started); DeadlineAt is when the running session's own deadline (--timeout) ends it, null unless
	// the task is running and its session has started. With the time of the call they tell a 30-second-old running
	// task from a 3-hour-old one.
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	DeadlineAt *time.Time `json:"deadline_at"`
	// Activity is what the session did last while the task is running (D-564); null in any other state, and when it
	// could not be read. It is session text and decides nothing.
	Activity *Activity `json:"activity"`
	// Branches is where each branch imported from the task's workspace stands (importer.BranchStates), but those in
	// Unchanged and Superseded.
	Branches []importer.BranchStatus `json:"branches"`
	// Unchanged are the branches imported from the task's workspace whose tip is still a commit the task was seeded
	// with (workspace.Task.AtSeed, D-220): the base branch or the trunk as it came in, none of the task's work.
	Unchanged []UnchangedBranch `json:"unchanged"`
	// Superseded are the task's branches whose work another finished task's branch holds under the same patch ids,
	// as emu task conflicts leaves them out (#71, D-301); null while the task is queued or running, and when its
	// branches could not be read.
	Superseded []Superseded `json:"superseded"`
	// AllowedActions are the commands next valid for the task, for the surface that asked: cancel while it is queued, runs
	// or waits, send exactly when a send would be accepted, import once it ended or was refused; never an override. The
	// branch entries carry their own.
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
	Tool       *string              `json:"tool"`  // as StatusDoc's
	Model      *string              `json:"model"` // as StatusDoc's
	ExitStatus *int                 `json:"exit_status"`
	EndReason  *string              `json:"end_reason"` // as StatusDoc's
	Cause      *string              `json:"cause"`      // as StatusDoc's
	RetryAt    *time.Time           `json:"retry_at"`   // as StatusDoc's
	GuestOOM   *string              `json:"guest_oom"`  // the guest kernel's memory kills seen on the console (D-521); null when none
	Branches   []importer.BranchDoc `json:"branches"`   // as StatusDoc's: those in Unchanged and Superseded left out
	Unchanged  []UnchangedBranch    `json:"unchanged"`  // as StatusDoc's
	Superseded []Superseded         `json:"superseded"` // as StatusDoc's
	// Conflicts is each conflict emu task conflicts reports for the task's branches; null while the task is queued or
	// running, and when its branches could not be read or no merge could be worked out.
	Conflicts    []Conflict  `json:"conflicts"`
	OutboxDrafts *int        `json:"outbox_drafts"` // drafts the agent wrote for emu outbox; null when they could not be read
	MCPQueued    *int        `json:"mcp_queued"`    // MCP write calls queued for emu mcp file; null when they could not be read
	Handoff      *ghctx.Note `json:"handoff"`       // the agent's note; null when it wrote none or it could not be read
	// AllowedActions are the status's, then outbox (emu outbox --task NAME REPO, the owner's step) while OutboxDrafts
	// is above 0, then mcp_queue (emu mcp queue --task NAME REPO, also the owner's) while MCPQueued is.
	AllowedActions []sys.Action `json:"allowed_actions"`
	Untrusted      bool         `json:"untrusted"`
	Notes          []string     `json:"notes"`
}

// findTask resolves the repo argument and task name to the task, and the repo it belongs to.
func (h Host) findTask(repoArg string, name repo.TaskName) (repo.Path, workspace.Task, error) {
	r, t, err := h.findTaskIn(repoArg, name)
	return r.root, t, err
}

// findTaskIn is findTask, with where the command ran (locate).
func (h Host) findTaskIn(repoArg string, name repo.TaskName) (located, workspace.Task, error) {
	r, err := h.locate(repoArg)
	if err != nil {
		return located{}, workspace.Task{}, err
	}
	t, ok := workspace.FindTask(h.C, r.parent, name)
	if !ok {
		return located{}, workspace.Task{}, sys.Errorf("%s has no task %s", r.root, name)
	}
	return r, t, nil
}

// view is task t as a reader should take it at now: its state (one of the six), the detail, the exit status, the end
// reason and the provider's error, as the record holds them.
func view(t workspace.Task, now time.Time) workspace.TaskStatus {
	s := t.Status.CurrentAt(now)
	if s.State == "" {
		if now.Sub(t.Created) > startingGrace {
			return workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the task was opened but its runner never started"}
		}
		return workspace.TaskStatus{State: workspace.TaskRunning, Detail: "starting"}
	}
	return s
}

// StateAt is the state of task t as a reader takes it at now: what Status reports, without reading its branches.
func StateAt(t workspace.Task, now time.Time) string {
	return view(t, now).State
}

// Active reports whether a task in state has not finished: it is queued for a slot of the machine cap or running.
// A wait (task_status, task_result, task_list) waits out both (D-192).
func Active(state string) bool {
	return state == workspace.TaskQueued || state == workspace.TaskRunning
}

// orNil is s, or nil for "".
func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// actions are the commands next valid for task t in s, as view reads it at now, for a reader on surface: cancel while
// it is queued, runs or waits, send whenever checkSendable takes a send from surface (the text is a placeholder),
// import of its workspace once it ended or the automatic import refused. They come from what emu recorded and nothing
// else; none carries an override (rule R8), and the owner's import of a blocked branch stays a step at a terminal. The import is marked OwnerStep: no tool
// runs it, so the lead agent shows it to the owner and, to try again, starts a task of another name. An ended task
// retryOf lets start or send take lists that one first, never both: start for a task whose first session never
// started (D-231), send for one send accepts (a resumed session that never started, D-231, a session that exited
// non-zero, D-280, or a cancelled task, D-563).
func actions(t workspace.Task, s workspace.TaskStatus, root string, surface workspace.Surface, now time.Time) []sys.Action {
	name := t.Name.String()
	var send []sys.Action
	if checkSendable(t, repo.Path{Root: root}, surface, now) == nil {
		send = []sys.Action{sys.NewAction("send", "emu", "task", "send", name, "--text", "<text>", root)}
	}
	switch s.State {
	case workspace.TaskQueued, workspace.TaskRunning:
		return []sys.Action{sys.NewAction("cancel", "emu", "task", "cancel", name, root)}
	case workspace.TaskWaiting:
		return append([]sys.Action{sys.NewAction("cancel", "emu", "task", "cancel", name, root)}, send...)
	case workspace.TaskEnded, workspace.TaskRefused:
		imp := sys.NewOwnerAction("import", "emu", "import", "--task", name, root)
		if s.State == workspace.TaskEnded && retryOf(t, now) == retryStart {
			start := slices.Concat([]string{"emu", "task", "start", name}, issueArgs(t.Issues), []string{"--prompt", "<prompt>", root})
			return []sys.Action{sys.NewAction("start", start...), imp}
		}
		return append(send, imp)
	case workspace.TaskImported:
		return append([]sys.Action{}, send...)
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
	s := view(t, now)
	d := StatusDoc{Name: t.Name.String(), Repo: root.String(), State: s.State, Detail: sys.SanitizeLine(s.Detail),
		Tool: orNil(t.Tool), Model: orNil(t.Model), ExitStatus: s.Exit,
		EndReason: orNil(s.EndReason), Cause: orNil(s.Cause), RetryAt: utcOrNil(s.RetryAt),
		StartedAt: t.Created.UTC(), UpdatedAt: utcOrNil(t.Status.Updated), Branches: []importer.BranchStatus{}, Unchanged: []UnchangedBranch{},
		AllowedActions: actions(t, s, root.String(), o.Surface, now), Untrusted: true, Notes: []string{}}
	if s.State == workspace.TaskRunning {
		d.DeadlineAt = utcOrNil(t.Status.Deadline)
		if d.Activity, err = readActivity(h.C, t); err != nil {
			d.Notes = append(d.Notes, "the session's recent activity could not be read: "+sys.SanitizeLine(err.Error()))
		}
	}
	branches := h.branchReader()
	bs, err := branches(t)
	if err != nil {
		d.Notes = append(d.Notes, "the task's branches could not be read: "+sys.SanitizeLine(err.Error()))
	} else if bs != nil {
		d.Branches, d.Unchanged = splitSeeded(t, bs, statusBranch)
	}
	switch {
	case Active(s.State) || err != nil:
	case len(d.Branches) == 0:
		// Only a branch of the task's work can be superseded: with none, the other tasks' branches are not read.
		d.Superseded = []Superseded{}
	default:
		scan := h.scanSides(root, t.Parent, now, branches)
		d.Superseded = scan.supersededOf(d.Name)
		d.Branches = splitSuperseded(d.Branches, d.Superseded, statusBranch)
		d.Notes = append(d.Notes, scan.notes[d.Name]...)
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
	s := view(t, now)
	state := s.State
	d := ResultDoc{Name: t.Name.String(), Repo: root.String(), State: state, Detail: sys.SanitizeLine(s.Detail),
		Tool: orNil(t.Tool), Model: orNil(t.Model), ExitStatus: s.Exit,
		EndReason: orNil(s.EndReason), Cause: orNil(s.Cause), RetryAt: utcOrNil(s.RetryAt), GuestOOM: orNil(s.GuestOOM),
		Branches: []importer.BranchDoc{}, Unchanged: []UnchangedBranch{}, AllowedActions: actions(t, s, root.String(), o.Surface, now), Untrusted: true, Notes: []string{}}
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
		d.Conflicts, d.Superseded = scan.of(d.Name), scan.supersededOf(d.Name)
		d.Branches = splitSuperseded(d.Branches, d.Superseded, docBranch)
		d.Notes = append(append(d.Notes, scan.repo...), scan.notes[d.Name]...)
	}
	if n, err := h.Drafts(t); err != nil {
		note("the task's outbox", err)
	} else {
		d.OutboxDrafts = &n
		d.AllowedActions = append(d.AllowedActions, outboxActions(n, d.Name, root.String())...)
	}
	if calls, err := mcpstate.ListQueued(mcpstate.QueueDir(h.C.StateDir, t.Slug)); err != nil {
		note("the task's queued MCP calls", err)
	} else {
		n := len(calls)
		d.MCPQueued = &n
		d.AllowedActions = append(d.AllowedActions, mcpQueueActions(n, d.Name, root.String())...)
	}
	if raw, err := h.Handoff(t); err != nil {
		note("the task's handoff note", err)
	} else if t.EarlierNote(ghctx.NoteDigest(raw), now) {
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

// outboxActions is how the owner reads and files n drafts a task's agent left in its outbox: emu outbox --task NAME
// REPO, the owner's step, when there is one (D-310). The count decides only whether that fixed command is listed; no
// draft's name or text reaches it (rule R5).
func outboxActions(n int, name, root string) []sys.Action {
	if n == 0 {
		return nil
	}
	return []sys.Action{sys.NewOwnerAction("outbox", "emu", "outbox", "--task", name, root)}
}

// mcpQueueActions is how the owner reads n MCP write calls a task's agent queued. As for outboxActions, only the
// count decides whether the fixed command is listed; no tool name or argument reaches it (rule R5).
func mcpQueueActions(n int, name, root string) []sys.Action {
	if n == 0 {
		return nil
	}
	return []sys.Action{sys.NewOwnerAction("mcp_queue", "emu", "mcp", "queue", "--task", name, root)}
}

// head is the lines the text forms share: emu's own words about the task (a cause is one of emu's words, its time a
// parsed one).
func head(name, state string, exit *int, reason, cause *string, retryAt *time.Time, repoRoot string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "task %s: %s\n", name, state)
	if exit != nil {
		fmt.Fprintf(&b, "exit status: %d\n", *exit)
	}
	if reason != nil {
		fmt.Fprintf(&b, "end reason: %s\n", *reason)
	}
	if cause != nil {
		fmt.Fprintf(&b, "cause: %s\n", causeLabel(*cause, retryAt))
	}
	fmt.Fprintf(&b, "repo: %s\n", repoRoot)
	return b.String()
}

// causeLabel is a provider error cause as a reader takes it, with the retry time when known: "rate limited, retry
// after 2026-12-14T17:24:00Z".
func causeLabel(cause string, retryAt *time.Time) string {
	label := cause
	switch cause {
	case tool.CauseRateLimit:
		label = "rate limited"
	case tool.CauseProvider:
		label = "provider error"
	}
	if retryAt != nil {
		label += ", retry after " + retryAt.UTC().Format(time.RFC3339)
	}
	return label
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
		// A note is also --json's, one line; here its command gets a try line.
		what, command, found := strings.Cut(n, sys.RunJoint)
		if found {
			what += "\n" + sys.TryLine(command)
		}
		sys.Say(&b, sys.NoteLine, "%s", what)
	}
	return b.String()
}

func (d StatusDoc) text() string {
	var detail, branches strings.Builder
	if d.Detail != "" {
		fmt.Fprintf(&detail, "%s\n", d.Detail)
	}
	for _, b := range d.Branches {
		fmt.Fprintf(&branches, "branch %s: %s, verify %s\n%s", sys.SanitizeLine(b.Branch), b.State, importer.VerifyLabel(b.Verify, b.VerifyBase),
			tailLines(b.VerifyTail, "  "))
	}
	branches.WriteString(unchangedLine(d.Unchanged))
	branches.WriteString(supersededLines(d.Superseded))
	var out strings.Builder
	out.WriteString(head(d.Name, d.State, d.ExitStatus, d.EndReason, d.Cause, d.RetryAt, d.Repo))
	out.WriteString(sessionText("TASK DETAIL", detail.String()))
	out.WriteString(d.Activity.text())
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
		fmt.Fprintf(&branches, "branch %s at %s: %s, verify %s\n%s", sys.SanitizeLine(b.Branch), shortSHA(b.Commit), b.State,
			importer.VerifyLabel(b.VerifyResult, b.VerifyBase), tailLines(b.VerifyTail, "  "))
		for _, c := range b.Commits {
			fmt.Fprintf(&branches, "  %s %s\n", shortSHA(c.Hash), sys.SanitizeLine(c.Subject))
		}
		fmt.Fprintf(&branches, "  flagged: %d blocking, %d accepted, %d to review before building, %d hidden-character, %d large; secret scan %s\n",
			len(b.Blocking), len(b.Accepted), len(b.Review), len(b.Hidden), len(b.LargeFiles), importer.SecretsLabel(b.Secrets.State, b.Secrets.Acknowledged))
	}
	branches.WriteString(unchangedLine(d.Unchanged))
	branches.WriteString(supersededLines(d.Superseded))
	var out strings.Builder
	out.WriteString(head(d.Name, d.State, d.ExitStatus, d.EndReason, d.Cause, d.RetryAt, d.Repo))
	if d.GuestOOM != nil {
		fmt.Fprintf(&out, "guest memory: %s\n", sys.SanitizeLine(*d.GuestOOM))
	}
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
	if d.MCPQueued != nil {
		fmt.Fprintf(&out, "queued MCP calls: %d\n", *d.MCPQueued)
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

// statusBranch is the sanitized name and tip of a branch's status, for splitSeeded.
func statusBranch(b importer.BranchStatus) (string, string) { return b.Branch, b.Commit }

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

// splitSuperseded is work, the branches of a task whose sanitized name and tip of reads, without those in sup, keeping
// their order.
func splitSuperseded[B any](work []B, sup []Superseded, of func(B) (branch, commit string)) []B {
	if len(sup) == 0 {
		return work
	}
	kept := make([]B, 0, len(work))
	for _, b := range work {
		branch, commit := of(b)
		if !slices.ContainsFunc(sup, func(s Superseded) bool { return s.Branch == branch && s.Commit == commit }) {
			kept = append(kept, b)
		}
	}
	return kept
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

// supersededLines names each superseded branch and the branch that holds its work, a line each of session text; ""
// for none.
func supersededLines(sup []Superseded) string {
	var b strings.Builder
	for _, s := range sup {
		fmt.Fprintf(&b, "superseded (another task's branch holds its work): %s at %s, held by task %s branch %s at %s\n",
			sys.SanitizeLine(s.Branch), shortSHA(s.Commit), s.By.Task, sys.SanitizeLine(s.By.Branch), shortSHA(s.By.Commit))
	}
	return b.String()
}
