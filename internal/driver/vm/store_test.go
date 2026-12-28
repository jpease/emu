package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// homeTarOf builds a home.tar as the guest's homeTarCommand writes it: "./"-prefixed entries.
func homeTarOf(t *testing.T, p string, files map[string]string) {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if err := w.WriteHeader(&tar.Header{Name: "./" + n, Mode: 0o644, Size: int64(len(files[n])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, b.String())
}

func tarNames(t *testing.T, p string) []string {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []string
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if err != nil {
			return out
		}
		out = append(out, h.Name)
	}
}

func TestCleanCachesRewritesHomeTar(t *testing.T) {
	r := newRig(t)
	w := r.d.ws(r.slug)
	homeTarOf(t, w.path(homeTar), map[string]string{
		".zshrc":            "rc",
		".cargo/registry/x": "123456",
		".cargo/git/y":      "1234",
		".cargo/config":     "k",
	})
	langs := repo.Build{Langs: []repo.Lang{langNamed(t, "rust")}}
	dirs := langs.HomeDirs()
	got, err := r.d.Size(context.Background(), r.slug, langs)
	if err != nil || got != 10 {
		t.Fatalf("size %d, %v; want the 10 bytes under %q", got, err, dirs)
	}
	if err := r.d.Clean(context.Background(), r.idle(), langs, false); err != nil {
		t.Fatal(err)
	}
	if n := tarNames(t, w.path(homeTar)); len(n) != 4 {
		t.Errorf("clean without caches changed home.tar: %q", n)
	}
	if err := r.d.Clean(context.Background(), r.idle(), langs, true); err != nil {
		t.Fatal(err)
	}
	for _, n := range tarNames(t, w.path(homeTar)) {
		if underDirs(n, dirs) {
			t.Errorf("home.tar still holds %s", n)
		}
	}
	if n := tarNames(t, w.path(homeTar)); !reflect.DeepEqual(n, []string{"./.cargo/config", "./.zshrc"}) {
		t.Errorf("clean dropped more than the caches: %q", n)
	}
	if got, _ := r.d.Size(context.Background(), r.slug, langs); got != 0 {
		t.Errorf("size after clean %d", got)
	}
}

func langNamed(t *testing.T, name string) repo.Lang {
	t.Helper()
	l, err := repo.ParseLang(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestUnderDirs(t *testing.T) {
	dirs := []string{".cargo", "Library/Caches/x/"}
	for name, want := range map[string]bool{
		"./.cargo": true, "./.cargo/registry/a": true, ".cargo/x": true, "./.cargox": false,
		"./Library/Caches/x/y": true, "./Library/Caches": false, "./a/.cargo": false,
	} {
		if got := underDirs(name, dirs); got != want {
			t.Errorf("underDirs(%q) = %v", name, got)
		}
	}
}

func TestSeedQueuesOnceAndBranchIsIgnoredAfter(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.d.ws(r.slug)
	s, err := w.readSeed()
	if err != nil || s.Branch != "main" || !w.seeded() {
		t.Fatalf("seed %+v, %v", s, err)
	}
	st, _ := os.Stat(w.pending(seedBundle))
	b := repo.BranchName{Name: "main"}
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, Branch: &b}); err != nil {
		t.Fatal(err)
	}
	if st2, _ := os.Stat(w.pending(seedBundle)); !st2.ModTime().Equal(st.ModTime()) {
		t.Error("a seeded store was seeded again")
	}
	inc, err := repo.ParseIncludePath(repo.Path{Root: r.root}, "--include", "Package.swift")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, Include: []repo.IncludePath{inc}}); err != nil {
		t.Fatal(err)
	}
	if !exists(w.pending(includeTar)) {
		t.Error("no include tar queued")
	}
}

// With WorkCommit the queued bundle holds the uncommitted changes of tracked files as a commit on the branch, which Seed
// names. The host repo has no trace of it.
func TestSeedQueuesUncommittedChanges(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(filepath.Join(r.root, "Package.swift"), []byte("// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := hostGit(t, r.root, "rev-parse", "HEAD")
	var work string
	if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, WorkCommit: &work}); err != nil {
		t.Fatal(err)
	}
	if work == "" {
		t.Fatal("no temporary commit")
	}
	if exec.Command("git", "-C", r.root, "cat-file", "-e", work).Run() == nil {
		t.Error("the host repo holds the temporary commit")
	}
	clone := filepath.Join(t.TempDir(), "clone")
	hostGit(t, r.root, "clone", "-q", "-b", "main", r.d.ws(r.slug).pending(seedBundle), clone)
	if got := hostGit(t, clone, "rev-parse", "HEAD", "HEAD^"); got != work+"\n"+head {
		t.Errorf("the clone is at %q, want %s on %s", got, work, head)
	}
	if got := hostGit(t, clone, "show", "HEAD:Package.swift"); got != "// edited" {
		t.Errorf("Package.swift = %q", got)
	}
}

// The guest's clone commits as agent; with HostIdentity (policy host_git_identity) it commits as the host repo does.
func TestSeedIdentity(t *testing.T) {
	for host, want := range map[bool][2]string{false: {"agent", "agent@localhost"}, true: {"Owner", "owner@example.com"}} {
		r := newRig(t)
		for _, kv := range [][2]string{{"user.name", "Owner"}, {"user.email", "owner@example.com"}} {
			if out, err := exec.Command("git", "-C", r.root, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		if _, err := r.d.Seed(context.Background(), r.idle(), driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug, HostIdentity: host}); err != nil {
			t.Fatal(err)
		}
		if s, err := r.d.ws(r.slug).readSeed(); err != nil || s.Name != want[0] || s.Email != want[1] {
			t.Errorf("host identity %v: seed %+v, %v; want %v", host, s, err, want)
		}
	}
}

// Seed says whether it queued the clone's making: for an empty store, not for one a session has finished in.
func TestSeedSaysWhetherItMadeTheClone(t *testing.T) {
	r := newRig(t)
	spec := driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug}
	if seeded, err := r.d.Seed(context.Background(), r.idle(), spec); err != nil || !seeded {
		t.Fatalf("empty store: seeded %v, %v", seeded, err)
	}
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if seeded, err := r.d.Seed(context.Background(), r.idle(), spec); err != nil || seeded {
		t.Errorf("after a finished session: seeded %v, %v", seeded, err)
	}
}

func TestSyncWithoutWorkspaceIsNoClone(t *testing.T) {
	r := newRig(t)
	src, err := repo.ResolveSeedSource(context.Background(), r.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.d.Sync(context.Background(), r.idle(), repo.Path{Root: r.root}, src, ""); !errors.Is(err, driver.ErrNoClone) {
		t.Errorf("err %v", err)
	}
}

func TestDestroyScopes(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.d.ws(r.slug)
	for _, f := range []string{repoTar, homeTar, exportBundle, statusFile} {
		writeFile(t, w.path(f), f)
	}
	leftover := r.leftoverClone(1)
	writeFile(t, w.applied(includeTar), "applied")
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeClone); err != nil {
		t.Fatal(err)
	}
	if exists(w.applied("")) {
		t.Error("--fresh kept what the leftover had applied")
	}
	for f, want := range map[string]bool{repoTar: false, exportBundle: false, statusFile: false, homeTar: true, metaFile: true} {
		if exists(w.path(f)) != want {
			t.Errorf("--fresh: %s present %v, want %v", f, !want, want)
		}
	}
	if exists(w.pending(seedBundle)) || exists(leftover) {
		t.Error("--fresh kept the pending seed or the leftover clone")
	}
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeAll); err != nil {
		t.Fatal(err)
	}
	if exists(string(w)) {
		t.Error("rm kept the store")
	}
}

func TestAppliedStepFor(t *testing.T) {
	const c, other = "a-1.bundle", "a-2.bundle"
	for _, tc := range []struct {
		name              string
		m                 meta
		has, clone, vmDir bool
		want              appliedStep
	}{
		{"nothing recorded, nothing applied", meta{}, false, false, true, appliedKeep},
		{"a leftover without applied/", meta{Started: c}, false, true, true, appliedAdopt},
		{"an exported clone without applied/", meta{Started: c, Exported: c}, false, true, true, appliedKeep},
		{"a gone clone without applied/", meta{Started: c}, false, false, true, appliedKeep},
		{"applied, no record", meta{}, true, false, true, appliedRestore},
		{"applied, no record, no vm_dir", meta{}, true, false, false, appliedRestore},
		{"applied, clone present", meta{Started: c}, true, true, true, appliedKeep},
		{"applied, another clone exported", meta{Started: c, Exported: other}, true, true, true, appliedKeep},
		{"applied, clone gone", meta{Started: c}, true, false, true, appliedRestore},
		{"applied, no vm_dir", meta{Started: c}, true, false, false, appliedKeep},
		{"applied and exported", meta{Started: c, Exported: c}, true, true, true, appliedDrop},
		{"applied and exported, clone gone", meta{Started: c, Exported: c}, true, false, true, appliedDrop},
	} {
		if got := appliedStepFor(tc.m, tc.has, tc.clone, tc.vmDir); got != tc.want {
			t.Errorf("%s: step %d, want %d", tc.name, got, tc.want)
		}
	}
}

// One row per state a crash can leave the queue in: what settle makes of pending/ and applied/.
func TestSettleAfterACrash(t *testing.T) {
	type files = map[string]string
	const clone = "clone" // stands for the name of the clone the row records
	for _, tc := range []struct {
		name                 string
		pending, applied     files // nil: no directory
		started, exported    string
		cloneThere, noVMDir  bool
		wantPending, wantApp files
	}{
		{name: "before the rename", pending: files{"a": "queued"}, wantPending: files{"a": "queued"}},
		{name: "after the rename, before the record", applied: files{"a": "applied"}, cloneThere: true,
			wantPending: files{"a": "applied"}},
		{name: "after the record", pending: files{"a": "new"}, applied: files{"a": "applied"}, started: clone, cloneThere: true,
			wantPending: files{"a": "new"}, wantApp: files{"a": "applied"}},
		{name: "recovery export, before the meta says exported", applied: files{"a": "applied"}, started: clone,
			exported: "earlier", cloneThere: true, wantApp: files{"a": "applied"}},
		{name: "after the meta says exported", pending: files{"a": "new"}, applied: files{"a": "applied"}, started: clone,
			exported: clone, cloneThere: true, wantPending: files{"a": "new"}},
		{name: "during a restore", pending: files{"a": "newer", "b": "restored"}, applied: files{"a": "older", "c": "left"},
			started: clone, wantPending: files{"a": "newer", "b": "restored", "c": "left"}},
		{name: "a missing vm_dir", applied: files{"a": "applied"}, started: clone, noVMDir: true, wantApp: files{"a": "applied"}},
		{name: "a leftover of an emu without applied/", pending: files{"a": "queued"}, started: clone, cloneThere: true,
			wantApp: files{"a": "queued"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			w := r.d.ws(r.slug)
			for name, content := range tc.pending {
				writeFile(t, w.pending(name), content)
			}
			for name, content := range tc.applied {
				writeFile(t, w.applied(name), content)
			}
			path := r.clonePath(1)
			named := func(s string) string {
				if s == clone {
					return filepath.Base(path)
				}
				return s
			}
			if err := os.MkdirAll(string(w), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := w.writeMeta(meta{Started: named(tc.started), Exported: named(tc.exported)}); err != nil {
				t.Fatal(err)
			}
			if tc.cloneThere {
				writeFile(t, filepath.Join(path, "MACAddress.txt"), macSlots.mac(0))
			}
			if tc.noVMDir {
				if err := os.RemoveAll(r.vmDir); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.d.settle(r.slug); err != nil {
				t.Fatal(err)
			}
			for dir, want := range map[string]files{w.pending(""): tc.wantPending, w.applied(""): tc.wantApp} {
				var got files
				ents, err := os.ReadDir(dir)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				for _, e := range ents {
					b, err := os.ReadFile(filepath.Join(dir, e.Name()))
					if err != nil {
						t.Fatal(err)
					}
					if got == nil {
						got = files{}
					}
					got[e.Name()] = string(b)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s holds %v, want %v", filepath.Base(dir), got, want)
				}
			}
		})
	}
}

// clean --home deletes home.tar and the home_seed record and keeps the clone's files; a stopped clone not yet
// recovered holds a newer HOME, so it is refused and kept.
func TestDestroyHomeKeepsTheClone(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.d.ws(r.slug)
	for _, f := range []string{repoTar, homeTar, homeSeedDone, exportBundle, statusFile} {
		writeFile(t, w.path(f), f)
	}
	leftover := r.leftoverClone(1)
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeHome); err == nil || !exists(leftover) || !exists(w.path(homeTar)) {
		t.Fatalf("with a leftover clone: err %v, clone kept %v, home.tar kept %v", err, exists(leftover), exists(w.path(homeTar)))
	}
	if err := os.RemoveAll(leftover); err != nil {
		t.Fatal(err)
	}
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeHome); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{homeTar: false, homeSeedDone: false, repoTar: true, exportBundle: true, statusFile: true, metaFile: true} {
		if exists(w.path(f)) != want {
			t.Errorf("--home: %s present %v, want %v", f, !want, want)
		}
	}
}

func TestDestroyRefusesARunningClone(t *testing.T) {
	r := newRig(t)
	clone := r.clonePath(1)
	writeFile(t, filepath.Join(clone, "lock"), "")
	f, ok, err := slotfile.TryLock(filepath.Join(clone, "lock"))
	if err != nil || !ok {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	live, err := r.d.Live(context.Background(), r.slug)
	if err != nil || len(live) != 1 || !strings.Contains(live[0], filepath.Base(clone)) {
		t.Errorf("live %q, %v", live, err)
	}
	if err := r.d.Destroy(context.Background(), r.idle(), driver.ScopeAll); err == nil {
		t.Error("destroyed a running clone")
	}
}

// Deleting a started, never exported clone says so, naming it; a clone whose export is recorded, or one killed before
// its workspace went in, is no lost work and gets no such line.
func TestDestroyNamesADiscardedLeftover(t *testing.T) {
	for _, scope := range []driver.Scope{driver.ScopeClone, driver.ScopeAll} {
		r := newRig(t)
		r.seed()
		leftover := r.leftoverClone(1)
		var err error
		out := stderrOf(t, func() { err = r.d.Destroy(context.Background(), r.idle(), scope) })
		if err != nil || exists(leftover) {
			t.Fatalf("scope %v: err %v, clone present %v", scope, err, exists(leftover))
		}
		if !strings.Contains(out, "discarded "+leftover) || !strings.Contains(out, "never exported") || strings.Count(out, "\n") != 1 {
			t.Errorf("scope %v: stderr %q; want one line naming %s", scope, out, leftover)
		}

		r = newRig(t)
		r.seed()
		exported := r.clonePath(2)
		r.unstartedClone(3)
		writeFile(t, filepath.Join(exported, "MACAddress.txt"), macSlots.mac(0))
		m, _ := r.d.ws(r.slug).readMeta()
		m.Exported = filepath.Base(exported)
		if err := r.d.ws(r.slug).writeMeta(m); err != nil {
			t.Fatal(err)
		}
		out = stderrOf(t, func() { err = r.d.Destroy(context.Background(), r.idle(), scope) })
		if err != nil || strings.Contains(out, "never exported") {
			t.Errorf("scope %v: err %v, stderr %q; want no lost-work line", scope, err, out)
		}
	}
}

func TestInventory(t *testing.T) {
	r := newRig(t)
	if ws, other, err := r.d.Inventory(context.Background(), true); ws != nil || other != nil || err != nil {
		t.Fatalf("empty host: %v %v %v", ws, other, err)
	}
	r.seed()
	r.leftoverClone(7)
	writeFile(t, filepath.Join(macOS.clones(r.vmDir).dir, "junk"), "")
	// The scratch bundles `emu vm golden ls` lists are listed too, whoever owns them.
	provision, doctor := filepath.Join(r.vmDir, "provision-4242.bundle"), filepath.Join(r.vmDir, "doctor-4243.bundle")
	for _, b := range []string{provision, doctor} {
		writeFile(t, filepath.Join(b, "MACAddress.txt"), macSlots.mac(0))
	}
	ws, other, err := r.d.Inventory(context.Background(), true)
	if err != nil || len(ws) != 1 || len(other) != 3 || !slices.Contains(other, provision) || !slices.Contains(other, doctor) {
		t.Fatalf("%+v %q %v", ws, other, err)
	}
	w := ws[0]
	if w.Kind != workspace.KindMacOS || w.Slug != r.slug || w.Repo != r.root || w.Sized || w.LastUsed.IsZero() {
		t.Errorf("info %+v; want unsized while a leftover clone exists", w)
	}
}

func TestReap(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.d.ws(r.slug)
	exported, leftover := r.clonePath(1), r.leftoverClone(2)
	writeFile(t, filepath.Join(exported, "MACAddress.txt"), macSlots.mac(0))
	m, _ := w.readMeta()
	m.Exported = filepath.Base(exported)
	if err := w.writeMeta(m); err != nil {
		t.Fatal(err)
	}
	r.pfRC["check"] = 3
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(exported) || !exists(leftover) {
		t.Errorf("reap: exported present %v, leftover present %v", exists(exported), exists(leftover))
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"remove " + filepath.Base(exported), "vm-pf check"}) {
		t.Errorf("events %q; nothing loaded, so no down", got)
	}

	r.events = nil
	r.markPF()
	r.pfRC["check"] = 0
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"vm-pf check", "vm-pf down"}) {
		t.Errorf("events %q", got)
	}
	if exists(pfMarker(r.c.HostStateDir)) {
		t.Error("the marker outlived the down that unloaded the rules")
	}

	r.events = nil
	r.markPF()
	s, err := macSlots.take(r.c.HostStateDir, "session")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.log(); len(got) != 0 {
		t.Errorf("reap with a slot held: %q", got)
	}
}

// emu reap runs from the LaunchAgent every 10 s. While its vm-pf check and down run, a session starting meanwhile
// takes a slot instead of being refused with both slots in use: reap probes the slots and lets go before sudo.
func TestReapLeavesSlotsToStartingSessions(t *testing.T) {
	r := newRig(t)
	r.markPF()
	r.pfRC["check"] = 0
	var took []string
	r.onPF = func(verb string) {
		s, err := macSlots.take(r.c.HostStateDir, "starting")
		if err != nil {
			t.Errorf("a session starting during vm-pf %s: %v", verb, err)
			return
		}
		s.release()
		took = append(took, verb)
	}
	if err := r.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"vm-pf check", "vm-pf down"}) || len(took) != 2 {
		t.Errorf("events %q, slot taken during %q", got, took)
	}
}

// The container scripts run in the guest with /work, /in and /out moved under the agent's home, and still parse.
func TestGuestScripts(t *testing.T) {
	stale := regexp.MustCompile(`(^|[\s"'=])/(work|in|out)/`)
	for name, s := range map[string]string{
		"seed": macLayout.inGuest(wsscript.SeedScript), "probe": macLayout.inGuest(wsscript.SeededProbe), "sync": macLayout.inGuest(wsscript.SyncScript),
		"export": macLayout.inGuest(wsscript.ExportScript), "status": macLayout.inGuest(wsscript.StatusScript), "clean": macLayout.inGuest(wsscript.CleanScript),
		"context": macLayout.inGuest(wsscript.ContextScript), "home seed": macLayout.inGuest(wsscript.HomeSeedScript), "selfcheck": macLayout.selfCheck(),
		"tool": toolScript(macLayout.env), "access": accessScript,
	} {
		if m := stale.FindString(s); m != "" {
			t.Errorf("%s still names a container path: %q", name, m)
		}
		if out, err := exec.Command("/bin/bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	if !strings.Contains(macLayout.exportCommand(nil), macLayout.out+"/export.bundle") || !strings.Contains(macLayout.inGuest(wsscript.SeedScript), macLayout.in+"/seed.bundle") {
		t.Error("paths not moved")
	}
}

// The guest's tool script: a missing workspace is 125 and a missing tool 127, which the workflow reads as a session
// that never started; the provider keys are read once and deleted; a background job the tool leaves holding its
// output is killed when the tool exits, so the output closes (as sshd needs to end the session) and the status stays.
func TestToolScript(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) int {
		cmd := exec.Command("/bin/bash", append([]string{"-c", strings.ReplaceAll(toolScript(macLayout.env), macLayout.env, filepath.Join(dir, "env")), "emu"}, args...)...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // sshd makes the command a session leader
		out, err := cmd.CombinedOutput()
		t.Logf("%q: %s", args, out)
		return statusOf(err)
	}
	if rc := run(filepath.Join(dir, "missing"), "true"); rc != 125 {
		t.Errorf("missing workspace: %d", rc)
	}
	if rc := run(dir, "no-such-tool-emu"); rc != 127 {
		t.Errorf("missing tool: %d", rc)
	}
	writeFile(t, filepath.Join(dir, "env"), envFile([]string{"ANTHROPIC_API_KEY=a 'quoted' key"}))
	if rc := run(dir, "/bin/sh", "-c", `[ "$ANTHROPIC_API_KEY" = "a 'quoted' key" ] && exit 7`); rc != 7 {
		t.Errorf("keys not exported: %d", rc)
	}
	writeFile(t, filepath.Join(dir, "env"), envFile([]string{"A=1", driver.ScopeVar("@acme") + "=http://f/it's/"}))
	if rc := run(dir, "/usr/bin/env", "bash", "-c", `env | grep -qxF "npm_config_@acme:registry=http://f/it's/" && [ "$A" = 1 ] && exit 7`); rc != 7 {
		t.Errorf("a variable that is no shell identifier: %d", rc)
	}
	if exists(filepath.Join(dir, "env")) {
		t.Error("the env file outlived the tool's start")
	}
	start := time.Now()
	if rc := run(dir, "/bin/sh", "-c", "(sleep 60 &); exit 3"); rc != 3 {
		t.Errorf("tool with a background job: %d, want its own status 3", rc)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("the output closed after %s: the background job outlived the tool", d)
	}
}

func TestLeaseMACForms(t *testing.T) {
	text := "{\n\tip_address=192.168.64.7\n\thw_address=1,2:65:6d:75:0:1\n\tlease=0x1\n}\n" +
		"{\n\tip_address=192.168.64.8\n\thw_address=1,02:65:6d:75:00:02\n\tlease=0x1\n}\n"
	for n, want := range map[int]string{0: "192.168.64.7", 1: "192.168.64.8"} {
		if got := leasesFor(parseLeases(text), macSlots.mac(n)); !slices.Equal(got, []string{want}) {
			t.Errorf("slot %d (%s): %q, want %q", n, macSlots.mac(n), got, want)
		}
	}
	if got := leasesFor(parseLeases(text), "2:65:6D:75:0:2"); !slices.Equal(got, []string{"192.168.64.8"}) {
		t.Errorf("unpadded upper-case query: %q", got)
	}
}

func TestStartLine(t *testing.T) {
	ch := make(chan struct{})
	w := &startLine{ch: ch}
	for _, part := range []string{"emu-vm: booting\n", `{"bundle":"/v/s.bun`, "dle\",\"pid\":1}\n"} {
		_, _ = w.Write([]byte(part))
	}
	select {
	case <-ch:
	default:
		t.Fatal("start line not seen")
	}
	_, _ = w.Write([]byte("{\n")) // a second line must not close ch again
}

func TestSeedRefusesAnotherRepoAndAdoptsALegacyStore(t *testing.T) {
	r := newRig(t)
	r.seed()
	w := r.d.ws(r.slug)
	m, err := w.readMeta()
	if err != nil || m.Roots == "" {
		t.Fatalf("meta after seed: %+v, %v", m, err)
	}
	// A different repository now sits at the same path.
	if err := os.RemoveAll(r.root); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(r.root, "other.txt"), "x")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", "another"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	spec := driver.SeedSpec{Root: repo.Path{Root: r.root}, Slug: r.slug}
	_, err = r.d.Seed(context.Background(), r.idle(), spec)
	if err == nil || !strings.Contains(err.Error(), "different repository") {
		t.Fatalf("Seed of another repo = %v", err)
	}
	if after, _ := w.readMeta(); after != m {
		t.Errorf("a refused seed rewrote the meta: %+v", after)
	}
	// A store seeded before identities has none: it adopts the repo at hand.
	if err := w.writeMeta(meta{Repo: m.Repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.Seed(context.Background(), r.idle(), spec); err != nil {
		t.Fatalf("legacy store refused: %v", err)
	}
	if after, _ := w.readMeta(); after.Roots == "" || after.Roots == m.Roots {
		t.Errorf("legacy store did not adopt: %+v", after)
	}
}

// rawTarHeader is one 512-byte GNU header with the given typeflag, size and old-GNU realsize field, no body.
func rawTarHeader(name string, typeflag byte, size, realSize int64) []byte {
	b := make([]byte, 512)
	copy(b, name)
	copy(b[100:], "0000644\x00")
	copy(b[108:], "0000000\x00")
	copy(b[116:], "0000000\x00")
	copy(b[124:], fmt.Sprintf("%011s\x00", strconv.FormatInt(size, 8)))
	copy(b[136:], "00000000000\x00")
	b[156] = typeflag
	copy(b[483:], fmt.Sprintf("%012o", realSize))
	copy(b[257:], "ustar  \x00")
	for i := 148; i < 156; i++ {
		b[i] = ' '
	}
	sum := 0
	for _, c := range b {
		sum += int(c)
	}
	copy(b[148:], fmt.Sprintf("%06o\x00 ", sum))
	return b
}

func TestStripTarAndCacheSizeRefuseExpandingEntries(t *testing.T) {
	const huge = 1<<33 - 1                          // the largest size the 11-digit octal field holds, far over the tar
	sparse := rawTarHeader("./big", 'S', 0, 32<<30) // old-GNU realsize, 12 octal digits
	for name, entry := range map[string][]byte{
		"old-gnu sparse":  sparse,
		"oversized size":  rawTarHeader("./.cache/x", '0', huge, 0),
		"oversized plain": rawTarHeader("./y", '0', huge, 0),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "home.tar")
			data := append(slices.Clone(entry), make([]byte, 1024)...)
			if err := os.WriteFile(p, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if n, err := cacheSize(p, []string{".cache"}); err == nil {
				t.Errorf("cacheSize = %d, want an error", n)
			}
			if err := stripTar(p, []string{".cache"}); err == nil {
				t.Error("stripTar succeeded, want an error")
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("home.tar changed or unreadable: %v", err)
			}
			ents, _ := os.ReadDir(dir)
			if len(ents) != 1 {
				t.Errorf("temp file left behind: %v", ents)
			}
		})
	}
}

// Modes the agent set that deny their owner fail neither the export's steps nor its clean, and nothing outside what is
// exported or removed changes mode.
func TestExportOfUnreadableFilesAndReadOnlyOutput(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the guest's tar is macOS's bsdtar")
	}
	home := t.TempDir()
	l := newLayout(home, filepath.Dir(home), t.TempDir())
	gitRepo(t, l.repo)
	writeFile(t, filepath.Join(l.repo, ".gitignore"), "/tmp/\n")
	outside := filepath.Join(t.TempDir(), "outside")
	writeFile(t, outside, "x")
	noRead, readOnly := filepath.Join(l.repo, "tmp/f"), filepath.Join(l.repo, "target/ro")
	homeFile, homeDir := filepath.Join(home, "notes"), filepath.Join(home, "locked")
	for _, p := range []string{noRead, filepath.Join(readOnly, "f"), homeFile, filepath.Join(homeDir, "f")} {
		writeFile(t, p, "x")
	}
	if err := os.Symlink(outside, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	for p, mode := range map[string]os.FileMode{noRead: 0, readOnly: 0o555, homeFile: 0, homeDir: 0, outside: 0} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = os.Chmod(readOnly, 0o755)
		_ = os.Chmod(homeDir, 0o755)
	})
	for _, s := range []struct{ name, cmd string }{
		{"status", l.statusCommand([]string{"/target/"})}, {"clean", l.cleanCommand([]string{"/target/"})},
		{"repo.tar", l.repoTarCommand()}, {"home.tar", l.homeTarCommand(nil)},
	} {
		c := exec.Command("/bin/sh", "-c", s.cmd)
		c.Env = append(os.Environ(), "HOME="+home)
		var stderr strings.Builder
		c.Stderr = &stderr
		if err := c.Run(); err != nil {
			t.Errorf("%s: %v: %s", s.name, err, stderr.String())
		}
	}
	if exists(readOnly) {
		t.Error("the read-only build output survived clean")
	}
	if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0 {
		t.Errorf("the symlink's target changed: %v, %v", fi, err)
	}
}

// hostGit runs git on dir and returns what it prints.
func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
