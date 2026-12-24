package clipin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The other tests stand a fake in for lockScript. This one runs it under the host's node and npm, against a local
// registry, so npm's own refusal of the script's environment or flags shows.
func TestLockScriptRunsUnderRealNPM(t *testing.T) {
	// node's own path, not a version manager's shim: the script gives npm a temporary HOME, where a shim finds nothing.
	out, err := exec.Command("node", "-p", "process.execPath").Output()
	if err != nil {
		t.Skipf("no node on this host: %v", err)
	}
	node := strings.TrimSpace(string(out))

	const published = "2026-01-02T00:00:00.000Z"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name": "emu-pinned", "dist-tags": map[string]string{"latest": "1.0.0"},
			"time": map[string]string{"1.0.0": published},
			"versions": map[string]any{"1.0.0": map[string]any{"name": "emu-pinned", "version": "1.0.0",
				"dist": map[string]string{"tarball": "http://" + r.Host + "/emu-pinned/-/emu-pinned-1.0.0.tgz",
					"integrity": "sha512-AA=="}}},
		})
	}))
	defer srv.Close()

	in, err := json.Marshal(genRequest{
		Package:  `{"name":"clis","version":"1.0.0","dependencies":{"emu-pinned":"1.0.0"}}`,
		Lock:     `{"name":"clis","version":"1.0.0","lockfileVersion":3,"packages":{"":{"name":"clis","version":"1.0.0"}}}`,
		Registry: srv.URL + "/",
		Cutoff:   map[string]string{"emu-pinned": "1.0.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", lockScript)
	cmd.Env = []string{"PATH=" + filepath.Dir(node) + string(os.PathListSeparator) + "/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the script failed: %v\n%s", err, stderr.String())
	}
	var r genResult
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		t.Fatalf("answer %q: %v", stdout.String(), err)
	}
	if r.Error != "" || r.Published["emu-pinned"] != published || !strings.Contains(r.Lock, `"node_modules/emu-pinned"`) {
		t.Fatalf("answer %+v\n%s", r, stderr.String())
	}
}
