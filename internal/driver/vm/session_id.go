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

// sessionID is one boot's identity: the token, and the 0700 host directory the VM gets as its emu-id share.
type sessionID struct{ dir, token string }

// newSessionID makes a fresh identity in a new directory under $EMU_TMP. The caller removes it with remove.
func newSessionID(c *config.Config) (sessionID, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return sessionID{}, err
	}
	dir, err := c.MkTemp(config.TempVMID, 0o700)
	if err != nil {
		return sessionID{}, err
	}
	id := sessionID{dir: dir, token: hex.EncodeToString(b)}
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
		fmt.Fprintf(os.Stderr, "emu: cannot delete %s: %v\n", id.dir, err)
	}
}

// hasSessionID reports whether the golden at path was provisioned with the identity daemon.
func hasSessionID(golden string) bool { return exists(golden + sessionIDMarker) }

// checkSessionIDGolden refuses a golden published before the identity daemon.
func checkSessionIDGolden(golden string) error {
	if hasSessionID(golden) {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("%s predates the per-session identity and host key: its guest cannot prove which VM answers, so no session starts in it; provision a new golden", filepath.Base(golden)),
		"emu vm golden provision")
}

// verifySessionID has the guest g print its share's identity over l's login (the admin's: it needs root) and compares
// it in constant time with want, retrying for up to limit while the read fails. A different identity refuses at once:
// the guest that answered was booted with another share, so it is another VM. Nothing has been sent to it yet. On a
// match it pins the host key the guest printed after the identity in known and returns g with that pin, which every
// later connection of the boot must use: the guest presents that key from the next connection on.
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
		out, err := g.output(ctx, l, readSessionID)
		got, key, _ := strings.Cut(strings.TrimSpace(out), "\n")
		got = strings.TrimSpace(got)
		match := err == nil && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
		poll.Probed(match)
		switch {
		case match:
			return pinSessionKey(g, key, known)
		case err == nil && got != "":
			return guest{}, sys.Errorf("the guest at %s holds another session identity than the one emu gave this VM: another VM answers for this slot's address; nothing was sent to it and the session is refused", g.host)
		case ctx.Err() != nil:
			return guest{}, ctx.Err()
		case err != nil:
			last = err.Error()
		default:
			last = "it printed nothing"
		}
		if fx.clk.now().After(deadline) {
			return guest{}, sys.Errorf("the guest at %s did not report this boot's session identity (its %s share) within %s (%s): nothing was sent to it and the session is refused; if this persists, run emu vm doctor, then emu vm golden provision",
				g.host, sessionIDTag, limit, last)
		}
		select {
		case <-ctx.Done():
			return guest{}, ctx.Err()
		case <-fx.clk.after(2 * time.Second):
		}
	}
}

// pinSessionKey writes the known_hosts line of pub, the host key the guest made at its identity check, to known and
// returns g pinned to it. A guest that proved its identity but printed no key runs a provision.sh older than #344.
func pinSessionKey(g guest, pub, known string) (guest, error) {
	line, err := hostKeyLine(pub)
	if err != nil {
		return guest{}, sys.Errorf("the guest at %s reported this boot's session identity but not its new host key (%v): nothing was sent to it and the session is refused; run emu vm golden provision", g.host, err)
	}
	if err := config.WriteAtomic(known, []byte(line), 0o600); err != nil {
		return guest{}, err
	}
	g.known = known
	return g, nil
}
