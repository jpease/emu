package importer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

func setCaps(t *testing.T, heads, rawLen, entries int) {
	t.Helper()
	oh, ol, oe := maxHeads, maxRawLen, maxRawEntries
	maxHeads, maxRawLen, maxRawEntries = heads, rawLen, entries
	t.Cleanup(func() { maxHeads, maxRawLen, maxRawEntries = oh, ol, oe })
}

// commitFiles commits n new files in one commit.
func commitFiles(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		writeFile(t, dir, fmt.Sprintf("f%03d.txt", i))
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", "files")
}

func TestGitCappedStopsAtTheCap(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	commitFiles(t, agent, 50)
	full, err := repo.GitCapped(t.Context(), agent, 1<<20, "files", "ls-files", "-z")
	if err != nil || !strings.Contains(full, "f049.txt") {
		t.Fatalf("under the cap: %q, %v", full, err)
	}
	out, err := repo.GitCapped(t.Context(), agent, len(full)-1, "files", "ls-files", "-z")
	if !errors.Is(err, repo.ErrOutputCap) || out != "" {
		t.Errorf("over the cap: %q, %v; want empty and ErrOutputCap", out, err)
	}
	if out, err = repo.GitCapped(t.Context(), agent, len(full), "files", "ls-files", "-z"); err != nil || out != full {
		t.Errorf("exactly at the cap: %v, kept %d of %d bytes", err, len(out), len(full))
	}
}

func TestReadBranchRefusesHugeHistory(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rawLen, ents int
	}{
		{"bytes", 1000, 1_000_000},
		{"entries", 128 << 20, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			commitFiles(t, agent, 50)
			setCaps(t, 1000, tc.rawLen, tc.ents)
			useScanner(t, &fakeScanner{missing: true})
			gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
			heads, err := importedHeads(host, "refs/agent/s")
			if err != nil || len(heads) != 1 {
				t.Fatalf("importedHeads = %+v, %v", heads, err)
			}
			_, err = readBranch(host, heads[0], "main", Acceptance{})
			if err == nil {
				t.Fatal("a history over the cap was read")
			}
			t.Log(err)
		})
	}
}

func TestParseHeadsRefusesTooMany(t *testing.T) {
	setCaps(t, 2, 1<<20, 1000)
	sha := strings.Repeat("a", 40)
	if _, err := parseHeads(sha + " refs/heads/a\n" + sha + " refs/heads/b\n"); err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	if _, err := parseHeads(sha + " refs/heads/a\n" + sha + " refs/heads/b\n" + sha + " refs/heads/c\n"); err == nil {
		t.Error("3 heads over a cap of 2 were accepted")
	}
}

func TestImportBundleRefusesTooManyHeadsBeforeFetch(t *testing.T) {
	host, agent := agentClone(t)
	for _, b := range []string{"b1", "b2", "b3"} {
		gitT(t, agent, "branch", b)
	}
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	setCaps(t, 3, 128<<20, 1_000_000)
	if _, err := fetchBundle(host, bundle, "run the import again"); err == nil || !strings.Contains(err.Error(), "more than 3 branches") {
		t.Fatalf("4 branches over a cap of 3: err = %v", err)
	}
	if got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent"); got != "" {
		t.Errorf("refs after a refusal: %q", got)
	}
}

func TestImportBundleFetchesManyBranchesFromStdin(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	for i := range 40 {
		gitT(t, agent, "branch", fmt.Sprintf("topic/b%02d", i))
	}
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	heads, err := fetchBundle(host, bundle, "run the import again")
	if err != nil || len(heads) != 41 {
		t.Fatalf("fetchBundle = %d heads, %v; want 41", len(heads), err)
	}
	for _, h := range heads {
		if !hasObject(host, h.sha) {
			t.Fatalf("object %s of %s not fetched", h.sha, h.branch)
		}
	}
}

// A thin pack makes git fetch copy the host's objects its deltas build on into the pack it keeps, which the import
// budget does not count; a bundle made by git bundle create from a range is thin, one made as emu's export is not.
func TestFetchBundleRefusesThinPack(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	var big strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&big, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(host, "big.txt"), []byte(big.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "big")
	gitT(t, agent, "pull", "-q")
	base := gitT(t, agent, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(agent, "big.txt"), []byte(big.String()+"one more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "commit", "-qam", "tweak")
	dir := t.TempDir()
	thin := filepath.Join(dir, "thin.bundle")
	gitT(t, agent, "bundle", "create", "-q", thin, "main", "^"+base)
	before := gitT(t, host, "count-objects", "-v")
	_, err := fetchBundle(host, thin, "run the import again")
	if err == nil || !strings.Contains(err.Error(), "not self-contained") {
		t.Fatalf("thin bundle: err = %v", err)
	}
	if after := gitT(t, host, "count-objects", "-v"); after != before {
		t.Errorf("objects changed by a refused bundle:\nbefore %s\nafter %s", before, after)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "emu-pack-check-*")); len(left) != 0 {
		t.Errorf("scratch repository left behind: %v", left)
	}

	// The same commits packed as emu's export does, without --thin, import.
	tip := gitT(t, agent, "rev-parse", "HEAD")
	revs := exec.Command("git", "-C", agent, "pack-objects", "--revs", "--stdout")
	revs.Stdin = strings.NewReader(tip + "\n^" + base + "\n")
	packed, err := revs.Output()
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(dir, "full.bundle")
	header := "# v2 git bundle\n-" + base + " base\n" + tip + " refs/heads/main\n\n"
	if err := os.WriteFile(full, append([]byte(header), packed...), 0o644); err != nil {
		t.Fatal(err)
	}
	if heads, err := fetchBundle(host, full, "run the import again"); err != nil || len(heads) != 1 {
		t.Fatalf("self-contained incremental bundle: %v, %v", heads, err)
	}
}

func TestReadObjectSizesBoundsLinesAndLargeCount(t *testing.T) {
	long := strings.Repeat("p", 3*maxObjectLine)
	in := "10 blob short.txt\n" + "20 blob " + long + "\n" + "30 blob after.txt\n"
	n, err := readObjectSizes(strings.NewReader(in))
	if err != nil || n.blobBytes != 60 {
		t.Fatalf("readObjectSizes = %+v, %v; want 60 blob bytes", n, err)
	}
	for _, f := range n.large {
		t.Errorf("unexpected large file %q", f.path)
	}
	setLargeBlob(t, 15)
	n, err = readObjectSizes(strings.NewReader(in))
	if err != nil || len(n.large) != 2 || n.large[0].path != "after.txt" || len(n.large[1].path) > maxObjectLine {
		t.Fatalf("large = %+v, %v; want after.txt and the long path cut to %d bytes", n.large, err, maxObjectLine)
	}
	old := maxLargeFiles
	maxLargeFiles = 1
	t.Cleanup(func() { maxLargeFiles = old })
	if _, err := readObjectSizes(strings.NewReader(in)); !errors.Is(err, errTooManyLarge) {
		t.Errorf("2 large files over a cap of 1: err = %v", err)
	}
}

func TestFetchBundleRefusesHugeVerifyReport(t *testing.T) {
	host, agent := agentClone(t)
	for i := range 20 {
		gitT(t, agent, "branch", fmt.Sprintf("topic/b%02d", i))
	}
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	old := maxVerifyLen
	maxVerifyLen = 100
	t.Cleanup(func() { maxVerifyLen = old })
	if _, err := fetchBundle(host, bundle, "run the import again"); err == nil || !strings.Contains(err.Error(), "too many branches or prerequisites") {
		t.Fatalf("err = %v", err)
	}
}

func TestImportedRefsDropsSubjectsOverTheCap(t *testing.T) {
	host, agent := agentClone(t)
	gitT(t, agent, "commit", "--allow-empty", "-qm", "subject "+strings.Repeat("s", 500))
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
	if got := importedRefs(host, "refs/agent/s", []head{{branch: "feat"}}); !strings.Contains(got, "feat") || !strings.Contains(got, "subject ") {
		t.Fatalf("under the cap: %q", got)
	}
	old := maxHeadListLen
	maxHeadListLen = 100
	t.Cleanup(func() { maxHeadListLen = old })
	if got := importedRefs(host, "refs/agent/s", []head{{branch: "feat"}}); !strings.Contains(got, "feat") || strings.Contains(got, "subject ") {
		t.Errorf("over the cap: %q; want the ref without its subject", got)
	}
}
