package emu

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/driver"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// defaultMaxBuild is the size of a repo's build output and dependency caches above which a session start warns
// (--max-build). Nothing is deleted: `emu clean` is the owner's decision.
const defaultMaxBuild = 5 * sys.GiB

// defaultMaxHome is the size of the macOS VM route's stored HOME above which a session end warns (--max-home): about
// 7 s per GiB per session was measured (docs/measurements/session-start-baseline.md), so 1 GiB is about 10 s.
const defaultMaxHome = sys.GiB

// warnBuildSize prints the --max-build warning for a repo's workspace. It only informs: a repo with no known
// language and no policy build_output, or a measurement that fails, never stops the session.
func warnBuildSize(slug repopkg.Slug, b repopkg.Build, limit sys.Size, measure func(repopkg.Build) (sys.Size, error)) {
	if b.Empty() {
		return
	}
	size, err := measure(b)
	reportBuildSize(slug, limit, size, err)
}

// reportBuildSize prints the warning for a measurement of size, or the failure to take it.
func reportBuildSize(slug repopkg.Slug, limit, size sys.Size, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: cannot measure build output of %s: %v\n", slug, err)
		return
	}
	if w := driver.BuildSizeWarning(slug, size, limit); w != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
}

// buildSizeWait is how long the tool's start waits for the measurement. The key forwarder and MCP gateway are already
// running then and have no session container to belong to, and emu reap removes them once they have outlived a
// minute that way, so the start cannot wait for a helper that is bounded only by its 10-minute timeout.
const buildSizeWait = 2 * time.Second

// buildSizeWarn is a repo's build-size measurement running in the background, so a backend that measures with a
// helper container does not hold the start for it, and the warning it ends in. The zero value measures nothing.
type buildSizeWarn struct {
	slug   repopkg.Slug
	limit  sys.Size
	wait   time.Duration   // atStart's; a field so a test need not sit out buildSizeWait
	ctx    context.Context // the measurement's, cancelled to drop it
	cancel context.CancelFunc
	done   chan struct{} // closed once size and err are set; nil when nothing is measured
	size   sys.Size
	err    error

	toolStarted atomic.Bool
	shown       sync.Once
}

// startBuildSizeWarn starts measuring a repo's build output. The warning is the only result: atStart prints it ahead
// of the tool when the measurement is already in, and finish prints one that came in during the session after the
// tool has exited. A repo with no build output measures nothing.
func startBuildSizeWarn(ctx context.Context, slug repopkg.Slug, b repopkg.Build, limit sys.Size, measure func(context.Context, repopkg.Build) (sys.Size, error)) *buildSizeWarn {
	if b.Empty() {
		return &buildSizeWarn{}
	}
	mctx, cancel := context.WithCancel(ctx)
	w := &buildSizeWarn{slug: slug, limit: limit, wait: buildSizeWait, ctx: mctx, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		sctx, span := sys.StartSpan(mctx, spanBuildSize)
		w.size, w.err = measure(sctx, b)
		span.End(nil)
	}()
	return w
}

// atStart is called as the tool is about to start. It waits up to buildSizeWait for the measurement and prints the
// warning when it is in; a slower measurement keeps running and finish reports it.
func (w *buildSizeWarn) atStart() {
	w.toolStarted.Store(true)
	if w.done == nil {
		return
	}
	t := time.NewTimer(w.wait)
	defer t.Stop()
	select {
	case <-w.done:
		w.show()
	case <-t.C:
	}
}

// finish is called on every way out of the session, after the tool has exited or the start has failed, and leaves no
// measurement running. A measurement that came in after atStart stopped waiting for it prints its warning now, when
// the tool started; one still running is cancelled and dropped, so it does not hold the end of the session. It is safe
// to call more than once.
func (w *buildSizeWarn) finish() {
	if w.done == nil {
		return
	}
	defer w.cancel()
	select {
	case <-w.done:
		if w.toolStarted.Load() {
			w.show()
		}
	default:
		w.cancel()
		<-w.done
	}
}

// show prints the warning once, unless the run was cancelled before the measurement ended: that is not a failure of
// the measurement.
func (w *buildSizeWarn) show() {
	w.shown.Do(func() {
		if w.ctx.Err() == nil {
			reportBuildSize(w.slug, w.limit, w.size, w.err)
		}
	})
}
