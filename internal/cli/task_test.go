package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/task"
	"github.com/jpease/emu/internal/workspace"
)

// task start takes a name, a prompt, a base and a repo, and nothing a caller could widen a session with.
func TestParseTaskStart(t *testing.T) {
	cmd, err := ParseCommand([]string{"task", "start", "--base", "main", "fix-login", "/r/app", "--prompt", "fix the login"})
	if err != nil {
		t.Fatal(err)
	}
	o, ok := cmd.(taskStartCommand)
	if !ok || o.Name.String() != "fix-login" || o.RepoArg != "/r/app" || o.Base == nil || o.Base.String() != "main" || o.Prompt != "fix the login" {
		t.Fatalf("got %#v", cmd)
	}
	cmd, err = ParseCommand([]string{"task", "start", "fix-login", "--prompt", "x"})
	if o, ok := cmd.(taskStartCommand); err != nil || !ok || o.RepoArg != "." || o.Base != nil || o.Wait {
		t.Errorf("defaults: %#v, %v", cmd, err)
	}
	cmd, err = ParseCommand([]string{"task", "start", "--wait", "fix-login", "--prompt", "x", "/r/app"})
	if o, ok := cmd.(taskStartCommand); err != nil || !ok || !o.Wait || o.RepoArg != "/r/app" || o.Prompt != "x" {
		t.Errorf("--wait: %#v, %v", cmd, err)
	}
}

// --issue is repeatable and takes only an issue number; the count and duplicates are refused when the task starts.
func TestParseTaskStartIssues(t *testing.T) {
	cmd, err := ParseCommand([]string{"task", "start", "--issue", "187", "fix-login", "--prompt", "x", "--issue", "197"})
	if o, ok := cmd.(taskStartCommand); err != nil || !ok || !slices.Equal(o.Issues, []int{187, 197}) {
		t.Errorf("got %#v, %v", cmd, err)
	}
	cmd, err = ParseCommand([]string{"task", "start", "fix-login", "--prompt", "x"})
	if o, ok := cmd.(taskStartCommand); err != nil || !ok || len(o.Issues) != 0 {
		t.Errorf("default: %#v, %v", cmd, err)
	}
	for _, args := range [][]string{{"--issue", "0"}, {"--issue", "-1"}, {"--issue", "#4"}, {"--issue", "1,2"}, {"--issue", ""}, {"--issue"}, {"--pr", "4"}, {"--issues"}} {
		if _, err := ParseCommand(append([]string{"task", "start", "fix-login", "--prompt", "x"}, args...)); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

// --tool and --model are parsed as a tool name and a short identifier: a flag-shaped or spaced model and an unknown tool
// are usage errors, and neither is set unless given.
func TestParseTaskStartToolAndModel(t *testing.T) {
	cmd, err := ParseCommand([]string{"task", "start", "--tool", "codex", "fix-login", "--model", "gpt-5.2", "--prompt", "x"})
	if o, ok := cmd.(taskStartCommand); err != nil || !ok || o.Tool != "codex" || o.Model != "gpt-5.2" {
		t.Errorf("got %#v, %v", cmd, err)
	}
	for _, args := range [][]string{
		{"--model", "--yolo"}, {"--model", "a b"}, {"--model", ""}, {"--model"}, {"--tool", "vim"}, {"--tool"},
	} {
		if _, err := ParseCommand(append([]string{"task", "start", "fix-login", "--prompt", "x"}, args...)); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

// task send takes a name, the text, optionally a base branch, and a repo, and nothing else.
func TestParseTaskSend(t *testing.T) {
	cmd, err := ParseCommand([]string{"task", "send", "--text", "use postgres", "fix-login", "/r/app"})
	if err != nil {
		t.Fatal(err)
	}
	o, ok := cmd.(taskSendCommand)
	if !ok || o.Name.String() != "fix-login" || o.RepoArg != "/r/app" || o.Text != "use postgres" || o.Surface != workspace.SurfaceTerminal {
		t.Fatalf("got %#v", cmd)
	}
	cmd, err = ParseCommand([]string{"task", "send", "fix-login", "--text", ""})
	if o, ok := cmd.(taskSendCommand); err != nil || !ok || o.RepoArg != "." || o.Text != "" || o.Base != nil {
		t.Errorf("defaults: %#v, %v", cmd, err)
	}
	cmd, err = ParseCommand([]string{"task", "send", "fix-login", "--base", "rebased/39", "--text", "go on"})
	if o, ok := cmd.(taskSendCommand); err != nil || !ok || o.Base == nil || o.Base.Name != "rebased/39" || o.Text != "go on" {
		t.Errorf("--base: %#v, %v", cmd, err)
	}
}

// The runner is started by emu task start: it parses, and no listing or completion offers it.
func TestHiddenTaskRunner(t *testing.T) {
	cmd, err := ParseCommand([]string{"task", "runner", "--slot-fd", "3", "fix-login", "/r/app", "fix the login"})
	o, ok := cmd.(taskRunnerCommand)
	if err != nil || !ok || task.RunnerOptions(o) != (task.RunnerOptions{SlotFD: 3, Name: o.Name, RepoArg: "/r/app", Prompt: "fix the login"}) ||
		o.Name.String() != "fix-login" {
		t.Fatalf("got %#v, %v", cmd, err)
	}
	cmd, err = ParseCommand([]string{"task", "runner", "--slot-fd", "3", "--resume", "fix-login", "/r/app", "use postgres"})
	if o, ok := cmd.(taskRunnerCommand); err != nil || !ok || !o.Resume || o.Prompt != "use postgres" {
		t.Fatalf("resuming runner: %#v, %v", cmd, err)
	}
	for name, text := range map[string]string{
		"overview": adminUsage, "task": taskUsage, "zsh": completionScript(shellZsh, commandRoot), "fish": completionScript(shellFish, commandRoot),
	} {
		if strings.Contains(text, "runner") {
			t.Errorf("%s offers the hidden runner", name)
		}
	}
}
