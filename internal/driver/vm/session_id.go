package vm

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// The per-boot session identity (DECISIONS D-078, #187). Every clone has the same host key and authorized keys, so ssh
// alone does not say which VM answers; a guest with root might answer ARP for another NIC. emu gives each boot of a
// session clone 32 random bytes over a read-only virtiofs share only that VM has, and before it sends the guest
// anything it has the guest's root mount the share and print them (provision.sh session-id-read, over the admin's login). A boot-time daemon cannot do
// it: macOS's privacy controls deny a launchd job reading a virtiofs share. The same command replaces the clone's host
// key with a fresh one and prints its public half after the token (#344); emu pins it in the clone's own known_hosts
// (cloneKnown) and every later ssh of the boot uses that file, so a guest that takes over the address after the check
// fails host-key verification instead of receiving the session.
const (
	sessionIDTag  = "emu-id" // the share's virtiofs tag, which provision.sh mounts
	sessionIDName = "token"  // the token's file in the share
	// sessionIDWait bounds the reading of the identity once ssh answers, for a guest still finishing its boot.
	sessionIDWait = 60 * time.Second
	// sessionIDMarker is the suffix of the sidecar beside a golden in vm_dir saying its provision.sh reads the
	// identity and replaces the host key with it. Goldens without it (an older provision.sh, or the earlier
	// LaunchDaemon, which never worked) are refused: sessions boot the newest golden whatever its digest, and such a
	// golden would only fail its first boot.
	sessionIDMarker = ".session-host-key"
)

// readSessionID is the guest command, run as the admin, that prints the identity from the share, then the boot's
// new host key.
var readSessionID = asRoot("session-id-read")

// cloneKnown is the known_hosts file in a session clone's bundle that pins the host key its guest made at the
// identity check. It lives as long as the clone: a recovery boot of a leftover clone finds the same key there. A clone
// whose guest swapped its key before emu wrote the pin has no such file and no started record either (#371): it is
// deleted, never booted.
func cloneKnown(clone string) string { return filepath.Join(clone, "known_hosts") }

// cloneAdminFile is the file in a macOS session clone's bundle that names the admin account its identity check logged
// in as. The account is the clone's golden's: a base image made since may name its admin otherwise (D-790).
func cloneAdminFile(clone string) string { return filepath.Join(clone, "admin-user") }

// cloneAdmin is admin with the account name clone records, for a clone that runs or is left over. A clone without a
// record keeps admin's.
func cloneAdmin(clone string, admin login) login {
	if b, err := os.ReadFile(cloneAdminFile(clone)); err == nil {
		if name := strings.TrimSpace(string(b)); ownerName.MatchString(name) {
			admin.user = name
		}
	}
	return admin
}

// sessionID is one boot's identity: the token, and the 0700 host directory the VM gets as its emu-id share.
type sessionID struct{ dir, token string }

// newSessionToken is a fresh identity's token: 32 random bytes in hex.
func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// newSessionID makes a fresh identity in a new directory under $EMU_TMP. The caller removes it with remove.
func newSessionID(c *config.Config) (sessionID, error) {
	token, err := newSessionToken()
	if err != nil {
		return sessionID{}, err
	}
	dir, err := c.MkTemp(config.TempVMID, 0o700)
	if err != nil {
		return sessionID{}, err
	}
	id := sessionID{dir: dir, token: token}
	// 0644 in a 0700 directory: no host account but the owner reaches it, and the guest's root reads it.
	if err := os.WriteFile(filepath.Join(dir, sessionIDName), []byte(id.token+"\n"), 0o644); err != nil {
		id.remove()
		return sessionID{}, err
	}
	return id, nil
}

// share is emu-vm run's flags giving the VM the identity's directory, read-only.
func (id sessionID) share() []string { return []string{"--share", sessionIDTag + "=" + id.dir + ":ro"} }

// remove deletes the host directory; the guest keeps its copy for the boot.
func (id sessionID) remove() {
	if id.dir == "" {
		return
	}
	if err := os.RemoveAll(id.dir); err != nil {
		sys.Warn("cannot delete %s: %v", id.dir, err)
	}
}

// hasSessionID reports whether the golden at path was provisioned with the identity daemon.
func hasSessionID(golden string) bool { return exists(golden + sessionIDMarker) }

// checkSessionIDGolden refuses a golden published before the identity daemon.
func checkSessionIDGolden(golden string) error {
	if hasSessionID(golden) {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("%s is too old: its guest cannot prove which VM answers; no session starts", filepath.Base(golden)),
		"emu vm golden provision")
}

// verifySessionID has the guest g print its share's identity over l's login (the admin's: it needs root) and compares
// it in constant time with want, retrying for up to limit while the read fails. A different identity refuses at once:
// the guest that answered was booted with another share, so it is another VM. Nothing has been sent to it yet. On a
// match it pins the host key the guest printed after the identity in known and returns g with that pin, which every
// later connection of the boot must use: the guest presents that key from the next connection on. The same command sets
// the guest's clock first (D-770).
func verifySessionID(ctx context.Context, fx effects, g guest, l login, p *vmProc, want, known string, limit time.Duration) (_ guest, err error) {
	ctx, poll := sys.StartPoll(ctx, "session.id.verify")
	defer func() { poll.End(err) }()
	deadline := fx.clk.now().Add(limit)
	var last string
	for {
		if p.exited() {
			return guest{}, fmt.Errorf("emu-vm exited (status %d) before the guest reported its session identity", p.rc())
		}
		poll.Probe()
		now, _ := fx.clk.clocks()
		out, err := g.output(ctx, l, macLayout.withClock(now, readSessionID))
		got, rest, _ := strings.Cut(strings.TrimSpace(out), "\n")
		got = strings.TrimSpace(got)
		match := err == nil && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
		poll.Probed(match)
		switch {
		case match:
			return startSession(ctx, fx.clk, g, l, &macLayout, rest, known)
		case err == nil && got != "":
			return guest{}, sys.Errorf("session refused, nothing sent: another VM answers at %s", g.host)
		case ctx.Err() != nil:
			return guest{}, ctx.Err()
		case err != nil:
			last = err.Error()
		default:
			last = "it printed nothing"
		}
		if fx.clk.now().After(deadline) {
			return guest{}, sys.Errorf("session refused, nothing sent: %s reported no session identity\n  %s share, waited %s (%s)\n  if it persists: emu vm golden provision\n%s",
				g.host, sessionIDTag, limit, last, sys.TryLine("emu vm doctor"))
		}
		select {
		case <-ctx.Done():
			return guest{}, ctx.Err()
		case <-fx.clk.after(2 * time.Second):
		}
	}
}

// linuxSessionID is the Linux guest's identity command (D-393), for its admin: guest.sh session-id as root reads this
// boot's identity on its stdin, records it in /run/emu/session-id, replaces the host key every clone of the golden
// shares with a fresh one and prints its public key.
var linuxSessionID = remoteCommand("/usr/bin/sudo", "-n", guestLinuxTool, "session-id")

// giveSessionID gives the Linux guest g this boot's identity token over l's login (the admin's: it needs root) and pins
// in known the host key the guest made for it, returning g with that pin (D-393). It retries for up to limit while ssh
// itself fails (status 255): the guest may still be finishing its boot. Any other failure refuses at once: guest.sh
// refuses an identity when the guest already holds another one. That it is this VM's guest is known from the socket the
// connection came through (D-565); the fresh key, which no other clone has, pins the rest of the boot to it (#344). The
// same command sets the guest's clock first (D-770).
func giveSessionID(ctx context.Context, fx effects, g guest, l login, p *vmProc, token, known string, limit time.Duration) (_ guest, err error) {
	ctx, poll := sys.StartPoll(ctx, "session.id.give")
	defer func() { poll.End(err) }()
	deadline := fx.clk.now().Add(limit)
	var last string
	for {
		if p.exited() {
			return guest{}, fmt.Errorf("emu-vm exited (status %d) before the guest took its session identity", p.rc())
		}
		poll.Probe()
		// The guest writes both: what is kept of either is capped, and a guest that writes more is refused.
		cctx, cancel := context.WithCancel(ctx)
		out := &sys.CapBuffer{Left: sshProbeStdoutLimit, OnOver: cancel}
		stderr := &sys.CapBuffer{Left: sshProbeStderrLimit, OnOver: cancel}
		now, _ := fx.clk.clocks()
		err := g.ssh(cctx, l, linuxLayout.withClock(now, linuxSessionID), cmdIO{stdin: strings.NewReader(token + "\n"), stdout: out, stderr: stderr})
		cancel()
		why := strings.TrimSpace(sys.Sanitize(string(stderr.Bytes())))
		poll.Probed(err == nil)
		switch rc := statusOf(err); {
		case out.Over || stderr.Over:
			return guest{}, sys.Errorf("session refused, nothing sent: %s answered with more than a host key", g.host)
		case err == nil:
			return startSession(ctx, fx.clk, g, l, &linuxLayout, string(out.Bytes()), known)
		case ctx.Err() != nil:
			return guest{}, ctx.Err()
		case rc != 255:
			return guest{}, sys.Errorf("session refused, nothing sent: %s rejected the session identity\n  exit status %d: %s",
				g.host, rc, why)
		default:
			last = why
		}
		if fx.clk.now().After(deadline) {
			return guest{}, sys.Errorf("session refused, nothing sent: %s took no session identity\n  waited %s (%s)\n  if it persists, make a new golden:\n%s",
				g.host, limit, last, sys.TryLine("emu vm golden linux"))
		}
		select {
		case <-ctx.Done():
			return guest{}, ctx.Err()
		case <-fx.clk.after(2 * time.Second):
		}
	}
}

// startSession ends an identity check, whose command printed the guest's new host key and then its time: it pins the key
// in known and settles the clock over l's login. It returns g with that pin.
func startSession(ctx context.Context, clk clock, g guest, l login, lay *layout, printed, known string) (guest, error) {
	key, at, _ := strings.Cut(strings.TrimSpace(printed), "\n")
	g, err := pinSessionKey(g, key, known)
	if err != nil {
		return guest{}, err
	}
	off, err := clockOffset(at, clk)
	if err != nil {
		return guest{}, err
	}
	return g, startClock(ctx, clk, g, l, lay, off)
}

// pinSessionKey writes the known_hosts line of pub, the host key the guest made at its identity check, to known and
// returns g pinned to it. A guest that proved its identity but printed no key runs a provision.sh older than #344.
func pinSessionKey(g guest, pub, known string) (guest, error) {
	line, err := hostKeyLine(pub)
	if err != nil {
		return guest{}, sys.Errorf("session refused, nothing sent: %s reported no new host key (%v)\n%s", g.host, err, sys.TryLine("emu vm golden provision"))
	}
	if err := config.WriteAtomic(known, []byte(line), 0o600); err != nil {
		return guest{}, err
	}
	g.known = known
	return g, nil
}
