package task

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// cancelMidTurn runs the task's first session, which a cancel stops once session has run: the runner sees the mark
// mark leaves on the record and a tool that SIGTERM ended.
func (f *flow) cancelMidTurn(t *testing.T, session func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error), mark func(*workspace.Task)) {
	t.Helper()
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		if _, _, err := session(ctx, tk, o); err != nil {
			return 0, "", err
		}
		_, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) { cur.Status.Cancel = true; mark(cur) })
		return 143, "", err
	}
	f.start(t)
	f.h.Session = f.cv.session
}

func cancelledBy(by workspace.Surface) func(*workspace.Task) {
	return func(cur *workspace.Task) { cur.NoteCancel(by) }
}

func (f *flow) sendFrom(t *testing.T, by workspace.Surface, text string) error {
	t.Helper()
	return Send(f.h, SendOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Text: text, Surface: by})
}

// offers is whether allowed_actions, read from surface by, list send, in the status and the result alike.
func (f *flow) offers(t *testing.T, by workspace.Surface) bool {
	t.Helper()
	h := f.h
	h.Report = func(workspace.Task) (importer.ReviewDoc, error) { return importer.ReviewDoc{}, nil }
	h.Drafts = func(workspace.Task) (int, error) { return 0, nil }
	var got [2]bool
	for i, show := range []func(Host, ShowOptions) error{Status, Result} {
		f.out.Reset()
		if err := show(h, ShowOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, JSON: true, Surface: by}); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Actions []sys.Action `json:"allowed_actions"`
		}
		if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		got[i] = slices.ContainsFunc(doc.Actions, func(a sys.Action) bool { return a.Action == "send" })
	}
	if got[0] != got[1] {
		t.Errorf("status offers send %v, result %v", got[0], got[1])
	}
	return got[0]
}

// A task cancelled mid-turn is resumed with the text sent, on the conversation its session printed before it was
// stopped, and its clean end imports as any task's does.
func TestSendResumesACancelledTask(t *testing.T) {
	t.Parallel()
	for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolOmp} {
		t.Run(string(tl), func(t *testing.T) {
			f := newFlow(t, tl)
			f.cancelMidTurn(t, f.cv.session, cancelledBy(workspace.SurfaceControl))
			if s := f.status(t); s.State != workspace.TaskEnded || !s.Cancel || f.imports != 0 {
				t.Fatalf("after the cancel: %+v, %d imports; want ended, cancelled, nothing imported", s, f.imports)
			}
			if !f.offers(t, workspace.SurfaceControl) || !f.offers(t, workspace.SurfaceTerminal) {
				t.Error("send of a task the lead cancelled is not offered on both surfaces")
			}
			if err := f.sendFrom(t, workspace.SurfaceControl, "use postgres"); err != nil {
				t.Fatal(err)
			}
			if err := f.runResumed(t); err != nil {
				t.Fatal(err)
			}
			if s := f.status(t); s.State != workspace.TaskImported || s.Cancel || f.imports != 1 || !slices.Equal(f.cv.turns, []string{"add the table", "use postgres"}) {
				t.Errorf("after the send: %+v, %d imports, turns %q; want the one conversation continued and imported", s, f.imports, f.cv.turns)
			}
		})
	}
}

// Only the owner resumes a task the owner cancelled, and a cancel the record does not attribute counts as the owner's.
// A send that starts no runner leaves the owner's hold in place.
func TestTheOwnersCancelHoldsAgainstTheControlSurface(t *testing.T) {
	t.Parallel()
	for name, mark := range map[string]func(*workspace.Task){
		"cancelled at a terminal":       cancelledBy(workspace.SurfaceTerminal),
		"cancelled by an older emu":     func(*workspace.Task) {},
		"cancelled by both, lead last":  func(cur *workspace.Task) { cur.NoteCancel(""); cur.NoteCancel(workspace.SurfaceControl) },
		"cancelled by both, owner last": func(cur *workspace.Task) { cur.NoteCancel(workspace.SurfaceControl); cur.NoteCancel("") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlow(t, tool.ToolClaude)
			f.cancelMidTurn(t, f.cv.session, mark)
			held := func() {
				t.Helper()
				err := f.sendFrom(t, workspace.SurfaceControl, "go on")
				if err == nil || !strings.Contains(err.Error(), "the owner cancelled task fix-login") || len(f.spawned) != 0 || f.offers(t, workspace.SurfaceControl) {
					t.Errorf("send from the control surface: %v, %d runners; want refused and not offered", err, len(f.spawned))
				}
			}
			held()
			spawn := f.h.Spawn
			f.h.Spawn = func(sys.Detached) (int, error) { return 0, errors.New("no runner") }
			if err := f.send(t, "go on"); err == nil {
				t.Fatal("a send whose runner did not start returned no error")
			}
			f.h.Spawn = spawn
			held()
			if !f.offers(t, workspace.SurfaceTerminal) {
				t.Error("the owner is not offered send")
			}
			if err := f.send(t, "go on"); err != nil || len(f.spawned) != 1 {
				t.Errorf("the owner's send: %v, %d runners; want a resuming runner", err, len(f.spawned))
			}
		})
	}
}

// The owner's cancel of a task the lead had already cancelled stops nothing, and still takes the lead's send away.
func TestTheOwnersCancelAfterTheLeadsTakesTheHold(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.note = "## Questions\n- Which key?\n"
	f.start(t)
	cancel := func(by workspace.Surface) {
		t.Helper()
		if err := Cancel(f.h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Surface: by}); err != nil {
			t.Fatal(err)
		}
	}
	cancel(workspace.SurfaceControl)
	if !f.offers(t, workspace.SurfaceControl) {
		t.Fatal("send of a waiting task the lead cancelled is not offered to it")
	}
	f.out.Reset()
	cancel(workspace.SurfaceTerminal)
	if !strings.Contains(f.out.String(), "only you can continue it") {
		t.Errorf("the owner's cancel printed %q", f.out.String())
	}
	if err := f.sendFrom(t, workspace.SurfaceControl, "go on"); err == nil || f.offers(t, workspace.SurfaceControl) {
		t.Errorf("send from the control surface after the owner's cancel: %v; want refused and not offered", err)
	}
}

// A cancelled task with nothing to resume is refused and not offered, on either surface: gemini, whose conversation emu
// does not resume, and a session stopped before it printed its conversation id.
func TestACancelledTaskWithNoConversationIsNotResumed(t *testing.T) {
	t.Parallel()
	silent := func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) { return 0, "", nil }
	for tl, want := range map[tool.Tool]string{tool.ToolGemini: "does not resume a gemini conversation", tool.ToolClaude: "no conversation id"} {
		f := newFlow(t, tl)
		f.cancelMidTurn(t, silent, cancelledBy(workspace.SurfaceControl))
		for _, by := range []workspace.Surface{workspace.SurfaceControl, workspace.SurfaceTerminal} {
			if err := f.sendFrom(t, by, "go on"); err == nil || !strings.Contains(err.Error(), want) || len(f.spawned) != 0 || f.offers(t, by) {
				t.Errorf("%s from %s: %v, %d runners; want refused (%q) and not offered", tl, by, err, len(f.spawned), want)
			}
		}
	}
}

// A cancel that arrives after send moved the task to running and before its runner is recorded cancels it: that
// runner starts no session, and who may resume the task follows from who cancelled it, as for any cancel.
func TestACancelBeforeASendsRunnerIsRecordedCancelsTheTask(t *testing.T) {
	t.Parallel()
	for _, by := range []workspace.Surface{workspace.SurfaceControl, workspace.SurfaceTerminal} {
		t.Run(string(by), func(t *testing.T) {
			f := newFlow(t, tool.ToolClaude)
			f.note = "## Questions\n- Which key?\n"
			f.start(t)
			spawn := f.h.Spawn
			f.h.Spawn = func(d sys.Detached) (int, error) {
				if err := Cancel(f.h, CancelOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Surface: by}); err != nil {
					t.Error(err)
				}
				return spawn(d)
			}
			if err := f.send(t, "use postgres"); err != nil {
				t.Fatal(err)
			}
			f.h.Spawn = spawn
			if err := f.runResumed(t); err == nil || len(f.cv.turns) != 1 {
				t.Errorf("the runner of the cancelled send: %v, turns %q; want no session", err, f.cv.turns)
			}
			if s := f.status(t); s.State != workspace.TaskEnded || !s.Cancel {
				t.Fatalf("after the cancel: %+v; want ended, cancelled", s)
			}
			if got := f.offers(t, workspace.SurfaceControl); got != (by == workspace.SurfaceControl) {
				t.Errorf("send offered to the control surface: %v after a cancel from %s", got, by)
			}
			if err := f.send(t, "go on"); err != nil {
				t.Errorf("the owner's send: %v", err)
			}
		})
	}
}

// A cancel that lands while the runner reads the handoff note ends the task, whether the note asks or not.
func TestACancelWhileTheNoteIsReadEndsTheTask(t *testing.T) {
	t.Parallel()
	for _, note := range []string{askNote, "done\n"} {
		f := newFlow(t, tool.ToolClaude)
		f.h.Handoff = func(tk workspace.Task) ([]byte, error) {
			_, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) {
				cur.Status.Cancel = true
				cur.NoteCancel(workspace.SurfaceTerminal)
			})
			return []byte(note), err
		}
		f.start(t)
		if s := f.status(t); s.State != workspace.TaskEnded || !s.Cancel || f.imports != 0 {
			t.Errorf("note %q: %+v, %d imports; want ended, cancelled, none", note, s, f.imports)
		}
	}
}

// A cancel that lands between the runner's last check and its write of waiting ends the task too.
func TestAWaitOverACancelEndsTheTask(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	tk, err := workspace.UpdateTask(f.c, f.task(t, "fix-login"), func(cur *workspace.Task) {
		cur.Status = workspace.TaskStatus{State: workspace.TaskRunning, Cancel: true}
	})
	if err != nil {
		t.Fatal(err)
	}
	const oom = "the guest kernel killed 1 process"
	f.h.wait(tk, 0, oom)
	if s := f.status(t); s.State != workspace.TaskEnded || !s.Cancel || s.Exit == nil || *s.Exit != 0 || s.GuestOOM != oom {
		t.Errorf("%+v; want ended, cancelled, exit status 0, the memory kill kept", s)
	}
}
