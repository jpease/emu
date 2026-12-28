package goproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// upstream is a fake proxy.golang.org, sum.golang.org and storage.googleapis.com: the module proxy redirects .zip
// downloads to the zip host, as the real one does, and every request is counted by path.
type upstream struct {
	t                  *testing.T
	modules, sum, zips *httptest.Server
	mu                 sync.Mutex
	hits               map[string]int
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{t: t, hits: map[string]int{}}
	u.zips = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hit("zips" + r.URL.Path)
		_, _ = io.WriteString(w, "zip bytes of "+r.URL.Path)
	}))
	u.modules = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hit(r.Method + " " + r.URL.Path)
		switch {
		case strings.Contains(r.URL.Path, "evil"):
			http.Redirect(w, r, "http://attacker.example/x", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, ".zip"):
			http.Redirect(w, r, u.zips.URL+"/signed"+r.URL.Path+"?sig=x", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/@v/list"):
			_, _ = io.WriteString(w, "v1.0.0\nv1.1.0\n")
		case strings.HasSuffix(r.URL.Path, "/@latest"), strings.HasSuffix(r.URL.Path, ".info"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"Version":"v1.1.0"}`)
		case strings.HasSuffix(r.URL.Path, ".mod") && strings.Contains(r.URL.Path, "missing"):
			http.Error(w, "not found: missing", http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, ".mod"):
			_, _ = io.WriteString(w, "module example.com/m\n")
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	u.sum = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hit("sum " + r.URL.Path)
		_, _ = io.WriteString(w, "sumdb "+r.URL.Path)
	}))
	t.Cleanup(func() { u.zips.Close(); u.modules.Close(); u.sum.Close() })
	return u
}

func (u *upstream) hit(p string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.hits[p]++
}

func (u *upstream) count(p string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[p]
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// newProxy is the proxy in front of u, caching in a fresh directory, and its log.
func newProxy(t *testing.T, u *upstream) (*Server, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	var log bytes.Buffer
	return New(Config{
		Modules: mustURL(t, u.modules.URL), SumDB: mustURL(t, u.sum.URL), Redirects: []string{u.zips.URL},
		CacheDir: dir, CacheCap: DefaultCap, Log: &log,
	}), dir, &log
}

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// The protocol's paths are served from the upstream, a .zip by following the module proxy's redirect to the zip host
// server-side, so the client never sees that host.
func TestServesProtocolPaths(t *testing.T) {
	u := newUpstream(t)
	p, _, _ := newProxy(t, u)
	for path, want := range map[string]string{
		"/example.com/!m/@v/list":           "v1.0.0\nv1.1.0\n",
		"/example.com/!m/@latest":           `{"Version":"v1.1.0"}`,
		"/example.com/!m/@v/v1.1.0.info":    `{"Version":"v1.1.0"}`,
		"/example.com/!m/@v/v1.1.0.mod":     "module example.com/m\n",
		"/example.com/!m/@v/v1.1.0.zip":     "zip bytes of /signed/example.com/!m/@v/v1.1.0.zip",
		"/golang.org/x/mod/@v/v0.1.0-0.mod": "module example.com/m\n",
	} {
		w := get(t, p, http.MethodGet, path)
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("GET %s = %d %q, want 200 %q", path, w.Code, w.Body.String(), want)
		}
		if w.Header().Get("Location") != "" {
			t.Errorf("GET %s passed a redirect to the client", path)
		}
	}
	if u.count("zips/signed/example.com/!m/@v/v1.1.0.zip") != 1 {
		t.Errorf("the zip host was not asked: %v", u.hits)
	}
	if ct := get(t, p, http.MethodGet, "/example.com/!m/@v/v1.1.0.zip").Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("zip content type %q", ct)
	}
	if w := get(t, p, http.MethodHead, "/example.com/!m/@v/v1.1.0.mod"); w.Code != http.StatusOK {
		t.Errorf("HEAD = %d", w.Code)
	}
}

// An .info for a branch is a query whose answer moves, so it is asked upstream each time; a complete version's once.
func TestBranchInfoIsNotCached(t *testing.T) {
	u := newUpstream(t)
	p, _, _ := newProxy(t, u)
	for _, tc := range []struct {
		file string
		want int
	}{{"v1-maint.info", 2}, {"v1.1.0.info", 1}} {
		for range 2 {
			if w := get(t, p, http.MethodGet, "/example.com/m/@v/"+tc.file); w.Code != http.StatusOK {
				t.Errorf("%s = %d", tc.file, w.Code)
			}
		}
		if n := u.count("GET /example.com/m/@v/" + tc.file); n != tc.want {
			t.Errorf("%s asked upstream %d times, want %d", tc.file, n, tc.want)
		}
	}
}

// Only GET and HEAD: every other method is refused before anything is fetched or written.
func TestRefusesOtherMethods(t *testing.T) {
	u := newUpstream(t)
	p, dir, _ := newProxy(t, u)
	for _, m := range []string{http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodPatch, http.MethodOptions, "CONNECT"} {
		w := get(t, p, m, "/example.com/m/@v/v1.0.0.zip")
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s = %d (Allow %q), want 405", m, w.Code, w.Header().Get("Allow"))
		}
	}
	if n := len(u.hits); n != 0 {
		t.Errorf("a refused method reached the upstream: %v", u.hits)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a refused method wrote the cache: %v", entries)
	}
}

// Anything but the protocol's paths, with a module path and version in their escaped form, is 404 without an upstream
// request: no traversal out of the cache, no upper case (which would collide on a case-insensitive disk), no other
// checksum database.
func TestRefusesOtherPaths(t *testing.T) {
	u := newUpstream(t)
	p, _, _ := newProxy(t, u)
	for _, path := range []string{
		"/", "/example.com/m", "/example.com/m/@v/", "/example.com/m/@v/v1.0.0", "/example.com/m/@v/v1.0.0.txt",
		"/example.com/m/@v/v1.0.0.zip/x", "/example.com/M/@v/list", "/example.com/m/@v/V1.0.0.mod",
		"/example.com/../m/@v/list", "/example.com/./m/@v/list", "/../etc/@v/list", "/example.com//m/@v/list",
		"/example.com/m/@v/v1.0.0%2f..%2f..%2fx.mod", "/example.com/m/@v/..mod", "/example.com/m/@v/v.mod",
		"/localhost/m/@v/list", "/-x.com/m/@v/list", "/example.com/!M/@v/list", "/example.com/m!/@v/list",
		"/example.com/.m/@v/list", "/example.com/m./@v/list", "/example.com/m/@v/v1@x.mod", "/example.com/m/@latest/x",
		"/sumdb/sum.golang.org", "/sumdb/other.example/supported", "/sumdb/sum.golang.org/lookup/x",
		"/sumdb/sum.golang.org/tile/8/0/../x", "/sumdb/sum.golang.org/upload", "/@v/list", "/example.com/@v/list/x",
	} {
		if w := get(t, p, http.MethodGet, path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, w.Code)
		}
	}
	if len(u.hits) != 0 {
		t.Errorf("a refused path reached the upstream: %v", u.hits)
	}
}

// A version's .info, .mod and .zip are fetched once: the next request is served from the cache, a hit marks the file
// used, and a list or latest request, which changes upstream, always goes there.
func TestCacheHitAvoidsUpstream(t *testing.T) {
	u := newUpstream(t)
	p, dir, _ := newProxy(t, u)
	const zip = "/example.com/m/@v/v1.0.0.zip"
	for range 3 {
		if w := get(t, p, http.MethodGet, zip); w.Code != http.StatusOK {
			t.Fatalf("GET = %d", w.Code)
		}
	}
	if n := u.count("GET " + zip); n != 1 {
		t.Errorf("the module proxy was asked %d times for a cached zip", n)
	}
	cached := filepath.Join(dir, "example.com", "m", "@v", "v1.0.0.zip")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(cached, old, old); err != nil {
		t.Fatal(err)
	}
	get(t, p, http.MethodGet, zip)
	if info, err := os.Stat(cached); err != nil || !info.ModTime().After(old.Add(time.Minute)) {
		t.Errorf("a cache hit did not mark the file used: %v %v", info.ModTime(), err)
	}
	get(t, p, http.MethodGet, "/example.com/m/@v/list")
	get(t, p, http.MethodGet, "/example.com/m/@v/list")
	if n := u.count("GET /example.com/m/@v/list"); n != 2 {
		t.Errorf("the version list was asked %d times, want every time", n)
	}
}

// The upstream's not-found answers pass through so the go command tries its next source; they and every failure are
// never cached; a redirect anywhere but the zip host is refused.
func TestUpstreamFailures(t *testing.T) {
	u := newUpstream(t)
	p, dir, _ := newProxy(t, u)
	if w := get(t, p, http.MethodGet, "/example.com/missing/@v/v1.0.0.mod"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "not found") {
		t.Errorf("missing module = %d %q", w.Code, w.Body.String())
	}
	if w := get(t, p, http.MethodGet, "/example.com/evil/@v/v1.0.0.info"); w.Code != http.StatusBadGateway {
		t.Errorf("redirect off the zip host = %d", w.Code)
	}
	if w := get(t, p, http.MethodGet, "/example.com/evil/@v/v1.0.0.info"); w.Code != http.StatusBadGateway {
		t.Errorf("second try = %d", w.Code)
	}
	var files []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if len(files) != 0 {
		t.Errorf("a failure was cached: %v", files)
	}
}

// The checksum database is proxied: supported answers 200 without asking upstream, lookups, tiles and latest pass
// through to sum.golang.org, and nothing of it is cached.
func TestSumDBPassThrough(t *testing.T) {
	u := newUpstream(t)
	p, dir, _ := newProxy(t, u)
	if w := get(t, p, http.MethodGet, "/sumdb/sum.golang.org/supported"); w.Code != http.StatusOK {
		t.Errorf("supported = %d", w.Code)
	}
	for _, path := range []string{"/lookup/example.com/!m@v1.0.0", "/tile/8/0/x001/234", "/tile/8/1/005.p/7",
		"/tile/8/data/000", "/latest"} {
		for range 2 {
			w := get(t, p, http.MethodGet, "/sumdb/sum.golang.org"+path)
			if w.Code != http.StatusOK || w.Body.String() != "sumdb "+path {
				t.Errorf("GET %s = %d %q", path, w.Code, w.Body.String())
			}
		}
		if n := u.count("sum " + path); n != 2 {
			t.Errorf("%s reached sum.golang.org %d times, want 2 (no cache)", path, n)
		}
	}
	if u.count("sum /supported") != 0 {
		t.Error("supported was asked upstream")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the checksum database was cached: %v", entries)
	}
}

// Each request logs its client's address (no port), method, escaped path and status, and nothing else (no header, no
// query). emu counts a verify run's upstream errors from these lines (D-181).
func TestLogsMethodPathStatus(t *testing.T) {
	u := newUpstream(t)
	p, _, log := newProxy(t, u)
	get(t, p, http.MethodPut, "/example.com/m/@v/v1.0.0.zip?token=secret")
	get(t, p, http.MethodGet, "/example.com/m/@v/v1.0.0.mod")
	get(t, p, http.MethodGet, "/x%0aforged")
	out := log.String()
	// httptest.NewRequest's client is 192.0.2.1:1234.
	for _, want := range []string{" 192.0.2.1 PUT /example.com/m/@v/v1.0.0.zip 405\n", " 192.0.2.1 GET /example.com/m/@v/v1.0.0.mod 200\n",
		" 192.0.2.1 GET /x%0aforged 404\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") || strings.Count(out, "\n") != 3 {
		t.Errorf("log:\n%s", out)
	}
}

// A session chooses the method and the path, so a line holds neither at its full length. It keeps the six fields emu
// reads a verify run's failed fetches from.
func TestLogLinesAreBounded(t *testing.T) {
	u := newUpstream(t)
	p, _, log := newProxy(t, u)
	long := strings.Repeat("a", 1<<20)
	get(t, p, http.MethodGet, "/"+long)
	get(t, p, long, "/x")
	lines := strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d log lines, want 2", len(lines))
	}
	for _, l := range lines {
		if len(l) > 1024 || len(strings.Fields(l)) != 6 {
			t.Errorf("a log line of %d bytes and %d fields", len(l), len(strings.Fields(l)))
		}
	}
}

// fetchThrough serves h on a socket and returns what a client reads of target: the body and the error.
func fetchThrough(t *testing.T, h http.Handler, target string) (string, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + target)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

// An answer the upstream cut off, or one over its size limit, never ends as a complete body.
func TestTruncatedUpstreamAbortsTheResponse(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "v1.0.0\n")
		_ = http.NewResponseController(w).Flush()
		if !strings.HasPrefix(r.URL.Path, "/whole") {
			panic(http.ErrAbortHandler)
		}
	}))
	defer up.Close()
	var log bytes.Buffer
	p := New(Config{Modules: mustURL(t, up.URL), SumDB: mustURL(t, up.URL), NPM: mustURL(t, up.URL),
		CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: &log})

	for _, target := range []string{"/npm/left-pad", "/example.com/m/@v/list"} {
		if body, err := fetchThrough(t, p, target); err == nil {
			t.Errorf("%s: client got a complete body %q", target, body)
		}
	}
	for _, tc := range []struct {
		limit    int64
		complete bool
	}{{6, false}, {7, true}} {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.pass(w, r, mustURL(t, up.URL+"/whole"), tc.limit) })
		if body, err := fetchThrough(t, h, "/"); (err == nil) != tc.complete {
			t.Errorf("limit %d of a 7 byte answer: body %q, err %v; want complete = %v", tc.limit, body, err, tc.complete)
		}
	}
	if !strings.Contains(log.String(), "GET /example.com/m/@v/list 200") {
		t.Errorf("an aborted request is missing from the log:\n%s", log.String())
	}
}
