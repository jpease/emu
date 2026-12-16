package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The warning prints the count it is given: the VMs of a macOS host, whose proxy is the proxy VM, or a Linux host's
// container sessions (D-512). No sessions print nothing; a failing counter is a warning, never "none".
func TestWarnLiveSessions(t *testing.T) {
	was := macOSHost
	t.Cleanup(func() { macOSHost = was })
	for _, tc := range []struct {
		name  string
		macOS bool
		live  func(context.Context) (int, error)
		wants []string
	}{
		{"none", true, func(context.Context) (int, error) { return 0, nil }, nil},
		{"none on Linux", false, func(context.Context) (int, error) { return 0, nil }, nil},
		{"VMs on macOS", true, func(context.Context) (int, error) { return 2, nil },
			[]string{"2 VM(s) of emu's live", "`emu reload` restarts the proxy VM", "tunnel reaches it again", "open connections are reset"}},
		{"containers on Linux", false, func(context.Context) (int, error) { return 3, nil },
			[]string{"3 session(s) live", "`emu reload` restarts the proxy", "a container session's network is rejoined", "open connections are reset"}},
		{"count fails", true, func(context.Context) (int, error) { return 0, errors.New("vm_dir is unset") }, []string{"warning: vm_dir is unset"}},
	} {
		macOSHost = tc.macOS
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
		if tc.macOS && strings.Contains(b.String(), "container") {
			t.Errorf("%s: a macOS host's warning names containers: %q", tc.name, b.String())
		}
	}
}
