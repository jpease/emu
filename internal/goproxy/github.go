package goproxy

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
)

// The GitHub route (D-710) serves github.com read-only under /github/OWNER/REPO/: the two requests of a git fetch, and
// GET or HEAD for archives, raw files, release assets and Git LFS objects (lfs.go). It is anonymous: no credential of a
// client goes up. GitHub answers a download with a redirect to another host, which the proxy follows itself to a fixed
// list. No session's list has any of these hosts: a session that reached one could push there with a token it found.

// The GitHub hosts: the site, then where it redirects archives, raw files, release assets and LFS files, then the store
// its LFS API points at.
const (
	GitHubHost              = "github.com"
	GitHubArchiveHost       = "codeload.github.com"
	GitHubRawHost           = "raw.githubusercontent.com"
	GitHubObjectsHost       = "objects.githubusercontent.com"
	GitHubReleaseAssetsHost = "release-assets.githubusercontent.com"
	GitHubMediaHost         = "media.githubusercontent.com"
	GitHubCloudHost         = "github-cloud.githubusercontent.com"
	GitHubCloudS3Host       = "github-cloud.s3.amazonaws.com"
)

// GitHubPort is the port that serves GitHub to every client, beside what Port serves (D-711). Only the proxy VM listens
// on it: a VM session's tunnel reaches the proxy from the same address as every other tunnel, so the port tells a dev
// session from a verify run.
const GitHubPort = 3249

// PortFor is the port of a tunnel to the proxy. Only a dev session's gets GitHub.
func PortFor(gitHub bool) int {
	if gitHub {
		return GitHubPort
	}
	return Port
}

// gitHubPrefix is where the route starts.
const gitHubPrefix = "/github/"

// Bounds of the GitHub route. A pack request holds up to 4 MiB of memory until it has been sent, so the packs hold at
// most 64 MiB. A large clone may take long, so the time limit is wider than the registries'.
const (
	maxGitHubPacks     = 16
	maxGitHubDownloads = 8
	gitHubTimeout      = time.Hour
	maxGitHubPath      = 2048
)

// gitHubOnly ends the refusal of any request that is not a read the route serves.
const gitHubOnly = "dev reads GitHub only: git fetches, archives, raw files, release assets and Git LFS downloads"

// noGitHub is the refusal of a client that has the registries alone.
const noGitHub = "this run has no GitHub: only --net dev sessions read it"

var (
	gitHubRepo = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_-]{0,99})/([A-Za-z0-9._-]{1,100})/(.*)$`)
	// gitHubFile are the downloads below a repository, unescaped.
	gitHubFile = regexp.MustCompile(`^(archive/.+|(tarball|zipball)/.+|raw/[^/]+/.+|releases/download/[^/]+/.+|releases/latest/download/[^/]+)$`)
)

// splitGitHub splits the escaped path rest, OWNER/REPO/WHAT, into the repository and what is asked of it.
func splitGitHub(rest string) (repo, what string, ok bool) {
	m := gitHubRepo.FindStringSubmatch(rest)
	if m == nil || len(rest) > maxGitHubPath || strings.Trim(strings.TrimSuffix(m[2], ".git"), ".") == "" {
		return "", "", false
	}
	return m[1] + "/" + m[2], m[3], true
}

// gitHubDownload reports whether the escaped path what, below a repository, is a download the route serves. A tag may
// hold an escaped slash. A segment that is empty, a dot or two, or that holds a backslash, a control character or an
// escape of its own once unescaped is refused, so GitHub reads the path as this check did.
func gitHubDownload(what string) bool {
	p, err := url.PathUnescape(what)
	if err != nil || !gitHubFile.MatchString(p) || strings.ContainsFunc(p, func(r rune) bool {
		return r < ' ' || r == 0x7f || r == '\\' || r == '%'
	}) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(p, "/"), func(s string) bool { return s == "" || s == "." || s == ".." })
}

// newGitHub sets up the route's upstream side on s.
func (s *Server) newGitHub() {
	s.downloads = make(chan struct{}, maxGitHubDownloads)
	rt := s.cfg.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	s.gitHubFiles = &http.Client{Transport: rt, Timeout: gitHubTimeout, CheckRedirect: s.gitHubRedirect}
	s.gitHubFetch = keyproxy.NewGitFetch(keyproxy.GitFetch{
		Program: "emu-goproxy", Host: GitHubHost, Upstream: s.cfg.GitHub, Transport: rt,
		Packs: make(chan struct{}, maxGitHubPacks), Wait: s.queueWait,
		Refuses: func(string) string { return "" }, // splitGitHub checked it
		Push:    "pushes are not forwarded; " + gitHubOnly,
		Other:   gitHubOnly,
		Moved:   "use the repository's current address",
		Failed:  "a private repository needs a git [credential] in emu's policy, or the repository does not exist",
	})
}

// gitHubRedirect allows a redirect to a download host, and one within github.com to a download the route serves.
func (s *Server) gitHubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("more than %d redirects", maxRedirects)
	}
	o := origin(req.URL)
	if o == origin(s.cfg.GitHub) {
		if _, what, ok := splitGitHub(strings.TrimPrefix(req.URL.EscapedPath(), "/")); ok && gitHubDownload(what) {
			return nil
		}
	} else if slices.Contains(s.cfg.GitHubRedirects, o) {
		return nil
	}
	return fmt.Errorf("redirect to %s refused", o)
}

// WithGitHub is the handler for GitHubPort: everything ServeHTTP serves, and GitHub for every client.
func (s *Server) WithGitHub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.logged(w, r, func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, true) })
	})
}

// readsGitHub reports whether r's client is one of Config.GitHubClients.
func (s *Server) readsGitHub(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	a, err := netip.ParseAddr(host)
	return err == nil && slices.ContainsFunc(s.cfg.GitHubClients, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
}

// refuseGitHub answers a request the route does not serve.
func refuseGitHub(w http.ResponseWriter, code int, why string) {
	if code == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", "GET, HEAD")
	}
	http.Error(w, "emu-goproxy: "+why, code)
}

// gitHub serves a request of the route, whose escaped path below gitHubPrefix is rest.
func (s *Server) gitHub(w http.ResponseWriter, r *http.Request, rest string) {
	repo, what, ok := splitGitHub(rest)
	lfs, isLFS := strings.CutPrefix(what, lfsObjects)
	switch {
	case s.cfg.GitHub == nil || !hostHeader.MatchString(r.Host):
		http.NotFound(w, r)
	case !ok:
		refuseGitHub(w, http.StatusForbidden, gitHubOnly)
	case what == "info/refs" || what == "git-upload-pack" || what == "git-receive-pack":
		s.gitHubFetch.Serve(w, r, "/"+rest)
	case isLFS && lfs == "batch" && r.Method == http.MethodPost:
		s.lfsBatch(w, r, repo)
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		refuseGitHub(w, http.StatusMethodNotAllowed, gitHubOnly)
	case r.URL.RawQuery != "":
		refuseGitHub(w, http.StatusForbidden, "a query is not forwarded; "+gitHubOnly)
	case isLFS:
		s.lfsObject(w, r, repo, lfs)
	case gitHubDownload(what):
		s.gitHubFile(w, r, "/"+rest)
	default:
		refuseGitHub(w, http.StatusForbidden, gitHubOnly)
	}
}

// gitHubFile streams the download at the escaped path p, uncached: a branch's archive and a release's asset change.
func (s *Server) gitHubFile(w http.ResponseWriter, r *http.Request, p string) {
	release, refused := acquire(r.Context(), s.downloads, s.queueWait)
	if refused != nil {
		refused.write(w)
		return
	}
	defer release()
	u := *s.cfg.GitHub
	u.Path, _ = url.PathUnescape(p) // gitHubDownload checked it
	u.RawPath = p
	resp, err := fetchWith(r.Context(), s.gitHubFiles, r.Method, &u, "")
	relay(w, resp, err, maxPackage)
}
