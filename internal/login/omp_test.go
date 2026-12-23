package login

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeOmp stands in for the host's omp: it records each run, writes omp's database on `omp login`, and answers
// `omp token` with the next of tokens and `omp auth export` with export. fail fails every run, failOn the runs whose
// first argument it names.
type fakeOmp struct {
	runs   []ompCmd
	tokens []string
	export string
	fail   error
	failOn map[string]error
}

func (f *fakeOmp) run(c ompCmd) ([]byte, error) {
	f.runs = append(f.runs, c)
	if err := errors.Join(f.fail, f.failOn[c.args[0]]); err != nil {
		return nil, err
	}
	switch c.args[0] {
	case "login":
		return nil, os.WriteFile(filepath.Join(c.dir, ompAgentDir, ompDB), []byte("db"), 0o600)
	case "token":
		tok := f.tokens[0]
		f.tokens = f.tokens[1:]
		return []byte(tok + "\n"), nil
	case "auth":
		return []byte(f.export), nil
	}
	return nil, nil
}

// ompToken is a ChatGPT access token of account, expiring at exp.
func ompToken(account string, exp time.Time) string {
	return jwt(map[string]any{"exp": exp.Unix(), "email": "o@example.com",
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": account}})
}

func ompStore(t *testing.T) Store {
	t.Helper()
	s := Open(t.TempDir(), "omp")
	if err := s.ensureDir(); err != nil {
		t.Fatal(err)
	}
	return s
}

// emu login add omp runs omp's login against the store, then pins the account of the token omp prints; a session
// start gets that token for the forwarder and no file.
func TestOmpAdd(t *testing.T) {
	tok := ompToken("acct-1", t0.Add(10*24*time.Hour))
	f := &fakeOmp{tokens: []string{tok}}
	p := omp{run: f.run}
	s := ompStore(t)
	cred, err := Add(context.Background(), s, p, nil, io.Discard, t0)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Account != "acct-1" || cred.Email != "o@example.com" || !cred.Expires.Equal(t0.Add(10*24*time.Hour)) {
		t.Errorf("credential %+v", cred)
	}
	if len(f.runs) != 2 || !slices.Equal(f.runs[0].args, []string{"login", "openai-codex"}) || !f.runs[0].login ||
		!slices.Equal(f.runs[1].args, []string{"token", "openai-codex"}) || f.runs[1].login {
		t.Fatalf("runs %+v", f.runs)
	}
	for _, d := range []string{ompAgentDir, ompHomeDir} {
		if fi, err := os.Stat(filepath.Join(s.Dir(), d)); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", d, fi, err)
		}
	}
	prep, ok, err := Prepare(context.Background(), s, p, nil, t0, t0.Add(time.Hour))
	if err != nil || !ok {
		t.Fatalf("prepare %v %v", ok, err)
	}
	if prep.Token != tok || len(prep.Files) != 0 || len(f.runs) != 2 {
		t.Errorf("prepared %d files, token %t, %d runs", len(prep.Files), prep.Token == tok, len(f.runs))
	}
}

// A token that would not outlive the session is refreshed through omp token --force-refresh; one for another account
// is refused.
func TestOmpRefresh(t *testing.T) {
	old := ompToken("acct-1", t0.Add(time.Minute))
	fresh := ompToken("acct-1", t0.Add(10*24*time.Hour))
	f := &fakeOmp{tokens: []string{old, fresh, ompToken("acct-2", t0.Add(10*24*time.Hour))}}
	p := omp{run: f.run}
	s := ompStore(t)
	if _, err := Add(context.Background(), s, p, nil, io.Discard, t0); err != nil {
		t.Fatal(err)
	}
	prep, ok, err := Prepare(context.Background(), s, p, nil, t0, t0.Add(8*time.Hour))
	if err != nil || !ok || prep.Token != fresh {
		t.Fatalf("prepare %v %v, fresh token %t", ok, err, prep.Token == fresh)
	}
	if last := f.runs[len(f.runs)-1]; !slices.Equal(last.args, []string{"token", "openai-codex", "--force-refresh"}) {
		t.Errorf("refresh ran %q", last.args)
	}
	if _, _, err := Prepare(context.Background(), s, p, nil, t0.Add(10*24*time.Hour), t0.Add(11*24*time.Hour)); err == nil {
		t.Error("a token for another account was accepted")
	}
}

// omp token's output must be one token; anything else is refused without echoing it.
func TestOmpTokenOutput(t *testing.T) {
	for _, out := range []string{"", "two words", "No active credential found"} {
		p := omp{run: (&fakeOmp{tokens: []string{out}}).run}
		if _, err := p.token(context.Background(), t.TempDir(), false, t0); err == nil || (out != "" && strings.Contains(err.Error(), out)) {
			t.Errorf("%q: %v", out, err)
		}
	}
	p := omp{run: (&fakeOmp{tokens: []string{"not-a-jwt"}}).run}
	b, err := p.token(context.Background(), t.TempDir(), false, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse(b); err == nil {
		t.Error("a token that is not a JWT parsed")
	}
}

// emu login rm omp revokes the refresh token omp exports, at the issuer codex uses, and deletes omp's directories with
// the store.
func TestOmpRemove(t *testing.T) {
	srv, cx := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) { answer(w, 200, map[string]any{}) })
	export, _ := json.Marshal(map[string]any{"credentials": []map[string]any{
		{"provider": "anthropic", "credential": map[string]any{"type": "oauth", "refresh": "rt-other"}},
		{"provider": "openai-codex", "credential": map[string]any{"type": "oauth", "refresh": "rt-omp", "access": "at"}},
	}})
	f := &fakeOmp{tokens: []string{ompToken("acct-1", t0.Add(time.Hour))}, export: string(export)}
	p := omp{run: f.run, revoke: cx}
	s := ompStore(t)
	if _, err := Add(context.Background(), s, p, nil, io.Discard, t0); err != nil {
		t.Fatal(err)
	}
	revokeErr, err := Remove(context.Background(), s, p, srv.Client())
	if err != nil || revokeErr != nil {
		t.Fatalf("revoke %v, err %v", revokeErr, err)
	}
	if len(srv.jsons) != 1 || srv.jsons[0]["token"] != "rt-omp" {
		t.Errorf("revoked %q", srv.jsons)
	}
	if !slices.Equal(f.runs[len(f.runs)-1].args, []string{"auth", "export"}) {
		t.Errorf("runs %+v", f.runs)
	}
	if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
		t.Errorf("store left: %v", err)
	}

	// omp failing to export still deletes the store, and says the revocation failed.
	f = &fakeOmp{tokens: []string{ompToken("acct-1", t0.Add(time.Hour))}}
	s = ompStore(t)
	if _, err := Add(context.Background(), s, omp{run: f.run, revoke: cx}, nil, io.Discard, t0); err != nil {
		t.Fatal(err)
	}
	f.fail = errors.New("omp auth: broken")
	if revokeErr, err := Remove(context.Background(), s, omp{run: f.run, revoke: cx}, srv.Client()); err != nil || revokeErr == nil {
		t.Errorf("revoke %v, err %v", revokeErr, err)
	}
}

// ompRevocable is a fake omp whose export holds the refresh token rt-omp, and the server it is revoked at.
func ompRevocable(t *testing.T) (*fakeOmp, omp, *authServer) {
	t.Helper()
	srv, cx := newAuthServer(t, func(w http.ResponseWriter, _ string, _ int) { answer(w, 200, map[string]any{}) })
	f := &fakeOmp{export: `{"credentials":[{"provider":"openai-codex","credential":{"type":"oauth","refresh":"rt-omp"}}]}`}
	return f, omp{run: f.run, revoke: cx}, srv
}

func revoked(srv *authServer) bool { return len(srv.jsons) == 1 && srv.jsons[0]["token"] == "rt-omp" }

// A first login that fails after omp stored its token leaves no store, and the token is revoked: when omp token
// fails, and when the token names no account.
func TestOmpAddFailureLeavesNoLogin(t *testing.T) {
	for want, give := range map[string]func(*fakeOmp){
		"network unreachable": func(f *fakeOmp) {
			f.failOn = map[string]error{"token": errors.New("omp token: network unreachable")}
		},
		"names no account": func(f *fakeOmp) { f.tokens = []string{ompToken("", t0.Add(time.Hour))} },
	} {
		f, p, srv := ompRevocable(t)
		give(f)
		s := ompStore(t)
		if _, err := Add(context.Background(), s, p, srv.Client(), io.Discard, t0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Add = %v", want, err)
		}
		if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
			t.Errorf("%s: store left: %v", want, err)
		}
		if !revoked(srv) {
			t.Errorf("%s: revoked %q", want, srv.jsons)
		}
	}
}

// A revocation that fails too is added to the login's error, and the store is deleted all the same.
func TestOmpAddFailureWithFailedExport(t *testing.T) {
	f, p, srv := ompRevocable(t)
	f.failOn = map[string]error{"token": errors.New("omp token: offline"), "auth": errors.New("omp auth: broken")}
	s := ompStore(t)
	_, err := Add(context.Background(), s, p, srv.Client(), io.Discard, t0)
	if err == nil || !strings.Contains(err.Error(), "omp token: offline") || !strings.Contains(err.Error(), "omp auth: broken") {
		t.Errorf("Add = %v", err)
	}
	if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
		t.Errorf("store left: %v", err)
	}
}

func TestOmpAddFailureKeepsStoredLogin(t *testing.T) {
	f, p, srv := ompRevocable(t)
	f.tokens = []string{ompToken("acct-1", t0.Add(time.Hour))}
	s := ompStore(t)
	if _, err := Add(context.Background(), s, p, srv.Client(), io.Discard, t0); err != nil {
		t.Fatal(err)
	}
	f.failOn = map[string]error{"token": errors.New("offline")}
	if _, err := Add(context.Background(), s, p, srv.Client(), io.Discard, t0); err == nil {
		t.Fatal("Add succeeded")
	}
	for _, n := range []string{credFile, pinFile, filepath.Join(ompAgentDir, ompDB)} {
		if _, err := os.Lstat(filepath.Join(s.Dir(), n)); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	if len(srv.jsons) != 0 {
		t.Errorf("revoked %q", srv.jsons)
	}
}

// A store with omp's database alone, left by a killed login, is listed and can be removed.
func TestOmpUnfinishedLogin(t *testing.T) {
	_, p, srv := ompRevocable(t)
	s := ompStore(t)
	if err := os.Mkdir(filepath.Join(s.Dir(), ompAgentDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), ompAgentDir, ompDB), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	sts := List(filepath.Dir(filepath.Dir(s.Dir())))
	if len(sts) != 1 || sts[0].Tool != "omp" || !errors.Is(sts[0].Err, ErrUnfinished) ||
		!strings.Contains(sts[0].Err.Error(), "emu login rm omp") {
		t.Fatalf("List = %+v", sts)
	}
	revokeErr, err := Remove(context.Background(), s, p, srv.Client())
	if err != nil || revokeErr != nil || !revoked(srv) {
		t.Errorf("revoke %v, err %v, revoked %q", revokeErr, err, srv.jsons)
	}
	if _, err := os.Lstat(s.Dir()); !os.IsNotExist(err) {
		t.Errorf("store left: %v", err)
	}
}

// The host's omp runs with HOME and its agent directory in the store, encryption off, and nothing else of emu's
// environment.
func TestOmpEnv(t *testing.T) {
	t.Setenv("OMP_AUTH_BROKER_URL", "http://127.0.0.1:1")
	t.Setenv("ANTHROPIC_API_KEY", "sk-FAKE")
	t.Setenv("PATH", "/usr/bin")
	env := ompEnv("/s")
	for _, want := range []string{"HOME=/s/home", "PI_CODING_AGENT_DIR=/s/agent", "OMP_AUTH_ENCRYPT=0", "PATH=/usr/bin"} {
		if !slices.Contains(env, want) {
			t.Errorf("env %q lacks %s", env, want)
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "OMP_AUTH_BROKER") || strings.Contains(kv, "FAKE") {
			t.Errorf("env carries %s", kv)
		}
	}
}

// The session's models.yml names the forwarder and holds no token.
func TestOmpModels(t *testing.T) {
	f := OmpModels("http://n-keys:8080")
	if f.Link != ompModelsLink || !strings.Contains(string(f.Data), `baseUrl: "http://n-keys:8080/backend-api"`) ||
		!strings.Contains(string(f.Data), "apiKey: emu-proxy-held") || !strings.Contains(string(f.Data), "enabled: false") {
		t.Errorf("models.yml %+v\n%s", f.Link, f.Data)
	}
}
