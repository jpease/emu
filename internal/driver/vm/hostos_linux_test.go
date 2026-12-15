package vm

import (
	"context"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func TestDoctorRefusesFirstOnLinux(t *testing.T) {
	for _, plat := range []*platform{&macOS, &linux} {
		err := (&Driver{plat: plat}).Doctor(context.Background(), repo.Path{}, 0*sys.GiB)
		if err == nil || !strings.Contains(err.Error(), "needs a macOS host") {
			t.Errorf("Doctor on linux (%s): %v", plat.kind, err)
		}
	}
}
