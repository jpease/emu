//go:build integration

package docker

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Ctrl-P reaches the session's shell at the first press: Docker's default detach sequence would hold it back until the
// next key.
func TestContainerCtrlPReachesTheShellAtOnce(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	tm := openTerminal(t)
	cmd := exec.Command(filepath.Join(binDir(t), "emu"), "run", "--timeout", "3m", "shell")
	cmd.Dir = repo
	tm.attach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ended error
	done := make(chan struct{})
	go func() {
		ended = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() { _ = cmd.Process.Signal(syscall.SIGTERM) })

	const line = "echo emu-$((40+2))"
	tm.press(line + "\r")
	n := tm.await("emu-42", 0, done)
	tm.press("\x10") // Ctrl-P alone: nothing follows until the shell has redrawn the line
	n = tm.await(line, n, done)
	tm.press("\r")
	tm.await("emu-42", n, done)
	tm.press("exit\r")
	select {
	case <-done:
		if ended != nil {
			t.Errorf("session: %v", ended)
		}
	case <-time.After(time.Minute):
		t.Error("the session did not end on exit")
	}
}
