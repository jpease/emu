//go:build integration

package docker

import (
	"strings"
	"testing"
)

// What a session writes to the clone's git config and hooks is named at the next start, which is warned when it is
// wider than that session. --fresh starts over. An edit of ~/.bashrc in the first session is named too, and what the
// image and emu wrote to the new HOME is not.
func TestContainerNamesChangedHooks(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	const taint, hook, config = "this workspace and its HOME were used by a session on untrusted input",
		"note: workspace: .git/hooks/pre-commit changed since the last session start", "note: workspace: .git/config changed since the last session start"
	const bashrc, changed = "note: HOME: ~/.bashrc changed since the last session start", " changed since the last session start"
	start := func(want bool, args ...string) {
		t.Helper()
		r := run(t, repo, append([]string{"run", "--timeout", "5m"}, args...)...)
		if r.rc != 0 {
			t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
		}
		for _, line := range []string{taint, hook, config, bashrc} {
			if strings.Contains(r.out, line) != want {
				t.Errorf("%q: %q printed: %v, want %v\n%s", args, line, !want, want, r.out)
			}
		}
		if n := strings.Count(r.out, changed); want && n != 3 {
			t.Errorf("%q: %d files named, want the three the session changed\n%s", args, n, r.out)
		}
	}
	start(false, "--net", "llm", "shell", "--", "bash", "-c", "echo exit 0 > .git/hooks/pre-commit && git config alias.x status && echo : >> ~/.bashrc")
	start(true, "--net", "dev", "shell", "--", "true")
	start(false, "--net", "dev", "--fresh", "--force", "shell", "--", "true")
}
