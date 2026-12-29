package docker

import (
	"slices"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// The step that skips Claude Code's welcome screens runs in a helper of its own, which has the repo's HOME and no
// network.
func TestClaudeWelcomeArgs(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	a := claudeWelcomeArgs("img", slug)
	for _, want := range [][]string{{"--network", "none"}, {"-v", homeVolume(slug) + ":/home/agent"},
		{"img", "bash", "-c", wsscript.ClaudeWelcomeScript, "emu", "/home/agent"}} {
		if !containsRun(a, want) {
			t.Errorf("%q lacks %q", a, want)
		}
	}
	if slices.Contains(a, workspaceVolume(slug)+":/work") {
		t.Errorf("%q mounts the workspace", a)
	}
}
