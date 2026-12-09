package sys

import "context"

// InSpan runs fn as the step name: a span under the span in ctx, ended with fn's error, with fn's context making it
// the parent of the spans fn starts.
func InSpan(ctx context.Context, name SpanName, fn func(context.Context) error, opts ...SpanOpt) error {
	ctx, span := StartSpan(ctx, name, opts...)
	err := fn(ctx)
	span.End(err)
	return err
}
