package docker

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
	"github.com/jpease/emu/internal/tool"
)

// TestStopAtDeadlineRepeatsUntilTheSessionEnds checks that a stop which reports success is repeated: it may have come
// before docker made the container.
func TestStopAtDeadlineRepeatsUntilTheSessionEnds(t *testing.T) {
	var calls []string
	done := make(chan struct{})
	stopAtDeadline("emu-s", done, func(name string) error {
		if calls = append(calls, name); len(calls) == 2 {
			close(done)
		}
		return nil
	})
	if !slices.Equal(calls, []string{"emu-s", "emu-s"}) {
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

// The timer runs to the deadline the container is labelled with, not for a --timeout of its own. The first stop is
// refused, as for a container docker has not made yet.
func TestSuperviseStopsAtTheLabelledDeadline(t *testing.T) {
	_, child := inFakeDocker(t, `case "$1" in
run) i=0; while [ ! -e "$dir/stopped" ]; do i=$((i+1)); [ $i -gt 80 ] && exit 9; sleep 0.1; done; exit 143 ;;
stop) [ -e "$dir/early" ] || { : > "$dir/early"; exit 1; }; : > "$dir/stopped" ;;
esac
`)
	if !child {
		return
	}
	o := &driver.RunOptions{Tool: tool.ToolClaude, Timeout: sys.Timeout(time.Hour)}
	p := containerPlan{id: newSessionID(o.Tool, repo.SlugFor("/r/s"), 7), args: []string{"run"}, deadline: Deadline{Unix: time.Now().Unix() + 1}}
	notes := &driver.SessionNotes{}
	rc, _ := superviseContainer(context.Background(), p, nil, sys.DiskProbe{}, o, notes)
	if rc != 143 || notes.Reason() != driver.EndDeadline {
		t.Errorf("status %d, end reason %q; want 143 and %q", rc, notes.Reason(), driver.EndDeadline)
	}
}

// A session at a terminal runs behind the relay: the docker client has a terminal of the same size, its output is
// filtered, the warning comes before the deadline, and the terminal's modes are back at the end.
func TestSuperviseWarnsAtATerminal(t *testing.T) {
	_, child := inFakeDocker(t, `case "$1" in
run) printf 'size %s\033]52;c;aGk=\007|' "$(stty size)"; while [ ! -e "$dir/stopped" ]; do sleep 0.1; done; exit 143 ;;
stop) : > "$dir/stopped" ;;
esac
`)
	if !child {
		return
	}
	master, slave, err := term.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer func() { _ = master.Close() }()
	if err := term.Resize(slave, term.Size{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	shown := make(chan string)
	go func() {
		var b strings.Builder
		_, _ = io.Copy(&b, master) // ends once every slave is closed
		shown <- b.String()
	}()
	modes := func() string {
		cmd := exec.Command("/bin/stty", "-g")
		cmd.Stdin = slave
		out, _ := cmd.Output()
		return string(out)
	}
	before := modes()
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = slave, slave
	o := &driver.RunOptions{Tool: tool.ToolClaude, Timeout: sys.Timeout(6 * time.Second)}
	p := containerPlan{id: newSessionID(o.Tool, repo.SlugFor("/r/s"), 7), args: []string{"run"}, deadline: Deadline{Unix: time.Now().Unix() + 6}, tty: true}
	notes := &driver.SessionNotes{}
	rc, _ := superviseContainer(context.Background(), p, nil, sys.DiskProbe{}, o, notes)
	os.Stdin, os.Stdout = stdin, stdout
	if rc != 143 || notes.Reason() != driver.EndDeadline {
		t.Errorf("status %d, end reason %q; want 143 and %q", rc, notes.Reason(), driver.EndDeadline)
	}
	if after := modes(); before == "" || after != before {
		t.Errorf("modes %q, want %q", after, before)
	}
	_ = slave.Close()
	if s := <-shown; !strings.HasPrefix(s, "size 24 80|") || !strings.Contains(s, "emu: this session ends at ") {
		t.Errorf("the terminal got %q", s)
	}
}

func TestRemoveSessionContainer(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		gone         bool
	}{
		{"removed", "exit 0\n", true},
		{"the daemon is away", "exit 1\n", false},
		{"rm fails and ps lists none", "[ \"$1\" = rm ] && exit 1\nexit 0\n", true},
		{"rm fails and ps lists it", "[ \"$1\" = rm ] && exit 1\nprintf 'emu-claude-r-1a2b3c-7\\trunning\\n'\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, child := inFakeDocker(t, tc.script); child {
				if got := removeSessionContainer(context.Background(), SessionID{s: "emu-claude-r-1a2b3c-7"}); got != tc.gone {
					t.Errorf("gone = %v, want %v", got, tc.gone)
				}
			}
		})
	}
}

func TestLeftBehind(t *testing.T) {
	got := leftBehind(SessionID{s: "emu-claude-r-1a2b3c-7"})
	for _, want := range []string{"emu-claude-r-1a2b3c-7", "emu watch"} {
		if !strings.Contains(got, want) {
			t.Errorf("leftBehind = %q, want it to name %q", got, want)
		}
	}
}
