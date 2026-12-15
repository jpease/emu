package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

// LiveSessions counts the clones whose lock emu-vm holds, over every workspace: a VM-only session is live to the
// proxy's recreate check, and a stopped or never-run clone is not.
func TestLiveSessionsCountsHeldClonesOfEveryWorkspace(t *testing.T) {
	dir := t.TempDir()
	vmDir, conf := filepath.Join(dir, "vm"), filepath.Join(dir, "config")
	writeFile(t, filepath.Join(conf, "policy.toml"), fmt.Sprintf("vm_dir = %q\nmem = \"16g\"\ncpus = 4\n", vmDir))
	d := &Driver{plat: &macOS, c: &config.Config{ConfigDir: conf, StateDir: filepath.Join(dir, "state")}}

	if n, err := d.LiveSessions(context.Background()); n != 0 || err != nil {
		t.Fatalf("no sessions directory: %d, %v; want 0", n, err)
	}
	clones := macOS.clones(vmDir)
	hold := func(slug repo.Slug, pid int) {
		t.Helper()
		b := clones.path(slug, pid)
		if err := os.MkdirAll(b, 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(b, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
	}
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	hold(a, 1)
	hold(b, 2)
	// A clone whose VM has exited keeps its lock file but nobody holds it; one never booted has no lock file.
	stopped := clones.path(a, 3)
	if err := os.MkdirAll(stopped, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stopped, "lock"), "")
	if err := os.MkdirAll(clones.path(b, 4), 0o700); err != nil {
		t.Fatal(err)
	}

	if n, err := d.LiveSessions(context.Background()); n != 2 || err != nil {
		t.Errorf("LiveSessions = %d, %v; want 2 (one live clone in each of two workspaces)", n, err)
	}
}

// The provision, doctor and verify scratch bundles count while emu-vm holds their lock; a stray whose lock is free
// does not.
func TestLiveSessionsCountsHeldScratchBundles(t *testing.T) {
	dir := t.TempDir()
	vmDir, conf := filepath.Join(dir, "vm"), filepath.Join(dir, "config")
	writeFile(t, filepath.Join(conf, "policy.toml"), fmt.Sprintf("vm_dir = %q\nmem = \"16g\"\ncpus = 4\n", vmDir))
	d := &Driver{plat: &macOS, c: &config.Config{ConfigDir: conf, StateDir: filepath.Join(dir, "state")}}
	m := images{dir: vmDir}
	for _, what := range []string{"provision", "verify", "doctor"} {
		if err := os.MkdirAll(m.scratchOf(what, 7), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	hold := func(b string) {
		t.Helper()
		f, err := os.Create(filepath.Join(b, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
	}
	hold(m.scratchOf("provision", 7))
	hold(m.scratchOf("verify", 7))
	// The doctor bundle is a stray: no lock held.
	if n, err := d.LiveSessions(context.Background()); n != 2 || err != nil {
		t.Errorf("LiveSessions = %d, %v; want 2 (provision and verify held, doctor stray)", n, err)
	}
}
