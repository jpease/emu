package emu

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/sys"
)

func noteReader(raw string, err error) func() ([]byte, error) {
	return func() ([]byte, error) { return []byte(raw), err }
}

// At a terminal the session's end prints the agent's note, labelled as its words; the control and invisible
// characters it carries are shown as review shows them, and a note over the limit is cut and says so.
func TestShowHandoffAtATerminal(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	con := sys.Console{Out: &out, OutTTY: true}
	showHandoff(con, noteReader("done: a.go\x1b[2J\nneeds host: sign\u202eevil\n", nil))
	got := out.String()
	if !strings.Contains(got, "the agent's handoff note (its words, not emu's; ~/emu-handoff.md)") || !strings.Contains(got, "done: a.go[2J\n") ||
		!strings.Contains(got, "sign<U+202E>evil") || strings.Contains(got, "\x1b") || strings.Contains(got, "\u202e") {
		t.Errorf("session end printed %q", got)
	}
	if strings.Contains(got, "SESSION-AUTHORED") {
		t.Errorf("a terminal needs no fence: %q", got)
	}

	out.Reset()
	showHandoff(con, noteReader(strings.Repeat("x", ghctx.MaxHandoffBytes+1), nil))
	if got := out.String(); !strings.Contains(got, "[note cut at 16k; the agent's file is longer]") || strings.Count(got, "x") != ghctx.MaxHandoffBytes {
		t.Errorf("over the limit: %d x's, %q", strings.Count(got, "x"), got[max(0, len(got)-80):])
	}
}

// With stdout piped, or with no note, the end of a session prints nothing of it; an unreadable note is said, never
// shown as empty.
func TestShowHandoffOtherwise(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		outTTY bool
		read   func() ([]byte, error)
		want   string
	}{
		{"piped", false, noteReader("hello", nil), ""},
		{"piped and never read", false, func() ([]byte, error) { t.Error("read the note for a pipe"); return nil, nil }, ""},
		{"no note", true, noteReader("", nil), ""},
		{"blank note", true, noteReader(" \n\t\n", nil), ""},
		{"unreadable", true, noteReader("", errors.New("docker is down\x1b[2J")), "note: cannot read the agent's handoff note: docker is down[2J\n"},
	} {
		var out strings.Builder
		showHandoff(sys.Console{Out: &out, OutTTY: tc.outTTY}, tc.read)
		if out.String() != tc.want {
			t.Errorf("%s: printed %q, want %q", tc.name, out.String(), tc.want)
		}
	}
}

// The guide tells the agent where to write the note and how long it may be.
func TestGuideTellsTheAgentToWriteTheHandoffNote(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"~/" + ghctx.HandoffName, "at most 16 KiB", "what you finished", "which step needs the host"} {
		if !strings.Contains(guide.Linux, want) || !strings.Contains(guide.MacOS, want) {
			t.Errorf("a guide lacks %q", want)
		}
	}
	if ghctx.HandoffFile != "/home/agent/"+ghctx.HandoffName {
		t.Errorf("HandoffFile %q is not beside the outbox", ghctx.HandoffFile)
	}
}

// The guide's default caps are the ones emu run applies and emu policy init writes: a number changed there must change
// the guide. The macOS guide states no CPU or memory default.
func TestGuideStatesTheRunDefaults(t *testing.T) {
	t.Parallel()
	o, _, err := ScanRunArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	mem := dockerdriver.Driver{}.Defaults().Mem
	hours := time.Duration(o.Timeout) / time.Hour
	if time.Duration(o.Timeout) != hours*time.Hour || int64(mem)%int64(sys.GiB) != 0 {
		t.Fatalf("defaults %v and %v are no longer whole hours and GiB; reword the guide", o.Timeout, mem)
	}
	idle := time.Duration(ScheduleIdleTimeout) / time.Minute
	both := []string{fmt.Sprintf("%d hours of wall time", hours), fmt.Sprintf("after %d minutes without output", idle)}
	for _, want := range both {
		if !strings.Contains(guide.MacOS, want) {
			t.Errorf("macOS guide lacks %q", want)
		}
	}
	for _, want := range append(both, fmt.Sprintf("%s CPUs", o.CPUs), fmt.Sprintf("%d GiB of memory", int64(mem)/int64(sys.GiB))) {
		if !strings.Contains(guide.Linux, want) {
			t.Errorf("Linux guide lacks %q", want)
		}
	}
}
