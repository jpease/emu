package goproxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// smallBuffers serves h on connections whose send buffer is small, so that a response a client does not read soon
// blocks the write.
func smallBuffers(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		_ = c.(*net.TCPConn).SetWriteBuffer(4 << 10)
		return ctx
	}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// ask sends a request to srv on a connection with a small receive buffer and leaves the answer unread.
func ask(t *testing.T, srv *httptest.Server, method, path, body string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.(*net.TCPConn).SetReadBuffer(4 << 10)
	_, err = fmt.Fprintf(c, "%s %s HTTP/1.1\r\nHost: emu-goproxy:3150\r\nContent-Length: %d\r\n\r\n%s", method, path, len(body), body)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Clients that stop reading their answers lose them, and the slots they held serve the next client: on every route that
// writes to a client while it holds a slot.
func TestSlotsOfClientsThatDoNotReadAreFreed(t *testing.T) {
	pad := strings.Repeat("x", 3<<20)
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/"):
			body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[],"annotations":{"x":"%s"}}`
			if strings.Contains(r.URL.Path, "small") {
				_, _ = fmt.Fprintf(w, body, "")
			} else {
				_, _ = fmt.Fprintf(w, body, pad)
			}
		case strings.Contains(r.URL.Path, "small"):
			_, _ = io.WriteString(w, "small")
		default:
			_, _ = io.WriteString(w, pad)
		}
	}))
	t.Cleanup(big.Close)
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, path, smallPath string
		slots                 func(*Server) chan struct{}
		handler               func(*Server) http.Handler
	}{
		{name: "index", path: "/npm/large", smallPath: "/npm/small"},
		{name: "NuGet metadata", path: "/nuget/v3/registration5-semver1/large/index.json",
			smallPath: "/nuget/v3/registration5-semver1/small/index.json"},
		{name: "image tag", path: "/v2/a/large/manifests/latest", smallPath: "/v2/a/small/manifests/latest",
			handler: (*Server).Images},
		{name: "image referrers", path: "/v2/a/large/referrers/" + digest,
			smallPath: "/v2/a/small/referrers/" + digest, handler: (*Server).Images},
		{name: "GitHub download", path: "/github/o/r/raw/main/large", smallPath: "/github/o/r/raw/main/small",
			slots: func(s *Server) chan struct{} { return s.downloads }, handler: (*Server).WithGitHub},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			up := mustURL(t, big.URL)
			p := New(Config{Modules: up, SumDB: up, NPM: up, NuGet: up, GitHub: up, Images: []ImageRegistry{{Name: "docker.io", API: up}},
				CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
			p.writeWait, p.queueWait = 500*time.Millisecond, 4*time.Second
			slots, h := p.slots, http.Handler(p)
			if tc.slots != nil {
				slots = tc.slots(p)
			}
			if tc.handler != nil {
				h = tc.handler(p)
			}
			srv := smallBuffers(t, h)
			for range cap(slots) {
				ask(t, srv, http.MethodGet, tc.path, "")
			}
			for end := time.Now().Add(2 * time.Second); len(slots) < cap(slots) && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			res, err := http.ReadResponse(bufio.NewReader(ask(t, srv, http.MethodGet, tc.smallPath, "")), nil)
			if err != nil {
				t.Fatal(err)
			}
			if b, err := io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusOK {
				t.Errorf("the next client got %d %.80s (%v), want 200", res.StatusCode, b, err)
			}
		})
	}
}

// lfsBatchPath is a repository's address for batch requests.
const lfsBatchPath = "/github/o/r.git/info/lfs/objects/batch"

// Batch requests whose body never arrives take nothing from the other clients: a download and another batch request are
// served at once.
func TestStalledLFSBatchesHoldUpNobody(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "a file") }))
	t.Cleanup(up.Close)
	u := mustURL(t, up.URL)
	p := New(Config{Modules: u, SumDB: u, GitHub: u, CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	p.queueWait = 50 * time.Millisecond
	entered := make(chan struct{}, 2*maxGitHubDownloads)
	h := p.WithGitHub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Expect") != "" {
			r.Body = signalBody{r.Body, entered}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	for range cap(entered) {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: emu-goproxy:3150\r\nExpect: 100-continue\r\nContent-Length: 100\r\n\r\n", lfsBatchPath); err != nil {
			t.Fatal(err)
		}
	}
	for i := range cap(entered) {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%d of %d batch requests are read", i, cap(entered))
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/github/o/r/raw/main/f", ""},
		{http.MethodPost, lfsBatchPath, `{"operation":"download","objects":[]}`},
	} {
		if w := do(h, tc.method, tc.path, tc.body); w.Code != http.StatusOK {
			t.Errorf("%s %s beside stalled batch requests: %d %q", tc.method, tc.path, w.Code, w.Body)
		}
	}
}

// signalBody says on entered that a handler has started to read it.
type signalBody struct {
	io.ReadCloser
	entered chan<- struct{}
}

func (b signalBody) Read(p []byte) (int, error) {
	b.entered <- struct{}{}
	return b.ReadCloser.Read(p)
}

// A client that does not read the answer to its batch request, which the proxy holds in memory, loses it.
func TestUnreadLFSBatchAnswerIsDropped(t *testing.T) {
	object := `{"oid":"` + strings.Repeat("a", 64) + `","size":1}`
	body := `{"operation":"download","objects":[` + strings.Repeat(object+",", 1300) + object + `]}`
	u := mustURL(t, "http://github.invalid")
	p := New(Config{Modules: u, SumDB: u, GitHub: u, CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	p.writeWait = 200 * time.Millisecond
	done := make(chan struct{})
	h := p.WithGitHub()
	srv := smallBuffers(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		h.ServeHTTP(w, r)
	}))
	c := ask(t, srv, http.MethodPost, lfsBatchPath, body)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy still holds the answer")
	}
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(res.Body); err == nil {
		t.Errorf("a client that read late got the whole answer, %d bytes", len(b))
	}
}

// The bound is on a write the client holds up. An upstream that pauses for longer does not cut the answer, and the
// connection serves its next request after a pause of that length.
func TestWriteWaitDoesNotBoundTheUpstream(t *testing.T) {
	const wait = 100 * time.Millisecond
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first ")
		_ = http.NewResponseController(w).Flush()
		time.Sleep(3 * wait)
		_, _ = io.WriteString(w, "last")
		_ = http.NewResponseController(w).Flush()
		time.Sleep(3 * wait)
	}))
	t.Cleanup(up.Close)
	u := mustURL(t, up.URL)
	p := New(Config{Modules: u, SumDB: u, NPM: u, CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	p.writeWait = wait
	srv := smallBuffers(t, p)
	c := ask(t, srv, http.MethodGet, "/npm/a", "")
	r := bufio.NewReader(c)
	for i := range 2 {
		if i > 0 {
			time.Sleep(2 * wait)
			if _, err := io.WriteString(c, "GET /npm/a HTTP/1.1\r\nHost: emu-goproxy:3150\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
		}
		res, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatalf("answer %d: %v", i+1, err)
		}
		if b, err := io.ReadAll(res.Body); err != nil || string(b) != "first last" {
			t.Errorf("answer %d: %q, %v", i+1, b, err)
		}
	}
}
