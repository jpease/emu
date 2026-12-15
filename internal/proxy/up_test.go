package proxy

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/goproxy"
)

func TestParsePortBase(t *testing.T) {
	for in, ok := range map[string]bool{
		"1024": true, "3128": true, strconv.Itoa(maxPortBase): true,
		"1023": false, strconv.Itoa(maxPortBase + 1): false, "03128": false, "+3128": false, "": false, "3e3": false,
	} {
		if _, err := parsePortBase(in); (err == nil) != ok {
			t.Errorf("parsePortBase(%q): err %v, want ok %v", in, err, ok)
		}
	}
}

// Each published port sits at the base plus its container port's distance from 3128, so the default base publishes
// each on its own number: slot 0's VM listeners at 3132-3149, the Go module proxy at 3150, slot 1's VM listeners at
// 3152-3169, the macOS slots' verify listeners at 3170-3171 (D-191) and the Linux slots' at 3172-3247 (D-400). The last
// Linux slot's verify listener, the highest, is 65535 at the highest base.
func TestHostPortsFor(t *testing.T) {
	shell := ClassOf("shell", false)
	for _, tc := range []struct {
		env                                                       string
		keys, vm, vmLast, goproxy, vm1, vm1Last, verify0, verify1 int
		ok                                                        bool
	}{
		{"", 3130, 3132, 3149, 3150, 3152, 3169, 3170, 3171, true},
		{"4000", 4002, 4004, 4021, 4022, 4024, 4041, 4042, 4043, true},
		{strconv.Itoa(maxPortBase), maxPortBase + 2, maxPortBase + 4, maxPortBase + 21, maxPortBase + 22, maxPortBase + 24, maxPortBase + 41, maxPortBase + 42, maxPortBase + 43, true},
		{"80", 0, 0, 0, 0, 0, 0, 0, 0, false},
	} {
		h, err := HostPortsFromEnv(func(k string) string {
			if k != portBaseEnv {
				t.Errorf("read %s", k)
			}
			return tc.env
		})
		if (err == nil) != tc.ok {
			t.Errorf("HostPortsFromEnv(%q): %v", tc.env, err)
			continue
		}
		if !tc.ok {
			continue
		}
		got := []int{h.Of(ListenerKeys), h.Of(VMListener(0, NetLLM, ClassOf("claude", false))), h.Of(VMListener(0, NetDev, shell)),
			h.GoProxy(), h.Of(VMListener(1, NetLLM, ClassOf("claude", false))), h.Of(VMListener(1, NetDev, shell)),
			h.Of(VMVerifyListener(0)), h.Of(VMVerifyListener(1))}
		if want := []int{tc.keys, tc.vm, tc.vmLast, tc.goproxy, tc.vm1, tc.vm1Last, tc.verify0, tc.verify1}; !slices.Equal(got, want) {
			t.Errorf("base %q: keys, slot 0's first and last VM, Go module proxy, slot 1's first and last VM, the slots' verify = %v; want %v", tc.env, got, want)
		}
		if img := h.Image(); img != h.GoProxy()+goproxy.ImagePort-goproxy.Port || img != h.Of(VMVerifyListener(VMSlots-1))+1 {
			t.Errorf("base %q: the image route at %d, want the port after the last Linux slot's verify listener", tc.env, img)
		}
		if tc.env == strconv.Itoa(maxPortBase) {
			if top := h.Image(); top != 65535 {
				t.Errorf("the image route at the highest base is %d, want 65535", top)
			}
		}
	}
}

func TestFilesDigest(t *testing.T) {
	a := FilesDigest(map[string]string{"allow-dev.txt": "a.example\n", "squid.conf": "x"})
	if b := FilesDigest(map[string]string{"squid.conf": "x", "allow-dev.txt": "a.example\n"}); a != b {
		t.Errorf("digest depends on map order: %s vs %s", a, b)
	}
	if b := FilesDigest(map[string]string{"allow-dev.txt": "", "squid.conf": "x"}); a == b {
		t.Error("removing a host from the allowlist left the digest unchanged")
	}
}

// A proxy started from older files is recreated when no session network exists and refuses the new session while
// any does; a current or absent proxy is left alone.
func TestPlanUp(t *testing.T) {
	for _, tc := range []struct {
		name       string
		running    bool
		have, want string
		live       int
		plan       upPlan
		err        string
	}{
		{"not running", false, "", "d2", 0, upKeep, ""},
		{"current", true, "d1", "d1", 3, upKeep, ""},
		{"older, no sessions", true, "d1", "d2", 0, upRecreate, ""},
		{"started before the label existed", true, "", "d2", 0, upRecreate, ""},
		{"older, sessions live", true, "d1", "d2", 2, upKeep,
			"the proxy is running an older allowlist; emu reload restarts it (live sessions: 2)"},
	} {
		plan, err := planUp(tc.running, tc.have, tc.want, tc.live)
		if plan != tc.plan || (tc.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%s: planUp = %v, %v; want %v, %q", tc.name, plan, err, tc.plan, tc.err)
		}
	}
}

// A session start that finds the proxy up and healthy (the quick path) runs nothing more, and so does not look at the
// log; a start that had to do work rotates once, after it succeeded.
func TestComposeUpRotatesOnlyAfterRealWork(t *testing.T) {
	runs := [][]string{{"up", "--wait", "proxy"}, {"up", "--wait", "goproxy"}}
	for _, tc := range []struct {
		name            string
		quick           func([]string) bool
		runErr          error // always nil: a failing run asks docker for the reason
		wantRuns, wantR int
		wantWorked      bool
	}{
		{"all quick", func([]string) bool { return true }, nil, 0, 0, false},
		{"one needs work", func(up []string) bool { return up[2] == "goproxy" }, nil, 1, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran, rotated := 0, 0
			worked, err := composeUp(context.Background(), runs,
				func(_ context.Context, up []string) bool { return tc.quick(up) },
				func(context.Context, []string) error { ran++; return tc.runErr },
				func() { rotated++ })
			if err != nil {
				t.Fatal(err)
			}
			if worked != tc.wantWorked {
				t.Errorf("worked = %v, want %v: a proxy compose replaced must be rejoined to live sessions", worked, tc.wantWorked)
			}
			if ran != tc.wantRuns || rotated != tc.wantR {
				t.Errorf("runs %d rotations %d, want %d and %d", ran, rotated, tc.wantRuns, tc.wantR)
			}
		})
	}
}

// fakeProject stands in for the docker side of the proxy's compose project. A compose run that starts while another
// is still running fails as compose does when two of them race on the same container ("the container name is already
// in use"), and is counted.
type fakeProject struct {
	mu        sync.Mutex
	digest    string // the running proxy's emu.proxy.digest label
	inFlight  int
	overlaps  int
	recreates int
}

// compose runs one compose call: it holds the project for a while, as a recreate and its health wait do, and reports
// whether another call overlapped it.
func (f *fakeProject) compose(do func()) (overlapped bool) {
	f.mu.Lock()
	f.inFlight++
	overlapped = f.inFlight > 1
	if overlapped {
		f.overlaps++
	}
	f.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight--
	if !overlapped {
		do()
	}
	return overlapped
}

func (f *fakeProject) steps(want string) upSteps {
	return upSteps{
		digest: func(context.Context) (string, bool) { f.mu.Lock(); defer f.mu.Unlock(); return f.digest, true },
		keepGo: func(context.Context, func(context.Context) (int, error)) (bool, error) { return false, nil },
		quick: func(_ context.Context, up []string) bool {
			if slices.Contains(up, "--force-recreate") {
				return false // quickUp never shortcuts a recreate
			}
			healthy := false
			overlapped := f.compose(func() { healthy = f.digest == want })
			return healthy && !overlapped
		},
		run: func(_ context.Context, up []string) error {
			if f.compose(func() {
				if slices.Contains(up, "--force-recreate") {
					f.recreates++
					f.digest = want
				}
			}) {
				return errors.New(`Conflict. The container name "/emu-proxy" is already in use`)
			}
			return nil
		},
		rotate: func(context.Context) {},
	}
}

// Two session starts at once, while the proxy needs recreating (an upgrade changed its files), both start: the second
// waits for the first's recreate and health wait under the proxy lock, then finds the proxy current and recreates
// nothing (#78, D-230).
func TestConcurrentUpsRecreateOnce(t *testing.T) {
	const want = "new-digest"
	t.Setenv(GoProxyImageEnv, "emu-goproxy:test")
	t.Setenv(ProxyDigestEnv, "")
	c := &config.Config{TmpDir: t.TempDir(), StateDir: t.TempDir()}
	f := &fakeProject{digest: "old-digest"}
	render := func() error { return os.Setenv(ProxyDigestEnv, want) }
	noLive := func(context.Context) (int, error) { return 0, nil }
	const starts = 2
	var wg sync.WaitGroup
	gate := make(chan struct{})
	started := make([]bool, starts)
	errs := make([]error, starts)
	for i := range starts {
		wg.Go(func() {
			<-gate
			started[i], errs[i] = up(context.Background(), c, render, noLive, f.steps(want))
		})
	}
	close(gate)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d: %v", i, err)
		}
	}
	if f.overlaps != 0 || f.recreates != 1 {
		t.Errorf("compose runs overlapped %d times, recreated the proxy %d times; want 0 and 1", f.overlaps, f.recreates)
	}
	if n := len(slices.DeleteFunc(slices.Clone(started), func(s bool) bool { return !s })); n != 1 {
		t.Errorf("%d starts report work done (started = %v); want only the one that recreated", n, started)
	}
}

// A start waits while another emu holds the proxy lock, and does nothing, not even render the files, until it is free.
func TestUpWaitsForTheProxyLock(t *testing.T) {
	t.Setenv(GoProxyImageEnv, "emu-goproxy:test")
	t.Setenv(ProxyDigestEnv, "")
	c := &config.Config{TmpDir: t.TempDir(), StateDir: t.TempDir()}
	unlock, err := c.LockFile(upLock)
	if err != nil {
		t.Fatal(err)
	}
	var rendered atomic.Bool
	done := make(chan error, 1)
	f := &fakeProject{digest: "d"}
	go func() {
		_, err := up(context.Background(), c, func() error { rendered.Store(true); return os.Setenv(ProxyDigestEnv, "d") },
			func(context.Context) (int, error) { return 0, nil }, f.steps("d"))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("up returned (%v) while another process held the proxy lock", err)
	case <-time.After(100 * time.Millisecond):
	}
	if rendered.Load() {
		t.Error("up rendered the proxy's files while another process held the proxy lock")
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !rendered.Load() {
		t.Error("up did not render the proxy's files once it held the lock")
	}
}
