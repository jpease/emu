package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// fetchAll fetches every branch of bundle into a new empty repository and returns its refs under refs/archive/, one
// "<sha> <ref>" line each.
func fetchAll(t *testing.T, bundle string) string {
	t.Helper()
	dst := t.TempDir()
	gitT(t, dst, "init", "-q")
	gitT(t, dst, "fetch", "-q", bundle, "refs/heads/*:refs/archive/*")
	return gitT(t, dst, "for-each-ref", "--format=%(objectname) %(refname)", "refs/archive/")
}

// The container route's archive is an export with no haves: its bundle names no prerequisite, so git fetch reads
// it in a repository holding none of the workspace's history, with the workspace's branches and its uncommitted work.
func TestArchiveBundleOfAnExportWithNoHavesIsReadAnywhere(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	gitT(t, agent, "checkout", "-qb", "feat")
	writeFile(t, agent, "feat.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "feat")
	writeFile(t, agent, "wip.txt")
	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatal(err)
	}
	out, thin, err := selfContained(context.Background(), bundle, "", 0)
	if err != nil || out != bundle || thin != "" {
		t.Fatalf("selfContained = %q, %q, %v; want the bundle itself and no prerequisite", out, thin, err)
	}
	refs := fetchAll(t, bundle)
	for _, want := range []string{gitT(t, agent, "rev-parse", "feat") + " refs/archive/feat", "refs/archive/main", "refs/archive/" + workspace.WipBranch} {
		if !strings.Contains(refs, want) {
			t.Errorf("fetched refs %q lack %q", refs, want)
		}
	}
}

// The macOS VM store's bundle was made with the host's haves, so it names the commits it builds on. selfContained
// adds them from a host repo that holds them, and the result is read in an empty repository at the same tips; a
// repo that lacks them, or none, leaves the bundle as it is and says why. A completion over the limit is dropped for
// the bundle as it is, with nothing left of it.
func TestSelfContainedAddsTheCommitsTheBundleBuildsOn(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	writeFile(t, agent, "more.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "more")
	tip := gitT(t, agent, "rev-parse", "HEAD")
	bundle, err := exportWith(t, agent, []string{base})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := bundlePrerequisites(bundle); err != nil || n != 1 {
		t.Fatalf("bundlePrerequisites = %d, %v; want the host's commit", n, err)
	}
	ctx := context.Background()
	const roomy = 1 << 30

	unrelated := commitRepo(t, "x.go").String()
	for h, why := range map[string]string{"": "no repo is recorded", unrelated: unrelated + " lacks", filepath.Join(t.TempDir(), "gone"): "is no repo"} {
		if out, thin, err := selfContained(ctx, bundle, h, roomy); err != nil || out != bundle || !strings.Contains(thin, "missing 1 commits") || !strings.Contains(thin, why) {
			t.Errorf("host %q: selfContained = %q, %q, %v; want the bundle as it is, saying %q", h, out, thin, err, why)
		}
	}

	small := sys.Size(200)
	if out, thin, err := selfContained(ctx, bundle, host, small); err != nil || out != bundle || !strings.Contains(thin, "would pass the free space limit of "+small.String()) {
		t.Errorf("a completion over the limit: selfContained = %q, %q, %v; want the bundle as it is", out, thin, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(bundle)); len(entries) != 1 {
		t.Errorf("a completion over the limit left %v", entries)
	}

	out, thin, err := selfContained(ctx, bundle, host, roomy)
	if err != nil || out == bundle || thin != "" {
		t.Fatalf("selfContained = %q, %q, %v; want a new bundle with no prerequisite", out, thin, err)
	}
	if got, err := bundlePrerequisites(out); err != nil || got != 0 {
		t.Errorf("the completed bundle names %d prerequisites, %v", got, err)
	}
	if st, err := os.Stat(out); err != nil || st.Size() <= int64(small) {
		t.Errorf("the completed bundle: %v, %v; want one over the small limit above", st, err)
	}
	if refs := fetchAll(t, out); !strings.Contains(refs, tip+" refs/archive/main") {
		t.Errorf("fetched refs %q; want main at %s", refs, tip)
	}
	if entries, _ := os.ReadDir(filepath.Dir(bundle)); len(entries) != 2 {
		t.Errorf("the scratch repository was left behind: %v", entries)
	}
}

// Completing a bundle under a GIT_DIR naming the host, as from a git alias, leaves the host a work tree.
func TestSelfContainedIgnoresAnInheritedGitDir(t *testing.T) {
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	writeFile(t, agent, "more.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "more")
	bundle, err := exportWith(t, agent, []string{base})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(host, ".git"))
	if err := repo.DropGitEnv(); err != nil {
		t.Fatal(err)
	}
	if out, thin, err := selfContained(context.Background(), bundle, host, 1<<30); err != nil || out == bundle || thin != "" {
		t.Errorf("selfContained = %q, %q, %v; want a completed bundle", out, thin, err)
	}
	if got := gitT(t, host, "config", "core.bare"); got != "false" {
		t.Errorf("the host's core.bare = %s", got)
	}
}

// A SHA-256 host's bundle is completed from it too: the scratch repository takes the host's object format.
func TestSelfContainedCompletesASHA256Bundle(t *testing.T) {
	t.Setenv("GIT_DEFAULT_HASH", "sha256")
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	if len(base) != 64 {
		t.Fatalf("host commit %q is not SHA-256", base)
	}
	writeFile(t, agent, "more.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "more")
	bundle, err := exportWith(t, agent, []string{base})
	if err != nil {
		t.Fatal(err)
	}
	out, thin, err := selfContained(context.Background(), bundle, host, 1<<30)
	if err != nil || out == bundle || thin != "" {
		t.Fatalf("selfContained = %q, %q, %v; want a new bundle with no prerequisite", out, thin, err)
	}
	if n, err := bundlePrerequisites(out); err != nil || n != 0 {
		t.Errorf("the completed bundle names %d prerequisites, %v", n, err)
	}
}

// A file that is no bundle, or whose header line is too long to be one, is refused.
func TestBundlePrerequisitesRefusesWhatIsNoBundle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"text":    "hello\n",
		"v1":      "# v1 git bundle\n",
		"longref": "# v2 git bundle\n-" + strings.Repeat("a", maxBundleHeaderLine+1) + "\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := bundlePrerequisites(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	v3 := filepath.Join(dir, "v3")
	if err := os.WriteFile(v3, []byte("# v3 git bundle\n@object-format=sha256\n-"+strings.Repeat("b", 64)+"\n"+strings.Repeat("c", 64)+" refs/heads/main\n\nPACK"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := bundlePrerequisites(v3); err != nil || n != 1 {
		t.Errorf("v3 header: %d, %v; want 1 prerequisite", n, err)
	}
}

// The archive directory is made when missing. A bundle already there under a workspace's name refuses the archive
// before anything is exported, and discard leaves the directory as it was.
func TestArchiverRefusesToReplaceABundle(t *testing.T) {
	t.Parallel()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "saved", "old")
	a, err := newArchiver(c, dir, "app-1a2b3c")
	if err != nil {
		t.Fatal(err)
	}
	w := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1a2b3c"}}
	if archiveName(w) != "app-1a2b3c.container.bundle" {
		t.Errorf("archiveName = %q", archiveName(w))
	}
	if err := os.WriteFile(filepath.Join(dir, archiveName(w)), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	var r sys.Refusal
	if err := a.add(w, workspace.Idle{Slug: w.Slug}); !errors.As(err, &r) || !strings.Contains(r.What, "already exists") ||
		r.Try != "emu rm --archive '<another dir>' app-1a2b3c" {
		t.Fatalf("add over an existing bundle = %v", err)
	}
	a.discard()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != archiveName(w) {
		t.Errorf("archive directory after discard: %v, %v", entries, err)
	}
}

// emu rm without --force of a workspace whose record names the repository before a history rewrite sends its work to
// --archive, which saves it, not to emu import, which refuses it; the same repository's work still goes to emu import.
func TestRmRemovableSendsAnotherRepoWorkToArchive(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, "a.go")
	c := &config.Config{StateDir: t.TempDir()}
	slug, _ := repo.SlugOf(root)
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	w := workspace.Info{Kind: workspace.KindContainer, Slug: slug, Repo: root.String()}
	work := workspace.WorkState{Commits: 2}
	var r sys.Refusal
	if err := rmRemovable(c, w, work, nil); !errors.As(err, &r) || !strings.HasPrefix(r.Try, "emu import") {
		t.Errorf("same repository: %v; want a refusal sending the work to emu import", err)
	}
	gitT(t, root.String(), "commit", "-q", "--amend", "--allow-empty", "-m", "one, rewritten")
	err := rmRemovable(c, w, work, nil)
	if !errors.As(err, &r) || !strings.Contains(r.Try, "--archive '<dir>'") || !strings.Contains(r.What, "the one now at "+root.String()) {
		t.Errorf("rewritten history: %v; want a refusal naming --archive and the recorded repository", err)
	}
	if err := rmRemovable(c, w, workspace.WorkState{Unknown: "x"}, nil); !errors.As(err, &r) || !strings.Contains(r.Try, "--force") {
		t.Errorf("unmeasured work: %v; want the --force refusal", err)
	}
}

// fakeBackend stands in for a backend in a whole emu rm: it lists ws, runs nothing, and exports by copying bundle into
// the job's bundle, or returns err. Destroy records the workspaces it was asked to remove.
type fakeBackend struct {
	driver.Driver
	kind      workspace.Kind
	ws        []workspace.Info
	bundle    string
	err       error
	jobs      []importer.ExportJob
	destroyed []repo.Slug
}

func (d *fakeBackend) Kind() workspace.Kind { return d.kind }

func (d *fakeBackend) Inventory(context.Context, bool) ([]workspace.Info, []string, error) {
	return d.ws, nil, nil
}

func (d *fakeBackend) Live(context.Context, repo.Slug) ([]string, error) { return nil, nil }

func (d *fakeBackend) Destroy(_ context.Context, idle workspace.Idle, _ driver.Scope) error {
	d.destroyed = append(d.destroyed, idle.Slug)
	return nil
}

func (d *fakeBackend) Export(_ context.Context, _ workspace.Idle, job importer.ExportJob) error {
	d.jobs = append(d.jobs, job)
	if d.err != nil {
		return d.err
	}
	b, err := os.ReadFile(d.bundle)
	if err != nil {
		return err
	}
	return os.WriteFile(job.Bundle(), b, 0o600)
}

// withFree makes the archive directory's volume report free bytes free for the rest of the test.
func withFree(t *testing.T, free sys.Size) {
	t.Helper()
	old := volumeFree
	volumeFree = func(string) (sys.Size, error) { return free, nil }
	t.Cleanup(func() { volumeFree = old })
}

// plenty is a volume with 11 times the free-space floor free: half of it above the floor is 5 floors.
const plenty = 11 * sys.DefaultMinFree

// archiveFixture is an agent clone with a commit its host lacks, exported as the container route does (full, no
// haves) and as the macOS VM store holds it (thin, made against the host's commit).
func archiveFixture(t *testing.T) (host, tip, full, thin string) {
	t.Helper()
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	writeFile(t, agent, "more.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "more")
	full, err := runExport(t, agent)
	if err != nil {
		t.Fatal(err)
	}
	if thin, err = exportWith(t, agent, []string{base}); err != nil {
		t.Fatal(err)
	}
	return host, gitT(t, agent, "rev-parse", "HEAD"), full, thin
}

// Every workspace's bundle lands in the archive directory under its name only once all are made, each read by git
// fetch in an empty repository: the container export as it is, the VM store's completed from the host. A workspace
// with no clone is passed over. A failed export leaves the directory as it was.
func TestArchiverWritesABundlePerWorkspace(t *testing.T) {
	host, tip, full, thin := archiveFixture(t)
	withFree(t, plenty)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	dir := t.TempDir()
	ctr, vm := &fakeBackend{kind: workspace.KindContainer, bundle: full}, &fakeBackend{kind: workspace.KindMacOS, bundle: thin}
	own := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1a2b3c"}, Repo: host}
	stored := workspace.Info{Kind: workspace.KindMacOS, Slug: repo.Slug{S: "app-1a2b3c"}, Repo: host}
	task := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1a2b3c.t-fix-0a1b2c"}, Repo: host}

	a, err := newArchiver(c, dir, "app-1a2b3c")
	if err != nil {
		t.Fatal(err)
	}
	a.reg = driver.Registry{Container: ctr, MacOS: vm}
	for _, w := range []workspace.Info{own, stored} {
		if err := a.add(w, workspace.Idle{Slug: w.Slug}); err != nil {
			t.Fatalf("%s: %v", w, err)
		}
	}
	ctr.err = driver.ErrNoClone
	if err := a.add(task, workspace.Idle{Slug: task.Slug}); err != nil {
		t.Fatalf("a workspace with no clone: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("bundles moved in before commit: %v", entries)
	}
	if notes, err := a.commit(); err != nil || len(notes) != 0 {
		t.Fatalf("commit = %q, %v; want every bundle complete", notes, err)
	}
	a.discard()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 || entries[0].Name() != "app-1a2b3c.container.bundle" || entries[1].Name() != "app-1a2b3c.macos.bundle" {
		t.Fatalf("archive directory holds %v", entries)
	}
	for _, e := range entries {
		if refs := fetchAll(t, filepath.Join(dir, e.Name())); !strings.Contains(refs, tip+" refs/archive/main") {
			t.Errorf("%s: fetched refs %q; want main at %s", e.Name(), refs, tip)
		}
	}
	if j := ctr.jobs[0]; j.Haves != nil || j.Archive != dir || j.Limit != 5*sys.DefaultMinFree || j.Slug != own.Slug || j.Repo != host {
		t.Errorf("container export job %+v; want no haves, the archive directory and half the free space above the floor", j)
	}

	again := t.TempDir()
	b, err := newArchiver(c, again, "app-1a2b3c")
	if err != nil {
		t.Fatal(err)
	}
	ctr.err = errors.New("docker is not running")
	b.reg = driver.Registry{Container: ctr, MacOS: vm}
	if err := b.add(stored, workspace.Idle{Slug: stored.Slug}); err != nil {
		t.Fatal(err)
	}
	if err := b.add(own, workspace.Idle{Slug: own.Slug}); err == nil || !strings.Contains(err.Error(), "nothing was removed") {
		t.Errorf("a failed export: %v", err)
	}
	withFree(t, sys.DefaultMinFree)
	if err := b.add(task, workspace.Idle{Slug: task.Slug}); err == nil || !strings.Contains(err.Error(), "not enough free space") {
		t.Errorf("an archive directory at the floor: %v", err)
	}
	b.discard()
	if entries, _ := os.ReadDir(again); len(entries) != 0 {
		t.Errorf("a failed archive left %v", entries)
	}
}

// A file that appears under a bundle's name between add and commit refuses the commit: it is not replaced, and the
// bundles commit placed before it are taken back, so a retry does not find them in the way.
func TestArchiverCommitTakesBackWhatItPlacedOnFailure(t *testing.T) {
	_, _, full, _ := archiveFixture(t)
	withFree(t, plenty)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	dir := t.TempDir()
	a, err := newArchiver(c, dir, "app-1a2b3c")
	if err != nil {
		t.Fatal(err)
	}
	ctr := &fakeBackend{kind: workspace.KindContainer, bundle: full}
	a.reg = driver.Registry{Container: ctr, MacOS: &fakeBackend{kind: workspace.KindMacOS}}
	first := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1a2b3c"}}
	second := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1a2b3c.t-fix-0a1b2c"}}
	for _, w := range []workspace.Info{first, second} {
		if err := a.add(w, workspace.Idle{Slug: w.Slug}); err != nil {
			t.Fatal(err)
		}
	}
	in := filepath.Join(dir, archiveName(second))
	if err := os.WriteFile(in, []byte("someone else's"), 0o600); err != nil {
		t.Fatal(err)
	}
	var r sys.Refusal
	if _, err := a.commit(); !errors.As(err, &r) || !strings.Contains(r.What, "appeared while archiving") {
		t.Fatalf("commit over a file that appeared = %v", err)
	}
	a.discard()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != archiveName(second) {
		t.Errorf("archive directory after a failed commit: %v; want only the file that appeared", entries)
	}
	if b, _ := os.ReadFile(in); string(b) != "someone else's" {
		t.Errorf("the file that appeared was replaced: %q", b)
	}
}

// removeFixture is a repo with a workspace on each route, listed by stand-in backends that export full and thin, and
// the record emu rm drops with the last workspace.
func removeFixture(t *testing.T, full, thin, recorded string) (*config.Config, repo.Slug, *fakeBackend, *fakeBackend) {
	t.Helper()
	root := commitRepo(t, "a.go")
	slug, _ := repo.SlugOf(root)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := workspace.Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	ctr := &fakeBackend{kind: workspace.KindContainer, bundle: full, ws: []workspace.Info{{Kind: workspace.KindContainer, Slug: slug, Repo: recorded}}}
	vm := &fakeBackend{kind: workspace.KindMacOS, bundle: thin, ws: []workspace.Info{{Kind: workspace.KindMacOS, Slug: slug, Repo: recorded}}}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: ctr, MacOS: vm} }
	t.Cleanup(func() { hostDrivers = old })
	return c, slug, ctr, vm
}

// emu rm --archive removes nothing when an export fails: no workspace is destroyed, the record stays, and the archive
// directory holds nothing, not even the bundle that was made.
func TestRemoveArchiveRemovesNothingWhenAnExportFails(t *testing.T) {
	_, _, full, thin := archiveFixture(t)
	withFree(t, plenty)
	c, slug, ctr, vm := removeFixture(t, full, thin, "")
	vm.err = errors.New("the store is unreadable")
	dir := t.TempDir()
	err := Remove(c, workspace.RmOptions{Target: slug.String(), Force: true, Archive: dir})
	if err == nil || !strings.Contains(err.Error(), "nothing was removed") {
		t.Fatalf("Remove = %v; want the failed export", err)
	}
	if len(ctr.destroyed)+len(vm.destroyed) != 0 {
		t.Errorf("destroyed %v and %v after a failed archive", ctr.destroyed, vm.destroyed)
	}
	if _, have := workspace.LoadRecords(c)[slug]; !have {
		t.Error("the workspace's record was dropped after a failed archive")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a failed archive left %v", entries)
	}
}

// emu rm --archive with a bundle it cannot complete still archives and removes everything, then exits
// ExitArchiveIncomplete.
func TestRemoveArchiveExitsIncompleteForABundleThatNeedsCommits(t *testing.T) {
	_, _, full, thin := archiveFixture(t)
	withFree(t, plenty)
	c, slug, ctr, vm := removeFixture(t, full, thin, "")
	dir := t.TempDir()
	err := Remove(c, workspace.RmOptions{Target: slug.String(), Force: true, Archive: dir})
	var exit sys.ExitError
	if !errors.As(err, &exit) || exit.Code != ExitArchiveIncomplete {
		t.Fatalf("Remove = %v; want exit status %d", err, ExitArchiveIncomplete)
	}
	if len(ctr.destroyed) != 1 || len(vm.destroyed) != 1 {
		t.Errorf("destroyed %v and %v; want both workspaces", ctr.destroyed, vm.destroyed)
	}
	if _, have := workspace.LoadRecords(c)[slug]; have {
		t.Error("the workspace's record outlived the removal")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("archive directory holds %v; want a bundle per workspace", entries)
	}
	if n, err := bundlePrerequisites(filepath.Join(dir, slug.String()+".macos.bundle")); err != nil || n != 1 {
		t.Errorf("the VM bundle names %d prerequisites, %v; want it kept as the store held it", n, err)
	}
}
