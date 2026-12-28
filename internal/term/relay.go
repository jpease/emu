package term

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// timing is how long the relay waits for what.
type timing struct {
	flush time.Duration // before an incomplete sequence goes out as it is
	quiet time.Duration // of no output, before a warning is drawn
	force time.Duration // before a warning goes to a tool that is never quiet
	show  time.Duration // before the tool is made to redraw over a warning
	step  time.Duration // between the two sizes that make it redraw
	drain time.Duration // for the last output, once the tool has exited
	reply time.Duration // for the terminal's answer to a request that went through
}

var defaultTiming = timing{flush: 50 * time.Millisecond, quiet: time.Second, force: time.Minute, show: 20 * time.Second,
	step: 250 * time.Millisecond, drain: time.Second, reply: 200 * time.Millisecond}

// Relay stands between the owner's terminal and a session's tool, which runs on a pseudo-terminal of the relay's. The
// owner's terminal is in raw mode meanwhile: every key goes to the pseudo-terminal, whose own modes decide what it
// does there. The tool's output goes through a stream, which filters it and finds the places a warning fits.
type Relay struct {
	in     *os.File // the owner's terminal
	out    io.Writer
	master *os.File
	slave  *os.File
	t      timing

	keys    *input // in
	output  *input // master
	restore func() // in's modes
	release func() // guardModes'
	sigs    chan os.Signal
	warn    chan string
	said    chan line
	unhook  func()        // sys.Interject's way here
	copied  chan struct{} // closed once all output is written
	asked   atomic.Int64  // when a request the terminal answers last went through, in Unix nanoseconds
	close   sync.Once
}

// Start puts the terminal in into raw mode and relays between it, with its output going to out, and a new
// pseudo-terminal. unfiltered passes the tool's output unchanged. The caller starts the tool on Stdio with Leader, then
// calls Started, and calls Close on every path.
func Start(in *os.File, out io.Writer, unfiltered bool) (*Relay, error) {
	return start(in, out, unfiltered, defaultTiming)
}

func start(in *os.File, out io.Writer, unfiltered bool, t timing) (r *Relay, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("terminal relay: %w", err)
		}
	}()
	r = &Relay{in: in, out: out, t: t, sigs: make(chan os.Signal, 4), warn: make(chan string), said: make(chan line), copied: make(chan struct{})}
	if r.master, r.slave, err = Open(); err != nil {
		return nil, err
	}
	fail := func(err error) (*Relay, error) {
		_ = r.master.Close()
		_ = r.slave.Close()
		return nil, err
	}
	r.resize(0)
	if r.release, err = guardModes(in); err != nil {
		return fail(err)
	}
	if r.keys, err = newInput(in); err != nil {
		r.release()
		return fail(err)
	}
	if r.output, err = newInput(r.master); err != nil {
		r.keys.stop()
		r.release()
		return fail(err)
	}
	if r.restore, err = sys.MakeRawKeys(in); err != nil {
		r.output.stop()
		r.keys.stop()
		r.release()
		return fail(err)
	}
	signal.Notify(r.sigs, syscall.SIGWINCH, syscall.SIGCONT)
	go func() { _, _ = io.Copy(r.master, r.keys) }()
	chunks := make(chan []byte)
	go r.read(chunks)
	go r.write(chunks, &stream{pass: unfiltered})
	r.unhook = sys.InterjectThrough(r.say)
	return r, nil
}

// Stdio are the tool's standard files. Its standard error is emu's own when that is no terminal.
func (r *Relay) Stdio() (stdin, stdout, stderr *os.File) {
	if sys.IsTTY(os.Stderr) {
		return r.slave, r.slave, r.slave
	}
	return r.slave, r.slave, os.Stderr
}

// Leader starts a program as the leader of a session whose terminal is its stdin, so the keys that make a signal and a
// change of size reach it.
func Leader() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true, Setctty: true} }

// Started closes emu's copy of the tool's end, so that the output ends with the tool.
func (r *Relay) Started() { _ = r.slave.Close() }

// Warn draws text, after emu's name, on the terminal's last row at the next moment the tool is not drawing, rings the bell, and has the
// tool redraw a while later. It does not wait for that.
func (r *Relay) Warn(text string) {
	select {
	case r.warn <- sys.Named(text):
	case <-r.copied:
	}
}

// line is a message of emu's own: plain, and as the owner's terminal shows it.
type line struct{ plain, full string }

// say draws a message as Warn does, and prints it once the tool has ended and its screen is gone. It reports false when
// that is past.
func (r *Relay) say(plain, full string) bool {
	select {
	case r.said <- line{plain, full}:
		return true
	case <-r.copied:
		return false
	}
}

// Close writes the tool's last output, switches off what the tool left on (modes), prints emu's messages, throws away input nobody has read, such as the terminal's answer to a request
// of the tool's, and restores the terminal. Call it once the tool has exited. A second call does nothing.
func (r *Relay) Close() {
	r.close.Do(func() {
		_ = r.slave.Close()
		select {
		case <-r.copied:
		case <-time.After(r.t.drain): // a process of the tool's still holds its terminal
		}
		r.output.stop()
		r.keys.stop()
		<-r.copied
		r.unhook()
		signal.Stop(r.sigs)
		time.Sleep(time.Until(time.Unix(0, r.asked.Load()).Add(r.t.reply)))
		discardInput(r.in)
		r.restore()
		r.release()
		_ = r.master.Close()
	})
}

// resize gives the tool the terminal's size, less rows less.
func (r *Relay) resize(less uint16) {
	s, err := SizeOf(r.in)
	if err != nil { // the terminal is gone
		return
	}
	if s.Rows > less {
		s.Rows -= less
	}
	_ = Resize(r.master, s)
}

// read sends the tool's output to chunks as it comes. The two buffers take turns: a chunk is received only once the
// one before it is written.
func (r *Relay) read(chunks chan<- []byte) {
	defer close(chunks)
	var bufs [2][32 << 10]byte
	for i := 0; ; i ^= 1 {
		n, err := r.output.Read(bufs[i][:])
		if n > 0 {
			chunks <- bufs[i][:n]
		}
		if err != nil { // the tool's end is closed: EOF on macOS, EIO on Linux
			return
		}
	}
}

// write puts the tool's output on the terminal, with what the relay adds. A terminal that no longer takes it loses it;
// the tool must not block on that.
func (r *Relay) write(chunks <-chan []byte, s *stream) {
	defer close(r.copied)
	flush, redraw := stopped(), stopped()
	n := notice{r: r, s: s, timer: stopped(), redraw: redraw}
	shrunk := false
	var said messages
	for {
		select {
		case b, ok := <-chunks:
			if !ok {
				_, _ = r.out.Write(slices.Concat(s.flush(), s.reset(), said.bytes()))
				return
			}
			_, _ = r.out.Write(s.filtered(b))
			if s.asked {
				s.asked = false
				r.asked.Store(time.Now().UnixNano())
			}
			if flush.Stop(); s.holds() {
				flush.Reset(r.t.flush)
			}
			n.wrote()
		case <-flush.C:
			_, _ = r.out.Write(s.flush())
		case text := <-r.warn:
			n.add(text)
		case l := <-r.said:
			said.add(l.full)
			n.add(l.plain)
		case <-n.timer.C:
			n.quiet()
		case <-redraw.C: // a tool draws everything anew when its terminal changes size
			if shrunk = !shrunk; shrunk {
				r.resize(1)
				redraw.Reset(r.t.step)
			} else {
				r.resize(0)
			}
		case sig := <-r.sigs:
			if sig == syscall.SIGCONT { // the shell had the terminal while emu was stopped
				_, _ = sys.MakeRawKeys(r.in)
			}
			shrunk = false
			r.resize(0)
		}
	}
}

func stopped() *time.Timer {
	t := time.NewTimer(time.Hour)
	t.Stop()
	return t
}

// notice is a warning that waits for a moment to be drawn.
type notice struct {
	r      *Relay
	s      *stream
	text   string
	since  time.Time
	timer  *time.Timer // runs while the tool is quiet
	redraw *time.Timer
}

func (n *notice) add(text string) {
	n.text, n.since = text, time.Now()
	n.timer.Reset(n.r.t.quiet)
}

// wrote follows each write of the tool's: the quiet starts over, unless the warning has waited long enough.
func (n *notice) wrote() {
	if n.text == "" {
		return
	}
	if time.Since(n.since) > n.r.t.force && n.s.between() {
		n.draw()
		return
	}
	n.timer.Reset(n.r.t.quiet)
}

// quiet follows a while without output.
func (n *notice) quiet() {
	if n.s.calm() || time.Since(n.since) > n.r.t.force && n.s.between() {
		n.draw()
		return
	}
	n.timer.Reset(n.r.t.quiet)
}

func (n *notice) draw() {
	size, _ := SizeOf(n.r.in)
	_, _ = n.r.out.Write(overlay(n.text, int(size.Cols)))
	n.text = ""
	n.timer.Stop()
	n.redraw.Reset(n.r.t.show)
}

// maxMessages bounds what messages keeps: a session may run for hours after the first.
const maxMessages = 20

// messages are emu's own of a session, the latest maxMessages, each once.
type messages []string

func (m *messages) add(text string) {
	*m = append(slices.DeleteFunc(*m, func(o string) bool { return o == text }), text)
	if len(*m) > maxMessages {
		*m = slices.Delete(*m, 0, 1)
	}
}

// bytes is the messages for a terminal in raw mode, below what is on it.
func (m messages) bytes() []byte {
	var b []byte
	for _, text := range m {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
		b = append(b, "\r\n"+text+"\r\n"...)
	}
	return b
}

// overlay is what draws text's first line in reverse on the last row of a terminal of cols columns, and leaves the
// cursor, its colours and its character set as they were. The text stays short of the last column, where a terminal
// would wrap, so any character that is not ASCII, whose width a terminal decides, becomes a "?". The tool's next redraw
// of the row replaces it.
func overlay(text string, cols int) []byte {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r >= del {
			return '?'
		}
		return r
	}, text)
	if cols > 0 && len(text) > cols-1 {
		text = text[:cols-1]
	}
	// Save; last row (a terminal takes the largest it has); ASCII; erase the row; reverse; restore; bell.
	return []byte("\x1b7\x1b[999;1H\x0f\x1b(B\x1b[0m\x1b[2K\x1b[7m" + text + "\x1b[0m\x1b8\a")
}
