package emu

import (
	"context"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// acceptanceOf is what an import of root lets through: the host policy's accept_risky_paths and context paths for
// that repo, and every blocking change when all (--accept-risky). Nothing is read from the repo.
func acceptanceOf(p *policy.Policy, root string, all bool) importer.Acceptance {
	k := p.Repo(root)
	var ctx []string
	for _, pat := range repopkg.ContextPatterns(k.Context) {
		ctx = append(ctx, strings.TrimPrefix(pat, "/"))
	}
	return importer.Acceptance{All: all, Paths: k.AcceptRiskyPaths, Block: k.BlockPaths, Context: ctx, CIPaths: k.CIPaths}
}

// precheckPolicy is what a session's import pre-check applies: what an import of root lets through without
// --accept-risky, and root's HEAD now, the base emu import will compare the session's branches with unless the
// owner moves it.
func precheckPolicy(ctx context.Context, c *config.Config, root repopkg.Path) (*importer.PrecheckPolicy, error) {
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return nil, err
	}
	head := ""
	if out, err := repopkg.Git(ctx, root.String(), "rev-parse", "-q", "--verify", "HEAD^{commit}"); err == nil {
		head = strings.TrimSpace(out)
	}
	pp := importer.NewPrecheckPolicy(acceptanceOf(p, root.String(), false), head)
	return &pp, nil
}

// Review is emu review, with the paths the host policy accepts shown as emu import showed them, and the result of the
// repo's verify command for each branch tip. With --task it reviews the branches of that task's workspace.
func Review(c *config.Config, o importer.ReviewOptions) error {
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		return err
	}
	return importer.Review(o, func(root string) importer.Acceptance { return acceptanceOf(p, root, false) },
		func(root string, slug repopkg.Slug) importer.Verification { return verificationOf(c, p, root, slug) },
		func(parent repopkg.Slug, name repopkg.TaskName) (repopkg.Slug, error) {
			t, ok := workspace.FindTask(c, parent, name)
			if !ok {
				return repopkg.Slug{}, sys.Errorf("%s has no task %s", o.RepoArg, name)
			}
			return t.Slug, nil
		})
}
