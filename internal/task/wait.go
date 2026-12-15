package task

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// WaitPoll is how often a wait on tasks reads their records again (D-168, D-190); a state change shows within one
// poll.
const WaitPoll = 250 * time.Millisecond

// WaitDoc is a list after a wait on several tasks: the control surface's task_list (#39) and emu task ls --wait (#53,
// D-260). It is ListDoc and the selected tasks the wait saw finish.
type WaitDoc struct {
	ListDoc
	// Finished names each selected task that was queued or running when the wait began and is neither now; empty
	// without a wait, when none was queued or running, and when the wait ran out.
	Finished []string `json:"finished"`
}

// ParseNames reads a list of task names separated by commas or white space, each kept once in the order given. A list
// with no name, or a word that is no task name, is refused.
func ParseNames(raw string) ([]repo.TaskName, error) {
	words := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(words) == 0 {
		return nil, sys.RefuseNoTry("the list names no task: give task names separated by commas or spaces, or leave it out for every task")
	}
	var out []repo.TaskName
	for _, w := range words {
		n, err := repo.ParseTaskName(w)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// ListWait is the list of the repo's tasks that names selects (nil: every task), in state ("": every state), after
// waiting up to wait for one of them that was queued or running when the call began to finish (Active); root is the
// repo and parent its slug. It also returns how many tasks the wait watched: 0 when none of the selected tasks was
// queued or running, so there was nothing to wait for and it answered at once. hide leaves the tasks the conflict
// check cannot place out of the list (Listing; emu task ls without --all or --names, #98).
//
// The wait watches every selected task whatever state filters, so a task that finished is named in Finished even
// when the filter leaves it out of the list. Each look reads the repo's task records again, every WaitPoll; their
// branches are read once, for the answer. Every name must exist when the call begins; a record removed during the
// wait counts as finished (finishedOf).
func (h Host) ListWait(root repo.Path, parent repo.Slug, names []repo.TaskName, state string, wait time.Duration, hide bool) (WaitDoc, int, error) {
	deadline := time.Now().Add(wait)
	var watched []repo.TaskName
	for first := true; ; first = false {
		now := time.Now()
		ts, err := h.selectTasks(root, parent, names, first)
		if err != nil {
			return WaitDoc{}, 0, err
		}
		if first {
			watched = activeOf(ts, now)
		}
		done := finishedOf(ts, watched, now)
		left := time.Until(deadline)
		if len(done) > 0 || len(watched) == 0 || left <= 0 {
			return WaitDoc{ListDoc: h.Listing(root, parent, ts, state, now, hide), Finished: done}, len(watched), nil
		}
		time.Sleep(min(WaitPoll, left))
	}
}

// selectTasks is the repo's tasks, by name: every one for nil names, else those names lists. With strict, each
// listed name must be one the repo has; without it (a later look of a wait) a name whose record was removed since is
// left out, so finishedOf reports it instead of the call failing.
func (h Host) selectTasks(root repo.Path, parent repo.Slug, names []repo.TaskName, strict bool) ([]workspace.Task, error) {
	ts := workspace.TasksOf(h.C, parent)
	if names == nil {
		return ts, nil
	}
	for _, n := range names {
		if strict && !slices.ContainsFunc(ts, func(t workspace.Task) bool { return t.Name == n }) {
			return nil, sys.RefuseNoTry(fmt.Sprintf("%s has no task %s", root, n))
		}
	}
	return slices.DeleteFunc(ts, func(t workspace.Task) bool { return !slices.Contains(names, t.Name) }), nil
}

// activeOf is the names of the tasks of ts that are queued or running at now, as a reader takes them.
func activeOf(ts []workspace.Task, now time.Time) []repo.TaskName {
	var out []repo.TaskName
	for _, t := range ts {
		if Active(StateAt(t, now)) {
			out = append(out, t.Name)
		}
	}
	return out
}

// finishedOf is the names of watched whose task in ts is no longer queued or running at now; a task that is gone from
// ts (its record was removed during the wait, whether or not names listed it) counts as finished too, so a wait never
// outlasts what it watches.
func finishedOf(ts []workspace.Task, watched []repo.TaskName, now time.Time) []string {
	out := []string{}
	for _, n := range watched {
		i := slices.IndexFunc(ts, func(t workspace.Task) bool { return t.Name == n })
		if i < 0 || !Active(StateAt(ts[i], now)) {
			out = append(out, n.String())
		}
	}
	return out
}

// waitText is the line emu task ls --wait prints after the list: which tasks finished, or why none did. Task names
// are emu's own checked names, so the line is no session text.
func (d WaitDoc) waitText(watched int, wait sys.Timeout) string {
	switch {
	case len(d.Finished) > 0:
		return "finished: " + strings.Join(d.Finished, ", ") + "\n"
	case watched == 0:
		return "nothing to wait for: no selected task is queued or running\n"
	}
	return fmt.Sprintf("the wait ran out after %s: no task finished\n", wait)
}
