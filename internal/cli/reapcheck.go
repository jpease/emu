package cli

import (
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

// reapAgent is the LaunchAgent `emu install` loads to run `emu reap`, the backstop for a session whose emu run died.
const reapAgent = "com.emu.reap"

// reapNotLoadedWarning is the text emu run warns with when the reap agent is not loaded in a; "" when it is.
func reapNotLoadedWarning(a schedule.Agents) string {
	if a.Loaded(reapAgent) {
		return ""
	}
	return reapAgent + " is not loaded, so nothing stops this session if emu run is killed\n" + reapInstallTry()
}

// reapStaleWarning is the text emu run warns with when the reap agent's captured environment holds a DOCKER_HOST,
// DOCKER_CONTEXT or EMU_* that no longer matches what emu uses now (cur): the reaper then looks at another daemon or
// state than this session. "" when they match.
func reapStaleWarning(captured map[string]string, cur schedule.Effective) string {
	stale := schedule.StaleEnv(captured, cur)
	if len(stale) == 0 {
		return ""
	}
	verb := "matches"
	if len(stale) > 1 {
		verb = "match"
	}
	return reapAgent + "'s " + strings.Join(stale, ", ") + " no longer " + verb + " what emu uses now, so it may look at another Docker daemon or state than this session\n" + reapInstallTry()
}

// reapInstallTry is the two ways to load the reap agent again, under a warning about it.
func reapInstallTry() string {
	return "  from the release or build you want:\n" + sys.TryLine("emu install") + "\n  or, in the emu checkout:\n" + sys.TryLine("just install")
}

// reapWarnStamp is the file in the state directory that remembers the warning an unattended run last printed.
const reapWarnStamp = "reap-warned"

// reapWarningToShow is what a run prints of msg, the warning about the reap agent ("" for none). A person at a
// terminal gets it every time. A run nobody watches (a schedule's tick every few minutes, which logs everything it
// prints) gets a given warning once: it is remembered in stateDir until the warning goes away, so a new one, or the
// same one after a fix, is printed again.
func reapWarningToShow(stateDir, msg string, attended bool) string {
	return driver.OnceToShow(filepath.Join(stateDir, reapWarnStamp), msg, attended)
}

// reapErrStamp is the file that remembers the error an unattended emu reap last printed.
const reapErrStamp = "reap-error"

// reapErrToShow is what emu reap prints of err: an unattended run (the LaunchAgent's tick every 10 s, whose stderr is
// the log) prints a given message once until a run without it, so a standing failure does not grow the log by the
// tick; nil when there is nothing to print.
func reapErrToShow(stateDir string, err error, attended bool) error {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if driver.OnceToShow(filepath.Join(stateDir, reapErrStamp), msg, attended) == "" {
		return nil
	}
	return err
}

// reapWarning is the warning before a session starts: the agent is not loaded in a, or it is loaded with a stale
// environment. "" when it is fine.
func reapWarning(a schedule.Agents, cur schedule.Effective) string {
	if msg := reapNotLoadedWarning(a); msg != "" {
		return msg
	}
	captured, err := a.Env(reapAgent)
	if err != nil {
		return ""
	}
	return reapStaleWarning(captured, cur)
}

// warnReapNotLoaded warns on stderr, before a session starts, that the reap agent is missing or stale; nothing where
// the host has no scheduler (StdAgents refuses).
func warnReapNotLoaded(stateDir string) {
	a, err := schedule.StdAgents()
	if err != nil {
		return
	}
	msg := reapWarning(a, schedule.CurrentEffective())
	if msg = reapWarningToShow(stateDir, msg, sys.StdConsole().CanAsk()); msg != "" {
		sys.Warn("%s", msg)
	}
}
