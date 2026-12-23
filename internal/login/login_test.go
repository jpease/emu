package login

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// jwt is an unsigned token with claims; only the payload is read.
func jwt(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".c2ln"
}

func idToken(account string) string {
	return jwt(map[string]any{"email": "o@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": account}})
}

func accessToken(tag string, exp time.Time) string {
	return jwt(map[string]any{"exp": exp.Unix(), "tag": tag})
}

// stored is a store's credential for account, its access token expiring at exp.
func stored(account, refresh string, exp time.Time) []byte {
	b, _ := json.Marshal(codexAuth{AuthMode: "chatgpt", Tokens: codexTokens{IDToken: idToken(account),
		AccessToken: accessToken("old", exp), RefreshToken: refresh, AccountID: account}, LastRefresh: t0.Add(-time.Hour)})
	return b
}

// newStore makes a store holding cred, pinned to account.
func newStore(t *testing.T, cred []byte, account string) Store {
	t.Helper()
	s := Open(t.TempDir(), "codex")
	if err := s.ensureDir(); err != nil {
		t.Fatal(err)
	}
	if cred != nil {
		if err := s.writeCred(cred); err != nil {
			t.Fatal(err)
		}
		if err := s.writePin(account); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// authServer is a fake issuer: handler answers each request, and every request is recorded.
type authServer struct {
	*httptest.Server
	paths []string
	forms []url.Values
	jsons []map[string]string
}

func newAuthServer(t *testing.T, handler func(w http.ResponseWriter, path string, n int)) (*authServer, codex) {
	t.Helper()
	a := &authServer{}
	var n atomic.Int32
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		a.paths = append(a.paths, r.URL.Path)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			f, _ := url.ParseQuery(string(b))
			a.forms = append(a.forms, f)
		} else {
			m := map[string]string{}
			_ = json.Unmarshal(b, &m)
			a.jsons = append(a.jsons, m)
		}
		handler(w, r.URL.Path, int(n.Add(1)))
	}))
	t.Cleanup(a.Close)
	return a, codex{issuer: a.URL, sleep: func(context.Context, time.Duration) error { return nil }}
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readCred(t *testing.T, s Store) []byte {
	t.Helper()
	b, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The session's auth.json carries the access token and the account only: auth_mode chatgptAuthTokens, an empty
// refresh token, and neither the stored refresh token nor the real id_token anywhere in it.
func TestSessionFileHasNoRefreshToken(t *testing.T) {
	cred := stored("acct-1", "rt-SECRET", t0.Add(24*time.Hour))
	files, err := newCodex().Session(cred, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "codex-auth.json" || files[0].Home != ".codex/auth.json" {
		t.Fatalf("files %+v", files)
	}
	out := string(files[0].Data)
	if strings.Contains(out, "rt-SECRET") || strings.Contains(out, idToken("acct-1")) {
		t.Errorf("session file holds the refresh token or the real id_token:\n%s", out)
	}
	var a codexAuth
	if err := json.Unmarshal(files[0].Data, &a); err != nil {
		t.Fatal(err)
	}
	if a.AuthMode != "chatgptAuthTokens" || a.Tokens.RefreshToken != "" || a.Tokens.AccountID != "acct-1" ||
		a.Tokens.AccessToken != accessToken("old", t0.Add(24*time.Hour)) || a.Tokens.IDToken != a.Tokens.AccessToken {
		t.Errorf("session auth %+v", a)
	}
	if !strings.Contains(out, `"OPENAI_API_KEY": null`) {
		t.Errorf("OPENAI_API_KEY not null:\n%s", out)
	}
}

// Staged files are created fresh, world-readable for the session's user, and only under their plain names.
func TestStage(t *testing.T) {
	dir := t.TempDir()
	if err := Stage(dir, []SessionFile{{Link: Link{Name: "a.json"}, Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "a.json"))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("staged file %v, %v", fi, err)
	}
	if err := Stage(dir, []SessionFile{{Link: Link{Name: "a.json"}}}); err == nil {
		t.Error("staged over an existing file")
	}
	if err := Stage(dir, []SessionFile{{Link: Link{Name: "../x"}}}); err == nil {
		t.Error("staged outside the directory")
	}
}

// A token that outlives the deadline plus Margin is used as it is: no request.
func TestPrepareNoRefreshNeeded(t *testing.T) {
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) { answer(w, 500, nil) })
	s := newStore(t, stored("acct-1", "rt-1", t0.Add(10*time.Hour)), "acct-1")
	prep, ok, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour))
	if err != nil || !ok || len(srv.paths) != 0 || len(prep.Notes) != 0 {
		t.Fatalf("ok %v err %v requests %q notes %q", ok, err, srv.paths, prep.Notes)
	}
}

// A token expiring before the deadline plus Margin is refreshed with codex's request, the new tokens are written back
// (a rotated refresh token included), and the session gets the new access token.
func TestPrepareRefreshes(t *testing.T) {
	newAccess := accessToken("new", t0.Add(20*time.Hour))
	srv, p := newAuthServer(t, func(w http.ResponseWriter, path string, _ int) {
		answer(w, 200, map[string]string{"access_token": newAccess, "refresh_token": "rt-2", "id_token": idToken("acct-1")})
	})
	s := newStore(t, stored("acct-1", "rt-1", t0.Add(time.Hour)), "acct-1")
	prep, ok, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour))
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	if len(srv.paths) != 1 || srv.paths[0] != "/oauth/token" {
		t.Fatalf("requests %q", srv.paths)
	}
	if j := srv.jsons[0]; j["grant_type"] != "refresh_token" || j["refresh_token"] != "rt-1" || j["client_id"] != codexClientID {
		t.Errorf("refresh request %q", j)
	}
	var a codexAuth
	_ = json.Unmarshal(readCred(t, s), &a)
	if a.Tokens.AccessToken != newAccess || a.Tokens.RefreshToken != "rt-2" || !a.LastRefresh.Equal(t0) {
		t.Errorf("stored after refresh %+v", a)
	}
	if !strings.Contains(string(prep.Files[0].Data), newAccess) || strings.Contains(string(prep.Files[0].Data), "rt-2") {
		t.Errorf("session file %s", prep.Files[0].Data)
	}
	if !prep.Cred.Expires.Equal(t0.Add(20 * time.Hour)) {
		t.Errorf("expires %v", prep.Cred.Expires)
	}
}

// A failed refresh keeps the store as it was. While the old token outlives now plus Margin the session starts on it
// with a note naming the expiry; once it has expired the session is refused, naming emu login add.
func TestPrepareFailedRefresh(t *testing.T) {
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) {
		answer(w, 401, map[string]any{"error": map[string]string{"code": "refresh_token_expired"}})
	})
	old := stored("acct-1", "rt-1", t0.Add(2*time.Hour))
	s := newStore(t, old, "acct-1")
	prep, ok, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour))
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	if len(prep.Notes) != 2 || !strings.Contains(prep.Notes[0], "could not refresh") || !strings.Contains(prep.Notes[0], "refresh token has expired") ||
		!strings.Contains(prep.Notes[1], "before this session's deadline") {
		t.Errorf("notes %q", prep.Notes)
	}
	if !bytes.Equal(readCred(t, s), old) {
		t.Error("a failed refresh changed the store")
	}

	expired := stored("acct-1", "rt-1", t0.Add(-time.Minute))
	s = newStore(t, expired, "acct-1")
	if _, _, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour)); err == nil ||
		!strings.Contains(err.Error(), "has expired") || !strings.Contains(err.Error(), "emu login add codex") {
		t.Errorf("expired token with a failed refresh: %v", err)
	}
	if !bytes.Equal(readCred(t, s), expired) {
		t.Error("a failed refresh changed the store")
	}
}

// A refresh whose id_token names another account than the pin is refused and not written; a store whose content
// names another account than its pin is refused outright.
func TestPreparePinMismatch(t *testing.T) {
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) {
		answer(w, 200, map[string]string{"access_token": accessToken("evil", t0.Add(20*time.Hour)), "id_token": idToken("acct-2")})
	})
	expired := stored("acct-1", "rt-1", t0.Add(-time.Minute))
	s := newStore(t, expired, "acct-1")
	if _, _, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour)); err == nil || !strings.Contains(err.Error(), "account") {
		t.Errorf("refresh for another account: %v", err)
	}
	if !bytes.Equal(readCred(t, s), expired) {
		t.Error("a refresh for another account was written")
	}

	s = newStore(t, stored("acct-2", "rt-1", t0.Add(20*time.Hour)), "acct-1")
	if _, _, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour)); err == nil || !strings.Contains(err.Error(), "another account") {
		t.Errorf("store for another account than its pin: %v", err)
	}
}

// A failed write-back leaves the old credential in place, removes its temp file, and still gives the session the
// new token with a note that the stored refresh token may be spent.
func TestWriteBackAtomic(t *testing.T) {
	newAccess := accessToken("new", t0.Add(20*time.Hour))
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) {
		answer(w, 200, map[string]string{"access_token": newAccess, "refresh_token": "rt-2"})
	})
	old := stored("acct-1", "rt-1", t0.Add(time.Hour))
	s := newStore(t, old, "acct-1")
	rename = func(string, string) error { return errors.New("disk full") }
	t.Cleanup(func() { rename = os.Rename })
	prep, ok, err := Prepare(context.Background(), s, p, srv.Client(), t0, t0.Add(8*time.Hour))
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	if !bytes.Equal(readCred(t, s), old) {
		t.Error("a failed write changed the stored credential")
	}
	if len(prep.Notes) == 0 || !strings.Contains(prep.Notes[0], "could not save") || !strings.Contains(string(prep.Files[0].Data), newAccess) {
		t.Errorf("notes %q, file %s", prep.Notes, prep.Files[0].Data)
	}
	ents, _ := os.ReadDir(s.Dir())
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

// Symlinks are refused everywhere in the store: the credential, the pin, the lock, the store directory and its
// parent. Nothing is read or written through them, and a link's target is left as it was.
func TestStoreRefusesSymlinks(t *testing.T) {
	cred := stored("acct-1", "rt-1", t0.Add(20*time.Hour))
	for _, name := range []string{credFile, pinFile, lockFile} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t, cred, "acct-1")
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("theirs"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(s.Dir(), name)
			_ = os.Remove(p)
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			_, _, err := Prepare(context.Background(), s, newCodex(), nil, t0, t0.Add(time.Hour))
			if err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Errorf("Prepare through a symlinked %s: %v", name, err)
			}
			if name != lockFile {
				if err := s.writeFile(name, []byte("ours")); err == nil || !strings.Contains(err.Error(), "symbolic link") {
					t.Errorf("write through a symlinked %s: %v", name, err)
				}
			}
			if b, _ := os.ReadFile(target); string(b) != "theirs" {
				t.Errorf("the link's target became %q", b)
			}
		})
	}
	t.Run("dir", func(t *testing.T) {
		real := newStore(t, cred, "acct-1")
		state := t.TempDir()
		if err := os.Mkdir(filepath.Join(state, storesDir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real.Dir(), filepath.Join(state, storesDir, "codex")); err != nil {
			t.Fatal(err)
		}
		s := Open(state, "codex")
		if _, err := s.Exists(); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("symlinked store directory: %v", err)
		}
		if _, err := s.Read(); err == nil {
			t.Error("read through a symlinked store directory")
		}
	})
}

// A hard-linked credential, one open to other users, or a store directory open to them is refused.
func TestStoreRefusesLinksAndModes(t *testing.T) {
	cred := stored("acct-1", "rt-1", t0.Add(20*time.Hour))
	s := newStore(t, cred, "acct-1")
	if err := os.Link(filepath.Join(s.Dir(), credFile), filepath.Join(t.TempDir(), "hard")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(); err == nil || !strings.Contains(err.Error(), "links") {
		t.Errorf("hard-linked credential: %v", err)
	}

	s = newStore(t, cred, "acct-1")
	if err := os.Chmod(filepath.Join(s.Dir(), credFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Errorf("world-readable credential: %v", err)
	}

	s = newStore(t, cred, "acct-1")
	if err := os.Chmod(s.Dir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Errorf("group-readable store: %v", err)
	}
}

// The device login: a user code is requested and shown, the token endpoint is polled while it answers 403, and the
// authorization code is exchanged with its verifier for tokens, which are stored with the id_token's account as the
// pin. The store's files are owner-only.
func TestAddDeviceLogin(t *testing.T) {
	access := accessToken("a", t0.Add(10*time.Hour))
	srv, p := newAuthServer(t, func(w http.ResponseWriter, path string, n int) {
		switch {
		case path == "/api/accounts/deviceauth/usercode":
			answer(w, 200, map[string]string{"device_auth_id": "dev-1", "user_code": "ABCD-1234", "interval": "1"})
		case path == "/api/accounts/deviceauth/token" && n < 4:
			answer(w, 403, map[string]string{"error": "authorization_pending"})
		case path == "/api/accounts/deviceauth/token":
			answer(w, 200, map[string]string{"authorization_code": "code-1", "code_verifier": "ver-1"})
		case path == "/oauth/token":
			answer(w, 200, map[string]string{"id_token": idToken("acct-9"), "access_token": access, "refresh_token": "rt-9"})
		default:
			answer(w, 404, nil)
		}
	})
	s := newStore(t, nil, "")
	var out bytes.Buffer
	cred, err := Add(context.Background(), s, p, srv.Client(), &out, t0)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Account != "acct-9" || cred.Email != "o@example.com" || !strings.Contains(out.String(), "ABCD-1234") ||
		!strings.Contains(out.String(), srv.URL+"/codex/device") {
		t.Errorf("cred %+v, prompt %q", cred, out.String())
	}
	if want := []string{"/api/accounts/deviceauth/usercode", "/api/accounts/deviceauth/token", "/api/accounts/deviceauth/token",
		"/api/accounts/deviceauth/token", "/oauth/token"}; strings.Join(srv.paths, " ") != strings.Join(want, " ") {
		t.Errorf("requests %q", srv.paths)
	}
	f := srv.forms[0]
	if f.Get("grant_type") != "authorization_code" || f.Get("code") != "code-1" || f.Get("code_verifier") != "ver-1" ||
		f.Get("redirect_uri") != srv.URL+"/deviceauth/callback" || f.Get("client_id") != codexClientID {
		t.Errorf("exchange form %q", f)
	}
	if pin, err := s.Pin(); err != nil || pin != "acct-9" {
		t.Errorf("pin %q, %v", pin, err)
	}
	for _, n := range []string{credFile, pinFile} {
		fi, err := os.Lstat(filepath.Join(s.Dir(), n))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", n, fi, err)
		}
	}
	if fi, _ := os.Lstat(s.Dir()); fi.Mode().Perm() != 0o700 {
		t.Errorf("store dir mode %o", fi.Mode().Perm())
	}
}

// Device sign-in turned off (404 on the user code) names the ChatGPT setting, and no store is left.
func TestAddDeviceLoginDisabled(t *testing.T) {
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) { answer(w, 404, nil) })
	s := newStore(t, nil, "")
	if _, err := Add(context.Background(), s, p, srv.Client(), io.Discard, t0); err == nil || !strings.Contains(err.Error(), "device code sign-in") {
		t.Errorf("err %v", err)
	}
	if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
		t.Errorf("a failed login left a store: %v", err)
	}
}

// Remove revokes the refresh token and deletes the store; a failed revocation still deletes it.
func TestRemove(t *testing.T) {
	srv, p := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) { answer(w, 500, nil) })
	s := newStore(t, stored("acct-1", "rt-1", t0.Add(time.Hour)), "acct-1")
	revokeErr, err := Remove(context.Background(), s, p, srv.Client())
	if err != nil || revokeErr == nil {
		t.Errorf("revoke %v, err %v", revokeErr, err)
	}
	if len(srv.paths) != 1 || srv.paths[0] != "/oauth/revoke" || srv.jsons[0]["token"] != "rt-1" {
		t.Errorf("requests %q %q", srv.paths, srv.jsons)
	}
	if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
		t.Errorf("store left: %v", err)
	}
}

// An error answer never shows its body, which may echo a credential.
func TestStatusErrorHidesBody(t *testing.T) {
	if c := errorCode([]byte(`{"error":"rt-SECRET leaked here"}`)); c != "" {
		t.Errorf("code %q", c)
	}
	if c := errorCode([]byte(`{"error":{"code":"refresh_token_reused"}}`)); c != "refresh_token_reused" {
		t.Errorf("code %q", c)
	}
}
