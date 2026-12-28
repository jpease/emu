package emu

import (
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// Inside a pseudo-terminal another process opened (this test's), with a variable a fallback might read set, emu land
// with the real confirmer and no emu-confirm beside emu refuses and lands nothing: nothing falls back to asking at the
// terminal.
func TestLandInAPseudoTerminalNeedsTheHelper(t *testing.T) {
	r := newLandRepo(t)
	withPseudoTerminal(t)
	if !sys.IsTTY(os.Stdin) || !sys.IsTTY(os.Stdout) {
		t.Fatal("stdin and stdout are not a terminal")
	}
	t.Setenv("EMU_YES", "1")
	err := r.land(t)
	if err == nil || !strings.Contains(err.Error(), "emu-confirm beside emu") {
		t.Fatalf("err = %v, want the missing helper", err)
	}
	r.unlanded(t)
}
