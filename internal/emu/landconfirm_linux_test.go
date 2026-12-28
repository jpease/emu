package emu

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
)

// A push is refused without a command: a local merge is not what was asked.
func TestPlatformConfirmerRefusesAPushOnLinux(t *testing.T) {
	ok, err := platformConfirmer(&config.Config{}).ConfirmLanding(importer.Confirmation{Target: importer.TargetPush})
	if err == nil || !strings.Contains(err.Error(), "needs emu-confirm") || strings.Contains(err.Error(), "try:") || len(ok.Commits) != 0 {
		t.Errorf("confirmed %+v, %v", ok, err)
	}
}

// emu land --import on a Linux host imports, prints the diff and ends in the refusal that names the merge command,
// with the host's branch as it was.
func TestImportAndLandEndsWithTheMergeCommandOnLinux(t *testing.T) {
	r := newImportLandRepo(t, "new.txt")
	out, err := r.run(t)
	if err == nil || !strings.Contains(err.Error(), "needs emu-confirm") || !strings.HasSuffix(err.Error(), " merge "+r.tip) {
		t.Errorf("err = %v; want the refusal ending in the merge command", err)
	}
	if !strings.Contains(out, "+new.txt") || r.imported(t) != r.tip || gitT(t, r.host, "rev-parse", "HEAD") != r.head {
		t.Errorf("refs %q, stdout:\n%s", r.imported(t), out)
	}
}
