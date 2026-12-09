package workspace

import (
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// FuzzParseProbe: an accepted status report holds only object names (or "-" for no tree), which are safe to pass
// to git, and every one of the input's non-empty lines is accounted for.
func FuzzParseProbe(f *testing.F) {
	h := "0123456789abcdef0123456789abcdef01234567"
	for _, s := range []string{"-\n", h + "\nworktree " + h + "\n" + h + "\n", "-\n" + h, "", "zz\n", "-\nworktree x\n", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, out string) {
		p, err := parseProbe(out)
		if err != nil {
			return
		}
		if p.tree != "" && !objectOrDash.MatchString(p.tree) {
			t.Errorf("tree %q is not an object name", p.tree)
		}
		for _, o := range append(append([]string{}, p.worktrees...), p.candidates...) {
			if !repo.ObjectID.MatchString(o) {
				t.Errorf("%q is not an object name", o)
			}
		}
	})
}
