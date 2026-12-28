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
