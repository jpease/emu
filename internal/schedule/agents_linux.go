package schedule

import "github.com/jpease/emu/internal/sys"

// StdAgents refuses: schedules are launchd LaunchAgents, and there is no Linux scheduler yet, so every emu schedule
// command refuses here, tick included.
func StdAgents() (Agents, error) {
	return nil, sys.Errorf("emu schedule needs macOS: schedules are launchd LaunchAgents, and this host runs linux")
}

// Notify refuses: notifications are macOS's. Ticks never reach it (the scheduler refuses first); a task runner with
// task_notify on logs this.
func Notify(string, string) error {
	return sys.Errorf("notifications need macOS (osascript), and this host runs linux")
}

// sysctlLoad refuses: ticks run only under the scheduler, which refuses first.
func sysctlLoad() (float64, error) {
	return 0, sys.Errorf("the load average needs macOS (sysctl vm.loadavg), and this host runs linux")
}
