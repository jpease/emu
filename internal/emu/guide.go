package emu

import (
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/guide"
)

// stageGuide writes the session guide (emu's own text on the sandbox's limits, the import handoff and the outbox)
// into dir, the session's context directory, making a directory of its own when the run staged none. It returns the
// directory and the cleanup of a directory it made. Every session gets it, so $EMU_CONTEXT is always set.
func stageGuide(c *config.Config, dir string) (string, func(), error) {
	cleanup := func() {}
	if dir == "" {
		var err error
		if dir, err = c.MkTemp(config.TempGhctx, 0o755); err != nil {
			return "", nil, err
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	}
	if err := os.WriteFile(filepath.Join(dir, guide.File), []byte(guide.Text), 0o644); err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}
