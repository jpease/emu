package emu

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
)

// Import and review take accepted paths and acknowledged findings from the host's policy file only: a policy file the
// repo carries (the agent can commit one) names nothing.
func TestAcceptanceComesFromTheHostPolicyOnly(t *testing.T) {
	root := hostRepo(t, "README.md")
	entry := strings.Repeat("a", 40) + ":testdata/x.pem:private-key:1"
	ack := fmt.Sprintf("acknowledged_secrets = [%q]\n", entry)
	repoSide := fmt.Sprintf("[repo.%q]\naccept_risky_paths = [\".husky\", \".mcp.json\"]\n%s", root.String(), ack)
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
	if a := acceptanceOf(p, root.String()); a.Paths != nil || a.Context != nil || a.Acknowledged != nil || a.Accept != (importer.Overrides{}) {
		t.Errorf("acceptance with no host policy = %+v, want nothing accepted", a)
	}

	c := policyFor(t, root, "accept_risky_paths = [\"AGENTS.md\", \".raven/\"]\ncontext = [\"./.claude\"]\n"+ack)
	if p, err = policy.LoadPolicy(c.ConfigDir); err != nil {
		t.Fatal(err)
	}
	a := acceptanceOf(p, root.String())
	if !slices.Equal(a.Paths, []string{"AGENTS.md", ".raven"}) || !slices.Equal(a.Context, []string{".claude"}) ||
		!slices.Equal(a.Acknowledged, []string{entry}) {
		t.Errorf("acceptance from the host policy = %+v", a)
	}
}
