package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
)

// The build VM's slot opens the Debian archive and each registry's pull hosts: Docker Hub's API, token service and
// blob CDN, GitHub's registry and blob host, and another registry's own host without its port.
func TestBuildHosts(t *testing.T) {
	got, err := buildHosts([]string{"ghcr.io", "docker.io", "quay.io:443", "docker.io"})
	if err != nil {
		t.Fatal(err)
	}
	want := []proxy.Host{"auth.docker.io", "deb.debian.org", "ghcr.io", "pkg-containers.githubusercontent.com",
		"production.cloudflare.docker.com", "quay.io", "registry-1.docker.io", "security.debian.org"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The Debian archive is a build VM's alone (D-512): every build slot has it, even with no registry, and no shipped
// list a session's slot or listener takes names it.
func TestDebianArchiveIsBuildOnly(t *testing.T) {
	got, err := buildHosts(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range debianArchive {
		if !slices.Contains(got, proxy.Host(h)) {
			t.Errorf("a build slot lacks %s: %v", h, got)
		}
	}
	lists, err := fs.Glob(shipped.Assets, "proxy/allow-*.txt")
	if err != nil || len(lists) == 0 {
		t.Fatalf("no shipped allowlists: %v", err)
	}
	for _, l := range lists {
		b, err := fs.ReadFile(shipped.Assets, l)
		if err != nil {
			t.Fatal(err)
		}
		hosts, err := proxy.ParseHosts(l, string(b))
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range debianArchive {
			if slices.Contains(hosts, proxy.Host(h)) {
				t.Errorf("%s gives sessions %s", l, h)
			}
		}
	}
	o := driver.RunOptions{Net: proxy.NetDev}
	if hosts := o.RepoHosts(); slices.ContainsFunc(hosts, func(h proxy.Host) bool { return slices.Contains(debianArchive, string(h)) }) {
		t.Errorf("a session's own slot hosts include the Debian archive: %v", hosts)
	}
}

// Two emu builds of one extension never race to tag it: while one holds its build lock, the other's build refuses
// before it starts a build VM.
func TestExtensionBuildTakesItsLock(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
	release, err := imageext.LockBuild(imageext.LockDir(c.TmpDir), "web")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ib := &imageBuilds{c: c, st: imageStore(c)}
	err = ib.run(context.Background(), buildJob{ext: &imageext.Extension{Name: "web"}})
	if err == nil || !strings.Contains(err.Error(), "another emu build web is running") || ib.vm != nil {
		t.Errorf("a second build of web: %v (build VM %v)", err, ib.vm)
	}
}

// A checkout whose session image is not published and not built yet has no base for the golden: errNoBase, which
// makes emu vm golden linux make the build bundle only.
func TestSessionBaseUnbuilt(t *testing.T) {
	if _, pinned, err := dockerdriver.PinnedSessionImage(""); err != nil || pinned {
		t.Skipf("image.pin pins this binary's session image (%v): the base is pulled", err)
	}
	c := &config.Config{HostStateDir: t.TempDir(), Image: "emu:latest"}
	if _, err := sessionBase(context.Background(), c, imageStore(c)); !errors.Is(err, errNoBase) {
		t.Errorf("no cached base: %v", err)
	}
}

// fakeBuilder records what imageBuilds asks of a build VM, in order.
type fakeBuilder struct {
	events *[]string
	assets string // the emu.assets a built base carries
}

func (f fakeBuilder) Build(_ context.Context, spec BuildSpec) (registry.Image, error) {
	*f.events = append(*f.events, fmt.Sprintf("build %s offline=%v", spec.Tag, spec.Offline))
	sum := sha256.Sum256([]byte(spec.Tag))
	return registry.Image{Ref: registry.Ref{Digest: "sha256:" + hex.EncodeToString(sum[:])},
		Labels: map[string]string{dockerdriver.LabelAssets: f.assets}}, nil
}

func (f fakeBuilder) Online(_ context.Context, hosts []proxy.Host) error {
	*f.events = append(*f.events, "online")
	return nil
}

func (f fakeBuilder) Close() { *f.events = append(*f.events, "close") }

// emu build base in a checkout whose helpers are neither pinned nor built (D-512): the Go image comes into the host's
// cache first, the helpers build in the build VM with no network, the proxy VM is stopped so it boots with them, and
// only then does the build VM go online, through it, for the base.
func TestBuildImagesBuildsHelpersOfflineFirst(t *testing.T) {
	assets, err := dockerdriver.ImageAssets()
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
	ib := newImageBuilds(c)
	ib.start = func(context.Context) (imageBuilder, error) {
		events = append(events, "start")
		return fakeBuilder{events: &events, assets: assets}, nil
	}
	ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
		events = append(events, "pull "+ref.Host+"/"+ref.Name)
		return registry.Image{Ref: ref}, nil
	}
	ib.stopProxy = func() (bool, error) { events = append(events, "stop proxy"); return true, nil }
	err = ib.build(context.Background(), ImageBuild{Base: true, Local: true,
		Extensions: func(imageext.Images, bool) ([]string, error) { return nil, nil },
		Each:       func([]string, func(imageext.Name) error) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	var helpers []string
	for _, h := range dockerdriver.HelperImages {
		ref, err := h.Ref(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		helpers = append(helpers, "build "+ref+" offline=true")
	}
	pull := "pull docker.io/library/golang"
	want := slices.Concat([]string{pull, pull, pull, "start"}, helpers,
		[]string{"stop proxy", "online", "build emu:latest offline=false", "close"})
	if !slices.Equal(events, want) {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(events, "\n"), strings.Join(want, "\n"))
	}
	if tags, err := ib.st.LocalTags(); err != nil || len(tags) != len(helpers)+1 {
		t.Errorf("tagged %q (%v); want the base and %d helpers", tags, err, len(helpers))
	}
}

// An offline build has no network and none of the proxy or registry arguments.
func TestOfflineBuildCommand(t *testing.T) {
	cmd := buildCommand(BuildSpec{Tag: "emu-goproxy:x", Offline: true})
	if !strings.Contains(cmd, "--network none") || strings.Contains(cmd, "PROXY") || strings.Contains(cmd, "registry") {
		t.Errorf("offline build: %s", cmd)
	}
}

// A build VM clones the build bundle whose host key pin is newest; one without its pin is not a build bundle yet.
func TestNewestBuildBundle(t *testing.T) {
	m := images{dir: t.TempDir()}
	if got, err := newestBuildBundle(m); got != "" || err != nil {
		t.Fatalf("empty vm_dir: %q %v", got, err)
	}
	now := time.Now()
	for i, n := range []string{linuxBuildName("sha256:aaaaaaaaaaaa1"), linuxBuildName("sha256:bbbbbbbbbbbb2"), linuxBuildName("sha256:cccccccccccc3")} {
		b := m.golden(n)
		if err := os.MkdirAll(b, 0o700); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			continue // no pin
		}
		if err := os.WriteFile(linuxKnownHosts(b), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(linuxKnownHosts(b), at, at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := newestBuildBundle(m)
	if err != nil || filepath.Base(got) != "linux-build-bbbbbbbbbbbb.bundle" {
		t.Errorf("got %q %v", got, err)
	}
}

// Every build reaches the tunnel's proxy from RUN steps (the host's network namespace and the proxy arguments) and
// gets a dev session's registry settings; the context comes on stdin.
func TestBuildCommand(t *testing.T) {
	cmd := buildCommand(BuildSpec{Tag: "emu-x:latest", Dockerfile: "image/x/Dockerfile", Args: []string{"--label", "emu=1"}})
	for _, want := range []string{"docker build -t emu-x:latest -f image/x/Dockerfile --network host",
		"--build-arg HTTPS_PROXY=http://" + guestPort, "--build-arg npm_config_registry=" + goproxyURL + "/npm/",
		"--label emu=1 -"} {
		if !strings.Contains(strings.ReplaceAll(cmd, "'", ""), want) {
			t.Errorf("%s lacks %q", cmd, want)
		}
	}
}
