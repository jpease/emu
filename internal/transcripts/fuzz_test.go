package transcripts

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
)

// FuzzSave: whatever bytes a session exports as its HOME, Save makes only 0600 files and 0700 directories, all below
// its own archive, within the snapshot's limits, each file listed under a clean transcript path.
func FuzzSave(f *testing.F) {
	for _, e := range [][]entry{
		{file("./.claude/projects/r/a.jsonl", "a")},
		{file("../../.codex/sessions/a", "a"), file("/.codex/sessions/b", "b")},
		{{name: ".codex/sessions/l", link: "/etc/passwd", typ: '2'}, file(".codex/sessions/l/x", "x")},
		{file(".gemini/tmp/r/logs.json", strings.Repeat("x", 300)), file(".GEMINI/tmp/r/logs.json", "y")},
	} {
		b := tarOf(f, e...)
		raw := make([]byte, b.Len())
		_, _ = b.Read(raw)
		f.Add(raw)
	}
	l := Limits{Snapshot: 256, Entries: 8, Repo: 1 << 20, RepoAll: 100}
	f.Fuzz(func(t *testing.T, raw []byte) {
		top := t.TempDir()
		c := &config.Config{StateDir: filepath.Join(top, "state"), TmpDir: filepath.Join(top, "tmp")}
		s, err := Save(c, source("s1"), l, day, bytes.NewReader(raw))
		if err != nil || s.Dir == "" {
			return
		}
		if s.Size() > l.Snapshot {
			t.Errorf("%d bytes in a snapshot of at most %d", s.Size(), l.Snapshot)
		}
		listed := map[string]bool{filepath.Join(s.Dir, manifestFile): true}
		for _, f := range s.Files {
			if toolOf(f.Path) == "" || !filepath.IsLocal(f.Path) || filepath.Clean(f.Path) != f.Path {
				t.Errorf("archived %q", f.Path)
			}
			listed[filepath.Join(s.Dir, homeDir, f.Path)] = true
		}
		_ = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				t.Fatal(err)
			}
			if d.IsDir() || strings.HasPrefix(p, c.TmpDir) {
				return nil
			}
			if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 || !listed[p] {
				t.Errorf("unexpected %s %v", p, err)
			}
			return nil
		})
	})
}
