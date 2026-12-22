package transcripts

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

// A container session's HOME is a volume that outlives a killed emu run, so the container route marks a session before
// its tool starts and drops the mark once its transcripts are archived. A mark found later is a session without its
// snapshot, which is taken before anything else writes to that HOME. The VM routes need none: a killed session's clone
// is exported, and archived, on its recovery.

// pendingPath is outside Dir, so emu transcripts rm drops no mark.
func pendingPath(c *config.Config, slug string) string {
	return filepath.Join(c.StateDir, "transcripts-pending", slug+".json")
}

// SetPending marks src as a session whose transcripts are not archived yet.
func SetPending(c *config.Config, src Source) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	p := pendingPath(c, src.Slug)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(p, append(b, '\n'), 0o600)
}

// Pending is the marked session of slug's workspace, if there is one.
func Pending(c *config.Config, slug repo.Slug) (Source, bool, error) {
	var src Source
	b, err := os.ReadFile(pendingPath(c, slug.String()))
	if errors.Is(err, fs.ErrNotExist) {
		return src, false, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &src)
	}
	return src, err == nil, err
}

// ClearPending drops slug's mark.
func ClearPending(c *config.Config, slug repo.Slug) error {
	if err := os.Remove(pendingPath(c, slug.String())); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
