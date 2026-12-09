package docker

import (
	"errors"
	"testing"
	"time"
)

// TestStopAtDeadlineRetriesUntilStopped checks that the deadline stop keeps calling the stop function, which is
// stopContainer in production (stop, then rm -f), until one of them succeeds.
func TestStopAtDeadlineRetriesUntilStopped(t *testing.T) {
	var calls []string
	fails := 1
	stopFn := func(name string) error {
		calls = append(calls, name)
		if fails > 0 {
			fails--
			return errors.New("not created yet")
		}
		return nil
	}
	done := make(chan struct{})
	defer close(done)
	stopAtDeadline("emu-s", done, stopFn)
	if len(calls) != 2 || calls[0] != "emu-s" || calls[1] != "emu-s" {
		t.Errorf("stop calls = %v, want the container name twice", calls)
	}
}

// TestStopAtDeadlineEndsWithSession checks that a stop which keeps failing gives up once the session ends.
func TestStopAtDeadlineEndsWithSession(t *testing.T) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		stopAtDeadline("emu-s", done, func(string) error { return errors.New("no such container") })
		close(finished)
	}()
	close(done)
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("stopAtDeadline kept retrying after the session ended")
	}
}

// TestStopOnSignalStopsTheContainer checks that the onStop handed to Passthrough stops the session's container.
func TestStopOnSignalStopsTheContainer(t *testing.T) {
	var got []string
	stopOnSignal("emu-s", func(n string) error { got = append(got, n); return nil })()
	if len(got) != 1 || got[0] != "emu-s" {
		t.Errorf("stopped %v, want [emu-s]", got)
	}
}

// TestParseStateInspect checks that the one inspect after a session gives both the OOM flag memKilled reads and the
// daemon's start time, and that a container that never started has none.
func TestParseStateInspect(t *testing.T) {
	oom, at := parseStateInspect("true 2026-12-03T17:04:05.123456789Z\n")
	if !memKilled(137, oom) || !at.Equal(time.Date(2026, 12, 3, 17, 4, 5, 123456789, time.UTC)) {
		t.Errorf("got %q, %v", oom, at)
	}
	for _, out := range []string{"false 0001-01-01T00:00:00Z\n", "", "false"} {
		if oom, at := parseStateInspect(out); memKilled(137, oom) || !at.IsZero() {
			t.Errorf("%q: got %q, %v; want no OOM and no start", out, oom, at)
		}
	}
}
