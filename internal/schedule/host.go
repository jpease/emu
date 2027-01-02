package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Host is everything the schedule commands touch outside the process: files under Home and StateDir, the scheduler,
// the terminal and the repo lookup. StdHost is the real one; tests fill it with temporary directories and fakes.
type Host struct {
	Home     string
	StateDir string
	Path     string   // PATH the jobs run with
	Environ  []string // the process environment (KEY=VALUE); the schedule's plist keeps the EMU_* variables
	Agents   Agents
	Console  sys.Console
	Out      io.Writer
	Now      func() time.Time
	Repo     func(arg string) (string, error) // the work tree root of arg
	// Tick and ls read these: the policy's quiet window (read at every call, so a policy edit takes effect), the
	// 1-minute load average and core count, a command run with its output on a writer, and a notification.
	PolicyQuiet func() (sys.QuietWindow, error)
	Load        func() (float64, error)
	Cores       int
	// RunCmd hands the command slot (nil for none), which this process then holds no longer.
	RunCmd func(argv []string, out io.Writer, slot *slotfile.Held) (int, error)
	Notify func(title, body string) error
	Refs   func(repoDir string) (map[string]string, error) // refs/agent/<slug>/* of the repo, name -> object
	// Quarantined is why emu quarantine froze the repo's workspaces, "" when it did not; nil skips the check.
	Quarantined func(repoRoot string) (string, error)
	// EndReason is why the newest session of the repo that ended at or after since ended, as the session record
	// says ("exited" when the tool did); "" when none ended; nil skips the check.
	EndReason func(repoRoot string, since time.Time) (string, error)
	// Rm reads these: the pid of the emu command that holds the repo's workspace (its session, an import; 0 for none),
	// and a stop of it.
	Sessions func(repoRoot string) (int, error)
	Stop     func(repoRoot string, pid int) error
	// Tracker reads what the public-tracker rule needs of the repo's policy (#211); nil skips the check.
	Tracker func(root string, o AddOptions) (Tracker, error)
	// Admit takes what a tick of rec needs of the host, or returns emu.NoRoom; nil takes nothing.
	Admit func(rec Record) (emu.Admission, error)
}

// Tracker is the GitHub tracker of a repo's --issue, --pr and --issues, as schedule add needs to judge it.
type Tracker struct {
	Repo       ghctx.Repo    // zero when the repo's policy names none
	Visibility func() string // asks gh; "" when it cannot say
	Allowed    bool          // the repo's policy allow_public_tracker
	Reach      ghctx.Reach   // what a tick's session reaches
}

// StdHost is this process's host: the user's home, its scheduler, the terminal, and git for the repo. It refuses
// where StdAgents does.
func StdHost(c *config.Config) (Host, error) {
	stateDir, configDir := c.StateDir, c.ConfigDir
	agents, err := StdAgents()
	if err != nil {
		return Host{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Host{}, err
	}
	return Host{
		Home: home, StateDir: stateDir, Path: os.Getenv("PATH"), Environ: os.Environ(),
		Agents: agents, Console: sys.StdConsole(), Out: os.Stdout, Now: time.Now,
		Repo: func(arg string) (string, error) {
			root, err := repo.ResolveRepo(context.Background(), arg)
			return root.String(), err
		},
		PolicyQuiet: func() (sys.QuietWindow, error) {
			p, err := policy.LoadGlobalPolicy(configDir)
			if err != nil {
				return sys.QuietWindow{}, err
			}
			return p.Quiet, nil
		},
		Load: sysctlLoad, Cores: runtime.NumCPU(), RunCmd: runCmd, Notify: Notify, Refs: gitRefs,
		Sessions: func(root string) (int, error) { return liveSession(c, root) },
		Stop:     func(root string, pid int) error { return stopSession(c, root, pid) },
		Quarantined: func(root string) (string, error) {
			return quarantined(&config.Config{StateDir: stateDir}, root)
		},
		EndReason: func(root string, since time.Time) (string, error) {
			return endReason(&config.Config{StateDir: stateDir}, root, since)
		},
		Tracker: func(root string, o AddOptions) (Tracker, error) { return trackerOf(c, root, o) },
		Admit:   func(rec Record) (emu.Admission, error) { return admitTick(c, rec) },
	}, nil
}

// Record is what the state directory keeps of a schedule, for `emu schedule ls`; the LaunchAgent's plist is the
// command that runs.
type Record struct {
	Name    string    `json:"name"`
	Repo    string    `json:"repo"`
	Every   string    `json:"every,omitempty"` // e.g. 6h
	At      string    `json:"at,omitempty"`    // HH:MM, daily
	Args    []string  `json:"args"`            // emu run's arguments as stored, the repo included
	Created time.Time `json:"created"`
	Notify  bool      `json:"notify,omitempty"`   // --notify
	MaxLoad float64   `json:"max_load,omitempty"` // --max-load; 0: the core count
	Quiet   string    `json:"quiet,omitempty"`    // --quiet HH:MM-HH:MM; "": the policy's window
}

// quiet is the schedule's own quiet window; unset when the record has none.
func (r Record) quiet() (sys.QuietWindow, error) {
	if r.Quiet == "" {
		return sys.QuietWindow{}, nil
	}
	return sys.ParseQuietWindow(r.Quiet)
}

// recordDir holds one JSON record per schedule.
func (h Host) recordDir() string { return filepath.Join(h.StateDir, "schedules") }

func (h Host) recordPath(name string) string { return filepath.Join(h.recordDir(), name+".json") }

func (h Host) logPath(name string) string {
	return filepath.Join(sys.LogDir(h.Home), "emu-schedule-"+name+".log")
}

// emuPath is the emu a schedule runs: the link `just install` makes, so a rebuild reaches every schedule, as it
// reaches the com.emu.reap agent.
func (h Host) emuPath() string { return filepath.Join(h.Home, ".local", "bin", "emu") }

// Add shows the schedule's stored command lines, asks (--yes skips; without a terminal or under --no-input it
// refuses), then writes the record and the plist and loads the LaunchAgent. A failed load removes both.
func Add(h Host, o AddOptions) error {
	root, err := h.Repo(o.RepoArg)
	if err != nil {
		return err
	}
	env := envPairs(h.Environ)
	for _, s := range append([]string{root, h.Home, h.Path}, env...) {
		if !xmlSafe(s) {
			return sys.Errorf("%q holds a character a launchd property list cannot carry", s)
		}
	}
	emuBin := h.emuPath()
	if _, err := os.Stat(emuBin); err != nil {
		return sys.Errorf("%s is missing: schedules run the emu installed there\n  run this in the emu checkout\n%s", emuBin, sys.TryLine("just install"))
	}
	if err := h.refuseTaken(o.Name); err != nil {
		return err
	}
	rec := Record{Name: o.Name, Repo: root, Args: withRepo(o.RunArgs, root), Created: h.Now().UTC().Truncate(time.Second),
		Notify: o.Notify, MaxLoad: o.MaxLoad, Quiet: o.Quiet.String()}
	if o.When.Every > 0 {
		rec.Every = o.When.Every.String()
	} else {
		rec.At = o.When.At
	}
	j := Job{Label: Label(o.Name), Argv: programArguments(o.Name, emuBin), When: o.When, Path: h.Path, Env: env,
		Log: h.logPath(o.Name)}
	h.describe(o, rec, emuBin)
	if err := h.checkTracker(o, root); err != nil {
		return err
	}
	ok, err := h.Console.Confirm(o.Yes, "Add this schedule?", "emu schedule add asks before installing an unattended run", sys.Rerun("--yes"))
	if err != nil {
		return err
	}
	if !ok {
		return sys.Errorf("nothing changed")
	}
	if err := h.install(rec, j); err != nil {
		h.discard(o.Name)
		return err
	}
	sys.Info("schedule %s added; its output goes to %s\n  'emu schedule rm %s' removes it", o.Name, j.Log, o.Name)
	return nil
}

// refuseTaken refuses a name a schedule already holds: its record, or a job definition under its label.
func (h Host) refuseTaken(name string) error {
	if _, err := os.Lstat(h.recordPath(name)); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return sys.Refuse(fmt.Sprintf("a schedule named %s exists (%s)", name, h.recordPath(name)), "emu schedule rm "+name)
	}
	if _, err := h.Agents.Env(Label(name)); !errors.Is(err, fs.ErrNotExist) {
		return sys.Refuse(fmt.Sprintf("a schedule named %s exists (%s)", name, h.Agents.Definition(Label(name))), "emu schedule rm "+name)
	}
	return nil
}

// describe prints what the schedule will run, exactly, before the question.
func (h Host) describe(o AddOptions, rec Record, emuBin string) {
	w := h.Out
	_, _ = fmt.Fprintf(w, "emu schedule add installs the LaunchAgent %s (%s).\n", Label(o.Name), h.Agents.Definition(Label(o.Name)))
	_, _ = fmt.Fprintf(w, "%s, unattended, it runs:\n  %s\n", capitalize(o.When.String()),
		quoted(append([]string{emuBin, "--no-input", "run"}, rec.Args...)))
	_, _ = fmt.Fprintf(w, "then, only when that exits 0, imports the work as refs/agent/<slug>/* (never merged):\n  %s\n",
		quoted([]string{emuBin, "--no-input", "import", rec.Repo}))
	_, _ = fmt.Fprintf(w, "A busy repo is not retried before the next run. Output goes to %s.\n",
		h.logPath(o.Name))
	_, _ = fmt.Fprintf(w, "A run is skipped, and logged, when %s.\n", skipRules(o))
	if o.Notify {
		_, _ = fmt.Fprintln(w, "--notify: each result is shown as a macOS notification.")
	}
	if o.Yolo {
		_, _ = fmt.Fprintln(w, "--yolo: no permission prompts; the sandbox is the only boundary.")
	} else {
		_, _ = fmt.Fprintln(w, "No --yolo: a permission prompt waits unanswered until --timeout.")
	}
}

// skipRules says when a tick of the schedule o skips.
func skipRules(o AddOptions) string {
	limit := "the 1-minute load average is above the core count"
	if o.MaxLoad > 0 {
		limit = "the 1-minute load average is above " + strconv.FormatFloat(o.MaxLoad, 'g', -1, 64)
	}
	quiet := "it is inside the quiet window of policy.toml, if any"
	if o.Quiet.IsSet() {
		quiet = "it is inside " + o.Quiet.String() + " (--quiet replaces the policy's)"
	}
	return limit + " or " + quiet
}

func capitalize(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func quoted(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = sys.ShellQuote(a)
	}
	return strings.Join(words, " ")
}

// install writes the record, then the job definition, and loads it. The name is free (refuseTaken), so an outcome
// found under it is a removed schedule's and is deleted first.
func (h Host) install(rec Record, j Job) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.recordDir(), 0o700); err != nil {
		return err
	}
	if err := h.clearOutcome(rec.Name); err != nil {
		return err
	}
	if err := config.WriteAtomic(h.recordPath(rec.Name), append(data, '\n'), 0o600); err != nil {
		return err
	}
	return h.Agents.Install(j)
}

// discard deletes a schedule's record and outcome, whichever exist; a failed Install already removed its definition.
func (h Host) discard(name string) {
	_ = os.Remove(h.recordPath(name))
	_ = h.clearOutcome(name)
}

// Remove unloads a schedule's LaunchAgent and deletes its plist and record; the log is kept. When launchctl cannot
// unload it and it is still loaded, the files stay, so a rerun can try again. A session of the schedule's repo that is
// still running is named and, once the owner agrees (force skips the question; without a terminal and without force
// the command refuses), stopped: a removed schedule leaves nothing running that it started.
func Remove(h Host, name string, force bool) error {
	if h.refuseTaken(name) == nil {
		return sys.Refuse("no schedule named "+name, "emu schedule ls")
	}
	repoRoot, pid := h.liveSession(name)
	if pid > 0 {
		ok, err := h.Console.Confirm(force, "Stop it and remove the schedule?",
			fmt.Sprintf("schedule %s has a running session (emu, pid %d) that removing it stops", name, pid), sys.Rerun("--force"))
		if err != nil {
			return err
		}
		if !ok {
			return sys.Errorf("nothing changed; the session (emu, pid %d) is still running", pid)
		}
	}
	if err := h.Agents.Uninstall(Label(name)); err != nil {
		return sys.Errorf("%s is still loaded, so its files are kept: %w", Label(name), err)
	}
	for _, p := range []string{h.recordPath(name), h.outcomePath(name)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if pid > 0 {
		if err := h.Stop(repoRoot, pid); err != nil {
			return sys.Errorf("schedule %s is removed, but its session (emu, pid %d) is still running: %v\n%s", name, pid, err, sys.TryLine("kill "+strconv.Itoa(pid)))
		}
		sys.Info("stopped the running session (emu, pid %d)", pid)
	}
	sys.Info("schedule %s removed; its log %s is kept", name, h.logPath(name))
	return nil
}

// Listed is one schedule as `emu schedule ls` shows it: its record, its log and the last line its runs logged.
type Listed struct {
	Record
	Log  string `json:"log"`
	Last string `json:"last"` // "" before the first run
	// Quiet is the window that applies now and QuietSource where it comes from (schedule or policy); both "" when none.
	Quiet       string `json:"quiet"`
	QuietSource string `json:"quiet_source"`
	// Paused is true after a refused import or MaxAbnormal abnormal session endings, until emu import succeeds (refused
	// import only) or emu schedule resume.
	Paused bool `json:"paused"`
	// PausedReason is why it is paused: "last import refused", or the abnormal endings that paused it; omitted when not.
	PausedReason string `json:"paused_reason,omitempty"`
	// StaleEnv names the EMU_* variables the plist captured that no longer match what emu uses now: another value, or a
	// missing EMU_* directory (#235); omitted when none.
	StaleEnv []string `json:"stale_env,omitempty"`
}

// List prints every schedule: as text, or with asJSON one JSON array ([] when there are none).
func List(h Host, asJSON bool) error {
	recs, err := h.records()
	if err != nil {
		return err
	}
	var global sys.QuietWindow
	if h.PolicyQuiet != nil {
		global, _ = h.PolicyQuiet() // ls still lists the schedules when the policy cannot be read
	}
	out := make([]Listed, 0, len(recs))
	for _, r := range recs {
		log := h.logPath(r.Name)
		last, err := lastResult(log, r.Name)
		if err != nil {
			return err
		}
		own, _ := r.quiet()
		w, source := QuietWhich(own, global)
		paused, reason, err := h.lsPause(r.Name)
		if err != nil {
			return err
		}
		out = append(out, Listed{Record: r, Log: log, Last: last, Quiet: w.String(), QuietSource: source, Paused: paused,
			PausedReason: reason, StaleEnv: h.staleEnv(r.Name)})
	}
	if asJSON {
		return sys.WriteJSON(h.Out, out)
	}
	if len(out) == 0 {
		_, _ = fmt.Fprintln(h.Out, "no schedules; 'emu schedule add --help' describes adding one")
		return nil
	}
	for _, l := range out {
		when := When{At: l.At}.String()
		if l.Every != "" {
			when = "every " + l.Every
		}
		_, _ = fmt.Fprintf(h.Out, "%s  %s  %s\n", l.Name, when, l.Repo)
		_, _ = fmt.Fprintf(h.Out, "  emu run %s\n", quoted(l.Args))
		for _, extra := range lsDetails(l) {
			_, _ = fmt.Fprintf(h.Out, "  %s\n", extra)
		}
		last := l.Last
		if last == "" {
			last = "(not run yet)"
		}
		_, _ = fmt.Fprintf(h.Out, "  last: %s\n", last)
	}
	return nil
}

// lsPause is whether ls shows schedule name as paused, and why. An unreadable outcome pauses its own schedule alone.
func (h Host) lsPause(name string) (paused bool, reason string, err error) {
	o, err := h.outcome(name)
	var bad badOutcome
	if errors.As(err, &bad) {
		return true, "last outcome unreadable: " + bad.Error(), nil
	}
	if err != nil {
		return false, "", err
	}
	return o.Paused(), o.lsReason(name), nil
}

// staleEnv is what StaleEnv finds in schedule name's job environment against what emu uses now; nothing when it
// cannot be read.
func (h Host) staleEnv(name string) []string {
	captured, err := h.Agents.Env(Label(name))
	if err != nil {
		return nil
	}
	return StaleEnv(captured, Effective{Home: h.Home, Environ: h.Environ})
}

// lsDetails are the lines ls adds for what a schedule skips or notifies about: nothing for a plain one.
func lsDetails(l Listed) []string {
	var d []string
	if len(l.StaleEnv) > 0 {
		d = append(d, fmt.Sprintf("stale environment: %s changed; remove and add the schedule again",
			strings.Join(l.StaleEnv, ", ")), sys.TryLine("emu schedule rm "+l.Name))
	}
	if l.Paused {
		// The reason is also --json's and the log's, one line; here each command gets its try line.
		why := strings.Split(l.PausedReason, sys.RunJoint)
		d = append(d, "paused: "+why[0])
		for _, command := range why[1:] {
			d = append(d, sys.TryLine(command))
		}
	}
	if l.MaxLoad > 0 {
		d = append(d, "max load: "+strconv.FormatFloat(l.MaxLoad, 'g', -1, 64))
	}
	if l.Quiet != "" {
		d = append(d, "quiet: "+l.Quiet+" ("+l.QuietSource+")")
	}
	if l.Notify {
		d = append(d, "notify: on")
	}
	return d
}

// record reads one schedule's record; an unknown name refuses.
func (h Host) record(name string) (Record, error) {
	data, err := os.ReadFile(h.recordPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, sys.Refuse("no schedule named "+name, "emu schedule ls")
	}
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return Record{}, sys.Errorf("%s: %v", h.recordPath(name), err)
	}
	return r, nil
}

// records reads every record in the state directory, by name.
func (h Host) records() ([]Record, error) {
	entries, err := os.ReadDir(h.recordDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []Record
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" || isOutcomeFile(e.Name()) {
			continue
		}
		r, err := h.record(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	return recs, nil
}

// lastTail is how much of a log lastResult reads first: the end, where the last run's lines usually are.
const lastTail = 64 << 10

// isResultLine reports whether line is one emu logged for name: an RFC 3339 UTC timestamp, then the marker. Session
// output is written with a prefix, so it cannot start a line this way.
func isResultLine(line []byte, name string) bool {
	const stamp = "2006-01-02T15:04:05Z"
	if len(line) < len(stamp) {
		return false
	}
	if _, err := time.Parse(time.RFC3339, string(line[:len(stamp)])); err != nil {
		return false
	}
	return bytes.HasPrefix(line[len(stamp):], []byte(logMarker(name)))
}

// lastResult is the last line emu logged for name in log; "" when there is none within sessionCap + lastTail of the
// end, or no log yet. The larger window holds all of one run's session output and emu's lines around it.
func lastResult(log, name string) (string, error) {
	f, err := os.Open(log)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	for _, window := range []int64{lastTail, sessionCap + lastTail} {
		line, err := lastIn(f, st.Size(), window, name)
		if err != nil || line != "" || window >= st.Size() {
			return line, err
		}
	}
	return "", nil
}

// lastIn is the last line emu logged for name in the window bytes of f that end at size, which a run still appending
// does not move. A line the window's start cuts is dropped: what is left of a session line could pass for emu's.
func lastIn(f *os.File, size, window int64, name string) (string, error) {
	from := max(0, size-window)
	data, err := io.ReadAll(io.NewSectionReader(f, from, size-from))
	if err != nil {
		return "", err
	}
	if from > 0 {
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if isResultLine(lines[i], name) {
			return sys.SanitizeLine(string(lines[i])), nil
		}
	}
	return "", nil
}

// liveSession is schedule name's repo and the pid of the emu command that holds its workspace; 0 when the record is
// gone or the host cannot say, which is reported and does not block the removal.
func (h Host) liveSession(name string) (string, int) {
	rec, err := h.record(name)
	if err != nil || h.Sessions == nil {
		return "", 0
	}
	pid, err := h.Sessions(rec.Repo)
	if err != nil {
		sys.Info("cannot check for a running session of %s: %v", rec.Repo, err)
		return "", 0
	}
	return rec.Repo, pid
}

// liveSession is the pid of the emu command of this instance that holds the workspace of the repo at root, on any
// route: its session's emu run (or an import), which ends the session on SIGTERM.
func liveSession(c *config.Config, root string) (int, error) {
	slug, err := repoSlug(root)
	if err != nil {
		return 0, err
	}
	return workspace.LockHolder(c, slug)
}

// sessionStopWait is how long stopSession waits for the session's emu run to let go of the workspace: its export and
// the VM's shutdown included.
const sessionStopWait = 3 * time.Minute

// stopSession sends SIGTERM to pid, the holder of the workspace of the repo at root, and waits until it lets go.
func stopSession(c *config.Config, root string, pid int) error {
	slug, err := repoSlug(root)
	if err != nil {
		return err
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	for deadline := time.Now().Add(sessionStopWait); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if p, err := workspace.LockHolder(c, slug); err == nil && p != pid {
			return nil
		}
	}
	return sys.Errorf("it still holds the workspace after %s", sessionStopWait)
}

// repoSlug is the workspace slug of the repo at root.
func repoSlug(root string) (repo.Slug, error) {
	r, err := repo.ResolveRepo(context.Background(), root)
	if err != nil {
		return repo.Slug{}, err
	}
	return repo.SlugOf(r)
}

// trackerOf is the tracker of the repo at root and what a tick of o reaches, with the repo's policy applied to o's
// stored emu run arguments as the tick applies it. A tick never uses claude_login.
func trackerOf(c *config.Config, root string, o AddOptions) (Tracker, error) {
	p, err := policy.LoadPolicyFor(c.ConfigDir, root)
	if err != nil {
		return Tracker{}, err
	}
	ro, err := emu.ParseRun(o.RunArgs)
	if err != nil {
		return Tracker{}, err
	}
	p.Apply(ro, root, driver.Defaults{})
	if ro.IssuesRepo.IsZero() {
		return Tracker{}, nil
	}
	reach, err := emu.TrackerReach(c, ro)
	if err != nil {
		return Tracker{}, err
	}
	return Tracker{Repo: ro.IssuesRepo, Allowed: ro.AllowPublicTracker, Reach: reach, Visibility: func() string {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return ghctx.RepoVisibility(ctx, ghctx.HostGH{Dir: os.TempDir(), Host: p.GHHost}, ro.IssuesRepo)
	}}, nil
}

// checkTracker applies the public-tracker rule to a schedule that stages GitHub context outside --net llm, or on it
// when something widens the session (ghctx.Reach): the warning line is printed, and since a schedule is unattended the
// add is refused unless the repo's policy has allow_public_tracker (#211).
func (h Host) checkTracker(o AddOptions, root string) error {
	if !o.GHContext || h.Tracker == nil {
		return nil
	}
	t, err := h.Tracker(root, o)
	if err != nil {
		return err
	}
	reach := t.Reach
	if t.Repo.IsZero() || reach.Exempt() {
		return nil
	}
	vis := t.Visibility()
	if !ghctx.Exposed(vis) {
		return nil
	}
	line := reach.Warning(t.Repo, vis)
	sys.Say(h.Out, sys.WarnLine, "%s", line)
	if t.Allowed {
		return nil
	}
	what := line + "\n  refused: a schedule runs unattended"
	if fix := reach.WidenedFix(); fix != "" {
		return sys.RefuseNoTry(what + fix)
	}
	return sys.Refuse(what, "emu schedule add ... -- --net llm ... (the same arguments, on the llm profile)")
}

// quarantined is why emu quarantine froze the workspaces of the repo at root, "" when it did not.
func quarantined(c *config.Config, root string) (string, error) {
	r, err := repo.ResolveRepo(context.Background(), root)
	if err != nil {
		return "", err
	}
	slug, err := repo.SlugOf(r)
	if err != nil {
		return "", err
	}
	if q, ok := workspace.Quarantined(c, slug); ok {
		return workspace.QuarantineReason(slug, q), nil
	}
	return "", nil
}

// endReason is how the newest session of the workspace of the repo at root, its tasks' apart, that ended at or after
// since ended, from the session record; "" when none did. Times in the record are whole seconds, so since is truncated
// to match.
func endReason(c *config.Config, root string, since time.Time) (string, error) {
	slug, err := repoSlug(root)
	if err != nil {
		return "", err // an empty slug would read every repo's sessions
	}
	evs, err := workspace.ReadSessions(c, slug)
	if err != nil {
		return "", err
	}
	since = since.Truncate(time.Second)
	for i := len(evs) - 1; i >= 0; i-- {
		if e := evs[i]; e.Event == workspace.EventEnd && !e.Time.Before(since) {
			return e.Reason, nil
		}
	}
	return "", nil
}

// admitTick is emu.Admit for a tick of rec: a slot of the machine cap and what a session of rec's arguments takes, held
// under the repo's slug.
func admitTick(c *config.Config, rec Record) (emu.Admission, error) {
	r, err := repo.ResolveRepo(context.Background(), rec.Repo)
	if err != nil {
		return emu.Admission{}, err
	}
	slug, err := repo.SlugOf(r)
	if err != nil {
		return emu.Admission{}, err
	}
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return emu.Admission{}, err
	}
	holder := slug.String() + " schedule " + rec.Name
	room, err := emu.TickRoom(c, r, rec.Args, holder)
	if err != nil {
		return emu.Admission{}, err
	}
	return emu.Admit(c.HostStateDir, p, holder, room)
}
