package driver

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStamp(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	path := filepath.Join(t.TempDir(), "sub", "swept")
	if !StampDue(path, time.Hour, now) {
		t.Error("a missing stamp is not due")
	}
	if err := Stamp(path, now); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(now) {
		t.Fatalf("stamp %v, %v; want it dated %v", fi, err, now)
	}
	for _, tc := range []struct {
		at   time.Time
		want bool
	}{
		{now.Add(time.Hour - time.Second), false},
		{now.Add(time.Hour), true},
		{now.Add(-time.Second), true}, // dated in the future: a clock set back must not silence the check
	} {
		if got := StampDue(path, time.Hour, tc.at); got != tc.want {
			t.Errorf("StampDue at %v = %v, want %v", tc.at.Sub(now), got, tc.want)
		}
	}
	later := now.Add(3 * time.Hour)
	if err := Stamp(path, later); err != nil {
		t.Fatal(err)
	}
	if StampDue(path, time.Hour, later.Add(time.Minute)) {
		t.Error("a renewed stamp is still due")
	}
}

func TestOnceToShow(t *testing.T) {
	stamp := filepath.Join(t.TempDir(), "sub", "reap-unreachable")
	const msg = "the Docker daemon is not reachable"
	if got := OnceToShow(stamp, msg, false); got != msg {
		t.Fatalf("first unattended run printed %q", got)
	}
	for i := range 100 {
		if got := OnceToShow(stamp, msg, false); got != "" {
			t.Fatalf("tick %d printed %q again", i, got)
		}
	}
	if got := OnceToShow(stamp, msg, true); got != msg {
		t.Errorf("an attended run printed %q, want the message every time", got)
	}
	if got := OnceToShow(stamp, msg+" (changed)", false); got == "" {
		t.Error("a different message was not printed")
	}
	if got := OnceToShow(stamp, "", false); got != "" {
		t.Errorf("no message printed %q", got)
	}
	if got := OnceToShow(stamp, msg+" (changed)", false); got == "" {
		t.Error("the same message after a run without it was not printed")
	}
}
