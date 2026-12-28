package policy

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// task_net is the owner's per-repo choice of a task's profile, llm unless set; the repo's net key does not reach it.
// task_yolo is the owner's per-repo opt-out of a task's no-prompt mode, true unless set. machine_cap is global. Each
// is refused at the other level and with a bad value.
func TestTaskKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", "machine_cap = 3\n[repo.\"/r/app\"]\nnet = \"dev\"\ntask_net = \"dev\"\ntask_yolo = false\n[repo.\"/r/lib\"]\nnet = \"dev\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.TaskNet("/r/app") != proxy.NetDev || p.TaskNet("/r/lib") != proxy.NetLLM || p.MachineCap() != 3 {
		t.Errorf("task_net app %s, lib %s, machine_cap %d", p.TaskNet("/r/app"), p.TaskNet("/r/lib"), p.MachineCap())
	}
	if p.TaskYolo("/r/app") || !p.TaskYolo("/r/lib") || !p.TaskYolo("/r/none") {
		t.Errorf("task_yolo app %v, lib %v, no table %v; want false, true, true", p.TaskYolo("/r/app"), p.TaskYolo("/r/lib"), p.TaskYolo("/r/none"))
	}
	want := []Effective{{"task_net", "dev", FromRepo}, {"task_yolo", "false", FromRepo}, {"task_verify_retries", "0", FromDefault}, {"machine_cap", "3", FromGlobal}}
	if es := p.TaskSettings("/r/app"); !slices.Equal(es, want) {
		t.Errorf("settings %v, want %v", es, want)
	}
	if es := p.TaskSettings("/r/lib"); es[1] != (Effective{"task_yolo", "true", FromDefault}) {
		t.Errorf("lib settings %v; want task_yolo true by default", es)
	}
	empty, err := ParsePolicy("p.toml", "")
	if err != nil || empty.MachineCap() != DefaultMachineCap || empty.TaskNet("/r/app") != proxy.NetLLM || !empty.TaskYolo("/r/app") {
		t.Errorf("defaults: %v %d %s %v", err, empty.MachineCap(), empty.TaskNet("/r/app"), empty.TaskYolo("/r/app"))
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global task_net", "task_net = \"dev\"", "task_net: only allowed inside a [repo"},
		{"bad task_net", "[repo.\"/r/app\"]\ntask_net = \"wide\"", "task_net"},
		{"global task_yolo", "task_yolo = false", "task_yolo: only allowed inside a [repo"},
		{"bad task_yolo", "[repo.\"/r/app\"]\ntask_yolo = \"yes\"", "task_yolo"},
		{"global task_verify_retries", "task_verify_retries = 1", "task_verify_retries: only allowed inside a [repo"},
		{"task_verify_retries without verify", "[repo.\"/r/app\"]\ntask_verify_retries = 1", "task_verify_retries: needs a verify command"},
		{"negative task_verify_retries", "[repo.\"/r/app\"]\nverify = \"x\"\ntask_verify_retries = -1", "task_verify_retries: must be 0 to 5"},
		{"many task_verify_retries", "[repo.\"/r/app\"]\nverify = \"x\"\ntask_verify_retries = 6", "task_verify_retries: must be 0 to 5"},
		{"repo machine_cap", "[repo.\"/r/app\"]\nmachine_cap = 2", "unknown key"},
		{"zero machine_cap", "machine_cap = 0", "machine_cap: must be 1 to 16"},
		{"huge machine_cap", "machine_cap = 99", "machine_cap: must be 1 to 16"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
}

// task_verify_retries is 0 unless the repo's table sets it.
func TestTaskVerifyRetries(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nverify = \"just check\"\ntask_verify_retries = 2\n[repo.\"/r/lib\"]\nverify = \"just check\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if app, lib := p.TaskVerifyRetries("/r/app"), p.TaskVerifyRetries("/r/lib"); app != 2 || lib != 0 {
		t.Errorf("app %d, lib %d; want 2 and 0", app, lib)
	}
	if es := p.TaskSettings("/r/app"); !slices.Contains(es, Effective{"task_verify_retries", "2", FromRepo}) {
		t.Errorf("settings %v", es)
	}
}

// task_tools is the owner's per-repo list of the tools, and per tool the models, a task may pick: repo-only, each name
// a tool a task can run, each model a short identifier listed once, and a model only for a tool emu passes one to.
func TestTaskTools(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\n[repo.\"/r/app\".task_tools]\nclaude = [\"opus\", \"sonnet\"]\ncodex = []\n[repo.\"/r/lib\"]\ntool = \"claude\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root  string
		tool  tool.Tool
		model string
		ok    bool
	}{
		{"/r/app", tool.ToolClaude, "opus", true}, {"/r/app", tool.ToolClaude, "", true}, {"/r/app", tool.ToolCodex, "", true},
		{"/r/app", tool.ToolClaude, "haiku", false}, {"/r/app", tool.ToolCodex, "opus", false}, {"/r/app", tool.ToolOmp, "", false},
		{"/r/lib", tool.ToolClaude, "", false}, {"/r/lib", tool.ToolClaude, "opus", false}, {"/r/none", tool.ToolClaude, "", false},
	} {
		if err := p.CheckTaskPick(tc.root, tc.tool, tc.model); (err == nil) != tc.ok {
			t.Errorf("%s %s %q: %v; want ok=%v", tc.root, tc.tool, tc.model, err, tc.ok)
		}
	}
	var got string
	for _, e := range p.TaskSettings("/r/app") {
		if e.Key == "task_tools" {
			got = e.Value
		}
	}
	if got != "claude: opus, sonnet; codex" {
		t.Errorf("policy show task_tools %q", got)
	}
	for _, e := range p.TaskSettings("/r/lib") {
		if e.Key == "task_tools" {
			t.Errorf("an unset task_tools is shown: %v", e)
		}
	}
	tt := p.TaskTools("/r/app")
	if !reflect.DeepEqual(tt, map[string][]string{"claude": {"opus", "sonnet"}, "codex": {}}) {
		t.Errorf("TaskTools = %v", tt)
	}
	tt["claude"][0] = "changed"
	if p.TaskTools("/r/app")["claude"][0] != "opus" {
		t.Error("TaskTools hands out the policy's own list")
	}
	if tt := p.TaskTools("/r/lib"); tt != nil {
		t.Errorf("TaskTools of a repo with none = %v; want nil", tt)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", "[task_tools]\nclaude = [\"opus\"]", "task_tools: only allowed inside a [repo"},
		{"unknown tool", "[repo.\"/r/app\".task_tools]\nvim = []", "task_tools.vim"},
		{"shell", "[repo.\"/r/app\".task_tools]\nshell = []", "task_tools.shell"},
		{"a flag as a model", "[repo.\"/r/app\".task_tools]\nclaude = [\"--yolo\"]", "not a model name"},
		{"a model with spaces", "[repo.\"/r/app\".task_tools]\nclaude = [\"opus 4\"]", "not a model name"},
		{"an empty model", "[repo.\"/r/app\".task_tools]\nclaude = [\"\"]", "not a model name"},
		{"a duplicate", "[repo.\"/r/app\".task_tools]\nclaude = [\"opus\", \"opus\"]", "listed twice"},
		{"a tool with no model flag", "[repo.\"/r/app\".task_tools]\ngemini = [\"pro\"]", "no model"},
		{"not a list", "[repo.\"/r/app\"]\ntask_tools = [\"claude\"]", "task_tools"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
	if _, err := ParsePolicy("p.toml", "[repo.\"/r/app\".task_tools]\ngemini = []"); err != nil {
		t.Errorf("gemini with no models: %v", err)
	}
}

// A refusal names the one line the owner writes and where it goes, and doing that to the text of a policy that lists
// task_tools inline, as a sub-table (after another sub-table, or with no [repo."PATH"] header) or not at all loads and
// allows the pick; a second definition of the key does not load (#247).
func TestTaskPickRefusalNamesTheLine(t *testing.T) {
	const root = "/r/app"
	const head = "[repo.\"" + root + "\"]"
	const sub = "[repo.\"" + root + "\".task_tools]\n"
	const env = "[repo.\"" + root + "\".env]\nA = \"1\"\n"
	const other = "[repo.\"/r/lib\"]\ntool = \"claude\"\n"
	for _, tc := range []struct {
		name, text, old, want string // old: the existing task_tools text the owner removes
		tool                  tool.Tool
		model                 string
	}{
		{"inline", head + "\ntask_tools = { omp = [], codex = [] }\n" + env, "task_tools = { omp = [], codex = [] }\n",
			`task_tools = { codex = [], omp = ["haiku"] }`, tool.ToolOmp, "haiku"},
		{"sub-table after .env", head + "\n" + env + sub + "omp = []\n", sub + "omp = []\n",
			`task_tools = { omp = ["haiku"] }`, tool.ToolOmp, "haiku"},
		{"sub-table with no repo header", other + sub + "codex = [\"gpt-5.2\"]\n", sub + "codex = [\"gpt-5.2\"]\n",
			`task_tools = { codex = ["gpt-5.2"], omp = [] }`, tool.ToolOmp, ""},
		{"none", head + "\ntool = \"claude\"\n" + env, "", `task_tools = { gemini = [] }`, tool.ToolGemini, ""},
		{"no repo table", other, "", `task_tools = { claude = [] }`, tool.ToolClaude, ""},
	} {
		p, err := ParsePolicy("p.toml", tc.text)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		err = p.CheckTaskPick(root, tc.tool, tc.model)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v; want a refusal containing %q", tc.name, err, tc.want)
		}
		says := []string{"under " + head, "add that header at the end of the file"}
		if tc.old != "" {
			says = append(says, "delete the whole "+strings.TrimSuffix(sub, "\n")+" table")
		}
		for _, say := range says {
			if !strings.Contains(err.Error(), say) {
				t.Errorf("%s: the refusal does not say %q: %v", tc.name, say, err)
			}
		}
		// Do as told: remove the existing task_tools, then put the line under the repo's header, added if absent.
		fixed := strings.Replace(tc.text, tc.old, "", 1)
		if !strings.Contains(fixed, head+"\n") {
			fixed += head + "\n"
		}
		fixed = strings.Replace(fixed, head+"\n", head+"\n"+tc.want+"\n", 1)
		q, err := ParsePolicy("p.toml", fixed)
		if err != nil {
			t.Fatalf("%s: the edited policy does not load: %v\n%s", tc.name, err, fixed)
		}
		if err := q.CheckTaskPick(root, tc.tool, tc.model); err != nil {
			t.Errorf("%s: after the edit: %v", tc.name, err)
		}
	}
	if _, err := ParsePolicy("p.toml", head+"\ntask_tools = { omp = [] }\n"+sub+"omp = []\n"); err == nil {
		t.Errorf("both forms of task_tools loaded; the refusal's warning would be wrong")
	}
}

// A model for a tool emu passes none to cannot be listed, so the refusal says so and prints no line that lists it; an
// unlisted such tool still gets the line that allows it on its default model (#247).
func TestTaskPickRefusalForAToolThatTakesNoModel(t *testing.T) {
	const root = "/r/app"
	for _, tc := range []struct{ name, repoText, line string }{
		{"no list", "tool = \"claude\"\n", `task_tools = { gemini = [] }`},
		{"unlisted", "task_tools = { omp = [] }\n", `task_tools = { gemini = [], omp = [] }`},
		{"listed", "task_tools = { gemini = [] }\n", ""},
	} {
		p, err := ParsePolicy("p.toml", "[repo.\""+root+"\"]\n"+tc.repoText)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		err = p.CheckTaskPick(root, tool.ToolGemini, "pro")
		if err == nil || !strings.Contains(err.Error(), "emu passes no model to the gemini tool") {
			t.Fatalf("%s: %v; want a refusal saying gemini takes no model", tc.name, err)
		}
		if strings.Contains(err.Error(), `"pro"`) {
			t.Errorf("%s: the refusal prints a line that cannot load: %v", tc.name, err)
		}
		if got := strings.Contains(err.Error(), "task_tools = {"); got != (tc.line != "") || !strings.Contains(err.Error(), tc.line) {
			t.Errorf("%s: %v; want the line %q", tc.name, err, tc.line)
		}
	}
}

func TestIssuesRepoFixNamesTheLine(t *testing.T) {
	got := IssuesRepoFix("/etc/emu/policy.toml", "/r/app")
	for _, want := range []string{`issues_repo = "owner/name"`, `[repo."/r/app"]`, "/etc/emu/policy.toml"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}

// The refusal names the policy file the policy was read from, not a default location, and quotes it in the try line.
func TestTaskPickRefusalNamesTheLoadedPolicyFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my config")
	root := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, PolicyFile)
	for _, text := range []string{"", "[repo.\"" + root + "\"]\ntool = \"claude\"\n"} { // no file, then no task_tools
		if text != "" {
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		p, err := LoadPolicy(dir)
		if err != nil {
			t.Fatal(err)
		}
		err = p.CheckTaskPick(root, tool.ToolClaude, "opus")
		var r sys.Refusal
		if !errors.As(err, &r) {
			t.Fatalf("%v is not a refusal", err)
		}
		if !strings.Contains(r.What, file) || r.Try != "${EDITOR:-vi} "+sys.ShellQuote(file) {
			t.Errorf("refusal %+v does not name %s", r, file)
		}
	}
}
