package taskctl

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/workspace"
)

// With the cap full, task_start refuses unless wait is "true": then the task is queued, the waits treat it as not
// finished, task_list's wait names it once it is no longer queued, and task_cancel takes it off the queue, stopping its
// runner. Any other value of wait is refused.
func TestTaskStartWaitQueuesAndTheWaitsWaitItOut(t *testing.T) {
	f := newFixture(t, true)
	for i := range 4 { // the fixture's machine_cap
		s, err := machinecap.Take(f.c.HostStateDir, 4, "emu-other schedule tick", nil)
		if err != nil {
			t.Fatalf("slot %d: %v", i, err)
		}
		t.Cleanup(s.Release)
	}
	cl := f.dial(t)
	cl.initialize()
	if res := cl.call("task_start", `{"name":"full","prompt":"p"}`); !res.isError || !strings.Contains(fmt.Sprint(res.doc["error"]), "--wait queues it") {
		t.Fatalf("task_start on a full cap = %+v; want refused", res)
	}
	for _, bad := range []string{`"yes"`, `"True"`, `""`, `true`} {
		if res := cl.call("task_start", `{"name":"bad","prompt":"p","wait":`+bad+`}`); !res.isError {
			t.Errorf("wait %s accepted: %v", bad, res.doc)
		}
	}
	doc := cl.ok("task_start", `{"name":"later","prompt":"p","wait":"true"}`)
	if at(doc, "status", "state") != "queued" || len(f.runners()) != 1 || !slices.Contains(f.runners()[0], "--wait") {
		t.Fatalf("task_start with wait = %v, runners %q; want queued and a runner told to wait", doc, f.runners())
	}
	acts, _ := at(doc, "status", "allowed_actions").([]any)
	if len(acts) != 1 || at(acts[0], "action") != "cancel" {
		t.Errorf("a queued task offers %v; want cancel alone", acts)
	}
	tk, _ := workspace.FindTask(f.c, f.parent, mustName(t, "later"))
	runner := tk.Status
	if !runner.Live() {
		t.Fatalf("the queued task %+v has no live runner recorded", runner)
	}

	start := time.Now()
	if st := cl.ok("task_status", `{"name":"later","wait_seconds":"1"}`); st["state"] != "queued" || time.Since(start) < 900*time.Millisecond {
		t.Errorf("task_status waited %v and says %v; want the full second, still queued", time.Since(start), st["state"])
	}
	setState := func(state string) {
		t.Helper()
		if _, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.State = state }); err != nil {
			t.Fatal(err)
		}
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		setState(workspace.TaskRunning)
	}()
	if _, _, finished := listed(cl.ok("task_list", `{"wait_seconds":"2"}`)); len(finished) != 0 {
		t.Errorf("task_list named %v finished when the task went from queued to running", finished)
	}
	setState(workspace.TaskQueued)
	cancelled := cl.ok("task_cancel", `{"name":"later"}`)
	if at(cancelled, "status", "state") != "ended" || !strings.Contains(fmt.Sprint(at(cancelled, "status", "detail")), "while queued") {
		t.Errorf("task_cancel of a queued task = %v; want it ended while queued", cancelled)
	}
	if runner.Live() {
		t.Errorf("the queued runner %+v is still alive after task_cancel", runner)
	}
}
