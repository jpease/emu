package emu

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// scopeDriver records what Destroy was asked to remove.
type scopeDriver struct {
	driver.Driver
	scopes []driver.Scope
	err    error
}

func (f *scopeDriver) Destroy(_ context.Context, _ workspace.Idle, s driver.Scope) error {
	f.scopes = append(f.scopes, s)
	return f.err
}

// --fresh over the same repository drops the clone and keeps HOME and the record; over another repository's
// workspace it drops HOME too and starts the record over, but only once the driver deleted it: a failed Destroy
// leaves the record naming the old repository, so the next --fresh does it again.
func TestFreshDiscardsAnotherRepoHomeToo(t *testing.T) {
	t.Parallel()
	a, b := commitRepo(t, "a.go"), commitRepo(t, "b.go")
	c := &config.Config{StateDir: t.TempDir()}
	slug := repo.SlugFor(a.String())
	if err := workspace.Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.NoteHomeUse(c, slug, proxy.NetLLM, true, false); err != nil {
		t.Fatal(err)
	}
	idle := workspace.Idle{Slug: slug}
	ctx := context.Background()

	same := &scopeDriver{}
	if err := discardForFresh(c, ctx, same, idle, a, ""); err != nil {
		t.Fatal(err)
	}
	if len(same.scopes) != 1 || same.scopes[0] != driver.ScopeClone {
		t.Errorf("same repo: Destroy scopes %v, want the clone only", same.scopes)
	}
	if prev, _ := workspace.NoteHomeUse(c, slug, proxy.NetLLM, false, false); prev.Narrowest != proxy.NetLLM || !prev.GitHub {
		t.Errorf("same repo: HOME use %+v was reset", prev)
	}

	other, err := workspace.OtherRepo(c, slug, b)
	if err != nil || other != a.String() {
		t.Fatalf("OtherRepo = %q, %v; want %q", other, err, a)
	}
	broken := &scopeDriver{err: errors.New("volume in use")}
	if err := discardForFresh(c, ctx, broken, idle, b, other); err == nil {
		t.Fatal("a failed Destroy was not reported")
	}
	if got, err := workspace.OtherRepo(c, slug, b); err != nil || got != other {
		t.Errorf("after a failed Destroy OtherRepo = %q, %v; want the record still naming %q", got, err, other)
	}

	fresh := &scopeDriver{}
	if err := discardForFresh(c, ctx, fresh, idle, b, other); err != nil {
		t.Fatal(err)
	}
	if len(fresh.scopes) != 1 || fresh.scopes[0] != driver.ScopeAll {
		t.Errorf("another repo: Destroy scopes %v, want clone and HOME", fresh.scopes)
	}
	if got, err := workspace.OtherRepo(c, slug, b); err != nil || got != "" {
		t.Errorf("after --fresh OtherRepo = %q, %v; want none", got, err)
	}
	if prev, _ := workspace.NoteHomeUse(c, slug, proxy.NetDev, false, false); prev != (workspace.HomeUse{}) {
		t.Errorf("another repo: the old HOME's use %+v survived", prev)
	}
}

// The question names the HOME and the other repository only when they go.
func TestFreshAskNamesTheHomeOfAnotherRepo(t *testing.T) {
	t.Parallel()
	w := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1"}}
	q, what := freshAsk(w, "")
	if strings.Contains(q, "HOME") || strings.Contains(what, "another") {
		t.Errorf("same repo: %q / %q mention HOME or another repository", q, what)
	}
	q, what = freshAsk(w, "/old/app")
	for _, s := range []string{q, what} {
		if !strings.Contains(s, "/old/app") {
			t.Errorf("%q does not name the other repository", s)
		}
	}
	if !strings.Contains(q, "HOME") || !strings.Contains(what, "HOME") {
		t.Errorf("%q / %q do not say HOME goes", q, what)
	}
}

// Work left by another repository cannot be imported into this one: --fresh's refusal names --force, not emu import.
func TestFreshRemovableSendsAnotherRepoWorkToForce(t *testing.T) {
	t.Parallel()
	w := workspace.Info{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1"}}
	work := workspace.WorkState{Commits: 1}
	var r sys.Refusal
	if err := freshRemovable(w, work, false, ""); !errors.As(err, &r) || !strings.HasPrefix(r.Try, "emu import") {
		t.Errorf("same repo: %v; want a refusal sending the work to emu import", err)
	}
	err := freshRemovable(w, work, false, "/old/app")
	if !errors.As(err, &r) || !strings.Contains(r.Try, "--force") || !strings.Contains(err.Error(), "/old/app") {
		t.Errorf("another repo: %v; want a refusal naming /old/app and --force", err)
	}
	if err := freshRemovable(w, work, true, "/old/app"); err != nil {
		t.Errorf("--force: %v", err)
	}
}
