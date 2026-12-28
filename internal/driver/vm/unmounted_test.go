package vm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// unmount moves vm_dir away, as its volume's unmounting does, and returns what brings it back.
func (r *rig) unmount() (mount func()) {
	r.t.Helper()
	away := r.vmDir + ".unmounted"
	if err := os.Rename(r.vmDir, away); err != nil {
		r.t.Fatal(err)
	}
	return func() {
		if err := os.Rename(away, r.vmDir); err != nil {
			r.t.Fatal(err)
		}
	}
}

// A started clone that was never exported holds work the store lacks. While vm_dir is missing nothing reads the store
// as the whole workspace: Status calls it unexported, and the export, the HOME's deletion, the outbox and a session's
// start are refused, naming vm_dir. The clone is a leftover again once vm_dir is back.
func TestMissingVMDirHidesNoLeftoverClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.seedStore()
	leftover := r.leftoverClone(999)
	mount := r.unmount()
	ctx := context.Background()

	runs, err := r.d.Status(ctx, []driver.StatusJob{{Slug: r.slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported || !strings.Contains(runs[0].Why, "vm_dir is missing: "+r.vmDir) {
		t.Errorf("status %+v, %v; want an unexported clone and the missing vm_dir", runs, err)
	}
	if ws, _, err := r.d.Inventory(ctx, true); err != nil || len(ws) != 1 || ws[0].Sized {
		t.Errorf("inventory %+v, %v; want the workspace unsized", ws, err)
	}
	before := storeFiles(t, w)
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	for name, f := range map[string]func() error{
		"export":       func() error { return r.d.Export(ctx, r.idle(), job) },
		"clean --home": func() error { return r.d.Destroy(ctx, r.idle(), driver.ScopeHome) },
		"outbox":       func() error { _, err := r.d.storedHome(r.slug, "outbox", "these are the drafts"); return err },
		"session":      func() error { return r.d.recoverLeftovers(ctx, sessionPlan{slug: r.slug}) },
		"emu run":      func() error { return r.d.beforeProxy(ctx, r.vmDir) },
	} {
		if err := f(); err == nil || !strings.Contains(err.Error(), "vm_dir is missing: "+r.vmDir) {
			t.Errorf("%s: %v; want a refusal naming the missing vm_dir", name, err)
		}
	}
	if exists(job.Bundle()) {
		t.Error("the store's older bundle was exported")
	}
	if after := storeFiles(t, w); len(after) != len(before) || after[metaFile] != before[metaFile] {
		t.Errorf("the refusals changed the store: %v, was %v", after, before)
	}
	mount()
	if sc, err := r.d.clonesFor(r.slug); err != nil || len(sc.leftover) != 1 || sc.leftover[0] != leftover || sc.away != "" {
		t.Errorf("clones %+v, %v; want the leftover back", sc, err)
	}
}

// A default vm_dir that does not exist hides the clone as a missing volume does. A store whose started clone was exported, or that has none,
// is whole without vm_dir.
func TestVMDirMattersOnlyToAnUnexportedClone(t *testing.T) {
	r := newRig(t)
	t.Setenv("HOME", t.TempDir())
	r.seed()
	w := r.seedStore()
	name := filepath.Base(r.leftoverClone(999))
	writeFile(t, filepath.Join(r.c.ConfigDir, "policy.toml"), "")
	status := func() workspace.ProbeRun {
		t.Helper()
		runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
		if err != nil {
			t.Fatal(err)
		}
		return runs[0]
	}
	if got := status(); got.RC != workspace.ProbeUnexported || !strings.Contains(got.Why, "vm_dir is missing") {
		t.Errorf("vm_dir at a default that is not there: %+v", got)
	}
	for _, m := range []meta{{Started: name, Exported: name}, {}} {
		if err := w.writeMeta(m); err != nil {
			t.Fatal(err)
		}
		if got := status(); got != (workspace.ProbeRun{Out: "-\n"}) {
			t.Errorf("%+v: status %+v; want the stored one", m, got)
		}
	}
}

// What --force deletes while vm_dir is missing stays deleted: the clone, back with its volume, is no leftover, and emu
// reap deletes it.
func TestForcedDestroyWithoutVMDir(t *testing.T) {
	for _, scope := range []driver.Scope{driver.ScopeClone, driver.ScopeAll} {
		r := newRig(t)
		r.seed()
		r.seedStore()
		clone := r.leftoverClone(999)
		mount := r.unmount()
		var err error
		out := stderrOf(t, func() { err = r.d.Destroy(context.Background(), r.idle(), scope) })
		if err != nil || !strings.Contains(out, filepath.Base(clone)) || !strings.Contains(out, "vm_dir is missing") {
			t.Errorf("scope %v: %v, stderr %q; want the clone and the missing vm_dir named", scope, err, out)
		}
		mount()
		r.pfRC["check"] = 3
		if err := r.d.Reap(context.Background()); err != nil {
			t.Fatal(err)
		}
		if exists(clone) {
			t.Errorf("scope %v: emu reap kept the discarded clone", scope)
		}
	}
}
