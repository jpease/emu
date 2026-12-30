package goproxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// gitHub is a fake github.com with one download host, an LFS store and a host that is neither. seen holds each request
// as "NAME METHOD URI", headers and bodies what came with the last one.
type gitHub struct {
	web, files, store, other *httptest.Server
	mu                       sync.Mutex
	seen                     []string
	headers                  http.Header
	body                     string
	object                   string // the LFS object's content
	href                     string // where the LFS batch answer points, "" for store
}

func newGitHub(t *testing.T) *gitHub {
	g := &gitHub{object: "large file"}
	serve := func(name string, f http.HandlerFunc) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			g.mu.Lock()
			g.seen = append(g.seen, name+" "+r.Method+" "+r.RequestURI)
			g.headers, g.body = r.Header.Clone(), string(b)
			g.mu.Unlock()
			f(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	g.files = serve("files", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "file "+r.URL.Path)
	})
	g.store = serve("store", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, g.object) })
	g.other = serve("other", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "other") })
	g.web = serve("web", func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; p {
		case "/o/r.git/info/lfs/objects/batch":
			oid := sha256.Sum256([]byte("large file"))
			href := g.href
			if href == "" {
				href = g.store.URL + "/signed?X=1"
			}
			w.Header().Set("Content-Type", lfsType)
			_ = json.NewEncoder(w).Encode(map[string]any{"objects": []any{map[string]any{"oid": hex.EncodeToString(oid[:]),
				"size": len("large file"), "actions": map[string]any{"download": map[string]any{"href": href}}}}})
		case "/o/r/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, "refs")
		case "/o/r/git-upload-pack":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			_, _ = io.WriteString(w, "pack")
		case "/o/r/releases/latest/download/a":
			http.Redirect(w, r, "/o/r/releases/download/v1/a", http.StatusFound)
		case "/o/r/raw/main/evil":
			http.Redirect(w, r, g.other.URL+"/x", http.StatusFound)
		case "/o/r/raw/main/login":
			http.Redirect(w, r, "/login?return_to=x", http.StatusFound)
		case "/o/r/raw/main/missing":
			http.Error(w, "Not Found", http.StatusNotFound)
		default:
			http.Redirect(w, r, g.files.URL+p+"?signature=s", http.StatusFound)
		}
	})
	return g
}

// requests are the requests seen since the last call.
func (g *gitHub) requests() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := strings.Join(g.seen, "\n")
	g.seen = nil
	return s
}

func gitHubProxy(t *testing.T, g *gitHub, log io.Writer) *Server {
	return New(Config{Modules: mustURL(t, "http://modules.invalid"), SumDB: mustURL(t, "http://sum.invalid"),
		GitHub: mustURL(t, g.web.URL), GitHubRedirects: []string{g.files.URL}, GitHubLFS: []string{g.store.URL},
		GitHubClients: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, // httptest's client address
		CacheDir:      t.TempDir(), CacheCap: DefaultCap, Log: log})
}

func do(h http.Handler, method, target, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	}
	req.Host = "emu-goproxy:3150"
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// Archives, raw files and release assets come through the proxy, which follows GitHub's redirect to a download host
// itself. An escaped tag stays escaped.
func TestGitHubDownloads(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	for path, want := range map[string]string{
		"/o/r/archive/refs/tags/v1.tar.gz":                "file /o/r/archive/refs/tags/v1.tar.gz",
		"/o/r/tarball/v1":                                 "file /o/r/tarball/v1",
		"/o/r/zipball/v1":                                 "file /o/r/zipball/v1",
		"/o/r/raw/main/dir/file%20name.txt":               "file /o/r/raw/main/dir/file name.txt",
		"/o/r/releases/download/%40s%2Fcli%402.0/cli-x64": "file /o/r/releases/download/@s/cli@2.0/cli-x64",
		"/o/r/releases/latest/download/a":                 "file /o/r/releases/download/v1/a",
	} {
		w := do(p, http.MethodGet, "/github"+path, "")
		if w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Location") != "" {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
		if first, _, _ := strings.Cut(g.requests(), "\n"); first != "web GET "+path {
			t.Errorf("%s: asked %q", path, first)
		}
		if w := do(p, http.MethodHead, "/github"+path, ""); w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("HEAD %s: %d %q", path, w.Code, w.Body)
		}
		if got := g.requests(); strings.Contains(got, " GET ") {
			t.Errorf("HEAD %s went up as %q", path, got)
		}
	}
	if w := do(p, http.MethodGet, "/github/o/r/raw/main/missing", ""); w.Code != http.StatusNotFound {
		t.Errorf("a missing file: %d", w.Code)
	}
}

// A redirect to a host off the fixed list, or to a page of github.com the route does not serve, is not followed.
func TestGitHubRedirectsAreBounded(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	for _, path := range []string{"/o/r/raw/main/evil", "/o/r/raw/main/login"} {
		w := do(p, http.MethodGet, "/github"+path, "")
		if w.Code != http.StatusBadGateway {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
		if got := g.requests(); got != "web GET "+path {
			t.Errorf("%s: requests %q", path, got)
		}
	}
}

// Everything but the reads is refused before it leaves the proxy, and a refusal says that dev reads GitHub only.
func TestGitHubRefusals(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	const oid = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/o/r/info/refs?service=git-receive-pack", ""},
		{"POST", "/o/r/git-receive-pack", "0000"},
		{"POST", "/o/r.git/git-receive-pack", "0000"},
		{"GET", "/", ""},
		{"GET", "/o", ""},
		{"GET", "/o/r", ""},
		{"GET", "/o/r/issues", ""},
		{"GET", "/o/r/releases/latest", ""},
		{"GET", "/o/r/releases/download/v1", ""},
		{"GET", "/o/r/raw/main", ""},
		{"GET", "/o/r/archive/", ""},
		{"GET", "/o/r/raw/main/a?token=x", ""},
		{"GET", "/o/r/raw/main/../../x", ""},
		{"GET", "/o/r/raw/main/%2e%2e/x", ""},
		{"GET", "/o/r/raw/main/%2F..%2Fx", ""},
		{"GET", "/o/r/raw/main/a%252e", ""},
		{"GET", "/o/r/raw/main/a%5Cb", ""},
		{"GET", "/o/r/raw/main//x", ""},
		{"GET", "/o/../r/raw/main/x", ""},
		{"GET", "/o%2Fr/raw/main/x", ""},
		{"GET", "/-o/r/raw/main/x", ""},
		{"POST", "/o/r/raw/main/x", "x"},
		{"PUT", "/o/r/releases/download/v1/a", "x"},
		{"DELETE", "/o/r/releases/download/v1/a", ""},
		{"POST", "/login/oauth/access_token", "x"},
		{"POST", "/o/r.git/info/lfs/locks", "{}"},
		{"POST", "/o/r.git/info/lfs/objects/" + oid + "/3", "x"},
		{"PUT", "/o/r.git/info/lfs/objects/" + oid + "/3", "x"},
		{"GET", "/o/r.git/info/lfs/objects/" + strings.ToUpper(oid) + "/3", ""},
		{"GET", "/o/r.git/info/lfs/objects/" + oid + "/-3", ""},
		{"POST", "/o/r.git/info/lfs/objects/batch", `{"operation":"upload","objects":[{"oid":"` + oid + `","size":3}]}`},
	} {
		w := do(p, tc.method, "/github"+tc.path, tc.body)
		if w.Code != http.StatusForbidden && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d %q", tc.method, tc.path, w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), "dev reads GitHub only") {
			t.Errorf("%s %s: the refusal reads %q", tc.method, tc.path, w.Body)
		}
	}
	if got := g.requests(); got != "" {
		t.Errorf("went upstream:\n%s", got)
	}
}

// A session's own credentials, cookies and trailers never go up, on a fetch or on a download.
func TestGitHubDropsClientCredentials(t *testing.T) {
	g := newGitHub(t)
	var log bytes.Buffer
	p := gitHubProxy(t, g, &log)
	creds := []string{"Authorization", "Basic c2VjcmV0", "Cookie", "user_session=c2VjcmV0", "X-GitHub-Token", "c2VjcmV0",
		"Proxy-Authorization", "Basic c2VjcmV0", "Private-Token", "c2VjcmV0", "Content-Type", "application/x-git-upload-pack-request"}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/github/o/r/info/refs?service=git-upload-pack", ""},
		{"POST", "/github/o/r/git-upload-pack", "0000"},
		{"GET", "/github/o/r/raw/main/a", ""},
	} {
		if w := do(p, tc.method, tc.path, tc.body, creds...); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
		for name, v := range g.headers {
			if strings.Contains(strings.Join(v, " "), "c2VjcmV0") {
				t.Errorf("%s: %s went up", tc.path, name)
			}
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/github/o/r/git-upload-pack", strings.NewReader("0000"))
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	req.ContentLength = -1
	req.Trailer = http.Header{"Authorization": {"Basic c2VjcmV0"}}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != http.StatusOK || g.headers.Get("Trailer") != "" || g.body != "0000" {
		t.Errorf("with a trailer: %d, headers %v, body %q", w.Code, g.headers, g.body)
	}
	if strings.Contains(log.String(), "c2VjcmV0") {
		t.Errorf("the log holds a credential:\n%s", &log)
	}
}

// The port without GitHub serves it to the clients of GitHubClients alone; a client on the port with GitHub has it. The
// registries answer on both.
func TestGitHubIsForItsClients(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	p.cfg.GitHubClients = []netip.Prefix{netip.MustParsePrefix("172.30.128.0/22")}
	const path = "/github/o/r/raw/main/a"
	for addr, want := range map[string]int{"172.30.129.2:1": http.StatusOK, "172.30.64.2:1": http.StatusForbidden,
		"172.30.180.2:1": http.StatusForbidden, "172.29.254.1:1": http.StatusForbidden, "bogus": http.StatusForbidden} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = addr
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", addr, w.Code, want)
		}
	}
	p.cfg.GitHubClients = nil
	if w := do(p, http.MethodGet, path, ""); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "no GitHub") {
		t.Errorf("no clients named: %d %q", w.Code, w.Body)
	}
	if w := do(p.WithGitHub(), http.MethodGet, path, ""); w.Code != http.StatusOK {
		t.Errorf("the port with GitHub: %d", w.Code)
	}
	for _, h := range []http.Handler{p, p.WithGitHub()} {
		if w := do(h, http.MethodGet, "/sumdb/sum.golang.org/supported", ""); w.Code != http.StatusOK {
			t.Errorf("the registries: %d", w.Code)
		}
	}
	if PortFor(false) != Port || PortFor(true) != GitHubPort || Port == GitHubPort || ImagePort == GitHubPort {
		t.Error("the ports with and without GitHub are not two")
	}
}

// Downloads in progress are bounded: with every slot taken a download gets 503 and nothing goes up.
func TestGitHubDownloadsInFlightAreBounded(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	p.queueWait = 0
	for range cap(p.downloads) {
		p.downloads <- struct{}{}
	}
	if w := do(p, http.MethodGet, "/github/o/r/raw/main/a", ""); w.Code != http.StatusServiceUnavailable || g.requests() != "" {
		t.Errorf("%d %q", w.Code, w.Body)
	}
	<-p.downloads
	if w := do(p, http.MethodGet, "/github/o/r/raw/main/a", ""); w.Code != http.StatusOK || len(p.downloads) != cap(p.downloads)-1 {
		t.Errorf("with a free slot: %d, %d slots held", w.Code, len(p.downloads))
	}
}

// git-lfs is answered by the proxy: the batch answer names the proxy, which looks an object up with a request of its
// own when the client downloads it, checks its hash and caches it.
func TestGitHubLFS(t *testing.T) {
	g := newGitHub(t)
	p := gitHubProxy(t, g, io.Discard)
	sum := sha256.Sum256([]byte(g.object))
	oid, size := hex.EncodeToString(sum[:]), strconv.Itoa(len(g.object))
	batch := `{"operation":"download","transfers":["lfs-standalone-file","basic"],"ref":{"name":"refs/heads/c2VjcmV0"},"objects":[{"oid":"` +
		oid + `","size":` + size + `}],"hash_algo":"sha256"}`
	w := do(p, http.MethodPost, "/github/o/r.git/info/lfs/objects/batch", batch, "Content-Type", lfsType)
	var got struct {
		Transfer string
		Objects  []struct {
			OID     string
			Size    int64
			Actions struct{ Download struct{ Href string } }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || w.Header().Get("Content-Type") != lfsType {
		t.Fatalf("batch: %d %s: %v", w.Code, w.Body, err)
	}
	path := "/github/o/r.git/info/lfs/objects/" + oid + "/" + size
	if len(got.Objects) != 1 || got.Transfer != "basic" || got.Objects[0].Actions.Download.Href != "http://emu-goproxy:3150"+path {
		t.Fatalf("batch answer %s", w.Body)
	}
	if r := g.requests(); r != "" {
		t.Errorf("the batch request went up: %s", r)
	}
	for range 2 {
		if w := do(p, http.MethodGet, path, "", "Authorization", "Basic c2VjcmV0"); w.Code != http.StatusOK || w.Body.String() != g.object {
			t.Fatalf("object: %d %q", w.Code, w.Body)
		}
	}
	if r := g.requests(); r != "web POST /o/r.git/info/lfs/objects/batch\nstore GET /signed?X=1" {
		t.Errorf("requests for two downloads:\n%s", r)
	}

	for name, tc := range map[string]struct {
		object    string
		otherHost bool
	}{"other content": {"large fil3", false}, "longer content": {"large file and more", false}, "other host": {"large file", true}} {
		g := newGitHub(t)
		if g.object = tc.object; tc.otherHost {
			g.href = g.other.URL + "/x"
		}
		if w := do(gitHubProxy(t, g, io.Discard), http.MethodGet, path, ""); w.Code != http.StatusBadGateway {
			t.Errorf("%s: %d %q", name, w.Code, w.Body)
		}
		if r := g.requests(); strings.Contains(r, "other GET") {
			t.Errorf("%s: %s", name, r)
		}
	}
	for name, body := range map[string]string{"not JSON": "x", "no basic": `{"operation":"download","transfers":["ssh"]}`,
		"other hash": `{"operation":"download","hash_algo":"sha512"}`, "bad oid": `{"operation":"download","objects":[{"oid":"../x","size":1}]}`,
		"negative": `{"operation":"download","objects":[{"oid":"` + oid + `","size":-1}]}`, "too large": strings.Repeat(" ", maxLFSRequest+1)} {
		w := do(p, http.MethodPost, "/github/o/r.git/info/lfs/objects/batch", body)
		if w.Code < 400 || w.Code >= 500 || !strings.Contains(w.Body.String(), `"message"`) {
			t.Errorf("%s: %d %q", name, w.Code, w.Body)
		}
	}
}
