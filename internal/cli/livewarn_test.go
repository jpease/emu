package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The warning prints the count it is given, which is the combined container and VM count, so a reload under a
// VM-only session warns; no sessions print nothing; a failing counter is a warning, never "none".
func TestWarnLiveSessions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		live  func(context.Context) (int, error)
		wants []string
	}{
		{"none", func(context.Context) (int, error) { return 0, nil }, nil},
		{"a VM session alone", func(context.Context) (int, error) { return 1, nil }, []string{"1 session(s) live", "`emu reload` restarts the proxy"}},
		{"containers and VMs", func(context.Context) (int, error) { return 3, nil }, []string{"3 session(s) live", "a container session's network is rejoined", "a macOS VM session's tunnel reaches it again", "open connections are reset"}},
		{"count fails", func(context.Context) (int, error) { return 0, errors.New("docker is down") }, []string{"warning: docker is down"}},
	} {
		var b strings.Builder
		warnLiveSessions(&b, tc.live, "reload", "restarts")
		if len(tc.wants) == 0 && b.Len() != 0 {
			t.Errorf("%s: printed %q, want nothing", tc.name, b.String())
		}
		for _, w := range tc.wants {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: output %q lacks %q", tc.name, b.String(), w)
			}
		}
	}
}
