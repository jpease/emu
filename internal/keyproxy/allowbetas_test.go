package keyproxy

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// A beta named in allow_betas passes the forwarder; one not named is still refused with 403.
func TestAllowBetas(t *testing.T) {
	r := routes[Anthropic].allowing([]string{"new-thing-2026-12-01"})
	up, err := url.Parse(r.upstream)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		beta string
		code int
	}{{"new-thing-2026-12-01", http.StatusOK}, {"claude-code-20250219", http.StatusOK}, {"other-thing-2026-12-01", http.StatusForbidden}} {
		rec := &recorder{}
		h := newHandler(r, up, heldKey, rec, log.New(io.Discard, "", 0))
		req := post("/v1/messages", "{}")
		req.Header.Set("Anthropic-Beta", c.beta)
		w := serve(h, req)
		if w.Code != c.code {
			t.Errorf("%s: status %d, want %d", c.beta, w.Code, c.code)
		}
	}
	if slices.Contains(routes[Anthropic].betas, "new-thing-2026-12-01") {
		t.Error("allowing changed the built-in list")
	}
	if got := routes[OpenAI].allowing([]string{"x-2026-01-01"}); got.betas != nil {
		t.Error("openai route started checking betas")
	}
}

func TestParseBetaList(t *testing.T) {
	bs, err := ParseBetaList("a-b-2026-01-02,c-2026-03-04,a-b-2026-01-02")
	if err != nil || FormatBetaList(bs) != "a-b-2026-01-02,c-2026-03-04" {
		t.Errorf("%v, %v", bs, err)
	}
	if bs, err := ParseBetaList(""); err != nil || bs != nil {
		t.Errorf(`"": %v, %v`, bs, err)
	}
	for _, s := range []string{"claude-code-20250219", "Foo-2026-01-02", "foo-2026-1-2", "foo", "a,", "foo-2026-01-02 ", "web-search-2026-01-02", "-x-2026-01-02", "x-2026-01-02\n"} {
		if _, err := ParseBetaList(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
