package task

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// ListOptions is a parsed emu task ls: the repo, the one state to list ("": every state) and the output form.
type ListOptions struct {
	RepoArg string
	State   string
	JSON    bool
}

// states are the states a reader sees (view), in the order docs/design-host-tasks.md section 4.4 gives them.
var states = []string{workspace.TaskQueued, workspace.TaskRunning, workspace.TaskWaiting, workspace.TaskEnded, workspace.TaskImported, workspace.TaskRefused}

// ParseState checks a state filter: "" (every state) or one of the six states.
func ParseState(s string) (string, error) {
	if s != "" && !slices.Contains(states, s) {
		return "", sys.Errorf("unknown task state %q: one of %s", clipArg(s), strings.Join(states, ", "))
	}
	return s, nil
}

// clipArg keeps a caller's argument short and on one line in a message.
func clipArg(s string) string {
	s = sys.SanitizeLine(s)
	if r := []rune(s); len(r) > 32 {
		return string(r[:32]) + "..."
	}
	return s
}

// ListEntry is one task of `emu task ls --json` and of the control surface's task_list (#39): the fields of
// StatusDoc a caller needs to pick the task to look at, with its branches counted and their verify results folded
// into one. Detail is session text (StatusDoc's), so the list that holds the entry is marked untrusted.
type ListEntry struct {
	Name       string     `json:"name"`
	Repo       string     `json:"repo"`
	State      string     `json:"state"`
	Detail     string     `json:"detail"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	DeadlineAt *time.Time `json:"deadline_at"`
	// Branches counts the branches imported from the task's workspace; null when they could not be read.
	Branches *int `json:"branches"`
	// Verify is the verify result of the task's branches taken together: flagged when any branch's tip is flagged,
	// passed when every branch's tip passed, not_run otherwise. null when the task has no branch or its branches
	// could not be read.
	Verify *string  `json:"verify"`
	Notes  []string `json:"notes"`
}

// ListDoc is `emu task ls --json`: the repo's tasks by name.
type ListDoc struct {
	Tasks     []ListEntry `json:"tasks"`
	Untrusted bool        `json:"untrusted"`
}

// List prints every task of the repo, or those in state o.State.
func List(h Host, o ListOptions) error {
	root, parent, err := repoOf(o.RepoArg)
	if err != nil {
		return err
	}
	d := h.Listing(root, workspace.TasksOf(h.C, parent), o.State, time.Now())
	if o.JSON {
		return sys.WriteJSON(h.Out, d)
	}
	_, err = fmt.Fprint(h.Out, d.text())
	return err
}

// Listing is the list of tasks ts of the repo at root, keeping only those in state ("": all) as a reader takes them
// at now. Only the kept tasks' branches are read.
func (h Host) Listing(root repo.Path, ts []workspace.Task, state string, now time.Time) ListDoc {
	d := ListDoc{Tasks: []ListEntry{}, Untrusted: true}
	for _, t := range ts {
		st, detail, _, _ := view(t, now)
		if state != "" && st != state {
			continue
		}
		e := ListEntry{Name: t.Name.String(), Repo: root.String(), State: st, Detail: sys.SanitizeLine(detail),
			StartedAt: t.Created.UTC(), UpdatedAt: utcOrNil(t.Status.Updated), Notes: []string{}}
		if st == workspace.TaskRunning {
			e.DeadlineAt = utcOrNil(t.Status.Deadline)
		}
		if bs, err := h.Branches(t); err != nil {
			e.Notes = append(e.Notes, "the task's branches could not be read: "+sys.SanitizeLine(err.Error()))
		} else {
			n := len(bs)
			e.Branches, e.Verify = &n, verifyOf(bs)
		}
		d.Tasks = append(d.Tasks, e)
	}
	return d
}

// verifyOf folds the verify results of a task's branches into one (ListEntry.Verify); nil for no branch.
func verifyOf(bs []importer.BranchStatus) *string {
	if len(bs) == 0 {
		return nil
	}
	v := importer.VerifyPassed
	for _, b := range bs {
		switch b.Verify {
		case importer.VerifyFlagged:
			v = importer.VerifyFlagged
			return &v
		case importer.VerifyPassed:
		default:
			v = importer.VerifyNotRun
		}
	}
	return &v
}

func (d ListDoc) text() string {
	if len(d.Tasks) == 0 {
		return "no tasks\n"
	}
	var out, details strings.Builder
	for _, e := range d.Tasks {
		fmt.Fprintf(&out, "task %s: %s, started %s", e.Name, e.State, e.StartedAt.Format(time.RFC3339))
		if e.DeadlineAt != nil {
			fmt.Fprintf(&out, ", deadline %s", e.DeadlineAt.Format(time.RFC3339))
		}
		switch {
		case e.Branches == nil:
		case e.Verify == nil:
			fmt.Fprintf(&out, ", %s", branchCount(*e.Branches))
		default:
			fmt.Fprintf(&out, ", %s, verify %s", branchCount(*e.Branches), strings.ReplaceAll(*e.Verify, "_", " "))
		}
		out.WriteString("\n")
		if e.Detail != "" {
			fmt.Fprintf(&details, "task %s: %s\n", e.Name, e.Detail)
		}
	}
	out.WriteString(sessionText("TASK DETAILS", details.String()))
	for _, e := range d.Tasks {
		for _, n := range e.Notes {
			fmt.Fprintf(&out, "note: task %s: %s\n", e.Name, n)
		}
	}
	return out.String()
}

func branchCount(n int) string {
	if n == 1 {
		return "1 branch"
	}
	return fmt.Sprintf("%d branches", n)
}
