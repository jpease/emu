package term

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// vimOutput is what vim wrote to an 80x24 terminal (TERM=xterm-256color) while it opened a file, scrolled, moved and
// typed text, split the window, searched, and at vimRedraw drew everything anew (Ctrl-L).
//
//go:embed testdata/vim.raw
var vimOutput []byte

const vimRedraw = 6797

const warning = "this session ends at 14:32 (--timeout 8h)"

// At every place in vim's output where the relay would draw a warning, the warning changes the last row alone, leaves
// the cursor and the colours, and is gone after vim's next redraw.
func TestWarningOnAFullScreenTool(t *testing.T) {
	want, s := newScreen(t), &stream{}
	overlaid := overlay(sys.Named(warning), 80)
	places := 0
	for i, b := range vimOutput[:vimRedraw] {
		want.feed(s.write([]byte{b}))
		if !s.calm() || i%7 != 0 && i < vimRedraw-1 {
			continue
		}
		places++
		got := &screen{t: t, row: want.row, col: want.col, sgr: want.sgr, top: want.top, bottom: want.bottom, saved: want.saved}
		for _, r := range want.cells {
			got.cells = append(got.cells, slices.Clone(r))
		}
		got.feed(overlaid)
		if last := got.rows()[23]; strings.TrimRight(last, " ") != "emu: "+warning {
			t.Fatalf("at %d: the last row is %q", i, last)
		}
		if got.row != want.row || got.col != want.col || got.sgr != want.sgr || !slices.EqualFunc(got.cells[:23], want.cells[:23], slices.Equal) {
			t.Fatalf("at %d the warning changed more than the last row:\n%s\n%s", i, got, want)
		}
		if i == vimRedraw-1 {
			rest := (&stream{}).write(vimOutput[vimRedraw:])
			got.feed(rest)
			want.feed(rest)
			if !slices.EqualFunc(got.cells, want.cells, slices.Equal) {
				t.Errorf("vim's redraw left\n%s", strings.Join(got.rows(), "\n"))
			}
		}
	}
	if places < 200 {
		t.Errorf("only %d places tried", places)
	}
}

func TestOverlayFitsTheTerminal(t *testing.T) {
	if got := overlay("0123456789", 6); !bytes.Contains(got, []byte("m01234\x1b")) {
		t.Errorf("%q", got)
	}
}

// owner is the owner's side of a pseudo-terminal: it keeps what the terminal shows, and types.
type owner struct {
	keyboard *os.File // the master
	tty      *os.File
	mu       sync.Mutex
	shown    bytes.Buffer
}

func newOwner(t *testing.T) *owner {
	t.Helper()
	master, slave, err := Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	o := &owner{keyboard: master, tty: slave}
	if err := Resize(slave, Size{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			o.mu.Lock()
			o.shown.Write(b[:n])
			o.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	return o
}

func (o *owner) screen() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.shown.String()
}

func (o *owner) await(t *testing.T, want string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !strings.Contains(o.screen(), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %q on the terminal: %q", want, o.screen())
		}
	}
}

func (o *owner) press(keys string) { _, _ = io.WriteString(o.keyboard, keys) }

// ttyModes are the terminal's, as stty prints them.
func ttyModes(t *testing.T, tty *os.File) string {
	t.Helper()
	cmd := exec.Command("/bin/stty", "-g")
	cmd.Stdin = tty
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// run starts script on a relay on o's terminal.
func (o *owner) run(t *testing.T, tm timing, script string) (*Relay, *exec.Cmd) {
	t.Helper()
	r, err := start(o.tty, o.tty, false, tm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdin, cmd.Stdout, _ = r.Stdio()
	cmd.Stderr = cmd.Stdout
	cmd.SysProcAttr = Leader()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r.Started()
	return r, cmd
}

// Keys, signals from keys, the size and its changes, the exit status and the modes are as on the owner's own terminal.
func TestRelay(t *testing.T) {
	o := newOwner(t)
	before := ttyModes(t, o.tty)
	r, cmd := o.run(t, defaultTiming, `trap 'echo interrupted' INT; trap 'echo now $(stty size)' WINCH
echo at $(stty size); read line; echo "got $line"; while :; do read line && [ "$line" = quit ] && exit 7; done`)
	o.await(t, "at 24 80")
	if ttyModes(t, o.tty) == before {
		t.Error("the owner's terminal is not in raw mode")
	}
	o.press("hello\r")
	o.await(t, "got hello")
	o.press("\x03")
	o.await(t, "interrupted")
	if err := Resize(o.keyboard, Size{Rows: 30, Cols: 100}); err != nil {
		t.Fatal(err)
	}
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGWINCH) // the kernel sends it to the terminal's own processes
	o.await(t, "now 30 100")
	o.press("quit\r")
	if rc := sys.StatusOf(cmd.Wait()); rc != 7 {
		t.Errorf("status %d, want 7", rc)
	}
	r.Close()
	if after := ttyModes(t, o.tty); after != before {
		t.Errorf("modes %q, want %q", after, before)
	}
}

// Text shows without a wait, an incomplete sequence after a short one, and the last output whole.
func TestRelayOutput(t *testing.T) {
	o := newOwner(t)
	tm := defaultTiming
	r, cmd := o.run(t, tm, `printf 'one\033]52;c;aGk=\007two'; read x; printf 'esc\033'; read x; seq 1 20000; printf end`)
	o.await(t, "onetwo")
	o.press("\r")
	o.await(t, "esc\x1b")
	o.press("\r")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	o.await(t, "end")
	// macOS can put a second CR before a line feed on a pseudo-terminal whose output queue is full, which shows the
	// same; how often depends on how fast the relay reads.
	shown := regexp.MustCompile(`\r+\n`).ReplaceAllString(o.screen(), "\r\n")
	var want strings.Builder
	for i := 1; i <= 20000; i++ {
		fmt.Fprintf(&want, "%d\r\n", i)
	}
	want.WriteString("end")
	if !strings.Contains(shown, want.String()) {
		t.Errorf("the last output is not whole: %d lines, ending %q", strings.Count(shown, "\r\n"), shown[max(0, len(shown)-100):])
	}
}

// The terminal's answer to the tool's last request, which comes after the tool has ended, is not left for the shell.
func TestRelayDiscardsLateReplies(t *testing.T) {
	o := newOwner(t)
	r, cmd := o.run(t, defaultTiming, `printf '\033[6n'`)
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	o.await(t, "\x1b[6n")
	answered := make(chan struct{})
	go func() {
		time.Sleep(20 * time.Millisecond)
		o.press("\x1b[12;40R")
		close(answered)
	}()
	r.Close()
	<-answered
	in, err := newInput(o.tty)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, in.stop)
	o.press("ls\n")
	line := make([]byte, 100)
	n, err := in.Read(line)
	if err != nil || string(line[:n]) != "ls\n" {
		t.Errorf("the shell read %q, %v; want what was typed after the session", line[:n], err)
	}
}

// A warning waits until the tool is quiet and between two sequences, and the tool is then made to redraw. A tool that
// is never quiet gets it in the end.
func TestRelayWarns(t *testing.T) {
	tm := defaultTiming
	tm.quiet, tm.show, tm.step, tm.force = 150*time.Millisecond, 100*time.Millisecond, time.Second, time.Second
	drawn := string(overlay(sys.Named(warning), 80))
	t.Run("quiet", func(t *testing.T) {
		o := newOwner(t)
		r, cmd := o.run(t, tm, `trap 'echo redraw $(stty size)' WINCH; printf 'x\0337'; sleep 0.5; printf 'y\0338z'; while :; do sleep 0.05; done`)
		o.await(t, "x\x1b7")
		r.Warn(warning)
		o.await(t, drawn)
		if s := o.screen(); !strings.Contains(s, "y\x1b8z"+drawn) {
			t.Errorf("the warning came before the saved cursor was restored: %q", s)
		}
		o.await(t, "redraw 23 80")
		o.await(t, "redraw 24 80")
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		r.Close()
		r.Warn("late") // must not block
	})
	t.Run("busy", func(t *testing.T) {
		o := newOwner(t)
		r, cmd := o.run(t, tm, `while :; do printf .; sleep 0.02; done`)
		o.await(t, "..")
		r.Warn(warning)
		o.await(t, drawn)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
}

// A tool that is cut off leaves the terminal as it found it, and what emu said during the session is on the main screen,
// once. A message to a file does not go through the relay.
func TestRelayEnds(t *testing.T) {
	tm := defaultTiming
	tm.quiet = 50 * time.Millisecond
	o := newOwner(t)
	r, cmd := o.run(t, tm, `printf '\033[?1049h\033[?1000h\033[>1u\033[?2004hdrawn'; exec sleep 60`)
	o.await(t, "drawn")
	for range 2 {
		sys.InterjectTo(o.tty, sys.StepLine, "no network\r\n%s", sys.TryLine("emu doctor"))
	}
	o.await(t, string(overlay("emu: no network", 80)))
	log, err := os.Create(t.TempDir() + "/log")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	sys.InterjectTo(log, sys.StepLine, "to the log")
	if b, _ := os.ReadFile(log.Name()); string(b) != "\r\nemu: to the log\r\n" {
		t.Errorf("the log got %q", b)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	r.Close()
	sys.InterjectTo(o.tty, sys.StepLine, "after")
	o.await(t, "emu: after")
	_, end, _ := strings.Cut(o.screen(), string(overlay("emu: no network", 80)))
	want := "\x1b[<1u\x1b[?1049l\x1b[?1000l\x1b[?2004l\r\nemu: no network\r\n" + sys.TryLine("emu doctor") + "\r\n\r"
	if !strings.HasPrefix(end, want) {
		t.Errorf("the session's end wrote %q, want %q", end, want)
	}
}

// An emu that is killed, or panics in some goroutine, leaves the terminal's modes to the guard.
func TestModesAfterAnAbruptEnd(t *testing.T) {
	const env = "EMU_TEST_RELAY_END"
	if how := os.Getenv(env); how != "" {
		if _, err := Start(os.Stdin, os.Stdout, false); err != nil {
			t.Fatal(err)
		}
		_, _ = os.Stdout.WriteString("raw")
		time.Sleep(500 * time.Millisecond) // the parent looks meanwhile
		if how == "panic" {
			go func() { panic("in a goroutine of emu's") }()
		} else {
			_ = syscall.Kill(syscall.Getpid(), syscall.SIGKILL)
		}
		select {}
	}
	for _, how := range []string{"panic", "kill"} {
		t.Run(how, func(t *testing.T) {
			o := newOwner(t)
			before := ttyModes(t, o.tty)
			cmd := exec.Command(os.Args[0], "-test.run=^TestModesAfterAnAbruptEnd$")
			cmd.Env = append(os.Environ(), env+"="+how)
			cmd.Stdin, cmd.Stdout = o.tty, o.tty
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			o.await(t, "raw")
			if ttyModes(t, o.tty) == before {
				t.Error("the terminal is not in raw mode")
			}
			if cmd.Wait() == nil {
				t.Error("the child ended well")
			}
			for end := time.Now().Add(10 * time.Second); ttyModes(t, o.tty) != before; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("modes %q, want %q", ttyModes(t, o.tty), before)
				}
			}
		})
	}
}
