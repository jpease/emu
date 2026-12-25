package task

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// baseFlow is a flow whose task's first session ended and was imported, with host branch rebased and a fake reset
// that records each call in order with the sessions.
func baseFlow(t *testing.T) (f *flow, rebased string, calls *[]string) {
	t.Helper()
	f = newFlow(t, tool.ToolClaude)
	f.start(t)
	if st := f.status(t); st.State != workspace.TaskImported {
		t.Fatalf("after the first session %+v; want imported", st)
	}
	gitRun(t, f.root, "commit", "-q", "--allow-empty", "-m", "rebased work")
	gitRun(t, f.root, "branch", "rebased")
	rebased = branchCommit(repo.Path{Root: f.root}, "rebased")
	calls = &[]string{}
	f.h.Reset = func(tk workspace.Task, base repo.BranchName) (string, error) {
		*calls = append(*calls, "reset "+base.Name)
		return rebased, nil
	}
	session := f.h.Session
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		*calls = append(*calls, "session")
		return session(ctx, tk, o)
	}
	return f, rebased, calls
}

func (f *flow) sendBase(t *testing.T, text, base string) error {
	t.Helper()
	b, err := repo.ParseBranchName(base)
	if err != nil {
		t.Fatal(err)
	}
	return Send(f.h, SendOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Text: text, Base: &b})
}

// A send with --base to an imported task hands the branch to the runner, which resets the workspace before the
// resumed session starts and records the branch and its commit, which then counts as a seed; the session record
// names the branch.
func TestSendBaseResetsTheWorkspaceBeforeTheResume(t *testing.T) {
	t.Parallel()
	f, rebased, calls := baseFlow(t)
	if err := f.sendBase(t, "go on from the rebased branch", "rebased"); err != nil {
		t.Fatal(err)
	}
	want := []string{"--slot-fd", "3", "--resume", "--base", "rebased", "fix-login", f.root, "go on from the rebased branch"}
	if got := f.spawned[0].Args[3:]; !slices.Equal(got, want) {
		t.Fatalf("runner spawned as %q; want %q", got, want)
	}
	if err := f.runResumed(t); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*calls, []string{"reset rebased", "session"}) {
		t.Errorf("calls = %q; want the reset, then the session", *calls)
	}
	tk := f.task(t, "fix-login")
	if tk.ResetBase != "rebased" || tk.ResetSeed != rebased || !tk.AtSeed(rebased) || tk.Status.State != workspace.TaskImported {
		t.Errorf("task after the resume = %+v; want reset to rebased at %s, imported", tk, rebased)
	}
	if n := len(f.cv.turns); n != 2 || f.cv.turns[1] != "go on from the rebased branch" {
		t.Errorf("turns = %q; want the text resumed", f.cv.turns)
	}
	raw, err := os.ReadFile(workspace.SessionsPath(f.c))
	if err != nil || !strings.Contains(string(raw), `"base":"rebased"`) {
		t.Errorf("the session record %s, %v; want the send's base", raw, err)
	}
}

// A reset that fails leaves the task imported, its work as it was, with a detail that says the text was not delivered,
// so a send with --base may try again; nothing is recorded as reset.
func TestSendBaseResetFailureLeavesTheTaskImported(t *testing.T) {
	t.Parallel()
	f, _, calls := baseFlow(t)
	f.h.Reset = func(workspace.Task, repo.BranchName) (string, error) {
		*calls = append(*calls, "reset")
		return "", errors.New("the workspace is in use")
	}
	notes := notesOf(t, f, "task_notify = true\n", "")
	f.note = askNote
	if _, err := workspace.UpdateTask(f.c, f.task(t, "fix-login"), func(tk *workspace.Task) { tk.NoteCancel(workspace.SurfaceTerminal) }); err != nil {
		t.Fatal(err)
	}
	if err := f.sendBase(t, "go on", "rebased"); err != nil {
		t.Fatal(err)
	}
	if err := f.runResumed(t); err == nil {
		t.Fatal("the runner reported no error for a failed reset")
	}
	tk := f.task(t, "fix-login")
	if !slices.Equal(*calls, []string{"reset"}) || tk.ResetSeed != "" || tk.Status.State != workspace.TaskImported ||
		tk.Status.Detail != "the text sent was not delivered: cannot reset the workspace to host branch rebased: the workspace is in use" {
		t.Errorf("calls %q, task %+v; want the task imported again, not reset, its session not run", *calls, tk)
	}
	if out := f.result(t); !strings.Contains(out, "Which database?") || !tk.OwnerCancelled() {
		t.Errorf("after the failed reset: owner cancelled %v, result:\n%s", tk.OwnerCancelled(), out)
	}
	if len(*notes) != 1 || !strings.Contains((*notes)[0], "not delivered") {
		t.Errorf("notified %q; want one saying the text was not delivered", *notes)
	}
	if err := f.sendBase(t, "go on", "rebased"); err != nil {
		t.Errorf("a send after the failed reset: %v; want it sent again", err)
	}
}

// --base is refused, sending nothing, for a branch the host repo lacks and for a task whose work is not imported.
func TestSendBaseRefusals(t *testing.T) {
	t.Parallel()
	f, _, _ := baseFlow(t)
	err := f.sendBase(t, "go on", "nowhere")
	var r sys.Refusal
	if !errors.As(err, &r) || !strings.Contains(r.What, "has no branch nowhere") {
		t.Errorf("send --base to a missing branch: %v", err)
	}
	if _, err := workspace.UpdateTask(f.c, f.task(t, "fix-login"), func(tk *workspace.Task) {
		tk.Status = workspace.TaskStatus{State: workspace.TaskWaiting, Updated: tk.Status.Updated}
	}); err != nil {
		t.Fatal(err)
	}
	err = f.sendBase(t, "go on", "rebased")
	if !errors.As(err, &r) || !strings.Contains(r.What, "is waiting") || !strings.Contains(r.What, "not imported") ||
		!strings.HasPrefix(r.Try, "emu import --task fix-login") {
		t.Errorf("send --base to a waiting task: %v; want a refusal naming the owner's import", err)
	}
	if len(f.spawned) != 0 {
		t.Errorf("a refused send spawned %d runners", len(f.spawned))
	}
}

// --base goes through send's own gate first and then narrows it to an imported task (D-280, D-300): a task send
// refuses keeps that refusal, an ended task send continues (a session that exited non-zero or was cancelled, a resumed
// session that never started) is refused with the owner's import as the way on, while allowed_actions still offer the
// send, which goes through without --base.
func TestSendBaseNarrowsTheSendGateToAnImportedTask(t *testing.T) {
	t.Parallel()
	exit1, exit143 := 1, 143
	for _, tc := range []struct {
		name    string
		st      workspace.TaskStatus
		again   retry
		actions []string
		want    string // the refusal of a send with --base
		plain   bool   // a send without --base goes through
	}{
		{"a session that exited non-zero", workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the session exited 1; nothing imported", Exit: &exit1},
			retryResume, []string{"send", "import"}, "task fix-login's session exited 1, so nothing of it was imported; nothing sent\n  --base would leave behind", true},
		{"a resumed session that never started", workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the session did not start", Exit: &exit1, StartFailed: true},
			retrySend, []string{"send", "import"}, "task fix-login is ended; nothing sent\n  --base would leave behind", true},
		{"a session cancelled after it exited non-zero", workspace.TaskStatus{State: workspace.TaskEnded, Detail: "cancelled (emu task cancel)", Exit: &exit143, Cancel: true},
			retryResume, []string{"send", "import"}, "task fix-login was cancelled, so its session's work was not imported; nothing sent\n  --base would leave behind", true},
		{"a runner that died", workspace.TaskStatus{State: workspace.TaskEnded, Detail: "the task's runner exited without recording an end"},
			retryNone, []string{"import"}, "task fix-login cannot take a send", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, calls := baseFlow(t)
			tc.st.Updated = time.Now().UTC().Truncate(time.Second)
			if _, err := workspace.UpdateTask(f.c, f.task(t, "fix-login"), func(tk *workspace.Task) { tk.Status = tc.st }); err != nil {
				t.Fatal(err)
			}
			if got := retryOf(f.task(t, "fix-login"), time.Now()); got != tc.again {
				t.Fatalf("retryOf = %v; want %v", got, tc.again)
			}
			f.out.Reset()
			if err := Status(f.h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, JSON: true}); err != nil {
				t.Fatal(err)
			}
			var doc StatusDoc
			if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, a := range doc.AllowedActions {
				got = append(got, a.Action)
				if strings.Contains(a.Command, "--base") {
					t.Errorf("allowed action %q carries --base", a.Command)
				}
			}
			if !slices.Equal(got, tc.actions) {
				t.Errorf("allowed_actions %q; want %q", got, tc.actions)
			}
			err := f.sendBase(t, "go on", "rebased")
			var r sys.Refusal
			if !errors.As(err, &r) || !strings.Contains(r.What, tc.want) || !strings.HasPrefix(r.Try, "emu import --task fix-login") {
				t.Errorf("send --base: %v; want a refusal %q naming the owner's import", err, tc.want)
			}
			if len(f.spawned) != 0 || f.task(t, "fix-login").Status.State != workspace.TaskEnded {
				t.Fatalf("a refused send --base spawned %d runners, left %+v", len(f.spawned), f.task(t, "fix-login").Status)
			}
			if err := f.send(t, "go on"); (err == nil) != tc.plain {
				t.Fatalf("send without --base: %v; want accepted %v", err, tc.plain)
			}
			if !tc.plain {
				return
			}
			if err := f.runResumed(t); err != nil {
				t.Fatal(err)
			}
			if tk := f.task(t, "fix-login"); len(*calls) != 1 || (*calls)[0] != "session" || tk.ResetSeed != "" || tk.Status.State != workspace.TaskImported {
				t.Errorf("calls %q, task %+v; want the session continued on its own work, no reset", *calls, tk)
			}
		})
	}
}

// The runner's --base comes only after --resume and parses back to the branch.
func TestRunnerArgsCarryTheBase(t *testing.T) {
	t.Parallel()
	tk := workspace.Task{Name: taskName(t, "fix-login"), Repo: "/r/app"}
	b := repo.BranchName{Name: "rebased"}
	o, err := ParseRunner(RunnerArgs(tk, RunnerOptions{Prompt: "p", Resume: true, Base: &b})[3:])
	if err != nil || !o.Resume || o.Base == nil || o.Base.Name != "rebased" || o.Prompt != "p" {
		t.Errorf("parsed %+v, %v", o, err)
	}
	for _, args := range [][]string{
		{"--slot-fd", "3", "--base", "main", "fix-login", "/r/app", "p"},
		{"--slot-fd", "3", "--resume", "--base", "-x", "fix-login", "/r/app", "p"},
	} {
		if _, err := ParseRunner(args); err == nil {
			t.Errorf("runner args %q accepted", args)
		}
	}
}
