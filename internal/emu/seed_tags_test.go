package emu

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// taggedHost is a host repo with tags on main (v1, annotated), on feature (feat-1) and on an unrelated branch
// (private-1), and the seed source of feature with main as its base. A tag has feature's name.
func taggedHost(t *testing.T) (string, repo.SeedSource) {
	t.Helper()
	host, _ := agentClone(t)
	gitT(t, host, "tag", "-a", "-m", "first", "v1")
	gitT(t, host, "checkout", "-qb", "private")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "private work")
	gitT(t, host, "tag", "private-1")
	gitT(t, host, "checkout", "-qb", "feature", "main")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "feature work")
	gitT(t, host, "tag", "feat-1")
	gitT(t, host, "tag", "feature", "main")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "more feature work")
	gitT(t, host, "checkout", "-q", "main")
	gitT(t, host, "commit", "-q", "--allow-empty", "-m", "trunk moves on")
	gitT(t, host, "tag", "-a", "-m", "trunk", "trunk-1")
	src, err := repo.ResolveSeedSource(context.Background(), host, &repo.BranchName{Name: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBase(context.Background(), host, &repo.BranchName{Name: "main"}); err != nil {
		t.Fatal(err)
	}
	return host, src
}

func tagsOf(t *testing.T, dir string) string {
	t.Helper()
	return strings.ReplaceAll(gitT(t, dir, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/tags"), "\n", " ")
}

// exportedTags are the emu-tag/* branches an export of clone carries.
func exportedTags(t *testing.T, clone string) string {
	t.Helper()
	bundle, err := runExport(t, clone)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(gitT(t, clone, "bundle", "list-heads", bundle), "\n") {
		if _, name, ok := strings.Cut(l, " refs/heads/emu-tag/"); ok {
			out = append(out, name)
		}
	}
	return strings.Join(out, " ")
}

// A seed carries the host's tags on the seeded history and no other: git describe answers as on the host, and no seeded
// tag is exported or counted as unimported work, the base's included. A tag the agent makes is, also one of a seeded
// tag's name.
func TestSeedCarriesTheTagsOfItsHistory(t *testing.T) {
	t.Parallel()
	host, src := taggedHost(t)
	clone := seedClone(t, host, src)
	if got := tagsOf(t, clone); got != "feat-1 feature trunk-1 v1" {
		t.Errorf("tags in the clone = %q, want those of feature and main", got)
	}
	if out, err := exec.Command("git", "-C", clone, "cat-file", "-e", gitT(t, host, "rev-parse", "private-1")).CombinedOutput(); err == nil {
		t.Errorf("the clone holds the unrelated branch's commit: %s", out)
	}
	for _, args := range [][]string{{"describe"}, {"describe", "--tags"}} {
		if got, want := gitT(t, clone, args...), gitT(t, host, append(args, "refs/heads/feature")...); got != want {
			t.Errorf("git %q = %q, on the host %q", args, got, want)
		}
	}
	if got := gitT(t, clone, "symbolic-ref", "HEAD"); got != "refs/heads/feature" {
		t.Errorf("HEAD is on %q", got)
	}
	if got := exportedTags(t, clone); got != "" {
		t.Errorf("export made emu-tag branches of seeded tags: %q", got)
	}
	if got := statusOfClone(t, host, clone, repo.Slug{S: "s"}); got != (workspace.WorkState{}) {
		t.Errorf("unchanged clone: %+v, want nothing to lose", got)
	}
	// Still nothing to lose once the host has dropped the tag and rewritten the branch it was on.
	gitT(t, host, "tag", "-d", "trunk-1")
	gitT(t, host, "reset", "-q", "--hard", "HEAD~1")
	if got := statusOfClone(t, host, clone, repo.Slug{S: "s"}); got != (workspace.WorkState{}) {
		t.Errorf("after the host dropped a seeded tag: %+v, want nothing to lose", got)
	}

	gitT(t, clone, "checkout", "-q", "--detach")
	gitT(t, clone, "commit", "-q", "--allow-empty", "-m", "the agent's")
	gitT(t, clone, "tag", "v1", "-f")
	gitT(t, clone, "commit", "-q", "--allow-empty", "--amend", "-m", "the agent's, again")
	gitT(t, clone, "tag", "mine")
	gitT(t, clone, "checkout", "-q", "refs/heads/feature")
	if got := exportedTags(t, clone); got != "mine v1" {
		t.Errorf("emu-tag branches = %q, want the agent's two tags", got)
	}
}

// A detached seed whose HEAD is the base's tip stays detached, also with a tag of the base's name.
func TestDetachedSeedWithATagNamedLikeTheBase(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	gitT(t, host, "tag", "main")
	gitT(t, host, "checkout", "-q", "--detach")
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = src.WithBase(context.Background(), host, &repo.BranchName{Name: "main"}); err != nil {
		t.Fatal(err)
	}
	clone := seedClone(t, host, src)
	if got := gitT(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "" {
		t.Errorf("detached seed has local branches %q", got)
	}
	if got := tagsOf(t, clone); got != "main" {
		t.Errorf("tags = %q, want main", got)
	}
}

// A sync adds the host's new tags and moves the ones the host moved, with no new commit needed. It keeps a tag the agent
// made or moved, and none of the host's tags is exported afterwards.
func TestSyncRefreshesTheHostsTags(t *testing.T) {
	t.Parallel()
	host, src := taggedHost(t)
	clone := seedClone(t, host, src)
	gitT(t, clone, "commit", "-q", "--allow-empty", "-m", "the agent's")
	gitT(t, clone, "tag", "v2")
	gitT(t, clone, "tag", "-f", "feat-1")
	agents := gitT(t, clone, "rev-parse", "HEAD")

	gitT(t, host, "tag", "-a", "-m", "again", "-f", "v1", "main")
	gitT(t, host, "tag", "-a", "-m", "new", "v3", "main")
	gitT(t, host, "tag", "v2", "main")
	gitT(t, host, "tag", "-f", "feat-1", "main")
	out, err := runSync(t, host, clone, src)
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	for _, tag := range []string{"v1", "v3"} {
		if got, want := gitT(t, clone, "rev-parse", "refs/tags/"+tag), gitT(t, host, "rev-parse", "refs/tags/"+tag); got != want {
			t.Errorf("%s after the sync = %s, want the host's %s", tag, got, want)
		}
	}
	for _, tag := range []string{"v2", "feat-1"} {
		if got := gitT(t, clone, "rev-parse", "refs/tags/"+tag); got != agents {
			t.Errorf("the sync moved the agent's tag %s to %s", tag, got)
		}
		if !strings.Contains(string(out), "\n  "+tag+"\n") {
			t.Errorf("sync does not say it kept %s:\n%s", tag, out)
		}
	}
	if got := exportedTags(t, clone); got != "" {
		t.Errorf("emu-tag branches = %q; a branch holds the agent's tags and the rest are the host's", got)
	}

	// A workspace seeded without tags gets them at its next sync, and they are not exported either.
	old := seedClone(t, host, src)
	for _, tag := range strings.Fields(tagsOf(t, old)) {
		gitT(t, old, "update-ref", "-d", "refs/tags/"+tag)
	}
	if err := os.Remove(filepath.Join(old, ".git", "emu-host-tags")); err != nil {
		t.Fatal(err)
	}
	if out, err := runSync(t, host, old, src); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if got, want := tagsOf(t, old), "feat-1 feature trunk-1 v1 v2 v3"; got != want {
		t.Errorf("tags after the first sync = %q, want %q", got, want)
	}
	if got := exportedTags(t, old); got != "" {
		t.Errorf("export made emu-tag branches of synced tags: %q", got)
	}
}
