package workspace

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

func wsName(t *testing.T, s string) repo.WorkspaceName {
	t.Helper()
	n, err := repo.ParseWorkspaceName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A slug that the record gives to a repo at another path is refused, whichever of the two came first: a linked worktree
// shares its root commits with the repo, so only the path tells them apart.
func TestSlugOfRefusesAnotherReposWorkspace(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	app := initRepo(t, filepath.Join(t.TempDir(), "app"), "one")
	wt := repo.Path{Root: filepath.Join(t.TempDir(), "app_two")}
	if out, err := exec.Command("git", "-C", app.String(), "worktree", "add", "-q", wt.String()).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	two := wsName(t, "two")
	record := func(slug repo.Slug, of repo.Path) {
		t.Helper()
		if err := writeRecord(c, slug, wsRecord{Repo: of.String(), LastUsed: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	named, err := SlugOf(c, app, two)
	if err != nil {
		t.Fatal(err)
	}
	record(named, app)
	if again, err := SlugOf(c, app, two); err != nil || again != named {
		t.Errorf("the repo's own second workspace: %s, %v", again, err)
	}
	record(named, wt)
	if _, err := SlugOf(c, app, two); err == nil || !strings.Contains(err.Error(), wt.String()) {
		t.Errorf("a slug the worktree holds: %v", err)
	}
	own, err := repo.SlugOf(wt)
	if err != nil {
		t.Fatal(err)
	}
	record(own, app)
	if _, err := SlugOf(c, wt, repo.WorkspaceName{}); err == nil || !strings.Contains(err.Error(), app.String()) {
		t.Errorf("the worktree's own slug, held by the repo: %v", err)
	}
}

// The names come from the records and from imported refs, so a workspace removed after its import is still listed. Tasks
// and other repos' workspaces are not.
func TestNames(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	app, other := initRepo(t, filepath.Join(t.TempDir(), "app"), "one"), initRepo(t, filepath.Join(t.TempDir(), "app"), "two")
	parent, err := repo.SlugOf(app)
	if err != nil {
		t.Fatal(err)
	}
	task, _ := repo.ParseTaskName("fix")
	taskSlug, _ := repo.TaskSlug(parent, task, "0a1b2c")
	foreign, _ := repo.SlugOf(other)
	for s, of := range map[repo.Slug]repo.Path{parent: app, taskSlug: app, repo.NamedSlug(parent, wsName(t, "two")): app,
		repo.NamedSlug(foreign, wsName(t, "three")): other} {
		if err := writeRecord(c, s, wsRecord{Repo: of.String(), LastUsed: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []repo.Slug{parent, taskSlug, repo.NamedSlug(parent, wsName(t, "2"))} {
		if out, err := exec.Command("git", "-C", app.String(), "update-ref", "refs/agent/"+s.String()+"/main", "HEAD").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	got, err := Names(context.Background(), c, app)
	if err != nil || !slices.Equal(got, []repo.WorkspaceName{wsName(t, "2"), wsName(t, "two")}) {
		t.Errorf("names %v, %v", got, err)
	}
}

// emu ls has a NAME column only when a workspace has a name, and a refusal's import command carries it.
func TestNamedWorkspaceIsShown(t *testing.T) {
	own := repo.SlugFor("/r/app")
	ws := WithOwners([]Info{{Kind: KindContainer, Slug: own, Repo: "/r/app"},
		{Kind: KindContainer, Slug: repo.NamedSlug(own, wsName(t, "two")), Repo: "/r/app"}}, nil)
	if got := RenderWorkspaces([]ListRow{{W: ws[0]}}, time.Now()); strings.Contains(got, "NAME") {
		t.Errorf("a NAME column with no named workspace:\n%s", got)
	}
	lines := strings.Split(RenderWorkspaces([]ListRow{{W: ws[0]}, {W: ws[1]}}, time.Now()), "\n")
	if !strings.HasSuffix(lines[0], "NAME") || !strings.HasSuffix(lines[1], "-") || !strings.HasSuffix(lines[2], "two") {
		t.Errorf("table %q", lines)
	}
	if w := TaintWarning(true, true, ws[1].Name); !strings.Contains(w, "emu clean --home --workspace two") || !strings.Contains(w, "emu run --fresh --workspace two") {
		t.Errorf("the warning's commands act on another workspace: %q", w)
	}
	if got := importCmd(ws[1]); got != "emu import --workspace two /r/app" {
		t.Errorf("import command %q", got)
	}
}

// emu log shows a named workspace's sessions and the landings from it by name, and emu denied --repo keeps its requests.
func TestNamedWorkspaceInTheRecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	own := repo.SlugFor("/r/app")
	two := repo.NamedSlug(own, wsName(t, "two"))
	NoteSession(c, SessionEvent{Event: EventStart, Session: "a", Repo: "/r/app", Slug: own.String()})
	NoteSession(c, SessionEvent{Event: EventStart, Session: "b", Repo: "/r/app", Slug: two.String()})
	NoteSession(c, SessionEvent{Event: EventStart, Session: "c", Repo: "/r/other", Slug: repo.SlugFor("/r/other").String()})
	NoteTaskLand(c, TaskAction{Root: repo.Path{Root: "/r/app"}, Task: Task{Parent: own, Slug: two}}, "1", "main", "abc", LandMerge, ConfirmedPassword, nil)
	evs, err := ReadRepoSessions(c, own)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range evs {
		names = append(names, e.WorkspaceName)
	}
	if !slices.Equal(names, []string{"", "two", "two"}) {
		t.Errorf("names %q", names)
	}
	all, err := ReadSessions(c, repo.Slug{})
	if err != nil {
		t.Fatal(err)
	}
	if got := FilterSessions(all, "", own, true); !got["a"] || !got["b"] || got["c"] {
		t.Errorf("sessions of the repo: %v", got)
	}
}
