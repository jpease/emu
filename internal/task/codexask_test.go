package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A codex task with task_yolo = false in a Linux session is refused to the caller of start and of send, with nothing
// taken, opened or started (D-805). The check is the real one: a repo of no Apple platform runs on a Linux backend on
// either host.
func TestStartAndSendRefuseCodexThatCannotAsk(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	f.policy(t, fmt.Sprintf("machine_cap = 1\n[repo.%q]\ntool = \"codex\"\ntask_yolo = false\n", f.root))
	h := testHost(f.c)
	h.CheckRun = func(root repo.Path, o *driver.RunOptions) error {
		return emu.CheckCodexTask(context.Background(), f.c, root, o)
	}
	spawned := false
	h.Spawn = func(sys.Detached) (int, error) { spawned = true; return 0, errors.New("unexpected") }
	refused := func(what string, err error) {
		t.Helper()
		var r sys.Refusal
		if !errors.As(err, &r) || !strings.Contains(r.What, "task_yolo = true") {
			t.Fatalf("%s: %v; want a refusal that names task_yolo", what, err)
		}
		if spawned {
			t.Fatalf("a refused %s started a runner", what)
		}
		slot, err := machinecap.Take(f.c.HostStateDir, 1, "emu-other task x")
		if err != nil {
			t.Fatalf("a refused %s holds the machine slot: %v", what, err)
		}
		slot.Release()
	}
	refused("start", Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login"}))
	if f.hasTask(t, "fix-login") {
		t.Fatal("a refused start opened a task")
	}

	tk, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, "old"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) {
		cur.Tool, cur.Session, cur.Status.State = "codex", convoID, workspace.TaskImported
	}); err != nil {
		t.Fatal(err)
	}
	refused("send", Send(h, SendOptions{Name: taskName(t, "old"), RepoArg: f.root, Text: "go on"}))
	if s := f.task(t, "old").Status.State; s != workspace.TaskImported {
		t.Errorf("a refused send moved the task to %s", s)
	}
}
