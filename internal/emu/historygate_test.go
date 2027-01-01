package emu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// grepHistory has the history scan find LEAK in the change of each commit, naming line 1, unless *failure says why it
// cannot.
func grepHistory(t *testing.T, failure *string) {
	t.Helper()
	old := scanHistory
	t.Cleanup(func() { scanHistory = old })
	scanHistory = func(_ context.Context, _ *config.Config, _ repo.Slug, h repo.SeedHistory) importer.HistoryScan {
		s := importer.HistoryScan{Failure: *failure, Submodules: map[string]string{}}
		for _, p := range h.Parts {
			for _, c := range p.Commits {
				for file := range strings.FieldsSeq(gitT(t, h.GitDir, "log", "--no-walk", "--root", "--format=", "--name-only", "-GLEAK", "--diff-filter=AM", c)) {
					s.Findings = append(s.Findings, importer.SecretFinding{Rule: "fake-rule", File: file, Commit: c, Line: 1, NoAck: c == h.WorkCommit})
					s.Submodules[c] = p.Submodule
				}
			}
		}
		return s
	}
}

// repoPolicy makes keys the whole table of the repo at host, and the whole policy.
func repoPolicy(t *testing.T, c *config.Config, host, keys string) {
	t.Helper()
	text := "[repo." + strconv.Quote(host) + "]\n" + keys
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A secret committed and deleted again refuses a start and makes no clone. The line the refusal prints lets it start;
// so does a depth that leaves the commit out. A scan that fails refuses whatever is acknowledged.
func TestRunRefusesASecretInTheHistory(t *testing.T) {
	b := newRealClones(t)
	failure := ""
	grepHistory(t, &failure)
	host, own := b.r.host, b.r.own
	leak := commitBody(t, host, "leak.txt", "LEAK\n")
	gitT(t, host, "rm", "-q", "leak.txt")
	gitT(t, host, "commit", "-qm", "remove it")
	entry := strconv.Quote(leak + ":leak.txt:fake-rule:1")
	refused := func(what string, want ...string) {
		t.Helper()
		err := b.r.run(t)
		if err == nil {
			t.Fatalf("%s: the run started", what)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: no %q in\n%v", what, w, err)
			}
		}
		if b.clones[own] != "" || len(b.ran) != 0 {
			t.Errorf("%s: a clone was made or a session ran", what)
		}
	}

	refused("a secret", "leak.txt:1  fake-rule  commit "+leak[:12], entry+",", "rotate")
	failure = "gitleaks timed out"
	repoPolicy(t, b.r.c, host, "acknowledged_secrets = ["+entry+"]\n")
	refused("a failed scan", "cannot scan", failure)
	failure = ""
	if err := b.r.run(t); err != nil || b.clones[own] == "" {
		t.Fatalf("acknowledged: %v", err)
	}
	// The clone has the history: a later session gets nothing, and is not refused for it.
	repoPolicy(t, b.r.c, host, "")
	if err := b.r.run(t); err != nil {
		t.Errorf("resumed: %v", err)
	}
	if err := b.r.run(t, "--fresh", "--force"); err == nil || b.clones[own] == "" {
		t.Errorf("--fresh: %v; want a refusal that keeps the workspace", err)
	}
	repoPolicy(t, b.r.c, host, "seed_depth = 1\n")
	if err := b.r.run(t, "--fresh", "--force"); err != nil {
		t.Errorf("a depth without the commit: %v", err)
	}
}

// A secret in uncommitted changes refuses, with no line to acknowledge it.
func TestRunRefusesAnUncommittedSecret(t *testing.T) {
	b := newRealClones(t)
	failure := ""
	grepHistory(t, &failure)
	if err := os.WriteFile(filepath.Join(b.r.host, "f.txt"), []byte("LEAK\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := b.r.run(t, "--uncommitted")
	if err == nil || !strings.Contains(err.Error(), "f.txt:1  fake-rule  uncommitted changes") ||
		!strings.Contains(err.Error(), "commit the change and acknowledge") || strings.Contains(err.Error(), ":fake-rule:1\"") {
		t.Errorf("err = %v", err)
	}
	if err := b.r.run(t); err != nil {
		t.Errorf("without the changes: %v", err)
	}
}

// A secret in a submodule's history refuses, naming the submodule.
func TestHistoryCheckNamesTheSubmodule(t *testing.T) {
	failure := ""
	grepHistory(t, &failure)
	lib := t.TempDir()
	gitT(t, lib, "init", "-q", "-b", "main")
	commitBody(t, lib, "lib.txt", "LEAK\n")
	commitBody(t, lib, "lib.txt", "clean\n")
	host, _ := agentClone(t)
	gitT(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "vendor/lib")
	gitT(t, host, "commit", "-qm", "add the submodule")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	root := repo.Path{Root: host}
	err := driver.CheckSeed(context.Background(), c, driver.SeedSpec{Root: root, Check: historyCheck(c, root)})
	if err == nil || !strings.Contains(err.Error(), "submodule vendor/lib: lib.txt:1  fake-rule") {
		t.Errorf("err = %v", err)
	}
}

// A key in a commit that only a cut brings refuses: the first commit of a merged branch, deleted again by the next one,
// and the tree at the cut of a shallow submodule.
func TestHistoryCheckSeesWhatACutBrings(t *testing.T) {
	failure := ""
	grepHistory(t, &failure)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	refused := func(what, host string, src repo.SeedSource, want string) {
		t.Helper()
		bundle := filepath.Join(t.TempDir(), "b")
		err := repo.MakeBundle(context.Background(), host, src.WithCheck(historyCheck(c, repo.Path{Root: host})), bundle)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", what, err, want)
		}
		if _, err := os.Stat(bundle); !os.IsNotExist(err) {
			t.Errorf("%s: a bundle was made: %v", what, err)
		}
	}

	host, _ := agentClone(t)
	gitT(t, host, "checkout", "-q", "-b", "work")
	synced := commitBody(t, host, "work.txt", "work\n")
	gitT(t, host, "checkout", "-q", "main")
	leak := commitBody(t, host, "key.txt", "LEAK\n")
	gitT(t, host, "rm", "-q", "key.txt")
	gitT(t, host, "commit", "-qm", "remove it")
	gitT(t, host, "checkout", "-q", "work")
	gitT(t, host, "merge", "-q", "--no-edit", "main")
	refused("a merged branch", host, cutSource(t, host, 3, synced), "key.txt:1  fake-rule  commit "+leak[:12])

	lib := t.TempDir()
	gitT(t, lib, "init", "-q", "-b", "main")
	commitBody(t, lib, "key.txt", "LEAK\n")
	commitBody(t, lib, "lib.txt", "lib\n")
	host, _ = agentClone(t)
	gitT(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--depth", "1", "file://"+lib, "vendor/lib")
	gitT(t, host, "commit", "-qm", "add the submodule")
	refused("a shallow submodule", host, cutSource(t, host, 0, ""), "submodule vendor/lib: key.txt:1  fake-rule")
}

// A base whose depth reaches behind the commit the branch is cut at makes a whole clone without what lies behind it.
func TestSeedWithoutACutBehindAnother(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	behind := commitBody(t, host, "key.txt", "LEAK\n")
	gitT(t, host, "rm", "-q", "key.txt")
	gitT(t, host, "commit", "-qm", "remove it")
	gitT(t, host, "checkout", "-q", "-b", "trunk")
	commitBody(t, host, "trunk.txt", "trunk\n")
	gitT(t, host, "checkout", "-q", "main")
	commitBody(t, host, "a.txt", "a\n")
	commitBody(t, host, "b.txt", "b\n")
	src, err := cutSource(t, host, 3, "").WithBase(context.Background(), host, &repo.BranchName{Name: "trunk"})
	if err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	gitT(t, clone, "fsck")
	if head, base := gitT(t, clone, "rev-list", "--count", "HEAD"), gitT(t, clone, "rev-list", "--count", "origin/trunk"); head != "3" || base != "2" {
		t.Errorf("%s and %s commits, want 3 and 2", head, base)
	}
	if _, err := gitOut(clone, "cat-file", "-e", behind); err == nil {
		t.Error("the commit behind the cut is in the clone")
	}
}

// bundleSyncs is a backend whose sync makes the bundle and sends it nowhere.
type bundleSyncs struct {
	*sessions
	t    *testing.T
	sent int
}

func (b *bundleSyncs) Sync(ctx context.Context, _ workspace.Idle, root repo.Path, src repo.SeedSource, _ string) error {
	err := repo.MakeBundle(ctx, root.String(), src, filepath.Join(b.t.TempDir(), "sync.bundle"))
	if err == nil {
		b.sent++
	}
	return err
}

// emu sync and a task's reset refuse a secret in what they would send, and send it once it is acknowledged in the
// table of the task's repo.
func TestSyncAndResetRefuseASecret(t *testing.T) {
	r := newTwoWorkspaces(t)
	b := &bundleSyncs{sessions: r.b, t: t}
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	failure := ""
	grepHistory(t, &failure)
	if err := r.run(t); err != nil {
		t.Fatal(err)
	}
	name, err := repo.ParseTaskName("fix")
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := workspace.OpenTask(r.c, repo.Path{Root: r.host}, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	leak := commitBody(t, r.host, "leak.txt", "LEAK\n")
	both := map[string]func() error{
		"sync":  func() error { return Sync(r.c, repo.SyncOptions{RepoArg: r.host}) },
		"reset": func() error { _, err := ResetTask(r.c, task, repo.BranchName{Name: "main"}); return err },
	}
	for what, f := range both {
		if err := f(); err == nil || !strings.Contains(err.Error(), "leak.txt:1") {
			t.Errorf("%s: %v", what, err)
		}
	}
	if b.sent != 0 {
		t.Errorf("%d bundles were sent", b.sent)
	}
	repoPolicy(t, r.c, r.host, "acknowledged_secrets = ["+strconv.Quote(leak+":leak.txt:fake-rule:1")+"]\n")
	for what, f := range both {
		if err := f(); err != nil {
			t.Errorf("%s, acknowledged: %v", what, err)
		}
	}
	if b.sent != 2 {
		t.Errorf("%d bundles were sent, want 2", b.sent)
	}
}

// The list of findings is capped; the lines to paste are not, so that one paste clears the refusal.
func TestHistoryRefusalPrintsEveryEntry(t *testing.T) {
	t.Parallel()
	var open []importer.SecretFinding
	for n := 1; n <= maxFindingLines+5; n++ {
		open = append(open, importer.SecretFinding{Rule: "r", File: "f", Commit: strings.Repeat("a", 40), Line: n})
	}
	got := historyRefusal(open, nil, "")
	if !strings.Contains(got, "  and 5 more\n") || strings.Contains(got, fmt.Sprintf("  f:%d  r", len(open))) {
		t.Errorf("the list is not capped:\n%s", got)
	}
	for _, f := range open {
		if !strings.Contains(got, f.AcknowledgeEntry()+",") {
			t.Errorf("no line for %s", f)
		}
	}
	if strings.Contains(got, "cannot be acknowledged") {
		t.Errorf("says one cannot be acknowledged:\n%s", got)
	}
}

// Without gitleaks the start goes on, and one note says that nothing was scanned.
func TestHistoryCheckWithoutGitleaks(t *testing.T) {
	old := scanHistory
	t.Cleanup(func() { scanHistory = old })
	scanHistory = func(context.Context, *config.Config, repo.Slug, repo.SeedHistory) importer.HistoryScan {
		return importer.HistoryScan{Skipped: true}
	}
	check := historyCheck(&config.Config{ConfigDir: t.TempDir()}, hostRepo(t, "README.md"))
	said := captureStderr(t, func() {
		for range 2 {
			if err := check(context.Background(), repo.SeedHistory{}); err != nil {
				t.Error(err)
			}
		}
	})
	if strings.Count(said, "gitleaks is not installed") != 1 {
		t.Errorf("said %q, want one note", said)
	}
}
