package vm

import (
	"context"
	"github.com/jpease/emu/internal/workspace"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// A clone whose session was killed before its workspace was in holds nothing the store lacks (#371).

// storeFiles is every file of the workspace's store, by path under it, with its content.
func storeFiles(t *testing.T, w wsDir) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(string(w), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(string(w), p)
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// seedStore gives the workspace the files a finished session left, so a recovery that exported a half-built clone over
// them would show.
func (r *rig) seedStore() wsDir {
	r.t.Helper()
	w := r.d.ws(r.slug)
	for _, f := range []string{repoTar, homeTar, exportBundle} {
		writeFile(r.t, w.path(f), "GOOD "+f)
	}
	writeFile(r.t, w.path(statusFile), `{"out":"-\n","rc":0}`)
	return w
}

// The next emu run deletes the clone, with a note, boots nothing for it, leaves the store as it was, and starts its
// session in a fresh clone from the stored workspace.
func TestNextRunDeletesAnUnstartedClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.seedStore()
	old := r.unstartedClone(999)
	writeFile(t, filepath.Join(old, "Disk.img"), "half a guest")
	r.guestSeeded = true
	before := storeFiles(t, w)
	r.onClone = func() {
		if got := storeFiles(t, w); !reflect.DeepEqual(got, before) {
			t.Errorf("the store changed before the session cloned the golden: %v, was %v", got, before)
		}
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	got := r.log()
	if len(got) < 2 || got[0] != "remove "+filepath.Base(old) || got[1] != "emu-vm clone --mac 02:65:6d:75:00:01" {
		t.Errorf("events %q; want the clone deleted, then the session's fresh clone, nothing booted for it", got)
	}
	if exists(old) {
		t.Error("the unstarted clone is still there")
	}
	if len(r.starts) == 0 || r.starts[0].args[1] != r.clonePath(4242) {
		t.Errorf("emu-vm starts %v; want the only boot to be the session's fresh clone", r.starts)
	}
	if got := r.stdins["extract repo.tar"]; got != "GOOD "+repoTar {
		t.Errorf("the fresh clone got repo.tar %q; want the stored one", got)
	}
}

// The identity check swaps the guest's host key before emu pins it in the clone's known_hosts: a session killed
// between the two (or one whose reply was lost) leaves a clone whose guest presents a key nobody pinned. Recovery
// would fail against the golden's pin; the clone holds no work, so it is deleted and the next run is not refused.
func TestNextRunDeletesACloneWhoseHostKeyWasNeverPinned(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.pinGolden()
	w := r.seedStore()
	old := r.unstartedClone(999)
	if exists(cloneKnown(old)) {
		t.Fatal("the clone has a pin")
	}
	r.hostKey = "ssh-ed25519 TEVGVE9WRVJMRUZUT1ZFUg" // what the abandoned clone's guest would present
	before := storeFiles(t, w)
	r.onClone = func() {
		r.mu.Lock()
		r.hostKey = goldenHostKey // every fresh clone starts with the golden's key
		r.mu.Unlock()
		if got := storeFiles(t, w); !reflect.DeepEqual(got, before) {
			t.Errorf("the store changed before the session cloned the golden: %v, was %v", got, before)
		}
	}
	r.guestSeeded = true
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	for _, e := range r.log() {
		if e == "emu-vm clone --mac 02:65:6d:75:00:01" {
			break
		}
		if e != "remove "+filepath.Base(old) {
			t.Errorf("events %q; want only the deletion before the session's clone", r.log())
			break
		}
	}
	if exists(old) {
		t.Error("the clone with an unpinned key is still there")
	}
	if slices.ContainsFunc(r.log(), func(e string) bool { return e == "ssh ssh ready: host key rejected" }) {
		t.Errorf("events %q; a recovery boot met the unpinned key", r.log())
	}
}

// emu ls and Status do not report an unstarted clone as an unexported one, and emu import exports from the store
// without booting it.
func TestUnstartedCloneIsNotReportedUnexported(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.seedStore()
	old := r.unstartedClone(999)
	runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
	if err != nil || runs[0].RC == workspace.ProbeUnexported {
		t.Fatalf("status %+v, %v; want no unexported clone for it", runs, err)
	}
	ws, _, err := r.d.Inventory(context.Background(), true)
	if err != nil || len(ws) != 1 || !ws[0].Sized {
		t.Errorf("inventory %+v, %v; want the workspace sized", ws, err)
	}
	job := importer.ExportJob{Repo: r.root, Slug: r.slug, Out: t.TempDir(), Limit: sys.GiB}
	if err := r.d.Export(context.Background(), r.idle(), job); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(job.Bundle()); string(b) != "GOOD "+exportBundle {
		t.Errorf("imported bundle %q; want the store's", b)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("events %q; want nothing booted", got)
	}
	if !exists(old) {
		t.Error("emu import deleted the clone")
	}
}

// emu reap deletes it while no slot is held, and emu rm and clean --home delete it too.
func TestReapAndDestroyDeleteAnUnstartedClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.seedStore()
	r.pfRC["check"] = 3
	old, kept := r.unstartedClone(999), r.leftoverClone(998)
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(old) || !exists(kept) {
		t.Errorf("reap: unstarted present %v, started present %v; want it gone and the started one kept", exists(old), exists(kept))
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"remove " + filepath.Base(old), "vm-pf check"}) {
		t.Errorf("events %q", got)
	}

	// A held slot may be a session starting, whose clone has no lock and no record yet: it is left alone.
	r.events = nil
	old = r.unstartedClone(997)
	s, err := macSlots.take(r.c.HostStateDir, "session")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.release()
	if !exists(old) {
		t.Error("reap deleted an unstarted clone while a slot was held")
	}

	// clean --home drops an unstarted clone too: it holds no newer HOME.
	if err := os.RemoveAll(kept); err != nil {
		t.Fatal(err)
	}
	r.events = nil
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeHome); err != nil {
		t.Fatal(err)
	}
	if exists(old) || exists(w.path(homeTar)) || !exists(w.path(repoTar)) {
		t.Errorf("clean --home: unstarted present %v, home.tar present %v, repo.tar present %v", exists(old), exists(w.path(homeTar)), exists(w.path(repoTar)))
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"remove " + filepath.Base(old)}) {
		t.Errorf("events %q", got)
	}
}

// The store records the clone as started once the workspace is in the guest and before the tool starts; a record of
// an earlier session's clone, which may carry the same name, does not survive into this one.
func TestSessionRecordsItsCloneOnceTheWorkspaceIsIn(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.seedStore()
	r.guestSeeded = true
	w := r.d.ws(r.slug)
	name := filepath.Base(r.clonePath(4242))
	if err := w.setStarted(name); err != nil {
		t.Fatal(err)
	}
	started := func() string {
		m, err := w.readMeta()
		if err != nil {
			t.Error(err)
		}
		return m.Started
	}
	// Two guest commands of the push: the repo.tar extraction, and the environment write that ends it.
	ok := r.d.fx.r
	r.d.fx.r = runnerFunc(func(ctx context.Context, n string, args []string, c cmdIO) error {
		if n == sshPath && (args[len(args)-1] == extractCommand(macLayout.work) || args[len(args)-1] == macLayout.envAndCleanCommand()) {
			if got := started(); got != "" {
				t.Errorf("before %q the store recorded %q as started", r.label(args[len(args)-1]), got)
			}
		}
		return ok.run(ctx, n, args, c)
	})
	var atTool string
	r.onTool = func(*fakeProc) { atTool = started() }
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if atTool != name {
		t.Errorf("when the tool started the store recorded %q as started; want %q", atTool, name)
	}
}

// A pid comes round again: a session's clone that takes the name of the last exported one is not exported for it. emu
// reap keeps it, and the next run recovers it before it makes its own.
func TestReusedPidIsNotAnExportedClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 { // pid 4242: exported, its clone deleted
		t.Fatalf("rc %d, err %v", rc, err)
	}
	r.toolHangs = true
	r.onTool = func(*fakeProc) { // the disk floor keeps the next clone, unexported
		r.mu.Lock()
		r.vmFree = sys.GiB
		r.mu.Unlock()
	}
	if _, err := r.runSession(r.opts()); err != nil { // pid 4242 again
		t.Fatal(err)
	}
	r.pfRC["check"] = 3
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	kept := r.clonePath(4242)
	if !exists(kept) {
		t.Fatal("emu reap deleted a clone whose work was never exported")
	}

	r.mu.Lock()
	r.vmFree = 500 * sys.GiB
	r.mu.Unlock()
	r.toolHangs, r.onTool, r.events, r.d.pid = false, nil, nil, 4343
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	if want := []string{"remove " + filepath.Base(kept), "emu-vm clone --mac 02:65:6d:75:00:01"}; !inOrder(r.log(), want) {
		t.Errorf("events %q; want the kept clone recovered before the session's own", r.log())
	}
}

// emu reap may run while a session starts: the clone it has just made is not listed as exported, even when the last
// exported one had its name.
func TestReapKeepsTheCloneOfAStartingSession(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	r.pfRC["check"] = 3
	ok, reaped := r.d.fx.r, false
	r.d.fx.r = runnerFunc(func(ctx context.Context, name string, args []string, c cmdIO) error {
		err := ok.run(ctx, name, args, c)
		if name == r.d.exe() && args[0] == "clone" {
			reaped = true
			if err := r.d.Reap(ctx); err != nil {
				t.Error(err)
			}
			if !exists(args[2]) {
				t.Error("emu reap deleted the clone of a starting session")
			}
		}
		return err
	})
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v; events %q", rc, err, r.log())
	}
	if !reaped {
		t.Error("the session made no clone")
	}
}

// A clone killed after the tool spawned still counts as started: the floor breach keeps the clone, the next run
// exports it.
func TestStartedCloneIsStillRecovered(t *testing.T) {
	r := newRig(t)
	r.seed()
	r.toolHangs = true
	r.onTool = func(*fakeProc) {
		r.mu.Lock()
		r.vmFree = sys.GiB
		r.mu.Unlock()
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 143 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	kept := r.clonePath(4242)
	if !exists(kept) {
		t.Fatal("the clone was deleted")
	}
	sc, err := r.d.clonesFor(r.slug)
	if err != nil || !slices.Equal(sc.leftover, []string{kept}) || len(sc.discard) != 0 {
		t.Fatalf("clones %+v, %v; want the kept clone a leftover to recover", sc, err)
	}
	runs, err := r.d.Status(context.Background(), []driver.StatusJob{{Slug: r.slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported {
		t.Errorf("status %+v, %v; want the unexported clone", runs, err)
	}
}
