package sys

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
)

// LineKind is what a line of emu's own says about itself. The prefixes, their colours and when each is used are in
// docs/reference/output-style.md; nothing outside this file writes one.
type LineKind int

const (
	StepLine  LineKind = iota // what emu is doing or has done: "==>"
	NoteLine                  // worth knowing, nothing is wrong: "note:"
	WarnLine                  // something is at risk and emu carries on: "warning:"
	ErrorLine                 // emu stopped, or a step of it failed: "error:"
)

// kinds are each LineKind's prefix and its SGR colour.
var kinds = [...]struct{ prefix, colour string }{
	StepLine:  {"==>", "1;32"},
	NoteLine:  {"note:", "1;36"},
	WarnLine:  {"warning:", "1;33"},
	ErrorLine: {"error:", "1;31"},
}

// Say writes one message of kind k to w: the prefix, the message and a newline. A command the reader should run goes
// on its own line, as TryLine builds it.
func Say(w io.Writer, k LineKind, format string, a ...any) {
	_, _ = io.WriteString(w, message(colourOn(w), k, fmt.Sprintf(format, a...))+"\n")
}

// Info says a step on standard error, above the status line when one is showing.
func Info(format string, a ...any) { Say(Stderr(), StepLine, format, a...) }

// Note says a note on standard error.
func Note(format string, a ...any) { Say(Stderr(), NoteLine, format, a...) }

// Warn says a warning on standard error.
func Warn(format string, a ...any) { Say(Stderr(), WarnLine, format, a...) }

// Section says on w a step that opens a new phase: a blank line, then the step.
func Section(w io.Writer, format string, a ...any) {
	_, _ = io.WriteString(w, "\n")
	Say(w, StepLine, format, a...)
}

// Interject says on standard error a line that lands inside another program's output, where a session's tool owns the
// terminal.
func Interject(k LineKind, format string, a ...any) { InterjectTo(Stderr(), k, format, a...) }

// through is InterjectThrough's func; nil without a relay.
var through atomic.Pointer[func(plain, full string) bool]

// InterjectThrough sends what Interject and InterjectTo would write to a terminal to say, until undo is called: the
// session's tool draws on that terminal behind a relay, which knows where a line fits. full is the line in the
// terminal's colours. When say reports false the line is written as without it.
func InterjectThrough(say func(plain, full string) bool) (undo func()) {
	through.Store(&say)
	return func() { through.CompareAndSwap(&say, nil) }
}

// InterjectTo is Interject on w: "emu:" names the speaker, a step has no other prefix, and the CR LF on both sides
// keep the line whole on a terminal in raw mode.
func InterjectTo(w io.Writer, k LineKind, format string, a ...any) {
	plain := fmt.Sprintf(format, a...)
	msg := plain
	if k != StepLine {
		plain, msg = message(false, k, msg), message(colourOn(w), k, msg)
	}
	if say := through.Load(); say != nil {
		if f, ok := w.(*os.File); ok && IsTTY(f) && (*say)(Named(plain), Named(msg)) {
			return
		}
	}
	_, _ = io.WriteString(w, "\r\n"+Named(msg)+"\r\n")
}

// Named is msg as emu says it inside another program's output.
func Named(msg string) string { return "emu: " + msg }

// RunJoint joins a message and its command in the one-line form a program reads (--json, a stored record).
const RunJoint = "; run: "

// TryLine is the line under a message that names the command following up on it.
func TryLine(command string) string { return "  try: " + command }

// Mark is word, the status of a check, in k's colour when w takes colour. Pad word before: the codes take no width.
func Mark(w io.Writer, k LineKind, word string) string {
	if !colourOn(w) {
		return word
	}
	return paint(kinds[k].colour, word)
}

// message is msg with k's prefix; with colour it also marks the try lines.
func message(colour bool, k LineKind, msg string) string {
	prefix := kinds[k].prefix
	if colour {
		prefix = paint(kinds[k].colour, prefix)
		msg = strings.ReplaceAll(msg, tryMark, "\n  "+paint("1", "try:")+" ")
	}
	return prefix + " " + msg
}

func paint(sgr, s string) string { return "\x1b[" + sgr + "m" + s + "\x1b[0m" }

// colourOn reports whether w is a terminal that takes colour. NO_COLOR with any value, and TERM=dumb, turn it off.
func colourOn(w io.Writer) bool {
	var f *os.File
	switch v := w.(type) {
	case *os.File:
		f = v
	case statusWriter:
		f = os.Stderr
	default:
		return false
	}
	return os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && IsTTY(f)
}
