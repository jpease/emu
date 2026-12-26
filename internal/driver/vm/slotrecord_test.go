package vm

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// slotLines are the slot lines of the rig's session record, as "slot purpose slug".
func (r *rig) slotLines() []string {
	r.t.Helper()
	evs, err := workspace.ReadSessions(r.c, repo.Slug{})
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range evs {
		if e.Event == workspace.EventSlot && e.VMSlot != nil {
			out = append(out, fmt.Sprintf("%d %s %q", *e.VMSlot, e.Purpose, e.Slug))
		}
	}
	return out
}

// Every run that takes a slot says so in the record, which ends there the record of a session killed on that slot
// (emu denied). A session's line is written before its start line, as its self-check already reaches the proxy, and its
// start line's deadline is emu-vm's.
func TestSlotTakenIsRecorded(t *testing.T) {
	t.Run("verify", func(t *testing.T) {
		r := newRig(t)
		other, err := macSlots.take(r.c.HostStateDir, "other VM") // slot 0
		if err != nil {
			t.Fatal(err)
		}
		defer other.release()
		if v := r.d.Verify(context.Background(), r.verifyJob()); !v.Executed() {
			t.Fatalf("result %+v", v)
		}
		if got, want := r.slotLines(), []string{`1 verify ""`}; !slices.Equal(got, want) {
			t.Errorf("slot lines %q, want %q", got, want)
		}
	})
	t.Run("open", func(t *testing.T) {
		r := openRig(t, closeWindow)
		if _, err := r.open(OpenCommand{}); err != nil {
			t.Fatal(err)
		}
		if got, want := r.slotLines(), []string{`0 open ""`}; !slices.Equal(got, want) {
			t.Errorf("slot lines %q, want %q", got, want)
		}
	})
	t.Run("session", func(t *testing.T) {
		r := newRig(t)
		r.seed()
		var start driver.SessionStart
		var before []string
		n := &driver.SessionNotes{OnStart: func(s driver.SessionStart) { start, before = s, r.slotLines() }}
		if _, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, Notes: n}); err != nil {
			t.Fatal(err)
		}
		if want := []string{`0 session ""`}; !slices.Equal(before, want) {
			t.Errorf("slot lines at the start %q, want %q", before, want)
		}
		args := r.starts[0].args
		if got, want := strconv.FormatInt(start.Deadline.Unix(), 10), args[slices.Index(args, "--deadline")+1]; got != want {
			t.Errorf("the start's deadline is %s, emu-vm's --deadline %s", got, want)
		}
	})
}
