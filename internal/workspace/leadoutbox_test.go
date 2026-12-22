package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
)

// The lead outbox's reader hands ghctx.ReadDrafts only regular *.md files within the size cap; a symlink (to a host
// file, say) and an oversized file are counted as left out, and a missing outbox is empty.
func TestReadLeadOutboxTakesOnlyRegularDraftsWithinTheCap(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	slug, err := repo.ParseSlug("app-1a2b3c")
	if err != nil {
		t.Fatal(err)
	}
	if raw, skipped, err := ReadLeadOutbox(c, slug); err != nil || skipped != 0 {
		t.Fatalf("a missing outbox: %d skipped, %v", skipped, err)
	} else if ds, _, err := ghctx.ReadDrafts(raw); err != nil || len(ds) != 0 {
		t.Fatalf("a missing outbox reads as %v, %v", ds, err)
	}
	text := "---\ntitle: t\n---\nb\n"
	d, err := ghctx.ParseDraft("ok.md", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteLeadDraft(c, slug, d, []byte(text)); err != nil {
		t.Fatal(err)
	}
	dir := LeadOutboxDir(c, slug)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the outbox directory: %v, %v; want mode 0700", fi.Mode(), err)
	}
	host := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(host, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(host, filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.md"), []byte(text+strings.Repeat("b", ghctx.MaxDraftBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, skipped, err := ReadLeadOutbox(c, slug)
	if err != nil || skipped != 2 {
		t.Fatalf("ReadLeadOutbox: %d skipped, %v; want the link and the big file left out", skipped, err)
	}
	ds, refused, err := ghctx.ReadDrafts(raw)
	if err != nil || len(ds) != 1 || ds[0].File != "ok.md" || len(refused) != 0 {
		t.Errorf("drafts %+v refused %+v, %v; want ok.md only", ds, refused, err)
	}
}
