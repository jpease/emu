package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func worktreeGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// A linked worktree's main checkout is found; a main checkout, and a directory whose .git file claims a repo that
// does not list it, have none.
func TestMainCheckoutOfALinkedWorktree(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "app")
	worktreeGitRun(t, base, "init", "-q", "-b", "main", main)
	worktreeGitRun(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(base, "app-fix")
	worktreeGitRun(t, main, "worktree", "add", "-q", "-b", "fix", wt)
	// A crafted .git file naming the main checkout's git directory, and one naming the real worktree's admin
	// directory: git follows both, and neither is a worktree the repo lists.
	crafted := map[string]string{
		"crafted-main": "gitdir: " + filepath.Join(main, ".git") + "\n",
		"crafted-wt":   "gitdir: " + filepath.Join(main, ".git", "worktrees", "app-fix") + "\n",
	}
	for name, text := range crafted {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, tc := range []struct{ root, want string }{
		{main, ""},
		{wt, main},
		{filepath.Join(base, "crafted-main"), ""},
		{filepath.Join(base, "crafted-wt"), ""},
	} {
		if got, ok := MainCheckout(ctx, Path{Root: tc.root}); got.String() != tc.want || ok != (tc.want != "") {
			t.Errorf("MainCheckout(%s) = %s, %v; want %q", tc.root, got, ok, tc.want)
		}
	}
	// Through a symlink to the worktree, the main checkout is still found, as its real path.
	link := filepath.Join(base, "link")
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}
	if got, ok := MainCheckout(ctx, Path{Root: link}); !ok || got.String() != main {
		t.Errorf("MainCheckout(%s) = %s, %v; want %s", link, got, ok, main)
	}
	// A worktree whose admin entry was removed is no longer listed, so it keeps its own tasks.
	if err := os.RemoveAll(filepath.Join(main, ".git", "worktrees", "app-fix")); err != nil {
		t.Fatal(err)
	}
	if got, ok := MainCheckout(ctx, Path{Root: wt}); ok {
		t.Errorf("MainCheckout of a worktree its repo no longer lists = %s; want none", got)
	}
}
