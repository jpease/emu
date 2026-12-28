package emu

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/workspace"
)

// The helper's protocol: the document on stdin, its answer on stdout, exit status 1 a cancel. A missing helper or an
// answer that cannot be read is no confirmation.
func TestHelperConfirmer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sha := strings.Repeat("a", 40)
	doc := importer.Confirmation{Format: importer.ConfirmationFormat, Landings: []importer.ConfirmLanding{{Commit: sha}}}
	script := func(name, body string) helperConfirmer {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return helperConfirmer{path: p}
	}
	got := filepath.Join(dir, "doc.json")
	ok, err := script("ok", "cat > "+got+"\necho '{\"commits\":[\""+sha+"\"],\"method\":\"touch_id\"}'\n").ConfirmLanding(doc)
	if err != nil || !slices.Equal(ok.Commits, []string{sha}) || ok.Method != workspace.ConfirmedTouchID {
		t.Fatalf("confirmed: %+v, %v", ok, err)
	}
	var seen importer.Confirmation
	if b, err := os.ReadFile(got); err != nil || json.Unmarshal(b, &seen) != nil || seen.Format != importer.ConfirmationFormat {
		t.Errorf("the helper read %q, %v", b, err)
	}
	for name, h := range map[string]helperConfirmer{
		"cancel":  script("cancel", "exit 1\n"),
		"garbage": script("garbage", "echo '{\"commits\":1}'\n"),
		"extra":   script("extra", "echo '{\"commits\":[\"x\"],\"method\":\"touch_id\",\"skip\":true}'\n"),
		"crash":   script("crash", "exit 3\n"),
		"missing": {path: filepath.Join(dir, "absent")},
	} {
		if ok, err := h.ConfirmLanding(doc); err == nil {
			t.Errorf("%s: confirmed %+v", name, ok)
		}
	}
}

// The answer names every commit of a series, so a long series has a long one.
func TestHelperConfirmerReadsALongSeries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	doc := importer.Confirmation{Format: importer.ConfirmationFormat}
	commits := make([]string, 200)
	for i := range commits {
		commits[i] = fmt.Sprintf("%064x", i)
		doc.Landings = append(doc.Landings, importer.ConfirmLanding{Commit: commits[i]})
	}
	answer, err := json.Marshal(importer.Confirmed{Commits: commits, Method: workspace.ConfirmedPassword, Target: importer.TargetLocal})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "emu-confirm")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ncat >/dev/null\necho '"+string(answer)+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok, err := helperConfirmer{path: p}.ConfirmLanding(doc)
	if err != nil || !slices.Equal(ok.Commits, commits) {
		t.Fatalf("confirmed %d commits, %v", len(ok.Commits), err)
	}
}
