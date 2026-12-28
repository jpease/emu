package docker

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

// The containers' memory budget (D-652): each session and verify run holds a slot file that records its GiB, under the
// Docker engine's memory minus engineReserve. Every emu instance shares it.

// engineReserve is the GiB of the engine's memory that no session gets: for the host, the proxy stack, the sidecars and
// the helper containers.
const engineReserve = 2

// memBudget is the budget of the engine of this host.
func memBudget(ctx context.Context, hostState string) (slotfile.Budget, error) {
	mem, err := dockercli.EngineMemory(ctx)
	if err != nil {
		return slotfile.Budget{}, sys.Errorf("cannot read the Docker engine's memory: %v", err)
	}
	return slotfile.Budget{Dir: filepath.Join(hostState, "containers", "slots"), Limit: budgetGiB(mem)}, nil
}

// budgetGiB is the budget of an engine of mem bytes. The engine reports the machine's memory without what the kernel
// keeps for itself, so it is rounded up to whole GiB: an 8 GB host has 6 GiB, one session of the default size.
func budgetGiB(mem uint64) uint64 {
	gib := wholeGiB(mem)
	return gib - min(gib, engineReserve)
}

func wholeGiB(bytes uint64) uint64 { return (bytes + uint64(sys.GiB) - 1) / uint64(sys.GiB) }

// MemUse is the containers' memory budget in GiB and what its holders wrote, for emu ls and task_info.
func MemUse(ctx context.Context, c *config.Config) (limit uint64, holders []string, err error) {
	b, err := memBudget(ctx, c.HostStateDir)
	if err != nil {
		return 0, nil, err
	}
	holders, err = b.Holders()
	return b.Limit, holders, err
}

// memClaim is a container's claim on the budget: a session's or a verify run's.
type memClaim struct {
	b       slotfile.Budget
	gib     uint64
	purpose string
}

// claimMem is the claim of a container with mem for purpose. One larger than the whole budget is an error: it could
// never start, so it is never queued.
func (d Driver) claimMem(ctx context.Context, mem sys.Mem, purpose string) (memClaim, error) {
	b, err := memBudget(ctx, d.Config.HostStateDir)
	if err != nil {
		return memClaim{}, err
	}
	m := memClaim{b: b, gib: wholeGiB(uint64(mem)), purpose: purpose}
	if m.gib > b.Limit {
		return memClaim{}, sys.Errorf("this container can never start: it needs %d GiB, the container memory budget is %d GiB\n"+
			"  the budget is the Docker engine's memory minus %d GiB\n  lower mem", m.gib, b.Limit, engineReserve)
	}
	return m, nil
}

// take holds the claim without waiting, or says why there is no room now.
func (m memClaim) take() (held *slotfile.Held, why string, err error) {
	held, used, holders, err := m.b.Take(m.purpose, m.gib)
	if err != nil || held != nil {
		return held, "", err
	}
	return nil, fmt.Sprintf("container memory budget reached (%d GiB)\n  %d GiB in use (%s); this container needs %d GiB",
		m.b.Limit, used, strings.Join(holders, "; "), m.gib), nil
}

// Room is driver.Driver's: the session's memory under the containers' budget.
func (d Driver) Room(o driver.RunOptions, _, purpose string) (driver.Room, error) {
	m, err := d.claimMem(context.Background(), o.MemOr(containerMem), purpose)
	if err != nil {
		return nil, err
	}
	return m.take, nil
}

// sessionMem holds the memory of a session of slug: what was taken for it before (o.Held), else its own claim, refused
// or with --wait queued while the budget is reached.
func (d Driver) sessionMem(ctx context.Context, slug repo.Slug, o *driver.RunOptions) (*slotfile.Held, error) {
	m, err := d.claimMem(ctx, o.MemOr(containerMem), slug.String()+" session")
	if err != nil {
		return nil, err
	}
	held, err := m.b.Adopt(o.Held, m.purpose, m.gib)
	if err != nil || held != nil {
		return held, err
	}
	err = driver.AwaitSlot(ctx, time.After, o.Wait, ", or add --wait to queue", func() (why, until string, err error) {
		held, why, err = m.take()
		return why, "one ends", err
	})
	return held, err
}
