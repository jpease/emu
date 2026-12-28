package docker

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// containerExport writes job's bundle from the workspace volume, streamed over the container's stdout and cut off at job.Limit;
// driver.ErrNoClone when there is no clone, so import goes on to the next backend.
func containerExport(c *config.Config, job importer.ExportJob) error {
	ws := workspaceVolume(job.Slug)
	exists, err := dockercli.VolumeExists(context.Background(), ws)
	if err != nil {
		return err
	}
	if !exists {
		return driver.ErrNoClone
	}
	if err := ensureImage(context.Background(), c); err != nil {
		return err
	}
	archiveTranscripts(context.Background(), c, job.Slug) // a killed session's; no mark, no work
	sys.Info("exporting from %s (no network)", ws)
	h := newHelper(context.Background(), c, dockerArgs(job, ws, c.Image))
	h.Cmd.Stdin = strings.NewReader(strings.Join(job.Haves, "\n") + "\n")
	return streamBundle(job, c.TmpDir, func(stdout io.Writer) error {
		h.Cmd.Stdout = stdout
		if h.Run() != nil {
			return h.Fail("export")
		}
		return nil
	})
}

// streamBundle creates job.Bundle() (never over an existing file) and calls run with a writer onto it that fails
// at job.Limit: the host writes what the container sends, so a container cannot write more than the limit to the
// owner's disk. A stream over the limit is job.TooBig, whatever run reported.
func streamBundle(job importer.ExportJob, tmpDir string, run func(stdout io.Writer) error) error {
	out, err := os.OpenFile(job.Bundle(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	w := &sys.CappedWriter{W: out, Left: job.Limit}
	runErr := run(w)
	if err := out.Close(); err != nil {
		return err
	}
	if w.Over {
		return job.TooBig(tmpDir)
	}
	return runErr
}
