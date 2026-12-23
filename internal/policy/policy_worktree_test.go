package policy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
)

// gitIn runs git in dir and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// worktreeFixture is a repo with one commit and a linked worktree of it, under a resolved temp directory.
func worktreeFixture(t *testing.T) (main, wt string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt = filepath.Join(base, "app"), filepath.Join(base, "app-feat")
	gitIn(t, base, "init", "-q", "-b", "main", main)
	gitIn(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	gitIn(t, main, "worktree", "add", "-q", "-b", "feat", wt)
	return main, wt
}

// loadPolicyText writes text as a config directory's policy file and loads it.
func loadPolicyText(t *testing.T, text string) *Policy {
	t.Helper()
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWorktreeUsesMainRepoTable(t *testing.T) {
	main, wt := worktreeFixture(t)
	p := loadPolicyText(t, "[repo.\""+main+"\"]\nnet = \"llm\"\nimage = \"web-test\"\ncontext = [\"notes\"]\nbuild_output = [\"out/\"]\nverify = \"just check\"\n")
	if got, ok := p.RepoTable(wt); !ok || got != main {
		t.Fatalf("RepoTable(%s) = %q, %v; want the main repo's table %s", wt, got, ok, main)
	}
	if got := p.RepoImage(wt); got != "web-test" {
		t.Errorf("RepoImage = %q, want web-test", got)
	}
	k := p.Repo(wt)
	if !slices.Equal(k.Context, []string{"notes"}) || !slices.Equal(k.BuildOutput, []string{"out/"}) || k.Verify != "just check" {
		t.Errorf("Repo(worktree) = %+v, want the main repo's context, build_output and verify", k)
	}
	var o driver.RunOptions
	p.Apply(&o, wt, driver.Defaults{})
	if o.Net != "llm" || o.Image != "web-test" {
		t.Errorf("Apply on the worktree: net %q image %q, want llm and web-test", o.Net, o.Image)
	}
}

// A tick for a linked worktree fails on a fault in its main repo's table: dropping it would run with the defaults.
func TestLoadPolicyForAWorktreeKeepsItsMainReposFaults(t *testing.T) {
	main, wt := worktreeFixture(t)
	cfg := t.TempDir()
	for name, bad := range repoFaults {
		text := fmt.Sprintf("[repo.%q]\n%s\n", main, bad)
		for _, own := range []string{"", fmt.Sprintf("[repo.%q]\nnet = \"llm\"\n", wt)} {
			if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(text+own), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadPolicyFor(cfg, wt); err == nil {
				t.Errorf("%s (own table %v): the main repo's fault was ignored", name, own != "")
			}
		}
	}
}

func TestWorktreeOwnTableWins(t *testing.T) {
	main, wt := worktreeFixture(t)
	p := loadPolicyText(t, "[repo.\""+main+"\"]\nimage = \"web-test\"\n[repo.\""+wt+"\"]\nimage = \"other\"\n")
	if got, ok := p.RepoTable(wt); !ok || got != wt {
		t.Errorf("RepoTable(%s) = %q, %v; want its own table", wt, got, ok)
	}
	if got := p.RepoImage(wt); got != "other" {
		t.Errorf("RepoImage = %q, want the worktree's own image", got)
	}
}

// A directory whose .git file claims a configured repo's git directory, without being one of its worktrees, gets no
// table: neither pointing at an existing worktree's admin directory nor at the repo's .git itself.
func TestCraftedWorktreeGetsNoTable(t *testing.T) {
	main, wt := worktreeFixture(t)
	p := loadPolicyText(t, "[repo.\""+main+"\"]\nimage = \"web-test\"\n")
	base := filepath.Dir(main)
	for name, gitdir := range map[string]string{
		"existing worktree admin dir": filepath.Join(main, ".git", "worktrees", filepath.Base(wt)),
		"main git dir":                filepath.Join(main, ".git"),
	} {
		dir := filepath.Join(base, "crafted-"+filepath.Base(filepath.Dir(gitdir))+"-"+filepath.Base(gitdir))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, ok := p.RepoTable(dir); ok {
			t.Errorf("%s: crafted %s matched table %s", name, dir, got)
		}
		if got := p.RepoImage(dir); got != "" {
			t.Errorf("%s: crafted %s got image %q", name, dir, got)
		}
	}
}

func TestWorktreeOfUnconfiguredRepoGetsNoTable(t *testing.T) {
	main, wt := worktreeFixture(t)
	other, _ := worktreeFixture(t)
	p := loadPolicyText(t, "[repo.\""+other+"\"]\nimage = \"web-test\"\n")
	for _, root := range []string{main, wt} {
		if got, ok := p.RepoTable(root); ok {
			t.Errorf("RepoTable(%s) = %q; want no table", root, got)
		}
	}
}

// A task command run in a linked worktree names its main checkout's tasks when the worktree takes the main checkout's
// table or none, and its own when the owner gave it a table of its own, so a task's table is the one that applies
// where the command runs (D-240).
func TestTaskRepoFollowsTheWorktreesTable(t *testing.T) {
	main, wt := worktreeFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name, text, root, want string
	}{
		{"no table", "", wt, main},
		{"the main checkout's table", "[repo.\"" + main + "\"]\ntool = \"claude\"\n", wt, main},
		{"a table of its own", "[repo.\"" + main + "\"]\ntool = \"claude\"\n[repo.\"" + wt + "\"]\ntool = \"codex\"\n", wt, wt},
		{"the main checkout", "[repo.\"" + wt + "\"]\ntool = \"codex\"\n", main, main},
	} {
		p := loadPolicyText(t, tc.text)
		if got := p.TaskRepo(ctx, repo.Path{Root: tc.root}); got.String() != tc.want {
			t.Errorf("%s: TaskRepo(%s) = %s; want %s", tc.name, tc.root, got, tc.want)
		}
	}
}
