package docker

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHelperArgsCarryCapsAndLabels(t *testing.T) {
	a := helperArgs()
	joined := strings.Join(a, " ")
	mem := containerMem.Docker()
	for _, want := range []string{"--init", "--memory " + mem, "--memory-swap " + mem, "--cpus " + strconv.Itoa(helperCPUs),
		"--pids-limit " + helperPids, "--label emu=1", "--label " + deadlineLabel + "=", "--network none", "--cap-drop ALL"} {
		if !strings.Contains(joined, want) {
			t.Errorf("helper args lack %q: %q", want, a)
		}
	}
	if strings.Contains(joined, "emu.slug") {
		t.Errorf("a helper must not carry the slug label (idle.go reads it as a running session): %q", a)
	}
	if name := helperNameOf(a); !strings.HasPrefix(name, "emu-helper-") || name == helperNameOf(helperArgs()) {
		t.Errorf("helper names %q are not unique emu-helper-*", name)
	}
}

// A helper past its deadline label is a reap candidate like a session; it has no floor and no session label.
func TestReapStopsHelperPastDeadline(t *testing.T) {
	now := time.Unix(1795000000, 0)
	a := helperLimitArgs("emu-helper-1-1", now.Add(-helperTimeout-2*helperGrace))
	var label string
	for i, x := range a {
		if x == "--label" && strings.HasPrefix(a[i+1], deadlineLabel+"=") {
			label = strings.TrimPrefix(a[i+1], deadlineLabel+"=")
		}
	}
	d, err := parseDeadline(label)
	if err != nil {
		t.Fatal(err)
	}
	cs, errs := parseSessionList("emu-helper-1-1\t" + d.String() + "\t\t\t\n")
	if len(errs) != 0 || len(cs) != 1 {
		t.Fatalf("parse = %v, %v", cs, errs)
	}
	stops := deadlineStops(cs, now)
	if len(stops) != 1 || stops[0].Name != "emu-helper-1-1" || !strings.Contains(stops[0].Reason, "deadline") {
		t.Errorf("stops = %+v", stops)
	}
	if fresh := deadlineStops(cs, now.Add(-time.Hour)); len(fresh) != 0 {
		t.Errorf("a helper inside its deadline was stopped: %+v", fresh)
	}
}
