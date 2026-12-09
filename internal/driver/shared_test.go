package driver

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The --max-home warning is one line that gives the cost as a range (a few large files to many small ones) and names
// both remedies; within the limit, or with the limit off, it is empty.
func TestHomeSizeWarning(t *testing.T) {
	got := HomeSizeWarning(repo.Slug{S: "app-abc123"}, 2*sys.GiB, sys.GiB)
	for _, want := range []string{"app-abc123", "2g", "above --max-home 1g", "about 14 to 58 s", "7 to 29 s per GiB", "emu clean --caches", "home_exclude"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "\n") {
		t.Errorf("%q is more than one line", got)
	}
	if w := HomeSizeWarning(repo.Slug{S: "app"}, sys.GiB, sys.GiB); w != "" {
		t.Errorf("at the limit: %q", w)
	}
	if w := HomeSizeWarning(repo.Slug{S: "app"}, 9*sys.GiB, 0); w != "" {
		t.Errorf("limit off: %q", w)
	}
}
