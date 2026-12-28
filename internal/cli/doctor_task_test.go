package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

// proxyCurrent is a running proxy that serves the current allowlist.
func proxyCurrent() (bool, string, error) { return true, "", nil }

// taskDoctorFor is what emu doctor --task reads of the repo at root under the policy text, which may name the root
// with %[1]q, for a repo whose tracked files show langs.
func taskDoctorFor(t *testing.T, root, text string, langs ...repo.Lang) taskDoctor {
	t.Helper()
	if strings.Contains(text, "%[1]q") {
		text = fmt.Sprintf(text, root)
	}
	p, err := policy.ParsePolicy("policy.toml", text)
	if err != nil {
		t.Fatal(err)
	}
	opts, _, err := emu.ScanRunArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := p.Apply(&opts, root, driver.Defaults{})
	return taskDoctor{root: root, policy: p, settings: settings, hookPolicy: hookPolicyOf(&opts), langs: langs, proxy: proxyCurrent}
}

func TestDoctorTaskMemoryOverTheVMCap(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	with := func(text string, gb uint64, fromPolicy bool) map[string]doctorCheck {
		d := taskDoctorFor(t, root, text, repo.LangGo)
		d.memCap = func() (uint64, bool, error) { return gb, fromPolicy, nil }
		return checksByName(t, taskChecks(d))
	}
	const table = `machine_cap = 2
[repo.%[1]q]
tool = "claude"
mem = "%s"
`
	over := with(fmt.Sprintf(table, root, "16g"), 24, false)["memory"]
	if over.State != checkMissing || over.Required || !strings.Contains(over.Detail, "mem 16g") ||
		!strings.Contains(over.Detail, "34 GiB") || !strings.Contains(over.Detail, "24 GiB VM memory cap (half the host's memory)") ||
		!strings.Contains(over.Fix, "vm_mem") {
		t.Errorf("mem x machine_cap over the cap: %+v", over)
	}
	if over.Brief != "memory: extra tasks are refused, or queued with --wait" ||
		!strings.Contains(over.Detail, "a task over the cap is refused, or with emu task start --wait queued until there is room") {
		t.Errorf("what happens over the cap: %+v", over)
	}
	if c := with(fmt.Sprintf(table, root, "16g"), 24, true)["memory"]; !strings.Contains(c.Detail, "(vm_mem)") {
		t.Errorf("a cap that vm_mem set names it: %+v", c)
	}
	// 2 x 11 GiB + the 2 GiB proxy VM is exactly 24 GiB: it fits.
	if c, ok := with(fmt.Sprintf(table, root, "11g"), 24, false)["memory"]; ok {
		t.Errorf("a product that fits the cap reports nothing: %+v", c)
	}
	// Each session's VM rounds its mem up to whole GiB: three of 1536m are 2 GiB each, 8 GiB with the proxy VM.
	const frac = "machine_cap = 3\n[repo.%[1]q]\ntool = \"claude\"\nmem = \"1536m\"\n"
	if c := with(frac, 7, false)["memory"]; c.State != checkMissing || !strings.Contains(c.Detail, "= 8 GiB") {
		t.Errorf("a fractional-GiB mem over the cap: %+v", c)
	}
	if c, ok := with(frac, 8, false)["memory"]; ok {
		t.Errorf("a fractional-GiB mem that fits once rounded up reports nothing: %+v", c)
	}
	if c, ok := with("machine_cap = 2\n", 24, false)["memory"]; ok {
		t.Errorf("no mem set reports nothing: %+v", c)
	}
}

// A session with docker = true gets the engine's memory in its VM too (D-474), so the memory line counts it.
func TestDoctorTaskMemoryCountsDocker(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte("vm_mem = \"16g\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	def := vm.NewLinux(&config.Config{ConfigDir: cfg}).Defaults()
	with := func(table string, gb uint64) (doctorCheck, bool) {
		d := taskDoctorFor(t, root, "machine_cap = 2\n[repo.%[1]q]\ntool = \"claude\"\n"+table, repo.LangGo)
		opts, _, err := emu.ScanRunArgs(nil)
		if err != nil {
			t.Fatal(err)
		}
		d.settings = d.policy.Apply(&opts, root, def)
		d.docker, d.dockerMem = opts.Docker, opts.DockerMem
		d.memCap = func() (uint64, bool, error) { return gb, false, nil }
		c, ok := checksByName(t, taskChecks(d))["memory"]
		return c, ok
	}
	// The default mem is 6g and docker_mem is as much again: 2 x 12 GiB + the proxy VM.
	c, _ := with("docker = true\n", 16)
	if c.State != checkMissing || !strings.Contains(c.Detail, "(mem 6g (default) + docker_mem 6g (as mem)) x machine_cap 2") ||
		!strings.Contains(c.Detail, "= 26 GiB") || !strings.Contains(c.Fix, "docker_mem") {
		t.Errorf("docker_mem as mem: %+v", c)
	}
	if c, ok := with("", 16); ok {
		t.Errorf("without docker the sessions fit: %+v", c)
	}
	c, _ = with("docker = true\ndocker_mem = \"4g\"\n", 16)
	if !strings.Contains(c.Detail, "docker_mem 4g (repo)") || !strings.Contains(c.Detail, "= 22 GiB") {
		t.Errorf("an explicit docker_mem: %+v", c)
	}
	if c, ok := with("docker = true\ndocker_mem = \"4g\"\n", 22); ok {
		t.Errorf("sessions that fit with their docker_mem report nothing: %+v", c)
	}
}

// A lead agent launched on a repo whose tasks cannot start is refused at launch with the policy line that fixes it; a
// repo that can start tasks but lacks advice (a registry for its language, a verify command) launches with notes.
func TestLeadPreflight(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	var out bytes.Buffer
	err := leadPreflight(&out, root, taskChecks(taskDoctorFor(t, root, "", repo.LangGo)))
	if err == nil || !strings.Contains(err.Error(), "tasks cannot start in this repo") || !strings.Contains(err.Error(), "tool = ") || out.Len() != 0 {
		t.Errorf("no tool: err %v, output %q", err, out.String())
	}
	out.Reset()
	if err := leadPreflight(&out, root, taskChecks(taskDoctorFor(t, root, "tool = \"claude\"\n", repo.LangGo))); err != nil {
		t.Fatalf("a repo that can start tasks is refused: %v", err)
	}
	got := out.String()
	for _, want := range []string{"note: tasks here are limited", "go modules: no package registry", "verify: ", "try: emu doctor --task "} {
		if !strings.Contains(got, want) {
			t.Errorf("notes lack %q:\n%s", want, got)
		}
	}
	// One line each, short enough not to wrap: the reasons are in the report the try line names.
	for _, line := range strings.Split(got, "\n") {
		if !strings.Contains(line, "try: ") && len(line) > 80 {
			t.Errorf("a launch line of %d characters: %q", len(line), line)
		}
	}
}

// checksByName indexes checks by name; every name must be unique.
func checksByName(t *testing.T, checks []doctorCheck) map[string]doctorCheck {
	t.Helper()
	out := map[string]doctorCheck{}
	for _, c := range checks {
		if _, dup := out[c.Name]; dup {
			t.Fatalf("check %q reported twice", c.Name)
		}
		if c.Route != doctorTasks {
			t.Errorf("%s: route %q, want %q", c.Name, c.Route, doctorTasks)
		}
		out[c.Name] = c
	}
	return out
}

// A fresh policy cannot start a Go repo's task, and the checks name each policy line the reference's checklist sets;
// with those lines in place every check passes, and only the task start check decides the exit status.
func TestDoctorTaskFreshPolicyThenChecklist(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	fresh := checksByName(t, taskChecks(taskDoctorFor(t, root, "", repo.LangGo)))
	start := fresh["task start"]
	if start.State != checkMissing || !start.Required || !strings.Contains(start.Detail, "sets no tool") ||
		!strings.Contains(start.Fix, `tool = "claude"`) || !strings.Contains(start.Fix, fmt.Sprintf("[repo.%q]", root)) {
		t.Errorf("task start on a fresh policy: %+v", start)
	}
	if c := fresh["worker network"]; c.State != checkOK || !strings.Contains(c.Detail, "task_net llm (default)") {
		t.Errorf("worker network: %+v", c)
	}
	if c := fresh["go modules"]; c.State != checkMissing || c.Required || !strings.Contains(c.Fix, `task_net = "dev"`) {
		t.Errorf("go modules on llm: %+v", c)
	}
	if c := fresh["issues_repo"]; c.State != checkMissing || c.Required || !strings.Contains(c.Detail, "neither a lead agent nor tasks can read issues") ||
		!strings.Contains(c.Fix, `issues_repo = "OWNER/NAME"`) {
		t.Errorf("issues_repo unset: %+v", c)
	}
	if c := fresh["verify"]; c.State != checkMissing || c.Required || !strings.Contains(c.Fix, "verify = ") {
		t.Errorf("verify unset: %+v", c)
	}
	if c := fresh["caps"]; !strings.Contains(c.Detail, "machine_cap 2 (default)") || !strings.Contains(c.Detail, "timeout 8h (default)") {
		t.Errorf("caps: %+v", c)
	}
	var out bytes.Buffer
	if err := reportDoctor(&out, taskChecks(taskDoctorFor(t, root, "", repo.LangGo)), false); err == nil || !strings.Contains(err.Error(), "1 required") {
		t.Errorf("a repo whose tasks cannot start: %v, want one required check failed\n%s", err, out.String())
	}

	ready := checksByName(t, taskChecks(taskDoctorFor(t, root, `machine_cap = 3
[repo.%[1]q]
tool = "claude"
task_net = "dev"
verify = "go test ./..."
issues_repo = "acme/app"
`, repo.LangGo)))
	for name, c := range ready {
		if c.State != checkOK {
			t.Errorf("%s after the checklist: %+v", name, c)
		}
	}
	if c := ready["task start"]; !strings.Contains(c.Detail, "runs claude (policy [repo])") || !strings.Contains(c.Detail, "no task_tools") {
		t.Errorf("task start: %+v", c)
	}
	if c := ready["go modules"]; !strings.Contains(c.Detail, "GOPROXY") {
		t.Errorf("go modules on dev: %+v", c)
	}
	if c := ready["worker network"]; !strings.Contains(c.Detail, "task_net dev (policy [repo])") {
		t.Errorf("worker network: %+v", c)
	}
	if c := ready["caps"]; !strings.Contains(c.Detail, "machine_cap 3 (policy)") {
		t.Errorf("caps: %+v", c)
	}
	if c := ready["verify"]; !strings.Contains(c.Detail, `"go test ./..."`) || !strings.Contains(c.Detail, "verify_timeout 30m") {
		t.Errorf("verify: %+v", c)
	}
	out.Reset()
	if err := reportDoctor(&out, taskChecks(taskDoctorFor(t, root, `[repo.%[1]q]
tool = "claude"
`, repo.LangGo, repo.LangNode)), false); err != nil {
		t.Errorf("advice alone must not fail the report: %v\n%s", err, out.String())
	}
}

// The task start check is the refusal emu task start gives: a policy tool that runs no task fails it, while task_tools
// lets a start that names a listed tool run without a policy tool.
func TestDoctorTaskStart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	for _, tc := range []struct {
		name, text string
		ok         bool
		detail     string
	}{
		{"global tool", `tool = "codex"`, true, "runs codex (policy)"},
		{"tool and task_tools", "[repo.%[1]q]\ntool = \"claude\"\ntask_tools = { claude = [\"opus\"], omp = [] }\n", true, "task_tools (claude: opus; omp)"},
		{"task_tools without a tool", "[repo.%[1]q]\ntask_tools = { codex = [] }\n", true, "a start that names a tool from task_tools (codex) runs"},
		{"shell", `tool = "shell"`, false, "takes no prompt"},
		{"nothing", "", false, "sets no tool"},
	} {
		c := taskStartCheck(taskDoctorFor(t, root, tc.text), "T")
		if (c.State == checkOK) != tc.ok || !strings.Contains(c.Detail, tc.detail) || !c.Required {
			t.Errorf("%s: %+v; want ok=%v and a detail with %q", tc.name, c, tc.ok, tc.detail)
		}
		if !tc.ok && c.Fix == "" {
			t.Errorf("%s: a failed start check names no fix", tc.name)
		}
	}
}

// Each language the repo uses gets its own line, on llm as advice naming task_net and on dev as what reaches its
// registry; a repo with no recognised language gets none.
func TestDoctorTaskLanguages(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	all := []repo.Lang{repo.LangRust, repo.LangNode, repo.LangSwift, repo.LangElixir, repo.LangGo, repo.LangPython}
	llm := checksByName(t, taskChecks(taskDoctorFor(t, root, `tool = "claude"`, all...)))
	dev := checksByName(t, taskChecks(taskDoctorFor(t, root, "tool = \"claude\"\n[repo.%[1]q]\ntask_net = \"dev\"\n", all...)))
	for _, l := range all {
		name := langReach[l].name
		if c := llm[name]; c.State != checkMissing || c.Required || !strings.Contains(c.Fix, `task_net = "dev"`) {
			t.Errorf("%s on llm: %+v", name, c)
		}
		if c := dev[name]; c.State != checkOK || c.Detail != langReach[l].dev {
			t.Errorf("%s on dev: %+v", name, c)
		}
	}
	// With llm_registry an llm task installs packages, except Swift's, which come from GitHub.
	keyed := checksByName(t, taskChecks(taskDoctorFor(t, root, "tool = \"claude\"\n[repo.%[1]q]\nllm_registry = true\n", all...)))
	for _, l := range all {
		c := keyed[langReach[l].name]
		if l == repo.LangSwift {
			if c.State != checkMissing || strings.Contains(c.Fix, "llm_registry") {
				t.Errorf("swift with llm_registry: %+v", c)
			}
			continue
		}
		if c.State != checkOK || c.Detail != langReach[l].llm {
			t.Errorf("%s with llm_registry: %+v", c.Name, c)
		}
		if fix := llm[c.Name].Fix; !strings.Contains(fix, "llm_registry = true") {
			t.Errorf("%s without the key: fix %q does not name it", c.Name, fix)
		}
	}
	if c := keyed["worker network"]; !strings.Contains(c.Detail, "with llm_registry, the registry proxy") {
		t.Errorf("worker network with llm_registry: %+v", c)
	}
	none := taskChecks(taskDoctorFor(t, root, `tool = "claude"`))
	for _, c := range none {
		for _, r := range langReach {
			if c.Name == r.name {
				t.Errorf("a repo with no recognised language got %q", c.Name)
			}
		}
	}
}

// The proxy line says when the running proxy serves an older allowlist, which refuses every start while a session runs.
func TestDoctorTaskProxy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state func() (bool, string, error)
		want  checkState
		fix   string
	}{
		{"current", proxyCurrent, checkOK, ""},
		{"stopped", func() (bool, string, error) { return false, "", nil }, checkSkipped, ""},
		{"stale", func() (bool, string, error) { return true, "older", nil }, checkMissing, "emu reload"},
		{"unreadable", func() (bool, string, error) { return true, "", errors.New("render failed") }, checkSkipped, ""},
	} {
		c := proxyCheck(tc.state)
		if c.State != tc.want || c.Required || !strings.HasPrefix(c.Fix, tc.fix) || (tc.fix == "") != (c.Fix == "") {
			t.Errorf("%s: %+v", tc.name, c)
		}
	}
}

// emu doctor --task reads the repo from the host: its resolved root, the policy file and the languages of its tracked
// files.
func TestHostTaskDoctorReadsTheRepo(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "add", "go.mod").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &config.Config{ConfigDir: t.TempDir(), TmpDir: t.TempDir(), StateDir: t.TempDir()}
	// The policy tool needs a credential a task can use, here a key in the env file.
	if err := os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte("ANTHROPIC_API_KEY=k\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("[repo.%q]\ntool = \"claude\"\ntask_net = \"dev\"\n", root)
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := hostTaskDoctor(context.Background(), c, dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.root != root || len(d.langs) != 1 || d.langs[0] != repo.LangGo {
		t.Fatalf("root %s langs %v; want %s and go", d.root, d.langs, root)
	}
	d.proxy = proxyCurrent
	byName := checksByName(t, taskChecks(d))
	if byName["task start"].State != checkOK || byName["go modules"].State != checkOK {
		t.Errorf("checks: %+v", byName)
	}
}

// A task_tools tool with no shared login is a finding naming it and `emu login add`; one with a login, and the repo's
// default tool, are not.
func TestDoctorTaskToolsNeedLogins(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	const text = "[repo.%[1]q]\ntool = \"claude\"\ntask_net = \"dev\"\ntask_tools = { claude = [], codex = [], omp = [] }\n"
	td := taskDoctorFor(t, root, text)
	td.logins = []string{"codex"}
	byName := checksByName(t, taskChecks(td))
	c, ok := byName["login omp"]
	if !ok || c.State != checkMissing || !strings.Contains(c.Fix, "emu login add omp") || !strings.Contains(c.Detail, "omp") || c.Required {
		t.Errorf("login omp: %+v", c)
	}
	for _, name := range []string{"login codex", "login claude"} {
		if _, ok := byName[name]; ok {
			t.Errorf("%s reported: it has a login or is the default tool", name)
		}
	}
}

// A claude entry in task_tools with no key in the env file is a finding with the fix; a held key (a command-sourced one
// included, which is never run), a repo without claude in task_tools and an unreadable env file are not.
func TestDoctorTaskToolsNeedKeys(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	with := func(text string, held bool, err error) map[string]doctorCheck {
		td := taskDoctorFor(t, root, text)
		td.holdsKey = func(string) (bool, error) { return held, err }
		return checksByName(t, taskChecks(td))
	}
	const claude = "[repo.%[1]q]\ntool = \"codex\"\ntask_tools = { claude = [], codex = [] }\n"
	c, ok := with(claude, false, nil)["key claude"]
	if !ok || c.State != checkMissing || c.Required || !strings.Contains(c.Fix, "CLAUDE_CODE_OAUTH_TOKEN") || !strings.Contains(c.Detail, "cannot log in") {
		t.Errorf("claude without a key: %+v", c)
	}
	if c, ok := with(claude, true, nil)["key claude"]; ok {
		t.Errorf("a held key reported: %+v", c)
	}
	if c := with(claude, false, errors.New("boom\nmore"))["key claude"]; c.State != checkSkipped || strings.Contains(c.Detail, "more") {
		t.Errorf("an unreadable env file: %+v", c)
	}
	if c, ok := with("[repo.%[1]q]\ntool = \"codex\"\ntask_tools = { codex = [] }\n", false, nil)["key claude"]; ok {
		t.Errorf("no claude in task_tools: %+v", c)
	}
}

// emu lead TOOL gives tasks TOOL when the policy names none, so the launch passes where that tool can authenticate a
// task and is refused, naming how to fix it, where no start could authenticate. A policy tool still wins.
func TestLeadPreflightTaskToolAndLogin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	const claude = "[repo.%[1]q]\ntool = \"claude\"\n"
	for _, tc := range []struct {
		name, text string
		logins     []string
		refusal    string
	}{
		{"the lead's tool", "", []string{"omp"}, ""},
		{"the lead's tool with no login", "", nil, "emu login add omp"},
		{"a policy tool wins over the lead's", claude, []string{"omp"}, "CLAUDE_CODE_OAUTH_TOKEN"},
		{"a listed tool can authenticate", claude + "task_tools = { omp = [] }\n", []string{"omp"}, ""},
	} {
		td := taskDoctorFor(t, root, tc.text)
		td.leadTool, td.logins = tool.ToolOmp, tc.logins
		td.holdsKey = func(string) (bool, error) { return false, nil }
		err := leadPreflight(io.Discard, root, taskChecks(td))
		switch {
		case tc.refusal == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)):
			t.Errorf("%s: err %v; want a refusal naming %q", tc.name, err, tc.refusal)
		}
	}
}
