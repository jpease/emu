package emu

import (
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

const samplePolicy = `
net = "llm"
cpus = 4
timeout = "4h"
tool = "claude"
allow_dev = ["crates.io", "proxy.golang.org"]

[repo."/r/app"]
idle_timeout = "15m"
timeout = "2h"
tool = "codex"
mem = "8g"
`

func TestPolicyApplyPrecedence(t *testing.T) {
	t.Parallel()
	p, err := policy.ParsePolicy("p.toml", samplePolicy)
	if err != nil {
		t.Fatal(err)
	}
	// A flag beats the repo table, the repo table beats the global keys, the global keys beat the defaults.
	o, err := ParseRun([]string{"--timeout", "30m", "."})
	if err != nil {
		t.Fatal(err)
	}
	es := p.Apply(o, "/r/app", docker.Driver{}.Defaults())
	want := map[string]policy.Effective{
		"tool":         {Key: "tool", Value: "codex", Source: policy.FromRepo},
		"net":          {Key: "net", Value: "llm", Source: policy.FromGlobal},
		"mem":          {Key: "mem", Value: "8g", Source: policy.FromRepo},
		"shm":          {Key: "shm", Value: "1g", Source: policy.FromDefault},
		"cpus":         {Key: "cpus", Value: "4", Source: policy.FromGlobal},
		"timeout":      {Key: "timeout", Value: "30m", Source: policy.FromFlag},
		"idle_timeout": {Key: "idle_timeout", Value: "15m", Source: policy.FromRepo},
		"min_free":     {Key: "min_free", Value: "10g", Source: policy.FromDefault},
		"max_build":    {Key: "max_build", Value: "5g", Source: policy.FromDefault},
		"max_home":     {Key: "max_home", Value: "1g", Source: policy.FromDefault},
		"home_exclude": {Key: "home_exclude", Value: "(none; macOS VM route only)", Source: policy.FromDefault},
	}
	if len(es) != len(want) {
		t.Fatalf("got %d settings, want %d: %+v", len(es), len(want), es)
	}
	for _, e := range es {
		if e != want[e.Key] {
			t.Errorf("%s = %+v, want %+v", e.Key, e, want[e.Key])
		}
	}
	if o.Tool != tool.ToolCodex || o.Timeout != sys.Timeout(30*time.Minute) || o.Mem == nil || *o.Mem != sys.Mem(8*sys.GiB) ||
		o.Net != proxy.NetLLM || o.CPUs != "4" {
		t.Errorf("applied options %+v", o)
	}

	// A repo without a table gets the global keys; a tool positional beats them. A backend with no built-in mem
	// leaves it unset.
	o, _ = ParseRun([]string{"shell"})
	p.Apply(o, "/r/other", driver.Defaults{})
	if o.Tool != tool.ToolShell || o.Timeout != sys.Timeout(4*time.Hour) || o.Mem != nil {
		t.Errorf("other repo: %+v", o)
	}
}

// A schedule tick's emu run defaults --idle-timeout to 20m; the policy's idle_timeout and the flag still win, and a
// one-off run keeps it off.
func TestIdleTimeoutTickDefault(t *testing.T) {
	t.Parallel()
	p, err := policy.ParsePolicy("p.toml", "[repo.\"/r/app\"]\nidle_timeout = \"off\"\n"+
		"[repo.\"/r/claude\"]\ntool = \"claude\"\n[repo.\"/r/claude-off\"]\ntool = \"claude\"\nidle_timeout = \"off\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		args      []string
		repo      string
		tick, tty bool
		want      sys.Timeout
	}{
		{"one-off", []string{"shell"}, "/r/other", false, false, 0},
		{"tick", []string{"shell"}, "/r/other", true, false, ScheduleIdleTimeout},
		{"tick, claude -p buffers its output", []string{"claude", "--", "-p", "refactor"}, "/r/other", true, false, 0},
		{"tick, claude -p streaming", []string{"claude", "--", "-p", "x", "--output-format", "stream-json"}, "/r/other", true, false, ScheduleIdleTimeout},
		{"tick, interactive claude", []string{"claude"}, "/r/other", true, false, ScheduleIdleTimeout},
		{"tick, claude -p, flag", []string{"--idle-timeout", "45m", "claude", "--", "-p", "x"}, "/r/other", true, false, sys.Timeout(45 * time.Minute)},
		{"tick, policy off", []string{"shell"}, "/r/app", true, false, 0},
		{"tick, flag", []string{"--idle-timeout", "45m", "shell"}, "/r/app", true, false, sys.Timeout(45 * time.Minute)},
		{"flag at a terminal", []string{"--idle-timeout", "45m", "shell"}, "/r/other", false, true, sys.Timeout(45 * time.Minute)},
		{"tick, policy tool, claude -p", []string{"--", "-p", "x"}, "/r/claude", true, false, 0},
		{"tick, policy tool, streaming", []string{"--", "-p", "x", "--output-format", "stream-json"}, "/r/claude", true, false, ScheduleIdleTimeout},
		{"tick, policy tool, interactive", nil, "/r/claude", true, false, ScheduleIdleTimeout},
		{"tick, policy tool, flag", []string{"--idle-timeout", "45m", "--", "-p", "x"}, "/r/claude", true, false, sys.Timeout(45 * time.Minute)},
		{"tick, policy tool, policy off", []string{"--"}, "/r/claude-off", true, false, 0},
	} {
		o, err := ParseRun(tc.args)
		if err != nil {
			t.Fatal(err)
		}
		tl := o.Tool
		if tl == "" {
			tl = toolOf(p, tc.repo)
		}
		idleDefault(o, tl, tc.tick, tc.tty)
		p.Apply(o, tc.repo, driver.Defaults{})
		if o.IdleTimeout != tc.want {
			t.Errorf("%s: idle timeout %v, want %v", tc.name, o.IdleTimeout, tc.want)
		}
	}
}
