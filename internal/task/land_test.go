package task

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// emu land with no --branch takes from the tasks every branch it may land, with the task's issues and finish time,
// and leaves out, each with its reason, a landed branch, one still at its task's seed, one another task's branch
// holds, every branch of a running task, and a flagged branch whose base passed; a flagged branch whose base failed
// too is taken, still flagged.
func TestLandableLeavesOutWhatIsNotReady(t *testing.T) {
	t.Parallel()
	r := newConflictRepo(t)
	x := r.commit(t, r.base, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	host := r.commit(t, r.base, map[string]string{"other.txt": "a\nB\nc\n"})
	gitRun(t, r.root, "reset", "-q", "--hard", host)
	y := r.commit(t, host, map[string]string{"shared.txt": "ONE\ntwo\nthree\nfour\nfive\n"})
	seed := r.commit(t, r.base, map[string]string{"w.txt": "w\n"})
	flaky := r.commit(t, host, map[string]string{"f.txt": "f\n"})
	env := r.commit(t, host, map[string]string{"e.txt": "e\n"})
	busy := r.commit(t, host, map[string]string{"z.txt": "z\n"})
	finished := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(tk workspace.Task, d time.Duration, issues ...int) {
		if _, err := workspace.UpdateTask(r.c, tk, func(cur *workspace.Task) {
			cur.Status.Updated, cur.Issues = finished.Add(d), issues
			if cur.Name.String() == "idle" {
				cur.Seed = seed
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	at(r.task(t, "alpha", imported(), map[string]string{"x": x}), time.Hour, 205)
	at(r.task(t, "beta", imported(), map[string]string{"y": y}), 0)
	at(r.task(t, "idle", imported(), map[string]string{"w": seed}), 0)
	at(r.task(t, "old", imported(), map[string]string{"done": r.base}), 0)
	at(r.task(t, "flaky", imported(), map[string]string{"f": flaky}), 0)
	at(r.task(t, "envfail", imported(), map[string]string{"e": env}), 2*time.Hour)
	r.task(t, "busy", workspace.TaskStatus{State: workspace.TaskRunning, PID: os.Getpid(), PIDStart: mustStart(t), Deadline: time.Now().Add(time.Hour)},
		map[string]string{"z": busy})
	read := r.h.Branches
	r.h.Branches = func(tk workspace.Task, reads *importer.Reads) ([]importer.BranchStatus, error) {
		bs, err := read(tk, reads)
		for i := range bs {
			switch tk.Name.String() {
			case "flaky":
				bs[i].Verify, bs[i].VerifyBase = importer.VerifyFlagged, "passed"
			case "envfail":
				bs[i].Verify, bs[i].VerifyBase = importer.VerifyFlagged, "failed"
			}
		}
		return bs, err
	}

	l, err := r.h.Landable(repo.Path{Root: r.root}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range l.Candidates {
		got = append(got, c.Task+"/"+c.Branch)
	}
	slices.Sort(got)
	if strings.Join(got, " ") != "alpha/x envfail/e" {
		t.Errorf("candidates = %q; want alpha's x and envfail's e", got)
	}
	for _, c := range l.Candidates {
		if c.Task == "alpha" && (c.Commit != x || !slices.Equal(c.Issues, []int{205}) || !c.Finished.Equal(finished.Add(time.Hour))) {
			t.Errorf("alpha's candidate = %+v; want its tip, its issues and when it finished", c)
		}
	}
	reasons := map[string]string{}
	for _, o := range l.LeftOut {
		reasons[o.Task+"/"+o.Branch] = o.Reason
		if !o.Untrusted || o.Detail == "" {
			t.Errorf("left out %+v: want a detail, marked untrusted", o)
		}
		if o.Reason == importer.LeftSuperseded && !strings.Contains(o.Detail, "task alpha branch x") {
			t.Errorf("superseded detail = %q; want the branch that holds it", o.Detail)
		}
	}
	want := map[string]string{"beta/y": importer.LeftSuperseded, "idle/w": importer.LeftUnchanged, "old/done": importer.LeftLanded,
		"flaky/f": importer.LeftBasePassed, "busy/z": importer.LeftRunning}
	for k, v := range want {
		if reasons[k] != v {
			t.Errorf("%s left out as %q; want %q (all: %v)", k, reasons[k], v, reasons)
		}
	}
	if len(reasons) != len(want) {
		t.Errorf("left out %v; want exactly %v", reasons, want)
	}
}
