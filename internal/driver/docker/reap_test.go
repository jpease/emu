package docker

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

func TestDeadlineUntil(t *testing.T) {
	for _, tc := range []struct {
		now  time.Time
		want time.Duration
	}{
		{time.Unix(990, 500_000_000), 9500 * time.Millisecond},
		{time.Unix(1000, 0), 0},
		{time.Unix(1002, 0), -2 * time.Second},
	} {
		if got := (Deadline{Unix: 1000}).until(tc.now); got != tc.want {
			t.Errorf("until(%d) = %s, want %s", tc.now.UnixNano(), got, tc.want)
		}
	}
}

func TestDeadlineAfter(t *testing.T) {
	for _, tc := range []struct {
		start time.Time
		t     sys.Timeout
		want  int64
	}{
		{time.Unix(1000, 0), sys.Timeout(90 * time.Second), 1090},
		{time.Unix(1000, 1), sys.Timeout(90 * time.Second), 1091},                 // rounds up, never early
		{time.Unix(1000, 999_999_999), sys.Timeout(time.Second), 1002},            // ends at 1001.999...
		{time.Unix(1000, 500_000_000), sys.Timeout(500 * time.Millisecond), 1001}, // lands exactly on a second
	} {
		if got := deadlineAfter(tc.start, tc.t).Unix; got != tc.want {
			t.Errorf("deadlineAfter(%v, %s) = %d, want %d", tc.start.UnixNano(), tc.t, got, tc.want)
		}
	}
}

func TestParseDeadline(t *testing.T) {
	for in, want := range map[string]int64{"1": 1, "1795000000": 1795000000} {
		if got, err := parseDeadline(in); err != nil || got.Unix != want {
			t.Errorf("parseDeadline(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-5", "+5", "1.5", " 17", "17 ", "1h", "99999999999999999999"} {
		if got, err := parseDeadline(bad); err == nil {
			t.Errorf("parseDeadline(%q) = %v, want an error", bad, got)
		}
	}
}

func TestDeadlineRoundTrip(t *testing.T) {
	d := deadlineAfter(time.Unix(1795000000, 123), sys.Timeout(8*time.Hour))
	if got, err := parseDeadline(d.String()); err != nil || got != d {
		t.Errorf("parseDeadline(%q) = %v, %v; want %v", d.String(), got, err, d)
	}
}

func TestParseMinFree(t *testing.T) {
	for in, want := range map[string]sys.Size{"": 0, "1": 1, "10737418240": 10 * sys.GiB} {
		if got, err := parseMinFree(in); err != nil || got != want {
			t.Errorf("parseMinFree(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"0", "-5", "+5", "10g", "1.5", " 7", "99999999999999999999"} {
		if got, err := parseMinFree(bad); err == nil {
			t.Errorf("parseMinFree(%q) = %d, want an error", bad, got)
		}
	}
}

func TestParseSessionContainer(t *testing.T) {
	for line, want := range map[string]sessionContainer{
		"emu-shell-repo-1a2b-42\t1795000000\t\t\t":               {Name: "emu-shell-repo-1a2b-42", Deadline: Deadline{Unix: 1795000000}},
		"emu-shell-repo-1a2b-42\t1795000000\t10737418240\tabc\t": {Name: "emu-shell-repo-1a2b-42", Deadline: Deadline{Unix: 1795000000}, MinFree: 10 * sys.GiB, Instance: "abc"},
	} {
		if got, err := parseSessionContainer(line); err != nil || got != want {
			t.Errorf("parseSessionContainer(%q) = %+v, %v; want %+v", line, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "emu-x", "emu-x\t", "emu-x\t1795000000", "emu-x\tsoon\t", "\t1795000000\t", "emu-x\t1795000000\t0\t",
		"emu-x\t1795000000\t10g\t", "emu-x\t1795000000\t\t\textra", "emu-x\t1795000000\t",
	} {
		if got, err := parseSessionContainer(bad); err == nil {
			t.Errorf("parseSessionContainer(%q) = %+v, want an error", bad, got)
		}
	}
}

// A verify container carries a deadline and no floor, so the last line of `docker ps` ends in a tab: trimming the
// whole output (as the first version did) cut it off, the line failed to parse and emu reap never stopped the container.
func TestParseSessionListKeepsTrailingEmptyFloor(t *testing.T) {
	out := "emu-shell-repo-1a2b-42\t1795000000\t10737418240\t\t\nemu-verify-repo-1a2b-7-abc\t1795000000\t\t\t\n"
	cs, errs := parseSessionList(out)
	if len(errs) != 0 || len(cs) != 2 || cs[1].Name != "emu-verify-repo-1a2b-7-abc" || cs[1].MinFree != 0 {
		t.Errorf("parseSessionList = %+v, %v", cs, errs)
	}
}

func TestNeedsDisk(t *testing.T) {
	for _, tc := range []struct {
		cs   []sessionContainer
		want bool
	}{
		{nil, false},
		{[]sessionContainer{{Name: "a"}}, false},
		{[]sessionContainer{{Name: "a"}, {Name: "b", MinFree: sys.GiB}}, true},
	} {
		if got := needsDisk(tc.cs); got != tc.want {
			t.Errorf("needsDisk(%+v) = %v, want %v", tc.cs, got, tc.want)
		}
	}
}

func TestReapStops(t *testing.T) {
	old := sessionContainer{Name: "old", Deadline: Deadline{Unix: 100}}
	a := sessionContainer{Name: "a", Deadline: Deadline{Unix: 1000}, MinFree: 10 * sys.GiB}
	b := sessionContainer{Name: "b", Deadline: Deadline{Unix: 1000}, MinFree: 2 * sys.GiB}
	nofloor := sessionContainer{Name: "legacy", Deadline: Deadline{Unix: 1000}}
	all := []sessionContainer{old, a, b, nofloor}
	names := func(r []reapStop) (got []string) {
		for _, s := range r {
			got = append(got, s.Name)
		}
		return got
	}
	for _, tc := range []struct {
		name string
		now  time.Time
		free sys.Size
		err  error
		want []string // deadline stops, then floor stops
	}{
		{"nothing due", time.Unix(99, 0), 50 * sys.GiB, nil, nil},
		{"deadline second is due", time.Unix(100, 0), 50 * sys.GiB, nil, []string{"old"}},
		{"free equal to the floor is enough", time.Unix(99, 0), 10 * sys.GiB, nil, nil},
		{"one byte under a floor", time.Unix(99, 0), 10*sys.GiB - 1, nil, []string{"a"}},
		{"below both floors", time.Unix(99, 0), sys.GiB, nil, []string{"a", "b"}},
		{"unmeasured disk stops the floored", time.Unix(99, 0), 0, errors.New("down"), []string{"a", "b"}},
		{"deadline wins over the floor", time.Unix(100, 0), sys.GiB, nil, []string{"old", "a", "b"}},
	} {
		got := append(names(deadlineStops(all, tc.now)), names(floorStops(all, tc.now, tc.free, tc.err))...)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: stops %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := floorStops(nil, time.Unix(0, 0), 0, nil); got != nil {
		t.Errorf("nothing running stops %v", got)
	}
	got := deadlineStops([]sessionContainer{old}, time.Unix(100, 0))
	if len(got) != 1 || !strings.HasPrefix(got[0].Reason, "passed its deadline ") {
		t.Errorf("deadline reason = %+v", got)
	}
	got = floorStops([]sessionContainer{a}, time.Unix(0, 0), 3*sys.GiB, nil)
	if want := "has Docker's disk at 3g free, below its --min-free 10g"; len(got) != 1 || got[0].Reason != want {
		t.Errorf("floor reason = %+v, want %q", got, want)
	}
}

// A deadline stop is issued before the disk is measured, and a failing probe does not prevent it.
func TestReapStopsDeadlineWhenProbeFails(t *testing.T) {
	old := sessionContainer{Name: "old", Deadline: Deadline{Unix: 100}, MinFree: sys.GiB}
	a := sessionContainer{Name: "a", Deadline: Deadline{Unix: 1000}, MinFree: 10 * sys.GiB}
	var calls []string
	measure := func() (sys.Size, error) {
		calls = append(calls, "measure")
		return 0, errors.New("proxy and helper down")
	}
	stop := func(n string) error { calls = append(calls, "stop "+n); return nil }
	errs := reapSessions([]sessionContainer{old, a}, time.Unix(100, 0), measure, stop)
	if want := []string{"stop old", "measure", "stop a"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls %v, want %v", calls, want)
	}
	if len(errs) != 3 || errs[0] != nil {
		t.Errorf("errors = %v; want the stop's nil, the probe failure, a's nil", errs)
	}
}

// With every floored session past its deadline, or none floored, the disk is not measured.
func TestReapSessionsMeasuresOnlyForFloors(t *testing.T) {
	measure := func() (sys.Size, error) { t.Error("measured"); return 0, nil }
	stop := func(string) error { return nil }
	reapSessions([]sessionContainer{{Name: "old", Deadline: Deadline{Unix: 100}, MinFree: sys.GiB}, {Name: "n", Deadline: Deadline{Unix: 1000}}}, time.Unix(100, 0), measure, stop)
}

func TestUnreachableNote(t *testing.T) {
	err := errors.New("Docker is not running")
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := unreachableNote(env(nil), err); got != "" {
		t.Errorf("no daemon expected: %q", got)
	}
	got := unreachableNote(env(map[string]string{"DOCKER_HOST": "unix:///x.sock"}), err)
	if !strings.Contains(got, "DOCKER_HOST=unix:///x.sock") || !strings.Contains(got, "not reachable") || strings.Contains(got, "\n") {
		t.Errorf("note %q", got)
	}
	if got := unreachableNote(env(map[string]string{"DOCKER_CONTEXT": "colima"}), err); !strings.Contains(got, "DOCKER_CONTEXT=colima") {
		t.Errorf("note %q", got)
	}
}

func TestInstanceOf(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if instanceOf(a) != instanceOf(a+"/.") || instanceOf(a) == instanceOf(b) || len(instanceOf(a)) != 12 {
		t.Errorf("instanceOf: %q %q", instanceOf(a), instanceOf(b))
	}
	link := filepath.Join(t.TempDir(), "state")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	if instanceOf(link) != instanceOf(a) {
		t.Errorf("a symlink to the state dir is another instance")
	}
}

// reap acts on its own instance's objects and on objects with no instance label, never on another instance's.
func TestReapInstanceFilter(t *testing.T) {
	const own, other = "aaa", "bbb"
	cs := []sessionContainer{{Name: "own", Instance: own}, {Name: "other", Instance: other}, {Name: "legacy"}}
	got := keepOwned(cs, own, func(c sessionContainer) string { return c.Instance })
	if len(got) != 2 || got[0].Name != "own" || got[1].Name != "legacy" {
		t.Errorf("sessions kept %+v", got)
	}
	ms := []sessionMember{
		{Name: "own-keys", State: "running", Session: "own", Instance: own, Created: time.Unix(0, 0)},
		{Name: "other-keys", State: "running", Session: "other", Instance: other, Created: time.Unix(0, 0)},
		{Name: "legacy-keys", State: "running", Session: "legacy", Created: time.Unix(0, 0)},
	}
	ms = keepOwned(ms, own, func(m sessionMember) string { return m.Instance })
	if got, want := orphanSidecars(ms, time.Unix(1000, 0)), []string{"own-keys", "legacy-keys"}; !slices.Equal(got, want) {
		t.Errorf("orphan sidecars %q, want %q", got, want)
	}
	ns := keepOwned([]sessionNetwork{{Name: "o-net", Instance: own}, {Name: "x-net", Instance: other}, {Name: "l-net"}}, own,
		func(n sessionNetwork) string { return n.Instance })
	if len(ns) != 2 || ns[0].Name != "o-net" || ns[1].Name != "l-net" {
		t.Errorf("networks kept %+v", ns)
	}
}

// An object without emu's own labels is never acted on: every listing is first gated on a label emu sets
// (emu.deadline, emu.session), and the instance label only narrows what that gate lets through.
func TestReapListingsGateOnEmuLabels(t *testing.T) {
	for name, args := range map[string][]string{"sessions": sessionListArgs(), "sidecars": memberListArgs(), "networks": networkListArgs()} {
		gated := false
		for i, a := range args[:len(args)-1] {
			if a == "--filter" && (args[i+1] == "label="+deadlineLabel || args[i+1] == "label="+sessionLabel) {
				gated = true
			}
		}
		if !gated {
			t.Errorf("%s listing %q is not gated on an emu label", name, args)
		}
	}
	for _, format := range []string{psSessionFormat, psMemberFormat, netInspectFormat} {
		if !strings.Contains(format, instanceLabel) {
			t.Errorf("format %q lacks the instance label", format)
		}
	}
}

// A session that reap stops is removed too, whether or not the stop worked, so no stopped container is left holding
// the session's volumes; a removal that fails is an error.
func TestReapStopRemovesTheContainer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failing string // the docker verb that fails
		want    []string
		wantErr bool
	}{
		{"stop works", "", []string{"stop", "rm"}, false},
		{"stop fails", "stop", []string{"stop", "rm"}, false},
		{"rm fails", "rm", []string{"stop", "rm"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var verbs []string
			err := reapStopWith(func(_ time.Duration, args ...string) error {
				verbs = append(verbs, args[0])
				if args[0] == tc.failing {
					return errors.New("docker failed")
				}
				return nil
			}, "emu-s")
			if !slices.Equal(verbs, tc.want) || (err != nil) != tc.wantErr {
				t.Errorf("ran %v, err %v; want %v, err %v", verbs, err, tc.want, tc.wantErr)
			}
		})
	}
}
