package docker

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/tool"
)

// An agent CLI override changes the digest a session's image must carry on this host, never the release's:
// ImageAssets, PublishedAssets and PinnedSessionImage (what image.pin, `go run ./ci/image-assets -check-pins` and the
// release workflows go by) stay the embedded files'.
func TestOverrideLeavesTheReleaseDigests(t *testing.T) {
	hostState := t.TempDir()
	emb, err := ImageAssets()
	if err != nil {
		t.Fatal(err)
	}
	if got, a, err := EffectiveImageAssets(hostState); err != nil || got != emb || a.Overridden() {
		t.Fatalf("no override: %s, overridden %v, %v; want %s", got, a.Overridden(), err, emb)
	}
	clipintest.Override(t, hostState, tool.ToolClaude, "2.1.999")
	got, a, err := EffectiveImageAssets(hostState)
	if err != nil || got == emb || a.Summary() != "claude 2.1.999" {
		t.Fatalf("override: %s (%q), %v; want a digest other than %s", got, a.Summary(), err, emb)
	}
	if pub, err := PublishedAssets(SessionImageName); err != nil || pub != emb {
		t.Errorf("PublishedAssets = %s, %v; want the embedded %s", pub, err, emb)
	}
	if after, err := ImageAssets(); err != nil || after != emb {
		t.Errorf("ImageAssets = %s, %v; want %s", after, err, emb)
	}
	if p, ok, err := PinnedSessionImage(""); err != nil || (ok && p.Assets != emb) {
		t.Errorf("PinnedSessionImage = %+v, %v, %v; want the embedded files' pin", p, ok, err)
	}
}

// With an override the base's build context is a copy of the materialized image/ tree with the override's image/clis,
// in a directory of its own: the materialized tree, which every load rewrites, is left as it is.
func TestBaseContextWritesTheOverrideApart(t *testing.T) {
	root := t.TempDir()
	sub, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(root, "image"), sub); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{Root: root, TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	a := clipintest.Override(t, c.HostStateDir, tool.ToolOmp, "19.8.6")
	dir, done, err := BaseContext(c, a)
	if err != nil {
		t.Fatal(err)
	}
	if dir == filepath.Join(root, "image") {
		t.Fatal("the override's context is the materialized tree")
	}
	for name, want := range map[string][]byte{"package.json": a.Package, "package-lock.json": a.Lock} {
		if got, err := os.ReadFile(filepath.Join(dir, "clis", name)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("context clis/%s is not the override's (%v)", name, err)
		}
		if got, _ := os.ReadFile(filepath.Join(root, "image", "clis", name)); bytes.Equal(got, want) {
			t.Errorf("the materialized clis/%s was rewritten", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err != nil {
		t.Errorf("the context lacks the Dockerfile: %v", err)
	}
	fsys, err := a.ImageFS()
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := imageAssets(fsys); want != mustDigest(t, os.DirFS(dir)) {
		t.Error("the context's digest is not the override's effective digest")
	}
	done()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("done left %s: %v", dir, err)
	}
}

func mustDigest(t *testing.T, fsys fs.FS) string {
	t.Helper()
	d, err := imageAssets(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
