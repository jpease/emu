package driver

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/sys"
)

// BuiltinHomeExclude are the HOME-relative directories the macOS VM route always leaves out of the stored home.tar,
// whatever the policy says: library data macOS generates for the user, recreated on demand, that no session uses.
// The Photos library of a fresh macOS 27 base holds a Spotlight index with a sparse file, which the store's reader
// refuses on purpose (D-178).
var BuiltinHomeExclude = []string{"Pictures/Photos Library.photoslibrary"}

// HomeExcludeAll is the built-in list followed by the policy's, without repeats: the list the guest's tar leaves out.
func HomeExcludeAll(user []string) []string {
	out := slices.Clone(BuiltinHomeExclude)
	for _, p := range user {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// homeEmuOwn are the HOME-relative paths emu itself reads from the stored home.tar or places in HOME, besides the
// tool state homewatch watches and the logins' links: the outbox and the handoff note, the workspace, emu's own
// files and the guest's Library, which the tar already leaves out.
var homeEmuOwn = []string{path.Base(ghctx.OutboxDir), ghctx.HandoffName, "work", ".emu", "Library"}

// homeProtected is every HOME-relative path a home_exclude entry may not be, contain or lie inside, lower case: the
// guest's home is case-insensitive.
func homeProtected() []string {
	out := slices.Concat(homeEmuOwn, homewatch.Watched)
	for _, t := range login.Tools() {
		if p, ok := login.For(t); ok {
			for _, l := range p.Links() {
				out = append(out, l.Home)
			}
		}
	}
	for i := range out {
		out[i] = strings.ToLower(out[i])
	}
	return out
}

// ParseHomeExclude checks one home_exclude entry: a literal directory below the session's HOME, written as a clean
// relative path with slashes. No glob character is allowed (the guest's tar reads the entry as a pattern, so a
// literal path is the only form that means one thing), and no entry may be, contain or lie inside a path emu reads
// from home.tar or places in HOME: the outbox, the handoff note, the tools' settings, hooks and MCP definitions
// (homewatch.Watched), their login links, the workspace and emu's own files. It returns the entry unchanged.
func ParseHomeExclude(raw string) (string, error) {
	bad := func(why string) (string, error) {
		return "", sys.Errorf("home_exclude %q: %s", raw, why)
	}
	switch {
	case raw == "":
		return bad("an empty entry; name a directory relative to the session's HOME")
	case strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return bad("control characters are not allowed")
	case strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~"):
		return bad("must be relative to the session's HOME (no leading / or ~)")
	case strings.ContainsAny(raw, `*?[]\^$`):
		return bad(`glob characters (* ? [ ] \ ^ $) are not supported; name the directory literally`)
	}
	if slices.Contains(strings.Split(raw, "/"), "..") {
		return bad("must stay below the session's HOME (no ..)")
	}
	if raw == "." || path.Clean(raw) != raw {
		return bad(fmt.Sprintf("not a clean path; write it as %q", path.Clean(raw)))
	}
	lower := strings.ToLower(raw)
	for _, p := range homeProtected() {
		if lower == p || strings.HasPrefix(lower, p+"/") || strings.HasPrefix(p, lower+"/") {
			return bad(fmt.Sprintf("~/%s is read or placed by emu itself (the outbox, the handoff note, a tool's settings or login, the workspace); it cannot be left out of the stored HOME", p))
		}
	}
	return raw, nil
}
