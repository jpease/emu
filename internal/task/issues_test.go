package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// vis is a host gh that knows the tracker's visibility and a bare issue by an author of no known association, so a
// public tracker's rule on who wrote the text refuses it.
type vis string

func (v vis) Run(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	switch {
	case len(args) >= 2 && args[0] == "repo" && args[1] == "view":
		return []byte(`{"visibility":"` + string(v) + `"}`), nil
	case len(args) >= 5 && args[0] == "issue" && args[1] == "view":
		return []byte(fmt.Sprintf(`{"number":%s,"title":"t","url":"https://github.com/%s/issues/%s"}`, args[2], args[4], args[2])), nil
	case len(args) >= 2 && args[0] == "api" && strings.HasPrefix(args[1], "repos/"):
		return []byte("NONE"), nil
	}
	return nil, errors.New("unexpected gh call: " + strings.Join(args, " "))
}

// withTracker gives h the real early check of a task's issues, on a host gh that says the tracker is visibility.
func withTracker(h Host, visibility string) Host {
	h.CheckIssues = func(p *policy.Policy, root string, issues []int) error {
		return emu.CheckTaskIssues(context.Background(), h.C, p, root, issues, vis(visibility))
	}
	return h
}

func (f fixture) trackerPolicy(t *testing.T, extra string) {
	t.Helper()
	f.policy(t, fmt.Sprintf("machine_cap = 4\n[repo.%q]\ntool = \"claude\"\n%s", f.root, extra))
}

// start names the issues of the repo's tracker and is refused at once, before a task or a runner exists, when the
// repo has no issues_repo, when the tracker is public and the task runs on dev without the owner's allowance, or when
// the list is over the cap or names an issue twice; an accepted start records the numbers (never text) in the task and
// on its start line.
func TestStartWithIssuesIsRefusedEarlyOrRecordsTheNumbers(t *testing.T) {
	t.Parallel()
	over := make([]int, ghctx.MaxTaskIssues+1)
	for i := range over {
		over[i] = i + 1
	}
	for _, tc := range []struct {
		name    string
		policy  string
		vis     string
		issues  []int
		refused string // "" for a start that runs
	}{
		{"llm", "issues_repo = \"acme/tracker\"\n", "PUBLIC", []int{187, 197}, ""},
		{"no issues_repo", "", "PRIVATE", []int{187}, "issues_repo"},
		{"dev public", "issues_repo = \"acme/tracker\"\ntask_net = \"dev\"\n", "PUBLIC", []int{187}, "is public"},
		{"dev unknown visibility", "issues_repo = \"acme/tracker\"\ntask_net = \"dev\"\n", "", []int{187}, "treated as public"},
		{"dev public allowed", "issues_repo = \"acme/tracker\"\ntask_net = \"dev\"\nallow_public_tracker = true\n", "PUBLIC", []int{187}, ""},
		{"dev private", "issues_repo = \"acme/tracker\"\ntask_net = \"dev\"\n", "PRIVATE", []int{187}, ""},
		{"a duplicate", "issues_repo = \"acme/tracker\"\n", "PRIVATE", []int{4, 4}, "named twice"},
		{"over the cap", "issues_repo = \"acme/tracker\"\n", "PRIVATE", over, "at most"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 4)
			f.trackerPolicy(t, tc.policy)
			var spawned []sys.Detached
			h := withTracker(testHost(f.c), tc.vis)
			h.Spawn = func(d sys.Detached) (int, error) { spawned = append(spawned, d); return os.Getpid(), nil }
			err := Start(h, StartOptions{Name: taskName(t, "fix-login"), RepoArg: f.root, Prompt: "fix the login", Issues: tc.issues})
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) || f.hasTask(t, "fix-login") || len(spawned) != 0 {
					t.Fatalf("start: %v (task %v, %d runners); want a refusal containing %q before any task or runner", err, f.hasTask(t, "fix-login"), len(spawned), tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := f.task(t, "fix-login").Issues; !slices.Equal(got, tc.issues) {
				t.Errorf("task records issues %v; want %v", got, tc.issues)
			}
			parent, _ := repo.SlugOf(repo.Path{Root: f.root})
			evs, err := workspace.ReadRepoSessions(f.c, parent)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evs {
				if e.Event == workspace.EventTask && e.Action == workspace.ActionStart && !slices.Equal(e.Issues, tc.issues) {
					t.Errorf("start line carries issues %v; want %v", e.Issues, tc.issues)
				}
			}
			if len(spawned) != 1 || slices.Contains(spawned[0].Args, "--issue") {
				t.Errorf("runner spawned as %+v; want one, whose command line leaves the issues to the task's record", spawned)
			}
		})
	}
}

// A task's issues are its record's, so every session of it stages them: the first, a queued one that starts later, and
// the resumed session of each send (a fresh $EMU_CONTEXT each time). A send re-checks the tracker rule, so a policy
// that has since lost its issues_repo or put the task on dev against a public tracker refuses it before any runner.
func TestEverySessionOfATaskStagesItsIssues(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.trackerPolicy(t, "issues_repo = \"acme/tracker\"\n")
	f.h = withTracker(f.h, "PRIVATE")
	tk := f.task(t, "fix-login")
	if _, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) { cur.Issues = []int{187, 197} }); err != nil {
		t.Fatal(err)
	}
	var staged [][]int
	inner := f.h.Session
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		staged = append(staged, slices.Clone(o.Issues))
		return inner(ctx, tk, o)
	}
	f.start(t)
	if err := f.send(t, "use postgres"); err != nil {
		t.Fatal(err)
	}
	if err := f.runResumed(t); err != nil {
		t.Fatal(err)
	}
	if want := [][]int{{187, 197}, {187, 197}}; !slices.EqualFunc(staged, want, slices.Equal[[]int]) {
		t.Fatalf("sessions staged %v; want the recorded issues each time", staged)
	}
	if got := f.task(t, "fix-login").Issues; !slices.Equal(got, []int{187, 197}) {
		t.Errorf("record after two sessions: issues %v", got)
	}

	nspawn := len(f.spawned)
	f.trackerPolicy(t, "")
	if err := f.send(t, "more"); err == nil || !strings.Contains(err.Error(), "issues_repo") || len(f.spawned) != nspawn {
		t.Errorf("send after issues_repo was removed: %v (%d runners); want a refusal before any runner", err, len(f.spawned)-nspawn)
	}
	f.trackerPolicy(t, "issues_repo = \"acme/tracker\"\ntask_net = \"dev\"\n")
	f.h = withTracker(f.h, "PUBLIC")
	if err := f.send(t, "more"); err == nil || !strings.Contains(err.Error(), "is public") || len(f.spawned) != nspawn {
		t.Errorf("send on dev against a public tracker: %v (%d runners); want a refusal before any runner", err, len(f.spawned)-nspawn)
	}
}

// A task with no issues stages none, whatever the policy's issues_repo, and needs no tracker check.
func TestATaskWithoutIssuesStagesNone(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.trackerPolicy(t, "issues_repo = \"acme/tracker\"\n")
	var staged [][]int
	inner := f.h.Session
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		staged = append(staged, o.Issues)
		return inner(ctx, tk, o)
	}
	f.start(t)
	if len(staged) != 1 || len(staged[0]) != 0 {
		t.Fatalf("sessions staged %v; want none", staged)
	}
}

// A start again of a task whose session never started takes the issues of this start: the earlier ones are replaced,
// and none clears them.
func TestARestartTakesTheIssuesOfThisStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 4)
	f.trackerPolicy(t, "issues_repo = \"acme/tracker\"\n")
	h := withTracker(testHost(f.c), "PRIVATE")
	h.Spawn = func(sys.Detached) (int, error) { return os.Getpid(), nil }
	name := taskName(t, "fix-login")
	if _, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, name, nil); err != nil {
		t.Fatal(err)
	}
	for _, issues := range [][]int{{5, 6}, nil} {
		tk := f.task(t, "fix-login")
		if _, err := workspace.UpdateTask(f.c, tk, func(cur *workspace.Task) {
			cur.Status = workspace.TaskStatus{State: workspace.TaskEnded, StartFailed: true, Detail: "the session did not start"}
			cur.Issues = []int{99}
		}); err != nil {
			t.Fatal(err)
		}
		if err := Start(h, StartOptions{Name: name, RepoArg: f.root, Prompt: "again", Issues: issues}); err != nil {
			t.Fatal(err)
		}
		if got := f.task(t, "fix-login"); !slices.Equal(got.Issues, issues) || got.Status.State != workspace.TaskRunning {
			t.Errorf("after a restart with %v: issues %v, state %s", issues, got.Issues, got.Status.State)
		}
	}
}
