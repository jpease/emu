package keyproxy

import (
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A session chooses the method and the path, so no handler may log them at their full length.
func TestLogLinesAreBounded(t *testing.T) {
	provider, _, providerLog := forwarder(t, Anthropic)
	cred, _, credLog := credForwarder(t)
	git, gitLog := gitForwarder(t, &gitUpstream{})
	noRouteLog := &syncBuffer{}
	egress, _ := url.Parse("http://proxy.invalid:3128")
	noRoute, err := Forwarder(nil, []Credential{githubCredential()}, egress, log.New(noRouteLog, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 1<<20)
	for _, c := range []struct {
		name, prefix string
		h            http.Handler
		logs         *syncBuffer
	}{
		{"provider", "/v1/", provider, providerLog},
		{"credential", "/cred/github/", cred, credLog},
		{"git credential", gitCredential().Path() + "/", git, gitLog},
		{"no route", "/", noRoute, noRouteLog},
	} {
		serve(c.h, httptest.NewRequest(http.MethodGet, c.prefix+long, nil))
		serve(c.h, httptest.NewRequest(long, c.prefix+"x", nil))
		lines := strings.Split(strings.TrimSuffix(c.logs.String(), "\n"), "\n")
		if len(lines) != 2 {
			t.Errorf("%s: %d log lines, want 2", c.name, len(lines))
		}
		for _, l := range lines {
			if len(l) > 1024 {
				t.Errorf("%s: a log line of %d bytes", c.name, len(l))
			}
		}
	}
}
