package emu

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/workspace"
)

// A journal file with nothing in it, as a power loss can leave one, does not stop emu land: the file goes and the
// landing is confirmed and made.
func TestLandGoesAheadPastAnEmptyJournal(t *testing.T) {
	r := newLandRepo(t)
	journal := importer.LandJournalPath(r.c.StateDir, r.host)
	if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	if err := r.land(t); err != nil || len(f.shown) != 1 {
		t.Fatalf("err = %v, confirmation shown %d times", err, len(f.shown))
	}
	if _, err := os.Stat(filepath.Join(r.host, "new.txt")); err != nil {
		t.Errorf("the landing's file is not in the host tree: %v", err)
	}
	if _, err := os.Lstat(journal); !os.IsNotExist(err) || lands(t, r.c) != 1 {
		t.Errorf("journal kept: %v, lands recorded: %d", err, lands(t, r.c))
	}
}
