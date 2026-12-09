package emu

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
)

func TestPlatformConfirmerRefusesOnLinux(t *testing.T) {
	ok, err := platformConfirmer(&config.Config{}).ConfirmLanding(importer.Confirmation{})
	if err == nil || !strings.Contains(err.Error(), "needs emu-confirm") || len(ok.Commits) != 0 {
		t.Errorf("confirmed %+v, %v", ok, err)
	}
}
