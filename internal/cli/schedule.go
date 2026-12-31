package cli

import (
	"context"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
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

Install a LaunchAgent that runs 'emu run RUN_ARGS' on the repo on a timer, then 'emu import' when the run exits 0;
the branches are never merged. It shows the stored command lines and asks first.

  NAME         1 to 32 of a-z, 0-9 and -
  --every DUR  run every DUR (e.g. 30m, 6h; at least 15m)
  --at HH:MM   run daily at HH:MM, local time
  --repo DIR   the repo to run on (default: the one containing the current directory)
  --notify     show a macOS notification for every tick's result
  --max-load N skip a tick when the 1-minute load average is above N (default: the core count)
  --quiet HH:MM-HH:MM
               skip ticks that start inside this daily local-time window, instead of the policy's quiet key
  --yes        add without asking; required without a terminal or with --no-input
  RUN_ARGS     emu run's options and tool, then its own -- and the tool's arguments; not the repo, not --fresh, not --workspace

Docs: {docs}/guides/scheduled-runs.md#adding-a-schedule
`
	scheduleLsUsage = `usage: emu schedule ls [--json]

List the schedules: timer, repo, stored emu run arguments, options, pause, stale environment and last result.

  --json  print a JSON array, one object per schedule; [] when there are none

Docs: {docs}/guides/scheduled-runs.md#managing-schedules
`
	scheduleRmUsage = `usage: emu schedule rm [--force] NAME

Unload the schedule's LaunchAgent and delete it; its log is kept. A running session of its repo is stopped after
asking.

  --force   stop a running session without asking (required without a terminal or with --no-input)
  NAME      the schedule

Docs: {docs}/guides/scheduled-runs.md#managing-schedules
`
	scheduleResumeUsage = `usage: emu schedule resume NAME

Clear a schedule's pause, after a refused import or 3 abnormal session endings in a row, so its next tick runs.

  NAME   the schedule

Docs: {docs}/guides/scheduled-runs.md#managing-schedules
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
	h, err := schedule.StdHost(c)
	if err != nil {
		return err
	}
	if err := emu.CheckScheduledCodex(context.Background(), c, o.RepoArg, o.RunArgs); err != nil {
		return err
	}
	return schedule.Add(h, schedule.AddOptions(o))
}

func (o scheduleLsCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c)
	if err != nil {
		return err
	}
	return schedule.List(h, o.json)
}

func (o scheduleRmCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c)
	if err != nil {
		return err
	}
	return schedule.Remove(h, o.name, o.force)
}

func (o scheduleResumeCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c)
	if err != nil {
		return err
	}
	return schedule.Resume(h, o.name)
}

func (o scheduleTickCommand) Exec(c *config.Config) error {
	h, err := schedule.StdHost(c)
	if err != nil {
		return err
	}
	return schedule.Tick(h, o.name)
}
