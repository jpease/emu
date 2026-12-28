package keyproxy

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"log"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/testgit"
)

func TestMain(m *testing.M) { testgit.Main(m) }

func gitCredential() Credential {
	return Credential{Name: "private", Kind: KindGit, User: GitUser, Host: "github.com",
		Paths: []string{"/jpease/private", "/team/"}, Value: heldToken}
}

// gitUpstream answers each request of a fetch as answer says and records it.
type gitUpstream struct {
	recorder
	status      int
	contentType string // "" for the type git expects
}

func (g *gitUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := g.recorder.RoundTrip(req)
	ct := g.contentType
	if ct == "" {
		if ct = gitRefsType; req.Method == http.MethodPost {
			ct = gitPackType
		}
	}
	res.StatusCode = g.status
	res.Header = http.Header{"Content-Type": {ct}, "Location": {"https://elsewhere.example/"}}
	return res, err
}

func gitForwarder(t *testing.T, up *gitUpstream) (http.Handler, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	return credentialHandler(gitCredential(), &url.URL{Scheme: "https", Host: "github.com"}, up, log.New(logs, "", 0), newPackSlots()), logs
}

func packRequest(target string, body []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	req.Header.Set("Content-Type", gitRequestType)
	return req
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const gitRefsTarget = "/cred/private/jpease/private.git/info/refs?service=git-upload-pack"

// Both requests of a fetch reach the fixed host with the held token as basic authentication and only git's headers;
// a gzipped pack request goes up decoded.
func TestGitCredentialForwardsAFetch(t *testing.T) {
	up := &gitUpstream{status: http.StatusOK}
	h, logs := gitForwarder(t, up)
	refs := withClientCredentials(httptest.NewRequest(http.MethodGet, gitRefsTarget, nil))
	refs.Header.Set("Git-Protocol", "version=2")
	refs.Header.Set("X-Other", "dropped")
	want := []byte("0014command=ls-refs\n0000")
	pack := packRequest("/cred/private/team/sub/tool/git-upload-pack", gzipped(t, want))
	pack.Header.Set("Content-Encoding", "gzip")
	for _, req := range []*http.Request{refs, pack} {
		if w := serve(h, req); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", req.URL, w.Code, w.Body)
		}
	}
	for i, target := range []string{"https://github.com/jpease/private.git/info/refs?service=git-upload-pack",
		"https://github.com/team/sub/tool/git-upload-pack"} {
		out := up.reqs[i]
		if out.URL.String() != target {
			t.Errorf("upstream URL %s, want %s", out.URL, target)
		}
		if user, pass, _ := out.BasicAuth(); user != GitUser || pass != heldToken || len(out.Header.Values("Authorization")) != 1 {
			t.Errorf("%s: Authorization %q", target, out.Header.Values("Authorization"))
		}
		if out.Header.Get("Cookie") != "" || out.Header.Get("X-Other") != "" || out.Header.Get("Content-Encoding") != "" {
			t.Errorf("%s: headers %v", target, out.Header)
		}
	}
	if up.reqs[0].Header.Get("Git-Protocol") != "version=2" {
		t.Error("Git-Protocol dropped")
	}
	if !bytes.Equal(up.bodies[1], want) || up.reqs[1].ContentLength != int64(len(want)) {
		t.Errorf("pack request body %q, length %d", up.bodies[1], up.reqs[1].ContentLength)
	}
	if strings.Contains(logs.String(), heldToken) {
		t.Errorf("log holds the token: %s", logs)
	}
}

// Anything but the two requests of a fetch of a declared repository stays in the forwarder.
func TestGitCredentialRefusals(t *testing.T) {
	const pack = "/cred/private/jpease/private/git-upload-pack"
	get := func(target string) *http.Request { return httptest.NewRequest(http.MethodGet, target, nil) }
	with := func(req *http.Request, name, value string) *http.Request {
		req.Header.Set(name, value)
		return req
	}
	big := make([]byte, gitMaxBody+1)
	chunked := packRequest(pack, big)
	chunked.ContentLength = -1
	for name, tc := range map[string]struct {
		req  *http.Request
		want int
	}{
		"push refs":          {get("/cred/private/jpease/private/info/refs?service=git-receive-pack"), http.StatusForbidden},
		"push":               {with(packRequest("/cred/private/jpease/private/git-receive-pack", []byte("0000")), "Content-Type", "application/x-git-receive-pack-request"), http.StatusForbidden},
		"no service":         {get("/cred/private/jpease/private/info/refs"), http.StatusForbidden},
		"other service":      {get("/cred/private/jpease/private/info/refs?service=git-upload-archive"), http.StatusForbidden},
		"added query":        {get(gitRefsTarget + "&x=1"), http.StatusForbidden},
		"repeated service":   {get(gitRefsTarget + "&service=git-receive-pack"), http.StatusForbidden},
		"query on pack":      {packRequest(pack+"?x=1", nil), http.StatusForbidden},
		"longer name":        {get("/cred/private/jpease/private-other/info/refs?service=git-upload-pack"), http.StatusForbidden},
		"other owner":        {get("/cred/private/other/private/info/refs?service=git-upload-pack"), http.StatusForbidden},
		"prefix alone":       {get("/cred/private/team/info/refs?service=git-upload-pack"), http.StatusForbidden},
		"dot segment":        {get("/cred/private/team/../other/x/info/refs?service=git-upload-pack"), http.StatusForbidden},
		"encoded dots":       {get("/cred/private/team/%2e%2e/x/info/refs?service=git-upload-pack"), http.StatusForbidden},
		"repository page":    {get("/cred/private/jpease/private"), http.StatusForbidden},
		"dumb object":        {get("/cred/private/jpease/private.git/HEAD"), http.StatusForbidden},
		"lfs":                {packRequest("/cred/private/jpease/private.git/info/lfs/objects/batch", nil), http.StatusForbidden},
		"POST refs":          {packRequest(gitRefsTarget, nil), http.StatusMethodNotAllowed},
		"HEAD refs":          {httptest.NewRequest(http.MethodHead, gitRefsTarget, nil), http.StatusMethodNotAllowed},
		"GET pack":           {get(pack), http.StatusMethodNotAllowed},
		"body on refs":       {httptest.NewRequest(http.MethodGet, gitRefsTarget, strings.NewReader("x")), http.StatusBadRequest},
		"other content type": {with(packRequest(pack, nil), "Content-Type", "application/json"), http.StatusUnsupportedMediaType},
		"type parameter":     {with(packRequest(pack, nil), "Content-Type", gitRequestType+"; x=y"), http.StatusUnsupportedMediaType},
		"other encoding":     {with(packRequest(pack, nil), "Content-Encoding", "br"), http.StatusUnsupportedMediaType},
		"stacked encoding":   {with(packRequest(pack, nil), "Content-Encoding", "gzip, gzip"), http.StatusUnsupportedMediaType},
		"not gzip":           {with(packRequest(pack, []byte("plain text")), "Content-Encoding", "gzip"), http.StatusBadRequest},
		"too large":          {packRequest(pack, big), http.StatusRequestEntityTooLarge},
		"too large chunked":  {chunked, http.StatusRequestEntityTooLarge},
		"too large decoded":  {with(packRequest(pack, gzipped(t, big)), "Content-Encoding", "gzip"), http.StatusRequestEntityTooLarge},
		"upgrade":            {with(get(gitRefsTarget), "Upgrade", "h2c"), http.StatusForbidden},
	} {
		up := &gitUpstream{status: http.StatusOK}
		h, _ := gitForwarder(t, up)
		w := serve(h, tc.req)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d (%s)", name, w.Code, tc.want, w.Body)
		}
		if len(up.reqs) != 0 {
			t.Errorf("%s went upstream", name)
		}
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("%s: content type %q; git prints plain text only", name, w.Header().Get("Content-Type"))
		}
	}
}

// A redirect, an error or a page of another type from the upstream is answered with 502 and a reason, never followed
// or passed on.
func TestGitCredentialRefusesOtherAnswers(t *testing.T) {
	for name, up := range map[string]*gitUpstream{
		"redirect":     {status: http.StatusMovedPermanently},
		"unauthorized": {status: http.StatusUnauthorized},
		"login page":   {status: http.StatusOK, contentType: "text/html"},
	} {
		h, _ := gitForwarder(t, up)
		w := serve(h, httptest.NewRequest(http.MethodGet, gitRefsTarget, nil))
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "github.com") || w.Header().Get("Location") != "" {
			t.Errorf("%s: status %d, headers %v, body %s", name, w.Code, w.Header(), w.Body)
		}
		if len(up.reqs) != 1 {
			t.Errorf("%s: %d upstream requests", name, len(up.reqs))
		}
	}
}

// A git declaration survives the command line, and one with a key the kind fixes is refused.
func TestParseGitCredential(t *testing.T) {
	c := gitCredential()
	got, err := ParseCredential(c.Spec())
	if err != nil || got.Kind != KindGit || got.User != GitUser || strings.Contains(c.Spec(), heldToken) {
		t.Fatalf("round trip %+v from %s: %v", got, c.Spec(), err)
	}
	for name, mut := range map[string]func(*Credential){
		"other kind":     func(c *Credential) { c.Kind = "cargo" },
		"header":         func(c *Credential) { c.Header = "Authorization" },
		"headers":        func(c *Credential) { c.Headers = []string{"X-Y"} },
		"no user":        func(c *Credential) { c.User = "" },
		"user and colon": func(c *Credential) { c.User = "a:b" },
		"no paths":       func(c *Credential) { c.Paths = nil },
	} {
		bad := gitCredential()
		mut(&bad)
		if _, err := ParseCredential(bad.Spec()); err == nil {
			t.Errorf("%s: accepted %s", name, bad.Spec())
		}
	}
	http := githubCredential()
	http.User = "x"
	if _, err := ParseCredential(http.Spec()); err == nil {
		t.Error("user accepted without kind git")
	}
}

// git itself, given GitConfig and nothing else, clones and fetches a private repository of a real git http-backend by
// its https, ssh and scp-like addresses. A push is refused by the forwarder though the backend accepts one, and the
// token is in neither git's configuration nor the clone.
func TestGitFetchesThroughTheForwarder(t *testing.T) {
	dir := t.TempDir()
	var env []string
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "NO_PROXY=127.0.0.1"}, env)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := git(args...)
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return out
	}
	work, bare := filepath.Join(dir, "work"), filepath.Join(dir, "srv", "jpease", "private.git")
	must("init", "-q", "-b", "main", work)
	must("-C", work, "commit", "-q", "--allow-empty", "-m", "one")
	must("clone", "-q", "--bare", work, bare)
	must("-C", bare, "config", "http.receivepack", "true")

	bin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: bin, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Join(dir, "srv"), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=owner"}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(GitUser+":"+heldToken))
	var seen syncBuffer
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.WriteString(&seen, req.URL.String()+"\n")
		if req.Header.Get("Authorization") != want {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, req)
	}))
	defer upstream.Close()
	up, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	c := gitCredential()
	fwd := httptest.NewServer(credentialHandler(c, up, http.DefaultTransport, log.New(&logs, "", 0), newPackSlots()))
	defer fwd.Close()
	conf := c.GitConfig(fwd.URL)
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(conf)))
	for i, kv := range conf {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}

	clone := filepath.Join(dir, "clone")
	must("clone", "-q", "https://github.com/jpease/private.git", clone)
	must("-C", work, "commit", "-q", "--allow-empty", "-m", "two")
	must("-C", work, "push", "-q", bare, "main")
	must("-C", clone, "fetch", "-q")
	if got := must("-C", clone, "log", "--format=%s", "origin/main"); got != "two\none\n" {
		t.Errorf("fetched %q", got)
	}
	for _, remote := range []string{"https://github.com/jpease/private", "ssh://git@github.com/jpease/private.git", "git@github.com:jpease/private.git"} {
		if out := must("ls-remote", remote, "main"); !strings.Contains(out, "refs/heads/main") {
			t.Errorf("ls-remote %s: %s", remote, out)
		}
	}
	must("-C", clone, "commit", "-q", "--allow-empty", "-m", "three")
	if out, err := git("-C", clone, "push", "origin", "main"); err == nil || !strings.Contains(out, "pushes are not forwarded") {
		t.Errorf("push: %v\n%s", err, out)
	}
	if out, err := git("ls-remote", "https://github.com/jpease/private-other"); err == nil || !strings.Contains(out, "declare") {
		t.Errorf("undeclared repository: %v\n%s", err, out)
	}
	if strings.Contains(seen.String(), "receive-pack") || strings.Contains(seen.String(), "private-other") {
		t.Errorf("upstream saw:\n%s", &seen)
	}
	config := must("-C", clone, "config", "--list")
	if !strings.Contains(config, "remote.origin.url=https://github.com/jpease/private.git") {
		t.Errorf("the clone's remote was rewritten:\n%s", config)
	}
	for what, text := range map[string]string{"git config": config, "environment": strings.Join(env, "\n"), "log": logs.String()} {
		if strings.Contains(text, heldToken) || strings.Contains(text, strings.TrimPrefix(want, "Basic ")) {
			t.Errorf("%s holds the token:\n%s", what, text)
		}
	}
}
