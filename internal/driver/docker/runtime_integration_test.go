//go:build integration

package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	repopkg "github.com/jpease/emu/internal/repo"
)

// container_runtime reaches the session's container, and the egress self-check passes in it. CI has no sandboxed
// runtime, so the key names the runtime every Docker Engine lists beside its default "runc". A name Docker does not
// list is refused.
func TestContainerRuntimeKeyReachesTheSession(t *testing.T) {
	needContainerRoute(t)
	first, second := newRepo(t, "go.mod"), newRepo(t, "go.mod")
	cfg := t.TempDir()
	t.Setenv("EMU_CONFIG", cfg) // after newRepo, whose cleanup runs once it is restored
	setRuntime := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte("container_runtime = \""+name+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	slug, err := repopkg.SlugOf(repopkg.Path{Root: first})
	if err != nil {
		t.Fatal(err)
	}
	const other = "io.containerd.runc.v2"
	setRuntime(other)
	stop := startSession(t, first) // it is ready only after its self-check has passed
	name := dockerOut("ps", "--filter", "label="+sessionLabel, "--filter", "label="+slugLabel(slug), "--format", "{{.Names}}")
	if got := dockerOut("inspect", "--format", "{{.HostConfig.Runtime}}", name); got != other {
		t.Errorf("session container %q runs in %q, want %q", name, got, other)
	}
	stop()
	setRuntime("emu-no-such-runtime")
	if r := run(t, second, "run", "--timeout", "1m", "shell", "--", "true"); r.rc == 0 ||
		!strings.Contains(r.out, "emu-no-such-runtime") || !strings.Contains(r.out, "fix: ") {
		t.Errorf("an unlisted runtime: status %d\n%s", r.rc, r.out)
	}
}
