// Package schedule is `emu schedule`: unattended emu runs on a timer. Each schedule is one launchd LaunchAgent,
// com.emu.schedule.<name>, that runs a fixed command line stored at add time (emu run with the arguments the owner
// gave and confirmed, then emu import), and a JSON record under the state directory that `emu schedule ls` reads.
// launchctl is reached through Runner, so tests never touch the real launchd.
package schedule

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// LabelPrefix starts every schedule's launchd label; the name completes it.
const LabelPrefix = "com.emu.schedule."

// Label is the launchd label of schedule name.
func Label(name string) string { return LabelPrefix + name }

// MinEvery is the shortest --every, so unattended runs cannot load a shared or busy machine more often than that.
const MinEvery = 15 * time.Minute

// maxName keeps a name short enough for a label, a file name and a log name.
const maxName = 32

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ParseName checks a schedule name: 1 to 32 of a-z, 0-9 and "-", not starting with "-". It names the label, the
// plist, the record and the log, so it must be one safe path component.
func ParseName(s string) (string, error) {
	if len(s) > maxName || !namePattern.MatchString(s) {
		return "", sys.Errorf("bad schedule name %q: use 1 to %d of a-z, 0-9 and -, not starting with -", s, maxName)
	}
	return s, nil
}

// When is a schedule's timer: every Every, or, when Every is 0, daily at At (HH:MM, local time).
type When struct {
	Every sys.Timeout
	At    string
}

var clockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ParseEvery parses --every: a duration ParseTimeout accepts, at least MinEvery.
func ParseEvery(s string) (When, error) {
	t, err := sys.ParseTimeout(s)
	if err != nil {
		return When{}, err
	}
	if t.Duration() < MinEvery {
		return When{}, sys.Errorf("%s is under the %s minimum for a schedule", s, sys.Timeout(MinEvery))
	}
	return When{Every: t}, nil
}

// ParseAt parses --at: HH:MM on the 24-hour clock.
func ParseAt(s string) (When, error) {
	if !clockPattern.MatchString(s) {
		return When{}, sys.Errorf("bad time: %s (use HH:MM, 24-hour)", s)
	}
	return When{At: s}, nil
}

// clock is At's hour and minute; ParseAt has checked the form.
func (w When) clock() (hour, minute int) {
	hour, _ = strconv.Atoi(w.At[:2])
	minute, _ = strconv.Atoi(w.At[3:])
	return hour, minute
}

func (w When) String() string {
	if w.Every > 0 {
		return "every " + w.Every.String()
	}
	return "daily at " + w.At
}

// AddOptions is a parsed `emu schedule add`.
type AddOptions struct {
	Name    string
	When    When
	RepoArg string   // --repo; "." when not given
	RunArgs []string // emu run's arguments, --net llm added when they name no profile; never the repo
	Yolo    bool     // RunArgs pass --yolo
	// GHContext: RunArgs stage GitHub context (--issue, --pr or --issues); Net is the network profile they run on.
	GHContext bool
	Net       string
	Yes       bool
	Notify    bool            // --notify: a macOS notification for every tick's result
	MaxLoad   float64         // --max-load: skip a tick above this 1-minute load average; 0: the core count
	Quiet     sys.QuietWindow // --quiet: this schedule's own window, which wins over the policy's; unset: the policy's
}

// ParseAdd parses `emu schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--yes] -- RUN_ARGS...`. It
// checks emu run's arguments with emu run's own parser and refuses what an unattended run must not do: name the repo
// apart from --repo, a --workspace, or --fresh (which would need --force, discarding unimported work). Without --net the stored
// line gets --net llm, so a schedule reaches model APIs only unless it says otherwise.
func ParseAdd(args []string) (AddOptions, error) {
	head, run, dashed := cutDash(args)
	o, pos, timers, err := parseAddFlags(head)
	if err != nil {
		return o, err
	}
	switch {
	case len(pos) == 0:
		return o, sys.UsageError{Msg: "missing the schedule name"}
	case len(pos) > 1:
		return o, sys.UsageError{Msg: "unexpected argument: " + pos[1]}
	}
	if o.Name, err = ParseName(pos[0]); err != nil {
		return o, sys.UsageError{Msg: err.Error()}
	}
	if timers != 1 {
		return o, sys.UsageError{Msg: "give exactly one of --every DUR and --at HH:MM"}
	}
	if !dashed {
		return o, sys.UsageError{Msg: "emu run's arguments follow --"}
	}
	var ro *driver.RunOptions
	if o.RunArgs, ro, err = checkRunArgs(run); err != nil {
		return o, sys.UsageError{Msg: "emu run arguments: " + err.Error()}
	}
	o.Yolo = ro.Yolo
	o.GHContext = len(ro.Issues)+len(ro.PRs) > 0 || ro.IssueList
	o.Net = string(proxy.NetLLM)
	if ro.Given["--net"] {
		o.Net = string(ro.Net)
	}
	return o, nil
}

// parseAddFlags applies schedule add's own options (those before the "--") and returns its operands and how many
// timers were given.
func parseAddFlags(head []string) (o AddOptions, pos []string, timers int, err error) {
	o.RepoArg = "."
	for i := 0; i < len(head); i++ {
		a := head[i]
		switch {
		case sys.IsHelp(a):
			return o, nil, 0, sys.UsageError{Help: true}
		case a == "--yes":
			o.Yes = true
		case a == "--notify":
			o.Notify = true
		case a == "--every" || a == "--at" || a == "--repo" || a == "--max-load" || a == "--quiet":
			if i+1 >= len(head) {
				return o, nil, 0, sys.UsageError{Msg: a + " needs a value"}
			}
			i++
			timer, verr := o.setValued(a, head[i])
			if verr != nil {
				return o, nil, 0, sys.UsageError{Msg: a + ": " + verr.Error()}
			}
			if timer {
				timers++
			}
		case strings.HasPrefix(a, "-"):
			return o, nil, 0, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	return o, pos, timers, nil
}

// setValued applies --every, --at, --repo, --max-load or --quiet with value v, reporting whether it set the timer.
func (o *AddOptions) setValued(flag, v string) (timer bool, err error) {
	switch flag {
	case "--every":
		o.When, err = ParseEvery(v)
		return true, err
	case "--at":
		o.When, err = ParseAt(v)
		return true, err
	case "--max-load":
		o.MaxLoad, err = ParseMaxLoad(v)
		return false, err
	case "--quiet":
		o.Quiet, err = sys.ParseQuietWindow(v)
		return false, err
	}
	o.RepoArg = v
	return false, nil
}

// cutDash splits args at the first "--": schedule add's own arguments, then emu run's.
func cutDash(args []string) (head, rest []string, found bool) {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[:i], args[i+1:], true
	}
	return args, nil, false
}

// checkRunArgs validates run as emu run would parse it and returns it as stored, with --net llm first when it gives
// no --net.
func checkRunArgs(run []string) ([]string, *driver.RunOptions, error) {
	ro, err := emu.ParseRun(run)
	if err != nil {
		var ue sys.UsageError
		if errors.As(err, &ue) && ue.Help {
			return nil, ro, errors.New("emu run --help describes them; it is not a schedule argument")
		}
		return nil, ro, err
	}
	_, pos, _ := emu.ScanRunArgs(run)
	switch {
	case len(pos) > 1, len(pos) == 1 && !ro.Given["tool"]:
		return nil, ro, errors.New("name the repo with --repo, not among emu run's arguments")
	case ro.Workspace != (repo.WorkspaceName{}):
		return nil, ro, errors.New("--workspace is refused: a schedule runs in the repo's own workspace, which its emu import reads")
	case ro.Fresh:
		return nil, ro, errors.New("--fresh is refused: unattended, it would discard unimported work")
	}
	for _, a := range run {
		if !xmlSafe(a) {
			return nil, ro, sys.Errorf("%q holds a character a launchd property list cannot carry", a)
		}
	}
	stored := slices.Clone(run)
	if !ro.Given["--net"] {
		stored = append([]string{"--net", string(proxy.NetLLM)}, stored...)
	}
	return stored, ro, nil
}

// withRepo is run with repo as its repo positional: before the "--" that starts the tool's arguments, or last.
func withRepo(run []string, repo string) []string {
	i := slices.Index(run, "--")
	if i < 0 {
		i = len(run)
	}
	return slices.Concat(run[:i], []string{repo}, run[i:])
}
