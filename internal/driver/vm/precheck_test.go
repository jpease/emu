package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// The guest gets the helper executable and its policy read-only, installed by root outside the agent's home and the
// clone (#281).
func TestPrecheckTar(t *testing.T) {
	helper := filepath.Join(t.TempDir(), "emu-precheck-darwin-arm64")
	if err := os.WriteFile(helper, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := precheckTar(&driver.Precheck{Helper: helper, Policy: []byte(`{"host_head":""}`)})
	if err != nil {
		t.Fatal(err)
	}
	files, modes := tarFiles(t, b)
	if files[driver.PrecheckExe] != "binary" || modes[driver.PrecheckExe] != 0o555 ||
		files[driver.PrecheckPolicyFile] != `{"host_head":""}` || modes[driver.PrecheckPolicyFile] != 0o444 || len(files) != 2 {
		t.Errorf("tar files %q modes %v", files, modes)
	}
	for _, dir := range []string{macLayout.home, macLayout.work, macLayout.repo, macLayout.emu} {
		if strings.HasPrefix(macLayout.precheck, dir+"/") {
			t.Errorf("%s lies in %s", macLayout.precheck, dir)
		}
	}
}
