package emu

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// realClones is a backend whose workspaces are real clones on the host, seeded, exported and probed by the workspace
// scripts.
type realClones struct {
	*sessions
	t      *testing.T
	r      *twoWorkspaces
	clones map[repo.Slug]string
}

func newRealClones(t *testing.T) *realClones {
	t.Helper()
	r := newTwoWorkspaces(t)
	b := &realClones{sessions: r.b, t: t, r: r, clones: map[repo.Slug]string{}}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	t.Cleanup(func() { hostDrivers = old })
	return b
}

func (b *realClones) Seed(ctx context.Context, idle workspace.Idle, s driver.SeedSpec) (bool, error) {
	if b.clones[idle.Slug] != "" {
		return false, nil
	}
	src, done, err := driver.SeedSource(ctx, b.r.c, s)
	if err != nil {
		return false, err
	}
	defer done()
	if err := repo.CheckSeed(ctx, s.Root.String(), src); err != nil { // seedClone takes no refusal
		return false, err
	}
	b.clones[idle.Slug] = seedClone(b.t, s.Root.String(), src)
	return b.sessions.Seed(ctx, idle, s)
}

func (b *realClones) Export(_ context.Context, idle workspace.Idle, job importer.ExportJob) error {
	bundle, err := exportWith(b.t, b.clones[idle.Slug], job.Haves)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(bundle)
	if err != nil {
		return err
	}
	return os.WriteFile(job.Bundle(), data, 0o600)
}

func (b *realClones) Status(_ context.Context, jobs []driver.StatusJob) ([]workspace.ProbeRun, error) {
	out := make([]workspace.ProbeRun, len(jobs))
	for i, j := range jobs {
		cmd := exec.Command("bash", append([]string{"-c", wsscript.StatusScript, "emu"}, j.Patterns...)...)
		cmd.Env = append(os.Environ(), "EMU_REPO="+b.clones[j.Slug])
		cmd.Stdin = strings.NewReader(strings.Join(j.Haves, "\n") + "\n")
		o, err := cmd.Output()
		out[i] = workspace.ProbeRun{Out: string(o), RC: sys.StatusOf(err)}
	}
	return out, nil
}

func (b *realClones) Destroy(ctx context.Context, idle workspace.Idle, s driver.Scope) error {
	delete(b.clones, idle.Slug)
	return b.sessions.Destroy(ctx, idle, s)
}

// unimported is the work emu rm would lose with the repo's own workspace.
func (b *realClones) unimported() workspace.WorkState {
	for _, w := range inventory(b.r.c, false).WS {
		if w.Slug == b.r.own {
			return workOf(context.Background(), b.r.c, w, nil)
		}
	}
	return workspace.WorkState{Unknown: "no workspace"}
}

// A session with --uncommitted sees the owner's edit and no untracked file. Until it commits there is nothing to lose,
// and once its work is imported there is nothing to lose either. The work lands into the tree that still has the edit,
// which stays as it was.
func TestUncommittedChangesThroughRunImportAndLand(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	b := newRealClones(t)
	host, own := b.r.host, b.r.own
	head := gitT(t, host, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(host, "f.txt"), []byte("owner's edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, host, "untracked.txt")
	b.during[own] = func() {
		clone := b.clones[own]
		if got := readText(t, filepath.Join(clone, "f.txt")); got != "owner's edit\n" {
			t.Errorf("the session sees f.txt as %q", got)
		}
		if _, err := os.Stat(filepath.Join(clone, "untracked.txt")); !os.IsNotExist(err) {
			t.Errorf("the untracked file is in the session: %v", err)
		}
		if st := b.unimported(); st != (workspace.WorkState{}) {
			t.Errorf("before any work: %+v", st)
		}
		pre, err := precheckPolicy(context.Background(), b.r.c, repo.Path{Root: host}, own, workspace.KindContainer)
		if err != nil || pre.HostHead != gitT(t, clone, "rev-parse", "HEAD") {
			t.Errorf("the pre-check compares with %+v, %v; want the seeded commit", pre, err)
		}
		writeFile(t, clone, "agent.txt")
		gitT(t, clone, "add", "-A")
		gitT(t, clone, "commit", "-qm", "agent work")
		writeFile(t, clone, "wip.txt")
	}
	if err := b.r.run(t, "--uncommitted"); err != nil {
		t.Fatal(err)
	}
	if st := b.unimported(); st != (workspace.WorkState{Commits: 1, Dirty: true}) {
		t.Errorf("before the import: %+v; want the session's one commit and its uncommitted file", st)
	}
	b.r.importIt(t)
	if st := b.unimported(); st != (workspace.WorkState{}) {
		t.Errorf("after the import: %+v", st)
	}
	ref := "refs/agent/" + own.String() + "/main"
	if got := gitT(t, host, "log", "--format=%s", head+".."+ref); got != "agent work" {
		t.Errorf("imported commits = %q", got)
	}

	tip := gitT(t, host, "rev-parse", ref)
	useConfirmer(t, &fakeConfirmer{ok: importer.Confirmed{Commits: []string{tip}, Method: workspace.ConfirmedTouchID, Target: importer.TargetLocal}})
	o, err := importer.ParseLand([]string{"--branch", "main", host})
	if err != nil {
		t.Fatal(err)
	}
	out := stdoutOf(t, func() { err = Land(b.r.c, o, nil) })
	if err != nil {
		t.Fatalf("land: %v\n%s", err, out)
	}
	if got := gitT(t, host, "rev-parse", "HEAD"); got != tip {
		t.Errorf("HEAD = %s, want %s", got, tip)
	}
	if got := readText(t, filepath.Join(host, "f.txt")); got != "owner's edit\n" || gitT(t, host, "status", "--porcelain") != "M f.txt\n?? untracked.txt" {
		t.Errorf("f.txt = %q, status %q; want the edit uncommitted", got, gitT(t, host, "status", "--porcelain"))
	}
}

// A resumed session is told that it has the changes as they were. One made anew without them is not.
func TestUncommittedResumeNote(t *testing.T) {
	b := newRealClones(t)
	if err := os.WriteFile(filepath.Join(b.r.host, "f.txt"), []byte("owner's edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	yes := answering("y\n", &bytes.Buffer{})
	if _, _, err := b.r.attended(t, yes, nil, "--uncommitted"); err != nil {
		t.Fatal(err)
	}
	const has, lacks = "this session has your uncommitted changes as they were", "uncommitted changes are not in this session"
	if _, said, err := b.r.attended(t, yes, nil); err != nil || !strings.Contains(said, has) || strings.Contains(said, lacks) {
		t.Errorf("resumed: %v, said %q", err, said)
	}
	if _, _, err := b.r.attended(t, yes, nil, "--fresh", "--force"); err != nil {
		t.Fatal(err)
	}
	if _, said, err := b.r.attended(t, yes, nil); err != nil || strings.Contains(said, has) || !strings.Contains(said, lacks) {
		t.Errorf("resumed after --fresh: %v, said %q", err, said)
	}
}

// A staged credential file stops a run by name, before --fresh discards the workspace.
func TestUncommittedCredentialKeepsTheWorkspace(t *testing.T) {
	b := newRealClones(t)
	if err := b.r.run(t); err != nil {
		t.Fatal(err)
	}
	writeFile(t, b.r.host, ".env")
	gitT(t, b.r.host, "add", ".env")
	if err := b.r.run(t, "--uncommitted", "--fresh", "--force"); err == nil || !strings.Contains(err.Error(), ".env") {
		t.Errorf("err = %v; want .env named", err)
	}
	if b.clones[b.r.own] == "" {
		t.Error("the refused run discarded the workspace")
	}
}

func TestUncommittedTakesNoBranch(t *testing.T) {
	t.Parallel()
	if _, err := ParseRun([]string{"--uncommitted", "--branch", "x", "shell"}); err == nil || !strings.Contains(err.Error(), "takes no --branch") {
		t.Errorf("err = %v", err)
	}
	if o, err := ParseRun([]string{"--uncommitted", "shell"}); err != nil || !o.Uncommitted || !o.Given["--uncommitted"] {
		t.Errorf("%+v, %v", o, err)
	}
}
