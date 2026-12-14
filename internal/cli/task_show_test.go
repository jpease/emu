package cli

import (
	"reflect"
	"testing"
	"time"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/task"
)

func mustTaskName(t *testing.T, s string) repo.TaskName {
	t.Helper()
	n, err := repo.ParseTaskName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestParseTaskStatusAndResult(t *testing.T) {
	name, err := taskOperands([]string{"fix-login"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want Command
	}{
		{[]string{"task", "status", "fix-login"}, taskStatusCommand(task.ShowOptions{Name: name, RepoArg: "."})},
		{[]string{"task", "status", "--json", "fix-login", "/r"}, taskStatusCommand(task.ShowOptions{Name: name, RepoArg: "/r", JSON: true})},
		{[]string{"task", "result", "fix-login", "--json"}, taskResultCommand(task.ShowOptions{Name: name, RepoArg: ".", JSON: true})},
	} {
		if got, err := ParseCommand(tc.args); err != nil || got != tc.want {
			t.Errorf("%v = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{
		{"task", "status"}, {"task", "result", "Bad"}, {"task", "result", "t", "a", "b"}, {"task", "status", "t", "--accept-risky"},
	} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestParseTaskConflicts(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want Command
	}{
		{[]string{"task", "conflicts"}, taskConflictsCommand(task.ConflictsOptions{RepoArg: "."})},
		{[]string{"task", "conflicts", "/r", "--json"}, taskConflictsCommand(task.ConflictsOptions{RepoArg: "/r", JSON: true})},
	} {
		if got, err := ParseCommand(tc.args); err != nil || got != tc.want {
			t.Errorf("%v = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{{"task", "conflicts", "a", "b"}, {"task", "conflicts", "--all"}} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestParseTaskLs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want Command
	}{
		{[]string{"task", "ls"}, taskLsCommand(task.ListOptions{RepoArg: "."})},
		{[]string{"task", "ls", "--json", "/r"}, taskLsCommand(task.ListOptions{RepoArg: "/r", JSON: true})},
		{[]string{"task", "ls", "/r", "--state", "waiting", "--json"}, taskLsCommand(task.ListOptions{RepoArg: "/r", State: "waiting", JSON: true})},
		{[]string{"task", "ls", "--wait", "90m", "--names", "b, a", "/r", "--names", "c a"},
			taskLsCommand(task.ListOptions{RepoArg: "/r", Names: []repo.TaskName{mustTaskName(t, "b"), mustTaskName(t, "a"), mustTaskName(t, "c")},
				Wait: sys.Timeout(90 * time.Minute)})},
		{[]string{"task", "ls", "--wait", "45"}, taskLsCommand(task.ListOptions{RepoArg: ".", Wait: sys.Timeout(45 * time.Second)})},
	} {
		if got, err := ParseCommand(tc.args); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{
		{"task", "ls", "a", "b"}, {"task", "ls", "--state"}, {"task", "ls", "--state", "done"}, {"task", "ls", "--state", ""},
		{"task", "ls", "--all"}, {"task", "ls", "--names"}, {"task", "ls", "--names", ", "}, {"task", "ls", "--names", "A"},
		{"task", "ls", "--wait"}, {"task", "ls", "--wait", "0"}, {"task", "ls", "--wait", "-5m"}, {"task", "ls", "--wait", "soon"},
	} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
