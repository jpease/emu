package importer

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// publishedEntry is the commit emu land --push last pushed for one imported branch, once the remote branch held it,
// and where: the publish block its confirmation showed.
type publishedEntry struct {
	SHA     string         `json:"sha"`
	Publish ConfirmPublish `json:"publish"`
	LandID  string         `json:"land_id"`
	Time    time.Time      `json:"time"`
}

// publishedRecord is the per-branch pushed commits of one workspace ($EMU_STATE/published/<slug>.json): the branch
// state published comes from it, never from the remote (rule R5 of docs/design/host-tasks.md section 3).
type publishedRecord struct {
	Branches map[string]publishedEntry `json:"branches"`
}

// loadPublished reads the record at path; a missing, unreadable or malformed file is none (nil).
func loadPublished(path string) *publishedRecord {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r publishedRecord
	if json.Unmarshal(b, &r) != nil || len(r.Branches) == 0 {
		return nil
	}
	return &r
}

// publishedSHA is the commit recorded as pushed for branch; "" when none.
func (r *publishedRecord) publishedSHA(branch string) string {
	if r == nil {
		return ""
	}
	return r.Branches[branch].SHA
}

// entry is branch's entry; ok false when it has none.
func (r *publishedRecord) entry(branch string) (publishedEntry, bool) {
	if r == nil {
		return publishedEntry{}, false
	}
	e, ok := r.Branches[branch]
	return e, ok
}

// RecordPublished records in the published record at path that j's push completed: its branch was pushed at its
// commit, where j.Publish says. Other branches' entries stay. A failure costs only the branch state and the reprint of
// the URL, so it is a warning.
func RecordPublished(path string, j LandJournal) {
	if path == "" || j.Publish == nil {
		return
	}
	r := loadPublished(path)
	if r == nil {
		r = &publishedRecord{Branches: map[string]publishedEntry{}}
	}
	r.Branches[j.Branch] = publishedEntry{SHA: j.Commit, Publish: *j.Publish, LandID: j.ID, Time: time.Now().UTC().Truncate(time.Second)}
	b, err := json.Marshal(r)
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			err = config.WriteAtomic(path, b, 0o600)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		sys.Warn("cannot record the pushed commit: %v", err)
	}
}
