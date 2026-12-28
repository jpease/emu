//go:build integration

package docker

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
)

// nativeAddon is a package with a binding.gyp and no prebuilt binary: npm install compiles it with npm's node-gyp.
var nativeAddon = map[string]string{
	"package.json": `{"name":"addon","version":"1.0.0"}`,
	"binding.gyp":  `{"targets":[{"target_name":"addon","sources":["addon.c"]}]}`,
	".gitignore":   "build/\n",
	"addon.c": `#include <node_api.h>
static napi_value Answer(napi_env env, napi_callback_info info) {
  napi_value v;
  napi_create_int32(env, 42, &v);
  return v;
}
static napi_value Init(napi_env env, napi_value exports) {
  napi_value fn;
  napi_create_function(env, "answer", NAPI_AUTO_LENGTH, Answer, NULL, &fn);
  napi_set_named_property(env, exports, "answer", fn);
  return exports;
}
NAPI_MODULE(NODE_GYP_MODULE_NAME, Init)
`,
}

// buildAddon compiles nativeAddon in the current directory and exits 0 only when node loads the result. It holds no
// single quote, so it fits a TOML literal string.
const buildAddon = `timeout 180 npm install --no-package-lock --no-audit --no-fund --foreground-scripts && ` +
	`node -e "process.exit(require(\"./build/Release/addon.node\").answer() === 42 ? 0 : 1)"`

// nodedirName is the variable that points node-gyp at the image's headers. pnpm drops the variables that start with a
// lower-case npm_ before it runs a build, and node-gyp reads this one in any case.
const nodedirName = "NPM_PACKAGE_CONFIG_NODE_GYP_NODEDIR"

// quietNPM exits non-zero when npm writes a warning, such as one for a variable it does not know. npm --version does not
// check the variables, so it also runs npm prefix, which does. It holds no single quote.
const quietNPM = `[ -z "$(npm --version 2>&1 >/dev/null; npm prefix 2>&1 >/dev/null)" ]`

// The image holds the headers of its node, and a native addon compiles against them with no network, also without the
// variables pnpm drops. npm warns about none of the image's variables. The control run takes the headers and their
// variable away: node-gyp then has to download them, and the build fails.
func TestImageCompilesANativeAddonOffline(t *testing.T) {
	needDocker(t)
	image := config.EnvOr("EMU_IMAGE", "emu:latest")
	var files strings.Builder
	for name, text := range nativeAddon {
		fmt.Fprintf(&files, "cat > %s <<'EMU_EOF'\n%s\nEMU_EOF\n", name, text)
	}
	const setup = "set -eu\nexport HOME=/tmp/home\nmkdir -p $HOME /tmp/addon\ncd /tmp/addon\n"
	args := append([]string{"run", "--rm", "--network", "none", "--entrypoint", "bash"}, HardenArgs()...)
	out, err := exec.Command("docker", append(args, image, "-c",
		setup+files.String()+"[ -f /usr/local/include/node/node_api.h ]\n"+quietNPM+"\nunset $(compgen -v npm_ || true)\n"+buildAddon)...).CombinedOutput()
	if err != nil {
		t.Errorf("the addon does not build in the image: %v\n%s", err, out)
	}
	out, err = exec.Command("docker", "run", "--rm", "--network", "none", "--user", "0", "--entrypoint", "bash", image, "-c",
		setup+files.String()+"rm -r /usr/local/include/node\nunset "+nodedirName+"\n"+buildAddon).CombinedOutput()
	if err == nil {
		t.Errorf("the addon builds without the headers, so this test shows nothing:\n%s", out)
	}
	t.Logf("without the headers:\n%s", out)
}

// The same build passes in a dev session, and as the repo's verify command in the import gate, whose only network is
// emu's registry proxy.
func TestNativeAddonBuildsInASessionAndAtImport(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "README")
	for name, text := range nativeAddon {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-qm", "a native addon")
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), fmt.Appendf(nil, "[repo.%q]\nverify = '%s'\n", repo, buildAddon), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)
	r := run(t, repo, "run", "--net", "dev", "--timeout", "8m", "shell", "--", "bash", "-c",
		"set -e; "+quietNPM+"; "+buildAddon+"; echo note > note.txt; git add note.txt; git commit -qm note")
	if r.rc != 0 {
		t.Fatalf("the addon does not build in a dev session (%d)\n%s", r.rc, r.out)
	}
	if imp := run(t, repo, "import"); imp.rc != 0 {
		t.Fatalf("import failed (%d)\n%s", imp.rc, imp.out)
	}
	js := run(t, repo, "review", "--json")
	var doc importer.ReviewDoc
	if err := json.Unmarshal([]byte(js.out), &doc); err != nil || len(doc.Branches) != 1 {
		t.Fatalf("review --json: %v\n%s", err, js.out)
	}
	if v := doc.Branches[0].Verify; v.State != "passed" {
		t.Errorf("the addon does not build in the import gate: %+v", v)
	}
}
