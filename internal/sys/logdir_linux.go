package sys

import (
	"os"
	"path/filepath"
)

// LogDir is the user's log directory under home, where emu's detached processes (schedule ticks, tasks, the
// session watcher) append their output: $XDG_STATE_HOME when it is set and absolute, else ~/.local/state.
func LogDir(home string) string { return logDir(os.Getenv("XDG_STATE_HOME"), home) }

func logDir(xdgState, home string) string {
	if filepath.IsAbs(xdgState) {
		return xdgState
	}
	return filepath.Join(home, ".local", "state")
}
