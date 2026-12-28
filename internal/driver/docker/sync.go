package docker

import (
	"context"
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// syncVolume fetches src into the workspace's clone and, with reset (a commit src holds; "" for none), resets the
// clone's checked-out branch to it (wsscript.SyncScript); driver.ErrNoClone when there is no seeded clone.
func syncVolume(c *config.Config, ctx context.Context, repo string, src repopkg.SeedSource, reset string, idle workspace.Idle) error {
	ws := workspaceVolume(idle.Slug)
	exists, err := dockercli.VolumeExists(context.Background(), ws)
	if err != nil {
		return err
	}
	if !exists {
		return driver.ErrNoClone
	}
	if err := ensureImage(ctx, c); err != nil {
		return err
	}
	seeded, err := workspaceSeeded(c, ctx, ws)
	if err != nil {
		return err
	}
	if !seeded {
		return driver.ErrNoClone
	}
	dir, err := c.MkTemp(config.TempSync, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	bundle := filepath.Join(dir, "sync.bundle")
	if err := repopkg.MakeBundle(ctx, repo, src, bundle); err != nil {
		return err
	}
	if err := os.Chmod(bundle, 0o644); err != nil {
		return err
	}
	repopkg.NoteSubmodules(ctx, repo, src, true)
	lfs := repopkg.StageLFS(ctx, repo, src, filepath.Join(dir, "lfs.tar"), ws)
	dargs := helperArgs()
	dargs = append(dargs, "-v", dir+":/in:ro", "-v", ws+":/work", "-e", "HOME=/tmp", "-e", "REFSPEC="+src.Refspec(),
		"-e", "BASE_REFSPEC="+src.BaseRefspec(), "-e", "RESET="+reset)
	dargs = append(dargs, lfsTarArgs(lfs)...)
	dargs = append(dargs, c.Image, "bash", "-c", wsscript.SyncScript)
	if err := adoptSync(ctx, c, idle.Slug, func() error { return runHelper(ctx, c, "sync", dargs) }); err != nil {
		return err
	}
	sys.Info("%s", driver.SyncedMessage(src, reset))
	return nil
}
