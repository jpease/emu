package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// WatchOptions is what emu run hands the watcher it starts: `emu watch`, a detached process that takes over the
// session's deadline and disk floor if emu run dies. watchArgs is its command line.
type WatchOptions struct {
	PID      int           // emu run's pid
	PIDStart sys.ProcStart // emu run's start time: sys.StartOf(os.Getpid()), read by emu run itself
	Session  SessionID
	Deadline Deadline
	MinFree  sys.Size // 0: no floor
}

// The flags of `emu watch`, every one but watchAwake required, in the order watchArgs writes them.
const (
	watchPID      = "--pid"
	watchPIDStart = "--pid-start"
	watchSession  = "--session"
	watchDeadline = "--deadline"
	watchMinFree  = "--min-free"
	watchAwake    = "--awake-deadline" // only for a deadline that has one (Deadline.Boot)
)

var watchFlags = []string{watchPID, watchPIDStart, watchSession, watchDeadline, watchMinFree}

// watchArgs is the command line, after the emu binary, of the watcher for o.
func watchArgs(o WatchOptions) []string {
	a := []string{"watch", watchPID, strconv.Itoa(o.PID), watchPIDStart, strconv.FormatInt(int64(o.PIDStart), 10),
		watchSession, o.Session.String(), watchDeadline, o.Deadline.String(), watchMinFree, strconv.FormatInt(int64(o.MinFree), 10)}
	if o.Deadline.Boot != "" {
		a = append(a, watchAwake, o.Deadline.awakeValue())
	}
	return a
}

// sessionName matches what newSessionID builds: emu-<tool>-<slug>-<pid>.
var sessionName = regexp.MustCompile(`^emu-[` + repo.SlugClass + `]+$`)

// ParseWatch parses the arguments of `emu watch`, as watchArgs writes them.
func ParseWatch(args []string) (WatchOptions, error) {
	vals := map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case sys.IsHelp(a):
			return WatchOptions{}, sys.UsageError{Help: true}
		case (a == watchAwake || slices.Contains(watchFlags, a)) && i+1 == len(args):
			return WatchOptions{}, sys.UsageError{Msg: a + " needs a value"}
		case a == watchAwake || slices.Contains(watchFlags, a):
			if _, dup := vals[a]; dup {
				return WatchOptions{}, sys.UsageError{Msg: a + " given twice"}
			}
			vals[a] = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			return WatchOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			return WatchOptions{}, sys.UsageError{Msg: "unexpected argument: " + a}
		}
	}
	for _, f := range watchFlags {
		if _, ok := vals[f]; !ok {
			return WatchOptions{}, sys.UsageError{Msg: "missing " + f}
		}
	}
	return watchValues(vals)
}

// watchValues converts the flag values ParseWatch collected.
func watchValues(vals map[string]string) (WatchOptions, error) {
	bad := func(f string) error { return sys.UsageError{Msg: fmt.Sprintf("bad %s: %q", f, vals[f])} }
	var o WatchOptions
	pid, err := strconv.ParseInt(vals[watchPID], 10, 32)
	if !sys.Digits.MatchString(vals[watchPID]) || err != nil || pid == 0 {
		return o, bad(watchPID)
	}
	start, err := strconv.ParseInt(vals[watchPIDStart], 10, 64)
	if !sys.Digits.MatchString(vals[watchPIDStart]) || err != nil || start == 0 {
		return o, bad(watchPIDStart)
	}
	if !sessionName.MatchString(vals[watchSession]) {
		return o, bad(watchSession)
	}
	d, err := parseDeadline(vals[watchDeadline])
	if err != nil {
		return o, bad(watchDeadline)
	}
	if d, err = d.withAwake(vals[watchAwake]); err != nil {
		return o, bad(watchAwake)
	}
	floor, err := strconv.ParseInt(vals[watchMinFree], 10, 64)
	if !sys.Digits.MatchString(vals[watchMinFree]) || err != nil {
		return o, bad(watchMinFree)
	}
	return WatchOptions{PID: int(pid), PIDStart: sys.ProcStart(start), Session: SessionID{s: vals[watchSession]},
		Deadline: d, MinFree: sys.Size(floor)}, nil
}

// watchPsFormat makes `docker ps` print "<name>\t<state>" per container.
const watchPsFormat = "{{.Names}}\t{{.State}}"

// sessionView is what `docker ps -a` shows of a session: its container's state ("" when there is none) and the
// other containers carrying its label, its sidecars.
type sessionView struct {
	state    string
	sidecars []string
}

// parseSessionView parses `docker ps -a --filter label=emu.session=<id> --format watchPsFormat`.
func parseSessionView(out string, id SessionID) (sessionView, error) {
	var v sessionView
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		name, state, ok := strings.Cut(l, "\t")
		if !ok || name == "" || state == "" {
			return sessionView{}, sys.Errorf("unexpected docker ps line: %q", sys.Sanitize(l))
		}
		if name == id.String() {
			v.state = state
		} else {
			v.sidecars = append(v.sidecars, name)
		}
	}
	return v, nil
}

// present reports whether the session container exists and has not ended: created, running, paused, restarting
// or being removed.
func (v sessionView) present() bool { return v.state != "" && v.state != "exited" && v.state != "dead" }

// watchHost is what the watcher reads and does: Docker, the disk and the clock. Tests substitute fakes.
type watchHost struct {
	now       func() time.Time
	newTicks  func() (ticks <-chan time.Time, stop func()) // a one-second ticker, made only once the watcher takes over
	ps        func(id SessionID) (string, error)
	disk      sys.DiskProbe
	stop      func(name string) error // stop, then rm -f if that fails: stopContainer
	kill      func(name string) error
	remove    func(name string) error // rm -f
	removeNet func(name string) error // succeeds when the network is already gone
}

// procHost reads emu run's process: its start time and its exit.
type procHost struct {
	start      func(pid int) (sys.ProcStart, bool, error)
	notifyExit func(pid int, stop <-chan struct{}) (<-chan error, error)
}

// startGrace is how long after taking over the watcher waits for a session container it has never seen: emu run's
// docker client, which outlives it, can still be creating it.
const startGrace = time.Minute

// watch checks that o.PID is still the emu run that started the session, then watches it.
func watch(o WatchOptions, p procHost, h watchHost) error {
	start, alive, err := p.start(o.PID)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	var exited <-chan error
	switch {
	case !alive: // emu run died before the check: take over at once
		gone := make(chan error, 1)
		gone <- nil
		exited = gone
	case start != o.PIDStart:
		return sys.Errorf("not watching %[2]s: pid %[1]d is not the emu run that started it",
			o.PID, o.Session)
	default:
		if exited, err = p.notifyExit(o.PID, done); err != nil {
			return err
		}
	}
	w := watcher{o: o, h: h}
	return w.run(exited)
}

// watcher is one session's watch: does nothing while emu run lives, then enforces what emu run would have.
type watcher struct {
	o       WatchOptions
	h       watchHost
	seen    bool // the session container has been seen present
	failing bool // the last docker ps failed
}

// run waits for emu run to exit, then takes over. While emu run lives the watcher starts no process and holds no
// timer: a container that ends first is emu run's to clean up, and it ends the watcher with SIGTERM right after.
// If emu run dies instead, the kqueue exit arrives and takeOver finds the container's end itself.
func (w *watcher) run(exited <-chan error) error {
	if err := w.exitErr(<-exited); err != nil {
		return err
	}
	return w.takeOver()
}

// observe reads the session from Docker. A failure is reported once per run of failures.
func (w *watcher) observe() (sessionView, bool) {
	out, err := w.h.ps(w.o.Session)
	var v sessionView
	if err == nil {
		v, err = parseSessionView(out, w.o.Session)
	}
	if err != nil {
		if !w.failing {
			fmt.Fprintf(os.Stderr, "emu watch: warning: cannot read %s from Docker: %v\n", w.o.Session, err)
		}
		w.failing = true
		return sessionView{}, false
	}
	w.failing = false
	if v.present() {
		w.seen = true
	}
	return v, true
}

func (w *watcher) exitErr(err error) error {
	if err != nil {
		return sys.Errorf("waiting for emu run (pid %d): %v", w.o.PID, err)
	}
	return nil
}

// takeOver enforces the session's deadline (stop, as emu reap does) and floor (kill, retried until it lands, as emu
// run does) once a second until the session container is gone, then removes its sidecars and network.
func (w *watcher) takeOver() error {
	name := w.o.Session.String()
	giveUp := w.h.now().Add(startGrace)
	guard := newFloorGuard(w.h.disk, w.o.MinFree, name, func() error { return w.h.kill(name) })
	guard.watch.Now = w.h.now
	guard.say = func(reason, cname string) { // the watcher's stderr is its log, not a session's terminal
		fmt.Fprintf(os.Stderr, "emu watch: warning: %s; killing %s\n", reason, cname)
	}
	ticks, stopTicks := w.h.newTicks()
	defer stopTicks()
	var stopping chan error // the deadline stop in flight, if any
	stopped, announced := false, false
	for {
		select {
		case <-ticks:
		case err := <-stopping:
			stopping, stopped = nil, err == nil
			if err != nil {
				fmt.Fprintf(os.Stderr, "emu watch: warning: %v; trying again\n", err)
			}
			continue
		}
		v, ok := w.observe()
		switch {
		case !ok, v.state == "" && !w.seen && w.h.now().Before(giveUp):
			continue
		case !v.present():
			if v.state != "" && w.h.remove(name) != nil {
				continue // retried next tick: the network cannot go while the container holds it
			}
			return w.cleanup(v.sidecars)
		}
		if !announced {
			fmt.Fprintf(os.Stderr, "emu watch: emu run (pid %d) is gone; enforcing %s's deadline and --min-free\n", w.o.PID, name)
			announced = true
		}
		if !stopped && stopping == nil && w.o.Deadline.passed(w.h.now()) {
			fmt.Fprintf(os.Stderr, "emu watch: %s passed its deadline %s; stopping it\n", name, w.o.Deadline.time().Format(time.RFC3339))
			stopping = make(chan error, 1)
			go func(c chan<- error) { c <- w.h.stop(name) }(stopping)
		}
		guard.tick()
	}
}

// cleanup removes the session's sidecars, then its networks (the key forwarder's and the MCP gateway's, which only
// some sessions have, and its own), once the session container is gone.
func (w *watcher) cleanup(sidecars []string) error {
	var errs []error
	for _, s := range sidecars {
		if w.h.remove(s) != nil {
			errs = append(errs, sys.Errorf("cannot remove %s's sidecar %s", w.o.Session, s))
		}
	}
	errs = append(errs, w.h.removeNet(w.o.Session.KeysNetwork()), w.h.removeNet(w.o.Session.MCPNetwork()))
	return errors.Join(append(errs, w.h.removeNet(w.o.Session.Network()))...)
}

// Watch is `emu watch`: it holds the session's watcher lock, checks that o.PID is the emu run that started the
// session, waits on kqueue for it to exit, and then enforces the session's deadline and floor until it ends.
func Watch(c *config.Config, o WatchOptions) error {
	release, err := lockWatch(filepath.Join(c.TmpDir, "locks"), o.Session)
	if err != nil {
		return err
	}
	defer release()
	// emu run ends a watcher it has no more use for with SIGTERM after a normal session end and its own cleanup.
	// Exit at once without cleanup; the parent's death by any other means never raises this.
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	go func() { <-term; release(); os.Exit(0) }()
	h := watchHost{
		now: time.Now,
		newTicks: func() (<-chan time.Time, func()) {
			t := time.NewTicker(time.Second)
			return t.C, t.Stop
		},
		ps: func(id SessionID) (string, error) {
			out, err := dockercli.Docker("ps", "-a", "--filter", "label="+id.label(), "--format", watchPsFormat).Output()
			return string(out), err
		},
		disk:      dockerDisk(c.Image),
		stop:      stopContainer,
		kill:      killContainer,
		remove:    func(name string) error { return dockercli.DockerQuiet(context.Background(), "rm", "-f", name) },
		removeNet: removeSessionNetIfPresent,
	}
	return watch(o, procHost{start: sys.StartOf, notifyExit: sys.NotifyExit}, h)
}

// removeSessionNetIfPresent removes a session network unless emu run already has.
func removeSessionNetIfPresent(name string) error {
	if dockercli.DockerQuiet(context.Background(), "network", "inspect", name) != nil {
		return nil
	}
	return removeSessionNet(context.Background(), name)
}

// lockWatch takes the session's watcher lock in dir without waiting, so two watchers never run for one session.
// The release removes the lock file. A watcher that opened the file just before its holder removed it would lock
// a file no other watcher can find, so the lock counts only if the path still names the file locked.
func lockWatch(dir string, id SessionID) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, id.String()+".watch")
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, sys.Errorf("another emu watch is watching %s", id)
			}
			return nil, sys.Errorf("cannot lock %s: %v", path, err)
		}
		held, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		if now, err := os.Stat(path); err == nil && os.SameFile(held, now) {
			return func() { _ = os.Remove(path); _ = f.Close() }, nil
		}
		_ = f.Close()
	}
}
