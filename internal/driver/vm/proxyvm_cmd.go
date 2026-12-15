package vm

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// ProxyStatusCommand is `emu vm proxy status`: the instance's proxy VM as its supervisor publishes it.
type ProxyStatusCommand struct{}

func (ProxyStatusCommand) Exec(c *config.Config) error {
	for _, l := range NewLinux(c).proxyVM().statusLines() {
		fmt.Println(l)
	}
	return nil
}

// statusLines describe the proxy VM: running or not, its address and boot, the last failure, the bundle and its
// record.
func (p proxyVM) statusLines() []string {
	st, up, err := p.status()
	if err != nil {
		return []string{"proxy VM: " + err.Error()}
	}
	var out []string
	switch {
	case up && st.Ready:
		out = append(out, fmt.Sprintf("proxy VM: ready at %s (supervisor pid %d, boot %d, proxy VM slot %d, since %s)",
			st.Host, st.PID, st.Boot, st.Slot, st.Since.Local().Format(time.DateTime)))
	case up:
		out = append(out, fmt.Sprintf("proxy VM: starting (supervisor pid %d, boot %d)", st.PID, st.Boot))
	default:
		out = append(out, "proxy VM: not running (the first Linux VM session starts it)")
	}
	switch {
	case st.Ready:
	case st.Error != "":
		out = append(out, "  it failed: "+sys.SanitizeLine(st.Error))
	case st.Ended != "":
		out = append(out, "  its last boot ended: "+st.Ended)
	}
	if st.Down && !up {
		out = append(out, "  emu down stopped it: running sessions have no proxy until the next emu run starts it")
	}
	if vmDir, err := p.d.vmDir(); err == nil && vmDir != "" {
		b := p.bundle(vmDir)
		rec, err := readProxyRecord(b)
		switch {
		case !exists(b):
			out = append(out, "  bundle: none yet ("+b+")")
		case err != nil:
			out = append(out, "  bundle: "+b+" ("+err.Error()+")")
		default:
			var roles []string
			for _, im := range rec.Images {
				roles = append(roles, im.Role+" "+shortID(im.Host))
			}
			out = append(out, fmt.Sprintf("  bundle: %s, from %s, images %s", b, rec.Golden, strings.Join(roles, ", ")))
		}
	}
	out = append(out, "  log: "+p.logFile())
	return out
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// ProxyStopCommand is `emu vm proxy stop`: the instance's proxy VM is shut down and its supervisor exits. A session
// that runs starts it again (D-464).
type ProxyStopCommand struct{}

func (ProxyStopCommand) Exec(c *config.Config) error {
	ran, err := StopProxyVM(c, false)
	if err == nil && ran {
		fmt.Println("proxy VM stopped")
	} else if err == nil {
		fmt.Println("proxy VM: not running")
	}
	return err
}

// ProxyServeCommand is the hidden `emu vm proxy serve [--idle DURATION]`, which a Linux VM session starts detached.
type ProxyServeCommand struct{ Idle time.Duration }

func (o ProxyServeCommand) Exec(c *config.Config) error { return ServeProxyVM(c, o.Idle) }

// reapProxyVM is emu reap's part for the instance's proxy VM: a supervisor that died without clearing its state
// (killed) left its sockets and, while other VMs keep vm-pf's rules loaded, the proxy VM's own rules for an address
// its stopped VM no longer answers on; vm-pf proxy finds that and drops them.
func (d *Driver) reapProxyVM(ctx context.Context) error {
	p := d.proxyVM()
	st, up, err := p.status()
	if err != nil || up {
		return err
	}
	if _, err := os.Stat(p.sockDir()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if err == nil {
		_ = os.RemoveAll(p.sockDir())
	}
	if st.Host == "" {
		return nil
	}
	sys.Info("the proxy VM's supervisor (pid %d) ended without stopping cleanly; clearing what it left", st.PID)
	p.clearRun()
	if exists(d.pfHelper) && d.pfMayBeLoaded() {
		if err := d.pfc().proxy(ctx); err != nil {
			return err
		}
	}
	return nil
}

// ProxyVMDoctor is emu doctor's and emu vm doctor's look at the instance's proxy VM: whether it applies (linux_route =
// "vm"), its state in one line, and a problem when its last boot failed and no supervisor is trying again, with the
// failure; a proxy VM that is not running is no problem, as the next Linux VM session starts it.
func ProxyVMDoctor(c *config.Config) (applies bool, detail, problem string) {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return true, "", err.Error()
	}
	if !p.LinuxVMRoute {
		return false, "", ""
	}
	pv := NewLinux(c).proxyVM()
	lines := pv.statusLines()
	st, up, err := pv.status()
	switch {
	case err != nil:
		return true, lines[0], err.Error()
	case !up && st.Error != "":
		return true, lines[0], "it failed: " + sys.SanitizeLine(st.Error) + " (log: " + pv.logFile() + ")"
	}
	return true, strings.TrimPrefix(lines[0], "proxy VM: "), ""
}
