package sys

import "path/filepath"

// LogDir is the user's log directory under home, where emu's detached processes (schedule ticks, tasks, the
// session watcher) append their output: ~/Library/Logs on macOS.
func LogDir(home string) string { return filepath.Join(home, "Library", "Logs") }
