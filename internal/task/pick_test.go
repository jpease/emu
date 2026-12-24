package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// pickFixture is a repo whose policy tool is claude and whose owner listed claude on opus and sonnet, codex on gpt-5.2
// and omp on its default model, with a host whose spawn and session are fakes that record what they were given.
type pickFixture struct {
	fixture
	h       Host
	spawned []sys.Detached
	ran     []*driver.RunOptions
}

func newPickFixture(t *testing.T) *pickFixture {
	t.Helper()
	f := &pickFixture{fixture: newFixture(t, flowCap)}
	f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = \"claude\"\n", flowCap, f.root))
	f.h = testHost(f.c)
	f.h.Spawn = func(d sys.Detached) (int, error) { f.spawned = append(f.spawned, d); return os.Getpid(), nil }
	f.h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
		f.ran = append(f.ran, o)
		return 0, "", nil
	}
	f.h.Import = func(workspace.Task) error { return nil }
	f.h.Branches = func(workspace.Task, *importer.Reads) ([]importer.BranchStatus, error) { return nil, nil }
	return f
}

func (f *pickFixture) tasks() string {
	return fmt.Sprintf("[repo.%q.task_tools]\nclaude = [\"opus\", \"sonnet\"]\ncodex = [\"gpt-5.2\"]\nomp = []\n", f.root)
}

// start is emu task start fix-login with the choice (tool, model) and the runner it left, run as the detached process
// would.
func (f *pickFixture) start(t *testing.T, tl tool.Tool, model string) error {
	t.Helper()
	err := Start(f.h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login", Tool: tl, Model: model})
	if err != nil {
		return err
	}
	o, err := ParseRunner(f.spawned[len(f.spawned)-1].Args[3:])
	if err != nil {
		t.Fatal(err)
	}
	o.SlotFD = 0 // the test has no descriptor 3
	return Runner(f.h, o)
}

func newListed(t *testing.T) *pickFixture {
	t.Helper()
	f := newPickFixture(t)
	f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = \"claude\"\n", flowCap, f.root)+f.tasks())
	return f
}

// A lead agent that reads a task's status, result or list entry sees the tool and model it runs on, as emu recorded
// them, and null for a model the owner left at the tool's default: it has nothing else to tell a task a previous
// lead started on another model from its own.
func TestStatusResultAndListNameTheToolAndModelATaskRunsOn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		tool      tool.Tool
		model     string
		wantTool  string
		wantModel any
	}{
		{"model picked", tool.ToolClaude, "sonnet", "claude", "sonnet"},
		{"tool default", tool.ToolCodex, "", "codex", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newListed(t)
			if err := f.start(t, tc.tool, tc.model); err != nil {
				t.Fatal(err)
			}
			name := taskName(t, "fix-login")
			var status, result bytes.Buffer
			f.h.Out = &status
			if err := Status(f.h, ShowOptions{Name: name, RepoArg: f.root, JSON: true}); err != nil {
				t.Fatal(err)
			}
			f.h.Out = &result
			f.h.Report = func(workspace.Task) (importer.ReviewDoc, error) { return importer.ReviewDoc{}, nil }
			f.h.Drafts = func(workspace.Task) (int, error) { return 0, nil }
			f.h.Handoff = func(workspace.Task) ([]byte, error) { return nil, nil }
			if err := Result(f.h, ShowOptions{Name: name, RepoArg: f.root, JSON: true}); err != nil {
				t.Fatal(err)
			}
			rt, _ := repo.SlugOf(repo.Path{Root: f.root})
			listed := f.h.Listing(repo.Path{Root: f.root}, rt, []workspace.Task{f.task(t, "fix-login")}, "", time.Now(), false)
			if len(listed.Tasks) != 1 {
				t.Fatalf("list %+v; want one entry", listed)
			}
			entry, err := json.Marshal(listed.Tasks[0])
			if err != nil {
				t.Fatal(err)
			}
			for label, doc := range map[string][]byte{"status": status.Bytes(), "result": result.Bytes(), "list entry": entry} {
				var got map[string]any
				if err := json.Unmarshal(doc, &got); err != nil {
					t.Fatalf("%s %s: %v", label, doc, err)
				}
				if got["tool"] != tc.wantTool || got["model"] != tc.wantModel {
					t.Errorf("%s has tool %v, model %v; want %s, %v", label, got["tool"], got["model"], tc.wantTool, tc.wantModel)
				}
			}
		})
	}
}

// A start with a listed tool and model runs that tool on that model, through the tool's own flag, and the start's
// record line says so; a start that names neither runs the policy tool on its default.
func TestStartWithAListedToolAndModelRunsThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool  tool.Tool
		model string
		want  []string
	}{
		{"", "", []string{"-p", "fix the login", "--output-format", "stream-json", "--verbose"}},
		{"", "sonnet", []string{"-p", "fix the login", "--output-format", "stream-json", "--verbose", "--model", "sonnet"}},
		{tool.ToolCodex, "gpt-5.2", []string{"exec", "--json", "--model", "gpt-5.2", "--", "fix the login"}},
		{tool.ToolOmp, "", []string{"-p", "--mode", "json", "--", "fix the login"}},
	} {
		t.Run(string(tc.tool)+"/"+tc.model, func(t *testing.T) {
			f := newListed(t)
			if err := f.start(t, tc.tool, tc.model); err != nil {
				t.Fatal(err)
			}
			wantTool := tc.tool
			if wantTool == "" {
				wantTool = tool.ToolClaude
			}
			if len(f.ran) != 1 || f.ran[0].Tool != wantTool || !slices.Equal(f.ran[0].Extra, tc.want) {
				t.Fatalf("session ran %+v; want %s with %q", f.ran, wantTool, tc.want)
			}
			if tk := f.task(t, "fix-login"); tk.Tool != string(wantTool) || tk.Model != tc.model {
				t.Errorf("the task record holds tool %q, model %q; want %s, %q", tk.Tool, tk.Model, wantTool, tc.model)
			}
			parent, _ := repo.SlugOf(repo.Path{Root: f.root})
			evs, err := workspace.ReadRepoSessions(f.c, parent)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evs {
				if e.Event == workspace.EventTask && e.Action == workspace.ActionStart && (e.Tool != string(wantTool) || e.Model != tc.model) {
					t.Errorf("start record %+v; want tool %s, model %q", e, wantTool, tc.model)
				}
			}
		})
	}
}

// A start with a tool or model the owner did not list, a model that is not a short identifier, or any choice where the
// owner listed nothing is refused, and starts nothing: no task, no runner, no session, no slot held.
func TestStartWithAnUnlistedToolOrModelStartsNothing(t *testing.T) {
	// Serial: a slot it releases looks held to a new take while a parallel test forks.
	for _, tc := range []struct {
		name  string
		list  bool
		tool  tool.Tool
		model string
		want  string
	}{
		{"an unlisted model", true, "", "haiku", "not in task_tools"},
		{"a model of another tool", true, tool.ToolCodex, "opus", "not in task_tools"},
		{"an unlisted tool", true, tool.ToolGemini, "", "not in task_tools"},
		{"a model for a tool listed without any", true, tool.ToolOmp, "opus", "default model only"},
		{"a flag as the model", true, "", "--dangerously-skip-permissions", "not a model name"},
		{"no list: a model", false, "", "opus", "no task_tools"},
		{"no list: a tool", false, tool.ToolCodex, "", "no task_tools"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPickFixture(t)
			if tc.list {
				f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = \"claude\"\n", flowCap, f.root)+f.tasks())
			}
			var out bytes.Buffer
			f.h.Out = &out
			err := Start(f.h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login", Tool: tc.tool, Model: tc.model})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("start: %v; want an error containing %q", err, tc.want)
			}
			var r sys.Refusal
			if tc.want != "not a model name" && (!errors.As(err, &r) || r.Try == "") {
				t.Errorf("the refusal %v has no try line", err)
			}
			if f.hasTask(t, "fix-login") || len(f.spawned) > 0 || len(f.ran) > 0 || out.Len() > 0 {
				t.Errorf("a refused start left task %v, %d runners, %d sessions, output %q", f.hasTask(t, "fix-login"), len(f.spawned), len(f.ran), out.String())
			}
			slot, err := machinecap.Take(f.c.HostStateDir, 1, "other", nil)
			if err != nil {
				t.Errorf("a refused start holds the machine slot: %v", err)
			}
			slot.Release()
		})
	}
}

// A task sent text resumes on the model it started on, and the owner dropping that model from the list stops the
// resume.
func TestSendResumesOnTheTasksModel(t *testing.T) {
	t.Parallel()
	f := newListed(t)
	f.h.Session = func(_ context.Context, _ workspace.Task, o *driver.RunOptions) (int, string, error) {
		f.ran = append(f.ran, o)
		_, err := fmt.Fprintf(o.Stdout, "{\"type\":\"result\",\"session_id\":%q}\n", convoID)
		return 0, "", err
	}
	f.h.Handoff = func(workspace.Task) ([]byte, error) { return []byte("Done.\n"), nil }
	if err := f.start(t, tool.ToolClaude, "opus"); err != nil {
		t.Fatal(err)
	}
	if err := Send(f.h, SendOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Text: "and the tests"}); err != nil {
		t.Fatal(err)
	}
	o, err := ParseRunner(f.spawned[len(f.spawned)-1].Args[3:])
	if err != nil || !o.Resume || o.Model != "" {
		t.Fatalf("the resume runner %+v, %v", o, err)
	}
	o.SlotFD = 0
	if err := Runner(f.h, o); err != nil {
		t.Fatal(err)
	}
	want := []string{"-p", "--resume", convoID, "and the tests", "--output-format", "stream-json", "--verbose", "--model", "opus"}
	if len(f.ran) != 2 || !slices.Equal(f.ran[1].Extra, want) {
		t.Fatalf("resumed session ran %+v; want %q", f.ran, want)
	}
	f.policy(t, fmt.Sprintf("machine_cap = %d\n[repo.%q]\ntool = \"claude\"\n[repo.%q.task_tools]\nclaude = [\"sonnet\"]\n", flowCap, f.root, f.root))
	if err := Send(f.h, SendOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Text: "once more"}); err == nil || !strings.Contains(err.Error(), "not in task_tools") {
		t.Errorf("a send after the owner dropped the model: %v", err)
	}
}

// The runner's command line carries a start's choice and parses back to it; a resume carries none. A queued start's
// runner is told to wait for a slot instead of taking one from a descriptor.
func TestRunnerArgsCarryTheChoice(t *testing.T) {
	t.Parallel()
	tk := workspace.Task{Name: taskName(t, "fix-login"), Repo: "/r/app"}
	o, err := ParseRunner(RunnerArgs(tk, RunnerOptions{Prompt: "p", Tool: tool.ToolCodex, Model: "gpt-5.2"})[3:])
	if err != nil || o.Tool != tool.ToolCodex || o.Model != "gpt-5.2" || o.Prompt != "p" || o.SlotFD != slotFD || o.Wait {
		t.Errorf("parsed %+v, %v", o, err)
	}
	o, err = ParseRunner(RunnerArgs(tk, RunnerOptions{Prompt: "p", Wait: true, Model: "gpt-5.2"})[3:])
	if err != nil || !o.Wait || o.SlotFD != 0 || o.Model != "gpt-5.2" || o.Prompt != "p" {
		t.Errorf("queued runner parsed %+v, %v", o, err)
	}
	for _, args := range [][]string{
		{"--model", "--yolo", "fix-login", "/r/app", "p"},
		{"--tool", "vim", "fix-login", "/r/app", "p"},
		{"--tool", "claude", "--resume", "fix-login", "/r/app", "p"},
		{"--wait", "--resume", "fix-login", "/r/app", "p"},
		{"--slot-fd", "3", "--wait", "fix-login", "/r/app", "p"},
	} {
		if _, err := ParseRunner(args); err == nil {
			t.Errorf("runner args %q accepted", args)
		}
	}
}
