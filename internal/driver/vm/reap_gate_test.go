package vm

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
)

func (c *autoClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// markPF records, as a session's pf up does, that the vm-pf rules may be loaded.
func (r *rig) markPF() {
	r.t.Helper()
	if err := markPF(r.c.StateDir); err != nil {
		r.t.Fatal(err)
	}
}

// looked records that a reap asked vm-pf just now, so the daily backstop is not due.
func (r *rig) looked() {
	r.t.Helper()
	if err := driver.Stamp(pfStamp(r.c.StateDir), r.clk.now()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) reap() {
	r.t.Helper()
	if err := r.d.Reap(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// vmPFCalls are the events that ran sudo vm-pf.
func (r *rig) vmPFCalls() []string {
	var out []string
	for _, e := range r.log() {
		if strings.HasPrefix(e, "vm-pf ") {
			out = append(out, e)
		}
	}
	return out
}

// An idle host with no VM, no marker and no token costs the reaper no sudo, however many ticks pass.
func TestReapStartsNoSudoOnAnIdleHost(t *testing.T) {
	r := newRig(t)
	r.looked()
	for range 50 {
		r.reap()
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want none on an idle host", got)
	}
}

// The backstop: with nothing to go by, reap still asks vm-pf once a day, which also covers a host that upgraded from
// an emu that wrote no marker.
func TestReapAsksVmPfOnceADayWithoutAMarker(t *testing.T) {
	r := newRig(t)
	r.pfRC["check"] = 3
	r.reap() // no stamp yet
	r.reap()
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf check"}) {
		t.Fatalf("first day: %q; want one check", got)
	}
	r.clk.advance(23 * time.Hour)
	r.reap()
	if got := r.vmPFCalls(); len(got) != 1 {
		t.Fatalf("after 23 h: %q; want no new check", got)
	}
	r.clk.advance(2 * time.Hour)
	r.pfRC["check"] = 0 // something loaded the anchor without a marker or a token
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf check", "vm-pf check", "vm-pf down"}) {
		t.Errorf("after 25 h: %q; want the backstop to find the rules and unload them", got)
	}
}

// vm-pf's own enable-reference file, which this user can stat, says the rules may be loaded even where no marker was
// written (a session of an emu that wrote none).
func TestReapLooksWhenTheTokenExists(t *testing.T) {
	r := newRig(t)
	r.looked()
	r.d.pfToken = filepath.Join(t.TempDir(), "emu-vm-pf.token")
	r.reap()
	if got := r.vmPFCalls(); len(got) != 0 {
		t.Fatalf("without a token: %q", got)
	}
	writeFile(t, r.d.pfToken, "12345\n")
	r.pfRC["check"] = 0
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf check", "vm-pf down"}) {
		t.Errorf("with a token: %q; want the rules unloaded", got)
	}
}

// A marker or token whose state cannot be read counts as present: the gate fails toward looking.
func TestPFMayBeLoadedWhenTheFilesCannotBeRead(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "state")
	writeFile(t, blocker, "not a directory") // state/vm/pf.loaded is then unreadable (ENOTDIR), not absent
	d := &Driver{c: &config.Config{StateDir: blocker}}
	if !d.pfMayBeLoaded() {
		t.Error("an unreadable marker was taken for an absent one")
	}
	d = &Driver{c: &config.Config{StateDir: filepath.Join(base, "empty")}, pfToken: filepath.Join(base, "none")}
	if d.pfMayBeLoaded() {
		t.Error("absent marker and token were taken for rules that may be loaded")
	}
}

// A session killed with -9 leaves the rules loaded and the marker behind; once its VM has gone, the next reap
// unloads them and removes the marker, and while a VM still runs it does not touch sudo.
func TestReapUnloadsTheRulesOfAKilledSession(t *testing.T) {
	r := newRig(t)
	r.looked() // the backstop is not what finds them
	var markerAtUp bool
	r.onPF = func(verb string) {
		if verb == "up" {
			markerAtUp = exists(pfMarker(r.c.StateDir))
		}
	}
	if err := r.d.pfc().up(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !markerAtUp {
		t.Error("vm-pf up ran before the marker was written: a reap in between would have looked at nothing")
	}
	// emu run is killed: no end. Its VM is still running.
	vmSlot, err := takeSlot(r.c.StateDir, "killed session")
	if err != nil {
		t.Fatal(err)
	}
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf up"}) {
		t.Errorf("a VM still runs: %q; want no check or down", got)
	}
	if !exists(pfMarker(r.c.StateDir)) {
		t.Fatal("the marker went while a VM ran")
	}

	vmSlot.release() // the VM exits with its emu run
	r.pfRC["check"] = 0
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf up", "vm-pf check", "vm-pf down"}) {
		t.Errorf("after the VM exited: %q; want the rules unloaded", got)
	}
	if exists(pfMarker(r.c.StateDir)) {
		t.Error("the marker stayed after the rules were unloaded")
	}
	r.events = nil
	r.reap()
	if got := r.log(); len(got) != 0 {
		t.Errorf("the next tick: %q; want none", got)
	}
}

// A down that fails leaves the marker, so the next tick tries again; a marker with nothing loaded is dropped.
func TestReapKeepsTheMarkerUntilVmPfIsDown(t *testing.T) {
	r := newRig(t)
	r.markPF()
	r.pfRC["check"], r.pfRC["down"] = 0, 1
	if err := r.d.Reap(context.Background()); err == nil {
		t.Fatal("a failed down was not reported")
	}
	if !exists(pfMarker(r.c.StateDir)) {
		t.Fatal("the marker went although vm-pf down failed")
	}
	r.pfRC["down"] = 0
	r.reap()
	if exists(pfMarker(r.c.StateDir)) {
		t.Error("the marker stayed after a down that worked")
	}

	r.markPF() // a reboot cleared the anchor: nothing is loaded
	r.pfRC["check"] = 3
	r.events = nil
	r.reap()
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf check"}) || exists(pfMarker(r.c.StateDir)) {
		t.Errorf("events %q, marker present %v; want one check and the marker dropped", got, exists(pfMarker(r.c.StateDir)))
	}
}

// The end of a session keeps the marker while another VM runs, and removes it only when its own down worked.
func TestSessionEndRemovesTheMarkerOnlyWithTheDown(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.markPF()
	other, err := takeSlot(r.c.StateDir, "other VM")
	if err != nil {
		t.Fatal(err)
	}
	r.d.pfc().end(ctx, 1-other.n)
	if got := r.vmPFCalls(); !reflect.DeepEqual(got, []string{"vm-pf check"}) || !exists(pfMarker(r.c.StateDir)) {
		t.Fatalf("with another VM running: %q, marker %v; want a check and the marker kept", got, exists(pfMarker(r.c.StateDir)))
	}
	other.release()

	r.events = nil
	r.pfRC["down"] = 1
	r.d.pfc().end(ctx, 0)
	if !exists(pfMarker(r.c.StateDir)) {
		t.Fatal("the marker went although the down failed")
	}
	r.pfRC["down"] = 0
	r.d.pfc().end(ctx, 0)
	if exists(pfMarker(r.c.StateDir)) {
		t.Error("the marker stayed after the last VM's down")
	}
}

// With no way to record that rules may be loaded, up loads none: they would outlive a killed emu run unseen.
func TestPFUpRefusesWhenTheMarkerCannotBeWritten(t *testing.T) {
	r := newRig(t)
	if err := os.RemoveAll(filepath.Join(r.c.StateDir, "vm")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(r.c.StateDir, "vm"), "a file where the directory belongs")
	if err := r.d.pfc().up(context.Background()); err == nil {
		t.Fatal("up went on without a marker")
	}
	if got := r.vmPFCalls(); len(got) != 0 {
		t.Errorf("events %q; vm-pf up must not run", got)
	}
}
