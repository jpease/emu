package schedule

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// Tick is one timer firing of schedule name: the LaunchAgent runs `emu schedule tick NAME`. The stored record, never a
// shell, supplies the arguments. The tick skips when the schedule's quiet window (else the policy's, read now) holds
// the time, the 1-minute load average is above the limit, or the host has no room for its session (emu.Admit: the
// machine cap, a VM slot, memory; D-127, D-651). Otherwise it runs emu run, which it hands the session's slot, and,
// only when that exits 0, emu import, holding a slot of the machine cap throughout. Every result is one `emu schedule
// NAME: ...` line on h.Out (the log `emu schedule ls` reads), and a notification when the schedule asked for them.
func Tick(h Host, name string) error {
	rec, err := h.record(name)
	if err != nil {
		return err
	}
	finish := func(r Result, line string) {
		if rec.Notify || r.Kind == Refused || r.Kind == Paused {
			title, body := NotifyText(name, r)
			if err := h.Notify(title, body); err != nil {
				h.logLine(name, "notification failed: "+err.Error())
			}
		}
		h.logLine(name, line)
	}
	last, err := h.outcome(name)
	if err != nil {
		finish(Result{Kind: Failed, Detail: err.Error()}, "cannot read the last outcome: "+err.Error()+"; nothing run")
		return err
	}
	if reason := last.PauseReason(name, rec.Repo); reason != "" {
		finish(Result{Kind: Skipped, Detail: reason}, "skipped: "+reason+"; nothing run")
		return nil
	}
	if reason, err := h.skipReason(rec); err != nil {
		finish(Result{Kind: Failed, Detail: err.Error()}, "cannot decide whether to run: "+err.Error()+"; nothing run")
		return err
	} else if reason != "" {
		finish(Result{Kind: Skipped, Detail: reason}, "skipped: "+reason+"; nothing run")
		return nil
	}
	adm, stop, err := h.admit(rec, finish)
	if stop {
		return err
	}
	defer adm.Release()
	h, closeLog := h.rotated(name)
	defer closeLog()
	h.logLine(name, "starting emu run")
	emu := h.emuPath()
	runSession := h.sessionRunner()
	started := h.Now()
	rc, _ := runSession(append([]string{emu, "--no-input", "run"}, rec.Args...), adm.Session)
	// A tool that traps the stop signal and exits 0 leaves emu run at 0 although emu ended the session, so the
	// record is read after a clean exit too: an abnormal ending is never imported.
	why := h.abnormalEnd(rec, started)
	if rc != 0 || why != "" {
		r, line := h.failedRun(rec, last, rc, why)
		finish(r, line)
		if rc == 0 {
			rc = 1
		}
		return sys.ExitError{Code: rc}
	}
	return h.importRun(rec, emu, runSession, finish)
}

// admit takes what the tick needs of the host (h.Admit). stop is true when the tick ends here, with err its result: a
// host without room skips the tick (nil), any other failure fails it.
func (h Host) admit(rec Record, finish func(Result, string)) (_ emu.Admission, stop bool, err error) {
	if h.Admit == nil {
		return emu.Admission{}, false, nil
	}
	adm, err := h.Admit(rec)
	var busy emu.NoRoom
	switch {
	case errors.As(err, &busy):
		why := strings.ReplaceAll(busy.Error(), "\n  ", "; ") // a result is one line of the log
		finish(Result{Kind: Skipped, Detail: why}, "skipped: "+why+"; nothing run")
		return emu.Admission{}, true, nil
	case err != nil:
		why := strings.ReplaceAll(err.Error(), "\n  ", "; ")
		finish(Result{Kind: Failed, Detail: why}, "cannot decide whether the host has room: "+why+"; nothing run")
		return emu.Admission{}, true, err
	}
	return adm, false, nil
}

// importRun is the tick's second step, after a clean emu run: emu import, its outcome and its result.
func (h Host) importRun(rec Record, emu string, runSession func([]string, *slotfile.Held) (int, error), finish func(Result, string)) error {
	name := rec.Name
	before, berr := h.Refs(rec.Repo)
	rc, _ := runSession([]string{emu, "--no-input", "import", rec.Repo}, nil)
	line := fmt.Sprintf("emu import exited %d", rc)
	if toldToStop(rc) {
		h.recordOutcome(rec, Outcome{Kind: OutcomeRunFailed, Exit: rc})
		line += ": it was told to stop"
		finish(Result{Kind: Failed, Detail: line}, line)
		return sys.ExitError{Code: rc}
	}
	if rc != 0 {
		h.recordOutcome(rec, Outcome{Kind: OutcomeImportRefused, Exit: rc, Refs: before})
		finish(Result{Kind: Refused, Detail: line}, line+"; the schedule is paused: "+pausedMessage(name, rec.Repo))
		return sys.ExitError{Code: rc}
	}
	after, aerr := h.Refs(rec.Repo)
	if berr != nil || aerr != nil {
		h.logLine(name, fmt.Sprintf("cannot list the imported branches: %v", errors.Join(berr, aerr)))
	}
	diff := DiffRefs(before, after)
	h.recordOutcome(rec, Outcome{Kind: OutcomeImported, Refs: after})
	finish(Result{Kind: Imported, Diff: diff}, line+diff.logSuffix())
	return nil
}

// toldToStop is whether rc is the status of an emu import that SIGHUP, SIGINT or SIGTERM ended before it wrote
// anything: it refused nothing, so it pauses nothing.
func toldToStop(rc int) bool {
	switch syscall.Signal(rc - 128) {
	case syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM:
		return true
	}
	return false
}

// failedRun records a tick whose emu run exited rc, or exited 0 after a session that ended abnormally, after prev:
// the count of consecutive abnormal session endings goes up when why (abnormalEnd) is set and resets otherwise, and
// MaxAbnormal of them pause the schedule. It returns the tick's result and log line.
func (h Host) failedRun(rec Record, prev Outcome, rc int, why string) (Result, string) {
	detail := fmt.Sprintf("emu run exited %d", rc)
	o := Outcome{Kind: OutcomeRunFailed, Exit: rc}
	if why != "" {
		o.Abnormal, o.Reason = prev.Abnormal+1, why
		if o.Abnormal >= MaxAbnormal {
			o.Kind = OutcomeAbnormalPause
		}
	}
	h.recordOutcome(rec, o)
	switch {
	case o.Kind == OutcomeAbnormalPause:
		return Result{Kind: Paused, Detail: detail + "; " + abnormalMessage(rec.Name, o)},
			detail + "; the schedule is paused: " + abnormalMessage(rec.Name, o)
	case o.Abnormal > 0:
		return Result{Kind: Failed, Detail: detail},
			fmt.Sprintf("%s (session ended: %s; abnormal ending %d of %d before a pause); nothing imported", detail, o.Reason, o.Abnormal, MaxAbnormal)
	}
	return Result{Kind: Failed, Detail: detail}, detail + "; nothing imported"
}

// abnormalEnd is how the session this tick started ended when the session record calls that abnormal, "" otherwise.
func (h Host) abnormalEnd(rec Record, started time.Time) string {
	if h.EndReason == nil {
		return ""
	}
	why, err := h.EndReason(rec.Repo, started)
	if err != nil {
		h.logLine(rec.Name, "cannot read the session record: "+err.Error())
		return ""
	}
	if slices.Contains(abnormalEnds, why) {
		return why
	}
	return ""
}

// recordOutcome saves the outcome of the tick of rec; a failure to save is logged, never the tick's result. A tick
// whose schedule was removed, or removed and added again, saves nothing.
func (h Host) recordOutcome(rec Record, o Outcome) {
	if why := h.superseded(rec); why != "" {
		h.logLine(rec.Name, "outcome not recorded: "+why)
		return
	}
	o.Time = h.Now().UTC().Truncate(time.Second)
	if err := h.saveOutcome(rec.Name, o); err != nil {
		h.logLine(rec.Name, "cannot record the outcome: "+err.Error())
	}
}

// superseded is why rec's schedule is no longer the stored one, "" when it is, or when the record cannot be read: a
// pause must not be lost to a read error.
func (h Host) superseded(rec Record) string {
	if _, err := os.Lstat(h.recordPath(rec.Name)); errors.Is(err, fs.ErrNotExist) {
		return "the schedule was removed during this tick"
	}
	if now, err := h.record(rec.Name); err == nil && !now.Created.Equal(rec.Created) {
		return "the schedule was removed and added again during this tick"
	}
	return ""
}

// skipReason is why this tick must not run, "" when it may: the repo is quarantined (emu quarantine), the quiet window
// holds the time, or the load is too high. A quiet window it cannot read from the policy is an error, so a broken
// policy file never lets a run through inside hours the owner meant to keep quiet.
func (h Host) skipReason(rec Record) (string, error) {
	if h.Quarantined != nil {
		if r, err := h.Quarantined(rec.Repo); err != nil || r != "" {
			return r, err
		}
	}
	own, err := rec.quiet()
	if err != nil {
		return "", err
	}
	var global sys.QuietWindow
	if h.PolicyQuiet != nil {
		if global, err = h.PolicyQuiet(); err != nil {
			return "", err
		}
	}
	if r := QuietSkip(h.Now(), own, global); r != "" {
		return r, nil
	}
	load, err := h.Load()
	if err != nil {
		h.logLine(rec.Name, "cannot read the load average ("+err.Error()+"); running anyway")
		return "", nil
	}
	return LoadSkip(load, rec.MaxLoad, h.Cores), nil
}

// logLine prints one timestamped result line: the format logMarker names and lastResult reads.
func (h Host) logLine(name, msg string) {
	_, _ = fmt.Fprintf(h.Out, "%s%s%s\n", h.Now().UTC().Format("2006-01-02T15:04:05Z"), logMarker(name), msg)
}

// logMarker starts the text of every line a tick logs for name, after the timestamp; ls shows the last one.
func logMarker(name string) string { return " emu schedule " + name + ": " }

// ParseMaxLoad parses --max-load: a positive load average.
func ParseMaxLoad(s string) (float64, error) {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0, sys.Errorf("bad load %q (a positive number, e.g. 4 or 2.5)", s)
	}
	return f, nil
}

// ParseLoadAvg reads the 1-minute average from `sysctl -n vm.loadavg`: "{ 1.26 1.77 2.37 }".
func ParseLoadAvg(s string) (float64, error) {
	f := strings.Fields(strings.Trim(strings.TrimSpace(s), "{}"))
	if len(f) < 1 {
		return 0, sys.Errorf("unexpected load average %q", s)
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil || v < 0 {
		return 0, sys.Errorf("unexpected load average %q", s)
	}
	return v, nil
}

// LoadSkip is the reason a tick skips for load, "" when it runs: the 1-minute load average above maxLoad, or above the
// core count when maxLoad is 0.
func LoadSkip(load, maxLoad float64, cores int) string {
	limit, what := float64(cores), fmt.Sprintf("%d cores", cores)
	if maxLoad > 0 {
		limit, what = maxLoad, "--max-load "+strconv.FormatFloat(maxLoad, 'g', -1, 64)
	}
	if load > limit {
		return fmt.Sprintf("1-minute load average %.2f is above %s", load, what)
	}
	return ""
}

// QuietWhich is the window that applies to a schedule and where it came from: its own (--quiet) wins over the
// policy's. The source is "schedule" or "policy"; "" when neither is set.
func QuietWhich(own, global sys.QuietWindow) (w sys.QuietWindow, source string) {
	switch {
	case own.IsSet():
		return own, "schedule"
	case global.IsSet():
		return global, "policy"
	}
	return sys.QuietWindow{}, ""
}

// QuietSkip is the reason a tick at now skips for quiet hours, "" when it runs.
func QuietSkip(now time.Time, own, global sys.QuietWindow) string {
	w, source := QuietWhich(own, global)
	if !w.Contains(now) {
		return ""
	}
	return fmt.Sprintf("inside the quiet window %s (%s)", w, source)
}

// ResultKind is what a tick did.
type ResultKind int

const (
	Imported ResultKind = iota // ran and imported (the diff may be empty)
	Failed
	Skipped
	Refused // emu import exited nonzero: always notified, and the schedule is paused
	Paused  // MaxAbnormal consecutive abnormal session endings: always notified, and the schedule is paused
)

// Result is a tick's outcome, for its notification.
type Result struct {
	Kind   ResultKind
	Detail string  // Failed, Refused: what failed; Skipped: why
	Diff   RefDiff // Imported: what the import created, moved and removed
}

// Caps on what a notification names: osascript's argument must stay small however many refs an import touched.
const (
	maxNames   = 3
	maxBodyLen = 240
)

// NotifyText is the notification's title and body for a tick of schedule name.
func NotifyText(name string, r Result) (title, body string) {
	title = "emu schedule " + name
	switch r.Kind {
	case Failed:
		return title, capBody("failed: " + r.Detail)
	case Skipped:
		return title, capBody("skipped: " + r.Detail)
	case Paused:
		return title, capBody("paused: " + r.Detail)
	case Refused:
		return title, capBody("import refused: " + r.Detail + "; the schedule is paused until emu import succeeds or emu schedule resume " + name)
	}
	d := r.Diff
	if d.Empty() {
		return title, "imported: no new, moved or removed branches"
	}
	return title, capBody(d.summary("; "))
}

// capBody keeps a notification body within maxBodyLen runes.
func capBody(s string) string {
	if r := []rune(s); len(r) > maxBodyLen {
		return string(r[:maxBodyLen-1]) + "…"
	}
	return s
}

// nameList shows at most maxNames names, each sanitized, then "and N more".
func nameList(names []string) string {
	shown := names[:min(len(names), maxNames)]
	out := make([]string, len(shown))
	for i, n := range shown {
		out[i] = sys.SanitizeLine(n)
	}
	s := strings.Join(out, ", ")
	if more := len(names) - len(shown); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// ParseRefs reads `git for-each-ref --format='%(refname) %(objectname)'` output into name -> object.
func ParseRefs(out string) map[string]string {
	refs := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if name, obj, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			refs[name] = obj
		}
	}
	return refs
}

// RefMove is a ref an import pointed at another object.
type RefMove struct{ Name, Old, New string }

// RefDiff is what an import did to the refs: created, moved and removed ones, each sorted by name.
type RefDiff struct {
	Created []string
	Moved   []RefMove
	Removed []string
}

// Empty is whether the import changed no ref.
func (d RefDiff) Empty() bool { return len(d.Created)+len(d.Moved)+len(d.Removed) == 0 }

func short(id string) string { return id[:min(12, len(id))] }

// summary names the created, moved and removed refs, at most maxNames of each, joined by sep.
func (d RefDiff) summary(sep string) string {
	var parts []string
	if len(d.Created) > 0 {
		parts = append(parts, fmt.Sprintf("imported %d: %s", len(d.Created), nameList(d.Created)))
	}
	if len(d.Moved) > 0 {
		names := make([]string, len(d.Moved))
		for i, m := range d.Moved {
			names[i] = m.Name
		}
		parts = append(parts, fmt.Sprintf("moved %d: %s", len(d.Moved), nameList(names)))
	}
	if len(d.Removed) > 0 {
		parts = append(parts, fmt.Sprintf("removed %d: %s", len(d.Removed), nameList(d.Removed)))
	}
	return strings.Join(parts, sep)
}

// logSuffix is the log line's account of moved and removed refs, with the old and new ids of a moved one; "" when
// the import moved and removed none.
func (d RefDiff) logSuffix() string {
	var parts []string
	for _, m := range d.Moved[:min(len(d.Moved), maxNames)] {
		parts = append(parts, fmt.Sprintf("moved %s %s..%s", sys.SanitizeLine(m.Name), short(m.Old), short(m.New)))
	}
	if more := len(d.Moved) - maxNames; more > 0 {
		parts = append(parts, fmt.Sprintf("and %d more moved", more))
	}
	if len(d.Removed) > 0 {
		parts = append(parts, fmt.Sprintf("removed %d: %s", len(d.Removed), nameList(d.Removed)))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

// DiffRefs is what changed between before and after: the refs only in after (created), the refs in both at another
// object (moved, with the old and new id) and the refs only in before (removed).
func DiffRefs(before, after map[string]string) RefDiff {
	var d RefDiff
	for name, obj := range after {
		if old, ok := before[name]; !ok {
			d.Created = append(d.Created, name)
		} else if old != obj {
			d.Moved = append(d.Moved, RefMove{name, old, obj})
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			d.Removed = append(d.Removed, name)
		}
	}
	slices.Sort(d.Created)
	slices.Sort(d.Removed)
	slices.SortFunc(d.Moved, func(a, b RefMove) int { return strings.Compare(a.Name, b.Name) })
	return d
}

// gitRefs lists the refs emu import writes for repoDir's slug (refs/agent/<slug>/), as name -> object.
func gitRefs(repoDir string) (map[string]string, error) {
	root, err := repo.ResolveRepo(context.Background(), repoDir)
	if err != nil {
		return nil, err
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		return nil, err
	}
	out, err := exec.Command("git", "-C", root.String(), "for-each-ref", "--format=%(refname) %(objectname)",
		"refs/agent/"+slug.String()+"/").Output()
	if err != nil {
		return nil, err
	}
	return ParseRefs(string(out)), nil
}

// notifyArgv is osascript's argument list for a notification. The text rides as argv items after "--", never inside
// the script, so neither the shell nor AppleScript parses it.
func notifyArgv(title, body string) []string {
	return []string{"-e", "on run argv", "-e", "display notification (item 1 of argv) with title (item 2 of argv)",
		"-e", "end run", "--", body, title}
}

// runCmd runs argv with its output on out and returns its exit status; the error is set when it could not start.
// The child's environment carries emu.ScheduleTickEnv, so its emu run takes a tick's --idle-timeout default.
// SIGTERM and SIGHUP sent to the tick (launchd's bootout, a logout) are forwarded to the child, which is waited for:
// an emu run told to stop ends its session, and the tick reports what it exited with. slot goes to the child.
func runCmd(argv []string, out io.Writer, slot *slotfile.Held) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), emu.ScheduleTickEnv+"=1")
	cmd.Stdout, cmd.Stderr = out, out
	if f := slot.File(); f != nil {
		cmd.ExtraFiles = []*os.File{f}
		cmd.Env = append(cmd.Env, emu.TickSlotEnv(3)) // the first of ExtraFiles
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	err := cmd.Start()
	slot.Release() // the child's alone now: it frees the slot when its session ends
	if err == nil {
		done := make(chan struct{})
		go func() {
			for {
				select {
				case s := <-sigs:
					_ = cmd.Process.Signal(s)
				case <-done:
					return
				}
			}
		}()
		err = cmd.Wait()
		close(done)
	}
	if _, exited := err.(*exec.ExitError); exited || err == nil {
		return sys.StatusOf(err), nil
	}
	return sys.StatusOf(err), err
}

// rotated rotates name's log when it is large and returns h writing to the fresh file, with the func closing it.
// launchd holds the renamed file open as stdout, so the tick must not keep writing there.
func (h Host) rotated(name string) (Host, func()) {
	did, err := RotateLog(h.logPath(name))
	if err != nil {
		h.logLine(name, "cannot rotate the log: "+err.Error())
	}
	if !did || err != nil {
		return h, func() {}
	}
	f, err := os.OpenFile(h.logPath(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return h, func() {}
	}
	h.Out = f
	return h, func() { _ = f.Close() }
}

// sessionRunner runs commands with their output sanitized, prefixed and capped (one cap for the whole tick).
func (h Host) sessionRunner() func([]string, *slotfile.Held) (int, error) {
	session := NewSessionWriter(h.Out)
	return func(argv []string, slot *slotfile.Held) (int, error) {
		rc, err := h.RunCmd(argv, session, slot)
		session.Flush()
		if err != nil {
			_, _ = fmt.Fprintln(h.Out, err)
		}
		return rc, err
	}
}
