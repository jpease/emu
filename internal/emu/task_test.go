package emu

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

func taskPolicy(t *testing.T, root, global, table string) *policy.Policy {
	t.Helper()
	p, err := policy.ParsePolicy("p.toml", global+"\n"+fmt.Sprintf("[repo.%q]\n", root)+table)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A task's options come from the owner's policy alone: --net llm whatever the repo's net key says, the policy tool
// non-interactively on the prompt in its no-prompt mode (task_yolo defaults to true), nothing staged; only the repo's
// task_net gives it dev and only its task_yolo = false turns the no-prompt mode off.
func TestTaskOptionsCannotBeWidened(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	p := taskPolicy(t, root, `net = "dev"`, "net = \"dev\"\ntool = \"claude\"\nissues_repo = \"acme/app\"\n")
	o, err := TaskOptions(p, root, "fix the login", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if o.Net != proxy.NetLLM || !o.Given["--net"] || o.Tool != "claude" || !o.Yolo || o.Fresh || o.ForceLinux ||
		len(o.Issues)+len(o.PRs)+len(o.Include)+len(o.Publish) > 0 || o.IssueList ||
		!slices.Equal(o.Extra, []string{"-p", "fix the login", "--output-format", "json"}) || o.RepoArg != root || o.IdleTimeout != 0 {
		t.Fatalf("task options %+v", o)
	}
	if args := driver.ToolArgs(o); !slices.Contains(args, "--dangerously-skip-permissions") {
		t.Errorf("default task_yolo: tool args %q lack claude's no-prompt flag", args)
	}
	p = taskPolicy(t, root, "", "tool = \"codex\"\ntask_net = \"dev\"\ntask_yolo = false\n")
	if o, err = TaskOptions(p, root, "fix it", "", ""); err != nil || o.Net != proxy.NetDev || o.Yolo || !slices.Equal(o.Extra, []string{"exec", "--json", "fix it"}) {
		t.Fatalf("task_net = dev, task_yolo = false: %+v, %v", o, err)
	}
	if args := driver.ToolArgs(o); slices.Contains(args, "--dangerously-bypass-approvals-and-sandbox") {
		t.Errorf("task_yolo = false: tool args %q carry codex's no-prompt flag", args)
	}
}

func TestTaskOptionsRefusals(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	claude := taskPolicy(t, root, "", "tool = \"claude\"\n")
	for _, tc := range []struct {
		name   string
		p      *policy.Policy
		prompt string
		want   string
	}{
		{"a flag as the prompt", claude, "--dangerously-skip-permissions", "read as a flag"},
		{"an empty prompt", claude, " \n", "empty"},
		{"a NUL", claude, "a\x00b", "NUL"},
		{"too long", claude, strings.Repeat("x", MaxPromptBytes+1), "at most"},
		{"no policy tool", taskPolicy(t, root, "", "net = \"llm\"\n"), "fix it", "no tool"},
		{"the shell tool", taskPolicy(t, root, "", "tool = \"shell\"\n"), "fix it", "takes no prompt"},
	} {
		if _, err := TaskOptions(tc.p, root, tc.prompt, "", ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// A later session resumes the conversation of the tool the task's first session ran, whatever the policy names now,
// with the options every task session has and nothing a caller chose; text that cannot be one argument, an id that
// is not an id and a tool with no resume are refused.
func TestResumeOptions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	p := taskPolicy(t, root, `net = "dev"`, "net = \"dev\"\ntool = \"codex\"\ntask_yolo = false\n")
	o, err := ResumeOptions(p, root, tool.ToolClaude, "", id, "use postgres")
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != tool.ToolClaude || !o.Given["tool"] || o.Net != proxy.NetLLM || o.Yolo || o.Fresh || o.RepoArg != root ||
		o.IdleTimeout != 0 || !slices.Equal(o.Extra, []string{"-p", "--resume", id, "use postgres", "--output-format", "json"}) {
		t.Fatalf("resume options %+v", o)
	}
	for _, tc := range []struct {
		name, id, text string
		tool           tool.Tool
		want           string
	}{
		{"a flag as the text", id, "--yolo", tool.ToolClaude, "read as a flag"},
		{"empty text", id, " ", tool.ToolClaude, "empty"},
		{"a NUL", id, "a\x00b", tool.ToolClaude, "NUL"},
		{"too long", id, strings.Repeat("x", MaxPromptBytes+1), tool.ToolClaude, "at most"},
		{"an id that is a flag", "--yolo", "hi", tool.ToolClaude, "conversation id"},
		{"gemini", id, "hi", tool.ToolGemini, "gemini"},
		{"shell", id, "hi", tool.ToolShell, "no conversation"},
	} {
		if _, err := ResumeOptions(p, root, tc.tool, "", tc.id, tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// A task's tool and model are a caller's choice only from the owner's task_tools: a listed pair reaches the tool as
// its own --model argument, an unlisted tool or model, a flag-shaped model and any choice in a repo with no list are
// refused, and a resume keeps the model but still needs it on the list.
func TestTaskOptionsPick(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	list := taskPolicy(t, root, "", "tool = \"claude\"\n[repo.\""+root+"\".task_tools]\nclaude = [\"opus\", \"sonnet\"]\ncodex = [\"gpt-5.2\"]\nomp = []\n")
	for _, tc := range []struct {
		tool  tool.Tool
		model string
		want  []string
	}{
		{"", "opus", []string{"-p", "p", "--output-format", "json", "--model", "opus"}},
		{tool.ToolCodex, "gpt-5.2", []string{"exec", "--json", "--model", "gpt-5.2", "p"}},
		{tool.ToolOmp, "", []string{"-p", "--mode", "json", "p"}},
		{tool.ToolClaude, "", []string{"-p", "p", "--output-format", "json"}},
	} {
		o, err := TaskOptions(list, root, "p", tc.tool, tc.model)
		want := tc.tool
		if want == "" {
			want = tool.ToolClaude
		}
		if err != nil || o.Tool != want || !slices.Equal(o.Extra, tc.want) {
			t.Errorf("pick %q %q: %v, %v; want %s %q", tc.tool, tc.model, o, err, want, tc.want)
		}
	}
	for _, tc := range []struct {
		name  string
		p     *policy.Policy
		tool  tool.Tool
		model string
		want  string
	}{
		{"an unlisted model", list, "", "haiku", "not in task_tools"},
		{"a model of another tool", list, tool.ToolCodex, "opus", "not in task_tools"},
		{"an unlisted tool", list, tool.ToolGemini, "", "not in task_tools"},
		{"a model for a tool listed without any", list, tool.ToolOmp, "opus", "none: the tool's default model only"},
		{"a flag as the model", list, "", "--dangerously-skip-permissions", "not a model name"},
		{"no list", taskPolicy(t, root, "", "tool = \"claude\"\n"), "", "opus", "no task_tools"},
		{"no list, a tool", taskPolicy(t, root, "", "tool = \"claude\"\n"), tool.ToolCodex, "", "no task_tools"},
	} {
		if _, err := TaskOptions(tc.p, root, "p", tc.tool, tc.model); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
	o, err := ResumeOptions(list, root, tool.ToolClaude, "opus", id, "more")
	if err != nil || !slices.Equal(o.Extra, []string{"-p", "--resume", id, "more", "--output-format", "json", "--model", "opus"}) {
		t.Errorf("resume on opus: %v, %v", o, err)
	}
	if _, err := ResumeOptions(list, root, tool.ToolClaude, "haiku", id, "more"); err == nil || !strings.Contains(err.Error(), "not in task_tools") {
		t.Errorf("resume on a model the list dropped: %v", err)
	}
}
