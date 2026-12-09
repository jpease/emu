package config

import (
	"reflect"
	"testing"
)

func TestTempOwner(t *testing.T) {
	for _, tc := range []struct {
		name string
		pid  int
		ok   bool
	}{
		{tempPrefix(TempSeed, 4242) + "123456", 4242, true},
		{tempPrefix(TempExport, 7) + "9", 7, true},
		{tempPrefix(TempInclude, 1) + "x", 1, true},
		{tempPrefix(TempHomeSeed, 11) + "x", 11, true},
		{tempPrefix(TempSync, 12) + "x", 12, true},
		{tempPrefix(TempVMSetup, 13) + "x", 13, true},
		{"home-seed.123", 0, false},
		{"seed.123456", 0, false},
		{"seed-abc.123", 0, false},
		{"seed-0.123", 0, false},
		{"other-42.123", 0, false},
		{"seed-42", 0, false},
	} {
		pid, ok := tempOwner(tc.name)
		if pid != tc.pid || ok != tc.ok {
			t.Errorf("tempOwner(%q) = %d, %v", tc.name, pid, ok)
		}
	}
}

func TestStaleTemps(t *testing.T) {
	names := []string{"seed-1.a", "seed-2.b", "export-2.c", "include-3.d", "context-4.e", "context-2.f", "unrelated", "seed.old", "home-seed-1.x", "sync-5.y", "vm-setup-2.z", "sync-2.q"}
	got := staleTemps(names, func(pid int) bool { return pid == 2 })
	want := []string{"seed-1.a", "include-3.d", "context-4.e", "home-seed-1.x", "sync-5.y"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("staleTemps = %v, want %v", got, want)
	}
}

// Every kind MkTemp is given is recognised by the sweep, whatever dashes it holds.
func TestEveryTempKindIsSwept(t *testing.T) {
	for _, k := range tempKinds {
		if pid, ok := tempOwner(tempPrefix(k, 99) + "abc"); !ok || pid != 99 {
			t.Errorf("kind %q: tempOwner = %d, %v", k, pid, ok)
		}
	}
}
