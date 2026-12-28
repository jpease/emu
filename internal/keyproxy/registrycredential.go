package keyproxy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The kinds of Credential that install packages from a private registry (D-748). The forwarder sends GET and HEAD on the
// declared paths and points the file URLs of an index document at itself. Publishing takes another method and is refused.
const (
	KindNPM  = "npm"
	KindPyPI = "pypi"
)

// PyPIUser is the user name a pypi credential is sent with when the policy names none, the one PyPI and GitLab document
// for a token.
const PyPIUser = "__token__"

// Bounds of a registry's answer, those of the registry proxy (internal/goproxy): an index document, unpacked, and a
// package file.
const (
	maxRegistryIndex = 128 << 20
	maxRegistryFile  = 2 << 30
)

// registryIndexTypes are the media types of each kind's index documents, whose URLs are rewritten. An answer of another
// type is a package file.
var registryIndexTypes = map[string][]string{
	KindNPM:  {"application/json", "application/vnd.npm.install-v1+json"},
	KindPyPI: {"text/html", "application/json", "application/vnd.pypi.simple.v1+json", "application/vnd.pypi.simple.v1+html"},
}

// registryHeaders are the request headers forwarded to a registry. Without accept-encoding the transport asks for gzip
// and unpacks it, so an index can be rewritten.
var registryHeaders = []string{"Accept", "User-Agent", "Range", "If-Range"}

// registryFileHeaders are the headers of a package file's answer that pass to the session.
var registryFileHeaders = []string{"Content-Type", "Content-Encoding", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified"}

// IsRegistry reports whether kind installs packages from a private registry.
func IsRegistry(kind string) bool { return kind == KindNPM || kind == KindPyPI }

// checkRegistry refuses a registry declaration with a key the kind fixes itself, or a user name basic authentication
// could not carry. An npm registry takes the token alone, so its user may be empty.
func (c Credential) checkRegistry() error {
	var errs []error
	if c.Header != "" || c.Scheme != "" || len(c.Headers) > 0 {
		errs = append(errs, fmt.Errorf("header, scheme and headers do not apply to kind %s; user sets basic authentication", c.Kind))
	}
	if !gitUserName.MatchString(c.User) && (c.User != "" || c.Kind != KindNPM) {
		errs = append(errs, fmt.Errorf("user %q is not 1 to 64 of A-Z, a-z, 0-9, ., _, @, + and -", c.User))
	}
	return errors.Join(errs...)
}

// registryAuthorization is the Authorization header of c's requests: basic with a user name, else the bearer token.
func (c Credential) registryAuthorization() string {
	if c.User == "" {
		return "Bearer " + c.Value
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.User+":"+c.Value))
}

// encodedScope is a scoped npm package's name as npm writes it in a path: @scope%2fname.
var encodedScope = regexp.MustCompile(`/(@[A-Za-z0-9._~-]+)%2[fF]`)

// registryPath is the escaped path rest as c's declared paths are compared with it: the one encoded slash npm sends, in
// a scoped name, as a slash.
func (c Credential) registryPath(rest string) string {
	if c.Kind != KindNPM {
		return rest
	}
	m := encodedScope.FindStringSubmatchIndex(rest)
	if m == nil {
		return rest
	}
	return rest[:m[3]] + "/" + rest[m[1]:]
}

// registryHandler forwards a registry credential's reads under c's Path to upstream through rt.
type registryHandler struct {
	c        Credential
	upstream *url.URL
	rt       http.RoundTripper
	log      *log.Logger
}

func (h registryHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	sw := &statusWriter{ResponseWriter: w}
	defer func() { logRequest(h.log, req, sw.code()) }() // an answer cut short is logged too
	rest := strings.TrimPrefix(req.URL.EscapedPath(), h.c.Path())
	code, why := h.c.refusal(req, h.c.registryPath(rest))
	if why == "" {
		h.forward(sw, req, rest)
		return
	}
	if code == http.StatusMethodNotAllowed {
		sw.Header().Set("Allow", "GET, HEAD")
		why = "publishing is refused; credential " + h.c.Name + " only installs"
	}
	abandonBody(w)
	refusePackage(sw, code, why)
}

// forward sends req, whose escaped path on the registry is rest, and relays the answer. The request it sends is its own,
// so nothing of the client's passes but registryHeaders and the query.
func (h registryHandler) forward(w http.ResponseWriter, req *http.Request, rest string) {
	u := *h.upstream
	u.Path, _ = url.PathUnescape(rest) // refusal admitted it, so it unescapes
	u.RawPath, u.RawQuery = rest, req.URL.RawQuery
	out, err := http.NewRequestWithContext(req.Context(), req.Method, u.String(), nil)
	if err != nil {
		refusePackage(w, http.StatusBadRequest, "the request is not one a registry takes")
		return
	}
	for _, name := range registryHeaders {
		if v := req.Header.Get(name); v != "" {
			out.Header.Set(name, v)
		}
	}
	out.Header.Set("Authorization", h.c.registryAuthorization())
	res, err := h.rt.RoundTrip(out)
	if err != nil {
		refusePackage(w, http.StatusBadGateway, "upstream unreachable")
		return
	}
	defer func() { _ = res.Body.Close() }()
	self := "http://" + req.Host + h.c.Path()
	switch {
	case res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent:
		h.answer(w, req, res, self)
	case res.StatusCode >= 300 && res.StatusCode < 400:
		h.redirect(w, res, &u, self)
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		refusePackage(w, http.StatusForbidden, fmt.Sprintf("%s answered %d; the token of credential %s may not read this package", h.c.Host, res.StatusCode, h.c.Name))
	case res.StatusCode >= 400 && res.StatusCode < 500:
		refusePackage(w, res.StatusCode, fmt.Sprintf("%s answered %d", h.c.Host, res.StatusCode))
	default:
		refusePackage(w, http.StatusBadGateway, fmt.Sprintf("%s answered %d", h.c.Host, res.StatusCode))
	}
}

// answer relays a registry's document or file. A document's URLs on the declared host are pointed at self, the
// credential's address at the forwarder, whose path rule then applies to each. Both are streamed, and one that ends early
// or passes its bound aborts the connection, so the client sees a cut answer.
func (h registryHandler) answer(w http.ResponseWriter, req *http.Request, res *http.Response, self string) {
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	index := slices.Contains(registryIndexTypes[h.c.Kind], mt)
	limit := int64(maxRegistryFile)
	if index {
		limit = maxRegistryIndex
	}
	if why := unfit(res, mt, index, limit); why != "" {
		refusePackage(w, http.StatusBadGateway, h.c.Host+why)
		return
	}
	if index {
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	} else {
		for _, name := range registryFileHeaders {
			if v := res.Header.Get(name); v != "" {
				w.Header().Set(name, v)
			}
		}
		if res.ContentLength >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
		}
	}
	w.WriteHeader(res.StatusCode)
	if req.Method == http.MethodHead {
		return
	}
	var n int64
	var err error
	if index {
		n, err = ReplaceStream(w, res.Body, []byte("https://"+h.c.Host+"/"), []byte(self+"/"), limit+1)
	} else {
		n, err = io.Copy(w, io.LimitReader(res.Body, limit+1))
	}
	if err != nil || n > limit {
		panic(http.ErrAbortHandler)
	}
}

// unfit is what is wrong with res, an answer of media type mt that is an index document or a file and at most limit
// bytes, as the rest of a sentence about the registry, or "".
func unfit(res *http.Response, mt string, index bool, limit int64) string {
	switch {
	case index && (res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != ""):
		return " sent part of an index document, or an encoded one"
	case !index && mt == "text/html":
		return " did not answer as a registry"
	case res.ContentLength > limit:
		return fmt.Sprintf(" sent more than %d MiB", limit>>20)
	}
	return ""
}

// refusePackage refuses with the reason where npm prints it, a string under error.
func refusePackage(w http.ResponseWriter, code int, why string) {
	body, _ := json.Marshal(map[string]string{"error": "emu-keyproxy: " + why}) // strings always encode
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(append(body, '\n'))
}

// redirect relays a registry's redirect, which the forwarder does not follow: one to a declared path of the same host
// leads back to self, and one to another host, such as a store of package files, is the session's to follow within its
// own allowlist. Any other is refused. from is the address that was asked.
func (h registryHandler) redirect(w http.ResponseWriter, res *http.Response, from *url.URL, self string) {
	loc := res.Header.Get("Location")
	to, err := from.Parse(loc)
	switch {
	case loc == "" || err != nil || to.Scheme != h.upstream.Scheme || to.User != nil:
		refusePackage(w, http.StatusBadGateway, h.c.Host+" answered with a redirect that is not followed")
		return
	case to.Host == h.upstream.Host:
		p := to.EscapedPath()
		if checkSegments(h.c.registryPath(p)) != nil || !h.c.allows(h.c.registryPath(p)) {
			refusePackage(w, http.StatusBadGateway, h.c.Host+" redirects to a path that credential "+h.c.Name+" does not declare")
			return
		}
		loc = self + p
		if to.RawQuery != "" {
			loc += "?" + to.RawQuery
		}
	}
	w.Header().Set("Location", loc)
	w.WriteHeader(res.StatusCode)
}
