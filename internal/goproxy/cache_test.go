package goproxy

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeAged writes size bytes at rel under dir, last used age ago.
func writeAged(t *testing.T, dir, rel string, size int, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// Prune removes the least recently used files until the rest fit, and the directories it empties; a download left
// behind by a killed proxy goes once it is stale, one in progress stays.
func TestPruneLRU(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	oldest := writeAged(t, dir, "a.example/x/@v/v1.0.0.zip", 400, 3*time.Hour)
	older := writeAged(t, dir, "b.example/y/@v/v1.0.0.zip", 400, 2*time.Hour)
	recent := writeAged(t, dir, "c.example/z/@v/v1.0.0.zip", 400, time.Minute)
	staleTmpFile := writeAged(t, dir, "c.example/z/@v/"+tmpPrefix+"1", 10, 2*staleTmp)
	freshTmpFile := writeAged(t, dir, "c.example/z/@v/"+tmpPrefix+"2", 10, time.Minute)
	got, err := Prune(dir, 500, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 3 || got.Bytes != 810 {
		t.Errorf("pruned %v, want 3 files, 810 bytes", got)
	}
	for p, want := range map[string]bool{oldest: false, older: false, recent: true, staleTmpFile: false, freshTmpFile: true} {
		if exists(p) != want {
			t.Errorf("%s exists %v, want %v", p, !want, want)
		}
	}
	if exists(filepath.Join(dir, "a.example")) || exists(filepath.Join(dir, "b.example")) || !exists(dir) {
		t.Error("the emptied module directories were not removed, or the cache root was")
	}
	if got, err := Prune(filepath.Join(dir, "missing"), 0, now); err != nil || got.Files != 0 {
		t.Errorf("a missing cache: %v, %v", got, err)
	}
}

// A write over the cap prunes the least recently used entries at once: the cache never stays above its bound.
func TestPruneOnWrite(t *testing.T) {
	u := newUpstream(t)
	p, dir, _ := newProxy(t, u)
	p.cache.cap = 100
	writeAged(t, dir, "old.example/m/@v/v1.0.0.zip", 90, time.Hour)
	if w := get(t, p, http.MethodGet, "/example.com/m/@v/v1.0.0.zip"); w.Code != http.StatusOK {
		t.Fatalf("GET = %d", w.Code)
	}
	if exists(filepath.Join(dir, "old.example")) {
		t.Error("the least recently used entry outlived a write over the cap")
	}
	if !exists(filepath.Join(dir, "example.com", "m", "@v", "v1.0.0.zip")) {
		t.Error("the new entry was pruned")
	}
}

// A response over its size bound is refused and never cached.
func TestStoreRefusesOversize(t *testing.T) {
	c := newCache(t.TempDir(), DefaultCap)
	p := filepath.Join("example.com", "m", "@v", "v1.0.0.mod")
	if err := c.store(p, strings.NewReader("0123456789"), 9); err != errTooLarge {
		t.Errorf("store = %v, want errTooLarge", err)
	}
	entries, _ := os.ReadDir(filepath.Join(c.dir, filepath.Dir(p)))
	if len(entries) != 0 {
		t.Errorf("left behind %v", entries)
	}
	if err := c.store(p, strings.NewReader("0123456789"), 10); err != nil || !c.has(p) {
		t.Errorf("store at the bound: %v", err)
	}
}

// A name that leaves the cache's directory, by ".." or through a symlink in it, is neither read nor written, even when
// the route that made the name checked nothing (#416).
func TestCacheNeverLeavesItsDirectory(t *testing.T) {
	outside := t.TempDir()
	c := newCache(filepath.Join(outside, "cache"), DefaultCap)
	if err := c.store("inside", strings.NewReader("x"), 10); err != nil || !c.has("inside") {
		t.Fatalf("store inside the cache: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(c.dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"..", "link", filepath.Join("a", "..", "..")} {
		secret, written := dir+"/secret", dir+"/written"
		if f, ok := c.open(secret); ok {
			_ = f.Close()
			t.Errorf("open(%q) read a file outside the cache", secret)
		}
		if c.has(secret) {
			t.Errorf("has(%q) sees a file outside the cache", secret)
		}
		if err := c.store(written, strings.NewReader("x"), 10); err == nil || exists(filepath.Join(outside, "written")) {
			t.Errorf("store(%q) = %v, want an error and nothing written", written, err)
		}
		_ = os.Remove(filepath.Join(outside, "written"))
	}
}
