package vm

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// hostSleeps lets d pass while the host sleeps, which the guest's clock does not count.
func (r *rig) hostSleeps(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clk.mu.Lock()
	defer r.clk.mu.Unlock()
	r.clk.slept += d
	r.guestOff -= d
}

// setBy is clockSets so far.
func (r *rig) setBy() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.clockSets)
}

// A golden's clock stands still while no VM runs it: a session of an old one starts with the host's time, set over the
// admin's login in the call that reads the identity, before anything of the session's is in the guest.
func TestSessionStartsWithTheHostsClock(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.guestOff = -21 * 24 * time.Hour
	var atTool time.Duration
	r.onTool = func(*fakeProc) { atTool = r.guestOffset() }
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if atTool.Abs() > 2*time.Second {
		t.Errorf("the tool started with the guest's clock %s off the host's", atTool)
	}
	if want := []string{"admin session id"}; !slices.Equal(r.clockSets, want) {
		t.Errorf("the clock was set by %q; want %q", r.clockSets, want)
	}
}

// A command that took long to reach the guest leaves its clock behind by that long: it is set once more, with that
// time added, over the host key the guest has made meanwhile. One that is still off is said.
func TestSlowConnectionSetsTheClockAgain(t *testing.T) {
	for _, tc := range []struct {
		name string
		slow []time.Duration // how long each command takes after it has set the clock's value
		warn string
	}{
		{"steady", []time.Duration{6 * time.Second, 6 * time.Second}, ""},
		{"worse", []time.Duration{6 * time.Second, 20 * time.Second}, "warning: the guest's clock is 14s behind the host's"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.seed()
			r.pinGolden()
			// The guest takes and prints whole seconds, so the offset emu reads depends on the fraction of the host's
			// second and on the real time the commands take: both are fixed here.
			r.clk.still = true
			r.clk.made = time.Date(2026, 11, 26, 12, 0, 0, int(500*time.Millisecond), time.UTC)
			r.onClockSet = func() {
				d := tc.slow[len(r.clockSets)-1]
				r.guestOff -= d
				r.clk.late += d
			}
			var rc int
			var err error
			out := captureStderr(t, func() { rc, err = r.runSession(r.opts()) })
			if err != nil || rc != 0 {
				t.Fatalf("rc %d, err %v", rc, err)
			}
			if want := []string{"admin session id", "admin set clock"}; !slices.Equal(r.clockSets, want) {
				t.Errorf("the clock was set by %q; want %q", r.clockSets, want)
			}
			if tc.warn == "" && r.guestOff.Abs() > clockTolerance {
				t.Errorf("the guest's clock is %s off", r.guestOff)
			}
			if got := strings.Contains(out, "the guest's clock is"); got != (tc.warn != "") || !strings.Contains(out, tc.warn) {
				t.Errorf("stderr %q; want the warning %q", out, tc.warn)
			}
		})
	}
}

// A guest whose clock cannot be set gets no session.
func TestSessionRefusedWhenItsClockCannotBeSet(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.onClockSet = func() { r.guestOff = -time.Hour }
	r.fails = map[string]int{setClockAlone: 1}
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "cannot set the guest's clock") {
		t.Fatalf("err %v; want the session refused", err)
	}
	if got := r.log(); slices.Contains(got, "start ssh tunnel") {
		t.Errorf("events %q; want nothing after the clock", got)
	}
}

// While the host sleeps the guest's clock stands still. A running session's is set again once the host is awake.
func TestSessionClockFollowsTheHostsSleep(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.d.clockPoll = time.Second
	r.toolHangs = true
	r.onTool = func(p *fakeProc) {
		go func() {
			defer p.exit(0)
			before := len(r.setBy())
			r.hostSleeps(time.Hour)
			for deadline := time.Now().Add(10 * time.Second); len(r.setBy()) == before; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Error("the clock was not set after the host slept")
					return
				}
			}
		}()
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if off := r.guestOffset(); off.Abs() > clockTolerance {
		t.Errorf("the guest's clock is %s off after the host slept", off)
	}
	if want := []string{"admin session id", "admin set clock"}; !slices.Equal(r.setBy(), want) {
		t.Errorf("the clock was set by %q; want %q: once for the sleep", r.setBy(), want)
	}
}

// The proxy VM's supervisor sets its guest's clock after the host slept.
func TestProxyVMClockFollowsTheHostsSleep(t *testing.T) {
	r := newRig(t)
	releaseUseForTest(t)
	r.useTmp(shortTmp(t))
	p := r.d.proxyVM()
	g, admin, err := p.guest()
	if err != nil {
		t.Fatal(err)
	}
	vm := &fakeProc{name: "emu-vm", r: r, ch: make(chan struct{})}
	relay := &fakeProc{name: "relay", r: r, ch: make(chan struct{})}
	b := &proxyBoot{p: p, vm: &vmProc{p: vm, clk: r.clk}, relay: relay, g: g, admin: admin, clock: watchClock(r.clk, g, admin, &linuxLayout)}
	r.hostSleeps(8 * time.Hour)
	r.onClockSet = func() { vm.exit(0) }
	if why, _ := p.watch(context.Background(), b, time.Hour); why != proxyCrashed {
		t.Fatalf("watch ended with %q", why)
	}
	if off := r.guestOffset(); off.Abs() > clockTolerance {
		t.Errorf("the proxy VM's clock is %s off after the host slept", off)
	}
}

// A failure is said once for as long as it lasts, and the tries go on.
func TestClockWatchSaysAFailureOnce(t *testing.T) {
	r := newRig(t)
	g := guest{r: r, host: "192.168.64.7", known: "K"}
	w := watchClock(r.clk, g, login{user: "admin", key: "/k"}, &macLayout)
	ctx := context.Background()
	if err := w.check(ctx); err != nil || len(r.log()) != 0 {
		t.Fatalf("err %v, events %q; want nothing done while the clocks agree", err, r.log())
	}
	r.fails = map[string]int{setClockAlone: 1}
	r.hostSleeps(time.Minute)
	if err := w.check(ctx); err == nil || !strings.Contains(err.Error(), "cannot set the guest's clock") {
		t.Errorf("first failure: %v", err)
	}
	if err := w.check(ctx); err != nil {
		t.Errorf("second failure: %v; want it said once", err)
	}
	r.fails = nil
	if err := w.check(ctx); err != nil || r.guestOff.Abs() > clockTolerance {
		t.Errorf("err %v, offset %s; want the clock set", err, r.guestOff)
	}
	n := len(r.log())
	if err := w.check(ctx); err != nil || len(r.log()) != n {
		t.Errorf("err %v, %d events more; want nothing more to do", err, len(r.log())-n)
	}
}

// The provisioning guest's clock is right before its first step, and a leftover clone's before its export commits.
func TestClockSetWhenProvisioningAndRecovering(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	r.guestOff = -time.Hour
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	_, _ = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, provisionForwards{})
	var ssh []string
	for _, ev := range r.log() {
		if strings.HasPrefix(ev, "ssh ") {
			ssh = append(ssh, ev)
		}
	}
	if len(ssh) < 3 || ssh[1] != "ssh set clock" || r.guestOff.Abs() > clockTolerance {
		t.Errorf("guest commands %q, offset %s; want the clock set right after ssh answers", ssh, r.guestOff)
	}

	r = newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	r.guestOff = -time.Hour
	p, err := r.d.recoveryPlan(r.slug, r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.recoverClone(context.Background(), p, r.clonePath(999)); err != nil {
		t.Fatal(err)
	}
	if !inOrder(r.log(), []string{"ssh set clock", "ssh export"}) || r.guestOff.Abs() > clockTolerance {
		t.Errorf("events %q, offset %s; want the clock set before the export", r.log(), r.guestOff)
	}
}

// A clone's admin account is its golden's. A base image made since (emu vm golden create) may name its admin
// otherwise, so a leftover clone's clock is set over the account its session logged in as.
func TestLeftoverCloneOfAnEarlierBaseGetsTheHostsClock(t *testing.T) {
	r := newRig(t)
	r.guestAdmin = "admin"
	r.seed()
	r.fails = map[string]int{"export": 1} // the session leaves its clone unexported
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	writeFile(t, r.d.keys().adminUser(), "emuagent\n")
	r.fails = nil
	r.guestOff = -time.Hour
	p, err := r.d.recoveryPlan(r.slug, r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := captureStderr(t, func() { err = r.d.recoverClone(context.Background(), p, r.clonePath(4242)) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "cannot set the guest's clock") || r.guestOff.Abs() > clockTolerance {
		t.Errorf("guest offset %s, stderr %q; want the leftover's clock set", r.guestOff, out)
	}
}

// Each guest's commands take the time as its date reads it; macOS's takes whole seconds, the nearest.
func TestSetClockCommands(t *testing.T) {
	at := time.Unix(1798505662, 750_000_000)
	for lay, want := range map[*layout]string{
		&macLayout:   "/usr/bin/sudo -n /bin/date -u -f %s 1798505663 </dev/null >/dev/null && X && /bin/date +%s",
		&linuxLayout: "/usr/bin/sudo -n /usr/bin/date -u -s @1798505662.750 </dev/null >/dev/null && X && /bin/date +%s",
	} {
		if got := lay.withClock(at, "X"); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
