//go:build integration

package docker

import (
	"bufio"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// startSession runs a long-lived shell session in repo and returns once it has printed READY, with a function that
// ends it. The session writes ./live-marker into the workspace first.
func startSession(t *testing.T, repo string) (stop func()) {
	t.Helper()
	cmd := exec.Command(filepath.Join(binDir(t), "emu"), "run", "--timeout", "10m", "shell", "--", "bash", "-c",
		"echo live > ./live-marker; echo READY; sleep 600")
	cmd.Dir = repo
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	ready := make(chan struct{})
	var mu sync.Mutex
	var log strings.Builder
	output := func() string { mu.Lock(); defer mu.Unlock(); return log.String() }
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			mu.Lock()
			log.WriteString(sc.Text() + "\n")
			mu.Unlock()
			if sc.Text() == "READY" {
				close(ready)
			}
		}
	}()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); _ = pw.Close(); close(done) }()
	stop = func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
	t.Cleanup(stop)
	select {
	case <-ready:
	case <-done:
		t.Fatalf("session ended before it was ready:\n%s", output())
	case <-time.After(4 * time.Minute):
		t.Fatalf("session not ready:\n%s", output())
	}
	return stop
}

// While a session is live, a second session, --fresh and rm on the same repo are refused and delete nothing.
func testLiveWorkspaceProtected(t *testing.T, repo string) {
	t.Helper()
	stop := startSession(t, repo)
	refused := func(what string, r result) {
		t.Helper()
		if r.rc == 0 || !strings.Contains(r.out, "workspace ") {
			t.Errorf("%s: want a refusal naming the workspace, got rc=%d\n%s", what, r.rc, r.out)
		}
	}
	refused("second session", run(t, repo, "run", "--timeout", "1m", "shell", "--", "true"))
	r := run(t, repo, "run", "--fresh", "--timeout", "1m", "shell", "--", "true")
	refused("--fresh", r)
	if strings.Contains(r.out, "removing workspace") {
		t.Errorf("--fresh started deleting the live workspace\n%s", r.out)
	}
	refused("rm", run(t, repo, "rm"))
	stop()
	r = run(t, repo, "run", "--timeout", "1m", "shell", "--", "cat", "./live-marker")
	if r.rc != 0 || !strings.Contains(r.out, "live") {
		t.Errorf("the live workspace did not survive (rc=%d)\n%s", r.rc, r.out)
	}
}

func TestContainerLiveWorkspaceProtected(t *testing.T) {
	needContainerRoute(t)
	testLiveWorkspaceProtected(t, newRepo(t, "go.mod"))
}
