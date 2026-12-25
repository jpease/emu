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
	m := "synced " + src.BundleRef() + " to " + src.HostRef() + " in the workspace; the agent merges it with: git merge " + src.HostRef()
	if reset != "" {
		m = "synced " + src.BundleRef() + " to " + src.HostRef() + " in the workspace and reset its checked-out branch to " + reset
	}
	if src.Base() != "" {
		m += "; base refs/heads/" + src.Base() + " refreshed as " + src.BaseRef()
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
	return fmt.Sprintf("the session was killed for exceeding its memory cap (--mem %s, which includes swap); raise it with %s", mem, raise)
}
