package docker

import (
	"archive/tar"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

// A repo whose policy names an image extension runs its session in emu-<name>:latest, and the banner says so; every
// other repo keeps the base image.
func TestSessionImage(t *testing.T) {
	if got := sessionImage("emu:latest", ""); got != "emu:latest" {
		t.Errorf("no extension: %q", got)
	}
	if got := sessionImage("emu:latest", "web-test"); got != "emu-web-test:latest" {
		t.Errorf("extension: %q", got)
	}
	slug := repo.SlugFor("/r/s")
	h := containerHost{pid: 7, now: time.Unix(1795000000, 0)}
	o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "2", Image: "web-test"}
	p, err := planContainer(&o, slug, sessionImage("emu:latest", o.Image), h)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(p.args, "emu-web-test:latest"); i < 0 || !slices.Equal(p.args[i+1:], []string{"bash"}) {
		t.Errorf("args %q: want the extension image right before the command", p.args)
	}
	if slices.Contains(p.args, "emu:latest") || !strings.HasSuffix(p.banner, " image=emu-web-test:latest") {
		t.Errorf("args %q, banner %q: want only the extension image, named in the banner", p.args, p.banner)
	}
	o.Image = ""
	if p, _ = planContainer(&o, slug, sessionImage("emu:latest", o.Image), h); strings.Contains(p.banner, "image=") {
		t.Errorf("base image banner %q names an image", p.banner)
	}
}

// A helper image's tag follows its build inputs: a source or Dockerfile change gives a new tag; a test file or an
// unrelated asset does not. The gateway's and the Go module proxy's tags also follow the key forwarder's sources, which
// both compile, and the gateway's internal/sys; the forwarder's does not follow theirs.
func TestHelperImageRef(t *testing.T) {
	assets := fstest.MapFS{
		"image/keyproxy/Dockerfile":     {Data: []byte("FROM scratch\n")},
		"cmd/emu-keyproxy/main.go":      {Data: []byte("package main\n")},
		"internal/keyproxy/keyproxy.go": {Data: []byte("package keyproxy\n")},
		"internal/keyproxy/key_test.go": {Data: []byte("package keyproxy\n")},
		"image/mcpgw/Dockerfile":        {Data: []byte("FROM scratch\n")},
		"cmd/emu-mcpgw/main.go":         {Data: []byte("package main\n")},
		"internal/mcpgw/gateway.go":     {Data: []byte("package mcpgw\n")},
		"internal/sys/errors.go":        {Data: []byte("package sys\n")},
		"image/Dockerfile":              {Data: []byte("FROM base\n")},
		"proxy/allow-llm.txt":           {Data: []byte("api.anthropic.com\n")},
		"image/goproxy/Dockerfile":      {Data: []byte("FROM scratch\n")},
		"cmd/emu-goproxy/main.go":       {Data: []byte("package main\n")},
		"internal/goproxy/goproxy.go":   {Data: []byte("package goproxy\n")},
	}
	for _, tc := range []struct {
		h        *HelperImage
		re       string
		ignored  []string
		inputs   []string
		renameOf string
	}{
		{KeyForwarderImage, `^emu-keyproxy:[0-9a-f]{16}$`,
			[]string{"internal/keyproxy/key_test.go", "image/Dockerfile", "proxy/allow-llm.txt", "cmd/emu-mcpgw/main.go", "internal/mcpgw/gateway.go", "internal/sys/errors.go"},
			[]string{"image/keyproxy/Dockerfile", "cmd/emu-keyproxy/main.go", "internal/keyproxy/keyproxy.go"},
			"cmd/emu-keyproxy/main.go"},
		{GatewayImage, `^emu-mcpgw:[0-9a-f]{16}$`,
			[]string{"internal/keyproxy/key_test.go", "image/Dockerfile", "proxy/allow-llm.txt", "image/keyproxy/Dockerfile", "cmd/emu-keyproxy/main.go"},
			[]string{"image/mcpgw/Dockerfile", "cmd/emu-mcpgw/main.go", "internal/mcpgw/gateway.go", "internal/keyproxy/keyproxy.go", "internal/sys/errors.go"},
			"cmd/emu-mcpgw/main.go"},
		{GoProxyImage, `^emu-goproxy:[0-9a-f]{16}$`,
			[]string{"image/Dockerfile", "proxy/allow-llm.txt", "cmd/emu-keyproxy/main.go", "internal/keyproxy/key_test.go", "internal/sys/errors.go"},
			[]string{"image/goproxy/Dockerfile", "cmd/emu-goproxy/main.go", "internal/goproxy/goproxy.go", "internal/keyproxy/keyproxy.go"},
			"cmd/emu-goproxy/main.go"},
	} {
		tag := func() string {
			t.Helper()
			ref, err := tc.h.Ref(assets)
			if err != nil {
				t.Fatal(err)
			}
			return ref
		}
		base := tag()
		if !regexp.MustCompile(tc.re).MatchString(base) {
			t.Fatalf("tag %q", base)
		}
		for _, p := range tc.ignored {
			assets[p] = &fstest.MapFile{Data: []byte("changed " + base + "\n")}
			if got := tag(); got != base {
				t.Errorf("%s: changing %s changed the tag", tc.h.repo, p)
			}
		}
		for _, p := range tc.inputs {
			assets[p] = &fstest.MapFile{Data: []byte("changed " + base + p + "\n")}
			got := tag()
			if got == base {
				t.Errorf("%s: changing %s kept the tag", tc.h.repo, p)
			}
			base = got
		}
		data := assets[tc.renameOf].Data
		delete(assets, tc.renameOf)
		renamed := strings.TrimSuffix(tc.renameOf, "main.go") + "run.go"
		assets[renamed] = &fstest.MapFile{Data: data}
		if tag() == base {
			t.Errorf("%s: renaming a source kept the tag", tc.h.repo)
		}
		delete(assets, renamed)
		assets[tc.renameOf] = &fstest.MapFile{Data: data}
	}
}

// emu ships what each helper image is built from, and builds it from a tar stream of the embedded files.
func TestHelperImageBuild(t *testing.T) {
	for _, p := range []string{KeyForwarderImage.dockerfile, KeyForwarderImage.dockerfile + ".dockerignore",
		"cmd/emu-keyproxy/main.go", "internal/keyproxy/keyproxy.go", "internal/keyproxy/key.go",
		GatewayImage.dockerfile, GatewayImage.dockerfile + ".dockerignore", "cmd/emu-mcpgw/main.go",
		"internal/mcpgw/gateway.go", "internal/sys/errors.go", GoProxyImage.dockerfile, GoProxyImage.dockerfile + ".dockerignore",
		"cmd/emu-goproxy/main.go", "internal/goproxy/goproxy.go"} {
		if _, err := fs.Stat(shipped.Assets, p); err != nil {
			t.Errorf("assets lack %s: %v", p, err)
		}
	}
	for _, h := range HelperImages {
		if _, err := h.Ref(shipped.Assets); err != nil {
			t.Error(err)
		}
	}
	t.Setenv("BUILDX_BUILDER", "")
	if got, want := KeyForwarderImage.buildArgs("emu-keyproxy:0123"), []string{"build", "--label", "emu=1", "-t", "emu-keyproxy:0123", "-f", "image/keyproxy/Dockerfile", "-"}; !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
	if got, want := GatewayImage.buildArgs("emu-mcpgw:0123"), []string{"build", "--label", "emu=1", "-t", "emu-mcpgw:0123", "-f", "image/mcpgw/Dockerfile", "-"}; !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
	// A named instance labels and tags its own; a chosen buildx builder loads the result into the image store.
	t.Setenv("BUILDX_BUILDER", "capped")
	t.Setenv("EMU_INSTANCE", "it")
	ref, err := GoProxyImage.Ref(shipped.Assets)
	if err != nil || !strings.HasPrefix(ref, "emu-it.emu-goproxy:") {
		t.Errorf("named instance ref %q, %v", ref, err)
	}
	if got, want := GoProxyImage.buildArgs(ref), []string{"build", "--label", "emu=1", "--label", "emu.instance.name=it", "--load", "-t", ref, "-f", "image/goproxy/Dockerfile", "-"}; !slices.Equal(got, want) {
		t.Errorf("named instance args %q, want %q", got, want)
	}
}

// The gateway's and the Go module proxy's Dockerfiles copy every package their binary imports from emu: a new import
// of an unlisted package would fail the image build only at emu build time.
func TestHelperDockerfilesCopyTheirInputs(t *testing.T) {
	for _, tc := range []struct {
		h   *HelperImage
		bin string
	}{{GatewayImage, "emu-mcpgw"}, {GoProxyImage, "emu-goproxy"}} {
		b, err := fs.ReadFile(shipped.Assets, tc.h.dockerfile)
		if err != nil {
			t.Fatal(err)
		}
		df := string(b)
		for _, dir := range tc.h.inputs[1:] {
			if !strings.Contains(df, "COPY "+dir+" "+dir+"\n") {
				t.Errorf("%s does not copy %s", tc.h.dockerfile, dir)
			}
		}
		for _, want := range []string{"FROM scratch", "USER 65532:65532", "ca-certificates.crt", `ENTRYPOINT ["/` + tc.bin + `"]`} {
			if !strings.Contains(df, want) {
				t.Errorf("%s lacks %q", tc.h.dockerfile, want)
			}
		}
	}
}

// Every source change leaves the previous tag behind; the prune picks those and nothing else: not the current tag, not
// another repository (the integration tests' emu-keytest-keyproxy, a registry's emu-keyproxy, the other helper), not
// an untagged entry.
func TestStaleHelperImages(t *testing.T) {
	const current = "emu-keyproxy:cccc"
	listing := strings.Join([]string{
		"emu-keyproxy:aaaa",
		current,
		"emu-keytest-keyproxy:latest",
		"ghcr.io/x/emu-keyproxy:bbbb",
		"localhost:5000/emu-keyproxy:dddd",
		"emu-keyproxy:<none>",
		"<none>:<none>",
		"emu:latest",
		"emu-mcpgw:ffff",
		"",
		"  emu-keyproxy:eeee  ",
	}, "\n") + "\n"
	k := KeyForwarderImage
	if got, want := k.stale(listing, current), []string{"emu-keyproxy:aaaa", "emu-keyproxy:eeee"}; !slices.Equal(got, want) {
		t.Errorf("stale %q, want %q", got, want)
	}
	if got := k.stale(current+"\n", current); got != nil {
		t.Errorf("only the current image: stale %q", got)
	}
	if got := k.stale("", current); got != nil {
		t.Errorf("no images: stale %q", got)
	}
	if got := k.stale("emu-keyproxy:aaaa\nemu-keyproxy:bbbb\n", ""); len(got) != 2 {
		t.Errorf("no current image: stale %q, want both", got)
	}
	if got, want := GatewayImage.stale(listing, "emu-mcpgw:9999"), []string{"emu-mcpgw:ffff"}; !slices.Equal(got, want) {
		t.Errorf("gateway stale %q, want %q", got, want)
	}
	for _, h := range HelperImages {
		args := strings.Join(h.listArgs(), " ")
		if !strings.Contains(args, "label=emu=1") || !strings.Contains(args, "reference="+h.repo) {
			t.Errorf("list args %q must stay within emu's labelled %s images", args, h.what)
		}
	}
}

// The image installs the agent CLIs from image/clis' lockfile with install scripts off, and floats nothing else: no
// global `npm install` (an unlocked tree, run as root) and no unpinned Hex or rebar3.
func TestImageDockerfileInstallsLockedPackages(t *testing.T) {
	b, err := fs.ReadFile(shipped.Assets, "image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	df := string(b)
	if strings.Contains(df, "npm install -g") {
		t.Error("image/Dockerfile has `npm install -g`; install from image/clis' lockfile")
	}
	for _, want := range []string{"npm ci --omit=dev --ignore-scripts", "npm rebuild @anthropic-ai/claude-code", "mix local.hex \"$HEX_VERSION\"", "--sha512"} {
		if !strings.Contains(df, want) {
			t.Errorf("image/Dockerfile lacks %q", want)
		}
	}
	for _, f := range []string{"image/clis/package.json", "image/clis/package-lock.json"} {
		if _, err := fs.Stat(shipped.Assets, f); err != nil {
			t.Errorf("the build context lacks %s: %v", f, err)
		}
	}
}

func TestBaseBuildArgsLabelImage(t *testing.T) {
	t.Setenv("BUILDX_BUILDER", "")
	args := BaseBuildArgs("emu:latest", "abc123", "/r/image")
	want := []string{"build", "--label", "emu=1", "--label", "emu.assets=abc123", "-t", "emu:latest", "/r/image"}
	if !slices.Equal(args, want) {
		t.Fatalf("got %v, want %v", args, want)
	}
}

// A base image built from other assets than the binary's is refused with emu build named; one with no label (built
// before the label existed) is refused too. With an agent CLI override the refusal says the image lacks it.
func TestCheckImageAssets(t *testing.T) {
	if err := checkImageAssets("emu:latest", "abc", "abc", ""); err != nil {
		t.Errorf("matching digests: %v", err)
	}
	if err := checkImageAssets("emu:latest", "old", "abc", "claude 2.1.352"); err == nil || !strings.Contains(err.Error(), "agent CLI override (claude 2.1.352)") {
		t.Errorf("with an override: %v", err)
	}
	for _, have := range []string{"", "old"} {
		err := checkImageAssets("emu:latest", have, "abc", "")
		if err == nil || !strings.Contains(err.Error(), "emu build") {
			t.Errorf("image digest %q: %v; want a refusal naming emu build", have, err)
		} else if strings.Contains(err.Error(), "abc") || (have != "" && strings.Contains(err.Error(), have)) {
			t.Errorf("image digest %q: %v; the refusal must not print digests", have, err)
		}
	}
	if sum, err := ImageAssets(); err != nil || sum == "" {
		t.Errorf("ImageAssets = %q, %v", sum, err)
	}
}

// imageTree is a copy of the embedded image/ tree that a test may edit.
func imageTree(t *testing.T) fstest.MapFS {
	t.Helper()
	sub, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		t.Fatal(err)
	}
	m := fstest.MapFS{}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(sub, p)
		m[p] = &fstest.MapFile{Data: b}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A file of image/ the base image does not contain (an extension template, a helper's Dockerfile, a new file) leaves
// the base digest alone; a file its Dockerfile reads changes it. Otherwise every edit to a template would make each
// session refuse until the multi-GB base is pulled or rebuilt.
func TestImageAssetsScope(t *testing.T) {
	tree := imageTree(t)
	base, err := imageAssets(tree)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ImageAssets(); err != nil || got != base {
		t.Fatalf("ImageAssets = %q, %v; want %q", got, err, base)
	}
	var outside []string
	for p := range tree {
		if !slices.Contains(imageInputs, p) {
			outside = append(outside, p)
		}
	}
	for _, p := range []string{"extensions/README.md", "keyproxy/Dockerfile", "mcpgw/Dockerfile", "goproxy/Dockerfile"} {
		if !slices.Contains(outside, p) {
			t.Errorf("%s is not a shipped file outside the base image's inputs", p)
		}
	}
	for _, p := range append(outside, "extensions/new/Dockerfile", "NOTES.md") {
		edited := maps.Clone(tree)
		edited[p] = &fstest.MapFile{Data: []byte("edited")}
		if got, err := imageAssets(edited); err != nil || got != base {
			t.Errorf("editing %s: digest %q, %v; want unchanged %q", p, got, err, base)
		}
	}
	for _, p := range imageInputs {
		edited := maps.Clone(tree)
		edited[p] = &fstest.MapFile{Data: append(slices.Clone(tree[p].Data), '\n')}
		if got, err := imageAssets(edited); err != nil || got == base {
			t.Errorf("editing %s: digest %q, %v; want a change", p, got, err)
		}
	}
	for _, p := range []string{"Dockerfile", "clis/package-lock.json"} {
		if !slices.Contains(imageInputs, p) {
			t.Errorf("%s is not an input of the base image", p)
		}
	}
	delete(tree, "Dockerfile")
	if _, err := imageAssets(tree); err == nil {
		t.Error("a tree without the Dockerfile was digested")
	}
}

// imageInputs is the Dockerfile plus the build-context sources of its COPY lines: a new COPY source that is not listed
// would let the base change without its digest, and a listed file nothing copies would only cause needless rebuilds.
func TestImageInputsMatchDockerfile(t *testing.T) {
	b, err := fs.ReadFile(shipped.Assets, "image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Dockerfile"}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "COPY" {
			continue
		}
		args := f[1:]
		from := false
		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			from = from || strings.HasPrefix(args[0], "--from=")
			args = args[1:]
		}
		if !from && len(args) > 1 {
			want = append(want, args[:len(args)-1]...)
		}
	}
	got := slices.Clone(imageInputs)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("imageInputs = %q; the Dockerfile's context files are %q", got, want)
	}
}

// The tag and the build context come from the embedded assets: a file added on disk, under the state directory or
// anywhere else, changes neither, and the context holds the embedded inputs only (no tests).
func TestHelperImagesIgnoreDisk(t *testing.T) {
	want := map[*HelperImage][]string{
		KeyForwarderImage: {KeyForwarderImage.dockerfile, "cmd/emu-keyproxy/main.go", "internal/keyproxy/keyproxy.go"},
		GatewayImage: {GatewayImage.dockerfile, "cmd/emu-mcpgw/main.go", "internal/mcpgw/gateway.go",
			"internal/keyproxy/body.go", "internal/sys/errors.go"},
		GoProxyImage: {GoProxyImage.dockerfile, "cmd/emu-goproxy/main.go", "internal/goproxy/github.go",
			"internal/keyproxy/gitfetch.go"},
	}
	for _, h := range HelperImages {
		before, err := h.Ref(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		disk := t.TempDir()
		if err := os.MkdirAll(filepath.Join(disk, "internal", "keyproxy"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(disk, "internal", "keyproxy", "evil.go"), []byte("package keyproxy\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		after, err := h.Ref(shipped.Assets)
		if err != nil || after != before {
			t.Fatalf("tag %q, %v; want %q", after, err, before)
		}
		buf, err := h.context(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(buf)
		seen := map[string]bool{}
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			seen[hdr.Name] = true
			if strings.HasSuffix(hdr.Name, "_test.go") || strings.HasSuffix(hdr.Name, "evil.go") {
				t.Errorf("%s context holds %s", h.repo, hdr.Name)
			}
		}
		for _, p := range want[h] {
			if !seen[p] {
				t.Errorf("%s context lacks %s", h.repo, p)
			}
		}
	}
}
