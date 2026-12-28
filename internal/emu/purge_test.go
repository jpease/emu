package emu

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const purgeImage = "emu-w11.emu:latest"

// An instance an older emu made can hold a policy key this one refuses; its purge must still run.
func TestPurgeHostSkipsVMsWhenThePolicyCannotBeRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("only a macOS host has VMs to check")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte("linux_route = \"vm\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newPurgeHost(&config.Config{ConfigDir: dir})
	n, err := h.vms(context.Background())
	ran, stopErr := h.stopVM()
	if n != 0 || err != nil || ran || stopErr != nil {
		t.Fatalf("vms = %d, %v; stopVM = %v, %v; want nothing done", n, err, ran, stopErr)
	}
	if !strings.Contains(h.vmNote, "linux_route") {
		t.Fatalf("note %q does not name the key at fault", h.vmNote)
	}
}

// fakePurge is an instance w11 whose Docker holds objects; what a purge removes is in removed.
type fakePurge struct {
	objects  []dockerdriver.InstanceObject
	networks []string
	vms      int
	states   map[repo.Slug]workspace.WorkState
	listed   func(n int) // runs before the nth listing, from 1
	lists    int
	removed  []string
	stopped  bool
}

func (f *fakePurge) host() purgeHost {
	return purgeHost{
		objects: func(context.Context) ([]dockerdriver.InstanceObject, error) {
			f.lists++
			if f.listed != nil {
				f.listed(f.lists)
			}
			return f.objects, nil
		},
		networks: func(context.Context) ([]string, error) { return f.networks, nil },
		vms:      func(context.Context) (int, error) { return f.vms, nil },
		work: func(_ context.Context, ws []workspace.Info) []workspace.WorkState {
			states := make([]workspace.WorkState, len(ws))
			for i, w := range ws {
				states[i] = f.states[w.Slug]
			}
			return states
		},
		remove: func(_ context.Context, o dockerdriver.InstanceObject) error {
			f.removed = append(f.removed, o.Name)
			return nil
		},
		stopVM: func() (bool, error) { f.stopped = true; return false, nil },
	}
}

func purgeConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{Image: purgeImage, StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
}

func purgeObjects(a, b repo.Slug) []dockerdriver.InstanceObject {
	vol := func(base string, s repo.Slug) dockerdriver.InstanceObject {
		return dockerdriver.InstanceObject{Kind: dockerdriver.ObjectVolume, Name: "emu-w11-" + base + "-" + s.String(), Slug: s,
			Workspace: base == "ws", Home: base == "home", Repo: "/r/x"}
	}
	return []dockerdriver.InstanceObject{
		{Kind: dockerdriver.ObjectContainer, Name: "emu-w11-proxy"},
		{Kind: dockerdriver.ObjectNetwork, Name: "emu-w11-egress"},
		vol("ws", a), vol("home", a), vol("ws", b), vol("home", b),
		{Kind: dockerdriver.ObjectImage, Name: purgeImage},
		{Kind: dockerdriver.ObjectImage, Name: "emu-w11.emu-goproxy:abc"},
	}
}

func answerYes(t *testing.T) {
	t.Helper()
	withConsole(t, sys.Console{In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true}, []string{"down"}, []string{"--purge"})
}

func TestPurgeRefusesTheDefaultInstance(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "")
	if got := refusalTry(t, Purge(purgeConfig(t))); !strings.Contains(got, "EMU_INSTANCE=") {
		t.Errorf("try %q, want the command with an instance", got)
	}
}

// Whatever is live in the instance stops the purge before it asks or deletes anything.
func TestPurgeRefusesALiveInstance(t *testing.T) {
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	for _, tc := range []struct {
		name string
		set  func(t *testing.T, c *config.Config, f *fakePurge)
		want string
	}{
		{"container", func(_ *testing.T, _ *config.Config, f *fakePurge) {
			f.objects = append(f.objects, dockerdriver.InstanceObject{Kind: dockerdriver.ObjectContainer, Name: "emu-claude-a-1", Live: true})
		}, "emu-claude-a-1"},
		{"network of a starting session", func(_ *testing.T, _ *config.Config, f *fakePurge) { f.networks = []string{"emu-claude-a-1-net"} }, "emu-claude-a-1-net"},
		{"VM", func(_ *testing.T, _ *config.Config, f *fakePurge) { f.vms = 1 }, "1 VM(s)"},
		{"lock of a listed workspace", func(t *testing.T, c *config.Config, _ *fakePurge) { holdWorkspace(t, c, a) }, a.String()},
		{"lock of a workspace not in Docker", func(t *testing.T, c *config.Config, _ *fakePurge) { holdWorkspace(t, c, repo.SlugFor("/r/vm")) }, "vm-"},
		{"session that started during the question", func(_ *testing.T, _ *config.Config, f *fakePurge) {
			f.listed = func(n int) {
				if n == 2 {
					f.vms = 1
				}
			}
		}, "1 VM(s)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answerYes(t)
			c, f := purgeConfig(t), &fakePurge{objects: purgeObjects(a, b)}
			tc.set(t, c, f)
			err := purge(context.Background(), c, "w11", f.host(), &bytes.Buffer{})
			refusalTry(t, err)
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("refusal %q does not name %q", err, tc.want)
			}
			if len(f.removed) > 0 || f.stopped {
				t.Errorf("removed %q, stopped the proxy VM: %v; want nothing touched", f.removed, f.stopped)
			}
		})
	}
}

func holdWorkspace(t *testing.T, c *config.Config, s repo.Slug) {
	t.Helper()
	l, err := workspace.LockWorkspace(c, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Release)
}

// The list is printed, and nothing goes without a yes from a person at a terminal.
func TestPurgeNeedsAYesAtATerminal(t *testing.T) {
	for name, con := range map[string]sys.Console{
		"no terminal": {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}},
		"no-input":    {In: strings.NewReader("y\n"), Out: &bytes.Buffer{}, TTY: true, NoInput: true},
		"declined":    {In: strings.NewReader("n\n"), Out: &bytes.Buffer{}, TTY: true},
	} {
		withConsole(t, con, []string{"down"}, []string{"--purge"})
		f := &fakePurge{objects: purgeObjects(repo.SlugFor("/r/a"), repo.SlugFor("/r/b"))}
		var out bytes.Buffer
		err := purge(context.Background(), purgeConfig(t), "w11", f.host(), &out)
		if err == nil || len(f.removed) > 0 || f.stopped {
			t.Errorf("%s: err %v, removed %q, stopped %v; want a refusal and nothing touched", name, err, f.removed, f.stopped)
		}
		if name != "declined" {
			if got, want := refusalTry(t, err), "EMU_INSTANCE=w11 emu down --purge"; got != want {
				t.Errorf("%s: try %q, want %q", name, got, want)
			}
		}
		if !strings.Contains(out.String(), "network emu-w11-egress") {
			t.Errorf("%s: the list is missing:\n%s", name, out.String())
		}
	}
}

// A workspace that holds work, or whose work cannot be measured, stays with its HOME and the image that reads it, each
// named; the rest goes. The instance's directories are named.
func TestPurgeKeepsUnimportedWork(t *testing.T) {
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	for _, st := range []workspace.WorkState{{Commits: 2}, {Dirty: true}, {Unknown: "repo moved or deleted"}} {
		answerYes(t)
		c, f := purgeConfig(t), &fakePurge{objects: purgeObjects(a, b), states: map[repo.Slug]workspace.WorkState{a: st}}
		var out bytes.Buffer
		if err := purge(context.Background(), c, "w11", f.host(), &out); err != nil {
			t.Fatal(err)
		}
		want := []string{"emu-w11-proxy", "emu-w11-egress", "emu-w11-ws-" + b.String(), "emu-w11-home-" + b.String(), "emu-w11.emu-goproxy:abc"}
		if !slices.Equal(f.removed, want) {
			t.Errorf("%s: removed %q, want %q", st, f.removed, want)
		}
		_, kept, _ := strings.Cut(out.String(), "Kept:\n")
		for _, s := range []string{"volume emu-w11-ws-" + a.String() + " (unimported work of /r/x: " + st.String(), "volume emu-w11-home-" + a.String(),
			"image " + purgeImage, c.StateDir, c.ConfigDir, c.TmpDir} {
			if !strings.Contains(kept, s) {
				t.Errorf("%s: %q is not named as kept:\n%s", st, s, out.String())
			}
		}
	}
}

// The VM images' directory is among the directories a purge leaves, when it is there.
func TestPurgeNamesTheVMDirectory(t *testing.T) {
	c, vmDir := purgeConfig(t), filepath.Join(t.TempDir(), "images")
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "policy.toml"), []byte("vm_dir = \""+vmDir+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	named := func() bool {
		t.Helper()
		var out bytes.Buffer
		if err := purge(context.Background(), c, "w11", (&fakePurge{}).host(), &out); err != nil {
			t.Fatal(err)
		}
		_, left, _ := strings.Cut(out.String(), "left in place:\n")
		return strings.Contains(left, "  "+vmDir+"\n")
	}
	if named() {
		t.Error("a vm_dir that does not exist is named")
	}
	if err := os.Mkdir(vmDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if !named() {
		t.Error("vm_dir is not named")
	}
}

func TestPurgeKeepsQuarantinedWorkspace(t *testing.T) {
	root := commitRepo(t, "a.go")
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	c := purgeConfig(t)
	if _, err := workspace.SetQuarantine(c, slug, root); err != nil {
		t.Fatal(err)
	}
	answerYes(t)
	f := &fakePurge{objects: purgeObjects(slug, repo.SlugFor("/r/b"))}
	if err := purge(context.Background(), c, "w11", f.host(), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.removed, "emu-w11-ws-"+slug.String()) || slices.Contains(f.removed, "emu-w11-home-"+slug.String()) {
		t.Errorf("removed a quarantined workspace: %q", f.removed)
	}
}

// One object docker will not remove does not stop the others, and makes the command fail.
func TestPurgeReportsWhatItCouldNotRemove(t *testing.T) {
	answerYes(t)
	f := &fakePurge{objects: purgeObjects(repo.SlugFor("/r/a"), repo.SlugFor("/r/b"))}
	h := f.host()
	remove := h.remove
	h.remove = func(ctx context.Context, o dockerdriver.InstanceObject) error {
		if o.Name == "emu-w11-egress" {
			return errors.New("network in use")
		}
		return remove(ctx, o)
	}
	err := purge(context.Background(), purgeConfig(t), "w11", h, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "network in use") || len(f.removed) != len(f.objects)-1 {
		t.Errorf("err %v, removed %q; want the failure and every other object removed", err, f.removed)
	}
}

func TestPurgeOfAnEmptyInstanceAsksNothing(t *testing.T) {
	withConsole(t, noTerminal, []string{"down"}, []string{"--purge"})
	f := &fakePurge{}
	if err := purge(context.Background(), purgeConfig(t), "w11", f.host(), &bytes.Buffer{}); err != nil {
		t.Errorf("nothing to delete: %v", err)
	}
	if !f.stopped {
		t.Error("the proxy VM was left running")
	}
}
