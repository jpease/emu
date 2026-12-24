package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// writePolicy is a config whose policy.toml holds text.
func writePolicy(t *testing.T, text string) *config.Config {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPolicyTool(t *testing.T) {
	t.Parallel()
	claude, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	both := "tool = \"codex\"\n[repo." + strconv.Quote(claude) + "]\ntool = \"claude\"\n"
	for _, tc := range []struct {
		name, policy, repo string
		named, want        tool.Tool
		fails              bool
	}{
		{"named on the command line", both, claude, tool.ToolShell, tool.ToolShell, false},
		{"the repo's", both, claude, "", tool.ToolClaude, false},
		{"the global one", both, "/r/other", "", tool.ToolCodex, false},
		{"none", "", "/r/other", "", "", false},
		{"a file that does not parse", "tool = \n", "/r/other", "", "", true},
	} {
		got, err := policyTool(writePolicy(t, tc.policy), &driver.RunOptions{Tool: tc.named}, tc.repo)
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("%s: %q, %v; want %q, failing %v", tc.name, got, err, tc.want, tc.fails)
		}
	}
}

// noDoctor is a backend that stops a start at its doctor check.
type noDoctor struct{ withDefaults }

func (noDoctor) Doctor(context.Context, repo.Path, sys.Size) error { return errors.New("not ready") }

// A tick that leaves the tool to the policy gets the idle default of that tool: none for claude -p.
func TestRunTickTakesTheIdleDefaultOfThePolicysTool(t *testing.T) {
	root := commitRepo(t, "a.go")
	resolved, err := filepath.EvalSymlinks(root.String())
	if err != nil {
		t.Fatal(err)
	}
	c := writePolicy(t, "[repo."+strconv.Quote(resolved)+"]\ntool = \"claude\"\n")
	b := noDoctor{withDefaults{&fakeBackend{kind: workspace.KindLinuxVM}}}
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{LinuxVM: b} }
	t.Cleanup(func() { hostDrivers = old })
	t.Setenv(ScheduleTickEnv, "1")
	o, err := ParseRun([]string{"--", "-p", "long job"})
	if err != nil {
		t.Fatal(err)
	}
	o.RepoArg = resolved
	if _, err := runRepo(context.Background(), c, o, false); err == nil || err.Error() != "not ready" {
		t.Fatalf("runRepo = %v; want the doctor's refusal", err)
	}
	if o.IdleTimeout != 0 {
		t.Errorf("idle timeout %v, want none for claude -p", o.IdleTimeout)
	}
}
