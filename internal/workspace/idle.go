package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// LiveError says a repo's workspace is in use, so nothing may start on it, reset it or delete it.
type LiveError struct {
	Slug     repo.Slug
	Sessions []string // running containers labelled with the slug; empty when only the workspace lock is held
}

func (e LiveError) Error() string { return e.refusal().Error() }

// Unwrap is the refusal LiveError reports, so errors.As finds it.
func (e LiveError) Unwrap() error { return e.refusal() }

// refusal names emu ls, which lists the running containers, as the place to see what holds the workspace.
func (e LiveError) refusal() sys.Refusal {
	if len(e.Sessions) == 0 {
		return sys.Refusal{What: fmt.Sprintf("workspace %s is in use by another emu command; wait for it to finish", e.Slug), Try: "emu ls"}
	}
	names := make([]string, len(e.Sessions))
	for i, s := range e.Sessions {
		names[i] = sys.SanitizeLine(s)
	}
	return sys.Refusal{What: fmt.Sprintf("workspace %s has a running session (%s); exit it first", e.Slug, strings.Join(names, ", ")), Try: "emu ls"}
}

// Lock is an exclusive advisory lock on one repo's workspace, held by the emu
// command that is starting, resetting or deleting it. It is a flock on a file under TmpDir, so the kernel drops it
// when the holder dies, however it dies. It is per repo, not per route.
type Lock struct {
	slug repo.Slug
	f    *os.File
}

// lockOutcome is the decision for a non-blocking flock attempt that failed with err.
func lockOutcome(slug repo.Slug, err error) error {
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return LiveError{Slug: slug}
	}
	return fmt.Errorf("cannot lock workspace %s: %w", slug, err)
}

func lockPath(c *config.Config, slug repo.Slug) string {
	return filepath.Join(c.TmpDir, "locks", slug.String()+".lock")
}

// LockedSlugs are the slugs with a lock file, held or not: every workspace an emu command of this instance has locked
// since TmpDir was last cleared.
func LockedSlugs(c *config.Config) ([]repo.Slug, error) {
	entries, err := os.ReadDir(filepath.Join(c.TmpDir, "locks"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var slugs []repo.Slug
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".lock"); ok {
			if s, err := repo.ParseSlug(name); err == nil {
				slugs = append(slugs, s)
			}
		}
	}
	return slugs, nil
}

// LockWorkspace takes slug's lock without waiting, and writes the holder's pid into the lock file for LockHolder.
func LockWorkspace(c *config.Config, slug repo.Slug) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath(c, slug)), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath(c, slug), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, lockOutcome(slug, err)
	}
	if f.Truncate(0) == nil { // best effort: only emu quarantine reads it
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	return &Lock{slug: slug, f: f}, nil
}

// LockHolder is the pid of the emu command holding slug's lock (an emu run's session, an import); 0 when the lock is
// free or its holder is not known. The kernel drops the lock with its holder, so a pid read while the lock is held
// is a live process's.
func LockHolder(c *config.Config, slug repo.Slug) (int, error) {
	f, err := os.Open(lockPath(c, slug))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err == nil {
		return 0, nil // free: nobody holds it exclusively
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		return 0, err
	}
	b, err := os.ReadFile(lockPath(c, slug))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return 0, nil
	}
	return pid, nil
}

func (l *Lock) Release() { _ = l.f.Close() }

// Idle is proof that nothing is using a repo's workspace: the caller holds its lock and no running container
// carries its label. Destructive operations take one, so they cannot be reached without the check. Only
// proveIdle constructs it. The proof lasts as long as the lock.
type Idle struct{ Slug repo.Slug }

// ProveIdle decides from the held lock and the running containers labelled with its slug.
func ProveIdle(l *Lock, live []string) (Idle, error) {
	if len(live) > 0 {
		return Idle{}, LiveError{Slug: l.slug, Sessions: live}
	}
	return Idle{Slug: l.slug}, nil
}

// GitDirLock serializes imports into one git directory (docs/design/host-tasks.md section 4.3), and emu land with them
// (TryLockGitDir): each workspace's lock lets several task workspaces of a repo, and the workspaces of its linked
// worktrees, import at once, and each import fetches into a quarantine object directory, moves the objects in and
// writes refs in the same git directory.
type GitDirLock struct{ f *os.File }

// Release lets the next import into the git directory go ahead.
func (l *GitDirLock) Release() { _ = l.f.Close() }

// LockGitDir takes the lock of the git directory root's work tree uses (its common directory, shared by its linked
// worktrees), waiting for an import holding it to finish and saying so on stderr.
func LockGitDir(c *config.Config, root repo.Path) (*GitDirLock, error) {
	l, err := lockGitDir(c, root, false)
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return l, err
	}
	sys.Info("waiting for another import into %s to finish", root)
	return lockGitDir(c, root, true)
}

// lockGitDir takes root's git directory lock; without wait a held lock is syscall.EWOULDBLOCK.
func lockGitDir(c *config.Config, root repo.Path, wait bool) (*GitDirLock, error) {
	out, err := repo.Git(context.Background(), root.String(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, sys.Errorf("cannot find the git directory of %s", root)
	}
	dir, err := filepath.EvalSymlinks(strings.TrimSpace(out))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(dir))
	f, err := lockFile(filepath.Join(c.TmpDir, "locks", "gitdir", hex.EncodeToString(sum[:8])+".lock"), wait)
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
		return nil, fmt.Errorf("cannot lock the git directory %s: %w", dir, err)
	}
	return &GitDirLock{f: f}, nil
}

// TryLockGitDir is LockGitDir without the wait, for emu land: while an import or another landing holds root's git
// directory lock it refuses at once instead of waiting.
func TryLockGitDir(c *config.Config, root repo.Path) (*GitDirLock, error) {
	l, err := lockGitDir(c, root, false)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, sys.Refuse(fmt.Sprintf("an import or a landing into %s is running; wait for it to finish", root), "emu land "+sys.ShellQuote(root.String()))
	}
	return l, err
}
