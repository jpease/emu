package login

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// The store's files.
const (
	storesDir  = "logins"          // under the state directory: one directory per tool
	credFile   = "credential.json" // the provider's login, refresh token included
	pinFile    = "account"         // the account the login was made for, recorded from what the provider returned
	lockFile   = "lock"            // flock'd while a login, a refresh or a removal runs
	maxStorage = 1 << 20           // a store file is a few KiB; anything larger is refused unread
)

// Store is one tool's login store, $EMU_STATE/logins/<tool>: owner-only, never mounted into a session or copied into
// a guest. Every read refuses a symlink, a hard-linked file and anything another user owns or could read, and every
// write goes to a temp file in the store that is renamed over the old one, so a failed write leaves the old file.
type Store struct {
	dir string
	uid int
}

// Open is tool's store under stateDir. It touches nothing.
func Open(stateDir, tool string) Store {
	return Store{dir: filepath.Join(stateDir, storesDir, tool), uid: os.Getuid()}
}

// Dir is the store's directory.
func (s Store) Dir() string { return s.dir }

// ensureDir creates the store's directories, owner-only, and checks them.
func (s Store) ensureDir() error {
	for _, d := range []string{filepath.Dir(s.dir), s.dir} {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return s.checkDir()
}

// checkDir refuses a store directory, or its parent, that is a symlink, not a directory, not the owner's, or open to
// group or others.
func (s Store) checkDir() error {
	for _, d := range []string{filepath.Dir(s.dir), s.dir} {
		fi, err := os.Lstat(d)
		if err != nil {
			return err
		}
		if err := s.checkOwned(d, fi, fs.ModeDir); err != nil {
			return err
		}
	}
	return nil
}

// checkOwned refuses fi (path's Lstat or Fstat) unless it is of type want (fs.ModeDir, or 0 for a regular file),
// owned by the store's user, with no group or other permission bits, and, for a file, a single link.
func (s Store) checkOwned(path string, fi fs.FileInfo, want fs.FileMode) error {
	kind := "regular file"
	if want == fs.ModeDir {
		kind = "directory"
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return s.symlinkError(path)
	case fi.Mode().Type() != want:
		return sys.Errorf("%s is not a %s; the login store refuses it", path, kind)
	case fi.Mode().Perm()&0o077 != 0:
		return sys.Errorf("%s is open to other users (mode %o); the login store must be the owner's alone", path, fi.Mode().Perm())
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return sys.Errorf("%s: cannot read its owner", path)
	}
	if int(st.Uid) != s.uid {
		return sys.Errorf("%s belongs to another user; the login store refuses it", path)
	}
	if want == 0 && st.Nlink != 1 {
		return sys.Errorf("%s has %d links; the login store refuses a hard-linked file", path, st.Nlink)
	}
	return nil
}

// symlinkError refuses the symbolic link at path and names what replaces it.
func (s Store) symlinkError(path string) error {
	return sys.Errorf("%s is a symbolic link; the login store refuses it. Remove the link, then log in again\n%s",
		path, sys.TryLine("rm "+sys.ShellQuote(path)+" && emu login add "+filepath.Base(s.dir)))
}

// Exists reports whether the store holds a login. A symlink or other refused entry is an error, not an absence.
func (s Store) Exists() (bool, error) {
	if _, err := os.Lstat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := s.checkDir(); err != nil {
		return false, err
	}
	_, err := os.Lstat(filepath.Join(s.dir, credFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Unfinished reports whether a login was started and not finished: omp's database is there, refresh token and all,
// and credential.json is not.
func (s Store) Unfinished() (bool, error) {
	if has, err := s.Exists(); err != nil || has {
		return false, err
	}
	_, err := os.Lstat(filepath.Join(s.dir, ompAgentDir, ompDB))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Read is the stored login. It is fs.ErrNotExist (wrapped) when there is none.
func (s Store) Read() ([]byte, error) {
	if err := s.checkDir(); err != nil {
		return nil, err
	}
	return s.readFile(credFile)
}

// Pin is the account the login was made for.
func (s Store) Pin() (string, error) {
	b, err := s.readFile(pinFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// readFile reads one of the store's files without following a symlink, after checking what it opened.
func (s Store) readFile(name string) ([]byte, error) {
	p := filepath.Join(s.dir, name)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, s.symlinkError(p)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := s.checkOwned(p, fi, 0); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStorage+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxStorage {
		return nil, sys.Errorf("%s is larger than %d bytes; the login store refuses it", p, maxStorage)
	}
	return b, nil
}

// writeCred replaces the stored login with b.
func (s Store) writeCred(b []byte) error { return s.writeFile(credFile, b) }

// writePin records the account the login belongs to.
func (s Store) writePin(account string) error { return s.writeFile(pinFile, []byte(account+"\n")) }

// writeFile replaces one of the store's files atomically: b goes to a new temp file in the store (created exclusively,
// never through a symlink), is synced and renamed over the old file, and the directory is synced. The old file must be
// absent or a regular file of the owner's with one link: a symlink there is refused, so a write never lands outside the
// store. Any failure removes the temp file and leaves the old file as it was.
func (s Store) writeFile(name string, b []byte) (err error) {
	if err := s.checkDir(); err != nil {
		return err
	}
	dst := filepath.Join(s.dir, name)
	if fi, err := os.Lstat(dst); err == nil {
		if err := s.checkOwned(dst, fi, 0); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, f, err := s.createTemp(name)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	_, werr := f.Write(b)
	serr := f.Sync()
	if cerr := f.Close(); werr == nil && serr == nil {
		werr = cerr
	}
	if werr != nil || serr != nil {
		return errors.Join(werr, serr)
	}
	if err := rename(tmp, dst); err != nil {
		return err
	}
	return syncDir(s.dir)
}

// rename is os.Rename; a test makes it fail.
var rename = os.Rename

// createTemp creates an owner-only temp file for name in the store, exclusively and without following a symlink.
func (s Store) createTemp(name string) (string, *os.File, error) {
	var r [8]byte
	if _, err := rand.Read(r[:]); err != nil {
		return "", nil, err
	}
	tmp := filepath.Join(s.dir, "."+name+".tmp-"+hex.EncodeToString(r[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", nil, err
	}
	return tmp, f, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// lock takes the store's exclusive lock, waiting for it: one login, refresh or removal of the store at a time, across
// every emu process of the owner. The lock file is opened without following a symlink and checked like the others.
func (s Store) lock() (func(), error) {
	if err := s.checkDir(); err != nil {
		return nil, err
	}
	p := filepath.Join(s.dir, lockFile)
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, syscall.ELOOP) {
		return nil, sys.Errorf("%s is a symbolic link; the login store refuses it", p)
	}
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil {
		err = s.checkOwned(p, fi, 0)
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", p, err)
	}
	return func() { _ = f.Close() }, nil
}

// remove deletes the store's files and directory. Only the names the store writes are removed, each without following
// a symlink (os.Remove removes a link itself; os.RemoveAll removes a symlinked directory's link, not its target), and
// the directory only once empty. omp's agent directory and HOME (omp.go) go whole: omp writes them.
func (s Store) remove() error {
	if err := s.checkDir(); err != nil {
		return err
	}
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		n := e.Name()
		p := filepath.Join(s.dir, n)
		switch {
		case n == credFile || n == pinFile || n == lockFile || strings.HasPrefix(n, "."+credFile+".tmp-") || strings.HasPrefix(n, "."+pinFile+".tmp-"):
			err = os.Remove(p)
		case n == ompAgentDir || n == ompHomeDir:
			err = os.RemoveAll(p)
		}
		if err != nil {
			return err
		}
	}
	return os.Remove(s.dir)
}
