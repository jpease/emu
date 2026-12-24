package emu

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

func mustSlug(t *testing.T, s string) repopkg.Slug {
	t.Helper()
	slug, err := repopkg.ParseSlug(s)
	if err != nil {
		t.Fatal(err)
	}
	return slug
}

func TestReposNamed(t *testing.T) {
	t.Parallel()
	a := mustSlug(t, "emu-1a2b3c")
	b := mustSlug(t, "emu-4d5e6f")
	other := mustSlug(t, "web-aaaaaa")
	ws := []workspace.Info{
		{Slug: a, Repo: "/work/one/emu"},
		{Slug: a, Repo: "/work/one/emu"}, // the same repo on a second route
		{Slug: b, Repo: "/work/two/emu"},
		{Slug: other, Repo: "/work/web"},
		{Slug: mustSlug(t, "emu-000000"), Repo: ""},
	}
	got := reposNamed("emu", ws)
	if len(got) != 2 || got[0].Slug != a || got[0].Repo != "/work/one/emu" || got[1].Slug != b {
		t.Fatalf("reposNamed(emu) = %+v", got)
	}
	if got := reposNamed("web", ws); len(got) != 1 || got[0].Slug != other {
		t.Fatalf("reposNamed(web) = %+v", got)
	}
	if got := reposNamed("em", ws); len(got) != 0 {
		t.Fatalf("a partial name matched: %+v", got)
	}
	if got := reposNamed("emu", nil); len(got) != 0 {
		t.Fatalf("no workspaces matched: %+v", got)
	}
}

func TestResolveTargetRepoName(t *testing.T) {
	t.Parallel()
	a := mustSlug(t, "emu-1a2b3c")
	b := mustSlug(t, "emu-4d5e6f")
	one := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: a, Repo: "/work/one/emu"}}}
	two := workspace.Inventory{Complete: true, WS: []workspace.Info{
		{Slug: a, Repo: "/work/one/emu"},
		{Slug: b, Repo: "/work/two/emu"},
	}}

	slug, given, err := resolveTarget("emu", one)
	if err != nil || slug != a || given != nil {
		t.Fatalf("one match: slug %v given %v err %v", slug, given, err)
	}

	// A workspace name wins over a repo name of the same shape.
	slug, _, err = resolveTarget("emu-4d5e6f", two)
	if err != nil || slug != b {
		t.Fatalf("workspace name: slug %v err %v", slug, err)
	}

	_, _, err = resolveTarget("emu", two)
	if err == nil {
		t.Fatal("several matches resolved")
	}
	for _, want := range []string{"names 2 repos", "emu-1a2b3c  /work/one/emu", "emu-4d5e6f  /work/two/emu"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	}

	_, _, err = resolveTarget("nothing", two)
	if err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Fatalf("no match: err %v", err)
	}
}

// The destructive decisions use the inventory read under the lock, not the one read to resolve the target.
func TestLockedTargetUsesFreshRead(t *testing.T) {
	t.Parallel()
	a := mustSlug(t, "emu-1a2b3c")
	b := mustSlug(t, "emu-4d5e6f")
	stale := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: a, Repo: "/work/one/emu"}}}

	// The session that held a's work ended: a's workspace is gone from the fresh read.
	gone := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: b, Repo: "/work/two/emu"}}}
	if _, _, err := lockedTarget("emu-1a2b3c", a, gone, false); err == nil || !strings.Contains(err.Error(), "no workspace") {
		t.Fatalf("vanished workspace: err %v", err)
	}

	// A second repo with the same basename appeared after the first read: the name is now ambiguous.
	ambiguous := workspace.Inventory{Complete: true, WS: []workspace.Info{
		{Slug: a, Repo: "/work/one/emu"},
		{Slug: b, Repo: "/work/two/emu"},
	}}
	if _, _, err := lockedTarget("emu", a, ambiguous, false); err == nil || !strings.Contains(err.Error(), "names 2 repos") {
		t.Fatalf("ambiguous name: err %v", err)
	}

	// The name now resolves to another repo: refuse rather than delete a different one.
	moved := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: b, Repo: "/work/emu"}}}
	if _, _, err := lockedTarget("emu", a, moved, false); err == nil || !strings.Contains(err.Error(), "now names") {
		t.Fatalf("changed target: err %v", err)
	}

	// Only the fresh workspaces are returned, even when the stale read had others.
	fresh := workspace.Inventory{Complete: true, WS: []workspace.Info{
		{Slug: a, Repo: "/work/one/emu", Kind: workspace.KindContainer},
		{Slug: a, Repo: "/work/one/emu", Kind: workspace.KindMacOS},
	}}
	mine, given, err := lockedTarget("emu-1a2b3c", a, fresh, false)
	if err != nil || given != nil || len(mine) != 2 {
		t.Fatalf("fresh read: mine %+v given %v err %v", mine, given, err)
	}
	if _, _, err := lockedTarget("emu-1a2b3c", a, stale, false); err != nil {
		t.Fatalf("stale read still names a: %v", err)
	}
}

func TestResolveTargetAmbiguousDirectory(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for _, d := range []string{"app", "plain", "plain-4d5e6f"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	mono, err := repopkg.ResolveRepo(context.Background(), ".")
	if err != nil {
		t.Fatal(err)
	}
	monoSlug, err := repopkg.SlugOf(mono)
	if err != nil {
		t.Fatal(err)
	}
	appSlug := mustSlug(t, "app-1a2b3c")
	inv := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: appSlug, Repo: "/work/app"}}}

	_, _, err = resolveTarget("app", inv)
	if err == nil {
		t.Fatal("ambiguous name resolved")
	}
	for _, want := range []string{"emu rm ./app", "emu rm app-1a2b3c"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	}

	slug, given, err := resolveTarget("./app", inv)
	if err != nil || slug != monoSlug || given == nil {
		t.Fatalf("./app: slug %v given %v err %v", slug, given, err)
	}

	slug, _, err = resolveTarget("plain", inv)
	if err != nil || slug != monoSlug {
		t.Fatalf("unmatched directory: slug %v err %v", slug, err)
	}

	// A workspace-name match refuses too.
	byName := workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: mustSlug(t, "plain-4d5e6f"), Repo: ""}}}
	if _, _, err = resolveTarget("plain-4d5e6f", byName); err == nil {
		t.Fatal("directory named like a workspace resolved")
	}

	// A work-tree root keeps the directory meaning.
	t.Chdir(filepath.Dir(root))
	slug, _, err = resolveTarget(filepath.Base(root), workspace.Inventory{Complete: true, WS: []workspace.Info{{Slug: appSlug, Repo: "/work/" + filepath.Base(root)}}})
	if err != nil || slug != monoSlug {
		t.Fatalf("work-tree root: slug %v err %v", slug, err)
	}
}

// A repo that has task workspaces is still one repo by bare name, and the name resolves to the repo's slug, not a
// task workspace's.
func TestBareNameWithTaskWorkspaces(t *testing.T) {
	t.Parallel()
	parent := mustSlug(t, "emu-1a2b3c")
	task1 := mustSlug(t, "emu-1a2b3c.fix-aabbcc")
	task2 := mustSlug(t, "emu-1a2b3c.doc-ddeeff")
	inv := workspace.Inventory{Complete: true, WS: []workspace.Info{
		{Slug: task1, Repo: "/work/emu", Task: "fix", Parent: parent},
		{Slug: parent, Repo: "/work/emu"},
		{Slug: task2, Repo: "/work/emu", Task: "doc", Parent: parent},
	}}
	if got := reposNamed("emu", inv.WS); len(got) != 1 || got[0].Slug != parent {
		t.Fatalf("reposNamed = %+v, want the one parent repo", got)
	}
	if slug, _, err := resolveTarget("emu", inv); err != nil || slug != parent {
		t.Fatalf("resolveTarget(emu) = %v, %v", slug, err)
	}
	onlyTasks := workspace.Inventory{Complete: true, WS: inv.WS[:1]}
	if slug, _, err := resolveTarget("emu", onlyTasks); err != nil || slug != parent {
		t.Fatalf("a repo with only a task workspace: %v, %v", slug, err)
	}
}
