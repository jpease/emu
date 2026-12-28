package driver

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
)

// git with a dev session's settings and nothing else clones a public repository of a real git http-backend by each
// form of its address, through the registry proxy. A push to the same address is refused by the proxy though the
// backend accepts one, a token the session brings never goes up, and a repository a git credential declares goes to the
// key forwarder.
func TestDevSessionGitReadsGitHub(t *testing.T) {
	dir := t.TempDir()
	var env []string
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "NO_PROXY=127.0.0.1"}, env)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := git(args...)
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return out
	}
	work := filepath.Join(dir, "work")
	must("init", "-q", "-b", "main", work)
	must("-C", work, "commit", "-q", "--allow-empty", "-m", "one")
	for _, name := range []string{"public", "private"} {
		bare := filepath.Join(dir, "srv", "owner", name+".git")
		must("clone", "-q", "--bare", work, bare)
		must("-C", bare, "config", "http.receivepack", "true")
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: bin, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Join(dir, "srv"), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=owner"}}
	var mu sync.Mutex
	var seen []string
	gitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.RequestURI+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		backend.ServeHTTP(w, r)
	}))
	defer gitHub.Close()
	up, err := url.Parse(gitHub.URL)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	reg := httptest.NewServer(goproxy.New(goproxy.Config{Modules: up, SumDB: up, GitHub: up, CacheDir: t.TempDir(), Log: &log,
		GitHubClients: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}))
	defer reg.Close()
	var toForwarder []string
	fwd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toForwarder = append(toForwarder, r.URL.Path)
		http.Error(w, "forwarder", http.StatusForbidden)
	}))
	defer fwd.Close()

	held := []Credential{{Credential: keyproxy.Credential{Name: "x", Kind: keyproxy.KindGit, Host: "github.com", Paths: []string{"/owner/private"}}}}
	env = GitConfigEnv(&RunOptions{Net: proxy.NetDev}, reg.URL, "", GitCredentialConfig(held, fwd.URL))
	clone := filepath.Join(dir, "clone")
	must("clone", "-q", "https://github.com/owner/public.git", clone)
	for _, remote := range []string{"https://github.com/owner/public", "ssh://git@github.com/owner/public.git", "git@github.com:owner/public.git"} {
		if out := must("ls-remote", remote, "main"); !strings.Contains(out, "refs/heads/main") {
			t.Errorf("ls-remote %s: %s", remote, out)
		}
	}
	must("-C", clone, "commit", "-q", "--allow-empty", "-m", "two")
	token := "Basic " + base64.StdEncoding.EncodeToString([]byte("x:attacker"))
	out, err := git("-C", clone, "-c", "http.extraHeader=Authorization: "+token, "push", "origin", "main")
	if err == nil || !strings.Contains(out, "dev reads GitHub only") {
		t.Errorf("push: %v\n%s", err, out)
	}
	must("-C", clone, "-c", "http.extraHeader=Authorization: "+token, "fetch", "-q")
	mu.Lock()
	upstream := strings.Join(seen, "\n")
	mu.Unlock()
	if strings.Contains(upstream, "receive-pack") || strings.Contains(upstream, "Basic") {
		t.Errorf("GitHub saw:\n%s", upstream)
	}
	if out, err := git("ls-remote", "https://github.com/owner/private"); err == nil || len(toForwarder) != 1 || strings.Contains(upstream, "private") {
		t.Errorf("a declared repository: %v, forwarder saw %q\n%s", err, toForwarder, out)
	}

	env = append(GitConfigEnv(&RunOptions{Net: proxy.NetLLM, LLMRegistry: true}, reg.URL, "", nil), "HTTPS_PROXY=http://127.0.0.1:9")
	if out, err := git("ls-remote", "https://github.com/owner/public"); err == nil {
		t.Errorf("an llm session's git reached GitHub: %s", out)
	}
}
