package importer

import (
	"strings"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// A repo can hold a workspace on more than one route (emu run --force-linux on an Apple-platform repo, a changed route
// key), and emu import brings all of them back (DECISIONS D-680). The branches of the repo's own route keep the
// session's names under refs/agent/<slug>/. Those of another route go under emu-<route>/ there, so the imports of two
// routes never write or delete each other's refs.

var routes = []workspace.Kind{workspace.KindContainer, workspace.KindMacOS, workspace.KindLinuxVM}

func routePrefix(k workspace.Kind) string { return "emu-" + string(k) + "/" }

// Source is the workspace an import's bundle comes from. The zero value is one on the repo's own route.
type Source struct {
	Route workspace.Kind
	Other bool // Route is not the repo's own
}

// SplitRoute is the route branch, a name under refs/agent/<slug>/, was imported from and the session's name for it;
// the route is "" for a branch of the repo's own route.
func SplitRoute(branch string) (workspace.Kind, string) {
	for _, k := range routes {
		if name, ok := strings.CutPrefix(branch, routePrefix(k)); ok {
			return k, name
		}
	}
	return "", branch
}

// WipRefs are the refs under ns, a refs/agent/<slug>/ or workspace.SessionTips, that hold imported uncommitted work, on every route: each a ref
// or, for the linked worktrees, a directory of refs.
func WipRefs(ns string) []string {
	out := []string{ns + workspace.WipBranch, ns + wsscript.WorktreeBranchPrefix}
	for _, k := range routes {
		out = append(out, ns+routePrefix(k)+workspace.WipBranch, ns+routePrefix(k)+wsscript.WorktreeBranchPrefix)
	}
	return out
}

// routeNS is where under ns the branches of one import, heads, keep the session's names.
func routeNS(ns string, heads []head) string {
	if len(heads) == 0 {
		return ns
	}
	return strings.TrimSuffix(ns+"/"+heads[0].branch, "/"+sessionName(heads[0].branch))
}

// sessionName is the session's name for branch, a name under refs/agent/<slug>/.
func sessionName(branch string) string {
	_, name := SplitRoute(branch)
	return name
}

// holds reports whether branch, a name under refs/agent/<slug>/, is one an import from s replaces: the names it writes,
// and those its route had before it became the repo's own.
func (s Source) holds(branch string) bool {
	k, _ := SplitRoute(branch)
	return k == s.Route || k == "" && !s.Other
}

// named is heads, as the bundle names them, under the names an import from s writes. A name that would read as another
// route's is refused: the session chose it.
func (s Source) named(heads []head) ([]head, error) {
	out := make([]head, len(heads))
	for i, h := range heads {
		for _, k := range routes {
			if strings.HasPrefix(strings.ToLower(h.branch)+"/", routePrefix(k)) {
				return nil, sys.Errorf("bundle branch %q has a name emu keeps for the branches of its %s route; nothing was imported\n"+
					"  fix: rename it in the session", sys.SanitizeLine(h.branch), k)
			}
		}
		if s.Other {
			h.branch = routePrefix(s.Route) + h.branch
		}
		out[i] = h
	}
	return out, nil
}
