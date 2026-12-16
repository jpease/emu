package vm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
)

// The build VM's slot opens each registry's pull hosts: Docker Hub's API, token service and blob CDN, GitHub's
// registry and blob host, and another registry's own host without its port.
func TestRegistryHosts(t *testing.T) {
	got, err := registryHosts([]string{"ghcr.io", "docker.io", "quay.io:443", "docker.io"})
	if err != nil {
		t.Fatal(err)
	}
	want := []proxy.Host{"auth.docker.io", "ghcr.io", "pkg-containers.githubusercontent.com", "production.cloudflare.docker.com",
		"quay.io", "registry-1.docker.io"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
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
