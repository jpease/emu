package term

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Control bytes the parser acts on.
const (
	enq = 0x05
	bel = 0x07
	can = 0x18 // ends a control sequence without running it, on every terminal that follows the VT500 parser
	sub = 0x1a // the same
	esc = 0x1b
	del = 0x7f
)

// maxSeq bounds a control sequence and a string that is read to its end before it is judged. No tool's own comes near.
const maxSeq = 4096

// state is where in the output's grammar the last byte left the stream.
type state int

const (
	ground   state = iota
	escape         // after ESC, with any intermediate bytes
	csi            // in a CSI sequence
	csiSkip        // in an over-long CSI sequence, already dropped
	oscNum         // in an OSC string, its number not complete
	strHold        // in an OSC string that is judged at its end
	strPass        // in a string that goes through as it comes
	strWhole       // in a string that goes through once it is whole
	strSkip        // in a string that is dropped
)

// stream splits a tool's output into text and control sequences, keeping its place between writes. With pass unset it
// is also the filter: it leaves out what a terminal would act on beyond drawing (dropCSI, dropOSC, every DCS, APC, PM and
// SOS string, the answerback request, a switch out of UTF-8 and the 8-bit C1 controls).
//
// An incomplete sequence is held until it is judged. flush lets the terminal have it early; a sequence that is then
// dropped is ended with CAN. An OSC string that is judged at its end never goes out early, since some terminals run a
// string that CAN ends: flush drops it.
//
// With oneWay set no tool can read the terminal, as without the relay (ttyWriter). The filter then drops every request
// and the modes that only serve a tool that reads the terminal or fills its screen, and write returns whole sequences
// only.
type stream struct {
	pass   bool // everything goes through unchanged; the stream only keeps its place
	oneWay bool
	state  state
	osc    bool // the string is an OSC, which BEL ends too

	seq    []byte // the sequence so far, unless its state streams or skips it
	sent   int    // how much of seq flush has written
	strEsc bool   // in a string, the last byte was ESC, held in seq
	char   []byte // the bytes so far of a character outside ASCII

	out   []byte
	saved bool // the tool saved the cursor and has not restored it
	sync  bool // the tool is inside a synchronized update
	asked bool // a request the terminal answers went through; the reader clears it
	modes modes
}

// write takes the tool's next output and returns what goes to the terminal, valid until the next call.
func (s *stream) write(p []byte) []byte {
	s.out = s.out[:0]
	for len(p) > 0 {
		if s.state == ground && len(s.char) == 0 {
			n := 0
			for n < len(p) && p[n] != esc && p[n] != enq && p[n] < utf8.RuneSelf {
				n++
			}
			s.out = append(s.out, p[:n]...)
			if p = p[n:]; len(p) == 0 {
				break
			}
		}
		s.next(p[0])
		p = p[1:]
	}
	return s.out
}

// filtered is write's result for the terminal: p itself when everything goes through.
func (s *stream) filtered(p []byte) []byte {
	if out := s.write(p); !s.pass {
		return out
	}
	return p
}

// holds reports whether an incomplete sequence waits that the terminal has not had.
func (s *stream) holds() bool { return !s.pass && s.sent < len(s.seq) }

// flush returns what holds reports, for the terminal. An OSC string not yet judged is dropped instead, and what flush
// returns, valid until the next write, ends what the terminal had of it.
func (s *stream) flush() []byte {
	if s.pass {
		return nil
	}
	if s.state == strHold {
		s.out = s.out[:0]
		s.skipString()
		return s.out
	}
	held := s.seq[s.sent:]
	s.sent = len(s.seq)
	return held
}

// between reports whether the terminal is between two sequences, so that another writer's bytes harm neither.
func (s *stream) between() bool {
	if s.pass {
		return s.state == ground && len(s.char) == 0
	}
	return s.state != strPass && s.sent == 0
}

// reset returns what ends a tool's hold on the terminal once its output has ended: the modes it left on, switched off.
// It is empty when there are none.
func (s *stream) reset() []byte {
	off := s.modes.off()
	if len(off) > 0 && !s.between() { // the tool was cut off inside a sequence
		off = append([]byte{can}, off...)
	}
	return off
}

// calm reports whether the tool is between two drawings as well: no saved cursor waits to be restored, which another
// writer's own save would replace, and no synchronized update is open.
func (s *stream) calm() bool { return s.between() && !s.saved && !s.sync }

// next takes one byte. Bytes outside ASCII are collected into characters first, so no byte of a character is taken for
// a control.
func (s *stream) next(b byte) {
	if b < utf8.RuneSelf {
		s.dropChar()
		s.ascii(b)
		return
	}
	s.char = append(s.char, b)
	for len(s.char) > 0 && utf8.FullRune(s.char) {
		r, n := utf8.DecodeRune(s.char)
		// U+0080 to U+009F are the C1 controls, and a lone byte of that value is their 8-bit form.
		if r > 0x9f && r != utf8.RuneError || n > 1 && r == utf8.RuneError || n == 1 && s.char[0] > 0x9f {
			s.text(s.char[:n])
		}
		s.char = append(s.char[:0], s.char[n:]...)
	}
}

// dropChar ends a character that broke off, passing its bytes as next does a lone byte.
func (s *stream) dropChar() {
	for i, b := range s.char {
		if b > 0x9f {
			s.text(s.char[i : i+1])
		}
	}
	s.char = s.char[:0]
}

// text takes a character outside ASCII.
func (s *stream) text(c []byte) {
	if s.strEsc {
		s.abortString()
	}
	switch s.state {
	case ground, strPass:
		s.out = append(s.out, c...)
	case oscNum:
		s.judgeNumber()
		s.text(c)
	case strHold, strWhole:
		if len(s.seq) >= maxSeq {
			s.skipString()
			return
		}
		s.hold(c...)
	case escape, csi, csiSkip: // no sequence has one: the sequence is broken off
		s.drop()
		s.text(c)
	}
}

func (s *stream) ascii(b byte) {
	if s.strEsc {
		if b == '\\' {
			s.endString('\\')
			return
		}
		s.abortString()
	}
	switch s.state {
	case ground:
		s.inGround(b)
	case escape:
		s.inEscape(b)
	case csi, csiSkip:
		s.inCSI(b)
	default:
		s.inString(b)
	}
}

func (s *stream) inGround(b byte) {
	switch b {
	case esc:
		s.begin()
	case enq: // the terminal would answer with its answerback text
		s.asked = s.asked || s.pass
	default:
		s.out = append(s.out, b)
	}
}

func (s *stream) begin() { s.state, s.seq, s.sent = escape, append(s.seq[:0], esc), 0 }

func (s *stream) inEscape(b byte) {
	switch {
	case b == esc: // starts over; the ESC held stands for both
	case s.control(b):
	case b < 0x30:
		s.hold(b)
	case len(s.seq) > 1: // the final byte after an intermediate one
		if s.seq[1] == '%' { // ESC % leaves UTF-8, where a character's bytes could be 8-bit controls
			s.drop()
			return
		}
		s.finish(b)
	default:
		s.introduce(b)
	}
}

// introduce takes the byte after an ESC, which says what the sequence is.
func (s *stream) introduce(b byte) {
	switch b {
	case '[':
		s.hold(b)
		s.state = csi
	case ']':
		s.hold(b)
		s.state, s.osc = oscNum, true
	case 'P', 'X', '^', '_':
		s.drop()
		s.state, s.osc = strSkip, false
		s.asked = s.asked || s.pass
	case 'Z': // the older form of the identity request
		s.drop()
	case '=', '>': // what the keypad sends
		if s.oneWay {
			s.drop()
			return
		}
		s.finish(b)
	default:
		s.saved = b == '7' || s.saved && b != '8' && b != 'c'
		if b == 'c' { // the terminal starts over
			s.modes = modes{}
		}
		s.finish(b)
	}
}

// control reports whether b is a control character inside a sequence, and takes it. CAN and SUB end the sequence; the
// terminal acts on any other at once and goes on with the sequence.
func (s *stream) control(b byte) bool {
	switch {
	case b == can || b == sub:
		s.drop()
	case b < 0x20 && b != enq:
		s.out = append(s.out, b)
	}
	return b < 0x20 || b == del
}

func (s *stream) inCSI(b byte) {
	switch {
	case b == esc:
		s.drop()
		s.begin()
	case s.control(b):
	case b >= 0x40 && s.state == csiSkip:
		s.state = ground
	case b >= 0x40:
		s.judgeCSI(b)
	case s.state == csi && len(s.seq) >= maxSeq:
		s.drop()
		s.state = csiSkip
	case s.state == csi:
		s.hold(b)
	}
}

func (s *stream) judgeCSI(final byte) {
	c := parseCSI(s.seq[2:], final)
	if c.dropped() || s.oneWay && (c.answered() || c.toolMode()) {
		s.drop()
		return
	}
	switch {
	case c.is("", 's') && len(c.params) == 0:
		s.saved = true
	case c.is("", 'u'):
		s.saved = false
	case c.is("?", 'h'), c.is("?", 'l'):
		ns := c.numbers()
		if slices.Contains(ns, 2026) {
			s.sync = final == 'h'
		}
		s.modes.private(ns, final == 'h')
	case c.is(">", 'u'):
		*s.modes.stack()++
	case c.is("<", 'u'):
		s.modes.pop(max(c.numbers()[0], 1))
	case c.answered():
		s.asked = true
	}
	s.finish(final)
}

func (s *stream) inString(b byte) {
	switch {
	case b == esc:
		s.strEsc = true
		if s.state != strSkip {
			s.hold(b)
		}
	case b == bel && s.osc:
		s.endString(b)
	case b == can || b == sub:
		if s.state == strPass {
			s.out = append(s.out, b)
			s.state = ground
			return
		}
		s.drop()
	case b < 0x20 || b == del: // no string emu passes needs one, and terminals differ on what they do with it
	default:
		s.inStringText(b)
	}
}

func (s *stream) inStringText(b byte) {
	switch {
	case s.state == oscNum && b >= '0' && b <= '9' && len(s.seq) < maxSeq:
		s.hold(b)
	case s.state == oscNum:
		s.judgeNumber()
		s.inString(b)
	case s.state == strPass:
		s.out = append(s.out, b)
	case s.state != strHold && s.state != strWhole:
	case len(s.seq) >= maxSeq:
		s.skipString()
	default:
		s.hold(b)
	}
}

// judgeNumber decides on an OSC string once its number is complete: seq is ESC ] and the digits.
func (s *stream) judgeNumber() {
	switch oscVerdict(s.seq[2:]) {
	case strPass:
		if s.oneWay {
			s.state = strWhole
			return
		}
		s.out = append(s.out, s.seq[s.sent:]...)
		s.seq, s.sent = s.seq[:0], 0
		s.state = strPass
	case strSkip:
		s.skipString()
	default:
		s.state = strHold
	}
}

func (s *stream) skipString() {
	s.drop()
	s.state = strSkip
}

// endString takes a string's end: BEL, or the backslash after an ESC.
func (s *stream) endString(b byte) {
	if s.state == oscNum { // a string of a number alone; its ESC is no digit
		held := s.strEsc
		if held {
			s.seq, s.sent = s.seq[:len(s.seq)-1], min(s.sent, len(s.seq)-1)
		}
		s.judgeNumber()
		if held && s.state != strSkip {
			s.hold(esc)
		}
	}
	s.strEsc = false
	if s.state == strHold {
		switch body := s.seq[2:]; {
		case oscColourQuery(body) && !s.oneWay:
			s.asked = true
		case oscAsks(body):
			s.drop()
			return
		}
	}
	if s.state == strSkip {
		s.state = ground
		return
	}
	s.finish(b)
}

// abortString ends a string at an ESC that starts another sequence. A string the terminal already has is closed first,
// as terminals differ on whether an ESC alone closes it.
func (s *stream) abortString() {
	s.strEsc = false
	if s.state == strPass {
		if s.sent == 0 {
			s.out = append(s.out, esc)
		}
		s.out = append(s.out, '\\')
	} else {
		s.drop()
	}
	s.begin()
}

func (s *stream) hold(b ...byte) { s.seq = append(s.seq, b...) }

// finish passes the sequence held, with its last byte.
func (s *stream) finish(final byte) {
	s.out = append(append(s.out, s.seq[s.sent:]...), final)
	s.seq, s.sent, s.state = s.seq[:0], 0, ground
}

// drop leaves the sequence held out.
func (s *stream) drop() {
	if s.sent > 0 {
		s.out = append(s.out, can)
	}
	s.asked = s.asked || s.pass
	s.seq, s.sent, s.state = s.seq[:0], 0, ground
}

// csiSeq is a CSI sequence in its parts: ESC [ private params inter final.
type csiSeq struct {
	private, inter string
	params         []byte
	final          byte
	bad            bool // its bytes are out of order, so terminals may read it differently
}

func parseCSI(body []byte, final byte) csiSeq {
	c := csiSeq{final: final}
	if len(body) > 0 && body[0] >= '<' && body[0] <= '?' {
		c.private, body = string(body[:1]), body[1:]
	}
	n := bytes.IndexFunc(body, func(r rune) bool { return r < 0x30 })
	if n < 0 {
		n = len(body)
	}
	c.params, c.inter = body[:n], string(body[n:])
	c.bad = bytes.ContainsAny(c.params, "<=>?") || bytes.ContainsFunc(body[n:], func(r rune) bool { return r >= 0x30 })
	return c
}

// is reports whether c is ESC [ private params final, without intermediate bytes.
func (c csiSeq) is(private string, final byte) bool {
	return c.private == private && c.inter == "" && c.final == final
}

// numbers are c's parameters, 0 for one left out; there is at least one.
func (c csiSeq) numbers() []int {
	var ns []int
	for _, p := range strings.Split(string(c.params), ";") {
		n, _ := strconv.Atoi(p)
		ns = append(ns, n)
	}
	return ns
}

// answered reports whether c is a request that the filter passes. The replies are numbers in a fixed form, or the
// terminal's own name, so they carry no text of the session's choice (DECISIONS D-701).
func (c csiSeq) answered() bool {
	switch c.private + c.inter + string(c.final) {
	case "c", ">c", // device attributes
		">q",        // the terminal's name and version
		"$p", "?$p", // a mode's state
		"?u": // the keyboard protocol's flags
		return true
	case "n", "?n": // the cursor's position; any other status request is dropped
		return string(bytes.TrimLeft(c.params, "0")) == "6"
	}
	return false
}

// windowReports are the CSI t requests the terminal answers: the window's state, position, sizes and titles.
var windowReports = []int{11, 13, 14, 15, 16, 18, 19, 20, 21}

// dropped reports whether c is any other request the terminal answers on the tool's input, or malformed.
func (c csiSeq) dropped() bool {
	if c.bad {
		return true
	}
	switch c.private + c.inter + string(c.final) {
	case "=c", // the terminal's unit number
		"?m",                    // the modified-keys setting
		"?S",                    // graphics limits
		"x",                     // terminal parameters
		"$w", "&u", "$u", "\"v", // presentation state, preferred character set, terminal state, displayed extent
		"*y", "'|", "#|", "#R": // area checksum, locator position, SGR stack, colour stack
		return true
	case "n", "?n":
		return !c.answered()
	case "t":
		first, _, _ := bytes.Cut(bytes.ReplaceAll(c.params, []byte(":"), []byte(";")), []byte(";"))
		n, err := strconv.Atoi(string(first))
		return len(first) > 0 && (err != nil || slices.Contains(windowReports, n))
	}
	return false
}

// readerModes are the private modes, besides inputModes, that change what a terminal sends: cursor keys and keypad,
// scrolling on the alternate screen, kitty's paste events, Windows key events, and the reports of a new colour scheme or
// size.
var readerModes = []int{1, 66, 1007, 2031, 2048, 5522, 9001}

// toolMode reports whether c sets, resets, saves or restores a mode that only serves a tool that reads the terminal or
// fills its screen: what the terminal sends, and the alternate screen.
func (c csiSeq) toolMode() bool {
	switch c.private + c.inter + string(c.final) {
	case ">u", "<u", "=u", // the keyboard protocol's flags
		">m", ">n", ">f": // modified keys
		return true
	case "?h", "?l", "?s", "?r":
		// Terminals may read a number with a subparameter, or one too large, as another mode's.
		return bytes.ContainsRune(c.params, ':') || slices.ContainsFunc(c.numbers(), func(n int) bool {
			return n > 9999 || slices.Contains(altModes, n) || slices.Contains(inputModes, n) || slices.Contains(readerModes, n)
		})
	}
	return false
}

// oscText are the OSC strings that carry free text and ask nothing: titles, the directory, links, progress and
// notifications, sized text and shell marks.
var oscText = []int{0, 1, 2, 7, 8, 9, 66, 133, 633, 777}

// oscVerdict is what happens to an OSC string of the number digits: strPass, strSkip, or strHold for one that may be a
// request, which only its text shows (oscAsks).
func oscVerdict(digits []byte) state {
	if len(digits) == 0 {
		return strPass
	}
	digits = bytes.TrimLeft(digits, "0")
	if len(digits) > 5 { // terminals may wrap such a number round to another
		return strSkip
	}
	n, _ := strconv.Atoi(string(digits))
	switch {
	case n == 52 || n == 5522, // the clipboard
		n == 1337, // iTerm2's own commands: files, clipboard, reports
		n == 5113, // kitty's file transfer
		n == 60:   // xterm's list of allowed features
		return strSkip
	case slices.Contains(oscText, n):
		return strPass
	}
	return strHold
}

// oscColourQuery reports whether an OSC string asks for the text or the background colour, which the filter passes: the
// reply is three hexadecimal numbers. body may end in the ESC of the string's end.
func oscColourQuery(body []byte) bool {
	body = bytes.TrimSuffix(bytes.TrimLeft(body, "0"), []byte{esc})
	return string(body) == "10;?" || string(body) == "11;?"
}

// oscAsks reports whether an OSC string that oscVerdict held, from its number on, has the terminal answer: a "?" stands
// for the value asked for.
func oscAsks(body []byte) bool {
	if rest, ok := bytes.CutPrefix(bytes.TrimLeft(body, "0"), []byte("99;")); ok {
		// A notification's text is free; its settings come first.
		settings, _, _ := bytes.Cut(rest, []byte(";"))
		return bytes.ContainsRune(settings, '?') || bytes.Contains(settings, []byte("report")) ||
			bytes.Contains(settings, []byte("c=1"))
	}
	return bytes.ContainsRune(body, '?')
}
