package emu

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// twoRoutes is an Apple-platform repo on a Mac: its own route is the macOS VM's, and emu run --force-linux gives it a
// workspace on the Linux VM's.
type twoRoutes struct {
	c            *config.Config
	host         string
	slug         repo.Slug
	macOS, linux *vm.Driver
}

func newTwoRoutes(t *testing.T) *twoRoutes {
	t.Helper()
	host, _ := agentClone(t)
	writeFile(t, host, "Package.swift")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "apple")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), ExeDir: t.TempDir()}
	root := repo.Path{Root: host}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	r := &twoRoutes{c: c, host: host, slug: slug, macOS: vm.New(c), linux: vm.NewLinux(c)}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{MacOS: r.macOS, LinuxVM: r.linux} }
	t.Cleanup(func() { hostDrivers = old })
	return r
}

// store gives d's store the workspace a finished session left, whose main holds one commit adding file, with extra
// branches there too, and returns that commit.
func (r *twoRoutes) store(t *testing.T, d *vm.Driver, file string, extra ...string) string {
	t.Helper()
	agent := filepath.Join(t.TempDir(), "agent")
	gitT(t, r.host, "clone", "-q", r.host, agent)
	writeFile(t, agent, file)
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "add "+file)
	for _, b := range extra {
		gitT(t, agent, "branch", b)
	}
	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	writeStore(t, d, r.slug, map[string]string{"export.bundle": string(b), "repo.tar": "x", "status": `{"out":"-\n","rc":0}`})
	return gitT(t, agent, "rev-parse", "HEAD")
}

// refs is the imported refs, by the name under refs/agent/<slug>/.
func (r *twoRoutes) refs(t *testing.T) map[string]string {
	t.Helper()
	ns := "refs/agent/" + r.slug.String() + "/"
	out := map[string]string{}
	for _, l := range strings.Split(gitT(t, r.host, "for-each-ref", "--format=%(refname) %(objectname)", ns), "\n") {
		if name, sha, ok := strings.Cut(l, " "); ok {
			out[strings.TrimPrefix(name, ns)] = sha
		}
	}
	return out
}

func (r *twoRoutes) importIt(t *testing.T, asJSON bool) (string, error) {
	t.Helper()
	var err error
	out := stdoutOf(t, func() { err = Import(r.c, importer.ImportOptions{RepoArg: r.host, JSON: asJSON}) })
	return out, err
}

// fakeGitleaks puts a gitleaks running the shell lines scan first in PATH.
func fakeGitleaks(t *testing.T, scan string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo 1; exit 0; fi\n" + scan + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gitleaks"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// With nobody at a terminal, a policy naming accept-risky lets a hook change through but no failed secret scan, whatever
// flags are given. The session record keeps which were.
func TestUnattendedImportNeverAcceptsSecrets(t *testing.T) {
	r := newTwoRoutes(t)
	root, err := repo.ResolveRepo(context.Background(), r.host)
	if err != nil {
		t.Fatal(err)
	}
	r.c.ConfigDir = policyFor(t, root, `unattended_overrides = ["accept-risky"]`).ConfigDir
	r.store(t, r.macOS, ".githooks/pre-commit")
	risky, both := importer.Overrides{Risky: true}, importer.Overrides{Risky: true, Secrets: true}
	run := func(accept importer.Overrides) error {
		var err error
		stdoutOf(t, func() { err = Import(r.c, importer.ImportOptions{RepoArg: r.host, Accept: accept}) })
		return err
	}

	fakeGitleaks(t, "echo boom >&2; exit 1")
	for _, accept := range []importer.Overrides{risky, both} {
		if err := run(accept); err == nil || !strings.Contains(err.Error(), "--accept-secrets") {
			t.Errorf("import %s of a failed scan: %v, want a refusal naming --accept-secrets", accept.Flags(), err)
		}
	}
	if got := r.refs(t); len(got) != 0 {
		t.Errorf("a refused import wrote %v", got)
	}
	fakeGitleaks(t, "echo '[]'")
	if err := run(risky); err != nil {
		t.Errorf("import --accept-risky of a hook change and a clean scan: %v", err)
	}

	evs, err := workspace.ReadRepoSessions(r.c, r.slug)
	if err != nil {
		t.Fatal(err)
	}
	type given struct{ risky, secrets, imported bool }
	var got []given
	for _, e := range evs {
		if e.Event == workspace.EventImport {
			got = append(got, given{e.AcceptRisky, e.AcceptSecrets, e.Imported})
		}
	}
	if want := []given{{true, false, false}, {true, true, false}, {true, false, true}}; !slices.Equal(got, want) {
		t.Errorf("session record of the imports = %+v, want %+v", got, want)
	}
}

// emu import brings back the workspace of each route, those of the route --force-linux took under a prefix of their
// own. A later import of either replaces its own refs alone. Serial: an import points the whole process's git at its
// quarantine (GIT_OBJECT_DIRECTORY).
func TestImportTakesEveryRoute(t *testing.T) {
	r := newTwoRoutes(t)
	mac, linux := r.store(t, r.macOS, "mac.txt", "mac-only"), r.store(t, r.linux, "linux.txt", "linux-only")
	out, err := r.importIt(t, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"main": mac, "mac-only": mac, "emu-linux-vm/main": linux, "emu-linux-vm/linux-only": linux}
	if got := r.refs(t); !equalRefs(got, want) {
		t.Errorf("refs %v, want %v\n%s", got, want, out)
	}
	if !strings.Contains(out, "emu review --branch emu-linux-vm/main ") {
		t.Errorf("the report names no review of the Linux branch:\n%s", out)
	}

	mac2 := r.store(t, r.macOS, "mac2.txt")
	out, err = r.importIt(t, true)
	if err != nil {
		t.Fatal(err)
	}
	want = map[string]string{"main": mac2, "emu-linux-vm/main": linux, "emu-linux-vm/linux-only": linux}
	if got := r.refs(t); !equalRefs(got, want) {
		t.Errorf("after a new macOS session: refs %v, want %v", got, want)
	}
	var doc importer.ImportDoc
	dec := json.NewDecoder(bytes.NewBufferString(out))
	if err := dec.Decode(&doc); err != nil || dec.More() {
		t.Fatalf("--json is not one document (%v):\n%s", err, out)
	}
	names := map[string]string{}
	for _, b := range doc.Branches {
		names[b.Branch] = b.Commit
	}
	if !doc.Imported || !equalRefs(names, want) {
		t.Errorf("--json: imported %v, branches %v; want %v", doc.Imported, names, want)
	}
}

func equalRefs(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A route that fails does not keep the other from being imported, and the command still fails.
func TestImportGoesOnPastAFailedRoute(t *testing.T) {
	for name, asJSON := range map[string]bool{"text": false, "json": true} {
		t.Run(name, func(t *testing.T) {
			r := newTwoRoutes(t)
			r.store(t, r.macOS, "mac.txt")
			writeStore(t, r.macOS, r.slug, map[string]string{"export.bundle": "no bundle"})
			linux := r.store(t, r.linux, "linux.txt")
			var out string
			var err error
			notes := captureStderr(t, func() { out, err = r.importIt(t, asJSON) })
			if err == nil || !strings.Contains(err.Error(), "bundle failed verification") {
				t.Errorf("err = %v; want the macOS store's", err)
			}
			if got := r.refs(t); !equalRefs(got, map[string]string{"emu-linux-vm/main": linux}) {
				t.Errorf("refs %v; want the Linux workspace's", got)
			}
			if !strings.Contains(notes, "note: imported: the linux-vm workspace; not imported: the macos workspace") {
				t.Errorf("no note says which route was imported:\n%s", notes)
			}
			if asJSON && !strings.Contains(out, `"imported": false`) {
				t.Errorf("--json calls a failed import imported:\n%s", out)
			}
		})
	}
}

// queuedSyncs is how many syncs wait for d's next session.
func (r *twoRoutes) queuedSyncs(t *testing.T, d *vm.Driver) int {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(d.StorePath(r.slug), "pending", "sync-*.bundle"))
	if err != nil {
		t.Fatal(err)
	}
	return len(got)
}

// emu sync queues the host's commits for each route's workspace, and records the host's HEAD for those alone.
func TestSyncTakesEveryRoute(t *testing.T) {
	head := func(r *twoRoutes, d *vm.Driver) string { return workspace.HostHead(r.c, r.slug, d.Kind()) }
	t.Run("only the Linux VM's", func(t *testing.T) {
		r := newTwoRoutes(t)
		r.store(t, r.linux, "linux.txt")
		if err := Sync(r.c, repo.SyncOptions{RepoArg: r.host}); err != nil {
			t.Fatal(err)
		}
		now := gitT(t, r.host, "rev-parse", "HEAD")
		if m, l := r.queuedSyncs(t, r.macOS), r.queuedSyncs(t, r.linux); m != 0 || l != 1 {
			t.Errorf("queued %d for the macOS VM and %d for the Linux VM; want 0 and 1", m, l)
		}
		if head(r, r.linux) != now || head(r, r.macOS) != "" {
			t.Errorf("host HEAD recorded: Linux %q, macOS %q; want %s and none", head(r, r.linux), head(r, r.macOS), now)
		}
	})
	t.Run("both", func(t *testing.T) {
		r := newTwoRoutes(t)
		r.store(t, r.linux, "linux.txt")
		r.store(t, r.macOS, "mac.txt")
		if err := Sync(r.c, repo.SyncOptions{RepoArg: r.host}); err != nil {
			t.Fatal(err)
		}
		now := gitT(t, r.host, "rev-parse", "HEAD")
		if m, l := r.queuedSyncs(t, r.macOS), r.queuedSyncs(t, r.linux); m != 1 || l != 1 {
			t.Errorf("queued %d and %d; want one each", m, l)
		}
		if head(r, r.linux) != now || head(r, r.macOS) != now {
			t.Errorf("host HEAD recorded: Linux %q, macOS %q; want %s", head(r, r.linux), head(r, r.macOS), now)
		}
	})
	t.Run("one fails", func(t *testing.T) {
		r := newTwoRoutes(t)
		r.store(t, r.linux, "linux.txt")
		r.store(t, r.macOS, "mac.txt")
		writeStore(t, r.macOS, r.slug, map[string]string{"meta.json": "{"})
		if err := Sync(r.c, repo.SyncOptions{RepoArg: r.host}); err == nil || !strings.Contains(err.Error(), "meta.json") {
			t.Errorf("err = %v; want the macOS store's", err)
		}
		if r.queuedSyncs(t, r.linux) != 1 || head(r, r.linux) == "" || head(r, r.macOS) != "" {
			t.Errorf("Linux queued %d, heads %q and %q; want the Linux one alone done", r.queuedSyncs(t, r.linux), head(r, r.linux), head(r, r.macOS))
		}
	})
	t.Run("none", func(t *testing.T) {
		r := newTwoRoutes(t)
		if err := Sync(r.c, repo.SyncOptions{RepoArg: r.host}); err == nil || !strings.Contains(err.Error(), "no workspace for ") || !strings.Contains(err.Error(), "try: emu run") {
			t.Errorf("err = %v; want the refusal naming emu run", err)
		}
		if _, err := r.importIt(t, false); err == nil || !strings.Contains(err.Error(), "nothing to import") {
			t.Errorf("import: %v; want the refusal of a repo with no workspace", err)
		}
	})
}

// emu verify --branch runs where the branch was made.
func TestVerifyBackendFollowsTheBranch(t *testing.T) {
	r := newTwoRoutes(t)
	for branch, want := range map[string]driver.Driver{"": r.macOS, "main": r.macOS, "emu-linux-vm/main": r.linux, "emu-container/main": r.macOS} {
		var b *repo.BranchName
		if branch != "" {
			b = &repo.BranchName{Name: branch}
		}
		if d, err := verifyBackend(Drivers(r.c), repo.Path{Root: r.host}, b); err != nil || d != want {
			t.Errorf("%q: %v, %v; want %s", branch, d, err, want.Kind())
		}
	}
}
