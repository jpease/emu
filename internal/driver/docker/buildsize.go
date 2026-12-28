package docker

import (
	"context"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// buildSizeContainer measures b's build output and caches in a repo's container workspace. A workspace that
// does not exist yet has none.
func buildSizeContainer(ctx context.Context, c *config.Config, slug repo.Slug, b repo.Build) (sys.Size, error) {
	args := helperArgs()
	mounted := 0
	for _, m := range [...][2]string{{workspaceVolume(slug), "/work"}, {homeVolume(slug), "/home/agent"}} {
		exists, err := dockercli.VolumeExists(ctx, m[0])
		if err != nil {
			return 0, err
		}
		if exists {
			args = append(args, "-v", m[0]+":"+m[1])
			mounted++
		}
	}
	if mounted == 0 {
		return 0, nil
	}
	args = append(args, c.Image, "bash", "-c", wsscript.SizeScript, "emu")
	h := newHelper(ctx, c, append(args, b.CleanArgs(true)...))
	out, err := h.Output(buildSizeLimit)
	if err != nil {
		if h.TimedOut() {
			return 0, h.Fail("size")
		}
		return 0, err
	}
	return driver.ParseKiB(string(out))
}
