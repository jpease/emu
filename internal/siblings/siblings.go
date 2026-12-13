// Package siblings copies the host directories the repo's policy siblings key lists (#175) into a session, read-only,
// at the same position relative to the session's repo root as they have on the host, so the repo's relative symlinks
// into a sibling checkout resolve. The copy is one way, made fresh at every session start, size-capped like
// home_seed, and never exported, imported or kept in a clone: it lives outside the repo, and a copy directly beside the repo (../NAME) is a
// read-only mount or root-owned directory next to it, never part of it.
package siblings

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/sys"
)

// Label names the key in errors.
const Label = "policy siblings"

// WorkReserved are the names emu itself creates beside the repo, in the workspace (/work in a container,
// ~/work in the macOS VM): the clone, a seed in progress, the context staging directory (".context.XXXXXX"), the
// in-session and import verify runs' scratch clone, HOME and lock, and the verify bundle. A sibling that lands
// directly in the workspace never takes one of these names; the match ignores case, as the guest's file system does.
var WorkReserved = []string{"repo", ".seed", ".context", ".emu-verify-repo", ".emu-verify-home", ".emu-verify.lock", "emu-verify.bundle"}

// WorkRefusal is why name cannot be a sibling's directory in the workspace, or "".
func WorkRefusal(name string) string {
	for _, r := range WorkReserved {
		if strings.EqualFold(name, r) || (r == ".context" && strings.HasPrefix(strings.ToLower(name), ".context.")) {
			return name + " is a name emu uses in the workspace"
		}
	}
	return ""
}

// WorkChild reports whether p lies directly in the workspace directory work (absolute, slash-separated, no trailing
// slash), and the name it has there.
func WorkChild(p, work string) (string, bool) {
	name, ok := strings.CutPrefix(p, work+"/")
	if !ok || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return name, true
}

// ParseName is the lexical check of one entry, made when the policy file is read: a relative path that leaves the
// repo root (it starts with ".." once cleaned), with no glob or control characters. It returns the cleaned path,
// slash-separated. ".." alone is the repo's parent, which holds the repo itself, so it is refused. "../NAME" lands beside the repo in the
// workspace; a name emu uses there (WorkReserved) is refused.
func ParseName(raw string) (string, error) {
	if raw == "" || filepath.IsAbs(raw) || strings.ContainsAny(raw, "*?[\\") ||
		strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", sys.Errorf("%s %q: give a path relative to the repo root, such as ../../org/scripts", Label, raw)
	}
	clean := path.Clean(filepath.ToSlash(raw))
	if clean == ".." || !strings.HasPrefix(clean, "../") {
		return "", sys.Errorf("%s %q: must name a directory outside the repo, below ..", Label, raw)
	}
	// "../NAME" lands beside the repo in the workspace, on both routes.
	if name, ok := strings.CutPrefix(clean, "../"); ok && !strings.Contains(name, "/") {
		if why := WorkRefusal(name); why != "" {
			return "", sys.Errorf("%s %q: %s", Label, raw, why)
		}
	}
	return clean, nil
}

// Plan is a checked siblings key: the directories, in policy order, and the files and symlinks that fill them.
type Plan struct {
	Rels []string // each entry as the policy gave it, cleaned, relative to the repo root
	// Seed names each file "<index>/<path in that directory>", where index is the position in Rels.
	Seed homeseed.Seed
}

// Empty reports whether the plan copies no directory.
func (p Plan) Empty() bool { return len(p.Rels) == 0 }

// Check resolves each entry of rels against root, the repo's resolved root, and checks it against the host before
// anything is copied: it exists, is a directory outside the repo and not one that holds the repo, holds nothing on
// homeseed's deny list (credentials, tokens, keys, session stores), has no symlink that leaves it, and lies clear of
// emu's own files; all files together stay within homeseed.MaxSize. home is the owner's home; extra are host paths
// that are never copied (emu's config, state and temp directories). The first problem found is the error.
func Check(root, home string, extra, rels []string) (Plan, error) {
	if len(rels) == 0 {
		return Plan{}, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Plan{}, sys.Errorf("%s: cannot resolve the repo %s: %v", Label, root, err)
	}
	hosts := make([]string, len(rels))
	for i, rel := range rels {
		host := filepath.Join(realRoot, filepath.FromSlash(rel))
		if w := homeseed.DeniedName(path.Base(rel)); w != "" {
			return Plan{}, sys.Errorf("%s %s: %s", Label, rel, w)
		}
		resolved, err := filepath.EvalSymlinks(host)
		if err != nil {
			return Plan{}, sys.Errorf("%s %s: %s does not exist", Label, rel, host)
		}
		if err := outside(realRoot, resolved); err != nil {
			return Plan{}, sys.Errorf("%s %s: %v", Label, rel, err)
		}
		hosts[i] = resolved
	}
	seed, err := homeseed.CheckTrees(Label, home, extra, hosts)
	if err != nil {
		return Plan{}, err
	}
	return Plan{Rels: rels, Seed: seed}, nil
}

// outside is the error unless dir lies clear of the repo root: neither inside it, nor it, nor a directory that
// holds it, which would copy the repo's own files.
func outside(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	switch {
	case err != nil:
		return err
	case rel == "." || !leaves(rel):
		return sys.Errorf("%s is inside the repo; a sibling is outside it", dir)
	}
	if up, err := filepath.Rel(dir, root); err == nil && !leaves(up) {
		return sys.Errorf("%s holds the repo; a sibling is a directory beside it", dir)
	}
	return nil
}

// leaves reports whether the relative path rel starts above its base.
func leaves(rel string) bool { return rel == ".." || strings.HasPrefix(rel, "../") }

// SessionPaths are where each entry of rels lands in a session whose repo root is sessionRoot (absolute,
// slash-separated): the same position relative to the root as on the host, so a symlink the repo holds, relative to
// its own directory, reaches the copy. refuse is the route's own rule for paths it cannot or will not place (it
// returns why, or ""); a path that is, lies in, or holds the session's repo root, or one entry's path in
// another's, is refused too.
func SessionPaths(sessionRoot string, rels []string, refuse func(p string) string) ([]string, error) {
	out := make([]string, len(rels))
	for i, rel := range rels {
		p := path.Join(sessionRoot, rel)
		if p == "/" || overlaps(p, sessionRoot) {
			return nil, sys.Errorf("%s %s: lands on %s, which holds or is the session's repo %s", Label, rel, p, sessionRoot)
		}
		if why := refuse(p); why != "" {
			return nil, sys.Errorf("%s %s: lands on %s in the session: %s", Label, rel, p, why)
		}
		for j := range i {
			if overlaps(p, out[j]) {
				return nil, sys.Errorf("%s %s: lands on %s, which overlaps %s (%s)", Label, rel, p, out[j], rels[j])
			}
		}
		out[i] = p
	}
	return out, nil
}

// overlaps reports whether a and b are the same path or one lies below the other.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
