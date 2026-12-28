package keyproxy

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// KindGit is the Credential.Kind that fetches over git's smart HTTP (D-660). The forwarder sends two requests of the
// protocol, on the declared repositories only: the ref advertisement and the pack request of git-upload-pack.
// git-receive-pack, which a push needs, is never sent.
const KindGit = "git"

// GitUser is the user name a git credential is sent with when the policy names none. GitHub takes any name with a
// token.
const GitUser = "x-access-token"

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

// maxGitPacks is how many pack requests a forwarder has in flight. Each keeps its unpacked body until its response
// ends, so they hold at most 8 x 4 MiB = 32 MiB of the forwarder's 256 MiB, which maxHeld leaves room for.
const maxGitPacks = 8

// newPackSlots are the slots for pack requests that all git credentials of one forwarder share.
func newPackSlots() chan struct{} { return make(chan struct{}, maxGitPacks) }

// gitHandler forwards a git credential's fetches under c's Path to upstream through rt, with the held value as the
// password of basic authentication (GitFetch). A pack request without a free slot of packs gets 503 at once.
func gitHandler(c Credential, upstream *url.URL, rt http.RoundTripper, logTo *log.Logger, packs chan struct{}) http.Handler {
	fetch := NewGitFetch(GitFetch{
		Program: "emu-keyproxy", Host: c.Host, Upstream: upstream, Transport: rt, Packs: packs,
		Authorization: "Basic " + base64.StdEncoding.EncodeToString([]byte(c.User+":"+c.Value)),
		Refuses: func(repo string) string {
			if c.allowsRepo(repo) {
				return ""
			}
			return "the repository is not one the paths of credential " + c.Name + " declare"
		},
		Push:   "pushes are not forwarded; credential " + c.Name + " only fetches",
		Other:  "only git fetches are forwarded for credential " + c.Name,
		Moved:  "declare the repository's current path",
		Failed: "the token of credential " + c.Name + " may not read this repository",
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		fetch.Serve(sw, req, strings.TrimPrefix(req.URL.EscapedPath(), c.Path()))
		logRequest(logTo, req, sw.code())
	})
}
