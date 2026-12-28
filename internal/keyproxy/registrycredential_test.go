package keyproxy

import (
	"encoding/base64"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func npmCredential() Credential {
	return Credential{Name: "acme", Kind: KindNPM, Host: "npm.example.com", Paths: []string{"/@acme/", "/download/@acme/"}, Value: heldToken}
}

func pypiCredential() Credential {
	return Credential{Name: "wheels", Kind: KindPyPI, User: "__token__", Host: "py.example.com",
		Paths: []string{"/simple/", "/files/"}, Value: heldToken}
}

// registryUpstream answers every request with its fields and records it.
type registryUpstream struct {
	recorder
	status      int
	contentType string
	header      http.Header
	body        string
	length      int64 // the Content-Length, when it is not the body's
}

func (u *registryUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := u.recorder.RoundTrip(req)
	res.StatusCode = max(u.status, http.StatusOK)
	res.Header = u.header.Clone()
	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("Content-Type", u.contentType)
	res.Body, res.ContentLength = io.NopCloser(strings.NewReader(u.body)), int64(len(u.body))
	if u.length != 0 {
		res.ContentLength = u.length
	}
	return res, err
}

func registryForwarder(t *testing.T, c Credential, up *registryUpstream) (http.Handler, *syncBuffer) {
	t.Helper()
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	return credentialHandler(c, &url.URL{Scheme: "https", Host: c.Host}, up, log.New(logs, "", 0), nil), logs
}

// getFrom is a GET as the session makes it, to the forwarder at session-keys:8080.
func getFrom(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "session-keys:8080"
	return req
}

// npm asks for a scoped package with an encoded slash. The document comes back with its file URLs on the declared host
// pointed at the forwarder, and any other host's as they were. The request carries the held token and none of the
// client's credentials.
func TestNPMCredentialIndex(t *testing.T) {
	up := &registryUpstream{contentType: "application/vnd.npm.install-v1+json; charset=utf-8",
		header: http.Header{"Set-Cookie": {"s=1"}, "Etag": {`"x"`}},
		body:   `{"a":"https://npm.example.com/download/@acme/lib/1.0.0/ab","b":"https://other.example.com/x","c":"https://npm.example.com.evil/x"}`}
	h, logs := registryForwarder(t, npmCredential(), up)
	req := withClientCredentials(getFrom("/cred/acme/@acme%2flib"))
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
	req.Header.Set("Accept-Encoding", "br")
	w := serve(h, req)
	want := `{"a":"http://session-keys:8080/cred/acme/download/@acme/lib/1.0.0/ab","b":"https://other.example.com/x","c":"https://npm.example.com.evil/x"}`
	if w.Code != http.StatusOK || w.Body.String() != want {
		t.Fatalf("%d %s, want %s", w.Code, w.Body, want)
	}
	for _, name := range []string{"Set-Cookie", "Etag", "Content-Length"} {
		if v := w.Header().Get(name); v != "" {
			t.Errorf("%s of the upstream document passed: %q", name, v)
		}
	}
	out := up.reqs[0]
	if out.URL.String() != "https://npm.example.com/@acme%2flib" || out.Header.Get("Authorization") != "Bearer "+heldToken {
		t.Errorf("upstream got %s with %v", out.URL, out.Header)
	}
	for name := range out.Header {
		if name != "Authorization" && name != "Accept" && name != "User-Agent" {
			t.Errorf("the client's %s reached the registry", name)
		}
	}
	if strings.Contains(logs.String(), heldToken) {
		t.Errorf("the log holds the token: %s", logs)
	}
}

// A project page is rewritten too, relative links stay, and the token is the password of basic authentication.
func TestPyPICredentialIndex(t *testing.T) {
	up := &registryUpstream{contentType: "text/html", body: `<a href="https://py.example.com/files/a.whl#sha256=1">a</a><a href="../../files/b.whl">b</a>`}
	h, _ := registryForwarder(t, pypiCredential(), up)
	w := serve(h, getFrom("/cred/wheels/simple/lib/"))
	if want := `<a href="http://session-keys:8080/cred/wheels/files/a.whl#sha256=1">a</a><a href="../../files/b.whl">b</a>`; w.Body.String() != want {
		t.Errorf("%d %s, want %s", w.Code, w.Body, want)
	}
	if got, want := up.reqs[0].Header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("__token__:"+heldToken)); got != want {
		t.Errorf("Authorization %q, want %q", got, want)
	}
}

// A package file passes byte for byte, a URL in it included, with its length and a range.
func TestRegistryCredentialFile(t *testing.T) {
	body := "PK https://py.example.com/files/a.whl"
	up := &registryUpstream{status: http.StatusPartialContent, contentType: "application/octet-stream", body: body,
		header: http.Header{"Content-Range": {"bytes 0-1/9"}}}
	h, _ := registryForwarder(t, pypiCredential(), up)
	req := getFrom("/cred/wheels/files/a.whl")
	req.Header.Set("Range", "bytes=0-1")
	w := serve(h, req)
	if w.Code != http.StatusPartialContent || w.Body.String() != body || w.Header().Get("Content-Range") != "bytes 0-1/9" ||
		w.Header().Get("Content-Length") != strconv.Itoa(len(body)) || up.reqs[0].Header.Get("Range") != "bytes=0-1" {
		t.Errorf("%d %v %q; upstream got %v", w.Code, w.Header(), w.Body, up.reqs[0].Header)
	}
}

// Publishing, a body, trailers with it, an upgrade and every path outside the declared ones are refused, and nothing
// refused goes upstream.
func TestRegistryCredentialRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		method, target, body string
		want                 int
	}{
		"npm publish":       {http.MethodPut, "/cred/acme/@acme%2flib", `{"name":"@acme/lib"}`, http.StatusMethodNotAllowed},
		"npm login":         {http.MethodPut, "/cred/acme/-/user/org.couchdb.user:x", "{}", http.StatusMethodNotAllowed},
		"npm unpublish":     {http.MethodDelete, "/cred/acme/@acme%2flib/-rev/1", "", http.StatusMethodNotAllowed},
		"upload":            {http.MethodPost, "/cred/acme/@acme/lib", "x", http.StatusMethodNotAllowed},
		"a body":            {http.MethodGet, "/cred/acme/@acme%2flib", "x", http.StatusBadRequest},
		"another scope":     {http.MethodGet, "/cred/acme/@other%2flib", "", http.StatusForbidden},
		"the root":          {http.MethodGet, "/cred/acme/", "", http.StatusForbidden},
		"two encoded":       {http.MethodGet, "/cred/acme/@acme%2flib%2f..%2f..", "", http.StatusForbidden},
		"encoded traversal": {http.MethodGet, "/cred/acme/@acme%2f%2e%2e", "", http.StatusForbidden},
		"traversal":         {http.MethodGet, "/cred/acme/@acme%2f../x", "", http.StatusForbidden},
		"unscoped encoded":  {http.MethodGet, "/cred/acme/download%2f@acme/x", "", http.StatusForbidden},
	} {
		up := &registryUpstream{contentType: "application/json", body: "{}"}
		h, _ := registryForwarder(t, npmCredential(), up)
		req := getFrom(tc.target)
		if req.Method = tc.method; tc.body != "" {
			req.Body, req.ContentLength = io.NopCloser(strings.NewReader(tc.body)), int64(len(tc.body))
		}
		if w := serve(h, req); w.Code != tc.want || len(up.reqs) != 0 || !strings.HasPrefix(w.Body.String(), `{"error":"emu-keyproxy: `) {
			t.Errorf("%s: %d with %d upstream requests, want %d and none (%s)", name, w.Code, len(up.reqs), tc.want, w.Body)
		}
	}
	up := &registryUpstream{contentType: "application/json", body: "{}"}
	h, _ := registryForwarder(t, npmCredential(), up)
	req := getFrom("/cred/acme/@acme%2flib")
	req.TransferEncoding, req.ContentLength, req.Trailer = []string{"chunked"}, -1, http.Header{"Authorization": {"Bearer x"}}
	if w := serve(h, req); w.Code != http.StatusBadRequest || len(up.reqs) != 0 {
		t.Errorf("a chunked body with trailers: %d with %d upstream requests", w.Code, len(up.reqs))
	}
}

// A redirect to a declared path of the host leads back to the forwarder, one to another host is the client's to follow,
// and one to an undeclared path of the host is refused. The forwarder follows none.
func TestRegistryCredentialRedirects(t *testing.T) {
	for location, want := range map[string]string{
		"/simple/lib/":                           "http://session-keys:8080/cred/wheels/simple/lib/",
		"https://py.example.com/files/a.whl?x=1": "http://session-keys:8080/cred/wheels/files/a.whl?x=1",
		"https://cdn.example.net/a.whl?sig=1":    "https://cdn.example.net/a.whl?sig=1",
		"https://py.example.com/admin":           "",
		"http://py.example.com/files/a.whl":      "",
		"":                                       "",
	} {
		up := &registryUpstream{status: http.StatusFound, header: http.Header{}}
		if location != "" {
			up.header.Set("Location", location)
		}
		h, _ := registryForwarder(t, pypiCredential(), up)
		w := serve(h, getFrom("/cred/wheels/simple/Lib/"))
		if got := w.Header().Get("Location"); got != want || (w.Code == http.StatusFound) != (want != "") || want == "" && w.Code != http.StatusBadGateway {
			t.Errorf("redirect to %q: %d %q, want %q", location, w.Code, got, want)
		}
		if len(up.reqs) != 1 {
			t.Errorf("redirect to %q: %d upstream requests", location, len(up.reqs))
		}
	}
}

// What is not a registry's answer does not pass: an error keeps only its status, a 401 is a 403 so that no client asks
// for a password, a login page for npm is a 502, and so is a document over its bound or in part.
func TestRegistryCredentialAnswers(t *testing.T) {
	for name, tc := range map[string]struct {
		up   registryUpstream
		want int
	}{
		"missing":       {registryUpstream{status: 404, contentType: "application/json", body: "secret page"}, http.StatusNotFound},
		"unauthorized":  {registryUpstream{status: 401, contentType: "application/json", header: http.Header{"Www-Authenticate": {"Basic"}}, body: "secret page"}, http.StatusForbidden},
		"server error":  {registryUpstream{status: 500, contentType: "text/html", body: "secret page"}, http.StatusBadGateway},
		"login page":    {registryUpstream{contentType: "text/html", body: "secret page"}, http.StatusBadGateway},
		"partial index": {registryUpstream{status: 206, contentType: "application/json", body: "{}"}, http.StatusBadGateway},
		"encoded index": {registryUpstream{contentType: "application/json", header: http.Header{"Content-Encoding": {"br"}}, body: "{}"}, http.StatusBadGateway},
		"large file":    {registryUpstream{contentType: "application/octet-stream", body: "x", length: maxRegistryFile + 1}, http.StatusBadGateway},
		"large index":   {registryUpstream{contentType: "application/json", body: "x", length: maxRegistryIndex + 1}, http.StatusBadGateway},
	} {
		h, _ := registryForwarder(t, npmCredential(), &tc.up)
		w := serve(h, getFrom("/cred/acme/@acme%2flib"))
		if w.Code != tc.want || strings.Contains(w.Body.String(), "secret") || w.Header().Get("Www-Authenticate") != "" {
			t.Errorf("%s: %d %v %s, want %d without the upstream's text", name, w.Code, w.Header(), w.Body, tc.want)
		}
	}
}

func TestRegistryCredentialCheck(t *testing.T) {
	for name, edit := range map[string]func(*Credential){
		"header":  func(c *Credential) { c.Header = "X-Key" },
		"scheme":  func(c *Credential) { c.Scheme = "Bearer " },
		"headers": func(c *Credential) { c.Headers = []string{"X-A"} },
		"user":    func(c *Credential) { c.User = "a:b" },
		"paths":   func(c *Credential) { c.Paths = nil },
	} {
		for _, c := range []Credential{npmCredential(), pypiCredential()} {
			edit(&c)
			if err := c.Check(); err == nil {
				t.Errorf("%s: a wrong %s passes", c.Kind, name)
			}
		}
	}
	c := npmCredential()
	c.User = "ci"
	up := &registryUpstream{contentType: "application/json", body: "{}"}
	h, _ := registryForwarder(t, c, up)
	serve(h, getFrom("/cred/acme/@acme%2flib"))
	if got := up.reqs[0].Header.Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
		t.Errorf("npm with a user name sends %q, want basic authentication", got)
	}
}
