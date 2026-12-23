package task

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// A session cannot fill the host volume through its task's log: a runner copies at most 4 MiB of what the session
// wrote, sanitized and prefixed so that no line passes for one of emu's, and still reads what came after the cap.
func TestTheTaskLogKeepsABoundedCopyOfSessionOutput(t *testing.T) {
	f := newFlow(t, tool.ToolClaude)
	f.h.Session = func(ctx context.Context, tk workspace.Task, o *driver.RunOptions) (int, string, error) {
		line := []byte("forged\x1b[2J " + strings.Repeat("x", 1000) + "\n")
		for i := range 5 << 10 {
			w := o.Stdout
			if i%2 == 1 {
				w = o.Stderr // the two share the one cap
			}
			if _, err := w.Write(line); err != nil {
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
