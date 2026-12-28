package emu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
)

// Admission is what a task's runner or a schedule tick holds of the host (D-651): a slot of the machine cap, and what
// its first session takes on its route (driver.Driver.Room), which goes to that session.
type Admission struct {
	Machine machinecap.Slot
	Session *slotfile.Held
}

// Release gives up what this process still holds of a.
func (a Admission) Release() {
	a.Session.Release()
	a.Machine.Release()
}

// Label names holder, whose first word is the workspace slug, on every slot of a.
func (a Admission) Label(holder string) error {
	if err := a.Machine.Label(holder); err != nil {
		return err
	}
	return a.Session.Label(holder)
}

// NoRoom is the refusal of an admission while a limit is reached. Error names the limit and its holders. Brief leaves
// the holders out, for a task's record, as they name other repos' workspaces.
type NoRoom struct{ Brief, Why string }

func (e NoRoom) Error() string { return e.Why }

// Admit takes, without waiting, a slot of the machine cap in p for holder and then room (nil for none), or nothing:
// with either limit reached it holds neither and returns NoRoom. It is the one admission of every task start, send,
// queued runner and schedule tick.
func Admit(hostState string, p *policy.Policy, holder string, room driver.Room) (Admission, error) {
	slot, err := machinecap.Take(hostState, p.MachineCap(), holder)
	if full := (machinecap.Full{}); errors.As(err, &full) {
		return Admission{}, NoRoom{Brief: fmt.Sprintf("the machine cap of %d is full", full.Limit), Why: full.Error()}
	}
	if err != nil || room == nil {
		return Admission{Machine: slot}, err
	}
	held, why, err := room()
	if err != nil || why != "" {
		slot.Release()
		if err != nil {
			return Admission{}, err
		}
		return Admission{}, NoRoom{Brief: "the host has no room for its session", Why: why}
	}
	return Admission{Machine: slot, Session: held}, nil
}

// TaskRoom is the room a session of a task of the repo at root needs, for holder. A task's options set none of its caps
// (TaskOptions), so they are the policy's.
func TaskRoom(c *config.Config, root repopkg.Path, holder string) (driver.Room, error) {
	return roomFor(c, root, nil, holder)
}

// TickRoom is the room the emu run args of a schedule on the repo at root needs, for holder.
func TickRoom(c *config.Config, root repopkg.Path, args []string, holder string) (driver.Room, error) {
	scoped := *c
	scoped.PolicyRepo = root.String()
	return roomFor(&scoped, root, args, holder)
}

func roomFor(c *config.Config, root repopkg.Path, args []string, holder string) (driver.Room, error) {
	o, err := ParseRun(args)
	if err != nil {
		return nil, err
	}
	d, err := Drivers(c).For(context.Background(), root, o.ForceLinux)
	if err != nil {
		return nil, err
	}
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	p.Apply(o, root.String(), d.Defaults())
	return d.Room(*o, root.String(), holder)
}

// tickSlotEnv is set in the environment of the emu run a schedule's tick starts to the descriptor of the slot the tick
// took for its session.
const tickSlotEnv = "EMU_SCHEDULE_SLOT_FD"

// TickSlotEnv is the environment entry that hands the emu run of a tick the slot at descriptor fd.
func TickSlotEnv(fd int) string { return tickSlotEnv + "=" + strconv.Itoa(fd) }

// tickSlot is the slot the tick that started this command handed down, nil for none. It clears the environment entry,
// which means nothing to a process this one starts.
func tickSlot() *slotfile.Held {
	fd, err := strconv.Atoi(os.Getenv(tickSlotEnv))
	if err != nil || fd < 3 {
		return nil
	}
	_ = os.Unsetenv(tickSlotEnv)
	return slotfile.FromFD(fd)
}
