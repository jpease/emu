package sys

import (
	"context"
	"testing"
	"time"
)

func TestPollRecordsProbesSleepsAndTheReadyWindow(t *testing.T) {
	_, stop := traced(t)
	ctx, p := StartPoll(context.Background(), "ready.wait")
	var lastNo time.Duration
	for i := range 3 {
		p.Probe()
		if i == 1 {
			lastNo = Elapsed()
		}
		time.Sleep(time.Millisecond) // the probe's own time
		p.Probed(i == 2)
		if i < 2 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	_, probe := StartSpan(ctx, "probe.child")
	probe.End(nil)
	p.End(nil)
	_, q := StartPoll(context.Background(), "slot.wait", WithKind(KindQueue))
	q.Probe()
	q.Probed(false)
	q.End(nil)
	got := stop()

	r := got["ready.wait"]
	if r.Kind != "poll" || got["probe.child"].Parent != r.ID {
		t.Fatalf("ready.wait = %+v, probe.child = %+v", r, got["probe.child"])
	}
	a := r.Attrs
	if a["polls"] != 3 || a["probe_ns"] < int64(3*time.Millisecond) || a["sleep_ns"] < int64(10*time.Millisecond) {
		t.Errorf("attrs = %v, want 3 polls, ≥3ms probing, ≥10ms sleeping", a)
	}
	if a["probe_ns"]+a["sleep_ns"] > r.End-r.Start {
		t.Errorf("probe + sleep = %d exceeds the span's %d", a["probe_ns"]+a["sleep_ns"], r.End-r.Start)
	}
	// ready_lo is the start of the second (last failed) probe, ready_hi the end of the third.
	if lo, hi := a["ready_lo_ns"], a["ready_hi_ns"]; lo > int64(lastNo) || lo < r.Start || hi <= lo || hi > r.End {
		t.Errorf("ready window [%d, %d] in span [%d, %d], last failed probe began by %d", lo, hi, r.Start, r.End, lastNo)
	}
	sq := got["slot.wait"]
	if sq.Kind != "queue" || sq.Attrs["polls"] != 1 {
		t.Errorf("slot.wait = %+v, want a queue with one poll", sq)
	}
	if _, ok := sq.Attrs["ready_hi_ns"]; ok {
		t.Error("a poll whose probes all failed has no ready window")
	}
}

func TestPollOffAllocatesNothing(t *testing.T) {
	curTrace.Store(nil)
	ctx := context.Background()
	f := func() {
		_, p := StartPoll(ctx, "x", WithKind(KindQueue))
		p.Probe()
		p.Probed(true)
		_ = p.ID()
		p.End(nil)
	}
	if n := testing.AllocsPerRun(100, f); n != 0 {
		t.Errorf("%v allocations with tracing off, want 0", n)
	}
}

// A step whose cancellation comes from one context and whose place in the trace from another (the VM session's
// teardown under session.end) keeps the first's cancellation and takes the second's span as its parent.
func TestWithSpanOfMovesTheParentAndKeepsCancellation(t *testing.T) {
	_, stop := traced(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	under, phase := StartSpan(context.Background(), "phase")
	ctx := WithSpanOf(cancelled, under)
	_, s := StartSpan(ctx, "step")
	s.End(nil)
	phase.End(nil)
	if ctx.Err() == nil {
		t.Error("the step's context lost its cancellation")
	}
	if WithSpanOf(cancelled, context.Background()) != cancelled {
		t.Error("without a span in from, ctx is returned as is")
	}
	got := stop()
	if got["step"].Parent != got["phase"].ID {
		t.Errorf("step = %+v, want it under phase %d", got["step"], got["phase"].ID)
	}
}
