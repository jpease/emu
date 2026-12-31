package emu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A codex run that cannot ask for approval is refused where codex's own sandbox cannot start (D-805), and nowhere
// else: resolveRun is before the workspace lock, the slot, the clone and the container.
func TestResolveRunRefusesCodexThatCannotAsk(t *testing.T) {
	t.Parallel()
	// Resolved, as runRepo does: a [repo] table matches the path with its symlinks followed.
	root, err := repo.ResolveRepo(context.Background(), commitRepo(t, "a.go").String())
	if err != nil {
		t.Fatal(err)
	}
	const linux, box, mac = workspace.KindLinuxVM, workspace.KindContainer, workspace.KindMacOS
	for _, tc := range []struct {
		name    string
		kind    workspace.Kind
		global  string
		args    []string
		refused bool
	}{
		{"exec on the Linux VM route", linux, "", []string{"codex", "--", "exec", "fix"}, true},
		{"exec in a container", box, "", []string{"codex", "--", "exec", "fix"}, true},
		{"the policy's tool", box, "", []string{"--", "review"}, true},
		{"-a never", linux, "", []string{"codex", "--", "-a", "never"}, true},
		{"exec under container_runtime", box, "container_runtime = \"runsc\"\n", []string{"codex", "--", "exec", "fix"}, false},
		{"exec on the macOS VM route", mac, "", []string{"codex", "--", "exec", "fix"}, false},
		{"--yolo", linux, "", []string{"--yolo", "codex", "--", "exec", "fix"}, false},
		{"interactive codex", linux, "", []string{"codex"}, false},
		{"the owner's bypass flag", linux, "", []string{"codex", "--", "exec", "-s", "danger-full-access", "fix"}, false},
		{"another tool", linux, "", []string{"claude", "--", "-p", "exec"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
			text := tc.global + fmt.Sprintf("[repo.%q]\ntool = \"codex\"\n", root.String())
			if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			o, err := ParseRun(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			_, err = resolveRun(context.Background(), c, o, root, withDefaults{&fakeBackend{kind: tc.kind}})
			var r sys.Refusal
			switch {
			case !tc.refused && err != nil:
				t.Fatalf("resolveRun refused: %v", err)
			case tc.refused && (!errors.As(err, &r) || !strings.Contains(r.What, "--yolo") || !strings.Contains(r.Try, "--yolo")):
				t.Fatalf("resolveRun = %v; want a refusal that names --yolo", err)
			}
		})
	}
}

// A task's refusal names task_yolo, which no caller sets, in the repo's table.
func TestResolveRunRefusesCodexTaskWithoutYolo(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, "a.go")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	p := taskPolicy(t, root.String(), "", "tool = \"codex\"\ntask_yolo = false\n")
	table := fmt.Sprintf("task_yolo = true in [repo.%q]", root.String())
	first, err := TaskOptions(p, root.String(), "fix it", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ResumeOptions(p, root.String(), "codex", "", "01a23847-d94f-7631-8ed8-264fea168fcd", "more", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []*driver.RunOptions{first, next} {
		_, err := resolveRun(context.Background(), c, o, root, withDefaults{&fakeBackend{kind: workspace.KindLinuxVM}})
		if err == nil || !strings.Contains(err.Error(), table) {
			t.Errorf("resolveRun(%q) = %v; want a refusal that names %s", o.Extra, err, table)
		}
	}
}

// emu schedule add refuses the run every tick of which emu run would refuse.
func TestCheckScheduledCodex(t *testing.T) {
	root := commitRepo(t, "a.go")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	text := fmt.Sprintf("[repo.%q]\ntool = \"codex\"\n", root.String())
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry {
		return driver.Registry{LinuxVM: withDefaults{&fakeBackend{kind: workspace.KindLinuxVM}}}
	}
	t.Cleanup(func() { hostDrivers = old })
	err := CheckScheduledCodex(context.Background(), c, root.String(), []string{"--", "exec", "fix"})
	if err == nil || !strings.Contains(err.Error(), "--yolo") {
		t.Errorf("a schedule of codex exec: %v; want a refusal that names --yolo", err)
	}
	for _, args := range [][]string{{"--yolo", "--", "exec", "fix"}, {"claude", "--", "-p", "fix"}} {
		if err := CheckScheduledCodex(context.Background(), c, root.String(), args); err != nil {
			t.Errorf("CheckScheduledCodex(%q) = %v", args, err)
		}
	}
}
