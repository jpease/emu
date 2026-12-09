package sys

import (
	"context"
	"time"
)

// RecordSpan writes a finished span under the span in ctx for a step another process timed: start and end are on
// the trace clock (Elapsed), which the caller derived from a duration the process reported and an instant emu
// observed itself, so no foreign clock is involved. Off, or when end is before start, it records nothing.
func RecordSpan(ctx context.Context, name SpanName, start, end time.Duration, opts ...SpanOpt) {
	t := curTrace.Load()
	if t == nil || end < start {
		return
	}
	s := &Span{t: t, id: SpanID(t.next.Add(1)), parent: parentOf(ctx, t), name: name, start: start}
	s.apply(opts)
	s.mu.Lock()
	line := s.line(end, false, false)
	s.mu.Unlock()
	t.write(line)
}
