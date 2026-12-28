package term

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// screen is a terminal of 24 rows and 80 columns that knows the sequences vim used in testdata/vim.raw and those of a
// warning; any other fails the test.
type screen struct {
	t           *testing.T
	cells       [][]string // a character and its attributes
	row, col    int
	sgr         string
	top, bottom int
	saved       struct {
		row, col int
		sgr      string
	}
}

func newScreen(t *testing.T) *screen {
	s := &screen{t: t, bottom: 23}
	for range 24 {
		s.cells = append(s.cells, blankRow())
	}
	return s
}

func blankRow() []string { return slices.Repeat([]string{" "}, 80) }

// rows is the screen's text without attributes.
func (s *screen) rows() []string {
	out := make([]string, len(s.cells))
	for i, r := range s.cells {
		for _, c := range r {
			ch, _, _ := strings.Cut(c, "\x00")
			out[i] += ch
		}
	}
	return out
}

func (s *screen) String() string {
	return fmt.Sprintf("%q %d,%d %q %d-%d", s.cells, s.row, s.col, s.sgr, s.top, s.bottom)
}

func (s *screen) feed(p []byte) {
	for len(p) > 0 {
		if p[0] == esc {
			p = p[s.sequence(p):]
			continue
		}
		r, n := utf8.DecodeRune(p)
		p = p[n:]
		switch {
		case r == '\r':
			s.col = 0
		case r == '\n':
			if s.row == s.bottom {
				s.shift(s.top, -1)
			} else {
				s.row++
			}
		case r == '\b':
			s.col--
		case r < 0x20:
		default:
			if s.col == 80 {
				s.feed([]byte("\r\n"))
			}
			s.cells[s.row][s.col] = string(r) + "\x00" + s.sgr
			s.col++
		}
	}
}

// shift moves the lines from row to the scroll region's end by n: down for n above 0, else up.
func (s *screen) shift(from, n int) {
	for ; n < 0; n++ {
		s.cells = slices.Insert(slices.Delete(s.cells, from, from+1), s.bottom, blankRow())
	}
	for ; n > 0; n-- {
		s.cells = slices.Insert(slices.Delete(s.cells, s.bottom, s.bottom+1), from, blankRow())
	}
}

// sequence runs the one p starts with and returns its length.
func (s *screen) sequence(p []byte) int {
	switch p[1] {
	case '7':
		s.saved.row, s.saved.col, s.saved.sgr = s.row, s.col, s.sgr
		return 2
	case '8':
		s.row, s.col, s.sgr = s.saved.row, s.saved.col, s.saved.sgr
		return 2
	case '=', '>':
		return 2
	case '(':
		return 3
	case '[':
	default:
		s.t.Fatalf("unknown sequence %q", p[:min(len(p), 20)])
	}
	end := 2 + bytes.IndexFunc(p[2:], func(r rune) bool { return r >= 0x40 })
	body, final := string(p[2:end]), p[end]
	if strings.ContainsAny(body, "?>") {
		return end + 1
	}
	arg := func(i, def int) int {
		if f := strings.Split(body, ";"); i < len(f) && f[i] != "" {
			n, _ := strconv.Atoi(f[i])
			return n
		}
		return def
	}
	switch final {
	case 'H':
		s.row, s.col = min(arg(0, 1), 24)-1, min(arg(1, 1), 80)-1
	case 'C':
		s.col = min(s.col+arg(0, 1), 79)
	case 'K':
		from := s.col
		if arg(0, 0) == 2 {
			from = 0
		}
		copy(s.cells[s.row][from:], blankRow())
	case 'J':
		for i := range s.cells {
			s.cells[i] = blankRow()
		}
	case 'L':
		s.shift(s.row, arg(0, 1))
	case 'M':
		s.shift(s.row, -arg(0, 1))
	case 'r':
		s.top, s.bottom, s.row, s.col = arg(0, 1)-1, arg(1, 24)-1, 0, 0
	case 'm':
		if s.sgr += "[" + body; body == "" || body == "0" {
			s.sgr = ""
		}
	case 't':
	default:
		s.t.Fatalf("unknown sequence %q", p[:end+1])
	}
	return end + 1
}
