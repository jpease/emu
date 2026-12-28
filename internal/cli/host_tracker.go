package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// checkLeadRepo is leadPreflight on td's checks, after ensureTracker's offer where tasks can start.
func checkLeadRepo(c *config.Config, td taskDoctor, asked string) error {
	checks := taskChecks(td)
	if !slices.ContainsFunc(checks, func(c doctorCheck) bool { return c.State == checkMissing && c.Required }) {
		set, err := ensureTracker(context.Background(), c, td.policy, sys.StdConsole(), td.root, asked)
		if err != nil {
			return err
		}
		if set {
			checks = slices.DeleteFunc(checks, func(c doctorCheck) bool { return c.Name == "issues_repo" })
		}
	}
	return leadPreflight(os.Stderr, td.root, checks)
}

// ensureTracker offers to set the issues_repo of the repo at root to its origin when the policy names none, and
// reports whether it did. The line goes in the
// table of root's task repo (policy.TaskRepo), so a linked worktree gets no table that would separate its tasks. asked
// is a file that marks a declined offer, which is not made again.
func ensureTracker(ctx context.Context, c *config.Config, p *policy.Policy, con sys.Console, root, asked string) (bool, error) {
	if !p.Repo(root).IssuesRepo.IsZero() || !con.CanAsk() {
		return false, nil
	}
	if _, err := os.Stat(asked); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	origin, err := repo.Git(ctx, root, "remote", "get-url", "origin")
	if err != nil {
		return false, nil // no origin to suggest
	}
	r, ok := originTracker(origin, p.GHHost)
	if !ok {
		return false, nil
	}
	return offerTracker(con, r, filepath.Join(c.ConfigDir, policy.PolicyFile), asked, func() error {
		_, err := policy.SetIssuesRepo(c, p.TaskRepo(ctx, repo.Path{Root: root}).String(), r)
		return err
	})
}

// originTracker is the repository an origin URL names on ghHost ("" is github.com); ok is false for any other URL.
func originTracker(url, ghHost string) (r ghctx.Repo, ok bool) {
	host, r, err := ghctx.ParseRepoURL(strings.TrimSpace(url))
	if err != nil || host != cmp.Or(ghHost, ghctx.DefaultHost) {
		return ghctx.Repo{}, false
	}
	return r, true
}

// offerTracker is ensureTracker's question. The origin is a suggestion the owner confirms: emu takes a tracker only
// from the policy file, never from the repo.
func offerTracker(con sys.Console, r ghctx.Repo, file, asked string, set func() error) (bool, error) {
	_, _ = fmt.Fprintln(con.Out)
	sys.Say(con.Out, sys.NoteLine, "the lead and its tasks cannot read this repo's issues\n  issues_repo = %q in %s would let them", r, file)
	yes, err := con.Ask("Add it?")
	if err != nil {
		return false, err
	}
	if yes {
		return true, set()
	}
	if err := os.MkdirAll(filepath.Dir(asked), 0o700); err != nil {
		return false, err
	}
	return false, os.WriteFile(asked, nil, 0o600)
}
