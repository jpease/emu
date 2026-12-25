package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// materializeAssets writes the files embedded in the binary to base/<digest of their content> and returns that
// directory: docker compose and sudo need them on disk. Every call compares each entry with the embedded tree: a file
// that differs in content, type or mode is rewritten, a directory that is not a real 0755 directory is replaced, and an
// entry that is not embedded is removed, so what compose reads and what install.sh copies is the embedded tree. A
// process running as the owner can still change a file after the call returns; the directory is not a trust boundary
// against the owner. docker build does not read it (see docker.HelperImage.Build).
// Content that starts with #! is written executable (install.sh, the helpers); install.sh sets installed modes itself.
func materializeAssets(fsys fs.FS, base string) (string, error) {
	sum, err := AssetDigest(fsys)
	if err != nil {
		return "", err
	}
	if err := holdAssets(base, sum); err != nil {
		return "", err
	}
	dir := filepath.Join(base, sum)
	want := map[string]bool{dir: true}
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		want[dst] = true
		if d.IsDir() {
			return ensureDir(dst)
		}
		want, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if bytes.HasPrefix(want, []byte("#!")) {
			mode = 0o755
		}
		if st, err := os.Lstat(dst); err == nil && st.Mode().IsRegular() && st.Mode().Perm() == mode {
			if have, err := os.ReadFile(dst); err == nil && bytes.Equal(have, want) {
				return nil
			}
		}
		return WriteAtomic(dst, want, mode)
	})
	if err != nil {
		return "", err
	}
	if err := pruneExtras(dir, want); err != nil {
		return "", err
	}
	// A directory that cannot be removed now is tried again at the next extraction, so this does not fail the command.
	_ = pruneSuperseded(base, sum)
	return dir, nil
}

// assetLockExt names the lock file of a digest directory: base/<digest>.lock. A process that extracted <digest> holds
// it shared until it exits (the kernel drops the lock when the process is killed), so the directory is in use for as
// long as the lock is held.
const assetLockExt = ".lock"

// assetHolds are the locks this process holds, by path. They are never closed: the process uses the directory until
// it exits.
var assetHolds struct {
	sync.Mutex
	held map[string]*os.File
}

// holdAssets locks the lock file of digest sum under base shared for the life of the process, before the directory is
// written. A pruner holds it exclusively only while it removes the directory, so this waits at most that long; the
// directory is then written again by the caller. The lock file is removed with its directory, so the path is checked
// to still name the locked file.
func holdAssets(base, sum string) error {
	p := filepath.Join(base, sum+assetLockExt)
	assetHolds.Lock()
	defer assetHolds.Unlock()
	if assetHolds.held[p] != nil {
		return nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	for {
		f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return permissionHint(err, p, base, pathOwner, os.Getuid())
		}
		if err := flock(f, syscall.LOCK_SH); err != nil {
			_ = f.Close()
			return err
		}
		a, aerr := f.Stat()
		b, berr := os.Stat(p)
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			if assetHolds.held == nil {
				assetHolds.held = map[string]*os.File{}
			}
			assetHolds.held[p] = f
			return nil
		}
		_ = f.Close()
	}
}

// pathOwner is the name of the user that owns path, or "" when that cannot be told.
func pathOwner(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	u, err := user.LookupId(strconv.Itoa(int(sys.Uid)))
	if err != nil {
		return strconv.Itoa(int(sys.Uid))
	}
	return u.Username
}

// permissionHint is err unchanged unless it is a permission error on the lock at lock. Then it names who owns the
// lock (or, when it does not exist yet, base) and the chown that gives base back to uid: a run of emu as root, or
// under sudo, leaves root-owned files there.
func permissionHint(err error, lock, base string, owner func(string) string, uid int) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	at := lock
	who := owner(lock)
	if who == "" {
		at, who = base, owner(base)
	}
	if who == "" {
		return err
	}
	me := strconv.Itoa(uid)
	if u, uerr := user.LookupId(me); uerr == nil {
		me = u.Username
	}
	return fmt.Errorf("%w\n%s is owned by %s, not by you (%s); an earlier run of emu as that user left it.\n%s",
		err, at, who, me, sys.TryLine("sudo chown -R "+me+" "+base))
}

// flock locks f as how says, retrying when a signal interrupts it.
func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			return err
		}
	}
}

// pruneSuperseded removes the digest directories under base, other than keep, that no process holds. Every emu build
// whose embedded assets differ extracts into a directory of its own; without this they pile up. A directory held by a
// running process (an older emu still in a session, or this process) is left. Entries whose names are not a digest
// are not emu's and are left alone.
func pruneSuperseded(base, keep string) error {
	ents, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range ents {
		if n := e.Name(); e.IsDir() && n != keep && isAssetDigest(n) {
			errs = append(errs, removeUnusedAssets(base, n))
		}
	}
	return errors.Join(errs...)
}

// removeUnusedAssets removes base/<sum> and its lock file when no process holds the lock.
func removeUnusedAssets(base, sum string) error {
	lock := filepath.Join(base, sum+assetLockExt)
	f, err := os.OpenFile(lock, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil // in use
		}
		return err
	}
	if err := os.RemoveAll(filepath.Join(base, sum)); err != nil {
		return err
	}
	return os.Remove(lock)
}

// isAssetDigest reports whether name has the form AssetDigest returns: 16 lowercase hex digits.
func isAssetDigest(name string) bool {
	if len(name) != 16 {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ensureDir makes dir a real directory of mode 0755 (not a symlink, not wider), replacing anything else.
func ensureDir(dir string) error {
	st, err := os.Lstat(dir)
	if err == nil && st.IsDir() {
		if st.Mode().Perm() == 0o755 {
			return nil
		}
		return os.Chmod(dir, 0o755)
	}
	if err == nil {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		// Another emu process (two commands started together) may have made it since the Lstat above.
		if st, serr := os.Lstat(dir); !errors.Is(err, fs.ErrExist) || serr != nil || !st.IsDir() {
			return err
		}
	}
	return os.Chmod(dir, 0o755)
}

// pruneExtras removes everything under root that is not in keep. WriteAtomic's staging files are left alone: another
// emu process may be writing one.
func pruneExtras(root string, keep map[string]bool) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if keep[p] {
			return nil
		}
		if n := d.Name(); strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".tmp") {
			return nil
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

// AssetDigest names a set of assets by its content: paths and bytes, in WalkDir's lexical order.
func AssetDigest(fsys fs.FS) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		h.Write([]byte(path.Clean(p)))
		h.Write([]byte{0})
		h.Write(b)
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// WriteAtomic replaces dst with content and mode through a rename, so a concurrent reader sees the old or the new file.
// The content is synced before the rename (otherwise a power loss can leave dst renamed and empty) and the directory
// after it (otherwise the power loss can drop the rename itself). A directory sync that fails returns its error with
// dst already in place: the write landed but is not known durable. The cost is about 4-5 ms per call.
func WriteAtomic(dst string, content []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := f.Write(content)
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if err := firstErr(werr, cerr, os.Chmod(f.Name(), mode)); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

// syncDir fsyncs the directory dir so a rename in it survives a power loss. A filesystem that cannot sync a
// directory is not an error: see dirSyncUnsupported.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	serr := d.Sync()
	cerr := d.Close()
	if serr != nil && !dirSyncUnsupported(serr) {
		return serr
	}
	return cerr
}

// dirSyncUnsupported reports whether err says the filesystem has no directory fsync: EINVAL (some FUSE and network
// mounts), ENOTSUP/EOPNOTSUPP and ENOSYS. Go's os.Root and common atomic-write libraries ignore the same set; every
// other error, EIO above all, means the rename may not be durable and is returned.
func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS)
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
