package workspace

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

// Surface is what called for a task action (docs/design/host-tasks.md section 7): the owner's terminal, or the
// control surface a lead agent uses. The zero value is the terminal. A new caller adds its value here.
type Surface string

const (
	SurfaceTerminal Surface = "terminal"
	SurfaceControl  Surface = "control"
)

// The task actions in the session record. ActionCall is one tool call on the control surface (D-146), written
// for every call, a refused one too; the verb a call runs writes its own action line as well.
const (
	ActionStart  = "start"
	ActionSend   = "send"
	ActionCancel = "cancel"
	ActionForget = "forget"
	ActionLand   = "land"
	ActionCall   = "call"
)

// The modes of a land (section 5.6): merge the pinned commit with hooks off, or apply its diff as staged changes; or,
// with emu land --push (D-194), push the pinned commit to the remote host policy names, under a branch emu names.
const (
	LandMerge = "merge"
	LandApply = "apply"
	LandPush  = "push"
)

// How the owner confirmed a land: the values of its record's confirmed field. emu-confirm reports one after its
// LocalAuthentication prompt succeeds (docs/design/host-tasks.md section 5.6). ConfirmedTouchID is the Touch ID
// prompt; ConfirmedPassword is the system's device-owner prompt that emu-confirm shows when Touch ID is unavailable
// or the owner chose the password there.
const (
	ConfirmedTouchID  = "touch_id"
	ConfirmedPassword = "password"
)

// TaskAction is the common part of a task action's record line: the repo's root, the task and who called.
type TaskAction struct {
	Root    repo.Path
	Task    Task
	Surface Surface
}

func (a TaskAction) event(action string) SessionEvent {
	s := a.Surface
	if s == "" {
		s = SurfaceTerminal
	}
	return SessionEvent{
		Event: EventTask, Action: action, Surface: s, Repo: a.Root.String(), Slug: a.Task.Parent.String(),
		Task: a.Task.Name.String(), Workspace: a.Task.Slug.String(),
	}
}

// NoteTaskStart records that task a.Task was started on tool, with model when the caller picked one from the owner's
// task_tools ("" for the tool's default), in its no-prompt mode when yolo (the repo's task_yolo, D-139), in the same
// yolo field a session's start line uses, and the issue numbers it names (never their text, D-522).
func NoteTaskStart(c *config.Config, a TaskAction, tool, model string, yolo bool, issues []int) {
	e := a.event(ActionStart)
	e.Tool, e.Model, e.Yolo, e.Issues = tool, model, yolo, issues
	NoteSession(c, e)
}

// NoteTaskCancel records that task a.Task was cancelled.
func NoteTaskCancel(c *config.Config, a TaskAction) { NoteSession(c, a.event(ActionCancel)) }

// NoteTaskForget records that task a.Task was forgotten (emu task forget, #98): its workspace and record removed, and
// with dropped its imported refs too.
func NoteTaskForget(c *config.Config, a TaskAction, dropped bool) {
	e := a.event(ActionForget)
	e.Dropped = dropped
	NoteSession(c, e)
}

// NoteTaskSend records that text was sent to task a.Task: its byte length and SHA-256, never the text (owner
// decision, #266), so the record holds no prompts and still proves what was sent; and base, the host branch the send
// resets the task's workspace to ("" for none, D-300).
func NoteTaskSend(c *config.Config, a TaskAction, text, base string) {
	e := a.event(ActionSend)
	e.Base = base
	n := len(text)
	sum := sha256.Sum256([]byte(text))
	e.SendBytes, e.SendSHA256 = &n, hex.EncodeToString(sum[:])
	NoteSession(c, e)
}

// NoteTaskLand records that commit, the tip of the imported branch (the session's name, kept as untrusted text as a
// control call's is), was landed from task a.Task, or from the repo's own workspace when a.Task has no name, in mode
// (LandMerge or LandApply), and confirmed: how the owner confirmed it. id names the landing: a landing already
// recorded under id is not recorded again, so a rerun of a killed emu land that finds it complete adds no second line.
// series is every commit the confirmation covered, in order, when it covered a series (nil for a single landing):
// each landing of a series records the whole list, so the record shows which of it landed.
func NoteTaskLand(c *config.Config, a TaskAction, id, branch, commit, mode, confirmed string, series []string) {
	if landRecorded(c, id) {
		return
	}
	e := a.event(ActionLand)
	e.Branch, e.Commit, e.Mode, e.Confirmed, e.LandID, e.Series = branch, commit, mode, confirmed, id, series
	NoteSession(c, e)
}

// NoteTaskPush records, as NoteTaskLand does with mode LandPush, that commit was pushed to the GitHub repository
// pushRepo (owner/name) as remoteRef (refs/heads/emu/<task>/<sha12>).
func NoteTaskPush(c *config.Config, a TaskAction, id, branch, commit, confirmed, pushRepo, remoteRef string) {
	if landRecorded(c, id) {
		return
	}
	e := a.event(ActionLand)
	e.Branch, e.Commit, e.Mode, e.Confirmed, e.LandID, e.PushRepo, e.RemoteRef = branch, commit, LandPush, confirmed, id, pushRepo, remoteRef
	NoteSession(c, e)
}

// landRecorded reports whether the session record holds a land line with id. An unreadable record says no: a second
// line is better than a landing missing from the record.
func landRecorded(c *config.Config, id string) bool {
	if id == "" {
		return false
	}
	es, _ := ReadSessions(c, repo.Slug{})
	for _, e := range es {
		if e.Event == EventTask && e.Action == ActionLand && e.LandID == id {
			return true
		}
	}
	return false
}

// ControlCall is what the session record keeps of one control-surface tool call: the tool, the branch a review or land
// request named and its tip, and why the call was refused ("" when it was not). It never holds a prompt or sent text.
type ControlCall struct {
	Tool, Branch, Commit, Error string
	Issues                      []int // task_start and issue_read: the issue numbers named, never their text
	// outbox_draft: the draft's file name (the lead agent's, checked by ghctx.CheckName) and SHA-256, never its text
	Draft, DraftSHA256 string
}

// NoteControlCall records one tool call on the control surface. a.Task may name a task the repo does not have,
// or none when the call named no valid one: the call is recorded all the same.
func NoteControlCall(c *config.Config, a TaskAction, call ControlCall) {
	a.Surface = SurfaceControl
	e := a.event(ActionCall)
	e.Call, e.Branch, e.Commit, e.Error, e.Issues = call.Tool, call.Branch, call.Commit, call.Error, call.Issues
	e.Draft, e.DraftSHA256 = call.Draft, call.DraftSHA256
	NoteSession(c, e)
}

// ReadRepoSessions is the session record of the repo whose slug is parent, oldest first: the events of its own
// workspace, of its task workspaces (<parent>.<name>-<hex>) and of its named ones. An event of a task workspace that
// does not name its task, and one of a named workspace or a landing from it, gets the name parsed from its slug.
func ReadRepoSessions(c *config.Config, parent repo.Slug) ([]SessionEvent, error) {
	all, err := ReadSessions(c, repo.Slug{})
	if err != nil {
		return nil, err
	}
	var out []SessionEvent
	for _, e := range all {
		if e.Slug == parent.String() {
			n, _ := repo.NameOfSlug(repo.Slug{S: e.Workspace}, parent)
			e.WorkspaceName = n.String()
			out = append(out, e)
		} else if n, ok := repo.NameOfSlug(repo.Slug{S: e.Slug}, parent); ok {
			e.WorkspaceName = n.String()
			out = append(out, e)
		} else if name, ok := repo.TaskOfSlug(e.Slug, parent); ok {
			if e.Task == "" {
				e.Task = name.String()
			}
			out = append(out, e)
		}
	}
	return out, nil
}
