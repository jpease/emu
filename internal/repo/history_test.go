package repo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The check stops a bundle before it is written. It is asked about the history the bundle then holds: a commit made
// while it ran, which it did not see, is not sent.
func TestMakeBundleAsksTheCheck(t *testing.T) {
	t.Parallel()
	dir := limitsRepo(t)
	head := gitT(t, dir, "rev-parse", "HEAD")
	bundle := filepath.Join(t.TempDir(), "b")
	src := SeedSource{branch: "main"}
	no := errors.New("no")
	err := MakeBundle(context.Background(), dir, src.WithCheck(func(_ context.Context, h SeedHistory) error {
		if len(h.Parts) != 1 || strings.Join(h.Parts[0].Commits, " ") != head {
			t.Errorf("the check got %+v, want %s alone", h, head)
		}
		return no
	}), bundle)
	if _, serr := os.Stat(bundle); !errors.Is(err, no) || !os.IsNotExist(serr) {
		t.Errorf("err = %v, the bundle: %v", err, serr)
	}
	moves := func(context.Context, SeedHistory) error {
		gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "meanwhile")
		return nil
	}
	if err := MakeBundle(context.Background(), dir, src.WithCheck(moves), bundle); err == nil || !strings.Contains(err.Error(), "moved while emu read it") {
		t.Errorf("a branch that moved: %v", err)
	}
	if err := MakeBundle(context.Background(), dir, src.WithCheck(func(context.Context, SeedHistory) error { return nil }), bundle); err != nil {
		t.Errorf("a check that passes: %v", err)
	}
}
