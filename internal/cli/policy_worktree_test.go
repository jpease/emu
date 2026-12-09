package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/workspace"
)

// policy show on a linked worktree of a configured repo names the main repo's table as the source of its settings.
func TestPolicyShowNamesWorktreeTable(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(base, "app"), filepath.Join(base, "app-feat")
	for _, args := range [][]string{{"-C", base, "init", "-q", "-b", "main", main}, {"-C", main, "commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", main, "worktree", "add", "-q", "-b", "feat", wt}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := allowConfig(t)
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte("[repo.\""+main+"\"]\nmem = \"4g\"\nimage = \"web-test\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ dir, worktreeOf string }{{wt, main}, {main, ""}} {
		opts, _, err := emu.ScanRunArgs(nil)
		if err != nil {
			t.Fatal(err)
		}
		v := buildPolicyShow(c, p, &opts, tt.dir, workspace.KindContainer, driver.Defaults{})
		d := v.doc()
		if d.WorktreeOf != tt.worktreeOf || v.noTable {
			t.Errorf("%s: worktree_of %q noTable %v, want %q and a table", tt.dir, d.WorktreeOf, v.noTable, tt.worktreeOf)
		}
		for _, s := range d.Settings {
			if s.Key == "mem" && (s.Value != "4g" || s.Source != "policy [repo]") {
				t.Errorf("%s: mem = %+v, want 4g from policy [repo]", tt.dir, s)
			}
		}
		if note := "(via worktree of " + main + ")"; strings.Contains(v.text(), note) != (tt.worktreeOf != "") {
			t.Errorf("%s: text and %q disagree:\n%s", tt.dir, note, v.text())
		}
	}
}
