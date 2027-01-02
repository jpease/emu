package term

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const setClipboard = "\x1b]52;c;aGk=\a"

// everyByte holds each byte value once.
func everyByte() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func TestOutputFiltersTheTerminalAlone(t *testing.T) {
	for _, stdoutShown := range []bool{true, false} {
		o := newOwner(t)
		file, err := os.Create(filepath.Join(t.TempDir(), "out"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		var shown, kept io.Writer
		if stdoutShown {
			shown, kept = Output(o.tty, file, false)
		} else {
			kept, shown = Output(file, o.tty, false)
		}
		if _, err := kept.Write(everyByte()); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(shown, "a"+setClipboard+"\x1b[6n\x1b[31mb."); err != nil {
			t.Fatal(err)
		}
		o.await(t, "b.")
		if got := o.screen(); got != "a\x1b[31mb." {
			t.Errorf("stdout on the terminal %v: it got %q", stdoutShown, got)
		}
		if got, err := os.ReadFile(file.Name()); err != nil || !bytes.Equal(got, everyByte()) {
			t.Errorf("stdout on the terminal %v: the file got %q, %v", stdoutShown, got, err)
		}
	}
}

func TestOutputLeavesPipesExact(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var captured bytes.Buffer
	out, errOut := Output(&captured, w, false)
	_, _ = out.Write(everyByte())
	_, _ = errOut.Write(everyByte())
	_ = w.Close()
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, everyByte()) {
		t.Errorf("the pipe got %q, %v", got, err)
	}
	if !bytes.Equal(captured.Bytes(), everyByte()) {
		t.Errorf("the writer got %q", captured.Bytes())
	}
}

// A program whose stdout and stderr are one terminal keeps the order of what it writes to them, also when the two were
// opened apart.
func TestOutputKeepsTheOrderOnOneTerminal(t *testing.T) {
	o := newOwner(t)
	again, err := os.OpenFile(o.tty.Name(), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	cmd := exec.Command("/bin/sh", "-c", `i=0; while [ $i -lt 50 ]; do printf "o$i,"; printf "e$i," >&2; i=$((i+1)); done; printf .`)
	cmd.Stdout, cmd.Stderr = Output(o.tty, again, false)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	o.await(t, ".")
	var want strings.Builder
	for i := range 50 {
		n := string(rune('0'+i/10)) + string(rune('0'+i%10))
		n = strings.TrimPrefix(n, "0")
		want.WriteString("o" + n + ",e" + n + ",")
	}
	if got := o.screen(); got != want.String()+"." {
		t.Errorf("the terminal got %q", got)
	}
}

func TestOutputUnfiltered(t *testing.T) {
	o := newOwner(t)
	out, errOut := Output(o.tty, o.tty, true)
	_, _ = io.WriteString(out, setClipboard)
	_, _ = io.WriteString(errOut, "\x1b[6n.")
	o.await(t, ".")
	if got := o.screen(); got != setClipboard+"\x1b[6n." {
		t.Errorf("the terminal got %q", got)
	}
}

// A terminal that is gone costs the tool its output there and not its exit status.
func TestOutputToALostTerminal(t *testing.T) {
	o := newOwner(t)
	out, _ := Output(o.tty, os.Stderr, false)
	_ = o.tty.Close()
	cmd := exec.Command("/bin/sh", "-c", "echo text")
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		t.Errorf("the tool's status: %v", err)
	}
}
