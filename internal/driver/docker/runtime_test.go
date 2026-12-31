package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

func runtimeConfig(t *testing.T, policy string) *config.Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Config{ConfigDir: dir, StateDir: t.TempDir(), HostStateDir: t.TempDir(), TmpDir: t.TempDir(), Image: "emu:latest"}
}

// listsRuncOnly is a Docker whose daemon has the default runtimes and no other.
const listsRuncOnly = `case "$*" in
*Runtimes*) echo '{"io.containerd.runc.v2":{"path":"runc"},"runc":{"path":"runc"}}' ;;
*DefaultRuntime*) echo runc ;;
info*) echo '4 8589934592' ;;
version*) echo 29.0.0 ;;
esac
`

// With container_runtime set, a session, a verify run and a helper name it to docker run; without it they name none.
func TestContainersTakeThePolicyRuntime(t *testing.T) {
	if _, child := inFakeDocker(t, listsRuncOnly); !child {
		return
	}
	for text, want := range map[string]string{"": "", "container_runtime = \"runsc\"\n": "runsc"} {
		c := runtimeConfig(t, text)
		rt, err := containerRuntime(c)
		if err != nil || rt != want {
			t.Fatalf("runtime %q, %v; want %q", rt, err, want)
		}
		o := driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}
		p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", containerHost{term: "xterm", pid: 7, runtime: rt})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(p.banner, "runtime=") != (want != "") {
			t.Errorf("policy %q: banner %q", text, p.banner)
		}
		for name, args := range map[string][]string{
			"session": p.args,
			"verify":  inRuntime(rt, verifyArgs(verifyJob(), "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil)),
			"helper":  newHelper(context.Background(), c, helperArgs()).Cmd.Args[1:],
		} {
			at := slices.Index(args, "--runtime")
			if want == "" && at >= 0 || want != "" && (args[0] != "run" || at != 1 || args[2] != want) {
				t.Errorf("policy %q: %s runs %q", text, name, args)
			}
		}
	}
}

// A policy that cannot be read starts no helper: it might name a runtime.
func TestHelperWithoutAReadablePolicy(t *testing.T) {
	dir, child := inFakeDocker(t, listsRuncOnly)
	if !child {
		return
	}
	if err := newHelper(context.Background(), runtimeConfig(t, "container_runtime = 3\n"), helperArgs()).Run(); err == nil {
		t.Error("the helper ran")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Contains(string(b), "run --rm") {
		t.Errorf("docker calls %q", b)
	}
}

// emu run and a verify run refuse a runtime Docker does not list, naming the fix, before anything else starts.
func TestMissingRuntimeRefuses(t *testing.T) {
	dir, child := inFakeDocker(t, listsRuncOnly)
	if !child {
		return
	}
	d := Driver{Config: runtimeConfig(t, "container_runtime = \"runsc\"\n")}
	err := d.Doctor(context.Background(), repo.Path{}, sys.GiB)
	var ref sys.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.What, `"runsc"`) || !strings.Contains(ref.What, "fix: ") ||
		!strings.Contains(ref.What, "io.containerd.runc.v2, runc") {
		t.Errorf("emu run: %v; want a refusal naming the runtime, what Docker has and the fix", err)
	}
	if r := d.Verify(context.Background(), verifyJob()); r.Executed() || !strings.Contains(r.Reason, `"runsc"`) {
		t.Errorf("verify: %+v; want not run, naming the runtime", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Contains(string(b), "run ") || strings.Contains(string(b), "network") {
		t.Errorf("docker calls %q; want nothing started", b)
	}
	if _, err := RuntimeStatus(context.Background(), d.Config); err == nil {
		t.Error("emu doctor finds the runtime")
	}
	if s, err := RuntimeStatus(context.Background(), runtimeConfig(t, "")); err != nil || s != "runc, Docker's default" {
		t.Errorf("without the key: %q, %v", s, err)
	}
	if s, err := RuntimeStatus(context.Background(), runtimeConfig(t, "container_runtime = \"io.containerd.runc.v2\"\n")); err != nil ||
		!strings.HasPrefix(s, "io.containerd.runc.v2") {
		t.Errorf("a listed runtime: %q, %v", s, err)
	}
}
