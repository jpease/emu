//go:build integration

package docker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/testinstance"
)

// A session of a repo whose policy selects the shell-prompt extension lists the extension's Windows target in a new
// HOME: only a session's entrypoint seeds rustup state, and it links the image's toolchain, not the base image's.
// It builds nothing: it fails unless `just integration-images` has built the extension's image for the tests' instance.
func TestShellPromptSessionListsWindowsTarget(t *testing.T) {
	needContainerRoute(t)
	tag := imageext.Name("shell-prompt").Tag()
	out, err := exec.Command("docker", "image", "inspect", "--format", `{{index .Config.Labels "emu.image"}}`, tag).Output()
	if err != nil || strings.TrimSpace(string(out)) != "shell-prompt" {
		t.Fatalf("%s is not built; from the checkout's root run: %s", tag, testinstance.BuildCommand)
	}
	repo := newRepo(t, "Cargo.toml")
	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nimage = \"shell-prompt\"\n", repo)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg) // after newRepo, whose cleanup runs once it is restored

	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "rustup", "target", "list", "--installed")
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "image="+tag) {
		t.Errorf("session did not start from the extension image\n%s", r.out)
	}
	if !strings.Contains(r.out, "x86_64-pc-windows-gnu") {
		t.Errorf("rustup lists no x86_64-pc-windows-gnu target in a new HOME\n%s", r.out)
	}
	if strings.Contains(r.out, "Read-only file system") {
		t.Errorf("a helper container ran the image entrypoint\n%s", r.out)
	}
}
