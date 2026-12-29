package proxy

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
)

// slotRig is a sessions directory with a lock and a reconfigure that count their calls; locked says whether the lock
// is held, reconfigure fails while fail is set, and onReconfigure runs at each call, before the proxy would read the
// files.
type slotRig struct {
	h             slotHosts
	locks, calls  int
	locked, fail  bool
	onReconfigure func()
}

func newSlotRig(t *testing.T) *slotRig {
	t.Helper()
	proxyDir := t.TempDir()
	if err := EnsureSessionsConf(proxyDir); err != nil {
		t.Fatal(err)
	}
	r := &slotRig{}
	r.h = slotHosts{dir: sessionsDirOf(proxyDir),
		lock: func(context.Context) (func(), error) {
			r.locks++
			r.locked = true
			return func() { r.locked = false }, nil
		},
		reconfigure: func(context.Context, map[string]string) error {
			r.calls++
			if r.onReconfigure != nil {
				r.onReconfigure()
			}
			if r.fail {
				return errors.New("squid: FATAL")
			}
			return nil
		}}
	return r
}

// rules is what the rendered sessions.conf allows (sessionRules), read back from the directory.
func (r *slotRig) rules(t *testing.T) map[string][]string {
	t.Helper()
	st, err := readSessionState(r.h.dir)
	if err != nil {
		t.Fatal(err)
	}
	files := renderSessions(st)
	conf, err := os.ReadFile(filepath.Join(r.h.dir, sessionsConf))
	if err != nil || string(conf) != files[sessionsConf] {
		t.Fatalf("sessions.conf %q (%v) is not the state's %q", conf, err, files[sessionsConf])
	}
	return sessionRules(t, files)
}

func (r *slotRig) lease(t *testing.T, slot int) (SlotLease, bool) {
	t.Helper()
	l, err := readLease(r.h.dir, slot)
	if errors.Is(err, os.ErrNotExist) {
		return SlotLease{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return l, true
}

// on is the key sessionRules gives the hosts allowed on slot's listeners.
func on(slot int) string { return strings.Join(vmSlotNames(slot), " ") }

func names(hs []Host) []string {
	var out []string
	for _, h := range hs {
		out = append(out, string(h))
	}
	return out
}

// Two concurrent VM sessions of different repos (D-188): each repo's hosts are allowed on its own slot's listeners and
// on no other listener, beside a container session's on its subnet, and every rule ends in the private-address ACLs.
func TestRenderSessionsSlots(t *testing.T) {
	subnet := netip.MustParsePrefix("172.30.64.16/28")
	st := setSlot(setSlot(sessionState{"emu-c-1-net": {Subnet: subnet, Hosts: []Host{"c.example"}}}, 0, []Host{"a.example"}, false),
		1, []Host{"b.example", "b2.example"}, false)
	got := sessionRules(t, renderSessions(st))
	want := map[string][]string{subnet.String(): {"c.example"}, on(0): {"a.example"}, on(1): {"b.example", "b2.example"}}
	if len(got) != len(want) {
		t.Fatalf("rules %v, want %v", got, want)
	}
	for from, hosts := range want {
		if !slices.Equal(got[from], hosts) {
			t.Errorf("%s reaches %v, want %v", from, got[from], hosts)
		}
	}
	for _, name := range vmSlotNames(0) {
		if !strings.HasPrefix(name, "vm0-") {
			t.Errorf("slot 0's rule names %s", name)
		}
	}
	// A container session's start on another subnet leaves the slots' entries alone.
	if next := startSession(st, "emu-d-2-net", netip.MustParsePrefix("172.30.64.32/28"), nil); len(next) != 3 {
		t.Errorf("a container start dropped a slot's entry: %v", next)
	}
}

// A macOS VM verify run's verify_allow hosts (D-191) are allowed on its slot's verify listener alone, never on the
// slot's session listeners, and a session that later takes the slot replaces them with its own on those.
func TestRenderSessionsVerifySlot(t *testing.T) {
	st := setSlot(nil, 1, []Host{"v.example"}, true)
	got := sessionRules(t, renderSessions(st))
	if len(got) != 1 || !slices.Equal(got[VMVerifyListener(1).Name], []string{"v.example"}) {
		t.Fatalf("a verify run's rules %v; want v.example on %s alone", got, VMVerifyListener(1).Name)
	}
	if err := checkSessionEntries(st); err != nil {
		t.Errorf("the verify run's entry: %v", err)
	}
	got = sessionRules(t, renderSessions(setSlot(st, 1, []Host{"s.example"}, false)))
	if len(got) != 1 || !slices.Equal(got[on(1)], []string{"s.example"}) {
		t.Errorf("after a session took the slot: %v", got)
	}
	if a, b := (sessionEntry{Slot: new(1), Hosts: []Host{"x.example"}}), (sessionEntry{Slot: new(1), Verify: true, Hosts: []Host{"x.example"}}); a.sameFrom(b) {
		t.Error("a session's and a verify run's entry on one slot count as the same rule")
	}
}

// A slot's lease is written before its hosts reach the proxy and removed after they have left it; a session without
// hosts on a slot without a lease costs no lock and no reconfigure.
func TestSlotHostsLeaseLifecycle(t *testing.T) {
	r := newSlotRig(t)
	ctx := context.Background()
	if err := r.h.start(ctx, SlotLease{Slot: 0, Session: "a-1.bundle"}, nil); err != nil || r.locks != 0 || r.calls != 0 {
		t.Fatalf("a host-less start: %v, %d locks, %d reconfigures; want nothing done", err, r.locks, r.calls)
	}
	a := SlotLease{Slot: 0, Session: "a-1.bundle", Slug: "a", PID: 11}
	r.onReconfigure = func() {
		if l, ok := r.lease(t, 0); !ok || l != a {
			t.Errorf("at the reconfigure the lease is %+v (%v); it must be written first", l, ok)
		}
	}
	if err := r.h.start(ctx, a, []Host{"a.example"}); err != nil || r.calls != 1 {
		t.Fatalf("start: %v, %d reconfigures", err, r.calls)
	}
	if got := r.rules(t); !slices.Equal(got[on(0)], []string{"a.example"}) || len(got) != 1 {
		t.Errorf("after the start: %v", got)
	}
	r.onReconfigure = nil
	if err := r.h.end(ctx, 0); err != nil || r.calls != 2 {
		t.Fatalf("end: %v, %d reconfigures", err, r.calls)
	}
	if got := r.rules(t); len(got) != 0 {
		t.Errorf("after the end: %v", got)
	}
	if _, ok := r.lease(t, 0); ok {
		t.Error("the lease outlived its session's end")
	}
	locks := r.locks
	if err := r.h.end(ctx, 0); err != nil || r.locks != locks || r.calls != 2 {
		t.Errorf("a second end: %v, %d more locks; want nothing done", err, r.locks-locks)
	}
}

// A session killed in a slot leaves its lease and hosts. The slot's next session drops them before its tunnel opens,
// with hosts of its own or without, so it never reaches the killed session's hosts; the other slot keeps its own.
func TestSlotHostsStaleLeaseRewritten(t *testing.T) {
	ctx := context.Background()
	for _, next := range [][]Host{nil, {"new.example"}} {
		r := newSlotRig(t)
		if err := r.h.start(ctx, SlotLease{Slot: 0, Session: "killed-1.bundle"}, []Host{"old.example"}); err != nil {
			t.Fatal(err)
		}
		if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "other-2.bundle"}, []Host{"other.example"}); err != nil {
			t.Fatal(err)
		}
		// The killed session's emu run never ends it. The slot's next session:
		n := SlotLease{Slot: 0, Session: "next-3.bundle", Slug: "next", PID: 3}
		if err := r.h.start(ctx, n, next); err != nil {
			t.Fatal(err)
		}
		got := r.rules(t)
		if !slices.Equal(got[on(0)], names(next)) {
			t.Errorf("next hosts %v: slot 0 reaches %v", next, got[on(0)])
		}
		if !slices.Equal(got[on(1)], []string{"other.example"}) {
			t.Errorf("next hosts %v: slot 1 reaches %v, want its own", next, got[on(1)])
		}
		l, ok := r.lease(t, 0)
		switch {
		case len(next) == 0 && ok:
			t.Errorf("a host-less session left the stale lease %+v", l)
		case len(next) > 0 && (!ok || l != n):
			t.Errorf("slot 0's lease %+v (%v), want the new session's", l, ok)
		}
	}
}

// While another holder has the sessions lock, as a proxy VM setting up its services does, the wait for it ends with the
// context: nothing changes, so the lease stays for the next call, which drops the entry and the lease.
func TestSlotHostsLockWaitEndsWithTheContext(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := EnsureSessionsConf(ProxyDir(c)); err != nil {
		t.Fatal(err)
	}
	r := &slotRig{h: slotHosts{dir: sessionsDirOf(ProxyDir(c))}}
	ok := func(context.Context, map[string]string) error { return nil }
	lease := SlotLease{Slot: 0, Session: "a-1.bundle", Slug: "a", PID: 11}
	if err := StartSlotHosts(context.Background(), c, lease, []Host{"a.example"}, ok); err != nil {
		t.Fatal(err)
	}
	release, err := c.LockFile(sessionsLock)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for what, call := range map[string]func(context.Context) error{
		"end": func(ctx context.Context) error { return EndSlotHosts(ctx, c, 0, ok) },
		"start": func(ctx context.Context) error {
			return StartSlotHosts(ctx, c, SlotLease{Slot: 0, Session: "b-2.bundle"}, []Host{"b.example"}, ok)
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- call(ctx) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), sessionsLock) {
				t.Errorf("%s: %v; want the deadline's error naming the lock %s", what, err, sessionsLock)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s still waits for the lock after its context ended", what)
		}
		if l, held := r.lease(t, 0); !held || l != lease {
			t.Fatalf("%s: lease %+v (%v), want %+v kept", what, l, held, lease)
		}
	}
	release()
	if err := EndSlotHosts(context.Background(), c, 0, ok); err != nil {
		t.Fatal(err)
	}
	if got := r.rules(t); len(got) != 0 {
		t.Errorf("after the end: %v", got)
	}
	if l, held := r.lease(t, 0); held {
		t.Errorf("the lease %+v outlived the end", l)
	}
}

// A reconfigure the proxy refuses fails the start or the end and keeps the lease, so the slot's next holder or emu
// reap tries again; the proxy's files stay as they were. The proxy may have read a failed start's files, so its end
// reconfigures though the state holds nothing of it.
func TestSlotHostsFailedReconfigureKeepsLease(t *testing.T) {
	ctx := context.Background()
	r := newSlotRig(t)
	r.fail = true
	if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "a-1.bundle"}, []Host{"a.example"}); err == nil {
		t.Fatal("a refused reconfigure did not fail the start")
	}
	if _, ok := r.lease(t, 1); !ok {
		t.Error("the failed start's lease is gone")
	}
	if got := r.rules(t); len(got) != 0 {
		t.Errorf("rules after the refused start: %v", got)
	}
	r.fail = false
	calls := r.calls
	if err := r.h.end(ctx, 1); err != nil || r.calls != calls+1 {
		t.Errorf("the failed start's end: %v, %d reconfigures; want one", err, r.calls-calls)
	}
	if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "b-2.bundle"}, []Host{"b.example"}); err != nil {
		t.Fatal(err)
	}
	r.fail = true
	if err := r.h.end(ctx, 1); err == nil {
		t.Error("an end whose reconfigure is refused succeeded")
	}
	if _, ok := r.lease(t, 1); !ok {
		t.Error("a failed end removed the lease")
	}
	if got := r.rules(t); !slices.Equal(got[on(1)], []string{"b.example"}) {
		t.Errorf("rules after the refused end: %v; want the proxy's as they were", got)
	}
	r.fail = false
	if err := r.h.end(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.lease(t, 1); ok {
		t.Error("the lease outlived a successful end")
	}
}

// A reconfigure can fail after the proxy has read the files, as when the start is interrupted. Until one succeeds the
// proxy counts as holding them: the end, or when that fails too the slot's next holder, reconfigures without the hosts.
func TestSlotHostsInterruptedStartLeavesNoHosts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		endFail bool
	}{{"the end drops them", false}, {"the next holder drops them", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := newSlotRig(t)
			var live string // the sessions.conf the proxy read last
			apply := r.h.reconfigure
			r.h.reconfigure = func(ctx context.Context, files map[string]string) error {
				live = files[sessionsConf]
				return apply(ctx, files)
			}
			r.fail = true
			if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "a-1.bundle"}, []Host{"a.example"}); err == nil {
				t.Fatal("an interrupted reconfigure did not fail the start")
			}
			if !strings.Contains(live, slotKey(1)) {
				t.Fatalf("the proxy never read the slot's hosts: %q", live)
			}
			if tc.endFail {
				r.h.reconfigure = func(context.Context, map[string]string) error { return errors.New("ssh: connection lost") }
				if err := r.h.end(ctx, 1); err == nil {
					t.Error("an end that could not reach the proxy succeeded")
				}
				r.h.reconfigure = func(ctx context.Context, files map[string]string) error {
					live = files[sessionsConf]
					return apply(ctx, files)
				}
			}
			r.fail = false
			if !tc.endFail {
				if err := r.h.end(ctx, 1); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "b-2.bundle"}, nil); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(live, slotKey(1)) {
				t.Errorf("the slot's next holder still has the hosts: %q", live)
			}
			calls := r.calls
			if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "c-3.bundle"}, nil); err != nil || r.calls != calls {
				t.Errorf("a later start without hosts: %v, %d reconfigures; want none", err, r.calls-calls)
			}
		})
	}
}

// The container route's proxy and the proxy VM read the same state, and each has its own record of a failed
// reconfigure: a container session's successful one does not settle the proxy VM's.
func TestFailedReconfigureIsRecordedPerProxy(t *testing.T) {
	ctx := context.Background()
	r := newSlotRig(t)
	r.fail = true
	if err := r.h.start(ctx, SlotLease{Slot: 1, Session: "a-1.bundle"}, []Host{"a.example"}); err == nil {
		t.Fatal("a refused reconfigure did not fail the start")
	}
	r.fail = false
	subnet := netip.MustParsePrefix("10.1.0.16/28")
	ok := func(context.Context, map[string]string) error { return nil }
	if err := applySessions(ctx, r.h.dir, containerPending, func(st sessionState) sessionState {
		return startSession(st, "emu-a-net", subnet, []Host{"c.example"})
	}, ok); err != nil {
		t.Fatal(err)
	}
	calls := r.calls
	if err := r.h.end(ctx, 1); err != nil || r.calls != calls+1 {
		t.Errorf("the slot's end after a container session's start: %v, %d reconfigures; want one", err, r.calls-calls)
	}
}

// A start whose reconfigure fails leaves the slot's list as the slot's recorded holder had it, and a list that drifted
// anyway (an emu run killed between writing the list and recording the state) is rewritten by the slot's next start,
// even one with the recorded holder's own hosts: a reconfigure of the proxy for any other session would otherwise
// load the drifted list onto the slot.
func TestSlotHostsListDriftRewritten(t *testing.T) {
	r := newSlotRig(t)
	ctx := context.Background()
	a, b := []Host{"a.example"}, []Host{"b.example"}
	list := filepath.Join(r.h.dir, slotKey(0)+".txt")
	read := func() string {
		t.Helper()
		got, err := os.ReadFile(list)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	if err := r.h.start(ctx, SlotLease{Slot: 0, Session: "emu-vm-a", PID: 1}, a); err != nil {
		t.Fatal(err)
	}
	r.fail = true
	if err := r.h.start(ctx, SlotLease{Slot: 0, Session: "emu-vm-b", PID: 2}, b); err == nil {
		t.Fatal("a refused reconfigure did not fail the start")
	}
	r.fail = false
	if got := read(); strings.Contains(got, "b.example") {
		t.Fatalf("after a failed start the slot's list is %q; it must stay the recorded holder's", got)
	}
	if err := os.WriteFile(list, []byte("b.example\n"), 0o644); err != nil { // a killed apply's list
		t.Fatal(err)
	}
	calls := r.calls
	if err := r.h.start(ctx, SlotLease{Slot: 0, Session: "emu-vm-c", PID: 3}, a); err != nil {
		t.Fatal(err)
	}
	if r.calls == calls || strings.Contains(read(), "b.example") {
		t.Errorf("a start with the recorded hosts over a drifted list: %d reconfigures, list %q; want it rewritten and reconfigured",
			r.calls-calls, read())
	}
}

// emu reap drops a lease whose slot no process holds, and its hosts, and keeps a held slot's; it asks about a slot only
// under the sessions lock, and without a lease it takes no lock at all.
func TestReapSlotHosts(t *testing.T) {
	r := newSlotRig(t)
	ctx := context.Background()
	held := map[int]bool{0: true}
	var asked []int
	probe := func(s int) (bool, error) {
		if !r.locked {
			t.Error("a slot was probed outside the sessions lock")
		}
		asked = append(asked, s)
		return held[s], nil
	}
	if dropped, err := r.h.reap(ctx, probe); err != nil || dropped != nil || r.locks != 0 || len(asked) != 0 {
		t.Fatalf("reap without a lease: %v, %v, %d locks, asked %v", dropped, err, r.locks, asked)
	}
	live := SlotLease{Slot: 0, Session: "live-1.bundle", Slug: "live", PID: 1}
	dead := SlotLease{Slot: 1, Session: "dead-2.bundle", Slug: "dead", PID: 2}
	for _, l := range []SlotLease{live, dead} {
		if err := r.h.start(ctx, l, []Host{Host(l.Slug + ".example")}); err != nil {
			t.Fatal(err)
		}
	}
	r.locks = 0
	dropped, err := r.h.reap(ctx, probe)
	if err != nil || !slices.Equal(dropped, []SlotLease{dead}) || r.locks != 1 {
		t.Fatalf("reap: %v, %v, %d locks; want the dead session's lease dropped under one lock", dropped, err, r.locks)
	}
	got := r.rules(t)
	if !slices.Equal(got[on(0)], []string{"live.example"}) || len(got) != 1 {
		t.Errorf("after the reap: %v; want the live slot's hosts alone", got)
	}
	if _, ok := r.lease(t, 0); !ok {
		t.Error("the held slot lost its lease")
	}
}

// An entry that cannot be rendered never reaches the proxy: a slot entry under another slot's name, a slot that does
// not exist, or a container entry without a subnet.
func TestCheckSessionEntries(t *testing.T) {
	one, none := 1, VMSlots
	for _, st := range []sessionState{
		{slotKey(0): {Slot: &one, Hosts: []Host{"a.example"}}},
		{slotKey(none): {Slot: &none, Hosts: []Host{"a.example"}}},
		{"emu-a-net": {Hosts: []Host{"a.example"}}},
	} {
		if err := checkSessionEntries(st); err == nil {
			t.Errorf("%v accepted", st)
		}
	}
	if err := checkSessionEntries(setSlot(nil, 1, []Host{"a.example"}, false)); err != nil {
		t.Errorf("slot 1's entry: %v", err)
	}
}
