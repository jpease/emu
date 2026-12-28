package emu

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// writeStore writes files, by name, into slug's workspace in the store of d.
func writeStore(t *testing.T, d *vm.Driver, slug repo.Slug, files map[string]string) {
	t.Helper()
	dir := d.StorePath(slug)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// With vm_dir's volume unmounted, a workspace whose last clone was never exported is kept: emu rm and --fresh without
// --force refuse, emu gc passes it over and emu import refuses, each naming vm_dir.
func TestUnexportedCloneSurvivesAMissingVMDir(t *testing.T) {
	root := commitRepo(t, "Package.swift")
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	vmDir := filepath.Join(t.TempDir(), "unmounted", "vm")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "policy.toml"), []byte("vm_dir = \""+vmDir+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	d := vm.New(c)
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{MacOS: d} }
	t.Cleanup(func() { hostDrivers = old })
	m, err := json.Marshal(map[string]string{"repo": root.String(), "started": slug.String() + "-7.bundle"})
	if err != nil {
		t.Fatal(err)
	}
	writeStore(t, d, slug, map[string]string{"meta.json": string(m), "status": `{"out":"-\n","rc":0}`, "export.bundle": "older", "repo.tar": "x", "home.tar": ""})

	missing := "vm_dir is missing: " + vmDir
	if err := Remove(c, workspace.RmOptions{Target: root.String()}); err == nil || !strings.Contains(err.Error(), missing) || !strings.Contains(err.Error(), "--force") {
		t.Errorf("emu rm: %v; want a refusal naming the missing vm_dir and --force", err)
	}
	w := workspace.Info{Kind: workspace.KindMacOS, Slug: slug, Repo: root.String()}
	if err := freshRemovable(w, workOf(context.Background(), c, w, &root), false, ""); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("emu run --fresh: %v; want a refusal naming the missing vm_dir", err)
	}
	if kept, err := collect(c, w, workspace.GCOptions{Delete: true}, time.Now(), true); err != nil || !strings.Contains(kept, missing) {
		t.Errorf("emu gc: kept %q, %v; want it kept for the missing vm_dir", kept, err)
	}
	if err := Import(c, importer.ImportOptions{RepoArg: root.String()}); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("emu import: %v; want a refusal naming the missing vm_dir", err)
	}
	if _, err := os.Stat(filepath.Join(d.StorePath(slug), "home.tar")); err != nil {
		t.Errorf("the store is gone: %v", err)
	}
}
