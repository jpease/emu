//go:build integration

package docker

import (
	"os/exec"
	"strings"
	"testing"
)

// While a session runs, emu diff shows the file it wrote and has not committed. The session keeps running, the host's
// refs stay as they were, and once it has ended emu diff refuses.
func TestContainerDiffOfARunningSession(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	refs := func() string {
		t.Helper()
		out, err := exec.Command("git", "-C", repo, "for-each-ref").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	stop := startSession(t, repo)
	before := refs()
	for range 2 { // the second one shows that the first left the session running
		if r := run(t, repo, "diff"); r.rc != 0 || !strings.Contains(r.out, "live-marker") || !strings.Contains(r.out, "+live\n") {
			t.Fatalf("emu diff: status %d\n%s", r.rc, r.out)
		}
	}
	if after := refs(); after != before {
		t.Errorf("host refs %q, were %q", after, before)
	}
	stop()
	if r := run(t, repo, "diff"); r.rc == 0 || !strings.Contains(r.out, "emu review") {
		t.Errorf("after the session: status %d\n%s", r.rc, r.out)
	}
}
