package workspace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The events of the session record (SessionsPath): a session's start and end, written by emu run; what emu import
// imported or refused; what emu outbox --file sent; emu quarantine and its lift; a VM slot taken.
const (
	EventStart      = "start"
	EventEnd        = "end"
	EventImport     = "import"
	EventOutbox     = "outbox"
	EventQuarantine = "quarantine"
	EventLift       = "lift"
	EventTask       = "task" // a task action: see TaskAction and taskrecord.go
	// EventSlot is a VM slot of a session pool taken, by a session or by a run that has no record of its own (verify,
	// emu vm open, a golden command), or a container session's subnet taken (Addr). It belongs to no repo.
	EventSlot = "slot"
)

// SessionEvent is one line of the session record. It never holds a prompt, a key or a draft's text. Strings an agent
// wrote (branch and draft names) are marked untrusted where they appear.
type SessionEvent struct {
	Event   string    `json:"event"`
	Time    time.Time `json:"time"`
	Session string    `json:"session,omitempty"` // start, end: the backend's session id (container or VM clone name)
	Repo    string    `json:"repo"`
	Slug    string    `json:"slug"`
	// WorkspaceName is the name of the repo's named workspace the event belongs to, which emu log adds; "" for its own.
	WorkspaceName string `json:"workspace_name,omitempty"`

	// start
	Tool      string `json:"tool,omitempty"`
	Model     string `json:"model,omitempty"` // a task's start: the model the caller picked from the owner's task_tools; absent: the tool's default
	Route     string `json:"route,omitempty"` // container or macos
	Net       string `json:"net,omitempty"`
	Yolo      bool   `json:"yolo,omitempty"`
	Issues    []int  `json:"issues,omitempty"`
	PRs       []int  `json:"prs,omitempty"`
	IssueList bool   `json:"issue_list,omitempty"`
	Publish   []int  `json:"publish,omitempty"`
	// Addr is the session's subnet (container route) or guest address (macOS VM route; a Linux VM has none); the proxy
	// log's clients are joined on it. A container session's slot line has the subnet taken.
	Addr string `json:"addr,omitempty"`
	// VMSlot is a macOS VM session's slot, whose proxy listeners its tunnel reached (D-188): the proxy log's VM
	// requests are joined on it, as they all come from one address. A slot line has the slot taken.
	VMSlot *int   `json:"vm_slot,omitempty"`
	Image  string `json:"image,omitempty"` // the image id (container route) or golden (macOS VM route)
	PID    int    `json:"pid,omitempty"`   // emu run's process
	// PIDStart is when that process started (sys.StartOf), so a later process given its pid is told apart.
	PIDStart sys.ProcStart `json:"pid_start,omitempty"`
	// Deadline is when the backend stops what is left of the session even if emu run is dead; zero when unknown.
	Deadline time.Time `json:"deadline,omitzero"`

	// slot
	Purpose string `json:"purpose,omitempty"` // what took the slot: session, verify, open, …

	// end
	Exit   *int   `json:"exit,omitempty"`
	Reason string `json:"reason,omitempty"` // why the session ended: see driver.EndReason; "exited" when the tool did

	// import
	Branches      []ImportedBranch `json:"branches,omitempty"`
	AcceptRisky   bool             `json:"accept_risky,omitempty"`   // --accept-risky was given
	AcceptSecrets bool             `json:"accept_secrets,omitempty"` // --accept-secrets was given
	Imported      bool             `json:"imported,omitempty"`       // the branches were written to refs/agent/<slug>/*
	Error         string           `json:"error,omitempty"`          // import, outbox: why it stopped; call: why it was refused

	// outbox
	Filed []FiledDraft `json:"filed,omitempty"`

	// task (docs/design/host-tasks.md section 7): Slug is the repo's own, Workspace the task's. A session or import
	// in a task workspace carries the task's name too (emu log adds it), so a task's sessions read with its actions.
	Action     string   `json:"action,omitempty"`     // start, send, cancel, land, or call (one control-surface tool call)
	Surface    Surface  `json:"surface,omitempty"`    // what called: terminal or control
	Task       string   `json:"task,omitempty"`       // the task's name
	Workspace  string   `json:"workspace,omitempty"`  // the task workspace's slug
	Call       string   `json:"call,omitempty"`       // call: the tool called, e.g. task_start
	Branch     string   `json:"branch,omitempty"`     // call: the branch a review or land request named (the session's name, a validated ref)
	Commit     string   `json:"commit,omitempty"`     // land: the commit landed; call: that branch's tip
	Mode       string   `json:"mode,omitempty"`       // land: LandMerge, LandApply or LandPush
	Confirmed  string   `json:"confirmed,omitempty"`  // land: how the owner confirmed
	LandID     string   `json:"land_id,omitempty"`    // land: the landing's id (its journal's), so a rerun records it once
	Series     []string `json:"series,omitempty"`     // land: every commit one confirmation covered, in order, when it covered a series
	PushRepo   string   `json:"push_repo,omitempty"`  // land, mode push: the GitHub repository (owner/name) the commit was pushed to
	RemoteRef  string   `json:"remote_ref,omitempty"` // land, mode push: the branch it was pushed as, refs/heads/emu/<task>/<sha12>
	SendBytes  *int     `json:"send_bytes,omitempty"` // send: byte length of the text, never the text
	SendSHA256 string   `json:"send_sha256,omitempty"`
	Base       string   `json:"base,omitempty"`    // send: the host branch --base resets the task's workspace to (D-300)
	Dropped    bool     `json:"dropped,omitempty"` // forget: the task's imported refs were deleted too (#98)
	// call outbox_draft: the draft the lead agent wrote to its outbox (D-559), by name (untrusted) and SHA-256, never
	// its text
	Draft       string `json:"draft,omitempty"`
	DraftSHA256 string `json:"draft_sha256,omitempty"`
}

// ImportedBranch is one branch of an import as the record keeps it. Branch is the agent's name for it (untrusted). The
// record holds only the first paths of a long list (emu.capPaths); AcceptedMore and BlockedMore count the rest.
type ImportedBranch struct {
	Branch       string   `json:"branch"`
	Commit       string   `json:"commit"`
	Accepted     []string `json:"accepted,omitempty"` // blocking paths host policy's accept_risky_paths let through
	AcceptedMore int      `json:"accepted_more,omitempty"`
	Blocked      []string `json:"blocked,omitempty"` // blocking paths (hooks, agent config, context, block_paths)
	BlockedMore  int      `json:"blocked_more,omitempty"`
	SecretScan   string   `json:"secret_scan"` // clean, findings, failed, skipped, not-run
	Untrusted    bool     `json:"untrusted"`
	// SecretsAcknowledged is how many findings host policy's acknowledged_secrets let through; SecretScan leaves them out.
	SecretsAcknowledged int `json:"secrets_acknowledged,omitempty"`
}

// FiledDraft is one draft emu outbox --file sent: its file name (untrusted), checksum and where it went.
type FiledDraft struct {
	File      string `json:"file"`
	Sha256    string `json:"sha256"`
	Issue     string `json:"issue"`
	Untrusted bool   `json:"untrusted"`
}

// SessionsPath is the session record: $EMU_STATE/sessions.jsonl, one JSON object per line, kept forever.
func SessionsPath(c *config.Config) string { return filepath.Join(c.StateDir, "sessions.jsonl") }

// AppendSession adds e to the session record. The line goes out in one write to a file opened O_APPEND, so lines
// from concurrent emu processes never interleave. A missing Time is now.
func AppendSession(c *config.Config, e SessionEvent) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC().Truncate(time.Second)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(SessionsPath(c), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	return errors.Join(werr, f.Close())
}

// NoteSession appends e, warning on stderr when it cannot: the record is never the reason a command fails.
func NoteSession(c *config.Config, e SessionEvent) {
	if err := AppendSession(c, e); err != nil {
		sys.Warn("cannot write the session record %s: %v", SessionsPath(c), err)
	}
}

// maxSessionLine bounds what a reader of the session record holds of one line; a test lowers it.
var maxSessionLine = 16 << 20

// longLinesSaid is set once this process has warned about lines longer than maxSessionLine.
var longLinesSaid atomic.Bool

// ReadSessions is the session record's events, oldest first; slug "" is every repo's. A line that does not parse is
// skipped, as is one longer than maxSessionLine, which is warned about once. No record yet is none.
func ReadSessions(c *config.Config, slug repo.Slug) ([]SessionEvent, error) {
	f, err := os.Open(SessionsPath(c))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []SessionEvent
	br := bufio.NewReaderSize(f, 64<<10)
	var line []byte
	skipped := 0
	for err == nil {
		var long bool
		line, long, err = readSessionLine(br, line[:0])
		var e SessionEvent
		switch {
		case long:
			skipped++
		case json.Unmarshal(line, &e) == nil && e.Event != "" && (slug.String() == "" || e.Slug == slug.String()):
			out = append(out, e)
		}
	}
	if skipped > 0 && !longLinesSaid.Swap(true) {
		sys.Warn("skipped %d lines of the session record that are too long to read", skipped)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return out, err
}

// readSessionLine appends the next line of br to line. Past maxSessionLine it lets go of what it holds, reads on to the
// line's end and reports the line long. err is io.EOF with the last line, which may lack its newline.
func readSessionLine(br *bufio.Reader, line []byte) (_ []byte, long bool, err error) {
	for {
		chunk, err := br.ReadSlice('\n')
		if !long {
			if len(line)+len(bytes.TrimSuffix(chunk, []byte("\n"))) > maxSessionLine {
				line, long = nil, true
			} else {
				line = append(line, chunk...)
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, long, err
		}
	}
}

// sessionSpan is a session's subnet (container route) or marker (vm: macOS route, no subnet) with its VM slot (-1 when
// its start line has none), and when it ran; end is zero while it runs (or when its end line is missing). next is when
// a later line showed its slot or subnet taken again, and deadline its start line's; both count only without an end.
// pid and pidStart name its emu run: while that runs, deadline is dropped (D-825).
type sessionSpan struct {
	id             string
	net            netip.Prefix
	vm             bool
	slot           int
	start, end     time.Time
	next, deadline time.Time
	pid            int
	pidStart       sys.ProcStart
}

// covers allows a second either side, as record times are whole seconds, except at next: from that second on the slot
// or subnet is its new holder's.
func (s sessionSpan) covers(at time.Time) bool {
	switch {
	case at.Before(s.start.Add(-time.Second)):
		return false
	case !s.end.IsZero():
		return !at.After(s.end.Add(time.Second))
	case !s.next.IsZero() && !at.Before(s.next):
		return false
	}
	return s.deadline.IsZero() || !at.After(s.deadline.Add(time.Second))
}

// Resolver returns a proxy.SessionOf that maps a proxy client address at a time to the session that had it, from the
// start, end and slot lines of evs (sessionSpans). A container session has a subnet of its own. A macOS VM's traffic
// reaches the proxy through its ssh tunnel, from vmClient (the egress network's gateway; "" when unknown): it is the
// macOS session that ran at the time in the VM slot whose listener the request came in on, and proxy.VMBackground when
// none did. A request whose listener is no VM slot's (the keys and mcp listeners, or a log line without a port), or a
// session whose start line has no slot, matches by time alone.
func Resolver(evs []SessionEvent, vmClient string) proxy.SessionOf {
	spans := sessionSpans(evs)
	return func(client string, port int, at time.Time) string {
		a, err := netip.ParseAddr(client)
		if err != nil {
			return ""
		}
		isVM := vmClient != "" && client == vmClient
		slot, bySlot := proxy.VMSlotOf(port)
		// The latest span wins: subnets are reused once a session's network is gone. Times are whole seconds.
		for i := len(spans) - 1; i >= 0; i-- {
			s := spans[i]
			vm := s.vm && isVM && (!bySlot || s.slot < 0 || s.slot == slot)
			if (vm || !s.vm && s.net.Contains(a)) && s.covers(at) {
				return s.id
			}
		}
		if isVM {
			return proxy.VMBackground
		}
		return ""
	}
}

// sessionSpans is the run of every session in evs that started; a container session whose start line has no subnet is
// left out. A session whose emu run was killed has no end line: it ran until its deadline, or until a later start or
// slot line shows its VM slot or an overlapping subnet taken again, whichever is first. A session whose emu run still
// runs has no deadline here: the recorded one is a time of day, which a session that slept runs past (D-800). "Later" is by place in the
// file: whoever takes a slot or subnet writes after the start line of the one it had before, while their times may be
// out of order.
func sessionSpans(evs []SessionEvent) []sessionSpan {
	var spans []sessionSpan
	open := map[string]int{}
	holder := map[int]int{} // VM slot to the span that has it
	var nets []int          // the container spans that may still have their subnet
	takeSlot := func(n int, at time.Time) {
		if i, ok := holder[n]; ok {
			spans[i].next = at
			delete(holder, n)
		}
	}
	takeNet := func(p netip.Prefix, at time.Time) {
		nets = slices.DeleteFunc(nets, func(i int) bool {
			taken := spans[i].net.Overlaps(p)
			if taken {
				spans[i].next = at
			}
			return taken || !spans[i].end.IsZero()
		})
	}
	for _, e := range evs {
		switch e.Event {
		case EventSlot:
			if e.VMSlot != nil {
				takeSlot(*e.VMSlot, e.Time)
			}
			if p, err := netip.ParsePrefix(e.Addr); err == nil {
				takeNet(p, e.Time)
			}
		case EventStart:
			if e.Session == "" {
				continue
			}
			s := sessionSpan{id: e.Session, vm: Kind(e.Route).VM(), slot: -1, start: e.Time, deadline: e.Deadline,
				pid: e.PID, pidStart: e.PIDStart}
			if e.VMSlot != nil {
				s.slot = *e.VMSlot
				takeSlot(s.slot, e.Time)
				holder[s.slot] = len(spans)
			}
			if !s.vm {
				p, err := netip.ParsePrefix(e.Addr)
				if err != nil {
					continue
				}
				s.net = p
				takeNet(p, e.Time)
				nets = append(nets, len(spans))
			}
			open[e.Session] = len(spans)
			spans = append(spans, s)
		case EventEnd:
			if i, ok := open[e.Session]; ok {
				spans[i].end = e.Time
				delete(open, e.Session)
			}
		}
	}
	unboundLive(spans)
	return spans
}

// unboundLive drops the deadline of every span without an end line whose emu run still runs.
func unboundLive(spans []sessionSpan) {
	for i := range spans {
		if s := &spans[i]; s.end.IsZero() && !s.deadline.IsZero() && s.pidStart != 0 && runnerAlive(s.pid, s.pidStart) {
			s.deadline = time.Time{}
		}
	}
}

// FilterSessions is the set of session ids that emu denied --session and --repo keep: the start lines of evs whose id
// is session (when not "") and whose workspace is slug or a named one of the repo it belongs to (when byRepo). Never nil: no match is an empty set.
func FilterSessions(evs []SessionEvent, session string, slug repo.Slug, byRepo bool) map[string]bool {
	ids := map[string]bool{}
	for _, e := range evs {
		if e.Event != EventStart || e.Session == "" || session != "" && e.Session != session {
			continue
		}
		if _, named := repo.NameOfSlug(repo.Slug{S: e.Slug}, slug); byRepo && e.Slug != slug.String() && !named {
			continue
		}
		ids[e.Session] = true
	}
	return ids
}
