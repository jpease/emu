package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// Accepting the tracker offer in a linked worktree with no table writes the main checkout's table, so the worktree
// keeps reaching the main checkout's tasks; emu doctor --task names that table in its fixes.
func TestTrackerOfferInAWorktreeWritesTheMainTable(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(base, "app"), filepath.Join(base, "app-feat")
	for _, args := range [][]string{{"-C", base, "init", "-q", "-b", "main", main}, {"-C", main, "commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", main, "remote", "add", "origin", "https://github.com/acme/app.git"},
		{"-C", main, "worktree", "add", "-q", "-b", "feat", wt}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := allowConfig(t)
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("[repo.%q]", main)
	if fix := checksByName(t, taskChecks(taskDoctorFor(t, wt, "")))["issues_repo"].Fix; !strings.Contains(fix, want) {
		t.Errorf("doctor's issues_repo fix in the worktree is %q, want %s", fix, want)
	}

	con := sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true}
	set, err := ensureTracker(context.Background(), c, p, con, wt, filepath.Join(t.TempDir(), "asked"))
	if err != nil || !set {
		t.Fatalf("ensureTracker = %v, %v", set, err)
	}
	p, err = policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if path, ok := p.RepoTable(main); !ok || path != main || p.Repo(main).IssuesRepo.String() != "acme/app" {
		t.Errorf("the main checkout's table %q, %v: issues_repo %q", path, ok, p.Repo(main).IssuesRepo)
	}
	if got := p.TaskRepo(context.Background(), repo.Path{Root: wt}); got.Root != main {
		t.Errorf("TaskRepo of the worktree = %q, want %q", got.Root, main)
	}
}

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
