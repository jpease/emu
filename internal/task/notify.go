package task

import (
	"path/filepath"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// notify shows the owner a notification of the state s a runner just recorded for task t, when the repo's policy turns
// task_notify on (D-561). The text is emu's words, the task's validated name and the repo's sanitized directory name:
// nothing a session wrote, so never s.Detail. Outside a runner (notifyRoot unset) and for a task the owner cancelled
// it does nothing. A failure is logged and changes nothing about the task.
func (h Host) notify(t workspace.Task, s workspace.TaskStatus) {
	if h.notifyRoot == "" || s.Cancel {
		return
	}
	name := t.Name.String()
	var what string
	switch s.State {
	case workspace.TaskWaiting:
		what = "waiting for an answer until " + s.Updated.Add(workspace.WaitingCap).Local().Format("15:04") +
			": emu task send " + name
	case workspace.TaskImported:
		what = "imported"
	case workspace.TaskRefused:
		what = "import refused; paused until emu import --task " + name
	case workspace.TaskEnded:
		what = "ended without an import"
	default:
		return
	}
	p, err := h.Policy()
	if err != nil {
		h.log(t, "cannot read the policy for task_notify: "+err.Error())
		return
	}
	if !p.TaskNotify(h.notifyRoot) {
		return
	}
	if err := h.Notify("emu task "+name, sys.SanitizeLine(filepath.Base(h.notifyRoot))+": "+what); err != nil {
		h.log(t, "notification failed: "+err.Error())
	}
}
