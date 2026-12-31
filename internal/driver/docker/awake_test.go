package docker

import (
	"slices"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// atAwake makes this boot "boot-a", up (suspend not counted) for up.
func atAwake(t *testing.T, up time.Duration) {
	t.Helper()
	old := awakeNow
	awakeNow = func() (string, time.Duration, bool) { return "boot-a", up, true }
	t.Cleanup(func() { awakeNow = old })
}

// A suspend moves the time of day past emu.deadline but not the awake clock: within one boot the awake deadline
// decides, and without it (another boot, an older container) the time of day does.
func TestDeadlineCountsAwakeTime(t *testing.T) {
	atAwake(t, 100*time.Second)
	start := time.Unix(1795000000, 0)
	d := deadlineAfter(start, sys.Timeout(time.Hour))
	line := func(awake string) string { return "s\t" + d.String() + "\t\t\t" + awake + "\n" }
	label := d.labelArgs()[3][len(awakeDeadlineLabel)+1:]
	late := start.Add(5 * time.Hour)
	for name, c := range map[string]struct {
		awake string
		up    time.Duration
		now   time.Time
		stops bool
	}{
		"slept, awake time left": {label, 200 * time.Second, late, false},
		"awake time used up":     {label, 100*time.Second + time.Hour, start, true},
		"other boot, late":       {"boot-b:999999999999999", 200 * time.Second, late, true},
		"other boot, early":      {"boot-b:1", 200 * time.Second, start, false},
		"no label, late":         {"", 200 * time.Second, late, true},
		"no label, early":        {"", 100*time.Second + time.Hour, start, false},
	} {
		atAwake(t, c.up)
		cs, errs := parseSessionList(line(c.awake))
		if len(errs) != 0 || len(cs) != 1 {
			t.Fatalf("%s: %+v %v", name, cs, errs)
		}
		if got := len(deadlineStops(cs, c.now)) == 1; got != c.stops {
			t.Errorf("%s: stops = %v, want %v", name, got, c.stops)
		}
	}
}

// Networks, ended session containers and emu watch read the same awake deadline as the reaper's stops.
func TestAwakeDeadlineReachesNetworksSidecarsAndWatch(t *testing.T) {
	atAwake(t, 100*time.Second)
	now := time.Unix(1795000000, 0)
	d := deadlineAfter(now, sys.Timeout(time.Hour))
	awake := d.labelArgs()[3][len(awakeDeadlineLabel)+1:]
	late := now.Add(5 * time.Hour)

	n, err := parseSessionNetwork("s-net\t" + d.String() + "\t\t\t\t\t" + awake)
	if err != nil {
		t.Fatal(err)
	}
	ms, errs := parseSessionMembers("s\texited\ts\t2026-11-29 07:27:08 +0000 UTC\t\t" + d.String() + "\t" + awake + "\n")
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	o, err := ParseWatch(watchArgs(WatchOptions{PID: 7, PIDStart: 9, Session: testSession, Deadline: d})[1:])
	if err != nil || o.Deadline != d {
		t.Fatalf("watch deadline = %+v, %v; want %+v", o.Deadline, err, d)
	}
	if got := abandoned([]sessionNetwork{n}, late); len(got) != 0 {
		t.Errorf("abandoned after a suspend: %+v", got)
	}
	if got := endedSessions(ms, late); len(got) != 0 {
		t.Errorf("ended after a suspend: %q", got)
	}
	atAwake(t, 100*time.Second+time.Hour+netGrace)
	if got := abandoned([]sessionNetwork{n}, now); len(got) != 1 {
		t.Errorf("not abandoned once overdue: %+v", got)
	}
	if got := endedSessions(ms, now); !slices.Equal(got, []string{"s"}) {
		t.Errorf("ended = %q once overdue", got)
	}
}
