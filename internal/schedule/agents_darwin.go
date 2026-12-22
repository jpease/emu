package schedule

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// StdAgents is this host's scheduler: launchd.
func StdAgents() (Agents, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return launchdAgents{home: home, uid: os.Getuid(), launchctl: runLaunchctl}, nil
}

// runLaunchctl is the only place emu runs launchctl for a job.
func runLaunchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return sys.Errorf("launchctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// notifyTimeout bounds osascript, so a notification never holds up the tick or task runner that shows it.
const notifyTimeout = 10 * time.Second

// Notify displays a notification (osascript), for a tick's result and a task's task_notify.
func Notify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/usr/bin/osascript", notifyArgv(title, body)...).CombinedOutput(); err != nil {
		return sys.Errorf("osascript: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// sysctlLoad is the host's 1-minute load average.
func sysctlLoad() (float64, error) {
	out, err := exec.Command("sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return 0, err
	}
	return ParseLoadAvg(string(out))
}
