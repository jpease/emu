package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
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
	target := func(d driver.Driver) []freshTarget { return []freshTarget{{d: d, idle: idle}} }
	if err := discardForFresh(c, ctx, target(same), a, ""); err != nil {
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
	if err := discardForFresh(c, ctx, target(broken), b, other); err == nil {
		t.Fatal("a failed Destroy was not reported")
	}
	if got, err := workspace.OtherRepo(c, slug, b); err != nil || got != other {
		t.Errorf("after a failed Destroy OtherRepo = %q, %v; want the record still naming %q", got, err, other)
	}

	fresh := &scopeDriver{}
	if err := discardForFresh(c, ctx, target(fresh), b, other); err != nil {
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
	ws := []workspace.Info{{Kind: workspace.KindContainer, Slug: repo.Slug{S: "app-1"}}}
	q, what := freshAsk(ws, "")
	if strings.Contains(q, "HOME") || strings.Contains(what, "another") {
		t.Errorf("same repo: %q / %q mention HOME or another repository", q, what)
	}
	q, what = freshAsk(ws, "/old/app")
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

// Over another repository's record, --fresh drops the workspace and HOME of every route before the record names the new
// repository: the later --fresh on the other route finds a record that says nothing of the old one.
func TestFreshDropsAnotherReposHomeOnEveryRoute(t *testing.T) {
	r := newTwoRoutes(t)
	for _, d := range []*vm.Driver{r.macOS, r.linux} {
		r.store(t, d, "work.txt")
		writeStore(t, d, r.slug, map[string]string{"home.tar": "the old repository's logins"})
	}
	if err := os.RemoveAll(filepath.Join(r.host, ".git")); err != nil {
		t.Fatal(err)
	}
	gitT(t, r.host, "init", "-q", "-b", "main")
	gitT(t, r.host, "add", "-A")
	gitT(t, r.host, "commit", "-qm", "another repository")
	root := repo.Path{Root: r.host}
	lock, err := workspace.LockWorkspace(r.c, r.slug)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	idle := workspace.Idle{Slug: r.slug}
	fresh := func(force bool) error {
		w := workspace.Info{Kind: workspace.KindMacOS, Slug: r.slug}
		return freshDiscard(r.c, context.Background(), r.macOS, &driver.RunOptions{Force: force}, root, w, idle, lock)
	}
	home := func(d *vm.Driver) bool {
		_, err := os.Stat(filepath.Join(d.StorePath(r.slug), "home.tar"))
		return err == nil
	}

	// The other route's store is unreadable, so its HOME cannot be told to be the old repository's: nothing goes.
	meta := filepath.Join(r.linux.StorePath(r.slug), "meta.json")
	writeStore(t, r.linux, r.slug, map[string]string{"meta.json": "{"})
	if err := fresh(true); err == nil || !strings.Contains(err.Error(), "meta.json") || !home(r.macOS) || !home(r.linux) {
		t.Errorf("unreadable Linux store: %v, HOMEs kept %v and %v; want a refusal and both kept", err, home(r.macOS), home(r.linux))
	}
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if err := fresh(false); err == nil || !strings.Contains(err.Error(), "linux-vm workspace") || !home(r.macOS) || !home(r.linux) {
		t.Errorf("without --force: %v, HOMEs kept %v and %v; want a refusal naming the Linux workspace too", err, home(r.macOS), home(r.linux))
	}
	if err := fresh(true); err != nil {
		t.Fatal(err)
	}
	if home(r.macOS) || home(r.linux) {
		t.Errorf("the old repository's HOME is kept: macOS %v, Linux %v", home(r.macOS), home(r.linux))
	}
	if other, err := workspace.OtherRepo(r.c, r.slug, root); err != nil || other != "" {
		t.Errorf("OtherRepo = %q, %v; want the record to name the new repository", other, err)
	}

	// The same repository's --fresh leaves the other route alone.
	r.store(t, r.macOS, "work.txt")
	r.store(t, r.linux, "work.txt")
	writeStore(t, r.linux, r.slug, map[string]string{"home.tar": "logins"})
	if err := fresh(true); err != nil {
		t.Fatal(err)
	}
	if !home(r.linux) {
		t.Error("--fresh of the same repository dropped the other route's HOME")
	}
}
