package transcripts

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Aged is what of one archive is past the age limit: the snapshots whose files are still held and the bytes of those
// files.
type Aged struct {
	Snapshots int
	Size      sys.Size
}

func (a *Aged) add(s Snapshot) {
	a.Snapshots++
	a.Size += s.Size()
}

// aged are the snapshots among snaps taken more than maxAge before now whose files are still held. One marked pruned
// still counts while its files are there: a pruning was interrupted.
func aged(snaps []Snapshot, maxAge time.Duration, now time.Time) []Snapshot {
	var out []Snapshot
	for _, s := range snaps {
		if len(s.Files) == 0 || now.Sub(s.Taken) <= maxAge {
			continue
		}
		if s.Pruned != nil {
			if _, err := os.Lstat(filepath.Join(s.Dir, homeDir)); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// AgedOf is what Prune would delete of owner's archive, were it not quarantined. A manifest that cannot be read is an
// error, with what the others hold.
func AgedOf(c *config.Config, owner repo.Slug, maxAge time.Duration, now time.Time) (Aged, error) {
	snaps, err := List(c, owner)
	var out Aged
	for _, s := range aged(snaps, maxAge, now) {
		out.add(s)
	}
	return out, err
}

// archivedTo accepts the slugs of the workspaces whose transcripts go to owner's archive.
func archivedTo(c *config.Config, owner repo.Slug) func(repo.Slug) bool {
	return func(s repo.Slug) bool { return s == owner || OwnerOf(c, s) == owner }
}

// Quarantined reports whether a workspace whose transcripts go to owner's archive is quarantined: the repo's own, a
// named one or a task's. Nothing is pruned of such an archive.
func Quarantined(c *config.Config, owner repo.Slug) bool {
	return workspace.AnyQuarantined(c, archivedTo(c, owner))
}

// Prune deletes the files of the snapshots of owner's repo taken more than maxAge before now, unless the repo is
// quarantined. Their manifests stay, marked pruned: they say what is gone, and Save still counts an unchanged file of
// theirs as held, so it is not archived again under a new date.
func Prune(c *config.Config, owner repo.Slug, maxAge time.Duration, now time.Time) (got Aged, quarantined bool, err error) {
	quarantined, err = workspace.UnlessQuarantined(c, owner, archivedTo(c, owner), func() error {
		unlock, err := lock(c, owner)
		if err != nil {
			return err
		}
		defer unlock()
		snaps, err := List(c, owner)
		errs := []error{err}
		for _, s := range aged(snaps, maxAge, now) {
			if err := prune(s, now); err != nil {
				errs = append(errs, sys.Errorf("cannot prune the snapshot %s: %v", s.Dir, err))
				continue
			}
			got.add(s)
		}
		return errors.Join(errs...)
	})
	return got, quarantined, err
}

// prune marks s pruned and then deletes its files, so no manifest lists as held a file that is gone.
func prune(s Snapshot, now time.Time) error {
	dir := s.Dir
	s.Dir = ""
	if s.Pruned == nil {
		t := now.UTC().Truncate(time.Second)
		s.Pruned = &t
	}
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	if err := config.WriteAtomic(filepath.Join(dir, manifestFile), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(dir, homeDir))
}
