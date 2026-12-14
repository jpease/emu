package cli

import (
	"testing"

	"github.com/jpease/emu/internal/task"
)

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
	} {
		if got, err := ParseCommand(tc.args); err != nil || got != tc.want {
			t.Errorf("%v = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{
		{"task", "ls", "a", "b"}, {"task", "ls", "--state"}, {"task", "ls", "--state", "done"}, {"task", "ls", "--state", ""},
		{"task", "ls", "--all"},
	} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
