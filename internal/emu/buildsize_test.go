package emu

import (
	"context"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

const (
	overBuildLimit = "above --max-build"
	cannotMeasure  = "cannot measure build output"
)

// measurement is a build-size measurement the test controls: it ends when release is closed, with size, or when its
// context is cancelled, which it records.
type measurement struct {
	release   chan struct{}
	size      sys.Size
	calls     atomic.Int32
	cancelled atomic.Bool
}

func newMeasurement(size sys.Size) *measurement {
	return &measurement{release: make(chan struct{}), size: size}
}

func (m *measurement) measure(ctx context.Context, _ repopkg.Build) (sys.Size, error) {
	m.calls.Add(1)
	select {
	case <-m.release:
		return m.size, nil
	case <-ctx.Done():
		m.cancelled.Store(true)
		return 0, ctx.Err()
	}
}

// warnOf starts m's measurement with the start's wait set to wait, so a test does not sit out buildSizeWait.
func warnOf(ctx context.Context, m *measurement, wait time.Duration) *buildSizeWarn {
	w := startBuildSizeWarn(ctx, repopkg.Slug{}, repopkg.NewBuild(nil, []string{"/output/"}), sys.MiB, m.measure)
	w.wait = wait
	return w
}

// captureStderr returns what fn writes to os.Stderr.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	got := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		got <- string(b)
	}()
	func() {
		defer func() { os.Stderr = old }()
		fn()
	}()
	_ = w.Close()
	return <-got
}

// within fails the test unless fn returns in a generous bound: a start that waited for a 90 s measurement would not.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not return: it is waiting for the measurement", what)
	}
}

// A measurement that is in when the tool starts warns ahead of it, once; a failed one says so.
func TestBuildSizeWarnPrintsAtStartWhenTheMeasurementIsIn(t *testing.T) {
	for _, tc := range []struct {
		name string
		size sys.Size
		fail bool
		want string
	}{
		{"over the limit", 2 * sys.MiB, false, overBuildLimit},
		{"within the limit", 1024, false, ""},
		{"failed", 0, true, cannotMeasure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startBuildSizeWarn(context.Background(), repopkg.Slug{}, repopkg.NewBuild(nil, []string{"/output/"}), sys.MiB,
				func(context.Context, repopkg.Build) (sys.Size, error) {
					if tc.fail {
						return 0, sys.Errorf("size failed")
					}
					return tc.size, nil
				})
			w.wait = 30 * time.Second // the measurement is in at once; the wait is never sat out
			got := captureStderr(t, w.atStart)
			if n := strings.Count(got, "warning:"); (tc.want == "") != (n == 0) || n > 1 || !strings.Contains(got, tc.want) {
				t.Errorf("at the start: stderr %q, want one warning containing %q (none when empty)", got, tc.want)
			}
			if again := captureStderr(t, w.finish); again != "" {
				t.Errorf("the end of the session printed it again: %q", again)
			}
		})
	}
}

// The start does not wait for a measurement that takes longer than the wait: with sidecars running and no session
// container yet, emu reap removes them after a minute. The measurement is not left running past the session.
func TestBuildSizeWarnDoesNotHoldTheStart(t *testing.T) {
	m := newMeasurement(2 * sys.MiB)
	w := warnOf(context.Background(), m, 20*time.Millisecond)
	got := captureStderr(t, func() {
		within(t, "atStart", w.atStart)
		if m.cancelled.Load() {
			t.Error("the start dropped the measurement; it should keep running while the tool does")
		}
		within(t, "finish", w.finish)
	})
	if got != "" {
		t.Errorf("a measurement still running at the end warned: %q", got)
	}
	if !m.cancelled.Load() {
		t.Error("the measurement was left running after the session")
	}
	if n := m.calls.Load(); n != 1 {
		t.Errorf("measured %d times, want 1", n)
	}
}

// A measurement that finishes during the session warns after the tool exits.
func TestBuildSizeWarnReportsAfterTheToolExits(t *testing.T) {
	m := newMeasurement(2 * sys.MiB)
	w := warnOf(context.Background(), m, 20*time.Millisecond)
	if got := captureStderr(t, func() { within(t, "atStart", w.atStart) }); got != "" {
		t.Fatalf("warned before the measurement was in: %q", got)
	}
	close(m.release)
	<-w.done
	got := captureStderr(t, func() { w.finish(); w.finish() })
	if strings.Count(got, overBuildLimit) != 1 {
		t.Errorf("stderr %q, want the warning once", got)
	}
}

// A start that ends before the tool starts prints nothing and leaves no measurement running, whether it is in or not.
func TestBuildSizeWarnDropsTheMeasurementOfAStartThatFailed(t *testing.T) {
	in := newMeasurement(2 * sys.MiB)
	close(in.release)
	win := warnOf(context.Background(), in, time.Second)
	<-win.done
	running := newMeasurement(2 * sys.MiB)
	wrunning := warnOf(context.Background(), running, time.Second)
	got := captureStderr(t, func() {
		within(t, "finish of a finished measurement", win.finish)
		within(t, "finish of a running measurement", wrunning.finish)
	})
	if got != "" {
		t.Errorf("a start that never reached the tool warned: %q", got)
	}
	if !running.cancelled.Load() {
		t.Error("the running measurement was left running")
	}
}

// A run that is cancelled (Ctrl-C) is not a failed measurement.
func TestBuildSizeWarnStaysQuietWhenTheRunIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := warnOf(ctx, newMeasurement(0), 30*time.Second)
	cancel()
	got := captureStderr(t, func() {
		within(t, "atStart", w.atStart)
		w.finish()
	})
	if got != "" {
		t.Errorf("a cancelled run warned: %q", got)
	}
}

// A repo with no build output measures nothing.
func TestStartBuildSizeWarnMeasuresNothingWithoutBuildOutput(t *testing.T) {
	t.Parallel()
	w := startBuildSizeWarn(context.Background(), repopkg.Slug{}, repopkg.Build{}, sys.MiB,
		func(context.Context, repopkg.Build) (sys.Size, error) {
			t.Error("measured a repo with no build output")
			return 0, nil
		})
	w.atStart()
	w.finish()
}

// runToolWith runs runTool on d with w and returns what it wrote to stderr.
func runToolWith(t *testing.T, d driver.Driver, w *buildSizeWarn) (string, error) {
	t.Helper()
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir(), ConfigDir: t.TempDir()}
	root, slug := repopkg.Path{Root: t.TempDir()}, repopkg.SlugFor("/r/app")
	o := &driver.RunOptions{Tool: tool.ToolClaude, Net: proxy.NetLLM}
	var err error
	got := captureStderr(t, func() {
		within(t, "runTool", func() {
			_, _, err = runTool(c, context.Background(), d, root, workspace.Idle{}, driver.Session{Opts: o, Slug: slug}, w)
		})
	})
	return got, err
}

// With a size helper that outlasts the start (90 s in #369), the backend reports the tool's start without waiting for
// it, the helper keeps running while the tool does, and nothing is left running once the session ends.
func TestRunToolStartsWithoutWaitingForTheMeasurement(t *testing.T) {
	m := newMeasurement(2 * sys.MiB)
	w := warnOf(context.Background(), m, 20*time.Millisecond)
	var duringTool atomic.Bool
	d := startDriver{tool: func() { duringTool.Store(m.cancelled.Load()) }}
	got, err := runToolWith(t, d, w)
	if err != nil {
		t.Fatal(err)
	}
	if duringTool.Load() {
		t.Error("the measurement was dropped before the tool ran")
	}
	if !m.cancelled.Load() {
		t.Error("the measurement was left running after the session")
	}
	if strings.Contains(got, "warning:") {
		t.Errorf("a measurement that never finished warned: %q", got)
	}
}

// A measurement that finishes while the tool runs warns once, after the tool.
func TestRunToolWarnsOnceWhenTheMeasurementFinishesDuringTheTool(t *testing.T) {
	m := newMeasurement(2 * sys.MiB)
	w := warnOf(context.Background(), m, 20*time.Millisecond)
	d := startDriver{tool: func() {
		close(m.release)
		<-w.done
	}}
	got, err := runToolWith(t, d, w)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, overBuildLimit); n != 1 {
		t.Errorf("stderr %q: %d warnings, want 1", got, n)
	}
}

// A start that fails before the tool starts prints no warning, even for a measurement that is in.
func TestRunToolFailedStartDropsTheMeasurement(t *testing.T) {
	m := newMeasurement(2 * sys.MiB)
	close(m.release)
	w := warnOf(context.Background(), m, 30*time.Second)
	<-w.done
	got, err := runToolWith(t, startDriver{fail: sys.Errorf("docker start failed")}, w)
	if err == nil {
		t.Fatal("the failed start returned no error")
	}
	if strings.Contains(got, "warning:") {
		t.Errorf("a failed start warned about build size: %q", got)
	}
}
