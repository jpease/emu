package importer

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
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
	workspace := func(oids []string, w io.Writer) error {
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
	for _, want := range []string{"3 new objects: 1 copied", "1 already there, 1 not copied", "sent 2 Git LFS entries that are not the objects"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}
