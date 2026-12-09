package ghctx

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"
	"unicode/utf8"
)

// FuzzParseDraft: a draft ParseDraft accepts never carries a rune unsafeRune refuses, has a known op and at most the
// documented limits, and records the checksum of the bytes it was read from (the filed record keys on it).
func FuzzParseDraft(f *testing.F) {
	for _, seed := range []string{
		"---\ntitle: Task: add the check\nlabels: [type:task, 'priority:P2']\n---\n## Description\nbody\n",
		"---\r\ntitle: \"x\"\r\n---\r\n\U0001F468\u200d\U0001F469 \u200c",
		"---\nop: comment\nissue: 12\n---\nhello",
		"---\nop: add-label\nissue: 12\nlabels: a, b\n---\n",
		"---\nop: close\nissue: 3\nrepo: owner/name\n---",
		"---\ntitle: a\ntitle: b\n---\nx", "---\ntitle: a\u202eb\n---\nx", "---\ntitle: a\n---\nx\x1b[2J",
		"---\nop: nope\n---\n", "no front matter", "---\ntitle: x", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		raw := []byte(text)
		d, err := ParseDraft("z.md", raw)
		if err != nil {
			return
		}
		sum := sha256.Sum256(raw)
		if d.File != "z.md" || d.Sum != hex.EncodeToString(sum[:]) {
			t.Errorf("File %q, Sum %q do not describe the input", d.File, d.Sum)
		}
		if !slices.Contains(Verbs, d.Op) {
			t.Errorf("unknown op %q accepted", d.Op)
		}
		if d.Op == Create && d.Issue != 0 || d.Issue < 0 {
			t.Errorf("op %s with issue %d", d.Op, d.Issue)
		}
		if utf8.RuneCountInString(d.Title) > maxTitle || len(d.Labels) > maxLabels {
			t.Errorf("title or labels over the limits: %q %q", d.Title, d.Labels)
		}
		for _, s := range append([]string{d.Title}, d.Labels...) {
			if !utf8.ValidString(s) {
				t.Errorf("invalid UTF-8 in %q", s)
			}
			for _, r := range s {
				if unsafeRune(r, false) {
					t.Errorf("title or label %q carries U+%04X", s, r)
				}
			}
		}
		if !utf8.ValidString(d.Body) {
			t.Errorf("invalid UTF-8 in body %q", d.Body)
		}
		for _, r := range d.Body {
			if unsafeRune(r, true) {
				t.Errorf("body carries U+%04X", r)
			}
		}
	})
}
