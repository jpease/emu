package emu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// sessionClone is a session's workspace: work/repo cloned from a new host repo with f.txt.
func sessionClone(t *testing.T) (host, clone string) {
	t.Helper()
	host, _ = agentClone(t)
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clone = filepath.Join(work, "work", "repo")
	gitT(t, host, "clone", "-q", host, clone)
	gitT(t, clone, "remote", "remove", "origin")
	return host, clone
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// diffScript runs DiffScript on clone with the system bash, 3.2 on macOS as in a macOS guest.
func diffScript(t *testing.T, clone string, args ...string) (string, int) {
	t.Helper()
	script := strings.ReplaceAll(wsscript.DiffScript, "/work/", filepath.Dir(clone)+"/")
	cmd := exec.Command("/bin/bash", append([]string{"-c", script, "emu"}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if stderr.Len() > 0 {
		t.Logf("stderr: %s", stderr.String())
	}
	return string(out), sys.StatusOf(err)
}

func wantAll(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
}

// files is every path below dir with its size and time.
func files(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		b.WriteString(p + " " + strconv.FormatInt(fi.Size(), 10) + " " + fi.ModTime().String() + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The diff holds the commits and every kind of uncommitted change, leaves out ignored files and build output, and
// writes nothing into the clone the session is working in, whose index is locked.
func TestDiffScriptShowsTheWork(t *testing.T) {
	_, clone := sessionClone(t)
	put(t, clone, "done.txt", "committed line\n")
	put(t, clone, ".gitignore", "*.log\n")
	gitT(t, clone, "add", "-A")
	gitT(t, clone, "commit", "-qm", "add done")
	put(t, clone, "f.txt", "edited line\n")
	put(t, clone, "sub/new file.txt", "untracked line\n")
	put(t, clone, "empty.txt", "")
	put(t, clone, "staged.txt", "staged line\n")
	gitT(t, clone, "add", "staged.txt")
	put(t, clone, "x.log", "ignored line\n")
	put(t, clone, "target/out.o", "built line\n")
	put(t, clone, ".git/index.lock", "")
	before := files(t, clone)

	out, rc := diffScript(t, clone, "1000000", "60", "", "target/")
	if rc != 0 {
		t.Fatalf("status %d\n%s", rc, out)
	}
	wantAll(t, out, "== commits on main since the seed\n", " add done\n", "+committed line\n", "+edited line\n", "+untracked line\n",
		"b/empty.txt\n", "+staged line\n")
	for _, bad := range []string{"ignored line", "built line", "not shown", "no commits"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in\n%s", bad, out)
		}
	}
	if after := files(t, clone); after != before {
		t.Errorf("the clone changed:\n%s\nwas\n%s", after, before)
	}
}

// An unmerged file is shown as it is on disk.
func TestDiffScriptShowsAnUnmergedFile(t *testing.T) {
	_, clone := sessionClone(t)
	gitT(t, clone, "checkout", "-qb", "side")
	put(t, clone, "f.txt", "side line\n")
	gitT(t, clone, "commit", "-qam", "side")
	gitT(t, clone, "checkout", "-q", "main")
	put(t, clone, "f.txt", "main line\n")
	gitT(t, clone, "commit", "-qam", "main")
	if exec.Command("git", "-C", clone, "merge", "side").Run() == nil {
		t.Fatal("the merge has no conflict")
	}
	out, rc := diffScript(t, clone, "1000000", "60", "")
	if rc != 0 {
		t.Fatalf("status %d\n%s", rc, out)
	}
	wantAll(t, out, "+<<<<<<< HEAD\n", "+main line\n", "+side line\n")
	if strings.Contains(out, "Unmerged path") {
		t.Errorf("an unmerged path without its content:\n%s", out)
	}
}

// A clone without work says so. Work after an emu sync the session merged is shown without the host's own commits.
func TestDiffScriptSeed(t *testing.T) {
	host, clone := sessionClone(t)
	if out, rc := diffScript(t, clone, "1000000", "60", ""); rc != 0 || !strings.HasPrefix(out, "no commits or changes since the seed") {
		t.Errorf("status %d, %q", rc, out)
	}
	put(t, host, "host.txt", "host line\n")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "host work")
	gitT(t, clone, "fetch", "-q", host, "main:refs/host/main")
	put(t, clone, "mine.txt", "session line\n")
	out, _ := diffScript(t, clone, "1000000", "60", gitT(t, host, "rev-parse", "HEAD"))
	wantAll(t, out, "+session line\n")
	if strings.Contains(out, "host.txt") {
		t.Errorf("a synced commit the session has not merged is in the diff:\n%s", out)
	}
	gitT(t, clone, "merge", "-q", "refs/host/main")
	out, _ = diffScript(t, clone, "1000000", "60", "")
	wantAll(t, out, "+session line\n")
	if strings.Contains(out, "host") {
		t.Errorf("the host's commit is in the diff:\n%s", out)
	}
	if err := os.RemoveAll(filepath.Join(clone, ".git", "logs")); err != nil {
		t.Fatal(err)
	}
	gitT(t, clone, "update-ref", "-d", "refs/host/main")
	if out, rc := diffScript(t, clone, "1000000", "60", ""); rc != wsscript.DiffNoSeed || out != "" {
		t.Errorf("no seed: status %d, %q", rc, out)
	}
}

// A linked worktree's work gets a section of its own; a branch nobody has checked out and a nested repository are
// named, not shown.
func TestDiffScriptWorktreesAndTheUnshown(t *testing.T) {
	_, clone := sessionClone(t)
	idle, busy := filepath.Join(filepath.Dir(clone), "idle"), filepath.Join(clone, "busy")
	gitT(t, clone, "worktree", "add", "-q", "-b", "idle", idle)
	gitT(t, clone, "worktree", "add", "-q", "-b", "busy", busy)
	put(t, busy, "b.txt", "worktree line\n")
	gitT(t, clone, "checkout", "-qb", "parked")
	gitT(t, clone, "commit", "-q", "--allow-empty", "-m", "parked work")
	gitT(t, clone, "checkout", "-q", "main")
	nested := filepath.Join(clone, "vendored")
	gitT(t, clone, "init", "-q", nested)
	put(t, nested, "v.txt", "nested line\n")

	out, rc := diffScript(t, clone, "1000000", "60", "")
	if rc != 0 {
		t.Fatalf("status %d\n%s", rc, out)
	}
	wantAll(t, out, "no commits or changes since the seed", "== worktree "+busy+"\n== commits on busy", "+worktree line\n",
		"== not shown\n", "branch parked: 1 commit(s)\n", "a git repository of its own: "+nested+"\n")
	for _, bad := range []string{"nested line", "worktree " + idle, "branch idle", "own: " + busy} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in\n%s", bad, out)
		}
	}
}

// The script ends at its limits by itself, and what it started ends with it.
func TestDiffScriptLimits(t *testing.T) {
	_, clone := sessionClone(t)
	put(t, clone, "big.txt", strings.Repeat("line of the big file\n", 100000))
	if out, rc := diffScript(t, clone, "5000", "60", ""); rc != 0 || len(out) != 5000 {
		t.Errorf("size limit: status %d, %d bytes", rc, len(out))
	}
	pid := filepath.Join(t.TempDir(), "pid")
	gitT(t, clone, "config", "filter.slow.clean", "echo $$ > "+pid+"; exec sleep 300")
	put(t, clone, ".gitattributes", "f.txt filter=slow\n")
	put(t, clone, "f.txt", "new\n")
	start := time.Now()
	if _, rc := diffScript(t, clone, "1000000", "2", ""); rc != wsscript.DiffLate {
		t.Errorf("time limit: status %d", rc)
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("the script took %s", d)
	}
	b, err := os.ReadFile(pid)
	if err != nil {
		t.Fatal(err)
	}
	if exec.Command("kill", "-0", strings.TrimSpace(string(b))).Run() == nil {
		t.Error("the clone's filter still runs")
	}
}

// live is a backend whose sessions run the diff script on a clone of the test's.
type live struct {
	*fakeBackend
	t      *testing.T
	clones map[repo.Slug]string
}

func (b *live) Diff(_ context.Context, job driver.DiffJob) (driver.Diff, error) {
	clone, ok := b.clones[job.Slug]
	if !ok {
		return driver.Diff{}, driver.ErrNoSession
	}
	out, rc := diffScript(b.t, clone, job.Args()...)
	if rc != 0 {
		b.t.Errorf("script: status %d", rc)
	}
	return driver.Diff{Text: []byte(out)}, nil
}

func useLive(t *testing.T, b *live) *config.Config {
	t.Helper()
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	t.Cleanup(func() { hostDrivers = old })
	return &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
}

// emu diff shows a file the session has not committed, with its control characters escaped, while the session holds
// the workspace lock, and leaves the host's refs alone. It names the workspace it shows.
func TestDiffOfARunningSession(t *testing.T) {
	host, clone := sessionClone(t)
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	own, _ := repo.SlugOf(root)
	two := repo.NamedSlug(own, wsName(t, "two"))
	c := useLive(t, &live{fakeBackend: &fakeBackend{kind: workspace.KindContainer}, t: t, clones: map[repo.Slug]string{two: clone}})
	lock, err := workspace.LockWorkspace(c, two)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	put(t, clone, "evil.txt", "a\x1b[2Jb\u202ec\n")
	refs := gitT(t, host, "for-each-ref")

	out := stdoutOf(t, func() { err = ShowDiff(c, DiffOptions{RepoArg: host, Workspace: wsName(t, "two")}) })
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, out, two.String(), "+a[2Jb<U+202E>c\n")
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("a control character passed: %q", out)
	}
	if got := gitT(t, host, "for-each-ref"); got != refs {
		t.Errorf("host refs %q, were %q", got, refs)
	}
}

// With --task it shows that task's session, and without a running one it names emu review of the task.
func TestDiffOfATask(t *testing.T) {
	host, clone := sessionClone(t)
	root, err := repo.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	b := &live{fakeBackend: &fakeBackend{kind: workspace.KindContainer}, t: t}
	c := useLive(t, b)
	name, err := repo.ParseTaskName("fix-login")
	if err != nil {
		t.Fatal(err)
	}
	var ref sys.Refusal
	if err := ShowDiff(c, DiffOptions{RepoArg: host, Task: &name}); err == nil || errors.As(err, &ref) || !strings.Contains(err.Error(), "no task fix-login") {
		t.Errorf("no such task: %v", err)
	}
	task, _, err := workspace.OpenTask(c, root, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ShowDiff(c, DiffOptions{RepoArg: host, Task: &name}); !errors.As(err, &ref) || !strings.HasPrefix(ref.Try, "emu review --task fix-login ") {
		t.Errorf("no session: %v", err)
	}
	b.clones = map[repo.Slug]string{task.Slug: clone}
	put(t, clone, "a.txt", "task line\n")
	out := stdoutOf(t, func() { err = ShowDiff(c, DiffOptions{RepoArg: host, Task: &name}) })
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, out, task.Slug.String(), "+task line\n")
}

// Without a running session emu diff refuses and names emu review of the same workspace.
func TestDiffWithoutASession(t *testing.T) {
	host, _ := agentClone(t)
	c := useLive(t, &live{fakeBackend: &fakeBackend{kind: workspace.KindContainer}, t: t})
	var ref sys.Refusal
	err := ShowDiff(c, DiffOptions{RepoArg: host, Workspace: wsName(t, "two")})
	if !errors.As(err, &ref) || !strings.HasPrefix(ref.Try, "emu review --workspace two ") {
		t.Errorf("no session: %v", err)
	}
}
