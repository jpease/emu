//go:build vm

// A VM session's MCP gateway end to end in the proxy VM (D-463, D-511), on both VM routes: TestVMMCPGatewaySession
// boots a macOS clone (vm_integration_test.go's host requirements), TestLinuxVMMCPGatewaySession a Linux VM
// (linux_integration_test.go's). The gateway runs the integration build of
// cmd/emu-mcpgw, which trusts the test's CA only and dials the fake MCP server, a Python 3 server the test runs in the
// proxy VM on its loopback, directly (internal/mcpgw/transport_integration.go): Squid's mcp listener cannot carry
// it, as its one parent, the host's egress forward, refuses private addresses (D-466). The build needs the Go
// toolchain.
//
//	go test -tags vm -count=1 -timeout 40m -v ./internal/driver/vm/ -run 'MCPGatewaySession'
package vm

import (
	"archive/tar"
	"bufio"
	"bytes"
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
	"io"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// mcpITTools is the fake MCP server's tools/list result: one read tool and one write tool.
const mcpITTools = `[{"name":"get_item","description":"Read an item.","inputSchema":{"type":"object","properties":{"id":{"type":"string"}}}},` +
	`{"name":"create_item","description":"Create an item.","inputSchema":{"type":"object","properties":{"title":{"type":"string"}}}}]`

// mcpITPort is the fake server's port on the proxy VM's loopback, which the test gateway dials (mcpgw.testDial): the
// gateway runs on the proxy VM's network.
const mcpITPort = 4443

// mcpITScript runs in the session: a read call through the gateway's tunnel (the guest's 127.0.0.1:3130) must return
// the fake server's result, a write call the queued result, and a server the plan does not serve a 404. The session's
// HTTP proxy variables are bypassed: the tunnel is on its loopback.
const mcpITScript = `
call() {
  curl -sS --noproxy '*' -m 20 -X POST "http://` + guestMCP + `/$1/mcp" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-11-25' -d "$2"
}
call fake '{"jsonrpc":"2.0","id":0,"method":"tools/list"}' >/dev/null
out=$(call fake '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_item","arguments":{"id":"7"}}}')
case $out in *fake-read-result*) ;; *) echo "READ: $out"; exit 11;; esac
out=$(call fake '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_item","arguments":{"title":"t"}}}')
case $out in *"NOT RUN"*) ;; *) echo "WRITE: $out"; exit 12;; esac
code=$(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' -m 20 -X POST "http://` + guestMCP + `/other/mcp" -d '{}')
test "$code" = 404 || { echo "UNLISTED: $code"; exit 13; }
`

// mcpITServerScript is the fake MCP server, run by the proxy VM's Python 3 as its admin: its first stdin line is a JSON
// object with the certificate and key PEM, the tools and the port; it serves HTTPS on the loopback, prints "ready",
// then one JSON line per request (the method, the tool and the SHA-256 of the Authorization header, so the token never
// sits in a record), and exits when its stdin closes.
const mcpITServerScript = `
import hashlib, json, os, ssl, sys, tempfile, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

cfg = json.loads(sys.stdin.readline())
d = tempfile.mkdtemp()
with open(d + "/cert.pem", "w") as f:
    f.write(cfg["cert"])
with open(d + "/key.pem", "w") as f:
    f.write(cfg["key"])

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        msg = json.loads(self.rfile.read(n) or b"{}")
        auth = hashlib.sha256((self.headers.get("Authorization") or "").encode()).hexdigest()
        tool = (msg.get("params") or {}).get("name", "")
        print(json.dumps({"method": msg.get("method"), "tool": tool, "auth": auth}), flush=True)
        if "id" not in msg:
            self.send_response(202)
            self.end_headers()
            return
        if msg.get("method") == "tools/list":
            result = {"tools": cfg["tools"]}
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

def eof():
    sys.stdin.read()
    os._exit(0)

srv = ThreadingHTTPServer(("127.0.0.1", cfg["port"]), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(d + "/cert.pem", d + "/key.pem")
srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
threading.Thread(target=eof, daemon=True).start()
print("ready", flush=True)
srv.serve_forever()
`

// mcpITRequest is what the fake server saw of one request.
type mcpITRequest struct {
	Method string `json:"method"`
	Tool   string `json:"tool"`
	Auth   string `json:"auth"`
}

// mcpITServer is the running fake server: the requests it reported so far.
type mcpITServer struct {
	mu   sync.Mutex
	reqs []mcpITRequest
}

func (s *mcpITServer) requests() []mcpITRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

// mcpITCert is a fresh self-signed certificate for localhost, the name the plan's server URL gives, and its key, both
// PEM.
func mcpITCert(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kd, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
}

// startMCPITServer runs the fake server in the running proxy VM over its admin's ssh until the test ends.
func (x *vmIT) startMCPITServer(certPEM, keyPEM []byte) *mcpITServer {
	t := x.t
	t.Helper()
	g, admin := x.proxyGuest()
	cfg, err := json.Marshal(map[string]any{"cert": string(certPEM), "key": string(keyPEM), "tools": json.RawMessage(mcpITTools), "port": mcpITPort})
	if err != nil {
		t.Fatal(err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		err := g.ssh(context.Background(), admin, remoteCommand("/usr/bin/python3", "-u", "-c", mcpITServerScript),
			cmdIO{stdin: inR, stdout: outW, stderr: &stderr})
		_ = outW.Close()
		done <- err
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Logf("the fake MCP server ended: %v\n%s", err, stderr.String())
			}
		case <-time.After(30 * time.Second):
			t.Error("the fake MCP server did not end with its stdin")
		}
	})
	go func() { _, _ = inW.Write(append(cfg, '\n')) }()
	s, ready := &mcpITServer{}, make(chan struct{})
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			var r mcpITRequest
			switch line := sc.Text(); {
			case line == "ready":
				close(ready)
			case json.Unmarshal([]byte(line), &r) == nil:
				s.mu.Lock()
				s.reqs = append(s.reqs, r)
				s.mu.Unlock()
			}
		}
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the fake MCP server ended before it was ready: %v\n%s", err, stderr.String())
	case <-time.After(30 * time.Second):
		t.Fatal("the fake MCP server was not ready within 30 s")
	}
	return s
}

// loadMCPITGateway builds the gateway with the integration tag, trusting certPEM only and dialing the fake server for
// every MCP server, loads it into the proxy VM's Docker as an image of its own, and returns its tag, which the
// session's gateway runs in place of the proxy VM's (testGatewayImageEnv). The image goes when the test ends.
func (x *vmIT) loadMCPITGateway(certPEM []byte) string {
	t := x.t
	t.Helper()
	dir := t.TempDir()
	ldflags := "-s -w -X github.com/jpease/emu/internal/mcpgw.testCA=" + base64.StdEncoding.EncodeToString(certPEM) +
		" -X github.com/jpease/emu/internal/mcpgw.testDial=127.0.0.1:" + strconv.Itoa(mcpITPort)
	bin := filepath.Join(dir, "emu-mcpgw")
	build := exec.Command("go", "build", "-tags", "integration", "-trimpath", "-ldflags", ldflags, "-o", bin, "./cmd/emu-mcpgw")
	build.Dir = filepath.Join(x.c.ExeDir, "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test gateway: %v\n%s", err, out)
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "emu-mcpgw", Mode: 0o755, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	tag := "emu-mcptest/mcpgw:" + randomHex(t)
	g, admin := x.proxyGuest()
	docker := func(args ...string) string {
		return remoteCommand(append([]string{"/usr/bin/sudo", "-n", "/usr/bin/docker"}, args...)...)
	}
	var stderr bytes.Buffer
	if err := g.ssh(context.Background(), admin, docker("import", "--change", `ENTRYPOINT ["/emu-mcpgw"]`, "--change", "USER 65532:65532", "-", tag),
		cmdIO{stdin: &archive, stdout: io.Discard, stderr: &stderr}); err != nil {
		t.Fatalf("loading the test gateway into the proxy VM: %v\n%s", err, stderr.String())
	}
	t.Cleanup(func() {
		if st, up, err := x.d.proxyVM().status(); err == nil && up && st.Ready {
			_ = g.ssh(context.Background(), admin, docker("rmi", tag), cmdIO{stdout: io.Discard, stderr: io.Discard})
		}
	})
	return tag
}

func randomHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// mcpITPlan is the plan emu run makes for the fake server "fake" (get_item read, create_item write, both approved)
// with a valid login holding token. Its state, the queue and audit log the gateway's events land in, is scratch.
func mcpITPlan(t *testing.T, slug repo.Slug, token string) (*mcprun.Plan, string) {
	t.Helper()
	state := t.TempDir()
	url := "https://localhost/mcp"
	st := mcpauth.PlainStore{Path: filepath.Join(t.TempDir(), "tokens.env")}
	if err := mcpauth.Save(st, "fake", mcpauth.Record{URL: url, AccessToken: token, Issued: time.Now()}); err != nil {
		t.Fatal(err)
	}
	v, err := mcpgw.Decode([]byte(`{"tools":` + mcpITTools + `}`))
	if err != nil {
		t.Fatal(err)
	}
	list, _ := v.(*mcpgw.Object).Get("tools")
	tools, _ := list.([]any)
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
	rf := &mcpauth.Refresher{Store: st, StateDir: state, Now: time.Now}
	s := mcprun.Server{Gateway: mcpgw.Server{Name: "fake", URL: url, Read: []string{"get_item"}, Write: []string{"create_item"}},
		Auth: mcpauth.Server{Name: "fake", URL: url}}
	p, err := mcprun.Prepare(context.Background(), state, slug, []mcprun.Server{s}, false, false, rf, func(msg string) { t.Log(msg) })
	if err != nil || p == nil {
		t.Fatalf("plan %v, err %v", p, err)
	}
	return p, state
}

// mcpGatewaySession runs one session of root with the fake server's plan and checks the gateway end to end: the
// gateway starts in the proxy VM before the session's VM, the session's 127.0.0.1:3130 reaches it through the tunnel
// and the host socket, a read call returns the fake server's result with the owner's token added, a write call is
// queued in the repo's queue and never reaches the server, and a server the plan does not serve gets 404. The token is
// in nothing the session left in the host's state: the MCP state (queue, audit log, approvals) and emu's own.
func (x *vmIT) mcpGatewaySession(root repo.Path, slug repo.Slug) {
	t := x.t
	t.Cleanup(func() { stopSupervisor(t) })
	if _, err := x.d.proxyVM().ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM := mcpITCert(t)
	fake := x.startMCPITServer(certPEM, keyPEM)
	t.Setenv(testGatewayImageEnv, x.loadMCPITGateway(certPEM))
	token := "mcptest" + randomHex(t) + randomHex(t)
	var state string
	x.mcp, state = mcpITPlan(t, slug, token)
	// --net llm: emu starts no MCP gateway for a dev session unless policy sets mcp_dev.
	x.mustRun(root, shell(proxy.NetLLM, mcpITScript))

	wantAuth := sha256.Sum256([]byte("Bearer " + token))
	var reads int
	for _, r := range fake.requests() {
		switch r.Tool {
		case "create_item":
			t.Error("the write call reached the fake server")
		case "get_item":
			reads++
			if r.Auth != hex.EncodeToString(wantAuth[:]) {
				t.Error("the read call reached the fake server without the token")
			}
		}
	}
	if reads == 0 {
		t.Errorf("no read call reached the fake server: %+v", fake.requests())
	}
	queued, err := mcpstate.ListQueued(mcpstate.QueueDir(state, slug))
	if err != nil || len(queued) != 1 || queued[0].Tool != "create_item" || queued[0].Status != "queued" {
		t.Errorf("queue = %+v, %v; want the one create_item call", queued, err)
	}
	for _, dir := range []string{state, x.c.StateDir} {
		noToken(t, dir, token)
	}
}

// noToken fails the test for each file under dir that holds token. Files above 64 MiB (workspace tars) are not read.
func noToken(t *testing.T, dir, token string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err != nil || fi.Size() > 64<<20 {
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(token)) {
			t.Errorf("%s holds the MCP token", p)
		}
		return nil
	})
}

// A macOS VM session's MCP gateway in the proxy VM (D-511).
func TestVMMCPGatewaySession(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("mcp")
	x.mcpGatewaySession(root, slug)
}

// A Linux VM session's MCP gateway in the proxy VM (D-463).
func TestLinuxVMMCPGatewaySession(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("mcp")
	x.mcpGatewaySession(root, slug)
}
