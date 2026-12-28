package taskctl

import (
	"slices"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	toolpkg "github.com/jpease/emu/internal/tool"
)

// infoTool is task_info: what a task of the bound repo can run and reach, read from the owner's policy at each call
// (#246, D-557), so a lead agent plans with the owner's limits instead of learning them from refusals.
func infoTool() tool {
	return tool{
		name: "task_info",
		desc: "What a task of the bound repo can run and reach, from the owner's policy as it stands now (read at each " +
			"call, so an edit the owner made since shows here at once, which task_start's description may not until " +
			"tools/list is asked again): the tool a start without tool runs (the policy tool, else the lead's own; null when neither), task_tools " +
			"(each tool with the models a start may pick; null when the owner set none, so tool and model are refused), " +
			"machine_cap and slots_in_use (task sessions and schedule ticks of every repo running now; null when emu " +
			"cannot count them), capacity (the use of every limit now: machine_cap, the VM slots, vm_mem or container_mem in GiB and free " +
			"disk; null where the host has no such limit or emu cannot read it), task_net, llm_registry (whether a task on " +
			"llm installs packages through emu's registry proxy), task_yolo, the caps each task runs under, and whether issues_repo, verify and commit hooks are set. Names and settings only. Call it before " +
			"you plan a batch: more tasks than machine_cap minus slots_in_use refuse or queue. Takes no arguments and " +
			"changes nothing.",
		run: (*Server).info,
	}
}

// infoDoc is task_info's answer. Every value is the owner's policy or emu's own count; none is session text, a path,
// a command or a credential.
type infoDoc struct {
	Tool        *string             `json:"tool"`
	TaskTools   map[string][]string `json:"task_tools"`
	MachineCap  int                 `json:"machine_cap"`
	SlotsInUse  *int                `json:"slots_in_use"` // Capacity's machine_cap.in_use
	Capacity    emu.CapacityTotals  `json:"capacity"`     // the totals of emu ls, without the holders
	TaskNet     string              `json:"task_net"`
	LLMRegistry bool                `json:"llm_registry"`
	TaskYolo    bool                `json:"task_yolo"`
	Caps        map[string]capDoc   `json:"caps"`
	IssuesRepo  bool                `json:"issues_repo_set"`
	Verify      bool                `json:"verify_set"`
	CommitHooks bool                `json:"commit_hooks_set"`
	Note        string              `json:"note"`
}

// capDoc is one cap's value and where it came from: repo, global or default (the route's own when the policy sets
// none).
type capDoc struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

// infoCaps are the caps task_info reports, as emu policy show names them.
var infoCaps = []string{"mem", "cpus", "timeout", "idle_timeout", "min_free"}

// infoOf is task_info's answer for the repo at root under p: the settings emu run would apply to the repo's session
// (policy.Apply on def, the route's defaults), the task keys, lead (the lead's tool, run when the policy names none) and
// use, what is in use of each limit now.
func infoOf(p *policy.Policy, root string, def driver.Defaults, lead toolpkg.Tool, use emu.CapacityTotals) infoDoc {
	o := driver.RunOptions{Given: map[string]bool{}}
	settings := p.Apply(&o, root, def)
	d := infoDoc{TaskTools: p.TaskTools(root), MachineCap: p.MachineCap(), Capacity: use, TaskNet: string(p.TaskNet(root)),
		LLMRegistry: o.LLMRegistry, TaskYolo: p.TaskYolo(root), Caps: map[string]capDoc{}, IssuesRepo: !o.IssuesRepo.IsZero(),
		Verify: o.Verify != "", CommitHooks: o.CommitHook != "" || o.CommitMsgHook != ""}
	if use.MachineCap != nil {
		d.SlotsInUse = &use.MachineCap.InUse
	}
	if o.Tool == "" {
		o.Tool = lead
	}
	if o.Tool != "" {
		t := string(o.Tool)
		d.Tool = &t
	}
	for _, e := range settings {
		if e.Value != "" && slices.Contains(infoCaps, e.Key) {
			d.Caps[e.Key] = capDoc{Value: e.Value, Source: sourceName(e)}
		}
	}
	d.Note = "The owner's policy decides each of these; no tool argument changes them. task_start refuses a tool or model " +
		"not in task_tools, and a start while slots_in_use has reached machine_cap unless wait is \"true\". A task whose " +
		"idle_timeout comes from the default runs with 20m instead, off for claude."
	return d
}

// sourceName is where a cap came from, in task_info's words: repo, global or default.
func sourceName(e policy.Effective) string {
	switch e.Source {
	case policy.FromRepo:
		return "repo"
	case policy.FromGlobal:
		return "global"
	}
	return "default"
}

// info is task_info: infoOf from the policy as it is at this call and the use of each limit now.
func (s *Server) info(_ map[string]string, _ *callRecord) (any, error) {
	p, err := s.host.Policy()
	if err != nil {
		return nil, err
	}
	var def driver.Defaults
	if s.host.RouteDefaults != nil {
		def = s.host.RouteDefaults(s.root)
	}
	return infoOf(p, s.root.String(), def, s.LeadTool, s.host.Capacity(p, s.root)), nil
}
