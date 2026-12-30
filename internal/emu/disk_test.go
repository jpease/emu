package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// orphanOne deletes the source repo of one of the fixture's two workspaces and returns it and the other.
func orphanOne(t *testing.T, roots map[repo.Slug]repo.Path) (gone, kept repo.Slug) {
	t.Helper()
	for slug := range roots {
		if gone == (repo.Slug{}) {
			gone = slug
		} else {
			kept = slug
		}
	}
	if err := os.RemoveAll(roots[gone].String()); err != nil {
		t.Fatal(err)
	}
	return gone, kept
}

func fillFile(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", n)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiskReportsEachCategoryWithItsCommand(t *testing.T) {
	c, _, roots := gcFixture(t)
	gone, kept := orphanOne(t, roots)
	fillFile(t, filepath.Join(proxy.GoModCacheDir(c), "cache", "mod.zip"), 1<<20)
	fillFile(t, filepath.Join(transcripts.Dir(c, kept), "snap", "manifest.json"), 2)

	if err := os.MkdirAll(transcripts.Dir(c, gone), 0o700); err != nil {
		t.Fatal(err)
	}

	var err error
	out := stdoutOf(t, func() { err = Disk(c) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`(?m)^workspaces +` + (4 * sys.GiB).Short() + ` +2 workspaces.* emu gc --older-than 30d$`,
		regexp.QuoteMeta(gone.String()) + `.*repo moved or deleted +emu rm --archive '<dir>' ` + regexp.QuoteMeta(gone.String()),
		`(?m)^Go module cache +` + sys.MiB.Short() + ` `,
		`(?m)^transcripts ` + regexp.QuoteMeta(kept.String()) + ` .*1 snapshot.* emu transcripts rm ` + regexp.QuoteMeta(kept.String()) + `$`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no line matches %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--archive '<dir>' "+kept.String()) {
		t.Errorf("a workspace whose repo exists is called orphaned:\n%s", out)
	}
	if strings.Contains(out, "transcripts "+gone.String()) {
		t.Errorf("an empty transcript archive gets a row:\n%s", out)
	}
}

// failingBackend cannot list its workspaces.
type failingBackend struct{ *gcBackend }

func (failingBackend) Inventory(context.Context, bool) ([]workspace.Info, []string, error) {
	return nil, nil, errors.New("docker is down")
}

func TestDiskFailsWhenWorkspacesCannotBeListed(t *testing.T) {
	c, b, _ := gcFixture(t)
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: failingBackend{b}} }

	var err error
	out := stdoutOf(t, func() { err = Disk(c) })
	if err == nil {
		t.Fatalf("no error for an unlisted backend:\n%s", out)
	}
}

// gc keeps a workspace whose repo is gone for good, so it names the command that saves its commits and removes it.
func TestGCNamesTheRemovalOfAnOrphanedWorkspace(t *testing.T) {
	c, _, roots := gcFixture(t)
	gone, kept := orphanOne(t, roots)
	o, err := workspace.ParseGC([]string{"--older-than", "30d"})
	if err != nil {
		t.Fatal(err)
	}
	out := stdoutOf(t, func() { err = GC(c, o) })
	if err != nil {
		t.Fatal(err)
	}
	if want := "try: emu rm --archive '<dir>' " + gone.String(); !strings.Contains(out, want) {
		t.Errorf("gc output lacks %q:\n%s", want, out)
	}
	if strings.Contains(out, "'<dir>' "+kept.String()) {
		t.Errorf("gc offers to remove a workspace whose repo exists:\n%s", out)
	}
}
