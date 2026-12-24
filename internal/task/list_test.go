package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// listed is a repo with three tasks, one per state the list must tell apart: fix-login runs (its runner is this
// process), add-docs was imported with two branches, one of whose verify flagged its tip while its base failed too, and
// bump-deps waits for an answer. The branch reader fails for a fourth, broken, so the list says so and still lists the
// rest.
func listed(t *testing.T) (Host, *bytes.Buffer, string) {
	t.Helper()
	f := newFixture(t, 2)
	rc := 0
	for name, st := range map[string]workspace.TaskStatus{
		"fix-login": {State: workspace.TaskRunning, PID: os.Getpid(), PIDStart: mustStart(t), Deadline: time.Now().Add(time.Hour)},
		"add-docs":  {State: workspace.TaskImported, Exit: &rc},
		"bump-deps": {State: workspace.TaskWaiting, Detail: "the agent's handoff note asks questions", Exit: &rc},
	} {
		tk, _, err := workspace.OpenTask(f.c, repo.Path{Root: f.root}, taskName(t, name), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workspace.UpdateTaskStatus(f.c, tk, func(s *workspace.TaskStatus) { *s = st }); err != nil {
			t.Fatal(err)
		}
	}
	out := &bytes.Buffer{}
	h := testHost(f.c)
	h.Out = out
	h.Branches = func(tk workspace.Task, _ *importer.Reads) ([]importer.BranchStatus, error) {
		switch tk.Name.String() {
		case "add-docs":
			return []importer.BranchStatus{{Branch: "docs", Verify: importer.VerifyPassed}, {Branch: "more", Commit: "0123456789abcdef", Verify: importer.VerifyFlagged,
				VerifyBase: "failed", VerifyTail: []string{"FAIL TestDocs", "exit status 1"}}}, nil
		case "bump-deps":
			return nil, errors.New("git is gone")
		}
		return nil, nil
	}
	return h, out, f.root
}

func listJSON(t *testing.T, h Host, out *bytes.Buffer, o ListOptions) ListDoc {
	t.Helper()
	out.Reset()
	o.JSON = true
	if err := List(h, o); err != nil {
		t.Fatal(err)
	}
	var d ListDoc
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatalf("task ls --json is not JSON: %v\n%s", err, out)
	}
	return d
}

// ls lists every task of the repo by name with the state a reader takes it in, its times, its branch count and their
// verify result taken together, and says which task's branches could not be read.
func TestListShowsEveryTaskInItsState(t *testing.T) {
	t.Parallel()
	h, out, root := listed(t)
	d := listJSON(t, h, out, ListOptions{RepoArg: root})
	if !d.Untrusted || len(d.Tasks) != 3 {
		t.Fatalf("task ls = %+v; want three tasks, marked", d)
	}
	want := []struct{ name, state string }{{"add-docs", "imported"}, {"bump-deps", "waiting"}, {"fix-login", "running"}}
	for i, w := range want {
		if e := d.Tasks[i]; e.Name != w.name || e.State != w.state || e.Repo != root || e.StartedAt.IsZero() || e.UpdatedAt == nil {
			t.Errorf("task %d = %+v; want %s %s of %s", i, e, w.name, w.state, root)
		}
	}
	docs, deps, login := d.Tasks[0], d.Tasks[1], d.Tasks[2]
	if docs.Branches == nil || *docs.Branches != 2 || docs.Verify == nil || *docs.Verify != importer.VerifyFlagged || docs.DeadlineAt != nil {
		t.Errorf("add-docs = %+v; want 2 branches, verify flagged, no deadline", docs)
	}
	if deps.Branches != nil || deps.Verify != nil || len(deps.Notes) != 1 || !strings.Contains(deps.Notes[0], "git is gone") ||
		deps.Detail != "the agent's handoff note asks questions" {
		t.Errorf("bump-deps = %+v; want null branches and a note saying why", deps)
	}
	if login.Branches == nil || *login.Branches != 0 || login.Verify != nil || login.DeadlineAt == nil {
		t.Errorf("fix-login = %+v; want 0 branches, verify null and a deadline", login)
	}
	var raw struct {
		Tasks []map[string]json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"name", "repo", "state", "detail", "started_at", "updated_at", "deadline_at", "branches", "verify", "conflicts", "notes"} {
		if _, ok := raw.Tasks[0][k]; !ok {
			t.Errorf("task ls --json entry has no %q", k)
		}
	}
}

// --state keeps the tasks in that state only; a state no task is in lists none.
func TestListFiltersByState(t *testing.T) {
	t.Parallel()
	h, out, root := listed(t)
	for state, want := range map[string]string{"running": "fix-login", "waiting": "bump-deps", "imported": "add-docs"} {
		d := listJSON(t, h, out, ListOptions{RepoArg: root, State: state})
		if len(d.Tasks) != 1 || d.Tasks[0].Name != want {
			t.Errorf("--state %s = %+v; want %s alone", state, d.Tasks, want)
		}
	}
	if d := listJSON(t, h, out, ListOptions{RepoArg: root, State: "refused"}); d.Tasks == nil || len(d.Tasks) != 0 {
		t.Errorf("--state refused = %#v; want an empty list", d.Tasks)
	}
	out.Reset()
	if err := List(h, ListOptions{RepoArg: root, State: "refused"}); err != nil || out.String() != "no tasks\n" {
		t.Errorf("text of an empty list = %q, %v", out, err)
	}
}

// The text form has one line per task and the session's details apart, fenced when a program reads stdout.
func TestListText(t *testing.T) {
	t.Parallel()
	h, out, root := listed(t)
	if err := List(h, ListOptions{RepoArg: root}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"task add-docs: imported, started ", ", 2 branches, verify flagged (base fails too)\n", "task fix-login: running, started ",
		"task bump-deps: the agent's handoff note asks questions\n", "note: task bump-deps: the task's branches could not be read: git is gone\n",
		"task add-docs branch more at 0123456789ab: verify flagged (base fails too)\n  | FAIL TestDocs\n  | exit status 1\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("task ls lacks %q:\n%s", want, out)
		}
	}
}

// Each flagged branch is listed with its base's state and the last lines of its output; the line names the base
// only when every flagged branch's base agrees, and the flag stands whatever the base did.
func TestListShowsTheBaseBesideAFlag(t *testing.T) {
	t.Parallel()
	h, out, root := listed(t)
	docs := listJSON(t, h, out, ListOptions{RepoArg: root}).Tasks[0]
	if docs.Verify == nil || *docs.Verify != importer.VerifyFlagged || len(docs.Flagged) != 1 {
		t.Fatalf("add-docs = %+v; want flagged, one flagged branch", docs)
	}
	if f := docs.Flagged[0]; f.Branch != "more" || f.VerifyBase != "failed" || strings.Join(f.VerifyTail, "|") != "FAIL TestDocs|exit status 1" {
		t.Errorf("flagged branch = %+v", f)
	}
	mixed := []FlaggedBranch{{VerifyBase: "failed"}, {VerifyBase: "passed"}}
	n := 2
	flagged := importer.VerifyFlagged
	if line := (ListEntry{Name: "x", Branches: &n, Verify: &flagged, Flagged: mixed}).line(); !strings.HasSuffix(line, ", 2 branches, verify flagged\n") {
		t.Errorf("bases that differ: line = %q", line)
	}
	mixed[1].VerifyBase = "failed"
	if line := (ListEntry{Name: "x", Branches: &n, Verify: &flagged, Flagged: mixed}).line(); !strings.HasSuffix(line, ", verify flagged (base fails too)\n") {
		t.Errorf("bases that agree: line = %q", line)
	}
}

func TestParseState(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "queued", "running", "waiting", "ended", "imported", "refused"} {
		if got, err := ParseState(s); err != nil || got != s {
			t.Errorf("ParseState(%q) = %q, %v", s, got, err)
		}
	}
	for _, s := range []string{"Running", "done", "starting", " running", strings.Repeat("x", 4096)} {
		if _, err := ParseState(s); err == nil || len(err.Error()) > 200 {
			t.Errorf("ParseState(%.10q) = %v; want a short refusal", s, err)
		}
	}
}

func TestVerifyOf(t *testing.T) {
	t.Parallel()
	b := func(vs ...string) []importer.BranchStatus {
		var out []importer.BranchStatus
		for _, v := range vs {
			out = append(out, importer.BranchStatus{Verify: v})
		}
		return out
	}
	for _, tc := range []struct {
		bs   []importer.BranchStatus
		want string // "" for nil
	}{
		{nil, ""},
		{b(importer.VerifyPassed), importer.VerifyPassed},
		{b(importer.VerifyPassed, importer.VerifyNotRun), importer.VerifyNotRun},
		{b(importer.VerifyNotRun, importer.VerifyFlagged), importer.VerifyFlagged},
		{b(importer.VerifyFlagged, importer.VerifyPassed), importer.VerifyFlagged},
	} {
		got := verifyOf(tc.bs)
		if (got == nil) != (tc.want == "") || (got != nil && *got != tc.want) {
			t.Errorf("verifyOf(%v) = %v; want %q", tc.bs, got, tc.want)
		}
	}
}
