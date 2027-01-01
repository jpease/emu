package importer

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func commitBlob(t *testing.T, agent, name string, size int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(agent, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, name), []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "add "+name)
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	return bundle
}

func hasObject(host, sha string) bool {
	return exec.Command("git", "-C", host, "cat-file", "-e", sha).Run() == nil
}

func setLargeBlob(t *testing.T, n int64) {
	old := largeBlobBytes
	largeBlobBytes = n
	t.Cleanup(func() { largeBlobBytes = old })
}

func TestImportListsLargeFiles(t *testing.T) {
	setLargeBlob(t, 1000)
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, "data/big.bin", 5000)
	var err error
	out := captureStdout(t, func() {
		err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{})
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !strings.Contains(out, "LARGE FILES") || !strings.Contains(out, "data/big.bin") {
		t.Errorf("report does not list the large file:\n%s", out)
	}
}

func TestImportRefusesFileOverHiddenScanLimit(t *testing.T) {
	setLargeBlob(t, 1000)
	old := hiddenScanMaxBytes
	hiddenScanMaxBytes = 4000
	t.Cleanup(func() { hiddenScanMaxBytes = old })
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, "core.718", 5000)
	err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Accept: Overrides{Risky: true, Secrets: true}}, Verification{})
	if err == nil {
		t.Fatal("import of a file over the hidden-character scan limit succeeded")
	}
	for _, want := range []string{"core.718", "5000 bytes", ".gitignore", "hidden characters"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "cannot scan the added lines") {
		t.Errorf("err = %v, still the unnamed message", err)
	}
}

func TestImportRefusesOverCeilingAndKeepsNothing(t *testing.T) {
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, "big.bin", 5000)
	tip := gitT(t, agent, "rev-parse", "HEAD")
	err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Accept: Overrides{Risky: true, Secrets: true}, MaxNewBytes: 1000}, Verification{})
	var ref sys.Refusal
	if !errors.As(err, &ref) || ref.Try != "" || !strings.Contains(err.Error(), "inflate to") || strings.Contains(err.Error(), "try:") {
		t.Fatalf("import over the ceiling: err = %v, want a refusal naming the size and no command", err)
	}
	if hasObject(host, tip) {
		t.Error("a refused import left its objects in the repository")
	}
	if got := gitT(t, host, "for-each-ref", "refs/agent/"); got != "" {
		t.Errorf("refused import wrote refs: %q", got)
	}
}

// A blocked import keeps nothing in the object store, but the review command its refusal names still shows the
// branch: the objects wait in the quarantine until swept.
func TestBlockedImportKeepsQuarantineForReview(t *testing.T) {
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, ".claude/settings.json", 50)
	tip := gitT(t, agent, "rev-parse", "HEAD")
	err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{})
	var ref sys.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("agent config import: err = %v, want a refusal", err)
	}
	if hasObject(host, tip) {
		t.Error("a blocked import put its objects in the repository")
	}
	if os.Getenv("GIT_OBJECT_DIRECTORY") != "" {
		t.Error("GIT_OBJECT_DIRECTORY still set after the import")
	}
	out, cerr := exec.Command("/bin/sh", "-c", ref.Try).CombinedOutput()
	if cerr != nil || !strings.Contains(string(out), ".claude/settings.json") {
		t.Errorf("the refusal's command %q: %v\n%s", ref.Try, cerr, out)
	}
}

func TestOverCeilingImportDiscardsQuarantine(t *testing.T) {
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, "big.bin", 5000)
	_ = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{MaxNewBytes: 1000}, Verification{})
	if left, _ := filepath.Glob(filepath.Join(host, ".git", "objects", "emu-quarantine-*")); len(left) > 0 {
		t.Errorf("quarantine left behind: %v", left)
	}
}

func TestSweepQuarantinesKeepsFreshOnes(t *testing.T) {
	t.Parallel()
	objects := t.TempDir()
	oldDir, freshDir := filepath.Join(objects, "emu-quarantine-old"), filepath.Join(objects, "emu-quarantine-new")
	for _, d := range []string{oldDir, freshDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldDir, past, past); err != nil {
		t.Fatal(err)
	}
	sweepQuarantines(objects, time.Now().Add(-staleQuarantine))
	if _, err := os.Stat(oldDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale quarantine survived: %v", err)
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Errorf("fresh quarantine removed: %v", err)
	}
}

func TestAcceptedImportKeepsObjects(t *testing.T) {
	host, agent := agentClone(t)
	bundle := commitBlob(t, agent, "notes.txt", 50)
	tip := gitT(t, agent, "rev-parse", "HEAD")
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatal(err)
	}
	if !hasObject(host, tip) {
		t.Error("an accepted import lost its objects")
	}
	gitT(t, host, "fsck", "--no-dangling")
}

// A git that never answers is killed after GitTimeout in every host-side path, with a message that says so. The message
// is the same when the limit is over before git starts, as on a host too loaded to start it in time (#412).
func TestHungGitTimesOut(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := repo.GitTimeout
	t.Cleanup(func() { repo.GitTimeout = old })
	host := t.TempDir()
	for _, limit := range []time.Duration{200 * time.Millisecond, time.Nanosecond} {
		t.Run(limit.String(), func(t *testing.T) {
			repo.GitTimeout = limit
			start := time.Now()
			_, hiddenErr := scanHidden(host, "HEAD", nil)
			_, sizeErr := sizeObjects(host, "HEAD")
			_, outErr := reviewOutput(host, "log")
			for name, err := range map[string]error{"scanHidden": hiddenErr, "sizeObjects": sizeErr, "reviewOutput": outErr,
				"packSeed": packSeed(host, t.TempDir(), []string{"HEAD"})} {
				if err == nil || !strings.Contains(err.Error(), "timed out") {
					t.Errorf("%s on a hung git: err = %v, want a timeout", name, err)
				}
			}
			if time.Since(start) > 10*time.Second {
				t.Errorf("hung git took %s to stop", time.Since(start))
			}
		})
	}
}

func TestStreamDiffSanitizesAcrossChunks(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	in := strings.Repeat("é", 70000) + "\x1b[31m\u202e" // chunks of 64 KiB cut a two-byte rune
	if err := SanitizeStream(&b, sys.Fence{}, strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("é", 70000) + "[31m<U+202E>"; b.String() != want {
		t.Errorf("SanitizeStream differs from Sanitize (len %d vs %d)", b.Len(), len(want))
	}
}

func TestRevertedTextBounded(t *testing.T) {
	t.Parallel()
	var ts []touched
	for i := 0; i < maxRevertedPaths+5; i++ {
		cs := make([]string, maxPathCommits+3)
		for j := range cs {
			cs[j] = strings.Repeat("a", 40)
		}
		ts = append(ts, touched{path: "p", commits: cs})
	}
	got := revertedText("/r", "a..b", ts)
	if !strings.Contains(got, "and 3 more") || !strings.Contains(got, "and 5 more paths") {
		t.Errorf("reverted section is not bounded:\n%s", got)
	}
	if n := strings.Count(got, "git -C '/r' log -p") + strings.Count(got, "git -C /r log -p"); n != maxRevertedPaths {
		t.Errorf("reverted section names %d paths, want %d", n, maxRevertedPaths)
	}
}

// reviewText is writeReview for the branch main as a string.
func reviewText(repo string, h head, a Acceptance) (string, error) {
	var b strings.Builder
	err := writeReview(&b, repo, h, "main", a, ownScope)
	return b.String(), err
}

// Once the large-blob cap is hit the outcome is decided: sizeObjects stops both git commands instead of reading
// the rest of cat-file's output. The stand-in cat-file never stops printing large blobs.
func TestSizeObjectsStopsAtLargeCap(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*cat-file*) exec yes '999 blob big.bin' ;;\n*) exec sleep 30 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setLargeBlob(t, 10)
	old := maxLargeFiles
	maxLargeFiles = 3
	t.Cleanup(func() { maxLargeFiles = old })
	start := time.Now()
	_, err := sizeObjects(t.TempDir(), "HEAD")
	if !errors.Is(err, errTooManyLarge) {
		t.Fatalf("err = %v, want errTooManyLarge", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("sizeObjects took %s to stop", time.Since(start))
	}
}
