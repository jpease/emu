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

// imageToolchain makes src the rustup tree of an image whose one toolchain, its default, is name.
func imageToolchain(t *testing.T, src, name string) {
	t.Helper()
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	tc := filepath.Join(src, "toolchains", name)
	for f, text := range map[string]string{
		filepath.Join(tc, "bin", "cargo"):                 "cargo " + name,
		filepath.Join(tc, "bin", "rustc"):                 "rustc " + name,
		filepath.Join(tc, "lib", "librustc_driver-1.so"):  "driver " + name,
		filepath.Join(tc, "lib", "rustlib", "components"): "cargo",
		filepath.Join(tc, "share", "doc"):                 "doc",
		filepath.Join(src, "settings.toml"):               "version = \"12\"\ndefault_toolchain = \"" + name + "\"\n\n[overrides]\n",
	} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEntrypointReplacesAnEarlierImagesToolchain(t *testing.T) {
	tmp := t.TempDir()
	src, dst := filepath.Join(tmp, "opt-rustup"), filepath.Join(tmp, "home", ".rustup")
	settings := filepath.Join(dst, "settings.toml")
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	imageToolchain(t, src, "1.0-x")
	runEntrypoint(t, src, dst)
	// rustup installed 0.9-x (real files) and recorded an override in this HOME.
	own := filepath.Join(dst, "toolchains", "0.9-x", "bin", "rustc")
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("own"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(read(settings)+"\"/work/repo\" = \"0.9-x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A start killed while it deleted a stale toolchain.
	leftover := filepath.Join(dst, "toolchains", ".stale.0.8-x")
	if err := os.MkdirAll(filepath.Join(leftover, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}

	imageToolchain(t, src, "1.1-x")
	runEntrypoint(t, src, dst)
	if got := read(settings); !strings.Contains(got, "default_toolchain = \"1.1-x\"\n") || !strings.Contains(got, "\"/work/repo\" = \"0.9-x\"") {
		t.Errorf("settings.toml:\n%s\nwant the new default and the override kept", got)
	}
	for _, gone := range []string{filepath.Join(dst, "toolchains", "1.0-x"), leftover, filepath.Join(dst, "toolchains", ".stale.1.0-x")} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s stays: %v", gone, err)
		}
	}
	if got := read(filepath.Join(dst, "toolchains", "1.1-x", "bin", "cargo")); got != "cargo 1.1-x" {
		t.Errorf("cargo reads %q", got)
	}
	if read(own) != "own" {
		t.Error("a toolchain rustup installed went")
	}

	// A default the owner chose, on an installed toolchain, survives the next image.
	if err := os.WriteFile(settings, []byte("default_toolchain = \"0.9-x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	imageToolchain(t, src, "1.2-x")
	runEntrypoint(t, src, dst)
	if got := read(settings); got != "default_toolchain = \"0.9-x\"\n" {
		t.Errorf("settings.toml %q; want the owner's default", got)
	}
}

func TestEntrypointReseedsAfterAFailedCopy(t *testing.T) {
	tmp := t.TempDir()
	src, dst, stub := filepath.Join(tmp, "opt-rustup"), filepath.Join(tmp, "home", ".rustup"), filepath.Join(tmp, "stub")
	imageToolchain(t, src, "1.0-x")
	if err := os.Mkdir(filepath.Join(src, "toolchains", "1.0-x", "etc"), 0o755); err != nil { // empty: not a failure
		t.Fatal(err)
	}
	if err := os.Mkdir(stub, 0o755); err != nil {
		t.Fatal(err)
	}
	// A full disk: cp of the driver writes a part and fails.
	const cp = "#!/bin/sh\nfor a; do last=$a; done\ncase $last in *librustc_driver*) printf part >\"$last\"; exit 1 ;; esac\nexec /bin/cp \"$@\"\n"
	if err := os.WriteFile(filepath.Join(stub, "cp"), []byte(cp), 0o755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", stub+string(os.PathListSeparator)+path)
	runEntrypoint(t, src, dst)
	if left, err := os.ReadDir(filepath.Join(dst, "toolchains")); err != nil || len(left) != 0 {
		t.Errorf("after a failed copy HOME holds %v, %v; want no toolchain", left, err)
	}
	t.Setenv("PATH", path)
	runEntrypoint(t, src, dst)
	if b, err := os.ReadFile(filepath.Join(dst, "toolchains", "1.0-x", "lib", "librustc_driver-1.so")); err != nil || string(b) != "driver 1.0-x" {
		t.Errorf("not seeded again: %q %v", b, err)
	}
}

func TestEntrypointGuideBlockWithoutFinalNewline(t *testing.T) {
	const block = "<!-- emu:begin -->"
	damaged := "my own rule" + block + "\nstale\n<!-- emu:end -->\n" + block + "\nstale\n<!-- emu:end -->\n"
	for name, text := range map[string]string{"no final newline": "my own rule", "damaged by an earlier emu": damaged,
		"text after the block": block + "\nstale\n<!-- emu:end -->\nmy own rule\n"} {
		tmp := t.TempDir()
		own, ctx := filepath.Join(tmp, "home", ".claude", "CLAUDE.md"), filepath.Join(tmp, "ctx")
		for p, s := range map[string]string{own: text, filepath.Join(ctx, "emu-guide.md"): "guide"} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			cmd := exec.Command("bash", "image/emu-entrypoint.sh", "true")
			cmd.Env = append(os.Environ(), "HOME="+filepath.Join(tmp, "home"), "EMU_CONTEXT="+ctx, "EMU_RUSTUP_SRC="+filepath.Join(tmp, "none"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", name, err, out)
			}
		}
		got, err := os.ReadFile(own)
		if err != nil || !strings.HasPrefix(string(got), "my own rule\n"+block+"\n") || strings.Count(string(got), block) != 1 || strings.Contains(string(got), "stale") {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
}

// A context file that cannot be read is not replaced by the block alone. A failing awk stands in for the read, as
// file modes do not stop a test that runs as root.
func TestEntrypointLeavesAnUnreadableContextFile(t *testing.T) {
	tmp := t.TempDir()
	own, ctx := filepath.Join(tmp, "home", ".claude", "CLAUDE.md"), filepath.Join(tmp, "ctx")
	for p, s := range map[string]string{own: "my own rule\n", filepath.Join(ctx, "emu-guide.md"): "guide",
		filepath.Join(tmp, "stub", "awk"): "#!/bin/sh\nexit 2\n"} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", filepath.Join(tmp, "stub")+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd := exec.Command("bash", "image/emu-entrypoint.sh", "true")
	cmd.Env = append(os.Environ(), "HOME="+filepath.Join(tmp, "home"), "EMU_CONTEXT="+ctx, "EMU_RUSTUP_SRC="+filepath.Join(tmp, "none"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(own); err != nil || string(got) != "my own rule\n" {
		t.Errorf("%q, %v; want the file as it was", got, err)
	}
	if left, err := os.ReadDir(filepath.Dir(own)); err != nil || len(left) != 1 {
		t.Errorf("temporary files stay: %v, %v", left, err)
	}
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
