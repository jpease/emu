package schedule

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
)

// Outcome kinds a tick leaves in <name>.last.json.
const (
	OutcomeImported      = "imported"       // emu run and emu import both exited 0
	OutcomeRunFailed     = "run-failed"     // emu run exited nonzero, or exited 0 after an abnormal ending; nothing was imported
	OutcomeImportRefused = "import-refused" // emu import exited nonzero: the schedule is paused
	OutcomeAbnormalPause = "abnormal-pause" // MaxAbnormal consecutive abnormal session endings: the schedule is paused
)

// MaxAbnormal is how many consecutive abnormal session endings (driver.EndSignal, EndEgressLost, EndVMExited and
// EndIdle) pause a schedule. A tick that ends any other way resets the count.
const MaxAbnormal = 3

// abnormalEnds are the session end reasons (the session record's "reason") that count toward MaxAbnormal.
var abnormalEnds = []string{driver.EndSignal, driver.EndEgressLost, driver.EndVMExited, driver.EndIdle}

// Outcome is what the last tick that ran left beside the record, <state>/schedules/<name>.last.json (0600): the next
// tick reads it, and a refused import pauses the schedule until it is cleared. A skipped tick leaves it as it was.
type Outcome struct {
	Kind string            `json:"kind"`
	Exit int               `json:"exit"` // the failing command's status; 0 for imported
	Time time.Time         `json:"time"`
	Refs map[string]string `json:"refs,omitempty"` // refs/agent/<slug>/* after the import (before it, when refused)
	// Abnormal counts the consecutive ticks whose session ended abnormally, this one included; Reason is how this
	// tick's session ended when it did (the last one's, in an abnormal-pause).
	Abnormal int    `json:"abnormal,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Refused is whether the outcome is a refused import.
func (o Outcome) Refused() bool { return o.Kind == OutcomeImportRefused }

// Paused is whether the outcome pauses the schedule: a refused import or repeated abnormal endings.
func (o Outcome) Paused() bool { return o.Refused() || o.Kind == OutcomeAbnormalPause }

// PauseReason is why the outcome pauses the schedule of that name and repo, "" when it does not.
func (o Outcome) PauseReason(name, repo string) string {
	switch {
	case o.Refused():
		return pausedMessage(name, repo)
	case o.Kind == OutcomeAbnormalPause:
		return abnormalMessage(name, o)
	}
	return ""
}

// lsReason is the pause reason ls shows for schedule name, "" when the outcome does not pause it.
func (o Outcome) lsReason(name string) string {
	switch {
	case o.Refused():
		return "last import refused"
	case o.Kind == OutcomeAbnormalPause:
		return abnormalMessage(name, o)
	}
	return ""
}

// abnormalMessage is what an abnormal-pause's ticks log and ls shows.
func abnormalMessage(name string, o Outcome) string {
	return fmt.Sprintf("%d consecutive sessions ended abnormally (last: %s); run emu schedule resume %s", o.Abnormal, o.Reason, name)
}

func (h Host) outcomePath(name string) string { return filepath.Join(h.recordDir(), name+".last.json") }

// outcome reads the last outcome of schedule name; the zero Outcome when none was recorded.
func (h Host) outcome(name string) (Outcome, error) {
	data, err := os.ReadFile(h.outcomePath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return Outcome{}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	var o Outcome
	if err := json.Unmarshal(data, &o); err != nil {
		return Outcome{}, sys.Errorf("%s: %v", h.outcomePath(name), err)
	}
	return o, nil
}

// saveOutcome records the tick's outcome, replacing the earlier one.
func (h Host) saveOutcome(name string, o Outcome) error {
	data, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.recordDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(h.outcomePath(name), append(data, '\n'), 0o600)
}

// clearOutcome deletes the schedule's outcome; a missing one is fine.
func (h Host) clearOutcome(name string) error {
	if err := os.Remove(h.outcomePath(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// pausedMessage is what a paused schedule's ticks log and ls shows.
func pausedMessage(name, repo string) string {
	return "the last import was refused; run emu import " + sys.ShellQuote(repo) + " or emu schedule resume " + name
}

// Resume clears a schedule's refused-import state so its next tick runs again.
func Resume(h Host, name string) error {
	if _, err := h.record(name); err != nil {
		return err
	}
	o, err := h.outcome(name)
	if err != nil {
		return err
	}
	if !o.Paused() {
		sys.Info("schedule %s is not paused", name)
		return nil
	}
	if err := h.clearOutcome(name); err != nil {
		return err
	}
	sys.Info("schedule %s resumed; its next tick runs as scheduled", name)
	return nil
}

// ClearRefused is what a successful manual `emu import` of repo does: every schedule of that repo that a refused
// import paused runs again. Errors are not the import's to report; a schedule that stays paused says so in ls.
func ClearRefused(stateDir, repo string) {
	h := Host{StateDir: stateDir}
	recs, err := h.records()
	if err != nil {
		return
	}
	for _, r := range recs {
		if r.Repo != repo {
			continue
		}
		if o, err := h.outcome(r.Name); err == nil && o.Refused() {
			_ = h.clearOutcome(r.Name)
		}
	}
}

// isOutcomeFile is whether a directory entry of the record directory is an outcome, not a record.
func isOutcomeFile(name string) bool { return strings.HasSuffix(name, ".last.json") }
