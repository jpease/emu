package mcprun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	return prepareIn(t, t.TempDir(), servers, logged, dev, devAllowed)
}

// prepareIn is prepare with the state directory dir.
func prepareIn(t *testing.T, dir string, servers []Server, logged []string, dev, devAllowed bool) (*Plan, []string) {
	t.Helper()
	st := &memStore{m: map[string]string{}}
	for _, n := range logged {
		r := mcpauth.Record{URL: "https://" + n + ".example.com/mcp", AccessToken: fakeToken, Issued: time.Now()}
		if err := mcpauth.Save(st, n, r); err != nil {
			t.Fatal(err)
		}
	}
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

// A pinned argument that no approved tool the session can call declares is noted; the session still gets the server.
func TestPrepareNotesPinsNoToolDeclares(t *testing.T) {
	dir := t.TempDir()
	s := server("alpha")
	s.Gateway.Read = []string{"get", "whoami"}
	s.Gateway.Pins = map[string][]string{"repo": {"a/b"}, "reop": {"a/b"}, "old": {"x"}}
	pinNotes := func() []string {
		t.Helper()
		p, notes := prepareIn(t, dir, []Server{s}, []string{"alpha"}, false, false)
		if p == nil {
			t.Fatal("the server was left out")
		}
		return notes
	}
	if notes := pinNotes(); len(notes) != 0 {
		t.Errorf("no approved tool, so nothing a pin could miss: notes %q", notes)
	}
	if err := mcpstate.SaveApprovals(dir, "alpha", map[string]mcpgw.Approval{
		"get": {Hash: "h", Props: []string{"repo", "n"}}, "whoami": {Hash: "h"},
		"unlisted": {Hash: "h", Props: []string{"old"}}, // approved once, in no policy list now
	}); err != nil {
		t.Fatal(err)
	}
	notes := pinNotes()
	if len(notes) != 2 || !strings.Contains(notes[0], `"old"`) || !strings.Contains(notes[1], `"reop"`) {
		t.Errorf("notes %q: want one for old and one for reop", notes)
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

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

// rotating is the n-th answer of an authorization server that replaces both tokens on every use.
func rotating(r *http.Request, n int32) (*http.Response, error) {
	return answer(r, http.StatusOK, fmt.Sprintf(`{"access_token":"A%d","token_type":"bearer","expires_in":3600,"refresh_token":"R%d"}`, n, n)), nil
}

// slowStore is a token store whose writes take a while.
type slowStore struct {
	*memStore
	d time.Duration
}

func (s slowStore) Set(n, v string) error {
	time.Sleep(s.d)
	return s.memStore.Set(n, v)
}

// refreshSession is a served gateway for alpha, logged in with A0 and R0, whose token requests go to as.
type refreshSession struct {
	t        *testing.T
	st       *memStore
	live     *Live
	in       *syncBuffer
	events   *io.PipeWriter
	requests atomic.Int32
}

// serveRefresh starts the session. issued is when A0, valid for an hour, was issued; save delays each store write.
func serveRefresh(t *testing.T, issued time.Time, save time.Duration,
	as func(r *http.Request, n int32) (*http.Response, error)) *refreshSession {
	t.Helper()
	rs := &refreshSession{t: t, st: &memStore{m: map[string]string{}}, in: &syncBuffer{}}
	s := server("alpha")
	if err := mcpauth.Save(rs.st, "alpha", mcpauth.Record{URL: s.Auth.URL, TokenEndpoint: "https://as.example.com/token",
		AccessToken: "A0", RefreshToken: "R0", Issued: issued, Expiry: issued.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) { return as(r, rs.requests.Add(1)) })}
	dir := t.TempDir()
	rf := &mcpauth.Refresher{Store: slowStore{rs.st, save}, StateDir: dir, Now: time.Now, HTTP: c}
	p, err := Prepare(context.Background(), dir, repo.SlugFor("/r/s"), []Server{s}, false, false, rf, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	p.Config.Session, p.Config.Route, p.retry = "s", "docker", 10*time.Millisecond
	pr, pw := io.Pipe()
	rs.events = pw
	if rs.live, err = p.Serve(rs.in, pr, func(string) {}); err != nil {
		t.Fatal(err)
	}
	return rs
}

// refused reports a 401 for alpha's token of generation gen, and returns once the recorder has handled it.
func (rs *refreshSession) refused(gen int) {
	rs.t.Helper()
	for _, line := range []string{fmt.Sprintf(`{"event":"token","server":"alpha","gen":%d}`+"\n", gen), "\n"} {
		if _, err := io.WriteString(rs.events, line); err != nil {
			rs.t.Fatal(err)
		}
	}
}

// tokens are the token lines the gateway got.
func (rs *refreshSession) tokens() []string {
	return strings.Split(strings.TrimSuffix(rs.in.String(), "\n"), "\n")[1:]
}

func (rs *refreshSession) waitTokens(n int) {
	rs.t.Helper()
	for end := time.Now().Add(5 * time.Second); len(rs.tokens()) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			rs.t.Fatalf("token lines %q, want %d", rs.tokens(), n)
		}
	}
}

func (rs *refreshSession) stop() []string {
	_ = rs.events.Close()
	return rs.live.Stop()
}

// A session that ends while the authorization server answers, or while the answer is written, keeps the login.
func TestStopKeepsTheRotatedToken(t *testing.T) {
	for name, save := range map[string]time.Duration{"slow answer": 0, "slow save": 100 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			reached := make(chan struct{})
			rs := serveRefresh(t, time.Now(), save, func(r *http.Request, n int32) (*http.Response, error) {
				close(reached) // the server has replaced R0 with R1 from here on
				select {
				case <-time.After(100 * time.Millisecond):
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				return rotating(r, n)
			})
			rs.refused(1)
			<-reached
			rs.stop()
			if r, _, _ := mcpauth.Load(rs.st, "alpha"); r.RefreshToken != "R1" {
				t.Errorf("the store holds %s; the server now takes only R1", r.RefreshToken)
			}
		})
	}
}

func TestLate401CausesNoRefresh(t *testing.T) {
	rs := serveRefresh(t, time.Now(), 0, rotating)
	rs.refused(1)
	rs.waitTokens(2)
	rs.refused(1) // the token A0, already replaced
	time.Sleep(50 * time.Millisecond)
	if n := rs.requests.Load(); n != 1 {
		t.Errorf("%d requests after a late 401, want 1", n)
	}
	rs.refused(2)
	rs.stop()
	if got := rs.tokens(); rs.requests.Load() != 2 || !slices.Equal(got, []string{"alpha A0", "alpha A1", "alpha A2"}) {
		t.Errorf("%d requests, token lines %q", rs.requests.Load(), got)
	}
}

func TestSeveral401sCauseOneRefresh(t *testing.T) {
	release := make(chan struct{})
	rs := serveRefresh(t, time.Now(), 0, func(r *http.Request, n int32) (*http.Response, error) {
		<-release
		return rotating(r, n)
	})
	for range 8 {
		rs.refused(1)
	}
	close(release)
	rs.stop()
	if got := rs.tokens(); rs.requests.Load() != 1 || !slices.Equal(got, []string{"alpha A0", "alpha A1"}) {
		t.Errorf("%d requests, token lines %q", rs.requests.Load(), got)
	}
}

func TestFailedScheduledRefreshIsRetried(t *testing.T) {
	// Past 80% of the lifetime with more than the margin left: the schedule refreshes after its least wait.
	rs := serveRefresh(t, time.Now().Add(-50*time.Minute), 0, func(r *http.Request, n int32) (*http.Response, error) {
		if n == 1 {
			return nil, errors.New("no such host")
		}
		return rotating(r, n)
	})
	rs.waitTokens(2)
	if failed := rs.stop(); len(failed) != 0 || rs.requests.Load() != 2 {
		t.Errorf("Stop: %q after %d requests", failed, rs.requests.Load())
	}
}

func TestRefusedRefreshNamesLogin(t *testing.T) {
	rs := serveRefresh(t, time.Now(), 0, func(r *http.Request, _ int32) (*http.Response, error) {
		return answer(r, http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
	})
	rs.refused(1)
	failed := rs.stop()
	if rs.requests.Load() != 1 || len(failed) != 1 || !strings.Contains(failed[0], "emu mcp login alpha") {
		t.Errorf("Stop: %q after %d requests", failed, rs.requests.Load())
	}
}

func TestNoRefreshAfterStop(t *testing.T) {
	rs := serveRefresh(t, time.Now(), 0, rotating)
	rs.stop()
	rs.live.requested("alpha", 1)
	time.Sleep(50 * time.Millisecond)
	if n := rs.requests.Load(); n != 0 {
		t.Errorf("%d requests after Stop", n)
	}
}
