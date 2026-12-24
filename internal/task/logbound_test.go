package task

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// A session cannot fill the host volume through its task's log: a runner copies at most 4 MiB of what the session
// wrote, sanitized and prefixed so that no line passes for one of emu's, and still reads what came after the cap.
func TestTheTaskLogKeepsABoundedCopyOfSessionOutput(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		line := []byte("forged\x1b[2J " + strings.Repeat("x", 1000) + "\n")
		for range 5 << 10 {
			if _, err := o.Stdout.Write(line); err != nil {
				return 0, "", err
			}
		}
		return f.cv.session(ctx, tk, o)
	}
	f.start(t)
	log := f.out.String()
	if n := len(log); n > 4<<20+64<<10 {
		t.Errorf("the log holds %d bytes; want at most the 4 MiB session cap and emu's own lines", n)
	}
	if !strings.Contains(log, "bytes of session output dropped") || strings.Contains(log, "\x1b") || strings.Contains(log, "\nforged") {
		t.Error("session output is not capped, sanitized and prefixed")
	}
	if got := f.task(t, "fix-login").Session; got != convoID {
		t.Errorf("conversation id %q; want %s, printed after the cap", got, convoID)
	}
}

// A log above 64 MiB is moved to <log>.1 before the next runner appends to it.
func TestALargeTaskLogIsRotatedBeforeARunnerStarts(t *testing.T) {
	t.Parallel()
	f := newFlow(t, tool.ToolClaude)
	f.start(t)
	log := f.h.logPath(f.task(t, "fix-login"))
	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(log, 64<<20+1); err != nil {
		t.Fatal(err)
	}
	if err := f.send(t, "go on"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(log + ".1"); err != nil || st.Size() != 64<<20+1 {
		t.Errorf("rotated log: %v, %v", st, err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Errorf("the large log is still in place: %v", err)
	}
}

// What emu itself prints while it runs a task's session and imports it, and what a child given its stderr writes, go
// into the log under the same cap as the session's output.
func TestTheRunnersOwnMessagesShareTheSessionCap(t *testing.T) {
	f := newFlow(t, tool.ToolClaude)
	f.h.Relay = relayStdio
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		child := exec.Command("sh", "-c", "echo from-a-child >&2")
		child.Stderr = os.Stderr
		if err := child.Run(); err != nil {
			return 0, "", err
		}
		return f.cv.session(ctx, tk, o)
	}
	f.h.Import = func(workspace.Task) error {
		for range 5 << 10 {
			fmt.Println("import report", strings.Repeat("x", 1000))
		}
		return nil
	}
	stdout, stderr := os.Stdout, os.Stderr
	f.start(t)
	if os.Stdout != stdout || os.Stderr != stderr {
		t.Fatal("the process's output was not restored")
	}
	log := f.out.String()
	if n := len(log); n > 4<<20+64<<10 {
		t.Errorf("the log holds %d bytes; want at most the 4 MiB cap and the runner's own lines", n)
	}
	for _, want := range []string{"\n  | from-a-child\n", "\n  | import report x", "bytes of session output dropped"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}

// emu task forget removes the task's log and its rotated copy, and leaves those of a task it keeps.
func TestForgetRemovesTheTaskLog(t *testing.T) {
	t.Parallel()
	r := newForgetRepo(t)
	gone := r.task(t, "gone", imported(), nil)
	kept := r.task(t, "kept", imported(), nil)
	var logs []string
	for _, tk := range []workspace.Task{gone, kept} {
		logs = append(logs, r.h.logPath(tk), r.h.logPath(tk)+".1")
	}
	for _, log := range logs {
		if err := os.WriteFile(log, []byte("session output\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.forget(ForgetOptions{Names: []repo.TaskName{gone.Name}}); err != nil {
		t.Fatal(err)
	}
	for i, log := range logs {
		if _, err := os.Stat(log); os.IsNotExist(err) != (i < 2) {
			t.Errorf("%s after forgetting gone: %v", filepath.Base(log), err)
		}
	}
}
