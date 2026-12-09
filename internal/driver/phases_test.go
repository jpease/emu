package driver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

type phaseRec struct {
	ID     uint64 `json:"id"`
	Parent uint64 `json:"parent"`
	Name   string `json:"name"`
	Start  int64  `json:"start_ns"`
	End    int64  `json:"end_ns"`
	Error  bool   `json:"error"`
	Open   bool   `json:"open"`
}

// tracePhases runs fn under a trace and returns its spans by name.
func tracePhases(t *testing.T, fn func(ctx context.Context)) map[string]phaseRec {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trace.jsonl")
	t.Setenv(sys.TraceEnv, path)
	stop := sys.StartTrace()
	fn(context.Background())
	stop()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]phaseRec{}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n")[1:] {
		var r phaseRec
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatal(err)
		}
		out[r.Name] = r
	}
	return out
}

func TestPhasesSplitTheRunAtTheToolsSpawnAndExit(t *testing.T) {
	got := tracePhases(t, func(ctx context.Context) {
		ctx = StartPhases(ctx)
		_, step := sys.StartSpan(ctx, "step.before")
		step.End(nil)
		runCtx := ToolSpawned(ctx)
		if again := ToolSpawned(ctx); again != runCtx {
			t.Error("a second ToolSpawned must return the same context")
		}
		_, during := sys.StartSpan(runCtx, "step.during")
		during.End(nil)
		endCtx := ToolExited(ctx)
		if ToolSpawned(ctx) != ctx || ToolExited(runCtx) != endCtx {
			t.Error("after ToolExited, ToolSpawned must be a no-op and ToolExited return the same context")
		}
		_, after := sys.StartSpan(endCtx, "step.after")
		after.End(nil)
		EndPhases(ctx, errors.New("teardown failed"))
	})
	root, start, run, end := got["emu.run"], got["session.start"], got["session.run"], got["session.end"]
	for _, p := range []phaseRec{start, run, end} {
		if p.Parent != root.ID || p.Open {
			t.Errorf("phase %+v must be a closed child of emu.run", p)
		}
	}
	if start.End > run.Start || run.End > end.Start {
		t.Errorf("phases overlap: %+v %+v %+v", start, run, end)
	}
	if got["step.before"].Parent != start.ID || got["step.during"].Parent != run.ID || got["step.after"].Parent != end.ID {
		t.Errorf("steps hang under the wrong phase: %+v", got)
	}
	if start.Error || run.Error || !end.Error {
		t.Error("EndPhases must mark only the open phase failed")
	}
}

func TestPhasesWithoutASpawnStayInStart(t *testing.T) {
	got := tracePhases(t, func(ctx context.Context) {
		ctx = StartPhases(ctx)
		if ToolExited(ctx) != ctx {
			t.Error("ToolExited before a spawn must return ctx")
		}
		EndPhases(ctx, errors.New("refused"))
	})
	if s := got["session.start"]; !s.Error || s.Open {
		t.Errorf("session.start = %+v, want closed and failed", s)
	}
	if _, ok := got["session.run"]; ok {
		t.Error("a run whose tool never started has no session.run")
	}
}

func TestPhasesUntracedReturnCtx(t *testing.T) {
	ctx := context.Background()
	if StartPhases(ctx) != ctx || ToolSpawned(ctx) != ctx || ToolExited(ctx) != ctx {
		t.Error("untraced, the phase calls must return ctx unchanged")
	}
	EndPhases(ctx, nil)
}
