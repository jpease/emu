package sys

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestStartOf(t *testing.T) {
	a, ok, err := StartOf(os.Getpid())
	if err != nil || !ok {
		t.Fatalf("StartOf(self) = %d, %v, %v", a, ok, err)
	}
	now := time.Now().UnixMicro()
	if int64(a) <= 0 || int64(a) > now {
		t.Errorf("start %d is not in the past (now %d)", a, now)
	}
	if b, _, _ := StartOf(os.Getpid()); b != a {
		t.Errorf("start changed between reads: %d, then %d", a, b)
	}
	parent, ok, err := StartOf(os.Getppid())
	if err != nil || !ok || parent > a {
		t.Errorf("StartOf(parent) = %d, %v, %v; want a start no later than ours (%d)", parent, ok, err, a)
	}
}

func TestStartOfGone(t *testing.T) {
	cmd := exec.Command("/usr/bin/true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	// The child is reaped, so its pid is free (and almost surely not reused this quickly).
	if s, ok, err := StartOf(cmd.Process.Pid); ok || err != nil {
		t.Errorf("StartOf(reaped child) = %d, %v, %v; want no process", s, ok, err)
	}
}

// waitGone fails unless StartOf reports no process at pid within 2 s.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, ok, _ := StartOf(pid); !ok {
			return
		}
	}
	t.Fatalf("pid %d still reads as a process 2 s after it was killed", pid)
}

// A child that has exited but not been waited for is a zombie: the kernel still lists it, but it runs nothing.
func TestStartOfZombie(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	if _, ok, err := StartOf(cmd.Process.Pid); !ok || err != nil {
		t.Fatalf("StartOf(live child) ok=%v err=%v; want a process", ok, err)
	}
	_ = cmd.Process.Kill()
	waitGone(t, cmd.Process.Pid)
}

// A runner started through Detached by a starter that stays alive is reaped when it dies, so it reads as gone.
func TestDetachedChildReaped(t *testing.T) {
	pid, err := Detached{Exe: "/bin/sleep", Args: []string{"60"}, Log: filepath.Join(t.TempDir(), "d.log")}.Start()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := StartOf(pid); !ok || err != nil {
		t.Fatalf("StartOf(live runner) ok=%v err=%v; want a process", ok, err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitGone(t, pid)
}

func TestNotifyExit(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	stop := make(chan struct{})
	defer close(stop)
	exited, err := NotifyExit(cmd.Process.Pid, stop)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		t.Fatalf("exit reported for a live process: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	_ = cmd.Process.Kill()
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("exit wait failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exit not reported")
	}
}

func TestNotifyExitAlreadyGone(t *testing.T) {
	cmd := exec.Command("/usr/bin/true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	exited, err := NotifyExit(cmd.Process.Pid, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("exit wait failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a gone process must count as exited at once")
	}
}
