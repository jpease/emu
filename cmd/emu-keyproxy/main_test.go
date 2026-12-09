package main

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/keyproxy"
)

// shortDir is an owner-only directory with a path short enough for a socket (t.TempDir's can exceed macOS's 103 bytes).
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "kp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// The socket is the owner's alone and goes when the listener closes.
func TestListenSocket(t *testing.T) {
	sock := filepath.Join(shortDir(t), "keyproxy.sock")
	ln, err := listen(sock, 0)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(sock)
	if err != nil || fi.Mode().Type() != os.ModeSocket || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket %v, %v", fi, err)
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = c.Close()
	_ = ln.Close()
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Errorf("the socket outlived its listener: %v", err)
	}
}

// A socket in a directory others can enter is refused.
func TestListenSocketRefusesOpenDirectory(t *testing.T) {
	d := shortDir(t)
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if ln, err := listen(filepath.Join(d, "keyproxy.sock"), 0); err == nil {
		_ = ln.Close()
		t.Fatal("listened in a 0755 directory")
	}
}

// A bad command line is refused at parse time, before any key is read from stdin.
func TestParseArgsRefuses(t *testing.T) {
	for _, args := range [][]string{
		{"--provider", "anthropic", "--port", "1", "--socket", "/x/s"},
		{},
		{"--auth", "oauth", "--provider", "anthropic"},
		{"--provider", "anthropic", "extra"},
		{"--provider", "nope"},
		{"--provider", "anthropic", "--provider-tools", "file_search"},
		{"--provider", "anthropic", "--allow-betas", "web-search-2025-03-05"},
	} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

// Each --auth applies to the --provider before it, and the lists come parsed.
func TestParseArgs(t *testing.T) {
	c, err := parseArgs([]string{"--provider", "anthropic", "--auth", "oauth", "--provider", "openai",
		"--provider-tools", "web_search", "--allow-betas", "resumption-2026-10-08", "--socket", "/x/s", "--exit-on-stdin-eof"})
	if err != nil {
		t.Fatal(err)
	}
	want := heldFlags{{Provider: keyproxy.Anthropic, Auth: keyproxy.AuthOAuth}, {Provider: keyproxy.OpenAI}}
	if !slices.Equal(c.held, want) || !slices.Equal(c.tools, []keyproxy.ProviderTool{keyproxy.WebSearch}) ||
		!slices.Equal(c.betas, []string{"resumption-2026-10-08"}) || c.socket != "/x/s" || !c.exitOnEOF {
		t.Errorf("parsed %+v", c)
	}
}
