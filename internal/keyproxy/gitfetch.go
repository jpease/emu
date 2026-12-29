package keyproxy

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The two requests of a fetch, as git makes them.
const (
	gitRefsPath     = "/info/refs"
	gitRefsQuery    = "service=git-upload-pack"
	gitPackPath     = "/git-upload-pack"
	gitRequestType  = "application/x-git-upload-pack-request"
	gitRefsType     = "application/x-git-upload-pack-advertisement"
	gitPackType     = "application/x-git-upload-pack-result"
	gitMaxBody      = 4 << 20 // bytes of a pack request, as sent and as decoded
	gitReceiveQuery = "service=git-receive-pack"
	gitReceivePath  = "/git-receive-pack"
)

// gitHeaders are the request headers forwarded with a fetch, lower case. The client's credentials are not among them.
var gitHeaders = []string{"accept", "accept-encoding", "user-agent", "content-type", "git-protocol"}

// GitFetch describes a route for git fetches over smart HTTP. It passes the ref advertisement and the pack request of
// git-upload-pack to one host and refuses everything else. The key forwarder's git credentials (D-660) and the registry
// proxy's GitHub route (D-710) use it.
type GitFetch struct {
	Program   string   // the program that answers, which starts each refusal
	Host      string   // the upstream as a refusal names it
	Upstream  *url.URL // where the requests go
	Transport http.RoundTripper
	// Packs are the slots for pack requests. One is held from before the body is read until the response ends, or until
	// its client has read nothing for WriteWait. A request waits up to Wait for a free one and then gets 503.
	Packs chan struct{}
	Wait  time.Duration
	// Authorization is the header value every request goes up with, "" for none.
	Authorization string
	// Refuses is why the repository at an escaped path is not served, or "".
	Refuses func(repo string) string
	Push    string // what a push is told
	Other   string // what a request that is no fetch is told
	Moved   string // what to do when Host redirects
	Failed  string // what an error status of Host may mean
}

// GitFetcher serves a GitFetch.
type GitFetcher struct {
	f         GitFetch
	gate      *bodyGate
	rp        *httputil.ReverseProxy
	writeWait time.Duration
}

// NewGitFetch is the server of f.
func NewGitFetch(f GitFetch) *GitFetcher {
	g := &GitFetcher{f: f, gate: newBodyGate(cap(f.Packs), bodyTimeout, 0), writeWait: WriteWait} // never full: a body is read with a slot held
	g.rp = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(f.Upstream)
			for name := range pr.Out.Header {
				if !slices.Contains(gitHeaders, strings.ToLower(name)) {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Trailer = nil // filled by the body read, and no header filter sees it
			if f.Authorization != "" {
				pr.Out.Header.Set("Authorization", f.Authorization)
			}
		},
		Transport:      f.Transport,
		FlushInterval:  -1,
		ErrorLog:       log.New(io.Discard, "", 0),
		ModifyResponse: f.reply,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			why := "upstream unreachable"
			if a, ok := errors.AsType[gitAnswer](err); ok {
				why = string(a)
			}
			f.refuse(w, http.StatusBadGateway, why)
		},
	}
	return g
}

// refuse answers in plain text, the one type git prints.
func (f GitFetch) refuse(w http.ResponseWriter, code int, why string) {
	http.Error(w, f.Program+": "+why, code)
}

// Serve answers req, whose escaped path on the upstream is rest.
func (g *GitFetcher) Serve(w http.ResponseWriter, req *http.Request, rest string) {
	if strings.HasSuffix(rest, gitPackPath) {
		if !takeSlot(req, g.f.Packs, g.f.Wait) {
			abandonBody(w)
			w.Header().Set("Retry-After", "5")
			g.f.refuse(w, http.StatusServiceUnavailable, "too many git fetches in flight; try again shortly")
			return
		}
		defer func() { <-g.f.Packs }()
		var done func()
		w, done = WithWriteWait(w, g.writeWait)
		defer done()
	}
	if code, why := g.refusal(w, req, rest); why != "" {
		abandonBody(w)
		g.f.refuse(w, code, why)
		return
	}
	g.rp.ServeHTTP(w, below(req, rest))
}

// takeSlot takes one of slots for req, waiting up to wait, and reports whether it did.
func takeSlot(req *http.Request, slots chan struct{}, wait time.Duration) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	if wait <= 0 {
		return false
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-t.C:
	case <-req.Context().Done():
	}
	return false
}

// refusal is why req, whose escaped path on the upstream is rest, is not forwarded, with the status to answer, or "". It
// checks the repository; gitRefsRefusal and gitPackRefusal check the request.
func (g *GitFetcher) refusal(w http.ResponseWriter, req *http.Request, rest string) (int, string) {
	if req.Header.Get("Upgrade") != "" || headerHasToken(req.Header, "Connection", "upgrade") {
		return http.StatusForbidden, "protocol upgrades are not forwarded"
	}
	repo, refs := strings.CutSuffix(rest, gitRefsPath)
	if refs && req.URL.RawQuery == gitReceiveQuery || strings.HasSuffix(rest, gitReceivePath) {
		return http.StatusForbidden, g.f.Push
	}
	if !refs {
		repo = strings.TrimSuffix(rest, gitPackPath)
	}
	if repo == rest {
		return http.StatusForbidden, g.f.Other
	}
	why := g.f.Refuses(repo)
	if err := checkSegments(rest); err != nil && why == "" {
		why = "the path " + err.Error()
	}
	if why != "" {
		return http.StatusForbidden, why
	}
	if refs {
		return gitRefsRefusal(req)
	}
	return gitPackRefusal(w, req, g.gate)
}

// gitRefsRefusal is why req, for a served repository's ref advertisement, is not forwarded, or "".
func gitRefsRefusal(req *http.Request) (int, string) {
	switch {
	case req.Method != http.MethodGet:
		return http.StatusMethodNotAllowed, "method " + quote(req.Method) + " not allowed on this path"
	case req.URL.RawQuery != gitRefsQuery:
		return http.StatusForbidden, "only the query " + gitRefsQuery + " is forwarded"
	case req.ContentLength != 0 || len(req.TransferEncoding) > 0:
		return http.StatusBadRequest, "a GET request carries no body"
	}
	return 0, ""
}

// gitPackRefusal is why req, for a served repository's pack, is not forwarded, or "". It reads the body through g and
// leaves it in req.Body, unpacked.
func gitPackRefusal(w http.ResponseWriter, req *http.Request, g *bodyGate) (int, string) {
	switch {
	case req.Method != http.MethodPost:
		return http.StatusMethodNotAllowed, "method " + quote(req.Method) + " not allowed on this path"
	case req.URL.RawQuery != "":
		return http.StatusForbidden, "a pack request carries no query"
	case !slices.Equal(req.Header.Values("Content-Type"), []string{gitRequestType}):
		return http.StatusUnsupportedMediaType, "only the content type " + gitRequestType + " is forwarded"
	}
	encoding := req.Header.Values("Content-Encoding")
	if len(encoding) > 0 && !slices.Equal(encoding, []string{"gzip"}) {
		return http.StatusUnsupportedMediaType, "only the content encoding gzip is forwarded"
	}
	_, code, why := g.read(w, req, gitMaxBody, len(encoding) > 0)
	return code, why
}

// reply refuses an upstream answer that is not git's answer to a fetch: a redirect, which could lead anywhere, an
// error page, or a login page.
func (f GitFetch) reply(res *http.Response) error {
	want := gitRefsType
	if res.Request.Method == http.MethodPost {
		want = gitPackType
	}
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return gitAnswer(fmt.Sprintf("%s answered %d, a redirect, which is not followed; %s", f.Host, res.StatusCode, f.Moved))
	case res.StatusCode != http.StatusOK:
		return gitAnswer(fmt.Sprintf("%s answered %d; %s", f.Host, res.StatusCode, f.Failed))
	case res.Header.Get("Content-Type") != want:
		return gitAnswer(f.Host + " did not answer as a git server")
	}
	return nil
}

// gitAnswer is why an upstream answer is not passed on, as the session may read it.
type gitAnswer string

func (e gitAnswer) Error() string { return string(e) }
