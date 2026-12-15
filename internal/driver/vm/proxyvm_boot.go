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
	relay  proc
	bundle string
}

// boot boots the proxy VM (boot n of this supervisor) and makes it ready: the bundle made or checked (proxyBundle),
// a proxy VM slot under the Linux VMs' memory cap, emu-vm with the slot's MAC, the vm-pf rules, the admin's ssh with the
// bundle's pin and the guest's filter loaded, a fresh identity and host key (D-393), the host's DNS answers and the
// proxy VM's vm-pf rules, the service images (loaded when the bundle is new or its guest copies are not the record's),
// the guest's setup (proxyvm_guest.go) and the relay. The returned boot is never nil: stop undoes what it got to.
func (p proxyVM) boot(ctx context.Context, n int) (*proxyBoot, error) {
	d := p.d
	b := &proxyBoot{p: p}
	vmDir, err := d.vmDir()
	if err != nil {
		return b, err
	}
	if why := d.notSetUp(vmDir); why != "" {
		return b, sys.Refuse("the Linux VM route is not set up: "+why, d.plat.setUp)
	}
	golden, err := d.golden(vmDir, "")
	if err != nil {
		return b, err
	}
	want, err := wantProxyImages(ctx, d.c)
	if err != nil {
		return b, err
	}
	b.bundle = p.bundle(vmDir)
	rec, fresh, err := p.proxyBundle(ctx, golden, b.bundle, want)
	if err != nil {
		return b, err
	}
	size := vmSize{cpus: proxyVMCPUs, memGB: proxyVMMemGB}
	mem, err := d.memCap(size)
	if err != nil {
		return b, err
	}
	if b.slot, err = proxySlots.sessionSlot(ctx, d.fx.clk, d.c.HostStateDir, "proxy VM of "+instanceLabel(), false, mem); err != nil {
		return b, err
	}
	b.held = true
	mac := b.slot.pool.mac(b.slot.n)
	if err := setBundleMAC(b.bundle, mac); err != nil {
		return b, err
	}
	deadline := d.fx.clk.now().Add(proxyVMLife)
	if b.vm, err = startVM(ctx, d.fx, d.exe(), b.bundle, size, b.slot, append(floorArgs(), "--deadline", strconv.FormatInt(deadline.Unix(), 10),
		"--console", filepath.Join(b.bundle, linuxConsole))...); err != nil {
		return b, err
	}
	if err := b.vm.waitStarted(ctx); err != nil {
		return b, err
	}
	if err := waitBridge(ctx, d.fx, b.vm, bridgeTimeout); err != nil {
		return b, err
	}
	b.pfUp = true
	if err := d.pfc().up(ctx); err != nil {
		return b, err
	}
	// A bundle booted before keeps the host key its last identity made (D-405); a fresh one has the golden's.
	known := cloneKnown(b.bundle)
	if fresh || !exists(known) {
		known = d.goldenKnown(golden)
	}
	if b.admin, err = d.admin(); err != nil {
		return b, err
	}
	g, err := waitBooted(ctx, d.fx, b.vm, &linuxLayout, mac, known, b.admin, bootTimeout, true)
	if err != nil {
		return b, err
	}
	token, err := newSessionToken()
	if err != nil {
		return b, err
	}
	if b.g, err = giveSessionID(ctx, d.fx, g, b.admin, b.vm, token, cloneKnown(b.bundle), d.idWait()); err != nil {
		return b, err
	}
	if err := d.pfc().proxy(ctx); err != nil {
		return b, err
	}
	if err := p.loadServices(ctx, b, rec, fresh, want); err != nil {
		return b, err
	}
	if err := p.setUp(ctx, b, want); err != nil {
		return b, err
	}
	if err := b.startRelay(ctx); err != nil {
		return b, err
	}
	sys.Info("proxy VM boot %d: %s at %s, slot %d", n, filepath.Base(b.bundle), b.g.host, b.slot.n)
	return b, nil
}

// stop ends the boot: the relay, the guest (a clean shutdown when it answers, else forced), the DNS answers, the proxy
// VM's vm-pf rules (vm-pf proxy finds it gone), the slot and the vm-pf rules' use. why is the reason it stops, ""
// for a failed boot.
func (b *proxyBoot) stop(ctx context.Context, why string) {
	if b == nil {
		return
	}
	d := b.p.d
	if b.relay != nil && !exited(b.relay) {
		_ = b.relay.signal(os.Interrupt)
		select {
		case <-b.relay.done():
		case <-d.fx.clk.after(5 * time.Second):
		}
	}
	if b.vm != nil && !b.vm.exited() {
		if b.g.host != "" && why != "" {
			if err := shutdown(ctx, b.g, b.admin, b.vm); err != nil {
				sys.Info("the proxy VM's shutdown: %v", err)
			}
		} else {
			b.vm.forceStop()
		}
	}
	if b.dns != nil {
		b.dns.close()
	}
	if b.pfUp {
		if b.vm != nil {
			if err := d.pfc().proxy(ctx); err != nil {
				sys.Info("%v", err)
			}
		}
		d.pfc().end(ctx, b.slot.path(d.c.HostStateDir))
	}
	if b.held {
		b.slot.release()
	}
	_ = os.RemoveAll(b.p.sockDir())
}

// setUp copies the proxy's configuration into the guest over the admin's ssh, as one tar on the command's stdin
// (proxyConfigTar), and runs proxySetupScript as root: the guest's proxy filter, the files under proxyGuestDir and
// the compose project up and healthy. The per-session files are read and copied under the sessions lock, so no session
// start or end changes them between the copy and Squid's start (D-465).
func (p proxyVM) setUp(ctx context.Context, b *proxyBoot, want proxyImages) error {
	c := p.d.c
	files, err := policy.ProxyFiles(c)
	if err != nil {
		return err
	}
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

// startRelay starts the relay, the admin's ssh that forwards every socket of the sockets directory (0700, emu's
// TMP) to its port on the guest's loopback (D-463), and the guest's proxyDNSGuest to the host's DNS answers, and waits
// until each socket exists. The DNS answers start with the first relay of a boot.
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
	stderr := &tailWriter{w: io.Discard}
	r, err := d.fx.start.start(procSpec{ctx: ctx, name: sshPath, args: b.g.args(b.admin, sshMode{local: fw, remote: []string{proxyDNSGuest + ":" + dnsSock}}, ""),
		io: cmdIO{stdout: io.Discard, stderr: stderr}, setpgid: true})
	if err != nil {
		return fmt.Errorf("the proxy VM's relay: %w", err)
	}
	b.relay = r
	deadline := d.fx.clk.now().Add(relayWait)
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
		case exited(r):
			return sys.Errorf("the proxy VM's relay (ssh) exited (status %d): %s", r.status(), sys.Sanitize(strings.TrimSpace(stderr.String())))
		case d.fx.clk.now().After(deadline):
			return sys.Errorf("the proxy VM's relay made no socket %s within %s", missing, relayWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.fx.clk.after(100 * time.Millisecond):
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

// proxy runs vm-pf proxy under the pf lock: the proxy VMs' egress rules for the proxy VMs that run now (D-466).
func (p pfCtl) proxy(ctx context.Context) error {
	release, err := p.lock()
	if err != nil {
		return err
	}
	defer release()
	if rc, out := p.run(ctx, "proxy"); rc != 0 {
		return sys.Errorf("sudo -n %s proxy exited %d: %s (run: emu vm install, which grants it)", p.helper, rc, strings.TrimSpace(out))
	}
	return nil
}
