// Package goproxy is emu's Go module proxy (cmd/emu-goproxy, DECISIONS D-111). It serves the module proxy
// protocol (go help goproxy) and the checksum database through it to dev sessions, fetching from proxy.golang.org and
// sum.golang.org and following proxy.golang.org's redirects to storage.googleapis.com itself, so that host is never
// on a session's allowlist: a session could upload there, and Squid sees only the host of a tunnel. It answers GET
// and HEAD for the protocol's paths only, caches the immutable responses on disk under a size bound, and logs each
// request's client address, method, path and status.
//
// It serves public modules only: the go command fetches GOPRIVATE and GONOPROXY modules directly, never through a
// proxy, so nothing private reaches it or its cache.
//
// The same server is emu's read-only package registry proxy (D-117, registry.go): npm under /npm/, PyPI under
// /pypi/ and crates.io's sparse index under /crates/, so a dev session installs packages without reaching a registry
// host it could publish to. It also serves Hex's repository and installs under /hex/ (D-714) and rustup's dist server
// under /rustup/ (D-181),
// for the verify run, whose network reaches this proxy and nothing else, and Maven Central, the Gradle plugin portal,
// RubyGems and NuGet under /maven/, /rubygems/ and /nuget/ (D-741, packages.go). For dev sessions it serves GitHub read-only
// under /github/ (D-710, github.go), so none reaches a host it could push to.
package goproxy

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
)

// Port is the proxy's TCP port in its container, which emu also publishes on the host's loopback (shifted with
// EMU_PORT_BASE) for the macOS VM route's tunnel.
const Port = 3150

// The upstream hosts: the module proxy, the checksum database, and where the module proxy redirects .zip downloads.
// Squid's goproxy listener allows exactly these and the registry hosts, and no session's listener allows any of them.
const (
	ModuleHost = "proxy.golang.org"
	SumDBHost  = "sum.golang.org"
	ZipHost    = "storage.googleapis.com"
)

// Hosts are the hosts the proxy reaches: the goproxy listener's allowlist.
func Hosts() []string {
	return []string{ModuleHost, SumDBHost, ZipHost, NPMHost, PyPIHost, PyPIFilesHost, CratesIndexHost, CratesStaticHost,
		HexHost, HexBuildsHost, RustupHost, MavenHost, GradlePluginsHost, GradlePluginFilesHost, RubyGemsHost, NuGetHost, ImageHost, ImageTokenHost, ImageCDNHost, ImageCloudFrontHost, ImageR2Host, GHCRHost, GHCRBlobHost,
		GitHubHost, GitHubArchiveHost, GitHubRawHost, GitHubObjectsHost, GitHubReleaseAssetsHost, GitHubMediaHost,
		GitHubCloudHost, GitHubCloudS3Host}
}

// sumDBName is the one checksum database served at /sumdb/NAME/: the go command's default GOSUMDB.
const sumDBName = "sum.golang.org"

// Size bounds of a response: the go command refuses module zips over 500 MiB; the rest are small.
const (
	maxZip  = 500 << 20
	maxMeta = 16 << 20
)

// maxRedirects bounds the redirects one upstream request follows.
const maxRedirects = 3

// Config is where the proxy fetches from and caches to. A nil registry URL turns that registry off (404).
type Config struct {
	Modules       *url.URL // the module proxy: https://proxy.golang.org
	SumDB         *url.URL // the checksum database: https://sum.golang.org
	Redirects     []string // the origins (scheme://host) Modules may redirect to besides its own
	NPM           *url.URL // https://registry.npmjs.org
	PyPI          *url.URL // https://pypi.org
	PyPIFiles     *url.URL // https://files.pythonhosted.org
	CratesIndex   *url.URL // https://index.crates.io
	CratesStatic  *url.URL // https://static.crates.io
	Hex           *url.URL // https://repo.hex.pm
	HexBuilds     *url.URL // https://builds.hex.pm
	Rustup        *url.URL // https://static.rust-lang.org
	Maven         *url.URL // https://repo.maven.apache.org
	GradlePlugins *url.URL // https://plugins.gradle.org
	RubyGems      *url.URL // https://rubygems.org
	NuGet         *url.URL // https://api.nuget.org
	GitHub        *url.URL // https://github.com
	// Images are the image registries Images() serves; a request without an ns query is the first's.
	Images []ImageRegistry
	// GradlePluginRedirects are the origins GradlePlugins may redirect a file to besides its own and Maven's.
	GradlePluginRedirects []string
	// GitHubRedirects are the origins GitHub may redirect a download to besides its own, GitHubLFS those it may name as
	// the store of an LFS object.
	GitHubRedirects, GitHubLFS []string
	// GitHubClients are the clients ServeHTTP serves GitHub to; none by default.
	GitHubClients []netip.Prefix
	NoImages      netip.Prefix      // clients Images() refuses: the sessions that get the package registries alone
	Transport     http.RoundTripper // nil: http.DefaultTransport
	CacheDir      string
	CacheCap      int64
	Log           io.Writer
}

// Default is the production configuration: the public proxy and checksum database, reached only through the HTTP
// proxy egress (Squid's goproxy listener), NO_PROXY and the environment ignored, with the cache at dir.
func Default(dir string, egress *url.URL) Config {
	return Config{
		Modules:               &url.URL{Scheme: "https", Host: ModuleHost},
		SumDB:                 &url.URL{Scheme: "https", Host: SumDBHost},
		Redirects:             []string{"https://" + ZipHost},
		NPM:                   &url.URL{Scheme: "https", Host: NPMHost},
		PyPI:                  &url.URL{Scheme: "https", Host: PyPIHost},
		PyPIFiles:             &url.URL{Scheme: "https", Host: PyPIFilesHost},
		CratesIndex:           &url.URL{Scheme: "https", Host: CratesIndexHost},
		CratesStatic:          &url.URL{Scheme: "https", Host: CratesStaticHost},
		Hex:                   &url.URL{Scheme: "https", Host: HexHost},
		HexBuilds:             &url.URL{Scheme: "https", Host: HexBuildsHost},
		Rustup:                &url.URL{Scheme: "https", Host: RustupHost},
		Maven:                 &url.URL{Scheme: "https", Host: MavenHost},
		GradlePlugins:         &url.URL{Scheme: "https", Host: GradlePluginsHost},
		RubyGems:              &url.URL{Scheme: "https", Host: RubyGemsHost},
		NuGet:                 &url.URL{Scheme: "https", Host: NuGetHost},
		Images:                defaultImageRegistries(),
		GitHub:                &url.URL{Scheme: "https", Host: GitHubHost},
		GradlePluginRedirects: []string{"https://" + GradlePluginFilesHost},
		GitHubRedirects: []string{"https://" + GitHubArchiveHost, "https://" + GitHubRawHost, "https://" + GitHubObjectsHost,
			"https://" + GitHubReleaseAssetsHost, "https://" + GitHubMediaHost},
		GitHubLFS: []string{"https://" + GitHubCloudHost, "https://" + GitHubCloudS3Host},
		Transport: &http.Transport{
			Proxy:                 http.ProxyURL(egress),
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			MaxIdleConns:          16,
			IdleConnTimeout:       90 * time.Second,
		},
		CacheDir: dir,
		CacheCap: DefaultCap,
		Log:      os.Stderr,
	}
}

// Server is the proxy's HTTP handler.
type Server struct {
	cfg    Config
	client *http.Client
	cache  *cache
	log    *log.Logger

	// slots bounds the downloads and index rewrites in progress at once (maxFills), so one session cannot exhaust the
	// container's memory or bandwidth for the others; a request waits up to queueWait for a slot. A client that reads
	// nothing for writeWait loses its response and the slot (hold).
	slots     chan struct{}
	queueWait time.Duration
	writeWait time.Duration
	// flights are the downloads in progress by cache path: requests for one uncached file share one fetch.
	fmu     sync.Mutex
	flights map[string]*flight
	// tokens are the image registries' anonymous pull tokens by repository (tokenKey), kept until they expire.
	tmu    sync.Mutex
	tokens map[string]pullToken
	// The GitHub route's side: its fetches, the client of its downloads, and the slots those take (github.go).
	gitHubFetch *keyproxy.GitFetcher
	gitHubFiles *http.Client
	downloads   chan struct{}
}

// maxFills is how many downloads and index rewrites run at once; the rest queue.
const maxFills = 8

// defaultQueueWait is how long a request waits for a slot before it is refused with 503.
const defaultQueueWait = 30 * time.Second

// flight is one download in progress; done closes when it ends, with err nil on success.
type flight struct {
	done chan struct{}
	err  *failure
}

// New is the proxy for cfg.
func New(cfg Config) *Server {
	s := &Server{cfg: cfg, cache: newCache(cfg.CacheDir, cfg.CacheCap),
		log:   log.New(cfg.Log, "", log.LstdFlags|log.LUTC),
		slots: make(chan struct{}, maxFills), queueWait: defaultQueueWait, writeWait: keyproxy.WriteWait, flights: map[string]*flight{},
		tokens: map[string]pullToken{}}
	allowed := append([]string{origin(cfg.Modules)}, cfg.Redirects...)
	for _, u := range []*url.URL{cfg.NPM, cfg.PyPI, cfg.PyPIFiles, cfg.CratesIndex, cfg.CratesStatic, cfg.Hex, cfg.HexBuilds, cfg.Rustup,
		cfg.Maven, cfg.GradlePlugins, cfg.RubyGems, cfg.NuGet} {
		if u != nil {
			allowed = append(allowed, origin(u)) // a registry may redirect within itself (PyPI's name normalization)
		}
	}
	if cfg.GradlePlugins != nil {
		allowed = append(allowed, cfg.GradlePluginRedirects...)
	}
	for _, reg := range cfg.Images {
		allowed = append(append(allowed, origin(reg.API)), reg.Redirects...)
	}
	s.client = &http.Client{
		Transport: cfg.Transport,
		Timeout:   15 * time.Minute, // a 500 MiB zip over a slow link
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("more than %d redirects", maxRedirects)
			}
			if !slices.Contains(allowed, origin(req.URL)) {
				return fmt.Errorf("redirect to %s refused", origin(req.URL))
			}
			return nil
		},
	}
	if cfg.GitHub != nil {
		s.newGitHub()
	}
	return s
}

func origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// statusWriter remembers the status a handler sent, for the log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection's flush and deadlines.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ServeHTTP serves one request of the module proxy and the package registries, and of the GitHub route for
// Config.GitHubClients, and logs it (logged).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.logged(w, r, func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, s.readsGitHub(r)) })
}

// logged serves one request with serve and logs its client's address, method, path (escaped, so it holds no control
// character) and status. The client chooses the method and the path, so each is cut. The address tells one client's
// failed fetches from another's: emu counts a verify run's 5xx answers by it (D-181).
func (s *Server) logged(w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter, *http.Request)) {
	sw := &statusWriter{ResponseWriter: w}
	// Deferred: an aborted response (http.ErrAbortHandler) is logged too.
	defer func() {
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		client, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			client = "-"
		}
		s.log.Printf("%s %s %s %d", client, cut(r.Method, 32), cut(r.URL.EscapedPath(), 512), sw.status)
	}()
	serve(sw, r)
}

// cut is s, or its first n bytes and "..." when it is longer.
func cut(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// serve serves the GitHub route, to a client that has it (gitHub), and the registries. Outside the route it refuses
// every method but GET and HEAD (405) and every path outside the protocols (404).
func (s *Server) serve(w http.ResponseWriter, r *http.Request, gitHub bool) {
	if rest, ok := strings.CutPrefix(r.URL.EscapedPath(), gitHubPrefix); ok {
		if !gitHub {
			refuseGitHub(w, http.StatusForbidden, noGitHub)
			return
		}
		s.gitHub(w, r, rest)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if name, rest, ok := cutSumDB(r.URL.Path); ok {
		s.sumdb(w, r, name, rest)
		return
	}
	if s.registry(w, r) {
		return
	}
	m, ok := parseModPath(r.URL.Path)
	switch {
	case !ok:
		http.NotFound(w, r)
	case m.cacheable():
		limit := int64(maxMeta)
		if m.kind == kindZip {
			limit = maxZip
		}
		s.cached(w, r, m.file(), at(s.cfg.Modules, m.urlPath()), contentType(m.kind), limit)
	default:
		s.pass(w, r, at(s.cfg.Modules, m.urlPath()), maxMeta)
	}
}

// cutSumDB splits /sumdb/NAME/PATH.
func cutSumDB(p string) (name, rest string, ok bool) {
	if p, ok = strings.CutPrefix(p, "/sumdb/"); !ok {
		return "", "", false
	}
	name, rest, _ = strings.Cut(p, "/")
	return name, rest, true
}

// sumdb proxies the checksum database: /sumdb/sum.golang.org/supported says it does, so the go command sends its
// lookups and tiles here instead of to sum.golang.org (which no session reaches). Nothing of it is cached.
func (s *Server) sumdb(w http.ResponseWriter, r *http.Request, name, rest string) {
	switch {
	case name != sumDBName || !validSumDBPath(rest):
		http.NotFound(w, r)
	case rest == "supported":
		w.WriteHeader(http.StatusOK)
	default:
		s.pass(w, r, at(s.cfg.SumDB, "/"+rest), maxMeta)
	}
}

// at is base with path, which holds no escapes.
func at(base *url.URL, path string) *url.URL {
	u := *base
	u.Path = path
	return &u
}

// fetch asks u with method, following the allowed redirects; accept, when set, is the request's Accept header.
func (s *Server) fetch(ctx context.Context, method string, u *url.URL, accept string) (*http.Response, error) {
	return fetchWith(ctx, s.client, method, u, accept)
}

// userAgent is what every request of the proxy's own names itself.
const userAgent = "emu-goproxy"

// fetchWith is fetch through c, whose redirect rule applies.
func fetchWith(ctx context.Context, c *http.Client, method string, u *url.URL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return c.Do(req)
}

// failure is the answer to a request whose upstream fetch failed.
type failure struct {
	status int
	text   string
}

func (f *failure) write(w http.ResponseWriter) {
	if f.status == http.StatusNotFound || f.status == http.StatusGone {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.text)
		return
	}
	http.Error(w, f.text, f.status)
}

// upstreamFailure is the failure for an upstream that did not answer 200: its 404 and 410, which tell the go command
// the version does not exist, pass through with their text; anything else is 502.
func upstreamFailure(resp *http.Response, err error) *failure {
	if err == nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return &failure{resp.StatusCode, string(text)}
	}
	return &failure{http.StatusBadGateway, "upstream failed"}
}

// upstreamError answers an upstream failure (see upstreamFailure).
func upstreamError(w http.ResponseWriter, resp *http.Response, err error) {
	upstreamFailure(resp, err).write(w)
}

// hold takes one of slots for r's whole response, waiting up to queueWait (acquire). The caller writes to held, which
// bounds each write by writeWait, and calls release when it has written the last.
func (s *Server) hold(w http.ResponseWriter, r *http.Request, slots chan struct{}) (held http.ResponseWriter, release func(), refused *failure) {
	free, refused := acquire(r.Context(), slots, s.queueWait)
	if refused != nil {
		return nil, nil, refused
	}
	held, done := keyproxy.WithWriteWait(w, s.writeWait)
	return held, func() { done(); free() }, nil
}

// acquire takes one of slots, waiting up to wait; the caller calls the returned func to free it. nil means the request
// was refused (503) or its client left, and the failure is the answer.
func acquire(ctx context.Context, slots chan struct{}, wait time.Duration) (release func(), refused *failure) {
	free := func() { <-slots }
	select {
	case slots <- struct{}{}:
		return free, nil
	default:
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return free, nil
	case <-t.C:
	case <-ctx.Done():
	}
	return nil, &failure{http.StatusServiceUnavailable, "proxy busy"}
}

// pass streams u's answer, at most limit bytes, without caching it, with the headers named in keep besides its type.
func (s *Server) pass(w http.ResponseWriter, r *http.Request, u *url.URL, limit int64, keep ...string) {
	resp, err := s.fetch(r.Context(), r.Method, u, "")
	if err == nil && resp.StatusCode == http.StatusOK {
		for _, name := range keep {
			if v := resp.Header.Get(name); v != "" {
				w.Header().Set(name, v)
			}
		}
	}
	relay(w, resp, err, limit)
}

// relay streams an upstream's answer, at most limit bytes, and closes it. An upstream that fails after the headers went
// out, or an answer over limit, aborts the connection, as rewritten does.
func relay(w http.ResponseWriter, resp *http.Response, err error, limit int64) {
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		upstreamError(w, resp, err)
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if resp.ContentLength >= 0 && resp.ContentLength <= limit {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	w.WriteHeader(http.StatusOK)
	switch _, err := io.CopyN(w, resp.Body, limit); err {
	case io.EOF:
		return
	case nil: // limit bytes are out: the answer is complete only if it ends here
		var next [1]byte
		if n, err := io.ReadFull(resp.Body, next[:]); n == 0 && err == io.EOF {
			return
		}
	}
	panic(http.ErrAbortHandler)
}

// contentType is the type of a cached kind, as proxy.golang.org sends it.
func contentType(kind string) string {
	switch kind {
	case kindInfo:
		return "application/json"
	case kindZip:
		return "application/zip"
	}
	return "text/plain; charset=utf-8"
}

// cached serves the cache file p, fetching it from u first on a miss (at most limit bytes), as ctype.
func (s *Server) cached(w http.ResponseWriter, r *http.Request, p string, u *url.URL, ctype string, limit int64) {
	s.serveCached(w, r, p, ctype, func(ctx context.Context) *failure { return s.fill(ctx, u, p, limit) })
}

// serveCached serves the cache file p, having fill fill it first on a miss, as ctype.
func (s *Server) serveCached(w http.ResponseWriter, r *http.Request, p, ctype string, fill func(context.Context) *failure) {
	f, ok := s.openFilled(w, r, p, fill)
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "cache unreadable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", ctype)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// openFilled opens the cache file p, having fill fill it first on a miss (fillOnce). On false it has answered the
// request itself.
func (s *Server) openFilled(w http.ResponseWriter, r *http.Request, p string,
	fill func(context.Context) *failure) (*os.File, bool) {
	if f, ok := s.cache.open(p); ok {
		return f, true
	}
	if fail := s.fillOnce(r.Context(), p, fill); fail != nil {
		fail.write(w)
		return nil, false
	}
	f, ok := s.cache.open(p)
	if !ok {
		http.Error(w, "cache unreadable", http.StatusInternalServerError)
	}
	return f, ok
}

// fillOnce has the cache file p filled by fill, once however many requests ask for it at the same time: the first
// waits for a slot and fetches, neither tied to its client's connection, so the others do not share its abort, and the
// rest wait for its answer, success or failure. Nil is success.
func (s *Server) fillOnce(ctx context.Context, p string, fill func(context.Context) *failure) *failure {
	s.fmu.Lock()
	if fl, ok := s.flights[p]; ok {
		s.fmu.Unlock()
		select {
		case <-fl.done:
			return fl.err
		case <-ctx.Done():
			return &failure{http.StatusServiceUnavailable, "request canceled"}
		}
	}
	fl := &flight{done: make(chan struct{})}
	s.flights[p] = fl
	s.fmu.Unlock()
	ctx = context.WithoutCancel(ctx) // the wait for a slot stays bounded by queueWait
	defer func() {
		s.fmu.Lock()
		delete(s.flights, p)
		s.fmu.Unlock()
		close(fl.done)
	}()
	if s.cache.has(p) {
		return nil // a download that ended after this request looked
	}
	release, refused := acquire(ctx, s.slots, s.queueWait)
	if refused != nil {
		fl.err = refused
		return refused
	}
	defer release()
	fl.err = fill(ctx)
	return fl.err
}

// fill fetches u into the cache file p, at most limit bytes; nil is success.
func (s *Server) fill(ctx context.Context, u *url.URL, p string, limit int64) *failure {
	resp, err := s.fetch(ctx, http.MethodGet, u, "")
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		return upstreamFailure(resp, err)
	}
	if err := s.cache.store(p, resp.Body, limit); err != nil {
		return &failure{http.StatusBadGateway, "upstream failed"}
	}
	return nil
}
