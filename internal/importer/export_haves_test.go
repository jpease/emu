package importer

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// hostHaves are the haves emu import gives the export (workspace.ReadHostView), here with no recorded host head.
func hostHaves(t *testing.T, host string) []string {
	t.Helper()
	_, hv, err := workspace.ReadHostView(t.Context(), workspace.GitOn(host), repo.Slug{S: "s"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return hv
}

// exportHaves runs the export with the host's haves, as emu import does.
func exportHaves(t *testing.T, host, agent string) string {
	t.Helper()
	bundle, err := exportWith(t, agent, hostHaves(t, host))
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	return bundle
}

// bundleHeader is what the bundle's header lists: its prerequisites, and its branches by name.
func bundleHeader(t *testing.T, bundle string) (prereqs []string, heads map[string]string) {
	t.Helper()
	b, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	header, _, ok := bytes.Cut(b, []byte("\n\n"))
	if !ok {
		t.Fatalf("bundle header has no end: %q", b)
	}
	heads = map[string]string{}
	for _, l := range strings.Split(string(header), "\n")[1:] {
		if p, ok := strings.CutPrefix(l, "-"); ok {
			prereqs = append(prereqs, p)
			continue
		}
		sha, ref, _ := strings.Cut(l, " ")
		heads[strings.TrimPrefix(ref, "refs/heads/")] = sha
	}
	return prereqs, heads
}

// packedCommits counts the commits in the bundle's pack, indexed in an empty repository, which fails for a thin pack:
// one whose deltas need objects from outside it.
func packedCommits(t *testing.T, bundle string) int {
	t.Helper()
	b, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	_, pack, _ := bytes.Cut(b, []byte("\n\n"))
	dir := t.TempDir()
	gitT(t, dir, "init", "-q")
	cmd := exec.Command("git", "-C", dir, "index-pack", "--stdin")
	cmd.Stdin = bytes.NewReader(pack)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("index-pack: %v\n%s", err, out)
	}
	n := 0
	for _, typ := range strings.Fields(gitT(t, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype)")) {
		if typ == "commit" {
			n++
		}
	}
	return n
}

// objectKiB is the space the repo's objects take, loose and packed, as git count-objects -v reports it.
func objectKiB(t *testing.T, repo string) int {
	t.Helper()
	n := 0
	for _, l := range strings.Split(gitT(t, repo, "count-objects", "-v"), "\n") {
		if k, v, _ := strings.Cut(l, ": "); k == "size" || k == "size-pack" {
			kib, err := strconv.Atoi(v)
			if err != nil {
				t.Fatalf("count-objects: %q", l)
			}
			n += kib
		}
	}
	return n
}

func importInto(t *testing.T, host, bundle string, a Acceptance) (string, error) {
	t.Helper()
	var err error
	out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, a, Verification{}) })
	return out, err
}

func mustImport(t *testing.T, host, bundle string) {
	t.Helper()
	if out, err := importInto(t, host, bundle, Acceptance{}); err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
}

func agentRefs(t *testing.T, host string) string {
	t.Helper()
	return gitT(t, host, "for-each-ref", "--format=%(refname) %(objectname)", "refs/agent/")
}

// With the host's haves the bundle holds only the agent's new commit, however much history the repo has, and the host's
// objects grow by about the bundle's size. Without haves (a first import with none) it holds the whole history and
// still imports.
func TestIncrementalExportPacksOnlyNewCommits(t *testing.T) {
	host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	gitT(t, host, "init", "-q", "-b", "main")
	rnd := rand.NewChaCha8([32]byte{})
	for i := range 8 { // 2 MiB of history that does not compress
		data := make([]byte, 256<<10)
		_, _ = rnd.Read(data)
		if err := os.WriteFile(filepath.Join(host, "data"+strconv.Itoa(i)+".bin"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, host, "add", "-A")
		gitT(t, host, "commit", "-qm", "data "+strconv.Itoa(i))
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := os.CopyFS(other, os.DirFS(host)); err != nil {
		t.Fatal(err)
	}
	gitT(t, host, "clone", "-q", host, agent)
	commitFile(t, agent, "notes.txt", "one line\n")
	tip := gitT(t, agent, "rev-parse", "HEAD")

	inc := exportHaves(t, host, agent)
	full, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export without haves: %v", err)
	}
	incSize, fullSize := fileSize(t, inc), fileSize(t, full)
	if incSize > 16<<10 || fullSize < 2<<20 {
		t.Errorf("bundle %d bytes with haves, %d without; want under 16 KiB and over 2 MiB", incSize, fullSize)
	}
	if prereqs, heads := bundleHeader(t, inc); !slices.Equal(prereqs, []string{gitT(t, host, "rev-parse", "HEAD")}) ||
		!maps.Equal(heads, map[string]string{"main": tip}) {
		t.Errorf("prerequisites %q, branches %v; want the host's HEAD and main at %s", prereqs, heads, tip)
	}
	if n := packedCommits(t, inc); n != 1 {
		t.Errorf("bundle packs %d commits, want the one new commit", n)
	}

	before := objectKiB(t, host)
	mustImport(t, host, inc)
	if grew := objectKiB(t, host) - before; grew > int(incSize>>10)+4 {
		t.Errorf("host objects grew %d KiB for a %d-byte bundle", grew, incSize)
	}
	if got := gitT(t, host, "rev-parse", "refs/agent/s/main"); got != tip {
		t.Errorf("imported main %s, want %s", got, tip)
	}

	before = objectKiB(t, other)
	mustImport(t, other, full)
	if grew := objectKiB(t, other) - before; grew < 2<<10 {
		t.Errorf("a full bundle grew the host by %d KiB, want the history's 2 MiB", grew)
	}
	if got := agentRefs(t, other); got != agentRefs(t, host) {
		t.Errorf("full import wrote %q, incremental %q", got, agentRefs(t, host))
	}
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// A branch whose tip the host already holds is still in the bundle, without objects, so import keeps its ref; one the
// session deleted is absent, so import prunes it. With nothing new at all the bundle lists every branch over an empty
// pack.
func TestIncrementalExportListsEveryBranch(t *testing.T) {
	host, agent := agentClone(t)
	for _, b := range []string{"feat", "gone"} {
		gitT(t, agent, "checkout", "-q", "-b", b, "main")
		commitFile(t, agent, b+".txt", b+"\n")
	}
	gitT(t, agent, "checkout", "-q", "main")
	commitFile(t, agent, "main.txt", "one\n")
	mustImport(t, host, exportHaves(t, host, agent))
	feat, oldMain := gitT(t, host, "rev-parse", "refs/agent/s/feat"), gitT(t, host, "rev-parse", "refs/agent/s/main")

	gitT(t, agent, "branch", "-q", "-D", "gone")
	commitFile(t, agent, "main.txt", "two\n")
	tip := gitT(t, agent, "rev-parse", "HEAD")
	bundle := exportHaves(t, host, agent)
	if prereqs, heads := bundleHeader(t, bundle); !slices.Equal(prereqs, []string{oldMain}) ||
		!maps.Equal(heads, map[string]string{"main": tip, "feat": feat}) {
		t.Errorf("prerequisites %q, branches %v; want %s, and main and feat", prereqs, heads, oldMain)
	}
	if n := packedCommits(t, bundle); n != 1 {
		t.Errorf("bundle packs %d commits, want 1", n)
	}
	mustImport(t, host, bundle)
	want := "refs/agent/s/feat " + feat + "\nrefs/agent/s/main " + tip
	if got := agentRefs(t, host); got != want {
		t.Errorf("refs after import:\n%s\nwant\n%s", got, want)
	}

	bundle = exportHaves(t, host, agent)
	if prereqs, heads := bundleHeader(t, bundle); len(prereqs) != 0 || !maps.Equal(heads, map[string]string{"main": tip, "feat": feat}) {
		t.Errorf("nothing new: prerequisites %q, branches %v", prereqs, heads)
	}
	if n := packedCommits(t, bundle); n != 0 {
		t.Errorf("nothing new: bundle packs %d commits", n)
	}
	mustImport(t, host, bundle)
	if got := agentRefs(t, host); got != want {
		t.Errorf("refs after an import of nothing new:\n%s\nwant\n%s", got, want)
	}
}

// The stash, tag and detached-HEAD transient branches export with haves as without, and once imported they are listed
// again by a later export, without objects, so import keeps them.
func TestIncrementalExportTransientBranches(t *testing.T) {
	host, agent := agentClone(t)
	writeFile(t, agent, "stashed.txt")
	gitT(t, agent, "add", "stashed.txt")
	gitT(t, agent, "stash", "push", "-q", "-m", "wip")
	gitT(t, agent, "checkout", "-q", "--detach")
	commitFile(t, agent, "tagged.txt", "tagged\n")
	gitT(t, agent, "tag", "-a", "-m", "release", "keep")
	gitT(t, agent, "checkout", "-q", "main")
	gitT(t, agent, "checkout", "-q", "--detach")
	commitFile(t, agent, "detached.txt", "detached\n")
	want := map[string]string{
		"main":         gitT(t, agent, "rev-parse", "main"),
		"emu-stash/0":  gitT(t, agent, "rev-parse", "refs/stash"),
		"emu-tag/keep": gitT(t, agent, "rev-parse", "keep^{commit}"),
		DetachedBranch: gitT(t, agent, "rev-parse", "HEAD"),
	}

	for i, wantCommits := range []int{4, 0} { // the stash is its own commit and its index's; then nothing is new
		bundle := exportHaves(t, host, agent)
		if _, heads := bundleHeader(t, bundle); !maps.Equal(heads, want) {
			t.Errorf("export %d: branches %v, want %v", i, heads, want)
		}
		if n := packedCommits(t, bundle); n != wantCommits {
			t.Errorf("export %d: bundle packs %d commits, want %d", i, n, wantCommits)
		}
		if got := gitT(t, agent, "for-each-ref", "--format=%(refname)", "refs/heads/"); got != "refs/heads/main" {
			t.Errorf("export %d: transient branches left behind: %q", i, got)
		}
		mustImport(t, host, bundle)
		for b, sha := range want {
			if got := gitT(t, host, "rev-parse", "refs/agent/s/"+b); got != sha {
				t.Errorf("export %d: imported %s %s, want %s", i, b, got, sha)
			}
		}
	}
}

// After emu sync the session's branch builds on the host's new commits, which the bundle leaves out. A fresh workspace
// lacks the commits earlier imports brought in: the haves naming them are dropped, and the bundle matches the one
// a full export would list.
func TestIncrementalExportAfterSyncAndFresh(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "one.txt", "one\n")
	mustImport(t, host, exportHaves(t, host, agent))
	for i := range 3 {
		commitFile(t, host, "host.txt", strconv.Itoa(i)+"\n")
	}
	hostMain := gitT(t, host, "rev-parse", "main")

	gitT(t, agent, "fetch", "-q", "--no-tags", host, "+refs/heads/main:refs/host/main") // as wsscript.SyncScript does
	gitT(t, agent, "rebase", "-q", "refs/host/main")
	commitFile(t, agent, "two.txt", "two\n")
	tip := gitT(t, agent, "rev-parse", "HEAD")
	bundle := exportHaves(t, host, agent)
	if prereqs, heads := bundleHeader(t, bundle); !slices.Equal(prereqs, []string{hostMain}) || !maps.Equal(heads, map[string]string{"main": tip}) {
		t.Errorf("after sync: prerequisites %q, branches %v; want the host's main and main at %s", prereqs, heads, tip)
	}
	if n := packedCommits(t, bundle); n != 2 {
		t.Errorf("after sync: bundle packs %d commits, want the 2 rebased and new ones", n)
	}
	mustImport(t, host, bundle)

	fresh := filepath.Join(t.TempDir(), "fresh")
	gitT(t, host, "clone", "-q", host, fresh)
	gitT(t, fresh, "checkout", "-q", "-b", "other")
	commitFile(t, fresh, "other.txt", "other\n")
	bundle = exportHaves(t, host, fresh)
	full, err := runExport(t, fresh)
	if err != nil {
		t.Fatalf("full export: %v", err)
	}
	_, heads := bundleHeader(t, bundle)
	if _, fullHeads := bundleHeader(t, full); !maps.Equal(heads, fullHeads) {
		t.Errorf("fresh: branches %v, a full export lists %v", heads, fullHeads)
	}
	if n := packedCommits(t, bundle); n != 1 {
		t.Errorf("fresh: bundle packs %d commits, want 1", n)
	}
	mustImport(t, host, bundle)
	want := "refs/agent/s/main " + hostMain + "\nrefs/agent/s/other " + heads["other"]
	if got := agentRefs(t, host); got != want {
		t.Errorf("fresh: refs\n%s\nwant\n%s", got, want)
	}
}

// forgeBundle writes a bundle as a session could: the header lines given, and a pack of exactly objs from repo.
func forgeBundle(t *testing.T, repo string, header []string, objs ...string) string {
	t.Helper()
	pack := exec.Command("git", "-C", repo, "pack-objects", "--stdout", "-q")
	var list strings.Builder
	for _, o := range objs {
		list.WriteString(o + "\n")
	}
	pack.Stdin = strings.NewReader(list.String())
	packed, err := pack.Output()
	if err != nil {
		t.Fatalf("pack-objects: %v", err)
	}
	bundle := filepath.Join(t.TempDir(), "forged.bundle")
	if err := os.WriteFile(bundle, append([]byte("# v2 git bundle\n"+strings.Join(header, "\n")+"\n\n"), packed...), 0o600); err != nil {
		t.Fatal(err)
	}
	return bundle
}

// A session cannot make the host skip commits through prerequisites: one the host lacks is refused by git bundle verify
// before anything is fetched, and one it holds with the commits after it left out fails the fetch. Either way no ref
// moves and no object is kept.
func TestPrerequisitesSkipNoCommits(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "a.txt", "a\n")
	mustImport(t, host, exportHaves(t, host, agent))
	imported := gitT(t, agent, "rev-parse", "HEAD")
	commitFile(t, agent, "b.txt", "b\n")
	claimed := gitT(t, agent, "rev-parse", "HEAD")
	commitFile(t, agent, "c.txt", "c\n")
	tip := gitT(t, agent, "rev-parse", "HEAD")
	lying, err := exportWith(t, agent, []string{claimed}) // the session says the host holds b
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if prereqs, _ := bundleHeader(t, lying); !slices.Equal(prereqs, []string{claimed}) {
		t.Fatalf("prerequisites %q, want %s", prereqs, claimed)
	}

	for _, tc := range []struct{ name, bundle, want string }{
		{"prerequisite the host lacks", lying, "failed verification"},
		{"commits left out", forgeBundle(t, agent, []string{"-" + imported, tip + " refs/heads/main"}, tip), "fetch from bundle failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs, objects := gitT(t, host, "for-each-ref"), gitT(t, host, "count-objects", "-v")
			out, err := importInto(t, host, tc.bundle, Acceptance{Accept: Overrides{Risky: true, Secrets: true}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("import err = %v, want %q\n%s", err, tc.want, out)
			}
			if got := gitT(t, host, "for-each-ref"); got != refs {
				t.Errorf("refs moved:\n%s\nwas\n%s", got, refs)
			}
			if got := gitT(t, host, "count-objects", "-v"); got != objects || hasObject(host, tip) {
				t.Errorf("objects kept:\n%s\nwas\n%s", got, objects)
			}
			if left, _ := filepath.Glob(filepath.Join(host, ".git", "objects", "emu-quarantine-*")); len(left) != 0 {
				t.Errorf("quarantine left: %q", left)
			}
		})
	}
}

// A bundle built on a host commit the session was never given, named as a prerequisite, is assessed from where the
// branch leaves the host's HEAD: that commit's changes are reviewed like the session's own, and block the import here.
func TestImportReviewsHostCommitsABundleBuildsOn(t *testing.T) {
	host, agent := agentClone(t)
	gitT(t, host, "checkout", "-q", "-b", "private")
	commitFile(t, host, ".claude/settings.json", "{}\n")
	private := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "checkout", "-q", "main")

	body := "tree " + gitT(t, agent, "rev-parse", "HEAD^{tree}") + "\nparent " + private +
		"\nauthor a <a@x> 1700000000 +0000\ncommitter a <a@x> 1700000000 +0000\n\nbuilt on a host commit\n"
	hash := exec.Command("git", "-C", agent, "hash-object", "-t", "commit", "-w", "--stdin")
	hash.Stdin = strings.NewReader(body)
	sha, err := hash.Output()
	if err != nil {
		t.Fatalf("hash-object: %v", err)
	}
	forged := strings.TrimSpace(string(sha))
	bundle := forgeBundle(t, agent, []string{"-" + private, forged + " refs/heads/main"}, forged)

	out, err := importInto(t, host, bundle, Acceptance{})
	if err == nil || !strings.Contains(out, ".claude/settings.json") {
		t.Errorf("import err = %v, want the host commit's agent config flagged and blocking\n%s", err, out)
	}
	if got := agentRefs(t, host); got != "" {
		t.Errorf("refs written: %q", got)
	}
}

// The bundle's branch list is checked as before: branches listed without objects count towards maxHeads and are
// fetched by refspecs on stdin, and a name that is no branch name refuses a bundle that has prerequisites too.
func TestIncrementalBundleKeepsHeadChecks(t *testing.T) {
	host, agent := agentClone(t)
	for i := range 40 {
		gitT(t, agent, "branch", fmt.Sprintf("topic/b%02d", i))
	}
	bundle := exportHaves(t, host, agent)
	if n := packedCommits(t, bundle); n != 0 {
		t.Fatalf("bundle packs %d commits, want none", n)
	}
	if heads, err := fetchBundle(host, bundle, "run the import again"); err != nil || len(heads) != 41 {
		t.Fatalf("fetchBundle = %d heads, %v; want 41", len(heads), err)
	}
	base := gitT(t, host, "rev-parse", "HEAD")
	forged := forgeBundle(t, agent, []string{"-" + base, base + " refs/heads/x:refs/heads/main"})
	if _, err := fetchBundle(host, forged, "run the import again"); err == nil || !strings.Contains(err.Error(), "unexpected bundle head") {
		t.Errorf("a refspec as a branch name: err = %v", err)
	}
	setCaps(t, 3, 128<<20, 1_000_000)
	if _, err := fetchBundle(host, bundle, "run the import again"); err == nil || !strings.Contains(err.Error(), "more than 3 branches") {
		t.Errorf("41 branches over a cap of 3: err = %v", err)
	}
	if got := agentRefs(t, host); got != "" {
		t.Errorf("refs after the refusals: %q", got)
	}
}

// What import scans does not depend on the bundle's shape: from where the branch leaves the host's HEAD, so with
// a commit an earlier import brought in as the prerequisite, the reports of a full and an incremental import agree,
// a hidden character a later commit removed and a large file included.
func TestIncrementalImportScansTheSameCommits(t *testing.T) {
	setLargeBlob(t, 1000)
	scans := map[string]string{} // the commits each secret scan read (its git log range)
	host, agent := agentClone(t)
	commitFile(t, agent, "a.txt", "a\n")
	mustImport(t, host, exportHaves(t, host, agent))
	other := filepath.Join(t.TempDir(), "other")
	if err := os.CopyFS(other, os.DirFS(host)); err != nil {
		t.Fatal(err)
	}
	commitFile(t, agent, "bidi.txt", "a\u202eb\n")
	gitT(t, agent, "rm", "-q", "bidi.txt")
	gitT(t, agent, "commit", "-qm", "remove bidi.txt")
	commitFile(t, agent, "big.bin", strings.Repeat("x", 5000))
	inc := exportHaves(t, host, agent)
	if prereqs, _ := bundleHeader(t, inc); !slices.Equal(prereqs, []string{gitT(t, host, "rev-parse", "refs/agent/s/main")}) {
		t.Errorf("prerequisites %q, want the imported main", prereqs)
	}
	full, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("full export: %v", err)
	}

	reports := map[string]string{}
	for name, imp := range map[string]struct{ host, bundle string }{"incremental": {host, inc}, "full": {other, full}} {
		f := &fakeScanner{out: "[]"}
		useScanner(t, f)
		if out, err := importInto(t, imp.host, imp.bundle, Acceptance{}); err != nil {
			t.Fatalf("%s import: %v\n%s", name, err, out)
		}
		scans[name] = f.args[0][slices.Index(f.args[0], "--log-opts")+1]
		heads, err := importedHeads(imp.host, "refs/agent/s")
		if err != nil || len(heads) != 1 {
			t.Fatalf("%s: importedHeads = %+v, %v", name, heads, err)
		}
		r, err := readBranch(imp.host, heads[0], "main", Acceptance{})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.hidden) == 0 || len(r.large) == 0 || strings.TrimSpace(r.count) != "4" {
			t.Errorf("%s: hidden %v, large %v, count %q; want bidi.txt, big.bin and 4 commits", name, r.hidden, r.large, r.count)
		}
		reports[name] = r.String()
	}
	if reports["incremental"] != reports["full"] {
		t.Errorf("reports differ:\nincremental\n%s\nfull\n%s", reports["incremental"], reports["full"])
	}
	if scans["incremental"] != scans["full"] {
		t.Errorf("secret scans read %q and %q", scans["incremental"], scans["full"])
	}
}
