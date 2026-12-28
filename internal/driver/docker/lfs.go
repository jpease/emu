package docker

import (
	"context"
	"io"
	"strings"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// lfsTar is where a seed's or sync's tar of Git LFS objects (repo.StageLFS) sits in its /in mount.
const lfsTar = "/in/lfs.tar"

// lfsTarArgs are the docker run arguments that point the workspace script at the staged LFS objects
// (wsscript.LFSApply); none when none were staged.
func lfsTarArgs(staged bool) []string {
	if !staged {
		return nil
	}
	return []string{"-e", "LFS_TAR=" + lfsTar}
}

// lfsExportArgs runs wsscript.LFSExportScript on workspace volume ws, mounted read-only, with the oids on stdin.
func lfsExportArgs(ws, image string) []string {
	args := helperArgs("-i")
	return append(args, "-v", ws+":/work:ro", image, "bash", "-c", wsscript.LFSExportScript)
}

// ExportLFS streams to w, from a network-less helper container, a tar of the Git LFS objects named by oids that the
// workspace's clone holds (D-185). emu import checks every entry against its pointer; nothing here is trusted.
// driver.ErrNoClone when the workspace volume is gone.
func (d Driver) ExportLFS(ctx context.Context, slug repo.Slug, oids []string, w io.Writer) error {
	ws := workspaceVolume(slug)
	exists, err := dockercli.VolumeExists(ctx, ws)
	if err != nil {
		return err
	}
	if !exists {
		return driver.ErrNoClone
	}
	h := newHelper(ctx, d.Config, lfsExportArgs(ws, d.Config.Image))
	h.Cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	h.Cmd.Stdout = w
	if h.Run() != nil {
		return h.Fail("Git LFS export")
	}
	return nil
}
