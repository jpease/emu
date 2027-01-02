package emu

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// syncSources is a backend that keeps what it is given to seed and sync.
type syncSources struct {
	*sessions
	depth  int
	synced repo.SeedSource
}

func (b *syncSources) Seed(ctx context.Context, idle workspace.Idle, s driver.SeedSpec) (bool, error) {
	b.depth = s.Depth
	return b.sessions.Seed(ctx, idle, s)
}

func (b *syncSources) Sync(_ context.Context, _ workspace.Idle, _ repo.Path, src repo.SeedSource, _ string) error {
	b.synced = src
	return nil
}

// gitOut runs git on dir and returns what it says and how it ended.
func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return string(out), err
}

// deepHost is a host repo of ten commits: v2 tags the second and v9 the ninth, and the first adds old.txt, which the
// third deletes.
func deepHost(t *testing.T) string {
	t.Helper()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	for n := 1; n <= 10; n++ {
		if n == 1 {
			writeFile(t, host, "old.txt")
		}
		if n == 3 {
			gitT(t, host, "rm", "-q", "old.txt")
		}
		commitBody(t, host, "f.txt", "version "+strconv.Itoa(n)+"\n")
		if n == 2 || n == 9 {
			gitT(t, host, "tag", "-a", "-m", "tag", "v"+strconv.Itoa(n))
		}
	}
	return host
}

func cutSource(t *testing.T, host string, depth int, since string) repo.SeedSource {
	t.Helper()
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	return src.WithDepth(depth, since)
}

// git clone cannot make a clone of a cut bundle, and drops --depth for one: the reason the seed fetches with a
// .git/shallow of its own. A git that learns either fails this test.
func TestGitClonesNoCutBundle(t *testing.T) {
	t.Parallel()
	host, dir := deepHost(t), t.TempDir()
	for name, src := range map[string]repo.SeedSource{"cut": cutSource(t, host, 3, ""), "full": cutSource(t, host, 0, "")} {
		if err := repo.MakeBundle(context.Background(), host, src, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := gitOut(dir, "clone", "-q", "-b", "main", "cut", "c1"); err == nil {
		t.Errorf("git clone took a cut bundle:\n%s", out)
	}
	if out, err := gitOut(dir, "clone", "-q", "--depth", "1", "-b", "main", "full", "c2"); err == nil {
		if n := gitT(t, filepath.Join(dir, "c2"), "rev-list", "--count", "HEAD"); n != "10" {
			t.Errorf("git clone --depth of a bundle gave %s commits:\n%s", n, out)
		}
	}
}

// With a depth the clone holds that many commits and no object of the history before them, for a branch, a detached HEAD
// and a depth beyond the history. The work of a session on it imports, with the host's haves and without.
func TestSeedDepth(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	host := deepHost(t)
	old := gitT(t, host, "rev-parse", "HEAD~9:old.txt")
	for _, tc := range []struct {
		name   string
		depth  int
		detach bool
		haves  bool
		want   string
	}{
		{"a branch", 3, false, true, "3"},
		{"no haves", 3, false, false, "3"},
		{"one commit", 1, false, true, "1"},
		{"a detached HEAD", 3, true, true, "3"},
		{"deeper than the history", 50, false, true, "10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.detach {
				gitT(t, host, "checkout", "-q", "--detach")
				defer gitT(t, host, "checkout", "-q", "main")
			}
			clone := seedClone(t, host, cutSource(t, host, tc.depth, ""))
			if n := gitT(t, clone, "rev-list", "--count", "HEAD"); n != tc.want {
				t.Errorf("%s commits, want %s", n, tc.want)
			}
			gitT(t, clone, "fsck")
			if _, err := gitOut(clone, "cat-file", "-e", old); (err == nil) != (tc.want == "10") {
				t.Errorf("the deleted file is in the clone: %v", err == nil)
			}
			if tags := gitT(t, clone, "tag"); tc.depth == 3 && tags != "v9" {
				t.Errorf("tags = %q, want the one in the history", tags)
			}
			if st := gitT(t, clone, "status", "--porcelain"); st != "" || gitT(t, clone, "remote") != "" {
				t.Errorf("status %q", st)
			}
			slug := repo.Slug{S: "s"}
			if st := statusOfClone(t, host, clone, slug); st != (workspace.WorkState{}) {
				t.Errorf("a new clone holds %+v", st)
			}
			work := commitBody(t, clone, "work.txt", "work\n")
			var haves []string
			if tc.haves {
				var err error
				if _, haves, err = workspace.ReadHostView(context.Background(), workspace.GitOn(host), slug, nil, ""); err != nil {
					t.Fatal(err)
				}
			}
			bundle, err := exportWith(t, clone, haves)
			if err != nil {
				t.Fatal(err)
			}
			if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
				t.Fatalf("import: %v", err)
			}
			got := gitT(t, host, "for-each-ref", "--format=%(objectname)", "refs/agent/s/")
			if !strings.Contains(got, work) || gitT(t, host, "rev-list", "--count", work) != "11" {
				t.Errorf("imported %q, want %s on the host's ten commits", got, work)
			}
			gitT(t, host, "update-ref", "-d", "refs/agent/s/"+map[bool]string{false: "main", true: "emu-detached-head"}[tc.detach])
		})
	}
}

// A sync of a cut clone brings the commits made since the last one, however many, joined to the clone's history and
// without the history it lacks: also a branch that left the trunk before the cut. Without a known last commit the
// synced branch is cut at the depth. A clone with all of its history stays so.
func TestSyncOfACutClone(t *testing.T) {
	t.Parallel()
	host := deepHost(t)
	seeded := gitT(t, host, "rev-parse", "HEAD")
	old := gitT(t, host, "rev-parse", "HEAD~9:old.txt")
	cut, full := cutSource(t, host, 3, ""), cutSource(t, host, 0, "")
	clones := map[string]string{"cut": seedClone(t, host, cut), "unknown": seedClone(t, host, cut), "full": seedClone(t, host, full), "same": seedClone(t, host, cut)}
	if out, err := runSync(t, host, clones["same"], cut.WithDepth(3, seeded)); err != nil {
		t.Fatalf("a sync with nothing new: %v\n%s", err, out)
	}
	gitT(t, host, "checkout", "-q", "-b", "side", "HEAD~6")
	commitBody(t, host, "side.txt", "side\n")
	commitBody(t, host, "side.txt", "side again\n")
	gitT(t, host, "checkout", "-q", "main")
	gitT(t, host, "merge", "-q", "--no-edit", "side", "-X", "ours")
	for n := range 5 {
		commitBody(t, host, "more.txt", strconv.Itoa(n)+"\n")
	}
	head := gitT(t, host, "rev-parse", "HEAD")
	for name, since := range map[string]string{"cut": seeded, "unknown": "", "full": seeded} {
		clone := clones[name]
		if out, err := runSync(t, host, clone, cutSource(t, host, 3, since)); err != nil {
			t.Fatalf("%s: sync: %v\n%s", name, err, out)
		}
		if got := gitT(t, clone, "rev-parse", "refs/host/main"); got != head {
			t.Errorf("%s: refs/host/main = %s", name, got)
		}
		gitT(t, clone, "fsck")
		has := func(rev string) bool { _, err := gitOut(clone, "cat-file", "-e", rev); return err == nil }
		if has(old) != (name == "full") {
			t.Errorf("%s: the deleted file is in the clone: %v", name, has(old))
		}
		switch name {
		case "cut":
			gitT(t, clone, "merge", "-q", "--ff-only", "refs/host/main")
			if n := gitT(t, clone, "rev-list", "--count", "HEAD"); n != "11" { // three, a merge, the two side commits and five
				t.Errorf("%s commits after the merge, want 11", n)
			}
			if st := statusOfCloneAt(t, host, clone, repo.Slug{S: "s"}, head); st != (workspace.WorkState{}) {
				t.Errorf("after the merge: %+v", st)
			}
		case "unknown":
			if n := gitT(t, clone, "rev-list", "--count", "refs/host/main"); n != "3" {
				t.Errorf("%s synced commits, want 3", n)
			}
		case "full":
			if gitT(t, clone, "rev-parse", "--is-shallow-repository") != "false" {
				t.Error("the sync cut a full clone")
			}
		}
	}
}

// An archive of a cut clone is completed from the host's repo, so it is read anywhere.
func TestArchiveOfACutClone(t *testing.T) {
	t.Parallel()
	host := deepHost(t)
	clone := seedClone(t, host, cutSource(t, host, 3, ""))
	commitBody(t, clone, "work.txt", "work\n")
	bundle, err := runExport(t, clone)
	if err != nil {
		t.Fatal(err)
	}
	out, thin, err := selfContained(context.Background(), bundle, host, plenty)
	if err != nil || thin != "" {
		t.Fatalf("%q, %v", thin, err)
	}
	dir := t.TempDir()
	gitT(t, dir, "clone", "-q", "-b", "main", out, "c")
	if n := gitT(t, filepath.Join(dir, "c"), "rev-list", "--count", "HEAD"); n != "11" {
		t.Errorf("the archive holds %s commits, want 11", n)
	}
}

// Uncommitted changes, a base and submodules go into a cut clone as into a full one.
func TestSeedDepthWithTheRest(t *testing.T) {
	t.Parallel()
	s := newSubHost(t)
	for n := range 4 {
		commitBody(t, s.host, "f.txt", strconv.Itoa(n)+"\n")
	}
	gitT(t, s.host, "branch", "trunk")
	if err := os.WriteFile(filepath.Join(s.host, "f.txt"), []byte("owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	src, err := cutSource(t, s.host, 2, "").WithBase(ctx, s.host, &repo.BranchName{Name: "trunk"})
	if err != nil {
		t.Fatal(err)
	}
	src, _, err = src.WithUncommitted(ctx, s.host, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, s.host, src)
	// The base is HEAD's parent here, so it is cut where HEAD's history is.
	if got := gitT(t, clone, "rev-list", "--count", "HEAD") + gitT(t, clone, "rev-list", "--count", "origin/trunk"); got != "21" {
		t.Errorf("commits of HEAD and the base = %q, want 2 and 1", got)
	}
	if got := readText(t, filepath.Join(clone, "f.txt")) + readText(t, filepath.Join(clone, "vendor", "lib", "lib.txt")); got != "owner\ntwo\n" {
		t.Errorf("files = %q", got)
	}
	if n := gitT(t, filepath.Join(clone, "vendor", "lib"), "rev-list", "--count", "HEAD"); n != "2" {
		t.Errorf("the submodule has %s commits, want its whole history", n)
	}
}

// The base gets history of its own where the branch does not hold it, and never lengthens the branch: behind the
// branch, ahead of it, or beside it.
func TestSeedDepthOfTheBase(t *testing.T) {
	t.Parallel()
	host := deepHost(t)
	gitT(t, host, "branch", "behind", "HEAD~5")
	gitT(t, host, "branch", "middle", "HEAD~2")
	gitT(t, host, "checkout", "-q", "-b", "beside", "HEAD~4")
	for n := range 4 {
		commitBody(t, host, "beside.txt", strconv.Itoa(n)+"\n")
	}
	for _, tc := range []struct{ branch, base, head, baseCount string }{
		{"main", "behind", "3", "3"}, {"middle", "main", "3", "5"}, {"main", "beside", "3", "3"}, {"main", "middle", "3", "1"},
	} {
		src, err := repo.ResolveSeedSource(context.Background(), host, &repo.BranchName{Name: tc.branch})
		if err != nil {
			t.Fatal(err)
		}
		if src, err = src.WithBase(context.Background(), host, &repo.BranchName{Name: tc.base}); err != nil {
			t.Fatal(err)
		}
		clone := seedClone(t, host, src.WithDepth(3, ""))
		gitT(t, clone, "fsck")
		if head, base := gitT(t, clone, "rev-list", "--count", "HEAD"), gitT(t, clone, "rev-list", "--count", "origin/"+tc.base); head != tc.head || base != tc.baseCount {
			t.Errorf("%s with base %s: %s and %s commits, want %s and %s", tc.branch, tc.base, head, base, tc.head, tc.baseCount)
		}
	}
}

// emu sync gives the backend the policy's depth and the commit the clone was last at.
func TestSyncPassesTheDepth(t *testing.T) {
	r := newTwoWorkspaces(t)
	b := &syncSources{sessions: r.b}
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	if err := os.WriteFile(filepath.Join(r.c.ConfigDir, "policy.toml"), []byte("[repo."+strconv.Quote(r.host)+"]\nseed_depth = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.run(t); err != nil {
		t.Fatal(err)
	}
	seeded := gitT(t, r.host, "rev-parse", "HEAD")
	if b.depth != 2 {
		t.Errorf("the seed's depth is %d, want 2", b.depth)
	}
	gitT(t, r.host, "commit", "-q", "--allow-empty", "-m", "more")
	if err := Sync(r.c, repo.SyncOptions{RepoArg: r.host}); err != nil {
		t.Fatal(err)
	}
	want, err := repo.ResolveSeedSource(context.Background(), r.host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.synced.WithCheck(nil) != want.WithDepth(2, seeded) {
		t.Errorf("synced %+v, want a depth of 2 since %s", b.synced, seeded)
	}
}

// shallowOf is a shallow clone of host with its last three commits, and the branch main checked out.
func shallowOf(t *testing.T, host string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	gitT(t, t.TempDir(), "clone", "-q", "--depth", "3", "file://"+host, dir)
	return dir
}

// A host repo that is itself shallow is seeded with the history it has, in full, cut further and with its uncommitted
// changes. The session's work imports into it and is verified, and a sync brings what the host got since: commits made
// on it, and history a deepening added.
func TestShallowHostRepo(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	upstream := deepHost(t)
	host := shallowOf(t, upstream)
	// A cut on a branch that is not seeded says nothing about this seed.
	gitT(t, upstream, "branch", "side", "HEAD~6")
	gitT(t, host, "fetch", "-q", "--depth", "1", "file://"+upstream, "side:refs/heads/other")
	if n := gitT(t, seedClone(t, host, cutSource(t, host, 2, "")), "rev-list", "--count", "HEAD"); n != "2" {
		t.Errorf("a depth of 2 gave %s commits", n)
	}
	src := cutSource(t, host, 0, "")
	clone := seedClone(t, host, src)
	gitT(t, clone, "fsck")
	if n, tags := gitT(t, clone, "rev-list", "--count", "HEAD"), gitT(t, clone, "tag"); n != "3" || tags != gitT(t, host, "tag", "--merged") {
		t.Errorf("%s commits and tags %q, want the host's 3 and its own", n, tags)
	}
	if err := os.WriteFile(filepath.Join(host, "f.txt"), []byte("owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty, _, err := src.WithUncommitted(context.Background(), host, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(seedClone(t, host, dirty), "f.txt")); got != "owner\n" {
		t.Errorf("the uncommitted file is %q", got)
	}
	gitT(t, host, "checkout", "-q", "f.txt")

	slug := repo.Slug{S: "s"}
	if st := statusOfClone(t, host, clone, slug); st != (workspace.WorkState{}) {
		t.Errorf("a new clone holds %+v", st)
	}
	work := commitBody(t, clone, "work.txt", "work\n")
	_, haves, err := workspace.ReadHostView(context.Background(), workspace.GitOn(host), slug, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := exportWith(t, clone, haves)
	if err != nil {
		t.Fatal(err)
	}
	if err := importer.ImportBundle(host, slug, bundle, importer.Acceptance{}, importer.Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := gitT(t, host, "rev-parse", "refs/agent/s/main"); got != work || gitT(t, host, "rev-list", "--count", got) != "4" {
		t.Errorf("imported %s, want %s on the host's three commits", got, work)
	}

	head := commitBody(t, host, "host.txt", "host\n")
	if out, err := runSync(t, host, clone, src); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if got := gitT(t, clone, "rev-parse", "refs/host/main"); got != head {
		t.Errorf("refs/host/main = %s, want %s", got, head)
	}
	gitT(t, clone, "merge", "-q", "--no-edit", "refs/host/main")
	gitT(t, host, "fetch", "-q", "--unshallow", "file://"+upstream)
	commitBody(t, host, "host.txt", "more\n")
	if out, err := runSync(t, host, clone, src); err != nil {
		t.Fatalf("sync after the host got its whole history: %v\n%s", err, out)
	}
	gitT(t, clone, "merge", "-q", "--no-edit", "refs/host/main")
	gitT(t, clone, "fsck")
}

// A depth's sync from a shallow host stops where the host's history does.
func TestSyncOfADepthFromAShallowHost(t *testing.T) {
	t.Parallel()
	host := shallowOf(t, deepHost(t))
	seeded := gitT(t, host, "rev-parse", "HEAD")
	clone := seedClone(t, host, cutSource(t, host, 2, ""))
	head := commitBody(t, host, "host.txt", "host\n")
	for _, since := range []string{seeded, ""} {
		if out, err := runSync(t, host, clone, cutSource(t, host, 5, since)); err != nil {
			t.Fatalf("since %q: %v\n%s", since, err, out)
		}
		if got := gitT(t, clone, "rev-parse", "refs/host/main"); got != head {
			t.Errorf("since %q: refs/host/main = %s, want %s", since, got, head)
		}
		gitT(t, clone, "fsck")
	}
}
