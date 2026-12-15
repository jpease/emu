package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// The proxy VM (DECISIONS D-460 to D-467, docs/design-vm-driver.md section 13): one long-lived Linux VM per emu
// instance that holds only emu's proxy services for the Linux VM route's sessions: Squid and the Go module proxy (the
// proxy's compose project, run in the guest's Docker from images loaded into it), and each session's key forwarder and
// MCP gateway (sidecar containers, proxyvm_sidecar.go). A session VM reaches it only through the host: its tunnel's
// -R forwards end on owner-only Unix sockets on the host, which the proxy VM's relay (one ssh with -L forwards) carries
// on to the guest's loopback ports. The container route and the macOS VM route keep the Docker stack (#112 moves them).
//
// No session owns it. A detached process of its own, `emu vm proxy serve` (the supervisor), boots it, sets it up,
// keeps the relay and the host's DNS answers for it, restarts it when it stops while sessions use it, and stops it once
// no session has used it for proxyVMIdle. A session holds a shared lock on the instance's use lock for its process's
// life (useProxyVM), starts the supervisor when none runs (ensure) and waits until it is ready; the supervisor takes
// the lock exclusively to decide that nobody uses it.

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

// proxyVM is the Linux VM driver's view of its instance's proxy VM.
type proxyVM struct{ d *Driver }

func (d *Driver) proxyVM() proxyVM { return proxyVM{d: d} }

// dir is the instance's proxy VM state directory: the supervisor's run lock, the sessions' use lock, the state the
// supervisor publishes and its log.
func (p proxyVM) dir() string       { return filepath.Join(p.d.c.StateDir, "vm", "proxy") }
func (p proxyVM) runLock() string   { return filepath.Join(p.dir(), "run.lock") }
func (p proxyVM) useLock() string   { return filepath.Join(p.dir(), "use.lock") }
func (p proxyVM) stateFile() string { return filepath.Join(p.dir(), "state.json") }
func (p proxyVM) logFile() string   { return filepath.Join(p.dir(), "serve.log") }
func (p proxyVM) knownFile() string { return filepath.Join(p.dir(), "known_hosts") }
func (p proxyVM) sockDir() string   { return filepath.Join(p.d.c.TmpDir, "proxyvm") }
func (p proxyVM) sock(port int) string {
	return filepath.Join(p.sockDir(), "l-"+strconv.Itoa(port)+".sock")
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
	PID   int       `json:"pid"`             // the supervisor's
	Boot  int       `json:"boot"`            // the supervisor's boots: a sidecar started in an earlier one is gone
	Ready bool      `json:"ready"`           // the relay and the services answer
	Host  string    `json:"host,omitempty"`  // the guest's address, while ready
	Slot  int       `json:"slot"`            // the proxy VM slot it holds, while ready
	Error string    `json:"error,omitempty"` // why the last boot failed
	Ended string    `json:"ended,omitempty"` // why the last boot that was ready ended: proxyStopped, proxyIdle, proxyCrashed
	Since time.Time `json:"since"`           // when the state was written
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

func (p proxyVM) writeState(st proxyState) error {
	st.PID, st.Since = os.Getpid(), time.Now()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return config.WriteAtomic(p.stateFile(), append(b, '\n'), 0o600)
}

// running reports whether a supervisor holds the run lock.
func (p proxyVM) running() (bool, error) {
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return false, err
	}
	f, free, err := tryLock(p.runLock())
	if err != nil {
		return false, err
	}
	if free {
		_ = f.Close()
	}
	return !free, nil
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

// ensure makes the proxy VM ready for this process's sessions: it takes the use hold, starts the supervisor when none
// runs and waits until it publishes a ready state, at most proxyVMReadyWait. A supervisor that gave up (it exited
// with an error in its state) is started once more before the error is the caller's.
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
			return st, nil
		case !up && (spawned == 0 || clk.now().Sub(spawnedAt) > 10*time.Second):
			if spawned >= 2 {
				return st, sys.Errorf("the proxy VM did not start: %s (its log: %s)", orUnknown(st.Error), p.logFile())
			}
			if err := p.spawn(); err != nil {
				return st, err
			}
			spawned, spawnedAt = spawned+1, clk.now()
		}
		if !said {
			sys.Info("starting the proxy VM (Squid, the Go module proxy, the key forwarders) for the Linux VM route")
			said = true
		}
		if clk.now().After(deadline) {
			return st, sys.Errorf("the proxy VM was not ready within %s: %s (its log: %s)", proxyVMReadyWait, orUnknown(st.Error), p.logFile())
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-clk.after(proxyVMPoll):
		}
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "no reason recorded"
	}
	return s
}

// spawnProxyVM starts the supervisor; the tests replace it with one in their own process.
var spawnProxyVM = func(p proxyVM) error {
	_, err := sys.Detached{Exe: filepath.Join(p.d.c.ExeDir, "emu"), Args: []string{"vm", "proxy", "serve"}, Log: p.logFile()}.Start()
	return err
}

func (p proxyVM) spawn() error {
	if err := spawnProxyVM(p); err != nil {
		return fmt.Errorf("starting the proxy VM's supervisor (emu vm proxy serve): %w", err)
	}
	return nil
}

// stop asks the running supervisor to stop the proxy VM (SIGTERM) and waits up to limit for it to exit. A supervisor
// that does not run is nothing to stop.
func (p proxyVM) stop(ctx context.Context, limit time.Duration) (bool, error) {
	st, up, err := p.status()
	if err != nil || !up {
		return false, err
	}
	if st.PID <= 0 {
		return false, sys.Errorf("the proxy VM's supervisor runs but its state names no process (%s)", p.stateFile())
	}
	if err := syscall.Kill(st.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, fmt.Errorf("signal the proxy VM's supervisor (pid %d): %w", st.PID, err)
	}
	deadline := p.d.fx.clk.now().Add(limit)
	for {
		if up, err := p.running(); err != nil || !up {
			return true, err
		}
		if p.d.fx.clk.now().After(deadline) {
			return true, sys.Errorf("the proxy VM's supervisor (pid %d) did not stop within %s", st.PID, limit)
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-p.d.fx.clk.after(proxyVMPoll):
		}
	}
}

// ServeProxyVM is `emu vm proxy serve`: the supervisor of the instance's proxy VM, which emu run starts detached. It
// returns at once when another supervisor runs. idle 0 is proxyVMIdle.
func ServeProxyVM(c *config.Config, idle time.Duration) error {
	if err := hostSupport(true); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	return NewLinux(c).proxyVM().serve(ctx, idle)
}

// StopProxyVM is the proxy VM's part of emu down: its supervisor stops it and exits. It reports whether one ran.
func StopProxyVM(c *config.Config) (bool, error) {
	return NewLinux(c).proxyVM().stop(context.Background(), 3*time.Minute)
}

// serve is the supervisor: it holds the run lock for its life and boots the proxy VM until it is stopped (ctx), has
// been idle for idle, or failed proxyVMRetries times in a row; a VM that stops by itself while sessions use it is
// booted again.
func (p proxyVM) serve(ctx context.Context, idle time.Duration) error {
	if idle <= 0 {
		idle = proxyVMIdle
	}
	if err := os.MkdirAll(p.dir(), 0o700); err != nil {
		return err
	}
	lock, free, err := tryLock(p.runLock())
	if err != nil || !free {
		return err
	}
	defer func() { _ = lock.Close() }()
	defer p.clearRun()
	sys.Info("proxy VM supervisor %d for %s", os.Getpid(), instanceLabel())
	failures := 0
	for n := 1; ; n++ {
		// Not ready until this boot says so: a state an earlier supervisor left (killed) must not pass for this one's.
		if err := p.writeState(proxyState{Boot: n}); err != nil {
			return err
		}
		b, err := p.boot(ctx, n)
		if err != nil {
			_ = p.writeState(proxyState{Boot: n, Error: err.Error()})
			sys.Info("the proxy VM's boot %d failed: %v", n, err)
			b.stop(context.WithoutCancel(ctx), "")
			if ctx.Err() != nil {
				return nil
			}
			failures++
			busy, _, uerr := p.used(false)
			if failures >= proxyVMRetries || uerr != nil || !busy {
				return errors.Join(err, uerr)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-p.d.fx.clk.after(time.Duration(failures) * 5 * time.Second):
			}
			continue
		}
		failures = 0
		_ = p.writeState(proxyState{Boot: n, Ready: true, Host: b.g.host, Slot: b.slot.n})
		sys.Info("proxy VM ready at %s (boot %d)", b.g.host, n)
		why, hold := p.watch(ctx, b, idle)
		_ = p.writeState(proxyState{Boot: n, Ended: why})
		b.stop(context.WithoutCancel(ctx), why)
		if hold != nil {
			defer func() { _ = hold.Close() }() // held until the supervisor exits: sessions that come wait for that
		}
		if why != proxyCrashed {
			return nil
		}
		if busy, _, err := p.used(false); err != nil || !busy {
			return err
		}
		sys.Info("the proxy VM stopped while sessions use it; booting it again")
	}
}

// The reasons watch returns.
const (
	proxyStopped = "stopped"
	proxyIdle    = "idle"
	proxyCrashed = "the proxy VM stopped by itself"
)

// watch waits until the boot ends: ctx is done (emu down, emu vm proxy stop), the VM stops (proxyCrashed), or nobody
// has used it for idle, which it returns with the use lock held exclusively. A relay whose ssh exits is started again.
func (p proxyVM) watch(ctx context.Context, b *proxyBoot, idle time.Duration) (string, *os.File) {
	clk := p.d.fx.clk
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
			sys.Info("the proxy VM's relay exited (status %d); starting it again", b.relay.status())
			if err := b.startRelay(ctx); err != nil {
				sys.Info("the proxy VM's relay: %v", err)
				b.vm.forceStop()
				return proxyCrashed, nil
			}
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

// clearRun removes what a supervisor publishes, as it exits: its state becomes not ready, and the relay's sockets go.
func (p proxyVM) clearRun() {
	st, _ := p.readState()
	st.Ready, st.Host = false, ""
	_ = p.writeState(st)
	_ = os.RemoveAll(p.sockDir())
}

// instanceLabel names the instance in messages and slot holders.
func instanceLabel() string {
	if n := instance.Name(); n != "" {
		return "instance " + n
	}
	return "the default instance"
}
