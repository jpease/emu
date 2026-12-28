package term

import (
	"slices"
	"strconv"
	"strings"
)

// inputModes are the private modes that change what a terminal sends: mouse reporting and its encodings, focus
// reporting and bracketed paste.
var inputModes = []int{9, 1000, 1001, 1002, 1003, 1004, 1005, 1006, 1015, 1016, 2004}

// altModes are the private modes that switch to the alternate screen.
var altModes = []int{47, 1047, 1049}

// modes is what a tool has switched on and not off again, of the modes that would trouble the shell after it.
type modes struct {
	input  []int  // of inputModes, in the order they came
	alt    int    // the mode that switched to the alternate screen; 0 on the main one
	pushed [2]int // keyboard flags pushed and not popped: each screen, main first, has a stack of its own
}

// private follows CSI ? params h, or l when on is unset.
func (m *modes) private(params []int, on bool) {
	for _, n := range params {
		switch {
		case slices.Contains(altModes, n) && on:
			m.alt = n
		case slices.Contains(altModes, n):
			m.alt = 0
		case slices.Contains(inputModes, n):
			m.input = slices.DeleteFunc(m.input, func(o int) bool { return o == n })
			if on {
				m.input = append(m.input, n)
			}
		}
	}
}

func (m *modes) stack() *int {
	if m.alt != 0 {
		return &m.pushed[1]
	}
	return &m.pushed[0]
}

// pop follows CSI < n u.
func (m *modes) pop(n int) { *m.stack() = max(*m.stack()-n, 0) }

// off is what switches everything off again; empty when nothing is on.
func (m *modes) off() []byte {
	var b strings.Builder
	pop := func() {
		if n := *m.stack(); n > 0 {
			b.WriteString("\x1b[<" + strconv.Itoa(n) + "u")
			m.pop(n)
		}
	}
	pop()
	if m.alt != 0 {
		b.WriteString("\x1b[?" + strconv.Itoa(m.alt) + "l")
		m.alt = 0
		pop()
	}
	for _, n := range m.input {
		b.WriteString("\x1b[?" + strconv.Itoa(n) + "l")
	}
	m.input = nil
	return []byte(b.String())
}
