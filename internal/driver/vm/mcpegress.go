package vm

import (
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// MCPEgress is how the host's own MCP client (emu mcp tools, emu mcp file) reaches the proxy VM's mcp listener: an
// owner-only Unix socket in a fresh mode 700 EMU_TMP directory, which an ssh of the proxy VM's admin forwards to the
// listener until stop (D-795). The proxy VM is started, or replaced for a changed allowlist, as for a new session.
// The ssh runs a cat that reads emu's pipe, so it ends with the emu process even without stop.
func (d *Driver) MCPEgress(ctx context.Context) (sock string, stop func(), err error) {
	if err := d.ensureProxy(ctx, d.c); err != nil {
		return "", nil, err
	}
	pv := d.proxyVM()
	g, admin, err := pv.guest()
	if err != nil {
		return "", nil, err
	}
	dir, err := pv.d.c.MkTemp(config.TempMCP, 0o700)
	if err != nil {
		return "", nil, err
	}
	var p proc
	var stdin *os.File
	closeForward := func() { pv.d.closeForward(p, stdin, dir) }
	defer func() {
		if err != nil {
			closeForward() // not stop, which a failing return has set to nil
		}
	}()
	if sock, err = helperSocket(dir, "egress.sock", "MCP egress"); err != nil {
		return "", nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return "", nil, err
	}
	stderr := &tailWriter{w: io.Discard}
	forward := sock + ":127.0.0.1:" + strconv.Itoa(proxy.SquidPortMCP)
	started, err := pv.d.fx.start.start(procSpec{ctx: ctx, name: sshPath,
		args: g.args(admin, sshMode{local: []string{forward}}, remoteCommand("/bin/cat")),
		io:   cmdIO{stdin: r, stdout: io.Discard, stderr: stderr}, setpgid: true})
	_ = r.Close()
	if err != nil {
		_ = w.Close()
		return "", nil, err
	}
	p, stdin = started, w
	if err := pv.d.awaitForward(ctx, p, sock, stderr); err != nil {
		return "", nil, err
	}
	return sock, closeForward, nil
}

// awaitForward waits up to relayWait until p, the forward's ssh, has made sock, or exits.
func (d *Driver) awaitForward(ctx context.Context, p proc, sock string, stderr *tailWriter) error {
	deadline := d.fx.clk.now().Add(relayWait)
	for !exists(sock) {
		switch {
		case exited(p):
			return sys.Errorf("the forward to the proxy VM (ssh) exited (status %d): %s", p.status(),
				sys.Sanitize(strings.TrimSpace(stderr.String())))
		case d.fx.clk.now().After(deadline):
			return sys.Errorf("the forward to the proxy VM made no socket %s within %s", sock, relayWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.fx.clk.after(100 * time.Millisecond):
		}
	}
	return nil
}

// closeForward ends the forward p, if it started, by closing its stdin (SIGKILL when it lingers), and removes its
// socket's directory dir.
func (d *Driver) closeForward(p proc, stdin *os.File, dir string) {
	if p != nil {
		_ = stdin.Close()
		select {
		case <-p.done():
		case <-d.fx.clk.after(5 * time.Second):
			_ = p.signal(syscall.SIGKILL)
			<-p.done()
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		sys.Warn("cannot delete %s: %v", dir, err)
	}
}
