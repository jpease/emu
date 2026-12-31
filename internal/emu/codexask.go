package emu

import (
	"context"
	"fmt"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// codexStuck is why a codex session that could run no command is refused (D-805).
const codexStuck = "codex could run no command in this session: its own sandbox cannot start in a Linux session, and " +
	"this run cannot ask you to run a command without it"

// codexMayBeStuck reports whether o is a codex session without --yolo that cannot ask for approval
// (tool.CodexCannotAsk). o.Tool "" is the policy's tool, not yet known.
func codexMayBeStuck(o *driver.RunOptions) bool {
	return (o.Tool == "" || o.Tool == tool.ToolCodex) && !o.Yolo && tool.CodexCannotAsk(o.Extra)
}

// codexSandboxFails reports whether codex's own sandbox cannot start in a session on a backend of kind (D-785): the
// Linux VM route, and the container route with no container_runtime.
func codexSandboxFails(c *config.Config, kind workspace.Kind) (bool, error) {
	if kind != workspace.KindContainer || c.ConfigDir == "" {
		return kind != workspace.KindMacOS, nil
	}
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return false, err
	}
	return p.ContainerRuntime == "", nil
}

// refuseStuckCodex refuses o's session of the repo at root on a backend of kind when it is codex, could not ask for
// approval, and codex's sandbox would not start there: every command would fail (D-805). emu widens nothing instead.
func refuseStuckCodex(c *config.Config, o *driver.RunOptions, root string, kind workspace.Kind) error {
	if !codexMayBeStuck(o) {
		return nil
	}
	if fails, err := codexSandboxFails(c, kind); err != nil || !fails {
		return err
	}
	if o.Task {
		return sys.RefuseNoTry(codexStuck + fmt.Sprintf("\n  fix: task_yolo = true in [repo.%q] of policy.toml, or a macOS VM", root))
	}
	return sys.Refuse(codexStuck+"\n  fix: --yolo, or a macOS VM", sys.Rerun("--yolo"))
}

// CheckCodexTask is refuseStuckCodex for a task's session of the repo at root before a runner exists for it, so that
// emu task start and send, and the lead agent's task_start, fail to their caller.
func CheckCodexTask(ctx context.Context, c *config.Config, root repopkg.Path, o *driver.RunOptions) error {
	if !codexMayBeStuck(o) {
		return nil
	}
	d, err := Drivers(c).For(ctx, root, o.ForceLinux)
	if err != nil {
		return err
	}
	return refuseStuckCodex(c, o, root.String(), d.Kind())
}

// CheckScheduledCodex refuses, before emu schedule add installs it, a schedule of runArgs on the repo repoArg names
// whose every run emu run would refuse as refuseStuckCodex does.
func CheckScheduledCodex(ctx context.Context, c *config.Config, repoArg string, runArgs []string) error {
	o, err := ParseRun(runArgs)
	if err != nil || !codexMayBeStuck(o) {
		return err
	}
	root, err := repopkg.ResolveRepo(ctx, repoArg)
	if err != nil {
		return err
	}
	if o.Tool, err = policyTool(c, o, root.String()); err != nil || o.Tool != tool.ToolCodex {
		return err
	}
	d, err := Drivers(c).For(ctx, root, o.ForceLinux)
	if err != nil {
		return err
	}
	if fails, err := codexSandboxFails(c, d.Kind()); err != nil || !fails {
		return err
	}
	return sys.RefuseNoTry(codexStuck + "; no schedule added\n  fix: --yolo among the run arguments after --, or a macOS VM")
}
