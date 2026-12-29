package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jpease/emu/internal/config"
)

// A repo's own hosts on the macOS VM route (D-188). A VM's tunnel reaches the proxy on a published port, so Squid sees
// every VM session come from the egress network's gateway; what tells two VMs apart is the listener, and each VM slot
// has its own (VMListener). The session that holds a slot gets its repo's hosts on that slot's listeners: an entry of
// the sessions state under slotKey(slot), rendered and applied with the container sessions' entries.
//
// The slot's lease, slotKey(slot).lease in the sessions directory, names the session the entry belongs to. Only the
// session that holds the slot (driver/vm's slot lock) writes it, under the sessions lock, before the entry; the entry
// goes before the lease does, once a reconfigure without it has succeeded (applySessions). So the proxy holds a slot's
// entry only while the slot has a lease, and a slot without a lease needs nothing done. A lease whose slot no process
// holds is stale: its emu run died before its end. The slot's next holder replaces or drops the entry before its
// tunnel opens, and emu reap drops it meanwhile.

// SlotLease names the holder of a macOS VM slot's repo hosts: a session, a verify run (Verify, D-191), whose hosts
// are its verify_allow, on the slot's verify listener alone, or emu vm open, whose hosts are its --allow-host.
type SlotLease struct {
	Slot    int    `json:"slot"`
	Session string `json:"session"` // the VM clone's name, which the session record names the session by
	Slug    string `json:"slug"`    // "" for emu vm open, which has no repo
	PID     int    `json:"pid"`     // emu run's, emu vm open's, or the verify run's emu import or emu verify
	Verify  bool   `json:"verify,omitempty"`
}

// slotKey names slot's entry in the sessions state, its host list and its lease.
func slotKey(slot int) string { return "vm-slot-" + strconv.Itoa(slot) }

// leasePath is slot's lease in the sessions directory dir.
func leasePath(dir string, slot int) string { return filepath.Join(dir, slotKey(slot)+".lease") }

// hasLease reports whether slot has a lease in dir. A lease that cannot be looked at counts, so that the caller's
// read of it reports why.
func hasLease(dir string, slot int) bool {
	_, err := os.Lstat(leasePath(dir, slot))
	return !errors.Is(err, fs.ErrNotExist)
}

// readLease reads slot's lease in dir. A lease that does not parse names the slot alone: it is dropped like any other.
func readLease(dir string, slot int) (SlotLease, error) {
	b, err := os.ReadFile(leasePath(dir, slot))
	if err != nil {
		return SlotLease{}, err
	}
	l := SlotLease{Slot: slot}
	if json.Unmarshal(b, &l) != nil || l.Slot != slot {
		l = SlotLease{Slot: slot}
	}
	return l, nil
}

// setSlot is st with slot's entry holding hosts, or with none when hosts is empty. The entry the slot had goes either
// way: it is an earlier holder's.
func setSlot(st sessionState, slot int, hosts []Host, verify bool) sessionState {
	next := maps.Clone(st)
	if next == nil {
		next = sessionState{}
	}
	delete(next, slotKey(slot))
	if len(hosts) > 0 {
		next[slotKey(slot)] = sessionEntry{Slot: &slot, Verify: verify, Hosts: hosts}
	}
	return next
}

// slotHosts is where the VM slots' entries and leases live, the sessions directory dir; lock serialises its changes
// with every other emu run's, giving up when its context ends, and reconfigure applies a change.
type slotHosts struct {
	dir         string
	lock        func(context.Context) (release func(), err error)
	reconfigure func(context.Context, map[string]string) error
}

func slotHostsOf(c *config.Config, reconfigure func(context.Context, map[string]string) error) slotHosts {
	return slotHosts{dir: sessionsDirOf(ProxyDir(c)),
		lock:        func(ctx context.Context) (func(), error) { return lockSessions(ctx, c) },
		reconfigure: reconfigure}
}

// lockRetry is how long lockSessions leaves a held lock before it tries again.
const lockRetry = 50 * time.Millisecond

// lockSessions is c.LockFile(sessionsLock) whose wait ends with ctx: a proxy VM holds that lock while it sets up its
// services (SessionsFiles), and a session's end has a time limit.
func lockSessions(ctx context.Context, c *config.Config) (func(), error) {
	for {
		release, err := c.TryLockFile(sessionsLock)
		if !errors.Is(err, config.ErrLockBusy) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("gave up waiting for the lock %s: %w", sessionsLock, ctx.Err())
		case <-time.After(lockRetry):
		}
	}
}

// start is StartSlotHosts in h.
func (h slotHosts) start(ctx context.Context, lease SlotLease, hosts []Host) error {
	if len(hosts) == 0 {
		return h.end(ctx, lease.Slot)
	}
	release, err := h.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	b, err := json.Marshal(lease)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		return err
	}
	if err := config.WriteAtomic(leasePath(h.dir, lease.Slot), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return applySessions(ctx, h.dir, vmPending, func(st sessionState) sessionState { return setSlot(st, lease.Slot, hosts, lease.Verify) }, h.reconfigure)
}

// end is EndSlotHosts in h.
func (h slotHosts) end(ctx context.Context, slot int) error {
	if !hasLease(h.dir, slot) {
		return nil
	}
	release, err := h.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return h.drop(ctx, slot)
}

// drop removes slot's entry and then its lease. The caller holds the lock. A failed reconfigure keeps the lease.
func (h slotHosts) drop(ctx context.Context, slot int) error {
	if err := applySessions(ctx, h.dir, vmPending, func(st sessionState) sessionState { return setSlot(st, slot, nil, false) }, h.reconfigure); err != nil {
		return err
	}
	if err := os.Remove(leasePath(h.dir, slot)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// reap is ReapSlotHosts in h.
func (h slotHosts) reap(ctx context.Context, held func(slot int) (bool, error)) ([]SlotLease, error) {
	var leased []int
	for s := range VMSlots {
		if hasLease(h.dir, s) {
			leased = append(leased, s)
		}
	}
	if len(leased) == 0 {
		return nil, nil
	}
	release, err := h.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	var dropped []SlotLease
	for _, s := range leased {
		l, err := readLease(h.dir, s)
		if errors.Is(err, fs.ErrNotExist) {
			continue // its session ended meanwhile
		}
		if err != nil {
			return dropped, err
		}
		// Probed under the lock: a session that takes the slot now writes its lease only once this returns.
		busy, err := held(s)
		if err != nil {
			return dropped, err
		}
		if busy {
			continue
		}
		if err := h.drop(ctx, s); err != nil {
			return dropped, err
		}
		dropped = append(dropped, l)
	}
	return dropped, nil
}

// StartSlotHosts gives the macOS VM session that holds lease.Slot its repo's hosts on that slot's listeners, and drops
// whatever an earlier holder of the slot left there. The caller holds the slot and calls it before the session's
// tunnel opens; a failure must refuse the session, since the proxy may still hold the earlier holder's hosts on the
// slot. With hosts, the lease is written first, then the slot's entry, under the sessions lock. Without, it is
// EndSlotHosts: a slot without a lease costs no lock and no docker call. The wait for the lock ends with ctx.
// reconfigure applies a change (Reconfigure).
func StartSlotHosts(ctx context.Context, c *config.Config, lease SlotLease, hosts []Host, reconfigure func(context.Context, map[string]string) error) error {
	return slotHostsOf(c, reconfigure).start(ctx, lease, hosts)
}

// EndSlotHosts drops slot's entry and then its lease, under the sessions lock: at the end of the session that holds
// the slot, or before another use of the slot's listeners (golden provisioning) drops what a dead session left there.
// The caller holds the slot. A slot without a lease needs nothing. When the wait for the lock ends with ctx, or the
// reconfigure fails, the lease stays, for the slot's next holder or emu reap.
func EndSlotHosts(ctx context.Context, c *config.Config, slot int, reconfigure func(context.Context, map[string]string) error) error {
	return slotHostsOf(c, reconfigure).end(ctx, slot)
}

// ReapSlotHosts drops the entry and the lease of every slot whose lease is stale, and returns those leases: held
// reports whether a process holds the slot, and is asked under the sessions lock, so a session that takes the slot
// meanwhile writes its own lease after the drop. A slot that is held keeps its lease. emu reap calls it.
func ReapSlotHosts(ctx context.Context, c *config.Config, held func(slot int) (bool, error), reconfigure func(context.Context, map[string]string) error) ([]SlotLease, error) {
	return slotHostsOf(c, reconfigure).reap(ctx, held)
}
