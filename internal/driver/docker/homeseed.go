package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// homeSeedRecord is the host's list of the paths the last home_seed refresh placed in slug's HOME volume, one per
// line. The host keeps it, not the volume, so which paths a refresh deletes is never read from agent-written data.
func homeSeedRecord(c *config.Config, slug repo.Slug) string {
	return filepath.Join(c.StateDir, "home-seed", slug.String())
}

// homeSeedArgs is the `docker run` that applies a staged refresh (in) to slug's HOME volume: network-less, hardened,
// as the agent user, with the HOME volume at the path sessions mount it.
func homeSeedArgs(image, in string, slug repo.Slug) []string {
	a := helperArgs()
	return append(a, "-v", in+":/in:ro", "-v", homeVolume(slug)+":/home/agent", "-e", "HOME=/tmp", image,
		"bash", "-c", wsscript.HomeSeedScript, "emu", "/home/agent")
}

// refreshHomeSeed replaces the copies the last refresh placed in slug's HOME volume with s's and records what it
// placed. With nothing to seed and no record it does nothing, so such sessions start no extra container.
func refreshHomeSeed(c *config.Config, ctx context.Context, slug repo.Slug, s homeseed.Seed) error {
	file := homeSeedRecord(c, slug)
	prev, err := homeseed.ReadRecord(file)
	if err != nil {
		return err
	}
	if s.Empty() && len(prev) == 0 {
		return nil
	}
	dir, err := c.MkTemp(config.TempHomeSeed, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := s.Stage(dir, prev); err != nil {
		return err
	}
	h := newHelper(ctx, c, homeSeedArgs(c.Image, dir, slug))
	out, runErr := h.Output(homeSeedLimit)
	if err := homeseed.WriteRecord(file, homeseed.Record(s.Files(), string(out), prev, runErr == nil)); err != nil {
		return err
	}
	if runErr != nil {
		return h.Fail("home_seed copy")
	}
	if err := checkPlaced(s.Files(), string(out)); err != nil {
		return err
	}
	if !s.Empty() {
		sys.Info("seeding HOME from home_seed: %s", s)
	}
	return nil
}

// checkPlaced refuses the session start when the refresh did not report placing every path it was sent.
func checkPlaced(files []string, out string) error {
	if miss := homeseed.Unplaced(files, out); len(miss) > 0 {
		return sys.Errorf("home_seed: could not place ~/%s in HOME; remove it there or from home_seed", strings.Join(miss, ", ~/"))
	}
	return nil
}
