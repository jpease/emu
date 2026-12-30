package mcpgw

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// Rate and size limits of one session's gateway (design section 9, decision 10).
const (
	RatePerSecond = 20
	RateBurst     = 100
	MaxEventBytes = 8 << 20
	// capReserve keeps room under MaxEventBytes for the capped line itself.
	capReserve = 1 << 10
	// coalesceWindow is how long refusals of one kind fold into one line.
	coalesceWindow = time.Second
	maxLogName     = 128 // as long as a tool name policy accepts
)

// Event is one line the gateway writes on stdout for emu run: an audit entry, a queued call, a request for a fresh
// token, or the capped line. It never holds a token, a header, a result or a description; only a queue event holds
// arguments, which emu run writes to the queue file and not to the audit log.
type Event struct {
	Time      string        `json:"time"`
	Event     string        `json:"event"` // audit, queue, token, capped
	Session   string        `json:"session,omitempty"`
	Route     string        `json:"route,omitempty"`
	Server    string        `json:"server,omitempty"`
	Gen       int           `json:"gen,omitempty"` // token event: the generation of the refused token
	Method    string        `json:"method,omitempty"`
	Tool      string        `json:"tool,omitempty"`
	Class     Class         `json:"class,omitempty"`
	Outcome   string        `json:"outcome,omitempty"`
	Status    int           `json:"status,omitempty"`
	Code      int           `json:"code,omitempty"`
	Ms        int64         `json:"ms,omitempty"`
	ReqBytes  int           `json:"req_bytes,omitempty"`
	RespBytes int           `json:"resp_bytes,omitempty"`
	ArgsSHA   string        `json:"args_sha256,omitempty"`
	QueueID   string        `json:"queue_id,omitempty"`
	Count     int           `json:"count,omitempty"` // refusals this line stands for, when more than one
	Tools     []toolVerdict `json:"tools,omitempty"`
	Queued    *Queued       `json:"queued,omitempty"`
}

// Line is ev as the line both the gateway's stdout and emu run's audit log hold, so the two count the same bytes
// toward the cap. Nothing is HTML-escaped: a queued call's arguments stay as the gateway encoded them.
func (ev Event) Line() []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(ev) // an Event always marshals; Encode ends the line
	return buf.Bytes()
}

// LogName is s, a name the session chose, as an event holds it: printable and at most 128 bytes.
func LogName(s string) string {
	return cut(sys.SanitizeLine(cut(s, maxLogName)), maxLogName)
}

// Limiter is a token bucket: rate requests a second, at most burst at once.
type Limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// NewLimiter is a full bucket.
func NewLimiter(rate, burst int, now func() time.Time) *Limiter {
	return &Limiter{rate: float64(rate), burst: float64(burst), tokens: float64(burst), last: now(), now: now}
}

// Allow takes one token, and reports whether there was one.
func (l *Limiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	l.tokens = min(l.burst, l.tokens+t.Sub(l.last).Seconds()*l.rate)
	l.last = t
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// Emitter writes events as JSON lines, folds refusals of one kind within a second into one line with a count, and
// stops at a byte cap: it writes one capped line and from then on writes nothing, and the gateway refuses every
// request (it fails closed).
type Emitter struct {
	mu      sync.Mutex
	w       io.Writer
	max     int
	written int
	capped  bool
	now     func() time.Time
	pending map[string]*window
}

type window struct {
	start time.Time
	ev    Event
	count int // refusals folded since the line that opened the window
}

// NewEmitter writes to w with a cap of max bytes.
func NewEmitter(w io.Writer, max int, now func() time.Time) *Emitter {
	return &Emitter{w: w, max: max, now: now, pending: map[string]*window{}}
}

// Capped reports whether the cap was reached.
func (e *Emitter) Capped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.capped
}

// Emit writes ev, and reports whether it was written or folded into a pending line (false once capped).
func (e *Emitter) Emit(ev Event) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.now()
	e.flushLocked(t, false)
	if e.capped {
		return false
	}
	if strings.HasPrefix(ev.Outcome, "refused:") {
		k := ev.Server + "\x00" + ev.Outcome
		if w, ok := e.pending[k]; ok {
			w.count++
			return true
		}
		e.pending[k] = &window{start: t, ev: ev}
	}
	return e.writeLocked(t, ev)
}

// Flush writes every pending folded line, as at the end of the session.
func (e *Emitter) Flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.flushLocked(e.now(), true)
}

func (e *Emitter) flushLocked(t time.Time, all bool) {
	for k, w := range e.pending {
		if !all && t.Sub(w.start) < coalesceWindow {
			continue
		}
		delete(e.pending, k)
		if w.count > 0 && !e.capped {
			ev := w.ev
			ev.Count = w.count
			e.writeLocked(t, ev)
		}
	}
}

func (e *Emitter) writeLocked(t time.Time, ev Event) bool {
	ev.Time = t.UTC().Format(time.RFC3339)
	b := ev.Line()
	if e.written+len(b) > e.max-capReserve {
		e.capped = true
		c, _ := json.Marshal(Event{Time: ev.Time, Event: "capped", Session: ev.Session, Outcome: "capped"})
		_, _ = e.w.Write(append(c, '\n'))
		return false
	}
	n, err := e.w.Write(b)
	e.written += n
	return err == nil
}
