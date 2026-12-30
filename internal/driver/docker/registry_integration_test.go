//go:build integration

package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// npmLock pins one small package without dependencies, so npm ci makes one download.
const npmLock = `{"name":"t","version":"1.0.0","lockfileVersion":3,"requires":true,"packages":{
"":{"name":"t","version":"1.0.0","dependencies":{"is-number":"7.0.0"}},
"node_modules/is-number":{"version":"7.0.0","resolved":"https://registry.npmjs.org/is-number/-/is-number-7.0.0.tgz",
"integrity":"sha512-41Cifkg6e8TylSpdtTpeLVMqvSBEVzTttHvERD741+pnZ8ANv0004MRL43QKPDlK9cGvNp6NZWZUBlbGXYxxng=="}}}
`

// With the repo's llm_registry an llm session installs from the lockfile through emu's registry proxy (D-641), and
// GitHub and the proxy's GitHub route still refuse it. The proxy serves no image route here. Without the key it reaches
// neither the registry proxy nor GitHub.
func TestLLMRegistryOpensTheRegistriesAlone(t *testing.T) {
	needContainerRoute(t)
	const script = `
echo "goproxy=$GOPROXY"
echo "npm=$(timeout 90 npm ci --fetch-retries=0 >/dev/null 2>&1 && node -p 'require("is-number")(5)')"
echo "registry=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3150/sumdb/sum.golang.org/supported 2>/dev/null)"
echo "images=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3248/v2/ 2>/dev/null)"
echo "github=$(curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://github.com 2>/dev/null)"
echo "route=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3150/github/octocat/Hello-World/raw/master/README 2>/dev/null)"
echo "npmjs=$(curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://registry.npmjs.org 2>/dev/null)"`
	for _, tc := range []struct {
		name, key string
		want      map[string]string
	}{
		{"with the key", "llm_registry = true\n", map[string]string{"goproxy=": "http://emu-goproxy:3150", "npm=": "true", "registry=": "200",
			"images=": "000", "github=": "403", "route=": "403", "npmjs=": "403"}},
		{"without it", "", map[string]string{"goproxy=": "", "npm=": "", "registry=": "000", "images=": "000", "github=": "403", "route=": "000", "npmjs=": "403"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo(t, "go.mod")
			for name, text := range map[string]string{"package.json": `{"name":"t","version":"1.0.0","dependencies":{"is-number":"7.0.0"}}`, "package-lock.json": npmLock} {
				if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, repo, "add", "-A")
			gitIn(t, repo, "commit", "-qm", "a dependency")
			cfg := t.TempDir()
			if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), fmt.Appendf(nil, "[repo.%q]\n%s", repo, tc.key), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("EMU_CONFIG", cfg)
			r := run(t, repo, "run", "--net", "llm", "--timeout", "5m", "shell", "--", "bash", "-c", script)
			if r.rc != 0 {
				t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
			}
			for k, want := range tc.want {
				if got := line(r.out, k); got != want {
					t.Errorf("%s%s, want %q", k, got, want)
				}
			}
			if named := strings.Contains(r.out, "(llm_registry)"); named != (tc.key != "") {
				t.Errorf("the banner names the channel: %v", named)
			}
			if t.Failed() {
				t.Log(r.out)
			}
		})
	}
}

// A dev session reads GitHub through the registry proxy (#442): git clones a public repository by its own address, and
// an archive and a release asset download, while a push to the same address, with a token the session brings, is
// refused by the proxy, and a CONNECT to github.com by the allowlist. Nothing answers on the image route's port.
func TestDevSessionReadsGitHubOnly(t *testing.T) {
	needContainerRoute(t)
	const script = `
cd "$(mktemp -d)"
echo "clone=$(timeout 120 git clone -q https://github.com/octocat/Hello-World.git r >/dev/null 2>&1 && git -C r rev-parse --is-inside-work-tree)"
echo "archive=$(curl -fsS -m 60 $EMU_GITHUB_URL/octocat/Hello-World/archive/refs/heads/master.tar.gz | tar tz | head -1)"
echo "asset=$(curl -fsS -m 60 $EMU_GITHUB_URL/casey/just/releases/download/1.40.0/SHA256SUMS | grep -c just-1.40.0)"
git -C r commit -q --allow-empty -m x
echo "push=$(git -C r -c http.extraHeader='Authorization: Basic eDp4' push origin HEAD:refs/heads/x 2>&1 | grep -o 'dev reads GitHub only' | head -1)"
echo "connect=$(curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://github.com 2>/dev/null)"
echo "images=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3248/v2/ 2>/dev/null)"`
	r := run(t, newRepo(t, "go.mod"), "run", "--net", "dev", "--timeout", "5m", "shell", "--", "bash", "-c", script)
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	for k, want := range map[string]string{"clone=": "true", "archive=": "Hello-World-master/", "push=": "dev reads GitHub only", "connect=": "403", "images=": "000"} {
		if got := line(r.out, k); got != want {
			t.Errorf("%s%s, want %q\n%s", k, got, want, r.out)
		}
	}
	if got := line(r.out, "asset="); got == "" || got == "0" {
		t.Errorf("the release asset did not download: %q\n%s", got, r.out)
	}
}
