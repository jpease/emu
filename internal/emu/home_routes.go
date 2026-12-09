package emu

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// What a session's agent leaves in its HOME (the outbox's drafts, the handoff note) is read from the HOME of the
// backend that holds the workspace: a container volume through a helper container, the macOS VM's from the store.

// HomeRoutes is every backend that holds a workspace for slug, in the order ls lists them: a repo whose route
// changed (--force-linux) can have drafts on both. A backend that cannot be listed is noted and skipped; none holding
// state leaves the repo's own route, which reports what is missing.
func HomeRoutes(ctx context.Context, reg driver.Registry, root repopkg.Path, slug repopkg.Slug) ([]driver.Driver, error) {
	var out []driver.Driver
	for _, d := range reg.All() {
		ws, _, err := d.Inventory(ctx, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "note: %v\n", err)
			continue
		}
		if slices.ContainsFunc(ws, func(w workspace.Info) bool { return w.Slug == slug }) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		d, err := reg.For(context.Background(), root, false)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// ReadOutbox is the raw drafts of slug in d's HOME (a tar) and how many entries it left out.
func ReadOutbox(ctx context.Context, c *config.Config, d driver.Driver, slug repopkg.Slug) ([]byte, int, error) {
	if d.Kind() == workspace.KindMacOS {
		return vm.ReadOutbox(ctx, c, slug)
	}
	if err := docker.NeedDocker(context.Background()); err != nil {
		return nil, 0, err
	}
	return dockerdriver.ReadOutbox(ctx, c, slug)
}

// ReadHandoff is the raw handoff note of slug in d's HOME: at most ghctx.MaxHandoffBytes+1 bytes, nothing when the
// agent wrote none.
func ReadHandoff(ctx context.Context, c *config.Config, d driver.Driver, slug repopkg.Slug) ([]byte, error) {
	if d.Kind() == workspace.KindMacOS {
		return vm.ReadHandoff(ctx, c, slug)
	}
	if err := docker.NeedDocker(context.Background()); err != nil {
		return nil, err
	}
	return dockerdriver.ReadHandoff(ctx, c, slug)
}
