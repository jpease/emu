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
	langs      []repo.Lang
	// hooks are the commit hooks the host repo runs (readHostHooks), and hooksErr why they could not be read.
	hooks    []hostHook
	hooksErr error
	// logins are the tools that hold a shared login (what `emu login ls` lists).
	logins []string
	// proxy reports whether the shared proxy runs and, when it serves an older allowlist than the policy renders,
	// policy.StaleProxyWarning's text ("" when current).
	proxy func() (up bool, stale string, err error)
	// memCap is the Linux VM route's memory cap in GiB and whether linux_vm_mem set it (vm.LinuxVMMemCapGB); nil when
	// it cannot be read.
	memCap func() (gb uint64, fromPolicy bool, err error)
	// holdsKey reports whether the env file holds a provider key for the tool (tool.WouldHoldKey: names only, no key
	// command runs; a command-sourced key counts as held); nil when it cannot be read.
	holdsKey func(name string) (bool, error)
}

// langReach says, for each language a repo's tracked files show, what a task's worker on the dev profile gets to
// fetch its dependencies (docs/reference/allowlist.md, "Go modules" and "npm, PyPI and crates.io"). On llm it gets none
// of it.
var langReach = map[repo.Lang]struct{ name, dev string }{
	repo.LangGo:     {"go modules", "GOPROXY is emu's module proxy"},
	repo.LangNode:   {"npm packages", "npm, pnpm, yarn and bun use emu's registry proxy"},
	repo.LangPython: {"python packages", "pip and uv use emu's registry proxy (PIP_INDEX_URL, UV_DEFAULT_INDEX)"},
	repo.LangRust:   {"rust crates", "cargo uses emu's registry proxy; rustup reaches static.rust-lang.org"},
	repo.LangElixir: {"hex packages", "mix reaches hex.pm and repo.hex.pm"},
	repo.LangSwift:  {"swift packages", "SwiftPM reaches GitHub, and CocoaPods its CDN on the macOS VM route"},
}

// taskChecks are the checks of `emu doctor --task`: whether a task of the repo can start, what its worker reaches for
// each language the repo uses, the caps it runs under, whether the import verifies its branches, the host commit
// hooks a session would skip, and whether the proxy serves the current allowlist. Only the first is required: the
// others are advice an orchestrator reads before its first task, each with the policy line or command that changes it.
func taskChecks(t taskDoctor) []doctorCheck {
	table := fmt.Sprintf("[repo.%q] of policy.toml", t.root)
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
	if net == proxy.NetDev {
		out = append(out, check("worker network", checkOK, fmt.Sprintf("task_net dev (%s): the model API, GitHub, emu's registry proxy and the allow_dev hosts", netSrc), ""))
	} else {
		out = append(out, check("worker network", checkOK, fmt.Sprintf("task_net llm (%s): the model API and the allow_llm hosts only; no GitHub and no package registry", netSrc), ""))
	}
	out = append(out, langChecks(t, net, table)...)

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
		out = append(out, check("verify", checkOK, fmt.Sprintf("%q, verify_timeout %s (%s): the import runs it on each branch, with emu's registry proxy as its only network",
			v[0].Value, limit.Value, limit.Source), ""))
	} else {
		c := check("verify", checkMissing, "not set: the import does not check a task's branches",
			`verify = "<the repo's test command>" in `+table)
		c.Brief = "verify: imported branches are not tested"
		out = append(out, c)
	}
	out = append(out, hookCheck(t.hooks, t.hooksErr, t.hookPolicy, t.root, table)...)
	return append(out, proxyCheck(t.proxy))
}

// langChecks reports, for each language the repo uses, whether a task's worker on net can fetch its dependencies.
func langChecks(t taskDoctor, net proxy.NetProfile, table string) []doctorCheck {
	var out []doctorCheck
	for _, l := range t.langs {
		r, ok := langReach[l]
		if !ok {
			continue
		}
		c := doctorCheck{Route: doctorTasks, Name: r.name, State: checkOK, Detail: r.dev}
		if net != proxy.NetDev {
			c.State, c.Brief = checkMissing, r.name+": no package registry"
			c.Detail = "llm gives a worker no registry, so it cannot fetch what the workspace does not already hold (vendored dependencies still work)"
			c.Fix = `task_net = "dev" in ` + table
		}
		out = append(out, c)
	}
	return out
}

// memoryCheck warns when mem x machine_cap, with the proxy VM every Linux session also holds, exceeds the Linux VM
// route's memory cap: the machine_cap sessions cannot all run at once, and the rest queue. No line when it fits, when
// mem or machine_cap is unset or the cap is unknown.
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
	// Sum in bytes and round up: a mem that is not whole GiB (1536m) must not be rounded down before it is multiplied.
	want := (uint64(size)*uint64(n)+uint64(sys.GiB)-1)/uint64(sys.GiB) + proxyGB
	if want <= limit {
		return nil
	}
	source := "half the host's memory"
	if fromPolicy {
		source = "linux_vm_mem"
	}
	return []doctorCheck{{Route: doctorTasks, Name: "memory", State: checkMissing,
		Brief: "memory: tasks cannot all run at once, so some queue",
		Detail: fmt.Sprintf("mem %s (%s) x machine_cap %s (%s) + the %d GiB proxy VM is %d GiB, over the Linux VM memory cap of %d GiB (%s): the %d sessions cannot run at once, and the others queue",
			mem.Value, mem.Source, capSetting.Value, capSetting.Source, proxyGB, want, limit, source, n),
		Fix: fmt.Sprintf("lower mem or machine_cap, or raise linux_vm_mem (now %d GiB) in policy.toml", limit)}}
}

// issuesRepoCheck reports the repo's issues_repo: without it task_start refuses `issues`, and emu outbox --file has no
// tracker to file a task's drafts to. Not required: a task needs neither.
func issuesRepoCheck(t taskDoctor, table string) doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "issues_repo"}
	if e, ok := effectiveOf(t.settings, "issues_repo"); ok {
		c.Detail = fmt.Sprintf("%s (%s): task_start may stage its issues, and emu outbox --file files a task's drafts there", e.Value, e.Source)
		return c
	}
	c.State = checkMissing
	c.Detail = "not set: task_start with issues is refused, and emu outbox --file cannot file a task's drafts"
	c.Brief = "issues: tasks cannot take them"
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
				Detail: "task_tools lists " + name + " but the env file holds no key for it, and a task's empty HOME holds no login, so a start with --tool " + name + " cannot authenticate",
				Fix:    "add CLAUDE_CODE_OAUTH_TOKEN=... (from `claude setup-token`) or ANTHROPIC_API_KEY=... to the env file (docs/guides/credentials.md)"})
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
			Detail: "task_tools lists " + name + " but emu login ls holds no shared login for it, so a start with --tool " + name + " fails when the session authenticates",
			Fix:    "emu login add " + name})
	}
	return out
}

// taskStartCheck runs what emu task start checks of the policy (emu.TaskOptions) without starting anything, and
// whether the session could authenticate: a task's HOME is empty, so it cannot log in at a prompt. The tool a start
// without --tool runs (the policy's, else the lead's) is checked first; where it cannot start, a task_tools tool that
// can passes the check.
func taskStartCheck(t taskDoctor, table string) doctorCheck {
	c := doctorCheck{Route: doctorTasks, Name: "task start", Required: true}
	listed, hasList := effectiveOf(t.policy.TaskSettings(t.root), "task_tools")
	const probe = "emu doctor --task"
	opts, err := emu.TaskOptions(t.policy, t.root, probe, "", t.leadTool, "", nil)
	var why, fix string
	switch {
	case err != nil:
		why = sys.RefusalOf(err.Error()).What
		fix = `tool = "claude" (or codex, gemini, omp) in ` + table + `; task_tools = { claude = [] } there lets a start pick the tool`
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
			c.Detail += "no task_tools, so --tool and --model are refused"
		}
		return c
	}
	for _, name := range t.policy.TaskToolNames(t.root) {
		tl := tool.Tool(name)
		if _, perr := emu.TaskOptions(t.policy, t.root, probe, tl, "", "", nil); perr != nil || !canAuthenticate(t, tl) {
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
	why = fmt.Sprintf("a %s task cannot authenticate: there is no shared login or env file key for it, and its empty HOME holds no login", tl)
	if _, ok := login.For(string(tl)); ok {
		return why, "emu login add " + string(tl)
	}
	if tl == tool.ToolClaude {
		return why, "add CLAUDE_CODE_OAUTH_TOKEN=... (from `claude setup-token`) or ANTHROPIC_API_KEY=... to the env file (docs/guides/credentials.md)"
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
		c.Detail = "the running proxy serves an older allowlist than this emu and policy render (after an upgrade or a global allow_* edit); a start is refused while any session runs"
		c.Fix = "emu reload (sessions already running lose their open connections while it restarts)"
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
		root:       dir,
		policy:     p,
		settings:   settings,
		hookPolicy: hookPolicyOf(&opts),
		langs:      repo.BuildOf(ctx, dir, nil).Langs,
		hooks:      hooks,
		hooksErr:   hooksErr,
		logins:     sharedLogins(c.StateDir),
		holdsKey:   func(name string) (bool, error) { return tool.WouldHoldKey(c, tool.Tool(name)) },
		memCap:     func() (uint64, bool, error) { return vm.LinuxVMMemCapGB(c.ConfigDir) },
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
