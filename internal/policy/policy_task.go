package policy

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// DefaultMachineCap is machine_cap when the policy sets none: two of the task sessions, schedule ticks and macOS VMs
// the machine cap counts (docs/design/host-tasks.md section 4.7), on a workstation that may also run CI.
const DefaultMachineCap = 2

// maxMachineCap bounds machine_cap: each counted unit is a whole session with its own CPU and memory caps.
const maxMachineCap = 16

// parseMachineCap checks the global machine_cap key: how many task sessions, schedule ticks and macOS VMs run at once
// (D-127, D-136). nil is unset.
func (p *Policy) parseMachineCap(name string, v *int) []error {
	if v == nil {
		return nil
	}
	if *v < 1 || *v > maxMachineCap {
		return []error{fmt.Errorf("%s: machine_cap: must be 1 to %d, got %d", name, maxMachineCap, *v)}
	}
	p.machineCap = *v
	return nil
}

// MachineCap is the machine cap: machine_cap, else DefaultMachineCap.
func (p *Policy) MachineCap() int {
	if p.machineCap == 0 {
		return DefaultMachineCap
	}
	return p.machineCap
}

// resolveTaskNet checks the repo-only task_net key: the egress profile the repo's tasks start on. Only the owner
// writes it; emu task start takes no profile, so a caller can never widen it (docs/design/host-tasks.md section 5.1,
// D-137).
func resolveTaskNet(v *string, check func(key string, err error)) *proxy.NetProfile {
	if v == nil {
		return nil
	}
	n, err := proxy.ParseNetProfile(*v)
	check("task_net", err)
	return &n
}

// TaskNet is the profile the tasks of the repo at root start on: its task_net, else llm.
func (p *Policy) TaskNet(root string) proxy.NetProfile {
	if n := p.table(root).taskNet; n != nil {
		return *n
	}
	return proxy.NetLLM
}

// TaskYolo reports whether the tasks of the repo at root run their tool in its no-prompt mode (what --yolo maps to):
// the repo's task_yolo, else true. Only the owner writes it; no caller of emu task start can set it (D-139).
func (p *Policy) TaskYolo(root string) bool {
	if y := p.table(root).taskYolo; y != nil {
		return *y
	}
	return true
}

// maxTaskVerifyRetries bounds task_verify_retries: each retry is a whole session and a verify run, with nobody watching.
const maxTaskVerifyRetries = 5

// resolveTaskVerifyRetries checks the repo-only task_verify_retries key: how many times a task's runner resumes the
// agent on a failed verify (D-624). Like verify_timeout it needs a verify command. nil is 0, the default.
func resolveTaskVerifyRetries(v *int, hasVerify bool, check func(key string, err error)) int {
	switch {
	case v == nil:
		return 0
	case *v < 0 || *v > maxTaskVerifyRetries:
		check("task_verify_retries", fmt.Errorf("must be 0 to %d, got %d", maxTaskVerifyRetries, *v))
	case !hasVerify:
		check("task_verify_retries", errors.New("needs a verify command: set verify in the same [repo] table"))
	}
	return *v
}

// TaskVerifyRetries is how many sessions a task's runner may resume on a failed verify in the repo at root; 0 is none.
func (p *Policy) TaskVerifyRetries(root string) int { return p.table(root).taskRetries }

// TaskToolNames are the tools the repo at root's task_tools lists, sorted; none when it sets no task_tools.
func (p *Policy) TaskToolNames(root string) []string {
	return slices.Sorted(maps.Keys(p.table(root).taskTools))
}

// TaskTools is a copy of the repo at root's task_tools: each tool with the models a task may pick on it (empty: the
// tool's default only); nil when it sets none.
func (p *Policy) TaskTools(root string) map[string][]string {
	list := p.table(root).taskTools
	if list == nil {
		return nil
	}
	out := make(map[string][]string, len(list))
	for name, models := range list {
		out[name] = append([]string{}, models...)
	}
	return out
}

// TaskToolsList is the repo at root's task_tools as `emu policy show` prints it (`claude: opus, sonnet; codex`), or ""
// when it sets none. Every name and model in it passed resolveTaskTools, so the text holds only tool names and model
// identifiers.
func (p *Policy) TaskToolsList(root string) string {
	return formatTaskTools(p.table(root).taskTools)
}

// TaskSettings are task_net, task_yolo, task_verify_retries and machine_cap as `emu policy show` prints them for the
// repo at root.
func (p *Policy) TaskSettings(root string) []Effective {
	t := p.table(root)
	net := Effective{"task_net", string(proxy.NetLLM), FromDefault}
	if t.taskNet != nil {
		net = Effective{"task_net", string(*t.taskNet), FromRepo}
	}
	yolo := Effective{"task_yolo", "true", FromDefault}
	if t.taskYolo != nil {
		yolo = Effective{"task_yolo", strconv.FormatBool(*t.taskYolo), FromRepo}
	}
	retries := Effective{"task_verify_retries", strconv.Itoa(t.taskRetries), FromDefault}
	if t.taskRetries != 0 {
		retries.Source = FromRepo
	}
	capSrc := FromDefault
	if p.machineCap != 0 {
		capSrc = FromGlobal
	}
	out := []Effective{net, yolo, retries, {"machine_cap", strconv.Itoa(p.MachineCap()), capSrc}}
	if t.taskTools != nil {
		out = append(out, Effective{"task_tools", formatTaskTools(t.taskTools), FromRepo})
	}
	return out
}

// resolveTaskTools checks the repo-only task_tools key: a table from a tool name to the models a task may pick on it
// (D-154). Each name is a tool a task can run, each model a short identifier (tool.ParseModel) listed once, and a tool
// emu passes no model to may only be listed with no models. An empty list allows the tool on its own default model.
func resolveTaskTools(v any, check func(key string, err error)) map[string][]string {
	if v == nil {
		return nil
	}
	table, ok := v.(map[string]any)
	if !ok || len(table) == 0 {
		check("task_tools", errors.New("must be a table of tool = [models], such as claude = [\"opus\"]"))
		return nil
	}
	out := make(map[string][]string, len(table))
	for _, name := range slices.Sorted(maps.Keys(table)) {
		key := "task_tools." + name
		models, ok := stringList(table[name])
		if !ok {
			check(key, errors.New("must be a list of model names"))
			continue
		}
		out[name] = models
		t, err := tool.ParseTool(name)
		if err == nil && t == tool.ToolShell {
			err = errors.New("the shell tool takes no prompt, so a task cannot run it")
		}
		if err != nil {
			check(key, err)
			continue
		}
		seen := map[string]bool{}
		for _, m := range models {
			_, err := tool.ParseModel(m)
			if err == nil {
				_, err = tool.ModelArgs(t, m)
			}
			if err == nil && seen[m] {
				err = fmt.Errorf("%q is listed twice", m)
			}
			check(key, err)
			seen[m] = true
		}
	}
	return out
}

// stringList is v as a list of strings, [] for an empty list.
func stringList(v any) ([]string, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// formatTaskTools is task_tools as emu policy show prints it: each tool with its models, e.g. `claude: opus, sonnet;
// codex` (a tool listed with no models runs on its own default).
func formatTaskTools(v map[string][]string) string {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(v)) {
		if len(v[name]) == 0 {
			parts = append(parts, name)
			continue
		}
		parts = append(parts, name+": "+strings.Join(v[name], ", "))
	}
	return strings.Join(parts, "; ")
}

// PolicyPath is the policy file p was read from, as the owner edits it (<config dir>/policy.toml, also when the file
// does not exist yet); PolicyFile alone for a policy not read from a directory.
func (p *Policy) PolicyPath() string {
	if p == nil || p.file == "" {
		return PolicyFile
	}
	return p.file
}

// EditPolicyTry is the try line of a refusal that only the owner's edit of the policy file at path gets past: emu
// writes nothing there, and a session never reads the file.
func EditPolicyTry(path string) string { return "${EDITOR:-vi} " + sys.ShellQuote(path) }

// repoTable is the policy.toml table header of the repo at root, as the owner writes it.
func repoTable(root string) string {
	if root == "" {
		root = "/abs/path/to/repo"
	}
	return "[repo." + strconv.Quote(root) + "]"
}

// IssuesRepoFix is what a refusal for a repo with no issues_repo tells the owner to write: the line, and where. The
// key is unset, so adding it cannot duplicate one; the tracker is the owner's to name, so owner/name stays a
// placeholder (emu never derives it from the repo).
func IssuesRepoFix(path, root string) string {
	return "add the line issues_repo = \"owner/name\" to the " + repoTable(root) + " table of " + path + ", among its keys " +
		"and before any sub-table such as .env"
}

// taskToolsFix is what a task_tools refusal tells the owner to write so the pick (tool t, model model, either may be
// "") is allowed: the one task_tools line, the repo's current list kept and the pick added. A repo may define
// task_tools as an inline key or as a [repo."PATH".task_tools] sub-table but not both (TOML refuses a key defined
// twice and the whole policy stops loading), so the text says to delete whichever exists. The line goes under the
// repo's own header, never where a sub-table stood: there it would join whatever table precedes it.
func taskToolsFix(path, root string, list map[string][]string, t tool.Tool, model string) string {
	if t == tool.ToolShell {
		return "" // a task cannot run the shell tool; no line allows it
	}
	next := make(map[string][]string, len(list)+1)
	for name, models := range list {
		next[name] = slices.Clone(models)
	}
	models := next[string(t)]
	if model != "" && !slices.Contains(models, model) {
		models = append(models, model)
	}
	if models == nil {
		models = []string{}
	}
	next[string(t)] = models
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(next)) {
		quoted := make([]string, len(next[name]))
		for i, m := range next[name] {
			quoted[i] = strconv.Quote(m)
		}
		parts = append(parts, name+" = ["+strings.Join(quoted, ", ")+"]")
	}
	line := "task_tools = { " + strings.Join(parts, ", ") + " }"
	header := repoTable(root)
	under := "under " + header + " in " + path + " (add that header at the end of the file if it is not there), " +
		"among its keys and before any sub-table such as .env"
	if list == nil {
		return "add the line " + line + " " + under
	}
	return "replace the repo's existing task_tools with the one line " + line + ": delete the inline key, or delete the whole " +
		strings.TrimSuffix(header, "]") + ".task_tools] table, and put the line " + under + "; defining task_tools both ways stops the policy loading"
}

// CheckTaskPick refuses a task's choice of tool t and model (either may be "": the policy's tool, and the tool's own
// default model) unless the owner's task_tools for the repo at root lists it. t is the tool the task would run when it
// named none. A model needs its tool listed and the model among that tool's; a repo with no list allows no choice,
// since a caller can never widen what the owner set (D-154). The refusal says what is listed and the one line the owner writes to allow the pick.
func (p *Policy) CheckTaskPick(root string, t tool.Tool, model string) error {
	list := p.table(root).taskTools
	path := p.PolicyPath()
	try := EditPolicyTry(path)
	fix := func() string {
		note, want := "", model
		if model != "" && t != tool.ToolShell && !tool.TakesModel(t) {
			// No line can list this model (the policy would not load), at most the tool on its default one.
			note, want = fmt.Sprintf("; emu passes no model to the %s tool, so start it without a model", t), ""
			if _, ok := list[string(t)]; ok {
				return note
			}
		}
		if f := taskToolsFix(path, root, list, t, want); f != "" {
			return note + "; the owner can allow it: " + f
		}
		return note
	}
	if list == nil {
		return sys.Refuse(path+" sets no task_tools for "+root+", so a task runs its default tool on the default model "+
			"(start without --tool and --model)"+fix(), try)
	}
	models, ok := list[string(t)]
	if !ok {
		return sys.Refuse(fmt.Sprintf("the %s tool is not in task_tools for %s (listed: %s)%s", t, root, formatTaskTools(list), fix()), try)
	}
	if model != "" && !slices.Contains(models, model) {
		listed := "none: the tool's default model only"
		if len(models) > 0 {
			listed = strings.Join(models, ", ")
		}
		return sys.Refuse(fmt.Sprintf("the model %s is not in task_tools for the %s tool in %s (listed: %s)%s", model, t, root, listed, fix()), try)
	}
	return nil
}
