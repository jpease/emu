package sys

import (
	"context"
	"time"
)

// Poll is the span of a readiness poll or a queue: a loop of probes and sleeps until something answers or frees. It
// records the poll fields of the trace format, so a report can split the wait into probing and sleeping and bound
// when the target became ready: polls (probes made), probe_ns (time inside them), sleep_ns (the rest of the span:
// the sleeps and the loop's bookkeeping), and, once a probe succeeded, ready_lo_ns and ready_hi_ns (the start of the
// last failed probe, or the poll's start when none failed, and the end of the first successful one). A Poll belongs
// to the goroutine that runs the loop. A nil *Poll (tracing off) accepts every method.
type Poll struct {
	s       *Span
	polls   int
	probe   time.Duration // time inside probes so far
	at      time.Duration // start of the probe in progress
	lastNo  time.Duration // start of the last failed probe; the poll's start until one failed
	readyAt time.Duration // end of the first successful probe; 0 until one succeeded
}

// StartPoll starts a poll's span under the span in ctx, KindPoll unless opts set another kind (KindQueue for a
// slot or lock), and returns a context that makes it the parent of the spans its probes start. Off, it returns ctx
// and nil without allocating.
func StartPoll(ctx context.Context, name SpanName, opts ...SpanOpt) (context.Context, *Poll) {
	if !Tracing() {
		return ctx, nil
	}
	ctx, s := StartSpan(ctx, name, append([]SpanOpt{WithKind(KindPoll)}, opts...)...)
	if s == nil { // tracing stopped in between
		return ctx, nil
	}
	return ctx, &Poll{s: s, lastNo: s.start}
}

// Probe marks the start of one probe; Probed its end, and whether the target answered.
func (p *Poll) Probe() {
	if p != nil {
		p.at = Elapsed()
	}
}

func (p *Poll) Probed(ok bool) {
	if p == nil {
		return
	}
	end := Elapsed()
	p.polls++
	p.probe += end - p.at
	switch {
	case !ok:
		p.lastNo = p.at
	case p.readyAt == 0:
		p.readyAt = end
	}
}

// ID returns the poll's span id for WaitsOn, or 0 when tracing is off.
func (p *Poll) ID() SpanID {
	if p == nil {
		return 0
	}
	return p.s.ID()
}

// End records the poll fields and ends the span; only whether err is non-nil is recorded.
func (p *Poll) End(err error) {
	if p == nil {
		return
	}
	opts := []SpanOpt{Polls(p.polls), ProbeNS(p.probe), SleepNS(max(Elapsed()-p.s.start-p.probe, 0))}
	if p.readyAt != 0 {
		opts = append(opts, ReadyBetween(p.lastNo, p.readyAt)...)
	}
	p.s.Set(opts...)
	p.s.End(err)
}
