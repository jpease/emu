package importer

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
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

// The pack's one delta expands to twice the allocation limit, far more than the bundle's own size.
func TestFetchBundleRefusesAnOversizedDelta(t *testing.T) {
	old := maxGitAlloc
	maxGitAlloc = 4 * sys.MiB
	t.Cleanup(func() { maxGitAlloc = old })
	host := filepath.Join(t.TempDir(), "host")
	gitT(t, filepath.Dir(host), "init", "-q", "--object-format=sha1", host)
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	writeDeltaBundle(t, bundle, 128)
	before := gitT(t, host, "count-objects", "-v")
	if _, err := fetchBundle(host, bundle, "run the import again"); err == nil {
		t.Fatal("a delta over the allocation limit was unpacked")
	}
	if after := gitT(t, host, "count-objects", "-v"); after != before {
		t.Errorf("objects changed by a refused bundle:\nbefore %s\nafter %s", before, after)
	}
	// The same bundle within the limit imports.
	maxGitAlloc = 16 * sys.MiB
	if heads, err := fetchBundle(host, bundle, "run the import again"); err != nil || len(heads) != 1 {
		t.Fatalf("within the limit: %v, %v", heads, err)
	}
}

// writeDeltaBundle writes a sha1 bundle of one commit whose file is a delta: a 64 KiB blob repeated copies times.
func writeDeltaBundle(t *testing.T, path string, copies int) {
	t.Helper()
	oid := func(typ string, data []byte) []byte {
		h := sha1.New()
		_, _ = fmt.Fprintf(h, "%s %d\x00", typ, len(data))
		h.Write(data)
		return h.Sum(nil)
	}
	const (
		commitObj, treeObj, blobObj, refDelta = 1, 2, 3, 7
	)
	var pack bytes.Buffer
	pack.WriteString("PACK\x00\x00\x00\x02\x00\x00\x00\x04")
	add := func(typ byte, size int, base, data []byte) {
		b := typ<<4 | byte(size&15)
		for size >>= 4; size > 0; size >>= 7 {
			pack.WriteByte(b | 0x80)
			b = byte(size & 0x7f)
		}
		pack.WriteByte(b)
		pack.Write(base)
		z := zlib.NewWriter(&pack)
		_, _ = z.Write(data)
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
	}
	base := bytes.Repeat([]byte("emu\n"), 16<<10)
	result := bytes.Repeat(base, copies)
	// A delta is the base's size, the result's, then instructions; 0x80 alone copies 64 KiB from the base's start.
	delta := binary.AppendUvarint(binary.AppendUvarint(nil, uint64(len(base))), uint64(len(result)))
	delta = append(delta, bytes.Repeat([]byte{0x80}, copies)...)
	var tree []byte
	tree = append(append(tree, "100644 base\x00"...), oid("blob", base)...)
	tree = append(append(tree, "100644 big\x00"...), oid("blob", result)...)
	commit := fmt.Appendf(nil, "tree %x\nauthor a <a@b> 0 +0000\ncommitter a <a@b> 0 +0000\n\nbig\n", oid("tree", tree))
	add(blobObj, len(base), nil, base)
	add(refDelta, len(delta), oid("blob", base), delta)
	add(treeObj, len(tree), nil, tree)
	add(commitObj, len(commit), nil, commit)
	sum := sha1.Sum(pack.Bytes())
	header := fmt.Sprintf("# v2 git bundle\n%x refs/heads/big\n\n", oid("commit", commit))
	if err := os.WriteFile(path, slices.Concat([]byte(header), pack.Bytes(), sum[:]), 0o644); err != nil {
		t.Fatal(err)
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
