package goproxy

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultCap is the cache's size bound: Prune removes the least recently used files above it.
const DefaultCap int64 = 10 << 30

// tmpPrefix starts the name of a download in progress; it is renamed into place once complete.
const tmpPrefix = ".tmp-"

// staleTmp is the age at which Prune counts a download in progress as left behind by a killed proxy.
const staleTmp = time.Hour

// cache holds the immutable responses (a complete version's .info, .mod and .zip) under dir, at the request's escaped
// path, so two module paths that differ only in case never share a file on a case-insensitive file system.
//
// Its methods take a file's path relative to dir and reach it through an os.Root, opened for each call since dir may be
// deleted while the proxy runs. So a path that leaves dir, by ".." or through a symlink, fails even when the route
// that made it checked nothing (#416).
type cache struct {
	dir string
	cap int64
	mu  sync.Mutex
	// size is what dir held at the last walk plus what was stored since; -1 before the first walk. A walk of a full
	// cache on a bind mount is slow, so the cache walks only on its first write and when size passes cap.
	size int64
	// inflight is the bytes of the downloads in progress (the temporary files), counted as they are written, so what
	// is cached plus what is downloading stays within cap.
	inflight int64
}

func newCache(dir string, limit int64) *cache { return &cache{dir: dir, cap: limit, size: -1} }

// open opens the cached file p and marks it used now, which is what Prune orders by.
func (c *cache) open(p string) (*os.File, bool) {
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return nil, false
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(p)
	if err != nil {
		return nil, false
	}
	now := time.Now()
	_ = root.Chtimes(p, now, now) // best effort: a stale mtime only makes the file an earlier pruning candidate
	return f, true
}

// has reports whether p is cached.
func (c *cache) has(p string) bool {
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	_, err = root.Stat(p)
	return err == nil
}

// errTooLarge is a response over its kind's size bound; it is never cached.
var errTooLarge = errors.New("response exceeds its size bound")

// errCacheFull is a download that would take the cache and the downloads in progress past the cap, once the least
// recently used files are pruned.
var errCacheFull = errors.New("cache cap reached")

// store writes body (at most limit bytes) to p through a temporary file renamed into place, so a reader never sees a
// partial file, then prunes the cache to its bound. The temporary file counts against the cap as it grows, and is
// removed when the download fails or is cut short.
func (c *cache) store(p string, body io.Reader, limit int64) error {
	return c.storeChecked(p, body, limit, nil)
}

// storeChecked is store with a check, when not nil, that runs once body is read whole and before the file is renamed
// into place: an error from it removes the temporary file, so nothing that fails it is ever cached.
func (c *cache) storeChecked(p string, body io.Reader, limit int64, check func() error) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Dir(p)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpName := filepath.Join(dir, tmpPrefix+rand.Text())
	tmp, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	w := &countedFile{File: tmp, c: c}
	_, err = io.Copy(struct{ io.Writer }{w}, io.LimitReader(body, limit+1))
	if err == nil && w.n > limit {
		err = errTooLarge
	}
	if err == nil && check != nil {
		err = check()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmpName, p)
	}
	if err != nil {
		_ = root.Remove(tmpName)
		c.release(w.n, 0)
		return err
	}
	c.release(w.n, w.n)
	return nil
}

// countedFile is a download in progress: each write is reserved in its cache first, so the file never grows past what
// the cap leaves.
type countedFile struct {
	*os.File
	c *cache
	n int64
}

func (f *countedFile) Write(b []byte) (int, error) {
	if err := f.c.reserve(int64(len(b))); err != nil {
		return 0, err
	}
	f.n += int64(len(b))
	return f.File.Write(b)
}

// reserve counts n more bytes of a download in progress. When they would take the cache past its cap it prunes the
// least recently used files first, and refuses (errCacheFull) if that does not make room.
func (c *cache) reserve(n int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.size >= 0 && c.size+c.inflight+n <= c.cap {
		c.inflight += n
		return nil
	}
	c.pruneLocked(c.cap - c.cap/10 - c.inflight - n)
	if c.size < 0 || c.size+c.inflight+n > c.cap {
		return errCacheFull
	}
	c.inflight += n
	return nil
}

// release ends a download of n reserved bytes, of which stored remain in the cache (all, or none on failure).
func (c *cache) release(n, stored int64) {
	c.mu.Lock()
	c.inflight -= n
	c.mu.Unlock()
	if stored > 0 {
		c.added(stored)
	}
}

// added counts n stored bytes and, on the first write or once the count passes the cap, prunes the cache to nine
// tenths of it, so the walk is not repeated on every write of a full cache. emu gc's prune may free space meanwhile,
// which only makes the count high until the next walk.
func (c *cache) added(n int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.size >= 0 {
		c.size += n
		if c.size+c.inflight <= c.cap {
			return
		}
	}
	c.pruneLocked(c.cap - c.cap/10 - c.inflight)
}

// pruneLocked prunes the cache to limit bytes (at least 0) and sets size to what is left; c.mu is held.
func (c *cache) pruneLocked(limit int64) {
	if got, err := Prune(c.dir, max(limit, 0), time.Now()); err == nil {
		c.size = got.Kept
	}
}

// Pruned is what Prune removed, and what it kept.
type Pruned struct {
	Files int
	Bytes int64
	Kept  int64
}

type cachedFile struct {
	path string
	size int64
	used time.Time
}

// Prune removes the least recently used files under dir (by modification time, which a cache hit sets) until the
// rest fit in limit bytes, and every download in progress older than staleTmp at now. A missing dir is an empty
// cache. Directories it leaves empty are removed.
func Prune(dir string, limit int64, now time.Time) (Pruned, error) {
	var files []cachedFile
	var total int64
	var out Pruned
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return nil // removed meanwhile
		}
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			if now.Sub(info.ModTime()) > staleTmp {
				out.add(dir, p, info.Size())
			}
			return nil
		}
		files = append(files, cachedFile{p, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return out, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].used.Before(files[j].used) })
	for _, f := range files {
		if total <= limit {
			break
		}
		if out.add(dir, f.path, f.size) {
			total -= f.size
		}
	}
	out.Kept = total
	return out, nil
}

// add removes the file p under root and the directories it leaves empty, and counts it; false when it could not.
func (p *Pruned) add(root, file string, size int64) bool {
	if os.Remove(file) != nil {
		return false
	}
	p.Files++
	p.Bytes += size
	for d := filepath.Dir(file); d != root && strings.HasPrefix(d, root); d = filepath.Dir(d) {
		if os.Remove(d) != nil {
			break
		}
	}
	return true
}
