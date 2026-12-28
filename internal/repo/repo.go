// Package repo is the host repository: its path and slug, platform detection, --include paths, branch
// names and seed sources, bundles, and the build-output languages.
package repo

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/sys"
)

var ObjectID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// GitTimeout bounds each host-side git command that works on imported data: a small bundle can hold blobs that
// inflate to gigabytes, and a command that never ends would block the import or review without a message.
var GitTimeout = 5 * time.Minute

// Bounded is err, or a message naming the command and GitTimeout when ctx ran out first.
func Bounded(ctx context.Context, err error, what string) error {
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return sys.Errorf("%s timed out after %s", what, GitTimeout)
	}
	return err
}

// repoEnv are the variables that tie git to one repository. git sets them for a hook, a ! alias or rebase -x, and they
// outrank the -C that emu names every repository with.
var repoEnv = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX", "GIT_GRAFT_FILE", "GIT_SHALLOW_FILE",
	"GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_NAMESPACE"}

// DropGitEnv unsets repoEnv in this process, once, before it runs any git. git's configuration variables stay, and so
// does what emu sets for itself afterwards.
func DropGitEnv() error {
	var errs []error
	for _, name := range repoEnv {
		errs = append(errs, os.Unsetenv(name))
	}
	return errors.Join(errs...)
}

// Git runs git in repo and returns its stdout. ctx is the trace parent of its span; the command is bounded by
// GitTimeout, not by ctx's cancellation.
func Git(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GitTimeout)
	defer cancel()
	out, err := sys.OutputCmd(ctx, exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...))
	return string(out), Bounded(ctx, err, "git "+args[0])
}

// ErrOutputCap is wrapped by the error GitCapped returns when git printed more than its limit.
var ErrOutputCap = errors.New("output over the cap")

// GitCapped is Git for output that grows with the imported data: it keeps at most limit bytes of stdout and kills git
// at the first byte past that, so memory stays bounded however much git would print. what names the output in the
// error, which wraps ErrOutputCap.
func GitCapped(ctx context.Context, repo string, limit int, what string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	out := &sys.CapBuffer{Left: limit, OnOver: cancel}
	cmd.Stdout = out
	cmd.WaitDelay = 5 * time.Second
	s := sys.CmdSpan(ctx, cmd)
	err := cmd.Run()
	s.EndCmd(cmd, err)
	if out.Over {
		size := fmt.Sprintf("%d bytes", limit)
		if limit >= 1<<20 {
			size = fmt.Sprintf("%d MiB", limit>>20)
		}
		return "", fmt.Errorf("%s is over %s: %w", what, size, ErrOutputCap)
	}
	return string(out.Bytes()), Bounded(ctx, err, "git "+args[0])
}

// GitBounded is git on repo with hooks and fsmonitor off, killed after GitTimeout; the caller calls cancel once the
// command has finished and passes the error of Run, Start or Wait through Bounded(ctx, err, ...) with the returned
// context: Start fails too when the limit is already over.
func GitBounded(repo string, args ...string) (cmd *exec.Cmd, ctx context.Context, cancel context.CancelFunc) {
	ctx, cancel = context.WithTimeout(context.Background(), GitTimeout)
	cmd = exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = 5 * time.Second
	return cmd, ctx, cancel
}

// InitBorrowing makes dir a bare repository in host's object format that borrows host's objects through an
// alternate. The format is always named, so git's default (GIT_DEFAULT_HASH) does not decide it. Where host's history
// is cut, so is dir's.
func InitBorrowing(ctx context.Context, host, dir string) error {
	format, err := Git(ctx, host, "rev-parse", "--show-object-format")
	if err != nil {
		return fmt.Errorf("git rev-parse --show-object-format in %s: %w", host, err)
	}
	// --git-path gives the shared object directory in a linked worktree too.
	objects, err := Git(ctx, host, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return fmt.Errorf("git rev-parse --git-path objects in %s: %w", host, err)
	}
	if _, err := Git(ctx, dir, "init", "-q", "--bare", "--object-format="+strings.TrimSpace(format)); err != nil {
		return fmt.Errorf("git init %s: %w", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(strings.TrimSuffix(objects, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	cuts, err := shallowCommits(ctx, host)
	if err != nil || len(cuts) == 0 {
		return err
	}
	return appendFile(filepath.Join(dir, "shallow"), strings.Join(append(cuts, ""), "\n"))
}

// Path is the top-level directory of a git work tree: absolute, as git reports it. A linked worktree or
// a submodule is its own work tree and so its own RepoPath (and workspace).
type Path struct{ Root string }

// String is the path as git reported it.
func (r Path) String() string { return r.Root }

// parseTopLevel turns `git rev-parse --show-toplevel` output into a RepoPath.
func parseTopLevel(out string) (Path, error) {
	root := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(root) {
		return Path{}, sys.Errorf("git reported no work tree root: %q", out)
	}
	return Path{Root: root}, nil
}

// ResolveRepo is the git top-level directory containing arg, which may be any directory inside the work tree. ctx is
// the trace parent of the git it runs.
func ResolveRepo(ctx context.Context, arg string) (Path, error) {
	abs, err := filepath.Abs(arg)
	if err != nil {
		return Path{}, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return Path{}, sys.Errorf("no such directory: %s", abs)
	}
	out, err := sys.OutputCmd(ctx, exec.Command("git", "-C", abs, "rev-parse", "--show-toplevel"))
	if err != nil {
		return Path{}, sys.Errorf("not inside a git work tree: %s (run from a repo or pass its path)", abs)
	}
	return parseTopLevel(string(out))
}

// SlugClass is the glob/regexp bracket body of a slug's byte set.
const SlugClass = "A-Za-z0-9._-"

var slugBad = regexp.MustCompile("[^" + SlugClass + "]")

// Slug names everything a repo owns in the sandbox: its workspace and HOME (volumes emu-ws-<slug> and
// emu-home-<slug>, or the macOS VM store's clone) and refs/agent/<slug>/*. It is <basename>-<6 hex of
// sha1(realpath)> with bytes outside [A-Za-z0-9._-] replaced by "_", so it is always one path component and safe
// inside a volume name. A leading "." is replaced by "_" too: a workspace name is never hidden, and git refuses a ref
// component starting with ".". Each ".." becomes "._" because git refuses ".." anywhere in a ref name. The hash
// suffix keeps the component from ending in "." or ".lock".
type Slug struct{ S string }

// String is the slug text.
func (s Slug) String() string { return s.S }

// SlugOf is the slug of a work tree, from its real path.
func SlugOf(root Path) (Slug, error) {
	p, err := filepath.EvalSymlinks(root.String())
	if err != nil {
		return Slug{}, sys.Errorf("no such directory: %s", root)
	}
	return SlugFor(p), nil
}

func SlugFor(realpath string) Slug {
	sum := sha1.Sum([]byte(realpath)) //nolint:gosec
	return Slug{S: slugName(filepath.Base(realpath)) + "-" + hex.EncodeToString(sum[:])[:6]}
}

// slugName is a directory's base name restricted to slugClass, with no leading "." and no "..", so that
// refs/agent/<slugName>-<hex>/* is a valid ref name.
func slugName(base string) string {
	name := slugBad.ReplaceAllString(base, "_")
	if strings.HasPrefix(name, ".") {
		name = "_" + name[1:]
	}
	return strings.ReplaceAll(name, "..", "._")
}

// Route is where a repo's session runs.
type Route int

// The routes a session can take.
const (
	RouteLinux Route = iota // Docker container
	RouteApple              // macOS VM; Apple-platform code cannot build in a Linux container
)

// ParseRoute reads the policy route key: container or macos.
func ParseRoute(s string) (Route, error) {
	switch s {
	case "container":
		return RouteLinux, nil
	case "macos":
		return RouteApple, nil
	}
	return RouteLinux, sys.Errorf("must be \"container\" or \"macos\", got %q", s)
}

// appleMaxDepth is how many path components deep a marker may sit (repo root = 1).
const appleMaxDepth = 2

// xcodegenKey matches the top-level keys of an XcodeGen manifest. Indented keys do not count: other tools'
// project.yml (e.g. DigitalOcean Functions) nest `- name:` under `packages:`.
var xcodegenKey = regexp.MustCompile(`(?m)^(?:targets|name)[ \t]*:`)

// DetectRoute classifies a repo from its tracked file paths (slash-separated, relative to the root).
// readFile returns a tracked file's contents, or "" when unreadable. Markers are looked for within
// appleMaxDepth components, skipping node_modules.
func DetectRoute(tracked []string, readFile func(path string) string) Route {
	for _, p := range tracked {
		parts := strings.Split(p, "/")
		for i, name := range parts {
			if i >= appleMaxDepth {
				break
			}
			if name == "node_modules" {
				break
			}
			if isLeaf := i == len(parts)-1; isAppleMarker(name, isLeaf, func() string { return readFile(p) }) {
				return RouteApple
			}
		}
	}
	return RouteLinux
}

// isAppleMarker: Package.swift and project.yml are files; .xcodeproj/.xcworkspace are directories, which
// git only reports as a prefix of a tracked path. A project.yml counts only if it holds XcodeGen keys.
func isAppleMarker(name string, isLeaf bool, contents func() string) bool {
	switch {
	case !isLeaf:
		return strings.HasSuffix(name, ".xcodeproj") || strings.HasSuffix(name, ".xcworkspace")
	case name == "Package.swift":
		return true
	case name == "project.yml":
		return xcodegenKey.MatchString(contents())
	}
	return false
}

// TrackedFiles lists the paths git tracks in repo.
func TrackedFiles(ctx context.Context, repo string) ([]string, error) {
	out, err := sys.OutputCmd(ctx, exec.Command("git", "-C", repo, "ls-files", "-z"))
	if err != nil {
		return nil, sys.Errorf("git ls-files failed in %s", repo)
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// RouteOf is the edge around DetectRoute: tracked files only, so untracked or ignored files never route a
// repo to macOS.
func RouteOf(ctx context.Context, repo string) Route {
	files, err := TrackedFiles(ctx, repo)
	if err != nil {
		return RouteLinux
	}
	return DetectRoute(files, trackedReader(repo))
}

// trackedReader is readFile for DetectRoute and DetectLangs on the repo on disk (readTracked).
func trackedReader(repo string) func(string) string {
	return func(p string) string { return readTracked(filepath.Join(repo, filepath.FromSlash(p))) }
}

// maxRouteFile is the most RouteOf and BuildOf read of a tracked file.
const maxRouteFile = 1 << 20

// readTracked is the first maxRouteFile bytes of the regular file at path, or "" for anything else: a symlink (a
// merged agent branch or a repo from elsewhere can track one to a device or a huge file) is never followed.
func readTracked(path string) string {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRouteFile))
	if err != nil {
		return ""
	}
	return string(b)
}

// HasUncommitted reports whether the repo's working tree differs from HEAD.
func HasUncommitted(ctx context.Context, repo string) bool {
	out, err := sys.OutputCmd(ctx, exec.Command("git", "-C", repo, "status", "--porcelain"))
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

// CloneIdentity is the user.name and user.email a session's clone of repo commits with (D-631): agent and
// agent@localhost, or with host (policy host_git_identity) those git reads in repo, each agent's when git has none.
func CloneIdentity(ctx context.Context, repo string, host bool) (name, email string) {
	name, email = "agent", "agent@localhost"
	if host {
		name, email = gitConfigOr(ctx, repo, "user.name", name), gitConfigOr(ctx, repo, "user.email", email)
	}
	return name, email
}

// gitConfigOr returns a git config value or the fallback.
func gitConfigOr(ctx context.Context, repo, key, fallback string) string {
	out, err := sys.OutputCmd(ctx, exec.Command("git", "-C", repo, "config", key))
	if v := strings.TrimSpace(string(out)); err == nil && v != "" {
		return v
	}
	return fallback
}

// IncludePath is an --include value (or a policy include or context entry) that names something strictly inside
// the repo: relative, cleaned, with no ".." or ".git" component (any case; APFS is case-insensitive), and, once
// symlinks are followed, still inside the repo and clear of .git. tar archives this path as written, so it must not
// depend on later interpretation: recheck compares what the path reaches now with what was approved, right before
// tar runs.
type IncludePath struct {
	rel   string
	id    fileID // what rel resolved to when it was approved
	label string // where the path came from, for errors: "--include", "policy include", "policy context"
}

// String is the path as given, relative to the repo.
func (p IncludePath) String() string { return p.rel }

// fileID identifies a file system object by device, inode and type. Two lookups of one path that return different
// IDs reached different objects.
type fileID struct {
	dev, ino uint64
	kind     fs.FileMode // the type bits only
}

// idOf reads the identity from a stat result.
func idOf(fi fs.FileInfo) (fileID, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, sys.Errorf("no device and inode for %s", fi.Name())
	}
	return fileID{dev: uint64(st.Dev), ino: st.Ino, kind: fi.Mode().Type()}, nil
}

// includeDrift is the error for an include path that resolves to a different object than when it was approved.
func includeDrift(label, rel string, was, now fileID) error {
	if was != now {
		return sys.RefuseNoTry(fmt.Sprintf("%s %s now resolves to a different file than when it was checked; start the session again", label, rel))
	}
	return nil
}

// RecheckIncludes refuses ps if any no longer reaches what ParseIncludePath approved, or now escapes the repo
// through a symlink. Call it immediately before tar reads them: the window it leaves is the time of one lookup,
// not the time of a clone and a docker start.
func RecheckIncludes(root Path, ps []IncludePath) error {
	for _, p := range ps {
		now, err := resolveInclude(root, p.label, p.rel)
		if err != nil {
			return err
		}
		if err := includeDrift(p.label, p.rel, p.id, now); err != nil {
			return err
		}
	}
	return nil
}

func IncludeArgs(ps []IncludePath) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.rel
	}
	return out
}

// ParseIncludePaths parses every raw value against the repo; paths are relative to the repo root. label names
// where they came from in errors ("--include", "policy include").
func ParseIncludePaths(root Path, label string, raw []string) ([]IncludePath, error) {
	out := make([]IncludePath, 0, len(raw))
	for _, r := range raw {
		p, err := ParseIncludePath(root, label, r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ParseIncludePath parses one value against the repo; it must exist.
func ParseIncludePath(root Path, label, raw string) (IncludePath, error) {
	rel, err := cleanInclude(label, raw)
	if err != nil {
		return IncludePath{}, err
	}
	id, err := resolveInclude(root, label, rel)
	if err != nil {
		return IncludePath{}, err
	}
	return IncludePath{rel: rel, id: id, label: label}, nil
}

// DeniedContent is why p, an approved include or context path, carries a file a copy should not: its own path or
// anything below it has a name on home_seed's deny list or is a nested .git. "" when nothing does. Context refuses
// on it; include, the owner's explicit choice, only warns.
func DeniedContent(root Path, p IncludePath) (string, error) {
	if w := homeseed.DeniedName(p.rel); w != "" {
		return p.rel + ": " + w, nil
	}
	rel, why, err := homeseed.DeniedBelow(filepath.Join(root.String(), p.rel))
	if err != nil {
		return "", sys.Errorf("%s %s: %v", p.label, p.rel, err)
	}
	if why != "" {
		return filepath.Join(p.rel, rel) + ": " + why, nil
	}
	return "", nil
}

// Files are the regular files a copy of p carries, relative to the repo root; ok is false, and the list cut short, when
// they hold more than limit bytes in all.
func (p IncludePath) Files(root Path, limit int64) (files []string, ok bool, err error) {
	ok = true
	err = filepath.WalkDir(filepath.Join(root.String(), p.rel), func(file string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if limit -= fi.Size(); limit < 0 {
			ok = false
			return fs.SkipAll
		}
		rel, err := filepath.Rel(root.String(), file)
		files = append(files, rel)
		return err
	})
	if err != nil {
		return nil, false, sys.Errorf("%s %s: %v", p.label, p.rel, err)
	}
	return files, ok, nil
}

// ContextLabel names policy context paths in errors.
const ContextLabel = "policy context"

// ParseContextPaths parses the policy's context paths: include paths that are literal names (no glob characters,
// so each is its own gitignore pattern) and that the host repo does not track, since a context copy must never hide
// or overwrite a tracked change.
func ParseContextPaths(ctx context.Context, root Path, raw []string) ([]IncludePath, error) {
	out := make([]IncludePath, 0, len(raw))
	for _, r := range raw {
		if err := CheckContextName(r); err != nil {
			return nil, err
		}
		p, err := ParseIncludePath(root, ContextLabel, r)
		if err != nil {
			return nil, err
		}
		if w, err := DeniedContent(root, p); err != nil {
			return nil, err
		} else if w != "" {
			return nil, sys.Errorf("%s %s: %s\n  fix: list narrower paths", ContextLabel, p.rel, w)
		}
		tracked, err := Git(ctx, root.String(), "ls-files", "-z", "--", ":(literal)"+filepath.ToSlash(p.rel))
		if err != nil {
			return nil, sys.Errorf("%s %s: cannot list the repo's tracked files", ContextLabel, p.rel)
		}
		if tracked != "" {
			return nil, sys.Errorf("%s %s is tracked in %s; context is for untracked files only", ContextLabel, p.rel, root)
		}
		out = append(out, p)
	}
	return out, nil
}

// CheckContextName is the lexical rule for a context path beyond cleanInclude's: no glob or escape characters, no
// control characters and no trailing space, so "/"+path is a gitignore pattern that matches exactly that path.
func CheckContextName(raw string) error {
	if strings.ContainsAny(raw, "*?[\\") || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) ||
		strings.HasSuffix(raw, " ") {
		return sys.Errorf("%s %q: glob characters (* ? [ \\), control characters and a trailing space are refused", ContextLabel, raw)
	}
	_, err := cleanInclude(ContextLabel, raw)
	return err
}

// CheckIncludeName is the lexical half of ParseIncludePath, for checking a policy file before any repo is at hand.
func CheckIncludeName(label, raw string) error {
	_, err := cleanInclude(label, raw)
	return err
}

// ContextPatterns are the gitignore patterns that match exactly the policy's context paths, anchored at the root.
// They are lexical, so a path that no longer exists on the host still stays out of export and status. The policy
// parser has already refused names CheckContextName rejects; any left are skipped.
func ContextPatterns(raw []string) []string {
	var out []string
	for _, r := range raw {
		if CheckContextName(r) == nil {
			out = append(out, "/"+filepath.ToSlash(filepath.Clean(r)))
		}
	}
	return out
}

// Overlaps reports whether a and b name the same path or one lies inside the other.
func (p IncludePath) Overlaps(q IncludePath) bool {
	a, b := filepath.ToSlash(p.rel), filepath.ToSlash(q.rel)
	return strings.EqualFold(a, b) || strings.HasPrefix(strings.ToLower(a), strings.ToLower(b)+"/") ||
		strings.HasPrefix(strings.ToLower(b), strings.ToLower(a)+"/")
}

// resolveInclude follows symlinks in rel under the repo, requires the result to be strictly inside it and clear of
// .git, and returns the identity of what it reached.
func resolveInclude(root Path, label, rel string) (fileID, error) {
	realRoot, err := filepath.EvalSymlinks(root.String())
	if err != nil {
		return fileID{}, err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(realRoot, rel))
	if err != nil {
		return fileID{}, sys.Errorf("%s: %s does not exist", label, filepath.Join(root.String(), rel))
	}
	inside, err := filepath.Rel(realRoot, resolved)
	if err != nil || inside == "." || escapesOrHasGit(inside) {
		return fileID{}, sys.Errorf("%s must be a path inside the repo, not through symlinks or .git: %s", label, rel)
	}
	fi, err := os.Lstat(resolved)
	if err != nil {
		return fileID{}, err
	}
	return idOf(fi)
}

// cleanInclude is the lexical half of ParseIncludePath: it returns the cleaned relative path or an error.
func cleanInclude(label, raw string) (string, error) {
	bad := sys.Errorf("%s must be a path inside the repo: %q", label, raw)
	if raw == "" || strings.ContainsRune(raw, 0) || filepath.IsAbs(raw) {
		return "", bad
	}
	rel := filepath.Clean(raw)
	if rel == "." || escapesOrHasGit(rel) {
		return "", bad
	}
	return rel, nil
}

// escapesOrHasGit reports whether a cleaned relative path leaves its root or has a .git component.
func escapesOrHasGit(rel string) bool {
	for _, c := range strings.Split(filepath.ToSlash(rel), "/") {
		if c == ".." || strings.EqualFold(c, ".git") {
			return true
		}
	}
	return false
}

var slugShape = regexp.MustCompile(`^[A-Za-z0-9._-]+-[0-9a-f]{6}$`)

// ParseSlug accepts a workspace name of the shape SlugOf produces, as found on disk or named on the command line.
func ParseSlug(s string) (Slug, error) {
	if !slugShape.MatchString(s) {
		return Slug{}, sys.Errorf("not a workspace name: %q", s)
	}
	return Slug{S: s}, nil
}

// shallowRoots starts the identity of a shallow clone, whose ids are the commits its history is cut at.
const shallowRoots = "shallow:"

// RootCommits is the identity of the repository at root, as opposed to the path it sits at: the ids of its root
// commits (git rev-list --max-parents=0 HEAD), sorted and comma-joined. A repo with no commit has none, and an
// empty identity is refused. In a shallow clone git lists the commits its history is cut at as roots. They change when
// it is deepened or cut anew, so that identity says so (shallowRoots) and CheckIdentity compares it otherwise (D-760).
func RootCommits(ctx context.Context, root string) (string, error) {
	kind := ""
	if out, err := Git(ctx, root, "rev-parse", "--is-shallow-repository"); err == nil && strings.TrimSpace(out) == "true" {
		kind = shallowRoots
	}
	out, err := Git(ctx, root, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		return "", sys.Errorf("cannot read the root commits of %s (a repo with no commit cannot be seeded)", root)
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return "", sys.Errorf("%s has no root commit", root)
	}
	sort.Strings(ids)
	return kind + strings.Join(ids, ","), nil
}

// sameHistory reports whether the repo at root, whose RootCommits are current, is the one recorded names: the same root
// commits, or, when either comes from a shallow clone, a repo that holds each recorded commit.
func sameHistory(ctx context.Context, root, recorded, current string) bool {
	if recorded == current {
		return true
	}
	ids, was := strings.CutPrefix(recorded, shallowRoots)
	if !was && !strings.HasPrefix(current, shallowRoots) {
		return false
	}
	for id := range strings.SplitSeq(ids, ",") {
		if !ObjectID.MatchString(id) {
			return false
		}
		if _, err := Git(ctx, root, "cat-file", "-e", id+"^{commit}"); err != nil {
			return false
		}
	}
	return true
}

// CheckIdentity compares what a workspace of slug recorded (the path it was seeded from and its RootCommits) with
// the repo now at root, whose RootCommits are current. adopt reports a workspace seeded before identities were recorded
// (recorded is ""): it takes the current repo's identity. A different identity is refused.
func CheckIdentity(ctx context.Context, slug Slug, recordedRepo, recorded, root, current string) (adopt bool, err error) {
	if recorded == "" {
		return true, nil
	}
	if sameHistory(ctx, root, recorded, current) {
		return false, nil
	}
	if strings.HasPrefix(current, shallowRoots) {
		return false, sys.Refuse(fmt.Sprintf("workspace %s was seeded from %s, whose history this shallow clone does not hold\n"+
			"  a different repository needs emu rm %s or emu run --fresh; the same one needs its history", slug, recordedRepo, slug),
			"git -C "+sys.ShellQuote(root)+" fetch --unshallow")
	}
	return false, sys.Refuse(fmt.Sprintf("workspace %s was seeded from %s, a different repository\n  emu rm %s deletes the old workspace; emu run --fresh re-clones", slug, recordedRepo, slug),
		"emu rm "+slug.String())
}
