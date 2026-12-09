package policy

import (
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// resolveRoute checks the repo-only route key: container or macos, which replaces the detection of Apple-platform
// repos for a mixed repo such as emu itself.
func resolveRoute(v *string, check func(key string, err error)) *repo.Route {
	if v == nil {
		return nil
	}
	r, err := repo.ParseRoute(*v)
	check("route", err)
	return &r
}

// RepoRoute is the route root's table pins, and whether it pins one. root is the repo's resolved root.
func (p *Policy) RepoRoute(root string) (repo.Route, bool) {
	r := p.table(root).route
	if r == nil {
		return repo.RouteLinux, false
	}
	return *r, true
}

// RouteSetting is the route a repo's sessions take, as `emu policy show` prints it: kind is the backend chosen
// (after --force-linux, the key and detection), forced says --force-linux was given.
func (p *Policy) RouteSetting(root string, kind workspace.Kind, forced bool) Effective {
	switch _, pinned := p.RepoRoute(root); {
	case forced:
		return Effective{"route", string(kind), FromFlag}
	case pinned:
		return Effective{"route", string(kind), FromRepo}
	}
	return Effective{"route", string(kind), FromDefault}
}
