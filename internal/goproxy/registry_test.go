package goproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// registries is a fake npm registry, PyPI (index and files host) and crates.io (index and static host), each
// counting the requests it gets by path. Index documents carry the real hosts' URLs, as the real ones do.
type registries struct {
	npm, pypi, files, index, static *httptest.Server
	mu                              sync.Mutex
	hits                            map[string]int
	accept                          string
}

func newRegistries(t *testing.T) *registries {
	g := &registries{hits: map[string]int{}}
	serve := func(name string, f func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			g.mu.Lock()
			g.hits[name+" "+r.Method+" "+r.URL.EscapedPath()]++
			if name == "npm" || name == "pypi" {
				g.accept = r.Header.Get("Accept")
			}
			g.mu.Unlock()
			f(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	g.npm = serve("npm", func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case strings.HasSuffix(p, ".tgz"):
			_, _ = io.WriteString(w, "tarball "+p)
		case p == "/left-pad" || p == "/@types%2fnode":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"versions":{"1.0.0":{"dist":{"tarball":"https://registry.npmjs.org`+strings.Replace(p, "%2f", "/", 1)+`/-/x-1.0.0.tgz"}}}}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	})
	g.pypi = serve("pypi", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/simple/requests/" {
			_, _ = io.WriteString(w, `<a href="https://files.pythonhosted.org/packages/ab/cd/ef/requests-2.0-py3-none-any.whl#sha256=00">x</a>`)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	g.files = serve("files", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "file "+r.URL.Path) })
	g.index = serve("index", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, `{"name":"x"}`+"\n") })
	g.static = serve("static", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "crate "+r.URL.Path) })
	return g
}

func (g *registries) count(k string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[k]
}

func registryProxy(t *testing.T, g *registries) *Server {
	var log bytes.Buffer
	return New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		NPM: mustURL(t, g.npm.URL), PyPI: mustURL(t, g.pypi.URL), PyPIFiles: mustURL(t, g.files.URL),
		CratesIndex: mustURL(t, g.index.URL), CratesStatic: mustURL(t, g.static.URL),
		CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: &log})
}

func getAs(h http.Handler, method, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "emu-goproxy:3150"
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// An index document's package URLs point back at the proxy, at the address the client used; the package itself is
// fetched once and then served from the cache.
func TestRegistryIndexRewriteAndCache(t *testing.T) {
	g := newRegistries(t)
	p := registryProxy(t, g)
	cases := []struct{ index, want, pkg, upstream string }{
		{"/npm/left-pad", `"http://emu-goproxy:3150/npm/left-pad/-/x-1.0.0.tgz"`, "/npm/left-pad/-/x-1.0.0.tgz", "npm GET /left-pad/-/x-1.0.0.tgz"},
		{"/npm/@types%2fnode", `"http://emu-goproxy:3150/npm/@types/node/-/x-1.0.0.tgz"`, "/npm/@types/node/-/x-1.0.0.tgz", "npm GET /@types/node/-/x-1.0.0.tgz"},
		{"/pypi/simple/requests/", `"http://emu-goproxy:3150/pypi/files/packages/ab/cd/ef/requests-2.0-py3-none-any.whl#sha256=00"`,
			"/pypi/files/packages/ab/cd/ef/requests-2.0-py3-none-any.whl", "files GET /packages/ab/cd/ef/requests-2.0-py3-none-any.whl"},
	}
	for _, tc := range cases {
		w := getAs(p, http.MethodGet, tc.index, "application/vnd.npm.install-v1+json")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "https://") {
			t.Errorf("%s: %d %s", tc.index, w.Code, w.Body)
		}
		for range 2 {
			if w := getAs(p, http.MethodGet, tc.pkg, ""); w.Code != http.StatusOK {
				t.Errorf("%s: %d %s", tc.pkg, w.Code, w.Body)
			}
		}
		if n := g.count(tc.upstream); n != 1 {
			t.Errorf("%s fetched %d times upstream, want 1 (cached)", tc.pkg, n)
		}
	}
	if g.accept != "application/vnd.npm.install-v1+json" {
		t.Errorf("Accept upstream %q", g.accept)
	}
	if n := g.count("npm GET /@types%2fnode"); n != 1 {
		t.Errorf("scoped packument asked as %v", g.hits)
	}
}

// cargo's sparse index: config.json names the proxy's download path; an index file passes through; a crate comes
// from the static host, cached.
func TestRegistryCrates(t *testing.T) {
	g := newRegistries(t)
	p := registryProxy(t, g)
	w := getAs(p, http.MethodGet, "/crates/config.json", "")
	if w.Body.String() != `{"dl":"http://emu-goproxy:3150/crates/dl","auth-required":false}`+"\n" {
		t.Errorf("config.json %s", w.Body)
	}
	for _, path := range []string{"/crates/1/a", "/crates/2/ab", "/crates/3/s/syn", "/crates/se/rd/serde"} {
		if w := getAs(p, http.MethodGet, path, ""); w.Code != http.StatusOK {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	for range 2 {
		w = getAs(p, http.MethodGet, "/crates/dl/serde/1.0.200/download", "")
	}
	if w.Body.String() != "crate /crates/serde/serde-1.0.200.crate" || g.count("static GET /crates/serde/serde-1.0.200.crate") != 1 {
		t.Errorf("crate: %s, hits %v", w.Body, g.hits)
	}
}

// Only the read protocol's paths and methods are served; nothing else reaches an upstream.
func TestRegistryRefusals(t *testing.T) {
	g := newRegistries(t)
	p := registryProxy(t, g)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPut, "/npm/left-pad", http.StatusMethodNotAllowed},
		{http.MethodPost, "/npm/-/npm/v1/security/advisories/bulk", http.StatusMethodNotAllowed},
		{http.MethodGet, "/npm/-/v1/search", http.StatusNotFound},
		{http.MethodGet, "/npm/-/whoami", http.StatusNotFound},
		{http.MethodGet, "/npm/../etc/passwd", http.StatusNotFound},
		{http.MethodGet, "/npm/left-pad/-/../../x.tgz", http.StatusNotFound},
		{http.MethodPost, "/pypi/legacy/", http.StatusMethodNotAllowed},
		{http.MethodGet, "/pypi/simple/", http.StatusNotFound},
		{http.MethodGet, "/pypi/files/packages/ab/../x.whl", http.StatusNotFound},
		{http.MethodGet, "/crates/api/v1/crates/new", http.StatusNotFound},
		{http.MethodPut, "/crates/api/v1/crates/new", http.StatusMethodNotAllowed},
		{http.MethodGet, "/crates/se/xx/serde", http.StatusNotFound},
		{http.MethodGet, "/crates/dl/serde/../x/download", http.StatusNotFound},
	} {
		if w := getAs(p, tc.method, tc.path, ""); w.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	if len(g.hits) != 0 {
		t.Errorf("refused requests reached upstream: %v", g.hits)
	}
	req := httptest.NewRequest(http.MethodGet, "/npm/left-pad", nil)
	req.Host = `evil"host`
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("bad Host: %d", w.Code)
	}
}

// Names differing only in case never share a cache file on a case-insensitive file system.
func TestCaseSafe(t *testing.T) {
	if a, b := caseSafe("JSONStream"), caseSafe("jsonstream"); a == b || a != "!j!s!o!n!stream" {
		t.Errorf("caseSafe: %q %q", a, b)
	}
}
