package vm

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

type spanRec struct {
	ID      uint64           `json:"id"`
	Parent  uint64           `json:"parent"`
	Name    string           `json:"name"`
	Kind    string           `json:"kind"`
	Start   int64            `json:"start_ns"`
	End     int64            `json:"end_ns"`
	Open    bool             `json:"open"`
	WaitsOn []uint64         `json:"waits_on"`
	Attrs   map[string]int64 `json:"attrs"`
}

// tracedSession runs one rig session with EMU_TRACE set and the session phases emu run starts, and returns its spans.
func tracedSession(t *testing.T, r *rig) []spanRec {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trace.jsonl")
	t.Setenv(sys.TraceEnv, path)
	stop := sys.StartTrace()
	ctx := driver.StartPhases(context.Background())
	_, err := r.d.Run(ctx, r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug})
	driver.EndPhases(ctx, err)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var spans []spanRec
	sc := bufio.NewScanner(f)
	sc.Scan() // the header
	for sc.Scan() {
		var s spanRec
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatalf("%s: %v", sc.Bytes(), err)
		}
		spans = append(spans, s)
	}
	return spans
}

// The VM route's session start is a tree a critical-path report can walk (#298): every step nests in its parent,
// session.start ends only once the tool's ssh is spawned, the waits record their poll fields, the self-check names
// the tunnel it waits on, and the export belongs to session.end.
func TestSessionStartIsTraced(t *testing.T) {
	r := newRig(t)
	r.seed()
	var spawned int64
	r.onTool = func(*fakeProc) { spawned = int64(sys.Elapsed()) }
	spans := tracedSession(t, r)

	byID := map[uint64]spanRec{}
	byName := map[string]spanRec{}
	for _, s := range spans {
		byID[s.ID] = s
		if _, ok := byName[s.Name]; !ok {
			byName[s.Name] = s
		}
	}
	for _, s := range spans {
		if s.Open {
			t.Errorf("%s was still open at exit", s.Name)
		}
		if p, ok := byID[s.Parent]; s.Parent != 0 && (!ok || s.Start < p.Start || s.End > p.End) {
			t.Errorf("%s [%d, %d] does not nest in its parent %+v", s.Name, s.Start, s.End, p)
		}
	}
	under := func(child, parent string) {
		t.Helper()
		c, ok := byName[child]
		if !ok || byID[c.Parent].Name != parent {
			t.Errorf("%s: parent %q, want %q", child, byID[c.Parent].Name, parent)
		}
	}
	for _, n := range []string{"plan", "recover.leftovers", "keys.start", "mcp.start", "boot", "tunnel", "self-check", "workspace.in"} {
		under(n, "session.start")
	}
	for _, n := range []string{"slot.wait", "bundle.restrict", "vm.clone", "session.id", "vm.start", "vm.wait-started", "bridge.wait", "pf.up", "ssh.wait", "session.id.verify"} {
		under(n, "boot")
	}
	for _, n := range []string{"clone.ensure", "context", "home-seed", "siblings", "github.context.in", "login", "hooks", "precheck", "mcp.file", "env"} {
		under(n, "workspace.in")
	}
	for _, n := range []string{"seeded", "seed", "syncs"} {
		under(n, "clone.ensure")
	}
	under("pf.lock", "pf.up")
	for _, n := range []string{"clone.copy", "clone.identity", "clone.restrict"} {
		under(n, "vm.clone")
	}
	for _, n := range []string{"vm.config", "vm.start-call", "vm.start-callback"} {
		under(n, "vm.start")
	}
	under("export", "session.end")
	under("egress.watch", "emu.run")

	start, run := byName["session.start"], byName["session.run"]
	if start.End < spawned || run.Start < start.End || start.End < byName["workspace.in"].End {
		t.Errorf("session.start ends at %d, the tool spawned at %d, session.run starts at %d: start must end at the spawn", start.End, spawned, run.Start)
	}
	if w := byName["self-check"].WaitsOn; len(w) != 1 || w[0] != byName["tunnel"].ID {
		t.Errorf("self-check waits on %v, want the tunnel %d", w, byName["tunnel"].ID)
	}
	for _, n := range []string{"slot.wait", "bridge.wait", "ssh.wait", "session.id.verify"} {
		a := byName[n].Attrs
		if a["polls"] < 1 || a["ready_hi_ns"] < a["ready_lo_ns"] || a["ready_hi_ns"] == 0 {
			t.Errorf("%s attrs = %v, want polls and a ready window", n, a)
		}
	}
	if k := byName["slot.wait"].Kind; k != "queue" {
		t.Errorf("slot.wait is a %s, want a queue", k)
	}
	if !slices.ContainsFunc(spans, func(s spanRec) bool { return s.Name == "bundle.restrict" && s.ID != byName["bundle.restrict"].ID }) {
		t.Error("the golden and the clone are each restricted under their own bundle.restrict")
	}
}

// A session with a held key writes a trace that holds neither the key nor the command that produced it: spans carry
// names from fixed tables and integers, and no constructor takes free text (traceapi_test enforces the API; this
// proves it end to end, with the key read literally and by a host command).
func TestTraceHoldsNoKey(t *testing.T) {
	for name, line := range map[string]string{
		"literal": "ANTHROPIC_API_KEY=" + fakeKey,
		"command": "ANTHROPIC_API_KEY" + tool.CommandSuffix + "=printf %s " + fakeKey,
	} {
		t.Run(name, func(t *testing.T) {
			r := keyRig(t, line)
			path := filepath.Join(t.TempDir(), "trace.jsonl")
			t.Setenv(sys.TraceEnv, path)
			stop := sys.StartTrace()
			ctx := driver.StartPhases(context.Background())
			_, err := r.d.Run(ctx, r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug})
			driver.EndPhases(ctx, err)
			stop()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			trace := string(raw)
			if !strings.Contains(trace, `"keys.start"`) {
				t.Fatal("the session did not start the key forwarder; the test proves nothing")
			}
			if name == "command" && !strings.Contains(trace, `"exec other"`) {
				t.Error("the key command left no span; the test proves nothing")
			}
			for _, secret := range []string{fakeKey, "FAKEfake", "printf"} {
				if strings.Contains(trace, secret) {
					t.Errorf("the trace contains %q", secret)
				}
			}
		})
	}
}
