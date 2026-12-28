package emu

import (
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/workspace"
)

// stageGuide writes the session guide for route kind (emu's own text on the sandbox's limits, the import handoff and
// the outbox) into dir, the session's context directory, making a directory of its own when the run staged none. It
// returns the directory and the cleanup of a directory it made. Every session gets it, so $EMU_CONTEXT is always set.
func stageGuide(c *config.Config, kind workspace.Kind, dir string) (string, func(), error) {
	text := guide.Linux
	if kind == workspace.KindMacOS {
		text = guide.MacOS
	}
	cleanup := func() {}
	if dir == "" {
		var err error
		if dir, err = c.MkTemp(config.TempGhctx, 0o755); err != nil {
			return "", nil, err
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	}
	if err := os.WriteFile(filepath.Join(dir, guide.File), []byte(text), 0o644); err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}
