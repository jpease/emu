//go:build integration

package docker

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// TestMain points EMU_CONFIG at an empty scratch directory for the whole package, so the emu the tests start reads no
// policy.toml and no provider keys from the machine's own config directory. A host policy with `mem = "16g"` gives
// the session 16 GiB where TestContainerHardening expects the 6 GiB default, and a host env file would put real
// keys into sessions. A test that needs a policy or keys sets its own EMU_CONFIG.
//
// It also makes the package an emu instance of its own (testinstance.Enter: EMU_INSTANCE, ports, pools, state and temp
// directories), so the tests leave the machine's own emu alone, and stops that instance's proxy when they end. The
// package's unit tests, which expect the default instance, are left to `go test ./...` (testinstance.OnlyIntegrationTests).
//
// A test that calls the driver directly makes this binary the emu that starts the session's watcher (spawnWatcher runs
// os.Executable), so the binary is also that emu (runAsEmu).
func TestMain(m *testing.M) {
	flag.Parse()
	if args := flag.Args(); len(args) > 0 {
		if err := runAsEmu(args); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	_, file, _, _ := runtime.Caller(0)
	filtered, err := testinstance.OnlyIntegrationTests(filepath.Dir(file))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	leave, err := testinstance.Enter()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg, err := os.MkdirTemp("", "emu-it-config-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("EMU_CONFIG", cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	c, err := instanceReady()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		_ = os.RemoveAll(cfg)
		leave()
		os.Exit(1)
	}
	if err := sweepDeadRuns(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "removing what killed test runs left:", err)
	}
	code := m.Run()
	if len(linuxOnly) > 0 {
		fmt.Fprintf(os.Stderr, "NOT RUN on this %s host, which has no container route (DECISIONS D-512); the linux workflow's integration "+
			"job runs these (%d):\n  %s\n", runtime.GOOS, len(linuxOnly), strings.Join(linuxOnly, "\n  "))
		if code == 0 && !dockerUsed {
			fmt.Fprintln(os.Stderr, "FAIL: no selected test can run on this host")
			code = 1
		}
	}
	if code == 0 && len(linuxOnly) == 0 {
		recordVerified(filtered)
	}
	// In this process, not with `emu down`, which on macOS stops the instance's proxy VM and leaves its Docker stack.
	if err := proxy.DockerCompose(c, "down"); err != nil {
		fmt.Fprintln(os.Stderr, "stopping the tests' proxy:", err)
	}
	_ = os.RemoveAll(cfg)
	leave()
	os.Exit(code)
}

// runAsEmu runs the emu command args, which the driver under test started from this binary, in the tests' instance (its
// environment is inherited). Any command but the watcher is an error: the test binary ignores arguments it does not
// know, so without this it would run the whole suite again beside the first, on the same proxy.
func runAsEmu(args []string) error {
	if args[0] != "watch" {
		return fmt.Errorf("the integration test binary was started as emu %s, which it cannot run", strings.Join(args, " "))
	}
	o, err := ParseWatch(args[1:])
	if err != nil {
		return err
	}
	c, err := config.LoadConfig()
	if err != nil {
		return err
	}
	return Watch(c, o)
}

// instanceReady is the tests' instance's config, or why no test can run: Docker does not answer, or the instance's
// image is missing or was built from other assets, which every session refuses.
func instanceReady() (*config.Config, error) {
	c, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}
	if err := dockercli.NeedDocker(context.Background()); err != nil {
		return nil, err
	}
	if err := ensureImage(context.Background(), c); err != nil {
		why := err.Error()
		var r sys.Refusal
		if errors.As(err, &r) {
			why = r.What // its Try rebuilds the default instance's image
		}
		return nil, fmt.Errorf("%s\n  for the tests' own image, from the checkout's root: %s", why, testinstance.BuildCommand)
	}
	return c, nil
}

// recordVerified writes the Docker version and asset digest to verified.json in the default instance's state
// directory (as emu resolves it with EMU_INSTANCE and EMU_STATE unset) after a full passing run on a Linux host: the
// default instance's emu run compares the engine's version with it. It is the only file a test run writes outside its
// own instance. A filtered run (-run) or a missing engine records nothing; of a run split into parts, the part that
// ends last records it, once all have passed.
func recordVerified(filtered bool) {
	if filtered || testing.Short() {
		return
	}
	if all, err := testinstance.PartPassed(); err != nil {
		fmt.Fprintln(os.Stderr, "verified.json not written:", err)
		return
	} else if !all {
		return
	}
	v, err := serverVersion(context.Background())
	if err != nil {
		return
	}
	sum, err := config.AssetDigest(shipped.Assets)
	if err != nil {
		fmt.Fprintln(os.Stderr, "verified.json not written:", err)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "verified.json not written:", err)
		return
	}
	state := config.EmuEnv(home, func(string) string { return "" })["EMU_STATE"]
	if err := WriteVerified(state, Verified{DockerVersion: v, Assets: sum}); err != nil {
		fmt.Fprintln(os.Stderr, "verified.json not written:", err)
	}
}

func binDir(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	d := filepath.Join(filepath.Dir(file), "..", "..", "..", "bin")
	if _, err := os.Stat(filepath.Join(d, "emu")); err != nil {
		t.Fatalf("bin/emu missing; run `just build` (or `just integration`): %v", err)
	}
	return d
}

type result struct {
	out string // stdout and stderr, interleaved
	rc  int
	dur time.Duration
}

// run executes bin/emu with args in dir and returns its combined output and exit status.
func run(t *testing.T, dir string, args ...string) result {
	t.Helper()
	cmd := exec.Command(filepath.Join(binDir(t), "emu"), args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	start := time.Now()
	err := cmd.Run()
	rc := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		rc = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running emu: %v", err)
	}
	return result{out: buf.String(), rc: rc, dur: time.Since(start)}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo makes a throwaway repo with one commit and registers workspace cleanup for it.
func newRepo(t *testing.T, marker string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "emutest")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, marker), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-qm", "init")
	// --force: tests leave uncommitted files (the disk-floor fill), which plain rm keeps as unimported work.
	t.Cleanup(func() { run(t, repo, "rm", "--force") })
	return repo
}

// linuxOnly are the tests needContainerRoute kept from running on this host, and dockerUsed whether any test ran:
// TestMain reports the first and fails a run that has only those.
var (
	linuxOnly  []string
	dockerUsed bool
)

// needDocker is the gate of a test that calls the driver or its containers directly, which any host with a Docker
// engine runs, a Mac included.
func needDocker(t *testing.T) {
	t.Helper()
	dockerUsed = true
	if exec.Command("docker", "info").Run() != nil {
		t.Fatal("Docker is not running")
	}
}

// needContainerRoute is the gate of a test that goes through the emu command (run, import, reap): emu has its container
// route only on a Linux host, and on macOS runs the same commands in Linux VMs (DECISIONS D-512).
func needContainerRoute(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		linuxOnly = append(linuxOnly, t.Name())
		t.Skip("emu's container route needs a Linux host (D-512)")
	}
	needDocker(t)
}

func line(out, prefix string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(l, prefix))
		}
	}
	return ""
}

// The container must have no capabilities, a read-only root, no direct egress, the proxy allowlist in force, the
// documented memory/pids limits, and the tool's exit status must propagate. A shell session reaches no vendor host, so the
// allowed probe is a dev-list host.
func TestContainerHardening(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	script := `
echo "uid=$(id -u)"
echo "caps=$(grep '^CapEff' /proc/self/status | awk '{print $2}')"
if touch /rootfs-test 2>/dev/null; then echo rootfs=writable; else echo rootfs=readonly; fi
echo "direct=$(curl -sS -m 5 -o /dev/null -w '%{http_code}' https://1.1.1.1 2>/dev/null)"
echo "allowed=$(curl -sS -m 8 -o /dev/null -w '%{http_code}' https://static.rust-lang.org 2>/dev/null)"
echo "denied=$(curl -sS -m 8 -o /dev/null -w '%{http_code}' https://example.com 2>/dev/null)"
echo "mem=$(cat /sys/fs/cgroup/memory.max) pids=$(cat /sys/fs/cgroup/pids.max)"
exit 7`
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c", script)
	if r.rc != 7 {
		t.Errorf("exit status = %d, want 7\n%s", r.rc, r.out)
	}
	for k, want := range map[string]string{"uid=": "1000", "caps=": "0000000000000000", "rootfs=": "readonly", "direct=": "000", "denied=": "000"} {
		if got := line(r.out, k); got != want {
			t.Errorf("%s%s, want %s\n%s", k, got, want, r.out)
		}
	}
	if got := line(r.out, "allowed="); got == "" || got == "000" {
		t.Errorf("allowlisted host unreachable through the proxy: %q\n%s", got, r.out)
	}
	if got := line(r.out, "mem="); got != "6442450944 pids=2048" {
		t.Errorf("limits = %q, want 6442450944 pids=2048", got)
	}
}

// A commit made in the sandbox must come back as refs/agent/<slug>/main without touching the working branch.
func TestContainerImportRoundTrip(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	before := gitIn(t, repo, "rev-parse", "HEAD")
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo agent > from-agent.txt && git add -A && git commit -qm "from agent" && echo "touched Makefile" > Makefile && git add -A && git commit -qm "add makefile"`)
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	imp := run(t, repo, "import")
	if imp.rc != 0 {
		t.Fatalf("import failed (%d)\n%s", imp.rc, imp.out)
	}
	slug, err := slugString(repo)
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/agent/" + slug + "/main"
	if got := gitIn(t, repo, "log", "-1", "--format=%s", ref); got != "add makefile" {
		t.Errorf("imported tip = %q", got)
	}
	if after := gitIn(t, repo, "rev-parse", "HEAD"); after != before {
		t.Errorf("import moved the working branch: %s -> %s", before, after)
	}
	if !strings.Contains(imp.out, "REVIEW BEFORE BUILDING") || !strings.Contains(imp.out, "Makefile") {
		t.Errorf("import did not flag a changed Makefile:\n%s", imp.out)
	}
	if _, err := os.Stat(filepath.Join(repo, "from-agent.txt")); err == nil {
		t.Error("import must not check anything out")
	}
}

// Commits on a detached HEAD belong to no branch; they must still come back, under a named ref, with a warning.
func TestContainerImportDetachedHead(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`git checkout -q --detach && git commit -q --allow-empty -m "detached work"`)
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	imp := run(t, repo, "import")
	if imp.rc != 0 {
		t.Fatalf("import failed (%d)\n%s", imp.rc, imp.out)
	}
	slug, err := slugString(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, repo, "log", "-1", "--format=%s", "refs/agent/"+slug+"/"+importer.DetachedBranch); got != "detached work" {
		t.Errorf("detached commit not imported: %q", got)
	}
	if !strings.Contains(imp.out, "left HEAD detached") {
		t.Errorf("import did not warn about the detached HEAD:\n%s", imp.out)
	}
}

// The timeout must stop the container, and the repo default must work from a subdirectory.
func TestContainerTimeoutAndRepoFromSubdir(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	sub := filepath.Join(repo, "deep", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	r := run(t, sub, "run", "--timeout", "15s", "shell", "--", "bash", "-c", "sleep 120; echo SURVIVED")
	if strings.Contains(r.out, "SURVIVED") || r.rc == 0 {
		t.Errorf("timeout did not stop the session (rc=%d)\n%s", r.rc, r.out)
	}
	if r.dur > 60*time.Second {
		t.Errorf("took %s to stop a 15s timeout", r.dur)
	}
}

// checkDiskFloor sets --min-free 1 GiB lower than a start allows (sys.SessionHeadroom under the free space on the
// session's disk) and appends 8 GiB to a workspace file in 256 MiB steps a second apart: the session must be killed
// before the last step. A single 8 GiB dd proves nothing about the kill: it lands in the VM's page cache at several
// GB/s, and `docker kill` stalls for seconds while the VM flushes it, so dd finishes first. A floor above the free
// space must refuse to start.
func checkDiskFloor(t *testing.T, repo, bash string, free sys.Size) {
	t.Helper()
	if free < 16*sys.GiB {
		t.Fatalf("only %s free on Docker's disk; the test may write 8 GiB and needs 16 GiB free", free)
	}
	r := run(t, repo, "run", "--timeout", "4m", "--min-free", (free + 10*sys.GiB).String(), "shell", "--", bash, "-c", "echo STARTED")
	if r.rc == 0 || strings.Contains(r.out, "STARTED") || !strings.Contains(r.out, "a start needs") {
		t.Errorf("a session started on a disk below --min-free (rc=%d)\n%s", r.rc, r.out)
	}
	r = run(t, repo, "run", "--timeout", "4m", "--min-free", (free - sys.SessionHeadroom - sys.GiB).String(), "shell", "--", bash, "-c",
		"for i in $(seq 32); do dd if=/dev/zero of=fill bs=1048576 count=256 oflag=append conv=notrunc 2>/dev/null; sleep 1; done; echo SURVIVED")
	if strings.Contains(r.out, "SURVIVED") || r.rc == 0 {
		t.Errorf("an 8 GiB write past --min-free ran its course (rc=%d)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "below --min-free") {
		t.Errorf("no disk-floor kill reported\n%s", r.out)
	}
}

func TestContainerDiskFloor(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	testinstance.QuietDisk(t)
	free, err := dockerDisk(config.EnvOr("EMU_IMAGE", "emu:latest")).Free()
	if err != nil {
		t.Fatalf("measuring Docker's disk (is the proxy up? emu up): %v", err)
	}
	checkDiskFloor(t, repo, "bash", free)
}

// survivor is a session whose emu run the test SIGKILLs while the container keeps running.
type survivor struct {
	name string // the session container's name
	log  string // emu run's log
	cmd  *exec.Cmd
}

// startSurvivor starts `emu run args...` and waits for its session container to run. The cleanup removes the
// container, which a stopped session leaves behind for its volumes' sake.
func startSurvivor(t *testing.T, repo string, args ...string) survivor {
	t.Helper()
	cmd, logPath := startRun(t, repo, args...)
	filter := "name=emu-shell-.*-" + strconv.Itoa(cmd.Process.Pid) + "$"
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		out, _ := exec.Command("docker", "ps", "--filter", filter, "--format", "{{.Names}}").Output()
		if name := strings.TrimSpace(string(out)); name != "" {
			return survivor{name: name, log: logPath, cmd: cmd}
		}
		if time.Since(start) > 90*time.Second {
			out, _ := os.ReadFile(logPath)
			t.Fatalf("session container never started\n%s", out)
		}
	}
}

// kill SIGKILLs emu run alone: its docker client and the watcher it started stay up.
func (s survivor) kill(t *testing.T) {
	t.Helper()
	if err := s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = s.cmd.Wait()
}

func (s survivor) running() bool {
	out, _ := exec.Command("docker", "ps", "-q", "--filter", "name=^"+s.name+"$").Output()
	return len(strings.TrimSpace(string(out))) > 0
}

// waitStopped waits up to limit for the container to stop and returns when it did.
func (s survivor) waitStopped(t *testing.T, limit time.Duration, why string) time.Time {
	t.Helper()
	deadline := time.Now().Add(limit)
	for s.running() {
		if time.Now().After(deadline) {
			out, _ := os.ReadFile(s.log)
			t.Fatalf("%s still running %s after %s\n%s", s.name, limit, why, out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return time.Now()
}

// checkWatcherCleanup checks that the watcher, with emu reap never run, exits and removes what the session left:
// its container, sidecars (everything labelled emu.session) and network.
func (s survivor) checkWatcherCleanup(t *testing.T) {
	t.Helper()
	net := SessionID{s: s.name}.Network()
	gone := func() string {
		if out, _ := exec.Command("pgrep", "-f", "emu watch .*--session "+s.name).Output(); len(strings.TrimSpace(string(out))) > 0 {
			return "the watcher is still running"
		}
		if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "label=emu.session="+s.name).Output(); len(strings.TrimSpace(string(out))) > 0 {
			return "a container labelled emu.session=" + s.name + " is left"
		}
		if exec.Command("docker", "network", "inspect", net).Run() == nil {
			return "network " + net + " is left"
		}
		return ""
	}
	var left string
	for start := time.Now(); ; time.Sleep(500 * time.Millisecond) {
		if left = gone(); left == "" {
			return
		}
		if time.Since(start) > 30*time.Second {
			t.Fatalf("after the session stopped: %s", left)
		}
	}
}

// checkRecord checks what the session record says of the killed session, for emu denied to end it: a slot line with its
// subnet before its start line, its deadline, and no end line.
func (s survivor) checkRecord(t *testing.T, deadline time.Time) {
	t.Helper()
	evs, err := workspace.ReadSessions(&config.Config{StateDir: os.Getenv("EMU_STATE")}, repo.Slug{})
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(evs, func(e workspace.SessionEvent) bool {
		return e.Event == workspace.EventStart && e.Session == s.name
	})
	if at < 0 {
		t.Fatalf("no start line for %s in %d events", s.name, len(evs))
	}
	start := evs[at]
	if !slices.ContainsFunc(evs[:at], func(e workspace.SessionEvent) bool {
		return e.Event == workspace.EventSlot && e.Addr == start.Addr
	}) {
		t.Errorf("no slot line with the subnet %q before the start line", start.Addr)
	}
	if !start.Deadline.Equal(deadline) {
		t.Errorf("the start line's deadline is %s, the container's %s", start.Deadline, deadline)
	}
	if slices.ContainsFunc(evs[at:], func(e workspace.SessionEvent) bool {
		return e.Event == workspace.EventEnd && e.Session == s.name
	}) {
		t.Error("the killed session has an end line")
	}
}

// SIGKILLing emu run alone leaves the container running with its docker client attached; the watcher emu run
// started must stop it within seconds of its deadline, with no `emu reap` to do it.
func TestContainerDeadlineSurvivesKill(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	s := startSurvivor(t, repo, "--timeout", "25s", "shell", "--", "sleep", "600")
	out, err := exec.Command("docker", "inspect", "--format", `{{index .Config.Labels "emu.deadline"}}`, s.name).Output()
	if err != nil {
		t.Fatal(err)
	}
	d, err := parseDeadline(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	s.kill(t)
	time.Sleep(2 * time.Second)
	if !s.running() {
		t.Fatal("container stopped before its deadline, after emu run was killed")
	}
	deadline := time.Unix(int64(d), 0)
	stopped := s.waitStopped(t, time.Until(deadline)+3*time.Second, "its deadline and the kill of emu run")
	if late := stopped.Sub(deadline); late > 3*time.Second {
		t.Errorf("container stopped %s after its deadline, want within 3s", late)
	}
	s.checkWatcherCleanup(t)
	s.checkRecord(t, deadline)
}

// With emu run killed, a container whose floor Docker's free space falls below must be killed within seconds by
// the watcher, with no `emu reap`. emu run refuses a floor above the free space, so the floor sits 256 MiB under
// it and the session, once emu run is dead, writes 640 MiB: enough to cross it, nowhere near a real disk fill.
// Each block reaches the disk before the next (oflag=dsync). A killed container's exit flushes what the page cache
// still holds of the filesystem, so with buffered writes the time to its end would be the disk's speed (640 MiB at
// 150 MB/s: 4 s after the kill), not the watcher's (DECISIONS D-014).
func TestContainerFloorSurvivesKill(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	testinstance.QuietDisk(t)
	disk := dockerDisk(config.EnvOr("EMU_IMAGE", "emu:latest"))
	free, err := disk.Free()
	if err != nil {
		t.Fatalf("measuring Docker's disk (is the proxy up? emu up): %v", err)
	}
	if free < 8*sys.GiB {
		t.Fatalf("only %s free on Docker's disk; the test needs 8 GiB", free)
	}
	// A start needs sys.SessionHeadroom above the floor; the session allocates that much first, without writing it.
	floor := (free - sys.SessionHeadroom - 256*sys.MiB) / sys.MiB * sys.MiB // whole MiB, as --min-free spells it
	script := "fallocate -l " + strconv.FormatInt(int64(sys.SessionHeadroom), 10) + " headroom; while [ ! -e /tmp/go ]; do sleep 0.2; done; dd if=/dev/zero of=fill bs=1048576 count=640 oflag=dsync 2>/dev/null; sleep 600"
	s := startSurvivor(t, repo, "--timeout", "10m", "--min-free", floor.String(), "shell", "--", "bash", "-c", script)
	s.kill(t)
	time.Sleep(2 * time.Second)
	if !s.running() {
		t.Fatal("container stopped before the floor was crossed, after emu run was killed")
	}
	if out, err := exec.Command("docker", "exec", s.name, "touch", "/tmp/go").CombinedOutput(); err != nil {
		t.Fatalf("starting the write: %v\n%s", err, out)
	}
	// The clock starts when the disk crosses the floor, which only the watcher can then answer.
	var crossed time.Time
	for start := time.Now(); crossed.IsZero(); time.Sleep(100 * time.Millisecond) {
		f, err := disk.Free()
		switch {
		case err == nil && f < floor, !s.running():
			crossed = time.Now()
		case time.Since(start) > 60*time.Second:
			t.Fatalf("Docker's disk never fell below %s (free %s)", floor, f)
		}
	}
	stopped := s.waitStopped(t, 10*time.Second, "Docker's disk fell below --min-free")
	if took := stopped.Sub(crossed); took > 3*time.Second {
		t.Errorf("container killed %s after the disk crossed the floor, want within 3s", took)
	}
	s.checkWatcherCleanup(t)
}

// startRun starts `emu run args...` in dir in its own process group, logging to a file, and kills the group at
// cleanup. The container name ends in the emu PID, so the cleanup also removes any container left by a SIGKILL.
func startRun(t *testing.T, dir string, args ...string) (*exec.Cmd, string) {
	t.Helper()
	cmd := exec.Command(filepath.Join(binDir(t), "emu"), append([]string{"run"}, args...)...)
	cmd.Dir = dir
	logPath := filepath.Join(t.TempDir(), "emu.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cname := "emu-shell-.*-" + strconv.Itoa(cmd.Process.Pid) + "$"
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "name="+cname).Output(); len(out) > 0 {
			_ = exec.Command("docker", append([]string{"rm", "-f", "-v"}, strings.Fields(string(out))...)...).Run()
		}
	})
	return cmd, logPath
}

// httpGet fetches url with a 2 s limit and returns the body, or the error.
func httpGet(url string) (string, error) {
	out, err := exec.Command("curl", "-sS", "-m", "2", url).CombinedOutput()
	return string(out), err
}

// waitServed polls url until its body contains want, failing the test with the emu log after the deadline.
func waitServed(t *testing.T, url, want, logPath string) {
	t.Helper()
	var last string
	for start := time.Now(); time.Since(start) < 120*time.Second; time.Sleep(time.Second) {
		body, err := httpGet(url)
		if err == nil && strings.Contains(body, want) {
			return
		}
		last = body
		if err != nil {
			last += err.Error()
		}
	}
	log, _ := os.ReadFile(logPath)
	t.Fatalf("%s never served %q (last: %s)\n%s", url, want, last, log)
}

// bindErr is why addr:port cannot be listened on, nil when nothing holds it.
func bindErr(addr string, port int) error {
	l, err := net.Listen("tcp4", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return l.Close()
}

// With the containers' memory budget reached a session is refused naming the holder, and one with --wait runs once the
// holder ends. A SIGKILL of emu run frees nothing while the container runs.
func TestContainerMemoryBudgetRefusesAndQueues(t *testing.T) {
	needContainerRoute(t)
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b, err := memBudget(ctx, c.HostStateDir)
	if err != nil {
		t.Fatal(err)
	}
	var other *slotfile.Held
	for start := time.Now(); other == nil; time.Sleep(200 * time.Millisecond) { // an earlier test's watcher may still end
		var holders []string
		if other, _, holders, err = b.Take("web-4d5e6f session", b.Limit-1); err != nil || time.Since(start) > 90*time.Second {
			t.Fatalf("holding all but 1 of %d GiB beside %q: %v", b.Limit, holders, err)
		}
	}
	t.Cleanup(other.Release)
	repo := newRepo(t, "budget")
	r := run(t, repo, "run", "--mem", "2g", "--timeout", "2m", "shell", "--", "true")
	if r.rc == 0 || !strings.Contains(r.out, "container memory budget reached") || !strings.Contains(r.out, "web-4d5e6f session") {
		t.Fatalf("a session over the budget: rc %d\n%s", r.rc, r.out)
	}
	cmd, logPath := startRun(t, repo, "--wait", "--mem", "2g", "--timeout", "2m", "shell", "--", "bash", "-c", "echo RUNS; sleep 100")
	waitLog := func(want string) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 2*time.Minute; time.Sleep(200 * time.Millisecond) {
			if log, _ := os.ReadFile(logPath); strings.Contains(string(log), want) {
				return
			}
		}
		log, _ := os.ReadFile(logPath)
		t.Fatalf("the queued session never printed %q:\n%s", want, log)
	}
	waitLog("waiting until one ends")
	other.Release()
	waitLog("\nRUNS")
	if err := syscall.Kill(cmd.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if _, held, err := MemUse(ctx, c); err != nil || len(held) != 1 || !strings.Contains(held[0], " session, 2 GiB, pid ") {
		t.Errorf("after a SIGKILL of emu run the budget is held by %q, %v; want its session still", held, err)
	}
}

// A published port must answer on the session's own address through the relay, a concurrent publishing session must
// get the next address and a different server, and SIGKILL of emu run must free the binding at once. The sessions are
// small, so that both fit the memory budget beside one that an earlier test's watcher still ends.
func TestContainerPublish(t *testing.T) {
	needContainerRoute(t)
	const serve = "python3 -m http.server 8000 --bind 127.0.0.1 >/dev/null 2>&1 & "
	repoA := newRepo(t, "marker-a")
	a, logA := startRun(t, repoA, "--mem", "1g", "--timeout", "10m", "--publish", "8000", "shell", "--", "bash", "-c", serve+"wait")
	waitServed(t, "http://127.0.0.2:8000/", "marker-a", logA)

	// B probes A's address from inside its own session; the proxy denies it (403) and there is no direct route, so curl -f must fail.
	repoB := newRepo(t, "marker-b")
	probe := serve + `sleep 3; if curl -fsS -m 3 http://127.0.0.2:8000/ >/dev/null 2>&1; then echo REACHED-A > probe.txt; else echo ISOLATED > probe.txt; fi; wait`
	_, logB := startRun(t, repoB, "--mem", "1g", "--timeout", "10m", "--publish", "8000", "shell", "--", "bash", "-c", probe)
	waitServed(t, "http://127.0.0.3:8000/", "marker-b", logB)
	waitServed(t, "http://127.0.0.3:8000/probe.txt", "ISOLATED", logB)
	if body, err := httpGet("http://127.0.0.2:8000/"); err != nil || !strings.Contains(body, "marker-a") {
		t.Errorf("first session stopped serving 127.0.0.2 while a second published: %v %q", err, body)
	}

	if err := syscall.Kill(a.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = a.Wait()
	start := time.Now()
	for {
		_, err := httpGet("http://127.0.0.2:8000/")
		held := bindErr("127.0.0.2", 8000)
		if err != nil && held == nil {
			break
		}
		if time.Since(start) > time.Second {
			t.Fatalf("127.0.0.2:8000 still bound %s after SIGKILL of emu run (curl err %v, bind err %v)", time.Since(start), err, held)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
