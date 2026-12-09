package sys

import (
	"context"
	"time"
)

// Event records an instant that another clock reported, such as the time a daemon says it started a container: a
// span with no duration at wall time at, under the span in ctx, written at once. at is placed on the trace clock by
// the wall clock, so it carries that clock's skew against the host's and may fall outside its parent's interval. A
// zero at, or tracing off, records nothing.
func Event(ctx context.Context, name SpanName, at time.Time) {
	t := curTrace.Load()
	if t == nil || at.IsZero() {
		return
	}
	d := at.Round(0).Sub(traceEpoch.Round(0)) // wall clocks: at has no monotonic reading
	s := &Span{t: t, id: SpanID(t.next.Add(1)), parent: parentOf(ctx, t), name: name, start: d}
	s.mu.Lock()
	line := s.line(d, false, false)
	s.mu.Unlock()
	t.write(line)
}
