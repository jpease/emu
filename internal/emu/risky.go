package emu

import (
	"context"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// acceptanceOf is what an import of root lets through: the host policy's accept_risky_paths, context paths and
// acknowledged_secrets for that repo, and every blocking change when all (--accept-risky). Nothing is read from the repo.
func acceptanceOf(p *policy.Policy, root string, all bool) importer.Acceptance {
	k := p.Repo(root)
	var ctx []string
	for _, pat := range repopkg.ContextPatterns(k.Context) {
		ctx = append(ctx, strings.TrimPrefix(pat, "/"))
	}
	return importer.Acceptance{All: all, Paths: k.AcceptRiskyPaths, Block: k.BlockPaths, Context: ctx, CIPaths: k.CIPaths,
		Acknowledged: k.AcknowledgedSecrets}
}

// precheckPolicy is what a session's import pre-check applies: what an import of root lets through without
// --accept-risky, and root's HEAD now, the base emu import will compare the session's branches with unless the
// owner moves it. For a clone seeded with the owner's uncommitted changes on that HEAD the base is their temporary
// commit, which the import takes out.
func precheckPolicy(ctx context.Context, c *config.Config, root repopkg.Path, slug repopkg.Slug, k workspace.Kind) (*importer.PrecheckPolicy, error) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	head := ""
	if out, err := repopkg.Git(ctx, root.String(), "rev-parse", "-q", "--verify", "HEAD^{commit}"); err == nil {
		head = strings.TrimSpace(out)
	}
	if seed := workspace.WorkSeed(c, slug, k); seed != "" && head == workspace.HostHead(c, slug, k) {
		head = seed
	}
	pp := importer.NewPrecheckPolicy(acceptanceOf(p, root.String(), false), head)
	return &pp, nil
}

// Review is emu review, with the paths the host policy accepts shown as emu import showed them, and the result of the
// repo's verify command for each branch tip. With --workspace it reviews the branches of that named workspace,
// with --task those of that task's; run in a linked worktree, the task is its main checkout's (D-240).
func Review(c *config.Config, o importer.ReviewOptions) error {
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	return importer.Review(o, func(root string) importer.Acceptance { return acceptanceOf(p, root, false) },
		func(root string, slug repopkg.Slug) importer.Verification { return verificationOf(c, p, root, slug) },
		func(root repopkg.Path, o importer.ReviewOptions) (repopkg.Slug, error) {
			if o.Task == nil {
				return workspace.SlugOf(c, root, o.Workspace)
			}
			t, err := findTask(c, root, *o.Task)
			return t.Slug, err
		})
}
