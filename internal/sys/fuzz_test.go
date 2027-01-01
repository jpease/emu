package sys

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// FuzzTOMLString: TOML reads the string back (a byte that is not UTF-8 as U+FFFD), and nothing in it is a character
// SanitizeLine changes.
func FuzzTOMLString(f *testing.F) {
	for _, s := range []string{"plain", `a:b "q" \n`, "\x00\x1b[31m\x7f\n\r\t", "\u202e\u0085\ufeff", "\U000e0041\U0001ffff", "\xff", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q := TOMLString(s)
		var doc struct{ V string }
		if _, err := toml.Decode("v = "+q, &doc); err != nil || doc.V != string([]rune(s)) {
			t.Errorf("TOMLString(%q) = %s reads back as %q, %v", s, q, doc.V, err)
		}
		if SanitizeLine(q) != q {
			t.Errorf("TOMLString(%q) = %q carries a character SanitizeLine changes", s, q)
		}
	})
}

// FuzzSanitize: the output carries no C0 control (but tab and newline), no DEL, no C1, bidi or other rune that
// ShownAsCodePoint lists; SanitizeLine also carries no newline, carriage return or tab; both are idempotent.
func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		"plain", "a\x1b[31mred\x1b[0m", "tab\there\nnew\r\n", "\u202etxt\u202c", "\u200bzero\u2060width\ufeff",
		"\u0085next\u009bcsi", "\U000e0041tag", "\ufdd0\U0001ffff", "\u3164filler", "\xff\xfe bad utf8", "<U+202E> literal", "",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for name, out := range map[string]string{"Sanitize": Sanitize(s), "SanitizeLine": SanitizeLine(s)} {
			for _, r := range out {
				if (r < 0x20 && r != '\t' && r != '\n') || r == 0x7f || ShownAsCodePoint(r) {
					t.Errorf("%s(%q) = %q carries U+%04X", name, s, out, r)
				}
			}
		}
		if l := SanitizeLine(s); strings.ContainsAny(l, "\n\r\t") {
			t.Errorf("SanitizeLine(%q) = %q has a line or tab character", s, l)
		}
		if o := Sanitize(s); Sanitize(o) != o {
			t.Errorf("Sanitize is not idempotent on %q", s)
		}
		if o := SanitizeLine(s); SanitizeLine(o) != o {
			t.Errorf("SanitizeLine is not idempotent on %q", s)
		}
	})
}
