package ghctx

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// HandoffFile is the handoff note: one file in the session's HOME, beside the outbox and outside the workspace, so it
// is never exported with the work. The agent writes it at the end of its session (internal/guide): what it finished
// and where, which step needs the host and why. It is session text: emu reads it through a helper, as it reads the
// outbox, and only ever shows it (docs/design/host-tasks.md section 5.3).
const HandoffFile = "/home/agent/emu-handoff.md"

// HandoffName is the note's name in HOME on every route.
const HandoffName = "emu-handoff.md"

// MaxHandoffBytes is the longest note emu keeps. A reader returns at most MaxHandoffBytes+1 bytes of the file, so a
// note over the limit is seen to be over it and is cut.
const MaxHandoffBytes = 16 << 10

// Note is a handoff note as emu shows it. Text is sanitized: control characters are dropped and invisible ones
// written as <U+XXXX>, as the review output shows them. Untrusted is always true: Text is the session's.
type Note struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"` // the file is longer than MaxHandoffBytes; Text holds the first MaxHandoffBytes
	Untrusted bool   `json:"untrusted"`
}

// ParseNote is the note raw holds: the bytes a reader returned, at most MaxHandoffBytes+1. It reports false when
// there is no note (nothing, or only white space). A note over the limit is cut at the limit, on a character
// boundary, and says so. Invalid UTF-8 is replaced.
func ParseNote(raw []byte) (Note, bool) {
	cut := len(raw) > MaxHandoffBytes
	if cut {
		raw = raw[:MaxHandoffBytes]
		i := len(raw) - 1
		for i > len(raw)-utf8.UTFMax && i > 0 && !utf8.RuneStart(raw[i]) {
			i--
		}
		if !utf8.FullRune(raw[i:]) {
			raw = raw[:i] // a character the cut split
		}
	}
	text := sys.Sanitize(strings.ToValidUTF8(string(raw), "\uFFFD"))
	if strings.TrimSpace(text) == "" {
		return Note{}, false
	}
	return Note{Text: text, Truncated: cut, Untrusted: true}, true
}

// mdHeading is a Markdown heading line.
var mdHeading = regexp.MustCompile(`^#{1,6}[ \t]`)

// spaced is text with a blank line after each Markdown heading that has none; fenced code is left as written.
func spaced(text string) string {
	var b strings.Builder
	fenced, heading := false, false
	for line := range strings.Lines(text) {
		if heading && strings.TrimSpace(line) != "" {
			b.WriteByte('\n')
		}
		if mark := strings.TrimLeft(line, " "); strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~") {
			fenced = !fenced
		}
		heading = !fenced && mdHeading.MatchString(line)
		b.WriteString(line)
	}
	return b.String()
}

// Show is the note for a person: the text, with a blank line under each heading, between BEGIN and END lines when f is
// active (stdout is read by a program), then emu's own line when the note was cut.
func (n Note) Show(f sys.Fence) string {
	out := f.Wrap("HANDOFF NOTE", spaced(n.Text))
	if n.Truncated {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "[note cut at " + sys.Size(MaxHandoffBytes).Short() + "; the agent's file is longer]\n"
	}
	return out
}

// questionsHeading is the line that opens a note's questions section: a Markdown heading of level 1 to 3 reading
// "Questions" (internal/guide tells the agent to write exactly "## Questions").
var questionsHeading = regexp.MustCompile(`(?i)^#{1,3}[ \t]+questions[ \t]*:?[ \t]*$`)

// HasQuestions reports whether the note raw (what a reader returned, at most MaxHandoffBytes+1 bytes) has a questions
// section with something in it: the heading, then a line of text before the next heading. It is how emu reads that a session ended its turn
// to ask (docs/design/host-tasks.md section 5.4): the one bit of the note that changes what emu does, and it only
// holds the task for its answer; the note's words never choose a command, an argument or an action (rule R5).
func HasQuestions(raw []byte) bool {
	if len(raw) > MaxHandoffBytes {
		raw = raw[:MaxHandoffBytes]
	}
	open := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		switch {
		case questionsHeading.MatchString(line):
			open = true
		case strings.HasPrefix(line, "#"):
			open = false // another section: the questions heading had nothing under it
		case open && line != "":
			return true
		}
	}
	return false
}

// NoteDigest is the SHA-256 of the note raw, in hex, "" for no note: emu's way to tell that a note is the one an
// earlier session wrote (the same digest) without writing into the session's HOME (D-152).
func NoteDigest(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
