package emu

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

func wsName(t *testing.T, s string) repo.WorkspaceName {
	t.Helper()
	n, err := repo.ParseWorkspaceName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// sessions is a backend that keeps a workspace per slug: a session makes it, and its export is the bundle of that slug.
// during runs while a slug's session does.
type sessions struct {
	withDefaults
	ws      map[repo.Slug]workspace.Info
	bundles map[repo.Slug]string
	during  map[repo.Slug]func()
	orphans map[repo.Slug][]string // sessions whose emu run is gone
	ran     []repo.Slug
}

func (*sessions) Doctor(context.Context, repo.Path, sys.Size) error { return nil }
func (*sessions) RegistryURL() string                               { return "http://registry.invalid" }

func (b *sessions) Live(_ context.Context, s repo.Slug) ([]string, error) { return b.orphans[s], nil }

func (b *sessions) Size(context.Context, repo.Slug, repo.Build) (sys.Size, error) { return 0, nil }

func (b *sessions) Inventory(context.Context, bool) ([]workspace.Info, []string, error) {
	var out []workspace.Info
	for _, w := range b.ws {
		out = append(out, w)
	}
	return out, nil, nil
}

func (b *sessions) Seed(_ context.Context, idle workspace.Idle, s driver.SeedSpec) (bool, error) {
	_, had := b.ws[idle.Slug]
	b.ws[idle.Slug] = workspace.Info{Kind: b.kind, Slug: idle.Slug, Repo: s.Root.String(), Sized: true, LastUsed: time.Now()}
	return !had, nil
}

func (b *sessions) Run(_ context.Context, idle workspace.Idle, s driver.Session) (int, error) {
	b.ran = append(b.ran, idle.Slug)
	s.Notes.Started(driver.SessionStart{ID: "emu-" + idle.Slug.String()})
	if f := b.during[idle.Slug]; f != nil {
		f()
	}
	return 0, nil
}

func (b *sessions) Export(_ context.Context, idle workspace.Idle, job importer.ExportJob) error {
	if _, ok := b.ws[idle.Slug]; !ok {
		return driver.ErrNoClone
	}
	data, err := os.ReadFile(b.bundles[idle.Slug])
	if err != nil {
		return err
	}
	return os.WriteFile(job.Bundle(), data, 0o600)
}

func (b *sessions) Status(_ context.Context, jobs []driver.StatusJob) ([]workspace.ProbeRun, error) {
	out := make([]workspace.ProbeRun, len(jobs))
	for i := range out {
		out[i].Out = "-\n"
	}
	return out, nil
}

func (b *sessions) Destroy(_ context.Context, idle workspace.Idle, _ driver.Scope) error {
	delete(b.ws, idle.Slug)
	return nil
}

// twoWorkspaces is a repo whose own workspace and workspace "two" would each export a commit of their own on main.
type twoWorkspaces struct {
	c        *config.Config
	b        *sessions
	host     string
	own, two repo.Slug
	tips     map[repo.Slug]string
}

func newTwoWorkspaces(t *testing.T) *twoWorkspaces {
	t.Helper()
	host, _ := agentClone(t)
	own, err := repo.SlugOf(repo.Path{Root: host})
	if err != nil {
		t.Fatal(err)
	}
	r := &twoWorkspaces{host: host, own: own, two: repo.NamedSlug(own, wsName(t, "two")), tips: map[repo.Slug]string{},
		c: &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), ExeDir: t.TempDir(), HostStateDir: t.TempDir()},
		b: &sessions{withDefaults: withDefaults{&fakeBackend{kind: workspace.KindContainer}}, ws: map[repo.Slug]workspace.Info{},
			bundles: map[repo.Slug]string{}, during: map[repo.Slug]func(){}, orphans: map[repo.Slug][]string{}}}
	for s, file := range map[repo.Slug]string{r.own: "own.txt", r.two: "two.txt"} {
		agent := filepath.Join(t.TempDir(), "agent")
		gitT(t, host, "clone", "-q", host, agent)
		writeFile(t, agent, file)
		gitT(t, agent, "add", "-A")
		gitT(t, agent, "commit", "-qm", "add "+file)
		if r.b.bundles[s], err = runExport(t, agent); err != nil {
			t.Fatal(err)
		}
		r.tips[s] = gitT(t, agent, "rev-parse", "HEAD")
	}
	oldNeed, oldDrivers, oldCheck := needDocker, hostDrivers, cliCheck
	t.Cleanup(func() { needDocker, hostDrivers, cliCheck = oldNeed, oldDrivers, oldCheck })
	needDocker = func(context.Context) error { return nil }
	cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error { return nil }
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: r.b} }
	return r
}

// run is emu run shell with args on the repo, without its end.
func (r *twoWorkspaces) run(t *testing.T, args ...string) error {
	t.Helper()
	o, err := ParseRun(append(args, "shell", r.host))
	if err != nil {
		t.Fatal(err)
	}
	_, err = RunTrial(context.Background(), r.c, o)
	return err
}

func (r *twoWorkspaces) importIt(t *testing.T, args ...string) {
	t.Helper()
	o, err := importer.ParseImport(append(args, r.host))
	if err != nil {
		t.Fatal(err)
	}
	out := stdoutOf(t, func() { err = Import(r.c, o) })
	if err != nil {
		t.Fatalf("import %q: %v\n%s", args, err, out)
	}
	if want := strings.Join(append([]string{"emu review"}, args...), " ") + " --branch main "; !strings.Contains(out, want) {
		t.Errorf("import %q does not name %q:\n%s", args, want, out)
	}
}

// Two sessions on one repo run at once in two workspaces and import to distinct refs. emu land with no --branch plans
// both. Removing one, by hand or with gc, leaves the other with its refs. Serial: an import points the whole process's
// git at its quarantine (GIT_OBJECT_DIRECTORY).
func TestTwoSessionsOnOneRepo(t *testing.T) {
	r := newTwoWorkspaces(t)
	r.b.during[r.own] = func() {
		if err := r.run(t, "--workspace", "two"); err != nil {
			t.Errorf("the second session: %v", err)
		}
		if err := r.run(t); err == nil {
			t.Error("a second session started in the busy workspace")
		}
	}
	if err := r.run(t); err != nil {
		t.Fatal(err)
	}
	if want := []repo.Slug{r.own, r.two}; !slices.Equal(r.b.ran, want) {
		t.Fatalf("sessions ran in %v, want %v", r.b.ran, want)
	}
	r.importIt(t)
	r.importIt(t, "--workspace", "two")
	for s, tip := range r.tips {
		if got := gitT(t, r.host, "for-each-ref", "--format=%(objectname) %(refname:lstrip=3)", "refs/agent/"+s.String()+"/"); got != tip+" main" {
			t.Errorf("refs of %s: %q, want %s on main", s, got, tip)
		}
	}

	f := &fakeConfirmer{err: errStopRun}
	useConfirmer(t, f)
	var err error
	out := stdoutOf(t, func() { err = Land(r.c, importer.LandOptions{RepoArg: r.host}, nil) })
	if !errors.Is(err, errStopRun) || len(f.shown) != 1 || len(f.shown[0].Landings) != 2 ||
		f.shown[0].Landings[0].Commit != r.tips[r.own] || f.shown[0].Landings[1].Commit != r.tips[r.two] {
		t.Errorf("land: %v, shown %+v; want both workspaces' branches, the repo's own first", err, f.shown)
	}
	if !strings.Contains(out, "From workspace two branch main (") {
		t.Errorf("land does not say which workspace a branch is from:\n%s", out)
	}

	if err := Remove(r.c, workspace.RmOptions{Target: r.host, Workspace: wsName(t, "two"), Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.b.ws[r.own]; !ok || len(r.b.ws) != 1 {
		t.Errorf("after emu rm of the second workspace: %v", r.b.ws)
	}
	if err := r.run(t, "--workspace", "two"); err != nil {
		t.Fatal(err)
	}
	said := captureStderr(t, func() { err = Remove(r.c, workspace.RmOptions{Target: r.host, Force: true}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, "using the repo's own workspace, "+r.own.String()+"\n  others, for --workspace: two") {
		t.Errorf("emu rm of the repo does not say which workspace it takes: %q", said)
	}
	if _, ok := r.b.ws[r.two]; !ok || len(r.b.ws) != 1 {
		t.Errorf("after emu rm of the repo: %v", r.b.ws)
	}
}

// emu gc takes each workspace by its own use: the idle one goes, the one just used stays.
func TestGCTakesNamedWorkspacesOneByOne(t *testing.T) {
	r := newTwoWorkspaces(t)
	for _, args := range [][]string{nil, {"--workspace", "two"}} {
		if err := r.run(t, args...); err != nil {
			t.Fatal(err)
		}
	}
	w := r.b.ws[r.own]
	w.Size = 2 * sys.GiB
	r.b.ws[r.own] = w
	o, err := workspace.ParseGC([]string{"--larger-than", "1g", "--delete", "--force"})
	if err != nil {
		t.Fatal(err)
	}
	if err := GC(r.c, o); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.b.ws[r.two]; !ok || len(r.b.ws) != 1 {
		t.Errorf("after gc: %v; want the second workspace alone", r.b.ws)
	}
	if got := workspace.LoadRecords(r.c); len(got) != 1 {
		t.Errorf("records %v; want the second workspace's alone", got)
	}
}

// attended runs emu run on con, where another emu command holds the workspaces named busy, and returns the workspace it
// ran in ("" for none) and what it printed.
func (r *twoWorkspaces) attended(t *testing.T, con sys.Console, busy []repo.Slug, args ...string) (ran string, stderr string, err error) {
	t.Helper()
	for _, s := range busy {
		l, err := workspace.LockWorkspace(r.c, s)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
	}
	args = append(args, "shell", r.host)
	withConsole(t, con, []string{"run"}, args)
	o, perr := ParseRun(args)
	if perr != nil {
		t.Fatal(perr)
	}
	r.b.ran = nil
	stderr = captureStderr(t, func() { _, err = runRepo(context.Background(), r.c, o, noLand) })
	if len(r.b.ran) > 0 {
		ran = r.b.ran[0].String()
	}
	if len(r.b.ran) > 0 && repo.NamedSlug(r.own, o.Workspace) != r.b.ran[0] {
		t.Errorf("ran in %s, but the options name %q", ran, o.Workspace)
	}
	return ran, stderr, err
}

// A run that finds its workspace busy, by its lock or by a session whose emu run is gone, offers the lowest free number
// at a terminal. It refuses elsewhere, naming the flag, and with --fresh.
func TestRunOffersAFreeWorkspace(t *testing.T) {
	r := newTwoWorkspaces(t)
	second, third := repo.NamedSlug(r.own, wsName(t, "2")), repo.NamedSlug(r.own, wsName(t, "3"))
	yes := func() sys.Console { return answering("y\n", &bytes.Buffer{}) }

	ran, said, err := r.attended(t, yes(), []repo.Slug{r.own})
	if err != nil || ran != second.String() || !strings.Contains(said, "no logins yet") {
		t.Errorf("busy: ran in %q, %v, said %q; want the new workspace 2", ran, err, said)
	}
	if !strings.Contains(said, "emu import --workspace 2 ") {
		t.Errorf("the end does not name the workspace to import: %q", said)
	}
	if ran, said, err = r.attended(t, yes(), []repo.Slug{r.own, second}); err != nil || ran != third.String() {
		t.Errorf("2 busy too: ran in %q, %v, said %q; want workspace 3", ran, err, said)
	}
	r.b.orphans[r.own] = []string{"emu-shell-app-1"}
	if ran, said, err = r.attended(t, yes(), nil); err != nil || ran != second.String() || strings.Contains(said, "no logins yet") {
		t.Errorf("a session left running: ran in %q, %v, said %q; want workspace 2, which is no longer new", ran, err, said)
	}
	delete(r.b.orphans, r.own)

	var busy workspace.LiveError
	if ran, _, err = r.attended(t, answering("\n", &bytes.Buffer{}), []repo.Slug{r.own}); ran != "" || !errors.As(err, &busy) {
		t.Errorf("declined: ran in %q, %v", ran, err)
	}
	if ran, _, err = r.attended(t, yes(), []repo.Slug{r.own}, "--fresh", "--force"); ran != "" || !errors.As(err, &busy) {
		t.Errorf("--fresh: ran in %q, %v", ran, err)
	}
	for name, con := range map[string]sys.Console{"no terminal": noTerminal, "--no-input": {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true, NoInput: true}} {
		ran, _, err = r.attended(t, con, []repo.Slug{r.own})
		if ran != "" || refusalTry(t, err) != "emu run --workspace 2 shell "+r.host {
			t.Errorf("%s: ran in %q, %v", name, ran, err)
		}
	}
	for _, s := range []repo.Slug{r.own, second, third} {
		l, err := workspace.LockWorkspace(r.c, s)
		if err != nil {
			t.Errorf("the lock of %s was kept: %v", s, err)
			continue
		}
		l.Release()
	}
}

// Quarantine covers the named workspaces: each is marked, its session stopped, and a new name is refused until the lift.
func TestQuarantineCoversNamedWorkspaces(t *testing.T) {
	r := newTwoWorkspaces(t)
	for _, args := range [][]string{nil, {"--workspace", "two"}} {
		if err := r.run(t, args...); err != nil {
			t.Fatal(err)
		}
	}
	var stopped []repo.Slug
	root := repo.Path{Root: r.host}
	if _, _, err := quarantine(r.c, root, r.own, func(_ *config.Config, s repo.Slug) error { stopped = append(stopped, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stopped, []repo.Slug{r.own, r.two}) {
		t.Errorf("stopped %v", stopped)
	}
	for _, name := range []string{"two", "three"} {
		if err := r.run(t, "--workspace", name); err == nil || !strings.Contains(err.Error(), "quarantined") {
			t.Errorf("a run in workspace %s: %v", name, err)
		}
	}
	if s := repo.NamedSlug(r.own, wsName(t, "three")); slices.Contains(workspace.NamedSlugs(r.c, r.own), s) {
		t.Errorf("the refused run left a record of %s", s)
	}
	if err := workspace.LiftRepoQuarantine(r.c, r.own); err != nil {
		t.Fatal(err)
	}
	if err := r.run(t, "--workspace", "two"); err != nil {
		t.Errorf("after the lift: %v", err)
	}
}
