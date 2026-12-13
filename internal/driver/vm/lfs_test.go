package vm

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// The macOS route sends import the asked objects out of the stored clone, renamed to their place in a store, and
// nothing else of the clone.
func TestLFSFromRepoTarSendsOnlyAskedObjects(t *testing.T) {
	asked, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var in bytes.Buffer
	tw := tar.NewWriter(&in)
	for _, e := range []struct {
		name string
		typ  byte
	}{
		{"repo/README.md", tar.TypeReg},
		{"repo/.git/lfs/objects/" + repo.LFSObjectRel(other), tar.TypeReg},
		{"./repo/.git/lfs/objects/" + repo.LFSObjectRel(asked), tar.TypeReg},
		{"repo/.git/lfs/objects/" + repo.LFSObjectRel(asked), tar.TypeReg}, // a second copy is not sent again
	} {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: 4, Typeflag: e.typ}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := lfsFromRepoTar(&in, []string{asked}, &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	tr := tar.NewReader(&out)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if want := []string{repo.LFSObjectRel(asked)}; !slices.Equal(names, want) {
		t.Errorf("sent %q, want %q", names, want)
	}
}
