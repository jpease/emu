package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// notes collects what a runner of flow f notifies. keys is the policy above the repo table, table inside it.
func notesOf(t *testing.T, f *flow, keys, table string) *[]string {
	t.Helper()
	f.policy(t, fmt.Sprintf("machine_cap = %d\n%s[repo.%q]\ntool = \"claude\"\n%s", flowCap, keys, f.root, table))
	notes := &[]string{}
	f.h.Notify = func(title, body string) error {
		*notes = append(*notes, title+" | "+body)
		return nil
	}
	return notes
}

const askNote = "## Questions\n- Which database?\n"

// ends drives a runner of flow f to each of the four states.
var ends = []struct {
	state string
	want  string
	set   func(f *flow)
}{
	{workspace.TaskWaiting, "emu task send fix-login", func(f *flow) { f.note = askNote }},
	{workspace.TaskImported, "imported", func(*flow) {}},
	{workspace.TaskRefused, "emu import --task fix-login", func(f *flow) {
		f.h.Import = func(workspace.Task) error { return sys.Errorf("blocked") }
	}},
	{workspace.TaskEnded, "ended", func(f *flow) {
		f.h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) { return 2, "", nil }
	}},
}

// With task_notify on, each state a runner records notifies once, quiet hours or not; with it off, none does; a repo's
// value wins over the global one either way.
func TestRunnerNotifiesEachRecordedState(t *testing.T) {
	t.Parallel()
	for _, pol := range []struct {
		name, keys, table string
		on                bool
	}{
		{"unset", "", "", false},
		{"global", "task_notify = true\nquiet = \"00:00-23:59\"\n", "", true},
		{"repo", "", "task_notify = true\n", true},
		{"repo disables", "task_notify = true\n", "task_notify = false\n", false},
		{"repo enables", "task_notify = false\n", "task_notify = true\n", true},
	} {
		for _, end := range ends {
			t.Run(pol.name+"/"+end.state, func(t *testing.T) {
				f := newFlow(t, tool.ToolClaude)
				notes := notesOf(t, f, pol.keys, pol.table)
				end.set(f)
				_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
				if s := f.status(t); s.State != end.state {
					t.Fatalf("state %+v, want %s", s, end.state)
				}
				if !pol.on {
					if len(*notes) != 0 {
						t.Errorf("notified %q with the key off", *notes)
					}
					return
				}
				if len(*notes) != 1 || !strings.HasPrefix((*notes)[0], "emu task fix-login | app: ") || !strings.Contains((*notes)[0], end.want) {
					t.Errorf("notified %q; want one, naming %q", *notes, end.want)
				}
			})
		}
	}
}

// A waiting notification says when the waiting cap runs out.
func TestWaitingNotificationNamesTheCap(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	notes := notesOf(t, f, "task_notify = true\n", "")
	f.note = askNote
	f.start(t)
	until := f.status(t).Updated.Add(workspace.WaitingCap).Local().Format("15:04")
	if len(*notes) != 1 || !strings.Contains((*notes)[0], "until "+until) {
		t.Errorf("notified %q; want the cap's end %s", *notes, until)
	}
}

func TestACancelledTaskDoesNotNotify(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		rc   int
		// during is true for a cancel that arrives while the session runs, false for one before it.
		during bool
		// reading is true for a cancel that arrives while the runner reads the handoff note.
		reading bool
	}{{"before the session", 0, false, false}, {"during the session", 143, true, false}, {"during a clean session", 0, true, false},
		{"while the note is read", 0, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlow(t, tool.ToolClaude)
			notes := notesOf(t, f, "task_notify = true\n", "")
			cancel := func() {
				if _, err := workspace.UpdateTaskStatus(f.c, f.task(t, "fix-login"), func(s *workspace.TaskStatus) { s.Cancel = true }); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.during && !tc.reading {
				cancel()
			}
			f.h.Session = func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
				if !tc.reading {
					cancel()
				}
				return tc.rc, "", nil
			}
			f.h.Handoff = func(workspace.Task) ([]byte, error) {
				if tc.reading {
					cancel()
				}
				return []byte(askNote), nil
			}
			_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
			if len(*notes) != 0 {
				t.Errorf("a cancelled task notified %q (%+v)", *notes, f.status(t))
			}
		})
	}
}

// A cancel that arrives during the import leaves the task imported; the owner stopped it, so nothing notifies.
func TestACancelDuringTheImportDoesNotNotify(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	notes := notesOf(t, f, "task_notify = true\n", "")
	f.h.Import = func(tk workspace.Task) error {
		_, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { s.Cancel = true })
		return err
	}
	f.start(t)
	if len(*notes) != 0 {
		t.Errorf("notified %q", *notes)
	}
}

// Nothing a session wrote reaches the title or body: not its handoff note, a branch name, its output or the provider's
// error, nor an error that quotes them.
func TestNotificationsCarryNoSessionText(t *testing.T) {
	t.Parallel()
	const evil = "EVIL-session-text"
	output := `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"` + convoID +
		`","result":"API Error: 429 ` + evil + `"}` + "\n"
	say := func(rc int, err error) func(context.Context, workspace.Task, *driver.RunOptions) (int, string, error) {
		return func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
			_, _ = o.Stdout.Write([]byte(output))
			return rc, "", err
		}
	}
	for _, tc := range []struct {
		name string
		set  func(f *flow)
	}{
		{"waiting", func(f *flow) { f.note = askNote + evil + "\n" }},
		{"refused", func(f *flow) {
			f.h.Import = func(workspace.Task) error { return sys.Errorf("branch %s is blocked", evil) }
		}},
		{"ended", func(f *flow) { f.h.Session = say(1, nil) }},
		{"never started", func(f *flow) { f.h.Session = say(0, sys.Errorf("%s", evil)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlow(t, tool.ToolClaude)
			notes := notesOf(t, f, "task_notify = true\n", "")
			tc.set(f)
			_ = Runner(f.h, RunnerOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "add the table"})
			if len(*notes) != 1 || strings.Contains((*notes)[0], evil) {
				t.Errorf("notified %q", *notes)
			}
		})
	}
}

// A task a lead agent started notifies from the runner start spawned for it.
func TestALeadStartedTaskNotifies(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	notes := notesOf(t, f, "task_notify = true\n", "")
	err := Start(f.h, StartOptions{Name: taskName(t, "from-lead"), RepoArg: f.root, Prompt: "add the table", Surface: workspace.SurfaceControl})
	if err != nil {
		t.Fatal(err)
	}
	if len(*notes) != 0 {
		t.Fatalf("start itself notified %q", *notes)
	}
	d := f.spawned[0]
	o, err := ParseRunner(d.Args[slices.Index(d.Args, "runner")+1:])
	if err != nil {
		t.Fatal(err)
	}
	o.SlotFD = 0 // the test has no descriptor 3
	if err := Runner(f.h, o); err != nil {
		t.Fatal(err)
	}
	if len(*notes) != 1 || !strings.HasPrefix((*notes)[0], "emu task from-lead | app: imported") {
		t.Errorf("notified %q", *notes)
	}
}

func TestAFailedNotificationChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	notesOf(t, f, "task_notify = true\n", "")
	f.h.Notify = func(string, string) error { return errors.New("osascript: no display") }
	f.start(t)
	s := f.status(t)
	if s.State != workspace.TaskImported || s.Detail != "" || time.Since(s.Updated) > time.Minute {
		t.Errorf("status %+v", s)
	}
	if !strings.Contains(f.out.String(), "notification failed: osascript: no display") {
		t.Errorf("runner log:\n%s", f.out.String())
	}
}
