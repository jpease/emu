package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// readyProbes is how many times the guest was asked for its filter's state (and, with the first, whether ssh answers).
func readyProbes(r *rig) int {
	n := 0
	for _, e := range r.log() {
		if e == "ssh ssh ready" {
			n++
		}
	}
	return n
}

// before reports whether every event equal to first comes before every event equal to later in events.
func before(events []string, first, later string) bool {
	last := slices.Index(events, later)
	for i, e := range events {
		if e == first && (last < 0 || i > last) {
			return false
		}
	}
	return last >= 0
}

// The guest's filter is loaded by a daemon that finishes after sshd already answers, and it drops the packets of a
// connection opened before it loaded: the session waits over short probes, and nothing long-lived (the tunnel) or
// trusted (the identity check, the self-check) runs until the record is there.
func TestSessionWaitsForTheGuestFilterBeforeAnythingLongLived(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pfStates = []string{filterPending, filterPending, filterPending, filterLoaded}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if n := readyProbes(r); n != 4 {
		t.Errorf("%d filter probes, want 4: the one that proved ssh and one per poll until loaded", n)
	}
	events := r.log()
	for _, later := range []string{"ssh session id", "start ssh tunnel", "ssh self-check dev"} {
		if !before(events, "ssh ssh ready", later) {
			t.Errorf("events %q; want every filter probe before %q", events, later)
		}
	}
}

// A guest whose filter is loaded when ssh first answers costs no extra round trip: the probe that proved ssh already
// said so.
func TestSessionWithTheFilterLoadedAtFirstProbeAddsNoRoundTrip(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if n := readyProbes(r); n != 1 {
		t.Errorf("%d filter probes, want 1", n)
	}
}

// A filter that never loads ends the boot within the bound with a message that says so, not the self-check's: nothing
// long-lived was opened and nothing was sent.
func TestSessionFailsClosedWhenTheFilterNeverLoads(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pfStates = []string{filterPending}
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "did not load within 2m0s") || strings.Contains(err.Error(), "predates") {
		t.Fatalf("err %v; want the filter's load timeout", err)
	}
	// The floor watch's own waits move the fake clock too, so the count is only bounded: it polled, and it stopped.
	if n := readyProbes(r); n < 10 || n > 125 {
		t.Errorf("%d probes; want repeated probes, no more than one a second for the 2 minute bound", n)
	}
	events := r.log()
	for _, bad := range []string{"ssh session id", "start ssh tunnel", "ssh self-check dev", "start ssh tool"} {
		if slices.Contains(events, bad) {
			t.Errorf("ran %q after the filter failed to load", bad)
		}
	}
	if !slices.Contains(events, "vm-pf down") {
		t.Errorf("events %q; want the VM stopped and the rules down", events)
	}
}

// A golden without the filter daemon never loads it: the boot refuses at once with the provisioning advice, after the
// one probe that proved ssh.
func TestSessionRefusesAGoldenWithoutTheFilterAtOnce(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pfStates = []string{filterAbsent}
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "no pf filter") || !strings.Contains(err.Error(), "emu vm golden provision") {
		t.Fatalf("err %v; want the refusal naming the provisioning command", err)
	}
	if n := readyProbes(r); n != 1 {
		t.Errorf("%d probes; want the refusal after the first", n)
	}
	if slices.Contains(r.log(), "start ssh tunnel") {
		t.Error("the tunnel started in a guest without the filter")
	}
}

// A recovery boot waits for a filter that is coming, because its export runs over shared connections too, but goes on
// in a clone of a golden before the filter: emu only exports from it, and refusing would lose the work in it.
func TestRecoveryBootWaitsForTheFilterAndToleratesAGoldenWithout(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	r.pfStates = []string{filterPending, filterPending, filterLoaded}
	job := importJob(t, r)
	if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
		t.Fatal(err)
	}
	if n := readyProbes(r); n != 3 {
		t.Errorf("%d probes, want 3", n)
	}
	if !before(r.log(), "ssh ssh ready", "ssh status") {
		t.Errorf("events %q; want the export after the wait", r.log())
	}

	r = newRig(t)
	r.seed()
	r.leftoverClone(999)
	r.guestSeeded = true
	r.pfStates = []string{filterAbsent}
	if err := r.d.Export(context.Background(), r.idle(), importJob(t, r)); err != nil {
		t.Errorf("recovery of a clone without the filter: %v", err)
	}
}

// emu vm doctor's throwaway clone waits for the filter before its checks open their long ssh, and a golden without
// it goes on to agent.sh check, which reports it.
func TestDoctorCloneWaitsForTheFilter(t *testing.T) {
	for name, tc := range map[string]struct {
		states []string
		probes int
	}{
		"pending then loaded": {[]string{filterPending, filterPending, filterLoaded}, 3},
		"no filter":           {[]string{filterAbsent}, 1},
	} {
		r := newRig(t)
		e := goldenEnv(r)
		writeFile(t, r.d.keys().agent(), "KEY")
		writeFile(t, r.d.keys().known(), "PIN")
		r.pfStates = tc.states
		// The fake guest lists no simulator runtimes, so the check ends in that error, after the steps tested here.
		if err := e.bootCheck(context.Background(), filepath.Join(r.vmDir, testGolden), "admin"); err != nil && !strings.Contains(err.Error(), "simctl") {
			t.Fatalf("%s: %v", name, err)
		}
		if n := readyProbes(r); n != tc.probes {
			t.Errorf("%s: %d probes, want %d", name, n, tc.probes)
		}
		if !before(r.log(), "ssh ssh ready", "ssh session id") {
			t.Errorf("%s: events %q; want the filter wait before the identity check", name, r.log())
		}
	}
}

// Provisioning's boot of a base clone and `golden create`'s first boot have no daemon to wait for (provisioning loads
// the filter in its guest-pf step): they never run the filter probe.
func TestProvisionBootDoesNotWaitForTheFilter(t *testing.T) {
	r := newRig(t)
	e := goldenEnv(r)
	s, err := macSlots.take(r.c.HostStateDir, "golden provision")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	r.pfStates = []string{filterPending}
	in := inputs{admin: "admin", xcode: "/Applications/Xcode.app", xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}}
	_, _ = e.bootAndProvision(context.Background(), s, e.img.scratch("provision"), &in, provisionForwards{})
	if r.pfProbes != 0 {
		t.Errorf("provisioning asked %d times for the filter's state", r.pfProbes)
	}
	if !slices.Contains(r.remotes, "true") {
		t.Errorf("remotes %q; want the plain ssh probe", r.remotes)
	}
}

// The probe prints loaded only for a root-owned record that says loaded and a root-owned, unwritable rules file (the
// self-check's own test), pending for a golden that has both daemon files and has not recorded yet, and absent for one
// that lacks either.
func TestFilterProbeScript(t *testing.T) {
	for _, tc := range []struct {
		name         string
		record       string
		conf, plist  bool
		owner, state string
	}{
		{"loaded", "loaded\n", true, true, "0", filterLoaded},
		{"loading", "", true, true, "0", filterPending},
		{"record not loaded", "failed\n", true, true, "0", filterPending},
		{"record written by a user", "loaded\n", true, true, "601", filterPending},
		{"no daemon", "", true, false, "0", filterAbsent},
		{"no rules", "", false, true, "0", filterAbsent},
		{"predates the filter", "", false, false, "0", filterAbsent},
	} {
		dir := t.TempDir()
		record, conf, plist := filepath.Join(dir, "loaded"), filepath.Join(dir, "guest-pf.conf"), filepath.Join(dir, "plist")
		if tc.record != "" {
			writeFile(t, record, tc.record)
		}
		if tc.conf {
			if err := os.WriteFile(conf, []byte("block drop in quick all\n"), 0o444); err != nil {
				t.Fatal(err)
			}
		}
		if tc.plist {
			writeFile(t, plist, "<plist/>")
		}
		script := strings.NewReplacer("/var/run/emu-guest-pf", record, "/etc/emu/guest-pf.conf", conf,
			"/Library/LaunchDaemons/dev.emu.guest-pf.plist", plist).Replace(filterScript)
		cmd := exec.Command("/bin/bash", "-c", "stat() { echo \"$OWNER\"; }\n"+script)
		cmd.Env = append(os.Environ(), "OWNER="+tc.owner)
		out, err := cmd.Output()
		if got := strings.TrimSpace(string(out)); err != nil || got != tc.state {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, tc.state)
		}
	}
}

// importJob is the export job emu import makes of the rig's workspace.
func importJob(t *testing.T, r *rig) importer.ExportJob {
	t.Helper()
	return importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
}
