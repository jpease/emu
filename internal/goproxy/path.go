package goproxy

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// The module proxy protocol's request kinds (go help goproxy): the version list and the latest version are mutable
// and pass through; a complete version's .info, .mod and .zip never change and are cached. An .info may also name a
// branch or a short version, which passes through.
const (
	kindList   = "list"
	kindLatest = "latest"
	kindInfo   = "info"
	kindMod    = "mod"
	kindZip    = "zip"
)

// Bounds on what a request may name: longer paths are refused before any validation runs.
const (
	maxModuleLen  = 400
	maxVersionLen = 128
)

// modRequest is a module proxy protocol request: its module path and version as the client escaped them (upper-case
// letters as '!' and the letter), and its kind.
type modRequest struct {
	module, version, kind string
}

// parseModPath accepts the paths of the module proxy protocol: /MODULE/@v/list, /MODULE/@latest and
// /MODULE/@v/VERSION.info, .mod and .zip, with MODULE and VERSION in their escaped form.
func parseModPath(p string) (modRequest, bool) {
	p, ok := strings.CutPrefix(p, "/")
	if !ok {
		return modRequest{}, false
	}
	if mod, ok := strings.CutSuffix(p, "/@latest"); ok {
		return modRequest{module: mod, kind: kindLatest}, validModule(mod)
	}
	i := strings.LastIndex(p, "/@v/")
	if i < 0 || !validModule(p[:i]) {
		return modRequest{}, false
	}
	m := modRequest{module: p[:i]}
	file := p[i+len("/@v/"):]
	if file == kindList {
		m.kind = kindList
		return m, true
	}
	ext := path.Ext(file)
	switch ext {
	case "." + kindInfo, "." + kindMod, "." + kindZip:
		m.kind, m.version = ext[1:], strings.TrimSuffix(file, ext)
		return m, validVersion(m.version)
	}
	return modRequest{}, false
}

// file is the request's file in the cache: its path, which parseModPath validated (no element is empty, "." or "..").
func (m modRequest) file() string {
	return filepath.Join(filepath.FromSlash(m.module), "@v", m.version+"."+m.kind)
}

// urlPath is the request's path on the upstream proxy.
func (m modRequest) urlPath() string {
	switch m.kind {
	case kindLatest:
		return "/" + m.module + "/@latest"
	case kindList:
		return "/" + m.module + "/@v/list"
	}
	return "/" + m.module + "/@v/" + m.version + "." + m.kind
}

// fixedVersion is a complete semantic version in its escaped form: what the module proxy never changes. A branch name
// or a short version is a query, whose answer moves.
var fixedVersion = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9a-z!.-]+)?(\+[0-9a-z!.-]+)?$`)

// cacheable reports whether the response never changes: the .info, .mod and .zip of a complete version.
func (m modRequest) cacheable() bool { return fixedVersion.MatchString(m.version) }

// validModule accepts an escaped module path: slash-separated elements of lower-case letters, digits, '-', '.', '_',
// '~' and '!' escapes, none empty or starting or ending with a dot (so never "." or ".."), the first a domain name
// (a dot in it, no leading '-'). The path is then safe as a relative file path under the cache directory.
func validModule(m string) bool {
	if m == "" || len(m) > maxModuleLen {
		return false
	}
	elems := strings.Split(m, "/")
	if !strings.Contains(elems[0], ".") || strings.HasPrefix(elems[0], "-") {
		return false
	}
	for _, e := range elems {
		if e == "" || e[0] == '.' || e[len(e)-1] == '.' || !validEscaped(e, "-._~") {
			return false
		}
	}
	return true
}

// validVersion accepts an escaped version: 'v' and then lower-case letters, digits, '-', '.', '+' and '!' escapes, so
// never a path separator.
func validVersion(v string) bool {
	return len(v) > 1 && len(v) <= maxVersionLen && v[0] == 'v' && validEscaped(v, "-.+")
}

// validEscaped reports whether s holds only lower-case letters, digits, the bytes of extra and '!' followed by a
// lower-case letter (an escaped upper-case one).
func validEscaped(s, extra string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', strings.IndexByte(extra, c) >= 0:
		case c == '!' && i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z':
			i++
		default:
			return false
		}
	}
	return true
}

// sumdbTile is a checksum database tile path (golang.org/x/mod/sumdb/tlog): height, level or "data", the index in
// three-digit groups (all but the last x-prefixed), and an optional partial width.
var sumdbTile = regexp.MustCompile(`^tile/[0-9]{1,2}/([0-9]{1,3}|data)(/x[0-9]{3})*/[0-9]{3}(\.p/[0-9]{1,3})?$`)

// validSumDBPath accepts the paths a Go client asks of a checksum database through a proxy: supported, latest,
// lookup/MODULE@VERSION and the tiles.
func validSumDBPath(p string) bool {
	if p == "supported" || p == "latest" || sumdbTile.MatchString(p) {
		return true
	}
	mv, ok := strings.CutPrefix(p, "lookup/")
	if !ok {
		return false
	}
	mod, ver, ok := strings.Cut(mv, "@")
	return ok && validModule(mod) && validVersion(ver)
}
