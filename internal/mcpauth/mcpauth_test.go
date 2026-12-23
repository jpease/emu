package mcpauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpease/emu/internal/secretstore"
)

const (
	fakeAccess  = "FAKE-ACCESS-TOKEN-1"
	fakeAccess2 = "FAKE-ACCESS-TOKEN-2"
	fakeRefresh = "FAKE-REFRESH-TOKEN-1"
	resourceURL = "https://example.com/mcp"
	issuerURL   = "https://example.com/as"
)

// fakeAS plays the MCP server and its authorization server on one TLS listener, reached as example.com.
type fakeAS struct {
	srv        *httptest.Server
	cimd       bool
	dcr        bool
	wrongIss   bool
	header401  bool
	resource   string
	issuer     string
	refreshes  atomic.Int32
	invalid    bool
	revoked    atomic.Int32
	mu         sync.Mutex
	challenge  string
	clientID   string
	refreshTok string
	stateDir   string
	clients    map[string][]string // registered client_id to its redirect_uris
}

func newFake(t *testing.T) *fakeAS {
	f := &fakeAS{resource: resourceURL, issuer: issuerURL, refreshTok: fakeRefresh, stateDir: t.TempDir(),
		clients: map[string][]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		if f.header401 {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://example.com/meta/res", scope="issues:read"`)
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	res := func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": f.resource, "authorization_servers": []string{f.issuer}})
	}
	mux.HandleFunc("/meta/res", res)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		if f.header401 {
			http.NotFound(w, r)
			return
		}
		res(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server/as", func(w http.ResponseWriter, _ *http.Request) {
		m := map[string]any{"issuer": issuerURL, "authorization_endpoint": "https://example.com/as/authorize",
			"token_endpoint": "https://example.com/as/token", "revocation_endpoint": "https://example.com/as/revoke",
			"code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true,
			"client_id_metadata_document_supported": f.cimd}
		if f.dcr {
			m["registration_endpoint"] = "https://example.com/as/register"
		}
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("/as/register", func(w http.ResponseWriter, r *http.Request) {
		var reg struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reg)
		f.mu.Lock()
		defer f.mu.Unlock()
		id := fmt.Sprintf("dcr-client-%d", len(f.clients)+1)
		f.clients[id] = reg.RedirectURIs
		_ = json.NewEncoder(w).Encode(map[string]string{"client_id": id})
	})
	mux.HandleFunc("/as/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("resource") != resourceURL {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		if f.dcr && !slices.Contains(f.clients[q.Get("client_id")], q.Get("redirect_uri")) {
			f.mu.Unlock()
			http.Error(w, "Unregistered redirect_uri", http.StatusBadRequest)
			return
		}
		f.challenge, f.clientID = q.Get("code_challenge"), q.Get("client_id")
		f.mu.Unlock()
		iss := issuerURL
		if f.wrongIss {
			iss = "https://evil.example.com"
		}
		v := url.Values{"code": {"the-code"}, "state": {q.Get("state")}, "iss": {iss}}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+v.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/as/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge ||
				r.Form.Get("resource") != resourceURL {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fakeAccess, "token_type": "Bearer",
				"expires_in": 3600, "refresh_token": fakeRefresh, "scope": "issues:read"})
		case "refresh_token":
			f.refreshes.Add(1)
			time.Sleep(20 * time.Millisecond)
			if f.invalid || r.Form.Get("refresh_token") != f.refreshTok {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			f.refreshTok = "FAKE-REFRESH-TOKEN-2"
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fakeAccess2, "token_type": "bearer",
				"expires_in": 3600, "refresh_token": f.refreshTok})
		}
	})
	mux.HandleFunc("/as/revoke", func(_ http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("token") == fakeRefresh {
			f.revoked.Add(1)
		}
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// client reaches example.com at the fake, and any other address as itself (the loopback callback).
func (f *fakeAS) client(follow bool) *http.Client {
	c := *f.srv.Client() // a copy: the server hands out one shared client
	tr := c.Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "example.com:") {
			addr = f.srv.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	c.Transport = tr
	if !follow {
		c.CheckRedirect = sameHostRedirects
	}
	return &c
}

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

func (f *fakeAS) login() (*Login, *[]string) {
	var shown []string
	browser := f.client(true)
	return &Login{
		HTTP: f.client(false),
		Confirm: func(host string, scopes []string) error {
			shown = append(shown, host+" "+strings.Join(scopes, ","))
			return nil
		},
		Open: func(u string) error {
			go func() {
				if resp, err := browser.Get(u); err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
		Now:      time.Now,
		StateDir: f.stateDir,
		Wait:     5 * time.Second,
	}, &shown
}

var server = Server{Name: "tracker", URL: resourceURL}

// noToken fails when s holds a fake token.
func noToken(t *testing.T, what, s string) {
	t.Helper()
	for _, tok := range []string{fakeAccess, fakeAccess2, fakeRefresh, "the-code"} {
		if strings.Contains(s, tok) {
			t.Errorf("%s holds a token: %s", what, s)
		}
	}
}

func TestLoginCIMDThroughChallenge(t *testing.T) {
	f := newFake(t)
	f.cimd, f.header401 = true, true
	l, shown := f.login()
	st := &memStore{m: map[string]string{}}
	r, err := l.Run(context.Background(), st, server)
	if err != nil {
		t.Fatal(err)
	}
	if r.AccessToken != fakeAccess || r.RefreshToken != fakeRefresh || r.Issuer != issuerURL || r.ClientID != ClientMetadataURL {
		t.Errorf("record = %+v", r)
	}
	if f.clientID != ClientMetadataURL {
		t.Errorf("client_id sent = %q", f.clientID)
	}
	if strings.Join(*shown, "|") != "example.com issues:read" {
		t.Errorf("shown before the browser: %q", *shown)
	}
	got, ok, err := Load(st, "tracker")
	if err != nil || !ok || got.AccessToken != fakeAccess || Void(got, server) != "" {
		t.Errorf("stored = %+v %v %v", got, ok, err)
	}
	for k := range st.m {
		if k != VarName("tracker") {
			t.Errorf("unexpected store entry %s", k)
		}
	}
}

func TestLoginDCRThroughWellKnownWithPolicyScopes(t *testing.T) {
	f := newFake(t)
	f.dcr = true
	l, shown := f.login()
	st := &memStore{m: map[string]string{}}
	s := server
	s.Scopes = []string{"a", "b"}
	r, err := l.Run(context.Background(), st, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.ClientID != "dcr-client-1" || f.clientID != "dcr-client-1" {
		t.Errorf("client = %q / %q", r.ClientID, f.clientID)
	}
	if (*shown)[0] != "example.com a,b" {
		t.Errorf("shown %q", *shown)
	}
	if got, _, err := Load(st, "tracker"); err != nil || got.ClientID != "dcr-client-1" {
		t.Errorf("stored client = %q %v", got.ClientID, err)
	}
}

func TestLoginRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*fakeAS, *Server)
		want string
	}{
		"wrong iss":       {func(f *fakeAS, _ *Server) { f.cimd, f.wrongIss = true, true }, "not redeemed"},
		"resource":        {func(f *fakeAS, _ *Server) { f.cimd, f.resource = true, "https://example.com/other" }, "not the policy url"},
		"policy issuer":   {func(f *fakeAS, s *Server) { f.cimd, s.Issuer = true, "https://auth.example.com" }, "not the policy issuer"},
		"no registration": {func(*fakeAS, *Server) {}, "neither Client ID Metadata Documents"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			s := server
			c.set(f, &s)
			l, _ := f.login()
			st := &memStore{m: map[string]string{}}
			_, err := l.Run(context.Background(), st, s)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			noToken(t, "error", err.Error())
			if _, ok, _ := Load(st, "tracker"); ok {
				t.Error("a record was stored")
			}
		})
	}
}

func TestLoginRefusesChangedIssuerWithoutFlag(t *testing.T) {
	f := newFake(t)
	f.cimd = true
	st := &memStore{m: map[string]string{}}
	_ = Save(st, "tracker", Record{URL: resourceURL, Issuer: "https://old.example.com", AccessToken: "x"})
	l, _ := f.login()
	if _, err := l.Run(context.Background(), st, server); err == nil || !strings.Contains(err.Error(), "--new-issuer") {
		t.Fatalf("err = %v", err)
	}
	l.NewIssuer = true
	if _, err := l.Run(context.Background(), st, server); err != nil {
		t.Fatal(err)
	}
}

func loggedIn(t *testing.T, issued time.Time) *memStore {
	t.Helper()
	st := &memStore{m: map[string]string{}}
	if err := Save(st, "tracker", Record{URL: resourceURL, Issuer: issuerURL, TokenEndpoint: "https://example.com/as/token",
		RevocationEndpoint: "https://example.com/as/revoke", ClientID: ClientMetadataURL, AccessToken: fakeAccess,
		RefreshToken: fakeRefresh, Issued: issued, Expiry: issued.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRefresh(t *testing.T) {
	f := newFake(t)
	now := time.Now()
	st := loggedIn(t, now)
	rf := &Refresher{HTTP: f.client(false), Store: st, StateDir: t.TempDir(), Now: time.Now}
	r, err := rf.Fresh(context.Background(), server, "")
	if err != nil || r.AccessToken != fakeAccess || f.refreshes.Load() != 0 {
		t.Fatalf("fresh token refreshed: %v %v", err, f.refreshes.Load())
	}
	if d := DueAt(r); d.Sub(now) < 47*time.Minute || d.Sub(now) > 49*time.Minute {
		t.Errorf("DueAt = %v after issue", d.Sub(now))
	}
	// Two processes see the same refused token: one refresh.
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := rf.Fresh(context.Background(), server, fakeAccess)
			if err != nil || r.AccessToken != fakeAccess2 {
				t.Errorf("refresh: %v %q", err, r.AccessToken)
			}
		}()
	}
	wg.Wait()
	if n := f.refreshes.Load(); n != 1 {
		t.Errorf("%d refresh requests, want 1", n)
	}
	got, _, _ := Load(st, "tracker")
	if got.RefreshToken != "FAKE-REFRESH-TOKEN-2" {
		t.Errorf("rotated refresh token not stored: %q", got.RefreshToken)
	}
	fi, err := os.Stat(filepath.Join(rf.StateDir, "mcp", "tokens"))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("lock dir: %v %v", fi, err)
	}
}

func TestRefreshInvalidGrant(t *testing.T) {
	f := newFake(t)
	f.invalid = true
	st := loggedIn(t, time.Now().Add(-2*time.Hour))
	rf := &Refresher{HTTP: f.client(false), Store: st, StateDir: t.TempDir(), Now: time.Now}
	_, err := rf.Fresh(context.Background(), server, "")
	if !errors.Is(err, ErrNeedsLogin) {
		t.Fatalf("err = %v", err)
	}
	noToken(t, "error", err.Error())
	r, _, _ := Load(st, "tracker")
	if !r.NeedsLogin || r.AccessToken != "" || r.RefreshToken != "" || Void(r, server) == "" {
		t.Errorf("record after invalid_grant: %+v", r)
	}
}

func TestVoidOnPolicyChange(t *testing.T) {
	r := Record{URL: resourceURL, Issuer: issuerURL, AccessToken: "x"}
	for _, s := range []Server{{URL: "https://example.com/other"}, {URL: resourceURL, Issuer: "https://a.example.com"}} {
		if Void(r, s) == "" {
			t.Errorf("record not void for %+v", s)
		}
	}
}

func TestLogoutRevokes(t *testing.T) {
	f := newFake(t)
	st := loggedIn(t, time.Now())
	had, err := Logout(context.Background(), f.client(false), st, t.TempDir(), "tracker")
	if err != nil || !had || f.revoked.Load() != 1 {
		t.Fatalf("logout: %v %v %d", had, err, f.revoked.Load())
	}
	if _, ok, _ := Load(st, "tracker"); ok {
		t.Error("record still loads after logout")
	}
}

func TestHTTPClientRefusals(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	err := getJSON(context.Background(), NewHTTPClient(), fmt.Sprintf("https://localhost:%d/x", port), &struct{}{})
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("private address: %v", err)
	}
	for _, u := range []string{"http://example.com/x", "https://127.0.0.1/x", "https://[::1]/x", "https://u@example.com/x"} {
		if _, err := CheckFetchURL(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	a, _ := url.Parse("https://example.com/a")
	b, _ := url.Parse("https://other.example.com/b")
	if sameHostRedirects(&http.Request{URL: b}, []*http.Request{{URL: a}}) == nil {
		t.Error("cross-host redirect followed")
	}
}

func TestParseChallenge(t *testing.T) {
	c := parseChallenge(`Bearer realm="x", resource_metadata="https://h/m", scope="a b"`)
	if c.metadata != "https://h/m" || c.scope != "a b" {
		t.Errorf("%+v", c)
	}
	if parseChallenge(`Basic resource_metadata="x"`).metadata != "" {
		t.Error("non-Bearer challenge read")
	}
}

func TestPlainStore(t *testing.T) {
	dir := t.TempDir()
	p := PlainStore{Path: filepath.Join(dir, "tokens.env")}
	if err := Save(p, "a-b", Record{URL: resourceURL, AccessToken: fakeAccess}); err != nil {
		t.Fatal(err)
	}
	r, ok, err := Load(p, "a-b")
	if err != nil || !ok || r.AccessToken != fakeAccess {
		t.Fatalf("%+v %v %v", r, ok, err)
	}
	fi, _ := os.Stat(p.Path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := p.Set(VarName("a-b"), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Load(p, "a-b"); ok {
		t.Error("cleared record loads")
	}
}

func TestOpenStorePlainWhileEnvIsPlain(t *testing.T) {
	excludeFromBackup = func(string) {}
	state := t.TempDir()
	st, err := OpenStore(state, filepath.Join(t.TempDir(), "env"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.(PlainStore); !ok {
		t.Errorf("store = %T", st)
	}
	fi, err := os.Stat(filepath.Join(state, "mcp"))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("mcp dir: %v %v", fi, err)
	}
}

func TestEncryptOnceTakesAnotherProcessesStore(t *testing.T) {
	other := errors.New("dotenvx is missing")
	for give, want := range map[error]error{
		nil: nil,
		fmt.Errorf("tokens.env is %w", secretstore.ErrAlreadyEncrypted): nil,
		other: other,
	} {
		if err := encryptOnce(func() error { return give }); !errors.Is(err, want) {
			t.Errorf("encryptOnce(%v) = %v", give, err)
		}
	}
}

func TestClientMetadataDocument(t *testing.T) {
	b, err := os.ReadFile("../../docs/mcp-client.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		ClientID      string   `json:"client_id"`
		RedirectURIs  []string `json:"redirect_uris"`
		GrantTypes    []string `json:"grant_types"`
		ResponseTypes []string `json:"response_types"`
		AuthMethod    string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if d.ClientID != ClientMetadataURL || d.AuthMethod != "none" ||
		strings.Join(d.GrantTypes, ",") != "authorization_code,refresh_token" || strings.Join(d.ResponseTypes, ",") != "code" {
		t.Errorf("document = %+v", d)
	}
	if len(d.RedirectURIs) == 0 {
		t.Error("no redirect_uris")
	}
	for _, r := range d.RedirectURIs {
		u, err := url.Parse(r)
		if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || u.Port() != "" {
			t.Errorf("redirect %q is not a portless loopback URI", r)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

// heldRefresh starts a refresh of the stored login's access token stale and leaves its token request open: release
// answers it, and done closes when the refresh has returned.
func heldRefresh(st SecretStore, stateDir, stale string, status int, body string) (release func(), done <-chan struct{}) {
	started, open, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	rf := &Refresher{Store: st, StateDir: stateDir, Now: time.Now, HTTP: &http.Client{Transport: roundTrip(
		func(r *http.Request) (*http.Response, error) {
			close(started)
			<-open
			return answer(r, status, body), nil
		})}}
	go func() { _, _ = rf.Fresh(context.Background(), server, stale); close(finished) }()
	<-started
	return func() { close(open) }, finished
}

const refreshedBody = `{"access_token":"NEW","token_type":"bearer","refresh_token":"NEW-R","expires_in":3600}`

func TestLogoutDuringRefresh(t *testing.T) {
	st, dir := loggedIn(t, time.Now()), t.TempDir()
	release, refreshed := heldRefresh(st, dir, fakeAccess, http.StatusOK, refreshedBody)
	var revoked string
	revoke := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		revoked = r.FormValue("token")
		return answer(r, http.StatusOK, ""), nil
	})}
	loggedOut := make(chan struct{})
	go func() { _, _ = Logout(context.Background(), revoke, st, dir, "tracker"); close(loggedOut) }()
	time.Sleep(50 * time.Millisecond) // a logout that takes the lock is still waiting here
	release()
	<-refreshed
	<-loggedOut
	if r, ok, _ := Load(st, "tracker"); ok {
		t.Errorf("after the logout the store holds the login %q", r.RefreshToken)
	}
	if revoked != "NEW-R" {
		t.Errorf("revoked %q, want NEW-R", revoked)
	}
}

func TestLoginDuringRefresh(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"refresh succeeds": {http.StatusOK, refreshedBody},
		"invalid_grant":    {http.StatusBadRequest, `{"error":"invalid_grant"}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.cimd = true
			st := &memStore{m: map[string]string{}}
			if err := Save(st, "tracker", Record{URL: resourceURL, Issuer: issuerURL, TokenEndpoint: "https://example.com/as/token",
				ClientID: ClientMetadataURL, AccessToken: "OLD", RefreshToken: "OLD-R"}); err != nil {
				t.Fatal(err)
			}
			release, refreshed := heldRefresh(st, f.stateDir, "OLD", c.status, c.body)
			l, _ := f.login()
			redeemed := make(chan struct{})
			through := l.HTTP.Transport
			l.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				resp, err := through.RoundTrip(r)
				if r.URL.Path == "/as/token" {
					close(redeemed)
				}
				return resp, err
			})
			done := make(chan error, 1)
			go func() { _, err := l.Run(context.Background(), st, server); done <- err }()
			<-redeemed
			time.Sleep(50 * time.Millisecond) // a login that takes the lock is still waiting here
			release()
			<-refreshed
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if r, _, _ := Load(st, "tracker"); r.RefreshToken != fakeRefresh || r.NeedsLogin {
				t.Errorf("the store holds %q (needs login %v), not the new login", r.RefreshToken, r.NeedsLogin)
			}
		})
	}
}

// A server that compares callback URLs exactly takes each login's, since each registers its own.
func TestSecondLoginRegistersItsCallback(t *testing.T) {
	f := newFake(t)
	f.dcr = true
	l, _ := f.login()
	st := &memStore{m: map[string]string{}}
	for i := range 2 {
		if _, err := l.Run(context.Background(), st, server); err != nil {
			t.Fatalf("login %d: %v", i+1, err)
		}
	}
	if len(f.clients) != 2 {
		t.Errorf("%d registrations, want 2", len(f.clients))
	}
}
