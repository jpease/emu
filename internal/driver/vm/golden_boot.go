package vm

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// leasesFile is where vmnet's bootpd records the addresses it hands out; it is world-readable.
const leasesFile = "/var/db/dhcpd_leases"

// vmLimitText is in Virtualization.framework's refusal of a VM beyond the host's limit (VZErrorDomain Code=6).
const vmLimitText = "maximum supported number of active virtual machines"

// vmProc is one `emu-vm run`. emu-vm stops its guest when emu exits (parent-death stop), so no VM outlives the
// command that booted it.
type vmProc struct {
	p       proc
	clk     clock
	started chan struct{} // closed once emu-vm has printed its start line: the VM runs
	spanEnd chan struct{} // closed once the vm.start span has ended; nil when no trace is written
	stderr  *tailWriter
}

// startVM boots bundle with emu-vm at exe in its own process group. The slot's descriptor becomes the child's fd 3
// and is passed as --slot-fd. extra are further run flags (--gui, --share, --deadline, --min-free).
func startVM(ctx context.Context, fx effects, exe, bundle string, size vmSize, s slot, extra ...string) (*vmProc, error) {
	return startVMInput(ctx, fx, exe, bundle, size, s, nil, extra...)
}

// startVMInput is startVM with stdin as emu-vm's standard input: the password of --provision.
func startVMInput(ctx context.Context, fx effects, exe, bundle string, size vmSize, s slot, stdin io.Reader, extra ...string) (*vmProc, error) {
	ctx, span := sys.StartSpan(ctx, "vm.start")
	spawn := sys.Elapsed()
	args := append([]string{"run", bundle, "--cpus", strconv.Itoa(size.cpus),
		"--mem-gb", strconv.FormatUint(size.memGB, 10), "--slot-fd", "3"}, extra...)
	v := &vmProc{clk: fx.clk, started: make(chan struct{}), stderr: &tailWriter{w: sys.Stderr()}}
	line := &startLine{ch: v.started}
	p, err := fx.start.start(procSpec{ctx: ctx, name: exe, args: args, io: cmdIO{stdin: stdin, stdout: line, stderr: v.stderr},
		extra: []*os.File{s.file}, setpgid: true})
	if err != nil {
		span.End(err)
		return nil, err
	}
	v.p = p
	if span != nil {
		v.spanEnd = make(chan struct{})
		go v.endStartSpan(ctx, span, line, spawn)
	}
	return v, nil
}

// endStartSpan ends the vm.start span, which runs from the spawn to emu-vm's start line, and places the stages the
// line reports inside it. It ends too when emu-vm exits first or ctx is done.
func (v *vmProc) endStartSpan(ctx context.Context, span *sys.Span, line *startLine, spawn time.Duration) {
	defer close(v.spanEnd)
	select {
	case <-v.started:
	case <-v.p.done():
	case <-ctx.Done():
	}
	select {
	case <-v.started:
		if st, at := line.reported(); st != nil {
			recordUntil(ctx, st, spawn, at)
		}
		span.End(nil)
	default:
		span.End(errors.New("emu-vm did not report a start"))
	}
}

func (v *vmProc) exited() bool { return exited(v.p) }
func (v *vmProc) rc() int      { return v.p.status() }

// waitStarted waits for emu-vm's start line. A VM refused because the host's limit of two is reached while emu held
// a free slot is one emu does not manage (design 4.5): that is said, not retried.
func (v *vmProc) waitStarted(ctx context.Context) (err error) {
	_, span := sys.StartSpan(ctx, "vm.wait-started", sys.WithKind(sys.KindQueue))
	defer func() { span.End(err) }()
	select {
	case <-v.started:
		if v.spanEnd != nil {
			<-v.spanEnd // so the vm.start span ends inside boot, whatever the goroutine's scheduling
		}
		return nil
	case <-v.p.done():
		if strings.Contains(v.stderr.String(), vmLimitText) {
			return sys.Errorf("a macOS VM that emu does not manage holds the host's limit of two (emu's slots were free); stop it and run again")
		}
		return fmt.Errorf("emu-vm exited (status %d) before the VM ran", v.rc())
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waitExit waits up to limit for emu-vm to exit and returns its status; ok is false on timeout.
func (v *vmProc) waitExit(ctx context.Context, limit time.Duration) (rc int, ok bool) {
	select {
	case <-v.p.done():
		return v.rc(), true
	case <-v.clk.after(limit):
	case <-ctx.Done():
	}
	if v.exited() { // it exited as the wait ended
		return v.rc(), true
	}
	return 0, false
}

// forceStop ends the VM without the guest's cooperation: emu-vm takes a second SIGTERM as "force the stop now" and
// then exits 5. For clones about to be deleted, or after a failure. It returns emu-vm's exit status once it has
// exited.
func (v *vmProc) forceStop() int {
	v.stderr.stopping()
	defer v.stderr.flush()
	for i := 0; i < 2 && !v.exited(); i++ {
		_ = v.p.signal(syscall.SIGTERM)
		select {
		case <-v.p.done():
		case <-v.clk.after(time.Second):
		}
	}
	if rc, ok := v.waitExit(context.Background(), time.Minute); ok {
		return rc
	}
	_ = v.p.signal(syscall.SIGKILL)
	<-v.p.done()
	return v.rc()
}

// startLine watches emu-vm's stdout for the JSON line it prints once the VM runs, and closes ch at it. While
// tracing it also keeps the stage durations the line reports and the trace time it arrived.
type startLine struct {
	mu     sync.Mutex
	buf    []byte
	ch     chan struct{}
	seen   bool
	stages []stage
	at     time.Duration
}

// reported is the stage durations of the start line and the trace time emu read it at; nil stages when it had none.
func (w *startLine) reported() ([]stage, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stages, w.at
}

func (w *startLine) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen {
		return len(b), nil
	}
	w.buf = append(w.buf, b...)
	for {
		line, rest, ok := bytes.Cut(w.buf, []byte("\n"))
		if !ok {
			break
		}
		w.buf = rest
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			w.seen, w.buf = true, nil
			if sys.Tracing() {
				w.at = sys.Elapsed()
				w.stages, _ = parseStartStages(line)
			}
			close(w.ch)
			break
		}
	}
	if len(w.buf) > 4096 {
		w.buf = w.buf[len(w.buf)-4096:]
	}
	return len(b), nil
}

// tailWriter passes what it reads to w and keeps the last 4 KiB to read the reason of a failure from. Once emu stops
// the VM itself it passes whole lines, without those emu-vm logs about emu's own two signals.
type tailWriter struct {
	mu    sync.Mutex
	w     io.Writer
	tail  []byte
	quiet bool   // emu is stopping the VM
	line  []byte // the line not yet ended, while quiet
}

func (t *tailWriter) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.tail = append(t.tail, b...)
	if len(t.tail) > 4096 {
		t.tail = t.tail[len(t.tail)-4096:]
	}
	if !t.quiet {
		return t.w.Write(b)
	}
	t.line = append(t.line, b...)
	for {
		i := bytes.IndexByte(t.line, '\n')
		if i < 0 {
			return len(b), nil
		}
		if !ownStopLine(t.line[:i]) {
			if _, err := t.w.Write(t.line[:i+1]); err != nil {
				return len(b), err
			}
		}
		t.line = t.line[i+1:]
	}
}

// ownStopLine reports whether line is emu-vm saying that one of forceStop's signals arrived: no news to the owner.
func ownStopLine(line []byte) bool {
	return bytes.HasPrefix(line, []byte("emu-vm: SIGTERM: asking the guest to shut down ")) ||
		string(line) == "emu-vm: SIGTERM again: stopping the VM"
}

// stopping starts the quiet phase.
func (t *tailWriter) stopping() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.quiet = true
}

// flush passes on a last line that had no newline.
func (t *tailWriter) flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.line) > 0 {
		_, _ = t.w.Write(t.line)
		t.line = nil
	}
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.tail)
}

// lease is one entry of the leases file.
type lease struct {
	ip     string
	mac    string // normalised by normMAC
	expiry int64
}

// parseLeases reads bootpd's leases file: brace-delimited entries of key=value lines.
func parseLeases(text string) []lease {
	var out []lease
	var cur lease
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		k, v, _ := strings.Cut(line, "=")
		switch {
		case line == "{":
			cur = lease{}
		case line == "}":
			if cur.ip != "" && cur.mac != "" {
				out = append(out, cur)
			}
		case k == "ip_address" && net.ParseIP(v).To4() != nil:
			cur.ip = v
		case k == "hw_address":
			_, mac, _ := strings.Cut(v, ",") // "1,2:65:6d:75:0:1": hardware type 1, octets without leading zeros
			cur.mac = normMAC(mac)
		case k == "lease":
			cur.expiry, _ = strconv.ParseInt(strings.TrimPrefix(v, "0x"), 16, 64)
		}
	}
	return out
}

// normMAC writes a MAC as six two-digit lower-case octets; "" when it is not one.
func normMAC(s string) string {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 6 {
		return ""
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return ""
		}
		parts[i] = fmt.Sprintf("%02x", n)
	}
	return strings.Join(parts, ":")
}

// leasesFor is the addresses of mac's leases, newest first. The leases file records each client's self-declared
// hardware address, so an entry is only a candidate: waitSSH accepts one whose neighbour entry is mac.
func leasesFor(leases []lease, mac string) []string {
	mac = normMAC(mac)
	var mine []lease
	for _, l := range leases {
		if l.mac == mac {
			mine = append(mine, l)
		}
	}
	slices.SortStableFunc(mine, func(a, b lease) int { return cmp.Compare(b.expiry, a.expiry) })
	ips := make([]string, len(mine))
	for i, l := range mine {
		ips[i] = l.ip
	}
	return ips
}

// bundleMAC is the MAC emu-vm wrote into a bundle (MACAddress.txt).
func bundleMAC(bundle string) (string, error) {
	b, err := os.ReadFile(bundle + "/MACAddress.txt")
	if err != nil {
		return "", err
	}
	m := normMAC(string(b))
	if m == "" {
		return "", fmt.Errorf("%s/MACAddress.txt: not a MAC: %q", bundle, b)
	}
	return m, nil
}

// setBundleMAC gives a stopped bundle the MAC emu-vm run boots it with. A clone recovered on another slot than the
// one it was made on takes that slot's MAC, so two running VMs never share one.
func setBundleMAC(bundle, mac string) error {
	return os.WriteFile(bundle+"/MACAddress.txt", []byte(mac+"\n"), 0o600)
}

// waitBridge waits up to limit for vmnet's bridge, which vm-pf up needs and which vmnet creates some time after the
// VM has started. It fails at once when the VM exits.
func waitBridge(ctx context.Context, fx effects, p *vmProc, limit time.Duration) (err error) {
	_, poll := sys.StartPoll(ctx, "bridge.wait")
	defer func() { poll.End(err) }()
	deadline := fx.clk.now().Add(limit)
	for {
		poll.Probe()
		up := fx.bridge()
		poll.Probed(up)
		if up {
			return nil
		}
		if p.exited() {
			return fmt.Errorf("emu-vm exited (status %d) before vmnet's bridge came up", p.rc())
		}
		if fx.clk.now().After(deadline) {
			return fmt.Errorf("no bridge carries %s/24 %s after the VM started; vm-pf up needs it", vmnetHost, limit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-fx.clk.after(250 * time.Millisecond):
		}
	}
}

// waitSSH waits up to limit for the guest with mac to get a lease and accept l over ssh with the pinned host key,
// and returns it. It fails at once when the VM exits. It is the wait of a boot whose guest has no filter daemon to
// wait for: `golden create`'s first boot and provisioning's boot of a base clone, which loads the filter itself in
// its guest-pf step. Every boot of a golden clone uses waitBooted.
func waitSSH(ctx context.Context, fx effects, p *vmProc, mac, known string, l login, limit time.Duration) (guest, error) {
	g, _, err := waitGuest(ctx, fx, p, endpoint{mac: mac}, known, l, limit, "true")
	return g, err
}

// pfLoadTimeout bounds waitBooted's wait for the guest's filter after ssh first answered. The daemon runs at launchd's
// start, but a real guest had not recorded the filter some 20 s after its boot began, while ssh already answered
// (13.6 s from a cold boot in the spike). The daemon competes with the boot's own work, which takes the agent's
// desktop login up to desktopWait (60 s) to start. The limit is twice that: a slow but healthy guest is not refused,
// and a guest whose daemon failed costs two minutes, not the bootTimeout.
const pfLoadTimeout = 2 * desktopWait * time.Second

// pfPollEvery is the pause between waitBooted's probes of the filter record.
const pfPollEvery = time.Second

// waitBooted is waitSSH, up to bootTimeout, for every boot of a golden clone, whose guest loads its own filter at every boot: on macOS the
// LaunchDaemon that loads the guest's pf filter (provision.sh guest-pf-load), on Linux the unit that loads its
// nftables table before the network (D-392). at is where the guest is reached. It returns once the filter is loaded at
// this boot, or fails; lay's filterProbe reads it.
//
// The daemon finishes after sshd already answers. The filter keeps state only for a connection whose first packet it
// saw, so a long-lived ssh opened before it loads (the session's tunnel, a shared connection, doctor's checks) loses
// its inbound packets when it does and hangs, and the self-check run before it would fail a healthy guest. So nothing
// but the short probes here may touch the guest before the filter is loaded. The first probe is the one that proved
// ssh, which prints the filter's state instead of nothing (no extra round trip when it is loaded already); while it
// is not, each further probe is a connection of its own, so one cut by the load only times out and is tried again.
//
// A golden without the filter (older than it) can never load it: refuseWithout makes that a refusal at once, and
// otherwise the boot goes on without a wait, for a clone emu only exports from. The self-check still reads the record
// and stays the check that fails closed. A Linux guest's sshd does not start before its filter, so its first probe
// normally says loaded.
func waitBooted(ctx context.Context, fx effects, p *vmProc, lay *layout, at endpoint, known string, l login, refuseWithout bool) (_ guest, err error) {
	g, state, err := waitGuest(ctx, fx, p, at, known, l, bootTimeout, lay.filterProbe())
	if err != nil {
		return guest{}, err
	}
	return g, waitFilter(ctx, fx, p, lay, g, l, strings.TrimSpace(state), refuseWithout)
}

// filterAbsentWhy and filterLateWhy are waitFilter's refusals for a golden without the filter and for a filter that did
// not load within pfLoadTimeout, with the command that fixes each.
func (l *layout) filterAbsentWhy() (string, string) {
	if l.linux {
		return "the guest's nftables filter is not in this golden (no " + linuxFilterUnit + "), so the guest may reach the network or another guest", "emu vm golden linux"
	}
	return "the guest's pf filter is not in this golden (no /etc/emu/guest-pf.conf or LaunchDaemon dev.emu.guest-pf), so another guest on the bridge may connect; the golden predates it",
		"emu vm golden provision"
}

func (l *layout) filterLateWhy() (string, string) {
	if l.linux {
		return fmt.Sprintf("the guest's nftables filter did not load within %s of its ssh first answering: its unit %s, which loads it at every boot, is not active; no session starts without it", pfLoadTimeout, linuxFilterUnit),
			"emu vm golden linux"
	}
	return fmt.Sprintf("the guest's pf filter did not load within %s of its ssh first answering: its LaunchDaemon dev.emu.guest-pf, which loads it at every boot, has not recorded it; no session starts without it\n  if this persists, emu vm golden provision makes a new golden", pfLoadTimeout),
		"emu vm doctor"
}

// waitFilter is waitBooted's wait, from state, what the first probe printed.
func waitFilter(ctx context.Context, fx effects, p *vmProc, lay *layout, g guest, l login, state string, refuseWithout bool) (err error) {
	ctx, poll := sys.StartPoll(ctx, "guest-pf.wait")
	defer func() { poll.End(err) }()
	deadline := fx.clk.now().Add(pfLoadTimeout)
	var last string
	for {
		switch state {
		case filterLoaded:
			return nil
		case filterAbsent:
			if !refuseWithout {
				return nil
			}
			return sys.Refuse(lay.filterAbsentWhy())
		}
		if p.exited() {
			return fmt.Errorf("emu-vm exited (status %d) before the guest's filter loaded", p.rc())
		}
		if fx.clk.now().After(deadline) {
			msg, fix := lay.filterLateWhy()
			if last = strings.TrimSpace(last); last != "" {
				msg += " (" + last + ")"
			}
			return sys.Errorf("%s\n%s", msg, sys.TryLine(fix))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-fx.clk.after(pfPollEvery):
		}
		poll.Probe()
		out, ok, why := sshProbe(ctx, g, l, lay.filterProbe())
		state, last = "", why
		if ok {
			state = strings.TrimSpace(out)
		}
		poll.Probed(state == filterLoaded)
	}
}

// waitGuest is waitSSH with the probe command it runs as l: ssh has answered when the command exits 0, and the
// stdout of that run is returned beside the guest. A Linux guest is reached through its own VM's socket, which no other
// VM answers on (D-565). For a macOS guest, every clone of a golden has the same host key and authorized keys, and a
// lease names the hardware address its client declared, so neither says which VM answers. An address is accepted only
// once the host's neighbour (ARP) table maps it to at.mac, the NIC emu-vm gave this VM: a guest without root cannot
// answer ARP with another NIC's MAC. The check follows the probe because the host has a neighbour entry only for an
// address it has just talked to; the probe pushes nothing, and the key it signs with is one every clone already
// accepts. An address that fails the check is skipped and the next lease, or the next poll, is tried.
func waitGuest(ctx context.Context, fx effects, p *vmProc, at endpoint, known string, l login, limit time.Duration, probe string) (_ guest, out string, err error) {
	ctx, poll := sys.StartPoll(ctx, "ssh.wait")
	defer func() { poll.End(err) }()
	deadline := fx.clk.now().Add(limit)
	every := 2 * time.Second
	if at.via != "" {
		every = 250 * time.Millisecond // emu-vm's own tries take most of a second while sshd does not listen yet
	}
	var last string
	for {
		if p.exited() {
			return guest{}, "", fmt.Errorf("emu-vm exited (status %d) before the guest answered ssh", p.rc())
		}
		poll.Probe()
		if g, out, ok := probeSSH(ctx, fx, at, known, l, probe, &last); ok {
			poll.Probed(true)
			return g, out, nil
		}
		poll.Probed(false)
		if fx.clk.now().After(deadline) {
			return guest{}, "", fmt.Errorf("no ssh to %s@%s within %s: %s", l.user, at, limit, strings.TrimSpace(last))
		}
		select {
		case <-ctx.Done():
			return guest{}, "", ctx.Err()
		case <-fx.clk.after(every):
		}
	}
}

// probeSSH is one probe of waitGuest: a Linux guest's through its VM's socket, and for a macOS guest each address the
// leases file holds for its MAC that answers probe over ssh, accepted when the host's neighbour table maps it to that
// MAC. out is what the probe printed, and last why the latest candidate was not accepted.
func probeSSH(ctx context.Context, fx effects, at endpoint, known string, l login, probe string, last *string) (_ guest, out string, _ bool) {
	if at.via != "" {
		g := guest{r: fx.r, host: at.name, via: at.via, known: known}
		out, ok, why := sshProbe(ctx, g, l, probe)
		*last = why
		return g, out, ok
	}
	mac := normMAC(at.mac)
	text, err := fx.leases()
	if err != nil {
		return guest{}, "", false
	}
	for _, ip := range leasesFor(parseLeases(string(text)), mac) {
		g := guest{r: fx.r, host: ip, known: known}
		out, ok, why := sshProbe(ctx, g, l, probe)
		*last = why
		if !ok {
			continue
		}
		nic, err := fx.neighbour(ctx, ip)
		if err == nil && nic == mac {
			return g, out, true
		}
		switch {
		case err != nil:
			*last = fmt.Sprintf("%s answers ssh, but its neighbour entry is unreadable: %v", ip, err)
		case nic == "":
			*last = fmt.Sprintf("%s answers ssh, but the host has no neighbour entry for it", ip)
		default:
			*last = fmt.Sprintf("%s answers ssh from NIC %s, not this VM's %s; skipped", ip, nic, mac)
		}
	}
	return guest{}, "", false
}

// Limits on what one probe keeps: its stderr for the timeout message, some of which the guest's sshd writes (a
// pre-auth banner), and its stdout, a state word. The guest controls both.
const (
	sshProbeStderrLimit = 4096
	sshProbeStdoutLimit = 256
)

// sshProbeTimeout bounds one probe. The guest's pf filter drops the packets of a connection opened before it loaded, so
// such a probe would otherwise hang until ssh's own keepalives give up (a minute); the next probe is a new connection.
// A booting guest answers well within it.
const sshProbeTimeout = 20 * time.Second

// sshProbe runs remote as l on g and reports whether it succeeded, with what it printed; why is the stderr that
// explains a failure, kept up to sshProbeStderrLimit. A probe that writes more than a limit is stopped and says so.
func sshProbe(ctx context.Context, g guest, l login, remote string) (out string, ok bool, why string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stderr := &sys.CapBuffer{Left: sshProbeStderrLimit, OnOver: cancel}
	stdout := &sys.CapBuffer{Left: sshProbeStdoutLimit, OnOver: cancel}
	tctx, stop := context.WithTimeout(ctx, sshProbeTimeout)
	defer stop()
	err := g.ssh(tctx, l, remote, cmdIO{stdout: stdout, stderr: stderr})
	switch {
	case stderr.Over:
		return "", false, fmt.Sprintf("%s answers ssh with more than %d bytes of errors; stopped", g.host, sshProbeStderrLimit)
	case stdout.Over:
		return "", false, fmt.Sprintf("%s answers ssh with more than %d bytes of output; stopped", g.host, sshProbeStdoutLimit)
	case err != nil && ctx.Err() == nil && tctx.Err() != nil:
		return "", false, fmt.Sprintf("%s did not answer within %s", g.host, sshProbeTimeout)
	}
	return string(stdout.Bytes()), err == nil, string(stderr.Bytes())
}

// shutdown stops the guest the clean way, which a guest with nobody logged in to its desktop needs: `sudo shutdown
// -h now` as the admin, then emu-vm's exit with status 0. The ssh call itself may fail as the connection drops.
func shutdown(ctx context.Context, g guest, admin login, p *vmProc) error {
	_ = g.ssh(ctx, admin, remoteCommand("sudo", "-n", "/sbin/shutdown", "-h", "now"), cmdIO{stdout: io.Discard, stderr: io.Discard})
	rc, ok := p.waitExit(ctx, 3*time.Minute)
	if !ok {
		p.forceStop()
		return fmt.Errorf("the guest did not shut down within 3 minutes; the stop was forced")
	}
	if rc != 0 {
		return fmt.Errorf("emu-vm exited with status %d, not 0: the guest did not shut down cleanly", rc)
	}
	return nil
}
