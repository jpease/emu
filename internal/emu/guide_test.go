package emu

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/guide"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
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

// The end-of-session import question is asked only at a terminal, with work the host lacks, and "no" (or a bare
// Enter) leaves the workspace and its lock alone.
func TestOfferImportAsksOnlyWhenItCanAndShould(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	work := workspace.WorkState{Commits: 2}
	for _, tc := range []struct {
		name    string
		st      workspace.WorkState
		con     sys.Console
		wantAsk bool
	}{
		{"asks", work, sys.Console{TTY: true, OutTTY: true}, true},
		{"clean workspace", workspace.WorkState{}, sys.Console{TTY: true, OutTTY: true}, false},
		{"unmeasurable", workspace.WorkState{Unknown: "probe failed"}, sys.Console{TTY: true, OutTTY: true}, false},
		{"no terminal on stdin", work, sys.Console{OutTTY: true}, false},
		{"stdout piped", work, sys.Console{TTY: true}, false},
		{"--no-input", work, sys.Console{TTY: true, OutTTY: true, NoInput: true}, false},
	} {
		var out strings.Builder
		tc.con.In, tc.con.Out = strings.NewReader("\n"), &out
		offerImport(nil, repopkg.Path{}, nil, tc.st, tc.con) // a nil config and lock: any import attempt would panic
		if asked := strings.Contains(out.String(), "Import it now?"); asked != tc.wantAsk {
			t.Errorf("%s: asked = %v, want %v", tc.name, asked, tc.wantAsk)
		}
	}
}

// Each imported branch is asked about on its own; only a yes runs the review, and a failed review does not stop the
// next branch's offer.
func TestOfferReviewsAsksPerBranch(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	con := sys.Console{TTY: true, OutTTY: true, In: iotest.OneByteReader(strings.NewReader("y\n\ny\n")), Out: &out} // one byte per read, as a terminal gives one line
	var reviewed []string
	offerReviews(con, []string{"a", "b", "c"}, func(b repopkg.BranchName) error {
		reviewed = append(reviewed, b.String())
		if b.String() == "a" {
			return errors.New("boom")
		}
		return nil
	})
	if got := strings.Join(reviewed, ","); got != "a,c" {
		t.Errorf("reviewed %q, want a,c (b declined with a bare Enter)", got)
	}
	for _, name := range []string{"a", "b", "c"} {
		if !strings.Contains(out.String(), "Review "+name+" now?") {
			t.Errorf("no question for %s: %q", name, out.String())
		}
	}
}
