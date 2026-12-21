package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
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
