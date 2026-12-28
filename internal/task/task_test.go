package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// The test binary stands in for emu in the detach tests: run as `<test binary> --no-input task runner ...` (what
// start spawns) it is the runner, with a fake session and import; with emuTestRole=start it is a caller running
// emu task start and exiting. Neither touches Docker.
const (
	emuTestRole    = "EMU_TASK_TEST_ROLE"
	emuTestDirs    = "EMU_TASK_TEST_DIRS" // state, tmp, config and log directories, joined by the list separator
	emuTestSession = "EMU_TASK_TEST_SESSION"
	emuTestArgs    = "EMU_TASK_TEST_ARGS" // start's name, repo and prompt, joined by the list separator
	emuTestWait    = "EMU_TASK_TEST_WAIT" // "1": start with --wait
)

// Tests run in parallel unless they replace os.Stdout and os.Stderr (relayStdio), set the output fence (sys.SetOutputFence),
// call t.Setenv (gitLog) or hold a short wall-clock limit.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	if len(os.Args) > 3 && os.Args[1] == "--no-input" && os.Args[2] == "task" && os.Args[3] == "runner" {
		os.Exit(fakeRunner(os.Args[4:]))
	}
	if os.Getenv(emuTestRole) == "start" {
		os.Exit(fakeStart())
	}
	testgit.Main(m)
}

// envHost is the Host the subprocess roles share: the directories from the environment, no gitleaks, no VMs, sleeps of
// at most 50 ms, each counted by a byte appended to runnerSleeps under the state directory (only a queued runner
// sleeps, once after each look that found the cap full, so the file's size is how many such looks it made), and a
// session that waits for the test (a "go" file under the state directory) or for SIGTERM, as emu run ends a session
// on SIGTERM.
func envHost() Host {
	d := filepath.SplitList(os.Getenv(emuTestDirs))
	c := &config.Config{StateDir: d[0], TmpDir: d[1], ConfigDir: d[2], HostStateDir: filepath.Join(d[0], "host")}
	h := testHost(c)
	h.Out = os.Stdout
	h.LogDir = d[3]
	h.Spawn = sys.Detached.Start
	h.Room = func(repo.Path, string) (driver.Room, error) { return lockRoom(c), nil }
	h.Sleep = func(d time.Duration) {
		if f, err := os.OpenFile(filepath.Join(c.StateDir, runnerSleeps), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
			_, _ = f.Write([]byte{'.'})
			_ = f.Close()
		}
		time.Sleep(min(d, 50*time.Millisecond))
	}
	h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
		if o.Held.File() == nil {
			return 0, "", errors.New("the session was handed no slot")
		}
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		_ = os.WriteFile(filepath.Join(c.StateDir, "session-started"), nil, 0o600)
		for range 600 {
			if _, err := os.Stat(filepath.Join(c.StateDir, "go")); err == nil && os.Getenv(emuTestSession) == "go" {
				return 0, "", nil
			}
			select {
			case <-term:
				return 143, "", nil
			case <-time.After(50 * time.Millisecond):
			}
		}
		return 1, "", nil
	}
	h.Import = func(workspace.Task) error { return os.WriteFile(filepath.Join(c.StateDir, "imported"), nil, 0o600) }
	return h
}

// sessionSlot is the one slot of lockRoom's route.
func sessionSlot(c *config.Config) string { return filepath.Join(c.StateDir, "session-slot") }

// lockRoom is the room of a route that runs one session at a time.
func lockRoom(c *config.Config) driver.Room {
	return func() (*slotfile.Held, string, error) {
		file, ok, err := slotfile.TryLock(sessionSlot(c))
		if err != nil || !ok {
			return nil, "the session slot is in use", err
		}
		return slotfile.Hold(file), "", nil
	}
}

func fakeRunner(args []string) int {
	o, err := ParseRunner(args)
	if err == nil {
		err = Runner(envHost(), o)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func fakeStart() int {
	a := filepath.SplitList(os.Getenv(emuTestArgs))
	name, err := repo.ParseTaskName(a[0])
	if err == nil {
		err = Start(envHost(), StartOptions{Name: name, RepoArg: a[1], Prompt: a[2], Wait: os.Getenv(emuTestWait) == "1"})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// testHost is a Host with nothing outside the test's directories: no gitleaks, no VMs, no spawn, session or import.
func testHost(c *config.Config) Host {
	return Host{
		C: c, Out: io.Discard, Exe: os.Args[0], LogDir: c.TmpDir,
		Policy: func() (*policy.Policy, error) { return policy.LoadPolicy(c.ConfigDir) },
		Scan:   func(string) importer.TextScan { return importer.TextScan{} },
		Dirty:  func(root string) bool { return repo.HasUncommitted(context.Background(), root) },
		Spawn:  func(sys.Detached) (int, error) { return 0, errors.New("no spawn in this test") },
		Session: func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
			return 0, "", errors.New("no session in this test")
		},
		Import:        func(workspace.Task) error { return errors.New("no import in this test") },
		Sleep:         time.Sleep,
		Notify:        func(string, string) error { return nil },
		Handoff:       func(workspace.Task) ([]byte, error) { return nil, nil },
		SessionImages: func() error { return nil },
		// The process's output belongs to the test binary, which runs runners at once: nothing is relayed.
		Relay: func(_ io.Writer, f func()) error { f(); return nil },
	}
}

type fixture struct {
	c    *config.Config
	root string
	log  string
}

// newFixture is a git repo whose policy table names claude, with machine_cap = limit, and emu's directories.
func newFixture(t *testing.T, limit int) fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "app")
	gitRun(t, "", "init", "-q", "-b", "main", root)
	gitRun(t, root, "commit", "-q", "--allow-empty", "-m", "init")
	f := fixture{c: &config.Config{StateDir: filepath.Join(base, "state"), TmpDir: filepath.Join(base, "tmp"),
		ConfigDir: filepath.Join(base, "config"), HostStateDir: filepath.Join(base, "state", "host")}, root: root, log: filepath.Join(base, "logs")}
	for _, d := range []string{f.c.StateDir, f.c.TmpDir, f.c.ConfigDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = \"claude\"\n", limit, root))
	return f
}

func (f fixture) policy(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func taskName(t *testing.T, s string) repo.TaskName {
	t.Helper()
	n, err := repo.ParseTaskName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (f fixture) task(t *testing.T, name string) workspace.Task {
	t.Helper()
	parent, err := repo.SlugOf(repo.Path{Root: f.root})
	if err != nil {
		t.Fatal(err)
	}
	tk, ok := workspace.FindTask(f.c, parent, taskName(t, name))
	if !ok {
		t.Fatalf("no task %s", name)
	}
	return tk
}

func (f fixture) hasTask(t *testing.T, name string) bool {
	t.Helper()
	parent, err := repo.SlugOf(repo.Path{Root: f.root})
	if err != nil {
		t.Fatal(err)
	}
	_, ok := workspace.FindTask(f.c, parent, taskName(t, name))
	return ok
}

// startCaller runs emu task start as a separate process, as a lead agent's tool call does, and returns its output
// and how long it took to exit.
func (f fixture) startCaller(t *testing.T, name, prompt, session string) (string, time.Duration) {
	t.Helper()
	return f.startCallerWait(t, name, prompt, session, false)
}

// startCallerWait is startCaller, with --wait when wait is set.
func (f fixture) startCallerWait(t *testing.T, name, prompt, session string, wait bool) (string, time.Duration) {
	t.Helper()
	w := "0"
	if wait {
		w = "1"
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), emuTestRole+"=start", emuTestSession+"="+session, emuTestWait+"="+w,
		emuTestDirs+"="+strings.Join([]string{f.c.StateDir, f.c.TmpDir, f.c.ConfigDir, f.log}, string(os.PathListSeparator)),
		emuTestArgs+"="+strings.Join([]string{name, f.root, prompt}, string(os.PathListSeparator)))
	began := time.Now()
	out, err := cmd.CombinedOutput()
	took := time.Since(began)
	if err != nil {
		t.Fatalf("emu task start: %v\n%s", err, out)
	}
	return string(out), took
}

// waitFor polls cond for up to 20 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 400 {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// start returns at once and the task runs on after the caller exits: the caller is a separate process that has
// exited while the task's runner still holds the session, and only then does the session end and the work import.
func TestStartReturnsAtOnceAndTheTaskFinishesAfterTheCallerExits(t *testing.T) {
	// Serial: the 2s limit on a subprocess start is too short beside parallel tests.
	f := newFixture(t, 1)
	out, took := f.startCaller(t, "fix-login", "fix the login", "go")
	if took >= 2*time.Second || !strings.Contains(out, "task fix-login: running") {
		t.Fatalf("start took %s and printed %q; want under 2s and the running task", took, out)
	}
	t.Logf("emu task start returned in %s", took)
	tk := f.task(t, "fix-login")
	if !tk.Status.Live() {
		t.Fatalf("after the caller exited the task is %+v; want its runner running", tk.Status)
	}
	if _, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x"); !errors.As(err, &machinecap.Full{}) {
		t.Fatalf("the runner does not hold the machine slot start took: %v", err)
	}
	if f.sessionSlotFree(t) {
		t.Fatal("the runner does not hold the session slot start took")
	}
	waitFor(t, "the session to start", func() bool {
		_, err := os.Stat(filepath.Join(f.c.StateDir, "session-started"))
		return err == nil
	})
	if err := os.WriteFile(filepath.Join(f.c.StateDir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task to import", func() bool {
		s := f.task(t, "fix-login").Status
		return s.State == workspace.TaskImported
	})
	if _, err := os.Stat(filepath.Join(f.c.StateDir, "imported")); err != nil {
		t.Errorf("the runner recorded imported without importing: %v", err)
	}
	waitFor(t, "the runner to free its slot", func() bool {
		s, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x")
		s.Release()
		return err == nil
	})
}

// cancel stops the running session, the runner imports nothing, and the task's workspace and records stay for an
// emu import --task.
func TestCancelStopsTheSessionAndKeepsTheWorkspace(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	f.startCaller(t, "fix-login", "fix the login", "term")
	waitFor(t, "the session to start", func() bool {
		_, err := os.Stat(filepath.Join(f.c.StateDir, "session-started"))
		return err == nil
	})
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	if err := Cancel(h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root}); err != nil {
		t.Fatal(err)
	}
	tk := f.task(t, "fix-login")
	if tk.Status.State != workspace.TaskEnded || !strings.Contains(tk.Status.Detail, "cancelled") || tk.Status.Live() || !tk.OwnerCancelled() {
		t.Fatalf("after cancel: %+v; want ended, cancelled, and held by the owner's cancel", tk)
	}
	if _, err := os.Stat(filepath.Join(f.c.StateDir, "imported")); err == nil {
		t.Error("a cancelled task was imported")
	}
	if _, ok := workspace.TaskOf(f.c, tk.Slug); !ok {
		t.Error("cancel removed the task's record")
	}
	if _, ok := workspace.LoadRecords(f.c)[tk.Slug]; !ok {
		t.Error("cancel removed the task workspace's record")
	}
	if want := "emu import --task fix-login " + f.root; !strings.Contains(out.String(), want) {
		t.Errorf("cancel printed %q; want the import that brings the work back, %q", out.String(), want)
	}
	out.Reset()
	if err := Cancel(h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root}); err != nil || !strings.Contains(out.String(), "nothing to stop") {
		t.Errorf("a second cancel: %v, %q", err, out.String())
	}
	parent, _ := repo.SlugOf(repo.Path{Root: f.root})
	evs, err := workspace.ReadRepoSessions(f.c, parent)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for _, e := range evs {
		if e.Event == workspace.EventTask {
			acts = append(acts, e.Action+"/"+string(e.Surface)+"/"+e.Task+"/"+e.Workspace)
		}
	}
	// One start and one cancel: the second cancel stopped nothing, so it is not an action.
	if want := "start/terminal/fix-login/" + tk.Slug.String() + " cancel/terminal/fix-login/" + tk.Slug.String(); strings.Join(acts, " ") != want {
		t.Errorf("task actions %v; want %s", acts, want)
	}
}

// A start beyond the cap is refused at once and opens no task; a name the repo has returns that task even then.
func TestStartRefusesAFullMachine(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	held, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other schedule nightly")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	spawned := false
	h.Spawn = func(sys.Detached) (int, error) { spawned = true; return 0, errors.New("unexpected") }
	err = Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login"})
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "machine cap of 1") || !strings.Contains(r.What, "emu-other schedule nightly") ||
		!strings.HasPrefix(r.Try, "emu task start fix-login") {
		t.Fatalf("start on a full machine: %v; want a refusal naming the cap and its holder", err)
	}
	if spawned || f.hasTask(t, "fix-login") {
		t.Fatal("a refused start started or opened something")
	}
	parent, _ := repo.SlugOf(repo.Path{Root: f.root})
	if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "old"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.UpdateTaskStatus(f.c, f.task(t, "old"), func(s *workspace.TaskStatus) { s.State = workspace.TaskImported }); err != nil {
		t.Fatal(err)
	}
	if err := Start(h, StartOptions{Name: taskName(t, "old"), RepoArg: f.root, Prompt: "again"}); err != nil ||
		!strings.Contains(out.String(), "task old: imported") || spawned {
		t.Fatalf("start of an existing name on a full machine: %v, %q; want the task as it stands", err, out.String())
	}
	if n := len(workspace.TasksOf(f.c, parent)); n != 1 {
		t.Errorf("%d tasks; want 1", n)
	}
}

// A start with the default cap runs while two interactive VM sessions hold their slots: the cap counts tasks and ticks.
func TestStartBesideTwoVMSessions(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, policy.DefaultMachineCap)
	for n, holder := range []string{"emu-a session, 6 GiB, pid 1", "emu-b session, 6 GiB, pid 2"} {
		testinstance.HoldSlot(t, f.c.HostStateDir, "vm/linux-slots", strconv.Itoa(n), holder)
	}
	h := testHost(f.c)
	spawned := false
	h.Spawn = func(sys.Detached) (int, error) { spawned = true; return 0, errors.New("no spawn in this test") }
	err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login"})
	if !spawned {
		t.Fatalf("start beside two VM sessions: %v; want its runner spawned", err)
	}
}

// emu task start in a repo whose history was rewritten after its own workspace was seeded is refused before a runner
// starts, and the refusal's try is the step that unblocks it: emu rm of that old workspace, not emu run --fresh.
func TestStartAfterRewrittenHistoryNamesEmuRmOfTheOldWorkspace(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	root := repo.Path{Root: f.root}
	parent, _ := repo.SlugOf(root)
	if err := workspace.Admit(context.Background(), f.c, parent, root, false, true); err != nil {
		t.Fatal(err)
	}
	gitRun(t, f.root, "commit", "-q", "--amend", "--allow-empty", "-m", "init, rewritten")
	h := testHost(f.c)
	spawned := false
	h.Spawn = func(sys.Detached) (int, error) { spawned = true; return 0, errors.New("unexpected") }
	err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login"})
	var r sys.Refusal
	if !errors.As(err, &r) || r.Try != "emu rm "+parent.String() || !strings.Contains(r.What, "emu rm deletes it and the repo's tasks") ||
		strings.Contains(r.What, "--fresh") {
		t.Fatalf("start after a rewrite: %v; want a refusal whose try is emu rm %s", err, parent)
	}
	if spawned || f.hasTask(t, "fix-login") {
		t.Fatal("a refused start started or opened something")
	}
	if slot, err := machinecap.Take(f.c.HostStateDir, 1, "next"); err != nil {
		t.Errorf("the refused start kept its slot: %v", err)
	} else {
		slot.Release()
	}
}

// Through start a caller gets neither another repo's workspace nor a flag: the name opens a task of the repo start
// resolved, the runner it spawns is told only the task, its repo and the prompt, and a prompt that is a flag or
// holds a secret starts nothing.
func TestStartIsBoundToItsRepoAndTakesNoFlags(t *testing.T) {
	t.Parallel()
	a := newFixture(t, 4)
	b := newFixture(t, 4)
	b.c = a.c
	a.policy(t, fmt.Sprintf("[repo.%q]\ntool = \"claude\"\nnet = \"dev\"\n[repo.%q]\ntool = \"claude\"\n", a.root, b.root))
	var spawned []sys.Detached
	h := testHost(a.c)
	h.Out = &bytes.Buffer{}
	h.Spawn = func(d sys.Detached) (int, error) { spawned = append(spawned, d); return os.Getpid(), nil }
	for _, root := range []string{a.root, b.root} {
		if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: root, Prompt: "fix the login"}); err != nil {
			t.Fatal(err)
		}
	}
	ta, tb := a.task(t, "fix-login"), b.task(t, "fix-login")
	if ta.Slug == tb.Slug || ta.Repo != a.root || tb.Repo != b.root {
		t.Fatalf("two repos' tasks of one name share a workspace: %+v %+v", ta, tb)
	}
	want := []string{"--no-input", "task", "runner", "--slot-fd", "3", "fix-login", b.root, "fix the login"}
	if len(spawned) != 2 || strings.Join(spawned[1].Args, "\x00") != strings.Join(want, "\x00") || !spawned[1].LogStdout ||
		len(spawned[1].Extra) != 1 {
		t.Fatalf("runner spawned as %+v; want exactly %q with the slot handed down", spawned, want)
	}
	for _, tc := range []struct {
		prompt string
		scan   importer.TextScan
		want   string
	}{
		{"--yolo", importer.TextScan{}, "read as a flag"},
		{"use key ghp_x", importer.TextScan{Findings: []importer.TextFinding{{Rule: "github-pat", Line: 1}}}, "github-pat at line 1"},
		{"fix it", importer.TextScan{Failure: "boom"}, "cannot scan"},
	} {
		h.Scan = func(string) importer.TextScan { return tc.scan }
		err := Start(h, StartOptions{Name: taskName(t, "other"), RepoArg: a.root, Prompt: tc.prompt})
		if err == nil || !strings.Contains(err.Error(), tc.want) || a.hasTask(t, "other") {
			t.Errorf("prompt %q: %v; want a refusal containing %q and no task", tc.prompt, err, tc.want)
		}
	}
}

// Whether a task runs its tool's no-prompt mode is the repo's task_yolo alone (true by default): the start record
// notes it, and the runner's command line, the only thing start hands on, never carries it.
func TestStartRecordsTaskYoloFromPolicyOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 4)
	var spawned []sys.Detached
	h := testHost(f.c)
	h.Spawn = func(d sys.Detached) (int, error) { spawned = append(spawned, d); return os.Getpid(), nil }
	start := func(name string) {
		t.Helper()
		if err := Start(h, StartOptions{Name: taskName(t, name), RepoArg: f.root, Prompt: "fix the login"}); err != nil {
			t.Fatal(err)
		}
	}
	start("on")
	f.policy(t, fmt.Sprintf("[repo.%q]\ntool = \"claude\"\ntask_yolo = false\n", f.root))
	start("off")
	parent, _ := repo.SlugOf(repo.Path{Root: f.root})
	evs, err := workspace.ReadRepoSessions(f.c, parent)
	if err != nil {
		t.Fatal(err)
	}
	yolo := map[string]bool{}
	for _, e := range evs {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionStart {
			yolo[e.Task] = e.Yolo
		}
	}
	if len(yolo) != 2 || !yolo["on"] || yolo["off"] {
		t.Errorf("start records' yolo %v; want on: true (the default), off: false (task_yolo = false)", yolo)
	}
	for _, d := range spawned {
		if slices.Contains(d.Args, "--yolo") {
			t.Errorf("runner args %q carry --yolo", d.Args)
		}
	}
}

// start says when the host tree has changes the session will not see.
func TestStartReportsUncommittedChanges(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	if err := os.WriteFile(filepath.Join(f.root, "wip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	h := testHost(f.c)
	h.Out = &out
	h.Spawn = func(sys.Detached) (int, error) { return os.Getpid(), nil }
	if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix it"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "uncommitted changes") || !strings.Contains(out.String(), "branch main") {
		t.Errorf("start printed %q; want the uncommitted-changes note", out.String())
	}
}

// A start for a name the repo already has starts nothing and says so, with how to try again, whatever state the task
// is in; the output never claims a session began.
func TestStartOfAnExistingNameSaysNoSessionStarted(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	for _, tc := range []struct{ state, want string }{
		{workspace.TaskEnded, "task fix-login already exists (ended): no new session was started\n  the prompt was not used; to try again, use another name"},
		{workspace.TaskRefused, "(refused): no new session was started"},
		{workspace.TaskImported, "(imported): no new session was started"},
		{workspace.TaskWaiting, "(waiting): no new session was started"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := newFixture(t, 1)
			if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "fix-login"), nil); err != nil {
				t.Fatal(err)
			}
			if _, err := workspace.UpdateTaskStatus(f.c, f.task(t, "fix-login"), func(s *workspace.TaskStatus) { *s = workspace.TaskStatus{State: tc.state, Updated: time.Now()} }); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			h := testHost(f.c)
			h.Out = &out
			spawned := false
			h.Spawn = func(sys.Detached) (int, error) { spawned = true; return 0, errors.New("unexpected") }
			if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "again"}); err != nil {
				t.Fatal(err)
			}
			if spawned || !strings.Contains(out.String(), "task fix-login: "+tc.state+"\n") || !strings.Contains(out.String(), tc.want) {
				t.Errorf("start printed %q (spawned %v); want the task as it stands and %q", out.String(), spawned, tc.want)
			}
		})
	}
}

// The runner imports a clean session's work as a tick does; a refused import leaves the task refused, naming the
// owner's import, and a failed session imports nothing.
func TestRunnerImportsOrPauses(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	for _, tc := range []struct {
		name      string
		rc        int
		importErr error
		state     string
		imports   int
	}{
		{"clean", 0, nil, workspace.TaskImported, 1},
		{"refused", 0, sys.Refuse("branch work is blocked: .githooks/pre-commit", "emu review"), workspace.TaskRefused, 1},
		{"failed", 2, nil, workspace.TaskEnded, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 1)
			if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "fix-login"), nil); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			h := testHost(f.c)
			h.Out = &out
			var got *driver.RunOptions
			h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
				got = o
				return tc.rc, "", nil
			}
			imports := 0
			h.Import = func(workspace.Task) error { imports++; return tc.importErr }
			_ = Runner(h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix it"})
			s := f.task(t, "fix-login").Status
			if s.State != tc.state || imports != tc.imports || got == nil || !got.Yolo || string(got.Net) != "llm" {
				t.Fatalf("status %+v after %d imports, session options %+v", s, imports, got)
			}
			if s.Exit == nil || *s.Exit != tc.rc {
				t.Errorf("recorded exit status %v, want %d", s.Exit, tc.rc)
			}
			// The first session records the commit its base branch seeds the workspace from (D-193).
			if head, err := exec.Command("git", "-C", f.root, "rev-parse", "main").Output(); err != nil || f.task(t, "fix-login").Seed != strings.TrimSpace(string(head)) {
				t.Errorf("recorded seed %q, want main's commit %s (%v)", f.task(t, "fix-login").Seed, head, err)
			}
			if tc.importErr != nil && (!strings.Contains(s.Detail, "blocked") || !strings.Contains(out.String(), "emu import --task fix-login")) {
				t.Errorf("refusal not reported: %+v\n%s", s, out.String())
			}
			if err := Runner(h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "again"}); err == nil {
				t.Error("a runner started an ended task again")
			}
		})
	}
}

// An oom end names the cap the backend applied; a backend that carried none keeps the text it had.
func TestExitedDetailNamesTheAppliedMemoryCap(t *testing.T) {
	t.Parallel()
	set := sys.Mem(8 * sys.GiB)
	for _, tc := range []struct {
		name string
		mem  *sys.Mem
		cap  *driver.MemCap
		want string
	}{
		{"set", &set, &driver.MemCap{Size: set}, "the session exited 137 (oom: the memory cap of 8g (mem)); nothing imported"},
		{"unset, the route default", nil, &driver.MemCap{Size: sys.Mem(6 * sys.GiB), Default: true}, "the session exited 137 (oom: the default memory cap of 6g (mem)); nothing imported"},
		{"no cap carried, mem set", &set, nil, "the session exited 137 (oom: the memory cap of 8g (mem)); nothing imported"},
		{"no cap carried, mem unset", nil, nil, "the session exited 137 (oom: the memory cap (mem)); nothing imported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := exitedDetail(137, driver.EndOOM, &driver.RunOptions{Mem: tc.mem, OOMCap: tc.cap}, workspace.TaskStatus{}); got != tc.want {
				t.Errorf("detail %q, want %q", got, tc.want)
			}
		})
	}
}

// A session the backend ended is recorded with the reason and the limit that applied, so the lead agent can tell an
// idle watchdog from the memory cap, the deadline and the disk floor; a plain failure carries none.
func TestRunnerRecordsWhyTheBackendEndedTheSession(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	mem := sys.Mem(6 * sys.GiB)
	for _, tc := range []struct {
		name, reason string
		rc           int
		want         string
	}{
		{"idle", driver.EndIdle, 143, "the session exited 143 (idle-timeout: the tool wrote nothing for 20m (idle_timeout)); nothing imported"},
		{"oom", driver.EndOOM, 137, "the session exited 137 (oom: the memory cap of 6g (mem)); nothing imported"},
		{"deadline", driver.EndDeadline, 143, "the session exited 143 (deadline: the session reached its time limit of 8h (timeout)); nothing imported"},
		{"disk", driver.EndDiskFloor, 137, "the session exited 137 (disk-floor: free disk space fell below 10g (min_free)); nothing imported"},
		{"plain failure", "", 2, "the session exited 2; nothing imported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 1)
			if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "fix-login"), nil); err != nil {
				t.Fatal(err)
			}
			h := testHost(f.c)
			h.Out = &bytes.Buffer{}
			h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
				o.IdleTimeout, o.Mem, o.Timeout, o.MinFree = sys.Timeout(20*time.Minute), &mem, sys.Timeout(8*time.Hour), 10*sys.GiB
				return tc.rc, tc.reason, nil
			}
			_ = Runner(h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix it"})
			s := f.task(t, "fix-login").Status
			if s.State != workspace.TaskEnded || s.Detail != tc.want || s.EndReason != tc.reason {
				t.Errorf("status %+v; want ended with detail %q and end reason %q", s, tc.want, tc.reason)
			}
			var out bytes.Buffer
			h.Out = &out
			h.Branches = func(workspace.Task, *importer.Reads) ([]importer.BranchStatus, error) { return nil, nil }
			if err := Status(h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, JSON: true}); err != nil {
				t.Fatal(err)
			}
			var doc struct {
				EndReason *string `json:"end_reason"`
				Detail    string  `json:"detail"`
			}
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			if (tc.reason == "") != (doc.EndReason == nil) || (doc.EndReason != nil && *doc.EndReason != tc.reason) || doc.Detail != tc.want {
				t.Errorf("status document %s; want end_reason %q (null for none) and detail %q", out.String(), tc.reason, tc.want)
			}
		})
	}
}

// While its session runs, the task's record carries the deadline the session's --timeout sets; once it ends, none.
func TestRunnerRecordsTheSessionDeadlineWhileItRuns(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "fix-login"), nil); err != nil {
		t.Fatal(err)
	}
	h := testHost(f.c)
	h.Out = &bytes.Buffer{}
	var during workspace.TaskStatus
	var timeout time.Duration
	before := time.Now()
	h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
		during, timeout = f.task(t, "fix-login").Status, time.Duration(o.Timeout)
		return 0, "", nil
	}
	_ = Runner(h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix it"})
	if timeout == 0 || during.State != workspace.TaskRunning || during.Deadline.Before(before.Add(timeout-time.Second)) || during.Deadline.After(time.Now().Add(timeout)) {
		t.Errorf("during the session: %+v with timeout %v; want running with a deadline that far ahead", during, timeout)
	}
	if after := f.task(t, "fix-login").Status; !after.Deadline.IsZero() {
		t.Errorf("after the session the record keeps deadline %v", after.Deadline)
	}
}
