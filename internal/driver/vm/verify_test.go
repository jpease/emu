package vm

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// git runs git in the rig's repo and returns its trimmed output.
func (r *rig) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.root, "-c", "user.name=t", "-c", "user.email=t@x", "-c", "maintenance.auto=false"}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// verifyJob is a verify run of an imported branch of the rig's repo: refs/agent/<slug>/feat, one commit past main,
// with no seed, so its whole history is sent as the bundle.
func (r *rig) verifyJob() importer.VerifyJob {
	r.t.Helper()
	commit := r.git("commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "feat")
	ref := "refs/agent/" + r.slug.String() + "/feat"
	r.git("update-ref", ref, commit)
	return importer.VerifyJob{Repo: r.root, Slug: r.slug, Ref: ref, Branch: "feat", Commit: commit, Command: "swift test", Key: "k"}
}

func (r *rig) verifyClone() string { return images{dir: r.vmDir}.scratchOf(verifyPurpose, 4242) }

// verifyEvents are a verify run's events from the clone to the deletion, the command's own run being ssh verify.
func (r *rig) verifyEvents(run ...string) []string {
	return slices.Concat([]string{
		"emu-vm clone --mac 02:65:6d:75:00:01",
		"start emu-vm run",
		"vm-pf up",
		"ssh ssh ready",
		"ssh session id",
		"start ssh tunnel",
		"ssh self-check verify",
		"ssh make work",
		"ssh verify",
	}, run, []string{"signal tunnel TERM"}, stopEvents, []string{"remove " + filepath.Base(r.verifyClone())})
}

// checkCleanedUp fails unless the run's clone is gone and both slots are free.
func (r *rig) checkCleanedUp() {
	r.t.Helper()
	if exists(r.verifyClone()) {
		r.t.Error("the verify clone was not deleted")
	}
	for n := range macSlots.count {
		f, ok, err := slotfile.TryLock(macSlots.path(r.c.HostStateDir, n))
		if err != nil || !ok {
			r.t.Errorf("slot %d still held after the verify run: %v", n, err)
			continue
		}
		_ = f.Close()
	}
}

// A verify run boots a throwaway scratch clone of the golden in a slot of its own, opens a tunnel that forwards the
// registry proxy alone, runs the verify script as the agent with the branch's bundle on its stdin, and stops and
// deletes the clone after it. Each class comes from the status channel, the timer and the exit status as on the
// container route, and the clone and the slot are gone however the run ended.
func TestVerifyRunsInAThrowawayClone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(r *rig)
		run   []string // events between the command's ssh and the teardown
		state func(importer.VerifyResult) bool
	}{
		{"passed", func(*rig) {}, nil, func(v importer.VerifyResult) bool { return v.Executed() && v.Exit == 0 && !v.TimedOut && !v.Flags() }},
		{"failed", func(r *rig) { r.verifyRC = 3 }, nil, func(v importer.VerifyResult) bool { return v.Executed() && v.Exit == 3 && !v.TimedOut && v.Flags() }},
		{"timed out", func(r *rig) { r.verifyHangs, r.d.verifyLimit = true, 300*time.Millisecond }, []string{"ssh kill agent"},
			func(v importer.VerifyResult) bool { return v.Executed() && v.TimedOut && v.Flags() }},
		{"could not start", func(r *rig) { r.verifyStatus, r.verifyRC = "none", 128 }, nil, func(v importer.VerifyResult) bool {
			return v.Ran && v.NotStarted && v.Exit == 128 && v.Flags() && strings.Contains(v.Reason, "before the verify command started")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.verifyOut = "Test Suite 'All tests' passed\n"
			tc.set(r)
			job := r.verifyJob()
			v := r.d.Verify(context.Background(), job)
			if !tc.state(v) {
				t.Errorf("result %+v", v)
			}
			if v.Commit != job.Commit || v.Image != testGolden || v.Output != r.verifyOut {
				t.Errorf("result lacks the commit, the golden or the output: %+v", v)
			}
			if got, want := r.log(), r.verifyEvents(tc.run...); !reflect.DeepEqual(got, want) {
				t.Errorf("events:\n got %q\nwant %q", got, want)
			}
			r.checkCleanedUp()
			if vm := r.starts[0]; vm.args[1] != r.verifyClone() {
				t.Errorf("emu-vm ran %s, want the scratch clone %s", vm.args[1], r.verifyClone())
			}
			// A verify run's deadline is its own: its start limit and its command's, not a --timeout from its slot.
			want := strconv.FormatInt(newAutoClock().t.Add(verifyStartLimit+r.d.verifyLimitOr(job)+exportGrace).Unix(), 10)
			if args := r.starts[0].args; args[slices.Index(args, "--deadline")+1] != want {
				t.Errorf("emu-vm run %q: want --deadline %s", args, want)
			}
			if r.users["verify"] != agentUser || r.users["self-check verify"] != "admin" {
				t.Errorf("the command ran as %q and the self-check as %q; want the agent and the admin", r.users["verify"], r.users["self-check verify"])
			}
			if in := r.stdins["verify"]; !strings.HasPrefix(in, "# v2 git bundle") && !strings.HasPrefix(in, "# v3 git bundle") {
				t.Errorf("the command's stdin is not the branch's bundle: %.40q", in)
			}
			remote := r.remotes[slices.IndexFunc(r.remotes, func(s string) bool { return strings.Contains(s, "emu-verify-started") })]
			for _, want := range []string{"EMU_VERIFY=1", "npm_config_registry=" + goproxyURL + "/npm/", "HEX_MIRROR=" + goproxyURL + "/hex",
				macLayout.work + "/repo", macLayout.verifySeed + "/objects", job.Ref, job.Commit} {
				if !strings.Contains(remote, want) {
					t.Errorf("the guest's command lacks %q:\n%s", want, remote)
				}
			}
			for _, s := range r.starts {
				if !slices.Contains(s.args, "-N") {
					continue
				}
				var fwd []string
				for i, a := range s.args {
					if a == "-R" || a == "-L" {
						fwd = append(fwd, a+" "+s.args[i+1])
					}
				}
				if want := []string{"-R " + guestGoProxy + ":" + r.d.proxyVM().sock(3150)}; !reflect.DeepEqual(fwd, want) {
					t.Errorf("the tunnel forwards %q, want the registry proxy alone %q", fwd, want)
				}
			}
		})
	}
}

// verifyTestHosts are a verify job's verify_allow hosts in the tests (D-191).
var verifyTestHosts = []proxy.Host{"assets.example.com"}

// The policy's verify_timeout is the command's limit on this route too: a command that outlives it is stopped there and
// timed out, with no test override of the limit.
func TestVerifyStopsAtThePolicyLimit(t *testing.T) {
	r := newRig(t)
	r.verifyHangs = true
	job := r.verifyJob()
	job.Timeout = 300 * time.Millisecond
	start := time.Now()
	v := r.d.Verify(context.Background(), job)
	if !v.Executed() || !v.TimedOut || !v.Flags() || time.Since(start) > time.Minute {
		t.Errorf("result %+v after %s; want timed out at the policy's limit", v, time.Since(start))
	}
	if !slices.Contains(r.log(), "ssh kill agent") {
		t.Errorf("events %q; want the agent's processes ended at the limit", r.log())
	}
}

// A verify run with verify_allow hosts (D-191) gives them to its slot's verify listener alone before its tunnel opens,
// forwards the guest's proxy port to that listener beside the registry proxy, checks that a host off the list is
// refused, and drops the hosts and the slot's lease once the tunnel is closed. Without hosts the tunnel forwards the
// registry proxy alone (TestVerifyRunsInAThrowawayClone).
func TestVerifyHostsOnTheSlotsVerifyListener(t *testing.T) {
	r := newRig(t)
	job := r.verifyJob()
	job.Hosts = []string{string(verifyTestHosts[0])}
	if v := r.d.Verify(context.Background(), job); !v.Executed() || v.Exit != 0 {
		t.Fatalf("result %+v", v)
	}
	log := r.log()
	var at []int
	for i, e := range log {
		if e == "proxy reconfigure" {
			at = append(at, i)
		}
	}
	if tunnel, closed := slices.Index(log, "start ssh tunnel"), slices.Index(log, "signal tunnel TERM"); len(at) != 2 || at[0] > tunnel || at[1] < closed ||
		!slices.Contains(log, "ssh self-check verify hosts") {
		t.Errorf("events %q; want the hosts applied before the tunnel opens, checked, and dropped after it closes", log)
	}
	if len(r.proxyConfs) != 2 || !strings.Contains(r.proxyConfs[0], " myportname vm0-verify\n") ||
		!strings.Contains(r.proxyConfs[0], "/vm-slot-0.txt\"") || strings.Contains(r.proxyConfs[0], "vm0-dev") || strings.Contains(r.proxyConfs[0], "vm0-llm") {
		t.Errorf("the proxy's sessions.conf at each reconfigure: %q; want slot 0's verify listener alone, then none", r.proxyConfs)
	} else if strings.Contains(r.proxyConfs[1], "myportname") {
		t.Errorf("after the run the proxy still allows: %q", r.proxyConfs[1])
	}
	var fwd []string
	for i, a := range r.tunnelArgs() {
		if a == "-R" || a == "-L" {
			fwd = append(fwd, a+" "+r.tunnelArgs()[i+1])
		}
	}
	pv := r.d.proxyVM()
	if want := []string{"-R " + guestPort + ":" + pv.sock(3170), "-R " + guestGoProxy + ":" + pv.sock(3150)}; !slices.Equal(slices.Sorted(slices.Values(fwd)), slices.Sorted(slices.Values(want))) {
		t.Errorf("the tunnel forwards %q, want slot 0's verify listener and the registry proxy %q", fwd, want)
	}
	if exists(r.hostsLease(0)) {
		t.Error("slot 0's lease outlived the verify run")
	}
	r.checkCleanedUp()
}

// With both VM slots held, the run is not run, says so naming both holders and the command that runs it again, and
// boots nothing: an import never waits for a slot.
func TestVerifyWithoutASlotIsNotRun(t *testing.T) {
	r := newRig(t)
	job := r.verifyJob()
	for _, h := range []string{"one session", "two session"} {
		s, err := macSlots.take(r.c.HostStateDir, h)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.release)
	}
	v := r.d.Verify(context.Background(), job)
	if v.Ran || !strings.Contains(v.Reason, "no VM slot") || !strings.Contains(v.Reason, "one session, pid") ||
		!strings.Contains(v.Reason, "two session, pid") || !strings.Contains(v.Reason, "try: emu verify --branch feat "+sys.ShellQuote(r.root)) {
		t.Errorf("result %+v; want not run for want of a slot, naming the holders and emu verify", v)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want nothing booted", got)
	}
}

// The base commit's run on the VM route is cached as on the container route: a second emu verify of the same HEAD
// boots a clone for HEAD only. Each run gets the seed's history in its guest.
func TestVerifyBaseRunIsCached(t *testing.T) {
	r := newRig(t)
	r.git("checkout", "-q", "-b", "feat")
	r.git("commit", "-q", "--allow-empty", "-m", "two")
	state := r.c.StateDir
	v := importer.Verification{Command: "swift test", Trunk: "main", Verifier: r.d,
		Store: importer.VerifyStore(state, r.slug), BaseStore: importer.VerifyBaseStore(state, r.slug),
		SeedDir: func() (string, error) { return os.MkdirTemp(t.TempDir(), "seed") }}
	clones := func() int {
		return len(slices.DeleteFunc(r.log(), func(e string) bool { return !strings.HasPrefix(e, "emu-vm clone") }))
	}
	if err := importer.VerifyManualTo(io.Discard, false, r.root, r.slug, nil, nil, "", v); err != nil {
		t.Fatal(err)
	}
	if n := clones(); n != 2 {
		t.Errorf("the first emu verify booted %d clones, want HEAD's and the base's", n)
	}
	if !slices.Contains(r.log(), "ssh extract verify seed") {
		t.Errorf("the seed's history was not sent into the guest: %q", r.log())
	}
	if err := importer.VerifyManualTo(io.Discard, false, r.root, r.slug, nil, nil, "", v); err != nil {
		t.Fatal(err)
	}
	if n := clones(); n != 3 {
		t.Errorf("after the second emu verify %d clones were booted, want one more for HEAD alone: the base is cached", n)
	}
	if !strings.Contains(r.remotes[len(r.remotes)-1], "refs/remotes/origin/main") {
		t.Error("the run lacks the base branch's ref")
	}
}

// emu reap deletes a verify clone whose process is gone and whose lock is free, as it does a killed provision's.
func TestReapDeletesAStrayVerifyClone(t *testing.T) {
	r := newRig(t)
	stray := images{dir: r.vmDir}.scratchOf(verifyPurpose, 99999)
	mkdirs(t, r.vmDir, filepath.Base(stray))
	if alive, err := pidAlive(99999); err != nil || alive {
		t.Skipf("pid 99999 runs here (%v)", err)
	}
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(stray) {
		t.Error("the stray verify clone is still there")
	}
}

// A verify run never starts on a route that is not set up: no golden is a refusal naming a command, before anything
// boots or the proxy starts.
func TestVerifyRefusesAnUnsetUpRoute(t *testing.T) {
	r := newRig(t)
	if err := os.RemoveAll(filepath.Join(r.vmDir, testGolden)); err != nil {
		t.Fatal(err)
	}
	v := r.d.Verify(context.Background(), r.verifyJob())
	if v.Ran || !strings.Contains(v.Reason, "not set up") || !strings.Contains(v.Reason, "try: emu vm doctor") {
		t.Errorf("result %+v", v)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want nothing booted", got)
	}
}

// A verify run keeps the repo's min_free, as its sessions do: it is not started below it, and emu-vm stops the VM
// there (#483).
func TestVerifyKeepsTheReposMinFree(t *testing.T) {
	r := newRig(t)
	job := r.verifyJob()
	job.MinFree = 20 * sys.GiB
	r.vmFree = 15 * sys.GiB
	if v := r.d.Verify(context.Background(), job); v.Ran || !strings.Contains(v.Reason, "20g") || len(r.log()) != 0 {
		t.Errorf("result %+v, events %q; want not run below min_free, nothing booted", v, r.log())
	}
	r.vmFree = 25 * sys.GiB
	if v := r.d.Verify(context.Background(), job); !v.Ran {
		t.Fatalf("result %+v", v)
	}
	args := r.starts[0].args
	if i := slices.Index(args, "--min-free"); i < 0 || args[i+1] != strconv.FormatInt(int64(20*sys.GiB), 10) {
		t.Errorf("emu-vm run %q: want --min-free of 20 GiB", args)
	}
}
