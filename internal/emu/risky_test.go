package emu

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
)

// Import and review take accepted paths from the host's policy file only: a policy file the repo carries (the agent
// can commit one) names nothing.
func TestAcceptanceComesFromTheHostPolicyOnly(t *testing.T) {
	root := hostRepo(t, "README.md")
	repoSide := fmt.Sprintf("[repo.%q]\naccept_risky_paths = [\".husky\", \".mcp.json\"]\n", root.String())
	for _, name := range []string{policy.PolicyFile, filepath.Join(".emu", policy.PolicyFile), filepath.Join(".config", "emu", policy.PolicyFile)} {
		writeAll(t, root.String(), name)
		if err := os.WriteFile(filepath.Join(root.String(), name), []byte(repoSide), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root.String())
	empty := &config.Config{ConfigDir: t.TempDir()}
	p, err := policy.LoadPolicy(empty.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if a := acceptanceOf(p, root.String(), false); a.Paths != nil || a.Context != nil || a.All {
		t.Errorf("acceptance with no host policy = %+v, want nothing accepted", a)
	}

	c := policyFor(t, root, "accept_risky_paths = [\"AGENTS.md\", \".raven/\"]\ncontext = [\"./.claude\"]")
	if p, err = policy.LoadPolicy(c.ConfigDir); err != nil {
		t.Fatal(err)
	}
	a := acceptanceOf(p, root.String(), true)
	if !a.All || !slices.Equal(a.Paths, []string{"AGENTS.md", ".raven"}) || !slices.Equal(a.Context, []string{".claude"}) {
		t.Errorf("acceptance from the host policy = %+v", a)
	}
}
