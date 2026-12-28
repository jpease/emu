package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/repo"
)

func TestRecordUseRoundTrip(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	slug := repo.SlugFor("/a/repo")
	now := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	if err := writeRecord(c, slug, wsRecord{Repo: "/a/repo", LastUsed: now.Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recordDir(c), "junk.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	recs := LoadRecords(c)
	want := wsRecord{Repo: "/a/repo", LastUsed: now.Truncate(time.Second)}
	if len(recs) != 1 || !reflect.DeepEqual(recs[slug], want) {
		t.Errorf("loadRecords = %+v, want only %s: %+v", recs, slug, want)
	}
	DropRecords(c, slug)
	if recs := LoadRecords(c); len(recs) != 0 {
		t.Errorf("after DropRecords: %+v", recs)
	}
}

func TestDropRecordsRemovesOutboxKeepsVerify(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	slug := repo.SlugFor("/a/repo")
	verify := filepath.Join(c.StateDir, "verify", slug.String()+".json")
	queued := filepath.Join(mcpstate.QueueDir(c.StateDir, slug), "mcp-0123abcd.json")
	audit := filepath.Join(mcpstate.AuditDir(c.StateDir, slug), "2026-11.jsonl")
	for _, p := range []string{OutboxRecordPath(c, slug), ReviewedRecordPath(c, slug), LandedCachePath(c, slug), verify, queued, mcpstate.FiledPath(c.StateDir, slug), audit} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	DropRecords(c, slug) // no use record: missing files are not errors
	if _, err := os.Stat(OutboxRecordPath(c, slug)); !os.IsNotExist(err) {
		t.Errorf("outbox record survived: %v", err)
	}
	if _, err := os.Stat(ReviewedRecordPath(c, slug)); !os.IsNotExist(err) {
		t.Errorf("reviewed record survived: %v", err)
	}
	if _, err := os.Stat(LandedCachePath(c, slug)); !os.IsNotExist(err) {
		t.Errorf("landed cache survived: %v", err)
	}
	if _, err := os.Stat(verify); err != nil {
		t.Errorf("verify record was removed: %v", err)
	}
	for _, p := range []string{queued, mcpstate.FiledPath(c.StateDir, slug)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived: %v", p, err)
		}
	}
	if _, err := os.Stat(audit); err != nil {
		t.Errorf("the MCP audit log was removed: %v", err)
	}
	DropRecords(c, slug) // and again with nothing left
}
