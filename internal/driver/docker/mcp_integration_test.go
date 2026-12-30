//go:build integration

package docker

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/testinstance"
)

// These tests run a session with an MCP gateway against a fake MCP server, with a fake token, and never reach a real
// server. The gateway and emu are built with the integration tag, which adds two overrides no production build has
// (internal/mcpgw/transport_integration.go, mcpimage_integration.go; internal/mcpgw/override_test.go checks that):
//
//   - the gateway trusts a test CA, set by the linker, and reaches the fake server directly instead of through Squid,
//     which would refuse its private address; the server URL rule (https, a host name, port 443) is unchanged;
//   - an emu built with the tag runs that gateway image for a session with MCP servers.
//
// Everything else is the real route: emu run reads the policy and the token store, starts the sidecar on the session's
// MCP network, points the session at it, and records the gateway's events on the host.

const (
	mcpTestHost   = "mcp-fake.example.com" // the fake server's alias on the session's MCP network, and its certificate's name
	mcpTestServer = "emu-mcptest-server"
	mcpTestNet    = "emu-mcptest-net"
	mcpTestImage  = "emu-mcptest-mcpgw:latest"
)

// mcpTestTools is the fake server's tools/list result: one read tool and one write tool.
const mcpTestTools = `[{"name":"get_item","description":"Read an item.","inputSchema":{"type":"object","properties":{"id":{"type":"string"}}}},` +
	`{"name":"create_item","description":"Create an item.","inputSchema":{"type":"object","properties":{"title":{"type":"string"}}}}]`

// mcpServerScript is the fake MCP server: HTTPS on 443 with the certificate in CERT and KEY, the tools of TOOLS, and
// a fixed result for any call. It records one JSON line per request: the method, the tool, and the SHA-256 of the
// Authorization header, so the test can check the token arrived without the token reaching any log.
const mcpServerScript = `
import hashlib, json, os, ssl, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

open("/tmp/cert.pem", "w").write(os.environ["CERT"])
open("/tmp/key.pem", "w").write(os.environ["KEY"])
TOOLS = json.loads(os.environ["TOOLS"])
open("/tmp/requests", "w").close()

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        msg = json.loads(self.rfile.read(n) or b"{}")
        auth = hashlib.sha256((self.headers.get("Authorization") or "").encode()).hexdigest()
        tool = (msg.get("params") or {}).get("name", "")
        with open("/tmp/requests", "a") as f:
            f.write(json.dumps({"method": msg.get("method"), "tool": tool, "auth": auth}) + "\n")
        if "id" not in msg:
            self.send_response(202)
            self.end_headers()
            return
        if msg.get("method") == "tools/list":
            result = {"tools": TOOLS}
        elif msg.get("method") == "tools/call":
            result = {"content": [{"type": "text", "text": "fake-read-result"}]}
        else:
            result = {"protocolVersion": "2025-11-25", "capabilities": {"tools": {}}, "serverInfo": {"name": "fake", "version": "1"}}
        body = json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": result}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *a):
        pass

srv = ThreadingHTTPServer(("", 443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain("/tmp/cert.pem", "/tmp/key.pem")
srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
print("ready", file=sys.stderr, flush=True)
srv.serve_forever()
`

// mcpSessionScript runs in the session: a read call through the gateway, retried while the test attaches the fake
// server; a write call; a server the gateway does not serve; the fake server named directly. It then waits for the
// test to finish its checks of the running containers.
const mcpSessionScript = `
gw=${NO_PROXY##*,}
call() {
  curl -sS --noproxy '*' -m 20 -X POST "http://$gw:8080/$1/mcp" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-11-25' -d "$2"
}
for i in $(seq 90); do
  call fake '{"jsonrpc":"2.0","id":0,"method":"tools/list"}' >/dev/null
  out=$(call fake '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_item","arguments":{"id":"7"}}}')
  case $out in *fake-read-result*) break;; esac
  sleep 1
done
echo "READ: $out"
echo "WRITE: $(call fake '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_item","arguments":{"title":"t"}}}')"
echo "UNLISTED: $(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' -m 20 -X POST "http://$gw:8080/other/mcp" -d '{}')"
echo "DIRECT: $(curl -s -o /dev/null -w '%{http_code}' -m 20 https://` + mcpTestHost + `/mcp)"
echo "MCPTEST-CHECKS"
for i in $(seq 120); do [ -e /tmp/emu-mcptest-done ] && break; sleep 1; done
`

var (
	mcpCertOnce, mcpImageOnce sync.Once
	mcpCertPEM, mcpKeyPEM     string
	mcpCertErr, mcpImageErr   error
)

// mcpTestCert is a self-signed certificate for mcpTestHost, which is also the only root the test gateway trusts.
func mcpTestCert(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	mcpCertOnce.Do(func() {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			mcpCertErr = err
			return
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: mcpTestHost},
			DNSNames: []string{mcpTestHost}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		if err != nil {
			mcpCertErr = err
			return
		}
		kd, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			mcpCertErr = err
			return
		}
		mcpCertPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		mcpKeyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
	})
	if mcpCertErr != nil {
		t.Fatal(mcpCertErr)
	}
	return mcpCertPEM, mcpKeyPEM
}

// mcpTestGatewayImage builds the gateway with the integration tag and the test CA (once per test run) and returns its
// image. It is FROM scratch: the test CA is its only root.
func mcpTestGatewayImage(t *testing.T) string {
	t.Helper()
	needDocker(t)
	cert, _ := mcpTestCert(t)
	mcpImageOnce.Do(func() { mcpImageErr = buildMCPTestImage(cert) })
	if mcpImageErr != nil {
		t.Fatal(mcpImageErr)
	}
	return mcpTestImage
}

func buildMCPTestImage(cert string) error {
	arch := map[string]string{"aarch64": "arm64", "x86_64": "amd64"}[dockerOut("info", "--format", "{{.Architecture}}")]
	if arch == "" {
		return fmt.Errorf("unknown Docker engine architecture %q", dockerOut("info", "--format", "{{.Architecture}}"))
	}
	dir, err := os.MkdirTemp("", "emu-mcptest-image-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ldflags := "-s -w -X github.com/jpease/emu/internal/mcpgw.testCA=" + base64.StdEncoding.EncodeToString([]byte(cert))
	cmd := exec.Command("go", "build", "-tags", "integration", "-trimpath", "-ldflags", ldflags,
		"-o", filepath.Join(dir, "emu-mcpgw"), "./cmd/emu-mcpgw")
	cmd.Dir = keyRepoRoot()
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building the test gateway: %v\n%s", err, out)
	}
	dockerfile := "FROM scratch\nCOPY emu-mcpgw /emu-mcpgw\nUSER 65532:65532\nENTRYPOINT [\"/emu-mcpgw\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		return err
	}
	args := append([]string{"build", "-q", "--label", "emu.mcptest=1", "-t", mcpTestImage}, dockercli.BuildLoadArgs()...)
	if out, err := exec.Command("docker", append(args, dir)...).CombinedOutput(); err != nil {
		return fmt.Errorf("building the test gateway image: %v\n%s", err, out)
	}
	return nil
}

// startMCPServer runs the fake MCP server on a test-only network; the session's MCP network is attached later.
func startMCPServer(t *testing.T) {
	t.Helper()
	cert, key := mcpTestCert(t)
	_ = exec.Command("docker", "rm", "-f", "-v", mcpTestServer).Run()
	_ = exec.Command("docker", "network", "rm", mcpTestNet).Run()
	if out, err := exec.Command("docker", "network", "create", "--label", "emu.mcptest=1", mcpTestNet).CombinedOutput(); err != nil {
		t.Fatalf("creating %s: %v\n%s", mcpTestNet, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", mcpTestNet).Run() })
	cmd := exec.Command("docker", "run", "-d", "--rm", "--name", mcpTestServer, "--network", mcpTestNet,
		"-e", "CERT", "-e", "KEY", "-e", "TOOLS", "--label", "emu.mcptest=1", "--entrypoint", "python3",
		imageForTests(), "-u", "-c", mcpServerScript)
	cmd.Env = append(os.Environ(), "CERT="+cert, "KEY="+key, "TOOLS="+mcpTestTools)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("starting the fake MCP server: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", mcpTestServer).Run() })
	for start := time.Now(); !strings.Contains(dockerAll("logs", mcpTestServer), "ready"); time.Sleep(200 * time.Millisecond) {
		if time.Since(start) > 30*time.Second {
			t.Fatalf("the fake MCP server never became ready:\n%s", dockerAll("logs", mcpTestServer))
		}
	}
}

// imageForTests is the session image the fake server runs in, for its python3.
func imageForTests() string {
	if i := os.Getenv("EMU_IMAGE"); i != "" {
		return i
	}
	return "emu:latest"
}

// mcpServerRequests are the fake server's request records.
type mcpServerRequest struct {
	Method string `json:"method"`
	Tool   string `json:"tool"`
	Auth   string `json:"auth"`
}

func mcpServerRequests(t *testing.T) []mcpServerRequest {
	t.Helper()
	var rs []mcpServerRequest
	for _, l := range recordedRequests(t, mcpTestServer) {
		var r mcpServerRequest
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("bad fake server record %q: %v", l, err)
		}
		rs = append(rs, r)
	}
	return rs
}

// mcpTestState writes a scratch EMU_CONFIG with a policy enabling the fake server for repoPath, and a scratch
// EMU_STATE holding the fake token and the owner's approval of both tools.
func mcpTestState(t *testing.T, repoPath, token string) (cfg, state string) {
	t.Helper()
	cfg, state = t.TempDir(), t.TempDir()
	url := "https://" + mcpTestHost + "/mcp"
	policy := fmt.Sprintf("[mcp_server.fake]\nurl = %q\nread = [\"get_item\"]\nwrite = [\"create_item\"]\n\n[repo.%q]\nmcp = [\"fake\"]\n", url, repoPath)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := mcpauth.OpenStore(state, filepath.Join(cfg, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := mcpauth.Save(st, "fake", mcpauth.Record{URL: url, AccessToken: token, Issued: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var tools []any
	v, err := mcpgw.Decode([]byte(`{"tools":` + mcpTestTools + `}`))
	if err != nil {
		t.Fatal(err)
	}
	list, _ := v.(*mcpgw.Object).Get("tools")
	tools, _ = list.([]any)
	approved := map[string]mcpgw.Approval{}
	for _, tl := range tools {
		clean, err := mcpgw.CleanTool(tl.(*mcpgw.Object))
		if err != nil {
			t.Fatal(err)
		}
		name, _ := clean.Get("name")
		approved[name.(string)] = mcpgw.Approval{Hash: mcpgw.DefinitionHash(clean), Props: mcpgw.SchemaProps(clean)}
	}
	if err := mcpstate.SaveApprovals(state, "fake", approved); err != nil {
		t.Fatal(err)
	}
	return cfg, state
}

// A session reaches the fake server through its gateway: a read call returns the server's result with the token
// added, a write call returns the queued result and is recorded in the repo's queue, a server the policy does not
// enable gets 404, and the fake server named directly does not connect. The token is in none of the session's
// processes, the containers' inspect output, the gateway's log, the audit log, the queue or emu's output.
func TestMCPGatewayDockerSession(t *testing.T) {
	needContainerRoute(t)
	testinstance.WritesDisk(t)
	image := mcpTestGatewayImage(t)
	startMCPServer(t)
	repoPath := newRepo(t, "go.mod")
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	token := "mcptest" + hex.EncodeToString(b)
	cfg, state := mcpTestState(t, repoPath, token)
	t.Setenv("EMU_CONFIG", cfg)
	t.Setenv("EMU_STATE", state)
	t.Setenv(testGatewayImageEnv, image)
	// Registered after the Setenvs, so it runs while they still hold: the workspace is in the scratch state.
	t.Cleanup(func() { run(t, repoPath, "rm", "--force") })

	logPath := filepath.Join(t.TempDir(), "emu.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	// --net llm: emu starts no MCP gateway for a dev session unless policy sets mcp_dev.
	cmd := exec.Command(keyTestEmu(t), "run", "--net", "llm", "--timeout", "10m", "shell", "--", "bash", "-c", mcpSessionScript)
	cmd.Dir, cmd.Stdout, cmd.Stderr = repoPath, logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	pid := strconv.Itoa(cmd.Process.Pid)
	t.Cleanup(func() {
		// The fake server off the session's networks first: Docker refuses to remove a network a container is attached to.
		var nets []string
		for _, n := range strings.Fields(dockerOut("network", "ls", "--format", "{{.Name}}", "--filter", "name=-"+pid+"-")) {
			if strings.HasPrefix(n, "emu-shell-emutest-") {
				_ = exec.Command("docker", "network", "disconnect", "-f", n, mcpTestServer).Run()
				nets = append(nets, n)
			}
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		for _, c := range strings.Fields(dockerOut("ps", "-aq", "--filter", "name=^emu-shell-.*-"+pid+"(-mcp)?$")) {
			_ = exec.Command("docker", "rm", "-f", "-v", c).Run()
		}
		// A killed emu run leaves its networks to its watcher, which may outlive the test, and no emu reap ever runs as
		// this test's instance (its EMU_STATE is a temp directory), so remove them here (#128). A normal end removed them.
		// Listed again, for one emu created since the first listing.
		for _, n := range strings.Fields(dockerOut("network", "ls", "--format", "{{.Name}}", "--filter", "name=-"+pid+"-")) {
			if strings.HasPrefix(n, "emu-shell-emutest-") && !slices.Contains(nets, n) {
				nets = append(nets, n)
			}
		}
		for _, n := range nets {
			if exec.Command("docker", "network", "inspect", n).Run() == nil {
				_ = removeSessionNet(context.Background(), n)
			}
		}
	})
	// The session's MCP network, once emu has created it (below).
	var mcpNet string
	emuLog := func() string { b, _ := os.ReadFile(logPath); return string(b) }
	waitFor := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for start := time.Now(); !ok(); time.Sleep(200 * time.Millisecond) {
			select {
			case <-done:
				t.Fatalf("emu run exited before %s:\n%s", what, emuLog())
			default:
			}
			if time.Since(start) > limit {
				t.Fatalf("no %s after %s:\n%s", what, limit, emuLog())
			}
		}
	}

	// Attach the fake server to the session's MCP network under its certificate's name as soon as emu creates it.
	waitFor("the session's MCP network", 120*time.Second, func() bool {
		for _, n := range strings.Fields(dockerOut("network", "ls", "--format", "{{.Name}}", "--filter", "name=-"+pid+"-mcpnet")) {
			if strings.HasPrefix(n, "emu-shell-") && strings.HasSuffix(n, "-"+pid+"-mcpnet") {
				mcpNet = n
			}
		}
		return mcpNet != ""
	})
	if out, err := exec.Command("docker", "network", "connect", "--alias", mcpTestHost, mcpNet, mcpTestServer).CombinedOutput(); err != nil {
		t.Fatalf("attaching the fake server to %s: %v\n%s", mcpNet, err, out)
	}
	session := strings.TrimSuffix(mcpNet, "-mcpnet")
	gateway := SessionID{s: session}.MCP()

	waitFor("the session's checks", 5*time.Minute, func() bool { return strings.Contains(emuLog(), "MCPTEST-CHECKS") })
	secrets := dockerAll("exec", session, "bash", "-c", `for p in /proc/[0-9]*; do tr '\0' '\n' < $p/environ 2>/dev/null; tr '\0' ' ' < $p/cmdline 2>/dev/null; echo; done`)
	requireNoKey(t, "the session's environment and command lines", secrets, token)
	requireNoKey(t, "docker inspect of the session", dockerAll("inspect", session), token)
	requireNoKey(t, "docker inspect of the gateway", dockerAll("inspect", gateway), token)
	requireNoKey(t, "the gateway's log", dockerAll("logs", gateway), token)
	if found := dockerOut("exec", session, "grep", "-rl", "--", token, "/home/agent", "/work"); found != "" {
		t.Errorf("the session's HOME or workspace holds the token: %s", found)
	}
	// Detach the fake server before the session ends: emu run removes the MCP network once its gateway is gone, and
	// Docker refuses while the server is still on it, which left the network behind (#128).
	if out, err := exec.Command("docker", "network", "disconnect", mcpNet, mcpTestServer).CombinedOutput(); err != nil {
		t.Fatalf("detaching the fake server from %s: %v\n%s", mcpNet, err, out)
	}
	_ = exec.Command("docker", "exec", session, "touch", "/tmp/emu-mcptest-done").Run()
	<-done
	out := emuLog()
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("emu run exited %d:\n%s", code, out)
	}

	if l := line(out, "READ: "); !strings.Contains(l, "fake-read-result") {
		t.Errorf("the read call returned %q, want the fake server's result", l)
	}
	if l := line(out, "WRITE: "); !strings.Contains(l, "NOT RUN") || !strings.Contains(l, `"isError":true`) {
		t.Errorf("the write call returned %q, want the queued result", l)
	}
	if l := line(out, "UNLISTED: "); l != "404" {
		t.Errorf("a server the policy does not enable got %q, want 404", l)
	}
	if l := line(out, "DIRECT: "); l == "200" {
		t.Error("the session reached the fake server directly")
	}
	wantAuth := sha256.Sum256([]byte("Bearer " + token))
	var reads int
	for _, r := range mcpServerRequests(t) {
		if r.Tool == "create_item" {
			t.Error("the write call reached the fake server")
		}
		if r.Tool == "get_item" {
			reads++
			if r.Auth != hex.EncodeToString(wantAuth[:]) {
				t.Error("the read call reached the fake server without the token")
			}
		}
	}
	if reads == 0 {
		t.Error("no read call reached the fake server")
	}

	slug := repo.SlugFor(repoPath)
	queued, err := mcpstate.ListQueued(mcpstate.QueueDir(state, slug))
	if err != nil || len(queued) != 1 || queued[0].Tool != "create_item" || queued[0].Status != "queued" {
		t.Errorf("queue = %+v, %v; want the one create_item call", queued, err)
	}
	requireNoKey(t, "emu's output", out, token)
	for _, dir := range []string{mcpstate.QueueDir(state, slug), mcpstate.AuditDir(state, slug)} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := os.ReadFile(p)
				requireNoKey(t, p, string(b), token)
			}
			return nil
		})
	}
	if leftover := dockerOut("ps", "-aq", "--filter", "name=^"+gateway+"$"); leftover != "" {
		t.Errorf("the gateway %s outlived its session", gateway)
	}
	if exec.Command("docker", "network", "inspect", mcpNet).Run() == nil {
		t.Errorf("the MCP network %s outlived its session", mcpNet)
	}
}
