package goproxy

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/BurntSushi/toml"
)

// imageRegistry is a fake image registry with its token service and the host it redirects blob downloads to. The
// registry answers 401 without the token the token service issued for the repository, as the public default registry
// does, and records every request it gets (method, path and Authorization header) and every header name it saw.
type imageRegistry struct {
	api, auth, cdn *httptest.Server
	mu             sync.Mutex
	hits           map[string]int // "METHOD /path" on the registry
	tokens         int            // token requests
	scopes         []string       // the scope and service of each token request
	auths          []string       // the Authorization headers the registry and the CDN saw
	headers        map[string]bool
	manifests      map[string][]byte // by tag or digest
	claims         map[string]string // the Docker-Content-Digest the registry claims, by tag
	blobs          map[string][]byte // by digest; served by the CDN after a redirect
	referrers      map[string][]byte // by digest; nil answers 404, as a registry without the API does
	deny           bool              // answer 401 even with a token: a repository that is missing or private
	apiFail        int               // when set, the registry answers every request with this status
	authFail       int               // when set, the token service does
	cdnLength      int64             // when set, the CDN announces this length and sends nothing
}

// set changes g's answers under its lock, as its servers read them from their own goroutines.
func (g *imageRegistry) set(f func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f()
}

func sha(b []byte) string { return digestOf("sha256", b).String() }

var (
	testLayer    = []byte("layer bytes")
	testConfig   = []byte(`{"architecture":"arm64"}`)
	testManifest = []byte(`{"schemaVersion":2,"config":{"digest":"` + sha(testConfig) + `"},"layers":[{"digest":"` +
		sha(testLayer) + `"}]}`)
	testIndex = []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"digest":"` +
		sha(testManifest) + `"}]}`)
)

func newImageRegistry(t *testing.T) *imageRegistry {
	g := &imageRegistry{hits: map[string]int{}, headers: map[string]bool{},
		manifests: map[string][]byte{"latest": testIndex, sha(testIndex): testIndex, sha(testManifest): testManifest},
		claims:    map[string]string{"latest": sha(testIndex)},
		blobs:     map[string][]byte{sha(testLayer): testLayer, sha(testConfig): testConfig}}
	g.auth = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.tokens++
		g.scopes = append(g.scopes, r.URL.Query().Get("service")+" "+r.URL.Query().Get("scope"))
		fail := g.authFail
		g.mu.Unlock()
		if fail != 0 {
			http.Error(w, "down", fail)
			return
		}
		_, _ = fmt.Fprintf(w, `{"token":"pull %s","expires_in":300}`, r.URL.Query().Get("scope"))
	}))
	g.cdn = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.record(r, "cdn ")
		g.mu.Lock()
		b, n := g.blobs[r.URL.Path[1:]], g.cdnLength
		g.mu.Unlock()
		if n != 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(b)
	}))
	g.api = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(func() { g.api.Close(); g.auth.Close(); g.cdn.Close() })
	return g
}

func (g *imageRegistry) record(r *http.Request, prefix string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hits[prefix+r.Method+" "+r.URL.Path]++
	g.auths = append(g.auths, r.Header.Get("Authorization"))
	for k := range r.Header {
		g.headers[k] = true
	}
}

func (g *imageRegistry) serve(w http.ResponseWriter, r *http.Request) {
	g.record(r, "")
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v2/"), "/")
	n := len(parts)
	name, kind, ref := strings.Join(parts[:n-2], "/"), parts[n-2], parts[n-1]
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.apiFail != 0 {
		http.Error(w, "failed", g.apiFail)
		return
	}
	if g.deny || r.Header.Get("Authorization") != "Bearer pull repository:"+name+":pull" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://elsewhere.invalid/token",service="x"`)
		http.Error(w, `{"errors":[{"code":"UNAUTHORIZED"}]}`, http.StatusUnauthorized)
		return
	}
	switch kind {
	case "manifests":
		b, ok := g.manifests[ref]
		if !ok {
			http.Error(w, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", cmpOr(g.claims[ref], ref))
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	case "referrers":
		b, ok := g.referrers[ref]
		if !ok {
			http.Error(w, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	case "blobs":
		if _, ok := g.blobs[ref]; !ok {
			http.Error(w, `{"errors":[{"code":"BLOB_UNKNOWN"}]}`, http.StatusNotFound)
			return
		}
		http.Redirect(w, r, g.cdn.URL+"/"+ref, http.StatusTemporaryRedirect)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (g *imageRegistry) count(k string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[k]
}

// registry is g as the image route's registry of the image names under name.
func (g *imageRegistry) registry(t *testing.T, name, service string) ImageRegistry {
	return ImageRegistry{Name: name, API: mustURL(t, g.api.URL), Token: mustURL(t, g.auth.URL+"/token"), Service: service,
		Redirects: []string{g.cdn.URL}}
}

// imageProxy is the image route in front of g, caching in a fresh directory.
func imageProxy(t *testing.T, g *imageRegistry) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	return New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		Images: []ImageRegistry{g.registry(t, "docker.io", "registry.test")}, CacheDir: dir, CacheCap: DefaultCap, Log: io.Discard}).Images(), dir
}

// cachedFiles are the files under dir, temporary ones included.
func cachedFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// The API root answers without the registry, and says it speaks the registry API.
func TestImageRoot(t *testing.T) {
	g := newImageRegistry(t)
	h, _ := imageProxy(t, g)
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		w := get(t, h, m, "/v2/")
		if w.Code != http.StatusOK || w.Header().Get("Docker-Distribution-API-Version") != "registry/2.0" {
			t.Errorf("%s /v2/ = %d %v", m, w.Code, w.Header())
		}
	}
	if len(g.hits) != 0 {
		t.Errorf("the root reached the registry: %v", g.hits)
	}
}

// Every method but GET and HEAD is 405, so nothing can be pushed; every path but those the route serves is 404,
// the push and listing paths among them; neither reaches the registry.
func TestImageRefusals(t *testing.T) {
	g := newImageRegistry(t)
	h, _ := imageProxy(t, g)
	d := sha(testLayer)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		for _, p := range []string{"/v2/", "/v2/library/a/blobs/uploads/", "/v2/library/a/manifests/latest",
			"/v2/library/a/blobs/" + d} {
			if w := get(t, h, m, p); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s = %d, want 405", m, p, w.Code)
			}
		}
	}
	for _, p := range []string{
		"/", "/v2", "/v2/_catalog", "/v2/library/a/tags/list", "/v2/library/a/blobs/uploads/",
		"/v2/library/a/blobs/uploads/123", "/v2/library/a/referrers/latest", "/v2/library/a/referrers/" + d[:20], "/v2/library/a/blobs/latest",
		"/v2/library/A/manifests/latest", "/v2/library/../a/manifests/latest", "/v2/library/%2e%2e/manifests/latest",
		"/v2/library//a/manifests/latest", "/v2/manifests/latest", "/v2/library/a/manifests/" + d[:20],
		"/v2/library/a/manifests/sha256:" + strings.Repeat("A", 64), "/v2/library/a/manifests/.hidden",
		"/v2/" + strings.Repeat("a/", 300) + "manifests/latest", "/v2/library/a/manifests/latest/",
		"/sumdb/sum.golang.org/supported", "/npm/left-pad",
	} {
		if w := get(t, h, http.MethodGet, p); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, w.Code)
		}
	}
	if len(g.hits) != 0 || g.tokens != 0 {
		t.Errorf("refused requests reached the registry: %v, %d tokens", g.hits, g.tokens)
	}
}

// A pull: the tag's manifest passes through uncached, with the digest of its bytes; manifests and blobs by digest are
// fetched once (a blob through the registry's redirect) and then served from the cache, HEAD and ranges included.
func TestImagePull(t *testing.T) {
	g := newImageRegistry(t)
	h, _ := imageProxy(t, g)
	for range 2 {
		w := get(t, h, http.MethodGet, "/v2/library/alpine/manifests/latest")
		if w.Code != http.StatusOK || w.Body.String() != string(testIndex) ||
			w.Header().Get("Docker-Content-Digest") != sha(testIndex) || w.Header().Get("Content-Type") != ociIndex {
			t.Fatalf("tag = %d %v %q", w.Code, w.Header(), w.Body)
		}
	}
	if n := g.count("GET /v2/library/alpine/manifests/latest"); n != 3 { // 401, 200 with the new token, 200 with the kept one
		t.Errorf("tag fetched %d times upstream, want 3 (uncached)", n)
	}
	for _, c := range []struct{ path, body, ctype string }{
		{"/v2/library/alpine/manifests/" + sha(testIndex), string(testIndex), ociIndex},
		{"/v2/library/alpine/manifests/" + sha(testManifest), string(testManifest), ociManifest},
		{"/v2/library/alpine/blobs/" + sha(testLayer), string(testLayer), "application/octet-stream"},
	} {
		for i := range 2 {
			w := get(t, h, http.MethodGet, c.path)
			if w.Code != http.StatusOK || w.Body.String() != c.body || w.Header().Get("Content-Type") != c.ctype ||
				!strings.HasSuffix(c.path, w.Header().Get("Docker-Content-Digest")) {
				t.Errorf("GET %s (%d) = %d %v %q", c.path, i, w.Code, w.Header(), w.Body)
			}
		}
		if n := g.count("GET " + c.path); n != 1 {
			t.Errorf("%s fetched %d times upstream, want 1", c.path, n)
		}
		if w := get(t, h, http.MethodHead, c.path); w.Code != http.StatusOK || w.Body.Len() != 0 ||
			w.Header().Get("Content-Length") != strconv.Itoa(len(c.body)) {
			t.Errorf("HEAD %s = %d %v", c.path, w.Code, w.Header())
		}
	}
	if n := g.count("cdn GET /" + sha(testLayer)); n != 1 {
		t.Errorf("CDN fetched %d times, want 1", n)
	}
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+sha(testLayer), nil)
	req.Header.Set("Range", "bytes=6-")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent || w.Body.String() != "bytes" {
		t.Errorf("range = %d %q", w.Code, w.Body)
	}
}

// Content whose bytes do not match its digest is never cached or served: not a blob, not a manifest by digest, not a
// tag's manifest whose claimed digest is wrong. Each later request asks the registry again.
func TestImageWrongDigest(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	badBlob, badManifest := sha([]byte("other")), sha([]byte("other manifest"))
	g.blobs[badBlob] = []byte("tampered")
	g.manifests[badManifest] = testManifest
	g.manifests["moved"] = testManifest
	g.claims["moved"] = sha(testIndex)
	for _, p := range []string{"/v2/library/a/blobs/" + badBlob, "/v2/library/a/manifests/" + badManifest,
		"/v2/library/a/manifests/moved"} {
		for range 2 {
			if w := get(t, h, http.MethodGet, p); w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "tampered") ||
				strings.Contains(w.Body.String(), "schemaVersion") {
				t.Errorf("GET %s = %d %q, want 502 and no content", p, w.Code, w.Body)
			}
		}
	}
	if got := cachedFiles(t, dir); len(got) != 0 {
		t.Errorf("cached despite a wrong digest: %v", got)
	}
	if n := g.count("cdn GET /" + badBlob); n != 2 {
		t.Errorf("bad blob fetched %d times, want 2 (never cached)", n)
	}
}

// The client's credentials and headers never reach the registry or its CDN: the proxy asks its configured token
// service, not the challenge's realm, for a pull-only token scoped to the repository, and keeps it for the next
// request.
func TestImageTokens(t *testing.T) {
	g := newImageRegistry(t)
	h, _ := imageProxy(t, g)
	for _, p := range []string{"/v2/library/alpine/manifests/latest", "/v2/library/alpine/blobs/" + sha(testConfig),
		"/v2/library/alpine/manifests/" + sha(testManifest)} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Authorization", "Basic c2VjcmV0")
		req.Header.Set("Cookie", "session=secret")
		req.Header.Set("X-Client-Secret", "secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %q", p, w.Code, w.Body)
		}
	}
	if g.tokens != 1 || g.scopes[0] != "registry.test repository:library/alpine:pull" {
		t.Errorf("token requests %d %v, want one for library/alpine", g.tokens, g.scopes)
	}
	for _, a := range g.auths {
		if a != "" && a != "Bearer pull repository:library/alpine:pull" {
			t.Errorf("upstream saw Authorization %q", a)
		}
	}
	if g.headers["Cookie"] || g.headers["X-Client-Secret"] {
		t.Errorf("upstream saw the client's headers: %v", g.headers)
	}
}

// A repository the registry refuses even with a token (missing or private) is 404, the registry's 404 passes through,
// and any other failure is 502. None of them is cached.
func TestImageUpstreamFailures(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	if w := get(t, h, http.MethodGet, "/v2/library/alpine/manifests/missing"); w.Code != http.StatusNotFound {
		t.Errorf("unknown tag = %d, want 404", w.Code)
	}
	if w := get(t, h, http.MethodHead, "/v2/library/alpine/blobs/"+sha([]byte("none"))); w.Code != http.StatusNotFound {
		t.Errorf("unknown blob HEAD = %d, want 404", w.Code)
	}
	g.set(func() { g.deny = true })
	if w := get(t, h, http.MethodGet, "/v2/someone/private/manifests/"+sha(testIndex)); w.Code != http.StatusNotFound {
		t.Errorf("denied repository = %d, want 404", w.Code)
	}
	g.set(func() { g.deny, g.authFail = false, http.StatusInternalServerError })
	if w := get(t, h, http.MethodGet, "/v2/library/other/manifests/latest"); w.Code != http.StatusBadGateway {
		t.Errorf("token service down = %d, want 502", w.Code)
	}
	g.set(func() { g.apiFail = http.StatusTooManyRequests })
	if w := get(t, h, http.MethodGet, "/v2/library/alpine/manifests/"+sha(testIndex)); w.Code != http.StatusBadGateway {
		t.Errorf("registry failure = %d, want 502", w.Code)
	}
	if got := cachedFiles(t, dir); len(got) != 0 {
		t.Errorf("failures cached: %v", got)
	}
}

// A HEAD of a tag, or of a blob not in the cache, is the registry's HEAD: the blob is not downloaded, and the tag's
// digest is the one the registry names.
func TestImageHeadPassesThrough(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	w := get(t, h, http.MethodHead, "/v2/library/alpine/manifests/latest")
	if w.Code != http.StatusOK || w.Header().Get("Docker-Content-Digest") != sha(testIndex) ||
		w.Header().Get("Content-Type") != ociIndex || w.Header().Get("Content-Length") != strconv.Itoa(len(testIndex)) {
		t.Errorf("HEAD tag = %d %v", w.Code, w.Header())
	}
	if g.count("HEAD /v2/library/alpine/manifests/latest") != 2 || g.count("GET /v2/library/alpine/manifests/latest") != 0 {
		t.Errorf("HEAD tag reached the registry as %v", g.hits)
	}
	p := "/v2/library/alpine/blobs/" + sha(testLayer)
	if w := get(t, h, http.MethodHead, p); w.Code != http.StatusOK || w.Header().Get("Docker-Content-Digest") != sha(testLayer) {
		t.Errorf("HEAD blob = %d %v", w.Code, w.Header())
	}
	if got := cachedFiles(t, dir); len(got) != 0 || g.count("cdn GET /"+sha(testLayer)) != 0 {
		t.Errorf("HEAD downloaded the blob: %v %v", got, g.hits)
	}
	g.set(func() { g.claims["latest"] = "md5:abc" })
	if w := get(t, h, http.MethodHead, "/v2/library/alpine/manifests/latest"); w.Code != http.StatusBadGateway {
		t.Errorf("HEAD tag with a malformed digest = %d, want 502", w.Code)
	}
}

// A manifest over its bound, or an answer that is not a manifest, is refused and not cached; so is a blob the
// registry announces over its bound, before any byte of it is stored.
func TestImageBounds(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	big := []byte(`{"schemaVersion":2,"config":{},"x":"` + strings.Repeat("a", maxManifest) + `"}`)
	notManifest := []byte(`<html>login</html>`)
	g.manifests["big"], g.manifests[sha(big)], g.manifests["html"] = big, big, notManifest
	g.claims["big"], g.claims["html"] = sha(big), sha(notManifest)
	for _, p := range []string{"/v2/library/a/manifests/big", "/v2/library/a/manifests/" + sha(big),
		"/v2/library/a/manifests/html"} {
		if w := get(t, h, http.MethodGet, p); w.Code != http.StatusBadGateway {
			t.Errorf("GET %s = %d, want 502", p, w.Code)
		}
	}
	g.set(func() { g.cdnLength = maxBlob + 1 })
	if w := get(t, h, http.MethodGet, "/v2/library/a/blobs/"+sha(testLayer)); w.Code != http.StatusBadGateway {
		t.Errorf("oversize blob = %d, want 502", w.Code)
	}
	if got := cachedFiles(t, dir); len(got) != 0 {
		t.Errorf("cached: %v", got)
	}
}

// An engine asks for the referrers of an image's attestation manifest. The registry's index passes through uncached.
// Where the registry has none, or has no referrers API, the answer is an empty index, which ends the engine's search.
// Anything else than an index is refused.
func TestImageReferrers(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	p := "/v2/library/alpine/referrers/" + sha(testManifest)
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		w := get(t, h, m, p+"?artifactType=a%2Fb")
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != ociIndex {
			t.Errorf("%s without a referrers API = %d %v", m, w.Code, w.Header())
		}
		if mt, ok := manifestType(w.Body.Bytes()); m == http.MethodGet && (!ok || mt != ociIndex || !strings.Contains(w.Body.String(), `"manifests":[]`)) {
			t.Errorf("without a referrers API the answer is %q, want an empty index", w.Body)
		}
	}
	g.set(func() { g.referrers = map[string][]byte{sha(testManifest): testIndex} })
	if w := get(t, h, http.MethodGet, p); w.Code != http.StatusOK || w.Body.String() != string(testIndex) || w.Header().Get("Content-Type") != ociIndex {
		t.Errorf("referrers = %d %v %q", w.Code, w.Header(), w.Body)
	}
	g.set(func() { g.referrers[sha(testManifest)] = testManifest })
	if w := get(t, h, http.MethodGet, p); w.Code != http.StatusBadGateway {
		t.Errorf("an answer that is no index = %d, want 502", w.Code)
	}
	g.set(func() { g.apiFail = http.StatusInternalServerError })
	if w := get(t, h, http.MethodGet, p); w.Code != http.StatusBadGateway {
		t.Errorf("registry failure = %d, want 502", w.Code)
	}
	if got := cachedFiles(t, dir); len(got) != 0 {
		t.Errorf("cached: %v", got)
	}
}

// Without a registry configured the route serves nothing.
func TestImageOff(t *testing.T) {
	h := New(Config{Modules: mustURL(t, "http://modules.invalid"), CacheDir: t.TempDir(), Log: io.Discard}).Images()
	if w := get(t, h, http.MethodGet, "/v2/library/a/manifests/latest"); w.Code != http.StatusNotFound {
		t.Errorf("route off = %d, want 404", w.Code)
	}
}

// A client in NoImages gets 403 from the image route, its root included, and the package registries still serve it.
func TestImageRefusesItsNoImagesClients(t *testing.T) {
	s := New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		NoImages: netip.MustParsePrefix("172.30.64.0/18"), Images: []ImageRegistry{{Name: "docker.io", API: mustURL(t, "http://images.invalid")}}, CacheDir: t.TempDir(), Log: io.Discard})
	code := func(h http.Handler, client, path string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = client
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for client, want := range map[string]int{"172.30.64.18:40000": 403, "[::ffff:172.30.64.18]:40000": 403, "172.30.128.18:40000": 200, "127.0.0.1:40000": 200} {
		if got := code(s.Images(), client, "/v2/"); got != want {
			t.Errorf("image route for %s = %d, want %d", client, got, want)
		}
	}
	if got := code(s, "172.30.64.18:40000", "/sumdb/sum.golang.org/supported"); got != 200 {
		t.Errorf("the module proxy for a client without images = %d", got)
	}
}

// A containerd client names the registry it wants in the ns query. The route asks that registry with that registry's
// own token, scoped to a pull, and never the other's: one repository name at two registries is two repositories. A name
// of no registry it serves, or two names, is 404 and reaches neither.
func TestImageRegistries(t *testing.T) {
	hub, other := newImageRegistry(t), newImageRegistry(t)
	otherIndex := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`)
	other.manifests["latest"], other.claims["latest"] = otherIndex, sha(otherIndex)
	h := New(Config{Modules: mustURL(t, "http://modules.invalid"), CacheDir: t.TempDir(), CacheCap: DefaultCap, Log: io.Discard,
		Images: []ImageRegistry{hub.registry(t, "docker.io", "hub.test"), other.registry(t, "other.example", "other.test")}}).Images()
	const path = "/v2/team/app/manifests/latest"
	for query, want := range map[string]string{"": string(testIndex), "?ns=docker.io": string(testIndex), "?ns=other.example": string(otherIndex)} {
		if w := get(t, h, http.MethodGet, path+query); w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("GET %s = %d %q, want %q", path+query, w.Code, w.Body, want)
		}
	}
	for g, want := range map[*imageRegistry]string{hub: "hub.test repository:team/app:pull", other: "other.test repository:team/app:pull"} {
		if g.tokens != 1 || g.scopes[0] != want {
			t.Errorf("token requests %d %v, want one for %q", g.tokens, g.scopes, want)
		}
	}
	before := hub.count("GET "+path) + other.count("GET "+path)
	for _, query := range []string{"?ns=third.example", "?ns=", "?ns=other.example&ns=docker.io", "?ns=OTHER.example"} {
		if w := get(t, h, http.MethodGet, path+query); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path+query, w.Code)
		}
	}
	if after := hub.count("GET "+path) + other.count("GET "+path); after != before {
		t.Errorf("a refused registry name reached a registry: %d requests, then %d", before, after)
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if w := get(t, h, m, "/v2/team/app/blobs/uploads/?ns=other.example"); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s to the second registry = %d, want 405", m, w.Code)
		}
	}
}

// The production route serves Docker Hub and ghcr.io, and every host either needs is on the proxy's own list.
func TestDefaultImageRegistries(t *testing.T) {
	cfg := Default(t.TempDir(), mustURL(t, "http://egress.invalid"))
	var names []string
	for _, reg := range cfg.Images {
		names = append(names, reg.Name)
		for _, u := range append([]string{reg.API.String(), reg.Token.String()}, reg.Redirects...) {
			if h := mustURL(t, u); h.Scheme != "https" || !slices.Contains(Hosts(), h.Host) {
				t.Errorf("%s: %s is not an https host of Hosts()", reg.Name, u)
			}
		}
	}
	if !slices.Equal(names, []string{"docker.io", "ghcr.io"}) {
		t.Errorf("registries %v", names)
	}
}

// An engine takes registry-mirrors for Docker Hub alone, so every other registry of the route has a hosts.toml that
// names the route as the registry's server. With no server line, or without one of the three capabilities, containerd
// asks the registry's own host.
func TestMirrorHosts(t *testing.T) {
	files := MirrorHosts("http://127.0.0.1:3132")
	if names := slices.Sorted(maps.Keys(files)); !slices.Equal(names, []string{"ghcr.io"}) {
		t.Fatalf("registries %v", names)
	}
	var c struct {
		Server       string
		Capabilities []string
		Host         map[string]any
	}
	if _, err := toml.Decode(files["ghcr.io"], &c); err != nil {
		t.Fatal(err)
	}
	if c.Server != "http://127.0.0.1:3132" || len(c.Host) != 0 || !slices.Equal(c.Capabilities, []string{"pull", "resolve", "referrers"}) {
		t.Errorf("hosts.toml gives %+v", c)
	}
}

func TestParseImagePath(t *testing.T) {
	d := sha(testLayer)
	d512 := digestOf("sha512", testLayer).String()
	for _, c := range []struct {
		path      string
		ok        bool
		kind      imageKind
		name, tag string
	}{
		{"/v2/", true, imageRoot, "", ""},
		{"/v2/library/alpine/manifests/3.20", true, imageManifest, "library/alpine", "3.20"},
		{"/v2/a/manifests/" + d, true, imageManifest, "a", ""},
		{"/v2/a.b/c_d/e__f/g--h/manifests/V_1", true, imageManifest, "a.b/c_d/e__f/g--h", "V_1"},
		{"/v2/library/alpine/blobs/" + d, true, imageBlob, "library/alpine", ""},
		{"/v2/library/alpine/blobs/" + d512, true, imageBlob, "library/alpine", ""},
		{"/v2/a/blobs/manifests/latest", true, imageManifest, "a/blobs", "latest"},
		{"/v2/a/manifests/blobs/" + d, true, imageBlob, "a/manifests", ""},
		{"/v2/library/alpine/referrers/" + d, true, imageReferrers, "library/alpine", ""},
		{"/v2/a/referrers/latest", false, 0, "", ""},
		{"/v2/a/blobs/uploads/", false, 0, "", ""},
		{"/v2/a/blobs/" + strings.ToUpper(d), false, 0, "", ""},
		{"/v2/a/manifests/-x", false, 0, "", ""},
		{"/v2/a/manifests/" + strings.Repeat("x", 129), false, 0, "", ""},
		{"/v2/a./manifests/latest", false, 0, "", ""},
		{"/v2/.a/manifests/latest", false, 0, "", ""},
		{"/v2/a/./manifests/latest", false, 0, "", ""},
		{"/v2/a%2fb/manifests/latest", false, 0, "", ""},
		{"/v2/" + strings.Repeat("a", 256) + "/manifests/latest", false, 0, "", ""},
		{"/v3/a/manifests/latest", false, 0, "", ""},
		{"v2/a/manifests/latest", false, 0, "", ""},
	} {
		q, ok := parseImagePath(c.path)
		if ok != c.ok || ok && (q.kind != c.kind || q.name != c.name || q.tag != c.tag) {
			t.Errorf("parseImagePath(%q) = %+v %v", c.path, q, ok)
		}
		if ok && q.path() != c.path {
			t.Errorf("path() = %q, want %q", q.path(), c.path)
		}
	}
}

func TestManifestType(t *testing.T) {
	for _, c := range []struct {
		body string
		want string
		ok   bool
	}{
		{`{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json"}`,
			"application/vnd.docker.distribution.manifest.v2+json", true},
		{`{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.list.v2+json","manifests":[]}`,
			"application/vnd.docker.distribution.manifest.list.v2+json", true},
		{`{"schemaVersion":2,"manifests":[]}`, ociIndex, true},
		{`{"schemaVersion":2,"config":{}}`, ociManifest, true},
		{`{"schemaVersion":2,"mediaType":"text/html","config":{}}`, "", false},
		{`{"schemaVersion":1,"fsLayers":[]}`, "", false},
		{`{"schemaVersion":2}`, "", false},
		{`not json`, "", false},
	} {
		got, ok := manifestType([]byte(c.body))
		if ok != c.ok || ok && got != c.want {
			t.Errorf("manifestType(%s) = %q %v", c.body, got, ok)
		}
	}
}

// A cached blob is filed under the digest alone, so another repository's request for the same digest is a hit.
func TestImageCacheSharedAcrossRepositories(t *testing.T) {
	g := newImageRegistry(t)
	h, dir := imageProxy(t, g)
	for _, name := range []string{"library/a", "library/b"} {
		if w := get(t, h, http.MethodGet, "/v2/"+name+"/blobs/"+sha(testLayer)); w.Code != http.StatusOK {
			t.Fatalf("%s = %d", name, w.Code)
		}
	}
	if n := g.count("cdn GET /" + sha(testLayer)); n != 1 {
		t.Errorf("CDN fetched %d times, want 1", n)
	}
	want := filepath.Join(dir, "oci", strings.ReplaceAll(mustURL(t, g.api.URL).Host, ":", "_"), "blobs", "sha256",
		strings.TrimPrefix(sha(testLayer), "sha256:"))
	if b, err := os.ReadFile(want); err != nil || !bytes.Equal(b, testLayer) {
		t.Errorf("cache file %s: %q %v", want, b, err)
	}
}
