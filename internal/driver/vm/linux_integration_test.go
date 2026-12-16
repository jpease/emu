//go:build integration || vm

// The Linux VM route (D-400) against real VMs. They run as the emu instance "it" (testinstance.Settings), whose
// config directory (EMU_CONFIG, default ~/.config/emu-it) must turn the route switch on and name a vm_dir holding a
// Linux golden:
//
//	vm_dir = "/path/to/an/apfs/dir"   # 0700, yours
//	linux_route = "vm"
//	mem = "2g"
//	cpus = 2
//
// then `EMU_INSTANCE=it EMU_PORT_BASE=4128 ... bin/emu vm golden linux [--file OUT/disk.tar.xz]` (the variables of
// testinstance.Settings; EMU_IT_INSTANCE with its own EMU_PORT_BASE and EMU_NET_POOL_* names another instance) and
// `just build`. Without the switch or a Linux golden they skip. They start the instance's proxy (Docker) and boot at
// most two 2 GB Linux VMs at once.
//
// They load the vm-pf rules with sudo as a session does, and read the neighbour table through vm-pf. On a host where
// the runner may not run sudo, EMU_VM_IT_NO_ROOT=1 answers vm-pf in the test instead and takes a lease's address
// without the neighbour check: the guest is then confined by its own filter and the tunnel alone. The root checks the
// owner runs before turning the route on are in docs/reference.md (Linux VM route).
//
//	go test -tags vm -count=1 -timeout 30m -v ./internal/driver/vm/ -run '^TestLinuxVM'
package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// noRootEnv turns the test's own answers to vm-pf on (see the package comment).
const noRootEnv = "EMU_VM_IT_NO_ROOT"

// newLinuxIT is the Linux VM driver of the instance "it" on this host, with emu-vm taken from the checkout's bin/. It
// skips unless the instance's policy turns the route switch on and its vm_dir holds a Linux golden.
func newLinuxIT(t *testing.T) *vmIT {
	t.Helper()
	t.Setenv("EMU_INSTANCE", testinstance.Name)
	for k, v := range testinstance.Settings {
		t.Setenv(k, v)
	}
	c, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.LinuxVMRoute {
		t.Skipf("%s/policy.toml does not set linux_route = \"vm\" for the instance %q", c.ConfigDir, testinstance.Name)
	}
	if g, err := newestLinuxGolden(images{dir: p.VMDir}); err != nil || g == "" {
		t.Skipf("no Linux golden in vm_dir %q (%v): run emu vm golden linux as the instance %q", p.VMDir, err, testinstance.Name)
	}
	_, file, _, _ := runtime.Caller(0)
	c.ExeDir = filepath.Join(filepath.Dir(file), "..", "..", "..", "bin")
	d := NewLinux(c)
	if os.Getenv(noRootEnv) == "1" {
		withoutRoot(d)
	}
	if err := d.Doctor(context.Background(), repo.Path{}, sys.DefaultMinFree); err != nil {
		t.Fatalf("the host cannot run Linux VM sessions: %v", err)
	}
	return &vmIT{t: t, c: c, d: d}
}

// withoutRoot makes d answer vm-pf itself: up, check and down succeed, the installed helper is the shipped copy (no
// drift), and the neighbour check takes the newest lease's MAC for the address.
func withoutRoot(d *Driver) {
	d.fx.r = noRootRunner{d.fx.r}
	d.pfHelper = filepath.Join(d.c.Root, shippedDir, helperName)
	d.fx.neighbour = func(_ context.Context, ip string) (string, error) {
		text, err := os.ReadFile(leasesFile)
		if err != nil {
			return "", err
		}
		var mac string
		var at int64
		for _, l := range parseLeases(string(text)) {
			if l.ip == ip && l.expiry >= at {
				mac, at = l.mac, l.expiry
			}
		}
		return mac, nil
	}
}

// noRootRunner answers `sudo -n vm-pf VERB` with success, `sudo -n -l` with the grant emu vm install writes, and runs
// everything else.
type noRootRunner struct{ runner }

func (r noRootRunner) run(ctx context.Context, name string, args []string, c cmdIO) error {
	if name == "/usr/bin/sudo" {
		if len(args) == 2 && args[0] == "-n" && args[1] == "-l" && c.stdout != nil {
			_, err := io.WriteString(c.stdout, "User emu may run the following commands on this host:\n    (root) NOPASSWD: "+
				strings.Join(grantedCommands(), ", ")+"\n")
			return err
		}
		return nil
	}
	return r.runner.run(ctx, name, args, c)
}

// linuxRepo is a committed repo that is no Apple-platform repo, deleted with its workspace at the end of the test.
func (x *vmIT) linuxRepo(name string) (repo.Path, repo.Slug) {
	t := x.t
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x.git(dir, "init", "-q", "-b", "main")
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "one")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := repo.RouteOf(context.Background(), root.String()); r != repo.RouteLinux {
		t.Fatalf("%s takes the %v route, want the Linux route", root, r)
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

// linuxClone is the running clone of slug, "" while none runs.
func (x *vmIT) linuxClone(slug repo.Slug) string {
	vmDir, err := x.d.vmDir()
	if err != nil {
		x.t.Fatal(err)
	}
	all, _, _ := x.d.clones(vmDir).list()
	for _, c := range all[slug] {
		if held, _ := lockHeld(c); held {
			return c
		}
	}
	return ""
}

// noVMLeft fails when a VM of the route still runs, a clone of slug is left or a Linux slot is held by the tests'
// instance. The slots are the host's, shared by every instance, so another instance's VM is not this test's.
func (x *vmIT) noVMLeft(slug repo.Slug) {
	x.t.Helper()
	if n, err := x.d.LiveSessions(context.Background()); err != nil || n != 0 {
		x.t.Errorf("live VMs after the session: %d, %v", n, err)
	}
	if sc, err := x.d.clonesFor(slug); err != nil || len(sc.live)+len(sc.leftover)+len(sc.exported)+len(sc.discard) != 0 {
		x.t.Errorf("clones after the session: %+v, %v", sc, err)
	}
	held, err := linuxSlots.held(x.c.HostStateDir)
	mine := slices.DeleteFunc(held, func(h string) bool { return instance.OfHolder(h) != testinstance.Name })
	if err != nil || len(mine) != 0 {
		x.t.Errorf("Linux slots held after the session: %q, %v", mine, err)
	}
}

// A task's round trip in a Linux VM: the seed, a session as the agent in the session image's container in the guest
// (D-411: no sudo, no Docker socket, its HOME and the workspace at the Linux layout's paths, the provider keys file
// gone, the session identity readable), then emu import. The macOS slots stay free and held ones do not stop it: Linux
// VMs take slots of their own (D-402). Nothing is left.
func TestLinuxVMRoundTrip(t *testing.T) {
	x := newLinuxIT(t)
	for n := range macSlots.count { // both macOS slots held: the Linux VM needs neither
		s, err := macSlots.take(x.c.HostStateDir, fmt.Sprintf("held-%d test", n))
		if err != nil {
			t.Fatal(err)
		}
		defer s.release()
	}
	root, slug := x.linuxRepo("roundtrip")
	x.mustRun(root, shell(proxy.NetLLM, `set -e
test "$(id -un)" = agent
test "$PWD" = `+linuxLayout.repo+`
test "$HOME" = `+linuxLayout.home+`
git log -1 --format=%s | grep -qx one
test ! -e `+linuxLayout.env+`
! sudo -n true 2>/dev/null
test ! -e /var/run/docker.sock; test ! -e /run/docker.sock
test "$EMU_ROUTE" = vm
grep -qx '[0-9a-f]\{64\}' /run/emu/session-id
echo two > two.txt; git add two.txt; git -c user.name=agent -c user.email=a@x commit -qm two
echo kept > "$HOME/marker"; echo dirty > wip.txt
lib="Pictures/Photos Library.photoslibrary"
mkdir -p "$HOME/$lib" "$HOME/deep/$lib"
echo top > "$HOME/$lib/x"; echo deep > "$HOME/deep/$lib/y"; echo p > "$HOME/Pictures/p"`))
	x.noVMLeft(slug)
	// GNU tar's --anchored excludes (homeTarScriptGNU) leave out the built-in exclude at HOME's top only: a directory
	// of the same name deeper down, and its siblings, are kept.
	out, err := exec.Command("/usr/bin/tar", "-tf", x.d.ws(slug).path(homeTar)).CombinedOutput()
	if err != nil {
		t.Fatalf("list home.tar: %v\n%s", err, out)
	}
	list := string(out)
	for _, m := range []string{"./deep/Pictures/Photos Library.photoslibrary/y", "./Pictures/p", "./marker"} {
		if !strings.Contains(list, m+"\n") {
			t.Errorf("home.tar lacks %s:\n%s", m, list)
		}
	}
	if strings.Contains(list, "./Pictures/Photos Library.photoslibrary/") {
		t.Errorf("home.tar holds the excluded top-level Photos library:\n%s", list)
	}
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	if got := x.git(root.String(), "log", "-1", "--format=%s", "refs/agent/"+slug.String()+"/main"); got != "two" {
		t.Errorf("imported main: %q", got)
	}
	if got := x.git(root.String(), "show", "refs/agent/"+slug.String()+"/"+workspace.WipBranch+":wip.txt"); got != "dirty" {
		t.Errorf("imported work in progress: %q", got)
	}
	// The next session gets the stored HOME and clone back.
	x.mustRun(root, shell(proxy.NetDev, `set -e; test "$(cat "$HOME/marker")" = kept; test "$(git log -1 --format=%s)" = two
lib="Pictures/Photos Library.photoslibrary"
test ! -e "$HOME/$lib"; test "$(cat "$HOME/deep/$lib/y")" = deep; test "$(cat "$HOME/Pictures/p")" = p`))
	x.noVMLeft(slug)
}

// The agent's tools come from the session image (D-410, D-411): the container runs the golden's copy of the session
// image (the one image.pin pins, pulled by digest, D-510, or else this host's), whose agent CLIs answer, and its only
// way out is the tunnel to the proxy: direct connections fail, and the proxy gives the llm profile's answer to a
// CONNECT.
func TestLinuxVMSessionImage(t *testing.T) {
	x := newLinuxIT(t)
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	g, err := x.d.golden(vmDir, "")
	if err != nil {
		t.Fatal(err)
	}
	gi, err := readGoldenImages(g)
	if err != nil {
		t.Fatal(err)
	}
	if gi.Base.Pulled != "" {
		p, ok, err := dockerdriver.PinnedSessionImage(os.Getenv(dockerdriver.RegistryEnv))
		var want registry.Ref
		if err == nil && ok {
			want, err = registry.ParseRef(p.Ref())
		}
		if err != nil || !ok || want.String() != gi.Base.Pulled {
			t.Fatalf("the golden holds %s, image.pin pins %q (%v, %v): run emu vm golden linux as the instance %q", gi.Base.Pulled, p.Ref(), ok, err, testinstance.Name)
		}
	} else if id, ok := imageext.ImageID(context.Background(), x.c.Image); !ok || id != gi.Base.Host {
		t.Fatalf("the golden holds %s of %s, the host %q (%v): run emu vm golden linux as the instance %q", gi.Base.Host, gi.Base.Ref, id, ok, testinstance.Name)
	}
	root, _ := x.linuxRepo("image")
	x.mustRun(root, shell(proxy.NetLLM, `set -e
for t in claude codex omp gemini git node python3 cargo; do "$t" --version >/dev/null; done
go version >/dev/null
test "$HTTPS_PROXY" = http://`+guestPort+`
test "$(id -u)" = 1000
! curl -s --noproxy '*' --max-time 5 https://1.1.1.1 >/dev/null 2>&1
test "$(curl -s -o /dev/null -w '%{http_connect}' --max-time 10 https://github.com || true)" = 403`))
}

// A repo whose policy names an image extension runs the golden's copy of it (D-410, D-412), and one naming an
// extension the golden lacks is refused before anything boots. It skips unless the golden holds an extension (emu build
// NAME, then emu vm golden linux, as the instance "it"). EMU_IT_EXT_CHECK, when set, is a command the session runs in
// the extension's container to prove it is that image.
func TestLinuxVMExtensionImage(t *testing.T) {
	x := newLinuxIT(t)
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	g, err := x.d.golden(vmDir, "")
	if err != nil {
		t.Fatal(err)
	}
	gi, err := readGoldenImages(g)
	if err != nil {
		t.Fatal(err)
	}
	if len(gi.Extensions) == 0 {
		t.Skipf("%s holds no image extension: emu build NAME, then emu vm golden linux, as the instance %q", filepath.Base(g), testinstance.Name)
	}
	root, _ := x.linuxRepo("ext")
	check := os.Getenv("EMU_IT_EXT_CHECK")
	if check == "" {
		check = "true"
	}
	o := shell(proxy.NetLLM, "set -e; claude --version >/dev/null; "+check)
	o.Image = imageext.Name(gi.Extensions[0].Ext)
	x.mustRun(root, o)
	o = shell(proxy.NetLLM, "true")
	o.Image = "not-in-the-golden"
	if _, err := x.run(root, o); err == nil || !strings.Contains(err.Error(), "emu build not-in-the-golden, then emu vm golden linux") {
		t.Errorf("an extension the golden lacks: %v", err)
	}
}

// emu verify on the Linux VM route runs its command in the session image's container (D-413): go test, which only the
// image has, passes on a working commit and fails on a broken one, and no clone is left.
func TestLinuxVMVerifyGo(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("verify")
	dir := root.String()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/calc\n\ngo 1.21\n")
	writeFile(t, filepath.Join(dir, "calc.go"), "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
	writeFile(t, filepath.Join(dir, "calc_test.go"), "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(Add(2, 3))\n\t}\n}\n")
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "calc")
	state := t.TempDir()
	v := importer.Verification{Command: "go test ./...", Verifier: x.d,
		Store: importer.VerifyStore(state, slug), BaseStore: importer.VerifyBaseStore(state, slug)}
	var out strings.Builder
	if err := importer.VerifyManualTo(&out, false, dir, slug, nil, nil, "", v); err != nil || !strings.Contains(out.String(), "passed") {
		t.Fatalf("a passing module: %v\n%s", err, out.String())
	}
	writeFile(t, filepath.Join(dir, "calc.go"), "package calc\n\nfunc Add(a, b int) int { return a - b }\n")
	x.git(dir, "commit", "-q", "-am", "break add")
	out.Reset()
	err := importer.VerifyManualTo(&out, false, dir, slug, nil, nil, "", v)
	var exit sys.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out.String(), "FAILED (`go test ./...`") || !strings.Contains(out.String(), "--- FAIL: TestAdd") {
		t.Errorf("a failing module: %v\n%s", err, out.String())
	}
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	if exists(images{dir: vmDir}.scratchOf(linuxVerifyPurpose, os.Getpid())) {
		t.Error("the verify clone was left behind")
	}
}

// A golden whose session image is not this emu's is refused with the command that remakes it, by a session and by emu
// vm doctor (D-412).
func TestLinuxVMStaleGoldenRefused(t *testing.T) {
	x := newLinuxIT(t)
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	g, err := x.d.golden(vmDir, "")
	if err != nil {
		t.Fatal(err)
	}
	record := linuxGoldenImages(g)
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(record, b, 0o600); err != nil {
			t.Errorf("restore %s: %v", record, err)
		}
	})
	gi, err := readGoldenImages(g)
	if err != nil {
		t.Fatal(err)
	}
	gi.Base.Assets = "0000000000000000"
	if err := writeGoldenImages(g, gi); err != nil {
		t.Fatal(err)
	}
	root, _ := x.linuxRepo("stale")
	_, err = x.run(root, shell(proxy.NetLLM, "true"))
	if err == nil || !strings.Contains(err.Error(), "built from image sources 0000000000000000") || !strings.Contains(err.Error(), "emu vm golden linux") {
		t.Errorf("a session on a golden with a stale session image: %v", err)
	}
	if _, problems := linuxDoctor(x.c); !strings.Contains(strings.Join(problems, "\n"), "0000000000000000") {
		t.Errorf("emu vm doctor on a golden with a stale session image: %q", problems)
	}
}

// TestLinuxVMChildSession is the emu run that the killed-session tests SIGKILL; it runs only as their child.
func TestLinuxVMChildSession(t *testing.T) {
	dir := os.Getenv("EMU_LINUX_IT_CHILD")
	if dir == "" {
		t.Skip("child of TestLinuxVMKilled* only")
	}
	x := newLinuxIT(t)
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	o := shell(proxy.NetLLM, "echo work > left.txt; sync; sleep 600")
	if os.Getenv(childDockerEnv) == "1" {
		// A nested container leaves a directory only one of the engine's subordinate ids can read (D-475).
		x.docker = map[string]bool{root.String(): true}
		o = shell(proxy.NetDev, `docker run --rm -v "$PWD:/w" `+dockerITImage+` sh -c 'mkdir -p /w/p && echo x > /w/p/f && chown -R 1234:1234 /w/p && chmod 700 /w/p'
echo work > left.txt; sync; sleep 600`)
	}
	o.Timeout = sys.Timeout(5 * time.Minute)
	_, _ = x.run(root, o)
}

// childDockerEnv makes TestLinuxVMChildSession's session one with Docker, whose nested container writes as another id.
const childDockerEnv = "EMU_LINUX_IT_CHILD_DOCKER"

// killedLinuxSession runs a session in a child process and SIGKILLs it: with started false as soon as its VM runs,
// before its workspace is in; otherwise once the store records the workspace in and the tool has had time to write.
// emu-vm stops the VM when its parent dies. It returns the clone, stopped.
func (x *vmIT) killedLinuxSession(root repo.Path, slug repo.Slug, started bool, env ...string) string {
	t := x.t
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLinuxVMChildSession$", "-test.v")
	cmd.Env = append(append(os.Environ(), "EMU_LINUX_IT_CHILD="+root.String()), env...)
	settle := 10 * time.Second // the tool runs and writes left.txt
	if slices.Contains(env, childDockerEnv+"=1") {
		settle = 40 * time.Second // and before that pulls an image and runs a container
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var clone string
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the child's VM never ran")
		}
		if clone = x.linuxClone(slug); clone == "" {
			continue
		}
		if !started {
			break
		}
		if m, _ := x.d.ws(slug).readMeta(); m.Started == filepath.Base(clone) {
			time.Sleep(settle)
			break
		}
	}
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

// Crash cleanup during the start: emu run is killed once its VM runs, before the workspace is in. emu-vm stops the
// VM, the clone holds nothing the store lacks, and emu reap deletes it; the next session starts fresh.
func TestLinuxVMKilledDuringStartReaped(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("killed-start")
	clone := x.killedLinuxSession(root, slug, false)
	if m, _ := x.d.ws(slug).readMeta(); m.Started == filepath.Base(clone) {
		t.Fatalf("the child got its workspace in before the kill (%s); the kill came too late for this test", clone)
	}
	if err := x.d.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(clone) {
		t.Errorf("emu reap left %s", clone)
	}
	x.noVMLeft(slug)
	x.mustRun(root, shell(proxy.NetLLM, "true"))
}

// Crash cleanup during the tool: emu run is killed while the tool runs. emu-vm stops the VM and the clone stays, with
// the session's work, reported as unexported; emu import boots it, pinning the host key its session's guest made
// (which the guest kept across the reboot), exports the work and deletes the clone.
func TestLinuxVMKilledMidSessionRecovered(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("killed-tool")
	clone := x.killedLinuxSession(root, slug, true)
	if !exists(cloneKnown(clone)) {
		t.Fatalf("%s has no known_hosts of its own", clone)
	}
	runs, err := x.d.Status(context.Background(), []driver.StatusJob{{Slug: slug}})
	if err != nil || runs[0].RC != workspace.ProbeUnexported {
		t.Errorf("status %+v, %v; want the unexported clone", runs, err)
	}
	if err := x.d.Reap(context.Background()); err != nil || !exists(clone) {
		t.Fatalf("emu reap: %v; the clone holds the session's work and must stay (exists %v)", err, exists(clone))
	}
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	if exists(clone) {
		t.Error("recovered clone not deleted")
	}
	if got := x.git(root.String(), "show", "refs/agent/"+slug.String()+"/"+workspace.WipBranch+":left.txt"); got != "work" {
		t.Errorf("recovered work: %q", got)
	}
	x.noVMLeft(slug)
}

// The Linux VMs' memory cap (D-402): with linux_vm_mem below two sessions' memory and the proxy VM's 2 GiB (D-464), a
// second session is refused while the first runs, naming it and the cap; with --wait it queues until the first ends.
func TestLinuxVMMemoryCap(t *testing.T) {
	x := newLinuxIT(t)
	x.c.ConfigDir = cappedConfig(t, x.c.ConfigDir, "5g")
	first, firstSlug := x.linuxRepo("cap-first")
	done := make(chan error, 1)
	go func() {
		rc, err := x.run(first, shell(proxy.NetLLM, "sleep 45"))
		if err == nil && rc != 0 {
			err = fmt.Errorf("exit status %d", rc)
		}
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Minute); x.linuxClone(firstSlug) == ""; time.Sleep(time.Second) {
		select {
		case err := <-done:
			t.Fatalf("the first session ended before its VM ran: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the first session's VM never ran")
		}
	}
	second, _ := x.linuxRepo("cap-second")
	_, err := x.run(second, shell(proxy.NetLLM, "true"))
	if err == nil || !strings.Contains(err.Error(), "memory cap of 5 GiB") || !strings.Contains(err.Error(), firstSlug.String()) ||
		!strings.Contains(err.Error(), "--wait") {
		t.Errorf("second session over the cap: %v", err)
	}
	queued := shell(proxy.NetLLM, "true")
	queued.Wait = true
	start := time.Now()
	x.mustRun(second, queued)
	t.Logf("queued session ran after %s", time.Since(start))
	if err := <-done; err != nil {
		t.Errorf("first session: %v", err)
	}
}

// cappedConfig is a config directory with dir's policy.toml and linux_vm_mem set to mem, and dir's VM keys.
func cappedConfig(t *testing.T, dir, mem string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, policy.PolicyFile))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "linux_vm_mem") {
			lines = append(lines, l)
		}
	}
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, policy.PolicyFile), []byte("linux_vm_mem = \""+mem+"\"\n"+strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "vm"), filepath.Join(out, "vm")); err != nil {
		t.Fatal(err)
	}
	return out
}

// The Linux VM slots are a pool of their own: with all of them held, a session is refused naming the holders, and the
// macOS slots are not taken instead.
func TestLinuxVMSlotsFull(t *testing.T) {
	x := newLinuxIT(t)
	var held []slot
	for n := range linuxSlots.count {
		s, err := linuxSlots.take(x.c.HostStateDir, fmt.Sprintf("holder-%d test", n))
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, s)
	}
	defer func() {
		for _, s := range held {
			s.release()
		}
	}()
	root, _ := x.linuxRepo("slots-full")
	_, err := x.run(root, shell(proxy.NetLLM, "true"))
	if err == nil || !strings.Contains(err.Error(), "all 4 Linux VM slots are in use") || !strings.Contains(err.Error(), "holder-3") {
		t.Errorf("a session with every Linux slot held: %v", err)
	}
	if h, err := macSlots.held(x.c.HostStateDir); err != nil || len(h) != 0 {
		t.Errorf("macOS slots held: %q, %v", h, err)
	}
}
