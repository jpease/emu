package vm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// gone is the pid probe of a host where no pid runs.
func gone(int) (bool, error) { return false, nil }

// pidsAlive is the pid probe of a host where only pids run.
func pidsAlive(pids ...int) func(int) (bool, error) {
	return func(pid int) (bool, error) {
		for _, p := range pids {
			if p == pid {
				return true, nil
			}
		}
		return false, nil
	}
}

// holdLock makes bundle's lock held by this test, as emu-vm does while its VM runs.
func holdLock(t *testing.T, bundle string) {
	t.Helper()
	f, err := os.Create(filepath.Join(bundle, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}

func freeLock(t *testing.T, bundle string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bundle, "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func present(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func TestScratchNameRoundTrips(t *testing.T) {
	for _, what := range []string{"provision", "doctor", setupPurpose, verifyPurpose, openPurpose} {
		name := filepath.Base(images{dir: "/vm"}.scratch(what))
		if !scratchPattern.MatchString(name) || scratchOwner(name) != os.Getpid() {
			t.Errorf("%s: scratchPattern/scratchOwner do not read what scratch wrote", name)
		}
	}
	for _, n := range []string{"provision-0.bundle", "provision-x.bundle", "provision-20261207-010101.log", "provision-1.bundle.bak", "trial-provision-1.bundle", "doctor-007.bundle"} {
		if scratchPattern.MatchString(n) {
			t.Errorf("%s matches scratchPattern", n)
		}
	}
}

// A scratch bundle whose owner is gone and whose lock is free is deleted by the next provision or doctor; one whose
// owner runs, or whose VM still holds the lock, stays, and so does everything that is not a scratch bundle.
func TestSweepScratch(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "provision-99999.bundle", "doctor-99998.bundle", "provision-4242.bundle", "doctor-77777.bundle",
		"provision-x.bundle", baseBundle, "trial-a.bundle")
	freeLock(t, filepath.Join(dir, "provision-99999.bundle")) // a lock file nobody holds; doctor-99998 has none
	holdLock(t, filepath.Join(dir, "doctor-77777.bundle"))    // its VM outlived emu
	if err := os.WriteFile(filepath.Join(dir, "provision-20261207-010101.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	images{dir: dir}.sweepScratch(pidsAlive(4242), lockHeld)
	for name, want := range map[string]bool{
		"provision-99999.bundle": false, "doctor-99998.bundle": false,
		"provision-4242.bundle": true, "doctor-77777.bundle": true,
		"provision-x.bundle": true, baseBundle: true, "trial-a.bundle": true, "provision-20261207-010101.log": true,
	} {
		if got := present(dir, name); got != want {
			t.Errorf("%s present = %v, want %v", name, got, want)
		}
	}
}

// A pid or lock that cannot be read keeps the bundle: only a known-free pair deletes it.
func TestSweepScratchKeepsWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "provision-5.bundle", "doctor-6.bundle")
	broken := func(int) (bool, error) { return false, errors.New("sysctl failed") }
	images{dir: dir}.sweepScratch(broken, lockHeld)
	locked := func(string) (bool, error) { return false, errors.New("permission denied") }
	images{dir: dir}.sweepScratch(gone, locked)
	if !present(dir, "provision-5.bundle") || !present(dir, "doctor-6.bundle") {
		t.Error("deleted a bundle whose owner or lock could not be read")
	}
}

// pidAlive is false for a process that exited and for this process's own pid (a bundle bearing it is an earlier
// process's, since the sweep runs before this one makes its own), and true for a process that runs.
func TestPidAlive(t *testing.T) {
	if up, err := pidAlive(os.Getpid()); up || err != nil {
		t.Errorf("own pid: %v, %v", up, err)
	}
	if up, err := pidAlive(os.Getppid()); !up || err != nil {
		t.Errorf("parent pid: %v, %v", up, err)
	}
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Skipf("true: %v", err)
	}
	if up, err := pidAlive(c.Process.Pid); up || err != nil {
		t.Errorf("exited child: %v, %v", up, err)
	}
}

// emu vm golden ls shows every scratch bundle with why it stays or goes, and a vm_dir holding only scratch bundles is
// a listing, not "no golden image".
func TestListGoldensShowsScratchBundles(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "provision-99999.bundle", "doctor-4242.bundle", "provision-77777.bundle")
	holdLock(t, filepath.Join(dir, "provision-77777.bundle"))
	var out strings.Builder
	if err := listGoldens(&out, images{dir: dir}, time.Now(), lockHeld, pidsAlive(4242)); err != nil || strings.Contains(out.String(), "no golden image") {
		t.Fatalf("listing: %q, %v", out.String(), err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("listing:\n%s", out.String())
	}
	for _, want := range []struct{ name, state string }{
		{"doctor-4242.bundle", "in use by pid 4242"},
		{"provision-77777.bundle", "pid 77777 is gone but its VM still runs"},
		{"provision-99999.bundle", "stray: pid 99999 is gone"},
	} {
		found := false
		for _, l := range lines[1:] {
			if strings.HasPrefix(l, want.name) {
				found = true
				if !strings.Contains(l, want.state) {
					t.Errorf("%s: %q lacks %q", want.name, l, want.state)
				}
			}
		}
		if !found {
			t.Errorf("%s not listed:\n%s", want.name, out.String())
		}
	}
}
