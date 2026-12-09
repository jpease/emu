package docker

import (
	"context"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
)

// contextRecord is the host's list of the context paths the last refresh copied into slug's clone, one per line.
// The host keeps it, not the clone, so which paths a refresh deletes is never read from agent-written data.
func contextRecord(c *config.Config, slug repo.Slug) string {
	return filepath.Join(c.StateDir, "context", slug.String())
}

// readContextRecord is the recorded list; none when there is no record.
func readContextRecord(c *config.Config, slug repo.Slug) ([]string, error) {
	return driver.ReadPathRecord(contextRecord(c, slug))
}

// refreshContext copies the context paths into slug's clone, replacing the previous copies, and records them. With
// no paths and no record (a repo that never had context) it does nothing, so such sessions start no extra
// container.
func refreshContext(c *config.Config, ctx context.Context, root repo.Path, slug repo.Slug, paths []repo.IncludePath) error {
	prev, err := readContextRecord(c, slug)
	if err != nil {
		return err
	}
	if len(paths) == 0 && len(prev) == 0 {
		return nil
	}
	if err := contextVolume(c, ctx, root, workspaceVolume(slug), paths, prev); err != nil {
		return err
	}
	return driver.WritePathRecord(contextRecord(c, slug), repo.IncludeArgs(paths))
}
