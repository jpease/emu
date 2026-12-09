package policy

import (
	"fmt"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
)

// resolveIssuesRepo checks issues_repo, the repo's GitHub issue tracker as owner/name (#84). It is host policy like
// every key: the clone has no remote and the tracker may be another repository, so emu never derives it from the
// repo. --issue, --pr, --issues and emu outbox all resolve through it.
func resolveIssuesRepo(v *string, check func(key string, err error)) ghctx.Repo {
	if v == nil {
		return ghctx.Repo{}
	}
	r, err := ghctx.ParseRepo(*v)
	check("issues_repo", err)
	return r
}

// issuesRepoEffective is issues_repo as `emu policy show` lists it; nothing when unset.
func issuesRepoEffective(o *driver.RunOptions) []Effective {
	if o.IssuesRepo.IsZero() {
		return nil
	}
	return []Effective{{"issues_repo", o.IssuesRepo.String(), FromRepo}}
}

// parseGHHost checks the global gh_host key: the GitHub host the host's gh is pinned to (GH_HOST), github.com when
// unset. nil is unset.
func (p *Policy) parseGHHost(name string, v *string) []error {
	if v == nil {
		return nil
	}
	h, err := ghctx.ParseHost(*v)
	if err != nil {
		return []error{fmt.Errorf("%s: gh_host: %w", name, err)}
	}
	p.GHHost = h
	return nil
}

// applyTracker sets the global gh_host on o and lists the tracker keys (issues_repo, allow_public_tracker, gh_host)
// as `emu policy show` prints them; o already holds the repo's two.
func (p *Policy) applyTracker(o *driver.RunOptions) []Effective {
	o.GHHost = p.GHHost
	out := issuesRepoEffective(o)
	if o.AllowPublicTracker {
		out = append(out, Effective{"allow_public_tracker", "true", FromRepo})
	}
	if o.GHHost != "" {
		out = append(out, Effective{"gh_host", o.GHHost, FromGlobal})
	}
	return out
}
