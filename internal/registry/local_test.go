package registry

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"archive/tar"
)

// An image a build VM saved comes into the cache from the archive and back by its tag, checked as a pull is: the
// archive WriteArchive writes is the one `docker save` writes. A blob whose bytes are not its name's digest refuses the
// import; a tag names one image, and Untag forgets it.
func TestImportAndLocalTags(t *testing.T) {
	r := newFakeRegistry(t)
	idx, _ := r.index(t)
	src := r.store(t)
	im, err := src.Pull(context.Background(), r.ref(idx))
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := src.WriteArchive(&archive, []Tagged{{im, "emu-x:building"}}); err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: t.TempDir()}
	got, err := s.Import(bytes.NewReader(archive.Bytes()))
	if err != nil || len(got) != 1 || got[0].ID() != im.ID() || got[0].Labels["emu.assets"] != "0123456789abcdef" {
		t.Fatalf("Import = %+v, %v; want the image %s", got, err, im.ID())
	}
	if _, err := s.Local("emu-x:latest"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Local before Tag: %v", err)
	}
	if err := s.Tag("emu-x:latest", got[0]); err != nil {
		t.Fatal(err)
	}
	if l, err := s.Local("emu-x:latest"); err != nil || l.ID() != im.ID() || len(l.Layers) != 2 {
		t.Errorf("Local = %+v, %v", l, err)
	}
	if tags, err := s.LocalTags(); err != nil || !slices.Equal(tags, []string{"emu-x:latest"}) {
		t.Errorf("LocalTags = %q, %v", tags, err)
	}
	var rearchive bytes.Buffer
	if err := s.WriteArchive(&rearchive, []Tagged{{got[0], "emu-x:latest"}}); err != nil {
		t.Errorf("an imported image does not load: %v", err)
	}
	if err := s.Untag("emu-x:latest"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Local("emu-x:latest"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Local after Untag: %v", err)
	}

	bad := tamper(t, archive.Bytes(), blobName(im.Layers[0].Digest))
	if _, err := (Store{Dir: t.TempDir()}).Import(bytes.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("a blob that is not its digest's: %v", err)
	}
}

// tamper is archive with the content of the entry named name changed, its size kept.
func tamper(t *testing.T, archive []byte, name string) []byte {
	t.Helper()
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	for n, b := range readArchive(t, archive) {
		if n == name {
			b = bytes.Repeat([]byte("x"), len(b))
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
