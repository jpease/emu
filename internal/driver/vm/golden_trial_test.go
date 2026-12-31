package vm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func mkdirs(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// A trial golden is never one of the goldens, so it can be neither the newest nor pruned; a session takes it only by
// name, and the newest golden otherwise (#329).
func TestTrialIsNotAGolden(t *testing.T) {
	dir := t.TempDir()
	g := goldenName(time.Date(2026, 11, 28, 22, 33, 35, 0, time.UTC), "f84d9fa92855")
	mkdirs(t, dir, g, trialBundle("xcode-27"), "trial-Bad.bundle")
	m := images{dir: dir}
	if gs, err := m.goldens(); err != nil || !reflect.DeepEqual(gs, []string{g}) {
		t.Fatalf("goldens = %q, %v", gs, err)
	}
	if ts, err := m.trials(); err != nil || !reflect.DeepEqual(ts, []string{"trial-xcode-27.bundle"}) {
		t.Fatalf("trials = %q, %v", ts, err)
	}
	if got, err := golden(dir, ""); err != nil || got != filepath.Join(dir, g) {
		t.Errorf("golden(\"\") = %q, %v; want the newest golden", got, err)
	}
	if got, err := golden(dir, "xcode-27"); err != nil || got != filepath.Join(dir, "trial-xcode-27.bundle") {
		t.Errorf("golden(trial) = %q, %v", got, err)
	}
	if _, err := golden(dir, "nope"); err == nil || !strings.Contains(err.Error(), "no trial golden nope") {
		t.Errorf("a missing trial: %v", err)
	}
}

// emu vm golden ls shows a trial after the goldens and leaves the newest mark on the golden.
func TestListGoldensShowsTrials(t *testing.T) {
	dir := t.TempDir()
	g := goldenName(time.Date(2026, 11, 28, 22, 33, 35, 0, time.UTC), "f84d9fa92855")
	mkdirs(t, dir, g, trialBundle("xcode-27"))
	var out strings.Builder
	idle := func(string) (bool, error) { return false, nil }
	if err := listGoldens(&out, images{dir: dir}, time.Now(), idle, gone); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "newest: sessions clone it") ||
		!strings.HasPrefix(lines[2], "trial-xcode-27.bundle") || !strings.Contains(lines[2], "trial: emu run --golden xcode-27") {
		t.Errorf("listing:\n%s", out.String())
	}
	// Only a trial in vm_dir is still a listing, not "no golden image".
	only := t.TempDir()
	mkdirs(t, only, trialBundle("a"))
	out.Reset()
	if err := listGoldens(&out, images{dir: only}, time.Now(), idle, gone); err != nil || strings.Contains(out.String(), "no golden image") {
		t.Errorf("trial only: %q, %v", out.String(), err)
	}
}

// emu vm golden rm deletes a trial with the files beside it and an older golden, and keeps the newest golden, which
// every session clones.
func TestRemoveGolden(t *testing.T) {
	dir := t.TempDir()
	m := images{dir: dir}
	older := goldenName(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), "aaaaaaaaaaaa")
	newer := goldenName(time.Date(2026, 11, 28, 22, 33, 35, 0, time.UTC), "f84d9fa92855")
	trial := trialBundle("t1")
	mkdirs(t, dir, older, newer, trial)
	for _, f := range []string{m.macosFile(trial), m.treesFile(trial), m.golden(trial) + sessionIDMarker,
		m.golden(trial) + ".known_hosts", m.golden(trial) + ".admin-user"} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeGolden(m, "t1"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "trial-t1*")); len(left) != 0 {
		t.Errorf("a trial and its files remain: %q", left)
	}
	if err := removeGolden(m, newer); err == nil || !strings.Contains(err.Error(), "newest") || !exists(m.golden(newer)) {
		t.Errorf("the newest golden: %v", err)
	}
	if err := removeGolden(m, older); err != nil || exists(m.golden(older)) {
		t.Errorf("an older golden: %v", err)
	}
	for _, bad := range []string{"t1", "golden-20260101-000000-aaaaaaaaaaaa.bundle", "../base.bundle", "Base"} {
		if err := removeGolden(m, bad); err == nil {
			t.Errorf("rm %q succeeded", bad)
		}
	}
	if !exists(m.golden(newer)) {
		t.Error("the newest golden is gone")
	}
}
