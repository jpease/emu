package sys

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Refusal is emu stopping on purpose. main prints it as "error: <What>" then "  try: <Try>", so a refusal always
// names the command that fixes it. Try is a runnable command line (emu, sudo, brew ...), never prose. The one
// exception is RefuseNoTry's, whose Try is empty and which prints only What.
type Refusal struct{ What, Try string }

func (r Refusal) Error() string {
	if r.Try == "" {
		return r.What
	}
	return r.What + "\n" + TryLine(r.Try)
}

// tryMark is what stands between a message and the command of its try line.
const tryMark = "\n  try: "

// RefusalOf is the refusal whose Error text is msg, for a refusal that crossed a boundary as a string; a text with no
// try line is a RefuseNoTry's.
func RefusalOf(msg string) Refusal {
	what, try, _ := strings.Cut(msg, tryMark)
	return Refusal{What: what, Try: try}
}

// Refuse builds a Refusal; what says why emu stopped, try is the command that gets past it.
func Refuse(what, try string) error { return Refusal{What: what, Try: try} }

// RefuseNoTry builds a Refusal for a stop that no command gets past, such as a size ceiling the data exceeds: the
// owner can only change the data or the disk. Where a command fixes the stop, use Refuse and name it.
func RefuseNoTry(what string) error { return Refusal{What: what} }

// noInput is the global --no-input switch: no command may prompt.
var noInput bool

// SetNoInput turns --no-input on or off for every Console made afterwards.
func SetNoInput(on bool) { noInput = on }

// Console is where emu may ask the user a question: stdin and a stream to write the question on.
type Console struct {
	In      io.Reader
	Out     io.Writer
	TTY     bool // In is a terminal
	OutTTY  bool // stdout is a terminal: a person sees what emu prints, not a program reading it
	NoInput bool // --no-input: never ask, whatever In is
}

// StdConsole is the process's own terminal, honouring --no-input.
func StdConsole() Console {
	return Console{In: os.Stdin, Out: os.Stderr, TTY: IsTTY(os.Stdin), OutTTY: IsTTY(os.Stdout), NoInput: noInput}
}

// CanAsk reports whether a question can be put to a person.
func (c Console) CanAsk() bool { return c.TTY && !c.NoInput }

// Gate refuses, naming try, when what needs a confirmation that cannot be asked: --no-input, or no terminal. It
// returns nil when asking is possible. It reads nothing, so a closed or piped stdin never blocks.
func (c Console) Gate(what, try string) error {
	switch {
	case c.NoInput:
		return Refuse(what+" needs a confirmation, and --no-input forbids asking", try)
	case !c.TTY:
		return Refuse(what+" needs a confirmation, and there is no terminal", try)
	}
	return nil
}

// Override lets flag, an override of a security gate (emu import --accept-risky, emu denied --allow --yes, emu
// outbox --file --yes), through only when a person is at a terminal: stdin and stdout are terminals and --no-input is
// off. unattended is the host policy naming the override in unattended_overrides, which lets it through anyway. A
// refusal's try is review, the command that shows what the override would let through, never the override itself:
// a program driving emu (a lead agent) reads text the session wrote and must not be handed the way past the gate.
func (c Console) Override(flag string, unattended bool, review string) error {
	if unattended {
		return nil
	}
	return c.OverrideAttended(flag, "policy.toml unattended_overrides can allow it unattended", review)
}

// OverrideAttended is Override for a flag that no policy lets through without a person; note is what the refusal says
// about getting by without one.
func (c Console) OverrideAttended(flag, note, review string) error {
	why := ""
	switch {
	case c.NoInput:
		why = "--no-input is set"
	case !c.TTY || !c.OutTTY:
		why = "stdin or stdout is not a terminal"
	default:
		return nil
	}
	return Refuse(flag+" overrides a security check and needs a person at a terminal, but "+why+
		" ("+note+"); review what it would let through", review)
}

// Ask writes question and "[y/N]" and reads one line; only y or yes accepts, and end of input declines.
func (c Console) Ask(question string) (bool, error) {
	_, _ = fmt.Fprintf(c.Out, "%s [y/N] ", question)
	line, err := bufio.NewReader(c.In).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes", nil
}

// Confirm settles a step that needs the owner's say: skip (the command's --yes or --force) accepts it unasked;
// otherwise it is Gated, then asked. what words the refusal, try is the command that skips the question.
func (c Console) Confirm(skip bool, question, what, try string) (bool, error) {
	if skip {
		return true, nil
	}
	if err := c.Gate(what, try); err != nil {
		return false, err
	}
	return c.Ask(question)
}

// invocation is the command line being run, as ParseCommand found it: the command words, then everything after
// them with --no-input removed. Refusals that say "run this again with --force" are built from it.
var invocation struct{ path, rest []string }

// SetInvocation records the command path (e.g. rm, or vm doctor) and its arguments.
func SetInvocation(path, rest []string) { invocation.path, invocation.rest = path, rest }

// Rerun is the running command again with flags added right after its name, so the flags can never fall behind a
// "--" that hands the rest of the line to a tool: Rerun("--force") during `emu rm /r` is "emu rm --force /r".
func Rerun(flags ...string) string {
	words := append(append(append([]string{"emu"}, invocation.path...), flags...), invocation.rest...)
	for i, w := range words {
		words[i] = ShellQuote(w)
	}
	return strings.Join(words, " ")
}
