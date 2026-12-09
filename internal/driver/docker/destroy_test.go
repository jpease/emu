package docker

import (
	"slices"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
)

// clean --home removes the HOME volume and nothing else; rm removes the workspace too.
func TestStateVolumesByScope(t *testing.T) {
	slug := repo.SlugFor("/r/a")
	if got, want := stateVolumes(slug, driver.ScopeHome), []string{homeVolume(slug)}; !slices.Equal(got, want) {
		t.Errorf("ScopeHome removes %q, want %q", got, want)
	}
	if got, want := stateVolumes(slug, driver.ScopeAll), []string{workspaceVolume(slug), homeVolume(slug)}; !slices.Equal(got, want) {
		t.Errorf("ScopeAll removes %q, want %q", got, want)
	}
}
