package emu

import (
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// Inside a pseudo-terminal another process opened (this test's), with a variable a fallback might read set, emu land
// with the real confirmer refuses and lands nothing, and its try line is the merge command with hooks off.
func TestLandInAPseudoTerminalRefusesWithTheMergeCommand(t *testing.T) {
	r := newLandRepo(t)
	withPseudoTerminal(t)
	if !sys.IsTTY(os.Stdin) || !sys.IsTTY(os.Stdout) {
		t.Fatal("stdin and stdout are not a terminal")
	}
	t.Setenv("EMU_YES", "1")
	err := r.land(t)
	want := sys.TryLine("git -C " + sys.ShellQuote(r.host) + " -c core.hooksPath=/dev/null merge " + r.tip)
	if err == nil || !strings.Contains(err.Error(), "needs emu-confirm") || !strings.HasSuffix(err.Error(), "\n"+want) {
		t.Fatalf("err = %v, want the refusal ending in %q", err, want)
	}
	r.unlanded(t)
}
