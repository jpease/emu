package docker

import (
	"context"
	"os"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// homeWatchArgs is the `docker run` that lists the watched tool-config files in slug's HOME volume, mounted
// read-only in a network-less, hardened helper.
func homeWatchArgs(image string, slug repo.Slug) []string {
	a := append(helperArgs(), "-v", homeVolume(slug)+":/home/agent:ro", "-e", "HOME=/tmp", image,
		"bash", "-c", wsscript.HomeWatchScript, "emu", "/home/agent")
	return append(a, homewatch.Watched...)
}

// watchHome names the watched files in slug's HOME that changed since the last session start, other than those
// home_seed placed, and records what HOME holds now. It only informs: a failure is a warning.
func watchHome(c *config.Config, ctx context.Context, slug repo.Slug) {
	h := newHelper(ctx, homeWatchArgs(c.Image, slug))
	out, err := h.Output(homeManifestLimit)
	if err != nil {
		// A session can cause this: long names overrun the output limit, a huge tree the time limit.
		homewatch.Unchecked(os.Stderr, h.Fail("listing HOME's tool config"))
		return
	}
	seeded, err := homeseed.ReadRecord(homeSeedRecord(c, slug))
	if err == nil {
		err = homewatch.Report(os.Stderr, workspace.HomeManifestPath(c, slug), string(workspace.KindContainer), homewatch.Parse(string(out)), seeded)
	}
	if err != nil {
		sys.Warn("HOME manifest: %v", err)
	}
}
