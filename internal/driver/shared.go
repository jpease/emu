package driver

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// TarPaths writes paths, rechecked against what was approved, to <temp dir>/name and returns the directory; an
// empty list leaves it without the tar. The caller removes the directory.
func TarPaths(c *config.Config, ctx context.Context, root repo.Path, prefix config.TempKind, name string, paths []repo.IncludePath) (string, error) {
	dir, err := c.MkTemp(prefix, 0o755)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return dir, nil
	}
	if err := repo.RecheckIncludes(root, paths); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	tar := sys.CmdContext(ctx, "tar", append([]string{"--no-xattrs", "-C", root.String(), "-cf", dir + "/" + name, "--"}, repo.IncludeArgs(paths)...)...)
	tar.Env = append(os.Environ(), "COPYFILE_DISABLE=1")
	if sys.RunCmd(ctx, tar) != nil {
		_ = os.RemoveAll(dir)
		return "", sys.Errorf("tar failed")
	}
	if err := os.Chmod(dir+"/"+name, 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// BuildSizeWarning is the --max-build warning for a workspace whose build output and caches take size, or "" when
// that is within limit.
func BuildSizeWarning(slug repo.Slug, size, limit sys.Size) string {
	if size <= limit {
		return ""
	}
	return fmt.Sprintf("build output and caches of %s take %s, above --max-build %s\n  adding --caches also deletes its HOME dependency caches\n%s",
		slug, size, limit, sys.TryLine("emu clean "+slug.String()))
}

// What 1 GiB of stored HOME adds to a macOS VM session, as measured in docs/measurements/session-start-baseline.md: about 7 s
// for a few large files (start and end together), about 29 s for many small ones (the start's push).
const (
	homeSecondsPerGiBLarge = 7
	homeSecondsPerGiBSmall = 29
)

// HomeSizeWarning is the --max-home warning for a stored home.tar of size, or "" when it is within limit or the limit
// is 0 (off).
func HomeSizeWarning(slug repo.Slug, size, limit sys.Size) string {
	if limit <= 0 || size <= limit {
		return ""
	}
	secs := func(perGiB int64) int64 { return (int64(size)*perGiB + int64(sys.GiB)/2) / int64(sys.GiB) }
	return fmt.Sprintf("the stored HOME (home.tar) of %s is %s, above --max-home %s\n  it adds about %d to %d s to every session (%d to %d s per GiB, by file size)\n  policy home_exclude leaves dependency caches out of it, and this removes them:\n%s",
		slug, size, limit, secs(homeSecondsPerGiBLarge), secs(homeSecondsPerGiBSmall), homeSecondsPerGiBLarge, homeSecondsPerGiBSmall, sys.TryLine("emu clean --caches "+slug.String()))
}

// ParseKiB reads the one line of KiB a size script prints.
func ParseKiB(out string) (sys.Size, error) {
	s := strings.TrimSpace(out)
	n, err := strconv.ParseInt(s, 10, 64)
	if !sys.Digits.MatchString(s) || err != nil || n > int64(sys.TiB/1024) {
		return 0, sys.Errorf("unexpected size output: %q", out)
	}
	return sys.Size(n) * 1024, nil
}

// SyncedMessage tells the owner where the host's commits landed: nothing in the workspace moves, unless the sync reset
// the checked-out branch to commit reset ("" for none).
func SyncedMessage(src repo.SeedSource, reset string) string {
	m := "synced " + src.BundleRef() + " to " + src.HostRef() + " in the workspace\n  the agent merges it with: git merge " + src.HostRef()
	if reset != "" {
		m = "synced " + src.BundleRef() + " to " + src.HostRef() + " in the workspace\n  its checked-out branch is reset to " + reset
	}
	if src.Base() != "" {
		m += "\n  base refs/heads/" + src.Base() + " refreshed as " + src.BaseRef()
	}
	return m
}

// RetryUntil calls f until it succeeds or done is closed, waiting every between attempts.
func RetryUntil(done <-chan struct{}, every time.Duration, f func() error) {
	for f() != nil {
		select {
		case <-time.After(every):
		case <-done:
			return
		}
	}
}

// MemKilledMessage is what emu run prints, on every container backend, when the session was killed for exceeding
// its memory cap mem; raise says how to give the next session more.
func MemKilledMessage(mem sys.Mem, raise string) string {
	return fmt.Sprintf("session killed: over its memory cap (--mem %s, swap included)\n  raise it with %s", mem, raise)
}

// SeedSource is what a seed of s clones from its repo, with a note of the uncommitted changes and untracked files that
// stay out. done removes the temporary commit of the uncommitted changes (SeedSpec.WorkCommit) once the seed is
// bundled.
func SeedSource(ctx context.Context, c *config.Config, s SeedSpec) (src repo.SeedSource, done func(), err error) {
	src, u, done, err := seedSource(ctx, c, s)
	if err != nil {
		return repo.SeedSource{}, nil, err
	}
	if s.WorkCommit == nil {
		if root := s.Root.String(); repo.HasUncommitted(ctx, root) {
			hint := ""
			if s.Branch == nil { // --uncommitted takes no --branch, and a task always has one
				hint = "\n  --uncommitted seeds those to tracked files"
			}
			sys.Note("uncommitted changes are not cloned: %s%s", root, hint)
		}
		return src, done, nil
	}
	*s.WorkCommit = u.Commit
	if len(u.Staged) > 0 {
		sys.Note("files with a git filter are seeded as staged; edits not staged are not cloned\n%s", pathLines(u.Staged))
	}
	if len(u.Untracked) > 0 {
		sys.Note("untracked files are not cloned; git add one, or name it with --include\n%s", pathLines(u.Untracked))
	}
	return src, done, nil
}

// CheckSeed refuses what a seed of s would refuse of its repo now: a branch the repo lacks, uncommitted changes that
// cannot be seeded, and a history s.Check refuses. It makes no clone.
func CheckSeed(ctx context.Context, c *config.Config, s SeedSpec) error {
	src, _, done, err := seedSource(ctx, c, s)
	if err != nil {
		return err
	}
	defer done()
	return repo.CheckSeed(ctx, s.Root.String(), src)
}

// seedSource is SeedSource without its notes. u is what it took of the uncommitted changes.
func seedSource(ctx context.Context, c *config.Config, s SeedSpec) (src repo.SeedSource, u repo.Uncommitted, done func(), err error) {
	root := s.Root.String()
	if src, err = repo.ResolveSeedSource(ctx, root, s.Branch); err != nil {
		return src, u, nil, err
	}
	if src, err = src.WithBaseFrom(ctx, root, s.Base, s.BaseFrom); err != nil {
		return src, u, nil, err
	}
	src = src.WithDepth(s.Depth, "").WithCheck(s.Check)
	if s.WorkCommit == nil {
		return src, u, func() {}, nil
	}
	dir, err := c.MkTemp(config.TempSeed, 0o700)
	if err != nil {
		return src, u, nil, err
	}
	done = func() { _ = os.RemoveAll(dir) }
	if src, u, err = src.WithUncommitted(ctx, root, dir); err != nil {
		done()
	}
	return src, u, done, err
}

// pathLines is the first of paths, a line each, and how many more there are.
func pathLines(paths []string) string {
	const most = 5
	var b strings.Builder
	for _, p := range paths[:min(len(paths), most)] {
		b.WriteString("  " + sys.SanitizeLine(p) + "\n")
	}
	if n := len(paths) - most; n > 0 {
		fmt.Fprintf(&b, "  and %d more\n", n)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
