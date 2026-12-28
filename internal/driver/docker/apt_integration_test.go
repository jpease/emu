//go:build integration

package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/imageext"
)

// A package a repo's policy lists in apt is in its sessions after one emu build, and the user and the read-only root
// filesystem are the base image's. Without the image an unattended run is refused with that command.
func TestAptPackageReachesTheSession(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "README")
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), fmt.Appendf(nil, "[repo.%q]\napt = [\"hello\"]\n", repo), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)
	name := imageext.Apt([]string{"hello"}).Name
	remove := func() { _ = dockercli.Docker("image", "rm", name.Tag()).Run() }
	remove()
	t.Cleanup(remove)

	const probe = `id -u; id -G; touch /usr/x 2>&1; command -v hello && hello`
	session := []string{"run", "--net", "llm", "--timeout", "5m", "shell", "--", "bash", "-c", probe}
	if r := run(t, repo, session...); r.rc == 0 || !strings.Contains(r.out, "emu build "+string(name)) {
		t.Errorf("without the image (%d); want a refusal naming emu build %s\n%s", r.rc, name, r.out)
	}
	if r := run(t, repo, "build", string(name)); r.rc != 0 {
		t.Fatalf("emu build %s failed (%d)\n%s", name, r.rc, r.out)
	}
	r := run(t, repo, session...)
	if r.rc != 0 {
		t.Fatalf("the session failed (%d)\n%s", r.rc, r.out)
	}
	for _, want := range []string{"\n1000\n1000\n", "Read-only file system", "/usr/bin/hello\nHello, world!"} {
		if !strings.Contains("\n"+strings.ReplaceAll(r.out, "\r", ""), want) {
			t.Errorf("the session's output lacks %q\n%s", want, r.out)
		}
	}
}
