package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/slotfile"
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

// statusLines describe the proxy VM: running or not, its boot, the last failure, the bundle and its record.
func (p proxyVM) statusLines() []string {
	st, up, err := p.status()
	if err != nil {
		return []string{"proxy VM: " + err.Error()}
	}
	var out []string
	switch {
	case up && st.Ready:
		out = append(out, fmt.Sprintf("proxy VM: ready (supervisor pid %d, boot %d, proxy VM slot %d, since %s)",
			st.PID, st.Boot, st.Slot, st.Since.Local().Format(time.DateTime)))
	case up:
		out = append(out, fmt.Sprintf("proxy VM: starting (supervisor pid %d, boot %d)", st.PID, st.Boot))
	default:
		out = append(out, "proxy VM: not running (the first VM session starts it)")
	}
	switch {
	case st.Ready:
	case st.Error != "":
		out = append(out, "  it failed: "+sys.SanitizeLine(st.Error))
	case st.Ended != "":
		out = append(out, "  its last boot ended: "+st.Ended)
	}
	if !up && p.isDown() {
		out = append(out, "  stopped by emu down: running sessions have no proxy until the next emu run")
	}
	if vmDir, err := p.d.vmDir(); err == nil {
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
		sys.Say(os.Stdout, sys.StepLine, "proxy VM stopped")
	} else if err == nil {
		fmt.Println("proxy VM: not running")
	}
	return err
}

// ProxyServeCommand is the hidden `emu vm proxy serve [--idle DURATION]`, which a VM session starts detached.
type ProxyServeCommand struct{ Idle time.Duration }

func (o ProxyServeCommand) Exec(c *config.Config) error { return ServeProxyVM(c, o.Idle) }

// reapProxyVM is emu reap's part for the instance's proxy VM: a supervisor that died without clearing its state
// (killed) left its sockets and its ready state.
func (d *Driver) reapProxyVM() error {
	p := d.proxyVM()
	if !exists(p.dir()) {
		return nil // the instance never ran a proxy VM
	}
	// Held to the end, so that no supervisor starts and publishes its state while a dead one's is cleared.
	lock, free, err := slotfile.TryLock(p.runLock())
	if err != nil || !free {
		return err
	}
	defer func() { _ = lock.Close() }()
	st, err := p.readState()
	if err != nil {
		return err
	}
	if _, err := os.Stat(p.sockDir()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if err == nil {
		_ = os.RemoveAll(p.sockDir())
	}
	if !st.Ready {
		return nil
	}
	sys.Warn("clearing up after the proxy VM's supervisor (pid %d), which did not stop cleanly", st.PID)
	p.clearRun()
	return nil
}

// proxyLogLimit bounds what one read of the proxy VM's access logs returns: two logs of 8 MiB for each Squid, and what
// the Squids write between two health checks, which rotate them (compose.yaml).
const proxyLogLimit = 64 << 20

// ProxyVMLog is the proxy VM's Squid access log of kind, for emu denied and emu allowed, its sessions named by who;
// ok is false when no proxy VM is ready to be asked. It is read over the admin's ssh in the Squid containers (D-511).
// The lines are the guest's, so an emu with no proxy VM running has none to show.
func ProxyVMLog(c *config.Config, kind string, who proxy.SessionOf) (proxy.LogSource, bool) {
	pv := NewLinux(c).proxyVM()
	st, up, err := pv.status()
	if err != nil || !up || !st.Ready {
		return proxy.LogSource{}, false
	}
	g, admin, err := pv.guest()
	if err != nil {
		return proxy.LogSource{}, false
	}
	read := readSquidLogs(func(container string) string {
		return remoteCommand(append([]string{"/usr/bin/sudo", "-n", "/usr/bin/docker"},
			proxy.ReadLogArgs(container, proxy.AccessLogDir, kind)...)...)
	})
	return proxy.LogSource{Who: who, Fix: proxy.VMLogFix,
		Read: func() ([]byte, error) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			out, errOut := &sys.CapBuffer{Left: proxyLogLimit, OnOver: cancel}, &sys.CapBuffer{Left: 4 << 10, OnOver: func() {}}
			err := g.ssh(ctx, admin, read, cmdIO{stdout: out, stderr: errOut})
			switch {
			case out.Over:
				return nil, errGuestOutputCap
			case err != nil:
				// Not the ssh's exit status, which logOutput would take for grep's when it is 1: the read failed.
				return nil, errors.New(cmp.Or(sys.Sanitize(strings.TrimSpace(string(errOut.Bytes()))), err.Error()))
			}
			return withoutProbes(string(out.Bytes())), nil
		}}, true
}

// readSquidLogs is the remote command that runs grep's command for each Squid container in turn, and fails with the
// first that cannot read its log: a log without one Squid's lines would look whole.
func readSquidLogs(grep func(container string) string) string {
	var reads []string
	for _, c := range proxy.VMSquidContainers {
		reads = append(reads, "( "+emptyOnNoMatch(grep(c))+" )")
	}
	return strings.Join(reads, " && ")
}

// emptyOnNoMatch is the remote command that runs cmd, a docker exec of grep, and succeeds with no output when grep
// matched nothing: exit 1 and nothing on stderr. docker exits 1 too when the container is missing or the daemon fails,
// with the reason on stderr, which is passed on with the status.
func emptyOnNoMatch(cmd string) string {
	return `{ e=$(` + cmd + ` 2>&1 >&3 3>&-); s=$?; } 3>&1; if [ "$s" -eq 1 ] && [ -z "$e" ]; then exit 0; fi; ` +
		`[ -z "$e" ] || printf '%s\n' "$e" >&2; exit "$s"`
}

// withoutProbes is the access log lines of log but the supervisor's health probes (squidAnswers), one every 10 s
// while the proxy VM runs, which each Squid denies and logs: a CONNECT to healthProbeHost on a listener the probe uses,
// the method, URL and listener port being the 6th, 7th and 11th fields (proxy.ParseLog).
func withoutProbes(log string) []byte {
	var ports []string
	for _, p := range proxy.VMHealthPorts() {
		ports = append(ports, strconv.Itoa(p))
	}
	var b []byte
	for l := range strings.Lines(log) {
		if f := strings.Fields(l); len(f) < 11 || f[5] != "CONNECT" || f[6] != healthProbeHost || !slices.Contains(ports, f[10]) {
			b = append(b, l...)
		}
	}
	return b
}

// ProxyVMDoctor is emu doctor's and emu vm doctor's look at the instance's proxy VM, which every session of a macOS
// host leaves through (D-511, D-512): its state in one line, and a problem when its last boot failed and no supervisor
// is trying again, with the failure; a proxy VM that is not running is no problem, as the next VM session starts it.
func ProxyVMDoctor(c *config.Config) (detail, problem string) {
	pv := NewLinux(c).proxyVM()
	lines := pv.statusLines()
	st, up, err := pv.status()
	switch {
	case err != nil:
		return lines[0], err.Error()
	case !up && st.Error != "":
		return lines[0], "it failed: " + sys.SanitizeLine(st.Error) + " (log: " + pv.logFile() + ")"
	}
	return strings.TrimPrefix(lines[0], "proxy VM: "), ""
}
