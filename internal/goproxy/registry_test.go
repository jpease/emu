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

// registries is a fake npm registry, PyPI (index and files host), crates.io (index and static host), Hex's repository
// and rustup's dist server, each counting the requests it gets by path. Index documents carry the real hosts' URLs, as
// the real ones do.
type registries struct {
	npm, pypi, files, index, static, hex, builds, rustup *httptest.Server
	mu                                                   sync.Mutex
	hits                                                 map[string]int
	accept                                               string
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
		case p == "/left-pad" || p == "/@types%2fnode" || p == "/@_sh%2fstrapi-plugin-ckeditor" || p == "/@-xun%2ffs":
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
	// Hex's and rustup's documents name their real hosts; the proxy passes them unchanged (the client checks a
	// signature or a hash over them).
	g.hex = serve("hex", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Hex-Freshness", "signed "+r.URL.Path)
		_, _ = io.WriteString(w, "\x1f\x8bhex "+r.URL.Path+" https://repo.hex.pm/tarballs/x")
	})
	g.builds = serve("builds", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "build "+r.URL.Path) })
	g.rustup = serve("rustup", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `url = "https://static.rust-lang.org`+r.URL.Path+`"`)
	})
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
		Hex: mustURL(t, g.hex.URL), HexBuilds: mustURL(t, g.builds.URL), Rustup: mustURL(t, g.rustup.URL),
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
		{"/npm/@_sh%2fstrapi-plugin-ckeditor", `"http://emu-goproxy:3150/npm/@_sh/strapi-plugin-ckeditor/-/x-1.0.0.tgz"`,
			"/npm/@_sh/strapi-plugin-ckeditor/-/x-1.0.0.tgz", "npm GET /@_sh/strapi-plugin-ckeditor/-/x-1.0.0.tgz"},
		{"/npm/@-xun%2ffs", `"http://emu-goproxy:3150/npm/@-xun/fs/-/x-1.0.0.tgz"`, "/npm/@-xun/fs/-/x-1.0.0.tgz", "npm GET /@-xun/fs/-/x-1.0.0.tgz"},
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

// Hex's repository (HEX_MIRROR) and rustup's dist server (RUSTUP_DIST_SERVER): each path maps to the same path on its
// upstream and its bytes pass unchanged; the registry resources and channel manifests are asked upstream every time,
// a tarball or a dated file once. Hex's installs come from builds.hex.pm. The header Hex checks a registry
// resource's freshness by passes.
func TestRegistryHexAndRustup(t *testing.T) {
	g := newRegistries(t)
	p := registryProxy(t, g)
	for _, tc := range []struct {
		path, upstream, body string
		hits                 int
	}{
		{"/hex/names", "hex GET /names", "\x1f\x8bhex /names https://repo.hex.pm/tarballs/x", 2},
		{"/hex/versions", "hex GET /versions", "\x1f\x8bhex /versions https://repo.hex.pm/tarballs/x", 2},
		{"/hex/packages/phoenix_live_view", "hex GET /packages/phoenix_live_view", "\x1f\x8bhex /packages/phoenix_live_view https://repo.hex.pm/tarballs/x", 2},
		{"/hex/keys/intermediate", "hex GET /keys/intermediate", "\x1f\x8bhex /keys/intermediate https://repo.hex.pm/tarballs/x", 2},
		{"/hex/keys/signing", "hex GET /keys/signing", "\x1f\x8bhex /keys/signing https://repo.hex.pm/tarballs/x", 2},
		{"/hex/installs/hex.csv", "builds GET /installs/hex.csv", "build /installs/hex.csv", 2},
		{"/hex/installs/hex-1.x.csv", "builds GET /installs/hex-1.x.csv", "build /installs/hex-1.x.csv", 2},
		{"/hex/installs/hex.csv.signed", "builds GET /installs/hex.csv.signed", "build /installs/hex.csv.signed", 2},
		{"/hex/installs/rebar.csv", "builds GET /installs/rebar.csv", "build /installs/rebar.csv", 2},
		{"/hex/installs/rebar3-1.x.csv.signed", "builds GET /installs/rebar3-1.x.csv.signed", "build /installs/rebar3-1.x.csv.signed", 2},
		{"/hex/installs/1.20.0/hex-2.8.0-otp-29.ez", "builds GET /installs/1.20.0/hex-2.8.0-otp-29.ez", "build /installs/1.20.0/hex-2.8.0-otp-29.ez", 2},
		{"/hex/installs/1.16.0/hex-2.8.0.ez", "builds GET /installs/1.16.0/hex-2.8.0.ez", "build /installs/1.16.0/hex-2.8.0.ez", 2},
		{"/hex/installs/1.18.4/rebar3-3.28.0-otp-29", "builds GET /installs/1.18.4/rebar3-3.28.0-otp-29", "build /installs/1.18.4/rebar3-3.28.0-otp-29", 2},
		{"/hex/installs/1.15.0-rc.0/rebar3-3.22.0", "builds GET /installs/1.15.0-rc.0/rebar3-3.22.0", "build /installs/1.15.0-rc.0/rebar3-3.22.0", 2},
		{"/hex/tarballs/phoenix-1.7.14.tar", "hex GET /tarballs/phoenix-1.7.14.tar", "\x1f\x8bhex /tarballs/phoenix-1.7.14.tar https://repo.hex.pm/tarballs/x", 1},
		{"/hex/tarballs/plug-1.0.0-rc.1.tar", "hex GET /tarballs/plug-1.0.0-rc.1.tar", "\x1f\x8bhex /tarballs/plug-1.0.0-rc.1.tar https://repo.hex.pm/tarballs/x", 1},
		{"/rustup/dist/channel-rust-stable.toml", "rustup GET /dist/channel-rust-stable.toml", `url = "https://static.rust-lang.org/dist/channel-rust-stable.toml"`, 2},
		{"/rustup/dist/channel-rust-1.80.0.toml.sha256", "rustup GET /dist/channel-rust-1.80.0.toml.sha256", `url = "https://static.rust-lang.org/dist/channel-rust-1.80.0.toml.sha256"`, 2},
		{"/rustup/dist/2024-07-25/channel-rust-nightly.toml", "rustup GET /dist/2024-07-25/channel-rust-nightly.toml", `url = "https://static.rust-lang.org/dist/2024-07-25/channel-rust-nightly.toml"`, 1},
		{"/rustup/dist/2024-07-25/rustc-1.80.0-aarch64-unknown-linux-gnu.tar.xz", "rustup GET /dist/2024-07-25/rustc-1.80.0-aarch64-unknown-linux-gnu.tar.xz",
			`url = "https://static.rust-lang.org/dist/2024-07-25/rustc-1.80.0-aarch64-unknown-linux-gnu.tar.xz"`, 1},
	} {
		for range 2 {
			if w := getAs(p, http.MethodGet, tc.path, ""); w.Code != http.StatusOK || w.Body.String() != tc.body {
				t.Errorf("%s: %d %q, want %q", tc.path, w.Code, w.Body, tc.body)
			}
		}
		if n := g.count(tc.upstream); n != tc.hits {
			t.Errorf("%s: %q asked %d times upstream, want %d; hits %v", tc.path, tc.upstream, n, tc.hits, g.hits)
		}
	}
	if w := getAs(p, http.MethodGet, "/hex/packages/plug", ""); w.Header().Get("X-Hex-Freshness") != "signed /packages/plug" {
		t.Errorf("X-Hex-Freshness %q", w.Header().Get("X-Hex-Freshness"))
	}
	if w := getAs(p, http.MethodHead, "/hex/packages/plug", ""); w.Code != http.StatusOK || g.count("hex HEAD /packages/plug") != 1 {
		t.Errorf("HEAD /hex/packages/plug: %d, hits %v", w.Code, g.hits)
	}
}

// A proxy whose Config leaves Hex or rustup unset answers their paths 404.
func TestRegistryHexAndRustupOff(t *testing.T) {
	p := New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard})
	for _, path := range []string{"/hex/names", "/hex/tarballs/plug-1.0.0.tar", "/hex/installs/hex.csv", "/rustup/dist/channel-rust-stable.toml"} {
		if w := getAs(p, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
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
		{http.MethodGet, "/npm/_x", http.StatusNotFound},
		{http.MethodGet, "/npm/-x", http.StatusNotFound},
		{http.MethodGet, "/npm/@./x", http.StatusNotFound},
		{http.MethodGet, "/npm/@../x", http.StatusNotFound},
		{http.MethodGet, "/npm/@a/.b", http.StatusNotFound},
		{http.MethodGet, "/npm/@a/..", http.StatusNotFound},
		{http.MethodGet, "/npm/left-pad/-/../../x.tgz", http.StatusNotFound},
		{http.MethodPost, "/pypi/legacy/", http.StatusMethodNotAllowed},
		{http.MethodGet, "/pypi/simple/", http.StatusNotFound},
		{http.MethodGet, "/pypi/files/packages/ab/../x.whl", http.StatusNotFound},
		{http.MethodGet, "/crates/api/v1/crates/new", http.StatusNotFound},
		{http.MethodPut, "/crates/api/v1/crates/new", http.StatusMethodNotAllowed},
		{http.MethodGet, "/crates/se/xx/serde", http.StatusNotFound},
		{http.MethodGet, "/crates/dl/serde/../x/download", http.StatusNotFound},
		{http.MethodPut, "/hex/packages/plug", http.StatusMethodNotAllowed},
		{http.MethodPost, "/hex/publish", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/hex/tarballs/plug-1.0.0.tar", http.StatusMethodNotAllowed},
		{http.MethodGet, "/hex/", http.StatusNotFound},
		{http.MethodGet, "/hex/public_key", http.StatusNotFound},
		{http.MethodGet, "/hex/repos/acme/packages/secret", http.StatusNotFound},
		{http.MethodGet, "/hex/keys/other", http.StatusNotFound},
		{http.MethodPost, "/hex/installs/hex.csv", http.StatusMethodNotAllowed},
		{http.MethodGet, "/hex/installs/", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/public_keys.html", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/other.csv", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/1.20.0/other-1.0.0.ez", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/../names", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/1.20.0/../hex.csv", http.StatusNotFound},
		{http.MethodGet, "/hex/installs/%2e%2e/hex.csv", http.StatusNotFound},
		{http.MethodGet, "/hex/api/packages/plug", http.StatusNotFound},
		{http.MethodGet, "/hex/packages/Plug", http.StatusNotFound},
		{http.MethodGet, "/hex/packages/../names", http.StatusNotFound},
		{http.MethodGet, "/hex/packages/plug/releases", http.StatusNotFound},
		{http.MethodGet, "/hex/tarballs/plug.tar", http.StatusNotFound},
		{http.MethodGet, "/hex/tarballs/plug-1.0.0.tar.gz", http.StatusNotFound},
		{http.MethodGet, "/hex/tarballs/../plug-1.0.0.tar", http.StatusNotFound},
		{http.MethodGet, "/hex/tarballs/plug-1.0.0%2e.tar", http.StatusNotFound},
		{http.MethodPut, "/rustup/dist/channel-rust-stable.toml", http.StatusMethodNotAllowed},
		{http.MethodPost, "/rustup/dist/2024-07-25/rustc-1.80.0-x.tar.xz", http.StatusMethodNotAllowed},
		{http.MethodGet, "/rustup/rustup/release-stable.toml", http.StatusNotFound},
		{http.MethodGet, "/rustup/rustup/dist/aarch64-unknown-linux-gnu/rustup-init", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/rustc-1.80.0-aarch64-unknown-linux-gnu.tar.xz", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/channel-rust-stable.toml/x", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/2024-7-25/rustc-1.80.0-x.tar.xz", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/2024-07-25/../channel-rust-stable.toml", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/2024-07-25/.hidden", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/2024-07-25/%2e%2e", http.StatusNotFound},
		{http.MethodGet, "/rustup/dist/2024-07-25/a/b.tar.xz", http.StatusNotFound},
		{http.MethodGet, "/rustup/static/rust-1.80.0.tar.gz", http.StatusNotFound},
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
