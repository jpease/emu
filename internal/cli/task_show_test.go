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
