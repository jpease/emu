package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// Deadline is when a container session's --timeout runs out. emu run records it on the session's containers and
// networks (labelArgs) so `emu reap` can stop them after emu run is gone. --timeout counts the time the host is awake
// (DECISIONS D-820): while the host is in the boot that set the deadline, the awake clock decides; after a reboot, or
// for an object without that label, the time of day does.
type Deadline struct {
	Unix  int64         // the time of day in whole Unix seconds (label emu.deadline); 0: no deadline
	Boot  string        // the boot Awake belongs to; "": no awake deadline
	Awake time.Duration // what the awake clock (readAwake) reads at the deadline
}

// deadlineLabel marks every object emu reap acts on. Whatever creates one must first call markReapable (reapable
// wraps a docker command that does), or a reap run finds nothing to look for and leaves it.
const deadlineLabel = proxy.DeadlineLabel

// awakeDeadlineLabel is a deadline on the awake clock, "<boot id>:<nanoseconds>".
const awakeDeadlineLabel = "emu.awakedeadline"

// awakeNow is readAwake, which tests replace.
var awakeNow = readAwake

// deadlineAfter is start, which is now, plus t. The time of day is rounded up to a whole second so the reaper never
// stops a session early, and the awake deadline falls at the same moment.
func deadlineAfter(start time.Time, t sys.Timeout) Deadline {
	end := start.Add(t.Duration())
	s := end.Unix()
	if end.After(time.Unix(s, 0)) {
		s++
	}
	d := Deadline{Unix: s}
	if boot, up, ok := awakeNow(); ok {
		d.Boot, d.Awake = boot, up+d.time().Sub(start)
	}
	return d
}

// parseDeadline parses a positive decimal Unix time, as written by Deadline.String.
func parseDeadline(s string) (Deadline, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if !sys.Digits.MatchString(s) || err != nil || n == 0 {
		return Deadline{}, sys.Errorf("bad %s: %q", deadlineLabel, s)
	}
	return Deadline{Unix: n}, nil
}

// withAwake is d with the awake deadline s, as written by awakeValue; "" for none.
func (d Deadline) withAwake(s string) (Deadline, error) {
	if s == "" {
		return d, nil
	}
	boot, at, _ := strings.Cut(s, ":")
	n, err := strconv.ParseInt(at, 10, 64)
	if boot == "" || !sys.Digits.MatchString(at) || err != nil {
		return Deadline{}, sys.Errorf("bad %s: %q", awakeDeadlineLabel, sys.Sanitize(s))
	}
	d.Boot, d.Awake = boot, time.Duration(n)
	return d, nil
}

func (d Deadline) String() string { return strconv.FormatInt(d.Unix, 10) }

func (d Deadline) awakeValue() string { return d.Boot + ":" + strconv.FormatInt(int64(d.Awake), 10) }

// labelArgs are the `docker run` and `docker network create` options that record d.
func (d Deadline) labelArgs() []string {
	a := []string{"--label", deadlineLabel + "=" + d.String()}
	if d.Boot != "" {
		a = append(a, "--label", awakeDeadlineLabel+"="+d.awakeValue())
	}
	return a
}

// time is the time of day of d.
func (d Deadline) time() time.Time { return time.Unix(d.Unix, 0) }

// add is the deadline by later than d.
func (d Deadline) add(by time.Duration) Deadline {
	d.Unix += int64(by / time.Second)
	d.Awake += by
	return d
}

// passed reports whether the deadline has come, at the time of day now.
func (d Deadline) passed(now time.Time) bool {
	if d.Boot != "" {
		if boot, up, ok := awakeNow(); ok && boot == d.Boot {
			return up >= d.Awake
		}
	}
	return now.Unix() >= d.Unix
}

// until is how long after now the time of day of d is; not positive once it has passed.
func (d Deadline) until(now time.Time) time.Duration { return d.time().Sub(now) }

// minFreeLabel records a container session's --min-free floor in bytes, so `emu reap` can enforce it after emu run
// is gone. A container without it (started by an older emu) has no floor.
const minFreeLabel = "emu.minfree"

// parseMinFree parses a floor label: positive decimal bytes, or empty for none.
func parseMinFree(s string) (sys.Size, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if !sys.Digits.MatchString(s) || err != nil || n == 0 {
		return 0, sys.Errorf("bad %s: %q", minFreeLabel, s)
	}
	return sys.Size(n), nil
}

// sessionContainer is a running container that carries a deadline and, if started by a current emu, a free-space floor.
type sessionContainer struct {
	Name     string
	Deadline Deadline
	MinFree  sys.Size // 0: none
	Instance string   // emu.instance; "" when started by an emu older than the label
}

// psSessionFormat makes `docker ps` print one "<name>\t<deadline>\t<floor>\t<instance>\t<awake deadline>" line per
// container.
const psSessionFormat = `{{.Names}}	{{.Label "` + deadlineLabel + `"}}	{{.Label "` + minFreeLabel + `"}}	{{.Label "` + instanceLabel + `"}}	{{.Label "` + awakeDeadlineLabel + `"}}`

// parseSessionContainer parses one line of `docker ps --format psSessionFormat`.
func parseSessionContainer(line string) (sessionContainer, error) {
	f := strings.Split(line, "\t")
	if len(f) != 5 || f[0] == "" {
		return sessionContainer{}, sys.Errorf("unexpected docker ps line: %q", sys.Sanitize(line))
	}
	d, err := parseDeadline(f[1])
	if err == nil {
		d, err = d.withAwake(f[4])
	}
	if err != nil {
		return sessionContainer{}, sys.Errorf("container %s: %v", sys.Sanitize(f[0]), err)
	}
	floor, err := parseMinFree(f[2])
	if err != nil {
		return sessionContainer{}, sys.Errorf("container %s: %v", sys.Sanitize(f[0]), err)
	}
	return sessionContainer{Name: f[0], Deadline: d, MinFree: floor, Instance: f[3]}, nil
}

// needsDisk reports whether any of cs has a floor, so Docker's disk is worth measuring.
func needsDisk(cs []sessionContainer) bool {
	for _, c := range cs {
		if c.MinFree > 0 {
			return true
		}
	}
	return false
}

// reapStop is a container to stop and why.
type reapStop struct {
	Name   string
	Reason string
}

// deadlineStops are the containers of cs past their deadline at now, in the order of cs.
func deadlineStops(cs []sessionContainer, now time.Time) []reapStop {
	var r []reapStop
	for _, c := range cs {
		if c.Deadline.passed(now) {
			r = append(r, reapStop{c.Name, "passed its deadline " + c.Deadline.time().Format(time.RFC3339)})
		}
	}
	return r
}

// floorStops are the containers of cs not past their deadline at now whose floor is breached: above Docker's free
// disk space free, or, when it could not be measured (measureErr), every one with a floor. emu run's guard allows
// UnmeasuredBound of failed readings; a reap run has no memory of the last, and its probe already retries through a
// helper container, so a reading that fails here is a Docker fault and not a restarting proxy.
func floorStops(cs []sessionContainer, now time.Time, free sys.Size, measureErr error) []reapStop {
	var r []reapStop
	for _, c := range cs {
		switch {
		case c.Deadline.passed(now) || c.MinFree <= 0:
		case measureErr != nil:
			r = append(r, reapStop{c.Name, "has a --min-free floor and free space on Docker's disk cannot be measured"})
		case free < c.MinFree:
			r = append(r, reapStop{c.Name, fmt.Sprintf("has Docker's disk at %s free, below its --min-free %s", free, c.MinFree)})
		}
	}
	return r
}

// sessionListArgs lists the running containers of this emu instance that carry emu's deadline label. Every reap
// listing is gated on a label emu sets, so an object that is not emu's never reaches the instance filter, which only
// narrows emu's own objects.
func sessionListArgs() []string {
	return listArgs(psSessionFormat, "ps", "--filter", "label="+deadlineLabel)
}

// runningSessions lists the containers carrying a deadline that instance may act on (its own, or none). A line that does not parse is an error; the rest are returned.
func runningSessions(instance string) ([]sessionContainer, []error) {
	out, err := dockercli.Docker(sessionListArgs()...).Output()
	if err != nil {
		return nil, []error{sys.Errorf("docker ps: %v", err)}
	}
	cs, errs := parseSessionList(string(out))
	return keepOwned(cs, instance, func(c sessionContainer) string { return c.Instance }), errs
}

// parseSessionList parses the output of `docker ps --format psSessionFormat`. Only line ends are trimmed: a container
// without a floor (a verify container) has empty trailing fields, whose tabs are part of the line.
func parseSessionList(out string) ([]sessionContainer, []error) {
	var cs []sessionContainer
	var errs []error
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		c, err := parseSessionContainer(l)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		cs = append(cs, c)
	}
	return cs, errs
}

// Reap acts only on the emu objects of its own instance (instanceLabel) and on emu objects with no instance label.
// It stops every container past its deadline or whose --min-free floor is above Docker's free disk space, removes
// the sidecars whose session container is gone, and removes the networks of sessions that are gone and the sibling stages of verify runs whose container is gone. A LaunchAgent
// runs it every 10s: emu run's own timer and disk poll die with emu run, and a container whose docker client was
// killed keeps running. A run returns before its first docker call unless the reap marker says that an emu process of
// this instance may have made something (reapgate.go).
func Reap(image, stateDir string) error {
	return reapRun(newReapHost(image, stateDir), stateDir, time.Now())
}

// reapHost is what one reap run does on the host: asks whether Docker answers and runs its steps. Tests substitute
// fakes that count what they are asked.
type reapHost struct {
	// ready reports whether Docker answers; an error is a docker CLI that is not there.
	ready func() (bool, error)
	steps []reapStep
	// limit bounds the run after the probe; abort is called when it runs out. Zero limit: unbounded.
	limit time.Duration
	abort func()
}

// unreachableStampName is the file in the state directory that remembers the unreachable-daemon note an unattended
// reap run last printed (driver.OnceToShow).
const unreachableStampName = "reap-unreachable"

// reapStep lists one kind of emu object and acts on what is due. It returns how many objects of this instance it
// listed, which is how many a later run may still have to act on, and what failed.
type reapStep func() (listed int, errs []error)

func newReapHost(image, stateDir string) reapHost {
	instance := instanceOf(stateDir)
	unreachableStamp := filepath.Join(stateDir, unreachableStampName)
	return reapHost{
		limit: reapLimit,
		abort: func() {
			fmt.Fprintf(os.Stderr, "emu reap: error: stopped after %s so that emu sessions can start\n", reapLimit)
			os.Exit(1)
		},
		ready: func() (bool, error) {
			if err := dockercli.ResolvedDocker().Err; err != nil {
				return false, err
			}
			if err := dockercli.NeedDocker(context.Background()); err != nil {
				// The log is the LaunchAgent's stderr and nothing rotates it: a daemon that stays down is noted once.
				note := unreachableNote(os.Getenv, err)
				if note = driver.OnceToShow(unreachableStamp, note, sys.StdConsole().CanAsk()); note != "" {
					fmt.Fprintln(os.Stderr, note)
				}
				return false, nil // no daemon, no containers
			}
			_ = os.Remove(unreachableStamp) // reachable again: a later outage is noted again
			return true, nil
		},
		steps: []reapStep{
			func() (int, []error) {
				cs, errs := runningSessions(instance)
				return len(cs), append(errs, reapSessions(cs, time.Now(), dockerDisk(image).Free, reapStopContainer)...)
			},
			func() (int, []error) { return reapSidecars(instance, time.Now()) },
			func() (int, []error) {
				n, err := sweepSessionNetworks(context.Background(), instance, time.Now())
				return n, []error{err}
			},
			func() (int, []error) { return reapVerifyStages(stateDir, verifyContainerNames, time.Now()) },
		},
	}
}

// reapRun runs h's steps unless the marker in stateDir says there is nothing to look for, then keeps or removes the
// marker by what they listed. With Docker not answering a marker is kept: nothing was listed.
func reapRun(h reapHost, stateDir string, now time.Time) error {
	reapers.Add(1)
	defer reapers.Add(-1)
	g := newReapGate(stateDir, now)
	if g.idle() {
		return nil
	}
	var expired atomic.Bool
	if h.limit > 0 {
		t := time.AfterFunc(h.limit, func() {
			expired.Store(true)
			h.abort()
		})
		defer t.Stop()
	}
	up, err := h.ready() // before the lock: a hung probe must not hold every starting emu process
	if err != nil {
		return err
	}
	if !up {
		return g.unanswered()
	}
	g.acquire()
	defer g.release()
	var errs []error
	listed := 0
	for _, step := range h.steps {
		n, es := step()
		listed += n
		errs = append(errs, es...)
	}
	if expired.Load() { // abort returned: the run is cut short, so the marker stays as it is
		return sys.Errorf("emu reap ran longer than %s and was stopped", h.limit)
	}
	failed := errors.Join(errs...) // nil when every element is: a step may hand back a nil error
	err = errors.Join(failed, g.finish(listed > 0 || failed != nil))
	if failed == nil {
		err = errors.Join(err, driver.Stamp(g.swept, g.now))
	}
	return err
}

// reapSessions stops the sessions of cs past their deadline, then, if any other has a floor, takes one reading of
// Docker's free space with measure and stops those below it. The deadline stops come first so that a probe that
// hangs or fails cannot delay them.
func reapSessions(cs []sessionContainer, now time.Time, measure func() (sys.Size, error), stop func(string) error) []error {
	var errs []error
	do := func(stops []reapStop) {
		for _, s := range stops {
			fmt.Fprintf(os.Stderr, "emu reap: %s %s; stopping it\n", s.Name, s.Reason)
			errs = append(errs, stop(s.Name))
		}
	}
	do(deadlineStops(cs, now))
	var rest []sessionContainer
	for _, c := range cs {
		if !c.Deadline.passed(now) {
			rest = append(rest, c)
		}
	}
	if !needsDisk(rest) {
		return errs
	}
	free, err := measure()
	if err != nil {
		errs = append(errs, sys.Errorf("cannot measure free space on Docker's disk: %v", err))
	}
	do(floorStops(rest, now, free, err))
	return errs
}

// dockerStopTimeout bounds `docker stop -t 10` and `docker rm -f`; dockerKillTimeout bounds `docker kill`. A daemon
// that does not answer must not hold a stop or the next tick of the floor loop.
const (
	dockerStopTimeout = 30 * time.Second
	dockerKillTimeout = 10 * time.Second
)

// dockerQuietWithin runs docker discarding its output, giving up after timeout.
func dockerQuietWithin(timeout time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return dockercli.DockerContext(ctx, args...).Run()
}

// stopContainer stops name, removing it by force if the stop fails.
func stopContainer(name string) error {
	if dockerQuietWithin(dockerStopTimeout, "stop", "-t", "10", name) == nil || dockerQuietWithin(dockerStopTimeout, "rm", "-f", name) == nil {
		return nil
	}
	return sys.Errorf("cannot stop container %s", name)
}

// reapStopContainer is how a reap run ends a session: stop it, then remove it. The session container has no --rm,
// and the run that would remove it (emu run, or its watcher) is gone or it would have stopped the session itself, so
// a container left stopped would hold the workspace and HOME volumes and the session's network for good.
func reapStopContainer(name string) error {
	return reapStopWith(dockerQuietWithin, name)
}

// reapStopWith is reapStopContainer over run, which runs docker with a timeout. The stop's own failure does not matter
// when the removal succeeds, and the removal is forced, so a container that is already gone is not an error.
func reapStopWith(run func(time.Duration, ...string) error, name string) error {
	_ = run(dockerStopTimeout, "stop", "-t", "10", name)
	if run(dockerStopTimeout, "rm", "-f", name) == nil {
		return nil
	}
	return sys.Errorf("cannot stop container %s", name)
}

// killContainer kills name at once: the disk-floor response, which cannot wait out a stop's grace period.
func killContainer(name string) error { return dockerQuietWithin(dockerKillTimeout, "kill", name) }

// floorGuard enforces a session's --min-free floor one tick at a time, for emu run and for emu watch after emu run
// is gone. The first reading below the floor is reported and recorded in breached; from then on each tick calls
// kill until one succeeds: a kill that fails while the VM flushes a big write is retried, not dropped.
type floorGuard struct {
	watch    sys.FloorWatch
	cname    string
	kill     func() error
	say      func(reason, cname string) // reports the breach; emu run's lands on the session's terminal
	breached bool                       // a reading went below the floor
	killed   bool                       // a kill succeeded
}

func newFloorGuard(disk sys.DiskProbe, floor sys.Size, cname string, kill func() error) *floorGuard {
	say := func(reason, cname string) { sys.Interject(sys.ErrorLine, "%s; killing %s", reason, cname) }
	return &floorGuard{watch: sys.FloorWatch{Probe: disk, Floor: floor}, cname: cname, kill: kill, say: say}
}

// done reports whether the guard has nothing left to do: the session has no floor, or the kill landed.
func (g *floorGuard) done() bool { return g.watch.Floor <= 0 || g.killed }

// tick takes one reading, or, after a breach, tries the kill again.
func (g *floorGuard) tick() {
	if g.done() {
		return
	}
	if !g.breached {
		free, low := g.watch.Low()
		if !low {
			return
		}
		g.breached = true
		g.say(g.watch.Reason(free), g.cname)
	}
	g.killed = g.kill() == nil
}

// unreachableNote is the one log line for a reap that cannot reach Docker when a daemon was expected: the environment
// names one (DOCKER_HOST, DOCKER_CONTEXT). "" when it did not, which is the default daemon not running. It matters on a
// Linux host only: a cron job or systemd timer that lacks the owner's variables looks at the default daemon.
func unreachableNote(getenv func(string) string, err error) string {
	for _, k := range []string{"DOCKER_HOST", "DOCKER_CONTEXT"} {
		if v := getenv(k); v != "" {
			return fmt.Sprintf("emu reap: warning: no session is checked: Docker (%s=%s) is not reachable: %v", k, v, err)
		}
	}
	return ""
}
