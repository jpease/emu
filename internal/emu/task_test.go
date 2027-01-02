package emu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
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
	t.Parallel()
	root := filepath.Join(t.TempDir(), "app")
	p := taskPolicy(t, root, `net = "dev"`, "net = \"dev\"\ntool = \"claude\"\nissues_repo = \"acme/app\"\n")
	o, err := TaskOptions(p, root, "fix the login", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if o.Net != proxy.NetLLM || !o.Given["--net"] || o.Tool != "claude" || !o.Yolo || o.Fresh || o.ForceLinux ||
		len(o.Issues)+len(o.PRs)+len(o.Include)+len(o.Publish) > 0 || o.IssueList ||
		!slices.Equal(o.Extra, []string{"-p", "fix the login", "--output-format", "stream-json", "--verbose"}) || o.RepoArg != root || o.IdleTimeout != 0 {
		t.Fatalf("task options %+v", o)
	}
	if args := driver.ToolArgs(o, false); !slices.Contains(args, "--dangerously-skip-permissions") {
		t.Errorf("default task_yolo: tool args %q lack claude's no-prompt flag", args)
	}
	p = taskPolicy(t, root, "", "tool = \"codex\"\ntask_net = \"dev\"\ntask_yolo = false\n")
	if o, err = TaskOptions(p, root, "fix it", "", "", "", nil); err != nil || o.Net != proxy.NetDev || o.Yolo || !slices.Equal(o.Extra, []string{"exec", "--json", "--", "fix it"}) {
		t.Fatalf("task_net = dev, task_yolo = false: %+v, %v", o, err)
	}
	if args := driver.ToolArgs(o, false); slices.Contains(args, "--dangerously-bypass-approvals-and-sandbox") {
		t.Errorf("task_yolo = false: tool args %q carry codex's no-prompt flag", args)
	}
}

// A task's issues are the numbers its caller named and nothing else GitHub: they reach the options of the first and of
// every resumed session, as copies.
func TestTaskOptionsCarryOnlyIssueNumbers(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "app")
	p := taskPolicy(t, root, "", "tool = \"claude\"\nissues_repo = \"acme/app\"\n")
	issues := []int{187, 197}
	o, err := TaskOptions(p, root, "fix the login", "", "", "", issues)
	if err != nil || !slices.Equal(o.Issues, issues) || len(o.PRs) != 0 || o.IssueList {
		t.Fatalf("TaskOptions = %+v, %v; want issues 187 and 197 only", o, err)
	}
	issues[0] = 1
	if o.Issues[0] != 187 {
		t.Error("the options alias the caller's slice")
	}
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	if o, err = ResumeOptions(p, root, tool.ToolClaude, "", id, "more", []int{187}); err != nil || !slices.Equal(o.Issues, []int{187}) || len(o.PRs) != 0 || o.IssueList {
		t.Errorf("ResumeOptions = %+v, %v; want issue 187 only", o, err)
	}
}

// CheckTaskIssues is a task's early look at its tracker: nothing for no issues; a repo without issues_repo refused with the
// policy key; nothing asked of gh on the llm profile; on dev a public (or unreadable) tracker refused unless the repo's
// allow_public_tracker says so or every issue and comment is by an owner, member or collaborator, and a private one let
// through. Only the check of who wrote the issues reads them.
func TestCheckTaskIssues(t *testing.T) {
	const dev = "issues_repo = \"acme/app\"\ntask_net = \"dev\"\n"
	const web = "issues_repo = \"acme/app\"\nprovider_tools = [\"web_fetch\"]\n"
	for _, tc := range []struct {
		name   string
		table  string
		vis    string
		item   string
		assoc  string
		issues []int
		want   string // "" for accepted
		lookup bool
		fetch  bool
	}{
		{"no issues", "tool = \"claude\"\n", "PUBLIC", "", "", nil, "", false, false},
		{"no issues_repo", "tool = \"claude\"\n", "PUBLIC", "", "", []int{1}, "issues_repo", false, false},
		{"llm public", "issues_repo = \"acme/app\"\n", "PUBLIC", "", "", []int{1}, "", false, false},
		{"llm with a web tool, a stranger's comment", web, "PUBLIC", issueItem("acme/app", "NONE"), "OWNER", []int{1}, "comment 1 of issue #1", true, true},
		{"llm with a web tool, the owner's issue", web, "PUBLIC", issueItem("acme/app"), "OWNER", []int{1}, "", true, true},
		{"llm with a web tool, allowed", web + "allow_public_tracker = true\n", "PUBLIC", "", "", []int{1}, "", true, false},
		{"llm with claude_login, which no task uses", "issues_repo = \"acme/app\"\nclaude_login = true\n", "PUBLIC", "", "", []int{1}, "", false, false},
		{"dev public, nobody's association known", dev, "PUBLIC", issueItem("acme/app"), "", []int{1}, "is public", true, true},
		{"dev unknown visibility", dev, "", issueItem("acme/app"), "", []int{1}, "treated as public", true, true},
		{"dev public allowed", dev + "allow_public_tracker = true\n", "PUBLIC", "", "", []int{1}, "", true, false},
		{"dev private", dev, "PRIVATE", "", "", []int{1}, "", true, false},
		{"dev public, the owner's issue and member's comment", dev, "PUBLIC", issueItem("acme/app", "MEMBER"), "OWNER", []int{1}, "", true, true},
		{"dev public, a stranger's comment", dev, "PUBLIC", issueItem("acme/app", "NONE"), "OWNER", []int{1}, "comment 1 of issue #1 is by an author associated as NONE", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "app")
			p := taskPolicy(t, root, "", tc.table)
			c := &config.Config{ConfigDir: "/cfg"}
			gh := &fakeGH{visibility: tc.vis, item: tc.item, assoc: tc.assoc}
			o, err := taskRun(p, root, tc.issues)
			if err != nil {
				t.Fatal(err)
			}
			captureStderr(t, func() { err = CheckTaskIssues(context.Background(), c, p, root, o, gh) })
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("CheckTaskIssues = %v; want %q", err, tc.want)
			}
			if looked := len(gh.calls) > 0; looked != tc.lookup || gh.fetched() != tc.fetch {
				t.Errorf("gh calls %v; want a visibility lookup %v and a fetch %v", gh.calls, tc.lookup, tc.fetch)
			}
		})
	}
}

// The early check judges a task by the tool it runs, the credential the host holds for it and the policy at root.
func TestCheckTaskIssuesForEachWidening(t *testing.T) {
	for _, tc := range widenings {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "app")
			c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir()}
			holdCredentials(t, c, tc.tool, tc.env, tc.login)
			p := taskPolicy(t, root, tc.global, fmt.Sprintf("tool = %q\nissues_repo = \"acme/app\"\n", tc.tool)+tc.table)
			o, err := TaskOptions(p, root, "fix it", "", "", "", []int{1})
			if err != nil {
				t.Fatal(err)
			}
			gh := &fakeGH{visibility: "PUBLIC", item: issueItem("acme/app")}
			captureStderr(t, func() { err = CheckTaskIssues(context.Background(), c, p, root, o, gh) })
			if tc.names == "" {
				if err != nil || len(gh.calls) != 0 {
					t.Errorf("an exempt task was checked: %v, gh %v", err, gh.calls)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.names) || !strings.Contains(err.Error(), tc.fix) {
				t.Errorf("err %v; want a refusal naming %q and %q", err, tc.names, tc.fix)
			}
		})
	}
}

// An env file that cannot be read does not count as holding a credential, nor as holding none.
func TestCheckTaskIssuesFailsOnAnUnreadableEnvFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte("OPENAI_API_KEY=k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := taskPolicy(t, root, "", "tool = \"codex\"\nissues_repo = \"acme/app\"\n")
	o, err := TaskOptions(p, root, "fix it", "", "", "", []int{1})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckTaskIssues(context.Background(), c, p, root, o, &fakeGH{visibility: "PRIVATE"}); err == nil {
		t.Error("the task was let through")
	}
}

func TestTaskOptionsRefusals(t *testing.T) {
	t.Parallel()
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
		if _, err := TaskOptions(tc.p, root, tc.prompt, "", "", "", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// A later session resumes the conversation of the tool the task's first session ran, whatever the policy names now,
// with the options every task session has and nothing a caller chose; text that cannot be one argument, an id that
// is not an id and a tool with no resume are refused.
func TestResumeOptions(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "app")
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	p := taskPolicy(t, root, `net = "dev"`, "net = \"dev\"\ntool = \"codex\"\ntask_yolo = false\n")
	o, err := ResumeOptions(p, root, tool.ToolClaude, "", id, "use postgres", nil)
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != tool.ToolClaude || !o.Given["tool"] || o.Net != proxy.NetLLM || o.Yolo || o.Fresh || o.RepoArg != root ||
		o.IdleTimeout != 0 || !slices.Equal(o.Extra, []string{"-p", "--resume", id, "use postgres", "--output-format", "stream-json", "--verbose"}) {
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
		if _, err := ResumeOptions(p, root, tc.tool, "", tc.id, tc.text, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// A task's tool and model are a caller's choice only from the owner's task_tools: a listed pair reaches the tool as
// its own --model argument, an unlisted tool or model, a flag-shaped model and any choice in a repo with no list are
// refused, and a resume keeps the model but still needs it on the list.
func TestTaskOptionsPick(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "app")
	const id = "01a23847-d94f-7631-8ed8-264fea168fcd"
	list := taskPolicy(t, root, "", "tool = \"claude\"\n[repo.\""+root+"\".task_tools]\nclaude = [\"opus\", \"sonnet\"]\ncodex = [\"gpt-5.2\"]\nomp = []\n")
	for _, tc := range []struct {
		tool  tool.Tool
		model string
		want  []string
	}{
		{"", "opus", []string{"-p", "p", "--output-format", "stream-json", "--verbose", "--model", "opus"}},
		{tool.ToolCodex, "gpt-5.2", []string{"exec", "--json", "--model", "gpt-5.2", "--", "p"}},
		{tool.ToolOmp, "", []string{"-p", "--mode", "json", "--", "p"}},
		{tool.ToolClaude, "", []string{"-p", "p", "--output-format", "stream-json", "--verbose"}},
	} {
		o, err := TaskOptions(list, root, "p", tc.tool, "", tc.model, nil)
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
		if _, err := TaskOptions(tc.p, root, "p", tc.tool, "", tc.model, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
	o, err := ResumeOptions(list, root, tool.ToolClaude, "opus", id, "more", nil)
	if err != nil || !slices.Equal(o.Extra, []string{"-p", "--resume", id, "more", "--output-format", "stream-json", "--verbose", "--model", "opus"}) {
		t.Errorf("resume on opus: %v, %v", o, err)
	}
	if _, err := ResumeOptions(list, root, tool.ToolClaude, "haiku", id, "more", nil); err == nil || !strings.Contains(err.Error(), "not in task_tools") {
		t.Errorf("resume on a model the list dropped: %v", err)
	}
}
