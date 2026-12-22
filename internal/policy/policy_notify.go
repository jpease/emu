package policy

import "strconv"

// TaskNotify reports whether the tasks of the repo at root notify the owner when their runner records waiting,
// imported, refused or ended (D-561): the repo's task_notify, else the global one, else false. Only the owner writes
// it; no caller of emu task start or send can set it.
func (p *Policy) TaskNotify(root string) bool {
	on, _ := p.taskNotify(root)
	return on
}

func (p *Policy) taskNotify(root string) (bool, policySource) {
	if v := p.table(root).taskNotify; v != nil {
		return *v, FromRepo
	}
	if v := p.global.taskNotify; v != nil {
		return *v, FromGlobal
	}
	return false, FromDefault
}

// TaskNotifySetting is task_notify as `emu policy show` prints it for the repo at root on a host running goos. The
// notification is macOS's, so elsewhere a key that is on is marked unsupported.
func (p *Policy) TaskNotifySetting(root, goos string) Effective {
	on, src := p.taskNotify(root)
	v := strconv.FormatBool(on)
	if on && goos != "darwin" {
		v += " (unsupported: notifications need macOS)"
	}
	return Effective{"task_notify", v, src}
}
