package importer

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// refSnapshot is the imported refs under a namespace at one moment: branch -> full commit. ImportBundle takes it
// before writeRefs, so the report can say what the import moved or deleted.
type refSnapshot map[string]string

// snapshotRefs reads the refs under ns that src holds.
func snapshotRefs(repo, ns string, src Source) (refSnapshot, error) {
	hs, err := importedHeads(repo, ns)
	if err != nil {
		return nil, err
	}
	s := make(refSnapshot, len(hs))
	for _, h := range hs {
		if src.holds(h.branch) {
			s[h.branch] = h.sha
		}
	}
	return s, nil
}

// refChange is one ref an import moved (old and new set) or deleted (new empty). A ref the import created is no
// change: nothing was there to merge by mistake.
type refChange struct{ branch, old, new string }

// changesTo is what writing heads over s moves or deletes, by branch name.
func (s refSnapshot) changesTo(heads []head) []refChange {
	next := make(map[string]string, len(heads))
	for _, h := range heads {
		next[h.branch] = h.sha
	}
	var cs []refChange
	for branch, old := range s {
		if sha, ok := next[branch]; !ok {
			cs = append(cs, refChange{branch, old, ""})
		} else if sha != old {
			cs = append(cs, refChange{branch, old, sha})
		}
	}
	slices.SortFunc(cs, func(a, b refChange) int { return cmp.Compare(a.branch, b.branch) })
	return cs
}

func short12(sha string) string { return sha[:min(12, len(sha))] }

// changesText marks every moved or deleted ref; "" when there is none.
func changesText(cs []refChange) string {
	var b strings.Builder
	for _, c := range cs {
		if c.new == "" {
			fmt.Fprintf(&b, "removed %s (was %s)\n", sys.SanitizeLine(c.branch), short12(c.old))
		} else {
			fmt.Fprintf(&b, "moved %s: %s..%s\n", sys.SanitizeLine(c.branch), short12(c.old), short12(c.new))
		}
	}
	return b.String()
}

// reviewedEntry is the commit emu review --branch last showed on a terminal for one branch.
type reviewedEntry struct {
	SHA  string    `json:"sha"`
	Time time.Time `json:"time"`
}

// reviewedRecord is the per-branch reviewed commits of one repo, so reviewing one branch keeps the others'.
type reviewedRecord struct {
	Branches map[string]reviewedEntry `json:"branches"`
}

// loadReviewed reads the record at path; a missing, unreadable or malformed file is none (nil).
func loadReviewed(path string) *reviewedRecord {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r reviewedRecord
	if json.Unmarshal(b, &r) != nil || len(r.Branches) == 0 {
		return nil
	}
	return &r
}

// saveReviewed records that branch was reviewed at sha, keeping the other branches' entries. A failure costs only
// the later notice, so it is a warning.
func saveReviewed(path, branch, sha string, now time.Time) {
	if path == "" {
		return
	}
	r := loadReviewed(path)
	if r == nil {
		r = &reviewedRecord{Branches: map[string]reviewedEntry{}}
	}
	r.Branches[branch] = reviewedEntry{SHA: sha, Time: now.UTC().Truncate(time.Second)}
	b, err := json.Marshal(r)
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			err = config.WriteAtomic(path, b, 0o600)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		sys.Warn("cannot record the reviewed commit: %v", err)
	}
}

// reviewedSHA is the commit recorded for branch; "" when none.
func (r *reviewedRecord) reviewedSHA(branch string) string {
	if r == nil {
		return ""
	}
	return r.Branches[branch].SHA
}

// movedNotice is `reviewed at <sha12>; tip is now <sha12>` for branch, "" when it has no entry or has not moved.
func (r *reviewedRecord) movedNotice(branch, tip string) string {
	old := r.reviewedSHA(branch)
	if old == "" || old == tip {
		return ""
	}
	return fmt.Sprintf("%s: reviewed at %s; tip is now %s\n", sys.SanitizeLine(branch), short12(old), short12(tip))
}
