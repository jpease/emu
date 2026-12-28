package vm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// recordRig is a rig whose sessions refresh context paths and home_seed entries in a guest that reports placing out.
type recordRig struct {
	*rig
	guest *homeSeedGuest
	host  string
}

func newRecordRig(t *testing.T) *recordRig {
	r := &recordRig{rig: newRig(t), host: t.TempDir()}
	r.guest = &homeSeedGuest{rig: r.rig}
	r.d.fx.r = r.guest
	r.labels[macLayout.refreshExtract(macLayout.in)] = "receive home"
	r.labels[macLayout.homeSeedCommand()] = "home seed"
	return r
}

// queue is the workflow's Seed before a session whose policy names the context paths and the home_seed files.
func (r *recordRig) queue(contextPaths, seeds []string) {
	r.t.Helper()
	root := repo.Path{Root: r.root}
	for _, p := range contextPaths {
		writeFile(r.t, filepath.Join(r.root, p), "x\n")
	}
	paths, err := repo.ParseContextPaths(context.Background(), root, contextPaths)
	if err != nil {
		r.t.Fatal(err)
	}
	var entries []homeseed.Entry
	for _, s := range seeds {
		writeFile(r.t, filepath.Join(r.host, s), "x\n")
		e, err := homeseed.ParseEntry("~/"+s, "")
		if err != nil {
			r.t.Fatal(err)
		}
		entries = append(entries, e)
	}
	seed, err := homeseed.Check(r.host, nil, entries)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: root, Slug: r.slug, Context: paths, HomeSeed: seed}); err != nil {
		r.t.Fatal(err)
	}
	r.mu.Lock()
	r.events, r.remotes, r.stdins, r.guestSeeded = nil, nil, nil, false
	r.mu.Unlock()
	r.d.pid++
}

func (r *recordRig) mustRun() {
	r.t.Helper()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		r.t.Fatalf("rc %d, %v; events %q", rc, err, r.log())
	}
}

// stagedPrev is the home_seed paths the last refresh was told to delete.
func (r *recordRig) stagedPrev() string {
	for _, e := range tarEntries(r.t, r.stdins["receive home"]) {
		if v, ok := strings.CutPrefix(e, homeseed.PrevName+": "); ok {
			return v
		}
	}
	return "no refresh"
}

// A start that fails after the context refresh deletes its clone, so the stored one still holds the dropped path: the
// next start deletes it there.
func TestContextDroppedInAFailedStartIsDeletedByTheNext(t *testing.T) {
	r := newRecordRig(t)
	r.queue([]string{"A.md", "B.md"}, nil)
	r.mustRun()

	r.queue([]string{"B.md"}, nil)
	r.fails = map[string]int{"receive env": 1}
	if _, err := r.runSession(r.opts()); err == nil || !slices.Contains(r.log(), "ssh context") {
		t.Fatalf("err %v, events %q; want a start that fails after the context refresh", err, r.log())
	}
	r.fails = nil

	r.queue([]string{"B.md"}, nil)
	r.mustRun()
	if got, want := r.remote("emu context: begin"), macLayout.contextCommand([]string{"B.md"}, []string{"A.md", "B.md"}); got != want {
		t.Errorf("context command %s; want A.md deleted too", got)
	}
	if got, err := driver.ReadPathRecord(r.d.ws(r.slug).path(contextDone)); err != nil || !slices.Equal(got, []string{"B.md"}) {
		t.Errorf("record after the export %q, %v; want B.md", got, err)
	}
}

// The policy seeds A, then B instead, which the guest does not place: the start is refused. With B dropped too, the next
// start still deletes A, which the stored HOME holds.
func TestHomeSeedDroppedInARefusedStartIsDeletedByTheNext(t *testing.T) {
	r := newRecordRig(t)
	r.guest.out = ".claude/A.md\n"
	r.queue(nil, []string{".claude/A.md"})
	r.mustRun()

	r.guest.out = ""
	r.queue(nil, []string{".claude/B.md"})
	if _, err := r.runSession(r.opts()); err == nil || !strings.Contains(err.Error(), "~/.claude/B.md") {
		t.Fatalf("err %v; want the start refused for B", err)
	}

	r.queue(nil, nil)
	r.mustRun()
	if got := r.stagedPrev(); got != ".claude/A.md\n" {
		t.Errorf("the next start deletes %q; want A", got)
	}
	r.queue(nil, nil)
	if exists(r.d.ws(r.slug).pending(homeSeedDir)) {
		t.Error("a refresh is queued though HOME holds no copy")
	}
}

// The clone of a session killed before its export holds that session's copies. The next session starts from what its
// recovery stores, so it deletes those.
func TestRecordsOfARecoveredClone(t *testing.T) {
	r := newRecordRig(t)
	r.guest.out = ".claude/A.md\n"
	r.queue([]string{"A.md"}, []string{".claude/A.md"})
	r.toolHangs = true
	r.onTool = func(*fakeProc) { // the disk floor keeps the clone, unexported
		r.mu.Lock()
		r.vmFree = sys.GiB
		r.mu.Unlock()
	}
	if _, err := r.runSession(r.opts()); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.vmFree = 500 * sys.GiB
	r.mu.Unlock()
	r.toolHangs, r.onTool = false, nil

	r.guest.out = ""
	r.queue(nil, nil)
	r.mustRun()
	if got := r.remote("emu context: begin"); got != macLayout.contextCommand(nil, []string{"A.md"}) {
		t.Errorf("context command %s; want the recovered clone's A.md deleted", got)
	}
	if got := r.stagedPrev(); got != ".claude/A.md\n" {
		t.Errorf("the refresh deletes %q; want the recovered HOME's A", got)
	}
}

// A clone that is gone without an export takes its records with it.
func TestRecordsOfALostClone(t *testing.T) {
	r := newRecordRig(t)
	w := r.d.ws(r.slug)
	writeFile(t, w.path(contextDone), "A.md\n")
	writeFile(t, w.applied(contextDone), "B.md\n")
	writeFile(t, w.applied(homeSeedDone), ".claude/B.md\n")
	writeFile(t, w.applied(includeTar), "TAR")
	if err := w.writeMeta(meta{Started: filepath.Base(r.clonePath(7))}); err != nil {
		t.Fatal(err)
	}
	if err := r.d.settle(r.slug); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{w.pending(includeTar): true, w.pending(contextDone): false, w.pending(homeSeedDone): false, w.path(homeSeedDone): false} {
		if exists(p) != want {
			t.Errorf("%s present %v", p, !want)
		}
	}
	if b, err := os.ReadFile(w.path(contextDone)); err != nil || string(b) != "A.md\n" {
		t.Errorf("the store's record %q, %v; want it as it was", b, err)
	}
}
