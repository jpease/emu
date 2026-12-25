package task

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// SendOptions is a parsed emu task send.
type SendOptions struct {
	Name    repo.TaskName
	RepoArg string
	Text    string
	// Base, when set, is the host branch the task's workspace is reset to before the session resumes (#71, D-300): its
	// checked-out branch then continues from the host's version of the work, after a rebase or squash on the host.
	Base    *repo.BranchName
	Surface workspace.Surface // what called, for the session record; the zero value is the terminal
}

// Send delivers o.Text to task o.Name by resuming the tool's conversation in a new session on the task's own
// workspace (docs/design/host-tasks.md sections 5.4 and 13, D-151): an answer to a waiting task, a follow-up to one
// whose work was imported, or the next turn of one whose session exited non-zero (D-280), such as one a provider's rate
// limit stopped, or that was cancelled (D-563), whose uncommitted work is still in the workspace. It returns once the
// new session's runner is started, as start does, printing the task's state; the runner imports the work when the
// session ends cleanly, as the first run's did, and the task waits again when the session asks more.
//
// It refuses, sending nothing: a task whose session runs, ended otherwise (a runner that died, past the waiting cap) or
// is paused on a refused import; from the control surface, a task the owner cancelled at a terminal (D-563); a task
// whose first session never started, which start starts again (D-231); a task on gemini or shell, or one that printed no
// conversation id; text that is empty, over 64 KiB, a flag or
// in which gitleaks finds a secret (rule R10); and a full machine cap. A task whose resumed session never started is
// sent text again (D-231). The record keeps the text's byte length and SHA-256, never the text
// (workspace.NoteTaskSend). With o.Base the runner first resets the workspace's checked-out branch to that host branch;
// checkBase narrows the tasks checkSendable lets through to an imported one (D-300).
func Send(h Host, o SendOptions) error {
	root, t, p, err := h.checkSend(o)
	if err != nil {
		return err
	}
	slot, err := h.takeSlot(t.Slug.String()+" task "+t.Name.String(), p, "emu task send "+t.Name.String()+" --text '<text>' "+sys.ShellQuote(root.String()))
	if err != nil {
		return err
	}
	defer slot.Release()
	if err := slot.Label(t.Slug.String() + " task " + t.Name.String()); err != nil {
		return err
	}
	// The note in HOME now is an earlier session's. Versioning it (its digest, in the task's record) lets emu tell, when
	// the resumed session ends, whether that session wrote one: nothing is written into HOME, on either route.
	raw, err := h.Handoff(t)
	if err != nil {
		return sys.RefuseNoTry("cannot read the task's handoff note to version it before the resume (" + sys.SanitizeLine(err.Error()) + "); nothing sent")
	}
	t, prev, err := beginResume(h, t, root, ghctx.NoteDigest(raw), o.Surface)
	if err != nil {
		return err
	}
	if err := h.resume(t, prev, root, o, slot); err != nil {
		return err
	}
	if prev.Status.Resumable() && prev.Status.RetryAt.After(time.Now()) {
		sys.Say(h.Out, sys.NoteLine, "the provider's limit the last session ended on lasts until %s; a session sent earlier may be refused again",
			prev.Status.RetryAt.UTC().Format(time.RFC3339))
	}
	return nil
}

// checkSend resolves the task and refuses what send must not begin: a send run in a quarantined linked worktree
// (refuseQuarantinedHere), a task that cannot be resumed, a host missing an image its session needs (SessionImages)
// and text that cannot be sent. It returns the repo's root, the task and the policy.
func (h Host) checkSend(o SendOptions) (repo.Path, workspace.Task, *policy.Policy, error) {
	r, t, err := h.findTaskIn(o.RepoArg, o.Name)
	if err != nil {
		return repo.Path{}, t, nil, err
	}
	root, p := r.root, r.policy
	if err := h.refuseQuarantinedHere(r); err != nil {
		return root, t, nil, err
	}
	if err := checkSendable(t, root, o.Surface, time.Now()); err != nil {
		return root, t, nil, err
	}
	if err := checkBase(t, root, o.Base, time.Now()); err != nil {
		return root, t, nil, err
	}
	if _, err := emu.ResumeOptions(p, root.String(), tool.Tool(t.Tool), t.Model, t.Session, o.Text, t.Issues); err != nil {
		return root, t, nil, err
	}
	if len(t.Issues) > 0 {
		if err := h.CheckIssues(p, root.String(), t.Issues); err != nil {
			return root, t, nil, err
		}
	}
	if err := h.SessionImages(); err != nil {
		return root, t, nil, err
	}
	return root, t, p, h.scanText("text", "sent", o.Text)
}

// beginResume moves task t from a state send takes (checkSendable, for a send from surface) to running, atomically
// under the repo's tasks lock, with digest as the version of the note in HOME; a cancel that stopped it is over. It
// returns the task as written and as it was before, and refuses when the task changed since it was checked (another
// send won, or the owner cancelled it).
func beginResume(h Host, t workspace.Task, root repo.Path, digest string, surface workspace.Surface) (workspace.Task, workspace.Task, error) {
	prev, moved := t, false
	now := time.Now().UTC().Truncate(time.Second)
	t, err := workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		if checkSendable(*cur, root, surface, now) != nil || cur.Status.Live() {
			return
		}
		prev = *cur
		cur.BeginSend(digest, now)
		cur.Status = workspace.TaskStatus{State: workspace.TaskRunning, Detail: "resuming the conversation on text from emu task send", Updated: now}
		moved = true
	})
	if err == nil && !moved {
		err = sys.Refuse(fmt.Sprintf("task %s changed while the text was being sent; nothing sent", t.Name),
			"emu task status "+t.Name.String()+" "+sys.ShellQuote(root.String()))
	}
	return t, prev, err
}

// resume starts the runner of task t, which beginResume moved to running (prev: where it stood), handing it slot, and
// records the send. A runner that cannot start leaves the task as it was, with the time it had.
func (h Host) resume(t, prev workspace.Task, root repo.Path, o SendOptions, slot machinecap.Slot) error {
	h.rotateLog(t)
	pid, err := h.Spawn(sys.Detached{Exe: h.Exe, Args: RunnerArgs(t, RunnerOptions{Prompt: o.Text, Resume: true, Base: o.Base}), Log: h.logPath(t), LogStdout: true,
		Extra: []*os.File{slot.File()}})
	if err != nil {
		// Nothing was sent, so a failed send does not extend the waiting cap.
		_, _ = workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
			if cur.Status.State == workspace.TaskRunning && cur.Status.PID == 0 {
				cur.SendUndelivered()
				cur.Status = prev.Status
			}
		})
		return fmt.Errorf("cannot start the runner that resumes task %s: %w", t.Name, err)
	}
	if t, err = workspace.UpdateTaskStatus(h.C, t, func(s *workspace.TaskStatus) {
		// The runner may have recorded itself, or even its end, already.
		if start, ok, err := sys.StartOf(pid); s.State == workspace.TaskRunning && s.PID == 0 && err == nil && ok {
			s.PID, s.PIDStart = pid, start
		}
	}); err != nil {
		return err
	}
	base := ""
	if o.Base != nil {
		base = o.Base.Name
	}
	workspace.NoteTaskSend(h.C, workspace.TaskAction{Root: root, Task: t, Surface: o.Surface}, o.Text, base)
	h.report(t)
	return nil
}

// checkSendable refuses a task that a send from surface cannot resume at now. An ended task goes through retryOf, the
// gate restart shares: one whose resumed session never started (retrySend, D-231) is sent text again, one that was
// cancelled or whose session ran and exited non-zero (retryResume, D-563, D-280) is continued, and one whose first
// session never started has no conversation and is started again instead (retryStart). A cancelled or failed task with
// no conversation to resume is refused below for that. Last, the control surface is refused every task the owner
// cancelled, imported since or not: only the owner's own send lifts that stop.
func checkSendable(t workspace.Task, root repo.Path, surface workspace.Surface, now time.Time) error {
	state := t.Status.CurrentAt(now)
	status := "emu task status " + t.Name.String() + " " + sys.ShellQuote(root.String())
	switch state.State {
	case workspace.TaskWaiting, workspace.TaskImported:
	case workspace.TaskRunning:
		return sys.Refuse(fmt.Sprintf("task %s is running: its session has not ended, so there is nothing to resume yet", t.Name), status)
	case workspace.TaskQueued:
		return sys.Refuse(fmt.Sprintf("task %s is queued for a slot of the machine cap: its session has not started, so there is nothing to resume yet", t.Name), status)
	case workspace.TaskRefused:
		return sys.Refuse(fmt.Sprintf("task %s is paused on a refused import: only the owner's import ends the pause, not a send", t.Name),
			"emu import --task "+t.Name.String()+" "+sys.ShellQuote(root.String()))
	default:
		switch retryOf(t, now) {
		case retrySend, retryResume:
		case retryStart:
			return sys.Refuse(fmt.Sprintf("task %s's session never started (%s), so it has no conversation to resume: start it again under its name",
				t.Name, sys.SanitizeLine(state.Detail)), strings.Join(slices.Concat([]string{"emu task start", t.Name.String()}, issueArgs(t.Issues),
				[]string{"--prompt '<prompt>'", sys.ShellQuote(root.String())}), " "))
		default:
			if !state.Resumable() {
				return sys.Refuse(fmt.Sprintf("task %s is %s (%s): a send resumes a waiting task, follows up an imported one or continues one that was cancelled or whose session exited non-zero",
					t.Name, stateWord(state), sys.SanitizeLine(state.Detail)), "emu import --task "+t.Name.String()+" "+sys.ShellQuote(root.String()))
			}
		}
	}
	switch tl := tool.Tool(t.Tool); {
	case t.Tool == "":
		return sys.Refuse(fmt.Sprintf("task %s never ran a session, so it has no conversation to resume", t.Name), status)
	case !tool.CanResume(tl):
		return sys.Refuse(tool.NoResume(tl).Error(), "emu task result "+t.Name.String()+" "+sys.ShellQuote(root.String()))
	case t.Session == "":
		return sys.Refuse(fmt.Sprintf("task %s's %s session printed no conversation id, so there is no conversation to resume (it ended before it printed one)", t.Name, tl), status)
	}
	if _, err := tool.ParseSessionID(t.Session); err != nil {
		return sys.Refuse(fmt.Sprintf("task %s's recorded conversation id is not one: %v", t.Name, err), status)
	}
	if surface == workspace.SurfaceControl && t.OwnerCancelled() {
		return sys.RefuseNoTry(fmt.Sprintf("the owner cancelled task %s at a terminal, so only the owner continues it, with emu task send there; nothing sent", t.Name))
	}
	return nil
}

// checkBase refuses a reset to base (nil: none) that send must not begin, for a task checkSendable let through: base
// must name a branch of the host repo, and the task must be imported at now, so that every commit its workspace holds
// came back before the reset moves its branch away from them (D-300). Of the other tasks send takes, none is: a waiting
// task's work is not imported yet, a cancelled session or one that exited non-zero imported nothing (retryResume), and
// a resumed session that never started (retrySend, D-231) may have followed a waiting one. The owner's emu import --task imports
// such a task's work, and the task is then imported; a send without --base continues it on its own work.
func checkBase(t workspace.Task, root repo.Path, base *repo.BranchName, now time.Time) error {
	if base == nil {
		return nil
	}
	if branchCommit(root, base.Name) == "" {
		return sys.RefuseNoTry(fmt.Sprintf("%s has no branch %s to reset task %s's workspace to; nothing sent", root, base.Name, t.Name))
	}
	state := t.Status.CurrentAt(now)
	why := fmt.Sprintf("task %s is %s", t.Name, stateWord(state))
	switch {
	case state.State == workspace.TaskImported:
		return nil
	case state.Cancel:
		why = fmt.Sprintf("task %s was cancelled, so its session's work was not imported", t.Name)
	case retryOf(t, now) == retryResume:
		why = fmt.Sprintf("task %s's session exited %d, so nothing of it was imported", t.Name, *state.Exit)
	}
	return sys.Refuse(why+": --base resets its workspace's branch, which would leave behind work that was not imported; "+
		"send without --base, or have the owner import the task first; nothing sent",
		"emu import --task "+t.Name.String()+" "+sys.ShellQuote(root.String()))
}
