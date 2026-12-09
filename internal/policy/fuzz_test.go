package policy

import (
	"strings"
	"testing"
)

// FuzzCleanRiskyPath: an entry cleanRiskyPath accepts is a literal relative path of plain components below the repo
// root: no glob or control character, no empty, "." or ".." component, no leading slash, not under .git, no
// trailing slash; and cleaning it again changes nothing.
func FuzzCleanRiskyPath(f *testing.F) {
	for _, s := range []string{
		".github/workflows", "docs/", "a/b/c.txt", "../x", "a/../b", "/abs", "a//b", "a/./b", ".git/hooks", ".GIT",
		"*.sh", "a[1]", "a\\b", "a\nb", "a\x00b", "a b", ".",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		p, err := cleanRiskyPath(raw)
		if err != nil {
			return
		}
		if strings.ContainsAny(p, "*?[\\") || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			t.Errorf("%q cleaned to %q, which has a glob or control character", raw, p)
		}
		if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
			t.Errorf("%q cleaned to %q", raw, p)
		}
		for _, c := range strings.Split(p, "/") {
			if c == "" || c == "." || c == ".." {
				t.Errorf("%q cleaned to %q with component %q", raw, p, c)
			}
		}
		if first, _, _ := strings.Cut(p, "/"); strings.EqualFold(first, ".git") {
			t.Errorf("%q cleaned to %q under .git", raw, p)
		}
		if again, err := cleanRiskyPath(p); err != nil || again != p {
			t.Errorf("cleaning %q again gave %q, %v", p, again, err)
		}
	})
}
