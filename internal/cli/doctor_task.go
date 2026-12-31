package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// doctorTasks groups the checks of `emu doctor --task REPO` (DECISIONS D-270).
const doctorTasks = "tasks"

// taskDoctor is what `emu doctor --task` reads about one repo, so a test can set each part in turn: the repo's root,
// the host policy, the settings emu run would apply to it (policy.Apply with the route's defaults), the languages its
// tracked files show (repo.DetectLangs), the host's commit hooks and the shared proxy's state.
type taskDoctor struct {
	// leadTool is the tool of the emu lead that asks ("" for emu doctor --task).
	leadTool tool.Tool
	root     string
	policy   *policy.Policy
	settings []policy.Effective
	// hookPolicy is the commit hook keys and include paths policy.Apply set for the repo.
	hookPolicy hookPolicy
	// docker and dockerMem are the repo's docker and docker_mem as policy.Apply set them.
	docker    bool
	dockerMem *sys.Mem
	langs     []repo.Lang
	// hooks are the commit hooks the host repo runs (readHostHooks), and hooksErr why they could not be read.
	hooks    []hostHook
	hooksErr error
	// logins are the tools that hold a shared login (what `emu login ls` lists).
	logins []string
	// proxy reports whether the shared proxy runs and, when it serves an older allowlist than the policy renders,
	// policy.StaleProxyWarning's text ("" when current).
	proxy func() (up bool, stale string, err error)
	// checkRun is what emu task start checks of a task's options against the repo's route (emu.CheckCodexTask); nil
	// checks nothing.
	checkRun func(o *driver.RunOptions) error
	// memCap is the VMs' memory cap in GiB and whether vm_mem set it (vm.VMMemCapGB); nil when it cannot be read.
	memCap func() (gb uint64, fromPolicy bool, err error)
	// holdsKey reports whether the env file holds a provider key for the tool (tool.WouldHoldKey: names only, no key
	// command runs; a command-sourced key counts as held); nil when it cannot be read.
	holdsKey func(name string) (bool, error)
}

// langReach says, for each language a repo's tracked files show, what a task's worker on the dev profile gets to
// fetch its dependencies (docs/reference/allowlist.md, "Go modules" and "npm, PyPI and crates.io"), and on the llm
// profile with the repo's llm_registry ("": nothing). On llm without the key it gets none of it.
var langReach = map[repo.Lang]struct{ name, dev, llm string }{
	repo.LangGo: {"go modules", "GOPROXY is emu's module proxy", "GOPROXY is emu's module proxy, with no fallback to GitHub"},
	repo.LangNode: {"npm packages", "npm, pnpm, yarn and bun use emu's registry proxy",
		"npm, pnpm, yarn and bun use emu's registry proxy; git dependencies fail"},
	repo.LangPython: {"python packages", "pip and uv use emu's registry proxy (PIP_INDEX_URL, UV_DEFAULT_INDEX)",
		"pip and uv use emu's registry proxy (PIP_INDEX_URL, UV_DEFAULT_INDEX)"},
	repo.LangRust: {"rust crates", "cargo uses emu's registry proxy; rustup reaches static.rust-lang.org",
		"cargo and rustup use emu's registry proxy"},
	repo.LangElixir: {"hex packages", "mix uses emu's registry proxy (HEX_MIRROR)", "mix uses emu's registry proxy (HEX_MIRROR)"},
	repo.LangSwift:  {"swift packages", "SwiftPM fetches from GitHub through emu's registry proxy, and CocoaPods its CDN on the macOS VM route", ""},
}

// taskChecks are the checks of `emu doctor --task`: whether a task of the repo can start, what its worker reaches for
// each language the repo uses, the caps it runs under, whether the import verifies its branches, the host commit
// hooks a session would skip, and whether the proxy serves the current allowlist. Only the first is required: the
// others are advice an orchestrator reads before its first task, each with the policy line or command that changes it.
func taskChecks(t taskDoctor) []doctorCheck {
	owner := t.policy.TaskRepo(context.Background(), repo.Path{Root: t.root})
	table := fmt.Sprintf("[repo.%q] of policy.toml", owner.String())
	check := func(name string, state checkState, detail, fix string) doctorCheck {
		return doctorCheck{Route: doctorTasks, Name: name, State: state, Detail: detail, Fix: fix}
	}
	start := taskStartCheck(t, table)
	out := []doctorCheck{start}

	net := t.policy.TaskNet(t.root)
	netSrc := "default"
	if e, ok := effectiveOf(t.policy.TaskSettings(t.root), "task_net"); ok {
		netSrc = string(e.Source)
	}
	_, llmRegistry := effectiveOf(t.settings, "llm_registry")
	reach := "the model API and allow_llm hosts only"
	switch {
	case net == proxy.NetDev:
		reach = "model API, registry proxy, GitHub read-only through it, allow_dev hosts"
	case llmRegistry:
		reach = "the model API, allow_llm hosts and, with llm_registry, the registry proxy"
	}
	out = append(out, check("worker network", checkOK, fmt.Sprintf("task_net %s (%s): %s", net, netSrc, reach), ""))
	out = append(out, langChecks(t, net, llmRegistry, table)...)

	out = append(out, issuesRepoCheck(t, table))
	out = append(out, loginChecks(t)...)
	out = append(out, keyChecks(t)...)

	caps := make([]string, 0, 5)
	for _, k := range []string{"mem", "cpus", "timeout", "min_free"} {
		if e, ok := effectiveOf(t.settings, k); ok {
			caps = append(caps, fmt.Sprintf("%s %s (%s)", k, e.Value, e.Source))
		}
	}
	if e, ok := effectiveOf(t.policy.TaskSettings(t.root), "machine_cap"); ok {
		caps = append(caps, fmt.Sprintf("machine_cap %s (%s)", e.Value, e.Source))
	}
	out = append(out, check("caps", checkOK, strings.Join(caps, ", ")+"; idle_timeout 20m (off for claude)", ""))
	out = append(out, memoryCheck(t)...)

	if v := t.policy.VerifySetting(t.root); len(v) > 0 {
		limit, _ := effectiveOf(v, "verify_timeout")
		out = append(out, check("verify", checkOK, fmt.Sprintf("%q, verify_timeout %s (%s)",
			v[0].Value, limit.Value, limit.Source), ""))
	} else {
		c := check("verify", checkMissing, "not set: imported task branches are not tested",
			`verify = "<the repo's test command>" in `+table)
		c.Brief = "verify: imported branches are not tested"
		out = append(out, c)
	}
	out = append(out, hookCheck(t.hooks, t.hooksErr, t.hookPolicy, t.root, table)...)
	return append(out, proxyCheck(t.proxy))
}

// langChecks reports, for each language the repo uses, whether a task's worker on net can fetch its dependencies;
// llmRegistry is the repo's llm_registry.
func langChecks(t taskDoctor, net proxy.NetProfile, llmRegistry bool, table string) []doctorCheck {
	var out []doctorCheck
	for _, l := range t.langs {
		r, ok := langReach[l]
		if !ok {
			continue
		}
		c := doctorCheck{Route: doctorTasks, Name: r.name, State: checkOK, Detail: r.dev}
		switch {
		case net == proxy.NetDev:
		case llmRegistry && r.llm != "":
			c.Detail = r.llm
		default:
			c.State, c.Brief = checkMissing, r.name+": no package registry"
			c.Detail = "no package registry on task_net llm"
			c.Fix = `task_net = "dev" in ` + table
			if r.llm != "" {
				c.Fix = `llm_registry = true (registries alone) or ` + c.Fix
			}
		}
		out = append(out, c)
	}
	return out
}

// memoryCheck warns when the VMs of machine_cap sessions (vm.SessionMemGB), with the proxy VM they all use, exceed the
// VMs' memory cap: the sessions cannot all run at once. The extra tasks are refused, or queued with --wait. No line
// when it fits, when mem or machine_cap is unset or the cap is unknown.
func memoryCheck(t taskDoctor) []doctorCheck {
	mem, ok := effectiveOf(t.settings, "mem")
	capSetting, ok2 := effectiveOf(t.policy.TaskSettings(t.root), "machine_cap")
	if !ok || !ok2 || t.memCap == nil {
		return nil
	}
	size, err := sys.ParseSize(mem.Value)
	n, err2 := strconv.Atoi(capSetting.Value)
	limit, fromPolicy, err3 := t.memCap()
	if err != nil || err2 != nil || err3 != nil || n < 1 {
		return nil
	}
	const proxyGB = 2 // the instance's proxy VM (vm.proxyVMMemGB)
	session, _ := vm.SessionMemGB(sys.Mem(size), t.docker, t.dockerMem)
	want := session*uint64(n) + proxyGB
	if want <= limit {
		return nil
	}
	source := "half the host's memory"
	if fromPolicy {
		source = "vm_mem"
	}
	sizes, lower := fmt.Sprintf("mem %s (%s)", mem.Value, mem.Source), "mem"
	if t.docker {
		engine := mem.Value + " (as mem)"
		if t.dockerMem != nil {
			engine = t.dockerMem.String() + " (repo)"
		}
		sizes, lower = fmt.Sprintf("(%s + docker_mem %s)", sizes, engine), "mem, docker_mem"
	}
	return []doctorCheck{{Route: doctorTasks, Name: "memory", State: checkMissing,
		Brief: "memory: extra tasks are refused, or queued with --wait",
		Detail: fmt.Sprintf("%s x machine_cap %s (%s) + %d GiB proxy VM = %d GiB, over the %d GiB VM memory cap (%s): a task over the cap is refused, or with emu task start --wait queued until there is room",
			sizes, capSetting.Value, capSetting.Source, proxyGB, want, limit, source),
		Fix: fmt.Sprintf("lower %s or machine_cap, or raise vm_mem (now %d GiB) in policy.toml", lower, limit)}}
}

// issuesRepoCheck reports the repo's issues_repo: without it task_start refuses `issues`, a lead's issue_read and
// outbox_draft refuse, and emu outbox --file has no tracker to file a task's drafts to. Not required: a task needs none.
func issuesRepoCheck(t taskDoctor, table string) doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "issues_repo"}
	if e, ok := effectiveOf(t.settings, "issues_repo"); ok {
		c.Detail = fmt.Sprintf("%s (%s)", e.Value, e.Source)
		return c
	}
	c.State = checkMissing
	c.Detail = "not set: neither a lead agent nor tasks can read issues or file drafts"
	c.Brief = "issues: neither the lead nor tasks can read them"
	c.Fix = `issues_repo = "OWNER/NAME" in ` + table
	return c
}

// keyChecks reports each task_tools tool that has no shared login to hold its credential (claude) and finds none in
// the env file. A task's HOME is empty, so the tool cannot log in at its prompt either. It reads key names only and
// runs no NAME!= command (tool.WouldHoldKey).
func keyChecks(t taskDoctor) []doctorCheck {
	if t.holdsKey == nil {
		return nil
	}
	var out []doctorCheck
	for _, name := range t.policy.TaskToolNames(t.root) {
		if name != string(tool.ToolClaude) {
			continue
		}
		held, err := t.holdsKey(name)
		switch {
		case err != nil:
			out = append(out, doctorCheck{Route: doctorTasks, Name: "key " + name, State: checkSkipped,
				Detail: "cannot read the env file: " + firstLine(err.Error())})
		case !held:
			out = append(out, doctorCheck{Route: doctorTasks, Name: "key " + name, State: checkMissing,
				Brief:  name + " tasks: no API key",
				Detail: "no key in the env file, so --tool " + name + " tasks cannot log in",
				Fix:    "add CLAUDE_CODE_OAUTH_TOKEN=... (`claude setup-token`) or ANTHROPIC_API_KEY=... to the env file"})
		}
	}
	return out
}

// loginChecks reports each task_tools tool that has no shared login, with the command that adds one. The repo's own
// default tool is left out, since taskStartCheck checks its credential, and so is a tool without a login provider,
// which cannot hold one.
func loginChecks(t taskDoctor) []doctorCheck {
	def, _ := effectiveOf(t.settings, "tool")
	var out []doctorCheck
	for _, name := range t.policy.TaskToolNames(t.root) {
		if _, ok := login.For(name); !ok || name == def.Value || slices.Contains(t.logins, name) {
			continue
		}
		out = append(out, doctorCheck{Route: doctorTasks, Name: "login " + name, State: checkMissing,
			Brief:  name + " tasks: no shared login",
			Detail: "no shared login, so --tool " + name + " tasks cannot log in",
			Fix:    "emu login add " + name})
	}
	return out
}

// taskStartCheck runs what emu task start checks of the policy (emu.TaskOptions) and of the route (checkRun) without
// starting anything, and whether the session could authenticate: a task's HOME is empty, so it cannot log in at a
// prompt. The tool a start without --tool runs (the policy's, else the lead's) is checked first; where it cannot
// start, a task_tools tool that can passes the check.
func taskStartCheck(t taskDoctor, table string) doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "task start", Required: true}
	listed, hasList := effectiveOf(t.policy.TaskSettings(t.root), "task_tools")
	const probe = "emu doctor --task"
	opts, err := emu.TaskOptions(t.policy, t.root, probe, "", t.leadTool, "", nil)
	var routeErr error
	if err == nil && t.checkRun != nil {
		routeErr = t.checkRun(opts)
		err = routeErr
	}
	var why, fix string
	switch {
	case err != nil:
		why = sys.RefusalOf(err.Error()).What
		fix = `tool = "claude" (or codex, gemini, omp) in ` + table + `, or task_tools = { claude = [] } and pass --tool`
		if routeErr != nil {
			fix = "task_yolo = true in " + table + ", or a macOS VM"
		}
	case !canAuthenticate(t, opts.Tool):
		why, fix = noCredential(opts.Tool)
	default:
		src := "the lead's tool"
		if e, ok := effectiveOf(t.settings, "tool"); ok {
			src = string(e.Source)
		}
		c.Detail = fmt.Sprintf("runs %s (%s) on its default model; ", opts.Tool, src)
		if hasList {
			c.Detail += "--tool and --model may pick from task_tools (" + listed.Value + ")"
		} else {
			c.Detail += "no task_tools: --tool and --model are refused"
		}
		return c
	}
	for _, name := range t.policy.TaskToolNames(t.root) {
		tl := tool.Tool(name)
		o, perr := emu.TaskOptions(t.policy, t.root, probe, tl, "", "", nil)
		if perr != nil || !canAuthenticate(t, tl) || t.checkRun != nil && t.checkRun(o) != nil {
			continue
		}
		c.Detail = why + "; a start that names a tool from task_tools (" + listed.Value + ") runs"
		if err == nil { // the default tool lacks only a credential: a note, not a refusal
			c.State, c.Required, c.Fix = checkMissing, false, fix
			c.Brief = "the default tool has no credential"
		}
		return c
	}
	c.State, c.Detail, c.Fix = checkMissing, why, fix
	return c
}

// canAuthenticate reports whether a task of tl has a credential: a shared login or a key in the env file. An env file
// that cannot be read counts as holding one (keyChecks reports it).
func canAuthenticate(t taskDoctor, tl tool.Tool) bool {
	if slices.Contains(t.logins, string(tl)) || t.holdsKey == nil {
		return true
	}
	held, err := t.holdsKey(string(tl))
	return held || err != nil
}

// noCredential says that a task of tl could not authenticate, and how the owner gives it a credential.
func noCredential(tl tool.Tool) (why, fix string) {
	why = fmt.Sprintf("a %s task cannot authenticate: no shared login or env file key", tl)
	if _, ok := login.For(string(tl)); ok {
		return why, "emu login add " + string(tl)
	}
	if tl == tool.ToolClaude {
		return why, "add CLAUDE_CODE_OAUTH_TOKEN=... (`claude setup-token`) or ANTHROPIC_API_KEY=... to the env file"
	}
	return why, "add its API key to the env file (docs/guides/credentials.md)"
}

// proxyCheck reports the shared proxy: a proxy that serves an older allowlist than the policy renders (after an emu
// upgrade, or a global allow_* edit) is replaced by the next session start only while no session runs; while one
// does, every start is refused until emu reload.
func proxyCheck(state func() (bool, string, error)) doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "proxy"}
	up, stale, err := state()
	switch {
	case err != nil:
		c.State, c.Detail = checkSkipped, "cannot compare the running proxy with the policy: "+firstLine(err.Error())
	case !up:
		c.State, c.Detail = checkSkipped, "not running; the next session starts it"
	case stale != "":
		c.State = checkMissing
		c.Brief = "proxy: out of date, so starts are refused while a session runs"
		c.Detail = "serves an older allowlist; starts are refused while a session runs"
		c.Fix = "emu reload (drops running sessions' open connections)"
	default:
		c.Detail = "serves the current allowlist"
	}
	return c
}

// effectiveOf is the setting named key in es.
func effectiveOf(es []policy.Effective, key string) (policy.Effective, bool) {
	for _, e := range es {
		if e.Key == key {
			return e, true
		}
	}
	return policy.Effective{}, false
}

// hostTaskDoctor reads what `emu doctor --task` reports about the repo at arg from the host: its root, the policy, the
// settings emu run would apply on its route, the languages its tracked files show, its commit hooks and the running
// proxy.
func hostTaskDoctor(ctx context.Context, c *config.Config, arg string) (taskDoctor, error) {
	root, err := repo.ResolveRepo(ctx, arg)
	if err != nil {
		return taskDoctor{}, err
	}
	p, err := policy.Load(c)
	if err != nil {
		return taskDoctor{}, err
	}
	opts, _, err := emu.ScanRunArgs(nil)
	if err != nil {
		return taskDoctor{}, err
	}
	def := driver.Defaults{}
	if d, err := emu.Drivers(c).For(ctx, root, false); err == nil {
		def = d.Defaults()
	}
	dir := root.String()
	settings := p.Apply(&opts, dir, def)
	hooks, hooksErr := readHostHooks(ctx, dir)
	return taskDoctor{
		checkRun:   func(o *driver.RunOptions) error { return emu.CheckCodexTask(ctx, c, p.TaskRepo(ctx, root), o) },
		root:       dir,
		policy:     p,
		settings:   settings,
		hookPolicy: hookPolicyOf(&opts),
		docker:     opts.Docker,
		dockerMem:  opts.DockerMem,
		langs:      repo.BuildOf(ctx, dir, nil).Langs,
		hooks:      hooks,
		hooksErr:   hooksErr,
		logins:     sharedLogins(c.StateDir),
		holdsKey:   func(name string) (bool, error) { return tool.WouldHoldKey(c, tool.Tool(name)) },
		memCap:     func() (uint64, bool, error) { return vm.VMMemCapGB(c.ConfigDir) },
		proxy: func() (bool, string, error) {
			digest, up := runningProxyDigest(ctx, c)
			stale, err := policy.StaleProxyWarning(c, func() (string, bool) { return digest, up })
			return up, stale, err
		},
	}, nil
}

// sharedLogins are the tools with a login under stateDir, read the way `emu login ls` reads them; an unfinished one
// is none.
func sharedLogins(stateDir string) []string {
	var out []string
	for _, st := range login.List(stateDir) {
		if !errors.Is(st.Err, login.ErrUnfinished) {
			out = append(out, st.Tool)
		}
	}
	return out
}
