//go:build integration || vm

// The proxy VM (D-460 to D-467) against real VMs, as the Linux VM route's other tests run (linux_integration_test.go):
// the instance's policy must turn the route on and its vm_dir hold a Linux golden, or they skip. The proxy VM's
// supervisor runs in the test process (itSpawn); every Linux VM test of the binary uses it. Each test boots the proxy VM
// and one 2 GB session VM at most.
//
//	go test -tags vm -count=1 -timeout 30m -v ./internal/driver/vm/ -run '^TestLinuxVMProxyVM'
package vm

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// itSupervisor is the test process's proxy VM supervisor.
var itSupervisor struct {
	sync.Mutex
	idle time.Duration // 0: proxyVMIdle
	dir  string        // the proxy VM state directory it serves
	stop context.CancelFunc
	done chan struct{}
	err  error
}

func init() { spawnProxyVM = itSpawn }

// itSpawn runs the supervisor in this process with p's driver's effects, unless one runs already. One that runs for
// another state directory is an error, not a supervisor for p: a test that moves the state directory stops it first
// (stopSupervisor).
func itSpawn(p proxyVM) error {
	itSupervisor.Lock()
	defer itSupervisor.Unlock()
	if itSupervisor.done != nil && !isClosed(itSupervisor.done) {
		if itSupervisor.dir != p.dir() {
			return fmt.Errorf("the test process's proxy VM supervisor serves %s, not %s", itSupervisor.dir, p.dir())
		}
		return nil
	}
	itSupervisor.dir = p.dir()
	d := NewLinux(p.d.c)
	d.fx = p.d.fx
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	itSupervisor.stop, itSupervisor.done = cancel, done
	idle := itSupervisor.idle
	go func() {
		err := d.proxyVM().serve(ctx, idle)
		itSupervisor.Lock()
		itSupervisor.err = err
		itSupervisor.Unlock()
		close(done)
	}()
	return nil
}

// stopSupervisor stops the test process's supervisor, if one runs, and waits for it.
func stopSupervisor(t *testing.T) {
	t.Helper()
	itSupervisor.Lock()
	stop, done := itSupervisor.stop, itSupervisor.done
	itSupervisor.Unlock()
	if done == nil || isClosed(done) {
		return
	}
	stop()
	select {
	case <-done:
	case <-time.After(4 * time.Minute):
		t.Fatal("the proxy VM's supervisor did not stop within 4 minutes")
	}
}

// ownSupervisor stops every supervisor of the instance, so the test's own serves its sessions. A detached one (emu up,
// emu vm proxy serve, an earlier emu command) would serve them instead, with its own 10 minute idle time, and the
// test's supervisor would never start (#273).
func ownSupervisor(t *testing.T, x *vmIT) {
	t.Helper()
	stopSupervisor(t)
	releaseUse()
	if _, err := StopProxyVM(x.c, false); err != nil {
		t.Fatal(err)
	}
}

// proxyGuest is the running proxy VM as its admin reaches it.
func (x *vmIT) proxyGuest() (guest, login) {
	x.t.Helper()
	st, up, err := x.d.proxyVM().status()
	if err != nil || !up || !st.Ready {
		x.t.Fatalf("the proxy VM is not ready: %+v, %v, %v", st, up, err)
	}
	g, admin, err := x.d.proxyVM().guest()
	if err != nil {
		x.t.Fatal(err)
	}
	return g, admin
}

// squidLog is the lines of the proxy VM's Squid access log that mention host.
func (x *vmIT) squidLog(host string) string {
	x.t.Helper()
	g, admin := x.proxyGuest()
	out, err := g.output(context.Background(), admin, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "exec", "emu-proxy",
		"grep", "-aF", host, "/var/log/squid/access.log"))
	if err != nil && !strings.Contains(err.Error(), "status 1") {
		x.t.Logf("reading the proxy VM's access log: %v", err)
	}
	return out
}

// A Linux VM session's egress goes only through the proxy VM (D-460, D-463): a direct connection fails, a fetch from
// an allowlisted host (dev's static.rust-lang.org) succeeds through the proxy VM's Squid and its one parent, the host's egress
// forward (D-466), a CONNECT to a host on no list or to an IP address gets 403, all in the proxy VM's own Squid log,
// the Go module proxy answers through the relay, and the Linux slot's listeners (D-188) carry it. Inside the proxy VM,
// nothing connects to a public HTTPS port directly (proxyVMNoDirectEgress).
func TestLinuxVMProxyVMEgress(t *testing.T) {
	x := newLinuxIT(t)
	ownSupervisor(t, x)
	t.Cleanup(func() { stopSupervisor(t) })
	root, _ := x.linuxRepo("proxyvm-egress")
	x.mustRun(root, shell(proxy.NetDev, `bad=0
check() { if [ "$2" = "$3" ]; then echo "egress ok: $1 got $2"; else echo "egress FAIL: $1 got '$2', want $3"; bad=1; fi; }
c=$(curl -s -o /dev/null -w '%{http_code}' --noproxy '*' --max-time 5 https://1.1.1.1 || true); check "direct https://1.1.1.1" "${c:-000}" 000
c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://static.rust-lang.org || true); check "CONNECT static.rust-lang.org" "$c" 200
c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 30 https://static.rust-lang.org || true); check "GET https://static.rust-lang.org" "$c" 200
c=$(git ls-remote https://github.com/octocat/Hello-World.git HEAD 2>/dev/null | cut -f2); check "git ls-remote through the GitHub route" "$c" HEAD
c=$(git push https://github.com/octocat/Hello-World.git HEAD:refs/heads/x 2>&1 | grep -o "dev reads GitHub only" | head -1); check "git push" "$c" "dev reads GitHub only"
c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://example.com || true); check "CONNECT example.com" "$c" 403
c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://1.1.1.1 || true); check "CONNECT 1.1.1.1" "$c" 403
c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 30 http://`+guestGoProxy+`/sumdb/sum.golang.org/supported || true); check "the Go module proxy" "$c" 200
exit $bad`))
	for _, h := range []string{"static.rust-lang.org:443", "example.com:443", "1.1.1.1:443"} {
		if log := x.squidLog(h); !strings.Contains(log, h) {
			t.Errorf("the proxy VM's Squid did not log %s", h)
		}
	}
	for _, h := range []string{"example.com:443", "1.1.1.1:443"} {
		if log := x.squidLog(h); !strings.Contains(log, "TCP_DENIED/403") {
			t.Errorf("the proxy VM's Squid did not deny %s: %q", h, log)
		}
	}
	// The log outlives a boot in the kept bundle: this run's request is its last line for the host.
	lines := strings.Split(strings.TrimSpace(x.squidLog("static.rust-lang.org:443")), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "FIRSTUP_PARENT/"+proxy.VMEgressGateway.String()) {
		t.Errorf("the proxy VM's Squid did not reach static.rust-lang.org through its parent, the host's egress forward: %q", last)
	}
	x.proxyVMNoDirectEgress()
}

// proxyVMNoDirectEgress checks, inside the running proxy VM, that a TCP connection to a public HTTPS port (1.1.1.1:443)
// that bypasses Squid fails (D-466): from each Squid container's network namespace, the addresses the guest's filter
// ever let out; and from the guest itself with its filter removed, as root in the proxy VM could, which then only the
// missing network device stops (D-565). The filter is put back.
func (x *vmIT) proxyVMNoDirectEgress() {
	x.t.Helper()
	g, admin := x.proxyGuest()
	script := `try() { if timeout 5 "$@" bash -c 'exec 3<>/dev/tcp/1.1.1.1/443' 2>/dev/null; then echo connected; else echo failed; fi; }
for c in emu-proxy emu-proxy-2; do echo "$c: $(try nsenter -t "$(docker inspect -f '{{.State.Pid}}' "$c")" -n)"; done
nft list table inet emu_guest >/run/emu-guest.nft
nft delete table inet emu_guest
r=$(try)
nft -f /run/emu-guest.nft
rm -f /run/emu-guest.nft
echo "guest without its filter: $r"
echo "network devices: $(ls -d /sys/class/net/*/device 2>/dev/null | wc -l)"
`
	out, err := g.output(context.Background(), admin, remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", script))
	x.t.Logf("direct egress from the proxy VM:\n%s", out)
	if err != nil {
		x.t.Fatalf("checking the proxy VM's direct egress: %v", err)
	}
	for _, c := range proxy.VMSquidContainers {
		if !strings.Contains(out, c+": failed") {
			x.t.Errorf("%s connected to 1.1.1.1:443 directly", c)
		}
	}
	if !strings.Contains(out, "guest without its filter: failed") {
		x.t.Error("the proxy VM, its filter removed, connected to 1.1.1.1:443 directly")
	}
	if !strings.Contains(out, "network devices: 0\n") {
		x.t.Error("the proxy VM has a network device")
	}
}

// Killing the proxy VM while a session runs: the supervisor boots it again because the session uses it (D-464), and
// the session's CONNECTs work again through the same tunnel, with nothing restarted in the session VM.
func TestLinuxVMProxyVMRecovers(t *testing.T) {
	x := newLinuxIT(t)
	ownSupervisor(t, x)
	t.Cleanup(func() { stopSupervisor(t) })
	root, slug := x.linuxRepo("proxyvm-recover")
	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	bundle := x.d.proxyVM().bundle(vmDir)
	killed := make(chan error, 1)
	go func() {
		// Once the session runs and has had time for its first CONNECT, kill the proxy VM's emu-vm outright.
		deadline := time.Now().Add(5 * time.Minute)
		for x.linuxClone(slug) == "" && time.Now().Before(deadline) {
			time.Sleep(time.Second)
		}
		time.Sleep(40 * time.Second)
		killed <- exec.Command("/usr/bin/pkill", "-KILL", "-f", "emu-vm run "+bundle+" ").Run()
	}()
	// The tool's states: 0 nothing yet, 1 a CONNECT passed, 2 one failed after that; a pass in state 2 is the recovery.
	x.mustRun(root, shell(proxy.NetDev, `s=0
for i in $(seq 1 200); do
  c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 5 https://static.rust-lang.org || true)
  case "$s$c" in
    0200) s=1 ;;
    1200) ;;
    1*) s=2; echo "the proxy is gone ($c)" ;;
    2200) echo recovered; exit 0 ;;
  esac
  sleep 2
done
echo "state $s"; exit 1`))
	if err := <-killed; err != nil {
		t.Fatalf("killing the proxy VM: %v", err)
	}
	if st, up, _ := x.d.proxyVM().status(); !up || !st.Ready || st.Boot < 2 {
		t.Errorf("the proxy VM was not booted again: %+v (supervisor running %v)", st, up)
	}
}

// A proxy VM whose Squid stops answering while its VM and sshd run on (as a guest whose kernel memory went bad does):
// the supervisor's health check stops it and boots it again (D-464), and the session's CONNECTs work again.
func TestLinuxVMProxyVMHung(t *testing.T) {
	x := newLinuxIT(t)
	ownSupervisor(t, x)
	t.Cleanup(func() { stopSupervisor(t) })
	root, slug := x.linuxRepo("proxyvm-hung")
	paused := make(chan error, 1)
	go func() {
		// Once the session runs and has had time for its first CONNECT, freeze the proxy VM's Squid.
		deadline := time.Now().Add(5 * time.Minute)
		for x.linuxClone(slug) == "" && time.Now().Before(deadline) {
			time.Sleep(time.Second)
		}
		time.Sleep(40 * time.Second)
		g, admin, err := x.d.proxyVM().guest()
		if err != nil {
			paused <- err
			return
		}
		paused <- g.ssh(context.Background(), admin, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "pause", "emu-proxy"), cmdIO{})
	}()
	x.mustRun(root, shell(proxy.NetDev, `s=0
for i in $(seq 1 200); do
  c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 5 https://static.rust-lang.org || true)
  case "$s$c" in
    0200) s=1 ;;
    1200) ;;
    1*) s=2; echo "the proxy is gone ($c)" ;;
    2200) echo recovered; exit 0 ;;
  esac
  sleep 2
done
echo "state $s"; exit 1`))
	if err := <-paused; err != nil {
		t.Fatalf("pausing the proxy VM's Squid: %v", err)
	}
	if st, up, _ := x.d.proxyVM().status(); !up || !st.Ready || st.Boot < 2 {
		t.Errorf("the proxy VM was not booted again: %+v (supervisor running %v)", st, up)
	}
}

// A proxy VM nobody uses stops after its idle time, and its slot and VM go with it (D-464).
func TestLinuxVMProxyVMIdleStop(t *testing.T) {
	x := newLinuxIT(t)
	ownSupervisor(t, x)
	itSupervisor.Lock()
	itSupervisor.idle = 20 * time.Second
	itSupervisor.Unlock()
	t.Cleanup(func() {
		itSupervisor.Lock()
		itSupervisor.idle = 0
		itSupervisor.Unlock()
	})
	root, _ := x.linuxRepo("proxyvm-idle")
	x.mustRun(root, shell(proxy.NetLLM, "true"))
	releaseUse() // the session's process would exit here
	itSupervisor.Lock()
	done := itSupervisor.done
	itSupervisor.Unlock()
	select {
	case <-done:
	case <-time.After(3 * time.Minute):
		t.Fatal("the proxy VM did not stop within 3 minutes of its last session")
	}
	if held, err := proxySlots.held(x.c.HostStateDir); err != nil || len(held) != 0 {
		t.Errorf("proxy VM slots held after the idle stop: %q, %v", held, err)
	}
	if st, up, err := x.d.proxyVM().status(); err != nil || up || st.Ready {
		t.Errorf("the proxy VM's state after the idle stop: %+v, running %v, %v", st, up, err)
	}
	if exists(x.d.proxyVM().sockDir()) {
		t.Errorf("the relay's sockets are left in %s", x.d.proxyVM().sockDir())
	}
}

// A held key's forwarder runs in the proxy VM (D-463): the session's host socket reaches it there, its value went over
// the ssh's stdin, it answers itself for a path it does not forward (so no request reaches a provider), and closing
// its stdin removes its container.
func TestLinuxVMProxyVMKeyForwarder(t *testing.T) {
	x := newLinuxIT(t)
	t.Cleanup(func() { stopSupervisor(t) })
	s := x.d.newSession(context.Background(), sessionPlan{keys: heldKey(t, tool.ToolClaude, "ANTHROPIC_API_KEY="+fakeKey)})
	defer s.close()
	if err := s.startKeys(s.ctx); err != nil {
		t.Fatal(err)
	}
	sock := s.keys.sock
	c := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}}
	resp, err := c.Get("http://keys/emu-test-not-forwarded")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "path not allowed") {
		t.Errorf("the forwarder answered %d %q", resp.StatusCode, body)
	}
	g, admin := x.proxyGuest()
	ps := func() string {
		out, err := g.output(context.Background(), admin, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "ps",
			"--filter", "label=emu.proxyvm.sidecar", "--format", "{{.Names}}"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	if !strings.HasPrefix(ps(), "emu-keys-") {
		t.Errorf("no key forwarder container in the proxy VM: %q", ps())
	}
	s.stopKeys()
	for deadline := time.Now().Add(20 * time.Second); ps() != ""; time.Sleep(time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("the key forwarder's container is left in the proxy VM: %q", ps())
		}
	}
}
