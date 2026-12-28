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
// GitHub and the proxy's image route still refuse it. Without the key it reaches neither the registry proxy nor
// GitHub.
func TestLLMRegistryOpensTheRegistriesAlone(t *testing.T) {
	needContainerRoute(t)
	const script = `
echo "goproxy=$GOPROXY"
echo "npm=$(timeout 90 npm ci --fetch-retries=0 >/dev/null 2>&1 && node -p 'require("is-number")(5)')"
echo "registry=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3150/sumdb/sum.golang.org/supported 2>/dev/null)"
echo "images=$(curl -sS --noproxy '*' -m 10 -o /dev/null -w '%{http_code}' http://emu-goproxy:3248/v2/ 2>/dev/null)"
echo "github=$(curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://github.com 2>/dev/null)"
echo "npmjs=$(curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://registry.npmjs.org 2>/dev/null)"`
	for _, tc := range []struct {
		name, key string
		want      map[string]string
	}{
		{"with the key", "llm_registry = true\n", map[string]string{"goproxy=": "http://emu-goproxy:3150", "npm=": "true", "registry=": "200",
			"images=": "403", "github=": "403", "npmjs=": "403"}},
		{"without it", "", map[string]string{"goproxy=": "", "npm=": "", "registry=": "000", "images=": "000", "github=": "403", "npmjs=": "403"}},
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
