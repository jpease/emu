package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/tool"
)

// The build VM's context for the base carries the override's image/clis whole: the tar's headers are sized from the
// overlay's directory listing, so a size taken from the embedded file would cut or pad it.
func TestBuildContextCarriesTheOverride(t *testing.T) {
	a := clipintest.Override(t, t.TempDir(), tool.ToolClaude, "2.1.999")
	fsys, err := a.ImageFS()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tarFS(&b, fsys); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&b)
	found := false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "clis/package.json" {
			body, _ := io.ReadAll(tr)
			found = bytes.Equal(body, a.Package)
		}
	}
	if !found {
		t.Error("the context's clis/package.json is not the override's")
	}
}

// The golden's agent CLIs follow the active package.json (its digest, /etc/emu/manifest and agent.sh's version
// check), and its .clis sidecar records them for emu run to compare the host's CLI with.
func TestGoldenToolsFollowTheOverride(t *testing.T) {
	_, f := clipintest.Files(t, tool.ToolOmp, "19.8.6")
	m, err := clipin.ParseManifest(f.Package)
	if err != nil {
		t.Fatal(err)
	}
	just := policy.VMTool{Name: "just", Version: "1.40.0", Kind: policy.VMToolArchive}
	tools := withCLIVersions(slices.Concat([]policy.VMTool{just}, agentCLIs), m)
	in := inputs{tools: tools}
	if !strings.Contains(in.manifest(), "@oh-my-pi/pi-coding-agent\t19.8.6\t") {
		t.Errorf("the manifest does not pin the override:\n%s", in.manifest())
	}
	if tools[0].Spec() != just.Spec() {
		t.Errorf("a vm_tools entry changed: %+v", tools[0])
	}
	embedded := inputs{tools: slices.Concat([]policy.VMTool{just}, agentCLIs)}
	if in.digest() == embedded.digest() {
		t.Error("the golden's digest does not follow the override")
	}
	dir := t.TempDir()
	g := goldenName(time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), in.digest())
	if err := os.Mkdir(filepath.Join(dir, g), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(images{dir: dir}.clisFile(g), []byte(formatCLIs(tools)), 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := GoldenCLIs(dir, "")
	if !ok || got[tool.ToolOmp] != "19.8.6" || got[tool.ToolClaude] != m.Version(tool.ToolClaude) || len(got) != 4 {
		t.Errorf("GoldenCLIs = %v, %v", got, ok)
	}
	if err := os.WriteFile(images{dir: dir}.clisFile(g), []byte("omp *\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := GoldenCLIs(dir, ""); ok {
		t.Errorf("a sidecar with a wildcard version read as %v", got)
	}
}

// A match on the Linux VM route generates the lock with the image's Node in the build VM, online through the registry
// proxy, builds the base from it, checks the CLI's --version in the built image without network, tags it in the
// host's cache, stops the build VM, makes the Linux golden with it, and only then writes the override. A CLI that
// prints another version, or a Linux golden that fails, writes nothing and leaves c.Image untagged as it was.
func TestMatchLinuxVMCommitsOnlyAChecked(t *testing.T) {
	for _, tc := range []struct {
		printed   string
		goldenErr error
		commit    bool
	}{{"codex-cli 0.179.0\n", nil, true}, {"codex-cli 0.173.0\n", nil, false}, {"codex-cli 0.179.0\n", errors.New("boot failed"), false}} {
		var events []string
		c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
		ib := newImageBuilds(c)
		ib.start = func(context.Context) (imageBuilder, error) {
			events = append(events, "start")
			return fakeBuilder{events: &events, t: t, printed: tc.printed}, nil
		}
		ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
			return registry.Image{Ref: ref}, nil
		}
		ib.golden = func(_ context.Context, clis *clipin.Active) error {
			events = append(events, "golden "+clis.Summary())
			return tc.goldenErr
		}
		err := ib.matchLinux(context.Background(), tool.ToolCodex, "0.179.0", "")
		ib.close()
		want := []string{"start", "online", "run emu-build/node:", "build emu:latest offline=false", "run emu:latest codex online=false", "close", "golden codex 0.179.0"}
		if tc.printed != "codex-cli 0.179.0\n" {
			want = want[:6]
		}
		if len(events) != len(want) {
			t.Fatalf("events %q", events)
		}
		for i := range want {
			if !strings.HasPrefix(events[i], strings.TrimSuffix(want[i], ":")) {
				t.Errorf("event %d %q, want %q", i, events[i], want[i])
			}
		}
		if !strings.Contains(events[2], "node online=true") {
			t.Errorf("the lock generator ran %q", events[2])
		}
		tags, _ := ib.st.LocalTags()
		tagged := slices.Contains(tags, c.Image)
		a, _, _ := clipin.Load(c.HostStateDir)
		if tc.commit && (err != nil || !tagged || a.Overrides[tool.ToolCodex] != "0.179.0") {
			t.Errorf("a checked build: %v, tagged %v, overrides %v", err, tagged, a.Overrides)
		}
		if !tc.commit && (err == nil || tagged || a.Overridden()) {
			t.Errorf("a build printing another version: %v, tagged %v, overrides %v", err, tagged, a.Overrides)
		}
	}
}

// storeImage puts an image with these labels and layers into st, as docker save writes one, and returns it.
func storeImage(t *testing.T, st registry.Store, labels map[string]string, layers ...string) registry.Image {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	file := func(name string, b []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(b)), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	blob := func(mediaType string, v any) registry.Descriptor {
		b, ok := v.([]byte)
		if !ok {
			b, _ = json.Marshal(v)
		}
		sum := sha256.Sum256(b)
		name := hex.EncodeToString(sum[:])
		file("blobs/sha256/"+name, b)
		return registry.Descriptor{MediaType: mediaType, Digest: "sha256:" + name, Size: int64(len(b))}
	}
	var ds []registry.Descriptor
	var diffs []string
	for _, l := range layers {
		d := blob("application/vnd.oci.image.layer.v1.tar", []byte(l))
		ds, diffs = append(ds, d), append(diffs, d.Digest)
	}
	cfg := blob("application/vnd.oci.image.config.v1+json", map[string]any{"os": registry.OS, "architecture": registry.Arch,
		"config": map[string]any{"Labels": labels}, "rootfs": map[string]any{"type": "layers", "diff_ids": diffs}})
	m := blob(registry.OCIManifest, map[string]any{"schemaVersion": 2, "mediaType": registry.OCIManifest, "config": cfg, "layers": ds})
	index, _ := json.Marshal(map[string]any{"manifests": []registry.Descriptor{m}})
	file("index.json", index)
	_ = tw.Close()
	ims, err := st.Import(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return ims[0]
}

// extBuilder is fakeBuilder with images the store holds.
type extBuilder struct {
	fakeBuilder
	st registry.Store
}

func (b extBuilder) Build(_ context.Context, spec BuildSpec) (registry.Image, error) {
	labels := map[string]string{}
	for i, a := range spec.Args {
		if a == "--label" {
			k, v, _ := strings.Cut(spec.Args[i+1], "=")
			labels[k] = v
		}
	}
	if spec.Tag == "emu:latest" {
		return storeImage(b.t, b.st, labels, "matched base"), nil
	}
	return storeImage(b.t, b.st, labels, "matched base", "extension"), nil
}

// A match that fails before the Linux golden holds the matched images leaves the run's extension tag, like the base's,
// as it was, so sessions still run the golden's copy; once the golden is made, the extension stays with it.
func TestMatchLinuxVMFailureKeepsTheExtension(t *testing.T) {
	for _, tc := range []struct {
		name              string
		hadExt, goldenErr bool
	}{{"golden fails", true, true}, {"no extension before", false, true}, {"override not written", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), ConfigDir: t.TempDir(), Image: "emu:latest"}
			st, web := imageStore(c), imageext.Name("web")
			writeFile(t, filepath.Join(imageext.Dir(c.ConfigDir, web), "Dockerfile"), "ARG BASE\nFROM ${BASE}\n")
			writeFile(t, filepath.Join(imageext.Dir(c.ConfigDir, web), "pins"), "")
			base := storeImage(t, st, nil, "base")
			_ = st.Tag(c.Image, base)
			var ext registry.Image
			if tc.hadExt {
				ext = storeImage(t, st, nil, "base", "extension")
				_ = st.Tag(web.Tag(), ext)
			}
			var events []string
			ib := newImageBuilds(c)
			ib.start = func(context.Context) (imageBuilder, error) {
				return extBuilder{fakeBuilder{events: &events, t: t, printed: "codex-cli 0.179.0\n"}, st}, nil
			}
			ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
				return registry.Image{Ref: ref}, nil
			}
			ib.golden = func(context.Context, *clipin.Active) error {
				if tc.goldenErr {
					return errors.New("no Linux slot is free")
				}
				clipintest.Override(t, c.HostStateDir, tool.ToolClaude, "2.1.999") // the commit is refused
				return nil
			}
			if err := ib.matchLinux(context.Background(), tool.ToolCodex, "0.179.0", web); err == nil {
				t.Fatal("the match succeeded")
			}
			if im, err := st.Local(c.Image); err != nil || im.ID() != base.ID() {
				t.Errorf("%s is %s, %v after the failed match; want %s as before", c.Image, im.ID(), err, base.ID())
			}
			im, err := st.Local(web.Tag())
			switch {
			case !tc.hadExt:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s is %s, %v after the failed match; want no image as before", web.Tag(), im.ID(), err)
				}
			case tc.goldenErr:
				if err != nil || im.ID() != ext.ID() {
					t.Errorf("%s is %s, %v after the failed match; want %s as before", web.Tag(), im.ID(), err, ext.ID())
				}
			case err != nil || im.ID() == ext.ID():
				t.Errorf("%s is %s, %v; want the extension the new golden holds", web.Tag(), im.ID(), err)
			}
		})
	}
}

// twoExtensions is a host whose newest Linux golden holds the image extensions web and rust, both built on the base
// there, with the definitions under its config directory.
func twoExtensions(t *testing.T) (*config.Config, *imageBuilds, map[imageext.Name]string) {
	t.Helper()
	c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), ConfigDir: t.TempDir(), Image: "emu:latest"}
	vmDir := t.TempDir()
	writeFile(t, filepath.Join(c.ConfigDir, policy.PolicyFile), "vm_dir = "+strconv.Quote(vmDir)+"\n")
	st := imageStore(c)
	assets, _, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		t.Fatal(err)
	}
	base := storeImage(t, st, map[string]string{dockerdriver.LabelAssets: assets}, "matched base")
	_ = st.Tag(c.Image, base)
	golden := filepath.Join(vmDir, linuxGoldenPrefix+"abcdef012345.bundle")
	writeFile(t, linuxKnownHosts(golden), "")
	if err := os.Mkdir(golden, 0o700); err != nil {
		t.Fatal(err)
	}
	gi := goldenImages{Base: goldenImage{Ref: c.Image, Guest: testImageID("a")}}
	ids := map[imageext.Name]string{}
	for _, n := range []imageext.Name{"rust", "web"} {
		writeFile(t, filepath.Join(imageext.Dir(c.ConfigDir, n), "Dockerfile"), "ARG BASE\nFROM ${BASE}\n")
		writeFile(t, filepath.Join(imageext.Dir(c.ConfigDir, n), "pins"), "")
		ext := storeImage(t, st, nil, "base", string(n))
		_ = st.Tag(n.Tag(), ext)
		ids[n] = ext.ID()
		gi.Extensions = append(gi.Extensions, goldenImage{Ref: n.Tag(), Ext: string(n), Guest: testImageID("b")})
	}
	if err := writeGoldenImages(golden, gi); err != nil {
		t.Fatal(err)
	}
	ib := newImageBuilds(c)
	events := &[]string{}
	ib.start = func(context.Context) (imageBuilder, error) {
		return extBuilder{fakeBuilder{events: events, t: t, printed: "codex-cli 0.179.0\n"}, st}, nil
	}
	ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
		return registry.Image{Ref: ref}, nil
	}
	return c, ib, ids
}

// loadable reports, for each of the golden's extensions, whether a golden made now takes it: built on the base tag.
func loadable(c *config.Config, ib *imageBuilds) []string {
	var out []string
	for _, n := range []imageext.Name{"rust", "web"} {
		if imageext.StoreImages(ib.st).Check(context.Background(), c.ConfigDir, n, c.Image) == imageext.Current {
			out = append(out, string(n))
		}
	}
	return out
}

// A match on the Linux VM route rebuilds every extension the golden holds before it makes the new golden, so other
// repos' sessions still start (#515). One that cannot be built keeps the old golden and is named, with every tag as
// it was.
func TestMatchLinuxVMRebuildsTheGoldensExtensions(t *testing.T) {
	c, ib, _ := twoExtensions(t)
	var got []string
	ib.golden = func(context.Context, *clipin.Active) error { got = loadable(c, ib); return nil }
	if err := ib.matchLinux(context.Background(), tool.ToolCodex, "0.179.0", "web"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"rust", "web"}) {
		t.Errorf("the new golden takes %q, want rust and web", got)
	}

	c, ib, ids := twoExtensions(t)
	writeFile(t, filepath.Join(imageext.Dir(c.ConfigDir, "rust"), "Dockerfile"), "FROM debian\n")
	ib.golden = func(context.Context, *clipin.Active) error {
		t.Error("a golden was made without rust")
		return nil
	}
	err := ib.matchLinux(context.Background(), tool.ToolCodex, "0.179.0", "web")
	if err == nil || !strings.Contains(err.Error(), "image extension rust") {
		t.Errorf("a match with an extension that cannot be built: %v", err)
	}
	for n, id := range ids {
		if im, err := ib.st.Local(n.Tag()); err != nil || im.ID() != id {
			t.Errorf("%s is %s, %v; want %s as before", n.Tag(), im.ID(), err, id)
		}
	}
	if a, _, _ := clipin.Load(c.HostStateDir); a.Overridden() {
		t.Errorf("the override was written: %v", a.Overrides)
	}
}

// The rebuild the Linux VM route offers for a golden behind the pins takes its other extensions with it too.
func TestRebuildLinuxVMRebuildsTheGoldensExtensions(t *testing.T) {
	c, ib, _ := twoExtensions(t)
	for _, h := range dockerdriver.HelperImages {
		ref, err := h.Ref(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		_ = ib.st.Tag(ref, storeImage(t, ib.st, nil, "helper"))
	}
	var got []string
	ib.golden = func(context.Context, *clipin.Active) error { got = loadable(c, ib); return nil }
	ib.start = func(context.Context) (imageBuilder, error) {
		return extBuilder{fakeBuilder{events: &[]string{}, t: t}, ib.st}, nil
	}
	if err := ib.rebuildLinux(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"rust", "web"}) {
		t.Errorf("the new golden takes %q, want rust and web", got)
	}
}
