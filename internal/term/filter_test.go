package term

import (
	"bytes"
	"strings"
	"testing"
)

func filterAll(in string) string { return string((&stream{}).write([]byte(in))) }

// oneWayAll is filterAll without the relay, in's bytes coming one at a time.
func oneWayAll(in string) string {
	s, out := &stream{oneWay: true}, []byte(nil)
	for i := range len(in) {
		out = append(out, s.write([]byte(in[i:i+1]))...)
	}
	return string(out)
}

func TestFilterPasses(t *testing.T) {
	for _, seq := range []string{
		"plain text\r\n\ttab\b", "caf\u00e9 \u2733 \U0001f600", "\x1b[1;38;5;12mred\x1b[0m", "\x1b[38:2::1:2:3m", "\x1b[12;40H\x1b[2J\x1b[K",
		"\x1b[?1049h\x1b[?1049l", "\x1b[?1000h\x1b[?1006h", "\x1b[?2004h", "\x1b[?2026h\x1b[?2026l", "\x1b7\x1b8", "\x1b[s\x1b[u", "\x1b[2 q",
		"\x1b(0qqq\x1b(B", "\x1b[>1u\x1b[<u\x1b[=5;1u", "\x1b[>4;2m", "\x1b[22;2t\x1b[23;2t", "\x1b[?5c", "\x1b[>4n", "\x1bc", "\x1b=\x1b>",
		"\x1b]8;id=1;https://example.com/?q=1\x1b\\link\x1b]8;;\x1b\\", "\x1b]0;\u2733 title?\a", "\x1b]2;t\x1b\\", "\x1b]9;4;3\a", "\x1b]11;#102030\a",
		"\x1b]4;1;rgb:10/20/30\x1b\\", "\x1b]99;i=1:p=title;Ready?\x1b\\", "\x1b]133;A\a", "\x1b[6n", "\x1b[?6n",
		"\x1b[c", "\x1b[0c", "\x1b[>c", "\x1b[>0q", "\x1b[?2026$p", "\x1b[4$p", "\x1b[?u", "\x1b]10;?\a", "\x1b]11;?\x1b\\",
	} {
		if got := filterAll("a" + seq + "z"); got != "a"+seq+"z" {
			t.Errorf("%q became %q", seq, got)
		}
	}
}

// droppedSeqs are the sequences that never reach the terminal.
var droppedSeqs = []string{
	"\x1b]52;c;aGk=\a", "\x1b]52;c;aGk=\x1b\\", "\x1b]52;c;?\a", "\x1b]052;c;aGk=\a", "\x1b]5\n2;c;aGk=\a", "\x1b]4294967348;c;aGk=\a", "\x1b]5522;type=read\x1b\\",
	"\x1b]1337;File=inline=1:AAAA\a", "\x1b]1337;ReportCellSize\x1b\\", "\x1bP+q544e\x1b\\", "\x1bP$qm\x1b\\", "\x1bPq#0\a more\x1b\\",
	"\x1b_Ga=q,i=1;AAAA\x1b\\", "\x1b^pm\x1b\\", "\x1bXsos\x1b\\",
	"\x1b[=c", "\x1bZ", "\x05", "\x1b[5n", "\x1b[?996n", "\x1b[?6;1n", "\x1b[x", "\x1b[?4m", "\x1b[?2;1;0S",
	"\x1b[14t", "\x1b[14;2t", "\x1b[18t", "\x1b[21t", "\x1b[021t", "\x1b[1$w", "\x1b[1;1;1;1;2;2*y",
	"\x1b]10;?;?;?\a", "\x1b]12;?\a", "\x1b]4;1;?\a", "\x1b]21;foreground=?\x1b\\", "\x1b]99;i=1:p=?;\x1b\\", "\x1b]50;?\a", "\x1b]60\x1b\\", "\x1b]7501;?\a", "\x1b[>4;?m",
	"\x1b%@", "\xc2\x9d", "\x9d", "\x9b", "\x1b[6?n", "\x1b[" + strings.Repeat("1;", maxSeq) + "m", "\x1b]11;" + strings.Repeat("x", 2*maxSeq) + "\a",
	"\x1b[12\x18", "\x1b]11;\x1a", "\x1bPtmux;\x1b\x1b]52;c;aGk=\a",
}

func TestFilterDrops(t *testing.T) {
	for _, seq := range droppedSeqs {
		if got := filterAll("a" + seq + "z"); got != "az" {
			t.Errorf("%q became %q, want it gone", seq, got)
		}
	}
}

func TestOneWayPasses(t *testing.T) {
	for _, seq := range []string{
		"plain text\r\n\ttab\b", "caf\u00e9 \u2733 \U0001f600", "\x1b[1;38;5;12mred\x1b[0m", "\x1b[38:2::1:2:3m", "\x1b[12;40H\x1b[2J\x1b[K",
		"\x1b[?25l\x1b[?25h", "\x1b[?2026h\x1b[?2026l", "\x1b7\x1b8", "\x1b[s\x1b[u", "\x1b[2 q", "\x1b(0qqq\x1b(B",
		"\x1b]8;id=1;https://example.com/?q=1\x1b\\link\x1b]8;;\x1b\\", "\x1b]0;\u2733 title?\a", "\x1b]2;t\x1b\\", "\x1b]0\a", "\x1b]9;4;3\a",
		"\x1b]11;#102030\a", "\x1b]99;i=1:p=title;Ready?\x1b\\", "\x1b]133;A\a",
	} {
		if got := oneWayAll("a" + seq + "z"); got != "a"+seq+"z" {
			t.Errorf("%q became %q", seq, got)
		}
	}
}

// Without the relay no tool reads the terminal: the requests the relay passes go too, as do the modes that change what
// the terminal sends and the alternate screen.
func TestOneWayDrops(t *testing.T) {
	for _, seq := range append([]string{
		"\x1b[6n", "\x1b[?6n", "\x1b[c", "\x1b[0c", "\x1b[>c", "\x1b[>0q", "\x1b[?2026$p", "\x1b[4$p", "\x1b[?u", "\x1b]10;?\a", "\x1b]11;?\x1b\\",
		"\x1b[?1049h", "\x1b[?1049l", "\x1b[?47h", "\x1b[?1047h", "\x1b[?1000h", "\x1b[?1003;1006h", "\x1b[?1004h", "\x1b[?2004h", "\x1b[?2004l",
		"\x1b[?25;1000h", "\x1b[?1000r", "\x1b[?1h\x1b=", "\x1b[?1l\x1b>", "\x1b[?2031h", "\x1b[?2048h", "\x1b[?1000:1h", "\x1b[?66536h",
		"\x1b[>1u", "\x1b[<u", "\x1b[=5;1u", "\x1b[>4;2m", "\x1b[>4n", "\x1b]0;" + strings.Repeat("x", 2*maxSeq) + "\a",
	}, droppedSeqs...) {
		if got := oneWayAll("a" + seq + "z"); got != "az" {
			t.Errorf("%q became %q, want it gone", seq, got)
		}
	}
}

// emu's own lines go to the same terminal between two writes, so nothing of a sequence goes out before its end.
func TestOneWayHoldsAnUnfinishedSequence(t *testing.T) {
	for _, seq := range []string{"\x1b", "\x1b(", "\x1b[31", "\x1b]", "\x1b]0", "\x1b]0;title", "\x1b]8;;https://example.com\x1b", "\x1b]11;#10", "\x1bPq", "\xe2\x9c"} {
		if got := oneWayAll("a" + seq); got != "a" {
			t.Errorf("%q left %q", seq, got)
		}
	}
	if got := oneWayAll("\x1b]0;title\x1b[31mred"); got != "\x1b[31mred" {
		t.Errorf("a title cut short left %q", got)
	}
}

// What a terminal does at once stays when the sequence around it goes, and a string cut short by another sequence is
// closed first.
func TestFilterMixed(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\x1b[5\r\nn", "\r\n"},
		{"\x1b]0;title\x1b]52;c;aGk=\a.", "\x1b]0;title\x1b\\."},
		{"\x1b]0;title\x1b[31mred", "\x1b]0;title\x1b\\\x1b[31mred"},
		{"\x1b]52;c;aG\x1b[31mred", "\x1b[31mred"},
		{"\x1b[1\u2733", "\u2733"},
		{"\xe2\x9d52;c;aGk=\a", "\xe252;c;aGk=\a"},
		{"\x1b\x1b[31m", "\x1b[31m"},
	} {
		if got := filterAll(tc.in); got != tc.want {
			t.Errorf("%q became %q, want %q", tc.in, got, tc.want)
		}
	}
}

// An incomplete sequence goes out when it is flushed, a lone ESC too. One that turns out to be dropped is ended. An
// OSC string that is judged at its end is dropped instead, as it may be a query.
func TestFlush(t *testing.T) {
	for _, tc := range []struct {
		first         string
		holds         bool
		flushed, rest string
		want          string
	}{
		{"a\x1b", true, "\x1b", "", ""},
		{"\x1b[3", true, "\x1b[3", "1mred", "1mred"},
		{"\x1b", true, "\x1b", "]52;c;aGk=\ab", "\x18b"},
		{"\x1b]5", true, "\x1b]5", "2;c;aGk=\ab", "\x18b"},
		{"\x1b]12;", true, "", "?\ab", "b"},
		{"\x1b]4;1;?", true, "", "\ab", "b"},
		{"\x1b]4;1;?\x1b", true, "", "\\b", "b"},
		{"\x1b]4;1;?\x1b", true, "", "[31mb", "\x1b[31mb"},
		{"\x1b]0;t\x1b", true, "\x1b", "\\b", "\\b"},
		{"\x1b]0;t\x1b", true, "\x1b", "[31mb", "\\\x1b[31mb"},
		{"\x1b]52;c;aGk", false, "", "=\ab", "b"},
	} {
		s := &stream{}
		s.write([]byte(tc.first))
		if s.holds() != tc.holds {
			t.Errorf("%q: holds %v", tc.first, s.holds())
		}
		if got := string(s.flush()); got != tc.flushed {
			t.Errorf("%q flushed %q, want %q", tc.first, got, tc.flushed)
		}
		if tc.flushed != "" && s.between() {
			t.Errorf("%q: a warning would land inside the sequence", tc.first)
		}
		if got := string(s.write([]byte(tc.rest))); got != tc.want {
			t.Errorf("%q then %q gave %q, want %q", tc.first, tc.rest, got, tc.want)
		}
	}
}

// A query whose number went out before its text came is ended at the next flush, and no more of it goes out.
func TestFlushAfterTheOSCNumber(t *testing.T) {
	s := &stream{}
	s.write([]byte("\x1b]4"))
	got := string(s.flush())
	got += string(s.write([]byte(";1;?")))
	got += string(s.flush())
	got += string(s.write([]byte("\ab")))
	if want := "\x1b]4\x18b"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCalm(t *testing.T) {
	for in, want := range map[string]bool{
		"text": true, "\x1b7": false, "\x1b7\x1b8": true, "\x1b[s": false, "\x1b[s\x1b[u": true,
		"\x1b[?2026h": false, "\x1b[?2026h\x1b[?2026l": true, "\x1b]0;ti": false, "\x1b]0;ti\a": true,
	} {
		for _, pass := range []bool{false, true} {
			s := &stream{pass: pass}
			if s.write([]byte(in)); s.calm() != want {
				t.Errorf("after %q (unfiltered %v) calm is %v", in, pass, !want)
			}
		}
	}
}

// The terminal gets back what the tool left on and nothing else.
func TestReset(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"text\x1b[31m\x1b[?25l", ""},
		{"\x1b[?1049h\x1b[?1000;1006h\x1b[?2004h\x1b[?1004h", "\x1b[?1049l\x1b[?1000l\x1b[?1006l\x1b[?2004l\x1b[?1004l"},
		{"\x1b[?1049h\x1b[?1000h\x1b[?2004h\x1b[?2004l\x1b[?1000l\x1b[?1049l", ""},
		{"\x1b[?47h", "\x1b[?47l"},
		{"\x1b[>1u\x1b[>5u\x1b[<u", "\x1b[<1u"},
		{"\x1b[>1u\x1b[<9u", ""},
		{"\x1b[=5;1u", "\x1b[=0u"},
		{"\x1b[=5u\x1b[=0u", ""},
		{"\x1b[=5;2u\x1b[=1;3u", "\x1b[=0u"},
		{"\x1b[=5;2u\x1b[=5;3u", ""},
		{"\x1b[>1u\x1b[=5u\x1b[<u", ""}, // popping discards what was set on the pushed entry
		{"\x1b[?1049h\x1b[=5u", "\x1b[=0u\x1b[?1049l"},
		{"\x1b[>4;2m\x1b[>1;1m", "\x1b[>4m\x1b[>1m"},
		{"\x1b[>4;2m\x1b[>4m", ""},
		{"\x1b[>4;2m\x1b[>m", ""},
		{"\x1b[>4n", "\x1b[>4m"},
		{"\x1b[>4;1f", "\x1b[>4f"},
		{"\x1b[?2031h\x1b[?2048h\x1b[?1h", "\x1b[?2031l\x1b[?2048l\x1b[?1l"},
		{"\x1b=", "\x1b[?66l"},
		{"\x1b=\x1b>", ""},
		{"\x1b[>1u\x1b[?1049h\x1b[>5u\x1b[>5u", "\x1b[<2u\x1b[?1049l\x1b[<1u"},
		{"\x1b[?1049h\x1b[?1003h\x1b[>1u\x1bc", ""},
		{"\x1b[?2004h\x1b]0;tit", "\x18\x1b[?2004l"},
	} {
		for _, pass := range []bool{false, true} {
			s := &stream{pass: pass}
			s.write([]byte(tc.in))
			if got := string(s.reset()); got != tc.want {
				t.Errorf("after %q (unfiltered %v): %q, want %q", tc.in, pass, got, tc.want)
			}
		}
	}
}

// The filter gives the same output however the input is cut, and finds nothing more to drop in its own output.
func FuzzFilter(f *testing.F) {
	for _, s := range []string{"\x1b]52;c;aGk=\a", "\x1b]0;\u2733\x1b]52;c\x1b\\", "\x1bP1$q\x1b\\x", "\x1b[5\nn\xe2\x9d\x9d", "\x1b]4;\x1b[31m", "\x1b[?25;1049h\x1b[6n", "\x1b]0;a\x1b]8;;b\a"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		in = append(bytes.Clone(in), can, '.') // ends whatever in leaves open
		whole := filterAll(string(in))
		s, cut := &stream{}, []byte(nil)
		for i := range in {
			cut = append(cut, s.write(in[i:i+1])...)
		}
		if string(cut) != whole {
			t.Errorf("%q: whole %q, by byte %q", in, whole, cut)
		}
		if again := filterAll(whole); again != whole {
			t.Errorf("%q: filtered %q, twice %q", in, whole, again)
		}
		for _, bad := range []string{"\x1b]52;", "\x1b]1337;", "\x1bP", "\x1b_", "\x1b[21t"} {
			if bytes.Contains([]byte(whole), []byte(bad)) {
				t.Errorf("%q: %q got through", in, bad)
			}
		}
		oneWay := oneWayAll(string(in))
		s = &stream{oneWay: true}
		if got := string(s.write(in)); got != oneWay {
			t.Errorf("%q without the relay: whole %q, by byte %q", in, got, oneWay)
		}
		if again := oneWayAll(oneWay); again != oneWay {
			t.Errorf("%q without the relay: filtered %q, twice %q", in, oneWay, again)
		}
		for _, bad := range []string{"\x1b]52;", "\x1b]1337;", "\x1bP", "\x1b_", "\x1b[21t", "\x1b[6n", "\x1b[c", "\x1b[?1049h", "\x1b[>1u"} {
			if strings.Contains(oneWay, bad) {
				t.Errorf("%q without the relay: %q got through", in, bad)
			}
		}
	})
}
