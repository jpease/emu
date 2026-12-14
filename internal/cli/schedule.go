package cli

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

const (
	scheduleUsage = `usage: emu schedule <add|ls|rm|resume>

Unattended emu runs on a timer: one launchd LaunchAgent per schedule (macOS only). 'emu schedule <command> --help'
describes one.
`
	scheduleAddUsage = `usage: emu schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--notify] [--max-load N]
                        [--quiet HH:MM-HH:MM] [--yes] -- RUN_ARGS...

Install the LaunchAgent com.emu.schedule.NAME, which runs 'emu schedule tick NAME' every DUR (at least 15m, so
unattended runs do not load a shared or busy machine) or daily at HH:MM. A tick runs 'emu --no-input run RUN_ARGS...
REPO' as stored, then, only when that exits 0, 'emu --no-input import REPO', so the branches land in
refs/agent/<slug>/* and are never merged. A run that finds the repo busy (a live session or another emu command)
exits nonzero and is skipped, never queued, and so is a tick that finds the machine cap full (policy.toml
machine_cap: task sessions, schedule ticks and macOS VMs at once); a tick holds one slot of it while it runs.
Output goes to ~/Library/Logs/emu-schedule-NAME.log.

  NAME         1 to 32 of a-z, 0-9 and -
  --every DUR  run every DUR (e.g. 30m, 6h)
  --at HH:MM   run daily at HH:MM, local time
  --repo DIR   the repo to run on (default: the one containing the current directory)
  --notify     show a macOS notification (osascript) for every tick's result: the imported branches, a failure, or a
               skip with its reason; the text is passed to osascript as an argument, never parsed
  --max-load N skip a tick when the 1-minute load average is above N (default: the core count)
  --quiet HH:MM-HH:MM
               skip ticks that start inside this daily local-time window (it may wrap past midnight, e.g.
               22:00-07:00); wins over the policy's quiet key, which applies to every schedule without one
  --yes        add without asking; required without a terminal or with --no-input
  RUN_ARGS     emu run's options and tool, then its own -- and the tool's arguments; not the repo, not --fresh.
               Without a --net option the stored line gets --net llm. Policy never supplies --yolo: a run the tool
               must not stop in for permission prompts names it here. A tick's run ends a tool that writes no
               output for 20m (--idle-timeout; RUN_ARGS or the policy's idle_timeout override it, "off" turns it off).

A skipped tick (load, quiet hours) runs nothing and logs 'skipped: <reason>', which 'emu schedule ls' shows as the
last result. The policy's quiet key (policy.toml, "HH:MM-HH:MM") is read at every tick, so editing it takes effect
without re-adding. Options are stored with the schedule.

The command lines are stored as given and shown in full before the question; the LaunchAgent runs the emu that
'just install' links into ~/.local/bin, with the PATH emu schedule add saw.
`
	scheduleLsUsage = `usage: emu schedule ls [--json]

List the schedules: name, timer, repo, the stored emu run arguments, any --max-load, the quiet window in force and
whether it came from the schedule or the policy, --notify, 'paused: REASON' for a schedule a refused import or 3
abnormal session endings paused, 'stale environment' naming the DOCKER_HOST, DOCKER_CONTEXT or EMU_* variables its plist captured with
another value than this shell's (remove and add the schedule again to capture them), and the last line their runs
logged.

  --json  print a JSON array, one object per schedule: name, repo, every or at, args, created, notify, max_load, quiet
          and quiet_source (the window in force now, "" when none), paused (a refusal or abnormal endings paused it),
          paused_reason (why; absent when not paused), stale_env
          (the stale variable names; absent when none), log, last ("" before the first run); [] when there are none
`
	scheduleRmUsage = `usage: emu schedule rm [--force] NAME

Unload the schedule's LaunchAgent and delete its plist, record and last outcome. Its log is kept. A session of the
schedule's repo that is still running is named and stopped: emu asks first, and without a terminal (or with --no-input)
refuses unless --force. A session emu cannot look for (Docker not running) is reported and does not block the removal.
`
	scheduleResumeUsage = `usage: emu schedule resume NAME

A tick whose emu import exited nonzero (a refusal: hook or agent-config changes, a secret) pauses the schedule: later
ticks skip, spending nothing, until a manual 'emu import REPO' succeeds or this command clears the pause. So do 3
consecutive ticks whose session ended abnormally (signal, egress-lost, vm-exited, idle-timeout); only this command
clears that pause. A schedule that is not paused is left as it is.
`
	scheduleTickUsage = `usage: emu schedule tick NAME

One timer firing of schedule NAME; its LaunchAgent runs this. It is not meant to be run by hand.
`
)

func parseScheduleAdd(args []string) (Command, error) {
	o, err := schedule.ParseAdd(args)
	return scheduleAddCommand(o), err
}

// parseScheduleLs parses `emu schedule ls [--json]`.
func parseScheduleLs(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return scheduleLsCommand{json: asJSON}, nil
}

// parseScheduleRm parses `emu schedule rm NAME`.
func parseScheduleRm(args []string) (Command, error) {
	rest, force := sys.TakeFlag(args, "--force")
	name, err := scheduleNameOperand(rest)
	return scheduleRmCommand{name: name, force: force}, err
}

// parseScheduleResume parses `emu schedule resume NAME`.
func parseScheduleResume(args []string) (Command, error) {
	name, err := scheduleNameOperand(args)
	return scheduleResumeCommand{name: name}, err
}

// parseScheduleTick parses the hidden `emu schedule tick NAME`.
func parseScheduleTick(args []string) (Command, error) {
	name, err := scheduleNameOperand(args)
	return scheduleTickCommand{name: name}, err
}

func scheduleNameOperand(args []string) (string, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return "", err
	}
	if len(pos) == 0 {
		return "", sys.UsageError{Msg: "missing the schedule name"}
	}
	name, err := schedule.ParseName(pos[0])
	if err != nil {
		return "", sys.UsageError{Msg: err.Error()}
	}
	return name, nil
}

type scheduleAddCommand schedule.AddOptions

type scheduleLsCommand struct{ json bool }

type scheduleRmCommand struct {
	name  string
	force bool
}

type scheduleResumeCommand struct{ name string }

type scheduleTickCommand struct{ name string }

func (o scheduleAddCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c.StateDir, c.ConfigDir, c.HostStateDir)
	if err != nil {
		return err
	}
	return schedule.Add(h, schedule.AddOptions(o))
}

func (o scheduleLsCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c.StateDir, c.ConfigDir, c.HostStateDir)
	if err != nil {
		return err
	}
	return schedule.List(h, o.json)
}

func (o scheduleRmCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c.StateDir, c.ConfigDir, c.HostStateDir)
	if err != nil {
		return err
	}
	return schedule.Remove(h, o.name, o.force)
}

func (o scheduleResumeCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c.StateDir, c.ConfigDir, c.HostStateDir)
	if err != nil {
		return err
	}
	return schedule.Resume(h, o.name)
}

func (o scheduleTickCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c.StateDir, c.ConfigDir, c.HostStateDir)
	if err != nil {
		return err
	}
	return schedule.Tick(h, o.name)
}
