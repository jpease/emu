package importer

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// lfsPointer is content's LFS pointer and the pointer file's text.
func lfsPointer(content string) (repo.LFSPointer, string) {
	sum := sha256.Sum256([]byte(content))
	p := repo.LFSPointer{OID: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	return p, fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", p.OID, p.Size)
}

// storedObjects lists the files of an LFS store, slash-separated.
func storedObjects(t *testing.T, store string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(store, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(store, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// lfsAgent is an agent clone with one commit adding a pointer to content, and the bundle of its branches.
func lfsAgent(t *testing.T, content string) (host, agent, bundle string, p repo.LFSPointer) {
	t.Helper()
	host, agent = agentClone(t)
	useScanner(t, &fakeScanner{out: "[]"})
	p, text := lfsPointer(content)
	commitFile(t, agent, "model.bin", text)
	bundle = filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	return host, agent, bundle, p
}

// A copy that failed is asked for again by the next import, and a stored object is not.
func TestImportRetriesFailedLFSCopy(t *testing.T) {
	host, _, bundle, p := lfsAgent(t, "model weights")
	calls := 0
	src := func(_ context.Context, _ []string, w io.Writer) error {
		if calls++; calls == 1 {
			return errors.New("no answer from docker")
		}
		tw := tar.NewWriter(w)
		h := &tar.Header{Name: repo.LFSObjectRel(p.OID), Mode: 0o644, Size: p.Size, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.WriteString(tw, "model weights"); err != nil {
			return err
		}
		return tw.Close()
	}
	for i := range 3 {
		out, err := importInto(t, host, bundle, Acceptance{LFS: src})
		if err != nil {
			t.Fatalf("import: %v\n%s", err, out)
		}
		if i == 0 && !strings.Contains(out, lfsImportAgain(repo.WorkspaceName{})) {
			t.Errorf("a failed copy does not say to import again:\n%s", out)
		}
	}
	if calls != 2 {
		t.Errorf("the workspace was asked %d times, want 2", calls)
	}
	want := filepath.Join(host, ".git", "lfs", "objects", filepath.FromSlash(repo.LFSObjectRel(p.OID)))
	if _, err := os.Stat(want); err != nil {
		t.Errorf("the object was not copied: %v", err)
	}
}

func TestImportRetriesLFSCopyOverBudget(t *testing.T) {
	host, _, bundle, p := lfsAgent(t, strings.Repeat("x", 1<<20))
	var asked []string
	src := func(_ context.Context, oids []string, w io.Writer) error {
		asked = append(asked, oids...)
		return tar.NewWriter(w).Close()
	}
	out, err := importInto(t, host, bundle, Acceptance{LFS: src, MaxNewBytes: 1024})
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if len(asked) != 0 || !strings.Contains(out, lfsImportAgain(repo.WorkspaceName{})) {
		t.Errorf("over budget: asked %q, report:\n%s", asked, out)
	}
	if out, err := importInto(t, host, bundle, Acceptance{LFS: src}); err != nil {
		t.Fatalf("second import: %v\n%s", err, out)
	}
	if !slices.Equal(asked, []string{p.OID}) {
		t.Errorf("the second import asked for %q, want %q", asked, p.OID)
	}
}

// Objects of another workspace's branches are not this workspace's to send.
func TestImportDoesNotAskForAnotherWorkspacesLFSObjects(t *testing.T) {
	host, agent, bundle, _ := lfsAgent(t, "model weights")
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/other/main")
	src := func(_ context.Context, oids []string, w io.Writer) error {
		t.Errorf("the workspace was asked for %q", oids)
		return tar.NewWriter(w).Close()
	}
	if out, err := importInto(t, host, bundle, Acceptance{LFS: src}); err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
}

// An import asks the workspace only for the objects its new pointers name that the host lacks, and keeps only those
// that are the objects their pointers name: an object nobody asked for, or one whose content is not its pointer's, is
// refused and never written.
func TestImportCopiesOnlyReferencedLFSObjects(t *testing.T) {
	host, agent := agentClone(t)
	model, modelText := lfsPointer("model weights v2")
	fixture, fixtureText := lfsPointer("expected fixture")
	kept, keptText := lfsPointer("already on the host")
	stray, _ := lfsPointer("stray object")
	store := filepath.Join(host, ".git", "lfs", "objects")
	if err := repo.WriteLFSObject(store, kept, strings.NewReader("already on the host")); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"assets/model.bin": modelText, "assets/fixture.bin": fixtureText, "assets/kept.bin": keptText} {
		if err := os.MkdirAll(filepath.Join(agent, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agent, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "update fixtures")
	bundle := filepath.Join(t.TempDir(), "export.bundle")
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

	var asked []string
	workspace := func(_ context.Context, oids []string, w io.Writer) error {
		asked = slices.Clone(oids)
		tw := tar.NewWriter(w)
		for _, e := range []struct{ oid, body string }{
			{model.OID, "model weights v2"},
			{fixture.OID, "EXPECTED FIXTURE"}, // its pointer's size, not its content
			{stray.OID, "stray object"},       // a valid object no pointer of the import names
		} {
			if err := tw.WriteHeader(&tar.Header{Name: repo.LFSObjectRel(e.oid), Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
				return err
			}
			if _, err := tw.Write([]byte(e.body)); err != nil {
				return err
			}
		}
		return tw.Close()
	}
	var err error
	out := captureStdout(t, func() {
		err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{LFS: workspace}, Verification{})
	})
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	slices.Sort(asked)
	wantAsked := []string{model.OID, fixture.OID}
	slices.Sort(wantAsked)
	if !slices.Equal(asked, wantAsked) {
		t.Errorf("asked the workspace for %q, want the new pointers' objects the host lacks %q", asked, wantAsked)
	}
	wantStored := []string{repo.LFSObjectRel(model.OID), repo.LFSObjectRel(kept.OID)}
	slices.Sort(wantStored)
	if got := storedObjects(t, store); !slices.Equal(got, wantStored) {
		t.Errorf("host store holds %q, want %q", got, wantStored)
	}
	for _, want := range []string{"3 new objects: 1 copied", "1 already there, 1 not copied", "refused 2 Git LFS entries that do not match their pointers"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}
