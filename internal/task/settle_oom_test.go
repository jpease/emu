package task

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// A reader polling the task never sees it ended without the guest's memory kill (#236): the kill is written in the
// same update that settles the session.
func TestGuestOOMIsRecordedWithTheEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 4)
	h := testHost(f.c)
	const want = "the guest kernel killed 1 process for memory (oxlint)"
	for i := range 40 {
		name := fmt.Sprintf("oom-%d", i)
		if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, name), nil); err != nil {
			t.Fatal(err)
		}
		tk := f.task(t, name)
		if _, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.State = workspace.TaskRunning }); err != nil {
			t.Fatal(err)
		}
		var stop, bad atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				if cur, ok := workspace.FindTask(f.c, tk.Parent, tk.Name); ok && cur.Status.State == workspace.TaskEnded && cur.Status.GuestOOM == "" {
					bad.Store(true)
				}
			}
		}()
		rc := 1
		_, _ = h.afterSession(tk, repo.Path{Root: f.root}, &driver.RunOptions{GuestOOM: want}, rc, "", tool.Failure{}, nil)
		stop.Store(true)
		wg.Wait()
		if got := f.task(t, name).Status; got.State != workspace.TaskEnded || got.GuestOOM != want {
			t.Fatalf("status = %+v", got)
		}
		if bad.Load() {
			t.Fatal("a reader saw the task ended without guest_oom")
		}
	}
}
