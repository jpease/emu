package emu

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// Sync fetches the host repo's current branch (or --branch) into refs/host/ in an existing workspace. Nothing in
// the workspace is checked out or merged, and no session may be running.
func Sync(c *config.Config, o repopkg.SyncOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	repo := root.String()
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		return err
	}
	src, err := repopkg.ResolveSeedSource(context.Background(), repo, o.Branch)
	if err != nil {
		return err
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return err
	}
	if src, err = src.WithBase(context.Background(), repo, p.Repo(repo).Base); err != nil {
		return err
	}
	lock, err := workspace.LockWorkspace(c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := workspace.Admit(context.Background(), c, slug, root, false, false); err != nil {
		return err
	}
	ctx := context.Background()
	d, err := Drivers(c).For(context.Background(), root, false)
	if err != nil {
		return err
	}
	live, err := d.Live(ctx, slug)
	if err != nil {
		return err
	}
	idle, err := workspace.ProveIdle(lock, live)
	if err != nil {
		return err
	}
	if err := d.Sync(ctx, idle, root, src); err != nil {
		return err
	}
	if o.Branch == nil {
		if out, err := repopkg.Git(ctx, repo, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
			recordHostHead(c, slug, trimNL(out))
		}
	}
	return nil
}
