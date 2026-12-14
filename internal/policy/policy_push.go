package policy

import (
	"strings"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
)

// resolvePush checks the repo-only keys of emu land --push (#43, D-194): push_remote, the git remote of the host repo
// emu pushes to; push_repo, the GitHub repository (owner/name) that remote's effective URLs must name;
// push_allow_ci_changes, which lets a push carry changes to CI configuration; and ci_paths, the paths besides
// .github/workflows and .github/actions that count as CI configuration, literal paths as block_paths takes them.
func resolvePush(s policySettings, r *settings, check func(key string, err error)) {
	if s.PushRemote != nil {
		n, err := repo.ParseRemoteName(*s.PushRemote)
		check("push_remote", err)
		r.pushRemote = n.String()
	}
	if s.PushRepo != nil {
		p, err := ghctx.ParseRepo(*s.PushRepo)
		check("push_repo", err)
		r.pushRepo = p
	}
	r.pushAllowCI = s.PushAllowCI != nil && *s.PushAllowCI
	r.ciPaths = resolveRiskyPaths("ci_paths", s.CIPaths, check)
}

// PushSettings is root's push keys as `emu policy show` prints them: push_remote and push_repo, with a note when only
// one is set (emu land --push needs both), push_allow_ci_changes when true and ci_paths when set.
func (p *Policy) PushSettings(root string) []Effective {
	t := p.table(root)
	var out []Effective
	switch {
	case t.pushRemote != "" && !t.pushRepo.IsZero():
		out = append(out, Effective{"push_remote", t.pushRemote, FromRepo}, Effective{"push_repo", t.pushRepo.String(), FromRepo})
	case t.pushRemote != "":
		out = append(out, Effective{"push_remote", t.pushRemote + " (push_repo unset: emu land --push refuses)", FromRepo})
	case !t.pushRepo.IsZero():
		out = append(out, Effective{"push_repo", t.pushRepo.String() + " (push_remote unset: emu land --push refuses)", FromRepo})
	}
	if t.pushAllowCI {
		out = append(out, Effective{"push_allow_ci_changes", "true", FromRepo})
	}
	if len(t.ciPaths) > 0 {
		out = append(out, Effective{"ci_paths", strings.Join(t.ciPaths, " "), FromRepo})
	}
	return out
}
