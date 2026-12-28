package keyproxy

import (
	"encoding/base64"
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

// KindGit is the Credential.Kind that fetches over git's smart HTTP (D-660). The forwarder sends two requests of the
// protocol, on the declared repositories only: the ref advertisement and the pack request of git-upload-pack.
// git-receive-pack, which a push needs, is never sent.
const KindGit = "git"

// GitUser is the user name a git credential is sent with when the policy names none. GitHub takes any name with a
// token.
const GitUser = "x-access-token"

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
)

// gitHeaders are the request headers forwarded for a git credential, lower case.
var gitHeaders = []string{"accept", "accept-encoding", "user-agent", "content-type", "git-protocol"}

var gitUserName = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,64}$`)

// checkGit refuses a git declaration with a key the kind fixes itself, or a user name basic authentication or a
// policy line could not carry.
func (c Credential) checkGit() error {
	var errs []error
	if c.Header != "" || c.Scheme != "" || len(c.Headers) > 0 {
		errs = append(errs, errors.New("header, scheme and headers do not apply to kind git, which sends basic authentication"))
	}
	if !gitUserName.MatchString(c.User) {
		errs = append(errs, fmt.Errorf("user %q is not 1 to 64 of A-Z, a-z, 0-9, ., _, @, + and -", c.User))
	}
	return errors.Join(errs...)
}

// allowsRepo reports whether c's paths declare the repository at the escaped path repo: a declared path names it with
// or without .git, unless the declaration has the .git itself.
func (c Credential) allowsRepo(repo string) bool {
	return c.allows(repo) || c.allows(strings.TrimSuffix(repo, ".git"))
}

// GitConfig is the git configuration that points a session's git at c through the forwarder at url: per declared path,
// one url.<base>.insteadOf for each form a manifest writes the remote in. git matches a prefix, so a repository whose
// name continues a declared one is rewritten too, and the forwarder refuses it. nil for another kind.
func (c Credential) GitConfig(url string) [][2]string {
	if c.Kind != KindGit {
		return nil
	}
	var kv [][2]string
	for _, p := range c.Paths {
		key := "url." + url + c.Path() + p + ".insteadOf"
		for _, from := range []string{"https://" + c.Host + p, "ssh://git@" + c.Host + p, "git@" + c.Host + ":" + p[1:]} {
			kv = append(kv, [2]string{key, from})
		}
	}
	return kv
}

// gitRefusal is why req, whose escaped path below c's Path is rest, is not forwarded, with the status to answer, or
// "". It checks the repository; gitRefsRefusal and gitPackRefusal check the request.
func (c Credential) gitRefusal(w http.ResponseWriter, req *http.Request, rest string, g *bodyGate) (int, string) {
	if req.Header.Get("Upgrade") != "" || headerHasToken(req.Header, "Connection", "upgrade") {
		return http.StatusForbidden, "protocol upgrades are not forwarded"
	}
	repo, refs := strings.CutSuffix(rest, gitRefsPath)
	if refs && req.URL.RawQuery == gitReceiveQuery || strings.HasSuffix(rest, "/git-receive-pack") {
		return http.StatusForbidden, "pushes are not forwarded; credential " + c.Name + " only fetches"
	}
	if !refs {
		repo = strings.TrimSuffix(rest, gitPackPath)
	}
	if repo == rest {
		return http.StatusForbidden, "only git fetches are forwarded for credential " + c.Name
	}
	if err := checkSegments(rest); err != nil || !c.allowsRepo(repo) {
		return http.StatusForbidden, "the repository is not one the paths of credential " + c.Name + " declare"
	}
	if refs {
		return gitRefsRefusal(req)
	}
	return gitPackRefusal(w, req, g)
}

// gitRefsRefusal is why req, for a declared repository's ref advertisement, is not forwarded, or "".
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

// gitPackRefusal is why req, for a declared repository's pack, is not forwarded, or "". It reads the body through g and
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

// gitReply refuses an upstream answer that is not git's answer to a fetch: a redirect, which could lead anywhere, an
// error page, or a login page.
func (c Credential) gitReply(res *http.Response) error {
	want := gitRefsType
	if res.Request.Method == http.MethodPost {
		want = gitPackType
	}
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return gitAnswer(fmt.Sprintf("%s answered %d, a redirect, which is not followed; declare the repository's current path", c.Host, res.StatusCode))
	case res.StatusCode != http.StatusOK:
		return gitAnswer(fmt.Sprintf("%s answered %d; the token of credential %s may not read this repository", c.Host, res.StatusCode, c.Name))
	case res.Header.Get("Content-Type") != want:
		return gitAnswer(c.Host + " did not answer as a git server")
	}
	return nil
}

// gitAnswer is why an upstream answer is not passed on, as the session may read it.
type gitAnswer string

func (e gitAnswer) Error() string { return string(e) }

// gitHandler forwards a git credential's fetches under c's Path to upstream through rt, with the held value as the
// password of basic authentication. Its refusals are plain text, the one type git prints.
func gitHandler(c Credential, upstream *url.URL, rt http.RoundTripper, logTo *log.Logger) http.Handler {
	value := "Basic " + base64.StdEncoding.EncodeToString([]byte(c.User+":"+c.Value))
	g := newBodyGate(maxBodies, bodyTimeout)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			for name := range pr.Out.Header {
				if !slices.Contains(gitHeaders, strings.ToLower(name)) {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Header.Set("Authorization", value)
		},
		Transport:      rt,
		FlushInterval:  -1,
		ErrorLog:       log.New(io.Discard, "", 0),
		ModifyResponse: c.gitReply,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			why := "upstream unreachable"
			if a, ok := errors.AsType[gitAnswer](err); ok {
				why = string(a)
			}
			http.Error(w, "emu-keyproxy: "+why, http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		rest := strings.TrimPrefix(req.URL.EscapedPath(), c.Path())
		if code, why := c.gitRefusal(w, req, rest, g); why != "" {
			abandonBody(w)
			http.Error(sw, "emu-keyproxy: "+why, code)
		} else {
			rp.ServeHTTP(sw, below(req, rest))
		}
		logTo.Printf("%s %q %d", req.Method, req.URL.Path, sw.code())
	})
}
