package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"syscall"

	"github.com/jpease/emu/internal/sys"
)

// hostKeyAlias is the name the pinned host key carries in known_hosts. Every clone of the base image has the base's
// host key, and a macOS clone's address is whatever DHCP lease its MAC gets, so the pin names the image, not an address.
const hostKeyAlias = "emu-vm-golden"

// sshPath is the system client: a PATH lookup could pick up another build or a wrapper.
const sshPath = "/usr/bin/ssh"

// sudoPath runs vm-pf as root, always with -n.
const sudoPath = "/usr/bin/sudo"

// login is a guest account and the host-side private key that opens it.
type login struct {
	user string
	key  string
}

// sshMode is what one ssh connection carries beyond a command without a terminal.
type sshMode struct {
	tty     bool     // -tt: a terminal for the session's tool, which ssh resizes and puts in raw mode
	forward string   // -N -R forward: the session's proxy tunnel, which runs no command and forwards only this
	keys    string   // a second -R on forward's tunnel: the guest's port of the session's key forwarder
	mcp     string   // a further -R on forward's tunnel: the guest's port of the session's MCP gateway
	goproxy string   // a further -R on forward's tunnel: the guest's port of the Go module proxy (dev only)
	mirror  string   // a further -R on forward's tunnel: the guest's port of the image route, a Docker engine's mirror
	publish []string // -L forwards on forward's tunnel: the session's published ports, host to guest
	// local are -L forwards from owner-only Unix sockets on the host to the guest's loopback ports or Unix sockets: the
	// proxy VM's relay (proxyvm.go), which runs no command, and a sidecar's, which runs its container (D-463). A socket
	// left by an earlier ssh is replaced, and each is made mode 600.
	local []string
	// remote are -R forwards beside local's: the proxy VM's DNS answers (proxyvm_dns.go).
	remote []string
	// password logs in with the password that the guest's askpass program prints, not with l.key.
	password bool
	mux      string // the control socket of a shared connection to this login (sshMux): the command rides it, or starts it
	muxExit  bool   // with mux: ask that connection to exit (-O exit) instead of running a command
	via      string // the ProxyCommand that hands ssh a connection to a Linux guest (sshVia); "" for a guest at an address
}

// sshArgs is the argument list of every ssh emu runs to a guest (docs/design/vm-driver.md 5.8): the owner's
// ~/.ssh/config and ssh-agent never apply, the host key must match the pinned known_hosts file under hostKeyAlias,
// and nothing prompts. The zero mode forwards nothing and allocates no terminal; m.tty asks for one, and only
// m.forward's tunnel forwards, then nothing but that one port out (and m.keys's, m.mcp's, m.goproxy's and m.mirror's
// to the key forwarder, the MCP gateway, the Go module proxy and its image route) and m.publish's ports in. remote is
// one shell command line, as remoteCommand builds it; a tunnel takes none. m.mux runs the command on a shared
// connection (sshMux) and, with m.muxExit, asks that connection to exit; the connection's login is the one of the
// first call that made it, so a socket is only ever named with the login it was made for.
func sshArgs(l login, knownHosts, host string, m sshMode, remote string) []string {
	a := []string{
		"-F", "/dev/null",
		"-i", l.key,
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityAgent=none",
		"-o", `UserKnownHostsFile="` + knownHosts + `"`,
		"-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "HostKeyAlias=" + hostKeyAlias,
		"-o", "HostKeyAlgorithms=ssh-ed25519", // the only key type hostKeyLine pins; any other is refused, not negotiated
		"-o", "CheckHostIP=no",
		"-o", "UpdateHostKeys=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "ConnectTimeout=5",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=4",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "ExitOnForwardFailure=yes",
	}
	if m.password {
		a = append(a, "-o", "BatchMode=no", "-o", "PasswordAuthentication=yes", "-o", "PubkeyAuthentication=no", "-o", "NumberOfPasswordPrompts=1")
	} else {
		a = append(a, "-o", "BatchMode=yes", "-o", "PasswordAuthentication=no")
	}
	if m.mux != "" {
		a = append(a, "-o", "ControlMaster=auto", "-o", "ControlPersist="+muxPersist, "-o", `ControlPath="`+m.mux+`"`)
	} else {
		a = append(a, "-o", "ControlMaster=no", "-o", "ControlPath=none")
	}
	a = append(a, "-o", "PermitLocalCommand=no")
	if m.muxExit {
		a = append(a, "-O", "exit")
	}
	a = append(a, m.forwardArgs(remote)...)
	if m.via != "" {
		a = append(a, "-o", "ProxyUseFdpass=yes", "-o", "ProxyCommand="+m.via)
	}
	a = append(a, "-l", l.user, "--", host)
	if m.forward != "" || m.muxExit || (len(m.local) > 0 && remote == "") {
		return a
	}
	return append(a, remote)
}

// forwardArgs are the arguments of what m's connection forwards and whether it gets a terminal: the relay's or a
// sidecar's local forwards, a session tunnel's remote forwards, or none.
func (m sshMode) forwardArgs(remote string) []string {
	var a []string
	switch {
	case len(m.local) > 0:
		a = append(a, "-o", "StreamLocalBindUnlink=yes", "-o", "StreamLocalBindMask=0177", "-T")
		if remote == "" {
			a = append(a, "-N")
		}
		for _, f := range m.local {
			a = append(a, "-L", f)
		}
		for _, f := range m.remote {
			a = append(a, "-R", f)
		}
	case m.forward != "":
		a = append(a, "-N", "-T", "-R", m.forward)
		for _, r := range []string{m.keys, m.mcp, m.goproxy, m.mirror} {
			if r != "" {
				a = append(a, "-R", r)
			}
		}
		for _, f := range m.publish {
			a = append(a, "-L", f)
		}
	case m.tty:
		// LogLevel ERROR drops ssh's "Connection to ADDR closed." at the end of every session.
		a = append(a, "-o", "ClearAllForwardings=yes", "-o", "LogLevel=ERROR", "-tt")
	default:
		a = append(a, "-o", "ClearAllForwardings=yes", "-T")
	}
	return a
}

// remoteCommand joins words into the command line ssh hands to the guest account's shell, each quoted as one word.
func remoteCommand(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = sys.ShellQuote(w)
	}
	return strings.Join(q, " ")
}

// cmdIO is where a host program reads and writes. A nil Stdout or Stderr goes to emu's stderr, so the guest's
// progress shows; a nil Stdin is empty.
type cmdIO struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	env            []string // an ssh's variables beyond sshEnv's
}

// runner runs a host program to completion. The tests replace it, so nothing in them needs a VM or a network.
type runner interface {
	run(ctx context.Context, name string, args []string, io cmdIO) error
}

// execRunner runs ssh and sudo in a process group of their own, so a terminal's ^C to emu's group does not end an export
// or a vm-pf call. ctx still ends them.
type execRunner struct{}

func (execRunner) run(ctx context.Context, name string, args []string, c cmdIO) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if name == sshPath {
		cmd.Env = append(sshEnv(), c.env...)
	}
	if name == sshPath || name == sudoPath {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.stdin, c.stdout, c.stderr
	// Output goes above a status line when one is showing (sys.Stderr), not through it.
	if cmd.Stdout == nil {
		cmd.Stdout = sys.Stderr()
	}
	if cmd.Stderr == nil {
		cmd.Stderr = sys.Stderr()
	}
	return sys.RunCmd(ctx, cmd)
}

// guest is one booted VM, reached over ssh with the pinned host key: a macOS guest at host, its lease address, a Linux
// guest through via (sshVia), where host only names it in messages.
type guest struct {
	r     runner
	host  string
	via   string
	known string
	// askpass is the program that prints the password of a base image being set up (askpass, golden_setup.go), whose
	// admin has no key yet; "" logs in with the login's key.
	askpass string
	mux     *sshMux // the shared connections of the steps that run on it; nil: every call opens its own
}

// guestPrefix starts every line of a guest's output that emu shows, so it cannot pass for emu's own.
const guestPrefix = "guest: "

// ssh runs remote as l. What the guest prints where the caller gave no writer is session-controlled text: it reaches
// the owner's terminal a line at a time through sys.Sanitize, after guestPrefix. Only the tool's own ssh, which is not
// run here, keeps the raw terminal. A provisioning run (logRunner) takes the unrouted output itself, into its log,
// whose tail it prints sanitized.
func (g guest) ssh(ctx context.Context, l login, remote string, c cmdIO) error {
	_, logged := g.r.(logRunner)
	for _, w := range []*io.Writer{&c.stdout, &c.stderr} {
		if *w == nil && !logged {
			ls := &sys.LineSanitizer{W: sys.Stderr(), Prefix: guestPrefix}
			defer ls.Flush()
			*w = ls
		}
	}
	if g.askpass != "" {
		c.env = append(c.env, "SSH_ASKPASS="+g.askpass, "SSH_ASKPASS_REQUIRE=force")
	}
	return g.r.run(ctx, sshPath, g.args(l, sshMode{mux: g.mux.socket(l)}, remote), c)
}

// args is the ssh argument list for one connection to the guest.
func (g guest) args(l login, m sshMode, remote string) []string {
	m.via, m.password = g.via, g.askpass != ""
	return sshArgs(l, g.known, g.host, m, remote)
}

// Limits on what the host keeps of one guest command's stdout. The guest's account is the agent's, so its output is
// agent-controlled: a command that prints more is stopped and fails. Both are proposals, not measured.
const (
	guestOutputLimit  = 1 << 20  // a version, a size, a UDID, a runtime list
	statusOutputLimit = 16 << 20 // the status probe's report
)

// errGuestOutputCap is capture's error for a command that wrote more than its limit.
var errGuestOutputCap = errors.New("guest output over its limit")

// capture runs remote with stdin and returns its stdout, held up to limit bytes: a command that writes more is
// stopped and capture returns errGuestOutputCap.
func (g guest) capture(ctx context.Context, l login, remote string, stdin io.Reader, limit int) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := &sys.CapBuffer{Left: limit, OnOver: cancel}
	err := g.ssh(ctx, l, remote, cmdIO{stdin: stdin, stdout: out})
	if out.Over {
		return "", errGuestOutputCap
	}
	return string(out.Bytes()), err
}

// output runs remote and returns its stdout, held up to guestOutputLimit bytes.
func (g guest) output(ctx context.Context, l login, remote string) (string, error) {
	return g.capture(ctx, l, remote, nil, guestOutputLimit)
}

// streamFrom runs remote with the stdout of the host program name as its stdin, as a tar pipe would.
func (g guest) streamFrom(ctx context.Context, l login, remote, name string, args []string) error {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := g.r.run(ctx, name, args, cmdIO{stdout: pw})
		pw.CloseWithError(err)
		done <- err
	}()
	err := g.ssh(ctx, l, remote, cmdIO{stdin: pr})
	_ = pr.Close() // unblocks the producer when ssh ended before reading everything; its error is reported below
	if perr := <-done; perr != nil {
		return errors.Join(err, fmt.Errorf("%s: %w", name, perr))
	}
	return err
}

// hostKeyLine reads an ed25519 public key file as the guest's ssh-keygen wrote it ("ssh-ed25519 BASE64 comment") and
// returns the known_hosts line that pins it under hostKeyAlias.
func hostKeyLine(pub string) (string, error) {
	f := strings.Fields(pub)
	if len(f) < 2 || f[0] != "ssh-ed25519" || !base64Key.MatchString(f[1]) {
		return "", fmt.Errorf("not an ed25519 public key: %.80q", pub)
	}
	return hostKeyAlias + " " + f[0] + " " + f[1] + "\n", nil
}

var base64Key = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
