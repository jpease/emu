package schedule

// Agents is the host's per-user job scheduler: a schedule's tick and the reaper (com.emu.reap).
type Agents interface {
	Install(j Job) error                         // write and load; a failed load removes the definition
	Uninstall(label string) error                // unload and delete; still loaded: definition kept, error
	Loaded(label string) bool                    // loaded now
	Env(label string) (map[string]string, error) // its environment, PATH left out; fs.ErrNotExist: none
	Definition(label string) string              // where the definition lives, for messages
}

// Job is one scheduled job: a schedule's tick or the reaper. Its plist method (plist.go) renders it for launchd.
type Job struct {
	Label string   // Label(name), or com.emu.reap
	Argv  []string // run directly, never through a shell
	When  When     // an interval or a daily time
	Path  string   // PATH the job runs with: launchd's own lacks docker, git and gh
	Env   []string // more KEY=VALUE pairs (envPairs), so the job sees the daemon and state the owner's shell does
	Log   string   // stdout and stderr
	// RunAtLoad starts the job when it is loaded, not one interval later. Interactive leaves out the Background process
	// type, so launchd does not throttle the job: the reaper must not fall behind on a busy machine.
	RunAtLoad   bool
	Interactive bool
}
