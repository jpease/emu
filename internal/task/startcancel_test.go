package task

import (
	"context"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// A cancel that arrives after start opened the task and before its runner is recorded cancels it: that runner starts
// no session, and another start of the name does not start it either.
func TestACancelBeforeAStartsRunnerIsRecordedCancelsTheTask(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	f := newFixture(t, 1)
	h := testHost(f.c)
	sessions := 0
	h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
		sessions++
		return 0, "", nil
	}
	var spawned []sys.Detached
	h.Spawn = func(d sys.Detached) (int, error) {
		spawned = append(spawned, d)
		if err := Cancel(h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root}); err != nil {
			t.Error(err)
		}
		return 0, nil // no process: the runner runs below
	}
	start := func() {
		t.Helper()
		if err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"}); err != nil {
			t.Fatal(err)
		}
	}
	start()
	o, err := ParseRunner(spawned[0].Args[3:])
	if err != nil {
		t.Fatal(err)
	}
	o.SlotFD = 0 // the test has no descriptor 3
	if err := Runner(h, o); err == nil || sessions != 0 {
		t.Errorf("the runner of the cancelled start: %v, %d sessions; want no session", err, sessions)
	}
	if s := f.task(t, "fix-login").Status; s.State != workspace.TaskEnded || !s.Cancel {
		t.Errorf("after the cancel: %+v; want ended, cancelled", s)
	}
	start()
	if len(spawned) != 1 {
		t.Errorf("%d runners after starting the cancelled task's name again; want the first only", len(spawned))
	}
}
