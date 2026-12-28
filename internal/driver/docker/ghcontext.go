package docker

import (
	"bytes"
	"context"
	"os"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// ghContextArgs mount the host directory emu run staged GitHub context into read-only at ghctx.SessionDir, outside
// the workspace and HOME volumes: the export and status containers never see it, so it never reaches a commit or an
// import, and the session cannot change the host's copy. EMU_CONTEXT names the directory for the agent and the
// repo's scripts.
func ghContextArgs(dir string) []string {
	if dir == "" {
		return nil
	}
	return []string{"-v", dir + ":" + ghctx.SessionDir + ":ro", "-e", "EMU_CONTEXT=" + ghctx.SessionDir}
}

// outboxScript reads the drafts from the HOME volume mounted at /h.
var outboxScript = wsscript.OutboxScript()

// handoffScript reads the handoff note from the HOME volume mounted at /h.
var handoffScript = wsscript.HandoffScript()

// outboxArgs read slug's HOME volume read-only in a network-less hardened container, as export does.
func outboxArgs(home, image string) []string {
	a := helperArgs()
	return append(a, "-v", home+":/h:ro", image, "bash", "-c", outboxScript)
}

// ReadOutbox returns slug's outbox as a tar of draft files and how many entries it left out (not regular files, or
// too large). It reads the container route's HOME volume only.
func ReadOutbox(ctx context.Context, c *config.Config, slug repo.Slug) ([]byte, int, error) {
	if err := ensureImage(ctx, c); err != nil {
		return nil, 0, err
	}
	home := homeVolume(slug)
	exists, err := dockercli.VolumeExists(ctx, home)
	if err != nil {
		return nil, 0, err
	}
	if !exists {
		return nil, 0, sys.Errorf("no container HOME %s: no container session has run for this workspace", home)
	}
	h := newHelper(ctx, c, outboxArgs(home, c.Image))
	var stderr bytes.Buffer
	h.Cmd.Stderr = &stderr
	out, err := h.Output(outboxLimit)
	if h.TimedOut() {
		return nil, 0, h.Fail("reading the outbox from " + home)
	}
	skipped, ok := wsscript.OutboxSkipped(stderr.String())
	if err != nil || !ok {
		_, _ = os.Stderr.WriteString(sys.Sanitize(stderr.String()))
		return nil, 0, sys.Errorf("reading the outbox from %s failed", home)
	}
	return out, skipped, nil
}

// handoffArgs read slug's HOME volume read-only in a network-less hardened container, as the outbox's do.
func handoffArgs(home, image string) []string {
	a := helperArgs()
	return append(a, "-v", home+":/h:ro", image, "bash", "-c", handoffScript)
}

// ReadHandoff returns the first ghctx.MaxHandoffBytes+1 bytes of slug's handoff note, or nothing when the agent wrote
// none. It reads the container route's HOME volume only.
func ReadHandoff(ctx context.Context, c *config.Config, slug repo.Slug) ([]byte, error) {
	if err := ensureImage(ctx, c); err != nil {
		return nil, err
	}
	home := homeVolume(slug)
	exists, err := dockercli.VolumeExists(ctx, home)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sys.Errorf("no container HOME %s: no container session has run for this workspace", home)
	}
	h := newHelper(ctx, c, handoffArgs(home, c.Image))
	var stderr bytes.Buffer
	h.Cmd.Stderr = &stderr
	out, err := h.Output(handoffLimit)
	if h.TimedOut() {
		return nil, h.Fail("reading the handoff note from " + home)
	}
	if err != nil {
		_, _ = os.Stderr.WriteString(sys.Sanitize(stderr.String()))
		return nil, sys.Errorf("reading the handoff note from %s failed", home)
	}
	return out, nil
}

// homeHoldsScript prints a line when $1 is a regular file and no link.
const homeHoldsScript = `if [ -f "$1" ] && [ ! -L "$1" ]; then echo held; fi`

// homeHoldsArgs look for the HOME-relative rel in a HOME volume, mounted read-only in a network-less hardened
// container.
func homeHoldsArgs(home, image, rel string) []string {
	return append(helperArgs(), "-v", home+":/h:ro", image, "bash", "-c", homeHoldsScript, "emu", "/h/"+rel)
}

// HomeHolds reports whether slug's HOME volume holds a regular file at the HOME-relative path rel. It reads no content.
func HomeHolds(ctx context.Context, c *config.Config, slug repo.Slug, rel string) (bool, error) {
	home := homeVolume(slug)
	exists, err := dockercli.VolumeExists(ctx, home)
	if err != nil || !exists {
		return false, err
	}
	h := newHelper(ctx, c, homeHoldsArgs(home, c.Image, rel))
	out, err := h.Output(1 << 10)
	if err != nil {
		return false, h.Fail("looking for ~/" + rel + " in " + home)
	}
	return len(out) > 0, nil
}
