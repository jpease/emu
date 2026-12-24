package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// waited is a repo with tasks one and two running (their runner is this process) and idle ended, and a host whose
// output is the returned buffer.
type waited struct {
	f   fixture
	h   Host
	out *bytes.Buffer
}

func newWaited(t *testing.T) waited {
	t.Helper()
	w := waited{f: newFixture(t, 4), out: &bytes.Buffer{}}
	w.h = testHost(w.f.c)
	w.h.Out = w.out
	w.h.Branches = func(workspace.Task, *importer.Reads) ([]importer.BranchStatus, error) { return nil, nil }
	for _, name := range []string{"one", "two", "idle"} {
		if _, _, err := workspace.OpenTask(w.f.c, repo.Path{Root: w.f.root}, taskName(t, name), nil); err != nil {
			t.Fatal(err)
		}
		w.set(t, name, workspace.TaskStatus{State: workspace.TaskRunning, PID: os.Getpid(), PIDStart: mustStart(t), Deadline: time.Now().Add(time.Hour)})
	}
	w.set(t, "idle", workspace.TaskStatus{State: workspace.TaskEnded, Detail: "done"})
	return w
}

func (w waited) set(t *testing.T, name string, st workspace.TaskStatus) {
	t.Helper()
	if _, err := workspace.UpdateTaskStatus(w.f.c, w.f.task(t, name), func(s *workspace.TaskStatus) { *s = st }); err != nil {
		t.Error(err)
	}
}

// endLater ends task name after 300 ms, while a wait runs.
func (w waited) endLater(t *testing.T, name string) {
	tk := w.f.task(t, name)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = workspace.UpdateTaskStatus(w.f.c, tk, func(s *workspace.TaskStatus) {
			*s = workspace.TaskStatus{State: workspace.TaskEnded, Detail: "done"}
		})
	}()
}

// list runs emu task ls with o on the repo and returns how long it took, its output and its exit status.
func (w waited) list(t *testing.T, o ListOptions) (time.Duration, string, int) {
	t.Helper()
	w.out.Reset()
	o.RepoArg = w.f.root
	start := time.Now()
	err := List(w.h, o)
	took := time.Since(start)
	var ee sys.ExitError
	switch {
	case err == nil:
		return took, w.out.String(), 0
	case errors.As(err, &ee):
		return took, w.out.String(), ee.Code
	}
	t.Fatalf("task ls %+v: %v", o, err)
	return 0, "", 0
}

func waitDoc(t *testing.T, out string) (WaitDoc, map[string]any) {
	t.Helper()
	var d WaitDoc
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("task ls --json is not JSON: %v\n%s", err, out)
	}
	_ = json.Unmarshal([]byte(out), &raw)
	return d, raw
}

func entryStates(d WaitDoc) (names, states []string) {
	for _, e := range d.Tasks {
		names, states = append(names, e.Name), append(states, e.State)
	}
	return names, states
}

// A wait on two running tasks returns as soon as one of them ends, names it in finished and exits 0; without names it
// watches every task that was running, and not one that had already ended.
func TestListWaitReturnsWhenOneOfTwoRunningTasksEnds(t *testing.T) {
	// Serial: endLater ends a task 300ms on, and the wait must have started by then.
	w := newWaited(t)
	w.endLater(t, "two")
	took, out, code := w.list(t, ListOptions{Names: []repo.TaskName{taskName(t, "one"), taskName(t, "two")},
		Wait: sys.Timeout(30 * time.Second), JSON: true})
	d, _ := waitDoc(t, out)
	names, states := entryStates(d)
	if code != 0 || took > 10*time.Second || !slices.Equal(d.Finished, []string{"two"}) || !d.Untrusted ||
		!slices.Equal(names, []string{"one", "two"}) || !slices.Equal(states, []string{"running", "ended"}) {
		t.Errorf("task ls --wait 30s --names one,two = exit %d after %v, %+v; want two finished at once, exit 0", code, took, d)
	}

	w.endLater(t, "one")
	took, out, code = w.list(t, ListOptions{Wait: sys.Timeout(30 * time.Second)})
	if code != 0 || took > 10*time.Second || !strings.HasSuffix(out, "\nfinished: one\n") || !strings.Contains(out, "task idle: ended") {
		t.Errorf("task ls --wait 30s = exit %d after %v:\n%s\nwant every task listed, one finished, exit 0", code, took, out)
	}
}

// The exit status says whether a task finished: 3 when the wait runs out with the watched tasks still running, 4 at
// once when no selected task is queued or running, whatever --state leaves in the list.
func TestListWaitExitStatusSaysWhetherOneFinished(t *testing.T) {
	// Serial: a 1s limit on returning, and endLater's 300ms head start for the wait.
	w := newWaited(t)
	took, out, code := w.list(t, ListOptions{Names: []repo.TaskName{taskName(t, "one")}, Wait: sys.Timeout(time.Second)})
	if code != ExitWaitOver || took < 900*time.Millisecond || took > 5*time.Second ||
		!strings.HasSuffix(out, "\nthe wait ran out after 1s: no task finished\n") || !strings.Contains(out, "task one: running") {
		t.Errorf("task ls --wait 1s on a running task = exit %d after %v:\n%s\nwant exit %d at the limit", code, took, out, ExitWaitOver)
	}

	took, out, code = w.list(t, ListOptions{Names: []repo.TaskName{taskName(t, "idle")}, Wait: sys.Timeout(time.Hour), JSON: true})
	d, raw := waitDoc(t, out)
	if code != ExitNothingToWait || took > time.Second || len(d.Finished) != 0 || raw["finished"] == nil || len(d.Tasks) != 1 {
		t.Errorf("task ls --wait 1h on an ended task = exit %d after %v, %s; want exit %d at once, finished empty",
			code, took, out, ExitNothingToWait)
	}

	w.endLater(t, "two")
	took, out, code = w.list(t, ListOptions{State: workspace.TaskRunning, Wait: sys.Timeout(30 * time.Second), JSON: true})
	d, _ = waitDoc(t, out)
	if names, _ := entryStates(d); code != 0 || took > 10*time.Second || !slices.Equal(d.Finished, []string{"two"}) || !slices.Equal(names, []string{"one"}) {
		t.Errorf("task ls --state running --wait 30s = exit %d after %v, %+v; want two finished though filtered out", code, took, d)
	}
}

// Without --wait, --names only selects: the object has no finished, the exit status is 0 with tasks running, and a
// name the repo lacks is refused before anything is printed.
func TestListNamesWithoutWait(t *testing.T) {
	// Serial: a 1s limit on returning, to tell no wait from a wait.
	w := newWaited(t)
	took, out, code := w.list(t, ListOptions{Names: []repo.TaskName{taskName(t, "idle"), taskName(t, "one")}, JSON: true})
	d, raw := waitDoc(t, out)
	if names, _ := entryStates(d); code != 0 || took > time.Second || !slices.Equal(names, []string{"idle", "one"}) {
		t.Errorf("task ls --names idle,one = exit %d, %+v; want idle and one at once", code, d)
	}
	if _, ok := raw["finished"]; ok {
		t.Errorf("task ls --json without --wait has finished: %s", out)
	}
	for _, wait := range []sys.Timeout{0, sys.Timeout(time.Hour)} {
		w.out.Reset()
		err := List(w.h, ListOptions{RepoArg: w.f.root, Names: []repo.TaskName{taskName(t, "one"), taskName(t, "gone")}, Wait: wait})
		if err == nil || !strings.Contains(err.Error(), "has no task gone") || w.out.Len() != 0 {
			t.Errorf("task ls --names one,gone (wait %v) = %v, %q; want a refusal naming gone, nothing printed", wait, err, w.out)
		}
	}
}

func TestParseNames(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string][]string{"a": {"a"}, "b,a": {"b", "a"}, " a ,\tb\n a": {"a", "b"}} {
		got, err := ParseNames(raw)
		var s []string
		for _, n := range got {
			s = append(s, n.String())
		}
		if err != nil || !slices.Equal(s, want) {
			t.Errorf("ParseNames(%q) = %v, %v; want %v", raw, s, err, want)
		}
	}
	for _, raw := range []string{"", " ,, ", "A", "a;b", "../a", "a/b"} {
		if _, err := ParseNames(raw); err == nil {
			t.Errorf("ParseNames(%q) accepted", raw)
		}
	}
}
