package repo

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// Lang is a language stack with a build-output and cache policy. It is parsed once at the boundary: ParseLang for
// --lang, DetectLangs for a repo's tracked files (never the agent's workspace, so a session cannot widen what is
// treated as build output). Policy is the one place the per-language locations are written down.
type Lang int

// The language stacks emu recognises; allLangs lists them in this order.
const (
	LangRust Lang = iota
	LangNode
	LangSwift
	LangElixir
	LangGo
	LangPython
	langCount
)

// CachePolicy says where a language's build state lives and what the sandbox does with it. Everything survives
// between sessions of one repo (the workspace and its HOME are volumes or directories per repo) and is deleted
// with them; nothing is shared between repos, because the agent can write all of it.
type CachePolicy struct {
	Name    string
	Markers []string // tracked file names, at most appleMaxDepth path components deep, that mean a repo uses the language
	Output  []string // gitignore directory patterns for build output kept in the clone: not exported, not unimported work, not --include-able
	Home    []string // directories relative to the per-repo HOME holding downloaded dependencies and derived data
}

// Policy is the table. A language whose output cannot move (node_modules, .build) or is wanted at its default path
// (target, _build) stays in the clone, where a repeat session finds it; downloads and compiler caches sit in HOME.
// Patterns starting with "/" match at the repo root only, so a source directory that happens to share a name deeper
// in the tree is never taken for build output.
func (l Lang) Policy() CachePolicy {
	switch l {
	case LangRust:
		return CachePolicy{Name: "rust", Markers: []string{"Cargo.toml"},
			Output: []string{"/target/"}, Home: []string{".cargo/registry", ".cargo/git", ".rustup"}}
	case LangNode:
		return CachePolicy{Name: "node", Markers: []string{"package.json"},
			Output: []string{"node_modules/"}, Home: []string{".npm"}}
	case LangSwift:
		return CachePolicy{Name: "swift", Markers: []string{"Package.swift"},
			Output: []string{"/.build/", "/build/", "DerivedData*/", "*.xcresult/", "*.xcodeproj/"}, Home: []string{"DerivedData", "SourcePackages", ".cache/swiftpm"}}
	case LangElixir:
		return CachePolicy{Name: "elixir", Markers: []string{"mix.exs"},
			Output: []string{"/_build/", "/deps/"}, Home: []string{".hex", ".cache/rebar3"}}
	case LangGo:
		return CachePolicy{Name: "go", Markers: []string{"go.mod"},
			Home: []string{"go/pkg/mod", ".cache/go-build"}}
	case LangPython:
		return CachePolicy{Name: "python", Markers: []string{"pyproject.toml", "requirements.txt", "setup.py", "uv.lock"},
			Output: []string{"/.venv/", "__pycache__/"}, Home: []string{".cache/uv"}}
	}
	return CachePolicy{}
}

// String is the language's lowercase name.
func (l Lang) String() string { return l.Policy().Name }

func allLangs() []Lang {
	out := make([]Lang, langCount)
	for i := range out {
		out[i] = Lang(i)
	}
	return out
}

// ParseLang reads a language name as Policy spells it.
func ParseLang(s string) (Lang, error) {
	for _, l := range allLangs() {
		if l.String() == s {
			return l, nil
		}
	}
	names := make([]string, langCount)
	for i, l := range allLangs() {
		names[i] = l.String()
	}
	return 0, sys.Errorf("unknown language %q (one of %s)", s, strings.Join(names, ", "))
}

// ParseLangs reads a comma-separated --lang value.
func ParseLangs(s string) ([]Lang, error) {
	var out []Lang
	for _, name := range strings.Split(s, ",") {
		l, err := ParseLang(name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out, nil
}

// DetectLangs lists, in Policy order, the languages whose marker file is tracked at the repo root or one directory
// below it. Swift is also detected from the routing markers (project.yml, *.xcodeproj, *.xcworkspace), so an
// XcodeGen repo with no shallow Package.swift gets the Xcode output patterns; readFile serves DetectRoute.
func DetectLangs(tracked []string, readFile func(path string) string) []Lang {
	apple := DetectRoute(tracked, readFile) == RouteApple
	var out []Lang
	for _, l := range allLangs() {
		if l == LangSwift && apple {
			out = append(out, l)
			continue
		}
		markers := l.Policy().Markers
		for _, p := range tracked {
			parts := strings.Split(p, "/")
			if len(parts) <= appleMaxDepth && slices.Contains(markers, parts[len(parts)-1]) {
				out = append(out, l)
				break
			}
		}
	}
	return out
}

// HomeDirs are the HOME-relative cache directories for langs, once each, in Policy order.
func HomeDirs(langs []Lang) []string {
	var out []string
	for _, l := range langs {
		for _, d := range l.Policy().Home {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

// PolicyBuildOutput is what a build-output pattern from the policy file's build_output key is shown as owned by.
const PolicyBuildOutput = "policy build_output"

// Build is a repo's build output: the languages it uses and the clone patterns that are build output, not work.
// It is decided on the host, from the repo's tracked files and the host-owned policy file, never from the workspace.
type Build struct {
	Langs  []Lang
	output []outputPattern
}

// outputPattern is one gitignore directory pattern and what named it: a language or PolicyBuildOutput.
type outputPattern struct{ pattern, from string }

func (b *Build) add(pattern, from string) {
	if !slices.ContainsFunc(b.output, func(o outputPattern) bool { return o.pattern == pattern }) {
		b.output = append(b.output, outputPattern{pattern, from})
	}
}

// NewBuild is the build output of langs, with their patterns anchored at the root, then extra (the policy's
// build_output) as written. emu clean --lang uses it, since named languages come with no marker locations.
func NewBuild(langs []Lang, extra []string) Build {
	b := Build{Langs: langs}
	for _, l := range langs {
		for _, p := range l.Policy().Output {
			b.add(p, l.String())
		}
	}
	for _, p := range extra {
		b.add(p, PolicyBuildOutput)
	}
	return b
}

// DetectBuild is the build output of a repo with these tracked files: DetectLangs, each language's patterns, and
// each root-anchored pattern anchored again at every directory holding one of the language's markers (a crate in
// gpy-agent/ has /gpy-agent/target/), then extra as written.
func DetectBuild(tracked []string, readFile func(path string) string, extra []string) Build {
	b := NewBuild(DetectLangs(tracked, readFile), nil)
	for _, l := range b.Langs {
		p := l.Policy()
		for _, f := range tracked {
			parts := strings.Split(f, "/")
			if len(parts) < 2 || len(parts) > appleMaxDepth || !slices.Contains(p.Markers, parts[len(parts)-1]) {
				continue
			}
			dir := globEscape(path.Dir(f))
			for _, pat := range p.Output {
				if strings.HasPrefix(pat, "/") {
					b.add("/"+dir+pat, p.Name)
				}
			}
		}
	}
	for _, p := range extra {
		b.add(p, PolicyBuildOutput)
	}
	return b
}

// BuildOf is DetectBuild for a repo on disk with the policy's build_output patterns; a repo whose files cannot be
// listed has no languages, which leaves only extra as build output.
func BuildOf(ctx context.Context, repo string, extra []string) Build {
	files, err := TrackedFiles(ctx, repo)
	if err != nil {
		return NewBuild(nil, extra)
	}
	return DetectBuild(files, func(p string) string {
		b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(p)))
		if err != nil {
			return ""
		}
		return string(b)
	}, extra)
}

// globEscape quotes the characters gitignore and path.Match read as a glob, so a directory name matches itself.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Empty reports whether b names no build output and no caches.
func (b Build) Empty() bool { return len(b.Langs) == 0 && len(b.output) == 0 }

// Patterns are b's clone patterns, once each: the languages' first, then the policy's.
func (b Build) Patterns() []string {
	var out []string
	for _, o := range b.output {
		out = append(out, o.pattern)
	}
	return out
}

// HomeDirs are the HOME-relative cache directories of b's languages.
func (b Build) HomeDirs() []string { return HomeDirs(b.Langs) }

// CleanArgs are the arguments of the clean and size scripts: clone patterns, "--", HOME directories. Export,
// status and clean each write the patterns to a file for git (core.excludesFile, --exclude-from), which applies to
// untracked files only: a tracked file below a build directory is still exported and still counts as work.
func (b Build) CleanArgs(caches bool) []string {
	args := append(b.Patterns(), "--")
	if caches {
		args = append(args, b.HomeDirs()...)
	}
	return args
}

// inOutputDir reports whether rel (slash-separated, relative to the repo root) is, or lies inside, a directory the
// pattern names; each component may be a glob (DerivedData*). A pattern starting with "/" matches at the root only,
// any other at any depth. APFS is case-insensitive, so names compare without case.
func inOutputDir(pattern, rel string) bool {
	want := strings.Split(strings.ToLower(strings.Trim(pattern, "/")), "/")
	parts := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
	at := func(i int) bool {
		if i+len(want) > len(parts) {
			return false
		}
		for j, w := range want {
			if ok, _ := path.Match(w, parts[i+j]); !ok {
				return false
			}
		}
		return true
	}
	if strings.HasPrefix(pattern, "/") {
		return at(0)
	}
	for i := range parts {
		if at(i) {
			return true
		}
	}
	return false
}

// RefuseIncludes rejects include paths that are build output: they are a full second copy of what the sandbox
// rebuilds, and the export would drop them anyway.
func (b Build) RefuseIncludes(paths []IncludePath) error {
	for _, p := range paths {
		for _, o := range b.output {
			if inOutputDir(o.pattern, p.rel) {
				return sys.Errorf("%s %s is build output (%s %s); build it in the sandbox instead", p.label, p, o.from, o.pattern)
			}
		}
	}
	return nil
}

// ParseOutputPattern checks a policy build_output pattern: a gitignore directory pattern with a trailing slash, as
// in CachePolicy.Output. A pattern of more than one directory must start with "/" (gitignore anchors it anyway);
// "!" (negation), "#", "**", backslashes, ".", ".." and .git components are refused.
func ParseOutputPattern(s string) error {
	bad := func(why string) error { return sys.Errorf("%q: %s", s, why) }
	name := strings.Trim(s, "/")
	switch {
	case !strings.HasSuffix(s, "/"):
		return bad("must end with / (build output is a directory)")
	case name == "":
		return bad("names no directory")
	case strings.HasPrefix(s, "!") || strings.HasPrefix(s, "#"):
		return bad("must not start with ! or #")
	case strings.ContainsAny(s, "\\\n\r\x00") || strings.Contains(s, "**") || strings.Contains(name, "//"):
		return bad(`must not hold \, **, // or control characters`)
	case strings.Contains(name, "/") && !strings.HasPrefix(s, "/"):
		return bad(`a pattern of several directories must start with "/"`)
	}
	for _, c := range strings.Split(name, "/") {
		if c == "." || c == ".." || strings.EqualFold(c, ".git") {
			return bad("must not hold ., .. or .git components")
		}
		if _, err := path.Match(c, ""); err != nil {
			return bad("not a valid glob")
		}
	}
	return nil
}
