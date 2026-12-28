package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// verdict is the import report of a task's branch feat whose verify run ended in state with exit.
func verdict(result, state string, exit int, output string) importer.BranchDoc {
	return importer.BranchDoc{Branch: "feat", Commit: strings.Repeat("a", 40), State: importer.StateImported, VerifyResult: result,
		Verify: importer.VerifyDoc{State: state, Command: "just check", Exit: &exit, TimedOut: state == "timed_out", Output: output}}
}

// retryFlow is a flow whose policy allows retries verify retries and whose imports report verdicts in turn, the last
// one again once they run out.
func retryFlow(t *testing.T, tl tool.Tool, retries int, verdicts ...importer.BranchDoc) *flow {
	t.Helper()
	f := newFlow(t, tl)
	f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = %q\nverify = \"just check\"\ntask_verify_retries = %d\n", flowCap, f.root, tl, retries))
	f.h.Report = func(workspace.Task) (importer.ReviewDoc, error) {
		return importer.ReviewDoc{Branches: []importer.BranchDoc{verdicts[min(f.imports, len(verdicts))-1]}}, nil
	}
	return f
}

// A failing gate with one retry resumes the conversation once, with the command, its exit status and its output. A
// second failure leaves the branch flagged and the task imported; the owner is told once.
func TestVerifyRetryResumesOnceThenLeavesTheFlag(t *testing.T) {
	t.Parallel()
	f := retryFlow(t, tool.ToolClaude, 1, verdict(importer.VerifyFlagged, "failed", 3, "--- FAIL: TestLogin\n"))
	f.policy(t, fmt.Sprintf("machine_cap = %d\ntask_notify = true\n[repo.%q]\ntool = \"claude\"\nverify = \"just check\"\ntask_verify_retries = 1\n", flowCap, f.root))
	told := 0
	f.h.Notify = func(string, string) error { told++; return nil }
	f.start(t)
	if len(f.cv.turns) != 2 || f.imports != 2 {
		t.Fatalf("%d sessions and %d imports; want 2 of each\n%q", len(f.cv.turns), f.imports, f.cv.turns)
	}
	for _, want := range []string{"feat", "`just check` exited 3", "--- FAIL: TestLogin"} {
		if !strings.Contains(f.cv.turns[1], want) {
			t.Errorf("the resume lacks %q:\n%s", want, f.cv.turns[1])
		}
	}
	if s := f.status(t); s.State != workspace.TaskImported || s.PID != 0 || told != 1 {
		t.Errorf("after the retries: %+v, %d notifications; want imported and one", s, told)
	}
}

// A retry that passes ends the retries, whatever is left of them.
func TestVerifyRetryStopsOnAPass(t *testing.T) {
	t.Parallel()
	f := retryFlow(t, tool.ToolClaude, 3, verdict(importer.VerifyFlagged, "timed_out", 1, ""), verdict("passed", "passed", 0, ""))
	f.start(t)
	if len(f.cv.turns) != 2 || f.imports != 2 || !strings.Contains(f.cv.turns[1], "`just check` ran into its time limit") {
		t.Errorf("%d imports, turns %q", f.imports, f.cv.turns)
	}
}

// No session is resumed without the key, after a pass, for a gate that could not start or whose dependency fetches
// failed, on a branch that holds none of the task's work, or on a tool emu does not resume.
func TestNoVerifyRetry(t *testing.T) {
	t.Parallel()
	failed := verdict(importer.VerifyFlagged, "failed", 1, "x")
	fetch := failed
	fetch.Verify.FetchErrors = 2
	landed := failed
	landed.State = importer.StateLanded
	for name, tc := range map[string]struct {
		retries int
		doc     importer.BranchDoc
		tool    tool.Tool
		seeded  bool
	}{
		"default":            {0, failed, tool.ToolClaude, false},
		"passed":             {2, verdict("passed", "passed", 0, ""), tool.ToolClaude, false},
		"not run":            {2, verdict(importer.VerifyNotRun, "not_run", 0, ""), tool.ToolClaude, false},
		"could not start":    {2, verdict(importer.VerifyFlagged, "could_not_start", 125, ""), tool.ToolClaude, false},
		"registry failure":   {2, fetch, tool.ToolClaude, false},
		"landed":             {2, landed, tool.ToolClaude, false},
		"no work on it":      {2, failed, tool.ToolClaude, true},
		"no resumable agent": {2, failed, tool.ToolGemini, false},
	} {
		f := retryFlow(t, tc.tool, tc.retries, tc.doc)
		if tc.tool == tool.ToolGemini {
			f.h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) { return 0, "", nil }
		}
		if tc.seeded {
			f.h.Import = func(tk workspace.Task) error {
				f.imports++
				_, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) { cur.Seed = tc.doc.Commit })
				return err
			}
		}
		f.start(t)
		if s := f.status(t); f.imports != 1 || s.State != workspace.TaskImported {
			t.Errorf("%s: %d imports, %+v; want one import and no resume", name, f.imports, s)
		}
	}
}

// A flagged snapshot of uncommitted or stashed changes is not sent back, as the export makes it again from what the
// session leaves. The log says so.
func TestNoVerifyRetryForASnapshot(t *testing.T) {
	t.Parallel()
	// The last has a reason of its own, which does not stand in for the snapshot's.
	for name, fetchErrs := range map[string]int{"emu-stash/0": 0, "emu-wip-export": 0, "emu-wip-worktree/w": 1} {
		snapshot := verdict(importer.VerifyFlagged, "failed", 1, "x")
		snapshot.Branch, snapshot.Ref = name, name
		snapshot.Verify.FetchErrors = fetchErrs
		f := retryFlow(t, tool.ToolClaude, 2, snapshot)
		f.h.Report = func(workspace.Task) (importer.ReviewDoc, error) {
			return importer.ReviewDoc{Branches: []importer.BranchDoc{verdict("passed", "passed", 0, ""), snapshot}}, nil
		}
		f.start(t)
		want := "branch " + name + ": its failed verify is not sent back, as it is a snapshot of uncommitted or stashed changes"
		if f.imports != 1 || len(f.cv.turns) != 1 || !strings.Contains(f.out.String(), want) {
			t.Errorf("%s: %d imports, %d sessions, log %s", name, f.imports, len(f.cv.turns), f.out.String())
		}
	}
}

// A cancel that arrives during the gate stops the retry: the task stays imported.
func TestCancelDuringTheGateStopsTheRetry(t *testing.T) {
	t.Parallel()
	f := retryFlow(t, tool.ToolClaude, 2, verdict(importer.VerifyFlagged, "failed", 1, "x"))
	f.h.Import = func(tk workspace.Task) error {
		f.imports++
		_, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.Cancel = true })
		return err
	}
	f.start(t)
	if len(f.cv.turns) != 1 || f.status(t).State != workspace.TaskImported {
		t.Errorf("turns %q, %+v; want one session and the import kept", f.cv.turns, f.status(t))
	}
}

// A report that cannot be read, like any other fault of the retry's own, leaves the import as it is.
func TestVerifyRetryFaultKeepsTheImport(t *testing.T) {
	t.Parallel()
	f := retryFlow(t, tool.ToolClaude, 1, verdict(importer.VerifyFlagged, "failed", 1, "x"))
	f.h.Report = func(workspace.Task) (importer.ReviewDoc, error) { return importer.ReviewDoc{}, errors.New("no git") }
	f.start(t)
	if s := f.status(t); f.imports != 1 || s.State != workspace.TaskImported || !strings.Contains(f.out.String(), "no git") {
		t.Errorf("%d imports, %+v, log %s", f.imports, s, f.out.String())
	}
}

// The text fits one argument however many branches failed and however much they printed.
func TestVerifyRetryTextIsBounded(t *testing.T) {
	t.Parallel()
	var many []importer.BranchDoc
	for range 12 {
		many = append(many, verdict(importer.VerifyFlagged, "failed", 1, strings.Repeat("é", 20<<10)+"\nlast line\n"))
	}
	text := verifyRetryText(many)
	if len(text) > 48<<10 || strings.Count(text, "last line") != maxRetryBranches || !strings.Contains(text, "8 more branches failed") {
		t.Errorf("%d bytes, %d outputs:\n%.300s", len(text), strings.Count(text, "last line"), text)
	}
	if strings.ContainsRune(text, '\uFFFD') || strings.ToValidUTF8(text, "") != text {
		t.Error("the cut split a character")
	}
}
