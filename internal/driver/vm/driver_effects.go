package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
)

// effects are the driver's ways into the host besides its own store: the programs it runs to completion, the
// processes it keeps running (emu-vm, the tunnel, the key forwarder, the tool), the clock, the DHCP leases file, the
// neighbour table and vmnet's bridge (a macOS guest's, D-565), free space, memory size and pressure, deletion of a
// clone, whether emu runs on a terminal, the relay between that and the tool's, and the signals sent to emu. The tests replace each, so nothing in them boots
// a VM, opens a connection or waits in real time.
type effects struct {
	r         runner
	start     starter
	clk       clock
	leases    func() ([]byte, error)
	neighbour func(ctx context.Context, ip string) (string, error) // the MAC the host's ARP table holds for ip, normalised; "" for none
	bridge    func() bool                                          // whether a bridgeN interface carries vmnet's host address, which vm-pf up needs
	free      func(path string) (sys.Size, error)
	pressure  func() (memPressure, error)
	hostMem   func() (uint64, error) // the host's physical memory in bytes
	removeAll func(path string) error
	tty       func() bool
	relay     func(out io.Writer, unfiltered bool) (toolTerminal, error)
	signals   func(c chan<- os.Signal) (stop func())
}

func hostEffects() effects {
	return effects{
		r:         execRunner{},
		start:     execStarter{},
		clk:       realClock{},
		leases:    func() ([]byte, error) { return os.ReadFile(leasesFile) },
		neighbour: arpMAC,
		bridge:    vmnetBridgeUp,
		free:      volumeFree,
		pressure:  hostPressure,
		hostMem:   hostMemory,
		removeAll: os.RemoveAll,
		tty:       func() bool { return sys.IsTTY(os.Stdin) && sys.IsTTY(os.Stdout) },
		relay: func(out io.Writer, unfiltered bool) (toolTerminal, error) {
			return term.Start(os.Stdin, out, unfiltered)
		},
		signals: func(c chan<- os.Signal) func() {
			signal.Notify(c, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
			return func() { signal.Stop(c) }
		},
	}
}

// volumeFree is the free space of the volume path is on. vm_dir's default does not exist before the first golden: the
// answer is then its nearest existing parent's, where emu will make it.
func volumeFree(path string) (sys.Size, error) {
	if isDefaultVMDir(path) {
		for !exists(path) && path != filepath.Dir(path) {
			path = filepath.Dir(path)
		}
	}
	return sys.VolumeFree(path)
}

// toolTerminal is the terminal relay of a session at a terminal (term.Relay).
type toolTerminal interface {
	Stdio() (stdin, stdout, stderr *os.File)
	Started()
	Warn(text string)
	Close()
}

// memPressure is the kernel's memory pressure level, with its values (kern.memorystatus_vm_pressure_level).
type memPressure uint32

const (
	pressureNormal   memPressure = 1
	pressureWarning  memPressure = 2
	pressureCritical memPressure = 4
)

// admit reads the host's memory pressure for a VM about to start (D-601): why refuses it at the critical level. At the
// warning level, or when the reading fails, it warns and lets the VM start.
func (fx effects) admit() (why string) {
	level, err := fx.pressure()
	switch {
	case err != nil:
		sys.Warn("cannot read the host's memory pressure: %v", err)
	case level >= pressureCritical:
		return "the host's memory pressure is critical"
	case level >= pressureWarning:
		sys.Warn("the host's memory pressure is at the warning level")
	}
	return ""
}

// arpMAC is the MAC the host's neighbour table holds for ip, "" when it holds none or the entry is incomplete. The
// table is root-only on macOS 27 (an unprivileged `arp -an` lists no entry at all), so it is read through the root
// helper's `vm-pf neighbours`, which the sudoers rule grants as an exact command line.
func arpMAC(ctx context.Context, ip string) (string, error) {
	rc, out := hostPf().run(ctx, "neighbours")
	if rc != 0 {
		return "", fmt.Errorf("sudo -n %s neighbours exited %d: %s\n"+sys.TryLine("emu vm install"), helperPath, rc,
			strings.TrimSpace(out))
	}
	return arpEntryMAC(out, ip), nil
}

// arpEntryMAC reads the arp entry for ip, "? (192.168.64.7) at 2:65:6d:75:0:1 on bridge100 ifscope [bridge]",
// and returns its MAC normalised; "" for "-- no entry", "(incomplete)" or any other line.
func arpEntryMAC(out, ip string) string {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && f[1] == "("+ip+")" && f[2] == "at" {
			return normMAC(f[3])
		}
	}
	return ""
}

// vmnetHost is the host's address on vmnet's default shared subnet, as vm-pf looks its bridge up.
var vmnetHost = net.IPv4(192, 168, 64, 1)

// vmnetBridgeUp reports whether a bridgeN interface carries vmnetHost: vmnet creates it some time after the first NAT
// VM has started, not with emu-vm's start line.
func vmnetBridgeUp() bool {
	ifs, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, i := range ifs {
		if !strings.HasPrefix(i.Name, "bridge") {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(vmnetHost) {
				return true
			}
		}
	}
	return false
}

// procSpec is a process to start and leave running. ctx places its spans in the trace (the spawn, then its lifetime,
// proc.exit, which can outlast the step that started it); it does not end the process.
type procSpec struct {
	ctx     context.Context
	name    string
	args    []string
	env     []string   // the child's whole environment; nil inherits emu's, an ssh's as sshEnv has it
	io      cmdIO      // as runner takes it: nil stdout or stderr is emu's stderr, nil stdin is empty
	extra   []*os.File // the child's descriptors 3 on
	setpgid bool       // its own process group, so a terminal's ^C to emu's group does not reach it
	leader  bool       // a session of its own on the terminal its stdin is (term.Leader)
}

// proc is a started process.
type proc interface {
	signal(os.Signal) error
	done() <-chan struct{}
	status() int // the exit status once done is closed (128+signal when killed)
}

// starter starts processes that outlive the call: emu-vm run, the ssh tunnel, the key forwarder and the tool's ssh.
type starter interface {
	start(procSpec) (proc, error)
}

type execStarter struct{}

func (execStarter) start(s procSpec) (proc, error) {
	cmd := exec.Command(s.name, s.args...)
	cmd.Env = s.env
	if s.env == nil && s.name == sshPath {
		cmd.Env = sshEnv()
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.io.stdin, s.io.stdout, s.io.stderr
	if cmd.Stdout == nil {
		cmd.Stdout = sys.Stderr()
	}
	if cmd.Stderr == nil {
		cmd.Stderr = sys.Stderr()
	}
	cmd.ExtraFiles = s.extra
	if s.setpgid {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if s.leader {
		cmd.SysProcAttr = term.Leader()
	}
	ctx := s.ctx
	spawn := sys.CmdSpan(ctx, cmd)
	err := cmd.Start()
	spawn.End(err) // the spawn only; the process's lifetime is the proc.exit span below
	if err != nil {
		return nil, err
	}
	_, life := sys.StartSpan(ctx, "proc.exit", sys.WithKind(sys.KindChild))
	p := &execProc{cmd: cmd, ch: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		p.rc = sys.StatusOf(err)
		life.EndCmd(cmd, err)
		close(p.ch)
	}()
	return p, nil
}

type execProc struct {
	cmd *exec.Cmd
	ch  chan struct{}
	rc  int
}

func (p *execProc) signal(s os.Signal) error { return p.cmd.Process.Signal(s) }
func (p *execProc) done() <-chan struct{}    { return p.ch }
func (p *execProc) status() int              { return p.rc }

// exited reports whether p has exited.
func exited(p proc) bool {
	select {
	case <-p.done():
		return true
	default:
		return false
	}
}

// clock is the time the driver waits on: polls, the session deadline and stop grace periods.
type clock interface {
	now() time.Time
	// wallAt is the time of day at which now will read t, as far as the host has slept until now (driver.WallAt).
	wallAt(t time.Time) time.Time
	// clocks are the time of day and the monotonic clock, from any start, which stands still while the host sleeps.
	clocks() (wall time.Time, awake time.Duration)
	after(d time.Duration) <-chan time.Time
}

type realClock struct{}

// started is where clocks counts the monotonic clock from.
var started = time.Now()

func (realClock) now() time.Time                         { return time.Now() }
func (realClock) wallAt(t time.Time) time.Time           { return driver.WallAt(t) }
func (realClock) after(d time.Duration) <-chan time.Time { return time.After(d) }

// clocks drops the time's monotonic reading, which Sub would use in place of the time of day.
func (realClock) clocks() (time.Time, time.Duration) {
	now := time.Now()
	return now.Round(0), now.Sub(started)
}

// statusOf is the exit status of a program runner ran: its own status, 128+signal when killed, 127 when it did not
// start.
func statusOf(err error) int {
	var ec interface{ ExitCode() int }
	if errors.As(err, &ec) && ec.ExitCode() >= 0 {
		return ec.ExitCode()
	}
	return sys.StatusOf(err)
}
