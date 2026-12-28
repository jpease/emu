//go:build integration

package docker

import (
	"bytes"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/goproxy"
)

// dindImage is a Docker Engine of the version emu's Linux image pins (vm/host/guest/linux/image.env), and ghcrImage a
// small public image of ghcr.io with an attestation manifest, whose referrers the engine asks for.
const (
	dindImage = "docker:29.10.1-dind"
	ghcrImage = "ghcr.io/astral-sh/uv:0.9.0"
)

// lockedBuffer is a buffer the image route's requests log to while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A Docker Engine with the hosts.toml emu gives a session's (goproxy.MirrorHosts) pulls a public ghcr.io image through
// the image route alone, and a push of it fails. In the engine's container ghcr.io is the loopback, as a session's
// engine reaches no registry host either.
func TestImageRouteServesGHCRToAnEngine(t *testing.T) {
	needDocker(t)
	egress := &url.URL{Scheme: "http", Host: "unused.invalid"}
	cfg := goproxy.Default(t.TempDir(), egress)
	log := &lockedBuffer{}
	cfg.Transport, cfg.Log = http.DefaultTransport, log
	l, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: goproxy.New(cfg).Images(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	mirror := "http://image-route:" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	certs := t.TempDir()
	for name, hosts := range goproxy.MirrorHosts(mirror) {
		dir := filepath.Join(certs, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hosts.toml"), []byte(hosts), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const name = "emu-it-imageroute-engine"
	_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
	if out, err := exec.Command("docker", "run", "-d", "--privileged", "--name", name, "-e", "DOCKER_TLS_CERTDIR=",
		"--add-host", "image-route:host-gateway", "--add-host", "ghcr.io:127.0.0.1", "-v", certs+":/etc/docker/certs.d:ro", dindImage).CombinedOutput(); err != nil {
		t.Fatalf("starting the engine: %v\n%s", err, out)
	}
	engine := func(args ...string) (string, error) {
		out, err := exec.Command("docker", append([]string{"exec", name, "docker"}, args...)...).CombinedOutput()
		return string(out), err
	}
	deadline := time.Now().Add(time.Minute)
	for {
		out, err := engine("version")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the engine did not start: %v\n%s", err, out)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if out, err := engine("pull", "-q", ghcrImage); err != nil {
		t.Fatalf("pull through the image route: %v\n%s\nthe route's log:\n%s", err, out, log)
	}
	for _, path := range []string{"manifests", "blobs", "referrers"} {
		if !strings.Contains(log.String(), "GET /v2/astral-sh/uv/"+path+"/") {
			t.Errorf("the pull did not ask the image route for %s:\n%s", path, log)
		}
	}
	if out, err := engine("push", ghcrImage); err == nil {
		t.Errorf("a push to ghcr.io succeeded:\n%s", out)
	}
	for _, m := range []string{"POST", "PUT", "PATCH"} {
		if strings.Contains(log.String(), " "+m+" ") {
			t.Errorf("the push reached the image route with %s:\n%s", m, log)
		}
	}
}
