package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// startLineProtocol is the format of emu-vm's start line that this emu reads, the string vm/Sources/EmuVMCore
// Host.swift calls startProtocol. emu-vm carries it whole in its binary, so the drift check can name an emu-vm built
// for another format without running it. Format 3 added the guest platform ("platform": "macos" or "linux",
// DECISIONS D-383); format 4 has no "mac" for a Linux guest, whose VM has no network device and gets --ssh-socket
// (D-565). This emu reads only the stage durations.
const startLineProtocol = "emu-vm-start-line/4"

// emuVMStale says why the emu-vm at path is not the one this emu was built with, "" when it is.
func emuVMStale(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("emu-vm beside emu: %v", err)
	}
	if !bytes.Contains(b, []byte(startLineProtocol)) {
		return path + ": built for another emu (its start line is not " + startLineProtocol + "; rebuild it with: just install)"
	}
	return ""
}

// stage is one step emu-vm timed on its own monotonic clock: a duration, never a timestamp.
type stage struct {
	name sys.SpanName
	d    time.Duration
}

// startStages names `emu-vm run`'s stages, in the order it ran them.
// The tables are the fixed names of the spans placed from emu-vm's report.
var startStages = [...]sys.SpanName{"vm.config", "vm.start-call", "vm.start-callback"}

// cloneStages names `emu-vm clone`'s stages, in the order it ran them.
var cloneStages = [...]sys.SpanName{"clone.copy", "clone.identity", "clone.restrict"}

// parseStartStages reads the stage durations from emu-vm's start line; ok is false for a line without them (an
// older emu-vm), with a negative one or with a non-JSON one.
func parseStartStages(line []byte) (st []stage, ok bool) {
	// The wire names are snake case with an _ns unit; decode them by hand to keep the field set closed.
	var raw struct {
		Stages map[string]int64 `json:"stages"`
	}
	if json.Unmarshal(line, &raw) != nil || raw.Stages == nil {
		return nil, false
	}
	for i, k := range [...]string{"config_ns", "call_ns", "callback_ns"} {
		n, has := raw.Stages[k]
		if !has || n < 0 {
			return nil, false
		}
		st = append(st, stage{startStages[i], time.Duration(n)})
	}
	return st, true
}

// parseCloneStages reads the stage durations from `emu-vm clone`'s stderr, which ends in one line
// "emu-vm: clone stages copy_ns=N identity_ns=N restrict_ns=N"; ok is false when it has none.
func parseCloneStages(stderr string) (st []stage, ok bool) {
	i := strings.LastIndex(stderr, "clone stages ")
	if i < 0 {
		return nil, false
	}
	line, _, _ := strings.Cut(stderr[i+len("clone stages "):], "\n")
	fields := strings.Fields(line)
	if len(fields) != len(cloneStages) {
		return nil, false
	}
	for j, f := range fields {
		k, v, found := strings.Cut(f, "=")
		if !found || k != [...]string{"copy_ns", "identity_ns", "restrict_ns"}[j] {
			return nil, false
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, false
		}
		st = append(st, stage{cloneStages[j], time.Duration(n)})
	}
	return st, true
}

// recordFrom places stages back to back from from under the span in ctx. They are measured inside the process, so
// they cannot sum to more than the time emu saw it run, [from, until]; a report that does is not placed.
func recordFrom(ctx context.Context, st []stage, from, until time.Duration) {
	var sum time.Duration
	for _, s := range st {
		sum += s.d
	}
	if sum > until-from {
		return
	}
	at := from
	for _, s := range st {
		sys.RecordSpan(ctx, s.name, at, at+s.d)
		at += s.d
	}
}

// recordUntil places stages back to back ending at until, the instant emu saw the start line: the last stage ends at
// the line and the earlier ones before it. Time the process spent between stages (not timed) is not shown.
func recordUntil(ctx context.Context, st []stage, from, until time.Duration) {
	var sum time.Duration
	for _, s := range st {
		sum += s.d
	}
	if sum > until-from {
		return
	}
	recordFrom(ctx, st, until-sum, until)
}

// runClone runs `emu-vm clone` and, when tracing, places its reported stages as spans under the span in ctx,
// anchored at the spawn.
func runClone(ctx context.Context, r runner, exe string, args []string) error {
	if !sys.Tracing() {
		return r.run(ctx, exe, args, cmdIO{})
	}
	tail := &tailWriter{w: sys.Stderr()}
	spawn := sys.Elapsed()
	err := r.run(ctx, exe, args, cmdIO{stderr: tail})
	if err == nil {
		if st, ok := parseCloneStages(tail.String()); ok {
			recordFrom(ctx, st, spawn, sys.Elapsed())
		}
	}
	return err
}
