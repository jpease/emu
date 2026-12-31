//go:build integration

package docker

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
)

// These tests run the key forwarder with a fake key against a local upstream that records what it receives, and never
// reach a provider. The forwarder and emu are built with the integration tag, which adds two overrides no production
// build has (internal/keyproxy/upstream_integration.go, keyimage_integration.go; override_test.go checks that):
//
//   - the forwarder sends to the test upstream (a container, emu-keytest-upstream, on a test-only network) instead of the
//     provider's host, with the same path allowlist and header handling as production;
//   - an emu built with the tag (bin/emu-keytest) runs that forwarder image for a session with a held key.
//
// Everything else is the real route: `emu run` starts the sidecar, the session's tool reaches it through its base-URL
// setting, and the key sits only in a scratch env file under EMU_CONFIG.

const (
	keyTestNet      = "emu-keytest-net"      // the test-only network, with the upstream and the standalone forwarders
	keyTestUpstream = "emu-keytest-upstream" // the upstream's container name and its address for the forwarder
	keyTestImage    = "emu-keytest-keyproxy:latest"
	keyTestPort     = "8080"
	keyTestPrompt   = "emu-keytest-prompt" // what a test types, for the upstream to find
)

// upstreamScript is the test upstream: it records one JSON line per request (method, target, lower-cased headers),
// marks one whose body holds keyTestPrompt, waits DELAY seconds and answers 401 in the provider error shape, so a tool
// gives up quickly when DELAY is 0. It is also a package registry with one npm and one Python package, whose documents
// name their files at packages.example.com.
const upstreamScript = `
import io, json, os, sys, tarfile, time, zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

DELAY = float(os.environ.get("DELAY", "0"))
open("/tmp/requests", "w").close()

def tgz():
    b, data = io.BytesIO(), json.dumps({"name": "@acme/x", "version": "1.0.0"}).encode()
    with tarfile.open(fileobj=b, mode="w:gz") as t:
        i = tarfile.TarInfo("package/package.json")
        i.size = len(data)
        t.addfile(i, io.BytesIO(data))
    return b.getvalue()

WHEEL = "acme_lib-1.0-py3-none-any.whl"

def wheel():
    b, info = io.BytesIO(), "acme_lib-1.0.dist-info/"
    files = {"acme_lib.py": "VERSION = '1.0'\n", info + "METADATA": "Metadata-Version: 2.1\nName: acme-lib\nVersion: 1.0\n",
             info + "WHEEL": "Wheel-Version: 1.0\nGenerator: t\nRoot-Is-Purelib: true\nTag: py3-none-any\n"}
    files[info + "RECORD"] = "".join(n + ",,\n" for n in [*files, info + "RECORD"])
    with zipfile.ZipFile(b, "w") as z:
        for n, text in files.items():
            z.writestr(n, text)
    return b.getvalue()

HOST = "https://packages.example.com"
PACKAGES = {
    "/@acme%2fx": ("application/json", json.dumps({"name": "@acme/x", "dist-tags": {"latest": "1.0.0"}, "versions": {"1.0.0": {
        "name": "@acme/x", "version": "1.0.0", "dist": {"tarball": HOST + "/download/@acme/x/1.0.0/ab"}}}}).encode()),
    "/download/@acme/x/1.0.0/ab": ("application/octet-stream", tgz()),
    "/simple/acme-lib/": ("text/html", ('<!DOCTYPE html><a href="%s/files/%s">%s</a>' % (HOST, WHEEL, WHEEL)).encode()),
    "/files/" + WHEEL: ("application/octet-stream", wheel()),
}

class H(BaseHTTPRequestHandler):
    def any(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        rec = {"method": self.command, "target": self.path, "headers": {k.lower(): v for k, v in self.headers.items()},
               "prompt": b"` + keyTestPrompt + `" in body}
        with open("/tmp/requests", "a") as f:
            f.write(json.dumps(rec) + "\n")
        time.sleep(DELAY)
        status, kind = 401, "application/json"
        body = b'{"type":"error","error":{"type":"authentication_error","message":"emu key test upstream"}}'
        if self.path in PACKAGES:
            status, (kind, body) = 200, PACKAGES[self.path]
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = do_HEAD = do_OPTIONS = any
    def log_message(self, *a):
        pass

srv = ThreadingHTTPServer(("", 8080), H)
print("ready", file=sys.stderr, flush=True)
srv.serve_forever()
`

func keyRepoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// keyTestKey is a key of the shape the forwarder accepts, unique to one test so a leak cannot be mistaken for another.
func keyTestKey(t *testing.T, prefix string) string {
	t.Helper()
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	k := prefix + "keytest" + hex.EncodeToString(b)
	if err := keyproxy.CheckKey(k); err != nil {
		t.Fatal(err)
	}
	return k
}

// dockerOut runs docker and returns its stdout.
func dockerOut(args ...string) string {
	out, _ := exec.Command("docker", args...).Output()
	return strings.TrimSpace(string(out))
}

// dockerAll runs docker and returns stdout and stderr together.
func dockerAll(args ...string) string {
	out, _ := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out))
}

var (
	keyImageOnce, keyEmuOnce sync.Once
	keyImageErr, keyEmuErr   error
)

// keyTestForwarderImage builds the forwarder with the integration tag and the test upstream baked in (once per test
// run) and returns its image. The image is FROM scratch: the test upstream is plain HTTP, so it needs no CA roots.
func keyTestForwarderImage(t *testing.T) string {
	t.Helper()
	needDocker(t)
	keyImageOnce.Do(func() { keyImageErr = buildKeyTestImage() })
	if keyImageErr != nil {
		t.Fatal(keyImageErr)
	}
	return keyTestImage
}

func buildKeyTestImage() error {
	arch := map[string]string{"aarch64": "arm64", "x86_64": "amd64"}[dockerOut("info", "--format", "{{.Architecture}}")]
	if arch == "" {
		return fmt.Errorf("unknown Docker engine architecture %q", dockerOut("info", "--format", "{{.Architecture}}"))
	}
	dir, err := os.MkdirTemp("", "emu-keytest-image-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ldflags := "-s -w -X github.com/jpease/emu/internal/keyproxy.testUpstream=http://" + keyTestUpstream + ":" + keyTestPort
	cmd := exec.Command("go", "build", "-tags", "integration", "-trimpath", "-ldflags", ldflags,
		"-o", filepath.Join(dir, "emu-keyproxy"), "./cmd/emu-keyproxy")
	cmd.Dir = keyRepoRoot()
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building the test forwarder: %v\n%s", err, out)
	}
	dockerfile := "FROM scratch\nCOPY emu-keyproxy /emu-keyproxy\nUSER 65532:65532\nENTRYPOINT [\"/emu-keyproxy\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		return err
	}
	args := append([]string{"build", "-q", "--label", "emu.keytest=1", "-t", keyTestImage}, dockercli.BuildLoadArgs()...)
	if out, err := exec.Command("docker", append(args, dir)...).CombinedOutput(); err != nil {
		return fmt.Errorf("building the test forwarder image: %v\n%s", err, out)
	}
	return nil
}

// keyTestEmu builds an emu with the integration tag (once per test run) and returns its path. It differs from bin/emu
// only in running the image named by EMU_TEST_KEYPROXY_IMAGE for a held key.
func keyTestEmu(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(binDir(t), "emu-keytest")
	keyEmuOnce.Do(func() {
		cmd := exec.Command("go", "build", "-tags", "integration", "-o", bin, "./cmd/emu")
		cmd.Dir = keyRepoRoot()
		if out, err := cmd.CombinedOutput(); err != nil {
			keyEmuErr = fmt.Errorf("building emu with the integration tag: %v\n%s", err, out)
		}
	})
	if keyEmuErr != nil {
		t.Fatal(keyEmuErr)
	}
	return bin
}

// upReq is one request the test upstream received.
type upReq struct {
	Method  string            `json:"method"`
	Target  string            `json:"target"`
	Headers map[string]string `json:"headers"`
	Prompt  bool              `json:"prompt"` // the body holds keyTestPrompt
}

func (r upReq) path() string {
	p, _, _ := strings.Cut(r.Target, "?")
	return p
}

// keyUpstream is the running test upstream.
type keyUpstream struct{ name string }

// startKeyUpstream runs the test upstream on the test-only network; each request is answered after delay seconds. The
// network and the container are removed when t ends.
func startKeyUpstream(t *testing.T, delay int) *keyUpstream {
	t.Helper()
	needDocker(t)
	_ = exec.Command("docker", "rm", "-f", "-v", keyTestUpstream).Run()
	_ = exec.Command("docker", "network", "rm", keyTestNet).Run()
	if out, err := exec.Command("docker", "network", "create", "--label", "emu.keytest=1", keyTestNet).CombinedOutput(); err != nil {
		t.Fatalf("creating %s: %v\n%s", keyTestNet, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", keyTestNet).Run() })
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	args := []string{"run", "-d", "--rm", "--name", keyTestUpstream, "--network", keyTestNet, "-e", "DELAY=" + strconv.Itoa(delay),
		"--label", "emu.keytest=1", "--entrypoint", "python3", image, "-u", "-c", upstreamScript}
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("starting the test upstream: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", keyTestUpstream).Run() })
	for start := time.Now(); !strings.Contains(dockerAll("logs", keyTestUpstream), "ready"); time.Sleep(200 * time.Millisecond) {
		if time.Since(start) > 30*time.Second {
			t.Fatalf("the test upstream never became ready:\n%s", dockerAll("logs", keyTestUpstream))
		}
	}
	return &keyUpstream{name: keyTestUpstream}
}

// recordedRequests are the lines the test server in container wrote to /tmp/requests, one per request, each written
// before the request is answered. Its standard output would not do: Docker copies that to `docker logs` a little
// later, so a request already answered can be missing there.
func recordedRequests(t *testing.T, container string) []string {
	t.Helper()
	out, err := exec.Command("docker", "exec", container, "cat", "/tmp/requests").CombinedOutput()
	if err != nil {
		t.Fatalf("reading the requests %s recorded: %v\n%s", container, err, out)
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' })
}

// records is every request the upstream has received, oldest first.
func (u *keyUpstream) records(t *testing.T) []upReq {
	t.Helper()
	var rs []upReq
	for _, l := range recordedRequests(t, u.name) {
		var r upReq
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("bad upstream record %q: %v", l, err)
		}
		rs = append(rs, r)
	}
	return rs
}

// keyForwarder is a forwarder container started by the test, outside any emu session.
type keyForwarder struct {
	name string
	url  string // http://127.0.0.1:<published port>
	cmd  *exec.Cmd
}

// startKeyForwarder runs the test forwarder image for provider, holding key, on the test network with its port
// published on the loopback. Like emu run it delivers the key on stdin, which it holds open until t ends. extra is
// further `docker run` options.
func startKeyForwarder(t *testing.T, name string, p keyproxy.Provider, auth keyproxy.Auth, key string, extra ...string) *keyForwarder {
	t.Helper()
	image := keyTestForwarderImage(t)
	_ = exec.Command("docker", "rm", "-f", name).Run()
	args := append([]string{"run", "-i", "--rm", "--sig-proxy=false", "--name", name, "--network", keyTestNet, "-p", "127.0.0.1::" + keyTestPort,
		"-e", "HTTPS_PROXY=http://emu-keytest-no-such-proxy:3128"}, extra...)
	args = append(args, image, "--provider", string(p))
	if auth != keyproxy.AuthDefault {
		args = append(args, "--auth", string(auth))
	}
	args = append(args, "--port", keyTestPort, "--exit-on-stdin-eof")
	cmd := exec.Command("docker", args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = exec.Command("docker", "rm", "-f", name).Run()
		_ = cmd.Wait()
	})
	if _, err := io.WriteString(in, key+"\n"); err != nil {
		t.Fatal(err)
	}
	f := &keyForwarder{name: name, cmd: cmd}
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if port := dockerOut("inspect", "-f", `{{(index (index .NetworkSettings.Ports "`+keyTestPort+`/tcp") 0).HostPort}}`, name); port != "" && !strings.Contains(port, "<") {
			f.url = "http://127.0.0.1:" + port
			if code, _ := f.do("GET", "/emu-keytest-ready", nil, nil); code == http.StatusForbidden {
				return f // the forwarder itself answered: the path is not on any allowlist
			}
		}
		if time.Since(start) > 30*time.Second {
			t.Fatalf("forwarder %s never answered:\n%s", name, dockerAll("logs", name))
		}
	}
}

// do sends one request to the forwarder and returns the status and body.
func (f *keyForwarder) do(method, target string, header http.Header, body []byte) (int, string) {
	req, err := http.NewRequest(method, f.url+target, bytes.NewReader(body))
	if err != nil {
		return 0, err.Error()
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// hostProcesses is the host's process list with full command lines.
func hostProcesses() string {
	out, _ := exec.Command("ps", "-axww", "-o", "command=").Output()
	return string(out)
}

// requireNoKey fails when text holds key; the key is fake, so the failure names it.
func requireNoKey(t *testing.T, what, text, key string) {
	t.Helper()
	if strings.Contains(text, key) {
		t.Errorf("%s holds the key %s", what, key)
	}
}

// The upstream receives the held key in the provider's own header and none of the client's credentials; every request
// the allowlist does not name is refused with 403 and never reaches the upstream.
func TestKeyProxyUpstreamHeadersAndPaths(t *testing.T) {
	needDocker(t)
	testinstance.WritesDisk(t)
	up := startKeyUpstream(t, 0)
	// The client's credentials, a cookie and the headers that re-scope a request: none reaches the upstream,
	// and every value but the override starts with "client-".
	clientCreds := http.Header{"X-Api-Key": {"client-api-key"}, "Authorization": {"Bearer client-bearer"}, "X-Goog-Api-Key": {"client-goog-key"},
		"Cookie": {"client-cookie=1"}, "Openai-Organization": {"client-org"}, "Openai-Project": {"client-project"},
		"X-Goog-User-Project": {"client-project"}, "Anthropic-Workspace-Id": {"client-workspace"}, "X-Http-Method-Override": {"DELETE"}}
	// store is false, as the OpenAI route requires; the other routes do not read it.
	body := []byte(`{"model":"m","store":false}`)
	for _, tc := range []struct {
		name     string
		provider keyproxy.Provider
		auth     keyproxy.Auth
		allowed  string   // forwarded as sent, query included
		header   string   // the header the key must arrive in (lower case)
		scheme   string   // its value's prefix
		absent   []string // headers that must not reach the upstream
		refused  []string // targets that must get 403
	}{
		{name: "anthropic api key", provider: keyproxy.Anthropic, allowed: "/v1/messages?beta=true", header: "x-api-key",
			absent:  []string{"authorization", "x-goog-api-key"},
			refused: []string{"/v1/files", "/v1/organizations/me", "/", "/v1/messages/", "//v1/messages", "/v1/models/../files", "/v1/%2e%2e/files", "/v1/messages%2f"}},
		{name: "anthropic bearer", provider: keyproxy.Anthropic, auth: keyproxy.AuthBearer, allowed: "/v1/messages/count_tokens", header: "authorization", scheme: "Bearer ",
			absent:  []string{"x-api-key", "x-goog-api-key"},
			refused: []string{"/v1/batches", "/v1/complete"}},
		{name: "gemini", provider: keyproxy.Gemini, allowed: "/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse", header: "x-goog-api-key",
			absent: []string{"authorization", "x-api-key"},
			refused: []string{"/v1beta/files", "/v1beta/models/gemini-2.5-pro:embedContent", "/v1beta/models", "/v1beta/models/a/b:generateContent",
				"/v1beta/models/gemini-2.5-pro:generateContent?key=client-query-key", "/v1beta/models/gemini-2.5-pro:generateContent?x=1&key=",
				"/v1beta/models/gemini-2.5-pro:generateContent?$key=client-query-key"}},
		{name: "openai", provider: keyproxy.OpenAI, allowed: "/v1/responses", header: "authorization", scheme: "Bearer ",
			absent:  []string{"x-api-key", "x-goog-api-key"},
			refused: []string{"/v1/files", "/v1/chat/completions", "/v1/batches", "/v1/responses/resp_1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := keyTestKey(t, "sk-")
			f := startKeyForwarder(t, "emu-keytest-fwd", tc.provider, tc.auth, key)
			before := len(up.records(t))

			if code, out := f.do("POST", tc.allowed, clientCreds, body); code != http.StatusUnauthorized {
				t.Fatalf("allowed request got %d, want the upstream's 401: %s", code, out)
			}
			got := up.records(t)[before:]
			if len(got) != 1 || got[0].Target != tc.allowed || got[0].Method != "POST" {
				t.Fatalf("upstream received %+v, want one POST %s", got, tc.allowed)
			}
			if v := got[0].Headers[tc.header]; v != tc.scheme+key {
				t.Errorf("upstream's %s header = %q, want the held key (%q)", tc.header, v, tc.scheme+"<key>")
			}
			for _, h := range tc.absent {
				if v, ok := got[0].Headers[h]; ok {
					t.Errorf("upstream received %s: %q", h, v)
				}
			}
			for h, v := range got[0].Headers {
				if strings.Contains(v, "client-") || h == "x-http-method-override" {
					t.Errorf("upstream received a client header %s: %q", h, v)
				}
			}

			for _, target := range tc.refused {
				if code, out := f.do("POST", target, clientCreds, body); code != http.StatusForbidden || !strings.Contains(out, "emu-keyproxy") {
					t.Errorf("POST %s got %d %q, want 403 from the forwarder", target, code, out)
				}
			}
			// A method other than the path's own, a protocol upgrade and a provider-side tool are refused by the
			// forwarder.
			for _, m := range []string{"GET", "PUT", "DELETE", "TRACE", "OPTIONS"} {
				if code, out := f.do(m, tc.allowed, nil, body); code != http.StatusMethodNotAllowed || !strings.Contains(out, "emu-keyproxy") {
					t.Errorf("%s %s got %d %q, want 405 from the forwarder", m, tc.allowed, code, out)
				}
			}
			upgrade := http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}}
			if code, out := f.do("POST", tc.allowed, upgrade, body); code != http.StatusForbidden || !strings.Contains(out, "emu-keyproxy") {
				t.Errorf("an upgrade got %d %q, want 403 from the forwarder", code, out)
			}
			if code, out := f.do("POST", tc.allowed, nil, []byte(providerToolBody[tc.provider])); code != http.StatusForbidden || !strings.Contains(out, "emu-keyproxy") {
				t.Errorf("a provider-side tool got %d %q, want 403 from the forwarder", code, out)
			}
			if after := up.records(t)[before:]; len(after) != 1 {
				t.Errorf("a refused request reached the upstream: %+v", after[1:])
			}

			// The pinned CLI's own plain turn (internal/keyproxy/testdata) reaches the upstream with its headers.
			fx := keyFixture(t, tc.provider)
			n := len(up.records(t))
			hdr := http.Header{}
			for k, v := range fx.Headers {
				hdr.Set(k, v)
			}
			if code, out := f.do(fx.Method, fx.Target, hdr, fx.Body); code != http.StatusUnauthorized {
				t.Errorf("the %s fixture got %d, want the upstream's 401: %s", tc.provider, code, out)
			}
			if got := up.records(t)[n:]; len(got) != 1 || got[0].Method != fx.Method || got[0].Target != fx.Target {
				t.Errorf("upstream received %+v, want one %s %s", got, fx.Method, fx.Target)
			} else {
				for k, v := range fx.Headers {
					if lk := strings.ToLower(k); lk != "authorization" && lk != "x-api-key" && lk != "x-goog-api-key" && got[0].Headers[lk] != v {
						t.Errorf("upstream's %s = %q, want the fixture's %q", lk, got[0].Headers[lk], v)
					}
				}
			}

			// The key stays out of everything the container exposes.
			requireNoKey(t, "docker inspect of the forwarder", dockerAll("inspect", f.name), key)
			requireNoKey(t, "the forwarder's log", dockerAll("logs", f.name), key)
			requireNoKey(t, "the host's process list", hostProcesses(), key)
		})
	}
}

// providerToolBody is a request body asking each provider for its hosted web fetch, which the forwarder refuses.
var providerToolBody = map[keyproxy.Provider]string{
	keyproxy.Anthropic: `{"model":"m","tools":[{"type":"web_fetch_20250910","name":"web_fetch"}]}`,
	keyproxy.OpenAI:    `{"model":"m","tools":[{"type":"web_search"}]}`,
	keyproxy.Gemini:    `{"contents":[],"tools":[{"urlContext":{}}]}`,
}

// keyFixtureRequest is one of internal/keyproxy/testdata's requests.
type keyFixtureRequest struct {
	Method  string            `json:"method"`
	Target  string            `json:"target"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// keyFixture is the request fixture of the pinned CLI that talks to p.
func keyFixture(t *testing.T, p keyproxy.Provider) keyFixtureRequest {
	t.Helper()
	name := map[keyproxy.Provider]string{keyproxy.Anthropic: "claude", keyproxy.OpenAI: "codex", keyproxy.Gemini: "gemini"}[p]
	b, err := os.ReadFile(filepath.Join(keyRepoRoot(), "internal", "keyproxy", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx keyFixtureRequest
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	return fx
}

// keySession is one `emu run` of a tool with a fake held key, against the test upstream.
type keySession struct {
	t         *testing.T
	tool      string
	pid       int
	name      string // the session container
	sidecar   string // its key forwarder
	net       string
	logPath   string
	cmd       *exec.Cmd
	tracePath string
	done      chan struct{} // closed when emu run has exited
	up        *keyUpstream
}

// startKeySession runs `emu run --timeout timeout tool -- args...` with the env file envFile holding the fake key, and
// returns once the session container is running. It attaches the upstream to the session's network the moment emu
// creates it, ahead of the forwarder and the tool, so the tool's first request finds the upstream.
func startKeySession(t *testing.T, up *keyUpstream, repo, envLine, timeout, toolName string, args ...string) *keySession {
	t.Helper()
	return startKeySessionPolicy(t, up, repo, envLine, "", timeout, toolName, args...)
}

// startKeySessionPolicy is startKeySession with the policy file's text; "" is none.
func startKeySessionPolicy(t *testing.T, up *keyUpstream, repo, envLine, policyText, timeout, toolName string, args ...string) *keySession {
	t.Helper()
	return startKeySessionAt(t, nil, up, repo, envLine, policyText, toolName, append([]string{"--timeout", timeout, toolName, "--"}, args...)...)
}

// startKeySessionAt is startKeySessionPolicy at the terminal tm, or without one when tm is nil, with runArgs the whole
// command line after `emu run`.
func startKeySessionAt(t *testing.T, tm *terminal, up *keyUpstream, repo, envLine, policyText, toolName string, runArgs ...string) *keySession {
	t.Helper()
	cfg := t.TempDir()
	if policyText != "" {
		if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policyText), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, "env"), []byte(envLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(keyTestEmu(t), append([]string{"run", "--mem", "2g"}, runArgs...)...)
	cmd.Dir = repo
	tracePath := filepath.Join(t.TempDir(), "trace.jsonl")
	cmd.Env = append(os.Environ(), "EMU_CONFIG="+cfg, testKeyproxyImageEnv+"="+keyTestForwarderImage(t), sys.TraceEnv+"="+tracePath)
	logPath := filepath.Join(t.TempDir(), "emu.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if tm != nil {
		tm.attach(cmd)
		cmd.Env = append(cmd.Env, "TERM=xterm-256color") // a CI job may have none
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &keySession{t: t, tool: toolName, pid: cmd.Process.Pid, logPath: logPath, tracePath: tracePath, cmd: cmd, done: make(chan struct{}), up: up}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-s.pid, syscall.SIGKILL)
		<-s.done
		for _, c := range strings.Fields(dockerOut("ps", "-aq", "--filter", "name="+s.nameRegexp(`(-keys)?`))) {
			_ = exec.Command("docker", "rm", "-f", "-v", c).Run()
		}
		s.removeNet()
	})

	suffix := "-" + strconv.Itoa(s.pid) + "-net"
	for start := time.Now(); s.net == ""; time.Sleep(50 * time.Millisecond) {
		for _, n := range strings.Fields(dockerOut("network", "ls", "--format", "{{.Name}}", "--filter", "name="+suffix)) {
			if strings.HasSuffix(n, suffix) && strings.HasPrefix(n, "emu-"+toolName+"-") {
				s.net = n
			}
		}
		s.requireRunning(start, 120*time.Second, "its network")
	}
	if out, err := exec.Command("docker", "network", "connect", s.net, up.name).CombinedOutput(); err != nil {
		t.Fatalf("attaching the upstream to %s: %v\n%s", s.net, err, out)
	}
	for start := time.Now(); s.name == ""; time.Sleep(100 * time.Millisecond) {
		s.name = dockerOut("ps", "--format", "{{.Names}}", "--filter", "name="+s.nameRegexp(""))
		s.requireRunning(start, 120*time.Second, "its session container")
	}
	s.sidecar = SessionID{s: s.name}.Keys()
	return s
}

// nameRegexp matches the session container's name, plus mid after the pid.
func (s *keySession) nameRegexp(mid string) string {
	return "^emu-" + s.tool + "-.*-" + strconv.Itoa(s.pid) + mid + "$"
}

// requireRunning fails the test, with emu's output, when emu run exited or limit passed since start.
func (s *keySession) requireRunning(start time.Time, limit time.Duration, waitingFor string) {
	s.t.Helper()
	select {
	case <-s.done:
		s.t.Fatalf("emu run exited before %s:\n%s", waitingFor, s.diagnostics())
	default:
	}
	if time.Since(start) > limit {
		s.t.Fatalf("no %s after %s:\n%s", waitingFor, limit, s.diagnostics())
	}
}

// diagnostics is what to read when a session misbehaves: emu's output and the tails of the two containers' logs. The
// key is fake and none of these hold a real one.
func (s *keySession) diagnostics() string {
	log, _ := os.ReadFile(s.logPath)
	out := "emu run:\n" + string(log)
	if s.sidecar != "" {
		out += "\nforwarder log:\n" + dockerAll("logs", "--tail", "20", s.sidecar)
	}
	if s.name != "" {
		out += "\nsession log:\n" + dockerAll("logs", "--tail", "40", s.name)
	}
	return out
}

// waitRequest waits for the upstream to receive a request for which match holds.
func (s *keySession) waitRequest(limit time.Duration, why string, match func(upReq) bool) upReq {
	s.t.Helper()
	for start := time.Now(); ; time.Sleep(500 * time.Millisecond) {
		for _, r := range s.up.records(s.t) {
			if match(r) {
				return r
			}
		}
		s.requireRunning(start, limit, why)
	}
}

// detachUpstream disconnects the upstream from the session's network, which cannot be removed while it holds an endpoint.
func (s *keySession) detachUpstream() {
	_ = exec.Command("docker", "network", "disconnect", "-f", s.net, s.up.name).Run()
}

// removeNet removes the session's network and its key forwarder network, which a killed emu run leaves behind.
func (s *keySession) removeNet() {
	if s.net != "" {
		s.detachUpstream()
		// A network that keeps the proxies cannot be removed, and it counts as a live session's.
		for _, c := range strings.Fields(dockerOut("network", "inspect", "-f", "{{range .Containers}}{{.Name}} {{end}}", s.net)) {
			_ = exec.Command("docker", "network", "disconnect", "-f", s.net, c).Run()
		}
		_ = exec.Command("docker", "network", "rm", s.net).Run()
		keysNet := strings.TrimSuffix(s.net, "-net") + "-keysnet"
		_ = exec.Command("docker", "network", "disconnect", "-f", keysNet, proxy.ProxyContainer()).Run()
		_ = exec.Command("docker", "network", "rm", keysNet).Run()
	}
}

// secrets is everything a process in the session container can read of its own and its neighbours' environment and
// command line.
func (s *keySession) secrets() string {
	return dockerAll("exec", s.name, "bash", "-c", `for p in /proc/[0-9]*; do tr '\0' '\n' < $p/environ 2>/dev/null; tr '\0' ' ' < $p/cmdline 2>/dev/null; echo; done`)
}

// checkKeyless asserts the session holds no key and shows the placeholder and the forwarder's address in its place.
func (s *keySession) checkKeyless(key string) {
	t := s.t
	t.Helper()
	secrets := s.secrets()
	requireNoKey(t, "the session's environment and command lines", secrets, key)
	for _, want := range []string{tool.PlaceholderKey, s.sidecar + ":" + keyTestPort} {
		if !strings.Contains(secrets, want) {
			t.Errorf("the session's environment and command lines lack %q (is the check reading them?)", want)
		}
	}
	requireNoKey(t, "docker inspect of the session container", dockerAll("inspect", s.name), key)
	requireNoKey(t, "docker inspect of the forwarder", dockerAll("inspect", s.sidecar), key)
	requireNoKey(t, "the forwarder's log", dockerAll("logs", s.sidecar), key)
	requireNoKey(t, "the host's process list", hostProcesses(), key)
	// A session adds to these containers' logs with every request, so Docker must bound them.
	for _, c := range []string{s.sidecar, proxy.ProxyContainer(), proxy.GoProxyContainer()} {
		if got := dockerAll("inspect", "--format", `{{index .HostConfig.LogConfig.Config "max-size"}}`, c); got != "10m" {
			t.Errorf("the log of %s has max-size %q, want 10m", c, got)
		}
	}
	// -s: a tool's temporary files (codex's plugin clone) can vanish mid-scan; only matching paths are output.
	if out := dockerAll("exec", s.name, "grep", "-rIlsF", "--", key, "/home/agent", "/work"); strings.Contains(out, "/") {
		t.Errorf("the key is written into the session's volumes:\n%s", out)
	}
	log, _ := os.ReadFile(s.logPath)
	requireNoKey(t, "emu run's output", string(log), key)
}

// requireTraceKeyless asserts the trace of a finished session shows the held-key route ran and holds neither the key
// nor the env file line that carried it.
func requireTraceKeyless(t *testing.T, path, key, envLine string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the trace: %v", err)
	}
	trace := string(raw)
	if !strings.Contains(trace, `"keys.start"`) || !strings.Contains(trace, `"emu.run"`) {
		t.Fatalf("the trace lacks keys.start or emu.run; the check proves nothing:\n%s", trace)
	}
	requireNoKey(t, "the trace", trace, key)
	requireNoKey(t, "the trace", trace, envLine)
}

// A dev session installs from a private npm and a private Python registry through its forwarder (D-748): npm by scope,
// though the repo's .npmrc names the registry itself, and pip by the index variable. The registry gets the token, the
// session holds none, npm's lockfile does not name the forwarder, and a publish is refused before it leaves.
func TestKeyProxyPackageRegistries(t *testing.T) {
	needContainerRoute(t)
	up := startKeyUpstream(t, 0)
	key, repo := keyTestKey(t, "pkg-"), newRepo(t, "go.mod")
	policyText := fmt.Sprintf(`
[credential.acme]
kind = "npm"
host = "packages.example.com"
source = "EMU_PKG_TOKEN"
paths = ["/@acme/", "/download/@acme/"]
scopes = ["@acme"]
url_env = ["ACME_NPM_URL"]
token_env = ["NPM_TOKEN"]
[credential.wheels]
kind = "pypi"
host = "packages.example.com"
source = "EMU_PKG_TOKEN2"
paths = ["/simple/", "/files/"]
url_env = ["ACME_PYPI_URL"]
[repo.%q]
credentials = ["acme", "wheels"]
`, repo)
	const script = `
cd "$(mktemp -d)"
echo '{"name":"t","version":"1.0.0"}' > package.json
echo '@acme:registry=https://packages.example.com' > .npmrc
npm install --fetch-retries=0 @acme/x
echo "npm=$(node -p 'require("@acme/x/package.json").version')"
echo "lock=$(grep -c /cred/ package-lock.json)"
pip install --no-cache-dir --disable-pip-version-check --target py --index-url "$ACME_PYPI_URL" acme-lib
echo "pip=$(PYTHONPATH=py python3 -c 'import acme_lib; print(acme_lib.VERSION)')"
mkdir p && echo '{"name":"@acme/x","version":"2.0.0"}' > p/package.json
echo "publish=$(npm publish ./p --registry "$ACME_NPM_URL" "--${ACME_NPM_URL#http:}:_authToken=x" 2>&1 | grep -o 'publishing is refused' | head -1)"
sleep 600`
	envLines := "EMU_PKG_TOKEN=" + key + "\nEMU_PKG_TOKEN2=" + key
	s := startKeySessionPolicy(t, up, repo, envLines, policyText, "10m", "shell", "bash", "-c", script)
	var out string
	for start := time.Now(); !strings.Contains(out, "publish="); time.Sleep(500 * time.Millisecond) {
		s.requireRunning(start, 3*time.Minute, "the end of the script")
		b, err := os.ReadFile(s.logPath)
		if err != nil {
			t.Fatal(err)
		}
		out = string(b)
	}
	for k, want := range map[string]string{"npm=": "1.0.0", "lock=": "0", "pip=": "1.0", "publish=": "publishing is refused"} {
		if got := line(out, k); got != want {
			t.Errorf("%s%s, want %q\n%s", k, got, want, s.diagnostics())
		}
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(keyproxy.PyPIUser+":"+key))
	for _, r := range up.records(t) {
		want := "Bearer " + key
		if strings.HasPrefix(r.path(), "/simple/") || strings.HasPrefix(r.path(), "/files/") {
			want = basic
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead || r.Headers["authorization"] != want {
			t.Errorf("the registry got %s %s with %q", r.Method, r.Target, r.Headers["authorization"])
		}
	}
	s.checkKeyless(key)
}

func containerExists(name string) bool {
	return dockerOut("ps", "-aq", "--filter", "name=^"+name+"$") != ""
}

// A session of each forwarded tool, with a fake key in the env file, has no key in its environment, its command
// lines, its volumes or anything docker shows, and its tool's request reaches the forwarder, which sends the key
// upstream in the right header. That request is the tool's own POST of its turn, so it passed the forwarder's method,
// header, beta and body checks; for codex it is the HTTPS fallback after the forwarder refused the WebSocket with 426.
// The forwarder refused none of the tool's inference requests. When the session ends its sidecar and network are gone.
func TestKeyProxySessionHoldsKey(t *testing.T) {
	needContainerRoute(t)
	for _, tc := range []struct {
		name    string
		tool    string
		envVar  string
		args    []string
		prefix  string
		match   func(upReq) bool
		header  string // lower case
		scheme  string
		absent  []string
		failure string // appended when the request never arrives
	}{
		{name: "claude api key", tool: "claude", envVar: "ANTHROPIC_API_KEY", args: []string{"-p", "hello"}, prefix: "sk-ant-",
			match:  func(r upReq) bool { return r.path() == "/v1/messages" },
			header: "x-api-key", absent: []string{"authorization"}},
		{name: "claude bearer", tool: "claude", envVar: "ANTHROPIC_AUTH_TOKEN", args: []string{"-p", "hello"}, prefix: "tok-",
			match:  func(r upReq) bool { return r.path() == "/v1/messages" },
			header: "authorization", scheme: "Bearer ", absent: []string{"x-api-key"}},
		{name: "gemini", tool: "gemini", envVar: "GEMINI_API_KEY", args: []string{"-p", "hello"}, prefix: "AIza",
			match: func(r upReq) bool {
				return regexp.MustCompile(`^/v1beta/models/[^/]+:(stream)?[gG]enerateContent$`).MatchString(r.path())
			},
			header: "x-goog-api-key", absent: []string{"authorization"},
			failure: "\n\ngemini-cli did not send its request to the forwarder over http://. If this gemini-cli version now enforces\n" +
				"HTTPS for GOOGLE_GEMINI_BASE_URL (its docs require it outside localhost; #132 recorded that 0.71.1 does not), the\n" +
				"held-key route for Gemini is broken: do not bump the pin until the sidecar is reached another way."},
		{name: "codex", tool: "codex", envVar: "OPENAI_API_KEY", args: []string{"exec", "--dangerously-bypass-approvals-and-sandbox", "hello"}, prefix: "sk-proj-",
			match:  func(r upReq) bool { return r.path() == "/v1/responses" },
			header: "authorization", scheme: "Bearer ", absent: []string{"x-api-key"},
			failure: "\n\ncodex sent no POST of /v1/responses: with its Responses WebSocket refused (#185) it did not fall back\n" +
				"to HTTPS. Allow `Upgrade: websocket` on GET /v1/responses only, with the body policy applied to each\n" +
				"response.create frame, as #185 describes."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testinstance.WritesDisk(t)
			key := keyTestKey(t, tc.prefix)
			up := startKeyUpstream(t, 120) // the tool waits for its answer, so it is still running when the test looks
			repo := newRepo(t, "go.mod")
			s := startKeySession(t, up, repo, tc.envVar+"="+key, "4m", tc.tool, tc.args...)

			r := s.waitRequest(90*time.Second, "the tool's request reached the upstream"+tc.failure,
				func(r upReq) bool { return r.Method == "POST" && tc.match(r) })
			inference := regexp.MustCompile(`POST "(/v1/messages|/v1/messages/count_tokens|/v1/responses|/v1beta/models/[^"]+)" (400|403|405|413|415)`)
			if refused := inference.FindAllString(dockerAll("logs", s.sidecar), -1); len(refused) > 0 {
				t.Errorf("the forwarder refused the tool's requests: %q", refused)
			}
			if v := r.Headers[tc.header]; v != tc.scheme+key {
				t.Errorf("upstream's %s header = %q, want the held key (%q)", tc.header, v, tc.scheme+"<key>")
			}
			for _, h := range tc.absent {
				if v, ok := r.Headers[h]; ok {
					t.Errorf("upstream received %s: %q", h, v)
				}
			}
			s.checkKeyless(key)
			for name, v := range r.Headers {
				if v == tool.PlaceholderKey || strings.Contains(v, tool.PlaceholderKey) {
					t.Errorf("the placeholder reached the upstream in %s: %q", name, v)
				}
			}

			// End the session through its container, as a crash of the tool would. emu run stops the sidecar and
			// removes the network on its own way out.
			s.detachUpstream()
			_ = exec.Command("docker", "rm", "-f", s.name).Run()
			select {
			case <-s.done:
			case <-time.After(60 * time.Second):
				t.Fatalf("emu run did not exit after its container was removed:\n%s", s.diagnostics())
			}
			for start := time.Now(); containerExists(s.sidecar) || exec.Command("docker", "network", "inspect", s.net).Run() == nil; time.Sleep(200 * time.Millisecond) {
				if time.Since(start) > 20*time.Second {
					t.Fatalf("after emu run exited: sidecar present=%v, network present=%v", containerExists(s.sidecar), exec.Command("docker", "network", "inspect", s.net).Run() == nil)
				}
			}
			log, _ := os.ReadFile(s.logPath)
			requireNoKey(t, "emu run's output", string(log), key)
			requireTraceKeyless(t, s.tracePath, key, tc.envVar+"="+key)
		})
	}
}

// SIGKILL of emu run alone leaves the session container running with its tool. The guaranteed behaviour: the
// forwarder, whose stdin emu run held, sees end of input and exits at once, so nothing serves the key and it is
// removed with its container; the watcher then removes whatever the session left when the session ends at its deadline.
// At no point does the key appear anywhere the session or the host can read.
func TestKeyProxyKilledRunLeavesNoExposure(t *testing.T) {
	needContainerRoute(t)
	release := testinstance.WritesDisk(t)
	key := keyTestKey(t, "sk-ant-")
	up := startKeyUpstream(t, 120)
	repo := newRepo(t, "go.mod")
	s := startKeySession(t, up, repo, "ANTHROPIC_API_KEY="+key, "75s", "claude", "-p", "hello")
	s.waitRequest(60*time.Second, "claude's request reached the upstream", func(r upReq) bool { return r.path() == "/v1/messages" })
	s.checkKeyless(key)
	records := len(up.records(t))

	if err := s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-s.done
	if !containerExists(s.name) {
		t.Fatal("the session container ended with emu run; this test needs it to survive")
	}

	for start := time.Now(); containerExists(s.sidecar); time.Sleep(200 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatalf("the forwarder is still there 20s after emu run was killed: %s\n%s", dockerOut("ps", "-a", "--filter", "name=^"+s.sidecar+"$", "--format", "{{.Status}}"), dockerAll("logs", "--tail", "10", s.sidecar))
		}
	}
	// With the forwarder gone, the session's route to the key is gone: its address does not resolve or connect.
	probe := dockerAll("exec", s.name, "curl", "-sS", "-m", "5", "-o", "/dev/null", "-w", "%{http_code}", "-X", "POST", "http://"+s.sidecar+":"+keyTestPort+"/v1/messages")
	if strings.HasSuffix(probe, "401") || strings.HasSuffix(probe, "200") {
		t.Errorf("the session reached a forwarder after emu run was killed: %s", probe)
	}
	if n := len(up.records(t)); n != records {
		t.Errorf("the upstream received %d more request(s) after the forwarder exited", n-records)
	}
	requireNoKey(t, "the session's environment and command lines", s.secrets(), key)
	requireNoKey(t, "docker inspect of the session container", dockerAll("inspect", s.name), key)
	requireNoKey(t, "the host's process list", hostProcesses(), key)
	log, _ := os.ReadFile(s.logPath)
	requireNoKey(t, "emu run's output", string(log), key)

	// The session ends at its deadline; the watcher then removes the session's containers and network. Until then claude
	// waits for its answer.
	release()
	s.detachUpstream()
	sv := survivor{name: s.name, log: s.logPath, cmd: s.cmd}
	sv.waitStopped(t, 120*time.Second, "its deadline and the kill of emu run")
	sv.checkWatcherCleanup(t)
}

// `emu reap` removes a sidecar whose session is gone, once the sidecar is older than the start grace (emu run starts
// a sidecar before its session container); it leaves a younger one alone. This stands in for a sidecar that outlived
// its emu run and its watcher, which the stdin-EOF exit and the watcher make unlikely but not impossible.
func TestKeyProxyReapRemovesOrphanSidecar(t *testing.T) {
	needContainerRoute(t) // emu reap reaps containers only where the container route exists
	release := testinstance.WritesDisk(t)
	// The test's own state gives it its own instance (emu.instance): the installed com.emu.reap LaunchAgent, which
	// reaps this daemon with the owner's state, leaves the sidecar alone, and this test's reap is the only one that
	// can remove it.
	state := t.TempDir()
	t.Setenv("EMU_STATE", state)
	// The forwarder below stands in for one an emu run made, and an emu run marks its state before it makes one.
	if err := markReapable(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropMarks(state) })
	startKeyUpstream(t, 0) // the test network
	key := keyTestKey(t, "sk-ant-")
	session := SessionID{s: "emu-keytest-gone-session"}
	name := session.Keys()
	deadline := Deadline{Unix: time.Now().Add(30 * time.Minute).Unix()}
	// instanceLabelArgs: the state's emu.instance, and the tests' instance name (TestMain), which its reap lists by.
	startKeyForwarder(t, name, keyproxy.Anthropic, keyproxy.AuthDefault, key, append([]string{
		"--label", "emu=1", "--label", deadlineLabel + "=" + deadline.String(), "--label", session.label()},
		instanceLabelArgs()...)...)
	created := time.Now()
	release() // nothing below writes
	if !containerExists(name) {
		t.Fatalf("%s is not running", name)
	}

	reap := func() string {
		t.Helper()
		r := run(t, t.TempDir(), "reap")
		if r.rc != 0 && !strings.Contains(r.out, name) {
			t.Logf("emu reap exited %d:\n%s", r.rc, r.out)
		}
		return r.out
	}
	if out := reap(); strings.Contains(out, name) || !containerExists(name) {
		t.Fatalf("emu reap touched a sidecar younger than %s:\n%s", startGrace, out)
	}
	// Just before the grace the sidecar must still be there: nothing may have removed it early.
	time.Sleep(time.Until(created.Add(startGrace - 2*time.Second)))
	if !containerExists(name) {
		t.Fatalf("%s was removed before its start grace of %s ended", name, startGrace)
	}
	time.Sleep(time.Until(created.Add(startGrace + time.Second)))
	out := reap()
	if containerExists(name) {
		t.Errorf("emu reap left the orphan sidecar %s:\n%s", name, out)
	}
	if !strings.Contains(out, name+" outlived its session") {
		t.Errorf("emu reap did not report removing %s:\n%s", name, out)
	}
}
