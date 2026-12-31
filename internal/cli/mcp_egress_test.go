package cli

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/config"
)

// On a Mac nothing on the host's loopback serves the proxy (it runs in the proxy VM), so the host's MCP client goes
// through the proxy VM's forward.
func TestMCPTransportOnMac(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "emu-mcp") // t.TempDir is too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "e.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "proxy got "+r.URL.String())
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	stopped := false
	oldHost, oldForward := macOSHost, proxyVMEgress
	t.Cleanup(func() { macOSHost, proxyVMEgress = oldHost, oldForward })
	macOSHost = true
	proxyVMEgress = func(context.Context, *config.Config) (string, func(), error) {
		return sock, func() { stopped = true }, nil
	}
	tr, stop, err := mcpTransport(context.Background(), &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&http.Client{Transport: tr}).Get("http://mcp.example/mcp")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if string(b) != "proxy got http://mcp.example/mcp" {
		t.Errorf("answer %q", b)
	}
	tr.CloseIdleConnections()
	stop()
	if !stopped {
		t.Error("stop leaves the forward running")
	}
}
