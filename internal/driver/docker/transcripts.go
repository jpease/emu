package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/wsscript"
)

// transcriptsArgs read the transcripts in the HOME volume home, read-only, in a network-less hardened container.
func transcriptsArgs(home, image string) []string {
	a := append(helperArgs(), "-v", home+":/h:ro", image, "bash", "-c", wsscript.TranscriptsScript, "emu")
	return append(a, transcripts.Paths()...)
}

// archiveTranscripts takes the snapshot of the session marked on slug's workspace (transcripts.SetPending) and drops
// the mark; without a mark it does nothing. It runs when the session has ended, and, for one whose emu run was
// killed, before the next seed, export or deletion of the workspace. It never fails its caller: what goes wrong is a
// warning, and the mark stays for the next try unless the archive is full.
func archiveTranscripts(ctx context.Context, c *config.Config, slug repo.Slug) {
	src, ok, err := transcripts.Pending(c, slug)
	if err == nil && !ok {
		return
	}
	if err == nil {
		var exists bool
		// A failed listing is assigned to err, so that the mark stays.
		if exists, err = dockercli.VolumeExists(ctx, homeVolume(slug)); exists {
			err = snapshotHome(ctx, c, src, homeVolume(slug))
		}
	}
	if err == nil || errors.As(err, &transcripts.FullError{}) {
		err = errors.Join(err, transcripts.ClearPending(c, slug))
	}
	if err != nil {
		transcripts.Report(os.Stderr, transcripts.Snapshot{}, err)
	}
}

// snapshotHome archives the transcripts of src from the HOME volume home, as the helper's tar streams them.
func snapshotHome(ctx context.Context, c *config.Config, src transcripts.Source, home string) error {
	if err := ensureImage(ctx, c); err != nil {
		return err
	}
	free, err := sys.VolumeFree(c.StateDir)
	if err != nil {
		return err
	}
	h := newHelper(ctx, transcriptsArgs(home, c.Image))
	pr, pw := io.Pipe()
	h.Cmd.Stdout = pw
	done := make(chan error, 1)
	go func() {
		err := h.Run()
		if err != nil {
			err = h.Fail("reading the transcripts from " + home)
		}
		_ = pw.CloseWithError(err)
		done <- err
	}()
	snap, err := transcripts.Save(c, src, transcripts.LimitsFor(free), time.Now(), pr)
	_, _ = io.Copy(io.Discard, pr) // the helper must not block on a stream nobody reads
	readErr := <-done
	if err != nil {
		return err
	}
	transcripts.Report(os.Stderr, snap, nil)
	if snap.Stopped != "" {
		return nil // Report named the break; what follows it is lost either way
	}
	if readErr != nil {
		return sys.Errorf("%v; only what could be read was archived", readErr)
	}
	return nil
}

// markTranscripts marks the session about to start as one whose transcripts are to be archived.
func markTranscripts(c *config.Config, src transcripts.Source) {
	if err := transcripts.SetPending(c, src); err != nil {
		fmt.Fprintf(os.Stderr, "warning: this session's transcripts will not be archived: %v\n", err)
	}
}
