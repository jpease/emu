package driver

import (
	"sync"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// Why a backend ended a session, for the session record and, for a task, its end_reason (these strings are the fixed
// set a program can match). A session the tool ended itself has none.
const (
	EndDeadline   = "deadline"     // --timeout
	EndIdle       = "idle-timeout" // --idle-timeout: the tool wrote nothing to stdout or stderr for that long
	EndDiskFloor  = "disk-floor"   // free space below --min-free
	EndOOM        = "oom"          // the container's memory cap
	EndSignal     = "signal"       // emu run got SIGTERM or SIGHUP (emu quarantine, a removed schedule, a logout), or on a VM route ^C without a terminal
	EndEgressLost = "egress-lost"  // VM routes: the tunnel, or a macOS VM's pf rules, went away
	EndVMExited   = "vm-exited"    // macOS VM route: emu-vm ended during the session
)

// EndReasons lists every reason above, in a stable order.
var EndReasons = []string{EndDeadline, EndIdle, EndDiskFloor, EndOOM, EndSignal, EndEgressLost, EndVMExited}

// MemCap is the memory cap a backend applied to a session: the value it passed to its runtime, and whether the
// session's --mem was unset so the route's default applied.
type MemCap struct {
	Size    sys.Mem
	Default bool
}

// SessionStart is what a backend knows about a session once it is about to start the tool.
type SessionStart struct {
	ID    string // the container's or VM clone's name
	Addr  string // the session's subnet (container route) or the guest's address (macOS VM route); "" for a Linux VM, which has none
	Image string // the image id (container route) or the golden (macOS VM route)
	// VMSlot is the macOS VM's slot, whose proxy listeners the session's tunnel reaches (D-188); nil on the container
	// route.
	VMSlot *int
	// Deadline is when the backend stops what is left of the session even if emu run is dead: emu-vm's --deadline, or
	// the container's deadline label. A VM's is the time of day as it stood when the session started: a later sleep of
	// the host moves it on (DECISIONS D-800).
	Deadline time.Time
}

// SessionNotes takes what a backend learns about a session for the host's session record. A nil *SessionNotes
// records nothing; its methods are safe from any goroutine.
type SessionNotes struct {
	// OnStart, when set, is called once, before the tool starts.
	OnStart func(SessionStart)

	mu     sync.Mutex
	reason string
	mem    *MemCap
	oom    string
}

// Started passes s to OnStart.
func (n *SessionNotes) Started(s SessionStart) {
	if n != nil && n.OnStart != nil {
		n.OnStart(s)
	}
}

// End records why the backend ended the session; the first reason given stands.
func (n *SessionNotes) End(reason string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.reason == "" {
		n.reason = reason
	}
}

// EndOOM records that the memory cap m ended the session (End with EndOOM) and which cap it was; the first reason
// given stands, with its cap.
func (n *SessionNotes) EndOOM(m MemCap) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.reason == "" {
		n.reason, n.mem = EndOOM, &m
	}
}

// OOMCap is the cap EndOOM recorded; nil when the session did not end by it.
func (n *SessionNotes) OOMCap() *MemCap {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.mem
}

// NoteGuestOOM records that the guest's kernel killed processes for memory, as the short fact fact (a session's
// console shows it, D-521). It is a note, not an end: the session may have gone on. The first fact given stands.
func (n *SessionNotes) NoteGuestOOM(fact string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.oom == "" {
		n.oom = fact
	}
}

// GuestOOM is the fact NoteGuestOOM recorded; "" when none was.
func (n *SessionNotes) GuestOOM() string {
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.oom
}

// Reason is the first reason End recorded; "" when the backend ended nothing (the tool exited).
func (n *SessionNotes) Reason() string {
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.reason
}
