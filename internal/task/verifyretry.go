package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// resumption is a session the runner starts next on a task whose import it flagged (task_verify_retries, D-624): the
// task as moved back to running, and the options that resume its conversation on the failure.
type resumption struct {
	task workspace.Task
	opts *driver.RunOptions
}

// verifyRetry is the resumption a flagged verify result of the import that just ended gives task t, read after its
// session; nil when the repo's task_verify_retries is used up, nothing the agent can fix was flagged, or the task was
// cancelled. A fault of its own is logged and gives none, as the import stands.
func (h Host) verifyRetry(t workspace.Task, root repo.Path) *resumption {
	r, err := h.planVerifyRetry(t, root)
	if err != nil {
		h.log(t, "the failed verify was not sent back to the agent: "+err.Error())
		return nil
	}
	return r
}

func (h Host) planVerifyRetry(t workspace.Task, root repo.Path) (*resumption, error) {
	p, err := h.Policy()
	if err != nil {
		return nil, err
	}
	limit := p.TaskVerifyRetries(root.String())
	if h.verifyRetries >= limit {
		return nil, nil
	}
	rep, err := h.Report(t)
	if err != nil {
		return nil, err
	}
	failed, snapshots, err := flaggedWork(t, rep.Branches)
	for _, b := range snapshots {
		h.log(t, "branch "+b.Branch+": its failed verify is not sent back, as it is a snapshot of uncommitted or stashed changes")
	}
	if err != nil || len(failed) == 0 {
		return nil, err
	}
	if t.Session == "" {
		return nil, errors.New("its session printed no conversation id")
	}
	opts, err := emu.ResumeOptions(p, root.String(), tool.Tool(t.Tool), t.Model, t.Session, verifyRetryText(failed), t.Issues)
	if err != nil {
		return nil, err
	}
	raw, err := h.Handoff(t)
	if err != nil {
		return nil, fmt.Errorf("cannot read the handoff note: %w", err)
	}
	// In one write with the check for a cancel, so that no reader sees the task imported in between, and a cancel is
	// either seen here or stops the next session.
	detail := fmt.Sprintf("resuming the conversation on the failed verify (retry %d of %d)", h.verifyRetries+1, limit)
	now, moved := time.Now().UTC().Truncate(time.Second), false
	t, err = workspace.UpdateTask(h.C, t, func(cur *workspace.Task) {
		if cur.Status.Cancel {
			return
		}
		cur.BeginSend(ghctx.NoteDigest(raw), now)
		cur.Status = workspace.TaskStatus{State: workspace.TaskRunning, PID: cur.Status.PID, PIDStart: cur.Status.PIDStart, Detail: detail, Updated: now}
		moved = true
	})
	if err != nil || !moved {
		return nil, err
	}
	h.log(t, detail)
	return &resumption{task: t, opts: opts}, nil
}

// flaggedWork is the branches of bs, the import report of task t, that verify flagged and that hold work of the task
// still to land. Flagged snapshots of uncommitted or stashed changes are returned apart: the export makes them again,
// so the agent cannot fix them on their branch. The error says why the agent cannot fix a flag among the others.
func flaggedWork(t workspace.Task, bs []importer.BranchDoc) (failed, snapshots []importer.BranchDoc, err error) {
	work, _ := splitSeeded(t, bs, docBranch)
	failed = slices.DeleteFunc(work, func(b importer.BranchDoc) bool {
		if b.VerifyResult != importer.VerifyFlagged || b.State == importer.StateLanded || b.State == importer.StatePushed {
			return true
		}
		if importer.IsSnapshot(b.Ref) {
			snapshots = append(snapshots, b)
			return true
		}
		return false
	})
	for _, b := range failed {
		if why := b.Verify.NotTheAgents(); why != "" {
			return nil, snapshots, fmt.Errorf("branch %s: %s", b.Branch, why)
		}
	}
	return failed, snapshots, nil
}

// The limits that keep verifyRetryText within emu.MaxPromptBytes.
const (
	maxRetryBranches = 4
	maxRetryOutput   = 8 << 10 // of each branch's output
)

// verifyRetryText is what the resumed agent is told of failed, the branches verify flagged: the command, how it ended
// and the end of its output.
func verifyRetryText(failed []importer.BranchDoc) string {
	var b strings.Builder
	b.WriteString("emu imported your work and ran the repo's verify command on it in a clean clone. It failed.\n")
	for _, d := range failed[:min(maxRetryBranches, len(failed))] {
		v := d.Verify
		fmt.Fprintf(&b, "\nBranch %s at %s: `%s` %s.\n", d.Branch, shortSHA(d.Commit), sys.SanitizeLine(v.Command), v.Outcome())
		if v.Base != nil && (v.Base.State == "failed" || v.Base.State == "timed_out") {
			b.WriteString("It fails on the commit the branch started from too.\n")
		}
		out := tail(strings.TrimRight(v.Output, "\n"), maxRetryOutput)
		if out == "" {
			b.WriteString("It printed nothing.\n")
			continue
		}
		b.WriteString("The end of its output:\n\n" + out + "\n")
	}
	if n := len(failed) - maxRetryBranches; n > 0 {
		fmt.Fprintf(&b, "\n%d more branches failed.\n", n)
	}
	b.WriteString("\nFix the cause and commit on the same branch. emu then imports the work and runs the command again.\n")
	return b.String()
}

// tail is the last n bytes of s at most, cut between characters.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}
