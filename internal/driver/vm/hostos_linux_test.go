package vm

import (
	"context"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestDoctorRefusesFirstOnLinux(t *testing.T) {
	err := (&Driver{}).Doctor(context.Background(), repo.Path{}, 0*sys.GiB)
	if err == nil || !strings.Contains(err.Error(), "needs a macOS host") {
		t.Errorf("Doctor on linux: %v", err)
	}
}
