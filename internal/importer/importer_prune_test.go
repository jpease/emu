package importer

import (
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

func TestStaleRefs(t *testing.T) {
	t.Parallel()
	heads := []head{{branch: "main"}, {branch: "feat/a"}}
	existing := []string{"refs/agent/s/feat", "refs/agent/s/feat/a", "refs/agent/s/main"}
	if got, want := staleRefs(existing, "refs/agent/s", heads), []string{"refs/agent/s/feat"}; !reflect.DeepEqual(got, want) {
		t.Errorf("staleRefs = %q, want %q", got, want)
	}
	if got := staleRefs(nil, "refs/agent/s", heads); got != nil {
		t.Errorf("staleRefs(nil) = %q, want nil", got)
	}
}

// A renamed branch must not leave its old ref behind: refs/agent/<slug>/feat blocks refs/agent/<slug>/feat/a,
// and the deleted name would keep showing as commits ahead.
func TestImportBundlePrunesRenamedBranch(t *testing.T) {
	host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	gitT(t, host, "init", "-q", "-b", "main")
	writeFile(t, host, "README.md")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "base")
	gitT(t, host, "clone", "-q", host, agent)
	gitT(t, agent, "checkout", "-q", "-b", "feat")
	writeFile(t, agent, "one.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "one")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("first import: %v", err)
	}

	gitT(t, agent, "branch", "-m", "feat", "feat/a")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("second import after rename: %v", err)
	}
	got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent/s/")
	if want := "refs/agent/s/feat/a\nrefs/agent/s/main"; got != want {
		t.Errorf("refs under refs/agent/s/ = %q, want %q", got, want)
	}
}

// A failing update must not leave the namespace pruned: the stale ref is deleted in the same transaction.
func TestWriteRefsFailureKeepsImportedRefs(t *testing.T) {
	t.Parallel()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	writeFile(t, host, "README.md")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "base")
	sha := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "update-ref", "refs/agent/s/old", sha)
	gitT(t, host, "update-ref", "refs/agent/s/keep", sha)
	// A leftover lock makes the update of refs/agent/s/new fail.
	writeFile(t, host, ".git/refs/agent/s/new.lock")

	err := writeRefs(host, "refs/agent/s", []head{{branch: "keep", sha: sha}, {branch: "new", sha: sha}}, Source{})
	if err == nil {
		t.Fatal("writeRefs succeeded despite a locked ref")
	}
	got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent/s/")
	if want := "refs/agent/s/keep\nrefs/agent/s/old"; got != want {
		t.Errorf("refs after failed write = %q, want %q", got, want)
	}
}

func TestCaseCollision(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		heads []head
		want  bool
	}{
		{"distinct", []head{{branch: "main"}, {branch: "fix"}}, false},
		{"same case dir", []head{{branch: "feat"}, {branch: "feat2/a"}}, false},
		{"equal fold", []head{{branch: "Fix"}, {branch: "fix"}}, true},
		{"file and dir", []head{{branch: "Fix"}, {branch: "fix/a"}}, true},
		{"nested dirs", []head{{branch: "a/Fix"}, {branch: "A/fix"}}, true},
	} {
		err := caseCollision(tc.heads)
		if (err != nil) != tc.want {
			t.Errorf("%s: err = %v, want collision %v", tc.name, err, tc.want)
		}
	}
	err := caseCollision([]head{{branch: "Fix"}, {branch: "fix"}})
	if err == nil || !strings.Contains(err.Error(), `"Fix"`) || !strings.Contains(err.Error(), `"fix"`) {
		t.Errorf("refusal %v does not name both branches", err)
	}
}

// On a case-insensitive repo the import is refused before any ref is touched.
func TestImportBundleRefusesCaseCollision(t *testing.T) {
	host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	gitT(t, host, "init", "-q", "-b", "main")
	writeFile(t, host, "README.md")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "base")
	// The reftable backend stores names in a file, so it can hold Fix and fix on a case-insensitive volume.
	if out, err := exec.Command("git", "init", "-q", "--ref-format=reftable", "-b", "Fix", agent).CombinedOutput(); err != nil {
		t.Skipf("git cannot make a reftable repo: %s", out)
	}
	gitT(t, agent, "fetch", "-q", host, "main")
	gitT(t, agent, "checkout", "-q", "-b", "Fix", "FETCH_HEAD")
	writeFile(t, agent, "one.txt")
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "one")
	gitT(t, agent, "branch", "fix")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	sha := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "update-ref", "refs/agent/s/old", sha)
	gitT(t, host, "config", "core.ignorecase", "true")

	err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{})
	if err == nil || !strings.Contains(err.Error(), "differ only by case") {
		t.Fatalf("ImportBundle err = %v, want a case-collision refusal", err)
	}
	if got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent/s/"); got != "refs/agent/s/old" {
		t.Errorf("refs after refusal = %q, want refs/agent/s/old", got)
	}
}

// A branch renamed only by case, or into a directory of its old name in another case, replaces the old ref.
func TestWriteRefsRenamesByCase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ old, renamed string }{
		{"Fix-login", "fix-login"}, {"Feat", "feat/a"}, {"Feat/a", "feat/a"}, {"Feat/a", "feat"},
	} {
		host, _ := agentClone(t)
		if gitT(t, host, "config", "--default", "false", "--get", "core.ignorecase") != "true" {
			t.Skip("the volume is case-sensitive")
		}
		sha := gitT(t, host, "rev-parse", "HEAD")
		for _, name := range []string{tc.old, tc.renamed} {
			if err := writeRefs(host, "refs/agent/s", []head{{branch: name, sha: sha}, {branch: "keep", sha: sha}}, Source{}); err != nil {
				t.Errorf("%s -> %s: writing %s: %v", tc.old, tc.renamed, name, err)
			}
		}
		want := "refs/agent/s/" + tc.renamed + "\nrefs/agent/s/keep"
		if got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent/s/"); got != want {
			t.Errorf("%s -> %s: refs = %q, want %q", tc.old, tc.renamed, got, want)
		}
	}
}

func TestBlockingRefs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stale, head string
		fold, exact bool // blocks with case folded, and without
	}{
		{"Fix", "fix", true, false},
		{"Feat", "feat/a", true, false},
		{"Feat/a", "feat", true, false},
		{"feat", "feat/a", true, true},
		{"other", "feat/a", false, false},
		{"Fea", "feat/a", false, false},
	} {
		ref := "refs/agent/s/" + tc.stale
		for fold, blocks := range map[bool]bool{true: tc.fold, false: tc.exact} {
			var want []string
			if blocks {
				want = []string{ref}
			}
			if got := blockingRefs([]string{ref}, "refs/agent/s", []head{{branch: tc.head}}, fold); !reflect.DeepEqual(got, want) {
				t.Errorf("stale %s, new %s, fold %v: blocking = %q, want %q", tc.stale, tc.head, fold, got, want)
			}
		}
	}
}

// A stale ref deleted first because of its case is put back under its own spelling when the transaction fails.
func TestWriteRefsRestoresRefRenamedByCase(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	if gitT(t, host, "config", "--default", "false", "--get", "core.ignorecase") != "true" {
		t.Skip("the volume is case-sensitive")
	}
	sha := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "update-ref", "refs/agent/s/Fix", sha)
	writeFile(t, host, ".git/refs/agent/s/zzz.lock")

	err := writeRefs(host, "refs/agent/s", []head{{branch: "fix", sha: sha}, {branch: "zzz", sha: sha}}, Source{})
	if err == nil {
		t.Fatal("writeRefs succeeded despite a locked ref")
	}
	if got := gitT(t, host, "for-each-ref", "--format=%(refname) %(objectname)", "refs/agent/s/"); got != "refs/agent/s/Fix "+sha {
		t.Errorf("refs after failed write = %q, want refs/agent/s/Fix at %s", got, sha)
	}
}

// A stale ref that must go first (feat -> feat/a) is put back when the transaction fails.
func TestWriteRefsFailureRestoresDirectoryFileRefs(t *testing.T) {
	t.Parallel()
	host := t.TempDir()
	gitT(t, host, "init", "-q", "-b", "main")
	writeFile(t, host, "README.md")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "base")
	sha := gitT(t, host, "rev-parse", "HEAD")
	gitT(t, host, "update-ref", "refs/agent/s/feat", sha)
	writeFile(t, host, ".git/refs/agent/s/zzz.lock")

	err := writeRefs(host, "refs/agent/s", []head{{branch: "feat/a", sha: sha}, {branch: "zzz", sha: sha}}, Source{})
	if err == nil {
		t.Fatal("writeRefs succeeded despite a locked ref")
	}
	if got := gitT(t, host, "for-each-ref", "--format=%(refname)", "refs/agent/s/"); got != "refs/agent/s/feat" {
		t.Errorf("refs after failed write = %q, want refs/agent/s/feat", got)
	}
}
