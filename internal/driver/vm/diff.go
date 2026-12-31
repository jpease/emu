package vm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// reach is how another emu process gets an ssh connection to a session's guest: Host is the leased address of a macOS
// guest or the name of a Linux one, whose VM listens on Socket. The clone holds it while the tool runs. The host key
// pinned beside it (cloneKnown) is the boot's own, so a guest that took over an address is refused.
type reach struct {
	Host   string `json:"host"`
	Socket string `json:"socket,omitempty"`
}

func reachPath(clone string) string { return filepath.Join(clone, "reach.json") }

func writeReach(clone string, r reach) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return config.WriteAtomic(reachPath(clone), b, 0o600)
}

func dropReach(clone string) { _ = os.Remove(reachPath(clone)) }

// guestOf is the guest of the session that runs in clone; ok is false when no tool runs in it.
func (d *Driver) guestOf(clone string) (g guest, ok bool, err error) {
	b, err := os.ReadFile(reachPath(clone))
	if errors.Is(err, fs.ErrNotExist) {
		return guest{}, false, nil
	}
	if err != nil {
		return guest{}, false, err
	}
	var r reach
	if err := json.Unmarshal(b, &r); err != nil {
		return guest{}, false, sys.Errorf("%s: %v", reachPath(clone), err)
	}
	g = guest{r: d.fx.r, host: r.Host, known: cloneKnown(clone)}
	if r.Socket != "" {
		g.via = sshVia(d.exe(), r.Socket)
	}
	return g, true, nil
}

// Diff is driver.Driver's. The script runs as the agent over the admin's login, so the agent's shell startup files do
// not run first.
func (d *Driver) Diff(ctx context.Context, job driver.DiffJob) (driver.Diff, error) {
	sc, err := d.clonesFor(job.Slug)
	if err != nil {
		return driver.Diff{}, err
	}
	if len(sc.live) == 0 {
		return driver.Diff{}, driver.ErrNoSession
	}
	g, ok, err := d.guestOf(sc.live[0])
	if err != nil {
		return driver.Diff{}, err
	}
	if !ok {
		return driver.Diff{}, sys.RefuseNoTry("the session of " + job.Slug.String() + " cannot be read now\n" +
			"  it is starting or ending, or an earlier version of emu started it")
	}
	admin, err := d.admin()
	if err != nil {
		return driver.Diff{}, err
	}
	admin = cloneAdmin(sc.live[0], admin)
	l := d.plat.lay
	return driver.ReadDiff(ctx, func(ctx context.Context, stdout io.Writer) error {
		return g.ssh(ctx, admin, l.refreshScript(l.inGuest(wsscript.DiffScript), job.Args()...), cmdIO{stdout: stdout})
	}, statusOf)
}
