package emu

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// gcBackend is fakeBackend with every workspace clean, running onStatus before it reports one.
type gcBackend struct {
	fakeBackend
	onStatus func(repo.Slug)
}

func (d *gcBackend) Status(_ context.Context, js []driver.StatusJob) ([]workspace.ProbeRun, error) {
	d.onStatus(js[0].Slug)
	return []workspace.ProbeRun{{Out: "-\n"}}, nil
}

// gcFixture is two repos, each with a clean workspace recorded as last used long ago, listed by a stand-in backend.
func gcFixture(t *testing.T) (*config.Config, *gcBackend, map[repo.Slug]repo.Path) {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	b := &gcBackend{fakeBackend: fakeBackend{kind: workspace.KindContainer}, onStatus: func(repo.Slug) {}}
	roots := map[repo.Slug]repo.Path{}
	if err := os.MkdirAll(filepath.Join(c.StateDir, "workspaces"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.go", "b.go"} {
		root := commitRepo(t, name)
		slug, err := repo.SlugOf(root)
		if err != nil {
			t.Fatal(err)
		}
		roots[slug] = root
		record := `{"repo":"` + root.String() + `","lastUsed":"2000-01-01T00:00:00Z"}`
		if err := os.WriteFile(filepath.Join(c.StateDir, "workspaces", slug.String()+".json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		b.ws = append(b.ws, workspace.Info{Kind: b.kind, Slug: slug, Repo: root.String(), Size: 2 * sys.GiB, Sized: true})
	}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	t.Cleanup(func() { hostDrivers = old })
	return c, b, roots
}

// emu gc --delete decides each workspace by its record at its turn: one quarantined or used since the listing is kept.
func TestGCKeepsWhatChangedSinceTheListing(t *testing.T) {
	quarantine := func(c *config.Config, slug repo.Slug, root repo.Path) error {
		_, _, err := workspace.QuarantineRepo(c, slug, root)
		return err
	}
	admit := func(c *config.Config, slug repo.Slug, root repo.Path) error {
		return workspace.Admit(context.Background(), c, slug, root, false, true)
	}
	for _, tc := range []struct {
		name      string
		criterion []string
		change    func(*config.Config, repo.Slug, repo.Path) error // to the other workspace, during the first's probe
		reason    string
		marked    bool
	}{
		{"quarantined", []string{"--larger-than", "1g"}, quarantine, "quarantined", true},
		{"used", []string{"--older-than", "30d"}, admit, "used since it was listed", false},
		{"unchanged", []string{"--older-than", "30d"}, nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, b, roots := gcFixture(t)
			var first, other repo.Slug
			b.onStatus = func(probed repo.Slug) {
				if first != (repo.Slug{}) {
					return
				}
				first = probed
				for slug := range roots {
					if slug != probed {
						other = slug
					}
				}
				if tc.change != nil {
					if err := tc.change(c, other, roots[other]); err != nil {
						t.Error(err)
					}
				}
			}
			o, err := workspace.ParseGC(append(tc.criterion, "--delete", "--force"))
			if err != nil {
				t.Fatal(err)
			}
			out := stdoutOf(t, func() { err = GC(c, o) })
			if err != nil {
				t.Fatal(err)
			}
			want := []repo.Slug{first}
			if tc.change == nil {
				want = append(want, other)
			}
			if !slices.Equal(b.destroyed, want) {
				t.Errorf("destroyed %v, want %v\n%s", b.destroyed, want, out)
			}
			for slug := range roots {
				if _, have := workspace.LoadRecords(c)[slug]; have == slices.Contains(want, slug) {
					t.Errorf("%s: record kept = %v", slug, have)
				}
			}
			if tc.change == nil {
				return
			}
			if _, marked := workspace.Quarantined(c, other); marked != tc.marked {
				t.Errorf("quarantine mark = %v, want %v", marked, tc.marked)
			}
			kept := func(line string) bool {
				return strings.HasPrefix(line, "keep ") && strings.Contains(line, other.String()) && strings.HasSuffix(line, ": "+tc.reason)
			}
			if !slices.ContainsFunc(strings.Split(out, "\n"), kept) {
				t.Errorf("no keep line with %q for %s in:\n%s", tc.reason, other, out)
			}
		})
	}
}
