package vm

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// `emu vm open` (#383, DECISIONS D-590) is a session a person drives: a scratch clone of the newest macOS golden
// (open-PID.bundle in vm_dir, which emu reap deletes once its process is gone) in a window, in a session VM slot. It
// is confined as a dev session of the shell class. No repo, workspace, key or MCP server goes in, nothing comes out,
// and the session record gets only its slot line (noteSlot). The clone is deleted however the run ends.

// openPurpose names an emu vm open run in its slot's holder line and its scratch bundle.
const openPurpose = "open"

// automountTag is the virtiofs tag a macOS guest mounts by itself, at /Volumes/My Shared Files.
const automountTag = "com.apple.virtio-fs.automount"

// windowGrace is emu-vm's --grace for a VM in a window, in seconds. The guest answers a shutdown request with a dialog
// and the clone is thrown away, so closing the window stops the VM almost at once.
const windowGrace = "1"

// guestShutdownWait is how long the tunnel may be gone while the VM still runs before emu takes it for lost: a guest
// that is shutting down ends its sshd some seconds before its VM stops.
const guestShutdownWait = time.Minute

// OpenCommand is `emu vm open`.
type OpenCommand struct {
	AllowHosts []string // --allow-host: hosts the VM reaches besides the dev allowlist, for this run
	Admin      bool     // --admin: make the desktop user an administrator of the clone
	Share      string   // --share: a host directory the guest reads, "" for none
	Mem        *sys.Mem // --mem; nil is the policy's
	CPUs       string   // --cpus; "" is the policy's
}

func (o OpenCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	return New(c).open(context.Background(), o, os.Stdout)
}

// open refuses what cannot work before anything boots, then takes a slot, boots the clone, confines it as a session,
// and waits for the VM to end. The --admin password goes to out, which is then a terminal.
func (d *Driver) open(ctx context.Context, o OpenCommand, out io.Writer) error {
	if err := d.canShow(ctx, o); err != nil {
		return err
	}
	p, err := d.openPlan(ctx, o)
	if err != nil {
		return err
	}
	mem, err := d.memCap(p.size, true)
	if err != nil {
		return err
	}
	s := d.newSession(ctx, p)
	defer s.close()
	sl, err := d.plat.slots.sessionSlot(s.ctx, d.fx.clk, d.c.HostStateDir, openPurpose, false, "", mem, d.fx.admit)
	if err != nil {
		return sys.InterruptOr(s.ctx, err)
	}
	noteSlot(d.c, sl, openPurpose)
	s.slot, s.hasSlot = sl, true
	s.startDeadline()
	s.clone = images{dir: p.vmDir}.scratchOf(openPurpose, d.pid)
	password, err := s.startByHand(s.ctx, o.Admin)
	if err == nil {
		s.announce(out, o, password)
		s.untilClosed()
	}
	return s.endByHand(err)
}

// canShow refuses a run whose window cannot open, or whose --admin password would not reach a terminal.
func (d *Driver) canShow(ctx context.Context, o OpenCommand) error {
	if o.Admin && !d.fx.tty() {
		return sys.Errorf("--admin prints a password, so emu vm open needs a terminal for it")
	}
	// A failed question is left to emu-vm, which fails on its own when it cannot open the window.
	if name, err := hostOutput(ctx, d.fx.r, "/bin/launchctl", "managername"); err == nil && name != "Aqua" {
		return sys.Errorf("a window cannot open here: this is not a desktop session (launchd's %s)\n  run it from a terminal on the Mac's desktop", name)
	}
	return nil
}

// endByHand tears the run down and is what the command returns: start is why the VM did not open, nil when it did.
func (s *session) endByHand(start error) error {
	// Read before the teardown, which stops the VM itself.
	ownRC := -1
	if s.vm != nil && s.vm.exited() {
		ownRC = s.vm.rc()
	}
	s.teardown(context.WithoutCancel(s.ctx), false)
	if start != nil && s.tunnelStderr != nil {
		// teardown stops watchEgress without releasing the closing line it holds, so a start that failed with the
		// tunnel up (its self-check) releases it here.
		s.tunnelStderr.release()
	}
	if !exists(s.clone) {
		sys.Info("deleted the clone")
	}
	switch {
	case s.egressLost.Load():
		return sys.ExitError{Code: exitEgressLost}
	case s.belowFloor() || ownRC == vmFloor:
		return sys.Errorf("the VM was stopped: vm_dir's volume went below its free-space floor of %s", s.p.floor)
	case start != nil:
		return sys.InterruptOr(s.ctx, start)
	case ownRC > 0 && ownRC != vmForced && ownRC != vmDeadline:
		return sys.ExitError{Code: 1} // teardown said the status
	}
	return nil
}

// openPlan checks o and decides the boot: the newest golden, the sizes and limits of the policy's global keys (no
// [repo] table applies), the dev profile of the shell class and the run's own hosts.
func (d *Driver) openPlan(ctx context.Context, o OpenCommand) (sessionPlan, error) {
	hosts, err := policy.ParseRepoHosts("--allow-host", o.AllowHosts)
	if err != nil {
		return sessionPlan{}, err
	}
	window := []string{"--gui", "--grace", windowGrace}
	if o.Share != "" {
		dir, err := shareDir(o.Share)
		if err != nil {
			return sessionPlan{}, err
		}
		window = append(window, "--share", automountTag+"="+dir+":ro")
	}
	pol, err := policy.Load(d.c)
	if err != nil {
		return sessionPlan{}, err
	}
	limits := driver.RunOptions{Timeout: driver.DefaultTimeout, MinFree: sys.DefaultMinFree}
	pol.Apply(&limits, "", d.Defaults())
	size, err := vmSizeFor(d.c, driver.RunOptions{Mem: o.Mem, CPUs: o.CPUs, Given: map[string]bool{"--mem": o.Mem != nil, "--cpus": o.CPUs != ""}}, "")
	if err != nil {
		return sessionPlan{}, err
	}
	vmDir, err := d.vmDir()
	if err != nil {
		return sessionPlan{}, err
	}
	if why := d.notSetUp(vmDir); why != "" {
		return sessionPlan{}, sys.Refuse("the macOS VM route is not set up: "+why, "emu vm doctor")
	}
	if err := d.doctor(ctx, repo.Path{}, limits.MinFree); err != nil {
		return sessionPlan{}, err
	}
	p, err := d.runBase(repo.Slug{}, "", "")
	if err != nil {
		return sessionPlan{}, err
	}
	if p.admin, err = d.goldenAdmin(p.golden); err != nil {
		return sessionPlan{}, err
	}
	p.size, p.hosts, p.window = size, hosts, window
	p.allowed = slices.Concat(limits.AllowLLM, limits.AllowDev, hosts)
	p.timeout, p.floor = limits.Timeout, limits.MinFree
	p.net = proxy.NetDev
	d.planEgress(&p, tool.ToolShell)
	return p, nil
}

// shareDir is --share's DIR as emu-vm is given it: an existing directory with its symlinks resolved, and not a .git
// directory, which --include refuses too. As with --include, a name on home_seed's deny list only warns: the share is
// the owner's explicit choice.
func shareDir(arg string) (string, error) {
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", sys.Errorf("--share: %s: %v", abs, err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", sys.Errorf("--share: %s is not a directory", dir)
	}
	for _, name := range strings.Split(dir, string(filepath.Separator)) {
		if strings.EqualFold(name, ".git") {
			return "", sys.Errorf("--share: %s is a .git directory or inside one", dir)
		}
	}
	denied, why := dir, homeseed.DeniedName(dir)
	if why == "" {
		var rel string
		if rel, why, err = homeseed.DeniedBelow(dir); err != nil {
			return "", sys.Errorf("--share: %s: %v", dir, err)
		}
		denied = filepath.Join(dir, rel)
	}
	if why != "" {
		sys.Warn("the VM can read %s: %s", denied, why)
	}
	return dir, nil
}

// startByHand boots the clone and confines it in a session's order, and with admin makes the desktop user an
// administrator once the self-check has passed, returning its password.
func (s *session) startByHand(ctx context.Context, admin bool) (string, error) {
	s.watchProxyVM()
	if err := s.boot(ctx, "", openPurpose, false); err != nil {
		return "", err
	}
	if err := sys.InSpan(ctx, "proxy.slot-hosts", s.slotHosts); err != nil {
		return "", err
	}
	if err := s.openTunnel(ctx); err != nil {
		return "", err
	}
	s.watchEgress()
	if err := sys.InSpan(ctx, "self-check", s.selfCheck, sys.WaitsOn(s.tunnelUp.ID())); err != nil {
		return "", err
	}
	if !admin {
		return "", nil
	}
	return s.makeAdmin(ctx)
}

// makeAdminScript runs as root in the guest with the new password on its standard input. The desktop logs agent in at
// boot with the password in /etc/kcpassword (provision.sh's agent_login), which unlocks or creates its login keychain,
// so the script first waits for that login. It decodes the old password, changes the account's with it (which also
// works for an account holding a SecureToken) and then the keychain's. The keychain is changed in agent's desktop
// session (launchctl asuser): changed from outside it, the desktop's securityd refuses both passwords. dscl and
// security take passwords as arguments; the only account that runs processes in this throwaway clone is agent, whose
// passwords these are. /etc/kcpassword keeps the old one: it is read at boot, and a restart ends the run. The last
// commands are the proof, asked of the guest: agent is in the admin group, the keychain in the desktop session and
// sudo take the new password.
const makeAdminScript = `set -eu
cd /
IFS= read -r new
kc=/Users/agent/Library/Keychains/login.keychain-db
for _ in {1..60}; do
  [ "$(stat -f %Su /dev/console)" = agent ] && [ -f "$kc" ] && break
  sleep 1
done
key=(125 137 82 35 210 188 221 234 163 185 31)
old='' i=0
for b in $(od -An -v -tu1 /etc/kcpassword); do
  c=$((b ^ key[i % 11]))
  [ "$c" -ne 0 ] || break
  old=$old$(printf '%b' "$(printf '\\0%03o' "$c")")
  i=$((i + 1))
done
keychain() { launchctl asuser "$(id -u agent)" sudo -u agent -H security set-keychain-password -o "$1" -p "$2" "$kc"; }
dscl . -passwd /Users/agent "$old" "$new"
if [ -f "$kc" ]; then keychain "$old" "$new"; keychain "$new" "$new"; fi
dseditgroup -o edit -a agent -t user admin
dseditgroup -o checkmember -m agent admin >/dev/null
printf '%s\n' "$new" | sudo -u agent -H sudo -k -S -p '' /usr/bin/true`

// makeAdmin makes the desktop user an administrator of this clone over the admin's login and returns its new password,
// which is sent on the script's standard input and kept nowhere on the host.
func (s *session) makeAdmin(ctx context.Context) (string, error) {
	password, err := newHandPassword()
	if err != nil {
		return "", err
	}
	err = s.g.ssh(ctx, s.p.admin, remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", makeAdminScript),
		cmdIO{stdin: strings.NewReader(password + "\n")})
	if err != nil {
		return "", sys.Errorf("agent could not be made an administrator of the clone (see above): %v", err)
	}
	return password, nil
}

// handAlphabet leaves out the characters that are read as one another (0 and o, 1, l and i): the password is typed by
// hand into the guest's dialogs.
const handAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// newHandPassword is twelve random handAlphabet (59 bits) in groups of four.
func newHandPassword() (string, error) {
	var b strings.Builder
	for i := range 12 {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(handAlphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(handAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// announce says what opened, what it reaches and how to end it, and writes the --admin password to out.
func (s *session) announce(out io.Writer, o OpenCommand, password string) {
	said := []string{"opened a throwaway clone of " + filepath.Base(s.p.golden) + " in a window",
		"it reaches the dev allowlist through emu's proxy"}
	if len(s.p.hosts) > 0 {
		names := make([]string, len(s.p.hosts))
		for i, h := range s.p.hosts {
			names[i] = string(h)
		}
		said = append(said, "also allowed for this run: "+strings.Join(names, ", "))
	}
	if o.Share != "" {
		said = append(said, "the shared directory is read-only, in /Volumes/My Shared Files")
	}
	said = append(said, "close the window, press ^C here or shut the guest down to end it",
		"the clone is then deleted", "refused requests are listed by:\n"+sys.TryLine("emu denied --all"))
	sys.Info("%s", strings.Join(said, "\n  "))
	if password != "" {
		_, _ = fmt.Fprintf(out, "agent is an administrator of this clone; its password: %s\n", password)
	}
}

// untilClosed waits until the VM ends by itself (the window closed, the guest shut down), the --timeout deadline, or
// the session's cancellation: a signal, the disk floor or lost egress.
func (s *session) untilClosed() {
	select {
	case <-s.vm.p.done():
	case <-s.ctx.Done():
	case <-s.d.fx.clk.after(s.p.deadline.Sub(s.d.fx.clk.now())):
		sys.Info("timeout reached (%s); ending the VM", s.p.timeout)
	}
}

// closingLineMax bounds the unfinished line a closingLine holds back: a longer one passes through as it comes.
const closingLineMax = 4 << 10

// closingLinePrefix and closingLineSuffix frame the line ssh prints when the guest it tunnels to closes the tunnel.
const (
	closingLinePrefix = "Connection to "
	closingLineSuffix = " closed by remote host."
)

// closingLine is the stderr of a window's tunnel ssh. A guest shut down from inside ends the tunnel with a closing line
// that says nothing the person needs, so it is held back until release, which watchEgress calls only when the tunnel
// is lost while the VM runs. Every other whole line passes at once; an unfinished one waits for its newline.
type closingLine struct {
	w       io.Writer
	mu      sync.Mutex // Write runs on the copying goroutine of the tunnel, release on watchEgress's
	partial []byte     // the unfinished line, at most closingLineMax bytes
	passing bool       // the unfinished line is past closingLineMax: its rest passes as it comes
	kept    []byte     // the closing lines, held back
}

// Write passes on the whole lines of p as they complete and holds back the closing lines.
func (c *closingLine) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for n < len(p) {
		seg := p[n:]
		if i := bytes.IndexByte(seg, '\n'); i >= 0 {
			seg = seg[:i+1]
		}
		if err := c.add(seg); err != nil {
			return n, err
		}
		n += len(seg)
	}
	return n, nil
}

// add takes the next segment of the output: a line up to and including its newline, or the rest of a line that has
// none yet.
func (c *closingLine) add(seg []byte) error {
	complete := seg[len(seg)-1] == '\n'
	if c.passing || len(c.partial)+len(seg) > closingLineMax {
		if len(c.partial) > 0 {
			if _, err := c.w.Write(c.partial); err != nil {
				return err
			}
			c.partial = c.partial[:0]
		}
		c.passing = !complete
		_, err := c.w.Write(seg)
		return err
	}
	c.partial = append(c.partial, seg...)
	if !complete {
		return nil
	}
	line := c.partial
	c.partial = c.partial[:0]
	if isClosingLine(line) {
		c.kept = append(c.kept, line...)
		return nil
	}
	_, err := c.w.Write(line)
	return err
}

// release writes out the held closing lines, then the unfinished line. A failed write has nowhere to be reported, as
// emu's stderr has none, so it is dropped.
func (c *closingLine) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := append(c.kept, c.partial...)
	c.kept, c.partial = nil, nil
	if len(out) > 0 {
		_, _ = c.w.Write(out)
	}
}

// isClosingLine reports whether line, a whole line of ssh's output, is the closing line of a closed tunnel.
func isClosingLine(line []byte) bool {
	line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
	return bytes.HasPrefix(line, []byte(closingLinePrefix)) && bytes.HasSuffix(line, []byte(closingLineSuffix))
}
