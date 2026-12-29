package docker

import (
	"context"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// cleanContainer deletes b's build output from a repo's container workspace and, with caches, its languages' dependency
// caches from its HOME volume. The Idle proof says no session or other command is using the workspace.
func cleanContainer(c *config.Config, idle workspace.Idle, b repo.Build, caches bool) error {
	args := helperArgs()
	mounted := 0
	for _, m := range [...][2]string{{workspaceVolume(idle.Slug), "/work"}, {homeVolume(idle.Slug), "/home/agent"}} {
		exists, err := dockercli.VolumeExists(context.Background(), m[0])
		if err != nil {
			return err
		}
		if exists {
			args = append(args, "-v", m[0]+":"+m[1])
			mounted++
		}
	}
	if mounted == 0 {
		return nil
	}
	if err := ensureImage(context.Background(), c); err != nil {
		return err
	}
	args = append(args, c.Image, "bash", "-c", wsscript.CleanScript, "emu")
	return runHelper(context.Background(), c, "clean", append(args, b.CleanArgs(caches)...))
}
