//go:build vm

// The VM driver against real VMs (docs/design/vm-driver.md, step 6 acceptance). Opt-in: they boot macOS clones of
// the newest golden, load the vm-pf anchor and need the proxy, so they run only with `-tags vm` on a host where
// `emu vm doctor` passes and bin/emu-vm is built (`just build`). Each session runs the `shell` tool, which needs no
// agent CLI.
//
// They run as the emu instance "it" (testinstance.Settings; EMU_IT_INSTANCE with its own EMU_PORT_BASE and
// EMU_NET_POOL_* names another), as the Linux suite does (linux_integration_test.go), never as the owner's default
// instance: the macOS route leaves through the proxy VM (D-511), whose supervisor runs in the test process, and the
// default instance's own sessions and its `emu down`, `emu reload` and `emu vm proxy stop` must not meet it. They
// skip unless the instance's vm_dir holds a macOS golden. The instance's config directory (EMU_CONFIG, default
// ~/.config/emu-it) needs:
//
//   - policy.toml: vm_dir and cpus, as for the Linux suite. A macOS guest boots with 4 GiB at least, and the Linux
//     suite's policy has mem = "2g" for its own VMs: when the policy's mem cannot size a macOS VM, this suite runs
//     with a copy of the config directory whose policy has mem = "4g" (macConfig), so the one directory serves both.
//   - vm/: the keys the golden's guest trusts (below) beside vm/linux, the Linux golden's keys.
//   - in vm_dir, the instance's Linux golden (`emu vm golden linux` as the instance, as for the Linux suite) for the
//     proxy VM, which every macOS session leaves through.
//
// No emu command puts a macOS golden into another instance. `emu vm golden create` and `emu vm golden provision` as
// the instance make one from the IPSW (60 GiB); a golden made by the default
// instance serves too, as an APFS clone of its bundle, its sidecar files and the keys it trusts. What a golden is
// bound to is the keys of the config directory that made it: the admin and agent public keys in the guest's
// authorized_keys, the base's host key (the config directory's vm/known_hosts pins it, until a session's boot
// replaces it) and the admin's account name (vm/admin-user). Nothing in it names an instance, a path or a port: the
// guest's proxy is the session's own tunnel to 127.0.0.1:3128. So, with DIR the default instance's vm_dir, VM_DIR the
// test instance's (on the same APFS volume, or the copy is of the whole disk image), CONF the default instance's
// config directory and IT_CONF the test instance's, and NAME the newest golden-DATE-DIGEST.bundle:
//
//	cp -c -R DIR/NAME DIR/NAME.macos DIR/NAME.session-host-key DIR/NAME.trees VM_DIR/
//	mkdir -p -m 700 IT_CONF/vm
//	cp -c CONF/vm/{admin_ed25519,admin_ed25519.pub,agent_ed25519,agent_ed25519.pub,known_hosts,admin-user,guest-macos} IT_CONF/vm/
//
// A session refuses a golden without its .session-host-key sidecar; .macos and .trees only feed `emu vm doctor` and
// the next provision's report. The clone shares the default's blocks until a guest writes to them, as every session's
// clone of it does.
//
// A test boots one macOS VM, or two (TestVMThirdSessionRefusedAndQueued, TestVMRepoHostsPerSlot,
// TestVMGuestToGuestBlocked, TestVMLeaseSpoofRecorded: both slots), each with the proxy VM beside it.
//
//	go test -tags vm -count=1 -timeout 90m -v ./internal/driver/vm/ -run 'TestVM'
package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// macTestMem is the mem the macOS suite gives its VMs when the instance's policy cannot size one: the least a macOS
// guest boots with (minMemGB).
const macTestMem = "4g"

// macConfig is the config directory the macOS suite runs with when the instance's own policy cannot size a macOS VM
// (the Linux suite's has mem = "2g"): a copy of it with mem = macTestMem, made once for the test binary under the
// instance's temporary directory and made again by the next run. It lasts as long as the process, as the proxy VM's
// supervisor in it does; a test's own temporary directory would be gone before the supervisor is.
var macConfig struct {
	once sync.Once
	dir  string
	err  error
}

// macConfigFor is macConfig's directory for the instance of c.
func macConfigFor(c *config.Config) (string, error) {
	macConfig.once.Do(func() {
		dir := filepath.Join(c.TmpDir, "it-macos-config")
		if macConfig.err = os.RemoveAll(dir); macConfig.err != nil {
			return
		}
		if macConfig.err = os.MkdirAll(dir, 0o700); macConfig.err != nil {
			return
		}
		macConfig.dir, macConfig.err = dir, configWith(c.ConfigDir, dir, map[string]string{"mem": macTestMem})
	})
	return macConfig.dir, macConfig.err
}

// newVMIT is the macOS VM driver of the instance "it" on this host, with emu-vm taken from the checkout's bin/. It
// skips unless the instance's vm_dir holds a macOS golden. When the instance's policy cannot size a macOS VM, it and
// every emu process it starts run with macConfig's directory instead (EMU_CONFIG), so one config directory serves
// this suite and the Linux one (#164); it fails before starting the proxy VM when that does not size one either.
func newVMIT(t *testing.T) *vmIT {
	t.Helper()
	c, p := enterTestInstance(t)
	gs, err := images{dir: p.VMDir}.goldens()
	if newest(gs) == "" {
		t.Skipf("no macOS golden in vm_dir %q (%v): make one as the instance %q, or clone the default instance's with its keys (the header of vm_integration_test.go)", p.VMDir, err, testinstance.Name)
	}
	if _, err := vmSizeFor(c, driver.RunOptions{}, ""); err != nil {
		own := filepath.Join(c.ConfigDir, policy.PolicyFile)
		dir, derr := macConfigFor(c)
		if derr != nil {
			t.Fatalf("the instance %q's policy %s cannot size a macOS VM (%v), and its copy with mem = %q could not be made: %v", testinstance.Name, own, err, macTestMem, derr)
		}
		t.Setenv("EMU_CONFIG", dir)
		c.ConfigDir = dir
		if _, err := vmSizeFor(c, driver.RunOptions{}, ""); err != nil {
			t.Fatalf("the instance %q's policy %s cannot size a macOS VM even with mem = %q: %v", testinstance.Name, own, macTestMem, err)
		}
	}
	d := New(c)
	if err := d.Doctor(context.Background(), repo.Path{}, sys.DefaultMinFree); err != nil {
		t.Fatalf("the host cannot run VM sessions: %v", err)
	}
	return &vmIT{t: t, c: c, d: d}
}

// appleRepo is a committed Apple-platform repo, deleted with its workspace at the end of the test.
func (x *vmIT) appleRepo(name string) (repo.Path, repo.Slug) {
	t := x.t
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Package.swift"), []byte("// swift-tools-version:5.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x.git(dir, "init", "-q", "-b", "main")
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "one")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		lock, err := workspace.LockWorkspace(x.c, slug)
		if err != nil {
			return
		}
		defer lock.Release()
		_ = x.d.Destroy(context.Background(), workspace.Idle{Slug: slug}, driver.ScopeAll)
	})
	return root, slug
}

// The session boots, passes the self-check for both profiles (it refuses otherwise), and runs as agent in the
// seeded clone without the provider keys file left behind.
func TestVMSessionStartAndSelfCheck(t *testing.T) {
	x := newVMIT(t)
	for _, net := range []proxy.NetProfile{proxy.NetLLM, proxy.NetDev} {
		root, _ := x.appleRepo("start-" + string(net))
		x.mustRun(root, shell(net, `set -e; test "$(id -un)" = agent; test "$PWD" = `+macLayout.repo+`; git log -1 --format=%s | grep -qx one; test ! -e `+macLayout.env))
	}
}

func TestVMImportRoundTrip(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("roundtrip")
	x.mustRun(root, shell(proxy.NetLLM, `set -e; echo two > two.txt; git add two.txt; git -c user.name=agent -c user.email=a@x commit -qm two; echo dirty > wip.txt
`+writeTranscripts))
	x.checkTranscripts(slug, 1)
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	if got := x.git(root.String(), "log", "-1", "--format=%s", "refs/agent/"+slug.String()+"/main"); got != "two" {
		t.Errorf("imported main: %q", got)
	}
	x.git(root.String(), "rev-parse", "--verify", "refs/agent/"+slug.String()+"/"+workspace.WipBranch)
}

// #103 option A in a VM: agents work in linked worktrees under the workspace. A committed wt/* branch and a dirty
// worktree's work (on emu-wip-worktree/<id>, build output left out) reach the host through export and import.
func TestVMWorktreeExport(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("worktrees")
	x.mustRun(root, shell(proxy.NetLLM, `set -e; c="git -c user.name=agent -c user.email=a@x"
git worktree add -q -b wt/a .worktrees/a; git worktree add -q -b wt/b .worktrees/b
(cd .worktrees/a && echo a > a.txt && git add a.txt && $c commit -qm wt-a)
echo new > .worktrees/b/new.txt; mkdir .worktrees/b/.build; echo out > .worktrees/b/.build/out`))
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	ref := "refs/agent/" + slug.String() + "/"
	if got := x.git(root.String(), "log", "-1", "--format=%s", ref+"wt/a"); got != "wt-a" {
		t.Errorf("imported wt/a: %q", got)
	}
	if got := x.git(root.String(), "ls-tree", "-r", "--name-only", ref+wsscript.WorktreeBranchPrefix+"b"); got != "Package.swift\nnew.txt" {
		t.Errorf("worktree b's WIP tree: %q; want Package.swift and new.txt, without .build", got)
	}
}

func TestVMDetachedHead(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("detached")
	x.git(root.String(), "checkout", "-q", "--detach")
	x.mustRun(root, shell(proxy.NetLLM, `set -e; test -z "$(git symbolic-ref -q HEAD)"; git -c user.name=agent -c user.email=a@x commit -q --allow-empty -m det`))
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	if got := x.git(root.String(), "log", "-1", "--format=%s", "refs/agent/"+slug.String()+"/emu-detached-head"); got != "det" {
		t.Errorf("imported detached head: %q", got)
	}
}

// --fresh drops the clone and keeps HOME.
func TestVMFresh(t *testing.T) {
	x := newVMIT(t)
	root, _ := x.appleRepo("fresh")
	x.mustRun(root, shell(proxy.NetLLM, `set -e; echo x > untracked.txt; echo kept > "$HOME/marker"`))
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	o := shell(proxy.NetLLM, `set -e; test ! -e untracked.txt; test "$(cat "$HOME/marker")" = kept`)
	o.Fresh, o.Force = true, true
	x.mustRun(root, o)
}

// emu sync between sessions is queued, then fetched into refs/host/ before the next session's tool starts.
func TestVMSyncQueuedAndApplied(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("sync")
	x.mustRun(root, shell(proxy.NetLLM, "true"))
	x.git(root.String(), "commit", "-q", "--allow-empty", "-m", "host two")
	src, err := repo.ResolveSeedSource(context.Background(), root.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := workspace.LockWorkspace(x.c, slug)
	if err != nil {
		t.Fatal(err)
	}
	err = x.d.Sync(context.Background(), workspace.Idle{Slug: slug}, root, src, "")
	lock.Release()
	if err != nil {
		t.Fatal(err)
	}
	head := x.git(root.String(), "rev-parse", "HEAD")
	x.mustRun(root, shell(proxy.NetLLM, `test "$(git rev-parse refs/host/main)" = `+head))
}

// TestVMChildSession is the emu run that TestVMDeadlineAfterKill SIGKILLs; it runs only as that child.
func TestVMChildSession(t *testing.T) {
	dir := os.Getenv("EMU_VM_IT_CHILD")
	if dir == "" {
		t.Skip("child of TestVMDeadlineAfterKill only")
	}
	x := newVMIT(t)
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if h := os.Getenv("EMU_VM_IT_CHILD_HOST"); h != "" {
		x.hosts = map[string][]proxy.Host{root.String(): {proxy.Host(h)}}
	}
	o := shell(proxy.NetLLM, "echo work > left.txt; "+writeTranscripts+"sleep 600")
	o.Timeout = sys.Timeout(8 * time.Minute) // past killedSession's waits
	_, _ = x.run(root, o)
}

// killedSession runs a session in a child process and SIGKILLs it once its VM runs: emu-vm stops the VM (parent
// death) and the clone stays unexported. With host, the session's repo has that host of its own (D-188).
func (x *vmIT) killedSession(root repo.Path, slug repo.Slug, host ...proxy.Host) string {
	t := x.t
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestVMChildSession$", "-test.v")
	cmd.Env = append(os.Environ(), "EMU_VM_IT_CHILD="+root.String())
	if len(host) > 0 {
		cmd.Env = append(cmd.Env, "EMU_VM_IT_CHILD_HOST="+string(host[0]))
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	var clone string
	for deadline := time.Now().Add(5 * time.Minute); clone == ""; {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the child's VM never ran")
		}
		time.Sleep(5 * time.Second)
		all, _, _ := macOS.clones(vmDir).list()
		for _, c := range all[slug] {
			if held, _ := lockHeld(c); held {
				clone = c
			}
		}
	}
	// A clone killed before its workspace is in the guest holds nothing to recover, and is deleted.
	for deadline := time.Now().Add(4 * time.Minute); ; time.Sleep(time.Second) {
		if m, _ := x.d.ws(slug).readMeta(); m.Started == filepath.Base(clone) {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the child's workspace never reached the guest")
		}
	}
	time.Sleep(45 * time.Second) // the self-check, then the tool writes left.txt
	_ = cmd.Process.Signal(syscall.SIGKILL)
	_ = cmd.Wait()
	start := time.Now()
	for {
		held, err := lockHeld(clone)
		if err != nil {
			t.Fatal(err)
		}
		if !held {
			break
		}
		if time.Since(start) > 2*time.Minute {
			t.Fatalf("%s still running %s after emu run was killed", clone, time.Since(start))
		}
		time.Sleep(time.Second)
	}
	t.Logf("emu-vm stopped %s %s after emu run's SIGKILL", clone, time.Since(start))
	return clone
}

// After SIGKILL of emu run its VM stops (parent death) well before the session's deadline, the clone is kept, and
// emu-vm's own --deadline was never needed.
func TestVMDeadlineAfterKill(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("killed")
	clone := x.killedSession(root, slug)
	runs, err := x.d.Status(context.Background(), []driver.StatusJob{{Slug: slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported {
		t.Errorf("status %+v, %v; want the unexported clone", runs, err)
	}
	if !exists(clone) {
		t.Error("the killed session's clone is gone")
	}
}

// emu import boots the leftover clone, exports it, and deletes it.
func TestVMLeftoverCloneRecoveredByImport(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("leftover")
	clone := x.killedSession(root, slug)
	x.checkTranscripts(slug, 0)
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	x.checkTranscripts(slug, 1)
	if exists(clone) {
		t.Error("recovered clone not deleted")
	}
	if got := x.git(root.String(), "show", "refs/agent/"+slug.String()+"/"+workspace.WipBranch+":left.txt"); got != "work" {
		t.Errorf("recovered work: %q", got)
	}
}

// Writing past --min-free on vm_dir's volume stops the session without an export and keeps the clone.
func TestVMDiskFloor(t *testing.T) {
	x := newVMIT(t)
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	// Doctor holds --min-free on the state directory's volume too: keep this test's state on vm_dir's volume, so a
	// floor just below vm_dir's free space fits both where the state directory is on another disk (the owner's Mac).
	state, err := os.MkdirTemp(vmDir, "floor-state-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	// The proxy VM's state is the state directory's too: the supervisor this process runs for the instance's own (the
	// doctor in newVMIT started it) stops first, and the session starts one for this state; it stops again at the end,
	// so the next test starts the instance's own once more. Both share the bundle in vm_dir.
	stopSupervisor(t)
	releaseUse()
	t.Cleanup(func() {
		stopSupervisor(t)
		releaseUse()
	})
	x.c.StateDir = state
	root, slug := x.appleRepo("floor")
	free, err := sys.VolumeFree(vmDir)
	if err != nil {
		t.Fatal(err)
	}
	o := shell(proxy.NetLLM, "dd if=/dev/zero of=big bs=1048576 count=8192; sync; sleep 60")
	o.MinFree = free - 4*sys.GiB
	rc, err := x.run(root, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("session at the floor exited %d", rc)
	sc, err := x.d.clonesFor(slug)
	if err != nil || len(sc.leftover) != 1 {
		t.Errorf("clones %+v, %v; want the clone kept", sc, err)
	}
}

// A third session is refused with both holders named; with --wait it queues until one ends.
func TestVMThirdSessionRefusedAndQueued(t *testing.T) {
	x := newVMIT(t)
	var wg sync.WaitGroup
	for i := range 2 {
		root, _ := x.appleRepo(fmt.Sprintf("holder%d", i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			x.mustRun(root, shell(proxy.NetLLM, fmt.Sprintf("sleep %d", 90+60*i)))
		}()
	}
	waitSlots(t, x.c.HostStateDir, 2)
	root, _ := x.appleRepo("third")
	_, err := x.run(root, shell(proxy.NetLLM, "true"))
	if err == nil || !strings.Contains(err.Error(), "holder0") || !strings.Contains(err.Error(), "holder1") || !strings.Contains(err.Error(), "--wait") {
		t.Errorf("third session: %v", err)
	}
	queued := shell(proxy.NetLLM, "true")
	queued.Wait = true
	start := time.Now()
	x.mustRun(root, queued)
	t.Logf("queued session ran after %s", time.Since(start))
	wg.Wait()
}

// repoHostCheck is a guest command that CONNECTs to each host of want through the guest's proxy port, every 15 s for
// rounds rounds, and exits 9 at the first answer that is not the status want gives it (200 reached, 403 refused).
func repoHostCheck(want map[proxy.Host]int, rounds int) string {
	var checks []string
	for h, code := range want {
		checks = append(checks, fmt.Sprintf(`c=$(/usr/bin/curl -q -sS -m 20 -o /dev/null -w '%%{http_connect}' -x http://%s https://%s/ 2>/dev/null); echo "CONNECT %s got $c, want %d" >&2; [ "$c" = %d ] || exit 9`, guestPort, h, h, code, code))
	}
	return fmt.Sprintf("for i in $(seq %d); do %s; sleep 15; done", rounds, strings.Join(checks, "; "))
}

// D-188: a repo's own hosts on the macOS VM route. Two sessions of different repos, each with a host of its own, run at
// once in the two VM slots, and each reaches its own repo's host and not the other's, several times while both run.
// Then a session whose repo has a host is killed; the next session in its slot, of a repo without hosts, does not
// reach it, and its start drops the killed session's lease. The hosts are on no shipped list; the owner's policy must
// not allow them globally.
func TestVMRepoHostsPerSlot(t *testing.T) {
	x := newVMIT(t)
	p, err := policy.LoadPolicy(x.c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	var free []proxy.Host
	for _, h := range []proxy.Host{"api.osv.dev", "repo.maven.apache.org", "www.iana.org", "example.org", "www.wikipedia.org"} {
		if !slices.Contains(p.AllowDev, h) && !slices.Contains(p.AllowLLM, h) {
			free = append(free, h)
		}
	}
	if len(free) < 2 {
		t.Skipf("policy.toml allows all but %d of the test's hosts to every session; it needs two off the global lists", len(free))
	}
	hostA, hostB := free[0], free[1]
	a, _ := x.appleRepo("hosts-a")
	b, _ := x.appleRepo("hosts-b")
	x.hosts = map[string][]proxy.Host{a.String(): {hostA}, b.String(): {hostB}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		x.mustRun(a, shell(proxy.NetDev, repoHostCheck(map[proxy.Host]int{hostA: 200, hostB: 403}, 8)))
	}()
	waitSlots(t, x.c.HostStateDir, 1)
	x.mustRun(b, shell(proxy.NetDev, repoHostCheck(map[proxy.Host]int{hostB: 200, hostA: 403}, 4)))
	wg.Wait()

	k, kSlug := x.appleRepo("hosts-killed")
	x.killedSession(k, kSlug, hostA)
	lease := filepath.Join(proxy.ProxyDir(x.c), "sessions", "vm-slot-0.lease")
	if !exists(lease) {
		t.Fatalf("the killed session left no lease at %s; the next session proves nothing", lease)
	}
	n, _ := x.appleRepo("hosts-next")
	x.mustRun(n, shell(proxy.NetLLM, repoHostCheck(map[proxy.Host]int{hostA: 403}, 1)))
	if exists(lease) {
		t.Error("the killed session's lease outlived the slot's next session")
	}
}

// waitSlots waits until n slots are taken.
func waitSlots(t *testing.T, stateDir string, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		taken := 0
		for s := range macSlots.count {
			f, ok, err := tryLock(macSlots.path(stateDir, s))
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				_ = f.Close()
			} else {
				taken++
			}
		}
		if taken >= n {
			return
		}
	}
	t.Fatalf("%d slots never taken", n)
}

// Design 5.7: one session's guest must not reach a listener in the other's; the guest's own pf filter (provision.sh
// guest-pf, owner decision 9a) drops inbound from any address but the host. The listener session fails unless its own
// loopback reaches the listener, so "blocked" means the network. The listener keeps the session's stderr open, and the
// session still ends after its sleep: the tool script kills what the tool left running. Needs a golden made by a
// provision.sh that has guest-pf.
func TestVMGuestToGuestBlocked(t *testing.T) {
	x := newVMIT(t)
	a, _ := x.appleRepo("listener")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		x.mustRun(a, shell(proxy.NetLLM, "(/usr/bin/nc -lk 0.0.0.0 7777 >/dev/null &); sleep 1; /usr/bin/nc -z -G 3 127.0.0.1 7777 || exit 9; sleep 120"))
	}()
	waitSlots(t, x.c.HostStateDir, 1)
	ip := slotLease(t, 0)
	time.Sleep(30 * time.Second) // the listener's tool is running
	b, _ := x.appleRepo("prober")
	rc, err := x.run(b, shell(proxy.NetLLM, "/usr/bin/nc -z -G 3 "+ip+" 7777"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("design 5.7 guest to guest: %s:7777 from the other guest, nc exit %d", ip, rc)
	if rc == 0 {
		t.Errorf("guest to guest: %s:7777 is REACHABLE from the other guest; the guest's pf filter is missing or not loaded (emu vm doctor)", ip)
	}
	wg.Wait()
}

// slotLease waits up to 3 minutes for a lease naming slot n's MAC and returns the newest one's address.
func slotLease(t *testing.T, n int) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		text, _ := os.ReadFile(leasesFile)
		if ips := leasesFor(parseLeases(string(text)), macSlots.mac(n)); len(ips) > 0 {
			return ips[0]
		}
	}
	t.Fatalf("no lease for slot %d's guest", n)
	return ""
}

// leaseSpoofPerl sends, from UDP port 68 as whoever runs it, two DHCPREQUESTs for the address ARGV[1] under the
// client identity ARGV[0] (as the BOOTP chaddr and as option 61): a renewal (ciaddr set) and an INIT-REBOOT request
// (option 50), each to the host and to the broadcast address, the destinations vm-pf passes. It exits 3 when port 68
// cannot be bound. No single quotes: the shell passes it in them.
const leaseSpoofPerl = `my ($mac, $ip) = @ARGV;
my $hw = pack("C6", map { hex } split(/:/, $mac));
my $ci = pack("C4", split(/\./, $ip));
my $s = IO::Socket::INET->new(Proto => "udp", LocalPort => 68, ReuseAddr => 1, ReusePort => 1, Broadcast => 1)
  or do { print STDERR "bind udp 68: $!\n"; exit 3 };
for my $v ([$ci, ""], ["\0\0\0\0", pack("CC", 50, 4) . $ci]) {
  my $p = pack("CCCCNnn", 1, 1, 6, 0, int(rand(4294967295)), 0, 0x8000) . $v->[0] . ("\0" x 12) . $hw . ("\0" x 202)
    . pack("C4", 99, 130, 83, 99) . pack("C3", 53, 1, 3) . pack("C3", 61, 7, 1) . $hw . $v->[1] . pack("C", 255);
  for my $to ("192.168.64.1", "255.255.255.255") {
    defined(send($s, $p, 0, sockaddr_in(67, inet_aton($to)))) or print STDERR "send to $to: $!\n";
  }
}
print "sent\n";`

// Design 5.4 (#187): whether vmnet's bootpd records a lease under another slot's MAC for an address an unprivileged
// guest process asks for. Recorded, not asserted: waitSSH accepts an address only when the host's neighbour table
// maps it to the slot's own NIC, whatever the answer. Session A holds slot 0; session B, in slot 1, runs the probe as
// `agent` naming slot 0's MAC. "ACCEPTED" means a slot-0 lease now names B's address. Such a lease stays in the
// leases file until it expires; slot 0's later sessions skip it by the neighbour check.
func TestVMLeaseSpoofRecorded(t *testing.T) {
	x := newVMIT(t)
	a, _ := x.appleRepo("leaseholder")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		x.mustRun(a, shell(proxy.NetLLM, "sleep 150"))
	}()
	waitSlots(t, x.c.HostStateDir, 1)
	slotLease(t, 0)
	text, _ := os.ReadFile(leasesFile)
	before := leasesFor(parseLeases(string(text)), macSlots.mac(0))
	b, _ := x.appleRepo("spoofer")
	cmd := `ip=$(/sbin/ifconfig | /usr/bin/awk '/inet 192\.168\.64\./ {print $2; exit}'); [ -n "$ip" ] || exit 4; ` +
		`/usr/bin/perl -MSocket -MIO::Socket::INET -e '` + leaseSpoofPerl + `' ` + macSlots.mac(0) + ` "$ip" || exit $?; sleep 5`
	rc, err := x.run(b, shell(proxy.NetLLM, cmd))
	if err != nil {
		t.Fatal(err)
	}
	version, _ := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	build, _ := exec.Command("/usr/bin/sw_vers", "-buildVersion").Output()
	host := strings.TrimSpace(string(version)) + " (" + strings.TrimSpace(string(build)) + ")"
	switch rc {
	case 0:
	case 3:
		t.Logf("design 5.4 lease spoof on host macOS %s: agent cannot bind UDP 68 in the guest; inconclusive", host)
		wg.Wait()
		return
	default:
		t.Fatalf("the probe exited %d", rc)
	}
	text, _ = os.ReadFile(leasesFile)
	leases := parseLeases(string(text))
	after, theirs := leasesFor(leases, macSlots.mac(0)), leasesFor(leases, macSlots.mac(1))
	verdict := "refused"
	for _, ip := range after {
		if slices.Contains(theirs, ip) {
			verdict = "ACCEPTED"
		}
	}
	t.Logf("design 5.4 lease spoof on host macOS %s: bootpd %s a lease for slot 1's address %q under slot 0's MAC "+
		"(slot 0 leases before %q, after %q)", host, verdict, theirs, before, after)
	wg.Wait()
}
