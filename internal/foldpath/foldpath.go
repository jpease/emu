// Package foldpath gives the form of a path under which names compare as on a case-insensitive macOS volume.
package foldpath

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpease/emu/internal/sys"
)

// asciiFolds is every code point outside ASCII that APFS opens as a file named in ASCII, with that name (DECISIONS
// D-570).
var asciiFolds = map[rune]string{
	0x00df: "ss", 0x017f: "s", 0x037e: ";", 0x1e9e: "ss", 0x1fef: "`", 0x212a: "k",
	0xfb00: "ff", 0xfb01: "fi", 0xfb02: "fl", 0xfb03: "ffi", 0xfb04: "ffl", 0xfb05: "st", 0xfb06: "st",
}

// Fold is the form of p under which names are compared: the spellings a case-insensitive macOS volume opens as one
// file come out equal. ASCII is lower-cased, asciiFolds are written out, characters that draw as
// nothing are dropped, and every run of other characters, accented letters composed or not included, becomes one
// U+FFFD. So two different non-ASCII names can compare equal: it only ever widens what matches, and must never be used
// to accept a path.
func Fold(p string) string {
	if strings.IndexFunc(p, func(r rune) bool { return r >= utf8.RuneSelf }) < 0 {
		return strings.ToLower(p)
	}
	out := make([]rune, 0, len(p))
	other := func() {
		if n := len(out); n == 0 || out[n-1] != unicode.ReplacementChar {
			out = append(out, unicode.ReplacementChar)
		}
	}
	for _, r := range p {
		switch s, ok := asciiFolds[r]; {
		case ok:
			out = append(out, []rune(s)...)
		case r < utf8.RuneSelf:
			out = append(out, unicode.ToLower(r))
		case sys.ShownAsCodePoint(r):
		case unicode.Is(unicode.M, r):
			// The mark and the letter before it are one character of the composed spelling.
			if n := len(out); n > 0 && out[n-1] != unicode.ReplacementChar && out[n-1] != '/' {
				out = out[:n-1]
			}
			other()
		default:
			other()
		}
	}
	return string(out)
}
