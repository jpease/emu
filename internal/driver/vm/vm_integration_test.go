//go:build vm

// The VM driver against real VMs (docs/design-vm-driver.md, step 6 acceptance). Opt-in: they boot macOS clones of
// the newest golden, load the vm-pf anchor and need the proxy, so they run only with `-tags vm` on a host where
// `emu vm doctor` passes, with vm_dir, mem and cpus set in policy.toml and bin/emu-vm built (`just build`). Each
// session runs the `shell` tool, which needs no agent CLI.
//
//	GOCACHE=... go test -tags vm -count=1 -timeout 90m -v ./internal/driver/vm/ -run 'TestVM'
package vm

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/mcpstate"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// vmIT is the driver on this host, with emu-vm taken from the checkout's bin/.
type vmIT struct {
	t   *testing.T
	c   *config.Config
	d   *Driver
	mcp *mcprun.Plan // the MCP gateway plan run gives the session; nil for none
	// hosts are the repo hosts a test gives a repo's sessions of both profiles, by its root, as its [repo] table's
	// allow_llm would (D-182, D-188): the test leaves the owner's policy.toml alone.
	hosts map[string][]proxy.Host
}

func newVMIT(t *testing.T) *vmIT {
	t.Helper()
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	_, file, _, _ := runtime.Caller(0)
	c.ExeDir = filepath.Join(filepath.Dir(file), "..", "..", "..", "bin")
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

func (x *vmIT) git(dir string, args ...string) string {
	x.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...).CombinedOutput()
	if err != nil {
		x.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// shell is an emu run of the shell tool running cmd in the workspace, sized by policy.
func shell(net proxy.NetProfile, cmd string) *driver.RunOptions {
	return &driver.RunOptions{Tool: tool.ToolShell, Net: net, Timeout: sys.Timeout(30 * time.Minute), MinFree: sys.DefaultMinFree,
		Extra: []string{"/bin/sh", "-c", cmd}, Given: map[string]bool{}}
}

// run is emu run's workflow around the driver: the per-repo lock, Live, policy, Doctor, --fresh, Seed (with the
// policy's home_seed, which an Xcode app repo may need for helpers kept outside it), Run.
func (x *vmIT) run(root repo.Path, o *driver.RunOptions) (int, error) {
	ctx := context.Background()
	slug, err := repo.SlugOf(root)
	if err != nil {
		return 0, err
	}
	lock, err := workspace.LockWorkspace(x.c, slug)
	if err != nil {
		return 0, err
	}
	defer lock.Release()
	if err := policy.ApplyPolicy(x.c, o, root.String(), x.d.Defaults()); err != nil {
		return 0, err
	}
	if h, ok := x.hosts[root.String()]; ok {
		o.RepoAllowLLM = h
	}
	live, err := x.d.Live(ctx, slug)
	if err != nil {
		return 0, err
	}
	idle, err := workspace.ProveIdle(lock, live)
	if err != nil {
		return 0, err
	}
	if err := x.d.Doctor(ctx, root, o.MinFree); err != nil {
		return 0, err
	}
	if o.Fresh {
		if err := x.d.Destroy(ctx, idle, driver.ScopeClone); err != nil {
			return 0, err
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, err
	}
	seed, err := homeseed.Check(home, []string{x.c.ConfigDir, x.c.StateDir, x.c.TmpDir}, o.HomeSeed)
	if err != nil {
		return 0, err
	}
	if err := x.d.Seed(ctx, idle, driver.SeedSpec{Root: root, Slug: slug, Branch: o.Branch, HomeSeed: seed}); err != nil {
		return 0, err
	}
	return x.d.Run(ctx, idle, driver.Session{Opts: o, Slug: slug, MCP: x.mcp})
}

func (x *vmIT) mustRun(root repo.Path, o *driver.RunOptions) {
	x.t.Helper()
	if rc, err := x.run(root, o); err != nil || rc != 0 {
		x.t.Fatalf("session: rc %d, %v", rc, err)
	}
}

// importWork is emu import's workflow: the lock, Export into a temp dir, then the host half.
func (x *vmIT) importWork(root repo.Path) error {
	ctx := context.Background()
	slug, err := repo.SlugOf(root)
	if err != nil {
		return err
	}
	lock, err := workspace.LockWorkspace(x.c, slug)
	if err != nil {
		return err
	}
	defer lock.Release()
	live, err := x.d.Live(ctx, slug)
	if err != nil {
		return err
	}
	idle, err := workspace.ProveIdle(lock, live)
	if err != nil {
		return err
	}
	job := importer.ExportJob{Repo: root.String(), Slug: slug, Out: x.t.TempDir(), Limit: 10 * sys.GiB,
		Patterns: repo.BuildOf(context.Background(), root.String(), nil).Patterns()}
	if err := x.d.Export(ctx, idle, job); err != nil {
		return err
	}
	return importer.ImportBundle(root.String(), slug, job.Bundle(), importer.Acceptance{}, importer.Verification{})
}

// The session boots, passes the self-check for both profiles (it refuses otherwise), and runs as agent in the
// seeded clone without the provider keys file left behind.
func TestVMSessionStartAndSelfCheck(t *testing.T) {
	x := newVMIT(t)
	for _, net := range []proxy.NetProfile{proxy.NetLLM, proxy.NetDev} {
		root, _ := x.appleRepo("start-" + string(net))
		x.mustRun(root, shell(net, `set -e; test "$(id -un)" = agent; test "$PWD" = `+guestRepo+`; git log -1 --format=%s | grep -qx one; test ! -e `+guestEnv))
	}
}

func TestVMImportRoundTrip(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("roundtrip")
	x.mustRun(root, shell(proxy.NetLLM, `set -e; echo two > two.txt; git add two.txt; git -c user.name=agent -c user.email=a@x commit -qm two; echo dirty > wip.txt`))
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
	o := shell(proxy.NetLLM, "echo work > left.txt; sleep 600")
	o.Timeout = sys.Timeout(2 * time.Minute)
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
		all, _, _ := newClones(vmDir).list()
		for _, c := range all[slug] {
			if held, _ := lockHeld(c); held {
				clone = c
			}
		}
	}
	time.Sleep(60 * time.Second) // the tool runs and writes left.txt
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
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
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
		for s := range slotCount {
			f, ok, err := tryLock(slotPath(stateDir, s))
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
		if ips := leasesFor(parseLeases(string(text)), slotMAC(n)); len(ips) > 0 {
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
	before := leasesFor(parseLeases(string(text)), slotMAC(0))
	b, _ := x.appleRepo("spoofer")
	cmd := `ip=$(/sbin/ifconfig | /usr/bin/awk '/inet 192\.168\.64\./ {print $2; exit}'); [ -n "$ip" ] || exit 4; ` +
		`/usr/bin/perl -MSocket -MIO::Socket::INET -e '` + leaseSpoofPerl + `' ` + slotMAC(0) + ` "$ip" || exit $?; sleep 5`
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
	after, theirs := leasesFor(leases, slotMAC(0)), leasesFor(leases, slotMAC(1))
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

// mcpITTools is the fake MCP server's tools/list result: one read tool and one write tool.
const mcpITTools = `[{"name":"get_item","description":"Read an item.","inputSchema":{"type":"object","properties":{"id":{"type":"string"}}}},` +
	`{"name":"create_item","description":"Create an item.","inputSchema":{"type":"object","properties":{"title":{"type":"string"}}}}]`

// mcpITScript runs in the guest: a read call through the gateway's tunnel (the guest's 127.0.0.1:3130) must return
// the fake server's result, a write call the queued result, and a server the plan does not serve a 404. The guest's
// HTTP proxy variables are bypassed: the tunnel is on its loopback.
const mcpITScript = `
call() {
  curl -sS --noproxy '*' -m 20 -X POST "http://` + guestMCP + `/$1/mcp" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-11-25' -d "$2"
}
out=$(call fake '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_item","arguments":{"id":"7"}}}')
case $out in *fake-read-result*) ;; *) echo "READ: $out"; exit 11;; esac
out=$(call fake '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_item","arguments":{"title":"t"}}}')
case $out in *"NOT RUN"*) ;; *) echo "WRITE: $out"; exit 12;; esac
code=$(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' -m 20 -X POST "http://` + guestMCP + `/other/mcp" -d '{}')
test "$code" = 404 || { echo "UNLISTED: $code"; exit 13; }
`

// mcpITRequest is what the fake server saw of one request: the method, the tool and the SHA-256 of the
// Authorization header, so the token never sits in a record.
type mcpITRequest struct{ method, tool, auth string }

// mcpITServer is the fake MCP server the plan names as https://localhost/mcp: the gateway the test builds trusts only
// its certificate and dials the server's real address (internal/mcpgw/transport_integration.go).
type mcpITServer struct {
	mu   sync.Mutex
	reqs []mcpITRequest
}

func (s *mcpITServer) requests() []mcpITRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

func (s *mcpITServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	s.mu.Lock()
	s.reqs = append(s.reqs, mcpITRequest{msg.Method, msg.Params.Name, hex.EncodeToString(sum[:])})
	s.mu.Unlock()
	if len(msg.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result := `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}`
	switch msg.Method {
	case "tools/list":
		result = `{"tools":` + mcpITTools + `}`
	case "tools/call":
		result = `{"content":[{"type":"text","text":"fake-read-result"}]}`
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, msg.ID, result)
}

// startMCPITServer serves s on an ephemeral loopback port with a fresh self-signed certificate for localhost and
// returns the certificate's PEM and the listener's host:port.
func startMCPITServer(t *testing.T, s *mcpITServer) ([]byte, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("the fake MCP server cannot listen: %v", err)
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), ln.Addr().String()
}

// useMCPITGateway builds the gateway with the integration tag, trusting certPEM only, dialing addr for every server
// and carrying this test binary's assets digest (checkHelper compares it), into a scratch directory that becomes the
// driver's ExeDir: it holds a link to bin/emu-vm and the test gateway, so bin/emu-mcpgw stays the production one.
func (x *vmIT) useMCPITGateway(certPEM []byte, addr string) {
	t := x.t
	t.Helper()
	digest, err := x.d.assets()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ldflags := "-s -w -X github.com/jpease/emu/internal/mcpgw.testCA=" + base64.StdEncoding.EncodeToString(certPEM) +
		" -X github.com/jpease/emu/internal/mcpgw.testDial=" + addr + " -X main.assets=" + digest
	build := exec.Command("go", "build", "-tags", "integration", "-ldflags", ldflags, "-o", filepath.Join(dir, "emu-mcpgw"), "./cmd/emu-mcpgw")
	build.Dir = filepath.Join(x.c.ExeDir, "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test gateway: %v\n%s", err, out)
	}
	if err := os.Symlink(filepath.Join(x.c.ExeDir, "emu-vm"), filepath.Join(dir, "emu-vm")); err != nil {
		t.Fatal(err)
	}
	x.c.ExeDir = dir
}

// mcpITPlan is the plan emu run makes for the fake server "fake" (get_item read, create_item write, both approved)
// with a valid login holding token. Its state, the queue and audit log the gateway's events land in, is scratch.
func mcpITPlan(t *testing.T, slug repo.Slug, token string) (*mcprun.Plan, string) {
	t.Helper()
	state := t.TempDir()
	url := "https://localhost/mcp"
	st := mcpauth.PlainStore{Path: filepath.Join(t.TempDir(), "tokens.env")}
	if err := mcpauth.Save(st, "fake", mcpauth.Record{URL: url, AccessToken: token, Issued: time.Now()}); err != nil {
		t.Fatal(err)
	}
	v, err := mcpgw.Decode([]byte(`{"tools":` + mcpITTools + `}`))
	if err != nil {
		t.Fatal(err)
	}
	list, _ := v.(*mcpgw.Object).Get("tools")
	tools, _ := list.([]any)
	approved := map[string]mcpgw.Approval{}
	for _, tl := range tools {
		clean, err := mcpgw.CleanTool(tl.(*mcpgw.Object))
		if err != nil {
			t.Fatal(err)
		}
		name, _ := clean.Get("name")
		approved[name.(string)] = mcpgw.Approval{Hash: mcpgw.DefinitionHash(clean), Props: mcpgw.SchemaProps(clean)}
	}
	if err := mcpstate.SaveApprovals(state, "fake", approved); err != nil {
		t.Fatal(err)
	}
	rf := &mcpauth.Refresher{Store: st, StateDir: state, Now: time.Now}
	s := mcprun.Server{Gateway: mcpgw.Server{Name: "fake", URL: url, Read: []string{"get_item"}, Write: []string{"create_item"}},
		Auth: mcpauth.Server{Name: "fake", URL: url}}
	p, err := mcprun.Prepare(context.Background(), state, slug, []mcprun.Server{s}, false, false, rf, func(msg string) { t.Log(msg) })
	if err != nil || p == nil {
		t.Fatalf("plan %v, err %v", p, err)
	}
	return p, state
}

// One gateway tool call end to end through a VM session (#231): the host gateway starts before the VM, the guest's
// 127.0.0.1:3130 reaches it through the tunnel, a read call returns the fake server's result with the owner's token
// added, a write call is queued in the repo's queue and never reaches the server, and a server the plan does not
// serve gets 404. The token is in nothing the gateway left on the host (queue, audit log). The fake server listens on
// an ephemeral port of the host, which the test gateway is linked to dial (mcpgw.testDial), and the gateway build
// needs the Go toolchain.
func TestVMMCPGatewaySession(t *testing.T) {
	x := newVMIT(t)
	fake := &mcpITServer{}
	certPEM, addr := startMCPITServer(t, fake)
	x.useMCPITGateway(certPEM, addr)
	root, slug := x.appleRepo("mcp")
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	token := "mcptest" + hex.EncodeToString(b)
	var state string
	x.mcp, state = mcpITPlan(t, slug, token)
	// --net llm: emu starts no MCP gateway for a dev session unless policy sets mcp_dev.
	x.mustRun(root, shell(proxy.NetLLM, mcpITScript))

	wantAuth := sha256.Sum256([]byte("Bearer " + token))
	var reads int
	for _, r := range fake.requests() {
		switch r.tool {
		case "create_item":
			t.Error("the write call reached the fake server")
		case "get_item":
			reads++
			if r.auth != hex.EncodeToString(wantAuth[:]) {
				t.Error("the read call reached the fake server without the token")
			}
		}
	}
	if reads == 0 {
		t.Error("no read call reached the fake server")
	}
	queued, err := mcpstate.ListQueued(mcpstate.QueueDir(state, slug))
	if err != nil || len(queued) != 1 || queued[0].Tool != "create_item" || queued[0].Status != "queued" {
		t.Errorf("queue = %+v, %v; want the one create_item call", queued, err)
	}
	for _, dir := range []string{mcpstate.QueueDir(state, slug), mcpstate.AuditDir(state, slug)} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), token) {
					t.Errorf("%s holds the token", p)
				}
			}
			return nil
		})
	}
}
