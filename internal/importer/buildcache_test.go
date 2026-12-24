package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// writeAll creates each path (relative to dir) with content.
func writeAll(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		writeFile(t, dir, n)
	}
}

var rustAndNode = repo.NewBuild([]repo.Lang{repo.LangRust, repo.LangNode}, nil).Patterns()

// commitFile commits name with content to the clone.
func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", name)
	gitT(t, dir, "commit", "-qm", "add "+name)
}

// Untracked build output stays out of the exported commit; a tracked file below a build directory and untracked
// source files that merely share a name deeper in the tree are exported.
func TestExportLeavesOutBuildOutput(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	commitFile(t, agent, "target/keep.txt", "v1\n")
	if err := os.WriteFile(filepath.Join(agent, "target/keep.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeAll(t, agent, "target/debug/app", "web/node_modules/a/index.js", "src/target/mod.rs", "new.rs")
	if _, err := runExport(t, agent, rustAndNode...); err != nil {
		t.Fatalf("export: %v", err)
	}
	files := gitT(t, agent, "ls-tree", "-r", "--name-only", workspace.WipBranch)
	for _, want := range []string{"new.rs", "src/target/mod.rs", "target/keep.txt"} {
		if !strings.Contains(files, want) {
			t.Errorf("wip tree lacks %s:\n%s", want, files)
		}
	}
	for _, bad := range []string{"target/debug/app", "web/node_modules"} {
		if strings.Contains(files, bad) {
			t.Errorf("wip tree holds build output %s:\n%s", bad, files)
		}
	}
	if got := gitT(t, agent, "show", workspace.WipBranch+":target/keep.txt"); got != "v2" {
		t.Errorf("tracked file in a build directory exported as %q, want its edit", got)
	}
}
