package docker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/imageext"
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

// matchConfig is a config whose Root holds the embedded image/ tree, as a load materializes it.
func matchConfig(t *testing.T) *config.Config {
	t.Helper()
	root := t.TempDir()
	sub, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(root, "image"), sub); err != nil {
		t.Fatal(err)
	}
	return &config.Config{Root: root, TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
}

// fakeMatchDocker stands in for the daemon during a match: the Node container answers as npm would, a build fails

// matchFault is where a faked match fails.
type matchFault struct {
	build    error  // the staging build
	printed  string // what the CLI's --version prints
	tag      error  // the tag of the staged image as c.Image
	ext      error  // the extension's rebuild
	sneak    bool   // another match lands in the store while this one builds
	hadImage bool   // c.Image named an image before the match
}

// fakeMatchDocker stands in for the daemon during a match on c, failing as f says, and records each call.
func fakeMatchDocker(t *testing.T, c *config.Config, f matchFault) *[]string {
	t.Helper()
	var calls []string
	oldIn, old, oldExt := runDockerIn, runDocker, buildExtension
	runDockerIn = func(_ context.Context, stdin *bytes.Reader, w *bytes.Buffer, args ...string) error {
		calls = append(calls, "node")
		req, _ := io.ReadAll(stdin)
		w.Write(clipintest.Answer(t, req))
		return nil
	}
	runDocker = func(_ context.Context, w io.Writer, args ...string) error {
		switch {
		case args[0] == "build":
			calls = append(calls, "build "+args[slices.Index(args, "-t")+1])
			if f.sneak {
				clipintest.Override(t, c.HostStateDir, tool.ToolGemini, "0.73.0")
			}
			return f.build
		case args[0] == "run":
			calls = append(calls, "run "+strings.Join(args[len(args)-3:], " "))
			_, err := io.WriteString(w, f.printed)
			return err
		case args[0] == "image" && args[1] == "inspect":
			if !f.hadImage {
				return errors.New("no such image")
			}
			_, err := io.WriteString(w, "sha256:prev\n")
			return err
		}
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "tag" && args[1] == "emu:clis-staging" {
			return f.tag
		}
		return nil
	}
	buildExtension = func(*config.Config, imageext.Name) error { calls = append(calls, "extension"); return f.ext }
	t.Cleanup(func() { runDockerIn, runDocker, buildExtension = oldIn, old, oldExt })
	return &calls
}

// A match on the container route builds to a staging tag, checks the CLI's --version there, tags the image, rebuilds
// the run's extension on it, and only then writes the override. A failure at any step writes nothing, puts c.Image
// back on the image it named before (or removes the tag when it named none) once it was moved, and the staging tag
// is removed on every path.
func TestMatchBaseCommitsOnlyAChecked(t *testing.T) {
	ok := matchFault{printed: "codex-cli 0.179.0\n", hadImage: true}
	c := matchConfig(t)
	calls := fakeMatchDocker(t, c, ok)
	if err := MatchBase(context.Background(), c, tool.ToolCodex, "0.179.0", "web"); err != nil {
		t.Fatal(err)
	}
	want := []string{"node", "build emu:clis-staging", "run emu:clis-staging codex --version", "tag emu:clis-staging emu:latest", "extension", "image rm emu:clis-staging"}
	if !slices.Equal(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
	if _, a, err := EffectiveImageAssets(c.HostStateDir); err != nil || a.Overrides[tool.ToolCodex] != "0.179.0" {
		t.Errorf("override %v, %v", a.Overrides, err)
	}
	for _, tc := range []struct {
		name    string
		edit    func(*matchFault)
		restore string // the call that puts c.Image back, "" when it was never moved
	}{
		{"build fails", func(f *matchFault) { f.build = errors.New("exit 1") }, ""},
		{"another version", func(f *matchFault) { f.printed = "codex-cli 0.173.0\n" }, ""},
		{"tag fails", func(f *matchFault) { f.tag = errors.New("exit 1") }, ""},
		{"extension fails", func(f *matchFault) { f.ext = errors.New("exit 1") }, "tag sha256:prev emu:latest"},
		{"extension fails, no earlier image", func(f *matchFault) { f.ext, f.hadImage = errors.New("exit 1"), false }, "image rm emu:latest"},
		{"another match landed", func(f *matchFault) { f.sneak = true }, "tag sha256:prev emu:latest"},
	} {
		f := ok
		tc.edit(&f)
		c := matchConfig(t)
		calls := fakeMatchDocker(t, c, f)
		if err := MatchBase(context.Background(), c, tool.ToolCodex, "0.179.0", "web"); err == nil {
			t.Fatalf("%s: matched", tc.name)
		}
		if got := (*calls)[len(*calls)-1]; got != "image rm emu:clis-staging" {
			t.Errorf("%s: the staging tag stays (last call %q)", tc.name, got)
		}
		if tc.restore != "" && !slices.Contains(*calls, tc.restore) {
			t.Errorf("%s: c.Image not put back: %q", tc.name, *calls)
		}
		if _, a, _ := EffectiveImageAssets(c.HostStateDir); a.Overrides[tool.ToolCodex] != "" {
			t.Errorf("%s: the override was written: %v", tc.name, a.Overrides)
		}
	}
}
