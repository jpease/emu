package keyproxy

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// A client's trailers, and the headers that announce them, reach no upstream, over HTTP/2 either.
func TestClientTrailersAreNotForwarded(t *testing.T) {
	type got struct {
		proto   int
		header  http.Header
		trailer http.Header
	}
	seen := make(chan got, 1)
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		seen <- got{req.ProtoMajor, req.Header, req.Trailer}
		w.Header().Set("Content-Type", gitPackType)
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	defer up.Close()
	target, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	quiet := log.New(io.Discard, "", 0)
	rt := up.Client().Transport
	for name, tc := range map[string]struct {
		h                       http.Handler
		path, contentType, body string
	}{
		"git":      {credentialHandler(gitCredential(), target, rt, quiet, newPackSlots()), "/cred/private/jpease/private/git-upload-pack", gitRequestType, "0000"},
		"provider": {newHandler(routes[Anthropic], target, heldKey, rt, quiet), "/v1/messages", "application/json", "{}"},
	} {
		fwd := httptest.NewServer(tc.h)
		req, err := http.NewRequest(http.MethodPost, fwd.URL+tc.path, io.MultiReader(strings.NewReader(tc.body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", tc.contentType)
		req.Header.Set("Te", "trailers")
		req.Trailer = http.Header{"X-Smuggled": {"value"}, "Cookie": {"a=b"}}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		fwd.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", name, res.StatusCode)
		}
		g := <-seen
		if g.proto != 2 {
			t.Errorf("%s: upstream spoke HTTP/%d", name, g.proto)
		}
		if len(g.trailer) != 0 || g.header.Get("Te") != "" || g.header.Get("Trailer") != "" {
			t.Errorf("%s: upstream got trailers %v, headers %v", name, g.trailer, g.header)
		}
	}

	// The plain credential takes no body, so a server never fills its trailers; they are dropped all the same.
	h, rec, _ := credForwarder(t)
	req := httptest.NewRequest(http.MethodGet, "/cred/github/rate_limit", nil)
	req.Header.Set("Te", "trailers")
	req.Trailer = http.Header{"X-Smuggled": {"value"}}
	if w := serve(h, req); w.Code != http.StatusOK || len(rec.reqs) != 1 {
		t.Fatalf("plain: status %d, %d upstream", w.Code, len(rec.reqs))
	}
	if out := rec.reqs[0]; len(out.Trailer) != 0 || out.Header.Get("Te") != "" {
		t.Errorf("plain: upstream got trailers %v, headers %v", out.Trailer, out.Header)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// A pack request holds its slot until its response ends: with every slot held by a stalled response the next one gets
// 503, a ref advertisement still passes, and a slot freed by an ended response is used again.
func TestGitPacksInFlightAreBounded(t *testing.T) {
	stalled := make(chan *io.PipeWriter, maxGitPacks+1)
	up := roundTrip(func(req *http.Request) (*http.Response, error) {
		res := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {gitRefsType}}, Body: http.NoBody, Request: req}
		if req.Method == http.MethodPost {
			r, w := io.Pipe()
			res.Header.Set("Content-Type", gitPackType)
			res.Body = r
			stalled <- w
		}
		return res, nil
	})
	h := credentialHandler(gitCredential(), &url.URL{Scheme: "https", Host: "github.com"}, up, log.New(io.Discard, "", 0), newPackSlots())
	pack := func() *httptest.ResponseRecorder {
		return serve(h, packRequest("/cred/private/jpease/private/git-upload-pack", []byte("0000")))
	}
	done := make(chan int, maxGitPacks+1)
	start := func() *io.PipeWriter {
		t.Helper()
		go func() { done <- pack().Code }()
		select {
		case w := <-stalled:
			return w
		case code := <-done:
			t.Fatalf("a pack request with a free slot got %d", code)
		case <-time.After(10 * time.Second):
			t.Fatal("a pack request never reached the upstream")
		}
		return nil
	}
	var open []*io.PipeWriter
	defer func() {
		for _, w := range open {
			_ = w.Close()
		}
	}()
	for range maxGitPacks {
		open = append(open, start())
	}
	extra := make(chan *httptest.ResponseRecorder, 1)
	go func() { extra <- pack() }()
	select {
	case w := <-extra:
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Fatalf("with every slot held: status %d, headers %v", w.Code, w.Header())
		}
	case w := <-stalled:
		open = append(open, w)
		t.Fatal("with every slot held, another pack request went upstream")
	}
	if w := serve(h, httptest.NewRequest(http.MethodGet, gitRefsTarget, nil)); w.Code != http.StatusOK {
		t.Errorf("refs with every pack slot held: status %d", w.Code)
	}
	_ = open[0].Close()
	if code := <-done; code != http.StatusOK {
		t.Errorf("the ended response: status %d", code)
	}
	open[0] = start()
}

// Every git credential of one forwarder draws on the same slots.
func TestGitCredentialsShareThePackSlots(t *testing.T) {
	connects, release := make(chan struct{}, maxGitPacks+1), make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		connects <- struct{}{}
		<-release
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	egress, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	a, b := gitCredential(), gitCredential()
	b.Name = "second"
	var logs syncBuffer
	h, err := Forwarder(nil, []Credential{a, b}, egress, log.New(&logs, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, maxGitPacks)
	for range maxGitPacks {
		go func() {
			serve(h, packRequest("/cred/private/jpease/private/git-upload-pack", []byte("0000")))
			done <- struct{}{}
		}()
	}
	for range maxGitPacks {
		select {
		case <-connects:
		case <-time.After(10 * time.Second):
			t.Fatal("the pack requests never reached the egress proxy")
		}
	}
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { second <- serve(h, packRequest("/cred/second/jpease/private/git-upload-pack", []byte("0000"))) }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-second:
		close(release)
	case <-connects:
		close(release)
		t.Fatal("the second credential's pack request went upstream with every slot held")
	}
	for range maxGitPacks {
		<-done
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("the second credential: status %d, want 503", w.Code)
	}
	if !bytes.Contains([]byte(logs.String()), []byte(`"POST" "/cred/second/jpease/private/git-upload-pack" 503`)) {
		t.Errorf("log:\n%s", &logs)
	}
}
