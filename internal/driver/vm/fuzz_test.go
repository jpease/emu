package vm

import (
	"archive/tar"
	"strings"
	"testing"
)

// FuzzClassifyOutboxEntry: whatever name a home.tar entry carries, a draft is a plain "*.md" name directly inside
// the outbox directory: no separator, no dot-dot, never the directory itself.
func FuzzClassifyOutboxEntry(f *testing.F) {
	for _, s := range []string{
		"emu-outbox/a.md", "./emu-outbox/a.md", "emu-outbox/../a.md", "emu-outbox/sub/a.md", "emu-outbox",
		"/emu-outbox/x.md", "emu-outbox//x.md", "emu-outbox/.md", "../emu-outbox/a.md", "",
	} {
		f.Add(s, byte(tar.TypeReg))
	}
	f.Fuzz(func(t *testing.T, name string, typ byte) {
		kind, base := classifyOutboxEntry(&tar.Header{Name: name, Typeflag: typ}, "emu-outbox")
		if kind != entryDraft {
			if base != "" {
				t.Errorf("%q: kind %d with base %q", name, kind, base)
			}
			return
		}
		if base == "" || strings.Contains(base, "/") || base == ".." || !strings.HasSuffix(base, ".md") {
			t.Errorf("%q classified as draft %q", name, base)
		}
	})
}
