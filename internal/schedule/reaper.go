package schedule

import (
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// ReapLabel is the label of the reaper's LaunchAgent.
const ReapLabel = "com.emu.reap"

// reapEvery is how often the reaper runs.
const reapEvery = 10 * time.Second

// ReapJob is the reaper's LaunchAgent: `emu reap` (emu is the installed binary's path) every 10 seconds, also at load,
// and not throttled as a Background process would be. environ is the owner's environment (KEY=VALUE): the job keeps
// DOCKER_HOST, DOCKER_CONTEXT and the EMU_* variables, except the two that turn on diagnostics, so it looks at the
// daemon and state the owner's shell does. path is the PATH it runs with and log its stdout and stderr.
func ReapJob(emu, path string, environ []string, log string) Job {
	var env []string
	for _, kv := range envPairs(environ) {
		if k, _, _ := strings.Cut(kv, "="); k == "EMU_TRACE" || k == "EMU_PPROF" {
			continue
		}
		env = append(env, kv)
	}
	return Job{Label: ReapLabel, Argv: []string{emu, "reap"}, When: When{Every: sys.Timeout(reapEvery)}, Path: path,
		Env: env, Log: log, RunAtLoad: true, Interactive: true}
}

// Plist is the job rendered as a launchd property list, the text Install writes.
func (j Job) Plist() string { return j.plist() }

// Checked reports the first of j's strings that a property list cannot carry, "" when all can.
func (j Job) Checked() string {
	for _, s := range append(append([]string{j.Label, j.Path, j.Log}, j.Argv...), j.Env...) {
		if !xmlSafe(s) {
			return s
		}
	}
	return ""
}
