package emu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/repo"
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

// An Apple repo takes the VM driver, and --force-linux takes it to the container route.
func TestAppleReposRouteToTheVM(t *testing.T) {
	root := commitRepo(t, "Package.swift")
	reg := Drivers(&config.Config{})
	if d := mustFor(t, reg, root, false); !isVM(d) {
		t.Errorf("Apple repo goes to %T, want *vm.Driver", d)
	}
	if _, ok := mustFor(t, reg, root, true).(dockerdriver.Driver); !ok {
		t.Errorf("--force-linux goes to %T, want the container backend", mustFor(t, reg, root, true))
	}
}

// The policy's route key beats detection both ways, and --force-linux beats the key.
func TestRouteKeyPrecedence(t *testing.T) {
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
	if d := mustFor(t, reg, apple, false); d != reg.Container {
		t.Errorf("Apple repo pinned to container goes to %T", d)
	}
	if d := mustFor(t, reg, plain, false); d != reg.MacOS {
		t.Errorf("plain repo pinned to macos goes to %T", d)
	}
	if d := mustFor(t, reg, plain, true); d != reg.Container {
		t.Errorf("--force-linux over the key goes to %T, want the container backend", d)
	}
	if order, _ := reg.ExportOrder(plain); len(order) != 2 || order[0] != reg.MacOS {
		t.Errorf("ExportOrder ignores the key: %v", order)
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

// A policy that cannot be loaded stops For and ExportOrder with its error, never routing by detection. --force-linux
// stops too: the route switch (linux_route, D-400) is in the policy, so which backend runs the Linux route is unknown.
func TestBrokenPolicyFailsRouting(t *testing.T) {
	root := commitRepo(t, "Package.swift")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte("route = \"macos\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Drivers(&config.Config{ConfigDir: dir})
	if d, err := reg.For(context.Background(), root, false); err == nil || d != nil || !strings.Contains(err.Error(), "route") {
		t.Errorf("For = %v, %v; want the policy's load error", d, err)
	}
	if order, err := reg.ExportOrder(root); err == nil || order != nil {
		t.Errorf("ExportOrder = %v, %v; want the load error", order, err)
	}
	if d, err := reg.For(context.Background(), root, true); err == nil || d != nil {
		t.Errorf("--force-linux = %v, %v; want the load error", d, err)
	}
}

// With linux_route = "vm" the Linux route, --force-linux and a route = "container" key included, takes the Linux VM
// backend; Apple repos keep the macOS VM. With the switch off (the default) the Linux route stays on containers. Every
// backend is listed either way, and emu import tries the Linux VM backend after the container one.
func TestLinuxRouteSwitch(t *testing.T) {
	resolved := func(p repo.Path) repo.Path {
		r, err := filepath.EvalSymlinks(p.String())
		if err != nil {
			t.Fatal(err)
		}
		return repo.Path{Root: r}
	}
	apple, plain := resolved(commitRepo(t, "Package.swift")), resolved(commitRepo(t, "main.go"))
	pinned := resolved(commitRepo(t, "Package.swift"))
	dir := t.TempDir()
	text := "linux_route = \"vm\"\n[repo.\"" + pinned.String() + "\"]\nroute = \"container\"\n"
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Drivers(&config.Config{ConfigDir: dir})
	if reg.LinuxVM.Kind() != workspace.KindLinuxVM {
		t.Fatalf("LinuxVM backend of kind %s", reg.LinuxVM.Kind())
	}
	for _, c := range []struct {
		name  string
		p     repo.Path
		force bool
		want  driver.Driver
	}{
		{"a plain repo", plain, false, reg.LinuxVM},
		{"--force-linux", apple, true, reg.LinuxVM},
		{"route = container", pinned, false, reg.LinuxVM},
		{"an Apple repo", apple, false, reg.MacOS},
	} {
		if d := mustFor(t, reg, c.p, c.force); d != c.want {
			t.Errorf("%s goes to the %s backend, want %s", c.name, d.Kind(), c.want.Kind())
		}
	}
	if order, _ := reg.ExportOrder(plain); len(order) != 2 || order[0] != reg.LinuxVM || order[1] != reg.Container {
		t.Errorf("ExportOrder with the switch on: %v", order)
	}

	off := Drivers(&config.Config{ConfigDir: t.TempDir()})
	if d := mustFor(t, off, plain, false); d != off.Container {
		t.Errorf("switch off: a plain repo goes to the %s backend", d.Kind())
	}
	if all := off.All(); len(all) != 3 || all[2] != off.LinuxVM {
		t.Errorf("All with the switch off: %v; want the Linux VM backend listed", all)
	}
	if order, _ := off.ExportOrder(plain); len(order) != 2 || order[0] != off.Container || order[1] != off.LinuxVM {
		t.Errorf("ExportOrder with the switch off: %v", order)
	}
}

// A repo with no Apple marker takes the container route.
func TestNonAppleRepoRoute(t *testing.T) {
	root := commitRepo(t, "main.go")
	reg := Drivers(&config.Config{})
	for _, force := range []bool{false, true} {
		if d := mustFor(t, reg, root, force); d != reg.Container {
			t.Errorf("forceLinux %v: non-Apple repo goes to %T, want the container backend", force, d)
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
