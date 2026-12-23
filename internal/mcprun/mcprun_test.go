package mcprun

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

const fakeToken = "tok-3f2a9c51-secret"

type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memStore) Get(n string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[n]
	return v, ok, nil
}

func (s *memStore) Set(n, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[n] = v
	return nil
}

func server(name string) Server {
	u := "https://" + name + ".example.com/mcp"
	return Server{Gateway: mcpgw.Server{Name: name, URL: u, Read: []string{"get"}}, Auth: mcpauth.Server{Name: name, URL: u}}
}

// prepare runs Prepare with a store holding a valid login for each name in logged, and returns its notes.
func prepare(t *testing.T, servers []Server, logged []string, dev, devAllowed bool) (*Plan, []string) {
	t.Helper()
	st := &memStore{m: map[string]string{}}
	for _, n := range logged {
		r := mcpauth.Record{URL: "https://" + n + ".example.com/mcp", AccessToken: fakeToken, Issued: time.Now()}
		if err := mcpauth.Save(st, n, r); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	rf := &mcpauth.Refresher{Store: st, StateDir: dir, Now: time.Now}
	var notes []string
	p, err := Prepare(context.Background(), dir, repo.SlugFor("/r/s"), servers, dev, devAllowed, rf,
		func(s string) { notes = append(notes, s) })
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		if strings.Contains(n, fakeToken) {
			t.Errorf("note holds the token: %q", n)
		}
	}
	return p, notes
}

func TestPrepare(t *testing.T) {
	if p, notes := prepare(t, nil, nil, false, false); p != nil || notes != nil {
		t.Errorf("no servers: plan %v, notes %q", p, notes)
	}
	both := []Server{server("alpha"), server("beta")}
	if p, notes := prepare(t, both, []string{"alpha", "beta"}, true, false); p != nil || len(notes) != 1 || !strings.Contains(notes[0], "mcp_dev") {
		t.Errorf("dev session without mcp_dev: plan %v, notes %q", p, notes)
	}
	p, notes := prepare(t, both, []string{"beta"}, false, false)
	if p == nil || !slices.Equal(p.Names(), []string{"beta"}) {
		t.Fatalf("one login: plan %+v", p)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "emu mcp login alpha") {
		t.Errorf("one login: notes %q", notes)
	}
	if p, _ := prepare(t, both, []string{"alpha", "beta"}, true, true); p == nil || len(p.Names()) != 2 {
		t.Errorf("dev session with mcp_dev: plan %+v", p)
	}
	if p, notes := prepare(t, both, nil, false, false); p != nil || len(notes) != 2 {
		t.Errorf("no logins: plan %v, notes %q", p, notes)
	}
}

// syncBuffer is the gateway's stdin as a test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestServeFeedsConfigurationThenTokens(t *testing.T) {
	p, _ := prepare(t, []Server{server("alpha")}, []string{"alpha"}, false, false)
	p.Config.Session, p.Config.Route = "emu-claude-s-7", "docker"
	old := filepath.Join(mcpstate.AuthAuditDir(p.stateDir), "2020-01.jsonl")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := &syncBuffer{}
	pr, pw := io.Pipe()
	l, err := p.Serve(in, pr, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	if failed := l.Stop(); len(failed) != 0 {
		t.Errorf("Stop: %q", failed)
	}
	lines := strings.Split(strings.TrimSuffix(in.String(), "\n"), "\n")
	if len(lines) != 2 || lines[1] != "alpha "+fakeToken {
		t.Fatalf("stdin = %q", lines)
	}
	var c mcpgw.Config
	if err := json.Unmarshal([]byte(lines[0]), &c); err != nil || c.Session != "emu-claude-s-7" || c.Route != "docker" ||
		len(c.Servers) != 1 || c.Servers[0].Name != "alpha" {
		t.Errorf("configuration line %q: %v", lines[0], err)
	}
	if strings.Contains(lines[0], fakeToken) {
		t.Error("the configuration line holds the token")
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the login log of 2020 is kept: %v", err)
	}
}

func TestToolArgs(t *testing.T) {
	base := "http://emu-claude-s-7-mcp:8080"
	got := ToolArgs(tool.ToolClaude, base, []string{"alpha"})
	want := []string{"--mcp-config", `{"mcpServers":{"emu-alpha":{"type":"http","url":"http://emu-claude-s-7-mcp:8080/alpha/mcp"}}}`}
	if !slices.Equal(got, want) {
		t.Errorf("claude: %q", got)
	}
	got = ToolArgs(tool.ToolCodex, base, []string{"alpha", "beta"})
	want = []string{"-c", `mcp_servers.emu-alpha.url="http://emu-claude-s-7-mcp:8080/alpha/mcp"`,
		"-c", `mcp_servers.emu-beta.url="http://emu-claude-s-7-mcp:8080/beta/mcp"`}
	if !slices.Equal(got, want) {
		t.Errorf("codex: %q", got)
	}
	for _, tl := range []tool.Tool{tool.ToolGemini, tool.ToolOmp, tool.ToolShell} {
		if got := ToolArgs(tl, base, []string{"alpha"}); got != nil {
			t.Errorf("%s: %q", tl, got)
		}
	}
	if got := ToolArgs(tool.ToolClaude, base, nil); got != nil {
		t.Errorf("no servers: %q", got)
	}
}

func TestOmpMCP(t *testing.T) {
	if got, want := string(OmpMCP("http://127.0.0.1:3130", []string{"alpha"})),
		`{"mcpServers":{"emu-alpha":{"type":"http","url":"http://127.0.0.1:3130/alpha/mcp"}}}`+"\n"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := OmpArgs("/etc/emu-mcp"); !slices.Equal(got, []string{"--plugin-dir", "/etc/emu-mcp"}) {
		t.Errorf("args %q", got)
	}
}

func TestGeminiSettings(t *testing.T) {
	base := "http://127.0.0.1:3130"
	if got, want := string(GeminiSettings(base, []string{"alpha"}, false)),
		`{"mcpServers":{"emu-alpha":{"httpUrl":"http://127.0.0.1:3130/alpha/mcp"}}}`+"\n"; got != want {
		t.Errorf("keyless: %s", got)
	}
	if got, want := string(GeminiSettings(base, []string{"alpha"}, true)),
		`{"mcpServers":{"emu-alpha":{"httpUrl":"http://127.0.0.1:3130/alpha/mcp"}},"security":{"auth":{"selectedType":"gemini-api-key"}}}`+"\n"; got != want {
		t.Errorf("held key: %s", got)
	}
}
