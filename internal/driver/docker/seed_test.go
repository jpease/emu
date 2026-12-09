package docker

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

func TestSeededFromStatus(t *testing.T) {
	for _, tc := range []struct {
		code    int
		seeded  bool
		wantErr bool
	}{
		{0, true, false},
		{1, false, false},
		{125, false, true},
		{127, false, true},
		{143, false, true},
	} {
		got, err := seededFromStatus(tc.code)
		if got != tc.seeded || (err != nil) != tc.wantErr {
			t.Errorf("seededFromStatus(%d) = %v, %v", tc.code, got, err)
		}
	}
}

func TestVolumeIdentityError(t *testing.T) {
	slug := repo.SlugFor("/w/app")
	labelled := map[string]string{"emu.repo": "/w/app", rootsLabel: "aaa"}
	if err := volumeIdentityError(slug, labelled, "aaa"); err != nil {
		t.Errorf("same repo refused: %v", err)
	}
	err := volumeIdentityError(slug, labelled, "bbb")
	if err == nil || !strings.Contains(err.Error(), "was seeded from /w/app") || !strings.Contains(err.Error(), "emu rm "+slug.String()) {
		t.Errorf("another repo at the same path: %v", err)
	}
	// A volume made before the label existed is trusted; the host record adopts it.
	if err := volumeIdentityError(slug, map[string]string{"emu.repo": "/w/app"}, "bbb"); err != nil {
		t.Errorf("legacy volume refused: %v", err)
	}
}
