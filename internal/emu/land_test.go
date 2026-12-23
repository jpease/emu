package emu

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// fakeConfirmer answers every confirmation with ok, or err when set, and counts what it was shown. during, when set,
// runs while the window would be open.
type fakeConfirmer struct {
	ok     importer.Confirmed
	err    error
	shown  []importer.Confirmation
	during func()
}

func (f *fakeConfirmer) ConfirmLanding(c importer.Confirmation) (importer.Confirmed, error) {
	f.shown = append(f.shown, c)
	if f.during != nil {
		f.during()
	}
	return f.ok, f.err
}

// landRepo is a host repo whose own import has a branch feat, reviewed at its tip, and the emu config around it.
type landRepo struct {
	c         *config.Config
	host, tip string
	head      string
}

func newLandRepo(t *testing.T) *landRepo {
	t.Helper()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	host, agent := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	git(host, "init", "-q", "-b", "main")
	git(host, "commit", "-q", "--allow-empty", "-m", "base")
	git(host, "clone", "-q", host, agent)
	if err := os.WriteFile(filepath.Join(agent, "new.txt"), []byte("agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(agent, "add", "-A")
	git(agent, "commit", "-qm", "agent work")
	root, err := repopkg.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	git(host, "fetch", "-q", agent, "+HEAD:refs/agent/"+slug.String()+"/feat")
	r := &landRepo{c: &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir(), ExeDir: t.TempDir()},
		host: root.String(), tip: git(agent, "rev-parse", "HEAD"), head: git(host, "rev-parse", "HEAD")}
	rec, err := json.Marshal(map[string]any{"branches": map[string]any{"feat": map[string]any{"sha": r.tip, "time": time.Now()}}})
	if err != nil {
		t.Fatal(err)
	}
	path := workspace.ReviewedRecordPath(r.c, slug)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *landRepo) land(t *testing.T) error {
	t.Helper()
	o, err := importer.ParseLand([]string{"--branch", "feat", r.host})
	if err != nil {
		t.Fatal(err)
	}
	return Land(r.c, o, nil)
}

// unlanded fails unless the host is as before: HEAD at the base, a clean tree and no land in the session record.
func (r *landRepo) unlanded(t *testing.T) {
	t.Helper()
	out, err := exec.Command("git", "-C", r.host, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(out)) != r.head {
		t.Errorf("HEAD = %s, %v; want %s", out, err, r.head)
	}
	if _, err := os.Lstat(filepath.Join(r.host, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the landing's file is in the host tree: %v", err)
	}
	if lands(t, r.c) != 0 {
		t.Error("a land is recorded")
	}
}

func lands(t *testing.T, c *config.Config) int {
	t.Helper()
	es, err := workspace.ReadSessions(c, repopkg.Slug{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionLand {
			n++
		}
	}
	return n
}

func useConfirmer(t *testing.T, f importer.Confirmer) {
	t.Helper()
	old := landConfirmer
	landConfirmer = func(*config.Config) importer.Confirmer { return f }
	t.Cleanup(func() { landConfirmer = old })
}

// Every landing goes through the confirmer, whatever the caller's terminal, --no-input or environment: a declined or
// failed confirmation lands nothing, and only a confirmation of the commit shown lands it, recorded with its method.
func TestLandAlwaysAsksTheConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(t *testing.T)
	}{
		{"no terminal", func(*testing.T) {}},
		{"--no-input", func(t *testing.T) {
			sys.SetNoInput(true)
			t.Cleanup(func() { sys.SetNoInput(false) })
		}},
		{"variables a fallback might read", func(t *testing.T) {
			for _, k := range []string{"EMU_YES", "EMU_LAND_CONFIRMED", "EMU_CONFIRM", "CI"} {
				t.Setenv(k, "touch_id")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.set(t)
			r := newLandRepo(t)
			for _, declined := range []error{sys.RefuseNoTry("the landing was not confirmed; nothing landed"), errors.New("emu-confirm crashed")} {
				f := &fakeConfirmer{err: declined}
				useConfirmer(t, f)
				if err := r.land(t); !errors.Is(err, declined) || len(f.shown) != 1 {
					t.Fatalf("declined: err %v, shown %d times", err, len(f.shown))
				}
				r.unlanded(t)
			}
			f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedPassword, Target: importer.TargetLocal}}
			useConfirmer(t, f)
			if err := r.land(t); err != nil || len(f.shown) != 1 || len(f.shown[0].Landings) != 1 || f.shown[0].Landings[0].Commit != r.tip {
				t.Fatalf("confirmed: err %v, shown %+v", err, f.shown)
			}
			es, err := workspace.ReadSessions(r.c, repopkg.Slug{})
			if err != nil || len(es) != 1 || es[0].Action != workspace.ActionLand || es[0].Commit != r.tip ||
				es[0].Mode != workspace.LandMerge || es[0].Confirmed != workspace.ConfirmedPassword || es[0].Surface != workspace.SurfaceTerminal {
				t.Errorf("record = %+v, %v", es, err)
			}
		})
	}
}

// A quarantined repo lands nothing, and its confirmation is never shown.
func TestLandRefusesAQuarantinedRepo(t *testing.T) {
	r := newLandRepo(t)
	root := repopkg.Path{Root: r.host}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.SetQuarantine(r.c, slug, root); err != nil {
		t.Fatal(err)
	}
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	if err := r.land(t); err == nil || !strings.Contains(err.Error(), "quarantined") || len(f.shown) != 0 {
		t.Fatalf("err = %v, shown %d", err, len(f.shown))
	}
	r.unlanded(t)
}

// A file the owner creates at a path the landing adds, while the window is open, refuses it and is kept.
func TestLandRefusesAFileMadeWhileConfirming(t *testing.T) {
	r := newLandRepo(t)
	mine := filepath.Join(r.host, "new.txt")
	useConfirmer(t, &fakeConfirmer{
		ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal},
		during: func() {
			if err := os.WriteFile(mine, []byte("mine\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	})
	if err := r.land(t); err == nil || !strings.Contains(err.Error(), "already holds new.txt") {
		t.Errorf("err = %v", err)
	}
	if b, err := os.ReadFile(mine); err != nil || string(b) != "mine\n" {
		t.Errorf("new.txt = %q, %v", b, err)
	}
	if lands(t, r.c) != 0 {
		t.Error("a land is recorded")
	}
}

// seriesRepo is a landRepo whose tasks a, b and c each have an imported branch of the task's name, off the host's
// base: a adds a.txt, b adds b.txt and an AGENTS.md, c adds c.txt.
type seriesRepo struct {
	*landRepo
	agent string
	tips  []string                // a, b and c
	slugs map[string]repopkg.Slug // each task's workspace
}

func newSeriesRepo(t *testing.T) *seriesRepo {
	t.Helper()
	s := &seriesRepo{landRepo: newLandRepo(t), agent: filepath.Join(t.TempDir(), "agent"), slugs: map[string]repopkg.Slug{}}
	gitT(t, s.host, "clone", "-q", s.host, s.agent)
	for _, n := range []string{"a", "b", "c"} {
		name, _ := repopkg.ParseTaskName(n)
		task, _, err := workspace.OpenTask(s.c, repopkg.Path{Root: s.host}, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.slugs[n] = task.Slug
		gitT(t, s.agent, "checkout", "-q", "-b", n, s.head)
		files := []string{n + ".txt"}
		if n == "b" {
			files = append(files, "AGENTS.md")
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(s.agent, f), []byte(f+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s.tips = append(s.tips, s.commit(t, n))
	}
	return s
}

// commit commits the agent's work tree on task n's branch and imports it there.
func (s *seriesRepo) commit(t *testing.T, n string) string {
	t.Helper()
	gitT(t, s.agent, "add", "-A")
	gitT(t, s.agent, "commit", "-qm", "task "+n)
	gitT(t, s.host, "fetch", "-q", s.agent, "+HEAD:refs/agent/"+s.slugs[n].String()+"/"+n)
	return gitT(t, s.agent, "rev-parse", "HEAD")
}

func (s *seriesRepo) land(t *testing.T) error {
	t.Helper()
	o, err := importer.ParseLand([]string{"--task", "a", "--branch", "a", "--task", "b", "--branch", "b", "--task", "c", "--branch", "c", s.host})
	if err != nil {
		t.Fatal(err)
	}
	return Land(s.c, o, nil)
}

// landed is each task's land line in the session record, in order, and which of the series' files the host holds.
func (s *seriesRepo) landed(t *testing.T) ([]workspace.SessionEvent, string) {
	t.Helper()
	es, err := workspace.ReadSessions(s.c, repopkg.Slug{})
	if err != nil {
		t.Fatal(err)
	}
	var lands []workspace.SessionEvent
	for _, e := range es {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionLand {
			lands = append(lands, e)
		}
	}
	var files []string
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Lstat(filepath.Join(s.host, f)); err == nil {
			files = append(files, f)
		}
	}
	return lands, strings.Join(files, " ")
}

// Three task commits land in order after one confirmation, which showed each with its task and its own flag lists
// (b's AGENTS.md at b alone); the record has a land line for each, with the list the confirmation covered.
func TestLandSeriesOfTasks(t *testing.T) {
	s := newSeriesRepo(t)
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}}
	useConfirmer(t, f)
	if err := s.land(t); err != nil {
		t.Fatal(err)
	}
	if len(f.shown) != 1 || len(f.shown[0].Landings) != 3 {
		t.Fatalf("shown %+v", f.shown)
	}
	// The policy sets no verify command: the window says the combined verify did not run, and no backend is asked.
	if v := f.shown[0].Untrusted.Verify; v == nil || v.Result != importer.VerifyNotRun || !strings.Contains(v.Detail, "no verify command") {
		t.Errorf("combined verify = %+v", v)
	}
	for i, l := range f.shown[0].Landings {
		n := []string{"a", "b", "c"}[i]
		hooks := l.Untrusted.Lists[0]
		if l.Commit != s.tips[i] || l.Task != n || hooks.ID != importer.ListHooksAndAgentConfig ||
			(n == "b") != (len(hooks.Entries) == 1 && strings.HasPrefix(hooks.Entries[0], "AGENTS.md")) {
			t.Errorf("landing %d = %+v", i, l)
		}
	}
	lands, files := s.landed(t)
	if files != "a.txt b.txt c.txt" || len(lands) != 3 {
		t.Fatalf("files %q, lands %+v", files, lands)
	}
	for i, e := range lands {
		if e.Task != []string{"a", "b", "c"}[i] || e.Commit != s.tips[i] || !slices.Equal(e.Series, s.tips) || e.Confirmed != workspace.ConfirmedTouchID {
			t.Errorf("land line %d = %+v", i, e)
		}
	}
}

// A tip that moved while the window was open stops the series at that commit, and the record shows which landed: a
// alone, with the list the confirmation covered.
func TestLandSeriesStopsAtAMovedTip(t *testing.T) {
	s := newSeriesRepo(t)
	f := &fakeConfirmer{ok: importer.Confirmed{Commits: s.tips, Method: workspace.ConfirmedPassword, Target: importer.TargetLocal}, during: func() {
		gitT(t, s.agent, "checkout", "-q", "b")
		if err := os.WriteFile(filepath.Join(s.agent, "later.txt"), []byte("later\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s.commit(t, "b")
	}}
	useConfirmer(t, f)
	err := s.land(t)
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "b moved to") {
		t.Fatalf("err = %v", err)
	}
	lands, files := s.landed(t)
	if files != "a.txt" || len(lands) != 1 || lands[0].Task != "a" || lands[0].Commit != s.tips[0] || !slices.Equal(lands[0].Series, s.tips) {
		t.Errorf("files %q, lands %+v", files, lands)
	}
}

// A commit the confirmation did not cover is refused: an answer for part of the list, or for a list with another
// commit added, lands nothing.
func TestLandSeriesRefusesACommitNotConfirmed(t *testing.T) {
	s := newSeriesRepo(t)
	for _, commits := range [][]string{s.tips[:2], append(slices.Clone(s.tips), s.tip)} {
		useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: commits, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
		if err := s.land(t); err == nil || !strings.Contains(err.Error(), "the confirmation covered") {
			t.Errorf("confirmed %q: err = %v", commits, err)
		}
		if lands, files := s.landed(t); len(lands) != 0 || files != "" {
			t.Errorf("confirmed %q: files %q, lands %+v", commits, files, lands)
		}
	}
}

// stdoutOf returns what fn writes to os.Stdout.
func stdoutOf(t *testing.T, fn func()) string {
	t.Helper()
	rd, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	got := make(chan string)
	go func() {
		b, _ := io.ReadAll(rd)
		got <- string(b)
	}()
	func() {
		defer func() { os.Stdout = old }()
		fn()
	}()
	_ = w.Close()
	return <-got
}

// emu land --json writes the one document of what landed on stdout and no text; a declined confirmation lands nothing,
// writes no document and fails (exit 1).
func TestLandJSON(t *testing.T) {
	r := newLandRepo(t)
	o, err := importer.ParseLand([]string{"--json", "--branch", "feat", r.host})
	if err != nil {
		t.Fatal(err)
	}
	declined := sys.RefuseNoTry("the landing was not confirmed; nothing landed")
	useConfirmer(t, &fakeConfirmer{err: declined})
	var lerr error
	if out := stdoutOf(t, func() { lerr = Land(r.c, o, nil) }); out != "" || !errors.Is(lerr, declined) {
		t.Fatalf("declined: stdout %q, err %v", out, lerr)
	}
	r.unlanded(t)

	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{r.tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	out := stdoutOf(t, func() { lerr = Land(r.c, o, nil) })
	if lerr != nil {
		t.Fatal(lerr)
	}
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	head, _ := exec.Command("git", "-C", r.host, "rev-parse", "HEAD").Output()
	if doc.Repo != r.host || doc.Into != "main" || len(doc.Landed) != 1 || doc.Landed[0].Commit != r.tip || doc.Landed[0].Result == nil ||
		*doc.Landed[0].Result != strings.TrimSpace(string(head)) || strings.Contains(out, "Nothing was pushed") {
		t.Errorf("doc = %+v\n%s", doc, out)
	}
}
