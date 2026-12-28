package taskctl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
	"github.com/jpease/emu/internal/workspace"
)

// writePolicy replaces the fixture's whole policy file.
func (f *fixture) writePolicy(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// task_info answers from the policy as it is at each call, without a restart of the server or a new tools/list: the
// default tool, task_tools, machine_cap with the slots held now, task_net, llm_registry, task_yolo, the caps, and whether
// issues_repo, verify and commit hooks are set. It carries no path, command or credential from the policy.
func TestTaskInfoReadsThePolicyAtEachCall(t *testing.T) {
	f := newFixture(t, false)
	// Set before the first call, so the serving goroutine reads it after this write.
	f.srv.host.RouteDefaults = func(repo.Path) driver.Defaults { return driver.Defaults{Mem: sys.Mem(4 * sys.GiB)} }
	cl := f.dial(t)
	cl.initialize()

	doc := cl.ok("task_info", `{}`)
	if doc["tool"] != "claude" || doc["machine_cap"] != float64(4) || doc["slots_in_use"] != float64(0) ||
		doc["task_net"] != "llm" || doc["llm_registry"] != false || doc["task_yolo"] != true || doc["issues_repo_set"] != false ||
		doc["verify_set"] != false || doc["commit_hooks_set"] != false {
		t.Errorf("task_info under the fixture's policy = %v", doc)
	}
	if got := doc["task_tools"]; !reflect.DeepEqual(got, map[string]any{"claude": []any{"opus"}, "codex": []any{"gpt-5.2"}}) {
		t.Errorf("task_tools = %v", got)
	}

	slot, err := machinecap.Take(f.c.HostStateDir, 4, "emu-zzzzzz schedule nightly")
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Release()
	hook, verify := "HOOK-CMD-MARKER", "VERIFY-CMD-MARKER"
	f.writePolicy(t, fmt.Sprintf("machine_cap = 2\n[repo.%q]\ntool = \"codex\"\ntask_net = \"dev\"\nllm_registry = true\ntask_yolo = false\nmem = \"6g\"\ncpus = 3\n"+
		"timeout = \"2h\"\nissues_repo = \"acme/tracker\"\nverify = %q\ncommit_hook = %q\ntask_tools = { omp = [] }\n", f.root, verify, hook))
	doc = cl.ok("task_info", `{}`)
	if doc["tool"] != "codex" || doc["machine_cap"] != float64(2) || doc["slots_in_use"] != float64(1) ||
		doc["task_net"] != "dev" || doc["llm_registry"] != true || doc["task_yolo"] != false || doc["issues_repo_set"] != true ||
		doc["verify_set"] != true || doc["commit_hooks_set"] != true {
		t.Errorf("task_info after the owner's edit = %v", doc)
	}
	if got := doc["task_tools"]; !reflect.DeepEqual(got, map[string]any{"omp": []any{}}) {
		t.Errorf("task_tools after the edit = %v", got)
	}
	if mem := at(doc, "caps", "mem"); !reflect.DeepEqual(mem, map[string]any{"value": "6g", "source": "repo"}) {
		t.Errorf("caps.mem = %v; want 6g from the repo", mem)
	}
	if v := at(doc, "caps", "cpus", "value"); v != "3" {
		t.Errorf("caps.cpus = %v; want 3", v)
	}
	raw, _ := json.Marshal(doc)
	for _, leak := range []string{hook, verify, f.root, "acme/tracker", f.c.ConfigDir} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("task_info carries %q: %s", leak, raw)
		}
	}

	// No tool and no task_tools: both null, and a cap the policy does not set is the route's default.
	f.writePolicy(t, fmt.Sprintf("[repo.%q]\nissues_repo = \"acme/tracker\"\n", f.root))
	doc = cl.ok("task_info", `{}`)
	if doc["tool"] != nil || doc["task_tools"] != nil || doc["machine_cap"] != float64(policy.DefaultMachineCap) {
		t.Errorf("task_info with no tool and no task_tools = %v; want both null and the default machine_cap", doc)
	}
	if mem := at(doc, "caps", "mem", "source"); mem != "default" {
		t.Errorf("caps.mem with no mem key = %v; want the route's default", at(doc, "caps", "mem"))
	}
}

// task_info's capacity is emu ls's totals (emu.ReadCapacity) without the holders: with two Linux VM sessions and their
// proxy VM live, 2 of 4 slots and the GiB of all three.
func TestTaskInfoReportsCapacity(t *testing.T) {
	f := newFixture(t, false)
	testinstance.HoldSlot(t, f.c.HostStateDir, "vm/linux-slots", "0", "emu-aaaaaa session, 6 GiB, pid 1")
	testinstance.HoldSlot(t, f.c.HostStateDir, "vm/linux-slots", "1", "emu-bbbbbb session, 4 GiB, pid 2")
	testinstance.HoldSlot(t, f.c.HostStateDir, "vm/proxy-slots", "0", "proxy VM of the default instance, 2 GiB, pid 3")
	f.writePolicy(t, fmt.Sprintf("machine_cap = 3\nvm_mem = \"32g\"\n[repo.%q]\ntool = \"claude\"\nmin_free = \"15g\"\n", f.root))
	cl := f.dial(t)
	cl.initialize()
	doc := cl.ok("task_info", `{}`)
	want := map[string]any{
		"machine_cap":    map[string]any{"limit": 3.0, "in_use": 0.0},
		"macos_vm_slots": map[string]any{"limit": 2.0, "in_use": 0.0},
		"linux_vm_slots": map[string]any{"limit": 4.0, "in_use": 2.0},
		"container_mem":  nil,
		"vm_mem":         map[string]any{"limit_gib": 32.0, "in_use_gib": 12.0},
		"disks":          []any{map[string]any{"name": "vm_dir", "free_bytes": float64(100 * sys.GiB), "min_free_bytes": float64(15 * sys.GiB)}},
	}
	if got := doc["capacity"]; !reflect.DeepEqual(got, want) {
		t.Errorf("capacity %v; want %v", got, want)
	}
	if doc["slots_in_use"] != 0.0 {
		t.Errorf("slots_in_use %v; want 0: no VM counts", doc["slots_in_use"])
	}
}

// task_info takes no argument: a repo, a path or any other key is refused before the policy is read, and so is a call
// when the policy cannot be read. Every call is recorded, the refused ones with their error.
func TestTaskInfoRefusesArgumentsAndAnUnreadablePolicy(t *testing.T) {
	f := newFixture(t, false)
	cl := f.dial(t)
	cl.initialize()
	for _, args := range []string{`{"repo":` + fmt.Sprintf("%q", f.other) + `}`, `{"name":"fix-login"}`, `{"net":"dev"}`, `[]`} {
		if res := cl.call("task_info", args); !res.isError || res.doc["untrusted"] != true {
			t.Errorf("task_info %s = %+v; want a refusal", args, res)
		}
	}
	f.writePolicy(t, "machine_cap = \"many\"\n")
	if res := cl.call("task_info", `{}`); !res.isError {
		t.Errorf("task_info with an unreadable policy = %v; want a refusal", res.doc)
	}
	evs, err := workspace.ReadRepoSessions(f.c, f.parent)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Call == "task_info" {
			n++
			if e.Error == "" {
				t.Errorf("a refused task_info was recorded without its error: %+v", e)
			}
		}
	}
	if n != 5 {
		t.Errorf("%d task_info call lines; want 5", n)
	}
}

// infoOf reports a policy that names no tool as null, and only the caps it knows.
func TestInfoOfReportsOnlyItsCaps(t *testing.T) {
	p, err := policy.ParsePolicy("p.toml", "[repo.\"/r/app\"]\nmax_home = \"9g\"\nenv = { FOO = \"x\" }\n")
	if err != nil {
		t.Fatal(err)
	}
	d := infoOf(p, "/r/app", driver.Defaults{Mem: sys.Mem(2 * sys.GiB)}, "", emu.CapacityTotals{})
	if d.Tool != nil || d.SlotsInUse != nil || d.TaskTools != nil {
		t.Errorf("infoOf = %+v; want no tool, no count, no task_tools", d)
	}
	for k := range d.Caps {
		if !strings.Contains(" mem cpus timeout idle_timeout min_free ", " "+k+" ") {
			t.Errorf("infoOf reports %s", k)
		}
	}
}
