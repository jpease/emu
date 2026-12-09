package emu

import (
	"os"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/siblings"
)

// checkHomeSeed checks the policy's home_seed against the host (homeseed.Check) before anything is copied. emu's own
// config (the env file of provider keys), state and temp directories are never seeded, wherever they are.
func checkHomeSeed(c *config.Config, entries []homeseed.Entry) (homeseed.Seed, error) {
	if len(entries) == 0 {
		return homeseed.Seed{}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return homeseed.Seed{}, err
	}
	return homeseed.Check(home, []string{c.ConfigDir, c.StateDir, c.TmpDir}, entries)
}

// checkSiblings checks the policy's siblings against the host (siblings.Check) before anything is copied. emu's own
// config, state and temp directories are never copied, wherever they are.
func checkSiblings(c *config.Config, root string, rels []string) (siblings.Plan, error) {
	if len(rels) == 0 {
		return siblings.Plan{}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return siblings.Plan{}, err
	}
	return siblings.Check(root, home, []string{c.ConfigDir, c.StateDir, c.TmpDir}, rels)
}
