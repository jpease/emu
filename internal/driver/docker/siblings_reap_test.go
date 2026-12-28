package docker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReapVerifyStages(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "siblings")
	old := time.Now().Add(-time.Hour)
	now := time.Now().Add(time.Hour) // when the reap runs: everything made at the real time is old by then
	mk := func(name string, mtime time.Time) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(p, "0"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "0", "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gone := mk("emu-verify-a-ab12cd-1-0123456789ab", old)
	running := mk("emu-verify-a-ab12cd-2-0123456789ab", old)
	fresh := mk("emu-verify-a-ab12cd-3-0123456789ab", now) // staged, container not started yet
	session := mk("owner-repo", old)                       // a per-repo session stage
	// The stages of repos in directories named emu-verify and emu-verify-7-x: their slugs share the verify prefix.
	named, numbered := mk("emu-verify-f84579", old), mk("emu-verify-7-x-f84579", old)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "emu-verify-a-ab12cd-4-0123456789ab")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	lister := func() ([]string, error) { return []string{"emu-verify-a-ab12cd-2-0123456789ab"}, nil }

	// A daemon that cannot be listed removes nothing.
	if n, errs := reapVerifyStages(state, func() ([]string, error) { return nil, errors.New("down") }, now); len(errs) != 1 || n != 4 {
		t.Errorf("found %d stages, errs = %v; want 4 and the listing error", n, errs)
	}
	if _, err := os.Stat(gone); err != nil {
		t.Fatalf("stage removed although the daemon could not be listed: %v", err)
	}

	if n, errs := reapVerifyStages(state, lister, now); len(errs) != 0 || n != 4 {
		t.Fatalf("found %d stages, errs = %v; want 4 (every verify stage, removed or not) and none", n, errs)
	}
	for p, want := range map[string]bool{gone: false, running: true, fresh: true, session: true, named: true, numbered: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	if _, err := os.Lstat(link); err == nil {
		t.Errorf("symlinked stage not unlinked")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Errorf("the symlink's target was emptied: %v", err)
	}
}
