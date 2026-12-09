package driver

import (
	"runtime/debug"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
)

// A helper is this emu binary's only when just build passed it this binary's SHA-256 as main.emu.
func TestPrecheckBuiltFor(t *testing.T) {
	sum := "4f2a"
	for _, c := range []struct {
		ldflags string
		want    bool
	}{
		{"-X main.emu=4f2a", true},
		{"-s -X main.emu=4f2a -w", true},
		{"-X main.emu=4f2ab", false},
		{"-X main.assets=4f2a", false},
		{"", false},
	} {
		bi := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "-ldflags", Value: c.ldflags}}}
		if got := builtFor(bi, sum); got != c.want {
			t.Errorf("builtFor(%q) = %v, want %v", c.ldflags, got, c.want)
		}
	}
	if builtFor(&debug.BuildInfo{}, sum) {
		t.Error("a helper built without -ldflags passes")
	}
}

// Without a helper beside emu the session runs without the pre-check.
func TestPrecheckForMissingHelper(t *testing.T) {
	c := &config.Config{ExeDir: t.TempDir()}
	if pc := PrecheckFor(c, &importer.PrecheckPolicy{}, "linux-arm64"); pc != nil {
		t.Errorf("PrecheckFor without a helper = %+v", pc)
	}
	if pc := PrecheckFor(c, nil, "linux-arm64"); pc != nil {
		t.Errorf("PrecheckFor without a policy = %+v", pc)
	}
}
