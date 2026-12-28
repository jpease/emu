package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// initRepo makes dir a git repo whose single root commit carries msg, so different msgs are different repos.
func initRepo(t *testing.T, dir, msg string) repo.Path {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		// No background maintenance: its detached run writes .git/objects/maintenance.lock at an arbitrary moment,
		// which TestTasksLeaveTheHostRepoAlone would read as a file a task put in the host repo.
		{"config", "maintenance.auto", "false"},
		{"-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", msg},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo.Path{Root: dir}
}

func TestAdmitRefusesAnotherRepoAtTheSamePath(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Errorf("same repo refused: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	b := initRepo(t, dir, "repo B")
	err := Admit(context.Background(), c, slug, b, false, true)
	if err == nil || !strings.Contains(err.Error(), "was seeded from "+dir) || !strings.Contains(err.Error(), "emu rm "+slug.String()) {
		t.Fatalf("different repo at the same path: %v", err)
	}
	if err := CheckRecorded(c, slug, b); err == nil {
		t.Error("rm by path of a different repo was allowed")
	}
	if err := Admit(context.Background(), c, slug, b, false, false); err == nil {
		t.Error("sync of a different repo was allowed")
	}
	// --fresh is let through, but the record stays A's until Replace, so a --fresh that is declined or fails changes
	// nothing.
	if err := Admit(context.Background(), c, slug, b, true, true); err != nil {
		t.Fatalf("--fresh refused: %v", err)
	}
	if err := Admit(context.Background(), c, slug, b, false, true); err == nil {
		t.Error("the record took B's identity before --fresh discarded A's workspace")
	}
	if err := Replace(c, slug, b); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, b, false, true); err != nil {
		t.Errorf("after --fresh the new repo is refused: %v", err)
	}
}

// --fresh over another repository's workspace discards its HOME too: OtherRepo names the old repository, and Replace
// takes the new identity and forgets the HOME's use, the outbox's filed record and the tool-config manifest, which
// all described that HOME. The same repository, and a fork of it (it shares the root commits), are not another one.
func TestReplaceStartsTheRecordOverForAnotherRepo(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if other, err := OtherRepo(c, slug, a); err != nil || other != "" {
		t.Fatalf("no record: %q, %v", other, err)
	}
	if err := Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := NoteHomeUse(c, slug, proxy.NetLLM, true, true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{OutboxRecordPath(c, slug), HomeManifestPath(c, slug)} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fork := filepath.Join(t.TempDir(), "fork")
	for _, args := range [][]string{{"clone", "-q", dir, fork}, {"-C", fork, "commit", "-q", "--allow-empty", "-m", "fork work"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for name, root := range map[string]repo.Path{"the same repo": a, "a fork": {Root: fork}} {
		if other, err := OtherRepo(c, slug, root); err != nil || other != "" {
			t.Errorf("%s: OtherRepo = %q, %v; want none", name, other, err)
		}
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	b := initRepo(t, dir, "repo B")
	if other, err := OtherRepo(c, slug, b); err != nil || other != dir {
		t.Fatalf("another repo at the path: OtherRepo = %q, %v; want %q", other, err, dir)
	}
	if err := Replace(c, slug, b); err != nil {
		t.Fatal(err)
	}
	if other, err := OtherRepo(c, slug, b); err != nil || other != "" {
		t.Errorf("after Replace: OtherRepo = %q, %v; want none", other, err)
	}
	roots, err := repo.RootCommits(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := LoadRecords(c)[slug]; r.Roots != roots || r.Home != (HomeUse{}) || r.LastUsed.Before(time.Now().Add(-time.Hour)) {
		t.Errorf("record after Replace: %+v; want B's roots %q, no HOME use, a current date", r, roots)
	}
	for _, p := range []string{OutboxRecordPath(c, slug), HomeManifestPath(c, slug)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived Replace: %v", p, err)
		}
	}
}

// A shallow clone's cut-off commits pass for root commits. Admitting one would record them as the repository's
// identity, and the deepened clone would then be refused as a different repository.
func TestAdmitRefusesAShallowCloneAndRecordsNothing(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	full := t.TempDir() + "/full"
	initRepo(t, full, "repo A")
	dir := t.TempDir() + "/app"
	for _, args := range [][]string{
		{"-C", full, "-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", "second"},
		{"clone", "-q", "--depth", "1", "file://" + full, dir},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	shallow, slug := repo.Path{Root: dir}, repo.SlugFor(dir)
	for name, fresh := range map[string]bool{"emu run": false, "emu run --fresh": true} {
		err := Admit(context.Background(), c, slug, shallow, fresh, true)
		if err == nil || !strings.Contains(err.Error(), "is a shallow clone") || !strings.Contains(err.Error(), "fetch --unshallow") {
			t.Fatalf("%s of a shallow clone: %v", name, err)
		}
	}
	if r, have := LoadRecords(c)[slug]; have {
		t.Fatalf("a refused shallow clone left a record: %+v", r)
	}
	if out, err := exec.Command("git", "-C", dir, "fetch", "-q", "--unshallow").CombinedOutput(); err != nil {
		t.Fatalf("git fetch --unshallow: %v\n%s", err, out)
	}
	if err := Admit(context.Background(), c, slug, shallow, false, true); err != nil {
		t.Fatalf("the deepened clone is refused: %v", err)
	}
	want, err := repo.RootCommits(context.Background(), full)
	if err != nil {
		t.Fatal(err)
	}
	if got := LoadRecords(c)[slug].Roots; got != want {
		t.Errorf("the deepened clone's recorded roots = %q, want the full repo's %q", got, want)
	}
}

func TestAdmitAdoptsALegacyRecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := writeRecord(c, slug, wsRecord{Repo: a.String(), LastUsed: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, a, false, false); err != nil {
		t.Fatal(err)
	}
	want, err := repo.RootCommits(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := LoadRecords(c)[slug].Roots; got != want {
		t.Errorf("adopted roots = %q, want %q", got, want)
	}
}

func TestHostHeadSurvivesAdmitAndNeedsARecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	root := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if _, have := LoadRecords(c)[slug]; have {
		t.Fatal("a record before any use")
	}
	if err := SetHostHead(c, slug, KindMacOS, "abc"); err != nil {
		t.Fatal(err)
	}
	if _, have := LoadRecords(c)[slug]; have {
		t.Fatal("SetHostHead made a record")
	}
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	if err := SetHostHead(c, slug, KindMacOS, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	if head := HostHead(c, slug, KindMacOS); head != "abc" || HostHead(c, slug, KindLinuxVM) != "" {
		t.Errorf("after another Admit: %q, or the other route has it too", head)
	}
}

// emu import checks identity without note and records use only after its export finds the workspace, so a repo
// with no workspace gets no record from the check.
func TestAdmitWithoutNoteLeavesNoRecordForAMissingWorkspace(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, a, false, false); err != nil {
		t.Fatal(err)
	}
	if _, have := LoadRecords(c)[slug]; have {
		t.Error("a check without note created a record for a repo with no workspace")
	}
}
