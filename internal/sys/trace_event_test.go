package sys

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestEventIsAnInstantAtTheReportedWallTime(t *testing.T) {
	path, stop := traced(t)
	ctx, parent := StartSpan(context.Background(), "parent")
	at := time.Now().Add(-50 * time.Millisecond).Round(0) // a foreign clock's reading carries no monotonic part
	Event(ctx, "container.started", at)
	Event(ctx, "never", time.Time{})
	parent.End(nil)
	got := stop()

	ev, ok := got["container.started"]
	if !ok {
		t.Fatalf("no event in %+v", got)
	}
	if ev.Parent != got["parent"].ID || ev.Start != ev.End || ev.Kind != "work" {
		t.Errorf("event = %+v, want an instant under parent", ev)
	}
	// The anchor is sampled from both clocks once, so it may differ from the epoch's wall reading by their drift.
	if off := traceAnchor(t, path) + ev.Start - at.UnixNano(); off < -int64(time.Millisecond) || off > int64(time.Millisecond) {
		t.Errorf("anchor + start_ns is %d ns off the reported time", off)
	}
	if _, ok := got["never"]; ok {
		t.Error("a zero time must record nothing")
	}
}

// traceAnchor is the anchor_unix_ns of the trace file's header.
func traceAnchor(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	var hdr struct {
		Anchor int64 `json:"anchor_unix_ns"`
	}
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &hdr) != nil {
		t.Fatal("no header")
	}
	return hdr.Anchor
}
