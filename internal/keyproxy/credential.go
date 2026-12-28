package keyproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Credential is one host credential the forwarder holds besides provider keys (#242): a token for a fixed HTTPS host
// that the session reaches under Path() with a placeholder in place of the token. With Kind KindGit it fetches git
// repositories (gitHandler), with KindNPM or KindPyPI it installs packages (registryHandler), and for all three Header,
// Scheme and Headers are empty. Otherwise the forwarder sends only GET and
// HEAD, without a body, on the declared path prefixes, with only readHeaders and the declared Headers of the
// client's, and sets Header to Scheme followed by Value. Everything but Value is the policy's declaration and travels
// on the forwarder's command line (Spec); Value travels on its stdin only.
type Credential struct {
	Name    string   `json:"name"`
	Host    string   `json:"host"`
	Kind    string   `json:"kind,omitempty"` // "", KindGit, KindNPM or KindPyPI
	User    string   `json:"user,omitempty"` // the user name sent with Value as the password; "" sends a bearer token
	Header  string   `json:"header"`
	Scheme  string   `json:"scheme,omitempty"`
	Paths   []string `json:"paths"`
	Headers []string `json:"headers,omitempty"`
	Value   string   `json:"-"`
}

// String names the credential without its value, so a formatted Credential never prints it.
func (c Credential) String() string { return c.Name + " (" + c.Host + ", held)" }

// CredentialPrefix starts every credential's path at the forwarder; no provider path does.
const CredentialPrefix = "/cred/"

// Path is where the session reaches c at the forwarder: its base URL is the forwarder's URL followed by Path.
func (c Credential) Path() string { return CredentialPrefix + c.Name }

// Limits of a declaration.
const (
	maxCredentialPaths   = 32
	maxCredentialHeaders = 16
	maxScheme            = 32
)

var (
	credentialName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	headerName     = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	schemeText     = regexp.MustCompile(`^[\x21-\x7e]*(?: [\x21-\x7e]*)*$`)
)

// readHeaders are the request headers every credential forwards, lower case: content negotiation, caching and
// ranges. Anything else, the client's credentials and cookies among them, is dropped unless the declaration names it.
var readHeaders = []string{"accept", "accept-encoding", "user-agent", "if-none-match", "if-modified-since",
	"range", "if-range"}

// refusedHeaders may never be forwarded from a client: credentials, cookies, hop-by-hop and framing headers, and the
// headers that change a request's method or claimed origin. A prefix ends in `-`.
var refusedHeaders = []string{"authorization", "proxy-", "cookie", "host", "connection", "upgrade", "te", "trailer",
	"transfer-encoding", "keep-alive", "content-length", "content-type", "content-encoding", "expect",
	"x-http-method-override", "x-http-method", "x-method-override", "forwarded", "x-forwarded-", "x-real-ip"}

// CheckCredentialName refuses a name that is not 1 to 32 of a-z, 0-9 and -, starting with a letter.
func CheckCredentialName(name string) error {
	if !credentialName.MatchString(name) {
		return fmt.Errorf("credential name %q is not 1 to 32 of a-z, 0-9 and -, starting with a letter", name)
	}
	return nil
}

// CheckCredentialPath refuses a path prefix that could match something other than what it reads as: it starts with
// `/`, holds no empty, `.` or `..` segment, and no `%`, `\`, `?`, `#` or white space. A path ending in `/` is a
// prefix; any other is one exact path.
func CheckCredentialPath(p string) error {
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("path %q must start with /", p)
	}
	if strings.ContainsAny(p, "%\\?# \t\r\n") {
		return fmt.Errorf("path %q holds %%, \\, ?, # or white space", p)
	}
	if err := checkSegments(p); err != nil {
		return fmt.Errorf("path %q %w", p, err)
	}
	return nil
}

// checkSegments refuses an escaped path with an empty segment (`//`), a `.` or `..` segment, a backslash or an
// encoded slash, backslash or dot, so the prefix match sees the path the upstream will. A trailing `/` is allowed.
func checkSegments(p string) error {
	l := strings.ToLower(p)
	if strings.Contains(l, "\\") || strings.Contains(l, "%2f") || strings.Contains(l, "%5c") || strings.Contains(l, "%2e") {
		return errors.New("holds a backslash or an encoded slash, backslash or dot")
	}
	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, s := range segs {
		switch {
		case s == "" && i == len(segs)-1:
		case s == "":
			return errors.New("holds an empty segment (//)")
		case s == "." || s == "..":
			return errors.New("holds a . or .. segment")
		}
	}
	return nil
}

// CheckCredentialHost refuses a host that is not a lower-case DNS name with at least one dot, and a provider's
// upstream host: a provider's key goes only through its route and that route's body policy.
func CheckCredentialHost(h string) error {
	if h == "" || len(h) > 253 || !strings.Contains(h, ".") || strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") ||
		strings.Contains(h, "..") || strings.IndexFunc(h, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.'
	}) >= 0 {
		return fmt.Errorf("host %q is not a lower-case host name", h)
	}
	for _, p := range Providers() {
		if UpstreamHost(p) == h {
			return fmt.Errorf("host %q is %s's API host; its key goes through the provider forwarding only", h, p)
		}
	}
	return nil
}

// refusedHeader reports whether refusedHeaders holds the lower-case header name l.
func refusedHeader(l string) bool {
	return slices.ContainsFunc(refusedHeaders, func(r string) bool {
		if strings.HasSuffix(r, "-") {
			return strings.HasPrefix(l, r)
		}
		return l == r
	})
}

// checkForwarded refuses a forwarded header name that is not a token or that refusedHeaders holds, and the header
// that carries the credential itself.
func (c Credential) checkForwarded(name string) error {
	l := strings.ToLower(name)
	if !headerName.MatchString(name) {
		return fmt.Errorf("header %q is not a header name", name)
	}
	if l == strings.ToLower(c.Header) || refusedHeader(l) {
		return fmt.Errorf("header %q may not be forwarded from the session", name)
	}
	return nil
}

// Check refuses a declaration the forwarder could not enforce as written: see CheckCredentialName,
// CheckCredentialHost and CheckCredentialPath; Header a header name that is Authorization or not one of
// refusedHeaders, Scheme printable ASCII, at most 32 bytes, and Headers forwardable names; or for another kind none of
// the three (checkGit, checkRegistry). Value is not checked here (CheckKey).
func (c Credential) Check() error {
	errs := []error{CheckCredentialName(c.Name), CheckCredentialHost(c.Host)}
	h := strings.ToLower(c.Header)
	switch {
	case c.Kind == KindGit:
		errs = append(errs, c.checkGit())
	case IsRegistry(c.Kind):
		errs = append(errs, c.checkRegistry())
	case c.Kind != "":
		errs = append(errs, fmt.Errorf("kind %q is not git, npm or pypi", c.Kind))
	case c.User != "":
		errs = append(errs, errors.New("user applies to the kinds git, npm and pypi only"))
	case !headerName.MatchString(c.Header):
		errs = append(errs, fmt.Errorf("header %q is not a header name", c.Header))
	case h != "authorization" && refusedHeader(h):
		errs = append(errs, fmt.Errorf("header %q cannot carry a credential", c.Header))
	}
	if len(c.Scheme) > maxScheme || !schemeText.MatchString(c.Scheme) {
		errs = append(errs, fmt.Errorf("scheme %q is not up to %d printable ASCII characters", c.Scheme, maxScheme))
	}
	if len(c.Paths) == 0 || len(c.Paths) > maxCredentialPaths {
		errs = append(errs, fmt.Errorf("paths: list 1 to %d path prefixes", maxCredentialPaths))
	}
	for _, p := range c.Paths {
		errs = append(errs, CheckCredentialPath(p))
	}
	if len(c.Headers) > maxCredentialHeaders {
		errs = append(errs, fmt.Errorf("headers: at most %d", maxCredentialHeaders))
	}
	for _, n := range c.Headers {
		errs = append(errs, c.checkForwarded(n))
	}
	return errors.Join(errs...)
}

// Spec is c's declaration as the forwarder's --credential value, without its value.
func (c Credential) Spec() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// ParseCredential reads a --credential value (Spec) and checks it.
func ParseCredential(s string) (Credential, error) {
	var c Credential
	d := json.NewDecoder(strings.NewReader(s))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Credential{}, fmt.Errorf("--credential: %w", err)
	}
	if err := c.Check(); err != nil {
		return Credential{}, fmt.Errorf("--credential %s: %w", c.Name, err)
	}
	return c, nil
}

// allows reports whether the escaped upstream path p falls under one of c's paths.
func (c Credential) allows(p string) bool {
	return slices.ContainsFunc(c.Paths, func(q string) bool {
		return p == q || strings.HasSuffix(q, "/") && strings.HasPrefix(p, q)
	})
}

// forwards reports whether the forwarder passes a client's header name for c.
func (c Credential) forwards(name string) bool {
	l := strings.ToLower(name)
	return slices.Contains(readHeaders, l) || slices.ContainsFunc(c.Headers, func(h string) bool { return strings.EqualFold(h, l) })
}

// refusal is why req, whose escaped path below c's Path is rest, is not forwarded, with the status to answer, or "".
func (c Credential) refusal(req *http.Request, rest string) (int, string) {
	if req.Header.Get("Upgrade") != "" || headerHasToken(req.Header, "Connection", "upgrade") {
		return http.StatusForbidden, "protocol upgrades are not forwarded"
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return http.StatusMethodNotAllowed, "method " + quote(req.Method) + " not allowed; credentials are read-only (GET and HEAD)"
	}
	if req.ContentLength != 0 || len(req.TransferEncoding) > 0 {
		return http.StatusBadRequest, "a GET or HEAD request carries no body"
	}
	if err := checkSegments(rest); err != nil || !c.allows(rest) {
		return http.StatusForbidden, "path not allowed for credential " + c.Name
	}
	return 0, ""
}

// below is req for the escaped upstream path rest, which checkSegments admitted, so it unescapes.
func below(req *http.Request, rest string) *http.Request {
	out := req.Clone(req.Context())
	out.URL.Path, _ = url.PathUnescape(rest)
	out.URL.RawPath = rest
	return out
}

// credentialHandler forwards requests under c's Path to upstream through rt, with the held value in c's header.
// packs are the forwarder's slots for git pack requests (newPackSlots), which another kind does not use.
func credentialHandler(c Credential, upstream *url.URL, rt http.RoundTripper, logTo *log.Logger, packs chan struct{}) http.Handler {
	if c.Kind == KindGit {
		return gitHandler(c, upstream, rt, logTo, packs)
	}
	if IsRegistry(c.Kind) {
		return registryHandler{c, upstream, rt, logTo}
	}
	value := c.Scheme + c.Value
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			for name := range pr.Out.Header {
				if !c.forwards(name) {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Trailer = nil // no header filter sees it
			pr.Out.Header.Set(c.Header, value)
		},
		Transport:     rt,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "emu-keyproxy: upstream unreachable", http.StatusBadGateway)
		},
	}
	prefix := c.Path()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		rest := strings.TrimPrefix(req.URL.EscapedPath(), prefix)
		if rest == "" {
			rest = "/"
		}
		if code, why := c.refusal(req, rest); why != "" {
			if code == http.StatusMethodNotAllowed {
				sw.Header().Set("Allow", "GET, HEAD")
			}
			abandonBody(w)
			refuse(sw, code, why)
		} else {
			rp.ServeHTTP(sw, below(req, rest))
		}
		logRequest(logTo, req, sw.code())
	})
}

// Forwarder is the whole forwarder: requests under a credential's Path go to that credential, everything else to
// providers (New's handler), or is refused when the forwarder holds no provider key (providers nil). Every credential
// request leaves through the HTTP proxy egress, to the credential's fixed host. log receives one line per request:
// method, path and status.
func Forwarder(providers http.Handler, creds []Credential, egress *url.URL, logTo *log.Logger) (http.Handler, error) {
	if providers == nil && len(creds) == 0 {
		return nil, errors.New("no key or credential to hold")
	}
	byName := map[string]http.Handler{}
	packs := newPackSlots()
	for _, c := range creds {
		if err := c.Check(); err != nil {
			return nil, fmt.Errorf("credential %s: %w", c.Name, err)
		}
		if _, dup := byName[c.Name]; dup {
			return nil, fmt.Errorf("credential %s is given twice", c.Name)
		}
		if err := CheckKey(c.Value); err != nil {
			return nil, fmt.Errorf("credential %s: %w", c.Name, err)
		}
		upstream, rt := target("https://"+c.Host, egress)
		up, err := url.Parse(upstream)
		if err != nil {
			return nil, err
		}
		byName[c.Name] = credentialHandler(c, up, rt, logTo, packs)
	}
	if len(byName) == 0 {
		return providers, nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if rest, ok := strings.CutPrefix(req.URL.EscapedPath(), CredentialPrefix); ok {
			name, _, _ := strings.Cut(rest, "/")
			if h, ok := byName[name]; ok {
				h.ServeHTTP(w, req)
				return
			}
		} else if providers != nil {
			providers.ServeHTTP(w, req)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		refuse(sw, http.StatusForbidden, "path not allowed")
		logRequest(logTo, req, sw.code())
	}), nil
}
