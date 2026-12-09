//go:build integration

package docker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A session of a repo whose policy selects the shell-prompt extension lists the extension's Windows target in a new
// HOME: only a session's entrypoint seeds rustup state, and it links the image's toolchain, not the base image's.
// It builds nothing: it is skipped unless `emu build shell-prompt` has produced emu-shell-prompt:latest.
func TestShellPromptSessionListsWindowsTarget(t *testing.T) {
	needDocker(t)
	out, err := exec.Command("docker", "image", "inspect", "--format", `{{index .Config.Labels "emu.image"}}`, "emu-shell-prompt:latest").Output()
	if err != nil || strings.TrimSpace(string(out)) != "shell-prompt" {
		t.Skip("emu-shell-prompt:latest is not built (emu build shell-prompt)")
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
	if !strings.Contains(r.out, "image=emu-shell-prompt:latest") {
		t.Errorf("session did not start from the extension image\n%s", r.out)
	}
	if !strings.Contains(r.out, "x86_64-pc-windows-gnu") {
		t.Errorf("rustup lists no x86_64-pc-windows-gnu target in a new HOME\n%s", r.out)
	}
	if strings.Contains(r.out, "Read-only file system") {
		t.Errorf("a helper container ran the image entrypoint\n%s", r.out)
	}
}
