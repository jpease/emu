package emu

import (
	"context"
	"errors"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Sync fetches the host repo's current branch (or --branch) into refs/host/ in the repo's existing workspace on every
// route that holds one. Nothing in a workspace is checked out or merged, and no session may be running.
func Sync(c *config.Config, o repopkg.SyncOptions) error {
	root, err := repopkg.ResolveRepo(context.Background(), o.RepoArg)
	if err != nil {
		return err
	}
	repo := root.String()
	slug, err := workspace.SlugOf(c, root, o.Workspace)
	if err != nil {
		return err
	}
	src, err := repopkg.ResolveSeedSource(context.Background(), repo, o.Branch)
	if err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	k := p.Repo(repo)
	if src, err = src.WithBase(context.Background(), repo, k.Base); err != nil {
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
	src = src.WithCheck(historyCheck(c, root))
	err = onRoutes(ctx, c, root, slug, lock, "synced", func(d driver.Driver, idle workspace.Idle, _ bool) error {
		if err := d.Sync(ctx, idle, root, src.WithDepth(k.SeedDepth, workspace.HostHead(c, slug, d.Kind())), ""); err != nil {
			return err
		}
		if head := hostHead(ctx, root); o.Branch == nil && head != "" {
			recordHostHead(c, slug, d.Kind(), head)
		}
		return nil
	})
	return syncRefusal(err, repo, o.Workspace)
}

// syncRefusal is err, the refusal of a repo with no workspace of that name when a sync found none.
func syncRefusal(err error, repo string, name repopkg.WorkspaceName) error {
	if errors.Is(err, driver.ErrNoClone) {
		return sys.Refuse("no workspace"+strings.TrimPrefix(name.Flag(), " --workspace")+" for "+repo, "emu run"+name.Flag())
	}
	return err
}

// ResetTask resets the checked-out branch of task t's workspace clone to the commit host branch base names now, before
// a resumed session starts on it (emu task send --base, #71, D-300), and returns that commit. It syncs base (with the
// policy base, as emu sync does) into refs/host/ and resets after the fetch, uncommitted changes and untracked files
// kept as a stash entry (wsscript.SyncScript): at once on the container route, queued for the session's start on the
// macOS VM route. The workspace must be idle, as for emu sync.
func ResetTask(c *config.Config, t workspace.Task, base repopkg.BranchName) (string, error) {
	ctx := context.Background()
	root, err := taskRoot(c, t)
	if err != nil {
		return "", err
	}
	repo := root.String()
	src, err := repopkg.ResolveSeedSource(ctx, repo, &base)
	if err != nil {
		return "", err
	}
	out, err := repopkg.Git(ctx, repo, "rev-parse", "--verify", "-q", src.BundleRef()+"^{commit}")
	commit := trimNL(out)
	if err != nil || !repopkg.ObjectID.MatchString(commit) {
		return "", sys.Errorf("%s has no branch %s to reset task %s's workspace to", repo, base.Name, t.Name)
	}
	p, err := policy.Load(c)
	if err != nil {
		return "", err
	}
	k := p.Repo(repo)
	if src, err = src.WithBase(ctx, repo, k.Base); err != nil {
		return "", err
	}
	lock, err := workspace.LockWorkspace(c, t.Slug)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if err := workspace.Admit(ctx, c, t.Slug, root, false, false); err != nil {
		return "", err
	}
	d, err := Drivers(c).For(ctx, root, false)
	if err != nil {
		return "", err
	}
	live, err := d.Live(ctx, t.Slug)
	if err != nil {
		return "", err
	}
	idle, err := workspace.ProveIdle(lock, live)
	if err != nil {
		return "", err
	}
	src = src.WithDepth(k.SeedDepth, workspace.HostHead(c, t.Slug, d.Kind())).WithCheck(historyCheck(c, root))
	if err := d.Sync(ctx, idle, root, src, commit); err != nil {
		return "", syncRefusal(err, repo, repopkg.WorkspaceName{})
	}
	return commit, nil
}
