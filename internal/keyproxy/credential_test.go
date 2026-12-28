package keyproxy

import (
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const heldToken = "github_pat_HELD0123456789abcdef"

func githubCredential() Credential {
	return Credential{Name: "github", Host: "api.github.com", Header: "Authorization", Scheme: "Bearer ",
		Paths: []string{"/repos/jpease/", "/rate_limit"}, Headers: []string{"X-GitHub-Api-Version"}, Value: heldToken}
}

// credForwarder is githubCredential's handler, sending upstream calls to a recorder.
func credForwarder(t *testing.T) (http.Handler, *recorder, *syncBuffer) {
	t.Helper()
	c := githubCredential()
	up, err := url.Parse("https://" + c.Host)
	if err != nil {
		t.Fatal(err)
	}
	rec, logs := &recorder{}, &syncBuffer{}
	return credentialHandler(c, up, rec, log.New(logs, "", 0), nil), rec, logs
}

// A read under an allowed prefix reaches the fixed host on the path below the credential's, query intact, with the
// held token in place of the client's credentials and only the read headers and declared ones forwarded.
func TestCredentialForwardsRead(t *testing.T) {
	h, rec, logs := credForwarder(t)
	req := withClientCredentials(httptest.NewRequest(http.MethodGet, "/cred/github/repos/jpease/emu/issues?state=open", nil))
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("X-Other", "dropped")
	if w := serve(h, req); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("%d upstream requests", len(rec.reqs))
	}
	out := rec.reqs[0]
	if got := out.URL.String(); got != "https://api.github.com/repos/jpease/emu/issues?state=open" {
		t.Errorf("upstream URL %s", got)
	}
	if got := out.Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer "+heldToken {
		t.Errorf("Authorization %q", got)
	}
	for _, name := range []string{"X-Api-Key", "X-Goog-Api-Key", "Cookie", "X-Other"} {
		if v := out.Header.Get(name); v != "" {
			t.Errorf("%s forwarded: %q", name, v)
		}
	}
	if out.Header.Get("Accept") == "" || out.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
		t.Errorf("read headers dropped: %v", out.Header)
	}
	if strings.Contains(logs.String(), heldToken) || strings.Contains(logs.String(), "state=open") {
		t.Errorf("log holds the token or the query: %s", logs)
	}
}

// Only GET and HEAD without a body, and only on the declared paths, are forwarded; nothing refused goes upstream.
func TestCredentialRefusals(t *testing.T) {
	cases := []struct {
		method, target, body string
		want                 int
	}{
		{http.MethodPost, "/cred/github/repos/jpease/emu/issues", `{"title":"x"}`, http.StatusMethodNotAllowed},
		{http.MethodPut, "/cred/github/repos/jpease/emu/contents/a", "", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/cred/github/repos/jpease/emu", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/cred/github/repos/jpease/emu", "x", http.StatusBadRequest},
		{http.MethodGet, "/cred/github/user", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github/rate_limit/x", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github/repos/jpease/../other/secret", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github/repos/jpease/%2e%2e/other", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github/repos/jpease%2f..%2fother", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github/repos/jpease//x", "", http.StatusForbidden},
		{http.MethodGet, "/cred/github", "", http.StatusForbidden},
	}
	for _, tc := range cases {
		h, rec, _ := credForwarder(t)
		var req *http.Request
		if tc.body != "" {
			req = httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
		} else {
			req = httptest.NewRequest(tc.method, tc.target, nil)
		}
		w := serve(h, req)
		if w.Code != tc.want {
			t.Errorf("%s %s: status %d, want %d (%s)", tc.method, tc.target, w.Code, tc.want, w.Body)
		}
		if len(rec.reqs) != 0 {
			t.Errorf("%s %s went upstream", tc.method, tc.target)
		}
		if tc.want == http.StatusMethodNotAllowed && w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s %s: Allow %q", tc.method, tc.target, w.Header().Get("Allow"))
		}
	}
	h, rec, _ := credForwarder(t)
	if w := serve(h, httptest.NewRequest(http.MethodHead, "/cred/github/rate_limit", nil)); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Errorf("HEAD on an exact path: status %d, %d upstream", w.Code, len(rec.reqs))
	}
}

// The whole forwarder sends credential paths to the credential and every other path to the providers; without
// providers, another path is refused, and an undeclared credential name too.
func TestForwarderRouting(t *testing.T) {
	providers := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	egress, _ := url.Parse("http://proxy.invalid:3128")
	c := githubCredential()
	both, err := Forwarder(providers, []Credential{c}, egress, log.New(&syncBuffer{}, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	if w := serve(both, post("/v1/messages", "{}")); w.Code != http.StatusTeapot {
		t.Errorf("provider path: status %d", w.Code)
	}
	if w := serve(both, httptest.NewRequest(http.MethodGet, "/cred/other/x", nil)); w.Code != http.StatusForbidden {
		t.Errorf("undeclared credential: status %d", w.Code)
	}
	alone, err := Forwarder(nil, []Credential{c}, egress, log.New(&syncBuffer{}, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	if w := serve(alone, post("/v1/messages", "{}")); w.Code != http.StatusForbidden {
		t.Errorf("provider path without providers: status %d", w.Code)
	}
	if _, err := Forwarder(nil, nil, egress, log.New(&syncBuffer{}, "", 0)); err == nil {
		t.Error("a forwarder holding nothing was built")
	}
	bad := c
	bad.Value = "has space"
	if _, err := Forwarder(nil, []Credential{bad}, egress, log.New(&syncBuffer{}, "", 0)); err == nil || strings.Contains(err.Error(), "has space") {
		t.Errorf("bad value: %v", err)
	}
}

// A declaration survives the command line without its value, and one the forwarder could not enforce is refused.
func TestParseCredential(t *testing.T) {
	c := githubCredential()
	got, err := ParseCredential(c.Spec())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.Spec(), heldToken) || got.Value != "" || got.Host != c.Host || got.Scheme != c.Scheme ||
		strings.Join(got.Paths, " ") != strings.Join(c.Paths, " ") {
		t.Errorf("round trip %+v from %s", got, c.Spec())
	}
	for name, mut := range map[string]func(*Credential){
		"provider host":       func(c *Credential) { c.Host = "api.anthropic.com" },
		"host with port":      func(c *Credential) { c.Host = "api.github.com:8443" },
		"bad name":            func(c *Credential) { c.Name = "Git Hub" },
		"no paths":            func(c *Credential) { c.Paths = nil },
		"relative path":       func(c *Credential) { c.Paths = []string{"repos/"} },
		"dot segment":         func(c *Credential) { c.Paths = []string{"/repos/../"} },
		"encoded path":        func(c *Credential) { c.Paths = []string{"/repos%2f"} },
		"cookie forwarded":    func(c *Credential) { c.Headers = []string{"Cookie"} },
		"own header":          func(c *Credential) { c.Headers = []string{"authorization"} },
		"override forwarded":  func(c *Credential) { c.Headers = []string{"X-HTTP-Method-Override"} },
		"framing header":      func(c *Credential) { c.Header = "Content-Length" },
		"scheme with newline": func(c *Credential) { c.Scheme = "Bearer\r\n" },
	} {
		bad := githubCredential()
		mut(&bad)
		if _, err := ParseCredential(bad.Spec()); err == nil {
			t.Errorf("%s: accepted %s", name, bad.Spec())
		}
	}
	if _, err := ParseCredential(`{"name":"github","host":"api.github.com","header":"Authorization","paths":["/"],"value":"x"}`); err == nil {
		t.Error("a value on the command line was accepted")
	}
}
