package vm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

func (r *rig) idle() workspace.Idle { return workspace.Idle{Slug: r.slug} }

func (r *rig) runSession(o *driver.RunOptions) (int, error) {
	return r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug})
}

// take takes a slot outside the memory cap, for a VM the test stands in for.
func (p *slotPool) take(hostState, purpose string) (slot, error) {
	s, holders, err := p.try(hostState, purpose)
	if err == nil && holders != nil {
		err = errors.New(p.busy(holders))
	}
	return s, err
}

// slotHolder is what the first macOS slot file says while the test's session holds it.
func (r *rig) slotHolder() string {
	b, _ := os.ReadFile(macSlots.path(r.c.HostStateDir, 0))
	return string(b)
}

// exportEvents are the export's guest commands, in order.
var exportEvents = []string{"ssh kill agent", "ssh status", "ssh export", "ssh cat bundle", "ssh clean", "ssh tar repo", "ssh tar home"}

// stopEvents are the stop sequence after a session: SIGTERM twice, the pf rules down with no other VM.
var stopEvents = []string{"signal emu-vm TERM", "signal emu-vm TERM", "vm-pf down"}

func TestSessionOrder(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.onClone = func() {
		if h := r.slotHolder(); !strings.Contains(h, r.slug.String()+" session, 16 GiB, pid") {
			t.Errorf("slot 0 holds %q at the clone; the slot comes first", h)
		}
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	want := slices.Concat([]string{
		"emu-vm clone --mac 02:65:6d:75:00:01",
		"start emu-vm run",
		"vm-pf up",
		"ssh ssh ready",
		"ssh session id",
		"start ssh tunnel",
		"ssh self-check dev",
		"ssh seeded?",
		"ssh receive seed",
		"ssh seed",
		"ssh receive env",
		"ssh list home",
		"ssh list clone",
		"start ssh tool",
		"signal tunnel TERM",
	}, exportEvents, stopEvents, []string{"remove " + filepath.Base(r.clonePath(4242))})
	// The xcrun warm-up runs beside the steps after ssh is ready (warmXcrun), so where it falls among them is not pinned.
	all := r.log()
	if n := len(all) - len(slices.DeleteFunc(slices.Clone(all), isXcrunWarm)); n != 1 {
		t.Errorf("the xcrun warm-up ran %d times, want once", n)
	}
	got := slices.DeleteFunc(all, isXcrunWarm)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("session events:\n got %q\nwant %q", got, want)
	}
	if exists(r.clonePath(4242)) {
		t.Error("the clone was not deleted")
	}
	if f, ok, err := slotfile.TryLock(macSlots.path(r.c.HostStateDir, 0)); err != nil || !ok {
		t.Errorf("slot 0 still held after the session: %v", err)
	} else {
		_ = f.Close()
	}
	w := r.d.ws(r.slug)
	for _, f := range []string{repoTar, homeTar, exportBundle, statusFile} {
		if !exists(w.path(f)) {
			t.Errorf("store lacks %s", f)
		}
	}
	if b, _ := os.ReadFile(w.path(exportBundle)); string(b) != "BUNDLE" {
		t.Errorf("export.bundle %q", b)
	}
	if exists(w.pending(seedBundle)) {
		t.Error("the applied seed is still pending")
	}
	m, _ := w.readMeta()
	if m.Exported != filepath.Base(r.clonePath(4242)) || m.Repo != r.root {
		t.Errorf("meta %+v", m)
	}
	runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
	if err != nil || !reflect.DeepEqual(runs, []workspace.ProbeRun{{Out: "-\n", RC: 0}}) {
		t.Errorf("status after the session: %+v, %v", runs, err)
	}

	vm := r.starts[0]
	if !vm.setpgid || len(vm.extra) != 1 || !slices.Contains(vm.args, "--slot-fd") {
		t.Errorf("emu-vm run: setpgid %v, extra %v, args %q; want its own group and the slot as fd 3", vm.setpgid, vm.extra, vm.args)
	}
	checkDeadline(t, vm.args, 8*time.Hour)
	for flag, want := range map[string]string{"--cpus": "4", "--mem-gb": "16", "--min-free": strconv.FormatInt(int64(10*sys.GiB), 10)} {
		if i := slices.Index(vm.args, flag); i < 0 || vm.args[i+1] != want {
			t.Errorf("emu-vm run %q: %s want %s", vm.args, flag, want)
		}
	}
	if tun := r.starts[1]; !slices.Contains(tun.args, guestPort+":"+r.d.proxyVM().sock(3141)) {
		t.Errorf("dev tunnel %q; want the relay's socket for the vm0-dev-claude listener (3141)", tun.args)
	}
	if !slices.Contains(r.toolArg, "-T") || slices.Contains(r.toolArg, "-tt") || !strings.Contains(r.toolArg[len(r.toolArg)-1], "claude") {
		t.Errorf("tool without a terminal: %q", r.toolArg)
	}
}

// The export at a session's end gets the host's haves on stdin, the same the status probe gets, so the bundle in the
// store leaves out the commits the host holds.
func TestExportGetsHostHaves(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	out, err := exec.Command("git", "-C", r.root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := r.stdins["export"]; got != r.stdins["status"] || !strings.Contains(got, string(out)) {
		t.Errorf("export stdin %q, status stdin %q; want both the host's haves, HEAD %s among them", got, r.stdins["status"], out)
	}
}

// vm-pf up waits for vmnet's bridge, which appears some time after emu-vm's start line (it can be absent at it, and up
// then refuses).
func TestPFUpWaitsForTheBridge(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.bridgeAfter = 3
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	if i := slices.Index(got, "bridge up"); i < 1 || i+1 >= len(got) || got[i-1] != "start emu-vm run" || got[i+1] != "vm-pf up" {
		t.Errorf("events %q; want start emu-vm run, bridge up, vm-pf up", got)
	}
}

func TestNoBridgeEndsTheStartWithoutPF(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.bridgeAfter = 1 << 30
	if _, err := r.runSession(r.opts()); err == nil || !strings.Contains(err.Error(), "no bridge carries 192.168.64.1/24") {
		t.Fatalf("err %v; want the missing bridge named", err)
	}
	if got := r.log(); slices.Contains(got, "vm-pf up") || slices.Contains(got, "vm-pf down") {
		t.Errorf("events %q; vm-pf must not run without the bridge", got)
	}
}

// A second session starts from the store: repo.tar and home.tar go in instead of a seed, then the queued sync.
// emu-vm clones with the umask's modes (the fake does too): the session's clone must be owner-only by the time the VM
// starts, files and directory alike.
func TestSessionCloneIsOwnerOnly(t *testing.T) {
	r := newRig(t)
	r.seed()
	checked := false
	r.onPF = func(verb string) {
		if verb != "up" {
			return
		}
		checked = true
		for _, p := range []string{r.clonePath(4242), filepath.Join(r.clonePath(4242), "MACAddress.txt")} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Errorf("%v", err)
			} else if fi.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s is %04o: group or other can reach it", p, fi.Mode().Perm())
			}
		}
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if !checked {
		t.Fatal("vm-pf up never ran")
	}
}

func TestSessionFromStoreAppliesQueuedSync(t *testing.T) {
	r := newRig(t)
	r.seed()
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.Sync(context.Background(), r.idle(), repo.Path{Root: r.root}, src, ""); err != nil {
		t.Fatal(err)
	}
	w := r.d.ws(r.slug)
	if ss, _ := w.syncs(); len(ss) != 1 || ss[0].refspec != src.Refspec() {
		t.Fatalf("queued syncs %+v", ss)
	}
	r.events, r.guestSeeded = nil, false
	r.d.pid = 4343
	o := r.opts()
	o.Tool = "shell"
	r.d.fx.tty = func() bool { return true }
	if _, err := r.runSession(o); err != nil {
		t.Fatal(err)
	}
	got := slices.DeleteFunc(r.log(), isXcrunWarm)
	want := []string{"ssh extract repo.tar", "ssh extract home.tar", "ssh seeded?", "ssh receive sync", "ssh sync", "ssh receive env"}
	if i := slices.Index(got, want[0]); i < 0 || !reflect.DeepEqual(got[i:i+len(want)], want) {
		t.Errorf("workspace in:\n got %q\nwant %q", got, want)
	}
	if ss, _ := w.syncs(); len(ss) != 0 {
		t.Errorf("syncs still queued after the export: %+v", ss)
	}
	if !slices.Contains(r.toolArg, "-tt") || !strings.HasSuffix(r.toolArg[len(r.toolArg)-1], " bash") {
		t.Errorf("shell with a terminal: %q", r.toolArg)
	}
}

// A queued sync that fails in the guest costs the session only its refs; a reset that fails, or a broken connection,
// stops the start and keeps the queue.
func TestSessionWithAQueuedSyncThatFails(t *testing.T) {
	for _, tc := range []struct {
		name, reset string
		rc          int
		starts      bool
	}{
		{name: "plain sync", rc: 1, starts: true},
		{name: "reset", reset: "head", rc: 1},
		{name: "ssh failure", rc: 255},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			if _, err := r.runSession(r.opts()); err != nil {
				t.Fatal(err)
			}
			src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
			if err != nil {
				t.Fatal(err)
			}
			commit := tc.reset
			if commit != "" {
				out, err := repo.Git(context.Background(), r.root, "rev-parse", "HEAD")
				if err != nil {
					t.Fatal(err)
				}
				commit = strings.TrimSpace(out)
			}
			if err := r.d.Sync(context.Background(), r.idle(), repo.Path{Root: r.root}, src, commit); err != nil {
				t.Fatal(err)
			}
			r.events, r.guestSeeded = nil, false
			r.d.pid = 4343
			r.fails = map[string]int{"sync": tc.rc}
			_, err = r.runSession(r.opts())
			if (err == nil) != tc.starts || slices.Contains(r.log(), "start ssh tool") != tc.starts {
				t.Errorf("err %v, events %q; want the tool started: %t", err, r.log(), tc.starts)
			}
			queued := 1
			if tc.starts {
				queued = 0
			}
			if ss, _ := r.d.ws(r.slug).syncs(); len(ss) != queued {
				t.Errorf("queued syncs %+v, want %d", ss, queued)
			}
		})
	}
}

func TestExitStatusPropagates(t *testing.T) {
	for _, rc := range []int{0, 1, 42, 127} {
		r := newRig(t)
		r.seed()
		r.toolRC = rc
		got, err := r.runSession(r.opts())
		if err != nil || got != rc {
			t.Errorf("tool exited %d: Run %d, %v", rc, got, err)
		}
	}
}

// At a terminal ^C belongs to the tool; SIGTERM to emu ends the tool, and the session still exports.
func TestSignalsDuringTheTool(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	r.d.fx.tty = func() bool { return true }
	r.onTool = func(p *fakeProc) {
		go func() {
			r.signal(syscall.SIGINT)
			if exited(p) {
				t.Error("^C ended a tool that has the terminal")
			}
			r.sigs <- syscall.SIGTERM
		}()
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 143 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	if slices.Contains(got, "signal tool INT") || !slices.Contains(got, "signal tool TERM") {
		t.Errorf("tool signals %q", got)
	}
	if !slices.Contains(got, "ssh tar home") {
		t.Error("no export after SIGTERM")
	}
}

// refuseCancelled makes the rig's runner refuse a cancelled context, as exec.CommandContext does.
func (r *rig) refuseCancelled() {
	next := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return next.run(ctx, name, args, c)
	})
}

// atGuest runs f when the guest command remote is about to run, alone or in one that also sets the guest's clock.
func (r *rig) atGuest(remote string, f func()) {
	next := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if name == sshPath {
			if cmd, _, _ := splitClock(args[len(args)-1]); cmd == remote {
				f()
			}
		}
		return next.run(ctx, name, args, c)
	})
}

// signal sends sig to the session and lets it be handled.
func (r *rig) signal(sig os.Signal) {
	r.sigs <- sig
	time.Sleep(50 * time.Millisecond)
}

// breachFloor takes vm_dir's volume below the floor and lets the watch see it.
func (r *rig) breachFloor() {
	r.mu.Lock()
	r.vmFree = sys.GiB
	r.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
}

// isInterrupt reports whether err is the status of an interrupted command.
func isInterrupt(err error) bool {
	var exit sys.ExitError
	return errors.As(err, &exit) && exit.Code == 130
}

func TestSignalWhileTheToolIsSpawned(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	r.onTool = func(p *fakeProc) {
		r.signal(syscall.SIGTERM)
		time.AfterFunc(2*time.Second, func() { p.exit(0) }) // ends the test where the signal was lost
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 143 || !slices.Contains(r.log(), "signal tool TERM") {
		t.Errorf("rc %d, err %v, events %q; want SIGTERM to end the tool", rc, err, r.log())
	}
	if exists(r.clonePath(4242)) || !slices.Contains(r.log(), "ssh tar home") {
		t.Errorf("events %q; want the session exported and the clone deleted", r.log())
	}
}

// A signal or a floor breach after the workspace push and before the tool's process exists starts no tool.
func TestStartEndedBeforeTheSpawn(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   func(r *rig)
		want func(error) bool
	}{
		{"signal", func(r *rig) { r.signal(syscall.SIGTERM) }, func(err error) bool { return isInterrupt(err) }},
		{"disk floor", (*rig).breachFloor, func(err error) bool { return err != nil && strings.Contains(err.Error(), "--min-free") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.atGuest(macLayout.envAndCleanCommand(), func() { tc.at(r) })
			if _, err := r.runSession(r.opts()); !tc.want(err) {
				t.Errorf("err %v", err)
			}
			if got := r.log(); slices.Contains(got, "start ssh tool") || !slices.Contains(got, "remove "+filepath.Base(r.clonePath(4242))) {
				t.Errorf("events %q; want no tool and the fresh clone removed", got)
			}
			if f, ok, err := slotfile.TryLock(macSlots.path(r.c.HostStateDir, 0)); err != nil || !ok {
				t.Errorf("slot 0 still held: %v", err)
			} else {
				_ = f.Close()
			}
		})
	}
}

// While the boot waits, a floor breach is an error that names the floor, and a signal is an interrupt.
func TestStartEndedDuringTheBoot(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   func(r *rig)
		want func(error) bool
	}{
		{"signal", func(r *rig) { r.sigs <- syscall.SIGTERM }, func(err error) bool { return isInterrupt(err) }},
		{"disk floor", func(r *rig) {
			r.mu.Lock()
			r.vmFree = sys.GiB
			r.mu.Unlock()
		}, func(err error) bool {
			var exit sys.ExitError
			return err != nil && !errors.As(err, &exit) && strings.Contains(err.Error(), "--min-free")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.pfStates = []string{filterPending}
			r.refuseCancelled()
			r.onClone = func() { tc.at(r) }
			if _, err := r.runSession(r.opts()); !tc.want(err) {
				t.Errorf("err %v", err)
			}
		})
	}
}

func TestCloneKeptAfterLostEgressIsFlushed(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.refuseCancelled()
	r.toolHangs = true
	r.onTool = func(*fakeProc) { go r.tunnelProc.exit(255) }
	if rc, err := r.runSession(r.opts()); err != nil || rc != exitEgressLost {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	flush, term := slices.Index(got, "ssh flush guest"), slices.Index(got, "signal emu-vm TERM")
	if flush < 0 || flush > term {
		t.Errorf("events %q; want the kept clone's guest flushed before the first SIGTERM", got)
	}
}

// A second ^C abandons the export: the kept clone is still flushed.
func TestCloneKeptAfterASecondInterruptIsFlushed(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.refuseCancelled()
	r.atGuest(macLayout.catCommand(), func() {
		r.signal(syscall.SIGINT)
		r.signal(syscall.SIGINT)
	})
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	if got := r.log(); !slices.Contains(got, "ssh flush guest") || !exists(r.clonePath(4242)) {
		t.Errorf("events %q; want the clone kept and flushed", got)
	}
}

func TestCancelledRecoveryIsFlushed(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.guestSeeded = true
	r.refuseCancelled()
	r.atGuest(macLayout.catCommand(), func() { r.signal(syscall.SIGTERM) })
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); err == nil {
		t.Fatal("a cancelled recovery succeeded")
	}
	if got := r.log(); !slices.Contains(got, "ssh flush guest") || !exists(old) {
		t.Errorf("events %q; want the clone kept and flushed", got)
	}
}

func TestQueuedSessionGetsItsWholeTimeout(t *testing.T) {
	r := newRig(t)
	r.seed()
	a, err := macSlots.take(r.c.HostStateDir, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	b, err := macSlots.take(r.c.HostStateDir, "b")
	if err != nil {
		t.Fatal(err)
	}
	begun, freed := r.clk.now(), time.Time{}
	r.clk.onAdvance = func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if now := r.clk.now(); freed.IsZero() && now.Sub(begun) > 10*time.Minute {
			freed = now
			b.release()
		}
	}
	o := r.opts()
	o.Wait, o.Timeout = true, sys.Timeout(6*time.Minute)
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	args := r.starts[0].args
	got, err := strconv.ParseInt(args[slices.Index(args, "--deadline")+1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if earliest := freed.Add(6*time.Minute + exportGrace).Unix(); got < earliest {
		t.Errorf("--deadline is %d s earlier than the freed slot plus --timeout and the grace", earliest-got)
	}
}

// At the critical memory pressure level a start is refused, naming memory pressure, and holds no slot. At the warning
// level, or when the reading fails, it warns once and goes on.
func TestMemoryPressureAtStart(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pressure = pressureCritical
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "memory pressure") || !strings.Contains(err.Error(), "--wait") {
		t.Fatalf("a start at critical pressure: %v; want a refusal naming memory pressure and --wait", err)
	}
	if held, _ := macSlots.held(r.c.HostStateDir); len(held) != 0 || len(r.starts) != 0 {
		t.Errorf("the refused start holds %q and started %d VMs", held, len(r.starts))
	}
	for _, tc := range []struct {
		name  string
		level memPressure
		err   error
		want  string
	}{
		{"warning", pressureWarning, nil, "warning: the host's memory pressure is at the warning level"},
		{"unread", 0, errors.New("no sysctl"), "warning: cannot read the host's memory pressure: no sysctl"},
	} {
		r := newRig(t)
		r.seed()
		r.pressure, r.pressureErr = tc.level, tc.err
		var rc int
		var err error
		out := captureStderr(t, func() { rc, err = r.runSession(r.opts()) })
		if err != nil || rc != 0 || strings.Count(out, tc.want) != 1 {
			t.Errorf("%s: rc %d, err %v, stderr %q; want the session run and %q once", tc.name, rc, err, out, tc.want)
		}
	}
}

// queueClock is the rig's clock with a hook that runs at each wait of a queued start (sessionSlot's jittered second).
type queueClock struct {
	*autoClock
	queued func()
}

func (c queueClock) after(d time.Duration) <-chan time.Time {
	if d > time.Second && d < time.Second+driver.SlotJitter {
		c.queued()
	}
	return c.autoClock.after(d)
}

// --wait queues a start at critical memory pressure until it eases.
func TestWaitQueuesForMemoryPressure(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pressure = pressureCritical
	polls := 0
	r.d.fx.clk = queueClock{r.clk, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if polls++; polls == 3 {
			r.pressure = pressureNormal
		}
	}}
	o := r.opts()
	o.Wait = true
	var rc int
	var err error
	out := captureStderr(t, func() { rc, err = r.runSession(o) })
	if err != nil || rc != 0 || polls < 3 || strings.Count(out, "waiting until it eases") != 1 {
		t.Errorf("rc %d, err %v after %d polls, stderr %q; want one queued line, then the session", rc, err, polls, out)
	}
}

// A verify run and a golden command are refused at critical memory pressure too.
func TestMemoryPressureRefusesOtherVMs(t *testing.T) {
	r := newRig(t)
	r.pressure = pressureCritical
	job := importer.VerifyJob{Slug: r.slug, Repo: r.root}
	if sl, busy, err := r.d.verifySlot(job, vmSize{cpus: 2, memGB: 4}); err != nil || !strings.Contains(busy, "memory pressure") || sl.file != nil {
		t.Errorf("a verify run: %q, %v; want none, naming memory pressure", busy, err)
	}
	e := &env{c: r.c, fx: r.d.fx}
	if _, err := e.takeMacSlot(context.Background(), "doctor", false); err == nil || !strings.Contains(err.Error(), "memory pressure") {
		t.Errorf("a golden command: %v; want a refusal naming memory pressure", err)
	}
	if held, _ := macSlots.held(r.c.HostStateDir); len(held) != 0 {
		t.Errorf("slots still held: %q", held)
	}
}

// A macOS session over the memory cap is refused naming the holder, and with --wait queues until one ends (D-650). A
// verify run and a golden command are refused too. The rig's vm_mem is 32g, its sessions are 16g.
func TestMacOSVMsOverTheMemoryCap(t *testing.T) {
	r := newRig(t)
	r.seed()
	web, err := linuxSlots.take(r.c.HostStateDir, slotfile.Sized("web-4d5e6f session", 26))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(web.release)
	refused := func(what, why string) {
		t.Helper()
		if !strings.Contains(why, "vm_mem 32 GiB") || !strings.Contains(why, "web-4d5e6f session, 26 GiB") {
			t.Errorf("%s: %q; want it refused for memory, naming the holder", what, why)
		}
		if held, _ := macSlots.held(r.c.HostStateDir); len(held) != 0 || len(r.starts) != 0 {
			t.Errorf("%s: the refused start holds %q and started %d VMs", what, held, len(r.starts))
		}
	}
	_, err = r.runSession(r.opts())
	refused("a session", fmt.Sprint(err))
	if err == nil || !strings.Contains(err.Error(), "--wait") {
		t.Errorf("a session: %v; want --wait offered", err)
	}
	_, busy, err := r.d.verifySlot(importer.VerifyJob{Slug: r.slug, Repo: r.root}, vmSize{cpus: 2, memGB: 8})
	refused("a verify run", busy)
	if err != nil {
		t.Error(err)
	}
	_, err = goldenEnv(r).takeMacSlot(context.Background(), "doctor", false)
	refused("a golden command", fmt.Sprint(err))

	o := r.opts()
	o.Wait = true
	polls := 0
	r.d.fx.clk = queueClock{r.clk, func() {
		if polls++; polls == 3 {
			web.release()
		}
	}}
	var rc int
	out := captureStderr(t, func() { rc, err = r.runSession(o) })
	if err != nil || rc != 0 || polls < 3 || strings.Count(out, "waiting until one ends") != 1 {
		t.Errorf("--wait: rc %d, err %v after %d polls, stderr %q; want one queued line, then the session", rc, err, polls, out)
	}
}

// --wait queues for a leftover clone's recovery too, and the queue does not count against its deadline.
func TestWaitQueuesForALeftoversRecovery(t *testing.T) {
	r := newRig(t)
	r.seed()
	a, err := macSlots.take(r.c.HostStateDir, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	b, err := macSlots.take(r.c.HostStateDir, "b")
	if err != nil {
		t.Fatal(err)
	}
	old := r.leftoverClone(999)
	r.guestSeeded = true
	o := r.opts()
	o.Wait = true
	done := make(chan error, 1)
	go func() {
		_, err := r.runSession(o)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("--wait returned while both slots were held: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	freed := r.clk.now()
	b.release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("--wait did not take the freed slot")
	}
	if !inOrder(r.log(), []string{"remove " + filepath.Base(old), "emu-vm clone --mac 02:65:6d:75:00:02"}) {
		t.Errorf("events %q; want the leftover recovered before the session's clone", r.log())
	}
	args := r.starts[0].args
	got, err := strconv.ParseInt(args[slices.Index(args, "--deadline")+1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if args[1] != old || got < freed.Add(exportGrace).Unix() {
		t.Errorf("the recovery's emu-vm %q; want its deadline the export grace after it took the freed slot", args)
	}
}

// A session handed the slot taken for it before (Room) uses that one, for a leftover's recovery and then itself: with
// the other macOS slot taken, neither finds a second one free. The slot is free once the session is over.
func TestSessionUsesTheSlotTakenForIt(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	room, err := r.d.Room(*r.opts(), r.root, "app task fix")
	if err != nil {
		t.Fatal(err)
	}
	held, why, err := room()
	if err != nil || why != "" {
		t.Fatal(why, err)
	}
	if h := r.slotHolder(); !strings.HasPrefix(h, "app task fix, 16 GiB, pid ") {
		t.Errorf("the slot taken for a session says %q", h)
	}
	other, err := macSlots.take(r.c.HostStateDir, slotfile.Sized("other session", 8))
	if err != nil {
		t.Fatal(err)
	}
	defer other.release()
	o := r.opts()
	o.Held = held
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; want the leftover recovered and the session run in the slot taken for it", rc, err)
	}
	if h := r.slotHolder(); !strings.HasPrefix(h, r.slug.String()+" session, 16 GiB, pid ") || len(r.starts) < 3 {
		t.Errorf("slot 0 was last held by %q, %d processes started; want the session after its recovery", h, len(r.starts))
	}
	if slots, _ := macSlots.held(r.c.HostStateDir); len(slots) != 1 || held.File() != nil {
		t.Errorf("after the session the slots held are %q; want the other one alone", slots)
	}
}

// A slot taken for less memory than the session's VM gets now, or in the other route's pool, is given up: the session
// takes one of its own.
func TestSlotTakenForAnotherVMIsGivenUp(t *testing.T) {
	host := t.TempDir()
	for _, tc := range []struct {
		name  string
		from  *slotPool
		gib   uint64
		adopt bool
	}{{"as taken", &macSlots, 8, true}, {"more than needed", &macSlots, 9, true}, {"too small", &macSlots, 7, false}, {"another pool", &linuxSlots, 8, false}} {
		s, err := tc.from.take(host, slotfile.Sized("app task fix", tc.gib))
		if err != nil {
			t.Fatal(err)
		}
		held := slotfile.Hold(s.file)
		got, ok, err := macSlots.adopt(host, "app session", held, vmSize{memGB: 8})
		if err != nil || ok != tc.adopt || held.File() != nil {
			t.Errorf("%s: adopted %v, %v, still handed %v", tc.name, ok, err, held.File() != nil)
		}
		if ok {
			got.release()
		}
		if left, _ := tc.from.held(host); len(left) != 0 {
			t.Errorf("%s: %q still held", tc.name, left)
		}
	}
}

// ^C while a leftover's recovery queues for its slot or boots is an interrupt: no failed export, nothing to discard.
func TestInterruptedRecoveryIsNoFailure(t *testing.T) {
	check := func(t *testing.T, r *rig, old string, err error) {
		t.Helper()
		if !isInterrupt(err) {
			t.Errorf("err %v; want exit status 130 alone", err)
		}
		if !exists(old) || slices.ContainsFunc(r.log(), func(e string) bool { return strings.HasPrefix(e, "emu-vm clone") }) {
			t.Errorf("events %q; want the leftover kept and no session", r.log())
		}
	}
	t.Run("queued", func(t *testing.T) {
		r := newRig(t)
		r.seed()
		for _, who := range []string{"a", "b"} {
			s, err := macSlots.take(r.c.HostStateDir, who)
			if err != nil {
				t.Fatal(err)
			}
			defer s.release()
		}
		old := r.leftoverClone(999)
		var once sync.Once
		r.clk.onAdvance = func() { once.Do(func() { r.sigs <- syscall.SIGINT }) }
		o := r.opts()
		o.Wait = true
		_, err := r.runSession(o)
		check(t, r, old, err)
	})
	t.Run("booting", func(t *testing.T) {
		r := newRig(t)
		r.seed()
		old := r.leftoverClone(999)
		r.refuseCancelled()
		r.atGuest(macLayout.filterProbe(), func() { r.signal(syscall.SIGINT) })
		_, err := r.runSession(r.opts())
		check(t, r, old, err)
		job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
		check(t, r, old, r.d.Export(context.Background(), r.idle(), job))
	})
}

// A recovery that breaches its disk floor keeps the clone and fails with the floor's error: no interrupt, and no advice
// to discard the clone. emu import's floor is the default, emu run's its --min-free.
func TestFloorBreachDuringARecovery(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.pfStates = []string{filterPending}
	r.refuseCancelled()
	check := func(what string, err error, floor sys.Size) {
		t.Helper()
		if err == nil || isInterrupt(err) || !strings.Contains(err.Error(), "went below --min-free "+floor.String()) ||
			strings.Contains(err.Error(), "--fresh --force") {
			t.Errorf("%s: err %v; want the %s floor's error", what, err, floor)
		}
		if !exists(old) {
			t.Fatalf("%s: the leftover was deleted", what)
		}
	}
	r.vmFree = sys.GiB
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	check("emu import", r.d.Export(context.Background(), r.idle(), job), sys.DefaultMinFree)

	r.mu.Lock()
	r.vmFree = 15 * sys.GiB
	r.mu.Unlock()
	o := r.opts()
	o.MinFree = 20 * sys.GiB
	_, err := r.runSession(o)
	check("emu run", err, o.MinFree)
}

// checkMinFree checks that the emu-vm run args stop the VM below floor.
func checkMinFree(t *testing.T, args []string, floor sys.Size) {
	t.Helper()
	i := slices.Index(args, "--min-free")
	if i < 0 || args[i+1] != strconv.FormatInt(int64(floor), 10) {
		t.Errorf("emu-vm run %q; want --min-free %d", args, floor)
	}
}

func TestLoginThatEndsBeforeTheDeadlineIsSaid(t *testing.T) {
	start := newAutoClock().t
	for _, tc := range []struct {
		name    string
		expires time.Time
		warn    bool
	}{
		{"before", start.Add(time.Hour), true},
		{"after", start.Add(24 * time.Hour), false},
		{"none", time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			var err error
			got := stderrOf(t, func() {
				_, err = r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, LoginExpires: tc.expires})
			})
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(got, "warning: the shared login ends at "); (n == 1) != tc.warn || n > 1 {
				t.Errorf("stderr %q, want warning=%v once", got, tc.warn)
			}
		})
	}
}

// checkDeadline checks that the emu-vm run args end the VM at timeout after the boot took its slot, plus the export
// grace. Each poll before the slot moves the rig's clock, so that can be a little after the clock's start.
func checkDeadline(t *testing.T, args []string, timeout time.Duration) {
	t.Helper()
	want := newAutoClock().t.Add(timeout + exportGrace).Unix()
	i := slices.Index(args, "--deadline")
	if i < 0 {
		t.Fatalf("emu-vm run %q has no --deadline", args)
	}
	if at, err := strconv.ParseInt(args[i+1], 10, 64); err != nil || at < want || at > want+20 {
		t.Errorf("emu-vm --deadline %s, want the timeout plus the export grace %d", args[i+1], want)
	}
}

// emu counts --timeout on the clock that stands still while the host sleeps, and so does emu-vm from its start. A
// sleep between taking the slot and that start moves the time of day emu-vm gets on by as much.
func TestLaunchDeadlineAfterTheHostSlept(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.onClone = func() { r.hostSleeps(3 * time.Hour) }
	o := r.opts()
	o.Timeout = sys.Timeout(time.Hour)
	if rc, err := r.runSession(o); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	checkDeadline(t, r.starts[0].args, 4*time.Hour)
}

func TestDeadlineEndsTheToolThenExports(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	o := r.opts()
	o.Timeout = sys.Timeout(30 * time.Second)
	rc, err := r.runSession(o)
	if err != nil || rc != 143 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	i := slices.Index(got, "signal tool TERM")
	if i < 0 || slices.Index(got, "ssh status") < i {
		t.Errorf("want the tool ended at the deadline, then the export: %q", got)
	}
	if exists(r.clonePath(4242)) {
		t.Error("clone kept after a successful export")
	}
	vm := r.starts[0]
	checkDeadline(t, vm.args, 30*time.Second)
}

func TestDiskFloorStopsWithoutExportAndKeepsTheClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.refuseCancelled()
	r.toolHangs = true
	r.onTool = func(*fakeProc) {
		r.mu.Lock()
		r.vmFree = sys.GiB
		r.mu.Unlock()
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 143 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	if slices.Contains(got, "ssh status") || slices.Contains(got, "ssh kill agent") {
		t.Errorf("exported below the floor: %q", got)
	}
	if slices.Contains(got, "ssh flush guest") {
		t.Errorf("flushed below the floor: %q", got)
	}
	if !slices.Contains(got, "signal tool TERM") || !slices.Contains(got, "vm-pf down") {
		t.Errorf("events %q", got)
	}
	if !exists(r.clonePath(4242)) {
		t.Fatal("the clone was deleted; it holds the session's work")
	}
	runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported {
		t.Errorf("status %+v, %v; want the unexported clone reported", runs, err)
	}
}

// A free-space probe that keeps failing stops the VM like a low reading, once the bound has passed.
func TestDiskFloorStopsWhenUnmeasured(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	r.onTool = func(*fakeProc) {
		r.mu.Lock()
		r.vmFreeErr = errors.New("statfs failed")
		r.mu.Unlock()
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 143 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if got := r.log(); slices.Contains(got, "ssh status") || !slices.Contains(got, "signal tool TERM") {
		t.Errorf("events %q; want the tool ended without an export", got)
	}
}

// The vm-pf rules are checked while the tool runs; one answer but 0 ends the session without an export or a flush,
// and a failing sudo is such an answer.
func TestSessionStopsWhenPFCheckFails(t *testing.T) {
	for _, rc := range []int{4, 3, 1} { // 4: vm-pf's "rules not in force"; 3: none loaded; 1: sudo itself failed
		r := newRig(t)
		r.seed()
		r.toolHangs = true
		r.d.pfPoll = time.Second
		r.onTool = func(*fakeProc) {
			r.mu.Lock()
			r.pfRC["check"] = rc
			r.mu.Unlock()
		}
		got, err := r.runSession(r.opts())
		if err != nil || got != exitEgressLost {
			t.Fatalf("check rc %d: status %d, err %v; want %d", rc, got, err, exitEgressLost)
		}
		log := r.log()
		if !slices.Contains(log, "signal tool TERM") || slices.Contains(log, "ssh status") || !exists(r.clonePath(4242)) {
			t.Errorf("check rc %d: events %q; want the tool ended, no export, the clone kept", rc, log)
		}
		if slices.Contains(log, "ssh flush guest") {
			t.Errorf("check rc %d: events %q; want no flush of an unconfined guest", rc, log)
		}
	}
}

// --max-home warns once, at the end of the session, when the home.tar the export stored is larger than the limit; at or
// under it, and with 0, it is silent. The export succeeds the same in every case.
func TestMaxHomeWarnsAboveTheLimitOnly(t *testing.T) {
	const size = 2 << 20 // the stored file may be a byte or so longer; the limits sit well clear of that
	for _, c := range []struct {
		name  string
		limit sys.Size
		warn  bool
	}{
		{"over", sys.MiB, true},
		{"at", 2 * sys.MiB, false},
		{"under", 3 * sys.MiB, false},
		{"off", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.homeTar = strings.Repeat("h", size)
			o := r.opts()
			o.MaxHome = c.limit
			var rc int
			var err error
			got := stderrOf(t, func() { rc, err = r.runSession(o) })
			if err != nil || rc != 0 {
				t.Fatalf("rc %d, err %v", rc, err)
			}
			if n := strings.Count(got, "above --max-home"); (n == 1) != c.warn || n > 1 {
				t.Errorf("stderr %q, want warning=%v once", got, c.warn)
			}
			b, err := os.ReadFile(r.d.ws(r.slug).path(homeTar))
			if err != nil || len(b) < size {
				t.Fatalf("stored home.tar: %d bytes, %v", len(b), err)
			}
			if want := "is " + sys.Size(len(b)).String() + ", above --max-home " + c.limit.String(); c.warn && !strings.Contains(got, want) {
				t.Errorf("stderr %q does not contain %q", got, want)
			}
		})
	}
}

func TestSessionStopsWhenTheTunnelExits(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	r.onTool = func(*fakeProc) { go r.tunnelProc.exit(255) }
	got, err := r.runSession(r.opts())
	if err != nil || got != exitEgressLost {
		t.Fatalf("status %d, err %v; want %d", got, err, exitEgressLost)
	}
	log := r.log()
	if !slices.Contains(log, "signal tool TERM") || slices.Contains(log, "ssh status") {
		t.Errorf("events %q; want the tool ended without an export", log)
	}
}

func TestFloorBreachWithASuccessfulToolExits137(t *testing.T) {
	if got := floorStatus(0, true, &strings.Builder{}); got != exitDiskFloor {
		t.Errorf("floorStatus(0, breached) = %d", got)
	}
	if got := floorStatus(3, true, &strings.Builder{}); got != 3 {
		t.Errorf("floorStatus(3, breached) = %d", got)
	}
}

func TestThirdSessionRefusedNamingHolders(t *testing.T) {
	r := newRig(t)
	r.seed()
	a, err := macSlots.take(r.c.HostStateDir, "app-1a2b3c session")
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	b, err := macSlots.take(r.c.HostStateDir, "emu-4d5e6f session")
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "app-1a2b3c session, pid") || !strings.Contains(err.Error(), "emu-4d5e6f session, pid") ||
		!strings.Contains(err.Error(), "--wait") {
		t.Fatalf("err %v; want a refusal naming both holders and --wait", err)
	}
	if len(r.log()) != 0 {
		t.Errorf("a refused session did something: %q", r.log())
	}

	queued := r.opts()
	queued.Wait = true
	done := make(chan error, 1)
	go func() {
		_, err := r.runSession(queued)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("--wait returned while both slots were held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	b.release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("--wait did not take the freed slot")
	}
	if got := r.log(); len(got) == 0 || got[0] != "emu-vm clone --mac 02:65:6d:75:00:02" {
		t.Errorf("queued session events %q; want it on the freed slot 1", got)
	}
}

// A clone a killed session left behind is exported into the store and deleted first, as emu import does, and the
// session then runs in a fresh clone of the golden that gets the recovered store (#202): no tool starts in a guest an
// earlier session ran in.
func TestNextRunRecoversALeftoverClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	writeFile(t, r.d.ws(r.slug).path(repoTar), "OLDTAR")
	r.guestSeeded = true
	if live, err := r.d.Live(context.Background(), r.slug); err != nil || len(live) != 0 {
		t.Fatalf("live %q, %v", live, err)
	}
	o := r.opts()
	o.MinFree = 3 * sys.GiB
	rc, err := r.runSession(o)
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	got := r.log()
	recovery := slices.Concat([]string{"start emu-vm run", "vm-pf up", "ssh ssh ready", "ssh set clock"}, exportEvents[1:], stopEvents,
		[]string{"remove " + filepath.Base(old)})
	if len(got) < len(recovery) || !reflect.DeepEqual(got[:len(recovery)], recovery) || r.starts[0].args[1] != old {
		t.Fatalf("events %q, first emu-vm %q; want the leftover exported and deleted first", got, r.starts[0].args)
	}
	checkMinFree(t, r.starts[0].args, o.MinFree)
	if exists(old) {
		t.Error("the leftover is still there")
	}
	if !inOrder(got[len(recovery):], []string{"emu-vm clone --mac 02:65:6d:75:00:01", "start emu-vm run", "ssh self-check dev",
		"ssh extract repo.tar", "start ssh tool", "remove " + filepath.Base(r.clonePath(4242))}) {
		t.Errorf("session events %q; want a fresh clone", got[len(recovery):])
	}
	if vm := r.starts[1]; vm.name != r.d.exe() || vm.args[1] != r.clonePath(4242) {
		t.Errorf("session's emu-vm %q; want the fresh clone", vm.args)
	}
	if got := r.stdins["extract repo.tar"]; got != "REPOTAR" {
		t.Errorf("the fresh clone got repo.tar %q; want the recovered one", got)
	}
}

// A leftover whose export fails refuses the session, names emu import, and keeps the clone; nothing else boots.
func TestNextRunRefusesWhenTheLeftoverDoesNotExport(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.guestSeeded = true
	ok := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if name == sshPath && args[len(args)-1] == macLayout.catCommand() {
			r.event("ssh cat bundle")
			return exitCode(1)
		}
		return ok.run(ctx, name, args, c)
	})
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "emu import") || !strings.Contains(err.Error(), "emu run --fresh --force") ||
		!strings.Contains(err.Error(), "home.tar") {
		t.Fatalf("err %v; want a refusal naming emu import and what emu run --fresh --force discards and keeps", err)
	}
	if !exists(old) {
		t.Error("the leftover was deleted after a failed export")
	}
	for _, bad := range []string{"emu-vm clone --mac 02:65:6d:75:00:01", "start ssh tool", "ssh self-check dev"} {
		if slices.Contains(r.log(), bad) {
			t.Errorf("ran %q after a failed recovery: %q", bad, r.log())
		}
	}
}

// A clone recorded as exported and still on disk (emu run killed between export and delete) is deleted by the next run
// before it makes its own, and is not booted.
func TestNextRunDeletesAnExportedClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	exported := r.clonePath(999)
	writeFile(t, filepath.Join(exported, "MACAddress.txt"), macSlots.mac(0))
	w := r.d.ws(r.slug)
	m, err := w.readMeta()
	if err != nil {
		t.Fatal(err)
	}
	m.Exported = filepath.Base(exported)
	if err := w.writeMeta(m); err != nil {
		t.Fatal(err)
	}
	var rc int
	out := stderrOf(t, func() { rc, err = r.runSession(r.opts()) })
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if want := "deleted " + exported + ": its workspace was exported"; !strings.Contains(out, want) {
		t.Errorf("stderr %q; want %q", out, want)
	}
	got := r.log()
	if len(got) < 2 || got[0] != "remove "+filepath.Base(exported) || got[1] != "emu-vm clone --mac 02:65:6d:75:00:01" {
		t.Errorf("events %q; want the exported clone deleted, then the session's own, nothing booted for it", got)
	}
}

// syncHost queues the host's HEAD as emu sync does, resetting to reset when it is not "".
func (r *rig) syncHost(reset string) {
	r.t.Helper()
	src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.d.Sync(context.Background(), r.idle(), repo.Path{Root: r.root}, src, reset); err != nil {
		r.t.Fatal(err)
	}
}

// What is queued after a session was killed goes to the next session, not away with the killed session's recovery.
func TestNextRunAppliesWhatWasQueuedAfterACrash(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.guestSeeded = true
	r.leftoverClone(999) // a session was killed after its workspace went in
	r.syncHost("")       // emu sync
	root := repo.Path{Root: r.root}
	paths := func(name string) []repo.IncludePath {
		writeFile(t, filepath.Join(r.root, name), "x\n")
		p, err := repo.ParseIncludePaths(root, "--include", []string{name})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	host := t.TempDir()
	writeFile(t, filepath.Join(host, ".claude/CLAUDE.md"), "owner rules\n")
	entry, err := homeseed.ParseEntry("~/.claude/CLAUDE.md", "")
	if err != nil {
		t.Fatal(err)
	}
	home, err := homeseed.Check(host, nil, []homeseed.Entry{entry})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(filepath.Dir(r.root), "scripts", "gate.sh"), "x")
	sib, err := siblings.Check(r.root, t.TempDir(), nil, []string{"../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	dests, err := macLayout.siblingPaths(sib.Rels)
	if err != nil {
		t.Fatal(err)
	}
	r.d.fx.r = &homeSeedGuest{rig: r, out: ".claude/CLAUDE.md\n"}
	r.labels[macLayout.refreshExtract(macLayout.in)] = "receive home"
	r.labels[macLayout.homeSeedCommand()] = "home seed"
	r.labels[macLayout.siblingsCommand(dests, nil)] = "siblings"
	spec := driver.SeedSpec{Root: root, Slug: r.slug, Include: paths("fix.env"), Context: paths("NOTES.md"), HomeSeed: home, Siblings: sib}
	if _, err := r.d.Seed(context.Background(), r.idle(), spec); err != nil {
		t.Fatal(err)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	for _, want := range []string{"ssh sync", "ssh extract include", "ssh context", "ssh home seed", "ssh siblings"} {
		got := r.log()
		if n := len(got) - len(slices.DeleteFunc(slices.Clone(got), func(e string) bool { return e == want })); n != 1 {
			t.Errorf("the session ran %q %d times, want once; events %q", want, n, got)
		}
	}
}

func TestImportKeepsASyncQueuedAfterACrash(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.guestSeeded = true
	r.leftoverClone(999)
	r.syncHost("")
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
		t.Fatal(err)
	}
	if ss, err := r.d.ws(r.slug).syncs(); err != nil || len(ss) != 1 {
		t.Errorf("syncs after the recovery %+v, %v; want the queued one", ss, err)
	}
}

// What the killed session had applied is not applied again after its recovery, a reset above all.
func TestRecoveryDoesNotReapplyAReset(t *testing.T) {
	r := newRig(t)
	r.seed()
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	r.syncHost(strings.Repeat("ab", 20))
	r.events, r.toolHangs = nil, true
	r.onTool = func(*fakeProc) { // the disk floor keeps the clone, unexported
		r.mu.Lock()
		r.vmFree = sys.GiB
		r.mu.Unlock()
	}
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.log(), "ssh sync") || !exists(r.clonePath(4242)) {
		t.Fatalf("events %q; want the sync applied and the clone kept", r.log())
	}

	r.mu.Lock()
	r.vmFree = 500 * sys.GiB
	r.mu.Unlock()
	r.toolHangs, r.onTool, r.events, r.d.pid = false, nil, nil, 4343
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	if exists(r.clonePath(4242)) || slices.Contains(r.log(), "ssh sync") {
		t.Errorf("events %q; want the clone recovered and the sync not applied again", r.log())
	}
}

// The command whose exit status says the guest is confined runs over the guest admin's login, never the agent's.
func TestSelfCheckUsesTheAdminLogin(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if !slices.Contains(r.log(), "ssh self-check dev") {
		t.Fatalf("no self-check: %q", r.log())
	}
	if u := r.users["self-check dev"]; u != "admin" {
		t.Errorf("the self-check ran as %q; want the guest admin", u)
	}
}

// The refresh steps run as the agent through the admin's sudo, in an empty environment and without startup files, so
// the agent's files restored from home.tar cannot skip or fake them.
func TestRefreshScriptsRunWithoutAgentStartupFiles(t *testing.T) {
	prefix := "cd / && " + remoteCommand("/usr/bin/sudo", "-n", "-u", agentUser, "/usr/bin/env", "-i", "HOME="+macLayout.home, "PATH="+refreshPath,
		"/bin/bash", "--noprofile", "--norc", "-c") + " "
	for name, c := range map[string]string{
		"context":         macLayout.contextCommand([]string{"AGENTS.md"}, nil),
		"home_seed":       macLayout.homeSeedCommand(),
		"include extract": macLayout.refreshExtract(macLayout.repo),
		"receive":         macLayout.refreshReceive(macLayout.in + "/ctx.tar"),
	} {
		if !strings.HasPrefix(c, prefix) {
			t.Errorf("%s: %s\nwant the prefix %s", name, c, prefix)
		}
	}

	r := newRig(t)
	r.seed()
	writeFile(t, r.d.ws(r.slug).pending(includeTar), "INCLUDE")
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if !inOrder(r.log(), []string{"ssh seed", "ssh extract include", "start ssh tool"}) {
		t.Fatalf("events %q", r.log())
	}
	if u := r.users["extract include"]; u != "admin" {
		t.Errorf("the include step ran over %q's login; want the guest admin's", u)
	}
}

// emu import of a leftover that does not export fails naming the way out, and keeps the clone.
func TestImportNamesTheDiscardWhenTheLeftoverDoesNotExport(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.guestSeeded = true
	ok := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if name == sshPath && args[len(args)-1] == macLayout.catCommand() {
			return exitCode(1)
		}
		return ok.run(ctx, name, args, c)
	})
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	err := r.d.Export(context.Background(), r.idle(), job)
	if err == nil || !strings.Contains(err.Error(), "emu run --fresh --force") || !strings.Contains(err.Error(), "home.tar") {
		t.Errorf("err %v; want the discard named", err)
	}
	if !exists(old) {
		t.Error("the leftover was deleted after a failed export")
	}
}

func TestImportRecoversALeftoverClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	old := r.leftoverClone(999)
	r.guestSeeded = true
	runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported {
		t.Fatalf("status of a leftover clone %+v, %v", runs, err)
	}
	out := t.TempDir()
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: out, Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(job.Bundle()); string(b) != "BUNDLE" {
		t.Errorf("imported bundle %q", b)
	}
	got := r.log()
	if exists(old) {
		t.Errorf("leftover still there: %q", got)
	}
	for _, bad := range []string{"start ssh tunnel", "start ssh tool", "ssh self-check dev"} {
		if slices.Contains(got, bad) {
			t.Errorf("recovery ran %q", bad)
		}
	}
	want := slices.Concat([]string{"start emu-vm run", "vm-pf up", "ssh ssh ready", "ssh set clock"}, exportEvents[1:], stopEvents, []string{"remove " + filepath.Base(old)})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recovery:\n got %q\nwant %q", got, want)
	}
	checkMinFree(t, r.starts[0].args, sys.DefaultMinFree)

	job.Limit = 3
	if err := r.d.Export(context.Background(), r.idle(), job); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("over the cap: %v", err)
	}
}

func TestExportWithoutAWorkspaceIsNoClone(t *testing.T) {
	r := newRig(t)
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); !errors.Is(err, driver.ErrNoClone) {
		t.Errorf("err %v, want ErrNoClone", err)
	}
}

// A failed self-check refuses the session: the fresh clone is deleted, the pf rules unloaded, the slot released. A
// check that failed only upstream (selfCheckUpstreamExit) says the host's network is to blame and, as any other
// failure, refuses the session; a confinement failure says the guest's network is not confined.
func TestSelfCheckFailureRefuses(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		want, absent string
	}{
		{"confinement", 1, "the guest is not confined", ""},
		{"upstream", selfCheckUpstreamExit, "check the host's network, then start again", "not confined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			check := macLayout.selfCheckCommand(proxy.NetDev, true, proxy.ClassOf(tool.ToolClaude, false), nil)
			fail := r.d.fx.r
			r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
				if name == sshPath && args[len(args)-1] == check {
					r.event("ssh self-check dev")
					return exitCode(tc.status)
				}
				return fail.run(ctx, name, args, c)
			})
			_, err := r.runSession(r.opts())
			if err == nil || !strings.Contains(err.Error(), "self-check failed") || !strings.Contains(err.Error(), tc.want) ||
				!strings.Contains(err.Error(), "nothing ran") || (tc.absent != "" && strings.Contains(err.Error(), tc.absent)) {
				t.Fatalf("err %v, want %q and not %q", err, tc.want, tc.absent)
			}
			got := slices.DeleteFunc(r.log(), isXcrunWarm)
			tail := []string{"signal tunnel TERM", "signal emu-vm TERM", "signal emu-vm TERM", "vm-pf down", "remove " + filepath.Base(r.clonePath(4242))}
			if len(got) < len(tail) || !reflect.DeepEqual(got[len(got)-len(tail):], tail) || slices.Contains(got, "start ssh tool") {
				t.Errorf("events %q", got)
			}
		})
	}
}

// isXcrunWarm is the event of the xcrun warm-up (warmXcrun), a background call whose place among the others varies.
func isXcrunWarm(e string) bool { return strings.HasSuffix(e, "/usr/bin/xcrun -f git") }

type runnerFunc func(ctx context.Context, name string, args []string, c cmdIO) error

func (f runnerFunc) run(ctx context.Context, name string, args []string, c cmdIO) error {
	return f(ctx, name, args, c)
}

// While another emu VM holds the other slot, the session's end checks the pf rules instead of unloading them.
func TestPFCheckWhileAnotherVMRuns(t *testing.T) {
	r := newRig(t)
	r.seed()
	other, err := macSlots.take(r.c.HostStateDir, "other session")
	if err != nil {
		t.Fatal(err)
	}
	defer other.release()
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	got := r.log()
	if slices.Contains(got, "vm-pf down") || !slices.Contains(got, "vm-pf check") {
		t.Errorf("events %q", got)
	}
}

func TestHostVMLimitOutsideEmuIsSaid(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.d.fx.start = starterFunc(func(s procSpec) (proc, error) {
		_, _ = s.io.stderr.Write([]byte("Error Domain=VZErrorDomain Code=6 \"The maximum supported number of active virtual machines has been reached.\"\n"))
		p := &fakeProc{r: r, name: "emu-vm", ch: make(chan struct{})}
		p.exit(1)
		return p, nil
	})
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "does not manage") {
		t.Errorf("err %v", err)
	}
	if exists(r.clonePath(4242)) {
		t.Error("fresh clone kept after a failed start")
	}
}

type starterFunc func(procSpec) (proc, error)

func (f starterFunc) start(s procSpec) (proc, error) { return f(s) }

func TestNoBuiltInVMSize(t *testing.T) {
	r := newRig(t)
	writeFile(t, filepath.Join(r.c.ConfigDir, "policy.toml"), "vm_dir = \""+r.vmDir+"\"\n")
	o := r.opts()
	if _, err := vmSizeFor(r.c, *o, r.root); err == nil {
		t.Error("a VM size without --mem, --cpus or policy")
	}
	m := sys.Mem(12 * sys.GiB)
	o.Mem, o.CPUs, o.Given = &m, "2.5", map[string]bool{"--mem": true, "--cpus": true}
	if got, err := vmSizeFor(r.c, *o, r.root); err != nil || got != (vmSize{cpus: 3, memGB: 12}) {
		t.Errorf("flags: %+v, %v", got, err)
	}
}

// Each macOS VM slot, profile and class has its own listener in the proxy VM (D-188), at its container port whatever
// the instance's EMU_PORT_BASE, and a macOS session's tunnel ends on the relay's socket for it (D-511).
func TestMacOSTunnelEndsOnTheSlotListener(t *testing.T) {
	d := New(&config.Config{TmpDir: "/t/tmp", StateDir: "/t/state"})
	pv := d.proxyVM()
	cases := []struct {
		net  proxy.NetProfile
		c    proxy.Class
		want int
	}{
		{proxy.NetLLM, proxy.ClassOf(tool.ToolClaude, false), 3132},
		{proxy.NetLLM, proxy.ClassOf(tool.ToolClaude, true), 3133},
		{proxy.NetLLM, proxy.ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.ChatGPT}), 3138},
		{proxy.NetLLM, proxy.ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT}), 3139},
		{proxy.NetLLM, proxy.ClassOf(tool.ToolShell, false), 3140},
		{proxy.NetDev, proxy.ClassOf(tool.ToolCodex, true), 3144},
		{proxy.NetDev, proxy.ClassOf(tool.ToolShell, false), 3149},
	}
	t.Setenv("EMU_PORT_BASE", "4128")
	for _, tc := range cases {
		// Slot 1's listeners follow the Go module proxy's ports, 20 above slot 0's.
		for n, want := range []int{tc.want, tc.want + 20} {
			s := &session{d: d, slot: slot{pool: &macSlots, n: n}, p: sessionPlan{net: tc.net, class: tc.c}}
			if got := s.tunnelMode().forward; got != guestPort+":"+pv.sock(want) {
				t.Errorf("slot %d %s %s: %q, want the socket for %d", n, tc.net, tc.c, got, want)
			}
		}
	}
}

// The guest's self-check gets the Go module proxy's probe, then one HOST=STATUS argument per proxy.SelfChecks entry of
// its profile and class.
func TestSelfCheckCommand(t *testing.T) {
	held := macLayout.selfCheckCommand(proxy.NetLLM, false, proxy.ClassOf(tool.ToolCodex, true), nil)
	for _, want := range []string{"auth.openai.com=403", "chatgpt.com=403", "api.openai.com=403", "github.com=403", "api.anthropic.com=403",
		"generativelanguage.googleapis.com=403", "http://127.0.0.1:3131/sumdb/sum.golang.org/supported=000"} {
		if !strings.Contains(held, want) {
			t.Errorf("held codex llm check lacks %s: %s", want, held)
		}
	}
	if shell := macLayout.selfCheckCommand(proxy.NetLLM, false, proxy.ClassOf(tool.ToolShell, false), nil); strings.Contains(shell, "=200") {
		t.Errorf("a shell llm session must reach no host the check tries: %s", shell)
	}
	keyed := macLayout.selfCheckCommand(proxy.NetLLM, true, proxy.ClassOf(tool.ToolShell, false), nil)
	if !strings.Contains(keyed, "/sumdb/sum.golang.org/supported=200") || !strings.Contains(keyed, "github.com=403") {
		t.Errorf("an llm session with llm_registry must reach the Go module proxy and no GitHub: %s", keyed)
	}
	if dev := macLayout.selfCheckCommand(proxy.NetDev, true, proxy.ClassOf(tool.ToolShell, false), nil); !strings.Contains(dev, " emu http://127.0.0.1:3131/sumdb/sum.golang.org/supported=200 static.rust-lang.org=200") {
		t.Errorf("a dev session must reach the Go module proxy, its probe first: %s", dev)
	}
	if strings.Count(macLayout.selfCheck(), `ok "`) != 5 {
		t.Error("the script's ok lines changed: the guest filter, direct, the host's ports (a loop), one per check, the Go module proxy")
	}
}

// The self-check's filter step passes only with the root-owned record of this boot and a root-owned, unwritable rules
// file: a session never starts in a guest whose pf filter is not loaded.
func TestSelfCheckGuestPF(t *testing.T) {
	for _, tc := range []struct {
		name, record, owner, want string
	}{
		{"loaded", "loaded\n", "0", "ok: "},
		{"no record", "", "0", "FAIL: "},
		{"record not loaded", "failed\n", "0", "FAIL: "},
		{"record written by a user", "loaded\n", "601", "FAIL: "},
	} {
		dir := t.TempDir()
		record, conf := filepath.Join(dir, "loaded"), filepath.Join(dir, "guest-pf.conf")
		if tc.record != "" {
			writeFile(t, record, tc.record)
		}
		if err := os.WriteFile(conf, []byte("block drop in quick all\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		frag := strings.NewReplacer("/var/run/emu-guest-pf", record, "/etc/emu/guest-pf.conf", conf).Replace(selfCheckPF)
		script := "ok() { echo \"ok: $*\"; }\nno() { echo \"FAIL: $*\"; }\nstat() { echo \"$OWNER\"; }\n" + frag
		cmd := exec.Command("/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "OWNER="+tc.owner)
		out, err := cmd.Output()
		if err != nil || !strings.HasPrefix(string(out), tc.want) {
			t.Errorf("%s: %q, %v; want prefix %q", tc.name, out, err, tc.want)
		}
	}
	if !strings.Contains(macLayout.selfCheckCommand(proxy.NetDev, true, proxy.ClassOf(tool.ToolShell, false), nil), "emu-guest-pf") {
		t.Error("the self-check does not run the filter step")
	}
}

func TestDoctorFloor(t *testing.T) {
	r := newRig(t)
	writeFile(t, r.d.keys().agent(), "KEY")
	writeFile(t, r.d.keys().known(), "PIN")
	r.pfRC["check"] = 3
	if fi, _ := statfsInfo(r.vmDir); fi.typ != "apfs" {
		t.Skipf("temp dir on %s; vm_dir must be APFS", fi.typ)
	}
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); err != nil {
		t.Fatalf("doctor: %v", err)
	}
	r.vmFree = sys.GiB
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); err == nil || !strings.Contains(err.Error(), "vm_dir's volume") {
		t.Errorf("doctor below the floor: %v", err)
	}
	r.vmFree = 500 * sys.GiB
	r.pfRC["check"] = 4
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); err == nil || !strings.Contains(err.Error(), "check exited 4") {
		t.Errorf("doctor with broken pf rules: %v", err)
	}
}

// The check a session start makes (Doctor) refuses a vm-pf that differs from the copy this binary ships, or is not
// installed, naming emu vm install.
func TestHelperDriftRefusesTheSession(t *testing.T) {
	r := newRig(t)
	writeFile(t, r.d.keys().agent(), "KEY")
	writeFile(t, r.d.keys().known(), "PIN")
	r.pfRC["check"] = 3
	if fi, _ := statfsInfo(r.vmDir); fi.typ != "apfs" {
		t.Skipf("temp dir on %s; vm_dir must be APFS", fi.typ)
	}
	doctor := func() error { return r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB) }
	if err := doctor(); err != nil {
		t.Fatalf("matching helper: %v", err)
	}
	writeFile(t, filepath.Join(r.c.Root, shippedDir, helperName), "#!/bin/sh\n# newer\n")
	if err := doctor(); err == nil || !strings.Contains(err.Error(), "differs from this emu binary's") || !strings.Contains(err.Error(), "emu vm install") {
		t.Errorf("drifted helper: %v; want it refused, naming emu vm install", err)
	}
	if err := os.Remove(r.helper); err != nil {
		t.Fatal(err)
	}
	if err := doctor(); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("missing helper: %v", err)
	}
}

// A session below its --min-free floor is refused before the proxy VM boots (#149).
func TestDoctorFloorRefusesBeforeTheProxy(t *testing.T) {
	r := newRig(t)
	boots := 0
	r.d.ensureProxy = func(context.Context, *config.Config) error { boots++; return nil }
	r.vmFree = sys.GiB
	err := r.d.doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB)
	if err == nil || !strings.Contains(err.Error(), "vm_dir's volume") {
		t.Errorf("doctor below the floor: %v", err)
	}
	if boots != 0 {
		t.Errorf("the proxy VM booted %d time(s) before the floor refusal", boots)
	}
}

// A VM session starts only with room for itself and each live VM beside the floor, on vm_dir's volume.
func TestDoctorReservesDiskForLiveSessions(t *testing.T) {
	r := newRig(t)
	for pid, name := range []string{"/r/a", "/r/b"} {
		lock := filepath.Join(macOS.clones(r.vmDir).path(repo.SlugFor(name), pid+1), "lock")
		writeFile(t, lock, "")
		f, err := os.Open(lock)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
	}
	check := func() error { return r.d.doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB) }
	r.vmFree = 21 * sys.GiB
	if err := check(); err == nil || !strings.Contains(err.Error(), "has 21g free") || !strings.Contains(err.Error(), "--min-free 10g") || !strings.Contains(err.Error(), "2 live sessions") {
		t.Errorf("21g free with two live VMs: %v; want a refusal naming free space, floor and sessions", err)
	}
	r.vmFree = 22 * sys.GiB
	if err := check(); err != nil && strings.Contains(err.Error(), "free") {
		t.Errorf("22g free with two live VMs: %v; want room", err)
	}
}

// With no golden in vm_dir the check refuses before the proxy starts, and names --force-linux beside emu vm doctor.
func TestDoctorRefusesAnUnsetUpRouteBeforeTheProxy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Doctor refuses a non-macOS host first (TestDoctorRefusesFirstOnLinux); the checks after it need a macOS host")
	}
	r := newRig(t)
	proxied := false
	r.d.ensureProxy = func(context.Context, *config.Config) error { proxied = true; return nil }
	if err := os.RemoveAll(filepath.Join(r.vmDir, testGolden)); err != nil {
		t.Fatal(err)
	}
	err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB)
	if err == nil || !strings.Contains(err.Error(), "--force-linux") || !strings.Contains(err.Error(), "emu vm doctor") {
		t.Errorf("no golden: %v; want a refusal naming --force-linux and emu vm doctor", err)
	}
	if proxied {
		t.Error("the proxy started before the refusal")
	}
	t.Setenv("HOME", t.TempDir()) // vm_dir's default, under it, is not there yet
	writeFile(t, filepath.Join(r.c.ConfigDir, "policy.toml"), "mem = \"16g\"\ncpus = 4\n")
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); err == nil || !strings.Contains(err.Error(), "no golden image in "+os.Getenv("HOME")) || !strings.Contains(err.Error(), "--force-linux") || proxied {
		t.Errorf("no vm_dir yet: %v (proxied %v)", err, proxied)
	}
}

// A macOS session leaves through the proxy VM, a clone of the Linux golden (D-511): with none, the session check refuses
// at once, naming emu vm golden linux, rather than after the proxy VM's supervisor gives up; and so does golden
// provisioning's package tunnel. An outdated vm-pf is refused before the proxy VM starts too.
func TestMacOSSessionWithoutALinuxGoldenRefusesBeforeTheProxyVM(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Doctor refuses a non-macOS host first (TestDoctorRefusesFirstOnLinux); the checks after it need a macOS host")
	}
	r := newRig(t)
	proxied := false
	r.d.ensureProxy = func(context.Context, *config.Config) error { proxied = true; return nil }
	if err := os.RemoveAll(filepath.Join(r.vmDir, testLinuxGolden)); err != nil {
		t.Fatal(err)
	}
	err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB)
	var ref sys.Refusal
	if !errors.As(err, &ref) || ref.Try != "emu vm golden linux" || !strings.Contains(ref.What, "no Linux golden image in "+r.vmDir) {
		t.Errorf("no Linux golden: %v; want a refusal naming emu vm golden linux", err)
	}
	e := goldenEnv(r)
	if _, err := e.packageForwards(context.Background(), 0); !errors.As(err, &ref) || ref.Try != "emu vm golden linux" {
		t.Errorf("provisioning without a Linux golden: %v; want a refusal naming emu vm golden linux", err)
	}
	writeFile(t, filepath.Join(r.vmDir, testLinuxGolden, vsockFile), "")
	writeFile(t, filepath.Join(r.c.Root, shippedDir, helperName), "#!/bin/sh\n# newer\n")
	if err := r.d.Doctor(context.Background(), repo.Path{Root: r.root}, 10*sys.GiB); !errors.As(err, &ref) || ref.Try != "emu vm install" {
		t.Errorf("drifted vm-pf: %v; want a refusal naming emu vm install", err)
	}
	if proxied {
		t.Error("the proxy VM started before a refusal")
	}
}

// connect prints the status the proxy gives a CONNECT, and nothing when it closes the connection, never answers or is
// not listening (the tunnel is not up yet): the checks compare it with the status each profile must get.
func TestSelfCheckConnectReportsTheProxysStatus(t *testing.T) {
	serve := func(reply string, hold bool) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = c.Close() }()
					// The client may send the request in several writes: read through the blank line.
					br := bufio.NewReader(c)
					var req strings.Builder
					for !strings.HasSuffix(req.String(), "\r\n\r\n") {
						line, err := br.ReadString('\n')
						req.WriteString(line)
						if err != nil {
							break
						}
					}
					if !strings.HasPrefix(req.String(), "CONNECT api.example:443 HTTP/1.1\r\n") {
						return
					}
					if reply != "" {
						_, _ = c.Write([]byte(reply))
					}
					if hold {
						_, _ = io.Copy(io.Discard, c) // a tunnel stays open until the client leaves
					}
				}()
			}
		}()
		return "http://" + l.Addr().String()
	}
	gone, _ := net.Listen("tcp", "127.0.0.1:0")
	deadURL := "http://" + gone.Addr().String()
	_ = gone.Close()
	for _, tc := range []struct{ name, url, want string }{
		{"allowed, tunnel open", serve("HTTP/1.1 200 Connection established\r\n\r\n", true), "200"},
		{"refused", serve("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n", false), "403"},
		{"closed without an answer", serve("", false), ""},
		{"nothing listening", deadURL, ""},
	} {
		// /bin/bash is the guest's 3.2 on a Mac, which is what the script runs under.
		out, err := exec.Command("/bin/bash", "-c", "p="+tc.url+"\n"+selfCheckConnect+"\nconnect api.example").Output()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := strings.TrimSpace(string(out)); got != tc.want {
			t.Errorf("%s: connect = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A clone kept after a failed export is flushed over ssh before the first SIGTERM; a clone about to be deleted is not
// (TestSessionOrder pins its events).
func TestKeptCloneIsFlushedBeforeTheStop(t *testing.T) {
	r := newRig(t)
	r.seed()
	ok := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		if name == sshPath && args[len(args)-1] == macLayout.catCommand() {
			r.event("ssh cat bundle")
			return exitCode(1)
		}
		return ok.run(ctx, name, args, c)
	})
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	got := r.log()
	flush, term := slices.Index(got, "ssh flush guest"), slices.Index(got, "signal emu-vm TERM")
	if flush < 0 || term < 0 || flush > term {
		t.Errorf("events %q; want the guest flushed before the first SIGTERM", got)
	}
	if !exists(r.clonePath(4242)) {
		t.Error("the clone of a failed export was deleted")
	}
}

// stderrOf returns what f writes to os.Stderr.
func stderrOf(t *testing.T, f func()) string {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = pw
	f()
	os.Stderr = old
	_ = pw.Close()
	b, _ := io.ReadAll(pr)
	return string(b)
}

// --max-build is measured once, in the booted guest at the export before the build output is removed, and warns when
// the output is above the limit. A limit of 0 measures nothing, and a failed measurement neither fails the export nor
// stays silent.
func TestMaxBuildWarnsAtTheEndOfAVMSession(t *testing.T) {
	for _, c := range []struct {
		name     string
		limit    sys.Size
		kib      string
		measured bool
		warn     string
	}{
		{"over", 5 * sys.GiB, "6291456\n", true, "above --max-build"},
		{"within", 8 * sys.GiB, "4194304\n", true, ""},
		{"unset", 0, "6291456\n", false, ""},
		{"unreadable", sys.GiB, "oops\n", true, "cannot measure build output"},
		{"failed", sys.GiB, "FAIL", true, "cannot measure build output"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.buildKiB = c.kib
			o := r.opts()
			o.MaxBuild, o.BuildOutput = c.limit, []string{"/out/"}
			var rc int
			var err error
			got := stderrOf(t, func() { rc, err = r.runSession(o) })
			if err != nil || rc != 0 {
				t.Fatalf("rc %d, err %v", rc, err)
			}
			log := strings.Join(r.log(), "\n")
			if n := strings.Count(log, "ssh size"); (n == 1) != c.measured {
				t.Errorf("size script ran %d times, want measured=%v:\n%s", n, c.measured, log)
			}
			if has := strings.Contains(got, "warning:"); has != (c.warn != "") || !strings.Contains(got, c.warn) {
				t.Errorf("stderr %q, want %q", got, c.warn)
			}
		})
	}
}

// movedOn adds n empty commits on top of the host repo's main with one git fast-import.
func movedOn(t *testing.T, host string, n int) {
	t.Helper()
	var b strings.Builder
	now := time.Now().Unix() // later than the seed: git's walk gives up early on a chain older than its parent
	for i := range n {
		from := "from refs/heads/main^0\n"
		if i > 0 {
			from = "from :" + strconv.Itoa(i) + "\n"
		}
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter t <t@t> %d +0000\ndata 1\nx\n%s\n", i+1, now+int64(i), from)
	}
	cmd := exec.Command("git", "-C", host, "fast-import", "--quiet")
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}
}

// A host that moved on by more commits than the haves sample still sends the commit the session was seeded at, which
// the workspace's record names, so the probe lists only what the session could lack and not the seed history.
func TestExportHavesNameTheRecordedHostHead(t *testing.T) {
	r := newRig(t)
	out, err := exec.Command("git", "-C", r.root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	seed := strings.TrimSpace(string(out))
	if err := workspace.Admit(context.Background(), r.c, r.slug, repo.Path{Root: r.root}, false, true); err != nil {
		t.Fatal(err)
	}
	if err := workspace.SetHostHead(r.c, r.slug, workspace.KindMacOS, seed); err != nil {
		t.Fatal(err)
	}
	movedOn(t, r.root, 20_000)
	if hv := hostHaves(context.Background(), r.c, r.root, r.slug, workspace.KindMacOS); !slices.Contains(hv, seed) || len(hv) > 40 {
		t.Errorf("%d haves, the recorded host head %s among them: %v", len(hv), seed, slices.Contains(hv, seed))
	}
	if err := workspace.SetHostHead(r.c, r.slug, workspace.KindMacOS, ""); err != nil {
		t.Fatal(err)
	}
	if hv := hostHaves(context.Background(), r.c, r.root, r.slug, workspace.KindMacOS); slices.Contains(hv, seed) {
		t.Errorf("haves hold the seed %s without a record", seed)
	}
}

// A status probe whose report is over the cap ends the export with the way to recover the clone, not with a partial
// report the host would take for the workspace's state.
func TestStatusOverTheCapFailsTheExport(t *testing.T) {
	r := newRig(t)
	chunk := []byte(strings.Repeat("x", 64<<10))
	g := guest{r: runnerFunc(func(ctx context.Context, _ string, _ []string, c cmdIO) error {
		for ctx.Err() == nil {
			_, _ = c.stdout.Write(chunk)
		}
		return ctx.Err()
	})}
	dir := t.TempDir()
	e := &exporter{s: &session{d: r.d}, g: g, dir: dir, limit: sys.GiB, left: sys.GiB}
	if err := e.status(context.Background(), "\n"); err == nil || !strings.Contains(err.Error(), "the clone can be recovered\n  try: emu import") {
		t.Fatalf("err %v; want the recovery advice", err)
	}
	if exists(filepath.Join(dir, statusFile)) {
		t.Error("a status report was stored")
	}
}

// A leftover that cannot boot right now (both slots held, the host's VM limit) is not a clone that will not recover:
// neither emu import nor emu run suggests discarding it, and the clone is kept. A boot that failed on the clone does.
func TestLeftoverBootBlockedDoesNotAdviseDiscard(t *testing.T) {
	const discard = "emu run --fresh --force"
	for name, setup := range map[string]func(*rig){
		"slots busy": func(r *rig) {
			for _, who := range []string{"a", "b"} {
				s, err := macSlots.take(r.c.HostStateDir, who)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(s.release)
			}
		},
		"host VM limit": func(r *rig) {
			r.d.fx.start = starterFunc(func(s procSpec) (proc, error) {
				_, _ = s.io.stderr.Write([]byte("Error Domain=VZErrorDomain Code=6 \"The maximum supported number of active virtual machines has been reached.\"\n"))
				p := &fakeProc{r: r, name: "emu-vm", ch: make(chan struct{})}
				p.exit(1)
				return p, nil
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			old := r.leftoverClone(999)
			r.guestSeeded = true
			setup(r)
			job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
			err := r.d.Export(context.Background(), r.idle(), job)
			if err == nil || strings.Contains(err.Error(), discard) || !strings.Contains(err.Error(), "emu import") ||
				strings.Contains(err.Error(), "--wait") {
				t.Errorf("Export err %v; want emu import, no discard advice and no --wait", err)
			}
			_, err = r.runSession(r.opts())
			if err == nil || strings.Contains(err.Error(), discard) || !strings.Contains(err.Error(), "right now") ||
				strings.Contains(err.Error(), "--wait") != (name == "slots busy") {
				t.Errorf("run err %v; want a refusal that says it cannot boot now, no discard advice, and --wait for busy slots", err)
			}
			if !exists(old) {
				t.Error("the leftover was deleted")
			}
		})
	}
}

// hostsLease is the lease of slot's repo hosts in the proxy's sessions directory (D-188).
func (r *rig) hostsLease(slot int) string {
	return filepath.Join(proxy.ProxyDir(r.c), "sessions", "vm-slot-"+strconv.Itoa(slot)+".lease")
}

// tunnelArgs are the arguments of the last tunnel the session started.
func (r *rig) tunnelArgs() []string {
	for i := len(r.starts) - 1; i >= 0; i-- {
		if slices.Contains(r.starts[i].args, "-N") {
			return r.starts[i].args
		}
	}
	return nil
}

// A session of a repo with its own hosts (D-182) runs on the macOS VM route (D-188): the hosts reach the proxy on its
// VM slot's listeners, and no other slot's, before its tunnel opens; the tunnel reaches that slot's listener; the
// session record names the slot; the slot's lease lasts while the tool runs, and the end drops the hosts and the lease
// once the tunnel is closed.
func TestSessionRepoHostsOnItsSlot(t *testing.T) {
	r := newRig(t)
	r.seed()
	other, err := macSlots.take(r.c.HostStateDir, "another VM") // slot 0
	if err != nil || other.n != 0 {
		t.Fatalf("slot %d: %v", other.n, err)
	}
	defer other.release()
	list := filepath.Join(proxy.ProxyDir(r.c), "sessions", "vm-slot-1.txt")
	r.onTool = func(*fakeProc) {
		if !exists(r.hostsLease(1)) {
			t.Error("slot 1 has no lease while the tool runs")
		}
		if b, _ := os.ReadFile(list); !strings.Contains(string(b), "hub.example\n") {
			t.Errorf("slot 1's host list while the tool runs: %q", b)
		}
	}
	o := r.opts()
	o.RepoAllowDev = []proxy.Host{"hub.example"}
	var started driver.SessionStart
	notes := &driver.SessionNotes{OnStart: func(s driver.SessionStart) { started = s }}
	if rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: o, Slug: r.slug, Notes: notes}); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	log := r.log()
	var at []int
	for i, e := range log {
		if e == "proxy reconfigure" {
			at = append(at, i)
		}
	}
	if tunnel, closed := slices.Index(log, "start ssh tunnel"), slices.Index(log, "signal tunnel TERM"); len(at) != 2 || at[0] > tunnel || at[1] < closed {
		t.Errorf("events %q; want the hosts applied before the tunnel opens and dropped after it closes", log)
	}
	if len(r.proxyConfs) != 2 || !strings.Contains(r.proxyConfs[0], " myportname vm1-llm-claude vm1-llm-claude-held ") ||
		!strings.Contains(r.proxyConfs[0], " vm1-dev-shell\n") || !strings.Contains(r.proxyConfs[0], "/vm-slot-1.txt\"") ||
		strings.Contains(r.proxyConfs[0], "vm0-") {
		t.Errorf("the proxy's sessions.conf at each reconfigure: %q; want slot 1's listeners and list, then none", r.proxyConfs)
	} else if strings.Contains(r.proxyConfs[1], "myportname") {
		t.Errorf("after the session the proxy still allows: %q", r.proxyConfs[1])
	}
	if !slices.Contains(r.tunnelArgs(), guestPort+":"+r.d.proxyVM().sock(3161)) {
		t.Errorf("tunnel %q; want the relay's socket for slot 1's vm1-dev-claude listener (3161)", r.tunnelArgs())
	}
	if started.VMSlot == nil || *started.VMSlot != 1 {
		t.Errorf("the session record's slot: %v, want 1", started.VMSlot)
	}
	if exists(r.hostsLease(1)) {
		t.Error("slot 1's lease outlived the session")
	}
}

// Lost egress cancels the session; its repo's hosts are still dropped from the slot.
func TestLostEgressDropsTheRepoHosts(t *testing.T) {
	r := newRig(t)
	r.seed()
	reconfigure := r.d.reconfigure
	r.d.reconfigure = func(ctx context.Context, m map[string]string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return reconfigure(ctx, m)
	}
	r.toolHangs = true
	r.onTool = func(*fakeProc) { go r.tunnelProc.exit(255) }
	o := r.opts()
	o.RepoAllowDev = []proxy.Host{"hub.example"}
	if rc, err := r.runSession(o); err != nil || rc != exitEgressLost {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if exists(r.hostsLease(0)) {
		t.Error("slot 0's lease outlived the session")
	}
}

// A session whose slot's last session was killed while it held repo hosts drops them before its tunnel opens, though
// its own repo has none, and leaves the slot without a lease (D-188): it never reaches the killed session's hosts.
func TestSessionDropsStaleSlotHosts(t *testing.T) {
	r := newRig(t)
	r.seed()
	killed := proxy.SlotLease{Slot: 0, Session: "other-99.bundle", Slug: "other", PID: 99}
	if err := proxy.StartSlotHosts(context.Background(), r.c, killed, []proxy.Host{"old.example"}, func(context.Context, map[string]string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	log := r.log()
	if n, at, tunnel := len(r.proxyConfs), slices.Index(log, "proxy reconfigure"), slices.Index(log, "start ssh tunnel"); n != 1 || at < 0 || at > tunnel {
		t.Errorf("events %q; want one reconfigure, before the tunnel opens", log)
	}
	if len(r.proxyConfs) == 1 && strings.Contains(r.proxyConfs[0], "myportname") {
		t.Errorf("the killed session's hosts are still on the proxy when the tunnel opens: %q", r.proxyConfs[0])
	}
	if exists(r.hostsLease(0)) {
		t.Error("the killed session's lease is still there")
	}
}

// emu reap drops the repo hosts and the lease a killed session left on a slot no emu VM holds, and keeps a held slot's
// (D-188).
func TestReapDropsStaleSlotHosts(t *testing.T) {
	r := newRig(t)
	r.looked()
	held, err := macSlots.take(r.c.HostStateDir, "a live session") // slot 0
	if err != nil || held.n != 0 {
		t.Fatalf("slot %d: %v", held.n, err)
	}
	defer held.release()
	for _, l := range []proxy.SlotLease{{Slot: 0, Session: "live-1.bundle", Slug: "live", PID: 1}, {Slot: 1, Session: "dead-2.bundle", Slug: "dead", PID: 2}} {
		if err := proxy.StartSlotHosts(context.Background(), r.c, l, []proxy.Host{proxy.Host(l.Slug + ".example")}, func(context.Context, map[string]string) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	r.reap()
	if !exists(r.hostsLease(0)) || exists(r.hostsLease(1)) {
		t.Errorf("leases after the reap: slot 0 %v, slot 1 %v; want the held slot's kept and the free slot's dropped", exists(r.hostsLease(0)), exists(r.hostsLease(1)))
	}
	if len(r.proxyConfs) != 1 || !strings.Contains(r.proxyConfs[0], "vm0-") || strings.Contains(r.proxyConfs[0], "vm1-") {
		t.Errorf("the proxy's sessions.conf at the reap: %q; want slot 0's rule alone", r.proxyConfs)
	}
}

// A sync queued with a reset (emu task send --base) carries the commit to the guest's sync script; a reset file that
// names no commit is refused rather than passed on.
func TestQueuedSyncCarriesItsReset(t *testing.T) {
	r := newRig(t)
	r.seed()
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("ab", 20)
	if err := r.d.Sync(context.Background(), r.idle(), repo.Path{Root: r.root}, src, commit); err != nil {
		t.Fatal(err)
	}
	w := r.d.ws(r.slug)
	ss, err := w.syncs()
	if err != nil || len(ss) != 1 || ss[0].reset != commit || !strings.Contains(macLayout.syncCommand(ss[0]), "RESET="+commit) {
		t.Fatalf("queued syncs %+v, %v; want one resetting to %s", ss, err, commit)
	}
	if err := os.WriteFile(syncReset(ss[0].bundle), []byte("main; rm -rf ~\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.syncs(); err == nil || !strings.Contains(err.Error(), "want the commit to reset to") {
		t.Errorf("a reset file naming no commit: %v", err)
	}
}

// A task's runner reads what the tool prints while the tool still runs (emu task status's activity), not at its end.
func TestToolOutputReachesTheCallerWhileTheToolRuns(t *testing.T) {
	r := newRig(t)
	r.seed()
	o := r.opts()
	var out bytes.Buffer
	o.Stdout = &out
	during := ""
	r.onTool = func(*fakeProc) {
		r.mu.Lock()
		spec := r.starts[len(r.starts)-1]
		r.mu.Unlock()
		_, _ = io.WriteString(spec.io.stdout, "an event\n")
		during = out.String()
	}
	if rc, err := r.runSession(o); err != nil || rc != 0 || during != "an event\n" {
		t.Errorf("rc %d, err %v; the caller read %q while the tool ran", rc, err, during)
	}
}
