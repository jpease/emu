package emu

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/workspace"
)

// Every session gets the guide: in the directory the run already staged (beside the issues, which stay), or in one of
// its own that the cleanup removes.
func TestStageGuide(t *testing.T) {
	t.Parallel()
	c := &config.Config{TmpDir: t.TempDir()}
	existing := t.TempDir()
	if err := os.WriteFile(filepath.Join(existing, "issue-1.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, cleanup, err := stageGuide(c, workspace.KindContainer, existing)
	if err != nil || dir != existing {
		t.Fatalf("staged into %q, %v; want %q", dir, err, existing)
	}
	cleanup() // not the caller's directory: it stays
	for _, f := range []string{"issue-1.md", guide.File} {
		if _, err := os.Stat(filepath.Join(existing, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	for kind, want := range map[workspace.Kind]string{
		workspace.KindContainer: guide.Linux, workspace.KindLinuxVM: guide.Linux, workspace.KindMacOS: guide.MacOS,
	} {
		dir, cleanup, err = stageGuide(c, kind, "")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, guide.File)); err != nil || string(got) != want {
			t.Errorf("%s: not its route's guide: %v, %.60q", kind, err, got)
		}
		cleanup()
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("cleanup left %s", dir)
		}
	}
}
