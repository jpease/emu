package vm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// A Linux VM session's key forwarder and MCP gateway run in the proxy VM (D-463), each a container of its service image
// (proxyvm_images.go) started by the session over the proxy VM admin's ssh, as root, on the guest's network: its
// values (the provider keys, the credentials, the MCP tokens and configuration) go on that ssh's stdin, which the
// container reads and the session holds open, as it does for the host process on the macOS VM route (keyproxy.go,
// mcpgw.go); they are never in an argument, a file or the environment. The container listens on a Unix socket in a
// fresh directory of the guest's /run that only the admin may enter, and the same ssh forwards an owner-only socket
// on the host to it (-L), which the session's tunnel forwards the guest's port to, as before. The container leaves
// through Squid's keys or mcp listener on the guest's loopback. Closing the stdin ends it; the ssh's end (the
// session's process gone) removes the container and its directory.

// sidecarScript runs as root in the proxy VM: $1 the container's name, $2 its socket directory, $3 its image, $4 the
// Squid listener port it leaves through, then the image's arguments. Docker runs in the background with the script's
// stdin, so a hangup (the ssh's end) or SIGTERM removes the container at once.
const sidecarScript = `set -euo pipefail
name=$1 dir=$2 image=$3 egress=$4
shift 4
u="$(id -u admin):$(id -g admin)"
cleanup() { /usr/bin/docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$dir"; }
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 143' TERM
/usr/bin/docker rm -f "$name" >/dev/null 2>&1 || true
rm -rf "$dir"
install -d -o admin -g admin -m 700 "$dir"
/usr/bin/docker run -i --rm --name "$name" --label emu.proxyvm.sidecar=1 --network host --user "$u" \
  --cap-drop ALL --security-opt no-new-privileges --read-only --memory 256m --memory-swap 256m --cpus 1 \
  --pids-limit 64 --ulimit core=0 -v "$dir:$dir" -e "HTTPS_PROXY=http://127.0.0.1:$egress" "$image" "$@" <&0 &
wait $!
`

// sidecarCommand is the admin's command line that runs a sidecar (sidecarScript).
func sidecarCommand(name, dir, image string, egress int, args []string) string {
	return remoteCommand(append([]string{"/usr/bin/sudo", "-n", "/bin/bash", "-c", sidecarScript, "emu", name, dir, image,
		strconv.Itoa(egress)}, args...)...)
}

// sidecarDir is a fresh socket directory in the proxy VM for a sidecar of kind ("keys", "mcp") of this process.
func sidecarDir(kind string) (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return proxyGuestRun + "/" + kind + "-" + strconv.Itoa(os.Getpid()) + "-" + hex.EncodeToString(b), nil
}

// sidecarStart is one start of a sidecar in the proxy VM: the ssh that runs it and forwards hostSock to its socket.
type sidecarStart struct {
	kind     string // "keys", "mcp": its directory's prefix
	image    string // the role whose guest tag it runs
	egress   int    // Squid's listener in the guest
	sockName string // its socket's name in its directory
	hostSock string
	args     func(guestSock string) []string
	stdin    io.Reader
	stdout   io.Writer
	stderr   io.Writer
}

// start starts the sidecar on the proxy VM the state st describes.
func (p proxyVM) startSidecar(ctx context.Context, st proxyState, sc sidecarStart) (proc, error) {
	g, admin, err := p.guest(st)
	if err != nil {
		return nil, err
	}
	dir, err := sidecarDir(sc.kind)
	if err != nil {
		return nil, err
	}
	name := "emu-" + filepath.Base(dir)
	remote := sidecarCommand(name, dir, proxyGuestTag(sc.image), sc.egress, sc.args(dir+"/"+sc.sockName))
	return p.d.fx.start.start(procSpec{ctx: ctx, name: sshPath, args: g.args(admin, sshMode{local: []string{sc.hostSock + ":" + dir + "/" + sc.sockName}}, remote),
		io: cmdIO{stdin: sc.stdin, stdout: sc.stdout, stderr: sc.stderr}, setpgid: true})
}

// startKeysVM starts the session's key forwarder in the proxy VM, its socket forwarded to a fresh owner-only directory
// under EMU_TMP, as startKeys does on the host.
func (s *session) startKeysVM(ctx context.Context) error {
	dir, err := s.d.c.MkTemp(config.TempKeys, 0o700)
	if err != nil {
		return err
	}
	kp := &keyProc{dir: dir}
	s.keys = kp
	if kp.sock, err = keySocket(dir); err != nil {
		return err
	}
	return s.runKeysVM(ctx, kp)
}

// runKeysVM starts the forwarder for kp's socket in the running proxy VM, writes the values to its stdin and waits
// until it listens (its start line, which the ssh carries).
func (s *session) runKeysVM(ctx context.Context, kp *keyProc) error {
	st, err := s.d.proxyVM().ensure(ctx)
	if err != nil {
		return err
	}
	ks, creds := s.p.keys, s.p.creds
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	started, stderr := make(chan struct{}), &tailWriter{w: io.Discard}
	p, err := s.d.proxyVM().startSidecar(ctx, st, sidecarStart{kind: "keys", image: roleKeyProxy, egress: proxy.SquidPortKeys,
		sockName: keySocketName, hostSock: kp.sock, args: func(sock string) []string { return keyArgs(ks, creds, sock) },
		stdin: r, stdout: &startLine{ch: started}, stderr: stderr})
	_ = r.Close()
	if err != nil {
		_ = w.Close()
		return fmt.Errorf("starting the key forwarder in the proxy VM: %w", err)
	}
	kp.p, kp.stdin, kp.boot = p, w, st.bootKey()
	_, werr := io.WriteString(w, ks.Stdin()+driver.CredentialStdin(creds))
	select {
	case <-started:
	case <-p.done():
	case <-s.d.fx.clk.after(keyStartTimeout):
	case <-ctx.Done():
		return ctx.Err()
	}
	switch {
	case isClosed(started):
		return werr
	case exited(p):
		return sys.Errorf("the key forwarder in the proxy VM exited (status %d) before it listened: %s", p.status(),
			sys.Sanitize(strings.TrimSpace(stderr.String())))
	}
	return sys.Errorf("the key forwarder in the proxy VM did not listen within %s", keyStartTimeout)
}

// startMCPVM starts the session's MCP gateway in the proxy VM, as startMCP does on the host.
func (s *session) startMCPVM(ctx context.Context) error {
	mp, err := s.newMCPProc()
	if err != nil {
		return err
	}
	return s.runMCPVM(ctx, mp)
}

// runMCPVM starts the gateway for mp's socket in the running proxy VM, serves it its configuration and tokens over the
// ssh's stdin and stdout, and waits until it answers on the socket.
func (s *session) runMCPVM(ctx context.Context, mp *mcpProc) error {
	st, err := s.d.proxyVM().ensure(ctx)
	if err != nil {
		return err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return err
	}
	stderr := &tailWriter{w: io.Discard}
	p, err := s.d.proxyVM().startSidecar(ctx, st, sidecarStart{kind: "mcp", image: roleMCPGW, egress: proxy.SquidPortMCP,
		sockName: mcpSocketName, hostSock: mp.sock, args: mcpArgs, stdin: inR, stdout: outW, stderr: stderr})
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return fmt.Errorf("starting the MCP gateway in the proxy VM: %w", err)
	}
	mp.p, mp.stdin, mp.boot = p, inW, st.bootKey()
	warn := func(msg string) { fmt.Fprintf(os.Stderr, "emu: MCP gateway: %s\n", msg) }
	if mp.live, err = s.p.mcp.Serve(inW, outR, warn); err != nil {
		go func() { _, _ = io.Copy(io.Discard, outR) }()
		if exited(p) {
			return gatewayExited(p, stderr)
		}
		return err
	}
	return s.awaitAnswer(ctx, mp, stderr)
}

// awaitAnswer waits until the gateway answers on its host socket: the ssh makes the socket at once, and a connection
// to it closes without a byte until the gateway in the proxy VM listens.
func (s *session) awaitAnswer(ctx context.Context, mp *mcpProc, stderr *tailWriter) (err error) {
	_, poll := sys.StartPoll(ctx, "mcp.await-socket")
	defer func() { poll.End(err) }()
	deadline := s.d.fx.clk.now().Add(keyStartTimeout)
	for {
		poll.Probe()
		ok := answers(mp.sock)
		poll.Probed(ok)
		if ok {
			return nil
		}
		if exited(mp.p) {
			return gatewayExited(mp.p, stderr)
		}
		if !s.d.fx.clk.now().Before(deadline) {
			return sys.Errorf("the MCP gateway in the proxy VM did not listen within %s", keyStartTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.d.fx.clk.after(200 * time.Millisecond):
		}
	}
}

// answers reports whether an HTTP server answers a request on the Unix socket sock.
func answers(sock string) bool {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(c, "GET / HTTP/1.0\r\nHost: emu\r\n\r\n"); err != nil {
		return false
	}
	var b [1]byte
	n, _ := c.Read(b[:])
	return n == 1
}

// watchProxyVM keeps a Linux VM session's proxy VM side up while the session runs (D-464): every proxyVMPoll it starts
// the supervisor again when none runs (the supervisor boots the proxy VM again when it stops by itself), unless emu
// down stopped it or one gave up less than proxyRespawnAfter ago, which it says once; and once the proxy VM is ready in
// a later boot it starts the session's key forwarder and MCP gateway again, which went with the earlier boot. The
// session's tunnel never notices: its forwards end on the relay's sockets, which the next boot makes again under the
// same names.
func (s *session) watchProxyVM() {
	if !s.d.plat.linux || s.stopProxy != nil {
		return
	}
	s.stopProxy, s.proxyDone = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(s.proxyDone)
		said := ""
		for {
			select {
			case <-s.stopProxy:
				return
			case <-s.d.fx.clk.after(proxyVMPoll):
			}
			said = s.proxyTick(said)
		}
	}()
}

// proxyTick is one look of watchProxyVM; said is the last reason it gave for not starting a supervisor, which it
// returns so the same reason is said once.
func (s *session) proxyTick(said string) string {
	pv := s.d.proxyVM()
	st, up, err := pv.status()
	switch {
	case err != nil:
		return said
	case !up && st.respawnable(s.d.fx.clk.now()):
		_ = pv.spawn() // a second supervisor exits at once on the run lock
		return ""
	case !up:
		why := orUnknown(st.Error)
		if st.Down {
			why = "emu down stopped it"
		}
		if why != said {
			fmt.Fprintf(os.Stderr, "\r\nemu: the proxy VM is down (%s); this session has no egress until it runs again (emu vm proxy status)\r\n", sys.SanitizeLine(why))
		}
		return why
	case st.Ready:
		ctx, cancel := context.WithTimeout(context.Background(), keyStartTimeout+10*time.Second)
		defer cancel()
		s.restartSidecars(ctx, st)
	}
	return ""
}

// restartSidecars starts the session's key forwarder and MCP gateway again when they ran in an earlier boot of the
// proxy VM than st's.
func (s *session) restartSidecars(ctx context.Context, st proxyState) {
	if kp := s.keys; kp != nil && kp.p != nil && exited(kp.p) && kp.boot != st.bootKey() {
		_ = kp.stdin.Close()
		if err := s.runKeysVM(ctx, kp); err != nil {
			fmt.Fprintf(os.Stderr, "\r\nemu: the key forwarder did not start again in the proxy VM: %v\r\n", err)
		}
	}
	if mp := s.mcp; mp != nil && mp.p != nil && exited(mp.p) && mp.boot != st.bootKey() {
		_ = mp.stdin.Close()
		if mp.live != nil {
			for _, msg := range mp.live.Stop() {
				fmt.Fprintf(os.Stderr, "\r\nemu: MCP: %s\r\n", sys.SanitizeLine(msg))
			}
		}
		if err := s.runMCPVM(ctx, mp); err != nil {
			fmt.Fprintf(os.Stderr, "\r\nemu: the MCP gateway did not start again in the proxy VM: %v\r\n", err)
		}
	}
}

// stopProxyWatch ends watchProxyVM, before the sidecars stop.
func (s *session) stopProxyWatch() {
	if s.stopProxy == nil {
		return
	}
	close(s.stopProxy)
	<-s.proxyDone
	s.stopProxy = nil
}
