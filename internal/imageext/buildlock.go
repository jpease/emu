package imageext

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// LockDir is where the per-extension build locks live, under the emu temp directory tmpDir (the directory the
// workspace locks use).
func LockDir(tmpDir string) string { return filepath.Join(tmpDir, "locks") }

// buildLockPath is the lock file of extension n's staging tag.
func buildLockPath(lockDir string, n Name) string {
	return filepath.Join(lockDir, "image-build-"+string(n)+".lock")
}

// lockStaging takes n's build lock without waiting: an exclusive flock that `emu build n` holds from before it
// removes a stale staging tag until its own ends, and that a base build (`emu build base`, `all` or `refresh`) holds
// while it removes one, so the two never act on a tag together. The kernel drops it with its holder, however the
// holder dies. ok is false when another process holds it.
func lockStaging(lockDir string, n Name) (release func(), ok bool, err error) {
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(buildLockPath(lockDir, n), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() { _ = f.Close() }, true, nil
}

// LockBuild takes n's build lock (lockStaging) for a build of n, refusing when another build of n holds it.
func LockBuild(lockDir string, n Name) (release func(), err error) {
	release, ok, err := lockStaging(lockDir, n)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sys.Errorf("another emu build %s is running; wait for it to finish", n)
	}
	return release, nil
}

// stagingHeld reports whether a build of n holds its lock now. It never creates the lock file: a tag nobody ever
// locked is not held. An unreadable lock counts as not held.
func stagingHeld(lockDir string, n Name) bool {
	f, err := os.Open(buildLockPath(lockDir, n))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// stagingName is the extension a staging tag (StagingTag: "emu-NAME:building" in the default instance) belongs to.
func stagingName(ref string) Name {
	return Name(strings.TrimSuffix(strings.TrimPrefix(ref, repoPrefix()), ":"+StagingTagName))
}
