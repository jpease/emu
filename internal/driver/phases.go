package driver

import (
	"context"
	"sync"

	"github.com/jpease/emu/internal/sys"
)

// A traced session run splits emu.run into three phases: session.start from entry until the tool's process
// is spawned, session.run while it runs, and session.end for teardown and the work after it. emu starts them
// (StartPhases); the driver that spawns the tool marks the two boundaries (ToolSpawned, ToolExited), since only it
// knows when they happen. Untraced, each call returns its ctx unchanged.

// Phase span names.
const (
	spanStart sys.SpanName = "session.start"
	spanRun   sys.SpanName = "session.run"
	spanEnd   sys.SpanName = "session.end"
)

type phasesKey struct{}

// phases is a run's phase spans and the context each makes the parent of its steps. base carries the phases but no
// phase span, so each phase is a child of what StartPhases was given.
type phases struct {
	mu                       sync.Mutex
	base                     context.Context
	start, run, end          *sys.Span
	startCtx, runCtx, endCtx context.Context
}

// StartPhases starts session.start and returns a context under it that carries the run's phases.
func StartPhases(ctx context.Context) context.Context {
	if !sys.Tracing() {
		return ctx
	}
	p := &phases{}
	p.base = context.WithValue(ctx, phasesKey{}, p)
	p.startCtx, p.start = sys.StartSpan(p.base, spanStart)
	return p.startCtx
}

func phasesOf(ctx context.Context) *phases {
	p, _ := ctx.Value(phasesKey{}).(*phases)
	return p
}

// ToolSpawned ends session.start and starts session.run, and returns a context under session.run. The driver calls
// it once the tool's process has started. A second call returns the same context; after ToolExited, or without
// phases in ctx, it returns ctx.
func ToolSpawned(ctx context.Context) context.Context {
	p := phasesOf(ctx)
	if p == nil {
		return ctx
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.end != nil:
		return ctx
	case p.run == nil:
		p.start.End(nil)
		p.runCtx, p.run = sys.StartSpan(p.base, spanRun)
	}
	return p.runCtx
}

// ToolExited ends session.run and starts session.end, and returns a context under session.end: the driver calls it
// once the tool's process has exited, and emu again for its work after the driver returned. A second call returns
// the same context. A run whose tool never started has no session.run: ctx is returned and session.start stays open
// until EndPhases.
func ToolExited(ctx context.Context) context.Context {
	p := phasesOf(ctx)
	if p == nil {
		return ctx
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.run == nil:
		return ctx
	case p.end == nil:
		p.run.End(nil)
		p.endCtx, p.end = sys.StartSpan(p.base, spanEnd)
	}
	return p.endCtx
}

// EndPhases ends the open phase, recording failed on it: the run's error, for a session that never started or whose
// end failed.
func EndPhases(ctx context.Context, failed error) {
	p := phasesOf(ctx)
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.end != nil:
		p.end.End(failed)
	case p.run != nil:
		p.run.End(failed)
	default:
		p.start.End(failed)
	}
}
