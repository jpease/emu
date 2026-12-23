package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// Activity is the latest messages and tool calls of a running task's session, oldest first, as emu task status shows
// them (DECISIONS D-564): tool.Capture bounds and sanitizes each. Untrusted is always true: the session wrote them.
type Activity struct {
	Events    []tool.Event `json:"events"`
	Untrusted bool         `json:"untrusted"`
}

// activityFile is workspace.ActivityPath's file. PID and PIDStart are the runner that wrote it, so what a killed
// runner left is never shown as a later session's.
type activityFile struct {
	PID      int           `json:"pid"`
	PIDStart sys.ProcStart `json:"pid_start"`
	Events   []tool.Event  `json:"events"`
}

// activityEvery is how often the runner writes new events for a reader: a session that prints fast costs one small
// write per interval.
const activityEvery = 500 * time.Millisecond

// followActivity keeps the activity file of task t, which this process runs, at what c has read, until stop is called.
// stop removes the file and returns the first failure to write or remove it: the activity is lost then, and the session
// goes on.
func (h Host) followActivity(t workspace.Task, c *tool.Capture) (stop func() error) {
	path := workspace.ActivityPath(h.C, t.Slug)
	quit, done := make(chan struct{}), make(chan error, 1)
	go func() {
		tick := time.NewTicker(activityEvery)
		defer tick.Stop()
		written := 0
		var failed error
		for {
			select {
			case <-quit:
				done <- failed
				return
			case <-tick.C:
			}
			events, seen := c.Activity()
			if seen == written {
				continue
			}
			written = seen
			if err := writeActivity(path, activityFile{PID: t.Status.PID, PIDStart: t.Status.PIDStart, Events: events}); err != nil && failed == nil {
				failed = err
			}
		}
	}()
	return func() error {
		close(quit)
		err := <-done
		if rerr := os.Remove(path); err == nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = rerr
		}
		return err
	}
}

// writeActivity replaces the file at path whole (mode 0600), so a reader never sees half of it. It does not sync: the
// file means nothing after the runner is gone.
func writeActivity(path string, f activityFile) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp" // one runner writes it
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readActivity is what the runner of running task t last wrote of its session's activity; no events when it wrote none
// yet.
func readActivity(c *config.Config, t workspace.Task) (*Activity, error) {
	a := &Activity{Events: []tool.Event{}, Untrusted: true}
	b, err := os.ReadFile(workspace.ActivityPath(c, t.Slug))
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	var f activityFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil {
		return nil, err
	}
	if f.PID == t.Status.PID && f.PIDStart == t.Status.PIDStart && f.Events != nil {
		a.Events = f.Events
	}
	return a, nil
}

// text is the activity's lines for a person, fenced as session text; "" for none.
func (a *Activity) text() string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	for _, e := range a.Events {
		what := e.Kind
		if e.Kind == tool.EventTool {
			what += " " + e.Tool
		}
		fmt.Fprintf(&b, "%s %s: %s", e.At.Format(time.RFC3339), what, e.Text)
		if e.Truncated {
			b.WriteString(" [cut]")
		}
		b.WriteString("\n")
	}
	return sessionText("TASK ACTIVITY", b.String())
}
