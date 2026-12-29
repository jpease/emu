//go:build integration

package docker

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/term"
)

// terminal is a pseudo-terminal a test types at, and all that was written to it.
type terminal struct {
	t             *testing.T
	master, slave *os.File
	mu            sync.Mutex
	out           bytes.Buffer
}

// openTerminal opens a terminal wide enough that a shell does not wrap a line of a test.
func openTerminal(t *testing.T) *terminal {
	t.Helper()
	master, slave, err := term.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
	if err := term.Resize(slave, term.Size{Rows: 50, Cols: 200}); err != nil {
		t.Fatal(err)
	}
	tm := &terminal{t: t, master: master, slave: slave}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			tm.mu.Lock()
			tm.out.Write(b[:n])
			tm.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return tm
}

// attach makes the terminal cmd's own, before cmd starts.
func (tm *terminal) attach(cmd *exec.Cmd) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tm.slave, tm.slave, tm.slave
	cmd.SysProcAttr = term.Leader()
}

func (tm *terminal) text() string {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.out.String()
}

// await returns the length of the output once want has appeared in it past from. It fails when done closes first. A
// full-screen program moves the cursor between words, so want is one word there.
func (tm *terminal) await(want string, from int, done <-chan struct{}) int {
	tm.t.Helper()
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
		s := tm.text()
		if strings.Contains(s[from:], want) {
			return len(s)
		}
		select {
		case <-done:
			tm.t.Fatalf("the session ended without %q in its output:\n%q", want, tm.text())
		default:
		}
		if time.Now().After(end) {
			tm.t.Fatalf("no %q in the session's output:\n%q", want, s)
		}
	}
}

func (tm *terminal) press(keys string) {
	tm.t.Helper()
	if _, err := tm.master.WriteString(keys); err != nil {
		tm.t.Fatal(err)
	}
}
