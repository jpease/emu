//go:build integration || vm

package vm

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/mcprun"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/transcripts"
	"github.com/jpease/emu/internal/workspace"
)

// enterTestInstance makes the test, and every emu process it starts, the integration instance (testinstance.Name and
// Settings), so that a machine where emu is installed and running is untouched: its proxy VM, VM slots' holders, state
// and sessions are the owner's default instance's, which the suites never use. It returns the instance's config, with
// emu-vm taken from the checkout's bin/, and its global policy.
func enterTestInstance(t *testing.T) (*config.Config, *policy.Policy) {
	t.Helper()
	t.Setenv("EMU_INSTANCE", testinstance.Name)
	t.Setenv(testinstance.OverrideEnv, testinstance.Name) // for the test binary a test starts again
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
	_, file, _, _ := runtime.Caller(0)
	c.ExeDir = filepath.Join(filepath.Dir(file), "..", "..", "..", "bin")
	return c, p
}

// configWith makes out a config directory like dir whose policy.toml has the global keys of set, each in place of
// dir's own line for it, and whose other entries are dir's, linked: the VM keys and whatever else the instance keeps
// there. A key of the same name inside a table of the policy is left alone.
func configWith(dir, out string, set map[string]string) error {
	b, err := os.ReadFile(filepath.Join(dir, policy.PolicyFile))
	if err != nil {
		return err
	}
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(set)) {
		lines = append(lines, k+" = "+strconv.Quote(set[k]))
	}
	global := true
	for _, l := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(l)
		if strings.HasPrefix(s, "[") {
			global = false
		}
		if k, _, ok := strings.Cut(s, "="); ok && global {
			if _, mine := set[strings.TrimSpace(k)]; mine {
				continue
			}
		}
		lines = append(lines, l)
	}
	if err := os.WriteFile(filepath.Join(out, policy.PolicyFile), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == policy.PolicyFile {
			continue
		}
		if err := os.Symlink(filepath.Join(dir, e.Name()), filepath.Join(out, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// vmIT is a VM driver on this host for the tests that boot real VMs (vm_integration_test.go, linux_integration_test.go),
// with emu-vm taken from the checkout's bin/.
type vmIT struct {
	t   *testing.T
	c   *config.Config
	d   *Driver
	mcp *mcprun.Plan // the MCP gateway plan run gives the session; nil for none
	// hosts are the repo hosts a test gives a repo's sessions of both profiles, by its root, as its [repo] table's
	// allow_llm would (D-182, D-188): the test leaves the owner's policy.toml alone.
	hosts map[string][]proxy.Host
	// docker are the repos, by root, whose sessions get the guest's Docker engine as a [repo] table's docker = true
	// would (D-470), for the same reason, with 1 GiB each for the session and the engine (docker_mem), so the VM stays
	// at 2 GiB whatever the instance's mem.
	docker map[string]bool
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
	if x.docker[root.String()] {
		gib := sys.Mem(sys.GiB)
		o.Docker, o.Mem, o.DockerMem = true, &gib, &gib
		o.Given["--mem"] = true // as the flag: the driver applies the policy again when it sizes the VM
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
	if _, err := x.d.Seed(ctx, idle, driver.SeedSpec{Root: root, Slug: slug, Branch: o.Branch, HomeSeed: seed}); err != nil {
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

// waitStopped waits until emu-vm has stopped clone, whose emu run was just killed: it does when its parent dies.
func (x *vmIT) waitStopped(clone string) {
	x.t.Helper()
	start := time.Now()
	for {
		held, err := lockHeld(clone)
		if err != nil {
			x.t.Fatal(err)
		}
		if !held {
			break
		}
		if time.Since(start) > 2*time.Minute {
			x.t.Fatalf("%s still running %s after emu run was killed", clone, time.Since(start))
		}
		time.Sleep(time.Second)
	}
	x.t.Logf("emu-vm stopped %s %s after emu run's SIGKILL", clone, time.Since(start))
}

// writeTranscripts is a session's shell lines that leave a transcript of each CLI and links planted among them.
const writeTranscripts = `mkdir -p "$HOME/.claude/projects/r" "$HOME/.codex/sessions" "$HOME/.gemini/tmp/r/chats" "$HOME/.omp/agent/sessions"
for f in .claude/projects/r/a.jsonl .codex/sessions/a.jsonl .gemini/tmp/r/chats/a.jsonl .omp/agent/sessions/a.jsonl; do echo said > "$HOME/$f"; done
ln -s /etc/passwd "$HOME/.claude/projects/r/planted.jsonl"; ln -s /etc "$HOME/.codex/archived_sessions"
`

// checkTranscripts checks that slug's archive holds want snapshots, each with the files of writeTranscripts, 0600, and
// neither link (D-562).
func (x *vmIT) checkTranscripts(slug repo.Slug, want int) {
	t := x.t
	t.Helper()
	snaps, err := transcripts.List(x.c, slug)
	if err != nil || len(snaps) != want {
		t.Fatalf("%d snapshots, %v; want %d", len(snaps), err, want)
	}
	for _, s := range snaps {
		if len(s.Files) != 4 || s.LeftOutCount != 2 {
			t.Errorf("snapshot %+v; want the four transcripts and two links left out", s)
		}
		for _, f := range s.Files {
			p := filepath.Join(s.Dir, "home", f.Path)
			fi, err := os.Lstat(p)
			if b, _ := os.ReadFile(p); err != nil || fi.Mode() != 0o600 || string(b) != "said\n" {
				t.Errorf("%s: %v, %v, %q", p, fi, err, b)
			}
		}
	}
}
