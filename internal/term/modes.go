package term

import (
	"slices"
	"strconv"
	"strings"
)

// inputModes are the private modes that change what a terminal sends: cursor keys and keypad, mouse reporting and its
// encodings, focus reporting, scrolling on the alternate screen, bracketed paste, the reports of a new colour scheme or
// size, kitty's paste events and Windows key events.
var inputModes = []int{1, 9, 66, 1000, 1001, 1002, 1003, 1004, 1005, 1006, 1007, 1015, 1016, 2004, 2031, 2048, 5522, 9001}

// altModes are the private modes that switch to the alternate screen.
var altModes = []int{47, 1047, 1049}

// modes is what a tool has switched on and not off again, of the modes that would trouble the shell after it.
type modes struct {
	input  []int  // of inputModes, in the order they came
	alt    int    // the mode that switched to the alternate screen; 0 on the main one
	pushed [2]int // keyboard flags pushed and not popped: each screen, main first, has a stack of its own
	flags  [2]int // keyboard flags set on each screen's own entry, below what was pushed
	keys   []keyMode
}

// keyMode is an xterm setting of modified keys that the tool changed: CSI > resource m resets a value (final m), and
// CSI > resource f a format (final f).
type keyMode struct {
	resource int
	final    byte
}

// screen is the index of the screen in use.
func (m *modes) screen() int {
	if m.alt != 0 {
		return 1
	}
	return 0
}

// set follows CSI = flags ; how u: how 2 adds flags, 3 removes them, and any other replaces them. What is set on a
// pushed entry goes away with it.
func (m *modes) set(params []int) {
	f := &m.flags[m.screen()]
	if *m.stack() > 0 {
		return
	}
	how := 1
	if len(params) > 1 {
		how = params[1]
	}
	switch how {
	case 2:
		*f |= params[0]
	case 3:
		*f &^= params[0]
	default:
		*f = params[0]
	}
}

// modifiedKeys follows CSI > params final, of xterm's modified keys: m sets a resource, or resets it without a value
// and all of them without parameters; n disables one; f sets a format.
func (m *modes) modifiedKeys(params []byte, ns []int, final byte) {
	if len(params) == 0 {
		m.keys = slices.DeleteFunc(m.keys, func(k keyMode) bool { return final == 'n' || k.final == final })
		if final != 'n' {
			return
		}
		ns = []int{2} // the resource CSI > n disables by default
	}
	on := final == 'n' || len(ns) > 1
	if final == 'n' {
		final = 'm'
	}
	k := keyMode{ns[0], final}
	m.keys = slices.DeleteFunc(m.keys, func(o keyMode) bool { return o == k })
	if on {
		m.keys = append(m.keys, k)
	}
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

func (m *modes) stack() *int { return &m.pushed[m.screen()] }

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
		if f := &m.flags[m.screen()]; *f != 0 {
			b.WriteString("\x1b[=0u")
			*f = 0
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
	for _, k := range m.keys {
		b.WriteString("\x1b[>" + strconv.Itoa(k.resource) + string(k.final))
	}
	m.keys = nil
	return []byte(b.String())
}
