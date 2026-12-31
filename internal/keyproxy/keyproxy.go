// Package keyproxy is the provider key forwarder: a reverse proxy that holds provider keys outside the agent's session
// (one per provider, an omp session's Anthropic key and ChatGPT token together) and adds each to the requests the
// session's CLI sends to its provider. It forwards only to the provider's fixed
// API host, through the egress proxy, only on the inference paths and methods in routes, only the headers the route
// names, and only bodies that ask the provider for no work of its own beyond inference (body.go): no provider-side
// tool the host policy did not allow, no remote MCP server, no stored object.
package keyproxy

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Provider names an API whose key a forwarder process holds; one process may hold several (New).
type Provider string

const (
	Anthropic Provider = "anthropic"
	OpenAI    Provider = "openai"
	Gemini    Provider = "gemini"
	// ChatGPT is the Codex backend of a ChatGPT login (chatgpt.com/backend-api/codex), which codex and omp's openai-codex
	// provider call with the login's access token (#180).
	ChatGPT Provider = "chatgpt"
)

// Auth is how the forwarder presents the held key upstream.
type Auth string

const (
	// AuthDefault is the provider's usual form (see routes).
	AuthDefault Auth = ""
	// AuthBearer sends the key as `Authorization: Bearer <key>`, for a credential that is an OAuth-style token.
	AuthBearer Auth = "bearer"
	// AuthAPIKey sends the key in the provider's own API-key header.
	AuthAPIKey Auth = "api-key"
	// AuthOAuth sends the key as `Authorization: Bearer <key>` and adds the provider's OAuth beta to the request's
	// `anthropic-beta` header, for a subscription token (`claude setup-token`). Anthropic only.
	AuthOAuth Auth = "oauth"
)

// ParseAuth accepts the --auth values; "" is the provider's default.
func ParseAuth(s string) (Auth, error) {
	switch a := Auth(s); a {
	case AuthDefault, AuthBearer, AuthAPIKey, AuthOAuth:
		return a, nil
	}
	return "", fmt.Errorf("unknown auth %q (want bearer, api-key or oauth)", s)
}

// with returns r presenting the key as a does. OpenAI's key only ever travels as a bearer token, so it has no
// separate API-key header to select; only a provider with an OAuth beta takes a subscription token.
func (r route) with(a Auth) (route, error) {
	switch a {
	case AuthBearer:
		r.header, r.scheme = "Authorization", "Bearer "
	case AuthAPIKey:
		if r.header == "Authorization" {
			return r, errors.New("this provider has no API-key header; its key is a bearer token")
		}
	case AuthOAuth:
		if r.oauthBeta == "" {
			return r, errors.New("this provider takes no subscription token through the forwarder")
		}
		r.header, r.scheme, r.beta = "Authorization", "Bearer ", r.oauthBeta
	}
	return r, nil
}

// route is what the forwarder does for one provider: the fixed upstream, the header that carries the held key, the
// paths and methods it forwards, the headers it passes on, and the body policy.
type route struct {
	upstream string
	header   string // the header that carries the held key (design §3.3)
	scheme   string // prefix of the header value, "Bearer " for Authorization
	paths    []pathRule
	// websocket is the path codex opens its Responses WebSocket on, "" for none. That upgrade is refused with 426, the
	// one status on which codex falls back to HTTPS at once; on another it retries and reports each retry (D-815).
	websocket string
	headers   []string // the client headers forwarded besides commonHeaders (headers.go)
	betas     []string // the anthropic-beta values allowed (headers.go); nil: the header is not checked
	// query is the query parameters forwarded, each with its one value; nil: the query is not checked. A provider that
	// takes a key or a project in the query would otherwise let a client replace the held one.
	query     map[string]string
	oauthBeta string // the beta that admits a subscription OAuth token, which AuthOAuth adds
	beta      string // a beta every forwarded request carries in anthropic-beta, added to the client's own
	check     func(*checker, *object)
	tools     toolSet // the provider-side tools the host policy allows (provider_tools)
	// keyHeaders are headers the forwarder sets from the held key itself on every request; nil for none.
	keyHeaders func(key string) [][2]string
}

// pathRule is one allowlisted path and the one method it takes. A POST carries a JSON body the route's check
// reads; a GET carries none.
type pathRule struct {
	pattern string
	method  string
}

// routes is the path allowlist, the one place it is kept. Extend it only from observed CLI traffic. A `*` in a path
// matches one model name (modelChar).
var routes = map[Provider]route{
	Anthropic: {
		upstream: "https://api.anthropic.com",
		header:   "X-Api-Key",
		paths: []pathRule{{"/v1/messages", http.MethodPost}, {"/v1/messages/count_tokens", http.MethodPost},
			{"/v1/models", http.MethodGet}},
		headers: anthropicHeaders,
		betas:   claudeBetas,
		// Claude Code 2.1.331 sends this beta itself with an OAuth token (CLAUDE_CODE_OAUTH_TOKEN); AuthOAuth adds it
		// for a client that took the placeholder for an API key, so every held subscription token goes up with it.
		oauthBeta: "oauth-2025-04-20",
		check:     checkAnthropic,
	},
	OpenAI: {
		upstream: "https://api.openai.com",
		header:   "Authorization",
		scheme:   "Bearer ",
		// No WebSocket: a protocol upgrade is refused (refusal), so codex's Responses WebSocket (a GET upgrade of
		// /v1/responses) falls back to its HTTPS POST, whose body the policy reads.
		paths:     []pathRule{{"/v1/responses", http.MethodPost}, {"/v1/models", http.MethodGet}},
		websocket: "/v1/responses",
		headers:   openAIHeaders,
		check:     checkOpenAI,
	},
	Gemini: {
		upstream: "https://generativelanguage.googleapis.com",
		header:   "X-Goog-Api-Key",
		paths: []pathRule{
			{"/v1beta/models/*:generateContent", http.MethodPost},
			{"/v1beta/models/*:streamGenerateContent", http.MethodPost},
			{"/v1beta/models/*:countTokens", http.MethodPost},
		},
		headers: geminiHeaders,
		query:   map[string]string{"alt": "sse"},
		check:   checkGemini,
	},
	// The Codex backend of a ChatGPT login, as codex 0.173.0 calls it with its base URL set to the forwarder's
	// /backend-api/codex (testdata/codex-login.json) and as omp 19.3.0's openai-codex provider calls it with its base URL set to
	// the forwarder's /backend-api (pi-ai providers/openai-codex-responses.ts; pi-catalog discovery/codex.ts): the
	// Responses POST over HTTPS (the WebSocket is turned off in the session, and an upgrade is refused anyway) and the
	// model list. The token is a ChatGPT access token; the account and residency headers come from its claims
	// (codexClaimHeaders), so the session needs neither.
	ChatGPT: {
		upstream:   "https://chatgpt.com",
		header:     "Authorization",
		scheme:     "Bearer ",
		paths:      []pathRule{{"/backend-api/codex/responses", http.MethodPost}, {"/backend-api/codex/models", http.MethodGet}},
		websocket:  "/backend-api/codex/responses",
		headers:    chatgptHeaders,
		check:      checkChatGPT,
		keyHeaders: codexClaimHeaders,
	},
}

// ParseProvider accepts the --provider values.
func ParseProvider(s string) (Provider, error) {
	if _, ok := routes[Provider(s)]; !ok {
		return "", fmt.Errorf("unknown provider %q (want anthropic, openai, gemini or chatgpt)", s)
	}
	return Provider(s), nil
}

// overlaps reports whether a path one of r's rules matches could also match one of o's: a forwarder holding both
// could not tell whose key a request is for.
func (r route) overlaps(o route) bool {
	for _, p := range r.paths {
		for _, q := range o.paths {
			if p.pattern == q.pattern || matchPath(p.pattern, q.pattern) || matchPath(q.pattern, p.pattern) {
				return true
			}
		}
	}
	return false
}

// rule is path's allowlist entry. path is the request's escaped path, so what is checked is what is forwarded: an
// encoded or doubled slash, a dot segment or a trailing slash matches nothing.
func (r route) rule(path string) (pathRule, bool) {
	for _, p := range r.paths {
		if matchPath(p.pattern, path) {
			return p, true
		}
	}
	return pathRule{}, false
}

// matchPath matches path against pattern, where a `*` stands for one non-empty run of modelChar.
func matchPath(pattern, path string) bool {
	prefix, suffix, wild := strings.Cut(pattern, "*")
	if !wild {
		return path == pattern
	}
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) || len(path) <= len(prefix)+len(suffix) {
		return false
	}
	for _, c := range []byte(path[len(prefix) : len(path)-len(suffix)]) {
		if !modelChar(c) {
			return false
		}
	}
	return true
}

func modelChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '_' || c == '-'
}

// refusal is why req is not forwarded, with the status to answer, or "" when it is. It reads and checks the body,
// and leaves the bytes it checked in req.Body, which is what goes upstream.
func (r route) refusal(w http.ResponseWriter, req *http.Request, g *bodyGate) (int, string) {
	p, ok := r.rule(req.URL.EscapedPath())
	if !ok {
		return http.StatusForbidden, "path not allowed"
	}
	if req.Header.Get("Upgrade") != "" || headerHasToken(req.Header, "Connection", "upgrade") {
		code := http.StatusForbidden
		if req.Method == http.MethodGet && p.pattern == r.websocket && headerHasToken(req.Header, "Upgrade", "websocket") {
			code = http.StatusUpgradeRequired
		}
		return code, "protocol upgrades are not forwarded"
	}
	if req.Method != p.method {
		return http.StatusMethodNotAllowed, "method " + quote(req.Method) + " not allowed on this path"
	}
	if why := r.queryRefusal(req.URL.RawQuery); why != "" {
		return http.StatusForbidden, why
	}
	if why := r.betaRefusal(req.Header.Values(betaHeader), r.tools); why != "" {
		return http.StatusForbidden, why
	}
	return r.bodyRefusal(w, req, p, g)
}

// queryRefusal is why the query raw is not forwarded, or "" when it is. It names the parameter and never its value,
// which may be a key.
func (r route) queryRefusal(raw string) string {
	if r.query == nil {
		return ""
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "malformed query"
	}
	for _, name := range slices.Sorted(maps.Keys(q)) {
		if want, ok := r.query[name]; !ok || len(q[name]) != 1 || q[name][0] != want {
			return "the query parameter " + quote(name) + " is not forwarded"
		}
	}
	return ""
}

// bodyRefusal reads req's body up to maxBody and applies the route's body policy: a GET carries none, a POST one JSON
// object the check admits. A compressed body is refused: the check reads plain JSON only. The read holds one of g's
// slots and must finish within g's timeout. An admitted body counts against g's budget until it has been sent.
func (r route) bodyRefusal(w http.ResponseWriter, req *http.Request, p pathRule, g *bodyGate) (int, string) {
	if ce := req.Header.Get("Content-Encoding"); ce != "" && !strings.EqualFold(ce, "identity") {
		return http.StatusUnsupportedMediaType, "a compressed request body is not forwarded"
	}
	b, code, why := g.read(w, req, maxBody, false)
	if why != "" {
		return code, why
	}
	if code, why = r.checkBody(b, p, g); why != "" {
		_ = req.Body.Close() // nothing sends it
	}
	return code, why
}

// checkBody applies the route's body policy to b. One body of a forwarder is checked at a time: what the check builds
// is not in g's budget.
func (r route) checkBody(b []byte, p pathRule, g *bodyGate) (int, string) {
	if p.method == http.MethodGet {
		if len(b) > 0 {
			return http.StatusBadRequest, "a GET request carries no body"
		}
		return 0, ""
	}
	g.checking.Lock()
	defer g.checking.Unlock()
	o, err := parseBody(b)
	switch {
	case errors.Is(err, errTooManyValues):
		return http.StatusRequestEntityTooLarge, err.Error()
	case err != nil:
		return http.StatusBadRequest, err.Error()
	}
	c := &checker{tools: r.tools}
	r.check(c, o)
	if c.why != "" {
		return http.StatusForbidden, c.why
	}
	return 0, ""
}

// Limits on request bodies: a client that sends headers and then stalls must not pin up to maxBody bytes of the
// forwarder's memory for the whole session, and all bodies together must fit its container. Responses are not bounded:
// model output streams for minutes, and none of it is kept.
//
// The container has 256 MiB (docker's keyArgs). maxHeld and the packs' 32 MiB (maxGitPacks) leave 160 MiB for the check
// of one body (up to about 65 MiB, with maxValues), the program and what the garbage collector has not freed yet
// (MemoryLimit).
const (
	maxBodies   = 16               // bodies read at once; the next request gets 503
	bodyTimeout = 60 * time.Second // time a whole body may take to arrive
	maxHeld     = 64 << 20         // bytes of provider bodies held at once, until each is sent; the next request gets 503
)

// MemoryLimit is the forwarder's soft memory limit (debug.SetMemoryLimit): near its container's 256 MiB the garbage
// collector runs instead of letting the freed bodies add up.
const MemoryLimit = 208 << 20

// bodyGate bounds the request bodies a forwarder reads at once, the time each takes and the bytes they hold.
type bodyGate struct {
	slots    chan struct{}
	timeout  time.Duration
	checking sync.Mutex   // held while a body is checked
	max      int64        // bytes of bodies held at once; 0 for no limit
	held     atomic.Int64 // bytes of bodies held now
}

func newBodyGate(n int, timeout time.Duration, maxBytes int64) *bodyGate {
	return &bodyGate{slots: make(chan struct{}, n), timeout: timeout, max: maxBytes}
}

// hold counts n more bytes as held, unless they do not fit.
func (g *bodyGate) hold(n int64) bool {
	if now := g.held.Add(n); g.max > 0 && now > g.max {
		g.held.Add(-n)
		return false
	}
	return true
}

// heldBody is a request body in memory. Once it has been read to its end, or closed, it drops the bytes and frees them
// in the gate: a response may stream for minutes after its request was sent. The transport may close it while it still
// reads.
type heldBody struct {
	mu   sync.Mutex
	b    []byte // what is left to read
	free func() // nil once called
}

func (h *heldBody) Read(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.free == nil {
		return 0, io.EOF
	}
	n := copy(p, h.b)
	if h.b = h.b[n:]; len(h.b) == 0 {
		h.drop()
		return n, io.EOF
	}
	return n, nil
}

func (h *heldBody) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop()
	return nil
}

func (h *heldBody) drop() {
	if h.free != nil {
		h.b = nil
		h.free()
		h.free = nil
	}
}

// begin takes a slot and sets the read deadline on req's connection for a body about to be read; release gives
// both back (the deadline is cleared, so it cannot cut the response, which may stream long after). release(false)
// leaves the deadline expired (see abandonBody). When the gate is full, why is set and the request is refused with
// code.
func (g *bodyGate) begin(w http.ResponseWriter) (release func(ok bool), code int, why string) {
	select {
	case g.slots <- struct{}{}:
	default:
		return nil, http.StatusServiceUnavailable, g.full(w)
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(g.timeout)) // unsupported on a recorder; a real connection supports it
	return func(ok bool) {
		if ok {
			_ = rc.SetReadDeadline(time.Time{})
		}
		<-g.slots
	}, 0, ""
}

// full is why a request is refused whose body has no room now, and tells the client to try again.
func (g *bodyGate) full(w http.ResponseWriter) string {
	abandonBody(w)
	w.Header().Set("Retry-After", "1")
	return "too many request bodies in flight; try again shortly"
}

// abandonBody ends the connection after the response to a request whose body is left unread: it asks the client to
// close and expires the read deadline, so the server's drain of the rest of the body (which it does before it
// closes) fails at once instead of waiting for a client that stalls.
func abandonBody(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now())
}

// read reads req's body through g, gunzipped with gz, and leaves the bytes it returns in req.Body, without the
// Content-Encoding they no longer have. A body over limit bytes, as sent or gunzipped, is refused, as is one that does
// not arrive in time. The bytes count as held from before they are read until req.Body has been read or closed; when
// they do not fit, the request is refused.
func (g *bodyGate) read(w http.ResponseWriter, req *http.Request, limit int64, gz bool) ([]byte, int, string) {
	tooLarge := fmt.Sprintf("the request body is larger than %d MiB", limit>>20)
	if req.ContentLength > limit {
		return nil, http.StatusRequestEntityTooLarge, tooLarge
	}
	if req.Body == nil || req.Body == http.NoBody {
		return nil, 0, ""
	}
	size, room := req.ContentLength, req.ContentLength
	if size < 0 || gz {
		size, room = -1, 2*limit // the buffer and the larger one it is copied to as it grows
	}
	if !g.hold(room) {
		return nil, http.StatusServiceUnavailable, g.full(w)
	}
	release, code, why := g.begin(w)
	if why != "" {
		g.held.Add(-room)
		return nil, code, why
	}
	sent := &io.LimitedReader{R: req.Body, N: limit + 1}
	b, err := readBody(sent, size, limit, gz)
	release(err == nil)
	keep := int64(cap(b))
	if err != nil || int64(len(b)) > limit {
		keep = 0
	}
	g.held.Add(keep - room)
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		abandonBody(w)
		return nil, http.StatusRequestTimeout, "the request body did not arrive in time"
	case sent.N == 0 || int64(len(b)) > limit:
		return nil, http.StatusRequestEntityTooLarge, tooLarge
	case err != nil:
		return nil, http.StatusBadRequest, "the request body could not be read"
	}
	g.handOver(req, b, keep)
	return b, 0, ""
}

// handOver makes b, which counts as keep bytes held, req's body.
func (g *bodyGate) handOver(req *http.Request, b []byte, keep int64) {
	req.Body, req.ContentLength, req.TransferEncoding = &heldBody{b: b, free: func() { g.held.Add(-keep) }}, int64(len(b)), nil
	if len(b) == 0 {
		_ = req.Body.Close()
		req.Body = http.NoBody
	}
	req.Header.Del("Content-Encoding")
}

// readBody is r's bytes: size of them, or with size -1 all, gunzipped with gz, up to one past limit.
func readBody(r io.Reader, size, limit int64, gz bool) ([]byte, error) {
	if size >= 0 {
		b := make([]byte, size)
		_, err := io.ReadFull(r, b)
		return b, err
	}
	if gz {
		z, err := gzip.NewReader(r)
		if err != nil {
			return nil, err
		}
		r = z
	}
	return io.ReadAll(io.LimitReader(r, limit+1))
}

// headerHasToken reports whether one of h's name lines lists token, comma-separated, in any case.
func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// UpstreamHost is the host name of provider p's fixed upstream, the one host its forwarder sends to; "" for an unknown
// provider. The egress proxy refuses it to a session whose key the forwarder holds (#186).
func UpstreamHost(p Provider) string {
	r, ok := routes[p]
	if !ok {
		return ""
	}
	u, err := url.Parse(r.upstream)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Providers are the providers a forwarder can hold a key for, in a fixed order.
func Providers() []Provider { return []Provider{Anthropic, OpenAI, Gemini, ChatGPT} }

// Held is one key a forwarder holds: the provider it is for, how it goes upstream, and the key itself.
type Held struct {
	Provider Provider
	Auth     Auth
	Key      string
}

// String names the provider without the key, so a formatted Held never prints it.
func (h Held) String() string { return string(h.Provider) + " (key held)" }

// New returns the forwarder holding the keys in held, at most one per provider, each presented upstream as its Auth
// says, letting through the provider-side tools in tools. A request goes to the provider whose path allowlist names
// its path; providers whose paths could overlap cannot be held together. Every request leaves through the HTTP proxy
// egress (a CONNECT to its provider's fixed host), whatever the client's Host header or request URI says. log
// receives one line per request: method, path and status, never headers, query or bodies.
func New(held []Held, tools []ProviderTool, egress *url.URL, logTo *log.Logger) (http.Handler, error) {
	return NewAllowing(held, tools, nil, egress, logTo)
}

// NewAllowing is New that also lets through the anthropic-beta values in betas (the repo's policy allow_betas, each
// checked by ParseBeta) beside Claude Code's built-in list; other providers' routes do not check betas.
func NewAllowing(held []Held, tools []ProviderTool, betas []string, egress *url.URL, logTo *log.Logger) (http.Handler, error) {
	if len(held) == 0 {
		return nil, errors.New("no key to hold")
	}
	var rs []route
	var hs []http.Handler
	g := newBodyGate(maxBodies, bodyTimeout, maxHeld)
	for i, h := range held {
		r, ok := routes[h.Provider]
		if !ok {
			return nil, fmt.Errorf("unknown provider %q", h.Provider)
		}
		for _, o := range held[:i] {
			if o.Provider == h.Provider || routes[o.Provider].overlaps(r) {
				return nil, fmt.Errorf("the forwarder cannot hold keys for both %s and %s", o.Provider, h.Provider)
			}
		}
		r, err := r.with(h.Auth)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", h.Provider, err)
		}
		r.tools = SortProviderTools(tools)
		r = r.allowing(betas)
		if err := CheckKey(h.Key); err != nil {
			return nil, fmt.Errorf("%s: %w", h.Provider, err)
		}
		upstream, rt := target(r.upstream, egress)
		up, err := url.Parse(upstream)
		if err != nil {
			return nil, err
		}
		rs, hs = append(rs, r), append(hs, newGatedHandler(r, up, h.Key, rt, logTo, g))
	}
	if len(hs) == 1 {
		return hs[0], nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for i, r := range rs {
			if _, ok := r.rule(req.URL.EscapedPath()); ok {
				hs[i].ServeHTTP(w, req)
				return
			}
		}
		hs[0].ServeHTTP(w, req) // refuses the path and logs it
	}), nil
}

// egressTransport sends every request through the proxy at egress, ignoring NO_PROXY and the environment.
func egressTransport(egress *url.URL) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = http.ProxyURL(egress)
	return t
}

// betaHeader carries Anthropic's opt-in features as a comma-separated list, on one or several lines.
const betaHeader = "Anthropic-Beta"

// withBeta is the anthropic-beta value of a request whose header lines are values, with beta added unless one of
// them already names it: the client's own betas in their order, on one line.
func withBeta(values []string, beta string) string {
	betas := splitBetas(values)
	if !slices.Contains(betas, beta) {
		betas = append(betas, beta)
	}
	return strings.Join(betas, ",")
}

func newHandler(r route, upstream *url.URL, key string, rt http.RoundTripper, logTo *log.Logger) http.Handler {
	return newGatedHandler(r, upstream, key, rt, logTo, newBodyGate(maxBodies, bodyTimeout, maxHeld))
}

// newGatedHandler is newHandler reading request bodies through g, which a forwarder shares among its providers.
func newGatedHandler(r route, upstream *url.URL, key string, rt http.RoundTripper, logTo *log.Logger, g *bodyGate) http.Handler {
	value := r.scheme + key
	var fromKey [][2]string
	if r.keyHeaders != nil {
		fromKey = r.keyHeaders(key)
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream) // also sets the outbound Host to the upstream's
			r.filterHeaders(pr.Out.Header)
			pr.Out.Trailer = nil // filled by the body read, and filterHeaders does not see it
			pr.Out.Header.Set(r.header, value)
			for _, h := range fromKey {
				pr.Out.Header.Set(h[0], h[1])
			}
			if r.beta != "" {
				pr.Out.Header.Set(betaHeader, withBeta(pr.Out.Header.Values(betaHeader), r.beta))
			}
		},
		Transport:     rt,
		FlushInterval: -1,                         // stream server-sent events as they arrive
		ErrorLog:      log.New(io.Discard, "", 0), // its messages carry the request URL
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "emu-keyproxy: upstream unreachable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		if code, why := r.refusal(w, req, g); why != "" {
			if code == http.StatusMethodNotAllowed {
				if p, ok := r.rule(req.URL.EscapedPath()); ok {
					sw.Header().Set("Allow", p.method)
				}
			}
			abandonBody(w)
			refuse(sw, code, why)
		} else {
			rp.ServeHTTP(sw, req)
		}
		logRequest(logTo, req, sw.code())
	})
}

// logRequest logs req's method and path and the status it got. The session chooses both, so each is cut. The method is
// a token by then, which holds no space or control character.
func logRequest(logTo *log.Logger, req *http.Request, code int) {
	logTo.Printf("%s %q %d", cut(req.Method, 32), cut(req.URL.Path, 256), code)
}

// refuse answers a request the forwarder does not send, in a JSON shape all three providers' clients read an error
// message from (error.message), so the CLI shows the reason.
func refuse(w http.ResponseWriter, code int, why string) {
	body, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{
		"type": "emu_keyproxy_refusal", "code": code, "message": "emu-keyproxy: " + why}})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = w.Write(append(body, '\n'))
}

// statusWriter records the response status for the log line.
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

// Unwrap lets http.ResponseController reach Flush on the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// Port is the forwarder's default TCP port.
const Port = 8080

// maxHeader bounds a request's headers; Go's default is 1 MiB on each connection.
const maxHeader = 64 << 10

// Server serves h with no error log (its messages can carry request details), a header read timeout and maxHeader.
// Responses have no write timeout: model output streams for minutes.
func Server(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 30 * time.Second,
		MaxHeaderBytes:    maxHeader,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
}
