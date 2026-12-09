package emu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runEntrypoint runs image/emu-entrypoint.sh with the image's rustup tree at src and RUSTUP_HOME at dst.
func runEntrypoint(t *testing.T, src, dst string) {
	t.Helper()
	cmd := exec.Command("bash", "image/emu-entrypoint.sh", "true")
	cmd.Env = append(os.Environ(), "EMU_RUSTUP_SRC="+src, "RUSTUP_HOME="+dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, out)
	}
}

// A session that replaces the image toolchain's cargo in HOME, or its whole bin directory, gets the image's link
// back at the next start; what rustup added beside it stays.
func TestEntrypointRestoresImageToolchainLinks(t *testing.T) {
	tmp := t.TempDir()
	src, dst := filepath.Join(tmp, "opt-rustup"), filepath.Join(tmp, "home", ".rustup")
	image := filepath.Join(src, "toolchains", "1.0-x", "bin")
	if err := os.MkdirAll(image, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"cargo", "rustc"} {
		if err := os.WriteFile(filepath.Join(image, f), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "settings.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dst, "toolchains", "1.0-x", "bin")
	want := func(when string) {
		t.Helper()
		for _, f := range []string{"cargo", "rustc"} {
			if got, err := os.Readlink(filepath.Join(bin, f)); err != nil || got != filepath.Join(image, f) {
				t.Errorf("%s: %s -> %q, %v; want the image's", when, f, got, err)
			}
		}
	}
	runEntrypoint(t, src, dst)
	want("first start")

	if err := os.Remove(filepath.Join(bin, "cargo")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte("#!/bin/sh\necho planted\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "rust-analyzer"), []byte("added"), 0o755); err != nil {
		t.Fatal(err)
	}
	runEntrypoint(t, src, dst)
	want("replaced cargo")
	if _, err := os.Stat(filepath.Join(bin, "rust-analyzer")); err != nil {
		t.Errorf("an added component's binary went: %v", err)
	}

	if err := os.RemoveAll(bin); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tmp, bin); err != nil {
		t.Fatal(err)
	}
	runEntrypoint(t, src, dst)
	want("bin replaced by a link")
}

// The entrypoint points each tool's HOME context file at the emu guide with one marked block: a second start does not
// add another, the file's own text stays, and a session with no guide leaves HOME alone.
func TestEntrypointPointsToolsAtTheGuide(t *testing.T) {
	tmp := t.TempDir()
	home, ctx := filepath.Join(tmp, "home"), filepath.Join(tmp, "ctx")
	for _, d := range []string{home, ctx, filepath.Join(home, ".claude")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	own := filepath.Join(home, ".claude", "CLAUDE.md")
	if err := os.WriteFile(own, []byte("my own rule\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		cmd := exec.Command("bash", "image/emu-entrypoint.sh", "true")
		cmd.Env = append(os.Environ(), "HOME="+home, "EMU_CONTEXT="+ctx, "EMU_RUSTUP_SRC="+filepath.Join(tmp, "none"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("entrypoint: %v\n%s", err, out)
		}
	}
	run() // no guide staged: nothing written
	if got, _ := os.ReadFile(own); string(got) != "my own rule\n" {
		t.Fatalf("a session without a guide changed %s: %q", own, got)
	}
	if err := os.WriteFile(filepath.Join(ctx, "emu-guide.md"), []byte("guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	run()
	run()
	got, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(got), "<!-- emu:begin -->"); n != 1 || !strings.HasPrefix(string(got), "my own rule\n") ||
		!strings.Contains(string(got), ctx+"/emu-guide.md") || !strings.Contains(string(got), "start of the session") ||
		!strings.Contains(string(got), "~/emu-handoff.md") {
		t.Fatalf("want the file's own text and one block naming the guide, got:\n%s", got)
	}
	for _, f := range []string{".codex/AGENTS.md", ".gemini/GEMINI.md", ".omp/agent/AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(home, f)); err != nil {
			t.Errorf("no pointer in %s: %v", f, err)
		}
	}
}
