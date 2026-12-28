package emu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// commitRepo is a git repo holding name, committed.
func commitRepo(t *testing.T, name string) repo.Path {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("// x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo.Path{Root: dir}
}

// linuxBackend is the backend the host runs the Linux route on (D-512): the Linux VM driver on macOS, the container
// driver on Linux.
func linuxBackend(t *testing.T, reg driver.Registry) driver.Driver {
	t.Helper()
	if runtime.GOOS == "darwin" {
		if reg.Container != nil || reg.LinuxVM == nil || reg.LinuxVM.Kind() != workspace.KindLinuxVM {
			t.Fatalf("macOS backends: container %v, Linux VM %v", reg.Container, reg.LinuxVM)
		}
		return reg.LinuxVM
	}
	if reg.LinuxVM != nil {
		t.Fatalf("a Linux host has a Linux VM backend: %v", reg.LinuxVM)
	}
	if _, ok := reg.Container.(dockerdriver.Driver); !ok {
		t.Fatalf("Linux host's container backend is %T", reg.Container)
	}
	return reg.Container
}

// An Apple repo takes the VM driver, and --force-linux takes it to the host's Linux route.
func TestAppleReposRouteToTheVM(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, "Package.swift")
	reg := Drivers(&config.Config{})
	if d := mustFor(t, reg, root, false); !isVM(d) || d.Kind() != workspace.KindMacOS {
		t.Errorf("Apple repo goes to the %s backend, want the macOS VM", d.Kind())
	}
	if d := mustFor(t, reg, root, true); d != linuxBackend(t, reg) {
		t.Errorf("--force-linux goes to the %s backend, want the Linux route's", d.Kind())
	}
}

// The policy's route key beats detection both ways, and --force-linux beats the key.
func TestRouteKeyPrecedence(t *testing.T) {
	t.Parallel()
	resolved := func(p repo.Path) repo.Path { // policy keys are resolved roots, as ResolveRepo returns
		r, err := filepath.EvalSymlinks(p.String())
		if err != nil {
			t.Fatal(err)
		}
		return repo.Path{Root: r}
	}
	apple, plain := resolved(commitRepo(t, "Package.swift")), resolved(commitRepo(t, "main.go"))
	dir := t.TempDir()
	text := "[repo.\"" + apple.String() + "\"]\nroute = \"container\"\n[repo.\"" + plain.String() + "\"]\nroute = \"macos\"\n"
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Drivers(&config.Config{ConfigDir: dir})
	linux := linuxBackend(t, reg)
	if d := mustFor(t, reg, apple, false); d != linux {
		t.Errorf("Apple repo pinned to the Linux route goes to the %s backend", d.Kind())
	}
	if d := mustFor(t, reg, plain, false); d != reg.MacOS {
		t.Errorf("plain repo pinned to macos goes to the %s backend", d.Kind())
	}
	if d := mustFor(t, reg, plain, true); d != linux {
		t.Errorf("--force-linux over the key goes to the %s backend, want the Linux route's", d.Kind())
	}
	if order, _ := reg.OwnFirst(plain); len(order) != 2 || order[0] != reg.MacOS || order[1] != linux {
		t.Errorf("OwnFirst ignores the key: %v", order)
	}
}

// mustFor is reg.For for a policy that loads.
func mustFor(t *testing.T, reg driver.Registry, p repo.Path, force bool) driver.Driver {
	t.Helper()
	d, err := reg.For(context.Background(), p, force)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func isVM(d driver.Driver) bool { _, ok := d.(*vm.Driver); return ok }

// A policy that cannot be loaded stops For and OwnFirst with its error, never routing by detection. --force-linux
// reads no policy: the host decides the Linux route (D-512).
func TestBrokenPolicyFailsRouting(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, "Package.swift")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte("route = \"macos\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Drivers(&config.Config{ConfigDir: dir})
	if d, err := reg.For(context.Background(), root, false); err == nil || d != nil || !strings.Contains(err.Error(), "route") {
		t.Errorf("For = %v, %v; want the policy's load error", d, err)
	}
	if order, err := reg.OwnFirst(root); err == nil || order != nil {
		t.Errorf("OwnFirst = %v, %v; want the load error", order, err)
	}
	if d, err := reg.For(context.Background(), root, true); err != nil || d != linuxBackend(t, reg) {
		t.Errorf("--force-linux = %v, %v; want the Linux route's backend", d, err)
	}
}

// The host lists only the backends it has: a macOS host the two VM drivers, a Linux host the container driver and the
// macOS VM driver, which refuses (D-512).
func TestHostBackends(t *testing.T) {
	t.Parallel()
	reg := Drivers(&config.Config{ConfigDir: t.TempDir()})
	linux := linuxBackend(t, reg)
	all := reg.All()
	if len(all) != 2 || !slices.Contains(all, reg.MacOS) || !slices.Contains(all, linux) {
		t.Errorf("All = %v; want the macOS VM backend and the Linux route's", all)
	}
	if order, _ := reg.OwnFirst(commitRepo(t, "main.go")); len(order) != 2 || order[0] != linux || order[1] != reg.MacOS {
		t.Errorf("OwnFirst of a plain repo: %v; want the Linux route's backend, then the macOS VM's", order)
	}
}

// A repo with no Apple marker takes the host's Linux route.
func TestNonAppleRepoRoute(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, "main.go")
	reg := Drivers(&config.Config{})
	for _, force := range []bool{false, true} {
		if d := mustFor(t, reg, root, force); d != linuxBackend(t, reg) {
			t.Errorf("forceLinux %v: non-Apple repo goes to the %s backend, want the Linux route's", force, d.Kind())
		}
	}
}

// fakeMacOS is a macOS backend whose Live answers from a table, as the VM driver does from its clones' locks.
type fakeMacOS struct {
	driver.Driver
	live map[string][]string
	err  error
}

func (fakeMacOS) Kind() workspace.Kind { return workspace.KindMacOS }

func (f fakeMacOS) Live(_ context.Context, s repo.Slug) ([]string, error) {
	return f.live[s.String()], f.err
}

// emu ls lists a live VM session (route macos) beside the containers, and only the macOS backend's workspaces.
func TestLiveSessionsListsTheVM(t *testing.T) {
	t.Parallel()
	ws := []workspace.Info{
		{Kind: workspace.KindContainer, Slug: repo.Slug{S: "web-1"}},
		{Kind: workspace.KindMacOS, Slug: repo.Slug{S: "app-9f7576"}},
		{Kind: workspace.KindMacOS, Slug: repo.Slug{S: "idle-2"}},
	}
	f := fakeMacOS{live: map[string][]string{"app-9f7576": {"VM app-9f7576-54644.bundle"}, "web-1": {"never asked"}}}
	got, notes := liveSessions(context.Background(), f, ws)
	if len(got) != 1 || got[0] != (SessionDoc{Route: "macos", Workspace: "app-9f7576", Name: "VM app-9f7576-54644.bundle"}) || len(notes) != 0 {
		t.Fatalf("sessions %+v, notes %q", got, notes)
	}
	if txt := sessionsText(got); txt != "running VM sessions:\n  macos  app-9f7576  VM app-9f7576-54644.bundle\n" {
		t.Errorf("text %q", txt)
	}
	if txt := sessionsText(nil); txt != "" {
		t.Errorf("no sessions printed %q", txt)
	}
	doc := decodeList(t, buildListDoc(workspace.Inventory{Complete: true}, nil, nil, nil, got))
	if len(doc.Sessions) != 1 || doc.Sessions[0] != got[0] {
		t.Errorf("--json sessions %+v", doc.Sessions)
	}

	f.err = errors.New("vm_dir unreadable")
	got, notes = liveSessions(context.Background(), f, ws)
	if len(got) != 0 || len(notes) != 2 || !strings.Contains(notes[0], "vm_dir unreadable") {
		t.Errorf("failing Live: sessions %+v, notes %q", got, notes)
	}
}

// withDefaults is a fakeBackend whose policy defaults are the zero ones, as resolveRun reads them.
type withDefaults struct{ *fakeBackend }

func (withDefaults) Defaults() driver.Defaults { return driver.Defaults{} }

// A VM session needs no Docker (D-512): emu run probes Docker only when the repo's route is the container route, so
// a Mac with Docker not running still starts its Linux VM sessions.
func TestPickRunProbesDockerOnlyForContainers(t *testing.T) {
	root := commitRepo(t, "a.go")
	slug, _ := repo.SlugOf(root)
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	probes := 0
	oldNeed, oldDrivers := needDocker, hostDrivers
	needDocker = func(context.Context) error { probes++; return errors.New("Docker is not running") }
	t.Cleanup(func() { needDocker, hostDrivers = oldNeed, oldDrivers })
	for _, tc := range []struct {
		kind  workspace.Kind
		probe bool
	}{{workspace.KindLinuxVM, false}, {workspace.KindContainer, true}} {
		probes = 0
		b := withDefaults{&fakeBackend{kind: tc.kind}}
		if tc.kind == workspace.KindContainer {
			hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
		} else {
			hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{LinuxVM: b} }
		}
		_, _, err := pickRun(context.Background(), c, &driver.RunOptions{Tool: tool.ToolShell}, root, slug)
		if got := probes > 0; got != tc.probe || (err != nil) != tc.probe {
			t.Errorf("%s: probed Docker %v (want %v), err %v", tc.kind, got, tc.probe, err)
		}
	}
}
