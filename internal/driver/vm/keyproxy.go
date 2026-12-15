package vm

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// A VM session whose env file holds a forwarded tool's key runs the key forwarder (cmd/emu-keyproxy) as a host
// process: it holds the key, listens on an owner-only Unix socket under EMU_TMP, and the session's tunnel forwards
// the guest's guestKeys to that socket (-R). No host TCP port carries the key (design §8 item 9): another local user
// can neither enter the socket's directory nor open the socket. The forwarder leaves through the proxy's keys
// listener on the host, the one listener that serves its provider's API host for a held-key session: the guest's
// own listener (the tunnel's) refuses that host (#186). The forwarder itself sends only to its provider's fixed host
// and only on its allowlisted paths.

// guestKeys is the guest's end of the forward to the key forwarder; the tool's base URL points at it.
const guestKeys = "127.0.0.1:3129"

// keyURL is the forwarder's URL as the guest's tool reaches it.
const keyURL = "http://" + guestKeys

// keySocketName is the forwarder's socket in its own directory.
const keySocketName = "keyproxy.sock"

// maxSocketPath is the longest socket path macOS accepts: sun_path is 104 bytes with its terminating NUL.
const maxSocketPath = 103

// keyStartTimeout bounds the wait for the forwarder to listen.
const keyStartTimeout = 30 * time.Second

func (d *Driver) keyproxyExe() string { return filepath.Join(d.c.ExeDir, "emu-keyproxy") }

// checkKeyproxy refuses a forwarder built from other assets than this binary's: `emu-keyproxy --version` prints the
// asset digest it was built with (just build passes it), and one left beside emu by an older install would hold the
// provider key with older code.
func (d *Driver) checkKeyproxy(ctx context.Context) error {
	return d.checkHelper(ctx, d.keyproxyExe(), "key forwarder")
}

// checkHelper refuses the host helper exe (what in messages) when its --version is not this binary's asset digest.
func (d *Driver) checkHelper(ctx context.Context, exe, what string) error {
	want, err := d.assets()
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := d.fx.r.run(ctx, exe, []string{"--version"}, cmdIO{stdout: &out, stderr: io.Discard}); err != nil {
		return sys.Errorf("the %s %s does not report its version (%v); it is older than this emu binary; run: just install", what, exe, err)
	}
	if have := strings.TrimSpace(out.String()); have != want {
		return sys.Errorf("the %s %s was built from other assets (%q) than this emu binary's (%q); run: just install", what, exe, have, want)
	}
	return nil
}

// keySocket is the forwarder's socket in dir, a fresh owner-only directory. A path macOS cannot bind, or one with a
// colon (ssh's -R would split it there), is refused; EMU_TMP must then move somewhere shorter.
func keySocket(dir string) (string, error) { return helperSocket(dir, keySocketName, "key forwarder") }

// helperSocket is the socket name in dir of a host helper (what in messages), refused as keySocket says.
func helperSocket(dir, name, what string) (string, error) {
	p := filepath.Join(dir, name)
	if len(p) > maxSocketPath {
		return "", sys.Errorf("the %s's socket path %s is longer than %d bytes; set EMU_TMP to a shorter directory", what, p, maxSocketPath)
	}
	if strings.ContainsAny(p, ": \t\n") {
		return "", sys.Errorf("the %s's socket path %q holds a colon or white space, which ssh's -R cannot take; set EMU_TMP to another directory", what, p)
	}
	return p, nil
}

// keyForward is the tunnel's -R to the forwarder: the guest's guestKeys to the socket sock on the host.
func keyForward(sock string) string { return guestKeys + ":" + sock }

// keyArgs is the forwarder's command line, which never holds a key: one --provider per held key and one --credential
// per held credential, in the order their values go on its stdin; it listens on sock and exits when emu closes its
// stdin or dies, letting through the provider-side tools the keys' Tools name.
func keyArgs(ks tool.HeldKeys, creds []driver.Credential, sock string) []string {
	a := append(ks.ForwarderArgs(), driver.CredentialArgs(creds)...)
	if len(ks) > 0 {
		if tools := ks[0].Tools; len(tools) > 0 {
			a = append(a, "--provider-tools", keyproxy.FormatProviderToolList(tools))
		}
		if betas := ks[0].Betas; len(betas) > 0 {
			a = append(a, "--allow-betas", keyproxy.FormatBetaList(betas))
		}
	}
	return append(a, "--socket", sock, "--exit-on-stdin-eof")
}

// keyEnv is the forwarder's whole environment: its egress, the proxy's keys listener on the host at port.
func keyEnv(port int) []string { return []string{"HTTPS_PROXY=http://127.0.0.1:" + strconv.Itoa(port)} }

// withKeyEnv is env, without the provider keys (HoldKeys removed them), with what the guest gets in their place and
// for the credentials: the forwarder's URLs and the placeholders. Any of their names env already sets (policy env) is
// dropped, so the guest's env file defines each once.
func withKeyEnv(env []string, ks tool.HeldKeys, creds []driver.Credential) []string {
	add := append(ks.SessionEnv(keyURL), driver.CredentialEnv(creds, keyURL)...)
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(add, func(a string) bool { return strings.HasPrefix(a, name+"=") })
	})
	return append(out, add...)
}

// keyProc is a running forwarder: the directory of its socket, and the write end of its stdin, which emu holds open
// for the session.
type keyProc struct {
	dir   string
	sock  string
	p     proc
	stdin *os.File
	boot  string // the proxy VM boot it runs in (proxyState.bootKey), on the Linux VM route
}

// startKeys starts the forwarder for the plan's held keys and credentials, in its own process group (^C at the
// terminal is the tool's), writes their values to its stdin and waits until it listens. The socket's directory is a
// fresh 0700 one under EMU_TMP named for this process, so a sweep removes it if emu is killed; the forwarder itself
// exits at its stdin's end of input and removes its socket.
func (s *session) startKeys(ctx context.Context) error {
	ks, creds := s.p.keys, s.p.creds
	if len(ks) == 0 && len(creds) == 0 {
		return nil
	}
	if s.d.plat.linux {
		return s.startKeysVM(ctx)
	}
	if err := s.d.checkKeyproxy(ctx); err != nil {
		return err
	}
	// "keys" is one of config's temp kinds, which SweepTemp removes once this process is gone.
	dir, err := s.d.c.MkTemp(config.TempKeys, 0o700)
	if err != nil {
		return err
	}
	kp := &keyProc{dir: dir}
	s.keys = kp // from here on teardown removes dir
	if kp.sock, err = keySocket(dir); err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	started, stderr := make(chan struct{}), &tailWriter{w: io.Discard}
	p, err := s.d.fx.start.start(procSpec{ctx: ctx, name: s.d.keyproxyExe(), args: keyArgs(ks, creds, kp.sock), env: keyEnv(s.p.keysPort),
		io: cmdIO{stdin: r, stdout: &startLine{ch: started}, stderr: stderr}, setpgid: true})
	_ = r.Close()
	if err != nil {
		_ = w.Close()
		return fmt.Errorf("starting the key forwarder %s (just build makes it beside emu): %w", s.d.keyproxyExe(), err)
	}
	kp.p, kp.stdin = p, w
	// A failed write means the forwarder has already gone; the wait below reports why.
	_, werr := io.WriteString(w, ks.Stdin()+driver.CredentialStdin(creds))
	select {
	case <-started:
	case <-p.done():
	case <-s.d.fx.clk.after(keyStartTimeout):
	case <-ctx.Done():
		return ctx.Err()
	}
	switch {
	case isClosed(started): // also when it listened as the wait ran out
		return werr
	case exited(p):
		return sys.Errorf("the key forwarder exited (status %d) before it listened: %s", p.status(),
			sys.Sanitize(strings.TrimSpace(stderr.String())))
	}
	return sys.Errorf("the key forwarder did not listen within %s", keyStartTimeout)
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// stopKeys ends the forwarder: closing its stdin makes it exit and remove its socket; SIGKILL follows when it
// lingers. Its directory goes with it.
func (s *session) stopKeys() {
	kp := s.keys
	if kp == nil {
		return
	}
	s.keys = nil
	if kp.stdin != nil {
		_ = kp.stdin.Close()
	}
	if kp.p != nil {
		select {
		case <-kp.p.done():
		case <-s.d.fx.clk.after(5 * time.Second):
			if !exited(kp.p) {
				_ = kp.p.signal(syscall.SIGKILL)
				<-kp.p.done()
			}
		}
	}
	if err := os.RemoveAll(kp.dir); err != nil {
		fmt.Fprintf(os.Stderr, "emu: cannot delete %s: %v\n", kp.dir, err)
	}
}
