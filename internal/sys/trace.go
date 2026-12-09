package sys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Tracing records where a run's wall-clock time goes (#294). It is off unless EMU_TRACE names a file; off, a span is
// one atomic load and allocates nothing. On, every finished span is one write of one JSON line to an append-only
// file, so a trace survives SIGKILL and signals emu does not handle, and tracing adds no signal handler of its own.
// A span carries only what its constructors allow: a name from a fixed table, a kind, edges to other spans and
// integer measurements. No exported function takes an arbitrary string (traceapi_test.go enforces it), so argv,
// environment values, paths and error text cannot reach the file.

// TraceEnv names the trace file; StartTrace reads it once and removes it from the environment, so only this
// process writes and no child (detached watcher, task, VM process, docker) inherits it.
const TraceEnv = "EMU_TRACE"

// SpanName is a span's name. A constant converts implicitly and a string variable does not, so a name built at run
// time (from argv, a path or a value) cannot be passed without a visible conversion.
type SpanName string

// Kind says what a span's time is.
type Kind uint8

const (
	KindWork  Kind = iota // emu's own work, or a step of it
	KindChild             // a child process
	KindPoll              // a readiness poll: probes and sleeps until something answers
	KindQueue             // waiting for a slot, a lock or another party
)

var kindNames = [...]string{"work", "child", "poll", "queue"}

// SpanID identifies a span within one trace file; 0 is none.
type SpanID uint64

// SpanOpt is a span option: its kind, a span it waits on, or one measurement from the closed set below.
type SpanOpt struct {
	key optKey
	n   int64
}

type optKey uint8

const (
	optKind optKey = iota
	optWaitsOn
	optExit
	optUserNS
	optSysNS
	optPolls
	optProbeNS
	optSleepNS
	optReadyLoNS
	optReadyHiNS
	numOpts
)

// numAttrs is the count of measurements: the options after the two structural ones.
const numAttrs = int(numOpts) - int(optExit)

var attrNames = [numAttrs]string{"exit", "user_ns", "sys_ns", "polls", "probe_ns", "sleep_ns", "ready_lo_ns", "ready_hi_ns"}

// WithKind sets the span's kind (default KindWork).
func WithKind(k Kind) SpanOpt { return SpanOpt{optKind, int64(k)} }

// WaitsOn records that the span could not finish before another span did: a dependency edge, which parent and
// child are not. The zero id is ignored.
func WaitsOn(id SpanID) SpanOpt { return SpanOpt{optWaitsOn, int64(id)} }

// ExitStatus records a child's exit status.
func ExitStatus(n int) SpanOpt { return SpanOpt{optExit, int64(n)} }

// UserNS and SysNS record a child's CPU time.
func UserNS(d time.Duration) SpanOpt { return SpanOpt{optUserNS, int64(d)} }
func SysNS(d time.Duration) SpanOpt  { return SpanOpt{optSysNS, int64(d)} }

// Polls records a poll's probe count, the time spent probing and the time spent sleeping.
func Polls(n int) SpanOpt             { return SpanOpt{optPolls, int64(n)} }
func ProbeNS(d time.Duration) SpanOpt { return SpanOpt{optProbeNS, int64(d)} }
func SleepNS(d time.Duration) SpanOpt { return SpanOpt{optSleepNS, int64(d)} }

// ReadyBetween bounds when a poll's target became ready: the start of the last failed probe and the end of the
// first successful one, as nanoseconds on the trace clock (Elapsed).
func ReadyBetween(lo, hi time.Duration) []SpanOpt {
	return []SpanOpt{{optReadyLoNS, int64(lo)}, {optReadyHiNS, int64(hi)}}
}

// traceEpoch is the trace clock's zero: emu's start. Spans carry nanoseconds since it, read from the monotonic
// clock, so a wall-clock step cannot reorder them and no foreign clock is needed.
var traceEpoch = time.Now()

// Elapsed is the trace clock now.
func Elapsed() time.Duration { return time.Since(traceEpoch) }

const maxWaits = 4

// Span is one timed step. A nil *Span (tracing off) accepts every method.
type Span struct {
	t      *tracer
	id     SpanID
	parent SpanID
	name   SpanName
	kind   Kind
	start  time.Duration

	mu    sync.Mutex
	ended bool
	waits [maxWaits]SpanID
	nwait int
	set   uint16 // bit i: attrs[i] is set
	attrs [numAttrs]int64
}

type spanKey struct{}

type tracer struct {
	f    *os.File
	next atomic.Uint64
	warn sync.Once

	mu   sync.Mutex
	open map[SpanID]*Span // the spans not yet written; nil once stop has written them
	root *Span
}

var curTrace atomic.Pointer[tracer]

// Tracing reports whether a trace file is being written.
func Tracing() bool { return curTrace.Load() != nil }

// StartSpan starts a span under the span in ctx (else under the run's root span) and returns a context that makes
// it the parent of spans started from it. Off, it returns ctx and nil without allocating. The name must be a
// constant from the fixed table of the code that starts the span.
func StartSpan(ctx context.Context, name SpanName, opts ...SpanOpt) (context.Context, *Span) {
	t := curTrace.Load()
	if t == nil {
		return ctx, nil
	}
	s := t.start(parentOf(ctx, t), name, opts)
	return context.WithValue(ctx, spanKey{}, s), s
}

// WithSpanOf returns ctx with the span in from as the parent of spans started from it, for a step whose cancellation
// comes from ctx and whose place in the trace from another context. Off, or when from carries no span, it returns ctx.
func WithSpanOf(ctx, from context.Context) context.Context {
	if curTrace.Load() == nil {
		return ctx
	}
	if s, ok := from.Value(spanKey{}).(*Span); ok && s != nil {
		return context.WithValue(ctx, spanKey{}, s)
	}
	return ctx
}

func parentOf(ctx context.Context, t *tracer) SpanID {
	if p, ok := ctx.Value(spanKey{}).(*Span); ok && p != nil {
		return p.id
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.root != nil {
		return t.root.id
	}
	return 0
}

func (t *tracer) start(parent SpanID, name SpanName, opts []SpanOpt) *Span {
	s := &Span{t: t, id: SpanID(t.next.Add(1)), parent: parent, name: name, start: Elapsed()}
	s.apply(opts)
	t.mu.Lock()
	if t.open != nil { // a span started after stop is never written
		t.open[s.id] = s
	}
	t.mu.Unlock()
	return s
}

// ID returns the span's id for WaitsOn, or 0 when tracing is off.
func (s *Span) ID() SpanID {
	if s == nil {
		return 0
	}
	return s.id
}

// Set adds options to a running span: the measurements known only at its end.
func (s *Span) Set(opts ...SpanOpt) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.apply(opts)
	}
}

// apply is called with s.mu held, or before s is shared.
func (s *Span) apply(opts []SpanOpt) {
	for _, o := range opts {
		switch {
		case o.key == optKind:
			if o.n >= 0 && int(o.n) < len(kindNames) {
				s.kind = Kind(o.n)
			}
		case o.key == optWaitsOn:
			if o.n != 0 && s.nwait < maxWaits {
				s.waits[s.nwait] = SpanID(o.n)
				s.nwait++
			}
		case o.key >= optExit && o.key < numOpts:
			i := int(o.key - optExit)
			s.attrs[i] = o.n
			s.set |= 1 << i
		}
	}
}

// End finishes the span and writes it. Only whether err is non-nil is recorded, never its text, which can carry
// paths and command output. A second End, or an End after stop wrote the span as open, does nothing.
func (s *Span) End(err error) {
	if s == nil {
		return
	}
	end := Elapsed()
	t := s.t
	// Membership of t.open is the right to write the span: End and stop each take it out, and only the one that
	// did writes it, so a span is written once.
	t.mu.Lock()
	_, live := t.open[s.id]
	delete(t.open, s.id)
	t.mu.Unlock()
	if !live {
		return
	}
	s.mu.Lock()
	s.ended = true
	line := s.line(end, err != nil, false)
	s.mu.Unlock()
	t.write(line)
}

// line renders the span as one JSON line; the caller holds s.mu. Names are restricted to a safe alphabet, so no
// string needs JSON escaping.
func (s *Span) line(end time.Duration, failed, open bool) []byte {
	b := make([]byte, 0, 192)
	b = append(b, `{"id":`...)
	b = strconv.AppendUint(b, uint64(s.id), 10)
	b = append(b, `,"parent":`...)
	b = strconv.AppendUint(b, uint64(s.parent), 10)
	b = append(b, `,"name":"`...)
	b = append(b, safeName(s.name)...)
	b = append(b, `","kind":"`...)
	b = append(b, kindNames[s.kind]...)
	b = append(b, `","start_ns":`...)
	b = strconv.AppendInt(b, int64(s.start), 10)
	b = append(b, `,"end_ns":`...)
	b = strconv.AppendInt(b, int64(end), 10)
	if failed {
		b = append(b, `,"error":true`...)
	}
	if open {
		b = append(b, `,"open":true`...)
	}
	if s.nwait > 0 {
		b = append(b, `,"waits_on":[`...)
		for i := range s.nwait {
			if i > 0 {
				b = append(b, ',')
			}
			b = strconv.AppendUint(b, uint64(s.waits[i]), 10)
		}
		b = append(b, ']')
	}
	if s.set != 0 {
		b = append(b, `,"attrs":{`...)
		first := true
		for i := range numAttrs {
			if s.set&(1<<i) == 0 {
				continue
			}
			if !first {
				b = append(b, ',')
			}
			first = false
			b = append(b, '"')
			b = append(b, attrNames[i]...)
			b = append(b, `":`...)
			b = strconv.AppendInt(b, s.attrs[i], 10)
		}
		b = append(b, '}')
	}
	return append(b, '}', '\n')
}

// safeName keeps a name to [a-z0-9 ._:/%[\]-] (the last three let a status line's constant format string be a name); anything else, which only a conversion from a run-time string could
// produce, becomes "invalid".
func safeName(n SpanName) string {
	for i := range len(n) {
		c := n[i]
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == ' ' || c == '.' || c == '_' || c == ':' || c == '/' || c == '-' || c == '%' || c == '[' || c == ']'
		if !ok {
			return "invalid"
		}
	}
	return string(n)
}

// write writes one line. A span that ends while stop is closing the file is dropped, not reported.
func (t *tracer) write(line []byte) {
	if _, err := t.f.Write(line); err != nil && !errors.Is(err, os.ErrClosed) {
		t.warn.Do(func() { fmt.Fprintf(os.Stderr, "emu: %s: writing the trace failed: %v\n", TraceEnv, err) })
	}
}

// StartTrace starts tracing when EMU_TRACE names a file and removes the variable from the environment. sessionRoots
// are the directories emu mounts into sessions (its state and temp directories); a trace file inside one is refused,
// so no session can read or rewrite it. They are compared with the trace path, never written. The returned stop ends
// the run's root span, "emu.run", and writes the spans still open with "open": true and the end set to now; call it
// once at exit. An unusable file warns once and the run continues untraced.
func StartTrace(sessionRoots ...string) (stop func()) {
	path := os.Getenv(TraceEnv)
	if path == "" {
		return func() {}
	}
	_ = os.Unsetenv(TraceEnv)
	var err error
	if root := underAny(path, sessionRoots); root != "" {
		err = fmt.Errorf("%s is inside %s, which sessions can reach", path, root)
	} else {
		stop, err = startTrace(path)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "emu: %s is ignored: %v\n", TraceEnv, err)
		return func() {}
	}
	return stop
}

// underAny returns the first of roots that holds path's directory, or "". Both sides are made absolute and their
// symlinks resolved, so a link into a root does not hide it; on macOS the comparison ignores case, as APFS does.
func underAny(path string, roots []string) string {
	dir := resolvedPath(filepath.Dir(path))
	for _, r := range roots {
		if r == "" {
			continue
		}
		rr := resolvedPath(r)
		d := dir
		if runtime.GOOS == "darwin" {
			d, rr = strings.ToLower(d), strings.ToLower(rr)
		}
		if d == rr || strings.HasPrefix(d, rr+string(filepath.Separator)) {
			return r
		}
	}
	return ""
}

// resolvedPath is p made absolute with the symlinks of its deepest existing ancestor resolved; the missing rest is
// appended as written.
func resolvedPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func startTrace(path string) (func(), error) {
	f, err := openTraceFile(path)
	if err != nil {
		return nil, err
	}
	t := &tracer{f: f, open: map[SpanID]*Span{}}
	hdr := fmt.Sprintf("{\"trace\":1,\"anchor_unix_ns\":%d,\"pid\":%d}\n", time.Now().UnixNano()-int64(Elapsed()), os.Getpid())
	t.write([]byte(hdr))
	t.root = t.start(0, "emu.run", nil)
	if !curTrace.CompareAndSwap(nil, t) {
		_ = f.Close()
		return nil, fmt.Errorf("a trace is already running")
	}
	return func() { t.stop() }, nil
}

func (t *tracer) stop() {
	t.mu.Lock()
	root := t.root
	t.root = nil
	t.mu.Unlock()
	root.End(nil)
	curTrace.CompareAndSwap(t, nil)
	t.mu.Lock()
	rest := make([]*Span, 0, len(t.open))
	for _, s := range t.open {
		rest = append(rest, s)
	}
	t.open = nil
	t.mu.Unlock()
	now := Elapsed()
	for _, s := range rest {
		s.mu.Lock()
		s.ended = true
		line := s.line(now, false, true)
		s.mu.Unlock()
		t.write(line)
	}
	_ = t.f.Close()
}

// openTraceFile creates the file 0600 and refuses to follow a symlink. A file already there is appended to only if
// it is a regular file owned by this user: lstat checks before the open (so a FIFO never blocks it), and fstat after
// it checks that the file opened is the one checked.
func openTraceFile(path string) (*os.File, error) {
	const flags = os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW
	f, err := os.OpenFile(path, flags|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		return f, nil
	}
	if !os.IsExist(err) {
		return nil, err
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !ownRegular(before) {
		return nil, fmt.Errorf("%s is not a regular file of this user", path)
	}
	if f, err = os.OpenFile(path, flags, 0); err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !ownRegular(after) || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, fmt.Errorf("%s changed while it was opened", path)
	}
	return f, nil
}

func ownRegular(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.Mode().IsRegular() && int(st.Uid) == os.Geteuid()
}
