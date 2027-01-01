package repo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// bundledCommits makes the bundle of src and returns every commit in its pack. The check must have been asked about
// exactly those.
func bundledCommits(t *testing.T, host string, src SeedSource) []string {
	t.Helper()
	var asked []string
	src = src.WithCheck(func(_ context.Context, h SeedHistory) error {
		for _, p := range h.Parts {
			asked = append(asked, p.Commits...)
		}
		return nil
	})
	bundle, into := filepath.Join(t.TempDir(), "b"), t.TempDir()
	if err := MakeBundle(context.Background(), host, src, bundle); err != nil {
		t.Fatal(err)
	}
	gitT(t, into, "init", "-q", "--bare")
	gitT(t, into, "bundle", "unbundle", bundle)
	var sent []string
	for l := range strings.Lines(gitT(t, into, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)")) {
		if c, ok := strings.CutPrefix(strings.TrimSpace(l), "commit "); ok {
			sent = append(sent, c)
		}
	}
	slices.Sort(asked)
	slices.Sort(sent)
	if !slices.Equal(asked, sent) {
		t.Errorf("the check was asked about %q, and the bundle holds %q", asked, sent)
	}
	return sent
}

// commitName commits a file called name in dir and returns the commit.
func commitName(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	return gitT(t, dir, "rev-parse", "HEAD")
}

// A sync after a merge cuts the merge and, behind it, the first commit of the merged branch. No branch of the bundle
// reaches that one, and its cut brings it.
func TestTheCheckSeesACutBehindAMerge(t *testing.T) {
	t.Parallel()
	host := limitsRepo(t)
	commitName(t, host, "base")
	gitT(t, host, "checkout", "-q", "-b", "work")
	synced := commitName(t, host, "work")
	gitT(t, host, "checkout", "-q", "main")
	first := commitName(t, host, "first")
	commitName(t, host, "second")
	gitT(t, host, "checkout", "-q", "work")
	gitT(t, host, "-c", "user.name=t", "-c", "user.email=t@t", "merge", "-q", "--no-edit", "main")
	sent := bundledCommits(t, host, SeedSource{branch: "work"}.WithDepth(3, synced))
	if merge := gitT(t, host, "rev-parse", "HEAD"); !slices.Contains(sent, merge) || !slices.Contains(sent, first) {
		t.Errorf("sent %q, want the merge %s and %s, which joins the clone's history", sent, merge, first)
	}
}

// The base's depth can reach behind the commit the branch is cut at. That commit cuts both, and nothing older is sent.
func TestACutBehindAnotherIsNotSent(t *testing.T) {
	t.Parallel()
	host := limitsRepo(t)
	behind := commitName(t, host, "behind")
	cut := commitName(t, host, "cut")
	gitT(t, host, "checkout", "-q", "-b", "trunk")
	base := commitName(t, host, "base")
	gitT(t, host, "checkout", "-q", "main")
	y := commitName(t, host, "y")
	tip := commitName(t, host, "tip")
	want := []string{cut, base, y, tip}
	slices.Sort(want)
	sent := bundledCommits(t, host, SeedSource{branch: "main", base: "trunk"}.WithDepth(3, ""))
	if !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q, without %s", sent, want, behind)
	}
}

// A shallow copy of a submodule brings the cut of the recorded commit's history, and no commit of another branch the
// copy is cut on.
func TestAnotherCutOfASubmoduleIsNotSent(t *testing.T) {
	t.Parallel()
	lib, host := limitsRepo(t), limitsRepo(t)
	commitName(t, lib, "one")
	recorded := commitName(t, lib, "two")
	gitT(t, lib, "checkout", "-q", "--orphan", "side")
	side := commitName(t, lib, "side")
	gitT(t, lib, "checkout", "-q", "main")
	gitT(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--depth", "1", "file://"+lib, "lib")
	commitAll(t, host)
	gitT(t, filepath.Join(host, "lib"), "-c", "protocol.file.allow=always", "fetch", "-q", "--depth", "1", "file://"+lib, "side:refs/heads/side")
	for _, depth := range []int{0, 1} {
		sent := bundledCommits(t, host, SeedSource{branch: "main"}.WithDepth(depth, ""))
		if !slices.Contains(sent, recorded) || slices.Contains(sent, side) {
			t.Errorf("depth %d: sent %q, want %s and not %s", depth, sent, recorded, side)
		}
	}
}

// The check stops a bundle before it is written. It is asked about the history the bundle then holds: a commit made
// while it ran, which it did not see, is not sent.
func TestMakeBundleAsksTheCheck(t *testing.T) {
	t.Parallel()
	dir := limitsRepo(t)
	head := gitT(t, dir, "rev-parse", "HEAD")
	bundle := filepath.Join(t.TempDir(), "b")
	src := SeedSource{branch: "main"}
	no := errors.New("no")
	err := MakeBundle(context.Background(), dir, src.WithCheck(func(_ context.Context, h SeedHistory) error {
		if len(h.Parts) != 1 || strings.Join(h.Parts[0].Commits, " ") != head {
			t.Errorf("the check got %+v, want %s alone", h, head)
		}
		return no
	}), bundle)
	if _, serr := os.Stat(bundle); !errors.Is(err, no) || !os.IsNotExist(serr) {
		t.Errorf("err = %v, the bundle: %v", err, serr)
	}
	moves := func(context.Context, SeedHistory) error {
		gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "meanwhile")
		return nil
	}
	if err := MakeBundle(context.Background(), dir, src.WithCheck(moves), bundle); err == nil || !strings.Contains(err.Error(), "moved while emu read it") {
		t.Errorf("a branch that moved: %v", err)
	}
	if err := MakeBundle(context.Background(), dir, src.WithCheck(func(context.Context, SeedHistory) error { return nil }), bundle); err != nil {
		t.Errorf("a check that passes: %v", err)
	}
}
