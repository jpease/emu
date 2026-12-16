package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// proxyBoot is one boot of the proxy VM, as far as it got: what stop undoes.
type proxyBoot struct {
	p      proxyVM
	slot   slot
	held   bool
	vm     *vmProc
	pfUp   bool
	g      guest
	admin  login
	dns    *dnsServer
	egress *egressServer
	relay  proc
	bundle string
}

// boot boots the proxy VM (boot n of this supervisor) and makes it ready: the bundle made or checked (prepare), the
// VM started in a proxy VM slot with the vm-pf rules (start), the admin's ssh with a fresh identity and host key
// (identify), and its services: the service images, the guest's setup (proxyvm_guest.go) and the relay with the host's
// DNS answers and egress forward (serveIn). The returned boot is never nil: stop undoes what it got to.
func (p proxyVM) boot(ctx context.Context, n int) (*proxyBoot, error) {
	b := &proxyBoot{p: p}
	pb, err := p.prepare(ctx, b)
	if err == nil {
		err = b.start(ctx)
	}
	if err == nil {
		err = b.identify(ctx, pb)
	}
	if err == nil {
		err = b.serveIn(ctx, pb)
	}
	if err != nil {
		return b, err
	}
	sys.Info("proxy VM boot %d: %s at %s, slot %d", n, filepath.Base(b.bundle), b.g.host, b.slot.n)
	return b, nil
}

// preparedBundle is what prepare found: the golden, the service images (wantProxyImages), the bundle's record and
// whether the bundle was made afresh.
type preparedBundle struct {
	golden string
	want   proxyImages
	rec    proxyRecord
	fresh  bool
}

// noGolden refuses, naming emu vm golden linux, when vmDir holds neither a Linux golden nor a build bundle for the
// proxy VM to clone (base).
func (p proxyVM) noGolden(vmDir string) error {
	var b string
	if vmDir != "" {
		var err error
		if b, err = p.base(vmDir); err != nil {
			return err
		}
	}
	if b == "" {
		return sys.Refuse("the proxy VM, which both VM routes' sessions leave through, is a clone of the Linux golden, and there is none: "+p.d.notSetUp(vmDir), p.d.plat.setUp)
	}
	return nil
}

// base is the bundle the proxy VM clones: the newest Linux golden, else the newest build bundle, which holds the same
// disk without the session images (D-512: a checkout's emu build base runs before any golden can hold its images, and
// the proxy VM needs only the disk and its service images); "" for neither.
func (p proxyVM) base(vmDir string) (string, error) {
	m := images{dir: vmDir}
	g, err := newestLinuxGolden(m)
	if err != nil || g != "" {
		return m.golden(g), err
	}
	return newestBuildBundle(m)
}

// prepare checks the route is set up and makes or keeps the bundle (proxyBundle) for the newest golden and the service
// images.
func (p proxyVM) prepare(ctx context.Context, b *proxyBoot) (pb preparedBundle, err error) {
	d := p.d
	vmDir, err := d.vmDir()
	if err != nil {
		return pb, err
	}
	if err := p.noGolden(vmDir); err != nil {
		return pb, err
	}
	if pb.golden, err = p.base(vmDir); err != nil {
		return pb, err
	}
	if pb.want, err = wantProxyImages(ctx, d.c, imageStore(d.c)); err != nil {
		return pb, err
	}
	b.bundle = p.bundle(vmDir)
	pb.rec, pb.fresh, err = p.proxyBundle(ctx, pb.golden, b.bundle, pb.want)
	return pb, err
}

// start takes a proxy VM slot, boots the bundle with its MAC, waits for vmnet's bridge and loads the vm-pf rules. The
// slot is taken outside the Linux VMs' memory cap (D-464): the sessions that need this proxy VM reserved its memory when
// they started (memCap), so a session that starts meanwhile never keeps it from booting, or booting again. The slot's
// holder line still records its GiB, which every later start counts.
func (b *proxyBoot) start(ctx context.Context) (err error) {
	d := b.p.d
	size := vmSize{cpus: proxyVMCPUs, memGB: proxyVMMemGB}
	purpose := fmt.Sprintf("proxy VM of %s, %d GiB", instanceLabel(), size.memGB)
	if b.slot, err = proxySlots.sessionSlot(ctx, d.fx.clk, d.c.HostStateDir, purpose, false, nil); err != nil {
		return err
	}
	b.held = true
	if err := setBundleMAC(b.bundle, b.slot.pool.mac(b.slot.n)); err != nil {
		return err
	}
	deadline := d.fx.clk.now().Add(proxyVMLife)
	if b.vm, err = startVM(ctx, d.fx, d.exe(), b.bundle, size, b.slot, append(floorArgs(), "--deadline", strconv.FormatInt(deadline.Unix(), 10),
		"--console", filepath.Join(b.bundle, linuxConsole))...); err != nil {
		return err
	}
	if err := b.vm.waitStarted(ctx); err != nil {
		return err
	}
	if err := waitBridge(ctx, d.fx, b.vm, bridgeTimeout); err != nil {
		return err
	}
	b.pfUp = true
	return d.pfc().up(ctx)
}

// identify waits for the guest as its admin, with the bundle's own pin once it has booted before (the guest keeps the
// host key its last identity made, D-405) or the golden's for a fresh bundle, then gives it this boot's identity and
// pins the host key it makes. A bundle whose pin the guest no longer matches is made again at the next boot: its record
// goes, and the failure is the boot's.
func (b *proxyBoot) identify(ctx context.Context, pb preparedBundle) (err error) {
	d := b.p.d
	known := cloneKnown(b.bundle)
	if pb.fresh || !exists(known) {
		known = d.goldenKnown(pb.golden)
	}
	if b.admin, err = d.admin(); err != nil {
		return err
	}
	g, err := waitBooted(ctx, d.fx, b.vm, &linuxLayout, b.slot.pool.mac(b.slot.n), known, b.admin, true)
	if err != nil {
		if !pb.fresh && strings.Contains(err.Error(), "Host key verification failed") {
			_ = os.Remove(proxyRecordPath(b.bundle))
			return fmt.Errorf("%w (the proxy VM's host key no longer matches its pin; the next boot makes it again)", err)
		}
		return err
	}
	token, err := newSessionToken()
	if err != nil {
		return err
	}
	b.g, err = giveSessionID(ctx, d.fx, g, b.admin, b.vm, token, cloneKnown(b.bundle), d.idWait())
	return err
}

// serveIn readies the proxy VM's services: its service images, the guest's setup and the relay.
func (b *proxyBoot) serveIn(ctx context.Context, pb preparedBundle) error {
	p := b.p
	if err := p.loadServices(ctx, b, pb.rec, pb.fresh, pb.want); err != nil {
		return err
	}
	if err := p.setUp(ctx, b, pb.want); err != nil {
		return err
	}
	return b.startRelay(ctx)
}

// stop ends the boot: the relay, the guest (a clean shutdown when it answers, else forced), the DNS answers, the egress
// forward with its open connections, the slot and the vm-pf rules' use. why is the reason it stops, "" for a failed
// boot.
func (b *proxyBoot) stop(ctx context.Context, why string) {
	if b == nil {
		return
	}
	b.stopRelay()
	b.stopVM(ctx, why)
	if b.dns != nil {
		b.dns.close()
	}
	if b.egress != nil {
		b.egress.close()
	}
	b.endPF(ctx)
	if b.held {
		b.slot.release()
	}
	_ = os.RemoveAll(b.p.sockDir())
}

// stopRelay ends the relay's ssh, waiting up to 5 s.
func (b *proxyBoot) stopRelay() {
	if b.relay == nil || exited(b.relay) {
		return
	}
	_ = b.relay.signal(os.Interrupt)
	select {
	case <-b.relay.done():
	case <-b.p.d.fx.clk.after(5 * time.Second):
	}
}

// stopVM shuts the guest down cleanly when it answered and the boot was ready (why set), and forces the stop otherwise.
func (b *proxyBoot) stopVM(ctx context.Context, why string) {
	if b.vm == nil || b.vm.exited() {
		return
	}
	if b.g.host == "" || why == "" {
		b.vm.forceStop()
		return
	}
	if err := shutdown(ctx, b.g, b.admin, b.vm); err != nil {
		sys.Info("the proxy VM's shutdown: %v", err)
	}
}

// endPF ends the proxy VM's use of the guests' vm-pf rules.
func (b *proxyBoot) endPF(ctx context.Context) {
	if !b.pfUp {
		return
	}
	d := b.p.d
	d.pfc().end(ctx, b.slot.path(d.c.HostStateDir))
}

// setUp copies the proxy's configuration into the guest over the admin's ssh, as one tar on the command's stdin
// (proxyConfigTar), and runs proxySetupScript as root: the guest's proxy filter, the files under proxyGuestDir (the
// Docker stack's, with squid.conf sending everything through the host's egress forward, proxy.VMSquidConf) and the
// compose project up and healthy. The per-session files are read and copied under the sessions lock, so no session
// start or end changes them between the copy and Squid's start (D-465).
func (p proxyVM) setUp(ctx context.Context, b *proxyBoot, want proxyImages) error {
	c := p.d.c
	files, err := policy.ProxyFiles(c)
	if err != nil {
		return err
	}
	files["squid.conf"] = proxy.VMSquidConf(files["squid.conf"])
	compose, err := os.ReadFile(proxy.ComposeFile(c))
	if err != nil {
		return err
	}
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return err
	}
	if err := proxy.CheckVMEgress(pools); err != nil {
		return sys.Errorf("%v", err)
	}
	return proxy.SessionsFiles(c, func(sessions map[string]string) error {
		cfg := proxyConfig{compose: string(compose), files: files, sessions: sessions, pools: pools,
			digest: proxy.FilesDigest(files), images: want}
		tarball, err := cfg.tar()
		if err != nil {
			return err
		}
		var out strings.Builder
		err = b.g.ssh(ctx, b.admin, proxySetupCommand(), cmdIO{stdin: tarball, stdout: &out, stderr: &out})
		if err != nil {
			return fmt.Errorf("setting up the proxy VM's services: %w: %s", err, tailLines(sys.Sanitize(out.String()), 20))
		}
		return nil
	})
}

// tailLines is the last n lines of s.
func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// relayForwards are the relay's -L forwards: each of proxy.VMRelayPorts from its socket in the sockets directory to
// the guest's loopback.
func (p proxyVM) relayForwards() ([]string, error) {
	var out []string
	for _, port := range proxy.VMRelayPorts() {
		s, err := helperSocket(p.sockDir(), filepath.Base(p.sock(port)), "proxy VM relay")
		if err != nil {
			return nil, err
		}
		out = append(out, s+":127.0.0.1:"+strconv.Itoa(port))
	}
	return out, nil
}

// relayWait bounds the wait for the relay's sockets.
const relayWait = 30 * time.Second

// proxyDNSGuest is the guest's end of the relay's forward to the host's DNS answers (proxyvm_dns.go): a port of the
// loopback the image's sshd lets a remote forward listen on (D-391), and which nothing else in the proxy VM uses.
const proxyDNSGuest = "127.0.0.1:3129"

// proxyEgressGuest is the guest's end of the relay's forward to the host's egress forward (proxyvm_egress.go): Squid's
// one parent (proxy.VMSquidConf), on the egress network's gateway, where the Squid container reaches it.
var proxyEgressGuest = proxy.VMEgressGateway.String() + ":" + strconv.Itoa(proxy.VMEgressPort)

// startRelay starts the relay, the admin's ssh that forwards every socket of the sockets directory (0700, emu's
// TMP) to its port on the guest's loopback (D-463), and the guest's proxyDNSGuest and proxyEgressGuest to the host's
// DNS answers and egress forward, which start with a boot's first relay, and waits until each socket exists.
func (b *proxyBoot) startRelay(ctx context.Context) error {
	p, d := b.p, b.p.d
	if err := os.MkdirAll(p.sockDir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(p.sockDir(), 0o700); err != nil {
		return err
	}
	fw, err := p.relayForwards()
	if err != nil {
		return err
	}
	dnsSock, err := helperSocket(p.sockDir(), "dns.sock", "proxy VM DNS")
	if err != nil {
		return err
	}
	if b.dns == nil {
		if b.dns, err = startDNS(dnsSock); err != nil {
			return fmt.Errorf("the proxy VM's DNS answers: %w", err)
		}
	}
	egressSock, err := helperSocket(p.sockDir(), "egress.sock", "proxy VM egress")
	if err != nil {
		return err
	}
	if b.egress == nil {
		if b.egress, err = startEgress(egressSock); err != nil {
			return fmt.Errorf("the proxy VM's egress forward: %w", err)
		}
	}
	remote := []string{proxyDNSGuest + ":" + dnsSock, proxyEgressGuest + ":" + egressSock}
	stderr := &tailWriter{w: io.Discard}
	r, err := d.fx.start.start(procSpec{ctx: ctx, name: sshPath, args: b.g.args(b.admin, sshMode{local: fw, remote: remote}, ""),
		io: cmdIO{stdout: io.Discard, stderr: stderr}, setpgid: true})
	if err != nil {
		return fmt.Errorf("the proxy VM's relay: %w", err)
	}
	b.relay = r
	return b.waitSockets(ctx, stderr)
}

// waitSockets waits up to relayWait until the relay has made every socket, or its ssh exits.
func (b *proxyBoot) waitSockets(ctx context.Context, stderr *tailWriter) error {
	p, clk := b.p, b.p.d.fx.clk
	deadline := clk.now().Add(relayWait)
	for {
		missing := ""
		for _, port := range proxy.VMRelayPorts() {
			if _, err := os.Stat(p.sock(port)); err != nil {
				missing = p.sock(port)
				break
			}
		}
		switch {
		case missing == "":
			return nil
		case exited(b.relay):
			return sys.Errorf("the proxy VM's relay (ssh) exited (status %d): %s", b.relay.status(), sys.Sanitize(strings.TrimSpace(stderr.String())))
		case clk.now().After(deadline):
			return sys.Errorf("the proxy VM's relay made no socket %s within %s", missing, relayWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-clk.after(100 * time.Millisecond):
		}
	}
}

// reconfigure applies a change to the per-session files to the proxy VM's Squid (D-465): files, the sessions
// directory's rendered files, go into the guest over the admin's ssh, replacing the guest's copies and removing the
// lists no longer named, and Squid parses and rereads its configuration. With no proxy VM running nothing is done: the
// next boot copies the files in.
func (p proxyVM) reconfigure(ctx context.Context, files map[string]string) error {
	st, up, err := p.status()
	if err != nil || !up || !st.Ready {
		return err
	}
	g, admin, err := p.guest(st)
	if err != nil {
		return err
	}
	tarball, err := sessionsTar(files)
	if err != nil {
		return err
	}
	var out strings.Builder
	if err := g.ssh(ctx, admin, proxyReconfigureCommand(), cmdIO{stdin: tarball, stdout: &out, stderr: &out}); err != nil {
		return sys.Errorf("the proxy VM's Squid did not take the per-session hosts (squid -k reconfigure): %v: %s", err, tailLines(sys.Sanitize(out.String()), 5))
	}
	return nil
}

// guest is the running proxy VM as its admin reaches it, pinned to the host key its boot made.
func (p proxyVM) guest(st proxyState) (guest, login, error) {
	vmDir, err := p.d.vmDir()
	if err != nil {
		return guest{}, login{}, err
	}
	admin, err := p.d.admin()
	if err != nil {
		return guest{}, login{}, err
	}
	if st.Host == "" {
		return guest{}, login{}, errors.New("the proxy VM's state names no address")
	}
	return guest{r: p.d.fx.r, host: st.Host, known: cloneKnown(p.bundle(vmDir))}, admin, nil
}
