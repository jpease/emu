package vm

import (
	"context"
	"errors"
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
