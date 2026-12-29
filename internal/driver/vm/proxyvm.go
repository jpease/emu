package vm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// The proxy VM (DECISIONS D-460 to D-467, docs/design/vm-driver.md section 13): one long-lived Linux VM per emu
// instance that holds only emu's proxy services for both VM routes' sessions (D-511): two Squids (D-755) and the Go
// module proxy (the proxy's compose project, run in the guest's Docker from images loaded into it), and each session's
// key forwarder and MCP gateway (sidecar containers, proxyvm_sidecar.go). A session VM reaches it only through the
// host: its tunnel's -R forwards end on owner-only Unix sockets on the host, which the proxy VM's relay (one ssh with
// -L forwards) carries on to the guest's loopback ports. The container route keeps the Docker stack.
//
// No session owns it. A detached process of its own, `emu vm proxy serve` (the supervisor), boots it, sets it up,
// keeps the relay and the host's DNS answers for it, restarts it when it stops while sessions use it, and stops it once
// no session has used it for proxyVMIdle. A session holds a shared lock on the instance's use lock for its process's
// life (useProxyVM), starts the supervisor when none runs (ensure) and waits until it is ready; the supervisor takes
// the lock exclusively to decide that nobody uses it. A new start (ensureCurrent) replaces a proxy VM whose allowlist
// the policy no longer renders, under the start lock.

// The proxy VM's size, lifetime and waits.
const (
	proxyVMCPUs  = 2
	proxyVMMemGB = 2
	// proxyVMLife is emu-vm's deadline for one boot: a proxy VM in use past it is booted again (a crash, as far as the
	// supervisor can tell), so no boot runs for ever.
	proxyVMLife = 24 * time.Hour
	// proxyVMIdle is how long the proxy VM runs without a session using it before the supervisor stops it.
	proxyVMIdle = 10 * time.Minute
	// proxyVMReadyWait bounds a session's wait for the proxy VM: a boot, an image load into a new proxy VM, the
	// compose start and its health checks.
	proxyVMReadyWait = 5 * time.Minute
	// proxyVMPoll is the supervisor's and the waiters' polling interval.
	proxyVMPoll = time.Second
	// proxyVMRetries is how many failed boots in a row the supervisor tries while sessions use it before it gives up.
	proxyVMRetries = 3
)

// proxyVM is the instance's proxy VM as the Linux VM driver sees it: a Linux VM cloned from the Linux golden.
type proxyVM struct{ d *Driver }

// proxyVM is the instance's proxy VM, which both VM routes' sessions use (D-511): seen through d with the Linux
// platform, whose golden, keys and checks it boots with, whichever route d runs.
func (d *Driver) proxyVM() proxyVM {
	if d.plat.linux {
		return proxyVM{d: d}
	}
	l := *d
	l.plat = &linux
	return proxyVM{d: &l}
}

// dir is the instance's proxy VM state directory: the supervisor's run lock, the sessions' use lock, the state the
// supervisor publishes and its log.
func (p proxyVM) dir() string       { return filepath.Join(p.d.c.StateDir, "vm", "proxy") }
func (p proxyVM) runLock() string   { return filepath.Join(p.dir(), "run.lock") }
func (p proxyVM) useLock() string   { return filepath.Join(p.dir(), "use.lock") }
func (p proxyVM) startLock() string { return filepath.Join(p.dir(), "start.lock") }
func (p proxyVM) stateFile() string { return filepath.Join(p.dir(), "state.json") }

// downFile marks that emu down stopped the proxy VM (D-467): no supervisor serves and no running session starts one
// until a new start (start) removes it. It is a file of its own: a stopping supervisor rewrites the state.
func (p proxyVM) downFile() string { return filepath.Join(p.dir(), "down") }
func (p proxyVM) isDown() bool     { return exists(p.downFile()) }
func (p proxyVM) setDown() error   { return config.WriteAtomic(p.downFile(), nil, 0o600) }

func (p proxyVM) clearDown() error {
	if err := os.Remove(p.downFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
func (p proxyVM) logFile() string { return filepath.Join(p.dir(), "serve.log") }
func (p proxyVM) sockDir() string { return filepath.Join(p.d.c.TmpDir, "proxyvm") }
func (p proxyVM) sock(port int) string {
	return filepath.Join(p.sockDir(), "l-"+strconv.Itoa(port)+".sock")
}

// sshSock is the proxy VM's ssh socket, through which every emu process of the instance reaches its admin.
func (p proxyVM) sshSock() string { return filepath.Join(p.sockDir(), sshSocketName) }

// checkSSH refuses a ready proxy VM without its ssh socket: one an emu from before D-565 booted, with a network device,
// which this emu does not reach. Its supervisor stops it as any other.
func (p proxyVM) checkSSH() error {
	if exists(p.sshSock()) {
		return nil
	}
	return sys.Refuse("the running proxy VM is from an older emu", "emu vm proxy stop")
}

// bundle is the instance's proxy VM bundle in vm_dir: kept between boots (the Go module cache lives on its disk) and
// made again from the newest Linux golden when that or a service image changes (proxyvm_images.go).
func (p proxyVM) bundle(vmDir string) string {
	return filepath.Join(vmDir, proxyBundlesDir, instance.Object("proxy")+".bundle")
}

// proxyBundlesDir is vm_dir's directory of the instances' proxy VM bundles.
const proxyBundlesDir = "linux-proxy"

// proxyState is what the supervisor publishes in state.json for the sessions and emu vm doctor.
type proxyState struct {
	PID int `json:"pid"` // the supervisor's
	// Start is when that process started, which tells it from a later one with its pid; 0 from an emu before #361.
	Start sys.ProcStart `json:"start,omitempty"`

	Boot  int       `json:"boot"`            // the supervisor's boots: a sidecar started in an earlier one is gone
	Ready bool      `json:"ready"`           // the relay and the services answer
	Slot  int       `json:"slot"`            // the proxy VM slot it holds, while ready
	Error string    `json:"error,omitempty"` // why the last boot failed
	Ended string    `json:"ended,omitempty"` // why the last boot that was ready ended: proxyStopped, proxyIdle, proxyCrashed
	Since time.Time `json:"since"`           // when the state was written

	// Digest is proxy.FilesDigest of the files the boot's Squid was set up from (policy.ProxyFiles), while ready.
	Digest string `json:"digest,omitempty"`
}

// bootKey names the boot st describes among every supervisor's: a sidecar started in another one is gone.
func (st proxyState) bootKey() string { return strconv.Itoa(st.PID) + "/" + strconv.Itoa(st.Boot) }

// readState reads state.json; a missing file is the zero state.
func (p proxyVM) readState() (proxyState, error) {
	var st proxyState
	b, err := os.ReadFile(p.stateFile())
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s: %w", p.stateFile(), err)
	}
	return st, nil
}

// writeState publishes st as this process's, the supervisor's.
func (p proxyVM) writeState(st proxyState) error {
	st.PID = os.Getpid()
	var err error
	if st.Start, _, err = sys.StartOf(st.PID); err != nil {
		return err
	}
	return p.putState(st)
}

// putState writes st, naming the process it already names.
func (p proxyVM) putState(st proxyState) error {
	st.Since = time.Now()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return config.WriteAtomic(p.stateFile(), append(b, '\n'), 0o600)
}

// running reports whether a supervisor holds the run lock. It creates nothing: an instance that never ran a proxy
// VM (the container route's) has no run lock, and none runs.
func (p proxyVM) running() (bool, error) {
	f, err := os.OpenFile(p.runLock(), os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// status is the supervisor's published state, and whether it runs: a state without a running supervisor is stale.
func (p proxyVM) status() (proxyState, bool, error) {
	up, err := p.running()
	if err != nil {
		return proxyState{}, false, err
	}
	st, err := p.readState()
	if err != nil {
		return st, up, err
	}
	if !up {
		st.Ready = false
	}
	return st, up, nil
}

// useHold is this process's shared hold on the use lock: taken once, by the first session or verify run of the process
// that needs the proxy VM, and kept until the process exits, so the supervisor never stops the proxy VM under it.
var useHold struct {
	sync.Mutex
	f *os.File
}

// releaseUse drops this process's hold on the use lock, if it has one.
func releaseUse() {
	useHold.Lock()
	defer useHold.Unlock()
	if useHold.f != nil {
		_ = useHold.f.Close()
		useHold.f = nil
	}
}

// use takes the shared hold on the use lock unless this process has it, waiting while a supervisor holds it
// exclusively: it is stopping an idle proxy VM, and exits once it has.
func (p proxyVM) use(ctx context.Context) error {
	useHold.Lock()
	defer useHold.Unlock()
	if useHold.f != nil {
		return nil
	}
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p.useLock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	said := false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if err == nil {
			useHold.f = f
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return fmt.Errorf("lock %s: %w", p.useLock(), err)
		}
		if !said {
			sys.Info("the proxy VM is stopping after its idle time; waiting to start it again")
			said = true
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return ctx.Err()
		case <-p.d.fx.clk.after(proxyVMPoll):
		}
	}
}

// used reports whether a process other than this one holds the use lock; with hold set, an unused lock stays held
// exclusively by the returned file (the caller closes it), so no session can start using the proxy VM meanwhile.
func (p proxyVM) used(hold bool) (bool, *os.File, error) {
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return false, nil, err
	}
	f, err := os.OpenFile(p.useLock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false, nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK):
		_ = f.Close()
		return true, nil, nil
	case err != nil:
		_ = f.Close()
		return false, nil, fmt.Errorf("lock %s: %w", p.useLock(), err)
	case hold:
		return false, f, nil
	}
	_ = f.Close()
	return false, nil, nil
}

// start is ensure for a new start of the proxy VM (a session, verify run, build, provisioning or emu up): it ends emu
// down's stop first.
func (p proxyVM) start(ctx context.Context) error {
	if err := p.clearDown(); err != nil {
		return err
	}
	_, err := p.ensure(ctx)
	return err
}

// proxyVMStale is how many answers in a row ensureCurrent and replaceUnused take before they act: boots with another
// allowlist before the error, and busy answers of the use lock before the refusal (the supervisor takes that lock for
// an instant every second).
const proxyVMStale = 3

// policyDigest is the digest of the files a boot would set Squid up from now.
func (p proxyVM) policyDigest() (string, error) {
	files, err := policy.ProxyFiles(p.d.c)
	if err != nil {
		return "", err
	}
	return proxy.FilesDigest(files), nil
}

// ensureCurrent is start for a new session, verify run, build, provisioning or emu up: the proxy VM it returns serves
// the allowlist the current policy renders. One that does not is replaced when no other process uses it, else the
// start is refused. It releases this process's use hold to replace one, so it runs only before the process's session
// starts, never for a running session's restarts (ensure). The start lock makes simultaneous starts take turns: each
// would otherwise see the other as a user.
func (p proxyVM) ensureCurrent(ctx context.Context) (proxyState, error) {
	lock, err := p.takeStartLock(ctx)
	if err != nil {
		return proxyState{}, err
	}
	defer func() { _ = lock.Close() }()
	for range proxyVMStale {
		if err := p.start(ctx); err != nil {
			return proxyState{}, err
		}
		st, _, err := p.status()
		if err != nil {
			return st, err
		}
		want, err := p.policyDigest()
		if err != nil {
			return st, err
		}
		// A boot without a digest (an older emu's) differs.
		if st.Ready && st.Digest == want {
			return st, nil
		}
		if err := p.replaceUnused(ctx); err != nil {
			return st, err
		}
	}
	return proxyState{}, sys.Errorf("the proxy VM's allowlist is still stale after %d restarts (log: %s)",
		proxyVMStale, p.logFile())
}

// takeStartLock holds the instance's start lock exclusively until the caller closes it, waiting until ctx ends.
func (p proxyVM) takeStartLock(ctx context.Context) (*os.File, error) {
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return nil, err
	}
	for {
		f, ok, err := slotfile.TryLock(p.startLock())
		if err != nil || ok {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.d.fx.clk.after(proxyVMPoll):
		}
	}
}

// replaceUnused stops the proxy VM when no other process uses it, holding the use lock exclusively meanwhile, so that
// none starts to. It returns nil once stopped, or when the proxy VM is no longer ready, and refuses while another
// process uses it.
func (p proxyVM) replaceUnused(ctx context.Context) error {
	releaseUse() // used sees this process's own hold as another user's
	for busy := 1; ; busy++ {
		used, hold, err := p.used(true)
		if err != nil {
			return err
		}
		if !used {
			defer func() { _ = hold.Close() }()
			sys.Info("the allowlist changed; restarting the proxy VM")
			_, err := p.stop(ctx, 3*time.Minute, false)
			return err
		}
		st, _, err := p.status()
		if err != nil || !st.Ready {
			return err
		}
		if busy >= proxyVMStale {
			return sys.Refuse("the proxy VM has an older allowlist and another emu process is using it\n  emu reload restarts it and cuts open connections",
				"emu reload")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.d.fx.clk.after(proxyVMPoll):
		}
	}
}

// ensure makes the proxy VM ready for this process's sessions: it takes the use hold, starts the supervisor when none
// runs and waits until it publishes a ready state, at most proxyVMReadyWait. A supervisor that gave up (it exited
// with an error in its state) is started once more before the error is the caller's. After emu down it refuses instead of
// starting one: a running session's restarts must not undo that.
func (p proxyVM) ensure(ctx context.Context) (proxyState, error) {
	if err := p.use(ctx); err != nil {
		return proxyState{}, err
	}
	clk := p.d.fx.clk
	deadline := clk.now().Add(proxyVMReadyWait)
	var spawned int
	var spawnedAt time.Time
	said := false
	for {
		st, up, err := p.status()
		if err != nil {
			return st, err
		}
		switch {
		case up && st.Ready:
			return st, p.checkSSH()
		case !up && (spawned == 0 || clk.now().Sub(spawnedAt) > 10*time.Second):
			if err := p.respawn(st, spawned); err != nil {
				return st, err
			}
			spawned, spawnedAt = spawned+1, clk.now()
		}
		if !said {
			sys.Info("starting the proxy VM")
			said = true
		}
		if clk.now().After(deadline) {
			return st, sys.Errorf("the proxy VM was not ready within %s: %s", proxyVMReadyWait, p.whyNotStarted(st))
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-clk.after(proxyVMPoll):
		}
	}
}

// respawn starts the supervisor for ensure, which has started spawned of them and finds st with none running, unless emu
// down stopped the proxy VM or two were not enough.
func (p proxyVM) respawn(st proxyState, spawned int) error {
	switch {
	case p.isDown():
		return sys.Refuse("emu down stopped the proxy VM", "emu up")
	case spawned >= 2:
		return sys.Errorf("the proxy VM did not start: %s", p.whyNotStarted(st))
	}
	return p.spawn()
}

// whyNotStarted says why the proxy VM st describes is not ready: the supervisor's recorded failure, with its log; or,
// when no supervisor ever wrote the state (it never ran, or died before its first line), that, and whether it left a
// log.
func (p proxyVM) whyNotStarted(st proxyState) string {
	switch {
	case st.Error != "" || st.PID != 0:
		return orUnknown(st.Error) + " (its log: " + p.logFile() + ")"
	case exists(p.logFile()):
		return "its supervisor never wrote " + p.stateFile() + "; its log: " + p.logFile()
	}
	return "its supervisor never started: no " + p.stateFile() + " and no log " +
		p.logFile()
}

func orUnknown(s string) string {
	if s == "" {
		return "no reason recorded"
	}
	return s
}

// spawnProxyVM starts the supervisor; the tests replace it with one in their own process.
var spawnProxyVM = func(p proxyVM) error {
	rotateLog(p.logFile(), proxyLogMax)
	_, err := sys.Detached{Exe: filepath.Join(p.d.c.ExeDir, "emu"), Args: []string{"vm", "proxy", "serve"}, Log: p.logFile()}.Start()
	return err
}

// proxyLogMax bounds the supervisor's log: a start finds it above this and makes it serve.log.1, replacing the older
// one, as emu-vm rotates a Linux console (D-382). Each start appends a few lines, and a failure a few more.
const proxyLogMax = 1 << 20

// rotateLog renames the file at path to path.1 when it is larger than limit. A file that cannot be looked at stays.
func rotateLog(path string, limit int64) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > limit {
		_ = os.Rename(path, path+".1")
	}
}

func (p proxyVM) spawn() error {
	if err := spawnProxyVM(p); err != nil {
		return fmt.Errorf("starting the proxy VM's supervisor (emu vm proxy serve): %w", err)
	}
	return nil
}

// stop asks the running supervisor to stop the proxy VM (SIGTERM) and waits up to limit for that process to exit,
// whoever holds the run lock by then. A supervisor that does not run is nothing to stop. With down (emu down) it is
// marked first (setDown), so no running session's watch starts another. An instance without a proxy VM directory never
// ran one: nothing is written.
func (p proxyVM) stop(ctx context.Context, limit time.Duration, down bool) (ran bool, err error) {
	if !exists(p.dir()) {
		return false, nil
	}
	if down {
		if err := p.setDown(); err != nil {
			return false, err
		}
	}
	deadline := p.d.fx.clk.now().Add(limit)
	pid, start, err := p.supervisor(ctx, deadline)
	if err != nil || pid == 0 {
		return false, err
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, fmt.Errorf("signal the proxy VM's supervisor (pid %d): %w", pid, err)
	}
	gone := func() (bool, error) {
		if up, err := p.running(); err != nil || !up {
			return true, err
		}
		now, ok, err := sys.StartOf(pid)
		return !ok || now != start, err
	}
	late := sys.Errorf("the proxy VM's supervisor (pid %d) did not stop within %s", pid, limit)
	return true, p.poll(ctx, deadline, late, gone)
}

// supervisor is the running supervisor's process and when it started; pid 0 when none runs. A supervisor that holds the
// run lock and has not written its state yet leaves the state naming an earlier one, or none, so it looks again until
// deadline. The earlier one's pid may belong to another process by now, which its recorded start time tells apart.
func (p proxyVM) supervisor(ctx context.Context, deadline time.Time) (pid int, start sys.ProcStart, err error) {
	late := sys.Errorf("the proxy VM's supervisor runs but its state names no process (%s)", p.stateFile())
	err = p.poll(ctx, deadline, late, func() (bool, error) {
		st, up, err := p.status()
		if err != nil || !up || st.PID <= 0 {
			return !up, err
		}
		s, ok, err := sys.StartOf(st.PID)
		if ok = ok && (st.Start == 0 || s == st.Start); ok {
			pid, start = st.PID, s
		}
		return ok, err
	})
	return pid, start, err
}

// poll calls done every proxyVMPoll until it says so or fails, and returns late once deadline has passed.
func (p proxyVM) poll(ctx context.Context, deadline time.Time, late error, done func() (bool, error)) error {
	for {
		if ok, err := done(); ok || err != nil {
			return err
		}
		if p.d.fx.clk.now().After(deadline) {
			return late
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.d.fx.clk.after(proxyVMPoll):
		}
	}
}

// proxyRespawnAfter is how long a running session's watch leaves a supervisor that gave up (its state holds the error)
// before it starts one again.
const proxyRespawnAfter = 10 * time.Minute

// respawnable reports whether a running session's watch may start a supervisor for st, the state of none running: not
// after emu down (down), and only proxyRespawnAfter after one gave up.
func (st proxyState) respawnable(down bool, now time.Time) bool {
	return !down && (st.Error == "" || now.Sub(st.Since) >= proxyRespawnAfter)
}

// ServeProxyVM is `emu vm proxy serve`: the supervisor of the instance's proxy VM, which emu run starts detached. It
// returns at once when another supervisor runs. idle 0 is proxyVMIdle.
func ServeProxyVM(c *config.Config, idle time.Duration) error {
	if err := hostSupport(true); err != nil {
		return err
	}
	if err := raiseFileLimit(); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	return NewLinux(c).proxyVM().serve(ctx, idle)
}

// relayFileLimit is the open file limit of the supervisor and its children: macOS's highest for a process (OPEN_MAX).
const relayFileLimit = 10240

// raiseFileLimit sets this process's soft limit of open files to relayFileLimit, or the hard limit when that is less,
// for its children too. The relay's ssh holds a socket for each of proxy.VMRelayPorts and one for each connection of
// every session, and macOS starts a process with a soft limit of 256. Go raises only its own process's (D-758).
func raiseFileLimit() error {
	var l syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &l); err != nil {
		return fmt.Errorf("read the open file limit: %w", err)
	}
	l.Cur = min(l.Max, relayFileLimit)
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &l); err != nil {
		return fmt.Errorf("raise the open file limit: %w", err)
	}
	return nil
}

// ProxyVMDigest is the digest of the files the instance's proxy VM serves; up only for a running, ready one.
func ProxyVMDigest(c *config.Config) (digest string, up bool) {
	st, running, err := NewLinux(c).proxyVM().status()
	if err != nil || !running || !st.Ready {
		return "", false
	}
	return st.Digest, true
}

// StartProxyVM is emu up on macOS (D-512): the instance's proxy VM, checked as a session checks it (proxyVMSetUp),
// started and ready. The supervisor stops it once no session has used it for its idle time.
func StartProxyVM(ctx context.Context, c *config.Config) error {
	d := NewLinux(c)
	vmDir, err := d.vmDir()
	if err != nil {
		return err
	}
	if err := d.proxyVMSetUp(ctx, vmDir); err != nil {
		return err
	}
	_, err = d.proxyVM().ensureCurrent(ctx)
	return err
}

// StopProxyVM stops the instance's proxy VM: its supervisor shuts it down and exits. With down (emu down) running
// sessions' watches do not start it again. It reports whether one ran.
func StopProxyVM(c *config.Config, down bool) (bool, error) {
	return NewLinux(c).proxyVM().stop(context.Background(), 3*time.Minute, down)
}

// serve is the supervisor: it holds the run lock for its life and boots the proxy VM until it is stopped (ctx), has
// been idle for idle, failed proxyVMRetries boots in a row, or stopped by itself proxyVMCrashes times within
// proxyVMCrashWindow; a VM that stops by itself while sessions use it is booted again. Why it gave up stays in its state.
func (p proxyVM) serve(ctx context.Context, idle time.Duration) error {
	if idle <= 0 {
		idle = proxyVMIdle
	}
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return err
	}
	lock, free, err := slotfile.TryLock(p.runLock())
	if err != nil || !free {
		return err
	}
	defer func() { _ = lock.Close() }()
	if p.isDown() { // spawned by a session's watch just before emu down
		return nil
	}
	defer p.clearRun()
	sys.Info("proxy VM supervisor %d for %s", os.Getpid(), instanceLabel())
	sv := &supervision{p: p, idle: idle}
	defer sv.release()
	for n := 1; ; n++ {
		again, err := sv.run(ctx, n)
		if !again {
			return err
		}
	}
}

// The supervisor's limits on boots that fail or end by themselves.
const (
	proxyVMCrashes     = 3 // ready boots that end by themselves within proxyVMCrashWindow before it gives up
	proxyVMCrashWindow = 30 * time.Minute
)

// supervision is serve's state between boots: the failed boots in a row, when the ready ones crashed, and the use lock
// an idle stop holds until the supervisor exits.
type supervision struct {
	p        proxyVM
	idle     time.Duration
	failures int
	crashes  []time.Time
	hold     *os.File
}

func (sv *supervision) release() {
	if sv.hold != nil {
		_ = sv.hold.Close()
	}
}

// run is boot n and its life; again says whether serve boots once more, err why it does not.
func (sv *supervision) run(ctx context.Context, n int) (again bool, err error) {
	p := sv.p
	// Not ready until this boot says so: a state an earlier supervisor left (killed) must not pass for this one's.
	if err := p.writeState(proxyState{Boot: n}); err != nil {
		return false, err
	}
	b, err := p.boot(ctx, n)
	if err != nil {
		return sv.failed(ctx, n, b, err)
	}
	sv.failures = 0
	sys.Info("proxy VM ready (boot %d)", n)
	why, hold := p.watch(ctx, b, sv.idle)
	_ = p.writeState(proxyState{Boot: n, Ended: why})
	b.stop(context.WithoutCancel(ctx), why)
	sv.hold = hold // held until the supervisor exits: sessions that come wait for that
	if why != proxyCrashed {
		return false, nil
	}
	if busy, _, err := p.used(false); err != nil || !busy {
		return false, err
	}
	now := p.d.fx.clk.now()
	sv.crashes = append(slices.DeleteFunc(sv.crashes, func(t time.Time) bool { return now.Sub(t) > proxyVMCrashWindow }), now)
	if len(sv.crashes) >= proxyVMCrashes {
		err := sys.Errorf("gave up: the proxy VM stopped %d times within %s\n  console: %s",
			len(sv.crashes), proxyVMCrashWindow, filepath.Join(b.bundle, linuxConsole))
		_ = p.writeState(proxyState{Boot: n, Error: err.Error()})
		return false, err
	}
	sys.Info("the proxy VM stopped; booting it again")
	return true, nil
}

// failed handles a boot that failed: its state says why, and the supervisor tries again after a pause while sessions
// use the proxy VM, up to proxyVMRetries boots in a row.
func (sv *supervision) failed(ctx context.Context, n int, b *proxyBoot, err error) (bool, error) {
	p := sv.p
	_ = p.writeState(proxyState{Boot: n, Error: err.Error()})
	sys.Say(sys.Stderr(), sys.ErrorLine, "the proxy VM's boot %d failed: %v", n, err)
	b.stop(context.WithoutCancel(ctx), "")
	if ctx.Err() != nil {
		return false, nil
	}
	sv.failures++
	busy, _, uerr := p.used(false)
	if sv.failures >= proxyVMRetries || uerr != nil || !busy {
		return false, errors.Join(err, uerr)
	}
	select {
	case <-ctx.Done():
		return false, nil
	case <-p.d.fx.clk.after(time.Duration(sv.failures) * 5 * time.Second):
	}
	return true, nil
}

// The reasons watch returns.
const (
	proxyStopped = "stopped"
	proxyIdle    = "idle"
	proxyCrashed = "the proxy VM stopped by itself"
)

// watch waits until the boot ends: ctx is done (emu down, emu vm proxy stop), the VM stops (proxyCrashed), a Squid
// stops answering through the relay (proxyHealth: the VM is stopped, proxyCrashed), or nobody has used it for idle,
// which it returns with the use lock held exclusively. A relay whose ssh exits is started again. The
// guest's clock is set again when it fell behind while the host slept.
func (p proxyVM) watch(ctx context.Context, b *proxyBoot, idle time.Duration) (string, *os.File) {
	clk := p.d.fx.clk
	health := proxyHealth{probe: p.squidsAnswer}
	var idleSince time.Time
	for {
		select {
		case <-ctx.Done():
			return proxyStopped, nil
		case <-b.vm.p.done():
			return proxyCrashed, nil
		case <-clk.after(proxyVMPoll):
		}
		if exited(b.relay) {
			sys.Warn("the proxy VM's relay exited (status %d); starting it again", b.relay.status())
			if err := b.startRelay(ctx); err != nil {
				sys.Warn("the proxy VM's relay: %v", err)
				b.vm.forceStop()
				return proxyCrashed, nil
			}
		}
		if err := b.clock.check(ctx); err != nil {
			sys.Warn("the proxy VM: %v", err)
		}
		if health.dead(clk.now()) {
			sys.Warn("a Squid of the proxy VM did not answer %d checks in a row; stopping the proxy VM", proxyHealthMisses)
			b.vm.forceStop()
			return proxyCrashed, nil
		}
		busy, _, err := p.used(false)
		switch {
		case err != nil || busy:
			idleSince = time.Time{}
			continue
		case idleSince.IsZero():
			idleSince = clk.now()
			continue
		case clk.now().Sub(idleSince) < idle:
			continue
		}
		busy, hold, err := p.used(true)
		if err == nil && !busy {
			sys.Info("no session has used the proxy VM for %s; stopping it", idle)
			return proxyIdle, hold
		}
		idleSince = time.Time{}
	}
}

// The supervisor's check that a ready proxy VM still serves: a guest whose kernel or disk went bad (Virtualization.
// framework has handed 4 KiB-page Linux guests zeroed kernel and page cache pages while the Mac swaps) can keep its VM
// and sshd running with Squid gone, which neither the VM's exit nor the relay's shows.
const (
	proxyHealthEvery  = 10 * time.Second // between two probes
	proxyHealthMisses = 3                // probes in a row without an answer that stop the proxy VM
)

// proxyHealth probes the Squids through the relay every proxyHealthEvery and counts the probes in a row that one or
// both did not answer.
type proxyHealth struct {
	probe  func() bool
	last   time.Time
	misses int
}

// dead probes when proxyHealthEvery has passed since the last probe and reports whether proxyHealthMisses probes in a
// row have now gone unanswered.
func (h *proxyHealth) dead(now time.Time) bool {
	if !h.last.IsZero() && now.Sub(h.last) < proxyHealthEvery {
		return false
	}
	h.last = now
	if h.probe() {
		h.misses = 0
		return false
	}
	h.misses++
	return h.misses >= proxyHealthMisses
}

// healthProbeHost is what squidAnswers CONNECTs to.
const healthProbeHost = "emu-health.invalid:443"

// squidsAnswer reports whether every Squid of the proxy VM answers through the relay.
func (p proxyVM) squidsAnswer() bool {
	return !slices.ContainsFunc(proxy.VMHealthPorts(), func(port int) bool { return !squidAnswers(p.sock(port)) })
}

// squidAnswers reports whether Squid gives a status line, within 5 s, to a CONNECT through the relay's socket sock: the
// host on no list gets 403 without a lookup (the .invalid name never resolves), so the probe needs no DNS and reaches
// nothing outside.
func squidAnswers(sock string) bool {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "CONNECT "+healthProbeHost+" HTTP/1.1\r\nHost: "+healthProbeHost+"\r\n\r\n"); err != nil {
		return false
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	return err == nil && strings.HasPrefix(line, "HTTP/")
}

// clearRun removes what a supervisor publishes, as it exits or once it is dead (emu reap): its state becomes not ready,
// still naming it, so stop never signals the reaper, and the relay's sockets go.
func (p proxyVM) clearRun() {
	st, _ := p.readState()
	st.Ready = false
	_ = p.putState(st)
	_ = os.RemoveAll(p.sockDir())
}

// instanceLabel names the instance in messages and slot holders.
func instanceLabel() string {
	if n := instance.Name(); n != "" {
		return "instance " + n
	}
	return "the default instance"
}
