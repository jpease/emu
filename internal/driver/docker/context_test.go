package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// The include tar holds exactly the checked paths, relative to the repo root, so the container's
// `tar -xf /in/inc.tar -C /work/repo` puts a policy include such as vendor/ at /work/repo/vendor; a path swapped for
// a symlink out of the repo after the check is refused before tar reads it.
func TestTarPathsReachesTheClone(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	for _, f := range []string{"vendor/serde/src/lib.rs", "vendor/.cargo-checksum.json", "data/a.csv", "src/main.rs"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := repo.Path{Root: dir}
	paths, err := repo.ParseIncludePaths(root, "policy include", []string{"vendor"})
	if err != nil {
		t.Fatal(err)
	}
	c := &config.Config{TmpDir: t.TempDir()}
	tmp, err := driver.TarPaths(c, context.Background(), root, config.TempInclude, includeTar, paths)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	work := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("tar", "-xf", filepath.Join(tmp, "inc.tar"), "-C", work).CombinedOutput(); err != nil {
		t.Fatalf("extract: %v\n%s", err, out)
	}
	for _, f := range []string{"vendor/serde/src/lib.rs", "vendor/.cargo-checksum.json"} {
		if b, err := os.ReadFile(filepath.Join(work, f)); err != nil || string(b) != f {
			t.Errorf("%s in the clone: %q, %v", f, b, err)
		}
	}
	for _, f := range []string{"data", "src"} {
		if _, err := os.Lstat(filepath.Join(work, f)); err == nil {
			t.Errorf("%s was copied without being included", f)
		}
	}

	if err := os.RemoveAll(filepath.Join(dir, "vendor")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "vendor")); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.TarPaths(c, context.Background(), root, config.TempInclude, includeTar, paths); err == nil || !strings.Contains(err.Error(), "policy include") {
		t.Errorf("swapped include: %v", err)
	}
}

// The host's context record lists what the last refresh copied; a line emu would not have written is never passed
// on for deletion.
func TestReadContextRecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	slug := repo.Slug{S: "app-abc123"}
	if got, err := readContextRecord(c, slug); err != nil || got != nil {
		t.Fatalf("no record: %q, %v", got, err)
	}
	rec := contextRecord(c, slug)
	if err := os.MkdirAll(filepath.Dir(rec), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec, []byte("AGENTS.md\n.claude\n../escape\n/abs\n.git/hooks\n*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readContextRecord(c, slug)
	if err != nil || !slices.Equal(got, []string{"AGENTS.md", ".claude"}) {
		t.Errorf("record = %q, %v", got, err)
	}
}

// The docker route's context refresh must write the tar name wsscript.ContextScript extracts: the real script runs
// with /in mapped to the dir the route's own tar call fills.
func TestContextTarNameMatchesContextScript(t *testing.T) {
	if !strings.Contains(wsscript.ContextScript, "/in/"+contextTar) {
		t.Fatalf("ContextScript does not extract /in/%s", contextTar)
	}
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "notes", "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := repo.Path{Root: src}
	paths, err := repo.ParseIncludePaths(root, "policy context", []string{"notes"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := driver.TarPaths(&config.Config{TmpDir: t.TempDir()}, context.Background(), root, config.TempContext, contextTar, paths)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(in) }()

	base := t.TempDir()
	agent := filepath.Join(base, "repo")
	if out, err := exec.Command("git", "init", "-q", agent).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	script := strings.NewReplacer("/work/repo", agent, "/work/.context", filepath.Join(base, ".context"), "/in/"+contextTar, filepath.Join(in, contextTar)).Replace(wsscript.ContextScript)
	cmd := exec.Command("bash", "-c", script, "emu", "notes", "--")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("context script: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(filepath.Join(agent, "notes", "a.txt")); err != nil || string(b) != "hi" {
		t.Errorf("context copy: %q, %v", b, err)
	}
}
